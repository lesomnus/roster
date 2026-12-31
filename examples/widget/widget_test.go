package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/lesomnus/xli/xlitest"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/terminal"
)

// What the tests serve with, which [TestMain] writes.
var certFile, certKeyFile string

// TestMain has this process trust the certificate the tests serve with, the way
// a person trusts one of their own company's: a command line takes no server in
// the clear, and this app gives it no way round that.
func TestMain(m *testing.M) {
	s := httptest.NewUnstartedServer(nil)
	s.StartTLS()
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw})
	der, err := x509.MarshalPKCS8PrivateKey(s.TLS.Certificates[0].PrivateKey)
	s.Close()
	if err != nil {
		panic(err)
	}
	dir, err := os.MkdirTemp("", "widget")
	if err != nil {
		panic(err)
	}
	certFile, certKeyFile = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	if err := errors.Join(
		os.WriteFile(certFile, cert, 0o600),
		os.WriteFile(certKeyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600),
	); err != nil {
		panic(err)
	}
	os.Setenv("SSL_CERT_FILE", certFile)
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// place is a deployment with no issuer: roster, its account app, and this app's
// server, all as they are served, and a person's machine with nothing on it.
type place struct {
	*testing.T
	e   *rostertest.External
	way terminal.Way
}

func newPlace(t *testing.T) *place {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("SSL_CERT_FILE is read on Linux, and the server here is not one anybody else trusts")
	}
	x := require.New(t)
	e := rostertest.NewExternal(t, rostertest.App(app), rostertest.Allow(calls(config{Key: "rk_", Tenant: "acme"})...), rostertest.Serves("/widget.*/*"))

	// At a deployment the account app has a name of the tenant's. Here it is a
	// port, and what stands in front of it says the name.
	a := e.Account(t)
	at, err := url.Parse(a.At)
	x.NoError(err)
	front := httptest.NewServer(&httputil.ReverseProxy{Transport: a.Http.Transport, Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(at) }})
	t.Cleanup(front.Close)

	p := &place{T: t, e: e, way: terminal.Way{Account: front.URL, App: app}}
	p.serve()
	t.Setenv("WIDGET_TOKEN", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	return p
}

// serve runs this app's server as a deployment does, which has kept no word of
// anybody yet, and has the command line call it.
func (p *place) serve() {
	p.Helper()
	x := require.New(p)
	key := filepath.Join(p.TempDir(), "key")
	x.NoError(os.WriteFile(key, []byte(p.e.Key+"\n"), 0o600))
	l, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	at := l.Addr().String()
	x.NoError(l.Close())

	args := []string{
		"serve", "--listen", at, "--tls-cert", certFile, "--tls-key", certKeyFile,
		"--roster", p.e.Addr, "--roster-insecure", "--key-file", key, "--tenant", "acme", "--account", p.way.Account,
	}
	if p.way.Issuer != "" {
		args = append(args, "--issuer", p.way.Issuer, "--client-id", p.way.ClientId, "--audience", p.way.Audience)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- newCmd().Run(ctx, args) }()
	p.Cleanup(func() {
		stop()
		x.NoError(<-done)
	})
	x.Eventually(func() bool {
		conn, err := net.Dial("tcp", at)
		if err != nil {
			return false
		}

		return conn.Close() == nil
	}, 10*time.Second, 10*time.Millisecond)
	p.Setenv("WIDGET_SERVER", "https://"+at)
}

// widget is one run of the command line, with nobody at it.
func (p *place) widget(stdin string, args ...string) xlitest.Result {
	p.Helper()

	return xlitest.Harness{Cmd: newCmd(), Ctx: p.Context(), Stdin: stdin}.Run(p, args...)
}

// TestAPersonSignsInCallsAndSignsOut, with no browser anywhere: the app is
// called as whoever signed in, held to what they may call here, and not at all
// once they have signed out.
func TestAPersonSignsInCallsAndSignsOut(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.e.Bind(t, p.e.Role(t, "staff", me, list), p.e.Kim, nil)
	password := p.e.Password(t, p.e.Kim)

	got := p.widget("", "list")
	x.Equal(4, pdcmd.ExitCode(got.Err), "%v", got.Err)

	got = p.widget(password+"\n", "auth", "login", "--user", "kim", "--password-file", "-")
	x.NoError(got.Err)
	x.Equal("signed in as kim\n", got.Stdout)
	x.Empty(got.Stderr)

	got = p.widget("", "list")
	x.NoError(got.Err)
	x.Equal("a left-handed one\na round one\n", got.Stdout)

	got = p.widget("", "auth", "status", "--json")
	x.NoError(got.Err)
	var v map[string]any
	x.NoError(json.Unmarshal([]byte(got.Stdout), &v))
	x.Equal("signed_in", v["status"])
	x.Equal("key", v["source"])
	x.Equal("kim", v["account"])

	a, err := signIn(t.Context())
	x.NoError(err)
	key, err := a.SignIn.Token(t.Context())
	x.NoError(err)
	got = p.widget("", "auth", "logout")
	x.NoError(got.Err)
	x.Equal("signed out\n", got.Stdout)
	got = p.widget("", "list")
	x.Equal(4, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.Empty(got.Stdout)

	// Nor by whoever kept a copy of the key. Another process of the server, since
	// this one believes what roster said of it for half a minute.
	p.serve()
	t.Setenv("WIDGET_TOKEN", key)
	got = p.widget("", "list")
	x.ErrorContains(got.Err, "no such token")
	x.Equal(4, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.Empty(got.Stdout)
}

// TestSomebodyTheAppDoesNotServeIsNotSignedIn: roster knows Sam, and the app has
// given them nothing. The sign-in is undone and nothing is kept.
func TestSomebodyTheAppDoesNotServeIsNotSignedIn(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	sam := p.e.Person(t, p.e.Acme, "sam")

	got := p.widget(p.e.Password(t, sam)+"\n", "auth", "login", "--user", "sam", "--password-file", "-")
	x.ErrorContains(got.Err, "the server did not take the sign-in")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.Empty(got.Stdout)
	got = p.widget("", "auth", "status", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.JSONEq(`{"status":"signed_out"}`, got.Stdout)
}

// TestAPersonSignsInAtAnIssuer: the same app and the same commands where the
// deployment has an issuer, which is a word of its configuration. A password at
// the issuer is the Login App's to take, and is `login/terminal_test.go`'s and
// `scripts/hydra.sh`'s to walk; here a browser somewhere approves the code.
func TestAPersonSignsInAtAnIssuer(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.e.Bind(t, p.e.Role(t, "staff", me, list), p.e.Kim, nil)
	is := oidctest.New(t)
	is.Interval(1)
	is.Register(oidctest.Client{Id: "widget-cli", Audiences: []string{"urn:example:widget:api"}})
	is.SignInAs(p.e.Kim.String())
	p.way.Issuer, p.way.ClientId, p.way.Audience = is.URL, "widget-cli", "urn:example:widget:api"
	p.serve()

	got := p.widget("", "auth", "login", "--no-wait", "--json")
	x.NoError(got.Err)
	var v struct{ UserCode, Status, Source, Account string }
	x.NoError(json.Unmarshal([]byte(got.Stdout), &v))
	x.True(is.Approve(v.UserCode))
	got = p.widget("", "auth", "login", "--wait", "30")
	x.NoError(got.Err)
	x.Equal("signed in as kim\n", got.Stdout)

	got = p.widget("", "list")
	x.NoError(got.Err)
	x.Equal("a left-handed one\na round one\n", got.Stdout)
	got = p.widget("", "auth", "status", "--json")
	x.NoError(got.Err)
	x.NoError(json.Unmarshal([]byte(got.Stdout), &v))
	x.Equal("issuer", v.Source)
	x.Equal("kim", v.Account)

	x.NoError(p.widget("", "auth", "logout").Err)
	x.NotEmpty(is.Revocations())
	got = p.widget("", "list")
	x.Equal(4, pdcmd.ExitCode(got.Err), "%v", got.Err)
}

func TestServingChecksTerminalSettingsBeforeDialingRoster(t *testing.T) {
	for _, way := range []terminal.Way{
		{Account: "https://account.example.org"},
		{Issuer: "https://sso.example.org", ClientId: "widget-cli", Audience: "widget-cli"},
		{Scopes: []string{"openid"}},
	} {
		_, _, err := serving(t.Context(), config{Way: way})
		require.ErrorContains(t, err, "terminal:")
	}
}
