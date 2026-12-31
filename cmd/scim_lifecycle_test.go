package cmd_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/anypb"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/spin"
	"github.com/lesomnus/payday/trail"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/scimdeactivation"
	"github.com/lesomnus/roster/internal/ent/scimprotection"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/expire"
	"github.com/lesomnus/roster/server/forget"
	"github.com/lesomnus/roster/server/pd"
)

// A pass runs immediately. Wait for the relevant commit before stopping it.
func passScimHistory(t *testing.T, s *cmd.Server, done func() bool) {
	t.Helper()
	for _, v := range s.Spin {
		name, ok := v.(spin.Named)
		if !ok || name.SpinName() != "roster.scim.history" {
			continue
		}
		ctx, cancel := context.WithCancel(t.Context())
		over := make(chan struct{})
		go func() {
			defer close(over)
			_ = v.(spin.Spinner).Spin(ctx)
		}()
		defer func() { cancel(); <-over }()
		require.Eventually(t, done, 10*time.Second, 10*time.Millisecond)
		return
	}
	t.Fatal("the data plane has no SCIM history pass")
}

func reviewAt(t *testing.T, db *ent.Client, tenant, who pdid.Id, state string, at time.Time) pdid.Id {
	t.Helper()
	id := pdid.New(pd.ScimDeactivationDomain)
	req := db.ScimDeactivation.Create().SetId(id.Uuid()).SetTenantId(tenant.Uuid()).
		SetHolderId(who.Uuid()).SetConnectionId(pdid.New(pd.ConnectionDomain).Uuid()).
		SetState(state).SetDateUpdated(at).SetDateCreated(at).SetData(&app.ScimDecision{})
	if state == "applied" {
		req.SetDateApplied(at)
	}
	_, err := req.Save(t.Context())
	require.NoError(t, err)
	return id
}

func reviewEvent(t *testing.T, db *ent.Client, tenant, who, parent pdid.Id, reason string, at time.Time) pdid.Id {
	t.Helper()
	kind := "scim.reviewed"
	change := app.ScimChange_builder{Affected: 2}
	if who != pdid.Nil {
		kind = "scim.approved"
		change.Holder = who.Bytes()
		change.Affected = 1
	}
	value, err := anypb.New(change.Build())
	require.NoError(t, err)
	id := pdid.New(pd.EventDomain)
	req := db.Event.Create().SetId(id.Uuid()).SetTenantId(tenant.Uuid()).SetKind(kind).
		SetDateUpdated(at).SetDateCreated(at).SetDateOccurred(at).
		SetSubjectId(tenant.Uuid()).SetReason(reason).SetValue(value)
	if parent != pdid.Nil {
		req.SetCauseId(parent.Uuid())
	}
	_, err = req.Save(t.Context())
	require.NoError(t, err)
	return id
}

func TestSCIMRetentionKeepsPendingReviewsAndTheCountingWindow(t *testing.T) {
	b, ctx := build(t, func(c *cmd.Config) {
		c.Audit = config.AuditConfig{Retain: time.Hour, Discard: true}
	})
	x := require.New(t)
	x.Contains(loops(b.Spin), "roster.scim")
	now := time.Now().UTC()
	old := now.Add(-48 * time.Hour)
	held := reviewAt(t, b.Ent, b.Contoso, b.ContosoUser, "held", old)
	approved := reviewAt(t, b.Ent, b.Contoso, b.ContosoUser, "approved", old)
	recent := reviewAt(t, b.Ent, b.Contoso, b.ContosoUser, "applied", now.Add(-23*time.Hour))
	stale := reviewAt(t, b.Ent, b.Contoso, b.ContosoUser, "stale", old)
	other := b.holder(t, ctx, b.Fabrikam, "held")
	protected := reviewAt(t, b.Ent, b.Fabrikam, other, "discarded", old)
	x.NoError(forget.Hold(ctx, b.Ungated, b.Fabrikam, "case 123"))
	underHold := reviewEvent(t, b.Ent, b.Fabrikam, other, pdid.Nil, "retain", old)
	past := reviewEvent(t, b.Ent, b.Contoso, b.ContosoUser, pdid.Nil, "old", old)
	parent := reviewEvent(t, b.Ent, b.Contoso, pdid.Nil, pdid.Nil, "batch", old)
	child := reviewEvent(t, b.Ent, b.Contoso, b.ContosoUser, parent, "", now)

	n, err := expire.SCIM(ctx, b.Ent, audit.Contents{}, 0, now)
	x.NoError(err)
	x.Zero(n, "the default lifetime is forever")
	passScimHistory(t, b.Server, func() bool {
		_, err := b.Ent.Event.Get(ctx, past.Uuid())
		return ent.IsNotFound(err)
	})
	_, err = b.Ent.ScimDeactivation.Get(ctx, stale.Uuid())
	x.True(ent.IsNotFound(err))
	for _, id := range []pdid.Id{held, approved, recent, protected} {
		_, err := b.Ent.ScimDeactivation.Get(ctx, id.Uuid())
		x.NoError(err)
	}
	for _, id := range []pdid.Id{underHold, parent, child} {
		_, err := b.Ent.Event.Get(ctx, id.Uuid())
		x.NoError(err)
	}

	x.NoError(forget.Lift(ctx, b.Ungated, b.Fabrikam))
	n, err = expire.SCIM(ctx, b.Ent, audit.Contents{}, time.Hour, now.Add(2*time.Hour))
	x.NoError(err)
	x.Equal(2, n)
	n, err = expire.SCIM(ctx, b.Ent, audit.Contents{}, time.Hour, now.Add(2*time.Hour))
	x.NoError(err)
	x.Zero(n)
}

func TestSCIMForgetRemovesTheReviewAndRedactsTheSharedReasonAfterAHold(t *testing.T) {
	b, ctx := build(t)
	x := require.New(t)
	who := b.ContosoUser
	other := b.holder(t, ctx, b.Contoso, "retained")
	now := time.Now().UTC()
	reviewAt(t, b.Ent, b.Contoso, who, "approved", now)
	protection := pdid.New(pd.ScimProtectionDomain)
	control := app.ScimControl_builder{Revision: 4, Recovery: []*app.ScimDesignation{
		app.ScimDesignation_builder{Holder: who.Bytes()}.Build(),
		app.ScimDesignation_builder{Holder: other.Bytes()}.Build(),
	}}.Build()
	_, err := b.Ent.ScimProtection.Create().SetId(protection.Uuid()).SetTenantId(b.Contoso.Uuid()).
		SetData(control).SetDateUpdated(now).SetDateCreated(now).Save(ctx)
	x.NoError(err)
	parent := reviewEvent(t, b.Ent, b.Contoso, pdid.Nil, pdid.Nil, "batch", now)
	child := reviewEvent(t, b.Ent, b.Contoso, who, parent, "", now)
	direct := reviewEvent(t, b.Ent, b.Contoso, who, pdid.Nil, "single", now)
	unrelated := reviewEvent(t, b.Ent, b.Contoso, other, pdid.Nil, "other", now)
	x.NoError(forget.Hold(ctx, b.Ungated, b.Contoso, "case 124"))
	_, err = forget.Forget(ctx, b.Ent, b.Assets, who, forget.Held(trail.Policy{}, b.Ent), audit.Contents{}, b.Queue)
	x.NoError(err)
	n, err := b.Ent.ScimDeactivation.Query().Where(scimdeactivation.HolderId(who.Uuid())).Count(ctx)
	x.NoError(err)
	x.Zero(n)
	v, err := b.Ent.ScimProtection.Query().Where(scimprotection.TenantId(b.Contoso.Uuid())).Only(ctx)
	x.NoError(err)
	x.EqualValues(5, v.Data.GetRevision())
	x.Len(v.Data.GetRecovery(), 1)
	x.Equal(other.Bytes(), v.Data.GetRecovery()[0].GetHolder())
	reason := func(id pdid.Id) string {
		r, err := b.Ent.Event.Get(ctx, id.Uuid())
		x.NoError(err)
		return r.Reason
	}
	x.Equal("batch", reason(parent))
	x.Equal("single", reason(direct))
	x.NoError(forget.Lift(ctx, b.Ungated, b.Contoso))
	passScimHistory(t, b.Server, func() bool {
		v, err := b.Ent.Event.Get(ctx, parent.Uuid())
		return err == nil && v.Reason == ""
	})
	x.Empty(reason(direct))
	x.Empty(reason(child))
	x.Equal("other", reason(unrelated))

	_, err = forget.Forget(ctx, b.Ent, b.Assets, other, forget.Held(trail.Policy{}, b.Ent), audit.Contents{}, b.Queue)
	x.NoError(err)
	x.Empty(reason(unrelated))
}

func TestDestroyTenantAlsoDestroysSCIMReviewsAndHistory(t *testing.T) {
	b, ctx := build(t)
	x := require.New(t)
	now := time.Now().UTC()
	other := b.holder(t, ctx, b.Fabrikam, "other")
	kept := reviewEvent(t, b.Ent, b.Fabrikam, other, pdid.Nil, "other", now)
	reviewAt(t, b.Ent, b.Contoso, b.ContosoUser, "held", now)
	reviewEvent(t, b.Ent, b.Contoso, b.ContosoUser, pdid.Nil, "case", now)
	_, err := b.Ent.ScimProtection.Create().SetId(pdid.New(pd.ScimProtectionDomain).Uuid()).SetTenantId(b.Contoso.Uuid()).
		SetData(&app.ScimControl{}).SetDateCreated(now).SetDateUpdated(now).Save(ctx)
	x.NoError(err)
	closes(t, ctx, b.Ungated, b.Contoso)
	_, err = forget.DestroyTenant(ctx, b.Ent, b.Assets, b.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.NoError(err)
	for kind, n := range under(t, ctx, b.Ent, b.Contoso) {
		x.Zero(n, kind)
	}
	_, err = b.Ent.Event.Get(ctx, kept.Uuid())
	x.NoError(err)
}
