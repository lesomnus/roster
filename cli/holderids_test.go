package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

type holderPages struct {
	grpc.ClientConnInterface
	list func(*app.HolderListRequest, *app.HolderListResponse) error
}

func (p holderPages) Invoke(_ context.Context, method string, in, out any, _ ...grpc.CallOption) error {
	if method != app.HolderService_List_FullMethodName {
		return errors.New("unexpected method " + method)
	}
	return p.list(in.(*app.HolderListRequest), out.(*app.HolderListResponse))
}

func TestHolderIDsReportsAnIncompleteExport(t *testing.T) {
	x := require.New(t)
	id := pdid.New(pd.HolderDomain)
	lost := errors.New("lost the connection")
	calls := 0
	c := newCmdHolderIDs(pdcmd.Static(holderPages{list: func(req *app.HolderListRequest, res *app.HolderListResponse) error {
		calls++
		x.True(req.GetReverse())
		x.EqualValues(1, req.GetSize())
		x.Len(req.GetFilters(), 1)
		x.Equal("newco", req.GetFilters()[0].GetTenant().GetAlias())
		x.True(req.GetSelect().GetAlias())
		switch calls {
		case 1:
			x.Empty(req.GetAfter())
			res.SetItems([]*app.Holder{app.Holder_builder{Id: id.Bytes()}.Build()})
			res.SetNext("second")
		case 2:
			x.Equal("second", req.GetAfter())
			res.SetNext("third")
		default:
			x.Equal("third", req.GetAfter())
			return lost
		}
		return nil
	}}))
	out, said := &bytes.Buffer{}, &bytes.Buffer{}
	c.Writer, c.ErrWriter = out, said
	c.ReadCloser = io.NopCloser(strings.NewReader(`{"filters":[{"tenant":"@newco"}],"select":{"alias":true}}`))
	err := c.Run(t.Context(), []string{"--reverse", "-n", "1", "-"})
	x.ErrorIs(err, lost)
	x.ErrorContains(err, "incomplete")
	x.Equal(1, Status(err))
	x.Equal(3, calls)
	x.Equal(id.String()+"\n", out.String())
	x.Empty(said.String(), "the first page's cursor does not belong on stderr for a full export")
}

func TestHolderIDsStopsOnAWriteError(t *testing.T) {
	x := require.New(t)
	calls := 0
	c := newCmdHolderIDs(pdcmd.Static(holderPages{list: func(req *app.HolderListRequest, res *app.HolderListResponse) error {
		calls++
		switch calls {
		case 1:
			res.SetNext("second")
		case 2:
			res.SetItems([]*app.Holder{app.Holder_builder{Id: pdid.New(pd.HolderDomain).Bytes()}.Build()})
			res.SetNext("third")
		default:
			t.Fatal("requested another page after the output failed")
		}
		return nil
	}}))
	r, w := io.Pipe()
	x.NoError(r.Close())
	defer w.Close()
	c.Writer = w
	err := c.Run(t.Context(), nil)
	x.ErrorIs(err, io.ErrClosedPipe)
	x.ErrorContains(err, "incomplete")
	x.Equal(1, Status(err))
	x.Equal(2, calls)
}
