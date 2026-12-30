package core

import (
	"bytes"
	"context"
	"slices"

	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/profiles"
)

var noProvider = status.Error(codes.NotFound, "profile provider not found")
var managedSCIM = status.Error(codes.PermissionDenied, "SCIM profile providers are managed by provisioning connections")

// Serialize edits of the graph and its default on the tenant row. A user's
// edit takes the holder's lock first, in the same order as holder erasure.
func (s Core) profileEdit(ctx context.Context, tenant []byte, fn func(app.Server, *app.Tenant) error) error {
	return s.only(ctx, tenant, func(next app.Server, _ dialect.Driver) error {
		t, err := profileTenant(ctx, next, app.TenantById(tenant))
		if err != nil {
			return err
		}
		return fn(next, t)
	})
}

func (s coreProfileProvider) Add(ctx context.Context, req *app.ProfileProviderAddRequest) (*app.ProfileProvider, error) {
	if err := s.acrossTheTenant(ctx, app.ProfileProviderService_Add_FullMethodName); err != nil {
		return nil, err
	}
	if req.HasOwner() {
		return nil, pderr.Invalidf("owner", "personal providers are created through SaveMine")
	}
	t, err := profileTenant(ctx, s.Next(), req.GetTenant())
	if err != nil {
		return nil, err
	}
	var out *app.ProfileProvider
	err = s.profileEdit(ctx, t.GetId(), func(next app.Server, t *app.Tenant) error {
		var err error
		out, err = s.createDefinition(ctx, next, t, nil, req)
		return err
	})
	return out, err
}

func (s coreProfileProvider) createDefinition(ctx context.Context, next app.Server, t *app.Tenant, owner *app.Holder, req *app.ProfileProviderAddRequest) (*app.ProfileProvider, error) {
	req = proto.CloneOf(req)
	if !req.HasId() {
		req.SetId(pdid.New(pd.ProfileProviderDomain).Bytes())
	}
	req.SetTenant(t.Ref())
	p := app.ProfileProvider_builder{
		Id: req.GetId(), Tenant: t, Owner: owner, Alias: req.GetAlias(), Name: req.GetName(), Spec: req.GetSpec(),
	}.Build()
	if err := s.checkDefinition(ctx, next, t, nil, p); err != nil {
		return nil, err
	}
	return next.ProfileProvider().Add(ctx, req)
}

func (s coreProfileProvider) Patch(ctx context.Context, req *app.ProfileProviderPatchRequest) (*app.ProfileProvider, error) {
	if err := s.acrossTheTenant(ctx, app.ProfileProviderService_Patch_FullMethodName); err != nil {
		return nil, err
	}
	return s.changeShared(ctx, req)
}

func (s coreProfileProvider) Update(ctx context.Context, req *app.ProfileProviderUpdateRequest) (*app.ProfileProvider, error) {
	if err := s.acrossTheTenant(ctx, app.ProfileProviderService_Update_FullMethodName); err != nil {
		return nil, err
	}
	patch := app.ProfileProviderPatchRequest_builder{Ref: req.GetRef(), DateUpdated: req.GetDateUpdated(), Spec: req.GetSpec()}
	if req.HasName() {
		patch.Name = z.Ptr(req.GetName())
	}
	return versioned(s.changeShared(ctx, patch.Build()))
}

func (s coreProfileProvider) shared(ctx context.Context, ref *app.ProfileProviderRef) (*app.ProfileProvider, error) {
	p, err := s.ProfileProviderServiceServer.Get(ctx, ref.Pick())
	if err != nil {
		return nil, err
	}
	if p.HasOwner() {
		return nil, noProvider
	}
	return p, nil
}

func (s coreProfileProvider) changeShared(ctx context.Context, req *app.ProfileProviderPatchRequest) (*app.ProfileProvider, error) {
	p, err := s.shared(ctx, req.GetRef())
	if err != nil {
		return nil, err
	}
	var out *app.ProfileProvider
	err = s.profileEdit(ctx, p.GetTenant().GetId(), func(next app.Server, t *app.Tenant) error {
		patch := proto.CloneOf(req)
		patch.SetRef(p.Ref())
		var err error
		out, err = s.changeDefinition(ctx, next, t, nil, patch)
		return err
	})
	return out, err
}

func (s coreProfileProvider) changeDefinition(ctx context.Context, next app.Server, t *app.Tenant, owner *app.Holder, req *app.ProfileProviderPatchRequest) (*app.ProfileProvider, error) {
	old, err := next.ProfileProvider().Get(ctx, req.GetRef().Pick())
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(old.GetTenant().GetId(), t.GetId()) || !bytes.Equal(old.GetOwner().GetId(), owner.GetId()) {
		return nil, noProvider
	}
	if err := s.mayWriteDeclared(ctx, "ref", old.GetLabels()); err != nil {
		return nil, err
	}
	if req.GetSpecNull() {
		return nil, pderr.Invalidf("spec", "a provider needs a definition")
	}
	p := proto.CloneOf(old)
	if req.HasSpec() {
		p.SetSpec(req.GetSpec())
	}
	if req.HasAlias() {
		p.SetAlias(req.GetAlias())
	}
	if req.HasName() {
		p.SetName(req.GetName())
	}
	if err := s.checkDefinition(ctx, next, t, old, p); err != nil {
		return nil, err
	}
	out, err := next.ProfileProvider().Patch(ctx, req)
	if err != nil {
		return nil, err
	}
	// Do not carry an observation from an old integration across a change
	// of kind, connection or workspace. Merely renaming it keeps the data.
	if !proto.Equal(old.GetSpec(), p.GetSpec()) {
		if err := eraseProviderSources(ctx, next, p.Ref()); err != nil {
			return nil, err
		}
		if !p.HasOwner() && old.GetSpec().GetKind() == "slack" {
			if err := updatePersonalReferences(ctx, next, t, old, p); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (s coreProfileProvider) checkDefinition(ctx context.Context, next app.Server, t *app.Tenant, old, p *app.ProfileProvider) error {
	// Only the connection lifecycle creates and changes SCIM definitions.
	// This also covers a kind change in either direction and personal edits.
	if old.GetSpec().GetKind() == "scim" || p.GetSpec().GetKind() == "scim" || p.GetSpec().GetScimInactive() {
		return managedSCIM
	}
	if p.GetAlias() == "roster" || p.GetAlias() == "default" {
		return pderr.Invalidf("alias", "reserved profile provider name")
	}
	spec := p.GetSpec()
	if ref := spec.GetSlackSecretRef(); ref != "" && (p.HasOwner() || ref != old.GetSpec().GetSlackSecretRef() && !s.deployment(ctx)) {
		return status.Error(codes.PermissionDenied, "only the deployment may name a Slack integration")
	}
	c, err := catalogFor(ctx, next, t, p.GetOwner().GetId())
	if err != nil {
		return err
	}
	if p.HasOwner() {
		if !slices.Contains(c.Policy.GetPersonalTypes(), spec.GetKind()) {
			return status.Error(codes.PermissionDenied, "this tenant does not allow this kind of personal provider")
		}
		if spec.GetKind() == "github" && spec.GetConnection() != "" && spec.GetConnection() != "github" {
			return pderr.Invalidf("spec.connection", "a personal GitHub profile uses the github connection")
		}
	}
	if old != nil {
		c.Providers = slices.DeleteFunc(c.Providers, func(v *app.ProfileProvider) bool { return bytes.Equal(v.GetId(), old.GetId()) })
	}
	c.Providers = append(c.Providers, p)
	if err := c.ValidateProviderChange(old, p); err != nil {
		return pderr.Invalidf("spec", "%s", err)
	}
	return nil
}

func validCatalog(c profiles.Catalog, field string) error {
	if err := c.ValidatePolicy(); err != nil {
		return pderr.Invalidf(field, "%s", err)
	}
	return nil
}
