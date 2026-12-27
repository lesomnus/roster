package cli

import (
	"context"
	"fmt"
	"slices"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/page"
	"github.com/lesomnus/payday/pdcmd"

	app "github.com/lesomnus/roster/rstr"
)

// newCmdHolderIDs reads the same request as holder list, including reference
// shorthand, stdin and a select. The ordinary list keeps its one-page contract.
// This command uses its own List with the name printer and follows every cursor.
func newCmdHolderIDs(to pdcmd.Connector) *xli.Command {
	t, err := pdcmd.NewIn(to, "roster", pdcmd.Options{Default: "name"})
	if err != nil {
		panic(err)
	}

	// After tells us what List actually sent, once the flags and REQ were
	// merged. The continuation is a command handler so a failed page fails
	// the command, too. It runs before List closes its connection.
	var more *app.HolderListRequest
	if err := t.After("holder/list", func(_ context.Context, call pdcmd.Call) {
		more = nil
		if cursor := call.Answered.(*app.HolderListResponse).GetNext(); cursor != "" {
			more = proto.Clone(call.Sent).(*app.HolderListRequest)
			more.SetAfter(cursor)
		}
	}); err != nil {
		panic(err)
	}

	c := t.Command("holder/list")
	c.Name, c.Aliases = "ids", nil
	c.Brief = "print every matching holder identifier, one per line"
	c.Synop = "Takes the filters of holder list. Size is per page. Discard the output if the command fails."
	c.Flags = slices.DeleteFunc(c.Flags, func(f flg.Flag) bool {
		return !slices.Contains([]string{"in", "size", "reverse"}, f.Info().Name)
	})
	c.Flags.Get("size").(*flg.Int).Brief = "holders to request per page"
	c.Handler = xli.Chain(c.Handler, xli.OnRun(func(ctx context.Context, cl *xli.Command, _ xli.Next) error {
		if more == nil {
			return nil
		}

		list := app.NewHolderServiceClient(pdcmd.MustConn(ctx)).List
		for holder, err := range page.All(ctx, page.Client(list), more) {
			if err == nil {
				err = pdcmd.Name.Print(cl, holder)
			}
			if err != nil {
				return fmt.Errorf("holder ids: output is incomplete, discard it: %w", err)
			}
		}
		return nil
	}))
	return c
}
