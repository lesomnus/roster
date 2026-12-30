package door_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
)

// What is here is this package's half, with a roster that is a function, as
// `bearer`'s tests have it. That a key of roster's passes, and that what the
// refusal writes is what the account front door takes, is
// `rostertest/door_test.go`, against both.

const (
	kim  = "01020304-0506-0708-090a-0b0c0d0e0f10"
	site = "wiki.example.com"
)

var now = time.Date(2026, 12, 25, 9, 30, 15, 999, time.FixedZone("", 9*60*60))

// tripper is a transport that is a function.
type tripper func(*http.Request) (*http.Response, error)

func (f tripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// rig is a door, the roster it asks and what it logged.
type rig struct {
	*door.Door
	asked atomic.Int32 // how often roster was
	log   bytes.Buffer
}

// stand is a door whose roster knows each key of `scopes` as kim's, by its
// scope and with an end, and `rt_endless`, which has none.
func stand(t *testing.T, scopes map[string]string, with ...func(*door.Config)) *rig {
	t.Helper()
	v := &rig{}
	keys := reading(t, func(r *http.Request) (*http.Response, error) {
		v.asked.Add(1)
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		var in struct{ Token string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		status, say := http.StatusOK, `{"everywhere":[]}`
		if strings.HasSuffix(r.URL.Path, "/Introspect") {
			scope, ok := scopes[in.Token]
			ends := `,"dateExpired":"2999-01-01T00:00:00Z"`
			if in.Token == "rt_endless" {
				scope, ok, ends = site, true, ""
			}
			say = fmt.Sprintf(`{"id":"AQIDBAUGBwgJCgsMDQ4PEA==","grant":{"anyTenant":true,"anySet":true},"scope":%q%s}`, scope, ends)
			if !ok {
				status, say = http.StatusNotFound, `{"code":"not_found","message":"no such token"}`
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(say)), Request: r}, nil
	})
	c := door.Config{
		Keys: keys, App: "door", Account: "https://account.example.com/",
		Now: func() time.Time { return now }, Log: slog.New(slog.NewTextHandler(&v.log, nil)),
	}
	for _, f := range with {
		f(&c)
	}
	d, err := door.New(c)
	require.NoError(t, err)
	v.Door = d

	return v
}

func reading(t *testing.T, by tripper) *bearer.Callers {
	t.Helper()
	keys, err := bearer.New(bearer.Config{At: "http://roster.test", Key: "rk_door", Tenant: "acme", Http: &http.Client{Transport: by}})
	require.NoError(t, err)

	return keys
}

// ask is a forward-auth's request about `method` at `host`, with headers
// beside, as name and value in turn.
func ask(host, method string, headers ...string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "http://door.internal/whatever", nil)
	r.Header.Set("X-Forwarded-Host", host)
	r.Header.Set("X-Forwarded-Method", method)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Add(headers[i], headers[i+1])
	}

	return r
}

func answer(d http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	d.ServeHTTP(w, r)

	return w
}

type refusal struct {
	Error  string
	Reason string
	Help   string
	SignIn struct {
		Begin struct {
			Method, Url string
			Json        struct {
				Name        string
				App         string
				Scope       string
				DateExpired string `json:"date_expired"`
			}
		}
		Show string
		Poll struct {
			Method, Url string
			Json        map[string]string
		}
		Send string
	} `json:"sign_in"`
}

// refused holds an answer to being a refusal with the steps for `host`, and
// answers why.
func refused(t *testing.T, w *httptest.ResponseRecorder, status int, host string) string {
	t.Helper()
	x := require.New(t)
	x.Equal(status, w.Code, w.Body)
	x.Equal("application/json", w.Header().Get("Content-Type"))
	x.Equal("no-store", w.Header().Get("Cache-Control"))
	x.Empty(w.Header().Get("X-Auth-Request-User"))
	var v refusal
	x.NoError(json.Unmarshal(w.Body.Bytes(), &v))
	x.Equal(host+" read-only", v.SignIn.Begin.Json.Scope)
	if status == http.StatusUnauthorized {
		x.Equal("unauthorized", v.Error)
		x.Equal("Bearer", w.Header().Get("WWW-Authenticate"))
	} else {
		x.Equal("forbidden", v.Error)
		x.Empty(w.Header().Get("WWW-Authenticate"))
	}

	return v.Reason
}

// signInProxy is the forward-auth that was there before, and the last request
// it was asked with, nil for never.
func signInProxy(t *testing.T, h http.HandlerFunc) (*httptest.Server, *atomic.Pointer[http.Request]) {
	t.Helper()
	var last atomic.Pointer[http.Request]
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		last.Store(r)
		h(w, r)
	}))
	t.Cleanup(s.Close)

	return s, &last
}

func status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

func browser(auth, signIn string) func(*door.Config) {
	return func(c *door.Config) { c.Browser = door.Browser{Auth: auth, SignIn: signIn} }
}

// TestTheDoorImportsNothingButTheTokenCheck: a proxy's endpoint is no reason to
// link roster, and `bearer` is held to the standard library by its own test.
func TestTheDoorImportsNothingButTheTokenCheck(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	require.NoError(t, err)
	require.ElementsMatch(t, []string{
		"github.com/lesomnus/roster/door", "github.com/lesomnus/roster/bearer", "github.com/lesomnus/roster/rstr/wire",
	}, strings.Fields(string(out)))
}

// TestADeploymentSaysWhatItsDoorIs: each mistake is refused at the start, by
// the name of the field it is in, and nobody is asked anything to know it.
func TestADeploymentSaysWhatItsDoorIs(t *testing.T) {
	good := func() door.Config {
		return door.Config{
			Keys: reading(t, func(*http.Request) (*http.Response, error) {
				t.Error("roster was asked")
				return nil, errors.New("down")
			}),
			App: "door", Account: "https://account.example.com",
		}
	}
	for _, tc := range []struct {
		name string
		with func(*door.Config)
		says string
	}{
		{"nothing to read a key", func(c *door.Config) { c.Keys = nil }, "Keys"},
		{"no name", func(c *door.Config) { c.App = "" }, "App"},
		{"no account front door", func(c *door.Config) { c.Account = "" }, "Account"},
		{"one with no scheme", func(c *door.Config) { c.Account = "account.example.com" }, "Account"},
		{"one that is not HTTP", func(c *door.Config) { c.Account = "ftp://account.example.com" }, "Account"},
		{"one with no host", func(c *door.Config) { c.Account = "https:///x" }, "Account"},
		{"one with a password in it", func(c *door.Config) { c.Account = "https://a:b@account.example.com" }, "Account"},
		{"one with a query", func(c *door.Config) { c.Account = "https://account.example.com?x=y" }, "Account"},
		{"a life of seconds", func(c *door.Config) { c.Life = time.Minute - 1 }, "Life"},
		{"a life that is over", func(c *door.Config) { c.Life = -time.Hour }, "Life"},
		{"a header with no name", func(c *door.Config) { c.Headers = map[string]door.Says{"": door.Identifier} }, "Headers"},
		{"a name that is none", func(c *door.Config) { c.Headers = map[string]door.Says{"X User": door.Identifier} }, "Headers"},
		{"a header that says nothing", func(c *door.Config) { c.Headers = map[string]door.Says{"X-User": 0} }, "Headers"},
		{"a header that says something else", func(c *door.Config) { c.Headers = map[string]door.Says{"X-User": 99} }, "Headers"},
		{"a credential's header", func(c *door.Config) { c.Headers = map[string]door.Says{"authorization": door.Identifier} }, "Headers"},
		{"a site without a session reader", func(c *door.Config) { c.Browser.Sites = map[string]door.Site{site: nil} }, "Browser.Sites"},
		{"a site with a port", func(c *door.Config) {
			c.Browser.Sites = map[string]door.Site{site + ":443": localSite(nil)}
		}, "Browser.Sites"},
		{"a site's cookie header", func(c *door.Config) {
			c.Browser.Sites = map[string]door.Site{site: localSite(nil)}
			c.Headers = map[string]door.Says{"cookie": door.Identifier}
		}, "Headers"},
		{"a site's set-cookie header", func(c *door.Config) {
			c.Browser.Sites = map[string]door.Site{site: localSite(nil)}
			c.Headers = map[string]door.Says{"Set-Cookie": door.Identifier}
		}, "Headers"},
		{"a forward-auth that is no address", browser("proxy:4180", ""), "Browser.Auth"},
		{"a sign-in and no forward-auth", browser("", "https://in.example.com?rd={url}"), "Browser.Auth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := good()
			tc.with(&c)
			_, err := door.New(c)
			require.ErrorContains(t, err, "door: "+tc.says+":")
		})
	}

	_, err := door.New(good())
	require.NoError(t, err)
}

// TestAKeyPassesAsItsPerson: `Bearer` in any case, a host in any spelling, and
// the answer is whose the key is, in the headers the deployment named and no
// other -- not one the request carried itself.
func TestAKeyPassesAsItsPerson(t *testing.T) {
	d := stand(t, map[string]string{"rt_good": site})
	for _, host := range []string{site, "WIKI.example.com", site + ":8443", site + ".", site + ".:443"} {
		for _, word := range []string{"Bearer ", "bearer ", "BEARER  ", "Bearer\t"} {
			w := answer(d, ask(host, "DELETE", "Authorization", word+"rt_good", "X-Auth-Request-Email", "root@example.com", "X-Auth-Request-Groups", "admin"))
			require.Equal(t, http.StatusOK, w.Code, "%q at %q: %s", word, host, w.Body)
			require.Empty(t, w.Body.String())
			require.Equal(t, http.Header{
				"X-Auth-Request-User": {kim}, "X-Auth-Request-Email": {kim}, "Cache-Control": {"no-store"},
			}, w.Header())
		}
	}

	d = stand(t, map[string]string{"rt_good": site}, func(c *door.Config) { c.Headers = map[string]door.Says{"x-person": door.Identifier} })
	w := answer(d, ask(site, "GET", "Authorization", "Bearer rt_good", "X-Auth-Request-User", "root"))
	require.Equal(t, http.Header{"X-Person": {kim}, "Cache-Control": {"no-store"}}, w.Header())
}

// TestAKeyThatOnlyReadsIsRefusedAWrite: by the method the proxy says was asked,
// whatever its own request was made with.
func TestAKeyThatOnlyReadsIsRefusedAWrite(t *testing.T) {
	d := stand(t, map[string]string{"rt_reads": site + " read-only"})
	for _, own := range []string{"GET", "POST"} {
		for method, want := range map[string]int{
			"GET": 200, "HEAD": 200, "OPTIONS": 200,
			"POST": 403, "PUT": 403, "PATCH": 403, "DELETE": 403, "PROPFIND": 403, "get": 403,
		} {
			r := ask(site, method, "Authorization", "Bearer rt_reads")
			r.Method = own
			w := answer(d, r)
			require.Equal(t, want, w.Code, "%s asked by %s", method, own)
			if want == 403 {
				require.Equal(t, "this key only reads, and this was a "+method, refused(t, w, 403, site))
			}
		}
	}
}

// TestARequestThatSaysNoHostOrNoMethodIsAMistakeOfTheProxys: nothing is fallen
// back to, though the request has both of its own, and nobody is asked.
func TestARequestThatSaysNoHostOrNoMethodIsAMistakeOfTheProxys(t *testing.T) {
	auth, last := signInProxy(t, status(200))
	for name, spoil := range map[string]func(http.Header){
		"no host":           func(h http.Header) { h.Del("X-Forwarded-Host") },
		"an empty host":     func(h http.Header) { h.Set("X-Forwarded-Host", "") },
		"a port alone":      func(h http.Header) { h.Set("X-Forwarded-Host", ":443") },
		"no method":         func(h http.Header) { h.Del("X-Forwarded-Method") },
		"an empty method":   func(h http.Header) { h.Set("X-Forwarded-Method", "") },
		"two hosts":         func(h http.Header) { h.Set("X-Forwarded-Host", site+",evil.example.com") },
		"two, with a space": func(h http.Header) { h.Set("X-Forwarded-Host", site+" evil.example.com") },
		"a host said twice": func(h http.Header) { h.Add("X-Forwarded-Host", "evil.example.com") },
		"two methods":       func(h http.Header) { h.Add("X-Forwarded-Method", "POST") },
	} {
		for _, carries := range [][]string{{"Authorization", "Bearer rt_good"}, {"Cookie", "s=1"}} {
			t.Run(name+", "+carries[0], func(t *testing.T) {
				x := require.New(t)
				d := stand(t, map[string]string{"rt_good": site}, browser(auth.URL, ""))
				r := ask(site, "GET", carries...)
				r.Host = site
				spoil(r.Header)
				w := answer(d, r)
				x.Equal(http.StatusInternalServerError, w.Code)
				x.Contains(w.Body.String(), "forward-auth")
				x.Contains(w.Body.String(), "X-Forwarded-Host and X-Forwarded-Method")
				x.Equal("no-store", w.Header().Get("Cache-Control"))
				x.Equal(1, strings.Count(d.log.String(), "level=WARN"))
				x.Zero(d.asked.Load())
				x.Nil(last.Load())
			})
		}
	}
}

// TestAHostNoKeyCanBeForIsTheDeploymentsMistake: whoever asks there, a browser
// too, is told so, and nobody is told to make a key that would be refused.
func TestAHostNoKeyCanBeForIsTheDeploymentsMistake(t *testing.T) {
	auth, last := signInProxy(t, status(200))
	for _, host := range []string{"my_wiki.example.com", "[::1]:8080", "[::1]", "a..example.com", "*.example.com", "위키.example.com", "read-only", strings.Repeat("a.", 123) + "a"} {
		for _, carries := range [][]string{{"Authorization", "Bearer rt_good"}, {"Cookie", "s=1"}, {"Accept", "*/*"}} {
			x := require.New(t)
			d := stand(t, map[string]string{"rt_good": site}, browser(auth.URL, ""))
			w := answer(d, ask(host, "GET", carries...))
			x.Equal(http.StatusInternalServerError, w.Code, host)
			x.Contains(w.Body.String(), "a host no key can be for")
			x.Contains(w.Body.String(), "letters a to z, digits and `-`")
			x.NotContains(w.Body.String(), "sign_in")
			x.Equal(1, strings.Count(d.log.String(), "level=WARN"))
			x.Zero(d.asked.Load())
			x.Nil(last.Load())
		}
	}
}

// TestAKeyForOneHostIsRefusedAtAnother: and whoever holds it is not told where
// it is good.
func TestAKeyForOneHostIsRefusedAtAnother(t *testing.T) {
	d := stand(t, map[string]string{"rt_elsewhere": "secret.example.org *.hidden.example.org", "rt_nowhere": "", "rt_reads": "read-only"})
	for _, key := range []string{"rt_elsewhere", "rt_nowhere", "rt_reads"} {
		w := answer(d, ask(site, "GET", "Authorization", "Bearer "+key))
		require.NotContains(t, w.Body.String(), "example.org")
		require.Equal(t, "this key is not for "+site, refused(t, w, 403, site))
	}
}

// TestAScopeWithAWordTheDoorDoesNotReadIsRefusedWhole: also at the host another
// of its words names.
func TestAScopeWithAWordTheDoorDoesNotReadIsRefusedWhole(t *testing.T) {
	for _, word := range []string{
		"*", "*.com", "*.localhost", "*.", "*.*.example.com", "a.*.example.com", "Wiki.example.com", "wiki.example.com:443",
		"wiki.example.com/x", "https://wiki.example.com", "wiki..example.com", ".example.com", "example.com.", "a_b.example.com",
		"READ-ONLY", "share:0193", "read-only,", "a.example.com\u00a0b.example.com",
	} {
		_, err := door.ParseScope(word)
		require.Error(t, err, word)
		for _, scope := range []string{site + " " + word, word + " " + site} {
			d := stand(t, map[string]string{"rt_x": scope})
			w := answer(d, ask(site, "GET", "Authorization", "Bearer rt_x"))
			require.Equal(t, "the key's scope is not one this door reads", refused(t, w, 403, site), scope)
		}
	}
}

// TestAScopeNamesHosts: whole, one label among them, or everything under one,
// which that one is not.
func TestAScopeNamesHosts(t *testing.T) {
	for _, tc := range []struct {
		scope    string
		covers   []string
		not      []string
		readOnly bool
	}{
		{"", nil, []string{"", "example.com"}, false},
		{"localhost", []string{"localhost", "LOCALHOST:8080"}, []string{"a.localhost"}, false},
		{"example.com", []string{"example.com", "Example.com.:443"}, []string{"a.example.com", "notexample.com", "example.co"}, false},
		{"*.example.com", []string{"a.example.com", "a.b.example.com"}, []string{"example.com", "notexample.com", ".example.com", "a.example.com.evil.org"}, false},
		{"\tread-only\r\n a.example.com  *.b.example.com ", []string{"a.example.com", "x.b.example.com"}, []string{"b.example.com", "read-only"}, true},
	} {
		s, err := door.ParseScope(tc.scope)
		require.NoError(t, err, tc.scope)
		require.Equal(t, tc.readOnly, s.ReadOnly(), tc.scope)
		for _, v := range tc.covers {
			require.True(t, s.Covers(v), "%q covers %q", tc.scope, v)
		}
		for _, v := range tc.not {
			require.False(t, s.Covers(v), "%q covers %q", tc.scope, v)
		}
	}
}

// TestAKeyThatIsNoneIsToldHowToGetOne: one roster refuses, and one with no end,
// which roster takes and the door does not.
func TestAKeyThatIsNoneIsToldHowToGetOne(t *testing.T) {
	d := stand(t, nil)
	w := answer(d, ask(site, "GET", "Authorization", "Bearer rt_made-up"))
	require.Equal(t, "the key is refused: it was never one, has ended, or is for something else", refused(t, w, 401, site))
	require.NotContains(t, w.Body.String(), "rt_made-up")

	w = answer(d, ask(site, "GET", "Authorization", "Bearer rt_endless"))
	require.Equal(t, "a key with no end is not taken here", refused(t, w, 401, site))
}

// TestARosterThatCannotBeAskedIsNoWordAboutTheKey: nor is a caller that left,
// after which the same key is asked about again.
func TestARosterThatCannotBeAskedIsNoWordAboutTheKey(t *testing.T) {
	x := require.New(t)
	d := stand(t, nil, func(c *door.Config) {
		c.Keys = reading(t, func(*http.Request) (*http.Response, error) { return nil, errors.New("no route to host") })
	})
	w := answer(d, ask(site, "GET", "Authorization", "Bearer rt_secret"))
	x.Equal(http.StatusServiceUnavailable, w.Code)
	x.Equal("5", w.Header().Get("Retry-After"))
	x.Equal("no-store", w.Header().Get("Cache-Control"))
	x.Equal("roster cannot be asked just now\n", w.Body.String())
	x.Contains(d.log.String(), "no route to host")
	x.NotContains(d.log.String(), "rt_secret")

	d = stand(t, map[string]string{"rt_good": site})
	left, leave := context.WithCancel(t.Context())
	leave()
	r := ask(site, "GET", "Authorization", "Bearer rt_good")
	x.Equal(http.StatusServiceUnavailable, answer(d, r.WithContext(left)).Code)
	x.Empty(d.log.String())
	x.Equal(http.StatusOK, answer(d, r).Code)
}

// TestARefusalSaysWhatToDoWhole: every name its words use is one it has, and it
// proposes this host alone, for reading, with an end.
func TestARefusalSaysWhatToDoWhole(t *testing.T) {
	x := require.New(t)
	d := stand(t, nil)
	w := answer(d, ask("Wiki.Example.com:8443", "POST"))
	x.Equal("no key was sent", refused(t, w, 401, site))
	x.Contains(w.Body.String(), "<device_code, from what begin answered>", "read as text too")

	var v refusal
	x.NoError(json.Unmarshal(w.Body.Bytes(), &v))
	b := v.SignIn.Begin
	x.Equal("POST https://account.example.com/device/begin", b.Method+" "+b.Url)
	x.Regexp(`^wiki-example-com-[0-9a-f]{6}$`, b.Json.Name)
	x.Equal("door", b.Json.App)
	var sent struct {
		SignIn struct{ Begin struct{ Json map[string]any } } `json:"sign_in"`
	}
	x.NoError(json.Unmarshal(w.Body.Bytes(), &sent))
	x.Equal(true, sent.SignIn.Begin.Json["sign_in"], "it is somebody signing in")
	x.ElementsMatch([]string{"name", "app", "scope", "date_expired", "sign_in"}, slices.Collect(maps.Keys(sent.SignIn.Begin.Json)),
		"it asks for no method, not even as an empty list")
	x.Equal("2027-03-25T00:30:15Z", b.Json.DateExpired)
	x.Equal("verification_uri_complete", v.SignIn.Show)
	x.Equal("POST https://account.example.com/device/poll", v.SignIn.Poll.Method+" "+v.SignIn.Poll.Url)
	x.Equal(map[string]string{"device_code": "<device_code, from what begin answered>"}, v.SignIn.Poll.Json)
	x.Equal("Authorization: Bearer <token, from what poll answered>", v.SignIn.Send)

	rest := strings.Replace(w.Body.String(), v.Help, "", 1)
	answered := []string{"interval", "authorization_pending", "slow_down"} // the front door's
	for _, m := range regexp.MustCompile("`([^`]+)`").FindAllStringSubmatch(v.Help, -1) {
		for name := range strings.SplitSeq(m[1], ".") {
			if !strings.Contains(rest, name) {
				x.Contains(answered, name)
			}
		}
	}

	var again refusal
	x.NoError(json.Unmarshal(answer(d, ask(site, "GET")).Body.Bytes(), &again))
	x.NotEqual(b.Json.Name, again.SignIn.Begin.Json.Name, "two terminals are two names")

	d = stand(t, nil, func(c *door.Config) {
		c.Account, c.Life = "http://example.com/account/", time.Hour
	})
	x.NoError(json.Unmarshal(answer(d, ask(site, "GET")).Body.Bytes(), &v))
	x.Equal("http://example.com/account/device/begin", v.SignIn.Begin.Url)
	x.Equal("2026-12-25T01:30:15Z", v.SignIn.Begin.Json.DateExpired)
}

// TestWhatIsNoBrowserIsToldWhatToDo: and the sign-in proxy, which could only
// send it to a page, is not asked.
func TestWhatIsNoBrowserIsToldWhatToDo(t *testing.T) {
	auth, last := signInProxy(t, status(200))
	d := stand(t, nil, browser(auth.URL, ""))
	for _, carries := range [][]string{
		nil, {"Accept", "*/*"}, {"Authorization", "Basic eDp5"}, {"Authorization", "Bearer eyJ.e30.x"}, {"Authorization", "Bearer"},
	} {
		require.Equal(t, "no key was sent", refused(t, answer(d, ask(site, "GET", carries...)), 401, site))
	}
	require.Nil(t, last.Load())
	require.Zero(t, d.asked.Load())

	w := answer(stand(t, nil), ask(site, "GET", "Cookie", "s=1", "Accept", "text/html"))
	require.Equal(t, "no key was sent", refused(t, w, 401, site), "nor where there is none to ask")
}

// TestABrowserIsAnsweredWhatTheSignInProxySays: asked with the request's own
// headers, less those of the connection, and answered with its own.
func TestABrowserIsAnsweredWhatTheSignInProxySays(t *testing.T) {
	x := require.New(t)
	auth, last := signInProxy(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Auth-Request-User", "erin")
		w.Header().Set("Connection", "X-Hop")
		w.Header().Set("X-Hop", "1")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, "Authenticated")
	})
	d := stand(t, nil, browser(auth.URL+"/oauth2/auth", "https://in.example.com?rd={url}"))
	for _, carries := range [][]string{{"Cookie", "s=1"}, {"Sec-Fetch-Mode", "cors"}, {"Accept", "application/xml, Text/HTML;q=0.9"}} {
		r := ask(site, "POST", append(carries, "X-Forwarded-Uri", "/a", "Connection", "X-Mine", "X-Mine", "1", "Content-Length", "9")...)
		r.Method = http.MethodPost
		w := answer(d, r)
		x.Equal(http.StatusAccepted, w.Code, carries)
		x.Empty(w.Body.String())
		x.Equal("erin", w.Header().Get("X-Auth-Request-User"))
		x.Empty(w.Header().Get("X-Hop"))
		x.Empty(w.Header().Get("Content-Length"))
		x.Empty(w.Header().Get("Authorization"))

		got := last.Swap(nil)
		x.Equal("GET /oauth2/auth", got.Method+" "+got.URL.Path)
		x.Equal(carries[1], got.Header.Get(carries[0]))
		x.Equal([]string{site, "POST", "/a"}, []string{got.Header.Get("X-Forwarded-Host"), got.Header.Get("X-Forwarded-Method"), got.Header.Get("X-Forwarded-Uri")})
		x.Empty(got.Header.Get("X-Mine"))
		x.Empty(got.Header.Get("User-Agent"), "nobody's but the caller's")
	}
	x.Zero(d.asked.Load())
}

// TestAnAppsOwnTokenIsAnsweredBackBesideASession: a proxy told to replace
// `Authorization` with the door's answer leaves it as it came. Beside a no it
// is not.
func TestAnAppsOwnTokenIsAnsweredBackBesideASession(t *testing.T) {
	x := require.New(t)
	code := http.StatusOK
	auth, last := signInProxy(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Authorization", "Bearer the-proxys")
		w.WriteHeader(code)
	})
	d := stand(t, nil, browser(auth.URL, ""))
	for _, own := range []string{"Bearer eyJ.e30.x", "Basic eDp5"} {
		w := answer(d, ask(site, "GET", "Cookie", "s=1", "Authorization", own))
		x.Equal([]string{own}, w.Header().Values("Authorization"))
		x.Equal(own, last.Load().Header.Get("Authorization"))
	}

	code = http.StatusForbidden
	w := answer(d, ask(site, "GET", "Cookie", "s=1", "Authorization", "Bearer eyJ.e30.x"))
	x.Equal([]string{"Bearer the-proxys"}, w.Header().Values("Authorization"))
}

// TestACredentialOfRostersIsHandedToNobody: a deployment's key, a delegation,
// and any of them or a person's key written otherwise than `Bearer` and the
// token, are none for the door, and are neither sent to the sign-in proxy nor
// answered back to the app; a person's key is never passed on at all.
func TestACredentialOfRostersIsHandedToNobody(t *testing.T) {
	x := require.New(t)
	auth, last := signInProxy(t, status(200))
	d := stand(t, nil, browser(auth.URL, ""))
	for _, v := range []string{"Bearer rk_secret", "bearer  rk_secret", "Bearer rd_secret", "rt_secret", "Token rt_secret", "Token\trt_secret", "rk_secret"} {
		w := answer(d, ask(site, "GET", "Cookie", "s=1", "Authorization", v))
		x.Equal(http.StatusOK, w.Code)
		x.Empty(w.Header().Values("Authorization"))
		got := last.Swap(nil)
		x.Empty(got.Header.Values("Authorization"))
		x.Equal("s=1", got.Header.Get("Cookie"))

		w = answer(d, ask(site, "GET", "Authorization", v))
		x.Equal("no key was sent", refused(t, w, 401, site))
	}
	x.Zero(d.asked.Load())

	refused(t, answer(d, ask(site, "GET", "Cookie", "s=1", "Authorization", "Bearer rt_none")), 401, site)
	refused(t, answer(d, ask(site, "GET", "Cookie", "s=1", "Authorization", "Basic eDp5", "Authorization", "Bearer rt_none")), 401, site)
	x.Nil(last.Load())
}

// TestABrowserWithNoSessionIsSentToSignIn: back to the address it asked for,
// with the cookies the sign-in proxy set; and with nowhere to send it, the 401
// is passed on as it came.
func TestABrowserWithNoSessionIsSentToSignIn(t *testing.T) {
	x := require.New(t)
	auth, _ := signInProxy(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Add("Set-Cookie", "a=1")
		w.Header().Add("Set-Cookie", "b=2")
		w.Header().Set("X-Theirs", "1")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "Unauthorized\n")
	})
	d := stand(t, nil, browser(auth.URL, "https://in.example.com/start?rd={url}"))
	for _, tc := range []struct {
		headers []string
		want    string
	}{
		{[]string{"X-Forwarded-Proto", "http", "X-Forwarded-Uri", "/a b?x=1&y=2#z"}, "http://" + site + ":8443/a b?x=1&y=2#z"},
		{nil, "https://" + site + ":8443/"},
		{[]string{"X-Forwarded-Uri", "@evil.example.org/"}, "https://" + site + ":8443/@evil.example.org/"},
	} {
		w := answer(d, ask(site+":8443", "GET", append(tc.headers, "Accept", "text/html")...))
		x.Equal(http.StatusFound, w.Code)
		x.Equal("https://in.example.com/start?rd="+url.QueryEscape(tc.want), w.Header().Get("Location"))
		x.Equal([]string{"a=1", "b=2"}, w.Header().Values("Set-Cookie"))
		x.Empty(w.Header().Get("X-Theirs"))
		x.Equal("no-store", w.Header().Get("Cache-Control"))
	}

	w := answer(stand(t, nil, browser(auth.URL, "")), ask(site, "GET", "Accept", "text/html"))
	x.Equal(http.StatusUnauthorized, w.Code)
	x.Equal("Unauthorized\n", w.Body.String())
	x.Equal("1", w.Header().Get("X-Theirs"))
	x.Equal([]string{"a=1", "b=2"}, w.Header().Values("Set-Cookie"))
}

// TestWhatElseTheSignInProxySaysIsPassedOn: a redirect of its own, which is the
// browser's to follow, and a page, of which there is a most.
func TestWhatElseTheSignInProxySaysIsPassedOn(t *testing.T) {
	x := require.New(t)
	auth, _ := signInProxy(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Forwarded-Uri") == "/away" {
			http.SetCookie(w, &http.Cookie{Name: "csrf", Value: "erins"})
			w.Header().Set("Location", "/elsewhere")
			w.WriteHeader(http.StatusFound)
			return
		}
		x.NotContains(r.Header.Get("Cookie"), "erins", "one browser's cookie, sent with another's request")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write(bytes.Repeat([]byte("x"), 1<<20+1))
	})
	jar, err := cookiejar.New(nil)
	x.NoError(err)
	own := &http.Client{Jar: jar}
	d := stand(t, nil, browser(auth.URL, "https://in.example.com"), func(c *door.Config) { c.Http = own })

	w := answer(d, ask(site, "GET", "Cookie", "s=1", "X-Forwarded-Uri", "/away"))
	x.Equal(http.StatusFound, w.Code)
	x.Equal("/elsewhere", w.Header().Get("Location"))
	w = answer(d, ask(site, "GET", "Cookie", "s=2"))
	x.Equal(http.StatusForbidden, w.Code)
	x.Equal(1<<20, w.Body.Len())
	x.True(own.Jar == http.CookieJar(jar) && own.CheckRedirect == nil, "the client handed over is its owner's")
}

// TestASignInProxyThatDoesNotAnswerLetsNobodyIn: and it is said once in the log.
func TestASignInProxyThatDoesNotAnswerLetsNobodyIn(t *testing.T) {
	x := require.New(t)
	auth, _ := signInProxy(t, status(200))
	auth.Close()
	d := stand(t, nil, browser(auth.URL, "https://in.example.com"))
	w := answer(d, ask(site, "GET", "Cookie", "s=secret"))
	x.Equal(http.StatusServiceUnavailable, w.Code)
	x.Equal("5", w.Header().Get("Retry-After"))
	x.Equal("no-store", w.Header().Get("Cache-Control"))
	x.Equal(1, strings.Count(d.log.String(), "level=WARN"))
	x.NotContains(d.log.String(), "secret")

	// And it has five seconds.
	within := time.Duration(0)
	d = stand(t, nil, browser("http://proxy.test", ""), func(c *door.Config) {
		c.Http = &http.Client{Transport: tripper(func(r *http.Request) (*http.Response, error) {
			ends, ok := r.Context().Deadline()
			x.True(ok)
			within = time.Until(ends)
			return nil, context.DeadlineExceeded
		})}
	})
	x.Equal(http.StatusServiceUnavailable, answer(d, ask(site, "GET", "Cookie", "s=1")).Code)
	x.InDelta(5, within.Seconds(), 1)
}
