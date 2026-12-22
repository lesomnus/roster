package tenancy_test

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
	"github.com/lesomnus/roster/tenancy"
)

// app is the alias of the holder the app acts as in each tenant, and of the
// control-plane holder its deployment key hangs off.
const app = "relying"

// asks is what the tests themselves call, beside what the layer does: who
// roster says is asking.
var asks = []string{rstr.MeService_Get_FullMethodName}

// The shapes, by what [tenancy.MethodsOf] reads of them: which is set, and
// the key's prefix.
var (
	manyShape = tenancy.Config{Key: rstr.PrefixDeployment}
	oneShape  = tenancy.Config{Key: rstr.PrefixDeployment, Tenant: "acme"}
	ownShape  = tenancy.Config{Key: rstr.PrefixTenant}
	keysShape = tenancy.Config{Keys: map[string]string{"acme": rstr.PrefixTenant}}
)

// exactly is what a shape's key and the app's role are minted with: what the
// layer says it calls in that shape and what the test calls, and nothing
// else, so that a method missing from [tenancy.MethodsOf] fails the test.
func exactly(shape tenancy.Config) []string {
	return slices.Concat(tenancy.MethodsOf(shape), asks)
}

// newExternal is roster with the app installed into acme holding `methods`.
func newExternal(t *testing.T, methods []string) *rostertest.External {
	t.Helper()
	return rostertest.NewExternal(t, rostertest.App(app), rostertest.Allow(methods...))
}

// box is the deployment's configuration as its operator runs a command with,
// as `init` made them.
func box(e *rostertest.External) *cmd.Config {
	c := e.Config
	c.Client.As = "admin"

	return &c
}

// deploymentKey is a deployment key for the app, minted at the box as an
// operator would, `roster control key add --allow`.
func deploymentKey(t *testing.T, e *rostertest.External, name string, methods []string) string {
	t.Helper()
	key, _, err := cli.ControlKey(t.Context(), box(e), app, name, methods, nil)
	require.NoError(t, err)

	return key
}

// install installs the app into a tenant, as `roster app install` does.
func install(t *testing.T, e *rostertest.External, tenant string, methods []string) {
	t.Helper()
	require.NoError(t, cli.NewCmdApp(box(e)).Run(t.Context(), []string{"install", "--tenant", tenant, "--allow", strings.Join(methods, ","), app}))
}

// holderOf is somebody of a tenant, by alias.
func holderOf(t *testing.T, e *rostertest.External, tenant pdid.Id, alias string) pdid.Id {
	t.Helper()
	v, err := e.Server.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Alias: &alias, Tenant: rstr.TenantRef_builder{Id: tenant.Bytes()}.Build(),
		}.Build()}.Build(),
		Select: rstr.HolderSelect_builder{}.Build(),
	}.Build())
	require.NoError(t, err)
	id, err := pdid.From(v.GetId())
	require.NoError(t, err)

	return id
}

// tenantKey is a tenant's own key for somebody of it, allowing `methods`.
func tenantKey(t *testing.T, e *rostertest.External, holder pdid.Id, name string, methods []string) string {
	t.Helper()
	v, err := e.Server.Ungated.ApiKey().Issue(t.Context(), rstr.ApiKeyIssueRequest_builder{
		Holder: rstr.HolderRef_builder{Id: holder.Bytes()}.Build(), Alias: name, Methods: methods,
	}.Build())
	require.NoError(t, err)

	return v.GetToken()
}

// clock is a clock the test turns.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func newClock() *clock { return &clock{at: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *clock) Turn(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// whoAsks is who roster says is asking, with the context `Roster` answered.
func whoAsks(t *testing.T, conn grpc.ClientConnInterface, ctx context.Context) (holder, tenant pdid.Id) {
	t.Helper()
	me, err := rstr.NewMeServiceClient(conn).Get(ctx, rstr.MeGetRequest_builder{}.Build())
	require.NoError(t, err)
	holder, err = pdid.From(me.GetId())
	require.NoError(t, err)
	tenant, err = pdid.From(me.GetTenant())
	require.NoError(t, err)

	return holder, tenant
}

func aliases(ts []tenancy.Tenant) []string {
	out := []string{}
	for _, v := range ts {
		out = append(out, v.Alias)
	}

	return out
}

func TestADeploymentKeyServesTheTenantsThatNominatedItAndFindsOneThatDoesLater(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	conn := e.Dial(t)
	now := newClock()

	ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: deploymentKey(t, e, "tenancy", exactly(manyShape)), Now: now.Now})
	x.NoError(err)

	served, err := ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]tenancy.Tenant{{Id: e.Acme, Alias: "acme", Holder: e.App}}, served)

	as, err := ten.Roster(ctx, e.Acme)
	x.NoError(err)
	holder, tenant := whoAsks(t, conn, as)
	x.Equal(e.App, holder, "answered as the app's holder in acme")
	x.Equal(e.Acme, tenant)

	// Beta nominates the app after the listing.
	install(t, e, "beta", exactly(manyShape))

	// What was read is kept: within the minute, Serves answers it, and a
	// call about beta within five seconds of the reading reads nothing.
	served, err = ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]string{"acme"}, aliases(served))
	_, err = ten.Roster(ctx, e.Beta)
	x.ErrorIs(err, tenancy.ErrNotServed)

	// Five seconds on, a call about a tenant not known reads them again.
	now.Turn(tenancy.UnknownRetry)
	as, err = ten.Roster(ctx, e.Beta)
	x.NoError(err)
	holder, tenant = whoAsks(t, conn, as)
	x.Equal(holderOf(t, e, e.Beta, app), holder, "answered as the app's holder in beta")
	x.Equal(e.Beta, tenant)

	served, err = ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]string{"acme", "beta"}, aliases(served))
}

func TestWhatADeploymentKeyServesIsReadAgainAfterAMinute(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	now := newClock()

	ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Key: deploymentKey(t, e, "tenancy", exactly(manyShape)), Now: now.Now})
	x.NoError(err)

	served, err := ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]string{"acme"}, aliases(served))

	install(t, e, "beta", exactly(manyShape))
	now.Turn(tenancy.ServedTtl - time.Second)
	served, err = ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]string{"acme"}, aliases(served), "within the minute, what was read")

	now.Turn(time.Second)
	served, err = ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]string{"acme", "beta"}, aliases(served), "a minute on, read again")
}

func TestATenantANominationNamesAHolderWhoCannotReadIsLeftOutAndSaidOnce(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	now := newClock()
	var log bytes.Buffer

	// Beta's role for the app lacks the read of its tenant.
	install(t, e, "beta", asks)

	ten, err := tenancy.New(tenancy.Config{
		Conn: e.Dial(t), Key: deploymentKey(t, e, "tenancy", exactly(manyShape)), Now: now.Now,
		Log: slog.New(slog.NewTextHandler(&log, nil)),
	})
	x.NoError(err)

	served, err := ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]string{"acme"}, aliases(served))
	x.Equal(1, strings.Count(log.String(), "level=WARN"))
	x.Contains(log.String(), e.Beta.String())
	x.Contains(log.String(), rstr.TenantService_Get_FullMethodName)

	now.Turn(tenancy.ServedTtl)
	served, err = ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]string{"acme"}, aliases(served))
	x.Equal(1, strings.Count(log.String(), "level=WARN"), "said once, not at every reading")
}

func TestADeploymentKeyForOneTenantListsNothingAndIsAnsweredAsTheAppThere(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(oneShape))
	conn := e.Dial(t)

	// A key that may not list: one that did would be refused.
	key := deploymentKey(t, e, "tenancy", exactly(oneShape))
	for _, tenant := range []string{"acme", e.Acme.String()} {
		ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: key, Tenant: tenant})
		x.NoError(err)

		served, err := ten.Serves(ctx)
		x.NoError(err)
		x.Equal([]tenancy.Tenant{{Id: e.Acme, Alias: "acme"}}, served)

		as, err := ten.Roster(ctx, e.Acme)
		x.NoError(err)
		holder, at := whoAsks(t, conn, as)
		x.Equal(e.App, holder)
		x.Equal(e.Acme, at)
	}
}

func TestATenantsOwnKeyServesItsTenant(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(ownShape))
	conn := e.Dial(t)

	ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: tenantKey(t, e, e.App, "tenancy", exactly(ownShape))})
	x.NoError(err)

	served, err := ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]tenancy.Tenant{{Id: e.Acme, Alias: "acme", Holder: e.App}}, served)

	as, err := ten.Roster(ctx, e.Acme)
	x.NoError(err)
	holder, at := whoAsks(t, conn, as)
	x.Equal(e.App, holder)
	x.Equal(e.Acme, at)
}

func TestEachTenantOfKeysIsServedAsItsOwnKey(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(keysShape))
	install(t, e, "beta", exactly(keysShape))
	conn := e.Dial(t)
	inBeta := holderOf(t, e, e.Beta, app)
	var log bytes.Buffer

	acme := tenantKey(t, e, e.App, "tenancy", exactly(keysShape))
	ten, err := tenancy.New(tenancy.Config{Conn: conn, Keys: map[string]string{
		"acme": acme,
		"beta": tenantKey(t, e, inBeta, "tenancy", exactly(keysShape)),
		// acme's key cannot see a tenant that is not its own.
		"gamma": acme,
	}, Log: slog.New(slog.NewTextHandler(&log, nil))})
	x.NoError(err)

	served, err := ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]tenancy.Tenant{{Id: e.Acme, Alias: "acme"}, {Id: e.Beta, Alias: "beta"}}, served)
	x.Equal(1, strings.Count(log.String(), "level=WARN"))
	x.Contains(log.String(), "gamma")

	for tenant, holder := range map[pdid.Id]pdid.Id{e.Acme: e.App, e.Beta: inBeta} {
		as, err := ten.Roster(ctx, tenant)
		x.NoError(err)
		who, at := whoAsks(t, conn, as)
		x.Equal(holder, who)
		x.Equal(tenant, at)
	}
}

func TestATenantNotServedIsNotServedInEachShape(t *testing.T) {
	ctx := t.Context()
	e := newExternal(t, slices.Concat(tenancy.MethodsOf(manyShape), tenancy.MethodsOf(ownShape)))
	conn := e.Dial(t)
	nobody := pdid.New(e.Acme.Domain())

	for name, c := range map[string]tenancy.Config{
		"many": {Key: deploymentKey(t, e, "many", tenancy.MethodsOf(manyShape))},
		"one":  {Key: e.Key, Tenant: "acme"},
		"own":  {Key: e.TenantKey},
		"keys": {Keys: map[string]string{"acme": e.TenantKey}},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			c.Conn = conn
			ten, err := tenancy.New(c)
			x.NoError(err)

			_, err = ten.Roster(ctx, e.Acme)
			x.NoError(err)
			for _, tenant := range []pdid.Id{e.Beta, nobody} {
				_, err = ten.Roster(ctx, tenant)
				x.ErrorIs(err, tenancy.ErrNotServed)
			}
		})
	}
}

func TestARefusalNamesTheMethodToAllow(t *testing.T) {
	ctx := t.Context()

	t.Run("the key's listing", func(t *testing.T) {
		x := require.New(t)
		e := newExternal(t, exactly(manyShape))

		// The deployment key rostertest mints allows nothing as itself.
		ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Key: e.Key})
		x.NoError(err)

		_, err = ten.Serves(ctx)
		x.Equal(codes.PermissionDenied, status.Code(err))
		x.Contains(err.Error(), rstr.NominationService_List_FullMethodName)
		x.Contains(err.Error(), "key")
	})
	t.Run("the app's role in its tenant", func(t *testing.T) {
		x := require.New(t)
		e := newExternal(t, asks)

		ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Key: e.Key, Tenant: "acme"})
		x.NoError(err)

		_, err = ten.Roster(ctx, e.Acme)
		x.Equal(codes.PermissionDenied, status.Code(err))
		x.Contains(err.Error(), rstr.TenantService_Get_FullMethodName)
		x.Contains(err.Error(), "role")
	})
}

func TestAReadThatFailedIsAnsweredForFiveSecondsAndThenReadAgain(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(oneShape))
	calls := &calls{}
	now := newClock()

	// Beta has not installed the app, so it is nobody there.
	ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t, calls.option()), Key: e.Key, Tenant: "beta", Now: now.Now})
	x.NoError(err)
	_, failed := ten.Serves(ctx)
	x.Error(failed)
	x.NotErrorIs(failed, tenancy.ErrNotServed)
	x.Len(calls.of(rstr.TenantService_Get_FullMethodName), 1)

	// Nothing of it is kept as what is served, and within five seconds the
	// same error is the answer, with roster not asked, though beta now has
	// the app.
	install(t, e, "beta", exactly(oneShape))
	now.Turn(tenancy.UnknownRetry - time.Second)
	_, err = ten.Serves(ctx)
	x.Equal(failed, err)
	_, err = ten.Roster(ctx, e.Beta)
	x.Equal(failed, err)
	x.Len(calls.of(rstr.TenantService_Get_FullMethodName), 1)

	now.Turn(time.Second)
	served, err := ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]tenancy.Tenant{{Id: e.Beta, Alias: "beta"}}, served)
	x.Len(calls.of(rstr.TenantService_Get_FullMethodName), 2)
}

func TestAReadItsCallerCancelledKeepsNothingAndTheNextCallerReads(t *testing.T) {
	x := require.New(t)
	e := newExternal(t, exactly(oneShape))
	calls := &calls{}
	now := newClock()

	// The first call to roster is cancelled by its caller while it is made.
	ctx, cancel := context.WithCancel(t.Context())
	cancelling := grpc.WithChainUnaryInterceptor(func(c context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if c.Value(cancelKey{}) != nil {
			cancel()
			<-c.Done()
			return status.FromContextError(c.Err()).Err()
		}
		return invoker(c, method, req, reply, cc, opts...)
	})
	ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t, calls.option(), cancelling), Key: e.Key, Tenant: "acme", Now: now.Now})
	x.NoError(err)

	_, err = ten.Serves(context.WithValue(ctx, cancelKey{}, true))
	x.Equal(codes.Canceled, status.Code(err), "its own error")
	x.Len(calls.of(rstr.TenantService_Get_FullMethodName), 1)

	// At the same instant of the clock, the next caller asks roster.
	served, err := ten.Serves(t.Context())
	x.NoError(err)
	x.Equal([]tenancy.Tenant{{Id: e.Acme, Alias: "acme"}}, served)
	x.Len(calls.of(rstr.TenantService_Get_FullMethodName), 2)
}

// cancelKey marks the caller whose call is cancelled as it is made.
type cancelKey struct{}

func TestATenantKnownIsNotReadAgainWhenTheNominationsAreListedAgain(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	calls := &calls{}
	now := newClock()

	ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t, calls.option()), Key: deploymentKey(t, e, "tenancy", exactly(manyShape)), Now: now.Now})
	x.NoError(err)
	served, err := ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]string{"acme"}, aliases(served))
	x.Equal([]string{rstr.AtTenant(e.Acme.String())}, calls.of(rstr.TenantService_Get_FullMethodName))

	install(t, e, "beta", exactly(manyShape))
	now.Turn(tenancy.ServedTtl)
	served, err = ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]string{"acme", "beta"}, aliases(served))
	x.Len(calls.of(rstr.NominationService_List_FullMethodName), 2, "listed again")
	x.Equal([]string{rstr.AtTenant(e.Acme.String()), rstr.AtTenant(e.Beta.String())}, calls.of(rstr.TenantService_Get_FullMethodName),
		"acme's alias was not asked again; beta, nominated in between, was read")
}

func TestEachCallToRosterIsBoundedThoughTheCallersContextIsNot(t *testing.T) {
	x := require.New(t)
	tenancy.ShortenCallWait(t, 50*time.Millisecond)
	e := newExternal(t, exactly(oneShape))

	// A roster that takes the call and says nothing.
	silent := grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		<-ctx.Done()
		return status.FromContextError(ctx.Err()).Err()
	})
	ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t, silent), Key: e.Key, Tenant: "acme"})
	x.NoError(err)

	_, err = ten.Serves(context.Background())
	x.Equal(codes.DeadlineExceeded, status.Code(err))
}

// calls is every unary call made on a connection: its method, and the
// `roster-at` and the `roster-as` it went out with.
type calls struct {
	mu   sync.Mutex
	made [][3]string
}

func (c *calls) option() grpc.DialOption {
	return grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		md, _ := metadata.FromOutgoingContext(ctx)
		at := strings.Join(md.Get(rstr.HeaderAt), ",")
		acting := strings.Join(md.Get(rstr.HeaderActing), ",")
		c.mu.Lock()
		c.made = append(c.made, [3]string{method, at, acting})
		c.mu.Unlock()

		return invoker(ctx, method, req, reply, cc, opts...)
	})
}

// of is the `roster-at` of each call made of `method`, in order.
func (c *calls) of(method string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []string{}
	for _, v := range c.made {
		if v[0] == method {
			out = append(out, v[1])
		}
	}

	return out
}

// acting is the `roster-as` of each call made of `method`, in order.
func (c *calls) acting(method string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []string{}
	for _, v := range c.made {
		if v[0] == method {
			out = append(out, v[2])
		}
	}

	return out
}

func TestAContextAnsweredForOneTenantIsAnsweredAsTheAppInAnotherWhenAskedAgain(t *testing.T) {
	t.Run("many", func(t *testing.T) {
		x := require.New(t)
		ctx := t.Context()
		e := newExternal(t, exactly(manyShape))
		conn := e.Dial(t)
		now := newClock()

		ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: deploymentKey(t, e, "tenancy", exactly(manyShape)), Now: now.Now})
		x.NoError(err)
		inAcme, err := ten.Roster(ctx, e.Acme)
		x.NoError(err)

		// Beta nominates the app after, so asking for it lists again, with
		// the context answered for acme.
		install(t, e, "beta", exactly(manyShape))
		now.Turn(tenancy.UnknownRetry)
		inBeta, err := ten.Roster(inAcme, e.Beta)
		x.NoError(err)
		holder, tenant := whoAsks(t, conn, inBeta)
		x.Equal(holderOf(t, e, e.Beta, app), holder, "answered as the app's holder in beta")
		x.Equal(e.Beta, tenant)

		back, err := ten.Roster(inBeta, e.Acme)
		x.NoError(err)
		holder, tenant = whoAsks(t, conn, back)
		x.Equal(e.App, holder, "and back in acme")
		x.Equal(e.Acme, tenant)
	})
	t.Run("keys", func(t *testing.T) {
		x := require.New(t)
		ctx := t.Context()
		e := newExternal(t, exactly(keysShape))
		install(t, e, "beta", exactly(keysShape))
		conn := e.Dial(t)
		inBeta := holderOf(t, e, e.Beta, app)

		ten, err := tenancy.New(tenancy.Config{Conn: conn, Keys: map[string]string{
			"acme": tenantKey(t, e, e.App, "tenancy", exactly(keysShape)),
			"beta": tenantKey(t, e, inBeta, "tenancy", exactly(keysShape)),
		}})
		x.NoError(err)

		asAcme, err := ten.Roster(ctx, e.Acme)
		x.NoError(err)
		asBeta, err := ten.Roster(asAcme, e.Beta)
		x.NoError(err)
		holder, tenant := whoAsks(t, conn, asBeta)
		x.Equal(inBeta, holder, "beta's key, not acme's")
		x.Equal(e.Beta, tenant)

		back, err := ten.Roster(asBeta, e.Acme)
		x.NoError(err)
		holder, tenant = whoAsks(t, conn, back)
		x.Equal(e.App, holder, "and acme's again")
		x.Equal(e.Acme, tenant)
	})
}

func TestAContextAskedTwiceForTheSameTenantCarriesOneOfEach(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	conn := e.Dial(t)

	ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: deploymentKey(t, e, "tenancy", exactly(manyShape))})
	x.NoError(err)

	// A bearer written by hand, its key in another case: gRPC folds it, and
	// so is it compared.
	ctx = metadata.NewOutgoingContext(ctx, metadata.MD{"Authorization": {"Bearer " + e.TenantKey}})
	once, err := ten.Roster(ctx, e.Acme)
	x.NoError(err)
	twice, err := ten.Roster(once, e.Acme)
	x.NoError(err)

	md, _ := metadata.FromOutgoingContext(twice)
	x.Len(md.Get("authorization"), 1)
	x.Len(md.Get(rstr.HeaderAt), 1)
	x.Equal([]string{rstr.AtTenant(e.Acme.String())}, md.Get(rstr.HeaderAt))
	holder, tenant := whoAsks(t, conn, twice)
	x.Equal(e.App, holder)
	x.Equal(e.Acme, tenant)
}

func TestWhatAContextCarriedBesideTheTwoSurvivesAskingAgain(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	install(t, e, "beta", exactly(manyShape))

	ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Key: deploymentKey(t, e, "tenancy", exactly(manyShape))})
	x.NoError(err)

	// The person a call acts for, written before the tenant is asked for,
	// and what the call being answered arrived with.
	acting := rstr.PrefixDelegation + "somebody"
	ctx = metadata.AppendToOutgoingContext(ctx, rstr.HeaderActing, acting)
	ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("authorization", "Bearer theirs", rstr.HeaderAt, "@elsewhere"))

	inAcme, err := ten.Roster(ctx, e.Acme)
	x.NoError(err)
	inBeta, err := ten.Roster(inAcme, e.Beta)
	x.NoError(err)
	again, err := ten.Roster(inBeta, e.Beta)
	x.NoError(err)

	for _, v := range []context.Context{inAcme, inBeta, again} {
		md, _ := metadata.FromOutgoingContext(v)
		x.Equal([]string{acting}, md.Get(rstr.HeaderActing), "another tenant, and the same")

		in, _ := metadata.FromIncomingContext(v)
		x.Equal(metadata.Pairs("authorization", "Bearer theirs", rstr.HeaderAt, "@elsewhere"), in, "incoming is not touched")
	}
}

func TestTheLayersOwnReadsCarryNothingOfTheCallersAndWhatItAnswersStillDoes(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	calls := &calls{}

	ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t, calls.option()), Key: deploymentKey(t, e, "tenancy", exactly(manyShape))})
	x.NoError(err)

	// A made-up delegation: roster refuses a call that carries it, so a read
	// carrying it would fail.
	acting := rstr.PrefixDelegation + "somebody"
	ctx = metadata.AppendToOutgoingContext(ctx, rstr.HeaderActing, acting)

	// Acme is not yet known: asking for it lists the nominations and reads
	// acme's alias.
	as, err := ten.Roster(ctx, e.Acme)
	x.NoError(err)
	x.Equal([]string{""}, calls.acting(rstr.NominationService_List_FullMethodName), "the listing carried no roster-as")
	x.Equal([]string{""}, calls.acting(rstr.TenantService_Get_FullMethodName), "nor did the alias read")

	md, _ := metadata.FromOutgoingContext(as)
	x.Equal([]string{acting}, md.Get(rstr.HeaderActing), "the context answered still carries it")
}

func TestAContextThatCarriedRosterAtAskedForATenantByItsOwnKeyCarriesNone(t *testing.T) {
	ctx := t.Context()
	e := newExternal(t, slices.Concat(tenancy.MethodsOf(ownShape), asks))
	conn := e.Dial(t)

	for name, c := range map[string]tenancy.Config{
		"own":  {Conn: conn, Key: e.TenantKey},
		"keys": {Conn: conn, Keys: map[string]string{"acme": e.TenantKey}},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			ten, err := tenancy.New(c)
			x.NoError(err)

			at := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+e.Key, rstr.HeaderAt, rstr.AtTenant(e.Beta.String()))
			as, err := ten.Roster(at, e.Acme)
			x.NoError(err)

			md, _ := metadata.FromOutgoingContext(as)
			x.Empty(md.Get(rstr.HeaderAt))
			x.Equal([]string{"Bearer " + e.TenantKey}, md.Get("authorization"))
			holder, tenant := whoAsks(t, conn, as)
			x.Equal(e.App, holder)
			x.Equal(e.Acme, tenant)
		})
	}
}

func TestATenantsHolderIsWhoTheAppIsAnsweredAsWhereTheReadingSaysSo(t *testing.T) {
	ctx := t.Context()
	e := newExternal(t, slices.Concat(tenancy.MethodsOf(manyShape), tenancy.MethodsOf(ownShape)))
	conn := e.Dial(t)

	for name, v := range map[string]struct {
		c      tenancy.Config
		holder pdid.Id
	}{
		// What the reading that found the tenant answered: the nomination's
		// `acts_as`, and `MeService/Get` for a tenant's own key.
		"many": {tenancy.Config{Key: deploymentKey(t, e, "many", tenancy.MethodsOf(manyShape))}, e.App},
		"own":  {tenancy.Config{Key: e.TenantKey}, e.App},
		// Readings that do not say, and no call is spent on it.
		"one":  {tenancy.Config{Key: e.Key, Tenant: "acme"}, pdid.Nil},
		"keys": {tenancy.Config{Keys: map[string]string{"acme": e.TenantKey}}, pdid.Nil},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			v.c.Conn = conn
			ten, err := tenancy.New(v.c)
			x.NoError(err)

			served, err := ten.Serves(ctx)
			x.NoError(err)
			x.Equal([]tenancy.Tenant{{Id: e.Acme, Alias: "acme", Holder: v.holder}}, served)
		})
	}
}

func TestANominationsHolderIsTakenAgainAtEachListing(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	now := newClock()

	ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Key: deploymentKey(t, e, "tenancy", exactly(manyShape)), Now: now.Now})
	x.NoError(err)
	served, err := ten.Serves(ctx)
	x.NoError(err)
	x.Equal(e.App, served[0].Holder)

	// Acme nominates somebody else for the app, keeping the nomination.
	ns, err := e.Server.Ungated.Nomination().List(ctx, rstr.NominationListRequest_builder{
		Filters: []*rstr.NominationFilter{rstr.NominationFilter_builder{Tenant: rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build()}.Build()},
	}.Build())
	x.NoError(err)
	x.Len(ns.GetItems(), 1)
	_, err = e.Server.Ungated.Nomination().Patch(ctx, rstr.NominationPatchRequest_builder{
		Ref:              rstr.NominationRef_builder{Id: ns.GetItems()[0].GetId()}.Build(),
		ActsAs:           rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	now.Turn(tenancy.ServedTtl)
	served, err = ten.Serves(ctx)
	x.NoError(err)
	x.Equal([]tenancy.Tenant{{Id: e.Acme, Alias: "acme", Holder: e.Kim}}, served)
}

func TestLeftOutIsTheTenantsTheLastReadingLeftOutAndWhy(t *testing.T) {
	t.Run("a tenant of Keys, by its alias", func(t *testing.T) {
		x := require.New(t)
		e := newExternal(t, exactly(keysShape))

		ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Keys: map[string]string{
			"acme": e.TenantKey,
			// acme's key cannot see a tenant that is not its own.
			"gamma": e.TenantKey,
			"beta":  e.TenantKey,
		}, Log: slog.New(slog.DiscardHandler)})
		x.NoError(err)
		x.Empty(ten.LeftOut(), "before any reading")

		served, err := ten.Serves(t.Context())
		x.NoError(err)
		x.Equal([]string{"acme"}, aliases(served))

		left := ten.LeftOut()
		x.Len(left, 2)
		for i, alias := range []string{"beta", "gamma"} {
			x.Equal(alias, left[i].Tenant)
			x.ErrorContains(left[i].Err, rstr.TenantService_Get_FullMethodName)
		}
	})

	t.Run("a nominated tenant, by its identifier, until a reading reads it", func(t *testing.T) {
		x := require.New(t)
		ctx := t.Context()
		e := newExternal(t, exactly(manyShape))
		install(t, e, "beta", exactly(manyShape))
		inBeta := holderOf(t, e, e.Beta, app)
		now := newClock()

		// The holder beta nominated is suspended, which is beta's own to do.
		e.Suspend(t, inBeta)
		ten, err := tenancy.New(tenancy.Config{
			Conn: e.Dial(t), Key: deploymentKey(t, e, "tenancy", exactly(manyShape)), Now: now.Now,
			Log: slog.New(slog.DiscardHandler),
		})
		x.NoError(err)

		served, err := ten.Serves(ctx)
		x.NoError(err)
		x.Equal([]string{"acme"}, aliases(served))
		left := ten.LeftOut()
		x.Len(left, 1)
		x.Equal(e.Beta.String(), left[0].Tenant)
		x.Error(left[0].Err)

		e.Reinstate(t, inBeta)
		now.Turn(tenancy.ServedTtl)
		served, err = ten.Serves(ctx)
		x.NoError(err)
		x.Equal([]string{"acme", "beta"}, aliases(served))
		x.Empty(ten.LeftOut(), "the last reading left none out")
	})
}

func TestBearerIsWhatACallAboutATenantGoesOutWith(t *testing.T) {
	ctx := t.Context()
	e := newExternal(t, slices.Concat(tenancy.MethodsOf(manyShape), tenancy.MethodsOf(ownShape), asks))
	conn := e.Dial(t)
	many := deploymentKey(t, e, "many", slices.Concat(tenancy.MethodsOf(manyShape), asks))

	for name, v := range map[string]struct {
		c       tenancy.Config
		key, at string
	}{
		"many": {tenancy.Config{Key: many}, many, rstr.AtTenant(e.Acme.String())},
		"one":  {tenancy.Config{Key: e.Key, Tenant: "acme"}, e.Key, rstr.AtTenant(e.Acme.String())},
		"own":  {tenancy.Config{Key: e.TenantKey}, e.TenantKey, ""},
		"keys": {tenancy.Config{Keys: map[string]string{"acme": e.TenantKey}}, e.TenantKey, ""},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			v.c.Conn = conn
			ten, err := tenancy.New(v.c)
			x.NoError(err)

			key, at, err := ten.Bearer(ctx, e.Acme)
			x.NoError(err)
			x.Equal(v.key, key)
			x.Equal(v.at, at)

			// Written onto a call by the caller, it is answered as the app
			// there.
			md := metadata.Pairs("authorization", "Bearer "+key)
			if at != "" {
				md.Set(rstr.HeaderAt, at)
			}
			holder, tenant := whoAsks(t, conn, metadata.NewOutgoingContext(ctx, md))
			x.Equal(e.App, holder)
			x.Equal(e.Acme, tenant)

			_, _, err = ten.Bearer(ctx, e.Beta)
			x.ErrorIs(err, tenancy.ErrNotServed)
		})
	}

	t.Run("a tenant not known is read again, as Roster reads it", func(t *testing.T) {
		x := require.New(t)
		now := newClock()
		ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: many, Now: now.Now})
		x.NoError(err)
		_, _, err = ten.Bearer(ctx, e.Beta)
		x.ErrorIs(err, tenancy.ErrNotServed)

		install(t, e, "beta", tenancy.MethodsOf(manyShape))
		_, _, err = ten.Bearer(ctx, e.Beta)
		x.ErrorIs(err, tenancy.ErrNotServed, "within five seconds of the reading, nothing is read")

		now.Turn(tenancy.UnknownRetry)
		key, at, err := ten.Bearer(ctx, e.Beta)
		x.NoError(err)
		x.Equal(many, key)
		x.Equal(rstr.AtTenant(e.Beta.String()), at)
	})
}

func TestNewRefusesWhatCannotCallRoster(t *testing.T) {
	conn := &grpc.ClientConn{}
	for name, c := range map[string]tenancy.Config{
		"no connection":                {Key: rstr.PrefixDeployment + "x"},
		"no key":                       {Conn: conn},
		"both":                         {Conn: conn, Key: rstr.PrefixDeployment + "x", Keys: map[string]string{"acme": rstr.PrefixTenant + "x"}},
		"a delegation":                 {Conn: conn, Key: rstr.PrefixDelegation + "x"},
		"no prefix":                    {Conn: conn, Key: "x"},
		"a tenant beside a tenant key": {Conn: conn, Key: rstr.PrefixTenant + "x", Tenant: "acme"},
		"a tenant beside Keys":         {Conn: conn, Keys: map[string]string{"acme": rstr.PrefixTenant + "x"}, Tenant: "acme"},
		"a deployment key in Keys":     {Conn: conn, Keys: map[string]string{"acme": rstr.PrefixDeployment + "x"}},
		"an empty alias in Keys":       {Conn: conn, Keys: map[string]string{"": rstr.PrefixTenant + "x"}},
		"an empty key in Keys":         {Conn: conn, Keys: map[string]string{"acme": ""}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := tenancy.New(c)
			require.Error(t, err)
		})
	}
}

func TestMethodsOfIsReadFromTheShapeAlone(t *testing.T) {
	x := require.New(t)
	list, get, me := rstr.NominationService_List_FullMethodName, rstr.TenantService_Get_FullMethodName, rstr.MeService_Get_FullMethodName

	x.Equal([]string{list, get}, tenancy.MethodsOf(manyShape))
	x.Equal([]string{get}, tenancy.MethodsOf(oneShape))
	x.Equal([]string{me, get}, tenancy.MethodsOf(ownShape))
	x.Equal([]string{get}, tenancy.MethodsOf(keysShape))
	x.Empty(tenancy.MethodsOf(tenancy.Config{Key: rstr.PrefixDelegation}))
}

func TestStandingAnswersForSomebodyThroughTheTenancy(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, slices.Concat(standing.Methods, tenancy.MethodsOf(oneShape)))
	conn := e.Dial(t)

	ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: e.Key, Tenant: "acme"})
	x.NoError(err)
	accounts, err := standing.New(standing.Config{Conn: conn, As: ten.As(e.Acme)})
	x.NoError(err)

	v, err := accounts.StandingOf(ctx, e.Kim)
	x.NoError(err)
	x.Equal(e.Kim, v.Holder)
	x.True(v.Good(time.Now()))
}

func TestOneIsTheTenantInEachShapeThatServesOne(t *testing.T) {
	ctx := t.Context()
	e := newExternal(t, slices.Concat(tenancy.MethodsOf(manyShape), tenancy.MethodsOf(ownShape)))
	conn := e.Dial(t)

	for name, v := range map[string]struct {
		c      tenancy.Config
		holder pdid.Id
	}{
		"a tenant's own key":                    {tenancy.Config{Key: e.TenantKey}, e.App},
		"a deployment key with Tenant":          {tenancy.Config{Key: e.Key, Tenant: "acme"}, pdid.Nil},
		"Keys of one":                           {tenancy.Config{Keys: map[string]string{"acme": e.TenantKey}}, pdid.Nil},
		"a deployment key one tenant nominated": {tenancy.Config{Key: deploymentKey(t, e, "many", tenancy.MethodsOf(manyShape))}, e.App},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			v.c.Conn = conn
			ten, err := tenancy.New(v.c)
			x.NoError(err)

			one, err := ten.One(ctx)
			x.NoError(err)
			x.Equal(tenancy.Tenant{Id: e.Acme, Alias: "acme", Holder: v.holder}, one)

			served, err := ten.Serves(ctx)
			x.NoError(err)
			x.Equal([]tenancy.Tenant{one}, served, "what Serves answers")
		})
	}
}

func TestNoneAndSeveralAreNotServedAndSayHowMany(t *testing.T) {
	ctx := t.Context()

	t.Run("none", func(t *testing.T) {
		x := require.New(t)
		e := newExternal(t, exactly(manyShape))

		// A deployment key no tenant nominated.
		key, _, err := cli.ControlKey(ctx, box(e), "unnominated", "tenancy", tenancy.MethodsOf(manyShape), nil)
		x.NoError(err)
		ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Key: key})
		x.NoError(err)

		_, err = ten.One(ctx)
		x.ErrorIs(err, tenancy.ErrNotServed)
		x.ErrorContains(err, "serves 0")
		x.NotContains(err.Error(), "out")
	})
	t.Run("several", func(t *testing.T) {
		x := require.New(t)
		e := newExternal(t, exactly(manyShape))
		install(t, e, "beta", exactly(manyShape))

		ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Key: deploymentKey(t, e, "tenancy", exactly(manyShape))})
		x.NoError(err)

		_, err = ten.One(ctx)
		x.ErrorIs(err, tenancy.ErrNotServed)
		x.ErrorContains(err, "serves 2")
		x.NotContains(err.Error(), "out")
	})
	t.Run("none, with a tenant left out", func(t *testing.T) {
		x := require.New(t)
		e := newExternal(t, exactly(keysShape))

		// acme's key cannot see a tenant that is not its own.
		ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Keys: map[string]string{"beta": e.TenantKey}, Log: slog.New(slog.DiscardHandler)})
		x.NoError(err)

		_, err = ten.One(ctx)
		x.ErrorIs(err, tenancy.ErrNotServed)
		x.ErrorContains(err, "serves 0")
		x.ErrorContains(err, "leaving 1 out")
		x.ErrorContains(err, "LeftOut")
		x.Len(ten.LeftOut(), 1)
	})
	t.Run("several, with a tenant left out", func(t *testing.T) {
		x := require.New(t)
		e := newExternal(t, exactly(keysShape))
		install(t, e, "beta", exactly(keysShape))

		ten, err := tenancy.New(tenancy.Config{Conn: e.Dial(t), Keys: map[string]string{
			"acme":  e.TenantKey,
			"beta":  tenantKey(t, e, holderOf(t, e, e.Beta, app), "tenancy", exactly(keysShape)),
			"gamma": e.TenantKey,
		}, Log: slog.New(slog.DiscardHandler)})
		x.NoError(err)

		_, err = ten.One(ctx)
		x.ErrorIs(err, tenancy.ErrNotServed)
		x.ErrorContains(err, "serves 2")
		x.ErrorContains(err, "leaving 1 out")
	})
}

func TestOneServedAndOneLeftOutIsTheOneServed(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	install(t, e, "beta", exactly(manyShape))

	// The holder beta nominated is suspended, which is beta's own to do.
	e.Suspend(t, holderOf(t, e, e.Beta, app))
	ten, err := tenancy.New(tenancy.Config{
		Conn: e.Dial(t), Key: deploymentKey(t, e, "tenancy", exactly(manyShape)),
		Log: slog.New(slog.DiscardHandler),
	})
	x.NoError(err)

	one, err := ten.One(ctx)
	x.NoError(err)
	x.Equal(tenancy.Tenant{Id: e.Acme, Alias: "acme", Holder: e.App}, one)
	x.Len(ten.LeftOut(), 1)
}

func TestARosterThatCannotBeReachedIsThatFailureAndNotNotServed(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()

	// Nothing listens on a port the test opened and closed.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	addr := l.Addr().String()
	x.NoError(l.Close())
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })

	ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: rstr.PrefixDeployment + "x", Tenant: "acme"})
	x.NoError(err)

	_, failed := ten.Serves(ctx)
	x.Equal(codes.Unavailable, status.Code(failed))

	_, err = ten.One(ctx)
	x.Equal(failed, err, "the failure as Serves returns it")
	x.NotErrorIs(err, tenancy.ErrNotServed)

	_, err = ten.AsOne()(ctx)
	x.Equal(failed, err)
}

func TestAsOnesContextCarriesWhatRosterOfTheOneCarries(t *testing.T) {
	ctx := t.Context()
	e := newExternal(t, slices.Concat(tenancy.MethodsOf(manyShape), tenancy.MethodsOf(ownShape), asks))
	conn := e.Dial(t)
	many := deploymentKey(t, e, "many", slices.Concat(tenancy.MethodsOf(manyShape), asks))

	for name, v := range map[string]struct {
		c       tenancy.Config
		key, at string
	}{
		"many": {tenancy.Config{Key: many}, many, rstr.AtTenant(e.Acme.String())},
		"one":  {tenancy.Config{Key: e.Key, Tenant: "acme"}, e.Key, rstr.AtTenant(e.Acme.String())},
		"own":  {tenancy.Config{Key: e.TenantKey}, e.TenantKey, ""},
		"keys": {tenancy.Config{Keys: map[string]string{"acme": e.TenantKey}}, e.TenantKey, ""},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			v.c.Conn = conn
			ten, err := tenancy.New(v.c)
			x.NoError(err)

			// A context that carried a bearer and a `roster-at` of its own.
			carried := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+e.Admin, rstr.HeaderAt, rstr.AtTenant(e.Beta.String()))
			as, err := ten.AsOne()(carried)
			x.NoError(err)

			md, _ := metadata.FromOutgoingContext(as)
			x.Equal([]string{"Bearer " + v.key}, md.Get("authorization"), "exactly one")
			if v.at == "" {
				x.Empty(md.Get(rstr.HeaderAt))
			} else {
				x.Equal([]string{v.at}, md.Get(rstr.HeaderAt), "exactly one")
			}

			byRoster, err := ten.Roster(carried, e.Acme)
			x.NoError(err)
			want, _ := metadata.FromOutgoingContext(byRoster)
			x.Equal(want, md, "what Roster of acme carries")

			holder, tenant := whoAsks(t, conn, as)
			x.Equal(e.App, holder)
			x.Equal(e.Acme, tenant)
		})
	}
}

func TestAsOneIsUsableBeforeTheFirstReadingAndRefusesOnceASecondTenantIsServed(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t, exactly(manyShape))
	calls := &calls{}
	conn := e.Dial(t, calls.option())
	now := newClock()

	ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: deploymentKey(t, e, "tenancy", exactly(manyShape)), Now: now.Now})
	x.NoError(err)

	// Taken before roster has been reached, as an app hands it to its
	// clients: nothing is asked.
	as := ten.AsOne()
	x.Empty(calls.of(rstr.NominationService_List_FullMethodName))
	x.Empty(calls.of(rstr.TenantService_Get_FullMethodName))

	inAcme, err := as(ctx)
	x.NoError(err)
	holder, tenant := whoAsks(t, conn, inAcme)
	x.Equal(e.App, holder)
	x.Equal(e.Acme, tenant)

	// Beta nominates the app: within the minute, what was read is answered.
	install(t, e, "beta", exactly(manyShape))
	now.Turn(tenancy.ServedTtl - time.Second)
	_, err = as(ctx)
	x.NoError(err)

	// A minute on, it is read again, and serves two.
	now.Turn(time.Second)
	_, err = as(ctx)
	x.ErrorIs(err, tenancy.ErrNotServed)
	x.ErrorContains(err, "serves 2")
}
