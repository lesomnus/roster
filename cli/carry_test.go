package cli_test

import (
	"bytes"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/carry"
	"github.com/lesomnus/roster/server/pd"
)

// oldSchema is what a deployment of the build before the pictures moved has on
// SQLite.
//
//go:embed testdata/schema-4cc8b302.sql
var oldSchema string

// renditionOf is a JPEG of `side` pixels, as the earlier build rendered one.
func renditionOf(t *testing.T, side int) []byte {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			m.Set(x, y, color.NRGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var b bytes.Buffer
	require.NoError(t, jpeg.Encode(&b, m, &jpeg.Options{Quality: 85}))

	return b.Bytes()
}

// oldPortrait is the old column's value for a picture whose largest rendition
// is `largest`, written as the earlier build's store wrote it: the canonical
// JSON of `Portrait`.
func oldPortrait(t *testing.T, largest []byte) string {
	t.Helper()
	uri := func(b []byte) string { return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b) }

	return fmt.Sprintf(`{"renditions":[{"size":32,"uri":%q},{"size":64,"uri":%q},{"size":128,"uri":%q}]}`,
		uri(renditionOf(t, 32)), uri(renditionOf(t, 64)), uri(largest))
}

// deployment is a server on `drv`/`dsn`, with nothing done to its database.
func deployment(t *testing.T, drv, dsn string) *cmd.Server {
	t.Helper()
	s, err := cmd.Build(t.Context(), cmd.Config{
		Db:    config.DbConfig{Driver: drv, Dsn: dsn},
		Watch: config.WatchConfig{Broker: config.BrokerMemory},
	})
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })

	return s
}

// oldColumn is the declared type the earlier build gave the column.
func oldColumn(s *cmd.Server) string {
	if s.Dialect == config.DialectPostgres {
		return "jsonb"
	}

	return "json"
}

// q is `query` with `?` written as the dialect binds.
func q(s *cmd.Server, query string) string {
	if s.Dialect != config.DialectPostgres {
		return query
	}
	out, n := []byte{}, 0
	for i := range len(query) {
		if query[i] == '?' {
			n++
			out = append(out, fmt.Sprintf("$%d", n)...)
			continue
		}
		out = append(out, query[i])
	}

	return string(out)
}

// stillOld is what the old column holds for `alias`, and whether it is NULL.
func stillOld(t *testing.T, s *cmd.Server, alias string) (string, bool) {
	t.Helper()
	var v sql.NullString
	require.NoError(t, s.Db.QueryRowContext(t.Context(), q(s, `SELECT portrait FROM holder WHERE alias = ?`), alias).Scan(&v))

	return v.String, v.Valid
}

// pictureOf is `who`'s picture at both sizes, as `Portrait` answers it.
func pictureOf(t *testing.T, s *cmd.Server, who []byte) ([]byte, []byte) {
	t.Helper()
	ask := func(size app.PortraitSize) []byte {
		res, err := s.Ungated.Holder().Portrait(t.Context(), app.HolderPortraitRequest_builder{
			Ref: app.HolderRef_builder{Id: who}.Build(), Size: size,
		}.Build())
		require.NoError(t, err)
		return res.GetImage()
	}

	return ask(app.PortraitSize_PORTRAIT_SIZE_SMALL), ask(app.PortraitSize_PORTRAIT_SIZE_LARGE)
}

// TestAMigrationCarriesEveryPicture: a migration (`cli.Migrate`, which
// `roster init` runs and a start with `db.migrate: true`) on a database whose
// rows keep their picture in the old column moves each into the plane's store
// -- its largest rendition, at both sizes -- and empties the column, in one
// statement a row; run again, it does nothing twice. On whichever database
// the suite runs on.
func TestAMigrationCarriesEveryPicture(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	drv, dsn := pdtest.DB(t)
	s := deployment(t, drv, dsn)

	// This build's schema, and the column the earlier one had beside it, as
	// a migration leaves an earlier database: the new columns made, the old
	// one not dropped.
	x.NoError(cli.Migrate(ctx, s))
	_, err := s.Db.ExecContext(ctx, "ALTER TABLE holder ADD COLUMN portrait "+oldColumn(s)+" NULL")
	x.NoError(err)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	people := map[string][]byte{}
	for _, alias := range []string{"alice", "bob", "carol", "dave", "erin"} {
		v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: tn.GetId()}.Build(), Alias: alias,
		}.Build())
		x.NoError(err)
		people[alias] = v.GetId()
	}
	old := func(alias, v string) {
		_, err := s.Db.ExecContext(ctx, q(s, `UPDATE holder SET portrait = ? WHERE alias = ?`), v, alias)
		x.NoError(err)
	}

	alice, erin := renditionOf(t, 128), renditionOf(t, 48)
	old("alice", oldPortrait(t, alice))
	old("bob", `{}`)                 // a picture taken away
	old("carol", `{"renditions":1}`) // not a picture
	old("erin", fmt.Sprintf(`{"renditions":[{"size":32,"uri":%q},{"size":48,"uri":%q}]}`,
		"data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(renditionOf(t, 32)),
		"data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(erin)))

	// A run stopped after it claimed alice's file and before it wrote her
	// row: the file is there and nothing refers to it.
	up, _, err := s.Assets.Upload(ctx, pdid.Id(tn.GetId()), bytes.NewReader(alice))
	x.NoError(err)
	up.SetName("portrait.jpg")
	up.SetMediaType("image/jpeg")
	_, err = s.Assets.Claim(ctx, pdid.Id(tn.GetId()), up)
	x.NoError(err)

	x.NoError(cli.Migrate(ctx, s))

	small, large := pictureOf(t, s, people["alice"])
	x.Equal(alice, small, "the 128 is not what the old column held")
	x.Equal(alice, large, "a carried picture's 512 is its 128 until they choose again")
	small, large = pictureOf(t, s, people["erin"])
	x.Equal(erin, small, "the largest rendition is not the one carried")
	x.Equal(erin, large)

	for _, alias := range []string{"alice", "bob", "erin"} {
		_, there := stillOld(t, s, alias)
		x.False(there, "%s's old column was left", alias)
	}
	v, there := stillOld(t, s, "carol")
	x.True(there, "a value that is not a picture was dropped")
	x.JSONEq(`{"renditions":1}`, v, "PostgreSQL keeps JSON in its own spelling")

	for _, alias := range []string{"bob", "carol", "dave"} {
		row, err := s.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: people[alias]}.Build()}.Build())
		x.NoError(err)
		x.False(row.GetPortraitSmall().HasRef() || row.GetPortraitLarge().HasRef(), "%s has a picture they did not have", alias)
	}

	// Run again: what was carried is not carried twice.
	did, err := carry.Portraits(ctx, s.Db, s.Dialect, s.Assets)
	x.NoError(err)
	x.Equal(carry.Carried{Left: 1}, did)
}

// TestTheTableIsNotMadeAgain: on SQLite a migration makes a table again --
// copies it into a new one and drops the old -- for some changes, and a table
// made again would have lost the old column before anything carried it. The
// two columns this build adds to `holder` are not such a change: a database of
// the earlier build, migrated, still has the picture, and the carry moves it.
func TestTheTableIsNotMadeAgain(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	drv, dsn := pdtest.DB(t)
	if drv != "sqlite3" {
		t.Skip("about SQLite's migrations; PostgreSQL alters a table in place")
	}

	db, err := sql.Open(drv, dsn)
	x.NoError(err)
	defer db.Close()
	_, err = db.ExecContext(ctx, oldSchema)
	x.NoError(err)

	tenant, who := pdid.New(pd.TenantDomain), pdid.New(pd.HolderDomain)
	now := time.Now()
	_, err = db.ExecContext(ctx, "INSERT INTO tenant (`id`, `alias`, `name`, `desc`, `date_updated`, `date_created`, `hold`) VALUES (?, 'contoso', '', '', ?, ?, '')",
		tenant.String(), now, now)
	x.NoError(err)
	picture := renditionOf(t, 128)
	_, err = db.ExecContext(ctx, "INSERT INTO holder (`id`, `alias`, `name`, `desc`, `date_updated`, `date_created`, `directory_standing`, `portrait`, `tenant_id`) VALUES (?, 'alice', '', '', ?, ?, 0, ?, ?)",
		who.String(), now, now, oldPortrait(t, picture), tenant.String())
	x.NoError(err)

	s := deployment(t, drv, dsn)
	x.NoError(cli.Migrate(ctx, s))

	small, large := pictureOf(t, s, who.Bytes())
	x.Equal(picture, small, "the picture did not survive the migration")
	x.Equal(picture, large)

	// The column is still there, emptied, so nothing was made again.
	var n int
	x.NoError(s.Db.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info('holder') WHERE name = 'portrait'`).Scan(&n))
	x.Equal(1, n)
	var v sql.NullString
	x.NoError(s.Db.QueryRowContext(ctx, `SELECT portrait FROM holder WHERE id = ?`, who.String()).Scan(&v))
	x.False(v.Valid)

	// And a server starts on it.
	x.NoError(cli.Migrate(ctx, s), "a second migration of a database with the old column")
}
