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
	"golang.org/x/sync/errgroup"

	"github.com/lesomnus/payday/spin"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/native"
)

// Ready checks or migrates the deployment's databases before serving.
func Ready(ctx context.Context, s *cmd.Server, c cmd.Config) error {
	return native.Ready(ctx, s, c)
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

			// With no control plane there is nothing to check a caller against.
			s.Believe()

			// What completes a tenant given a name, before anything can
			// give one: the resources below, or a caller (`cli/complete.go`).
			if err := completesWith(s, *c, func() (map[string]*AppDocument, error) { return apps, nil }); err != nil {
				return err
			}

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

			// Reconcile after declarations and before serving. Ready is also
			// used by read-only plans, which must never create a provider.
			if err := s.EnsureSCIMProviders(ctx); err != nil {
				return err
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
			if c.Door.Serves() {
				dc, err := c.ServedDoor()
				if err != nil {
					return err
				}
				g.Go(s.Front(func() error { return serveDoor(ctx, dc) }))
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

// Migrate brings each plane's database into this build's shape.
func Migrate(ctx context.Context, s *cmd.Server) error {
	return native.Migrate(ctx, s)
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

		door, err := loginDoor(gc)
		if err != nil {
			return gc, "", err
		}
		if err := checkAdmissionRows(ctx, s, gc.Admission, toLog); err != nil {
			return gc, "", err
		}
		token, borrower, err := provisionKey(ctx, s, loginResolvingFor(gc), "")
		if err != nil {
			return gc, "", fmt.Errorf("login.deployment_key: none named, and making one here: %w", err)
		}
		if _, err := nominate(ctx, s, door, borrower); err != nil {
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
