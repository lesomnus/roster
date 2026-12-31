package relying_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/pdpb"
	"github.com/lesomnus/roster/relying"
)

type countTokens struct {
	grpc.ClientConnInterface
	n atomic.Int64
}

func (c *countTokens) Invoke(ctx context.Context, method string, in, out any, opts ...grpc.CallOption) error {
	if method == pdpb.TokenService_Introspect_FullMethodName {
		c.n.Add(1)
	}
	return c.ClientConnInterface.Invoke(ctx, method, in, out, opts...)
}

func (c *countTokens) observe(cfg *relying.ApiConfig) {
	c.ClientConnInterface = cfg.Conn
	cfg.Conn = c
}

func TestTheAppBoundsKeyIntrospection(t *testing.T) {
	for _, test := range []struct {
		name                    string
		policy                  *relying.KeyCache
		success, refused, retry time.Duration
	}{
		{"default", nil, 30 * time.Second, 30 * time.Second, 5 * time.Second},
		{"every call", &relying.KeyCache{}, 0, 0, 0},
		{"only successes", &relying.KeyCache{Success: 5 * time.Second}, 5 * time.Second, 0, 0},
		{"different lifetimes", &relying.KeyCache{Success: 5 * time.Second, Refused: 2 * time.Second, Retry: time.Second}, 5 * time.Second, 2 * time.Second, time.Second},
	} {
		t.Run(test.name, func(t *testing.T) {
			counter := new(countTokens)
			v := newTerminal(t, counter.observe, func(c *relying.ApiConfig) { c.KeyCache = test.policy })
			if test.policy != nil {
				test.policy.Success = time.Hour
			} // The handler took a copy.
			check := func(key string, ttl time.Duration, want error) {
				t.Helper()
				call := func(n int64) {
					t.Helper()
					_, err := v.call(key)
					require.ErrorIs(t, err, want)
					require.Equal(t, n, counter.n.Load())
				}
				counter.n.Store(0)
				call(1)
				if ttl > 0 {
					v.now = v.now.Add(ttl - time.Nanosecond)
					call(1)
					v.now = v.now.Add(time.Nanosecond)
				}
				call(2)
			}
			check(v.e.KeyFor(t, v.e.Kim, reads), test.success, nil)
			check("rt_missing", test.refused, auth.ErrUnknownToken)
			v.conn.away.Store(true)
			check("rt_unavailable", test.retry, auth.ErrUnavailable)
		})
	}
}

func TestKeyCacheRefusesNegativeDurations(t *testing.T) {
	v := newTerminal(t)
	for _, policy := range []relying.KeyCache{{Success: -1}, {Refused: -1}, {Retry: -1}} {
		_, err := relying.Api(t.Context(), relying.ApiConfig{Conn: v.conn, As: v.e.As, KeyCache: &policy})
		require.ErrorContains(t, err, "KeyCache")
	}
}
