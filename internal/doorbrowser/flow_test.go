package doorbrowser_test

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
	"github.com/lesomnus/roster/internal/doorbrowser"
)

const (
	host   = "reports.example.test"
	origin = "https://" + host
	next   = "/monthly?cost=12%2B34&year=2026"
	kim    = "01020304-0506-0708-090a-0b0c0d0e0f10"
)

func secret(t *testing.T, value string) doorbrowser.Secret {
	t.Helper()
	var s doorbrowser.Secret
	require.NoError(t, s.UnmarshalText([]byte(value)))
	return s
}

func seal(t *testing.T, b string) doorbrowser.Secret {
	return secret(t, base64.StdEncoding.EncodeToString([]byte(strings.Repeat(b, 32))))
}

// Each replica has its own account checks, discovery cache and sessions.
// They share the issuer, the Roster endpoint and any configured database.
type deployment struct {
	issuer      *oidctest.Issuer
	roster      string
	site        doorbrowser.SiteConfig
	postgres    doorbrowser.Secret
	standing    atomic.Int32
	invalidated atomic.Int64
	services    []door.Service
	allowed     atomic.Bool
}

func deploy(t *testing.T) *deployment {
	is := oidctest.New(t)
	is.SignInAs(kim)
	is.Register(oidctest.Client{Id: "reports", Secret: "confidential", Redirects: []string{origin + "/oidc/callback"}})
	d := &deployment{issuer: is, site: doorbrowser.SiteConfig{
		ID: "reports", Origin: origin, Issuer: is.URL, ClientID: "reports", ClientSecret: secret(t, "confidential"),
		Session: doorbrowser.SessionConfig{Lifetime: 5 * time.Minute, Seal: []doorbrowser.Secret{seal(t, "a")}},
	}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /roster.HolderService/Get", func(w http.ResponseWriter, r *http.Request) {
		switch d.standing.Load() {
		case 403:
			fmt.Fprint(w, `{"dateDisabled":"2026-01-01T00:00:00Z"}`)
		case 503:
			http.Error(w, "unavailable", 503)
		default:
			if stamp := d.invalidated.Load(); stamp != 0 {
				fmt.Fprintf(w, `{"tenant":{"id":"AQIDBAUGBwgJCgsMDQ4PEQ=="},"dateInvalidated":%q}`, time.Unix(stamp, 0).UTC().Format(time.RFC3339))
				return
			}
			fmt.Fprint(w, `{"tenant":{"id":"AQIDBAUGBwgJCgsMDQ4PEQ=="}}`)
		}
	})
	mux.HandleFunc("POST /roster.HolderService/Reaches", func(w http.ResponseWriter, r *http.Request) {
		if d.allowed.Load() {
			fmt.Fprint(w, `{"everywhere":["/door.Reports/Enter"]}`)
			return
		}
		fmt.Fprint(w, `{"everywhere":[]}`)
	})
	mux.HandleFunc("POST /payday.TokenService/Introspect", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"id":"AQIDBAUGBwgJCgsMDQ4PEA==","grant":{"anyTenant":true,"anySet":true},"scope":%q,"dateExpired":"2999-01-01T00:00:00Z"}`, host)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	d.roster = srv.URL
	return d
}

type replica struct {
	public  *doorbrowser.Service
	private *door.Door
}

func (d *deployment) open(t *testing.T, others ...doorbrowser.SiteConfig) replica {
	t.Helper()
	keys, err := bearer.New(bearer.Config{At: d.roster, Key: "rk_door", Tenant: "acme"})
	require.NoError(t, err)
	s, err := doorbrowser.Open(t.Context(), append([]doorbrowser.SiteConfig{d.site}, others...), d.postgres, keys)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })
	p, err := door.New(door.Config{Keys: keys, App: "door", Account: "https://account.example.test", Browser: door.Browser{Sites: s.Sites}, Services: d.services})
	require.NoError(t, err)
	return replica{public: s, private: p}
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func forward(site string) *http.Request {
	r := httptest.NewRequest("GET", "http://door.internal/", nil)
	r.Header.Set("X-Forwarded-Host", site)
	r.Header.Set("X-Forwarded-Method", "GET")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Uri", next)
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("Accept", "text/html")
	return r
}

// The real issuer round trip stops before the callback so a different
// replica can receive it. Only the loopback issuer is contacted over HTTP.
func (d *deployment) begin(t *testing.T, a replica, site string) *http.Request {
	t.Helper()
	x := require.New(t)
	start := serve(a.private, forward(site))
	x.Equal(http.StatusFound, start.Code)
	to, err := url.Parse(start.Header().Get("Location"))
	x.NoError(err)
	x.Equal("https://"+site+"/oidc/login", to.Scheme+"://"+to.Host+to.Path)
	x.Equal(next, to.Query().Get("next"))
	login := serve(a.public, httptest.NewRequest("GET", to.String(), nil))
	x.Equal(302, login.Code)
	authorize := login.Header().Get("Location")
	x.True(strings.HasPrefix(authorize, d.issuer.URL+"/"))
	c := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := c.Get(authorize)
	x.NoError(err)
	res.Body.Close()
	x.Equal(302, res.StatusCode)
	callback := httptest.NewRequest("GET", res.Header.Get("Location"), nil)
	x.Equal(site, callback.Host)
	x.Equal("/oidc/callback", callback.URL.Path)
	for _, cookie := range login.Result().Cookies() {
		callback.AddCookie(cookie)
	}
	return callback
}

func finish(t *testing.T, b replica, r *http.Request) *http.Cookie {
	t.Helper()
	x := require.New(t)
	w := serve(b.public, r)
	x.Equal(303, w.Code, w.Body.String())
	x.Equal(next, w.Header().Get("Location"))
	for _, c := range w.Result().Cookies() {
		if c.MaxAge >= 0 && c.Value != "" {
			x.True(c.Secure && c.HttpOnly)
			x.Empty(c.Domain)
			x.Equal("/", c.Path)
			return c
		}
	}
	t.Fatal("no site session was issued")
	return nil
}

func poll(p replica, site string, c *http.Cookie) *httptest.ResponseRecorder {
	r := forward(site)
	r.Header.Set("Sec-Fetch-Mode", "cors")
	r.Header.Set("Accept", "application/json")
	r.AddCookie(c)
	r.AddCookie(&http.Cookie{Name: "theme", Value: "dark"})
	return serve(p.private, r)
}

func logout(t *testing.T, p replica, site string, c *http.Cookie) {
	t.Helper()
	origin := "https://" + site
	r := httptest.NewRequest("POST", origin+"/oidc/logout", nil)
	r.Header.Set("Origin", origin)
	r.AddCookie(c)
	w := serve(p.public, r)
	require.Equal(t, 204, w.Code)
	for _, cleared := range w.Result().Cookies() {
		if cleared.Name == c.Name && cleared.MaxAge < 0 {
			return
		}
	}
	t.Fatal("logout did not clear this site's session")
}

func TestDoorExplainsAnOversizedReturnAddress(t *testing.T) {
	for _, store := range []string{"cookie", "postgres"} {
		t.Run(store, func(t *testing.T) {
			if store == "postgres" && os.Getenv(pdtest.Postgres) == "" {
				t.Skip("needs PostgreSQL")
			}
			d := deploy(t)
			if store == "postgres" {
				_, dsn := pdtest.DB(t)
				d.postgres = secret(t, dsn)
				d.site.Session = doorbrowser.SessionConfig{Store: store}
			}
			a := d.open(t)
			long := "/reports?filter=" + strings.Repeat("x", 3000)
			r := httptest.NewRequest("GET", origin+"/oidc/login?next="+url.QueryEscape(long), nil)
			w := serve(a.public, r)
			x := require.New(t)
			x.Equal(http.StatusRequestURITooLong, w.Code)
			x.Empty(w.Header().Values("Set-Cookie"))
			x.Empty(w.Header().Get("Location"))
			x.Contains(w.Body.String(), "shorter")
			x.NotContains(w.Body.String(), "filter=")
			x.NotNil(finish(t, a, d.begin(t, a, host)))
		})
	}
}

func TestTheDoorCompletesLoginOnAnotherReplica(t *testing.T) {
	x := require.New(t)
	d := deploy(t)
	a, b := d.open(t), d.open(t)
	c := finish(t, b, d.begin(t, a, host))
	x.Positive(d.issuer.KeyFetches())
	asked := d.issuer.Authorizations()
	x.Len(asked, 1)
	x.Equal("S256", asked[0].Get("code_challenge_method"))
	x.NotEmpty(asked[0].Get("code_challenge"))
	x.NotEmpty(asked[0].Get("nonce"))
	x.NotEmpty(asked[0].Get("state"))
	byCookie := poll(a, host, c)
	x.Equal(200, byCookie.Code)
	x.Equal("theme=dark", byCookie.Header().Get("Cookie"))
	x.Equal(kim, byCookie.Header().Get("X-Auth-Request-User"))
	r := forward(host)
	r.Header.Set("Authorization", "Bearer rt_kim")
	byKey := serve(b.private, r)
	x.Equal(200, byKey.Code)
	x.Equal(kim, byKey.Header().Get("X-Auth-Request-User"))
	x.Empty(byKey.Header().Get("Authorization"))

	// The previous seal stays readable during rotation. Logout only clears
	// this browser's copy. Retiring the previous seal ends all copies.
	d.site.Session.Seal = []doorbrowser.Secret{seal(t, "b"), seal(t, "a")}
	rotating := d.open(t)
	fresh := finish(t, rotating, d.begin(t, rotating, host))
	x.Equal(200, poll(rotating, host, c).Code)
	logout(t, rotating, host, c)
	x.Equal(200, poll(a, host, c).Code)
	d.site.Session.Seal = d.site.Session.Seal[:1]
	after := d.open(t)
	x.Equal(200, poll(after, host, fresh).Code)
	refused := poll(after, host, c)
	x.Equal(401, refused.Code)
	x.Empty(refused.Header().Get("Location"))
}

// One site cookie can identify a holder at two paths. Grant changes
// reach the service check even while the original session remains valid.
func TestDoorChecksServiceEntryDuringAnExistingLogin(t *testing.T) {
	d := deploy(t)
	d.services = []door.Service{
		{ID: "reports", Hosts: []string{host}, Permission: "/door.Reports/Enter"},
		{ID: "admin", Hosts: []string{host}, Path: "/admin", Permission: "/door.Admin/Enter"},
	}
	d.allowed.Store(true)
	a, b := d.open(t), d.open(t)
	cookie := finish(t, b, d.begin(t, a, host))
	require.Equal(t, http.StatusOK, poll(a, host, cookie).Code)
	r := forward(host)
	r.AddCookie(cookie)
	r.Header.Set("X-Forwarded-Uri", "/admin/users")
	denied := serve(a.private, r)
	require.Equal(t, http.StatusForbidden, denied.Code)
	require.Empty(t, denied.Header().Get("Location"))
	d.allowed.Store(false)
	require.Equal(t, http.StatusForbidden, poll(a, host, cookie).Code)
	require.Equal(t, http.StatusForbidden, poll(b, host, cookie).Code)
	d.allowed.Store(true)
	require.Equal(t, http.StatusOK, poll(b, host, cookie).Code)
}

func TestARefusedFlowCannotMintADoorSession(t *testing.T) {
	d := deploy(t)
	a := d.open(t)
	for _, path := range []string{"https://elsewhere.test/", "//elsewhere.test/", "/\\elsewhere.test/"} {
		r := httptest.NewRequest("GET", origin+"/oidc/login?next="+url.QueryEscape(path), nil)
		require.Equal(t, 400, serve(a.public, r).Code, path)
	}
	for _, issued := range []time.Time{{}, time.Now().Add(time.Hour)} {
		d.issuer.Claims(map[string]any{"iat": issued.Unix()})
		w := serve(a.public, d.begin(t, a, host))
		require.Equal(t, http.StatusBadRequest, w.Code, issued)
	}
	d.issuer.Claims(nil)
	for name, f := range map[string]oidctest.Fault{
		"state":    0,
		"nonce":    oidctest.WrongNonce,
		"issuer":   oidctest.WrongIssuer,
		"audience": oidctest.WrongAudience,
	} {
		t.Run(name, func(t *testing.T) {
			r := d.begin(t, a, host)
			before := len(d.issuer.TokenRequests())
			if f == 0 {
				q := r.URL.Query()
				q.Set("state", "another-flow")
				r.URL.RawQuery = q.Encode()
			} else {
				d.issuer.Fault(f)
				defer d.issuer.Clear()
			}
			w := serve(a.public, r)
			require.Equal(t, 400, w.Code)
			for _, c := range w.Result().Cookies() {
				require.Negative(t, c.MaxAge)
			}
			if f == 0 {
				require.Len(t, d.issuer.TokenRequests(), before)
			} else {
				require.Len(t, d.issuer.TokenRequests(), before+1)
			}
		})
	}
}

func TestTheDoorChecksStandingAtSignInAndAgainOnUse(t *testing.T) {
	d := deploy(t)
	a := d.open(t)
	c := finish(t, a, d.begin(t, a, host))
	for _, status := range []int{403, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			d.standing.Store(int32(status))
			// A fresh replica has no cached answer about this account.
			b := d.open(t)
			require.Equal(t, status, poll(b, host, c).Code)
			w := serve(b.public, d.begin(t, a, host))
			require.Equal(t, status, w.Code)
			for _, ck := range w.Result().Cookies() {
				require.Negative(t, ck.MaxAge)
			}
		})
	}
}

func TestDoorPostgresLogoutOnlyEndsTheStoredSitesSessionAcrossReplicas(t *testing.T) {
	if os.Getenv(pdtest.Postgres) == "" {
		t.Skip("needs PostgreSQL")
	}
	_, dsn := pdtest.DB(t)
	d := deploy(t)
	d.postgres = secret(t, dsn)
	const payroll = "payroll.example.test"
	pay := doorbrowser.SiteConfig{
		ID: "payroll", Origin: "https://" + payroll, Issuer: d.issuer.URL,
		ClientID: "payroll", ClientSecret: secret(t, "other-client"),
		Session: doorbrowser.SessionConfig{Store: "postgres", Lifetime: time.Hour, Idle: time.Minute},
	}
	d.issuer.Register(oidctest.Client{Id: "payroll", Secret: "other-client", Redirects: []string{"https://payroll.example.test/oidc/callback"}})
	a, b := d.open(t, pay), d.open(t, pay)
	sealed := finish(t, b, d.begin(t, a, host))
	stored := finish(t, b, d.begin(t, a, payroll))
	x := require.New(t)
	x.Equal(200, poll(a, payroll, stored).Code)
	x.Equal(401, poll(a, payroll, sealed).Code)
	x.Equal(401, poll(a, host, stored).Code)
	// Only a completed sign-in replaces the previous session.
	invalid := d.begin(t, a, payroll)
	invalid.AddCookie(stored)
	invalid.URL.RawQuery = "code=invalid&state=invalid"
	x.Equal(400, serve(b.public, invalid).Code)
	x.Equal(200, poll(a, payroll, stored).Code)
	replace := d.begin(t, a, payroll)
	replace.AddCookie(stored)
	replacement := finish(t, b, replace)
	x.Equal(401, poll(a, payroll, stored).Code)
	x.Equal(200, poll(a, payroll, replacement).Code)
	logout(t, a, payroll, replacement)
	x.Equal(401, poll(b, payroll, replacement).Code)
	x.Equal(200, poll(b, host, sealed).Code)
}
