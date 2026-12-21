package cmd_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"image/color"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdpb"
	"github.com/lesomnus/payday/trail"

	"github.com/lesomnus/roster/internal/ent/access"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/forget"
)

const originalMethod = "/roster.HolderService/Original"

// A holder's two pictures as edits (#780): `Portray` and `ChangeBanner` keep
// the original they were sent, the crop rendered of it and the files
// rendered, in `portrait` and `banner`.

// writer is what writes a picture: the layer below (`b.Ungated.Holder()`),
// or a client over the wire ([overWire]).
type writer interface {
	Portray(context.Context, *app.HolderPortrayRequest) (*app.Holder, error)
	ChangeBanner(context.Context, *app.HolderChangeBannerRequest) (*app.Holder, error)
}

// overWire is a client over the wire as a [writer].
type overWire struct{ c app.HolderServiceClient }

func (w overWire) Portray(ctx context.Context, r *app.HolderPortrayRequest) (*app.Holder, error) {
	return w.c.Portray(ctx, r)
}

func (w overWire) ChangeBanner(ctx context.Context, r *app.HolderChangeBannerRequest) (*app.Holder, error) {
	return w.c.ChangeBanner(ctx, r)
}

// pictureWay is one of the two pictures, as a test writes and reads it.
type pictureWay struct {
	name    string
	picture app.HolderPicture

	// write is the picture's write, sent `image` and `crop` (nil sends none).
	write func(ctx context.Context, c writer, ref *app.HolderRef, at *app.Holder, image []byte, crop *pdpb.ImageCrop) (*app.Holder, error)

	// edit is the picture's field, as the row has it.
	edit func(*app.Holder) *pdpb.EditableImage
}

var pictureWays = []pictureWay{
	{
		name:    "portrait",
		picture: app.HolderPicture_HOLDER_PICTURE_PORTRAIT,
		write: func(ctx context.Context, c writer, ref *app.HolderRef, at *app.Holder, image []byte, crop *pdpb.ImageCrop) (*app.Holder, error) {
			return c.Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref, DateUpdated: at.GetDateUpdated(), Image: image, Crop: crop}.Build())
		},
		edit: (*app.Holder).GetPortrait,
	},
	{
		name:    "banner",
		picture: app.HolderPicture_HOLDER_PICTURE_BANNER,
		write: func(ctx context.Context, c writer, ref *app.HolderRef, at *app.Holder, image []byte, crop *pdpb.ImageCrop) (*app.Holder, error) {
			return c.ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{Ref: ref, DateUpdated: at.GetDateUpdated(), Image: image, Crop: crop}.Build())
		},
		edit: (*app.Holder).GetBanner,
	},
}

// drawn is a drawing 600 by 300 whose left third is `c`: a picture whose
// every crop is a different file.
func drawn(t *testing.T, c color.Color) []byte {
	t.Helper()
	return banner(t, 600, 300, c)
}

// cropOf is a crop of four insets and a turn.
func cropOf(l, t, r, b, rotation float64) *pdpb.ImageCrop {
	return pdpb.ImageCrop_builder{Left: l, Top: t, Right: r, Bottom: b, Rotation: rotation}.Build()
}

// leftHalf is the crop that keeps the left half.
func leftHalf() *pdpb.ImageCrop { return cropOf(0, 0, 0.5, 0, 0) }

// variantsOf is the digests of an edit's variants, each once, ascending.
func variantsOf(e *pdpb.EditableImage) []string {
	out := []string{}
	for _, v := range e.GetVariants() {
		out = append(out, v.GetFile().GetRef().GetDigest())
	}

	return out
}

// originalOf is the digest of an edit's original, "" for none.
func originalOf(e *pdpb.EditableImage) string {
	return e.GetOriginal().GetFile().GetRef().GetDigest()
}

// answers is that `Portrait` -- at each size -- or `Banner` answers the file
// of the variant it is to, `NotFound` where there is none: the portrait's
// small the first, its large the last, the banner the one.
func (w pictureWay) answers(t *testing.T, ctx context.Context, c app.HolderServiceServer, v *app.Holder) {
	t.Helper()
	x := require.New(t)
	ref := app.HolderRef_builder{Id: v.GetId()}.Build()
	vs := w.edit(v).GetVariants()
	want := func(last bool) string {
		if len(vs) == 0 {
			return ""
		}
		if last {
			return vs[len(vs)-1].GetFile().GetRef().GetDigest()
		}
		return vs[0].GetFile().GetRef().GetDigest()
	}
	check := func(digest string, err error, want string) {
		t.Helper()
		if want == "" {
			x.Equal(codes.NotFound, status.Code(err), "%v", err)
			return
		}
		x.NoError(err)
		x.Equal(want, digest)
	}
	if w.name == "banner" {
		res, err := c.Banner(ctx, app.HolderBannerRequest_builder{Ref: ref}.Build())
		check(res.GetDigest(), err, want(false))
		return
	}
	for size, last := range map[app.PortraitSize]bool{
		app.PortraitSize_PORTRAIT_SIZE_UNSPECIFIED: false,
		app.PortraitSize_PORTRAIT_SIZE_SMALL:       false,
		app.PortraitSize_PORTRAIT_SIZE_LARGE:       true,
	} {
		res, err := c.Portrait(ctx, app.HolderPortraitRequest_builder{Ref: ref, Size: size}.Build())
		check(res.GetDigest(), err, want(last))
	}
}

// TestEachOfTheFourWaysAPictureIsWrittenGoesAsItSays: an image with no crop,
// an image and a crop, a crop and no image, and neither, for the portrait
// and for the banner.
func TestEachOfTheFourWaysAPictureIsWrittenGoesAsItSays(t *testing.T) {
	for _, w := range pictureWays {
		t.Run(w.name, func(t *testing.T) {
			b, ctx := build(t)
			c := b.Ungated.Holder()
			ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()
			at := func() *app.Holder {
				v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
				require.NoError(t, err)
				return v
			}

			t.Run("an image, with no crop or one of zeros, is kept with its original", func(t *testing.T) {
				for _, crop := range []*pdpb.ImageCrop{nil, cropOf(0, 0, 0, 0, 0)} {
					x := require.New(t)
					v, err := w.write(ctx, c, ref, at(), drawn(t, color.NRGBA{200, 30, 30, 255}), crop)
					x.NoError(err)
					e := w.edit(v)
					x.NotEmpty(originalOf(e), "no original kept")
					x.Equal(uint32(600), e.GetOriginal().GetWidth())
					x.Equal(uint32(300), e.GetOriginal().GetHeight())
					x.NotEmpty(e.GetVariants())
					if w.name == "portrait" {
						x.True(proto.Equal(cropOf(1.0/4, 0, 1.0/4, 0, 0), e.GetCrop()), "the portrait of a wide image is not its centred square: %v", e.GetCrop())
					} else {
						x.False(e.HasCrop(), "a banner kept whole says a crop: %v", e.GetCrop())
					}
					w.answers(t, ctx, c, v)
				}
			})

			t.Run("an image and a crop is the same, of that crop", func(t *testing.T) {
				x := require.New(t)
				v, err := w.write(ctx, c, ref, at(), drawn(t, color.NRGBA{30, 200, 30, 255}), leftHalf())
				x.NoError(err)
				e := w.edit(v)
				x.NotEmpty(originalOf(e))
				x.True(proto.Equal(leftHalf(), e.GetCrop()), "%v", e.GetCrop())
				if w.name == "banner" {
					x.Equal(uint32(300), e.GetVariants()[0].GetWidth(), "a banner of the left half is not its size")
					x.Equal(uint32(300), e.GetVariants()[0].GetHeight())
				}
				w.answers(t, ctx, c, v)
			})

			t.Run("a crop and no image is a new crop of the original the row has", func(t *testing.T) {
				x := require.New(t)
				was := w.edit(at())
				v, err := w.write(ctx, c, ref, at(), nil, cropOf(0.5, 0, 0, 0, 0))
				x.NoError(err)
				e := w.edit(v)
				x.True(proto.Equal(was.GetOriginal(), e.GetOriginal()), "the original is not written back as it was")
				x.True(proto.Equal(cropOf(0.5, 0, 0, 0, 0), e.GetCrop()), "%v", e.GetCrop())
				x.NotEqual(variantsOf(was), variantsOf(e), "a new crop rendered the same files")
				w.answers(t, ctx, c, v)

				// Even a crop of zeros is a new crop, not the picture taken away.
				v, err = w.write(ctx, c, ref, at(), nil, cropOf(0, 0, 0, 0, 0))
				x.NoError(err)
				x.Equal(originalOf(was), originalOf(w.edit(v)))
				x.NotEmpty(w.edit(v).GetVariants())
				w.answers(t, ctx, c, v)
			})

			t.Run("neither takes the picture away, and leaves an empty edit", func(t *testing.T) {
				x := require.New(t)
				v, err := w.write(ctx, c, ref, at(), nil, nil)
				x.NoError(err)
				x.NotNil(w.edit(v), "taken away is written null")
				x.True(proto.Equal(&pdpb.EditableImage{}, w.edit(v)), "%v", w.edit(v))
				w.answers(t, ctx, c, v)
			})
		})
	}
}

// TestANewCropKeepsTheOriginalsFileAndReplacesTheVariants: the original a
// new crop is rendered of is the file it was, still in the store; the
// variants it replaced are erased.
func TestANewCropKeepsTheOriginalsFileAndReplacesTheVariants(t *testing.T) {
	for _, w := range pictureWays {
		t.Run(w.name, func(t *testing.T) {
			x := require.New(t)
			b, ctx := build(t)
			c := b.Ungated.Holder()
			ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()
			v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)

			v, err = w.write(ctx, c, ref, v, drawn(t, color.NRGBA{30, 30, 200, 255}), nil)
			x.NoError(err)
			was := w.edit(v)

			v, err = w.write(ctx, c, ref, v, nil, leftHalf())
			x.NoError(err)
			now := w.edit(v)

			x.Equal(originalOf(was), originalOf(now))
			x.True(b.kept(t, ctx, b.Contoso, originalOf(now)), "the original a new crop kept is not in the store")
			for _, d := range variantsOf(was) {
				x.NotContains(variantsOf(now), d)
				if d == originalOf(now) {
					// A banner kept whole is its original's file.
					continue
				}
				x.False(b.kept(t, ctx, b.Contoso, d), "a variant replaced is still in the store")
			}
			for _, d := range variantsOf(now) {
				x.True(b.kept(t, ctx, b.Contoso, d))
			}
		})
	}
}

// TestANewCropOfAPictureWithNoOriginalIsRefusedSayingToSendTheImage: no
// picture, a picture kept before originals were, and an original the store
// has lost are each refused, and nothing is written.
func TestANewCropOfAPictureWithNoOriginalIsRefusedSayingToSendTheImage(t *testing.T) {
	for _, w := range pictureWays {
		t.Run(w.name, func(t *testing.T) {
			b, ctx := build(t)
			c := b.Ungated.Holder()
			ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()
			refused := func(t *testing.T) {
				t.Helper()
				x := require.New(t)
				v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
				x.NoError(err)
				_, err = w.write(ctx, c, ref, v, nil, leftHalf())
				x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
				x.Contains(status.Convert(err).Message(), "send the image")

				after, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
				x.NoError(err)
				x.True(proto.Equal(v, after), "a refused crop wrote the row")
			}

			t.Run("no picture", refused)

			t.Run("a picture kept with no original", func(t *testing.T) {
				x := require.New(t)
				v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
				x.NoError(err)
				v, err = w.write(ctx, c, ref, v, drawn(t, color.Black), nil)
				x.NoError(err)

				// Its variants, and no original: no write of roster's makes
				// one, and the refusal does not lean on that.
				e := proto.Clone(w.edit(v)).(*pdpb.EditableImage)
				e.ClearOriginal()
				e.ClearCrop()
				u := b.Ent.Holder.UpdateOneId(b.ContosoUser.Uuid())
				if w.name == "portrait" {
					u.SetPortrait(e)
				} else {
					u.SetBanner(e)
				}
				x.NoError(u.Exec(ctx))

				refused(t)
			})

			t.Run("an original the store does not have", func(t *testing.T) {
				x := require.New(t)
				v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
				x.NoError(err)
				_, err = w.write(ctx, c, ref, v, drawn(t, color.White), nil)
				x.NoError(err)
				_, err = b.Db.ExecContext(ctx, "DELETE FROM flob_ref")
				x.NoError(err)

				refused(t)
			})
		})
	}
}

// TestAPictureTakenAwayErasesItsOriginalAndItsVariants.
func TestAPictureTakenAwayErasesItsOriginalAndItsVariants(t *testing.T) {
	for _, w := range pictureWays {
		t.Run(w.name, func(t *testing.T) {
			x := require.New(t)
			b, ctx := build(t)
			c := b.Ungated.Holder()
			ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()
			v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)

			v, err = w.write(ctx, c, ref, v, drawn(t, color.NRGBA{120, 0, 120, 255}), leftHalf())
			x.NoError(err)
			files := append(variantsOf(w.edit(v)), originalOf(w.edit(v)))
			for _, d := range files {
				x.True(b.kept(t, ctx, b.Contoso, d))
			}

			_, err = w.write(ctx, c, ref, v, nil, nil)
			x.NoError(err)
			for _, d := range files {
				x.False(b.kept(t, ctx, b.Contoso, d), "a file of the picture taken away is still in the store")
			}
		})
	}
}

// TestAWriteOfAPictureRefusedForItsVersionErasesWhatItClaimedAndLeavesTheRow:
// a write against a row that had moved -- an image, or a new crop -- lets go
// of what it uploaded, and erases nothing the row refers to, the original a
// new crop would have kept included.
func TestAWriteOfAPictureRefusedForItsVersionErasesWhatItClaimedAndLeavesTheRow(t *testing.T) {
	for _, w := range pictureWays {
		t.Run(w.name, func(t *testing.T) {
			x := require.New(t)
			b, ctx := build(t)
			c := b.Ungated.Holder()
			ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()
			stale, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)
			v, err := w.write(ctx, c, ref, stale, drawn(t, color.NRGBA{0, 120, 120, 255}), nil)
			x.NoError(err)
			has := append(variantsOf(w.edit(v)), originalOf(w.edit(v)))
			// What the store holds for the tenant: each file it has claimed.
			// (The bytes of a file no tenant claims are swept apart from this.)
			files := func() int {
				var n int
				x.NoError(b.Db.QueryRowContext(ctx, "SELECT count(*) FROM flob_ref").Scan(&n))
				return n
			}
			before := files()

			for _, k := range []struct {
				name  string
				image []byte
				crop  *pdpb.ImageCrop
			}{
				{"an image", drawn(t, color.NRGBA{250, 200, 0, 255}), nil},
				{"an image and a crop", drawn(t, color.NRGBA{250, 0, 200, 255}), leftHalf()},
				{"a new crop", nil, leftHalf()},
			} {
				_, err := w.write(ctx, c, ref, stale, k.image, k.crop)
				x.Equal(codes.Aborted, status.Code(err), "%s: %v", k.name, err)
				x.Equal(before, files(), "%s: the store is not as it was", k.name)
			}

			after, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)
			x.Equal(v.GetDateUpdated().AsTime(), after.GetDateUpdated().AsTime(), "a refused write wrote the row")
			x.True(proto.Equal(w.edit(v), w.edit(after)), "a refused write wrote the picture")
			for _, d := range has {
				x.True(b.kept(t, ctx, b.Contoso, d), "a refused write erased a file the row refers to")
			}
		})
	}
}

// TestPortraitAndBannerAnswerTheVariantsAfterEveryWrite: what `Portrait`
// and `Banner` answer, and the routes with them, is the edit's variants --
// the portrait's first at the small size and its last at the large, the
// banner's one -- whichever way it was written.
func TestPortraitAndBannerAnswerTheVariantsAfterEveryWrite(t *testing.T) {
	for _, w := range pictureWays {
		t.Run(w.name, func(t *testing.T) {
			x := require.New(t)
			b, ctx := build(t)
			c := b.Ungated.Holder()
			ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()
			v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)

			for _, k := range []struct {
				image []byte
				crop  *pdpb.ImageCrop
			}{
				{drawn(t, color.NRGBA{10, 20, 30, 255}), nil},
				{nil, leftHalf()},
				{drawn(t, color.NRGBA{30, 20, 10, 255}), cropOf(0.1, 0.1, 0.1, 0.1, 30)},
				{nil, cropOf(0, 0, 0, 0, 0)},
				{face(t, 64, color.Black), nil},
				{nil, nil},
			} {
				v, err = w.write(ctx, c, ref, v, k.image, k.crop)
				x.NoError(err)
				w.answers(t, ctx, c, v)
			}
		})
	}
}

// TestACropThatMakesNoRectangleIsRefusedAtItsFieldOverTheWire, before any
// image is read: a caller's form puts the answer by the box it came from.
func TestACropThatMakesNoRectangleIsRefusedAtItsFieldOverTheWire(t *testing.T) {
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	as := asOverTheWire(ctx, b.ContosoUser)
	ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()

	for _, w := range pictureWays {
		for _, k := range []struct {
			crop  *pdpb.ImageCrop
			field string
		}{
			{cropOf(-0.1, 0, 0, 0, 0), "crop.left"},
			{cropOf(0, -0.1, 0, 0, 0), "crop.top"},
			{cropOf(0.6, 0, 0.4, 0, 0), "crop.right"},
			{cropOf(0, 0.5, 0, 0.5, 0), "crop.bottom"},
		} {
			t.Run(w.name+" "+k.field, func(t *testing.T) {
				x := require.New(t)
				v, err := c.Get(as, app.HolderGetRequest_builder{Ref: ref}.Build())
				x.NoError(err)
				_, err = w.write(as, overWire{c}, ref, v, drawn(t, color.Black), k.crop)
				x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
				vs := pderr.Violations(err)
				x.Len(vs, 1, "%v", err)
				x.Equal(k.field, vs[0].Field)
			})
		}
	}
}

// TestAnOriginalIsReadByACallOfItsOwn: `HolderService/Original` answers the
// original's bytes, its type, its digest and its size, to somebody about
// themselves and to a role that names it; a role that names `Portrait` and
// `Banner` and not `Original` is refused it, as one that holds `Get` alone is
// refused the face.
func TestAnOriginalIsReadByACallOfItsOwn(t *testing.T) {
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	dana := b.holder(t, ctx, b.Contoso, "dana")
	ref := app.HolderRef_builder{Id: dana.Bytes()}.Build()
	v := b.portrayed(t, ctx, dana, 300)
	v = b.bannered(t, ctx, dana, 600, 200)
	ask := func(as context.Context, picture app.HolderPicture) (*app.HolderOriginalResponse, error) {
		return c.Original(as, app.HolderOriginalRequest_builder{Ref: ref, Picture: picture}.Build())
	}
	answered := func(t *testing.T, as context.Context) {
		t.Helper()
		x := require.New(t)
		for _, w := range pictureWays {
			res, err := ask(as, w.picture)
			x.NoError(err, w.name)
			o := w.edit(v).GetOriginal()
			x.Equal(o.GetFile().GetRef().GetDigest(), res.GetDigest())
			x.Equal(o.GetFile().GetMediaType(), res.GetMediaType())
			x.Equal(o.GetWidth(), res.GetWidth())
			x.Equal(o.GetHeight(), res.GetHeight())
			x.Equal([]int{int(o.GetWidth()), int(o.GetHeight())}, bannerSize(t, res.GetImage()))
		}
	}

	t.Run("to somebody about themselves, with no role", func(t *testing.T) {
		answered(t, asOverTheWire(ctx, dana))
	})

	t.Run("to a role that names it", func(t *testing.T) {
		answered(t, asOverTheWire(ctx, b.grantee(t, ctx, "originals", getHolder, originalMethod)))
	})

	t.Run("and not to a role that names Portrait and Banner", func(t *testing.T) {
		x := require.New(t)
		as := asOverTheWire(ctx, b.grantee(t, ctx, "pictures", getHolder, portraitMethod, bannerMethod))
		_, err := c.Banner(as, app.HolderBannerRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		for _, w := range pictureWays {
			_, err := ask(as, w.picture)
			x.Equal(codes.NotFound, status.Code(err), "%s: %v", w.name, err)
		}
	})

	t.Run("a picture unnamed is refused at its field", func(t *testing.T) {
		x := require.New(t)
		_, err := ask(asOverTheWire(ctx, dana), app.HolderPicture_HOLDER_PICTURE_UNSPECIFIED)
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		vs := pderr.Violations(err)
		x.Len(vs, 1)
		x.Equal("picture", vs[0].Field)
	})

	t.Run("NotFound with no original", func(t *testing.T) {
		x := require.New(t)
		erin := b.holder(t, ctx, b.Contoso, "erin")
		for _, w := range pictureWays {
			_, err := c.Original(asOverTheWire(ctx, erin), app.HolderOriginalRequest_builder{
				Ref: app.HolderRef_builder{Id: erin.Bytes()}.Build(), Picture: w.picture,
			}.Build())
			x.Equal(codes.NotFound, status.Code(err), "%s: %v", w.name, err)
			x.Contains(status.Convert(err).Message(), "no original")
		}
	})

	t.Run("on the access record, naming the person", func(t *testing.T) {
		x := require.New(t)
		x.NoError(b.Access.Flush(ctx))
		rs, err := b.Ent.Access.Query().Where(access.ActionEQ(originalMethod), access.KindEQ("read")).All(ctx)
		x.NoError(err)
		seen := 0
		for _, r := range rs {
			if slices.ContainsFunc(r.Subjects, func(v []byte) bool { return bytes.Equal(v, dana.Bytes()) }) {
				seen++
				x.Equal(b.Contoso.Uuid(), r.TenantId)
			}
		}
		x.NotZero(seen, "an original answered left no row naming whose it is")
	})
}

// TestForgettingSomebodyErasesTheirOriginals, with the rest of their
// pictures' files.
func TestForgettingSomebodyErasesTheirOriginals(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	erin := b.holder(t, ctx, b.Contoso, "erin")
	b.portrayed(t, ctx, erin, 300)
	v := b.bannered(t, ctx, erin, 600, 200)
	originals := []string{originalOf(v.GetPortrait()), originalOf(v.GetBanner())}
	for _, d := range originals {
		x.NotEmpty(d)
		x.True(b.kept(t, ctx, b.Contoso, d))
	}

	_, err := forget.Forget(ctx, b.Ent, b.Assets, erin, trail.Policy{}, audit.Contents{}, nil)
	x.NoError(err)
	for _, d := range originals {
		x.False(b.kept(t, ctx, b.Contoso, d), "an original of somebody forgotten is still in the store")
	}
}

// TestPicturesAnEarlierBuildKeptReadAsNoPicture: nothing an earlier build
// kept of a picture is carried (#780). A row whose `portrait` holds the
// inline renditions a build before #692 kept, and whose `banner` holds the
// bare file a build before #780 kept, is read without an error and as no
// picture -- the stored message's scan passes over names it does not have --
// and the two writes then keep new pictures that read back.
func TestPicturesAnEarlierBuildKeptReadAsNoPicture(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	c := b.Ungated.Holder()
	who := b.holder(t, ctx, b.Contoso, "ola")
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()

	inline := `{"renditions":[{"size":128,"uri":"data:image/jpeg;base64,` +
		base64.StdEncoding.EncodeToString(face(t, 8, color.Black)) + `"}]}`
	file := `{"ref":{"digest":"sha256:` + strings.Repeat("ab", 32) + `","size":"1234"},"name":"banner.png","mediaType":"image/png"}`
	query := `UPDATE holder SET portrait = ?, banner = ? WHERE id = ?`
	if b.Dialect == config.DialectPostgres {
		query = `UPDATE holder SET portrait = $1, banner = $2 WHERE id = $3`
	}
	_, err := b.Db.ExecContext(ctx, query, inline, file, who.Uuid())
	x.NoError(err)

	v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
	x.NoError(err, "a row with an earlier build's picture is not read")
	x.Empty(v.GetPortrait().GetVariants())
	x.False(v.GetPortrait().HasOriginal())
	x.Empty(v.GetBanner().GetVariants())
	x.False(v.GetBanner().HasOriginal())

	_, err = c.Portrait(ctx, app.HolderPortraitRequest_builder{Ref: ref}.Build())
	x.Equal(codes.NotFound, status.Code(err), "%v", err)
	_, err = c.Banner(ctx, app.HolderBannerRequest_builder{Ref: ref}.Build())
	x.Equal(codes.NotFound, status.Code(err), "%v", err)
	for _, w := range pictureWays {
		_, err = c.Original(ctx, app.HolderOriginalRequest_builder{Ref: ref, Picture: w.picture}.Build())
		x.Equal(codes.NotFound, status.Code(err), "%s: %v", w.name, err)
	}

	// And a picture chosen now is kept, and read back with its original.
	for _, w := range pictureWays {
		v, err = c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		v, err = w.write(ctx, c, ref, v, drawn(t, color.NRGBA{40, 160, 40, 255}), nil)
		x.NoError(err, w.name)
		x.NotEmpty(w.edit(v).GetVariants(), w.name)
		w.answers(t, ctx, c, v)
		res, err := c.Original(ctx, app.HolderOriginalRequest_builder{Ref: ref, Picture: w.picture}.Build())
		x.NoError(err, w.name)
		x.Equal(originalOf(w.edit(v)), res.GetDigest())
	}
}
