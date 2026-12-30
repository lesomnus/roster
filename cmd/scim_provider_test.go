package cmd_test

import (
	"testing"
	"time"

	"github.com/lesomnus/protobuf-patch/patch"
	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/pd"
)

// A change to a connection must retire the directory's observations before
// the caller can see the new settings. No edit to the holder is involved.
func TestSCIMProviderKeepsItsIDAndRetiresOldObservations(t *testing.T) {
	x := require.New(t)
	u := profileUsersAt(t)
	ctx := t.Context()
	connections := app.NewConnectionServiceClient(served(t, u.Server))
	u.organisationSays(t, ctx, u.ContosoUser, app.Profile_builder{DisplayName: "Local"}.Build())
	add := app.ConnectionAddRequest_builder{
		Tenant: u.tenant, Name: "directory", ClientId: "test", Issuer: "https://idp.contoso.example", Provisions: true,
	}
	c, err := connections.Add(u.admin, add.Build())
	x.NoError(err)
	read := func(c *app.Connection) *app.ProfileProvider {
		t.Helper()
		p, err := core.SCIMProvider(ctx, u.Ungated, c)
		x.NoError(err)
		x.Equal(c.GetTenant().GetId(), p.GetTenant().GetId())
		x.Nil(p.GetOwner())
		x.Equal("scim", p.GetSpec().GetKind())
		x.Equal(mustId(t, c.GetId()).String(), p.GetSpec().GetConnection())
		return p
	}
	p := read(c)
	id := mustId(t, p.GetId()).String()
	x.False(p.GetSpec().GetScimInactive())
	x.NoError(u.policy(t, app.TenantProfile_builder{
		DefaultProvider: id, Enforced: []*app.ProfileRule{profileRule("display_name", id, "roster")},
	}.Build()))
	h := app.HolderById(u.ContosoUser.Bytes())
	fresh := func() {
		t.Helper()
		_, err := u.Ungated.ProfileProvider().WriteDirectory(ctx, app.ProfileProviderWriteDirectoryRequest_builder{
			Holder: h, Connection: c.GetId(), Fields: []string{"display_name"},
			Values: app.ProfileValues_builder{DisplayName: "From directory"}.Build(),
		}.Build())
		x.NoError(err)
		x.Equal("From directory", u.mine(t, u.alice).GetEffective().GetValues().GetDisplayName())
	}
	retired := func(inactive bool) {
		t.Helper()
		now := read(c)
		x.Equal(p.GetId(), now.GetId())
		x.Equal(inactive, now.GetSpec().GetScimInactive())
		_, err := u.Ungated.ProfileSource().Get(ctx, app.ProfileSourceGetByPair(h, p.Ref()))
		x.Equal(codes.NotFound, status.Code(err))
		mine := u.mine(t, u.alice)
		x.Equal(id, mine.GetPolicy().GetDefaultProvider())
		x.Equal([]string{id, "roster"}, mine.GetPolicy().GetEnforced()[0].GetProviders())
		x.Equal("Local", mine.GetEffective().GetValues().GetDisplayName())
	}

	fresh()
	c, err = connections.Update(u.admin, app.ConnectionUpdateRequest_builder{
		Ref: c.Ref(), DateUpdated: c.GetDateUpdated(), Provisions: z.Ptr(false),
	}.Build())
	x.NoError(err)
	retired(true)
	x.NoError(u.EnsureSCIMProvider(ctx, c))
	retired(true)
	c, err = u.Ungated.Connection().Patch(ctx, app.ConnectionPatchRequest_builder{
		Ref: c.Ref(), DateUpdated: c.GetDateUpdated(), Name: z.Ptr("renamed"), Provisions: z.Ptr(true),
	}.Build())
	x.NoError(err)
	retired(false)
	x.Equal("SCIM · renamed", read(c).GetName())
	fresh()
	c, err = connections.Update(u.admin, app.ConnectionUpdateRequest_builder{
		Ref: c.Ref(), DateUpdated: c.GetDateUpdated(), Issuer: z.Ptr("https://other.contoso.example"),
	}.Build())
	x.NoError(err)
	retired(false)
	fresh()
	c, err = u.Ungated.Connection().Patch(ctx, app.ConnectionPatchRequest_builder{
		Ref: c.Ref(), DateUpdated: c.GetDateUpdated(), SubjectClaim: z.Ptr("oid"),
	}.Build())
	x.NoError(err)
	retired(false)
	fresh()

	// Applying an invalid change rolls back the write and the profile.
	bad, err := patch.New("roster.Connection", patch.Target(patch.Name("issuer")).Assign(patch.Str("https://github.com")))
	x.NoError(err)
	_, err = u.Ungated.Connection().Apply(ctx, app.ConnectionApplyRequest_builder{Ref: c.Ref(), Patch: bad}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err))
	same, err := u.Ungated.Connection().Get(ctx, c.Pick())
	x.NoError(err)
	x.Equal(c.GetIssuer(), same.GetIssuer())
	x.Equal("From directory", u.mine(t, u.alice).GetEffective().GetValues().GetDisplayName())
	off, err := patch.New("roster.Connection", patch.Target(patch.Name("provisions")).Assign(patch.Bool(false)))
	x.NoError(err)
	c, err = u.Ungated.Connection().Apply(ctx, app.ConnectionApplyRequest_builder{Ref: c.Ref(), Patch: off}.Build())
	x.NoError(err)
	retired(true)
	c, err = connections.Update(u.admin, app.ConnectionUpdateRequest_builder{
		Ref: c.Ref(), DateUpdated: c.GetDateUpdated(), Provisions: z.Ptr(true),
	}.Build())
	x.NoError(err)
	fresh()
	_, err = connections.Erase(u.admin, c.Ref())
	x.NoError(err)
	retired(true)
	x.NoError(u.EnsureSCIMProvider(ctx, c)) // the startup list can be stale
	add.Name = c.GetName()
	replacement, err := connections.Add(u.admin, add.Build())
	x.NoError(err)
	x.NotEqual(p.GetId(), read(replacement).GetId())
	retired(true)
}

// The existing row predates managed definitions. A profile with the
// preferred alias already belongs to this tenant and must stay untouched.
func TestSCIMProviderBackfillIsIdempotentAndIgnoresAliasCollisions(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	id := pdid.New(pd.ConnectionDomain)
	row, err := b.Ent.Connection.Create().SetId(id.Uuid()).SetTenantId(b.Contoso.Uuid()).
		SetName("directory").SetIssuer("https://idp.contoso.example").SetClientId("test").
		SetDesc("").SetSecretRef("").SetSubjectClaim("").SetProvisions(true).
		SetDateCreated(time.Now()).SetDateUpdated(time.Now()).Save(ctx)
	x.NoError(err)
	c := row.Proto()
	other, err := b.Ungated.ProfileProvider().Add(ctx, app.ProfileProviderAddRequest_builder{
		Tenant: c.GetTenant().Ref(), Alias: "scim-" + id.String(), Name: "Existing", Spec: app.ProfileProviderSpec_builder{Kind: "github"}.Build(),
	}.Build())
	x.NoError(err)
	missing := func() {
		t.Helper()
		_, err := core.SCIMProvider(ctx, b.Ungated, c)
		x.Equal(codes.NotFound, status.Code(err))
	}
	missing()
	x.Equal(codes.PermissionDenied, status.Code(b.EnsureSCIMProvider(b.as(ctx, b.ContosoUser, b.Contoso), c)))
	closes(t, ctx, b.Ungated, b.Contoso)
	x.NoError(b.EnsureSCIMProviders(ctx))
	missing()
	x.NoError(restores(ctx, b.Ungated, b.Contoso))
	before, err := b.Ent.Audit.Query().Count(ctx)
	x.NoError(err)
	x.NoError(b.EnsureSCIMProviders(ctx))
	p, err := core.SCIMProvider(ctx, b.Ungated, c)
	x.NoError(err)
	x.NotEqual(other.GetId(), p.GetId())
	x.NotEqual(other.GetAlias(), p.GetAlias())
	preserved, err := b.Ungated.ProfileProvider().Get(ctx, other.Pick())
	x.NoError(err)
	x.Equal("github", preserved.GetSpec().GetKind())
	after, err := b.Ent.Audit.Query().Count(ctx)
	x.NoError(err)
	x.Greater(after, before)
	x.NoError(b.EnsureSCIMProvider(ctx, c))
	x.NoError(b.EnsureSCIMProviders(ctx))
	same, err := core.SCIMProvider(ctx, b.Ungated, c)
	x.NoError(err)
	x.Equal(p.GetId(), same.GetId())
	x.Equal(p.GetDateUpdated().AsTime(), same.GetDateUpdated().AsTime())
	again, err := b.Ent.Audit.Query().Count(ctx)
	x.NoError(err)
	x.Equal(after, again)

	// Freeing the natural alias must never create a second managed row.
	_, err = b.Ungated.ProfileProvider().Erase(ctx, other.Ref())
	x.NoError(err)
	x.NoError(b.EnsureSCIMProviders(ctx))
	still, err := core.SCIMProvider(ctx, b.Ungated, c)
	x.NoError(err)
	x.Equal(p.GetId(), still.GetId())
	x.Equal(p.GetAlias(), still.GetAlias())
}
