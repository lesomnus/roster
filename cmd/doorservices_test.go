package cmd_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
	"github.com/lesomnus/roster/internal/doorbrowser"
)

// The same request to a listed host asks a script to sign in, and to an
// unlisted host gets no invitation. Both paths are exercised without a key.
func TestDoorServicesAreAppliedWithEitherBrowser(t *testing.T) {
	const services = `  services:
    - id: wiki
      hosts: [wiki.example.com, docs.example.com]
      path: /team
      app: 01020304-0506-8708-8902-0b0c0d0e0f10
      permission: /wiki.Site/Enter
    - id: payroll
      hosts: [payroll.example.com]
      permission: /door.Payroll/Enter
`
	const local = `    addr: :4182
    sites:
      - id: wiki
        origin: https://wiki.example.com
        issuer: https://issuer.example.com
        client_id: wiki
        client_secret: wiki-secret
        session:
          seal: [MDEyMzQ1Njc4OTAxMjM0NTY3ODkwMTIzNDU2Nzg5MDE=]
`
	base := strings.Replace(doorBlock("unused"), "${file:unused}", "rk_supersecret", 1)
	for _, tc := range []struct {
		name, file string
	}{
		{"delegated", base + services},
		{"built-in and delegated", base + local + services},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			c, out, err := rosterSays(t, tc.file, "config")
			x.NoError(err)
			x.Contains(out, "/wiki.Site/Enter")
			x.NotContains(out, "rk_supersecret")
			x.NoError(c.Meant())
			x.Equal([]door.Service{
				{ID: "wiki", Hosts: []string{"wiki.example.com", "docs.example.com"}, Path: "/team", App: "01020304-0506-8708-8902-0b0c0d0e0f10", Permission: "/wiki.Site/Enter"},
				{ID: "payroll", Hosts: []string{"payroll.example.com"}, Permission: "/door.Payroll/Enter"},
			}, c.Door.Services)
			d, err := c.Door.BuildWithSites(nil, func(keys *bearer.Callers) (map[string]door.Site, error) {
				b := c.Door.Browser
				s, err := doorbrowser.Open(t.Context(), b.Sites, b.Postgres, keys)
				x.NoError(err)
				t.Cleanup(func() { x.NoError(s.Close()) })
				return s.Sites, nil
			})
			x.NoError(err)
			x.Equal(http.StatusUnauthorized, serviceResponse(d, "wiki.example.com", "/team/project"))
			x.Equal(http.StatusUnauthorized, serviceResponse(d, "docs.example.com", "/team"))
			x.Equal(http.StatusForbidden, serviceResponse(d, "wiki.example.com", "/teamwork"))
			x.Equal(http.StatusForbidden, serviceResponse(d, "other.example.com", "/"))
		})
	}
}

func serviceResponse(d *door.Door, host, path string) int {
	r := httptest.NewRequest("GET", "http://door/", nil)
	r.Header.Set("X-Forwarded-Host", host)
	r.Header.Set("X-Forwarded-Method", "GET")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Uri", path)
	w := httptest.NewRecorder()
	d.ServeHTTP(w, r)
	return w.Code
}

func TestDoorServicesOmittedOrInvalid(t *testing.T) {
	x := require.New(t)
	base := strings.Replace(doorBlock("unused"), "${file:unused}", "rk_supersecret", 1)
	c, _, err := rosterSays(t, base, "config")
	x.NoError(err)
	x.Nil(c.Door.Services)
	d, err := c.Door.Build(nil)
	x.NoError(err)
	x.Equal(http.StatusUnauthorized, serviceResponse(d, "other.example.com", "/"))

	for _, rules := range []string{
		"[]",
		"[{id: wiki, hosts: [wiki.example.com]}]",
		"[{id: wiki, hosts: [wiki.example.com], permission: /wiki.Site/Enter}, {id: manuals, hosts: [wiki.example.com], permission: /manuals.Site/Enter}]",
	} {
		c, _, err := rosterSays(t, base+"  services: "+rules+"\n", "config")
		x.NoError(err)
		x.NotNil(c.Door.Services)
		x.ErrorContains(c.Meant(), "door.services")
		_, err = c.Door.Build(nil)
		x.ErrorContains(err, "door.services")
	}

	// A deployment replacing a site's list through the environment gets
	// the same refusal for an empty policy, even over a valid file.
	t.Setenv("ROSTER_DOOR_SERVICES", "[]")
	c, _, err = rosterSays(t, base+"  services: [{id: wiki, hosts: [wiki.example.com], permission: /wiki.Site/Enter}]\n", "config")
	x.NoError(err)
	x.ErrorContains(c.Meant(), "door.services")
}

// A service inherits the whole policy or supplies its own. In particular,
// it cannot silently select an address using the deployment's domain.
func TestDoorServiceRefusesAPartialHeaderPolicy(t *testing.T) {
	work := &door.EmailPolicy{Domain: "example.com"}
	headers := map[string]string{"X-User": "id", "X-Email": "verified_email"}
	for _, tc := range []struct {
		name    string
		headers map[string]string
		email   *door.EmailPolicy
	}{
		{"email alone", nil, work},
		{"no service domain", headers, nil},
		{"unused domain", map[string]string{"X-User": "id"}, work},
		{"invalid domain", headers, &door.EmailPolicy{Domain: "Example.com"}},
		{"unknown word", map[string]string{"X-User": "alais"}, nil},
		{"reserved cookie", map[string]string{"Cookie": "id"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			c := aDoorBlock(t)
			c.Headers, c.Email = headers, work
			c.Services = []door.Service{{
				ID: "wiki", Hosts: []string{"wiki.example.com"}, Permission: "/door.Wiki/Enter",
				Headers: tc.headers, Email: tc.email,
			}}
			err := c.Meant()
			x.ErrorContains(err, "door.services")
			x.ErrorContains(err, "wiki")
			_, err = c.Build(nil)
			x.ErrorContains(err, "door.services")
		})
	}
}
