package expire

import (
	"context"
	"time"
	"uuid"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/trail"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/predicate"
	"github.com/lesomnus/roster/internal/ent/scimdeactivation"
	"github.com/lesomnus/roster/internal/ent/tenant"
	"github.com/lesomnus/roster/server/bare"
)

// Lifetime is the clock for destruction. A move to the archive keeps the
// audit record, so only a policy that discards ends at Retain.
func Lifetime(k trail.Keep) time.Duration {
	if k.Discard {
		return k.Retain
	}
	return k.Destroy
}

// SCIM retires resolved decisions. Every review remains available throughout
// the longest configurable counting window, even if the deployment sets a
// shorter lifetime. An approval is still live until a decision resolves it.
// The guard's persistent hold is a separate row and has no expiry.
func SCIM(ctx context.Context, db *ent.Client, cs audit.Contents, keep time.Duration, now time.Time) (int, error) {
	if keep <= 0 {
		return 0, nil
	}
	cut := now.Add(-max(keep, 24*time.Hour))
	// Recheck all conditions in the delete as well. A legal hold placed
	// since the read stops this page, and Rows tries the remaining set.
	due := func() predicate.ScimDeactivation {
		return scimdeactivation.And(
			scimdeactivation.StateIn("applied", "expired", "discarded", "stale"),
			scimdeactivation.DateUpdatedLT(cut),
			scimdeactivation.Or(scimdeactivation.DateAppliedIsNil(), scimdeactivation.DateAppliedLT(cut)),
			scimdeactivation.HasTenantWith(tenant.DateHeldIsNil(), tenant.DateDestroyedIsNil()),
		)
	}
	return Rows(bare.TrustAdmission(ctx), db, cs, "roster.scim.expire", func(ctx context.Context, db *ent.Client) ([]Row, error) {
		vs, err := db.ScimDeactivation.Query().Where(due()).
			Select(scimdeactivation.FieldId, scimdeactivation.FieldTenantId).
			Limit(audit.RowsPage).All(ctx)
		if err != nil {
			return nil, err
		}
		out := make([]Row, len(vs))
		for i, v := range vs {
			out[i] = Row{Id: v.Id, Tenant: v.TenantId}
		}
		return out, nil
	}, func(ctx context.Context, db *ent.Client, ids []uuid.UUID) (int, error) {
		return db.ScimDeactivation.Delete().Where(scimdeactivation.IdIn(ids...), due()).Exec(ctx)
	})
}
