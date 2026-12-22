package cmd_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	entcredential "github.com/lesomnus/roster/internal/ent/credential"
	entholder "github.com/lesomnus/roster/internal/ent/holder"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/server/vouch/vouchtest"
)

// What finishes a recovery link is the tenant's to say
// (`config.recovery_link`, #760): `server/vouch/recoverylink.go` is the rule,
// and each test here is one row of it or one line under it.

// linkBed is contoso, a deployment key that may mint and spend recovery
// links and finish an attempt, and `b.Who` with a password and nothing else.
type linkBed struct {
	*keyedBuilt
	ctx context.Context
	as  context.Context

	vouches app.VouchServiceClient
}

func newLinkBed(t *testing.T, cfg *app.TenantConfig) *linkBed {
	t.Helper()
	x := require.New(t)

	b := keyFor(t, link, redeem, delegate, verify, continueAttempt, enrolAttempt, getMe, credEnrol)
	ctx := t.Context()
	x.NoError(setFor(ctx, b.Server, b.Who.Bytes(), heldPassword))
	x.NoError(decides(t, b.Server, b.Contoso, cfg))

	return &linkBed{keyedBuilt: b, ctx: ctx, as: bearing(ctx, b.Token), vouches: app.NewVouchServiceClient(b.Conn)}
}

// says is the tenant's settings, written whole.
func (b *linkBed) says(t *testing.T, cfg *app.TenantConfig) {
	t.Helper()
	require.NoError(t, decides(t, b.Server, b.Contoso, cfg))
}

// hasApp gives `b.Who` an authenticator app somebody confirmed, and answers
// a code of it for now.
func (b *linkBed) hasApp(t *testing.T) func() []byte {
	t.Helper()

	seed := enrolled(t, b.ctx, b.Ungated.Credential(), b.keyed(t), b.Who)

	return func() []byte { return []byte(vouch.CodeAt(seed, time.Now().Unix()/30)) }
}

// hasKey gives `b.Who` a security key called "the yubikey".
func (b *linkBed) hasKey(t *testing.T) *vouchtest.Authenticator {
	t.Helper()

	key := vouchtest.New(t)
	_, err := b.Ungated.Credential().Enrol(b.ctx, app.CredentialEnrolRequest_builder{
		Holder:      app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
		Kind:        vouch.KindWebAuthn,
		Name:        "the yubikey",
		Attestation: key.Register(t, vouchtest.Challenge(t)),
	}.Build())
	require.NoError(t, err)

	return key
}

// keepsCodes makes `b.Who` a set, as the deployment does.
func (b *linkBed) keepsCodes(t *testing.T) []string {
	t.Helper()

	res, err := b.Ungated.Credential().Enrol(b.ctx, app.CredentialEnrolRequest_builder{
		Holder: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
		Kind:   vouch.KindRecovery,
	}.Build())
	require.NoError(t, err)

	return res.GetCodes()
}

// redeems mints a recovery link for `b.Who` and spends it, and answers what
// roster answered.
func (b *linkBed) redeems(t *testing.T) *app.VouchDelegateResponse {
	t.Helper()
	x := require.New(t)

	made, err := b.vouches.Link(b.as, app.VouchLinkRequest_builder{Who: app.VouchWho_builder{Id: b.Who.Bytes()}.Build()}.Build())
	x.NoError(err)
	res, err := b.vouches.Redeem(b.as, app.VouchRedeemRequest_builder{Token: made.GetToken(), Methods: []string{getMe}}.Build())
	x.NoError(err)

	again, err := b.vouches.Redeem(b.as, app.VouchRedeemRequest_builder{Token: made.GetToken(), Methods: []string{getMe}}.Build())
	x.NoError(err)
	x.Empty(again.GetVerified().GetSatisfied(), "a link was spent twice")

	return res
}

// steps proves `kind` in the attempt `handle` names, by `Delegate`, and
// answers what roster answered and whether it minted.
func (b *linkBed) steps(t *testing.T, handle, kind, name string, secret []byte) (*app.VouchVerifyResponse, bool) {
	t.Helper()

	res, err := b.vouches.Delegate(b.as, app.VouchDelegateRequest_builder{
		Continuation: handle, Kind: kind, Name: name, Secret: secret, Methods: []string{getMe},
	}.Build())
	require.NoError(t, err)
	require.Equal(t, res.GetVerified().GetOk(), res.GetToken() != "")

	return res.GetVerified(), res.GetToken() != ""
}

// attempts is how many continuation rows have ever been written.
func (b *linkBed) attempts(t *testing.T) int {
	t.Helper()

	n, err := b.Ent.Continuation.Query().Count(b.ctx)
	require.NoError(t, err)

	return n
}

// failures is the count on `b.Who`'s row of `kind`.
func (b *linkBed) failures(t *testing.T, kind string) int32 {
	t.Helper()

	v, err := b.Ent.Credential.Query().Where(
		entcredential.Kind(kind),
		entcredential.DateErasedIsNil(),
		entcredential.HasHolderWith(entholder.Id(b.Who.Uuid())),
	).Only(b.ctx)
	require.NoError(t, err)

	return v.Failures
}

// listing is the tenant's settings with `recovery_link` and the rest.
func listing(secondFactor, codes bool, kinds ...string) *app.TenantConfig {
	return app.TenantConfig_builder{SecondFactor: secondFactor, RecoveryCodes: codes, RecoveryLink: kinds}.Build()
}

// deadEnd holds an answer to the dead end: the link held for `who` of
// `tenant`, and nothing else -- no `ok`, no continuation, nothing
// `available`, no `enrol` -- and nothing minted.
func deadEnd(t *testing.T, res *app.VouchDelegateResponse, who, tenant pdid.Id) {
	t.Helper()
	x := require.New(t)

	v := res.GetVerified()
	x.False(v.GetOk(), "a recovery link was a sign-in where nothing listed finishes it")
	x.Empty(v.GetContinuation())
	x.Empty(v.GetAvailable())
	x.Empty(v.GetEnrol())
	x.Nil(v.GetDateUnlocked())
	x.Equal([]string{vouch.KindLink}, v.GetSatisfied(), "the dead end did not say the link held")
	x.Equal(who.Bytes(), v.GetHolder())
	x.Equal(tenant.Bytes(), v.GetTenant())
	x.Empty(res.GetToken())
}

// TestUnsetIsTheDeadEndForSomebodyWithAnApp: where the tenant lists nothing
// -- unset, or `[]` written -- a recovery link for somebody with an
// authenticator app is the dead end, with `second_factor` and without; and so
// it is where the list names only what they do not have.
func TestUnsetIsTheDeadEndForSomebodyWithAnApp(t *testing.T) {
	for name, cfg := range map[string]*app.TenantConfig{
		"unset":                           listing(false, false),
		"unset, under second_factor":      listing(true, false),
		"written empty":                   app.TenantConfig_builder{RecoveryLink: []string{}}.Build(),
		"a list of what they do not have": listing(false, false, vouch.KindWebAuthn),
	} {
		t.Run(name, func(t *testing.T) {
			b := newLinkBed(t, cfg)
			b.hasApp(t)

			deadEnd(t, b.redeems(t), b.Who, b.Contoso)
		})
	}
}

// TestTheDeadEndWritesNoContinuationRow: nothing is left to go on with, so
// no attempt is written down.
func TestTheDeadEndWritesNoContinuationRow(t *testing.T) {
	x := require.New(t)
	b := newLinkBed(t, listing(true, false))
	b.hasApp(t)

	before := b.attempts(t)
	deadEnd(t, b.redeems(t), b.Who, b.Contoso)
	x.Equal(before, b.attempts(t), "the dead end wrote an attempt")

	// And with the app listed, the same person is half way: an attempt.
	b.says(t, listing(true, false, vouch.KindTotp))
	x.NotEmpty(b.redeems(t).GetVerified().GetContinuation())
	x.Equal(before+1, b.attempts(t))
}

// TestAListOfTheAppTakesItsCodeAndNotARecoveryCodeNorAKey: `[totp]`, for
// somebody with an app, a key and a set of codes in a tenant that lets them
// keep one: the app alone is offered, a code and a key sent anyway are not
// taken, and the app's code finishes it.
func TestAListOfTheAppTakesItsCodeAndNotARecoveryCodeNorAKey(t *testing.T) {
	x := require.New(t)
	b := newLinkBed(t, listing(false, true, vouch.KindTotp))
	code := b.hasApp(t)
	key := b.hasKey(t)
	set := b.keepsCodes(t)

	first := b.redeems(t).GetVerified()
	x.False(first.GetOk())
	x.Equal([]string{vouch.KindTotp}, kindsOf(first.GetAvailable()), "what the tenant does not list was offered")

	// A recovery code, sent anyway: not taken, and not struck.
	got, minted := b.steps(t, first.GetContinuation(), vouch.KindRecovery, "", []byte(set[0]))
	x.False(minted)
	x.True(proto.Equal(app.VouchVerifyResponse_builder{}.Build(), got), "a code not listed was answered other than a kind they do not have: %v", got)
	x.Equal(vouch.RecoveryCodes, codesLeft(t, b.ctx, b.keyedBuilt, b.Who), "a code not listed was struck")

	// A security key, sent anyway, signing this very attempt.
	second := b.redeems(t).GetVerified()
	got, minted = b.steps(t, second.GetContinuation(), vouch.KindWebAuthn, "the yubikey",
		key.AssertAt(t, vouch.ChallengeOf(second.GetContinuation()), 0))
	x.False(minted, "a key not listed finished a recovery link")
	x.Empty(got.GetSatisfied())

	// And the app's code finishes it.
	third := b.redeems(t).GetVerified()
	done, minted := b.steps(t, third.GetContinuation(), vouch.KindTotp, "", code())
	x.True(minted)
	x.Equal([]string{vouch.KindLink, vouch.KindTotp}, done.GetSatisfied())
}

// TestAListOfRecoveryTakesACodeWhereTheAppIsNotListed: `[recovery]`, for
// somebody with an app and a set: the code alone is offered, though it is the
// only thing, a code finishes it, and the app's code is not taken.
func TestAListOfRecoveryTakesACodeWhereTheAppIsNotListed(t *testing.T) {
	x := require.New(t)
	b := newLinkBed(t, listing(false, true, vouch.KindRecovery))
	code := b.hasApp(t)
	set := b.keepsCodes(t)

	first := b.redeems(t).GetVerified()
	x.Equal([]string{vouch.KindRecovery}, kindsOf(first.GetAvailable()))

	got, minted := b.steps(t, first.GetContinuation(), vouch.KindTotp, "", code())
	x.False(minted, "an app not listed finished a recovery link")
	x.Empty(got.GetSatisfied())

	second := b.redeems(t).GetVerified()
	done, minted := b.steps(t, second.GetContinuation(), vouch.KindRecovery, "", []byte(set[0]))
	x.True(minted)
	x.Equal([]string{vouch.KindLink, vouch.KindRecovery}, done.GetSatisfied())
	x.Equal(vouch.RecoveryCodes-1, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))
}

// TestAListOfRecoveryTakesNoCodeFromSomebodyWhoseAppWasTakenOff: a code
// stands where a factor of their own would, so with the app taken off there
// is nothing for it to stand for. Under `second_factor` that is the dead end;
// without it they owe nothing, and the link alone is in.
func TestAListOfRecoveryTakesNoCodeFromSomebodyWhoseAppWasTakenOff(t *testing.T) {
	for _, asks := range []bool{true, false} {
		name := "without second_factor"
		if asks {
			name = "under second_factor"
		}
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			b := newLinkBed(t, listing(asks, true, vouch.KindRecovery))
			b.hasApp(t)
			b.keepsCodes(t)

			n, err := b.Ent.Credential.Update().Where(
				entcredential.Kind(vouch.KindTotp),
				entcredential.HasHolderWith(entholder.Id(b.Who.Uuid())),
			).SetDateErased(time.Now()).Save(b.ctx)
			x.NoError(err)
			x.Equal(1, n)

			res := b.redeems(t)
			if asks {
				deadEnd(t, res, b.Who, b.Contoso)
			} else {
				x.True(res.GetVerified().GetOk())
				x.Equal([]string{vouch.KindLink}, res.GetVerified().GetSatisfied())
			}
			x.Equal(vouch.RecoveryCodes, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))
		})
	}
}

// TestARecoveryCodeIsOfferedLastBesideTheListedFactorsAndOnlyFromASet:
// `[totp, recovery]` offers the app and then the code; and a code is offered
// only to somebody who keeps a set.
func TestARecoveryCodeIsOfferedLastBesideTheListedFactorsAndOnlyFromASet(t *testing.T) {
	t.Run("the app, then the code", func(t *testing.T) {
		x := require.New(t)
		b := newLinkBed(t, listing(false, true, vouch.KindRecovery, vouch.KindTotp))
		b.hasApp(t)
		b.keepsCodes(t)

		x.Equal([]string{vouch.KindTotp, vouch.KindRecovery}, kindsOf(b.redeems(t).GetVerified().GetAvailable()))
	})

	t.Run("no set, no code", func(t *testing.T) {
		b := newLinkBed(t, listing(false, true, vouch.KindRecovery))
		b.hasApp(t)

		deadEnd(t, b.redeems(t), b.Who, b.Contoso)
	})
}

// TestSomebodyWithAnAppAndAKeyIsFinishedByEitherWhereBothAreListed: both are
// offered, each as a sign-in builds its row -- the name, a key's credential
// identifier and its challenge over this attempt, until when one is locked --
// and one proof of either finishes it, whatever else they hold.
func TestSomebodyWithAnAppAndAKeyIsFinishedByEitherWhereBothAreListed(t *testing.T) {
	x := require.New(t)
	b := newLinkBed(t, listing(false, false, vouch.KindWebAuthn, vouch.KindTotp))
	code := b.hasApp(t)
	key := b.hasKey(t)

	first := b.redeems(t).GetVerified()
	x.Equal([]string{vouch.KindTotp, vouch.KindWebAuthn}, kindsOf(first.GetAvailable()))
	byKey := first.GetAvailable()[1]
	x.Equal("the yubikey", byKey.GetName())
	x.NotEmpty(byKey.GetCredentialId())
	x.Equal(vouch.ChallengeOf(first.GetContinuation()), byKey.GetChallenge())

	done, minted := b.steps(t, first.GetContinuation(), vouch.KindTotp, "", code())
	x.True(minted, "the app did not finish it")
	x.Equal([]string{vouch.KindLink, vouch.KindTotp}, done.GetSatisfied())

	second := b.redeems(t).GetVerified()
	done, minted = b.steps(t, second.GetContinuation(), vouch.KindWebAuthn, "the yubikey",
		key.AssertAt(t, vouch.ChallengeOf(second.GetContinuation()), 0))
	x.True(minted, "the key did not finish it")
	x.Equal([]string{vouch.KindLink, vouch.KindWebAuthn}, done.GetSatisfied())

	// And a row that is locked says until when, as after a password.
	until := time.Now().Add(time.Hour)
	_, err := b.Ent.Credential.Update().Where(
		entcredential.Kind(vouch.KindTotp),
		entcredential.HasHolderWith(entholder.Id(b.Who.Uuid())),
	).SetDateUnlocked(until).Save(b.ctx)
	x.NoError(err)
	locked := b.redeems(t).GetVerified().GetAvailable()
	x.NotNil(locked[0].GetDateUnlocked())
	x.WithinDuration(until, locked[0].GetDateUnlocked().AsTime(), time.Second)
}

// TestEnrolIsAnsweredOnlyWhereTotpIsListed: somebody with no factor, in a
// tenant that says `second_factor`, may set an app up in a recovery link's
// attempt where `totp` is listed, and its first code finishes it; where it is
// not, the link is the dead end; and `Enrol` on such an attempt is refused
// once the list stops naming it.
func TestEnrolIsAnsweredOnlyWhereTotpIsListed(t *testing.T) {
	t.Run("listed", func(t *testing.T) {
		x := require.New(t)
		b := newLinkBed(t, listing(true, false, vouch.KindTotp))

		res := b.redeems(t)
		asksForAnApp(t, res.GetVerified(), vouch.KindLink)
		x.Empty(res.GetToken())

		set, err := b.vouches.Enrol(b.as, app.VouchEnrolRequest_builder{
			Continuation: res.GetVerified().GetContinuation(), Kind: vouch.KindTotp, Issuer: "Contoso",
		}.Build())
		x.NoError(err)
		done, minted := b.steps(t, set.GetVerified().GetContinuation(), vouch.KindTotp, "",
			[]byte(vouch.CodeAt(seedOf(t, set.GetSeed()), time.Now().Unix()/30)))
		x.True(minted)
		x.Equal([]string{vouch.KindLink, vouch.KindTotp}, done.GetSatisfied())
	})

	t.Run("not listed", func(t *testing.T) {
		b := newLinkBed(t, listing(true, true, vouch.KindWebAuthn, vouch.KindRecovery))

		deadEnd(t, b.redeems(t), b.Who, b.Contoso)
	})

	t.Run("no longer listed", func(t *testing.T) {
		x := require.New(t)
		b := newLinkBed(t, listing(true, false, vouch.KindTotp))

		res := b.redeems(t)
		asksForAnApp(t, res.GetVerified(), vouch.KindLink)
		b.says(t, listing(true, false, vouch.KindWebAuthn))

		set, err := b.vouches.Enrol(b.as, app.VouchEnrolRequest_builder{
			Continuation: res.GetVerified().GetContinuation(), Kind: vouch.KindTotp, Issuer: "Contoso",
		}.Build())
		x.NoError(err)
		x.Empty(set.GetSeed(), "an app was set up in a link's attempt the tenant no longer lets finish by one")
		x.Empty(set.GetVerified().GetSatisfied())
		x.Zero(b.totps(t))
	})
}

// totps is how many authenticator apps `b.Who` has, confirmed or not.
func (b *linkBed) totps(t *testing.T) int {
	t.Helper()

	n, err := b.Ent.Credential.Query().Where(
		entcredential.Kind(vouch.KindTotp),
		entcredential.DateErasedIsNil(),
		entcredential.HasHolderWith(entholder.Id(b.Who.Uuid())),
	).Count(b.ctx)
	require.NoError(t, err)

	return n
}

// TestAKindNotListedSentAnywayCostsTheAttemptAndBurns: a kind the tenant does
// not list, sent at a step, is answered as a kind the person does not have --
// the same empty no, the attempt spent, nothing counted and nothing struck --
// and the list is read at that step, not when the link was spent.
func TestAKindNotListedSentAnywayCostsTheAttemptAndBurns(t *testing.T) {
	t.Run("answered as a kind they do not have", func(t *testing.T) {
		x := require.New(t)
		b := newLinkBed(t, listing(false, true, vouch.KindTotp, vouch.KindWebAuthn))
		code := b.hasApp(t)
		set := b.keepsCodes(t)

		// A key, which is listed and which they do not have.
		none := b.redeems(t).GetVerified()
		absent, _ := b.steps(t, none.GetContinuation(), vouch.KindWebAuthn, "", []byte("{}"))

		// A code, which they have and which is not listed.
		first := b.redeems(t).GetVerified()
		unlisted, minted := b.steps(t, first.GetContinuation(), vouch.KindRecovery, "", []byte(set[0]))
		x.False(minted)
		x.True(proto.Equal(absent, unlisted), "%v is not %v", unlisted, absent)
		x.Zero(b.failures(t, vouch.KindTotp), "a kind not listed was counted")
		x.Equal(vouch.RecoveryCodes, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))

		// And the attempt is spent: the right code on it is too late.
		late, minted := b.steps(t, first.GetContinuation(), vouch.KindTotp, "", code())
		x.False(minted, "an attempt a kind not listed was sent at went on")
		x.Empty(late.GetSatisfied())
	})

	t.Run("read at the step", func(t *testing.T) {
		x := require.New(t)
		b := newLinkBed(t, listing(false, false, vouch.KindTotp))
		code := b.hasApp(t)

		first := b.redeems(t).GetVerified()
		x.NotEmpty(first.GetContinuation())
		b.says(t, listing(false, false, vouch.KindWebAuthn))

		_, minted := b.steps(t, first.GetContinuation(), vouch.KindTotp, "", code())
		x.False(minted, "a kind the tenant stopped listing finished an attempt begun while it did")
	})
}

// TestAWrongCodeAfterARecoveryLinkIsCountedAsItWas: metering is as it was --
// a wrong code at a link's attempt is counted on the factor's own row, since
// a link is no row, and spends the attempt.
func TestAWrongCodeAfterARecoveryLinkIsCountedAsItWas(t *testing.T) {
	x := require.New(t)
	b := newLinkBed(t, listing(false, false, vouch.KindTotp))
	code := b.hasApp(t)

	first := b.redeems(t).GetVerified()
	wrong, minted := b.steps(t, first.GetContinuation(), vouch.KindTotp, "", []byte("000000"))
	x.False(minted)
	x.False(wrong.GetOk())
	x.EqualValues(1, b.failures(t, vouch.KindTotp), "a wrong code after a link was not counted")

	_, minted = b.steps(t, first.GetContinuation(), vouch.KindTotp, "", code())
	x.False(minted, "an attempt a wrong code spent went on")
}

// TestSomebodyWhoOwesNothingIsInOnTheLinkAloneUnderAnyList: no factor of
// their own and no `second_factor`: the link is `ok` by itself, whatever the
// tenant lists.
func TestSomebodyWhoOwesNothingIsInOnTheLinkAloneUnderAnyList(t *testing.T) {
	for name, cfg := range map[string]*app.TenantConfig{
		"unset":     listing(false, false),
		"the app":   listing(false, false, vouch.KindTotp),
		"a code":    listing(false, true, vouch.KindRecovery),
		"all three": listing(false, true, vouch.KindTotp, vouch.KindWebAuthn, vouch.KindRecovery),
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			b := newLinkBed(t, cfg)

			res := b.redeems(t)
			x.True(res.GetVerified().GetOk(), "somebody who owes nothing was not let in by the link")
			x.NotEmpty(res.GetToken())
			x.Equal([]string{vouch.KindLink}, res.GetVerified().GetSatisfied())
		})
	}
}

// TestAPasswordsAttemptIsAsItWasUnderAnyList: an attempt a password began is
// not read by the list. Somebody with an app and a set, in a tenant that says
// `second_factor` and `recovery_codes`, is offered both after a password and
// finishes with the app's code, whatever is listed -- `[recovery]` included.
func TestAPasswordsAttemptIsAsItWasUnderAnyList(t *testing.T) {
	for name, kinds := range map[string][]string{
		"unset":        nil,
		"a code alone": {vouch.KindRecovery},
		"a key alone":  {vouch.KindWebAuthn},
		"all three":    {vouch.KindTotp, vouch.KindWebAuthn, vouch.KindRecovery},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			b := newLinkBed(t, listing(true, true, kinds...))
			code := b.hasApp(t)
			b.keepsCodes(t)

			first, err := b.vouches.Delegate(b.as, app.VouchDelegateRequest_builder{
				Who: app.VouchWho_builder{Id: b.Who.Bytes()}.Build(), Secret: []byte(heldPassword), Methods: []string{getMe},
			}.Build())
			x.NoError(err)
			x.Equal([]string{vouch.KindTotp, vouch.KindRecovery}, kindsOf(first.GetVerified().GetAvailable()))

			done, minted := b.steps(t, first.GetVerified().GetContinuation(), vouch.KindTotp, "", code())
			x.True(minted, "a password's attempt did not take the app's code")
			x.Equal([]string{vouch.KindPassword, vouch.KindTotp}, done.GetSatisfied())
		})
	}
}

// TestAnInvitationIsAsItWasUnderAnyList: an invitation signs its person in
// as it did, in a tenant that says `second_factor`, whatever is listed.
func TestAnInvitationIsAsItWasUnderAnyList(t *testing.T) {
	for name, cfg := range map[string]*app.TenantConfig{
		"unset":   listing(true, false),
		"the app": listing(true, false, vouch.KindTotp),
		"a code":  listing(true, true, vouch.KindRecovery),
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			b := newInvitingBed(t, nil)
			x.NoError(decides(t, b.Server, b.Contoso, cfg))
			permits(t, b.ctx, b.keyedBuilt, b.Contoso, b.front, "signs-in", delegate)

			res, err := b.redeems(t, b.atFront(), b.invited(t, b.person(t, "erlich")))
			x.NoError(err)
			x.True(res.GetVerified().GetOk(), "an invitation was held by the list")
			x.Empty(res.GetVerified().GetEnrol())
			x.NotEmpty(res.GetToken())
		})
	}
}

// TestATenantsRecoveryLinkIsWrittenAndReadBack: the list is kept as written,
// its order too, and an empty one is nothing.
func TestATenantsRecoveryLinkIsWrittenAndReadBack(t *testing.T) {
	x := require.New(t)
	b := keyFor(t, verify)

	x.NoError(decides(t, b.Server, b.Contoso, listing(false, true, vouch.KindRecovery, vouch.KindTotp)))
	x.Equal([]string{vouch.KindRecovery, vouch.KindTotp}, enrolRead(t, b, "contoso").GetConfig().GetRecoveryLink())

	x.NoError(decides(t, b.Server, b.Contoso, listing(false, false, vouch.KindWebAuthn)))
	x.Equal([]string{vouch.KindWebAuthn}, enrolRead(t, b, "contoso").GetConfig().GetRecoveryLink())

	x.NoError(decides(t, b.Server, b.Contoso, listing(false, false)))
	x.Empty(enrolRead(t, b, "contoso").GetConfig().GetRecoveryLink())
}

// TestARecoveryLinkListIsRefusedAWordItDoesNotReadAndAWordTwice: at every
// write that carries settings -- `Add`, `Update`, `Patch` and a file --
// `InvalidArgument` naming `config.recovery_link`, the word, and the three
// it may be.
func TestARecoveryLinkListIsRefusedAWordItDoesNotReadAndAWordTwice(t *testing.T) {
	b := keyFor(t, verify)
	ctx := t.Context()

	for name, c := range map[string]struct {
		kinds []string
		says  string
	}{
		"a word it does not read": {[]string{vouch.KindTotp, vouch.KindPassword}, `"password" is not a kind that finishes a recovery link; each is one of totp, webauthn and recovery`},
		"a word twice":            {[]string{vouch.KindTotp, vouch.KindWebAuthn, vouch.KindTotp}, `"totp" is listed twice`},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			cfg := listing(false, false, c.kinds...)
			refused := func(err error) {
				t.Helper()
				x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
				x.ErrorContains(err, "config.recovery_link")
				x.ErrorContains(err, c.says)
			}

			_, err := b.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "newco", Config: cfg}.Build())
			refused(err)

			refused(decides(t, b.Server, b.Contoso, cfg))

			_, err = b.Ungated.Tenant().Patch(ctx, app.TenantPatchRequest_builder{
				Ref: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), DateUpdated: enrolRead(t, b, "contoso").GetDateUpdated(), Config: cfg,
			}.Build())
			refused(err)

			_, err = enrolApply(t, b, filepath.Join(t.TempDir(), "resources.yaml"),
				"resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      recovery_link: ["+strings.Join(c.kinds, ", ")+"]\n", false)
			x.ErrorContains(err, "config.recovery_link")
			x.ErrorContains(err, c.says)

			x.Empty(enrolRead(t, b, "contoso").GetConfig().GetRecoveryLink())
		})
	}
}

// TestRecoveryInTheListNeedsRecoveryCodesWhicheverIsWrittenLast: `recovery`
// listed where the tenant does not say `recovery_codes` is refused,
// `FailedPrecondition`, on the settings as the write would leave them -- so
// both orders of the two writes are refused, each naming the key it wrote --
// and the two said in one write are taken.
func TestRecoveryInTheListNeedsRecoveryCodesWhicheverIsWrittenLast(t *testing.T) {
	refused := func(t *testing.T, err error, key string) {
		t.Helper()
		x := require.New(t)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, key+": ")
		x.ErrorContains(err, "recovery_codes")
		x.ErrorContains(err, "recovery_link")
	}

	t.Run("the list, in a tenant without codes", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, verify)
		ctx := t.Context()
		cfg := listing(false, false, vouch.KindTotp, vouch.KindRecovery)

		refused(t, decides(t, b.Server, b.Contoso, cfg), "config.recovery_link")

		_, err := b.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "newco", Config: cfg}.Build())
		refused(t, err, "config.recovery_link")

		_, err = b.Ungated.Tenant().Patch(ctx, app.TenantPatchRequest_builder{
			Ref: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), DateUpdated: enrolRead(t, b, "contoso").GetDateUpdated(), Config: cfg,
		}.Build())
		refused(t, err, "config.recovery_link")

		_, err = enrolApply(t, b, filepath.Join(t.TempDir(), "resources.yaml"),
			"resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      recovery_link: [recovery]\n", false)
		x.ErrorContains(err, "config.recovery_link")
		x.ErrorContains(err, "recovery_codes")

		x.Empty(enrolRead(t, b, "contoso").GetConfig().GetRecoveryLink())
	})

	t.Run("the codes turned off under a list that names them", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, verify)

		x.NoError(decides(t, b.Server, b.Contoso, listing(false, true, vouch.KindRecovery)))
		refused(t, decides(t, b.Server, b.Contoso, listing(false, false, vouch.KindRecovery)), "config.recovery_codes")
		x.True(enrolRead(t, b, "contoso").GetConfig().GetRecoveryCodes())

		// Both in one write: the list without the code, and the codes off.
		x.NoError(decides(t, b.Server, b.Contoso, listing(false, false, vouch.KindTotp)))
	})

	t.Run("both in one write", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, verify)

		x.NoError(decides(t, b.Server, b.Contoso, listing(false, true, vouch.KindRecovery)))
		x.Equal([]string{vouch.KindRecovery}, enrolRead(t, b, "contoso").GetConfig().GetRecoveryLink())
	})
}

// TestARecoveryLinkListIsNotRefusedForWhatNobodyThereHolds: a list in a
// tenant that does not say `second_factor` is read for whoever has a factor
// of their own, and `totp` or `webauthn` listed in a deployment with no
// `vouch.keys` names a kind nobody there holds: neither is refused.
func TestARecoveryLinkListIsNotRefusedForWhatNobodyThereHolds(t *testing.T) {
	x := require.New(t)
	b := keyedFor(t, func(c *cmd.Config) { c.Vouch.Keys = nil })

	x.NoError(decides(t, b.Server, b.Contoso, listing(false, false, vouch.KindTotp, vouch.KindWebAuthn)))
	x.Equal([]string{vouch.KindTotp, vouch.KindWebAuthn}, enrolRead(t, b, "contoso").GetConfig().GetRecoveryLink())
}

// TestAFileSaysWhatFinishesARecoveryLink: `config.recovery_link` is a key of
// a file like the others -- said as a list, changed and printed as changed,
// `[]` the empty list, left as it is by a file that does not mention it, and
// the file's at a port once the file says it.
func TestAFileSaysWhatFinishesARecoveryLink(t *testing.T) {
	b := keyFor(t, verify)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "resources.yaml")
	apply := func(body string) {
		t.Helper()
		_, err := enrolApply(t, b, path, body, false)
		require.NoError(t, err)
	}
	const head = "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      recovery_codes: true\n"
	const both = head + "      recovery_link: [totp, recovery]\n"

	t.Run("said", func(t *testing.T) {
		x := require.New(t)
		apply(both)
		v := enrolRead(t, b, "acme")
		x.Equal([]string{vouch.KindTotp, vouch.KindRecovery}, v.GetConfig().GetRecoveryLink())
		x.Equal("recovery_codes,recovery_link", v.GetLabels()[app.LabelDeclaredConfig])
	})

	t.Run("changed, and the dry run says so first", func(t *testing.T) {
		x := require.New(t)
		const one = head + "      recovery_link: [recovery]\n"
		got, err := enrolApply(t, b, path, one, true)
		x.NoError(err)
		x.Len(got.Rows, 1)
		x.Equal([]string{"config.recovery_link"}, got.Rows[0].Fields)
		x.Len(enrolRead(t, b, "acme").GetConfig().GetRecoveryLink(), 2, "a dry run wrote")

		apply(one)
		x.Equal([]string{vouch.KindRecovery}, enrolRead(t, b, "acme").GetConfig().GetRecoveryLink())
	})

	t.Run("written empty", func(t *testing.T) {
		x := require.New(t)
		apply(head + "      recovery_link: []\n")
		v := enrolRead(t, b, "acme")
		x.Empty(v.GetConfig().GetRecoveryLink())
		x.Equal("recovery_codes,recovery_link", v.GetLabels()[app.LabelDeclaredConfig])
		apply(both)
	})

	t.Run("left out, left as it is", func(t *testing.T) {
		x := require.New(t)
		apply(head)
		v := enrolRead(t, b, "acme")
		x.Equal([]string{vouch.KindTotp, vouch.KindRecovery}, v.GetConfig().GetRecoveryLink(), "taken away for not being mentioned")
		x.Equal("recovery_codes", v.GetLabels()[app.LabelDeclaredConfig])
	})

	t.Run("the file's at a port, by name", func(t *testing.T) {
		x := require.New(t)
		apply(both)

		ref := app.TenantRef_builder{Alias: z.Ptr("acme")}.Build()
		admin, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Tenant: ref, Alias: z.Ptr("admin")}.Build()}.Build(),
		}.Build())
		x.NoError(err)
		as := bearing(ctx, mintFor(t, ctx, b, mustId(t, admin.GetId()), "theirs", []string{"/roster.*/*"}, time.Time{}))

		_, err = app.NewTenantServiceClient(b.Conn).Update(as, app.TenantUpdateRequest_builder{
			Ref: ref, DateUpdated: enrolRead(t, b, "acme").GetDateUpdated(),
			Config: listing(false, true, vouch.KindTotp),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "config.recovery_link: ")
		x.Len(enrolRead(t, b, "acme").GetConfig().GetRecoveryLink(), 2)
	})
}
