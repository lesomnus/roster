package rstr

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/rstr/wire"
)

// InWindow checks a half-open account period. The clock is the time of
// the request, independently of when the credential was issued.
func InWindow(at, started, expired time.Time) bool {
	return wire.InWindow(at, started, expired)
}

func bound(v *timestamppb.Timestamp) time.Time {
	if v == nil {
		return time.Time{}
	}
	return v.AsTime()
}

// InWindow requires a select of date_started and date_expired. It covers
// only the period. Suspension, erasure and tenant closure still apply.
func (h *Holder) InWindow(at time.Time) bool {
	return h != nil && InWindow(at, bound(h.GetDateStarted()), bound(h.GetDateExpired()))
}

// AccessState is the holder's own status at a point in time. The original
// bounds remain visible while a suspension takes precedence.
func (h *Holder) AccessState(at time.Time) string {
	switch {
	case h.GetDateDisabled() != nil:
		return "disabled"
	case h.GetDateStarted() != nil && at.Before(h.GetDateStarted().AsTime()):
		return "scheduled"
	case h.GetDateExpired() != nil && !at.Before(h.GetDateExpired().AsTime()):
		return "expired"
	default:
		return "active"
	}
}
