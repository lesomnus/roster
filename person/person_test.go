package person_test

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/person"
)

// silentRoster is a listener that takes every connection and says nothing on
// it: a roster frozen, or a path that drops what it carries without closing.
func silentRoster(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	var mu sync.Mutex
	var conns []net.Conn
	t.Cleanup(func() {
		l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()

	return l.Addr().String()
}

// TestARosterThatDoesNotAnswerCouldNotBeAsked: a roster that takes the call
// and never answers is one that could not be asked, within Wait of each
// asking, and is kept as one for Retry -- not a page waiting out its caller's
// whole deadline for a name.
func TestARosterThatDoesNotAnswerCouldNotBeAsked(t *testing.T) {
	x := require.New(t)
	person.ShortenWait(t, 200*time.Millisecond)
	a := &asking{}
	conn, err := grpc.NewClient(silentRoster(t), grpc.WithTransportCredentials(insecure.NewCredentials()), a.option())
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })
	p := people(t, person.Config{Conn: conn, As: func(ctx context.Context) (context.Context, error) { return ctx, nil }})
	kim := pdid.New(pdid.Domain(2))

	// The caller's own deadline is long, and is a bound on a test that fails.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err = p.Of(ctx, kim)
	x.ErrorIs(err, person.ErrUnreachable)
	x.NoError(ctx.Err(), "the caller's own time was not what ended it")
	_, err = p.Of(ctx, kim)
	x.ErrorIs(err, person.ErrUnreachable)
	x.Equal(int32(1), a.asked.Load(), "asked again within Retry")
}

func people(t *testing.T, c person.Config) *person.People {
	t.Helper()
	p, err := person.New(c)
	require.NoError(t, err)

	return p
}

// asking counts every call made on a connection.
type asking struct{ asked atomic.Int32 }

func (a *asking) option() grpc.DialOption {
	return grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, res any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		a.asked.Add(1)
		return invoke(ctx, method, req, res, cc, opts...)
	})
}
