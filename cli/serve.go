package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"slices"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/xli"
	entschema "github.com/protobuf-orm/ent/dialect/sql/schema"
	"golang.org/x/sync/errgroup"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/rename"
	"github.com/lesomnus/payday/spin"
	"github.com/lesomnus/payday/valid"

	"github.com/lesomnus/roster/cmd"
	entmigrate "github.com/lesomnus/roster/internal/ent/migrate"
	"github.com/lesomnus/roster/server/carry"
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
	if err := ready(ctx, s, c.Db, "data"); err != nil {
		return err
	}
	if s.Control == nil {
		return nil
	}

	// Named, because the two databases are configured in two blocks and an
	// error saying a table is missing says nothing about which of them to go
	// and look at -- and what it logs, for the same reason.
	if err := ready(ctx, s.Control, c.Control.Db, "control"); err != nil {
		return fmt.Errorf("control: %w", err)
	}

	// And that the two are two, now that both have their tables: `cmd.Apart`.
	return cmd.Apart(ctx, s)
}

// ready is [Server.Ready] for one plane, told what that plane's `db` block
// says and which plane it is.
//
// A method on the server rather than a function taking one, because what it
// needs is the three things `Build` worked out and kept -- the connection, the
// dialect it speaks and the client -- and re-deriving any of them from the
// configuration would be a second answer to a question already answered.
func ready(ctx context.Context, s *cmd.Server, c config.DbConfig, plane string) error {
	// Every line it says names the plane, whichever command asks: the two
	// are two databases.
	ctx = onPlane(ctx, plane)
	if c.Migrate {
		return migrate(ctx, s)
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

// NewCmdServe is `<app> serve`.
//
// It is the app's own and not payday's, for the reason at the top of
// `cmd/config.go`: the body of this command is the stack, and a framework that
// supplied it would be hiding the one thing a reader of an app most needs to
// see.
func NewCmdServe(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "serve",
		Brief: "answer requests",

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			ctx, stop, err := telemetry(ctx, c, "roster")
			if err != nil {
				return err
			}
			defer stop()

			// Which process runs each loop, first: a deployment that named
			// no lease is told so before anything is opened (payday#54).
			lease, err := c.Spin.Build(ctx, c.Db)
			if err != nil {
				return err
			}

			// The documents of the apps a template installs, before anything
			// is opened: one that does not read stops the start, as the rest
			// of the file does.
			apps, err := declaredApps(*c)
			if err != nil {
				return err
			}

			s, err := cmd.Build(ctx, *c)
			if err != nil {
				return err
			}
			defer s.Close()

			// What completes a tenant given a name, before anything can
			// give one: the resources below, or a caller (`cli/complete.go`).
			completesWith(s, *c, func() (map[string]*AppDocument, error) { return apps, nil })

			if err := Ready(ctx, s, *c); err != nil {
				return err
			}

			// What a file declared, before anything is served.
			//
			// After `Ready` because it writes rows and the tables have to be
			// there; before the listener because a caller that arrived between
			// the two would see a deployment half configured. A failure here
			// stops the process rather than being logged: a declared
			// `Connection` that did not apply is a directory nobody can sign in
			// through, and coming up anyway would make that somebody's morning
			// instead of this line.
			if rs, err := cmd.ReadResources(c.Resources); err != nil {
				return err
			} else if v, err := cmd.ApplyResources(ctx, s, rs, false); err != nil {
				return err
			} else if len(rs) > 0 {
				log.From(ctx).InfoContext(ctx, "resources",
					slog.Int("added", len(v.Added)), slog.Int("changed", len(v.Changed)), slog.Int("same", len(v.Same)))
			}

			l, err := cmd.Listen(ctx, c.Server.ListenAddr())
			if err != nil {
				return err
			}

			log.From(ctx).InfoContext(ctx, "grpc", slog.String("addr", l.Addr().String()))

			// The background work and the server, together: whichever stops
			// first stops the other. A loop that keeps running under a server
			// that is going down is a process that will not exit, and a server
			// that goes on answering after its outbox drain has died is one
			// that accepts writes it will never publish.
			g, ctx := errgroup.WithContext(ctx)
			g.Go(func() error { return spin.Run(ctx, slices.Values(s.Spin), spin.WithLease(lease)) })
			g.Go(func() error { return s.Serve(ctx, *c, l) })

			// The consumers, when this deployment runs them itself rather than
			// in processes of their own. Named is a listener and empty is
			// nowhere; `cmd/consumers.go` says which a deployment should want.
			//
			// In the same errgroup as the server, which is the whole of what
			// "one process" costs and buys: whichever stops first stops the
			// others, so a front door that cannot come up is a start-up failure
			// rather than a deployment that is half there. And each that
			// answers over HTTP is counted (`Front`), so that the data plane
			// it calls is not stopped under a request it is still answering.
			if c.Account.Serves() {
				ac, keys, err := frontDoor(ctx, c, l, s)
				if err != nil {
					return err
				}

				// **No key, so it stays off and the rest serves**, for the
				// reason the Login App below gives. With none named a key is
				// made here, on the control plane, and a deployment with no
				// control plane has nowhere to make one (`frontDoor`); no start
				// will. `roster account serve` still refuses with none.
				if keys.none() {
					slog.Warn("account: no key is named -- account.deployment_key, account.tenant_keys or " + AccountKeyPrefix + "<ALIAS> -- and there is " +
						"no control plane to make one on, so the app is not serving; name a tenant key, or a control plane")
				} else {
					g.Go(s.Front(func() error { return serveAccount(ctx, ac, c.Delegation.Lives(), keys) }))
				}
			}
			if c.Ldap.Serves() {
				lc, keys, err := directory(c, l)
				if err != nil {
					return err
				}
				g.Go(func() error { return serveLdap(ctx, lc, keys) })
			}
			if c.Scim.Serves() {
				sc := scimOf(c, l)
				g.Go(s.Front(func() error { return serveScim(ctx, sc) }))
			}
			if c.Login.Serves() {
				gc, key, err := loginApp(ctx, c, l, s)
				if err != nil {
					return err
				}

				// **No key, so it stays off and the rest serves.**
				//
				// `login.deployment_key` names a file that is not there: this
				// process started before `roster login provision` wrote it,
				// which `deploy/` runs first, as an init container, so that
				// the first start serves. Refusing here would be a deployment
				// that cannot come up until something ran beside it, which is
				// what `deploy/` found on an empty cluster when the key needed
				// a tenant.
				//
				// Only the key waits: a tenant's first name nominates in the
				// write that gives it (#706), and `provision` nominates in
				// every tenant with a name where it runs after. The next start
				// reads the key. Until then this says so, once, rather than a
				// browser saying it.
				//
				// `roster login serve` still refuses: somebody typed that, and
				// a process whose only job is the Login App has nothing to do
				// without one.
				if key == "" {
					slog.Warn("login: this deployment has no Login App key yet, so the app is not serving; " +
						"`roster login provision` writes one and a restart picks it up")
				} else {
					g.Go(s.Front(func() error { return serveLogin(ctx, gc, key) }))
				}
			}

			return g.Wait()
		}),
	}
}

// Migrate brings the database s runs on into the shape this app's schema says.
//
// A function here rather than a method on `cmd.Server` because this is the call
// that links the migration engine -- ent's is Atlas, with its diff planner, its
// three dialects and the HCL parser those want -- and `cl` is what the sandbox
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
// The columns are payday's own (`pd.ColumnRenames`): none of the entities
// roster declares has one today -- it declares no past, no notifications and no
// entitlements -- and the call is here so that the day it does, the store is
// moved rather than a column added empty beside the old one, or on SQLite a
// table made again without it.
//
// The indexes are the same (`pd.IndexRenames`), and empty today too. The renames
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
// Then what the schema declares made, the tables of this plane's files, and
// what an earlier build stored that this one keeps elsewhere carried there:
// a person's picture, from `holder.portrait` -- a column this build does not
// declare -- into the store (`server/carry`). That column is nullable, so it
// is no refusal above; the migration leaves it where it is, on PostgreSQL for
// good, all NULL once carried, and on SQLite until something makes `holder`
// again, which adding the two columns that replace it does not. By then
// every picture is carried, since the carry runs on every migration and the
// column is only ever emptied in the statement that writes what replaces it.
func migrate(ctx context.Context, s *cmd.Server) error {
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

	// And what an earlier build stored that this one reads otherwise
	// (`server/carry`): a person's picture, out of a column this build no
	// longer declares and into this plane's store; the roles that showed it,
	// given the method that reads it now; and somebody an earlier build forgot
	// meanwhile, whose row still refers to files. After the schema is made,
	// because what it writes is rows of this build's shape, written and
	// recorded on the trail as any write is. Where the old column is not there
	// -- a database this build made, or one whose carry finished and dropped
	// it -- it does none of that. And at every migration, a picture whose
	// files an earlier build kept and nothing else, into the edit beside them
	// that keeps what a picture was made from, and an edit an earlier build
	// left stale beside old fields it changed, again from them
	// (`server/carry/edits.go`); which reads every row with a picture, in
	// pages, until #780's second part drops the old fields.
	did, err := carry.Carry(ctx, carry.Plane{Db: s.Db, Dialect: s.Dialect, Ent: s.Ent, Files: s.Assets, Contents: s.Contents()})
	if err != nil {
		return err
	}
	if did != (carry.Carried{}) {
		log.From(ctx).InfoContext(ctx, "migrate: what an earlier build stored is carried",
			slog.Int("pictures", did.Pictures), slog.Int("emptied", did.Emptied), slog.Int("left", did.Left),
			slog.Int("roles", did.Roles), slog.Int("forgotten", did.Forgotten), slog.Int("files", did.Files),
			slog.Bool("finished", did.Dropped), slog.Int("images", did.Images), slog.Int("recarried", did.Recarried),
			slog.Int("unmeasured", did.Unmeasured))
	}

	return nil
}

// frontDoor is `account:` with what only this process knows filled in.
//
// `roster` and `connect` default to the deployment's own listeners, because
// writing them again in the file that already says `server.addr` is one more
// place for two answers to drift. It is a default and not a shortcut: the call
// goes out on a socket, with a key, and comes back through the wall, exactly as
// it does from a process of its own.
//
// And the keys, when nothing names any: made here at start, one per tenant
// with a `Host` row, and kept in memory -- the rows `roster account provision`
// writes, without the file (`cli/provision.go`). One replica, which is the
// reading `account.seal` gives an empty value. A deployment that wrote a key
// down is left exactly as it was, and one that wrote a reference that resolves
// to nothing is refused rather than quietly given a fresh key over it.
//
// `l` rather than `c.Server.ListenAddr()` because a configuration may name port
// 0 and a listener knows what it got.
func frontDoor(ctx context.Context, c *cmd.Config, l net.Listener, s *cmd.Server) (cmd.AccountConfig, appKeys, error) {
	ac := c.Account
	if ac.Roster == "" {
		ac.Roster = l.Addr().String()
	}
	if ac.Connect == "" {
		if c.Server.Http.Addr == "" {
			return ac, appKeys{}, errors.New("account.connect: the page's calls go out over HTTP and this deployment serves none; name server.http.addr, or account.connect")
		}

		// http rather than https: this is a dial to a listener of this same
		// process, and a deployment that terminates TLS in front of itself is
		// not terminating it here.
		ac.Connect = "http://" + c.Server.Http.Addr
	}

	if err := oneWay("account", c.Account.DeploymentKey, c.Account.TenantKeys, AccountKeyPrefix, nil); err != nil {
		return ac, appKeys{}, err
	}
	if !c.Account.DeploymentKey.IsZero() {
		key, err := c.Account.DeploymentKey.Value()
		if err != nil {
			return ac, appKeys{}, fmt.Errorf("account.deployment_key: %w", err)
		}

		return ac, appKeys{key: key}, nil
	}

	keys, err := keysOf(c.Account.TenantKeys, AccountKeyPrefix, nil)
	switch {
	case err == nil:
		return ac, appKeys{keys: keys}, nil

	case errors.Is(err, errNoKeys):
		if s == nil || s.Control == nil {
			return ac, appKeys{}, nil
		}
		token, n, err := provisionAccount(ctx, s, ac.Enrol, "")
		if err != nil {
			return ac, appKeys{}, fmt.Errorf("account.deployment_key: none named, and making one here: %w", err)
		}
		slog.Warn(fmt.Sprintf("account: key made at start, fronting %d tenant(s), which is one replica; account.deployment_key names one to share", n))

		return ac, appKeys{key: token}, nil

	default:
		return ac, appKeys{}, err
	}
}

// loginApp is `login:` with the same default, for the same reason.
//
// One key to resolve and nothing to check it against, which is most of what #36
// removed: it was two maps keyed by tenant alias, half of one running and
// answering nothing, and a `minted` that dropped a tenant whose key file was not
// written yet so that a first start could come up at all. A deployment key needs
// no tenant to exist, so that whole cycle is gone.
//
// Nothing named is a key made here at start, with the nominations that go with
// it -- what `roster login provision` writes, without the file -- which is one
// replica, and needs the control plane an `rk_` lives in. A `${file:}` that is not
// there yet is still **not** a refusal, for the reason the caller gives: this is
// `roster serve`, where the Login App is one of four things in the process, and
// the one that refuses is `roster login serve`.
func loginApp(ctx context.Context, c *cmd.Config, l net.Listener, s *cmd.Server) (cmd.LoginConfig, string, error) {
	gc := c.Login
	if gc.Roster == "" {
		gc.Roster = l.Addr().String()
	}
	if gc.DeploymentKey.IsZero() {
		if s == nil || s.Control == nil {
			return gc, "", nil
		}

		token, borrower, err := provisionKey(ctx, s, loginResolvingFor(gc), "")
		if err != nil {
			return gc, "", fmt.Errorf("login.deployment_key: none named, and making one here: %w", err)
		}
		if _, err := nominate(ctx, s, loginMethodsFor(gc.Enrol), borrower); err != nil {
			return gc, "", fmt.Errorf("login.deployment_key: none named, and making one here: %w", err)
		}
		slog.Warn("login: key made at start, which is one replica; login.deployment_key names one to share")

		return gc, token, nil
	}

	key, err := gc.DeploymentKey.Value()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// `${file:}` naming a path that is not there: `roster login
			// provision` has not run before this process. No key, so the
			// caller says so and carries on.
			return gc, "", nil
		}

		return gc, "", fmt.Errorf("login.deployment_key: %w", err)
	}

	return gc, key, nil
}

// directory is `ldap:` with the same default, for the same reason.
func directory(c *cmd.Config, l net.Listener) (cmd.LdapConfig, appKeys, error) {
	lc := c.Ldap
	if lc.Roster == "" {
		lc.Roster = l.Addr().String()
	}

	if err := oneWay("ldap", c.Ldap.DeploymentKey, c.Ldap.TenantKeys, LdapKeyPrefix, nil); err != nil {
		return lc, appKeys{}, err
	}
	if !c.Ldap.DeploymentKey.IsZero() {
		key, err := c.Ldap.DeploymentKey.Value()
		if err != nil {
			return lc, appKeys{}, fmt.Errorf("ldap.deployment_key: %w", err)
		}

		return lc, appKeys{key: key}, nil
	}

	keys, err := keysOf(c.Ldap.TenantKeys, LdapKeyPrefix, nil)
	if err != nil {
		return lc, appKeys{}, err
	}

	return lc, appKeys{keys: keys}, nil
}

// onPlane is `ctx` with a logger that names `plane` on every line.
func onPlane(ctx context.Context, plane string) context.Context {
	return log.Into(ctx, log.From(ctx).With(slog.String("plane", plane)))
}
