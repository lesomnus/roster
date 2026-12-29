package cmd_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

const sharedProfiles = `
resources:
  - kind: Tenant
    alias: studio
    config:
      profile:
        fill: true
        default_provider: 018f9a75-0000-8000-8021-000000000002
        personal_types: [github, composed]
        enforced:
          - field: department
            providers: [roster]
  - kind: ProfileProvider
    tenant: studio
    id: 018f9a75-0000-8000-8021-000000000001
    alias: office
    name: Office
    spec: {kind: slack, slack_secret_ref: 'env:STUDIO_SLACK'}
  - kind: ProfileProvider
    tenant: studio
    id: 018f9a75-0000-8000-8021-000000000002
    alias: display
    name: Display
    spec:
      kind: composed
      base: roster
      rules:
        - field: display_name
          providers: [018f9a75-0000-8000-8021-000000000001, roster]
`

func TestDeclaredProfileProvidersAndPolicy(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	b := readBed(t)
	rs, err := cmd.ReadResources(declare(t, sharedProfiles))
	x.NoError(err)
	before := rowsTrail(t, ctx, b)
	plan, err := cmd.ApplyResources(ctx, b.Server, rs, true)
	x.NoError(err)
	x.Equal([]string{"@studio", "@studio/office", "@studio/display"}, plan.Added)
	x.NotEmpty(plan.Rows[0].Unasked)
	x.Equal(before, rowsTrail(t, ctx, b))

	written, err := cmd.ApplyResources(ctx, b.Server, rs, false)
	x.NoError(err)
	x.Equal(plan.Added, written.Added)
	tn := tenantOf(t, ctx, b, "studio")
	cfg := tn.GetConfig().GetProfile()
	x.True(cfg.GetFill())
	x.Equal(rs[2].Id, cfg.GetDefaultProvider())
	x.Equal([]string{"github", "composed"}, cfg.GetPersonalTypes())
	x.Len(cfg.GetEnforced(), 1)
	x.Equal("department", cfg.GetEnforced()[0].GetField())
	x.Equal("profile.fill,profile.default_provider,profile.personal_types,profile.enforced", tn.GetLabels()[cmd.DeclaredConfig])
	get := func(id string) *app.ProfileProvider {
		t.Helper()
		got, err := b.Ungated.ProfileProvider().Get(ctx, app.ProfileProviderGetRequest_builder{
			Ref:    app.ProfileProviderRef_builder{Id: pdid.MustParse(id).Bytes()}.Build(),
			Select: app.ProfileProviderSelect_builder{All: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)
		return got
	}
	x.Equal("env:STUDIO_SLACK", get(rs[1].Id).GetSpec().GetSlackSecretRef())
	v := get(rs[2].Id)
	x.Nil(v.GetOwner())
	x.Contains(v.GetLabels(), cmd.Declared)
	x.Equal([]string{rs[1].Id, "roster"}, v.GetSpec().GetRules()[0].GetProviders())

	after := rowsTrail(t, ctx, b)
	same, err := cmd.ApplyResources(ctx, b.Server, rs, false)
	x.NoError(err)
	x.Equal(plan.Added, same.Same)
	x.Equal(after, rowsTrail(t, ctx, b))

	// A changed definition keeps its ID. Settings explicitly emptied are
	// cleared and a setting no longer in the file retains its value.
	edited := strings.NewReplacer("name: Display", "name: Studio", "[github, composed]", "[]", "default_provider: "+rs[2].Id, "default_provider: roster", "fill: true", "").Replace(sharedProfiles)
	edit := rowsApplied(t, ctx, b, edited)
	x.Equal([]string{"@studio", "@studio/display"}, edit.Changed)
	x.Equal([]string{"name"}, edit.Rows[2].Fields)
	x.Equal("Studio", get(rs[2].Id).GetName())
	cfg = tenantOf(t, ctx, b, "studio").GetConfig().GetProfile()
	x.True(cfg.GetFill())
	x.Empty(cfg.GetPersonalTypes())
	x.Equal("roster", cfg.GetDefaultProvider())
	rs[1].Id = pdid.New(pd.ProfileProviderDomain).String()
	_, err = cmd.ApplyResources(ctx, b.Server, rs, false)
	x.ErrorContains(err, "different profile provider UUID")
}

func TestProfileResourceKeysAreCheckedBeforeProvisioning(t *testing.T) {
	for _, test := range []struct{ old, new, want string }{
		{"field: department", "filed: department", "config.profile.enforced[0].filed"},
		{"field: display_name", "fields: display_name", "spec.rules[0].fields"},
		{"name: Office", "owner: alice", "owner"},
		{"env:STUDIO_SLACK", "private-example-value", "slack_secret_ref"},
		{"018f9a75-0000-8000-8021-000000000001", "018f9a75-0000-8000-8001-000000000001", "profile provider UUID"},
		{"base: roster", "base: office", "UUID"},
		{"alias: display", "alias: office", "two entries"},
		{"alias: office", "alias: roster", "alias"},
		{"[github, composed]", "[github, github]", "duplicate personal profile type"},
		{"[roster]", "[office]", "UUID"},
		{"department", "password", "unknown profile field"},
		{"base: roster", "base: 018f9a75-0000-8000-8021-000000000002", "declare each source"},
		{"tenant: studio", "tenant: elsewhere", "another tenant"},
	} {
		_, err := cmd.ReadResources(declare(t, strings.ReplaceAll(sharedProfiles, test.old, test.new)))
		require.ErrorContains(t, err, test.want)
		require.NotContains(t, err.Error(), "private-example-value")
	}
}

func TestSharedProfileCLI(t *testing.T) {
	c := seeded(t)
	run := func(args ...string) string {
		t.Helper()
		out, err := entities(t, c, args...)
		require.NoError(t, err)
		return out
	}
	ref := "@contoso/work"
	run("profile-provider", "add", ref, `{"name":"Work","spec":{"kind":"slack"}}`)
	read := func() map[string]any {
		t.Helper()
		var row map[string]any
		require.NoError(t, json.Unmarshal([]byte(run("profile-provider", "get", "-o", "json", ref)), &row))
		return row
	}
	row := read()
	require.Equal(t, "Work", row["name"])
	run("profile-provider", "update", ref, fmt.Sprintf(`{"name":"Team","date_updated":%q}`, row["dateUpdated"]))
	require.Equal(t, "Team", read()["name"])
	require.Contains(t, run("profile-provider", "resolve", "-o", "json", "@contoso/admin"), "roster")
	run("profile-provider", "erase", ref)
	_, err := entities(t, c, "me", "profile", "get")
	require.ErrorContains(t, err, "client.addr")
}

func TestPersonalProfileCLI(t *testing.T) {
	b := cliUp(t, app.MeService_Get_FullMethodName, app.ProfileProviderService_Mine_FullMethodName, app.ProfileProviderService_Choose_FullMethodName, app.ProfileProviderService_SaveMine_FullMethodName, app.ProfileProviderService_EraseMine_FullMethodName)
	ctx := t.Context()
	x := require.New(t)
	tenant := app.TenantRef_builder{Id: b.Tenant.GetId()}.Build()
	tn, err := b.Server.Ungated.Tenant().Get(ctx, app.TenantGetRequest_builder{Ref: tenant}.Build())
	x.NoError(err)
	_, err = b.Server.Ungated.Tenant().Update(ctx, app.TenantUpdateRequest_builder{
		Ref: tenant, DateUpdated: tn.GetDateUpdated(),
		Config: app.TenantConfig_builder{Profile: app.TenantProfile_builder{PersonalTypes: []string{"composed"}}.Build()}.Build(),
	}.Build())
	x.NoError(err)
	run := func(args ...string) string {
		t.Helper()
		out, err := cliRun(t, &b.Hers, append([]string{"me", "profile"}, args...)...)
		x.NoError(err)
		return out
	}
	var mine map[string]any
	x.NoError(json.Unmarshal([]byte(run("save", "-o", "json", `{"name":"Mine","spec":{"kind":"composed","base":"roster"}}`)), &mine))
	id := mine["id"].(string)
	x.Contains(run("preview", "-o", "json", id), id)
	x.Empty(holderOf(t, b, b.Alice.GetId()).GetProfileProvider())
	run("choose", id)
	x.Equal(id, holderOf(t, b, b.Alice.GetId()).GetProfileProvider())
	x.Empty(holderOf(t, b, b.Bob.GetId()).GetProfileProvider())
	run("save", fmt.Sprintf(`{"id":%q,"name":"Renamed","date_updated":%q,"spec":{"kind":"composed","base":"roster"}}`, id, mine["dateUpdated"]))
	x.Contains(run("get", "-o", "json"), "Renamed")
	run("choose", "roster")
	x.Equal("roster", holderOf(t, b, b.Alice.GetId()).GetProfileProvider())
	run("reset")
	x.Empty(holderOf(t, b, b.Alice.GetId()).GetProfileProvider())
	run("erase", id)
	x.NotContains(run("get", "-o", "json"), id)
}
