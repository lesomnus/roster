package bearer_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/bearer"
)

// What is here is this package's half -- what it keeps, what it makes of an
// answer, what it sends on -- and imports nothing of roster's, so that an app
// which takes this package is not handed roster's own dependencies to keep the
// sums of. That its calls are roster's, and that roster answers them as it says,
// is `rostertest/bearer_test.go`, against roster itself.

const (
	read  = "/loft.FileService/Read"
	write = "/loft.FileService/Write"
	kim   = "01020304-0506-0708-090a-0b0c0d0e0f10"
)

// tripper is a transport that is a function.
type tripper func(*http.Request) (*http.Response, error)

func (f tripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// fake answers `rt_good` as kim's, for reading, and any other token as none.
func fake(r *http.Request) (*http.Response, error) {
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	const id = `"id":"AQIDBAUGBwgJCgsMDQ4PEA=="`
	body, _ := io.ReadAll(r.Body)
	status, say := http.StatusOK, `{`+id+`}`
	switch {
	case strings.HasSuffix(r.URL.Path, "/Reaches"):
		say = `{"everywhere":["/loft.*/*"]}`
	case strings.HasSuffix(r.URL.Path, "/Introspect") && strings.Contains(string(body), `"rt_good"`):
		say = `{` + id + `,"grant":{"anyTenant":true,"anySet":true,"actions":["` + read + `"]}}`
	case strings.HasSuffix(r.URL.Path, "/Introspect"):
		status, say = http.StatusNotFound, `{"code":"not_found","message":"no such token"}`
	}

	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(say)), Request: r}, nil
}

// callers is an app's, whose roster is `by`.
func callers(t *testing.T, by tripper, now func() time.Time) *bearer.Callers {
	t.Helper()
	c, err := bearer.New(bearer.Config{
		At: "http://roster.test", Key: "rk_x", Tenant: "acme", Http: &http.Client{Transport: by}, Now: now,
	})
	require.NoError(t, err)

	return c
}

// TestTheTokenCheckImportsNothingButTheStandardLibrary: it is the reason this
// is a package beside `standing` and `reach`, so `go list -deps` is asked, which
// is what the linker follows. `rstr/wire` is words and imports nothing, and
// `rstr` itself is what must not be here.
func TestTheTokenCheckImportsNothingButTheStandardLibrary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"github.com/lesomnus/roster/bearer", "github.com/lesomnus/roster/rstr/wire"}, strings.Fields(string(out)))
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

// TestAnAnswerThatIsNotRostersIsNoWordAboutTheToken: whatever is at the address
// and is not roster, or is and cannot say -- nobody is let in, nobody is told
// their token is bad, and a log is told neither credential.
func TestAnAnswerThatIsNotRostersIsNoWordAboutTheToken(t *testing.T) {
	answers := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	held := make(chan struct{})
	t.Cleanup(func() { close(held) })
	bearer.Waiting(t, 500*time.Millisecond)

	for _, tc := range []struct {
		name string
		h    http.HandlerFunc // nil is nobody there
	}{
		{"nobody there", nil},
		{"nothing said", func(http.ResponseWriter, *http.Request) { <-held }},
		{"a page", answers(200, "<!doctype html>")},
		{"a page that is not found", answers(404, "404 page not found")},
		{"somebody else's JSON", answers(404, `{"error":"not_found"}`)},
		{"an answer about nobody", answers(200, `{}`)},
		{"a database that is down", answers(500, `{"code":"internal","message":"x"}`)},
		{"what their person holds is not said", func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/Introspect") {
				_, _ = io.WriteString(w, `{"id":"AQIDBAUGBwgJCgsMDQ4PEA==","grant":{"anyTenant":true,"anySet":true,"anyAction":true}}`)
				return
			}
			answers(403, `{"code":"permission_denied","message":"no role of yours allows that"}`)(w, r)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			s := httptest.NewServer(tc.h)
			if tc.h == nil {
				s.Close()
			} else {
				t.Cleanup(s.CloseClientConnections)
			}
			c, err := bearer.New(bearer.Config{At: s.URL, Key: "rk_secret", Tenant: "acme"})
			x.NoError(err)

			v, err := c.Key(t.Context(), "rt_secret")
			x.ErrorIs(err, bearer.ErrUnreachable)
			x.NotErrorIs(err, bearer.ErrRefused)
			x.False(v.May(read))
			x.NotContains(err.Error(), "_secret")
		})
	}
}

// TestAKeyNarrowedByWhatIsNotReadIsRefused: roster narrows no key to a tenant
// or a site today, and one that said so is not let do more than it says.
func TestAKeyNarrowedByWhatIsNotReadIsRefused(t *testing.T) {
	for _, not := range []string{"anyTenant", "anySet"} {
		c := callers(t, func(r *http.Request) (*http.Response, error) {
			res, err := fake(r)
			body, _ := io.ReadAll(res.Body)
			res.Body = io.NopCloser(strings.NewReader(strings.Replace(string(body), `"`+not+`":true`, `"`+not+`":false`, 1)))
			return res, err
		}, nil)
		_, err := c.Key(t.Context(), "rt_good")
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
	c, err := bearer.New(bearer.Config{At: s.URL, Key: "rk_x", Tenant: "acme", Http: own})
	x.NoError(err)
	_, err = c.Key(t.Context(), "rt_x")
	x.ErrorIs(err, bearer.ErrUnreachable)
	x.Zero(sent.Load())
	x.Nil(own.CheckRedirect, "the app's client is its own")
}

// TestARosterThatCouldNotBeAskedIsAskedAgainSoon: it is not asked once per call
// while it is down, and is believed back long before an answer would be asked
// for again.
func TestARosterThatCouldNotBeAskedIsAskedAgainSoon(t *testing.T) {
	x := require.New(t)
	var tried atomic.Int32
	down, now := true, time.Now()
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		tried.Add(1)
		if down {
			return nil, errors.New("no route to host")
		}
		return fake(r)
	}, func() time.Time { return now })
	for range 3 {
		_, err := c.Key(t.Context(), "rt_good")
		x.ErrorIs(err, bearer.ErrUnreachable)
	}
	x.Equal(int32(1), tried.Load())

	down, now = false, now.Add(bearer.Retry)
	_, err := c.Key(t.Context(), "rt_good")
	x.NoError(err)
}

// TestACallThatEndsHasAskedNothing: a caller that left is told that and not
// that roster is down, and the next call of the same token is not refused for
// it.
func TestACallThatEndsHasAskedNothing(t *testing.T) {
	x := require.New(t)
	ctx, leave := context.WithCancel(t.Context())
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		leave()
		return fake(r)
	}, nil)

	_, err := c.Key(ctx, "rt_good")
	x.ErrorIs(err, context.Canceled)
	x.NotErrorIs(err, bearer.ErrUnreachable)
	x.NotErrorIs(err, bearer.ErrRefused)
	x.Zero(c.Kept())

	_, err = c.Key(t.Context(), "rt_good")
	x.NoError(err)
}

// TestAnAnswerFromBeforeADropIsNotKept: roster answered, the app changed
// something and said so, and only then did the answer arrive.
func TestAnAnswerFromBeforeADropIsNotKept(t *testing.T) {
	x := require.New(t)
	var c *bearer.Callers
	var once sync.Once
	c = callers(t, func(r *http.Request) (*http.Response, error) {
		res, err := fake(r)
		once.Do(func() { c.Recheck(kim) })
		return res, err
	}, nil)
	_, err := c.Key(t.Context(), "rt_good")
	x.NoError(err, "the call that asked has it")
	x.Zero(c.Kept(), "and nobody after it")
	_, err = c.Key(t.Context(), "rt_good")
	x.NoError(err)
	x.Equal(1, c.Kept())
}

// TestCallsAtOnceAreEachAnswered: an app serves many calls with one token, and
// drops what is kept while others ask.
func TestCallsAtOnceAreEachAnswered(t *testing.T) {
	c := callers(t, fake, nil)
	errs := make(chan error, 512)
	var wg sync.WaitGroup
	for i := range 256 {
		wg.Go(func() {
			if i%8 == 0 {
				c.Recheck(kim)
			}
			v, err := c.Key(t.Context(), "rt_good")
			if err == nil && (!v.May(read) || v.May(write) || v.Holder != kim) {
				err = fmt.Errorf("answered as %+v", v)
			}
			errs <- err
			_, err = c.Subject(t.Context(), kim, time.Now())
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}

// TestMadeUpTokensAreLetGoOf: anybody may send a string that begins as a key
// does, so what is kept of them has an end, and it is not at the cost of what
// is kept of somebody.
func TestMadeUpTokensAreLetGoOf(t *testing.T) {
	x := require.New(t)
	var asked atomic.Int32
	c := callers(t, func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/Introspect") {
			asked.Add(1)
		}
		return fake(r)
	}, nil)

	_, err := c.Key(t.Context(), "rt_good")
	x.NoError(err)
	for i := range bearer.MaxKept * 2 {
		_, err := c.Key(t.Context(), fmt.Sprint("rt_", i))
		x.ErrorIs(err, bearer.ErrRefused)
		x.LessOrEqual(c.Kept(), bearer.MaxKept)
	}
	before := asked.Load()
	v, err := c.Key(t.Context(), "rt_good")
	x.NoError(err)
	x.True(v.May(read))
	x.Equal(before, asked.Load(), "kept through all of it")
}

// TestNobodyMayDoNothing: the zero Caller, which is what comes with an error.
func TestNobodyMayDoNothing(t *testing.T) {
	require.False(t, bearer.Caller{}.May(read))
	require.False(t, bearer.Caller{}.May(""))
}
