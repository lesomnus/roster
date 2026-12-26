package tenancy_test

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/tenancy"
)

// The shapes, by what [tenancy.MethodsOf] reads of them: which is set, and
// the key's prefix.
var (
	manyShape = tenancy.Config{Key: rstr.PrefixDeployment}
	oneShape  = tenancy.Config{Key: rstr.PrefixDeployment, Tenant: "acme"}
	ownShape  = tenancy.Config{Key: rstr.PrefixTenant}
	keysShape = tenancy.Config{Keys: map[string]string{"acme": rstr.PrefixTenant}}
)

func TestEachCallToRosterIsBoundedThoughTheCallersContextIsNot(t *testing.T) {
	x := require.New(t)
	tenancy.ShortenCallWait(t, 50*time.Millisecond)

	// A roster that takes the call and says nothing.
	silent := grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		<-ctx.Done()
		return status.FromContextError(ctx.Err()).Err()
	})
	conn, err := grpc.NewClient("passthrough:///nowhere", grpc.WithTransportCredentials(insecure.NewCredentials()), silent)
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })
	ten, err := tenancy.New(tenancy.Config{Conn: conn, Key: rstr.PrefixDeployment + "x", Tenant: "acme"})
	x.NoError(err)

	_, err = ten.Serves(context.Background())
	x.Equal(codes.DeadlineExceeded, status.Code(err))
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
