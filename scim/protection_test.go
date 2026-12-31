package scim_test

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/scim"
)

func (d *deployment) limits(t *testing.T, maximum, percent uint32) {
	t.Helper()
	_, err := d.s.Ungated.Tenant().ConfigureScim(t.Context(), rstr.TenantConfigureScimRequest_builder{
		Ref: rstr.TenantById(d.contoso.Bytes()), Revision: 1, Reason: "set an offboarding limit",
		Policy: rstr.ScimPolicy_builder{WindowSeconds: 600, Maximum: maximum, Percent: percent}.Build(),
	}.Build())
	require.NoError(t, err)
}

func (d *deployment) active(t *testing.T, id string, value bool, want int) map[string]any {
	t.Helper()
	code, body, _ := d.call(t, d.key, http.MethodPatch, scim.Base+"/Users/"+id, patchOf(
		map[string]any{"op": "replace", "path": "active", "value": value},
	))
	require.Equal(t, want, code, "%v", body)
	return body
}

func (d *deployment) protection(t *testing.T) *rstr.ScimOverview {
	t.Helper()
	v, err := d.s.Ungated.Tenant().ScimProtection(t.Context(), rstr.TenantScimProtectionRequest_builder{
		Ref: rstr.TenantById(d.contoso.Bytes()),
	}.Build())
	require.NoError(t, err)
	return v
}

func (d *deployment) departure(t *testing.T, id, state string) *rstr.ScimReview {
	t.Helper()
	holder := mustId(t, id)
	for _, item := range d.protection(t).GetItems() {
		if bytes.Equal(item.GetHolder(), holder) && item.GetState() == state {
			return item
		}
	}
	t.Fatalf("no %s review for %s", state, id)
	return nil
}

func (d *deployment) decide(t *testing.T, decision string, items ...*rstr.ScimReview) {
	t.Helper()
	req := rstr.TenantReviewScimRequest_builder{
		Ref: rstr.TenantById(d.contoso.Bytes()), Revision: d.protection(t).GetRevision(),
		Decision: decision, Reason: "checked the source directory",
	}
	if decision == "approve" {
		req.TtlSeconds = 600
	}
	for _, v := range items {
		req.Items = append(req.Items, rstr.ScimSelection_builder{Id: v.GetId(), Revision: v.GetRevision()}.Build())
	}
	_, err := d.s.Ungated.Tenant().ReviewScim(t.Context(), req.Build())
	require.NoError(t, err)
}

// A mistaken scope change reaches the endpoint as independent requests.
// The linked population includes the first departures. An unlinked person
// remains outside the directory's authority even after protection trips.
func TestSCIMScopeChangeAndCorrection(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	d.limits(t, 5, 40)
	at := rstr.TenantById(d.contoso.Bytes())
	local, err := d.s.Ungated.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{Tenant: at, Alias: "local"}.Build())
	x.NoError(err)
	_, err = d.s.Ungated.Email().Add(t.Context(), rstr.EmailAddRequest_builder{Holder: local.Ref(), Address: "local@contoso.example"}.Build())
	x.NoError(err)
	ids := make([]string, 5)
	for i := range ids {
		ids[i] = d.someone(t, fmt.Sprintf("member-%d", i), guid(t))
	}
	d.active(t, ids[0], false, http.StatusOK)
	d.active(t, ids[0], false, http.StatusOK)
	d.active(t, ids[0], true, http.StatusOK)
	d.active(t, ids[0], false, http.StatusOK)
	d.active(t, ids[1], false, http.StatusOK)

	code, body, _ := d.call(t, d.key, http.MethodPatch, scim.Base+"/Users/"+ids[2], patchOf(
		map[string]any{"op": "replace", "path": "displayName", "value": "Changed"},
		map[string]any{"op": "replace", "path": "userName", "value": "new@contoso.example"},
		map[string]any{"op": "replace", "path": "active", "value": false},
	))
	x.Equal(http.StatusConflict, code, "%v", body)
	x.Equal("member-2", d.directory(t, ids[2]).GetDisplayName())
	x.Empty(d.holder(t, ids[2]).GetDirectoryName())
	held := d.departure(t, ids[2], "held")
	x.Equal("volume", held.GetTrigger())
	x.Contains(body["detail"], pdid.Id(held.GetId()).String())
	x.Equal(body["detail"], d.active(t, ids[2], false, http.StatusConflict)["detail"])
	x.EqualValues(1, d.departure(t, ids[2], "held").GetRetries())
	d.active(t, pdid.Id(local.GetId()).String(), false, http.StatusForbidden)

	code, body, _ = d.call(t, d.key, http.MethodPut, scim.Base+"/Users/"+ids[3], map[string]any{
		"userName": "member-3@contoso.example", "displayName": "Changed", "active": false,
	})
	x.Equal(http.StatusConflict, code, "%v", body)
	x.Equal("member-3", d.directory(t, ids[3]).GetDisplayName())
	code, body, _ = d.call(t, d.key, http.MethodDelete, scim.Base+"/Users/"+ids[4], nil)
	x.Equal(http.StatusConflict, code, "%v", body)
	x.Equal("delete", d.departure(t, ids[4], "held").GetAction())

	v := d.protection(t)
	x.NotNil(v.GetDateHeld())
	x.EqualValues(5, v.GetPopulation())
	x.EqualValues(2, v.GetCount(), "two departures by one person use one place")
	x.EqualValues(2, v.GetLimit())
	x.EqualValues(3, v.GetHeld())
	x.Len(v.GetItems(), 6, "three applications and three held requests")
	for _, id := range ids[2:] {
		x.Nil(d.holder(t, id).GetDateDisabled())
	}

	// The same person is still editable while a departure is held.
	code, body, _ = d.call(t, d.key, http.MethodPatch, scim.Base+"/Users/"+ids[2],
		patchOf(map[string]any{"op": "replace", "path": "displayName", "value": "Updated"}))
	x.Equal(http.StatusOK, code, "%v", body)
	x.Equal("Updated", d.directory(t, ids[2]).GetDisplayName())

	_, err = d.s.Ungated.Holder().Disable(t.Context(), rstr.HolderDisableRequest_builder{Ref: d.holder(t, ids[0]).Ref()}.Build())
	x.NoError(err)
	d.active(t, ids[0], true, http.StatusForbidden)
	x.NotNil(d.holder(t, ids[0]).GetDateDisabled())
	d.active(t, ids[1], true, http.StatusOK)
	x.Nil(d.holder(t, ids[1]).GetDateDisabled())
	d.active(t, ids[2], true, http.StatusOK)
	d.departure(t, ids[2], "stale")
	d.decide(t, "discard", d.departure(t, ids[3], "held"), d.departure(t, ids[4], "held"))
	x.NotNil(d.protection(t).GetDateHeld(), "discard does not resume")
	d.decide(t, "resume")
	x.Nil(d.protection(t).GetDateHeld())
	for _, id := range ids[2:] {
		x.Nil(d.holder(t, id).GetDateDisabled(), "nothing was replayed")
	}
}

func TestSCIMCreatesAnInactivePersonWithoutASecondCall(t *testing.T) {
	// Refuse a separate deactivation. A failed call after an active
	// creation used to strand an active account.
	d := stand(t, grpc.ChainUnaryInterceptor(func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if info.FullMethod == rstr.HolderService_Deactivate_FullMethodName {
			return nil, status.Error(codes.Unavailable, "no second call")
		}
		return next(ctx, req)
	}))
	x := require.New(t)
	// The same rule applies while suspensions of existing users are held.
	for i, want := range []codes.Code{codes.OK, codes.FailedPrecondition} {
		id := d.someone(t, fmt.Sprintf("member-%d", i), guid(t))
		_, err := d.s.Ungated.Holder().Deactivate(t.Context(), rstr.HolderDeactivateRequest_builder{
			Ref: d.holder(t, id).Ref(), Connection: d.connection,
		}.Build())
		x.Equal(want, status.Code(err), "%v", err)
	}
	body := erin()
	body["active"] = false
	code, got, _ := d.call(t, d.key, http.MethodPost, scim.Base+"/Users", body)
	x.Equal(http.StatusCreated, code, "%v", got)
	x.Equal(false, got["active"])
	id := got["id"].(string)
	h := d.holder(t, id)
	x.NotNil(h.GetDateDisabled())
	x.Equal(rstr.DirectoryStanding_DIRECTORY_STANDING_INACTIVE, h.GetDirectoryStanding())
	v := d.protection(t)
	x.Len(v.GetItems(), 2)
	x.EqualValues(1, v.GetCount())
	x.EqualValues(1, v.GetHeld())
	d.active(t, id, true, http.StatusOK)
}

func TestSCIMACreateThatFinishesAnExistingPersonHonoursTheHold(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	first := d.someone(t, "first", guid(t))
	id := d.someone(t, "erin", erinOid)
	d.active(t, first, false, http.StatusOK)
	body := erin()
	body["userName"], body["active"] = "another@contoso.example", false
	code, got, _ := d.call(t, d.key, http.MethodPost, scim.Base+"/Users", body)
	x.Equal(http.StatusConflict, code, "%v", got)
	x.Contains(got["detail"], "held for review")
	x.Empty(d.holder(t, id).GetDirectoryName())
	x.Nil(d.holder(t, id).GetDateDisabled())
}

func TestSCIMDeleteCountsAndAHeldChangeCannotMoveBetweenConnections(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	d.limits(t, 1, 100)
	one := d.someone(t, "first", guid(t))
	two := d.someone(t, "second", guid(t))
	code, got, _ := d.call(t, d.key, http.MethodDelete, scim.Base+"/Users/"+one, nil)
	x.Equal(http.StatusNoContent, code, "%v", got)
	d.active(t, two, false, http.StatusConflict)
	v := d.protection(t)
	x.EqualValues(2, v.GetPopulation())
	x.EqualValues(1, v.GetCount())
	x.Equal("delete", d.departure(t, one, "applied").GetAction())
	old := d.departure(t, two, "held")
	_, err := d.s.Ungated.Holder().Deactivate(t.Context(), rstr.HolderDeactivateRequest_builder{
		Ref: d.holder(t, two).Ref(), Connection: pdid.New(pdid.Id(d.connection).Domain()).Bytes(),
	}.Build())
	x.Equal(codes.FailedPrecondition, status.Code(err))
	x.Contains(status.Convert(err).Message(), "connection has changed")
	current := d.departure(t, two, "held")
	x.Equal(old.GetId(), current.GetId())
	x.Zero(current.GetRetries())
}

func TestSCIMApprovalIsUsedByOneMatchingFreshRequest(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	one := d.someone(t, "first", guid(t))
	two := d.someone(t, "second", guid(t))
	d.active(t, one, false, http.StatusOK)
	d.active(t, two, false, http.StatusConflict)
	req := d.departure(t, two, "held")
	d.decide(t, "approve", req)
	x.EqualValues(1, d.protection(t).GetCount())
	x.Nil(d.holder(t, two).GetDateDisabled())
	d.active(t, two, false, http.StatusOK)
	x.Equal(req.GetId(), d.departure(t, two, "applied").GetId())
	x.EqualValues(2, d.protection(t).GetCount())
	d.active(t, two, false, http.StatusOK)
	d.active(t, two, true, http.StatusOK)
	d.active(t, two, false, http.StatusConflict)
	x.NotEqual(req.GetId(), d.departure(t, two, "held").GetId())
	x.Len(d.protection(t).GetItems(), 3)
}

func TestSCIMApprovalCannotFollowADifferentDeparture(t *testing.T) {
	for _, change := range []string{"expiry", "manual suspension", "action", "correction", "policy", "connection"} {
		t.Run(change, func(t *testing.T) {
			d := stand(t)
			x := require.New(t)
			first := d.someone(t, "first", guid(t))
			id := d.someone(t, "second", guid(t))
			d.active(t, first, false, http.StatusOK)
			d.active(t, id, false, http.StatusConflict)
			item := d.departure(t, id, "held")
			d.decide(t, "approve", item)
			resolved := "stale"
			switch change {
			case "expiry":
				// Age the fixture without waiting for a real approval lifetime.
				row, err := d.s.Ent.ScimDeactivation.Get(t.Context(), pdid.Id(item.GetId()).Uuid())
				x.NoError(err)
				row.Data.SetDateExpired(timestamppb.New(time.Now().Add(-time.Minute)))
				x.NoError(row.Update().SetData(row.Data).Exec(t.Context()))
				resolved = "expired"
			case "manual suspension":
				ref := d.holder(t, id).Ref()
				_, err := d.s.Ungated.Holder().Disable(t.Context(), rstr.HolderDisableRequest_builder{Ref: ref}.Build())
				x.NoError(err)
				_, err = d.s.Ungated.Holder().Enable(t.Context(), rstr.HolderEnableRequest_builder{Ref: ref}.Build())
				x.NoError(err)
			case "correction":
				d.active(t, id, true, http.StatusOK)
			case "policy":
				v := d.protection(t)
				_, err := d.s.Ungated.Tenant().ConfigureScim(t.Context(), rstr.TenantConfigureScimRequest_builder{
					Ref: rstr.TenantById(d.contoso.Bytes()), Revision: v.GetRevision(), Reason: "raise the limit",
					Policy: rstr.ScimPolicy_builder{WindowSeconds: 600, Maximum: 8, Percent: 100}.Build(),
				}.Build())
				x.NoError(err)
			case "connection":
				c, err := d.s.Ungated.Connection().Get(t.Context(), rstr.ConnectionGetById(d.connection))
				x.NoError(err)
				_, err = d.s.Ungated.Connection().Patch(t.Context(), rstr.ConnectionPatchRequest_builder{
					Ref: c.Ref(), DateUpdated: c.GetDateUpdated(), ClientId: z.Ptr("another-client"),
				}.Build())
				x.NoError(err)
			}
			if change == "action" {
				code, body, _ := d.call(t, d.key, http.MethodDelete, scim.Base+"/Users/"+id, nil)
				x.Equal(http.StatusConflict, code, "%v", body)
			} else {
				d.active(t, id, false, http.StatusConflict)
			}
			x.Nil(d.holder(t, id).GetDateDisabled())
			x.Equal(item.GetId(), d.departure(t, id, resolved).GetId())
			x.NotEqual(item.GetId(), d.departure(t, id, "held").GetId())
		})
	}
}

// The lock belongs to the database. Neither the last place in a window nor a
// committed hold depends on callers reaching the same server.
func TestSCIMLastPlaceAcrossReplicas(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	ctx := t.Context()
	ids := []string{d.someone(t, "first", guid(t)), d.someone(t, "second", guid(t)), d.someone(t, "third", guid(t))}
	other, err := cmd.Build(ctx, d.config)
	x.NoError(err)
	start := make(chan struct{})
	var wg sync.WaitGroup
	var result [2]codes.Code
	for i, s := range []*cmd.Server{d.s, other} {
		req := rstr.HolderDeactivateRequest_builder{Ref: d.holder(t, ids[i]).Ref(), Connection: d.connection}.Build()
		wg.Go(func() {
			<-start
			_, err := s.Ungated.Holder().Deactivate(ctx, req)
			result[i] = status.Code(err)
		})
	}
	close(start)
	wg.Wait()
	x.NoError(other.Close())
	x.ElementsMatch([]codes.Code{codes.OK, codes.FailedPrecondition}, result[:])
	v := d.protection(t)
	x.EqualValues(1, v.GetHeld())
	x.EqualValues(1, v.GetCount())

	// Put the one application outside the window, then restart the replica.
	var applied *rstr.ScimReview
	for _, item := range v.GetItems() {
		if item.GetState() == "applied" {
			applied = item
		}
	}
	x.NotNil(applied)
	x.NoError(d.s.Ent.ScimDeactivation.UpdateOneId(pdid.Id(applied.GetId()).Uuid()).
		SetDateApplied(time.Now().Add(-time.Hour)).Exec(ctx))
	fresh, err := cmd.Build(ctx, d.config)
	x.NoError(err)
	defer fresh.Close()
	_, err = fresh.Ungated.Holder().Deactivate(ctx, rstr.HolderDeactivateRequest_builder{
		Ref: d.holder(t, ids[2]).Ref(), Connection: d.connection,
	}.Build())
	x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	x.Equal("hold", d.departure(t, ids[2], "held").GetTrigger())
	x.EqualValues(0, d.protection(t).GetCount())

	// Another tenant on the same database still offboards normally.
	tn, err := fresh.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: "other"}.Build())
	x.NoError(err)
	c, err := fresh.Ungated.Connection().Add(ctx, rstr.ConnectionAddRequest_builder{
		Tenant: tn.Ref(), Name: "entra", Issuer: "https://login.microsoftonline.com/other/v2.0",
		ClientId: "other-app", SubjectClaim: "oid", Provisions: true,
	}.Build())
	x.NoError(err)
	h, err := fresh.Ungated.Holder().Provision(ctx, rstr.HolderProvisionRequest_builder{
		Tenant: tn.Ref(), Alias: "colleague", Provider: "entra", Connection: c.GetId(), Subject: guid(t),
	}.Build())
	x.NoError(err)
	_, err = fresh.Ungated.Holder().Deactivate(ctx, rstr.HolderDeactivateRequest_builder{
		Ref: h.Ref(), Connection: c.GetId(),
	}.Build())
	x.NoError(err)
	x.EqualValues(0, d.protection(t).GetCount())
}

func TestSCIMOneAlertPerHeldDeparture(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	one := d.someone(t, "first", guid(t))
	two := d.someone(t, "second", guid(t))
	d.active(t, one, false, http.StatusOK)
	l := &said{}
	ctx := log.Into(t.Context(), slog.New(slog.NewTextHandler(l, &slog.HandlerOptions{Level: slog.LevelWarn})))
	for range 3 {
		_, err := d.s.Ungated.Holder().Deactivate(ctx, rstr.HolderDeactivateRequest_builder{
			Ref: d.holder(t, two).Ref(), Connection: d.connection,
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	}
	lines := l.lines()
	x.Len(lines, 1)
	x.Contains(lines[0], "/tenant/@contoso#scim-protection")
	item := d.departure(t, two, "held")
	x.EqualValues(2, item.GetRetries())
	x.Contains(lines[0], pdid.Id(item.GetId()).String())
}
