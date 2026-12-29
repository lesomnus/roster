package cmd_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	app "github.com/lesomnus/roster/rstr"
)

// The deployment writes the Slack integration. An administrator can use
// its provider ID in a policy but cannot redirect it to another credential.
func TestASlackReferenceIsTheDeploymentsToWrite(t *testing.T) {
	x := require.New(t)
	u := profileUsersAt(t)
	ctx := t.Context()
	add := func(ref string) *app.ProfileProviderAddRequest {
		return app.ProfileProviderAddRequest_builder{
			Tenant: u.tenant, Alias: "work", Name: "Office",
			Spec: app.ProfileProviderSpec_builder{Kind: "slack", SlackSecretRef: ref}.Build(),
		}.Build()
	}
	for _, ref := range []string{"", "plain-value", "file:/tmp/slack", "env:bad key", "env:1bad"} {
		_, err := u.Ungated.ProfileProvider().Add(ctx, add(ref))
		x.Equal(codes.InvalidArgument, status.Code(err))
		if ref != "" {
			x.NotContains(err.Error(), ref)
		}
	}
	req := add("env:WORK_SLACK")
	_, err := u.providers.Add(u.admin, req)
	x.Equal(codes.PermissionDenied, status.Code(err))
	work, err := u.Ungated.ProfileProvider().Add(ctx, req)
	x.NoError(err)
	id := mustId(t, work.GetId()).String()
	x.NoError(u.policy(t, app.TenantProfile_builder{DefaultProvider: id}.Build()))
	_, err = u.providers.Update(u.admin, app.ProfileProviderUpdateRequest_builder{
		Ref: work.Ref(), DateUpdated: work.GetDateUpdated(), Spec: add("env:OTHER_SLACK").GetSpec(),
	}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err))
	stored, err := u.Ungated.ProfileProvider().Get(ctx, work.Pick())
	x.NoError(err)
	x.Equal("env:WORK_SLACK", stored.GetSpec().GetSlackSecretRef())
	x.NoError(u.choose(u.alice, id))
	mine := u.mine(t, u.alice)
	x.Equal(id, mine.GetSelected())
	x.Equal(id, mine.GetEffective().GetProvider())
	x.Len(mine.GetProviders(), 1)
	x.Empty(mine.GetProviders()[0].GetSpec().GetSlackSecretRef())
}
