package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/lesomnus/roster/cmd"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"

	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// newCmdMe is `roster me`: what the caller is, and what they may do
// about themselves.
//
// # It is the first of D58's list, and the one that says why there is a list
//
// `MeService` is what a **person inside a tenant** asks about their own record,
// and until now it had no command at all -- so the caller this CLI is most
// obviously for could read every entity and not the one answer that is about
// them. The admin console had it and a terminal did not, which is the shape D58 is
// about.
//
// # It is remote only, and that is not an omission
//
// Every command here is about the **caller**. `me get` answers from the frame;
// the writes name the caller's own row, by the identifier `me get` answers
// with, and call the entity's own verb -- `ApiKey.Issue`, `ApiKey.Erase`,
// `Identity.Erase` -- which is what "the app is the layer that passes only your
// reference" means at a shell (CLAUDE.md, *no self-only twin of a verb*). A
// local run has no frame, because there is no caller; it opens the database.
//
// So this reaches the connection the entity commands reach, through
// `pdcmd.MustConn`, and a deployment with no `client.addr` is told to name one
// rather than answered from the rows. `roster holder get @you/you` is the local
// question and it is a different question: it says what is written down, not
// what you may do.
func newCmdMe(c *cmd.Config, t *pdcmd.Tree) *xli.Command {
	return &xli.Command{
		Name:  "me",
		Brief: "what this credential is, and what it may do about itself",

		Commands: xli.Commands{
			newCmdMeGet(c),
			newCmdMeProfile(c, t),
			newCmdMeIssueKey(c),
			newCmdMeRevokeKey(c),
			newCmdMeUnlink(c),
			newCmdMeSignOut(c),
			newCmdMeLeave(c),
		},
	}
}

// calling is the connection, or the sentence somebody needs when there is none.
//
// `MustConn` panics where the tree was not chained, which is a wiring mistake
// and stays one. What is checked here is the other thing: a **local**
// invocation, which has a connection to an in-process server that does not
// serve this service at all. Answering "unimplemented" would be true and
// useless.
func calling(ctx context.Context, c *cmd.Config) (pdcmd.Conn, error) {
	if c.Client.Local || c.Client.Addr == "" {
		return nil, errors.New(
			"`me` is about the caller, and a local run has none: it opens the database " +
				"rather than calling a server. name client.addr, and a credential to call with")
	}

	return pdcmd.MustConn(ctx), nil
}

// myself is the caller's own reference, which is what every write below names.
//
// Read off `Me.Get` -- waived, so it needs no role -- rather than parsed from
// the credential: a key's actor is the key, and the person it hangs off is a
// fact the server has and a shell does not.
func myself(ctx context.Context, conn pdcmd.Conn) (*app.HolderRef, error) {
	v, err := app.NewMeServiceClient(conn).Get(ctx, app.MeGetRequest_builder{}.Build())
	if err != nil {
		return nil, err
	}

	return app.HolderRef_builder{Id: v.GetId()}.Build(), nil
}

func newCmdMeGet(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "get",
		Brief: "who this credential is, and what it may call",

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			conn, err := calling(ctx, c)
			if err != nil {
				return err
			}

			v, err := app.NewMeServiceClient(conn).Get(ctx, app.MeGetRequest_builder{}.Build())
			if err != nil {
				return err
			}

			k, _ := pdid.From(v.GetId())
			t, _ := pdid.From(v.GetTenant())

			cl.Printf("%s\t%s\n", "alias", v.GetAlias())
			if n := v.GetName(); n != "" {
				cl.Printf("%s\t%s\n", "name", n)
			}
			cl.Printf("%s\t%s\n", "id", k)
			cl.Printf("%s\t%s\n", "tenant", t)

			// The pattern and not what it expands to. A client that expanded it
			// would be showing the methods that exist in **this** binary, and
			// during a rolling deploy two of them would say different things
			// about one person.
			cl.Printf("%s\t%s\n", "may call", strings.Join(v.GetMethods(), ", "))

			if v.GetEverySite() {
				cl.Printf("%s\t%s\n", "sites", "every site")
			} else if n := len(v.GetSites()); n > 0 {
				cl.Printf("%s\t%d\n", "sites", n)
			}

			for _, w := range v.GetIdentities() {
				cl.Printf("%s\t%s:%s\n", "signs in with", w.GetProvider(), w.GetSubject())
			}
			for _, w := range v.GetCredentials() {
				cl.Printf("%s\t%s\n", "signs in with", w.GetKind())
			}
			for _, w := range v.GetKeys() {
				j, _ := pdid.From(w.GetId())
				// With the app it is for, `@loft`, and nothing for a key of
				// roster's (`SignInKey.app_alias`).
				of := ""
				if w.GetAppAlias() != "" {
					of = "\tapp=@" + w.GetAppAlias()
				}
				// And the app's word about it, quoted, since it is the app's
				// and may hold anything (`SignInKey.scope`); nothing for a key
				// that carries none.
				if w.GetScope() != "" {
					of += "\tscope=" + strconv.Quote(w.GetScope())
				}
				cl.Printf("%s\t%s\t%s%s\t%s\n", "key", w.GetAlias(), j, of, strings.Join(w.GetMethods(), ","))
			}

			return nil
		}),
	}
}

// newCmdMeIssueKey mints one for yourself: `ApiKey.Issue` with your own
// reference, the same verb an operator calls about somebody else. The role it
// needs is the one that names `ApiKey.Issue`, and what it may hand out is what
// you hold -- `server/core`'s rule, not this command's.
func newCmdMeIssueKey(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "issue-key",
		Brief: "mint a key that acts as you, and print it once",

		Flags: flg.Flags{
			&flg.String{Name: "name", Brief: "what to call it, unique among yours"},
			&flg.Strings{Name: "allow", Brief: "the methods it may call; repeat it, or comma separate; with --app it may be left out"},
			&flg.String{Name: "expires", Brief: "how long it lasts, e.g. 720h; empty is forever"},
			&flg.String{Name: "app", Brief: "the app it is spent at, by alias in your tenant; none is a key of roster's"},
			scopeFlag(),
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			scope, err := scopeOf(cl)
			if err != nil {
				return err
			}
			conn, err := calling(ctx, c)
			if err != nil {
				return err
			}

			name, _ := flg.Find[string](cl, "name")
			if name == "" {
				name = "default"
			}

			allow, _ := flg.Find[[]string](cl, "allow")
			methods, err := cmd.MethodsOf("--allow", allow)
			if err != nil {
				return invocation(err)
			}
			// The app it is for, where a key may allow nothing: see
			// [allowsNothing].
			of, _ := flg.Find[string](cl, "app")
			if len(methods) == 0 && of == "" {
				return invocation(errors.New(allowsNothing))
			}

			me, err := app.NewMeServiceClient(conn).Get(ctx, app.MeGetRequest_builder{}.Build())
			if err != nil {
				return err
			}

			req := app.ApiKeyIssueRequest_builder{Holder: app.HolderRef_builder{Id: me.GetId()}.Build(), Alias: name, Methods: methods, Scope: scope}
			if of != "" {
				// The app it is for, by its alias in their own tenant
				// (`ApiKey.app`): its methods are held to what they hold there.
				req.App = app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{
					Alias:  &of,
					Tenant: app.TenantRef_builder{Id: me.GetTenant()}.Build(),
				}.Build()}.Build()
			}
			expires, err := expiresOf(cl)
			if err != nil {
				return err
			}
			if expires != nil {
				req.DateExpired = expires
			}

			v, err := app.NewApiKeyServiceClient(conn).Issue(ctx, req.Build())
			if err != nil {
				return err
			}

			// To stdout and nowhere else, as `roster key add` prints one.
			fmt.Fprintf(os.Stdout, "%s\n", v.GetToken())
			if of != "" {
				// As `roster key add --app` says it: spent there, and nowhere else.
				fmt.Fprintf(os.Stderr,
					"key %q, for @%s, %s%s; it is presented there, and roster refuses it. "+
						"This is the only time it is shown.\n", name, of, ofItsMethods(len(methods)), ofItsScope(scope))

				return nil
			}
			fmt.Fprintf(os.Stderr,
				"key %q, allowing %d method(s). This is the only time it is shown.\n",
				name, len(methods))

			if w := cmd.Widest(v.GetToken(), methods); w != "" {
				fmt.Fprintf(os.Stderr, "\n%s\n", w)
			}

			return nil
		}),
	}
}

func newCmdMeRevokeKey(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "revoke-key",
		Brief: "stop one of your keys, now",

		Args: arg.Args{
			&arg.String{Name: "KEY", Brief: "the key, as `me get` prints it"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			conn, err := calling(ctx, c)
			if err != nil {
				return err
			}

			v, ok := arg.Get[string](cl, "KEY")
			if !ok || v == "" {
				return invocation(errors.New("KEY: which key"))
			}

			k, err := pdid.Parse(v)
			if err != nil {
				return invocation(fmt.Errorf("KEY: %w", err))
			}

			// `ApiKey.Erase` by identifier: the layer reads the row through the
			// wall and compares its holder with the caller, so a key that is
			// not yours -- or is somebody wider's -- is refused there.
			_, err = app.NewApiKeyServiceClient(conn).Erase(ctx,
				app.ApiKeyRef_builder{Id: k.Bytes()}.Build())

			return err
		}),
	}
}

// newCmdMeUnlink takes one back.
//
// It refuses your **only** way in, which is the one rule here that is not about
// permissions: somebody who unlinks their last provider and holds no password
// is locked out of an account nobody can let them back into.
func newCmdMeUnlink(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "unlink",
		Brief: "take back a provider account of yours",

		Args: arg.Args{
			&arg.String{Name: "IDENTITY", Brief: "the identity, as `me get` prints it"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			conn, err := calling(ctx, c)
			if err != nil {
				return err
			}

			v, ok := arg.Get[string](cl, "IDENTITY")
			if !ok || v == "" {
				return invocation(errors.New("IDENTITY: which identity"))
			}

			k, err := pdid.Parse(v)
			if err != nil {
				return invocation(fmt.Errorf("IDENTITY: %w", err))
			}

			// `IdentityService/Erase` with one of your own, as an address is
			// taken away by `EmailService/Erase`: everybody holds it over what
			// is theirs (`self-service`).
			_, err = app.NewIdentityServiceClient(conn).Erase(ctx,
				app.IdentityRef_builder{Id: k.Bytes()}.Build())

			return err
		}),
	}
}

// newCmdMeSignOut voids the sessions and delegations issued before now, and the
// terminals signed in (`ApiKey.sign_in`).
//
// Not the other keys, and that is the schema's decision rather than an omission
// here: `Holder.date_invalidated` says in as many words that it *deliberately
// does not void any other `ApiKey`*, because a key is named, listed and revoked one at a
// time and killing somebody's scripts silently under "sign out everywhere" is
// an outage with nothing anywhere saying why. `me revoke-key` is the second act
// and has the second name.
//
// So this says what it does and no more. There is no undo and no time to give,
// because the server stamps the moment.
func newCmdMeSignOut(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "sign-out-everywhere",
		Brief: "void the sessions, delegations and terminal sign-ins issued before now",

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			conn, err := calling(ctx, c)
			if err != nil {
				return err
			}

			v, err := app.NewMeServiceClient(conn).SignOutEverywhere(ctx,
				app.MeSignOutEverywhereRequest_builder{}.Build())
			if err != nil {
				return err
			}

			// Said exactly, because the difference is the one somebody would
			// otherwise find out about from a script that went on working.
			cl.Printf("sessions and delegations issued before %s are void.\n",
				v.GetDateInvalidated().AsTime().Format(time.RFC3339))
			cl.Printf("your keys are not: `me get` lists them, `me revoke-key` stops one.\n")

			return nil
		}),
	}
}

// newCmdMeLeave is `roster me leave`: delete your own account, where your
// tenant offers it.
//
// It works from a terminal for the reason it works anywhere: the person has to
// have proved who they are minutes ago, by the sign-in the credential the call
// is made with carries (`server/me.LeaveWithin`). A terminal's is a key, and a
// key handed over in a browser -- `roster sign-in --allow
// /roster.MeService/Leave` -- carries the browser's sign-in, so it works within
// minutes of that one. One that has been in a config file for a month carries
// a month, and so does any key issued from it; both are refused with *sign in
// again*. Minting the key is `ApiKeyService/Issue`, which `Leave`'s waiver does
// not cover, so somebody whose role names no `Issue` leaves from the account
// page instead (`docs/usage/ways-in.md`).
//
// `--confirm` is your alias, as it is, and is not optional: an account is not
// something to delete by running the wrong line of a script.
func newCmdMeLeave(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "leave",
		Brief: "delete your own account: erased now, and forgotten after the deployment's window",

		Flags: flg.Flags{
			&flg.String{Name: "confirm", Brief: "your alias, as it is, to say this is meant"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			conn, err := calling(ctx, c)
			if err != nil {
				return err
			}

			confirm, _ := flg.Get[string](cl, "confirm")
			if confirm == "" {
				return invocation(errors.New("--confirm: your alias, as `me get` prints it"))
			}

			v, err := app.NewMeServiceClient(conn).Leave(ctx, app.MeLeaveRequest_builder{Confirm: confirm}.Build())
			if err != nil {
				return err
			}

			var forgotten time.Time
			if f := v.GetDateForgotten(); f != nil {
				forgotten = f.AsTime()
			}
			for _, line := range leftSaying(v.GetDateErased().AsTime(), forgotten) {
				cl.Printf("%s\n", line)
			}

			return nil
		}),
	}
}

// leftSaying is what `roster me leave` prints once the account is erased:
// that it is, and what happens to it next. `forgotten` is the moment the grace
// runs out, and the zero time where the deployment names none.
//
// It printed *until <time> ... then it is forgotten*, which is the account
// page's sentence at a shell and wrong the same way (`account.leftSaying`,
// #280): the moment is when the grace runs out and the forget is the first
// pass after it, a restore works until that pass, a hold puts it off, and
// what was consented to and the two records are kept. So it says *from*, and
// what is kept, in the words whoever runs the deployment configures them by.
func leftSaying(erased, forgotten time.Time) []string {
	out := []string{fmt.Sprintf("your account is erased (%s): you cannot sign in anywhere it reached.", erased.Format(time.RFC3339))}

	if !forgotten.IsZero() {
		out = append(out, fmt.Sprintf("from %s it is forgotten, at the first pass after that (`holder.every`, a day unless the deployment says): "+
			"until that pass whoever runs this deployment can restore it, and a legal hold on your tenant puts it off for as long as it lasts.",
			forgotten.Format(time.RFC3339)))
	} else {
		out = append(out, "nothing forgets it on a clock here (`holder.forget_after` names no window): "+
			"whoever runs this deployment can restore it until they forget it, and a legal hold on your tenant puts that off for as long as it lasts.")
	}

	return append(out, "kept past that: what you consented to, for `consent.keep` (for good unless the deployment says); "+
		"and the trail and the access record, which say your identifier and nothing you were called, each for its own window.")
}
