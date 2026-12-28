package door

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func serviceHeaders(host, uri string) http.Header {
	h := make(http.Header)
	h.Set("X-Forwarded-Host", host)
	h.Set("X-Forwarded-Method", "GET")
	h.Set("X-Forwarded-Proto", "https")
	h.Set("X-Forwarded-Uri", uri)
	return h
}

func matchService(r routes, h http.Header) (Service, bool) {
	a, err := about(h)
	if err != nil {
		return Service{}, false
	}
	return r.match(a, h)
}

func TestServicesChooseTheMostSpecificSegmentAtEachAlias(t *testing.T) {
	const app = "01020304-0506-8708-8902-0b0c0d0e0f10"
	c := []Service{
		{ID: "edit", Hosts: []string{"one.test"}, Path: "/wiki/edit/", Permission: "/wiki.Editor/Enter"},
		{ID: "wiki", Hosts: []string{"one.test", "two.test"}, Path: "/wiki", App: app, Permission: "/wiki.Page/Read"},
		{ID: "home", Hosts: []string{"one.test"}, Permission: "/door.Home/Enter"},
	}
	r, err := newRoutes(c)
	require.NoError(t, err)
	c[1].ID, c[1].Hosts[1], c[1].Permission = "changed", "new.test", "/wiki.Page/Write"
	for _, tc := range []struct{ host, uri, want string }{
		{"one.test", "/", "home"},
		{"one.test", "/?target=/wiki", "home"},
		{"one.test", "/wiki?compare=/a%2C/b", "wiki"},
		{"one.test", "/wiki", "wiki"},
		{"one.test", "/wiki/edit", "edit"},
		{"one.test", "/wiki/edit/heading", "edit"},
		{"one.test", "/wiki/editor", "wiki"},
		{"one.test", "/wikipedia", "home"},
		{"one.test", "/%77iki/edit?back=%2Fother", "edit"},
		{"TWO.test.:8443", "/wiki/", "wiki"},
		{"two.test", "/wiki/report%20name?name=a,b", "wiki"},
		{"two.test", "/wiki/edit", "wiki"},
		{"two.test", "/wikipedia", ""},
		{"two.test", "/", ""},
		{"new.test", "/wiki", ""},
		{"three.test", "/wiki", ""},
	} {
		s, ok := matchService(r, serviceHeaders(tc.host, tc.uri))
		require.Equal(t, tc.want != "", ok, "%+v", tc)
		require.Equal(t, tc.want, s.ID, "%+v", tc)
		if s.ID == "wiki" {
			require.Equal(t, app, s.App)
			require.Equal(t, "two.test", s.Hosts[1])
			require.Equal(t, "/wiki.Page/Read", s.Permission)
		}
	}
	// An alias shares the service permission. A key must still name the
	// actual host requested, even if it covers a different alias.
	scope, err := ParseScope("one.test")
	require.NoError(t, err)
	require.False(t, scope.Covers("TWO.test.:8443"))
}

func TestAmbiguousServiceMappingsAreRefusedAtStartup(t *testing.T) {
	r, err := newRoutes(nil)
	require.NoError(t, err)
	require.Nil(t, r)
	_, err = newRoutes([]Service{})
	require.ErrorContains(t, err, "door: Services:")

	base := Service{ID: "wiki", Hosts: []string{"wiki.test", "docs.test"}, Path: "/wiki", Permission: "/wiki.Page/Read"}
	for name, change := range map[string]func(*Service){
		"empty ID":        func(s *Service) { s.ID = "" },
		"space in ID":     func(s *Service) { s.ID = "wiki read" },
		"no host":         func(s *Service) { s.Hosts = nil },
		"wildcard":        func(s *Service) { s.Hosts = []string{"*.test"} },
		"port":            func(s *Service) { s.Hosts = []string{"wiki.test:443"} },
		"duplicate alias": func(s *Service) { s.Hosts = []string{"wiki.test", "wiki.test"} },
		"app":             func(s *Service) { s.App = "a name" },
		"no permission":   func(s *Service) { s.Permission = "" },
		"pattern":         func(s *Service) { s.Permission = "/wiki.Page/*" },
		"path":            func(s *Service) { s.Path = "wiki" },
		"query":           func(s *Service) { s.Path = "/wiki?mode=edit" },
	} {
		bad := base
		change(&bad)
		_, err := newRoutes([]Service{bad})
		require.ErrorContains(t, err, "door: Services:", name)
	}
	for _, other := range []Service{
		{ID: base.ID, Hosts: []string{"elsewhere.test"}, Permission: base.Permission},
		{ID: "another", Hosts: []string{"docs.test"}, Path: "/wiki/", Permission: base.Permission},
		{ID: "another", Hosts: []string{"docs.test"}, Path: "/%77iki", Permission: base.Permission},
	} {
		_, err := newRoutes([]Service{base, other})
		require.ErrorContains(t, err, "door: Services:")
	}
}

func TestForwardedServiceRequiresAnUnambiguousTarget(t *testing.T) {
	r, err := newRoutes([]Service{{ID: "home", Hosts: []string{"one.test"}, Permission: "/door.Home/Enter"}})
	require.NoError(t, err)
	for _, name := range []string{"Host", "Method", "Proto", "Uri"} {
		key := "X-Forwarded-" + name
		h := serviceHeaders("one.test", "/")
		h.Add(key, h.Get(key))
		_, ok := matchService(r, h)
		require.False(t, ok, "duplicate %s", key)
		h.Del(key)
		_, ok = matchService(r, h)
		require.False(t, ok, "missing %s", key)
	}
	for name, values := range map[string][]string{
		"Host":   {"one.test:", "one.test:zero", "one.test:0", "one.test:65536", "[one.test]:443", "one.test,other.test"},
		"Method": {"GET,POST", "GET POST"},
		"Proto":  {"ftp", "https,http"},
		"Uri": {"", "relative", "https://one.test/", "//one.test", "/one,/two", "/one?compare=/a,/b", "/one#two",
			"/one/../two", "/one/%2E", "/one//two", "/one%2Ftwo", "/one%5Ctwo", "/one\\two",
			"/one%252ftwo", "/one%", "/one%00", "/one%7F", "/one%FF", "/one;param=x"},
	} {
		for _, value := range values {
			h := serviceHeaders("one.test", "/")
			h.Set("X-Forwarded-"+name, value)
			_, ok := matchService(r, h)
			require.False(t, ok, "%s %q", name, value)
		}
	}
}
