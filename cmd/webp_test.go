package cmd_test

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

// What a picture is kept as since #783: its original the file as it was
// sent, less what is not the image, and every variant a WebP; and a row an
// earlier build wrote answered as what it is.

// placeMark is what [photographed] writes as where a photograph was taken:
// a string no encoder writes of its own.
const placeMark = "taken-at-N37.5665E126.9780"

// photographed is a JPEG as a phone writes one, held upright: stored 40 wide
// and 80 high, with an EXIF block that says to turn it a quarter clockwise
// and where it was taken.
func photographed(t *testing.T) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, 40, 80))
	for y := range 80 {
		for x := range 40 {
			m.Set(x, y, color.NRGBA{uint8(x * 6), uint8(y * 3), 120, 255})
		}
	}
	var raw bytes.Buffer
	require.NoError(t, jpeg.Encode(&raw, m, &jpeg.Options{Quality: 90}))

	// IFD0 of two entries: the orientation, and a description that is the
	// place, after the IFD.
	o := binary.BigEndian
	text := append([]byte(placeMark), 0)
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, 0, 2}
	tiff = o.AppendUint16(tiff, 0x0112)
	tiff = o.AppendUint16(tiff, 3)
	tiff = o.AppendUint32(tiff, 1)
	tiff = o.AppendUint32(tiff, 6<<16)
	tiff = o.AppendUint16(tiff, 0x010e)
	tiff = o.AppendUint16(tiff, 2)
	tiff = o.AppendUint32(tiff, uint32(len(text)))
	tiff = o.AppendUint32(tiff, 8+2+2*12+4)
	tiff = o.AppendUint32(tiff, 0)
	tiff = append(tiff, text...)

	exif := append([]byte("Exif\x00\x00"), tiff...)
	app1 := o.AppendUint16([]byte{0xff, 0xe1}, uint16(2+len(exif)))
	app1 = append(app1, exif...)
	b := raw.Bytes()

	return append(append(append([]byte{}, b[:2]...), app1...), b[2:]...)
}

// animated is a GIF of two frames, 60 by 30.
func animated(t *testing.T) []byte {
	t.Helper()
	frame := func(i uint8) *image.Paletted {
		m := image.NewPaletted(image.Rect(0, 0, 60, 30), color.Palette{color.Black, color.White})
		for p := range m.Pix {
			m.Pix[p] = i
		}
		return m
	}
	var b bytes.Buffer
	require.NoError(t, gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{frame(0), frame(1)}, Delay: []int{10, 10}}))

	return b.Bytes()
}

// TestAPictureWrittenIsAnsweredAsWebPAndItsOriginalAsTheFileSent: each of
// the two pictures, written from a phone's JPEG and from a GIF, keeps its
// variants as WebP -- on the row, answered by the call and by the route --
// and its original as the type that was sent, byte for byte what is kept of
// the file ([portrait.RenderCrop]'s original): its place gone, its turn
// kept, its sides the way up it is seen.
func TestAPictureWrittenIsAnsweredAsWebPAndItsOriginalAsTheFileSent(t *testing.T) {
	b, ctx := build(t)
	c := b.Ungated.Holder()
	dana := b.holder(t, ctx, b.Contoso, "dana")
	ref := app.HolderRef_builder{Id: dana.Bytes()}.Build()
	viewer := b.grantee(t, ctx, "pictures", getHolder, portraitMethod, bannerMethod)
	h, err := b.Http(ctx, browser(""), b.grpc(t))
	require.NoError(t, err)

	for _, k := range []struct {
		name, kind, file string
		image            []byte
		seen             []uint32
	}{
		{"a phone's JPEG", "image/jpeg", "original.jpg", photographed(t), []uint32{80, 40}},
		{"a GIF", "image/gif", "original.gif", animated(t), []uint32{60, 30}},
	} {
		for _, w := range pictureWays {
			t.Run(k.name+", "+w.name, func(t *testing.T) {
				x := require.New(t)
				v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
				x.NoError(err)
				v, err = w.write(ctx, c, ref, v, k.image, nil)
				x.NoError(err)
				e := w.edit(v)

				want, err := portrait.RenderCrop(ctx, k.image, nil)
				x.NoError(err)
				o := e.GetOriginal()
				x.Equal(k.kind, o.GetFile().GetMediaType())
				x.Equal(k.file, o.GetFile().GetName())
				x.Equal(k.seen, []uint32{o.GetWidth(), o.GetHeight()})

				res, err := c.Original(ctx, app.HolderOriginalRequest_builder{Ref: ref, Picture: w.picture}.Build())
				x.NoError(err)
				x.Equal(k.kind, res.GetMediaType())
				x.Equal(want.Original.Image, res.GetImage(), "the original answered is not what is kept of the file sent")
				x.LessOrEqual(len(res.GetImage()), len(k.image))
				x.NotContains(string(res.GetImage()), placeMark, "the original keeps where the photograph was taken")
				x.Equal(k.seen, []uint32{res.GetWidth(), res.GetHeight()})

				name := "portrait.webp"
				if w.name == "banner" {
					name = "banner.webp"
				}
				for _, vr := range e.GetVariants() {
					x.Equal(portrait.WebP, vr.GetFile().GetMediaType())
					x.Equal(name, vr.GetFile().GetName())
				}

				path := cmd.PortraitsPath + dana.String() + "/small"
				if w.name == "banner" {
					br, err := c.Banner(ctx, app.HolderBannerRequest_builder{Ref: ref}.Build())
					x.NoError(err)
					x.Equal(portrait.WebP, br.GetMediaType())
					path = cmd.BannersPath + dana.String()
				} else {
					for _, size := range []app.PortraitSize{app.PortraitSize_PORTRAIT_SIZE_SMALL, app.PortraitSize_PORTRAIT_SIZE_LARGE} {
						pr, err := c.Portrait(ctx, app.HolderPortraitRequest_builder{Ref: ref, Size: size}.Build())
						x.NoError(err)
						x.Equal(portrait.WebP, pr.GetMediaType())
					}
				}
				hr, body := fetch(t, h, http.MethodGet, path, plainly(viewer))
				x.Equal(http.StatusOK, hr.StatusCode, "%s", body)
				x.Equal(portrait.WebP, hr.Header.Get("Content-Type"))
			})
		}
	}
}

// TestAPictureAnEarlierBuildWroteIsAnsweredAsItIsAndCroppedAgainIntoWebP: a
// row as #781 wrote it -- a portrait of JPEG variants and a banner of a PNG,
// each with an original encoded again as a PNG or a JPEG -- is answered as
// it is, by the calls and the routes, and nothing of it is rewritten. A new
// crop of either renders WebP from the original it has and writes that
// original back as it was. And a file the row says is of a type roster never
// wrote is not answered.
func TestAPictureAnEarlierBuildWroteIsAnsweredAsItIsAndCroppedAgainIntoWebP(t *testing.T) {
	b, ctx := build(t)
	c := b.Ungated.Holder()
	who := b.holder(t, ctx, b.Contoso, "ola")
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()
	viewer := b.grantee(t, ctx, "pictures", getHolder, portraitMethod, bannerMethod)
	h, err := b.Http(ctx, browser(""), b.grpc(t))
	require.NoError(t, err)

	put := func(data []byte, name, kind string, w, h int) *pdpb.Image {
		t.Helper()
		a, _, err := b.Assets.Upload(ctx, b.Contoso, bytes.NewReader(data))
		require.NoError(t, err)
		a.SetName(name)
		a.SetMediaType(kind)
		a, err = b.Assets.Claim(ctx, b.Contoso, a)
		require.NoError(t, err)

		return pdpb.Image_builder{File: a, Width: uint32(w), Height: uint32(h)}.Build()
	}
	jpegOf := func(w, h int, c color.Color) []byte {
		t.Helper()
		m := image.NewNRGBA(image.Rect(0, 0, w, h))
		for i := range m.Pix {
			m.Pix[i] = 0xff
		}
		for y := range h {
			for x := range w / 2 {
				m.Set(x, y, c)
			}
		}
		var out bytes.Buffer
		require.NoError(t, jpeg.Encode(&out, m, &jpeg.Options{Quality: 80}))
		return out.Bytes()
	}
	pngOf := func(w, h int) []byte {
		t.Helper()
		var out bytes.Buffer
		require.NoError(t, png.Encode(&out, image.NewNRGBA(image.Rect(0, 0, w, h))))
		return out.Bytes()
	}

	red := color.NRGBA{200, 30, 30, 255}
	portraitWas := pdpb.EditableImage_builder{
		Original: put(banner(t, 300, 200, red), "original.png", "image/png", 300, 200),
		Crop:     cropOf(1.0/6, 0, 1.0/6, 0, 0),
		Variants: []*pdpb.Image{
			put(jpegOf(128, 128, red), "portrait.jpg", "image/jpeg", 128, 128),
			put(jpegOf(200, 200, red), "portrait.jpg", "image/jpeg", 200, 200),
		},
	}.Build()
	bannerWas := pdpb.EditableImage_builder{
		Original: put(jpegOf(600, 200, red), "original.jpg", "image/jpeg", 600, 200),
		Variants: []*pdpb.Image{put(pngOf(600, 200), "banner.png", "image/png", 600, 200)},
	}.Build()
	require.NoError(t, b.Ent.Holder.UpdateOneId(who.Uuid()).SetPortrait(portraitWas).SetBanner(bannerWas).Exec(ctx))

	t.Run("answered as it is", func(t *testing.T) {
		x := require.New(t)
		for size, at := range map[app.PortraitSize]int{app.PortraitSize_PORTRAIT_SIZE_SMALL: 0, app.PortraitSize_PORTRAIT_SIZE_LARGE: 1} {
			res, err := c.Portrait(ctx, app.HolderPortraitRequest_builder{Ref: ref, Size: size}.Build())
			x.NoError(err)
			x.Equal("image/jpeg", res.GetMediaType())
			x.Equal(portraitWas.GetVariants()[at].GetFile().GetRef().GetDigest(), res.GetDigest())
		}
		res, err := c.Banner(ctx, app.HolderBannerRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		x.Equal("image/png", res.GetMediaType())
		x.Equal(bannerWas.GetVariants()[0].GetFile().GetRef().GetDigest(), res.GetDigest())

		for _, w := range pictureWays {
			o, err := c.Original(ctx, app.HolderOriginalRequest_builder{Ref: ref, Picture: w.picture}.Build())
			x.NoError(err)
			was := portraitWas
			if w.name == "banner" {
				was = bannerWas
			}
			x.Equal(was.GetOriginal().GetFile().GetMediaType(), o.GetMediaType())
			x.Equal(was.GetOriginal().GetFile().GetRef().GetDigest(), o.GetDigest())
		}

		for path, kind := range map[string]string{
			cmd.PortraitsPath + who.String() + "/large": "image/jpeg",
			cmd.BannersPath + who.String():              "image/png",
		} {
			hr, body := fetch(t, h, http.MethodGet, path, plainly(viewer))
			x.Equal(http.StatusOK, hr.StatusCode, "%s", body)
			x.Equal(kind, hr.Header.Get("Content-Type"))
		}

		v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		x.True(proto.Equal(portraitWas, v.GetPortrait()), "a read rewrote the portrait")
		x.True(proto.Equal(bannerWas, v.GetBanner()), "a read rewrote the banner")
	})

	t.Run("and cropped again into WebP, its original as it was", func(t *testing.T) {
		for _, w := range pictureWays {
			x := require.New(t)
			v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)
			was := proto.Clone(w.edit(v).GetOriginal()).(*pdpb.Image)
			v, err = w.write(ctx, c, ref, v, nil, leftHalf())
			x.NoError(err, w.name)
			e := w.edit(v)
			x.True(proto.Equal(was, e.GetOriginal()), "%s: the original is not written back as it was", w.name)
			x.True(b.kept(t, ctx, b.Contoso, originalOf(e)))
			x.NotEmpty(e.GetVariants())
			for _, vr := range e.GetVariants() {
				x.Equal(portrait.WebP, vr.GetFile().GetMediaType(), w.name)
			}
			w.answers(t, ctx, c, v)
		}
		res, err := c.Portrait(ctx, app.HolderPortraitRequest_builder{Ref: ref}.Build())
		require.NoError(t, err)
		require.Equal(t, portrait.WebP, res.GetMediaType())
	})

	t.Run("a type roster never wrote is not answered", func(t *testing.T) {
		x := require.New(t)
		v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		p := proto.Clone(v.GetPortrait()).(*pdpb.EditableImage)
		for _, vr := range p.GetVariants() {
			vr.GetFile().SetMediaType("text/html")
		}
		p.GetOriginal().GetFile().SetMediaType("text/html")
		bn := proto.Clone(v.GetBanner()).(*pdpb.EditableImage)
		bn.GetVariants()[0].GetFile().SetMediaType("image/svg+xml")
		x.NoError(b.Ent.Holder.UpdateOneId(who.Uuid()).SetPortrait(p).SetBanner(bn).Exec(ctx))

		_, err = c.Portrait(ctx, app.HolderPortraitRequest_builder{Ref: ref}.Build())
		x.Equal(codes.Internal, status.Code(err), "%v", err)
		_, err = c.Banner(ctx, app.HolderBannerRequest_builder{Ref: ref}.Build())
		x.Equal(codes.Internal, status.Code(err), "%v", err)
		_, err = c.Original(ctx, app.HolderOriginalRequest_builder{Ref: ref, Picture: app.HolderPicture_HOLDER_PICTURE_PORTRAIT}.Build())
		x.Equal(codes.Internal, status.Code(err), "%v", err)
	})
}
