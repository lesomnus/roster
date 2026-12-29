package cli

import (
	"context"

	"github.com/lesomnus/xli"

	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
)

// Use the entity commands' input and printers, including UUIDs in request
// JSON and the version stamp needed to update a personal definition.
func profileRPC(t *pdcmd.Tree, method, brief string, options ...pdcmd.UnaryOption) *xli.Command {
	u, err := t.Unary("roster.ProfileProviderService."+method, options...)
	if err != nil {
		panic(err)
	}
	u.Brief = brief
	return u
}

// Only a served request has a holder. The parent already opened one
// connection for us. Check for it before the generic verbs can dial locally.
func newCmdMeProfile(c *cmd.Config, t *pdcmd.Tree) *xli.Command {
	verb := func(name, method, brief string, opts ...pdcmd.UnaryOption) *xli.Command {
		u := profileRPC(t, method, brief, opts...)
		u.Name = name
		u.Handler = xli.Chain(xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			if _, err := calling(ctx, c); err != nil {
				return err
			}
			return next(ctx)
		}), u.Handler)
		return u
	}
	save := verb("save", "SaveMine", "create a personal provider or replace it with id and date_updated")
	save.Synop = "Give name and spec as JSON. To update, include the provider UUID and its exact dateUpdated from me profile get -o json. No provider credentials are accepted."
	return &xli.Command{
		Name:  "profile",
		Brief: "your profile providers, current selection and effective display fields",
		Commands: xli.Commands{
			verb("get", "Mine", "list available providers, tenant policy, your choice and the resolved values"),
			verb("preview", "Mine", "show effective values for default, roster or a provider UUID without saving", pdcmd.Arg("preview")),
			verb("choose", "Choose", "select roster or a provider UUID", pdcmd.Arg("provider")),
			{
				Name:  "reset",
				Brief: "follow the tenant default again",
				Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
					conn, err := calling(ctx, c)
					if err != nil {
						return err
					}
					_, err = app.NewProfileProviderServiceClient(conn).Choose(ctx, &app.ProfileProviderChooseRequest{})
					return err
				}),
			},
			save,
			verb("erase", "EraseMine", "remove one of your personal providers by UUID", pdcmd.Arg("id")),
		},
		Handler: xli.RequireSubcommand(),
	}
}
