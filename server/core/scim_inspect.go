package core

import (
	"bytes"
	"context"
	"slices"
	"time"
	"uuid"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/pdid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/scimdeactivation"
	app "github.com/lesomnus/roster/rstr"
)

func (s coreTenant) ScimProtection(ctx context.Context, req *app.TenantScimProtectionRequest) (*app.ScimOverview, error) {
	tenant, err := s.scimTenant(ctx, req.GetRef(), app.TenantService_ScimProtection_FullMethodName)
	if err != nil {
		return nil, err
	}
	offset, err := scimOffset(req.GetPage())
	if err != nil {
		return nil, err
	}
	driver := s.scimDriver()
	if driver == nil {
		return nil, status.Error(codes.FailedPrecondition, "SCIM protection needs a database")
	}
	db := ent.NewClient(ent.Driver(driver))
	control, err := scimControl(ctx, s.Next(), tenant)
	if err != nil {
		return nil, err
	}
	data := control.GetData()
	out := app.ScimOverview_builder{
		Tenant: tenant.Bytes(), Policy: data.GetPolicy(), Revision: data.GetRevision(),
		DateHeld: data.GetDateHeld(), DateResumed: data.GetDateResumed(),
	}
	conn := pdid.Nil
	c, err := s.provisioning(ctx, tenant)
	if err == nil {
		conn = pdid.Id(c.GetId())
		out.Connection = c.GetId()
		out.ConnectionAlias = c.GetName()
	} else if status.Code(err) != codes.FailedPrecondition {
		return nil, err
	}
	out.Population, out.Count, out.Limit, _, err = scimVolume(ctx, s.Next(), driver, tenant, conn, pdid.Nil, out.Policy, time.Now())
	if err != nil {
		return nil, err
	}
	queue := db.ScimDeactivation.Query().Where(scimdeactivation.TenantId(tenant.Uuid()), scimdeactivation.DateErasedIsNil())
	count, err := queue.Clone().Where(scimdeactivation.State("held")).Count(ctx)
	if err != nil {
		return nil, err
	}
	out.Held = uint32(count)
	count, err = queue.Clone().Where(scimdeactivation.State("approved")).Count(ctx)
	if err != nil {
		return nil, err
	}
	out.Approved = uint32(count)
	switch req.GetState() {
	case "":
	case "held":
		queue.Where(scimdeactivation.StateIn("held", "approved"))
	case "applied":
		queue.Where(scimdeactivation.State("applied"))
	case "resolved":
		queue.Where(scimdeactivation.StateIn("expired", "stale", "discarded"))
	default:
		return nil, status.Error(codes.InvalidArgument, "state: choose held, applied or resolved")
	}
	count, err = queue.Clone().Count(ctx)
	if err != nil {
		return nil, err
	}
	out.Total = uint32(count)
	rows, err := queue.Order(ent.Desc(scimdeactivation.FieldDateCreated, scimdeactivation.FieldId)).Limit(scimPageSize).Offset(offset).All(ctx)
	if err != nil {
		return nil, err
	}

	admins, err := s.recovery(ctx, driver, tenant)
	if err != nil {
		return nil, err
	}
	designated := map[pdid.Id]*app.ScimDesignation{}
	var ids []uuid.UUID
	for _, d := range data.GetRecovery() {
		id := pdid.Id(d.GetHolder())
		designated[id] = d
		if _, ok := admins[id]; !ok {
			// Keep a visible warning when a designee is no longer an administrator.
			admins[id] = RecoveryAdmin{}
			ids = append(ids, id.Uuid())
		}
	}
	for _, row := range rows {
		ids = append(ids, row.HolderId)
	}
	aliases := map[uuid.UUID]string{}
	if len(ids) > 0 {
		hs, err := db.Holder.Query().Where(holder.TenantId(tenant.Uuid()), holder.IdIn(ids...), holder.DateErasedIsNil()).Select(holder.FieldId, holder.FieldAlias).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, h := range hs {
			aliases[h.Id] = h.Alias
		}
	}
	for who, a := range admins {
		alias := a.Alias
		if alias == "" {
			alias = aliases[who.Uuid()]
		}
		d := designated[who]
		out.Recovery = append(out.Recovery, app.ScimRecovery_builder{
			Holder: who.Bytes(), Alias: alias, Designated: d != nil, Eligible: a.Eligible, Direct: a.Direct,
			Independent: a.Independent, Managed: a.Managed, DateDrilled: d.GetDateDrilled(),
		}.Build())
		access.Saw(ctx, access.Subject{Tenant: tenant, Id: who})
	}
	slices.SortFunc(out.Recovery, func(a, b *app.ScimRecovery) int {
		if a.GetDesignated() != b.GetDesignated() {
			if a.GetDesignated() {
				return -1
			}
			return 1
		}
		return bytes.Compare(a.GetHolder(), b.GetHolder())
	})
	for _, row := range rows {
		d := row.Data
		review := app.ScimReview_builder{
			Id: row.Id[:], Holder: row.HolderId[:], Alias: aliases[row.HolderId], Connection: row.ConnectionId[:],
			State: row.State, Action: d.GetAction(), Trigger: d.GetTrigger(), Revision: d.GetRevision(), Retries: d.GetRetries(),
			DateCreated: timestamppb.New(row.DateCreated), DateSeen: d.GetDateSeen(), DateExpired: d.GetDateExpired(),
			Population: d.GetPopulation(), Count: d.GetCount(), Limit: d.GetLimit(),
		}
		if row.DateApplied != nil {
			review.DateApplied = timestamppb.New(*row.DateApplied)
		}
		out.Items = append(out.Items, review.Build())
		access.Saw(ctx, access.Subject{Tenant: tenant, Id: pdid.Id(row.HolderId)}, access.Subject{Tenant: tenant, Id: pdid.Id(row.Id)})
	}
	return out.Build(), nil
}
