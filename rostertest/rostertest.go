// Package rostertest is roster itself, for a test: a deployment of its own on a
// loopback port ([NewExternal]) or roster in the test's process over an
// in-memory listener ([NewEmbedded]), each with a tenant, somebody in it and an
// app installed, and the handful of acts a test makes happen to them. And the
// account app in front of the first ([External.Account]), for an app that
// relays a terminal's sign-in: the other end of `terminal`, with somebody
// there to say yes or no.
//
// # Why it is a package and not a test file
//
// Because the tests that need it are not this module's alone. `standing`'s and
// `reach`'s tests each carried a copy of the same helpers, and four apps built
// on roster kept a double of roster's wire instead, since none of this could be
// imported: the roles, the bindings and the refusals written a second time,
// with roster's sentences copied in. A double is right until the wire moves,
// and then its tests pass against a roster that no longer answers that way.
// This is the roster the app will meet, so nobody keeps a double of it.
//
// # What it is not
//
// It is no surface for running roster inside an app. That is #713 and is not
// decided; what is here is held still only as far as `standing`'s and
// `reach`'s tests use it, and it imports `cmd` and `cli`, so it is linked into
// a test and into nothing else (`scripts/test.sh`).
//
// Nor are there stand-ins for `standing` and `reach` here. With roster itself
// for a test there is nothing for one to stand in for: an app's test wires
// the real package to this roster and makes happen what it wants answered.
// A stand-in would be a double of the wire again.
//
// # A test calls roster over the connection
//
// [External.Dial] and [Embedded.Dial], as the app does, and the acts too where
// there is a stream: each act of [External] is made over the served stack, as
// whoever may make it, because what publishes is the interceptor on that stack
// and a write through [External.Server] in this process tells the stream
// nothing. A frame is one app's (lesomnus/payday#474): roster's generated
// stacks, walled and ungated, read a frame another app's chain made as no
// frame, so a call from the app's own request into roster's servers is made as
// nobody and not as that request's caller. A call from such a request into
// roster's hand-written code -- a service, its policy, its resolver -- reads
// the frame without passing through those stacks, and is made with
// `frame.Without(ctx)`.
package rostertest

import (
	"context"
	"io"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

// Directory is the alias of [Embedded]'s one tenant.
const Directory = "home"

// Option is what a test chooses of the roster it stands up.
type Option func(*options)

type options struct {
	app    string
	allow  []string
	serves []string
}

// App is the app installed: its holder's alias in the tenant, and the
// control-plane holder its deployment key hangs off. `relying` where it is not
// said.
func App(name string) Option { return func(o *options) { o.app = name } }

// Allow is what the app may call at roster (`app install --allow`). Where it
// is not said, what `standing` and `reach` ask: what an app that wires both
// packages asks for.
func Allow(methods ...string) Option { return func(o *options) { o.allow = methods } }

// Serves is the app's own methods, as patterns (`app install --serves`): where
// it is said, the app's `NAME-everything` and `app-administrator` are made on
// [External], held by the app and by acme's administrator (`--administer
// admin`). Nothing where it is not.
func Serves(patterns ...string) Option { return func(o *options) { o.serves = patterns } }

func optionsOf(opts []Option) options {
	o := options{app: "relying", allow: slices.Concat(standing.Methods, reach.Methods)}
	// Each once: `SyncService/Watch` is in both.
	o.allow = slices.Compact(slices.Sorted(slices.Values(o.allow)))
	for _, f := range opts {
		f(&o)
	}

	return o
}

// External is a roster deployment of its own, served on a TCP listener the way
// an operator stands one up: `init`, two tenants with somebody in acme, and the
// app installed into acme -- with a deployment key, and with acme's own key
// for the app's holder there.
type External struct {
	// Config is the deployment's, which a command at its box is run with.
	Config cmd.Config

	// Server is the deployment's server in this process, for what nothing
	// here does. A write through it tells the stream nothing: what publishes
	// is the interceptor on the served stack.
	Server *cmd.Server

	// Addr is where the data plane listens.
	Addr string

	// Key is a deployment key acme nominated, and TenantKey acme's own key
	// for the app's holder. Operator is this roster's own operator, who
	// suspends and erases people over the wire -- which is the only way the
	// stream hears of it.
	Key, TenantKey, Operator string

	// Admin is acme's own administrator's key, which writes acme's roles and
	// bindings over the wire -- the only way the stream hears of them.
	Admin string

	// Acme and Beta are the two tenants, and Kim somebody of acme's.
	Acme, Beta pdid.Id
	Kim        pdid.Id

	// App is the holder acme answers the app as, whose methods the roles of
	// the app's name (`Role.app`).
	App pdid.Id

	app string

	// grpc is the data plane's server, which [External.Account] serves over
	// Connect as well.
	grpc *grpc.Server

	// streams says when a stream on a connection [External.Dial] made
	// listens.
	streams *listens
}

// operatorMethods are what [External.Operator] may call: the acts of
// [External] that are the deployment's rather than acme's.
var operatorMethods = []string{
	rstr.HolderService_Add_FullMethodName,
	rstr.HolderService_Invalidate_FullMethodName,
	rstr.HolderService_Disable_FullMethodName,
	rstr.HolderService_Enable_FullMethodName,
	rstr.HolderService_Erase_FullMethodName,
	rstr.CredentialService_Issue_FullMethodName,
	rstr.TenantService_Get_FullMethodName,
	rstr.TenantService_Update_FullMethodName,
	rstr.TenantService_Close_FullMethodName,
	rstr.TenantService_Restore_FullMethodName,
}

// NewExternal stands [External] up, and stops it when the test ends.
func NewExternal(t testing.TB, opts ...Option) *External {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	o := optionsOf(opts)

	drv, dsn := pdtest.DB(t)
	cdrv, cdsn := pdtest.DB(t)
	c := cmd.Config{
		Db: config.DbConfig{Driver: drv, Dsn: dsn},
		// The drain looked at often, for a test that waits on what a shell
		// left in the outbox; a second otherwise.
		Watch:   config.WatchConfig{Broker: config.BrokerMemory, DrainEvery: 50 * time.Millisecond},
		Control: cmd.ControlConfig{Db: config.DbConfig{Driver: cdrv, Dsn: cdsn}},
	}
	k := cli.NewCmdInit(&c)
	k.Writer = io.Discard
	x.NoError(k.Run(ctx, nil))

	e := &External{Config: c, app: o.app, streams: newListens()}

	// At the box, as the operator `init` made: a command that writes a way in
	// names who runs it (#284).
	box := c
	box.Client.As = "admin"

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	for alias, id := range map[string]*pdid.Id{"acme": &e.Acme, "beta": &e.Beta} {
		v, err := s.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: alias, Name: strings.ToUpper(alias)}.Build())
		x.NoError(err)
		*id, err = pdid.From(v.GetId())
		x.NoError(err)
	}
	e.Kim = person(t, s.Ungated.Holder().Add, e.Acme, "kim")
	x.NoError(s.Close())

	// What `docs/apps.md` says an app beside roster is given: a deployment
	// key that holds nothing as itself, installed into the tenant whose people
	// are its accounts -- acme, and not beta.
	e.Key, _, err = cli.ControlKey(ctx, &box, o.app, "", nil, nil)
	x.NoError(err)
	install := []string{"install", "--tenant", "acme", "--allow", strings.Join(o.allow, ",")}
	if len(o.serves) > 0 {
		install = append(install, "--serves", strings.Join(o.serves, ","), "--administer", "admin")
	}
	x.NoError(cli.NewCmdApp(&box).Run(ctx, append(install, o.app)))
	e.Operator, _, err = cli.ControlKey(ctx, &box, "operator", "", operatorMethods, nil)
	x.NoError(err)

	e.Server, err = cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { e.Server.Close() })
	e.App = holderOf(t, e.Server.Ungated, e.Acme, o.app)
	e.TenantKey = tenantKey(t, e.Server.Ungated, e.App, o.app, o.allow)
	e.Admin = tenantKey(t, e.Server.Ungated, holderOf(t, e.Server.Ungated, e.Acme, "admin"), "admin", []string{"/roster.*/*"})

	g, err := e.Server.Grpc(ctx, cmd.Config{})
	x.NoError(err)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	go func() { _ = g.Serve(l) }()
	t.Cleanup(g.Stop)
	e.Addr = l.Addr().String()
	e.grpc = g

	return e
}

// Dial is a connection to the data plane, the way an app dials it.
func (e *External) Dial(t testing.TB, opts ...grpc.DialOption) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient(e.Addr, append([]grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials()), e.streams.option()}, opts...)...)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	return conn
}

// Listening returns once a stream on a connection [External.Dial] made is
// listening: roster has subscribed it, and a write made from now on is heard
// on it.
func (e *External) Listening(t testing.TB) {
	t.Helper()
	e.streams.wait(t)
}

// As is what the app's own calls travel as: its deployment key, and
// `roster-at` naming acme, which roster answers as the holder acme nominated.
func (e *External) As(ctx context.Context) (context.Context, error) {
	return At(e.Key, "acme")(ctx)
}

// At is `As` for a deployment key: the key, and `roster-at` naming the
// directory, which roster answers as the holder that tenant nominated for it.
func At(key, directory string) func(ctx context.Context) (context.Context, error) {
	return func(ctx context.Context) (context.Context, error) {
		return metadata.AppendToOutgoingContext(auth.BearerProvider(key).Provide(ctx), rstr.HeaderAt, rstr.AtTenant(directory)), nil
	}
}

// Bearer is `As` for a tenant key, which names its tenant by being its, and
// for a deployment key asked as itself.
func Bearer(key string) func(ctx context.Context) (context.Context, error) {
	return func(ctx context.Context) (context.Context, error) {
		return auth.BearerProvider(key).Provide(ctx), nil
	}
}

// operator is this roster's operator over the wire.
func (e *External) operator(t testing.TB) (*grpc.ClientConn, context.Context) {
	t.Helper()
	return e.Dial(t), auth.BearerProvider(e.Operator).Provide(t.Context())
}

// admin is acme's administrator over the wire.
func (e *External) admin(t testing.TB) (*grpc.ClientConn, context.Context) {
	t.Helper()
	return e.Dial(t), auth.BearerProvider(e.Admin).Provide(t.Context())
}

// Person is somebody new in a tenant, made by the operator.
func (e *External) Person(t testing.TB, tenant pdid.Id, alias string) pdid.Id {
	t.Helper()
	conn, ctx := e.operator(t)
	return person(t, wire(ctx, rstr.NewHolderServiceClient(conn).Add), tenant, alias)
}

// Password issues somebody a password, by the operator, and answers it.
func (e *External) Password(t testing.TB, holder pdid.Id) string {
	t.Helper()
	conn, ctx := e.operator(t)
	return password(t, wire(ctx, rstr.NewCredentialServiceClient(conn).Issue), holder)
}

// KeyFor is a key of somebody's in acme for the app (`ApiKey.app`), allowing
// methods of the app's, minted by acme's administrator -- who may hand on
// only what they hold at the app, which is what [Serves] names.
func (e *External) KeyFor(t testing.TB, holder pdid.Id, methods ...string) string {
	t.Helper()
	conn, ctx := e.admin(t)
	return keyFor(t, wire(ctx, rstr.NewApiKeyServiceClient(conn).Issue), holder, e.App, e.app, methods)
}

// Suspend stops somebody signing in, by the operator (`Holder.Disable`).
func (e *External) Suspend(t testing.TB, holder pdid.Id) {
	t.Helper()
	conn, ctx := e.operator(t)
	_, err := rstr.NewHolderServiceClient(conn).Disable(ctx, rstr.HolderDisableRequest_builder{Ref: holderRef(holder)}.Build())
	require.NoError(t, err)
}

// Reinstate lets somebody suspended sign in again, by the operator
// (`Holder.Enable`).
func (e *External) Reinstate(t testing.TB, holder pdid.Id) {
	t.Helper()
	conn, ctx := e.operator(t)
	_, err := rstr.NewHolderServiceClient(conn).Enable(ctx, rstr.HolderEnableRequest_builder{Ref: holderRef(holder)}.Build())
	require.NoError(t, err)
}

// Erase erases somebody, by the operator.
func (e *External) Erase(t testing.TB, holder pdid.Id) {
	t.Helper()
	conn, ctx := e.operator(t)
	_, err := rstr.NewHolderServiceClient(conn).Erase(ctx, holderRef(holder))
	require.NoError(t, err)
}

// SignOutEverywhere voids everything issued to somebody before now, by the
// operator (`Holder.Invalidate`).
func (e *External) SignOutEverywhere(t testing.TB, holder pdid.Id) {
	t.Helper()
	conn, ctx := e.operator(t)
	_, err := rstr.NewHolderServiceClient(conn).Invalidate(ctx, rstr.HolderInvalidateRequest_builder{Ref: holderRef(holder)}.Build())
	require.NoError(t, err)
}

// Close shuts everybody of a tenant out, by the operator.
func (e *External) Close(t testing.TB, tenant pdid.Id) {
	t.Helper()
	conn, ctx := e.operator(t)
	_, err := rstr.NewTenantServiceClient(conn).Close(ctx, rstr.TenantCloseRequest_builder{Ref: tenantRef(tenant)}.Build())
	require.NoError(t, err)
}

// Reopen undoes [External.Close], by the operator (`Tenant.Restore`).
func (e *External) Reopen(t testing.TB, tenant pdid.Id) {
	t.Helper()
	conn, ctx := e.operator(t)
	_, err := rstr.NewTenantServiceClient(conn).Restore(ctx, rstr.TenantRestoreRequest_builder{Ref: tenantRef(tenant)}.Build())
	require.NoError(t, err)
}

// Role is a role of the app's in acme holding `methods`, by acme's
// administrator: an app's methods are named in a role of that app
// (`Role.app`).
func (e *External) Role(t testing.TB, alias string, methods ...string) *rstr.RoleRef {
	t.Helper()
	conn, ctx := e.admin(t)
	return role(t, wire(ctx, rstr.NewRoleServiceClient(conn).Add), e.Acme, e.App, alias, methods)
}

// Bind binds a role to somebody, at a site or across the tenant where `site`
// is nil, by acme's administrator, and answers the binding.
func (e *External) Bind(t testing.TB, role *rstr.RoleRef, who pdid.Id, site *rstr.SiteRef) *rstr.BindingRef {
	t.Helper()
	conn, ctx := e.admin(t)
	return bind(t, wire(ctx, rstr.NewBindingServiceClient(conn).Add), role, who, site)
}

// Embedded is roster in the app's own process, as Loft runs it: its own
// database, no broker, served on an in-memory listener nothing outside can
// dial -- which is why it may believe what a caller says it is -- with the
// app's holder written into the directory by the deployment's own door.
//
// Its acts are made through [Embedded.Server], in the process: it has no
// stream to tell, and an app with roster in its process calls `Recheck` after
// a change of its own.
type Embedded struct {
	// Server is roster's server in this process.
	Server *cmd.Server

	// Dir is the directory, [Directory], and Kim somebody in it.
	Dir pdid.Id
	Kim pdid.Id

	// App is the app's holder in the directory.
	App pdid.Id

	app string
	lis *bufconn.Listener
}

// NewEmbedded stands [Embedded] up, and stops it when the test ends.
func NewEmbedded(t testing.TB, opts ...Option) *Embedded {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	o := optionsOf(opts)

	drv, dsn := pdtest.DB(t)
	c := cmd.Config{Db: config.DbConfig{Driver: drv, Dsn: dsn}}
	c.Watch.Broker = config.BrokerNone
	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	x.NoError(cli.Migrate(ctx, s))
	s.Auth = auth.PlainInProcess()
	g, err := s.Grpc(ctx, c)
	x.NoError(err)
	e := &Embedded{Server: s, app: o.app, lis: bufconn.Listen(1 << 20)}
	go func() { _ = g.Serve(e.lis) }()
	t.Cleanup(g.Stop)

	d, err := s.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: Directory, Name: "Home"}.Build())
	x.NoError(err)
	e.Dir, err = pdid.From(d.GetId())
	x.NoError(err)
	e.Kim = person(t, s.Ungated.Holder().Add, e.Dir, "kim")

	tref := rstr.TenantRef_builder{Id: d.GetId()}.Build()
	h, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: tref, Alias: o.app, Name: "the app"}.Build())
	x.NoError(err)
	r, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: tref, Alias: o.app, Methods: o.allow}.Build())
	x.NoError(err)
	_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role:   rstr.RoleRef_builder{Id: r.GetId()}.Build(),
		Holder: rstr.HolderRef_builder{Id: h.GetId()}.Build(),
	}.Build())
	x.NoError(err)
	e.App, err = pdid.From(h.GetId())
	x.NoError(err)

	return e
}

// Dial is a connection to the roster in this process.
func (e *Embedded) Dial(t testing.TB, opts ...grpc.DialOption) *grpc.ClientConn {
	t.Helper()
	conn, err := grpc.NewClient("passthrough:///roster", append([]grpc.DialOption{
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return e.lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	}, opts...)...)
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	return conn
}

// As is what the app's own calls travel as on the roster in this process:
// payday's Plain, naming the app's holder in the directory.
func (e *Embedded) As(ctx context.Context) (context.Context, error) {
	return auth.PlainProvider(rstr.AtTenant(Directory) + "/" + e.app).Provide(ctx), nil
}

// Person is somebody new in a tenant.
func (e *Embedded) Person(t testing.TB, tenant pdid.Id, alias string) pdid.Id {
	t.Helper()
	return person(t, e.Server.Ungated.Holder().Add, tenant, alias)
}

// Password issues somebody a password, and answers it.
func (e *Embedded) Password(t testing.TB, holder pdid.Id) string {
	t.Helper()
	return password(t, e.Server.Ungated.Credential().Issue, holder)
}

// KeyFor is a key of somebody's in the directory for the app (`ApiKey.app`),
// allowing methods of the app's. The app asks roster what it is with
// `TokenService/Introspect`, which reads the keys of this plane wherever
// there is no control plane as well: a key of roster's own would be inert
// here, where Plain answers every caller, and a key for the app is not one.
func (e *Embedded) KeyFor(t testing.TB, holder pdid.Id, methods ...string) string {
	t.Helper()
	return keyFor(t, e.Server.Ungated.ApiKey().Issue, holder, e.App, e.app, methods)
}

// Suspend stops somebody signing in (`Holder.Disable`).
func (e *Embedded) Suspend(t testing.TB, holder pdid.Id) {
	t.Helper()
	_, err := e.Server.Ungated.Holder().Disable(t.Context(), rstr.HolderDisableRequest_builder{Ref: holderRef(holder)}.Build())
	require.NoError(t, err)
}

// Reinstate lets somebody suspended sign in again (`Holder.Enable`).
func (e *Embedded) Reinstate(t testing.TB, holder pdid.Id) {
	t.Helper()
	_, err := e.Server.Ungated.Holder().Enable(t.Context(), rstr.HolderEnableRequest_builder{Ref: holderRef(holder)}.Build())
	require.NoError(t, err)
}

// Erase erases somebody.
func (e *Embedded) Erase(t testing.TB, holder pdid.Id) {
	t.Helper()
	_, err := e.Server.Ungated.Holder().Erase(t.Context(), holderRef(holder))
	require.NoError(t, err)
}

// SignOutEverywhere voids everything issued to somebody before now
// (`Holder.Invalidate`).
func (e *Embedded) SignOutEverywhere(t testing.TB, holder pdid.Id) {
	t.Helper()
	_, err := e.Server.Ungated.Holder().Invalidate(t.Context(), rstr.HolderInvalidateRequest_builder{Ref: holderRef(holder)}.Build())
	require.NoError(t, err)
}

// Close shuts everybody of a tenant out.
func (e *Embedded) Close(t testing.TB, tenant pdid.Id) {
	t.Helper()
	_, err := e.Server.Ungated.Tenant().Close(t.Context(), rstr.TenantCloseRequest_builder{Ref: tenantRef(tenant)}.Build())
	require.NoError(t, err)
}

// Reopen undoes [Embedded.Close] (`Tenant.Restore`).
func (e *Embedded) Reopen(t testing.TB, tenant pdid.Id) {
	t.Helper()
	_, err := e.Server.Ungated.Tenant().Restore(t.Context(), rstr.TenantRestoreRequest_builder{Ref: tenantRef(tenant)}.Build())
	require.NoError(t, err)
}

// Role is a role of the app's in the directory holding `methods` (`Role.app`).
func (e *Embedded) Role(t testing.TB, alias string, methods ...string) *rstr.RoleRef {
	t.Helper()
	return role(t, e.Server.Ungated.Role().Add, e.Dir, e.App, alias, methods)
}

// Bind binds a role to somebody, at a site or across the directory where
// `site` is nil, and answers the binding.
func (e *Embedded) Bind(t testing.TB, role *rstr.RoleRef, who pdid.Id, site *rstr.SiteRef) *rstr.BindingRef {
	t.Helper()
	return bind(t, e.Server.Ungated.Binding().Add, role, who, site)
}

// wire is a client's call as a server's, with the caller's context in it,
// so that an act is written once for both rosters.
func wire[Req, Res any](as context.Context, f func(context.Context, Req, ...grpc.CallOption) (Res, error)) func(context.Context, Req) (Res, error) {
	return func(_ context.Context, req Req) (Res, error) { return f(as, req) }
}

func person(t testing.TB, add func(context.Context, *rstr.HolderAddRequest) (*rstr.Holder, error), tenant pdid.Id, alias string) pdid.Id {
	t.Helper()
	v, err := add(t.Context(), rstr.HolderAddRequest_builder{
		Tenant: tenantRef(tenant), Alias: alias, Name: strings.ToUpper(alias[:1]) + alias[1:],
	}.Build())
	require.NoError(t, err)
	id, err := pdid.From(v.GetId())
	require.NoError(t, err)

	return id
}

func password(t testing.TB, issue func(context.Context, *rstr.CredentialIssueRequest) (*rstr.CredentialIssueResponse, error), holder pdid.Id) string {
	t.Helper()
	v, err := issue(t.Context(), rstr.CredentialIssueRequest_builder{Holder: holderRef(holder)}.Build())
	require.NoError(t, err)

	return v.GetSecret()
}

func keyFor(t testing.TB, issue func(context.Context, *rstr.ApiKeyIssueRequest) (*rstr.ApiKeyIssueResponse, error), holder, app pdid.Id, name string, methods []string) string {
	t.Helper()
	v, err := issue(t.Context(), rstr.ApiKeyIssueRequest_builder{
		Holder: holderRef(holder), Name: "for " + name, Methods: methods, App: holderRef(app),
	}.Build())
	require.NoError(t, err)

	return v.GetToken()
}

func role(t testing.TB, add func(context.Context, *rstr.RoleAddRequest) (*rstr.Role, error), tenant, app pdid.Id, alias string, methods []string) *rstr.RoleRef {
	t.Helper()
	v, err := add(t.Context(), rstr.RoleAddRequest_builder{
		Tenant: tenantRef(tenant), Alias: alias, Methods: methods, App: holderRef(app),
	}.Build())
	require.NoError(t, err)

	return rstr.RoleRef_builder{Id: v.GetId()}.Build()
}

func bind(t testing.TB, add func(context.Context, *rstr.BindingAddRequest) (*rstr.Binding, error), role *rstr.RoleRef, who pdid.Id, site *rstr.SiteRef) *rstr.BindingRef {
	t.Helper()
	v, err := add(t.Context(), rstr.BindingAddRequest_builder{Role: role, Holder: holderRef(who), Site: site}.Build())
	require.NoError(t, err)

	return rstr.BindingRef_builder{Id: v.GetId()}.Build()
}

// holderOf is somebody of a tenant, by alias, read at the box.
func holderOf(t testing.TB, s rstr.Server, tenant pdid.Id, alias string) pdid.Id {
	t.Helper()
	v, err := s.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Alias: &alias, Tenant: tenantRef(tenant),
		}.Build()}.Build(),
		Select: rstr.HolderSelect_builder{}.Build(),
	}.Build())
	require.NoError(t, err)
	id, err := pdid.From(v.GetId())
	require.NoError(t, err)

	return id
}

// tenantKey is a key of acme's for somebody of it, minted at the box by
// `ApiKey.Issue`, which answers it.
func tenantKey(t testing.TB, s rstr.Server, who pdid.Id, name string, methods []string) string {
	t.Helper()
	v, err := s.ApiKey().Issue(t.Context(), rstr.ApiKeyIssueRequest_builder{
		Holder: holderRef(who), Alias: name, Methods: methods,
	}.Build())
	require.NoError(t, err)

	return v.GetToken()
}

func holderRef(id pdid.Id) *rstr.HolderRef { return rstr.HolderRef_builder{Id: id.Bytes()}.Build() }
func tenantRef(id pdid.Id) *rstr.TenantRef { return rstr.TenantRef_builder{Id: id.Bytes()}.Build() }

// listens says when a stream listens: when the header roster sends once it has
// subscribed has come to whoever reads the stream, as the follower does.
type listens struct{ heard chan struct{} }

func newListens() *listens { return &listens{heard: make(chan struct{}, 64)} }

func (l *listens) option() grpc.DialOption {
	// Chained, so that a test's own interceptor is kept beside it.
	return grpc.WithChainStreamInterceptor(func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		s, err := streamer(ctx, desc, cc, method, opts...)
		if err != nil {
			return nil, err
		}
		return &listened{ClientStream: s, l: l}, nil
	})
}

func (l *listens) wait(t testing.TB) {
	t.Helper()
	select {
	case <-l.heard:
	case <-time.After(10 * time.Second):
		t.Fatal("no stream listened")
	}
}

type listened struct {
	grpc.ClientStream
	l *listens
}

func (s *listened) Header() (metadata.MD, error) {
	md, err := s.ClientStream.Header()
	if md != nil {
		select {
		case s.l.heard <- struct{}{}:
		default:
		}
	}
	return md, err
}
