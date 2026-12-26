package relay_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/person"
	"github.com/lesomnus/roster/relay"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

// page is what the app answers its page with `who` signed in.
func (p place) page(t testing.TB, who pdid.Id) (*relay.Relay, *asking) {
	t.Helper()
	a := &asking{}

	return relays(t, relay.Config{Conn: p.Dial(t, a.option()), As: p.As, Who: p.signedIn(who), App: loft}), a
}

func relays(t testing.TB, c relay.Config) *relay.Relay {
	t.Helper()
	r, err := relay.New(c)
	require.NoError(t, err)

	return r
}

// someone is somebody new, added with a name and a profile.
func (p place) someone(t testing.TB, alias, name string, profile *rstr.Profile) pdid.Id {
	t.Helper()
	v, err := p.box.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: p.tenant.Bytes()}.Build(),
		Alias:  alias, Name: name, Profile: profile, Labels: map[string]string{"desk": "4F"},
	}.Build())
	require.NoError(t, err)
	id, err := pdid.From(v.GetId())
	require.NoError(t, err)

	return id
}

// address is an address of somebody's, proved at `at`, and by nobody where it is
// zero.
func (p place) address(t testing.TB, who pdid.Id, address string, at time.Time) []byte {
	t.Helper()
	v, err := p.box.Email().Add(t.Context(), rstr.EmailAddRequest_builder{Holder: byId(who), Address: address}.Build())
	require.NoError(t, err)
	if !at.IsZero() {
		_, err = p.box.Email().Patch(t.Context(), rstr.EmailPatchRequest_builder{
			Ref:          rstr.EmailRef_builder{Id: v.GetId()}.Build(),
			DateVerified: timestamppb.New(at),
			DateUpdated:  v.GetDateUpdated(),
		}.Build())
		require.NoError(t, err)
	}

	return v.GetId()
}

// portray gives somebody a picture of one colour, wider than it is high, so that
// roster crops it.
func (p place) portray(t testing.TB, who pdid.Id, c color.Color) {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, 400, 300))
	for y := range 300 {
		for x := range 400 {
			m.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, m))
	v, err := p.box.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{Ref: byId(who)}.Build())
	require.NoError(t, err)
	_, err = p.box.Holder().Portray(t.Context(), rstr.HolderPortrayRequest_builder{
		Ref: byId(who), DateUpdated: v.GetDateUpdated(), Image: b.Bytes(),
	}.Build())
	require.NoError(t, err)
}

// others is every reference that is not the person by their identifier.
func (p place) others() map[string]*rstr.HolderRef {
	return map[string]*rstr.HolderRef{
		"somebody else": byId(p.lee),
		"the person by their alias": rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Alias: proto.String("kim"), Tenant: rstr.TenantRef_builder{Id: p.tenant.Bytes()}.Build(),
		}.Build()}.Build(),
		"an identifier of nothing": rstr.HolderRef_builder{Id: []byte{}}.Build(),
	}
}

func whoIs(ref *rstr.HolderRef) *rstr.HolderGetRequest {
	return rstr.HolderGetRequest_builder{Ref: ref}.Build()
}

func addressesOf(vs *rstr.EmailListResponse) []string {
	out := []string{}
	for _, v := range vs.GetItems() {
		out = append(out, v.GetAddress())
	}

	return out
}

// row is somebody's whole row, as roster has it.
func (p place) row(t testing.TB, who pdid.Id) *rstr.Holder {
	t.Helper()
	v, err := p.box.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{Ref: byId(who)}.Build())
	require.NoError(t, err)

	return v
}

// pictureOf is a row's portrait as the page is answered it: each variant's
// digest, size and sides, and nothing else.
func pictureOf(v *rstr.Holder) *pdpb.EditableImage {
	vs := []*pdpb.Image{}
	for _, i := range v.GetPortrait().GetVariants() {
		vs = append(vs, pdpb.Image_builder{
			File: pdpb.Asset_builder{Ref: pdpb.Asset_Ref_builder{
				Digest: i.GetFile().GetRef().GetDigest(), Size: i.GetFile().GetRef().GetSize(),
			}.Build()}.Build(),
			Width: i.GetWidth(), Height: i.GetHeight(),
		}.Build())
	}

	return pdpb.EditableImage_builder{Variants: vs}.Build()
}

// TestThePersonsOwnRowIsSevenFieldsWhateverIsSelected: and nothing else of a row
// that holds more, the picture's original and its crop among it.
func TestThePersonsOwnRowIsSevenFieldsWhateverIsSelected(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		mina := p.someone(t, "mina", "Kim Mina", rstr.Profile_builder{
			DisplayName: "Mina", Title: "Archivist", Department: "Records", Locale: "ko",
		}.Build())
		p.portray(t, mina, color.White)
		row := p.row(t, mina)
		require.True(t, row.GetPortrait().HasOriginal() && row.GetPortrait().HasCrop(), "the row has not both, so this proves nothing")
		want := rstr.Holder_builder{
			Id: mina.Bytes(), Tenant: rstr.Tenant_builder{Id: p.tenant.Bytes()}.Build(),
			Alias: "mina", Name: "Mina",
			Profile:  rstr.Profile_builder{Title: "Archivist", Department: "Records"}.Build(),
			Portrait: pictureOf(row),
		}.Build()

		r, _ := p.page(t, mina)
		for name, sel := range map[string]*rstr.HolderSelect{
			"no select":  nil,
			"nothing":    {},
			"all":        rstr.HolderSelect_builder{All: proto.Bool(true)}.Build(),
			"the labels": rstr.HolderSelect_builder{Labels: proto.Bool(true), DateCreated: proto.Bool(true)}.Build(),
			"all of the tenant": rstr.HolderSelect_builder{
				Tenant: rstr.TenantSelect_builder{All: proto.Bool(true)}.Build(),
			}.Build(),
		} {
			v, err := r.Holders().Get(t.Context(), rstr.HolderGetRequest_builder{Select: sel}.Build())
			require.NoError(t, err, name)
			require.True(t, proto.Equal(want, v), "%s: %v", name, v)
		}
	})
}

// TestThePersonsRowSaysWhetherThereIsAPicture: a portrait that is set and has no
// variants where there is none, and after one is put up the row's own digests,
// sizes and sides, and nothing else of it. It is as old as the rest of the row.
func TestThePersonsRowSaysWhetherThereIsAPicture(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		people, err := person.New(person.Config{Conn: p.Dial(t), As: p.As})
		x.NoError(err)
		r := relays(t, relay.Config{Conn: p.Dial(t), As: p.As, Who: p.signedIn(p.kim), App: loft, People: people})
		get := func() *pdpb.EditableImage {
			v, err := r.Holders().Get(t.Context(), whoIs(nil))
			x.NoError(err)
			x.True(v.HasPortrait(), "a portrait that is not there reads as one not selected")

			return v.GetPortrait()
		}
		x.Empty(get().GetVariants())

		p.portray(t, p.kim, color.NRGBA{20, 120, 60, 255})
		x.Empty(get().GetVariants(), "what roster said last, within Kept")
		people.Recheck(p.kim)
		row := p.row(t, p.kim)
		x.Len(row.GetPortrait().GetVariants(), 2)
		x.True(row.GetPortrait().HasOriginal() && row.GetPortrait().HasCrop(), "the row has not both, so this proves nothing")
		v := get()
		x.True(proto.Equal(pictureOf(row), v), "%v", v)
		for i, w := range v.GetVariants() {
			x.NotEmpty(w.GetFile().GetRef().GetDigest())
			x.Positive(w.GetFile().GetRef().GetSize())
			x.Positive(w.GetWidth())
			x.Positive(w.GetHeight())
			x.True(i == 0 || v.GetVariants()[i-1].GetWidth() < w.GetWidth(), "ascending by width")
		}

		// And the digest is what `Portrait` says of the bytes.
		i, err := r.Holders().Portrait(t.Context(), rstr.HolderPortraitRequest_builder{Size: rstr.PortraitSize_PORTRAIT_SIZE_SMALL}.Build())
		x.NoError(err)
		x.Equal(v.GetVariants()[0].GetFile().GetRef().GetDigest(), i.GetDigest())
	})
}

// TestANameHereIsWhatThePersonIsCalled: their display name, and the name they
// were added with where there is none.
func TestANameHereIsWhatThePersonIsCalled(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		for alias, r := range map[string]struct {
			profile *rstr.Profile
			want    string
		}{
			"called":   {rstr.Profile_builder{DisplayName: "Mina"}.Build(), "Mina"},
			"uncalled": {rstr.Profile_builder{Title: "Archivist"}.Build(), "Kim Mina"},
			"bare":     {nil, "Kim Mina"},
		} {
			page, _ := p.page(t, p.someone(t, alias, "Kim Mina", r.profile))
			v, err := page.Holders().Get(t.Context(), whoIs(nil))
			require.NoError(t, err, alias)
			require.Equal(t, r.want, v.GetName(), alias)
			require.Empty(t, v.GetProfile().GetDisplayName(), alias)
		}
	})
}

// TestAReferenceToAnybodyElseIsRefused: of the row, of the picture and in any
// filter of the addresses, the person by another form of reference as well, and
// roster is not asked.
func TestAReferenceToAnybodyElseIsRefused(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		r, a := p.page(t, p.kim)
		for name, ref := range p.others() {
			_, row := r.Holders().Get(t.Context(), whoIs(ref))
			_, picture := r.Holders().Portrait(t.Context(), rstr.HolderPortraitRequest_builder{Ref: ref}.Build())
			_, addresses := r.Emails().List(t.Context(), rstr.EmailListRequest_builder{Filters: []*rstr.EmailFilter{
				{}, rstr.EmailFilter_builder{Holder: ref}.Build(),
			}}.Build())
			for method, err := range map[string]error{"Get": row, "Portrait": picture, "List": addresses} {
				require.Equal(t, codes.PermissionDenied, status.Code(err), "%s: %s", name, method)
				require.ErrorContains(t, err, "name nobody", "%s: %s", name, method)
			}
		}
		require.Zero(t, a.asked.Load(), "roster was asked")
	})
}

// TestThePersonNamedAnswersAsNobodyNamed: by their identifier, or
// by a reference with no key set, which names nobody.
func TestThePersonNamedAnswersAsNobodyNamed(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		p.portray(t, p.kim, color.White)
		p.address(t, p.kim, "kim@one.example", time.Now())
		// Each of a relay of its own, so that neither row is the other's, kept.
		one, _ := p.page(t, p.kim)

		v, err := one.Holders().Get(t.Context(), whoIs(nil))
		x.NoError(err)
		x.Equal("kim", v.GetAlias())

		i, err := one.Holders().Portrait(t.Context(), &rstr.HolderPortraitRequest{})
		x.NoError(err)
		x.NotEmpty(i.GetImage())

		for name, ref := range map[string]*rstr.HolderRef{"the person": byId(p.kim), "a reference with no key": {}} {
			two, _ := p.page(t, p.kim)
			w, err := two.Holders().Get(t.Context(), whoIs(ref))
			x.NoError(err, name)
			x.True(proto.Equal(v, w), name)
			j, err := two.Holders().Portrait(t.Context(), rstr.HolderPortraitRequest_builder{Ref: ref}.Build())
			x.NoError(err, name)
			x.True(proto.Equal(i, j), name)
		}

		for name, fs := range map[string][]*rstr.EmailFilter{
			"no filter":               nil,
			"a filter of nothing":     {{}},
			"a reference with no key": {rstr.EmailFilter_builder{Holder: &rstr.HolderRef{}}.Build()},
			"the person":              {rstr.EmailFilter_builder{Holder: byId(p.kim)}.Build()},
		} {
			vs, err := one.Emails().List(t.Context(), rstr.EmailListRequest_builder{Filters: fs}.Build())
			x.NoError(err, name)
			x.Equal([]string{"kim@one.example"}, addressesOf(vs), name)
		}
	})
}

// TestTwoPagesWithinKeptAreOneReadAtRoster: and one row of its access record, as
// `person` counts it.
func TestTwoPagesWithinKeptAreOneReadAtRoster(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		r, a := p.page(t, p.kim)
		for range 2 {
			_, err := r.Holders().Get(t.Context(), whoIs(nil))
			require.NoError(t, err)
		}
		require.EqualValues(t, 1, a.asked.Load())
	})
	t.Run("one row of the access record", func(t *testing.T) {
		e := rostertest.NewExternal(t, rostertest.App(loft), rostertest.Allow(person.Methods...))
		p := place{roster: e, tenant: e.Acme}
		r, _ := p.page(t, e.Kim)
		for range 2 {
			_, err := r.Holders().Get(t.Context(), whoIs(nil))
			require.NoError(t, err)
			require.Equal(t, 1, e.Server.Access.Pending())
		}
	})
}

// TestAReadOfTheAppsOwnIsThePagesToo: with the app's `person.People` handed over.
func TestAReadOfTheAppsOwnIsThePagesToo(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		a := &asking{}
		conn := p.Dial(t, a.option())
		people, err := person.New(person.Config{Conn: conn, As: p.As})
		x.NoError(err)
		r := relays(t, relay.Config{Conn: conn, As: p.As, Who: p.signedIn(p.kim), App: loft, People: people})

		was, err := people.Of(t.Context(), p.kim)
		x.NoError(err)
		v, err := r.Holders().Get(t.Context(), whoIs(nil))
		x.NoError(err)
		x.Equal(was.Alias, v.GetAlias())
		x.EqualValues(1, a.asked.Load())

		people.Recheck(p.kim)
		_, err = r.Holders().Get(t.Context(), whoIs(nil))
		x.NoError(err)
		x.EqualValues(2, a.asked.Load(), "dropped by the app, and asked again")
	})
}

// TestThePictureIsThePersons: at both sizes, and nobody else's; somebody with
// none is `NotFound`.
func TestThePictureIsThePersons(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		p.portray(t, p.kim, color.NRGBA{20, 120, 60, 255})
		p.portray(t, p.lee, color.NRGBA{200, 20, 60, 255})
		at := func(who pdid.Id, size rstr.PortraitSize) *rstr.HolderPortraitResponse {
			v, err := p.box.Holder().Portrait(t.Context(), rstr.HolderPortraitRequest_builder{Ref: byId(who), Size: size}.Build())
			x.NoError(err)

			return v
		}
		small, large := rstr.PortraitSize_PORTRAIT_SIZE_SMALL, rstr.PortraitSize_PORTRAIT_SIZE_LARGE
		x.NotEqual(at(p.kim, small).GetDigest(), at(p.kim, large).GetDigest(), "the two sizes are one, so this proves nothing")
		x.NotEqual(at(p.kim, small).GetDigest(), at(p.lee, small).GetDigest(), "the two people's are one, so this proves nothing")

		r, _ := p.page(t, p.kim)
		for _, size := range []rstr.PortraitSize{small, large} {
			v, err := r.Holders().Portrait(t.Context(), rstr.HolderPortraitRequest_builder{Size: size}.Build())
			x.NoError(err, size)
			x.NotEmpty(v.GetImage(), size)
			x.True(proto.Equal(at(p.kim, size), v), size)
		}

		none, _ := p.page(t, p.Person(t, p.tenant, "unseen"))
		_, err := none.Holders().Portrait(t.Context(), &rstr.HolderPortraitRequest{})
		x.Equal(codes.NotFound, status.Code(err))
	})
}

// TestAddressesAreThePersonsAndTheOneProvedFirstIsFirst: none of another
// person's, none nobody checked, each its address and nothing else, and no
// cursor -- whatever the request says of a page, an order or a select.
func TestAddressesAreThePersonsAndTheOneProvedFirstIsFirst(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		now := time.Now()
		// Written first, and proved an hour after the one written second.
		p.address(t, p.kim, "kim@old.example", now.Add(-time.Hour))
		p.address(t, p.kim, "kim@new.example", now.Add(-2*time.Hour))
		p.address(t, p.kim, "boss@one.example", time.Time{})
		p.address(t, p.lee, "lee@one.example", now.Add(-3*time.Hour))
		want := rstr.EmailListResponse_builder{Items: []*rstr.Email{
			rstr.Email_builder{Address: "kim@new.example"}.Build(),
			rstr.Email_builder{Address: "kim@old.example"}.Build(),
		}}.Build()

		r, _ := p.page(t, p.kim)
		for name, req := range map[string]*rstr.EmailListRequest{
			"nothing said": {},
			"one a page":   rstr.EmailListRequest_builder{Size: 1}.Build(),
			"a cursor":     rstr.EmailListRequest_builder{After: "no cursor"}.Build(),
			"reversed":     rstr.EmailListRequest_builder{Reverse: true}.Build(),
			"all":          rstr.EmailListRequest_builder{Select: rstr.EmailSelect_builder{All: proto.Bool(true)}.Build()}.Build(),
		} {
			vs, err := r.Emails().List(t.Context(), req)
			require.NoError(t, err, name)
			require.True(t, proto.Equal(want, vs), "%s: %v", name, vs)
		}
	})
}

// TestAddressesRosterDidNotNarrowAreNotAnsweredToThePage: one address that is
// another person's, and the page is answered none, with why in the app's log and
// no address there.
func TestAddressesRosterDidNotNarrowAreNotAnsweredToThePage(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		p.address(t, p.kim, "kim@one.example", time.Now())
		p.address(t, p.lee, "lee@one.example", time.Now())

		r := relays(t, relay.Config{Conn: unread{p.Dial(t)}, As: p.As, Who: p.signedIn(p.kim), App: loft})
		var said bytes.Buffer
		vs, err := r.Emails().List(log.Into(t.Context(), slog.New(slog.NewTextHandler(&said, nil))), &rstr.EmailListRequest{})
		x.Nil(vs)
		x.Equal(codes.Unavailable, status.Code(err))
		x.Equal(relay.ErrUnreachable.Error(), status.Convert(err).Message())
		x.Equal(1, strings.Count(said.String(), "level=WARN"), said.String())
		x.Contains(said.String(), "not of one wire")
		x.NotContains(said.String(), "one.example")
	})
}

// TestAFilterForOneAddressIsRefused: the person's own row named, and roster is
// not asked.
func TestAFilterForOneAddressIsRefused(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		id := p.address(t, p.kim, "kim@one.example", time.Now())
		r, a := p.page(t, p.kim)
		_, err := r.Emails().List(t.Context(), rstr.EmailListRequest_builder{Filters: []*rstr.EmailFilter{
			rstr.EmailFilter_builder{Ref: rstr.EmailRef_builder{Id: id}.Build()}.Build(),
		}}.Build())
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		require.Zero(t, a.asked.Load(), "roster was asked")
	})
}

// whoAmI is every method served of who the person is.
func whoAmI(ctx context.Context, r *relay.Relay) map[string]error {
	_, g := r.Holders().Get(ctx, &rstr.HolderGetRequest{})
	_, p := r.Holders().Portrait(ctx, &rstr.HolderPortraitRequest{})
	_, l := r.Emails().List(ctx, &rstr.EmailListRequest{})

	return map[string]error{"Get": g, "Portrait": p, "List": l}
}

// TestWithNobodySignedInRosterIsNotAskedWhoTheyAre: each method is
// `Unauthenticated`.
func TestWithNobodySignedInRosterIsNotAskedWhoTheyAre(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		a := &asking{}
		r := relays(t, relay.Config{Conn: p.Dial(t, a.option()), As: p.As, App: loft, Who: func(context.Context) (pdid.Id, pdid.Id, error) {
			return p.kim, p.tenant, relay.ErrNobody
		}})
		for method, err := range whoAmI(t.Context(), r) {
			require.Equal(t, codes.Unauthenticated, status.Code(err), method)
			require.ErrorIs(t, err, relay.ErrNobody, method)
		}
		require.Zero(t, a.asked.Load(), "roster was asked")
	})
}

// TestARosterThatCannotSayWhoSomebodyIsIsSaidInOneSentence: one that is not
// there, and one that has the app's key for no good, are each `Unavailable` on
// every method, and why is in the app's log.
func TestARosterThatCannotSayWhoSomebodyIsIsSaidInOneSentence(t *testing.T) {
	e := rostertest.NewExternal(t, rostertest.App(loft), rostertest.Allow(person.Methods...))
	who := place{tenant: e.Acme}.signedIn(e.Kim)
	for why, c := range map[string]relay.Config{
		"code = Unavailable desc = dial tcp 10.0.0.7:8080": {
			Conn: silent{err: status.Error(codes.Unavailable, "dial tcp 10.0.0.7:8080: connection refused")}, As: e.As, Who: who, App: loft,
		},
		"code = Unauthenticated desc = ": {Conn: e.Dial(t), As: rostertest.At("rk_nobody", "acme"), Who: who, App: loft},
	} {
		var said bytes.Buffer
		ctx := log.Into(t.Context(), slog.New(slog.NewTextHandler(&said, nil)))
		for method, err := range whoAmI(ctx, relays(t, c)) {
			require.Equal(t, codes.Unavailable, status.Code(err), "%s: %s", why, method)
			require.Equal(t, relay.ErrUnreachable.Error(), status.Convert(err).Message(), "%s: %s", why, method)
		}
		require.Equal(t, 3, strings.Count(said.String(), "level=WARN"), said.String())
		require.Equal(t, 3, strings.Count(said.String(), why), said.String())
	}
}

// TestAnAppThatMayNotReadPeopleIsAnsweredThatThereIsNobody: roster answers an
// app that was not allowed the reads as it answers one about nobody it can see,
// and not that it may not, so the page is told the same: no such person, no
// picture and no address. The app's own log says it of the person, each time,
// since the app knows that somebody is signed in, and the page is told nothing
// of that.
func TestAnAppThatMayNotReadPeopleIsAnsweredThatThereIsNobody(t *testing.T) {
	nobody := func(t *testing.T, p place) {
		p.address(t, p.kim, "kim@one.example", time.Now())
		r, _ := p.page(t, p.kim)
		var said bytes.Buffer
		ctx := log.Into(t.Context(), slog.New(slog.NewTextHandler(&said, nil)))
		for n := range 2 {
			_, err := r.Holders().Get(ctx, whoIs(nil))
			require.Equal(t, codes.NotFound, status.Code(err))
			require.Equal(t, person.ErrNoPerson.Error(), status.Convert(err).Message())
			require.Equal(t, n+1, strings.Count(said.String(), "\n"), said.String())
			require.Equal(t, n+1, strings.Count(said.String(), "level=WARN"), said.String())
			require.Equal(t, n+1, strings.Count(said.String(), "does not hold HolderService/Get"), said.String())
		}
		said.Reset()
		_, err := r.Holders().Portrait(ctx, &rstr.HolderPortraitRequest{})
		require.Equal(t, codes.NotFound, status.Code(err))
		vs, err := r.Emails().List(ctx, &rstr.EmailListRequest{})
		require.NoError(t, err)
		require.Empty(t, vs.GetItems())
		require.Empty(t, said.String(), "nothing tells it from somebody who has none")
	}
	opts := []rostertest.Option{rostertest.App(loft), rostertest.Allow(rstr.SyncService_Watch_FullMethodName)}
	t.Run("in this process", func(t *testing.T) {
		e := rostertest.NewEmbedded(t, opts...)
		nobody(t, place{roster: e, box: e.Roster.Own(), tenant: e.Dir, kim: e.Kim})
	})
	t.Run("of its own", func(t *testing.T) {
		e := rostertest.NewExternal(t, opts...)
		nobody(t, place{roster: e, box: e.Server.Ungated, tenant: e.Acme, kim: e.Kim})
	})
}

// TestNothingElseOfAPersonIsServed: nobody else's row, and no write.
func TestNothingElseOfAPersonIsServed(t *testing.T) {
	r := relays(t, relay.Config{
		Conn: silent{}, App: loft,
		As:  func(ctx context.Context) (context.Context, error) { return ctx, nil },
		Who: place{}.signedIn(pdid.New(pdid.Domain(2))),
	})
	ctx := t.Context()
	_, list := r.Holders().List(ctx, &rstr.HolderListRequest{})
	_, update := r.Holders().Update(ctx, &rstr.HolderUpdateRequest{})
	_, portray := r.Holders().Portray(ctx, &rstr.HolderPortrayRequest{})
	_, claim := r.Emails().Claim(ctx, &rstr.EmailClaimRequest{})
	_, get := r.Emails().Get(ctx, &rstr.EmailGetRequest{})
	for name, err := range map[string]error{
		"HolderService/List": list, "HolderService/Update": update, "HolderService/Portray": portray,
		"EmailService/Claim": claim, "EmailService/Get": get,
	} {
		require.Equal(t, codes.Unimplemented, status.Code(err), name)
	}
}
