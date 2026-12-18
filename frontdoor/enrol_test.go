package frontdoor

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	rstr "github.com/lesomnus/roster/rstr"
)

// An authenticator app set up as a step of a sign-in, where the tenant says a
// password is no way in on its own and the person has none (#760).

// asksForAnApp is what roster answers a right password in such a tenant: a
// continuation, nothing to offer, and what may be set up.
func asksForAnApp() *rstr.VouchDelegateResponse {
	return rstr.VouchDelegateResponse_builder{
		Verified: rstr.VouchVerifyResponse_builder{
			Holder:       someone.Bytes(),
			Tenant:       somehere.Bytes(),
			Satisfied:    []string{"password"},
			Continuation: "vc_enrol",
			Enrol:        []string{"totp"},
		}.Build(),
	}.Build()
}

// setUp is what roster answers `Enrol` with the attempt above.
func setUp() *rstr.VouchEnrolResponse {
	return rstr.VouchEnrolResponse_builder{
		Seed: "JBSWY3DPEHPK3PXP",
		Uri:  "otpauth://totp/Contoso:erin?secret=JBSWY3DPEHPK3PXP&issuer=Contoso",
		Verified: rstr.VouchVerifyResponse_builder{
			Holder:       someone.Bytes(),
			Tenant:       somehere.Bytes(),
			Satisfied:    []string{"password"},
			Available:    []*rstr.VouchFactor{rstr.VouchFactor_builder{Kind: "totp"}.Build()},
			Continuation: "vc_code",
		}.Build(),
	}.Build()
}

// TestAnAuthenticatorAppIsSetUpBetweenTheTwoForms: the first form answers
// `enrol` beside nothing available; `/session/enrol` asks roster with the
// continuation it holds and the issuer the app names, answers the seed, the
// URI and the factor, and keeps the new continuation in a half-session of
// its own; and the first code at `/session/continue` signs the browser in.
func TestAnAuthenticatorAppIsSetUpBetweenTheTwoForms(t *testing.T) {
	x := require.New(t)

	f := &vouch{
		delegate: func(in *rstr.VouchDelegateRequest) (*rstr.VouchDelegateResponse, error) {
			if in.GetContinuation() == "vc_code" {
				return whole(), nil
			}
			if in.GetContinuation() != "" {
				return rstr.VouchDelegateResponse_builder{Verified: rstr.VouchVerifyResponse_builder{}.Build()}.Build(), nil
			}

			return asksForAnApp(), nil
		},
		enrol: func(in *rstr.VouchEnrolRequest) (*rstr.VouchEnrolResponse, error) {
			if in.GetContinuation() != "vc_enrol" || in.GetKind() != "totp" || in.GetIssuer() != "Contoso" {
				return rstr.VouchEnrolResponse_builder{Verified: rstr.VouchVerifyResponse_builder{}.Build()}.Build(), nil
			}

			return setUp(), nil
		},
	}
	d := doorFor(t, f, func(c *Config) { c.Issuer = func(context.Context) string { return "Contoso" } })

	w := post(d, "/session", `{"alias":"somebody","password":"correct horse battery staple"}`, nil)
	x.Equal(http.StatusOK, w.Code, w.Body.String())
	var half struct {
		Satisfied []string `json:"satisfied"`
		Available []string `json:"available"`
		Factors   []factor `json:"factors"`
		Enrol     []string `json:"enrol"`
	}
	x.NoError(json.Unmarshal(w.Body.Bytes(), &half))
	x.Equal([]string{"password"}, half.Satisfied)
	x.Empty(half.Available)
	x.Empty(half.Factors)
	x.Equal([]string{"totp"}, half.Enrol)
	first := w.Result().Cookies()[0]

	w = post(d, "/session/enrol", `{"kind":"totp"}`, first)
	x.Equal(http.StatusOK, w.Code, w.Body.String())
	x.Equal("no-store", w.Header().Get("cache-control"))
	var set struct {
		Seed    string   `json:"seed"`
		Uri     string   `json:"uri"`
		Factors []factor `json:"factors"`
	}
	x.NoError(json.Unmarshal(w.Body.Bytes(), &set))
	x.Equal("JBSWY3DPEHPK3PXP", set.Seed)
	x.True(strings.HasPrefix(set.Uri, "otpauth://totp/"))
	x.Equal([]factor{{Kind: "totp"}}, set.Factors)
	cs := w.Result().Cookies()
	x.Len(cs, 1)
	second := cs[0]

	// The first half-session is not the attempt any more.
	w = post(d, "/session/continue", `{"kind":"totp","secret":"123456"}`, first)
	x.Equal(http.StatusUnauthorized, w.Code)

	w = post(d, "/session/continue", `{"kind":"totp","secret":"123456"}`, second)
	x.Equal(http.StatusNoContent, w.Code, w.Body.String())
}

// TestASetUpIsAskedOnlyHalfWay: `/session/enrol` with no session, and with a
// signed-in one, is `401` and asks roster nothing -- and the signed-in
// browser still is.
func TestASetUpIsAskedOnlyHalfWay(t *testing.T) {
	x := require.New(t)

	f := &vouch{delegate: func(*rstr.VouchDelegateRequest) (*rstr.VouchDelegateResponse, error) {
		return whole(), nil
	}}
	d := doorFor(t, f, nil)

	w := post(d, "/session/enrol", `{"kind":"totp"}`, nil)
	x.Equal(http.StatusUnauthorized, w.Code)

	in := firstForm(t, d, http.StatusNoContent)
	w = post(d, "/session/enrol", `{"kind":"totp"}`, in)
	x.Equal(http.StatusUnauthorized, w.Code)
	x.Zero(f.enrols, "roster was asked to set up an app for nobody half way")

	r := httptest.NewRequest(http.MethodGet, "http://contoso.example.com/me", nil)
	r.Header.Set("Cookie", in.Name+"="+in.Value)
	_, err := d.Acting(context.Background(), r)
	x.NoError(err, "a stray set-up ended a signed-in browser")
}

// TestASetUpRosterRefusesIsTheFirstFormAgain: roster's `no` is `401` and ends
// the half-session.
func TestASetUpRosterRefusesIsTheFirstFormAgain(t *testing.T) {
	x := require.New(t)

	f := &vouch{
		delegate: func(*rstr.VouchDelegateRequest) (*rstr.VouchDelegateResponse, error) { return asksForAnApp(), nil },
		enrol: func(*rstr.VouchEnrolRequest) (*rstr.VouchEnrolResponse, error) {
			return rstr.VouchEnrolResponse_builder{Verified: rstr.VouchVerifyResponse_builder{}.Build()}.Build(), nil
		},
	}
	d := doorFor(t, f, nil)

	c := firstForm(t, d, http.StatusOK)
	w := post(d, "/session/enrol", `{"kind":"totp"}`, c)
	x.Equal(http.StatusUnauthorized, w.Code)

	w = post(d, "/session/enrol", `{"kind":"totp"}`, c)
	x.Equal(http.StatusUnauthorized, w.Code)
	x.Equal(1, f.enrols, "a half-session roster said no to was not ended")
}

// TestADoorWhoseRoleDoesNotHoldEnrolSaysSo: roster refusing the call itself
// is `403`, said to the log once, and not a wrong password.
func TestADoorWhoseRoleDoesNotHoldEnrolSaysSo(t *testing.T) {
	x := require.New(t)

	var logged bytes.Buffer
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })

	f := &vouch{
		delegate: func(*rstr.VouchDelegateRequest) (*rstr.VouchDelegateResponse, error) { return asksForAnApp(), nil },
		enrol: func(*rstr.VouchEnrolRequest) (*rstr.VouchEnrolResponse, error) {
			return nil, status.Error(codes.PermissionDenied, "not allowed")
		},
	}
	d := doorFor(t, f, func(c *Config) { c.Half = time.Minute })

	c := firstForm(t, d, http.StatusOK)
	w := post(d, "/session/enrol", `{"kind":"totp"}`, c)
	x.Equal(http.StatusForbidden, w.Code)
	x.Equal(1, strings.Count(logged.String(), rstr.VouchService_Enrol_FullMethodName), logged.String())
}

// TestASetUpAnswersTheRecoveryCodesRosterMade: `/session/enrol` answers
// `codes` beside the seed, the URI and the factor -- the set roster made
// where the tenant lets its people keep one, and an empty array where roster
// made none -- and keeps them nowhere: the half-session it mints holds the
// continuation alone.
func TestASetUpAnswersTheRecoveryCodesRosterMade(t *testing.T) {
	made := []string{"abcde-fghij", "klmno-pqrst"}

	for _, tc := range []struct {
		name  string
		codes []string
	}{
		{"where the tenant says recovery_codes", made},
		{"where it does not", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)

			f := &vouch{
				delegate: func(*rstr.VouchDelegateRequest) (*rstr.VouchDelegateResponse, error) { return asksForAnApp(), nil },
				enrol: func(*rstr.VouchEnrolRequest) (*rstr.VouchEnrolResponse, error) {
					v := setUp()
					v.SetCodes(tc.codes)

					return v, nil
				},
			}
			d := doorFor(t, f, nil)

			w := post(d, "/session/enrol", `{"kind":"totp"}`, firstForm(t, d, http.StatusOK))
			x.Equal(http.StatusOK, w.Code, w.Body.String())

			var set map[string]json.RawMessage
			x.NoError(json.Unmarshal(w.Body.Bytes(), &set))
			x.Contains(set, "codes", "an answer with no codes said nothing of them")
			var got []string
			x.NoError(json.Unmarshal(set["codes"], &got))
			x.NotNil(got, "codes was null and not an array")
			x.Equal(append([]string{}, tc.codes...), got)

			cs := w.Result().Cookies()
			x.Len(cs, 1)
			r := httptest.NewRequest(http.MethodPost, "http://contoso.example.com/session/continue", nil)
			r.Header.Set("Cookie", cs[0].Name+"="+cs[0].Value)
			v, err := d.c.Sessions.Read(r.Context(), d.keyOf(r))
			x.NoError(err)
			x.Equal(map[string]string{heldContinuation: "vc_code"}, v.Held, "the half-session holds more than the attempt")
		})
	}
}
