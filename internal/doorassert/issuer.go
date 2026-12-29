package doorassert

import (
	"context"
	"crypto/ecdsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
)

const (
	assertionType = "door-assertion+jwt"
	maxAssertion  = 8 << 10
)

// Issuer signs only for the door's scoped-key path. The upstream verifies
// the assertion separately from an interactive sign-in at an OIDC provider.
type Issuer struct {
	issuer string
	ttl    time.Duration
	now    func() time.Time
	signer func(context.Context) (jose.Signer, error)
	keys   func(context.Context) ([]*ecdsa.PublicKey, error)
}

var _ door.AssertionIssuer = (*Issuer)(nil)

// New loads local keys or sets up a Transit client without opening a connection.
func New(c Config) (*Issuer, error) {
	if !validIssuer(c.Issuer) {
		return nil, errors.New("door.assertion.issuer: expected an HTTPS URL (HTTP on loopback) without credentials, query or fragment")
	}
	if c.TTL < 0 || c.TTL > maxLife || c.TTL%time.Second != 0 {
		return nil, errors.New("door.assertion.ttl: use whole seconds from 1s to 30s")
	}
	i := &Issuer{issuer: c.Issuer, ttl: c.TTL, now: time.Now}
	if i.ttl == 0 {
		i.ttl = maxLife
	}
	switch c.Signer.Type {
	case "", "local":
		local, err := readLocal(c.Signer)
		if err != nil {
			return nil, err
		}
		s, err := es256(local.private, &local.private.PublicKey)
		if err != nil {
			return nil, errors.New("door.assertion.signer.key: cannot create a local signer")
		}
		i.signer = func(context.Context) (jose.Signer, error) { return s, nil }
		i.keys = func(context.Context) ([]*ecdsa.PublicKey, error) { return local.public, nil }
		return i, nil
	case "openbao":
	default:
		return nil, errors.New("door.assertion.signer.type: use local or openbao")
	}
	remote, err := newOpenBao(c.Signer)
	if err != nil {
		return nil, err
	}
	i.keys = remote.keys
	i.signer = func(ctx context.Context) (jose.Signer, error) {
		// Pin kid and the signing operation to one Transit key version.
		s, err := remote.signer(ctx)
		if err != nil {
			return nil, err
		}
		pub, _ := s.Public().Key.(*ecdsa.PublicKey)
		return es256(s, pub)
	}
	return i, nil
}

func es256(key any, public *ecdsa.PublicKey) (jose.Signer, error) {
	jwk, err := publicJWK(public)
	if err != nil {
		return nil, err
	}
	opts := (&jose.SignerOptions{}).WithType(assertionType).WithHeader("kid", jwk.KeyID)
	return jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, opts)
}

// The wire format is deliberately closed. A nil list is outside the service's
// selection, while [] reports a completed lookup with no visible memberships.
type claims struct {
	Issuer        string   `json:"iss"`
	Audience      string   `json:"aud"`
	Subject       string   `json:"sub"`
	TenantID      string   `json:"tenant_id"`
	Host          string   `json:"host"`
	Method        string   `json:"method"`
	IssuedAt      int64    `json:"iat"`
	Expires       int64    `json:"exp"`
	Email         string   `json:"email,omitempty"`
	EmailVerified bool     `json:"email_verified,omitempty"`
	Groups        []string `json:"groups,omitzero"`
	Identities    []string `json:"identities,omitzero"`
}

var errIssue = errors.New("door assertion could not be issued")

// Issue signs a single authorized request. Round expiry down to whole
// seconds and recheck it after the signer returns. Never include an input,
// a signature or an error from a remote signer in the returned error.
func (i *Issuer) Issue(ctx context.Context, a door.Assertion) (string, error) {
	now := i.now()
	exp := min(now.Add(i.ttl).Unix(), a.Until.Unix())
	if ctx.Err() != nil || exp <= now.Unix() || !bearer.ValidID(a.Subject) || !bearer.ValidID(a.TenantID) ||
		!door.ValidAssertionAudience(a.Audience) || !door.ValidSiteHost(a.Host) ||
		a.Method != http.MethodGet && a.Method != http.MethodHead {
		return "", errIssue
	}
	body, err := json.Marshal(claims{
		Issuer: i.issuer, Subject: a.Subject, Audience: a.Audience, TenantID: a.TenantID,
		Host: a.Host, Method: a.Method, IssuedAt: now.Unix(), Expires: exp,
		Email: a.Email, EmailVerified: a.Email != "", Groups: a.Groups, Identities: a.Identities,
	})
	if err != nil || base64.RawURLEncoding.EncodedLen(len(body)) > maxAssertion {
		return "", errIssue
	}
	ctx, cancel := context.WithTimeout(ctx, min(bearer.Wait, time.Unix(exp, 0).Sub(now)))
	defer cancel()
	signer, err := i.signer(ctx)
	if err != nil {
		return "", errIssue
	}
	signed, err := signer.Sign(body)
	if err != nil {
		return "", errIssue
	}
	token, err := signed.CompactSerialize()
	if err != nil || len(token) > maxAssertion || ctx.Err() != nil || i.now().Unix() >= exp {
		return "", errIssue
	}
	return token, nil
}

// JWKS serves the public keys used to check Door assertions. During
// rotation verifiers need both the new key and the old public key.
func (i *Issuer) JWKS() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), bearer.Wait)
		defer cancel()
		keys, err := i.keys(ctx)
		if err != nil || len(keys) == 0 || len(keys) > maxKeys || ctx.Err() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		set := jose.JSONWebKeySet{}
		for _, key := range keys {
			jwk, err := publicJWK(key)
			if err != nil || len(set.Key(jwk.KeyID)) != 0 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			set.Keys = append(set.Keys, jwk)
		}
		body, err := json.Marshal(set)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/jwk-set+json")
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
	})
}
