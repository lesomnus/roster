package cmd_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"
	"github.com/lesomnus/xli/cfg"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/scim"
	"github.com/lesomnus/roster/server/bare"
)

// TestADirectorysKeyIsMintedForOneTenantAndOneConnection: `roster scim
// provision` marks the connection the tenant's directory provisions through,
// makes the directory's holder with a role holding what it calls but the
// writes that change a group (`scim.Bound()`), and mints a tenant key listing
// all of it (`scim.Methods`) -- replaced on every run, so a second run is a
// rotation.
// A connection a file declares is the file's to mark.
func TestADirectorysKeyIsMintedForOneTenantAndOneConnection(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()

	c := seedbed(t)
	out, err := initRun(t, c)
	x.NoError(err, "init: %s", out)

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	acme, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "acme"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: acme.GetId()}.Build()
	for _, v := range []*app.ConnectionAddRequest{
		app.ConnectionAddRequest_builder{
			Tenant: at, Name: "entra", Issuer: "https://login.microsoftonline.com/acme/v2.0", ClientId: "the-app",
			SubjectClaim: "oid",
		}.Build(),
		app.ConnectionAddRequest_builder{
			Tenant: at, Name: "okta", Issuer: "https://acme.okta.example", ClientId: "the-app",
			Labels: map[string]string{cmd.Declared: "resources.yaml"},
		}.Build(),
	} {
		_, err = s.Ungated.Connection().Add(ctx, v)
		x.NoError(err)
	}
	x.NoError(s.Close())

	provision := func(connection string) string {
		t.Helper()

		return strings.TrimSpace(stdoutOf(t, cli.NewCmdScim(cfg.New(cmd.Name, &c), &c), "provision", "--tenant", "acme", "--connection", connection))
	}
	keysOf := func(s *cmd.Server) []*app.ApiKey {
		t.Helper()
		h, err := s.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Alias: proto.String(cli.ScimHolder), Tenant: at}.Build()}.Build(),
		}.Build())
		x.NoError(err)
		vs, err := s.Ungated.ApiKey().List(ctx, app.ApiKeyListRequest_builder{
			Filters: []*app.ApiKeyFilter{app.ApiKeyFilter_builder{Holder: app.HolderRef_builder{Id: h.GetId()}.Build()}.Build()},
		}.Build())
		x.NoError(err)

		return vs.GetItems()
	}

	first := provision("entra")
	x.True(strings.HasPrefix(first, "rt_"), "expected a tenant key")

	s, err = cmd.Build(ctx, c)
	x.NoError(err)
	conn, err := s.Ungated.Connection().Get(ctx, app.ConnectionGetRequest_builder{
		Ref:    app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{Tenant: at, Name: proto.String("entra")}.Build()}.Build(),
		Select: app.ConnectionSelect_builder{All: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.True(conn.GetProvisions())

	role, err := s.Ungated.Role().Get(ctx, app.RoleGetRequest_builder{
		Ref:    app.RoleRef_builder{Slug: app.RoleRefBySlug_builder{Alias: proto.String(cli.ScimHolder), Tenant: at}.Build()}.Build(),
		Select: app.RoleSelect_builder{All: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.ElementsMatch(scim.Bound(), role.GetMethods())
	directoryReads := app.ProfileProviderService_ReadDirectory_FullMethodName
	directoryWrites := app.ProfileProviderService_WriteDirectory_FullMethodName
	x.Contains(role.GetMethods(), directoryReads)
	x.Contains(role.GetMethods(), directoryWrites)
	for _, m := range []string{
		app.HolderService_Update_FullMethodName,
		app.IdentityService_Add_FullMethodName, app.EmailService_Add_FullMethodName,
		app.EmailService_Attest_FullMethodName, app.HolderService_Add_FullMethodName, app.HolderService_Erase_FullMethodName,
		app.GroupService_Erase_FullMethodName,
		// What changes a group is held in each group the directory makes, and
		// bound it would reach every group of the tenant.
		app.GroupMembershipService_Add_FullMethodName, app.GroupMembershipService_Erase_FullMethodName,
		app.GroupService_Update_FullMethodName,
	} {
		x.False(slices.Contains(role.GetMethods(), m), "the directory's role holds %s", m)
	}

	was := keysOf(s)
	x.Len(was, 1)
	x.ElementsMatch(scim.Methods, was[0].GetMethods())
	x.NotContains(was[0].GetMethods(), app.HolderService_Update_FullMethodName)
	x.Contains(was[0].GetMethods(), directoryReads)
	x.Contains(was[0].GetMethods(), directoryWrites)

	// Recreate the directory role an installation had before SCIM
	// observations were stored separately from the local profile.
	oldMethods := slices.DeleteFunc(slices.Clone(role.GetMethods()), func(m string) bool {
		return m == directoryReads || m == directoryWrites
	})
	_, err = s.Ungated.Role().Patch(ctx, app.RolePatchRequest_builder{
		Ref: role.Ref(), DateUpdated: role.GetDateUpdated(),
		Methods: append(oldMethods, app.HolderService_Update_FullMethodName),
	}.Build())
	x.NoError(err)
	methodsOf := func(s *cmd.Server) []string {
		t.Helper()
		v, err := s.Ungated.Role().Get(ctx, app.RoleGetRequest_builder{
			Ref: role.Ref(), Select: app.RoleSelect_builder{Methods: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)
		return v.GetMethods()
	}
	legacy := methodsOf(s)
	x.Contains(legacy, app.HolderService_Update_FullMethodName)
	x.NotContains(legacy, directoryReads)
	x.NotContains(legacy, directoryWrites)
	x.NoError(s.Close())

	second := provision("entra")
	x.True(first != second, "the directory key was not rotated")

	s, err = cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	now := keysOf(s)
	x.Len(now, 1, "a second run added a key rather than replacing it")
	x.NotEqual(was[0].GetId(), now[0].GetId())
	x.ElementsMatch(scim.Methods, now[0].GetMethods())
	updated := methodsOf(s)
	x.ElementsMatch(scim.Bound(), updated)
	x.NotContains(updated, app.HolderService_Update_FullMethodName)

	err = cli.NewCmdScim(cfg.New(cmd.Name, &c), &c).Run(ctx, []string{"provision", "--tenant", "acme", "--connection", "okta"})
	x.ErrorContains(err, "declares")
}

// TestAnEndpointWithNoControlPlaneIsRefused: a directory signs in with a
// tenant key, and a deployment with no control plane reads none -- its
// callers are believed by name. So `scim:` without `control:` is a start-up
// failure, not an endpoint that answers whoever writes a name down.
func TestAnEndpointWithNoControlPlaneIsRefused(t *testing.T) {
	drv, dsn := pdtest.DB(t)
	_, err := cmd.Build(context.Background(), cmd.Config{
		Db:    config.DbConfig{Driver: drv, Dsn: dsn},
		Watch: config.WatchConfig{Broker: config.BrokerMemory},
		Scim:  cmd.ScimConfig{Addr: "127.0.0.1:0"},
	})
	require.ErrorContains(t, err, "scim:")
}

// TestProvisionAfterTheDirectorysHolderWasErased: once the directory's holder
// is erased, `roster scim provision` goes on as it does the first time -- a
// holder under the name the erase freed, the role, a binding, a key.
//
// It refused, for good: *the tenant's role "scim" is bound to others*. That was
// not so. An erase leaves a binding hanging, on purpose (#279), and the count
// of who else the role is bound to counted the erased holder's.
func TestProvisionAfterTheDirectorysHolderWasErased(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()

	c := seedbed(t)
	out, err := initRun(t, c)
	x.NoError(err, "init: %s", out)

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	acme, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "acme"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: acme.GetId()}.Build()
	_, err = s.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
		Tenant: at, Name: "entra", Issuer: "https://login.microsoftonline.com/acme/v2.0", ClientId: "the-app",
		SubjectClaim: "oid",
	}.Build())
	x.NoError(err)
	x.NoError(s.Close())

	// The key it prints is the test's to throw away, and its error to read.
	provision := func() error {
		var err error
		captured(t, func() error {
			err = cli.NewCmdScim(cfg.New(cmd.Name, &c), &c).Run(ctx, []string{"provision", "--tenant", "acme", "--connection", "entra"})

			return nil
		})

		return err
	}
	directorys := func(s *cmd.Server) *app.Holder {
		t.Helper()
		h, err := s.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Alias: proto.String(cli.ScimHolder), Tenant: at}.Build()}.Build(),
		}.Build())
		x.NoError(err)

		return h
	}

	x.NoError(provision())

	s, err = cmd.Build(ctx, c)
	x.NoError(err)
	was := directorys(s)
	_, err = s.Ungated.Holder().Erase(ctx, app.HolderRef_builder{Id: was.GetId()}.Build())
	x.NoError(err)
	x.NoError(s.Close())

	x.NoError(provision(), "the role's binding to the erased holder was counted as somebody else's")

	s, err = cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	now := directorys(s)
	x.NotEqual(was.GetId(), now.GetId(), "a new holder, under the name the erase freed")
	ks, err := s.Ungated.ApiKey().List(ctx, app.ApiKeyListRequest_builder{
		Filters: []*app.ApiKeyFilter{app.ApiKeyFilter_builder{Holder: app.HolderRef_builder{Id: now.GetId()}.Build()}.Build()},
	}.Build())
	x.NoError(err)
	x.Len(ks.GetItems(), 1)
	bs, err := s.Ungated.Binding().List(ctx, app.BindingListRequest_builder{
		Filters: []*app.BindingFilter{app.BindingFilter_builder{Holder: app.HolderRef_builder{Id: now.GetId()}.Build()}.Build()},
	}.Build())
	x.NoError(err)
	x.Len(bs.GetItems(), 1, "bound the directory's role")
}

// TestTheMarkProvisionWroteComesOffByConnectionUpdate: the mark `roster scim
// provision` puts on a connection comes off with `roster connection update`,
// `provisions: false` under the version read, which is what the manual tells
// an operator turning a tenant's directory off. The manual said how the mark
// comes off a connection a file declares, and nothing of this one.
func TestTheMarkProvisionWroteComesOffByConnectionUpdate(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()

	c := seedbed(t)
	out, err := initRun(t, c)
	x.NoError(err, "init: %s", out)
	c.Client.As = "admin"

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	acme, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "acme"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: acme.GetId()}.Build()
	_, err = s.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
		Tenant: at, Name: "entra", Issuer: "https://login.microsoftonline.com/acme/v2.0", ClientId: "the-app",
		SubjectClaim: "oid",
	}.Build())
	x.NoError(err)
	x.NoError(s.Close())

	stdoutOf(t, cli.NewCmdScim(cfg.New(cmd.Name, &c), &c), "provision", "--tenant", "acme", "--connection", "entra")

	connection := func() *app.Connection {
		t.Helper()
		s, err := cmd.Build(ctx, c)
		x.NoError(err)
		defer s.Close()
		v, err := s.Ungated.Connection().Get(ctx, app.ConnectionGetRequest_builder{
			Ref:    app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{Tenant: at, Name: proto.String("entra")}.Build()}.Build(),
			Select: app.ConnectionSelect_builder{All: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)

		return v
	}
	v := connection()
	x.True(v.GetProvisions())
	id, err := entities(t, &c, "profile-provider", "scim", "@acme")
	x.NoError(err)
	provider, err := pdid.Parse(strings.TrimSpace(id))
	x.NoError(err)
	x.NotEqual(v.GetId(), provider.Bytes(), "the provider and the connection are distinct rows")

	k, err := pdid.From(v.GetId())
	x.NoError(err)

	out, err = entities(t, &c, "connection", "update", k.String(),
		fmt.Sprintf(`{"date_updated":%q,"provisions":false}`, v.GetDateUpdated().AsTime().Format(time.RFC3339Nano)))
	x.NoError(err, out)
	off := connection()
	x.False(off.GetProvisions())
	missing, err := entities(t, &c, "profile-provider", "scim", "@acme")
	x.ErrorContains(err, "no active SCIM profile provider")
	x.Empty(missing)

	out, err = entities(t, &c, "connection", "update", k.String(),
		fmt.Sprintf(`{"date_updated":%q,"provisions":true}`, off.GetDateUpdated().AsTime().Format(time.RFC3339Nano)))
	x.NoError(err, out)
	again, err := entities(t, &c, "profile-provider", "scim", pdid.Id(acme.GetId()).String())
	x.NoError(err)
	x.Equal(id, again, "reactivating the same connection changed its provider UUID")
}

// An operator can rotate the key after upgrading the binary, before the
// first serve has reconciled the deployment's existing connections.
func TestSCIMProvisionRepairsAnOlderDirectory(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	c := seedbed(t)
	out, err := initRun(t, c)
	x.NoError(err, out)
	c.Client.As = "admin"
	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "studio"}.Build())
	x.NoError(err)
	conn, err := s.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
		Tenant: tn.Ref(), Name: "entra", Issuer: "https://issuer.example.com", ClientId: "studio",
	}.Build())
	x.NoError(err)

	// The old installation has a provisioning connection and no system
	// provider. Ordinary definitions, including one with the obvious alias,
	// occupy the first page of the list.
	id := mustId(t, conn.GetId())
	x.NoError(s.Ent.Connection.UpdateOneId(id.Uuid()).SetProvisions(true).Exec(bare.TrustAdmission(ctx)))
	for n := range 20 {
		alias := fmt.Sprintf("existing-%d", n)
		if n == 0 {
			alias = "scim-" + id.String()
		}
		_, err := s.Ungated.ProfileProvider().Add(ctx, app.ProfileProviderAddRequest_builder{
			Tenant: tn.Ref(), Alias: alias, Name: "Existing", Spec: app.ProfileProviderSpec_builder{Kind: "github"}.Build(),
		}.Build())
		x.NoError(err)
	}
	x.NoError(s.Close())

	_, err = entities(t, &c, "profile-provider", "scim", "@studio")
	x.ErrorContains(err, "no active SCIM profile provider")
	stdoutOf(t, cli.NewCmdScim(cfg.New(cmd.Name, &c), &c), "provision", "--tenant", "studio", "--connection", "entra")
	got, err := entities(t, &c, "profile-provider", "scim", "@studio")
	x.NoError(err)
	provider, err := entities(t, &c, "profile-provider", "get", "-o", "json", strings.TrimSpace(got))
	x.NoError(err)
	x.Contains(provider, id.String())
	x.Contains(provider, `"kind": "scim"`)
}
