package person

import (
	"testing"
	"time"
)

// ShortenWait makes [Wait] `d` for the people a test makes after it, so that
// no test sits out five seconds of a roster that says nothing.
func ShortenWait(t *testing.T, d time.Duration) {
	was := wait
	wait = d
	t.Cleanup(func() { wait = was })
}
