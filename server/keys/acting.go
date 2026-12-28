package keys

import (
	"context"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// HeaderActing is where a delegation travels, and it is deliberately not
// `authorization`.
//
// # Why a delegation is not a bearer credential on its own
//
// D23 and D21 both put the same condition on it -- *bound to the caller it was
// issued to*, so that one product app cannot use what another was given -- and
// the first version of this could not keep it. A credential in `authorization`
// arrives alone: `auth.TokenStore.Lookup` is handed the token and nothing else,
// and the request carries no second thing saying who is presenting it. So the
// binding was checked in `TokenService/Introspect`, where an app asks *about* a
// token, and nowhere on the path where an app *uses* one -- which is the path
// the whole feature is for. Anything that came by the string could spend it.
//
// Here the app goes on authenticating as itself in `authorization`, and this
// header says **who it is acting for**. Both are on the request, so the
// comparison has something to compare, and a delegation that leaks is worth
// nothing without the key it was minted for.
//
// It is also the honest shape of what is happening. A delegation is not a
// second identity for the app; it is an attenuation of the app's own call down
// to one person. The app stays the caller `grpcx.Limit` counts and the
// connection roster trusts; what changes is who the request is about.
//
// The word is defined in `rstr`, the package a caller imports
// ([app.HeaderActing]).
const HeaderActing = app.HeaderActing

// authorityActing begins the `auth.Identity.Authority` of an identity [Acting]
// answered, and the delegation's identifier follows it.
const authorityActing = HeaderActing + ":"

// Through is the delegation a call came through, read off the identity
// [Acting] answered for it, and false for an identity anything else answered.
//
// # Why a rule can believe it
//
// A front door vouches for what a person does through the delegation it was
// handed (`IdentityService/Attest`), so a rule has to know that a call came
// through one and which. A header says so, and a header is the caller's to
// write. `Authority` is not: payday's handlers never fill it and never read it
// from a request -- *handlers set it after verifying the credential* -- and of
// roster's, [Acting] alone sets it, after the key and the delegation were both
// checked and the delegation was found to be the key's. So what this answers is
// a delegation that was presented with the key it was minted for, and nothing
// a caller wrote.
//
// It is the identifier and not the row: the resolver reads the row, as it
// reads the person, so that what a rule is handed is what the database says
// (`cmd.Resolver`).
func Through(id auth.Identity) (pdid.Id, bool) {
	v, ok := strings.CutPrefix(id.Authority, authorityActing)
	if !ok {
		return pdid.Nil, false
	}
	k, err := pdid.Parse(v)
	if err != nil {
		return pdid.Nil, false
	}

	return k, true
}

// Acting resolves a request that carries a key **and** a delegation.
//
// It answers as the **person** the delegation names, narrowed by the
// delegation's methods -- the same identity a delegation used to produce on its
// own, with the difference that getting one now requires holding the key it was
// minted for.
//
// # Where it sits
//
// First in `auth.Seq`, ahead of `auth.Bearer`. A request with no [HeaderActing]
// is `ErrNoCredential` here, which is what `Seq` moves past; a request that has
// one and is wrong is refused outright, because a credential that is present
// and wrong must stop the search -- the same rule [Store] states about a token
// with an unknown prefix.
//
// # It takes a key, and it has to
//
// Either kind: an `rk_` presents as the key row and an `rt_` as its holder,
// which is what [Store] answers for each and therefore what a delegation minted
// by one has stamped on it.
//
// What cannot present one is `auth.Plain` or mTls. Both name a caller and
// neither resolves to an identifier **here** -- a header carries an alias and a
// certificate carries a subject, and turning either into a row is
// `cmd.Resolver`'s work, which runs after this. So there is nothing to compare
// at the moment the comparison has to happen. That is a real limit and it is
// the honest one: a delegation is bound to a caller, and a credential that
// cannot say which row it is cannot be that caller.
func Acting(deployment app.Server, tenant app.Server) auth.Handler {
	return auth.HandlerFunc(func(ctx context.Context) (auth.Identity, error) {
		md, ok := metadata.FromIncomingContext(ctx)
		if !ok {
			return auth.Identity{}, auth.ErrNoCredential
		}

		acting := md.Get(HeaderActing)
		if len(acting) == 0 {
			// Not this handler's request. Everything else in the chain still
			// gets its turn.
			return auth.Identity{}, auth.ErrNoCredential
		}

		// Everything below is the same refusal, on purpose. Which half was
		// wrong -- an unknown key, a key that is not a deployment's, a
		// delegation that expired, one that belongs to somebody else -- is
		// exactly what somebody holding a string they found would like to know.
		no := func() (auth.Identity, error) {
			return auth.Identity{}, status.Error(codes.Unauthenticated, "no")
		}

		// **There and saying nothing is refused**, as [ArrivedAt] refuses it
		// of the other header. It read as not there -- the last value that was
		// not empty, and none was -- so the request was passed on and `Bearer`
		// answered it as the app's key itself: a caller that meant to act as
		// one person and sent an empty value was served wider than it asked,
		// across every tenant for a deployment key, and nothing said so (#276).
		as, ok := one(acting)
		if !ok {
			return no()
		}

		if tenant == nil {
			return no()
		}

		// One key, which is the one `Bearer` would have read and the one
		// [Authenticated] reads: see [bearerOf].
		token, ok := bearerOf(md)
		if !ok || token == "" || !strings.HasPrefix(as, PrefixDelegation) {
			return no()
		}

		// The same switch [Store] makes, because the answer has to be the same
		// actor: a delegation is stamped with whoever asked for it, and that is
		// what the frame said at the time.
		var (
			from  app.Server
			whose bool
		)
		switch {
		case strings.HasPrefix(token, PrefixDeployment):
			from = deployment
		case strings.HasPrefix(token, PrefixTenant):
			from, whose = tenant, true
		}
		if from == nil {
			return no()
		}

		k, err := findKey(ctx, from, token)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return no()
			}

			// The store could not be asked, which is not the credential
			// failing; [Store] answers it the same way.
			return auth.Identity{}, unasked(ctx, err)
		}
		if !k.ForRoster() {
			// A key for an app is no credential here, and what a delegation
			// narrows is a call its key is a credential for: refused as
			// [Store] refuses it, and as a key roster does not have.
			return no()
		}

		var nominee *app.Holder
		raw := k.Id
		if whose {
			if k.Holder == nil || len(k.Holder.GetId()) == 0 {
				return no()
			}

			raw = k.Holder.GetId()
		} else if at, ok := ArrivedAt(md); !ok {
			return no()
		} else if at != "" {
			// A deployment key that was **narrowed** when the delegation was
			// minted, which is what a roster-hosted Login App does on every call
			// (#36).
			//
			// `Vouch.Delegate` stamps a delegation with whoever asked for it, and
			// under [HeaderAt] that caller is not the key -- it is the holder the
			// name's tenant nominated for this key. So the same resolution has to happen
			// here or the row is never recognised as this caller's: the app mints
			// one and is refused its own token on the next hop, which is what a
			// whole afternoon of `502` looked like.
			//
			// It stays a binding rather than becoming a waiver. Anybody holding
			// this key can narrow themselves to this holder and so could have
			// minted the delegation -- but an `rt_` cannot, and neither can a key
			// narrowed to a **different** name, which is what the check still
			// says.
			if k.Holder == nil {
				return no()
			}
			h, err := Nominated(ctx, tenant, at, k.Holder.GetId())
			if unaskable(err) {
				return auth.Identity{}, unasked(ctx, err)
			}
			if err != nil || h == nil {
				return no()
			}

			nominee = h
			raw = h.GetId()
		}

		who, err := pdid.From(raw)
		if err != nil {
			return auth.Identity{}, err
		}

		v, err := findDelegation(ctx, tenant, as)
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return no()
			}

			return auth.Identity{}, unasked(ctx, err)
		}
		if err := issued(v, who); err != nil {
			return no()
		}

		h := v.Holder
		if h == nil || len(h.GetId()) == 0 {
			// The edge is required and immutable, so this is a row that should
			// not exist. Answering as nobody would be worse than answering
			// with nothing.
			return no()
		}

		through, err := pdid.From(v.Id)
		if err != nil {
			return auth.Identity{}, err
		}

		until := deadline(v.Expires, v.Holder, k.Holder, nominee)
		if !k.Expires.IsZero() && k.Expires.Before(until) {
			until = k.Expires
		}
		id := auth.Identity{
			// The person, and only what the delegation was minted for. An
			// empty list allows nothing, which is `frame.Grant`'s zero.
			Grant: frame.Whole().To(v.Methods...),

			// And which delegation it was, for a rule that asks who vouched:
			// see [Through].
			Authority: authorityActing + through.String(),

			// The stream ends with the first holder or credential to expire.
			DateExpired: until,

			// The delegation's row, as [Service] answers it for the same
			// token: it is what admitted the call as the person, and the key
			// beside it is the caller's, which the resolver names.
			CredentialId: v.Id,
		}

		p, err := pdid.From(h.GetId())
		if err != nil {
			return auth.Identity{}, err
		}
		id.Id = p.String()

		// No tenant is claimed. `TenantId` is a claim payday holds to the
		// caller of a represented call (`frame.Frame.Caller`), and the
		// resolver puts on the frame the holder or key that presented this
		// (`cmd.Resolver`): the person's tenant claimed here is compared with
		// the caller's, and a front door on a deployment key has none. The
		// person's own is read from the row by the resolver, which refuses a
		// delegation of anybody other than whom it resolved.

		return id, nil
	})
}
