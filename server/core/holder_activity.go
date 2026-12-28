package core

import (
	"context"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	app "github.com/lesomnus/roster/rstr"
)

// Only the admin and control stacks have a session store wired for
// holder management. A grant in a product app cannot opt it in.
func (s coreHolder) sessionHolder(ctx context.Context, ref *app.HolderRef) (*app.HolderRef, error) {
	if s.endSession == nil {
		return nil, status.Error(codes.PermissionDenied, "holder activity requires the operator console")
	}
	return s.activityHolder(ctx, ref)
}

func (s coreHolder) activityHolder(ctx context.Context, ref *app.HolderRef) (*app.HolderRef, error) {
	if ref == nil {
		return nil, status.Error(codes.InvalidArgument, "a holder is required")
	}
	row, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{Ref: ref, Select: app.HolderSelect_builder{Tenant: app.TenantSelect_builder{}.Build()}.Build()}.Build())
	if err != nil {
		return nil, err
	}
	id, err := pdid.From(row.GetId())
	if err != nil {
		return nil, err
	}
	if err := s.mayReadOf(ctx, "ref", id); err != nil {
		return nil, err
	}
	tenant, err := pdid.From(row.GetTenant().GetId())
	if err != nil {
		return nil, err
	}
	access.Saw(ctx, access.Subject{Id: id, Tenant: tenant})
	return app.HolderRef_builder{Id: id.Bytes()}.Build(), nil
}

func (s coreHolder) Sessions(ctx context.Context, req *app.HolderSessionsRequest) (*app.HolderSessionsResponse, error) {
	who, err := s.sessionHolder(ctx, req.GetRef())
	if err != nil {
		return nil, err
	}
	page, err := s.Next().Session().List(ctx, app.SessionListRequest_builder{
		Filters: []*app.SessionFilter{app.SessionFilter_builder{Holder: who}.Build()},
		After:   req.GetAfter(), Reverse: true,
		Select: app.SessionSelect_builder{DateAuthenticated: z.Ptr(true), DateExpired: z.Ptr(true), DateIdle: z.Ptr(true), DateCreated: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	out := app.HolderSessionsResponse_builder{Next: page.GetNext()}
	for _, v := range page.GetItems() {
		out.Items = append(out.Items, app.HolderSession_builder{Id: v.GetId(), DateCreated: v.GetDateCreated(), DateAuthenticated: v.GetDateAuthenticated(), DateExpired: v.GetDateExpired(), DateIdle: v.GetDateIdle()}.Build())
	}
	return out.Build(), nil
}

func (s coreHolder) Consents(ctx context.Context, req *app.HolderConsentsRequest) (*app.HolderConsentsResponse, error) {
	if !s.operators {
		return nil, status.Error(codes.PermissionDenied, "holder activity requires the operator console")
	}
	who, err := s.activityHolder(ctx, req.GetRef())
	if err != nil {
		return nil, err
	}
	page, err := s.Next().Consent().List(ctx, app.ConsentListRequest_builder{
		Filters: []*app.ConsentFilter{app.ConsentFilter_builder{Holder: who}.Build()}, After: req.GetAfter(),
		Select: app.ConsentSelect_builder{App: z.Ptr(true), Document: z.Ptr(true), Scope: z.Ptr(true), Version: z.Ptr(true), Act: z.Ptr(true), DateCreated: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	return app.HolderConsentsResponse_builder{Items: page.GetItems(), Next: page.GetNext()}.Build(), nil
}

// WithSessionEnd enables holder session management for this plane's store.
func WithSessionEnd(end func(context.Context, pdid.Id, pdid.Id) error) Option {
	return func(s *Core) { s.endSession = end }
}

func (s coreHolder) EndSession(ctx context.Context, req *app.HolderEndSessionRequest) (*app.HolderEndSessionResponse, error) {
	who, err := s.sessionHolder(ctx, req.GetRef())
	if err != nil {
		return nil, err
	}
	holder, err := pdid.From(who.GetId())
	if err != nil {
		return nil, err
	}
	id, err := pdid.From(req.GetSessionId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid session ID")
	}
	if err := s.endSession(ctx, holder, id); err != nil {
		return nil, err
	}
	return app.HolderEndSessionResponse_builder{}.Build(), nil
}
