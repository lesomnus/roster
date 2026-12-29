package core

import (
	"context"
	"slices"

	"github.com/lesomnus/payday/pderr"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/protobuf/proto"

	app "github.com/lesomnus/roster/rstr"
)

// A policy update and an edit to its graph take the same tenant lock.
// Disabling a personal integration retires its earlier observations.
func (s coreTenant) patchSettings(ctx context.Context, old *app.Tenant, req *app.TenantPatchRequest) (*app.Tenant, error) {
	if !req.HasConfig() || proto.Equal(old.GetConfig().GetProfile(), req.GetConfig().GetProfile()) {
		return s.TenantServiceServer.Patch(ctx, req)
	}
	var out *app.Tenant
	err := s.only(ctx, old.GetId(), func(next app.Server, _ dialect.Driver) error {
		t, err := next.Tenant().Get(ctx, old.Pick())
		if err != nil {
			return err
		}
		c, err := catalogFor(ctx, next, t, nil)
		if err != nil {
			return err
		}
		c.Policy = req.GetConfig().GetProfile()
		if err := c.ValidatePolicyChange(t.GetConfig().GetProfile()); err != nil {
			return pderr.Invalidf("config.profile", "%s", err)
		}
		if err := retireProfileSources(ctx, next, t, c.Policy); err != nil {
			return err
		}
		out, err = next.Tenant().Patch(ctx, req)
		return err
	})
	return out, err
}

func retireProfileSources(ctx context.Context, next app.Server, t *app.Tenant, policy *app.TenantProfile) error {
	was := t.GetConfig().GetProfile()
	disabled := func(kind string) bool {
		return slices.Contains(was.GetPersonalTypes(), kind) && !slices.Contains(policy.GetPersonalTypes(), kind)
	}
	if !slices.ContainsFunc(was.GetPersonalTypes(), disabled) {
		return nil
	}
	ctx = context.WithValue(ctx, profileReadKey{}, profileRead{cleanup: true})
	q := app.ProfileProviderListRequest_builder{
		Filters: []*app.ProfileProviderFilter{app.ProfileProviderFilter_builder{Tenant: t.Ref()}.Build()}, Size: 100,
	}
	for {
		page, err := next.ProfileProvider().List(ctx, q.Build())
		if err != nil {
			return err
		}
		for _, p := range page.GetItems() {
			spec := p.GetSpec()
			if p.HasOwner() && disabled(spec.GetKind()) {
				if err := eraseProviderSources(ctx, next, p.Ref()); err != nil {
					return err
				}
			}
		}
		q.After = page.GetNext()
		if q.After == "" {
			return nil
		}
	}
}
