package profiles_test

import (
	"testing"
	"uuid"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/profiles"
)

func person() *rstr.Holder {
	return rstr.Holder_builder{
		Id: pdid.New(2).Bytes(), Tenant: rstr.Tenant_builder{Id: pdid.New(1).Bytes()}.Build(),
		Alias: "kim", Name: "Kim",
		Profile: rstr.Profile_builder{
			DisplayName: "Local Kim", TimeZone: "Asia/Seoul",
			Department: "Local team", Title: "Local title", EmployeeNo: "K-01",
		}.Build(),
	}.Build()
}

func provider(h *rstr.Holder, kind string, owner *rstr.Holder) *rstr.ProfileProvider {
	spec := rstr.ProfileProviderSpec_builder{Kind: kind}
	if kind == "slack" && owner == nil {
		spec.SlackSecretRef = "env:WORK_SLACK"
	}
	return rstr.ProfileProvider_builder{
		Id: pdid.New(33).Bytes(), Tenant: h.GetTenant(), Owner: owner,
		Spec: spec.Build(),
	}.Build()
}

func ref(p *rstr.ProfileProvider) string { return uuid.UUID(p.GetId()).String() }

func rule(field string, providers ...string) *rstr.ProfileRule {
	return rstr.ProfileRule_builder{Field: field, Providers: providers}.Build()
}

func snapshot(h *rstr.Holder, p *rstr.ProfileProvider, v *rstr.ProfileValues) *rstr.ProfileSource {
	// As on a read selecting only the IDs of the edges.
	return rstr.ProfileSource_builder{
		Holder:   rstr.Holder_builder{Id: h.GetId()}.Build(),
		Provider: rstr.ProfileProvider_builder{Id: p.GetId()}.Build(),
		TenantId: h.GetTenant().GetId(), Values: v,
	}.Build()
}

func TestExistingHolderAndPortrait(t *testing.T) {
	x := require.New(t)
	h := person()
	h.GetProfile().SetDisplayName("")
	h.GetProfile().SetPicture("https://example.com/kim")
	c := profiles.Catalog{}
	p, err := c.Current(h, nil)
	x.NoError(err)
	x.Equal("roster", p.GetProvider())
	x.Equal("Kim", p.GetValues().GetDisplayName())
	x.Equal(h.GetProfile().GetPicture(), p.GetValues().GetPicture())
	x.Equal("roster", p.GetSources()["portrait"])
	x.NotContains(p.GetSources(), "locale")

	h.SetPortrait(pdpb.EditableImage_builder{Variants: []*pdpb.Image{{}}}.Build())
	before := proto.Clone(h)
	p, err = c.Current(h, nil)
	x.NoError(err)
	x.Empty(p.GetValues().GetPicture())
	x.Equal("roster", p.GetSources()["portrait"])
	p.GetValues().SetDisplayName("edited preview")
	x.True(proto.Equal(before, h))
}

func TestCompositionKeepsTheSourceOfEachValue(t *testing.T) {
	x := require.New(t)
	h := person()
	slack := provider(h, "slack", nil)
	work := provider(h, "composed", nil)
	work.GetSpec().SetBase(ref(slack))
	work.GetSpec().SetRules([]*rstr.ProfileRule{rule("time_zone", "roster"), rule("department", "roster")})
	github := provider(h, "github", h)
	mine := provider(h, "composed", h)
	mine.GetSpec().SetBase("default")
	mine.GetSpec().SetRules([]*rstr.ProfileRule{
		rule("display_name", ref(github), ref(slack)),
		rule("portrait", ref(slack), ref(github)),
		rule("locale", ref(github)),
	})
	h.SetProfileProvider(ref(mine))
	c := profiles.Catalog{
		Providers: []*rstr.ProfileProvider{mine, work, github, slack},
		Policy: rstr.TenantProfile_builder{
			DefaultProvider: ref(work), PersonalTypes: []string{"github", "composed"},
			Enforced: []*rstr.ProfileRule{rule("employee_no", "roster"), rule("locale", ref(slack))},
		}.Build(),
	}
	x.NoError(c.Validate())
	s := snapshot(h, slack, rstr.ProfileValues_builder{
		DisplayName: "Work Kim", Picture: "https://example.com/work", TimeZone: "UTC", Locale: "ko-KR",
		Department: "Work team", Title: "Work title", EmployeeNo: "work-id",
	}.Build())
	g := snapshot(h, github, rstr.ProfileValues_builder{
		DisplayName: "GitHub Kim", Picture: "https://example.com/gh", Locale: "en-US",
		Department: "Private team", Title: "Private title", EmployeeNo: "personal-id",
	}.Build())
	data := []*rstr.ProfileSource{s, g}
	before := proto.Clone(h)
	p, err := c.Current(h, data)
	x.NoError(err)
	x.Equal(ref(mine), p.GetProvider())
	want := rstr.ProfileValues_builder{
		DisplayName: "GitHub Kim", Picture: "https://example.com/work", TimeZone: "Asia/Seoul", Locale: "ko-KR",
		Department: "Local team", Title: "Work title", EmployeeNo: "K-01",
	}.Build()
	x.True(proto.Equal(want, p.GetValues()), "%v", p.GetValues())
	x.Equal(map[string]string{
		"display_name": ref(github), "portrait": ref(slack), "time_zone": "roster", "locale": ref(slack),
		"department": "roster", "title": ref(slack), "employee_no": "roster",
	}, p.GetSources())

	// A reset, a personal provider, a different shared provider and an
	// explicit local choice must all observe the same organization policy.
	for choice, name := range map[string]string{
		"": "Work Kim", ref(github): "GitHub Kim", ref(slack): "Work Kim", "roster": "Local Kim",
	} {
		preview, err := c.Resolve(h, data, choice)
		x.NoError(err)
		x.Equal(name, preview.GetValues().GetDisplayName())
		x.Equal("Local team", preview.GetValues().GetDepartment())
		x.Equal("Work title", preview.GetValues().GetTitle())
		x.Equal("K-01", preview.GetValues().GetEmployeeNo())
		x.Equal("ko-KR", preview.GetValues().GetLocale())
		if choice == "roster" {
			x.Empty(preview.GetValues().GetPicture())
		}
		if choice == "" {
			x.Equal(ref(work), preview.GetProvider())
		}
	}
	x.True(proto.Equal(before, h))
	x.Equal("Private title", g.GetValues().GetTitle())
	x.Equal("work-id", s.GetValues().GetEmployeeNo())

	// A later confirmed value or deletion changes the next answer, without
	// mutating an earlier response or writing through to the local record.
	s.GetValues().SetDisplayName("Renamed at work")
	g.GetValues().SetDisplayName("")
	s.GetValues().SetPicture("")
	s.GetValues().SetLocale("")
	changed, err := c.Current(h, data)
	x.NoError(err)
	x.Equal("Renamed at work", changed.GetValues().GetDisplayName())
	x.Equal(ref(slack), changed.GetSources()["display_name"])
	x.Equal(ref(github), changed.GetSources()["portrait"])
	x.Empty(changed.GetValues().GetLocale(), "the enforced source is empty")
	x.NotContains(changed.GetSources(), "locale")
	x.Equal("GitHub Kim", p.GetValues().GetDisplayName())
	s.SetDateErased(timestamppb.Now())
	changed, err = c.Current(h, data)
	x.NoError(err)
	x.Equal("Local Kim", changed.GetValues().GetDisplayName())
	x.Equal("Local title", changed.GetValues().GetTitle())
	x.True(proto.Equal(before, h))
}

func TestNestedEmptySourceYieldsToTheNextCandidateBeforeTheDefault(t *testing.T) {
	x := require.New(t)
	h := person()
	work := provider(h, "slack", nil)
	second := provider(h, "github", nil)
	empty := provider(h, "composed", nil)
	empty.GetSpec().SetRules([]*rstr.ProfileRule{rule("time_zone", "roster")})
	mix := provider(h, "composed", nil)
	mix.GetSpec().SetRules([]*rstr.ProfileRule{rule("display_name", ref(empty), ref(second))})
	c := profiles.Catalog{
		Providers: []*rstr.ProfileProvider{mix, second, work, empty},
		Policy:    rstr.TenantProfile_builder{DefaultProvider: ref(work)}.Build(),
	}
	s := snapshot(h, work, rstr.ProfileValues_builder{DisplayName: "Default"}.Build())
	g := snapshot(h, second, rstr.ProfileValues_builder{DisplayName: "Second"}.Build())
	h.SetProfileProvider(ref(mix))
	p, err := c.Current(h, []*rstr.ProfileSource{s, g})
	x.NoError(err)
	x.Equal("Second", p.GetValues().GetDisplayName())
	x.Equal(ref(second), p.GetSources()["display_name"])
	p, err = c.Current(h, []*rstr.ProfileSource{s})
	x.NoError(err)
	x.Equal("Default", p.GetValues().GetDisplayName())
	x.Equal(ref(work), p.GetSources()["display_name"])
}

func TestStoredChoicesSurviveProviderChanges(t *testing.T) {
	x := require.New(t)
	h := person()
	shared := provider(h, "slack", nil)
	personal := provider(h, "github", h)
	personal.SetAlias("my-github")
	c := profiles.Catalog{
		Providers: []*rstr.ProfileProvider{shared, personal},
		Policy:    rstr.TenantProfile_builder{DefaultProvider: ref(shared), PersonalTypes: []string{"github"}}.Build(),
	}
	data := []*rstr.ProfileSource{
		snapshot(h, shared, rstr.ProfileValues_builder{DisplayName: "Shared"}.Build()),
		snapshot(h, personal, rstr.ProfileValues_builder{DisplayName: "Personal"}.Build()),
	}
	h.SetProfileProvider(ref(personal))
	check := func(selected, name string) {
		t.Helper()
		result, err := c.Current(h, data)
		x.NoError(err)
		x.Equal(selected, result.GetProvider())
		x.Equal(name, result.GetValues().GetDisplayName())
		x.Equal(ref(personal), h.GetProfileProvider())
	}
	check(ref(personal), "Personal")
	c.Policy.SetPersonalTypes(nil)
	x.NoError(c.Validate())
	x.Error(c.ValidateChoice(h, ref(personal)))
	_, err := c.Resolve(h, data, ref(personal))
	x.Error(err)
	check(ref(shared), "Shared")
	c.Policy.SetPersonalTypes([]string{"github"})
	check(ref(personal), "Personal")
	personal.SetDateErased(timestamppb.Now())
	replacement := provider(h, "github", h)
	replacement.SetAlias(personal.GetAlias())
	c.Providers = append(c.Providers, replacement)
	x.Error(c.ValidateChoice(h, ref(personal)))
	x.Error(c.ValidateChoice(h, replacement.GetAlias()))
	check(ref(shared), "Shared")
	shared.SetDateErased(timestamppb.Now())
	x.Error(c.Validate(), "new policies cannot reference an erased default")
	check("roster", "Local Kim")
}
