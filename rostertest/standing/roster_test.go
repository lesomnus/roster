package standing_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/xli"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

// app is the alias of the holder the app acts as in its directory.
const app = "relying"

// methods is the role the app is installed with: what this package asks, and
// the one read of its own the tests' [asking] makes before every call, as an
// app that looks its directory up does.
var methods = append(slices.Clone(standing.Methods), rstr.TenantService_Get_FullMethodName)

// newExternal is a roster deployment of its own with the app installed into
// acme with [methods] ([rostertest.NewExternal]).
func newExternal(t *testing.T) *rostertest.External {
	t.Helper()
	return rostertest.NewExternal(t, rostertest.Allow(methods...))
}

// newEmbedded is roster in the app's own process, with the app's holder
// holding [methods] there ([rostertest.NewEmbedded]).
func newEmbedded(t *testing.T) *rostertest.Embedded {
	t.Helper()
	return rostertest.NewEmbedded(t, rostertest.Allow(methods...))
}

// role patches the role acme installed the app with to `methods`, the way an
// operator changes a role: the whole list, with `roster role patch`.
func role(t *testing.T, e *rostertest.External, methods []string) {
	t.Helper()
	x := require.New(t)
	// At the box as the operator `init` made, whom the access record of a
	// command there names (#221).
	c := e.Config
	c.Client.As = "admin"

	var entity *xli.Command
	for _, k := range cli.NewCmdEntities(&c) {
		if k.Name == "role" {
			entity = k
		}
	}
	x.NotNil(entity)
	quoted := make([]string, len(methods))
	for i, m := range methods {
		quoted[i] = `"` + m + `"`
	}
	x.NoError(entity.Run(t.Context(), []string{"patch", "@acme/" + app + "-app",
		`{"methods": [` + strings.Join(quoted, ",") + `], "date_updated_force": true}`}))
}

// rosterUnder is one of the two places an app's accounts can be -- roster in
// its own process, or one of its own over TCP with the key it gave -- with an
// account in it, and roster's own door to that account: what its operator
// does, which the app is not told of until it asks again or the stream says.
type rosterUnder struct {
	name    string
	dial    func(t testing.TB, opts ...grpc.DialOption) *grpc.ClientConn
	as      func(ctx context.Context) (context.Context, error)
	account pdid.Id
	tenant  pdid.Id

	invalidate, suspend func()
}

func bothRosters(t *testing.T) []rosterUnder {
	t.Helper()

	em := newEmbedded(t)
	e := newExternal(t)

	return []rosterUnder{
		{
			name: "in this process", dial: em.Dial, as: em.As, account: em.Kim, tenant: em.Dir,
			invalidate: func() { em.SignOutEverywhere(t, em.Kim) },
			suspend:    func() { em.Suspend(t, em.Kim) },
		},
		{
			name: "of its own", dial: e.Dial, as: e.As, account: e.Kim, tenant: e.Acme,
			invalidate: func() { e.SignOutEverywhere(t, e.Kim) },
			suspend:    func() { e.Suspend(t, e.Kim) },
		},
	}
}

// asking is `as` with a read of the directory before it, as an app that looks
// its directory up before each call does: something an account's call can be
// cut short at before it asks roster about the account.
func asking(conn grpc.ClientConnInterface, as func(ctx context.Context) (context.Context, error), tenant pdid.Id) func(ctx context.Context) (context.Context, error) {
	return func(ctx context.Context) (context.Context, error) {
		ctx, err := as(ctx)
		if err != nil {
			return nil, err
		}
		_, err = rstr.NewTenantServiceClient(conn).Get(ctx, rstr.TenantGetRequest_builder{
			Ref:    rstr.TenantRef_builder{Id: tenant.Bytes()}.Build(),
			Select: rstr.TenantSelect_builder{Alias: proto.Bool(true)}.Build(),
		}.Build())

		return ctx, err
	}
}

func accounts(t *testing.T, c standing.Config) *standing.Accounts {
	t.Helper()
	a, err := standing.New(c)
	require.NoError(t, err)

	return a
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
