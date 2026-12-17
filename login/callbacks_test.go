package login_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
)

// patch is `PATCH /admin/clients/{id}` as Hydra answers it, measured against
// one: an `add` at a list's `/-` appends, to a list that is there, null or
// absent alike, and the same URL twice is listed twice; a `test` is answered
// 500, which Hydra does not support; a sign-out's URL at the scheme, host and
// port of no redirect, or a redirect with a fragment, is answered 400 and
// writes nothing; and a client it does not hold is a 404.
//
// `meddle`, where a test sets it, is another writer whose whole document
// lands just after this patch: it is handed the client as it was before the
// patch, and what it answers is what the issuer holds -- the lost write that
// Hydra, with no compare-and-set, allows.
func (h *hydra) patch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var ops []struct {
		Op    string          `json:"op"`
		Path  string          `json:"path"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&ops); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.down {
		http.Error(w, `{"error":"unavailable"}`, http.StatusServiceUnavailable)

		return
	}
	doc, ok := h.docs[id]
	if !ok {
		http.Error(w, `{"error":"Unable to locate the resource"}`, http.StatusNotFound)

		return
	}

	// On a copy, so that a patch refused leaves the document as it was.
	next := copied(doc)
	for _, op := range ops {
		key := strings.TrimPrefix(op.Path, "/")
		var v any
		_ = json.Unmarshal(op.Value, &v)
		switch op.Op {
		case "add":
			if k, end := strings.CutSuffix(key, "/-"); end {
				list, _ := next[k].([]any)
				next[k] = append(list, v)
			} else {
				next[key] = v
			}
		default:
			http.Error(w, `{"error":"error","error_description":"unsupported operation: `+op.Op+`"}`, http.StatusInternalServerError)

			return
		}
	}
	if why := unregistrable(next); why != "" {
		http.Error(w, `{"error":"invalid_request","error_description":"`+why+`"}`, http.StatusBadRequest)

		return
	}
	h.patched++
	if f := h.meddle; f != nil {
		h.meddle = nil
		next = f(copied(doc))
	}
	h.docs[id] = next
	writeJson(w, next)
}

// unregistrable is why Hydra would refuse a client as it is, of the two
// things a patch of callbacks can get wrong, or empty.
func unregistrable(doc map[string]any) string {
	origin := func(v any) string {
		s, _ := v.(string)
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}

		return u.Scheme + "://" + u.Hostname() + ":" + u.Port()
	}
	redirects, _ := doc["redirect_uris"].([]any)
	origins := map[string]bool{}
	for _, v := range redirects {
		if s, _ := v.(string); strings.Contains(s, "#") {
			return "redirect_uris must not contain fragments"
		}
		origins[origin(v)] = true
	}
	outs, _ := doc["post_logout_redirect_uris"].([]any)
	for _, v := range outs {
		if !origins[origin(v)] {
			return "post_logout_redirect_uris must match the scheme, host and port of a redirect_uri"
		}
	}

	return ""
}

// copied is a document copied whole, as JSON reads it back.
func copied(doc map[string]any) map[string]any {
	b, _ := json.Marshal(doc)
	v := map[string]any{}
	_ = json.Unmarshal(b, &v)

	return v
}

// holds is the issuer holding `id` whole, as `doc` says.
func (h *hydra) holds(id string, doc map[string]any) {
	b, _ := json.Marshal(doc)
	v := map[string]any{}
	_ = json.Unmarshal(b, &v)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.docs[id] = v
}

// held is the document the issuer holds of `id`, as JSON reads it back.
func (h *hydra) held(id string) map[string]any {
	h.mu.Lock()
	defer h.mu.Unlock()
	b, _ := json.Marshal(h.docs[id])
	v := map[string]any{}
	_ = json.Unmarshal(b, &v)

	return v
}

// lists is one list of a held client, as strings.
func (h *hydra) lists(id, key string) []string {
	var out []string
	vs, _ := h.held(id)[key].([]any)
	for _, v := range vs {
		s, _ := v.(string)
		out = append(out, s)
	}

	return out
}

// patches is how many patches the issuer took.
func (h *hydra) patches() int {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.patched
}

// reads is how many times a held client was read.
func (h *hydra) reads() int {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.read
}

// goDown is the issuer answering nothing about a client, or answering again.
func (h *hydra) goDown(down bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.down = down
}

// loft is one product served at a name per tenant, as the issuer holds it
// before anything here touched it.
func loft() map[string]any {
	return map[string]any{
		"client_id":                  "loft",
		"client_name":                "Loft",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"scope":                      "openid profile email",
		"token_endpoint_auth_method": "client_secret_basic",
		"redirect_uris":              []string{"https://loft.example/by-hand"},
		"post_logout_redirect_uris":  []string{"https://loft.example/"},
		"metadata":                   map[string]any{"owner": "loft"},
	}
}

// loftServed is `login.callbacks` for [loft], every period `mend`.
func loftServed(mend time.Duration) func(*login.Config) {
	return func(c *login.Config) {
		c.Callbacks = []login.Callback{{
			Client:      "loft",
			Names:       []string{"*.loft.test"},
			Redirects:   []string{"https://{name}/auth/callback"},
			AfterLogout: []string{"https://{name}/"},
		}}
		c.Mend = mend
	}
}

// callbacking is the app with its stream and its callbacks running until the
// test ends, once the stream is heard listening: erin invalidated until
// Hydra is told to forget her.
func callbacking(t *testing.T, d *deployment) {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{}, 2)
	go func() { _ = d.a.Watch(ctx); done <- struct{}{} }()
	go func() { _ = d.a.Callbacks(ctx); done <- struct{}{} }()
	t.Cleanup(func() { stop(); <-done; <-done })

	erin := d.who["contoso"]
	require.Eventually(t, func() bool {
		_, err := rstr.NewHolderServiceClient(d.conn).Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{
			Ref: rstr.HolderRef_builder{Id: erin.Bytes()}.Build(),
		}.Build())
		require.NoError(t, err)

		return slices.Contains(d.hydra.forgot(), erin.String())
	}, 10*time.Second, 100*time.Millisecond, "the stream never listened")
}

// named gives contoso a name, as a write the stream hears: through the
// deployment's own server, published as a call's writes are.
func (d *deployment) named(t *testing.T, name string) pdid.Id {
	t.Helper()
	ctx := t.Context()
	var id pdid.Id
	err := d.s.Watch.Transaction(ctx, rstr.HostService_Add_FullMethodName, func(ctx context.Context) error {
		v, err := d.s.Ungated.Host().Add(ctx, rstr.HostAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: d.tenant(t).Bytes()}.Build(),
			Name:   name,
		}.Build())
		if err != nil {
			return err
		}
		id, err = pdid.From(v.GetId())

		return err
	})
	require.NoError(t, err)

	return id
}

// unnamed lets go of a name, as a write the stream hears.
func (d *deployment) unnamed(t *testing.T, id pdid.Id) {
	t.Helper()
	err := d.s.Watch.Transaction(t.Context(), rstr.HostService_Erase_FullMethodName, func(ctx context.Context) error {
		_, err := d.s.Ungated.Host().Erase(ctx, rstr.HostRef_builder{Id: id.Bytes()}.Build())

		return err
	})
	require.NoError(t, err)
}

// TestATenantsNewNameIsACallbackOfTheClientsServedAtIt: a name written while
// the app runs is added to the registration of the client served at it, from
// the stream's event and not from a period -- both lists, at their end, and
// nothing else of the client changed. A name no entry covers is not added.
func TestATenantsNewNameIsACallbackOfTheClientsServedAtIt(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, loftServed(time.Hour))
	d.hydra.holds("loft", loft())
	callbacking(t, d)

	d.named(t, "acme.loft.test")
	x.Eventually(func() bool {
		return slices.Contains(d.hydra.lists("loft", "redirect_uris"), "https://acme.loft.test/auth/callback")
	}, 10*time.Second, 20*time.Millisecond, "a name written was not added from the event")

	want := loft()
	want["redirect_uris"] = []string{"https://loft.example/by-hand", "https://acme.loft.test/auth/callback"}
	want["post_logout_redirect_uris"] = []string{"https://loft.example/", "https://acme.loft.test/"}
	b, _ := json.Marshal(want)
	wanted := map[string]any{}
	x.NoError(json.Unmarshal(b, &wanted))
	x.Equal(wanted, d.hydra.held("loft"), "something of the client but its two lists changed, or they are not what was there and the name's")

	for _, u := range append(d.hydra.lists("loft", "redirect_uris"), d.hydra.lists("loft", "post_logout_redirect_uris")...) {
		x.NotContains(u, "app.test", "a name no entry covers was added")
	}
}

// TestARegistrationPutBackWithoutTheCallbacksIsMended: a deployment that
// declares its clients writes the whole document at a sync, without the
// callbacks; they are put back within the period, with no event.
func TestARegistrationPutBackWithoutTheCallbacksIsMended(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, loftServed(50*time.Millisecond))
	d.hydra.holds("loft", loft())
	d.named(t, "acme.loft.test")
	callbacking(t, d)

	x.Eventually(func() bool {
		return slices.Contains(d.hydra.lists("loft", "redirect_uris"), "https://acme.loft.test/auth/callback")
	}, 10*time.Second, 20*time.Millisecond, "a name there at start was not added")

	d.hydra.holds("loft", loft())
	x.Eventually(func() bool {
		return slices.Contains(d.hydra.lists("loft", "redirect_uris"), "https://acme.loft.test/auth/callback") &&
			slices.Contains(d.hydra.lists("loft", "post_logout_redirect_uris"), "https://acme.loft.test/")
	}, 10*time.Second, 20*time.Millisecond, "the registration put back was not mended")
}

// TestAPatchAnotherWriterOverwroteIsMadeAgainAndTheirsStands: another
// writer's whole document lands just after this app's patch, from a read
// before it, and the patch is lost -- the issuer has no compare-and-set. The
// client is read again and the patch made again, and what the other wrote
// stands beside it.
func TestAPatchAnotherWriterOverwroteIsMadeAgainAndTheirsStands(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, loftServed(50*time.Millisecond))
	d.hydra.holds("loft", loft())
	d.hydra.mu.Lock()
	d.hydra.meddle = func(doc map[string]any) map[string]any {
		list, _ := doc["redirect_uris"].([]any)
		doc["redirect_uris"] = append(list, "https://another.example/callback")

		return doc
	}
	d.hydra.mu.Unlock()
	d.named(t, "acme.loft.test")
	callbacking(t, d)

	x.Eventually(func() bool {
		return slices.Contains(d.hydra.lists("loft", "redirect_uris"), "https://acme.loft.test/auth/callback")
	}, 10*time.Second, 20*time.Millisecond, "a patch another writer overwrote was not made again")
	x.GreaterOrEqual(d.hydra.patches(), 2, "the patch was not lost, so this proved nothing")
	x.Contains(d.hydra.lists("loft", "redirect_uris"), "https://another.example/callback", "the other writer's entry was lost")
	x.Contains(d.hydra.lists("loft", "redirect_uris"), "https://loft.example/by-hand")
}

// TestAClientWithNoListsIsGivenThem: a client whose lists are null, or not
// there at all, is appended to as any other, and nothing else of it moves.
func TestAClientWithNoListsIsGivenThem(t *testing.T) {
	for what, edit := range map[string]func(map[string]any){
		"null":   func(v map[string]any) { v["redirect_uris"], v["post_logout_redirect_uris"] = nil, nil },
		"absent": func(v map[string]any) { delete(v, "redirect_uris"); delete(v, "post_logout_redirect_uris") },
	} {
		t.Run(what, func(t *testing.T) {
			x := require.New(t)
			d := serveAs(t, login.Skip, loftServed(time.Hour))
			doc := loft()
			edit(doc)
			d.hydra.holds("loft", doc)
			d.named(t, "acme.loft.test")
			callbacking(t, d)

			x.Eventually(func() bool {
				return slices.Contains(d.hydra.lists("loft", "post_logout_redirect_uris"), "https://acme.loft.test/")
			}, 10*time.Second, 20*time.Millisecond, "a client with its lists %s was not given them", what)
			want := copied(doc)
			want["redirect_uris"] = []any{"https://acme.loft.test/auth/callback"}
			want["post_logout_redirect_uris"] = []any{"https://acme.loft.test/"}
			x.Equal(want, d.hydra.held("loft"))
		})
	}
}

// TestNothingIsTakenAwayWhenANameGoes: a name let go of leaves its callbacks
// registered, through the event and through rounds of the period after it.
func TestNothingIsTakenAwayWhenANameGoes(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, loftServed(50*time.Millisecond))
	d.hydra.holds("loft", loft())
	id := d.named(t, "acme.loft.test")
	// And a name that stays, so that the client is still read each period.
	d.named(t, "beta.loft.test")
	callbacking(t, d)
	x.Eventually(func() bool {
		return slices.Contains(d.hydra.lists("loft", "redirect_uris"), "https://acme.loft.test/auth/callback")
	}, 10*time.Second, 20*time.Millisecond)

	d.unnamed(t, id)
	from := d.hydra.reads()
	x.Eventually(func() bool { return d.hydra.reads() >= from+5 }, 10*time.Second, 20*time.Millisecond, "the period stopped")
	x.Contains(d.hydra.lists("loft", "redirect_uris"), "https://acme.loft.test/auth/callback", "a callback was taken away")
	x.Contains(d.hydra.lists("loft", "post_logout_redirect_uris"), "https://acme.loft.test/", "a callback was taken away")
}

// TestAnIssuerThatIsDownIsTriedAgainAndASignInIsAnsweredMeanwhile: while the
// issuer answers nothing about a client, the callbacks wait and are tried
// again, and a sign-in is answered as ever; once it answers, they are added.
func TestAnIssuerThatIsDownIsTriedAgainAndASignInIsAnsweredMeanwhile(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, loftServed(time.Hour))
	d.hydra.holds("loft", loft())
	d.hydra.goDown(true)
	d.named(t, "acme.loft.test")
	callbacking(t, d)

	b := d.browser(t)
	d.hydra.raise("c1", "contoso-web")
	res, err := b.Get(d.app.URL + "/login?login_challenge=c1")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)
	to, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code, "a sign-in waited on the callbacks, or failed for them")
	x.Contains(to, "consent_challenge=c1")
	x.NotContains(d.hydra.lists("loft", "redirect_uris"), "https://acme.loft.test/auth/callback")

	d.hydra.goDown(false)
	x.Eventually(func() bool {
		return slices.Contains(d.hydra.lists("loft", "redirect_uris"), "https://acme.loft.test/auth/callback")
	}, 10*time.Second, 20*time.Millisecond, "the callbacks were not tried again once the issuer answered")
}
