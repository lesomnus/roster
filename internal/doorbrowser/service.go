// Package doorbrowser is the optional OIDC client for a site's Door.
// The reverse proxy asks Door privately. Only the login, callback and
// site logout endpoints below are exposed to the browser.
package doorbrowser

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/auth/authsession"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
	"github.com/lesomnus/roster/internal/doorbrowser/config"
	"github.com/lesomnus/roster/internal/doorpg"
)

type Secret = config.Secret
type SiteConfig = config.SiteConfig
type SessionConfig = config.SessionConfig

const (
	cookie = "__Host-roster_door"
	wait   = 5 * time.Second
)

// Service holds the public handler, the adapters for ForwardAuth and their
// single optional connection pool. Sites is keyed by the host Door checks.
type Service struct {
	Sites  map[string]door.Site
	public map[string]*site
	db     *doorpg.DB
}

type site struct {
	origin             *url.URL
	id, client, issuer string
	keys               *bearer.Callers
	sessions           *authsession.Sessions
	stored             *doorpg.Store
	page               http.ServeMux
}

func Open(ctx context.Context, sites []SiteConfig, postgres Secret, keys *bearer.Callers) (*Service, error) {
	if err := config.Check(sites, postgres); err != nil {
		return nil, err
	}
	if keys == nil {
		return nil, errors.New("door.browser: the client that checks accounts is required")
	}
	s := &Service{Sites: map[string]door.Site{}, public: map[string]*site{}}
	if !postgres.IsZero() {
		dsn, err := postgres.Value()
		if err != nil {
			return nil, errors.New("door.browser.postgres: cannot read the DSN")
		}
		open, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		s.db, err = doorpg.Open(open, dsn)
		if err != nil {
			return nil, fmt.Errorf("door.browser.postgres: %w", err)
		}
	}
	for i, c := range sites {
		h, err := s.build(c, keys)
		if err != nil {
			s.Close()
			return nil, fmt.Errorf("door.browser.sites[%d]: %w", i, err)
		}
		s.Sites[strings.ToLower(h.origin.Hostname())] = h
		s.public[strings.ToLower(h.origin.Host)] = h
	}
	return s, nil
}

func (s *Service) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

func (s *Service) build(c SiteConfig, keys *bearer.Callers) (*site, error) {
	origin, err := url.Parse(c.Origin)
	if err != nil {
		return nil, err
	}
	h := &site{origin: origin, id: c.ID, client: c.ClientID, issuer: c.Issuer, keys: keys}
	opts := []authsession.Option{
		authsession.WithCookie(cookie), authsession.WithLifetime(c.Session.Life()), authsession.WithIdle(c.Session.Idle),
	}
	if origin.Scheme == "http" {
		opts = append(opts, authsession.Insecure())
	}
	if c.Session.Store == "postgres" {
		h.stored = s.db.Site(c.ID)
		h.sessions = authsession.New(h.stored, opts...)
	} else {
		var raw [][]byte
		for _, seal := range c.Session.Seal {
			v, err := seal.Value()
			if err != nil {
				return nil, errors.New("session.seal: cannot read cookie key")
			}
			key, err := base64.StdEncoding.DecodeString(v)
			if err != nil {
				return nil, errors.New("session.seal: invalid cookie key")
			}
			raw = append(raw, key)
		}
		sealed, err := authsession.NewSealed(raw...)
		if err != nil {
			return nil, err
		}
		h.sessions = authsession.New(siteCookie{sealed}, opts...)
	}
	pageConfig := authoidc.PageConfig{Origin: c.Origin, Issuer: c.Issuer, ClientId: c.ClientID}
	v, err := c.ClientSecret.Value()
	if err != nil || pageConfig.ClientSecret.UnmarshalText([]byte(v)) != nil {
		return nil, errors.New("client_secret: cannot read client secret")
	}
	page, err := authoidc.NewPage(pageConfig, h.sessions,
		authoidc.WithPageSession(h.signedIn), authoidc.WithRefused(refused))
	if err != nil {
		return nil, err
	}
	page.Mount(&h.page)
	return h, nil
}

// Page stores the ID token alongside the subject. With a large token a
// browser may discard the resulting cookie and keep returning to login.
// Reserve 128 bytes of the 4096-byte cookie budget for its name and attributes.
type siteCookie struct{ *authsession.Sealed }

func (c siteCookie) Seal(v authsession.Session) (string, error) {
	key, err := c.Sealed.Seal(v)
	if len(key) > 4096-128 {
		return "", errors.New("door: session too large for a browser cookie, request fewer claims or use postgres")
	}
	return key, err
}

// signedIn checks a verified subject in the same tenant and with the same
// client that checks a person's scoped key. Save the issuer's iat separately
// from auth_time, which can precede this sign-in by the lifetime of the SSO.
func (h *site) signedIn(ctx context.Context, in authoidc.PageSignedIn) (authsession.Session, error) {
	v, err := authoidc.SubjectSession(ctx, in)
	if err != nil {
		return v, err
	}
	issued := in.IdToken.IssuedAt
	if issued.IsZero() || issued.After(time.Now().Add(time.Minute)) {
		return v, authoidc.ErrSignInRefused
	}
	who, err := h.keys.Subject(ctx, v.Id, issued)
	if err != nil {
		return v, err
	}
	// For a stored session, confirm replacement before authorizing a
	// fresh session. Take this step only after verifying the code and
	// account, so an invalid callback cannot end an existing sign-in.
	if old, ok := ctx.Value(replacing{}).(string); ok {
		if err := h.stored.Del(ctx, old); err != nil {
			return v, authoidc.ErrIssuerUnavailable
		}
	}
	v.Id, v.TenantId = who.Holder, who.Tenant
	v.Held = map[string]string{
		"site": h.id, "origin": h.origin.String(), "client": h.client, "issuer": h.issuer,
		"issued": strconv.FormatInt(issued.Unix(), 10),
	}
	return v, nil
}

func refused(w http.ResponseWriter, _ *http.Request, err error) {
	var refusal *authoidc.Refused
	switch {
	case errors.Is(err, authoidc.ErrIssuerUnavailable), errors.Is(err, bearer.ErrUnreachable):
		unavailable(w)
	case errors.Is(err, authoidc.ErrPageFlowTooLarge):
		http.Error(w, "this address is too long for sign-in. Start from a shorter address.", http.StatusRequestURITooLong)
	case errors.As(err, &refusal) && refusal.Code == "access_denied":
		http.Error(w, "access to this site was denied", http.StatusForbidden)
	case errors.Is(err, authoidc.ErrSignInRefused):
		http.Error(w, "the sign-in did not complete", http.StatusBadRequest)
	default:
		http.Error(w, "the account cannot sign in here", http.StatusForbidden)
	}
}

func unavailable(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "5")
	http.Error(w, "the sign-in service is unavailable", http.StatusServiceUnavailable)
}
