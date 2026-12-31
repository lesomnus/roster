package cmd_test

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"github.com/lesomnus/payday/pdid"
	"github.com/protobuf-orm/ent/dialect"
	"github.com/protobuf-orm/protoc-gen-orm-ent/runtime/enttx"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/ent/event"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/pd"
)

func TestSCIMDecisionAndItsPastCommitTogether(t *testing.T) {
	b, ctx := build(t, keepingRows)
	directory := b.directory(t, ctx)
	x := require.New(t)
	tenant := app.TenantById(b.Contoso.Bytes())
	admin := b.holder(t, ctx, b.Contoso, core.Administers)
	as := framed(ctx, admin, b.Contoso)
	who := make([]*app.Holder, 3)
	for i := range who {
		v, err := b.provision(directory, fmt.Sprintf("leaver-%d", i), fmt.Sprintf("aaaaaa0%d-aaaa-aaaa-aaaa-aaaaaaaaaaaa", i), "")
		x.NoError(err)
		who[i] = v
	}
	deliver := func(i int) error {
		_, err := b.Walled.Holder().Deactivate(directory, app.HolderDeactivateRequest_builder{Ref: who[i].Ref()}.Build())
		return err
	}
	overview := func() *app.ScimOverview {
		v, err := b.Walled.Tenant().ScimProtection(as, app.TenantScimProtectionRequest_builder{Ref: tenant, State: "held"}.Build())
		x.NoError(err)
		return v
	}
	history := func(id []byte) []*app.ScimEntry {
		h, err := b.Walled.Tenant().ScimHistory(as, app.TenantScimHistoryRequest_builder{Ref: tenant, Review: id}.Build())
		x.NoError(err)
		return h.GetEvents()
	}
	x.NoError(deliver(0))
	for _, i := range []int{1, 2, 1} {
		x.Equal(codes.FailedPrecondition, status.Code(deliver(i)))
	}
	held := overview()
	x.NotNil(held.GetDateHeld())
	x.EqualValues(2, held.GetHeld())
	x.EqualValues(1, held.GetCount())
	x.Len(held.GetItems(), 2)
	first := held.GetItems()[0]
	request := app.TenantReviewScimRequest_builder{
		Ref: tenant, Revision: held.GetRevision(), Decision: "approve", TtlSeconds: 600, Reason: "two confirmed departures",
	}
	for _, item := range held.GetItems() {
		request.Items = append(request.Items, app.ScimSelection_builder{Id: item.GetId(), Revision: item.GetRevision()}.Build())
	}
	// Make a valid decision inside an outer operation, then lose the entire
	// transaction. Neither the approvals nor their parent event may survive.
	drv, tx, err := dialect.BeginTx(ctx, b.Drv)
	x.NoError(err)
	inside, err := enttx.Rebind(b.Ungated, drv)
	x.NoError(err)
	_, writeErr := inside.Tenant().ReviewScim(ctx, request.Build())
	x.NoError(tx.Rollback())
	x.NoError(writeErr)
	x.EqualValues(2, overview().GetHeld())
	x.Equal(0, b.Ent.Event.Query().Where(event.KindIn("scim.reviewed", "scim.approved")).CountX(ctx))

	_, err = b.Walled.Tenant().ReviewScim(as, request.Build())
	x.NoError(err)
	x.EqualValues(2, overview().GetApproved())
	x.EqualValues(1, overview().GetCount())
	_, err = b.Walled.Tenant().ReviewScim(as, request.Build())
	x.Equal(codes.Aborted, status.Code(err))
	var batch *app.ScimEntry
	var approvals []*app.ScimEntry
	for _, v := range history(nil) {
		switch v.GetKind() {
		case "scim.reviewed":
			x.Nil(batch)
			batch = v
			x.EqualValues(2, batch.GetAffected())
			x.Equal("two confirmed departures", batch.GetReason())
			x.Equal(admin.Bytes(), batch.GetActor())
		case "scim.approved":
			x.Empty(v.GetReason())
			approvals = append(approvals, v)
		}
	}
	x.NotNil(batch)
	x.Len(approvals, 2)
	for _, a := range approvals {
		x.Equal(batch.GetId(), a.GetParent())
	}
	x.NoError(deliver(1))
	x.NoError(deliver(1))
	x.EqualValues(1, overview().GetApproved())
	x.EqualValues(2, overview().GetCount())
	var applied []byte
	for _, item := range held.GetItems() {
		if bytes.Equal(item.GetHolder(), who[1].GetId()) {
			applied = item.GetId()
		}
	}
	x.NotEmpty(applied)
	lines := history(applied)
	x.GreaterOrEqual(len(lines), 3)
	x.Equal("scim.applied", lines[0].GetKind())
	x.Empty(lines[0].GetParent())
	x.Equal("scim.approved", lines[1].GetKind())
	x.Equal(batch.GetId(), lines[1].GetParent())
	x.Equal(0, b.Ent.Fact.Query().CountX(ctx))
	// A different tenant cannot obtain a timeline, even with a real review
	// ID and a grant over its own entire tenant.
	other := framed(ctx, b.holder(t, ctx, b.Fabrikam, core.Administers), b.Fabrikam)
	_, err = b.Walled.Tenant().ScimHistory(other, app.TenantScimHistoryRequest_builder{Ref: app.TenantById(b.Fabrikam.Bytes()), Review: first.GetId()}.Build())
	x.Equal(codes.NotFound, status.Code(err))
	_, err = b.Walled.Tenant().ScimProtection(other, app.TenantScimProtectionRequest_builder{Ref: tenant}.Build())
	x.Error(err)
	_, err = b.Walled.Tenant().ReviewScim(other, request.Build())
	x.Error(err)

	// Nobody retries the other approval. A second expiry pass has no
	// successful change to record and neither pass clears the hold.
	item := overview().GetItems()[0]
	row := b.Ent.ScimDeactivation.GetX(ctx, pdid.Id(item.GetId()).Uuid())
	row.Data.SetDateExpired(timestamppb.New(time.Now().Add(-time.Second)))
	row.Update().SetData(row.Data).SaveX(ctx)
	sink, err := pd.NewSink(b.Ent, bare.WithMinter(pd.Minter()))
	x.NoError(err)
	for range 2 {
		x.NoError(core.ExpireScim(ctx, sink, b.Drv, cmd.Locking(b.Ent)))
	}
	x.EqualValues(0, overview().GetApproved())
	x.NotNil(overview().GetDateHeld())
	x.Equal(1, b.Ent.Event.Query().Where(event.Kind("scim.expired")).CountX(ctx))
	x.Equal("scim.expired", history(item.GetId())[0].GetKind())
}

func TestSCIMInspectionAloneCannotChangePolicyOrReview(t *testing.T) {
	b, ctx := build(t)
	who := b.holder(t, ctx, b.Contoso, "review-reader")
	b.binds(t, who, b.role(t, ctx, "review-reader", app.TenantService_ScimProtection_FullMethodName), nil)
	as := framed(ctx, who, b.Contoso)
	at := app.TenantById(b.Contoso.Bytes())
	view, err := b.Walled.Tenant().ScimProtection(as, app.TenantScimProtectionRequest_builder{Ref: at}.Build())
	require.NoError(t, err)
	_, err = b.Walled.Tenant().ConfigureScim(as, app.TenantConfigureScimRequest_builder{Ref: at, Revision: view.GetRevision(), Policy: view.GetPolicy(), Reason: "no grant"}.Build())
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = b.Walled.Tenant().ScimHistory(as, app.TenantScimHistoryRequest_builder{Ref: at}.Build())
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = b.Walled.Tenant().ReviewScim(as, app.TenantReviewScimRequest_builder{Ref: at, Revision: view.GetRevision(), Decision: "resume", Reason: "no grant"}.Build())
	require.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = b.Ungated.Event().List(ctx, &app.EventListRequest{})
	require.Equal(t, codes.Unimplemented, status.Code(err))
	_, err = b.Ungated.ScimDeactivation().List(ctx, &app.ScimDeactivationListRequest{})
	require.Equal(t, codes.Unimplemented, status.Code(err))
}
