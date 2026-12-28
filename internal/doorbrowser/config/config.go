// Package config is the part of Door's browser sign-in a configuration
// reader can check without opening a database or contacting an issuer.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/xli/cfg"

	"github.com/lesomnus/roster/door"
)

type Secret = cfg.SecretOf[string, cfg.TrimSpaceDecoder]

// SiteConfig binds one OIDC client and session policy to one known origin.
// A hostname may occur only once. Cookies are shared across ports on a host.
type SiteConfig struct {
	ID           string        `yaml:"id"`
	Origin       string        `yaml:"origin"`
	Issuer       string        `yaml:"issuer"`
	ClientID     string        `yaml:"client_id"`
	ClientSecret Secret        `yaml:"client_secret"`
	Session      SessionConfig `yaml:"session"`
}

type SessionConfig struct {
	Store    string        `yaml:"store"`
	Lifetime time.Duration `yaml:"lifetime"`
	Idle     time.Duration `yaml:"idle"`
	Seal     []Secret      `yaml:"seal"`
}

const DefaultLifetime = 15 * time.Minute

func (c SessionConfig) Life() time.Duration {
	if c.Lifetime == 0 {
		return DefaultLifetime
	}
	return c.Lifetime
}

func secureURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#") {
		return nil
	}
	if strings.HasSuffix(u.Host, ":") {
		return nil
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return nil
		}
	}
	if u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()) {
		return u
	}
	return nil
}

// Check rejects an ambiguous policy at startup. An omitted store selects
// sealed cookies only within an explicitly configured browser site.
func Check(sites []SiteConfig, postgres Secret) error {
	ids, hosts, seals := map[string]bool{}, map[string]bool{}, map[string]bool{}
	needDB := false
	for i, site := range sites {
		at := fmt.Sprintf("door.browser.sites[%d]", i)
		if site.ID == "" || strings.TrimSpace(site.ID) != site.ID || ids[site.ID] {
			return fmt.Errorf("%s.id: give each site a distinct, stable name", at)
		}
		ids[site.ID] = true
		u := secureURL(site.Origin)
		if u == nil || u.Path != "" || u.Scheme+"://"+u.Host != site.Origin || strings.HasSuffix(u.Hostname(), ".") {
			return fmt.Errorf("%s.origin: expected an HTTPS origin (HTTP on loopback) with no path", at)
		}
		// The browser lowercases hosts and omits default ports in Origin.
		// Reject spellings that would make a registered redirect disagree
		// with the request at ForwardAuth or logout.
		host := u.Hostname()
		if host != strings.ToLower(host) || strings.HasPrefix(u.Port(), "0") ||
			u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80" {
			return fmt.Errorf("%s.origin: use a lowercase hostname and omit the default port", at)
		}
		if !door.ValidSiteHost(host) {
			return fmt.Errorf("%s.origin: expected a hostname a door key can name", at)
		}
		if hosts[host] {
			return fmt.Errorf("%s.origin: another site already names this host", at)
		}
		hosts[host] = true
		if secureURL(site.Issuer) == nil {
			return fmt.Errorf("%s.issuer: expected HTTPS (HTTP on loopback), without credentials, query or fragment", at)
		}
		if strings.TrimSpace(site.ClientID) == "" {
			return fmt.Errorf("%s.client_id: a registered OIDC client is required", at)
		}
		if v, err := site.ClientSecret.Value(); err != nil || v == "" {
			return fmt.Errorf("%s.client_secret: a readable secret is required", at)
		}
		session := site.Session
		if session.Lifetime < 0 {
			return fmt.Errorf("%s.session.lifetime: must be positive when set", at)
		}
		switch session.Store {
		case "", "cookie":
			if session.Idle != 0 {
				return fmt.Errorf("%s.session.idle: a sealed cookie only has a fixed lifetime", at)
			}
			if len(session.Seal) == 0 {
				return fmt.Errorf("%s.session.seal: at least one cookie key is required", at)
			}
			for _, key := range session.Seal {
				v, err := key.Value()
				raw, decErr := base64.StdEncoding.DecodeString(v)
				if err != nil || decErr != nil || len(raw) != authsession.KeySize {
					return fmt.Errorf("%s.session.seal: expected a base64-encoded 32-byte key", at)
				}
				if seals[string(raw)] {
					return fmt.Errorf("%s.session.seal: each cookie key must be unique to one site", at)
				}
				seals[string(raw)] = true
			}
		case "postgres":
			needDB = true
			if len(session.Seal) > 0 {
				return fmt.Errorf("%s.session.seal: only cookie sessions take seal keys", at)
			}
			if session.Idle < 0 || session.Idle > session.Life() {
				return fmt.Errorf("%s.session.idle: must be between zero and the lifetime", at)
			}
		default:
			return fmt.Errorf("%s.session.store: expected cookie or postgres", at)
		}
	}
	if needDB {
		if v, err := postgres.Value(); err != nil || v == "" {
			return errors.New("door.browser.postgres: a readable DSN is required for PostgreSQL sessions")
		}
	} else if !postgres.IsZero() {
		return errors.New("door.browser.postgres: no site uses PostgreSQL sessions")
	}
	return nil
}
