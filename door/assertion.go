package door

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/lesomnus/roster/bearer"
)

// AssertionHeader carries a signed assertion from the private ForwardAuth
// response to the upstream selected by the proxy.
const AssertionHeader = "X-Door-Assertion"

// AssertionPolicy selects the audience and optional claims for one service.
// It applies to scoped keys on GET and HEAD requests only.
type AssertionPolicy struct {
	Audience          string       `yaml:"audience"`
	Claims            []string     `yaml:"claims"`
	Email             *EmailPolicy `yaml:"email"`
	GroupClient       string       `yaml:"group_client"`
	IdentityProviders []string     `yaml:"identity_providers"`
}

// Assertion holds verified inputs for one request. A nil list omits its
// claim. A non-nil empty list means a successful lookup found no matches.
type Assertion struct {
	Subject, TenantID, Audience, Host, Method, Email string
	Groups, Identities                               []string
	Until                                            time.Time
}

// AssertionIssuer signs a request for a configured audience. The lifetime
// must end no later than Until, even if the issuer normally allows longer.
type AssertionIssuer interface {
	Issue(context.Context, Assertion) (string, error)
}

// ValidAssertionAudience accepts a single exact audience, up to 255 ASCII bytes.
func ValidAssertionAudience(v string) bool {
	return v != "" && len(v) <= 255 && !strings.ContainsFunc(v, func(r rune) bool {
		return r < '!' || r > '~' || r == ',' || r == '*'
	})
}

// Keep the signed header and spellings that a downstream server can read
// as that header out of both user-defined mappings and proxy pass-through.
func assertionHeader(name string) bool {
	if len(name) != len(AssertionHeader) {
		return false
	}
	folded := strings.Map(func(r rune) rune {
		if 'a' <= r && r <= 'z' || 'A' <= r && r <= 'Z' || '0' <= r && r <= '9' {
			return r
		}
		return '-'
	}, name)
	return strings.EqualFold(folded, AssertionHeader)
}

func (p AssertionPolicy) checked() (*AssertionPolicy, error) {
	if !ValidAssertionAudience(p.Audience) {
		return nil, errors.New("expected a single exact audience")
	}
	want := map[string]bool{}
	for _, claim := range p.Claims {
		switch claim {
		case "email", "groups", "identities":
		default:
			return nil, errors.New("claims must name email, groups or identities")
		}
		if want[claim] {
			return nil, fmt.Errorf("duplicate claim %s", claim)
		}
		want[claim] = true
	}
	if want["email"] != (p.Email != nil) || p.Email != nil && !bearer.ValidEmailDomain(p.Email.Domain) {
		return nil, errors.New("the email claim needs its own exact email.domain")
	}
	if want["groups"] != (p.GroupClient != "") || p.GroupClient != "" && !bearer.ValidGroupClient(p.GroupClient) {
		return nil, errors.New("the groups claim needs an exact group_client")
	}
	if want["identities"] != (p.IdentityProviders != nil) || want["identities"] && len(p.IdentityProviders) == 0 {
		return nil, errors.New("the identities claim needs a nonempty list of identity_providers")
	}
	seen := map[string]bool{}
	for _, provider := range p.IdentityProviders {
		if !bearer.ValidIdentityProvider(provider) || seen[provider] {
			return nil, errors.New("identity_providers must name distinct providers")
		}
		seen[provider] = true
	}

	// A configuration reload must not change an in-flight policy.
	p.Claims = slices.Clone(p.Claims)
	p.IdentityProviders = slices.Clone(p.IdentityProviders)
	if p.Email != nil {
		p.Email = &EmailPolicy{Domain: p.Email.Domain}
	}
	return &p, nil
}

// issue runs only for an authenticated key with a current service grant.
// Commit no successful headers until all requested claims are known.
func (d *Door) issue(w http.ResponseWriter, r *http.Request, a asked, who identity, holderEnd time.Time, profile bearer.Profile) bool {
	ctx := r.Context()
	p := a.service.Assertion
	v := Assertion{
		Subject: who.holder, TenantID: who.tenant, Audience: p.Audience,
		Host: a.host, Method: a.method, Until: who.expires,
	}
	if !holderEnd.IsZero() && holderEnd.Before(v.Until) {
		v.Until = holderEnd
	}
	if p.Email != nil {
		v.Email = profile.Email
	}
	if p.GroupClient != "" || p.IdentityProviders != nil {
		var err error
		v.Groups, v.Identities, err = d.keys.AssertionClaims(ctx, who.holder, who.tenant, p.GroupClient, p.IdentityProviders)
		if errors.Is(err, bearer.ErrRefused) {
			say(w, http.StatusForbidden, "this account cannot use this service")
			return false
		}
		if err != nil || (v.Groups != nil) != (p.GroupClient != "") || (v.Identities != nil) != (p.IdentityProviders != nil) {
			later(w, "the service claims cannot be checked just now")
			return false
		}
	}

	// The lookups and the signer can both outlast the remaining window.
	current := func() bool {
		now := d.now()
		switch {
		case ctx.Err() != nil:
			later(w, "the request ended")
		case !now.Before(who.expires):
			d.refuse(w, http.StatusUnauthorized, a, "the key has ended")
		case !now.Before(v.Until):
			say(w, http.StatusForbidden, "this account cannot use this service")
		default:
			return true
		}
		return false
	}
	if !current() {
		return false
	}
	encoded, err := d.issuer.Issue(ctx, v)
	if !current() {
		return false
	}
	if err != nil || !token(encoded) {
		later(w, "an assertion cannot be issued just now")
		return false
	}
	w.Header().Set(AssertionHeader, encoded)
	return true
}
