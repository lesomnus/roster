package cmd_test

import (
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/ent/access"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

// fetch is a GET of `path` on `h`, with `header` set.
func fetch(t *testing.T, h http.Handler, method, path string, header http.Header) (*http.Response, []byte) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, nil)
	require.NoError(t, err)
	for k, vs := range header {
		req.Header[k] = vs
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	return res, body
}

// plainly is the header a test's caller signs in with, over HTTP.
func plainly(who pdid.Id) http.Header {
	return http.Header{"Authorization": {auth.PlainScheme + " " + who.String()}}
}

// TestAPictureIsServedToABrowserAsThatCall: `GET /portraits/{holder}/{size}`
// on `server.http` is `HolderService/Portrait`, through the listener's chain,
// with the pictures' policy on every answer, 200, 304 and `HEAD` alike.
func TestAPictureIsServedToABrowserAsThatCall(t *testing.T) {
	b, ctx := build(t)
	dana := b.holder(t, ctx, b.Contoso, "dana")
	v := b.portrayed(t, ctx, dana, 300)
	small := smallFile(v).GetRef().GetDigest()
	viewer := b.grantee(t, ctx, "faces", getHolder, portraitMethod)

	h, err := b.Http(ctx, browser(""), b.grpc(t))
	require.NoError(t, err)
	at := cmd.PortraitsPath + dana.String()

	t.Run("the picture, as what it is", func(t *testing.T) {
		x := require.New(t)
		res, body := fetch(t, h, http.MethodGet, at+"/small", plainly(viewer))
		x.Equal(http.StatusOK, res.StatusCode, "%s", body)
		x.Equal(portrait.WebP, res.Header.Get("Content-Type"))
		x.Equal(`"`+small+`"`, res.Header.Get("ETag"))
		x.Equal("nosniff", res.Header.Get("X-Content-Type-Options"))
		x.Equal(cmd.PictureSecurityPolicy, res.Header.Get("Content-Security-Policy"))
		x.Equal("private, no-cache", res.Header.Get("Cache-Control"))
		x.EqualValues(len(body), res.ContentLength)
		x.Equal(portrait.Small, sideOf(t, body))

		res, body = fetch(t, h, http.MethodGet, at+"/large", plainly(viewer))
		x.Equal(http.StatusOK, res.StatusCode)
		x.Equal(300, sideOf(t, body))

		res, body = fetch(t, h, http.MethodHead, at+"/small", plainly(viewer))
		x.Equal(http.StatusOK, res.StatusCode)
		x.Equal(cmd.PictureSecurityPolicy, res.Header.Get("Content-Security-Policy"))
		x.Empty(body)
	})

	t.Run("kept for good only at the digest the row holds", func(t *testing.T) {
		x := require.New(t)
		res, _ := fetch(t, h, http.MethodGet, at+"/small?v="+small, plainly(viewer))
		x.Equal("private, max-age=31536000, immutable", res.Header.Get("Cache-Control"))

		res, _ = fetch(t, h, http.MethodGet, at+"/small?v="+largeFile(v).GetRef().GetDigest(), plainly(viewer))
		x.Equal("private, no-cache", res.Header.Get("Cache-Control"), "a digest that is not this file's was kept for good")
	})

	t.Run("not again to a page that has it", func(t *testing.T) {
		x := require.New(t)
		hd := plainly(viewer)
		hd.Set("If-None-Match", `"`+small+`"`)
		res, body := fetch(t, h, http.MethodGet, at+"/small", hd)
		x.Equal(http.StatusNotModified, res.StatusCode)
		x.Equal(cmd.PictureSecurityPolicy, res.Header.Get("Content-Security-Policy"))
		x.Empty(body)
	})

	t.Run("refused as the call is", func(t *testing.T) {
		x := require.New(t)
		for _, c := range []struct {
			path   string
			header http.Header
			want   int
		}{
			{at + "/small", nil, http.StatusUnauthorized},
			{at + "/small", plainly(b.grantee(t, ctx, "rows", getHolder)), http.StatusNotFound},
			{at + "/medium", plainly(viewer), http.StatusBadRequest},
			{cmd.PortraitsPath + "dana/small", plainly(viewer), http.StatusBadRequest},
			{cmd.PortraitsPath + b.holder(t, ctx, b.Contoso, "erin").String() + "/small", plainly(viewer), http.StatusNotFound},
		} {
			res, body := fetch(t, h, http.MethodGet, c.path, c.header)
			x.Equal(c.want, res.StatusCode, "%s: %s", c.path, body)
		}

		// Another tenant's person, as `Get` answers.
		other := b.holder(t, ctx, b.Fabrikam, "other")
		b.portrayed(t, ctx, other, 100)
		_, gerr := app.NewHolderServiceClient(served(t, b.Server)).Get(asOverTheWire(ctx, viewer),
			app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: other.Bytes()}.Build()}.Build())
		x.Equal(codes.NotFound, status.Code(gerr))
		res, _ := fetch(t, h, http.MethodGet, cmd.PortraitsPath+other.String()+"/small", plainly(viewer))
		x.Equal(http.StatusNotFound, res.StatusCode)
	})

	t.Run("on the access record", func(t *testing.T) {
		x := require.New(t)
		x.NoError(b.Access.Flush(ctx))
		rs, err := b.Ent.Access.Query().Where(access.ActionEQ(portraitMethod), access.ActorIdEQ(viewer.Uuid())).All(ctx)
		x.NoError(err)
		x.NotEmpty(rs, "a picture served over HTTP left no row")
	})

	t.Run("and counted by the listener's limiter", func(t *testing.T) {
		x := require.New(t)
		limited := browser("")
		limited.Server.Limit = config.LimitConfig{Rate: 1, Burst: 1}
		g, err := b.Grpc(ctx, limited)
		x.NoError(err)
		h, err := b.Http(ctx, limited, g)
		x.NoError(err)

		res, _ := fetch(t, h, http.MethodGet, at+"/small", plainly(viewer))
		x.Equal(http.StatusOK, res.StatusCode)
		res, _ = fetch(t, h, http.MethodGet, at+"/small", plainly(viewer))
		x.Equal(http.StatusTooManyRequests, res.StatusCode, "the route is not counted by the listener's limiter")
	})
}

// TestAPictureIsServedOnTheAdminAndControlListeners: each listener that serves
// one of roster's pages serves the route, through its own chain and its own plane -- the
// admin port a customer's person to an operator, the control port an
// operator's own picture -- to the session cookie a browser holds.
func TestAPictureIsServedOnTheAdminAndControlListeners(t *testing.T) {
	ctx := t.Context()
	s, c, out := adminDeployment(t, nil)
	k := signIn(t, s, "admin", passwordFrom(t, out))
	require.NotNil(t, k)
	cookie := http.Header{"Cookie": {k.Name + "=" + k.Value}}

	t.Run("admin.http", func(t *testing.T) {
		x := require.New(t)
		tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "newco"}.Build())
		x.NoError(err)
		who, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: tn.GetId()}.Build(), Alias: "alice",
		}.Build())
		x.NoError(err)
		v, err := s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
			Ref: app.HolderRef_builder{Id: who.GetId()}.Build(), DateUpdated: who.GetDateUpdated(),
			Image: face(t, 200, color.NRGBA{200, 30, 30, 255}),
		}.Build())
		x.NoError(err)

		g, err := s.GrpcAdmin(ctx, c)
		x.NoError(err)
		h, err := s.AdminHttp(ctx, c, g)
		x.NoError(err)

		at := cmd.PortraitsPath + pdid.Id(who.GetId()).String() + "/large"
		res, body := fetch(t, h, http.MethodGet, at, cookie)
		x.Equal(http.StatusOK, res.StatusCode, "%s", body)
		x.Equal(`"`+largeFile(v).GetRef().GetDigest()+`"`, res.Header.Get("ETag"))
		x.Equal(200, sideOf(t, body))

		res, _ = fetch(t, h, http.MethodGet, at, nil)
		x.Equal(http.StatusUnauthorized, res.StatusCode)
	})

	t.Run("control.http", func(t *testing.T) {
		x := require.New(t)

		// The operator's own row, in the control plane.
		g, err := s.GrpcControl(ctx, c)
		x.NoError(err)
		me, err := app.NewMeServiceClient(pdtest.Serve(t, g)).Get(
			metadata.AppendToOutgoingContext(ctx, "cookie", k.Name+"="+k.Value), app.MeGetRequest_builder{}.Build())
		x.NoError(err)
		row, err := s.Control.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: me.GetId()}.Build()}.Build())
		x.NoError(err)
		_, err = s.Control.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
			Ref: app.HolderRef_builder{Id: me.GetId()}.Build(), DateUpdated: row.GetDateUpdated(),
			Image: face(t, 90, color.NRGBA{30, 30, 200, 255}),
		}.Build())
		x.NoError(err)

		h, err := s.ControlHttp(ctx, c, g)
		x.NoError(err)

		at := cmd.PortraitsPath + pdid.Id(me.GetId()).String() + "/small"
		res, body := fetch(t, h, http.MethodGet, at, cookie)
		x.Equal(http.StatusOK, res.StatusCode, "%s", body)
		x.Equal(90, sideOf(t, body))

		// Kept in the control plane's own store, and not the data plane's.
		_, _, _, err = s.Assets.Open(ctx, pdid.Id(row.GetTenant().GetId()), res.Header.Get("ETag")[1:len(res.Header.Get("ETag"))-1])
		x.Equal(codes.NotFound, status.Code(err), "an operator's picture is in the data plane's store")

		res, _ = fetch(t, h, http.MethodGet, at, nil)
		x.Equal(http.StatusUnauthorized, res.StatusCode)
	})
}
