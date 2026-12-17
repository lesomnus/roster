package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"

	"github.com/lesomnus/payday/trail"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
)

// NewCmdInit is `roster init`: the person who runs this deployment, and the
// first thing they may do.
//
// It exists because there is nowhere else it could happen. A tenant is not put
// up from inside one, so the first row of a deployment cannot arrive over the
// API. What puts it there is [Server.Ungated], which is not a privilege anybody
// holds: it is a server instance this process was handed, reachable from this
// command and from nowhere a request can get to.
//
// # It is the control plane's, and it used to be both
//
// This also wrote a **customer**: a tenant, somebody in it, and the role that
// administers it, from `--tenant` and `--holder` whose defaults were `contoso`
// and `admin`. So every deployment began life with a customer nobody had asked
// for, named after an example company, in a production database -- and once a
// control plane became required, that person could not be signed in as anyway:
// a data plane holder gets no password and no key from here, and both writes
// that would give them one are served on `admin.addr`, by an operator.
//
// Making a customer is an operator's act now, and it is the same act the
// hundredth time. `mayGrant` compares methods and site rather than tenants, so
// the operator's binding -- tenant-wide, in the **control** plane -- reaches a
// tenant that did not exist a moment ago; the admin port registers all four
// writes plus the two that write a way in. `ts/console/tenants.tsx` is the
// screen, `cmd/newcustomer_test.go` is the whole sequence, and
// docs/usage/customers.md, § 'Standing a customer up', is why.
//
// `cmd.Seed` still writes one when it is asked for a tenant, because a test and the
// Wasm sandbox want a deployment with somebody in it and have no console to
// make one from.
//
// # It grants, and it used to only create
//
// This wrote a tenant and a holder, printed "sign in as @contoso/admin", and
// stopped. Permissions are deny-by-default, so what it printed was somebody who
// could call exactly one method -- `MeService.Get`, which would tell them they
// held nothing.
//
// There was no way out either. Writing the first role needs `RoleService/Add`,
// which no binding allowed, and there is no other door: `mayGrant` is waived
// only where there is no frame at all, which is `Ungated`, which is here. So a
// fresh deployment answered nothing and nothing could change that. It went
// unnoticed because this command had no test.
//
// So it binds a role, and the role is a pattern rather than a list. A list
// written here is a snapshot: the next release adds an RPC the first operator
// cannot call, and cannot grant themselves either, because granting is refused
// for anything the granter does not already hold. That is now about the
// operator alone, and it is why `allow` is still here.
//
// # It needs a control plane
//
// `control.db` is required here and nowhere else. The plane is the deployment's
// own roster -- who may call it, and who runs it -- and a deployment that
// leaves it for later serves `auth.Plain` in the meantime, where every caller
// is whoever they type. What that costs is not only the obvious: an `rt_`
// minted while nobody is checking is a row that outlives the arrangement, and
// the day a control plane is named every one of them starts working. See the
// refusal below.
//
// `cmd.Seed` is not asked this. A deployment raised by a Go call -- a test, the
// Wasm sandbox -- is exactly where `Plain` belongs, and this is the only
// command anybody types.
//
// # A key for the trail's archive
//
// An archive is kept with a key that signs its account (payday#115), and
// `serve` and the trail's commands refuse one without it. A configuration that
// names `audit.archive` and no `audit.checkpoints.key` is given a key of its
// own, written beside the archive, and told where -- for a deployment being
// tried. There is no key everybody knows to fall back on, because one would
// sign forgeries for anybody the day it reached a deployment; and a key that
// signs is never committed (`.gitignore`). A deployment's own is made apart and
// mounted as a secret: docs/operating.md, § "The audit trail".
//
// # Running it twice
//
// An error, because the deployment has its operator and this makes the first
// (`cmd.ErrOperated`). That is the right answer -- an `init` that quietly did
// nothing is one somebody runs against the wrong deployment and believes.
//
// # Running it after `serve`
//
// Not a second run. A deployment that declares resources has `serve` write
// rows on the control plane before anybody ran this -- the provisioner, and
// the role it holds -- and `deploy/` is that deployment. The operator is bound
// to the role that is there (#268). Such a file may declare tenants as well,
// so what this says last is the customers that are there, not that there are
// none.
func NewCmdInit(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "init",
		Brief: "put up the operator who runs this deployment, and what they may do",

		Flags: flg.Flags{
			&flg.String{Name: "operator", Brief: "the alias of the control plane holder who signs in to the admin console"},
			&flg.Switch{Name: "password-stdin", Brief: "read the operator's password from stdin instead of generating one"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			// Everything this says on standard error, and a password it made
			// alone on standard output: the shape every command that mints
			// answers in, so that `$(roster init)` is the password. It was
			// line four of ten, all on standard output (#284).
			say := func(format string, vs ...any) { fmt.Fprintf(cl.ErrWriter, format, vs...) }

			operator, ok := flg.Find[string](cl, "operator")
			if !ok || operator == "" {
				operator = "admin"
			}

			// A control plane, always, and the reason is not tidiness.
			//
			// A deployment that adds one **later** serves `auth.Plain` until it
			// does: every caller is whoever they type. `ApiKey.Issue`
			// works perfectly well in that state -- a name is written, a frame
			// is built, an `ApiKey` row lands on the data plane -- and nothing
			// reads it, because `auth.Bearer` is not in the chain. An expiry is
			// optional, so those rows do not go away.
			//
			// The day a control plane is named, `auth.Seq` gains
			// `keys.Store(control.Ungated, s.Ungated)` and every one of them
			// becomes a working credential at once. Nobody issued them on
			// purpose, because under `Plain` there was nobody to be. That is
			// not a migration; it is a deployment quietly acquiring
			// credentials.
			//
			// So the door is shut here rather than warned about. `cmd.Seed` is not
			// asked this -- a test and the Wasm sandbox raise a deployment by a
			// Go call, which is exactly where `Plain` belongs -- and this is
			// the only command anybody types to create one.
			if !c.Control.Serves() {
				return needsControl("init")
			}

			// The archive's key, before anything is built that reads it: this
			// run signs with the key it writes, and the next one with whatever
			// the configuration then names -- so it is said, and not kept.
			if c.Audit.Archive != "" && c.Audit.Checkpoints.Key == "" {
				path, err := keyFor(c.Audit.Archive)
				if err != nil {
					return err
				}

				c.Audit.Checkpoints.Key = path
				say("the trail's archive is signed with a key of this deployment's own, written to %s\n", path)
				say("name it as audit.checkpoints.key, or ROSTER_AUDIT_CHECKPOINTS_KEY, before serving\n\n")
			}

			// Built with nobody named, since the tables a name is looked up in
			// may not be there yet; a name given is looked up once they are,
			// below, and kept nowhere (#284). What this writes is the first
			// operator's way in, made by the deployment: a name given beside it
			// is somebody already on the control plane -- the provisioner, a
			// service -- and not who the first operator was made by.
			unnamed := *c
			unnamed.Client.As = ""
			s, err := built(ctx, unnamed)
			if err != nil {
				return err
			}
			defer s.Close()

			// A password from **stdin**, for a container that was told one.
			//
			// There is no `--password` flag and there will not be: an argument
			// is in the shell history and in the process list, which is the
			// same reason `roster key add` will not take a key. A pipe is
			// neither, and it is the shape `docker login --password-stdin` and
			// `gh auth login --with-token` already have.
			//
			// What reads the environment is the container's entrypoint, not
			// this. `ROSTER_ADMIN_PASSWORD` is a convention of the image the
			// way `POSTGRES_PASSWORD` is of that one, and a CLI that grew a
			// flag for it would be answering a question only a container asks.
			var given string
			if ok, _ := flg.Find[bool](cl, "password-stdin"); ok {
				b, err := io.ReadAll(io.LimitReader(os.Stdin, 4<<10))
				if err != nil {
					return fmt.Errorf("the password on stdin: %w", err)
				}

				given = strings.TrimRight(string(b), "\r\n")
				if given == "" {
					return errors.New("--password-stdin was given and stdin was empty")
				}
			}

			// The schema, so that a fresh database is one this can run
			// against. `cmd.Seed` used to do this and cannot any more: it is
			// called by the Wasm sandbox, and the call that migrates is the
			// call that links Atlas. See this package's doc comment.
			if err := Migrate(told(ctx, cl), s); err != nil {
				return err
			}
			if _, err := namedAt(ctx, c, s); err != nil {
				return err
			}

			v, err := cmd.Seed(ctx, s, cmd.Seeding{Operator: operator, Password: given})
			if err != nil {
				return err
			}

			say("control plane\n")
			if v.Found {
				// Somebody of that name was there before this bound them
				// anything: a service a key was minted for, or the
				// provisioner. Said, since `holder … is` reads as made now.
				say("  holder %s is %s, and was there before init: what follows is bound to them now\n", operator, v.Operator)
			} else {
				say("  holder %s is %s\n", operator, v.Operator)
			}
			say("  bound to role %q = %s -- every RPC roster serves, now and after an upgrade\n", cmd.Everyverb, cmd.EveryRosterMethod)
			// A password this made is printed, once, since here is the only
			// place it is. One that was **given** is not: `--password-stdin`
			// exists so that a secret is in no argument and no process list,
			// and this printed it back on the lines written for one it had
			// generated -- into the log of the container whose entrypoint had
			// piped it in (#275).
			if given != "" {
				say("  password  the one given on stdin\n")
				say("\nsign in to the admin console as %s, with the password you gave.\n", operator)
			} else {
				say("  password  on standard output, alone\n")
				say("\nsign in to the admin console as %s. that password is shown once and is not stored -- write it down now.\n", operator)
				cl.Printf("%s\n", v.Password)
			}

			// And the customers, as they are.
			//
			// A deployment with no customers is the correct state to be left
			// in: a tenant is a customer, and one written by `init` was a
			// customer nobody asked for. What replaces it is the admin console, where
			// the first one is made the same way the hundredth is.
			//
			// It is not the only state `init` meets. A deployment whose file
			// declares a tenant has it from `serve`'s first start, before
			// anybody ran this, and `deploy/` is that deployment: this said
			// there were none, and that the admin console makes the first, to an
			// operator who had one. So it looks, and says what is there.
			declared, made, err := customers(ctx, s)
			if err != nil {
				return err
			}
			switch n := declared + made; {
			case n == 0:
				say("\nthere are no customers yet, which is the right state to start in.\n")
				say("the admin console makes the first one -- a tenant, somebody in it, and the\n")
				say("role that lets them administer it. see docs/operating.md.\n")
			case made == 0:
				say("\n%s already, declared by the resources serve applies.\n", thereAre(n))
			case declared == 0:
				say("\n%s already, made before init.\n", thereAre(n))
			default:
				say("\n%s already: %d declared by the resources serve applies, and %d made before init.\n", thereAre(n), declared, made)
			}

			return nil
		}),
	}
}

// customers is how many tenants the data plane holds: those a file declared,
// which carry [cmd.Declared], and the rest, made before `init` ran.
func customers(ctx context.Context, s *cmd.Server) (declared, made int, err error) {
	after := ""
	for {
		vs, err := s.Ungated.Tenant().List(ctx, app.TenantListRequest_builder{
			Size:  100,
			After: after,
		}.Build())
		if err != nil {
			return 0, 0, fmt.Errorf("the customers there are: %w", err)
		}

		for _, v := range vs.GetItems() {
			if _, ok := v.GetLabels()[cmd.Declared]; ok {
				declared++
			} else {
				made++
			}
		}

		if after = vs.GetNext(); after == "" {
			return declared, made, nil
		}
	}
}

// thereAre is `there is 1 customer` or `there are n customers`.
func thereAre(n int) string {
	if n == 1 {
		return "there is 1 customer"
	}

	return fmt.Sprintf("there are %d customers", n)
}

// needsControl is the refusal of a command that would leave a deployment with
// no control plane holding a key nothing reads: `init`, which would make one
// serve `auth.Plain`, and `key add`, which would mint the key (#284).
func needsControl(what string) error {
	return fmt.Errorf(
		"control.db.driver: %s needs a control plane and this names no database for one. "+
			"a deployment that adds one later serves auth.Plain until it does -- every caller is "+
			"whoever they type, and an rt_ key minted by any of them sits inert in the data plane "+
			"until the day a control plane reads it, when all of them work at once. "+
			"name control.db, then run this again", what)
}

// keyFor writes a key for the trail's archive to sign its account with, made
// fresh, beside the archive, and answers the file it is in. A file already
// there is somebody's key, and is not written over.
func keyFor(archive string) (string, error) {
	doc, _, err := trail.GenerateKey()
	if err != nil {
		return "", err
	}

	path := filepath.Clean(archive) + "-checkpoints.pem"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("a key for the trail: %w", err)
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return "", fmt.Errorf("a key for the trail: %s is one already; name it as audit.checkpoints.key, or move it away for a new one", path)
	}
	if err != nil {
		return "", fmt.Errorf("a key for the trail: %w", err)
	}
	if _, err := f.Write(doc); err != nil {
		f.Close()

		return "", fmt.Errorf("a key for the trail: %w", err)
	}

	return path, f.Close()
}
