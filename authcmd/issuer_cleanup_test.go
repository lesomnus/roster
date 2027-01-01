package authcmd_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/roster/signin"
)

// A failed revocation is about the previous login alone. Keep stdout usable
// by scripts, even where the issuer included other text in its response.
func TestIssuerReplacementWarningsGoToStandardError(t *testing.T) {
	for _, change := range []string{"unconfirmed", "skipped"} {
		t.Run(change, func(t *testing.T) {
			x := require.New(t)
			previous := newWidget(t)
			previous.signIn()
			current := previous
			want := "did not confirm revocation"
			if change == "skipped" {
				current = newWidget(t)
				current.login = previous.login
				want = "another issuer or client"
			} else {
				current.is.Intercept(func(w http.ResponseWriter, r *http.Request) bool {
					if r.URL.Path != "/revoke" {
						return false
					}
					http.Error(w, "private issuer response", http.StatusServiceUnavailable)
					return true
				})
			}
			current.is.SignInAs("bob")
			x.NoError(current.run("", "login", "--no-wait").Err)
			x.True(current.is.Approve(""))
			got := current.run("", "login", "--wait", "5", "--json")
			x.NoError(got.Err)
			x.Equal(map[string]any{"status": "signed_in", "source": "issuer"}, current.object(got))
			x.Contains(got.Stderr, want)
			x.NotContains(got.Stderr, "private issuer response")
			x.NotContains(got.Stderr, previous.is.URL)
			x.NotContains(got.Stderr, "eyJ")
			for _, r := range current.is.TokenRequests() {
				if code := r.Form.Get("device_code"); code != "" {
					x.False(strings.Contains(got.Stderr, code))
				}
			}
			st, err := current.auth().SignIn.State()
			x.NoError(err)
			x.Equal("bob", st.Subject)
			if change == "skipped" {
				x.Empty(previous.is.Revocations())
				x.Empty(current.is.Revocations())
			}
		})
	}
}

func TestIssuerPollingDistinguishesRetryFromRestart(t *testing.T) {
	for _, outcome := range []string{"temporary", "spent", "denied"} {
		t.Run(outcome, func(t *testing.T) {
			x := require.New(t)
			w := newWidget(t)
			first := w.run("", "login", "--no-wait", "--json")
			x.NoError(first.Err)
			if outcome == "denied" {
				x.True(w.is.Refuse(""))
			} else {
				x.True(w.is.Approve(""))
			}
			w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
				if outcome == "temporary" && r.URL.Path == "/token" {
					rw.WriteHeader(http.StatusServiceUnavailable)
					_, _ = rw.Write([]byte(`{"error":"temporarily_unavailable","error_description":"private issuer response"}`))
					return true
				}
				if outcome == "spent" && r.URL.Path == "/keys" {
					http.Error(rw, "private issuer response", http.StatusServiceUnavailable)
					return true
				}
				return false
			})
			got := w.run("", "login", "--wait", "5", "--json")
			x.Error(got.Err)
			x.NotContains(got.Err.Error()+got.Stdout+got.Stderr, "private issuer response")
			x.NoFileExists(w.login)
			if outcome == "temporary" {
				x.Equal(7, pdcmd.ExitCode(got.Err))
				x.ErrorIs(got.Err, signin.ErrPending)
				x.ErrorIs(got.Err, authoidc.ErrIssuerUnavailable)
				x.ErrorContains(got.Err, "widget auth login --wait")
				x.Equal(w.object(first), w.object(got))
				w.is.Intercept(nil)
				x.NoError(w.run("", "login", "--wait", "5").Err)
				x.Len(w.is.DeviceAuthorizations(), 1)
				return
			}
			x.Equal(1, pdcmd.ExitCode(got.Err))
			x.Equal("failed", w.object(got)["status"])
			x.NotErrorIs(got.Err, signin.ErrPending)
			x.NoFileExists(w.login + ".pending")
			x.NoFileExists(w.login + ".issuer.pending")
			if outcome == "spent" {
				x.ErrorIs(got.Err, authoidc.ErrDeviceCodeSpent)
				x.ErrorIs(got.Err, authoidc.ErrIssuerUnavailable)
				x.Len(w.is.Revocations(), 2)
			} else {
				x.NotErrorIs(got.Err, authoidc.ErrIssuerUnavailable)
				x.Empty(w.is.Revocations())
			}
		})
	}
}

func TestIssuerCancellationAfterExchangeClearsBothRequests(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	x.NoError(w.run("", "login", "--no-wait").Err)
	x.True(w.is.Approve(""))
	client := w.auth().SignIn
	in, err := client.Resume()
	x.NoError(err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/keys" {
			return false
		}
		cancel()
		rw.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	err = in.Wait(ctx, time.Now().Add(5*time.Second))
	x.ErrorIs(err, context.Canceled)
	x.ErrorIs(err, authoidc.ErrDeviceCodeSpent)
	x.Len(w.is.Revocations(), 2)
	x.NoFileExists(w.login + ".issuer.pending")
	_, err = client.Resume()
	x.ErrorIs(err, signin.ErrNothingPending)
}

func TestIssuerLoginSurvivesPendingFileCleanup(t *testing.T) {
	for _, pending := range []string{".issuer.pending", ".pending"} {
		t.Run(pending, func(t *testing.T) {
			x := require.New(t)
			w := newWidget(t)
			x.NoError(w.run("", "login", "--no-wait").Err)
			x.True(w.is.Approve(""))
			w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == "/keys" {
					path := w.login + pending
					if os.Remove(path) != nil || os.Mkdir(path, 0o700) != nil ||
						os.WriteFile(filepath.Join(path, "keep"), nil, 0o600) != nil {
						rw.WriteHeader(http.StatusInternalServerError)
						return true
					}
				}
				return false
			})
			got := w.run("", "login", "--wait", "5", "--json")
			x.NoError(got.Err)
			x.Equal("signed_in", w.object(got)["status"])
			x.Contains(got.Stderr, "pending sign-in file")
			x.NotContains(got.Stderr, w.login)
			x.Empty(w.is.Revocations())
			st, err := w.auth().SignIn.State()
			x.NoError(err)
			x.Equal("alice", st.Subject)
		})
	}
}

// Once a password and consent were accepted there is no browser step to
// repeat. The next command asks only for the token response.
func TestIssuerCanHandOffAnApprovedSignInInALaterRun(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
		switch r.Method + " " + r.URL.Path {
		case "GET /device":
			http.Redirect(rw, r, w.is.URL+"/device?device_challenge=example", http.StatusFound)
		case "POST /device":
			_, _ = rw.Write([]byte(`{"to":"` + w.is.URL + `/login?login_challenge=example"}`))
		case "GET /flow":
			_, _ = rw.Write([]byte(`{"password":true,"client":"widget"}`))
		case "POST /session", "GET /done":
			rw.WriteHeader(http.StatusNoContent)
		case "POST /accept":
			_, _ = rw.Write([]byte(`{"redirect_to":"/consent?consent_challenge=example"}`))
		case "POST /consent":
			if !w.is.Approve("") {
				rw.WriteHeader(http.StatusBadRequest)
				return true
			}
			_, _ = rw.Write([]byte(`{"redirect_to":"/done"}`))
		case "POST /token":
			rw.WriteHeader(http.StatusServiceUnavailable)
			_, _ = rw.Write([]byte(`{"error":"temporarily_unavailable"}`))
		default:
			return false
		}
		return true
	})
	got := w.run("fixture-only\n", "login", "--user", "alice", "--password-file", "-", "--agree", "--json")
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorIs(got.Err, signin.ErrPending)
	x.ErrorIs(got.Err, authoidc.ErrIssuerUnavailable)
	grant := w.object(got)
	x.Equal("pending", grant["status"])
	x.NotEmpty(grant["expiresAt"])
	x.Len(grant, 2)
	x.Empty(got.Stderr)
	x.NotContains(got.Stdout, "fixture-only")
	w.is.Intercept(nil)
	got = w.run("", "login", "--wait", "5", "--json")
	x.NoError(got.Err)
	x.Equal("signed_in", w.object(got)["status"])
	x.Empty(got.Stderr)
	x.Len(w.is.DeviceAuthorizations(), 1)
	x.NoFileExists(w.login + ".pending")
}
