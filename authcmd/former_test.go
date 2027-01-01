package authcmd_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/lesomnus/xli/xlitest"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/authcmd"
)

// What is said of the file, whole.
const (
	formerEnded  = "The sign-in an earlier version of this command line kept in %q was ended at the issuer, and the file removed.\n"
	formerUntold = "The sign-in an earlier version of this command line kept in %q was removed here, and the issuer did not confirm that it ended: it may still work there until it expires. Revoking this app under Connected apps at your account page, or signing out everywhere, ends it.\n"
	formerLeft   = "An earlier version of this command line kept a sign-in in %q. It is not of the issuer and client signed in through here, or does not read, so it is left as it is and nothing was sent anywhere. It may still work until it expires. To end it, sign out with the earlier version, revoke this app under Connected apps at your account page, or sign out everywhere; then remove the file.\n"
	formerWarned = "An earlier version of this command line kept a sign-in in %q, which may still work. `widget auth login` and `widget auth logout` end it where it is of the issuer and client signed in through here.\n"
)

// former is a login an earlier version of the app kept.
type former struct {
	t       *testing.T
	path    string
	raw     []byte
	secrets []string // the refresh token, then the access token
}

// formerAt is one made as that version made it, by payday's terminal, with
// another sign-in begun after it and not finished.
func formerAt(t *testing.T, path string, is *oidctest.Issuer, client string) *former {
	t.Helper()
	x := require.New(t)
	tm, err := authoidc.NewTerminal(authoidc.TerminalConfig{Issuer: is.URL, ClientId: client, Audience: "widget", File: path})
	x.NoError(err)
	is.ApproveAfter(1)
	x.NoError(tm.Login(t.Context(), authoidc.LoginOptions{Device: true}))
	is.ApproveAfter(0)
	_, err = tm.Begin(t.Context())
	x.NoError(err)
	x.FileExists(path + ".pending")

	raw, err := os.ReadFile(path)
	x.NoError(err)
	var v struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	x.NoError(json.Unmarshal(raw, &v))
	x.NotEmpty(v.Access)
	x.NotEmpty(v.Refresh)

	return &former{t: t, path: path, raw: raw, secrets: []string{v.Refresh, v.Access}}
}

// said holds standard error to one sentence of the file's, and to no token.
func (f *former) said(got xlitest.Result, sentence string) {
	f.t.Helper()
	x := require.New(f.t)
	x.Contains(got.Stderr, fmt.Sprintf(sentence, f.path))
	f.quiet(got)
}

func (f *former) quiet(got xlitest.Result) {
	f.t.Helper()
	for _, out := range []string{got.Stdout, got.Stderr} {
		require.NotContains(f.t, out, "eyJ", "a token is printed")
		for _, v := range f.secrets {
			require.NotContains(f.t, out, v, "a token is printed")
		}
	}
}

// asItWas is the file byte for byte, and what was begun beside it.
func (f *former) asItWas() {
	f.t.Helper()
	b, err := os.ReadFile(f.path)
	require.NoError(f.t, err)
	require.Equal(f.t, f.raw, b)
	if len(f.secrets) > 0 {
		require.FileExists(f.t, f.path+".pending")
	}
}

func (f *former) gone() {
	f.t.Helper()
	require.NoFileExists(f.t, f.path)
	require.NoFileExists(f.t, f.path+".pending")
}

// withFormer has the command line look where an earlier version kept its login,
// and answers that path.
func (w *widget) withFormer() string {
	path := filepath.Join(filepath.Dir(w.login), "login.json")
	w.change = func(a *authcmd.Auth) { a.FormerLoginFile = path }

	return path
}

// device is `login` approved at its first poll.
func (w *widget) device(args ...string) xlitest.Result {
	w.is.ApproveAfter(1)
	defer w.is.ApproveAfter(0)

	return w.run("", append([]string{"login", "--device"}, args...)...)
}

// revoked are the tokens the issuer was asked to revoke, in order.
func revoked(is *oidctest.Issuer) []string {
	vs := []string{}
	for _, v := range is.Revocations() {
		vs = append(vs, v.Get("token"))
	}

	return vs
}

// keptTokens are the refresh token and the access token of the sign-in here.
func (w *widget) keptTokens() []string {
	w.t.Helper()
	b, err := os.ReadFile(w.login + ".issuer")
	require.NoError(w.t, err)
	var v struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	require.NoError(w.t, json.Unmarshal(b, &v))

	return []string{v.Refresh, v.Access}
}

func TestLoginEndsTheSignInAnEarlierVersionKept(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	f := formerAt(t, w.withFormer(), w.is, "widget-cli")

	got := w.device()
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	f.said(got, formerEnded)
	f.gone()
	x.Equal(f.secrets, revoked(w.is), "the former tokens, and none of the sign-in just made")

	st, err := w.auth().SignIn.State()
	x.NoError(err)
	x.Equal("alice", st.Subject)
	for _, v := range w.keptTokens() {
		x.False(w.is.Revoked(v), "the sign-in just made was ended")
	}

	// Once, and there is nothing more to say.
	got = w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("signed out\n", got.Stdout)
	x.Empty(got.Stderr)
}

func TestLogoutEndsTheSignInAnEarlierVersionKept(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.signIn()
	f := formerAt(t, w.withFormer(), w.is, "widget-cli")
	all := append(append([]string{}, f.secrets...), w.keptTokens()...)

	got := w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("signed out\n", got.Stdout)
	f.said(got, formerEnded)
	f.gone()
	x.NoFileExists(w.login)
	x.Equal(all, revoked(w.is))
}

// TestAFormerSignInOfAnotherIssuerOrClientIsLeft: it may be the only copy of
// what can still end it, and no file chooses where a token is sent.
func TestAFormerSignInOfAnotherIssuerOrClientIsLeft(t *testing.T) {
	for _, name := range []string{"another client", "another issuer"} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			w := newWidget(t)
			path := w.withFormer()
			var f *former
			if name == "another client" {
				w.is.Register(oidctest.Client{Id: "widget-old", Audiences: []string{"widget"}})
				f = formerAt(t, path, w.is, "widget-old")
			} else {
				other := oidctest.New(t)
				other.Interval(1)
				other.Register(oidctest.Client{Id: "widget-cli", Audiences: []string{"widget"}})
				f = formerAt(t, path, other, "widget-cli")
				other.Intercept(func(_ http.ResponseWriter, r *http.Request) bool {
					t.Errorf("the issuer the file names was sent %s %s", r.Method, r.URL.Path)
					return false
				})
			}

			got := w.device()
			x.NoError(got.Err)
			x.Equal("signed in\n", got.Stdout)
			f.said(got, formerLeft)
			f.asItWas()
			x.Empty(w.is.Revocations())

			here := w.keptTokens()
			got = w.run("", "logout")
			x.NoError(got.Err)
			x.Equal("signed out\n", got.Stdout)
			f.said(got, formerLeft)
			f.asItWas()
			x.Equal(here, revoked(w.is), "more was revoked than the sign-in here")
		})
	}
}

func TestAFormerSignInThatDoesNotReadIsLeft(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	f := &former{t: t, path: w.withFormer(), raw: []byte("no login of anybody's")}
	x.NoError(pdcmd.WriteSecretFile(f.path, f.raw))

	got := w.device()
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	f.said(got, formerLeft)
	x.NotContains(got.Stderr, string(f.raw))
	f.asItWas()

	got = w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("signed out\n", got.Stdout)
	f.said(got, formerLeft)
	f.asItWas()
}

// TestAFormerSignInIsLeftWhereNothingSaysWhoseItIs: nobody is signed in here, or
// the app has no sign-in this time.
func TestAFormerSignInIsLeftWhereNothingSaysWhoseItIs(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	path := w.withFormer()

	got := w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("not signed in\n", got.Stdout)
	x.Empty(got.Stderr, "there is no such file, and something is said of it")

	f := formerAt(t, path, w.is, "widget-cli")
	for _, none := range []bool{false, true} {
		w.change = func(a *authcmd.Auth) {
			a.FormerLoginFile = path
			if none {
				a.SignIn, a.NoSignIn = nil, "no address"
			}
		}
		got = w.run("", "logout")
		x.NoError(got.Err)
		x.Equal("not signed in\n", got.Stdout)
		f.said(got, formerLeft)
		f.asItWas()
		x.Empty(w.is.Revocations())
	}

	x.NoError(os.Remove(path))
	got = w.run("", "logout")
	x.NoError(got.Err)
	x.Empty(got.Stderr)
}

func TestStatusOnlyWarnsOfAFormerSignIn(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.signIn()
	without := w.run("", "status")
	x.NoError(without.Err)
	x.Empty(without.Stderr)
	f := formerAt(t, w.withFormer(), w.is, "widget-cli")
	w.is.Intercept(func(_ http.ResponseWriter, r *http.Request) bool {
		t.Errorf("the issuer was sent %s %s", r.Method, r.URL.Path)
		return false
	})

	got := w.run("", "status")
	x.NoError(got.Err)
	x.Equal(without.Stdout, got.Stdout)
	x.Equal(fmt.Sprintf(formerWarned, f.path), got.Stderr)
	f.quiet(got)
	got = w.run("", "status", "--json")
	x.NoError(got.Err)
	x.Equal("signed_in", w.object(got)["status"])
	f.said(got, formerWarned)
	f.asItWas()
	x.Empty(w.is.Revocations())

	// With nobody signed in, too.
	x.NoError(os.Remove(w.login))
	got = w.run("", "status")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.Empty(got.Stdout)
	f.said(got, formerWarned)
	f.asItWas()
}

func TestAFormerSignInTheIssuerDidNotConfirmIsSaid(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	f := formerAt(t, w.withFormer(), w.is, "widget-cli")
	w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/revoke" {
			return false
		}
		http.Error(rw, "private issuer response", http.StatusServiceUnavailable)
		return true
	})

	got := w.device("--json")
	x.NoError(got.Err)
	x.Equal(map[string]any{"status": "signed_in", "source": "issuer"}, w.object(got))
	f.said(got, formerUntold)
	x.NotContains(got.Stderr, "private issuer response")
	f.gone()
}

// TestAFormerSignInThatCouldNotBeEndedFailsNothing: what was asked for is done.
func TestAFormerSignInThatCouldNotBeEndedFailsNothing(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.signIn()
	f := formerAt(t, w.withFormer(), w.is, "widget-cli")
	here := w.keptTokens()
	// A directory is no file to lock, for root too.
	x.NoError(os.RemoveAll(f.path + ".lock"))
	x.NoError(os.Mkdir(f.path+".lock", 0o700))

	got := w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("signed out\n", got.Stdout)
	x.Contains(got.Stderr, fmt.Sprintf("The sign-in an earlier version of this command line kept in %q could not be removed: ", f.path))
	x.Contains(got.Stderr, ". It may still work until it expires.\n")
	f.quiet(got)
	f.asItWas()
	x.Equal(here, revoked(w.is))
}

// TestAFormerSignInIsNotGivenUpForOneTheServerHasYetToTake, nor for a token.
func TestAFormerSignInIsNotGivenUpForOneTheServerHasYetToTake(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	path := w.withFormer()
	f := formerAt(t, path, w.is, "widget-cli")
	var refuse error
	w.change = func(a *authcmd.Auth) {
		a.FormerLoginFile = path
		a.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { return "alice", refuse }
	}
	for _, c := range []struct {
		code codes.Code
		exit int
	}{{codes.Unavailable, 7}, {codes.PermissionDenied, 4}} {
		refuse = status.Error(c.code, "no")
		got := w.device()
		x.Equal(c.exit, pdcmd.ExitCode(got.Err), "%v", got.Err)
		x.Empty(got.Stdout)
		x.NotContains(got.Stderr, path)
		f.quiet(got)
		f.asItWas()
	}

	refuse = nil
	got := w.run("pasted", "login", "--with-token")
	x.NoError(got.Err)
	x.Equal("signed in as alice\n", got.Stdout)
	x.Empty(got.Stderr)
	f.asItWas()
	for _, v := range f.secrets {
		x.False(w.is.Revoked(v))
	}
}

// TestWhereAFormerSignInIsLookedForIsTheApps: nowhere where it says nothing, and
// the path it says and no other.
func TestWhereAFormerSignInIsLookedForIsTheApps(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(key, home)
	}
	usual, err := authoidc.DefaultLoginFile("widget")
	x.NoError(err)
	f := formerAt(t, usual, w.is, "widget-cli")

	w.change = func(a *authcmd.Auth) { a.FormerLoginFile = "" }
	got := w.device()
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	x.NotContains(got.Stderr, usual)
	for _, name := range []string{"status", "logout"} {
		got = w.run("", name)
		x.NoError(got.Err)
		x.Empty(got.Stderr)
	}
	f.asItWas()

	own := formerAt(t, filepath.Join(t.TempDir(), "kept", "elsewhere.json"), w.is, "widget-cli")
	w.change = func(a *authcmd.Auth) { a.FormerLoginFile = own.path }
	got = w.device()
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	own.said(got, formerEnded)
	own.gone()
	x.NotContains(got.Stderr, usual)
	f.asItWas()
	x.False(w.is.Revoked(f.secrets[0]))
}

// TestNewLooksWherePaydaysTerminalKeptItsLogin, which is the path most apps gave
// it.
func TestNewLooksWherePaydaysTerminalKeptItsLogin(t *testing.T) {
	x := require.New(t)
	home := t.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "APPDATA"} {
		t.Setenv(key, home)
	}
	want, err := authoidc.DefaultLoginFile("widget")
	x.NoError(err)
	a, err := authcmd.New("widget", "https://widget.example")
	x.NoError(err)
	x.Equal(want, a.FormerLoginFile)
}
