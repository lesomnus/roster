package cmd_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/pdid"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/session"
)

func TestHolderActivity(t *testing.T) {
	x := require.New(t)
	s, c, out := adminDeployment(t, nil)
	conn, as := adminPort(t, s, c, out)
	client := app.NewHolderServiceClient(conn)
	who := adminCustomer(t, conn, as, "first")
	other := adminCustomer(t, conn, as, "second")
	ref := app.HolderRef_builder{Id: who}.Build()
	v, err := client.Get(as, app.HolderGetRequest_builder{
		Ref: ref, Select: app.HolderSelect_builder{Tenant: app.TenantSelect_builder{}.Build()}.Build(),
	}.Build())
	x.NoError(err)
	tenant, err := pdid.From(v.GetTenant().GetId())
	x.NoError(err)
	id, err := pdid.From(who)
	x.NoError(err)
	ctx := t.Context()
	x.NoError(session.New(s.Ent, audit.Contents{}).Put(ctx, authsession.Session{
		Key: "example-cookie", Id: id.String(), TenantId: tenant.String(), Expires: time.Now().Add(time.Hour),
	}))
	_, err = s.Ungated.Consent().Add(ctx, app.ConsentAddRequest_builder{
		Holder: ref, App: who, TenantId: tenant.Bytes(), Document: "terms", Version: "v1", Act: app.ConsentAct_CONSENT_ACT_AGREE, Seq: 1,
	}.Build())
	x.NoError(err)
	req := app.HolderSessionsRequest_builder{Ref: ref}.Build()
	page, err := client.Sessions(as, req)
	x.NoError(err)
	x.Len(page.GetItems(), 1)
	x.NotNil(page.GetItems()[0].GetDateExpired())
	x.Nil(page.GetItems()[0].ProtoReflect().Descriptor().Fields().ByName("secret"))
	x.Nil(page.GetItems()[0].ProtoReflect().Descriptor().Fields().ByName("grant"))
	store := session.New(s.Ent, audit.Contents{})
	x.NoError(store.Put(ctx, authsession.Session{Key: "other-cookie", Id: id.String(), TenantId: tenant.String(), Expires: time.Now().Add(time.Hour)}))
	end := app.HolderEndSessionRequest_builder{Ref: app.HolderRef_builder{Id: other}.Build(), SessionId: page.GetItems()[0].GetId()}.Build()
	_, err = client.EndSession(as, end)
	x.Equal(codes.NotFound, status.Code(err))
	end.SetRef(ref)
	_, err = s.Walled.Holder().EndSession(ctx, end)
	x.Equal(codes.PermissionDenied, status.Code(err))
	_, err = store.Get(ctx, "example-cookie")
	x.NoError(err)
	_, err = client.EndSession(as, end)
	x.NoError(err)
	_, err = store.Get(ctx, "example-cookie")
	x.ErrorIs(err, authsession.ErrNoSession)
	_, err = store.Get(ctx, "other-cookie")
	x.NoError(err)
	consents := app.HolderConsentsRequest_builder{Ref: ref}.Build()
	history, err := client.Consents(as, consents)
	x.NoError(err)
	x.Len(history.GetItems(), 1)
	x.Equal("terms", history.GetItems()[0].GetDocument())

	_, err = s.Walled.Holder().Sessions(ctx, req)
	x.Equal(codes.PermissionDenied, status.Code(err))
	_, err = s.Walled.Holder().Consents(ctx, consents)
	x.Equal(codes.PermissionDenied, status.Code(err))
	req.SetRef(app.HolderRef_builder{Id: other}.Build())
	page, err = client.Sessions(as, req)
	x.NoError(err)
	x.Empty(page.GetItems())
	consents.SetRef(req.GetRef())
	history, err = client.Consents(as, consents)
	x.NoError(err)
	x.Empty(history.GetItems())

	s.FlushAccess(ctx)
	log, err := app.NewAccessServiceClient(conn).List(as, app.AccessListRequest_builder{
		Filters: []*app.AccessFilter{app.AccessFilter_builder{TenantId: tenant.Bytes()}.Build()},
	}.Build())
	x.NoError(err)
	x.NotEmpty(log.GetItems())
	for _, row := range log.GetItems() {
		x.Equal(tenant.Bytes(), row.GetTenantId())
	}
}

func TestHolderActivityUpdates(t *testing.T) {
	x := require.New(t)
	s, c, out := adminDeployment(t, nil)
	conn, as := adminPort(t, s, c, out)
	who := app.HolderRef_builder{Id: adminCustomer(t, conn, as, "acme")}.Build()
	h := app.NewHolderServiceClient(conn)
	v, err := h.Get(as, app.HolderGetRequest_builder{Ref: who, Select: app.HolderSelect_builder{Tenant: app.TenantSelect_builder{}.Build()}.Build()}.Build())
	x.NoError(err)
	tenant := app.TenantRef_builder{Id: v.GetTenant().GetId()}.Build()
	peer, err := h.Add(as, app.HolderAddRequest_builder{Tenant: tenant, Alias: "peer"}.Build())
	x.NoError(err)
	phones := app.NewPhoneServiceClient(conn)
	phone, err := phones.Add(as, app.PhoneAddRequest_builder{Holder: who, Number: "123", Kind: "work"}.Build())
	x.NoError(err)
	number, kind := "456", "mobile"
	edit := app.PhoneUpdateRequest_builder{Ref: app.PhoneRef_builder{Id: phone.GetId()}.Build(), Number: &number, Kind: &kind, DateUpdated: phone.GetDateUpdated()}.Build()
	updated, err := phones.Update(as, edit)
	x.NoError(err)
	x.Equal(number, updated.GetNumber())
	x.Equal(kind, updated.GetKind())
	_, err = phones.Update(as, edit)
	x.Error(err)
	_, err = phones.Erase(as, edit.GetRef())
	x.NoError(err)
	relations := app.NewRelationServiceClient(conn)
	relation, err := relations.Add(as, app.RelationAddRequest_builder{Holder: who, Other: app.HolderRef_builder{Id: peer.GetId()}.Build(), Labels: map[string]string{"relationship": "reports to", "obsolete": "remove"}}.Build())
	x.NoError(err)
	change := app.RelationUpdateRequest_builder{Ref: app.RelationRef_builder{Id: relation.GetId()}.Build(), Labels: map[string]string{"relationship": "mentors"}, DateUpdated: relation.GetDateUpdated()}.Build()
	result, err := relations.Update(as, change)
	x.NoError(err)
	x.Equal(change.GetLabels(), result.GetLabels())
	_, err = relations.Erase(as, change.GetRef())
	x.NoError(err)
	group, err := app.NewGroupServiceClient(conn).Add(as, app.GroupAddRequest_builder{Tenant: tenant, Alias: "example"}.Build())
	x.NoError(err)
	gr := app.GroupRef_builder{Id: group.GetId()}.Build()
	exposures := app.NewGroupExposureServiceClient(conn)
	first, err := exposures.Add(as, app.GroupExposureAddRequest_builder{Group: gr, Client: "first"}.Build())
	x.NoError(err)
	_, err = exposures.Add(as, app.GroupExposureAddRequest_builder{Group: gr, Client: "second"}.Build())
	x.NoError(err)
	client := "second"
	replace := app.GroupExposureReplaceRequest_builder{Ref: app.GroupExposureRef_builder{Id: first.GetId()}.Build(), Client: &client}.Build()
	_, err = exposures.Replace(as, replace)
	x.Error(err)
	replace.SetClient("third")
	replaced, err := exposures.Replace(as, replace)
	x.NoError(err)
	x.Equal("third", replaced.GetClient())
	_, err = exposures.Get(as, app.GroupExposureGetRequest_builder{Ref: replace.GetRef()}.Build())
	x.Equal(codes.NotFound, status.Code(err))
	_, err = exposures.Erase(as, app.GroupExposureRef_builder{Id: replaced.GetId()}.Build())
	x.NoError(err)
}
