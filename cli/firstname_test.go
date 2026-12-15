package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/z"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	entmigrate "github.com/lesomnus/roster/internal/ent/migrate"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/prove"
)

// A tenant given its first name while roster runs is fronted in the write that
// gives it (#706): the Login App's and the account app's rows in it, which
// `provision` and a start wrote and nothing else did, so its sign-in was
// refused until something restarted. `cli/complete.go` says what is written
// and `server/core`'s `Fronting` why it is in that write.

// frontedDeployment is [deployment] with what completes a tenant filled in,
// as a process fills it, under the configuration `with` says.
func frontedDeployment(t *testing.T, with func(*cmd.Config)) *cmd.Server {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	drv, dsn := pdtest.DB(t)
	cdrv, cdsn := pdtest.DB(t)
	seed := make([]byte, 32)
	_, err := rand.Read(seed)
	x.NoError(err)

	c := cmd.Config{
		Db:      config.DbConfig{Driver: drv, Dsn: dsn},
		Watch:   config.WatchConfig{Broker: config.BrokerMemory},
		Control: cmd.ControlConfig{Db: config.DbConfig{Driver: cdrv, Dsn: cdsn}},
		Vouch:   cmd.VouchConfig{Keys: []string{"one:" + base64.StdEncoding.EncodeToString(seed)}},
	}
	if with != nil {
		with(&c)
	}

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	x.NoError(entmigrate.NewSchema(s.Drv).Create(ctx))
	x.NoError(entmigrate.NewSchema(s.Control.Drv).Create(ctx))

	completes(s, c)

	return s
}

// answeredAs is who the deployment key `token` is answered as, narrowed to
// the tenant called `tenant`, at the data plane `conn` is: `@tenant/alias`.
func answeredAs(t *testing.T, conn *grpc.ClientConn, token, tenant string) (string, error) {
	t.Helper()

	ctx := metadata.AppendToOutgoingContext(bearing(t.Context(), token), front.HeaderAt, front.AtTenant(tenant))
	me, err := rstr.NewMeServiceClient(conn).Get(ctx, rstr.MeGetRequest_builder{}.Build())
	if err != nil {
		return "", err
	}

	tn, err := rstr.NewTenantServiceClient(conn).Get(ctx, rstr.TenantGetRequest_builder{
		Ref:    rstr.TenantRef_builder{Id: me.GetTenant()}.Build(),
		Select: rstr.TenantSelect_builder{Alias: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return "", err
	}

	return "@" + tn.GetAlias() + "/" + me.GetAlias(), nil
}

// nominationsIn is how many nominations `tenant` has, whoever's.
func nominationsIn(t *testing.T, s *cmd.Server, tenant []byte) int {
	t.Helper()

	vs, err := s.Ungated.Nomination().List(t.Context(), rstr.NominationListRequest_builder{
		Filters: []*rstr.NominationFilter{rstr.NominationFilter_builder{
			Tenant: rstr.TenantRef_builder{Id: tenant}.Build(),
		}.Build()},
	}.Build())
	require.NoError(t, err)

	return len(vs.GetItems())
}

// initialised is a deployment `roster init` made, with a control plane, its
// configuration, and the operator's password init printed.
func initialised(t *testing.T) (cmd.Config, string) {
	t.Helper()
	x := require.New(t)

	drv, dsn := pdtest.DB(t)
	cdrv, cdsn := pdtest.DB(t)
	c := cmd.Config{
		Db:      config.DbConfig{Driver: drv, Dsn: dsn},
		Watch:   config.WatchConfig{Broker: config.BrokerMemory},
		Spin:    config.SpinConfig{Lease: config.LeaseLocal},
		Control: cmd.ControlConfig{Db: config.DbConfig{Driver: cdrv, Dsn: cdsn}},
	}

	out, said := &bytes.Buffer{}, &bytes.Buffer{}
	k := NewCmdInit(&c)
	k.Writer, k.ErrWriter = out, said
	x.NoError(k.Run(t.Context(), nil), "init: %s", said)

	// The password alone on the last line.
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	password := lines[len(lines)-1]
	x.NotEmpty(password)
	x.NotContains(password, " ", "no password alone on the last line of:\n%s", out)

	// Who `init` made, named at the box (#284).
	c.Client.As = "admin"

	return c, password
}

// TestATenantsFirstNameAtTheAdminPortIsFrontedAtOnce is an operator giving a
// tenant its first name at `admin.addr` of a running `roster serve`: the Login
// App's key narrowed to that name is answered as `@contoso/login-app` at once,
// with no start and no provision between.
//
// `serve` itself, rather than a server built here, because what is held is
// that `serve` fills what completes a tenant ([completes]): a process that
// builds a server and forgets to fronts nothing, and says nothing.
func TestATenantsFirstNameAtTheAdminPortIsFrontedAtOnce(t *testing.T) {
	x := require.New(t)
	ctx, stop := context.WithCancel(t.Context())
	c, password := initialised(t)

	// The Login App's deployment key, which a provision made before this
	// tenant had a name, and the tenant with none.
	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	token, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)
	contoso := tenantCalled(t, s, "contoso")
	conn := served(t, s)

	_, err = answeredAs(t, conn, token, "contoso")
	x.Equal(codes.Unauthenticated, status.Code(err), "contoso was fronted before it had a name: %v", err)

	held := func() (net.Listener, string) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		x.NoError(err)
		t.Cleanup(func() { _ = l.Close() })

		return l, l.Addr().String()
	}
	grpcL, grpcAddr := held()
	adminL, adminAddr := held()
	c.Server.ServerConfig = config.ServerConfig{Addr: grpcAddr}
	c.Admin.ServerConfig = config.ServerConfig{Addr: adminAddr}

	done := make(chan error, 1)
	go func() { done <- NewCmdServe(&c).Run(cmd.Held(ctx, grpcL, adminL), nil) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("serve did not stop")
		}
	})

	admin, err := grpc.NewClient(adminAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	x.NoError(err)
	t.Cleanup(func() { admin.Close() })

	// Signed in at the admin port, once it answers.
	var h metadata.MD
	for i := 0; ; i++ {
		select {
		case err := <-done:
			x.FailNow("serve stopped before the admin port answered", "%v", err)
		default:
		}

		_, err = rstr.NewAuthServiceClient(admin).SignIn(t.Context(),
			rstr.AuthSignInRequest_builder{Alias: "admin", Secret: []byte(password)}.Build(), grpc.Header(&h))
		if err == nil {
			break
		}
		x.Less(i, 200, "the admin port never answered: %v", err)
		time.Sleep(50 * time.Millisecond)
	}
	var cookie *http.Cookie
	for _, v := range (&http.Response{Header: http.Header{"Set-Cookie": h.Get("set-cookie")}}).Cookies() {
		if v.Value != "" {
			cookie = v
		}
	}
	x.NotNil(cookie, "the operator init made was not signed in")
	as := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("cookie", cookie.Name+"="+cookie.Value))

	_, err = rstr.NewHostServiceClient(admin).Add(as, rstr.HostAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: contoso}.Build(),
		Name:   "contoso.example",
	}.Build())
	x.NoError(err)

	who, err := answeredAs(t, conn, token, "contoso")
	x.NoError(err, "the name was written and contoso's sign-in is refused until a start")
	x.Equal("@contoso/"+core.LoginRole, who)
}

// TestATenantsFirstNameAtTheBoxIsFrontedAtOnce is the same name given by a
// command at the box -- `roster resources apply`, a file declaring a tenant and
// its name -- where the Login App's holder is at the control plane when the
// file is applied. The command fills what completes a tenant as `serve` does
// ([unnamed]).
func TestATenantsFirstNameAtTheBoxIsFrontedAtOnce(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	c, _ := initialised(t)

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	token, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)

	file := filepath.Join(t.TempDir(), "resources.yaml")
	x.NoError(os.WriteFile(file, []byte("resources:\n"+
		"  - kind: Tenant\n    alias: contoso\n    name: Contoso\n"+
		"  - kind: Host\n    tenant: contoso\n    name: contoso.example\n"), 0o600))

	root := Cmd(&c)
	root.Writer = &bytes.Buffer{}
	x.NoError(root.Run(ctx, []string{"resources", "apply", "--file", file}))

	who, err := answeredAs(t, served(t, s), token, "contoso")
	x.NoError(err, "the file gave contoso a name, and its sign-in is refused until a start")
	x.Equal("@contoso/"+core.LoginRole, who)
}

// TestATenantThatProvesItsNameIsFrontedAndItsAdministratorGainsNothing is the
// other road to a name: a tenant's administrator proving one, who holds
// `HostService/*` and `HostProofService/*` and nothing of what the Login App's
// role names. The rows are the deployment's work and not theirs, so they are
// written all the same, and the administrator is bound to what they were.
func TestATenantThatProvesItsNameIsFrontedAndItsAdministratorGainsNothing(t *testing.T) {
	const name = "contoso.example"

	x := require.New(t)
	ctx := t.Context()
	published := prove.Static{}
	s := frontedDeployment(t, func(c *cmd.Config) { c.Host.Asks = published })

	token, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)
	contoso := tenantCalled(t, s, "contoso")
	in := rstr.TenantRef_builder{Id: contoso}.Build()

	boss, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: in, Alias: "boss"}.Build())
	x.NoError(err)
	names, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: in, Alias: "names",
		Methods: []string{"/roster.HostService/*", "/roster.HostProofService/*"},
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: names.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: boss.GetId()}.Build(),
	}.Build())
	x.NoError(err)
	key, err := mintNamed(ctx, s.Ungated, boss.GetId(), "boss",
		[]string{"/roster.HostService/*", "/roster.HostProofService/*"}, keys.PrefixTenant)
	x.NoError(err)

	bindingsOf := func(who []byte) int {
		vs, err := s.Ungated.Binding().List(ctx, rstr.BindingListRequest_builder{
			Filters: []*rstr.BindingFilter{rstr.BindingFilter_builder{
				Holder: rstr.HolderRef_builder{Id: who}.Build(),
			}.Build()},
		}.Build())
		x.NoError(err)

		return len(vs.GetItems())
	}
	x.Equal(1, bindingsOf(boss.GetId()))

	conn := served(t, s)
	claim, err := rstr.NewHostProofServiceClient(conn).Add(bearing(ctx, key), rstr.HostProofAddRequest_builder{
		Tenant: in, Name: name,
	}.Build())
	x.NoError(err)
	published[prove.Record+"."+name] = []string{claim.GetToken()}

	v, err := rstr.NewHostServiceClient(conn).Add(bearing(ctx, key), rstr.HostAddRequest_builder{Tenant: in, Name: name}.Build())
	x.NoError(err, "a tenant proving its name was refused for what its administrator does not hold")
	x.NotNil(v.GetDateProved())

	who, err := answeredAs(t, conn, token, "contoso")
	x.NoError(err)
	x.Equal("@contoso/"+core.LoginRole, who)

	x.Equal(1, bindingsOf(boss.GetId()), "the administrator was bound to something by proving a name")
}

// TestADeploymentWithNoFrontDoorWritesTheNameAlone: a control plane with
// neither front door's holder is a deployment that runs neither, and a name
// written there is the row and nothing else -- nothing in the tenant, and no
// holder made at the control plane.
func TestADeploymentWithNoFrontDoorWritesTheNameAlone(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := frontedDeployment(t, nil)

	contoso := tenantCalled(t, s, "contoso")
	answersAt(t, s, contoso, "contoso.example")

	x.Equal(0, nominationsIn(t, s, contoso))
	for _, alias := range []string{core.LoginRole, core.AccountRole} {
		_, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
			Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
				Tenant: rstr.TenantRef_builder{Id: contoso}.Build(), Alias: z.Ptr(alias),
			}.Build()}.Build(),
		}.Build())
		x.Equal(codes.NotFound, status.Code(err), "@contoso/%s was made", alias)

		_, err = cmd.ControlHolder(ctx, s.Control, alias)
		x.Equal(codes.NotFound, status.Code(err), "%s was made at the control plane", alias)
	}
}

// TestANameWhoseFrontDoorsCannotBeWrittenIsNotWritten: the row and what
// completes it are one transaction, so a failure of the second leaves no
// `Host` row -- and the caller is told `Internal`, not what failed.
func TestANameWhoseFrontDoorsCannotBeWrittenIsNotWritten(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := frontedDeployment(t, nil)
	s.Complete(cmd.Completing{Front: func(context.Context, *cmd.Server, pdid.Id) error {
		return errors.New("the control plane's disk is full")
	}})

	contoso := tenantCalled(t, s, "contoso")
	_, err := s.Ungated.Host().Add(ctx, rstr.HostAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: contoso}.Build(),
		Name:   "contoso.example",
	}.Build())
	x.Equal(codes.Internal, status.Code(err), "%v", err)
	x.NotContains(err.Error(), "disk", "the cause was the caller's to read")

	_, err = s.Ungated.Host().Get(ctx, rstr.HostGetRequest_builder{
		Ref: rstr.HostRef_builder{Name: z.Ptr("contoso.example")}.Build(),
	}.Build())
	x.Equal(codes.NotFound, status.Code(err), "the name was written without what completes it")
}

// TestATenantsOwnHolderOfADoorsNameIsLeftAndTheNameWritten: a person contoso
// called `account` is skipped, as `provision` skips them, and does not refuse
// the name. The Login App, whose name nobody there holds, is fronted.
func TestATenantsOwnHolderOfADoorsNameIsLeftAndTheNameWritten(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := frontedDeployment(t, nil)

	token, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)
	_, _, err = provisionAccount(ctx, s, "", "")
	x.NoError(err)

	contoso := tenantCalled(t, s, "contoso")
	in := rstr.TenantRef_builder{Id: contoso}.Build()
	person, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: in, Alias: core.AccountRole}.Build())
	x.NoError(err)

	answersAt(t, s, contoso, "contoso.example")

	vs, err := s.Ungated.Nomination().List(ctx, rstr.NominationListRequest_builder{
		Filters: []*rstr.NominationFilter{rstr.NominationFilter_builder{Tenant: in}.Build()},
		Select:  rstr.NominationSelect_builder{ActsAs: rstr.HolderSelect_builder{}.Build()}.Build(),
	}.Build())
	x.NoError(err)
	x.Len(vs.GetItems(), 1, "the account app was answered as contoso's person, or the Login App was not fronted")
	x.NotEqual(person.GetId(), vs.GetItems()[0].GetActsAs().GetId(), "the account app was answered as contoso's person")

	got, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref:    rstr.HolderRef_builder{Id: person.GetId()}.Build(),
		Select: rstr.HolderSelect_builder{Labels: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.NotContains(got.GetLabels(), cmd.Declared, "contoso's person was marked as the configuration's")

	who, err := answeredAs(t, served(t, s), token, "contoso")
	x.NoError(err)
	x.Equal("@contoso/"+core.LoginRole, who)
}

// TestASecondNameTouchesNoNomination: a tenant already nominated in is left as
// it is. A second name writes no second binding, and does not rewrite a role
// the deployment narrowed at the box -- only `provision` and a start rewrite a
// role's list.
func TestASecondNameTouchesNoNomination(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := frontedDeployment(t, nil)

	_, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)
	contoso := tenantCalled(t, s, "contoso")
	in := rstr.TenantRef_builder{Id: contoso}.Build()
	answersAt(t, s, contoso, "contoso.example")
	x.Equal(1, nominationsIn(t, s, contoso))

	ref := rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{Tenant: in, Alias: z.Ptr(core.LoginRole)}.Build()}.Build()
	role, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
		Ref:    ref,
		Select: rstr.RoleSelect_builder{Methods: z.Ptr(true), DateUpdated: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	narrowed := role.GetMethods()[:1]
	_, err = s.Ungated.Role().Patch(ctx, rstr.RolePatchRequest_builder{
		Ref: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Methods: narrowed, DateUpdated: role.GetDateUpdated(),
	}.Build())
	x.NoError(err)

	answersAt(t, s, contoso, "www.contoso.example")

	x.Equal(1, nominationsIn(t, s, contoso))
	bs, err := s.Ungated.Binding().List(ctx, rstr.BindingListRequest_builder{
		Filters: []*rstr.BindingFilter{rstr.BindingFilter_builder{
			Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(),
		}.Build()},
	}.Build())
	x.NoError(err)
	x.Len(bs.GetItems(), 1, "a second name bound the Login App again")

	got, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
		Ref:    rstr.RoleRef_builder{Id: role.GetId()}.Build(),
		Select: rstr.RoleSelect_builder{Methods: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal(narrowed, got.GetMethods(), "a second name rewrote a role the deployment narrowed")
}
