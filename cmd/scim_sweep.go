package cmd

import (
	"context"
	"errors"
	"time"

	"github.com/lesomnus/otx/log"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/past"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/spin"
	"github.com/lesomnus/payday/trail"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/expire"
	"github.com/lesomnus/roster/server/forget"
	"github.com/lesomnus/roster/server/pd"
)

// A storage error may carry values read for the audit trail. Both
// spin.Tolerate and the per-tenant warnings log their errors. Give them
// only fixed categories, preserving cancellation on shutdown.
func scimSweepError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case ent.IsConstraintError(err):
		return errors.New("database constraint failed")
	}
	switch status.Code(err) {
	case codes.Canceled:
		return context.Canceled
	case codes.DeadlineExceeded:
		return context.DeadlineExceeded
	case codes.Unavailable:
		return errors.New("storage unavailable")
	case codes.Aborted:
		return errors.New("concurrent update")
	case codes.PermissionDenied:
		return errors.New("permission denied")
	default:
		return errors.New("storage operation failed")
	}
}

// Delivery checks the deadline itself. This pass makes an unconsumed
// approval visible as expired even if the directory never retries.
func (s *Server) sweepScim() spin.Func {
	return spin.Every(time.Minute, spin.Tolerate("SCIM approval expiry", func(ctx context.Context) error {
		return scimSweepError(core.ExpireScim(ctx, s.sink, s.Drv, Locking(s.Ent)))
	}))
}

// Review state and the events that explain a decision have independent
// clocks. Use the audit policy for each kind and the same legal hold. A
// pending decision remains operational even when its old history expires.
func (s *Server) sweepScimHistory(p trail.Policy, cs audit.Contents) spin.Func {
	every := p.Every
	if every <= 0 {
		every = trail.Swept
	}
	return spin.Every(every, spin.Tolerate("SCIM review retention", func(ctx context.Context) error {
		now := time.Now()
		keep := expire.Lifetime(p.ForTenant(trail.Tenant{}, pd.ScimDeactivationDomain))
		if _, err := expire.SCIM(ctx, s.Ent, cs, keep, now); err != nil {
			log.From(ctx).WarnContext(ctx, "SCIM review expiry failed", "err", scimSweepError(err))
		}

		// Check for redactions a hold deferred even on a deployment keeping
		// its history forever. One tenant's failure cannot stop another's.
		tenants := pd.PastTenants(s.Ent)
		in := pd.PastIn(s.sink, s.Drv, cs)
		after := pdid.Nil
		for {
			page, err := tenants(ctx, after, 100)
			if err != nil || len(page) == 0 {
				return scimSweepError(err)
			}
			for _, t := range page {
				after = t
				err := in(ctx, t, func(ctx context.Context, st past.Store) error {
					if err := Locking(s.Ent)(ctx, st.Driver(), t); err != nil {
						return err
					}
					db := ent.NewClient(ent.Driver(st.Driver()))
					held, err := forget.Holds(db)(ctx, t)
					if err != nil || held.Hold != nil {
						return err
					}
					if err := forget.RedactSCIM(ctx, db, t, cs); err != nil {
						return err
					}
					keep := expire.Lifetime(p.ForTenant(held, pd.EventDomain))
					_, err = past.Expire(ctx, st, t, past.Window{Keep: keep}, now, past.Expiry{})
					return err
				})
				if err != nil {
					log.From(ctx).WarnContext(ctx, "SCIM history expiry failed", "tenant", t.String(), "err", scimSweepError(err))
				}
			}
		}
	}))
}
