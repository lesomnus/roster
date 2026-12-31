package forget

import (
	"bytes"
	"context"
	"slices"
	"uuid"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/past"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/event"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/scimprotection"
	"github.com/lesomnus/roster/internal/moment"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// forgetSCIM runs with the person's row and then their tenant's locked,
// as a directory decision does. The scoped policy and its hold survive.
// A designation and the associated drill date belong to the person.
func forgetSCIM(ctx context.Context, db *ent.Client, in *ent.Tenant, who pdid.Id, cs audit.Contents) error {
	if in.DateDestroyed != nil {
		// DestroyTenant is taking all the tenant's history and policy.
		return nil
	}
	v, err := db.ScimProtection.Query().Where(scimprotection.TenantId(in.Id)).Only(ctx)
	if err != nil && !ent.IsNotFound(err) {
		return err
	}
	if v != nil {
		before := v.Data.GetRecovery()
		after := slices.DeleteFunc(before, func(d *app.ScimDesignation) bool {
			return bytes.Equal(d.GetHolder(), who.Bytes())
		})
		if len(after) != len(before) {
			v.Data.SetRecovery(after)
			v.Data.SetRevision(v.Data.GetRevision() + 1)
			if err := db.ScimProtection.UpdateOneId(v.Id).SetData(v.Data).SetDateUpdated(moment.Now()).Exec(ctx); err != nil {
				return err
			}
			if _, err := pd.Record(ctx, db, cs, ForgottenHolder, []pdid.Id{pdid.Id(v.Id)}); err != nil {
				return err
			}
		}
	}
	if in.DateHeld != nil {
		return nil
	}
	return redactReasons(ctx, db, in.Id, cs, map[uuid.UUID]bool{who.Uuid(): true})
}

// RedactSCIM removes reasons a legal hold kept during a forget. A later
// pass can identify everyone owed that erasure by the blank holder rows.
// Call inside the tenant's transaction after checking its hold.
func RedactSCIM(ctx context.Context, db *ent.Client, tenant pdid.Id, cs audit.Contents) error {
	ids, err := db.Holder.Query().Where(holder.TenantId(tenant.Uuid()), holder.AliasEQ("")).Ids(ctx)
	if err != nil || len(ids) == 0 {
		return err
	}
	forgotten := make(map[uuid.UUID]bool, len(ids))
	for _, id := range ids {
		forgotten[id] = true
	}
	return redactReasons(ctx, db, tenant.Uuid(), cs, forgotten)
}

// Events keep stable identifiers. The reason is their only free text.
// A decision about several people keeps it once on the parent, which a
// child names even after its operational review has expired.
func redactReasons(ctx context.Context, db *ent.Client, tenant uuid.UUID, cs audit.Contents, forgotten map[uuid.UUID]bool) error {
	var after uuid.UUID
	for {
		rows, err := db.Event.Query().Where(
			event.TenantId(tenant), event.KindHasPrefix("scim."), event.IdGT(after),
			event.Or(event.ReasonNEQ(""), event.CauseIdNotNil()),
		).Order(ent.Asc(event.FieldId)).Limit(audit.RowsPage).
			Select(event.FieldId, event.FieldActorId, event.FieldValue, event.FieldCauseId).All(ctx)
		if err != nil || len(rows) == 0 {
			return err
		}
		var targets []uuid.UUID
		for _, row := range rows {
			after = row.Id
			change := &app.ScimChange{}
			if row.Value != nil {
				if err := row.Value.UnmarshalTo(change); err != nil {
					return err
				}
			}
			target := change.GetHolder()
			by := row.ActorId != nil && forgotten[*row.ActorId]
			about := len(target) == 16 && forgotten[uuid.UUID(target)]
			if !by && !about {
				continue
			}
			id := row.Id
			if row.CauseId != nil {
				id = *row.CauseId
			}
			targets = append(targets, id)
		}
		if len(targets) == 0 {
			continue
		}
		ids, err := db.Event.Query().Where(event.TenantId(tenant), event.IdIn(targets...), event.ReasonNEQ("")).Ids(ctx)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			continue
		}
		// The same update and digest as the store's Redact, on the
		// transaction that already owns the holder and the tenant.
		if _, err := db.Event.Update().Where(event.IdIn(ids...)).SetReason("").Save(ctx); err != nil {
			return err
		}
		record := make([]pdid.Id, len(ids))
		for i, id := range ids {
			record[i] = pdid.Id(id)
		}
		if _, err := pd.Record(ctx, db, cs, past.RedactAction, record); err != nil {
			return err
		}
	}
}
