package cmd_test

import (
	"context"
	"image/color"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/trail"

	"github.com/lesomnus/roster/internal/ent"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/forget"
)

// Only the administrator has a binding. The two people choosing profiles
// exercise the same RPCs as the account page, through the served policy.
type profileUsers struct {
	*built
	tenant            *app.TenantRef
	tenants           app.TenantServiceClient
	admin, alice, bob context.Context
	providers         app.ProfileProviderServiceClient
	sources           app.ProfileSourceServiceClient
	me                app.MeServiceClient
}

func profileUsersAt(t *testing.T) *profileUsers {
	t.Helper()
	b, ctx := build(t)
	admin := b.holder(t, ctx, b.Contoso, "profile-manager")
	b.mayAnything(admin, b.Contoso)
	bob := b.holder(t, ctx, b.Contoso, "bob")
	b.organisationSays(t, ctx, bob, app.Profile_builder{DisplayName: "Bob"}.Build())
	c := served(t, b.Server)
	return &profileUsers{
		built:     b,
		tenant:    app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		tenants:   app.NewTenantServiceClient(c),
		admin:     asOverTheWire(ctx, admin),
		alice:     asOverTheWire(ctx, b.ContosoUser),
		bob:       asOverTheWire(ctx, bob),
		providers: app.NewProfileProviderServiceClient(c),
		sources:   app.NewProfileSourceServiceClient(c),
		me:        app.NewMeServiceClient(c),
	}
}

func (u *profileUsers) policy(t *testing.T, p *app.TenantProfile) error {
	t.Helper()
	v, err := u.tenants.Get(u.admin, app.TenantGetRequest_builder{Ref: u.tenant}.Build())
	require.NoError(t, err)
	_, err = u.tenants.Update(u.admin, app.TenantUpdateRequest_builder{
		Ref: u.tenant, DateUpdated: v.GetDateUpdated(), Config: app.TenantConfig_builder{Profile: p}.Build(),
	}.Build())
	return err
}

func (u *profileUsers) mine(t *testing.T, as context.Context) *app.ProfileProviderMineResponse {
	t.Helper()
	got, err := u.providers.Mine(as, app.ProfileProviderMineRequest_builder{}.Build())
	require.NoError(t, err)
	return got
}

func (u *profileUsers) choose(as context.Context, provider string) error {
	_, err := u.providers.Choose(as, app.ProfileProviderChooseRequest_builder{Provider: provider}.Build())
	return err
}

func profileRule(field string, sources ...string) *app.ProfileRule {
	return app.ProfileRule_builder{Field: field, Providers: sources}.Build()
}

func TestProfileProviderRefreshLeavesTheOriginalIntact(t *testing.T) {
	x := require.New(t)
	u := profileUsersAt(t)
	ctx, who := t.Context(), u.ContosoUser
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()
	u.organisationSays(t, ctx, who, app.Profile_builder{
		DisplayName: "Alice", Locale: "en-US", TimeZone: "Asia/Seoul",
		Department: "Accounts", Title: "Analyst", EmployeeNo: "A-1",
	}.Build())
	_, err := u.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
		Ref: ref, DateUpdated: u.profileOf(t, ctx, who).GetDateUpdated(), Image: face(t, 200, color.White),
	}.Build())
	x.NoError(err)
	before := u.profileOf(t, ctx, who)
	x.NotEmpty(before.GetPortrait().GetVariants())
	email := proves(t, ctx, u.Server, who, "alice@contoso.example")
	u.addressOf(t, ctx, who, "unverified@contoso.example")
	me := func() *app.MeGetResponse {
		t.Helper()
		v, err := u.me.Get(u.alice, app.MeGetRequest_builder{}.Build())
		x.NoError(err)
		return v
	}
	x.Equal("Alice", me().GetName())
	x.Equal("roster", u.mine(t, u.alice).GetEffective().GetProvider())

	// The deployment supplies the reference. The tenant can then give
	// everyone a composition without giving anyone the reference.
	integration := app.ProfileProviderAddRequest_builder{
		Tenant: u.tenant, Alias: "work", Name: "Work",
		Spec: app.ProfileProviderSpec_builder{Kind: "slack", SlackSecretRef: "env:CONTOSO_SLACK"}.Build(),
	}.Build()
	_, err = u.providers.Add(u.admin, integration)
	x.Equal(codes.PermissionDenied, status.Code(err), "a tenant cannot pick the deployment's secret")
	slack, err := u.Ungated.ProfileProvider().Add(ctx, integration)
	x.NoError(err)
	work := mustId(t, slack.GetId()).String()
	shared, err := u.providers.Add(u.admin, app.ProfileProviderAddRequest_builder{
		Tenant: u.tenant, Alias: "company", Name: "Company",
		Spec: app.ProfileProviderSpec_builder{Kind: "composed", Base: work,
			Rules: []*app.ProfileRule{profileRule("time_zone", "roster", work)},
		}.Build(),
	}.Build())
	x.NoError(err)
	defaultID := mustId(t, shared.GetId()).String()
	x.NoError(u.policy(t, app.TenantProfile_builder{
		DefaultProvider: defaultID, Enforced: []*app.ProfileRule{profileRule("locale", "roster")},
	}.Build()))
	x.Equal("Alice", me().GetName(), "nothing has been fetched yet")

	// The sync worker writes a separate observation for this holder.
	const image = "https://avatars.slack-edge.com/2026-01-01/123_abc_512.png"
	source, err := u.Ungated.ProfileSource().Add(ctx, app.ProfileSourceAddRequest_builder{
		Holder: ref, Provider: app.ProfileProviderRef_builder{Id: slack.GetId()}.Build(),
		AnchorId: email.GetId(), Workspace: "T12345", Subject: "U12345",
		Values: app.ProfileValues_builder{DisplayName: "Alice at work", Picture: image, Locale: "ko-KR", TimeZone: "America/New_York"}.Build(),
	}.Build())
	x.NoError(err)
	mine := u.mine(t, u.alice)
	x.Empty(mine.GetSelected())
	x.Len(mine.GetProviders(), 2)
	for _, p := range mine.GetProviders() {
		x.Empty(p.GetSpec().GetSlackSecretRef())
	}
	current := mine.GetEffective()
	x.Equal(defaultID, current.GetProvider())
	x.Equal("Alice at work", current.GetValues().GetDisplayName())
	x.Equal(work, current.GetSources()["display_name"])
	x.Equal(image, current.GetValues().GetPicture())
	x.Equal(work, current.GetSources()["portrait"])
	x.Equal("Asia/Seoul", current.GetValues().GetTimeZone())
	x.Equal("roster", current.GetSources()["time_zone"])
	x.Equal("en-US", current.GetValues().GetLocale())
	x.Equal("Accounts", current.GetValues().GetDepartment())
	x.Equal("A-1", current.GetValues().GetEmployeeNo())
	x.Equal("Analyst", current.GetValues().GetTitle())
	x.Equal("Bob", u.mine(t, u.bob).GetEffective().GetValues().GetDisplayName())
	x.True(proto.Equal(current, me().GetEffectiveProfile()))
	resolved, err := u.providers.Resolve(u.admin, app.ProfileProviderResolveRequest_builder{Holder: ref}.Build())
	x.NoError(err)
	x.True(proto.Equal(current, resolved))

	preview, err := u.providers.Mine(u.alice, app.ProfileProviderMineRequest_builder{Preview: "roster"}.Build())
	x.NoError(err)
	x.Equal("Alice", preview.GetEffective().GetValues().GetDisplayName())
	x.Equal("Alice at work", me().GetName(), "a preview changed the selection")
	x.NoError(u.choose(u.alice, "roster"))
	x.Equal("Alice", me().GetName())
	x.NoError(u.choose(u.alice, ""))
	x.Equal("Alice at work", me().GetName())

	at := app.ProfileSourceRef_builder{Id: source.GetId()}.Build()
	_, err = u.sources.Get(u.alice, app.ProfileSourceGetRequest_builder{Ref: at}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
	_, err = u.sources.Get(u.admin, app.ProfileSourceGetRequest_builder{Ref: at}.Build())
	x.Equal(codes.Unimplemented, status.Code(err), "%v", err)
	_, err = u.sources.Erase(u.admin, at)
	x.Equal(codes.Unimplemented, status.Code(err), "%v", err)
	_, err = u.Ungated.ProfileSource().Patch(ctx, app.ProfileSourcePatchRequest_builder{
		Ref: at, DateUpdated: source.GetDateUpdated(), Values: app.ProfileValues_builder{DisplayName: "Updated at work"}.Build(),
	}.Build())
	x.NoError(err)
	v := me()
	x.Equal("Updated at work", v.GetName())
	x.Equal("roster", v.GetEffectiveProfile().GetSources()["portrait"], "the new observation had no picture")
	x.Equal(who.Bytes(), v.GetId())
	x.Equal(before.GetAlias(), v.GetAlias())
	x.Empty(v.GetIdentities())
	x.Empty(v.GetMethods())
	x.Empty(v.GetGroups())
	x.Len(v.GetEmails(), 2)
	x.Nil(v.GetEmails()[1].GetDateVerified())
	_, err = u.Ungated.Email().Erase(ctx, app.EmailRef_builder{Id: email.GetId()}.Build())
	x.NoError(err)
	_, err = u.Ungated.ProfileSource().Get(ctx, source.Pick())
	x.Equal(codes.NotFound, status.Code(err))
	x.Equal("Alice", me().GetName(), "a disconnected address still supplies a profile")
	after := u.profileOf(t, ctx, who)
	x.True(proto.Equal(before.GetProfile(), after.GetProfile()))
	x.True(proto.Equal(before.GetPortrait(), after.GetPortrait()))
}

func TestProfileProviderPersonalDefinitionsBelongToOneHolder(t *testing.T) {
	x := require.New(t)
	u := profileUsersAt(t)
	spec := app.ProfileProviderSpec_builder{
		Kind: "composed", Base: "default", Rules: []*app.ProfileRule{profileRule("display_name", "roster")},
	}.Build()
	add := app.ProfileProviderSaveMineRequest_builder{Name: "My preferences", Spec: spec}.Build()
	_, err := u.providers.SaveMine(u.alice, add)
	x.Equal(codes.PermissionDenied, status.Code(err), "personal definitions are off by default")
	x.NoError(u.policy(t, app.TenantProfile_builder{PersonalTypes: []string{"composed"}}.Build()))
	_, err = u.providers.SaveMine(u.alice, app.ProfileProviderSaveMineRequest_builder{
		Name: "Organization", Spec: app.ProfileProviderSpec_builder{
			Kind: "composed", Rules: []*app.ProfileRule{profileRule("title", "roster")},
		}.Build(),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "a personal provider cannot choose the source of a job title")

	private, err := u.providers.SaveMine(u.alice, add)
	x.NoError(err)
	id := mustId(t, private.GetId()).String()
	rename := app.ProfileProviderSaveMineRequest_builder{
		Id: private.GetId(), DateUpdated: private.GetDateUpdated(), Name: "Updated preferences", Spec: spec,
	}.Build()
	remove := app.ProfileProviderEraseMineRequest_builder{Id: private.GetId()}.Build()

	// Knowing an identifier does not grant another holder a preview or
	// a reference, even through their own composition.
	for _, p := range u.mine(t, u.bob).GetProviders() {
		x.NotEqual(private.GetId(), p.GetId())
	}
	x.Equal(codes.InvalidArgument, status.Code(u.choose(u.bob, id)))
	_, err = u.providers.Mine(u.bob, app.ProfileProviderMineRequest_builder{Preview: id}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err))
	_, err = u.providers.SaveMine(u.bob, app.ProfileProviderSaveMineRequest_builder{
		Name: "Another composition", Spec: app.ProfileProviderSpec_builder{Kind: "composed", Base: id}.Build(),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err))
	_, err = u.providers.SaveMine(u.bob, rename)
	x.Equal(codes.NotFound, status.Code(err))
	_, err = u.providers.EraseMine(u.bob, remove)
	x.Equal(codes.NotFound, status.Code(err))
	_, err = u.providers.Get(u.admin, app.ProfileProviderGetRequest_builder{
		Ref: app.ProfileProviderRef_builder{Id: private.GetId()}.Build(),
	}.Build())
	x.Equal(codes.NotFound, status.Code(err))

	updated, err := u.providers.SaveMine(u.alice, rename)
	x.NoError(err)
	x.Equal(private.GetId(), updated.GetId())
	x.Equal("Updated preferences", updated.GetName())
	x.NoError(u.choose(u.alice, id))
	x.Equal(id, u.mine(t, u.alice).GetSelected())
	x.Empty(u.mine(t, u.bob).GetSelected())

	// Removing a type disables existing choices as well as new ones. The
	// owner can still remove the old definition.
	x.NoError(u.policy(t, app.TenantProfile_builder{}.Build()))
	x.Equal("roster", u.mine(t, u.alice).GetEffective().GetProvider())
	x.Equal(codes.InvalidArgument, status.Code(u.choose(u.alice, id)))
	_, err = u.providers.EraseMine(u.alice, remove)
	x.NoError(err)
	x.Empty(u.mine(t, u.alice).GetSelected())
	x.NoError(u.policy(t, app.TenantProfile_builder{PersonalTypes: []string{"composed"}}.Build()))
	x.Equal(codes.InvalidArgument, status.Code(u.choose(u.alice, id)), "re-enabling the type must not revive a deleted definition")
}

func TestProfileProviderReferencesStayWithinATenantAndCannotCycle(t *testing.T) {
	x := require.New(t)
	u := profileUsersAt(t)
	ctx := t.Context()
	composed := func(base string) *app.ProfileProviderSpec {
		return app.ProfileProviderSpec_builder{Kind: "composed", Base: base}.Build()
	}
	first := app.ProfileProviderAddRequest_builder{Tenant: u.tenant, Alias: "local", Name: "Local", Spec: composed("roster")}.Build()
	_, err := u.providers.Add(u.alice, first)
	x.Equal(codes.PermissionDenied, status.Code(err))
	a, err := u.providers.Add(u.admin, first)
	x.NoError(err)
	id := mustId(t, a.GetId()).String()
	b, err := u.providers.Add(u.admin, app.ProfileProviderAddRequest_builder{
		Tenant: u.tenant, Alias: "company", Name: "Company", Spec: composed(id),
	}.Build())
	x.NoError(err)
	defaultID := mustId(t, b.GetId()).String()
	x.NoError(u.policy(t, app.TenantProfile_builder{DefaultProvider: defaultID}.Build()))
	ref := app.ProfileProviderRef_builder{Id: a.GetId()}.Build()
	_, err = u.providers.Update(u.admin, app.ProfileProviderUpdateRequest_builder{
		Ref: ref, DateUpdated: a.GetDateUpdated(), Spec: composed(defaultID),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err))
	_, err = u.providers.Erase(u.admin, ref)
	x.Equal(codes.FailedPrecondition, status.Code(err))

	other, err := u.Ungated.ProfileProvider().Add(ctx, app.ProfileProviderAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: u.Fabrikam.Bytes()}.Build(),
		Alias:  "local", Name: "Local", Spec: composed("roster"),
	}.Build())
	x.NoError(err)
	foreign := mustId(t, other.GetId()).String()
	x.Equal(codes.InvalidArgument, status.Code(u.choose(u.alice, foreign)))
	x.Equal(codes.InvalidArgument, status.Code(u.policy(t, app.TenantProfile_builder{DefaultProvider: foreign}.Build())))
	_, err = u.providers.Update(u.admin, app.ProfileProviderUpdateRequest_builder{
		Ref: ref, DateUpdated: a.GetDateUpdated(), Spec: composed(foreign),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err))
	x.Equal(defaultID, u.mine(t, u.alice).GetEffective().GetProvider(), "a refused edit changed the default")
}

func TestProfileProviderRetirementKeepsTheOtherPersonalChoices(t *testing.T) {
	x := require.New(t)
	u := profileUsersAt(t)
	x.NoError(u.policy(t, app.TenantProfile_builder{PersonalTypes: []string{"composed"}}.Build()))
	work, err := u.providers.Add(u.admin, app.ProfileProviderAddRequest_builder{
		Tenant: u.tenant, Alias: "work", Name: "Work", Spec: app.ProfileProviderSpec_builder{Kind: "github"}.Build(),
	}.Build())
	x.NoError(err)
	id := mustId(t, work.GetId()).String()
	save := func(as context.Context, base string, rules ...*app.ProfileRule) *app.ProfileProvider {
		t.Helper()
		v, err := u.providers.SaveMine(as, app.ProfileProviderSaveMineRequest_builder{
			Name: "Preferences", Spec: app.ProfileProviderSpec_builder{Kind: "composed", Base: base, Rules: rules}.Build(),
		}.Build())
		x.NoError(err)
		return v
	}
	alice := save(u.alice, id)
	bob := save(u.bob, "default", profileRule("portrait", id, "roster"))
	choice := mustId(t, alice.GetId()).String()
	x.NoError(u.choose(u.alice, choice))

	// One shared source supplies the base for one person and a single
	// field for another. Retiring that source leaves both choices usable.
	_, err = u.providers.Erase(u.admin, work.Ref())
	x.NoError(err)
	mine := u.mine(t, u.alice)
	x.Equal(choice, mine.GetSelected())
	x.Len(mine.GetProviders(), 1)
	x.Equal("default", mine.GetProviders()[0].GetSpec().GetBase())
	others := u.mine(t, u.bob).GetProviders()
	x.Len(others, 1)
	x.Equal(bob.GetId(), others[0].GetId())
	rules := others[0].GetSpec().GetRules()
	x.Len(rules, 1)
	x.Equal([]string{"roster"}, rules[0].GetProviders())
	_, err = u.providers.EraseMine(u.alice, app.ProfileProviderEraseMineRequest_builder{Id: alice.GetId()}.Build())
	x.NoError(err)
	x.Empty(u.mine(t, u.alice).GetSelected())
}

func TestProfileProviderPrivateObservationsEndWithTheirOwner(t *testing.T) {
	x := require.New(t)
	u := profileUsersAt(t)
	ctx, who := t.Context(), u.ContosoUser
	u.organisationSays(t, ctx, who, app.Profile_builder{DisplayName: "Alice"}.Build())
	u.connected(t, ctx, u.Contoso, "entra", "github")
	u.identity(t, ctx, who, "entra", "original")
	linked := u.identity(t, ctx, who, "github", "12345")
	x.NoError(u.policy(t, app.TenantProfile_builder{PersonalTypes: []string{"github"}}.Build()))
	spec := app.ProfileProviderSpec_builder{Kind: "github"}.Build()
	shared, err := u.providers.Add(u.admin, app.ProfileProviderAddRequest_builder{
		Tenant: u.tenant, Alias: "work", Name: "Work", Spec: spec,
	}.Build())
	x.NoError(err)
	private, err := u.providers.SaveMine(u.alice, app.ProfileProviderSaveMineRequest_builder{
		Name: "My GitHub", Spec: spec,
	}.Build())
	x.NoError(err)
	x.NoError(u.choose(u.alice, mustId(t, private.GetId()).String()))
	observe := func(p *app.ProfileProvider, name string) *app.ProfileSource {
		t.Helper()
		source, err := u.Ungated.ProfileSource().Add(ctx, app.ProfileSourceAddRequest_builder{
			Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(), Provider: p.Ref(),
			Workspace: "github.com", Subject: linked.GetSubject(), AnchorId: linked.GetId(),
			Values: app.ProfileValues_builder{DisplayName: name}.Build(),
		}.Build())
		x.NoError(err)
		return source
	}
	work := observe(shared, "At work")
	personal := observe(private, "My GitHub name")
	x.Equal("My GitHub name", u.mine(t, u.alice).GetEffective().GetValues().GetDisplayName())
	_, err = u.Ungated.Identity().Erase(ctx, linked.Ref())
	x.NoError(err)
	for _, s := range []*app.ProfileSource{work, personal} {
		_, err = u.Ungated.ProfileSource().Get(ctx, s.Pick())
		x.Equal(codes.NotFound, status.Code(err))
	}
	x.Equal("Alice", u.mine(t, u.alice).GetEffective().GetValues().GetDisplayName())

	// The profile preference and both snapshots go with the person. Only the
	// shared definition survives until the tenant itself is destroyed.
	_, err = forget.Forget(ctx, u.Ent, u.Assets, who, trail.Policy{}, audit.Contents{}, nil)
	x.NoError(err)
	h, err := u.Ent.Holder.Get(ctx, who.Uuid())
	x.NoError(err)
	x.Empty(h.ProfileProvider)
	for _, source := range []*app.ProfileSource{work, personal} {
		_, err = u.Ent.ProfileSource.Get(ctx, mustId(t, source.GetId()).Uuid())
		x.True(ent.IsNotFound(err), "observation remains after forgetting its holder")
	}
	_, err = u.Ent.ProfileProvider.Get(ctx, mustId(t, private.GetId()).Uuid())
	x.True(ent.IsNotFound(err), "private definition remains after forgetting its owner")
	sharedID := mustId(t, shared.GetId()).Uuid()
	_, err = u.Ent.ProfileProvider.Get(ctx, sharedID)
	x.NoError(err)
	closes(t, ctx, u.Ungated, u.Contoso)
	_, err = forget.DestroyTenant(ctx, u.Ent, u.Assets, u.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.NoError(err)
	_, err = u.Ent.ProfileProvider.Get(ctx, sharedID)
	x.True(ent.IsNotFound(err), "shared definition remains after destroying its tenant")
}

// Personal Slack rows refer to a shared integration by ID, never to a
// credential or to another person's output. Changing the integration retires
// both sets of observations in the same transaction.
func TestProfileProviderPersonalSlackFollowsOneSharedIntegration(t *testing.T) {
	x := require.New(t)
	u := profileUsersAt(t)
	ctx := t.Context()
	u.organisationSays(t, ctx, u.ContosoUser, app.Profile_builder{DisplayName: "Alice"}.Build())
	email := proves(t, ctx, u.Server, u.ContosoUser, "alice@contoso.example")
	hold := app.HolderById(u.ContosoUser.Bytes())
	shared := func(tenant *app.TenantRef, alias, secret string) *app.ProfileProvider {
		t.Helper()
		p, err := u.Ungated.ProfileProvider().Add(ctx, app.ProfileProviderAddRequest_builder{
			Tenant: tenant, Alias: alias, Name: "Work",
			Spec: app.ProfileProviderSpec_builder{Kind: "slack", SlackSecretRef: secret}.Build(),
		}.Build())
		x.NoError(err)
		return p
	}
	office := shared(u.tenant, "office", "env:OFFICE")
	foreign := shared(app.TenantById(u.Fabrikam.Bytes()), "office", "env:FABRIKAM")
	id := mustId(t, office.GetId()).String()
	save := func(target, secret string) (*app.ProfileProvider, error) {
		return u.providers.SaveMine(u.alice, app.ProfileProviderSaveMineRequest_builder{
			Name: "My Slack", Spec: app.ProfileProviderSpec_builder{Kind: "slack", SlackProvider: target, SlackSecretRef: secret}.Build(),
		}.Build())
	}
	_, err := save(id, "")
	x.Equal(codes.PermissionDenied, status.Code(err))
	x.NoError(u.policy(t, app.TenantProfile_builder{PersonalTypes: []string{"slack"}}.Build()))
	for _, bad := range []string{"", "office", mustId(t, foreign.GetId()).String()} {
		_, err = save(bad, "")
		x.Equal(codes.InvalidArgument, status.Code(err))
	}
	_, err = save(id, "env:OFFICE")
	x.Equal(codes.PermissionDenied, status.Code(err))
	mine, err := save(id, "")
	x.NoError(err)
	selected := mustId(t, mine.GetId()).String()
	x.NoError(u.choose(u.alice, selected))
	x.Equal(codes.InvalidArgument, status.Code(u.choose(u.bob, selected)))
	x.Equal(id, mine.GetSpec().GetSlackProvider())
	observe := func(p *app.ProfileProvider, name string) *app.ProfileSource {
		t.Helper()
		row, err := u.Ungated.ProfileSource().Add(ctx, app.ProfileSourceAddRequest_builder{
			Provider: p.Ref(), Holder: hold, AnchorId: email.GetId(), Workspace: "T1", Subject: "U1",
			Values: app.ProfileValues_builder{DisplayName: name}.Build(),
		}.Build())
		x.NoError(err)
		return row
	}
	gone := func(row *app.ProfileSource) {
		t.Helper()
		_, err := u.Ungated.ProfileSource().Get(ctx, row.Pick())
		x.Equal(codes.NotFound, status.Code(err))
	}
	work := observe(office, "Shared")
	x.Equal("Alice", u.mine(t, u.alice).GetEffective().GetValues().GetDisplayName())
	personal := observe(mine, "Private")
	got := u.mine(t, u.alice)
	x.Equal(selected, got.GetSelected())
	x.Equal("Private", got.GetEffective().GetValues().GetDisplayName())
	x.Equal("Bob", u.mine(t, u.bob).GetEffective().GetValues().GetDisplayName())

	_, err = u.Ungated.ProfileProvider().Patch(ctx, app.ProfileProviderPatchRequest_builder{
		Ref: office.Ref(), DateUpdated: office.GetDateUpdated(),
		Spec: app.ProfileProviderSpec_builder{Kind: "slack", SlackSecretRef: "env:NEW_OFFICE"}.Build(),
	}.Build())
	x.NoError(err)
	gone(work)
	gone(personal)
	x.Equal(selected, u.mine(t, u.alice).GetSelected())
	x.Equal("Alice", u.mine(t, u.alice).GetEffective().GetValues().GetDisplayName())
	personal = observe(mine, "New workspace")
	x.Equal("New workspace", u.mine(t, u.alice).GetEffective().GetValues().GetDisplayName())

	_, err = u.providers.Erase(u.admin, office.Ref())
	x.NoError(err)
	gone(personal)
	got = u.mine(t, u.alice)
	x.Empty(got.GetSelected())
	x.Len(got.GetProviders(), 1)
	x.Empty(got.GetProviders()[0].GetSpec().GetSlackProvider())
	x.Equal("Alice", got.GetEffective().GetValues().GetDisplayName())
	x.Equal(codes.InvalidArgument, status.Code(u.choose(u.alice, selected)))
	me, err := u.me.Get(u.alice, &app.MeGetRequest{})
	x.NoError(err, "a disconnected provider must leave sign-in available")
	x.Equal("Alice", me.GetName())

	// Recreating the shared alias never reconnects a personal provider.
	// Only an explicit edit by its owner can do so.
	replacement := shared(u.tenant, "office", "env:SECOND")
	x.Equal(codes.InvalidArgument, status.Code(u.choose(u.alice, selected)))
	_, err = u.providers.SaveMine(u.alice, app.ProfileProviderSaveMineRequest_builder{
		Id: mine.GetId(), DateUpdated: got.GetProviders()[0].GetDateUpdated(), Name: "Reconnected",
		Spec: app.ProfileProviderSpec_builder{Kind: "slack", SlackProvider: mustId(t, replacement.GetId()).String()}.Build(),
	}.Build())
	x.NoError(err)
	x.NoError(u.choose(u.alice, selected))
	personal = observe(mine, "Replacement")
	_, err = u.providers.Update(u.admin, app.ProfileProviderUpdateRequest_builder{
		Ref: replacement.Ref(), DateUpdated: replacement.GetDateUpdated(), Spec: app.ProfileProviderSpec_builder{Kind: "github"}.Build(),
	}.Build())
	x.NoError(err)
	gone(personal)
	x.Empty(u.mine(t, u.alice).GetSelected())
	_, err = u.providers.EraseMine(u.alice, app.ProfileProviderEraseMineRequest_builder{Id: mine.GetId()}.Build())
	x.NoError(err)
}
