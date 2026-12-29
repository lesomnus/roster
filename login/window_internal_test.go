package login

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/rstr"
)

func TestOnlyTheCurrentWindowCanHaveHydraForgetSomebody(t *testing.T) {
	x := require.New(t)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	who := pdid.MustParse("01a1e3ea-730d-8bd1-9e02-13e12bd9722b")
	o := newSignOuts(start)
	one, two := start.Add(time.Hour), start.Add(2*time.Hour)
	o.schedule(who, start, one, false)
	o.schedule(who, start.Add(time.Second), two, true)
	o.schedule(who, start, one, false) // an older read finished after the change event
	due, next := o.due(one)
	x.Empty(due)
	x.Equal(time.Hour, next)

	o.schedule(who, start.Add(2*time.Second), time.Time{}, true)
	o.schedule(who, start.Add(time.Second), two, true)
	due, next = o.due(two)
	x.Empty(due)
	x.Zero(next)

	// A clear can also be the first observation on a new replica.
	other := newSignOuts(start)
	other.schedule(who, start.Add(time.Second), time.Time{}, true)
	other.schedule(who, start, one, false)
	due, next = other.due(one)
	x.Empty(due)
	x.Zero(next)
}

func TestRememberUsesWholeSecondsWithOrWithoutAnEnd(t *testing.T) {
	now := time.Now()
	a := &App{c: Config{Remember: 1500 * time.Millisecond, Now: func() time.Time { return now }}}
	me := rstr.MeGetResponse_builder{}.Build()
	require.Equal(t, time.Second, a.remember(me))
	me.SetDateExpired(timestamppb.New(now.Add(time.Hour)))
	require.Equal(t, time.Second, a.remember(me))
	me.SetDateExpired(timestamppb.New(now.Add(time.Second - 1)))
	require.Zero(t, a.remember(me))
}

func TestTheLoginAppChecksTheClockWhileExpiryIsBeingCarried(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		start := time.Now().Add(time.Second)
		end := start.Add(5 * time.Minute)
		a := &App{c: Config{Remember: time.Hour}, outs: newSignOuts(time.Now())}
		who := pdid.MustParse("01a1e3ea-730d-8bd1-9e02-13e12bd9722b")
		me := rstr.MeGetResponse_builder{
			DateStarted: timestamppb.New(start),
			DateExpired: timestamppb.New(end),
			DateUpdated: timestamppb.Now(),
		}.Build()
		asked := make(chan string, 2)
		result := make(chan error)
		go a.outs.carry(ctx, func(ctx context.Context, id string) error {
			asked <- id
			select {
			case <-ctx.Done():
				return ctx.Err()
			case err := <-result:
				return err
			}
		})
		x.True(a.eligible(who, rstr.MeGetResponse_builder{}.Build()))
		x.False(a.eligible(who, me))
		time.Sleep(time.Second)
		x.True(a.eligible(who, me))
		x.Equal(5*time.Minute, a.remember(me))
		time.Sleep(5*time.Minute - time.Nanosecond)
		x.True(a.eligible(who, me))
		x.Zero(a.remember(me), "a subsecond remember_for would mean the issuer's default")
		synctest.Wait()
		x.Empty(asked)

		time.Sleep(time.Nanosecond)
		synctest.Wait()
		x.Len(asked, 1)
		x.Equal(who.String(), <-asked)
		x.False(a.eligible(who, me), "a blocked revocation must not extend eligibility")
		result <- nil
		synctest.Wait()
		x.Empty(asked)
	})
}

func TestAWindowChangeRefusesAnOlderMeRead(t *testing.T) {
	x := require.New(t)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	a := &App{c: Config{Now: func() time.Time { return now }}, outs: newSignOuts(now)}
	who := pdid.MustParse("01a1e3ea-730d-8bd1-9e02-13e12bd9722b")
	earlier := rstr.MeGetResponse_builder{
		DateUpdated: timestamppb.New(now.Add(-time.Second)),
		DateExpired: timestamppb.New(now.Add(time.Hour)),
	}.Build()
	x.True(a.eligible(who, earlier))

	a.outs.schedule(who, now, now, true)
	x.False(a.eligible(who, earlier))
	due, _ := a.outs.due(now)
	x.Len(due, 1)
	x.False(a.eligible(who, earlier), "a delivered deadline still has a revision")

	// A newer revision reopens the account. Its own reads, including a
	// consent at that same revision, are good again.
	opened := rstr.MeGetResponse_builder{DateUpdated: timestamppb.New(now.Add(time.Second))}.Build()
	x.True(a.eligible(who, opened))
	x.True(a.eligible(who, opened))
	x.False(a.eligible(who, earlier))
}

type challengePath struct{ path string }

func (v *challengePath) RoundTrip(r *http.Request) (*http.Response, error) {
	v.path = r.URL.Path
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"redirect_to":"/returned"}`))}, nil
}

func TestAWindowCanEndWhileHydraSettlesAnEarlierSignOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		now := time.Now()
		who := pdid.MustParse("01a1e3ea-730d-8bd1-9e02-13e12bd9722b")
		seen := &challengePath{}
		a := &App{
			admin: admin{base: "https://issuer.example.test", client: &http.Client{Transport: seen}},
			outs:  newSignOuts(now),
		}
		me := rstr.MeGetResponse_builder{
			Id:          who.Bytes(),
			DateUpdated: timestamppb.New(now),
			DateExpired: timestamppb.New(now.Add(time.Second)),
		}.Build()
		x.True(a.eligible(who, me))
		a.outs.hear(who, now)
		due, _ := a.outs.due(now)
		x.Len(due, 1)
		go func() {
			time.Sleep(time.Second)
			a.outs.answered(t.Context(), due[0], nil)
		}()

		v, err := a.checkLogin(t.Context(), &tenant{}, "client", me)
		x.NoError(err)
		_, accepted, err := a.acceptLogin(t.Context(), "c1", v, nil)
		x.False(accepted)
		x.NoError(err)
		x.Equal(now.Add(time.Second), time.Now())
		x.Equal("/admin/oauth2/auth/requests/login/reject", seen.path)
	})
}
