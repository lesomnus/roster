package portrait_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"math/rand/v2"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/server/portrait"
)

// crop is a crop of the four insets and a turn.
func crop(l, t, r, b, rotation float64) *pdpb.ImageCrop {
	return pdpb.ImageCrop_builder{Left: l, Top: t, Right: r, Bottom: b, Rotation: rotation}.Build()
}

// quarters is an image w by h in four quarters of colour: red, green / blue,
// yellow.
func quarters(w, h int) *image.NRGBA {
	return bannerCorners(w, h, orientRed, orientGreen, orientBlue, orientYellow)
}

// seen is the colour of each quarter of `m`, at the middle of each: top
// left, top right, bottom left, bottom right.
func seen(m image.Image) [4]color.Color {
	r := m.Bounds()
	w, h := r.Dx(), r.Dy()

	return [4]color.Color{m.At(w/4, h/4), m.At(3*w/4, h/4), m.At(w/4, 3*h/4), m.At(3*w/4, 3*h/4)}
}

// originalRead is an original read back as its pixels are stored: an image
// of the type it says, of the size it says -- which is the size it is seen
// at, and the size stored where it carries no turn.
func originalRead(t *testing.T, o portrait.Original) image.Image {
	t.Helper()
	x := require.New(t)

	m, err := portrait.Read(o.Image, o.MediaType)
	x.NoError(err, "not the %s it says it is", o.MediaType)
	w, h := o.Width, o.Height
	if portrait.Orientation(o.Image) >= 5 {
		w, h = h, w
	}
	x.Equal(image.Rect(0, 0, w, h), m.Bounds())

	return m
}

// samePixels is that `got` is `want`, pixel for pixel.
func samePixels(t *testing.T, want, got image.Image) {
	t.Helper()
	require.Equal(t, want.Bounds(), got.Bounds())
	r := want.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			w := color.NRGBA64Model.Convert(want.At(x, y))
			g := color.NRGBA64Model.Convert(got.At(x, y))
			if w != g {
				require.Failf(t, "the pixels kept are not the pixels sent", "at (%d, %d): %v, and %v was sent", x, y, g, w)
			}
		}
	}
}

// near4 is `near` for each of four.
func near4(t *testing.T, want, got [4]color.Color) {
	t.Helper()
	for i := range want {
		near(t, want[i], got[i])
	}
}

// TestACropKeepsTheRectangleItNames: a banner of the left half of an image
// in four colours is the left half -- red over blue -- at the size the half
// is, and the row is told the crop it was sent.
func TestACropKeepsTheRectangleItNames(t *testing.T) {
	x := require.New(t)
	left := crop(0, 0, 0.5, 0, 0)
	v, err := portrait.RenderBannerCrop(t.Context(), encoded(t, quarters(400, 200)), left)
	x.NoError(err)
	x.Equal([]int{200, 200}, []int{v.Width, v.Height})
	near4(t, [4]color.Color{orientRed, orientRed, orientBlue, orientBlue}, seen(bannerRead(t, v)))
	x.Equal(0.5, v.Crop.GetRight())
	x.Zero(v.Crop.GetLeft())

	// And the original is the whole image, as it was sent.
	x.Equal([]int{400, 200}, []int{v.Original.Width, v.Original.Height})
	near4(t, [4]color.Color{orientRed, orientGreen, orientBlue, orientYellow}, seen(originalRead(t, v.Original)))
}

// TestAPortraitOfACropThatIsNotSquareIsTheLargestCentredSquareOfIt: the left
// half of a square image is twice as high as it is wide, so the portrait is
// the square in its middle, and the crop the row is given is that square's:
// the top and bottom insets each grown by half the difference, as fractions
// of the image and not rounded to its pixels.
func TestAPortraitOfACropThatIsNotSquareIsTheLargestCentredSquareOfIt(t *testing.T) {
	x := require.New(t)

	// Red over blue down the left half; the square in the middle of that is
	// a quarter of the image high in each.
	p, err := portrait.RenderCrop(t.Context(), encoded(t, quarters(400, 400)), crop(0, 0, 0.5, 0, 0))
	x.NoError(err)
	x.Equal([]int{128, 200}, sizes(p))
	x.InDelta(0.0, p.Crop.GetLeft(), 1e-12)
	x.InDelta(0.5, p.Crop.GetRight(), 1e-12)
	x.InDelta(0.25, p.Crop.GetTop(), 1e-12)
	x.InDelta(0.25, p.Crop.GetBottom(), 1e-12)
	near4(t, [4]color.Color{orientRed, orientRed, orientBlue, orientBlue}, seen(decoded(t, p.Large)))

	// Not rounded: of 301 pixels, the square of the left 100 is 100.5/301
	// in from the top, which no whole number of pixels is.
	p, err = portrait.RenderCrop(t.Context(), encoded(t, quarters(301, 301)), crop(0, 0, 201.0/301, 0, 0))
	x.NoError(err)
	x.InDelta(100.5/301, p.Crop.GetTop(), 1e-12)
	x.InDelta(100.5/301, p.Crop.GetBottom(), 1e-12)
}

// TestAPortraitWithNoCropIsTheCentredSquareAndSaysSo: with no crop, a
// portrait of a wide image is the square in its middle, and the row is told
// that square's crop; of a square image it is the whole, and told none.
func TestAPortraitWithNoCropIsTheCentredSquareAndSaysSo(t *testing.T) {
	x := require.New(t)

	p, err := portrait.Render(t.Context(), encoded(t, quarters(300, 100)))
	x.NoError(err)
	x.NotNil(p.Crop, "the square of a wide image is a crop, and was not said")
	x.InDelta(1.0/3, p.Crop.GetLeft(), 1e-12)
	x.InDelta(1.0/3, p.Crop.GetRight(), 1e-12)
	x.Zero(p.Crop.GetTop())
	x.Zero(p.Crop.GetBottom())
	x.Zero(p.Crop.GetRotation())
	x.Equal([]int{300, 100}, []int{p.Original.Width, p.Original.Height})

	p, err = portrait.Render(t.Context(), encoded(t, quarters(200, 200)))
	x.NoError(err)
	x.Nil(p.Crop, "a square image whole is no crop")

	// And a crop of zeros, or one turned a whole turn, is none.
	for _, c := range []*pdpb.ImageCrop{crop(0, 0, 0, 0, 0), crop(0, 0, 0, 0, 360), crop(0, 0, 0, 0, -720)} {
		p, err = portrait.RenderCrop(t.Context(), encoded(t, quarters(200, 200)), c)
		x.NoError(err)
		x.Nil(p.Crop, "%v", c)
		v, err := portrait.RenderBannerCrop(t.Context(), encoded(t, quarters(200, 100)), c)
		x.NoError(err)
		x.Nil(v.Crop, "%v", c)
	}
}

// TestATurnIsClockwiseAsImageProtoWritesIt: a point (u, v) from the middle
// of what is kept shows the original at c + R(−θ)·(u, v), so the image is
// turned θ clockwise. An image in four colours turned a quarter, a half and
// three quarters is each of those turns of it, as a banner and as a
// portrait; turned 45 degrees, the corners of the frame show nothing of it,
// which a banner and a portrait keep transparent. A rotation is taken modulo
// 360.
func TestATurnIsClockwiseAsImageProtoWritesIt(t *testing.T) {
	r, g, b, y := orientRed, orientGreen, orientBlue, orientYellow
	img := encoded(t, quarters(200, 200))

	for _, c := range []struct {
		rotation float64
		want     [4]color.Color
	}{
		{90, [4]color.Color{b, r, y, g}},
		{180, [4]color.Color{y, b, g, r}},
		{270, [4]color.Color{g, y, r, b}},
		{-90, [4]color.Color{g, y, r, b}},
		{450, [4]color.Color{b, r, y, g}},
	} {
		t.Run(fmt.Sprint(c.rotation), func(t *testing.T) {
			x := require.New(t)
			v, err := portrait.RenderBannerCrop(t.Context(), img, crop(0, 0, 0, 0, c.rotation))
			x.NoError(err)
			x.Equal([]int{200, 200}, []int{v.Width, v.Height})
			near4(t, c.want, seen(bannerRead(t, v)))
			x.Equal(math.Mod(math.Mod(c.rotation, 360)+360, 360), v.Crop.GetRotation(), "the rotation answered is not in [0, 360)")

			p, err := portrait.RenderCrop(t.Context(), img, crop(0, 0, 0, 0, c.rotation))
			x.NoError(err)
			near4(t, c.want, seen(decoded(t, p.Large)))
			x.Equal(v.Crop.GetRotation(), p.Crop.GetRotation())
		})
	}

	t.Run("45, and the corners show nothing", func(t *testing.T) {
		x := require.New(t)
		v, err := portrait.RenderBannerCrop(t.Context(), img, crop(0, 0, 0, 0, 45))
		x.NoError(err)
		x.Equal(portrait.WebP, v.MediaType)
		got := bannerRead(t, v)
		for _, at := range []image.Point{{0, 0}, {199, 0}, {0, 199}, {199, 199}} {
			x.Equal(uint8(0), color.NRGBAModel.Convert(got.At(at.X, at.Y)).(color.NRGBA).A, "the corner at %v of a banner turned 45 shows something", at)
		}

		// Turned clockwise, the top of the frame's middle shows what was to
		// the left of the original's top: red, a quarter of the way down.
		near(t, r, got.At(100, 40))

		p, err := portrait.RenderCrop(t.Context(), img, crop(0, 0, 0, 0, 45))
		x.NoError(err)
		m := decoded(t, p.Large)
		for _, at := range []image.Point{{0, 0}, {199, 0}, {0, 199}, {199, 199}} {
			x.Equal(uint8(0), alphaAt(m, at.X, at.Y), "the corner at %v of a portrait turned 45 shows something", at)
		}
		near(t, r, m.At(100, 40))
	})
}

// TestACropThatMakesNoRectangleIsRefusedAtItsField: any of the five not a
// number or infinite, an inset below zero, two opposite insets that leave
// nothing, and what is kept less than a pixel a side, each refused at the
// field that is wrong -- by a portrait and a banner alike, and by
// [portrait.CheckCrop] before anything is read.
func TestACropThatMakesNoRectangleIsRefusedAtItsField(t *testing.T) {
	img := encoded(t, quarters(10, 20))
	nan, inf := math.NaN(), math.Inf(1)

	for _, c := range []struct {
		name  string
		crop  *pdpb.ImageCrop
		field string
		early bool
	}{
		{"left not a number", crop(nan, 0, 0, 0, 0), "crop.left", true},
		{"top not a number", crop(0, nan, 0, 0, 0), "crop.top", true},
		{"right not a number", crop(0, 0, nan, 0, 0), "crop.right", true},
		{"bottom not a number", crop(0, 0, 0, nan, 0), "crop.bottom", true},
		{"rotation not a number", crop(0, 0, 0, 0, nan), "crop.rotation", true},
		{"left infinite", crop(inf, 0, 0, 0, 0), "crop.left", true},
		{"bottom infinite", crop(0, 0, 0, -inf, 0), "crop.bottom", true},
		{"rotation infinite", crop(0, 0, 0, 0, inf), "crop.rotation", true},
		{"left below zero", crop(-0.1, 0, 0, 0, 0), "crop.left", true},
		{"top below zero", crop(0, -0.1, 0, 0, 0), "crop.top", true},
		{"right below zero", crop(0, 0, -0.1, 0, 0), "crop.right", true},
		{"bottom below zero", crop(0, 0, 0, -0.1, 0), "crop.bottom", true},
		{"left and right leave nothing", crop(0.5, 0, 0.5, 0, 0), "crop.right", true},
		{"top and bottom leave nothing", crop(0, 0.7, 0, 0.4, 0), "crop.bottom", true},
		{"less than a pixel across", crop(0.5, 0, 0.45, 0, 0), "crop.right", false},
		{"less than a pixel down", crop(0, 0.5, 0, 0.48, 0), "crop.bottom", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			_, err := portrait.RenderCrop(t.Context(), img, c.crop)
			x.ErrorIs(err, portrait.ErrCrop)
			var ce *portrait.CropError
			x.True(errors.As(err, &ce))
			x.Equal(c.field, ce.Field, "%v", err)

			_, berr := portrait.RenderBannerCrop(t.Context(), img, c.crop)
			x.Error(berr)
			x.Equal(err.Error(), berr.Error())

			if c.early {
				x.Equal(err.Error(), portrait.CheckCrop(c.crop).Error())
			} else {
				x.NoError(portrait.CheckCrop(c.crop), "refused before the image's size was known")
			}
		})
	}

	t.Run("and one that keeps a pixel is taken", func(t *testing.T) {
		_, err := portrait.RenderCrop(t.Context(), img, crop(0.45, 0, 0.45, 0, 0))
		require.NoError(t, err)
	})
}

// noise is an image `side` pixels a side, each pixel one of two colours at
// random, red ones on the left half and blue ones on the right; with
// `clear`, each a little transparent. Sent as a PNG of two bits a pixel, a
// mebibyte or less, and kept as what it is -- four bytes a pixel, which no
// compression brings near a mebibyte.
func noise(t *testing.T, side int, clear bool) []byte {
	t.Helper()
	a := uint8(0xff)
	if clear {
		a = 0xc0
	}
	pal := color.Palette{
		color.NRGBA{0xff, 0x30, 0, a}, color.NRGBA{0x90, 0, 0x20, 0xff},
		color.NRGBA{0, 0x30, 0xff, a}, color.NRGBA{0x20, 0, 0x90, 0xff},
	}
	r := rand.New(rand.NewPCG(uint64(side), 5))
	m := image.NewPaletted(image.Rect(0, 0, side, side), pal)
	for y := range side {
		for x := range side {
			i := uint8(r.IntN(2))
			if x >= side/2 {
				i += 2
			}
			m.SetColorIndex(x, y, i)
		}
	}

	return encoded(t, m)
}

// TestAnOriginalIsKeptAsItWasHandedOverWhateverItWeighs: an original is
// the file handed over less what is not the image, at its own size and
// never refused for its weight, transparent or not -- a PNG of noise at the
// largest size there is, which was made smaller again and again before it
// was kept, is kept byte for byte, since nothing in what Go's encoder writes
// is metadata. And a crop of its left half is its left half.
func TestAnOriginalIsKeptAsItWasHandedOverWhateverItWeighs(t *testing.T) {
	for _, c := range []struct {
		name  string
		clear bool
	}{
		{"transparent", true},
		{"opaque", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			b := noise(t, portrait.MaxSide, c.clear)
			x.LessOrEqual(len(b), portrait.MaxBytes, "the wire would not take this, so it proves nothing")

			v, err := portrait.RenderBannerCrop(t.Context(), b, crop(0, 0, 0.5, 0, 0))
			x.NoError(err)
			o := v.Original
			x.Equal("image/png", o.MediaType)
			x.Equal(b, o.Image, "the original is not the file handed over")
			x.Equal([]int{portrait.MaxSide, portrait.MaxSide}, []int{o.Width, o.Height})
			x.LessOrEqual(len(v.Image), portrait.MaxBytes)

			// The left half: red, and none of the blue.
			got := bannerRead(t, v)
			x.Equal([]int{256, 512}, []int{v.Width, v.Height}, "the banner is not the left half of the original")
			for _, at := range []image.Point{{2, 2}, {v.Width - 3, v.Height / 2}, {v.Width / 2, v.Height - 3}} {
				c := color.NRGBAModel.Convert(got.At(at.X, at.Y)).(color.NRGBA)
				x.Greater(int(c.R), 0x80, "at %v, %v", at, c)
				x.Less(int(c.B), 0x40, "the right half shows at %v, %v", at, c)
			}

			p, err := portrait.RenderCrop(t.Context(), b, nil)
			x.NoError(err)
			x.Equal(o.Image, p.Original.Image, "a portrait and a banner of one image keep one original")
		})
	}
}

// TestAnOriginalKeepsItsOrientationAndNoneOfTheFilesOtherMetadata: a
// photograph from a phone held upright is stored on its side, with the tag
// that says so and where it was taken. Its original is the pixels as they
// were stored, exactly, and the tag, alone: where it was taken is gone. Its
// sides are the way up it is seen, and what is rendered of it, then and
// again later from the original alone, is upright.
func TestAnOriginalKeepsItsOrientationAndNoneOfTheFilesOtherMetadata(t *testing.T) {
	x := require.New(t)
	r, g, b, y := orientRed, orientGreen, orientBlue, orientYellow

	// Stored as a tag of 6 stores it -- to be turned a quarter clockwise --
	// 40 wide and 80 high, so that it is seen 80 wide and 40 high.
	m := bannerCorners(40, 80, g, y, r, b)
	f := exifJPEG(t, m)
	x.Contains(string(f), "Exif\x00\x00")
	x.Contains(string(f), gpsMark, "the file to be sent has no location in it")
	sent, err := jpeg.Decode(bytes.NewReader(f))
	x.NoError(err)

	p, err := portrait.Render(t.Context(), f)
	x.NoError(err)
	near4(t, [4]color.Color{r, g, b, y}, seen(decoded(t, p.Small)))
	bv, err := portrait.RenderBanner(t.Context(), f)
	x.NoError(err)
	near4(t, [4]color.Color{r, g, b, y}, seen(bannerRead(t, bv)))

	for name, o := range map[string]portrait.Original{"a portrait's": p.Original, "a banner's": bv.Original} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			x.Equal("image/jpeg", o.MediaType)
			x.Equal([]int{80, 40}, []int{o.Width, o.Height}, "kept at the sides it is stored at, not the ones it is seen at")
			x.Equal(6, portrait.Orientation(o.Image), "the original lost the way up it is seen")
			x.NotContains(string(o.Image), gpsMark, "the original keeps where the photograph was taken")
			samePixels(t, sent, originalRead(t, o))

			again, err := portrait.RenderKept(t.Context(), o.Image, nil)
			x.NoError(err)
			near4(t, [4]color.Color{r, g, b, y}, seen(decoded(t, again.Small)))
			bagain, err := portrait.RenderBannerKept(t.Context(), o.Image, nil)
			x.NoError(err)
			x.Equal([]int{80, 40}, []int{bagain.Width, bagain.Height})
			near4(t, [4]color.Color{r, g, b, y}, seen(bannerRead(t, bagain)))
		})
	}
}

// gpsMark is what [exifJPEG] writes as where a photograph was taken: a
// string no encoder writes of its own.
const gpsMark = "N37.5665E126.9780"

// exifJPEG is `m` as a JPEG whose EXIF says orientation 6 and, in a GPS IFD,
// a place: an IFD0 of two entries -- the orientation, and the GPS IFD's
// offset -- and a GPS IFD of one ASCII entry.
func exifJPEG(t *testing.T, m image.Image) []byte {
	t.Helper()
	var raw bytes.Buffer
	require.NoError(t, jpeg.Encode(&raw, m, &jpeg.Options{Quality: 95}))

	o := binary.BigEndian
	ascii := append([]byte(gpsMark), 0)
	const ifd0 = 8
	const gps = ifd0 + 2 + 2*12 + 4
	const text = gps + 2 + 12 + 4
	tiff := []byte{'M', 'M'}
	tiff = o.AppendUint16(tiff, 42)
	tiff = o.AppendUint32(tiff, ifd0)
	tiff = o.AppendUint16(tiff, 2)
	tiff = o.AppendUint16(tiff, 0x0112) // Orientation, a SHORT
	tiff = o.AppendUint16(tiff, 3)
	tiff = o.AppendUint32(tiff, 1)
	tiff = o.AppendUint16(tiff, 6)
	tiff = o.AppendUint16(tiff, 0)
	tiff = o.AppendUint16(tiff, 0x8825) // the GPS IFD, a LONG
	tiff = o.AppendUint16(tiff, 4)
	tiff = o.AppendUint32(tiff, 1)
	tiff = o.AppendUint32(tiff, gps)
	tiff = o.AppendUint32(tiff, 0)
	tiff = o.AppendUint16(tiff, 1)
	tiff = o.AppendUint16(tiff, 0x001b) // GPSProcessingMethod, as ASCII
	tiff = o.AppendUint16(tiff, 2)
	tiff = o.AppendUint32(tiff, uint32(len(ascii)))
	tiff = o.AppendUint32(tiff, text)
	tiff = o.AppendUint32(tiff, 0)
	tiff = append(tiff, ascii...)

	exif := append([]byte("Exif\x00\x00"), tiff...)
	app1 := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(2+len(exif)))
	app1 = append(app1, exif...)
	b := raw.Bytes()

	return append(append(append([]byte{}, b[:2]...), app1...), b[2:]...)
}

// TestTheCostliestOriginalIsRenderedWithinTheBound: keeping the original
// costs a render the walk of its file and a copy of what is kept; drawing it
// upright costs the image at its own size, and turning it the frame it is
// turned into. None of it takes a render past what
// [TestTheLargestPictureIsRenderedWithinABound] holds one to, measured as it
// measures, at 2048 a side and turned 45 degrees: a transparent noise, the
// heaviest file there is to keep and to encode; a transparent PNG at sixteen
// bits a channel; and the costliest image to decode there is, a progressive
// JPEG, with a tag that has it drawn upright -- each as a portrait and as a
// banner.
func TestTheCostliestOriginalIsRenderedWithinTheBound(t *testing.T) {
	const most = 96 << 20

	deep := image.NewNRGBA64(image.Rect(0, 0, portrait.MaxSide, portrait.MaxSide))
	for i := range deep.Pix {
		deep.Pix[i] = 0x7f
	}

	for _, c := range []struct {
		name string
		b    []byte
	}{
		{"noise", noise(t, portrait.MaxSide, true)},
		{"a PNG at sixteen bits a channel", encoded(t, deep)},
		{"a progressive JPEG on its side", sideways(progressive(portrait.MaxSide, portrait.MaxSide))},
	} {
		for _, kind := range []string{"a portrait", "a banner"} {
			t.Run(c.name+", "+kind, func(t *testing.T) {
				x := require.New(t)
				x.LessOrEqual(len(c.b), portrait.MaxBytes, "the wire would not take this, so it proves nothing")

				var o portrait.Original
				var err error
				runtime.GC()
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				if kind == "a portrait" {
					var p portrait.Portrait
					p, err = portrait.RenderCrop(t.Context(), c.b, crop(0, 0, 0, 0, 45))
					o = p.Original
				} else {
					var v portrait.Banner
					v, err = portrait.RenderBannerCrop(t.Context(), c.b, crop(0, 0, 0, 0, 45))
					o = v.Original
				}
				runtime.ReadMemStats(&after)

				x.NoError(err)
				x.Equal(portrait.MaxSide, o.Width)
				x.LessOrEqual(len(o.Image), len(c.b))
				spent := after.TotalAlloc - before.TotalAlloc
				t.Logf("%d MiB to render one image of %d bytes, its original %d a side in %d bytes", spent>>20, len(c.b), o.Width, len(o.Image))
				x.Less(spent, uint64(most), "%d MiB to render one image of %d bytes", spent>>20, len(c.b))
			})
		}
	}
}

// sideways is the JPEG `b` with an EXIF segment that says it is to be turned
// a quarter clockwise, as a phone held upright writes one.
func sideways(b []byte) []byte {
	exif := append([]byte("Exif\x00\x00"), orientTIFF(binary.BigEndian, 6)...)
	app1 := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(2+len(exif)))
	app1 = append(app1, exif...)

	return append(append(append([]byte{}, b[:2]...), app1...), b[2:]...)
}

// TestAPictureIsRenderedAgainFromItsOriginal: a new crop of an original
// kept is rendered from the original alone, which is read as it is and not
// kept again; its squares, and its banner, are the crop of that original.
func TestAPictureIsRenderedAgainFromItsOriginal(t *testing.T) {
	x := require.New(t)
	p, err := portrait.Render(t.Context(), encoded(t, quarters(400, 200)))
	x.NoError(err)

	again, err := portrait.RenderKept(t.Context(), p.Original.Image, crop(0, 0, 0.5, 0, 0))
	x.NoError(err)
	x.Nil(again.Original.Image, "an original kept was kept again")
	x.InDelta(0.5, again.Crop.GetRight(), 1e-12)
	near4(t, [4]color.Color{orientRed, orientRed, orientBlue, orientBlue}, seen(decoded(t, again.Large)))

	v, err := portrait.RenderBannerKept(t.Context(), p.Original.Image, crop(0.5, 0, 0, 0, 0))
	x.NoError(err)
	x.Nil(v.Original.Image)
	x.Equal([]int{200, 200}, []int{v.Width, v.Height})
	near4(t, [4]color.Color{orientGreen, orientGreen, orientYellow, orientYellow}, seen(bannerRead(t, v)))

	_, err = portrait.RenderKept(t.Context(), p.Original.Image, crop(0, 0, 0, 0, math.NaN()))
	x.ErrorIs(err, portrait.ErrCrop)
}
