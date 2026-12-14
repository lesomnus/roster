package tenancy

import (
	"testing"
	"time"
)

// ShortenCallWait makes [CallWait] `d` for the test, so that no test sits
// out five seconds of a roster that says nothing.
func ShortenCallWait(t *testing.T, d time.Duration) {
	was := callWait
	callWait = d
	t.Cleanup(func() { callWait = was })
}
