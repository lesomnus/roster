package cli

import (
	"context"
	"errors"
	"github.com/lesomnus/roster/cmd"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"

	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// newCmdFront is `roster front`: the two questions a front door asks before it
// knows who anybody is, and the one a service above many tenants asks of an
// address.
//
// They are worth a command because they are the questions an operator debugs
// with. "Why does this name not resolve" and "where do we send @contoso.com"
// are asked at a shell long before they are asked by a browser, and the answer
// that matters is the served one -- what a front door would actually be told --
// not what the rows say.
//
// # It is remote only, like `me`, and for the adjacent reason
//
// These are questions to a **served deployment**, and the local pipe mounts
// the entity services alone. A shell on the box reading the rows is
// `roster host ls` and `roster mail-domain ls`, which is a different question:
// what is written down, not what a front door is told.
func newCmdFront(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "front",
		Brief: "what a front door is told, before anybody is signed in",

		Commands: xli.Commands{
			newCmdFrontWhoseHost(c),
			newCmdFrontWhereFrom(c),
			newCmdFrontWhoseAddress(c),
		},
	}
}

// fronting is the connection, or the sentence somebody needs when there is
// none. See [calling], whose shape this is.
func fronting(ctx context.Context, c *cmd.Config) (pdcmd.Conn, error) {
	if c.Client.Local || c.Client.Addr == "" {
		return nil, errors.New(
			"`front` asks a served deployment what a front door would be told, and a local run " +
				"reads the database instead. name client.addr; the rows behind the answers are " +
				"`roster host ls` and `roster mail-domain ls`")
	}

	return pdcmd.MustConn(ctx), nil
}

func newCmdFrontWhoseHost(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "whose-host",
		Brief: "the tenant a name belongs to",

		Args: arg.Args{
			&arg.String{Name: "HOST", Brief: "the name a browser arrived at; a port is fine"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			conn, err := fronting(ctx, c)
			if err != nil {
				return err
			}

			host, _ := arg.Get[string](cl, "HOST")
			if host == "" {
				return invocation(errors.New("HOST: which name"))
			}

			v, err := app.NewFrontServiceClient(conn).WhoseHost(ctx,
				app.FrontWhoseHostRequest_builder{Host: host}.Build())
			if err != nil {
				return err
			}

			// The identifier and nothing else, exactly as the RPC answers --
			// so `$(roster front whose-host …)` is a tenant for the next
			// command, the same way a front door uses it.
			k, _ := pdid.From(v.GetTenant())
			cl.Printf("%s\n", k)

			return next(ctx)
		}),
	}
}

func newCmdFrontWhereFrom(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "where-from",
		Brief: "which provider the people at an address authenticate with",

		Args: arg.Args{
			&arg.String{Name: "TENANT", Brief: "the tenant, as whose-host answers it"},
			&arg.String{Name: "ADDRESS", Brief: "an address, or the domain alone"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			conn, err := fronting(ctx, c)
			if err != nil {
				return err
			}

			t, _ := arg.Get[string](cl, "TENANT")
			addr, _ := arg.Get[string](cl, "ADDRESS")
			if t == "" || addr == "" {
				return invocation(errors.New("both a tenant and an address"))
			}

			k, err := pdid.Parse(t)
			if err != nil {
				return invocation(errors.New("TENANT: an identifier, which is what whose-host answers; " +
					"an alias would be a read this caller may not have"))
			}

			v, err := app.NewFrontServiceClient(conn).WhereFrom(ctx,
				app.FrontWhereFromRequest_builder{Tenant: k.Bytes(), Address: addr}.Build())
			if err != nil {
				return err
			}

			// Empty is an answer -- a domain this deployment says nothing
			// about -- and it prints as one, because a front door that learns
			// nothing offers whatever it offers everybody.
			cl.Printf("%s\n", v.GetProvider())

			return next(ctx)
		}),
	}
}

// newCmdFrontWhoseAddress is `roster front whose-address`: every tenant an
// address is in, a line each -- the tenant, the holder there, and whether the
// address is proved there -- every page of it. Answered to a deployment key
// as itself and refused to anything else, as `FrontService/WhoseAddress` is.
func newCmdFrontWhoseAddress(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "whose-address",
		Brief: "every tenant somebody has an address in, and who they are there",

		Args: arg.Args{
			&arg.String{Name: "ADDRESS", Brief: "the address; case is folded"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			conn, err := fronting(ctx, c)
			if err != nil {
				return err
			}

			addr, _ := arg.Get[string](cl, "ADDRESS")
			if addr == "" {
				return invocation(errors.New("ADDRESS: which address"))
			}

			f := app.NewFrontServiceClient(conn)
			for after := ""; ; {
				v, err := f.WhoseAddress(ctx, app.FrontWhoseAddressRequest_builder{Address: addr, After: after}.Build())
				if err != nil {
					return err
				}

				// Identifiers, as the RPC answers them, and whether it is
				// that tenant's word that the address is theirs.
				for _, a := range v.GetItems() {
					t, _ := pdid.From(a.GetTenant())
					h, _ := pdid.From(a.GetHolder())
					proved := "unproved"
					if a.GetProved() {
						proved = "proved"
					}
					cl.Printf("%s %s %s\n", t, h, proved)
				}

				if after = v.GetNext(); after == "" {
					break
				}
			}

			return next(ctx)
		}),
	}
}
