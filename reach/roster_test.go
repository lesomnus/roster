package reach_test

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

// app is the alias of the holder the app acts as in its tenant, and its
// methods are what `docs/apps.md` says to install it with for this package:
// [reach.Methods] at roster, and the app's own package in a role of the app's
// (`Role.app`, `--serves`) its tenant's administrator holds, to hand on there
// (`--administer`).
const app = "relying"

const (
	ownMethods = "/loft.*/*"
	get        = "/loft.AssetService/Get"
	list       = "/loft.AssetService/List"
	forOthers  = "/loft.Permission/BookForOthers"
	runWork    = "/loft.Permission/RunWork"
)

// newExternal is a roster deployment of its own with the app installed into
// acme as `docs/apps.md` says to for this package ([rostertest.NewExternal]).
func newExternal(t *testing.T) *rostertest.External {
	t.Helper()
	return rostertest.NewExternal(t, rostertest.Allow(reach.Methods...), rostertest.Serves(ownMethods))
}

// newEmbedded is roster in the app's own process, with the app's holder
// holding [reach.Methods] there ([rostertest.NewEmbedded]).
func newEmbedded(t *testing.T) *rostertest.Embedded {
	t.Helper()
	return rostertest.NewEmbedded(t, rostertest.Allow(reach.Methods...))
}

// door is whoever changes a tenant's roles and people, on either roster: on
// [rostertest.External] acme's administrator over the wire, which is the only
// way the stream hears of them; on [rostertest.Embedded] the deployment's own
// server in this process, which publishes nothing -- an app with roster in its
// process has no stream, and calls `Recheck` after a change of its own.
type door struct {
	ctx    context.Context
	tenant pdid.Id

	// app is the holder the app is answered as there, whose roles [door.role]
	// writes.
	app pdid.Id

	role    func(t testing.TB, alias string, methods ...string) *rstr.RoleRef
	bind    func(t testing.TB, role *rstr.RoleRef, who pdid.Id, site *rstr.SiteRef) *rstr.BindingRef
	suspend func(t testing.TB, holder pdid.Id)

	widen        func(context.Context, *rstr.RoleWidenRequest) (*rstr.Role, error)
	narrow       func(context.Context, *rstr.RoleNarrowRequest) (*rstr.Role, error)
	addBinding   func(context.Context, *rstr.BindingAddRequest) (*rstr.Binding, error)
	eraseBinding func(context.Context, *rstr.BindingRef) (*rstr.BindingEraseResponse, error)
	addGroup     func(context.Context, *rstr.GroupAddRequest) (*rstr.Group, error)
	addMember    func(context.Context, *rstr.GroupMembershipAddRequest) (*rstr.GroupMembership, error)
}

// doorOf is acme's administrator over the wire.
func doorOf(t *testing.T, e *rostertest.External) door {
	t.Helper()
	conn := e.Dial(t)
	roles, bindings := rstr.NewRoleServiceClient(conn), rstr.NewBindingServiceClient(conn)
	groups, members := rstr.NewGroupServiceClient(conn), rstr.NewGroupMembershipServiceClient(conn)

	return door{
		ctx:          auth.BearerProvider(e.Admin).Provide(t.Context()),
		tenant:       e.Acme,
		app:          e.App,
		role:         e.Role,
		bind:         e.Bind,
		suspend:      e.Suspend,
		widen:        wire(roles.Widen),
		narrow:       wire(roles.Narrow),
		addBinding:   wire(bindings.Add),
		eraseBinding: wire(bindings.Erase),
		addGroup:     wire(groups.Add),
		addMember:    wire(members.Add),
	}
}

// wire is a client's call as a server's, which is what [door] holds.
func wire[Req, Res any](f func(context.Context, Req, ...grpc.CallOption) (Res, error)) func(context.Context, Req) (Res, error) {
	return func(ctx context.Context, req Req) (Res, error) { return f(ctx, req) }
}

// doorIn is the deployment's own: the server in this process.
func doorIn(t *testing.T, e *rostertest.Embedded) door {
	t.Helper()
	u := e.Server.Ungated

	return door{
		ctx: t.Context(), tenant: e.Dir, app: e.App,
		role:         e.Role,
		bind:         e.Bind,
		suspend:      e.Suspend,
		widen:        u.Role().Widen,
		narrow:       u.Role().Narrow,
		addBinding:   u.Binding().Add,
		eraseBinding: u.Binding().Erase,
		addGroup:     u.Group().Add,
		addMember:    u.GroupMembership().Add,
	}
}

// rosterUnder is one of the two places an app's people can be -- roster in its
// own process, or one of its own over TCP with the key it gave -- with
// somebody in it, and the door to its roles.
type rosterUnder struct {
	name    string
	dial    func(t testing.TB, opts ...grpc.DialOption) *grpc.ClientConn
	as      func(ctx context.Context) (context.Context, error)
	door    func(t *testing.T) door
	holder  pdid.Id
	tenant  pdid.Id
	ungated rstr.Server
}

func bothRosters(t *testing.T) []rosterUnder {
	t.Helper()
	em := newEmbedded(t)
	e := newExternal(t)

	return []rosterUnder{
		{name: "in this process", dial: em.Dial, as: em.As, door: func(t *testing.T) door { return doorIn(t, em) }, holder: em.Kim, tenant: em.Dir, ungated: em.Server.Ungated},
		{name: "of its own", dial: e.Dial, as: e.As, door: func(t *testing.T) door { return doorOf(t, e) }, holder: e.Kim, tenant: e.Acme, ungated: e.Server.Ungated},
	}
}

func holders(t *testing.T, c reach.Config) *reach.Holders {
	t.Helper()
	h, err := reach.New(c)
	require.NoError(t, err)

	return h
}

// asking is roster as the app asks it, over a connection of its own: one that
// counts every asking of `Reaches`, answers none while roster is `down`, and
// ends the call that asks when `cut` says to -- as a page left half loaded
// ends it.
type asking struct {
	asked atomic.Int32
	down  atomic.Bool
	cut   atomic.Pointer[context.CancelFunc]
}

func (a *asking) option() grpc.DialOption {
	return grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, res any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if method == rstr.HolderService_Reaches_FullMethodName {
			a.asked.Add(1)
			if v := a.cut.Swap(nil); v != nil {
				(*v)()
			}
		}
		if a.down.Load() {
			return status.Error(codes.Unavailable, "connection refused")
		}
		return invoke(ctx, method, req, res, cc, opts...)
	})
}

// logs is a log a test reads while it is written.
type logs struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// clock is a time a test moves.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}
