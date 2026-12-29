package core

import (
	"bytes"
	"context"
	"slices"

	"github.com/lesomnus/payday/pdid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	app "github.com/lesomnus/roster/rstr"
)

func (s coreProfileProvider) Erase(ctx context.Context, ref *app.ProfileProviderRef) (*app.ProfileProviderEraseResponse, error) {
	if err := s.acrossTheTenant(ctx, app.ProfileProviderService_Erase_FullMethodName); err != nil {
		return nil, err
	}
	old, err := s.shared(ctx, ref)
	if status.Code(err) == codes.NotFound {
		return &app.ProfileProviderEraseResponse{}, nil
	}
	if err != nil {
		return nil, err
	}
	var out *app.ProfileProviderEraseResponse
	err = s.profileEdit(ctx, old.GetTenant().GetId(), func(next app.Server, t *app.Tenant) error {
		p, err := next.ProfileProvider().Get(ctx, old.Pick())
		if err != nil {
			return err
		}
		if err := s.mayWriteDeclared(ctx, "ref", p.GetLabels()); err != nil {
			return err
		}
		out, err = removeDefinition(ctx, next, t, p)
		return err
	})
	return out, err
}

func removeDefinition(ctx context.Context, next app.Server, t *app.Tenant, p *app.ProfileProvider) (*app.ProfileProviderEraseResponse, error) {
	if p.GetSpec().GetKind() == "scim" {
		return nil, managedSCIM
	}
	c, err := catalogFor(ctx, next, t, p.GetOwner().GetId())
	if err != nil {
		return nil, err
	}
	c.Providers = slices.DeleteFunc(c.Providers, func(v *app.ProfileProvider) bool { return bytes.Equal(v.GetId(), p.GetId()) })
	if err := c.ValidateEdit(nil); err != nil {
		return nil, status.Error(codes.FailedPrecondition, "the profile provider is still used by the policy or another definition")
	}
	if !p.HasOwner() {
		if err := updatePersonalReferences(ctx, next, t, p, nil); err != nil {
			return nil, err
		}
	}
	if err := eraseProviderSources(ctx, next, p.Ref()); err != nil {
		return nil, err
	}
	return next.ProfileProvider().Erase(ctx, p.Ref())
}

// A change of workspace retires its personal observations too. If the
// shared integration goes away, the owner may reconnect the definition
// explicitly or remove it. A composition keeps its other sources in order.
func updatePersonalReferences(ctx context.Context, next app.Server, t *app.Tenant, old, replacement *app.ProfileProvider) error {
	k, err := pdid.From(old.GetId())
	if err != nil {
		return err
	}
	ref := k.String()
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
			if !p.HasOwner() {
				continue
			}
			spec := p.GetSpec()
			switch {
			case spec.GetKind() == "slack" && spec.GetSlackProvider() == ref:
				if err := eraseProviderSources(ctx, next, p.Ref()); err != nil {
					return err
				}
				if replacement.GetSpec().GetKind() == "slack" {
					continue
				}
				spec = proto.CloneOf(spec)
				spec.SetSlackProvider("")
			case replacement == nil && spec.GetKind() == "composed":
				spec = proto.CloneOf(spec)
				if spec.GetBase() == ref {
					spec.SetBase("default")
				}
				spec.SetRules(slices.DeleteFunc(spec.GetRules(), func(rule *app.ProfileRule) bool {
					rule.SetProviders(slices.DeleteFunc(rule.GetProviders(), func(v string) bool { return v == ref }))
					return len(rule.GetProviders()) == 0
				}))
				if proto.Equal(spec, p.GetSpec()) {
					continue
				}
			default:
				continue
			}
			_, err = next.ProfileProvider().Patch(ctx, app.ProfileProviderPatchRequest_builder{
				Ref: p.Ref(), Spec: spec, DateUpdated: p.GetDateUpdated(),
			}.Build())
			if err != nil {
				return err
			}
		}
		q.After = page.GetNext()
		if q.After == "" {
			return nil
		}
	}
}

func eraseProviderSources(ctx context.Context, next app.Server, ref *app.ProfileProviderRef) error {
	ctx = context.WithValue(ctx, profileReadKey{}, profileRead{cleanup: true})
	return eraseSourceRows(ctx, next, app.ProfileSourceFilter_builder{Provider: ref}.Build(), nil)
}

// Erase observations tied to this exact proof in the transaction that
// retires it. Another verified address or identity must not inherit them.
func eraseProfileAnchor(ctx context.Context, next app.Server, h *app.Holder, anchor []byte) error {
	k, err := pdid.From(h.GetId())
	if err != nil {
		return err
	}
	ctx = context.WithValue(ctx, profileReadKey{}, profileRead{holder: k})
	return eraseSourceRows(ctx, next, app.ProfileSourceFilter_builder{Holder: h.Ref()}.Build(), anchor)
}

func eraseSourceRows(ctx context.Context, next app.Server, filter *app.ProfileSourceFilter, anchor []byte) error {
	q := app.ProfileSourceListRequest_builder{Filters: []*app.ProfileSourceFilter{filter}, Size: 100, Select: app.ProfileSourceSelect_builder{AnchorId: proto.Bool(len(anchor) > 0)}.Build()}
	for {
		page, err := next.ProfileSource().List(ctx, q.Build())
		if err != nil {
			return err
		}
		for _, row := range page.GetItems() {
			if len(anchor) > 0 && !bytes.Equal(row.GetAnchorId(), anchor) {
				continue
			}
			if _, err = next.ProfileSource().Erase(ctx, row.Ref()); err != nil {
				return err
			}
		}
		q.After = page.GetNext()
		if q.After == "" {
			return nil
		}
	}
}

// Called while the holder still exists, in the transaction erasing it.
func eraseHolderProfiles(ctx context.Context, next app.Server, holder *app.HolderRef) error {
	ctx = context.WithValue(ctx, profileReadKey{}, profileRead{cleanup: true})
	if err := eraseSourceRows(ctx, next, app.ProfileSourceFilter_builder{Holder: holder}.Build(), nil); err != nil {
		return err
	}
	q := app.ProfileProviderListRequest_builder{
		Filters: []*app.ProfileProviderFilter{app.ProfileProviderFilter_builder{Owner: holder}.Build()}, Size: 100,
		Select: app.ProfileProviderSelect_builder{}.Build(),
	}
	for {
		page, err := next.ProfileProvider().List(ctx, q.Build())
		if err != nil {
			return err
		}
		for _, p := range page.GetItems() {
			if _, err = next.ProfileProvider().Erase(ctx, p.Ref()); err != nil {
				return err
			}
		}
		q.After = page.GetNext()
		if q.After == "" {
			return nil
		}
	}
}
