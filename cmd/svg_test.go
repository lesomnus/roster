package cmd_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

// An SVG as a picture (#783): kept as roster wrote it again, its one variant
// an SVG of the crop, answered as `image/svg+xml` with the pictures' policy.

// drawing is an SVG 200 by 100, a comment and an editor's metadata in it.
const drawing = `<?xml version="1.0" encoding="UTF-8"?>
<!-- drawn by hand -->
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 100">
  <metadata>made in an editor</metadata>
  <rect width="200" height="100" fill="#2050c0"/>
  <circle cx="100" cy="50" r="40" fill="#f0c020"/>
</svg>`

// TestAnSVGIsAPictureKeptAsRosterWroteItAgain: each of the two pictures,
// written from an SVG, keeps as its original what roster understood of the
// file, written again, `original.svg` of the box's sides; and its one variant
// an SVG -- a portrait's the centred square, answered as both sizes, and a
// banner's the original itself, one file -- answered by the calls and the
// routes as `image/svg+xml` with the policy. A new crop of it is rendered from
// the original kept.
func TestAnSVGIsAPictureKeptAsRosterWroteItAgain(t *testing.T) {
	b, ctx := build(t)
	c := b.Ungated.Holder()
	dana := b.holder(t, ctx, b.Contoso, "dana")
	ref := app.HolderRef_builder{Id: dana.Bytes()}.Build()
	viewer := b.grantee(t, ctx, "pictures", getHolder, portraitMethod, bannerMethod)
	h, err := b.Http(ctx, browser(""), b.grpc(t))
	require.NoError(t, err)

	kept, err := portrait.ReadSVG([]byte(drawing))
	require.NoError(t, err)

	for _, w := range pictureWays {
		t.Run(w.name, func(t *testing.T) {
			x := require.New(t)
			v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)
			v, err = w.write(ctx, c, ref, v, []byte(drawing), nil)
			x.NoError(err)
			e := w.edit(v)

			o := e.GetOriginal()
			x.Equal(portrait.SVGType, o.GetFile().GetMediaType())
			x.Equal("original.svg", o.GetFile().GetName())
			x.Equal([]uint32{200, 100}, []uint32{o.GetWidth(), o.GetHeight()})
			res, err := c.Original(ctx, app.HolderOriginalRequest_builder{Ref: ref, Picture: w.picture}.Build())
			x.NoError(err)
			x.Equal(portrait.SVGType, res.GetMediaType())
			x.Equal(string(kept.Bytes()), string(res.GetImage()))

			x.Len(e.GetVariants(), 1)
			vr := e.GetVariants()[0]
			x.Equal(portrait.SVGType, vr.GetFile().GetMediaType())
			var body []byte
			path := cmd.BannersPath + dana.String()
			if w.name == "banner" {
				x.Equal("banner.svg", vr.GetFile().GetName())
				x.Equal([]uint32{200, 100}, []uint32{vr.GetWidth(), vr.GetHeight()})
				x.Equal(o.GetFile().GetRef().GetDigest(), vr.GetFile().GetRef().GetDigest(), "the whole box unturned is the original, one file")
				br, err := c.Banner(ctx, app.HolderBannerRequest_builder{Ref: ref}.Build())
				x.NoError(err)
				x.Equal(portrait.SVGType, br.GetMediaType())
				body = br.GetImage()
				x.Equal(string(kept.Bytes()), string(body))
			} else {
				path = cmd.PortraitsPath + dana.String() + "/large"
				x.Equal("portrait.svg", vr.GetFile().GetName())
				x.Equal([]uint32{100, 100}, []uint32{vr.GetWidth(), vr.GetHeight()})
				for _, size := range []app.PortraitSize{app.PortraitSize_PORTRAIT_SIZE_SMALL, app.PortraitSize_PORTRAIT_SIZE_LARGE} {
					pr, err := c.Portrait(ctx, app.HolderPortraitRequest_builder{Ref: ref, Size: size}.Build())
					x.NoError(err)
					x.Equal(portrait.SVGType, pr.GetMediaType())
					x.Equal(vr.GetFile().GetRef().GetDigest(), pr.GetDigest())
					body = pr.GetImage()
				}
				x.True(strings.HasPrefix(string(body), `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100" width="100" height="100">`), "%s", body)
			}

			hr, got := fetch(t, h, http.MethodGet, path, plainly(viewer))
			x.Equal(http.StatusOK, hr.StatusCode, "%s", got)
			x.Equal(portrait.SVGType, hr.Header.Get("Content-Type"))
			x.Equal(cmd.PictureSecurityPolicy, hr.Header.Get("Content-Security-Policy"))
			x.Equal("nosniff", hr.Header.Get("X-Content-Type-Options"))
			x.Equal(string(body), string(got))

			// A new crop, of the original kept, which is written back as
			// it was.
			v, err = w.write(ctx, c, ref, v, nil, cropOf(0.5, 0, 0, 0, 90))
			x.NoError(err)
			e2 := w.edit(v)
			x.Equal(o.GetFile().GetRef().GetDigest(), e2.GetOriginal().GetFile().GetRef().GetDigest())
			x.Len(e2.GetVariants(), 1)
			x.Equal(portrait.SVGType, e2.GetVariants()[0].GetFile().GetMediaType())
			x.Equal([]uint32{100, 100}, []uint32{e2.GetVariants()[0].GetWidth(), e2.GetVariants()[0].GetHeight()})
			x.Equal(90.0, e2.GetCrop().GetRotation())
			hr, got = fetch(t, h, http.MethodGet, path, plainly(viewer))
			x.Equal(http.StatusOK, hr.StatusCode, "%s", got)
			x.Contains(string(got), `rotate(90)`)
		})
	}
}

// TestAnSVGRefusedSaysEverythingItFound: an SVG holding what runs is refused
// as an invalid image, one violation at `image` for each finding, its line
// before it, and a last one counting those past the eighth; and the picture
// the row had stays.
func TestAnSVGRefusedSaysEverythingItFound(t *testing.T) {
	b, ctx := build(t)
	c := b.Ungated.Holder()
	dana := b.holder(t, ctx, b.Contoso, "dana")
	ref := app.HolderRef_builder{Id: dana.Bytes()}.Build()

	var inner strings.Builder
	inner.WriteString("\n<script>alert(1)</script>")
	for i := range 10 {
		fmt.Fprintf(&inner, "\n<rect onclick=\"%d\"/>", i)
	}
	bad := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10">` + inner.String() + "\n</svg>"

	for _, w := range pictureWays {
		t.Run(w.name, func(t *testing.T) {
			x := require.New(t)
			v, err := c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)
			v, err = w.write(ctx, c, ref, v, []byte(drawing), nil)
			x.NoError(err)
			had := w.edit(v).GetOriginal().GetFile().GetRef().GetDigest()

			_, err = w.write(ctx, c, ref, v, []byte(bad), nil)
			st := status.Convert(err)
			x.Equal(codes.InvalidArgument, st.Code(), "%v", err)
			var whys []string
			for _, d := range st.Details() {
				if br, ok := d.(*errdetails.BadRequest); ok {
					for _, f := range br.GetFieldViolations() {
						x.Equal("image", f.GetField())
						whys = append(whys, f.GetDescription())
					}
				}
			}
			want := []string{"line 2: a <script> element, which runs"}
			for i := range 7 {
				want = append(want, fmt.Sprintf("line %d: an onclick attribute, which runs", i+3))
			}
			want = append(want, "and 3 more")
			x.Equal(want, whys)
			x.Equal("image: "+strings.Join(want, "; image: "), st.Message())

			v, err = c.Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
			x.NoError(err)
			x.Equal(had, w.edit(v).GetOriginal().GetFile().GetRef().GetDigest())
		})
	}
}
