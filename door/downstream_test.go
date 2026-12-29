package door_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/door"
)

// Two routes on the same host. Only the signed route delegates entry.
func downstreamWiki(c *door.Config) {
	s := &c.Services[0]
	s.Path, s.Authorization, s.Permission = "/private", "downstream", ""
	s.Headers = map[string]string{}
	c.Services = append(c.Services, door.Service{
		ID: "home", Hosts: []string{site}, Path: "/home", Authorization: "permission", Permission: "/door.Wiki/Enter",
	})
}

func TestDownstreamKeepsTheKeyRestrictionsAndHolderEnd(t *testing.T) {
	x := require.New(t)
	f := &assertionRoster{now: now, keyEnd: now.Add(time.Hour), holderEnd: now.Add(time.Minute), denied: true}
	var signed []door.Assertion
	d := stand(t, nil, f.at(t), signedWiki(&door.AssertionPolicy{Audience: "wiki"}, func(_ context.Context, v door.Assertion) (string, error) {
		signed = append(signed, v)
		return "signed", nil
	}), downstreamWiki)
	key := func() *http.Request { return atWiki("Authorization", "Bearer rt_kim") }
	denied := func(r *http.Request, status int) {
		t.Helper()
		w := answer(d, r)
		noProfile(t, w, status)
		x.Empty(w.Header().Values(door.AssertionHeader))
	}
	w := answer(d, key())
	x.Equal(200, w.Code, w.Body.String())
	x.Equal("signed", w.Header().Get(door.AssertionHeader))
	x.Empty(w.Header().Values("Authorization"))
	x.Empty(w.Header().Values(subHeader))
	x.Len(signed, 1)
	x.True(f.holderEnd.Equal(signed[0].Until))
	for _, path := range []string{"/home", "/unmatched"} {
		r := key()
		r.Header.Set("X-Forwarded-Uri", path)
		denied(r, 403)
	}
	f.revoked = true
	denied(key(), 401)
	f.revoked = false
	// Even a grant covering the sibling service cannot turn a key
	// naming actions into an identity-only key.
	f.denied = false
	for _, action := range []string{"/door.Wiki/Enter", "/door.*/*", "/*.*/*"} {
		f.actions = []string{action}
		denied(key(), 403)
	}
	f.actions, f.anyAction = nil, true
	denied(key(), 403)
	x.Len(signed, 1)
}

func TestDownstreamKeepsHostMethodAndVerifiedEmailChecks(t *testing.T) {
	x := require.New(t)
	f := &profileRoster{deny: true, addresses: []map[string]any{checkedAddress(workAddress)}}
	p := &door.AssertionPolicy{Audience: "wiki", Claims: []string{"email"}, Email: &door.EmailPolicy{Domain: "acme.example"}}
	calls := 0
	d := stand(t, nil, f.at(t), signedWiki(p, func(_ context.Context, v door.Assertion) (string, error) {
		calls++
		x.Equal("HEAD", v.Method)
		x.Equal(site, v.Host)
		x.Equal(workAddress, v.Email)
		return "signed", nil
	}), downstreamWiki)
	check := func(key, method string, status int) {
		t.Helper()
		r := atWiki("Authorization", "Bearer "+key)
		r.Header.Set("X-Forwarded-Method", method)
		w := answer(d, r)
		if status == 200 {
			x.Equal(status, w.Code, w.Body.String())
			x.Equal("signed", w.Header().Get(door.AssertionHeader))
		} else {
			noProfile(t, w, status)
			x.Empty(w.Header().Values(door.AssertionHeader))
		}
	}
	check("rt_read", "HEAD", 200)
	check("rt_wrong_host", "GET", 403)
	check("rt_read", "OPTIONS", 403)
	check("rt_kim", "POST", 403)
	check("rt_other_tenant", "GET", 403)
	f.addresses = nil
	check("rt_read", "GET", 403)
	x.Equal(1, calls)
}

func TestDownstreamRequiresAKeyEvenWithASiteOrProxySession(t *testing.T) {
	for _, mode := range []string{"built-in", "delegated"} {
		t.Run(mode, func(t *testing.T) {
			proxy, seen := signInProxy(t, profileProxy)
			f := &profileRoster{}
			d := stand(t, nil, f.at(t), signedWiki(&door.AssertionPolicy{Audience: "wiki"}, func(context.Context, door.Assertion) (string, error) {
				t.Fatal("unexpected assertion for a browser")
				return "", nil
			}), downstreamWiki, browser(proxy.URL, ""), func(c *door.Config) {
				if mode == "built-in" {
					builtIn(c)
				}
			})
			r := atWiki("Cookie", "session=private-browser", "Accept", "text/html")
			w := answer(d, r)
			noProfile(t, w, 401)
			require.Empty(t, w.Header().Values(door.AssertionHeader))
			require.Nil(t, seen.Load())
			r.Header.Set("X-Forwarded-Uri", "/home")
			w = answer(d, r)
			require.Equal(t, 200, w.Code)
			require.Equal(t, kim, w.Header().Get(subHeader))
			require.Empty(t, w.Header().Values(door.AssertionHeader))
		})
	}
}
