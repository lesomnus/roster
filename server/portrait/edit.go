package portrait

import (
	"errors"
	"fmt"
	"image"
	"math"

	"golang.org/x/image/draw"
	"golang.org/x/image/math/f64"

	"github.com/lesomnus/payday/pdpb"
)

// # A picture that can be edited again
//
// A picture is kept as payday keeps an edit (`payday.EditableImage`, #780):
// the image it was made from, the crop chosen of it, and the files made of
// that crop. So what is handed over is kept twice -- as the original, and as
// what a page draws -- and a crop of the original can be rendered again
// later, by another device, with nothing sent but the crop.
//
// # The original
//
// The file as it was handed over, less what is not the image (`strip.go`):
// a JPEG, a PNG, a GIF or a WebP, as it came, its orientation tag kept
// alone. It is never heavier than what was handed over, so it is within
// [MaxBytes] and needs no bound of its own. What is rendered is rendered
// from what is kept and not from what arrived, so the original and what is
// drawn are of one image, and a crop made again later reads the bytes the
// first render read.
//
// An original an earlier build kept is a PNG or a JPEG, encoded again from
// the pixels and upright in them, with no tag; it is read as what it is, and
// a new crop of it renders WebP from it.
//
// # The crop
//
// payday's `ImageCrop`, as `image.proto` writes it: four insets, fractions of
// the original's sides, and a turn in degrees clockwise about the middle of
// the rectangle they leave. A point (u, v) from the middle of what is kept
// shows the original at c + R(−θ)·(u, v), and where the turned frame reaches
// past the original there is nothing: transparent, which a portrait draws
// and a banner keep.
//
// One that makes no rectangle is refused before anything is decoded, at the
// field that is wrong ([CropError]). A crop of five zeros is no crop.
//
// # What it costs
//
// Inside the bound a render had before (`TestTheLargestPictureIsRendered
// WithinABound`): keeping the original decodes nothing, the image is drawn
// upright once at its own size, and what is drawn is sampled straight from
// that, turned and scaled at once, into a frame no more than twice the size
// kept. `TestTheCostliestOriginalIsRenderedWithinTheBound` measures the
// worst of it.

// Original is the image a picture was made from, as roster keeps it.
type Original struct {
	// Image is the file, as it was handed over less what is not the image.
	Image []byte

	// MediaType is what it is: `image/jpeg`, `image/png`, `image/gif`,
	// `image/webp`, or [SVGType].
	MediaType string

	// Width and Height are its sides, in pixels, upright.
	Width, Height int
}

// ErrCrop is a crop that makes no rectangle; the error is a [*CropError].
var ErrCrop = errors.New("not a crop")

// CropError is a crop refused, and the field of it that is wrong:
// `crop.left`, `crop.top`, `crop.right`, `crop.bottom` or `crop.rotation`.
type CropError struct {
	Field string
	Why   string
}

func (e *CropError) Error() string     { return e.Field + ": " + e.Why }
func (e *CropError) Is(err error) bool { return err == ErrCrop }

// CheckCrop refuses a crop that makes no rectangle of any image: a number
// that is not one or is infinite, an inset below zero, or two opposite
// insets that leave nothing. Nil, and a crop of zeros, are no crop.
//
// What it leaves of an image of a given size is [checkKept]'s, once the size
// is known.
func CheckCrop(c *pdpb.ImageCrop) error {
	if c == nil {
		return nil
	}
	for _, f := range []struct {
		name string
		v    float64
	}{
		{"crop.left", c.GetLeft()},
		{"crop.top", c.GetTop()},
		{"crop.right", c.GetRight()},
		{"crop.bottom", c.GetBottom()},
		{"crop.rotation", c.GetRotation()},
	} {
		switch {
		case math.IsNaN(f.v):
			return &CropError{f.name, "not a number"}
		case math.IsInf(f.v, 0):
			return &CropError{f.name, "infinite; a crop is fractions of the image, and a turn in degrees"}
		case f.name != "crop.rotation" && f.v < 0:
			return &CropError{f.name, fmt.Sprintf("%g is below zero; an inset is a fraction of the image cut from that edge, from 0", f.v)}
		}
	}
	if l, r := c.GetLeft(), c.GetRight(); l+r >= 1 {
		return &CropError{"crop.right", fmt.Sprintf("with crop.left, %g and %g leave nothing of the image; the two are less than 1 together", l, r)}
	}
	if t, b := c.GetTop(), c.GetBottom(); t+b >= 1 {
		return &CropError{"crop.bottom", fmt.Sprintf("with crop.top, %g and %g leave nothing of the image; the two are less than 1 together", t, b)}
	}

	return nil
}

// checkKept is [CheckCrop] and what the crop leaves of an image `w` by `h`
// (upright): at least a pixel of it a side.
func checkKept(c *pdpb.ImageCrop, w, h int) error {
	if err := CheckCrop(c); err != nil {
		return err
	}
	if c == nil {
		return nil
	}
	if (1-c.GetLeft()-c.GetRight())*float64(w) < 1 {
		return &CropError{"crop.right", fmt.Sprintf("with crop.left, it keeps less than a pixel of the image's %d across", w)}
	}
	if (1-c.GetTop()-c.GetBottom())*float64(h) < 1 {
		return &CropError{"crop.bottom", fmt.Sprintf("with crop.top, it keeps less than a pixel of the image's %d down", h)}
	}

	return nil
}

// cropped is `c` with its rotation in [0, 360), or nil where it is no crop:
// absent, or all zero.
func cropped(c *pdpb.ImageCrop) *pdpb.ImageCrop {
	if c == nil {
		return nil
	}
	rot := math.Mod(c.GetRotation(), 360)
	if rot < 0 {
		rot += 360
	}
	if rot == 360 {
		// What is a hair below 0 is 360 once added to; it is 0.
		rot = 0
	}
	if c.GetLeft() == 0 && c.GetTop() == 0 && c.GetRight() == 0 && c.GetBottom() == 0 && rot == 0 {
		return nil
	}

	return pdpb.ImageCrop_builder{Left: c.GetLeft(), Top: c.GetTop(), Right: c.GetRight(), Bottom: c.GetBottom(), Rotation: rot}.Build()
}

// region is what a crop keeps of an image, in its pixels: the middle of the
// kept rectangle, its sides, and the turn, in radians clockwise.
type region struct {
	cx, cy float64
	w, h   float64
	theta  float64
}

// regionOf is the rectangle `c` keeps of an image `w` by `h`; nil is the
// whole of it.
func regionOf(c *pdpb.ImageCrop, w, h int) region {
	W, H := float64(w), float64(h)
	l, t, r, b := c.GetLeft(), c.GetTop(), c.GetRight(), c.GetBottom()

	return region{
		cx:    (l + 1 - r) * W / 2,
		cy:    (t + 1 - b) * H / 2,
		w:     (1 - l - r) * W,
		h:     (1 - t - b) * H,
		theta: c.GetRotation() * math.Pi / 180,
	}
}

// squareOf is the crop of the largest centred square of what `c` keeps of
// an image `w` by `h`, with its turn: the same middle, the shorter side, and
// the longer side's two insets each grown by half the difference. Nil where
// that is the whole of a square image, unturned.
func squareOf(c *pdpb.ImageCrop, w, h int) *pdpb.ImageCrop {
	c = cropped(c)
	r := regionOf(c, w, h)
	l, t, ri, b := c.GetLeft(), c.GetTop(), c.GetRight(), c.GetBottom()
	switch {
	case r.w > r.h:
		grow := (r.w - r.h) / 2 / float64(w)
		l, ri = l+grow, ri+grow
	case r.h > r.w:
		grow := (r.h - r.w) / 2 / float64(h)
		t, b = t+grow, b+grow
	}

	return cropped(pdpb.ImageCrop_builder{Left: l, Top: t, Right: ri, Bottom: b, Rotation: c.GetRotation()}.Build())
}

// pixels is a length of what is kept, as a whole number of pixels: the
// nearest, and at least one.
func pixels(v float64) int { return max(1, int(math.Round(v))) }

// frame draws what `r` keeps of `src` into the whole of `dst`, turned and
// scaled at once: each pixel of `dst` is the point of `src` the crop says it
// shows, by the formula of `image.proto`, sampled bilinearly. A pixel that
// shows nothing of `src` is left as it was in `dst`, which new is
// transparency: a portrait's and a banner's ground alike.
//
// Bilinear, and never asked to make anything smaller than half, which loses
// nothing a filter that kept rows would have and keeps no rows: what draws a
// frame is handed one no more than twice the size it keeps.
func frame(dst *image.RGBA, src *image.RGBA, r region) {
	fw, fh := float64(dst.Bounds().Dx()), float64(dst.Bounds().Dy())
	sx, sy := r.w/fw, r.h/fh
	cos, sin := math.Cos(r.theta), math.Sin(r.theta)

	// From a point of `dst` to the point of `src` it shows: (u, v) from the
	// middle of the frame, in pixels of `src`, is c + R(−θ)·(u, v).
	a, b := cos*sx, sin*sy
	d, e := -sin*sx, cos*sy
	d2s := f64.Aff3{
		a, b, r.cx - a*fw/2 - b*fh/2,
		d, e, r.cy - d*fw/2 - e*fh/2,
	}

	draw.ApproxBiLinear.Transform(dst, inverse(d2s), src, src.Bounds(), draw.Src, nil)
}

// inverse is the way back of `d2s`, which maps a point of one image to a
// point of another: `draw` is handed a mapping from the image read to the
// image drawn, and what is written here is the other way about.
func inverse(d2s f64.Aff3) f64.Aff3 {
	a, b, c := d2s[0], d2s[1], d2s[2]
	d, e, f := d2s[3], d2s[4], d2s[5]
	det := a*e - b*d

	return f64.Aff3{
		e / det, -b / det, (b*f - e*c) / det,
		-d / det, a / det, (d*c - a*f) / det,
	}
}

// scaled draws the whole of `src` into the whole of `dst`, made smaller by
// Catmull-Rom, sampled at each pixel of `dst`: the filter a portrait's sizes
// have always been made by, and not the scaler that keeps a row of four
// numbers for every pixel it reads down a column of what it writes, which
// for the 512 of a square of 1024 was 16 MiB the image did not need.
func scaled(dst, src *image.RGBA) {
	d, s := dst.Bounds(), src.Bounds()
	sx, sy := float64(d.Dx())/float64(s.Dx()), float64(d.Dy())/float64(s.Dy())
	draw.CatmullRom.Transform(dst, f64.Aff3{sx, 0, float64(d.Min.X) - sx*float64(s.Min.X), 0, sy, float64(d.Min.Y) - sy*float64(s.Min.Y)}, src, s, draw.Src, nil)
}
