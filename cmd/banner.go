package cmd

import (
	"context"
	"net/http"

	"google.golang.org/grpc"

	"github.com/lesomnus/payday/web"
	"github.com/lesomnus/payday/webcall"

	app "github.com/lesomnus/roster/rstr"
)

// BannersPath is where a holder's banner is served, on `server.http`,
// `admin.http` and `control.http`: `GET /banners/{holder}`.
const BannersPath = "/banners/"

// A holder's banner, as an image a page puts in `<img src>`.
//
//	GET /banners/{holder}?v={digest}
//
// `HolderService/Banner` over HTTP, as [portraits] is `Portrait`: the
// listener's own chain asked of that method, so whatever is said of `Banner`
// -- a role, a key's list, a delegation, a method closed -- is said of this,
// and whose banner it answers is the wall's. One banner, so no size. Answered
// as a portrait is, `ETag`, `v`, the cache and all, as the type `Banner`
// said it is: a WebP, or a PNG or a JPEG an earlier build wrote, roster's own
// rendering (`server/portrait`),
// never what a caller sent.
func banners(ctx context.Context, chain grpc.UnaryServerInterceptor, next app.HolderServiceServer) http.Handler {
	door := webcall.New(ctx, chain)
	const method = app.HolderService_Banner_FullMethodName

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := door.Context(r)
		rw := &webcall.Response{ResponseWriter: w}
		defer webcall.Recover(ctx, rw, method)

		id, ok := holderIn(ctx, rw, r, method)
		if !ok {
			return
		}

		req := app.HolderBannerRequest_builder{
			Ref: app.HolderRef_builder{Id: id.Bytes()}.Build(),
		}.Build()
		v, err := webcall.Call(door, rw, r, method, req, next.Banner)
		if err != nil {
			webcall.Refuse(ctx, rw, method, err)
			return
		}
		pictured(rw, r, v.GetDigest(), v.GetMediaType(), v.GetImage())
	})
}

// mountBanners puts the route on `m`, refusing a page whose build has a
// `banners` of its own, for the reason [mountPortraits] refuses a
// `portraits`.
func mountBanners(m *web.Mux, h http.Handler, key, dir string) error {
	return mountPicture(m, BannersPath, "{holder}", "a holder's banner", h, key, dir)
}
