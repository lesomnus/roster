package standing_test

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/spin"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

// heard makes a write once and returns when the stream has said what was
// written of `who`. It is made once the follower listens
// ([rostertest.External.Listening]): a write made before roster has
// subscribed the stream is heard by nobody.
func heard(t *testing.T, got <-chan standing.Standing, who pdid.Id, write func() error, ok func(standing.Standing) bool) standing.Standing {
	t.Helper()
	require.NoError(t, write())
	deadline := time.After(10 * time.Second)
	for {
		select {
		case v := <-got:
			if v.Holder == who && ok(v) {
				return v
			}
		case <-deadline:
			t.Fatal("nothing about them came down the stream")
		}
	}
}

// follow runs [standing.Accounts.Follow] until the test ends, and is what it
// handed on.
func follow(t *testing.T, a *standing.Accounts) <-chan standing.Standing {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	got := make(chan standing.Standing, 64)
	go func() {
		defer close(done)
		_ = a.Follow(ctx, func(_ context.Context, v standing.Standing) error {
			select {
			case got <- v:
			default:
			}
			return nil
		})
	}()

	return got
}

// TestWhatRosterSaysArrivesAsItIsSaid: what roster says of an account comes
// down its stream as it is said -- signed out everywhere, suspended, erased --
// to an app with a roster of its own, and what this process knew of the
// account is dropped with it: a session held to roster is refused at once,
// not once HeldTtl is over.
func TestWhatRosterSaysArrivesAsItIsSaid(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t)
	// A clock that does not move, so that nothing known runs out on its own.
	c := &clock{now: time.Now()}
	a := accounts(t, standing.Config{Conn: e.Dial(t), As: rostertest.At(e.Key, "acme"), Now: c.Now})
	got := follow(t, a)
	e.Listening(t)

	v := heard(t, got, e.Kim, func() error {
		e.SignOutEverywhere(t, e.Kim)
		return nil
	}, func(v standing.Standing) bool { return !v.Invalidated.IsZero() })
	x.Equal(e.Acme, v.Tenant)
	x.True(v.Disabled.IsZero())
	x.True(v.Erased.IsZero())

	// Believed, and then suspended: heard, and the next call asks.
	after := time.Now().Add(time.Second)
	x.NoError(a.Held(ctx, e.Kim, after))
	v = heard(t, got, e.Kim, func() error {
		e.Suspend(t, e.Kim)
		return nil
	}, func(v standing.Standing) bool { return !v.Disabled.IsZero() })
	x.False(v.Good(time.Now()))
	x.ErrorIs(a.Held(ctx, e.Kim, after), standing.ErrRefused, "what the stream said, before HeldTtl was over")

	v = heard(t, got, e.Kim, func() error {
		e.Erase(t, e.Kim)
		return nil
	}, func(v standing.Standing) bool { return !v.Erased.IsZero() })
	x.Equal(e.Acme, v.Tenant)
}

// TestAnErasureIsHeardOfSomebodyNothingElseHappenedTo: most people's erasure
// is the first thing roster's stream hears of them since the app connected --
// nothing was written about them before -- and it is heard all the same, with
// when roster erased them (roster#104). Somebody erased in a tenant the app
// does not serve is not.
func TestAnErasureIsHeardOfSomebodyNothingElseHappenedTo(t *testing.T) {
	x := require.New(t)
	e := newExternal(t)

	// Made before the stream opens: the stream has never read them.
	quiet := e.Person(t, e.Acme, "quiet")
	elsewhere := e.Person(t, e.Beta, "elsewhere")

	got := follow(t, accounts(t, standing.Config{Conn: e.Dial(t), As: rostertest.At(e.Key, "acme")}))
	e.Listening(t)

	// The one the app may not hear of first, so that the other arriving makes
	// its absence a fact rather than a race.
	e.Erase(t, elsewhere)
	e.Erase(t, quiet)

	deadline := time.After(10 * time.Second)
	for {
		select {
		case v := <-got:
			x.NotEqual(elsewhere, v.Holder, "an erasure in a tenant the app does not serve")
			if v.Holder != quiet {
				continue
			}
			x.False(v.Erased.IsZero(), "heard, and as an erasure")
			x.Equal(e.Acme, v.Tenant)
			return
		case <-deadline:
			t.Fatal("the erasure of somebody nothing else happened to was not heard")
		}
	}
}

// TestADirectoryClosedShutsOutEveryoneInIt: roster closing the directory an
// app's accounts are in is heard as an event about each of them, with when --
// and is no session for any of them -- until roster restores it, which is
// heard too (roster#105).
func TestADirectoryClosedShutsOutEveryoneInIt(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t)
	a := accounts(t, standing.Config{Conn: e.Dial(t), As: rostertest.At(e.Key, "acme")})
	got := follow(t, a)
	as := auth.BearerProvider(e.Operator).Provide(ctx)
	tenants := rstr.NewTenantServiceClient(e.Dial(t))
	ref := rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build()
	invalidate := func() error {
		e.SignOutEverywhere(t, e.Kim)
		return nil
	}

	e.Listening(t)
	began := time.Now()
	x.NoError(a.Held(ctx, e.Kim, began))

	// The stream reads a tenant when it moves, and a tenant it had seen
	// before closing is a closing it names for everybody in it.
	was, err := tenants.Get(as, rstr.TenantGetRequest_builder{Ref: ref, Select: rstr.TenantSelect_builder{DateUpdated: proto.Bool(true)}.Build()}.Build())
	x.NoError(err)
	_, err = tenants.Update(as, rstr.TenantUpdateRequest_builder{Ref: ref, DateUpdated: was.GetDateUpdated(), Desc: proto.String("seen")}.Build())
	x.NoError(err)
	v := heard(t, got, e.Kim, func() error {
		e.Close(t, e.Acme)
		return nil
	}, func(v standing.Standing) bool { return !v.Closed.IsZero() })
	x.Equal(e.Acme, v.Tenant)
	x.True(v.Disabled.IsZero(), "a directory closing is not its people suspended")
	x.False(v.Good(time.Now()))
	x.Error(a.Held(ctx, e.Kim, began), "a session in a closed directory")

	e.Reopen(t, e.Acme)
	v = heard(t, got, e.Kim, invalidate, func(v standing.Standing) bool { return v.Closed.IsZero() })
	x.True(v.Disabled.IsZero())
	x.NoError(a.Held(ctx, e.Kim, time.Now()), "a session again, once it is restored")
}

// TestAClosedDirectoryIsTheFourthFactToAKeyOutsideIt: asked as a holder in a
// closed directory, roster answers nothing at all, which is a roster that will
// not answer; asked by a deployment key as itself, from outside every tenant,
// the closing is read with the other three, as the stream reads it.
func TestAClosedDirectoryIsTheFourthFactToAKeyOutsideIt(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t)
	e.Close(t, e.Acme)

	inside := accounts(t, standing.Config{Conn: e.Dial(t), As: rostertest.At(e.Key, "acme")})
	_, err := inside.StandingOf(ctx, e.Kim)
	x.Error(err)
	x.NotErrorIs(err, standing.ErrNoPerson, "a closed directory is not its people gone")
	x.ErrorIs(inside.Held(ctx, e.Kim, time.Now()), standing.ErrUnreachable)

	box := e.Config
	box.Client.As = "admin" // who `init` made: a key minted at the box names who mints it (#284)
	reader, _, err := cli.ControlKey(ctx, &box, "reader", "", []string{rstr.HolderService_Get_FullMethodName}, nil)
	x.NoError(err)
	outside := accounts(t, standing.Config{Conn: e.Dial(t), As: rostertest.Bearer(reader)})
	st, err := outside.StandingOf(ctx, e.Kim)
	x.NoError(err)
	x.False(st.Closed.IsZero(), "the directory's closing")
	x.Equal(e.Acme, st.Tenant)
	x.ErrorIs(outside.Held(ctx, e.Kim, time.Now()), standing.ErrRefused)
}

// TestAStreamRosterRefusesIsSaidAndThenHeld: an app whose role does not hold
// `SyncService/Watch` is refused roster's stream. That is said once, as an
// error, with what to do -- and doing it is noticed without a restart.
func TestAStreamRosterRefusesIsSaidAndThenHeld(t *testing.T) {
	x := require.New(t)
	e := newExternal(t)
	role(t, e, slices.DeleteFunc(slices.Clone(methods), func(m string) bool { return m == rstr.SyncService_Watch_FullMethodName }))

	l := &logs{}
	a := accounts(t, standing.Config{
		Conn: e.Dial(t), As: rostertest.At(e.Key, "acme"),
		Log:     slog.New(slog.NewTextHandler(l, nil)),
		Refused: 300 * time.Millisecond,
	})
	got := follow(t, a)

	x.Eventually(func() bool { return strings.Contains(l.String(), "roster role patch") }, 10*time.Second, 20*time.Millisecond)
	x.Contains(l.String(), "level=ERROR")
	x.NotContains(l.String(), "level=WARN", "a refusal is not a stream that dropped")

	role(t, e, methods)
	e.Listening(t)
	heard(t, got, e.Kim, func() error {
		e.SignOutEverywhere(t, e.Kim)
		return nil
	}, func(v standing.Standing) bool { return !v.Invalidated.IsZero() })
}

// TestARosterThatPublishesNothingIsSaidOnce: a roster an app runs in its own
// process with no broker has no stream -- and says so, which is said
// once as an error and asked about again only after Refused, rather than as a
// stream that keeps dropping.
func TestARosterThatPublishesNothingIsSaidOnce(t *testing.T) {
	x := require.New(t)
	em := newEmbedded(t)

	l := &logs{}
	follow(t, accounts(t, standing.Config{Conn: em.Dial(t), As: em.As, Log: slog.New(slog.NewTextHandler(l, nil))}))

	x.Eventually(func() bool { return strings.Contains(l.String(), "watch.broker") }, 10*time.Second, 20*time.Millisecond)
	x.Contains(l.String(), "level=ERROR")
	time.Sleep(200 * time.Millisecond)
	x.Equal(1, strings.Count(l.String(), "level=ERROR"), "said once, and not asked again within Refused")
	x.NotContains(l.String(), "level=WARN")
}

// dropping is a connection whose streams the test can end, as a network does.
type dropping struct {
	mu     sync.Mutex
	opened int
	drop   []context.CancelFunc
}

func (d *dropping) option() grpc.DialOption {
	return grpc.WithStreamInterceptor(func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		ctx, cancel := context.WithCancel(ctx)
		d.mu.Lock()
		d.opened++
		d.drop = append(d.drop, cancel)
		d.mu.Unlock()
		return streamer(ctx, desc, cc, method, opts...)
	})
}

func (d *dropping) opens() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.opened
}

func (d *dropping) cut() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, f := range d.drop {
		f()
	}
}

// TestAStreamOpenedAgainForgetsWhatWasKnown: a stream that ended missed
// things, so when it is open again nothing known before is believed -- here, a
// suspension written where no stream hears it, while the stream was down.
func TestAStreamOpenedAgainForgetsWhatWasKnown(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t)
	d := &dropping{}
	c := &clock{now: time.Now()}
	a := accounts(t, standing.Config{Conn: e.Dial(t, d.option()), As: rostertest.At(e.Key, "acme"), Now: c.Now})
	got := follow(t, a)
	e.Listening(t)

	heard(t, got, e.Kim, func() error {
		e.SignOutEverywhere(t, e.Kim)
		return nil
	}, func(v standing.Standing) bool { return !v.Invalidated.IsZero() })
	after := time.Now().Add(time.Second)
	x.NoError(a.Held(ctx, e.Kim, after))

	// Through roster's own server, which publishes nothing: no stream says it.
	_, err := e.Server.Ungated.Holder().Disable(ctx, rstr.HolderDisableRequest_builder{Ref: rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build()}.Build())
	x.NoError(err)
	x.NoError(a.Held(ctx, e.Kim, after), "believed, as nothing said otherwise and the clock has not moved")

	d.cut()
	x.Eventually(func() bool { return d.opens() > 1 }, 10*time.Second, 20*time.Millisecond, "opened again")
	x.Eventually(func() bool { return errors.Is(a.Held(ctx, e.Kim, after), standing.ErrRefused) }, 10*time.Second, 20*time.Millisecond,
		"what was known before the stream was open again")
}

// TestTheFollowerIsALoopEveryProcessRuns: the follower is a named loop, and
// marked to run in every process -- again, as the manual's line marks it --
// it runs in one that holds no lease, which is each process but one, under
// `spin.lease`: marking it twice changes nothing.
func TestTheFollowerIsALoopEveryProcessRuns(t *testing.T) {
	x := require.New(t)
	e := newExternal(t)
	a := accounts(t, standing.Config{Conn: e.Dial(t), As: rostertest.At(e.Key, "acme")})

	got := make(chan standing.Standing, 64)
	loop := a.Follower("test.roster-stream", func(_ context.Context, v standing.Standing) error {
		select {
		case got <- v:
		default:
		}
		return nil
	})
	n, ok := loop.(spin.Named)
	x.True(ok)
	x.Equal("test.roster-stream", n.SpinName())

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- spin.Run(ctx, slices.Values([]spin.Spinner{spin.InEveryProcess(loop)}), spin.WithLease(spin.Nowhere()))
	}()
	t.Cleanup(func() {
		stop()
		x.NoError(<-done, "the loop stopped as asked")
	})

	e.Listening(t)
	heard(t, got, e.Kim, func() error {
		e.SignOutEverywhere(t, e.Kim)
		return nil
	}, func(v standing.Standing) bool { return !v.Invalidated.IsZero() })
}

// TestWhatSomebodyMayCallIsNoNewsOfTheirStanding: roster's stream says when
// what somebody may call may have changed (`SYNC_REASON_REACH`), which is
// `reach`'s to act on. None of the four facts on such an event is news, so the
// follower drops nothing it knew for it and hands `on` nothing -- or a role
// edit would be a standing asked again, and `on` run, for everybody the role
// reaches.
func TestWhatSomebodyMayCallIsNoNewsOfTheirStanding(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t)
	as := rostertest.At(e.Key, "acme")
	c := &cutting{}
	a := accounts(t, standing.Config{Conn: e.Dial(t, c.option()), As: as, Now: (&clock{now: time.Now()}).Now})
	got := follow(t, a)
	op, opAs := rstr.NewHolderServiceClient(e.Dial(t)), auth.BearerProvider(e.Operator).Provide(ctx)
	canary := e.Person(t, e.Acme, "canary")
	poke := func(who pdid.Id) func() error {
		return func() error {
			e.SignOutEverywhere(t, who)
			return nil
		}
	}

	// The stream is open, and kim's standing is known.
	e.Listening(t)
	heard(t, got, e.Kim, poke(e.Kim), func(v standing.Standing) bool { return !v.Invalidated.IsZero() })
	x.NoError(a.Held(ctx, e.Kim, time.Now().Add(time.Second)))
	asked := c.asked.Load()

	// And another stream, to see what roster says: a role bound to kim, by
	// acme's administrator over the wire.
	raw, err := rstr.NewSyncServiceClient(e.Dial(t)).Watch(func() context.Context { v, _ := as(ctx); return v }(), rstr.SyncWatchRequest_builder{}.Build())
	x.NoError(err)
	md, err := raw.Header()
	x.NoError(err)
	x.NotNil(md, "the second stream never listened")
	events := make(chan *rstr.SyncEvent, 64)
	go func() {
		for {
			v, err := raw.Recv()
			if err != nil {
				return
			}
			events <- v
		}
	}()
	admin := auth.BearerProvider(e.Admin).Provide(ctx)
	role, err := rstr.NewRoleServiceClient(e.Dial(t)).Add(admin, rstr.RoleAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build(), Alias: "reader", Methods: []string{rstr.HolderService_Get_FullMethodName},
	}.Build())
	x.NoError(err)
	_, err = rstr.NewBindingServiceClient(e.Dial(t)).Add(admin, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	for v := range events {
		if string(v.GetHolder()) == string(e.Kim.Bytes()) {
			x.Equal(rstr.SyncReason_SYNC_REASON_REACH, v.GetReason(), "what roster said of kim")
			break
		}
	}

	// The follower is past it once three pokes made after it have arrived,
	// each known by the moment it wrote: the first may have been taken with
	// it, and the stream reads what it took in no order.
	for range 3 {
		res, err := op.Invalidate(opAs, rstr.HolderInvalidateRequest_builder{Ref: rstr.HolderRef_builder{Id: canary.Bytes()}.Build()}.Build())
		x.NoError(err)
		for done := false; !done; {
			select {
			case v := <-got:
				x.NotEqual(e.Kim, v.Holder, "a role bound to kim was handed on as news of their standing")
				done = v.Holder == canary && !v.Invalidated.Before(res.GetDateInvalidated().AsTime())
			case <-time.After(10 * time.Second):
				t.Fatal("the follower stopped hearing anything")
			}
		}
	}
	x.NoError(a.Held(ctx, e.Kim, time.Now().Add(time.Second)))
	x.Equal(asked, c.asked.Load(), "kim's standing was dropped, and asked again, for a role")
}

// lateRoad is a TCP path in front of roster that holds everything the client
// sends until `open` is closed: a stream's opening that is slow to reach
// roster, as it is where the stream and the calls reach different replicas.
type lateRoad struct {
	addr string
	open chan struct{}
}

func newLateRoad(t *testing.T, to string) *lateRoad {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	r := &lateRoad{addr: l.Addr().String(), open: make(chan struct{})}

	var mu sync.Mutex
	var conns []net.Conn
	keep := func(c net.Conn) {
		mu.Lock()
		defer mu.Unlock()
		conns = append(conns, c)
	}
	t.Cleanup(func() {
		l.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	pipe := func(dst, src net.Conn, held bool) {
		buf := make([]byte, 32<<10)
		for {
			n, err := src.Read(buf)
			if err != nil {
				return
			}
			if held {
				<-r.open
			}
			if _, err := dst.Write(buf[:n]); err != nil {
				return
			}
		}
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			keep(c)
			d, err := net.Dial("tcp", to)
			if err != nil {
				c.Close()
				continue
			}
			keep(d)
			go pipe(d, c, true)
			go pipe(c, d, false)
		}
	}()

	return r
}

// streamsApart sends the stream one way and the calls another, as a channel
// balanced over two replicas of roster does.
type streamsApart struct{ calls, streams grpc.ClientConnInterface }

func (s streamsApart) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return s.calls.Invoke(ctx, method, args, reply, opts...)
}

func (s streamsApart) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return s.streams.NewStream(ctx, desc, method, opts...)
}

// waiting is a connection that says when the follower first waits on a stream
// it opened: for its header, or for its first event.
func waiting(began chan<- struct{}) grpc.DialOption {
	var once sync.Once
	return grpc.WithStreamInterceptor(func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		s, err := streamer(ctx, desc, cc, method, opts...)
		if err != nil {
			return nil, err
		}
		return &waited{ClientStream: s, began: func() { once.Do(func() { close(began) }) }}, nil
	})
}

type waited struct {
	grpc.ClientStream
	began func()
}

func (s *waited) Header() (metadata.MD, error) {
	s.began()
	return s.ClientStream.Header()
}

func (s *waited) RecvMsg(m any) error {
	s.began()
	return s.ClientStream.RecvMsg(m)
}

// TestTheFollowerForgetsWhenTheStreamListens: what was known is forgotten
// when roster says the stream listens, and not when `Watch` returns, which is
// before roster has subscribed anything. Forgotten then, an answer asked for
// and kept in between was believed for HeldTtl over a suspension written in
// between, which no stream heard: Held answered nil with roster saying
// suspended; right is ErrRefused.
func TestTheFollowerForgetsWhenTheStreamListens(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t)
	road := newLateRoad(t, e.Addr)
	waits := make(chan struct{})
	slow, err := grpc.NewClient(road.addr, grpc.WithTransportCredentials(insecure.NewCredentials()), waiting(waits))
	x.NoError(err)
	t.Cleanup(func() { slow.Close() })

	clk := &clock{now: time.Now()}
	a := accounts(t, standing.Config{Conn: streamsApart{calls: e.Dial(t), streams: slow}, As: rostertest.At(e.Key, "acme"), Now: clk.Now})
	follow(t, a)
	select {
	case <-waits:
	case <-time.After(10 * time.Second):
		t.Fatal("the follower never opened its stream")
	}

	// Asked, and kept, while the stream's opening is on its way.
	began := time.Now()
	x.NoError(a.Held(ctx, e.Kim, began))
	e.Suspend(t, e.Kim)

	close(road.open)
	x.Eventually(func() bool { return errors.Is(a.Held(ctx, e.Kim, began), standing.ErrRefused) }, 10*time.Second, 20*time.Millisecond,
		"what was kept before the stream listened")
}

// everyProcess says whether a loop, or one it wraps, is marked to run in every
// process, as payday asks it.
func everyProcess(s spin.Spinner) bool {
	for s != nil {
		if _, ok := s.(spin.Everywhere); ok {
			return true
		}
		u, ok := s.(interface{ Unwrap() spin.Spinner })
		if !ok {
			return false
		}
		s = u.Unwrap()
	}
	return false
}

// TestFollowerIsForEveryProcess: the follower comes marked to run in every
// process, and runs in one that holds no lease as it is handed back. It came
// unmarked, for the app to mark: left so under a lease, one process heard and
// every other believed what it was told for HeldTtl, which no use of it wants.
func TestFollowerIsForEveryProcess(t *testing.T) {
	x := require.New(t)
	e := newExternal(t)
	a := accounts(t, standing.Config{Conn: e.Dial(t), As: rostertest.At(e.Key, "acme")})
	got := make(chan standing.Standing, 64)
	loop := a.Follower("test.roster-stream", func(_ context.Context, v standing.Standing) error {
		got <- v
		return nil
	})

	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- spin.Run(ctx, slices.Values([]spin.Spinner{loop}), spin.WithLease(spin.Nowhere())) }()
	t.Cleanup(func() {
		stop()
		x.NoError(<-done, "the loop stopped as asked")
	})

	e.Listening(t)
	heard(t, got, e.Kim, func() error {
		e.SignOutEverywhere(t, e.Kim)
		return nil
	}, func(v standing.Standing) bool { return !v.Invalidated.IsZero() })
	x.True(everyProcess(loop))
	n, ok := loop.(spin.Named)
	x.True(ok, "and named, as it was")
	x.Equal("test.roster-stream", n.SpinName())
}

// TestAStreamListeningIsSaid: a stream that listens is a line of the log at
// the level of information, the first time and each time one listens again
// after one ended. Nothing was said of a stream opening, so a log said a
// stream ended and never that it was back.
func TestAStreamListeningIsSaid(t *testing.T) {
	x := require.New(t)
	e := newExternal(t)
	d := &dropping{}
	l := &logs{}
	follow(t, accounts(t, standing.Config{Conn: e.Dial(t, d.option()), As: rostertest.At(e.Key, "acme"), Log: slog.New(slog.NewTextHandler(l, nil))}))
	listening := func() int {
		return strings.Count(l.String(), `level=INFO msg="standing: listening to roster's sync stream`)
	}

	e.Listening(t)
	x.Eventually(func() bool { return listening() == 1 }, 10*time.Second, 10*time.Millisecond, "the first time:\n%s", l.String())
	d.cut()
	e.Listening(t)
	x.Eventually(func() bool { return listening() == 2 }, 10*time.Second, 10*time.Millisecond, "and again:\n%s", l.String())
	x.Contains(l.String(), "again")
}

// TestTheSameEndingIsSaidOnce: a stream that ended, or that roster refused,
// is said once, with roster's own words beside the package's, and not again
// until a stream has listened in between. A refusal was said at every
// asking, and a stream refused with Unauthenticated was a warning every
// thirty seconds for as long as it lasted. The sentence for PermissionDenied
// says both things it can be, and an `As` that failed is said as that.
func TestTheSameEndingIsSaidOnce(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		x := require.New(t)
		e := newExternal(t)
		without := slices.DeleteFunc(slices.Clone(methods), func(m string) bool { return m == rstr.SyncService_Watch_FullMethodName })
		role(t, e, without)
		d := &dropping{}
		l := &logs{}
		follow(t, accounts(t, standing.Config{
			Conn: e.Dial(t, d.option()), As: rostertest.At(e.Key, "acme"),
			Log: slog.New(slog.NewTextHandler(l, nil)), Refused: 50 * time.Millisecond,
		}))
		refusals := func() int { return strings.Count(l.String(), "level=ERROR") }

		x.Eventually(func() bool { return d.opens() >= 4 }, 10*time.Second, 10*time.Millisecond)
		x.Equal(1, refusals(), "said once:\n%s", l.String())
		x.Contains(l.String(), "roster role patch")
		x.Contains(l.String(), "key's own list")
		x.Contains(l.String(), "PermissionDenied", "roster's own words beside")

		// Listening in between, and then the same refusal is said again.
		role(t, e, methods)
		e.Listening(t)
		role(t, e, without)
		d.cut()
		opens := d.opens()
		x.Eventually(func() bool { return d.opens() >= opens+3 }, 10*time.Second, 10*time.Millisecond)
		x.Equal(2, refusals(), "said again, once, after a stream listened:\n%s", l.String())
	})

	t.Run("an As that fails", func(t *testing.T) {
		x := require.New(t)
		em := newEmbedded(t)
		l := &logs{}
		var asked atomic.Int32
		mine := errors.New("no directory yet")
		follow(t, accounts(t, standing.Config{Conn: em.Dial(t), Log: slog.New(slog.NewTextHandler(l, nil)),
			As: func(context.Context) (context.Context, error) { asked.Add(1); return nil, mine }}))

		x.Eventually(func() bool { return asked.Load() >= 2 }, 10*time.Second, 10*time.Millisecond)
		x.Equal(1, strings.Count(l.String(), "level=WARN"), "said once:\n%s", l.String())
		x.Contains(l.String(), "could not be somebody at roster")
		x.Contains(l.String(), mine.Error())
	})
}
