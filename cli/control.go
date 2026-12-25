package cli

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// NewCmdControl is `roster control`: the commands that write to the control
// plane, which is a database of its own (`control.db`) holding this
// deployment's own holders: its operators, and whatever calls in.
//
// # A subcommand, not a flag
//
// It was two flags, spelled two ways: `roster key add --service NAME` and
// `roster vouch reset|set|unlock --control`. Each turned a command about a
// customer into one writing to a different database, and each could be left
// off. `--service` was the worse of the two, because *service* is a word a
// customer uses too: to somebody running a tenant, `key add --service ci-bot`
// reads as a key for their own machine, and what it did was make a caller of
// the whole deployment -- a holder in the control plane with an `rk_` walled by
// no tenant. The path now says which database before anything else does.
//
// What stays outside is what answers across both: `roster key list` and
// `roster key revoke`, because an identifier does not say which plane it is on
// and an operator stopping a leaked key should not have to know; and `init`,
// `serve` and the migration, which are about both.
//
// # Local only
//
// Every command here opens `control.db` directly, whatever `client.addr` says.
// `client.addr` names the data plane's port, and a command reaching the control
// plane's over the wire would need a deployment key to present -- a second
// credential in the file, for the one plane whose whole point is holding them.
// `roster issue` is the wire form, for the two mints that have one.
func NewCmdControl(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "control",
		Brief: "the control plane: this deployment's own holders and their keys",

		Commands: append(xli.Commands{
			newCmdControlKey(c),
			newCmdControlVouch(c),
		}, newCmdControlEntities(c)...),

		Handler: xli.RequireSubcommand(),
	}
}

func newCmdControlKey(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "key",
		Brief: "mint a key for one of this deployment's own holders",

		Commands: xli.Commands{
			newCmdControlKeyAdd(c),
		},

		Handler: xli.RequireSubcommand(),
	}
}

// newCmdControlKeyAdd mints an `rk_` for one of this deployment's own callers
// -- the Login App, a product backend, a job reading the trail -- and prints it
// once.
//
// # Naming a holder makes it
//
// Unlike one of a customer's, which `roster key add` only looks up. A caller of
// this deployment's own is not a row somebody sets up on purpose beforehand:
// this is the moment it becomes one, and the control plane has one tenant so
// the name is the whole of who. [cmd.HolderNamed] is that decision.
func newCmdControlKeyAdd(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "add",
		Brief: "mint a key for a holder of this deployment, made if new, and print it once",

		Args: arg.Args{
			&arg.String{Name: "HOLDER", Brief: "which holder, by alias; made if there is none"},
		},

		Flags: append(mintFlags(), narrowedFlag()),

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			alias, _ := arg.Get[string](cl, "HOLDER")

			m, err := mintingOf(cl, true)
			if err != nil {
				return err
			}

			token, k, err := ControlKey(told(ctx, cl), c, alias, m.name, m.methods, m.expires)
			if err != nil {
				return err
			}
			m.said(token, k, keys.PrefixDeployment, "@"+alias)

			return nil
		}),
	}
}

// ControlKey is `roster control key add` without the process
// ([newCmdControlKeyAdd]): a key for HOLDER on the control plane, the holder
// made if new, answered with its identifier rather than printed. The command
// calls it and prints what it answers; so may a program that stands a
// deployment up and wants the token, as `rostertest` does for a test.
//
// `name` is `--name`, `default` where it is empty. `methods` is `--allow`, and
// none is a narrowed key, as `--narrowed` asks ([narrowedFlag]): what refuses
// a forgotten `--allow` is the command's reading of its flags, and a program
// says which it means by what it hands. `expires` is `--expires`, unset for a
// key that does not stop. Who runs it is `c.Client.As`, as `--as` names it
// for the command.
//
// It is the one road to a narrowed key that answers it: `ApiKey.Issue`, the
// other road that does, refuses a key with no methods.
func ControlKey(ctx context.Context, c *cmd.Config, holder, name string, methods []string, expires *timestamppb.Timestamp) (string, pdid.Id, error) {
	if name == "" {
		name = "default"
	}
	m := minting{name: name, methods: methods, expires: expires}

	// Somebody's way in, written: named, as `key add` is (#284).
	if err := saidWho(c); err != nil {
		return "", pdid.Nil, err
	}

	s, err := unnamed(ctx, *c)
	if err != nil {
		return "", pdid.Nil, err
	}
	defer s.Close()
	if s.Control == nil {
		return "", pdid.Nil, errors.New("this deployment has no control plane; see `control` in the configuration")
	}

	// The control database may be a build behind, with tables this one
	// has and it has not; it is no longer new here, since this names
	// who runs it and nobody is named before `init` (#284). Its
	// tables are made where `control.db.migrate`
	// says this process may alter them, and otherwise a database
	// without them is refused, as `login provision` asks: this
	// migrated whatever the switch said (#284).
	//
	// Both planes, as a start asks them, since this opened both: the
	// control plane alone was, and on the databases of an earlier
	// build the data plane answered the driver's words.
	//
	// Except a control plane with no tables at all: nobody can be
	// named there before `roster init`, so it is refused as naming
	// refuses it, before anything is made (#284).
	if err := namedTooEarly(ctx, c, s); err != nil {
		return "", pdid.Nil, err
	}
	if err := Ready(ctx, s, *c); err != nil {
		return "", pdid.Nil, err
	}

	by, err := namedAt(ctx, c, s)
	if err != nil {
		return "", pdid.Nil, err
	}

	// Made where it is new, which is a holder of the control plane
	// written: a call at the shell of its own, as `roster --as …
	// control holder add` is.
	var who pdid.Id
	if err := keptBy(ctx, s.Control, by, app.HolderService_Add_FullMethodName, func(ctx context.Context) error {
		var err error
		who, err = cmd.HolderNamed(ctx, s.Control, holder)

		return err
	}); err != nil {
		return "", pdid.Nil, err
	}

	return m.minted(ctx, s.Control, by, who, keys.PrefixDeployment, "@"+holder)
}

// narrowedFlag is how a deployment key with no methods of its own is asked for.
//
// # What such a key is
//
// A deployment key's `methods` are what it may do **unnarrowed** -- across every
// tenant, as itself. A request carrying `roster-at` is answered instead as the
// holder a tenant nominated for it, with that holder's bindings, and the key's
// own list is not consulted (`server/keys/at.go`). So the list is the width of
// the calls an app makes before it knows the tenant: two for the Login App, and
// none at all for a product that always knows which tenant a request is about.
//
// That product could not be minted a key. `--allow` refuses empty, because an
// empty list on any other key is one that silently opens nothing -- and on this
// one it is exactly the intent: every call must name a tenant, and a call that
// forgets to is refused rather than answered across all of them. Saying
// `--narrowed` is what tells the two apart, so a forgotten `--allow` is still
// the refusal it was.
//
// Only here, and not on `roster key add`: a customer's `rt_` resolves to a
// holder in one tenant already and is never narrowed, so an empty one would be
// the key that does nothing. #74.
func narrowedFlag() flg.Flag {
	return &flg.Switch{Name: "narrowed", Brief: "a key that allows nothing until a request names a tenant with roster-at; --allow may then be empty"}
}

// newCmdControlVouch is `roster vouch`'s three local commands, on the control
// plane: an operator's password, reset or set, and their account unlocked.
//
// `reset @admin` here is how a deployment of one operator who lost their
// password gets back in (#16); `whom` says why it looks the person up rather
// than letting `Credential.Issue` make one.
//
// And two that are only here: an operator's second factor, enrolled and
// proved. A customer's person does both at their account page or with a key;
// whoever runs a deployment has neither, and a shell on the box is where they
// are managed.
func newCmdControlVouch(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "vouch",
		Brief: "an operator's way in: reset it, set it, unlock it, and a second factor beside it",

		Commands: xli.Commands{
			newCmdVouchReset(c, true),
			newCmdVouchSet(c, true),
			newCmdVouchUnlock(c, true),
			newCmdOperatorEnrol(c),
			newCmdOperatorProve(c),
		},

		Handler: xli.RequireSubcommand(),
	}
}

// newCmdControlEntities is the entity tree on the control plane: `holder ls`
// for who is registered there, `api-key ls` for what they hold,
// `holder disable` for stopping one.
//
// There was no way to see any of it from a shell. The admin console was the only
// view of the control plane's rows, which made a deployment run from a
// terminal one whose operators nobody could list.
//
// # Without `tenant add`
//
// The control plane has **one** tenant, and that is load-bearing:
// [cmd.HolderNamed] takes the first tenant it lists, and `Credential.Issue`
// names an operator by alias alone because an alias names one person only
// where there is one tenant. A second tenant would make both answer about
// whichever row a query happened to return first -- so the command that could
// make one is not here. The tenant itself is made by whatever writes first.
//
// # Nor `tenant erase`, `close` or `restore`
//
// No tenant is erased (`core.NotErased`), and this one is the deployment
// itself: it is not closed either, so there is nothing to say a command there
// would mean instead, as the data plane's says (`newCmdTenantNotErased`).
func newCmdControlEntities(c *cmd.Config) xli.Commands {
	t, err := pdcmd.NewIn(controlConnector{c}, "roster")
	if err != nil {
		// It refuses options, and none is given.
		panic(err)
	}
	overlays(t)
	handsOverSaid(t)
	nowhere(t)

	// `tenant close` and `tenant restore` too, which the overlays mount on
	// both trees: the control plane's one tenant is this deployment, and
	// closing it would leave nobody to restore it, so the server refuses the
	// first and has nothing to undo for the second (#284). And `tenant
	// provision`, dropped with `tenant add`: a tenant is made from a template
	// on the data plane, and the server refuses it here as it refuses a close;
	// and `tenant install`, for the same reason: an app is installed in a
	// tenant of the data plane.
	//
	// And five more the overlays mount: `consent agree`, `withdraw`,
	// `settled`, `email claim` and `confirm` ask who is calling and refuse a
	// call made as nobody, which every call at the box is. On the data
	// plane's tree they go over the wire; this tree is local and nothing
	// else, so here they could only refuse (#286).
	//
	// And `holder invite`: nothing redeems an invitation of an operator's.
	// An operator signs in at the admin console with a password, and no front
	// door spends a link for the control plane's tenant, so the link would be
	// a way in nobody could open.
	for _, path := range []string{
		"tenant/add", "tenant/close", "tenant/restore", "tenant/provision", "tenant/install",
		"consent/agree", "consent/withdraw", "consent/settled", "email/claim", "email/confirm",
		"holder/invite",
	} {
		if err := t.Drop(path); err != nil {
			// A path the schema no longer has, which is a mistake in this file
			// rather than something a deployment can cause.
			panic(err)
		}
	}

	erase := t.Command("holder/erase")
	if erase == nil {
		panic("cli: the control plane has no `holder erase` to say anything before")
	}
	erase.Handler = xli.Chain(xli.OnRun(notBroughtBack), erase.Handler)

	return t.Commands()
}

// notBroughtBack is what `roster control holder erase` says before it erases
// somebody of the control plane: that here an erase is where it ends.
//
// # Nobody of the control plane is forgotten, restored or held
//
// `roster restore`, `forget` and `hold` open the customers' database and no
// other, and the control plane is built with no forget window (`cmd.Build`).
// So an erase of a customer's person is undone by a restore and ended by a
// forget, and an erase of an operator is neither: `restore` answers that
// nobody is called that, and their alias, their name, their verifier and
// their second factor stay in `control.db` for good. Nothing said so, and the
// command read as its namesake one database over does (#280).
//
// Commands for the control plane add to the command line and can come later.
// This is the sentence, where it is of use: before the erase is made, on
// standard error, with what stops somebody who may come back. No flag asks
// for it and none is needed to go on -- an operator leaving is still erased
// with this, since `disable` is undone by anybody who may enable.
func notBroughtBack(ctx context.Context, _ *xli.Command, next xli.Next) error {
	fmt.Fprintln(os.Stderr, "roster: somebody of the control plane who is erased is not brought back: `roster restore`, `forget` and `hold` "+
		"read the customers' database and not this one. What was theirs stays in control.db for good -- their alias, name, verifier and second factor -- "+
		"and no command destroys it. For somebody who may come back, `roster control holder disable` is the one that is undone.")

	return next(ctx)
}

// controlConnector is the control plane's `Ungated`, on a pipe with no address
// -- [local], one database over, and recorded the same way: what it shows or
// writes of the deployment's own holders is on the control plane's access
// record, naming the operator `--as` names (#221).
type controlConnector struct{ c *cmd.Config }

func (v controlConnector) Connect(ctx context.Context) (pdcmd.Conn, func(), error) {
	if err := saidWho(v.c); err != nil {
		return nil, nil, err
	}

	// Said out loud, for [local]'s reason.
	fmt.Fprintln(os.Stderr, "roster: reading this deployment's control database directly")

	s, err := Controlled(ctx, v.c)
	if err != nil {
		return nil, nil, err
	}

	by, err := atTheBox(ctx, v.c, s)
	if err != nil {
		s.Close()
		return nil, nil, err
	}

	return piped(s, s.Control, by)
}

// Controlled is the deployment as a command at its box opens it to write to
// both planes ([built]: every write queued for the process that serves, made at
// the box, and a name `--as` gives looked up), refused if it has no control
// plane to write to. Exported for `rostertest`, which installs an app's
// document through it as `roster app install --file` does, so that what a
// test's install writes is what an operator's writes.
func Controlled(ctx context.Context, c *cmd.Config) (*cmd.Server, error) {
	s, err := built(ctx, *c)
	if err != nil {
		return nil, err
	}
	if s.Control == nil {
		s.Close()
		return nil, errors.New("this deployment has no control plane; see `control` in the configuration")
	}

	return s, nil
}
