package scim_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/scim"
)

// groupsBy is how many groups the endpoint finds by one attribute.
func (d *deployment) groupsBy(t *testing.T, attr, value string) int {
	t.Helper()
	code, got := d.group(t, http.MethodGet, "?filter="+url.QueryEscape(attr+` eq "`+value+`"`), nil)
	require.Equal(t, http.StatusOK, code, "%v", got)

	return int(got["totalResults"].(float64))
}

// called is what the endpoint says a group is called.
func (d *deployment) called(t *testing.T, group string) string {
	t.Helper()
	code, got := d.group(t, http.MethodGet, "/"+group, nil)
	require.Equal(t, http.StatusOK, code, "%v", got)

	return got["displayName"].(string)
}

// TestAGroupRefusedForItsMembersIsNotMade: a create whose list names somebody
// who is nobody here makes no group, and the corrected create makes one.
//
// The group was made and then its list was read, so a create answered `400`
// left a group with nobody in it, and the corrected one was `409`: the
// directory was told the name was taken by a group it had never been given the
// id of.
func TestAGroupRefusedForItsMembersIsNotMade(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	erin, hank := d.someone(t, "erin", erinOid), d.someone(t, "hank", hankOid)
	d.erase(t, hank)

	body := map[string]any{"displayName": "Ops Team", "externalId": opsOid, "members": list(erin, hank)}
	code, got := d.group(t, http.MethodPost, "", body)
	x.Equal(http.StatusBadRequest, code, "%v", got)
	x.Equal("invalidValue", got["scimType"])
	x.Zero(d.groupsBy(t, "externalId", opsOid))
	x.Zero(d.groupsBy(t, "displayName", "Ops Team"))

	body["members"] = list(erin)
	code, got = d.group(t, http.MethodPost, "", body)
	x.Equal(http.StatusCreated, code, "%v", got)
	x.Equal([]string{erin}, d.answered(t, got["id"].(string)))
	x.Equal(1, d.groupsBy(t, "externalId", opsOid))

	code, got = d.group(t, http.MethodPost, "", body)
	x.Equal(http.StatusConflict, code, "and once: %v", got)
}

// TestAGroupRefusedForItsMembersKeepsItsName: a whole Group, and a PATCH, that
// say another name beside a list naming nobody here change neither.
func TestAGroupRefusedForItsMembersKeepsItsName(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	erin, fred, hank := d.someone(t, "erin", erinOid), d.someone(t, "fred", fredOid), d.someone(t, "hank", hankOid)
	d.erase(t, hank)
	code, got := d.group(t, http.MethodPost, "", map[string]any{"displayName": "Ops Team", "externalId": opsOid, "members": list(erin)})
	x.Equal(http.StatusCreated, code, "%v", got)
	id := got["id"].(string)

	code, got = d.group(t, http.MethodPut, "/"+id, map[string]any{"displayName": "Platform", "members": list(fred, hank)})
	x.Equal(http.StatusBadRequest, code, "%v", got)
	x.Equal("invalidValue", got["scimType"])
	x.Equal("Ops Team", d.called(t, id))
	x.Equal([]string{erin}, d.answered(t, id))

	code, got = d.group(t, http.MethodPatch, "/"+id, patchOf(
		map[string]any{"op": "replace", "path": "displayName", "value": "Platform"},
		map[string]any{"op": "add", "path": "members", "value": list(hank)},
	))
	x.Equal(http.StatusBadRequest, code, "%v", got)
	x.Equal("invalidValue", got["scimType"])
	x.Equal("Ops Team", d.called(t, id))
	x.Equal([]string{erin}, d.answered(t, id))
}

// TestAPatchRefusedForOneOperationAppliesNone: an operation of a PATCH that
// names nobody here leaves those before it unapplied, whichever they are; and
// somebody named by several operations is asked about once.
func TestAPatchRefusedForOneOperationAppliesNone(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	erin, fred, hank := d.someone(t, "erin", erinOid), d.someone(t, "fred", fredOid), d.someone(t, "hank", hankOid)
	d.erase(t, hank)
	code, got := d.group(t, http.MethodPost, "", map[string]any{"displayName": "Ops Team", "externalId": opsOid, "members": list(erin)})
	x.Equal(http.StatusCreated, code, "%v", got)
	id := got["id"].(string)

	op := func(op string, ids ...string) map[string]any {
		return map[string]any{"op": op, "path": "members", "value": list(ids...)}
	}
	for what, ops := range map[string][]map[string]any{
		"an add, then an add refused":       {op("add", fred), op("add", hank)},
		"a replace, then an add refused":    {op("replace", fred), op("add", hank)},
		"a remove, then a replace refused":  {op("remove", erin), op("replace", fred, hank)},
		"everybody out, then a refused add": {{"op": "remove", "path": "members"}, op("add", hank)},
	} {
		code, got = d.group(t, http.MethodPatch, "/"+id, patchOf(ops...))
		x.Equal(http.StatusBadRequest, code, "%s: %v", what, got)
		x.Equal("invalidValue", got["scimType"], what)
		x.Equal([]string{erin}, d.answered(t, id), what)
	}

	// A remove of somebody who cannot be read refuses nothing beside an add,
	// and fred is asked about once for the two operations that put him in.
	front, calls := d.counted(t)
	at := *d
	at.scim = &httptest.Server{URL: front}
	calls.since()
	code, got, _ = at.call(t, d.key, http.MethodPatch, scim.Base+"/Groups/"+id, patchOf(op("add", fred), op("remove", hank, fred), op("add", fred)))
	x.Equal(http.StatusNoContent, code, "%v", got)
	x.Equal(1, calls.since()["HolderService/Get"])
	x.ElementsMatch([]string{erin, fred}, d.answered(t, id))
}
