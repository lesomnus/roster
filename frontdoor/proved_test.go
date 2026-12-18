package frontdoor

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	rstr "github.com/lesomnus/roster/rstr"
)

// provedAs is [whole] saying what it proved, as roster's `ok` does.
func provedAs(kinds ...string) *rstr.VouchDelegateResponse {
	res := whole()
	res.GetVerified().SetSatisfied(kinds)

	return res
}

// TestASessionSaysWhatItsSignInProved is [SignIn.Proved]: a session minted on
// roster's `ok` keeps what that answer says was satisfied, and the app that
// made it reads it back -- the Login App tells the issuer, as `amr` (#757).
// One minted on a provider's word keeps none: roster verified nothing there,
// and the app that checked the provider says that itself.
func TestASessionSaysWhatItsSignInProved(t *testing.T) {
	form := `{"alias":"somebody","password":"correct horse battery staple"}`

	t.Run("a form's one step", func(t *testing.T) {
		x := require.New(t)
		d := doorFor(t, &vouch{delegate: func(*rstr.VouchDelegateRequest) (*rstr.VouchDelegateResponse, error) {
			return provedAs("password"), nil
		}}, nil)

		s, ok := signedIn(d, firstForm(t, d, http.StatusNoContent))
		x.True(ok)
		x.Equal([]string{"password"}, s.Proved)
	})

	t.Run("and its second, in the order roster said them", func(t *testing.T) {
		x := require.New(t)
		d := doorFor(t, &vouch{delegate: func(in *rstr.VouchDelegateRequest) (*rstr.VouchDelegateResponse, error) {
			if in.GetContinuation() == "" {
				return halfway(), nil
			}

			return provedAs("password", "totp"), nil
		}}, nil)

		w := post(d, "/session", form, nil)
		x.Equal(http.StatusOK, w.Code, w.Body.String())
		w = post(d, "/session/continue", `{"kind":"totp","secret":"123456"}`, w.Result().Cookies()[0])
		x.Equal(http.StatusNoContent, w.Code, w.Body.String())

		s, ok := signedIn(d, w.Result().Cookies()[0])
		x.True(ok)
		x.Equal([]string{"password", "totp"}, s.Proved)
	})

	t.Run("a link redeemed", func(t *testing.T) {
		x := require.New(t)
		d := doorFor(t, &vouch{redeem: func(*rstr.VouchRedeemRequest) (*rstr.VouchDelegateResponse, error) {
			return provedAs("link"), nil
		}}, nil)

		w := httptest.NewRecorder()
		x.NoError(d.Redeem(t.Context(), w, "rl_somebody"))

		s, ok := signedIn(d, w.Result().Cookies()[0])
		x.True(ok)
		x.Equal([]string{"link"}, s.Proved)
	})

	// Whatever roster's answer says: a provider's word is the app's to report.
	t.Run("and nothing on a provider's word", func(t *testing.T) {
		x := require.New(t)
		d := doorFor(t, &vouch{accept: func(*rstr.VouchAcceptRequest) (*rstr.VouchDelegateResponse, error) {
			return provedAs("password"), nil
		}}, nil)

		w := httptest.NewRecorder()
		x.NoError(d.Accept(t.Context(), w, Claim{Tenant: somehere.String(), Provider: "entra", Subject: "dana-at-entra"}))

		s, ok := signedIn(d, w.Result().Cookies()[0])
		x.True(ok)
		x.Empty(s.Proved)
	})

	// And an `ok` that says nothing proved keeps nothing.
	t.Run("nor where roster said none", func(t *testing.T) {
		x := require.New(t)
		d := doorFor(t, &vouch{delegate: func(*rstr.VouchDelegateRequest) (*rstr.VouchDelegateResponse, error) {
			return whole(), nil
		}}, nil)

		s, ok := signedIn(d, firstForm(t, d, http.StatusNoContent))
		x.True(ok)
		x.Empty(s.Proved)
	})
}
