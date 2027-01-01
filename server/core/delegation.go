package core

import (
	"context"
	"crypto/subtle"
	"time"

	"github.com/lesomnus/payday/pdid"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/z"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/quote"
)

// coreDelegation is the layer over the generated `DelegationService`.
//
// The service is served: `Revoke`, the delete a sign-out makes with a token in
// hand, and `Get`, `List` and `Erase` beside it, so a person
// sees where they are signed in and ends one by reference. The token in
// `secret` never travels: the Secret layer (`pd.Secret`) clears it on the way
// out like every other secret, and this layer holds the rows to `mayReach`. `Add` stays closed,
// because it would take a verifier the caller chose. See
// `delegation_svc.ext.proto`.
type coreDelegation struct {
	Core
	app.DelegationServiceServer
}

func (s Core) Delegation() app.DelegationServiceServer {
	return coreDelegation{s, s.Next().Delegation()}
}

// Revoke ends a delegation the caller was issued, before its expiry.
//
// The caller is the frame's actor -- the issuer a delegation is tied to -- and
// `keys.Undelegate` finds the token, refuses to touch one this caller did not
// issue, and erases it. Everything answers the same: a token that was never
// here, expired, or somebody else's succeeds and removes nothing, so the answer
// tells whoever holds a found string nothing about it. What a caller may rely
// on is that a delegation it was issued is gone afterwards.
//
// Through `Next()`, the generated server behind this layer, which is where the
// row is and where `Erase`'s reach already narrows to what the caller can see.
func (s coreDelegation) Revoke(ctx context.Context, req *app.DelegationRevokeRequest) (*app.DelegationRevokeResponse, error) {
	f, ok := frame.From(ctx)
	if !ok || f.Actor.IsZero() {
		return nil, status.Error(codes.Unauthenticated,
			"a delegation is minted for whoever asked, and nothing here said who that is")
	}

	if err := keys.Undelegate(ctx, s.Next(), req.GetToken(), f.Actor); err != nil {
		return nil, err
	}

	return &app.DelegationRevokeResponse{}, nil
}

// delegationLifetime selects just the fields needed by keys.DelegationEnded.
func delegationLifetime() *app.DelegationSelect {
	return app.DelegationSelect_builder{
		DateExpired: z.Ptr(true),
		DateCreated: z.Ptr(true),
		Holder:      app.HolderSelect_builder{DateInvalidated: z.Ptr(true)}.Build(),
	}.Build()
}

// Get, List and Erase are served now, which the file comment above said they
// were not: what closed them was the token in the `secret` column, and the
// answer to that is the layer roster already has for every secret -- the
// Secret layer (`pd.Secret`) clears `(payday.field).secret` on the way out --
// rather than a verb of
// `MeService`'s that curates the same rows. So a person lists their own
// delegations to see where they are signed in, and erases one to end it; an
// operator does the same for somebody they reach. `Revoke` stays for the caller
// that holds a token and no reference.
//
// Ending one is a write about somebody's ways in and meets the reach rule.
// Reading where somebody is signed in is theirs, and whoever was told to read
// everybody's ([Core.mayReadOf]) -- and the app's that issued it, which is
// reading what it holds.
func (s coreDelegation) Get(ctx context.Context, req *app.DelegationGetRequest) (*app.Delegation, error) {
	read := delegationLifetime()
	read.SetIssuedTo(true)
	v, err := s.DelegationServiceServer.Get(ctx, app.DelegationGetRequest_builder{
		Ref: req.GetRef(), Select: read,
	}.Build())
	if err != nil {
		return nil, err
	}
	if f, ok := frame.From(ctx); !ok || f.Actor.IsZero() || subtle.ConstantTimeCompare(v.GetIssuedTo(), f.Actor.Bytes()) != 1 {
		holder, err := pdid.From(v.GetHolder().GetId())
		if err != nil {
			return nil, err
		}
		if err := s.mayReadOf(ctx, "ref", holder); err != nil {
			return nil, err
		}
	}

	// The ownership check already reads this holder. Reuse that read so
	// even an ID-only answer carries the status without exposing the epoch.
	out, err := s.DelegationServiceServer.Get(ctx, req)
	if err != nil {
		return nil, err
	}
	out.SetEnded(keys.DelegationEnded(v, time.Now()))
	return out, nil
}

func (s coreDelegation) List(ctx context.Context, req *app.DelegationListRequest) (*app.DelegationListResponse, error) {
	mine, err := s.onlyMine(ctx)
	if err != nil {
		return nil, err
	}
	sel := req.GetSelect()
	req = proto.CloneOf(req)
	if mine != nil {
		// Their own, whatever was asked for, as a list of keys is
		// ([coreApiKey.List]).
		fs := req.GetFilters()
		if len(fs) == 0 {
			fs = []*app.DelegationFilter{{}}
		}
		for _, f := range fs {
			if f.GetHolder() != nil {
				holder, err := s.holderOf(ctx, f.GetHolder())
				if err != nil {
					return nil, err
				}
				if err := s.mayReadOf(ctx, "holder", holder); err != nil {
					return nil, err
				}
			}
			f.SetHolder(mine)
		}
		req.SetFilters(fs)
	}

	// Load the holder edge once for the page, under the same wall. No
	// additional call per delegation and no change to the page's cursor.
	if !req.HasSelect() {
		req.SetSelect(app.DelegationSelect_builder{All: z.Ptr(true)}.Build())
	}
	proto.Merge(req.GetSelect(), delegationLifetime())

	page, err := s.DelegationServiceServer.List(ctx, req)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	for _, v := range page.GetItems() {
		v.SetEnded(keys.DelegationEnded(v, now))
		// Put back the caller's selection. By default and with all, an
		// unselected holder is its reference alone.
		if sel != nil && !sel.GetAll() {
			if !sel.GetDateExpired() {
				v.ClearDateExpired()
			}
			if !sel.GetDateCreated() {
				v.ClearDateCreated()
			}
			if !sel.HasHolder() {
				v.ClearHolder()
			}
		}
		if h := sel.GetHolder(); v.HasHolder() && !h.GetAll() && !h.GetDateInvalidated() {
			v.GetHolder().ClearDateInvalidated()
		}
	}
	return page, nil
}

func (s coreDelegation) Erase(ctx context.Context, req *app.DelegationRef) (*app.DelegationEraseResponse, error) {
	if err := s.reaches(ctx, req); err != nil {
		if status.Code(err) == codes.NotFound {
			return app.DelegationEraseResponse_builder{}.Build(), nil
		}

		return nil, err
	}

	return s.DelegationServiceServer.Erase(ctx, req)
}

// reachesOrWasIssued is [coreDelegation.reaches], or the caller being the one
// the delegation was issued to.
//
// # A delegation issued to you is yours to read
//
// Whoever it is about. `TokenService/Introspect` reads a delegation with the
// caller's frame on the context, and an app is routinely narrower than the
// person or app a delegation it was handed is about: levyan is told who Loft
// is by a token Loft exchanged for it (`Exchange`), and a product introspects
// the delegation of somebody who holds more than the product does. The reach
// rule would refuse both, and it is the wrong rule here -- it guards *seeing
// where somebody is signed in*, and a holder of the token already has the one
// row it names. The rule for presenting a delegation is the issuer binding
// (`keys.issued`), and this is the same rule for reading one: `Revoke` already
// rests on it.
func (s coreDelegation) reachesOrWasIssued(ctx context.Context, ref *app.DelegationRef) error {
	if f, ok := frame.From(ctx); ok && !f.Actor.IsZero() {
		v, err := s.DelegationServiceServer.Get(ctx, app.DelegationGetRequest_builder{
			Ref:    ref,
			Select: app.DelegationSelect_builder{IssuedTo: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare(v.GetIssuedTo(), f.Actor.Bytes()) == 1 {
			return nil
		}
	}

	return s.reaches(ctx, ref)
}

// reaches is `mayReach` on the holder of the delegation a reference names.
func (s coreDelegation) reaches(ctx context.Context, ref *app.DelegationRef) error {
	v, err := s.DelegationServiceServer.Get(ctx, app.DelegationGetRequest_builder{
		Ref:    ref,
		Select: app.DelegationSelect_builder{Holder: app.HolderSelect_builder{}.Build()}.Build(),
	}.Build())
	if err != nil {
		return err
	}
	holder, err := pdid.From(v.GetHolder().GetId())
	if err != nil {
		return err
	}

	return s.mayReach(ctx, "ref", holder)
}

// Exchange mints a delegation about the caller, issued to the app it names: a token
// one app hands another so the second can ask roster who the first is.
// `delegation_svc.ext.proto` has the argument.
//
// # What it reuses, and what it turns round
//
// [keys.Delegate] mints and stores it, and `TokenService/Introspect` already
// answers a delegation only to the caller it was issued to. What is new is
// which way round the two fields go: an ordinary delegation is *about somebody
// else, for the caller*; this is *about the caller, for somebody else*. So the
// receiver introspects and is told the caller, and the caller -- who would be
// the obvious one to leak it -- is told nothing about it at all.
//
// # The rules
//
// The caller is a holder, because the token names a holder: a deployment key as
// itself is no one in any tenant. The app is the caller's tenant's own,
// the agreement every row naming two holders is held to (`agree.go`), and
// somebody **else**.
//
// # And what it may carry
//
// This said once that no grant check was needed, because `methods` would name
// the receiver's RPCs and not roster's. Nothing made them: the row is an
// ordinary delegation, the receiver may present it beside its own key in
// `roster-as`, and roster answers that as the caller narrowed to `methods` --
// whatever they name. So a key attenuated to this one method could mint a
// token for itself allowing `/*.*/*`, present it beside the same key, and be
// answered with its holder's whole role: an attenuation undone by the
// credential it attenuates.
//
// So three refusals, each closing one leg of that:
//
//   - `methods` are held to what the caller's own credential allows, the rule
//     `Vouch.Delegate` holds its tokens to (`server/vouch`, `mayDelegate`):
//     nobody hands on what they may not call.
//   - The app is not the caller. A token for yourself proves nothing to
//     anybody, and it was the whole of the trick above.
//   - A caller acting through a delegation (`roster-as`) is refused. They are
//     the person it names only within what that person handed over, and a
//     token minted about them from it would be the same delegation renewed --
//     a fresh expiry, out of reach of anything that revokes the first.
func (s coreDelegation) Exchange(ctx context.Context, req *app.DelegationExchangeRequest) (*app.DelegationExchangeResponse, error) {
	f, ok := frame.From(ctx)
	if !ok || f.Actor.IsZero() || f.Tenant == pdid.Nil {
		return nil, status.Error(codes.FailedPrecondition,
			"a token naming the caller needs a caller in a tenant: a deployment key names one with roster-at")
	}
	if md, ok := metadata.FromIncomingContext(ctx); ok && len(md.Get(keys.HeaderActing)) > 0 {
		return nil, status.Error(codes.PermissionDenied,
			"a token naming the caller is the caller's own; one acting through a delegation may not mint another from it")
	}
	if req.GetApp() == nil {
		return nil, status.Error(codes.InvalidArgument, "app: which app in this tenant the token is for")
	}

	to, err := s.holderOf(ctx, req.GetApp())
	if err != nil {
		return nil, err
	}
	if to == f.Actor {
		return nil, pderr.Invalidf("app", "a token for yourself proves who you are to nobody; name the app it is for")
	}
	whose, err := s.tenantOfHolder(ctx, app.HolderRef_builder{Id: to.Bytes()}.Build())
	if err != nil {
		return nil, err
	}
	if err := tenantsAgree("app", whose, f.Tenant); err != nil {
		return nil, err
	}

	// As the credential named it ([keys.Named]): a key may end itself
	// whatever its list says, and that is not something it hands on.
	named := keys.Named(f)
	for _, m := range req.GetMethods() {
		if !named.Allows(m) {
			return nil, status.Errorf(codes.PermissionDenied,
				"methods: you may not call %s, so you may not hand it on", quote.Sent(m))
		}
	}

	// About the caller, so it carries the caller's own sign-in rather than
	// starting one: a token minted from a credential is not anybody proving
	// anything again (`Delegation.date_authenticated`).
	at, err := keys.Authenticated(ctx, s.Next(), f.Actor)
	if err != nil {
		return nil, err
	}

	token, v, err := keys.Delegate(ctx, s.Next(), keys.Delegated{
		Holder:        f.Actor,
		Issuer:        to.Bytes(),
		Methods:       req.GetMethods(),
		Authenticated: at,
	})
	if err != nil {
		return nil, err
	}

	return app.DelegationExchangeResponse_builder{
		Token:       token,
		DateExpired: v.GetDateExpired(),
	}.Build(), nil
}

// Issue is somebody handing an app a delegation of their own, answered once:
// the app presents its own key and this beside it in `roster-as`, and is
// answered as the person within `methods` (`delegation_svc.ext.proto`).
//
// # The rules, each where a rule of its kind already is
//
//   - **Whose** is the rule every write of a way in meets
//     ([Core.mayWriteAWayIn]): a delegation is a way into the account it is
//     of, as a key is. One's own passes it; the person is read through the
//     wall, so somebody who cannot see them cannot name them.
//   - **The app** is read past the wall, of the person's tenant and of no
//     other ([Rules.Resident]), as a key's app is: a person reads no holder
//     but themselves, and the app is somebody of their tenant all the same.
//     One of another tenant, erased, or nobody is `NotFound`, told apart by
//     nothing. The person themselves is refused: a delegation issued to whom
//     it is of is a credential for nobody else, and the trail would name one
//     party twice.
//   - **The methods** are asked of the gate, as if the person were calling
//     each ([Rules.Calls]): what a call through it is answered with is them,
//     so it narrows what they may call and adds nothing. A method they may
//     call nowhere is refused, naming it -- an app's among them, which is
//     nothing roster serves.
//   - **How long** is `delegation.life` from now at most, a day unless the
//     deployment says; none is that bound, and later is refused saying it,
//     rather than shortened without a word.
//
// It is not held to the frame's grant, which `Exchange` is: the token is
// issued to an app and not to the caller's own credential, and what it
// carries is the person's, as a key `ApiKey.Issue` mints for somebody is
// held to what they hold and not to the key that asked. So the account app,
// acting through the delegation a person signed in with, mints one for them.
func (s coreDelegation) Issue(ctx context.Context, req *app.DelegationIssueRequest) (*app.DelegationIssueResponse, error) {
	if req.GetHolder() == nil {
		return nil, status.Error(codes.InvalidArgument, "holder: whose delegation this is")
	}
	if req.GetApp() == nil {
		return nil, status.Error(codes.InvalidArgument, "app: which app in this tenant the delegation is issued to")
	}
	if len(req.GetMethods()) == 0 {
		return nil, status.Error(codes.InvalidArgument, "methods: a delegation that allows nothing opens no door")
	}
	if err := keys.Listed("methods", req.GetMethods()); err != nil {
		return nil, err
	}

	life := s.delegationLife
	if life <= 0 {
		life = DelegationLife
	}
	now := time.Now()
	until := now.Add(life)
	if v := req.GetDateExpired(); v != nil {
		switch at := v.AsTime(); {
		case !at.After(now):
			return nil, status.Error(codes.InvalidArgument, "date_expired: a delegation cannot have already expired")
		case at.After(until):
			return nil, status.Errorf(codes.InvalidArgument,
				"date_expired: a delegation handed to an app lives at most %s here (delegation.life), so it ends by %s at the latest; ask for that, or leave date_expired out",
				life, until.UTC().Format(time.RFC3339))
		default:
			until = at
		}
	}

	who, err := s.holderOf(ctx, req.GetHolder())
	if err != nil {
		return nil, err
	}
	if err := s.mayWriteAWayIn(ctx, "holder", app.HolderRef_builder{Id: who.Bytes()}.Build()); err != nil {
		return nil, err
	}
	person, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Id: who.Bytes()}.Build(),
		Select: app.HolderSelect_builder{Tenant: app.TenantSelect_builder{}.Build(),
			DateStarted: z.Ptr(true), DateExpired: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if !person.InWindow(time.Now()) {
		return nil, status.Error(codes.FailedPrecondition, "holder: outside the access period")
	}
	tenant, err := pdid.From(person.GetTenant().GetId())
	if err != nil {
		return nil, err
	}

	to, err := s.issuedTo(ctx, tenant, req.GetApp())
	if err != nil {
		return nil, err
	}
	if to == who {
		return nil, pderr.Invalidf("app",
			"the app is the person the delegation is of; name the app that is to act for them")
	}

	// A call made through a delegation is a front door acting for the person
	// (`cmd.Resolver` puts the delegation on the frame), and what it may hand
	// on is a delegation for another app: one for itself would be its own
	// delegation renewed for a day, out of reach of what ends the first.
	if f, ok := frame.From(ctx); ok {
		if d, ok := f.Row.(*app.Delegation); ok && len(d.GetIssuedTo()) > 0 && subtle.ConstantTimeCompare(d.GetIssuedTo(), to.Bytes()) == 1 {
			return nil, pderr.Invalidf("app", "the app this call came through is not handed a delegation by it")
		}
	}

	if s.rules.Calls == nil {
		return nil, status.Error(codes.PermissionDenied,
			"methods: this server cannot say what anybody may call, so it will not hand an app a delegation")
	}
	for _, m := range req.GetMethods() {
		err := s.rules.Calls(ctx, who, tenant, m)
		if status.Code(err) == codes.PermissionDenied {
			// In this rule's words and not the gate's, which are about a call
			// that was made: nothing here was called.
			return nil, status.Errorf(codes.PermissionDenied,
				"methods: whoever this delegation is of may not call %s at roster, so it may not carry it", quote.Sent(m))
		}
		if err != nil {
			return nil, err
		}
	}

	// One somebody hands an app of their own carries the sign-in they handed
	// it over with, as a key they mint does; one minted for somebody else
	// carries none, because that person proved nothing
	// (`Delegation.date_authenticated`).
	var at time.Time
	if f, ok := frame.From(ctx); ok && f.Actor == who {
		if at, err = keys.Authenticated(ctx, s.Next(), who); err != nil {
			return nil, err
		}
	}

	token, v, err := keys.Delegate(ctx, s.Next(), keys.Delegated{
		Holder:        who,
		Issuer:        to.Bytes(),
		Methods:       req.GetMethods(),
		Expires:       until,
		Authenticated: at,
	})
	if err != nil {
		return nil, err
	}

	// The hash never leaves, even here, for `ApiKey.Issue`'s reason: the
	// layer that clears `secret` clears this response too, but this handler
	// answers whoever calls it beneath the layer as well.
	v.SetSecret(nil)

	return app.DelegationIssueResponse_builder{Token: token, Delegation: v}.Build(), nil
}

// issuedTo is the app a delegation is issued to: a live holder of `tenant`,
// read past the wall where the stack can ([Rules.Resident]), and as the
// caller reads one where it cannot.
func (s coreDelegation) issuedTo(ctx context.Context, tenant pdid.Id, ref *app.HolderRef) (pdid.Id, error) {
	if _, framed := frame.From(ctx); framed && s.rules.Resident != nil {
		return s.rules.Resident(ctx, tenant, ref)
	}

	whose, err := s.tenantOfHolder(ctx, ref)
	if err != nil {
		return pdid.Nil, err
	}
	if err := tenantsAgree("app", tenant, whose); err != nil {
		return pdid.Nil, err
	}

	return s.holderOf(ctx, ref)
}
