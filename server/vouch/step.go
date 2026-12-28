package vouch

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"slices"
	"time"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// The attempt: what has been proved about somebody, part way through.
//
// D21 is the decision and `continuation.proto` is the row. This is the
// half that moves.

// PrefixContinuation is what a continuation looks like, so that one found in a
// log is recognisable and one presented in the wrong place is refused before it
// is looked up.
const PrefixContinuation = "vc_"

// ContinueFor is how long an attempt stays open.
//
// Fixed here, and there is no field for a caller to say otherwise. D25 let a
// delegation's expiry be named by whoever asked, on the grounds that D21's
// *barely alive* was an argument about a **standalone** bearer and a delegation
// is half of a pair -- and this is exactly the standalone bearer that argument
// was carved out from.
//
// Long enough to read a code off a phone, and no longer.
const ContinueFor = 5 * time.Minute

// Continue proves the next factor.
func (s *Server) Continue(ctx context.Context, req *app.VouchContinueRequest) (*app.VouchContinueResponse, error) {
	res, _, err := s.step(ctx, req.GetContinuation(), req.GetKind(), req.GetName(), req.GetSecret())
	if err != nil {
		return nil, err
	}

	return app.VouchContinueResponse_builder{Verified: res}.Build(), nil
}

// step is the whole of one further factor, and answers the way a first one
// does.
//
// The credential beside the response is the row a caller may mint from, and it
// is nil for every answer that is not a finished attempt -- so [Server.Delegate]
// cannot read one off a refusal or off a sign-in that is still half way.
func (s *Server) step(ctx context.Context, handle, kind, name string, secret []byte) (*app.VouchVerifyResponse, *app.Credential, error) {
	by, err := s.verifierOf(kind)
	if err != nil {
		return nil, nil, err
	}

	if w, ok := by.(WebAuthn); ok {
		// A security key signs **this** attempt, and an assertion over
		// anything else is not one: [ChallengeOf].
		w.Challenge = ChallengeOf(handle)
		by = w
	}

	issuer, err := issuerOf(ctx)
	if err != nil {
		return nil, nil, err
	}

	c, err := s.continuation(ctx, handle, issuer)
	if err != nil {
		if status.Code(err) != codes.NotFound {
			return nil, nil, err
		}

		// A handle that was never here, one that has been spent, one that
		// expired, one somebody else was issued, one begun before everything
		// of its holder's was ended: one answer, and it costs what a real
		// comparison costs. Told apart, this says whether a string was ever a
		// real attempt.
		by.Burn(secret)

		return no(), nil, nil
	}

	who := app.HolderRef_builder{Id: c.GetHolder().GetId()}.Build()

	if slices.Contains(c.GetSatisfied(), kindOf(kind)) {
		// Already proved, so there is nothing here to prove again. Refused as
		// an ordinary no rather than as an error: a caller told the difference
		// learns what is in `satisfied` without reading it, which is the same
		// fact by a longer route.
		by.Burn(secret)
		_, _ = s.spend(ctx, c)

		return no(), nil, nil
	}

	if recovering(c.GetSatisfied()) {
		// An attempt a recovery link began takes only the kinds its tenant
		// lists (`recoverylink.go`), read now: one that is not listed is
		// answered as a kind they do not have is below -- the attempt spent,
		// the comparison's cost burned -- so sending it anyway says nothing
		// about whether they have one.
		tenant, err := pdid.From(c.GetHolder().GetTenant().GetId())
		if err != nil {
			return nil, nil, err
		}
		listed, err := s.recoveryLink(ctx, tenant)
		if err != nil {
			return nil, nil, err
		}
		if !slices.Contains(listed, kindOf(kind)) {
			by.Burn(secret)
			_, _ = s.spend(ctx, c)

			return no(), nil, nil
		}
	}

	v, err := s.credentialNamed(ctx, s.open, who, kind, name)
	if err != nil {
		if status.Code(err) != codes.NotFound {
			return nil, nil, err
		}

		by.Burn(secret)
		_, _ = s.spend(ctx, c)

		return no(), nil, nil
	}

	if kindOf(kind) == KindRecovery {
		// A recovery code is taken only where it is offered: beside a second
		// factor of their own still to prove, where the tenant says
		// `recovery_codes` ([Server.factors], asked of this attempt), and after
		// a recovery link only where the tenant lists it too (above). Anywhere
		// else it is a kind they do not have -- the attempt spent and the
		// comparison's cost burned -- so the codes somebody kept from before
		// the tenant stopped saying it, or beside an app they have since taken
		// off, open nothing.
		holder, err := pdid.From(c.GetHolder().GetId())
		if err != nil {
			return nil, nil, err
		}
		offered, err := s.offers(ctx, holder, c.GetSatisfied(), KindRecovery)
		if err != nil {
			return nil, nil, err
		}
		if !offered {
			by.Burn(secret)
			_, _ = s.spend(ctx, c)

			return no(), nil, nil
		}
	}

	if until := v.GetDateUnlocked(); until != nil && until.AsTime().After(time.Now()) {
		_, _ = s.spend(ctx, c)

		return app.VouchVerifyResponse_builder{DateUnlocked: until}.Build(), nil, nil
	}

	// And the row this attempt is **metered on**, which is the one a wrong
	// answer here is counted against and so the one a lock is written on.
	//
	// The check above reads the factor's own row, where nothing is ever
	// counted when there was a first step. So a lock run up by wrong codes
	// closed the first step and nothing else: an attempt opened before it was
	// still compared, and a right password with a factor outstanding counts
	// nothing and opens as many attempts as five minutes allow. Whoever had
	// the password opened them all first and tried a code on each, and the
	// lockout bounded only attempts they had not thought to open (#275).
	until, err := s.lockedAt(ctx, c.GetMeteredBy())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			by.Burn(secret)
			_, _ = s.spend(ctx, c)

			return no(), nil, nil
		}
		return nil, nil, err
	}
	if until != nil {
		_, _ = s.spend(ctx, c)

		return app.VouchVerifyResponse_builder{DateUnlocked: until}.Build(), nil, nil
	}

	ok, at, err := by.Compare(v.GetSecret(), secret, v.GetLastStep())
	if err != nil {
		return nil, nil, status.Error(codes.Internal, "the stored verifier cannot be read")
	}
	if !ok {
		// Counted against the row the **first** step used, which is what makes
		// D21's fourth condition true: the counters are per credential, so a
		// second factor metering itself would be a guessing surface reached by
		// passing the first and paid for by nobody. Exhausting it closes the
		// door the attempt came through.
		// Against the row the **first** step used, and against this one when
		// there was no such row -- which is a link, where the first factor is
		// not a `Credential` at all. Metering the second factor on itself is
		// what D21 warns about only because passing the first is usually free;
		// restarting from a link costs a fresh link, which costs the channel it
		// is delivered through.
		metered := c.GetMeteredBy()
		if len(metered) == 0 {
			metered = v.GetId()
		}

		res, err := s.failedAt(ctx, metered)
		if err != nil {
			return nil, nil, err
		}

		_, _ = s.spend(ctx, c)

		return res, nil, nil
	}

	// The old one is spent whatever happens next: single use, and *used* is
	// *not there*.
	//
	// And **only the caller that spent it** goes on. Everything above this line
	// is a refusal, where losing the race changes nothing -- the answer is `no`
	// either way. Below it is the mint, where it changes everything: two
	// winners are two credentials for one proof.
	//
	// It is `no()` and not an error, because that is what every other way of
	// presenting a handle nobody may spend already answers, and telling them
	// apart says whether a string was ever a real attempt.
	won, err := s.spend(ctx, c)
	if err != nil {
		return nil, nil, err
	}
	if !won {
		return no(), nil, nil
	}

	// And the step, by the same rule one row over: many attempts may hold the
	// same right code, and only the one that spends it goes on.
	//
	// A recovery code is **struck** instead, by that rule and beside it
	// ([Server.strike]): it is spent from a list in `secret`, which nothing
	// else here writes, and codes are used in no order, which a step cannot
	// say. It is the one thing special about the kind at a step.
	mine := false
	if kindOf(kind) == KindRecovery {
		v, mine, err = s.strike(ctx, v, secret)
	} else {
		v, mine, err = s.claim(ctx, v, at)
	}
	if err != nil {
		return nil, nil, err
	}
	if !mine {
		return no(), nil, nil
	}

	done := append(slices.Clone(c.GetSatisfied()), kindOf(kind))

	// Held, as every attempt a continuation carries on is, and derived rather
	// than remembered: nothing on the row says how the attempt began, and
	// nothing has to. A password is proved only by `verify`, which holds it. A
	// link is proved by a recovery, which holds it, or by an invitation, which
	// does not and mints no continuation: it is spent only for somebody with
	// no way in at all, who has nothing left to prove. So an attempt that goes
	// on began where the rule holds, and [Server.answer] asks the rest -- the
	// tenant, whether a second factor is among what was proved, and where
	// `link` is, the tenant's list of what finishes one.
	res, err := s.answer(ctx, v.GetHolder(), done, c.GetMeteredBy(), issuer, true)
	if err != nil {
		return nil, nil, err
	}

	// The step is recorded whatever else is true -- D20's replay -- and the
	// counter is cleared only when the sign-in is finished. Clearing it on a
	// factor that is not the last one would pay the bill the next wrong guess
	// is about to run up.
	if err := s.passed(ctx, v, at, res.GetOk()); err != nil {
		return nil, nil, err
	}
	if res.GetOk() {
		// And what the wrong answers of this sign-in ran up is paid off, on
		// the row they were counted on. `passed` above clears the row it was
		// handed, which is this step's own -- where, after a first step,
		// nothing is counted. So for somebody with a second factor the count
		// only went up, and ten wrong codes **ever** closed the account,
		// however many times they had signed in between (#275).
		if err := s.settle(ctx, c.GetMeteredBy(), v.GetId()); err != nil {
			return nil, nil, err
		}

		// Nothing left to prove, so the attempt is finished and the credential
		// travels back for a caller that wants to mint from it.
		return res, v, nil
	}

	return res, nil, nil
}

// lockedAt is until when the credential named by id is closed. A deleted
// credential returns NotFound so an attempt that used it cannot continue.
func (s *Server) lockedAt(ctx context.Context, id []byte) (*timestamppb.Timestamp, error) {
	if len(id) == 0 {
		// An attempt begun by a link, where the first factor is no row.
		return nil, nil
	}

	v, err := s.open.Credential().Get(ctx, app.CredentialGetRequest_builder{
		Ref:    app.CredentialRef_builder{Id: id}.Build(),
		Select: app.CredentialSelect_builder{DateUnlocked: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	if until := v.GetDateUnlocked(); until != nil && until.AsTime().After(time.Now()) {
		return until, nil
	}

	return nil, nil
}

// settle clears the count on the row a finished attempt was metered on, where
// that is not the row `passed` has already cleared.
func (s *Server) settle(ctx context.Context, metered, last []byte) error {
	if len(metered) == 0 || slices.Equal(metered, last) {
		return nil
	}

	v, err := s.open.Credential().Get(ctx, app.CredentialGetRequest_builder{
		Ref: app.CredentialRef_builder{Id: metered}.Build(),
		Select: app.CredentialSelect_builder{
			Failures:     z.Ptr(true),
			DateUnlocked: z.Ptr(true),
			DateUpdated:  z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return nil
		}

		return err
	}
	if v.GetFailures() == 0 && v.GetDateUnlocked() == nil {
		return nil
	}

	_, err = s.open.Credential().Patch(ctx, app.CredentialPatchRequest_builder{
		Ref:              app.CredentialRef_builder{Id: metered}.Build(),
		Failures:         z.Ptr(int32(0)),
		DateUnlockedNull: z.Ptr(true),
		DateUpdated:      v.GetDateUpdated(),
	}.Build())
	if raced(err) {
		// Somebody counted, or cleared, this instant: theirs stands.
		return nil
	}

	return err
}

// answer is the shape every step of an attempt answers with.
//
// `ok` and a continuation are mutually exclusive, and that is the whole of what
// keeps an app that has not heard of second factors failing **closed**: it goes
// on gating on `ok`, and `ok` is set only when there is nothing left. Both say
// `satisfied`; only a continuation says `available`. And an answer may carry
// neither: `satisfied` alone is a second factor proved with nothing left and
// nothing proved that could have begun a sign-in, which is no sign-in.
//
// `issuer` is who an attempt is minted for, and [pdid.Nil] is nobody: the
// answer is the same less the handle.
//
// `held` is whether the attempt began where a tenant's word holds it: a
// password, which `second_factor` holds ([Server.secondFactor]), or a
// recovery link, which stands where the password would and is finished by
// what the tenant's `recovery_link` lists ([Server.answerLink]). Its callers
// say, because only they know how it began; an invitation is not held. The
// tenant's word is read here, never taken from a caller.
func (s *Server) answer(ctx context.Context, h *app.Holder, satisfied []string, metered []byte, issuer pdid.Id, held bool) (*app.VouchVerifyResponse, error) {
	// A credential comparison can cross the end of the period, as can a
	// second form submitted with a continuation minted while still active.
	if !signable(h) {
		return no(), nil
	}
	holder, err := pdid.From(h.GetId())
	if err != nil {
		return nil, err
	}
	tenant, err := pdid.From(h.GetTenant().GetId())
	if err != nil {
		return nil, err
	}

	// A recovery link's attempt is answered by the tenant's list of what
	// finishes one (`recoverylink.go`), and only it: an invitation is not held,
	// and an attempt a password began never has `link` in `satisfied`, so
	// nothing below this line is changed for either.
	if held && recovering(satisfied) {
		return s.answerLink(ctx, holder, tenant, satisfied, metered, issuer)
	}

	left, err := s.factors(ctx, holder, satisfied)
	if err != nil {
		return nil, err
	}
	if len(left) == 0 {
		// Nothing left to prove is not the same as proved. A sign-in is over
		// when there is nothing outstanding **and** something that could have
		// begun one has been passed -- see [Begins] -- and somebody whose only
		// credential is a second factor has neither. Answering `ok` here is a
		// six-digit code standing in for an account.
		//
		// This is the line the hole was on, and it is worth being exact about
		// why it was invisible. `ok` is set from the *absence* of work left,
		// which is the property that makes an app which has never heard of
		// second factors fail closed -- so the emptier somebody's account, the
		// more finished their sign-in looked.
		if !begun(satisfied) {
			// What was proved, and no `ok`, no continuation and nothing
			// `available`, to whoever asked: the true answer is that the code
			// was right and that nobody is signed in, and `satisfied` with no
			// `ok` says both.
			//
			// It was said so only to a caller that is nobody, the box
			// confirming a seed, and refused to every other one
			// (`FailedPrecondition`, *nothing for it to be second to*). The
			// refusal said the second half and hid the first from the one
			// caller that needed it: a door that already knows who the person
			// is and asked only whether the code is theirs -- the account page
			// confirming an authenticator app for somebody with no password,
			// told *cannot check* of a seed that was confirmed all the same
			// (#757). The step is spent and the seed confirmed either way.
			//
			// `ok` unset is what keeps every door shut, as it does half way: a
			// caller gating on it reads a no, [Server.Delegate] is handed no
			// credential to mint from, and with no continuation there is
			// nothing to go on with.
			return app.VouchVerifyResponse_builder{
				Holder:    holder.Bytes(),
				Tenant:    tenant.Bytes(),
				Satisfied: satisfied,
			}.Build(), nil
		}

		// Begun, and nothing left -- and where the tenant says a password is
		// no way in on its own, not yet `ok` for somebody who proved no second
		// factor: they have none, or `factors` would have offered it. So they
		// are answered a continuation as half way is, with nothing to offer
		// and what they may set up in this attempt to finish it
		// ([Server.Enrol]). A door that does not know `enrol` sees an attempt
		// it cannot finish, and fails closed.
		//
		// Whoever asks. A caller that is nobody (`issuer` nil: an app that
		// embeds roster and asks in its own process, the box, a test) is
		// answered the same less the handle -- what was proved and what may be
		// set up, with no `ok`, no continuation and nothing `available` --
		// since nobody could be handed the attempt to set one up in. Whatever
		// arrives with no frame fails closed, as [Server.verify] says.
		if held && !slices.ContainsFunc(satisfied, second) {
			asks, err := s.secondFactor(ctx, tenant)
			if err != nil {
				return nil, err
			}
			if asks {
				return s.toSetUp(ctx, holder, tenant, satisfied, metered, issuer)
			}
		}

		// And what was proved, in the order it was: a front door says it on
		// (the Login App to the issuer, as `amr`). Nothing of what is left,
		// since nothing is, and nothing of what they have -- `available`
		// stays beside a continuation, where the caller proved what it
		// answers to.
		return app.VouchVerifyResponse_builder{
			Ok:        true,
			Holder:    holder.Bytes(),
			Tenant:    tenant.Bytes(),
			Satisfied: satisfied,
		}.Build(), nil
	}

	return s.halfWay(ctx, holder, tenant, satisfied, left, metered, issuer)
}

// halfWay is the answer of an attempt with `left` still to prove: a
// continuation offering it.
func (s *Server) halfWay(ctx context.Context, holder, tenant pdid.Id, satisfied []string, left []*app.VouchFactor, metered []byte, issuer pdid.Id) (*app.VouchVerifyResponse, error) {
	if issuer == pdid.Nil {
		// Nobody asked, so there is nobody an attempt could be minted for and
		// spent by: what is proved and what is left, and no handle. `ok` is
		// unset, which is the whole of what a caller gating on it needs.
		return app.VouchVerifyResponse_builder{
			Holder:    holder.Bytes(),
			Tenant:    tenant.Bytes(),
			Satisfied: satisfied,
			Available: left,
		}.Build(), nil
	}

	handle, err := s.begin(ctx, holder, satisfied, metered, issuer)
	if err != nil {
		return nil, err
	}

	// What a security key is to sign, which is this attempt and so could not
	// be said until there was one.
	for _, f := range left {
		if f.GetKind() == KindWebAuthn {
			f.SetChallenge(ChallengeOf(handle))
		}
	}

	return app.VouchVerifyResponse_builder{
		Holder:       holder.Bytes(),
		Tenant:       tenant.Bytes(),
		Satisfied:    satisfied,
		Available:    left,
		Continuation: handle,
	}.Build(), nil
}

// toSetUp is the answer of an attempt whose person has no second factor and
// sets one up in it ([Server.Enrol]): a continuation with nothing to offer and
// `enrol`, and to a caller that is nobody the same less the handle.
func (s *Server) toSetUp(ctx context.Context, holder, tenant pdid.Id, satisfied []string, metered []byte, issuer pdid.Id) (*app.VouchVerifyResponse, error) {
	if issuer == pdid.Nil {
		return app.VouchVerifyResponse_builder{
			Holder:    holder.Bytes(),
			Tenant:    tenant.Bytes(),
			Satisfied: satisfied,
			Enrol:     []string{KindTotp},
		}.Build(), nil
	}

	handle, err := s.begin(ctx, holder, satisfied, metered, issuer)
	if err != nil {
		return nil, err
	}

	return app.VouchVerifyResponse_builder{
		Holder:       holder.Bytes(),
		Tenant:       tenant.Bytes(),
		Satisfied:    satisfied,
		Available:    []*app.VouchFactor{},
		Continuation: handle,
		Enrol:        []string{KindTotp},
	}.Build(), nil
}

// factors is what this person could still prove.
//
// Unconfirmed rows are left out ([Unconfirmed]): a TOTP seed that has never had
// a code verified against it is a QR somebody may have mis-scanned, and
// offering it is offering a form that cannot be filled. It still **verifies**,
// which is how it gets confirmed; the two are different questions.
func (s *Server) factors(ctx context.Context, who pdid.Id, satisfied []string) ([]*app.VouchFactor, error) {
	vs, err := s.open.Credential().List(ctx, app.CredentialListRequest_builder{
		Filters: []*app.CredentialFilter{
			app.CredentialFilter_builder{
				Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(),
			}.Build(),
		},
	}.Build())
	if err != nil {
		return nil, err
	}

	out := []*app.VouchFactor{}
	var kept *app.VouchFactor
	own := false
	for _, v := range vs.GetItems() {
		if slices.Contains(satisfied, v.GetKind()) || stoodFor(satisfied, v.GetKind()) {
			continue
		}
		if Unconfirmed(v.GetKind(), v.GetLastStep()) {
			continue
		}
		if v.GetKind() == KindRecovery {
			// Set aside, for the end: see below.
			f := app.VouchFactor_builder{Kind: v.GetKind(), Name: v.GetName()}
			if u := v.GetDateUnlocked(); u != nil && u.AsTime().After(time.Now()) {
				f.DateUnlocked = u
			}
			kept = f.Build()
			continue
		}
		own = own || OwnFactor(v.GetKind(), v.GetLastStep())

		f := app.VouchFactor_builder{Kind: v.GetKind(), Name: v.GetName()}
		if u := v.GetDateUnlocked(); u != nil && u.AsTime().After(time.Now()) {
			f.DateUnlocked = u
		}
		if v.GetKind() == KindWebAuthn {
			// What a browser is told to look for: the identifier the
			// authenticator chose at enrolment, read off the stored row. Public,
			// and the one thing a page cannot ask for the key without.
			if id, err := CredentialID(v.GetSecret()); err == nil {
				f.CredentialId = id
			}
		}

		out = append(out, f.Build())
	}

	// Recovery codes stand where a second factor of their own would, so they
	// are offered **only beside one still to prove**, and never as the only
	// thing left: somebody whose only other credential is a set of codes has
	// nothing for a code to stand for. Only where the tenant says
	// `recovery_codes`, read here, as [Server.answer] reads `second_factor`.
	// And **always last**, so a page that submits the first kind it is given
	// goes on submitting the app's.
	if kept != nil && own {
		on, err := s.recoveryCodes(ctx, who)
		if err != nil {
			return nil, err
		}
		if on {
			out = append(out, kept)
		}
	}

	return out, nil
}

// begin writes the attempt down and answers with the handle.
func (s *Server) begin(ctx context.Context, who pdid.Id, satisfied []string, metered []byte, issuer pdid.Id) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", status.Error(codes.Internal, "a continuation cannot be made just now")
	}

	handle := PrefixContinuation + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(handle))

	_, err := s.open.Continuation().Add(ctx, app.ContinuationAddRequest_builder{
		Holder:      app.HolderRef_builder{Id: who.Bytes()}.Build(),
		Satisfied:   satisfied,
		Secret:      sum[:],
		IssuedTo:    issuer.Bytes(),
		MeteredBy:   metered,
		DateExpired: timestamppb.New(time.Now().Add(ContinueFor)),
	}.Build())
	if err != nil {
		return "", err
	}

	return handle, nil
}

// continuation finds the attempt a handle names, if it is the caller's, still
// open, for somebody who may still sign in, and begun since everything of
// theirs was last ended.
//
// The one read of an attempt: [Server.step] is all that calls it, and every
// door that finishes a sign-in is a step -- `Continue`, `Delegate` with a
// continuation, and roster's own ([Server.ContinueAt]).
func (s *Server) continuation(ctx context.Context, handle string, by pdid.Id) (*app.Continuation, error) {
	if len(handle) == 0 || handle[:min(len(handle), len(PrefixContinuation))] != PrefixContinuation {
		return nil, status.Error(codes.NotFound, "no such continuation")
	}

	sum := sha256.Sum256([]byte(handle))

	v, err := s.open.Continuation().Get(ctx, app.ContinuationGetRequest_builder{
		Ref: app.ContinuationRef_builder{Secret: sum[:]}.Build(),
		Select: app.ContinuationSelect_builder{
			Secret:      z.Ptr(true),
			Satisfied:   z.Ptr(true),
			IssuedTo:    z.Ptr(true),
			MeteredBy:   z.Ptr(true),
			DateExpired: z.Ptr(true),
			DateUpdated: z.Ptr(true),
			// When it was begun, to read against when everything of its
			// holder's was last ended (`date_invalidated`, below).
			DateCreated: z.Ptr(true),

			// With their tenant, which is also how somebody erased is read:
			// see below.
			Holder: app.HolderSelect_builder{
				Tenant:          app.TenantSelect_builder{DateClosed: z.Ptr(true)}.Build(),
				DateDisabled:    z.Ptr(true),
				DateStarted:     z.Ptr(true),
				DateExpired:     z.Ptr(true),
				DateInvalidated: z.Ptr(true),
			}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	// The index found it by this exact value; this is what makes the answer
	// independent of how a mismatched hash sorts.
	if subtle.ConstantTimeCompare(v.GetSecret(), sum[:]) != 1 {
		return nil, status.Error(codes.NotFound, "no such continuation")
	}

	u := v.GetDateExpired()
	if u == nil || !time.Now().Before(u.AsTime()) {
		return nil, status.Error(codes.NotFound, "no such continuation")
	}

	// Somebody who has been erased or suspended since the first form -- or
	// whose tenant has closed -- is somebody the second form must not finish
	// for.
	//
	// Erased is read as a holder that did not come back, as [Server.row] reads
	// a link's and for its reason: the edge is loaded through the rows still
	// there, so somebody erased is a bare reference with no tenant on it, and
	// the `date_erased` this selected was a column of a row that was not
	// loaded. They were refused all the same, further on, by a credential that
	// was not found -- and the attempt was spent to say so (#277). Refused
	// here, nothing is.
	h := v.GetHolder()
	if gone := len(h.GetTenant().GetId()) == 0; gone || !signable(h) {
		return nil, status.Error(codes.NotFound, "no such continuation")
	}

	// And an attempt begun at or before the holder's epoch is void: the
	// reading [Server.row] gives a link, which is `keys.findDelegation`'s of a
	// delegation, a tie included.
	//
	// A first factor proved before everything was ended is not proved after
	// it. The password it was proved with may be the one a reset has just
	// replaced, and what finishing mints is dated after the stamp, so nothing
	// further on would read it as old: a sign-in begun with the old password
	// finished with the code, for as long as the attempt had left. A recovery
	// link spent before the stamp by somebody with a second factor was the
	// same sign-in, which the link's own read cannot refuse (#277).
	//
	// Nothing in a sign-in stamps the epoch between its steps -- this package
	// never writes it -- so one begun after the stamp finishes. A further step
	// is a new row, minted in the call that read this one as begun since.
	//
	// The same `NotFound` as every dead attempt, which [Server.step] burns
	// for and answers as it answers a handle that was never one.
	if w := h.GetDateInvalidated(); w != nil && !v.GetDateCreated().AsTime().After(w.AsTime()) {
		return nil, status.Error(codes.NotFound, "no such continuation")
	}

	if len(v.GetIssuedTo()) == 0 || by == pdid.Nil ||
		subtle.ConstantTimeCompare(v.GetIssuedTo(), by.Bytes()) != 1 {
		// D21's third condition. Two empty slices compare equal, so each side
		// is refused before the comparison rather than by it.
		return nil, status.Error(codes.NotFound, "no such continuation")
	}

	return v, nil
}

// spend erases the attempt, and answers whether **this** call is the one that
// did -- which is the whole of what single-use means here.
//
// # It used to answer only whether the statement ran
//
// Spending is an erase, and an erase answered nothing. So N callers presenting
// one handle all read the live row, all compared against the same credential,
// and all went on to mint: each got an independently revocable credential for
// that person, and revoking the one somebody knows about left the others.
//
// It was not theoretical and it was not rare in the shape that matters -- a
// browser retrying a submit, or somebody who has the handle. What hid it is
// that the suite runs on SQLite, where a second writer gets `database is
// locked` and dies, leaving exactly one winner. On Postgres it reproduced.
//
// The answer comes from the row, not from a check before it: the erase is one
// UPDATE narrowed by `date_erased IS NULL`, so the database decides, and it
// decides once. `false` is a caller that lost, one whose attempt had already
// expired or been spent, and one that was never there -- which are one answer
// on purpose, exactly as the RPC makes them one.
func (s *Server) spend(ctx context.Context, v *app.Continuation) (bool, error) {
	res, err := s.open.Continuation().Erase(ctx,
		app.ContinuationRef_builder{Id: v.GetId()}.Build())
	if err != nil {
		return false, err
	}

	return res.GetErased(), nil
}

// failedAt counts a failure against a credential named by id.
func (s *Server) failedAt(ctx context.Context, id []byte) (*app.VouchVerifyResponse, error) {
	v, err := s.open.Credential().Get(ctx, app.CredentialGetRequest_builder{
		Ref: app.CredentialRef_builder{Id: id}.Build(),
		Select: app.CredentialSelect_builder{
			Failures:     z.Ptr(true),
			DateUnlocked: z.Ptr(true),
			DateUpdated:  z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			// The row the attempt was metered on is gone, which is somebody
			// erased between the two forms. Nothing to count and nothing to
			// finish.
			return no(), nil
		}

		return nil, err
	}

	return s.failed(ctx, v)
}

// credentialNamed is [Server.credential] when there may be more than one of a
// kind.
func (s *Server) credentialNamed(ctx context.Context, from app.Server, ref *app.HolderRef, kind, name string) (*app.Credential, error) {
	return from.Credential().Get(ctx, app.CredentialGetRequest_builder{
		Ref: app.CredentialRef_builder{
			Kind: app.CredentialRefByKind_builder{
				Holder: ref,
				Kind:   z.Ptr(kindOf(kind)),
				Name:   z.Ptr(name),
			}.Build(),
		}.Build(),
		Select: app.CredentialSelect_builder{
			Secret:       z.Ptr(true),
			Failures:     z.Ptr(true),
			DateUnlocked: z.Ptr(true),
			LastStep:     z.Ptr(true),
			DateUpdated:  z.Ptr(true),

			Holder: app.HolderSelect_builder{
				Tenant:       app.TenantSelect_builder{DateClosed: z.Ptr(true)}.Build(),
				DateErased:   z.Ptr(true),
				DateDisabled: z.Ptr(true),
				DateStarted:  z.Ptr(true),
				DateExpired:  z.Ptr(true),
			}.Build(),
		}.Build(),
	}.Build())
}

// stoodFor is whether something already satisfied stands where this kind would.
//
// # The one substitution, and why it is not sufficiency
//
// A link is *a way in*, and it goes where a password goes: click the link, then
// answer the second form. Asking for the password as well would make a link a
// third factor rather than a way round the first, which is not what anybody
// sends one for.
//
// This is the only pair, and it is worth saying what it is not. D21 refuses to
// let roster answer **how many are needed** -- that is sufficiency and it is the
// caller's. This answers *what is left to prove*, which D21 puts on roster's
// side in as many words: `available` is *the credentials this person has*, and
// one they have already come in through is not one of them any more.
//
// # And the answers roster does give about how many
//
// Where a tenant says a password is no way in on its own
// (`TenantConfig.second_factor`), an attempt a password began is not `ok`
// until a second factor is proved beside it ([Server.answer], `enrol.go`).
// And a link stands where the password would, but what finishes it is the
// tenant's list (`TenantConfig.recovery_link`, `recoverylink.go`): for
// somebody who owes a second proof, one proof of a kind it lists, and with
// nothing listed, nothing. Neither is sufficiency decided for a caller: each
// is the tenant's word about its own ways in, held by roster for the reason
// `password` and `routed_only` are -- every door gates on `ok`, and a rule a
// door kept would be kept by that door alone. When to ask again, the order,
// whether a browser is remembered and what is reported stay the caller's.
//
// # And recovery codes
//
// A recovery code stands where **every** second factor of somebody's own would
// ([OwnFactor]), as a link stands where a password would and for its reason:
// it is what somebody gives in place of the factor they cannot, and asking
// the factor as well would make it a third thing rather than a way round the
// second. So a password and a code leave nothing to prove. It is still not
// sufficiency: a code is offered only beside a factor still to prove
// ([Server.factors]), so it never finishes anything by itself.
func stoodFor(satisfied []string, kind string) bool {
	switch {
	case kind == KindPassword:
		return slices.Contains(satisfied, KindLink)
	case ownKind(kind):
		return slices.Contains(satisfied, KindRecovery)
	}

	return false
}
