package authcmd_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
	"github.com/lesomnus/xli/xlitest"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pderr"

	"github.com/lesomnus/roster/authcmd"
	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/signin"
	"github.com/lesomnus/roster/terminal"
)

const tokenEnv = "WIDGET_TOKEN"

// widget is an app's command line, its server and its issuer, and the files it keeps.
type widget struct {
	t      *testing.T
	is     *oidctest.Issuer
	server string
	login  string
	token  string
	made   int

	// change is made to each [authcmd.Auth] before it is used.
	change func(*authcmd.Auth)
}

// newWidget is one whose server names an issuer and nothing else.
func newWidget(t *testing.T) *widget {
	t.Setenv(tokenEnv, "")
	is := oidctest.New(t)
	is.Interval(1)
	is.SignInAs("alice")
	is.Register(oidctest.Client{Id: "widget-cli", Audiences: []string{"widget"}})
	m := http.NewServeMux()
	m.Handle(terminal.WayPath, terminal.Way{Issuer: is.URL, ClientId: "widget-cli", Audience: "widget"}.Handler())
	s := httptest.NewServer(m)
	t.Cleanup(s.Close)
	dir := filepath.Join(t.TempDir(), "widget")

	return &widget{t: t, is: is, server: s.URL, login: filepath.Join(dir, "sign-in.json"), token: filepath.Join(dir, "token")}
}

func (w *widget) of(context.Context) (*authcmd.Auth, error) {
	w.made++
	c, err := signin.New(signin.Config{Server: w.server, File: w.login})
	if err != nil {
		return nil, err
	}
	a := &authcmd.Auth{SignIn: c, TokenFile: w.token, Env: tokenEnv}
	if w.change != nil {
		w.change(a)
	}

	return a, nil
}

func (w *widget) auth() *authcmd.Auth {
	v, err := w.of(w.t.Context())
	require.NoError(w.t, err)

	return v
}

// run is one process: a command tree is run once.
func (w *widget) run(stdin string, args ...string) xlitest.Result {
	app := &xli.Command{Name: "widget", Commands: xli.Commands{
		authcmd.NewCmdAuth(w.of),
	}}
	return xlitest.Harness{Cmd: app, Ctx: w.t.Context(), Stdin: stdin}.Run(w.t, append([]string{"auth"}, args...)...)
}

// signIn is a sign-in through the issuer, approved at its first poll.
func (w *widget) signIn() {
	w.is.ApproveAfter(1)
	require.NoError(w.t, w.run("", "login", "--device").Err)
	w.is.ApproveAfter(0)
}

func (w *widget) keepToken(v string) {
	require.NoError(w.t, pdcmd.WriteSecretFile(w.token, []byte(v)))
}

// object is stdout as the one JSON object it has to be.
func (w *widget) object(got xlitest.Result) map[string]any {
	w.t.Helper()
	var v map[string]any
	require.NoError(w.t, json.Unmarshal([]byte(got.Stdout), &v), "%q", got.Stdout)
	require.Equal(w.t, 1, strings.Count(got.Stdout, "\n"), "one line")
	return v
}

func sent(t *testing.T, c credentials.PerRPCCredentials) string {
	md, err := c.GetRequestMetadata(t.Context())
	require.NoError(t, err)
	return strings.TrimPrefix(md[auth.Header], auth.BearerScheme+" ")
}

// TestLoginAndLogoutKeepAndForgetTheSignIn: `auth login` signs in and keeps it,
// telling the person what to do on stderr and printing no token anywhere; `auth
// logout` forgets it here and revokes it at the issuer, and says when there was
// nothing to forget.
func TestLoginAndLogoutKeepAndForgetTheSignIn(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.is.ApproveAfter(1)

	got := w.run("", "login", "--device")
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	x.Len(w.is.DeviceAuthorizations(), 1)
	x.Contains(got.Stderr, w.is.URL, "the person is shown where to approve the code")
	x.Contains(got.Stderr, "approve the code")
	secrets := []string{sent(t, w.auth().Credentials())}
	for _, r := range w.is.TokenRequests() {
		secrets = append(secrets, r.Form.Get("device_code"))
	}
	for _, out := range []string{got.Stdout, got.Stderr} {
		x.NotContains(out, "eyJ", "no token is printed")
		for _, v := range secrets {
			x.False(strings.Contains(out, v), "a secret is printed")
		}
	}

	got = w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("signed out\n", got.Stdout)
	x.NoFileExists(w.login)
	x.NotEmpty(w.is.Revocations())

	got = w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("not signed in\n", got.Stdout)
}

func TestLogoutSaysWhatItDid(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)

	// A kept token is forgotten, and nobody is there to be told.
	w.keepToken("kept")
	got := w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("signed out\n", got.Stdout)
	x.NoFileExists(w.token)

	// The issuer is down.
	w.signIn()
	w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/revoke" {
			return false
		}
		rw.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	got = w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("signed out here; the issuer was not told, and the sign-in lasts there until it expires\n", got.Stdout)
	x.NoFileExists(w.login)

	// What is set in the environment is not this command's to take away.
	t.Setenv(tokenEnv, "from-env")
	got = w.run("", "logout")
	x.NoError(got.Err)
	x.Equal("not signed in\nWIDGET_TOKEN is still set, and the commands are still sent with it\n", got.Stdout)
}

func TestLoginKeepsATokenFromStandardInput(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	got := w.run("  pasted-token\r\n", "login", "--with-token")
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	x.Empty(got.Stderr)
	x.Equal("pasted-token", sent(t, w.auth().Credentials()))
	st, err := os.Stat(w.token)
	x.NoError(err)
	x.Equal(os.FileMode(0o600), st.Mode().Perm())
	x.NoError(os.Remove(w.token))

	// As long as it may be, and a byte longer.
	got = w.run(strings.Repeat("a", 16<<10), "login", "--with-token")
	x.NoError(got.Err)
	x.Len(sent(t, w.auth().Credentials()), 16<<10)
	x.NoError(os.Remove(w.token))

	for name, in := range map[string]string{
		"empty":        "",
		"blank":        " \n\t\n",
		"too long":     strings.Repeat("a", 16<<10+1),
		"two lines":    "sekret\nsekret",
		"with Bearer":  "Bearer sekret",
		"control text": "sek\x1bret",
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			got := w.run(in, "login", "--with-token")
			x.Error(got.Err)
			x.Equal(2, pdcmd.ExitCode(got.Err))
			x.NotContains(got.Err.Error(), "ret", "the token is not said back")
			x.Empty(got.Stdout)
			x.NoFileExists(w.token)
		})
	}
}

func TestLoginRefusesWhatItCannotBeAsked(t *testing.T) {
	for _, args := range [][]string{
		{"--with-token", "--device"},
		{"--with-token", "--no-browser"},
		{"--with-token", "--no-wait"},
		{"--with-token", "--wait", "5"},
		{"--with-token", "--json"},
		{"--no-wait", "--wait", "5"},
		{"--wait", "0"},
		{"--wait", "-1"},
		{"--wait", "soon"},
		{"--with-token", "--user", "erin"},
		{"--with-token", "--allow", "/widget.S/Get"},
		{"--user", "erin", "--device"},
		{"--user", "erin", "--wait", "5"},
		{"--user", " "},
		{"--browser", "--device"},
		{"--browser", "--no-browser"},
		{"--password-file", "-"},
		{"--code-file", "-"},
		{"--recovery"},
		{"--code-name", "phone"},
		{"--user", "erin", "--recovery", "--code-name", "phone"},
		{"--agree"},
		{"--device", "--days", "0"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			x := require.New(t)
			w := newWidget(t)
			got := w.run("pasted", append([]string{"login"}, args...)...)
			x.Error(got.Err)
			x.Equal(2, pdcmd.ExitCode(got.Err), "%v", got.Err)
			x.Zero(w.made, "before the app is asked for anything")
			x.NoFileExists(w.token)
		})
	}

	for name, c := range map[string]struct {
		change func(*authcmd.Auth)
		args   []string
		says   string
	}{
		"no issuer":            {func(l *authcmd.Auth) { l.SignIn = nil }, nil, "--with-token"},
		"no issuer, in two":    {func(l *authcmd.Auth) { l.SignIn = nil }, []string{"--no-wait"}, "--with-token"},
		"no token file":        {func(l *authcmd.Auth) { l.TokenFile = "" }, []string{"--with-token"}, "keeps no token"},
		"neither":              {func(l *authcmd.Auth) { *l = authcmd.Auth{} }, nil, "nothing to sign in with"},
		"nobody to ask how":    {func(*authcmd.Auth) {}, nil, "--password-file"},
		"nor for a password":   {func(*authcmd.Auth) {}, []string{"--user", "erin"}, "--password-file"},
		"nor for a yes":        {func(*authcmd.Auth) {}, []string{"--user", "erin", "--password-file", "-"}, "--agree"},
		"the variable":         {func(*authcmd.Auth) { t.Setenv(tokenEnv, "from-env") }, nil, tokenEnv},
		"the variable, pasted": {func(*authcmd.Auth) { t.Setenv(tokenEnv, "from-env") }, []string{"--with-token"}, tokenEnv},
		"the variable, begun":  {func(*authcmd.Auth) { t.Setenv(tokenEnv, "from-env") }, []string{"--no-wait"}, tokenEnv},
		"the variable, waited": {func(*authcmd.Auth) { t.Setenv(tokenEnv, "from-env") }, []string{"--wait", "5"}, tokenEnv},
		"the variable, here":   {func(*authcmd.Auth) { t.Setenv(tokenEnv, "from-env") }, []string{"--device"}, tokenEnv},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			w := newWidget(t)
			w.change = c.change
			got := w.run("pasted", append([]string{"login"}, c.args...)...)
			x.ErrorContains(got.Err, c.says)
			x.NotContains(got.Err.Error(), "from-env")
			x.Equal(2, pdcmd.ExitCode(got.Err))
			x.Empty(w.is.DeviceAuthorizations())
			x.NoFileExists(w.token)
		})
	}
}

// TestWhyThereIsNoSignInIsSaid: an app that signs people in, and cannot make a
// sign-in this time, has its reason said by what would otherwise send the person
// looking for a token; and what needs no sign-in goes on working.
func TestWhyThereIsNoSignInIsSaid(t *testing.T) {
	const why = `needs the server's HTTPS address (WIDGET_SERVER=https://host); "localhost:50051" is not one`
	none := func(l *authcmd.Auth) { l.SignIn, l.NoSignIn = nil, why }

	t.Run("login", func(t *testing.T) {
		for name, c := range map[string]struct {
			change func(*authcmd.Auth)
			args   []string
			says   string
		}{
			"a token kept":         {none, nil, "there is no sign-in here: " + why + "; --with-token still takes a token made elsewhere"},
			"a token kept, in two": {none, []string{"--no-wait"}, "there is no sign-in here: " + why + "; --with-token still takes a token made elsewhere"},
			"no token kept":        {func(l *authcmd.Auth) { none(l); l.TokenFile = "" }, nil, "there is no sign-in here: " + why},
			"no reason":            {func(l *authcmd.Auth) { l.SignIn = nil }, nil, "this command line signs in with --with-token"},
			"no reason, no token":  {func(l *authcmd.Auth) { l.SignIn, l.TokenFile = nil, "" }, nil, "this command line has nothing to sign in with"},
			"--with-token, unkept": {func(l *authcmd.Auth) { none(l); l.TokenFile = "" }, []string{"--with-token"}, "--with-token: this command line keeps no token"},
		} {
			t.Run(name, func(t *testing.T) {
				x := require.New(t)
				w := newWidget(t)
				w.change = c.change
				got := w.run("", append([]string{"login"}, c.args...)...)
				x.EqualError(got.Err, "widget auth login: "+c.says)
				x.Equal(2, pdcmd.ExitCode(got.Err))
			})
		}
	})

	t.Run("login, as one object", func(t *testing.T) {
		x := require.New(t)
		w := newWidget(t)
		w.change = none
		got := w.run("", "login", "--json")
		x.Equal(2, pdcmd.ExitCode(got.Err))
		x.Equal(map[string]any{
			"status": "failed",
			"error":  "widget auth login: there is no sign-in here: " + why + "; --with-token still takes a token made elsewhere",
		}, w.object(got))
	})

	t.Run("status and logout", func(t *testing.T) {
		x := require.New(t)
		w := newWidget(t)
		w.change = none

		said := "not signed in; there is no sign-in here: " + why
		got := w.run("", "status")
		x.ErrorIs(got.Err, signin.ErrNotSignedIn)
		x.EqualError(got.Err, said)
		x.Equal(4, pdcmd.ExitCode(got.Err))
		got = w.run("", "status", "--json")
		x.Equal(4, pdcmd.ExitCode(got.Err))
		x.Equal(map[string]any{"status": "signed_out", "error": said}, w.object(got))
		got = w.run("", "logout")
		x.NoError(got.Err)
		x.Equal("not signed in\n", got.Stdout)

		// A token is kept, told of and forgotten as ever.
		x.NoError(w.run("pasted", "login", "--with-token").Err)
		got = w.run("", "status")
		x.NoError(got.Err)
		x.Equal("signed in with the token kept in "+w.token+"\n", got.Stdout)
		got = w.run("", "logout")
		x.NoError(got.Err)
		x.Equal("signed out\n", got.Stdout)
		x.NoFileExists(w.token)

		// An app that takes a token alone has no reason to give.
		w.change = func(l *authcmd.Auth) { l.SignIn = nil }
		got = w.run("", "status")
		x.ErrorIs(got.Err, signin.ErrNotSignedIn)
		x.EqualError(got.Err, "not signed in; `widget auth login --with-token` takes a token")
		x.Equal(4, pdcmd.ExitCode(got.Err))
		x.Equal(map[string]any{"status": "signed_out"}, w.object(w.run("", "status", "--json")))
	})

	t.Run("beside a sign-in", func(t *testing.T) {
		x := require.New(t)
		w := newWidget(t)
		w.change = func(l *authcmd.Auth) { l.NoSignIn = why }
		got := w.run("", "status")
		x.ErrorIs(got.Err, signin.ErrNotSignedIn)
		x.EqualError(got.Err, "not signed in; `widget auth login` signs in")
		w.signIn()
		x.NoError(w.run("", "status").Err)
	})
}

func TestOneSignInTakesThePlaceOfTheOther(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.signIn()
	x.NoError(w.run("pasted", "login", "--with-token").Err)
	x.NoFileExists(w.login)
	x.FileExists(w.token)
	x.NotEmpty(w.is.Revocations())

	w.signIn()
	x.FileExists(w.login)
	x.NoFileExists(w.token)

	// The issuer that will not hear of it is no failure of the token's.
	w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path == "/revoke" {
			rw.WriteHeader(http.StatusServiceUnavailable)
			return true
		}
		return false
	})
	x.NoError(w.run("pasted", "login", "--with-token").Err)
	x.NoFileExists(w.login)

	// A sign-in that did not come to be takes no one's place.
	w.is.Intercept(nil)
	w.is.Fault(oidctest.Deny)
	x.Error(w.run("", "login", "--device").Err)
	x.FileExists(w.token)
}

func TestASignInIsDoneWhenTheServerTookIt(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	var asked []string
	var refuse error
	w.change = func(l *authcmd.Auth) {
		l.Who = func(ctx context.Context, c credentials.PerRPCCredentials) (string, error) {
			asked = append(asked, sent(t, c))
			return "ali\x1bce", refuse
		}
	}

	// Taken. The kept token is still there when the server is asked, and is
	// not whom it is asked about.
	w.keepToken("kept")
	w.is.ApproveAfter(1)
	got := w.run("", "login", "--device")
	x.NoError(got.Err)
	x.Equal("signed in as alice\n", got.Stdout, "and nothing in the name moves the cursor")
	x.True(strings.HasPrefix(asked[0], "eyJ"))

	got = w.run("pasted", "login", "--with-token")
	x.NoError(got.Err)
	x.Equal("signed in as alice\n", got.Stdout)
	x.Equal("pasted", asked[1])

	// Not taken: a pasted token is not kept, and leaves what was.
	refuse = status.Error(codes.PermissionDenied, "nobody here")
	got = w.run("another", "login", "--with-token")
	x.ErrorContains(got.Err, "the server did not take the sign-in")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.Equal("pasted", sent(t, w.auth().Credentials()))

	// An issuer's sign-in is signed out again.
	revoked := len(w.is.Revocations())
	got = w.run("", "login", "--device")
	x.ErrorContains(got.Err, "the server did not take the sign-in")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.Empty(got.Stdout)
	x.NoFileExists(w.login)
	x.Greater(len(w.is.Revocations()), revoked)
	x.FileExists(w.token)

	refuse = status.Error(codes.Unavailable, "down")
	x.Equal(7, pdcmd.ExitCode(w.run("another", "login", "--with-token").Err))
}

// TestASignInTheServerCouldNotBeAskedAboutIsKept: the server said nothing of
// it, so it is not undone -- the one it took the place of is over by then --
// and the command says it is signed in, exits 7 and says how to ask again. `auth
// status` speaks of the sign-in and asks the server again.
func TestASignInTheServerCouldNotBeAskedAboutIsKept(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.signIn()
	was, err := w.auth().SignIn.Token(t.Context())
	x.NoError(err)

	var refuse error
	asked := 0
	w.change = func(l *authcmd.Auth) {
		l.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) {
			asked++
			return "alice", refuse
		}
	}
	for name, err := range map[string]error{
		"unavailable":   status.Error(codes.Unavailable, "down for a moment"),
		"out of time":   status.Error(codes.DeadlineExceeded, "down for a moment"),
		"no status":     errors.New("down for a moment"),
		"unimplemented": status.Error(codes.Unimplemented, "down for a moment"),
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			refuse = err
			revoked := len(w.is.Revocations())
			w.is.ApproveAfter(1)
			got := w.run("", "login", "--device")
			w.is.ApproveAfter(0)
			x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
			x.ErrorContains(got.Err, "you are signed in, and the server could not be asked whether it takes the sign-in: down for a moment; `widget auth status` asks again")
			x.NotContains(got.Err.Error(), "rpc error")
			x.Empty(got.Stdout)

			st, err := w.auth().SignIn.State()
			x.NoError(err)
			x.Equal(signin.Issuer, st.Road)
			is, err := w.auth().SignIn.Token(t.Context())
			x.NoError(err)
			x.NotEqual(was, is, "the sign-in kept is not the new one")
			x.False(w.is.Revoked(is), "the new sign-in was undone")
			x.True(w.is.Revoked(was), "the sign-in it took the place of is not ended")
			x.Equal(revoked+2, len(w.is.Revocations()), "more was ended than the sign-in before, its refresh token and its access token")
			from, err := w.auth().Login().Source()
			x.NoError(err)
			x.Equal(pdcmd.SourceSignIn, from)
			x.Equal(is, sent(t, w.auth().Credentials()))
			was = is

			// Status asks again, as the message says, and is told no more.
			asked = 0
			got = w.run("", "status")
			x.Equal(1, asked)
			x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
			x.EqualError(got.Err, "the server could not be asked whether it takes the sign-in: down for a moment; ask again in a while")
			x.Contains(got.Stdout, "signed in through "+w.is.URL)
			x.NotContains(got.Stdout, "token kept in")

			// And then it is answered.
			refuse = nil
			got = w.run("", "status")
			x.NoError(got.Err)
			x.Contains(got.Stdout, "the server knows it as alice\n")
		})
	}

	// As one object, it is neither signed in nor failed, with why.
	refuse = status.Error(codes.Unavailable, "down")
	w.is.ApproveAfter(1)
	got := w.run("", "login", "--device", "--json")
	w.is.ApproveAfter(0)
	x.Equal(7, pdcmd.ExitCode(got.Err))
	x.Equal(map[string]any{"status": "unconfirmed", "source": "issuer", "error": got.Err.Error()}, w.object(got))
	got = w.run("", "status", "--json")
	x.Equal(7, pdcmd.ExitCode(got.Err))
	v := w.object(got)
	x.NotEmpty(v["expiresAt"])
	delete(v, "expiresAt")
	x.Equal(map[string]any{"status": "unconfirmed", "source": "issuer", "issuer": w.is.URL, "renews": true, "error": got.Err.Error()}, v)
	refuse = nil
	x.Equal("signed_in", w.object(w.run("", "status", "--json"))["status"])
	x.NoError(w.run("", "logout").Err)

	// Taken, and the token gives way.
	w.keepToken("kept")
	w.signIn()
	x.NoFileExists(w.token)

	// Refused, and undone; the token it was not taken in place of stays.
	refuse = status.Error(codes.Unauthenticated, "who?")
	x.NoError(w.run("", "logout").Err)
	w.keepToken("kept")
	revoked := len(w.is.Revocations())
	w.is.ApproveAfter(1)
	got = w.run("", "login", "--device")
	w.is.ApproveAfter(0)
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.ErrorContains(got.Err, "the server did not take the sign-in: who?")
	x.NoFileExists(w.login)
	x.Greater(len(w.is.Revocations()), revoked)
	x.FileExists(w.token)
}

// waiting is a sign-in kept behind a token, at a server that could not be asked
// about it: what `login` said, and how to change what the server answers.
func (w *widget) waiting() (got xlitest.Result, answer func(error)) {
	refuse := status.Error(codes.Unavailable, "down for a moment")
	w.change = func(l *authcmd.Auth) {
		l.Who = func(_ context.Context, c credentials.PerRPCCredentials) (string, error) {
			if sent(w.t, c) == "kept" {
				return "a script", nil
			}

			return "alice", refuse
		}
	}
	w.keepToken("kept")
	w.is.ApproveAfter(1)
	got = w.run("", "login", "--device", "--json")
	w.is.ApproveAfter(0)

	return got, func(err error) { refuse = err }
}

// still is the state `waiting` leaves: both kept, neither ended, and the
// commands sent with the token.
func (w *widget) still(revoked int) {
	w.t.Helper()
	x := require.New(w.t)
	x.FileExists(w.token)
	x.FileExists(w.login)
	x.Equal(revoked, len(w.is.Revocations()), "something was ended")
	from, err := w.auth().Login().Source()
	x.NoError(err)
	x.Equal(pdcmd.SourceToken, from)
	x.Equal("kept", sent(w.t, w.auth().Credentials()))
}

// ofSignIn takes the end out of what `--json` says of the widget's sign-in,
// which is another each time, and holds the rest.
func (w *widget) ofSignIn(v any) {
	w.t.Helper()
	m, ok := v.(map[string]any)
	require.True(w.t, ok, "%v", v)
	require.NotEmpty(w.t, m["expiresAt"])
	delete(m, "expiresAt")
	require.Equal(w.t, map[string]any{"source": "issuer", "issuer": w.is.URL, "renews": true}, m)
}

// TestATokenStaysUntilTheServerHasTakenTheSignIn, since one that was pasted
// cannot be had back: `login` keeps both and says what the commands are sent
// with, and `status`, and not a second `login`, asks again and ends it.
func TestATokenStaysUntilTheServerHasTakenTheSignIn(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	got, answer := w.waiting()
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.EqualError(got.Err, "you are signed in, and the server could not be asked whether it takes the sign-in: down for a moment; the commands are still sent with the token kept in "+w.token+" until it has taken it; `widget auth status` asks again")
	v := w.object(got)
	w.ofSignIn(v["waiting"])
	delete(v, "waiting")
	x.Equal(map[string]any{"status": "unconfirmed", "source": "token", "error": got.Err.Error()}, v)
	w.still(0)
	is, err := w.auth().SignIn.Token(t.Context())
	x.NoError(err)

	// Still not to be asked: as it was, and said.
	got = w.run("", "status")
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.EqualError(got.Err, "the server could not be asked whether it takes the sign-in: down for a moment; the commands are sent with the token kept in "+w.token+" until it has; ask again in a while")
	x.True(strings.HasPrefix(got.Stdout, "the commands are sent with the token kept in "+w.token+", until the server has taken the sign-in\nsigned in through "+w.is.URL), got.Stdout)
	got = w.run("", "status", "--json")
	x.Equal(7, pdcmd.ExitCode(got.Err))
	v = w.object(got)
	w.ofSignIn(v["waiting"])
	delete(v, "waiting")
	x.Equal(map[string]any{"status": "unconfirmed", "source": "token", "error": got.Err.Error()}, v)
	w.still(0)

	// The variable is ahead of both, and settles nothing between them.
	answer(nil)
	t.Setenv(tokenEnv, "from-env")
	x.Equal(map[string]any{"status": "signed_in", "source": "env", "account": "alice"}, w.object(w.run("", "status", "--json")))
	t.Setenv(tokenEnv, "")
	w.still(0)

	// Taken, and the token gives way.
	got = w.run("", "status")
	x.NoError(got.Err)
	x.True(strings.HasPrefix(got.Stdout, "signed in through "+w.is.URL), got.Stdout)
	x.True(strings.HasSuffix(got.Stdout, "\nthe token kept before it gave way to it, and is removed\nthe server knows it as alice\n"), got.Stdout)
	x.NoFileExists(w.token)
	x.Equal(is, sent(t, w.auth().Credentials()))
	x.Empty(w.is.Revocations())
	got = w.run("", "status", "--json")
	x.NoError(got.Err)
	v = w.object(got)
	x.Equal("signed_in", v["status"])
	x.Equal("issuer", v["source"])
	x.NotContains(v, "waiting")
}

// TestASignInRefusedLaterLeavesTheToken, as one refused by `login` does.
func TestASignInRefusedLaterLeavesTheToken(t *testing.T) {
	for name, refuse := range map[string]error{
		"unauthenticated": status.Error(codes.Unauthenticated, "who?"),
		"denied":          status.Error(codes.PermissionDenied, "who?"),
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			w := newWidget(t)
			_, answer := w.waiting()
			is, err := w.auth().SignIn.Token(t.Context())
			x.NoError(err)
			answer(refuse)

			got := w.run("", "status", "--json")
			x.Equal(4, pdcmd.ExitCode(got.Err), "%v", got.Err)
			x.EqualError(got.Err, "the server did not take the sign-in: who?; the commands are sent with the token kept in "+w.token+", which is as it was")
			x.Equal(map[string]any{"status": "failed", "source": "token", "error": got.Err.Error()}, w.object(got))
			x.NoFileExists(w.login)
			x.True(w.is.Revoked(is))
			x.Equal("kept", sent(t, w.auth().Credentials()))

			// And from here it is the token that is spoken of.
			got = w.run("", "status")
			x.NoError(got.Err)
			x.Equal("signed in with the token kept in "+w.token+"\nthe server knows it as a script\n", got.Stdout)
		})
	}
}

// TestASignInThatEndedBeforeItWasTakenLeavesTheToken: the issuer will not renew
// it, so there is nothing to ask the server with.
func TestASignInThatEndedBeforeItWasTakenLeavesTheToken(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.is.Lifetime(30 * time.Second) // within what is renewed ahead
	_, answer := w.waiting()
	answer(nil)
	w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/token" {
			return false
		}
		rw.Header().Set("content-type", "application/json")
		rw.WriteHeader(http.StatusBadRequest)
		_, _ = rw.Write([]byte(`{"error":"invalid_grant"}`))

		return true
	})
	got := w.run("", "status", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the sign-in ended before the server had taken it; the commands are sent with the token kept in "+w.token)
	x.Equal("failed", w.object(got)["status"])
	x.NoFileExists(w.login)
	x.Equal("kept", sent(t, w.auth().Credentials()))
}

// TestATokenThatCannotBeRemovedIsWhatIsSaid: the commands go on being sent with
// it, so nobody is told they are signed in though the server took the sign-in,
// which is undone rather than left under it. One the server has yet to take is
// left, with what is in the way of it.
func TestATokenThatCannotBeRemovedIsWhatIsSaid(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	var refuse error
	w.change = func(l *authcmd.Auth) {
		l.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { return "alice", refuse }
	}
	// A directory with something in it is no file to remove.
	x.NoError(os.MkdirAll(filepath.Join(w.token, "in the way"), 0o700))
	w.is.ApproveAfter(1)
	got := w.run("", "login", "--device", "--json")
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the commands are still sent with the token kept here before, which could not be removed, so you are not signed in: ")
	x.ErrorContains(got.Err, w.token)
	x.Equal("failed", w.object(got)["status"])
	x.NoFileExists(w.login)
	x.NotEmpty(w.is.Revocations())

	refuse = status.Error(codes.Unavailable, "down")
	got = w.run("", "login", "--device", "--json")
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "whether it takes the sign-in: down; the kept token: ")
	v := w.object(got)
	x.Equal("unconfirmed", v["status"])
	x.NotContains(v, "source", "no command is sent")
	w.ofSignIn(v["waiting"])
	x.FileExists(w.login)
}

// TestAServerThatNamesSomewhereElseThanWhatTheAppPinnedIsRefused, by every way
// the command has, before a password is read or a code is begun; and the person
// is told what to look at.
func TestAServerThatNamesSomewhereElseThanWhatTheAppPinnedIsRefused(t *testing.T) {
	for _, args := range [][]string{
		{"--user", "erin", "--password-file", "-", "--agree"},
		{"--device"},
		{"--no-wait"},
		{"--wait", "5"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			x := require.New(t)
			w := newWidget(t)
			w.is.ApproveAfter(1) // so that one that went on is not waited for
			pinned := terminal.Way{Issuer: "https://sso.example.com", ClientId: "widget-cli"}
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			w.change = func(a *authcmd.Auth) {
				v, err := authcmd.New("widget", w.server, authcmd.Pinned(pinned))
				x.NoError(err)
				*a = *v
			}
			asked := 0
			w.is.Intercept(func(http.ResponseWriter, *http.Request) bool { asked++; return false })
			got := w.run("sekret\n", append([]string{"login", "--json"}, args...)...)
			x.ErrorIs(got.Err, signin.ErrElsewhere)
			x.Equal(6, pdcmd.ExitCode(got.Err))
			x.EqualError(got.Err, "the server names somewhere this command line does not sign in at: the issuer at "+strings.TrimPrefix(w.is.URL, "http://")+
				", and not the one at sso.example.com; nothing was sent there. Check the address of the server, and if that is right, whether there is a newer version of this command line")
			x.Equal(map[string]any{"status": "failed", "error": got.Err.Error()}, w.object(got))
			x.Empty(got.Stderr)
			x.Zero(asked, "the issuer it named was asked")

			// The one it names is one to sign in at where it is the one pinned.
			pinned.Issuer = w.is.URL
			got = w.run("", "login", "--no-wait")
			x.NoError(got.Err)
			x.Positive(asked)
		})
	}
}

// TestASignInThatCouldNotBeRenewedJustNowIsUnconfirmed: it is kept, and there is
// nothing to ask the server with until the issuer answers.
func TestASignInThatCouldNotBeRenewedJustNowIsUnconfirmed(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.is.Lifetime(30 * time.Second) // within what is renewed ahead
	w.signIn()
	asked := 0
	w.change = func(l *authcmd.Auth) {
		l.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { asked++; return "alice", nil }
	}
	w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/token" {
			return false
		}
		rw.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	got := w.run("", "status", "--json")
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	v := w.object(got)
	x.Equal("unconfirmed", v["status"])
	x.Equal("issuer", v["source"])
	x.ErrorContains(got.Err, "the server could not be asked whether it takes the sign-in")
	x.Zero(asked)

	w.is.Intercept(nil)
	x.Equal("signed_in", w.object(w.run("", "status", "--json"))["status"])
}

// TestASignInThatCouldNotBeKeptIsEndedAtTheIssuer: payday has kept its tokens by
// then, beside the file that could not be written, and nobody is told of them.
func TestASignInThatCouldNotBeKeptIsEndedAtTheIssuer(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	// A directory with something in it is no file to write over, for root too.
	x.NoError(os.MkdirAll(filepath.Join(w.login, "in the way"), 0o700))
	w.is.ApproveAfter(1)
	got := w.run("", "login", "--device")
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the sign-in could not be kept: ")
	x.NotContains(got.Err.Error(), "the issuer")
	x.Len(w.is.Revocations(), 2, "the refresh token and the access token")

	w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/revoke" {
			return false
		}
		rw.WriteHeader(http.StatusServiceUnavailable)
		return true
	})
	got = w.run("", "login", "--device")
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "; the issuer at "+w.is.URL+" was not told, and the sign-in lasts there until it expires")
}

func TestLoginInTwoRuns(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)

	got := w.run("", "login", "--no-wait")
	x.NoError(got.Err)
	x.Empty(got.Stdout)
	x.Contains(got.Stderr, w.is.URL+"/device?user_code=")
	x.Contains(got.Stderr, "widget auth login --wait")
	x.Zero(w.is.Polls())

	// Again, and it is the same one, said again.
	again := w.run("", "login", "--no-wait")
	x.NoError(again.Err)
	x.Equal(got.Stderr, again.Stderr)
	x.Len(w.is.DeviceAuthorizations(), 1)

	// Nobody approved it yet.
	got = w.run("", "login", "--wait", "1")
	x.ErrorIs(got.Err, signin.ErrPending)
	x.Equal(7, pdcmd.ExitCode(got.Err))
	x.Empty(got.Stdout)
	x.Empty(got.Stderr, "it was said where by the run that began it")

	x.True(w.is.Approve(""))
	got = w.run("", "login", "--wait", "5")
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	x.Len(w.is.DeviceAuthorizations(), 1)

	// One that begins it says where, and does not wait past what it was told.
	began := time.Now()
	got = w.run("", "login", "--wait", "1")
	x.Equal(7, pdcmd.ExitCode(got.Err))
	x.Contains(got.Stderr, "approve the code")
	x.Less(time.Since(began), 10*time.Second)
	x.Len(w.is.DeviceAuthorizations(), 2)
}

// TestAWaitIsOverWhenItWasSaidToBe, though the issuer has not answered the
// poll: the command exits 7, the sign-in is pending as it was, and a later run
// finishes that one. The wait is payday's; the other road's is `rostertest`'s.
func TestAWaitIsOverWhenItWasSaidToBe(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	got := w.run("", "login", "--no-wait", "--json")
	x.NoError(got.Err)
	begun := w.object(got)

	// Far past the wait, so that a loaded machine is told from a wait that went
	// on for the answer.
	var polls atomic.Int64
	w.is.Intercept(func(_ http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/token" {
			return false
		}
		polls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body) // or the server does not see the other end leave
		select {
		case <-r.Context().Done():
		case <-time.After(20 * time.Second):
		}

		return true
	})
	began := time.Now()
	got = w.run("", "login", "--wait", "1", "--json")
	x.Less(time.Since(began), 10*time.Second)
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorIs(got.Err, signin.ErrPending)
	x.Equal(begun, w.object(got), "another sign-in, or not one that is pending")
	x.EqualValues(1, polls.Load())

	w.is.Intercept(nil)
	x.True(w.is.Approve(""))
	got = w.run("", "login", "--wait", "30")
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	x.Len(w.is.DeviceAuthorizations(), 1)
}

func TestLoginSaysWhatCameOfItAsOneObject(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)
	w.change = func(l *authcmd.Auth) {
		l.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { return "alice", nil }
	}

	got := w.run("", "login", "--no-wait", "--json")
	x.NoError(got.Err)
	v := w.object(got)
	x.Equal("pending", v["status"])
	x.Equal(w.is.URL+"/device", v["verificationUri"])
	x.Contains(v["verificationUriComplete"], v["userCode"])
	at, err := time.Parse(time.RFC3339, v["expiresAt"].(string))
	x.NoError(err)
	x.WithinDuration(time.Now().Add(10*time.Minute), at, time.Minute)
	x.Len(v, 5)
	x.Contains(got.Stderr, "approve the code")

	got = w.run("", "login", "--wait", "1", "--json")
	x.Equal(7, pdcmd.ExitCode(got.Err))
	x.Equal(v, w.object(got), "the same sign-in, still pending")

	x.True(w.is.Approve(""))
	got = w.run("", "login", "--wait", "5", "--json")
	x.NoError(got.Err)
	x.Equal(map[string]any{"status": "signed_in", "source": "issuer", "account": "alice"}, w.object(got))

	for name, c := range map[string]struct {
		change func(*testing.T)
		args   []string
		code   int
	}{
		"turned away":  {func(*testing.T) { w.is.Fault(oidctest.Deny) }, []string{"--wait", "5"}, 1},
		"a wrong line": {func(*testing.T) {}, []string{"--with-token"}, 2},
		"the variable": {func(t *testing.T) { t.Setenv(tokenEnv, "from-env") }, nil, 2},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			c.change(t)
			got := w.run("", append([]string{"login", "--json"}, c.args...)...)
			x.Error(got.Err)
			x.Equal(c.code, pdcmd.ExitCode(got.Err))
			v := w.object(got)
			x.Equal("failed", v["status"])
			x.Equal(got.Err.Error(), v["error"])
			x.Len(v, 2)
		})
	}
}

func TestStatusSaysHowItIsSignedIn(t *testing.T) {
	x := require.New(t)
	w := newWidget(t)

	got := w.run("", "status")
	x.ErrorIs(got.Err, signin.ErrNotSignedIn)
	x.EqualError(got.Err, "not signed in; `widget auth login` signs in")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	got = w.run("", "status", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.Equal(map[string]any{"status": "signed_out"}, w.object(got))

	w.signIn()
	got = w.run("", "status")
	x.NoError(got.Err)
	x.Contains(got.Stdout, "signed in through "+w.is.URL+", as its client widget-cli")
	x.Contains(got.Stdout, "the access token ends at ")
	x.Contains(got.Stdout, "renews itself")
	x.NotContains(got.Stdout, "eyJ")
	got = w.run("", "status", "--json")
	x.NoError(got.Err)
	v := w.object(got)
	_, err := time.Parse(time.RFC3339, v["expiresAt"].(string))
	x.NoError(err)
	delete(v, "expiresAt")
	x.Equal(map[string]any{"status": "signed_in", "source": "issuer", "issuer": w.is.URL, "renews": true}, v)

	x.NoError(w.run("", "logout").Err)
	w.keepToken("kept-sekret")
	got = w.run("", "status")
	x.NoError(got.Err)
	x.Equal("signed in with the token kept in "+w.token+"\n", got.Stdout)
	x.Equal(map[string]any{"status": "signed_in", "source": "token"}, w.object(w.run("", "status", "--json")))

	t.Setenv(tokenEnv, "env-sekret")
	got = w.run("", "status")
	x.NoError(got.Err)
	x.Equal("signed in with the token in WIDGET_TOKEN\n", got.Stdout)
	x.Equal(map[string]any{"status": "signed_in", "source": "env"}, w.object(w.run("", "status", "--json")))

	// With somebody to ask.
	var refuse error
	w.change = func(l *authcmd.Auth) {
		l.Who = func(ctx context.Context, c credentials.PerRPCCredentials) (string, error) {
			return sent(t, c)[:3] + "'s", refuse
		}
	}
	got = w.run("", "status")
	x.NoError(got.Err)
	x.Contains(got.Stdout, "the server knows it as env's\n")
	x.Equal("env's", w.object(w.run("", "status", "--json"))["account"])

	refuse = status.Error(codes.Unauthenticated, "who?")
	got = w.run("", "status")
	x.ErrorContains(got.Err, "the server did not take")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.Contains(got.Stdout, "WIDGET_TOKEN")
	got = w.run("", "status", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.Equal("failed", w.object(got)["status"])
	refuse = status.Error(codes.Unavailable, "down")
	got = w.run("", "status")
	x.Equal(7, pdcmd.ExitCode(got.Err))
	x.EqualError(got.Err, "the server could not be asked whether it takes the token: down; ask again in a while")
	x.Equal(map[string]any{"status": "unconfirmed", "source": "env", "error": got.Err.Error()}, w.object(w.run("", "status", "--json")))
}

// TestNobodySignedInIsSaidInTheCommandsOwnWords: what `status` says then is not
// the library's sentence, which names its package and says to sign in again to
// somebody who may never have. It names the command that signs in where the app
// has one, and is the same of a sign-in the issuer will not renew (#938).
func TestNobodySignedInIsSaidInTheCommandsOwnWords(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*authcmd.Auth)
		says   string
	}{
		"an app that signs people in":    {nil, "not signed in; `widget auth login` signs in"},
		"an app that takes a token only": {func(l *authcmd.Auth) { l.SignIn = nil }, "not signed in; `widget auth login --with-token` takes a token"},
		"an app that keeps nothing":      {func(l *authcmd.Auth) { l.SignIn, l.TokenFile = nil, "" }, "not signed in"},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			w := newWidget(t)
			w.change = c.change

			got := w.run("", "status")
			x.ErrorIs(got.Err, signin.ErrNotSignedIn)
			x.EqualError(got.Err, c.says)
			x.Equal(4, pdcmd.ExitCode(got.Err))
			x.Empty(got.Stdout)
			got = w.run("", "status", "--json")
			x.Equal(4, pdcmd.ExitCode(got.Err))
			x.Equal(map[string]any{"status": "signed_out"}, w.object(got))
		})
	}

	t.Run("a sign-in the issuer will not renew", func(t *testing.T) {
		x := require.New(t)
		w := newWidget(t)
		w.change = func(l *authcmd.Auth) {
			l.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { return "kim", nil }
		}
		w.is.Lifetime(30 * time.Second) // within what is renewed ahead
		w.signIn()
		w.is.Intercept(func(rw http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != "/token" {
				return false
			}
			rw.Header().Set("content-type", "application/json")
			rw.WriteHeader(http.StatusBadRequest)
			_, _ = rw.Write([]byte(`{"error":"invalid_grant"}`))

			return true
		})

		got := w.run("", "status")
		x.ErrorIs(got.Err, signin.ErrNotSignedIn)
		x.EqualError(got.Err, "not signed in; `widget auth login` signs in")
		x.Equal(4, pdcmd.ExitCode(got.Err))
		x.Equal(map[string]any{"status": "signed_out"}, w.object(w.run("", "status", "--json")))
	})
}

// TestWhatTheServerRefusesASignInForIsSaidSoThatAPersonCanAct, by the reasons
// `relying.Api` writes beside a refusal: one that has ended is nobody signed in,
// and one of somebody not let in is not helped by signing in again.
func TestWhatTheServerRefusesASignInForIsSaidSoThatAPersonCanAct(t *testing.T) {
	because := func(domain, reason, says string) error {
		s, err := status.New(codes.Unauthenticated, says).WithDetails(&errdetails.ErrorInfo{Domain: domain, Reason: reason})
		require.NoError(t, err)

		return s.Err()
	}
	for name, c := range map[string]struct {
		refuse error
		ended  bool
		says   string
	}{
		"signed out everywhere":  {because(relying.Domain, relying.ReasonSignedOut, "signed out"), true, "sign in again"},
		"a key that was removed": {because(pderr.Domain, string(pderr.UnknownToken), "no such token"), true, "sign in again"},
		"not let in":             {because(relying.Domain, relying.ReasonNotAdmitted, "this account cannot be used just now"), false, "this account cannot be used just now; signing in again does not help"},
		"another domain's":       {because("widget", relying.ReasonSignedOut, "no"), false, "did not take the sign-in: no"},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			w := newWidget(t)
			w.signIn()
			w.change = func(l *authcmd.Auth) {
				l.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { return "", c.refuse }
			}
			got := w.run("", "status")
			x.ErrorContains(got.Err, c.says)
			x.NotContains(got.Err.Error(), "rpc error")
			x.Equal(4, pdcmd.ExitCode(got.Err))
			x.Equal(c.ended, errors.Is(got.Err, signin.ErrNotSignedIn))
			v := w.object(w.run("", "status", "--json"))
			x.Equal(got.Err.Error(), v["error"])
			if c.ended {
				x.Empty(got.Stdout, "it is said to be signed in")
				x.Equal("signed_out", v["status"])
			} else {
				x.Equal("failed", v["status"])
			}

			// A token somebody pasted is not a sign-in, and has not to be made again so.
			x.NoError(w.run("", "logout").Err)
			w.keepToken("kept")
			x.Equal("failed", w.object(w.run("", "status", "--json"))["status"])
		})
	}
}

// TestTheLoginIsMadeWithTheRunningCommandInHand: an app's `login` has words of
// its own -- which server -- appended to the command authcmd answers, and reads
// them where it makes its [authcmd.Auth]. xli puts no command in a context, so
// each of the three hands its own over; without that the flag is taken on the
// line and read as empty, and the person is signed in to a server they did not
// name.
func TestTheLoginIsMadeWithTheRunningCommandInHand(t *testing.T) {
	stop := errors.New("made, and that is all this asks")
	for _, name := range []string{"login", "logout", "status"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(tokenEnv, "")
			read := "never asked"
			of := func(ctx context.Context) (*authcmd.Auth, error) {
				read, _ = flg.Find[string](xli.From(ctx), "server")
				return nil, stop
			}
			var cmd *xli.Command
			switch name {
			case "login":
				cmd = authcmd.NewCmdLogin(of)
			case "logout":
				cmd = authcmd.NewCmdLogout(of)
			case "status":
				cmd = authcmd.NewCmdStatus(of)
			}
			cmd.Flags = append(cmd.Flags, &flg.String{Name: "server"})

			app := &xli.Command{Name: "widget", Commands: xli.Commands{cmd}}
			got := xlitest.Harness{Cmd: app, Ctx: t.Context()}.Run(t, name, "--server", "https://widget.example.com")
			require.ErrorIs(t, got.Err, stop)
			require.Equal(t, "https://widget.example.com", read)
		})
	}
}
