package standing_test

import (
	"context"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authoidc"

	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

// A real Schedule updates the app's view. Time passing then closes a cached
// session even if nobody writes the row or sends another event.
func TestTheAppHearsAScheduleAndEnforcesItWithoutAnotherWrite(t *testing.T) {
	x := require.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	e := newExternal(t)
	conn := e.Dial(t)
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	end := start.Add(2 * time.Hour)
	clk := &clock{now: end.Add(-time.Microsecond)}
	a := accounts(t, standing.Config{Conn: conn, As: e.As, Now: clk.Now})
	got := follow(t, a)
	e.Listening(t)
	x.NoError(a.Held(ctx, e.Kim, start))
	h := rstr.NewHolderServiceClient(conn)
	as := auth.BearerProvider(e.Admin).Provide(ctx)
	ref := rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build()
	old, err := h.Get(as, rstr.HolderGetRequest_builder{
		Ref: ref, Select: rstr.HolderSelect_builder{DateUpdated: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	version := old.GetDateUpdated()
	schedule := func(until time.Time) error {
		row, err := h.Schedule(as, rstr.HolderScheduleRequest_builder{
			Ref: ref, DateUpdated: version,
			DateStarted: timestamppb.New(start), DateExpired: timestamppb.New(until),
		}.Build())
		if err == nil {
			version = row.GetDateUpdated()
		}
		return err
	}
	v := heard(t, got, e.Kim, func() error { return schedule(end) }, func(v standing.Standing) bool { return v.Expired.Equal(end) })
	x.Equal(start, v.Started)
	x.True(v.Since().IsZero(), "a future deadline is no sign-out")
	in := relying.Session(a)
	identity := authoidc.PageSignedIn{IdToken: &oidc.IDToken{Subject: e.Kim.String()}}
	_, err = in(ctx, identity)
	x.NoError(err)
	x.NoError(a.Held(ctx, e.Kim, start))
	clk.Add(time.Microsecond)
	x.ErrorIs(a.Held(ctx, e.Kim, start), standing.ErrRefused)
	_, err = in(ctx, identity)
	x.Error(err, "a fresh sign-in is refused too")

	// Roster itself is still before the old end, so an extension keeps the
	// session. The follower drops the denial immediately, within HeldTtl.
	later := end.Add(time.Hour)
	heard(t, got, e.Kim, func() error { return schedule(later) }, func(v standing.Standing) bool { return v.Expired.Equal(later) })
	x.NoError(a.Held(ctx, e.Kim, start))

	// The first write this new stream hears clears both stamps. A client
	// that saw the old deadline through Get must be able to cancel it.
	asApp, err := e.As(ctx)
	x.NoError(err)
	stream, err := rstr.NewSyncServiceClient(conn).Watch(asApp, rstr.SyncWatchRequest_builder{}.Build())
	x.NoError(err)
	_, err = stream.Header()
	x.NoError(err)
	fresh, err := h.Schedule(as, rstr.HolderScheduleRequest_builder{Ref: ref, DateUpdated: version, Clear: true}.Build())
	x.NoError(err)
	ev, err := stream.Recv()
	x.NoError(err)
	x.Equal(e.Kim.Bytes(), ev.GetHolder())
	x.Equal(rstr.SyncReason_SYNC_REASON_WINDOW, ev.GetReason())
	x.Nil(ev.GetDateStarted())
	x.Nil(ev.GetDateExpired())
	x.NotNil(ev.GetDateUpdated())
	x.True(proto.Equal(fresh.GetDateUpdated(), ev.GetDateUpdated()))
}
