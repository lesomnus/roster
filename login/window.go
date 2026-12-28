package login

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	rstr "github.com/lesomnus/roster/rstr"
)

func instant(v *timestamppb.Timestamp) time.Time {
	if v == nil {
		return time.Time{}
	}
	return v.AsTime()
}

// eligible is checked on the delegated read that every consent, even
// openid alone, must pass. It also gives the worker the current deadline
// for a holder whose schedule predates the watch subscription.
func (a *App) eligible(who pdid.Id, me *rstr.MeGetResponse) bool {
	end := instant(me.GetDateExpired())
	current := a.outs.schedule(who, instant(me.GetDateUpdated()), end, me.GetDateStarted() != nil)
	return current && rstr.InWindow(a.now(), instant(me.GetDateStarted()), end)
}

// acceptLogin is the last step every sign-in takes. Settling a previous
// sign-out can take seconds. Check the window again after the wait and
// calculate the remaining lifetime only then.
func (a *App) acceptLogin(ctx context.Context, challenge string, me *rstr.MeGetResponse, proved []string) (string, error) {
	who, err := pdid.From(me.GetId())
	if err != nil {
		return "", err
	}
	subject := who.String()
	a.outs.settle(ctx, subject)
	if !a.eligible(who, me) {
		return a.admin.refuseLogin(ctx, challenge, "login_required", "this sign-in is no longer current")
	}
	return a.admin.acceptLogin(ctx, challenge, subject, a.remember(me), proved)
}

// remember bounds the issuer's remembered decision, in whole seconds.
// A positive duration under a second would send remember_for=0 and let
// the issuer pick the lifetime. Token expiry is a separate issuer policy.
func (a *App) remember(me *rstr.MeGetResponse) time.Duration {
	if me.GetDateExpired() == nil || a.c.Remember <= 0 {
		return a.c.Remember
	}
	left := me.GetDateExpired().AsTime().Sub(a.now())
	return max(0, min(left, a.c.Remember)).Truncate(time.Second)
}

type deadline struct {
	updated time.Time
	end     time.Time
}

// schedule runs on both a read and a change event. It rejects an older
// revision that could otherwise authorize a stale sign-in. Retain the
// revision even after clearing or delivering the deadline.
// Like other sign-outs this is best effort across process restarts and
// gaps in the stream. A client still needs finite token lifetimes.
func (o *signOuts) schedule(who pdid.Id, updated, end time.Time, changed bool) bool {
	o.mu.Lock()
	defer o.mu.Unlock()

	prev, ok := o.windows[who]
	// A clear can be the first event while an older read is in flight.
	// An ordinary read of an unbounded account needs no record.
	if !ok && end.IsZero() && !changed {
		return true
	}
	if ok && !updated.After(prev.updated) {
		return updated.Equal(prev.updated)
	}
	o.windows[who] = deadline{updated: updated, end: end}
	if !end.IsZero() && (o.firstEnd.IsZero() || end.Before(o.firstEnd)) {
		o.firstEnd = end
		o.wake()
	}
	return true
}

// expireLocked puts elapsed deadlines in the same retry queue as a
// suspension. An extension can leave an early wake scheduled. Look at the
// latest version under the same lock before queueing anything.
func (o *signOuts) expireLocked(now time.Time) time.Duration {
	if o.firstEnd.IsZero() {
		return 0
	}
	if !now.Before(o.firstEnd) {
		o.firstEnd = time.Time{}
		for who, v := range o.windows {
			if v.end.IsZero() {
				continue
			}
			if !now.Before(v.end) {
				o.hearLocked(who, v.end)
				o.windows[who] = deadline{updated: v.updated}
			} else if o.firstEnd.IsZero() || v.end.Before(o.firstEnd) {
				o.firstEnd = v.end
			}
		}
	}
	if o.firstEnd.IsZero() {
		return 0
	}
	return o.firstEnd.Sub(now)
}
