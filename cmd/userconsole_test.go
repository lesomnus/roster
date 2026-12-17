package cmd_test

import (
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/web"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
)

// TestTheUserConsoleAndItsDoorAreOneListener is #34, and it is one test because
// the whole claim is that they are one thing.
//
// The page a roster user opens is served by `server.http`; the `AuthService`
// they sign in at is registered on the same `g`; and the session that comes
// back is a `__Host-` cookie, which is host-only, so a page served anywhere
// else could not send it. That is the same sentence the admin console's #27
// made about `admin.http`, one plane over.
//
// What is different here, and what the last subtest is about: the caller is the
// tenant's **own** holder, so the wall narrows what the page can draw. The
// admin console's caller is a roster operator on a port that waives two rules,
// which is why this is not that page with a filter.
func TestTheUserConsoleAndItsDoorAreOneListener(t *testing.T) {
	x := require.New(t)

	dir := t.TempDir()
	x.NoError(os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><title>roster</title>"), 0o644))

	// The page as a file names it, beside the listener that serves it.
	file := filepath.Join(t.TempDir(), "roster.yaml")
	x.NoError(os.WriteFile(file, []byte("server:\n  console:\n    dir: "+dir+"\n"), 0o600))
	said := loadedFrom(t, cmd.Config{}, file)

	b, ctx := build(t, func(c *cmd.Config) { c.SignIn.Enabled = true })

	// Somebody in contoso, with a password and a role. Their password is what
	// they type into the page; the role is what decides which screens it draws.
	b.mayAnything(b.ContosoUser, b.Contoso)
	res, err := b.Ungated.Credential().Issue(ctx, app.CredentialIssueRequest_builder{
		Holder: app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	secret := res.GetSecret()

	h, err := web.New(config.ServerConfig{Http: config.HttpConfig{AllowWeb: true}}, b.grpc(t))
	x.NoError(err)
	cmd.ConsoleMount(said.Server.Console)(h)

	// `cmd.Arrived` and not a header written by hand: a browser that reaches
	// roster through no proxy says the name in `Host` alone, and Go keeps that
	// one out of `Request.Header` -- so without this the sign-in below has no
	// name to resolve a tenant from. It is the whole of what makes the address
	// bar the thing that decides which tenant.
	srv := httptest.NewServer(cmd.Arrived(h))
	t.Cleanup(srv.Close)

	// And the name this deployment is reached at is one contoso claims, which
	// is what a tenant's `Host` row is for. Without the port: a `Host` row is
	// stored as it is compared, and `front.Hostname` is what takes the port off
	// the name a request arrived with.
	at, _, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	x.NoError(err)
	_, err = b.Ungated.Host().Add(ctx, app.HostAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		Name:   at,
	}.Build())
	x.NoError(err)

	jar, err := cookiejar.New(nil)
	x.NoError(err)
	c := &http.Client{Jar: jar}

	get := func(path string) (int, string) {
		t.Helper()

		res, err := c.Get(srv.URL + path)
		x.NoError(err)
		defer res.Body.Close()
		v, _ := io.ReadAll(res.Body)

		return res.StatusCode, string(v)
	}
	post := func(path, body string) (int, string) {
		t.Helper()

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+path, strings.NewReader(body))
		x.NoError(err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Connect-Protocol-Version", "1")

		res, err := c.Do(req)
		x.NoError(err)
		defer res.Body.Close()
		v, _ := io.ReadAll(res.Body)

		return res.StatusCode, string(v)
	}

	t.Run("the page is at the root, and a route it owns survives a reload", func(t *testing.T) {
		x := require.New(t)

		code, body := get("/")
		x.Equal(http.StatusOK, code)
		x.Contains(body, "<title>roster</title>")

		// The page routes in the browser, so a path it owns is the index rather
		// than a 404 -- which is what a reload on `/people/erin` does.
		code, body = get("/people/erin")
		x.Equal(http.StatusOK, code)
		x.Contains(body, "<title>roster</title>")
	})

	t.Run("and the sign-in is on the same origin, so the cookie reaches it", func(t *testing.T) {
		x := require.New(t)

		code, body := post("/roster.AuthService/SignIn",
			`{"alias":"someone","secret":"`+base64.StdEncoding.EncodeToString([]byte(secret))+`"}`)
		x.Equal(http.StatusOK, code, body)

		cs := jar.Cookies(mustUrl(t, srv.URL))
		x.Len(cs, 1)
		x.NotEmpty(cs[0].Value)

		// A `__Host-` cookie carries no Domain and is sent to one host and no
		// other. A page served anywhere but here would never send this.
		x.True(strings.HasPrefix(cs[0].Name, "__Host-"), "the session is not host-only: %s", cs[0].Name)
	})

	t.Run("and what they are is read from that cookie", func(t *testing.T) {
		x := require.New(t)

		code, body := post("/roster.MeService/Get", `{}`)
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, `"alias":"someone"`)
	})

	// The line #34 draws against the admin console: this page shows one tenant
	// because the caller is narrowed to one, not because the page chose to ask
	// for one. `fabrikam` exists and has people in it, and the same request on
	// `admin.addr` would answer with them.
	t.Run("and the wall is what narrows the page, not the page", func(t *testing.T) {
		x := require.New(t)

		b.holder(t, ctx, b.Fabrikam, "somebody-else")

		code, body := post("/roster.HolderService/List", `{}`)
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, `"alias":"someone"`)
		x.NotContains(body, "somebody-else")
	})

	// #70, over the transcoder, which is the road a browser takes: the session
	// goes from under the cookie, and the cookie the jar held is presented by
	// hand from then on, the way a browser that was not told otherwise would.
	// `TestASessionTheServerHasForgottenIsNobodyAtTheDoor` is the same on the
	// wire a client speaks; what is checked here is the two headers -- one on a
	// refusal -- reaching a browser.
	t.Run("and a session the server has forgotten is nobody at the door, and dropped", func(t *testing.T) {
		x := require.New(t)

		held := jar.Cookies(mustUrl(t, srv.URL))
		x.NotEmpty(held, "nothing was holding a session to forget")
		code, body := post("/roster.AuthService/SignOut", `{}`)
		x.Equal(http.StatusOK, code, body)

		with := func(path string) *http.Response {
			t.Helper()

			req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+path, strings.NewReader(`{}`))
			x.NoError(err)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Connect-Protocol-Version", "1")
			for _, c := range held {
				req.AddCookie(c)
			}

			res, err := http.DefaultClient.Do(req)
			x.NoError(err)
			t.Cleanup(func() { _ = res.Body.Close() })

			return res
		}
		dropped := func(res *http.Response) bool {
			for _, c := range res.Cookies() {
				if c.Name == held[0].Name && c.Value == "" && c.MaxAge < 0 {
					return true
				}
			}

			return false
		}

		res := with("/roster.MeService/Get")
		x.Equal(http.StatusUnauthorized, res.StatusCode, "a dead cookie was served")
		x.True(dropped(res), "the browser was left carrying a key nothing holds: %v", res.Header.Values("Set-Cookie"))

		res = with("/roster.AuthService/Offers")
		x.Equal(http.StatusOK, res.StatusCode, "the page could not learn how to sign in")
		x.True(dropped(res), "the browser was left carrying a key nothing holds: %v", res.Header.Values("Set-Cookie"))
	})
}

// TestAUserConsolePageAsksWhoseStoreItDraws is `AuthService.Which` on the user
// console's listener, asked as somebody who holds no role at all.
//
// The page asks it before it draws anything and again whenever a call of its
// store's is refused, so it needs nothing of a browser with no session --
// nobody is an answer there -- and no binding of one with a session: behind
// one, somebody whose role did not name it would be signed in and drawn a
// sign-in form (`aboutYourself`). And it names the store the session handler
// serves this person's calls for, and no other.
func TestAUserConsolePageAsksWhoseStoreItDraws(t *testing.T) {
	x := require.New(t)

	b, ctx := build(t, func(c *cmd.Config) { c.SignIn.Enabled = true })

	// Somebody in contoso with a password and no binding, which is every
	// account the moment it is made.
	res, err := b.Ungated.Credential().Issue(ctx, app.CredentialIssueRequest_builder{
		Holder: app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	secret := res.GetSecret()

	h, err := web.New(config.ServerConfig{Http: config.HttpConfig{AllowWeb: true}}, b.grpc(t))
	x.NoError(err)
	srv := httptest.NewServer(cmd.Arrived(h))
	t.Cleanup(srv.Close)

	at, _, err := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))
	x.NoError(err)
	_, err = b.Ungated.Host().Add(ctx, app.HostAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		Name:   at,
	}.Build())
	x.NoError(err)

	p := pageAt(t, srv.URL)
	x.Empty(p.which(t), "nobody is signed in, and somebody's store was named")

	code, body := p.call(t, "/roster.AuthService/SignIn", `{"alias":"someone","secret":"`+base64.StdEncoding.EncodeToString([]byte(secret))+`"}`, "")
	x.Equal(http.StatusOK, code, body)

	theirs := p.which(t)
	x.NotEmpty(theirs, "signed in with no role, and no store was named")

	code, body = p.call(t, "/roster.MeService/Get", `{}`, theirs)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"alias":"someone"`)

	code, _ = p.call(t, "/roster.MeService/Get", `{}`, "0123456789abcdef")
	x.Equal(http.StatusUnauthorized, code, "a call made for another store was served as this session")
}

// TestAUserConsoleWithNoDoorIsRefused is the pair of settings that builds a
// deployment nobody wrote down.
//
// `sign_in.enabled` is what puts `AuthService` on this listener. Without it the
// page is served, loads and draws a form that is answered `Unimplemented` by a
// method that is not on the wire -- and there is nothing in that for anybody to
// read, because the page looks served and the deployment looks up.
//
// The same shape as the two refusals above it in `build`: two settings that
// cannot both be meant, and picking one silently is how each of them got
// written.
func TestAUserConsoleWithNoDoorIsRefused(t *testing.T) {
	x := require.New(t)

	_, err := cmd.Build(t.Context(), cmd.Config{
		Db:     config.DbConfig{Driver: "sqlite3", Dsn: "file:refused?mode=memory&cache=shared"},
		Watch:  config.WatchConfig{Broker: config.BrokerMemory},
		Server: cmd.ServerConfig{Console: cmd.ConsoleConfig{Dir: t.TempDir()}},
	})
	x.Error(err)
	x.ErrorContains(err, "server.console.dir")
	x.ErrorContains(err, "sign_in.enabled")
}

// TestTheUserConsoleIsNamedBesideTheListenerThatServesIt: the file named the
// two pages two ways. The admin console's build was `admin.console.dir`, a
// key of the block whose listener serves it; the user console's was
// `user_console.dir`, at the top of the file, though `server.http` serves it
// and nothing else does. It is `server.console.dir` now, and `roster config`
// says it under `server:`. `user_console:` is a key nothing reads, refused at
// start by name as any is, and its variable names no key: no second spelling.
func TestTheUserConsoleIsNamedBesideTheListenerThatServesIt(t *testing.T) {
	read := func(t *testing.T, body string, args ...string) (string, error) {
		t.Helper()
		file := filepath.Join(t.TempDir(), "roster.yaml")
		require.NoError(t, os.WriteFile(file, []byte(body), 0o600))

		var c cmd.Config
		var out strings.Builder
		k := cli.Cmd(&c)
		k.Writer = &out
		err := k.Run(t.Context(), append([]string{"--config", file}, args...))

		return out.String(), err
	}

	t.Run("server.console.dir is read, and said under server", func(t *testing.T) {
		x := require.New(t)
		out, err := read(t, "server:\n  console:\n    dir: /srv/user\n", "config")
		x.NoError(err, "server.console.dir is not read")
		x.Regexp(`(?m)^server:\n(  .*\n)*  console:\n    dir: /srv/user\b`, out)
		x.NotContains(out, "user_console")
	})

	t.Run("user_console is refused by name", func(t *testing.T) {
		_, err := read(t, "user_console:\n  dir: /srv/user\n", "config")
		require.Error(t, err, "a key nothing reads was taken")
		require.Contains(t, err.Error(), "user_console")
	})

	t.Run("the variable is the key's", func(t *testing.T) {
		x := require.New(t)
		out, err := read(t, "", "config", "env")
		x.NoError(err)
		said := strings.Fields(out)
		x.Contains(said, "ROSTER_SERVER_CONSOLE_DIR", "the key has no variable")
		x.NotContains(said, "ROSTER_USER_CONSOLE_DIR", "the old spelling is still a key")
	})
}
