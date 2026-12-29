package cmd_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

func TestSCIMProviderFollowsItsDeclaredConnection(t *testing.T) {
	const tenant = `
resources:
  - kind: Tenant
    alias: studio
`
	const connection = `
  - kind: Connection
    tenant: studio
    name: entra
    issuer: https://issuer.example.com
    client_id: studio
    provisions: true
`
	x := require.New(t)
	b := readBed(t)
	ctx := t.Context()
	rs, err := cmd.ReadResources(declare(t, tenant+connection))
	x.NoError(err)
	before := rowsTrail(t, ctx, b)
	planned, err := cmd.ApplyResources(ctx, b.Server, rs, true)
	x.NoError(err)
	x.Equal([]string{"@studio", "@studio/entra"}, planned.Added)
	x.Equal(before, rowsTrail(t, ctx, b))
	written, err := cmd.ApplyResources(ctx, b.Server, rs, false)
	x.NoError(err)
	x.Equal(planned.Added, written.Added)

	providers := func() []*app.ProfileProvider {
		t.Helper()
		p, err := b.Ungated.ProfileProvider().List(ctx, app.ProfileProviderListRequest_builder{
			Filters: []*app.ProfileProviderFilter{app.ProfileProviderFilter_builder{
				Tenant: tenantOf(t, ctx, b, "studio").Ref(),
			}.Build()},
		}.Build())
		x.NoError(err)
		return p.GetItems()
	}
	rows := providers()
	x.Len(rows, 1)
	v := rows[0]
	id, err := pdid.From(v.GetId())
	x.NoError(err)
	x.Equal(pd.ProfileProviderDomain, id.Domain())
	x.Equal("scim", v.GetSpec().GetKind())
	x.Equal(pdid.Id(connectionOf(t, ctx, b, "studio", "entra").GetId()).String(), v.GetSpec().GetConnection())
	x.False(v.GetSpec().GetScimInactive())

	// A deployment may select the generated provider by UUID without
	// declaring a provider row or needing to know its generated alias.
	policy := tenant + fmt.Sprintf(`
    config:
      profile:
        enforced:
          - field: department
            providers: [%s, roster]
`, id)
	apply := func(body string) cmd.Applied { return rowsApplied(t, ctx, b, body) }
	x.Equal([]string{"@studio"}, apply(policy+connection).Changed)
	before = rowsTrail(t, ctx, b)
	x.Len(apply(policy+connection).Same, 2)
	x.Equal(before, rowsTrail(t, ctx, b))
	x.Equal(id.String(), tenantOf(t, ctx, b, "studio").GetConfig().GetProfile().GetEnforced()[0].GetProviders()[0])

	// Dropping the connection from a file erases nothing. Turning off
	// provisioning explicitly keeps the row and its existing references.
	apply(policy)
	x.False(providers()[0].GetSpec().GetScimInactive())
	off := strings.Replace(connection, "provisions: true", "provisions: false", 1)
	x.Equal([]string{"@studio/entra"}, apply(policy+off).Changed)
	rows = providers()
	x.Len(rows, 1)
	x.Equal(v.GetId(), rows[0].GetId())
	x.True(rows[0].GetSpec().GetScimInactive())

	// Even an inactive provider cannot be adopted by declaring a different
	// definition under the same alias, in a dry run or a real run.
	impostor := []cmd.Resource{{Kind: "ProfileProvider", Tenant: "studio", Alias: v.GetAlias(), Spec: &cmd.ProfileSpec{Kind: "github"}}}
	before = rowsTrail(t, ctx, b)
	for _, dry := range []bool{true, false} {
		_, err := cmd.ApplyResources(ctx, b.Server, impostor, dry)
		x.ErrorContains(err, "SCIM provider")
	}
	x.Equal(before, rowsTrail(t, ctx, b))
	x.Equal([]string{"@studio/entra"}, apply(policy+connection).Changed)
	rows = providers()
	x.Len(rows, 1)
	x.Equal(v.GetId(), rows[0].GetId())
	x.False(rows[0].GetSpec().GetScimInactive())
}

func TestSCIMProviderIsNeverADirectResource(t *testing.T) {
	const file = `
resources:
  - kind: Tenant
    alias: studio
  - kind: ProfileProvider
    tenant: studio
    alias: changed
    spec: {kind: scim, connection: 018f9a75-0000-8000-8001-000000000001}
`
	rs, err := cmd.ReadResources(declare(t, file))
	require.ErrorContains(t, err, "SCIM")
	require.Nil(t, rs)
	_, err = cmd.ReadResources(declare(t, strings.Replace(file, "kind: scim", "kind: github, scim_inactive: true", 1)))
	require.ErrorContains(t, err, "spec.scim_inactive")
}
