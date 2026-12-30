package core

import (
	"bytes"
	"context"
	"slices"
	"time"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/profiles"
)

type coreProfileProvider struct {
	Core
	app.ProfileProviderServiceServer
}

func (s Core) ProfileProvider() app.ProfileProviderServiceServer {
	return coreProfileProvider{s, s.Next().ProfileProvider()}
}

// A provider read by its owner goes through Mine. The general reads are
// the administrator's view of shared definitions. The scope also applies to
// predicates and pagination, before a query chooses which rows to return.
func (s coreProfileProvider) Get(ctx context.Context, req *app.ProfileProviderGetRequest) (*app.ProfileProvider, error) {
	if err := s.acrossTheTenant(ctx, app.ProfileProviderService_Get_FullMethodName); err != nil {
		return nil, err
	}
	return s.ProfileProviderServiceServer.Get(ctx, req)
}

func (s coreProfileProvider) List(ctx context.Context, req *app.ProfileProviderListRequest) (*app.ProfileProviderListResponse, error) {
	if err := s.acrossTheTenant(ctx, app.ProfileProviderService_List_FullMethodName); err != nil {
		return nil, err
	}
	return s.ProfileProviderServiceServer.List(ctx, req)
}

func profileTenant(ctx context.Context, at app.Server, ref *app.TenantRef) (*app.Tenant, error) {
	v, err := at.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    ref,
		Select: app.TenantSelect_builder{Config: z.Ptr(true), DateClosed: z.Ptr(true), DateDestroyed: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if d := v.GetDateDestroyed(); d != nil {
		return nil, gone("tenant", d.AsTime())
	}
	return v, nil
}

func profileHolder(ctx context.Context, at app.Server, ref *app.HolderRef) (*app.Holder, error) {
	h, err := at.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: ref, Select: app.HolderSelect_builder{
			Name: z.Ptr(true), Profile: z.Ptr(true), Portrait: z.Ptr(true), ProfileProvider: z.Ptr(true), DateUpdated: z.Ptr(true),
			DateStarted: z.Ptr(true), DateExpired: z.Ptr(true), DateDisabled: z.Ptr(true),
			Tenant: app.TenantSelect_builder{Config: z.Ptr(true), DateClosed: z.Ptr(true), DateDestroyed: z.Ptr(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if len(h.GetTenant().GetId()) == 0 || h.GetTenant().GetDateClosed() != nil || h.GetTenant().GetDateDestroyed() != nil {
		return nil, status.Error(codes.FailedPrecondition, "the tenant is unavailable")
	}
	return h, nil
}

func profileOwner(ctx context.Context, at app.Server) (*app.Holder, error) {
	f, ok := frame.From(ctx)
	if !ok || f.Actor.Domain() != pd.HolderDomain || f.Tenant == pdid.Nil || f.AsAccount() {
		return nil, status.Error(codes.PermissionDenied, "a holder in a tenant is required")
	}
	h, err := profileHolder(ctx, at, app.HolderRef_builder{Id: f.Actor.Bytes()}.Build())
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(h.GetTenant().GetId(), f.Tenant.Bytes()) || h.GetDateDisabled() != nil || !h.InWindow(time.Now()) {
		return nil, status.Error(codes.PermissionDenied, "a current holder in this tenant is required")
	}
	return h, nil
}

// catalogFor reads a single tenant. A nil owner asks for shared definitions
// only. The explicit owner comparison also holds on the deployment's own
// stack, which carries no row scope.
func catalogFor(ctx context.Context, at app.Server, t *app.Tenant, owner []byte) (profiles.Catalog, error) {
	c := profiles.Catalog{Policy: t.GetConfig().GetProfile()}
	if len(owner) > 0 {
		k, err := pdid.From(owner)
		if err != nil {
			return c, err
		}
		ctx = context.WithValue(ctx, profileReadKey{}, profileRead{holder: k})
	}
	q := app.ProfileProviderListRequest_builder{
		Filters: []*app.ProfileProviderFilter{app.ProfileProviderFilter_builder{Tenant: t.Ref()}.Build()},
		Size:    100,
	}
	for {
		page, err := at.ProfileProvider().List(ctx, q.Build())
		if err != nil {
			return c, err
		}
		for _, v := range page.GetItems() {
			if v.GetOwner() == nil || bytes.Equal(v.GetOwner().GetId(), owner) {
				c.Providers = append(c.Providers, v)
			}
		}
		q.After = page.GetNext()
		if q.After == "" {
			return c, nil
		}
	}
}

func profileChoice(ctx context.Context, at app.Server, h *app.Holder, preview string) (profiles.Catalog, *app.EffectiveProfile, error) {
	c, err := catalogFor(ctx, at, h.GetTenant(), h.GetId())
	if err != nil {
		return c, nil, err
	}
	var sources []*app.ProfileSource
	if slices.ContainsFunc(c.Providers, func(p *app.ProfileProvider) bool {
		return p.GetSpec().GetKind() != "composed" && !p.GetSpec().GetScimInactive()
	}) {
		sources, err = currentProfileSources(ctx, at, h, c)
		if err != nil {
			return c, nil, err
		}
	}
	var v *app.EffectiveProfile
	if preview == "" {
		v, err = c.Current(h, sources)
	} else {
		if preview == "default" {
			preview = ""
		}
		v, err = c.Resolve(h, sources, preview)
	}
	if err != nil {
		return c, nil, pderr.Invalidf("provider", "%s", err)
	}
	return c, v, nil
}

func (s coreProfileProvider) Resolve(ctx context.Context, req *app.ProfileProviderResolveRequest) (*app.EffectiveProfile, error) {
	h, err := profileHolder(ctx, s.Next(), req.GetHolder())
	if err != nil {
		return nil, err
	}
	_, v, err := profileChoice(ctx, s.Next(), h, "")
	// EffectiveProfile is a projection, so its values carry no row ID
	// for the access recorder. Identify the person a reader asked about.
	if err == nil {
		who, _ := pdid.From(h.GetId())
		if f, ok := frame.From(ctx); !ok || f.Actor != who {
			in, _ := pdid.From(h.GetTenant().GetId())
			access.Saw(ctx, access.Subject{Id: who, Tenant: in})
		}
	}
	return v, err
}

func (s coreProfileProvider) Mine(ctx context.Context, req *app.ProfileProviderMineRequest) (*app.ProfileProviderMineResponse, error) {
	h, err := profileOwner(ctx, s.Next())
	if err != nil {
		return nil, err
	}
	c, v, err := profileChoice(ctx, s.Next(), h, req.GetPreview())
	if err != nil {
		return nil, err
	}
	selected := h.GetProfileProvider()
	if selected != "" && c.ValidateChoice(h, selected) != nil {
		selected = ""
	}
	// A disconnected shared provider cannot be selected or used to
	// connect a personal provider. Keep the owner's own definitions
	// available for repair and removal.
	c.Providers = slices.DeleteFunc(c.Providers, func(p *app.ProfileProvider) bool {
		return p.GetSpec().GetScimInactive() || !p.HasOwner() && p.GetSpec().GetKind() == "slack" && !profiles.SharedSlack(p)
	})
	for _, p := range c.Providers {
		p.SetLabels(nil)
		if p.GetSpec() != nil {
			p.GetSpec().SetSlackSecretRef("")
		}
	}
	return app.ProfileProviderMineResponse_builder{
		Providers: c.Providers, Selected: selected, Policy: c.Policy, Effective: v,
	}.Build(), nil
}
