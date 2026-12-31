package core

import (
	"context"
	"time"
	"uuid"

	"github.com/lesomnus/payday/pdid"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/scimdeactivation"
	app "github.com/lesomnus/roster/rstr"
)

// ExpireScim resolves approvals nobody retried. The delivery path always
// checks its own deadline, including while no sweep is running. Two replicas
// may see the same candidate. Only the one still finding it approved behind
// the tenant lock records the transition. The hold is left in place.
func ExpireScim(ctx context.Context, sink app.Server, drv dialect.Driver, lock Lock) error {
	db := ent.NewClient(ent.Driver(drv))
	s := New(sink, Rules{}, On(drv, lock))
	now := time.Now()
	var after uuid.UUID
	for {
		rows, err := db.ScimDeactivation.Query().Where(scimdeactivation.State("approved"), scimdeactivation.DateErasedIsNil(), scimdeactivation.IdGT(after)).
			Order(ent.Asc(scimdeactivation.FieldId)).Limit(100).All(ctx)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, v := range rows {
			after = v.Id
			if now.Before(v.Data.GetDateExpired().AsTime()) {
				continue
			}
			tenant := pdid.Id(v.TenantId)
			err = s.only(ctx, tenant.Bytes(), func(next app.Server, tx dialect.Driver) error {
				item, err := next.ScimDeactivation().Get(ctx, app.ScimDeactivationGetById(v.Id[:]))
				if status.Code(err) == codes.NotFound {
					return nil
				}
				if err != nil {
					return err
				}
				if item.GetState() != "approved" || now.Before(item.GetData().GetDateExpired().AsTime()) {
					return nil
				}
				_, err = s.over(next, tx).scimTransition(ctx, tenant, item, "expired", nil)
				return err
			})
			if err != nil && status.Code(err) != codes.NotFound {
				return err
			}
		}
	}
}
