// Package portrait is a picture of somebody as roster keeps one: an image
// handed over once, kept as its original and rendered at the two sizes a
// screen draws a person, each a file in roster's file store, which the row
// refers to by digest (`Holder.portrait`). How the original and the crop are
// kept is `edit.go`'s, and what is kept of the file handed over `strip.go`'s.
//
// # Why roster renders rather than keeping what it was handed
//
// Because then what is drawn is bounded by this file and not by whoever
// called. A caller handing over a portrait could hand over two megabytes of
// one, or two sizes that are two different people, and every page drawing
// people would fetch what they chose. Rendered here, a portrait is the same
// few kilobytes whoever wrote it, and a caller sends the one thing it has,
// which is an image. It is also why the route that serves one, at
// `/portraits/`, may serve it as the image it is: the bytes are this
// package's, never a caller's. The original is the file handed over less
// what is not the image (`strip.go`), and nothing a page draws.
//
// # Why the image is decoded at all
//
// Measuring is not enough: a JPEG says how large it is in its header, and a
// header is something anybody can write. Decoding is the check that it is a
// picture, and the crop and the scaling need the pixels anyway.
//
// # What is drawn is WebP
//
// Every variant is one format: lossy WebP at [Quality], its transparency
// kept (#783). Measured on the images roster renders, against the JPEG at
// 80 over white each was before:
//
//	                                      JPEG q80, over white  WebP q90           with transparency
//	a photograph, 512 by 512              12.2 KB, 47.8 dB      6.8 KB, 47.1 dB    9.4 KB, 48.2 dB
//	a photograph, 128 by 128              1.3 KB                0.5 KB
//	a photograph, 1536 by 512             35.5 KB, 47.8 dB      19.7 KB, 47.1 dB
//	a lettered mark on nothing, 1536x512  36.1 KB (PNG 32.3)                       9.9 KB, 51.6 dB
//
// So the same distance from the source in about half the bytes, and a mark
// with its transparency in a third of what its PNG was. A browser draws each
// within 47 to 52 dB of the source, its transparency exact.
//
// The encoder is `github.com/deepteams/webp`, and why that one: Go's
// standard library and `golang.org/x/image` read WebP and do not write it,
// roster is built without cgo and is built for a browser as well (the
// sandbox), and this is the module that encodes lossy WebP under both. It
// is young (February 2026), so it is handed one thing: pixels roster drew
// ([encode]). Nothing else of it is used. It registers a decoder of its own
// for `image.Decode` as it is imported, and `image.Decode` takes the first
// it finds; so what somebody hands over is decoded by the standard library
// and `golang.org/x/image`, each named for the kind [strip] read
// (`decode.go`), and nothing here calls `image.Decode`
// (`TestNothingDecodesAnImageByWhicheverDecoderIsRegistered`).
//
// Encoding costs 20 to 60 ms a photograph and half a second the transparent
// mark (0.1 to 0.4 s built for a browser); the binary grows 1.4 MB, the
// browser's build 1.5 MB. The same pixels encode to the same bytes.
//
// # What rendering one costs, and who pays
//
// The process, in memory, for as long as the render takes: the image decoded
// whole, and the scaler's rows beside it. What a file weighs says nothing of
// that -- a hundred kibibytes of progressive JPEG is every coefficient of
// every block, kept until the last scan -- and `HolderService/Portray` is
// something everybody may call about their own row. So the cost is bounded
// twice, by this file and not by a caller: an image is at most [MaxSide] a
// side, decided from its header before a pixel is decoded, and at most
// [AtOnce] are rendered at once in a process. [MaxSide] says what the two
// come to, and turning a crop is within it (`edit.go`).
//
// What is handed over is held to [MaxBytes] and [MaxSide], and nothing after
// it is held to a limit of its own: the original is never heavier than what
// was handed over (`strip.go`), and the heaviest variant there is -- noise,
// with noise for its transparency, at a banner's size -- is 1.44 MB
// (`TestTheHeaviestVariantIsWithinWhatIsHandedOver`). So [MaxBytes] is what
// a read of any of them answers at most, and a file heavier than that is
// not one roster wrote.
package portrait

import (
	"context"
	"errors"
	"fmt"
	"image"
	"net/url"

	"golang.org/x/image/draw"

	"github.com/lesomnus/payday/pdpb"
)

// The two sizes a portrait is kept at, in pixels a side; `holder.ext.proto`
// says why these.
const (
	// Small is what a screen draws a person at in a row or a list: 16 to 64
	// CSS pixels, at up to two device pixels to one of those.
	Small = 128

	// Large is what a screen draws a person at when it draws them large: the
	// account's badge asks for 160 CSS pixels, and a profile larger still.
	Large = 512
)

const (
	// MaxBytes is the most an image may weigh. Below gRPC's default of four
	// mebibytes for a whole message, with room for the rest of the request.
	//
	// And the most a read of any picture's file answers: an original is
	// never heavier than what was handed over, and the heaviest variant is
	// within it (the package comment says by how much).
	MaxBytes = 2 << 20

	// MaxSide is the most pixels an image may have on a side. Read from the
	// header before anything is decoded, because a small file can claim a vast
	// image and decoding one costs the memory the claim says.
	//
	// It was 4096, and one image of that cost what a portrait is many times
	// too small to need: 93 MiB allocated for 57 KiB of PNG,
	// 157 MiB at sixteen bits a channel, and 269 MiB for 98 KiB of
	// progressive JPEG (#279). At 2048 those are 41, 57 and 85 MiB, and
	// `TestTheLargestPictureIsRenderedWithinABound` holds what the wire takes
	// to under 96. A camera's photograph is larger than this on a side, and is
	// made smaller by whoever hands it over: a page draws it to a canvas
	// (`ts/lib/picture.tsx`, which says this number again in
	// `ts/lib/portrait.ts`), and a directory's photograph is a few hundred
	// pixels to begin with.
	MaxSide = 2048

	// AtOnce is how many images a process renders at once. The rest wait
	// their turn for as long as their call lasts. A portrait and a banner
	// take the same turns (`banner.go`): a process renders two images at
	// once, whichever kind each is, and each is held to the one bound.
	//
	// Two, which is the most memory rendering holds: twice what [MaxSide]
	// says one costs. A render is a fraction of a second for a photograph
	// and a second or two for the largest image there is, so a turn comes
	// round quickly for anybody not handing over the largest image on
	// purpose -- and those are the calls the wait is for.
	AtOnce = 2

	// MaxURL is the longest `profile.picture` roster keeps.
	MaxURL = 2048
)

var (
	// ErrNotAnImage is bytes that are not one of the formats roster reads,
	// or cannot be walked or decoded as the one they say they are. An
	// animated WebP is one: `golang.org/x/image/webp` does not read it.
	ErrNotAnImage = errors.New("not an image this reads: JPEG, PNG, GIF, WebP or SVG")

	// ErrTooLarge is an image over [MaxBytes] or [MaxSide], or an SVG over
	// [MaxSVGBytes].
	ErrTooLarge = errors.New("too large")

	// ErrURL is a picture URL that is not one roster hands a page.
	ErrURL = errors.New("an https URL, which a page fetches as it is")
)

// turns is the renders running now: one is taken before an image is decoded
// and given back when its portrait is made. See [AtOnce].
var turns = make(chan struct{}, AtOnce)

// Portrait is a picture as roster keeps it: two square WebPs of the same
// image, the image they were made from, and the square of it they are.
type Portrait struct {
	// Small is [Small] pixels a side, or the square's own side when it is
	// smaller.
	Small Rendition

	// Large is [Large] pixels a side, or the square's own side when it is
	// smaller. Where that is no larger than [Small] it is the small one,
	// byte for byte, so the two are one file.
	Large Rendition

	// Original is the image the two were made from (`edit.go`). Nothing
	// where they were made from an original already kept ([RenderKept]).
	Original Original

	// Crop is the square of the original the two are, as `image.proto`
	// writes a crop: the largest centred square of what the crop asked for
	// kept, turned as it was asked. Nil where that is the whole of a square
	// image, unturned.
	Crop *pdpb.ImageCrop

	// MediaType is what the two are: [WebP], or [SVGType] where the image
	// is an SVG (`svg.go`), whose one variant is answered as both.
	MediaType string
}

// Rendition is one size of a portrait.
type Rendition struct {
	// Side is its width and its height, in pixels.
	Side int

	// Image is the file, a [WebP].
	Image []byte
}

// Render is [RenderCrop] with no crop: the square in the middle of the
// image.
func Render(ctx context.Context, b []byte) (Portrait, error) {
	return RenderCrop(ctx, b, nil)
}

// RenderCrop is the portrait an image makes: the image kept as its original
// (`strip.go`), and of it the largest centred square of what `crop` keeps --
// of the whole image where `crop` is nil or all zero -- turned as `crop`
// says, at [Small] and at [Large] or the square's own side where that is
// smaller, as [WebP] with its transparency.
//
// The square is of the original as it is seen, upright: its orientation tag
// is honoured (`orient.go`), and its fractions are of that.
//
// An image smaller than a size is not enlarged. Its own size is that
// rendition instead, which is a smaller portrait and a truthful one; and a
// square no larger than [Small] is one rendition, answered as both.
//
// # In two steps, and only the second waits
//
// What an image is, is read from its header first, and one that is too large
// or no image is refused there, and so is a crop that makes no rectangle of
// it: at once, whatever else is being rendered, having cost nothing. One
// that will be rendered takes a turn ([AtOnce]) and waits for it while `ctx`
// lasts. A call that ends waiting is answered with why `ctx` ended -- its
// deadline, or its caller gone -- which is nothing about the image.
func RenderCrop(ctx context.Context, b []byte, crop *pdpb.ImageCrop) (_ Portrait, err error) {
	// A decoder that panics on what it was handed has still been handed
	// something that is not a picture, and the answer to that is a refusal
	// rather than a process gone.
	defer func() {
		if r := recover(); r != nil {
			err = ErrNotAnImage
		}
	}()
	if IsSVG(b) {
		return svgPortrait(b, crop, true)
	}

	m, orig, done, err := begin(ctx, b, crop, true)
	if err != nil {
		return Portrait{}, err
	}
	defer done()

	p, err := square(m, crop)
	if err != nil {
		return Portrait{}, err
	}
	p.Original = orig

	return p, nil
}

// RenderKept is the portrait [RenderCrop] makes of an original it kept
// before, `original`, with another crop: the same squares, and no
// [Portrait.Original] -- the original is the one kept, as it is.
//
// Held to what [RenderCrop] holds an image to, in the same order and in the
// same turns; an original roster kept is within all of it. It is read as it
// is, with nothing taken out, and its orientation tag honoured: an original
// kept from #783 on carries its tag (`strip.go`), and one an earlier build
// kept is upright in its pixels and has none.
func RenderKept(ctx context.Context, original []byte, crop *pdpb.ImageCrop) (_ Portrait, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = ErrNotAnImage
		}
	}()

	if IsSVG(original) {
		return svgPortrait(original, crop, false)
	}

	m, _, done, err := begin(ctx, original, crop, false)
	if err != nil {
		return Portrait{}, err
	}
	defer done()

	return square(m, crop)
}

// begin is what every render starts with, in this order: too many bytes;
// what is not the image taken out, where `handed` -- what somebody handed
// over, and not an original kept, which is read as it is ([strip]); the
// header read from what is kept (no image, or a side over [MaxSide]); its
// orientation read from what is kept; the crop checked against it as it is
// seen; a turn taken; and what is kept decoded and drawn upright. It
// answers that, and the original, which is what is kept where `handed` and
// nothing otherwise. `done` gives the turn back.
func begin(ctx context.Context, b []byte, crop *pdpb.ImageCrop, handed bool) (_ *image.RGBA, _ Original, done func(), err error) {
	if len(b) > MaxBytes {
		return nil, Original{}, nil, fmt.Errorf("%w: %d bytes, and the most is %d", ErrTooLarge, len(b), MaxBytes)
	}
	kept, kind := b, kindOf(b)
	if handed {
		if kept, kind, err = strip(b); err != nil {
			return nil, Original{}, nil, err
		}
	}
	c, err := header(kept, kind)
	if err != nil {
		return nil, Original{}, nil, err
	}
	o := orientation(kept)
	w, h := c.Width, c.Height
	if o >= 5 {
		w, h = h, w
	}
	if err := checkKept(crop, w, h); err != nil {
		return nil, Original{}, nil, err
	}

	done, err = take(ctx)
	if err != nil {
		return nil, Original{}, nil, err
	}
	src, err := decode(kept, kind)
	if err != nil {
		done()
		return nil, Original{}, nil, ErrNotAnImage
	}

	var orig Original
	if handed {
		orig = Original{Image: kept, MediaType: kind, Width: w, Height: h}
	}

	return upright(src, o), orig, done, nil
}

// square is the portrait `m` makes, upright, of the crop `crop`.
func square(m *image.RGBA, crop *pdpb.ImageCrop) (Portrait, error) {
	W, H := m.Bounds().Dx(), m.Bounds().Dy()
	sq := squareOf(crop, W, H)
	r := regionOf(sq, W, H)
	side := pixels(min(r.w, r.h))

	// The square, once, with nothing under it -- what is transparent stays
	// so, and a corner a turn leaves showing nothing is transparent -- and
	// at no more than twice the large size.
	//
	// Twice and not as it is, for what making it smaller costs: each pixel
	// of the 512 is sampled from the square by a filter that reaches four
	// pixels round it at its own scale ([scaled]), so from a square of 2048
	// it is four times the reads of one of 1024. Sampled at a half or more
	// first, by a filter that reaches only the pixels beside it -- which at
	// a half is the average of each four, and loses nothing the 512 would
	// have kept -- it is not.
	mid := min(side, 2*Large)
	at := image.NewRGBA(image.Rect(0, 0, mid, mid))
	switch {
	case sq == nil && mid == side:
		draw.Draw(at, at.Bounds(), m, image.Point{}, draw.Src)
	case sq == nil:
		draw.ApproxBiLinear.Scale(at, at.Bounds(), m, m.Bounds(), draw.Src, nil)
	default:
		frame(at, m, r)
	}

	render := func(size int) (Rendition, error) {
		out := at
		if size != mid {
			out = image.NewRGBA(image.Rect(0, 0, size, size))
			scaled(out, at)
		}
		b, err := encode(out)
		if err != nil {
			return Rendition{}, err
		}

		return Rendition{Side: size, Image: b}, nil
	}

	small, err := render(min(Small, side))
	if err != nil {
		return Portrait{}, err
	}
	if side <= Small {
		return Portrait{Small: small, Large: small, Crop: sq, MediaType: WebP}, nil
	}
	large, err := render(min(Large, side))
	if err != nil {
		return Portrait{}, err
	}

	return Portrait{Small: small, Large: large, Crop: sq, MediaType: WebP}, nil
}

// header is the first of the two steps, which [Render] and [RenderBanner]
// share: what is kept of what was handed over, a file of the kind `kind`,
// read from its header alone ([config]), and refused there if it is no
// image or too large a side.
func header(b []byte, kind string) (image.Config, error) {
	c, err := config(b, kind)
	if err != nil || c.Width < 1 || c.Height < 1 {
		return image.Config{}, ErrNotAnImage
	}
	if c.Width > MaxSide || c.Height > MaxSide {
		return image.Config{}, fmt.Errorf("%w: %dx%d pixels, and the most is %d a side", ErrTooLarge, c.Width, c.Height, MaxSide)
	}

	return c, nil
}

// take is the second: a turn ([AtOnce]), waited for while `ctx` lasts, and
// what gives it back.
func take(ctx context.Context) (func(), error) {
	// Asked first, so that a call already over takes no turn it would have
	// had by chance.
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("waiting for a turn to render a picture: %w", err)
	}
	select {
	case turns <- struct{}{}:
		return func() { <-turns }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("waiting for a turn to render a picture: %w", ctx.Err())
	}
}

// CheckURL refuses a `profile.picture` roster will not hand a page. Empty is no
// picture, and is fine.
//
// https and nothing else. A page puts this in `src`, or in `href` for a link
// to the full picture, and a scheme that is not a fetch -- `javascript:`, a
// `data:` document -- is one a page can be made to run. Plain http is refused
// too: a page served over https will not load it, so it is a picture nobody
// can see.
func CheckURL(v string) error { return CheckURLWithin(v, MaxURL) }

// CheckURLWithin is [CheckURL] with another length to hold to: what a
// profile's other addresses are held to, which a page draws as links, at a
// bound of their own (`server/core/form.go`).
func CheckURLWithin(v string, most int) error {
	if v == "" {
		return nil
	}
	if len(v) > most {
		return fmt.Errorf("%w: %d bytes, and the most is %d", ErrURL, len(v), most)
	}

	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ErrURL
	}

	return nil
}
