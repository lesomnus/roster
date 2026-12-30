package hydra

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/lesomnus/roster/server/grants"
)

const (
	maxPages    = 100
	maxPageSize = 4 << 20
	maxTotal    = 16 << 20
	maxMetadata = 2 << 20
)

var (
	errPage  = errors.New("invalid Hydra consent response")
	errLimit = errors.New("Hydra consent list exceeds the configured bounds")
)

// Only fields needed to display a grant are decoded. In particular, the
// scopes requested at sign-in can differ from those actually granted.
type consent struct {
	Request struct {
		Subject string `json:"subject"`
		Client  struct {
			ID   string `json:"client_id"`
			Name string `json:"client_name"`
		} `json:"client"`
	} `json:"consent_request"`
	Scopes    []string  `json:"grant_scope"`
	Audiences []string  `json:"grant_access_token_audience"`
	HandledAt time.Time `json:"handled_at"`
}

// List returns one entry per OAuth client. Multiple consents contribute
// the union of their granted scopes and audiences and the latest grant
// time. remember_for concerns consent prompts, not token expiry.
func (m *Manager) List(ctx context.Context, who grants.Subject) ([]grants.Grant, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	all := inventory{clients: make(map[string]*grants.Grant), remaining: maxTotal, metadata: maxMetadata}
	seen := map[string]bool{}
	for token := ""; ; {
		if seen[token] || len(seen) == maxPages {
			return nil, errLimit
		}
		seen[token] = true
		q := url.Values{"page_size": {"100"}}
		if token != "" {
			q.Set("page_token", token)
		}
		res, err := m.request(ctx, who, http.MethodGet, q, http.StatusOK)
		if err != nil {
			return nil, err
		}
		err = all.read(res.Body, who.Holder)
		res.Body.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, err
		}
		token, err = m.next(res.Header.Values("Link"), who.Holder)
		if err != nil {
			return nil, err
		}
		if token == "" {
			break
		}
	}

	out := make([]grants.Grant, 0, len(all.clients))
	for _, g := range all.clients {
		slices.Sort(g.Scopes)
		g.Scopes = slices.Compact(g.Scopes)
		slices.Sort(g.Audiences)
		g.Audiences = slices.Compact(g.Audiences)
		out = append(out, *g)
	}
	slices.SortFunc(out, func(a, b grants.Grant) int { return strings.Compare(a.ClientID, b.ClientID) })
	return out, nil
}

type inventory struct {
	clients   map[string]*grants.Grant
	remaining int64
	metadata  int
}

// read bounds both each response and the entire operation. A malformed
// entry or a failed later page invalidates the whole list.
func (i *inventory) read(body io.Reader, holder string) error {
	n := min(i.remaining, maxPageSize)
	r := &io.LimitedReader{R: body, N: n + 1}
	d := json.NewDecoder(r)
	if t, err := d.Token(); err != nil || t != json.Delim('[') {
		return errPage
	}
	for d.More() {
		var c consent
		if err := d.Decode(&c); err != nil || c.Request.Subject != holder || !grants.ValidClientID(c.Request.Client.ID) {
			return errPage
		}
		if err := i.add(c); err != nil {
			return err
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim(']') {
		return errPage
	}
	if _, err := d.Token(); err != io.EOF {
		return errPage
	}
	if r.N == 0 {
		return errLimit
	}
	i.remaining -= n + 1 - r.N
	return nil
}

func (i *inventory) add(c consent) error {
	client := c.Request.Client
	i.metadata -= len(client.ID) + len(client.Name) + 64
	for _, values := range [][]string{c.Scopes, c.Audiences} {
		for _, v := range values {
			if strings.TrimSpace(v) == "" {
				return errPage
			}
			i.metadata -= len(v) + 8
		}
	}
	if i.metadata < 0 {
		return errLimit
	}
	g := i.clients[client.ID]
	if g == nil {
		g = &grants.Grant{ClientID: client.ID}
		i.clients[client.ID] = g
	}
	if g.Name == "" || c.HandledAt.After(g.GrantedAt) && client.Name != "" {
		g.Name = client.Name
	}
	if c.HandledAt.After(g.GrantedAt) {
		g.GrantedAt = c.HandledAt.UTC()
	}
	g.Scopes = append(g.Scopes, c.Scopes...)
	g.Audiences = append(g.Audiences, c.Audiences...)
	return nil
}

// Extract only the next cursor. Build every request from our configured
// endpoint and subject, never from a URL supplied by a server or proxy.
func (m *Manager) next(headers []string, holder string) (string, error) {
	var next string
	for _, header := range headers {
		for _, part := range strings.Split(header, ",") {
			uri, params, ok := strings.Cut(strings.TrimSpace(part), ">")
			if !ok || !strings.HasPrefix(uri, "<") {
				return "", errPage
			}
			_, attrs, err := mime.ParseMediaType("link" + params)
			if err != nil || attrs["rel"] == "" {
				return "", errPage
			}
			if !slices.Contains(strings.Fields(attrs["rel"]), "next") {
				continue
			}
			u, err := m.endpoint.Parse(uri[1:])
			if err != nil || next != "" || u.User != nil || u.Fragment != "" ||
				u.Scheme != m.endpoint.Scheme || u.Host != m.endpoint.Host || u.EscapedPath() != m.endpoint.EscapedPath() {
				return "", errPage
			}
			q, err := url.ParseQuery(u.RawQuery)
			if err != nil || len(q["page_token"]) != 1 || q.Get("page_token") == "" ||
				len(q["subject"]) != 1 || q.Get("subject") != holder {
				return "", errPage
			}
			next = q.Get("page_token")
		}
	}
	return next, nil
}
