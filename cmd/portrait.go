package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/web"
	"github.com/lesomnus/payday/webcall"

	app "github.com/lesomnus/roster/rstr"
)

// PortraitsPath is where a person's picture is served, on `server.http`,
// `admin.http` and `control.http`: `GET /portraits/{holder}/{size}`.
const PortraitsPath = "/portraits/"

// A person's picture, as an image a page puts in `<img src>`.
//
//	GET /portraits/{holder}/{size}?v={digest}
//
// `{holder}` is their identifier as roster writes one in text, `{size}` is
// `small` or `large`, and `v`, which may be left out, is the digest the page
// read on the row for that size.
//
// # It is `HolderService/Portrait`, over HTTP
//
// Served as a call of that method through the listener's own chain
// (`payday/webcall`), `next` being the handler the listener's gRPC server
// was handed: the limiter's bucket, the access record, the authentication,
// the policy and the closed methods are the chain's, and nothing is wired
// here by hand. So this is the RPC's second transport -- payday's first
// honest choice -- and whatever is said of `Portrait` -- a role, a key's
// list, a delegation, a method closed -- is said of this. Whose picture it
// answers is the wall's, as `Get`'s is.
//
// A browser sends no `payday-identity` on a request for an image, and a
// session with none is served as the cookie's: the picture is answered to
// whoever's cookie the browser holds, which for a picture of somebody else is
// the right answer -- it is who is looking.
//
// # Served as what it is
//
// As the type `Portrait` said it is -- `image/webp`, `image/svg+xml`, or
// `image/jpeg` for a variant an earlier build wrote -- inline, where payday's
// file handler answers every file as an attachment of no type it trusts:
// these bytes are roster's own rendering (`server/portrait`), never what a
// caller sent, so there is nothing in them for a browser to run.
// `X-Content-Type-Options: nosniff` all the same.
//
// And `Content-Security-Policy: default-src 'none'; style-src
// 'unsafe-inline'; sandbox` on every answer, of every kind. An SVG opened by
// its address is a document, in this origin. What roster keeps of one cannot
// run, by how it is written: it is what roster understood of the file,
// written again from fixed lists (`server/portrait`'s `svg.go`). The policy
// is the second lock on the same door: nothing it holds may run, fetch, or
// reach this origin's cookies even so. `style-src 'unsafe-inline'` because a
// drawing's own sheet and `style` attributes are how it is coloured.
//
// The digest is the `ETag`, so a page that has the bytes is answered 304. A
// request that names the digest the row holds as `v` is that file for good,
// and is kept a year (`immutable`); one with no `v`, or one the row has moved
// on from, is asked again each time (`no-cache`), since the picture at this
// address changes when the person chooses another. `private` either way: it
// is who is looking that decided it may be seen. No `Range`, which nothing
// drawing a picture of tens of kilobytes asks.
func portraits(ctx context.Context, chain grpc.UnaryServerInterceptor, next app.HolderServiceServer) http.Handler {
	door := webcall.New(ctx, chain)
	const method = app.HolderService_Portrait_FullMethodName

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := door.Context(r)
		rw := &webcall.Response{ResponseWriter: w}
		defer webcall.Recover(ctx, rw, method)

		id, ok := holderIn(ctx, rw, r, method)
		if !ok {
			return
		}
		var size app.PortraitSize
		switch r.PathValue("size") {
		case "small":
			size = app.PortraitSize_PORTRAIT_SIZE_SMALL
		case "large":
			size = app.PortraitSize_PORTRAIT_SIZE_LARGE
		default:
			webcall.Refuse(ctx, rw, method, status.Error(codes.InvalidArgument, "size: small or large"))
			return
		}

		req := app.HolderPortraitRequest_builder{
			Ref:  app.HolderRef_builder{Id: id.Bytes()}.Build(),
			Size: size,
		}.Build()
		v, err := webcall.Call(door, rw, r, method, req, next.Portrait)
		if err != nil {
			webcall.Refuse(ctx, rw, method, err)
			return
		}
		pictured(rw, r, v.GetDigest(), v.GetMediaType(), v.GetImage())
	})
}

// holderIn is the holder a picture's route names, in the one spelling of
// their identifier, so that one picture is one address and a page's cache
// holds it once; or nothing, and the request refused as `method` refuses a
// bad argument.
func holderIn(ctx context.Context, rw *webcall.Response, r *http.Request, method string) (pdid.Id, bool) {
	id, err := pdid.Parse(r.PathValue("holder"))
	if err != nil || id.String() != r.PathValue("holder") {
		webcall.Refuse(ctx, rw, method, status.Error(codes.InvalidArgument, "holder: a person is named by their identifier"))
		return pdid.Id{}, false
	}

	return id, true
}

// PictureSecurityPolicy is the `Content-Security-Policy` every answer of a
// picture's route carries; [portraits] says why.
const PictureSecurityPolicy = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

// pictured answers a picture a method answered: the digest as the `ETag`,
// kept a year where `v` names it, 304 where the page has it, and the bytes as
// the type the method said, but to a `HEAD`; the policy on each. Every route to a picture
// answers so; [portraits] says why.
func pictured(rw *webcall.Response, r *http.Request, digest, kind string, image []byte) {
	tag := `"` + digest + `"`
	h := rw.Header()
	h.Set("ETag", tag)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", PictureSecurityPolicy)
	if q := r.URL.Query().Get("v"); q != "" && q == digest {
		h.Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "private, no-cache")
	}
	if matches(r.Header.Get("If-None-Match"), tag) {
		rw.WriteHeader(http.StatusNotModified)
		return
	}

	h.Set("Content-Type", kind)
	h.Set("Content-Length", strconv.Itoa(len(image)))
	rw.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = rw.Write(image)
	}
}

// matches is whether an `If-None-Match` names `tag`, weakly compared as a
// GET's is (RFC 9110 § 13.1.2).
func matches(header, tag string) bool {
	for v := range strings.SplitSeq(header, ",") {
		v = strings.TrimSpace(v)
		if v == "*" || strings.TrimPrefix(v, "W/") == tag {
			return true
		}
	}

	return false
}

// mountPortraits puts the route on `m`, refusing a page whose build has a
// `portraits` of its own: a `ServeMux` answers the longest pattern that
// matches, so the page's file -- or a route of its own in the browser, on
// reload -- would be answered with a picture, or a refusal, in its place.
// `dir` is the page's directory and `key` the setting that names it.
func mountPortraits(m *web.Mux, h http.Handler, key, dir string) error {
	return mountPicture(m, PortraitsPath, "{holder}/{size}", "a person's picture", h, key, dir)
}

// mountPicture puts a picture's route, `path` and then `rest`, on `m`,
// refusing a page whose build has a directory of that name, as
// [mountPortraits] says; `what` is what the route serves, said in the
// refusal.
func mountPicture(m *web.Mux, path, rest, what string, h http.Handler, key, dir string) error {
	if dir != "" {
		at := filepath.Join(dir, strings.Trim(path, "/"))
		if _, err := os.Stat(at); err == nil {
			return fmt.Errorf("%s: the page has its own %s (%s), which is where roster serves %s; the two cannot share it", key, path, at, what)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	m.Handle("GET "+path+rest, h)

	return nil
}
