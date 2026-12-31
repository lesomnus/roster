package core

import (
	"context"
	"slices"
	"strings"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/past"
	"github.com/lesomnus/payday/pdid"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/event"
	"github.com/lesomnus/roster/internal/ent/scimdeactivation"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

const scimPageSize = 50

// Past files the operation under the actor's tenant. A control-plane actor
// belongs to a different database. After checking the subject through the
// original context, use the target tenant for Past alone, retaining the real
// actor and trace. The operator of a local command is in its access record.
func scimPastContext(ctx context.Context, tenant pdid.Id) context.Context {
	actor := pdid.Nil
	if f, ok := frame.From(ctx); ok {
		actor = f.Actor
	} else if call, ok := access.Of(ctx); ok {
		actor, _ = call.Operator()
	}
	return frame.Into(ctx, frame.New(actor, tenant, frame.Grant{}).WithScope(frame.Only(tenant)))
}

func scimItemEvent(kind string, item *app.ScimDeactivation) past.Event {
	d := item.GetData()
	return past.Event{Kind: "scim." + kind, Subject: pdid.Id(item.GetId()), Value: app.ScimChange_builder{
		Review: item.GetId(), Holder: item.GetHolderId(), Connection: item.GetConnectionId(), Trigger: d.GetTrigger(), Action: d.GetAction(),
		Affected: 1, Population: d.GetPopulation(), Count: d.GetCount(), Limit: d.GetLimit(), DateExpired: d.GetDateExpired(),
	}.Build()}
}

func scimEvent(ctx context.Context, next app.Server, tx dialect.Driver, tenant pdid.Id, kind string, item *app.ScimDeactivation) error {
	st, err := pd.Past(next, tx, audit.Contents{})
	if err != nil {
		return err
	}
	_, _, err = past.Begin(scimPastContext(ctx, tenant), st, scimItemEvent(kind, item))
	return err
}

func (s Core) recordScim(ctx context.Context, tenant pdid.Id, kind, reason string, change *app.ScimChange) error {
	st, err := pd.Past(s.Next(), s.tx, audit.Contents{})
	if err != nil {
		return err
	}
	_, _, err = past.Begin(scimPastContext(ctx, tenant), st, past.Event{
		Kind: "scim." + kind, Subject: tenant, Reason: reason, Value: change,
	})
	return err
}

// The aggregate view pages identifiers before reading reasons. An individual
// review has a short timeline. Both reads go through Past so reading reasons
// participates in the access record, even outside the generated services.
func (s coreTenant) ScimHistory(ctx context.Context, req *app.TenantScimHistoryRequest) (*app.ScimHistoryPage, error) {
	tenant, err := s.scimTenant(ctx, req.GetRef(), app.TenantService_ScimHistory_FullMethodName)
	if err != nil {
		return nil, err
	}
	drv := s.scimDriver()
	if drv == nil {
		return nil, status.Error(codes.FailedPrecondition, "SCIM history needs a database")
	}
	db := ent.NewClient(ent.Driver(drv))
	st, err := pd.Past(s.Next(), drv, audit.Contents{})
	if err != nil {
		return nil, err
	}
	var rows []past.EventRow
	offset, err := scimOffset(req.GetPage())
	if err != nil {
		return nil, err
	}
	scoped := scimPastContext(ctx, tenant)
	if len(req.GetReview()) > 0 {
		id, err := sentId(req.GetReview())
		if err != nil || id.Domain() != pd.ScimDeactivationDomain {
			return nil, status.Error(codes.InvalidArgument, "review: name a SCIM review")
		}
		ok, err := db.ScimDeactivation.Query().Where(scimdeactivation.TenantId(tenant.Uuid()), scimdeactivation.Id(id.Uuid()), scimdeactivation.DateErasedIsNil()).Exist(ctx)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, status.Error(codes.NotFound, "no such review in this tenant")
		}
		lines, err := past.Timeline(scoped, st, id, past.Known{})
		if err != nil {
			return nil, err
		}
		for _, line := range lines[min(len(lines), offset):] {
			if line.Statement == nil && line.Event != nil {
				rows = append(rows, *line.Event)
				if len(rows) > scimPageSize {
					break
				}
			}
		}
	} else {
		ids, err := db.Event.Query().Where(event.TenantId(tenant.Uuid()), event.KindHasPrefix("scim.")).
			Order(ent.Desc(event.FieldDateCreated, event.FieldId)).Offset(offset).Limit(scimPageSize + 1).Ids(ctx)
		if err != nil {
			return nil, err
		}
		if len(ids) > 0 {
			query := past.EventQuery{}
			for _, id := range ids {
				query.Ids = append(query.Ids, pdid.Id(id))
			}
			rows, err = past.Events(scoped, st, query)
			if err != nil {
				return nil, err
			}
			slices.Reverse(rows)
		}
	}
	out := app.ScimHistoryPage_builder{More: len(rows) > scimPageSize}
	for _, row := range rows[:min(len(rows), scimPageSize)] {
		if row.Tenant != tenant || !strings.HasPrefix(row.Kind, "scim.") {
			continue
		}
		d := &app.ScimChange{}
		if err := row.Value.UnmarshalTo(d); err != nil {
			return nil, err
		}
		entry := app.ScimEntry_builder{
			Id: row.Id.Bytes(), Kind: row.Kind, Reason: row.Reason, DateCreated: timestamppb.New(row.Recorded),
			Review: d.GetReview(), Holder: d.GetHolder(), Trigger: d.GetTrigger(), Action: d.GetAction(), Affected: d.GetAffected(),
		}
		if !row.Actor.IsZero() {
			entry.Actor = row.Actor.Bytes()
		}
		if !row.Cause.IsZero() {
			entry.Parent = row.Cause.Bytes()
		}
		out.Events = append(out.Events, entry.Build())
	}
	return out.Build(), nil
}

func scimOffset(page uint32) (int, error) {
	if page > 1000000 {
		return 0, status.Error(codes.InvalidArgument, "page: out of range")
	}
	return int(page) * scimPageSize, nil
}

func (s Core) scimDriver() dialect.Driver {
	if s.tx != nil {
		return s.tx
	}
	return s.drv
}
