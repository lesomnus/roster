package login

import (
	"context"
	"errors"
	"net/http"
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

// A provider checks a new delegation before it becomes a cookie. The
// other paths already have a session. Both must settle any previous
// sign-out and read the current grant before approving this challenge.
type checkedLogin struct {
	who pdid.Id
	me  *rstr.MeGetResponse
}

var errAdmissionDenied = errors.New(admissionDenied)

func (a *App) checkLogin(ctx context.Context, o *tenant, clientID string, me *rstr.MeGetResponse) (*checkedLogin, error) {
	who, err := pdid.From(me.GetId())
	if err != nil {
		return nil, err
	}
	a.outs.settle(ctx, who.String())
	allowed, err := a.admits(ctx, o.id, me, clientID, "login")
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, errAdmissionDenied
	}
	return &checkedLogin{who: who, me: me}, nil
}

// answerLogin is for a browser with a verified session. A rejected
// challenge has no later consent hop to close a one-use delegation.
func (a *App) answerLogin(w http.ResponseWriter, r *http.Request, o *tenant, challenge, clientID string, me *rstr.MeGetResponse, proved []string) (string, error) {
	ctx := r.Context()
	v, err := a.checkLogin(ctx, o, clientID, me)
	if errors.Is(err, errAdmissionDenied) {
		if !a.remembers() {
			http.SetCookie(w, a.door.End(ctx, r))
		}
		return a.admin.refuseLogin(ctx, challenge, "access_denied", admissionDenied)
	}
	if err != nil {
		return "", err
	}
	to, _, err := a.acceptLogin(ctx, challenge, v, proved)
	return to, err
}

// acceptLogin is the last step every sign-in takes. The checks can take
// seconds. Check the window again and only then calculate the time left.
func (a *App) acceptLogin(ctx context.Context, challenge string, v *checkedLogin, proved []string) (string, bool, error) {
	if !a.eligible(v.who, v.me) {
		to, err := a.admin.refuseLogin(ctx, challenge, "login_required", "this sign-in is no longer current")
		return to, false, err
	}
	to, err := a.admin.acceptLogin(ctx, challenge, v.who.String(), a.remember(v.me), proved)
	return to, err == nil, err
}

// remember bounds the issuer's remembered decision, in whole seconds.
// A positive duration under a second would send remember_for=0 and let
// the issuer pick the lifetime. Token expiry is a separate issuer policy.
func (a *App) remember(me *rstr.MeGetResponse) time.Duration {
	d := a.c.Remember
	if end := me.GetDateExpired(); end != nil {
		d = min(d, end.AsTime().Sub(a.now()))
	}
	return max(0, d).Truncate(time.Second)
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
