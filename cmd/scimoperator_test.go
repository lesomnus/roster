package cmd_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent/audit"
	"github.com/lesomnus/roster/internal/ent/event"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
)

func TestOnlyAnOperatorControlsScimRecovery(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	tenants := app.NewTenantServiceClient(served(t, b.Server))
	admin := b.holder(t, ctx, b.Contoso, core.Administers)
	b.sets(t, ctx, admin, routedPassword)
	as := asOverTheWire(ctx, admin)
	ref := app.TenantById(b.Contoso.Bytes())

	view, err := tenants.ScimProtection(as, app.TenantScimProtectionRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	x.Len(view.GetRecovery(), 1)
	x.True(view.GetRecovery()[0].GetEligible())
	for _, action := range []string{"designate", "drill", "remove", "suspend"} {
		_, err := tenants.RecoverScim(as, app.TenantRecoverScimRequest_builder{
			Ref: ref, Revision: view.GetRevision(), Action: action, Holder: admin.Bytes(), Reason: "a tenant decision",
		}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%s reached a deployment operation", action)
	}
	_, err = tenants.ScimProtection(as, app.TenantScimProtectionRequest_builder{
		Ref: app.TenantById(b.Fabrikam.Bytes()),
	}.Build())
	x.Equal(codes.NotFound, status.Code(err))
}

// Use the real control-plane listener for every decision. The deployment
// operator can act even when the last administrator cannot reach the tenant.
func TestAnOperatorRecoversScimWithoutTenantSignIn(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, c, out := adminDeployment(t, nil)
	conn, as := adminPort(t, s, c, out)
	tenants := app.NewTenantServiceClient(conn)
	tn, err := tenants.Add(as, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	other, err := tenants.Add(as, app.TenantAddRequest_builder{Alias: "fabrikam"}.Build())
	x.NoError(err)
	b := &built{Server: s, Contoso: mustId(t, tn.GetId())}
	dir := b.directory(t, ctx)
	h, err := b.provision(dir, "erin", erinOid, "")
	x.NoError(err)
	erin := mustId(t, h.GetId())
	role := mustId(t, b.everything(t, ctx, b.Contoso).GetId())
	b.binds(t, erin, role, nil)
	read := func() *app.ScimOverview {
		t.Helper()
		v, err := tenants.ScimProtection(as, app.TenantScimProtectionRequest_builder{Ref: tn.Ref()}.Build())
		x.NoError(err)
		return v
	}
	act := func(at *app.TenantRef, action string, revision uint32, reason string) error {
		_, err := tenants.RecoverScim(as, app.TenantRecoverScimRequest_builder{
			Ref: at, Revision: revision, Action: action, Holder: erin.Bytes(), Reason: reason,
		}.Build())
		return err
	}

	first := read().GetRevision()
	x.Equal(codes.NotFound, status.Code(act(other.Ref(), "designate", first, "wrong customer")))
	x.Equal(codes.FailedPrecondition, status.Code(act(tn.Ref(), "designate", first, "no independent sign-in")))
	b.sets(t, ctx, erin, routedPassword)
	x.Equal(codes.InvalidArgument, status.Code(act(tn.Ref(), "designate", first, "  ")))
	x.NoError(act(tn.Ref(), "designate", first, "backup for the directory"))
	x.Equal(codes.Aborted, status.Code(act(tn.Ref(), "drill", first, "old view")))

	view := read()
	x.Len(view.GetRecovery(), 2)
	backup := view.GetRecovery()[0]
	x.Equal(erin.Bytes(), backup.GetHolder())
	x.True(backup.GetDesignated())
	x.True(backup.GetEligible())
	x.True(backup.GetManaged())
	x.Nil(backup.GetDateDrilled(), "a designation proves no successful drill")
	x.NoError(act(tn.Ref(), "drill", view.GetRevision(), "verified local sign-in"))
	x.NotNil(read().GetRecovery()[0].GetDateDrilled())

	// Losing a role invalidates eligibility without lifting protection.
	_, err = s.Ungated.Binding().Erase(ctx, b.bindingOf(t, ctx, erin))
	x.NoError(err)
	backup = read().GetRecovery()[0]
	x.True(backup.GetDesignated())
	x.False(backup.GetEligible())
	_, err = s.Walled.Holder().Deactivate(dir, app.HolderDeactivateRequest_builder{Ref: h.Ref()}.Build())
	x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	view = read()
	x.Nil(view.GetDateHeld(), "protecting one person must not pause the tenant")
	x.Len(view.GetItems(), 1)
	review := view.GetItems()[0]
	x.Equal("recovery", review.GetTrigger())
	_, err = tenants.ReviewScim(as, app.TenantReviewScimRequest_builder{
		Ref: tn.Ref(), Revision: view.GetRevision(), Decision: "approve", TtlSeconds: 600, Reason: "batch",
		Items: []*app.ScimSelection{app.ScimSelection_builder{Id: review.GetId(), Revision: review.GetRevision()}.Build()},
	}.Build())
	x.Equal(codes.FailedPrecondition, status.Code(err))

	// Now the only administrator. The operator has a separate, deliberate
	// way to stop them, even with an outstanding directory request.
	b.binds(t, erin, role, nil)
	admin := b.holder(t, ctx, b.Contoso, core.Administers)
	_, err = s.Ungated.Binding().Erase(ctx, b.bindingOf(t, ctx, admin))
	x.NoError(err)
	was := adminTrail(t, s.Control.Ent)
	const reason = "verified departure by phone"
	x.NoError(act(tn.Ref(), "suspend", read().GetRevision(), reason))
	intents := adminTrailSince(t, s.Control.Ent, was)
	x.Len(intents, 1)
	intent := intents[0]
	x.Equal(app.TenantService_RecoverScim_FullMethodName, intent.Action)
	x.NotEmpty(intent.TraceId)
	operator, err := s.Control.Ent.Holder.Get(ctx, intent.ActorId)
	x.NoError(err)
	x.Equal("admin", operator.Alias)
	ev, err := s.Ent.Event.Query().Where(event.Kind("scim.suspended")).Only(ctx)
	x.NoError(err)
	x.Equal(b.Contoso.Uuid(), ev.TenantId)
	x.Equal(&intent.ActorId, ev.ActorId)
	x.Equal(intent.TraceId, ev.TraceId)
	x.Equal(reason, ev.Reason)
	changed, err := s.Ent.Audit.Query().Where(audit.ObjectId(erin.Uuid()), audit.TraceId(intent.TraceId)).Exist(ctx)
	x.NoError(err)
	x.True(changed, "the suspension, its event and the operator's intent share a trace")

	after := read()
	x.Zero(after.GetHeld())
	x.Zero(after.GetCount(), "a manual suspension consumed a volume slot")
	x.Equal("stale", after.GetItems()[0].GetState())
	_, err = s.Walled.Holder().Activate(dir, app.HolderActivateRequest_builder{Ref: h.Ref()}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err), "the directory lifted an operator's suspension")
	history, err := tenants.ScimHistory(as, app.TenantScimHistoryRequest_builder{Ref: tn.Ref()}.Build())
	x.NoError(err)
	actions := map[string]bool{}
	for _, e := range history.GetEvents() {
		actions[e.GetKind()] = true
		if e.GetKind() == "scim.suspended" {
			x.Equal(pdid.Id(intent.ActorId).Bytes(), e.GetActor())
			x.Equal(reason, e.GetReason())
			x.Equal(erin.Bytes(), e.GetHolder())
		}
	}
	for _, kind := range []string{"scim.designated", "scim.drilled", "scim.suspended"} {
		x.Contains(actions, kind)
	}
	_, err = tenants.ScimHistory(as, app.TenantScimHistoryRequest_builder{Ref: other.Ref(), Review: review.GetId()}.Build())
	x.Equal(codes.NotFound, status.Code(err))
	// A designation can outlive the holder. An operator can still
	// remove it from this tenant alone.
	_, err = s.Ungated.Holder().Erase(ctx, h.Ref())
	x.NoError(err)
	x.Equal(codes.NotFound, status.Code(act(other.Ref(), "remove", first, "wrong customer")))
	x.NoError(act(tn.Ref(), "remove", after.GetRevision(), "replacement needed"))
	x.Empty(read().GetRecovery())
}
