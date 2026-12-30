package core

import (
	"bytes"
	"context"
	"strconv"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// SCIMProvider finds the definition for this connection, active or
// inactive. Only the immutable connection ID within its tenant identifies
// it. The display name and the alias never confer ownership.
func SCIMProvider(ctx context.Context, next app.Server, c *app.Connection) (*app.ProfileProvider, error) {
	p, _, err := findSCIMProvider(ctx, next, c)
	if err == nil && p == nil {
		return nil, status.Error(codes.NotFound, "no SCIM profile provider for this connection")
	}
	return p, err
}

func findSCIMProvider(ctx context.Context, next app.Server, c *app.Connection) (*app.ProfileProvider, string, error) {
	id, err := pdid.From(c.GetId())
	if err != nil || id.Domain() != pd.ConnectionDomain {
		return nil, "", status.Error(codes.InvalidArgument, "a SCIM provider requires a connection ID")
	}
	tenant, err := pdid.From(c.GetTenant().GetId())
	if err != nil || tenant.Domain() != pd.TenantDomain {
		return nil, "", status.Error(codes.InvalidArgument, "a SCIM provider requires a tenant ID")
	}
	key := id.String()
	base := "scim-" + key
	matches := func(p *app.ProfileProvider) bool {
		return !p.HasOwner() && p.GetSpec().GetKind() == "scim" && p.GetSpec().GetConnection() == key &&
			bytes.Equal(p.GetTenant().GetId(), tenant.Bytes())
	}
	// The normal per-person read needs one indexed lookup. An existing
	// alias can belong to a different provider, or have become free since
	// the connection was created. Check every page before allocating a row.
	p, err := next.ProfileProvider().Get(ctx, app.ProfileProviderGetBySlug(base, c.GetTenant().Ref()))
	if err == nil && matches(p) {
		return p, "", nil
	}
	if err != nil && status.Code(err) != codes.NotFound {
		return nil, "", err
	}
	q := app.ProfileProviderListRequest_builder{
		Filters: []*app.ProfileProviderFilter{app.ProfileProviderFilter_builder{Tenant: c.GetTenant().Ref()}.Build()},
		Size:    100,
	}
	var found *app.ProfileProvider
	aliases := map[string]bool{}
	for {
		page, err := next.ProfileProvider().List(ctx, q.Build())
		if err != nil {
			return nil, "", err
		}
		for _, p := range page.GetItems() {
			aliases[p.GetAlias()] = true
			if !matches(p) {
				continue
			}
			if found != nil {
				return nil, "", status.Error(codes.FailedPrecondition, "ambiguous SCIM profile provider")
			}
			found = p
		}
		if q.After = page.GetNext(); q.After == "" {
			break
		}
	}
	alias := base
	for n := 2; aliases[alias]; n++ {
		alias = base + "-" + strconv.Itoa(n)
	}
	return found, alias, nil
}

// EnsureSCIMProvider runs on the storage layer under Core, while the
// caller holds the tenant lock. The ordinary store records the write.
// An already current definition requires no write or version change.
func EnsureSCIMProvider(ctx context.Context, next app.Server, c *app.Connection) (*app.ProfileProvider, error) {
	if !c.GetProvisions() || c.GetDateErased() != nil {
		return nil, status.Error(codes.FailedPrecondition, "the connection does not provision this tenant")
	}
	return setSCIMProvider(ctx, next, c, true, false)
}

// Keep the same provider ID through a suspension, including in defaults,
// enforced fields and personal compositions. A new connection always gets a
// different ID, even when an old name is reused.
func setSCIMProvider(ctx context.Context, next app.Server, c *app.Connection, active, reset bool) (*app.ProfileProvider, error) {
	p, alias, err := findSCIMProvider(ctx, next, c)
	if err != nil {
		return nil, err
	}
	k, _ := pdid.From(c.GetId())
	name := "SCIM · " + c.GetName()
	spec := app.ProfileProviderSpec_builder{Kind: "scim", Connection: k.String(), ScimInactive: !active}.Build()
	if p == nil {
		if !active {
			return nil, nil
		}
		return next.ProfileProvider().Add(ctx, app.ProfileProviderAddRequest_builder{
			Tenant: c.GetTenant().Ref(), Alias: alias, Name: name, Spec: spec,
		}.Build())
	}
	wasActive := !p.GetSpec().GetScimInactive()
	changed := wasActive != active
	if reset || changed {
		if err := eraseProviderSources(ctx, next, p.Ref()); err != nil {
			return nil, err
		}
	}
	if !changed && p.GetName() == name {
		return p, nil
	}
	return next.ProfileProvider().Patch(ctx, app.ProfileProviderPatchRequest_builder{
		Ref: p.Ref(), Name: z.Ptr(name), Spec: spec, DateUpdated: p.GetDateUpdated(),
	}.Build())
}

// EnsureSCIMProvider repairs an existing connection under the tenant lock.
// Re-read the connection before acting so that a concurrent disable or
// removal cannot be undone at startup.
func (s Core) EnsureSCIMProvider(ctx context.Context, c *app.Connection) error {
	if !s.deployment(ctx) {
		return status.Error(codes.PermissionDenied, "profile provider startup is deployment work")
	}
	id, err := sentId(c.GetId())
	if err != nil || id.Domain() != pd.ConnectionDomain {
		return status.Error(codes.InvalidArgument, "a SCIM provider requires a connection ID")
	}
	tenant := c.GetTenant().GetId()
	if len(tenant) == 0 {
		tenant, _, err = s.tenantOfConnection(ctx, c.Ref())
		if status.Code(err) == codes.NotFound {
			return nil
		}
		if err != nil {
			return err
		}
	}
	if t, err := sentId(tenant); err != nil || t.Domain() != pd.TenantDomain {
		return status.Error(codes.InvalidArgument, "a SCIM provider requires a tenant ID")
	}
	return s.only(ctx, tenant, func(next app.Server, _ dialect.Driver) error {
		now, err := next.Connection().Get(ctx, app.ConnectionGetRequest_builder{
			Ref: app.ConnectionById(id.Bytes()), Select: app.ConnectionSelect_builder{
				Tenant: app.TenantSelect_builder{DateClosed: z.Ptr(true), DateDestroyed: z.Ptr(true)}.Build(),
				Name:   z.Ptr(true), Provisions: z.Ptr(true),
			}.Build(),
		}.Build())
		if status.Code(err) == codes.NotFound {
			return nil
		}
		if err != nil {
			return err
		}
		t := now.GetTenant()
		if !bytes.Equal(tenant, t.GetId()) {
			return status.Error(codes.InvalidArgument, "SCIM connection belongs to a different tenant")
		}
		if !now.GetProvisions() || t.GetDateClosed() != nil || t.GetDateDestroyed() != nil {
			return nil
		}
		_, err = EnsureSCIMProvider(ctx, next, now)
		return err
	})
}

// EnsureSCIMProviders brings existing provisioning connections into the
// catalog on upgrade. Each tenant's change commits independently.
func (s Core) EnsureSCIMProviders(ctx context.Context) error {
	if !s.deployment(ctx) {
		return status.Error(codes.PermissionDenied, "profile provider startup is deployment work")
	}
	q := app.ConnectionListRequest_builder{
		Size:   100,
		Select: app.ConnectionSelect_builder{Tenant: app.TenantSelect_builder{}.Build(), Provisions: z.Ptr(true)}.Build(),
	}
	for {
		page, err := s.Next().Connection().List(ctx, q.Build())
		if err != nil {
			return err
		}
		for _, c := range page.GetItems() {
			if c.GetProvisions() {
				if err := s.EnsureSCIMProvider(ctx, c); err != nil {
					return err
				}
			}
		}
		if q.After = page.GetNext(); q.After == "" {
			return nil
		}
	}
}
