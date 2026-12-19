package bearer

import (
	"testing"
	"time"
)

// MaxKept is how many answers are kept before refusals are let go of.
const MaxKept = maxKept

// Kept is how many tokens are kept.
func (c *Callers) Kept() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.keys)
}

// Waiting makes roster's time to answer `d`, for the length of a test.
func Waiting(t testing.TB, d time.Duration) {
	was := wait
	wait = d
	t.Cleanup(func() { wait = was })
}
