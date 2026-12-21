package portrait_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/server/portrait"
)

// bannerRead is a banner read back the way a browser reads it: an image of
// the type it says, of the size it says.
func bannerRead(t *testing.T, v portrait.Banner) image.Image {
	t.Helper()
	x := require.New(t)

	var m image.Image
	var err error
	switch v.MediaType {
	case portrait.BannerPNG:
		m, err = png.Decode(bytes.NewReader(v.Image))
	case portrait.BannerJPEG:
		m, err = jpeg.Decode(bytes.NewReader(v.Image))
	default:
		x.Failf("a banner of no type roster writes", "%q", v.MediaType)
	}
	x.NoError(err, "not the %s it says it is", v.MediaType)
	x.Equal(image.Rect(0, 0, v.Width, v.Height), m.Bounds())

	return m
}

// bannerOf renders `b` as a banner, which is to succeed.
func bannerOf(t *testing.T, b []byte) portrait.Banner {
	t.Helper()
	v, err := portrait.RenderBanner(t.Context(), b)
	require.NoError(t, err)

	return v
}

// bannerCorners is an image w by h whose four quarters are four colours:
// top left, top right, bottom left, bottom right.
func bannerCorners(w, h int, tl, tr, bl, br color.Color) *image.NRGBA {
	return paint(w, h, func(x, y int) color.Color {
		switch {
		case x < w/2 && y < h/2:
			return tl
		case y < h/2:
			return tr
		case x < w/2:
			return bl
		default:
			return br
		}
	})
}

// TestABannerThatFitsIsKeptAtItsOwnSize: nothing is enlarged, and an image
// within the box is the image, pixel for pixel.
func TestABannerThatFitsIsKeptAtItsOwnSize(t *testing.T) {
	for _, s := range []image.Point{{1, 1}, {300, 100}, {portrait.BannerWide, portrait.BannerHigh}, {100, 512}, {1536, 20}} {
		t.Run(fmt.Sprintf("%dx%d", s.X, s.Y), func(t *testing.T) {
			x := require.New(t)
			m := bannerCorners(s.X, s.Y, orientRed, orientGreen, orientBlue, orientYellow)
			v := bannerOf(t, encoded(t, m))
			x.Equal([]int{s.X, s.Y}, []int{v.Width, v.Height})
			x.Equal(portrait.BannerPNG, v.MediaType)

			got := bannerRead(t, v)
			for _, at := range []image.Point{{0, 0}, {s.X - 1, 0}, {0, s.Y - 1}, {s.X - 1, s.Y - 1}, {s.X / 2, s.Y / 2}} {
				x.Equal(color.NRGBAModel.Convert(m.At(at.X, at.Y)), color.NRGBAModel.Convert(got.At(at.X, at.Y)), "at %v", at)
			}
		})
	}
}

// TestABannerFitsTheBoxWithItsShapeKept: a wide image, a tall one and a
// square one are each made to fit within 1536 by 512, the scale the smaller
// of the two that would fit each side, and none is cropped: the four corners
// of what is kept are the four corners of what was sent.
func TestABannerFitsTheBoxWithItsShapeKept(t *testing.T) {
	x := require.New(t)
	x.Equal([]int{1536, 512}, []int{portrait.BannerWide, portrait.BannerHigh}, "the box is said in `holder.ext.proto` and the manual by these numbers")

	for _, c := range []struct {
		name string
		w, h int
		want []int
	}{
		{"wide", 2000, 400, []int{1536, 307}},
		{"wide, to the height", 2000, 1000, []int{1024, 512}},
		{"tall", 300, 1200, []int{128, 512}},
		{"square", 1000, 1000, []int{512, 512}},
		{"a sliver", 2048, 1, []int{1536, 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			v := bannerOf(t, encoded(t, bannerCorners(c.w, c.h, orientRed, orientGreen, orientBlue, orientYellow)))
			x.Equal(c.want, []int{v.Width, v.Height})
			if c.h < 4 {
				return
			}

			got := bannerRead(t, v)
			last := image.Pt(v.Width-1, v.Height-1)
			near(t, orientRed, got.At(0, 0))
			near(t, orientGreen, got.At(last.X, 0))
			near(t, orientBlue, got.At(0, last.Y))
			near(t, orientYellow, got.At(last.X, last.Y))
		})
	}
}

// TestATransparentBannerIsAPNGAndKeepsItsTransparency: a mark drawn over a
// page's own ground is drawn with nothing around it. What is clear stays
// clear, and a pixel half transparent is still half transparent, of the
// colour it was -- nothing is drawn over white on the way, as a portrait's is.
func TestATransparentBannerIsAPNGAndKeepsItsTransparency(t *testing.T) {
	for _, s := range []image.Point{{400, 200}, {3000 / 2, 1000}} {
		t.Run(fmt.Sprintf("%dx%d", s.X, s.Y), func(t *testing.T) {
			x := require.New(t)
			m := paint(s.X, s.Y, func(x, _ int) color.Color {
				switch {
				case x < s.X/3:
					return color.NRGBA{}
				case x < 2*s.X/3:
					return color.NRGBA{200, 40, 40, 128}
				default:
					return color.NRGBA{30, 90, 200, 255}
				}
			})
			v := bannerOf(t, encoded(t, m))
			x.Equal(portrait.BannerPNG, v.MediaType)

			got := bannerRead(t, v)
			at := func(f float64) color.NRGBA {
				return color.NRGBAModel.Convert(got.At(int(f*float64(v.Width)), v.Height/2)).(color.NRGBA)
			}
			x.Equal(uint8(0), at(1.0/6).A, "a clear pixel was kept as something")
			half := at(0.5)
			x.InDelta(128, int(half.A), 2, "a half transparent pixel is %v", half)
			near(t, color.NRGBA{200, 40, 40, 255}, color.NRGBA{half.R, half.G, half.B, 255})
			x.Equal(color.NRGBA{30, 90, 200, 255}, at(5.0/6))
		})
	}
}

// bannerPhotograph is an opaque image w by h that weighs as a photograph
// does: colour that changes everywhere, a little at a time, which a PNG keeps
// every bit of and a JPEG does not.
func bannerPhotograph(w, h int) *image.NRGBA {
	r := rand.New(rand.NewPCG(7, 7))

	return paint(w, h, func(x, y int) color.Color {
		n := func() uint8 { return uint8(r.IntN(24)) }
		return color.NRGBA{uint8(x*200/w) + n(), uint8(y*200/h) + n(), 90 + n(), 255}
	})
}

// TestADrawingIsKeptWithoutLossAndAPhotographIsNot: with no transparency, a
// banner is a PNG where that weighs no more than [portrait.LosslessUnder], and
// a JPEG where it would weigh more.
func TestADrawingIsKeptWithoutLossAndAPhotographIsNot(t *testing.T) {
	x := require.New(t)
	x.Equal(256<<10, portrait.LosslessUnder)

	drawing := bannerCorners(portrait.BannerWide, portrait.BannerHigh, orientRed, color.White, color.White, orientBlue)
	v := bannerOf(t, encoded(t, drawing))
	x.Equal(portrait.BannerPNG, v.MediaType, "a drawing of %d bytes was kept as a JPEG", len(v.Image))
	x.LessOrEqual(len(v.Image), portrait.LosslessUnder)

	photo := bannerPhotograph(portrait.BannerWide, portrait.BannerHigh)
	var lossless bytes.Buffer
	x.NoError(png.Encode(&lossless, photo))
	x.Greater(lossless.Len(), portrait.LosslessUnder, "the photograph is too light as a PNG to prove anything")

	b := encoded(t, photo)
	x.LessOrEqual(len(b), portrait.MaxBytes)
	v = bannerOf(t, b)
	x.Equal(portrait.BannerJPEG, v.MediaType, "a photograph was kept as a PNG of %d bytes", len(v.Image))
	x.Less(len(v.Image), portrait.LosslessUnder)
	bannerRead(t, v)
}

// TestATransparentBannerTooHeavyToKeepIsRefused: kept with its
// transparency, a banner is a PNG whatever it weighs, and one over
// [portrait.MaxBannerFile] is refused, saying what it weighs, what the most
// is, and what to send instead.
//
// What is sent is kept smaller where it is heavier than an original may be
// (`edit.go`), and a banner is made of that, so it is a crop that makes one
// heavier than it was sent: a pattern a PNG keeps in a few bytes, turned, is
// every pixel a blend no compression can find.
func TestATransparentBannerTooHeavyToKeepIsRefused(t *testing.T) {
	x := require.New(t)
	x.Equal(1<<20, portrait.MaxBannerFile)

	// A tile of colours at random, each a little transparent, repeated
	// across the box: light as it is sent and as its original is kept.
	r := rand.New(rand.NewPCG(9, 9))
	const tile = 32
	var px [tile][tile]color.NRGBA
	for y := range tile {
		for x := range tile {
			px[y][x] = color.NRGBA{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(100 + r.IntN(150))}
		}
	}
	m := image.NewNRGBA(image.Rect(0, 0, portrait.BannerWide, portrait.BannerHigh))
	for y := range portrait.BannerHigh {
		for x := range portrait.BannerWide {
			m.SetNRGBA(x, y, px[y%tile][x%tile])
		}
	}
	b := encoded(t, m)
	x.LessOrEqual(len(b), portrait.MaxBytes, "the wire would not take this, so it proves nothing")
	bannerOf(t, b)

	_, err := portrait.RenderBannerCrop(t.Context(), b, pdpb.ImageCrop_builder{Rotation: 30}.Build())
	x.ErrorIs(err, portrait.ErrTooLarge)
	x.ErrorContains(err, "transparency")
	x.ErrorContains(err, fmt.Sprint(portrait.MaxBannerFile))
	x.ErrorContains(err, "smaller")
}

// TestATransparentBannerTooHeavyAsSentIsKeptSmaller: an image whose
// transparency is heavier than a banner may be, as it is sent, is kept
// smaller as its original is (`edit.go`), and its banner is made of that.
// It was refused before originals were kept.
func TestATransparentBannerTooHeavyAsSentIsKeptSmaller(t *testing.T) {
	x := require.New(t)

	// Two hundred and fifty-six colours, each a little transparent, one to a
	// pixel at random: a byte a pixel as it is sent, four as it is kept, and
	// nothing either compression can find.
	r := rand.New(rand.NewPCG(9, 9))
	pal := make(color.Palette, 256)
	for i := range pal {
		pal[i] = color.NRGBA{uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(r.IntN(256)), uint8(100 + r.IntN(150))}
	}
	m := image.NewPaletted(image.Rect(0, 0, portrait.BannerWide, portrait.BannerHigh), pal)
	for i := range m.Pix {
		m.Pix[i] = uint8(r.IntN(256))
	}
	b := encoded(t, m)
	x.LessOrEqual(len(b), portrait.MaxBytes, "the wire would not take this, so it proves nothing")

	v := bannerOf(t, b)
	x.Equal(portrait.BannerPNG, v.MediaType)
	x.LessOrEqual(len(v.Image), portrait.MaxBannerFile)
	x.LessOrEqual(len(v.Original.Image), portrait.MaxOriginalFile)
	x.Less(v.Width, portrait.BannerWide)
	x.Equal([]int{v.Original.Width, v.Original.Height}, []int{v.Width, v.Height}, "a banner within the box is its original's size")
	bannerRead(t, v)
}

// TestABannerIsTurnedTheWayUpItIsSeen: each of the eight orientations of an
// image that is not square, stored so that, turned as its tag says, it is
// red, green / blue, yellow and twice as wide as it is high. A tag of 5 to 8
// is an image stored on its side, so stored taller than it is wide, and what
// is kept is the image as it is seen, sides and all.
func TestABannerIsTurnedTheWayUpItIsSeen(t *testing.T) {
	r, g, b, y := orientRed, orientGreen, orientBlue, orientYellow
	upright := [4]color.Color{r, g, b, y}

	// The quarters as each orientation stores them: `orient_test.go`'s, by
	// hand from what the tag means.
	stored := map[uint16][4]color.Color{
		1: {r, g, b, y},
		2: {g, r, y, b},
		3: {y, b, g, r},
		4: {b, y, r, g},
		5: {r, b, g, y},
		6: {g, y, r, b},
		7: {y, g, b, r},
		8: {b, r, y, g},
	}

	const w, h = 64, 32
	for o, s := range stored {
		sw, sh := w, h
		if o >= 5 {
			sw, sh = h, w
		}
		m := bannerCorners(sw, sh, s[0], s[1], s[2], s[3])
		for name, f := range map[string][]byte{
			"a JPEG": orientJPEG(t, m, binary.BigEndian, o),
			"a PNG":  orientPNG(t, m, o),
		} {
			t.Run(fmt.Sprintf("%d, %s", o, name), func(t *testing.T) {
				x := require.New(t)
				v := bannerOf(t, f)
				x.Equal([]int{w, h}, []int{v.Width, v.Height}, "kept at the sides it is stored at, not the ones it is seen at")
				got := bannerRead(t, v)
				seen := [4]color.Color{got.At(w/4, h/4), got.At(3*w/4, h/4), got.At(w/4, 3*h/4), got.At(3*w/4, 3*h/4)}
				for i := range seen {
					near(t, upright[i], seen[i])
				}
				if name == "a PNG" {
					// Lossless, so the corners themselves.
					for i, at := range []image.Point{{0, 0}, {w - 1, 0}, {0, h - 1}, {w - 1, h - 1}} {
						x.Equal(color.NRGBAModel.Convert(upright[i]), color.NRGBAModel.Convert(got.At(at.X, at.Y)), "the corner at %v", at)
					}
				}
			})
		}
	}

	t.Run("and the box is the seen image's", func(t *testing.T) {
		// Stored 600 by 2000, seen 2000 by 600: fitted as it is seen, it is
		// 1536 by 461; fitted as it is stored, it would be 154 by 512.
		v := bannerOf(t, orientJPEG(t, bannerCorners(600, 2000, g, y, r, b), binary.BigEndian, 6))
		require.Equal(t, []int{1536, 461}, []int{v.Width, v.Height})
	})
}

// TestABannerOfAGIFIsItsFirstFrame, as a portrait's is.
func TestABannerOfAGIFIsItsFirstFrame(t *testing.T) {
	x := require.New(t)
	frame := func(c color.Color) *image.Paletted {
		m := image.NewPaletted(image.Rect(0, 0, 40, 20), color.Palette{orientRed, orientBlue})
		for i := range m.Pix {
			if c == orientBlue {
				m.Pix[i] = 1
			}
		}
		return m
	}
	var b bytes.Buffer
	x.NoError(gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{frame(orientRed), frame(orientBlue)}, Delay: []int{10, 10}}))

	v := bannerOf(t, b.Bytes())
	near(t, orientRed, bannerRead(t, v).At(20, 10))
}

// TestTheLargestBannerIsRenderedWithinThePortraitsBound: a banner costs a
// process no more to render than [TestTheLargestPictureIsRenderedWithinABound]
// lets a portrait cost, at the shapes that cost it most -- a square, which is
// the most to decode, and the two that are scaled the least, which are the
// most rows for the scaler -- each in the two costliest forms.
func TestTheLargestBannerIsRenderedWithinThePortraitsBound(t *testing.T) {
	const most = 96 << 20

	for _, c := range []struct {
		w, h int
		want []int
	}{
		{portrait.MaxSide, portrait.MaxSide, []int{512, 512}},
		{portrait.MaxSide, 1024, []int{1024, 512}},
		{portrait.MaxSide, 683, []int{1535, 512}},
	} {
		deep := image.NewNRGBA64(image.Rect(0, 0, c.w, c.h))
		for i := range deep.Pix {
			deep.Pix[i] = 0x7f
		}

		for _, f := range []struct {
			name string
			b    []byte
		}{
			{"a PNG at sixteen bits a channel", encoded(t, deep)},
			{"a progressive JPEG", progressive(c.w, c.h)},
		} {
			t.Run(fmt.Sprintf("%dx%d, %s", c.w, c.h, f.name), func(t *testing.T) {
				x := require.New(t)
				x.LessOrEqual(len(f.b), portrait.MaxBytes, "the wire would not take this, so it proves nothing")

				runtime.GC()
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				v, err := portrait.RenderBanner(t.Context(), f.b)
				runtime.ReadMemStats(&after)

				x.NoError(err)
				x.Equal(c.want, []int{v.Width, v.Height})
				x.Less(after.TotalAlloc-before.TotalAlloc, uint64(most),
					"%d MiB to render one image of %d bytes", (after.TotalAlloc-before.TotalAlloc)>>20, len(f.b))
			})
		}
	}
}
