package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"github.com/lesomnus/z"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/provision"
	"github.com/lesomnus/roster/rstr"
)

// NewCmdApp is a roster-hosted app, put into a tenant and taken out of one.
//
// # What installing is
//
// An app a roster operator runs for many tenants holds one deployment key and
// acts in each tenant as a holder of that tenant's own, nominated for the key
// (`proto/app/nomination.proto`, `docs/apps.md`). So putting it into a tenant
// is four rows there -- the holder, a role of roster's naming what the app asks
// of roster, the binding, the nomination -- and the app's first grant at
// itself: a role of the app's naming what it serves (`Role.app`), and roster's
// verbs for the app (`Binding.app`), each held by the app and by the people who
// are to administer it there.
//
// # Why it is a roster operator's, and a command rather than an RPC
//
// The last of those is the reason. What somebody holds is held at an app, and
// nobody hands out what they do not hold there -- so nobody inside a tenant
// holds anything at an app that has just arrived, and nobody could give the
// app, or themselves, the first of it. Somebody outside the wall has to start
// it, and that is a roster operator. What the app serves is the app's to know
// rather than roster's, and who administers it there is the tenant's.
//
// So this is the deployment's own work, through the unwalled server, as `roster
// login provision` and `roster tenant add` are. A tenant administrator does not
// need a verb of their own for what follows: every row it writes is an ordinary
// one, and changing the bindings or ending the nomination afterwards is theirs,
// through the same RPCs and under the same rules as anything else they manage.
func NewCmdApp(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "app",
		Brief: "a roster-hosted app: put it into a tenant, or take it out",

		Commands: xli.Commands{
			newCmdAppInstall(c),
			newCmdAppUninstall(c),
		},

		Handler: xli.RequireSubcommand(),
	}
}

// newCmdAppInstall writes what an app needs to act in one tenant, **once**.
//
// # Written once, and then the tenant's
//
// Every row is made if it is missing and left as it is if it is there. That is
// the difference from `roster login provision`, which rewrites the Login App's
// role to the release's list on every start because the Login App is roster's
// own. An app's holder in a tenant is that tenant's: an administrator who
// narrows its role or points the nomination at another holder has decided
// something, and running this again -- for another tenant, or by a runbook that
// runs it every time -- does not undo it. What it does put back is a row that
// is gone, a nomination or a binding: that is how an operator puts an app back
// after a tenant ended it, which the tenant usually cannot do itself.
//
// # Or from the app's document, release by release
//
// `--file` is the app's document ([AppDocument]) in place of `--allow` and
// `--serves` -- a path, or `-` for standard input, which a roster in a
// container is handed through `docker compose exec -T` or `kubectl exec -i`
// -- and it is the one way a role is ever widened by this command:
// the tenant records the last release of the document applied, and a second
// run gives each role what the releases after that one added, and nothing
// else (`internal/provision/appreleases.go`). The flags' way records nothing, and is as it was.
func newCmdAppInstall(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "install",
		Brief: "make an app's holder, roles and nomination in a tenant, and name who administers it there",

		Args: arg.Args{
			&arg.String{Name: "APP", Optional: true, Brief: "the app, as the control-plane holder its deployment key hangs off; made if new. With --file, the document's name, and left out"},
		},

		Flags: flg.Flags{
			&flg.String{Name: "tenant", Brief: "the tenant, by alias"},
			&flg.Strings{Name: "allow", Brief: "what the app may do there, as methods of roster's; repeat it, or comma separate"},
			&flg.Strings{Name: "serves", Brief: "the app's own methods, as patterns: a role of the app's, held by it and by whoever --administer names"},
			&flg.Strings{Name: "administer", Brief: "people of the tenant, by alias, who administer the app: what --serves names, and roster's verbs for the app; repeat it, or comma separate"},
			&flg.Switch{Name: "adopt", Brief: "use a holder of the app's name that already holds roles, keys or a way to sign in, with all of it"},
			&flg.String{Name: "file", Brief: "the app's document -- kind: App, its name, and what each release added -- in place of --allow and --serves; - is standard input"},
			&flg.Int{Name: "from", Brief: "with --file, for a tenant the app was installed in before a release was recorded: the release it has had"},
			&flg.Switch{Name: "dry-run", Brief: "with --file, say everything it would write, and write nothing"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			in := AppInstall{}
			in.Name, _ = arg.Get[string](cl, "APP")
			in.Tenant, _ = flg.Find[string](cl, "tenant")
			in.Allow, _ = flg.Find[[]string](cl, "allow")
			in.Serves, _ = flg.Find[[]string](cl, "serves")
			in.Administer, _ = flg.Find[[]string](cl, "administer")
			in.Adopt, _ = flg.Find[bool](cl, "adopt")
			in.From, _ = flg.Find[int](cl, "from")
			in.DryRun, _ = flg.Find[bool](cl, "dry-run")
			if p, _ := flg.Find[string](cl, "file"); p != "" {
				// Read whole, and refused with the file, the line and the
				// column, before anything is opened.
				d, err := readFileFlag(cl, p)
				if err != nil {
					return invocation(err)
				}
				in.Document = d
			} else if in.Name == "" {
				return invocation(errors.New("APP: which app to install, as the control-plane holder its deployment key hangs off"))
			}
			if err := provision.Validate(in); err != nil {
				return err
			}

			s, err := Controlled(ctx, c)
			if err != nil {
				return err
			}
			defer s.Close()

			got, err := InstallApp(ctx, s, in)
			if err != nil {
				return err
			}

			for _, line := range got {
				fmt.Fprintln(os.Stderr, "roster: "+line)
			}
			if in.DryRun {
				fmt.Fprintln(os.Stderr, "roster: a dry run: nothing above was written.")
			}

			return nil
		}),
	}
}

// documentMost is the most of standard input `--file -` reads.
const documentMost = 1 << 20

// readFileFlag is `--file`'s document: the file at `p`, or standard input
// where `p` is `-` (#791), each refused as `--file: stdin:LINE:COLUMN: ...`
// where a file's refusal names its path. Nothing after this reads standard
// input, so what is read is not handed back to the command's reader as
// `tenantNamed` hands it back for the handler after it.
//
// More than [documentMost] is refused, not cut: YAML cut at a line can read
// as a shorter document -- fewer releases, a role with fewer methods -- and
// an install of part of a document records a release the tenant did not have.
// One byte past the bound is read to know.
func readFileFlag(cl *xli.Command, p string) (*AppDocument, error) {
	if p != "-" {
		return ReadAppDocument(p)
	}

	b, err := io.ReadAll(io.LimitReader(cl, documentMost+1))
	if err != nil {
		return nil, fmt.Errorf("--file: stdin: %w", err)
	}
	if len(b) > documentMost {
		return nil, errors.New("--file: stdin: more than 1 MiB, and an app's document is read whole or not at all")
	}

	return provision.ParseAppDocument("--file", "stdin", b)
}

// AppInstall describes what to install, by the command's argument and flag names.
type AppInstall = provision.AppInstall

// AppDocument is what the app ships, release by release.
type AppDocument = provision.AppDocument

// AppRelease describes what one release adds.
type AppRelease = provision.AppRelease

// ReadAppDocument reads and validates the app's file as `--file` does.
func ReadAppDocument(path string) (*AppDocument, error) {
	return provision.ReadAppDocument("--file", path)
}

// ParseAppDocument validates the same document in memory. It uses name in
// diagnostics in place of a file path.
func ParseAppDocument(name string, b []byte) (*AppDocument, error) {
	return provision.ParseAppDocument("", name, b)
}

// InstallApp installs or updates the app using the same rules as an embedded deployment.
func InstallApp(ctx context.Context, s *cmd.Server, in AppInstall) ([]string, error) {
	return provision.InstallApp(ctx, s, in)
}

// AppRole names the role that allows the app's calls to roster.
func AppRole(app string) string { return provision.AppRole(app) }

// EveryRole names the role for everything the app serves.
func EveryRole(app string) string { return provision.EveryRole(app) }

// newCmdAppUninstall ends an app's nomination in a tenant, which is the whole of
// taking it out: its narrowed key is answered as nobody there from the next
// request. A key of the app's that lists methods of its own is the
// deployment's in every tenant, asks no nomination, and is ended by name.
//
// The holder, its roles and their bindings stay -- the role of roster's, the
// app's own and whoever it was bound to, and roster's verbs for the app. The trail names the holder, so it
// stays as every holder does, and a role the tenant may have shaped is theirs to
// erase. The holder keeps `roster.app`: it is still an app's, and no person a
// directory should list. A tenant administrator ends the same nomination themselves with
// `Nomination.Erase`, and needs nothing from a roster operator to do it.
func newCmdAppUninstall(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "uninstall",
		Brief: "end an app's nomination in a tenant; its narrowed key is refused there from then on",

		Args: arg.Args{
			&arg.String{Name: "APP", Brief: "the app, as the control-plane holder its deployment key hangs off"},
		},

		Flags: flg.Flags{
			&flg.String{Name: "tenant", Brief: "the tenant, by alias"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			name, _ := arg.Get[string](cl, "APP")
			tenant, _ := flg.Find[string](cl, "tenant")
			if tenant == "" {
				return invocation(errors.New("--tenant: which tenant to take it out of"))
			}

			s, err := Controlled(ctx, c)
			if err != nil {
				return err
			}
			defer s.Close()

			// Both looked up and neither made: a mistyped tenant was "not
			// nominated; nothing to do", and a mistyped app was a new
			// control-plane holder written by a command taking one away.
			tn, err := s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
				Ref:    rstr.TenantRef_builder{Alias: z.Ptr(tenant)}.Build(),
				Select: rstr.TenantSelect_builder{}.Build(),
			}.Build())
			if err != nil {
				return fmt.Errorf("--tenant %s: %w", tenant, err)
			}
			borrower, err := cmd.ControlHolder(ctx, s.Control, name)
			if err != nil {
				return err
			}
			n, err := provision.NominationOf(ctx, s, rstr.TenantRef_builder{Id: tn.GetId()}.Build(), borrower)
			if status.Code(err) == codes.NotFound {
				fmt.Fprintf(os.Stderr, "roster: %s is not nominated in %s; nothing to do.\n", name, tenant)

				return nil
			}
			if err != nil {
				return err
			}

			if _, err := s.Ungated.Nomination().Erase(ctx, rstr.NominationRef_builder{Id: n.GetId()}.Build()); err != nil {
				return err
			}
			// Said of what a nomination is: who a key is answered as when a
			// request names the tenant. A key of this app's that lists methods
			// of its own never asked one, and is answered as itself in every
			// tenant as before -- the line said *refused* of that key too.
			fmt.Fprintf(os.Stderr, "roster: %s's key is answered as nobody in %s from now on: a request that names %s with it is refused. "+
				"A key of %s's that allows methods of its own was never narrowed, and this does not change it.\n",
				name, tenant, tenant, name)

			return nil
		}),
	}
}
