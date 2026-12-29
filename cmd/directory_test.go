package cmd_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
)

// directory is a tenant whose `entra` connection names people by `oid` and is
// the one its directory provisions through, and the directory: a holder whose
// role is what a directory calls, asking.
func (b *built) directory(t *testing.T, ctx context.Context) context.Context {
	t.Helper()
	x := require.New(t)

	_, err := b.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
		Tenant:       app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		Name:         "entra",
		Issuer:       "https://login.microsoftonline.com/contoso/v2.0",
		ClientId:     "the-app",
		SubjectClaim: "oid",
		Provisions:   true,
	}.Build())
	x.NoError(err)

	who := b.holder(t, ctx, b.Contoso, "directory")
	role := b.role(t, ctx, "directory",
		app.HolderService_Provision_FullMethodName,
		app.HolderService_Deactivate_FullMethodName,
		app.HolderService_Activate_FullMethodName,
		app.HolderService_Tell_FullMethodName,
		app.HolderService_Get_FullMethodName,
		app.ProfileProviderService_ReadDirectory_FullMethodName,
		app.ProfileProviderService_WriteDirectory_FullMethodName,
	)
	_, err = b.Ungated.Binding().Add(ctx, app.BindingAddRequest_builder{
		Role:   app.RoleRef_builder{Id: role.Bytes()}.Build(),
		Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(),
	}.Build())
	x.NoError(err)

	return b.asNobody(ctx, who, b.Contoso)
}

// provision is what a directory asks for one person.
func (b *built) provision(as context.Context, alias, subject, address string) (*app.Holder, error) {
	return b.Walled.Holder().Provision(as, app.HolderProvisionRequest_builder{
		Tenant:   app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		Alias:    alias,
		Name:     "Somebody " + alias,
		Profile:  app.Profile_builder{DisplayName: "Somebody " + alias, Department: "R&D"}.Build(),
		Provider: "entra",
		Subject:  subject,
		Address:  address,
	}.Build())
}

// TestADirectoryMakesPeopleAndOnlyNewOnes: `HolderService.Provision` makes a
// person, their identity at the connection the tenant provisions through, and
// their address -- unverified -- in one write or none. It reaches nobody who
// already exists, which is what makes it safe to hand a directory where
// `Identity.Add` is not.
func TestADirectoryMakesPeopleAndOnlyNewOnes(t *testing.T) {
	b, ctx := build(t)
	as := b.directory(t, ctx)

	t.Run("somebody, linked and addressed", func(t *testing.T) {
		x := require.New(t)
		h, err := b.provision(as, "erin", erinOid, "erin@contoso.example")
		x.NoError(err)
		x.Equal("erin", h.GetAlias())
		x.Empty(h.GetName())
		x.Nil(h.GetProfile())

		id := mustId(t, h.GetId())
		x.Equal(erinOid, idOfHolder(t, b, ctx, id).GetSubject())
		c, err := b.Ungated.Connection().Get(ctx, app.ConnectionGetByAt(app.TenantById(b.Contoso.Bytes()), "entra"))
		x.NoError(err)
		row, err := b.Walled.ProfileProvider().ReadDirectory(as, app.ProfileProviderReadDirectoryRequest_builder{
			Holder: h.Ref(), Connection: c.GetId(),
		}.Build())
		x.NoError(err)
		x.Equal("Somebody erin", row.GetValues().GetDisplayName())
		x.Equal("R&D", row.GetValues().GetDepartment())
		x.NotNil(row.GetDateUpdated())

		e, err := b.Ungated.Email().Get(ctx, app.EmailGetRequest_builder{
			Ref: app.EmailRef_builder{At: app.EmailRefByAt_builder{
				TenantId: b.Contoso.Bytes(), Address: z.Ptr("erin@contoso.example"),
			}.Build()}.Build(),
			Select: app.EmailSelect_builder{All: z.Ptr(true)}.Build(),
		}.Build())
		x.NoError(err)
		x.Equal(h.GetId(), e.GetHolder().GetId())
		x.Nil(e.GetDateVerified(), "an address a directory hands over is written unverified")
	})

	t.Run("and a name somebody has takes a suffix", func(t *testing.T) {
		x := require.New(t)
		h, err := b.provision(as, "erin", fredOid, "erin.k@contoso.example")
		x.NoError(err)
		x.True(strings.HasPrefix(h.GetAlias(), "erin-"), h.GetAlias())
	})

	t.Run("an address somebody has refuses all of it", func(t *testing.T) {
		x := require.New(t)
		_, err := b.provision(as, "gail", "2b3c4d5e-6f70-8192-a3b4-c5d6e7f8091a", "erin@contoso.example")
		x.Equal(codes.AlreadyExists, status.Code(err), "%v", err)
		_, err = b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{
				Alias: z.Ptr("gail"), Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
			}.Build()}.Build(),
		}.Build())
		x.Equal(codes.NotFound, status.Code(err), "a refused provision left a person behind")
	})

	t.Run("and so does a subject somebody has", func(t *testing.T) {
		_, err := b.provision(as, "hana", erinOid, "hana@contoso.example")
		require.Equal(t, codes.AlreadyExists, status.Code(err), "%v", err)
	})

	t.Run("not through a connection the tenant does not provision through", func(t *testing.T) {
		x := require.New(t)
		_, err := b.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Name: "google",
			Issuer: "https://accounts.google.com", ClientId: "the-app",
		}.Build())
		x.NoError(err)
		_, err = b.Walled.Holder().Provision(as, app.HolderProvisionRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Alias: "ivan",
			Provider: "google", Subject: "1234567890", Address: "ivan@contoso.example",
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	})

	t.Run("and not a subject of the wrong shape", func(t *testing.T) {
		_, err := b.provision(as, "jane", "AAAAAAAAAAAAAAAAAAAAAIkzqFVrSaSaFHy782bbtaQ", "jane@contoso.example")
		require.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
	})

	t.Run("and not in a tenant whose directory provisions nothing", func(t *testing.T) {
		_, err := b.Ungated.Holder().Provision(ctx, app.HolderProvisionRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Fabrikam.Bytes()}.Build(), Alias: "kim",
			Provider: "entra", Subject: erinOid,
		}.Build())
		require.Equal(t, codes.FailedPrecondition, status.Code(err), "%v", err)
	})
}

// idOfHolder is the one identity somebody has.
func idOfHolder(t *testing.T, b *built, ctx context.Context, of pdid.Id) *app.Identity {
	t.Helper()
	vs, err := b.Ungated.Identity().List(ctx, app.IdentityListRequest_builder{
		Filters: []*app.IdentityFilter{app.IdentityFilter_builder{
			Holder: app.HolderRef_builder{Id: of.Bytes()}.Build(),
		}.Build()},
	}.Build())
	require.NoError(t, err)
	require.Len(t, vs.GetItems(), 1)

	return vs.GetItems()[0]
}

// TestADirectoryLiftsOnlyItsOwnSuspension: a directory is one way, and
// restarting its provisioning says `active` for everybody -- so it lifts the
// suspensions it made and no other. An operator's `Disable` makes a
// suspension theirs, and a person the directory deleted is an operator's to
// bring back.
func TestADirectoryLiftsOnlyItsOwnSuspension(t *testing.T) {
	b, ctx := build(t)
	as := b.directory(t, ctx)
	admin := b.as(ctx, b.ContosoUser, b.Contoso)

	h, err := b.provision(as, "erin", erinOid, "erin@contoso.example")
	require.NoError(t, err)
	ref := app.HolderRef_builder{Id: h.GetId()}.Build()

	read := func() *app.Holder {
		t.Helper()
		v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref:    ref,
			Select: app.HolderSelect_builder{DateDisabled: z.Ptr(true), DirectoryStanding: z.Ptr(true)}.Build(),
		}.Build())
		require.NoError(t, err)

		return v
	}
	deactivate := func(deleted bool) error {
		t.Helper()
		_, err := b.Walled.Holder().Deactivate(as, app.HolderDeactivateRequest_builder{Ref: ref, Deleted: deleted}.Build())

		return err
	}
	activate := func() error {
		t.Helper()
		_, err := b.Walled.Holder().Activate(as, app.HolderActivateRequest_builder{Ref: ref}.Build())

		return err
	}

	t.Run("its own, both ways", func(t *testing.T) {
		x := require.New(t)
		x.NoError(deactivate(false))
		v := read()
		x.NotNil(v.GetDateDisabled())
		x.Equal(app.DirectoryStanding_DIRECTORY_STANDING_INACTIVE, v.GetDirectoryStanding())

		x.NoError(activate())
		v = read()
		x.Nil(v.GetDateDisabled())
		x.Empty(v.GetDirectoryStanding())
	})

	t.Run("not an operator's", func(t *testing.T) {
		x := require.New(t)
		_, err := b.Walled.Holder().Disable(admin, app.HolderDisableRequest_builder{Ref: ref}.Build())
		x.NoError(err)

		err = activate()
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		x.NotNil(read().GetDateDisabled(), "the directory lifted an operator's suspension")

		x.NoError(deactivate(false))
		x.Empty(read().GetDirectoryStanding(), "the directory took an operator's suspension for its own")

		_, err = b.Walled.Holder().Enable(admin, app.HolderEnableRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		x.Nil(read().GetDateDisabled())
	})

	t.Run("and an operator's Disable takes the directory's", func(t *testing.T) {
		x := require.New(t)
		x.NoError(deactivate(false))
		_, err := b.Walled.Holder().Disable(admin, app.HolderDisableRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		x.Empty(read().GetDirectoryStanding())

		err = activate()
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)

		_, err = b.Walled.Holder().Enable(admin, app.HolderEnableRequest_builder{Ref: ref}.Build())
		x.NoError(err)
	})

	t.Run("somebody deleted stays so until an operator says", func(t *testing.T) {
		x := require.New(t)
		x.NoError(deactivate(true))
		v := read()
		x.NotNil(v.GetDateDisabled())
		x.Equal(app.DirectoryStanding_DIRECTORY_STANDING_DELETED, v.GetDirectoryStanding())

		err := activate()
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)

		_, err = b.Walled.Holder().Enable(admin, app.HolderEnableRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		x.Nil(read().GetDateDisabled())
		x.Empty(read().GetDirectoryStanding())
	})

	t.Run("and only people who sign in through it", func(t *testing.T) {
		x := require.New(t)
		app_ := b.holder(t, ctx, b.Contoso, "loft")
		_, err := b.Walled.Holder().Deactivate(as, app.HolderDeactivateRequest_builder{
			Ref: app.HolderRef_builder{Id: app_.Bytes()}.Build(),
		}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
	})

	t.Run("and the state is not something an Add carries", func(t *testing.T) {
		_, err := b.Walled.Holder().Add(admin, app.HolderAddRequest_builder{
			Tenant:            app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
			Alias:             "ghost",
			DirectoryStanding: app.DirectoryStanding_DIRECTORY_STANDING_INACTIVE,
		}.Build())
		require.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
	})
}

// TestADirectoryProvisionsThroughItsOrganisationsOwnDoor: what makes `Provision`
// safe to hand a key a directory's cloud presents is that the identity it
// writes lets in nobody the organisation had not -- true of an organisation's
// own issuer, and false of one anybody can make an account at, where a key that
// leaked would name its holder's own account and sign them in. So such a
// connection is never the one a tenant provisions through: not marked so, by
// the tenant or the deployment; not moved there once it is; and not provisioned
// through if a row says so all the same.
func TestADirectoryProvisionsThroughItsOrganisationsOwnDoor(t *testing.T) {
	b, ctx := build(t)
	admin := b.as(ctx, b.ContosoUser, b.Contoso)
	at := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()

	t.Run("not marked so", func(t *testing.T) {
		x := require.New(t)
		for i, issuer := range []string{
			"https://github.com",
			"https://accounts.google.com",
			"https://login.microsoftonline.com/common/v2.0",
			"https://login.microsoftonline.com/organizations/v2.0",
			"https://login.microsoftonline.com/consumers/v2.0",
			"https://login.microsoftonline.com/9188040d-6c67-4c5b-b112-36a304b66dad/v2.0",
		} {
			_, err := b.Walled.Connection().Add(admin, app.ConnectionAddRequest_builder{
				Tenant: at, Name: fmt.Sprintf("open-%d", i), Issuer: issuer, ClientId: "the-app", Provisions: true,
			}.Build())
			x.Equal(codes.InvalidArgument, status.Code(err), "%s: %v", issuer, err)
		}

		_, err := b.Walled.Connection().Add(admin, app.ConnectionAddRequest_builder{
			Tenant: at, Name: "github", Issuer: "https://github.com", ClientId: "the-app",
		}.Build())
		x.NoError(err, "a door anybody has an account at is still a door")
		v := b.connectionOf(t, ctx, b.Contoso, "github")
		_, err = b.Walled.Connection().Update(admin, app.ConnectionUpdateRequest_builder{
			Ref:         app.ConnectionRef_builder{Id: v.GetId()}.Build(),
			DateUpdated: v.GetDateUpdated(),
			Provisions:  z.Ptr(true),
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)

		// The deployment's writers -- a resources file, `roster scim provision`.
		_, err = b.Ungated.Connection().Patch(ctx, app.ConnectionPatchRequest_builder{
			Ref:         app.ConnectionRef_builder{Id: v.GetId()}.Build(),
			DateUpdated: v.GetDateUpdated(),
			Provisions:  z.Ptr(true),
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		x.False(b.connectionOf(t, ctx, b.Contoso, "github").GetProvisions())
	})

	as := b.directory(t, ctx)
	entra := b.connectionOf(t, ctx, b.Contoso, "entra")
	ref := app.ConnectionRef_builder{Id: entra.GetId()}.Build()

	t.Run("not moved there once it is", func(t *testing.T) {
		x := require.New(t)
		_, err := b.Walled.Connection().Update(admin, app.ConnectionUpdateRequest_builder{
			Ref:         ref,
			DateUpdated: entra.GetDateUpdated(),
			Issuer:      z.Ptr("https://login.microsoftonline.com/common/v2.0"),
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)

		_, err = b.Ungated.Connection().Patch(ctx, app.ConnectionPatchRequest_builder{
			Ref:         ref,
			DateUpdated: entra.GetDateUpdated(),
			Issuer:      z.Ptr("https://login.microsoftonline.com/organizations/v2.0"),
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		x.Equal("https://login.microsoftonline.com/contoso/v2.0", b.connectionOf(t, ctx, b.Contoso, "entra").GetIssuer())
	})

	t.Run("and not provisioned through if a row says so all the same", func(t *testing.T) {
		x := require.New(t)

		// Past every write above: a row from before the rule, or one a database
		// was edited into.
		x.NoError(b.Ent.Connection.UpdateOneId(mustId(t, entra.GetId()).Uuid()).
			SetIssuer("https://login.microsoftonline.com/common/v2.0").Exec(bare.TrustAdmission(ctx)))

		_, err := b.provision(as, "zoe", fredOid, "zoe@contoso.example")
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	})
}

// TestATenantProvisionsThroughOneConnection: a directory names the people it
// makes once, so one connection a tenant provisions through.
func TestATenantProvisionsThroughOneConnection(t *testing.T) {
	b, ctx := build(t)
	admin := b.as(ctx, b.ContosoUser, b.Contoso)
	at := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()

	add := func(name string, provisions bool) error {
		t.Helper()
		_, err := b.Walled.Connection().Add(admin, app.ConnectionAddRequest_builder{
			Tenant: at, Name: name, Issuer: "https://idp.example/" + name, ClientId: "the-app", Provisions: provisions,
		}.Build())

		return err
	}
	set := func(name string, provisions bool) error {
		t.Helper()
		v := b.connectionOf(t, ctx, b.Contoso, name)
		_, err := b.Walled.Connection().Update(admin, app.ConnectionUpdateRequest_builder{
			Ref:         app.ConnectionRef_builder{Id: v.GetId()}.Build(),
			DateUpdated: v.GetDateUpdated(),
			Provisions:  z.Ptr(provisions),
		}.Build())

		return err
	}

	x := require.New(t)
	x.NoError(add("entra", true))
	x.Equal(codes.FailedPrecondition, status.Code(add("okta", true)))
	x.NoError(add("okta", false))
	x.Equal(codes.FailedPrecondition, status.Code(set("okta", true)))
	x.NoError(set("entra", true), "saying it again of the one that does is no second")
	x.NoError(set("entra", false))
	x.NoError(set("okta", true))
}

// TestWhatADirectorySaysIsKeptAndBelievedByNothing: `HolderService.Tell` keeps
// what a directory calls somebody who was here before it -- its id for them,
// the address it says is theirs -- and that is all it does. Nothing signs in
// by it, no address moves, and the directory still does not speak for them:
// the write that would make it so is a way in, and is an operator's
// (`roster scim adopt`).
func TestWhatADirectorySaysIsKeptAndBelievedByNothing(t *testing.T) {
	b, ctx := build(t)
	as := b.directory(t, ctx)
	at := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()

	// Somebody an operator entered: an address, and no identity anywhere.
	fred := b.holder(t, ctx, b.Contoso, "fred")
	ref := app.HolderRef_builder{Id: fred.Bytes()}.Build()
	_, err := b.Ungated.Email().Add(ctx, app.EmailAddRequest_builder{Holder: ref, Address: "fred@contoso.example"}.Build())
	require.NoError(t, err)

	read := func(ref *app.HolderRef) (*app.Holder, error) {
		return b.Walled.Holder().Get(as, app.HolderGetRequest_builder{
			Ref:    ref,
			Select: app.HolderSelect_builder{DirectorySubject: z.Ptr(true), DirectoryAddress: z.Ptr(true)}.Build(),
		}.Build())
	}
	tell := func(ref *app.HolderRef, subject, address *string) error {
		_, err := b.Walled.Holder().Tell(as, app.HolderTellRequest_builder{Ref: ref, Entry: app.DirectoryEntry_builder{Subject: subject, Address: address}.Build()}.Build())

		return err
	}

	t.Run("kept, and nothing else moves", func(t *testing.T) {
		x := require.New(t)
		x.NoError(tell(ref, z.Ptr(fredOid), z.Ptr("fred.park@contoso.example")))

		v, err := read(ref)
		x.NoError(err)
		x.Equal(fredOid, v.GetDirectorySubject())
		x.Equal("fred.park@contoso.example", v.GetDirectoryAddress())

		ids, err := b.Ungated.Identity().List(ctx, app.IdentityListRequest_builder{
			Filters: []*app.IdentityFilter{app.IdentityFilter_builder{Holder: ref}.Build()},
		}.Build())
		x.NoError(err)
		x.Empty(ids.GetItems(), "what a directory calls somebody is not an identity of theirs")

		es, err := b.Ungated.Email().List(ctx, app.EmailListRequest_builder{
			Filters: []*app.EmailFilter{app.EmailFilter_builder{Holder: ref}.Build()},
		}.Build())
		x.NoError(err)
		x.Len(es.GetItems(), 1)
		x.Equal("fred@contoso.example", es.GetItems()[0].GetAddress(), "and the address it says is not an address of theirs")

		_, err = b.Walled.Holder().Deactivate(as, app.HolderDeactivateRequest_builder{Ref: ref}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "nor does saying so make it speak for them: %v", err)
	})

	t.Run("found by what was said", func(t *testing.T) {
		x := require.New(t)
		v, err := read(app.HolderRef_builder{Known: app.HolderRefByKnown_builder{
			DirectorySubject: z.Ptr(fredOid), Tenant: at,
		}.Build()}.Build())
		x.NoError(err)
		x.Equal(fred.Bytes(), v.GetId())

		v, err = read(app.HolderRef_builder{Said: app.HolderRefBySaid_builder{
			DirectoryAddress: z.Ptr("fred.park@contoso.example"), Tenant: at,
		}.Build()}.Build())
		x.NoError(err)
		x.Equal(fred.Bytes(), v.GetId())
	})

	t.Run("and the name it looks them up by, which is not their address", func(t *testing.T) {
		x := require.New(t)
		name := func(ref *app.HolderRef, v string) error {
			_, err := b.Walled.Holder().Tell(as, app.HolderTellRequest_builder{Ref: ref, Entry: app.DirectoryEntry_builder{Name: z.Ptr(v)}.Build()}.Build())

			return err
		}
		x.NoError(name(ref, "fpark@corp.contoso.example"))

		v, err := b.Walled.Holder().Get(as, app.HolderGetRequest_builder{
			Ref: app.HolderRef_builder{Named: app.HolderRefByNamed_builder{
				DirectoryName: z.Ptr("fpark@corp.contoso.example"), Tenant: at,
			}.Build()}.Build(),
			Select: app.HolderSelect_builder{DirectoryName: z.Ptr(true), DirectoryAddress: z.Ptr(true)}.Build(),
		}.Build())
		x.NoError(err)
		x.Equal(fred.Bytes(), v.GetId())
		x.Equal("fred.park@contoso.example", v.GetDirectoryAddress(), "a sign-in name and a mail alias, each kept")

		err = name(ref, "FPark@Corp.Contoso.example")
		x.Equal(codes.InvalidArgument, status.Code(err), "compared without regard to case, so kept in one: %v", err)

		other := b.holder(t, ctx, b.Contoso, "frank")
		err = name(app.HolderRef_builder{Id: other.Bytes()}.Build(), "fpark@corp.contoso.example")
		x.Equal(codes.AlreadyExists, status.Code(err), "%v", err)

		x.NoError(name(ref, ""))
		v, err = read(ref)
		x.NoError(err)
		x.Empty(v.GetDirectoryName())
	})

	t.Run("saying one leaves the other", func(t *testing.T) {
		x := require.New(t)
		x.NoError(tell(ref, nil, z.Ptr("fred.p@contoso.example")))
		v, err := read(ref)
		x.NoError(err)
		x.Equal(fredOid, v.GetDirectorySubject())
		x.Equal("fred.p@contoso.example", v.GetDirectoryAddress())
	})

	t.Run("held to the form the real thing would have", func(t *testing.T) {
		x := require.New(t)
		err := tell(ref, z.Ptr("not-a-guid"), nil)
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		err = tell(ref, nil, z.Ptr("Fred@Contoso.example"))
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	})

	t.Run("one person's within a tenant", func(t *testing.T) {
		x := require.New(t)
		gina := b.holder(t, ctx, b.Contoso, "gina")
		other := app.HolderRef_builder{Id: gina.Bytes()}.Build()

		err := tell(other, z.Ptr(fredOid), nil)
		x.Equal(codes.AlreadyExists, status.Code(err), "%v", err)
		err = tell(other, nil, z.Ptr("fred.p@contoso.example"))
		x.Equal(codes.AlreadyExists, status.Code(err), "%v", err)
	})

	t.Run("taken away by saying nothing in its place", func(t *testing.T) {
		x := require.New(t)
		x.NoError(tell(ref, z.Ptr(""), z.Ptr("")))
		v, err := read(ref)
		x.NoError(err)
		x.Empty(v.GetDirectorySubject())
		x.Empty(v.GetDirectoryAddress())

		_, err = read(app.HolderRef_builder{Known: app.HolderRefByKnown_builder{
			DirectorySubject: z.Ptr(fredOid), Tenant: at,
		}.Build()}.Build())
		x.Equal(codes.NotFound, status.Code(err), "%v", err)
	})

	t.Run("not said in a request that makes somebody", func(t *testing.T) {
		admin := b.as(ctx, b.ContosoUser, b.Contoso)
		_, err := b.Walled.Holder().Add(admin, app.HolderAddRequest_builder{
			Tenant: at, Alias: "henry", Name: "Henry", DirectorySubject: z.Ptr(erinOid),
		}.Build())
		require.Error(t, err, "a stamp is written by the verb that keeps it, and by no request")
	})

	t.Run("not about a row a file declares", func(t *testing.T) {
		x := require.New(t)
		h, err := b.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
			Tenant: at, Alias: "front", Name: "Front", Labels: map[string]string{cmd.Declared: "config: login"},
		}.Build())
		x.NoError(err)
		err = tell(app.HolderRef_builder{Id: h.GetId()}.Build(), z.Ptr(erinOid), nil)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	})

	// Nor about the holder `roster app install` made, which says it is an
	// app's (`roster.app`): it was answered OK, and `adopt` then had an id
	// for a holder nobody signs in as (#451). Refused as a declared row is,
	// by the test the directory and the SCIM endpoint ask.
	t.Run("nor about a row an app acts as", func(t *testing.T) {
		x := require.New(t)
		h, err := b.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
			Tenant: at, Alias: "loft", Labels: map[string]string{app.LabelApp: "loft"},
		}.Build())
		x.NoError(err)
		ref := app.HolderRef_builder{Id: h.GetId()}.Build()
		err = tell(ref, z.Ptr(ginaOid), nil)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Equal("ref: this row is what the app loft acts as, and a directory says nothing of it", status.Convert(err).Message())

		got, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: ref, Select: app.HolderSelect_builder{DirectorySubject: z.Ptr(true)}.Build(),
		}.Build())
		x.NoError(err)
		x.Empty(got.GetDirectorySubject(), "what a directory said of an app's holder was kept")
	})
}

// TestATenantWithNoDirectoryIsToldNothing: what `Tell` keeps is a directory's
// word, and a tenant that provisions through no connection has no directory to
// have said it -- whoever is asking.
func TestATenantWithNoDirectoryIsToldNothing(t *testing.T) {
	b, ctx := build(t)
	admin := b.as(ctx, b.ContosoUser, b.Contoso)

	fred := b.holder(t, ctx, b.Contoso, "fred")
	_, err := b.Walled.Holder().Tell(admin, app.HolderTellRequest_builder{
		Ref: app.HolderRef_builder{Id: fred.Bytes()}.Build(), Entry: app.DirectoryEntry_builder{Subject: z.Ptr(fredOid)}.Build(),
	}.Build())
	require.Equal(t, codes.FailedPrecondition, status.Code(err), "%v", err)
}
