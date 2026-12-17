package cmd_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/lesomnus/flob"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/config"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
)

// unfiled drops the tables a plane's files are kept in, leaving the plane's
// own: a database an earlier build made and nothing migrated since.
func unfiled(t *testing.T, ctx context.Context, db *sql.DB, dialect string) {
	t.Helper()
	cascade := ""
	if dialect == config.DialectPostgres {
		cascade = " CASCADE"
	}
	for _, table := range []string{"flob_ref", "flob_chunk", "flob_blob", "flob_meta"} {
		_, err := db.ExecContext(ctx, "DROP TABLE IF EXISTS "+table+cascade)
		require.NoError(t, err)
	}
}

// TestAStartThatDoesNotMigrateIsRefusedWithoutTheFilesTables: `serve`
// without `db.migrate`, on a database with roster's tables and not the ones
// its files are kept in, does not start; it names the plane and the tables,
// each plane in its turn, and the same databases start once they are
// migrated. With `assets.dir` the data plane keeps no files in its database
// and is asked after none, while the control plane still is.
func TestAStartThatDoesNotMigrateIsRefusedWithoutTheFilesTables(t *testing.T) {
	for _, plane := range []string{"data", "control"} {
		t.Run(plane, func(t *testing.T) {
			x := require.New(t)
			ctx := t.Context()
			c := seedbed(t)

			out, err := initRun(t, c)
			x.NoError(err, "init: %s", out)

			s, err := cmd.Build(ctx, c)
			x.NoError(err)
			t.Cleanup(func() { s.Close() })
			x.NoError(cli.Ready(ctx, s, c), "what init made does not start")

			p := s
			if plane == "control" {
				p = s.Control
			}
			unfiled(t, ctx, p.Db, p.Dialect)

			err = cli.Ready(ctx, s, c)
			x.ErrorIs(err, flob.ErrSqlNotInitialized)
			x.ErrorContains(err, "the "+plane+" plane's")
			x.ErrorContains(err, "flob_blob")
			x.ErrorContains(err, "flob_meta")
			if plane == "data" {
				x.NotContains(err.Error(), "control:")
			}

			x.NoError(cli.Migrate(ctx, s))
			x.NoError(cli.Ready(ctx, s, c), "the migrated databases do not start")
		})
	}

	t.Run("a directory is asked nothing", func(t *testing.T) {
		x := require.New(t)
		ctx := t.Context()
		c := seedbed(t)
		c.Assets.Dir = t.TempDir()

		out, err := initRun(t, c)
		x.NoError(err, "init: %s", out)

		s, err := cmd.Build(ctx, c)
		x.NoError(err)
		t.Cleanup(func() { s.Close() })

		// The data plane's database has no files' tables, and needs none.
		unfiled(t, ctx, s.Db, s.Dialect)
		x.NoError(cli.Ready(ctx, s, c))

		unfiled(t, ctx, s.Control.Db, s.Control.Dialect)
		err = cli.Ready(ctx, s, c)
		x.ErrorIs(err, flob.ErrSqlNotInitialized)
		x.ErrorContains(err, "control: the control plane's")
	})
}
