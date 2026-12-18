package cmd_test

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	entcredential "github.com/lesomnus/roster/internal/ent/credential"
	entholder "github.com/lesomnus/roster/internal/ent/holder"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/server/vouch/vouchtest"
)

// Recovery codes a tenant turns on (`config.recovery_codes`, #760): a set of
// ten a person keeps, each good once where a second factor is asked.
// `server/vouch/recovery.go` is what a code is and how it is kept.

const (
	credEnrol = "/roster.CredentialService/Enrol"
	credErase = "/roster.CredentialService/Erase"
)

// recoveryBed is contoso saying `recovery_codes`, a deployment key that
// signs people in as a front door does, and `b.Who` with a password and an
// authenticator app somebody confirmed.
type recoveryBed struct {
	*keyedBuilt
	ctx context.Context
	as  context.Context

	seed    []byte
	vouches app.VouchServiceClient
}

func newRecoveryBed(t *testing.T, cfg *app.TenantConfig) *recoveryBed {
	t.Helper()
	x := require.New(t)

	b := keyFor(t, delegate, verify, continueAttempt, enrolAttempt, getMe, credEnrol, credErase)
	ctx := t.Context()

	seed := enrolled(t, ctx, b.Ungated.Credential(), b.keyed(t), b.Who)
	x.NoError(decides(t, b.Server, b.Contoso, cfg))

	return &recoveryBed{keyedBuilt: b, ctx: ctx, as: bearing(ctx, b.Token), seed: seed, vouches: app.NewVouchServiceClient(b.Conn)}
}

// keeping is a tenant that lets its people keep recovery codes.
func keeping() *app.TenantConfig { return app.TenantConfig_builder{RecoveryCodes: true}.Build() }

// codesFor makes `who` a set as the deployment does, with no frame.
func (b *recoveryBed) codesFor(t *testing.T, who pdid.Id) []string {
	t.Helper()

	res, err := b.Ungated.Credential().Enrol(b.ctx, app.CredentialEnrolRequest_builder{
		Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(),
		Kind:   vouch.KindRecovery,
	}.Build())
	require.NoError(t, err)
	require.Len(t, res.GetCodes(), vouch.RecoveryCodes)

	return res.GetCodes()
}

// password is the first form, `b.Who`'s right password at `Verify`, and the
// attempt it answered.
func (b *recoveryBed) password(t *testing.T) *app.VouchVerifyResponse {
	t.Helper()

	v, err := b.vouches.Verify(b.as, app.VouchVerifyRequest_builder{
		Who:    app.VouchWho_builder{Id: b.Who.Bytes()}.Build(),
		Secret: []byte(heldPassword),
	}.Build())
	require.NoError(t, err)

	return v
}

// code is `Continue` with a recovery code at the attempt `handle` names.
func (b *recoveryBed) code(t *testing.T, handle, code string) *app.VouchVerifyResponse {
	t.Helper()

	v, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
		Continuation: handle, Kind: vouch.KindRecovery, Secret: []byte(code),
	}.Build())
	require.NoError(t, err)

	return v.GetVerified()
}

// left is how many codes `who`'s row holds, and -1 where they have none.
func (b *recoveryBed) left(t *testing.T, who pdid.Id) int {
	t.Helper()

	return codesLeft(t, b.ctx, b.keyedBuilt, who)
}

// codesLeft is how many codes `who`'s row holds, and -1 where they have none;
// more than one row is a failure.
func codesLeft(t *testing.T, ctx context.Context, b *keyedBuilt, who pdid.Id) int {
	t.Helper()

	vs, err := b.Ent.Credential.Query().Where(
		entcredential.Kind(vouch.KindRecovery),
		entcredential.DateErasedIsNil(),
		entcredential.HasHolderWith(entholder.Id(who.Uuid())),
	).All(ctx)
	require.NoError(t, err)
	require.LessOrEqual(t, len(vs), 1, "more than one set for one person")
	if len(vs) == 0 {
		return -1
	}

	sums, err := b.Keyring.Unwrap(vs[0].Secret)
	require.NoError(t, err)

	return len(sums) / sha256.Size
}

// TestAPersonMakesRecoveryCodesFromAFreshSignIn: a person with a confirmed
// authenticator app, in a tenant that says `recovery_codes`, makes a set from
// a sign-in a few minutes old: ten codes, and `MeService.Get` lists the row.
func TestAPersonMakesRecoveryCodesFromAFreshSignIn(t *testing.T) {
	x := require.New(t)
	b := newRecoveryBed(t, keeping())
	permits(t, b.ctx, b.keyedBuilt, b.Contoso, b.Who, "self", credEnrol, getMe)

	fresh := acting(b.ctx, b.Token, signedInAt(t, b.ctx, b.keyedBuilt, b.Who, []string{credEnrol, getMe}, time.Now()))
	res, err := app.NewCredentialServiceClient(b.Conn).Enrol(fresh, app.CredentialEnrolRequest_builder{
		Holder: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
		Kind:   vouch.KindRecovery,
	}.Build())
	x.NoError(err)
	x.Len(res.GetCodes(), 10)
	x.Empty(res.GetSeed())
	x.Empty(res.GetUri())
	x.Equal(10, b.left(t, b.Who))

	me, err := app.NewMeServiceClient(b.Conn).Get(fresh, app.MeGetRequest_builder{}.Build())
	x.NoError(err)
	x.Contains(kindsOfCredentials(me.GetCredentials()), vouch.KindRecovery)
	for _, c := range me.GetCredentials() {
		if c.GetKind() == vouch.KindRecovery {
			x.False(c.GetUnconfirmed())
			x.Empty(c.GetName())
		}
	}
}

func kindsOfCredentials(vs []*app.SignInCredential) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.GetKind()
	}

	return out
}

// TestMakingRecoveryCodesIsRefusedWhereItCouldNotStandForAnything: a tenant
// that does not say it, and somebody with no second factor of their own --
// none, or an app nobody confirmed -- are `FailedPrecondition`; somebody else,
// by an administrator who may reach them, is `PermissionDenied`; and one's
// own, from a key or a sign-in that is not fresh, is `FailedPrecondition`.
// Nothing is written by any of them.
func TestMakingRecoveryCodesIsRefusedWhereItCouldNotStandForAnything(t *testing.T) {
	enrol := func(as context.Context, b *recoveryBed, who pdid.Id) error {
		_, err := app.NewCredentialServiceClient(b.Conn).Enrol(as, app.CredentialEnrolRequest_builder{
			Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(),
			Kind:   vouch.KindRecovery,
		}.Build())

		return err
	}
	fresh := func(t *testing.T, b *recoveryBed) context.Context {
		permits(t, b.ctx, b.keyedBuilt, b.Contoso, b.Who, "self", credEnrol)

		return acting(b.ctx, b.Token, signedInAt(t, b.ctx, b.keyedBuilt, b.Who, []string{credEnrol}, time.Now()))
	}

	t.Run("a tenant that does not say it", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, app.TenantConfig_builder{}.Build())

		err := enrol(fresh(t, b), b, b.Who)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "config.recovery_codes")
		x.Equal(-1, b.left(t, b.Who))
	})

	t.Run("somebody with no second factor of their own", func(t *testing.T) {
		b := newRecoveryBed(t, keeping())

		for name, with := range map[string]func(who pdid.Id){
			"none": func(pdid.Id) {},
			"an app nobody confirmed": func(who pdid.Id) {
				_, err := b.Ungated.Credential().Enrol(b.ctx, app.CredentialEnrolRequest_builder{
					Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(), Kind: vouch.KindTotp,
				}.Build())
				require.NoError(t, err)
			},
		} {
			t.Run(name, func(t *testing.T) {
				x := require.New(t)

				// Made with no frame, as the deployment would, so that the
				// refusal is the factor's and not the caller's.
				who := addHolder(t, b.ctx, b.Server, b.Contoso, map[string]string{"none": "has-none", "an app nobody confirmed": "has-one-unconfirmed"}[name])
				with(who)
				_, err := b.Ungated.Credential().Enrol(b.ctx, app.CredentialEnrolRequest_builder{
					Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(), Kind: vouch.KindRecovery,
				}.Build())
				x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
				x.Equal(-1, b.left(t, who))
			})
		}
	})

	t.Run("for somebody else, by an administrator who may reach them", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, keeping())
		as := fresh(t, b)

		// Somebody who holds no more than she does, with an app of their own.
		other := addHolder(t, b.ctx, b.Server, b.Contoso, "somebody-else")
		enrolled(t, b.ctx, b.Ungated.Credential(), b.keyed(t), other)

		err := enrol(as, b, other)
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		x.Equal(-1, b.left(t, other), "somebody else's codes were made, and handed to whoever asked")
	})

	t.Run("one's own, from a key or a sign-in that is not fresh", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, keeping())
		permits(t, b.ctx, b.keyedBuilt, b.Contoso, b.Who, "self", credEnrol)
		methods := []string{credEnrol}

		key := bearing(b.ctx, mintFor(t, b.ctx, b.keyedBuilt, b.Who, "laptop", methods, time.Time{}))
		stale := acting(b.ctx, b.Token, signedInAt(t, b.ctx, b.keyedBuilt, b.Who, methods, time.Now().Add(-2*core.FirstPasswordWithin)))
		for name, as := range map[string]context.Context{"a key": key, "a stale sign-in": stale} {
			err := enrol(as, b, b.Who)
			x.Equal(codes.FailedPrecondition, status.Code(err), "%s: %v", name, err)
		}
		x.Contains(status.Convert(enrol(stale, b, b.Who)).Message(), "sign in again")
		x.Equal(-1, b.left(t, b.Who), "a set was made by a credential that proved nothing just now")
	})
}

// TestANewSetOfRecoveryCodesEndsTheOld: a second set replaces the first on
// the one row: a code of the old set is `no`, one of the new set signs in.
func TestANewSetOfRecoveryCodesEndsTheOld(t *testing.T) {
	x := require.New(t)
	b := newRecoveryBed(t, keeping())

	old := b.codesFor(t, b.Who)
	next := b.codesFor(t, b.Who)
	x.NotEqual(old, next)
	x.Equal(10, b.left(t, b.Who), "a new set is a second row")

	no := b.code(t, b.password(t).GetContinuation(), old[0])
	x.False(no.GetOk(), "a code of the set a new one replaced was taken")

	yes := b.code(t, b.password(t).GetContinuation(), next[0])
	x.True(yes.GetOk())
	x.Equal(9, b.left(t, b.Who))
}

// TestARecoveryCodeStandsWhereTheAppWouldAndIsGoodOnce: a password and then a
// code in place of the app's is `ok`, `satisfied` `["password","recovery"]`,
// and the code struck; the same code again is `no`; the other nine each work
// once; and the tenth erases the row, so the attempt after it is offered the
// app alone.
func TestARecoveryCodeStandsWhereTheAppWouldAndIsGoodOnce(t *testing.T) {
	x := require.New(t)
	b := newRecoveryBed(t, keeping())
	set := b.codesFor(t, b.Who)

	first := b.password(t)
	x.Equal([]string{vouch.KindTotp, vouch.KindRecovery}, kindsOf(first.GetAvailable()))

	in := b.code(t, first.GetContinuation(), set[0])
	x.True(in.GetOk(), "a password and a code did not sign in")
	x.Equal([]string{vouch.KindPassword, vouch.KindRecovery}, in.GetSatisfied())
	x.Equal(9, b.left(t, b.Who), "the code was not struck")

	again := b.code(t, b.password(t).GetContinuation(), set[0])
	x.False(again.GetOk(), "a code was good twice")
	x.Equal(9, b.left(t, b.Who))

	for i, c := range set[1:] {
		v := b.code(t, b.password(t).GetContinuation(), c)
		x.True(v.GetOk(), "code %d of the nine left was not taken", i+1)
	}
	x.Equal(-1, b.left(t, b.Who), "the last code struck left a row")

	after := b.password(t)
	x.Equal([]string{vouch.KindTotp}, kindsOf(after.GetAvailable()), "codes were offered where none is left")
}

// TestTwoAttemptsSpendingRecoveryCodesAtOnce: one code on many attempts at
// once finishes one of them; two different codes on two attempts at once
// finish both, and both are struck.
//
// Run it against Postgres to mean anything, as `TestOneCodeFinishesOneSignIn`
// says of itself.
func TestTwoAttemptsSpendingRecoveryCodesAtOnce(t *testing.T) {
	attempts := func(t *testing.T, v *vouch.Server, as context.Context, who pdid.Id, n int) []string {
		t.Helper()

		out := make([]string, n)
		for i := range out {
			first, err := v.Verify(as, app.VouchVerifyRequest_builder{
				Who:    app.VouchWho_builder{Id: who.Bytes()}.Build(),
				Secret: []byte(heldPassword),
			}.Build())
			require.NoError(t, err)
			require.NotEmpty(t, first.GetContinuation())
			out[i] = first.GetContinuation()
		}

		return out
	}
	race := func(v *vouch.Server, as context.Context, handles, codes []string) int {
		var (
			wg    sync.WaitGroup
			start = make(chan struct{})
			mu    sync.Mutex
			won   int
		)
		for i, h := range handles {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start

				res, err := v.Continue(as, app.VouchContinueRequest_builder{
					Continuation: h, Kind: vouch.KindRecovery, Secret: []byte(codes[i]),
				}.Build())
				if err != nil || !res.GetVerified().GetOk() {
					return
				}

				mu.Lock()
				won++
				mu.Unlock()
			}()
		}
		close(start)
		wg.Wait()

		return won
	}

	t.Run("one code", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, keeping())
		set := b.codesFor(t, b.Who)

		// Called directly rather than over the connection, for the reason
		// `TestOneContinuationMintsOneCredential` gives.
		v := b.keyed(t)
		as := frame.Into(b.ctx, frame.New(b.Who, b.Contoso, frame.Whole()).WithScope(frame.Only(b.Contoso)))

		const racers = 16
		same := make([]string, racers)
		for i := range same {
			same[i] = set[0]
		}

		won := race(v, as, attempts(t, v, as, b.Who, racers), same)
		x.Equal(1, won, "one recovery code finished %d sign-ins", won)
		x.Equal(9, b.left(t, b.Who))
	})

	t.Run("two codes", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, keeping())
		set := b.codesFor(t, b.Who)

		v := b.keyed(t)
		as := frame.Into(b.ctx, frame.New(b.Who, b.Contoso, frame.Whole()).WithScope(frame.Only(b.Contoso)))

		won := race(v, as, attempts(t, v, as, b.Who, 2), set[:2])
		x.Equal(2, won, "two codes at once did not finish two sign-ins")
		x.Equal(8, b.left(t, b.Who), "a code spent at once with another was not struck")

		for _, c := range set[:2] {
			x.False(b.code(t, b.password(t).GetContinuation(), c).GetOk(), "a code spent at once with another was good again")
		}
	})
}

// TestAWrongRecoveryCodeSpendsTheAttemptAndIsCounted: a wrong code is the
// `no` a wrong code is, spends the attempt, and is counted on the password,
// where a wrong code at a second form is counted.
func TestAWrongRecoveryCodeSpendsTheAttemptAndIsCounted(t *testing.T) {
	x := require.New(t)
	b := newRecoveryBed(t, keeping())
	set := b.codesFor(t, b.Who)

	handle := b.password(t).GetContinuation()
	wrong := b.code(t, handle, "aaaaa-aaaaa")
	x.False(wrong.GetOk())
	x.Empty(wrong.GetContinuation())

	failures, err := b.Ent.Credential.Query().Where(
		entcredential.Kind(vouch.KindPassword),
		entcredential.DateErasedIsNil(),
		entcredential.HasHolderWith(entholder.Id(b.Who.Uuid())),
	).Only(b.ctx)
	x.NoError(err)
	x.EqualValues(1, failures.Failures, "a wrong recovery code was not counted where a wrong code is")

	x.False(b.code(t, handle, set[0]).GetOk(), "an attempt a wrong code spent was finished")
	x.Equal(10, b.left(t, b.Who))
}

// TestARecoveryCodePresentedFirstIsRefusedBeforeAnybodyIsLookedFor: `Verify`
// and `Delegate` with no continuation refuse kind `recovery` --
// `FailedPrecondition`, the same for somebody and for nobody -- and strike
// nothing.
func TestARecoveryCodePresentedFirstIsRefusedBeforeAnybodyIsLookedFor(t *testing.T) {
	x := require.New(t)
	b := newRecoveryBed(t, keeping())
	set := b.codesFor(t, b.Who)

	for name, who := range map[string]*app.VouchWho{
		"somebody": app.VouchWho_builder{Id: b.Who.Bytes()}.Build(),
		"nobody": app.VouchWho_builder{
			Tenant: app.VouchTenant_builder{Id: b.Contoso.Bytes()}.Build(), Alias: "nobody-at-all",
		}.Build(),
	} {
		_, err := b.vouches.Verify(b.as, app.VouchVerifyRequest_builder{
			Who: who, Kind: vouch.KindRecovery, Secret: []byte(set[0]),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "Verify, %s: %v", name, err)
		x.ErrorContains(err, "prove what begins a sign-in first")

		_, err = b.vouches.Delegate(b.as, app.VouchDelegateRequest_builder{
			Who: who, Kind: vouch.KindRecovery, Secret: []byte(set[0]), Methods: []string{getMe},
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "Delegate, %s: %v", name, err)
	}
	x.Equal(10, b.left(t, b.Who), "a code presented first was struck")
	x.True(b.code(t, b.password(t).GetContinuation(), set[0]).GetOk())
}

// TestRecoveryCodesAreOfferedLastAndOnlyBesideAFactorOfTheirOwn: `factors`
// lists codes last, only beside a second factor of their own still to prove,
// and not in a tenant that does not say it. Somebody with an app, a key and
// codes is offered all three after the password, the codes last; after the
// app, the key and the codes; and a code then is `ok`.
func TestRecoveryCodesAreOfferedLastAndOnlyBesideAFactorOfTheirOwn(t *testing.T) {
	t.Run("not in a tenant that does not say it", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, keeping())
		b.codesFor(t, b.Who)
		x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{}.Build()))

		x.Equal([]string{vouch.KindTotp}, kindsOf(b.password(t).GetAvailable()))
	})

	t.Run("an app, a key and codes", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, keeping())
		b.codesFor(t, b.Who)

		key := vouchtest.New(t)
		_, err := b.Ungated.Credential().Enrol(b.ctx, app.CredentialEnrolRequest_builder{
			Holder:      app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
			Kind:        vouch.KindWebAuthn,
			Name:        "the yubikey",
			Attestation: key.Register(t, vouchtest.Challenge(t)),
		}.Build())
		x.NoError(err)

		first := b.password(t)
		x.Equal([]string{vouch.KindTotp, vouch.KindWebAuthn, vouch.KindRecovery}, kindsOf(first.GetAvailable()))

		app_, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
			Continuation: first.GetContinuation(), Kind: vouch.KindTotp,
			Secret: []byte(vouch.CodeAt(b.seed, time.Now().Unix()/30)),
		}.Build())
		x.NoError(err)
		x.False(app_.GetVerified().GetOk())
		x.Equal([]string{vouch.KindWebAuthn, vouch.KindRecovery}, kindsOf(app_.GetVerified().GetAvailable()),
			"with the app proved and the key lost, the key and the codes are not what is left")
	})

	t.Run("and a code finishes it", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, keeping())
		set := b.codesFor(t, b.Who)

		key := vouchtest.New(t)
		_, err := b.Ungated.Credential().Enrol(b.ctx, app.CredentialEnrolRequest_builder{
			Holder:      app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
			Kind:        vouch.KindWebAuthn,
			Name:        "the yubikey",
			Attestation: key.Register(t, vouchtest.Challenge(t)),
		}.Build())
		x.NoError(err)

		first := b.password(t)
		mid, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
			Continuation: first.GetContinuation(), Kind: vouch.KindTotp,
			Secret: []byte(vouch.CodeAt(b.seed, time.Now().Unix()/30)),
		}.Build())
		x.NoError(err)

		in := b.code(t, mid.GetVerified().GetContinuation(), set[0])
		x.True(in.GetOk(), "the key lost, a code did not stand for it")
		x.Equal([]string{vouch.KindPassword, vouch.KindTotp, vouch.KindRecovery}, in.GetSatisfied())
	})
}

// TestTheUserConsolesSignInTakesARecoveryCode: `AuthService/SignIn` lists the
// codes in `available`, takes one with the continuation and kind `recovery`,
// and sets the cookie.
func TestTheUserConsolesSignInTakesARecoveryCode(t *testing.T) {
	x := require.New(t)
	b := newConsoleBed(t, nil)
	enrolled(t, b.ctx, b.Ungated.Credential(), b.keyed(t), b.Who)
	x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build()))

	res, err := b.Ungated.Credential().Enrol(b.ctx, app.CredentialEnrolRequest_builder{
		Holder: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(), Kind: vouch.KindRecovery,
	}.Build())
	x.NoError(err)

	first := b.password(t)
	x.Equal([]string{vouch.KindTotp, vouch.KindRecovery}, kindsOf(first.GetAvailable()))

	_, cookie, err := b.signIn(b.at, app.AuthSignInRequest_builder{
		Continuation: first.GetContinuation(), Kind: vouch.KindRecovery, Secret: []byte(res.GetCodes()[0]),
	}.Build())
	x.NoError(err)
	x.NotEmpty(cookie, "a recovery code did not sign somebody in at the user console")
}

// TestAFinishedDelegateOnTheLastRecoveryCodeMints: the last code at
// `Delegate` with a continuation mints, though the row it was struck from is
// gone with it.
func TestAFinishedDelegateOnTheLastRecoveryCodeMints(t *testing.T) {
	x := require.New(t)
	b := newRecoveryBed(t, keeping())
	set := b.codesFor(t, b.Who)

	for _, c := range set[:len(set)-1] {
		x.True(b.code(t, b.password(t).GetContinuation(), c).GetOk())
	}
	x.Equal(1, b.left(t, b.Who))

	res, err := b.vouches.Delegate(b.as, app.VouchDelegateRequest_builder{
		Continuation: b.password(t).GetContinuation(),
		Kind:         vouch.KindRecovery,
		Secret:       []byte(set[len(set)-1]),
		Methods:      []string{getMe},
	}.Build())
	x.NoError(err)
	x.True(res.GetVerified().GetOk())
	x.NotEmpty(res.GetToken(), "the last code minted nothing")
	x.Equal(-1, b.left(t, b.Who), "the last code struck left a row")

	me, err := app.NewMeServiceClient(b.Conn).Get(acting(b.ctx, b.Token, res.GetToken()), app.MeGetRequest_builder{}.Build())
	x.NoError(err)
	x.Equal(b.Who.Bytes(), me.GetId())
}

// TestARecoveryCodeIsNotTakenWhereItIsNotOffered: a code is `no`, and struck
// from nothing, where the tenant stopped saying `recovery_codes`, and for
// somebody whose app is gone -- answered `enrol` under `second_factor`, and
// `Continue` with a code is `no`.
func TestARecoveryCodeIsNotTakenWhereItIsNotOffered(t *testing.T) {
	t.Run("the tenant stopped saying it", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, keeping())
		set := b.codesFor(t, b.Who)
		x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{}.Build()))

		x.False(b.code(t, b.password(t).GetContinuation(), set[0]).GetOk(), "a code was taken where the tenant does not say it")
		x.Equal(10, b.left(t, b.Who), "turning it off ended what was stored, or a code was struck")
	})

	t.Run("their app is gone", func(t *testing.T) {
		x := require.New(t)
		b := newRecoveryBed(t, app.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build())
		set := b.codesFor(t, b.Who)

		_, err := b.Ungated.Credential().Erase(b.ctx, app.CredentialRef_builder{
			Kind: app.CredentialRefByKind_builder{
				Holder: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(), Kind: z.Ptr(vouch.KindTotp), Name: z.Ptr(""),
			}.Build(),
		}.Build())
		x.NoError(err)

		first := b.password(t)
		asksForAnApp(t, first, vouch.KindPassword)

		x.False(b.code(t, first.GetContinuation(), set[0]).GetOk(), "a code stood for an app that is gone")
		x.Equal(10, b.left(t, b.Who), "their codes were taken with their app")
	})
}

// TestAPasswordAndARecoveryCodeMeetTheSecondFactor: where the tenant says a
// password is no way in on its own, a password and a code are a finished
// sign-in, and `Delegate` mints.
func TestAPasswordAndARecoveryCodeMeetTheSecondFactor(t *testing.T) {
	x := require.New(t)
	b := newRecoveryBed(t, app.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build())
	set := b.codesFor(t, b.Who)

	first := b.password(t)
	x.Empty(first.GetEnrol())

	res, err := b.vouches.Delegate(b.as, app.VouchDelegateRequest_builder{
		Continuation: first.GetContinuation(),
		Kind:         vouch.KindRecovery,
		Secret:       []byte(set[0]),
		Methods:      []string{getMe},
	}.Build())
	x.NoError(err)
	x.True(res.GetVerified().GetOk())
	x.NotEmpty(res.GetToken())
}

// TestTurningRecoveryCodesOnNeedsAKey: with no `vouch.keys`, every write that
// can set `recovery_codes` -- `Add`, `Update`, `Patch`, `Provision` and a
// resources file -- refuses it, naming both; with a key it is taken; and
// turning it off, or writing it false, is never refused.
func TestTurningRecoveryCodesOnNeedsAKey(t *testing.T) {
	on := keeping()
	names := func(t *testing.T, err error) {
		t.Helper()
		x := require.New(t)

		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "config.recovery_codes")
		x.ErrorContains(err, "vouch.keys")
	}
	keepingTemplate := func() cmd.TenantTemplate {
		tm := loftTemplate()
		tm.Config.RecoveryCodes = z.Ptr(true)

		return tm
	}

	t.Run("refused with no key", func(t *testing.T) {
		x := require.New(t)
		b := keyedFor(t, func(c *cmd.Config) {
			c.Vouch.Keys = nil
			c.Tenant.Templates = map[string]cmd.TenantTemplate{"loft": keepingTemplate()}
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
			"resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      recovery_codes: true\n", false)
		x.ErrorContains(err, "config.recovery_codes")
		x.ErrorContains(err, "vouch.keys")

		x.False(enrolRead(t, b, "contoso").GetConfig().GetRecoveryCodes())
	})

	t.Run("off is never refused", func(t *testing.T) {
		x := require.New(t)
		b := keyedFor(t, func(c *cmd.Config) { c.Vouch.Keys = nil })

		x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{RecoveryCodes: false}.Build()))
		_, err := enrolApply(t, b, filepath.Join(t.TempDir(), "resources.yaml"),
			"resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      recovery_codes: false\n", false)
		x.NoError(err)
	})

	t.Run("taken with a key", func(t *testing.T) {
		x := require.New(t)
		b := keyedFor(t, func(c *cmd.Config) {
			c.Tenant.Templates = map[string]cmd.TenantTemplate{"loft": keepingTemplate()}
		}, app.TenantService_Provision_FullMethodName)

		x.NoError(decides(t, b.Server, b.Contoso, on))
		x.True(enrolRead(t, b, "contoso").GetConfig().GetRecoveryCodes())

		_, err := provision(b, "newco", nil, "")
		x.NoError(err)
		x.True(enrolRead(t, b, "newco").GetConfig().GetRecoveryCodes(), "a template's word was not carried")
	})
}

// TestAFileSaysWhetherATenantsPeopleKeepRecoveryCodes: `config.recovery_codes`
// is a key of a file like the others -- said, changed, left as it is by a
// file that does not mention it, and the file's at a port once the file says
// it.
func TestAFileSaysWhetherATenantsPeopleKeepRecoveryCodes(t *testing.T) {
	b := keyFor(t, verify)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "resources.yaml")
	apply := func(body string) {
		t.Helper()
		_, err := enrolApply(t, b, path, body, false)
		require.NoError(t, err)
	}
	const on = "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      recovery_codes: true\n"

	t.Run("said", func(t *testing.T) {
		x := require.New(t)
		apply(on)
		v := enrolRead(t, b, "acme")
		x.True(v.GetConfig().GetRecoveryCodes())
		x.Equal("recovery_codes", v.GetLabels()[app.LabelDeclaredConfig])
	})

	t.Run("changed, and the dry run says so first", func(t *testing.T) {
		x := require.New(t)
		const off = "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      recovery_codes: false\n"
		got, err := enrolApply(t, b, path, off, true)
		x.NoError(err)
		x.Len(got.Rows, 1)
		x.Equal([]string{"config.recovery_codes"}, got.Rows[0].Fields)
		x.True(enrolRead(t, b, "acme").GetConfig().GetRecoveryCodes(), "a dry run wrote")

		apply(off)
		x.False(enrolRead(t, b, "acme").GetConfig().GetRecoveryCodes())
		apply(on)
	})

	t.Run("left out, left as it is", func(t *testing.T) {
		x := require.New(t)
		apply("resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      leave: true\n")
		x.True(enrolRead(t, b, "acme").GetConfig().GetRecoveryCodes(), "taken away for not being mentioned")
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
			Config: app.TenantConfig_builder{RecoveryCodes: false}.Build(),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "config.recovery_codes: ")
		x.True(enrolRead(t, b, "acme").GetConfig().GetRecoveryCodes())
	})
}

// TestRecoveryCodesAreTakenAwayAsAnyCredentialIs: an administrator who may
// reach somebody takes their codes away and cannot make them; a person takes
// their own away only from a fresh sign-in.
func TestRecoveryCodesAreTakenAwayAsAnyCredentialIs(t *testing.T) {
	b := newRecoveryBed(t, keeping())
	permits(t, b.ctx, b.keyedBuilt, b.Contoso, b.Who, "self", credEnrol, credErase)
	cl := app.NewCredentialServiceClient(b.Conn)
	methods := []string{credEnrol, credErase}
	codesOf := func(who pdid.Id) *app.CredentialRef {
		return app.CredentialRef_builder{
			Kind: app.CredentialRefByKind_builder{
				Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(), Kind: z.Ptr(vouch.KindRecovery), Name: z.Ptr(""),
			}.Build(),
		}.Build()
	}

	t.Run("somebody else's, by whoever administers them", func(t *testing.T) {
		x := require.New(t)
		other := addHolder(t, b.ctx, b.Server, b.Contoso, "lost-their-phone")
		enrolled(t, b.ctx, b.Ungated.Credential(), b.keyed(t), other)
		b.codesFor(t, other)

		admin := bearing(b.ctx, mintFor(t, b.ctx, b.keyedBuilt, b.Who, "laptop", methods, time.Time{}))
		_, err := cl.Enrol(admin, app.CredentialEnrolRequest_builder{
			Holder: app.HolderRef_builder{Id: other.Bytes()}.Build(), Kind: vouch.KindRecovery,
		}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)

		v, err := cl.Erase(admin, codesOf(other))
		x.NoError(err, "whoever administers somebody could not take their codes away")
		x.True(v.GetErased())
		x.Equal(-1, b.left(t, other))
	})

	t.Run("one's own, from a fresh sign-in only", func(t *testing.T) {
		x := require.New(t)
		b.codesFor(t, b.Who)

		stale := acting(b.ctx, b.Token, signedInAt(t, b.ctx, b.keyedBuilt, b.Who, methods, time.Now().Add(-2*core.FirstPasswordWithin)))
		_, err := cl.Erase(stale, codesOf(b.Who))
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Equal(10, b.left(t, b.Who))

		fresh := acting(b.ctx, b.Token, signedInAt(t, b.ctx, b.keyedBuilt, b.Who, methods, time.Now()))
		v, err := cl.Erase(fresh, codesOf(b.Who))
		x.NoError(err)
		x.True(v.GetErased())
		x.Equal(-1, b.left(t, b.Who))
	})
}

// Recovery codes handed in the sign-in that sets an app up (#760, the third
// part's second half): where the tenant says `recovery_codes`,
// `VouchService/Enrol` makes a fresh set beside the app and answers it once.

// bothBed is an [askingBed] whose tenant also lets its people keep recovery
// codes: `b.Who` has a password and nothing else.
func bothBed(t *testing.T) *askingBed {
	t.Helper()

	b := newAskingBed(t)
	require.NoError(t, decides(t, b.Server, b.Contoso, app.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build()))

	return b
}

// continues is `Continue` with `kind` and `secret` at the attempt `handle`
// names.
func (b *askingBed) continues(t *testing.T, handle, kind, secret string) *app.VouchVerifyResponse {
	t.Helper()

	v, err := b.vouches.Continue(b.as, app.VouchContinueRequest_builder{
		Continuation: handle, Kind: kind, Secret: []byte(secret),
	}.Build())
	require.NoError(t, err)

	return v.GetVerified()
}

// TestASetUpHandsTenRecoveryCodesWhereTheTenantSaysBoth: in a tenant that
// says `second_factor` and `recovery_codes`, the set-up answers ten codes and
// writes one row of them; with the app's first code still to give, a code
// opens nothing -- not at the set-up's attempt, which it spends, and not at a
// password's, which asks for the app again; and with the first code given,
// the next sign-in offers the codes last, and one finishes it.
func TestASetUpHandsTenRecoveryCodesWhereTheTenantSaysBoth(t *testing.T) {
	x := require.New(t)
	b := bothBed(t)

	set, err := b.enrols(t, b.as, b.password(t).GetVerified().GetContinuation())
	x.NoError(err)
	x.Len(set.GetCodes(), vouch.RecoveryCodes)
	x.Equal(vouch.RecoveryCodes, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))
	x.Equal([]string{vouch.KindTotp}, kindsOf(set.GetVerified().GetAvailable()), "codes were offered beside an app nobody confirmed")

	t.Run("with the first code still to give, a code opens nothing", func(t *testing.T) {
		x := require.New(t)

		handle := set.GetVerified().GetContinuation()
		x.False(b.continues(t, handle, vouch.KindRecovery, set.GetCodes()[0]).GetOk(), "a code stood for an app nobody confirmed")
		x.False(b.continues(t, handle, vouch.KindTotp, vouch.CodeAt(seedOf(t, set.GetSeed()), time.Now().Unix()/30)).GetOk(),
			"the attempt a code was refused at was not spent")

		first := b.password(t).GetVerified()
		asksForAnApp(t, first, vouch.KindPassword)
		x.False(b.continues(t, first.GetContinuation(), vouch.KindRecovery, set.GetCodes()[0]).GetOk(), "a code stood for an app nobody confirmed")
		x.Equal(vouch.RecoveryCodes, codesLeft(t, b.ctx, b.keyedBuilt, b.Who), "a code was struck where it opened nothing")
	})

	t.Run("the first code given, a code finishes the next sign-in", func(t *testing.T) {
		x := require.New(t)

		again, err := b.enrols(t, b.as, b.password(t).GetVerified().GetContinuation())
		x.NoError(err)
		x.Len(again.GetCodes(), vouch.RecoveryCodes)
		done := b.continues(t, again.GetVerified().GetContinuation(), vouch.KindTotp, vouchtest.CodeBefore(seedOf(t, again.GetSeed())))
		x.True(done.GetOk(), "the first code did not finish the sign-in")

		next := b.password(t).GetVerified()
		x.Equal([]string{vouch.KindTotp, vouch.KindRecovery}, kindsOf(next.GetAvailable()))
		in := b.continues(t, next.GetContinuation(), vouch.KindRecovery, again.GetCodes()[0])
		x.True(in.GetOk(), "a code handed at the set-up did not finish a sign-in")
		x.Equal([]string{vouch.KindPassword, vouch.KindRecovery}, in.GetSatisfied())
		x.Equal(vouch.RecoveryCodes-1, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))
	})
}

// TestASetUpHandsNoRecoveryCodesWhereTheTenantSaysSecondFactorAlone: where the
// tenant says `second_factor` and not `recovery_codes`, the set-up answers no
// codes and writes no such row.
func TestASetUpHandsNoRecoveryCodesWhereTheTenantSaysSecondFactorAlone(t *testing.T) {
	x := require.New(t)
	b := newAskingBed(t)

	set, err := b.enrols(t, b.as, b.password(t).GetVerified().GetContinuation())
	x.NoError(err)
	x.NotEmpty(set.GetSeed())
	x.Empty(set.GetCodes(), "codes were handed where the tenant does not let its people keep them")
	x.Equal(-1, codesLeft(t, b.ctx, b.keyedBuilt, b.Who), "a set was written where the tenant does not let its people keep one")
}

// TestASetUpReplacesTheRecoveryCodesTheyHad: somebody with a password and a
// set and no factor -- their app taken off -- sets an app up in their
// sign-in: a code of the old set is `no`, one of the new set is good, and
// there is one row.
func TestASetUpReplacesTheRecoveryCodesTheyHad(t *testing.T) {
	x := require.New(t)
	b := bothBed(t)
	enrolled(t, b.ctx, b.Ungated.Credential(), b.keyed(t), b.Who)

	had, err := b.Ungated.Credential().Enrol(b.ctx, app.CredentialEnrolRequest_builder{
		Holder: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(), Kind: vouch.KindRecovery,
	}.Build())
	x.NoError(err)
	_, err = b.Ungated.Credential().Erase(b.ctx, app.CredentialRef_builder{
		Kind: app.CredentialRefByKind_builder{
			Holder: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(), Kind: z.Ptr(vouch.KindTotp), Name: z.Ptr(""),
		}.Build(),
	}.Build())
	x.NoError(err)

	first := b.password(t).GetVerified()
	asksForAnApp(t, first, vouch.KindPassword)
	set, err := b.enrols(t, b.as, first.GetContinuation())
	x.NoError(err)
	x.Len(set.GetCodes(), vouch.RecoveryCodes)
	x.NotEqual(had.GetCodes(), set.GetCodes())
	x.Equal(vouch.RecoveryCodes, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))
	x.True(b.continues(t, set.GetVerified().GetContinuation(), vouch.KindTotp, vouchtest.CodeBefore(seedOf(t, set.GetSeed()))).GetOk())

	x.False(b.continues(t, b.password(t).GetVerified().GetContinuation(), vouch.KindRecovery, had.GetCodes()[0]).GetOk(),
		"a code of the set the set-up replaced was taken")
	x.True(b.continues(t, b.password(t).GetVerified().GetContinuation(), vouch.KindRecovery, set.GetCodes()[0]).GetOk(),
		"a code of the set the set-up made was not taken")
	x.Equal(vouch.RecoveryCodes-1, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))
}

// TestAWrongFirstCodeLeavesASetThatOpensNothing: a wrong first code spends the
// attempt and leaves the set its set-up made; the next set-up answers
// another, and once its app is confirmed a code of the first set is `no`.
func TestAWrongFirstCodeLeavesASetThatOpensNothing(t *testing.T) {
	x := require.New(t)
	b := bothBed(t)

	lost, err := b.enrols(t, b.as, b.password(t).GetVerified().GetContinuation())
	x.NoError(err)
	x.False(b.continues(t, lost.GetVerified().GetContinuation(), vouch.KindTotp, wrongCode(seedOf(t, lost.GetSeed()))).GetOk())

	set, err := b.enrols(t, b.as, b.password(t).GetVerified().GetContinuation())
	x.NoError(err)
	x.Len(set.GetCodes(), vouch.RecoveryCodes)
	x.NotEqual(lost.GetCodes(), set.GetCodes())
	x.Equal(vouch.RecoveryCodes, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))
	x.True(b.continues(t, set.GetVerified().GetContinuation(), vouch.KindTotp, vouchtest.CodeBefore(seedOf(t, set.GetSeed()))).GetOk())

	x.False(b.continues(t, b.password(t).GetVerified().GetContinuation(), vouch.KindRecovery, lost.GetCodes()[0]).GetOk(),
		"a code of a set-up nobody finished was taken")
	x.Equal(vouch.RecoveryCodes, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))
}

// TestTheUserConsolesSetUpAnswersRecoveryCodes: where the tenant says both,
// `AuthService/Enrol` answers the ten codes beside the seed, and its sign-in
// with the app's first code sets the cookie as it did.
func TestTheUserConsolesSetUpAnswersRecoveryCodes(t *testing.T) {
	x := require.New(t)
	b := newConsoleBed(t, nil)
	x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build()))

	set, err := b.enrols(b.at, b.password(t).GetContinuation())
	x.NoError(err)
	x.NotEmpty(set.GetSeed())
	x.Len(set.GetCodes(), vouch.RecoveryCodes)

	done, cookie, err := b.signIn(b.at, app.AuthSignInRequest_builder{
		Continuation: set.GetContinuation(),
		Kind:         vouch.KindTotp,
		Secret:       []byte(vouchtest.CodeBefore(seedOf(t, set.GetSeed()))),
	}.Build())
	x.NoError(err)
	x.NotEmpty(cookie, "the first code did not finish the sign-in")
	x.Empty(done.GetContinuation())
}

// TestRecoveryCodesAreNotAskedForInASignInOnTheirOwn: `VouchService/Enrol`
// with kind `recovery` is `InvalidArgument`, as it was, and writes nothing:
// a set comes with the app.
func TestRecoveryCodesAreNotAskedForInASignInOnTheirOwn(t *testing.T) {
	x := require.New(t)
	b := bothBed(t)

	_, err := b.vouches.Enrol(b.as, app.VouchEnrolRequest_builder{
		Continuation: b.password(t).GetVerified().GetContinuation(), Kind: vouch.KindRecovery,
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	x.Equal(-1, codesLeft(t, b.ctx, b.keyedBuilt, b.Who))
	x.Zero(b.totps(t, b.Who))
}
