package cmd_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/flob"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/config"

	"github.com/lesomnus/roster/cmd"
)

// browser is a configuration whose `server.http` speaks to a browser, which
// is what [cmd.Server.Http] is asked for here; no address, as no listener is
// opened.
func browser(console string) cmd.Config {
	return cmd.Config{Server: cmd.ServerConfig{
		ServerConfig: config.ServerConfig{Http: config.HttpConfig{AllowWeb: true}},
		Console:      cmd.ConsoleConfig{Dir: console},
	}}
}

// TestWithNoAssetsBlockNoFileIsKeptOrServed: `assets:` left out, which is every
// deployment of roster, keeps no store, runs no pass over files, and serves
// nothing at `/assets/` -- the wiring payday's files came with changes nothing
// until a deployment names a directory.
func TestWithNoAssetsBlockNoFileIsKeptOrServed(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	x.Nil(b.Assets, "a store with no `assets:` block")
	x.NotContains(loops(b.Spin), "roster.assets", "a pass over files nobody keeps")

	h, err := b.Http(ctx, browser(""), b.grpc(t))
	x.NoError(err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/assets/"},
		{http.MethodGet, "/assets/" + strings.Repeat("0", 64)},
	} {
		req, err := http.NewRequestWithContext(ctx, r.method, srv.URL+r.path, strings.NewReader("x"))
		x.NoError(err)
		res, err := http.DefaultClient.Do(req)
		x.NoError(err)
		res.Body.Close()
		x.Equal(http.StatusNotFound, res.StatusCode, "%s %s answered by something", r.method, r.path)
	}
}

// TestFilesKeptAreServedOnServerHttp is the other side: a store, here in
// memory as the sandbox keeps one, is a pass named as roster's loops are and a
// handler on `server.http` -- which answers an upload with no caller as a call
// with no caller is answered, through the same chain, rather than 404.
func TestFilesKeptAreServedOnServerHttp(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.AssetStores = flob.NewMemStores() })

	x.NotNil(b.Assets)
	x.Contains(loops(b.Spin), "roster.assets")

	h, err := b.Http(ctx, browser(""), b.grpc(t))
	x.NoError(err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	res, err := http.Post(srv.URL+"/assets/", "application/octet-stream", strings.NewReader("x"))
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusUnauthorized, res.StatusCode, "an upload with no caller")
}

// TestFilesWithNowhereToServeThemAreRefused: a store with no `server.http.addr`
// is refused as the server starts, since every URL a claim writes would be a
// dead link.
func TestFilesWithNowhereToServeThemAreRefused(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.AssetStores = flob.NewMemStores() })

	l, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	t.Cleanup(func() { l.Close() })

	err = b.Serve(ctx, cmd.Config{}, l)
	x.ErrorContains(err, "server.http.addr names no listener")
}

// TestFilesAreNotServedWhereThePageKeepsItsOwn: `/assets/`, the files'
// default path, is where the user console's build keeps its bundle, and the
// files would be answered in its place. Refused, naming `assets.path`.
func TestFilesAreNotServedWhereThePageKeepsItsOwn(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.AssetStores = flob.NewMemStores() })

	dir := t.TempDir()
	x.NoError(os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	x.NoError(os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html>"), 0o644))

	_, err := b.Http(ctx, browser(dir), b.grpc(t))
	x.ErrorContains(err, "assets.path")
}
