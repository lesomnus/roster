package vouch

import (
	"bytes"
	"context"
	"time"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/gate"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/quote"
)

// Delegate is [Server.Verify], and on a yes it mints a credential for the
// person it just proved.
//
// D23 is the gap: nothing let a product app ask roster a question **as**
// somebody it had signed in, and the two obvious ways -- the app's own key,
// which sees every tenant, and the app filtering its own reads, which is what
// D17 called *the kind of thing that leaks by being forgotten* -- are both
// refused there.
//
// # The order of what happens here is the design
//
// What the caller may mint is checked **first**, before the person is even
// looked up. Run after the comparison, a caller that asked for more than it
// holds would get one answer for a wrong password and another for a right one:
// D14 spent real effort making every refusal cost the same, and a status code
// that differs is worse than a clock that does, because it is exact rather than
// statistical.
//
// So: the request is refused or it is not, identically for a stranger and for
// somebody real; then the secret is compared exactly as `Verify` compares it,
// through the same function, with the same lockout count; then, and only on a
// yes, a row is written.
//
// # It writes on the sign-in path, and that is a cost
//
// `passed` goes out of its way not to write on a successful verify -- *every
// successful sign-in would otherwise be a write, for a fact that did not
// change*. This puts one back: a row, a version, an audit entry and a watch
// event per delegated sign-in. It is the price of the credential existing at
// all, it is why `keys.Sweep` is not optional, and it is a reason to call
// `Verify` instead where no delegation is wanted.
func (s *Server) Delegate(ctx context.Context, req *app.VouchDelegateRequest) (*app.VouchDelegateResponse, error) {
	// The shape of the request first, because it is not about anybody: a
	// caller that named two ways of proving somebody has not decided, and
	// telling them so cannot say anything about who exists.
	if req.GetContinuation() != "" && req.GetWho() != nil {
		return nil, status.Error(codes.InvalidArgument,
			"named both somebody and a continuation; exactly one of them is meant")
	}

	methods := req.GetMethods()
	if len(methods) == 0 {
		return nil, status.Error(codes.InvalidArgument,
			"methods: a delegation that allows nothing opens no door")
	}
	if err := s.mayDelegate(ctx, methods); err != nil {
		return nil, err
	}

	issuer, err := issuerOf(ctx)
	if err != nil {
		return nil, err
	}

	// Either way of proving somebody, and exactly one of them.
	//
	// The continuation form is what makes a two-step sign-in end in a token
	// without a second argon2 comparison and without minting for somebody
	// nobody just proved -- the two things this method's own comment refuses.
	// It is safe here for the reason it is not safe in general: a continuation
	// is single-use, alive for minutes, and belongs to the caller spending it.
	var (
		res *app.VouchVerifyResponse
		v   *app.Credential
	)
	switch handle := req.GetContinuation(); {
	case handle != "":
		res, v, err = s.step(ctx, handle, req.GetKind(), req.GetName(), req.GetSecret())

	default:
		res, v, err = s.verify(ctx, req.GetWho(), req.GetKind(), req.GetName(), req.GetSecret())
	}
	if err != nil {
		return nil, err
	}
	if v == nil {
		// Every refusal, unchanged -- and every answer that is only **half** a
		// sign-in, which carries its continuation and no token. A caller
		// reading `verified.ok` reads the same field either way, and one that
		// gates on the token gates on the thing that is actually a credential.
		return app.VouchDelegateResponse_builder{Verified: res}.Build(), nil
	}

	// Proved now: the last secret of the sign-in was checked a moment ago.
	return s.mint(ctx, res, v.GetHolder(), issuer, methods, req.GetDateExpired(), time.Now())
}

// mint is the credential a finished sign-in answers with.
//
// One function rather than two, because [Server.Redeem] finishes a sign-in the
// same way and a second copy is a second set of rules about who it is for and
// how long it lives. `authenticated` is when the person proved who they are,
// which the delegation carries (`Delegation.date_authenticated`); zero is a
// sign-in that cannot say.
func (s *Server) mint(ctx context.Context, res *app.VouchVerifyResponse, h *app.Holder, issuer pdid.Id, methods []string, until *timestamppb.Timestamp, authenticated time.Time) (*app.VouchDelegateResponse, error) {
	// A second factor or a provider handoff may have crossed the cutoff.
	// Delegation use checks the then-current window too, so an extension
	// made before expiry can preserve an otherwise live delegation.
	if !h.InWindow(time.Now()) {
		return nil, status.Error(codes.PermissionDenied, "not to sign in")
	}
	who, err := pdid.From(h.GetId())
	if err != nil {
		return nil, err
	}
	expires := time.Now().Add(keys.DelegateFor)
	if u := until; u != nil {
		expires = u.AsTime()
		if !expires.After(time.Now()) {
			return nil, status.Error(codes.InvalidArgument,
				"expires: a delegation cannot have already expired")
		}
	}

	token, row, err := keys.Delegate(ctx, s.open, keys.Delegated{
		Holder:        who,
		Issuer:        issuer.Bytes(),
		Methods:       methods,
		For:           time.Until(expires),
		Authenticated: authenticated,
	})
	if err != nil {
		return nil, err
	}

	return app.VouchDelegateResponse_builder{
		Verified: res,

		// The row's expiry and not the one computed above. They differ by the
		// microseconds it took to write, and answering with the number that was
		// actually stored is the difference between a caller knowing when this
		// stops working and a caller knowing what somebody meant.
		Token:       token,
		DateExpired: row.GetDateExpired(),
	}.Build(), nil
}

// mayDelegate refuses a caller minting wider than itself.
//
// The escalation is real and is not about the person: a delegation is bounded
// by what its holder may do, so it can never reach past them -- but an app
// allowed only to check passwords could mint one carrying
// `/roster.HolderService/Erase` and then use it through somebody who may erase.
// It would have gained, through a person, a method it may not itself call.
//
// # What a caller may call is two questions, and both are asked
//
// The **credential's** list, which is the grant on the frame: a key's `methods`
// column, applied by the interceptor. And what **whoever the credential is**
// may call, which the gate answers on every call from their bindings.
//
// Only the first was asked, on the reading that the caller is a machine with a
// key and its list is what bounds it. That is a deployment key calling as
// itself, which holds nothing else. It is not a deployment key sent with
// `roster-at`: that one is answered as the holder a tenant nominated, and its
// frame's grant is `frame.Whole()` -- *whatever that holder may do, which their
// bindings decide on every call* (`keys.At`). So for the shape every
// roster-hosted front door calls in, the list said everything and nothing asked
// the bindings: an app a tenant bound `Verify` and `Delegate` was handed a
// delegation for `/roster.*/*` (#276). A tenant's own key was the same hole
// from the other side, its list asked and its holder never.
//
// The second is asked of the gate itself rather than read again here
// ([WithGate]): it is the question *may this caller call that*, word for word,
// and a second reading of bindings is a second answer to it. So what nobody
// needs a role for is handed on with no role -- `MeService/Get`, which is the
// whole of a Login App's delegation -- and a deployment key calling as itself
// is still bounded by its list alone, because that is what the gate says of
// one.
//
// It is still **not** `server/core/escalate.go`'s rule. `mayGrant` guards a row
// that hands permissions to somebody else, and reads what may be passed on.
// This hands nobody anything they do not hold: it narrows a person to a list,
// and asks only that the list is one the app could have called.
//
// # How hard it bites
//
// As hard as the caller is narrow, by either reading. `auth.Plain` and mTLS
// carry `frame.Whole`, because a header and a certificate have nowhere to put
// an attenuation, and what bounds a caller there is what they are bound.
//
// A request with no frame at all is the deployment's own work in this process,
// which is `mayGrant`'s reading of the same case and the same answer. A frame
// and no gate is a stack assembled without one, and it refuses: it cannot say
// what the caller may call.
func (s *Server) mayDelegate(ctx context.Context, methods []string) error {
	// And a list is one, before any of it is asked: what follows asks the gate
	// an entry at a time, and what comes after that checks a password or
	// spends a link, for a list the store would then refuse ([keys.Listed]).
	if err := keys.Listed("methods", methods); err != nil {
		return err
	}

	f, ok := frame.From(ctx)
	if !ok {
		return nil
	}

	// As the credential named it ([keys.Named]): a key may end itself
	// whatever its list says, and that is not something it hands out.
	named := keys.Named(f)
	for _, m := range methods {
		if !named.Allows(m) {
			return status.Errorf(codes.PermissionDenied,
				"methods: you may not call %s, so you may not hand it out", quote.Sent(m))
		}
	}

	if s.gate == nil {
		return status.Error(codes.PermissionDenied,
			"methods: this server cannot say what you may call, so it will not let you hand anything out")
	}
	for _, m := range methods {
		err := s.gate.May(ctx, gate.Call{
			Actor: f.Actor, Tenant: f.Tenant, Name: f.Name, Row: f.Row,
			Action:  m,
			Account: f.Account, AsAccount: f.AsAccount(),
		})
		if status.Code(err) == codes.PermissionDenied {
			// In this rule's words and not the gate's, which are about a call
			// that was made: nothing here was called.
			return status.Errorf(codes.PermissionDenied,
				"methods: you may not call %s, so you may not hand it out", quote.Sent(m))
		}
		if err != nil {
			return err
		}
	}

	return nil
}

// doorKey is where [Server.VerifyAt], [Server.ContinueAt] and [Server.EnrolAt]
// say which door of roster's own is asking, for [issuerOf] to read.
type doorKey struct{}

// VerifyAt is [Server.Verify] asked by a door of roster's own rather than by a
// caller: `AuthService/SignIn`, which is public, so that nothing about the
// request says who is asking.
//
// # Why a door says who it is
//
// An attempt is minted for whoever asked and spent by nobody else
// (`continuation.proto`, D21's third condition), and *whoever asked* is the
// frame's actor. A public method has none. So the door names itself: `door` is
// what the attempt is issued to, and [Server.ContinueAt] with the same `door`
// is the only thing that spends it -- not a key, whose actor is a row of
// another kind, and not another door.
//
// It is a Go call and takes the door as an argument, as `keys.Delegate` takes
// who a delegation is for: nothing arriving on the wire can say it is one.
func (s *Server) VerifyAt(ctx context.Context, door pdid.Id, req *app.VouchVerifyRequest) (*app.VouchVerifyResponse, error) {
	if door == pdid.Nil {
		return nil, status.Error(codes.Internal, "a door that asks says which door it is")
	}

	return s.Verify(context.WithValue(ctx, doorKey{}, door), req)
}

// ContinueAt is [Server.Continue] for an attempt [Server.VerifyAt] began, at
// the same door.
func (s *Server) ContinueAt(ctx context.Context, door pdid.Id, req *app.VouchContinueRequest) (*app.VouchVerifyResponse, error) {
	if door == pdid.Nil {
		return nil, status.Error(codes.Internal, "a door that asks says which door it is")
	}

	res, err := s.Continue(context.WithValue(ctx, doorKey{}, door), req)
	if err != nil {
		return nil, err
	}

	return res.GetVerified(), nil
}

// EnrolAt is [Server.Enrol] for an attempt [Server.VerifyAt] began, at the
// same door: `AuthService/Enrol`, which is public as `AuthService/SignIn` is,
// so the door names itself by the rule [Server.VerifyAt] gives.
func (s *Server) EnrolAt(ctx context.Context, door pdid.Id, req *app.VouchEnrolRequest) (*app.VouchEnrolResponse, error) {
	if door == pdid.Nil {
		return nil, status.Error(codes.Internal, "a door that asks says which door it is")
	}

	return s.Enrol(context.WithValue(ctx, doorKey{}, door), req)
}

// issuerOf is who the delegation is being minted for, or revoked by.
//
// A door of roster's own first, where one said it is asking: see
// [Server.VerifyAt].
//
// The frame's actor, which for a deployment key is the **key row** rather than
// the service holding it -- `cmd.Resolver` reads one with an empty select and
// never learns the holder. D25 took that deliberately: rotating an app's key
// invalidates the delegations it issued, and a caller whose credential has been
// replaced is not obviously the same caller.
//
// A call with no frame cannot mint one. `keys.Delegate` refuses an empty issuer
// for a reason that applies here first: two empty slices compare equal, so a
// delegation bound to nobody would match a caller who could not be named. In
// this process there is `keys.Delegate` itself, which is a Go call and says who
// it is for.
func issuerOf(ctx context.Context) (pdid.Id, error) {
	if door, ok := ctx.Value(doorKey{}).(pdid.Id); ok && door != pdid.Nil {
		return door, nil
	}

	f, ok := frame.From(ctx)
	if !ok || f.Actor == pdid.Nil {
		return pdid.Nil, status.Error(codes.Unauthenticated,
			"a delegation is minted for whoever asked, and nothing here said who that is")
	}

	return f.Actor, nil
}

// Accept mints for somebody a front door has already checked, and checks
// nothing itself.
//
// # What it is, in one line
//
// [Server.Delegate] without the proof. Everything after the proof is shared --
// the bound on `methods`, the issuer the delegation is tied to, the expiry, the
// row -- because those were never facts about how somebody was checked.
//
// # Why roster does not do the checking
//
// `connection.proto` decided it: *using it means doing the OIDC exchange, which
// is being the relying party and is what D19 says roster is not.* The front
// door holds the client secret and verifies the signature against an issuer it
// chose; roster holds neither and would have to acquire both. So the claim
// arrives already checked and roster resolves it to a person.
//
// D23 left this open in as many words -- *exchanging an `id_token` for one is
// the obvious route and it is not designed* -- and it is the last thing that
// entry left.
//
// # The refusals it keeps, which are the ones that are not about proof
//
// A claim that reaches nobody, a person who has been disabled, a person who has
// been erased. [Server.verify] refuses all three and this refuses them too --
// not by sharing that function, which is about a secret, but by asking the same
// questions of the row.
//
// What it deliberately does **not** do is burn. D14's equal-cost rule is about
// a caller learning something from how long a refusal took, and it applies to a
// caller **guessing**. This caller proved nothing and is guessing nothing: they
// hold a grant that says roster believes them. Making them wait would be paying
// for a property nobody can use.
func (s *Server) Accept(ctx context.Context, req *app.VouchAcceptRequest) (*app.VouchDelegateResponse, error) {
	methods := req.GetMethods()
	if len(methods) == 0 {
		return nil, status.Error(codes.InvalidArgument,
			"methods: a delegation that allows nothing opens no door")
	}
	if err := s.mayDelegate(ctx, methods); err != nil {
		return nil, err
	}

	issuer, err := issuerOf(ctx)
	if err != nil {
		return nil, err
	}

	who, err := s.claimed(ctx, req.GetClaim())
	if err != nil {
		return nil, err
	}

	holder, err := pdid.From(who.GetId())
	if err != nil {
		return nil, err
	}
	tenant, err := pdid.From(who.GetTenant().GetId())
	if err != nil {
		return nil, err
	}

	// Whether this caller may hand the person on, decided **before** anything
	// is written: a refusal here leaves no delegation behind for a call that
	// was refused.
	at := front.Hostname(req.GetAt())
	if req.GetAt() != "" {
		if err := s.mayHandOn(ctx, who, at); err != nil {
			return nil, err
		}
	}

	// The same answer a finished sign-in carries, because that is what this is:
	// a caller reading `verified.ok` reads one field whichever way the person
	// was proved.
	res := app.VouchVerifyResponse_builder{
		Ok:     true,
		Holder: holder.Bytes(),
		Tenant: tenant.Bytes(),
	}.Build()

	// When the provider says it authenticated them, which is the front door's
	// to report and is all anybody here knows about that moment
	// (`VouchClaim.authenticated`).
	authenticated := time.Time{}
	if v := req.GetClaim().GetDateAuthenticated(); v != nil {
		authenticated = v.AsTime()
	}

	out, err := s.mint(ctx, res, who, issuer, methods, req.GetDateExpired(), authenticated)
	if err != nil {
		return nil, err
	}

	if req.GetAt() != "" {
		link, until, err := s.linkAt(ctx, holder, issuer, at)
		if err != nil {
			return nil, err
		}
		out.SetLink(link)
		out.SetDateLinkExpired(until)
	}

	return out, nil
}

// mayHandOn is whether a front door may mint a link for the user console at
// `at`, for somebody in `who`'s tenant. `VouchAcceptRequest.at` says what the
// two refusals are for; this is them.
func (s *Server) mayHandOn(ctx context.Context, who *app.Holder, at string) error {
	if at == "" {
		return pderr.Invalidf("at", "a name this tenant answers at")
	}

	// The tenant's decision first, because it is the one a caller cannot
	// change: a front door is named by the tenant, and until one is, nobody is
	// handed into its console -- whatever the caller may `Accept`.
	if who.GetTenant().GetConfig().GetFrontDoor() == "" {
		return status.Error(codes.FailedPrecondition,
			"at: this tenant has named no front door, so nobody is handed into its console")
	}

	// And the name has to be the tenant's own. Read through the wall, which
	// answers a name of another tenant's as no name at all for a caller inside
	// one -- and compared anyway, because a deployment key reads through no
	// wall and would be handed the row.
	h, err := s.walled.Host().Get(ctx, app.HostGetRequest_builder{
		Ref:    app.HostRef_builder{Name: z.Ptr(at)}.Build(),
		Select: app.HostSelect_builder{Tenant: app.TenantSelect_builder{}.Build()}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return pderr.Invalidf("at", "not a name this tenant answers at")
		}

		return err
	}
	if !bytes.Equal(h.GetTenant().GetId(), who.GetTenant().GetId()) {
		return pderr.Invalidf("at", "not a name this tenant answers at")
	}

	return nil
}

// claimed is the person a claim reaches, and refuses one that reaches nobody
// who could sign in.
//
// Read through the **walled** server, unlike everything `verify` reads. That is
// not an inconsistency: `verify` is unwalled because a sign-in happens before
// anybody has been resolved, and this caller is resolved before they get here
// -- they hold a grant naming this method. So the ordinary narrowing applies,
// and a front door answering for one tenant cannot present a claim about
// another.
func (s *Server) claimed(ctx context.Context, claim *app.VouchClaim) (*app.Holder, error) {
	tenant, provider, subject := claim.GetTenant(), claim.GetProvider(), claim.GetSubject()
	switch {
	case len(tenant) == 0:
		return nil, pderr.Invalidf("claim.tenant", "which tenant this front door is answering for")
	case provider == "":
		return nil, pderr.Invalidf("claim.provider", "which provider issued this")
	case subject == "":
		return nil, pderr.Invalidf("claim.subject", "who the provider said it was")
	}

	v, err := s.walled.Identity().Get(ctx, app.IdentityGetRequest_builder{
		Ref: app.IdentityRef_builder{
			Subject: app.IdentityRefBySubject_builder{
				TenantId: tenant,
				Provider: z.Ptr(provider),
				Subject:  z.Ptr(subject),
			}.Build(),
		}.Build(),
		// What the credential read asks for, and for the same reasons: the
		// tenant because a delegation names one -- and because a holder that
		// comes back without one is gone, below -- and the stamp because a
		// person who is suspended is not somebody a token gets to be. And the
		// tenant's settings, for [Server.mayHandOn]: one read either way, and
		// the alternative is a second one on a path that was reading the row
		// anyway.
		Select: app.IdentitySelect_builder{
			Holder: app.HolderSelect_builder{
				Tenant:       app.TenantSelect_builder{Config: z.Ptr(true), DateClosed: z.Ptr(true)}.Build(),
				DateDisabled: z.Ptr(true),
				DateStarted:  z.Ptr(true),
				DateExpired:  z.Ptr(true),
			}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			// Nobody arrives under this claim. Refused rather than provisioned:
			// making a person by presenting a token would turn a front door
			// into something that writes rows in a tenant by receiving one, and
			// that is a different act with a different name.
			return nil, status.Error(codes.NotFound, "no such identity")
		}

		return nil, err
	}

	who := v.GetHolder()
	if gone := len(who.GetTenant().GetId()) == 0; gone {
		// `holder.proto` states this as a guarantee -- an erased holder "cannot
		// authenticate" -- and this is the control: an erase stamps the holder
		// alone, so their identity is still here to be found by its subject.
		//
		// Erased is read as **a holder that did not come back**, as
		// [Server.row] reads a link's and `keys.signable` a token's. An edge is
		// loaded through the rows still there, so somebody erased is answered
		// as a bare reference: the identifier, and nothing of them. Every
		// holder has a tenant and this read selects it, so one with none was
		// not found.
		//
		// It asked for `date_erased` on that edge, which is a column of a row
		// that was not loaded: the check never fired. What stopped somebody
		// erased was [Server.Accept] reading their tenant next, as an
		// identifier with no bytes, which a front door saw as `Unknown` and
		// could only answer as its own failure (#279). Refused here, it is the
		// answer a claim that reaches nobody gets, and says nothing of which.
		return nil, status.Error(codes.NotFound, "no such identity")
	}
	if !signable(who) {
		// The same refusal `verify` makes, and it has to be here too: a
		// suspension that held for a password and not for a token would be a
		// suspension that depends on which door somebody came through. A
		// tenant that closed is everybody in it suspended at once.
		return nil, status.Error(codes.PermissionDenied, "not to sign in")
	}

	// And a domain's person through a connection that is not one of theirs,
	// where their tenant says its domains' people sign in through their own
	// ([Routed]). Asked of the tenant already in hand first, so a tenant that
	// has not said so pays nothing.
	//
	// `FailedPrecondition`, which is what `docs/usage/rules.md` answers a rule
	// of the tenant's with where it is not about how far the caller reaches:
	// this is about the person and their tenant's word, and the front door
	// holds `Accept` all the same. So a front door tells it from *not to sign
	// in* and from a method it lacks, which are `PermissionDenied`; and by its
	// field, `claim.provider`, from the refusal about `at` that follows it
	// ([Server.mayHandOn]). The words say through which connection, because
	// that is what the person is to be told.
	r, err := Routed(ctx, s.open, who.GetTenant(), who.GetId())
	if err != nil {
		return nil, err
	}
	if !r.Through(provider) {
		return nil, status.Errorf(codes.FailedPrecondition,
			"claim.provider: %s, and not through %s", r.Said(), provider)
	}

	return who, nil
}
