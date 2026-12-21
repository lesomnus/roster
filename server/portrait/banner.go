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

	"github.com/lesomnus/payday/pdpb"
)

// # A banner
//
// A holder's second picture, a wide one (`Holder.banner`): what a person's
// page draws across its head, and what an app is drawn as where its name is
// lettered with its mark. Handed over as a portrait is, held to what a
// portrait is held to, and rendered in the same turns ([AtOnce]); what is
// kept differs, and this says how.
//
// It is not cropped unless a crop is sent (#780): a banner that is
// somebody's lettering loses its ends to a crop nobody asked for, and the
// crop sent is the person's own choice of what to keep. It keeps its
// transparency: a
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
// [MaxBannerFile]: JPEG has none to keep. One over it is refused, and says
// so; it is sent smaller, or without its transparency. A banner is made from
// the original kept ([MaxOriginalFile]), which is within that much already,
// so it is a crop -- the transparent corners a turn leaves -- that comes to
// it.
const (
	BannerPNG  = "image/png"
	BannerJPEG = "image/jpeg"

	bannerQuality = largeQuality
)

// Banner is a banner as roster keeps it: one image, the image it was made
// from, and the crop of it that it is.
type Banner struct {
	// Image is the file: a PNG or a JPEG, as MediaType says.
	Image []byte

	// MediaType is [BannerPNG] or [BannerJPEG].
	MediaType string

	// Width and Height are its sides, in pixels, the way up it is seen.
	Width, Height int

	// Original is the image it was made from (`edit.go`). Nothing where it
	// was made from an original already kept ([RenderBannerKept]).
	Original Original

	// Crop is the crop it is of the original: the one asked for, its
	// rotation in [0, 360). Nil where none was asked for, or one of zeros,
	// and the banner is the original whole.
	Crop *pdpb.ImageCrop
}

// RenderBanner is [RenderBannerCrop] with no crop: the image whole.
func RenderBanner(ctx context.Context, b []byte) (Banner, error) {
	return RenderBannerCrop(ctx, b, nil)
}

// RenderBannerCrop is the banner an image makes: the image kept as its
// original (`edit.go`), and of it what `crop` keeps -- the image whole where
// `crop` is nil or all zero -- as it is seen (its orientation tag honoured,
// `orient.go`), made to fit within [BannerWide] by [BannerHigh] with its
// shape kept, or at its own size where it already fits, and encoded as the
// rule above says. Where a turn leaves a corner showing nothing of the
// image, it is transparent.
//
// What it is handed is checked as [RenderCrop] checks it, in the same order
// and with the same answers: too many bytes, then the header (no image, or a
// side over [MaxSide]), then the crop, then a turn, waited for while `ctx`
// lasts.
func RenderBannerCrop(ctx context.Context, b []byte, crop *pdpb.ImageCrop) (_ Banner, err error) {
	// As in [RenderCrop]: a decoder's panic is an image that is none.
	defer func() {
		if r := recover(); r != nil {
			err = ErrNotAnImage
		}
	}()

	m, done, err := begin(ctx, b, crop, true)
	if err != nil {
		return Banner{}, err
	}
	defer done()

	orig, m, err := keepOriginal(m)
	if err != nil {
		return Banner{}, err
	}
	v, err := banner(m, crop)
	if err != nil {
		return Banner{}, err
	}
	v.Original = orig

	return v, nil
}

// RenderBannerKept is the banner [RenderBannerCrop] makes of an original it
// kept before, `original`, with another crop, and no [Banner.Original]: the
// original is the one kept, as it is.
func RenderBannerKept(ctx context.Context, original []byte, crop *pdpb.ImageCrop) (_ Banner, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = ErrNotAnImage
		}
	}()

	m, done, err := begin(ctx, original, crop, false)
	if err != nil {
		return Banner{}, err
	}
	defer done()

	return banner(m, crop)
}

// banner is the banner `m` makes, upright, of the crop `crop`.
func banner(src *image.RGBA, crop *pdpb.ImageCrop) (Banner, error) {
	crop = cropped(crop)
	r := src.Bounds()

	var m *image.RGBA
	if crop == nil {
		w, h := bannerFit(r.Dx(), r.Dy())
		m = image.NewRGBA(image.Rect(0, 0, w, h))
		switch {
		case w == r.Dx() && h == r.Dy():
			// It fits: the pixels as they are, transparent ones too.
			draw.Draw(m, m.Bounds(), src, r.Min, draw.Src)
		case 2*w < r.Dx() && 2*h < r.Dy():
			// Halved first, as [RenderCrop] halves: the filter that makes it
			// the size kept reaches further the smaller it makes, so it is
			// handed twice the size kept and not the whole image. Twice is
			// all it is asked to read, which loses nothing the size kept
			// would have.
			mid := image.NewRGBA(image.Rect(0, 0, 2*w, 2*h))
			draw.ApproxBiLinear.Scale(mid, mid.Bounds(), src, r, draw.Src, nil)
			scaled(m, mid)
		default:
			// Halved or less, by the filter a portrait's sizes are made by
			// ([scaled]), which keeps nothing beside the image it makes.
			//
			// Measured, as `TestTheLargestPictureIsRenderedWithinABound`
			// measures, in `TestTheLargestBannerIsRenderedWithinThePortraitsBound`.
			scaled(m, src)
		}
	} else {
		// What the crop keeps, drawn into a frame of its own with nothing
		// under it, so what a turn leaves showing nothing is transparent:
		// at its own size, or at twice the size kept where it is more, for
		// the reason above; then made the size kept.
		k := regionOf(crop, r.Dx(), r.Dy())
		kw, kh := pixels(k.w), pixels(k.h)
		w, h := bannerFit(kw, kh)
		mid := image.NewRGBA(image.Rect(0, 0, min(kw, 2*w), min(kh, 2*h)))
		frame(mid, src, k, draw.Src)
		m = mid
		if mid.Bounds().Dx() != w || mid.Bounds().Dy() != h {
			m = image.NewRGBA(image.Rect(0, 0, w, h))
			scaled(m, mid)
		}
	}
	w, h := m.Bounds().Dx(), m.Bounds().Dy()

	var out bytes.Buffer
	if err := png.Encode(&out, m); err != nil {
		return Banner{}, err
	}
	if !m.Opaque() {
		if out.Len() > MaxBannerFile {
			return Banner{}, fmt.Errorf("%w: %d bytes kept with its transparency, and the most is %d; send it smaller, or without transparency", ErrTooLarge, out.Len(), MaxBannerFile)
		}

		return Banner{Image: out.Bytes(), MediaType: BannerPNG, Width: w, Height: h, Crop: crop}, nil
	}
	if out.Len() <= LosslessUnder {
		return Banner{Image: out.Bytes(), MediaType: BannerPNG, Width: w, Height: h, Crop: crop}, nil
	}

	out.Reset()
	if err := jpeg.Encode(&out, m, &jpeg.Options{Quality: bannerQuality}); err != nil {
		return Banner{}, err
	}
	if out.Len() > MaxBannerFile {
		return Banner{}, fmt.Errorf("%w: %d bytes kept as a JPEG, and the most is %d; send it smaller", ErrTooLarge, out.Len(), MaxBannerFile)
	}

	return Banner{Image: out.Bytes(), MediaType: BannerJPEG, Width: w, Height: h, Crop: crop}, nil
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
