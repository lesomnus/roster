package doorbrowser_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdtest"
	"github.com/lesomnus/roster/internal/doorbrowser"
	"github.com/lesomnus/roster/internal/doorbrowser/config"
)

func TestSessionPoliciesAreExplicitAndUnambiguous(t *testing.T) {
	d := deploy(t)
	x := require.New(t)
	var none doorbrowser.Secret
	x.Equal(15*time.Minute, doorbrowser.SessionConfig{}.Life())
	one := d.site
	x.NoError(config.Check([]doorbrowser.SiteConfig{one}, none))
	for _, invalid := range []string{"https://Reports.example.test", origin + ":443", "http://localhost:80", origin + ":08443"} {
		trial := one
		trial.Origin = invalid
		x.ErrorContains(config.Check([]doorbrowser.SiteConfig{trial}, none), "origin")
	}
	two := one
	two.ID, two.Origin = "statements", origin+":8443"
	x.NoError(config.Check([]doorbrowser.SiteConfig{two}, none))
	x.ErrorContains(config.Check([]doorbrowser.SiteConfig{one, two}, none), "origin")
	two.Origin = "https://statements.example.test"
	x.ErrorContains(config.Check([]doorbrowser.SiteConfig{one, two}, none), "seal")
	two.ID = one.ID
	x.ErrorContains(config.Check([]doorbrowser.SiteConfig{one, two}, none), "id")
	for _, tc := range []struct {
		s     doorbrowser.SessionConfig
		field string
	}{
		{doorbrowser.SessionConfig{}, "seal"},
		{doorbrowser.SessionConfig{Store: "unknown"}, "store"},
		{doorbrowser.SessionConfig{Lifetime: -time.Minute}, "lifetime"},
		{doorbrowser.SessionConfig{Idle: time.Minute}, "idle"},
		{doorbrowser.SessionConfig{Store: "postgres", Idle: time.Hour}, "idle"},
		{doorbrowser.SessionConfig{Store: "postgres", Seal: one.Session.Seal}, "seal"},
		{doorbrowser.SessionConfig{Store: "postgres"}, "door.browser.postgres"},
	} {
		one.Session = tc.s
		x.ErrorContains(config.Check([]doorbrowser.SiteConfig{one}, none), tc.field)
	}
}

func TestOnlyBrowserNavigationOnTheConfiguredOriginStartsLogin(t *testing.T) {
	a := deploy(t).open(t)
	for _, tc := range []struct {
		name, value string
		status      int
	}{
		{"X-Forwarded-Proto", "http", 400},
		{"X-Forwarded-Host", host + ":8443", 400},
		{"X-Forwarded-Uri", "/%2felsewhere", 400},
		{"X-Forwarded-Uri", "/%5celsewhere", 400},
		{"X-Forwarded-Method", "POST", 401},
		{"Sec-Fetch-Mode", "cors", 401},
	} {
		r := forward(host)
		r.Header.Set(tc.name, tc.value)
		w := serve(a.private, r)
		require.Equal(t, tc.status, w.Code, tc.name)
		require.Empty(t, w.Header().Get("Location"))
	}
	r := forward(host)
	r.Header.Add("X-Forwarded-Uri", "/second")
	require.Equal(t, 400, serve(a.private, r).Code)
	for _, target := range []string{origin + "/", "https://unknown.test/oidc/login"} {
		require.Equal(t, 404, serve(a.public, httptest.NewRequest("GET", target, nil)).Code)
	}
	r = httptest.NewRequest("POST", origin+"/oidc/logout", nil)
	r.Header.Set("Origin", "https://elsewhere.test")
	require.Equal(t, 403, serve(a.public, r).Code)
}

func TestExpiredPollingGetsNoRedirect(t *testing.T) {
	d := deploy(t)
	d.site.Session.Lifetime = time.Nanosecond
	a := d.open(t)
	c := finish(t, a, d.begin(t, a, host))
	w := poll(a, host, c)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Empty(t, w.Header().Get("Location"))
}

func TestAnUnavailableStoreCannotConfirmASessionOrLogout(t *testing.T) {
	if os.Getenv(pdtest.Postgres) == "" {
		t.Skip("needs PostgreSQL")
	}
	_, dsn := pdtest.DB(t)
	d := deploy(t)
	d.site.Session = doorbrowser.SessionConfig{Store: "postgres"}
	d.postgres = secret(t, dsn)
	a, b := d.open(t), d.open(t)
	c := finish(t, a, d.begin(t, a, host))
	r := httptest.NewRequest("POST", origin+"/oidc/logout", nil)
	r.Header.Set("Origin", origin)
	r.AddCookie(c)
	twice := r.Clone(t.Context())
	twice.AddCookie(c)
	require.Equal(t, 400, serve(a.public, twice).Code)
	require.NoError(t, a.public.Close())
	require.Equal(t, 503, poll(a, host, c).Code)
	w := serve(a.public, r)
	require.Equal(t, 503, w.Code)
	require.Empty(t, w.Result().Cookies())
	require.Equal(t, 200, poll(b, host, c).Code)
	logout(t, b, host, c)
	require.Equal(t, 401, poll(b, host, c).Code)
}

func TestTheDoorStopsBeforeRedirectingWithAnOversizedCookie(t *testing.T) {
	d := deploy(t)
	d.issuer.Claims(map[string]any{"extra": strings.Repeat("a", 3600)})
	a := d.open(t)
	w := serve(a.public, d.begin(t, a, host))
	require.Equal(t, 503, w.Code)
	require.Empty(t, w.Header().Get("Location"))
	for _, c := range w.Result().Cookies() {
		require.Empty(t, c.Value)
	}
}
