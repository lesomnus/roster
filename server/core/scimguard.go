package core

import (
	"context"
	"net/url"
	"time"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/identity"
	"github.com/lesomnus/roster/internal/ent/scimdeactivation"
	app "github.com/lesomnus/roster/rstr"
)

// scimVolume counts people, including those already suspended or deleted by
// SCIM. The connection says who is managed today. The numerator belongs to
// the tenant, so replacing the connection cannot reset it. A reactivation and
// another departure of the same person use just one place in the window.
func scimVolume(ctx context.Context, next app.Server, tx dialect.Driver, tenant, connection, target pdid.Id,
	policy *app.ScimPolicy, now time.Time,
) (population, count, limit uint32, counted bool, err error) {
	if tx == nil {
		err = status.Error(codes.FailedPrecondition, "SCIM protection needs the tenant's database")
		return
	}
	db := ent.NewClient(ent.Driver(tx))
	if connection != pdid.Nil {
		c, e := directoryConnection(ctx, next, tenant.Bytes(), connection.Bytes())
		if e != nil {
			err = e
			return
		}
		n, e := db.Identity.Query().Where(
			identity.TenantId(tenant.Uuid()), identity.Provider(c.GetName()), identity.DateErasedIsNil(),
			identity.HasHolderWith(holder.TenantId(tenant.Uuid()), holder.DateErasedIsNil()),
		).Unique(true).Select(identity.FieldHolderId).Count(ctx)
		if e != nil {
			err = e
			return
		}
		population = uint32(n)
	}
	since := now.Add(-time.Duration(policy.GetWindowSeconds()) * time.Second)
	recent := db.ScimDeactivation.Query().Where(
		scimdeactivation.TenantId(tenant.Uuid()), scimdeactivation.DateErasedIsNil(),
		scimdeactivation.DateAppliedGT(since),
	)
	n, err := recent.Clone().Unique(true).Select(scimdeactivation.FieldHolderId).Count(ctx)
	if err != nil {
		return
	}
	count = uint32(n)
	// Round down, with one routine departure still possible in a small tenant.
	limit = min(policy.GetMaximum(), max(1, uint32(uint64(population)*uint64(policy.GetPercent())/100)))
	if target != pdid.Nil && count >= limit {
		counted, err = recent.Where(scimdeactivation.HolderId(target.Uuid())).Exist(ctx)
	}
	return
}

// scimPending reads behind the holder and tenant locks when deciding a
// change. Changing the action or the connection supersedes the old request.
func scimPending(ctx context.Context, next app.Server, tenant pdid.Id, who []byte) (*app.ScimDeactivation, error) {
	filter := func(state string) *app.ScimDeactivationFilter {
		return app.ScimDeactivationFilter_builder{
			Tenant: app.TenantById(tenant.Bytes()), HolderId: who, State: &state,
		}.Build()
	}
	vs, err := next.ScimDeactivation().List(ctx, app.ScimDeactivationListRequest_builder{
		Filters: []*app.ScimDeactivationFilter{filter("held"), filter("approved")}, Size: 2,
	}.Build())
	if err != nil {
		return nil, err
	}
	switch len(vs.GetItems()) {
	case 0:
		return nil, nil
	case 1:
		return vs.GetItems()[0], nil
	default:
		return nil, status.Error(codes.FailedPrecondition, "more than one pending SCIM departure for this holder")
	}
}

// scimCurrent checks a selection against the rows as they stand at review
// time. A later directory request must pass the same check under both locks.
func scimCurrent(ctx context.Context, next app.Server, tenant pdid.Id, v *app.ScimDeactivation, control *app.ScimControl) (bool, error) {
	h, err := next.Holder().Get(ctx, directoryStanding(app.HolderById(v.GetHolderId())))
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !bytesEq(h.GetTenant().GetId(), tenant.Bytes()) || h.HasDateDisabled() {
		return false, nil
	}
	c, err := next.Connection().Get(ctx, app.ConnectionGetRequest_builder{
		Ref: app.ConnectionById(v.GetConnectionId()),
		Select: app.ConnectionSelect_builder{
			Tenant: &app.TenantSelect{}, Name: z.Ptr(true), Provisions: z.Ptr(true), DateUpdated: z.Ptr(true),
		}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !bytesEq(c.GetTenant().GetId(), tenant.Bytes()) || !c.GetProvisions() {
		return false, nil
	}
	link, err := next.Identity().Get(ctx, app.IdentityGetRequest_builder{
		Ref: app.IdentityById(v.GetData().GetIdentityId()),
		Select: app.IdentitySelect_builder{
			Holder: &app.HolderSelect{}, Provider: z.Ptr(true), DateUpdated: z.Ptr(true),
		}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return bytesEq(link.GetHolder().GetId(), h.GetId()) && link.GetProvider() == c.GetName() &&
		scimMatches(v, control, h, c, link), nil
}

func scimMatches(v *app.ScimDeactivation, control *app.ScimControl, h *app.Holder, c *app.Connection, link *app.Identity) bool {
	d := v.GetData()
	return d.GetPolicyRevision() == control.GetRevision() &&
		bytesEq(v.GetHolderId(), h.GetId()) && bytesEq(v.GetConnectionId(), c.GetId()) && bytesEq(d.GetIdentityId(), link.GetId()) &&
		d.GetHolderVersion().AsTime().Equal(h.GetDateUpdated().AsTime()) &&
		d.GetConnectionVersion().AsTime().Equal(c.GetDateUpdated().AsTime()) &&
		d.GetIdentityVersion().AsTime().Equal(link.GetDateUpdated().AsTime())
}

// guardSCIM is called only with the holder and tenant locked in that order,
// after verifying the directory still speaks for the holder. A non-nil
// answer commits the review without writing the holder. An error rolls back
// both. Approval alone changes nothing here until a fresh request matches.
func (s Core) guardSCIM(ctx context.Context, account *directoryAccount, patch *app.HolderPatchRequest_builder) (*app.ScimDeactivation, error) {
	next := s.Next()
	tenant, h := account.tenant, account.holder
	pending, err := scimPending(ctx, next, tenant, h.GetId())
	if err != nil {
		return nil, err
	}
	if patch == nil || patch.DateDisabled == nil {
		// A correction to active also withdraws a held departure. An
		// already disabled person, including one disabled by hand, costs
		// no place in the window.
		if pending != nil {
			_, err = s.scimTransition(ctx, tenant, pending, "stale", nil)
		}
		return nil, err
	}

	c, link := account.connection, account.identity
	action := "deactivate"
	if *patch.DirectoryStanding == app.DirectoryStanding_DIRECTORY_STANDING_DELETED {
		action = "delete"
	}
	protection, err := scimControl(ctx, next, tenant)
	if err != nil {
		return nil, err
	}
	control := protection.GetData()
	who := pdid.Id(h.GetId())
	protect := ""
	if scimDesignated(control, who) {
		protect = "recovery"
	} else if last, err := s.lastAdmin(ctx, s.tx, tenant, who); err != nil {
		return nil, err
	} else if last {
		protect = "last_admin"
	}
	now := time.Now().UTC()
	seen := timestamppb.New(now)
	if pending != nil {
		d := pending.GetData()
		var resolved string
		switch {
		case d.GetAction() != action || !scimMatches(pending, control, h, c, link):
			resolved = "stale"
		case pending.GetState() == "approved" && !now.Before(d.GetDateExpired().AsTime()):
			resolved = "expired"
		case protect != "" && (pending.GetState() == "approved" || d.GetTrigger() != protect):
			resolved = "stale"
		case protect == "" && (d.GetTrigger() == "last_admin" || d.GetTrigger() == "recovery"):
			resolved = "stale"
		default:
			d.SetDateSeen(seen)
			d.SetRetries(d.GetRetries() + 1)
			if pending.GetState() == "approved" {
				_, err = s.scimTransition(ctx, tenant, pending, "applied", seen)
				return nil, err
			}
			// Only retry metadata changed. Keep the selected revision and
			// send neither a second event nor a second alert.
			return next.ScimDeactivation().Patch(ctx, app.ScimDeactivationPatchRequest_builder{
				Ref: pending.Ref(), DateUpdated: pending.GetDateUpdated(), Data: d,
			}.Build())
		}
		if _, err := s.scimTransition(ctx, tenant, pending, resolved, nil); err != nil {
			return nil, err
		}
	}

	population, count, limit, counted, err := scimVolume(ctx, next, s.tx, tenant, pdid.Id(c.GetId()), who, control.GetPolicy(), now)
	if err != nil {
		return nil, err
	}
	add := app.ScimDeactivationAddRequest_builder{
		Tenant: app.TenantById(tenant.Bytes()), HolderId: h.GetId(), ConnectionId: c.GetId(), State: "held",
	}
	trigger := protect
	switch {
	case protect != "":
		// A protected request alone must not stop other offboarding.
	case control.HasDateHeld():
		trigger = "hold"
	case count >= limit && !counted:
		trigger = "volume"
		control.SetDateHeld(seen)
		if err := saveScimControl(ctx, next, tenant, protection); err != nil {
			return nil, err
		}
	default:
		trigger = "ordinary"
		add.State, add.DateApplied = "applied", seen
	}
	add.Data = app.ScimDecision_builder{
		Revision: 1, Action: action, Trigger: trigger, DateSeen: seen,
		Population: population, Count: count, Limit: limit, PolicyRevision: control.GetRevision(),
		HolderVersion: h.GetDateUpdated(), ConnectionVersion: c.GetDateUpdated(),
		IdentityId: link.GetId(), IdentityVersion: link.GetDateUpdated(),
	}.Build()
	item, err := next.ScimDeactivation().Add(ctx, add.Build())
	if err != nil {
		return nil, err
	}
	if trigger == "volume" {
		if err := scimEvent(ctx, next, s.tx, tenant, "tripped", item); err != nil {
			return nil, err
		}
	}
	if err := scimEvent(ctx, next, s.tx, tenant, add.State, item); err != nil {
		return nil, err
	}
	if add.State == "held" {
		return item, nil
	}
	return nil, nil
}

func (s Core) scimTransition(ctx context.Context, tenant pdid.Id, v *app.ScimDeactivation, state string, applied *timestamppb.Timestamp) (*app.ScimDeactivation, error) {
	d := v.GetData()
	d.SetRevision(d.GetRevision() + 1)
	item, err := s.Next().ScimDeactivation().Patch(ctx, app.ScimDeactivationPatchRequest_builder{
		Ref: v.Ref(), DateUpdated: v.GetDateUpdated(), State: &state, Data: d, DateApplied: applied,
	}.Build())
	if err != nil {
		return nil, err
	}
	return item, scimEvent(ctx, s.Next(), s.tx, tenant, state, item)
}

// A held departure can leave access in place. Alert once, after the review
// and its event are durable. The directory receives only the review ID.
func scimRefusal(ctx context.Context, tenant pdid.Id, alias string, item *app.ScimDeactivation) error {
	id := pdid.Id(item.GetId()).String()
	if d := item.GetData(); d.GetRetries() == 0 {
		log.From(ctx).WarnContext(ctx, "SCIM suspension held for review, access may remain active",
			"tenant", tenant.String(), "connection", pdid.Id(item.GetConnectionId()).String(),
			"review", id, "trigger", d.GetTrigger(), "action", d.GetAction(),
			"count", d.GetCount(), "limit", d.GetLimit(), "population", d.GetPopulation(),
			"url", "/tenant/@"+url.PathEscape(alias)+"#scim-protection")
	}
	return status.Errorf(codes.FailedPrecondition, "SCIM suspension held for review %s. Check SCIM protection in Tenant settings before retrying", id)
}
