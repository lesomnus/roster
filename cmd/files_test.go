package cmd_test

import (
	"context"
	"image/color"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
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

// portrayed gives somebody a picture of `side` pixels, as an administrator
// would, and answers their row.
func (b *built) portrayed(t *testing.T, ctx context.Context, who pdid.Id, side int) *app.Holder {
	t.Helper()
	x := require.New(t)
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()

	v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	v, err = b.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
		Ref: ref, DateUpdated: v.GetDateUpdated(), Image: face(t, side, color.NRGBA{30, 90, 200, 255}),
	}.Build())
	x.NoError(err)

	return v
}

// TestWithNoAssetsBlockFilesAreKeptInThePlanesDatabase: `assets:` left out,
// which is every deployment of roster, keeps a person's picture in the
// database the plane already has, beside the row that refers to it. payday's
// own file handler is not served: nothing roster keeps is a file a caller
// uploads.
func TestWithNoAssetsBlockFilesAreKeptInThePlanesDatabase(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	x.NotNil(b.Assets, "no store with no `assets:` block")

	v := b.portrayed(t, ctx, b.ContosoUser, 300)
	_, sizes := b.pictured(t, ctx, b.ContosoUser)
	x.Equal([]int{128, 300}, sizes)
	x.NotEqual(smallFile(v).GetRef().GetDigest(), largeFile(v).GetRef().GetDigest())

	// In the database, which is where the store answered them from.
	var n int
	x.NoError(b.Db.QueryRowContext(ctx, "SELECT count(*) FROM flob_blob").Scan(&n))
	x.Equal(3, n, "the three files -- the original and two sizes -- are not in the plane's database")

	h, err := b.Http(ctx, browser(""), b.grpc(t))
	x.NoError(err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	for _, r := range []struct{ method, path string }{
		{http.MethodPost, "/assets/"},
		{http.MethodGet, "/assets/" + strings.Repeat("0", 64)},
		{http.MethodPost, "/files/"},
		{http.MethodGet, "/files/" + strings.Repeat("0", 64)},
	} {
		req, err := http.NewRequestWithContext(ctx, r.method, srv.URL+r.path, strings.NewReader("x"))
		x.NoError(err)
		res, err := http.DefaultClient.Do(req)
		x.NoError(err)
		res.Body.Close()
		x.Equal(http.StatusNotFound, res.StatusCode, "%s %s answered by something", r.method, r.path)
	}
}

// TestFilesAreKeptInADirectoryThatIsNamed: `assets.dir` is the data plane's
// files on disk instead.
func TestFilesAreKeptInADirectoryThatIsNamed(t *testing.T) {
	x := require.New(t)
	dir := t.TempDir()
	b, ctx := build(t, func(c *cmd.Config) { c.Assets.Dir = dir })

	b.portrayed(t, ctx, b.ContosoUser, 300)
	_, sizes := b.pictured(t, ctx, b.ContosoUser)
	x.Equal([]int{128, 300}, sizes)

	found := 0
	x.NoError(filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			found++
		}
		return err
	}))
	x.GreaterOrEqual(found, 3, "the three files -- the original and two sizes -- are not in the directory named")
}

// TestDatabaseWrittenIsWhatIsAlreadySo: `assets.database: true`, payday's
// name for files kept in the database, is roster's default written out: the
// files are in the plane's database as with nothing written. Written with
// `dir`, which names the other place, the start is refused as payday refuses
// it, naming both.
func TestDatabaseWrittenIsWhatIsAlreadySo(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.Assets.Database = true })

	b.portrayed(t, ctx, b.ContosoUser, 300)
	var n int
	x.NoError(b.Db.QueryRowContext(ctx, "SELECT count(*) FROM flob_blob").Scan(&n))
	x.Equal(3, n, "the three files -- the original and two sizes -- are not in the plane's database")

	drv, dsn := pdtest.DB(t)
	_, err := cmd.Build(ctx, cmd.Config{
		Db:     config.DbConfig{Driver: drv, Dsn: dsn},
		Watch:  config.WatchConfig{Broker: config.BrokerMemory},
		Assets: config.AssetsConfig{Dir: t.TempDir(), Database: true},
	})
	x.ErrorContains(err, "assets.dir and assets.database")
}

// TestEachPlaneKeepsItsOwnFiles: the control plane keeps its files in its own
// database whatever the data plane's `assets:` says, since a store two planes
// shared would be one whose files each plane's erase took for nobody's when
// none of its own rows referred to them.
func TestEachPlaneKeepsItsOwnFiles(t *testing.T) {
	x := require.New(t)
	s, _, _ := adminDeployment(t, func(c *cmd.Config) { c.Assets.Dir = t.TempDir() })

	x.NotNil(s.Assets)
	x.NotNil(s.Control.Assets)
	x.NotSame(s.Assets, s.Control.Assets)
}

// TestPortraitsAreNotServedWhereThePageKeepsItsOwn: a page's build with a
// `portraits` of its own would be answered with a picture in its place, so a
// start with one is refused, naming the setting.
func TestPortraitsAreNotServedWhereThePageKeepsItsOwn(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	dir := t.TempDir()
	x.NoError(os.MkdirAll(filepath.Join(dir, "portraits"), 0o755))
	x.NoError(os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html>"), 0o644))

	_, err := b.Http(ctx, browser(dir), b.grpc(t))
	x.ErrorContains(err, "server.console.dir")
}
