package cmd_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// A filter past the hundredth row and the other direction both need the
// original request on every page. Compare the ordinary list on the same data.
func TestHolderIDsFollowsEveryPage(t *testing.T) {
	x := require.New(t)
	b := cliUp(t, app.HolderService_List_FullMethodName)
	at := app.TenantRef_builder{Id: b.Tenant.GetId()}.Build()

	const selected = `{"filters":[{"tenant":"@newco","labels":{"unit":"blue"}}]}`
	list := func(flags ...string) string {
		out, err := cliRun(t, &b.Hers, append([]string{"holder"}, flags...)...)
		x.NoError(err)
		return out
	}
	x.Empty(list("ids", selected))

	var ids []string
	for i := range 101 {
		h, err := b.Server.Ungated.Holder().Add(t.Context(), app.HolderAddRequest_builder{
			Tenant: at, Alias: fmt.Sprintf("blue-%03d", i), Labels: map[string]string{"unit": "blue"},
		}.Build())
		x.NoError(err)
		ids = append(ids, pdid.Id(h.GetId()).String())
		if i == 0 {
			x.Equal(ids[0]+"\n", list("ids", selected))
		}
	}
	first := strings.Join(ids[:100], "\n") + "\n"
	one := root(t, &b.Hers)
	out, said := &bytes.Buffer{}, &bytes.Buffer{}
	one.Writer, one.ErrWriter = out, said
	x.NoError(one.Run(t.Context(), []string{"holder", "list", "-o", "name", "-n", "100", selected}))
	x.Equal(first, out.String())
	x.Contains(said.String(), "--next")

	x.Equal(first+ids[100]+"\n", list("ids", "-n", "100", selected))
	slices.Reverse(ids)
	x.Equal(strings.Join(ids, "\n")+"\n", list("ids", "--reverse", "-n", "17", selected))

	local, err := cliRun(t, &b.Local, "holder", "ids", "--reverse", selected)
	x.NoError(err)
	x.Equal(strings.Join(ids, "\n")+"\n", local)
}
