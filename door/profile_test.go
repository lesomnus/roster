package door_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/door"
)

const (
	subHeader   = "X-Auth-Request-User"
	mailHeader  = "X-Auth-Request-Email"
	aliasHeader = "X-Auth-Request-Preferred-Username"
	workAddress = "kim@acme.example"
	kimBytes    = "AQIDBAUGBwgJCgsMDQ4PEA=="
	acmeBytes   = "AQIDBAUGBwgJCgsMDQ4PEQ=="
)

func checkedAddress(address string) map[string]any {
	return map[string]any{
		"address": address, "dateVerified": "2025-01-01T00:00:00Z",
		"holder": map[string]string{"id": kimBytes}, "tenantId": acmeBytes,
	}
}

// A door reads the same Roster for a key and both kinds of browser.
type profileRoster struct {
	alias       string
	addresses   []map[string]any
	deny        bool
	offline     bool
	gets, lists int
}

func (p *profileRoster) at(t *testing.T) func(*door.Config) {
	t.Helper()
	return func(c *door.Config) {
		c.Keys = reading(t, func(r *http.Request) (*http.Response, error) {
			var out any
			status := http.StatusOK
			switch r.URL.Path {
			case "/payday.TokenService/Introspect":
				var in struct{ Token string }
				require.NoError(t, json.NewDecoder(r.Body).Decode(&in))
				scope := site
				tenant := acmeBytes
				expiry := "2999-01-01T00:00:00Z"
				var actions []string
				switch in.Token {
				case "rt_wrong_host":
					scope = "another.example.com"
				case "rt_read":
					scope += " read-only"
				case "rt_other_action":
					actions = []string{"/door.Other/Enter"}
				case "rt_other_tenant":
					tenant = "AQIDBAUGBwgJCgsMDQ4PEg=="
				case "rt_expired":
					expiry = "2000-01-01T00:00:00Z"
				case "rt_revoked":
					status = http.StatusNotFound
					out = map[string]string{"code": "not_found"}
				case "rt_kim":
				default:
					t.Fatalf("unexpected key")
				}
				if status == http.StatusOK {
					out = map[string]any{
						"id": kimBytes, "tenantId": tenant, "scope": scope,
						"dateExpired": expiry,
						"grant":       map[string]any{"anyTenant": true, "anySet": true, "actions": actions},
					}
				}
			case "/roster.HolderService/Reaches":
				out = map[string]any{}
				if !p.deny {
					out = map[string]any{"everywhere": []string{"/door.Wiki/Enter"}}
				}
			case "/roster.HolderService/Get":
				p.gets++
				row := map[string]any{"id": kimBytes, "tenant": map[string]string{"id": acmeBytes}}
				if p.alias != "" {
					row["alias"] = p.alias
				}
				out = row
			case "/roster.EmailService/List":
				p.lists++
				if p.offline {
					return nil, errors.New("private-lookup-error")
				}
				out = map[string]any{"items": p.addresses}
			default:
				t.Fatalf("unexpected call to %s", r.URL.Path)
			}
			body, err := json.Marshal(out)
			require.NoError(t, err)
			return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
		})
	}
}

func publishProfile(c *door.Config) {
	c.Headers = map[string]door.Says{subHeader: door.Identifier, mailHeader: door.VerifiedEmail, aliasHeader: door.Alias}
	c.Email = &door.EmailPolicy{Domain: "acme.example"}
}

func profileRequest(auth string) *http.Request {
	return atWiki("Authorization", auth, "Cookie", "session=private-browser", "Cookie", "app=theme",
		subHeader, "client", mailHeader, "client@acme.example", aliasHeader, "client")
}

func profileProxy(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set(subHeader, kim)
	w.Header().Set(mailHeader, "proxy@acme.example")
	w.Header().Set(aliasHeader, "proxy")
	w.Header().Set("Set-Cookie", "refresh=private-refresh")
	w.Header().Set("Authorization", "Bearer private-proxy")
	w.WriteHeader(http.StatusAccepted)
}

func builtIn(c *door.Config) {
	c.Browser.Sites = map[string]door.Site{site: localSite(func(http.ResponseWriter, *http.Request) (string, bool) { return kim, true })}
}

func noProfile(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	require.Equal(t, want, w.Code, w.Body.String())
	for _, name := range []string{subHeader, mailHeader, aliasHeader, "Authorization", "Cookie", "Set-Cookie", "Location"} {
		require.Empty(t, w.Header().Values(name), name)
	}
	require.NotContains(t, w.Body.String(), "private-")
	require.NotContains(t, w.Body.String(), workAddress)
}

func TestDoorPreservesEmailOwnershipAndAdministratorAccess(t *testing.T) {
	// The two applications already know the verified work address.
	admins := map[string]bool{workAddress: true}
	owners := map[string]string{workAddress: "existing account"}
	for _, tc := range []struct {
		mode             string
		site, restricted bool
	}{
		{"built-in", true, false},
		{"built-in with service", true, true},
		{"delegated", false, false},
		{"delegated with service", false, true},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			x := require.New(t)
			proxy, last := signInProxy(t, profileProxy)
			p := &profileRoster{addresses: []map[string]any{checkedAddress("kim@personal.example"), checkedAddress(workAddress)}}
			d := stand(t, nil, p.at(t), publishProfile, browser(proxy.URL, ""), func(c *door.Config) {
				if tc.site {
					builtIn(c)
				}
				if tc.restricted {
					restrictWiki(c)
				}
			})
			for _, alias := range []string{"kim", "renamed", ""} {
				p.alias = alias
				for _, auth := range []string{"Bearer rt_kim", "Bearer private-app"} {
					w := answer(d, profileRequest(auth))
					x.Equal(http.StatusOK, w.Code, w.Body.String())
					want := http.Header{subHeader: {kim}, mailHeader: {workAddress}, "Cache-Control": {"no-store"}}
					if alias != "" {
						want.Set(aliasHeader, alias)
					}
					if tc.site {
						want.Set("Cookie", "app=theme")
					}
					if auth == "Bearer private-app" {
						want.Set("Authorization", auth)
						if !tc.site {
							request := last.Swap(nil)
							x.NotNil(request)
							for _, name := range []string{subHeader, mailHeader, aliasHeader, "Authorization"} {
								x.Empty(request.Header.Values(name))
							}
							want.Set("Set-Cookie", "refresh=private-refresh")
						}
					}
					x.Nil(last.Load())
					x.Equal(want, w.Header())
					x.True(admins[w.Header().Get(mailHeader)])
					x.Equal("existing account", owners[w.Header().Get(mailHeader)])
				}
			}
			// The same session and key lose the address at the next request.
			p.addresses = nil
			for _, auth := range []string{"Bearer rt_kim", "Bearer private-app"} {
				noProfile(t, answer(d, profileRequest(auth)), http.StatusForbidden)
			}
			x.NotContains(d.log.String(), workAddress)
		})
	}
}

// Each service either inherits the deployment's mapping and policy or
// supplies its own. An identifier-only service never reads personal data.
func TestDoorSelectsOneHeaderMappingForTheService(t *testing.T) {
	x := require.New(t)
	p := &profileRoster{alias: "kim", addresses: []map[string]any{checkedAddress(workAddress), checkedAddress("kim@lab.example")}}
	lab := door.Service{
		ID: "lab", Hosts: []string{site}, Path: "/lab", Permission: "/door.Wiki/Enter",
		Headers: map[string]string{subHeader: "id", "X-Owner": "verified_email"},
		Email:   &door.EmailPolicy{Domain: "lab.example"},
	}
	d := stand(t, nil, p.at(t), publishProfile, restrictWiki, func(c *door.Config) {
		c.Services = append(c.Services, lab,
			door.Service{ID: "private", Hosts: []string{site}, Path: "/lab/private",
				Permission: "/door.Wiki/Enter", Headers: map[string]string{"X-Owner": "id"}},
			door.Service{ID: "alias", Hosts: []string{site}, Path: "/people",
				Permission: "/door.Wiki/Enter", Headers: map[string]string{subHeader: "id", aliasHeader: "alias"}},
			door.Service{ID: "empty", Hosts: []string{site}, Path: "/empty",
				Permission: "/door.Wiki/Enter", Headers: map[string]string{}})
	})
	// The deployment handed the door a snapshot.
	lab.Headers["X-Owner"] = "id"
	lab.Email.Domain = "acme.example"
	check := func(path string, want http.Header) {
		t.Helper()
		r := profileRequest("Bearer rt_kim")
		r.Header.Set("X-Forwarded-Uri", path)
		w := answer(d, r)
		x.Equal(200, w.Code, w.Body.String())
		want.Set("Cache-Control", "no-store")
		x.Equal(want, w.Header())
	}
	check("/lab/private/item", http.Header{"X-Owner": {kim}})
	check("/empty", http.Header{})
	x.Zero(p.gets)
	x.Zero(p.lists)
	check("/people", http.Header{subHeader: {kim}, aliasHeader: {"kim"}})
	x.Zero(p.lists)
	check("/lab/item", http.Header{subHeader: {kim}, "X-Owner": {"kim@lab.example"}})
	check("/home", http.Header{subHeader: {kim}, mailHeader: {workAddress}, aliasHeader: {"kim"}})
}

func TestOnlyTheSelectedServiceGetsTheWorkAddress(t *testing.T) {
	x := require.New(t)
	p := &profileRoster{addresses: []map[string]any{checkedAddress(workAddress)}}
	proxy, _ := signInProxy(t, profileProxy)
	d := stand(t, nil, p.at(t), restrictWiki, browser(proxy.URL, ""), func(c *door.Config) {
		c.Services = append(c.Services, door.Service{
			ID: "billing", Hosts: []string{site}, Path: "/billing", Permission: "/door.Wiki/Enter",
			Headers: map[string]string{subHeader: "id", mailHeader: "verified_email"},
			Email:   &door.EmailPolicy{Domain: "acme.example"},
		})
	})
	for _, auth := range []string{"Bearer rt_kim", "Bearer private-app"} {
		r := profileRequest(auth)
		home := answer(d, r)
		x.Equal(200, home.Code)
		x.Equal(kim, home.Header().Get(mailHeader))
		r.Header.Set("X-Forwarded-Uri", "/billing")
		owner := answer(d, r)
		x.Equal(200, owner.Code)
		x.Equal(kim, owner.Header().Get(subHeader))
		x.Equal(workAddress, owner.Header().Get(mailHeader))
	}
	x.Equal(2, p.lists)
	r := profileRequest("Bearer rt_other_tenant")
	r.Header.Set("X-Forwarded-Uri", "/billing")
	noProfile(t, answer(d, r), 403)
	x.Equal(2, p.lists)
}

func TestDoorWaitsForAnUnambiguousVerifiedAddress(t *testing.T) {
	unverified := checkedAddress(workAddress)
	delete(unverified, "dateVerified")
	incomplete := checkedAddress(workAddress)
	delete(incomplete, "tenantId")
	for _, tc := range []struct {
		name      string
		addresses []map[string]any
		offline   bool
		want      int
	}{
		{"unverified", []map[string]any{unverified}, false, 403},
		{"other domain", []map[string]any{checkedAddress("kim@other.example")}, false, 403},
		{"ambiguous", []map[string]any{checkedAddress(workAddress), checkedAddress("second@acme.example")}, false, 403},
		{"incomplete", []map[string]any{incomplete}, false, 503},
		{"lookup failure", nil, true, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &profileRoster{alias: "private-alias", addresses: tc.addresses, offline: tc.offline}
			proxy, _ := signInProxy(t, profileProxy)
			for _, with := range []func(*door.Config){builtIn, browser(proxy.URL, "")} {
				d := stand(t, nil, p.at(t), publishProfile, with)
				for _, auth := range []string{"Bearer rt_kim", "Bearer private-app"} {
					noProfile(t, answer(d, profileRequest(auth)), tc.want)
				}
				require.NotContains(t, d.log.String(), "private-")
			}
		})
	}
}

func TestDoorAppliesKeyScopeAndServiceGrantsBeforeProfileReads(t *testing.T) {
	p := &profileRoster{}
	proxy, _ := signInProxy(t, profileProxy)
	d := stand(t, nil, p.at(t), publishProfile, restrictWiki, browser(proxy.URL, ""))
	for _, tc := range []struct {
		auth, method string
		want         int
	}{
		{"Bearer rt_wrong_host", "GET", 403},
		{"Bearer rt_read", "POST", 403},
		{"Bearer rt_other_action", "GET", 403},
		{"Bearer rt_expired", "GET", 401},
		{"Bearer rt_revoked", "GET", 401},
	} {
		r := profileRequest(tc.auth)
		r.Header.Set("X-Forwarded-Method", tc.method)
		noProfile(t, answer(d, r), tc.want)
	}
	p.deny = true
	for _, auth := range []string{"Bearer rt_kim", "Bearer private-app"} {
		noProfile(t, answer(d, profileRequest(auth)), 403)
	}
	require.Zero(t, p.gets)
	require.Zero(t, p.lists)
}

func TestDelegatedProfileRequiresOneTrustedSubjectEvenWithoutServices(t *testing.T) {
	for _, sub := range [][]string{nil, {"kim"}, {kim, kim}} {
		proxy, _ := signInProxy(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header()[subHeader] = sub
			w.Header().Set("Set-Cookie", "refresh=private-refresh")
			w.WriteHeader(http.StatusAccepted)
		})
		d := stand(t, nil, publishProfile, browser(proxy.URL, ""))
		r := profileRequest("Bearer private-app")
		r.Header.Set(subHeader, kim)
		noProfile(t, answer(d, r), http.StatusServiceUnavailable)
		require.Zero(t, d.asked.Load())
	}
}

func TestIdentifierOnlyDoorStillPassesOnTheDelegatedResponse(t *testing.T) {
	proxy, _ := signInProxy(t, profileProxy)
	for _, headers := range []map[string]door.Says{nil, {subHeader: door.Identifier}} {
		d := stand(t, nil, browser(proxy.URL, ""), func(c *door.Config) { c.Headers = headers })
		w := answer(d, profileRequest("Bearer private-app"))
		require.Equal(t, http.StatusAccepted, w.Code)
		require.Equal(t, "proxy@acme.example", w.Header().Get(mailHeader))
		require.Equal(t, "proxy", w.Header().Get(aliasHeader))
		require.Zero(t, d.asked.Load())
	}
}
