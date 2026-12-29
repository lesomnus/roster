package rostertest_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

// Use both installations and keep the credentials while the underlying rows
// change. Neither a sign-in nor a previously built assertion supplies claims.
func TestDoorReadsOnlyExposedGroupsAndSelectedLinkedAccounts(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	methods := append(slices.Clone(bearer.Methods), rstr.MeService_Get_FullMethodName,
		rstr.GroupMembershipService_List_FullMethodName, rstr.GroupExposureService_List_FullMethodName,
		rstr.IdentityService_List_FullMethodName)
	e, at := newRoster(t, rostertest.Allow(methods...))
	u := e.Server.Ungated
	a := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})
	b := callers(t, bearer.Config{At: at, Key: e.TenantKey})
	check := func(client string, providers, groups, accounts []string) {
		t.Helper()
		for _, c := range []*bearer.Callers{a, b} {
			gs, ids, err := c.AssertionClaims(ctx, e.Kim.String(), e.Acme.String(), client, providers)
			x.NoError(err)
			x.Equal(groups, gs)
			x.Equal(accounts, ids)
		}
	}
	both := []string{"work", "github"}
	empty := []string{}
	check("", nil, nil, nil)
	check("", both, nil, empty)
	// The app-administrator role is limited to this app. Reaches at
	// roster needs a tenant-wide binding read to confirm complete coverage.
	// The key itself never has to list bindings.
	_, _, err := a.AssertionClaims(ctx, e.Kim.String(), e.Acme.String(), "page", both)
	x.ErrorIs(err, bearer.ErrUnreachable)
	role, err := u.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build(), Alias: "read-grants", Methods: []string{rstr.BindingService_List_FullMethodName},
	}.Build())
	x.NoError(err)
	e.Bind(t, role.Ref(), e.App, nil)
	check("page", both, empty, empty)
	person := func(id pdid.Id) *rstr.HolderRef { return rstr.HolderRef_builder{Id: id.Bytes()}.Build() }
	link := func(who pdid.Id, provider, sub string) *rstr.Identity {
		t.Helper()
		v, err := u.Identity().Add(ctx, rstr.IdentityAddRequest_builder{Holder: person(who), Provider: provider, Subject: sub}.Build())
		x.NoError(err)
		return v
	}
	join := func(tenant, who pdid.Id, alias, client string) (*rstr.GroupMembership, *rstr.GroupExposure) {
		t.Helper()
		g, err := u.Group().Add(ctx, rstr.GroupAddRequest_builder{Tenant: rstr.TenantRef_builder{Id: tenant.Bytes()}.Build(), Alias: alias}.Build())
		x.NoError(err)
		m, err := u.GroupMembership().Add(ctx, rstr.GroupMembershipAddRequest_builder{Group: g.Ref(), Holder: person(who)}.Build())
		x.NoError(err)
		if client == "" {
			return m, nil
		}
		ex, err := u.GroupExposure().Add(ctx, rstr.GroupExposureAddRequest_builder{Group: g.Ref(), Client: client}.Build())
		x.NoError(err)
		return m, ex
	}

	lee := e.Person(t, e.Acme, "lee")
	another := e.Person(t, e.Beta, "kim")
	link(lee, "github", "111")
	link(another, "github", "112")
	link(e.Kim, "directory", "222")
	work := link(e.Kim, "work", "org:333")
	link(e.Kim, "github", "444")
	join(e.Acme, lee, "another-person", "page")
	join(e.Beta, another, "another-tenant", "page")
	join(e.Acme, e.Kim, "hidden", "")
	join(e.Acme, e.Kim, "separate", "Page")
	_, exposed := join(e.Acme, e.Kim, "staff", "page")
	member, _ := join(e.Acme, e.Kim, "developers", "page")
	check("page", both, []string{"developers", "staff"}, []string{"github:444", "work:org:333"})
	check("Page", nil, []string{"separate"}, nil)
	check("", []string{"github"}, nil, []string{"github:444"})

	_, err = u.GroupExposure().Erase(ctx, exposed.Ref())
	x.NoError(err)
	e.Password(t, e.Kim) // Keep another way in when removing the identity.
	_, err = u.Identity().Erase(ctx, work.Ref())
	x.NoError(err)
	check("page", both, []string{"developers"}, []string{"github:444"})
	_, err = u.GroupMembership().Erase(ctx, member.Ref())
	x.NoError(err)
	check("page", []string{"work"}, empty, empty)
	_, _, err = a.AssertionClaims(ctx, e.Kim.String(), e.Beta.String(), "page", both)
	x.ErrorIs(err, bearer.ErrRefused)
	e.Suspend(t, e.Kim)
	_, _, err = a.AssertionClaims(ctx, e.Kim.String(), e.Acme.String(), "page", both)
	x.ErrorIs(err, bearer.ErrRefused)
}

// Losing a tenant grant must stop issuance even if an app-specific or
// site-specific role still allows a successful, narrower list.
func TestDoorDoesNotSignClaimsFromNarrowedLists(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	methods := append(slices.Clone(bearer.Methods), rstr.BindingService_List_FullMethodName, rstr.GroupExposureService_List_FullMethodName)
	e, at := newRoster(t, rostertest.Allow(methods...))
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})
	u := e.Server.Ungated
	tenant := rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build()
	site, err := u.Site().Add(ctx, rstr.SiteAddRequest_builder{Tenant: tenant, Alias: "seoul"}.Build())
	x.NoError(err)
	role, err := u.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: tenant, Alias: "read-profiles", Methods: []string{rstr.IdentityService_List_FullMethodName, rstr.GroupMembershipService_List_FullMethodName},
	}.Build())
	x.NoError(err)
	check := func(client string, providers []string, want error) {
		t.Helper()
		gs, ids, err := c.AssertionClaims(ctx, e.Kim.String(), e.Acme.String(), client, providers)
		x.ErrorIs(err, want)
		if want != nil {
			x.Nil(gs)
			x.Nil(ids)
		} else {
			x.Equal([]string{}, gs)
			x.Equal([]string{}, ids)
		}
	}
	check("page", nil, bearer.ErrUnreachable) // app-administrator alone
	e.Bind(t, role.Ref(), e.App, site.Ref())
	providers := []string{"github"}
	check("page", nil, bearer.ErrUnreachable)
	check("", providers, bearer.ErrUnreachable)
	wide := e.Bind(t, role.Ref(), e.App, nil)
	check("page", providers, nil)
	_, err = u.Binding().Erase(ctx, wide)
	x.NoError(err)
	check("page", providers, bearer.ErrUnreachable)
}
