package vouch

import (
	"context"
	"slices"

	"github.com/lesomnus/z"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// What finishes a recovery link is the tenant's to say
// (`TenantConfig.recovery_link`, #760).
//
// # Whose attempt this is
//
// An attempt a recovery link began is one whose `satisfied` holds `link`:
// [Server.Redeem]'s first answer, and every later step of the continuation it
// handed. An invitation is a link too, and is not one of these: it is answered
// as it was ([Server.redeemInvite] says why), and it never leaves a
// continuation, since somebody with no way in has nothing left to prove. So
// `link` in a continuation's `satisfied` is a recovery's, and nothing is
// written on the row to say so. An attempt a **password** began is not touched
// by anything here: every rule below is read only where `satisfied` holds
// `link`.
//
// # Who owes a second proof
//
// Somebody with a second factor of their own ([OwnFactor]: confirmed, and not
// a set of recovery codes), and anybody whose tenant says `second_factor`.
// For somebody who owes none the link alone is `ok`, as it always was, and
// the list is not read.
//
// # What is answered to somebody who owes one
//
// Call the tenant's list L, read at each step from the tenant and never taken
// from a caller ([RecoveryLink]).
//
//   - A second proof is already in `satisfied`, a factor of their own or a
//     recovery code: `ok`. One proof of a listed kind finishes it, whatever
//     else they hold.
//   - They have factors of their own of kinds in L: a continuation offering
//     each of them, as [Server.factors] builds a row, and a recovery code
//     after them where the next line holds.
//   - A recovery code may stand: `recovery` is in L, the tenant says
//     `recovery_codes`, they keep a set and a factor of theirs is still
//     unproved, of any kind, listed or not. Then the code is offered, last,
//     even where it is the only thing.
//   - They have no factor of their own, the tenant says `second_factor` and
//     `totp` is in L: as after a password, a continuation with nothing to
//     offer and `enrol` saying an authenticator app may be set up in it.
//   - Anything else is **the dead end**: what was proved (`satisfied`, which
//     names the link) and nothing more -- no `ok`, no continuation, nothing
//     `available`, no `enrol` -- and no attempt written down. A door tells
//     *held, and nothing here finishes it* from *not a link* by `satisfied`.
//
// And at a step of such an attempt ([Server.step]) a kind not in L is not
// taken: answered as a kind they do not have is, the attempt spent and the
// comparison's cost burned. `Vouch.Enrol` on one is refused unless `totp` is
// in L ([Server.enrolling]). Everything else of a step is as it is.
//
// # Why unset is the dead end
//
// Until this a link was held as a password is: somebody with a factor was
// asked it after the link, by any door with a form for it. A mailbox and an
// authenticator app are often one telephone, so whether the two together may
// replace a password is a tenant's choice, and every setting here that widens
// a way in is no until it is said.

// RecoveryLink is the kinds a tenant says finish a recovery link, as written.
// A nil tenant has said nothing, which is the empty list.
//
// The one sentence every rule above asks, so that what is offered and what is
// taken cannot be told apart by two readings of one setting.
func RecoveryLink(t *app.Tenant) []string { return t.GetConfig().GetRecoveryLink() }

// recovering is whether an attempt was begun by a recovery link, by what it
// proved: see the file comment for why `link` says so.
func recovering(satisfied []string) bool { return slices.Contains(satisfied, KindLink) }

// settings is the tenant `id` with its settings, read here, at the step.
func (s *Server) settings(ctx context.Context, id pdid.Id) (*app.Tenant, error) {
	return s.open.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Id: id.Bytes()}.Build(),
		Select: app.TenantSelect_builder{Config: z.Ptr(true)}.Build(),
	}.Build())
}

// recoveryLink is [RecoveryLink] of the tenant `id`, read here.
func (s *Server) recoveryLink(ctx context.Context, id pdid.Id) ([]string, error) {
	t, err := s.settings(ctx, id)
	if err != nil {
		return nil, err
	}

	return RecoveryLink(t), nil
}

// answerLink is [Server.answer] of an attempt a recovery link began: the
// table in the file comment, row by row.
func (s *Server) answerLink(ctx context.Context, holder, tenant pdid.Id, satisfied []string, metered []byte, issuer pdid.Id) (*app.VouchVerifyResponse, error) {
	finished := app.VouchVerifyResponse_builder{
		Ok:        true,
		Holder:    holder.Bytes(),
		Tenant:    tenant.Bytes(),
		Satisfied: satisfied,
	}.Build()

	// A second proof is in already, and it was a listed kind or it would not
	// have been taken: nothing of theirs is left.
	if slices.ContainsFunc(satisfied, second) {
		return finished, nil
	}

	// What they have: after a link, every factor of their own still to prove
	// and a recovery code beside them where the tenant says `recovery_codes`
	// and they keep a set ([Server.factors]). A code is never there without a
	// factor of their own, so what is left says whether they have one.
	left, err := s.factors(ctx, holder, satisfied)
	if err != nil {
		return nil, err
	}
	own := slices.ContainsFunc(left, func(f *app.VouchFactor) bool { return ownKind(f.GetKind()) })

	t, err := s.settings(ctx, tenant)
	if err != nil {
		return nil, err
	}
	asks := SecondFactor(t)
	if !own && !asks {
		// Owes nothing: the link alone, as it always was.
		return finished, nil
	}

	// Of what they have, what the tenant lists, in the order it was offered:
	// their own factors, and the code last.
	listed := RecoveryLink(t)
	left = slices.DeleteFunc(left, func(f *app.VouchFactor) bool { return !slices.Contains(listed, f.GetKind()) })
	if len(left) > 0 {
		return s.halfWay(ctx, holder, tenant, satisfied, left, metered, issuer)
	}

	if !own && asks && slices.Contains(listed, KindTotp) {
		return s.toSetUp(ctx, holder, tenant, satisfied, metered, issuer)
	}

	// The dead end: the link held, and nothing here finishes it. No attempt is
	// written down, since there is nothing to go on with.
	return app.VouchVerifyResponse_builder{
		Holder:    holder.Bytes(),
		Tenant:    tenant.Bytes(),
		Satisfied: satisfied,
	}.Build(), nil
}
