package portrait

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"math"

	"golang.org/x/image/draw"
)

// # A banner
//
// A holder's second picture, a wide one (`Holder.banner`): what a person's
// page draws across its head, and what an app is drawn as where its name is
// lettered with its mark. Handed over as a portrait is, held to what a
// portrait is held to, and rendered in the same turns ([AtOnce]); what is
// kept differs, and this says how.
//
// It is not cropped: cropping is the drawing page's, and a banner that is
// somebody's lettering loses its ends to a crop. It keeps its transparency: a
// mark drawn over a dark page in a white box is not the mark. And it is one
// file, of one of two kinds, decided on the image at the size it is kept.

// The box a banner is made to fit within, in pixels.
const (
	BannerWide = 1536
	BannerHigh = 512
)

const (
	// MaxBannerFile is the most a kept banner may weigh, and the most
	// `HolderService/Banner` answers.
	MaxBannerFile = 1 << 20

	// LosslessUnder is the most an opaque banner may weigh as a PNG and be
	// kept as one; heavier, it is a JPEG.
	LosslessUnder = 256 << 10
)

// What a banner is kept as.
//
// A drawing is kept without loss, and a photograph is not. Flat colour and
// letters are small as a PNG and are what a JPEG smears: edges ring and a
// flat ground goes blotchy. A photograph is the other way about, several
// times the weight as a PNG of what it is as a JPEG at the large portrait's
// quality, with nothing to see for the difference. The weight of the PNG
// tells the two apart without guessing at what the picture is of. Measured
// at 1536 by 512: a lettered logo -- a ring and two words, bold, over a flat
// ground -- is 33 KiB as a PNG and 33 KiB as a JPEG at 80, so the JPEG saves
// nothing and smears every letter; a photograph -- a ridge of rock under a
// sky, taken at 1200 pixels across and scaled to the box -- is 901 KiB as a
// PNG and 84 KiB as a JPEG (513 and 59 at its own 1200 by 400). The large
// portrait's quality, for its reason. [LosslessUnder] is between the two,
// with room for a drawing busier than a logo.
//
// An image with any transparency is a PNG whatever it weighs, up to
// [MaxBannerFile]: JPEG has none to keep. A transparent photograph that
// size is refused, and says so; it is sent smaller, or without its
// transparency.
const (
	BannerPNG  = "image/png"
	BannerJPEG = "image/jpeg"

	bannerQuality = largeQuality
)

// Banner is a banner as roster keeps it: one image.
type Banner struct {
	// Image is the file: a PNG or a JPEG, as MediaType says.
	Image []byte

	// MediaType is [BannerPNG] or [BannerJPEG].
	MediaType string

	// Width and Height are its sides, in pixels, the way up it is seen.
	Width, Height int
}

// RenderBanner is the banner an image makes: the image as it is seen (its
// orientation tag honoured, `orient.go`), made to fit within [BannerWide] by
// [BannerHigh] with its shape kept, or at its own size where it already
// fits, and encoded as the rule above says.
//
// What it is handed is checked as [Render] checks it, in the same order and
// with the same answers: too many bytes, then the header (no image, or a
// side over [MaxSide]), then a turn, waited for while `ctx` lasts.
func RenderBanner(ctx context.Context, b []byte) (_ Banner, err error) {
	if _, err := admit(b); err != nil {
		return Banner{}, err
	}
	done, err := take(ctx)
	if err != nil {
		return Banner{}, err
	}
	defer done()

	// As in [Render]: a decoder's panic is an image that is none.
	defer func() {
		if r := recover(); r != nil {
			err = ErrNotAnImage
		}
	}()

	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return Banner{}, ErrNotAnImage
	}
	r := src.Bounds()

	// The box is the seen image's, and the scaling the stored one's: a tag
	// of 5 to 8 swaps the sides, so the stored image is scaled to the
	// stored shape of what is kept, and that is turned.
	o := orientation(b)
	seenW, seenH := r.Dx(), r.Dy()
	if o >= 5 {
		seenW, seenH = seenH, seenW
	}
	w, h := bannerFit(seenW, seenH)
	if o >= 5 {
		w, h = h, w
	}

	m := image.NewRGBA(image.Rect(0, 0, w, h))
	switch {
	case w == r.Dx() && h == r.Dy():
		// It fits: the pixels as they are, transparent ones too.
		draw.Draw(m, m.Bounds(), src, r.Min, draw.Src)
	case 2*w < r.Dx() && 2*h < r.Dy():
		// Halved first, as [Render] halves: the scaler that keeps rows keeps
		// one for every pixel it reads down a column of what it writes, so
		// it is handed twice the size kept and not the whole image. Twice
		// is all it is asked to read, which loses nothing the size kept
		// would have; the filter that halves keeps no rows.
		mid := image.NewRGBA(image.Rect(0, 0, 2*w, 2*h))
		draw.ApproxBiLinear.Scale(mid, mid.Bounds(), src, r, draw.Src, nil)
		draw.CatmullRom.Scale(m, m.Bounds(), mid, mid.Bounds(), draw.Src, nil)
	default:
		// Halved or less: what the scaler keeps is the width kept by the
		// height read, which within [MaxSide] is at most a mebipixel of
		// rows -- 1024 by 1024, or 1536 by 683 -- 32 MiB, and the bound
		// holds.
		//
		// Measured, as `TestTheLargestPictureIsRenderedWithinABound`
		// measures, as a sixteen-bit PNG and as a progressive JPEG: 2048 by
		// 2048, halved first, 54 and 82 MiB; 2048 by 1024, scaled at a half
		// at once, 51 and 65; 2048 by 683, by three quarters, 47 and 56. A
		// portrait of the first is 57 and 85.
		draw.CatmullRom.Scale(m, m.Bounds(), src, r, draw.Src, nil)
	}
	m = turned(m, o)
	w, h = m.Bounds().Dx(), m.Bounds().Dy()

	var out bytes.Buffer
	if err := png.Encode(&out, m); err != nil {
		return Banner{}, err
	}
	if !m.Opaque() {
		if out.Len() > MaxBannerFile {
			return Banner{}, fmt.Errorf("%w: %d bytes kept with its transparency, and the most is %d; send it smaller, or without transparency", ErrTooLarge, out.Len(), MaxBannerFile)
		}

		return Banner{Image: out.Bytes(), MediaType: BannerPNG, Width: w, Height: h}, nil
	}
	if out.Len() <= LosslessUnder {
		return Banner{Image: out.Bytes(), MediaType: BannerPNG, Width: w, Height: h}, nil
	}

	out.Reset()
	if err := jpeg.Encode(&out, m, &jpeg.Options{Quality: bannerQuality}); err != nil {
		return Banner{}, err
	}
	if out.Len() > MaxBannerFile {
		return Banner{}, fmt.Errorf("%w: %d bytes kept as a JPEG, and the most is %d; send it smaller", ErrTooLarge, out.Len(), MaxBannerFile)
	}

	return Banner{Image: out.Bytes(), MediaType: BannerJPEG, Width: w, Height: h}, nil
}

// bannerFit is the size an image of `w` by `h` is kept at: within the box,
// its shape kept, never larger than it is, each side rounded to the nearest
// pixel and at least one.
func bannerFit(w, h int) (int, int) {
	scale := min(float64(BannerWide)/float64(w), float64(BannerHigh)/float64(h), 1)
	if scale == 1 {
		return w, h
	}

	return max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
}
