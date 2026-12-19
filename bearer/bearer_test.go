package bearer_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

const (
	read  = "/loft.FileService/Read"
	write = "/loft.FileService/Write"
)

// newRoster is a roster with the app installed as one that checks keys is, and
// where it answers over HTTP.
func newRoster(t *testing.T, opts ...rostertest.Option) (*rostertest.External, string) {
	t.Helper()
	e := rostertest.NewExternal(t, append([]rostertest.Option{
		rostertest.App("loft"), rostertest.Allow(bearer.Methods...), rostertest.Serves("/loft.*/*"),
	}, opts...)...)

	return e, e.Connect(t)
}

func callers(t *testing.T, c bearer.Config) *bearer.Callers {
	t.Helper()
	v, err := bearer.New(c)
	require.NoError(t, err)

	return v
}

// clock is a clock a test turns.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.at
}

func (c *clock) turn(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// counted is a client that says how often each method was asked.
type counted struct {
	mu    sync.Mutex
	asked map[string]int
}

func (c *counted) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	if c.asked == nil {
		c.asked = map[string]int{}
	}
	c.asked[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]]++
	c.mu.Unlock()

	return http.DefaultTransport.RoundTrip(r)
}

func (c *counted) client() *http.Client { return &http.Client{Transport: c} }

func (c *counted) of(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.asked[method]
}

func end(t *testing.T, e *rostertest.External, credential string) {
	t.Helper()
	id, err := pdid.Parse(credential)
	require.NoError(t, err)
	_, err = e.Server.Ungated.ApiKey().Revoke(t.Context(), rstr.ApiKeyRevokeRequest_builder{
		Ref: rstr.ApiKeyRef_builder{Id: id.Bytes()}.Build(),
	}.Build())
	require.NoError(t, err)
}

// TestAnAppSaysWhereRosterIsAndWhoItIs: none of it has a default, and a key
// and a tenant that do not go together are refused before anybody is asked.
func TestAnAppSaysWhereRosterIsAndWhoItIs(t *testing.T) {
	const at = "http://127.0.0.1:8080"
	for _, tc := range []struct {
		name string
		c    bearer.Config
		says string
	}{
		{"nowhere", bearer.Config{Key: "rk_x", Tenant: "acme"}, "At"},
		{"a gRPC target", bearer.Config{At: "127.0.0.1:50051", Key: "rk_x", Tenant: "acme"}, "At"},
		{"no host", bearer.Config{At: "http:///x", Key: "rk_x", Tenant: "acme"}, "At"},
		{"no key", bearer.Config{At: at, Tenant: "acme"}, "Key"},
		{"a delegation", bearer.Config{At: at, Key: "rd_x", Tenant: "acme"}, "Key"},
		{"a deployment key narrowed to nobody", bearer.Config{At: at, Key: "rk_x"}, "Tenant"},
		{"a tenant's key and a tenant", bearer.Config{At: at, Key: "rt_x", Tenant: "acme"}, "Tenant"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := bearer.New(tc.c)
			require.ErrorContains(t, err, "bearer: "+tc.says+":")
		})
	}

	_, err := bearer.New(bearer.Config{At: at + "/", Key: "rk_x", Tenant: "acme"})
	require.NoError(t, err, "roster is not asked, so an app starts while it is down")
}

// TestAKeyMayDoWhatBothItAndItsPersonMay: whose a key is, and that what it may
// do is never what it says alone -- a key wider than its person, which is what
// a role taken away leaves, does no more than they may -- nor what they hold
// alone.
func TestAKeyMayDoWhatBothItAndItsPersonMay(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	both := e.Bind(t, e.Role(t, "editor", "/loft.FileService/*"), e.Kim, nil)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)

	for _, as := range []struct {
		name string
		c    bearer.Config
	}{
		{"a deployment key", bearer.Config{At: at, Key: e.Key, Tenant: "acme"}},
		{"a deployment key, and the tenant by its identifier", bearer.Config{At: at + "/", Key: e.Key, Tenant: e.Acme.String()}},
		{"the tenant's own key", bearer.Config{At: at, Key: e.TenantKey}},
	} {
		t.Run(as.name, func(t *testing.T) {
			x := require.New(t)
			v, err := callers(t, as.c).Key(ctx, e.KeyFor(t, e.Kim, read))
			x.NoError(err)
			x.Equal(e.Kim.String(), v.Holder)
			x.Equal(e.Acme.String(), v.Tenant)
			x.NotEmpty(v.Credential)
			x.True(v.Expires.IsZero())
			x.True(v.May(read))
			x.False(v.May(write), "they hold it, and the key does not name it")
			for _, m := range []string{"", "/loft.FileService", "/loft.Other/Read", "/roster.HolderService/Get"} {
				x.False(v.May(m), "%q", m)
			}
		})
	}

	wide := e.KeyFor(t, e.Kim, read, write)
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})
	v, err := c.Key(ctx, wide)
	x.NoError(err)
	x.True(v.May(write))

	_, err = e.Server.Ungated.Binding().Erase(ctx, both)
	x.NoError(err)
	c.Recheck(strings.ToUpper(e.Kim.String()))
	v, err = c.Key(ctx, wide)
	x.NoError(err)
	x.True(v.May(read))
	x.False(v.May(write), "the key still names it, and they hold it no more")

	x.False(bearer.Caller{}.May(read), "nobody")
	x.False(bearer.Caller{}.May(""), "nobody, and nothing")
}

// TestAGrantAtOneSiteIsNotEverywhere: an app that narrows by no site is not
// told of a role held at one, as `reach.Reach.Covers` is not.
func TestAGrantAtOneSiteIsNotEverywhere(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	site, err := e.Server.Ungated.Site().Add(ctx, rstr.SiteAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build(), Alias: "seoul",
	}.Build())
	x.NoError(err)
	e.Bind(t, e.Role(t, "local", read), e.Kim, rstr.SiteRef_builder{Id: site.GetId()}.Build())

	v, err := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"}).Subject(ctx, e.Kim.String(), time.Now())
	x.NoError(err)
	x.False(v.May(read))
}

// TestATokenThatIsNoneIsRefused: in one way, whatever is wrong with it, and
// what cannot be a person's key is asked of nobody.
func TestATokenThatIsNoneIsRefused(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	n := &counted{}
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Http: n.client()})
	refused := func(token, why string) {
		t.Helper()
		_, err := c.Key(ctx, token)
		x.ErrorIs(err, bearer.ErrRefused, why)
		x.NotErrorIs(err, bearer.ErrUnreachable, why)
		if strings.HasPrefix(token, "rt_") {
			x.NotContains(err.Error(), token, "a log reads this")
		}
	}

	for _, v := range []string{"", "rt", "Bearer rt_x", e.Key, "rd_x", "eyJhbGciOiJSUzI1NiJ9.e30.x", "a password"} {
		refused(v, "no person's key: "+v)
	}
	x.Zero(n.of("Introspect"), "a string that is another credential is handed to nobody")

	refused("rt_made-up", "never one")
	refused(e.TenantKey, "a key of roster's, which is for no app")

	key := e.KeyFor(t, e.Kim, read)
	v, err := c.Key(ctx, key)
	x.NoError(err)

	e.Suspend(t, e.Kim)
	c.Recheck(v.Holder)
	refused(key, "their person is suspended")
	e.Reinstate(t, e.Kim)
	c = callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})
	_, err = c.Key(ctx, key)
	x.NoError(err, "and let back")

	end(t, e, v.Credential)
	c.Recheck(v.Holder)
	refused(key, "ended")

	key = e.KeyFor(t, e.Kim, read)
	_, err = c.Key(ctx, key)
	x.NoError(err)
	e.Erase(t, e.Kim)
	c.Recheck(v.Holder)
	refused(key, "their person is erased")
}

// TestAKeyIsAnsweredToTheAppItIsForAlone: a second app of the tenant's is told
// what it is told of a string nobody made.
func TestAKeyIsAnsweredToTheAppItIsForAlone(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)

	// levyan, which may ask roster all that loft may, for itself.
	s, acme := e.Server.Ungated, rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build()
	h, err := s.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: acme, Alias: "levyan"}.Build())
	x.NoError(err)
	levyan := rstr.HolderRef_builder{Id: h.GetId()}.Build()
	r, err := s.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: acme, Alias: "levyan-app", Methods: bearer.Methods}.Build())
	x.NoError(err)
	_, err = s.Binding().Add(ctx, rstr.BindingAddRequest_builder{Role: rstr.RoleRef_builder{Id: r.GetId()}.Build(), Holder: levyan}.Build())
	x.NoError(err)
	own, err := s.ApiKey().Issue(ctx, rstr.ApiKeyIssueRequest_builder{Holder: levyan, Alias: "levyan", Methods: bearer.Methods}.Build())
	x.NoError(err)

	_, err = callers(t, bearer.Config{At: at, Key: own.GetToken()}).Key(ctx, key)
	x.ErrorIs(err, bearer.ErrRefused)
	_, err = callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"}).Key(ctx, key)
	x.NoError(err, "and loft is")
}

// TestAKeyIsGoodNoLaterThanItSays: what roster said is kept half a minute, and
// a key that ends within it ends when it said.
func TestAKeyIsGoodNoLaterThanItSays(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)

	k := &clock{at: time.Now()}
	ends := k.at.Add(bearer.Ttl / 2).Truncate(time.Millisecond)
	as, err := rostertest.Bearer(e.Admin)(ctx)
	x.NoError(err)
	made, err := rstr.NewApiKeyServiceClient(e.Dial(t)).Issue(as, rstr.ApiKeyIssueRequest_builder{
		Holder: rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build(), App: rstr.HolderRef_builder{Id: e.App.Bytes()}.Build(),
		Alias: "ci", Methods: []string{read}, DateExpired: timestamppb.New(ends), Scope: "share:0193",
	}.Build())
	x.NoError(err)

	n := &counted{}
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Http: n.client(), Now: k.Now})
	v, err := c.Key(ctx, made.GetToken())
	x.NoError(err)
	x.True(ends.Equal(v.Expires), "%s and %s", ends, v.Expires)
	x.Equal("share:0193", v.Scope, "the app's own word, as it gave it")

	k.turn(bearer.Ttl / 2)
	_, err = c.Key(ctx, made.GetToken())
	x.ErrorIs(err, bearer.ErrRefused)
	x.Equal(1, n.of("Introspect"), "roster was not asked to know it")
}

// TestARosterThatCannotBeAskedIsNoWordAboutTheToken: whatever is in the way --
// the app's key, its role, its address, a roster that is not there or says
// nothing -- nobody is let in, and nobody is told their token is bad.
func TestARosterThatCannotBeAskedIsNoWordAboutTheToken(t *testing.T) {
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)

	// An app whose role names all but `Introspect`, as one installed for
	// `/roster.*/*` does.
	less, lessAt := newRoster(t, rostertest.Allow(bearer.Methods[1:]...))
	less.Bind(t, less.Role(t, "reader", read), less.Kim, nil)
	lessKey := less.KeyFor(t, less.Kim, read)

	answers := func(status int, ct, body string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", ct)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	gone := httptest.NewServer(nil)
	gone.Close()

	// The key is good, and roster will not say what its person holds.
	half := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/Introspect") {
			_, _ = io.WriteString(w, `{"id":"AAAAAAAAAAAAAAAAAAAAAA==","grant":{"anyTenant":true,"anySet":true,"anyAction":true}}`)
			return
		}
		w.WriteHeader(403)
		_, _ = io.WriteString(w, `{"code":"permission_denied","message":"no role of yours allows that"}`)
	}))
	t.Cleanup(half.Close)

	held := make(chan struct{})
	silent := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-held }))
	t.Cleanup(silent.Close)
	t.Cleanup(func() { close(held) })
	bearer.Waiting(t, 500*time.Millisecond)

	for _, tc := range []struct {
		name  string
		c     bearer.Config
		token string
	}{
		{"the app's key is none", bearer.Config{At: at, Key: "rk_none", Tenant: "acme"}, key},
		{"a tenant that did not nominate it", bearer.Config{At: at, Key: e.Key, Tenant: "beta"}, key},
		{"a role without Introspect", bearer.Config{At: lessAt, Key: less.Key, Tenant: "acme"}, lessKey},
		{"a role without Reaches", bearer.Config{At: half.URL, Key: e.Key, Tenant: "acme"}, key},
		{"an address beside roster's", bearer.Config{At: at + "/api", Key: e.Key, Tenant: "acme"}, key},
		{"the gRPC listener", bearer.Config{At: "http://" + e.Addr, Key: e.Key, Tenant: "acme"}, key},
		{"nobody there", bearer.Config{At: gone.URL, Key: e.Key, Tenant: "acme"}, key},
		{"nothing said", bearer.Config{At: silent.URL, Key: e.Key, Tenant: "acme"}, key},
		{"a page", bearer.Config{At: answers(200, "text/html", "<!doctype html>"), Key: e.Key, Tenant: "acme"}, key},
		{"a page that is not found", bearer.Config{At: answers(404, "text/html", "not found"), Key: e.Key, Tenant: "acme"}, key},
		{"somebody else's JSON", bearer.Config{At: answers(404, "application/json", `{"error":"not_found"}`), Key: e.Key, Tenant: "acme"}, key},
		{"an answer about nobody", bearer.Config{At: answers(200, "application/json", `{}`), Key: e.Key, Tenant: "acme"}, key},
		{"a database that is down", bearer.Config{At: answers(500, "application/json", `{"code":"internal","message":"x"}`), Key: e.Key, Tenant: "acme"}, key},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			v, err := callers(t, tc.c).Key(ctx, tc.token)
			x.ErrorIs(err, bearer.ErrUnreachable)
			x.NotErrorIs(err, bearer.ErrRefused)
			x.False(v.May(read))
			x.NotContains(err.Error(), tc.token)
			x.NotContains(err.Error(), tc.c.Key)
		})
	}
}

// TestAClosedTenantIsNoWordAboutTheToken: roster refuses the app there as it
// refuses everybody of it, so nobody is let in, and a key that will work again
// when the tenant is opened is not called a bad one.
func TestAClosedTenantIsNoWordAboutTheToken(t *testing.T) {
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)
	e.Close(t, e.Acme)
	for name, c := range map[string]bearer.Config{
		"a deployment key":     {At: at, Key: e.Key, Tenant: "acme"},
		"the tenant's own key": {At: at, Key: e.TenantKey},
	} {
		c := callers(t, c)
		_, err := c.Key(ctx, key)
		require.ErrorIs(t, err, bearer.ErrUnreachable, name)
		_, err = c.Subject(ctx, e.Kim.String(), time.Now())
		require.ErrorIs(t, err, bearer.ErrUnreachable, name)
	}

	e.Reopen(t, e.Acme)
	_, err := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"}).Key(ctx, key)
	require.NoError(t, err)
}

// TestCallsAtOnceAreEachAnswered: an app serves many calls with one token, and
// drops what is kept while others ask.
func TestCallsAtOnceAreEachAnswered(t *testing.T) {
	// Not five seconds: a machine building three other things answers later.
	bearer.Waiting(t, time.Minute)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})

	errs := make(chan error, 128)
	var wg sync.WaitGroup
	for i := range 64 {
		wg.Go(func() {
			if i%8 == 0 {
				c.Recheck(e.Kim.String())
			}
			v, err := c.Key(ctx, key)
			if err == nil && !v.May(read) {
				err = errors.New("may not read")
			}
			errs <- err
			_, err = c.Subject(ctx, e.Kim.String(), time.Now())
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}

// TestAKeyNarrowedByWhatIsNotReadIsRefused: roster narrows no key to a tenant
// or a site today, and one that said so is not let do more than it says.
func TestAKeyNarrowedByWhatIsNotReadIsRefused(t *testing.T) {
	for _, not := range []string{"anyTenant", "anySet"} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			grant := strings.Replace(`{"anyTenant":true,"anySet":true,"anyAction":true}`, `"`+not+`":true`, `"`+not+`":false`, 1)
			fmt.Fprintf(w, `{"id":"AAAAAAAAAAAAAAAAAAAAAA==","grant":%s}`, grant)
		}))
		t.Cleanup(s.Close)
		_, err := callers(t, bearer.Config{At: s.URL, Key: "rk_x", Tenant: "acme"}).Key(t.Context(), "rt_x")
		require.ErrorIs(t, err, bearer.ErrRefused, not)
	}
}

// TestARedirectIsNotFollowed: a call carries the app's key and somebody's
// token, and a 307 asks for both to be sent again wherever it says -- even
// where the app's own client would have gone.
func TestARedirectIsNotFollowed(t *testing.T) {
	x := require.New(t)
	var sent atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { sent.Add(1) }))
	t.Cleanup(elsewhere.Close)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(s.Close)

	own := &http.Client{}
	_, err := callers(t, bearer.Config{At: s.URL, Key: "rk_x", Tenant: "acme", Http: own}).Key(t.Context(), "rt_x")
	x.ErrorIs(err, bearer.ErrUnreachable)
	x.Zero(sent.Load())
	x.Nil(own.CheckRedirect, "the app's client is its own")
}

// TestWhatRosterSaidIsKeptForTtl: one asking of each for half a minute, and
// Recheck drops a person and every key of theirs.
func TestWhatRosterSaidIsKeptForTtl(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)

	k, n := &clock{at: time.Now()}, &counted{}
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Http: n.client(), Now: k.Now})
	asked := func(introspect, reaches, get int, why string) {
		t.Helper()
		x.Equal([]int{introspect, reaches, get}, []int{n.of("Introspect"), n.of("Reaches"), n.of("Get")}, why)
	}
	for range 3 {
		_, err := c.Key(ctx, key)
		x.NoError(err)
		_, err = c.Subject(ctx, e.Kim.String(), k.Now())
		x.NoError(err)
		_, err = c.Key(ctx, "rt_made-up")
		x.ErrorIs(err, bearer.ErrRefused)
	}
	asked(2, 1, 1, "each once, a refusal among them, and what they hold once for both")

	v, err := c.Key(ctx, key)
	x.NoError(err)
	end(t, e, v.Credential)
	k.turn(bearer.Ttl - time.Nanosecond)
	_, err = c.Key(ctx, key)
	x.NoError(err, "believed for Ttl")
	k.turn(time.Nanosecond)
	_, err = c.Key(ctx, key)
	x.ErrorIs(err, bearer.ErrRefused, "and no longer")

	key = e.KeyFor(t, e.Kim, read)
	v, err = c.Key(ctx, key)
	x.NoError(err)
	end(t, e, v.Credential)
	c.Recheck(v.Holder)
	_, err = c.Key(ctx, key)
	x.ErrorIs(err, bearer.ErrRefused, "dropped at once")
}

// TestARosterThatCouldNotBeAskedIsAskedAgainSoon: it is not asked once per call
// while it is down, and is believed back long before an answer would be asked
// for again.
func TestARosterThatCouldNotBeAskedIsAskedAgainSoon(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)

	var down atomic.Bool
	var tried atomic.Int32
	down.Store(true)
	k := &clock{at: time.Now()}
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Now: k.Now, Http: &http.Client{
		Transport: tripper(func(r *http.Request) (*http.Response, error) {
			tried.Add(1)
			if down.Load() {
				return nil, errors.New("no route to host")
			}
			return http.DefaultTransport.RoundTrip(r)
		}),
	}})
	for range 3 {
		_, err := c.Key(ctx, key)
		x.ErrorIs(err, bearer.ErrUnreachable)
	}
	x.Equal(int32(1), tried.Load())

	down.Store(false)
	k.turn(bearer.Retry)
	_, err := c.Key(ctx, key)
	x.NoError(err)
}

type tripper func(*http.Request) (*http.Response, error)

func (f tripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestACallThatEndsHasAskedNothing: a caller that left is told that and not
// that roster is down, and the next call of the same token is not refused for
// it.
func TestACallThatEndsHasAskedNothing(t *testing.T) {
	x := require.New(t)
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)
	ctx, leave := context.WithCancel(t.Context())
	var once sync.Once
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Http: &http.Client{
		Transport: tripper(func(r *http.Request) (*http.Response, error) {
			once.Do(leave)
			return http.DefaultTransport.RoundTrip(r)
		}),
	}})

	_, err := c.Key(ctx, key)
	x.ErrorIs(err, context.Canceled)
	x.NotErrorIs(err, bearer.ErrUnreachable)
	x.NotErrorIs(err, bearer.ErrRefused)
	x.Zero(c.Kept())

	_, err = c.Key(t.Context(), key)
	x.NoError(err)
}

// TestAnAnswerFromBeforeADropIsNotKept: roster answered, the app changed
// something and said so, and only then did the answer arrive.
func TestAnAnswerFromBeforeADropIsNotKept(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)

	var c *bearer.Callers
	var once sync.Once
	c = callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Http: &http.Client{
		Transport: tripper(func(r *http.Request) (*http.Response, error) {
			res, err := http.DefaultTransport.RoundTrip(r)
			once.Do(func() { c.Recheck(e.Kim.String()) })
			return res, err
		}),
	}})
	_, err := c.Key(ctx, key)
	x.NoError(err, "the call that asked has it")
	x.Zero(c.Kept(), "and nobody after it")
}

// TestMadeUpTokensAreLetGoOf: anybody may send a string that begins as a key
// does, so what is kept of them has an end, and it is not at the cost of what
// is kept of somebody.
func TestMadeUpTokensAreLetGoOf(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	const id = "AAAAAAAAAAAAAAAAAAAAAA=="
	var good atomic.Int32
	c := callers(t, bearer.Config{At: "http://roster.test", Key: "rk_x", Tenant: "acme", Http: &http.Client{
		Transport: tripper(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			status, say := 404, `{"code":"not_found","message":"no such token"}`
			if strings.Contains(string(body), "rt_good") {
				good.Add(1)
				status, say = 200, `{"id":"`+id+`","grant":{"anyTenant":true,"anySet":true,"actions":["`+read+`"]}}`
			} else if strings.HasSuffix(r.URL.Path, "/Reaches") {
				status, say = 200, `{"everywhere":["/loft.*/*"]}`
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(say)), Request: r}, nil
		}),
	}})

	_, err := c.Key(ctx, "rt_good")
	x.NoError(err)
	for i := range bearer.MaxKept * 2 {
		_, err := c.Key(ctx, fmt.Sprint("rt_", i))
		x.ErrorIs(err, bearer.ErrRefused)
		x.LessOrEqual(c.Kept(), bearer.MaxKept)
	}
	v, err := c.Key(ctx, "rt_good")
	x.NoError(err)
	x.True(v.May(read))
	x.Equal(int32(1), good.Load(), "kept through all of it")
}

// TestASubjectIsHeldToRostersWord: what a signature does not say -- that they
// were signed out everywhere since, suspended, erased, or were never anybody
// of this tenant's.
func TestASubjectIsHeldToRostersWord(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})
	began := time.Now()

	v, err := c.Subject(ctx, strings.ToUpper(e.Kim.String()), began)
	x.NoError(err)
	x.Equal(e.Kim.String(), v.Holder, "as roster spells it, whoever spelt it")
	x.Equal(e.Acme.String(), v.Tenant)
	x.Empty(v.Credential)
	x.True(v.May(read))
	x.False(v.May(write))

	for _, sub := range []string{"", "kim", "not-an-identifier", pdid.New(pdid.Domain(2)).String(), e.Person(t, e.Beta, "lee").String()} {
		_, err := c.Subject(ctx, sub, began)
		x.ErrorIs(err, bearer.ErrRefused, "%q", sub)
	}

	key := e.KeyFor(t, e.Kim, read)
	e.SignOutEverywhere(t, e.Kim)
	c.Recheck(v.Holder)
	_, err = c.Subject(ctx, v.Holder, began)
	x.ErrorIs(err, bearer.ErrRefused, "issued before it")
	_, err = c.Key(ctx, key)
	x.NoError(err, "a key is ended by name")
	_, err = c.Subject(ctx, v.Holder, time.Time{})
	x.ErrorIs(err, bearer.ErrRefused, "issued nobody says when")
	_, err = c.Subject(ctx, v.Holder, time.Now().Add(time.Second))
	x.NoError(err, "and after it")

	e.Suspend(t, e.Kim)
	c.Recheck(v.Holder)
	_, err = c.Subject(ctx, v.Holder, time.Now().Add(time.Second))
	x.ErrorIs(err, bearer.ErrRefused)

	e.Reinstate(t, e.Kim)
	e.Erase(t, e.Kim)
	c.Recheck(v.Holder)
	_, err = c.Subject(ctx, v.Holder, time.Now().Add(time.Second))
	x.ErrorIs(err, bearer.ErrRefused)
}
