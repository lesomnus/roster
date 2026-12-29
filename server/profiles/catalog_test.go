package profiles_test

import (
	"errors"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/profiles"
)

func TestCatalogConfinesProviderReferencesToTheirOwnerAndTenant(t *testing.T) {
	x := require.New(t)
	h, other := person(), person()
	other.SetTenant(h.GetTenant())
	mine, theirs := provider(h, "github", h), provider(h, "github", other)
	mix := provider(h, "composed", h)
	mix.GetSpec().SetBase(ref(mine))
	shared := provider(h, "composed", nil)
	shared.GetSpec().SetBase("roster")
	c := profiles.Catalog{
		Providers: []*rstr.ProfileProvider{mine, theirs, mix, shared},
		Policy:    rstr.TenantProfile_builder{PersonalTypes: []string{"github", "composed"}}.Build(),
	}
	x.NoError(c.Validate())
	for _, allowed := range []string{"", "roster", ref(shared), ref(mine), ref(mix)} {
		x.NoError(c.ValidateChoice(h, allowed))
	}
	x.Error(c.ValidateChoice(h, ref(theirs)))
	x.Error(c.ValidateChoice(other, ref(mix)))
	x.Error(c.ValidateChoice(person(), ref(shared)))
	x.Error(c.ValidateChoice(nil, "roster"))
	x.Error(c.ValidateChoice(h, "default"))
	c.Policy.SetDefaultProvider(ref(mine))
	x.Error(c.Validate())
	c.Policy.SetDefaultProvider(ref(shared))
	c.Policy.SetEnforced([]*rstr.ProfileRule{rule("portrait", ref(mine))})
	x.Error(c.Validate())
	c.Policy.SetEnforced(nil)
	shared.GetSpec().SetBase(ref(mine))
	x.Error(c.Validate())
	shared.GetSpec().SetBase("roster")
	mix.GetSpec().SetRules([]*rstr.ProfileRule{rule("portrait", ref(theirs))})
	x.Error(c.Validate())
	for _, field := range []string{"title", "department", "employee_no"} {
		mix.GetSpec().SetRules([]*rstr.ProfileRule{rule(field, ref(shared))})
		x.Error(c.Validate())
	}
	mix.GetSpec().SetRules(nil)
	x.NoError(c.Validate())
	theirs.SetOwner(person())
	x.Error(c.Validate())
	theirs.SetOwner(other)
	c.Providers = append(c.Providers, provider(person(), "slack", nil))
	x.Error(c.Validate())
}

func TestCatalogChecksEveryBranchAndRejectsCycles(t *testing.T) {
	x := require.New(t)
	h := person()
	a, b := provider(h, "composed", nil), provider(h, "composed", nil)
	c := profiles.Catalog{Providers: []*rstr.ProfileProvider{a, b}}
	a.GetSpec().SetBase(ref(b))
	b.GetSpec().SetRules([]*rstr.ProfileRule{rule("portrait", "roster", ref(a))})
	x.ErrorContains(c.Validate(), "cycle")
	_, err := c.Current(h, nil)
	x.ErrorContains(err, "cycle")
	b.GetSpec().SetRules(nil)
	b.GetSpec().SetBase(ref(b))
	x.ErrorContains(c.Validate(), "cycle")

	// A diamond is legal. Once a shared input disappears a read can
	// continue down the chain, while a new write must repair the reference.
	b.GetSpec().SetBase("roster")
	a.GetSpec().SetRules([]*rstr.ProfileRule{rule("display_name", ref(b), "roster")})
	x.NoError(c.Validate())
	b.SetDateErased(timestamppb.Now())
	x.Error(c.Validate())
	p, err := c.Resolve(h, nil, ref(a))
	x.NoError(err)
	x.Equal("Local Kim", p.GetValues().GetDisplayName())
	x.Equal("roster", p.GetSources()["display_name"])
}

func TestInvalidCatalogsDoNotExposeStoredSettings(t *testing.T) {
	h := person()
	for _, tc := range []struct {
		name    string
		spec    rstr.ProfileProviderSpec_builder
		private bool
	}{
		{"unknown", rstr.ProfileProviderSpec_builder{Kind: "other"}, false},
		{"external base", rstr.ProfileProviderSpec_builder{Kind: "github", Base: "roster"}, false},
		{"external rules", rstr.ProfileProviderSpec_builder{Kind: "slack", Rules: []*rstr.ProfileRule{rule("locale", "roster")}}, false},
		{"connection", rstr.ProfileProviderSpec_builder{Kind: "slack", Connection: "github"}, false},
		{"connection alias", rstr.ProfileProviderSpec_builder{Kind: "github", Connection: "not canonical"}, true},
		{"literal secret", rstr.ProfileProviderSpec_builder{Kind: "slack", SlackSecretRef: "private-data"}, false},
		{"secret on a composition", rstr.ProfileProviderSpec_builder{Kind: "composed", SlackSecretRef: "env:SECRET"}, false},
		{"personal secret", rstr.ProfileProviderSpec_builder{Kind: "slack", SlackSecretRef: "env:SECRET"}, true},
		{"shared default", rstr.ProfileProviderSpec_builder{Kind: "composed", Base: "default"}, false},
		{"alias", rstr.ProfileProviderSpec_builder{Kind: "composed", Base: "slack"}, false},
		{"unknown id", rstr.ProfileProviderSpec_builder{Kind: "composed", Base: uuid.New().String()}, false},
		{"default as field", rstr.ProfileProviderSpec_builder{Kind: "composed", Rules: []*rstr.ProfileRule{rule("locale", "default")}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := provider(h, "", nil)
			p.SetSpec(tc.spec.Build())
			if tc.private {
				p.SetOwner(h)
			}
			err := (profiles.Catalog{Providers: []*rstr.ProfileProvider{p}}).Validate()
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private-data")
			require.NotContains(t, err.Error(), "SECRET")
		})
	}
	for _, policy := range []rstr.TenantProfile_builder{
		{PersonalTypes: []string{"unknown"}}, {PersonalTypes: []string{"slack", "slack"}},
		{Enforced: []*rstr.ProfileRule{rule("email", "roster")}},
		{Enforced: []*rstr.ProfileRule{rule("locale")}},
		{Enforced: []*rstr.ProfileRule{rule("title", "roster", "roster")}},
		{Enforced: []*rstr.ProfileRule{rule("portrait", "roster"), rule("portrait", "roster")}},
	} {
		require.Error(t, (profiles.Catalog{Policy: policy.Build()}).Validate())
	}
	good := provider(h, "slack", nil)
	good.GetSpec().SetSlackSecretRef("env:WORK_SLACK")
	require.NoError(t, (profiles.Catalog{Providers: []*rstr.ProfileProvider{good}}).Validate())
	require.Error(t, (profiles.Catalog{Providers: []*rstr.ProfileProvider{good, good}}).Validate())
	require.Error(t, (profiles.Catalog{Providers: []*rstr.ProfileProvider{nil}}).Validate())
}

func TestConfigurationPlanCanCheckReferencesBeforeResolving(t *testing.T) {
	stopped := errors.New("unavailable provider")
	spec := rstr.ProfileProviderSpec_builder{Kind: "composed", Base: "roster", Rules: []*rstr.ProfileRule{rule("locale", "missing")}}.Build()
	var seen []string
	err := profiles.CheckSharedSpec(spec, func(ref string) error {
		seen = append(seen, ref)
		if ref == "missing" {
			return stopped
		}
		return nil
	})
	require.ErrorIs(t, err, stopped)
	require.Equal(t, []string{"roster", "missing"}, seen)

	policy := rstr.TenantProfile_builder{DefaultProvider: "work", Enforced: []*rstr.ProfileRule{rule("locale", "roster")}}.Build()
	seen = nil
	require.NoError(t, profiles.CheckPolicy(policy, func(ref string) error {
		seen = append(seen, ref)
		return nil
	}))
	require.Equal(t, []string{"work", "roster"}, seen)
	require.ErrorIs(t, profiles.CheckPolicy(policy, func(string) error { return stopped }), stopped)
}

func TestSnapshotsDoNotCrossOwnersOrTenants(t *testing.T) {
	h, other := person(), person()
	other.SetTenant(h.GetTenant())
	shared, private := provider(h, "slack", nil), provider(h, "github", other)
	c := profiles.Catalog{
		Providers: []*rstr.ProfileProvider{shared, private},
		Policy:    rstr.TenantProfile_builder{DefaultProvider: ref(shared), PersonalTypes: []string{"github"}}.Build(),
	}
	v := rstr.ProfileValues_builder{DisplayName: "Another person"}.Build()
	foreign := snapshot(h, shared, v)
	foreign.SetTenantId(person().GetTenant().GetId())
	mismatched := snapshot(h, shared, v)
	mismatched.GetProvider().SetTenant(person().GetTenant())
	s := snapshot(h, shared, v)
	for _, inputs := range [][]*rstr.ProfileSource{
		{foreign}, {mismatched}, {snapshot(other, shared, v)}, {snapshot(h, private, v)}, {s, s}, {nil},
	} {
		got, err := c.Current(h, inputs)
		require.Error(t, err)
		require.Nil(t, got)
	}
}

func TestPersonalSlackRequiresASharedProviderInTheSameTenant(t *testing.T) {
	x := require.New(t)
	h := person()
	shared := provider(h, "slack", nil)
	other := provider(h, "github", nil)
	mine := provider(h, "slack", h)
	c := profiles.Catalog{
		Providers: []*rstr.ProfileProvider{mine, shared, other},
		Policy:    rstr.TenantProfile_builder{PersonalTypes: []string{"slack", "composed"}}.Build(),
	}
	for _, bad := range []string{"", "roster", "default", "name", ref(other), ref(mine), uuid.New().String()} {
		mine.GetSpec().SetSlackProvider(bad)
		x.Error(c.Validate())
		x.Error(c.ValidateEdit(mine))
		x.Error(c.ValidateChoice(h, ref(mine)))
	}
	mine.GetSpec().SetSlackProvider(ref(shared))
	x.NoError(c.Validate())
	x.NoError(c.ValidateEdit(mine))
	x.NoError(c.ValidateChoice(h, ref(mine)))
	c.Policy.SetDefaultProvider(ref(shared))
	x.NoError(c.ValidatePolicy())
	c.Policy.SetDefaultProvider("")
	data := []*rstr.ProfileSource{
		snapshot(h, shared, rstr.ProfileValues_builder{DisplayName: "Shared"}.Build()),
		snapshot(h, mine, rstr.ProfileValues_builder{DisplayName: "Mine"}.Build()),
	}
	h.SetProfileProvider(ref(mine))
	v, err := c.Current(h, data)
	x.NoError(err)
	x.Equal("Mine", v.GetValues().GetDisplayName())
	x.Equal(ref(mine), v.GetSources()["display_name"])

	// The connection is shared. The observations are never inherited.
	v, err = c.Current(h, data[:1])
	x.NoError(err)
	x.Equal("Local Kim", v.GetValues().GetDisplayName())
	shared.SetOwner(h)
	x.Error(c.ValidateEdit(mine))
	shared.SetOwner(nil)
	shared.SetDateErased(timestamppb.Now())
	x.Error(c.ValidateEdit(mine))
	v, err = c.Current(h, data)
	x.NoError(err)
	x.Equal("Local Kim", v.GetValues().GetDisplayName())
	x.Equal("roster", v.GetProvider())

	shared.ClearDateErased()
	shared.SetTenant(person().GetTenant())
	x.Error(c.ValidateEdit(mine))
	shared.SetTenant(h.GetTenant())
	for _, p := range []*rstr.ProfileProvider{shared, other} {
		p.GetSpec().SetSlackProvider(ref(shared))
		x.Error(c.ValidateEdit(p))
		p.GetSpec().SetSlackProvider("")
	}
}

func TestDisconnectedSlackDefinitionsDoNotSupplyStoredValues(t *testing.T) {
	x := require.New(t)
	h := person()
	shared := provider(h, "slack", nil)
	shared.GetSpec().SetSlackSecretRef("")
	mine := provider(h, "slack", h)
	c := profiles.Catalog{
		Providers: []*rstr.ProfileProvider{mine, shared},
		Policy:    rstr.TenantProfile_builder{DefaultProvider: ref(shared), PersonalTypes: []string{"slack"}}.Build(),
	}
	x.Error(profiles.CheckSharedSpec(shared.GetSpec(), func(string) error { return nil }))
	x.Error(c.ValidatePolicy())
	x.Error(c.ValidateEdit(shared))
	x.Error(c.ValidateEdit(mine))
	x.NoError(c.ValidateEdit(nil))
	h.SetProfileProvider(ref(mine))
	data := rstr.ProfileValues_builder{DisplayName: "Stale"}.Build()
	got, err := c.Current(h, []*rstr.ProfileSource{snapshot(h, mine, data), snapshot(h, shared, data)})
	x.NoError(err)
	x.Equal("roster", got.GetProvider())
	x.Equal("Local Kim", got.GetValues().GetDisplayName())
	x.Error(c.ValidateChoice(h, ref(shared)))
	x.Error(c.ValidateChoice(h, ref(mine)))
	c.Policy.SetDefaultProvider("")
	x.NoError(c.ValidatePolicy())
	other := provider(h, "composed", h)
	c.Providers = append(c.Providers, other)
	other.GetSpec().SetBase("roster")
	x.NoError(c.ValidateEdit(other))
	other.GetSpec().SetBase(ref(mine))
	x.Error(c.ValidateEdit(other))
	other.GetSpec().SetBase(ref(other))
	x.ErrorContains(c.ValidateEdit(other), "cycle")
	x.ErrorContains(c.ValidatePolicy(), "cycle")
}
