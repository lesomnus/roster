package profiles_test

import (
	"strings"
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/profiles"
)

func scimProvider(h *rstr.Holder) *rstr.ProfileProvider {
	p := provider(h, "scim", nil)
	p.GetSpec().SetConnection(pdid.New(25).String())
	return p
}

func TestSCIMProfileChoiceAndOrganizationPolicy(t *testing.T) {
	x := require.New(t)
	h := person()
	directory := scimProvider(h)
	key := ref(directory)
	data := snapshot(h, directory, rstr.ProfileValues_builder{
		DisplayName: "Directory Kim", Department: "Engineering", Title: "Lead", EmployeeNo: "D-42",
	}.Build())
	c := profiles.Catalog{Providers: []*rstr.ProfileProvider{directory}}
	x.True(profiles.ActiveSCIM(directory))
	x.NoError(c.Validate())
	x.NoError(c.ValidateChoice(h, key))
	raw := []*rstr.ProfileSource{data}
	v, err := c.Resolve(h, raw, key)
	x.NoError(err)
	x.Equal(key, v.GetProvider())
	x.Equal("Directory Kim", v.GetValues().GetDisplayName())
	x.Equal("Local title", v.GetValues().GetTitle(), "a personal choice cannot select organization fields")

	mine := provider(h, "composed", h)
	mine.GetSpec().SetRules([]*rstr.ProfileRule{rule("display_name", key)})
	c.Providers = append(c.Providers, mine)
	c.Policy = rstr.TenantProfile_builder{PersonalTypes: []string{"composed"}}.Build()
	x.NoError(c.ValidateEdit(mine))
	v, err = c.Resolve(h, raw, ref(mine))
	x.NoError(err)
	x.Equal(key, v.GetSources()["display_name"])
	x.Equal("roster", v.GetSources()["department"])

	composed := provider(h, "composed", nil)
	composed.GetSpec().SetBase(key)
	composed.GetSpec().SetRules([]*rstr.ProfileRule{rule("department", "roster")})
	c.Providers = append(c.Providers, composed)
	c.Policy = rstr.TenantProfile_builder{
		DefaultProvider: ref(composed),
		Enforced:        []*rstr.ProfileRule{rule("employee_no", key), rule("display_name", key)},
	}.Build()
	x.NoError(c.ValidateEdit(composed))
	x.NoError(c.ValidatePolicy())
	v, err = c.Resolve(h, raw, "roster")
	x.NoError(err)
	x.Equal("Directory Kim", v.GetValues().GetDisplayName())
	x.Equal("Lead", v.GetValues().GetTitle())
	x.Equal("Local team", v.GetValues().GetDepartment())
	x.Equal("D-42", v.GetValues().GetEmployeeNo())
	for _, field := range []string{"display_name", "title", "employee_no"} {
		x.Equal(key, v.GetSources()[field])
	}
	x.Equal("roster", v.GetSources()["department"])
}

func TestInactiveSCIMFallsBackAndKeepsOnlyExistingReferences(t *testing.T) {
	x := require.New(t)
	h := person()
	directory := scimProvider(h)
	key := ref(directory)
	h.SetProfileProvider(key)
	mix := provider(h, "composed", nil)
	mix.GetSpec().SetBase(key)
	mix.GetSpec().SetRules([]*rstr.ProfileRule{rule("time_zone", key, "roster")})
	policy := rstr.TenantProfile_builder{DefaultProvider: key, Enforced: []*rstr.ProfileRule{rule("title", key)}}.Build()
	c := profiles.Catalog{Providers: []*rstr.ProfileProvider{directory, mix}, Policy: policy}
	raw := []*rstr.ProfileSource{snapshot(h, directory, rstr.ProfileValues_builder{DisplayName: "Directory Kim", Title: "Lead", TimeZone: "UTC"}.Build())}
	x.NoError(c.ValidatePolicy())
	directory.GetSpec().SetScimInactive(true)
	x.False(profiles.ActiveSCIM(directory))
	x.Error(c.ValidateChoice(h, key))
	_, err := c.Resolve(h, raw, key)
	x.Error(err)
	v, err := c.Current(h, raw)
	x.NoError(err)
	x.Equal("roster", v.GetProvider())
	x.Equal("Local Kim", v.GetValues().GetDisplayName())
	x.Equal("Local title", v.GetValues().GetTitle())
	x.Equal(key, h.GetProfileProvider())
	v, err = c.Resolve(h, raw, ref(mix))
	x.NoError(err)
	x.Equal("Asia/Seoul", v.GetValues().GetTimeZone())
	x.Equal("roster", v.GetSources()["time_zone"])

	x.Error(c.ValidatePolicy(), "the paused default is not a new choice")
	x.Error(c.ValidateEdit(mix), "a new composition cannot use it either")
	other := provider(h, "github", nil)
	c.Providers = append(c.Providers, other)
	x.NoError(c.ValidateEdit(other))
	before := proto.CloneOf(policy)
	policy.SetPersonalTypes([]string{"github"})
	x.NoError(c.ValidatePolicyChange(before))
	policy.SetEnforced([]*rstr.ProfileRule{rule("department", key)})
	x.Error(c.ValidatePolicyChange(before), "a retained title rule grants no use in another field")
	policy.SetEnforced(before.GetEnforced())
	previous := proto.CloneOf(mix)
	mix.SetName("New description")
	x.NoError(c.ValidateProviderChange(previous, mix))
	mix.GetSpec().SetRules([]*rstr.ProfileRule{rule("portrait", key)})
	x.Error(c.ValidateProviderChange(previous, mix))
	mix.GetSpec().SetRules(nil)
	mix.GetSpec().SetBase("roster")
	x.NoError(c.ValidateProviderChange(previous, mix))

	directory.GetSpec().SetScimInactive(false)
	v, err = c.Current(h, raw)
	x.NoError(err)
	x.Equal("Directory Kim", v.GetValues().GetDisplayName())
	x.Equal("Lead", v.GetValues().GetTitle())
}

func TestSCIMProvidersBelongToTheConnectionLifecycle(t *testing.T) {
	x := require.New(t)
	h := person()
	p := scimProvider(h)
	c := profiles.Catalog{Providers: []*rstr.ProfileProvider{p}}
	x.Error(c.ValidateEdit(p))
	x.Error(c.ValidateProviderChange(p, nil))
	x.Error(c.ValidateProviderChange(p, provider(h, "github", nil)))
	x.Error(profiles.CheckSharedSpec(p.GetSpec(), func(string) error { return nil }))
	x.Error(profiles.CheckPolicy(rstr.TenantProfile_builder{PersonalTypes: []string{"scim"}}.Build(), func(string) error { return nil }))
	for _, change := range []func(*rstr.ProfileProvider){
		func(p *rstr.ProfileProvider) { p.SetOwner(h) },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetBase("roster") },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetRules([]*rstr.ProfileRule{rule("portrait", "roster")}) },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetSlackSecretRef("env:PRIVATE_INTEGRATION") },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetSlackProvider(ref(p)) },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetConnection("") },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetConnection("github") },
		func(p *rstr.ProfileProvider) { p.GetSpec().SetConnection(uuid.Nil().String()) },
		func(p *rstr.ProfileProvider) {
			p.GetSpec().SetConnection(strings.ToUpper("aa000000-1111-4111-8111-123456789abc"))
		},
	} {
		bad := proto.CloneOf(p)
		change(bad)
		x.False(profiles.ActiveSCIM(bad))
		err := (profiles.Catalog{Providers: []*rstr.ProfileProvider{bad}}).Validate()
		x.Error(err)
		x.NotContains(err.Error(), "PRIVATE_INTEGRATION")
	}
	p.SetDateErased(timestamppb.Now())
	x.False(profiles.ActiveSCIM(p))
	for _, kind := range []string{"github", "slack", "composed"} {
		other := provider(h, kind, nil)
		other.GetSpec().SetScimInactive(true)
		x.Error((profiles.Catalog{Providers: []*rstr.ProfileProvider{other}}).Validate())
		x.Error(profiles.CheckSharedSpec(other.GetSpec(), func(string) error { return nil }))
	}
}
