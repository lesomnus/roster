package terminal

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestTheClientImportsNothingButTheStandardLibrary: an app takes this package
// without taking roster or payday, which is the reason it is one. `go list
// -deps` is what the linker follows, so it is what is asked.
func TestTheClientImportsNothingButTheStandardLibrary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	require.NoError(t, err)

	var past []string
	for _, v := range strings.Fields(string(out)) {
		if v != "github.com/lesomnus/roster/terminal" {
			past = append(past, v)
		}
	}
	require.Empty(t, past, "the client links what is not the standard library")
}

// turned is a clock this test turns: a sleep is recorded and is over at once,
// and now moves by it.
type turned struct {
	mu    sync.Mutex
	at    time.Time
	slept []time.Duration
}

func turn(t *testing.T) *turned {
	c := &turned{at: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)}
	was, wasSleep := now, sleep
	now = func() time.Time {
		c.mu.Lock()
		defer c.mu.Unlock()

		return c.at
	}
	sleep = func(ctx context.Context, d time.Duration) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.slept = append(c.slept, d)
		c.at = c.at.Add(d)

		return nil
	}
	t.Cleanup(func() { now, sleep = was, wasSleep })

	return c
}

func (c *turned) waits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()

	return append([]time.Duration(nil), c.slept...)
}

// answering is an account app that answers each poll with the next of `says`,
// an RFC 8628 error word or, prefixed `token:`, a key; and with
// `authorization_pending` once they run out.
func answering(t *testing.T, says ...string) (*httptest.Server, func() int) {
	var (
		mu    sync.Mutex
		polls int
	)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/device/poll", r.URL.Path)
		mu.Lock()
		say := "authorization_pending"
		if polls < len(says) {
			say = says[polls]
		}
		polls++
		mu.Unlock()

		w.Header().Set("content-type", "application/json")
		if v, ok := strings.CutPrefix(say, "token:"); ok {
			_, _ = w.Write([]byte(`{"token":"` + v + `"}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"` + say + `"}`))
	}))
	t.Cleanup(s.Close)

	return s, func() int {
		mu.Lock()
		defer mu.Unlock()

		return polls
	}
}

// TestATerminalWaitsTheIntervalItWasToldBetweenPolls: each poll is
// `Interval` after the last, the first one too.
func TestATerminalWaitsTheIntervalItWasToldBetweenPolls(t *testing.T) {
	x := require.New(t)
	c := turn(t)
	s, polls := answering(t, "authorization_pending", "authorization_pending", "token:rt_x")

	key, err := Account{At: s.URL}.Wait(t.Context(), Begun{DeviceCode: "d", Expires: now().Add(15 * time.Minute), Interval: 5 * time.Second})
	x.NoError(err)
	x.Equal("rt_x", key)
	x.Equal(3, polls())
	x.Equal([]time.Duration{5 * time.Second, 5 * time.Second, 5 * time.Second}, c.waits())
}

// TestATerminalToldToSlowDownWaitsFiveSecondsMoreForGood: RFC 8628 §3.5,
// and what `roster sign-in` always did -- each `slow_down` adds five seconds
// to every wait after it, and a `pending` takes none of them back.
func TestATerminalToldToSlowDownWaitsFiveSecondsMoreForGood(t *testing.T) {
	x := require.New(t)
	c := turn(t)
	s, _ := answering(t, "slow_down", "authorization_pending", "slow_down", "token:rt_x")

	key, err := Account{At: s.URL}.Wait(t.Context(), Begun{DeviceCode: "d", Expires: now().Add(15 * time.Minute), Interval: 5 * time.Second})
	x.NoError(err)
	x.Equal("rt_x", key)
	x.Equal([]time.Duration{5 * time.Second, 10 * time.Second, 10 * time.Second, 15 * time.Second}, c.waits())
}

// TestATerminalStopsWaitingWhenItsCodeRunsOut: at `Expires`, by this
// process's clock, and not a poll later -- the last wait is what is left of
// the code, and the answer is `ErrExpired`, as the account app's would be.
func TestATerminalStopsWaitingWhenItsCodeRunsOut(t *testing.T) {
	x := require.New(t)
	c := turn(t)
	s, polls := answering(t)

	_, err := Account{At: s.URL}.Wait(t.Context(), Begun{DeviceCode: "d", Expires: now().Add(12 * time.Second), Interval: 5 * time.Second})
	x.ErrorIs(err, ErrExpired)
	x.Equal(2, polls(), "polled past the code's end, or not up to it")
	x.Equal([]time.Duration{5 * time.Second, 5 * time.Second, 2 * time.Second}, c.waits())
}

// TestATerminalGoesOnWaitingPastAnAccountAppItCannotReach: a poll that
// reached nothing is a reason to wait, not to stop; the code is good until it
// runs out.
func TestATerminalGoesOnWaitingPastAnAccountAppItCannotReach(t *testing.T) {
	x := require.New(t)
	turn(t)
	s, polls := answering(t, "token:rt_x")

	failed := 0
	cl := &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if failed < 2 {
			failed++
			return nil, errors.New("connection refused")
		}

		return http.DefaultTransport.RoundTrip(r)
	})}

	key, err := Account{At: s.URL, Http: cl}.Wait(t.Context(), Begun{DeviceCode: "d", Expires: now().Add(15 * time.Minute), Interval: time.Second})
	x.NoError(err)
	x.Equal("rt_x", key)
	x.Equal(2, failed)
	x.Equal(1, polls())
}

// TestATerminalStopsWaitingWhenItsContextEnds: the wait between two polls is
// cut by `ctx`, on a real timer, and the answer is `ctx.Err()`.
func TestATerminalStopsWaitingWhenItsContextEnds(t *testing.T) {
	x := require.New(t)
	s, polls := answering(t)

	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(20*time.Millisecond, cancel)

	began := time.Now()
	_, err := Account{At: s.URL}.Wait(ctx, Begun{DeviceCode: "d", Expires: time.Now().Add(time.Hour), Interval: time.Hour})
	x.ErrorIs(err, context.Canceled)
	x.Less(time.Since(began), 10*time.Second, "the wait was not cut")
	x.Zero(polls())
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
