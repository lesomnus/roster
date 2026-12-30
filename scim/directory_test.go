package scim

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/rstr"
)

func TestUserLastModifiedIncludesTheDirectoryObservation(t *testing.T) {
	updated := time.Date(2026, 9, 17, 12, 30, 0, 0, time.UTC)
	p := person{holder: rstr.Holder_builder{
		Id: pdid.New(2).Bytes(), Alias: "erin", Name: "Local name",
		Profile:     rstr.Profile_builder{DisplayName: "My own name", Title: "My title"}.Build(),
		DateCreated: timestamppb.New(updated.Add(-time.Hour)), DateUpdated: timestamppb.New(updated),
	}.Build()}
	for _, tc := range []struct {
		directory *timestamppb.Timestamp
		want      string
	}{
		{nil, "2026-09-17T12:30:00Z"},
		{timestamppb.New(updated.Add(-time.Minute)), "2026-09-17T12:30:00Z"},
		{timestamppb.New(updated.Add(time.Minute)), "2026-09-17T12:31:00Z"},
	} {
		u := p.user(rstr.ProfileProviderReadDirectoryResponse_builder{DateUpdated: tc.directory}.Build())
		meta := u["meta"].(map[string]any)
		require.Equal(t, tc.want, meta["lastModified"])
		require.Equal(t, "2026-09-17T11:30:00Z", meta["created"])
		require.NotContains(t, u, "displayName")
		require.NotContains(t, u, "name")
		require.NotContains(t, u, "title")
	}
}

func TestDirectoryProfileIncludesExplicitRemovalsAndOmitsOtherFields(t *testing.T) {
	c, err := parsePatch([]byte(`{"Operations":[
		{"op":"replace","path":"name.formatted","value":"From the directory"},
		{"op":"replace","path":"title","value":"Engineer"},
		{"op":"remove","path":"title"},
		{"op":"remove","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:employeeNumber"},
		{"op":"replace","path":"active","value":true}
	]}`))
	require.NoError(t, err)
	values, fields := c.directoryProfile()
	require.ElementsMatch(t, []string{"display_name", "title", "employee_no"}, fields)
	require.Equal(t, "From the directory", values.GetDisplayName())
	require.Empty(t, values.GetTitle())
	require.Empty(t, values.GetEmployeeNo())
}
