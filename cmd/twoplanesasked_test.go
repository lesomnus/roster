package cmd_test

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/config"

	"github.com/lesomnus/roster/cmd"
)

// aged gives a plane's database what an earlier build's has: the old column
// a picture was kept in, and no `portrait_large`.
func aged(t *testing.T, db *sql.DB, dialect string, withoutLarge bool) {
	t.Helper()
	ctx := context.Background()
	kind := "json"
	if dialect == config.DialectPostgres {
		kind = "jsonb"
	}
	_, err := db.ExecContext(ctx, "ALTER TABLE holder ADD COLUMN portrait "+kind+" NULL")
	require.NoError(t, err)
	if withoutLarge {
		_, err = db.ExecContext(ctx, "ALTER TABLE holder DROP COLUMN portrait_large")
		require.NoError(t, err)
	}
}

// migrators is every command that migrates, as `roster` is run with it: what
// each needs besides.
func migrators(t *testing.T) map[string][]string {
	return map[string][]string{
		"init":              {"init"},
		"login provision":   {"login", "provision", "--out", t.TempDir()},
		"account provision": {"account", "provision", "--out", t.TempDir()},
		"resources apply":   {"resources", "apply", "--file", declare(t, "resources:\n  - kind: Tenant\n    alias: contoso\n    name: Contoso\n")[0]},
		"control key add":   {"control", "key", "add", "--allow", "/roster.MeService/Get", "svc"},
	}
}

// TestACommandThatOpensBothPlanesAsksBothFirst: `resources apply` and
// `control key add` on the databases of an earlier build, migrating
// neither, are refused before they write anything, as a start is refused,
// naming the plane -- the data plane's, then the control plane's -- and
// never in the driver's words. `resources apply` asked the data plane alone,
// and on a deployment that migrated it made that plane's tables and then
// failed on the other's; `control key add` asked the control plane alone.
// Migrating both, both are brought to this build's shape and the command
// runs.
func TestACommandThatOpensBothPlanesAsksBothFirst(t *testing.T) {
	for _, name := range []string{"resources apply", "control key add"} {
		for _, old := range []string{"data", "control"} {
			t.Run(name+"/"+old, func(t *testing.T) {
				x := require.New(t)
				c := seedbed(t)
				c.Db.Migrate, c.Control.Db.Migrate = true, true
				out, err := initRun(t, c)
				x.NoError(err, "init: %s", out)

				s, err := cmd.Build(t.Context(), c)
				x.NoError(err)
				if old == "data" {
					aged(t, s.Db, s.Dialect, true)
				} else {
					aged(t, s.Control.Db, s.Control.Dialect, true)
				}
				s.Close()

				asked := c
				asked.Db.Migrate, asked.Control.Db.Migrate = false, false
				_, said, err := boxRun(t, at(asked, "admin"), "", migrators(t)[name]...)
				x.Error(err)
				x.Contains(err.Error(), "portrait_large", "%s", said)
				x.NotContains(err.Error(), "no such column")
				x.NotContains(err.Error(), "does not exist")
				if old == "control" {
					x.True(strings.HasPrefix(err.Error(), "control: "), "the refusal names no plane: %s", err)
				} else {
					x.False(strings.HasPrefix(err.Error(), "control: "), "%s", err)
				}

				_, said, err = boxRun(t, at(c, "admin"), "", migrators(t)[name]...)
				x.NoError(err, "%s", said)
			})
		}
	}
}
