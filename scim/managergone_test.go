package scim_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdid"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/scim"
)

// bossOf is who a User as it was answered says is their manager, or "".
func bossOf(u map[string]any) string {
	ent, _ := u[enterprise].(map[string]any)
	m, _ := ent["manager"].(map[string]any)
	v, _ := m["value"].(string)

	return v
}

// bossListed is who the list of everybody says is somebody's manager.
func (d *deployment) bossListed(t *testing.T, id string) string {
	t.Helper()
	code, got, _ := d.call(t, d.key, http.MethodGet, scim.Base+"/Users", nil)
	require.Equal(t, http.StatusOK, code, "%v", got)
	for _, v := range got["Resources"].([]any) {
		if u := v.(map[string]any); u["id"] == id {
			return bossOf(u)
		}
	}
	require.Fail(t, "not listed", id)

	return ""
}

// relationIds is the relations somebody has, by identifier.
func (d *deployment) relationIds(t *testing.T, id string) []string {
	t.Helper()
	vs, err := d.s.Ungated.Relation().List(t.Context(), rstr.RelationListRequest_builder{
		Filters: []*rstr.RelationFilter{rstr.RelationFilter_builder{Holder: rstr.HolderRef_builder{Id: mustId(t, id)}.Build()}.Build()},
	}.Build())
	require.NoError(t, err)
	out := []string{}
	for _, v := range vs.GetItems() {
		k, err := pdid.From(v.GetId())
		require.NoError(t, err)
		out = append(out, k.String())
	}

	return out
}

// TestAManagerTheDirectoryDeletedIsNotShown: a User names their manager while
// the endpoint speaks of that person, wherever a User is answered. Suspended,
// they are named; deleted by the directory, they are not, and the relation is
// left, so an operator bringing them back brings the reference back.
//
// The manager was named by the relation alone, so a directory that followed
// the reference it had just been answered found nobody there.
func TestAManagerTheDirectoryDeletedIsNotShown(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	erin, fred := d.someone(t, "erin", erinOid), d.someone(t, "fred", fredOid)
	at := scim.Base + "/Users/"

	ask := func(method, path string, body any) map[string]any {
		t.Helper()
		code, got, _ := d.call(t, d.key, method, path, body)
		x.Less(code, 300, "%v", got)

		return got
	}
	got := ask(http.MethodPatch, at+erin, patchOf(map[string]any{"op": "Add", "path": enterprise + ":manager", "value": fred}))
	x.Equal(fred, bossOf(got))
	rows := d.relationIds(t, erin)
	x.Len(rows, 1)

	ask(http.MethodPatch, at+fred, patchOf(map[string]any{"op": "Replace", "path": "active", "value": false}))
	x.Equal(fred, bossOf(ask(http.MethodGet, at+erin, nil)), "suspended, and still readable")
	x.Equal(fred, d.bossListed(t, erin))

	ask(http.MethodDelete, at+fred, nil)
	x.Empty(bossOf(ask(http.MethodGet, at+erin, nil)))
	x.Empty(d.bossListed(t, erin))
	found := ask(http.MethodGet, filter("externalId", erinOid), nil)["Resources"].([]any)
	x.Len(found, 1)
	x.Empty(bossOf(found[0].(map[string]any)), "nor by a lookup")
	x.Empty(bossOf(ask(http.MethodPatch, at+erin, patchOf(map[string]any{"op": "Replace", "path": "displayName", "value": "Erin Park"}))), "nor in the answer to a write")
	x.Equal(map[string][]string{fred: {"manager"}}, d.relationsOf(t, erin), "nothing is written")

	_, err := d.s.Ungated.Holder().Enable(t.Context(), rstr.HolderEnableRequest_builder{
		Ref: rstr.HolderRef_builder{Id: mustId(t, fred)}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal(fred, bossOf(ask(http.MethodGet, at+erin, nil)), "brought back")
	x.Equal(fred, d.bossListed(t, erin))
	x.Equal(rows, d.relationIds(t, erin), "by the relation there was")

	d.erase(t, fred)
	x.Empty(bossOf(ask(http.MethodGet, at+erin, nil)), "nor somebody erased")
}

// TestAPageAsksAboutAManagerOnce: a page of people who report to one person
// asks about that person once, whether or not they are shown, and it is no
// row of the access record.
func TestAPageAsksAboutAManagerOnce(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	fred := d.someone(t, "fred", fredOid)
	const reports = 5
	for i := range reports {
		id := d.someone(t, fmt.Sprintf("report%d", i), guid(t))
		code, got, _ := d.call(t, d.key, http.MethodPatch, scim.Base+"/Users/"+id,
			patchOf(map[string]any{"op": "Add", "path": enterprise + ":manager", "value": fred}))
		x.Equal(http.StatusOK, code, "%v", got)
	}

	front, calls := d.counted(t)
	at := *d
	at.scim = &httptest.Server{URL: front}
	rows := 0
	page := func(people, named int) {
		t.Helper()
		d.recorded(t, &rows)
		calls.since()
		code, got, _ := at.call(t, d.key, http.MethodGet, scim.Base+"/Users", nil)
		x.Equal(http.StatusOK, code, "%v", got)
		x.Len(got["Resources"], people)
		n := 0
		for _, v := range got["Resources"].([]any) {
			if bossOf(v.(map[string]any)) == fred {
				n++
			}
		}
		x.Equal(named, n)

		// Everybody counted and everybody shown, one call each; fred, counted
		// even where he is not, once more as a manager.
		x.Equal(reports+1+people+1, calls.since()["HolderService/Get"])
		x.Equal(people, d.recorded(t, &rows)["HolderService/Get"], "a row for each person shown, and none for the manager")
	}
	page(reports+1, reports)

	code, _, _ := d.call(t, d.key, http.MethodDelete, scim.Base+"/Users/"+fred, nil)
	x.Equal(http.StatusNoContent, code)
	page(reports, 0)
}
