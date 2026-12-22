package cmd_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	entcredential "github.com/lesomnus/roster/internal/ent/credential"
	entholder "github.com/lesomnus/roster/internal/ent/holder"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/server/vouch/vouchtest"
)

// A tenant says a password is no way in on its own (`config.second_factor`,
// #760), and whoever has no second factor sets one up in their sign-in.
// `server/vouch/enrol.go` is the rule and why it is roster's.

const (
	continueAttempt = "/roster.VouchService/Continue"
	enrolAttempt    = "/roster.VouchService/Enrol"

	heldPassword = "correct horse battery staple"
)

// askingBed is contoso saying `second_factor`, a deployment key that signs
// people in as a front door does, and `b.Who` with a password and nothing
// else.
type askingBed struct {
	*keyedBuilt
	ctx context.Context
	as  context.Context

	vouches app.VouchServiceClient
}

func newAskingBed(t *testing.T, methods ...string) *askingBed {
	t.Helper()
	x := require.New(t)

	b := keyFor(t, append([]string{delegate, verify, continueAttempt, enrolAttempt, getMe}, methods...)...)
	ctx := t.Context()

	x.NoError(setFor(ctx, b.Server, b.Who.Bytes(), heldPassword))
	x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{SecondFactor: true}.Build()))

	return &askingBed{keyedBuilt: b, ctx: ctx, as: bearing(ctx, b.Token), vouches: app.NewVouchServiceClient(b.Conn)}
}

// password is the first form: `b.Who`'s right password, by `Delegate`.
func (b *askingBed) password(t *testing.T) *app.VouchDelegateResponse {
	t.Helper()

	res, err := b.vouches.Delegate(b.as, app.VouchDelegateRequest_builder{
		Who:     app.VouchWho_builder{Id: b.Who.Bytes()}.Build(),
		Secret:  []byte(heldPassword),
		Methods: []string{getMe},
	}.Build())
	require.NoError(t, err)

	return res
}

// enrols sets an app up in the attempt `handle` names.
func (b *askingBed) enrols(t *testing.T, as context.Context, handle string) (*app.VouchEnrolResponse, error) {
	t.Helper()

	return b.vouches.Enrol(as, app.VouchEnrolRequest_builder{Continuation: handle, Kind: vouch.KindTotp, Issuer: "Contoso"}.Build())
}

// totps is how many authenticator apps `who` has, confirmed or not.
func (b *askingBed) totps(t *testing.T, who pdid.Id) int {
	t.Helper()

	n, err := b.Ent.Credential.Query().Where(
		entcredential.Kind(vouch.KindTotp),
		entcredential.DateErasedIsNil(),
		entcredential.HasHolderWith(entholder.Id(who.Uuid())),
	).Count(b.ctx)
	require.NoError(t, err)

	return n
}

// failures is what is counted on `who`'s password.
func (b *askingBed) failures(t *testing.T, who pdid.Id) int32 {
	t.Helper()

	v, err := b.Ent.Credential.Query().Where(
		entcredential.Kind(vouch.KindPassword),
		entcredential.DateErasedIsNil(),
		entcredential.HasHolderWith(entholder.Id(who.Uuid())),
	).Only(b.ctx)
	require.NoError(t, err)

	return v.Failures
}

// asksForAnApp is the answer the rule gives: a continuation, nothing to
// offer, and an authenticator app to set up.
func asksForAnApp(t *testing.T, v *app.VouchVerifyResponse, satisfied ...string) {
	t.Helper()
	x := require.New(t)

	x.False(v.GetOk(), "a password alone was a sign-in where the tenant says it is not")
	x.NotEmpty(v.GetContinuation())
	x.Empty(v.GetAvailable())
	x.Equal([]string{vouch.KindTotp}, v.GetEnrol())
	x.Equal(satisfied, v.GetSatisfied())
}

// TestAPasswordAloneIsNoSignInWhereTheTenantSaysSo: in a tenant that says
// `second_factor`, a right password for somebody with no second factor is a
// continuation with nothing available and `enrol` `["totp"]`, at `Delegate`
// and at `Verify`, and `Delegate` mints nothing from it.
func TestAPasswordAloneIsNoSignInWhereTheTenantSaysSo(t *testing.T) {
	x := require.New(t)
	b := newAskingBed(t)

	res := b.password(t)
	asksForAnApp(t, res.GetVerified(), vouch.KindPassword)
	x.Empty(res.GetToken(), "a delegation was minted on a password alone")

	v, err := b.vouches.Verify(b.as, app.VouchVerifyRequest_builder{
		Who:    app.VouchWho_builder{Id: b.Who.Bytes()}.Build(),
		Secret: []byte(heldPassword),
	}.Build())
	x.NoError(err)
	asksForAnApp(t, v, vouch.KindPassword)
}

// TestWhoeverHasNoSecondFactorSetsOneUpInTheirSignIn: `Enrol` with the
// attempt, then `Continue` with the app's first code, is `ok` with
// `password` then `totp`; the app is confirmed; and the next sign-in is a
// password and then a code, with nothing to set up.
func TestWhoeverHasNoSecondFactorSetsOneUpInTheirSignIn(t *testing.T) {
	x := require.New(t)
	b := newAskingBed(t)

	first := b.password(t).GetVerified()
	set, err := b.enrols(t, b.as, first.GetContinuation())
	x.NoError(err)
	x.NotEmpty(set.GetSeed())
	x.Contains(set.GetUri(), "otpauth://totp/")
	x.Contains(set.GetUri(), "issuer=Contoso")

	v := set.GetVerified()
	x.False(v.GetOk())
	x.NotEmpty(v.GetContinuation())
	x.NotEqual(first.GetContinuation(), v.GetContinuation(), "the attempt was not spent")
	x.Empty(v.GetEnrol())
	x.Equal([]string{vouch.KindPassword}, v.GetSatisfied())
	x.Len(v.GetAvailable(), 1)
	x.Equal(vouch.KindTotp, v.GetAvailable()[0].GetKind())
	x.Equal(1, b.totps(t, b.Who))

	// The code before this one, which the drift window takes, so that the
	// next sign-in's is not a replay of it.
	seed := seedOf(t, set.GetSeed())
	done, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
		Continuation: v.GetContinuation(),
		Kind:         vouch.KindTotp,
		Secret:       []byte(vouchtest.CodeBefore(seed)),
	}.Build())
	x.NoError(err)
	x.True(done.GetVerified().GetOk(), "the first code did not finish the sign-in")
	x.Equal([]string{vouch.KindPassword, vouch.KindTotp}, done.GetVerified().GetSatisfied())

	me, err := app.NewMeServiceClient(b.Conn).Get(acting(b.ctx, b.Token, delegates(t, b.ctx, b.keyedBuilt, b.Who, []string{getMe}, time.Minute)),
		app.MeGetRequest_builder{}.Build())
	x.NoError(err)
	apps := 0
	for _, c := range me.GetCredentials() {
		if c.GetKind() == vouch.KindTotp {
			apps++
			x.False(c.GetUnconfirmed(), "the app set up in the sign-in is not confirmed")
		}
	}
	x.Equal(1, apps)

	t.Run("and the next sign-in is a password and then a code", func(t *testing.T) {
		x := require.New(t)

		next := b.password(t)
		x.False(next.GetVerified().GetOk())
		x.Empty(next.GetVerified().GetEnrol(), "somebody with an app was asked to set one up again")
		x.Len(next.GetVerified().GetAvailable(), 1)
		x.Equal(vouch.KindTotp, next.GetVerified().GetAvailable()[0].GetKind())

		in, err := b.vouches.Delegate(b.as, app.VouchDelegateRequest_builder{
			Continuation: next.GetVerified().GetContinuation(),
			Kind:         vouch.KindTotp,
			Secret:       []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
			Methods:      []string{getMe},
		}.Build())
		x.NoError(err)
		x.True(in.GetVerified().GetOk())
		x.NotEmpty(in.GetToken())
	})
}

// TestAWrongFirstCodeSpendsTheAttemptAndTheNextOneReplacesTheApp: a wrong
// first code spends the attempt and is counted on the password, where a
// wrong code at a second form is; and the next attempt's `Enrol` replaces
// the app nobody confirmed, so there is one row and not two.
func TestAWrongFirstCodeSpendsTheAttemptAndTheNextOneReplacesTheApp(t *testing.T) {
	x := require.New(t)
	b := newAskingBed(t)

	set, err := b.enrols(t, b.as, b.password(t).GetVerified().GetContinuation())
	x.NoError(err)
	handle := set.GetVerified().GetContinuation()

	wrong, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
		Continuation: handle, Kind: vouch.KindTotp, Secret: []byte(wrongCode(seedOf(t, set.GetSeed()))),
	}.Build())
	x.NoError(err)
	x.False(wrong.GetVerified().GetOk())
	x.Empty(wrong.GetVerified().GetContinuation())
	x.EqualValues(1, b.failures(t, b.Who), "a wrong first code was not counted where a wrong code is")

	again, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
		Continuation: handle, Kind: vouch.KindTotp, Secret: []byte(vouch.CodeAt(seedOf(t, set.GetSeed()), time.Now().Unix()/30)),
	}.Build())
	x.NoError(err)
	x.False(again.GetVerified().GetOk(), "an attempt a wrong code spent was finished")

	next, err := b.enrols(t, b.as, b.password(t).GetVerified().GetContinuation())
	x.NoError(err)
	x.NotEqual(set.GetSeed(), next.GetSeed())
	x.Equal(1, b.totps(t, b.Who), "a set-up left half way is a second row")

	done, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
		Continuation: next.GetVerified().GetContinuation(),
		Kind:         vouch.KindTotp,
		Secret:       []byte(vouch.CodeAt(seedOf(t, next.GetSeed()), time.Now().Unix()/30)),
	}.Build())
	x.NoError(err)
	x.True(done.GetVerified().GetOk(), "the replaced app's code did not finish the sign-in")
}

// wrongCode is six digits the seed makes at none of the steps the drift
// window takes.
func wrongCode(seed []byte) string {
	now := time.Now().Unix() / 30
	for _, v := range []string{"000000", "111111", "222222", "333333"} {
		if v != vouch.CodeAt(seed, now-1) && v != vouch.CodeAt(seed, now) && v != vouch.CodeAt(seed, now+1) {
			return v
		}
	}

	return "444444"
}

// TestEnrolIsRefusedAsADeadAttemptIs: `Enrol` is the `no` a dead
// continuation gets for somebody who has a confirmed factor -- a password
// proved, their own app outstanding, which is the check that matters -- in
// a tenant that does not say it, for an attempt another caller was issued,
// and for one already spent; and a kind that is not `totp` is
// `InvalidArgument`.
func TestEnrolIsRefusedAsADeadAttemptIs(t *testing.T) {
	refused := func(t *testing.T, res *app.VouchEnrolResponse, err error) {
		t.Helper()
		x := require.New(t)

		x.NoError(err)
		x.Empty(res.GetSeed(), "a seed was answered for an attempt that is not this rule's")
		x.Empty(res.GetUri())
		x.False(res.GetVerified().GetOk())
		x.Empty(res.GetVerified().GetContinuation())
	}

	t.Run("for somebody whose own app is outstanding", func(t *testing.T) {
		x := require.New(t)
		b := newAskingBed(t)
		seed := enrolled(t, b.ctx, b.Ungated.Credential(), b.keyed(t), b.Who)

		first := b.password(t).GetVerified()
		x.Empty(first.GetEnrol())
		x.Len(first.GetAvailable(), 1)

		res, err := b.enrols(t, b.as, first.GetContinuation())
		refused(t, res, err)
		x.Equal(1, b.totps(t, b.Who), "a password alone set up an app beside somebody's own")

		// And the attempt is spent: the app they have does not finish it.
		v, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
			Continuation: first.GetContinuation(), Kind: vouch.KindTotp,
			Secret: []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
		}.Build())
		x.NoError(err)
		x.False(v.GetVerified().GetOk())
	})

	t.Run("in a tenant that does not say it", func(t *testing.T) {
		// The tenant's check alone: nobody's app, an attempt answered `enrol`
		// while the tenant said it, and then the tenant stops saying it.
		x := require.New(t)
		b := newAskingBed(t)

		first := b.password(t).GetVerified()
		asksForAnApp(t, first, vouch.KindPassword)
		x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{}.Build()))

		res, err := b.enrols(t, b.as, first.GetContinuation())
		refused(t, res, err)
		x.Zero(b.totps(t, b.Who), "an app was set up in a tenant that no longer asks for one")

		// And a password alone is a sign-in there again.
		x.True(b.password(t).GetVerified().GetOk())
	})

	t.Run("for an attempt another caller was issued", func(t *testing.T) {
		b := newAskingBed(t)
		theirs := bearing(b.ctx, keyed(t, b.ctx, b.keyedBuilt, "another-app", []string{enrolAttempt}))

		res, err := b.enrols(t, theirs, b.password(t).GetVerified().GetContinuation())
		refused(t, res, err)
		require.Zero(t, b.totps(t, b.Who))
	})

	t.Run("for an attempt already spent", func(t *testing.T) {
		x := require.New(t)
		b := newAskingBed(t)
		handle := b.password(t).GetVerified().GetContinuation()

		_, err := b.enrols(t, b.as, handle)
		x.NoError(err)

		res, err := b.enrols(t, b.as, handle)
		refused(t, res, err)
	})

	t.Run("for a kind that is not an authenticator app", func(t *testing.T) {
		x := require.New(t)
		b := newAskingBed(t)
		handle := b.password(t).GetVerified().GetContinuation()

		for _, kind := range []string{vouch.KindWebAuthn, vouch.KindPassword, ""} {
			_, err := b.vouches.Enrol(b.as, app.VouchEnrolRequest_builder{Continuation: handle, Kind: kind}.Build())
			x.Equal(codes.InvalidArgument, status.Code(err), "%q: %v", kind, err)
		}
		x.Zero(b.totps(t, b.Who))
	})
}

// TestSomebodyWithASecondFactorSignsInAsBeforeWhereTheTenantSaysSo: where
// the tenant says `second_factor`, somebody with a confirmed app is half way
// after their password, with nothing to set up, and the code finishes it.
func TestSomebodyWithASecondFactorSignsInAsBeforeWhereTheTenantSaysSo(t *testing.T) {
	x := require.New(t)
	b := newAskingBed(t)
	seed := enrolled(t, b.ctx, b.Ungated.Credential(), b.keyed(t), b.Who)

	first := b.password(t).GetVerified()
	x.False(first.GetOk())
	x.Empty(first.GetEnrol())
	x.Len(first.GetAvailable(), 1)

	done, err := b.vouches.Delegate(b.as, app.VouchDelegateRequest_builder{
		Continuation: first.GetContinuation(),
		Kind:         vouch.KindTotp,
		Secret:       []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
		Methods:      []string{getMe},
	}.Build())
	x.NoError(err)
	x.True(done.GetVerified().GetOk())
	x.NotEmpty(done.GetToken())
}

// TestAPasswordAloneSignsInWhereTheTenantDoesNotSaySo: unsaid, and said
// false, a password alone is `ok` as it always was.
func TestAPasswordAloneSignsInWhereTheTenantDoesNotSaySo(t *testing.T) {
	b := newAskingBed(t)

	for name, cfg := range map[string]*app.TenantConfig{
		"unsaid":     app.TenantConfig_builder{}.Build(),
		"said false": app.TenantConfig_builder{SecondFactor: false, Leave: true}.Build(),
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			x.NoError(decides(t, b.Server, b.Contoso, cfg))

			res := b.password(t)
			x.True(res.GetVerified().GetOk())
			x.NotEmpty(res.GetToken())
			x.Empty(res.GetVerified().GetEnrol())
		})
	}
}

// TestARecoveryLinkIsHeldAndAnInvitationIsNot: a recovery link stands where
// the password would, so where the tenant lists an authenticator app among
// what finishes one (`config.recovery_link`), somebody with no factor is asked
// to set one up and somebody with one is half way; an invitation signs
// somebody in as it does today, and so does choosing a first password after
// it, whose first use is held.
func TestARecoveryLinkIsHeldAndAnInvitationIsNot(t *testing.T) {
	byApp := app.TenantConfig_builder{SecondFactor: true, RecoveryLink: []string{vouch.KindTotp}}.Build()

	t.Run("a recovery link, for somebody with no factor", func(t *testing.T) {
		x := require.New(t)
		b := newAskingBed(t, link, redeem)
		x.NoError(decides(t, b.Server, b.Contoso, byApp))

		made, err := b.vouches.Link(b.as, app.VouchLinkRequest_builder{Who: app.VouchWho_builder{Id: b.Who.Bytes()}.Build()}.Build())
		x.NoError(err)
		res, err := b.vouches.Redeem(b.as, app.VouchRedeemRequest_builder{Token: made.GetToken(), Methods: []string{getMe}}.Build())
		x.NoError(err)
		asksForAnApp(t, res.GetVerified(), vouch.KindLink)
		x.Empty(res.GetToken(), "a mailbox was an account")

		set, err := b.enrols(t, b.as, res.GetVerified().GetContinuation())
		x.NoError(err)
		done, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
			Continuation: set.GetVerified().GetContinuation(), Kind: vouch.KindTotp,
			Secret: []byte(vouch.CodeAt(seedOf(t, set.GetSeed()), time.Now().Unix()/30)),
		}.Build())
		x.NoError(err)
		x.True(done.GetVerified().GetOk())
		x.Equal([]string{vouch.KindLink, vouch.KindTotp}, done.GetVerified().GetSatisfied())
	})

	t.Run("a recovery link, for somebody with one", func(t *testing.T) {
		x := require.New(t)
		b := newAskingBed(t, link, redeem)
		x.NoError(decides(t, b.Server, b.Contoso, byApp))
		enrolled(t, b.ctx, b.Ungated.Credential(), b.keyed(t), b.Who)

		made, err := b.vouches.Link(b.as, app.VouchLinkRequest_builder{Who: app.VouchWho_builder{Id: b.Who.Bytes()}.Build()}.Build())
		x.NoError(err)
		res, err := b.vouches.Redeem(b.as, app.VouchRedeemRequest_builder{Token: made.GetToken(), Methods: []string{getMe}}.Build())
		x.NoError(err)
		x.False(res.GetVerified().GetOk())
		x.Empty(res.GetVerified().GetEnrol())
		x.Len(res.GetVerified().GetAvailable(), 1)
		x.Empty(res.GetToken())
	})

	t.Run("an invitation, and the first password chosen after it", func(t *testing.T) {
		x := require.New(t)
		b := newInvitingBed(t, nil)
		x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{SecondFactor: true}.Build()))
		permits(t, b.ctx, b.keyedBuilt, b.Contoso, b.front, "signs-in", delegate)

		erlich := b.person(t, "erlich")
		res, err := b.redeems(t, b.atFront(), b.invited(t, erlich), getMe, setPassword)
		x.NoError(err)
		x.True(res.GetVerified().GetOk(), "an invitation was held")
		x.Empty(res.GetVerified().GetEnrol())
		x.NotEmpty(res.GetToken())

		as := metadata.NewOutgoingContext(b.ctx, metadata.Pairs(
			"authorization", "Bearer "+b.Token, keys.HeaderAt, "contoso.example", keys.HeaderActing, res.GetToken()))
		_, err = app.NewCredentialServiceClient(b.Conn).Set(as, app.CredentialSetRequest_builder{
			Holder: app.HolderRef_builder{Id: erlich.Bytes()}.Build(),
			Secret: []byte("a password of erlich's own choosing"),
		}.Build())
		x.NoError(err, "somebody let in by an invitation could not choose a first password")

		first, err := b.vouches.Delegate(b.atFront(), app.VouchDelegateRequest_builder{
			Who:     app.VouchWho_builder{Id: erlich.Bytes()}.Build(),
			Secret:  []byte("a password of erlich's own choosing"),
			Methods: []string{getMe},
		}.Build())
		x.NoError(err)
		asksForAnApp(t, first.GetVerified(), vouch.KindPassword)
	})
}

// TestADirectorysWordIsNotHeld: where the tenant says `second_factor`, a
// sign-in through a provider (`Accept`) is a sign-in, and so is the link a
// front door hands a browser on one, spent at the user console: what stands
// between somebody and a directory's sign-in is the directory's to ask.
func TestADirectorysWordIsNotHeld(t *testing.T) {
	x := require.New(t)
	b := keyedFor(t, func(c *cmd.Config) { c.SignIn.Enabled = true }, accept, listPeople)
	ctx := t.Context()

	answersAt(t, b.Server, b.Contoso, "contoso.example")
	x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{
		FrontDoor: "https://account.contoso.example", SecondFactor: true,
	}.Build()))
	arrivesThrough(t, b.Server, b.Contoso, "entra")
	mustIdentity(t, ctx, b.Server, b.Who, "entra", "entra-subject-1")
	x.NoError(setFor(ctx, b.Server, b.Who.Bytes(), heldPassword))
	mayList(t, ctx, b, b.Who, listPeople)

	res, err := app.NewVouchServiceClient(b.Conn).Accept(bearing(ctx, b.Token), app.VouchAcceptRequest_builder{
		Claim:   claimBy(b.Contoso, "entra", "entra-subject-1"),
		Methods: []string{listPeople},
		At:      "contoso.example",
	}.Build())
	x.NoError(err)
	x.True(res.GetVerified().GetOk(), "a directory's word was held")
	x.NotEmpty(res.GetToken())

	var h metadata.MD
	at := metadata.NewOutgoingContext(ctx, arrivingAt(t, "contoso.example"))
	_, err = app.NewAuthServiceClient(b.Conn).SignIn(at, app.AuthSignInRequest_builder{Link: res.GetLink()}.Build(), grpc.Header(&h))
	x.NoError(err, "the link a front door handed on was held")
	x.NotEmpty(cookieIn(t, h))
}

// consoleBed is the user console's door at contoso, which says
// `second_factor`, and `b.Who` with a password and nothing else.
type consoleBed struct {
	*keyedBuilt
	ctx context.Context

	// at is a call arriving at contoso's name, as a browser's does.
	at    context.Context
	auths app.AuthServiceClient
}

func newConsoleBed(t *testing.T, with func(*cmd.Config), methods ...string) *consoleBed {
	t.Helper()
	x := require.New(t)

	b := keyedFor(t, func(c *cmd.Config) {
		c.SignIn.Enabled = true
		if with != nil {
			with(c)
		}
	}, methods...)
	ctx := t.Context()

	answersAt(t, b.Server, b.Contoso, "contoso.example")
	x.NoError(setFor(ctx, b.Server, b.Who.Bytes(), heldPassword))
	x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{SecondFactor: true}.Build()))

	return &consoleBed{
		keyedBuilt: b, ctx: ctx,
		at:    metadata.NewOutgoingContext(ctx, arrivingAt(t, "contoso.example")),
		auths: app.NewAuthServiceClient(b.Conn),
	}
}

// signIn is a call to `AuthService/SignIn` at `at`, and the cookie it set,
// empty where it set none.
func (b *consoleBed) signIn(at context.Context, req *app.AuthSignInRequest) (*app.AuthSignInResponse, string, error) {
	var h metadata.MD
	res, err := b.auths.SignIn(at, req, grpc.Header(&h))

	return res, cookieOf(h), err
}

// password is the first form: `b.Who`'s right password, at contoso's name.
func (b *consoleBed) password(t *testing.T) *app.AuthSignInResponse {
	t.Helper()
	x := require.New(t)

	res, cookie, err := b.signIn(b.at, app.AuthSignInRequest_builder{Alias: "someone", Secret: []byte(heldPassword)}.Build())
	x.NoError(err)
	x.Empty(cookie, "a session was minted on a password alone")

	return res
}

// enrols is `AuthService/Enrol` at `at` with the attempt `handle` names.
func (b *consoleBed) enrols(at context.Context, handle string) (*app.AuthEnrolResponse, error) {
	return b.auths.Enrol(at, app.AuthEnrolRequest_builder{Continuation: handle, Kind: vouch.KindTotp}.Build())
}

// TestTheUserConsolesSignInLetsNobodyInOnAPasswordAloneWhereTheTenantSaysSo:
// `AuthService/SignIn` answers the attempt it cannot finish as it answers
// half way -- a continuation and nothing to offer -- with `enrol` `["totp"]`,
// and mints no session. `AuthService/Enrol` with it answers a seed, an
// address named by the tenant, and a new continuation whose one factor is
// the app; the app's first code at `SignIn` sets the cookie and confirms it;
// and the next sign-in is a password and then a code, with nothing to set
// up.
func TestTheUserConsolesSignInLetsNobodyInOnAPasswordAloneWhereTheTenantSaysSo(t *testing.T) {
	x := require.New(t)
	b := newConsoleBed(t, nil)

	res := b.password(t)
	x.NotEmpty(res.GetContinuation())
	x.Empty(res.GetAvailable())
	x.Equal([]string{vouch.KindTotp}, res.GetEnrol())

	set, err := b.enrols(b.at, res.GetContinuation())
	x.NoError(err)
	x.NotEmpty(set.GetSeed())
	x.Contains(set.GetUri(), "otpauth://totp/")
	// contoso has no name here, so it is its alias that the app shows.
	x.Contains(set.GetUri(), "issuer=contoso")
	x.NotEmpty(set.GetContinuation())
	x.NotEqual(res.GetContinuation(), set.GetContinuation(), "the attempt was not spent")
	x.Len(set.GetAvailable(), 1)
	x.Equal(vouch.KindTotp, set.GetAvailable()[0].GetKind())

	// The code before this one, which the drift window takes, so that the
	// next sign-in's is not a replay of it.
	seed := seedOf(t, set.GetSeed())
	done, cookie, err := b.signIn(b.at, app.AuthSignInRequest_builder{
		Continuation: set.GetContinuation(),
		Kind:         vouch.KindTotp,
		Name:         set.GetAvailable()[0].GetName(),
		Secret:       []byte(vouchtest.CodeBefore(seed)),
	}.Build())
	x.NoError(err)
	x.NotEmpty(cookie, "the first code did not finish the sign-in")
	x.Empty(done.GetContinuation())

	v, err := b.Ungated.Holder().SignsIn(b.ctx, app.HolderSignsInRequest_builder{
		Ref: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	apps := 0
	for _, c := range v.GetCredentials() {
		if c.GetKind() == vouch.KindTotp {
			apps++
			x.False(c.GetUnconfirmed(), "the app set up at the user console is not confirmed")
		}
	}
	x.Equal(1, apps)

	t.Run("and the next sign-in is a password and then a code", func(t *testing.T) {
		x := require.New(t)

		next := b.password(t)
		x.NotEmpty(next.GetContinuation())
		x.Empty(next.GetEnrol(), "somebody with an app was asked to set one up again")
		x.Len(next.GetAvailable(), 1)
		x.Equal(vouch.KindTotp, next.GetAvailable()[0].GetKind())

		_, cookie, err := b.signIn(b.at, app.AuthSignInRequest_builder{
			Continuation: next.GetContinuation(),
			Kind:         vouch.KindTotp,
			Secret:       []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
		}.Build())
		x.NoError(err)
		x.NotEmpty(cookie)
	})
}

// TestAWrongFirstCodeAtTheUserConsoleSetsNoCookieAndSpendsTheAttempt: a wrong
// first code after `AuthService/Enrol` is the `no` a wrong code gets, sets no
// cookie, spends the attempt, and is counted on the password, where a wrong
// code at the user console's second form is.
func TestAWrongFirstCodeAtTheUserConsoleSetsNoCookieAndSpendsTheAttempt(t *testing.T) {
	x := require.New(t)
	b := newConsoleBed(t, nil)

	set, err := b.enrols(b.at, b.password(t).GetContinuation())
	x.NoError(err)
	seed := seedOf(t, set.GetSeed())

	_, cookie, err := b.signIn(b.at, app.AuthSignInRequest_builder{
		Continuation: set.GetContinuation(), Kind: vouch.KindTotp, Secret: []byte(wrongCode(seed)),
	}.Build())
	x.Equal(codes.Unauthenticated, status.Code(err), "%v", err)
	x.Empty(cookie, "a wrong first code set a cookie")

	failures, err := b.Ent.Credential.Query().Where(
		entcredential.Kind(vouch.KindPassword),
		entcredential.DateErasedIsNil(),
		entcredential.HasHolderWith(entholder.Id(b.Who.Uuid())),
	).Only(b.ctx)
	x.NoError(err)
	x.EqualValues(1, failures.Failures, "a wrong first code was not counted where a wrong code is")

	_, cookie, err = b.signIn(b.at, app.AuthSignInRequest_builder{
		Continuation: set.GetContinuation(), Kind: vouch.KindTotp,
		Secret: []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
	}.Build())
	x.Equal(codes.Unauthenticated, status.Code(err), "an attempt a wrong code spent was finished: %v", err)
	x.Empty(cookie)
}

// TestTheUserConsolesSetUpIsRefusedAsADeadAttemptIs: `AuthService/Enrol` is
// the `no` a wrong password gets, and sets nothing up, for somebody whose own
// app is outstanding, for an attempt begun at another tenant's name, for one
// a key was issued, and for one already spent; and a kind that is not `totp`
// is `InvalidArgument`, as `Vouch.Enrol` answers it.
func TestTheUserConsolesSetUpIsRefusedAsADeadAttemptIs(t *testing.T) {
	refused := func(t *testing.T, res *app.AuthEnrolResponse, err error) {
		t.Helper()
		x := require.New(t)

		x.Equal(codes.Unauthenticated, status.Code(err), "%v", err)
		x.Empty(res.GetSeed(), "a seed was answered for an attempt that is not this rule's")
	}
	totps := func(t *testing.T, b *consoleBed) int {
		t.Helper()

		n, err := b.Ent.Credential.Query().Where(
			entcredential.Kind(vouch.KindTotp),
			entcredential.DateErasedIsNil(),
			entcredential.HasHolderWith(entholder.Id(b.Who.Uuid())),
		).Count(b.ctx)
		require.NoError(t, err)

		return n
	}

	t.Run("for somebody whose own app is outstanding", func(t *testing.T) {
		x := require.New(t)
		b := newConsoleBed(t, nil)
		seed := enrolled(t, b.ctx, b.Ungated.Credential(), b.keyed(t), b.Who)

		first := b.password(t)
		x.Empty(first.GetEnrol())
		x.Len(first.GetAvailable(), 1)

		res, err := b.enrols(b.at, first.GetContinuation())
		refused(t, res, err)
		x.Equal(1, totps(t, b), "a password alone set up an app beside somebody's own")

		// And the attempt is spent: the app they have does not finish it.
		_, cookie, err := b.signIn(b.at, app.AuthSignInRequest_builder{
			Continuation: first.GetContinuation(), Kind: vouch.KindTotp,
			Secret: []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
		}.Build())
		x.Equal(codes.Unauthenticated, status.Code(err), "%v", err)
		x.Empty(cookie)
	})

	t.Run("for an attempt begun at another tenant's name", func(t *testing.T) {
		b := newConsoleBed(t, nil)
		fabrikam := add(t, b.ctx, b.Server, "fabrikam")
		answersAt(t, b.Server, fabrikam, "fabrikam.example")

		res, err := b.enrols(metadata.NewOutgoingContext(b.ctx, arrivingAt(t, "fabrikam.example")), b.password(t).GetContinuation())
		refused(t, res, err)
		require.Zero(t, totps(t, b))
	})

	t.Run("for an attempt a key was issued", func(t *testing.T) {
		x := require.New(t)
		b := newConsoleBed(t, nil, delegate)

		// A front door's first form: `Delegate`'s continuation, issued to the
		// key that asked, which is not this door.
		theirs, err := app.NewVouchServiceClient(b.Conn).Delegate(bearing(b.ctx, b.Token), app.VouchDelegateRequest_builder{
			Who:     app.VouchWho_builder{Id: b.Who.Bytes()}.Build(),
			Secret:  []byte(heldPassword),
			Methods: []string{delegate},
		}.Build())
		x.NoError(err)
		asksForAnApp(t, theirs.GetVerified(), vouch.KindPassword)

		res, err := b.enrols(b.at, theirs.GetVerified().GetContinuation())
		refused(t, res, err)
		x.Zero(totps(t, b))
	})

	t.Run("for an attempt already spent", func(t *testing.T) {
		x := require.New(t)
		b := newConsoleBed(t, nil)
		handle := b.password(t).GetContinuation()

		_, err := b.enrols(b.at, handle)
		x.NoError(err)

		res, err := b.enrols(b.at, handle)
		refused(t, res, err)
		x.Equal(1, totps(t, b))
	})

	t.Run("for a kind that is not an authenticator app", func(t *testing.T) {
		x := require.New(t)
		b := newConsoleBed(t, nil)
		handle := b.password(t).GetContinuation()

		for _, kind := range []string{vouch.KindWebAuthn, vouch.KindPassword, ""} {
			_, err := b.auths.Enrol(b.at, app.AuthEnrolRequest_builder{Continuation: handle, Kind: kind}.Build())
			x.Equal(codes.InvalidArgument, status.Code(err), "%q: %v", kind, err)
		}
		x.Zero(totps(t, b))
	})
}

// TestTheConsolesSetUpIsServedAndCountedAsItsSignInIs: `AuthService/Enrol`
// needs no credential, as `AuthService/SignIn` does not, and what it begins
// is counted by the deployment's own lockout, as `SignIn` is: where the
// deployment closes an account at the first wrong answer, a wrong first code
// after a set-up closes it, and the right password is refused after it.
func TestTheConsolesSetUpIsServedAndCountedAsItsSignInIs(t *testing.T) {
	x := require.New(t)

	x.True(cmd.Public(app.AuthService_SignIn_FullMethodName))
	x.Equal(cmd.Public(app.AuthService_SignIn_FullMethodName), cmd.Public(app.AuthService_Enrol_FullMethodName),
		"the set-up is served to somebody signing in otherwise than the sign-in is")

	b := newConsoleBed(t, func(c *cmd.Config) {
		c.Vouch.Lockout = cmd.LockoutConfig{Failures: 1, For: time.Hour}
	})

	// A call with no credential at all, as a browser's first is.
	set, err := b.enrols(b.at, b.password(t).GetContinuation())
	x.NoError(err)

	_, _, err = b.signIn(b.at, app.AuthSignInRequest_builder{
		Continuation: set.GetContinuation(), Kind: vouch.KindTotp, Secret: []byte(wrongCode(seedOf(t, set.GetSeed()))),
	}.Build())
	x.Equal(codes.Unauthenticated, status.Code(err), "%v", err)

	_, cookie, err := b.signIn(b.at, app.AuthSignInRequest_builder{Alias: "someone", Secret: []byte(heldPassword)}.Build())
	x.Equal(codes.Unauthenticated, status.Code(err),
		"a wrong first code did not close the account at the deployment's number: %v", err)
	x.Empty(cookie)
}

// TestAnOperatorIsHeldWhereTheirOwnPlaneSaysSo: `roster control tenant
// update` writes `config.second_factor` on the control plane's own tenant,
// and from then on the operator, with a password and nothing else, is not
// signed in at the admin console on it alone: `AuthService/SignIn` answers
// `enrol`, `AuthService/Enrol` sets an authenticator app up, and its first
// code sets the cookie, as at any tenant's console.
func TestAnOperatorIsHeldWhereTheirOwnPlaneSaysSo(t *testing.T) {
	x := require.New(t)

	s, c, out := adminDeployment(t, func(c *cmd.Config) {
		c.Vouch.Keys = []string{"one:" + base64.StdEncoding.EncodeToString(freshKey(t))}
	})
	password := passwordFrom(t, out)
	c.Client.As = "admin" // who `init` made, named at the box (#284)

	own, err := s.Control.Ent.Tenant.Query().Only(t.Context())
	x.NoError(err)
	said, err := entities(t, &c, "control", "tenant", "update", "@"+own.Alias, fmt.Sprintf(
		`{"date_updated":%q,"config":{"second_factor":true}}`, own.DateUpdated.UTC().Format(time.RFC3339Nano)))
	x.NoError(err, said)

	g, err := s.GrpcAdmin(t.Context(), c)
	x.NoError(err)
	auth := app.NewAuthServiceClient(pdtest.Serve(t, g))
	signIn := func(req *app.AuthSignInRequest) (*app.AuthSignInResponse, string, error) {
		var h metadata.MD
		res, err := auth.SignIn(t.Context(), req, grpc.Header(&h))

		return res, cookieOf(h), err
	}

	first, cookie, err := signIn(app.AuthSignInRequest_builder{Alias: "admin", Secret: []byte(password)}.Build())
	x.NoError(err)
	x.Empty(cookie, "an operator was signed in on a password alone where their plane says it is not enough")
	x.Empty(first.GetAvailable())
	x.Equal([]string{vouch.KindTotp}, first.GetEnrol())

	set, err := auth.Enrol(t.Context(), app.AuthEnrolRequest_builder{Continuation: first.GetContinuation(), Kind: vouch.KindTotp}.Build())
	x.NoError(err)
	x.Contains(set.GetUri(), "otpauth://totp/")
	x.Len(set.GetAvailable(), 1)

	done, cookie, err := signIn(app.AuthSignInRequest_builder{
		Continuation: set.GetContinuation(),
		Kind:         vouch.KindTotp,
		Secret:       []byte(vouch.CodeAt(seedOf(t, set.GetSeed()), time.Now().Unix()/30)),
	}.Build())
	x.NoError(err)
	x.Empty(done.GetContinuation())
	x.NotEmpty(cookie, "the first code did not sign the operator in")
}

// TestTurningTheSecondFactorOnNeedsAKey: with no `vouch.keys`, every write
// that can set `second_factor` -- `Add`, `Update`, `Patch`, `Provision` and a
// resources file -- refuses it, naming both; with a key it is taken; and
// turning it off, or writing it false, is never refused.
func TestTurningTheSecondFactorOnNeedsAKey(t *testing.T) {
	on := app.TenantConfig_builder{SecondFactor: true}.Build()
	names := func(t *testing.T, err error) {
		t.Helper()
		x := require.New(t)

		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "config.second_factor")
		x.ErrorContains(err, "vouch.keys")
	}
	asking := func() cmd.TenantTemplate {
		tm := loftTemplate()
		tm.Config.SecondFactor = z.Ptr(true)

		return tm
	}

	t.Run("refused with no key", func(t *testing.T) {
		x := require.New(t)
		b := keyedFor(t, func(c *cmd.Config) {
			c.Vouch.Keys = nil
			c.Tenant.Templates = map[string]cmd.TenantTemplate{"loft": asking()}
		}, app.TenantService_Provision_FullMethodName)
		ctx := t.Context()

		_, err := b.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "newco", Config: on}.Build())
		names(t, err)

		names(t, decides(t, b.Server, b.Contoso, on))

		got := enrolRead(t, b, "contoso")
		_, err = b.Ungated.Tenant().Patch(ctx, app.TenantPatchRequest_builder{
			Ref: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), DateUpdated: got.GetDateUpdated(), Config: on,
		}.Build())
		names(t, err)

		_, err = provision(b, "newco", nil, "")
		names(t, err)

		_, err = enrolApply(t, b, filepath.Join(t.TempDir(), "resources.yaml"),
			"resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      second_factor: true\n", false)
		x.ErrorContains(err, "config.second_factor")
		x.ErrorContains(err, "vouch.keys")

		x.False(enrolRead(t, b, "contoso").GetConfig().GetSecondFactor())
	})

	t.Run("off is never refused", func(t *testing.T) {
		x := require.New(t)
		b := keyedFor(t, func(c *cmd.Config) { c.Vouch.Keys = nil })

		x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{SecondFactor: false}.Build()))
		_, err := enrolApply(t, b, filepath.Join(t.TempDir(), "resources.yaml"),
			"resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      second_factor: false\n", false)
		x.NoError(err)
	})

	t.Run("taken with a key", func(t *testing.T) {
		x := require.New(t)
		b := keyedFor(t, func(c *cmd.Config) {
			c.Tenant.Templates = map[string]cmd.TenantTemplate{"loft": asking()}
		}, app.TenantService_Provision_FullMethodName)

		x.NoError(decides(t, b.Server, b.Contoso, on))
		x.True(enrolRead(t, b, "contoso").GetConfig().GetSecondFactor())

		_, err := provision(b, "newco", nil, "")
		x.NoError(err)
		x.True(enrolRead(t, b, "newco").GetConfig().GetSecondFactor(), "a template's word was not carried")
	})
}

// TestAFileSaysWhetherAPasswordIsAWayInOnItsOwn: `config.second_factor` is a
// key of a file like the others -- said, changed, left as it is by a file
// that does not mention it, and the file's at a port once the file says it.
func TestAFileSaysWhetherAPasswordIsAWayInOnItsOwn(t *testing.T) {
	b := keyFor(t, verify)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "resources.yaml")
	apply := func(body string) {
		t.Helper()
		_, err := enrolApply(t, b, path, body, false)
		require.NoError(t, err)
	}
	const on = "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      second_factor: true\n"

	t.Run("said", func(t *testing.T) {
		x := require.New(t)
		apply(on)
		v := enrolRead(t, b, "acme")
		x.True(v.GetConfig().GetSecondFactor())
		x.Equal("second_factor", v.GetLabels()[app.LabelDeclaredConfig])
	})

	t.Run("changed, and the dry run says so first", func(t *testing.T) {
		x := require.New(t)
		const off = "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      second_factor: false\n"
		got, err := enrolApply(t, b, path, off, true)
		x.NoError(err)
		x.Len(got.Rows, 1)
		x.Equal([]string{"config.second_factor"}, got.Rows[0].Fields)
		x.True(enrolRead(t, b, "acme").GetConfig().GetSecondFactor(), "a dry run wrote")

		apply(off)
		x.False(enrolRead(t, b, "acme").GetConfig().GetSecondFactor())
		apply(on)
	})

	t.Run("left out, left as it is", func(t *testing.T) {
		x := require.New(t)
		apply("resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      leave: true\n")
		x.True(enrolRead(t, b, "acme").GetConfig().GetSecondFactor(), "taken away for not being mentioned")
	})

	t.Run("the file's at a port, by name", func(t *testing.T) {
		x := require.New(t)
		apply(on)

		ref := app.TenantRef_builder{Alias: z.Ptr("acme")}.Build()
		admin, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Tenant: ref, Alias: z.Ptr("admin")}.Build()}.Build(),
		}.Build())
		x.NoError(err)
		as := bearing(ctx, mintFor(t, ctx, b, mustId(t, admin.GetId()), "theirs", []string{"/roster.*/*"}, time.Time{}))

		_, err = app.NewTenantServiceClient(b.Conn).Update(as, app.TenantUpdateRequest_builder{
			Ref: ref, DateUpdated: enrolRead(t, b, "acme").GetDateUpdated(),
			Config: app.TenantConfig_builder{SecondFactor: false}.Build(),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "config.second_factor: ")
		x.True(enrolRead(t, b, "acme").GetConfig().GetSecondFactor())
	})
}
