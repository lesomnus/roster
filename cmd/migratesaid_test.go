package cmd_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
)

// TestEveryCommandThatMigratesSaysWhatItCarried: whichever command runs the
// migration -- `serve` with `db.migrate`, and the ones a pod runs before it
// in an init container -- what it carried is said on its stderr, each line
// naming the plane. `login provision` installed no logger, so where it
// migrated nothing said what was carried, nor what was left.
func TestEveryCommandThatMigratesSaysWhatItCarried(t *testing.T) {
	for name, args := range migrators(t) {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			c := seedbed(t)
			c.Db.Migrate, c.Control.Db.Migrate = true, true
			as := at(c, "admin")
			if name == "init" {
				// Its own first run, on the schema alone: it makes the
				// operator, and names nobody.
				s, err := cmd.Build(t.Context(), c)
				x.NoError(err)
				x.NoError(cli.Migrate(t.Context(), s))
				s.Close()
				as = &c
			} else {
				out, err := initRun(t, c)
				x.NoError(err, "init: %s", out)
			}

			s, err := cmd.Build(t.Context(), c)
			x.NoError(err)
			aged(t, s.Db, s.Dialect, false)
			aged(t, s.Control.Db, s.Control.Dialect, false)
			s.Close()

			_, said, err := boxRun(t, as, "", args...)
			x.NoError(err, "%s", said)
			lines := strings.Split(said, "\n")
			for _, plane := range []string{"data", "control"} {
				x.True(slices.ContainsFunc(lines, func(l string) bool {
					return strings.Contains(l, "what an earlier build stored is carried") && strings.Contains(l, "plane="+plane)
				}), "%s said nothing of the %s plane's carry:\n%s", name, plane, said)
			}
		})
	}
}
