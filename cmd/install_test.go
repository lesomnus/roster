package cmd_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/z"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
)

// An app the deployment declares, installed in a tenant over the wire (#706):
// `TenantService/Install`. Who may and what it refuses are `server/core`'s
// (`install.go`), and are held here with the slot `cli` fills standing in for
// the install itself, which reads an app's document `cmd` does not; what it
// writes is held in `cli/install_test.go`.

// installAsked is one call of the slot: what the verb handed the install.
type installAsked struct {
	tenant     pdid.Id
	alias, app string
	administer [][]byte
	mends      bool
}

// installsInto fills `s`'s slot with an install that writes nothing and keeps
// what it was asked, answering `out` and `err`.
func installsInto(s *cmd.Server, out core.Installed, err error) func() []installAsked {
	var mu sync.Mutex
	var asked []installAsked
	s.Complete(cmd.Completing{
		Install: func(_ context.Context, _ *cmd.Server, tenant pdid.Id, alias, name string, administer [][]byte, mends bool) (core.Installed, error) {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, installAsked{tenant, alias, name, administer, mends})
			return out, err
		},
	})

	return func() []installAsked {
		mu.Lock()
		defer mu.Unlock()
		return append([]installAsked(nil), asked...)
	}
}

// install is `Install` of `name` into contoso as the key.
func install(b *keyedBuilt, name string, administer ...[]byte) (*app.TenantInstallResponse, error) {
	return app.NewTenantServiceClient(b.Conn).Install(bearing(context.Background(), b.Token), app.TenantInstallRequest_builder{
		Ref: app.TenantRef_builder{Alias: z.Ptr("contoso")}.Build(), App: name, Administer: administer,
	}.Build())
}

// TestInstallIsTheDeploymentsAlone: a tenant's administrator, whose role names
// every verb of roster's, is refused; so is a key that lists it, narrowed to
// that administrator; so is a key that lists `Provision` and not `Install`;
// and on the control plane it is refused as a provision is. None of them
// reaches the install. A key as itself whose list names it does.
func TestInstallIsTheDeploymentsAlone(t *testing.T) {
	t.Run("a key as itself", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{Release: 1}, nil)

		_, err := install(b, "loft")
		x.NoError(err)
		x.Len(asked(), 1)
	})
	t.Run("a tenant's administrator", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{}, nil)

		_, err := b.Walled.Tenant().Install(administering(t, b), app.TenantInstallRequest_builder{
			Ref: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), App: "loft",
		}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "the deployment's")
		x.Empty(asked())
	})
	t.Run("a key that lists only Provision", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, app.TenantService_Provision_FullMethodName)
		asked := installsInto(b.Server, core.Installed{}, nil)

		_, err := install(b, "loft")
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		x.Empty(asked())
	})
	t.Run("a narrowed key, answered as an administrator", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{}, nil)
		f, _ := frame.From(administering(t, b))
		nominates(t, b.Server, b.Contoso, b.Service, mustId(t, f.Actor.Bytes()))

		_, err := app.NewTenantServiceClient(b.Conn).Install(arrivedAt(t.Context(), b.Token, front.AtTenant("contoso")),
			app.TenantInstallRequest_builder{Ref: app.TenantRef_builder{Alias: z.Ptr("contoso")}.Build(), App: "loft"}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "the deployment's")
		x.Empty(asked())
	})
	t.Run("on the control plane", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{}, nil)

		_, err := b.Control.Ungated.Tenant().Install(t.Context(), app.TenantInstallRequest_builder{
			Ref: app.TenantRef_builder{Alias: z.Ptr("k")}.Build(), App: "loft",
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Empty(asked())
	})
}

// TestOnlyAnOperatorOrTheBoxPutsBackWhatATenantTookAway: the install is told
// to put back what a tenant took away of an app -- as the command does -- by a
// command at the box and by an operator at `admin.addr`, and not by a key; and
// what it answers is what the caller is answered.
func TestOnlyAnOperatorOrTheBoxPutsBackWhatATenantTookAway(t *testing.T) {
	t.Run("a key", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{Release: 3, Said: []string{"said"}}, nil)

		v, err := install(b, "loft", b.Who.Bytes())
		x.NoError(err)
		x.EqualValues(3, v.GetRelease())
		x.Equal([]string{"said"}, v.GetSaid())

		got := asked()
		x.Len(got, 1)
		x.False(got[0].mends, "a key put back what a tenant took away")
		x.Equal(b.Contoso, got[0].tenant)
		x.Equal("contoso", got[0].alias)
		x.Equal("loft", got[0].app)
		x.Equal([][]byte{b.Who.Bytes()}, got[0].administer)
	})
	t.Run("the box", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t)
		asked := installsInto(b.Server, core.Installed{Release: 1}, nil)

		_, err := b.Ungated.Tenant().Install(t.Context(), app.TenantInstallRequest_builder{
			Ref: app.TenantRef_builder{Alias: z.Ptr("contoso")}.Build(), App: "loft",
		}.Build())
		x.NoError(err)
		x.Len(asked(), 1)
		x.True(asked()[0].mends)
	})
	t.Run("an operator at the admin port", func(t *testing.T) {
		x := require.New(t)
		s, c, out := adminDeployment(t, nil)
		asked := installsInto(s, core.Installed{Release: 1}, nil)
		add(t, t.Context(), s, "contoso")
		conn, as := adminPort(t, s, c, out)

		_, err := app.NewTenantServiceClient(conn).Install(as, app.TenantInstallRequest_builder{
			Ref: app.TenantRef_builder{Alias: z.Ptr("contoso")}.Build(), App: "loft",
		}.Build())
		x.NoError(err)
		x.Len(asked(), 1)
		x.True(asked()[0].mends)
	})
}

// TestAnInstallThatCannotBeMadeIsRefused: an app nobody names, an app no
// document declares, a tenant that is closed or destroyed, and somebody to
// administer it who is nobody of the tenant are each refused, and none of them
// but the undeclared app reaches the install; a server that reads no document
// is `Unimplemented`.
func TestAnInstallThatCannotBeMadeIsRefused(t *testing.T) {
	refused := func(t *testing.T, b *keyedBuilt, field string, err error) {
		t.Helper()
		require.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
		vs := pderr.Violations(err)
		require.NotEmpty(t, vs, "%v", err)
		require.Equal(t, field, vs[0].Field)
	}

	t.Run("no app", func(t *testing.T) {
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{}, nil)
		_, err := install(b, "")
		refused(t, b, "app", err)
		require.Empty(t, asked())
	})
	t.Run("an app no document declares", func(t *testing.T) {
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		installsInto(b.Server, core.Installed{}, core.ErrUndeclared)
		_, err := install(b, "board")
		refused(t, b, "app", err)
		require.Contains(t, status.Convert(err).Message(), "board")
	})
	t.Run("somebody of another tenant", func(t *testing.T) {
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{}, nil)
		other := add(t, t.Context(), b.Server, "fabrikam")
		them := addHolder(t, t.Context(), b.Server, other, "frank")
		_, err := install(b, "loft", them.Bytes())
		refused(t, b, "administer[0]", err)
		require.Empty(t, asked())
	})
	t.Run("an identifier of no holder", func(t *testing.T) {
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{}, nil)
		_, err := install(b, "loft", b.Contoso.Bytes())
		refused(t, b, "administer[0]", err)
		require.Empty(t, asked())
	})
	t.Run("a closed tenant", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{}, nil)
		_, err := b.Ungated.Tenant().Close(t.Context(), app.TenantCloseRequest_builder{
			Ref: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		}.Build())
		x.NoError(err)

		_, err = install(b, "loft")
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "closed")
		x.Empty(asked())
	})
	t.Run("a destroyed tenant", func(t *testing.T) {
		x := require.New(t)
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		asked := installsInto(b.Server, core.Installed{}, nil)
		x.NoError(b.Ent.Tenant.UpdateOneId(b.Contoso.Uuid()).SetDateDestroyed(time.Now()).Exec(bare.TrustAdmission(t.Context())))

		_, err := install(b, "loft")
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "destroyed")
		x.Empty(asked())
	})
	t.Run("a server that reads no document", func(t *testing.T) {
		b := keyFor(t, app.TenantService_Install_FullMethodName)
		_, err := install(b, "loft")
		require.Equal(t, codes.Unimplemented, status.Code(err), "%v", err)
	})
}

// TestAKeyThatMakesCustomersOrBringsAppsUpIsToldSo: a deployment's key minted
// with `TenantService/Provision` or `TenantService/Install` is told at the
// terminal what each is, and a customer's, which is refused both, is told
// nothing of them.
func TestAKeyThatMakesCustomersOrBringsAppsUpIsToldSo(t *testing.T) {
	x := require.New(t)

	v := cmd.Widest(keys.PrefixDeployment, []string{app.TenantService_Provision_FullMethodName})
	x.Contains(v, "any tenant the caller names")
	x.Contains(v, "a portal")
	x.Empty(cmd.Widest(keys.PrefixTenant, []string{app.TenantService_Provision_FullMethodName}))

	v = cmd.Widest(keys.PrefixDeployment, []string{app.TenantService_Install_FullMethodName})
	x.Contains(v, "any tenant that is open")
	x.Contains(v, "brings its own tenants up")
	x.Empty(cmd.Widest(keys.PrefixTenant, []string{app.TenantService_Install_FullMethodName}))

	x.Contains(cmd.Widest(keys.PrefixDeployment, []string{"/roster.TenantService/*"}), "/roster.TenantService/",
		"the note must survive a wildcard")
}
