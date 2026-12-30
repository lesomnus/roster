// Package keys is how a caller proves it may call this deployment.
//
// # Two kinds, and the difference is who the caller turns out to be
//
// A key is a row on a `Holder`, and the same table exists on both planes
// because they are one schema run twice. Which plane a row is in is the whole
// of what separates the two kinds, and [PrefixDeployment] and [PrefixTenant]
// are how a token says which before anything is queried -- there is no query
// from one plane to the other, so somebody has to say.
//
//   - A **deployment** key lives in the control plane: a second roster, in this
//     process, on its own database, whose one tenant is the owner and whose
//     holders are the roster operators and the rows owning the keys of apps
//     they run across tenants (docs/position.md, § 'Two planes, one schema').
//     It resolves to the key itself, and the policy hands it every tenant there
//     is -- unless the request names a tenant, and [At] answers it as the
//     holder that tenant nominated for it.
//   - A **tenant** key lives here, on a holder in a tenant, whoever is behind
//     it. It resolves to that holder, so nothing about the wall, the bindings
//     or the sites is decided twice -- it is somebody calling, narrowed by the
//     key's own methods.
//
// So this package is small on purpose. Finding a key is a `Get` against a
// generated server, checking one is a hash, and what a key allows is a
// [frame.Grant] built from a column. What it is *not* is a second
// authentication scheme: payday already reads `authorization: Bearer` and
// exchanges it for a name, and this is the store it exchanges against.
//
// [Service] is the same rows over a wire, for a product app that was handed a
// token and cannot read one; see `payday.TokenService`.
//
// # The key itself
//
// Thirty-two bytes from `crypto/rand`, behind a prefix so that a leaked one is
// recognisable -- to a secret scanner, and to whoever finds it in a log they
// should not have written it to.
//
// It is shown once, when it is made. What is stored is a hash, for the reason
// every password store has one, and the deployment cannot tell somebody what
// their key was any more than it can tell them their password.
package keys

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/z"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/grpcx"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// The three prefixes, which are three **kinds** of credential and not
// decoration -- two of them keys and one a delegation, which is why this says
// credential rather than key.
//
// A prefix is not a secret and grants nothing. What it buys is first that a key
// is recognisable -- a secret scanner can be told the pattern, a reviewer seeing
// one in a configuration file knows what they are looking at, and a log line
// carrying one can be found after the fact.
//
// What it buys second is the thing this file turns on: **which database the row
// is in**, known before any query. The two planes are separate databases with
// no query from one to the other, so a token has to say which one to ask, and
// the alternative is asking both and letting whichever answers decide what the
// caller may see.
//
//   - [PrefixDeployment] is the control plane: the operator's own services,
//     minted by `roster control key add`. It resolves to the **key**, holds no
//     tenant, and the policy hands it every tenant there is.
//   - [PrefixTenant] is this plane: a key belonging to somebody inside a
//     tenant. It resolves to that **holder**, so the wall, the bindings and the
//     second axis all apply exactly as they do when that person calls, and the
//     key's methods narrow the answer further.
//   - [PrefixDelegation] is this plane as well, and a different **table**: a
//     product app calling as somebody it has just signed in. It resolves to the
//     holder exactly as a tenant key does, and everything else about it is the
//     short life and the binding -- minted per sign-in, expiring in minutes,
//     usable only by the caller it was given to. See `delegation.proto`.
//
// Which is the whole of the difference, and it is why they cannot share a
// prefix: the first is the deployment and the rest are a customer, and telling
// them apart by looking at the row would mean already having decided which
// database -- and now which table -- to look in.
//
// **A delegation does not travel in `authorization`.** The other two are the
// whole of what a request says about who is calling; a delegation is a
// narrowing of a call the caller is already authenticated for, so it rides in
// its own header and [Acting] is what reads the pair. That is what makes its
// binding checkable at all -- see [HeaderActing].
//
// The words are defined in `rstr`, the package a caller imports
// ([app.PrefixDeployment], [app.PrefixTenant], [app.PrefixDelegation]).
const (
	PrefixDeployment = app.PrefixDeployment
	PrefixTenant     = app.PrefixTenant
	PrefixDelegation = app.PrefixDelegation
)

// Method is what this calls itself in [auth.Identity.Method].
const Method = "api-key"

// Touched is how stale [ApiKey.date_used] may be before a verify writes it.
//
// It is not written every time. This runs on every request a service makes, and
// a write there is a row version, an audit entry and a watch event for a fact
// that changes by the minute. What the field is for is finding the key nobody
// needs any more, and an hour is precise enough for that.
const Touched = time.Hour

// Mint makes a key of the given kind: the one to hand over, and the verifier to
// store.
//
// The kind is a parameter and not a default, because the two are handed to
// different people and one of them is the deployment. A caller that did not say
// which is a caller who has not decided, and defaulting either way makes the
// wrong one silently.
func Mint(prefix string) (string, []byte, error) {
	switch prefix {
	case PrefixDeployment, PrefixTenant, PrefixDelegation:
	default:
		return "", nil, fmt.Errorf("keys: %q is not a kind of key", prefix)
	}

	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", nil, fmt.Errorf("keys: %w", err)
	}

	token := prefix + base64.RawURLEncoding.EncodeToString(b)

	return token, Sum(token), nil
}

// Sum is the verifier for a token, and the way its row is found.
//
// SHA-256, unsalted, which is right here and wrong for a password. A key is 256
// bits from `crypto/rand`: there is no dictionary to run against it and no
// rainbow table that covers it, so the work a slow salted hash buys is work
// against an attack that does not exist. What it would cost is real -- every
// call from every service, and a table scan to find the row, since a per-row
// salt cannot be applied before the row is known.
//
// `Credential` is the opposite case in each of those respects, and is salted
// and slow for exactly that reason.
func Sum(token string) []byte {
	v := sha256.Sum256([]byte(token))

	return v[:]
}

// Store answers what a key stands for, over both planes.
//
// `deployment` is the control plane and `tenant` is this one, both with no wall
// on them, for the same reason `cmd.Resolver` reads an unwalled server: working
// out who is calling cannot require knowing who is calling. Either may be nil,
// and then keys of that kind do not exist -- a deployment with no control plane
// has no `rk_`, and one that never issues them to customers may pass no
// `tenant`.
//
// **One store rather than two behind `auth.Seq`**, and that is not tidiness.
// `Seq` moves on only for a handler that found *nothing*, and a token with the
// wrong prefix has been found -- it is a credential that is present and belongs
// to the other plane. A store that answered `ErrNoCredential` so the next one
// could try would also answer it for a token that is simply wrong, and then a
// bad key falls through to whatever was wired after it.
//
// # The two answers
//
// They differ in **who the caller is**, and everything else follows from that.
//
// A deployment key answers with the key itself. The trail then names which key
// asked, revoking is a delete, and no person-row grants anything -- which is
// what a credential belonging to the deployment rather than to anybody in it
// has to mean.
//
// A tenant key answers with the **holder**. So the wall narrows it, the
// bindings decide what it may call, and the second axis applies, all without a
// second copy of any of that: the key is somebody calling, attenuated by its
// methods. Writing it the other way -- the key as the actor -- would mean the
// policy resolving key to holder to bindings on every request, which is the
// permission evaluation written twice.
//
// What that costs is the trail. A tenant key's writes are recorded as the
// person's, so `Audit` says who and not which of their keys. Revoking still
// works, because the row is what the token resolves through; what is lost is
// telling two of somebody's keys apart after the fact. It is the price of the
// grant being an attenuation of a real actor rather than an actor of its own,
// and `frame.Grant` is built for exactly that shape.
func Store(deployment app.Server, tenant app.Server) auth.TokenStore {
	return auth.TokenStoreFunc(func(ctx context.Context, token string) (auth.Identity, error) {
		var (
			s     app.Server
			whose bool // the holder is the caller, rather than the key
			find  func(context.Context, app.Server, string) (*bearer, error)
		)
		switch {
		case strings.HasPrefix(token, PrefixDeployment):
			s, find = deployment, findKey
		case strings.HasPrefix(token, PrefixTenant):
			s, whose, find = tenant, true, findKey
		}
		// **No `rd_` case, and that is the fix rather than an omission.** A
		// delegation is not a bearer credential on its own: it says who a call
		// is *about*, and the caller still has to say who they are. What reads
		// one is [Acting], which takes it from its own header beside the key it
		// was minted for -- see [HeaderActing] for what that buys. Presented
		// here alone it falls through to the refusal below, which is what a
		// leaked delegation should be worth.
		if s == nil {
			// Not one of ours, or one of a kind this deployment does not issue.
			// Refused rather than passed over, for the reason above.
			return auth.Identity{}, status.Error(codes.Unauthenticated, "no")
		}

		v, err := find(ctx, s, token)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return auth.Identity{}, status.Error(codes.Unauthenticated, "no")
			}

			// The store could not be reached, which is not the caller's fault:
			// told unauthenticated, a service throws away a perfectly good key
			// and its operator goes looking for a problem that is not there.
			//
			return auth.Identity{}, unasked(ctx, err)
		}
		methods := v.Methods
		if !v.ForRoster() {
			// A key for an app is spent at that app, and is no key here: its
			// methods are that app's, and a name they share with one of
			// roster's -- `/roster.HolderService/Erase` written into a key for
			// Foo -- opens nothing at roster (`ApiKey.app`). Refused as a key
			// roster does not have, so that nothing says whose it is.
			//
			// But for ending itself: a terminal that signed in with a key for
			// Foo signs out, and only roster has the row. It is asked which
			// method is being served rather than granted [Renounce] alone,
			// since a grant would answer every other method `this credential is
			// not for that`, which says the string is a real key.
			if m, _ := grpc.Method(ctx); m != Renounce {
				return auth.Identity{}, status.Error(codes.Unauthenticated, "no")
			}
			methods = nil
		}

		id := auth.Identity{
			// What it may call, and nothing wider. An empty `methods` is
			// `Grant`'s zero for actions, which allows nothing -- a key
			// somebody forgot to fill in opens no door.
			//
			// But for one method: ending itself, [Renounce], which every
			// key may call whatever its list names, because ending yourself
			// hands nobody anything. The one exception to *a credential
			// narrows and never widens*, and this is one of the two places
			// it is made; `cmd.Policy`'s waiver is the other. What reads
			// the grant to say what a key holds reads it through [Named],
			// which takes it off again.
			Grant: grantOfKey(methods),

			// Carried so that a stream ends when the key does; see
			// `auth.InterceptorStream`.
			DateExpired: deadline(v.Expires, v.Holder),

			// The key's row, whoever it is answered as: what [Service]
			// answers an app for the same key (`frame.Frame.CredentialId`).
			CredentialId: v.Id,
		}

		who := v.Id
		if whose {
			h := v.Holder
			if h == nil || len(h.GetId()) == 0 {
				// The edge is required and immutable, so this is a row that
				// should not exist. Serving it as the key would hand a customer
				// the scope of a deployment key, which is the one mistake this
				// switch exists to prevent.
				return auth.Identity{}, status.Error(codes.Unauthenticated, "no")
			}

			who = h.GetId()

			// The tenant roster believes holds them, which the resolver reads
			// its own row to disagree with; see `auth.Identity.TenantId`.
			if t := h.GetTenant().GetId(); len(t) > 0 {
				k, err := pdid.From(t)
				if err != nil {
					return auth.Identity{}, err
				}

				id.TenantId = k.String()
			}
		}

		k, err := pdid.From(who)
		if err != nil {
			return auth.Identity{}, err
		}

		id.Id = k.String()

		return id, nil
	})
}

// unasked is the answer of a handler whose store could not be asked:
// [auth.ErrUnavailable], which the door answers `Unavailable`, in its own
// words.
//
// Not `Unauthenticated`, which tells a client to throw away a credential that
// may be perfectly good and fetch another from what is already having a bad
// day. And not the store's words, which the door puts in the message whole
// and which are a stranger's to read without holding anything: on PostgreSQL
// they name the database's user, its name and its address. What the store said
// is the log's, for the one who can mend it.
//
// One function for every road a credential is read by -- a key, a
// delegation, a key narrowed by `roster-at` -- so that no road says it
// differently.
//
// # A caller who left is not a store that failed
//
// A read fails too when the call it is made for has ended, and what the store
// says of it is its driver's: SQLite says `interrupted`, PostgreSQL's driver
// wraps the context's error. So with the call's own context ended this answers
// the context's error, and payday answers that as the context's code,
// `Canceled` or `DeadlineExceeded`, on every road (lesomnus/payday#322). The
// line follows payday's rule: none for a caller who hung up, whose call the
// call log already records; and for a deadline that passed, the line naming
// the store's words, as it was, since a read that did not come back in time is
// a slow store and this is the line that says which.
//
// The context, and not the store's words. A store that says `interrupted` to
// a call that is still there was interrupted by something else -- an
// operator, a database shutting down -- and that is a store that could not be
// asked, which is what the line is for.
func unasked(ctx context.Context, err error) error {
	ended := ctx.Err()
	if errors.Is(ended, context.Canceled) {
		return ended
	}

	log.From(ctx).ErrorContext(ctx, "keys: could not ask whether a credential is good", slog.Any("err", err))
	if ended != nil {
		return ended
	}

	return auth.ErrUnavailable
}

// unaskable is whether `err` is a store that could not be asked, and not a
// refusal: it carries no status, where every refusal of a read does.
func unaskable(err error) bool {
	_, ok := status.FromError(err)

	return err != nil && !ok
}

// lookup finds the row a token stands for, or says there is none.
//
// It is separate from [Store] because there are two answers to give about one
// row and only one way to find it. What differs is who the caller is told the
// token stands for -- the key itself here, the holder it hangs off in
// [Service] -- and none of the checking differs at all. Written twice, the
// second copy is the one that forgets the constant-time comparison.
//
// Every refusal is `NotFound`, including a row that was found and did not
// match: expired, revoked and never-existed told apart are an oracle for "this
// string was a real key once".
func lookup(ctx context.Context, s app.Server, token string) (*app.ApiKey, error) {
	v, err := s.ApiKey().Get(ctx, app.ApiKeyGetRequest_builder{
		Ref: app.ApiKeyRef_builder{Secret: Sum(token)}.Build(),
		Select: app.ApiKeySelect_builder{
			Secret:      z.Ptr(true),
			Methods:     z.Ptr(true),
			DateUsed:    z.Ptr(true),
			DateExpired: z.Ptr(true),
			DateRevoked: z.Ptr(true),
			DateUpdated: z.Ptr(true),

			// Whether it is a sign-in and when it was made, which its
			// holder's epoch below is compared with ([Voided]).
			SignIn:      z.Ptr(true),
			DateCreated: z.Ptr(true),

			// The holder and its tenant, which [Service] answers with and
			// [Store] does not use. One select rather than two because the
			// edge is a join the query does either way once it is asked for,
			// and a second shape here is a second thing to keep in step.
			//
			// And whether they are suspended or gone, which both halves do use;
			// see [findKey].
			Holder: app.HolderSelect_builder{
				Tenant:          app.TenantSelect_builder{DateClosed: z.Ptr(true)}.Build(),
				DateInvalidated: z.Ptr(true),
				DateDisabled:    z.Ptr(true),
				DateStarted:     z.Ptr(true),
				DateExpired:     z.Ptr(true),
			}.Build(),

			// And the app it is spent at, which decides where it is a
			// credential at all (`ApiKey.app`): see [Store].
			App: app.HolderSelect_builder{}.Build(),

			// And the app's word about it, which [Service] answers that app
			// and [Store] does not use: a key presented to roster is one of
			// roster's, which carries none.
			Scope: z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	// Compared again, in constant time, even though the row was found by this
	// exact value. The index did the finding; this is what makes the answer
	// independent of how a mismatched hash sorts, and it costs one comparison
	// of thirty-two bytes.
	if subtle.ConstantTimeCompare(v.GetSecret(), Sum(token)) != 1 {
		return nil, status.Error(codes.NotFound, "no such token")
	}

	if Ended(v, time.Now()) {
		return nil, status.Error(codes.NotFound, "no such token")
	}

	touch(ctx, s, v)

	return v, nil
}

// Used is the act a key's last use is on the trail as.
const Used = "roster.apikey.use"

// touch records that the key was used, rarely.
//
// Failure is ignored on purpose. A deployment whose control plane refuses a
// write should still be able to serve the request that was authorised -- what
// is lost is a timestamp used to find keys nobody needs.
//
// # It is on the trail as itself
//
// The write goes through the stack, so it is a line of the trail, and a line
// is filed under the method gRPC says is being served. This runs while a call
// is being authenticated, so that was the verb the key had been presented
// for: the trail had lines on a key, by nobody, under `HolderService/Add`,
// and somebody reading it for who added people found lines that were not that
// (#280). The context says which act this is, [Used], as a restore at the box
// says its own verb (`cli/forget.go`).
//
// It is still by nobody. Nobody asked for it, and no frame is made yet for
// whoever presented the key: it is the deployment's own note of a use.
//
// And it is still a line, where a lock's write goes around the recorder
// (`cmd.Locking`). A lock writes its row as it is, and this writes a column
// the digest of the row covers: written past the recorder, every key that was
// used would be `differs` to a check of the rows (`roster trail rows`), seen
// on a run. What it costs is the line there already was, one in [Touched] for
// a key in use.
func touch(ctx context.Context, s app.Server, v *app.ApiKey) {
	if u := v.GetDateUsed(); u != nil && time.Since(u.AsTime()) < Touched {
		return
	}

	_, _ = s.ApiKey().Patch(grpcx.AsMethod(ctx, Used), app.ApiKeyPatchRequest_builder{
		Ref:         app.ApiKeyRef_builder{Id: v.GetId()}.Build(),
		DateUsed:    timestamppb.Now(),
		DateUpdated: v.GetDateUpdated(),
	}.Build())
}

func expiryOf(v *app.ApiKey) time.Time {
	if u := v.GetDateExpired(); u != nil {
		return u.AsTime()
	}

	return time.Time{}
}
