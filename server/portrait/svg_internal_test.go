package portrait

import (
	"context"
	"math"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/image/math/f64"

	"github.com/lesomnus/payday/pdpb"
)

// svgTransform is the turn an SVG variant says, composed by hand: the three
// steps of its `g`, as one matrix from a point of the box to a point of
// what is drawn.
func svgTransform(t *testing.T, b []byte) f64.Aff3 {
	t.Helper()
	m := regexp.MustCompile(`<g transform="translate\((\S+) (\S+)\) rotate\((\S+)\) translate\((\S+) (\S+)\)"`).FindSubmatch(b)
	require.NotNil(t, m, "%s", b)
	var v [5]float64
	for i := range v {
		f, err := strconv.ParseFloat(string(m[i+1]), 64)
		require.NoError(t, err)
		v[i] = f
	}
	tx, ty, deg, ux, uy := v[0], v[1], v[2], v[3], v[4]
	cos, sin := math.Cos(deg*math.Pi/180), math.Sin(deg*math.Pi/180)

	// translate(tx ty) · [cos −sin; sin cos] · translate(ux uy)
	return f64.Aff3{
		cos, -sin, cos*ux - sin*uy + tx,
		sin, cos, sin*ux + cos*uy + ty,
	}
}

func svgApply(m f64.Aff3, x, y float64) (float64, float64) {
	return m[0]*x + m[1]*y + m[2], m[3]*x + m[4]*y + m[5]
}

// TestAnSVGIsTurnedWhereFrameTurnsARaster: where a point of the box lands
// in an SVG's variant, by the transform it writes composed by hand, is
// where `image.proto` says, and where `frame` draws the same point of a
// raster of the box's size cropped the same: `regionOf`'s rectangle, and
// `frame`'s mapping from a point drawn to the point it shows, the other way
// about. At 0, 30, 90 and 200 degrees, of a box away from the origin.
func TestAnSVGIsTurnedWhereFrameTurnsARaster(t *testing.T) {
	const w, h = 300, 200
	s, err := ReadSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="-40 25 300 200"><rect width="300" height="200"/></svg>`))
	require.NoError(t, err)

	for _, deg := range []float64{0, 30, 90, 200} {
		for _, square := range []bool{false, true} {
			x := require.New(t)
			c := pdpb.ImageCrop_builder{Left: 0.1, Top: 0.2, Right: 0.3, Bottom: 0.05, Rotation: deg}.Build()
			b, kw, kh, got, err := s.Variant(c, square)
			x.NoError(err)

			// regionOf, on the raster of the box's size.
			want := c
			if square {
				want = squareOf(c, w, h)
			}
			r := regionOf(want, w, h)
			x.Equal(regionOfBox(got, w, h), r)
			x.InDelta(r.w, kw, 1e-9)
			x.InDelta(r.h, kh, 1e-9)

			// frame's arithmetic, drawing that region into a frame of its
			// own size: from a point drawn to the point of the source it
			// shows, and `inverse`, which is what `frame` hands `draw`.
			cos, sin := math.Cos(r.theta), math.Sin(r.theta)
			fw, fh := kw, kh
			sx, sy := r.w/fw, r.h/fh
			a, bb := cos*sx, sin*sy
			d, e := -sin*sx, cos*sy
			d2s := f64.Aff3{
				a, bb, r.cx - a*fw/2 - bb*fh/2,
				d, e, r.cy - d*fw/2 - e*fh/2,
			}
			s2d := inverse(d2s)

			m := svgTransform(t, b)
			for _, p := range [][2]float64{{0, 0}, {w, 0}, {0, h}, {w, h}, {r.cx, r.cy}, {120, 77}, {-30, 250}} {
				gx, gy := svgApply(m, p[0], p[1])

				// image.proto: R(θ)·(p − c) + (kw/2, kh/2).
				ux, uy := p[0]-r.cx, p[1]-r.cy
				x.InDelta(cos*ux-sin*uy+kw/2, gx, 1e-9, "%g degrees, %v", deg, p)
				x.InDelta(sin*ux+cos*uy+kh/2, gy, 1e-9, "%g degrees, %v", deg, p)

				fx, fy := svgApply(s2d, p[0], p[1])
				x.InDelta(fx, gx, 1e-9, "%g degrees, %v", deg, p)
				x.InDelta(fy, gy, 1e-9, "%g degrees, %v", deg, p)

				bx, by := svgApply(d2s, gx, gy)
				x.InDelta(p[0], bx, 1e-9)
				x.InDelta(p[1], by, 1e-9)
			}
		}
	}
}

// TestAnSVGTakesNoTurn: with every turn taken, an SVG is rendered all the
// same, as a portrait and a banner: nothing of it is decoded to pixels.
func TestAnSVGTakesNoTurn(t *testing.T) {
	for range AtOnce {
		turns <- struct{}{}
	}
	defer func() {
		for range AtOnce {
			<-turns
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	b := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"/>`)
	_, err := RenderCrop(ctx, b, nil)
	require.NoError(t, err)
	_, err = RenderBannerCrop(ctx, b, nil)
	require.NoError(t, err)
}
