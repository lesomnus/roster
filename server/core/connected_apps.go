package core

import (
	"context"
	"time"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/grants"
	"github.com/lesomnus/roster/server/pd"
)

// WithGrantManager enables management of external OAuth grants for holders
// in this data plane. There is no dependency on a particular sign-in app.
func WithGrantManager(manager grants.GrantManager) Option {
	return func(s *Core) { s.grantManager = manager }
}

// Both RPCs look up the person through the caller's wall before contacting
// the issuer. Self-service is narrowed by that wall to the caller's own row.
// Reading someone else's grants requires the same standing as SignsIn.
func (s coreHolder) grantSubject(ctx context.Context, ref *app.HolderRef, revoke bool) (grants.Subject, error) {
	if ref == nil {
		return grants.Subject{}, pderr.Invalidf("ref", "a holder is required")
	}
	h, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{
		Ref: ref,
		Select: app.HolderSelect_builder{
			Labels: z.Ptr(true),
			Tenant: app.TenantSelect_builder{DateDestroyed: z.Ptr(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		return grants.Subject{}, err
	}
	who, err := pdid.From(h.GetId())
	if err != nil || who.Domain() != pd.HolderDomain || h.NoPerson() {
		return grants.Subject{}, status.Error(codes.NotFound, "no such person")
	}
	tenant, err := pdid.From(h.GetTenant().GetId())
	if err != nil || tenant.Domain() != pd.TenantDomain || h.GetTenant().HasDateDestroyed() {
		return grants.Subject{}, status.Error(codes.NotFound, "no such person")
	}
	if err := s.mayReadOf(ctx, "ref", who); err != nil {
		return grants.Subject{}, err
	}
	if revoke {
		if err := s.mayReach(ctx, "ref", who); err != nil {
			return grants.Subject{}, err
		}
	}
	access.Saw(ctx, access.Subject{Id: who, Tenant: tenant})
	return grants.Subject{Holder: who.String(), Tenant: tenant.String()}, nil
}

// Issuer errors may contain remote response bodies or request headers.
// Never propagate them into the RPC status or the access log.
func grantFailure(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return status.FromContextError(err).Err()
	}
	return status.Error(codes.Unavailable, "the issuer could not complete the connected apps request")
}

func grantTime(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func (s coreHolder) ConnectedApps(ctx context.Context, req *app.HolderConnectedAppsRequest) (*app.HolderConnectedAppsResponse, error) {
	subject, err := s.grantSubject(ctx, req.GetRef(), false)
	if err != nil {
		return nil, err
	}
	if s.grantManager == nil {
		return &app.HolderConnectedAppsResponse{}, nil
	}
	c := s.grantManager.Capabilities()
	list, err := s.grantManager.List(ctx, subject)
	if err != nil {
		return nil, grantFailure(ctx)
	}
	out := app.HolderConnectedAppsResponse_builder{
		Enabled: true, Issuer: c.Issuer, Partial: c.Partial,
		CanRevoke: c.CanRevoke, CanRevokeAll: c.CanRevokeAll,
	}
	for _, g := range list {
		out.Items = append(out.Items, app.ConnectedApp_builder{
			ClientId: g.ClientID, Name: g.Name, Scopes: g.Scopes, Audiences: g.Audiences,
			DateGranted: grantTime(g.GrantedAt), DateExpired: grantTime(g.ExpiresAt), DateUsed: grantTime(g.LastUsed),
		}.Build())
	}
	return out.Build(), nil
}

func (s coreHolder) RevokeGrant(ctx context.Context, req *app.HolderRevokeGrantRequest) (*app.HolderRevokeGrantResponse, error) {
	subject, err := s.grantSubject(ctx, req.GetRef(), true)
	if err != nil {
		return nil, err
	}
	if s.grantManager == nil {
		return nil, status.Error(codes.FailedPrecondition, "connected apps are not configured")
	}
	if req.GetIssuer() == "" {
		return nil, pderr.Invalidf("issuer", "supply the issuer shown for this holder")
	}
	c := s.grantManager.Capabilities()
	if c.Issuer != req.GetIssuer() {
		return nil, status.Error(codes.FailedPrecondition, "the issuer changed, refresh connected apps before revoking")
	}
	client := req.GetClientId()
	if req.GetAll() {
		if client != "" {
			return nil, pderr.Invalidf("client_id", "choose one client or all clients")
		}
		if !c.CanRevokeAll {
			return nil, status.Error(codes.Unimplemented, "this issuer does not support revoking all app grants")
		}
		err = s.grantManager.RevokeAll(ctx, subject)
	} else {
		if !grants.ValidClientID(client) {
			return nil, pderr.Invalidf("client_id", "a valid OAuth client ID is required")
		}
		if !c.CanRevoke {
			return nil, status.Error(codes.Unimplemented, "this issuer does not support revoking a single app's grants")
		}
		err = s.grantManager.Revoke(ctx, subject, client)
	}
	if err != nil {
		return nil, grantFailure(ctx)
	}
	return &app.HolderRevokeGrantResponse{}, nil
}
