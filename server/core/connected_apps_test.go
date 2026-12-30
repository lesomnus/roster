package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lesomnus/payday/pdid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/grants"
	"github.com/lesomnus/roster/server/pd"
)

type grantHolder struct {
	app.UnimplementedHolderServiceServer
	h *app.Holder
}

func (s grantHolder) Get(context.Context, *app.HolderGetRequest) (*app.Holder, error) {
	return s.h, nil
}

// An issuer may support listing without either kind of revocation.
type grantDirectory struct {
	caps    grants.Capabilities
	subject grants.Subject
	calls   int
}

func (d *grantDirectory) Capabilities() grants.Capabilities { return d.caps }

func (d *grantDirectory) List(_ context.Context, subject grants.Subject) ([]grants.Grant, error) {
	d.subject = subject
	return []grants.Grant{{ClientID: "calendar", LastUsed: time.Unix(1735000000, 0)}}, nil
}

func (d *grantDirectory) Revoke(context.Context, grants.Subject, string) error {
	d.calls++
	return errors.New("private issuer details")
}

func (d *grantDirectory) RevokeAll(context.Context, grants.Subject) error {
	d.calls++
	return nil
}

func TestConnectedAppsRespectTheIssuerCapabilities(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	tenant, holder := pdid.New(pd.TenantDomain), pdid.New(pd.HolderDomain)
	row := app.Holder_builder{Id: holder.Bytes(), Tenant: app.Tenant_builder{Id: tenant.Bytes()}.Build()}.Build()
	s := coreHolder{HolderServiceServer: grantHolder{h: row}}
	d := &grantDirectory{caps: grants.Capabilities{Issuer: "https://issuer.example.com"}}
	WithGrantManager(d)(&s.Core)
	ref := app.HolderBySlug("alex", app.TenantById(tenant.Bytes()))
	seen, err := s.ConnectedApps(ctx, app.HolderConnectedAppsRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	x.Equal(grants.Subject{Tenant: tenant.String(), Holder: holder.String()}, d.subject)
	x.True(seen.GetEnabled())
	x.False(seen.GetCanRevoke())
	x.False(seen.GetCanRevokeAll())
	x.Len(seen.GetItems(), 1)
	entry := seen.GetItems()[0]
	x.Equal(int64(1735000000), entry.GetDateUsed().GetSeconds())
	x.Nil(entry.GetDateGranted())
	x.Nil(entry.GetDateExpired())

	one := app.HolderRevokeGrantRequest_builder{Ref: ref, Issuer: d.caps.Issuer, ClientId: entry.GetClientId()}.Build()
	all := app.HolderRevokeGrantRequest_builder{Ref: ref, Issuer: d.caps.Issuer, All: true}.Build()
	_, err = s.RevokeGrant(ctx, one)
	x.Equal(codes.Unimplemented, status.Code(err))
	_, err = s.RevokeGrant(ctx, all)
	x.Equal(codes.Unimplemented, status.Code(err))
	x.Zero(d.calls)

	d.caps.CanRevokeAll = true
	_, err = s.RevokeGrant(ctx, one)
	x.Equal(codes.Unimplemented, status.Code(err))
	x.Zero(d.calls, "a single-client request must not fall back to revoking every grant")
	_, err = s.RevokeGrant(ctx, all)
	x.NoError(err)
	x.Equal(1, d.calls)

	d.caps.CanRevoke = true
	_, err = s.RevokeGrant(ctx, one)
	x.Equal(codes.Unavailable, status.Code(err))
	x.NotContains(err.Error(), "private issuer details")
	x.Equal(2, d.calls)
}
