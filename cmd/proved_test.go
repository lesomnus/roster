package cmd_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/me"
	"github.com/lesomnus/roster/server/vouch"
)

// TestAnAnswerThatIsOkSaysWhatWasSatisfied: a sign-in that is over says what
// it proved, in the order it proved it, which a front door reports onward (the
// Login App to the issuer, as `amr`, #757). It said who and nothing else, so
// nothing past roster could tell a password from a password and a code.
// `available` stays beside a continuation: at `ok` there is nothing left.
func TestAnAnswerThatIsOkSaysWhatWasSatisfied(t *testing.T) {
	t.Run("after one step", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, delegate)
		ctx := t.Context()

		_, err := b.Ungated.Credential().Set(ctx, app.CredentialSetRequest_builder{
			Holder: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
			Secret: []byte("correct horse battery staple"),
		}.Build())
		x.NoError(err)

		res, err := app.NewVouchServiceClient(b.Conn).Delegate(bearing(ctx, b.Token), app.VouchDelegateRequest_builder{
			Who:     app.VouchWho_builder{Id: b.Who.Bytes()}.Build(),
			Secret:  []byte("correct horse battery staple"),
			Methods: []string{delegate},
		}.Build())
		x.NoError(err)

		x.True(res.GetVerified().GetOk())
		x.Equal([]string{vouch.KindPassword}, res.GetVerified().GetSatisfied())
		x.Empty(res.GetVerified().GetAvailable())
	})

	t.Run("after two", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, delegate)
		ctx := t.Context()
		seed := enrolled(t, ctx, b.Ungated.Credential(), b.keyed(t), b.Who)

		c := app.NewVouchServiceClient(b.Conn)
		as := bearing(ctx, b.Token)
		first, err := c.Delegate(as, app.VouchDelegateRequest_builder{
			Who:     app.VouchWho_builder{Id: b.Who.Bytes()}.Build(),
			Secret:  []byte("correct horse battery staple"),
			Methods: []string{delegate},
		}.Build())
		x.NoError(err)
		x.NotEmpty(first.GetVerified().GetContinuation())

		done, err := c.Delegate(as, app.VouchDelegateRequest_builder{
			Continuation: first.GetVerified().GetContinuation(),
			Kind:         vouch.KindTotp,
			Secret:       []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
			Methods:      []string{delegate},
		}.Build())
		x.NoError(err)

		x.True(done.GetVerified().GetOk())
		x.Equal([]string{vouch.KindPassword, vouch.KindTotp}, done.GetVerified().GetSatisfied())
		x.Empty(done.GetVerified().GetAvailable())
	})
}

// TestMeAndSignsInSayAnUnconfirmedCodeIsOne: a code no step was ever verified
// against is a second factor nobody is asked for, and `Me.Get` and
// `HolderService.SignsIn` say so of the row (`unconfirmed`), by the rule a
// sign-in asks by (`vouch.Unconfirmed`); once a code is verified against it,
// it is not one. A password never is.
func TestMeAndSignsInSayAnUnconfirmedCodeIsOne(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	b.sets(t, ctx, b.ContosoUser, "correct horse battery staple")

	res, err := b.Ungated.Credential().Enrol(ctx, app.CredentialEnrolRequest_builder{
		Holder: app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build(),
		Kind:   vouch.KindTotp,
	}.Build())
	x.NoError(err)
	seed := seedOf(t, res.GetSeed())

	// Each kind's `unconfirmed`, as `Me.Get` and as `SignsIn` say it.
	said := func(t *testing.T) (map[string]bool, map[string]bool) {
		t.Helper()
		x := require.New(t)

		mine, err := me.New(b.Ent, cmd.Everything(b.Ent)).Get(
			b.as(ctx, b.ContosoUser, b.Contoso), app.MeGetRequest_builder{}.Build())
		x.NoError(err)
		ways, err := b.Ungated.Holder().SignsIn(ctx, app.HolderSignsInRequest_builder{
			Ref: app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build(),
		}.Build())
		x.NoError(err)

		of := func(cs []*app.SignInCredential) map[string]bool {
			out := map[string]bool{}
			for _, c := range cs {
				out[c.GetKind()] = c.GetUnconfirmed()
			}

			return out
		}

		return of(mine.GetCredentials()), of(ways.GetCredentials())
	}

	t.Run("a code nobody verified is one", func(t *testing.T) {
		x := require.New(t)
		mine, ways := said(t)
		want := map[string]bool{vouch.KindPassword: false, vouch.KindTotp: true}
		x.Equal(want, mine, "Me.Get")
		x.Equal(want, ways, "SignsIn")
	})

	t.Run("and once a code is verified it is not", func(t *testing.T) {
		x := require.New(t)
		got, err := b.keyed2fa(t).Verify(ctx, app.VouchVerifyRequest_builder{
			Who:    app.VouchWho_builder{Id: b.ContosoUser.Bytes()}.Build(),
			Kind:   vouch.KindTotp,
			Secret: []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
		}.Build())
		x.NoError(err)
		x.Equal([]string{vouch.KindTotp}, got.GetSatisfied())

		mine, ways := said(t)
		want := map[string]bool{vouch.KindPassword: false, vouch.KindTotp: false}
		x.Equal(want, mine, "Me.Get")
		x.Equal(want, ways, "SignsIn")
	})
}
