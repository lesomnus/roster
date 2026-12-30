package cli

import (
	"context"
	"errors"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/page"
	"github.com/lesomnus/payday/pdcmd"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/profiles"
)

// Resolve the provider by its managed definition. Its display name and
// alias are presentation choices. Only its UUID belongs in a profile rule.
func newCmdScimProfile(tree *pdcmd.Tree) *xli.Command {
	return &xli.Command{
		Name:  "scim",
		Brief: "print the UUID of a tenant's active SCIM profile provider",
		Synop: "Use this UUID in a tenant policy or composition. The provisioning connection creates and manages the provider.",
		Args: arg.Args{
			&pdcmd.ArgRef{Name: "TENANT", Brief: "the tenant by @alias or UUID"},
		},
		Handler: xli.Chain(tree.WithConn(), xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			ref, _ := arg.Get[pdcmd.Ref](cl, "TENANT")
			if err := ref.Expect(pd.TenantDomain); err != nil {
				return invocation(err)
			}
			at := &app.TenantRef{}
			if err := ref.Fill(at.ProtoReflect()); err != nil {
				return invocation(err)
			}
			list := app.NewProfileProviderServiceClient(pdcmd.MustConn(ctx)).List
			req := app.ProfileProviderListRequest_builder{
				Filters: []*app.ProfileProviderFilter{app.ProfileProviderFilter_builder{Tenant: at}.Build()},
				Select:  app.ProfileProviderSelect_builder{Spec: proto.Bool(true), Owner: &app.HolderSelect{}}.Build(),
			}.Build()
			var found *app.ProfileProvider
			for p, err := range page.All(ctx, page.Client(list), req) {
				if err != nil {
					return err
				}
				if !profiles.ActiveSCIM(p) {
					continue
				}
				if found != nil {
					return errors.New("more than one active SCIM profile provider in the tenant")
				}
				found = p
			}
			if found == nil {
				return errors.New("the tenant has no active SCIM profile provider")
			}
			return pdcmd.Name.Print(cl, found)
		})),
	}
}
