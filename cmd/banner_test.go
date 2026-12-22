package cmd_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/ent/access"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

const bannerMethod = "/roster.HolderService/Banner"

// banner is an image somebody might hand over as a banner: a PNG `w` by `h`,
// a drawing in `c` with a ground of white, or, with `c` nil, a photograph's
// weight of colour that changes everywhere.
func banner(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	r := rand.New(rand.NewPCG(uint64(w), uint64(h)))
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			switch {
			case c == nil:
				n := func() uint8 { return uint8(r.IntN(24)) }
				m.Set(x, y, color.NRGBA{uint8(x*200/w) + n(), uint8(y*200/h) + n(), 90 + n(), 255})
			case x < w/3:
				m.Set(x, y, c)
			default:
				m.Set(x, y, color.White)
			}
		}
	}
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, m))

	return b.Bytes()
}

// bannered gives somebody a banner, a drawing `w` by `h`, as an administrator
// would, and answers their row.
func (b *built) bannered(t *testing.T, ctx context.Context, who pdid.Id, w, h int) *app.Holder {
	t.Helper()
	return b.bannerOf(t, ctx, who, banner(t, w, h, color.NRGBA{30, 90, 200, 255}))
}

// bannerOf gives somebody the banner `image` makes, as an administrator would,
// and answers their row.
func (b *built) bannerOf(t *testing.T, ctx context.Context, who pdid.Id, image []byte) *app.Holder {
	t.Helper()
	x := require.New(t)
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()

	v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	v, err = b.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{
		Ref: ref, DateUpdated: v.GetDateUpdated(), Image: image,
	}.Build())
	x.NoError(err)

	return v
}

// bannerSize is the width and height of the image `b` is, of whichever
// format.
func bannerSize(t *testing.T, b []byte) []int {
	t.Helper()
	c, _, err := image.DecodeConfig(bytes.NewReader(b))
	require.NoError(t, err)

	return []int{c.Width, c.Height}
}

// TestABannerIsKeptAndReadByCallsOfItsOwn: `ChangeBanner` keeps the banner
// roster renders as one file of the row's tenant, a WebP, named and typed so,
// whether it is of a drawing or a photograph; `Banner` answers it, its type
// and its digest, to whoever sees the person and holds the method; and an
// empty image takes it away.
func TestABannerIsKeptAndReadByCallsOfItsOwn(t *testing.T) {
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	dana := b.holder(t, ctx, b.Contoso, "dana")
	ask := func(as context.Context, who pdid.Id) (*app.HolderBannerResponse, error) {
		return c.Banner(as, app.HolderBannerRequest_builder{Ref: app.HolderRef_builder{Id: who.Bytes()}.Build()}.Build())
	}
	viewer := asOverTheWire(ctx, b.grantee(t, ctx, "banners", getHolder, bannerMethod))

	for _, k := range []struct {
		name, kind, file string
		image            []byte
		want             []int
	}{
		{"a drawing", portrait.WebP, "banner.webp", banner(t, 1800, 300, color.NRGBA{200, 40, 40, 255}), []int{1536, 256}},
		{"a photograph", portrait.WebP, "banner.webp", banner(t, 900, 300, nil), []int{900, 300}},
	} {
		t.Run(k.name, func(t *testing.T) {
			x := require.New(t)
			v := b.bannerOf(t, ctx, dana, k.image)
			held := bannerFile(v)
			x.True(held.HasRef())
			x.Equal(k.kind, held.GetMediaType())
			x.Equal(k.file, held.GetName())
			f, _, _, err := b.Assets.Open(ctx, b.Contoso, held.GetRef().GetDigest())
			x.NoError(err, "the file is not in the person's tenant")
			f.Close()

			res, err := ask(viewer, dana)
			x.NoError(err)
			x.Equal(k.kind, res.GetMediaType())
			x.Equal(held.GetRef().GetDigest(), res.GetDigest())
			x.Equal(k.want, bannerSize(t, res.GetImage()))
		})
	}

	t.Run("nobody the caller cannot see, as Get answers", func(t *testing.T) {
		x := require.New(t)
		other := b.holder(t, ctx, b.Fabrikam, "other")
		b.bannered(t, ctx, other, 300, 100)
		_, err := ask(viewer, other)
		_, gerr := c.Get(viewer, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: other.Bytes()}.Build()}.Build())
		x.Error(gerr)
		x.Equal(status.Code(gerr), status.Code(err), "answered otherwise than Get is: %v", err)
	})

	t.Run("somebody with none is NotFound", func(t *testing.T) {
		_, err := ask(viewer, b.holder(t, ctx, b.Contoso, "erin"))
		require.Equal(t, codes.NotFound, status.Code(err), "%v", err)
	})

	t.Run("and an empty image takes it away", func(t *testing.T) {
		x := require.New(t)
		v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: dana.Bytes()}.Build()}.Build())
		x.NoError(err)
		v, err = b.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{
			Ref: app.HolderRef_builder{Id: dana.Bytes()}.Build(), DateUpdated: v.GetDateUpdated(),
		}.Build())
		x.NoError(err)
		x.True(v.HasBanner(), "taken away is an empty asset, which a page's store reads as a value")
		x.False(bannerFile(v).HasRef())
		_, err = ask(viewer, dana)
		x.Equal(codes.NotFound, status.Code(err), "%v", err)
	})

	t.Run("an image that is none is refused, and the banner stays", func(t *testing.T) {
		x := require.New(t)
		v := b.bannered(t, ctx, dana, 300, 100)
		_, err := b.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{
			Ref: app.HolderRef_builder{Id: dana.Bytes()}.Build(), DateUpdated: v.GetDateUpdated(), Image: []byte("GIF89a, or so it says"),
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err))
		res, err := ask(viewer, dana)
		x.NoError(err)
		x.Equal(bannerFile(v).GetRef().GetDigest(), res.GetDigest())
	})
}

// TestABannerIsGrantedByItsOwnName: a caller who holds `Get` and not
// `Banner` reads the row and is refused the banner, as one who holds `Get`
// and not `Portrait` is refused the face; one who holds it is answered.
func TestABannerIsGrantedByItsOwnName(t *testing.T) {
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	dana := b.holder(t, ctx, b.Contoso, "dana")
	b.bannered(t, ctx, dana, 300, 100)
	ref := app.HolderRef_builder{Id: dana.Bytes()}.Build()

	for _, k := range []struct {
		name, alias string
		methods     []string
		want        codes.Code
	}{
		{"Get alone", "rows", []string{getHolder}, codes.NotFound},
		{"Get and Portrait", "faces", []string{getHolder, portraitMethod}, codes.NotFound},
		{"Get and Banner", "banners", []string{getHolder, bannerMethod}, codes.OK},
		{"the service", "people", []string{"/roster.HolderService/*"}, codes.OK},
	} {
		t.Run(k.name, func(t *testing.T) {
			x := require.New(t)
			as := asOverTheWire(ctx, b.grantee(t, ctx, k.alias, k.methods...))
			_, err := c.Get(as, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)
			_, err = c.Banner(as, app.HolderBannerRequest_builder{Ref: ref}.Build())
			x.Equal(k.want, status.Code(err), "%v", err)
		})
	}
}

// TestEverybodyChangesAndReadsTheirOwnBanner, with no role bound to them
// (`core.Owns`); that nobody's reaches another's is
// `TestWhatIsSomebodysOwnReachesNobodyElse`.
func TestEverybodyChangesAndReadsTheirOwnBanner(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	erin := b.holder(t, ctx, b.Contoso, "erin")
	as := asOverTheWire(ctx, erin)
	own := app.HolderRef_builder{Id: erin.Bytes()}.Build()

	v, err := c.Get(as, app.HolderGetRequest_builder{Ref: own}.Build())
	x.NoError(err)
	v, err = c.ChangeBanner(as, app.HolderChangeBannerRequest_builder{
		Ref: own, DateUpdated: v.GetDateUpdated(), Image: banner(t, 600, 200, color.NRGBA{20, 120, 60, 255}),
	}.Build())
	x.NoError(err)

	res, err := c.Banner(as, app.HolderBannerRequest_builder{Ref: own}.Build())
	x.NoError(err)
	x.Equal(bannerFile(v).GetRef().GetDigest(), res.GetDigest())
	x.Equal([]int{600, 200}, bannerSize(t, res.GetImage()))
}

// TestABannerIsWrittenUnderTheVersionItWasReadAt: `ChangeBanner` replaces a
// value the caller saw, so a version that has moved is `Aborted`, as
// `Portray`'s is, and one left out is refused.
func TestABannerIsWrittenUnderTheVersionItWasReadAt(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	as := asOverTheWire(ctx, b.grantee(t, ctx, "editor", "/roster.HolderService/ChangeBanner", getHolder))
	who := b.holder(t, ctx, b.Contoso, "hana")
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()

	stale := b.bannered(t, ctx, who, 300, 100).GetDateUpdated()
	b.bannered(t, ctx, who, 200, 100)

	_, err := c.ChangeBanner(as, app.HolderChangeBannerRequest_builder{Ref: ref, DateUpdated: stale, Image: banner(t, 90, 30, color.Black)}.Build())
	x.Equal(codes.Aborted, status.Code(err), "%v", err)
	_, err = c.ChangeBanner(as, app.HolderChangeBannerRequest_builder{Ref: ref, DateUpdated: stale}.Build())
	x.Equal(codes.Aborted, status.Code(err), "%v", err)
	_, err = c.ChangeBanner(as, app.HolderChangeBannerRequest_builder{Ref: ref, Image: banner(t, 90, 30, color.Black)}.Build())
	x.Error(err, "written with no version")
}

// TestADeclaredHoldersBannerIsTheFiles: a holder a file declares is the
// file's, and a port refuses a banner written onto it, as it refuses a
// picture.
func TestADeclaredHoldersBannerIsTheFiles(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	b.mayAnything(b.ContosoUser, b.Contoso)
	as := asOverTheWire(ctx, b.ContosoUser)

	v, err := b.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		Alias:  "app",
		Labels: map[string]string{cmd.Declared: "config: login"},
	}.Build())
	x.NoError(err)

	_, err = c.ChangeBanner(as, app.HolderChangeBannerRequest_builder{
		Ref: app.HolderRef_builder{Id: v.GetId()}.Build(), DateUpdated: v.GetDateUpdated(), Image: banner(t, 300, 100, color.Black),
	}.Build())
	x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	got, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: v.GetId()}.Build()}.Build())
	x.NoError(err)
	x.False(bannerFile(got).HasRef())
}

// TestABannerAndAPortraitAreTwoPictures: `ChangeBanner` leaves the portrait
// and `profile.picture` as they were, and `Portray` and `Update` -- a
// profile naming another picture, which takes the portrait away -- leave the
// banner as it was.
func TestABannerAndAPortraitAreTwoPictures(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	who := b.holder(t, ctx, b.Contoso, "ines")
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()
	read := func() *app.Holder {
		v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		return v
	}

	pictured := b.portrayed(t, ctx, who, 300)
	v, err := b.Ungated.Holder().Update(ctx, app.HolderUpdateRequest_builder{
		Ref: ref, DateUpdated: pictured.GetDateUpdated(),
		Profile: app.Profile_builder{DisplayName: "Ines"}.Build(),
	}.Build())
	x.NoError(err)
	x.True(smallFile(v).HasRef())

	banner := bannerFile(b.bannered(t, ctx, who, 300, 100)).GetRef().GetDigest()
	now := read()
	x.Equal(smallFile(pictured).GetRef().GetDigest(), smallFile(now).GetRef().GetDigest(), "a banner changed the portrait")
	x.Equal(largeFile(pictured).GetRef().GetDigest(), largeFile(now).GetRef().GetDigest(), "a banner changed the portrait")
	x.Equal("Ines", now.GetProfile().GetDisplayName())

	// A profile URL stays too: a banner is not the picture it names.
	_, err = b.Ungated.Holder().Update(ctx, app.HolderUpdateRequest_builder{
		Ref: ref, DateUpdated: now.GetDateUpdated(),
		Profile: app.Profile_builder{DisplayName: "Ines", Picture: "https://example.com/ines.jpg"}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal(banner, bannerFile(read()).GetRef().GetDigest(), "a profile naming another picture took the banner")
	b.bannered(t, ctx, who, 200, 100)
	x.Equal("https://example.com/ines.jpg", read().GetProfile().GetPicture(), "a banner cleared the profile's picture")
	banner = bannerFile(read()).GetRef().GetDigest()

	b.portrayed(t, ctx, who, 200)
	x.Equal(banner, bannerFile(read()).GetRef().GetDigest(), "a portrait changed the banner")
	_, err = b.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref, DateUpdated: read().GetDateUpdated()}.Build())
	x.NoError(err)
	x.Equal(banner, bannerFile(read()).GetRef().GetDigest(), "a portrait taken away took the banner")
	x.True(b.kept(t, ctx, b.Contoso, banner), "a portrait's write erased the banner's file")
}

// TestABannerReplacedOrTakenAwayIsErasedWhereItIsWritten, as a portrait is:
// the file the row referred to goes once the write is done, and one another
// row still refers to stays.
func TestABannerReplacedOrTakenAwayIsErasedWhereItIsWritten(t *testing.T) {
	b, ctx := build(t)
	ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()

	t.Run("replaced", func(t *testing.T) {
		x := require.New(t)
		was := bannerFile(b.bannered(t, ctx, b.ContosoUser, 300, 100)).GetRef().GetDigest()
		now := bannerFile(b.bannered(t, ctx, b.ContosoUser, 200, 100)).GetRef().GetDigest()
		x.NotEqual(was, now)
		x.False(b.kept(t, ctx, b.Contoso, was), "the file of the banner replaced is still in the store")
		x.True(b.kept(t, ctx, b.Contoso, now))
	})

	t.Run("taken away", func(t *testing.T) {
		x := require.New(t)
		v := b.bannered(t, ctx, b.ContosoUser, 400, 100)
		_, err := b.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{Ref: ref, DateUpdated: v.GetDateUpdated()}.Build())
		x.NoError(err)
		x.False(b.kept(t, ctx, b.Contoso, bannerFile(v).GetRef().GetDigest()), "the file of the banner taken away is still in the store")
	})

	t.Run("and one another row refers to stays", func(t *testing.T) {
		x := require.New(t)
		twin := b.holder(t, ctx, b.Contoso, "twin")
		shared := bannerFile(b.bannered(t, ctx, b.ContosoUser, 500, 100)).GetRef().GetDigest()
		x.Equal(shared, bannerFile(b.bannered(t, ctx, twin, 500, 100)).GetRef().GetDigest(), "one image is not one file")

		b.bannered(t, ctx, b.ContosoUser, 200, 50)
		x.True(b.kept(t, ctx, b.Contoso, shared), "a file another person's banner refers to was erased")
		res, err := b.Ungated.Holder().Banner(ctx, app.HolderBannerRequest_builder{Ref: app.HolderRef_builder{Id: twin.Bytes()}.Build()}.Build())
		x.NoError(err)
		x.Equal(shared, res.GetDigest())
	})
}

// TestAWriteOfABannerThatIsRefusedErasesNothingItHas: a write refused once its
// file was claimed -- the row had moved -- erases nothing the row refers to,
// and lets go the file it claimed, which nothing else would take.
func TestAWriteOfABannerThatIsRefusedErasesNothingItHas(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()

	stale := b.bannered(t, ctx, b.ContosoUser, 300, 100).GetDateUpdated()
	has := bannerFile(b.bannered(t, ctx, b.ContosoUser, 200, 100)).GetRef().GetDigest()

	image := banner(t, 120, 40, color.Black)
	r, err := portrait.RenderBanner(ctx, image)
	x.NoError(err)
	sum := sha256.Sum256(r.Image)
	claimed := "sha256:" + hex.EncodeToString(sum[:])
	x.NotEqual(has, claimed)

	_, err = b.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{Ref: ref, DateUpdated: stale, Image: image}.Build())
	x.Error(err, "written against a row that had moved")
	_, err = b.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{Ref: ref, DateUpdated: stale}.Build())
	x.Error(err, "taken away against a row that had moved")

	x.False(b.kept(t, ctx, b.Contoso, claimed), "a file the refused write claimed is still in the store")
	x.True(b.kept(t, ctx, b.Contoso, has), "a refused write erased the banner the row refers to")

	// And a refused write of the banner the row has erases nothing.
	_, err = b.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{Ref: ref, DateUpdated: stale, Image: banner(t, 200, 100, color.NRGBA{30, 90, 200, 255})}.Build())
	x.Error(err)
	x.True(b.kept(t, ctx, b.Contoso, has), "a refused write of the banner the row has erased it")
}

// TestABannerWhoseFileIsGoneIsNoBanner: a row that refers to a file the store
// does not have answers `NotFound`, as a portrait's does.
func TestABannerWhoseFileIsGoneIsNoBanner(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	v := b.bannered(t, ctx, b.ContosoUser, 300, 100)

	_, err := b.Db.ExecContext(ctx, "DELETE FROM flob_ref")
	x.NoError(err)

	_, err = c.Banner(asOverTheWire(ctx, b.ContosoUser), app.HolderBannerRequest_builder{
		Ref: app.HolderRef_builder{Id: v.GetId()}.Build(),
	}.Build())
	x.Equal(codes.NotFound, status.Code(err), "%v", err)
}

// TestABannerIsServedToABrowserAsThatCall: `GET /banners/{holder}` on
// `server.http` is `HolderService/Banner`, through the listener's chain, and
// answered as a portrait is, as the type the call answers -- an SVG's as
// `image/svg+xml` -- with the pictures' policy on every answer.
func TestABannerIsServedToABrowserAsThatCall(t *testing.T) {
	b, ctx := build(t)
	dana := b.holder(t, ctx, b.Contoso, "dana")
	viewer := b.grantee(t, ctx, "banners", getHolder, bannerMethod)

	h, err := b.Http(ctx, browser(""), b.grpc(t))
	require.NoError(t, err)
	at := cmd.BannersPath + dana.String()

	for _, k := range []struct {
		name, kind string
		image      []byte
	}{
		{"a drawing", portrait.WebP, banner(t, 300, 100, color.NRGBA{200, 40, 40, 255})},
		{"a photograph", portrait.WebP, banner(t, 900, 300, nil)},
		{"an SVG", portrait.SVGType, []byte(drawing)},
	} {
		t.Run(k.name, func(t *testing.T) {
			x := require.New(t)
			digest := bannerFile(b.bannerOf(t, ctx, dana, k.image)).GetRef().GetDigest()

			res, body := fetch(t, h, http.MethodGet, at, plainly(viewer))
			x.Equal(http.StatusOK, res.StatusCode, "%s", body)
			x.Equal(k.kind, res.Header.Get("Content-Type"))
			x.Equal(`"`+digest+`"`, res.Header.Get("ETag"))
			x.Equal("nosniff", res.Header.Get("X-Content-Type-Options"))
			x.Equal(cmd.PictureSecurityPolicy, res.Header.Get("Content-Security-Policy"))
			x.Equal("private, no-cache", res.Header.Get("Cache-Control"))
			x.EqualValues(len(body), res.ContentLength)
			if k.kind != portrait.SVGType {
				bannerSize(t, body)
			}

			res, _ = fetch(t, h, http.MethodGet, at+"?v="+digest, plainly(viewer))
			x.Equal("private, max-age=31536000, immutable", res.Header.Get("Cache-Control"))
			res, _ = fetch(t, h, http.MethodGet, at+"?v=sha256:"+digest[len(digest)-8:], plainly(viewer))
			x.Equal("private, no-cache", res.Header.Get("Cache-Control"), "a digest that is not this file's was kept for good")

			hd := plainly(viewer)
			hd.Set("If-None-Match", `"`+digest+`"`)
			res, body = fetch(t, h, http.MethodGet, at, hd)
			x.Equal(http.StatusNotModified, res.StatusCode)
			x.Equal(cmd.PictureSecurityPolicy, res.Header.Get("Content-Security-Policy"))
			x.Empty(body)

			res, body = fetch(t, h, http.MethodHead, at, plainly(viewer))
			x.Equal(http.StatusOK, res.StatusCode)
			x.Equal(cmd.PictureSecurityPolicy, res.Header.Get("Content-Security-Policy"))
			x.Empty(body)
		})
	}

	t.Run("refused as the call is", func(t *testing.T) {
		x := require.New(t)
		for _, c := range []struct {
			path   string
			header http.Header
			want   int
		}{
			{at, nil, http.StatusUnauthorized},
			{at, plainly(b.grantee(t, ctx, "rows", getHolder)), http.StatusNotFound},
			{cmd.BannersPath + "dana", plainly(viewer), http.StatusBadRequest},
			{cmd.BannersPath + b.holder(t, ctx, b.Contoso, "erin").String(), plainly(viewer), http.StatusNotFound},
		} {
			res, body := fetch(t, h, http.MethodGet, c.path, c.header)
			x.Equal(c.want, res.StatusCode, "%s: %s", c.path, body)
		}
	})

	t.Run("on the access record, naming the person", func(t *testing.T) {
		x := require.New(t)
		x.NoError(b.Access.Flush(ctx))
		rs, err := b.Ent.Access.Query().Where(access.ActionEQ(bannerMethod), access.ActorIdEQ(viewer.Uuid())).All(ctx)
		x.NoError(err)
		seen := 0
		for _, r := range rs {
			if slices.ContainsFunc(r.Subjects, func(v []byte) bool { return bytes.Equal(v, dana.Bytes()) }) {
				seen++
				x.Equal(b.Contoso.Uuid(), r.TenantId)
			}
		}
		x.NotZero(seen, "a banner answered left no row naming whose it is")
	})
}

// TestABannerIsServedOnTheAdminAndControlListeners: each listener that serves
// `/portraits/` serves `/banners/`, through its own chain and its own plane.
func TestABannerIsServedOnTheAdminAndControlListeners(t *testing.T) {
	ctx := t.Context()
	s, c, out := adminDeployment(t, nil)
	k := signIn(t, s, "admin", passwordFrom(t, out))
	require.NotNil(t, k)
	cookie := http.Header{"Cookie": {k.Name + "=" + k.Value}}

	t.Run("admin.http", func(t *testing.T) {
		x := require.New(t)
		tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "newco"}.Build())
		x.NoError(err)
		who, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: tn.GetId()}.Build(), Alias: "alice",
		}.Build())
		x.NoError(err)
		_, err = s.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{
			Ref: app.HolderRef_builder{Id: who.GetId()}.Build(), DateUpdated: who.GetDateUpdated(),
			Image: banner(t, 300, 100, color.NRGBA{200, 30, 30, 255}),
		}.Build())
		x.NoError(err)

		g, err := s.GrpcAdmin(ctx, c)
		x.NoError(err)
		h, err := s.AdminHttp(ctx, c, g)
		x.NoError(err)

		at := cmd.BannersPath + pdid.Id(who.GetId()).String()
		res, body := fetch(t, h, http.MethodGet, at, cookie)
		x.Equal(http.StatusOK, res.StatusCode, "%s", body)
		x.Equal([]int{300, 100}, bannerSize(t, body))

		res, _ = fetch(t, h, http.MethodGet, at, nil)
		x.Equal(http.StatusUnauthorized, res.StatusCode)
	})

	t.Run("control.http", func(t *testing.T) {
		x := require.New(t)
		g, err := s.GrpcControl(ctx, c)
		x.NoError(err)
		me, err := app.NewMeServiceClient(pdtest.Serve(t, g)).Get(
			metadata.AppendToOutgoingContext(ctx, "cookie", k.Name+"="+k.Value), app.MeGetRequest_builder{}.Build())
		x.NoError(err)
		row, err := s.Control.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: me.GetId()}.Build()}.Build())
		x.NoError(err)
		_, err = s.Control.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{
			Ref: app.HolderRef_builder{Id: me.GetId()}.Build(), DateUpdated: row.GetDateUpdated(),
			Image: banner(t, 90, 30, color.NRGBA{30, 30, 200, 255}),
		}.Build())
		x.NoError(err)

		h, err := s.ControlHttp(ctx, c, g)
		x.NoError(err)

		res, body := fetch(t, h, http.MethodGet, cmd.BannersPath+pdid.Id(me.GetId()).String(), cookie)
		x.Equal(http.StatusOK, res.StatusCode, "%s", body)
		x.Equal([]int{90, 30}, bannerSize(t, body))
	})
}

// TestBannersAreNotServedWhereThePageKeepsItsOwn: a page's build with a
// `banners` of its own would be answered with a banner in its place, so a
// start with one is refused, naming the setting.
func TestBannersAreNotServedWhereThePageKeepsItsOwn(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	dir := t.TempDir()
	x.NoError(os.MkdirAll(filepath.Join(dir, "banners"), 0o755))
	x.NoError(os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html>"), 0o644))

	_, err := b.Http(ctx, browser(dir), b.grpc(t))
	x.ErrorContains(err, "server.console.dir")
	x.ErrorContains(err, cmd.BannersPath)
}
