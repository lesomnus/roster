package vouch

import (
	"context"
	"encoding/base32"
	"slices"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/quote"
)

// A tenant says a password is no way in on its own
// (`TenantConfig.second_factor`), and whoever has no second factor sets one
// up in their sign-in.
//
// # The one answer roster gives about how many
//
// D21 leaves *how many are needed* to the caller, and this does not take that
// back: roster still decides no order, no prompt, no remembered browser. What
// it answers is a tenant's word about its own ways in, as `password` and
// `routed_only` are, and for their reason: every door gates on `ok`, so a rule
// one door kept would be kept by that door alone, and the account page --
// where a password is changed and an account at a provider linked -- would be
// a door a password opens.
//
// # Where it is held
//
// In [Server.answer], at the one place it would say `ok`. Held there for an
// attempt a password began. A recovery link stands where the password would,
// and what finishes it is the tenant's `recovery_link` (`recoverylink.go`):
// somebody with no second factor sets one up in its attempt only where that
// lists `totp`. Not for
// an invitation, which is good until its person has a way in -- any
// credential counts, an app nobody confirmed too ([NoWayIn]) -- so a set-up
// left half way would end it, and what it is for is choosing the password
// whose first use the rule then holds. Not for a directory's word (`Accept`,
// and the link a front door hands a browser on it, [Server.SpendAt]): what
// stands between somebody and a directory's sign-in is the directory's to ask.
//
// # Setting one up is a step of the attempt
//
// [Server.Enrol], from the continuation the rule answered. Setting it up
// anywhere else would be letting a password alone in to do it.

// second is whether a kind is a second factor: proved, it is what the rule
// asks for beside what began the attempt.
func second(kind string) bool { return !Begins(kind) }

// SecondFactor is whether a tenant says a password signs nobody in without a
// second factor beside it. A nil tenant has said nothing.
func SecondFactor(t *app.Tenant) bool { return t.GetConfig().GetSecondFactor() }

// secondFactor is [SecondFactor] of the tenant `id`, read here, at the step,
// and never taken from a caller: as [Offers] and [Routed] read theirs.
func (s *Server) secondFactor(ctx context.Context, id pdid.Id) (bool, error) {
	t, err := s.open.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Id: id.Bytes()}.Build(),
		Select: app.TenantSelect_builder{Config: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return false, err
	}

	return SecondFactor(t), nil
}

// Enrol sets an authenticator app up as a step of an attempt the tenant's
// `second_factor` holds, for somebody who has no second factor to prove.
//
// The order is the design. What is not about anybody first -- the kind, and
// whether this deployment can keep a seed at all -- refused as `Continue`
// refuses a kind it cannot check, before any attempt is looked for. Then the
// attempt, resolved as [Server.step] resolves one and **spent**, whatever is
// answered next: single use, as every step of an attempt is. Then the one
// check that matters ([Server.enrolling]), and only then the write: the app,
// and where the tenant says `recovery_codes` a set of codes beside it
// ([Server.recoveryAtSetUp]), each answered once.
func (s *Server) Enrol(ctx context.Context, req *app.VouchEnrolRequest) (*app.VouchEnrolResponse, error) {
	if req.GetKind() != KindTotp {
		// A security key's registration is a ceremony of its own, at the
		// account page, and a password is not something a phone holds.
		return nil, status.Errorf(codes.InvalidArgument,
			"kind: %s is not something set up in a sign-in; an authenticator app is totp", quote.Sent(req.GetKind()))
	}
	if s.keys.Current == "" {
		// What `CredentialService.Enrol` answers here, in its words.
		return nil, status.Error(codes.Unimplemented,
			"this deployment holds no key to wrap a seed with, so it cannot hold a second factor")
	}

	issuer, err := issuerOf(ctx)
	if err != nil {
		return nil, err
	}

	refused := app.VouchEnrolResponse_builder{Verified: no()}.Build()

	c, err := s.continuation(ctx, req.GetContinuation(), issuer)
	if err != nil {
		if status.Code(err) != codes.NotFound {
			return nil, err
		}

		// Every dead continuation, one answer: told apart, this says whether a
		// string was ever a real attempt.
		return refused, nil
	}

	// Spent whatever is answered, and only the caller that spent it goes on:
	// two set-ups from one attempt would be two seeds for one proof.
	won, err := s.spend(ctx, c)
	if err != nil {
		return nil, err
	}
	if !won {
		return refused, nil
	}

	who, ok, err := s.enrolling(ctx, c)
	if err != nil {
		return nil, err
	}
	if !ok {
		return refused, nil
	}

	holder, err := pdid.From(who.GetId())
	if err != nil {
		return nil, err
	}
	tenant, err := pdid.From(who.GetTenant().GetId())
	if err != nil {
		return nil, err
	}

	seed, err := s.enrol(ctx, holder, req.GetName())
	if err != nil {
		return nil, err
	}

	// Where the tenant lets its people keep recovery codes, a set beside the
	// app, after its row and in this step: somebody who signs in on their way
	// to an app never sees the account page. One that cannot be made is this
	// step's error, the attempt spent as it always is.
	var kept []string
	if RecoveryCodesOn(who.GetTenant()) {
		kept, err = s.recoveryAtSetUp(ctx, holder)
		if err != nil {
			return nil, err
		}
	}

	// The same attempt one step on, its one factor left the app just set up:
	// `Continue` with its first code confirms it ([Server.claim] moves its
	// step) and finishes the sign-in, and nothing there is special for it. A
	// wrong one spends this and is counted on the row the first step was,
	// which is where a wrong code at a second form is counted.
	handle, err := s.begin(ctx, holder, c.GetSatisfied(), c.GetMeteredBy(), issuer)
	if err != nil {
		return nil, err
	}

	issuedBy := req.GetIssuer()
	if issuedBy == "" {
		issuedBy = "roster"
	}

	return app.VouchEnrolResponse_builder{
		Seed: base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(seed),
		Uri:  TotpUri(issuedBy, who.GetAlias(), seed),
		Verified: app.VouchVerifyResponse_builder{
			Holder:    holder.Bytes(),
			Tenant:    tenant.Bytes(),
			Satisfied: c.GetSatisfied(),
			Available: []*app.VouchFactor{
				app.VouchFactor_builder{Kind: KindTotp, Name: req.GetName()}.Build(),
			},
			Continuation: handle,
		}.Build(),
		Codes: kept,
	}.Build(), nil
}

// enrolling is the attempt's person, where the attempt, asked again now, would
// be answered `enrol`: their tenant says `second_factor`, something that
// begins a sign-in is proved, no second factor is, they have **no confirmed
// factor** to prove, and, where a recovery link began it, the tenant lists
// `totp` among what finishes one. Anything else is false, which
// [Server.Enrol] answers as a dead continuation.
//
// The last is the check that matters. Without it, a password alone -- an
// attempt half way, with somebody's own app outstanding -- could set up an
// app beside theirs and finish with its code, walking past the factor it was
// asked for.
func (s *Server) enrolling(ctx context.Context, c *app.Continuation) (*app.Holder, bool, error) {
	satisfied := c.GetSatisfied()
	if !begun(satisfied) || slices.ContainsFunc(satisfied, second) {
		return nil, false, nil
	}

	who, err := s.open.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Id: c.GetHolder().GetId()}.Build(),
		Select: app.HolderSelect_builder{
			Alias:  z.Ptr(true),
			Tenant: app.TenantSelect_builder{Config: z.Ptr(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil, false, nil
		}

		return nil, false, err
	}
	if !SecondFactor(who.GetTenant()) {
		return nil, false, nil
	}
	if recovering(satisfied) && !slices.Contains(RecoveryLink(who.GetTenant()), KindTotp) {
		// Read now, as everything of the attempt is: a list that stopped
		// naming `totp` since the link was spent sets nothing up.
		return nil, false, nil
	}

	holder, err := pdid.From(who.GetId())
	if err != nil {
		return nil, false, err
	}
	left, err := s.factors(ctx, holder, satisfied)
	if err != nil {
		return nil, false, err
	}
	if len(left) > 0 {
		return nil, false, nil
	}

	return who, true, nil
}

// enrol writes `holder`'s `totp` called `name`, unconfirmed, as
// `CredentialService.Enrol` writes one -- the seed wrapped by this service's
// keyring -- and answers the seed.
//
// An app of theirs of that name that nobody confirmed is replaced, so that a
// set-up somebody left half way, or a first code they got wrong, is one row
// and not two. A confirmed one is not there: [Server.enrolling] found nothing
// to prove.
func (s *Server) enrol(ctx context.Context, holder pdid.Id, name string) ([]byte, error) {
	seed, err := TotpSeed()
	if err != nil {
		return nil, status.Error(codes.Internal, "a seed cannot be made just now")
	}
	stored, err := s.keys.Wrap(seed)
	if err != nil {
		return nil, status.Error(codes.Internal, "a seed cannot be stored just now")
	}

	who := app.HolderRef_builder{Id: holder.Bytes()}.Build()

	was, err := s.credentialNamed(ctx, s.open, who, KindTotp, name)
	switch {
	case status.Code(err) == codes.NotFound:
		if _, err := s.open.Credential().Add(ctx, app.CredentialAddRequest_builder{
			Holder: who,
			Kind:   KindTotp,
			Name:   name,
			Secret: stored,
		}.Build()); err != nil {
			return nil, err
		}

		return seed, nil

	case err != nil:
		return nil, err

	case !Unconfirmed(KindTotp, was.GetLastStep()):
		return nil, status.Error(codes.FailedPrecondition, "an authenticator app of that name is confirmed already")
	}

	if _, err := s.open.Credential().Patch(ctx, app.CredentialPatchRequest_builder{
		Ref:         app.CredentialRef_builder{Id: was.GetId()}.Build(),
		Secret:      stored,
		DateUpdated: was.GetDateUpdated(),
	}.Build()); err != nil {
		return nil, err
	}

	return seed, nil
}
