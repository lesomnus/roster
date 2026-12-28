package reach_test

import (
	"context"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/rstr"
)

// follow runs [reach.Holders.Follow] until the test ends.
func follow(t *testing.T, h *reach.Holders) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		_ = h.Follow(ctx)
	}()
}

// scripted is a roster whose stream sends what the test hands it, once it has
// said it listens.
type scripted struct {
	rstr.UnimplementedSyncServiceServer
	events chan *rstr.SyncEvent
}

func (s *scripted) Watch(_ *rstr.SyncWatchRequest, out grpc.ServerStreamingServer[rstr.SyncEvent]) error {
	if err := out.SendHeader(nil); err != nil {
		return err
	}
	for {
		select {
		case <-out.Context().Done():
			return nil
		case v := <-s.events:
			if err := out.Send(v); err != nil {
				return err
			}
		}
	}
}

// reaching is what a scripted roster answers of what somebody may call:
// whatever `may` holds, and a count of the askings.
type reaching struct {
	rstr.UnimplementedHolderServiceServer
	asked            atomic.Int32
	may              []string
	started, expired *timestamppb.Timestamp
}

func (r *reaching) Reaches(_ context.Context, req *rstr.HolderReachesRequest) (*rstr.HolderReachesResponse, error) {
	r.asked.Add(1)
	return rstr.HolderReachesResponse_builder{Everywhere: r.may, DateStarted: r.started, DateExpired: r.expired}.Build(), nil
}

// newScripted serves a [scripted] roster on a listener in memory, and dials it.
func newScripted(t *testing.T, r *reaching) (*scripted, *grpc.ClientConn) {
	t.Helper()
	s := &scripted{events: make(chan *rstr.SyncEvent)}
	g := grpc.NewServer()
	rstr.RegisterSyncServiceServer(g, s)
	rstr.RegisterHolderServiceServer(g, r)
	lis := bufconn.Listen(1 << 20)
	go func() { _ = g.Serve(lis) }()
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("passthrough:///scripted",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	return s, conn
}

// send hands the stream an event, and returns once it is sent.
func (s *scripted) send(t *testing.T, v *rstr.SyncEvent) {
	t.Helper()
	select {
	case s.events <- v:
	case <-time.After(10 * time.Second):
		t.Fatal("nobody is listening to the stream")
	}
}

// TestAnEventAboutNobodyIsPassedBy: an event with no holder is about nobody,
// and is passed by without a line, so that roster may one day send one as a
// sign of life on an idle stream and no follower built on this release
// complains of it; it was a warning. An event that names somebody this does
// not read as an identifier is still one.
func TestAnEventAboutNobodyIsPassedBy(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	r := &reaching{may: []string{get}}
	s, conn := newScripted(t, r)
	l := &logs{}
	c := &clock{now: time.Now()}
	h := holders(t, reach.Config{Conn: conn, As: func(ctx context.Context) (context.Context, error) { return ctx, nil },
		Log: slog.New(slog.NewTextHandler(l, nil)), Now: c.Now})
	follow(t, h)

	someone := pdid.New(pdid.Domain(2))
	x.NoError(h.May(ctx, someone, get))
	x.Equal(int32(1), r.asked.Load())
	s.send(t, rstr.SyncEvent_builder{}.Build())
	s.send(t, rstr.SyncEvent_builder{Holder: []byte("not an identifier")}.Build())
	s.send(t, rstr.SyncEvent_builder{Holder: someone.Bytes()}.Build())
	// Read in the order they were sent: once the unreadable one's line is
	// there, the one about nobody has been read and said nothing. Not told
	// by `asked`, which a follower forgetting what it held when the stream
	// began to listen moves too, whenever that lands beside the first `May`.
	x.Eventually(func() bool { return strings.Count(l.String(), "level=WARN") >= 1 }, 10*time.Second, 10*time.Millisecond,
		"the event that names somebody unreadable was not read")
	x.Eventually(func() bool { return h.May(ctx, someone, get) == nil && r.asked.Load() >= 2 }, 10*time.Second, 10*time.Millisecond,
		"the event about somebody was not heard")
	x.Equal(1, strings.Count(l.String(), "level=WARN"), "a line for the one that names somebody unreadable, and none for nobody:\n%s", l.String())
}

// TestATenantsNamesChangingIsNoNewsOfAnybody: roster says a tenant's names
// changed as an event about nobody (`SYNC_REASON_NAMES`). Nothing kept of
// anybody is dropped for it, and nothing is said of it.
func TestATenantsNamesChangingIsNoNewsOfAnybody(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	r := &reaching{may: []string{get}}
	s, conn := newScripted(t, r)
	l := &logs{}
	h := holders(t, reach.Config{Conn: conn, As: func(ctx context.Context) (context.Context, error) { return ctx, nil },
		Log: slog.New(slog.NewTextHandler(l, nil)), Now: (&clock{now: time.Now()}).Now})
	follow(t, h)

	// An event whose line says it was read: once it is there, the stream
	// listened and what it forgot then is forgotten.
	warned := func(n int) {
		t.Helper()
		s.send(t, rstr.SyncEvent_builder{Holder: []byte("not an identifier")}.Build())
		x.Eventually(func() bool { return strings.Count(l.String(), "level=WARN") >= n }, 10*time.Second, 10*time.Millisecond,
			"the stream was not read")
	}
	warned(1)

	someone := pdid.New(pdid.Domain(2))
	x.NoError(h.May(ctx, someone, get))
	x.True(h.Kept(someone))
	s.send(t, rstr.SyncEvent_builder{
		Tenant: pdid.New(pdid.Domain(1)).Bytes(), Reason: rstr.SyncReason_SYNC_REASON_NAMES, DateSent: timestamppb.Now(),
	}.Build())
	warned(2)

	x.True(h.Kept(someone), "a tenant's names changing dropped what was kept of somebody")
	x.Equal(2, strings.Count(l.String(), "level=WARN"), "a line for a tenant's names:\n%s", l.String())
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

// A denial from before the start must not last beyond it, and a grant must
// stop at the end, even while cached and without an event.
func TestCachedGrantsStopAtTheAccountDeadline(t *testing.T) {
	x := require.New(t)
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(time.Second)
	r := &reaching{may: []string{get}, started: timestamppb.New(start), expired: timestamppb.New(end)}
	_, conn := newScripted(t, r)
	c := &clock{now: start.Add(-time.Microsecond)}
	h := holders(t, reach.Config{Conn: conn, As: func(ctx context.Context) (context.Context, error) { return ctx, nil }, Now: c.Now})
	who := pdid.New(pdid.Domain(2))
	ctx := t.Context()
	x.ErrorIs(h.May(ctx, who, get), reach.ErrDenied)
	x.Equal(int32(1), r.asked.Load())
	c.now = start
	x.NoError(h.May(ctx, who, get))
	x.Equal(int32(2), r.asked.Load(), "ask again for grants at the start")
	c.now = end.Add(-time.Microsecond)
	x.NoError(h.May(ctx, who, get))
	c.now = end
	x.ErrorIs(h.May(ctx, who, get), reach.ErrDenied)
	got, err := h.Reach(ctx, who)
	x.NoError(err)
	x.Empty(got.Everywhere)
	x.Equal(int32(2), r.asked.Load(), "a known cutoff works even if roster is unavailable")
}
