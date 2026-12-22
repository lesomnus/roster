package portrait

import (
	"context"
	"image"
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
// transparency, as a portrait does: a mark drawn over a dark page in a white
// box is not the mark. And it is one file, a [WebP], whatever it is of: a
// drawing and a photograph are each smaller so than as the PNG or the JPEG
// a banner was before by its weight (the package comment has the numbers),
// so nothing tells the two apart any more, and nothing is refused for its
// weight.

// The box a banner is made to fit within, in pixels.
const (
	BannerWide = 1536
	BannerHigh = 512
)

// Banner is a banner as roster keeps it: one image, the image it was made
// from, and the crop of it that it is.
type Banner struct {
	// Image is the file.
	Image []byte

	// MediaType is what it is: [WebP], or [SVGType] where the image is an
	// SVG (`svg.go`).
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
// shape kept, or at its own size where it already fits, as [WebP] with its
// transparency. Where a turn leaves a corner showing nothing of the image,
// it is transparent.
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

	if IsSVG(b) {
		return svgBanner(b, crop, true)
	}

	m, orig, done, err := begin(ctx, b, crop, true)
	if err != nil {
		return Banner{}, err
	}
	defer done()

	v, err := banner(m, crop)
	if err != nil {
		return Banner{}, err
	}
	v.Original = orig

	return v, nil
}

// RenderBannerKept is the banner [RenderBannerCrop] makes of an original it
// kept before, `original`, with another crop, and no [Banner.Original]: the
// original is the one kept, read as it is, as [RenderKept] reads it.
func RenderBannerKept(ctx context.Context, original []byte, crop *pdpb.ImageCrop) (_ Banner, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = ErrNotAnImage
		}
	}()

	if IsSVG(original) {
		return svgBanner(original, crop, false)
	}

	m, _, done, err := begin(ctx, original, crop, false)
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
		frame(mid, src, k)
		m = mid
		if mid.Bounds().Dx() != w || mid.Bounds().Dy() != h {
			m = image.NewRGBA(image.Rect(0, 0, w, h))
			scaled(m, mid)
		}
	}
	b, err := encode(m)
	if err != nil {
		return Banner{}, err
	}

	return Banner{Image: b, MediaType: WebP, Width: m.Bounds().Dx(), Height: m.Bounds().Dy(), Crop: crop}, nil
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
