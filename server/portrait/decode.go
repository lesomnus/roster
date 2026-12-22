package portrait

import (
	"bytes"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"

	dwebp "github.com/deepteams/webp"
	xwebp "golang.org/x/image/webp"
)

// # Every decoder is named
//
// What somebody hands over is read by the decoder of the kind [strip] read
// it to be: `image/jpeg`, `image/png`, `image/gif` or `golang.org/x/image/webp`,
// called by name, for the header ([config]) and for the pixels ([decode]).
// Not by `image.Decode`, which takes the first decoder registered for what
// the first bytes look like: the WebP encoder roster links registers one of
// its own as it is imported, and, measured with both linked, `image.Decode`
// answered that module's `*image.NRGBA` for a WebP. That module is young and
// is handed nothing but pixels roster drew (the package comment says why);
// `TestNothingDecodesAnImageByWhicheverDecoderIsRegistered` holds the whole
// module to it.

// WebP is what every variant is, the type the row says of it.
const WebP = "image/webp"

// Quality is what every variant is encoded at, of the encoder's 100. The
// package comment has what was measured; at 90 a photograph is as far from
// its source (47 dB) as it was as a JPEG at 80, in half the bytes.
const Quality = 90

// config is the header of `b`, a file of the kind `kind`.
func config(b []byte, kind string) (image.Config, error) {
	r := bytes.NewReader(b)
	switch kind {
	case kindJPEG:
		return jpeg.DecodeConfig(r)
	case kindPNG:
		return png.DecodeConfig(r)
	case kindGIF:
		return gif.DecodeConfig(r)
	case kindWebP:
		return xwebp.DecodeConfig(r)
	}

	return image.Config{}, ErrNotAnImage
}

// decode is the pixels of `b`, a file of the kind `kind`: of a GIF, its
// first frame; of a lossy WebP, in its own colours ([vp8Colours]).
func decode(b []byte, kind string) (image.Image, error) {
	r := bytes.NewReader(b)
	switch kind {
	case kindJPEG:
		return jpeg.Decode(r)
	case kindPNG:
		return png.Decode(r)
	case kindGIF:
		return gif.Decode(r)
	case kindWebP:
		m, err := xwebp.Decode(r)
		if err != nil {
			return nil, err
		}

		return vp8Colours(m), nil
	}

	return nil, ErrNotAnImage
}

// # A WebP handed over is drawn in its own colours
//
// `golang.org/x/image/webp` answers a lossy WebP as an `*image.YCbCr`, or an
// `*image.NYCbCrA` with its alpha, and Go converts those as a JPEG's are, as
// the full range. VP8 keeps BT.601's limited range, so black is drawn as 16
// and white as 235: measured against Chromium's drawing of the same file, 32
// to 37 dB, where the right conversion is 47 to 52.
//
// So it is converted here, once, as the decoder hands it over, by libwebp's
// own arithmetic (`src/dsp/yuv.h`, `VP8YUVToR`, `VP8YUVToG`, `VP8YUVToB`),
// with the chroma taken where Go takes it (`YCbCr.COffset`), nothing
// smoothed, and the alpha as it is. A lossless WebP is an `*image.NRGBA`
// already, and is left alone.

// vp8Colours is `m` as a browser draws it: an `*image.YCbCr` or an
// `*image.NYCbCrA`, as [yuvToRGB] converts each pixel; anything else as it
// is.
func vp8Colours(m image.Image) image.Image {
	var (
		yc    *image.YCbCr
		alpha []byte
		as    int
	)
	switch v := m.(type) {
	case *image.YCbCr:
		yc = v
	case *image.NYCbCrA:
		yc, alpha, as = &v.YCbCr, v.A, v.AStride
	default:
		return m
	}

	r := yc.Rect
	out := image.NewNRGBA(r)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := out.Pix[(y-r.Min.Y)*out.Stride:]
		for x := r.Min.X; x < r.Max.X; x++ {
			yy := int(yc.Y[yc.YOffset(x, y)])
			ci := yc.COffset(x, y)
			cr, cg, cb := yuvToRGB(yy, int(yc.Cb[ci]), int(yc.Cr[ci]))
			a := uint8(0xff)
			if alpha != nil {
				a = alpha[(y-r.Min.Y)*as+(x-r.Min.X)]
			}
			i := (x - r.Min.X) * 4
			row[i], row[i+1], row[i+2], row[i+3] = cr, cg, cb, a
		}
	}

	return out
}

// yuvToRGB is libwebp's `VP8YuvToRgb`: each channel a sum of products
// taken to their high bits ([mulHi]), shifted down by six and clipped to a
// byte.
func yuvToRGB(y, u, v int) (r, g, b uint8) {
	yy := mulHi(y, 19077)

	return clip8(yy + mulHi(v, 26149) - 14234),
		clip8(yy - mulHi(u, 6419) - mulHi(v, 13320) + 8708),
		clip8(yy + mulHi(u, 33050) - 17685)
}

// mulHi is libwebp's `MultHi`.
func mulHi(v, c int) int { return (v * c) >> 8 }

// clip8 is libwebp's `VP8Clip8`: `v` with its six bits of fraction dropped,
// within a byte.
func clip8(v int) uint8 {
	switch {
	case v < 0:
		return 0
	case v >= 256<<6:
		return 0xff
	}

	return uint8(v >> 6)
}

// encode is `m` as a lossy WebP at [Quality], its transparency kept: the one
// thing the encoder is handed. An opaque image has no alpha plane.
//
// From the encoder's `DefaultOptions` and nothing else changed but the
// quality: a zero `EncoderOptions` keeps the alpha plane uncompressed and
// turns the loop filter off (measured, 265 KB of a mark that is 9 KB so).
func encode(m *image.RGBA) ([]byte, error) {
	// Handed over as what it is, colour and alpha apart; what is drawn here
	// is premultiplied.
	n := image.NewNRGBA(m.Bounds())
	for i := 0; i+3 < len(m.Pix); i += 4 {
		r, g, b, a := m.Pix[i], m.Pix[i+1], m.Pix[i+2], m.Pix[i+3]
		switch a {
		case 0:
			r, g, b = 0, 0, 0
		case 0xff:
		default:
			r = uint8((uint32(r)*0xff + uint32(a)/2) / uint32(a))
			g = uint8((uint32(g)*0xff + uint32(a)/2) / uint32(a))
			b = uint8((uint32(b)*0xff + uint32(a)/2) / uint32(a))
		}
		n.Pix[i], n.Pix[i+1], n.Pix[i+2], n.Pix[i+3] = r, g, b, a
	}

	o := dwebp.DefaultOptions()
	o.Quality = Quality
	var out bytes.Buffer
	if err := dwebp.Encode(&out, n, o); err != nil {
		return nil, err
	}

	return out.Bytes(), nil
}
