package door_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/door"
)

type localSite func(http.ResponseWriter, *http.Request) (string, bool)

func (f localSite) Authenticate(w http.ResponseWriter, r *http.Request) (string, bool) {
	return f(w, r)
}

func (f localSite) AppCookies(h http.Header) []string {
	var app []string
	for _, line := range h.Values("Cookie") {
		if strings.HasPrefix(line, "app=") {
			app = append(app, line)
		}
	}
	return app
}

func TestTheSiteAndTheKeyNameTheSameHolder(t *testing.T) {
	x := require.New(t)
	auth, last := signInProxy(t, status(http.StatusAccepted))
	calls := 0
	sites := map[string]door.Site{
		site: localSite(func(w http.ResponseWriter, r *http.Request) (string, bool) {
			calls++
			x.Equal("session=secret", r.Header.Get("Cookie"))
			return kim, true
		}),
	}
	d := stand(t, map[string]string{"rt_good": site}, browser(auth.URL, ""), func(c *door.Config) {
		c.Headers = map[string]door.Says{"X-Person": door.Identifier}
		c.Browser.Sites = sites
	})
	delete(sites, site) // The deployment handed the door a snapshot.
	for _, own := range []string{"", "Bearer rt_good", "Bearer app_token", "Digest realm=app, qop=auth"} {
		r := ask("Wiki.Example.COM:8443", "GET", "Cookie", "session=secret", "Cookie", "app=ours", "X-Person", "forged")
		want := http.Header{"X-Person": {kim}, "Cache-Control": {"no-store"}, "Cookie": {"app=ours"}}
		if own != "" {
			r.Header.Set("Authorization", own)
			if own != "Bearer rt_good" {
				want.Set("Authorization", own)
			}
		}
		w := answer(d, r)
		x.Equal(http.StatusOK, w.Code)
		x.Equal(want, w.Header())
	}
	x.Equal(3, calls, "a key takes precedence over a cookie")
	x.Nil(last.Load())

	// Without a key or browser headers a script still gets sign-in instructions.
	refused(t, answer(d, ask(site, "GET", "Accept", "*/*")), http.StatusUnauthorized, site)
	x.Equal(3, calls)
	x.Nil(last.Load())

	// The neighbouring host still uses the sign-in proxy.
	w := answer(d, ask("other.example.com", "GET", "Cookie", "s=other"))
	x.Equal(http.StatusAccepted, w.Code)
	x.Equal("s=other", last.Load().Header.Get("Cookie"))
	x.Equal(3, calls)
}

func TestARefusedKeyCannotBecomeASession(t *testing.T) {
	auth, last := signInProxy(t, status(http.StatusOK))
	d := stand(t, map[string]string{"rt_read": site + " read-only", "rt_elsewhere": "elsewhere.test"}, browser(auth.URL, ""), func(c *door.Config) {
		c.Browser.Sites = map[string]door.Site{site: localSite(func(http.ResponseWriter, *http.Request) (string, bool) {
			t.Fatal("asked the site about the cookie beside a refused key")
			return "", false
		})}
	})
	for _, tc := range []struct {
		fields []string
		status int
	}{
		{[]string{"Bearer rt_read"}, 403},
		{[]string{"Bearer rt_elsewhere"}, 403},
		{[]string{"Bearer rt_unknown"}, 401},
		{[]string{"Bearer rk_secret"}, 401},
		{[]string{"Token rd_secret"}, 401},
		{[]string{"rt_read"}, 401},
		{[]string{"Bearer rt_read", "Bearer app"}, 401},
		{[]string{"Bearer app,rt_read"}, 401},
	} {
		r := ask(site, "POST", "Cookie", "session=secret")
		r.Header["Authorization"] = tc.fields
		w := answer(d, r)
		refused(t, w, tc.status, site)
		require.Empty(t, w.Header().Values("Authorization"))
		require.Empty(t, w.Header().Values("Cookie"))
	}
	require.Nil(t, last.Load())
}

func TestARefusedSessionCannotFallThroughToTheProxy(t *testing.T) {
	auth, last := signInProxy(t, status(http.StatusOK))
	for _, code := range []int{302, 401, 403, 503} {
		d := stand(t, nil, browser(auth.URL, "https://example.com/login"), func(c *door.Config) {
			c.Browser.Sites = map[string]door.Site{site: localSite(func(w http.ResponseWriter, r *http.Request) (string, bool) {
				w.WriteHeader(code)
				return "", false
			})}
		})
		w := answer(d, ask(site, "GET", "Cookie", "session=old", "Authorization", "Bearer app"))
		require.Equal(t, code, w.Code)
		require.Empty(t, w.Header())
	}
	require.Nil(t, last.Load())
}

func TestASiteCannotAdmitAnUnnamedHolder(t *testing.T) {
	d := stand(t, nil, func(c *door.Config) {
		c.Browser.Sites = map[string]door.Site{site: localSite(func(http.ResponseWriter, *http.Request) (string, bool) {
			return "", true
		})}
	})
	w := answer(d, ask(site, "GET", "Cookie", "app=ours", "Authorization", "Bearer app"))
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.Empty(t, w.Header().Values("Authorization"))
	require.Empty(t, w.Header().Values("Cookie"))
	require.Empty(t, w.Header().Values("X-Auth-Request-User"))
}
