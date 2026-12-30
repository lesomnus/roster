// Package hydra manages OAuth grants using Hydra's admin consent endpoint.
// The deployment supplies a private admin URL separately from the public
// issuer identifier. No sign-in or browser session management runs here.
package hydra

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"golang.org/x/net/http/httpguts"

	"github.com/lesomnus/roster/server/grants"
)

const (
	consents = "/admin/oauth2/auth/sessions/consent"
	timeout  = 10 * time.Second
)

var _ grants.GrantManager = (*Manager)(nil)

// Manager speaks to one configured Hydra deployment.
type Manager struct {
	issuer   string
	endpoint *url.URL
	header   http.Header
	client   http.Client
}

// Validate checks the deployment settings offline. A header can contain
// credentials, so no error quotes a field or a supplied URL.
func Validate(issuer, admin string, header http.Header) error {
	if !webBase(issuer) {
		return errors.New("issuer must be an HTTP(S) URL without credentials, query or fragment")
	}
	if !webBase(admin) {
		return errors.New("admin must be an HTTP(S) URL without credentials, query or fragment")
	}
	for k, vs := range header {
		if !httpguts.ValidHeaderFieldName(k) {
			return errors.New("invalid admin header name")
		}
		for _, v := range vs {
			if !httpguts.ValidHeaderFieldValue(v) {
				return errors.New("invalid admin header value")
			}
		}
	}
	return nil
}

func webBase(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") &&
		u.Hostname() != "" && u.User == nil && !strings.ContainsAny(raw, "?#")
}

// New constructs a manager without dialing the issuer.
func New(issuer, admin string, header http.Header) (*Manager, error) {
	if err := Validate(issuer, admin, header); err != nil {
		return nil, err
	}
	u, _ := url.Parse(admin)
	return &Manager{
		issuer: issuer, endpoint: u.JoinPath(consents), header: header.Clone(),
		client: http.Client{
			Timeout:       timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Capabilities reports a partial inventory. Hydra omits skipped consent
// and can forget a consent before the corresponding tokens expire.
func (m *Manager) Capabilities() grants.Capabilities {
	return grants.Capabilities{Issuer: m.issuer, Partial: true, CanRevoke: true, CanRevokeAll: true}
}

func validID(id string) bool {
	v, err := uuid.Parse(id)
	return err == nil && v != uuid.Nil() && v.String() == id
}

// The subject is always the holder UUID sent to this issuer by the login
// app. Neither a page link nor an OAuth client provides it.
func (m *Manager) request(ctx context.Context, who grants.Subject, method string, q url.Values, want int) (*http.Response, error) {
	if !validID(who.Tenant) || !validID(who.Holder) {
		return nil, errors.New("invalid grant subject")
	}
	q.Set("subject", who.Holder)
	u := *m.endpoint
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, errors.New("invalid Hydra request")
	}
	for k, vs := range m.header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Accept", "application/json")
	res, err := m.client.Do(req)
	if err != nil {
		// Transport errors can include the request URL and query.
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Hydra consent request failed")
	}
	if res.StatusCode != want {
		res.Body.Close()
		return nil, fmt.Errorf("Hydra consent request returned HTTP %d", res.StatusCode)
	}
	return res, nil
}

// Revoke ends the consent grants for this holder and this client.
func (m *Manager) Revoke(ctx context.Context, who grants.Subject, clientID string) error {
	if !grants.ValidClientID(clientID) {
		return errors.New("invalid grant client")
	}
	return m.revoke(ctx, who, url.Values{"client": {clientID}})
}

// RevokeAll also reaches clients absent from the consent list.
func (m *Manager) RevokeAll(ctx context.Context, who grants.Subject) error {
	return m.revoke(ctx, who, url.Values{"all": {"true"}})
}

func (m *Manager) revoke(ctx context.Context, who grants.Subject, q url.Values) error {
	// Hydra answers 204 even when the grant was already gone. A 404
	// from a misconfigured proxy must not look like success.
	res, err := m.request(ctx, who, http.MethodDelete, q, http.StatusNoContent)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}
