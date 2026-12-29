package door

import (
	"context"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Site authenticates a browser at one host. Its login endpoints are served
// separately from this proxy-only handler.
type Site interface {
	// Authenticate checks the forwarded origin and session. On success it
	// returns the holder's identifier without writing a response. Otherwise
	// it writes the complete refusal or redirect and returns false.
	Authenticate(w http.ResponseWriter, r *http.Request) (holder string, ok bool)

	// AppCookies returns just the Cookie header values to send to the app.
	// It must strip the site's login and session cookies on every success,
	// including a request authenticated by key.
	AppCookies(h http.Header) []string
}

// wait is how long [Browser.Auth] has to answer, within the request's own time.
const wait = 5 * time.Second

// maxBody is the most of an answer of [Browser.Auth]'s that is passed on.
const maxBody = 1 << 20

// browses says whether a request carries something a sign-in proxy can read, or
// comes from what can be sent to sign in: a cookie, or what browsers send, which
// is `Sec-Fetch-Mode` with everything and `text/html` for a page.
func browses(h http.Header) bool {
	return len(h.Values("Cookie")) > 0 || len(h.Values("Sec-Fetch-Mode")) > 0 ||
		slices.ContainsFunc(h.Values("Accept"), func(v string) bool { return strings.Contains(strings.ToLower(v), "text/html") })
}

// ambiguous catches duplicate Authorization lines, even when a proxy joins them.
// An app may use commas in its own scheme, e.g. Digest.
func ambiguous(h http.Header) bool {
	values := h.Values("Authorization")
	if len(values) != 1 {
		return len(values) > 1
	}
	if !strings.Contains(values[0], ",") {
		return false
	}
	for _, word := range strings.FieldsFunc(values[0], func(c rune) bool { return c == ',' || c == ' ' || c == '\t' }) {
		if ofRosters(word) || strings.EqualFold(word, "Bearer") {
			return true
		}
	}

	return false
}

// pass asks [Browser.Auth] about a browser request. For service checks or
// profile fields the trusted proxy supplies only the holder's UUID and
// cookie refreshes. Preserve pass-through for existing ID-only deployments
// without service checks.
func (d *Door) pass(w http.ResponseWriter, r *http.Request, a asked, rosters bool) {
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()

	res, body, err := d.ask(ctx, r, rosters)
	if err != nil {
		if !d.needsHolder() && r.Context().Err() == nil {
			d.log.WarnContext(r.Context(), "the forward-auth a browser is passed on to did not answer", slog.Any("error", err))
		}
		later(w, "the sign-in proxy cannot be asked just now")
		return
	}

	if d.needsHolder() {
		switch {
		case good(res):
			// Only the trusted proxy's response can supply the subject.
			// Its ID is checked at the same boundary as a site's own.
			sub := endToEnd(res.Header).Values("X-Auth-Request-User")
			if len(sub) != 1 {
				later(w, "the sign-in proxy did not identify one holder")
				return
			}
			d.allow(w, r, a, identity{holder: sub[0], browser: true, refresh: res.Header.Values("Set-Cookie")})
			return
		case res.StatusCode == http.StatusForbidden:
			say(w, http.StatusForbidden, "access denied by the sign-in proxy")
			return
		case res.StatusCode != http.StatusUnauthorized:
			later(w, "the sign-in proxy cannot confirm this session")
			return
		case d.browser.SignIn == "" || !navigates(r.Header):
			say(w, http.StatusUnauthorized, "sign in to this site")
			return
		}
	}
	if res.StatusCode == http.StatusUnauthorized && d.browser.SignIn != "" {
		for _, v := range res.Header.Values("Set-Cookie") {
			w.Header().Add("Set-Cookie", v)
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Location", strings.ReplaceAll(d.browser.SignIn, "{url}", url.QueryEscape(a.address)))
		w.WriteHeader(http.StatusFound)
		return
	}

	maps.Copy(w.Header(), endToEnd(res.Header))
	if own := r.Header.Values("Authorization"); good(res) && len(own) > 0 && !rosters {
		w.Header()["Authorization"] = slices.Clone(own)
	}
	w.WriteHeader(res.StatusCode)
	_, _ = w.Write(body)
}

// navigates keeps a fetch or a write with an expired session out of the
// login flow. Older browsers may identify a page only by its Accept header.
func navigates(h http.Header) bool {
	mode := h.Get("Sec-Fetch-Mode")
	return h.Get("X-Forwarded-Method") == http.MethodGet && (mode == "navigate" ||
		mode == "" && strings.Contains(strings.ToLower(h.Get("Accept")), "text/html"))
}

// ask is the asking, with as much of the body as is passed on: none of a yes's.
func (d *Door) ask(ctx context.Context, r *http.Request, rosters bool) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.browser.Auth, nil)
	if err != nil {
		return nil, nil, err
	}
	if d.needsHolder() {
		// This is a session check. Never give the proxy client-supplied
		// identity headers to echo or the upstream app's credentials.
		req.Header = make(http.Header)
		for _, name := range []string{"Cookie", "Accept", "User-Agent", "Sec-Fetch-Mode",
			"X-Forwarded-Host", "X-Forwarded-Method", "X-Forwarded-Uri", "X-Forwarded-Proto", "X-Forwarded-For"} {
			for _, v := range r.Header.Values(name) {
				req.Header.Add(name, v)
			}
		}
	} else {
		req.Header = endToEnd(r.Header)
		if rosters {
			req.Header.Del("Authorization")
		}
	}
	if _, ok := req.Header["User-Agent"]; !ok {
		req.Header.Set("User-Agent", "") // else Go's own is sent as the caller's
	}

	res, err := d.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer res.Body.Close()
	if d.needsHolder() || good(res) {
		return res, nil, nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))

	return res, body, err
}

func good(res *http.Response) bool { return res.StatusCode/100 == 2 }

// endToEnd is what of `h` is for more than the connection it came on, and
// without the length of a body that is not the one sent on.
func endToEnd(h http.Header) http.Header {
	out := h.Clone()
	for name := range out {
		if assertionHeader(name) {
			delete(out, name)
		}
	}
	for _, v := range h.Values("Connection") {
		for name := range strings.SplitSeq(v, ",") {
			out.Del(strings.TrimSpace(name))
		}
	}
	for _, name := range []string{
		"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
		"Te", "Trailer", "Transfer-Encoding", "Upgrade", "Content-Length",
	} {
		out.Del(name)
	}

	return out
}
