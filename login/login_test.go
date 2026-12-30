package login_test

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	entmigrate "github.com/lesomnus/roster/internal/ent/migrate"
	"github.com/lesomnus/roster/internal/idptest"
	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/server/vouch/vouchtest"
)

const password = "correct horse battery staple"

// hydra is as much of Hydra as this app talks to, and a record of what it was
// told.
//
// A fake rather than the real thing because what these tests are about is the
// **flow** -- which tenant a challenge resolves to, which key its calls go
// out with, and what ends up in the token -- and none of that is decided by
// Hydra. What Hydra decides is the protocol around it, and `compose.yaml` runs
// the real one for that.
type hydra struct {
	*httptest.Server

	mu          sync.Mutex
	client      map[string]string // challenge -> the client it was raised for
	subject     string            // what `acceptLoginRequest` was told
	rememberFor int64             // how long that login can be remembered in seconds
	claims      map[string]any    // what `acceptConsentRequest` was told
	accepted    int
	rejected    bool
	forgotten   []string     // the subjects hydra was told to forget
	ungranted   []string     // the subjects whose every client's grant hydra was told to revoke
	revoked     []url.Values // requests to revoke only one client's grant

	// The third challenge. `rp` is whether a relying party started it, which
	// is the field the app's one refusal reads; `leaving` is whose session at
	// Hydra it is about, where a test says, and `somebody` otherwise.
	rp        map[string]bool
	leaving   map[string]string
	endedBy   map[string]bool
	refusedBy map[string]bool

	// The fourth, which is the device grant's -- and the one challenge a real
	// Hydra offers no way to **read**, only to answer. So there is nothing here
	// keyed by it that a `GET` would serve: what this holds is which short code
	// each challenge will accept, and what the app sent when it tried.
	codes map[string]string
	typed map[string]string

	// Where a test says, the address of the issuer whose admin side this is, and
	// what is answered next is then there, as a real Hydra's is: a verifier on
	// its verification address, from where the browser is sent on
	// (`terminal_test.go`). Paths that lead nowhere otherwise.
	issuer string

	// Audiences: what a challenge asks for, what a client is registered for,
	// and what the app answered with -- granted, or the error it refused with.
	audience   map[string][]string // challenge -> requested
	registered map[string][]string // client -> registered
	granted    []string
	refusal    string
	refusals   map[string]int // challenge -> how often a consent was refused
	grants     map[string]int // challenge -> how often a consent was accepted, even without claims

	// What else a challenge's authorization request carried, which a real
	// Hydra keeps in `request_url` with the rest of it.
	asking map[string]url.Values // challenge -> the extra parameters

	// The scopes a challenge asked for, where a test says; `openid`, `profile`
	// and `email` otherwise.
	scope map[string][]string

	// Who a challenge's login was accepted as, which a real Hydra carries on to
	// the consent request as its `subject`.
	subjectOf map[string]string

	// What a challenge's login was accepted as having proved, its `amr`, for
	// the challenges accepted with one. A real Hydra v26.2.0 takes it as sent
	// and writes it into that flow's ID token as it was given; a flow accepted
	// with none has no `amr`, a skipped one included, and a refresh says the
	// `amr` of the flow it began at -- measured against the image (#757). So
	// what this holds is what the token would say, and a challenge missing
	// from it is a token with no `amr`.
	amr map[string][]string

	// The browsers Hydra remembers: a login challenge raised with `skip` and
	// the subject it already knows -- and the error a login was refused with
	// instead of accepted.
	remembered map[string]string
	loginNo    map[string]string

	// The consents Hydra remembers, which it raises with `skip` too; and the
	// challenges raised by a device's code rather than by a client's redirect,
	// which a real Hydra records another request for ([hydra.printedFor]).
	consented map[string]bool
	device    map[string]bool

	// Where a test says, the redirect a challenge's authorization request named
	// and what a client registered: a command line's loopback address, and the
	// registration beside it. The harness's own otherwise ([redirectHostFor]).
	sendsTo   map[string]string   // challenge -> redirect_uris
	registers map[string][]string // client -> redirect_uris

	// Clients held whole, where a test says: the document `GET` answers and
	// `PATCH` writes, as Hydra does (`callbacks_test.go`). `patched` counts
	// the patches taken, `read` the reads of a held document; `meddle` is
	// another writer whose document lands just after the next patch; and
	// `down` answers every call about a client 503.
	docs    map[string]map[string]any
	patched int
	read    int
	meddle  func(before map[string]any) map[string]any
	down    bool
}

func newHydra(t *testing.T) *hydra {
	h := &hydra{
		client:    map[string]string{},
		rp:        map[string]bool{},
		leaving:   map[string]string{},
		endedBy:   map[string]bool{},
		refusedBy: map[string]bool{},
		codes:     map[string]string{},
		typed:     map[string]string{},

		audience:   map[string][]string{},
		registered: map[string][]string{},
		refusals:   map[string]int{},
		grants:     map[string]int{},
		asking:     map[string]url.Values{},
		scope:      map[string][]string{},

		subjectOf:  map[string]string{},
		amr:        map[string][]string{},
		remembered: map[string]string{},
		loginNo:    map[string]string{},
		consented:  map[string]bool{},
		device:     map[string]bool{},
		docs:       map[string]map[string]any{},
		sendsTo:    map[string]string{},
		registers:  map[string][]string{},
	}

	m := http.NewServeMux()
	m.HandleFunc("GET /admin/oauth2/auth/requests/login", func(w http.ResponseWriter, r *http.Request) {
		h.raised(w, r, "login_challenge")
	})
	m.HandleFunc("GET /admin/oauth2/auth/requests/consent", func(w http.ResponseWriter, r *http.Request) {
		h.raised(w, r, "consent_challenge")
	})
	m.HandleFunc("PUT /admin/oauth2/auth/requests/login/accept", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Subject     string    `json:"subject"`
			Amr         *[]string `json:"amr"`
			RememberFor int64     `json:"remember_for"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)

		c := r.URL.Query().Get("login_challenge")

		h.mu.Lock()
		h.subject, h.accepted = body.Subject, h.accepted+1
		h.rememberFor = body.RememberFor
		h.subjectOf[c] = body.Subject
		delete(h.amr, c)
		if body.Amr != nil {
			h.amr[c] = *body.Amr
		}
		h.mu.Unlock()

		writeJson(w, map[string]string{"redirect_to": h.next("login_verifier", c, "/consent?consent_challenge="+c)})
	})
	m.HandleFunc("PUT /admin/oauth2/auth/requests/login/reject", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)

		h.mu.Lock()
		h.loginNo[r.URL.Query().Get("login_challenge")] = body.Error
		h.mu.Unlock()

		writeJson(w, map[string]string{"redirect_to": "/refused"})
	})
	// The logout challenge, and accepting it. What a real Hydra does with the
	// second is end the session it holds for that browser; what this does is
	// remember that it was asked, which is the fact the app is on the hook for.
	m.HandleFunc("GET /admin/oauth2/auth/requests/logout", func(w http.ResponseWriter, r *http.Request) {
		c := r.URL.Query().Get("logout_challenge")

		h.mu.Lock()
		client, ok := h.client[c]
		rp := h.rp[c]
		subject := h.leaving[c]
		h.mu.Unlock()

		if !ok {
			http.Error(w, `{"error":"no such challenge"}`, http.StatusNotFound)

			return
		}
		if subject == "" {
			subject = "somebody"
		}
		writeJson(w, map[string]any{
			"challenge":    c,
			"subject":      subject,
			"rp_initiated": rp,
			"client":       map[string]string{"client_id": client},
		})
	})
	m.HandleFunc("PUT /admin/oauth2/auth/requests/logout/accept", func(w http.ResponseWriter, r *http.Request) {
		c := r.URL.Query().Get("logout_challenge")

		h.mu.Lock()
		h.endedBy[c] = true
		h.mu.Unlock()

		writeJson(w, map[string]any{"redirect_to": "https://a-product.test/after-logout"})
	})
	// And refusing it, which a real Hydra answers with a 204 and no body.
	m.HandleFunc("PUT /admin/oauth2/auth/requests/logout/reject", func(w http.ResponseWriter, r *http.Request) {
		c := r.URL.Query().Get("logout_challenge")

		h.mu.Lock()
		h.refusedBy[c] = true
		h.mu.Unlock()

		w.WriteHeader(http.StatusNoContent)
	})

	// The device grant's one endpoint, and there is deliberately no `GET` beside
	// it: a real Hydra has `.../requests/device/accept` and nothing to read the
	// challenge with, which is why `login/device.go` draws its screen without
	// asking anybody anything.
	//
	// A wrong code is a 400 carrying Hydra's own words, because telling that
	// apart from *Hydra is down* is the one thing the app does with this answer.
	m.HandleFunc("PUT /admin/oauth2/auth/requests/device/accept", func(w http.ResponseWriter, r *http.Request) {
		c := r.URL.Query().Get("device_challenge")

		var body struct {
			UserCode string `json:"user_code"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)

		h.mu.Lock()
		want, ok := h.codes[c]
		h.typed[c] = body.UserCode
		h.mu.Unlock()

		if !ok || want != body.UserCode && want != anyCode {
			http.Error(w, `{"error":"invalid_request","error_description":"The 'user_code' session could not be found or has expired or is otherwise malformed."}`,
				http.StatusBadRequest)

			return
		}

		// Into the ordinary flow, which is the whole point: everything after this
		// is `/login` and `/consent`, unchanged.
		writeJson(w, map[string]string{"redirect_to": h.next("device_verifier", c, "https://issuer.test/oauth2/device/verify?login_challenge="+c)})
	})

	// What a client registered, which a flow with no redirect in its request is
	// resolved through (`login/at.go`): a device's. One redirect, at the host
	// the harness gives that client's tenant.
	m.HandleFunc("PATCH /admin/clients/{id}", h.patch)
	m.HandleFunc("GET /admin/clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		h.mu.Lock()
		if h.down {
			h.mu.Unlock()
			http.Error(w, `{"error":"unavailable"}`, http.StatusServiceUnavailable)

			return
		}
		if doc, ok := h.docs[id]; ok {
			h.read++
			b, _ := json.Marshal(doc)
			h.mu.Unlock()
			w.Header().Set("content-type", "application/json")
			_, _ = w.Write(b)

			return
		}
		redirects := h.registers[id]
		h.mu.Unlock()
		if redirects == nil {
			redirects = []string{"https://" + redirectHostFor(id) + "/callback"}
		}
		writeJson(w, map[string]any{
			"client_id":     id,
			"redirect_uris": redirects,
		})
	})

	m.HandleFunc("DELETE /admin/oauth2/auth/sessions/login", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.forgotten = append(h.forgotten, r.URL.Query().Get("subject"))
		h.mu.Unlock()

		w.WriteHeader(http.StatusNoContent)
	})
	// What a refresh token hangs off. Record revocation of a single client's
	// grant separately from a sign-out everywhere (`all=true`).
	m.HandleFunc("DELETE /admin/oauth2/auth/sessions/consent", func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		if q := r.URL.Query(); q.Get("all") == "true" {
			h.ungranted = append(h.ungranted, q.Get("subject"))
		} else {
			h.revoked = append(h.revoked, q)
		}
		h.mu.Unlock()

		w.WriteHeader(http.StatusNoContent)
	})
	m.HandleFunc("PUT /admin/oauth2/auth/requests/consent/reject", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)

		h.mu.Lock()
		h.rejected, h.refusal = true, body.Error
		h.refusals[r.URL.Query().Get("consent_challenge")]++
		h.mu.Unlock()

		writeJson(w, map[string]string{"redirect_to": "/denied"})
	})
	m.HandleFunc("PUT /admin/oauth2/auth/requests/consent/accept", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Audience []string `json:"grant_access_token_audience"`
			Session  struct {
				IdToken map[string]any `json:"id_token"`
			} `json:"session"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)

		h.mu.Lock()
		h.claims, h.granted = body.Session.IdToken, body.Audience
		h.grants[r.URL.Query().Get("consent_challenge")]++
		h.mu.Unlock()

		writeJson(w, map[string]string{"redirect_to": h.next("consent_verifier", r.URL.Query().Get("consent_challenge"), "/done")})
	})

	h.Server = httptest.NewServer(m)
	t.Cleanup(h.Close)

	return h
}

// anyCode is a device flow whose code this does not know, since another handed
// it out ([hydra.printed]); [hydra.sent] says which came.
const anyCode = "*"

// next is where a browser is sent once an answer was taken: `otherwise`, but for
// a test with an issuer in front.
func (h *hydra) next(verifier, challenge, otherwise string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.issuer == "" {
		return otherwise
	}

	return h.issuer + "/device?" + verifier + "=" + challenge
}

func (h *hydra) raised(w http.ResponseWriter, r *http.Request, param string) {
	c := r.URL.Query().Get(param)

	h.mu.Lock()
	client, ok := h.client[c]
	h.mu.Unlock()

	if !ok {
		http.Error(w, `{"error":"no such challenge"}`, http.StatusNotFound)

		return
	}

	h.mu.Lock()
	asked, registered := h.audience[c], h.registered[client]
	extra := ""
	if v := h.asking[c]; len(v) > 0 {
		extra = "&" + v.Encode()
	}
	scope := h.scope[c]

	// A consent is about whoever its login was accepted as, and skipped where
	// Hydra remembers one; a login is about nobody yet, unless this is a
	// browser Hydra remembers.
	subject, skip := h.subjectOf[c], h.consented[c]
	if param == "login_challenge" {
		subject, skip = h.remembered[c], h.remembered[c] != ""
	}
	device := h.device[c]
	redirect := h.sendsTo[c]
	h.mu.Unlock()
	if redirect == "" {
		redirect = "https://" + redirectHostFor(client) + "/callback"
	}
	if scope == nil {
		scope = []string{"openid", "profile", "email"}
	}

	// The authorization request, whole, which is what a real Hydra records
	// and what says **which tenant** this flow is about (#36): the host of
	// the `redirect_uri` in it. Derived from the client id here because the
	// harness names clients `<alias>-web` and `<alias>-mobile`, so one
	// fixture covers both of a tenant's products reaching one sign-in.
	//
	// A device's flow has no authorization request. What Hydra v26.2.0 records
	// for one is the address the browser brought the code to, its own
	// verification endpoint, with the client and no redirect: read off the
	// image, for the login request and the consent request alike.
	request := "https://issuer.test/oauth2/auth?client_id=" + client +
		"&redirect_uri=" + url.QueryEscape(redirect) + extra
	if device {
		request = "https://issuer.test/oauth2/device/verify?client_id=" + client
	}

	writeJson(w, map[string]any{
		"challenge": c,
		"client":    map[string]any{"client_id": client, "audience": registered},
		"subject":   subject,
		"skip":      skip,

		"requested_access_token_audience": asked,
		"request_url":                     request,
		"requested_scope":                 scope,
	})
}

// redirectHostFor is where a client sends a browser back, as this harness
// arranges it: `contoso-web` belongs to contoso, at `contoso.app.test`.
//
// A tenant's `Host` row names it, so the app resolves the flow to them. A client
// whose prefix is nobody's -- `stray-…` -- resolves to nothing, which is the
// refusal the old shape got from a client map and gets from roster's rows now.
func redirectHostFor(client string) string {
	alias, _, _ := strings.Cut(client, "-")

	return alias + ".app.test"
}

// printed is a device flow Hydra is holding, and the code it is waiting for.
//
// No client and no redirect, because the device grant carries neither -- which is
// exactly the shape `login/at.go`'s fallback was written for. The screen this
// feeds needs nothing else: it does not resolve a tenant, because nobody is being
// signed in yet.
func (h *hydra) printed(challenge, code string) {
	h.mu.Lock()
	h.codes[challenge] = code
	h.mu.Unlock()
}

// sent is what the app handed Hydra as the code, which is the half of `POST
// /device` a test cannot see from the answer.
func (h *hydra) sent(challenge string) (string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.typed[challenge]

	return v, ok
}

// raise is a browser arriving at a client's `/login`, as far as this app sees.
// asked is a logout Hydra was told about, and whether a relying party started
// it. `raise` is its sibling for a login.
func (h *hydra) asked(challenge, client string, rp bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.client[challenge] = client
	h.rp[challenge] = rp
}

// askedOf is [hydra.asked] for a logout about `subject`: a real Hydra says whose
// session a logout challenge would end, hint or no hint.
func (h *hydra) askedOf(challenge, client, subject string, rp bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.client[challenge] = client
	h.rp[challenge] = rp
	h.leaving[challenge] = subject
}

// ended is whether that logout challenge was accepted.
func (h *hydra) ended(challenge string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.endedBy[challenge]
}

// refused is whether it was answered with a no, which is a different fact from
// not having been answered at all.
func (h *hydra) refused(challenge string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.refusedBy[challenge]
}

func (h *hydra) raise(challenge, client string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.client[challenge] = client
}

// raiseWith is [hydra.raise] for a client asking the scopes given.
func (h *hydra) raiseWith(challenge, client string, scope ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.client[challenge] = client
	h.scope[challenge] = scope
}

// printedFor is [hydra.raise] for a flow a device began: the login challenge,
// and the consent challenge after it, that Hydra raises once somebody has typed
// the device's code. The same two requests as any flow's, about a request that
// is not an authorization request.
func (h *hydra) printedFor(challenge, client string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.client[challenge] = client
	h.device[challenge] = true
}

// consents is Hydra remembering the consent a challenge asks for, so that it
// raises it with `skip`.
func (h *hydra) consents(challenge string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.consented[challenge] = true
}

// remembers is [hydra.raise] for a browser Hydra already knows as `subject`:
// the challenge comes with `skip`, which is a real Hydra saying it would not
// draw the form.
func (h *hydra) remembers(challenge, client, subject string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.client[challenge] = client
	h.remembered[challenge] = subject
}

// proved is the `amr` a challenge's login was accepted with, and whether it
// was accepted with one at all: what that flow's ID token would say.
func (h *hydra) proved(challenge string) ([]string, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.amr[challenge]

	return v, ok
}

// refusedLogin is the error a login challenge was refused with, or nothing.
func (h *hydra) refusedLogin(challenge string) string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.loginNo[challenge]
}

func (h *hydra) told() (string, map[string]any) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.subject, h.claims
}

func (h *hydra) forgot() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return append([]string(nil), h.forgotten...)
}

func (h *hydra) ungrants() []string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return append([]string(nil), h.ungranted...)
}

// times is how often hydra was told to forget one subject.
func (h *hydra) times(subject string) int {
	h.mu.Lock()
	defer h.mu.Unlock()

	n := 0
	for _, v := range h.forgotten {
		if v == subject {
			n++
		}
	}

	return n
}

// refusedConsent is how often a consent challenge was answered with a refusal.
func (h *hydra) refusedConsent(challenge string) int {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.refusals[challenge]
}

func (h *hydra) said() (int, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.accepted, h.rejected
}

func writeJson(w http.ResponseWriter, v any) {
	w.Header().Set("content-type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// deployment is a roster with two tenants and the Login App in front of both.
type deployment struct {
	s     *cmd.Server
	hydra *hydra
	app   *httptest.Server
	a     *login.App

	// An tenant, over the wire. `SyncService` publishes from an interceptor,
	// so a write through `Ungated` writes the row and tells nobody
	// (`cmd/sync_test.go` says so in as many words) -- and this test is about
	// what a stream carries.
	conn *grpc.ClientConn
	ops  context.Context

	who map[string]pdid.Id // alias -> the person in that tenant's tenant

	// asked is every method roster answered on the wire, counted where it
	// arrived: what this app sent, as `account`'s harness counts it.
	mu    sync.Mutex
	asked []string

	// door is the app's own key, and calls is every call roster answered that
	// came with it, with the `roster-at` it carried, unary and streams alike:
	// whom this app asked about, as roster saw it.
	door  string
	calls []doorCall
}

// doorCall is one call the app made, as roster received it.
type doorCall struct {
	method string
	at     string
}

// recordDoor notes a call that came with the app's own key.
func (d *deployment) recordDoor(ctx context.Context, method string) {
	md, _ := metadata.FromIncomingContext(ctx)
	if v := md.Get("authorization"); len(v) == 0 || v[0] != "Bearer "+d.door {
		return
	}
	at := ""
	if v := md.Get(front.HeaderAt); len(v) > 0 {
		at = v[0]
	}

	d.mu.Lock()
	d.calls = append(d.calls, doorCall{method, at})
	d.mu.Unlock()
}

// doorCalls is what [deployment.recordDoor] noted so far.
func (d *deployment) doorCalls() []doorCall {
	d.mu.Lock()
	defer d.mu.Unlock()

	return slices.Clone(d.calls)
}

// streaming is [deployment.counting] for a stream, which notes it as the
// app's own call and nothing else.
func (d *deployment) streaming(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	d.recordDoor(ss.Context(), info.FullMethod)

	return handler(srv, ss)
}

// askedOf is how many times roster was asked `method`.
func (d *deployment) askedOf(method string) int {
	d.mu.Lock()
	defer d.mu.Unlock()

	n := 0
	for _, v := range d.asked {
		if v == method {
			n++
		}
	}

	return n
}

// counting is the interceptor that fills [deployment.asked].
func (d *deployment) counting(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	d.mu.Lock()
	d.asked = append(d.asked, info.FullMethod)
	d.mu.Unlock()
	d.recordDoor(ctx, info.FullMethod)

	return handler(ctx, req)
}

func serve(t *testing.T) *deployment { return serveWith(t, login.Skip) }

func serveWith(t *testing.T, how login.Consent) *deployment { return serveAs(t, how, nil) }

// serveAs is the deployment with one more say over its configuration, for the
// settings only one test is about -- the enrolment policy, so far.
func serveAs(t *testing.T, how login.Consent, with func(*login.Config)) *deployment {
	t.Helper()

	return serveFor(t, how, with, nil)
}

// serveFor is the deployment, and where `tenants` names any, the app is the
// door a deployment puts outside for those tenants alone (`login.tenants`):
// installed in each as an app, `outside`, the way `docs/login.md` says --
// [cli.InstallApp], which is `roster app install`, with the role's list
// [cli.LoginTenantMethods] -- and holding a key that may call nothing as
// itself. The tenants it is not installed in nominated only the app every
// other test here is, whose key this one is not.
// The prepare hooks run once the tenant and holder IDs are available.
func serveFor(t *testing.T, how login.Consent, with func(*login.Config), tenants []string, prepare ...func(*deployment, *login.Config)) *deployment {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	drv, dsn := pdtest.DB(t)
	cdrv, cdsn := pdtest.DB(t)
	key := make([]byte, 32)
	_, err := rand.Read(key)
	x.NoError(err)

	s, err := cmd.Build(ctx, cmd.Config{
		Db:      config.DbConfig{Driver: drv, Dsn: dsn},
		Watch:   config.WatchConfig{Broker: config.BrokerMemory},
		Control: cmd.ControlConfig{Db: config.DbConfig{Driver: cdrv, Dsn: cdsn}},
		Vouch:   cmd.VouchConfig{Keys: []string{"one:" + base64.StdEncoding.EncodeToString(key)}},
	})
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	x.NoError(entmigrate.NewSchema(s.Drv).Create(ctx))
	x.NoError(entmigrate.NewSchema(s.Control.Drv).Create(ctx))
	x.NoError(s.MakeFileTables(ctx))
	x.NoError(s.Control.MakeFileTables(ctx))

	_, err = cmd.Seed(ctx, s, cmd.Seeding{Tenant: "contoso", Holder: "admin", Operator: "ops"})
	x.NoError(err)

	d := &deployment{s: s, hydra: newHydra(t), who: map[string]pdid.Id{}}
	opsKey := ""

	// The app's one credential: a deployment key, on a control-plane holder.
	//
	// What it calls before a flow names a tenant, and nothing else:
	// `cli.LoginResolving`, the list `roster login provision` mints its key
	// with, so that every flow walked here is walked on that list. What every
	// call *inside* a flow may do is the nominated holder's role, because
	// `keys.At` answers as that holder with `frame.Whole()` and does not carry
	// the key's own list through.
	//
	// And `HostService/List` where the configuration has callbacks, as
	// `roster login provision` adds it then.
	resolving := cli.LoginResolving
	if with != nil {
		probe := login.Config{}
		with(&probe)
		if len(probe.Callbacks) > 0 {
			resolving = append(slices.Clone(cli.LoginResolving), rstr.HostService_List_FullMethodName)
		}
	}
	var borrower pdid.Id
	front := func() string {
		who, err := cmd.HolderNamed(ctx, s.Control, "login-app")
		x.NoError(err)
		borrower = who
		token, sum, err := keys.Mint(keys.PrefixDeployment)
		x.NoError(err)
		_, err = s.Control.Ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build(), Alias: "login-app", Secret: sum,
			Methods: resolving,
		}.Build())
		x.NoError(err)

		return token
	}()

	// Two tenants, each with a person who has a password and a key for this
	// app -- one per tenant, on a holder inside it.
	for _, alias := range []string{"contoso", "fabrikam"} {
		var tn *rstr.Tenant
		if alias == "contoso" {
			tn, err = s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
				Ref: rstr.TenantRef_builder{Alias: proto.String(alias)}.Build(),
			}.Build())
		} else {
			tn, err = s.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: alias}.Build())
		}
		x.NoError(err)
		at := rstr.TenantRef_builder{Id: tn.GetId()}.Build()

		// Somebody to sign in. The **same password in both**, on purpose: two
		// tenants' people reuse one, and what must not follow is that a flow
		// for one of them reaches the other.
		who, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{
			Tenant: at, Alias: "erin", Name: "Erin of " + alias,
		}.Build())
		x.NoError(err)
		_, err = s.Ungated.Credential().Set(ctx, rstr.CredentialSetRequest_builder{
			Holder: rstr.HolderRef_builder{Id: who.GetId()}.Build(), Secret: []byte(password),
		}.Build())
		x.NoError(err)
		id, err := pdid.From(who.GetId())
		x.NoError(err)
		d.who[alias] = id

		// And the one method a delegation this app mints is for, so the
		// intersection is not empty.
		role, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{
			Tenant: at, Alias: "person", Methods: login.Methods,
		}.Build())
		x.NoError(err)
		_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
			Role:   rstr.RoleRef_builder{Id: role.GetId()}.Build(),
			Holder: rstr.HolderRef_builder{Id: who.GetId()}.Build(),
		}.Build())
		x.NoError(err)

		// The app, as a holder in this tenant, with a key that acts as it.
		//
		// Its role is `cli.LoginMethods`, the list `roster login provision`
		// writes: what a flow walked here may call is what a flow in a
		// deployment may, so a call the app makes that the list has not got is
		// a test here that fails.
		front, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "login-app"}.Build())
		x.NoError(err)
		frontRole, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{
			Tenant: at, Alias: "front-door",
			Methods: append([]string{
				"/roster.TenantService/Update",
				"/roster.EmailService/Add",

				// What `enrol: enrolling` needs, and what the role `roster login
				// provision` writes holds only where a deployment said so. Here
				// so that one test can be about the policy rather than about the
				// grant.
				"/roster.HolderService/Add",
			}, cli.LoginMethods...),
		}.Build())
		x.NoError(err)
		_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
			Role:   rstr.RoleRef_builder{Id: frontRole.GetId()}.Build(),
			Holder: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
		}.Build())
		x.NoError(err)

		// The name this tenant answers at, and the holder above nominated for
		// this app's key.
		//
		// This is what replaced a key per tenant (#36): the app holds one `rk_`
		// and sends `roster-at` per request; the name says which tenant, and the
		// `Nomination` is what roster narrows that key **to** there. Two clients
		// still reach one sign-in -- a customer with two products has two -- and
		// both resolve here through the redirect they named rather than through
		// a map.
		_, err = s.Ungated.Host().Add(ctx, rstr.HostAddRequest_builder{
			Tenant: at, Name: alias + ".app.test",
		}.Build())
		x.NoError(err)
		_, err = s.Ungated.Nomination().Add(ctx, rstr.NominationAddRequest_builder{
			Tenant: at, BorrowerId: borrower.Bytes(),
			ActsAs: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
		}.Build())
		x.NoError(err)

		if alias != "contoso" {
			continue
		}

		// Somebody who may operate on contoso's people, for the pokes below.
		// Over the wire, because that is the only way a write is published.
		ops, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "poker"}.Build())
		x.NoError(err)
		everything, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{
			Tenant: at, Alias: "poke-all", Methods: []string{"/roster.*/*"},
		}.Build())
		x.NoError(err)
		_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
			Role:   rstr.RoleRef_builder{Id: everything.GetId()}.Build(),
			Holder: rstr.HolderRef_builder{Id: ops.GetId()}.Build(),
		}.Build())
		x.NoError(err)

		var sum2 []byte
		opsKey, sum2, err = keys.Mint(keys.PrefixTenant)
		x.NoError(err)
		_, err = s.Ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: ops.GetId()}.Build(), Alias: "poker", Secret: sum2,
			Methods: []string{"/roster.*/*"},
		}.Build())
		x.NoError(err)
	}

	if len(tenants) > 0 {
		for _, alias := range tenants {
			_, err := cli.InstallApp(ctx, s, cli.AppInstall{Name: "outside", Tenant: alias, Allow: cli.LoginTenantMethods("")})
			x.NoError(err)
		}
		who, err := cmd.HolderNamed(ctx, s.Control, "outside")
		x.NoError(err)
		token, sum, err := keys.Mint(keys.PrefixDeployment)
		x.NoError(err)
		// `--narrowed`: nothing of its own.
		_, err = s.Control.Ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build(), Alias: "door", Secret: sum,
		}.Build())
		x.NoError(err)
		front = token
	}
	d.door = front

	g, err := s.Grpc(ctx, cmd.Config{}, grpc.ChainUnaryInterceptor(d.counting), grpc.ChainStreamInterceptor(d.streaming))
	x.NoError(err)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	go func() { _ = g.Serve(l) }()
	t.Cleanup(func() { g.Stop() })

	d.conn, err = grpc.NewClient(l.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	x.NoError(err)
	t.Cleanup(func() { d.conn.Close() })
	d.ops = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+opsKey)

	seal := make([]byte, authsession.KeySize)
	_, err = rand.Read(seal)
	x.NoError(err)
	sealed, err := authsession.NewSealed(seal)
	x.NoError(err)

	cfg := login.Config{
		// The page, standing in for the build: what these tests are about is
		// the flow, and `ts/login/` is checked by the compiler and by
		// `scripts/e2e.sh`.
		// One document and a 404 for everything else, which is what a build
		// is. A fixture that answered every path was green on a screen whose
		// path `page()` had not been taught to rewrite, and `hydra.sh` found
		// it -- so this is the shape of the thing rather than a stand-in for
		// it.
		Page: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.NotFound(w, r)

				return
			}
			_, _ = w.Write([]byte("the form"))
		}),
		Consent:        how,
		Roster:         l.Addr().String(),
		Insecure:       true,
		Hydra:          d.hydra.URL,
		Sessions:       authsession.New(sealed, authsession.Insecure()),
		Key:            front,
		Tenants:        tenants,
		InsecureCookie: true,
	}
	// The fake providers are on this machine, where this app asks no provider
	// unless its deployment says it may (`login.private_hosts`).
	cfg.PrivateHosts, err = arrives.ParsePrivateHosts(idptest.Loopback)
	x.NoError(err)
	if with != nil {
		with(&cfg)
	}
	for _, setup := range prepare {
		setup(d, &cfg)
	}

	a, err := login.New(ctx, cfg)
	x.NoError(err)
	t.Cleanup(func() { a.Close() })

	d.a = a
	d.app = httptest.NewServer(a.Handler())
	t.Cleanup(d.app.Close)

	return d
}

// browser is one, with a jar and no redirects followed: the redirects are the
// assertions.
func (d *deployment) browser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)

	return &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// signIn is the page's two calls: the form, then the last hop.
func (d *deployment) signIn(t *testing.T, b *http.Client, challenge, who, secret string) (string, int) {
	t.Helper()
	x := require.New(t)

	at := func(path string) string {
		return d.app.URL + path + "?login_challenge=" + url.QueryEscape(challenge)
	}

	body, err := json.Marshal(map[string]string{"alias": who, "password": secret})
	x.NoError(err)
	res, err := b.Post(at("/session"), "application/json", strings.NewReader(string(body)))
	x.NoError(err)
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		return "", res.StatusCode
	}

	res, err = b.Post(at("/accept"), "", nil)
	x.NoError(err)
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", res.StatusCode
	}

	var to struct {
		To string `json:"redirect_to"`
	}
	x.NoError(json.NewDecoder(res.Body).Decode(&to))

	return to.To, res.StatusCode
}

// TestTheFormIsNeverKeptAndWhatItLoadsIsNotItsToSay is `page()`'s one header.
//
// `no-store` on the document, because a stale copy of it is a browser posting
// to a challenge that has been spent. It was `no-store` on every path, which
// threw away the caching of the bundles under `assets/` -- named by their
// content, carrying no challenge -- and was the one page of roster's four that
// set anything at all (#69). What a browser may keep of a bundle is the file
// server's to say (`cmd.Page`), and this app now leaves it to say it.
func TestTheFormIsNeverKeptAndWhatItLoadsIsNotItsToSay(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	b := d.browser(t)

	d.hydra.raise("c1", "contoso-web")

	res, err := b.Get(d.app.URL + "/login?login_challenge=c1")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)
	x.Equal("no-store", res.Header.Get("Cache-Control"), "a screen bound to a challenge was left for the browser to keep")

	// A bundle's road: the fixture answers 404, as a build does for a name it
	// has not got, and what matters is that this app said nothing about it.
	res, err = b.Get(d.app.URL + "/assets/index-DTU4Ooe7.js")
	x.NoError(err)
	defer res.Body.Close()
	x.NotEqual("no-store", res.Header.Get("Cache-Control"), "the app overruled the file server about a bundle")
}

// TestALoginAppTellsHydraWhoSignedIn is the whole of it, once, end to end.
//
// A browser arrives with a challenge, types a password, and what Hydra is told
// is a `Holder.id` -- which is the claim `docs/position.md` makes and the one
// nothing in this repository stood behind until now.
func TestALoginAppTellsHydraWhoSignedIn(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	b := d.browser(t)

	d.hydra.raise("c1", "contoso-web")

	// The redirect from Hydra: a form, and a flow this browser is now in.
	res, err := b.Get(d.app.URL + "/login?login_challenge=c1")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	to, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code)
	x.Contains(to, "consent_challenge=c1")

	subject, _ := d.hydra.told()
	x.Equal(d.who["contoso"].String(), subject, "hydra was told the wrong subject")

	// The consent hop, which is the only place this app reads a person.
	res, err = b.Get(d.app.URL + "/consent?consent_challenge=c1")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)

	_, claims := d.hydra.told()
	x.Equal("erin", claims["preferred_username"])
	x.Equal("Erin of contoso", claims["name"])

	// No `methods`, ever: it is roster's answer about roster and a copy of it
	// in a token is a copy that goes stale without the product noticing.
	x.NotContains(claims, "methods")
}

// TestATokenCarriesTheGroupsShownToItsClient, end to end: a client that asked
// for `groups` is told the person's groups that a `GroupExposure` shows to it,
// by the client id the flow is for -- and not the groups shown to another
// client, nor the ones shown to none.
func TestATokenCarriesTheGroupsShownToItsClient(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	b := d.browser(t)
	ctx := t.Context()

	contoso := rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build()
	for _, v := range []struct {
		alias  string
		client string
	}{
		{"dtrack-triage", "contoso-web"},
		{"cluster-admins", "kube"},
		{"on-call", ""},
	} {
		g, err := d.s.Ungated.Group().Add(ctx, rstr.GroupAddRequest_builder{Tenant: contoso, Alias: v.alias}.Build())
		x.NoError(err)
		ref := rstr.GroupRef_builder{Id: g.GetId()}.Build()
		if v.client != "" {
			_, err = d.s.Ungated.GroupExposure().Add(ctx, rstr.GroupExposureAddRequest_builder{Group: ref, Client: v.client}.Build())
			x.NoError(err)
		}
		_, err = d.s.Ungated.GroupMembership().Add(ctx, rstr.GroupMembershipAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(), Group: ref,
		}.Build())
		x.NoError(err)
	}

	d.hydra.raiseWith("c1", "contoso-web", "openid", "profile", "groups")
	res, err := b.Get(d.app.URL + "/login?login_challenge=c1")
	x.NoError(err)
	res.Body.Close()
	_, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code)

	res, err = b.Get(d.app.URL + "/consent?consent_challenge=c1")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)

	_, claims := d.hydra.told()
	x.Equal([]any{"dtrack-triage"}, claims["groups"])
	x.NotContains(claims, "email", "a scope it did not ask for")
}

// TestATokenCarriesTheAccountsLinkedToThePerson, end to end: a client that
// asked for `identities` is told every account at a provider linked to the
// person, as `<provider>:<subject>` -- the ones an administrator linked ahead
// and nobody has signed in with included, since the claim is roster's word
// that they are this person's, and that word was given when they were linked.
func TestATokenCarriesTheAccountsLinkedToThePerson(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	b := d.browser(t)
	ctx := t.Context()

	erin := rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build()
	for _, v := range []struct{ provider, subject string }{
		{"github", "10667035"},
		{"google", "117205943728836512345"},
	} {
		_, err := d.s.Ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
			Holder: erin, Provider: v.provider, Subject: v.subject,
		}.Build())
		x.NoError(err)
	}

	// By password, so that neither account is the one this sign-in came through.
	d.hydra.raiseWith("c1", "contoso-web", "openid", "identities")
	res, err := b.Get(d.app.URL + "/login?login_challenge=c1")
	x.NoError(err)
	res.Body.Close()
	_, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code)

	res, err = b.Get(d.app.URL + "/consent?consent_challenge=c1")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)

	_, claims := d.hydra.told()
	x.Equal([]any{"github:10667035", "google:117205943728836512345"}, claims["identities"])
	x.NotContains(claims, "preferred_username", "a scope it did not ask for")
}

// TestASecondFlowCarriesTheClaimsToo: the browser Hydra remembers, and the
// tokens that were empty for it.
//
// The claims are read as the person, with the delegation this app's own session
// holds -- and that session was closed at the end of every flow, on the rule
// that a credential should not outlive its use. So the **second** product
// somebody opened, and the same one opened again, got a token carrying `sub`
// and nothing else. With `remember` set that is most of a deployment's tokens,
// and what it looks like from a page is an opaque identifier where a name
// should be, which is how it was reported.
//
// *Its use* is the claims, and a remembered browser comes back for them. So the
// session lasts as long as Hydra will skip the form, and no longer.
func TestASecondFlowCarriesTheClaimsToo(t *testing.T) {
	x := require.New(t)
	// `Remember` is the condition: it is what makes a second flow skip the form,
	// and what the session's own clock is now set from. A deployment that
	// remembers nothing has no second flow to hold anything for.
	d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = time.Hour })
	b := d.browser(t)

	d.hydra.raise("c1", "contoso-web")
	_, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code)

	res, err := b.Get(d.app.URL + "/consent?consent_challenge=c1")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)

	_, claims := d.hydra.told()
	x.Equal("erin", claims["preferred_username"])

	// A second flow for the same browser, with **no form**: another product, or
	// this one opened again. Hydra remembers the browser, so nothing signs in:
	// the login is skipped, and the consent hop is all there is.
	d.hydra.remembers("c2", "contoso-web", d.who["contoso"].String())

	res, err = b.Get(d.app.URL + "/login?login_challenge=c2")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode, "a browser this app still knows was asked again")

	res, err = b.Get(d.app.URL + "/consent?consent_challenge=c2")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)

	_, claims = d.hydra.told()
	x.Equal("erin", claims["preferred_username"], "a remembered browser got a token with no claims")
	x.Equal("Erin of contoso", claims["name"])
}

// TestTheSessionOutlastsWhatHydraRemembers is the clock that test above could
// not see.
//
// Its second flow comes straight after the first, and the session it reads was
// fifteen minutes long: the store was set to `remember`, and every session the
// front door mints carries its delegation's expiry instead, which nothing asked
// to be anything but roster's default. So from fifteen minutes after the form
// until Hydra forgot the browser, every flow it answered without a form found
// nobody here and handed back `sub` alone (#121).
//
// What the browser is handed is what says how long it is, so that is what this
// reads: past Hydra's clock, which starts after this cookie is set, and not by
// much.
func TestTheSessionOutlastsWhatHydraRemembers(t *testing.T) {
	cookie := func(t *testing.T, d *deployment) *http.Cookie {
		t.Helper()
		x := require.New(t)
		d.hydra.raise("c1", "contoso-web")

		body, err := json.Marshal(map[string]string{"alias": "erin", "password": password})
		x.NoError(err)
		res, err := d.browser(t).Post(d.app.URL+"/session?login_challenge=c1", "application/json", strings.NewReader(string(body)))
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusNoContent, res.StatusCode)

		cs := res.Cookies()
		x.Len(cs, 1)

		return cs[0]
	}

	t.Run("as long as hydra remembers the browser, and then some", func(t *testing.T) {
		x := require.New(t)
		const remember = 8 * time.Hour
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = remember })

		c := cookie(t, d)
		x.True(c.Expires.After(time.Now().Add(remember)),
			"the session ends at %s, before hydra stops skipping the form, and every flow after that gets sub alone", c.Expires)
		x.WithinDuration(time.Now().Add(remember), c.Expires, 2*time.Minute)
	})

	// The other way into this app, whose session is minted from a provider's
	// claim rather than a form -- and asks roster for its delegation on a road
	// of its own.
	t.Run("and the same through a provider", func(t *testing.T) {
		x := require.New(t)
		const remember = 8 * time.Hour
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = remember })
		p := idptest.New(t, "login-app")
		d.connect(t, p, "entra")
		p.Subject = "erin-at-entra"
		_, err := d.s.Ungated.Identity().Add(t.Context(), rstr.IdentityAddRequest_builder{
			Holder:   rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			Provider: "entra",
			Subject:  "erin-at-entra",
		}.Build())
		x.NoError(err)
		d.hydra.raise("c1", "contoso-web")

		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)

		cs := res.Cookies()
		i := slices.IndexFunc(cs, func(c *http.Cookie) bool { return c.Name == authsession.InsecureCookie })
		x.GreaterOrEqual(i, 0, "the callback minted no session")
		x.True(cs[i].Expires.After(time.Now().Add(remember)),
			"a provider's session ends at %s, before hydra stops skipping the form", cs[i].Expires)
	})

	// And remembering nothing is roster's minutes: every flow draws the form,
	// so the session is only ever read by the consent hop straight after it.
	t.Run("minutes, when hydra remembers nothing", func(t *testing.T) {
		x := require.New(t)
		d := serve(t)

		c := cookie(t, d)
		x.WithinDuration(time.Now().Add(keys.DelegateFor), c.Expires, time.Minute)
	})
}

// TestAFlowReachesOnlyItsOwnOperator, which is what one instance fronting
// several of them has to be held to.
//
// Both tenants have an `erin` and both have the same password, because people
// reuse them. What must not follow is that the flow raised for contoso's client
// signs in fabrikam's person, or the other way round.
func TestAFlowReachesOnlyItsOwnOperator(t *testing.T) {
	x := require.New(t)
	d := serve(t)

	for _, tt := range []struct{ client, alias string }{
		{"contoso-web", "contoso"},
		{"fabrikam-web", "fabrikam"},
	} {
		t.Run(tt.client, func(t *testing.T) {
			x := require.New(t)
			b := d.browser(t)
			d.hydra.raise(tt.client, tt.client)

			res, err := b.Get(d.app.URL + "/login?login_challenge=" + tt.client)
			x.NoError(err)
			defer res.Body.Close()
			x.Equal(http.StatusOK, res.StatusCode)

			_, code := d.signIn(t, b, tt.client, "erin", password)
			x.Equal(http.StatusOK, code)

			subject, _ := d.hydra.told()
			x.Equal(d.who[tt.alias].String(), subject,
				"a flow for %s signed in somebody else", tt.alias)
		})
	}

	// And a challenge for a client no tenant holds is nobody's flow. It is
	// the deployment's mistake rather than the browser's, and the browser is
	// told so and nothing else.
	b := d.browser(t)
	d.hydra.raise("stray", "nobody-web")
	res, err := b.Get(d.app.URL + "/login?login_challenge=stray")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusBadGateway, res.StatusCode)
}

// TestASecondClientIsTheSameOperator, which is what a tenant with two
// products has.
//
// One sign-in and two relying parties is the case Hydra is for at all, so a
// Login App that could only hold one client per customer would answer half of
// what it exists to answer.
func TestASecondClientIsTheSameOperator(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	b := d.browser(t)

	d.hydra.raise("m1", "contoso-mobile")

	res, err := b.Get(d.app.URL + "/login?login_challenge=m1")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	_, code := d.signIn(t, b, "m1", "erin", password)
	x.Equal(http.StatusOK, code)

	subject, _ := d.hydra.told()
	x.Equal(d.who["contoso"].String(), subject)
}

// TestTheConsentScreenIsDrawnWhenTheDeploymentAsksForOne is the other half of
// the decision `skip` makes silently today.
//
// Under `skip` the consent hop is a redirect and nothing is drawn, which is
// right for the clients this app can have -- every one of them was registered
// by this deployment for one of its own tenants. Under `ask` it is a screen,
// and nothing is granted until somebody says so.
func TestTheConsentScreenIsDrawnWhenTheDeploymentAsksForOne(t *testing.T) {
	consent := func(t *testing.T, d *deployment, b *http.Client, challenge string) *http.Response {
		t.Helper()
		res, err := b.Get(d.app.URL + "/consent?consent_challenge=" + challenge)
		require.NoError(t, err)

		return res
	}

	t.Run("skip draws nothing and grants", func(t *testing.T) {
		x := require.New(t)
		d := serve(t)
		b := d.browser(t)
		d.hydra.raise("c1", "contoso-web")

		_, code := d.signIn(t, b, "c1", "erin", password)
		x.Equal(http.StatusOK, code)

		res := consent(t, d, b, "c1")
		defer res.Body.Close()
		x.Equal(http.StatusSeeOther, res.StatusCode)

		_, claims := d.hydra.told()
		x.Equal("erin", claims["preferred_username"])
	})

	t.Run("ask draws a screen and grants nothing yet", func(t *testing.T) {
		x := require.New(t)
		d := serveWith(t, login.Ask)
		b := d.browser(t)
		d.hydra.raise("c2", "contoso-web")

		_, code := d.signIn(t, b, "c2", "erin", password)
		x.Equal(http.StatusOK, code)

		res := consent(t, d, b, "c2")
		res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode, "a screen was asked for and a redirect came back")

		// What the screen says is what `/flow` answers: the page is one
		// document for both screens and reads which it is from its own URL, so
		// this is where *which app is asking* is decided.
		res, err := b.Get(d.app.URL + "/flow?consent_challenge=c2")
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)

		var asking struct {
			Brand  string   `json:"brand"`
			Client string   `json:"client"`
			Scope  []string `json:"scope"`
		}
		x.NoError(json.NewDecoder(res.Body).Decode(&asking))
		x.Equal("contoso-web", asking.Client, "the screen has nothing to say which app is asking")
		x.Contains(asking.Scope, "profile", "the screen has nothing to say what it is asking for")
		x.NotEmpty(asking.Brand, "the screen has nothing to call the tenant")

		// **Nothing granted.** A screen that has been drawn and not answered
		// must leave the flow where it was, or the screen is decoration.
		_, claims := d.hydra.told()
		x.Nil(claims)
	})

	t.Run("and grants on a yes", func(t *testing.T) {
		x := require.New(t)
		d := serveWith(t, login.Ask)
		b := d.browser(t)
		d.hydra.raise("c3", "contoso-web")

		_, code := d.signIn(t, b, "c3", "erin", password)
		x.Equal(http.StatusOK, code)

		res := consent(t, d, b, "c3")
		res.Body.Close()

		// Answered to the page, which goes where it says
		// (`TestAConsentIsAnsweredWhereThePageCanFollowIt`).
		res, err := b.PostForm(d.app.URL+"/consent", url.Values{
			"consent_challenge": {"c3"}, "allow": {"1"},
		})
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)

		_, claims := d.hydra.told()
		x.Equal("erin", claims["preferred_username"])
	})

	t.Run("and rejects on a no", func(t *testing.T) {
		x := require.New(t)
		d := serveWith(t, login.Ask)
		b := d.browser(t)
		d.hydra.raise("c4", "contoso-web")

		_, code := d.signIn(t, b, "c4", "erin", password)
		x.Equal(http.StatusOK, code)

		res := consent(t, d, b, "c4")
		res.Body.Close()

		res, err := b.PostForm(d.app.URL+"/consent", url.Values{"consent_challenge": {"c4"}})
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)

		_, rejected := d.hydra.said()
		x.True(rejected, "a no granted anyway")

		_, claims := d.hydra.told()
		x.Nil(claims)
	})
}

// TestSigningSomebodyOutEverywhereReachesHydra is the hole this closes, and it
// is a quiet one: without it an tenant signs somebody out, roster's own
// credentials stop working, and Hydra goes on remembering them -- so the next
// product they open gets a fresh token with no form in between.
//
// And it was quiet twice. Forgetting the browser left every client's grant, so
// a product holding a refresh token went on refreshing for somebody signed out
// everywhere; the grants go too now, every client's (`revokeSessions`).
//
// roster does not know Hydra exists and this test does not change that. What it
// watches is `SyncService`, which says what has stopped being good about
// somebody in roster's own vocabulary; turning that into a `DELETE` is the
// Login App's, because the Login App is what knows about Hydra.
func TestSigningSomebodyOutEverywhereReachesHydra(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	ctx := t.Context()

	go func() { _ = d.a.Watch(ctx) }()

	// A moment for the streams to be open, or the event is one nothing was
	// listening for -- which is what this stream promises and does not replay.
	erin := d.who["contoso"]
	x.Eventually(func() bool {
		_, err := rstr.NewHolderServiceClient(d.conn).Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{
			Ref: rstr.HolderRef_builder{Id: erin.Bytes()}.Build(),
		}.Build())
		x.NoError(err)

		return slices.Contains(d.hydra.forgot(), erin.String())
	}, 10*time.Second, 100*time.Millisecond, "hydra was never told to forget her")
	x.Eventually(func() bool {
		return slices.Contains(d.hydra.ungrants(), erin.String())
	}, 10*time.Second, 20*time.Millisecond, "her grants outlived the sign-out: a refresh token goes on refreshing")

	// And nobody else. A stream narrowed by the wall hears one tenant per key,
	// and an event about contoso's erin must not reach fabrikam's.
	for _, s := range append(d.hydra.forgot(), d.hydra.ungrants()...) {
		x.NotEqual(d.who["fabrikam"].String(), s, "an event about contoso reached fabrikam")
	}
}

// TestATenantClosingReachesHydraForEverybodyInIt: a tenant closing (#98) is
// heard on each of its people, with the tenant's moment on the event, and that
// is a fourth way to have stopped being good -- so Hydra forgets every one of
// them, and nobody of another tenant.
func TestATenantClosingReachesHydraForEverybodyInIt(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	ctx := t.Context()

	go func() { _ = d.a.Watch(ctx) }()

	erin := d.who["contoso"]
	x.Eventually(func() bool {
		_, err := rstr.NewHolderServiceClient(d.conn).Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{
			Ref: rstr.HolderRef_builder{Id: erin.Bytes()}.Build(),
		}.Build())
		x.NoError(err)

		return d.hydra.times(erin.String()) > 0
	}, 10*time.Second, 100*time.Millisecond, "the stream never opened")

	// Somebody else of contoso, to flush the stream with: events arrive in
	// order on one stream, so once the marker has been acted on, every poke
	// about erin queued before it has been too -- and what moves her count
	// after this is the closing and nothing else.
	marker := addPerson(t, ctx, d, "marker")
	_, err := rstr.NewHolderServiceClient(d.conn).Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{
		Ref: rstr.HolderRef_builder{Id: marker.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	x.Eventually(func() bool { return d.hydra.times(marker.String()) > 0 },
		10*time.Second, 20*time.Millisecond, "the stream stopped carrying anything")
	was := d.hydra.times(erin.String())

	_, err = rstr.NewTenantServiceClient(d.conn).Close(d.ops, rstr.TenantCloseRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
	}.Build())
	x.NoError(err)

	x.Eventually(func() bool { return d.hydra.times(erin.String()) > was },
		10*time.Second, 20*time.Millisecond, "her tenant closed and hydra went on remembering her")
	for _, s := range append(d.hydra.forgot(), d.hydra.ungrants()...) {
		x.NotEqual(d.who["fabrikam"].String(), s, "a tenant closing reached somebody of another")
	}
}

// TestSomebodyBackInGoodStandingIsNotSignedOutAgain, which is what the stream
// carrying **state and not a delta** costs an app that does not think about it.
//
// `date_invalidated` is monotonic and never cleared, so every later event about
// somebody carries it still set. An app that revoked on "is it set" would sign
// somebody out the moment after they signed back in -- once per event, forever.
func TestSomebodyBackInGoodStandingIsNotSignedOutAgain(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	ctx := t.Context()

	go func() { _ = d.a.Watch(ctx) }()

	h := rstr.NewHolderServiceClient(d.conn)
	erin := d.who["contoso"]
	ref := rstr.HolderRef_builder{Id: erin.Bytes()}.Build()

	// Somebody else in the same tenant, to mark the stream with. Events arrive
	// in order on one stream, so once a mark has been acted on everything sent
	// before it has been too -- which is the difference between waiting for a
	// fact and sleeping for a guess. The first version of this test slept, and
	// was flaky on a loaded runner and nowhere else.
	other := addPerson(t, ctx, d, "marker")
	marks := 0
	mark := func() {
		t.Helper()
		_, err := h.Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{
			Ref: rstr.HolderRef_builder{Id: other.Bytes()}.Build(),
		}.Build())
		x.NoError(err)
		marks++
		x.Eventually(func() bool { return d.hydra.times(other.String()) >= marks },
			10*time.Second, 20*time.Millisecond, "the stream stopped carrying anything")
	}

	// The stream replays nothing, so an event sent before it was listening is
	// an event nobody hears. Poked until one lands, which is also what says the
	// watcher is up.
	x.Eventually(func() bool {
		_, err := h.Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{Ref: ref}.Build())
		x.NoError(err)

		return d.hydra.times(erin.String()) > 0
	}, 10*time.Second, 100*time.Millisecond, "hydra was never told to forget her")

	mark()
	was := d.hydra.times(erin.String())

	// A suspension is its own reason to forget her, and the count moves once.
	_, err := h.Disable(d.ops, rstr.HolderDisableRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	mark()
	after := d.hydra.times(erin.String())
	x.Greater(after, was, "a suspension did not reach hydra")

	// And back in good standing, which is **not** a third sign-out. The event
	// carries the same two timestamps as the one before it: still set, and not
	// newer than what was acted on.
	_, err = h.Enable(d.ops, rstr.HolderEnableRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	mark()
	x.Equal(after, d.hydra.times(erin.String()), "she was signed out again for coming back")
}

// TestWhatSomebodyMayCallIsNoSignOut: roster's stream also says when what
// somebody may call may have changed (`SYNC_REASON_REACH`), with their facts as
// they are -- none of them news. Read as if they were, the first such event
// about somebody this process had not heard of would have Hydra forget them
// for a sign-out it was not there to hear, once for every person a role edit
// reaches. So a role bound to somebody signed out everywhere before the stream
// opened reaches Hydra as nothing.
func TestWhatSomebodyMayCallIsNoSignOut(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	ctx := t.Context()

	go func() { _ = d.a.Watch(ctx) }()

	// Signed out everywhere before anything was listening, through the
	// server in this process -- which publishes nothing.
	quiet := addPerson(t, ctx, d, "quiet")
	_, err := d.s.Ungated.Holder().Invalidate(ctx, rstr.HolderInvalidateRequest_builder{
		Ref: rstr.HolderRef_builder{Id: quiet.Bytes()}.Build(),
	}.Build())
	x.NoError(err)

	h := rstr.NewHolderServiceClient(d.conn)
	other := addPerson(t, ctx, d, "marker")
	marks := 0
	mark := func() {
		t.Helper()
		_, err := h.Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{
			Ref: rstr.HolderRef_builder{Id: other.Bytes()}.Build(),
		}.Build())
		x.NoError(err)
		marks++
		x.Eventually(func() bool { return d.hydra.times(other.String()) >= marks },
			10*time.Second, 20*time.Millisecond, "the stream stopped carrying anything")
	}
	x.Eventually(func() bool {
		_, err := h.Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{
			Ref: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
		}.Build())
		x.NoError(err)

		return d.hydra.times(d.who["contoso"].String()) > 0
	}, 10*time.Second, 100*time.Millisecond, "the stream never opened")

	role, err := rstr.NewRoleServiceClient(d.conn).Add(d.ops, rstr.RoleAddRequest_builder{
		Tenant:  rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
		Alias:   "reader",
		Methods: []string{rstr.HolderService_Get_FullMethodName},
	}.Build())
	x.NoError(err)
	_, err = rstr.NewBindingServiceClient(d.conn).Add(d.ops, rstr.BindingAddRequest_builder{
		Role:   rstr.RoleRef_builder{Id: role.GetId()}.Build(),
		Holder: rstr.HolderRef_builder{Id: quiet.Bytes()}.Build(),
	}.Build())
	x.NoError(err)

	// Three, because an event after a write is not the stream having read
	// past it: what it took at once it reads in no order.
	for range 3 {
		mark()
	}
	x.Zero(d.hydra.times(quiet.String()), "hydra was told to forget somebody for a role")
}

// addPerson puts somebody in contoso, for a test that needs a second one.
func addPerson(t *testing.T, ctx context.Context, d *deployment, alias string) pdid.Id {
	t.Helper()

	tn, err := d.s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref:    rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
		Select: rstr.HolderSelect_builder{Tenant: rstr.TenantSelect_builder{}.Build()}.Build(),
	}.Build())
	require.NoError(t, err)

	v, err := d.s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: tn.GetTenant().GetId()}.Build(), Alias: alias,
	}.Build())
	require.NoError(t, err)

	id, err := pdid.From(v.GetId())
	require.NoError(t, err)

	return id
}

// enrolTotp gives somebody an authenticator and proves it once, which is what
// makes it count: roster writes the row with its step at zero and does not
// offer a factor at a sign-in until one `Verify` has passed.
func (d *deployment) enrolTotp(t *testing.T, ctx context.Context, who pdid.Id) []byte {
	t.Helper()
	x := require.New(t)

	res, err := d.s.Ungated.Credential().Enrol(ctx, rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build(),
		Kind:   vouch.KindTotp,
	}.Build())
	x.NoError(err)

	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(res.GetSeed())
	x.NoError(err)

	// The **previous** step, which roster takes inside its skew window. The
	// current one would be spent by this call, and a spent step does not work
	// twice -- so a sign-in a moment later, with the app showing the same six
	// digits, would be refused for the right reason at the wrong time.
	got, err := rstr.NewVouchServiceClient(d.conn).Verify(d.ops, rstr.VouchVerifyRequest_builder{
		Who:    rstr.VouchWho_builder{Id: who.Bytes()}.Build(),
		Kind:   vouch.KindTotp,
		Secret: []byte(vouchtest.CodeBefore(seed)),
	}.Build())
	x.NoError(err)

	// `satisfied` and not `ok`: `ok` is *this sign-in is finished*, and one
	// factor of two never is. What says the code was right -- which is the
	// whole of what confirming a factor asks -- is that its kind is in there.
	x.Contains(got.GetSatisfied(), vouch.KindTotp, "the factor that was just enrolled did not verify")

	return seed
}

// post is one call in a flow, with the browser's cookie and the challenge.
func (d *deployment) post(t *testing.T, b *http.Client, path, challenge string, body any) *http.Response {
	t.Helper()
	x := require.New(t)

	at := d.app.URL + path + "?login_challenge=" + url.QueryEscape(challenge)
	if body == nil {
		res, err := b.Post(at, "", nil)
		x.NoError(err)

		return res
	}

	v, err := json.Marshal(body)
	x.NoError(err)
	res, err := b.Post(at, "application/json", strings.NewReader(string(v)))
	x.NoError(err)

	return res
}

// TestASecondFactorIsAskedForAndTheFlowWaitsForIt.
//
// The half-signed-in state is `frontdoor`'s and roster's between them -- a
// continuation held beside a session with an empty grant -- and what this adds
// is the one thing neither of them can decide: that **Hydra is not told
// anybody** until it is finished. A Login App that accepted after the first
// form would hand a product a token for somebody who proved half of what the
// deployment asked for, which is worse than having no second factor at all,
// because the tenant believes they have one.
func TestASecondFactorIsAskedForAndTheFlowWaitsForIt(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	b := d.browser(t)
	ctx := t.Context()

	erin := d.who["contoso"]
	seed := d.enrolTotp(t, ctx, erin)
	d.hydra.raise("f1", "contoso-web")

	res, err := b.Get(d.app.URL + "/login?login_challenge=f1")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	// The password alone, which is now half of it. Not a refusal and not a
	// sign-in: a third answer, and what it carries is what the page needs to
	// draw the second form.
	res = d.post(t, b, "/session", "f1", map[string]string{"alias": "erin", "password": password})
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode, "a password alone finished a sign-in with a second factor on it")

	var half struct {
		Satisfied []string `json:"satisfied"`
		Available []string `json:"available"`
	}
	x.NoError(json.NewDecoder(res.Body).Decode(&half))
	x.Equal([]string{vouch.KindPassword}, half.Satisfied)
	x.Equal([]string{vouch.KindTotp}, half.Available, "the page has nothing to draw the second form from")

	// And Hydra is told nobody. This is the assertion the whole test is for.
	res = d.post(t, b, "/accept", "f1", nil)
	res.Body.Close()
	x.Equal(http.StatusUnauthorized, res.StatusCode, "a half-signed-in browser was accepted")

	subject, _ := d.hydra.told()
	x.Empty(subject, "hydra was told somebody who had not finished")

	// The code, from the app in front of them.
	res = d.post(t, b, "/session/continue", "f1", map[string]string{
		"kind":   vouch.KindTotp,
		"secret": vouch.CodeAt(seed, time.Now().Unix()/30),
	})
	res.Body.Close()
	x.Equal(http.StatusNoContent, res.StatusCode, "the code was refused")

	// And now, and only now.
	res = d.post(t, b, "/accept", "f1", nil)
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	subject, _ = d.hydra.told()
	x.Equal(erin.String(), subject)
}

// TestAWrongSecondFactorFinishesNothing, which is the other half of the
// sentence above: the flow does not merely wait, it refuses.
func TestAWrongSecondFactorFinishesNothing(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	b := d.browser(t)
	ctx := t.Context()

	d.enrolTotp(t, ctx, d.who["contoso"])
	d.hydra.raise("f2", "contoso-web")

	res, err := b.Get(d.app.URL + "/login?login_challenge=f2")
	x.NoError(err)
	res.Body.Close()

	res = d.post(t, b, "/session", "f2", map[string]string{"alias": "erin", "password": password})
	res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	res = d.post(t, b, "/session/continue", "f2", map[string]string{
		"kind": vouch.KindTotp, "secret": "000000",
	})
	res.Body.Close()
	x.Equal(http.StatusUnauthorized, res.StatusCode, "a wrong code finished a sign-in")

	res = d.post(t, b, "/accept", "f2", nil)
	res.Body.Close()
	x.Equal(http.StatusUnauthorized, res.StatusCode)

	subject, _ := d.hydra.told()
	x.Empty(subject, "hydra was told somebody who answered the second form wrong")
}

// The third challenge, and the one that was missing.
//
// A person who clicks *sign out* in a product ends that product's session, and
// the issuer was never asked -- so the next page starts a flow Hydra answers
// without a form and they land signed in. Nothing leaks and it is correct, and
// it is also the most convincing bug report a deployment can produce. It was
// this one's: two HAR files, both showing `login_verifier` coming straight back
// with no form drawn.
func TestSigningOutEndsWhatTheIssuerRemembers(t *testing.T) {
	x := require.New(t)
	d := serve(t)

	d.hydra.asked("l1", "contoso-web", true)

	res, err := d.browser(t).Get(d.app.URL + "/logout?logout_challenge=l1")
	x.NoError(err)
	defer res.Body.Close()

	x.Equal(http.StatusSeeOther, res.StatusCode)
	x.Equal("https://a-product.test/after-logout", res.Header.Get("location"))
	x.True(d.hydra.ended("l1"), "hydra was not told to end the session")
}

// TestALogoutNobodyProvedAnAppAskedForIsConfirmed: the case a confirmation
// screen exists for, and the case this app got wrong.
//
// `rp_initiated` reads like *did an app ask*, and what it reports is narrower:
// whether the request carried an `id_token_hint`. Hydra raises the challenge
// either way and asks this app about it -- `docker/flow.sh` walks both halves
// against whatever version is pinned, which is how this stays true across an
// upgrade. So the first cut of this refused with a 400,
// and a relying party that signed somebody out without sending the token back
// got a page saying `no` -- which is what a cluster reported.
//
// The screen is what the refusal was standing in for. A third party can send a
// browser here and what that gets them is a question; the person who did click
// sign out gets to answer it.
func TestALogoutNobodyProvedAnAppAskedForIsConfirmed(t *testing.T) {
	x := require.New(t)
	d := serve(t)

	d.hydra.asked("l1", "contoso-web", false)

	res, err := d.browser(t).Get(d.app.URL + "/logout?logout_challenge=l1")
	x.NoError(err)
	defer res.Body.Close()

	x.Equal(http.StatusOK, res.StatusCode, "a sign-out with no hint was not drawn")
	x.False(d.hydra.ended("l1"), "the session ended before anybody answered")

	// And what the page draws it from. There is no client on it: a logout that
	// named one is one Hydra marks `rp_initiated`, which this screen is never
	// drawn for.
	res, err = d.browser(t).Get(d.app.URL + "/flow?logout_challenge=l1")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	var flow struct {
		Logout bool   `json:"logout"`
		Brand  string `json:"brand"`
		Client string `json:"client"`
	}
	x.NoError(json.NewDecoder(res.Body).Decode(&flow))
	x.True(flow.Logout, "the page was not told which screen this is")
	x.Empty(flow.Client)
}

// TestTheConfirmedSignOutIsTheOneThatEnds: the yes, and the no.
func TestTheConfirmedSignOutIsTheOneThatEnds(t *testing.T) {
	x := require.New(t)

	t.Run("yes", func(t *testing.T) {
		x := require.New(t)
		d := serve(t)
		d.hydra.asked("l1", "contoso-web", false)

		res, err := d.browser(t).PostForm(d.app.URL+"/logout",
			url.Values{"logout_challenge": {"l1"}, "allow": {"1"}})
		x.NoError(err)
		defer res.Body.Close()

		x.Equal(http.StatusOK, res.StatusCode)
		x.True(d.hydra.ended("l1"), "somebody said yes and the session did not end")

		var v struct {
			SignedOut bool   `json:"signed_out"`
			To        string `json:"to"`
		}
		x.NoError(json.NewDecoder(res.Body).Decode(&v))
		x.True(v.SignedOut)
		x.Equal("https://a-product.test/after-logout", v.To)
	})

	t.Run("no", func(t *testing.T) {
		x := require.New(t)
		d := serve(t)
		d.hydra.asked("l1", "contoso-web", false)

		res, err := d.browser(t).PostForm(d.app.URL+"/logout", url.Values{"logout_challenge": {"l1"}})
		x.NoError(err)
		defer res.Body.Close()

		x.Equal(http.StatusOK, res.StatusCode)
		x.False(d.hydra.ended("l1"), "somebody said no and was signed out anyway")
		x.True(d.hydra.refused("l1"), "hydra was left holding a challenge nobody answered")
	})

	_ = x
}

// TestTheAnswerIsForTheScreenThatWasDrawn: posting the challenge of a logout an
// app **did** start is refused.
//
// Not a formality. That flow is the one this app answers without drawing
// anything, and an endpoint that took either kind would be a way to reach the
// accept without the browser ever having been asked -- so the confirmation
// would be a screen rather than a rule. It is asked at Hydra again for the same
// reason every other hop is: what a request may do is looked up, never read off
// the form.
func TestTheAnswerIsForTheScreenThatWasDrawn(t *testing.T) {
	x := require.New(t)
	d := serve(t)

	d.hydra.asked("l1", "contoso-web", true)

	res, err := d.browser(t).PostForm(d.app.URL+"/logout",
		url.Values{"logout_challenge": {"l1"}, "allow": {"1"}})
	x.NoError(err)
	defer res.Body.Close()

	x.Equal(http.StatusBadRequest, res.StatusCode)
	x.False(d.hydra.ended("l1"))
}

// TestALogoutChallengeIsAskedAbout: the same rule every other hop keeps -- what
// a request may do is decided by looking it up at Hydra, not by reading it.
func TestALogoutChallengeIsAskedAbout(t *testing.T) {
	x := require.New(t)
	d := serve(t)

	res, err := d.browser(t).Get(d.app.URL + "/logout?logout_challenge=never-raised")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusBadGateway, res.StatusCode)

	res, err = d.browser(t).Get(d.app.URL + "/logout")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusBadGateway, res.StatusCode)
}

// A device with no browser, and the fourth screen.
//
// #14's other half, and it is worth saying which one this is because the two are
// easy to confuse: `account/device.go` is how a **terminal** gets a roster
// credential, and this is how a **device** gets an OAuth token out of this
// deployment's issuer. `login/device.go`'s head is the whole argument.
//
// What these two tests pin is the only surface roster adds: a screen that asks
// nobody anything, and an answer that tells *Hydra refused what you typed* apart
// from *Hydra did not answer*. Everything else in the flow is Hydra's -- the code,
// its alphabet, its window, the `slow_down` -- and `docker/device.sh` walks it
// against the real one.

// TestADeviceChallengeIsAnsweredWithWhereToGoNext: the screen, and the code.
func TestADeviceChallengeIsAnsweredWithWhereToGoNext(t *testing.T) {
	x := require.New(t)
	d := serve(t)

	d.hydra.printed("d1", "WDJB-MJHT")

	// The screen is drawn for a challenge and for nothing else. Nothing is read
	// from Hydra first, because there is nothing to read -- so what this asserts
	// is that the page is served, not that a lookup happened.
	res, err := d.browser(t).Get(d.app.URL + "/device?device_challenge=d1")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode, "the device screen was not drawn")

	// And no `/flow` was needed to draw it, which is the one way this screen is
	// unlike every other: a device challenge has no client to name and no brand,
	// because Hydra offers no way to ask about one.
	_, asked := d.hydra.sent("d1")
	x.False(asked, "the screen reached Hydra before anybody typed anything")

	// The answer: the code goes to Hydra as typed, and where Hydra says to go is
	// handed back for the browser to follow.
	res, err = d.browser(t).PostForm(d.app.URL+"/device",
		url.Values{"device_challenge": {"d1"}, "user_code": {"WDJB-MJHT"}})
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	var v struct {
		To string `json:"to"`
	}
	x.NoError(json.NewDecoder(res.Body).Decode(&v))
	x.Equal("https://issuer.test/oauth2/device/verify?login_challenge=d1", v.To,
		"the browser was not sent back into the ordinary flow")

	got, _ := d.hydra.sent("d1")
	x.Equal("WDJB-MJHT", got)
}

// TestEveryWrongDeviceCodeIsOneAnswer, and the one wrong thing that is not a code.
//
// A code never issued, one already spent and one that expired are one answer from
// Hydra and one answer from here, for `Vouch.Redeem`'s reason said about somebody
// else's store: a screen that told them apart would answer *is this code real* to
// whoever is typing, which is what RFC 8628 §5.1 is about.
//
// The subtest that matters most is the last one. Hydra being **unreachable** is
// not somebody mistyping, and answering it as a 400 would send a person back to
// retype a code that was correct -- so `login/hydra.go` carries the status on the
// error and this is the one endpoint that reads it.
func TestEveryWrongDeviceCodeIsOneAnswer(t *testing.T) {
	post := func(t *testing.T, d *deployment, code string) *http.Response {
		t.Helper()

		res, err := d.browser(t).PostForm(d.app.URL+"/device",
			url.Values{"device_challenge": {"d1"}, "user_code": {code}})
		require.NoError(t, err)
		t.Cleanup(func() { res.Body.Close() })

		return res
	}

	t.Run("a code hydra never issued", func(t *testing.T) {
		d := serve(t)
		d.hydra.printed("d1", "WDJB-MJHT")

		require.Equal(t, http.StatusBadRequest, post(t, d, "BCDF-GHJK").StatusCode)
	})

	t.Run("a challenge hydra never raised", func(t *testing.T) {
		d := serve(t)

		require.Equal(t, http.StatusBadRequest, post(t, d, "WDJB-MJHT").StatusCode)
	})

	t.Run("nothing typed at all", func(t *testing.T) {
		// Refused here rather than at Hydra: an empty code is not a guess, and
		// there is nothing to learn from being told so.
		d := serve(t)
		d.hydra.printed("d1", "WDJB-MJHT")

		res := post(t, d, "")
		require.Equal(t, http.StatusBadRequest, res.StatusCode)

		_, asked := d.hydra.sent("d1")
		require.False(t, asked, "an empty code was sent to hydra")
	})

	t.Run("whitespace around a right one is still right", func(t *testing.T) {
		// The one thing this app does to a code, and the reason it does no more:
		// what a code may be spelled with is Hydra's setting, so trimming is
		// safe and lowering or dropping dashes would be guessing at somebody
		// else's alphabet.
		d := serve(t)
		d.hydra.printed("d1", "WDJB-MJHT")

		require.Equal(t, http.StatusOK, post(t, d, "  WDJB-MJHT\n").StatusCode)
	})

	t.Run("a screen with no challenge on it", func(t *testing.T) {
		x := require.New(t)
		d := serve(t)

		res, err := d.browser(t).Get(d.app.URL + "/device")
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusBadGateway, res.StatusCode,
			"a browser that did not come from hydra was given a form")
	})

	t.Run("and hydra not answering is not somebody mistyping", func(t *testing.T) {
		x := require.New(t)
		d := serve(t)
		d.hydra.printed("d1", "WDJB-MJHT")

		// Hydra gone, which is the deployment being broken rather than the code
		// being wrong. 502, because the person is not the one who can fix it.
		d.hydra.Close()

		res := post(t, d, "WDJB-MJHT")
		x.Equal(http.StatusBadGateway, res.StatusCode)
	})
}

// TestATokenIsOnlyForTheAudiencesItsClientIsRegisteredFor is consent for an
// access token, which names the APIs it is for.
//
// Hydra checks a requested audience against the client's registration as a
// URL -- scheme, host, a path prefix -- and a URN is a scheme and nothing else:
// a client registered for `urn:example:api:loft` was issued tokens for
// `urn:example:api:levyan` too, and for one that names nothing. So the app
// compares them as strings, and refuses the rest.
func TestATokenIsOnlyForTheAudiencesItsClientIsRegisteredFor(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	b := d.browser(t)

	d.hydra.mu.Lock()
	d.hydra.registered["contoso-web"] = []string{"urn:example:api:loft"}
	d.hydra.audience["c1"] = []string{"urn:example:api:loft"}
	d.hydra.audience["c2"] = []string{"urn:example:api:levyan"}
	d.hydra.mu.Unlock()

	d.hydra.raise("c1", "contoso-web")
	_, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code)
	res, err := b.Get(d.app.URL + "/consent?consent_challenge=c1")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)

	d.hydra.mu.Lock()
	granted, refused := d.hydra.granted, d.hydra.rejected
	d.hydra.mu.Unlock()
	x.False(refused)
	x.Equal([]string{"urn:example:api:loft"}, granted)

	// Another API's, which Hydra let through because a URN matches any URN.
	d.hydra.raise("c2", "contoso-web")
	_, code = d.signIn(t, b, "c2", "erin", password)
	x.Equal(http.StatusOK, code)
	res, err = b.Get(d.app.URL + "/consent?consent_challenge=c2")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)

	d.hydra.mu.Lock()
	defer d.hydra.mu.Unlock()
	x.True(d.hydra.rejected, "a token was granted for an audience the client is not registered for")
	x.Equal("invalid_target", d.hydra.refusal)
}
