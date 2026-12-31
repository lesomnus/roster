package login_test

import (
	"context"
	"encoding/base32"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/xlitest"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/authcmd"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/signin"
	"github.com/lesomnus/roster/terminal"
)

// The issuer's road of `signin`, against this app: what a command line does
// where a browser would be, between a device grant's beginning and its end. The
// admin side is [hydra]; what stands in front of it, the grant and the tokens,
// is payday's stand-in; and what sends the browser between the two is here. The
// real one is `scripts/hydra.sh`'s.

// commandLine is contoso's command line, whose server names the issuer.
type commandLine struct {
	*deployment
	is     *oidctest.Issuer
	server string
	file   string
	walks  atomic.Int32
	calls  *calling
}

// calling keeps which routes of which server the terminal called.
type calling struct {
	mu     sync.Mutex
	called map[string]map[string]bool
}

func (c *calling) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	if c.called[r.URL.Host] == nil {
		c.called[r.URL.Host] = map[string]bool{}
	}
	c.called[r.URL.Host][r.Method+" "+r.URL.Path] = true
	c.mu.Unlock()

	return http.DefaultTransport.RoundTrip(r)
}

func (d *deployment) commandLine(t *testing.T) *commandLine {
	t.Helper()
	is := oidctest.New(t)
	is.Interval(1)
	is.Register(oidctest.Client{Id: "contoso-cli", Audiences: []string{"widget"}})
	l := &commandLine{deployment: d, is: is, file: filepath.Join(t.TempDir(), "sign-in.json"), calls: &calling{called: map[string]map[string]bool{}}}

	d.hydra.mu.Lock()
	d.hydra.issuer = is.URL
	d.hydra.mu.Unlock()
	is.Intercept(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/device" || r.Method != http.MethodGet {
			return false
		}
		q := r.URL.Query()
		to := func(path, param, c string) bool {
			http.Redirect(w, r, d.app.URL+path+"?"+param+"="+c, http.StatusFound)

			return true
		}
		if c := q.Get("device_verifier"); c != "" {
			return to("/login", "login_challenge", c)
		}
		if c := q.Get("login_verifier"); c != "" {
			return to("/consent", "consent_challenge", c)
		}
		if c := q.Get("consent_verifier"); c != "" {
			// The code the person's browser brought is the one approved, as
			// whoever was signed in.
			is.SignInAs(d.hydra.acceptedAs(c))
			code, _ := d.hydra.sent(c)
			if !is.Approve(code) {
				http.Error(w, "no such code", http.StatusBadRequest)

				return true
			}
			_, _ = w.Write([]byte("done"))

			return true
		}
		c := "walk" + strconv.Itoa(int(l.walks.Add(1)))
		d.hydra.printedFor(c, "contoso-cli")
		d.hydra.printed(c, anyCode)

		return to("/device", "device_challenge", c)
	})

	m := http.NewServeMux()
	m.Handle(terminal.WayPath, terminal.Way{Issuer: is.URL, ClientId: "contoso-cli", Audience: "widget"}.Handler())
	s := httptest.NewServer(m)
	t.Cleanup(s.Close)
	l.server = s.URL

	return l
}

func (l *commandLine) open(t *testing.T) (*signin.Client, *signin.SignIn) {
	t.Helper()
	c, err := signin.New(signin.Config{Server: l.server, File: l.file, Http: &http.Client{Transport: l.calls}})
	require.NoError(t, err)
	in, err := c.Open(t.Context(), signin.Asking{})
	require.NoError(t, err)
	require.Equal(t, signin.Issuer, in.Road)

	return c, in
}

// agreed is the consent, which every device grant asks, and the yes to it.
func (l *commandLine) agreed(t *testing.T, c *signin.Client, in *signin.SignIn, step signin.Step) {
	t.Helper()
	x := require.New(t)
	x.Equal(signin.Agree, step.Next)
	x.Equal("contoso-cli", step.Client)
	x.Equal([]string{"openid", "profile", "email"}, step.Scopes)
	_, err := c.Token(t.Context())
	x.ErrorIs(err, signin.ErrNotSignedIn, "signed in before anybody agreed")

	step, err = in.Agree(t.Context(), true)
	x.NoError(err)
	x.Equal(signin.Done, step.Next)
	s, err := c.State()
	x.NoError(err)
	x.Equal(signin.Issuer, s.Road)
	x.True(s.Renews)
	x.Equal(l.who["contoso"].String(), s.Subject)
	token, err := c.Token(t.Context())
	x.NoError(err)
	x.NotEmpty(token)
	x.False(l.is.Revoked(token))
}

// TestAPasswordTypedAtATerminalEndsInTheIssuersTokens: a wrong one is said as
// one and the same grant goes on; the right one is asked for its consent, and
// what is kept is a login the issuer renews. A sign-out ends it there.
func TestAPasswordTypedAtATerminalEndsInTheIssuersTokens(t *testing.T) {
	x := require.New(t)
	l := serve(t).commandLine(t)
	c, in := l.open(t)

	ways, err := in.Ways(t.Context())
	x.NoError(err)
	x.Equal([]signin.Way{{Kind: signin.Password, Here: true}, {Kind: signin.Browser}}, ways)
	app, err := url.Parse(l.app.URL)
	x.NoError(err)
	issuer, err := url.Parse(l.is.URL)
	x.NoError(err)
	x.Equal(app.Host, in.Host, "what is typed goes to the Login App")
	x.NotEqual(issuer.Host, in.Host)

	_, err = in.Password(t.Context(), "erin", "not it")
	x.ErrorIs(err, signin.ErrPassword)
	step, err := in.Password(t.Context(), "erin", password)
	x.NoError(err)
	x.Len(l.is.DeviceAuthorizations(), 1, "a wrong password began another grant")
	l.agreed(t, c, in, step)

	token, err := c.Token(t.Context())
	x.NoError(err)
	ended, err := c.Logout(t.Context())
	x.NoError(err)
	x.True(ended)
	x.True(l.is.Revoked(token), "the issuer still takes what was signed out")
	_, err = c.Token(t.Context())
	x.ErrorIs(err, signin.ErrNotSignedIn)
}

// issuerTokens are the refresh token and the access token payday keeps beside
// the sign-in, read as its file has them. Nothing in roster but a test reads
// that file's shape; it is payday's.
func (l *commandLine) issuerTokens(t *testing.T) (refresh, access string) {
	t.Helper()
	b, err := os.ReadFile(l.file + ".issuer")
	require.NoError(t, err)
	var v struct {
		RefreshToken string `json:"refresh_token"`
		AccessToken  string `json:"access_token"`
	}
	require.NoError(t, json.Unmarshal(b, &v))
	require.NotEmpty(t, v.RefreshToken)
	require.NotEmpty(t, v.AccessToken)

	return v.RefreshToken, v.AccessToken
}

// TestSigningInAgainThroughTheIssuerEndsTheOneBefore: the second sign-in's
// tokens are the ones kept and live, and the first's are revoked at the issuer,
// not merely forgotten here.
func TestSigningInAgainThroughTheIssuerEndsTheOneBefore(t *testing.T) {
	x := require.New(t)
	l := serve(t).commandLine(t)
	c, in := l.open(t)
	step, err := in.Password(t.Context(), "erin", password)
	x.NoError(err)
	l.agreed(t, c, in, step)
	r1, a1 := l.issuerTokens(t)

	c, in = l.open(t)
	step, err = in.Password(t.Context(), "erin", password)
	x.NoError(err)
	x.Equal(signin.Agree, step.Next)
	step, err = in.Agree(t.Context(), true)
	x.NoError(err)
	x.Equal(signin.Done, step.Next)
	r2, a2 := l.issuerTokens(t)
	x.NotEqual(r1, r2)
	token, err := c.Token(t.Context())
	x.NoError(err)
	x.Equal(a2, token)

	x.True(l.is.Revoked(r1), "the first sign-in's refresh token")
	x.True(l.is.Revoked(a1), "the first sign-in's access token")
	x.True(l.is.Live(r2), "the second sign-in's refresh token")
	x.False(l.is.Revoked(a2), "the second sign-in's access token")
}

// TestACodeAtATerminalIsProvedToTheIssuerToo: a wrong one asks for the password
// again, and what Hydra is told was proved is both.
func TestACodeAtATerminalIsProvedToTheIssuerToo(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	l := d.commandLine(t)
	seed := d.enrolTotp(t, t.Context(), d.who["contoso"])
	c, in := l.open(t)

	step, err := in.Password(t.Context(), "erin", password)
	x.NoError(err)
	x.Equal(signin.Prove, step.Next)
	x.Len(step.Factors, 1)
	x.True(step.Factors[0].Here)
	_, err = in.Prove(t.Context(), signin.Totp, step.Factors[0].Name, "000000")
	x.ErrorIs(err, signin.ErrCode)

	_, err = in.Password(t.Context(), "erin", password)
	x.NoError(err)
	step, err = in.Prove(t.Context(), signin.Totp, "", vouch.CodeAt(seed, time.Now().Unix()/30))
	x.NoError(err)
	l.agreed(t, c, in, step)
	amr, ok := d.hydra.proved("walk1")
	x.True(ok)
	x.Equal([]string{vouch.KindPassword, vouch.KindTotp}, amr)
}

// TestAnAuthenticatorAppIsSetUpAtATerminalOnTheIssuersRoad, where contoso asks
// for a second proof and erin has none.
func TestAnAuthenticatorAppIsSetUpAtATerminalOnTheIssuersRoad(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	d.asksASecondFactor(t)
	l := d.commandLine(t)
	c, in := l.open(t)

	step, err := in.Password(t.Context(), "erin", password)
	x.NoError(err)
	x.Equal(signin.SetUp, step.Next)
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(step.SetUp.Secret)
	x.NoError(err)
	step, err = in.Prove(t.Context(), signin.Totp, "", vouch.CodeAt(seed, time.Now().Unix()/30))
	x.NoError(err)
	l.agreed(t, c, in, step)
}

// TestEveryRouteATerminalCallsHereIsInTheContract: what `signin` asks of this app
// is what `docs/login.md` promises a page of somebody's own
// ([TestTheContractIsTheRoutes]), and nothing besides.
func TestEveryRouteATerminalCallsHereIsInTheContract(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	d.asksASecondFactor(t)
	l := d.commandLine(t)
	_, in := l.open(t)
	step, err := in.Password(t.Context(), "erin", password)
	x.NoError(err)
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(step.SetUp.Secret)
	x.NoError(err)
	_, err = in.Prove(t.Context(), signin.Totp, "", vouch.CodeAt(seed, time.Now().Unix()/30))
	x.NoError(err)
	_, err = in.Agree(t.Context(), true)
	x.NoError(err)

	doc, err := os.ReadFile(filepath.Join("..", "docs", "login.md"))
	x.NoError(err)
	section := between(string(doc), "### A page of your own, and the contract it writes against")
	x.NotEmpty(section)
	at, err := url.Parse(d.app.URL)
	x.NoError(err)
	called := l.calls.called[at.Host]
	for _, v := range []string{"POST /device", "GET /flow", "POST /session", "POST /session/continue", "POST /session/enrol", "POST /accept", "POST /consent"} {
		x.True(called[v], "%s was not called, so this proves nothing of it", v)
	}
	for v := range called {
		x.Contains(section, "\n| `"+v+"` |", "it is called and the contract has it not")
	}
}

// TestANoAtATerminalSignsNobodyIn: the Login App has the no, nothing is kept,
// and the grant whose code was spent is not one a browser is shown after.
func TestANoAtATerminalSignsNobodyIn(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	l := d.commandLine(t)
	c, in := l.open(t)

	_, err := in.Password(t.Context(), "erin", password)
	x.NoError(err)
	_, err = in.Agree(t.Context(), false)
	x.ErrorIs(err, signin.ErrDeclined)
	d.hydra.mu.Lock()
	x.Equal(1, d.hydra.refusals["walk1"])
	d.hydra.mu.Unlock()
	_, err = c.Token(t.Context())
	x.ErrorIs(err, signin.ErrNotSignedIn)

	// Nor one a run left half way, which has spent its code too.
	_, in = l.open(t)
	_, err = in.Password(t.Context(), "erin", password)
	x.NoError(err)
	c, in = l.open(t)
	_, err = c.Resume()
	x.ErrorIs(err, signin.ErrNothingPending)
	code, err := in.Browser(t.Context())
	x.NoError(err)
	x.True(code.Fresh)

	// That one is, and is finished by a later run.
	_, in = l.open(t)
	again, err := in.Browser(t.Context())
	x.NoError(err)
	x.False(again.Fresh)
	x.Equal(code.Code, again.Code)
	l.is.SignInAs("somebody")
	x.True(l.is.Approve(code.Code))
	c, _ = l.open(t)
	in, err = c.Resume()
	x.NoError(err)
	x.NoError(in.Wait(t.Context(), time.Now().Add(time.Minute)))
	s, err := c.State()
	x.NoError(err)
	x.Equal("somebody", s.Subject)
}

// TestTheCommandSignsInAtTheIssuerWithNobodyAtIt: `auth login` with everything
// given ahead, the consent among it, and nothing of it printed.
func TestTheCommandSignsInAtTheIssuerWithNobodyAtIt(t *testing.T) {
	x := require.New(t)
	l := serve(t).commandLine(t)
	run := func(stdin string, args ...string) xlitest.Result {
		cmd := &xli.Command{Name: "widget", Commands: xli.Commands{authcmd.NewCmdAuth(func(context.Context) (*authcmd.Auth, error) {
			c, err := signin.New(signin.Config{Server: l.server, File: l.file})

			return &authcmd.Auth{SignIn: c, Env: "WIDGET_TOKEN"}, err
		})}}

		return xlitest.Harness{Cmd: cmd, Ctx: t.Context(), Stdin: stdin}.Run(t, append([]string{"auth"}, args...)...)
	}

	got := run(password, "login", "--user", "erin", "--password-file", "-")
	x.ErrorContains(got.Err, "--agree")
	x.Equal(2, pdcmd.ExitCode(got.Err))
	x.Empty(l.is.DeviceAuthorizations(), "a password was on its way before anybody could agree")

	got = run(password, "login", "--user", "erin", "--password-file", "-", "--agree")
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	x.Empty(got.Stderr)
	got = run("", "status")
	x.NoError(got.Err)
	x.Contains(got.Stdout, "signed in through "+l.is.URL+", as its client contoso-cli")
	x.Contains(got.Stdout, "renews itself")
	x.NotContains(got.Stdout, "eyJ")
	got = run("", "logout")
	x.NoError(got.Err)
	x.Equal("signed out\n", got.Stdout)
}
