package relay

import (
	"testing"
	"time"
)

// ShortenWait makes [Wait] `d` for the relays a test makes after it, so that no
// test sits out five seconds of a roster that says nothing.
func ShortenWait(t *testing.T, d time.Duration) {
	was := wait
	wait = d
	t.Cleanup(func() { wait = was })
}

// Memory is the [Pending] a relay is given where the app hands none, and how
// many it holds.
func Memory() (Pending, func() int) {
	m := newMemory()

	return m, func() int { return len(m.kept) }
}
