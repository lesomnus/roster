package account

import (
	"testing"
	"time"
)

// Turn moves the clock this app hands `tenancy` on by `d`, until the test
// ends: a test of a tenant found after the app started waits out
// `tenancy.UnknownRetry` without sleeping.
func Turn(t testing.TB, d time.Duration) {
	turned.Add(int64(d))
	t.Cleanup(func() { turned.Add(-int64(d)) })
}
