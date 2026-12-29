package door

import (
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lesomnus/roster/bearer"
)

// Service names an entry policy and every address it protects.
// ID stays the same across host aliases. The optional Path starts on a
// segment boundary and includes its descendants. An empty App asks about
// the door's own roles. Otherwise App is the target app's holder UUID.
type Service struct {
	ID         string   `yaml:"id"`
	Hosts      []string `yaml:"hosts"`
	Path       string   `yaml:"path"`
	App        string   `yaml:"app"`
	Permission string   `yaml:"permission"`

	// Authorization defaults to "permission". With "downstream" the
	// signed upstream decides entry for an identity-only key.
	Authorization string `yaml:"authorization"`

	// Headers replaces the deployment's identity mapping for this
	// service. Omit both fields to inherit the deployment's policy.
	Headers map[string]string `yaml:"headers"`
	Email   *EmailPolicy      `yaml:"email"`

	// Assertion opts this service's scoped keys into signed identity.
	Assertion *AssertionPolicy `yaml:"assertion"`
}

func (s Service) downstream() bool { return s.Authorization == "downstream" }

func (s Service) allowsKey(who bearer.Caller) bool {
	if s.downstream() {
		return who.IdentityOnlyKey()
	}
	return who.AllowsServiceKey(s.App, s.Permission)
}

// routes indexes the configured services by host, then by path.
type routes map[string]map[string]Service

func newRoutes(services []Service) (routes, error) {
	if services == nil {
		return nil, nil
	}
	if len(services) == 0 {
		return nil, fmt.Errorf("door: Services: list at least one service or omit the policy")
	}

	ids := make(map[string]bool)
	audiences := make(map[string]bool)
	r := make(routes)
	for i, s := range services {
		switch {
		case !token(s.ID) || ids[s.ID]:
			return nil, fmt.Errorf("door: Services: entry %d needs a distinct id written as one HTTP token", i)
		case len(s.Hosts) == 0:
			return nil, fmt.Errorf("door: Services: %s needs at least one host", s.ID)
		}
		switch s.Authorization {
		case "", "permission":
			if s.App != "" && !bearer.ValidID(s.App) {
				return nil, fmt.Errorf("door: Services: %s.app needs a canonical holder UUID", s.ID)
			}
			if !bearer.ValidPermission(s.Permission) {
				return nil, fmt.Errorf("door: Services: %s.permission needs one concrete /package.Service/Method", s.ID)
			}
		case "downstream":
			if s.App != "" || s.Permission != "" {
				return nil, fmt.Errorf("door: Services: %s.authorization downstream conflicts with app and permission", s.ID)
			}
			if s.Assertion == nil {
				return nil, fmt.Errorf("door: Services: %s.authorization downstream requires an assertion", s.ID)
			}
		default:
			return nil, fmt.Errorf("door: Services: %s.authorization must be permission or downstream", s.ID)
		}
		ids[s.ID] = true
		if s.Assertion != nil {
			policy, err := s.Assertion.checked()
			if err != nil {
				return nil, fmt.Errorf("door: Services: %s.assertion: %w", s.ID, err)
			}
			if audiences[policy.Audience] {
				return nil, fmt.Errorf("door: Services: %s.assertion: audience must be unique to this service", s.ID)
			}
			audiences[policy.Audience] = true
			s.Assertion = policy
		}
		prefix := "/"
		if s.Path != "" {
			var ok bool
			prefix, ok = servicePath(s.Path)
			if !ok {
				return nil, fmt.Errorf("door: Services: %s.path needs an absolute path without a query or fragment", s.ID)
			}
		}
		s.Hosts = slices.Clone(s.Hosts)
		for _, host := range s.Hosts {
			if !ValidSiteHost(host) {
				return nil, fmt.Errorf("door: Services: %s.hosts needs lowercase hostnames without ports or trailing dots", s.ID)
			}
			if r[host] == nil {
				r[host] = make(map[string]Service)
			}
			if prev, ok := r[host][prefix]; ok {
				return nil, fmt.Errorf("door: Services: %s and %s name the same host and path", prev.ID, s.ID)
			}
			r[host][prefix] = s
		}
	}
	return r, nil
}

// servicePath decodes once for comparison. A separator must be literal, and
// any path that would change under cleanup is ambiguous between proxies.
func servicePath(raw string) (string, bool) {
	if !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, " \t\r\n") {
		return "", false
	}
	p, err := url.PathUnescape(raw)
	if err != nil || !utf8.ValidString(p) || strings.ContainsFunc(p, unicode.IsControl) ||
		strings.ContainsAny(p, "\\%?#;") || strings.Count(p, "/") != strings.Count(raw, "/") ||
		strings.Contains(p, "//") {
		return "", false
	}
	if p != "/" {
		p = strings.TrimSuffix(p, "/")
	}
	return p, path.Clean(p) == p
}

// match follows about, which read the single forwarded host and method.
// Require the proxy's original URI and scheme even for a host-wide rule.
// Otherwise a missing path could select a broader permission.
func (r routes) match(a asked, h http.Header) (Service, bool) {
	byPath := r[a.host]
	proto, uri := h.Values("X-Forwarded-Proto"), h.Values("X-Forwarded-Uri")
	if byPath == nil || !token(a.method) || len(proto) != 1 || (proto[0] != "https" && proto[0] != "http") ||
		len(uri) != 1 || strings.ContainsAny(uri[0], "# \t\r\n") || strings.Contains(uri[0], ",/") {
		return Service{}, false
	}
	// SplitHostPort in hostname also accepts nonnumeric ports and
	// bracketed names. Only a DNS name and an optional TCP port belong here.
	host, port, hasPort := strings.Cut(h.Get("X-Forwarded-Host"), ":")
	if strings.Trim(host, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-") != "" {
		return Service{}, false
	}
	if hasPort {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return Service{}, false
		}
	}

	raw, _, _ := strings.Cut(uri[0], "?")
	p, ok := servicePath(raw)
	if !ok {
		return Service{}, false
	}
	// At most one prefix of any given length can match. Order in the
	// configuration cannot change which permission a request requires.
	var longest string
	for prefix := range byPath {
		if len(prefix) > len(longest) && (prefix == "/" || p == prefix || strings.HasPrefix(p, prefix+"/")) {
			longest = prefix
		}
	}
	s, ok := byPath[longest]
	return s, ok
}
