package signin_test

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/xli/xlitest"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/authcmd"
	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/signin"
)

// The two halves of a terminal's sign-in, each as an app has it: `signin` and
// `authcmd` at the terminal, `relying.Api` at the app's server, and between
// them the account app and roster.

const list = "/loft.AssetService/List"

// api is the app's server started just now, which has kept no answer about any
// key; `now` is its clock.
func (p *place) api(now func() time.Time) auth.Handler {
	p.t.Helper()
	h, err := relying.Api(p.t.Context(), relying.ApiConfig{Conn: p.e.Dial(p.t), As: p.e.As, Now: now})
	require.NoError(p.t, err)

	return h
}

// calls is what `h` says of whoever is signed in at the terminal.
func (p *place) calls(h auth.Handler, token string) (auth.Identity, error) {
	return h.Handle(metadata.NewIncomingContext(p.t.Context(), metadata.Pairs(auth.Header, auth.BearerScheme+" "+token)))
}

func (p *place) kept() string {
	p.t.Helper()
	token, err := p.client().Token(p.t.Context())
	require.NoError(p.t, err)

	return token
}

// kimWhole holds the sign-in that is kept to be Kim at the app's server, in her
// tenant, for whatever she may do there.
func (p *place) kimWhole() {
	p.t.Helper()
	x := require.New(p.t)
	id, err := p.calls(p.api(nil), p.kept())
	x.NoError(err)
	x.Equal(p.e.Kim.String(), id.Id)
	x.Equal(p.e.Acme.String(), id.TenantId)
	x.True(id.SignIn)
	x.True(id.Grant.AnyAction(), "a sign-in that names nothing is its person")
}

// TestAPersonAtATerminalIsThemAtTheAppsServer: the key names no method, and is
// Kim there all the same -- by a password, and by a password and a code.
func TestAPersonAtATerminalIsThemAtTheAppsServer(t *testing.T) {
	t.Run("a password", func(t *testing.T) {
		p := newPlace(t)
		require.NoError(t, p.run(p.kim(), "login", "--user", "kim", "--password-file", "-").Err)
		p.introspects(p.client())
		p.kimWhole()
	})
	t.Run("and a code", func(t *testing.T) {
		p := newPlace(t)
		seed := p.app()
		stdin := p.kim() + "\n" + codeOf(seed) + "\n"
		require.NoError(t, p.run(stdin, "login", "--user", "kim", "--password-file", "-", "--code-file", "-").Err)
		p.introspects(p.client())
		p.kimWhole()
	})
}

// TestASignInNarrowedAtTheTerminalIsHeldToItAtTheAppsServer, though its person
// holds more there.
func TestASignInNarrowedAtTheTerminalIsHeldToItAtTheAppsServer(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.e.Bind(t, p.e.Role(t, "staff", get, list), p.e.Kim, nil)
	// The command line asks the server who this is by a method the key does not
	// name, which is no reason to undo the sign-in.
	got := p.asked(p.kim(), "login", "--user", "kim", "--password-file", "-", "--allow", get)
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	got = p.asked("", "status")
	x.NoError(got.Err)
	x.Contains(got.Stdout, "it may call "+get+", and nothing else")
	id, err := p.calls(p.api(nil), p.kept())
	x.NoError(err)
	x.Equal(p.e.Kim.String(), id.Id)
	x.False(id.Grant.AnyAction())
	x.True(id.Grant.Allows(get))
	x.False(id.Grant.Allows(list))
}

// TestSigningOutAtTheTerminalEndsTheKeyAtTheAppsServer: by the command, and by
// the client under it. A server that kept roster's word of it believes that for
// `relying.KeyTtl` and no longer.
func TestSigningOutAtTheTerminalEndsTheKeyAtTheAppsServer(t *testing.T) {
	for name, logout := range map[string]func(*testing.T, *place){
		"the command": func(t *testing.T, p *place) {
			got := p.run("", "logout")
			require.NoError(t, got.Err)
			require.Equal(t, "signed out\n", got.Stdout)
		},
		"the client": func(t *testing.T, p *place) {
			ended, err := p.client().Logout(t.Context())
			require.NoError(t, err)
			require.True(t, ended)
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			p := newPlace(t)
			now := time.Now()
			h := p.api(func() time.Time { return now })
			x.NoError(p.run(p.kim(), "login", "--user", "kim", "--password-file", "-").Err)
			token := p.kept()
			_, err := p.calls(h, token)
			x.NoError(err)

			logout(t, p)
			x.NoFileExists(p.file)
			_, err = p.calls(p.api(nil), token)
			x.ErrorIs(err, auth.ErrUnknownToken)
			now = now.Add(relying.KeyTtl)
			_, err = p.calls(h, token)
			x.ErrorIs(err, auth.ErrUnknownToken)
		})
	}
}

// TestSigningOutEverywhereSignsTheTerminalOut: the app's server refuses the key,
// `auth status` says that it ended and what helps, and signing in again from the
// same terminal is not refused for the name the ended key had.
func TestSigningOutEverywhereSignsTheTerminalOut(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	password := p.kim()
	login := []string{"login", "--user", "kim", "--password-file", "-", "--name", "laptop"}
	x.NoError(p.run(password, login...).Err)
	token := p.kept()
	p.kimWhole()
	got := p.asked("", "status")
	x.NoError(got.Err)
	x.Contains(got.Stdout, "the server knows it as "+p.e.Kim.String())

	p.e.SignOutEverywhere(t, p.e.Kim)
	_, err := p.calls(p.api(nil), token)
	x.ErrorIs(err, auth.ErrUnknownToken)

	got = p.asked("", "status")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.ErrorIs(got.Err, signin.ErrNotSignedIn)
	x.ErrorContains(got.Err, "signing out everywhere")
	x.ErrorContains(got.Err, "sign in again")
	x.Empty(got.Stdout)
	p.quiet(got)
	got = p.asked("", "status", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	var v map[string]string
	x.NoError(json.Unmarshal([]byte(got.Stdout), &v))
	x.Equal("signed_out", v["status"])
	x.Equal("laptop", v["keyName"])
	x.Contains(v["error"], "sign in again")

	x.NoError(p.run(password, login...).Err)
	x.NotEqual(token, p.kept())
	p.kimWhole()
}

// TestABrowsersWayIsApprovedAsASignIn: begun at the terminal, shown to the
// person as a sign-in and not as a key, and finished by a later run as them.
func TestABrowsersWayIsApprovedAsASignIn(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	_, in := p.open(signin.Asking{})
	code, err := in.Browser(t.Context())
	x.NoError(err)

	jar, err := cookiejar.New(nil)
	x.NoError(err)
	browser := &http.Client{Jar: jar, Transport: p.a.Http.Transport}
	form, err := json.Marshal(map[string]string{"alias": "kim", "password": p.kim()})
	x.NoError(err)
	res, err := browser.Post(p.a.At+"/session", "application/json", strings.NewReader(string(form)))
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusNoContent, res.StatusCode)
	res, err = browser.Get(p.a.At + "/device/pending?user_code=" + url.QueryEscape(code.Code))
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)
	var shown struct {
		App     string   `json:"app"`
		Methods []string `json:"methods"`
		SignIn  bool     `json:"sign_in"`
	}
	x.NoError(json.NewDecoder(res.Body).Decode(&shown))
	x.Equal("relying", shown.App)
	x.Empty(shown.Methods)
	x.True(shown.SignIn, "the person is not told that they are signing in")

	p.a.Approve(t, code.Code, p.e.Kim)
	in, err = p.client().Resume()
	x.NoError(err)
	x.NoError(in.Wait(t.Context(), time.Now().Add(time.Minute)))
	p.kimWhole()
}

// asked is one run of the command line that asks the app's server who it is
// signed in as, over the wire and through payday's interceptor.
func (p *place) asked(stdin string, args ...string) xlitest.Result {
	p.t.Helper()
	x := require.New(p.t)
	who := auth.ResolverFunc(func(_ context.Context, id auth.Identity) (*frame.Frame, error) {
		holder, err := pdid.Parse(id.Id)
		if err != nil {
			return nil, err
		}
		tenant, err := pdid.Parse(id.TenantId)

		return frame.New(holder, tenant, id.Grant), err
	})
	var asker string
	s := grpc.NewServer(grpc.ChainUnaryInterceptor(
		auth.InterceptorUnary("loft", p.api(nil), who, func(string) bool { return false }),
		func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			asker = frame.Must(ctx).Actor.String()

			return next(ctx, req)
		},
	))
	grpc_health_v1.RegisterHealthServer(s, health.NewServer())
	l := bufconn.Listen(1 << 16)
	go func() { _ = s.Serve(l) }()
	p.t.Cleanup(s.Stop)
	conn, err := grpc.NewClient("passthrough:///loft", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	x.NoError(err)
	p.t.Cleanup(func() { conn.Close() })

	cmd := p.loft(func(a *authcmd.Auth) {
		a.Who = func(ctx context.Context, c credentials.PerRPCCredentials) (string, error) {
			// By hand, since this wire is not one a credential is sent over.
			md, err := c.GetRequestMetadata(ctx)
			if err != nil {
				return "", err
			}
			_, err = grpc_health_v1.NewHealthClient(conn).Check(metadata.NewOutgoingContext(ctx, metadata.New(md)), &grpc_health_v1.HealthCheckRequest{})

			return asker, err
		}
	})

	return xlitest.Harness{Cmd: cmd, Ctx: p.t.Context(), Stdin: stdin}.Run(p.t, append([]string{"auth"}, args...)...)
}
