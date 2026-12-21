// Package portrait is a picture of somebody as roster keeps one: an image
// handed over once, kept as its original and rendered at the two sizes a
// screen draws a person, each a file in roster's file store, which the row
// refers to by digest (`Holder.portrait_image`, and `portrait_small` and
// `portrait_large` beside it). How the original and the crop are kept is
// `edit.go`'s.
//
// # Why roster renders rather than keeping what it was handed
//
// Because then what is kept is bounded by this file and not by whoever
// called. A caller handing over a portrait could hand over a megabyte of one,
// or two sizes that are two different people, and every page drawing people
// would fetch what they chose. Rendered here, a portrait is the same few tens
// of kilobytes whoever wrote it, and a caller sends the one thing it has,
// which is an image. It is also why the route that serves one, at
// `/portraits/`, may serve it as the image it is: the bytes are this file's,
// never a caller's.
//
// # Why the image is decoded at all
//
// Measuring is not enough: a JPEG says how large it is in its header, and a
// header is something anybody can write. Decoding is the check that it is a
// picture, the crop and the scaling need the pixels anyway, and re-encoding
// drops whatever else the file carried -- a camera's metadata, which can be
// where a photograph was taken.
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
// come to, and keeping the original and turning a crop are within it
// (`edit.go`).
package portrait

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"net/url"

	// The formats an image may arrive in, registered for `image.Decode`.
	_ "image/gif"
	_ "image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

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

// What each size is encoded at.
//
// The small one high, because at 128 pixels the difference between this and
// the encoder's default is a few hundred bytes and the difference on a face
// is visible.
//
// The large one at 80, so that a photograph stays under about 64 KiB, which
// is what a page fetching one for a badge should have to wait for. Measured
// on photographs cropped and scaled to 512 as [Render] does: one taken at 661
// pixels a side is 31 KiB at 80 and 35 at 85, a detailed one 32 and 38, and
// what costs most at this size -- foliage, a patterned shirt -- grows by
// about a fifth from 80 to 85, which is the margin under 64 KiB. Below 80 the
// saving is a few kilobytes and the blocks begin to show on skin.
const (
	smallQuality = 85
	largeQuality = 80
)

var (
	// ErrNotAnImage is bytes that do not decode as one of the formats above.
	ErrNotAnImage = errors.New("not an image this reads: JPEG, PNG, GIF or WebP")

	// ErrTooLarge is an image over [MaxBytes] or [MaxSide].
	ErrTooLarge = errors.New("too large")

	// ErrURL is a picture URL that is not one roster hands a page.
	ErrURL = errors.New("an https URL, which a page fetches as it is")
)

// turns is the renders running now: one is taken before an image is decoded
// and given back when its portrait is made. See [AtOnce].
var turns = make(chan struct{}, AtOnce)

// Portrait is a picture as roster keeps it: two square JPEGs of the same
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
}

// Rendition is one size of a portrait.
type Rendition struct {
	// Side is its width and its height, in pixels.
	Side int

	// JPEG is the image.
	JPEG []byte
}

// Render is [RenderCrop] with no crop: the square in the middle of the
// image.
func Render(ctx context.Context, b []byte) (Portrait, error) {
	return RenderCrop(ctx, b, nil)
}

// RenderCrop is the portrait an image makes: the image kept as its original
// (`edit.go`), and of it the largest centred square of what `crop` keeps --
// of the whole image where `crop` is nil or all zero -- turned as `crop`
// says, at [Small] and at [Large] or the square's own side where that is
// smaller, as JPEG over white.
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

	m, done, err := begin(ctx, b, crop, true)
	if err != nil {
		return Portrait{}, err
	}
	defer done()

	orig, m, err := keepOriginal(m)
	if err != nil {
		return Portrait{}, err
	}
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
// same turns; an original roster kept is within all of it.
func RenderKept(ctx context.Context, original []byte, crop *pdpb.ImageCrop) (_ Portrait, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = ErrNotAnImage
		}
	}()

	m, done, err := begin(ctx, original, crop, false)
	if err != nil {
		return Portrait{}, err
	}
	defer done()

	return square(m, crop)
}

// begin is what every render starts with: what is handed over admitted
// ([admit]), the crop checked against it as it is seen, a turn taken, and
// the image decoded and drawn upright -- turned as its orientation tag says
// where `oriented`, which an original roster kept has none of. `done` gives
// the turn back.
func begin(ctx context.Context, b []byte, crop *pdpb.ImageCrop, oriented bool) (_ *image.RGBA, done func(), err error) {
	c, err := admit(b)
	if err != nil {
		return nil, nil, err
	}
	o := 1
	if oriented {
		o = orientation(b)
	}
	w, h := c.Width, c.Height
	if o >= 5 {
		w, h = h, w
	}
	if err := checkKept(crop, w, h); err != nil {
		return nil, nil, err
	}

	done, err = take(ctx)
	if err != nil {
		return nil, nil, err
	}
	src, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		done()
		return nil, nil, ErrNotAnImage
	}

	return upright(src, o), done, nil
}

// square is the portrait `m` makes, upright, of the crop `crop`.
func square(m *image.RGBA, crop *pdpb.ImageCrop) (Portrait, error) {
	W, H := m.Bounds().Dx(), m.Bounds().Dy()
	sq := squareOf(crop, W, H)
	r := regionOf(sq, W, H)
	side := pixels(min(r.w, r.h))

	// The square, once, over white -- JPEG has no transparency, and a
	// transparent pixel left as it is encodes as black, as does a corner a
	// turn leaves showing nothing -- and at no more than twice the large
	// size.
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
	draw.Draw(at, at.Bounds(), image.White, image.Point{}, draw.Src)
	switch {
	case sq == nil && mid == side:
		draw.Draw(at, at.Bounds(), m, image.Point{}, draw.Over)
	case sq == nil:
		draw.ApproxBiLinear.Scale(at, at.Bounds(), m, m.Bounds(), draw.Over, nil)
	default:
		frame(at, m, r, draw.Over)
	}

	render := func(size, quality int) (Rendition, error) {
		out := at
		if size != mid {
			out = image.NewRGBA(image.Rect(0, 0, size, size))
			scaled(out, at)
		}

		var w bytes.Buffer
		if err := jpeg.Encode(&w, out, &jpeg.Options{Quality: quality}); err != nil {
			return Rendition{}, err
		}

		return Rendition{Side: size, JPEG: w.Bytes()}, nil
	}

	small, err := render(min(Small, side), smallQuality)
	if err != nil {
		return Portrait{}, err
	}
	if side <= Small {
		return Portrait{Small: small, Large: small, Crop: sq}, nil
	}
	large, err := render(min(Large, side), largeQuality)
	if err != nil {
		return Portrait{}, err
	}

	return Portrait{Small: small, Large: large, Crop: sq}, nil
}

// admit is the first of the two steps, which [Render] and [RenderBanner]
// share: what is handed over, read from its weight and its header alone, and
// refused there if it is too large or no image.
func admit(b []byte) (image.Config, error) {
	if len(b) > MaxBytes {
		return image.Config{}, fmt.Errorf("%w: %d bytes, and the most is %d", ErrTooLarge, len(b), MaxBytes)
	}

	c, _, err := image.DecodeConfig(bytes.NewReader(b))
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
