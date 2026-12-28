package wire

import "time"

// InWindow reports whether an account is usable at this instant, independent
// of suspension and credential expiry. Zero represents an absent bound.
func InWindow(at, started, expired time.Time) bool {
	return (started.IsZero() || !at.Before(started)) && (expired.IsZero() || at.Before(expired))
}
