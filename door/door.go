// Package door is what a reverse proxy's forward-auth asks about each request,
// for an app with no sign-in of its own: whether the request carries a key of
// somebody's that is good at the host it was made to, and what one is told that
// carries none.
//
// Such an app sits behind a proxy that asks a sign-in proxy whether a browser's
// cookie is somebody's, and reads who is calling from the headers that are
// stamped. That knows a cookie and nothing else: a script, or an agent working
// for somebody, was answered a redirect to a page it cannot use. The door is
// asked in the sign-in proxy's place. A person's key for it (`ApiKey.app`, the
// door's holder at roster) is taken from anybody. A browser goes to the [Site]
// configured for its host, or to the previous forward-auth.
//
//	the request                                  the door answers
//	a key, at a host its scope names             200, and who the person is ([Config.Headers])
//	a key that is none, ended, or has no end     401, and how to get one
//	a key whose scope is not one read here       403, and how to get one
//	a key at another host                        403, and how to get one
//	a key that only reads, and a write           403, and how to get one
//	a key, and roster cannot be asked            503
//	no key, from a browser                       what [Browser] says
//	no key, from anything else                   401, and how to get one
//	a request that says no host or no method,
//	or a host no scope can name                  500
//
// # The door and the bearer check
//
// Whose a key is, its scope and its end are [bearer.Callers.Key]'s, asked of
// roster as the door and kept [bearer.Ttl], a refusal as much as an answer, so
// a key ended at roster is refused here within that. What is added is where a
// key is good ([Scope]), what the app behind is told, what a caller with no key
// is told, and the passing on. It imports nothing else, of roster's or of
// anybody's.
//
// # Service permissions
//
// By default the app decides what the person may do. Listing Services
// requires a matching route. Each service normally requires the same
// entry permission for a key, a session at a [Site], or a shared sign-in
// proxy. A service with downstream authorization accepts only scoped
// identity-only keys and requires a signed assertion. Route its browsers
// separately through the service's existing sign-in proxy.
//
// A deployment or a service can also request a verified address in
// one domain or the holder's current alias. In that case the door reads
// these fields from roster for each admitted request, using its own
// credential. A missing or ambiguous required address refuses entry.
//
// A service may require a signed assertion for each scoped key. For that
// service a key can only read with GET or HEAD. Door checks the key afresh
// and issues for the configured audience, actual host and request method.
// Browsers keep their existing authentication and receive no assertion.
//
// A key proposed in a refusal names no methods. Such a key identifies
// the person. In permission mode their current bindings determine entry.
//
// # A host and a method are never fallen back for
//
// They are read from `X-Forwarded-Host` and `X-Forwarded-Method` and from
// nowhere else. A forward-auth request is the proxy's own: a `GET`, to the
// door's address, whatever was asked of the site. Fallen back to, that `GET`
// would let a key that only reads through for a write. So a request that does
// not say both is a proxy set up wrongly, and is answered so.
//
// # Nor is a host no key can be for answered about
//
// A scope names a host by its labels, of small letters, digits and `-`
// ([ParseScope]): `localhost` and `a.example.com`, and not an address in
// brackets nor a name with an underscore; and a scope has a length, which a
// host too long for it and `read-only` beside does not fit. A site at one of
// those is the deployment's mistake and not the caller's, so every request there is answered
// `500` by default. A restricted door rejects an unmapped or ambiguous
// target with `403` before asking about a credential. Answered the steps, a
// caller would have a person approve a key that is then refused.
//
// # Where a key is good is not said
//
// A key at a host it is not for is refused, and the refusal names the host that
// was asked and not the ones the key is for: whoever holds a key somebody lost
// is not told where to spend it.
//
// # What the proxy must be told
//
// The proxy enforces the following rules.
//
//   - `X-Forwarded-Host` and `X-Forwarded-Method` are the proxy's own words
//     about the request, and what a client wrote in them is dropped.
//     A restricted door also needs the original `X-Forwarded-Uri` and
//     `X-Forwarded-Proto` from that proxy alone.
//   - **every identity header, and `Authorization`, is replaced with the door's
//     answer**, and removed where the answer has none. So a header a client
//     wrote is not read as the door's, and a key goes no further than the door:
//     an app behind cannot present it at the next site.
//   - at a [Site], replace `Cookie` too, so that only the app's cookies go on
//     to the app, even when the request carried a key.
//   - a header whose name differs from one of those only by `_`, `.` or the like
//     is dropped. It is another header to the proxy and the same one to some app
//     servers, and no list of names has every mix.
//
// `docs/relying-party.md`, § *`door`: the same page, and a script with a key*,
// is how a proxy is told them, and `docker/door.sh` holds a real one to them.
//
// An app's own token, one that is not roster's, is answered back in
// `Authorization` beside a session that is somebody's, so that it reaches the
// app through a proxy told so.
//
// # What it is not
//
// A [Site] or a separate sign-in proxy owns the browser session. A key's
// scope is checked against the host and method. Each app still decides
// what an admitted user can do. The refusal tells a script how to begin
// a terminal sign-in. Beginning one on the script's behalf would let whoever
// scans a site fill the account front door's bounded number of pending sign-ins.
package door

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/rstr/wire"
)

// Life is how long the key a refusal proposes lasts, where [Config.Life] does
// not say.
const Life = 90 * 24 * time.Hour

// Config is what a deployment says of its door.
type Config struct {
	// Keys reads a key: the door's callers, made with the door's own key at
	// roster. Required.
	Keys *bearer.Callers

	// App is the door's alias at roster: what a key is for, and what the
	// refusal writes as `app`. Required.
	App string

	// Account is the account front door as a caller reaches it, scheme and
	// host, and a path prefix if it has one: where a terminal begins and asks.
	// It is written out in the refusal and never called. Required.
	Account string

	// Life is how long the key the refusal proposes lasts. Zero is [Life], and
	// less than a minute is refused.
	Life time.Duration

	// Headers maps header names to the fields sent to the app. Nil
	// gives X-Auth-Request-User and X-Auth-Request-Email the stable
	// identifier. A service can replace the entire mapping.
	Headers map[string]Says

	// Email is required only when Headers requests [VerifiedEmail].
	Email *EmailPolicy

	// Browser says who authenticates a browser without a key. The zero value
	// refuses it as any other request without a key.
	Browser Browser

	// Services restricts entry to the configured hosts and paths. Omit
	// the list to keep authentication alone. An empty list is refused.
	Services []Service

	// Issuer is required when a service opts into signed assertions.
	Issuer AssertionIssuer

	// Http is what asks [Browser.Auth]. Nil is a client of this package's own.
	// Whichever it is, it follows no redirect, which is the browser's to
	// follow, and keeps no cookie, which would be one person's sent with
	// another's request.
	Http *http.Client

	// Now is the clock a proposed key's end is counted from. Nil is `time.Now`.
	Now func() time.Time

	// Log is where a proxy set up wrongly, and a roster or a [Browser.Auth]
	// that cannot be asked, are said. Nil is `slog.Default()`.
	Log *slog.Logger
}

// Browser chooses who answers about a browser session.
type Browser struct {
	// Sites names the hosts with a session of their own, by lowercase hostname
	// without a port or trailing dot. Only unlisted hosts use Auth.
	Sites map[string]Site

	// Auth is the address asked: the sign-in proxy's forward-auth endpoint.
	Auth string

	// SignIn is where a request [Browser.Auth] answered 401 is sent, with
	// `{url}` in it replaced by the address that was asked for, query-escaped.
	// Empty is nowhere: the 401 is passed on as it is.
	SignIn string
}

// Door is the endpoint a proxy's forward-auth is pointed at.
type Door struct {
	keys      *bearer.Callers
	app       string
	account   string
	life      time.Duration
	headers   identityHeaders
	byService map[string]identityHeaders
	issuer    AssertionIssuer
	browser   Browser
	routes    routes
	http      *http.Client
	now       func() time.Time
	log       *slog.Logger
}

// New checks what a deployment said and answers with its door. It asks nobody
// anything, so a door starts while roster is down.
func New(c Config) (*Door, error) {
	if c.Keys == nil {
		return nil, errors.New("door: Keys: what reads a key, made with the door's own key at roster")
	}
	if c.App == "" {
		return nil, errors.New("door: App: the door's alias at roster, which a key is for")
	}
	account, ok := address(c.Account)
	if !ok || account.User != nil || account.RawQuery != "" || account.Fragment != "" {
		return nil, errors.New("door: Account: where the account front door is reached, as http:// or https:// and a host, and a path at most")
	}
	if c.Life != 0 && c.Life < time.Minute {
		return nil, errors.New("door: Life: how long a proposed key lasts, a minute at least")
	}
	services, err := newRoutes(c.Services)
	if err != nil {
		return nil, err
	}
	if c.Headers == nil {
		c.Headers = map[string]Says{"X-Auth-Request-User": Identifier, "X-Auth-Request-Email": Identifier}
	}
	headers, err := compileHeaders(c.Headers, c.Email, len(c.Browser.Sites) != 0 || services != nil)
	if err != nil {
		return nil, err
	}
	byService := make(map[string]identityHeaders)
	signed := false
	for _, s := range c.Services {
		h := headers
		if s.Headers != nil || s.Email != nil {
			h, err = serviceHeadersFor(s)
			if err != nil {
				return nil, err
			}
			byService[s.ID] = h
		}
		if p := s.Assertion; p != nil {
			signed = true
			if p.Email != nil && h.domain != "" && h.domain != p.Email.Domain {
				return nil, fmt.Errorf("door: Services: %s.assertion: email.domain must agree with the headers", s.ID)
			}
		}
	}
	if signed != (c.Issuer != nil) {
		return nil, errors.New("door: Issuer: configure both an issuer and a service assertion, or neither")
	}
	for host, site := range c.Browser.Sites {
		if !ValidSiteHost(host) || site == nil {
			return nil, fmt.Errorf("door: Browser.Sites: %q needs a site and a hostname a key can name", host)
		}
	}
	if c.Browser.Auth == "" && c.Browser.SignIn != "" {
		return nil, errors.New("door: Browser.Auth: the forward-auth to ask, without which nobody is sent to Browser.SignIn")
	}
	if c.Browser.Auth != "" {
		if _, ok := address(c.Browser.Auth); !ok {
			return nil, errors.New("door: Browser.Auth: the forward-auth to ask, as http:// or https:// and a host")
		}
	}

	d := &Door{
		keys:      c.Keys,
		app:       c.App,
		account:   strings.TrimSuffix(account.String(), "/"),
		life:      c.Life,
		headers:   headers,
		byService: byService,
		issuer:    c.Issuer,
		browser:   c.Browser,
		routes:    services,
		http:      &http.Client{},
		now:       c.Now,
		log:       c.Log,
	}
	d.browser.Sites = maps.Clone(c.Browser.Sites)
	if d.life == 0 {
		d.life = Life
	}
	if c.Http != nil {
		*d.http = *c.Http
	}
	d.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	d.http.Jar = nil
	if d.now == nil {
		d.now = time.Now
	}
	if d.log == nil {
		d.log = slog.Default()
	}

	return d, nil
}

func address(v string) (*url.URL, bool) {
	u, err := url.Parse(v)

	return u, err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https")
}

// token says whether `v` is what HTTP calls one, which a header's name is.
func token(v string) bool {
	return v != "" && !strings.ContainsFunc(v, func(c rune) bool {
		return !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", c))
	})
}

// asked is the request a forward-auth asks about.
type asked struct {
	host    string // as a scope names one
	method  string
	address string  // whole, as it was asked for
	service Service // the matched rule at a restricted door
}

// The two mistakes of whoever set the door up, as whoever meets one is told.
var (
	errUnsaid = errors.New("this door is asked by a reverse proxy's forward-auth, which says the one host and the method it asks about in X-Forwarded-Host and X-Forwarded-Method, and this request does not say both")

	errUnnamed = errors.New("this door was asked about a host no key can be for: a host is spelled with the letters a to z, digits and `-`, in labels joined by `.`, and is short enough for a key's scope to hold")
)

// about reads what the proxy says of the request, or which mistake it is that
// it cannot. A header said twice is not one answer, and which of the two is the
// proxy's cannot be told.
func about(h http.Header) (asked, error) {
	hosts, methods := h.Values("X-Forwarded-Host"), h.Values("X-Forwarded-Method")
	if len(hosts) != 1 || len(methods) != 1 || methods[0] == "" {
		return asked{}, errUnsaid
	}
	if strings.ContainsFunc(hosts[0], func(c rune) bool { return c == ',' || unicode.IsSpace(c) }) {
		return asked{}, errUnsaid
	}
	host := hostname(hosts[0])
	if host == "" {
		return asked{}, errUnsaid
	}
	if !ValidSiteHost(host) {
		return asked{}, errUnnamed
	}

	proto, uri := h.Get("X-Forwarded-Proto"), h.Get("X-Forwarded-Uri")
	if proto == "" {
		proto = "https"
	}
	if !strings.HasPrefix(uri, "/") {
		uri = "/" + uri
	}

	return asked{host: host, method: methods[0], address: proto + "://" + hosts[0] + uri}, nil
}

// ValidSiteHost holds the configured site and the forwarded host to the same
// constraint. A key has to be able to name it alongside `read-only`.
func ValidSiteHost(host string) bool {
	return isHost(host) && host != readOnly && len(proposed(host)) <= maxScope
}

// hostname is a host as one is compared: lowered, with no port and without the
// dot a whole name may end in.
func hostname(v string) string {
	v = strings.ToLower(v)
	if h, _, err := net.SplitHostPort(v); err == nil {
		v = h
	}

	return strings.TrimSuffix(v, ".")
}

// credential is the person's key a request carries, or none, and whether it
// carries a credential of roster's at all, which is handed on to nobody.
//
// A key is read as `Bearer` and the token, and in no other way. One written
// under another scheme or under none is not taken, and is roster's all the
// same: whoever wrote it so meant it for the door, and not for the app behind.
func credential(h http.Header) (key string, rosters bool) {
	for _, v := range h.Values("Authorization") {
		words := strings.FieldsFunc(v, func(c rune) bool { return c == ' ' || c == '\t' })
		if !slices.ContainsFunc(words, ofRosters) {
			continue
		}
		rosters = true
		if key == "" && len(words) == 2 && strings.EqualFold(words[0], "Bearer") && strings.HasPrefix(words[1], wire.PrefixTenant) {
			key = words[1]
		}
	}

	return key, rosters
}

func ofRosters(v string) bool {
	return strings.HasPrefix(v, wire.PrefixTenant) || strings.HasPrefix(v, wire.PrefixDeployment) || strings.HasPrefix(v, wire.PrefixDelegation)
}

// ServeHTTP answers one asking of the proxy's. The path and the method it was
// asked with are the proxy's own and are not read.
func (d *Door) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a, err := about(r.Header)
	if d.routes != nil {
		out := &decision{ResponseWriter: w}
		w = out
		defer func() {
			d.log.InfoContext(r.Context(), "door: service access", "service", a.service.ID, "status", out.status)
		}()
		var ok bool
		if err == nil {
			a.service, ok = d.routes.match(a, r.Header)
		}
		if !ok {
			say(w, http.StatusForbidden, "no service at this address")
			return
		}
	}
	if err != nil {
		d.log.WarnContext(r.Context(), "the door cannot answer about a request", slog.Any("error", err), slog.Any("host", r.Header.Values("X-Forwarded-Host")))
		say(w, http.StatusInternalServerError, err.Error())
		return
	}

	key, rosters := credential(r.Header)
	site := d.browser.Sites[a.host]
	switch {
	case (site != nil || d.needsHolder()) && (ambiguous(r.Header) || rosters && key == ""):
		// A malformed or ambiguous credential must never turn into a cookie login.
		d.refuse(w, http.StatusUnauthorized, a, "expected a single Authorization header with a person's Bearer key")
	case key != "":
		d.key(w, r, a, key)
	case a.service.downstream():
		// Only the key path issues an assertion. A cookie on this route
		// cannot stand in for the upstream's own browser sign-in.
		d.refuse(w, http.StatusUnauthorized, a, "this service requires a scoped key")
	case site != nil && browses(r.Header):
		holder, ok := site.Authenticate(w, r)
		if !ok {
			return
		}
		if holder == "" {
			later(w, "the site returned no holder")
			return
		}
		d.allow(w, r, a, identity{holder: holder, browser: true})
	case site == nil && d.browser.Auth != "" && browses(r.Header):
		d.pass(w, r, a, rosters)
	default:
		d.refuse(w, http.StatusUnauthorized, a, "no key was sent")
	}
}

// key answers a request that carries a person's key.
func (d *Door) key(w http.ResponseWriter, r *http.Request, a asked, key string) {
	check := d.keys.Key
	if a.service.Assertion != nil {
		if a.method != http.MethodGet && a.method != http.MethodHead {
			say(w, http.StatusForbidden, "this service accepts keys only for GET or HEAD")
			return
		}
		check = d.keys.FreshKey
	}
	who, err := check(r.Context(), key)
	if errors.Is(err, bearer.ErrRefused) {
		d.refuse(w, http.StatusUnauthorized, a, "the key is refused: it was never one, has ended, or is for something else")
		return
	}
	if err != nil {
		if !d.needsHolder() && errors.Is(err, bearer.ErrUnreachable) {
			d.log.WarnContext(r.Context(), "roster could not be asked about a key", slog.Any("error", err))
		}
		later(w, "roster cannot be asked just now")
		return
	}
	if who.Expires.IsZero() {
		d.refuse(w, http.StatusUnauthorized, a, "a key with no end is not taken here")
		return
	}

	scope, err := ParseScope(who.Scope)
	switch {
	case err != nil:
		d.refuse(w, http.StatusForbidden, a, "the key's scope is not one this door reads")
	case !scope.Covers(a.host):
		d.refuse(w, http.StatusForbidden, a, "this key is not for "+a.host)
	case scope.ReadOnly() && !slices.Contains([]string{http.MethodGet, http.MethodHead, http.MethodOptions}, a.method):
		d.refuse(w, http.StatusForbidden, a, "this key only reads, and this was a "+a.method)
	case d.routes != nil && !a.service.allowsKey(who):
		say(w, http.StatusForbidden, "the key does not cover this service")
	default:
		d.allow(w, r, a, identity{
			holder: who.Holder, tenant: who.Tenant, expires: who.Expires, holderEnd: who.HolderExpires,
		})
	}
}

// decision records only the outcome. Requests can carry credentials in
// their cookies, headers, path and query.
type decision struct {
	http.ResponseWriter
	status int
}

func (w *decision) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

type identity struct {
	holder    string
	tenant    string
	expires   time.Time
	holderEnd time.Time
	browser   bool
	refresh   []string
}

// needsHolder also selects the restricted proxy request and response
// handling. A delegated session has to identify a single holder before
// we can look up either a permission or a personal field.
func (d *Door) needsHolder() bool { return d.routes != nil || d.headers.needsProfile() }

// allow is shared by keys, built-in sessions and a trusted proxy identified
// by subject. Finish authorization and profile selection before writing any
// headers for the application.
func (d *Door) allow(w http.ResponseWriter, r *http.Request, a asked, who identity) {
	if d.needsHolder() && !bearer.ValidID(who.holder) {
		later(w, "the sign-in service did not identify a holder")
		return
	}
	// FreshKey already checked the holder's window. Keep that deadline
	// even when the upstream alone evaluates the service's entry policy.
	holderEnd := who.holderEnd
	if d.routes != nil && !a.service.downstream() {
		ok, until, err := d.keys.AllowsUntil(r.Context(), who.holder, a.service.App, a.service.Permission)
		if err != nil && !errors.Is(err, bearer.ErrRefused) {
			later(w, "the service permission cannot be checked just now")
			return
		}
		if !ok || err != nil {
			say(w, http.StatusForbidden, "the holder does not have access to this service")
			return
		}
		holderEnd = until
	}
	headers, ok := d.byService[a.service.ID]
	if !ok {
		headers = d.headers
	}
	signed := a.service.Assertion != nil && !who.browser
	var profile bearer.Profile
	if signed || headers.needsProfile() {
		// For signed keys also confirm the holder in the authenticated
		// tenant. The headers and the assertion share the same read.
		domain := headers.domain
		if signed && a.service.Assertion.Email != nil {
			domain = a.service.Assertion.Email.Domain
		}
		var err error
		profile, err = d.keys.Profile(r.Context(), who.holder, who.tenant, headers.alias, domain)
		if errors.Is(err, bearer.ErrRefused) {
			say(w, http.StatusForbidden, "this account cannot use this service")
			return
		}
		if err != nil {
			later(w, "the account details cannot be checked just now")
			return
		}
		// Reading all pages can outlast a short-lived key.
		if !who.expires.IsZero() && !d.now().Before(who.expires) {
			d.refuse(w, http.StatusUnauthorized, a, "the key has ended")
			return
		}
	}

	if signed && !d.issue(w, r, a, who, holderEnd, profile) {
		return
	}
	if who.browser {
		if own := r.Header.Get("Authorization"); own != "" {
			w.Header().Set("Authorization", own)
		}
		for _, c := range who.refresh {
			w.Header().Add("Set-Cookie", c)
		}
	}
	if site := d.browser.Sites[a.host]; site != nil {
		for _, line := range site.AppCookies(r.Header) {
			w.Header().Add("Cookie", line)
		}
	}
	headers.write(w.Header(), who.holder, profile)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

// say is an answer of the door's own that is one sentence.
func say(w http.ResponseWriter, status int, words string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = fmt.Fprintln(w, words)
}

// later is somebody who has to be asked and cannot be: nobody is let in, and
// nothing is said of the credential, which may be good.
func later(w http.ResponseWriter, words string) {
	w.Header().Set("Retry-After", "5")
	say(w, http.StatusServiceUnavailable, words)
}
