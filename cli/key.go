package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/lesomnus/roster/cmd"
	"os"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// NewCmdKey is `roster key`: a customer's keys, and every key's listing and
// revocation.
//
// It is a command rather than an RPC because of what the first of those writes
// to. A key is minted before there is anything to mint it with -- and
// `ApiKey.Add`, which takes a caller-chosen verifier, is shut a method at a time
// for the reason every verifier is -- so the only way in is a server instance
// this process holds, and the only thing holding one is this.
//
// (`ApiKey.Issue` mints one over the wire for a console and is what a
// customer's person reaches; neither is what a shell has before the first key
// exists.)
//
// # `add` is one plane, `list` and `revoke` are both
//
// `add` writes, and a write is on one database: this one is the data plane's,
// and the control plane's is `roster control key add`. `list` and `revoke`
// stay here and answer across both, because an operator stopping a leaked key
// holds its identifier and nothing else -- and nothing in an identifier says
// which plane it is on.
//
// # A customer's, which it once refused to mint
//
// `--tenant` and `--holder` mint an `rt_` for one of a customer's people. This
// said, in as many words, that *a key for somebody inside a tenant is not
// something a shell on the box should be handing out* -- and the admin console was
// the answer.
//
// The premise went away. `roster init` seeds no customer (D56), so the first
// one is created by somebody, and everything that creates it is already here:
// `roster tenant add`, `holder add`, `role add`, `binding add`, all local, all
// through `Ungated`, with no rules at all. A shell that has just bound
// `/roster.*/*` to a person and cannot then mint them a key is not a boundary,
// it is a missing step -- and what it made necessary was a browser, for a
// deployment somebody is running from a terminal.
//
// The boundary is who holds the configuration file and the database, which is
// what `docs/usage/cli.md` says about the local CLI everywhere else.
func NewCmdKey(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "key",
		Brief: "a customer's keys to mint, and any key to list or revoke",

		Commands: xli.Commands{
			newCmdKeyAdd(c),
			newCmdKeyList(c),
			newCmdKeyRevoke(c),
		},

		Handler: xli.RequireSubcommand(),
	}
}

// newCmdKeyAdd mints one for a customer's person, and prints it once.
//
// Once because what is stored is a hash. This deployment cannot tell anybody
// what their key was any more than it can tell them their password, and a
// command that could print it again would be one that had kept it.
//
// The data plane's alone. A key for this deployment's own services is `roster
// control key add`: it was `--service` here, a flag that turned this command
// into one writing to a different database -- and "service" read, to somebody
// running a tenant, as *my tenant's machine*, which is this command and not
// that one. See `control.go`.
func newCmdKeyAdd(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "add",
		Brief: "mint a key for one of a customer's people, and print it once",

		Flags: append(flg.Flags{
			&flg.String{Name: "tenant", Brief: "the customer, by alias or identifier"},
			&flg.String{Name: "holder", Brief: "whose key this is, inside --tenant"},
			&flg.String{Name: "app", Brief: "the app it is spent at, by alias inside --tenant, for which --allow may be left out; none is a key of roster's"},
			scopeFlag(),
		}, mintFlags()...),

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			tenant, _ := flg.Find[string](cl, "tenant")
			holder, _ := flg.Find[string](cl, "holder")

			switch {
			case tenant == "" && holder == "":
				return invocation(errors.New(
					"--tenant and --holder: whose key this is; " +
						"a key for one of this deployment's own services is `roster control key add`"))
			case tenant == "":
				return invocation(fmt.Errorf("--tenant: which customer's %q, since an alias names one per tenant", holder))
			case holder == "":
				return invocation(fmt.Errorf("--holder: whose key this is, inside %q", tenant))
			}

			m, err := mintingOf(cl, false)
			if err != nil {
				return err
			}

			// Where nothing reads keys, refused as `init` is refused there:
			// this minted a key, said it was shown once, and left `key list`
			// and `key revoke` beside it refusing it, while the day a control
			// plane is named it would work with every other such key (#284).
			if !c.Control.Serves() {
				return needsControl("key add")
			}
			// Somebody's way in, written: named, as an entity command's
			// write is, before anything is opened (#284).
			if err := saidWho(c); err != nil {
				return err
			}

			s, err := built(ctx, *c)
			if err != nil {
				return err
			}
			defer s.Close()

			// Looked up and never created. A customer's people are the
			// customer's, and a command that made one by mentioning them would
			// be a way to write rows into somebody else's tenant by typo --
			// which is the rule `IssueKeyRequest.holder` already states about
			// the same act over the wire.
			who, err := cmd.CustomerOf(ctx, s, tenant, holder)
			if err != nil {
				return err
			}

			// The app it is for (`ApiKey.app`), looked up as the holder is:
			// one that is nobody there is refused, and nothing is minted.
			if v, _ := flg.Find[string](cl, "app"); v != "" {
				of, err := cmd.CustomerOf(ctx, s, tenant, v)
				if err != nil {
					return invocation(fmt.Errorf("--app %s: %w", v, err))
				}
				m.app, m.appName = of, "@"+tenant+"/"+v
			}

			by, err := namedAt(ctx, c, s)
			if err != nil {
				return err
			}

			return m.mint(ctx, s, by, who, keys.PrefixTenant, "@"+tenant+"/"+holder)
		}),
	}
}

// mintFlags are what a key is, whichever plane it lands on.
func mintFlags() flg.Flags {
	return flg.Flags{
		&flg.String{Name: "name", Brief: "what to call this key, unique per holder"},
		&flg.Strings{Name: "allow", Brief: "the methods it may call; repeat it, or comma separate"},
		&flg.String{Name: "expires", Brief: "how long it lasts, e.g. 720h; empty is forever"},
	}
}

// scopeFlag is `--scope`, beside `--app` in every command that makes a key for
// an app: `roster key add`, `roster me issue-key` and `roster sign-in`.
//
// It is what `ApiKeyService/Issue` takes as `scope`, and is handed on as it was
// given. How long one may be is held where the key is written, and not here.
func scopeFlag() flg.Flag {
	return &flg.String{Name: "scope", Brief: "with --app, the app's own word about the key, such as which of its rows it reaches; kept as given, and not read by roster"}
}

// scopeOf is what `--scope` said, refused where no `--app` is beside it, before
// anything is opened or asked.
func scopeOf(cl *xli.Command) (string, error) {
	scope, _ := flg.Find[string](cl, "scope")
	if of, _ := flg.Find[string](cl, "app"); scope != "" && of == "" {
		return "", invocation(errors.New("--" + scopeOfNoApp))
	}

	return scope, nil
}

// scopeOfNoApp is the server's refusal of a scope on a key for no app
// (`server/core`, `keyScoped`), which `TestAScopeIsRefusedWithoutAnApp` holds it
// to.
const scopeOfNoApp = "scope: this key is roster's own and for no app, so no app is there to read a scope; " +
	"a scope is the word of the app a key is for, and nothing here reads it"

// minting is a key about to be minted, read from [mintFlags] before anything
// is opened -- so a key of roster's own that allows nothing is refused without a
// database.
type minting struct {
	name    string
	methods []string
	expires *timestamppb.Timestamp

	// The app it is spent at, and how a sentence names it: none is a key of
	// roster's own (`ApiKey.app`). A tenant's alone.
	app     pdid.Id
	appName string

	// The app's own word about it (`ApiKey.scope`), with an app alone.
	scope string
}

// mintingOf is what a command was asked to mint. `narrows` is whether it has
// `--narrowed` to offer ([narrowedFlag]): a refusal that named a flag the
// command does not take would send somebody to look for it.
func mintingOf(cl *xli.Command, narrows bool) (minting, error) {
	name, _ := flg.Find[string](cl, "name")
	if name == "" {
		name = "default"
	}
	scope, err := scopeOf(cl)
	if err != nil {
		return minting{}, err
	}

	allow, _ := flg.Find[[]string](cl, "allow")
	methods, err := cmd.MethodsOf("--allow", allow)
	if err != nil {
		return minting{}, invocation(err)
	}
	narrowed, _ := flg.Find[bool](cl, "narrowed")
	if len(methods) == 0 && !narrowed {
		// Refused rather than defaulted, in either direction. Defaulting
		// to everything hands out more than anybody asked for, and
		// defaulting to nothing mints a key that silently does not work
		// -- which is worse to debug than being told now.
		//
		// `--narrowed` is the one key of the deployment's with nothing on it that
		// works, and it has to be said: see [narrowedFlag]. A tenant's may name
		// the app it is for, and then it says whose it is there.
		if narrows {
			return minting{}, invocation(errors.New("--allow: a key that allows nothing is not a key; name the methods, or say --narrowed"))
		}
		if of, _ := flg.Find[string](cl, "app"); of == "" {
			return minting{}, invocation(errors.New(allowsNothing))
		}
	}
	if len(methods) > 0 && narrowed {
		// Two keys in one: narrowed is nothing as itself, and `--allow` is
		// something as itself across every tenant. Taken silently, the second
		// wins and the key is wider than the word on the command line.
		return minting{}, invocation(errors.New("--narrowed: a narrowed key allows nothing as itself; drop --allow, or drop --narrowed"))
	}

	expires, err := expiresOf(cl)
	if err != nil {
		return minting{}, err
	}

	return minting{name: name, methods: methods, expires: expires, scope: scope}, nil
}

// allowsNothing is the refusal of a key of roster's own with no `--allow`, said
// alike by the commands that take `--app`.
const allowsNothing = "--allow: a key of roster's own that allows nothing is not a key; name the methods, or with --app the app it is for, where a key may allow nothing"

// ofItsMethods is what a key for an app allows there, as a sentence says it.
func ofItsMethods(n int) string {
	if n == 0 {
		return "allowing nothing there and saying who its person is"
	}

	return fmt.Sprintf("allowing %d of its method(s)", n)
}

// ofItsScope is a key's scope as a sentence says it after [ofItsMethods], quoted
// as `roster me get` quotes one, and nothing for a key that carries none.
func ofItsScope(scope string) string {
	if scope == "" {
		return ""
	}

	return fmt.Sprintf(", scope at the app: %q", scope)
}

// mint writes the row on the plane `at`, hung off `who`, and prints the token
// once: [minting.minted], then [minting.said].
func (m minting) mint(ctx context.Context, at *cmd.Server, by *cmd.Operator, who pdid.Id, prefix string, whose string) error {
	token, k, err := m.minted(ctx, at, by, who, prefix, whose)
	if err != nil {
		return err
	}
	m.said(token, k, prefix, whose)

	return nil
}

// minted writes the row on the plane `at`, hung off `who`, and answers the
// token and the key's identifier. Where `--as` named somebody, the write is a
// call at the shell by them, on that plane's access record ([keptBy]).
//
// The plane is the caller's to have decided, and the prefix travels with it:
// it is never something anybody names -- `apikey_svc.ext.proto` is explicit that a
// caller who could name one could ask the customer-facing door for the
// deployment's own kind.
func (m minting) minted(ctx context.Context, at *cmd.Server, by *cmd.Operator, who pdid.Id, prefix string, whose string) (string, pdid.Id, error) {
	token, sum, err := keys.Mint(prefix)
	if err != nil {
		return "", pdid.Nil, err
	}

	var v *app.ApiKey
	err = keptBy(ctx, at, by, app.ApiKeyService_Issue_FullMethodName, func(ctx context.Context) error {
		req := app.ApiKeyAddRequest_builder{
			Holder:      app.HolderRef_builder{Id: who.Bytes()}.Build(),
			Alias:       m.name,
			Secret:      sum,
			Methods:     m.methods,
			DateExpired: m.expires,
		}
		if m.app != pdid.Nil {
			req.App = app.HolderRef_builder{Id: m.app.Bytes()}.Build()

			// Held to its length by the write itself, as `Issue`'s is: what a
			// row says is held to a form under every stack (`server/core/form.go`).
			req.Scope = &m.scope
		}

		var err error
		v, err = at.Ungated.ApiKey().Add(ctx, req.Build())

		return err
	})
	if status.Code(err) == codes.AlreadyExists {
		return "", pdid.Nil, fmt.Errorf("%s already has a key called %q; revoke it, or name this one with --name", whose, m.name)
	}
	if err != nil {
		return "", pdid.Nil, err
	}

	k, err := pdid.From(v.GetId())
	if err != nil {
		return "", pdid.Nil, err
	}

	return token, k, nil
}

// said prints a key [minting.minted] answered: the token to stdout, once, and
// what it is to stderr.
func (m minting) said(token string, k pdid.Id, prefix string, whose string) {
	// To stdout and nowhere else. It is not logged, because a credential that
	// reaches a log has been given away.
	fmt.Fprintf(os.Stdout, "%s\n", token)
	if m.app != pdid.Nil {
		// Spent at that app and nowhere else, which is the whole of what is
		// to be known about where it may be presented: roster refuses it.
		fmt.Fprintf(os.Stderr,
			"key %s for %s, for %s, %s%s; it is presented there, and roster refuses it. "+
				"This is the only time it is shown.\n",
			k, whose, m.appName, ofItsMethods(len(m.methods)), ofItsScope(m.scope))

		return
	}
	if len(m.methods) == 0 {
		fmt.Fprintf(os.Stderr,
			"key %s for %s, narrowed: nothing as itself, and in a tenant whatever that tenant's nomination holds. "+
				"This is the only time it is shown.\n", k, whose)
	} else {
		fmt.Fprintf(os.Stderr,
			"key %s for %s, allowing %d method(s). This is the only time it is shown.\n",
			k, whose, len(m.methods))
	}

	if v := cmd.Widest(prefix, m.methods); v != "" {
		fmt.Fprintf(os.Stderr, "\n%s\n", v)
	}
}

// newCmdKeyList says what exists, and never what any of them are.
//
// Whose each is, too, which is a read of every key holder's alias: on the
// access record of each plane, naming who `--as` says is at the shell, before
// a line is printed (#221).
func newCmdKeyList(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Brief:   "what keys exist, and what each may call",

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			if err := saidWho(c); err != nil {
				return err
			}

			s, err := built(ctx, *c)
			if err != nil {
				return err
			}
			defer s.Close()

			if s.Control == nil {
				return errors.New("this deployment has no control plane")
			}

			by, err := atTheBox(ctx, c, s)
			if err != nil {
				return err
			}

			// Both planes, because a key is minted on either: `key add` a
			// customer's, on the data plane, and `control key add` the
			// deployment's. This listed the control plane's alone, so a
			// customer's `rt_` -- which the command beside it mints -- appeared
			// nowhere, and the only way to see one was `roster apikey ls`,
			// which is a different command answering a different question.
			if err := cmd.ListKeys(ctx, os.Stdout, s.Control, by); err != nil {
				return err
			}

			return cmd.ListKeys(ctx, os.Stdout, s, by)
		}),
	}
}

// newCmdKeyRevoke stops one, now.
//
// A delete and not a flag, which is the whole reason a key is a row: the next
// call carrying it finds nothing and is refused, with no window and nothing to
// expire. The trail keeps what it was.
func newCmdKeyRevoke(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "revoke",
		Brief: "stop a key, now",

		// An argument, as `me revoke-key KEY` and `api-key erase` take the
		// key (#284).
		Args: arg.Args{
			&arg.String{Name: "KEY", Brief: "the key, as `key list` prints it"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			v, _ := arg.Get[string](cl, "KEY")
			if v == "" {
				return invocation(errors.New("KEY: which key"))
			}

			k, err := pdid.Parse(v)
			if err != nil {
				return invocation(fmt.Errorf("KEY: %w", err))
			}
			// Somebody's way in, taken away: named, as `key add` is (#284).
			if err := saidWho(c); err != nil {
				return err
			}

			s, err := built(ctx, *c)
			if err != nil {
				return err
			}
			defer s.Close()

			if s.Control == nil {
				return errors.New("this deployment has no control plane")
			}

			// Which plane holds it, asked before anything is erased.
			//
			// This erased on the control plane and nowhere else, and the
			// generated `Erase` answers no error for a row that is not there --
			// so revoking a **customer's** key, which the command beside this
			// one mints, reported success and left the key working. An operator
			// stopping a leaked credential was told it had stopped.
			//
			// Nothing about the identifier says which plane it is on: both are
			// `ApiKey` rows in the same domain, minted by the same generator.
			// So it is a lookup and not a guess, and a key on neither plane is
			// a refusal rather than a silent no-op.
			at, err := cmd.KeyPlane(ctx, s, k)
			if err != nil {
				return err
			}

			by, err := namedAt(ctx, c, s)
			if err != nil {
				return err
			}

			return keptBy(ctx, at, by, app.ApiKeyService_Erase_FullMethodName, func(ctx context.Context) error {
				_, err := at.Ungated.ApiKey().Erase(ctx,
					app.ApiKeyRef_builder{Id: k.Bytes()}.Build())

				return err
			})
		}),
	}
}
