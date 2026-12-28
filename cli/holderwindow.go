package cli

import (
	"context"
	"encoding/json"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// The window, suspension and exact version come from a single narrow read.
// An operator can pass date_updated straight back to Schedule even where
// the usual listing would round it to a second.
func newCmdHolderWindow(tree *pdcmd.Tree) *xli.Command {
	return &xli.Command{
		Name:  "window",
		Brief: "show a holder's access window, state and version as JSON",
		Synop: "Times are UTC. A null bound is open. The state at the time of this read is scheduled, active, expired or disabled.",
		Args: arg.Args{
			&pdcmd.ArgRef{Name: "REF", Brief: "the holder's @tenant/alias or identifier"},
		},
		Handler: xli.Chain(tree.WithConn(), xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			who, _ := arg.Get[pdcmd.Ref](cl, "REF")
			if err := who.Expect(pd.HolderDomain); err != nil {
				return invocation(err)
			}
			ref := &app.HolderRef{}
			if err := who.Fill(ref.ProtoReflect()); err != nil {
				return invocation(err)
			}
			v, err := app.NewHolderServiceClient(pdcmd.MustConn(ctx)).Get(ctx, app.HolderGetRequest_builder{
				Ref: ref,
				Select: app.HolderSelect_builder{
					DateStarted: proto.Bool(true), DateExpired: proto.Bool(true),
					DateDisabled: proto.Bool(true), DateUpdated: proto.Bool(true),
				}.Build(),
			}.Build())
			if err != nil {
				return err
			}
			id, err := pdid.From(v.GetId())
			if err != nil {
				return err
			}
			stamp := func(t *timestamppb.Timestamp) *time.Time {
				if t == nil {
					return nil
				}
				at := t.AsTime()
				return &at
			}

			return json.NewEncoder(cl.Writer).Encode(map[string]any{
				"id": id.String(), "state": v.AccessState(time.Now()),
				"date_started": stamp(v.GetDateStarted()), "date_expired": stamp(v.GetDateExpired()),
				"date_disabled": stamp(v.GetDateDisabled()), "date_updated": stamp(v.GetDateUpdated()),
			})
		})),
	}
}
