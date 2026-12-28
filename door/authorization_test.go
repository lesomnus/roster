package door_test

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/door"
)

func atWiki(headers ...string) *http.Request {
	return ask(site, "GET", append([]string{
		"X-Forwarded-Proto", "https", "X-Forwarded-Uri", "/private?ticket=private-query",
	}, headers...)...)
}

func restrictWiki(c *door.Config) {
	c.Services = []door.Service{{ID: "wiki", Hosts: []string{site}, Permission: "/door.Wiki/Enter"}}
}

func TestTheSameGrantProtectsBothBrowserModes(t *testing.T) {
	for _, mode := range []string{"proxy", "built-in"} {
		t.Run(mode, func(t *testing.T) {
			x := require.New(t)
			proxy, last := signInProxy(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Auth-Request-User", kim)
				w.Header().Set("X-Auth-Request-Groups", "something-private")
				w.Header().Set("Set-Cookie", "refresh=private-refresh")
				w.Header().Set("Authorization", "Bearer proxy-secret")
				w.WriteHeader(202)
			})
			grant := `{"everywhere":["/door.Wiki/Enter"]}`
			checks := 0
			d := stand(t, nil, restrictWiki, browser(proxy.URL, "https://auth.test/?rd={url}"), func(c *door.Config) {
				c.Keys = reading(t, func(r *http.Request) (*http.Response, error) {
					checks++
					x.Equal("/roster.HolderService/Reaches", r.URL.Path)
					if grant == "" {
						return nil, errors.New("private-grant-error")
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(grant))}, nil
				})
				if mode == "built-in" {
					c.Browser.Sites = map[string]door.Site{site: localSite(func(http.ResponseWriter, *http.Request) (string, bool) { return kim, true })}
				}
			})
			req := func() *http.Request {
				return atWiki("Cookie", "session=private-cookie", "Authorization", "Bearer private-app-token", "X-Auth-Request-User", "from-client")
			}
			yes := answer(d, req())
			x.Equal(200, yes.Code)
			x.Equal(kim, yes.Header().Get("X-Auth-Request-User"))
			x.Empty(yes.Header().Get("X-Auth-Request-Groups"))
			x.Equal("Bearer private-app-token", yes.Header().Get("Authorization"))
			if mode == "proxy" {
				x.Equal("refresh=private-refresh", yes.Header().Get("Set-Cookie"))
				x.Equal("session=private-cookie", last.Load().Header.Get("Cookie"))
				x.Empty(last.Load().Header.Get("X-Auth-Request-User"))
				x.Empty(last.Load().Header.Get("Authorization"))
			} else {
				x.Nil(last.Load())
			}
			for _, tc := range []struct {
				answer string
				status int
			}{
				{`{"everywhere":[]}`, 403},
				{"", 503},
			} {
				grant = tc.answer
				no := answer(d, req())
				x.Equal(tc.status, no.Code)
				for _, name := range []string{"Authorization", "Set-Cookie", "Cookie", "Location", "X-Auth-Request-User"} {
					x.Empty(no.Header().Get(name))
				}
				x.NotContains(no.Body.String(), "private-")
			}
			x.Equal(3, checks)
			x.Contains(d.log.String(), "service=wiki")
			x.Contains(d.log.String(), "status=403")
			x.Contains(d.log.String(), "status=503")
			x.NotContains(d.log.String(), "private-")
		})
	}
}

func TestARestrictedDoorRequiresOneTrustedSubject(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		sub    []string
		want   int
	}{
		{"absent", 200, nil, 503},
		{"ambiguous", 200, []string{kim, kim}, 503},
		{"alias", 200, []string{"kim"}, 503},
		{"denied", 403, []string{kim}, 403},
		{"unavailable", 500, []string{kim}, 503},
		{"redirect", 302, nil, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			proxy, _ := signInProxy(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header()["X-Auth-Request-User"] = tc.sub
				w.Header().Set("Location", "https://elsewhere.test")
				w.Header().Set("Set-Cookie", "private-refresh")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, "private-body")
			})
			d := stand(t, nil, restrictWiki, browser(proxy.URL, "https://auth.test/?rd={url}"))
			res := answer(d, atWiki("Accept", "text/html", "X-Auth-Request-User", kim))
			x.Equal(tc.want, res.Code)
			x.Empty(res.Header().Get("X-Auth-Request-User"))
			x.Empty(res.Header().Get("Location"))
			x.Empty(res.Header().Get("Set-Cookie"))
			x.NotContains(res.Body.String(), "private-")
			x.Zero(d.asked.Load())
		})
	}
}

func TestOnlyNavigationStartsADelegatedLoginAtARestrictedDoor(t *testing.T) {
	x := require.New(t)
	auth, last := signInProxy(t, status(401))
	d := stand(t, nil, restrictWiki, browser(auth.URL, "https://auth.test/login?rd={url}"))
	refused(t, answer(d, atWiki()), 401, site)
	x.Nil(last.Load())
	r := atWiki("Sec-Fetch-Mode", "navigate", "Accept", "text/html")
	w := answer(d, r)
	x.Equal(302, w.Code)
	x.Contains(w.Header().Get("Location"), "https://auth.test/login?rd=")
	r.Header.Set("Sec-Fetch-Mode", "cors")
	no := answer(d, r)
	x.Equal(401, no.Code)
	x.Empty(no.Header().Get("Location"))
	r.Header.Set("Sec-Fetch-Mode", "navigate")
	r.Header.Set("X-Forwarded-Method", "POST")
	x.Equal(401, answer(d, r).Code)
}

func TestServicePolicyKeepsTheKeyBoundToItsRequest(t *testing.T) {
	x := require.New(t)
	proxy, last := signInProxy(t, status(200))
	d := stand(t, map[string]string{"rt_private-key": site + " read-only", "rt_other": "other.example.com"}, restrictWiki, browser(proxy.URL, "https://auth.test/?rd={url}"))
	for _, tc := range []struct {
		token, method string
		want          int
	}{
		{"rt_private-key", "POST", 403}, {"rt_other", "GET", 403},
		{"rt_unknown", "GET", 401}, {"rt_endless", "GET", 401}, {"rk_credentials", "GET", 401}, {"rd_delegation", "GET", 401},
	} {
		r := atWiki("Authorization", "Bearer "+tc.token, "Cookie", "session=private-cookie")
		r.Header.Set("X-Forwarded-Method", tc.method)
		w := answer(d, r)
		x.Equal(tc.want, w.Code)
		x.Empty(w.Header().Get("Location"))
	}
	x.Nil(last.Load())
	x.NotContains(d.log.String(), "private-")
}
