package core

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	app "github.com/lesomnus/roster/rstr"
)

// The default applies to existing tenants without rewriting their settings.
// The first change materialises it while holding the tenant lock.
func scimControl(ctx context.Context, next app.Server, tenant pdid.Id) (*app.ScimProtection, error) {
	v, err := next.ScimProtection().Get(ctx, app.ScimProtectionGetByScope(app.TenantById(tenant.Bytes())))
	if status.Code(err) == codes.NotFound {
		return app.ScimProtection_builder{Data: app.ScimControl_builder{Revision: 1, Policy: app.ScimPolicy_builder{
			WindowSeconds: 600, Maximum: 5, Percent: 10,
		}.Build()}.Build()}.Build(), nil
	}
	return v, err
}

func saveScimControl(ctx context.Context, next app.Server, tenant pdid.Id, v *app.ScimProtection) error {
	data := v.GetData()
	data.SetRevision(data.GetRevision() + 1)
	if len(v.GetId()) == 0 {
		_, err := next.ScimProtection().Add(ctx, app.ScimProtectionAddRequest_builder{Tenant: app.TenantById(tenant.Bytes()), Data: data}.Build())
		return err
	}
	_, err := next.ScimProtection().Patch(ctx, app.ScimProtectionPatchRequest_builder{
		Ref: v.Ref(), DateUpdated: v.GetDateUpdated(), Data: data,
	}.Build())
	return err
}

func scimDesignated(control *app.ScimControl, holder pdid.Id) bool {
	return slices.ContainsFunc(control.GetRecovery(), func(v *app.ScimDesignation) bool {
		return bytesEq(v.GetHolder(), holder.Bytes())
	})
}

// Resolve through the caller's wall before issuing a single aggregate query.
// An operator uses the customer port and still names exactly one tenant.
func (s coreTenant) scimTenant(ctx context.Context, ref *app.TenantRef, method string) (pdid.Id, error) {
	if err := s.acrossTheTenant(ctx, method); err != nil {
		return pdid.Nil, err
	}
	if ref == nil {
		return pdid.Nil, status.Error(codes.InvalidArgument, "ref: name the tenant")
	}
	t, err := s.TenantServiceServer.Get(ctx, app.TenantGetRequest_builder{
		Ref: ref, Select: app.TenantSelect_builder{DateDestroyed: z.Ptr(true), DateClosed: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return pdid.Nil, err
	}
	if t.HasDateDestroyed() || t.HasDateClosed() {
		return pdid.Nil, status.Error(codes.FailedPrecondition, "the tenant is unavailable")
	}
	id, err := pdid.From(t.GetId())
	if err != nil {
		return pdid.Nil, err
	}
	if f, ok := frame.From(ctx); ok && !s.operators && !f.Scope.All() && f.Tenant != id {
		return pdid.Nil, status.Error(codes.NotFound, "no such tenant")
	}
	return id, nil
}

type scimWrite interface {
	GetRef() *app.TenantRef
	GetRevision() uint32
	GetReason() string
}

// A decision is against both the policy the reviewer saw and the individual
// item versions. The tenant lock also serialises it with a fresh delivery.
func (s coreTenant) changeScim(ctx context.Context, req scimWrite, method string, holder []byte, change func(Core, pdid.Id, *app.ScimProtection, string) error) (*emptypb.Empty, error) {
	tenant, err := s.scimTenant(ctx, req.GetRef(), method)
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.GetReason())
	if reason == "" || utf8.RuneCountInString(reason) > 500 {
		return nil, status.Error(codes.InvalidArgument, "reason: give a reason of up to 500 characters")
	}
	apply := func(next app.Server, tx dialect.Driver) error {
		control, err := scimControl(ctx, next, tenant)
		if err != nil {
			return err
		}
		if req.GetRevision() != control.GetData().GetRevision() {
			return status.Error(codes.Aborted, "SCIM protection has changed. Read it again before deciding")
		}
		return change(s.over(next, tx), tenant, control, reason)
	}
	if len(holder) > 0 {
		// A recovery action may suspend a holder. Check its tenant before
		// touching the row and lock in the same order as a directory request.
		who, err := s.tenantOfHolder(ctx, app.HolderById(holder))
		if err != nil {
			return nil, err
		}
		if who != tenant {
			return nil, status.Error(codes.NotFound, "no such holder in this tenant")
		}
		err = s.only(ctx, holder, func(next app.Server, tx dialect.Driver) error {
			return s.locked(ctx, tx, next, tenant.Bytes(), apply)
		})
		if err != nil {
			return nil, err
		}
	} else if err := s.only(ctx, tenant.Bytes(), apply); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

func (s coreTenant) ConfigureScim(ctx context.Context, req *app.TenantConfigureScimRequest) (*emptypb.Empty, error) {
	return s.changeScim(ctx, req, app.TenantService_ConfigureScim_FullMethodName, nil, func(at Core, tenant pdid.Id, v *app.ScimProtection, reason string) error {
		p := req.GetPolicy()
		if p.GetWindowSeconds() < 60 || p.GetWindowSeconds() > 86400 || p.GetMaximum() < 1 || p.GetMaximum() > 1000000 || p.GetPercent() < 1 || p.GetPercent() > 100 {
			return status.Error(codes.InvalidArgument, "policy: choose 60 to 86400 seconds, a maximum of 1 to 1000000 people and a percentage of 1 to 100")
		}
		v.GetData().SetPolicy(p)
		if err := saveScimControl(ctx, at.Next(), tenant, v); err != nil {
			return err
		}
		return at.recordScim(ctx, tenant, "configured", reason, app.ScimChange_builder{WindowSeconds: p.GetWindowSeconds(), Maximum: p.GetMaximum(), Percent: p.GetPercent()}.Build())
	})
}

// Current decisions and the underlying Past tables are internal, even to
// an embedded application that registers the whole generated server. All
// reads and writes go through scoped tenant operations or a directory flow.
func (Core) ScimProtection() app.ScimProtectionServiceServer {
	return app.UnimplementedScimProtectionServiceServer{}
}
func (Core) ScimDeactivation() app.ScimDeactivationServiceServer {
	return app.UnimplementedScimDeactivationServiceServer{}
}
func (Core) Event() app.EventServiceServer { return app.UnimplementedEventServiceServer{} }
func (Core) Fact() app.FactServiceServer   { return app.UnimplementedFactServiceServer{} }
