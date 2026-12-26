package standing_test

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
	"google.golang.org/grpc/metadata"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/standing"
)

// TestAStandingIsTheFourFactsAndWhenTheyBegan: a session is good when it began
// after the last time everything issued was voided, and while nothing shuts the
// account out -- suspended, erased, or a directory closed.
func TestAStandingIsTheFourFactsAndWhenTheyBegan(t *testing.T) {
	x := require.New(t)
	now := time.Now()

	x.True(standing.Standing{}.Good(now), "nothing ever happened to them")
	x.True(standing.Standing{}.Since().IsZero())

	signedOut := standing.Standing{Invalidated: now}
	x.False(signedOut.Good(now.Add(-time.Second)), "a session from before signing out everywhere")
	x.True(signedOut.Good(now), "and one from the moment of it, or after")

	for name, v := range map[string]standing.Standing{
		"suspended": {Disabled: now.Add(-time.Hour)},
		"erased":    {Erased: now.Add(-time.Hour)},
		"closed":    {Closed: now.Add(-time.Hour)},
	} {
		x.False(v.Good(now), "%s, and a session that began after it", name)
	}

	x.Equal(now, standing.Standing{Invalidated: now.Add(-time.Hour), Disabled: now, Closed: now.Add(-time.Minute)}.Since(), "the latest of them")
}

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
// and never answers is one that could not be asked, within HeldWait of each
// asking, and is kept as one for HeldRetry. Asked with nothing of the
// package's own to end it, every call waited out its caller's whole deadline
// and answered that the call ended before roster answered, and kept nothing,
// so the next call waited again; right is ErrUnreachable, and no asking.
func TestARosterThatDoesNotAnswerCouldNotBeAsked(t *testing.T) {
	x := require.New(t)
	standing.ShortenHeldWait(t, 200*time.Millisecond)
	c := &counting{}
	conn, err := grpc.NewClient(silentRoster(t), grpc.WithTransportCredentials(insecure.NewCredentials()), c.option())
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })
	clk := &clock{now: time.Now()}
	a := accounts(t, standing.Config{Conn: conn, As: func(ctx context.Context) (context.Context, error) {
		return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer rk_x"), nil
	}, Now: clk.Now})
	kim := pdid.New(pdid.Domain(2))

	// The caller's own deadline is long, and is a bound on a test that fails.
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	x.ErrorIs(a.Held(ctx, kim, time.Now()), standing.ErrUnreachable)
	x.NoError(ctx.Err(), "the caller's own time was not what ended it")
	asked := c.asked.Load()
	x.ErrorIs(a.Held(ctx, kim, time.Now()), standing.ErrUnreachable)
	x.Equal(asked, c.asked.Load(), "asked again within HeldRetry")

	_, err = a.StandingOf(ctx, kim)
	x.ErrorIs(err, standing.ErrUnreachable)
	_, err = a.Addresses(ctx, kim)
	x.ErrorIs(err, standing.ErrUnreachable)
}

func accounts(t *testing.T, c standing.Config) *standing.Accounts {
	t.Helper()
	a, err := standing.New(c)
	require.NoError(t, err)

	return a
}

// counting counts every call made on a connection.
type counting struct{ asked atomic.Int32 }

func (c *counting) option() grpc.DialOption {
	return grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, res any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		c.asked.Add(1)
		return invoke(ctx, method, req, res, cc, opts...)
	})
}

// clock is the time a test began, which does not move.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }
