// Package native opens and checks the databases shared by the roster
// commands and an app embedding roster in a native process. A browser
// loads the same tables from wasm/schema on each fresh database.
package native

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/lesomnus/otx/log"
	entschema "github.com/protobuf-orm/ent/dialect/sql/schema"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/rename"
	"github.com/lesomnus/payday/valid"

	"github.com/lesomnus/roster/cmd"
	entmigrate "github.com/lesomnus/roster/internal/ent/migrate"
	"github.com/lesomnus/roster/server/pd"
)

// Ready is the databases, before anything is served on them.
//
// payday owns some of this app's schema, so a field added to a holder there
// arrives in `internal/ent` the next time this app generates -- and nothing
// about that is loud. It compiles, the tests pass against a database the tests
// just created, and the first sign of trouble is a column that is not there in
// the one handler that reads it.
//
// So one of two things happens here, and which one is the operator's to say.
// `db.migrate: true` hands the serving process the right to alter tables, which
// is right for development and is a thing to decide on purpose; anything else
// and the shapes have to agree already.
//
// **Both** planes, and the second is why this is a method rather than four
// lines in `serve`. Only the data plane was ever looked at: the control plane
// -- a second roster, on its own database, holding the keys every request is
// authenticated against -- was opened and served in whatever shape it was
// found. `control.db.migrate` was listed by `roster config env`, set by
// `compose.yaml`, promised by `docs/operating.md`, and read by nothing.
//
// What it cost is an upgrade past a release that adds a control-plane table --
// `session` is one -- on a deployment whose entrypoint skips `init` because the
// marker beside its databases says it is already seeded. The data plane
// migrates, the control plane does not, and the process starts and says
// nothing: the sweep logs the missing table and carries on, and the first
// report is an operator who cannot sign in. That is the quiet failure the
// check exists to turn into a refusal at startup.
//
// Both planes generate from the same `internal/ent`, so there is one set of
// tables to check against and no second answer to keep in step.
func Ready(ctx context.Context, s *cmd.Server, c cmd.Config) error {
	if err := ReadyPlane(ctx, s, c.Db, "data"); err != nil {
		return err
	}
	if s.Control == nil {
		return nil
	}

	// Named, because the two databases are configured in two blocks and an
	// error saying a table is missing says nothing about which of them to go
	// and look at -- and what it logs, for the same reason.
	if err := ReadyPlane(ctx, s.Control, c.Control.Db, "control"); err != nil {
		return fmt.Errorf("control: %w", err)
	}

	// And that the two are two, now that both have their tables: `cmd.Apart`.
	return cmd.Apart(ctx, s)
}

// ReadyPlane is [Ready] for one plane, told what that plane's `db` block
// says and which plane it is.
func ReadyPlane(ctx context.Context, s *cmd.Server, c config.DbConfig, plane string) error {
	// Every line it says names the plane, whichever command asks: the two
	// are two databases.
	ctx = onPlane(ctx, plane)
	if c.Migrate {
		if err := migrate(ctx, s); err != nil {
			return err
		}
		if err := s.Assets.Check(ctx); err != nil {
			return fmt.Errorf("the %s plane's %w", plane, err)
		}

		return nil
	}

	// First, what the store says of itself: which app's it is, and that this
	// build's payday is one that migrated it. A database of another app's
	// answers the shape check below with every table of this one's missing.
	if err := valid.Store(ctx, s.Db, s.Dialect, pd.App); err != nil {
		return err
	}
	if err := entschema.Check(ctx, s.Db, s.Dialect, entmigrate.Tables); err != nil {
		return err
	}

	// A column the schema does not declare that takes no row without a value
	// is refused, where an invalid index below is served over: it is not a
	// cost to every write but the end of every write to its table, and a
	// server that started on it would fail in whichever handler wrote there
	// first. The check above asks only after what is missing, so it passes
	// one (payday#228).
	if err := valid.Columns(ctx, s.Db, s.Dialect, entmigrate.Tables); err != nil {
		return err
	}

	// And the tables the plane's files are kept in, where it keeps them in its
	// database (`cmd/files.go`): made by the migration and by nothing else, so
	// a start that does not migrate on a database whose migration never made
	// them -- one an earlier build made, brought up without `db.migrate` --
	// would serve, and refuse every picture as somebody chose one. Refused
	// here instead, after the plane's own shape so that its refusal comes
	// first, naming the plane: the two are two databases. A directory is asked
	// nothing (`asset.Store.Check`).
	if err := s.Assets.Check(ctx); err != nil {
		return fmt.Errorf("the %s plane's %w", plane, err)
	}

	// An index PostgreSQL left invalid is said, and served over: it is found by
	// its name, so the check above passes it. It costs every write and the
	// reads that wanted it, which is a thing to fix and not a reason to stop
	// serving -- refused here, the next restart would be an outage until
	// somebody had built it again. Migrating is what refuses it (payday#176).
	if err := valid.Indexes(ctx, s.Db, s.Dialect, entmigrate.Tables); err != nil {
		log.From(ctx).WarnContext(ctx, "db: serving over an index PostgreSQL left invalid", slog.Any("err", err))
	}

	return nil
}

// Migrate brings the database s runs on into the shape this app's schema says.
//
// A function here rather than a method on `cmd.Server` because this is the call
// that links the migration engine -- ent's is Atlas, with its diff planner, its
// three dialects and the HCL parser those want -- and `cmd` is what the sandbox
// imports. A sandbox does not migrate: there is no database there that outlives
// the page, so what it wants is `wasm/schema`, which is the same tables as a
// script.
func Migrate(ctx context.Context, s *cmd.Server) error {
	if err := migrate(onPlane(ctx, "data"), s); err != nil {
		return err
	}
	if s.Control == nil {
		return nil
	}

	// Both planes, named, because they are two databases configured in two
	// blocks and an error about a table says nothing about which of them to go
	// and look at.
	if err := migrate(onPlane(ctx, "control"), s.Control); err != nil {
		return fmt.Errorf("control: %w", err)
	}

	return nil
}

// migrate brings one plane's database into this build's shape: the tables,
// columns and indexes an earlier build made under another name moved to this
// build's first, then an index the schema declares that PostgreSQL left
// invalid refused, and a column it does not declare that takes no row without
// a value, then what the schema declares made.
//
// The tables are those of the entities the schema renamed and says it did
// (`formerly`, `pd.TableRenames`). roster has renamed none, so the list is
// empty, and the call is here so that the day it renames one, the table is
// moved with its rows rather than made again empty beside them, which is what
// a migration does with a table it does not find (lesomnus/payday#212). Before
// the other two, which look for a column and an index on a table by the name
// it has now, and find nothing on one still under its old name.
//
// Payday also lists the columns to rename (pd.ColumnRenames). Move
// those with their data before the migration can add empty columns.
//
// The indexes follow (`pd.IndexRenames`). The renames
// come first because a migration finds an index by its name, and one it does
// not find it makes again, from every row, beside the old one, which it leaves
// -- it drops no index. An index stored under the name it declares is found
// under it whatever its columns, so a reordered one is made again where it
// stands (payday#132).
//
// And the refusal before anything is made, because found by its name is also
// how an index a build `CONCURRENTLY` did not finish is taken for made. A
// deployment that built `audit_by_time` ahead of the migration declaring it,
// so the trail took writes meanwhile, and had the build cancelled, was told
// its database was in this build's shape while the index served no read
// (payday#176). The refusal says what to run to make it again.
//
// And a column the schema does not declare that is NOT NULL with no default:
// on PostgreSQL the migration drops no column, so one an earlier build declared
// stays -- and on SQLite it stays until a change to another column of its table
// makes the table again without it -- and every row written to its table after
// it would be refused (payday#228). The refusal names it and the statement that
// drops it.
//
// Then what the schema declares made, and the tables of this plane's files.
//
// All of it inside payday's `valid.Migrate`, which refuses a store of another
// app's or a newer payday's before anything is moved, and writes on the store
// which payday migrated it: what [ReadyPlane] asks of one it does not migrate.
func migrate(ctx context.Context, s *cmd.Server) error {
	return valid.Migrate(ctx, s.Db, s.Dialect, pd.App, func(ctx context.Context) error { return shape(ctx, s) })
}

// shape is what [migrate] does to the tables, in its order.
func shape(ctx context.Context, s *cmd.Server) error {
	if err := rename.Tables(ctx, s.Db, s.Dialect, pd.TableRenames); err != nil {
		return err
	}
	if err := rename.Columns(ctx, s.Db, s.Dialect, pd.ColumnRenames); err != nil {
		return err
	}
	if err := rename.Indexes(ctx, s.Db, s.Dialect, pd.IndexRenames); err != nil {
		return err
	}
	if err := valid.Indexes(ctx, s.Db, s.Dialect, entmigrate.Tables); err != nil {
		return err
	}
	if err := valid.Columns(ctx, s.Db, s.Dialect, entmigrate.Tables); err != nil {
		return err
	}
	if err := entmigrate.NewSchema(s.Drv).Create(ctx); err != nil {
		return err
	}

	// The tables this plane's files are kept in, where they are kept in its
	// database: made where its own are, and nowhere else (`cmd/files.go`).
	if err := s.MakeFileTables(ctx); err != nil {
		return err
	}

	return nil
}

// onPlane is `ctx` with a logger that names `plane` on every line.
func onPlane(ctx context.Context, plane string) context.Context {
	return log.Into(ctx, log.From(ctx).With(slog.String("plane", plane)))
}
