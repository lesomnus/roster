package person_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/person"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

// TestAnAppSaysWhichRosterAndWhoItIsThere: neither is a default.
func TestAnAppSaysWhichRosterAndWhoItIsThere(t *testing.T) {
	x := require.New(t)
	conn := newEmbedded(t).Dial(t)
	as := func(ctx context.Context) (context.Context, error) { return ctx, nil }

	_, err := person.New(person.Config{As: as})
	x.ErrorContains(err, "Conn")
	_, err = person.New(person.Config{Conn: conn})
	x.ErrorContains(err, "As")
	_, err = person.New(person.Config{Conn: conn, As: as})
	x.NoError(err)
}

// TestAPersonIsWhoRosterSaysTheyAre: each field, for somebody whose profile
// says who they are and somebody with none, on either roster. With no profile
// they are called what they were added as, and have no title and no
// department.
func TestAPersonIsWhoRosterSaysTheyAre(t *testing.T) {
	for _, r := range bothRosters(t) {
		t.Run(r.name, func(t *testing.T) {
			x := require.New(t)
			ctx := t.Context()
			p := people(t, person.Config{Conn: r.dial(t), As: r.as})

			lee := someone(t, r.ungated, r.tenant, "lee", "Lee Added", rstr.Profile_builder{
				DisplayName: "Lee Shown", Title: "Engineer", Department: "Platform",
			}.Build())
			v, err := p.Of(ctx, lee)
			x.NoError(err)
			x.Equal(person.Person{
				Id: lee, Tenant: r.tenant, Alias: "lee", Name: "Lee Shown", Title: "Engineer", Department: "Platform",
			}, v)

			v, err = p.Of(ctx, r.kim)
			x.NoError(err)
			x.Equal(person.Person{Id: r.kim, Tenant: r.tenant, Alias: "kim", Name: "Kim"}, v)
		})
	}
}

// TestANameIsTheOneATokenSays: Name is the rule a token's `name` claim
// follows, which the Login App fills from what `MeService/Get` answers the
// person: the display name where there is one, and what they were added as
// where there is none. Read both ways, of somebody of each kind and of
// somebody renamed.
func TestANameIsTheOneATokenSays(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	em := newEmbedded(t)
	s := em.Roster.Own()
	shown := someone(t, s, em.Dir, "lee", "Lee Added", rstr.Profile_builder{DisplayName: "Lee Shown"}.Build())
	blank := someone(t, s, em.Dir, "max", "Max Added", rstr.Profile_builder{Title: "Engineer"}.Build())
	renamed := someone(t, s, em.Dir, "ann", "Ann Added", nil)
	rename(t, s, renamed, rstr.Profile_builder{DisplayName: "Ann Renamed"}.Build())

	p := people(t, person.Config{Conn: em.Dial(t), As: em.As})
	me := rstr.NewMeServiceClient(em.Dial(t))
	for alias, who := range map[string]pdid.Id{"lee": shown, "max": blank, "ann": renamed, "kim": em.Kim} {
		// As the person, which is how a front door asks for a token's claims.
		as := auth.PlainProvider(rstr.AtTenant(rostertest.Directory) + "/" + alias).Provide(ctx)
		token, err := me.Get(as, &rstr.MeGetRequest{})
		x.NoError(err, alias)
		v, err := p.Of(ctx, who)
		x.NoError(err, alias)
		x.Equal(token.GetName(), v.Name, alias)
		x.NotEmpty(v.Name, alias)
	}
}

// portray gives somebody a picture, and answers the row's word of it.
func portray(t testing.TB, s holders, who pdid.Id) *pdpb.EditableImage {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, 300, 300))))
	get := rstr.HolderGetRequest_builder{Ref: rstr.HolderRef_builder{Id: who.Bytes()}.Build()}.Build()
	v, err := s.Holder().Get(t.Context(), get)
	require.NoError(t, err)
	_, err = s.Holder().Portray(t.Context(), rstr.HolderPortrayRequest_builder{
		Ref: get.GetRef(), DateUpdated: v.GetDateUpdated(), Image: b.Bytes(),
	}.Build())
	require.NoError(t, err)
	v, err = s.Holder().Get(t.Context(), get)
	require.NoError(t, err)

	return v.GetPortrait()
}

// TestAPersonsPictureIsWhatTheirRowRefersTo: none for somebody with none, and
// otherwise each variant's digest, size and sides, to an app that holds
// [person.Methods] and nothing else. It is kept as the rest is, and what is
// answered is the caller's own to write to. A file that is no reference by a
// digest is left out.
func TestAPersonsPictureIsWhatTheirRowRefersTo(t *testing.T) {
	for _, r := range bothRosters(t) {
		t.Run(r.name, func(t *testing.T) {
			x := require.New(t)
			a := &asking{}
			p := people(t, person.Config{Conn: r.dial(t, a.option()), As: r.as})
			lee := someone(t, r.ungated, r.tenant, "lee", "Lee", nil)
			row := portray(t, r.ungated, lee)
			x.Len(row.GetVariants(), 2)
			want := []person.Picture{}
			for _, v := range row.GetVariants() {
				f := v.GetFile().GetRef()
				want = append(want, person.Picture{Digest: f.GetDigest(), Size: f.GetSize(), Width: v.GetWidth(), Height: v.GetHeight()})
			}
			x.Less(want[0].Width, want[1].Width)

			for range 3 {
				v, err := p.Of(t.Context(), lee)
				x.NoError(err)
				x.Equal(want, v.Portrait)
				v.Portrait[0].Digest = "written to by the caller"
			}
			x.Equal(int32(1), a.asked.Load(), "asked once")

			v, err := p.Of(t.Context(), r.kim)
			x.NoError(err)
			x.Empty(v.Portrait)

			inline := grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, res any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
				err := invoke(ctx, method, req, res, cc, opts...)
				if v, ok := res.(*rstr.Holder); ok && err == nil {
					v.GetPortrait().GetVariants()[0].SetFile(pdpb.Asset_builder{Embedded: []byte("bytes")}.Build())
				}

				return err
			})
			v, err = people(t, person.Config{Conn: r.dial(t, inline), As: r.as}).Of(t.Context(), lee)
			x.NoError(err)
			x.Equal(want[1:], v.Portrait)
		})
	}
}

// TestOnlyWhatAPersonHoldsIsAsked: one read, selecting the tenant, the alias,
// the name, the profile and the portrait's digests -- the identifier comes with every row -- and no
// more. Never the whole row.
func TestOnlyWhatAPersonHoldsIsAsked(t *testing.T) {
	x := require.New(t)
	em := newEmbedded(t)
	a := &asking{}
	p := people(t, person.Config{Conn: em.Dial(t, a.option()), As: em.As})

	_, err := p.Of(t.Context(), em.Kim)
	x.NoError(err)
	got := a.requests()
	x.Len(got, 1, "one read")
	x.True(proto.Equal(rstr.HolderSelect_builder{
		Tenant:   rstr.TenantSelect_builder{}.Build(),
		Alias:    proto.Bool(true),
		Name:     proto.Bool(true),
		Profile:  proto.Bool(true),
		Portrait: proto.Bool(true),
	}.Build(), got[0].GetSelect()), "asked for %v", got[0].GetSelect())
	x.Equal(em.Kim.Bytes(), got[0].GetRef().GetId())
}

// TestWhoSomebodyIsIsKeptForKept: two askings within Kept ask roster once, a
// rename meanwhile is not seen, and the first asking after it asks again.
// Nobody there is an answer, and kept as long.
func TestWhoSomebodyIsIsKeptForKept(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	em := newEmbedded(t)
	c := &clock{now: time.Now()}
	a := &asking{}
	p := people(t, person.Config{Conn: em.Dial(t, a.option()), As: em.As, Now: c.Now})

	v, err := p.Of(ctx, em.Kim)
	x.NoError(err)
	x.Equal("Kim", v.Name)
	rename(t, em.Roster.Own(), em.Kim, rstr.Profile_builder{DisplayName: "Kim Renamed"}.Build())
	c.Add(person.Kept - time.Second)
	v, err = p.Of(ctx, em.Kim)
	x.NoError(err)
	x.Equal("Kim", v.Name, "what roster said last, within Kept")
	x.Equal(int32(1), a.asked.Load(), "asked once")

	c.Add(2 * time.Second)
	v, err = p.Of(ctx, em.Kim)
	x.NoError(err)
	x.Equal("Kim Renamed", v.Name, "asked again once Kept is over")
	x.Equal(int32(2), a.asked.Load())

	nobody := pdid.New(pdid.Domain(2))
	_, err = p.Of(ctx, nobody)
	x.ErrorIs(err, person.ErrNoPerson)
	c.Add(person.Kept - time.Second)
	_, err = p.Of(ctx, nobody)
	x.ErrorIs(err, person.ErrNoPerson)
	x.Equal(int32(3), a.asked.Load(), "nobody, kept as long")
	c.Add(2 * time.Second)
	_, err = p.Of(ctx, nobody)
	x.ErrorIs(err, person.ErrNoPerson)
	x.Equal(int32(4), a.asked.Load())
}

// TestRecheckAsksAgainAtOnce: Recheck drops one person, for an app that
// knows better -- it renamed them itself, or standing's follower told it they
// were erased -- and nobody else.
func TestRecheckAsksAgainAtOnce(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	em := newEmbedded(t)
	a := &asking{}
	p := people(t, person.Config{Conn: em.Dial(t, a.option()), As: em.As})
	lee := someone(t, em.Roster.Own(), em.Dir, "lee", "Lee", nil)

	for _, who := range []pdid.Id{em.Kim, lee} {
		_, err := p.Of(ctx, who)
		x.NoError(err)
	}
	rename(t, em.Roster.Own(), em.Kim, rstr.Profile_builder{DisplayName: "Kim Renamed"}.Build())
	p.Recheck(em.Kim)
	v, err := p.Of(ctx, em.Kim)
	x.NoError(err)
	x.Equal("Kim Renamed", v.Name, "dropped, and asked at once")
	_, err = p.Of(ctx, lee)
	x.NoError(err)
	x.Equal(int32(3), a.asked.Load(), "and nobody else")

	em.Erase(t, lee)
	p.Recheck(lee)
	_, err = p.Of(ctx, lee)
	x.ErrorIs(err, person.ErrNoPerson, "somebody erased is nobody")
}

// TestNobodyIsNoPerson: never there, erased, or in a tenant the app cannot
// see is one answer, NotFound in the package's words.
func TestNobodyIsNoPerson(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t)
	p := people(t, person.Config{Conn: e.Dial(t), As: e.As})

	gone := someone(t, e.Server.Ungated, e.Acme, "lee", "Lee", nil)
	e.Erase(t, gone)
	elsewhere := someone(t, e.Server.Ungated, e.Beta, "max", "Max", nil)
	for name, who := range map[string]pdid.Id{"never there": pdid.New(pdid.Domain(2)), "erased": gone, "in another tenant": elsewhere} {
		_, err := p.Of(ctx, who)
		handedOn(t, err, codes.NotFound, person.ErrNoPerson)
		x.ErrorIs(err, person.ErrNoPerson, name)
	}
}

// TestAnAppsHolderIsAnsweredAsAHolderIs: the package does not decide who is a
// person. The app's own holder, which `rstr.Holder.NoPerson` would leave out
// of a directory, is answered with its alias and its name, as `app install`
// wrote them.
func TestAnAppsHolderIsAnsweredAsAHolderIs(t *testing.T) {
	x := require.New(t)
	em := newEmbedded(t)
	p := people(t, person.Config{Conn: em.Dial(t), As: em.As})
	row, err := em.Roster.Own().Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref:    rstr.HolderRef_builder{Id: em.App.Bytes()}.Build(),
		Select: rstr.HolderSelect_builder{Alias: proto.Bool(true), Name: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)

	v, err := p.Of(t.Context(), em.App)
	x.NoError(err)
	x.Equal(person.Person{Id: em.App, Tenant: em.Dir, Alias: "relying", Name: row.GetName()}, v)
}

// TestARosterThatCannotBeAskedIsNotAskedAgainForRetry: a roster that does not
// answer is ErrUnreachable, and is not asked again about the same person for
// Retry. A call that ends while roster is asked has asked nothing, and the
// next call is served.
func TestARosterThatCannotBeAskedIsNotAskedAgainForRetry(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	em := newEmbedded(t)
	c := &clock{now: time.Now()}
	a := &asking{}
	p := people(t, person.Config{Conn: em.Dial(t, a.option()), As: em.As, Now: c.Now})

	a.down.Store(true)
	_, err := p.Of(ctx, em.Kim)
	x.ErrorIs(err, person.ErrUnreachable)
	x.NotErrorIs(err, person.ErrNoPerson, "roster down is not roster saying nobody")

	a.down.Store(false)
	_, err = p.Of(ctx, em.Kim)
	x.ErrorIs(err, person.ErrUnreachable, "asked again within Retry")
	x.Equal(int32(1), a.asked.Load())
	c.Add(person.Retry)
	_, err = p.Of(ctx, em.Kim)
	x.NoError(err, "and asked again once it is over")

	// Left half loaded, while roster was asked.
	p.Recheck(em.Kim)
	cctx, leave := context.WithCancel(ctx)
	a.cut.Store(&leave)
	_, err = p.Of(cctx, em.Kim)
	x.ErrorIs(err, context.Canceled)
	x.NotErrorIs(err, person.ErrUnreachable)
	asked := a.asked.Load()
	_, err = p.Of(ctx, em.Kim)
	x.NoError(err, "the next call, which was refused for Retry when the cut was kept")
	x.Equal(asked+1, a.asked.Load())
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

// handedOn says that what was answered is the status a caller handed it would
// be answered -- `code`, with the sentence of `says` and nothing else -- and
// that `hidden`, which is roster's or the transport's, is in what the app logs
// and not in what its caller reads.
func handedOn(t *testing.T, err error, code codes.Code, says error, hidden ...string) {
	t.Helper()
	x := require.New(t)
	x.Error(err)
	x.Equal(code, status.Code(err), "%v", err)
	x.Equal(says.Error(), status.Convert(err).Message())
	for _, v := range hidden {
		x.NotContains(status.Convert(err).Message(), v)
		x.Contains(err.Error(), v, "what the app logs says everything")
	}
}

// TestWhatIsAnsweredCanBeHandedToACaller: every error is, as it is returned,
// a gRPC status of the package's choosing in the package's own words, as
// standing's are: roster refusing the app, roster away and the app's own As
// failing are each ErrUnreachable, Unavailable, with nothing of where roster
// is dialed or what it said; a call that ended is what gRPC says of its
// context. What the app logs still says everything, and the package's values,
// roster's error and the app's own are still in the chain.
func TestWhatIsAnsweredCanBeHandedToACaller(t *testing.T) {
	ctx := t.Context()

	t.Run("roster refusing the app", func(t *testing.T) {
		x := require.New(t)
		e := newExternal(t)
		stranger := people(t, person.Config{Conn: e.Dial(t), As: rostertest.Bearer("rk_nobody")})
		as, err := rostertest.Bearer("rk_nobody")(ctx)
		x.NoError(err)
		_, raw := rstr.NewHolderServiceClient(e.Dial(t)).Get(as, rstr.HolderGetRequest_builder{
			Ref: rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build(),
		}.Build())
		x.Error(raw)
		_, err = stranger.Of(ctx, e.Kim)
		handedOn(t, err, codes.Unavailable, person.ErrUnreachable, status.Convert(raw).Message())
		x.ErrorIs(err, person.ErrUnreachable)
	})

	t.Run("roster away", func(t *testing.T) {
		x := require.New(t)
		l, err := net.Listen("tcp", "127.0.0.1:0")
		x.NoError(err)
		addr := l.Addr().String()
		x.NoError(l.Close())
		conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
		x.NoError(err)
		t.Cleanup(func() { conn.Close() })
		away := people(t, person.Config{Conn: conn, As: func(ctx context.Context) (context.Context, error) { return ctx, nil }})

		_, err = away.Of(ctx, pdid.New(pdid.Domain(2)))
		handedOn(t, err, codes.Unavailable, person.ErrUnreachable, addr)
		var st interface{ GRPCStatus() *status.Status }
		x.ErrorAs(errors.Unwrap(err), &st, "roster's own error, in the chain")
	})

	t.Run("the app's own error", func(t *testing.T) {
		x := require.New(t)
		em := newEmbedded(t)
		mine := errors.New("no tenant yet")
		failing := people(t, person.Config{Conn: em.Dial(t), As: func(context.Context) (context.Context, error) { return nil, mine }})
		_, err := failing.Of(ctx, em.Kim)
		handedOn(t, err, codes.Unavailable, person.ErrUnreachable, mine.Error())
		x.ErrorIs(err, mine)
	})

	t.Run("the caller left", func(t *testing.T) {
		x := require.New(t)
		em := newEmbedded(t)
		p := people(t, person.Config{Conn: em.Dial(t), As: em.As})
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		_, err := p.Of(cctx, em.Kim)
		handedOn(t, err, codes.Canceled, context.Canceled)
		x.ErrorIs(err, context.Canceled)
		_, err = p.Of(ctx, em.Kim)
		x.NoError(err, "and nothing kept of it")
	})
}

// TestAReadOfSomebodyIsOneRowInKept: an alias and a name are personal, so
// each asking is a row of roster's access record; two askings within Kept are
// still one row, and the first after it is the second. How long an answer is
// kept is how many rows an app writes about somebody it draws.
func TestAReadOfSomebodyIsOneRowInKept(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := newExternal(t)
	c := &clock{now: time.Now()}
	p := people(t, person.Config{Conn: e.Dial(t), As: e.As, Now: c.Now})

	_, err := p.Of(ctx, e.Kim)
	x.NoError(err)
	x.Equal(1, e.Server.Access.Pending(), "a read of the person")
	c.Add(person.Kept - time.Second)
	_, err = p.Of(ctx, e.Kim)
	x.NoError(err)
	x.Equal(1, e.Server.Access.Pending(), "and still one, within Kept")
	c.Add(2 * time.Second)
	_, err = p.Of(ctx, e.Kim)
	x.NoError(err)
	x.Equal(2, e.Server.Access.Pending(), "and another once it is over")
}
