package person_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/person"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

// newExternal is a roster deployment of its own with the app installed into
// acme with [person.Methods] ([rostertest.NewExternal]).
func newExternal(t *testing.T) *rostertest.External {
	t.Helper()
	return rostertest.NewExternal(t, rostertest.Allow(person.Methods...))
}

// newEmbedded is roster in the app's own process, with the app's holder
// holding [person.Methods] there ([rostertest.NewEmbedded]).
func newEmbedded(t *testing.T) *rostertest.Embedded {
	t.Helper()
	return rostertest.NewEmbedded(t, rostertest.Allow(person.Methods...))
}

// holders is the server a test writes people through, in the process.
type holders interface {
	Holder() rstr.HolderServiceServer
}

// rosterUnder is one of the two places an app's people can be -- roster in its
// own process, or one of its own over TCP with the key it gave -- with the
// tenant they are in and the server that writes them.
type rosterUnder struct {
	name    string
	dial    func(t testing.TB, opts ...grpc.DialOption) *grpc.ClientConn
	as      func(ctx context.Context) (context.Context, error)
	tenant  pdid.Id
	kim     pdid.Id
	ungated holders
}

func bothRosters(t *testing.T) []rosterUnder {
	t.Helper()
	em := newEmbedded(t)
	e := newExternal(t)

	return []rosterUnder{
		{name: "in this process", dial: em.Dial, as: em.As, tenant: em.Dir, kim: em.Kim, ungated: em.Server.Ungated},
		{name: "of its own", dial: e.Dial, as: e.As, tenant: e.Acme, kim: e.Kim, ungated: e.Server.Ungated},
	}
}

// someone is somebody new in a tenant, added with `name` and `profile`.
func someone(t testing.TB, s holders, tenant pdid.Id, alias, name string, profile *rstr.Profile) pdid.Id {
	t.Helper()
	v, err := s.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{
		Tenant:  rstr.TenantRef_builder{Id: tenant.Bytes()}.Build(),
		Alias:   alias,
		Name:    name,
		Profile: profile,
	}.Build())
	require.NoError(t, err)
	id, err := pdid.From(v.GetId())
	require.NoError(t, err)

	return id
}

// rename writes somebody's profile whole, as every write that renames
// somebody does (`HolderService/Update`).
func rename(t testing.TB, s holders, who pdid.Id, profile *rstr.Profile) {
	t.Helper()
	ref := rstr.HolderRef_builder{Id: who.Bytes()}.Build()
	v, err := s.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref:    ref,
		Select: rstr.HolderSelect_builder{DateUpdated: proto.Bool(true)}.Build(),
	}.Build())
	require.NoError(t, err)
	_, err = s.Holder().Update(t.Context(), rstr.HolderUpdateRequest_builder{
		Ref: ref, DateUpdated: v.GetDateUpdated(), Profile: profile,
	}.Build())
	require.NoError(t, err)
}

func people(t *testing.T, c person.Config) *person.People {
	t.Helper()
	p, err := person.New(c)
	require.NoError(t, err)

	return p
}

// asking is roster as the app asks it, over a connection of its own: one that
// counts every asking of `HolderService/Get` and keeps what each asked,
// answers none while roster is `down`, and ends the call that asks when `cut`
// says to -- as a page left half loaded ends it.
type asking struct {
	asked atomic.Int32
	down  atomic.Bool
	cut   atomic.Pointer[context.CancelFunc]

	mu  sync.Mutex
	got []*rstr.HolderGetRequest
}

func (a *asking) option() grpc.DialOption {
	return grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, res any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		if method == rstr.HolderService_Get_FullMethodName {
			a.asked.Add(1)
			a.mu.Lock()
			a.got = append(a.got, proto.Clone(req.(*rstr.HolderGetRequest)).(*rstr.HolderGetRequest))
			a.mu.Unlock()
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

func (a *asking) requests() []*rstr.HolderGetRequest {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]*rstr.HolderGetRequest(nil), a.got...)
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
