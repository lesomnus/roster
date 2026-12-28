// Package vouch is how a secret is used without ever leaving the store.
//
// # Why it exists at all
//
// `Credential.secret` is a column, and the generated `CredentialService.Get`
// will return any column it is asked for. That is right for a row this app
// reads itself and wrong for anything on a wire. `(payday.field).secret` says
// so beside the column now -- it did not exist when this package was written --
// and the stronger statement is still made where reachability is actually
// decided: `CredentialService`'s generated reads and its raw `Add` are shut a
// method at a time. See `closed` in `cmd/serve.go`.
// The service name itself is on the wire, for the overlays written onto it
// since; nothing there answers with a hash and nothing here does either.
//
// # Why the hashing is here too
//
// `Credential` already argues that comparison belongs to whoever holds the row:
// a hash that has left the store puts timing-safe comparison, attempt counting
// and lockout in two places that will disagree. Hashing is the same argument
// one step earlier. A caller that hashes has chosen the parameters, and a
// caller that chose badly has weakened a store that cannot tell -- what arrives
// is bytes either way.
//
// # Neither half is public, and what they differ in is the frame
//
// The person signing in has no credential -- that is what they are asking for
// -- but they are not who is **calling**. The caller is a product app, or a
// Login App, or an admin console, and roster is reached by nothing else. Both
// RPCs therefore need the caller's certificate, like everything else here. See
// `cmd.public`, which says what it cost to get this wrong for an afternoon.
//
// The line runs between somebody **proving themselves** and somebody **being
// named**. `Verify`, and `Continue`, `Delegate` and `Redeem` behind it, are
// asked before anybody has been resolved to a person, so they read the server
// the wall was never installed on -- exactly as `cmd.Resolver` does,
// and for the same reason: working out who somebody is cannot require already
// knowing.
//
// `Set` is a caller changing somebody's password, which is an ordinary
// authorised write. It goes behind the wall, so an administrator of one tenant
// cannot reach into another, and that narrowing is the generated one.
package vouch

import (
	"context"
	"time"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/gate"
	"github.com/lesomnus/payday/pdid"

	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/internal/moment"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
)

// MaxFailures is how many wrong answers in a row close an account, and LockFor
// is how long for.
//
// A lockout and not a refusal: an account that can be locked permanently by
// somebody else typing at it is a denial of service with a login form in front
// of it. What this costs an attacker is that guessing is rate-limited to
// [MaxFailures] per [LockFor], which is what makes an online guess pointless
// without making a helpdesk call the cost of being targeted.
const (
	MaxFailures = 10
	LockFor     = 15 * time.Minute
)

// Lockout is how many wrong answers in a row close an account and for how
// long: a deployment's numbers, where [MaxFailures] and [LockFor] are the ones
// it gets by saying nothing.
//
// A number rather than a switch. There is no "never lock", because an account
// that cannot be locked is one that can be guessed at forever, and a
// deployment that wants that has to write a number large enough to say so.
type Lockout struct {
	Failures int32
	For      time.Duration
}

// DefaultLockout is [MaxFailures] per [LockFor].
var DefaultLockout = Lockout{Failures: MaxFailures, For: LockFor}

// Or is this with the default filled in wherever this says nothing.
func (l Lockout) Or(d Lockout) Lockout {
	if l.Failures <= 0 {
		l.Failures = d.Failures
	}
	if l.For <= 0 {
		l.For = d.For
	}

	return l
}

// Server answers whether a secret is somebody's.
type Server struct {
	app.UnimplementedVouchServiceServer

	open    app.Server
	walled  app.Server
	keys    Keyring
	lockout Lockout

	// leaving is what leaving is, for the link that confirms it
	// (`leave.go`); nil answers that nobody leaves by one here.
	leaving Leaving

	// gate is what this listener's gate asks about a caller; nil is a stack
	// with none, which hands out no delegation to a caller it has a frame for
	// (`delegate.go`, `mayDelegate`).
	gate gate.Policy
}

// Option is how a deployment says what this service is allowed to assume.
type Option func(*Server)

// WithKeys gives the service what it needs to hold a secret it must read back.
//
// A TOTP seed is not a verifier: computing the code somebody is about to type
// means holding the seed, so the row **is** the secret. Without a keyring this
// service refuses that kind outright rather than storing one in the clear --
// see `server/vouch/seed.go` for what the key buys and what it does not.
func WithKeys(v Keyring) Option { return func(s *Server) { s.keys = v } }

// WithLockout gives the server the deployment's numbers; unset is
// [DefaultLockout].
func WithLockout(v Lockout) Option { return func(s *Server) { s.lockout = v } }

// WithGate gives the service the policy this listener's gate asks, so that a
// delegation is within what its caller may call: the one question, asked of
// the one thing that answers it (`delegate.go`, `mayDelegate`).
func WithGate(v gate.Policy) Option { return func(s *Server) { s.gate = v } }

// New makes the service from the two stacks it needs.
//
// `open` is the one the wall was never installed on and `walled` is the one it
// was; they are separate arguments rather than one server plus a flag, because
// which of them an RPC uses is the whole of what distinguishes these two RPCs
// and it should not be possible to get it wrong by passing a boolean.
func New(open, walled app.Server, opts ...Option) *Server {
	s := &Server{open: open, walled: walled}
	for _, opt := range opts {
		opt(s)
	}
	s.lockout = s.lockout.Or(DefaultLockout)

	return s
}

// Verify answers whether a secret is the one held for somebody.
//
// Every refusal looks the same from outside: an unknown person, a person with
// no credential of this kind and a wrong secret are one answer, and all three
// cost the same time. The one exception is a lockout, and `VouchVerifyResponse`
// says why that trade was taken.
func (s *Server) Verify(ctx context.Context, req *app.VouchVerifyRequest) (*app.VouchVerifyResponse, error) {
	res, _, err := s.verify(ctx, req.GetWho(), req.GetKind(), req.GetName(), req.GetSecret())

	return res, err
}

// verify is the whole of the check, and it answers twice over.
//
// The response is what a caller is told. The credential beside it is what
// [Server.Delegate] needs and nothing else does -- the holder and their tenant,
// already read -- and it is nil for every answer that is not a yes, so there is
// no way to read one off a refusal.
//
// One function rather than two, because the second copy is the one that forgets
// the lockout, or the erasure check, or that every refusal has to cost the
// same.
func (s *Server) verify(ctx context.Context, who *app.VouchWho, kind, name string, secret []byte) (*app.VouchVerifyResponse, *app.Credential, error) {
	in := tenantOf(who, ctx)

	ref, err := refOf(who, in)
	if err != nil {
		return nil, nil, err
	}

	if kindOf(kind) == KindWebAuthn {
		// A security key answers an attempt, and here there is none: nothing
		// for it to have signed but a challenge its presenter chose, which a
		// captured assertion carries with it. It begins no sign-in either
		// ([Begins]), so nothing is lost but the order -- what begins one is
		// proved first, and the answer says what the key is to sign.
		//
		// A fact about the request and not about the person, so it is said
		// before anybody is looked for, as an unknown kind is.
		return nil, nil, status.Error(codes.FailedPrecondition,
			"kind: a security key answers an attempt -- prove what begins a sign-in first, and "+
				"have the key sign the challenge that answer carries")
	}

	if kindOf(kind) == KindRecovery {
		// A recovery code answers an attempt and nothing else: it stands where
		// a second factor would, after what begins a sign-in, and is not asked
		// by itself -- so the account page's `/prove` and the Login App's
		// `/again` take none. Refused before anybody is looked for, as a
		// security key presented first is, and in that sentence's shape.
		return nil, nil, status.Error(codes.FailedPrecondition,
			"kind: a recovery code answers an attempt -- prove what begins a sign-in first, and "+
				"give the code where the second factor is asked")
	}

	by, err := s.verifierOf(kind)
	if err != nil {
		// A kind this deployment cannot check at all, refused before anybody is
		// looked for: it is a fact about the deployment rather than about the
		// person, so it must not depend on whether they exist.
		//
		// Above the address lookup and not merely above the credential read,
		// which is where this sat and which made the sentence above false for
		// the one form a sign-in form actually collects. `byAddress` answers
		// NotFound for somebody who is not here, and that was turned into the
		// `no()` every stranger gets -- so an unknown kind was InvalidArgument
		// for an address that exists and OK for one that does not, and `totp`
		// on a keyring-less deployment was Unimplemented against the same
		// nothing. That is D14's question answered in a status code: exact
		// rather than statistical, needing no frame to ask, and worse than the
		// clock `delegate.go` already refuses to hand over.
		//
		// `step` has always read this way round. This is now the same shape.
		return nil, nil, err
	}

	if ref == nil {
		// Named by address, which is a lookup rather than a reference. It costs
		// a read, and a read that finds nothing costs the same as a wrong
		// password below -- which is the whole of what D14 asks of every path
		// that ends in a refusal.
		ref, err = s.byAddress(ctx, in, who.GetAddress())
		if err != nil {
			if status.Code(err) != codes.NotFound {
				return nil, nil, err
			}

			// The **kind's** burn, for the reason the one below gives: this was
			// the package argon2 burn whatever was asked for, so `totp` against
			// an address nobody has cost forty milliseconds and `totp` against
			// somebody real with no second factor cost microseconds. That is
			// the inversion `server/vouch/kind.go` was written to close,
			// reintroduced one branch earlier and pointed at the address rather
			// than at the person.
			by.Burn(secret)

			return no(), nil, nil
		}
	}

	// Who this is about, **through the wall** -- and the row itself is thrown
	// away, because what is wanted from this read is the refusal.
	//
	// # A caller may only check a password of somebody it can see
	//
	// The tenant in a sign-in form is the calling app's assertion. roster does
	// not learn it from the browser -- it never sees one -- so the only thing
	// that can hold that assertion to anything is the caller's own credential,
	// and the only place that comparison happens is here.
	//
	// Read unwalled, this was `Vouch.Link`'s hole with a password in place of a
	// token, and the same sentence describes it: a holder in contoso with
	// `Vouch.Verify` and `Vouch.Delegate` -- the ordinary permissions of a front
	// door -- could name `@fabrikam/erlich`, be told the password was right, and
	// be handed a delegation that acts as somebody in an organisation contoso
	// cannot otherwise see a row of. Two operators' people reuse a password
	// often enough that this is not a thought experiment, and the delegation
	// goes to the **app**, not to the person who typed it: fabrikam never
	// agreed to contoso holding a credential for one of its people.
	//
	// `Accept` is the same shape and was already narrowed (`delegate.go`, the
	// walled `Identity.Get`), which is what made this one findable: the OIDC arm
	// of a front door refused what the password arm answered.
	//
	// The **credential** read below stays on the open server, and that is not an
	// oversight either: `pd.Secret` clears the verifier on the walled stack, and
	// comparing one is the whole of this package's job (`cmd/serve.go`). So the
	// two reads want two servers -- who, behind the wall; what they hold, in
	// front of it.
	//
	// It costs one indexed read on the sign-in path, and it is paid on the way
	// to every answer rather than only to the refusals, which is what keeps it
	// out of D14's ledger. A caller with no wall installed -- `cli`, the
	// sandbox, the admin port, all of which build this service with one server
	// passed twice -- reads the same server it always did.
	//
	// The tenant comes back on the same read, which is what makes [Offers] free
	// -- it is one indexed read either way, and the alternative was a second
	// one on every sign-in to ask a question that is almost always "yes".
	whose, err := s.walled.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: ref,
		Select: app.HolderSelect_builder{
			Tenant: app.TenantSelect_builder{Config: proto.Bool(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) != codes.NotFound {
			return nil, nil, err
		}

		// The same answer as a stranger, for the same reason `byAddress` gives:
		// who is in another tenant is not this caller's to learn, any more than
		// who is here at all is.
		by.Burn(secret)

		return no(), nil, nil
	}

	if !Offers(whose.GetTenant(), kind) {
		// This tenant does not let this kind in -- an operator whose people all
		// arrive through a directory, and who turned the password off.
		//
		// **The same answer as a wrong password, and it costs the same.** Not
		// an error, which is what the unknown-kind branch above returns: that
		// one is a fact about the **deployment**, true before anybody is looked
		// for, and this one is a fact about a tenant, which is a row this
		// caller had to be able to see to get here. Answering it distinguishably
		// would make a sign-in form a way to ask how another operator is
		// configured -- and there is nothing to gain by it, because the app that
		// draws the form was told by `/flow` and has no form to draw.
		by.Burn(secret)

		return no(), nil, nil
	}

	v, err := s.credentialNamed(ctx, s.open, ref, kind, name)
	if err != nil {
		if status.Code(err) != codes.NotFound {
			return nil, nil, err
		}

		// Nobody, or nobody with this kind of secret. Do the work anyway, so
		// that the answer takes as long as a real comparison does -- and the
		// **kind's** work, because an argon2 burn against a microsecond TOTP
		// compare inverts the difference rather than closing it. See
		// `server/vouch/kind.go`.
		by.Burn(secret)

		return no(), nil, nil
	}

	if !signable(v.GetHolder()) {
		// Not to sign in, and their rows stay -- so unlike an erasure this is a
		// person who is still here and still readable. What it costs is the
		// same as everything else that is not somebody proving themselves: one
		// answer, and it takes as long as a wrong password. A tenant that
		// closed is the same answer for everybody in it.
		//
		// The other half of this is in `cmd.Resolver`, which is where a
		// credential already issued arrives. Neither covers the other: nothing
		// signed in reaches here, and nothing here has a frame yet.
		by.Burn(secret)

		return no(), nil, nil
	}

	if v.GetHolder().GetDateErased() != nil {
		// Somebody who is gone is nobody, and the answer is the one every
		// stranger gets -- including its cost, which is why this burns.
		//
		// `holder.proto` states this as a guarantee: an erased holder "cannot
		// be read, cannot be changed, and **cannot authenticate**". It states
		// it as a consequence of the wall -- *every read is narrowed by this
		// column* -- and that was true of the read `auth` makes and not of this
		// one. A credential is found by naming its holder, and a reference
		// composed through an edge narrowed nothing, so the row came back and
		// the password verified.
		//
		// Fixed in the generator as well (protoc-gen-orm-ent, "a reference
		// reaches only the rows that are still there"), and asserted here
		// because this is the read the guarantee is about. A sentence that is
		// true only because of how somebody else composes a predicate is a
		// sentence that stops being true without anything here changing.
		by.Burn(secret)

		return no(), nil, nil
	}

	if until := v.GetDateUnlocked(); until != nil && until.AsTime().After(time.Now()) {
		// Not compared, and nothing written. An attempt that was never going to
		// be answered must not move the expiry, or one continuous stream of
		// guesses keeps the account closed for as long as it lasts.
		//
		// It does not make the account un-lockable by somebody else, and
		// nothing here can: ten wrong guesses every [LockFor] will close it
		// again, which is what locking by name costs; the package comment says
		// why that is accepted.
		//
		// **Burned**, though nothing is compared, as every other refusal
		// here is. This answered before any hashing -- a millisecond where a
		// name nobody has takes thirty -- and that is the lock said by the
		// clock, to a caller the answer is kept from: roster's own sign-in is
		// public and folds a lock into *no* on purpose, and whoever timed the
		// eleventh wrong password knew the name was somebody's (#275).
		by.Burn(secret)

		return app.VouchVerifyResponse_builder{DateUnlocked: until}.Build(), nil, nil
	}

	ok, step, err := by.Compare(v.GetSecret(), secret, v.GetLastStep())
	if err != nil {
		// A row this cannot read is this deployment's problem and not the
		// caller's, and answering "no" would hide it behind somebody being
		// told their own password is wrong.
		return nil, nil, status.Error(codes.Internal, "the stored verifier cannot be read")
	}
	if !ok {
		res, err := s.failed(ctx, v)

		return res, nil, err
	}

	// A domain's person, whose tenant says they sign in through their
	// domain's connection only ([Routed]): what `password: false` does to
	// everybody ([Offers]), done to them.
	//
	// **Asked only now that the secret has held**, which is the one way it
	// differs from that: whether somebody is a domain's person is a fact
	// about them, and it is told to nobody who does not hold their secret.
	// And answered as a wrong secret is, which is what it costs too -- the
	// comparison has been made, and the attempt is counted as a wrong one
	// ([Server.failed]), so neither the answer nor its time says which it
	// was. A tenant that has not said so pays nothing: the setting is read
	// off the tenant this read already holds.
	if kindOf(kind) == KindPassword {
		r, err := Routed(ctx, s.open, whose.GetTenant(), whose.GetId())
		if err != nil {
			return nil, nil, err
		}
		if r.Holds() {
			res, err := s.failed(ctx, v)

			return res, nil, err
		}
	}

	// The step is spent first, and only the caller that spent it goes on:
	// [Server.claim].
	v, mine, err := s.claim(ctx, v, step)
	if err != nil {
		return nil, nil, err
	}
	if !mine {
		return no(), nil, nil
	}

	// And now the part that is not a yes or a no: what else this person could
	// prove. `answer` mints a continuation when there is something, and sets
	// `ok` when there is not -- the two are mutually exclusive, which is what
	// keeps a caller that has never heard of second factors failing closed.
	//
	// # A caller with no frame is answered the same, less the handle
	//
	// `init`, a command at the box, a test: nobody a continuation could be
	// minted for, so none is. What is proved and what is left are still said,
	// and `ok` still means there is nothing left.
	//
	// It did not. This branch answered `ok` to a **first** factor -- *the
	// secret matched* rather than *the sign-in is finished* -- which is the
	// second meaning `vouch.proto` says the field must never have, on the
	// argument that nothing in a deployment reached it: every caller that got
	// this far held a key or a certificate. `AuthService/SignIn` is public and
	// holds neither, and roster's own sign-in minted a session on that `ok`
	// for somebody with an authenticator app (#275). A door of roster's own
	// says who it is ([Server.VerifyAt]); whatever else arrives with no frame
	// fails closed.
	issuer, err := issuerOf(ctx)
	if err != nil {
		issuer = pdid.Nil
	}

	// Held where a tenant says a password is no way in on its own, which a
	// password is the one kind here that begins an attempt by ([Begins]).
	res, err := s.answer(ctx, v.GetHolder(), []string{kindOf(kind)}, v.GetId(), issuer, kindOf(kind) == KindPassword)
	if err != nil {
		return nil, nil, err
	}

	if err := s.passed(ctx, v, step, res.GetOk()); err != nil {
		return nil, nil, err
	}
	if !res.GetOk() {
		// Half way. Nothing may be minted from this, which is what the nil
		// credential says to [Server.Delegate].
		return res, nil, nil
	}

	return res, v, nil
}

// Set writes a secret, hashing it here.
//
// It runs behind the wall, so who may do it is the ordinary question and gets
// the ordinary answer.

// failed counts an attempt, and closes the account when there have been enough.
//
// # Every one is counted
//
// It is a compare-and-swap: two attempts arriving together read the same
// count, one writes, and the other is refused its write. This took a refusal
// as counted -- *a real under-count, left this way because the alternative,
// forcing past the version, has the same under-count and gives up the locking
// as well* -- and left a burst to `grpcx.Limit`, which counts by the caller's
// tenant, has nothing to count a public sign-in by, and is off unless a
// deployment sets it. So a hundred and twenty wrong passwords, forty at a
// time, were six, and whoever sent their guesses side by side was held to no
// lockout at all (#275).
//
// There was a third way. The swap stays, and a write that loses reads the row
// again and counts on what is there now: each round one of those waiting
// lands, so after as many rounds as close an account it is closed, and
// whoever is still waiting finds it so and has nothing left to count.
//
// What this does not bound is the answers already being compared when the
// lock lands, which is as many as the deployment compares at once.
func (s *Server) failed(ctx context.Context, v *app.Credential) (*app.VouchVerifyResponse, error) {
	// As many tries as there can be writes ahead of this one before the
	// account is closed, and one more.
	for range max(int(s.lockout.Failures), 1) + 1 {
		res, counted, err := s.count(ctx, v)
		if err != nil || counted {
			return res, err
		}

		// Somebody else wrote this instant. What is there now?
		v, err = s.open.Credential().Get(ctx, app.CredentialGetRequest_builder{
			Ref: app.CredentialRef_builder{Id: v.GetId()}.Build(),
			Select: app.CredentialSelect_builder{
				Failures:     z.Ptr(true),
				DateUnlocked: z.Ptr(true),
				DateUpdated:  z.Ptr(true),
			}.Build(),
		}.Build())
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return no(), nil
			}

			return nil, err
		}
		if until := v.GetDateUnlocked(); until != nil && until.AsTime().After(time.Now()) {
			// Closed by the ones ahead of this. Said, as the answer that
			// closed it was.
			return app.VouchVerifyResponse_builder{DateUnlocked: until}.Build(), nil
		}
	}

	// Never landed, which is a row written more often than this could keep up
	// with. Answering "no" is right, and an error would be worse than the lost
	// count: it turns people mistyping at once into a request that failed
	// rather than one that was refused.
	return no(), nil
}

// count is one try at [Server.failed]'s write, and whether it landed.
func (s *Server) count(ctx context.Context, v *app.Credential) (*app.VouchVerifyResponse, bool, error) {
	n := v.GetFailures() + 1

	patch := app.CredentialPatchRequest_builder{
		Ref:         app.CredentialRef_builder{Id: v.GetId()}.Build(),
		Failures:    z.Ptr(n),
		DateUpdated: v.GetDateUpdated(),
	}

	res := no()
	if n >= s.lockout.Failures {
		// As the store keeps it (`internal/moment`), so that the moment a
		// caller is told is the one a read of the row gives.
		until := timestamppb.New(moment.Of(time.Now().Add(s.lockout.For)))
		patch.DateUnlocked = until

		// The count starts again, so that the lock expiring gives a full set of
		// attempts rather than one -- otherwise every later mistake re-locks
		// immediately and the account is effectively gone.
		patch.Failures = z.Ptr(int32(0))

		res = app.VouchVerifyResponse_builder{DateUnlocked: until}.Build()
	}

	if _, err := s.open.Credential().Patch(ctx, patch.Build()); err != nil {
		if raced(err) {
			return nil, false, nil
		}

		return nil, false, err
	}

	return res, true, nil
}

// raced is a write that lost a compare-and-swap.
func raced(err error) bool {
	switch status.Code(err) {
	case codes.Aborted, codes.FailedPrecondition, codes.NotFound:
		return true
	default:
		return false
	}
}

// passed clears what earlier mistakes left behind, and writes nothing when
// there is nothing to clear.
//
// The check is not an optimisation. Every successful sign-in would otherwise be
// a write -- a row version bumped, an audit entry, a watch event -- for a fact
// that did not change.
// `done` is whether the whole sign-in finished, which is not the same as
// whether this factor did.
//
// It decides whether the counter is cleared, and getting that wrong is a real
// hole rather than an inefficiency. The counter exists so that guessing costs
// something, and D21's fourth condition meters a **second** factor against the
// row the **first** one used -- so if passing the first factor cleared that row,
// every wrong code would be paid for by a fresh first factor that cleared the
// bill. Found by a test that guessed ten codes and watched the password stay
// open.
//
// So: somebody who has proved they can sign in is not the person the lockout
// was protecting against, and somebody who has proved one of two things has not
// proved that yet.
func (s *Server) passed(ctx context.Context, v *app.Credential, step int64, done bool) error {
	clears := done && (v.GetFailures() != 0 || v.GetDateUnlocked() != nil)
	moves := step > v.GetLastStep()

	// A step that has to be spent is a write whatever else is true, and it is
	// the one write on this path that is not an optimisation to skip: D20 puts
	// replay in roster's half, and the row is the only place a spent code can
	// be recorded.
	if !clears && !moves {
		return nil
	}

	patch := app.CredentialPatchRequest_builder{
		Ref:         app.CredentialRef_builder{Id: v.GetId()}.Build(),
		DateUpdated: v.GetDateUpdated(),
	}
	if clears {
		patch.Failures = z.Ptr(int32(0))
		patch.DateUnlockedNull = z.Ptr(true)
	}
	if moves {
		patch.LastStep = z.Ptr(step)
	}

	_, err := s.open.Credential().Patch(ctx, patch.Build())
	if raced(err) {
		// Another request got there first, and for the counter that is the
		// same outcome. The step is not left to this: [Server.claim] has
		// already written it, and answered whether this caller did.
		return nil
	}

	return err
}

// claimTries is how many times [Server.claim] reads a row again because a
// write landed between its read and its own.
const claimTries = 4

// claim records a step as spent, and answers whether **this** call is the one
// that spent it -- with the row as it is now, for whatever is written next.
//
// # It used to be taken for granted
//
// A spent step is written by compare-and-swap, in [Server.passed], and one
// that lost was taken as written: *the request that won wrote the same step or
// a later one -- two attempts with one code cannot both be the winner*. The
// first half is true and the second did not follow. The one that lost went on
// to answer as the one that won had, so a single code presented on two
// attempts in the same instant finished both -- which is the replay D20 puts
// in roster's half, in the one shape a sequential check cannot see. And a
// write of any other kind landing in between -- a wrong answer counted, an
// unlock -- lost the step altogether, and the code worked again until its
// window closed (#275).
//
// So it is the row that answers, as it is for an attempt ([Server.spend]): a
// write that loses reads again, and a step already there is somebody else's.
// One that cannot be written is refused rather than accepted unrecorded.
//
// A secret with no step -- a password, a key that counts nothing -- has
// nothing to claim, and is everybody's who presents it.
func (s *Server) claim(ctx context.Context, v *app.Credential, step int64) (*app.Credential, bool, error) {
	if step <= v.GetLastStep() {
		// Nothing to move. The comparison has already refused a step at or
		// behind the one on the row, so this is a secret that has none.
		return v, true, nil
	}

	for range claimTries {
		got, err := s.open.Credential().Patch(ctx, app.CredentialPatchRequest_builder{
			Ref:         app.CredentialRef_builder{Id: v.GetId()}.Build(),
			LastStep:    z.Ptr(step),
			DateUpdated: v.GetDateUpdated(),
		}.Build())
		if err == nil {
			// The row as it is now, so that what is written next -- the count
			// being cleared -- is written against this version.
			next := proto.CloneOf(v)
			next.SetLastStep(step)
			next.SetDateUpdated(got.GetDateUpdated())

			return next, true, nil
		}
		if !raced(err) {
			return nil, false, err
		}

		at, err := s.open.Credential().Get(ctx, app.CredentialGetRequest_builder{
			Ref: app.CredentialRef_builder{Id: v.GetId()}.Build(),
			Select: app.CredentialSelect_builder{
				LastStep:     z.Ptr(true),
				Failures:     z.Ptr(true),
				DateUnlocked: z.Ptr(true),
				DateUpdated:  z.Ptr(true),
			}.Build(),
		}.Build())
		if err != nil {
			if status.Code(err) == codes.NotFound {
				return nil, false, nil
			}

			return nil, false, err
		}
		if step <= at.GetLastStep() {
			// Spent, by whoever got there first.
			return nil, false, nil
		}

		next := proto.CloneOf(v)
		next.SetLastStep(at.GetLastStep())
		next.SetFailures(at.GetFailures())
		next.SetDateUpdated(at.GetDateUpdated())
		if u := at.GetDateUnlocked(); u != nil {
			next.SetDateUnlocked(u)
		} else {
			next.ClearDateUnlocked()
		}
		v = next
	}

	// Never landed. Refused, since accepting it is accepting a code nothing
	// records as used.
	return nil, false, nil
}

// signable is the same at a password, a provider and a mailed link.
// Each read selects the holder's two bounds, suspension and tenant closure.
func signable(h *app.Holder) bool {
	return h.InWindow(time.Now()) && h.GetDateDisabled() == nil && h.GetTenant().GetDateClosed() == nil
}

// no is the answer to everything that is not somebody proving themselves.
func no() *app.VouchVerifyResponse { return app.VouchVerifyResponse_builder{}.Build() }

func kindOf(v string) string {
	if v == "" {
		return KindPassword
	}

	return v
}

// tenantOf is the tenant a request is about: the one it named, or -- when it
// named none -- the caller's own.
//
// # Why a caller need not name its own tenant
//
// A front door holds one key per tenant it fronts and calls with the key of
// whichever one the host resolved to, so the tenant is already on the request
// twice: once in the credential, once in the field. Since `Verify` began
// checking that the two agree, the field is a restatement -- and one an app has
// to keep in step with its own key selection, which is a second thing to get
// right for no second guarantee. Left out, there is one: pick the right key.
//
// It stays available and it has to. An `rk_` is not inside a tenant and neither
// is an unframed caller -- `roster vouch verify`, the sandbox, the admin port --
// so for them the field is the only thing that says which operator, and naming
// none is still the error it was.
//
// A caller that names one anyway is not trusted more for it: the walled read in
// [Server.verify] answers for the key either way, so a field that disagrees with
// the credential resolves to nobody.
//
// # What somebody typed is folded
//
// The tenant's alias here and the alias in [refOf] are what a person typed
// into a form, as an address is, and an address has always been folded before
// it is looked for ([Server.byAddress]). These two were looked for as typed: a
// password that was right was refused for `Alice` and for `Contoso`, and
// accepted for `Alice@Contoso.Example`. A row's alias is in small letters or
// it was not written (`server/core`, `spelled`), so there is one row a typed
// name can mean, and it is found. Here and not in a reference anywhere else:
// what a program names, it names exactly.
func tenantOf(w *app.VouchWho, ctx context.Context) *app.TenantRef {
	if v := w.GetTenant().GetId(); len(v) > 0 {
		return app.TenantRef_builder{Id: v}.Build()
	}
	if v := front.Alias(w.GetTenant().GetAlias()); v != "" {
		return app.TenantRef_builder{Alias: z.Ptr(v)}.Build()
	}

	f, ok := frame.From(ctx)
	if !ok || f.Tenant.IsZero() {
		return nil
	}

	return app.TenantRef_builder{Id: f.Tenant.Bytes()}.Build()
}

// refOf is the holder a request named, and it refuses one that named two ways.
//
// Refused rather than resolved in some order: a caller that filled in both an
// identifier and a name has not decided which it means, and picking one for
// them makes the answer depend on a precedence rule nothing states.
//
// `in` is [tenantOf]: what the request named, or the caller's own tenant when it
// named nothing. Nil is a caller that is in no tenant and named none.
func refOf(w *app.VouchWho, in *app.TenantRef) (*app.HolderRef, error) {
	id := w.GetId()

	// Folded, as [tenantOf] folds the tenant and for its reason.
	alias, address := front.Alias(w.GetAlias()), w.GetAddress()
	named := len(w.GetTenant().GetId()) > 0 || front.Alias(w.GetTenant().GetAlias()) != ""

	byId := len(id) > 0
	bySlug := alias != ""
	byAddress := address != ""

	switch {
	case byId && (bySlug || byAddress || named),
		bySlug && byAddress:
		// Against what the request **named**, not against `in`: a caller whose
		// own tenant was filled in for it has not named two ways of finding
		// anybody, and refusing an `id` because the caller happens to be inside
		// a tenant would refuse every front door that sends one.
		return nil, status.Error(codes.InvalidArgument,
			"who: named more than one way of finding somebody; exactly one of them is meant")

	case byAddress:
		// Not a `HolderRef` at all, which is the shape of the thing: an
		// address names an `Email` row and the person is what that row hangs
		// off. So it is looked up rather than referred to, one step earlier,
		// and this answers nil to say so.
		if in == nil {
			return nil, status.Error(codes.InvalidArgument,
				"who: an address is looked up within a tenant, and none was named by a caller that is in none")
		}

		return nil, nil

	case byId:
		k, err := pdid.From(id)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "who.id: %s", err)
		}

		return app.HolderRef_builder{Id: k.Bytes()}.Build(), nil

	case bySlug || named:
		if in == nil || alias == "" {
			return nil, status.Error(codes.InvalidArgument,
				"who: a name is a tenant and an alias; the alias is always the request's, and the tenant is the caller's own unless it is in none")
		}

		return app.HolderRef_builder{
			Slug: app.HolderRefBySlug_builder{
				Alias:  z.Ptr(alias),
				Tenant: in,
			}.Build(),
		}.Build(), nil

	default:
		return nil, status.Error(codes.InvalidArgument, "who: names nobody")
	}
}

// byAddress is the person an address names, within a tenant.
//
// # Why it is two reads and not one
//
// The tenant arrives as a name -- what a front door read off a hostname, or
// what a form's selector said -- and the index is over the identifier. So the
// tenant is resolved first and the address second, and neither read is one this
// service can skip.
//
// It is worth knowing what that costs on the sign-in path, and worth knowing
// what it buys: `Email` is unique on `(tenant, address)`, so the second read is
// one indexed row rather than a scan, and it can only ever answer with one
// person. F7 was open for exactly as long as that was not true.
//
// # Every refusal here is NotFound
//
// A tenant nobody serves, a domain nobody uses, an address nobody has: one
// answer, and the caller above burns an argon2 comparison over it. Told apart,
// this would answer *is there an account here* faster and more exactly than any
// timing difference could.
func (s *Server) byAddress(ctx context.Context, tenant *app.TenantRef, address string) (*app.HolderRef, error) {
	t, err := s.open.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    tenant,
		Select: app.TenantSelect_builder{}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	v, err := s.open.Email().Get(ctx, app.EmailGetRequest_builder{
		Ref: app.EmailRef_builder{
			At: app.EmailRefByAt_builder{
				TenantId: t.GetId(),
				// The same normalisation the write is held to, from the same
				// function: a lookup that lowers against a column that does
				// not is an index comparing strings this never compares.
				Address: z.Ptr(front.Address(address)),
			}.Build(),
		}.Build(),
		Select: app.EmailSelect_builder{
			// The stamp, because an address names somebody only once something
			// has checked it. See below.
			DateVerified: z.Ptr(true),
			Holder:       app.HolderSelect_builder{}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	h := v.GetHolder()
	if h == nil || len(h.GetId()) == 0 {
		return nil, status.Error(codes.NotFound, "no such address")
	}

	// And nobody has checked it, which is one answer with the two above for the
	// reason they are one answer -- and is the sentence `date_verified` exists for.
	//
	// It was not read here, and that is what made an address **squattable**.
	// `Email.Add` is guarded by `mayWriteAWayIn`, which passes for your own row,
	// so anybody could write any address onto themselves; the unique index then
	// meant the rightful holder was refused; and this lookup resolved the
	// squatter. Nothing was taken -- a recovery link goes to the mailbox either
	// way -- but a name the real holder cannot have, refused with *somebody has
	// it*, is `host.proto` § *Why a hostname is not checked* one medium along, and
	// #42 is the paragraph that stopped being true there.
	//
	// So the rule is the one #42 settled, said about an address: a name that
	// resolves somebody may only be taken by proof. An unproved row now resolves
	// nobody, and `Email.Claim`'s claim shape is what stops it blocking anybody
	// either.
	//
	// **What it costs**, and it is real: somebody whose only address came from a
	// directory that sent no `email_verified` cannot sign in by it or ask for a
	// recovery link at it. Which is the honest answer -- roster has nobody's word
	// that the mailbox is theirs -- and the road out is the one that was always
	// there: they prove it from the account page, and `Email.Attest` stamps it the
	// moment a directory does start saying so.
	if v.GetDateVerified() == nil {
		return nil, status.Error(codes.NotFound, "no such address")
	}

	return app.HolderRef_builder{Id: h.GetId()}.Build(), nil
}
