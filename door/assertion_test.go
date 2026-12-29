package door_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
)

type issueFunc func(context.Context, door.Assertion) (string, error)

func (f issueFunc) Issue(ctx context.Context, v door.Assertion) (string, error) { return f(ctx, v) }

func signedWiki(p *door.AssertionPolicy, f issueFunc) func(*door.Config) {
	return func(c *door.Config) {
		restrictWiki(c)
		c.Services[0].Assertion = p
		c.Issuer = f
	}
}

func TestAssertionSettingsBelongToOneService(t *testing.T) {
	cfg := func() door.Config {
		c := door.Config{Keys: reading(t, nil), App: "door", Account: "https://account.test"}
		signedWiki(&door.AssertionPolicy{Audience: "wiki"}, func(context.Context, door.Assertion) (string, error) {
			t.Fatal("startup must not sign")
			return "", nil
		})(&c)
		return c
	}
	_, err := door.New(cfg())
	require.NoError(t, err)
	for _, audience := range []string{"", "*", "wiki,other", "wiki other", "x\x00y", "wiki\n", strings.Repeat("w", 256)} {
		c := cfg()
		c.Services[0].Assertion.Audience = audience
		_, err := door.New(c)
		require.ErrorContains(t, err, "audience")
	}
	for name, change := range map[string]func(*door.Config){
		"missing issuer": func(c *door.Config) { c.Issuer = nil },
		"missing policy": func(c *door.Config) { c.Services[0].Assertion = nil },
		"no services":    func(c *door.Config) { c.Services = nil },
		"same audience": func(c *door.Config) {
			s := c.Services[0]
			s.ID, s.Path = "other", "/other"
			c.Services = append(c.Services, s)
		},
		"header collision": func(c *door.Config) { c.Headers = map[string]door.Says{"x-door-ASSERTION": door.Identifier} },
		"service header":   func(c *door.Config) { c.Services[0].Headers = map[string]string{door.AssertionHeader: "id"} },
		"header alias":     func(c *door.Config) { c.Services[0].Headers = map[string]string{"X_Door.Assertion": "id"} },
		"two email policies": func(c *door.Config) {
			publishProfile(c)
			c.Services[0].Assertion.Claims = []string{"email"}
			c.Services[0].Assertion.Email = &door.EmailPolicy{Domain: "other.example"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := cfg()
			change(&c)
			_, err := door.New(c)
			require.Error(t, err)
		})
	}
	for _, policy := range []door.AssertionPolicy{
		{Claims: []string{"sub"}}, {Claims: []string{"email", "email"}},
		{Claims: []string{"email"}}, {Email: &door.EmailPolicy{Domain: "acme.example"}},
		{Claims: []string{"email"}, Email: &door.EmailPolicy{Domain: "*.acme.example"}},
		{Claims: []string{"groups"}}, {GroupClient: "wiki"}, {Claims: []string{"groups"}, GroupClient: "bad client"},
		{Claims: []string{"identities"}}, {IdentityProviders: []string{"github"}},
		{Claims: []string{"identities"}, IdentityProviders: []string{}},
		{Claims: []string{"identities"}, IdentityProviders: []string{"github", "github"}},
		{Claims: []string{"identities"}, IdentityProviders: []string{"*"}},
	} {
		c := cfg()
		policy.Audience = "wiki"
		c.Services[0].Assertion = &policy
		_, err := door.New(c)
		require.ErrorContains(t, err, "wiki.assertion", "%+v", policy)
	}
}

func TestOnlyAKeyGetsTheConfiguredServiceAssertion(t *testing.T) {
	x := require.New(t)
	p := &door.AssertionPolicy{Audience: "urn:wiki", Claims: []string{"email"}, Email: &door.EmailPolicy{Domain: "acme.example"}}
	roster := &profileRoster{addresses: []map[string]any{checkedAddress(workAddress), checkedAddress("kim@personal.example")}}
	var signed []door.Assertion
	d := stand(t, nil, roster.at(t), signedWiki(p, func(_ context.Context, v door.Assertion) (string, error) {
		signed = append(signed, v)
		return "private-signed", nil
	}), builtIn, func(c *door.Config) {
		c.Services[0].Path = "/private"
		c.Services = append(c.Services, door.Service{ID: "home", Hosts: []string{site}, Permission: "/door.Wiki/Enter"})
	})
	// Changes to the source configuration must not retarget a live signer.
	p.Audience, p.Claims[0], p.Email.Domain = "other", "groups", "personal.example"
	for _, method := range []string{"GET", "HEAD"} {
		r := profileRequest("Bearer rt_read")
		r.Header.Set("X-Forwarded-Host", "Wiki.Example.Com.:443")
		r.Header.Set("X-Forwarded-Method", method)
		r.Header.Set(door.AssertionHeader, "private-input")
		w := answer(d, r)
		x.Equal(200, w.Code, w.Body.String())
		x.Equal([]string{"private-signed"}, w.Header().Values(door.AssertionHeader))
		x.Equal(kim, w.Header().Get(subHeader))
		x.Equal(kim, w.Header().Get(mailHeader)) // The assertion alone opted in to email.
		x.Empty(w.Header().Values("Authorization"))
		x.Empty(w.Header().Values("Set-Cookie"))
		x.Equal("no-store", w.Header().Get("Cache-Control"))
		x.Empty(w.Body.String())
		x.Equal(door.Assertion{
			Subject: kim, TenantID: "01020304-0506-0708-090a-0b0c0d0e0f11", Audience: "urn:wiki",
			Host: site, Method: method, Until: time.Date(2999, 1, 1, 0, 0, 0, 0, time.UTC), Email: workAddress,
		}, signed[len(signed)-1])
	}
	// A site session at the same address and a key at a sibling service
	// continue to use just their original headers.
	browser := profileRequest("Bearer private-app")
	other := profileRequest("Bearer rt_kim")
	other.Header.Set("X-Forwarded-Uri", "/home")
	other.Header.Set("X-Forwarded-Method", "POST")
	for _, req := range []*http.Request{browser, other} {
		req.Header.Set(door.AssertionHeader, "private-input")
		w := answer(d, req)
		x.Equal(200, w.Code)
		x.Equal(kim, w.Header().Get(subHeader))
		x.Empty(w.Header().Values(door.AssertionHeader))
	}
	x.Len(signed, 2)
	x.Equal(2, roster.lists)
	x.NotContains(d.log.String(), "private-")
	x.NotContains(d.log.String(), workAddress)
	x.NotContains(d.log.String(), "rt_read")
}

func TestAssertionNeverComesFromAClientOrSignInProxy(t *testing.T) {
	proxy, seen := signInProxy(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(subHeader, kim)
		w.Header().Set(door.AssertionHeader, "private-proxy")
		w.Header().Set("X_Door_Assertion", "private-proxy")
		w.WriteHeader(200)
	})
	for _, restricted := range []bool{false, true} {
		roster := &profileRoster{}
		d := stand(t, nil, roster.at(t), browser(proxy.URL, ""), func(c *door.Config) {
			if restricted {
				signedWiki(&door.AssertionPolicy{Audience: "wiki"}, func(context.Context, door.Assertion) (string, error) {
					t.Fatal("a browser session cannot issue a key assertion")
					return "", nil
				})(c)
			}
		})
		w := answer(d, atWiki("Cookie", "session=private", door.AssertionHeader, "private-input", "X.Door-Assertion", "private-input"))
		require.Equal(t, 200, w.Code)
		require.Equal(t, kim, w.Header().Get(subHeader))
		for _, name := range []string{door.AssertionHeader, "X_Door_Assertion", "X.Door-Assertion"} {
			require.Empty(t, seen.Load().Header.Values(name))
			require.Empty(t, w.Header().Values(name))
		}
	}
}

func TestDoorOnlySignsAfterAllCurrentChecks(t *testing.T) {
	x := require.New(t)
	roster := &profileRoster{addresses: []map[string]any{checkedAddress(workAddress)}}
	p := &door.AssertionPolicy{Audience: "wiki", Claims: []string{"email"}, Email: &door.EmailPolicy{Domain: "acme.example"}}
	d := stand(t, nil, roster.at(t), publishProfile, signedWiki(p, func(context.Context, door.Assertion) (string, error) {
		t.Fatal("a denied request reached the issuer")
		return "", nil
	}))
	check := func(r *http.Request, status int) {
		t.Helper()
		w := answer(d, r)
		noProfile(t, w, status)
		x.Empty(w.Header().Values(door.AssertionHeader))
	}
	for _, method := range []string{"POST", "PATCH", "OPTIONS", "DELETE"} {
		r := profileRequest("Bearer rt_kim")
		r.Header.Set("X-Forwarded-Method", method)
		check(r, 403)
	}
	for _, key := range []string{"rt_wrong_host", "rt_other_action"} {
		check(profileRequest("Bearer "+key), 403)
	}
	for _, key := range []string{"rt_expired", "rt_revoked"} {
		check(profileRequest("Bearer "+key), 401)
	}
	ambiguous := profileRequest("Bearer rt_kim")
	ambiguous.Header.Add("Authorization", "Bearer rt_read")
	check(ambiguous, 401)
	roster.deny = true
	check(profileRequest("Bearer rt_kim"), 403)
	x.Zero(roster.gets)
	roster.deny = false
	check(profileRequest("Bearer rt_other_tenant"), 403)
	x.Zero(roster.lists)
	roster.offline = true
	check(profileRequest("Bearer rt_kim"), 503)
	roster.offline = false
	roster.addresses = append(roster.addresses, checkedAddress("second@acme.example"))
	check(profileRequest("Bearer rt_kim"), 403)
	roster.addresses = nil
	check(profileRequest("Bearer rt_kim"), 403)
	x.NotContains(d.log.String(), "private-")
	x.NotContains(d.log.String(), workAddress)
}

func TestFailedSigningCannotPublishPartialHeaders(t *testing.T) {
	roster := &profileRoster{addresses: []map[string]any{checkedAddress(workAddress)}}
	for _, output := range []string{"", "bad\r\nvalue", "private-partial"} {
		p := &door.AssertionPolicy{Audience: "wiki"}
		d := stand(t, nil, roster.at(t), publishProfile, signedWiki(p, func(_ context.Context, v door.Assertion) (string, error) {
			require.Empty(t, v.Email, "header opt-in cannot add an assertion claim")
			if output == "private-partial" {
				return output, errors.New("private-issuer-error")
			}
			return output, nil
		}))
		w := answer(d, profileRequest("Bearer rt_kim"))
		noProfile(t, w, 503)
		require.Empty(t, w.Header().Values(door.AssertionHeader))
		require.NotContains(t, d.log.String(), "private-")
	}
}

// One key, one holder and independent expiry times. The tests change
// grants and memberships while a key would still be in the ordinary cache.
type assertionRoster struct {
	now, keyEnd, holderEnd time.Time
	revoked, denied, empty bool
	actions                []string
	anyAction              bool
	failed                 string
	reads                  int
}

func (f *assertionRoster) at(t *testing.T) func(*door.Config) {
	t.Helper()
	return func(c *door.Config) {
		c.Now = func() time.Time { return f.now }
		transport := tripper(func(r *http.Request) (*http.Response, error) {
			if err := r.Context().Err(); err != nil {
				return nil, err
			}
			if f.failed == r.URL.Path {
				return nil, errors.New("private-data")
			}
			status := 200
			var body any
			tenant := map[string]string{"id": acmeBytes}
			holder := map[string]any{"id": kimBytes, "tenant": tenant, "dateExpired": f.holderEnd}
			group := map[string]any{"id": "AQIDBAUGBwgJCgsMDQ4PEg==", "tenant": tenant, "alias": "staff"}
			switch r.URL.Path {
			case "/payday.TokenService/Introspect":
				f.reads++
				body = map[string]any{
					"id": kimBytes, "tenantId": acmeBytes, "scope": site, "dateExpired": f.keyEnd,
					"grant": map[string]any{"anyTenant": true, "anySet": true, "actions": f.actions, "anyAction": f.anyAction},
				}
				if f.revoked {
					status, body = 404, map[string]string{"code": "not_found"}
				}
			case "/roster.HolderService/Reaches":
				permissions := []string{"/door.Wiki/Enter"}
				if f.denied {
					permissions = nil
				}
				body = map[string]any{"dateExpired": f.holderEnd, "everywhere": permissions}
			case "/roster.HolderService/Get":
				body = holder
			case "/roster.MeService/Get":
				body = map[string]any{
					"id": "AQIDBAUGBwgJCgsMDQ4PEw==", "tenant": acmeBytes, "everySite": true,
					"methods": []string{"/roster.*/*"},
				}
			case "/roster.GroupMembershipService/List":
				body = map[string]any{"items": []any{map[string]any{"holder": holder, "group": group}}}
			case "/roster.GroupExposureService/List":
				body = map[string]any{"items": []any{map[string]any{"client": "page", "group": group}}}
				if f.empty {
					body = map[string]any{}
				}
			case "/roster.IdentityService/List":
				body = map[string]any{"items": []any{map[string]any{
					"holder": holder, "tenantId": acmeBytes, "provider": "github", "subject": "123",
				}}}
				if f.empty {
					body = map[string]any{}
				}
			default:
				t.Fatalf("unexpected call to %s", r.URL.Path)
			}
			b, err := json.Marshal(body)
			require.NoError(t, err)
			return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(b)), Request: r}, nil
		})
		keys, err := bearer.New(bearer.Config{
			At: "http://roster.test", Key: "rk_door", Tenant: "acme", Now: c.Now, Http: &http.Client{Transport: transport},
		})
		require.NoError(t, err)
		c.Keys = keys
	}
}

func TestAnAssertionCannotExtendTheKeyOrHolderWindow(t *testing.T) {
	x := require.New(t)
	f := &assertionRoster{now: now, keyEnd: now.Add(time.Hour), holderEnd: now.Add(time.Minute)}
	var deadlines []time.Time
	var after func()
	d := stand(t, nil, f.at(t), signedWiki(&door.AssertionPolicy{Audience: "wiki"}, func(_ context.Context, v door.Assertion) (string, error) {
		deadlines = append(deadlines, v.Until.UTC())
		if after != nil {
			after()
		}
		return "private-signed", nil
	}), func(c *door.Config) {
		c.Services[0].Path = "/private"
		c.Services = append(c.Services, door.Service{ID: "home", Hosts: []string{site}, Permission: "/door.Wiki/Enter"})
	})
	check := func(r *http.Request, status int) {
		t.Helper()
		w := answer(d, r)
		x.Equal(status, w.Code, w.Body.String())
		if status != 200 {
			noProfile(t, w, status)
			x.Empty(w.Header().Values(door.AssertionHeader))
		}
	}
	key := func() *http.Request { return profileRequest("Bearer rt_kim") }
	// Warm the ordinary key cache, then withdraw the same key.
	other := key()
	other.Header.Set("X-Forwarded-Uri", "/")
	check(other, 200)
	check(other, 200)
	x.Equal(1, f.reads)
	f.revoked = true
	check(key(), 401)
	f.revoked = false
	f.denied = true
	check(key(), 403)
	f.denied = false
	check(key(), 200)
	x.Equal(4, f.reads)
	x.Equal([]time.Time{f.holderEnd.UTC()}, deadlines)
	f.holderEnd = f.keyEnd.Add(time.Minute)
	check(key(), 200)
	x.Equal(f.keyEnd.UTC(), deadlines[1])
	f.holderEnd = time.Time{}
	check(key(), 200)
	x.Equal(f.keyEnd.UTC(), deadlines[2])

	// A cancellation or either cutoff during signing discards the result.
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	after = cancel
	check(key().WithContext(ctx), 503)
	check(key().WithContext(ctx), 503)
	f.holderEnd = f.now.Add(time.Second)
	after = func() { f.now = f.holderEnd }
	check(key(), 403)
	f.holderEnd = time.Time{}
	after = func() { f.now = f.keyEnd }
	check(key(), 401)
	check(key(), 401)
	x.Len(deadlines, 6)
	x.NotContains(d.log.String(), "private-")
}

func TestSignedClaimsDistinguishEmptyListsFromFailedReads(t *testing.T) {
	x := require.New(t)
	f := &assertionRoster{now: now, keyEnd: now.Add(time.Hour)}
	var issued []door.Assertion
	p := &door.AssertionPolicy{
		Audience: "wiki", Claims: []string{"groups", "identities"},
		GroupClient: "page", IdentityProviders: []string{"github"},
	}
	d := stand(t, nil, f.at(t), signedWiki(p, func(_ context.Context, v door.Assertion) (string, error) {
		issued = append(issued, v)
		return "private-signed", nil
	}))
	p.GroupClient, p.IdentityProviders[0] = "other", "another"
	ask := func() *httptest.ResponseRecorder { return answer(d, profileRequest("Bearer rt_kim")) }
	w := ask()
	x.Equal(200, w.Code, w.Body.String())
	x.Len(issued, 1)
	x.Equal([]string{"staff"}, issued[0].Groups)
	x.Equal([]string{"github:123"}, issued[0].Identities)
	f.empty = true
	x.Equal(200, ask().Code)
	x.Equal([]string{}, issued[1].Groups)
	x.Equal([]string{}, issued[1].Identities)
	f.empty = false
	for _, path := range []string{"/roster.MeService/Get", "/roster.GroupMembershipService/List", "/roster.GroupExposureService/List", "/roster.IdentityService/List"} {
		f.failed = path
		w := ask()
		noProfile(t, w, 503)
		x.Empty(w.Header().Values(door.AssertionHeader))
	}
	x.Len(issued, 2)
	x.NotContains(d.log.String(), "github:123")
	x.NotContains(d.log.String(), "staff")
}
