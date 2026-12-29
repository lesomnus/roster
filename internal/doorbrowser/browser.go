package doorbrowser

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/auth/authsession"

	"github.com/lesomnus/roster/bearer"
)

// replacing identifies the site session presented on a new login callback.
type replacing struct{}

// ServeHTTP is on its own listener. The proxy preserves Host here and
// routes only /oidc/ to it. Forwarded headers have no say on this listener.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	h := s.public[strings.ToLower(r.Host)]
	if h == nil {
		http.NotFound(w, r)
		return
	}
	switch r.URL.EscapedPath() {
	case "/oidc/login":
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(q["next"]) > 1 || q.Has("next") && !local(q.Get("next")) {
			http.Error(w, "next must be a path on this site", http.StatusBadRequest)
			return
		}
	case "/oidc/callback":
		if h.stored != nil {
			if old := h.sessions.KeyOf(r.Header.Values("Cookie")); old != "" {
				r = r.WithContext(context.WithValue(r.Context(), replacing{}, old))
			}
		}
	case "/oidc/logout":
		h.logout(w, r)
		return
	default:
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	h.page.ServeHTTP(w, r.WithContext(ctx))
}

// local accepts one absolute path and its query. Check its decoded form
// too, before a browser or proxy can normalize a slash or backslash.
func local(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "" && u.Host == "" && u.User == nil &&
		strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") &&
		!strings.HasPrefix(u.Path, "//") && !strings.ContainsAny(raw, "\\#\r\n") &&
		!strings.ContainsAny(u.Path, "\\\r\n\x00")
}

// logout ends this site's session. The issuer's SSO and grants for other
// sites survive. For a stored session a browser clearing a cookie does not
// establish that a copied cookie has stopped working on another replica.
func (h *site) logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		w.Header().Set("Allow", "POST")
		http.Error(w, "post to sign out", http.StatusMethodNotAllowed)
		return
	}
	if v := r.Header.Values("Origin"); len(v) != 1 || v[0] != h.origin.String() {
		http.Error(w, "post from this site to sign out", http.StatusForbidden)
		return
	}
	clear := h.sessions.End(r.Context(), "")
	key := h.sessions.KeyOf(r.Header.Values("Cookie"))
	if h.stored != nil && key == "" {
		// KeyOf refuses ambiguous cookies. A 204 in that case would
		// claim a revocation we could not even identify.
		if len(r.CookiesNamed(clear.Name)) > 0 {
			http.Error(w, "expected one site session cookie", http.StatusBadRequest)
			return
		}
	}
	if h.stored != nil && key != "" {
		ctx, cancel := context.WithTimeout(r.Context(), wait)
		defer cancel()
		if _, err := h.stored.Revoke(ctx, key); err != nil && !errors.Is(err, authsession.ErrNoSession) {
			unavailable(w)
			return
		}
	}
	http.SetCookie(w, clear)
	w.WriteHeader(http.StatusNoContent)
}

// Authenticate is the private ForwardAuth check. Only interactive page
// navigation starts a flow. A background poll receives an ordinary 401.
func (h *site) Authenticate(w http.ResponseWriter, r *http.Request) (string, bool) {
	w.Header().Set("Cache-Control", "no-store")
	host := r.Header.Values("X-Forwarded-Host")
	proto := r.Header.Values("X-Forwarded-Proto")
	uri := r.Header.Values("X-Forwarded-Uri")
	if len(host) != 1 || !strings.EqualFold(host[0], h.origin.Host) ||
		len(proto) != 1 || proto[0] != h.origin.Scheme || len(uri) != 1 || !local(uri[0]) {
		http.Error(w, "invalid site address", http.StatusBadRequest)
		return "", false
	}
	if key := h.sessions.KeyOf(r.Header.Values("Cookie")); key != "" {
		ctx, cancel := context.WithTimeout(r.Context(), wait)
		defer cancel()
		v, err := h.sessions.Read(ctx, key)
		switch {
		case err == nil:
			issued, err := strconv.ParseInt(v.Held["issued"], 10, 64)
			if err != nil || v.Held["site"] != h.id || v.Held["origin"] != h.origin.String() ||
				v.Held["client"] != h.client || v.Held["issuer"] != h.issuer {
				http.Error(w, "the session is not for this site", http.StatusUnauthorized)
				return "", false
			}
			who, err := h.keys.Subject(ctx, v.Id, time.Unix(issued, 0))
			var ended *bearer.SignedOut
			if errors.As(err, &ended) && ended.Tenant != "" && ended.Tenant == v.TenantId {
				// Forget only this session. The holder may already have
				// signed in again in another browser.
				if h.stored != nil {
					if err := h.stored.Del(ctx, key); err != nil {
						unavailable(w)
						return "", false
					}
				}
				http.SetCookie(w, h.sessions.End(ctx, ""))
				break // Continue as a browser without a session.
			}
			if errors.Is(err, bearer.ErrRefused) || err == nil && who.Tenant != v.TenantId {
				http.Error(w, "this account cannot use this site", http.StatusForbidden)
				return "", false
			}
			if err != nil {
				unavailable(w)
				return "", false
			}
			return who.Holder, true
		case !errors.Is(err, authsession.ErrNoSession):
			unavailable(w)
			return "", false
		}
	}
	mode := r.Header.Get("Sec-Fetch-Mode")
	if r.Header.Get("X-Forwarded-Method") == "GET" && (mode == "navigate" ||
		mode == "" && strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")) {
		w.Header().Set("Location", h.origin.String()+"/oidc/login?next="+url.QueryEscape(uri[0]))
		w.WriteHeader(http.StatusFound)
	} else {
		http.Error(w, "sign in to this site", http.StatusUnauthorized)
	}
	return "", false
}

// AppCookies is what the proxy may send to the upstream, even if the
// request used a scoped key and the browser happened to send cookies too.
func (h *site) AppCookies(headers http.Header) []string {
	var app []string
	for _, line := range headers.Values("Cookie") {
		for pair := range strings.SplitSeq(line, ";") {
			pair = strings.TrimSpace(pair)
			name, _, ok := strings.Cut(pair, "=")
			if !ok {
				continue
			}
			switch strings.TrimSpace(name) {
			case cookie, "roster_door", authoidc.PageCookie, authoidc.PageCookieInsecure:
				continue
			}
			app = append(app, pair)
		}
	}
	if len(app) == 0 {
		return nil
	}
	return []string{strings.Join(app, "; ")}
}
