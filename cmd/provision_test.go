package cmd_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/z"

	"github.com/lesomnus/payday/admission"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	entlink "github.com/lesomnus/roster/internal/ent/link"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/vouch"
)

// A tenant made from a template the deployment declares (#706):
// `TenantService/Provision`. `server/core/provision.go` says what is written
// and whose work it is, and `tenant_svc.ext.proto` who may call it.

// loftIssuer and loftClient are the provider a template's connection and an
// owner's own tenant's connection are both at, in the tests below.
const (
	loftIssuer = "https://accounts.google.com"
	loftClient = "loft-client"
)

// loftTemplate is a template as a deployment declares one, installing no app:
// `cmd` builds no app's document, and its tests leave that slot empty.
func loftTemplate() cmd.TenantTemplate {
	return cmd.TenantTemplate{
		Hosts: []string{"{alias}.loft.example"},
		Connections: []cmd.ConnectionKeys{{
			Name: "google", Issuer: loftIssuer, ClientId: loftClient, SecretRef: "env:GOOGLE_CLIENT_SECRET",
		}},
		Config: &cmd.Settings{Password: z.Ptr(false), Enrol: z.Ptr("invited")},
	}
}

// provisioning is [keyedFor] with `loft` declared, and `with` after it.
func provisioning(t *testing.T, with func(*cmd.Config), methods ...string) *keyedBuilt {
	t.Helper()

	return keyedFor(t, func(c *cmd.Config) {
		c.Tenant.Templates = map[string]cmd.TenantTemplate{"loft": loftTemplate()}
		if with != nil {
			with(c)
		}
	}, methods...)
}

// anOwner is somebody of `in` with an account at a connection of their tenant
// at `issuer` and `client`, named by `claim`: `Erin`, with the address
// `erin@<tenant>.example` proved and `erin.other@…` not.
func anOwner(t *testing.T, s *cmd.Server, in pdid.Id, alias, client, claim string) pdid.Id {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	at := app.TenantRef_builder{Id: in.Bytes()}.Build()

	_, err := s.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
		Tenant: at, Name: "work", Issuer: loftIssuer, ClientId: client, SubjectClaim: claim,
	}.Build())
	if status.Code(err) != codes.AlreadyExists {
		x.NoError(err)
	}

	v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: alias, Name: "Erin"}.Build())
	x.NoError(err)
	who := mustId(t, v.GetId())
	mustIdentity(t, ctx, s, who, "work", "g-"+alias)

	e, err := s.Ungated.Email().Add(ctx, app.EmailAddRequest_builder{
		Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(), Address: alias + "@owner.example",
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Email().Patch(ctx, app.EmailPatchRequest_builder{
		Ref: app.EmailRef_builder{Id: e.GetId()}.Build(), DateVerified: timestamppb.Now(), DateUpdated: e.GetDateUpdated(),
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Email().Add(ctx, app.EmailAddRequest_builder{
		Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(), Address: alias + ".other@owner.example",
	}.Build())
	x.NoError(err)

	return who
}

// provision is `Provision` of `loft` as the key, for `owner` (nil for none).
func provision(b *keyedBuilt, alias string, owner []byte, address string) (*app.TenantProvisionResponse, error) {
	return app.NewTenantServiceClient(b.Conn).Provision(bearing(context.Background(), b.Token), app.TenantProvisionRequest_builder{
		Template: "loft", Alias: alias, Name: "New Co", Owner: owner, Address: address,
	}.Build())
}

// madeOf is what a provision left in the tenant `alias`, read past the wall.
type madeOf struct {
	tenant     *app.Tenant
	admin      *app.Holder
	emails     []*app.Email
	identities []*app.Identity
	hosts      []*app.Host
	conns      []*app.Connection
}

func leftIn(t *testing.T, s *cmd.Server, alias string) (*madeOf, bool) {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	tn, err := s.Ungated.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Alias: z.Ptr(alias)}.Build(),
		Select: app.TenantSelect_builder{All: z.Ptr(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return nil, false
	}
	x.NoError(err)
	at := app.TenantRef_builder{Id: tn.GetId()}.Build()
	out := &madeOf{tenant: tn}

	out.admin, err = s.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref:    app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Tenant: at, Alias: z.Ptr(core.Administers)}.Build()}.Build(),
		Select: app.HolderSelect_builder{All: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	admin := app.HolderRef_builder{Id: out.admin.GetId()}.Build()

	es, err := s.Ungated.Email().List(ctx, app.EmailListRequest_builder{
		Filters: []*app.EmailFilter{app.EmailFilter_builder{Holder: admin}.Build()},
	}.Build())
	x.NoError(err)
	out.emails = es.GetItems()

	is, err := s.Ungated.Identity().List(ctx, app.IdentityListRequest_builder{
		Filters: []*app.IdentityFilter{app.IdentityFilter_builder{Holder: admin}.Build()},
	}.Build())
	x.NoError(err)
	out.identities = is.GetItems()

	hs, err := s.Ungated.Host().List(ctx, app.HostListRequest_builder{
		Filters: []*app.HostFilter{app.HostFilter_builder{Tenant: at}.Build()},
	}.Build())
	x.NoError(err)
	out.hosts = hs.GetItems()

	cs, err := s.Ungated.Connection().List(ctx, app.ConnectionListRequest_builder{
		Filters: []*app.ConnectionFilter{app.ConnectionFilter_builder{Tenant: at}.Build()},
	}.Build())
	x.NoError(err)
	out.conns = cs.GetItems()

	return out, true
}

// TestAKeyThatListsProvisionAloneMakesATenantFromATemplate: a deployment key
// as itself, whose list names `Provision` and nothing else, makes the tenant
// the template declares, whole -- its settings, its connection with the
// deployment's secret, its name with the alias in it -- and the owner is its
// `admin`, with their name, their address proved and their account at the
// template's connection. Nothing of it is labelled declared.
func TestAKeyThatListsProvisionAloneMakesATenantFromATemplate(t *testing.T) {
	x := require.New(t)
	b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)
	owner := anOwner(t, b.Server, b.Contoso, "erin", loftClient, "")

	v, err := provision(b, "newco", owner.Bytes(), "")
	x.NoError(err)
	x.Equal("newco", v.GetTenant().GetAlias())
	x.Empty(v.GetInvitation(), "an owner who brought an account was invited too")
	x.Nil(v.GetInvitationExpired())

	made, ok := leftIn(t, b.Server, "newco")
	x.True(ok)
	x.Equal("New Co", made.tenant.GetName())
	x.False(made.tenant.GetConfig().GetPassword())
	x.Equal(app.TenantEnrol_TENANT_ENROL_INVITED, made.tenant.GetConfig().GetEnrol())
	x.NotContains(made.tenant.GetLabels(), app.LabelDeclared)

	x.Equal("Erin", made.admin.GetName())
	x.Len(made.emails, 1)
	x.Equal("erin@owner.example", made.emails[0].GetAddress())
	x.NotNil(made.emails[0].GetDateVerified(), "the owner's address was written unproved")
	x.Len(made.identities, 1)
	x.Equal("google", made.identities[0].GetProvider())
	x.Equal("g-erin", made.identities[0].GetSubject())

	x.Len(made.hosts, 1)
	x.Equal("newco.loft.example", made.hosts[0].GetName())
	x.Nil(made.hosts[0].GetDateProved(), "a name the deployment writes is written unproved")
	x.NotContains(made.hosts[0].GetLabels(), app.LabelDeclared)

	x.Len(made.conns, 1)
	x.Equal("google", made.conns[0].GetName())
	x.Equal("env:GOOGLE_CLIENT_SECRET", made.conns[0].GetSecretRef())
	x.NotContains(made.conns[0].GetLabels(), app.LabelDeclared)

	t.Run("and asked again, it is AlreadyExists and not a second tenant", func(t *testing.T) {
		_, err := provision(b, "newco", owner.Bytes(), "")
		require.Equal(t, codes.AlreadyExists, status.Code(err), "%v", err)
	})
}

// TestTheTrailNamesTheKeyOnEveryRowOfAProvision: every row a provision
// writes -- the tenant's, written with the key's own frame, and each the
// deployment writes for it with the frame set aside -- names the key, and the
// action is `Provision`.
func TestTheTrailNamesTheKeyOnEveryRowOfAProvision(t *testing.T) {
	x := require.New(t)
	b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)
	ctx := t.Context()
	owner := anOwner(t, b.Server, b.Contoso, "erin", loftClient, "")

	ks, err := b.Control.Ungated.ApiKey().List(ctx, app.ApiKeyListRequest_builder{
		Filters: []*app.ApiKeyFilter{app.ApiKeyFilter_builder{Holder: app.HolderRef_builder{Id: b.Service.Bytes()}.Build()}.Build()},
	}.Build())
	x.NoError(err)
	x.Len(ks.GetItems(), 1)
	key := ks.GetItems()[0].GetId()

	_, err = provision(b, "newco", owner.Bytes(), "")
	x.NoError(err)

	rows, err := b.Ungated.Audit().List(ctx, app.AuditListRequest_builder{}.Build())
	x.NoError(err)
	n := 0
	kinds := map[pdid.Domain]bool{}
	for _, v := range rows.GetItems() {
		if v.GetAction() != app.TenantService_Provision_FullMethodName {
			continue
		}
		n++
		x.Equal(key, v.GetActorId(), "a row of the provision named somebody else: %s", pdid.Domain(v.GetDomain()))
		kinds[pdid.Domain(v.GetDomain())] = true
	}
	for _, d := range []pdid.Domain{pd.TenantDomain, pd.HolderDomain, pd.RoleDomain, pd.BindingDomain, pd.ConnectionDomain, pd.HostDomain, pd.EmailDomain, pd.IdentityDomain} {
		x.True(kinds[d], "no row of domain %d on the trail of the provision", d)
	}
	x.NotZero(n)
}

// TestProvisionIsTheDeploymentsAlone: a tenant's administrator, whose role
// names every verb of roster's, is refused; so is a key that lists it, narrowed
// to that administrator by a nomination; so is a key that lists `Add` and not
// `Provision`; and on the control plane it is refused as a close is.
func TestProvisionIsTheDeploymentsAlone(t *testing.T) {
	t.Run("a tenant's administrator", func(t *testing.T) {
		x := require.New(t)
		b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)

		_, err := b.Walled.Tenant().Provision(administering(t, b), app.TenantProvisionRequest_builder{Template: "loft", Alias: "newco"}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "the deployment's")
		_, ok := leftIn(t, b.Server, "newco")
		x.False(ok)
	})
	t.Run("a key that lists only Add", func(t *testing.T) {
		x := require.New(t)
		b := provisioning(t, nil, app.TenantService_Add_FullMethodName)

		_, err := provision(b, "newco", nil, "")
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		_, ok := leftIn(t, b.Server, "newco")
		x.False(ok)
	})
	t.Run("a narrowed key, answered as an administrator", func(t *testing.T) {
		x := require.New(t)
		b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)
		f, _ := frame.From(administering(t, b))
		admin := mustId(t, f.Actor.Bytes())
		nominates(t, b.Server, b.Contoso, b.Service, admin)

		_, err := app.NewTenantServiceClient(b.Conn).Provision(arrivedAt(t.Context(), b.Token, front.AtTenant("contoso")),
			app.TenantProvisionRequest_builder{Template: "loft", Alias: "newco"}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "the deployment's", "refused before it was asked whose it is")
		_, ok := leftIn(t, b.Server, "newco")
		x.False(ok)
	})
	t.Run("on the control plane", func(t *testing.T) {
		x := require.New(t)
		b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)

		_, err := b.Control.Ungated.Tenant().Provision(t.Context(), app.TenantProvisionRequest_builder{Template: "loft", Alias: "newco"}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	})
}

// administering is a call as contoso's administrator, holding `/roster.*/*`
// across the tenant.
func administering(t *testing.T, b *keyedBuilt) context.Context {
	t.Helper()

	return asAdministratorOf(t, b.Server, b.Contoso)
}

// TestAProvisionRefusedAnywhereLeavesNothing: an alias that is taken, a name
// that is another tenant's, and an owner's account that cannot be written,
// each refuse the whole of it, and nothing of the tenant is there.
func TestAProvisionRefusedAnywhereLeavesNothing(t *testing.T) {
	t.Run("a taken alias", func(t *testing.T) {
		x := require.New(t)
		b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)

		_, err := provision(b, "contoso", nil, "")
		x.Equal(codes.AlreadyExists, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "@contoso")
	})
	t.Run("a taken name", func(t *testing.T) {
		x := require.New(t)
		b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)
		_, err := b.Ungated.Host().Add(t.Context(), app.HostAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Name: "newco.loft.example",
		}.Build())
		x.NoError(err)

		_, err = provision(b, "newco", nil, "")
		x.Equal(codes.AlreadyExists, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "newco.loft.example")
		_, ok := leftIn(t, b.Server, "newco")
		x.False(ok, "a refused provision left its tenant")
	})
}

// TestAnOwnerWhoCannotBeTheFirstAdministratorIsRefused: each refusal of the
// owner, read before anything is written.
func TestAnOwnerWhoCannotBeTheFirstAdministratorIsRefused(t *testing.T) {
	x := require.New(t)
	b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)
	ctx := t.Context()

	nobody, err := pdid.From(b.Contoso.Bytes())
	x.NoError(err)

	suspended := anOwner(t, b.Server, b.Contoso, "suspended", loftClient, "")
	_, err = b.Ungated.Holder().Disable(ctx, app.HolderDisableRequest_builder{Ref: app.HolderRef_builder{Id: suspended.Bytes()}.Build()}.Build())
	x.NoError(err)

	erased := anOwner(t, b.Server, b.Contoso, "erased", loftClient, "")
	_, err = b.Ungated.Holder().Erase(ctx, app.HolderRef_builder{Id: erased.Bytes()}.Build())
	x.NoError(err)

	closedAt := add(t, ctx, b.Server, "closed")
	closed := anOwner(t, b.Server, closedAt, "closed", loftClient, "")
	_, err = b.Ungated.Tenant().Close(ctx, app.TenantCloseRequest_builder{Ref: app.TenantRef_builder{Id: closedAt.Bytes()}.Build()}.Build())
	x.NoError(err)

	anApp := anOwner(t, b.Server, b.Contoso, "an-app", loftClient, "")
	h, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Id: anApp.Bytes()}.Build(), Select: app.HolderSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	_, err = b.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
		Ref: app.HolderRef_builder{Id: anApp.Bytes()}.Build(), Labels: map[string]string{app.LabelApp: "an-app"},
		DateUpdated: h.GetDateUpdated(),
	}.Build())
	x.NoError(err)

	for _, v := range []struct {
		name  string
		owner []byte
		code  codes.Code
		says  string
	}{
		{"no identifier", []byte{1, 2, 3}, codes.InvalidArgument, "owner"},
		{"a tenant's identifier", nobody.Bytes(), codes.InvalidArgument, "not the identifier of a holder"},
		{"suspended", suspended.Bytes(), codes.FailedPrecondition, "suspended"},
		{"erased", erased.Bytes(), codes.InvalidArgument, "erased"},
		{"of a closed tenant", closed.Bytes(), codes.FailedPrecondition, "closed"},
		{"an app's holder", anApp.Bytes(), codes.FailedPrecondition, "an app's holder"},
	} {
		t.Run(v.name, func(t *testing.T) {
			_, err := provision(b, "newco", v.owner, "")
			require.Equal(t, v.code, status.Code(err), "%v", err)
			require.Contains(t, status.Convert(err).Message(), v.says)
			_, ok := leftIn(t, b.Server, "newco")
			require.False(t, ok)
		})
	}
}

// TestAnOwnersAccountGoesWithThemOnlyWhereItIsOneAtTheTemplatesProvider: an
// account at another client of the same issuer is copied where the claim is
// `oid`, which is the person whichever client asks, and not where it is `sub`;
// and an owner left with no account is invited instead.
func TestAnOwnersAccountGoesWithThemOnlyWhereItIsOneAtTheTemplatesProvider(t *testing.T) {
	t.Run("sub, at another client", func(t *testing.T) {
		x := require.New(t)
		b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)
		owner := anOwner(t, b.Server, b.Contoso, "erin", "another-client", "")

		v, err := provision(b, "newco", owner.Bytes(), "")
		x.NoError(err)
		x.NotEmpty(v.GetInvitation(), "an owner with no account to bring was not invited")
		made, ok := leftIn(t, b.Server, "newco")
		x.True(ok)
		x.Empty(made.identities, "an account at another client went with them under `sub`")
	})
	t.Run("oid, at another client", func(t *testing.T) {
		x := require.New(t)
		b := provisioning(t, func(c *cmd.Config) {
			tm := c.Tenant.Templates["loft"]
			tm.Connections[0].Issuer = "https://login.microsoftonline.com/common/v2.0"
			tm.Connections[0].SubjectClaim = "oid"
			c.Tenant.Templates["loft"] = tm
		}, app.TenantService_Provision_FullMethodName)
		ctx := t.Context()
		at := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()
		_, err := b.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
			Tenant: at, Name: "entra", Issuer: "https://login.microsoftonline.com/common/v2.0/", ClientId: "theirs", SubjectClaim: "oid",
		}.Build())
		x.NoError(err)
		v, err := b.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: "erin"}.Build())
		x.NoError(err)
		mustIdentity(t, ctx, b.Server, mustId(t, v.GetId()), "entra", "5f0c8a1e-7b2d-4c3e-9a1f-2b3c4d5e6f70")

		res, err := provision(b, "newco", v.GetId(), "")
		x.NoError(err)
		x.Empty(res.GetInvitation(), "an owner whose account went with them was invited too")
		made, _ := leftIn(t, b.Server, "newco")
		x.Len(made.identities, 1)
		x.Equal("google", made.identities[0].GetProvider())
		x.Equal("5f0c8a1e-7b2d-4c3e-9a1f-2b3c4d5e6f70", made.identities[0].GetSubject())
		x.Empty(made.emails, "an owner who proved no address was given one")
	})
}

// TestAnOwnerWithNoAccountToBringIsInvitedAsTheAdministrator: an owner whose
// accounts are at no provider of the template's -- here, at none at all -- is
// answered an invitation for the tenant's `admin`, written in the provision's
// one write, good for seven days; the tenant's own front door spends it, and
// it signs them in as `@newco/admin`, while a front door of another tenant's
// is answered as for no token. A provision refused after it leaves no
// invitation behind.
func TestAnOwnerWithNoAccountToBringIsInvitedAsTheAdministrator(t *testing.T) {
	x := require.New(t)
	b := provisioning(t, nil, app.TenantService_Provision_FullMethodName, redeem)
	ctx := t.Context()

	at := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()
	h, err := b.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: "dinesh", Name: "Dinesh"}.Build())
	x.NoError(err)

	before := time.Now()
	v, err := provision(b, "newco", h.GetId(), "")
	x.NoError(err)
	x.NotEmpty(v.GetInvitation())
	x.WithinDuration(before.Add(vouch.InviteFor), v.GetInvitationExpired().AsTime(), time.Minute)

	made, ok := leftIn(t, b.Server, "newco")
	x.True(ok)
	x.Equal("Dinesh", made.admin.GetName())
	x.Empty(made.identities)
	newco := mustId(t, made.tenant.GetId())

	// The front doors, as `Host.Add` nominates them where a process has one:
	// this one has none, so they are written here, one in each tenant.
	answersAt(t, b.Server, b.Contoso, "contoso.example")
	for _, in := range []pdid.Id{newco, b.Contoso} {
		front := addHolder(t, ctx, b.Server, in, "front")
		nominates(t, b.Server, in, b.Service, front)
		permits(t, ctx, b, in, front, "fronts", redeem)
	}
	spend := func(name string) (*app.VouchDelegateResponse, error) {
		return app.NewVouchServiceClient(b.Conn).Redeem(arrivedAt(ctx, b.Token, name), app.VouchRedeemRequest_builder{
			Token: v.GetInvitation(), Methods: []string{getMe},
		}.Build())
	}

	res, err := spend("contoso.example")
	x.NoError(err)
	x.False(res.GetVerified().GetOk(), "another tenant's front door spent the invitation")
	x.Empty(res.GetToken())

	res, err = spend("newco.loft.example")
	x.NoError(err)
	x.True(res.GetVerified().GetOk())
	x.Equal(made.admin.GetId(), res.GetVerified().GetHolder(), "the invitation signed in somebody other than @newco/admin")

	// On the trail as every row of the provision is: naming the key.
	ks, err := b.Control.Ungated.ApiKey().List(ctx, app.ApiKeyListRequest_builder{
		Filters: []*app.ApiKeyFilter{app.ApiKeyFilter_builder{Holder: app.HolderRef_builder{Id: b.Service.Bytes()}.Build()}.Build()},
	}.Build())
	x.NoError(err)
	x.Len(ks.GetItems(), 1)
	rows, err := b.Ungated.Audit().List(ctx, app.AuditListRequest_builder{}.Build())
	x.NoError(err)
	linked := false
	for _, r := range rows.GetItems() {
		if r.GetAction() == app.TenantService_Provision_FullMethodName && pdid.Domain(r.GetDomain()) == pd.LinkDomain {
			linked = true
			x.Equal(ks.GetItems()[0].GetId(), r.GetActorId(), "the invitation's row named somebody other than the key")
		}
	}
	x.True(linked, "the invitation is not on the trail of the provision")

	t.Run("and a provision refused leaves none", func(t *testing.T) {
		n, err := b.Ent.Link.Query().Where(entlink.DateErasedIsNil()).Count(ctx)
		require.NoError(t, err)
		_, err = provision(b, "newco", h.GetId(), "")
		require.Equal(t, codes.AlreadyExists, status.Code(err), "%v", err)
		m, err := b.Ent.Link.Query().Where(entlink.DateErasedIsNil()).Count(ctx)
		require.NoError(t, err)
		require.Equal(t, n, m, "a provision refused wrote an invitation")
	})
}

// TestATenantProvisionedWithNoOwnerHasAnAdministratorWithNoWayIn: no owner is
// a tenant as `Add` makes it, with the template's rows, and an `admin` nobody
// can sign in as until somebody writes them a way in.
func TestATenantProvisionedWithNoOwnerHasAnAdministratorWithNoWayIn(t *testing.T) {
	x := require.New(t)
	b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)

	v, err := provision(b, "newco", nil, "")
	x.NoError(err)
	x.Empty(v.GetInvitation(), "nobody was named, and somebody was invited")
	made, ok := leftIn(t, b.Server, "newco")
	x.True(ok)
	x.Empty(made.emails)
	x.Empty(made.identities)
	x.Empty(made.admin.GetName())
	x.Len(made.conns, 1)

	_, err = provision(b, "other", nil, "somebody@owner.example")
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
}

// TestTheOwnersAddressIsTheOneTheyProvedFirstOrTheOneNamed: with none named,
// the address they proved first; one named that they proved; one that is not
// theirs; and one of theirs nobody proved.
func TestTheOwnersAddressIsTheOneTheyProvedFirstOrTheOneNamed(t *testing.T) {
	x := require.New(t)
	b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)
	ctx := t.Context()
	owner := anOwner(t, b.Server, b.Contoso, "erin", loftClient, "")

	// A second proved address, proved after the first.
	e, err := b.Ungated.Email().Add(ctx, app.EmailAddRequest_builder{
		Holder: app.HolderRef_builder{Id: owner.Bytes()}.Build(), Address: "erin.later@owner.example",
	}.Build())
	x.NoError(err)
	_, err = b.Ungated.Email().Patch(ctx, app.EmailPatchRequest_builder{
		Ref: app.EmailRef_builder{Id: e.GetId()}.Build(), DateVerified: timestamppb.Now(), DateUpdated: e.GetDateUpdated(),
	}.Build())
	x.NoError(err)

	for _, v := range []struct {
		alias   string
		address string
		code    codes.Code
		want    string
	}{
		{"first", "", codes.OK, "erin@owner.example"},
		{"named", "erin.later@owner.example", codes.OK, "erin.later@owner.example"},
		{"not-theirs", "frank@owner.example", codes.InvalidArgument, "not the owner's"},
		{"unproved", "erin.other@owner.example", codes.InvalidArgument, "nobody proved it"},
	} {
		t.Run(v.alias, func(t *testing.T) {
			_, err := provision(b, v.alias, owner.Bytes(), v.address)
			require.Equal(t, v.code, status.Code(err), "%v", err)
			made, ok := leftIn(t, b.Server, v.alias)
			if v.code != codes.OK {
				require.Contains(t, status.Convert(err).Message(), v.want)
				require.False(t, ok)
				return
			}
			require.Len(t, made.emails, 1)
			require.Equal(t, v.want, made.emails[0].GetAddress())
		})
	}
}

// TestATemplateNobodyDeclaredIsRefusedOnTemplate: a deployment that declares
// none, and a name it does not declare, are `InvalidArgument` on `template`.
func TestATemplateNobodyDeclaredIsRefusedOnTemplate(t *testing.T) {
	x := require.New(t)
	b := keyFor(t, app.TenantService_Provision_FullMethodName)

	_, err := provision(b, "newco", nil, "")
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	x.Contains(status.Convert(err).Message(), "template")
}

// TestATemplateThatInstallsAnAppIsRefusedWhereNothingInstallsOne: the slot
// `cli` fills is empty in a server built here, as in the Wasm build and
// `embedded`, and a template that names an app is `Unimplemented`, with
// nothing left.
func TestATemplateThatInstallsAnAppIsRefusedWhereNothingInstallsOne(t *testing.T) {
	x := require.New(t)
	b := provisioning(t, func(c *cmd.Config) {
		tm := c.Tenant.Templates["loft"]
		tm.Apps = []string{"loft"}
		c.Tenant.Templates["loft"] = tm
	}, app.TenantService_Provision_FullMethodName)

	_, err := provision(b, "newco", nil, "")
	x.Equal(codes.Unimplemented, status.Code(err), "%v", err)
	_, ok := leftIn(t, b.Server, "newco")
	x.False(ok)
}

// TestATemplateChangedLaterChangesNoTenantMadeBefore: a tenant made from a
// template, and the same deployment started again with the template changed,
// keeps what it was made with; and its administrator changes what came of
// it, which no declared-row rule stops.
func TestATemplateChangedLaterChangesNoTenantMadeBefore(t *testing.T) {
	x := require.New(t)
	b := provisioning(t, nil, app.TenantService_Provision_FullMethodName)
	ctx := t.Context()

	_, err := provision(b, "newco", nil, "")
	x.NoError(err)

	c := b.Config
	tm := loftTemplate()
	tm.Connections[0].ClientId = "a-new-client"
	tm.Hosts = []string{"{alias}.elsewhere.example"}
	c.Tenant.Templates = map[string]cmd.TenantTemplate{"loft": tm}
	again, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { again.Close() })

	made, _ := leftIn(t, again, "newco")
	x.Equal(loftClient, made.conns[0].GetClientId())
	x.Equal("newco.loft.example", made.hosts[0].GetName())

	tenant := mustId(t, made.tenant.GetId())
	as := asAdministratorOf(t, again, tenant)
	_, err = again.Walled.Connection().Update(as, app.ConnectionUpdateRequest_builder{
		Ref:         app.ConnectionRef_builder{Id: made.conns[0].GetId()}.Build(),
		DateUpdated: made.conns[0].GetDateUpdated(),
		Desc:        z.Ptr("ours now"),
	}.Build())
	x.NoError(err, "the tenant's administrator could not change a connection the template wrote")
	_, err = again.Walled.Tenant().Update(as, app.TenantUpdateRequest_builder{
		Ref:         app.TenantRef_builder{Id: made.tenant.GetId()}.Build(),
		DateUpdated: made.tenant.GetDateUpdated(),
		Config:      app.TenantConfig_builder{Password: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err, "the tenant's administrator could not change a setting the template wrote")
}

// asAdministratorOf is a call as `@<tenant>/admin`, who holds `/roster.*/*`
// across it, through the walled stack.
func asAdministratorOf(t *testing.T, s *cmd.Server, tenant pdid.Id) context.Context {
	t.Helper()

	v, err := s.Ungated.Holder().Get(t.Context(), app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{
			Tenant: app.TenantRef_builder{Id: tenant.Bytes()}.Build(), Alias: z.Ptr(core.Administers),
		}.Build()}.Build(),
	}.Build())
	require.NoError(t, err)

	return frame.Into(t.Context(), frame.New(mustId(t, v.GetId()), tenant, frame.Whole()).WithScope(frame.Only(tenant)))
}

// TestAHookNamedForProvisionIsAskedOnceAboutTheTenantWithTheCaller: a hook
// whose writes name `Provision` is asked about the tenant's row, once, with
// the key as the caller and `Provision`'s request as the request; the rows
// the template writes into the tenant are the deployment's own work and are
// not asked about. Its refusal leaves nothing.
func TestAHookNamedForProvisionIsAskedOnceAboutTheTenantWithTheCaller(t *testing.T) {
	for _, refuses := range []bool{false, true} {
		name := "let through"
		if refuses {
			name = "refused"
		}
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			var asked []admission.Call
			b := provisioning(t, func(c *cmd.Config) {
				c.Admission = cmd.Admission{
					Writes: []string{app.TenantService_Provision_FullMethodName},
					Policy: admission.Func(func(_ context.Context, c admission.Call) error {
						asked = append(asked, c)
						if refuses {
							return status.Error(codes.ResourceExhausted, "one tenant a customer")
						}
						return nil
					}),
				}
			}, app.TenantService_Provision_FullMethodName)
			owner := anOwner(t, b.Server, b.Contoso, "erin", loftClient, "")

			_, err := provision(b, "newco", owner.Bytes(), "")
			x.Len(asked, 1, "the hook was asked about something other than the tenant's row")
			x.Equal("roster.Tenant", asked[0].Entity)
			x.Equal(app.TenantService_Provision_FullMethodName, asked[0].Method)
			x.Equal(pd.ApiKeyDomain, asked[0].Frame.Actor.Domain(), "the hook was not told the key was the caller")
			req, ok := asked[0].Request.(*app.TenantProvisionRequest)
			x.True(ok, "the hook was told a request other than Provision's: %T", asked[0].Request)
			x.Equal("loft", req.GetTemplate())

			_, made := leftIn(t, b.Server, "newco")
			if !refuses {
				x.NoError(err)
				x.True(made)
				return
			}
			x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
			x.False(made, "a provision the hook refused left its tenant")
		})
	}
}

// TestATemplateThatCannotBeMeantIsRefusedAtStart: each refusal of
// `tenant.templates` and `apps`, naming the key, before anything is opened.
func TestATemplateThatCannotBeMeantIsRefusedAtStart(t *testing.T) {
	with := func(f func(*cmd.TenantTemplate)) map[string]cmd.TenantTemplate {
		v := loftTemplate()
		v.Connections = append([]cmd.ConnectionKeys(nil), v.Connections...)
		f(&v)
		return map[string]cmd.TenantTemplate{"loft": v}
	}
	for _, v := range []struct {
		name      string
		apps      []string
		templates map[string]cmd.TenantTemplate
		says      string
	}{
		{"a host with no alias", nil, with(func(v *cmd.TenantTemplate) { v.Hosts = []string{"loft.example"} }), "tenant.templates.loft.hosts[0]"},
		{"a host with two", nil, with(func(v *cmd.TenantTemplate) { v.Hosts = []string{"{alias}.{alias}.example"} }), "tenant.templates.loft.hosts[0]"},
		{"no host name", nil, with(func(v *cmd.TenantTemplate) { v.Hosts = []string{"{alias} loft"} }), "tenant.templates.loft.hosts[0]"},
		{"two hosts alike", nil, with(func(v *cmd.TenantTemplate) { v.Hosts = []string{"{alias}.a.example", "{alias}.a.example"} }), "tenant.templates.loft.hosts[1]"},
		{"a connection's name", nil, with(func(v *cmd.TenantTemplate) { v.Connections[0].Name = "Google" }), "tenant.templates.loft.connections[0].name"},
		{"a connection's issuer", nil, with(func(v *cmd.TenantTemplate) { v.Connections[0].Issuer = "not a url" }), "tenant.templates.loft.connections[0].issuer"},
		{"a connection's client", nil, with(func(v *cmd.TenantTemplate) { v.Connections[0].ClientId = "" }), "tenant.templates.loft.connections[0].client_id"},
		{"a connection's claim", nil, with(func(v *cmd.TenantTemplate) { v.Connections[0].SubjectClaim = "email" }), "tenant.templates.loft.connections[0].subject_claim"},
		{"a connection's secret", nil, with(func(v *cmd.TenantTemplate) { v.Connections[0].SecretRef = "hunter2" }), "tenant.templates.loft.connections[0].secret_ref"},
		{"two connections of one name", nil, with(func(v *cmd.TenantTemplate) { v.Connections = append(v.Connections, v.Connections[0]) }), "tenant.templates.loft.connections[1].name"},
		{"a setting", nil, with(func(v *cmd.TenantTemplate) { v.Config = &cmd.Settings{Enrol: z.Ptr("everybody")} }), "tenant.templates.loft.config.enrol"},
		{"a front door", nil, with(func(v *cmd.TenantTemplate) { v.Config = &cmd.Settings{FrontDoor: z.Ptr("https://x.example/login")} }), "tenant.templates.loft.config.front_door"},
		{"a template called no alias", nil, map[string]cmd.TenantTemplate{"Loft": loftTemplate()}, "tenant.templates.Loft"},
		{"two apps alike", []string{"/etc/loft.yaml", "/etc/loft.yaml"}, nil, "apps[1]"},
	} {
		t.Run(v.name, func(t *testing.T) {
			c := cmd.Config{Apps: v.apps}
			c.Tenant.Templates = v.templates
			err := c.Meant()
			require.Error(t, err)
			require.Contains(t, err.Error(), v.says+":")
		})
	}

	t.Run("and one that can is taken", func(t *testing.T) {
		c := cmd.Config{}
		c.Tenant.Templates = map[string]cmd.TenantTemplate{"loft": loftTemplate()}
		require.NoError(t, c.Meant())
	})
}
