package cmd_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	app "github.com/lesomnus/roster/rstr"
)

func TestSCIMProfileObservationsBelongToTheirDirectory(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	b.directory(t, ctx)
	c := b.connectionOf(t, ctx, b.Contoso, "entra")
	who := b.ContosoUser // An existing person, without an identity at this directory.
	b.organisationSays(t, ctx, who, app.Profile_builder{DisplayName: "Local", Title: "Local title"}.Build())
	local := b.profileOf(t, ctx, who)
	reader := b.grantee(t, ctx, "sync", app.ProfileProviderService_ReadDirectory_FullMethodName, app.ProfileProviderService_WriteDirectory_FullMethodName)
	as := asOverTheWire(ctx, reader)
	conn := served(t, b.Server)
	providers := app.NewProfileProviderServiceClient(conn)
	q := app.ProfileProviderReadDirectoryRequest_builder{Holder: local.Ref(), Connection: c.GetId()}.Build()
	read := func() *app.ProfileProviderReadDirectoryResponse {
		t.Helper()
		got, err := providers.ReadDirectory(as, q)
		x.NoError(err)
		return got
	}
	write := func(v *app.ProfileValues, fields ...string) error {
		_, err := providers.WriteDirectory(as, app.ProfileProviderWriteDirectoryRequest_builder{
			Holder: local.Ref(), Connection: c.GetId(), Values: v, Fields: fields,
		}.Build())
		return err
	}
	x.False(read().HasValues(), "directory read fell back to the local profile")
	rows := filed(t, ctx, b.Server, app.ProfileProviderService_ReadDirectory_FullMethodName)
	x.Len(rows, 1)
	x.Equal(reader.Uuid(), rows[0].ActorId)
	x.Equal(b.Contoso.Uuid(), rows[0].TenantId)
	x.Equal([][]byte{who.Bytes()}, rows[0].Subjects)

	x.NoError(write(app.ProfileValues_builder{DisplayName: "Directory", Title: "Editor", Department: "News"}.Build(),
		"display_name", "title", "department"))
	v := read()
	x.Equal("Directory", v.GetValues().GetDisplayName())
	x.NotNil(v.GetDateUpdated())
	x.NoError(write(app.ProfileValues_builder{Title: "Editor"}.Build(), "title"))
	x.True(proto.Equal(v, read()), "a repeated value advanced the version")
	// A person can choose their directory's display name, but a choice of
	// theirs cannot change their organization's source of titles.
	self := asOverTheWire(ctx, who)
	choices, err := providers.Mine(self, &app.ProfileProviderMineRequest{})
	x.NoError(err)
	x.Len(choices.GetProviders(), 1)
	id := mustId(t, choices.GetProviders()[0].GetId()).String()
	_, err = providers.Choose(self, app.ProfileProviderChooseRequest_builder{Provider: id}.Build())
	x.NoError(err)
	selected, err := providers.Mine(self, &app.ProfileProviderMineRequest{})
	x.NoError(err)
	x.Equal(id, selected.GetEffective().GetSources()["display_name"])
	x.Equal("Directory", selected.GetEffective().GetValues().GetDisplayName())
	x.Equal("Local title", selected.GetEffective().GetValues().GetTitle())

	x.NoError(write(app.ProfileValues_builder{EmployeeNo: "E-1"}.Build(), "title", "employee_no"))
	next := read()
	x.True(next.GetDateUpdated().AsTime().After(v.GetDateUpdated().AsTime()))
	x.Empty(next.GetValues().GetTitle(), "an explicit clear kept the title")
	x.Equal("News", next.GetValues().GetDepartment())
	x.Equal("E-1", next.GetValues().GetEmployeeNo())

	// Neither an invalid field nor an invalid value may commit earlier fields.
	x.Equal(codes.InvalidArgument, status.Code(write(&app.ProfileValues{}, "department", "picture")))
	x.Equal(codes.InvalidArgument, status.Code(write(app.ProfileValues_builder{TimeZone: "no/such/zone"}.Build(), "department", "time_zone")))
	x.True(proto.Equal(next, read()))
	_, err = b.Ungated.Holder().Disable(ctx, app.HolderDisableRequest_builder{Ref: local.Ref()}.Build())
	x.NoError(err)

	// An inactive person still receives updates. Two disjoint updates must
	// compose even if both requests arrive at the same time.
	done := make(chan error, 2)
	go func() { done <- write(app.ProfileValues_builder{TimeZone: "Asia/Seoul"}.Build(), "time_zone") }()
	go func() { done <- write(app.ProfileValues_builder{Locale: "ko-KR"}.Build(), "locale") }()
	for range 2 {
		x.NoError(<-done)
	}
	now := read()
	x.Equal("Asia/Seoul", now.GetValues().GetTimeZone())
	x.Equal("ko-KR", now.GetValues().GetLocale())
	x.Equal("Directory", now.GetValues().GetDisplayName())
	x.True(proto.Equal(local.GetProfile(), b.profileOf(t, ctx, who).GetProfile()))
	_, err = app.NewProfileSourceServiceClient(conn).List(as, &app.ProfileSourceListRequest{})
	x.Equal(codes.PermissionDenied, status.Code(err))
}

func TestSCIMProfileRequiresTheCurrentConnectionAndAVisiblePerson(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	as := b.directory(t, ctx)
	c := b.connectionOf(t, ctx, b.Contoso, "entra")
	other, err := b.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
		Tenant: app.TenantById(b.Fabrikam.Bytes()), Name: "entra", Provisions: true,
		Issuer: "https://login.microsoftonline.com/fabrikam/v2.0", ClientId: "another-app",
	}.Build())
	x.NoError(err)
	machine, err := b.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
		Tenant: app.TenantById(b.Contoso.Bytes()), Alias: "some-app", Labels: map[string]string{app.LabelApp: "some-app"},
	}.Build())
	x.NoError(err)
	denied := func(ref *app.HolderRef, connection []byte, code codes.Code) {
		t.Helper()
		_, err := b.Walled.ProfileProvider().ReadDirectory(as, app.ProfileProviderReadDirectoryRequest_builder{
			Holder: ref, Connection: connection,
		}.Build())
		x.Equal(code, status.Code(err), "%v", err)
		_, err = b.Walled.ProfileProvider().WriteDirectory(as, app.ProfileProviderWriteDirectoryRequest_builder{
			Holder: ref, Connection: connection, Fields: []string{"title"}, Values: app.ProfileValues_builder{Title: "Editor"}.Build(),
		}.Build())
		x.Equal(code, status.Code(err), "%v", err)
	}
	denied(app.HolderById(b.ContosoUser.Bytes()), nil, codes.InvalidArgument)
	denied(app.HolderById(b.ContosoUser.Bytes()), other.GetId(), codes.FailedPrecondition)
	denied(machine.Ref(), c.GetId(), codes.NotFound)
	denied(app.HolderById(b.holder(t, ctx, b.Contoso, "directory").Bytes()), c.GetId(), codes.NotFound)
	denied(app.HolderById(b.holder(t, ctx, b.Fabrikam, "colleague").Bytes()), other.GetId(), codes.NotFound)
	x.Zero(b.Ent.ProfileSource.Query().CountX(ctx))
}

func TestSCIMProfileAndPersonAreProvisionedTogether(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	as := b.directory(t, ctx)
	c := b.connectionOf(t, ctx, b.Contoso, "entra")
	post := app.HolderProvisionRequest_builder{
		Tenant: app.TenantById(b.Contoso.Bytes()), Provider: "entra", Subject: erinOid, Connection: c.GetId(),
		Alias: "erin", Name: "Directory name", Profile: app.Profile_builder{TimeZone: "no/such/zone"}.Build(),
	}
	_, err := b.Walled.Holder().Provision(as, post.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	x.Zero(b.Ent.ProfileSource.Query().CountX(ctx))
	// Reusing the same identifiers also proves that neither the person nor
	// their sign-in identity survived the unsuccessful observation.
	post.Profile = nil
	h, err := b.Walled.Holder().Provision(as, post.Build())
	x.NoError(err)
	x.Equal("erin", h.GetAlias())
	x.Empty(h.GetName())
	x.Nil(h.GetProfile())
	v, err := b.Walled.ProfileProvider().ReadDirectory(as, app.ProfileProviderReadDirectoryRequest_builder{
		Holder: h.Ref(), Connection: c.GetId(),
	}.Build())
	x.NoError(err)
	x.Equal("Directory name", v.GetValues().GetDisplayName())
	_, err = b.Walled.Holder().Deactivate(as, app.HolderDeactivateRequest_builder{Ref: h.Ref(), Deleted: true}.Build())
	x.NoError(err)
	_, err = b.Walled.ProfileProvider().ReadDirectory(as, app.ProfileProviderReadDirectoryRequest_builder{
		Holder: h.Ref(), Connection: c.GetId(),
	}.Build())
	x.Equal(codes.NotFound, status.Code(err))
}
