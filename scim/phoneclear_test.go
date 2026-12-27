package scim_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/scim"
)

func TestADirectoryClearsAllNumbers(t *testing.T) {
	work := map[string]any{"type": "work", "value": "555-0100"}
	mobile := map[string]any{"type": "mobile", "value": "555-0101"}
	add := map[string]any{"op": "add", "path": "phoneNumbers", "value": []any{mobile}}
	set := map[string]any{"op": "replace", "path": coreUser + `:phoneNumbers[type eq "work"].value`, "value": work["value"]}
	remove := map[string]any{"op": "remove", "path": "phoneNumbers"}
	empty := erin()
	empty["phoneNumbers"] = []any{}
	null := erin()
	null["phoneNumbers"] = nil

	for _, tc := range []struct {
		name   string
		method string
		body   any
		want   map[string]any
	}{
		{"omitted on replace", http.MethodPut, erin(), work},
		{"null on replace", http.MethodPut, null, work},
		{"empty list on replace", http.MethodPut, empty, nil},
		{"added then removed", http.MethodPatch, patchOf(add, remove), nil},
		{"removed then added", http.MethodPatch, patchOf(remove, add), mobile},
		{"only the kind set after the remove", http.MethodPatch, patchOf(add, remove, set), work},
		{"a second remove", http.MethodPatch, patchOf(remove, add, remove), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := stand(t)
			x := require.New(t)
			body := erin()
			body["phoneNumbers"] = []any{work}
			code, got, _ := d.call(t, d.key, http.MethodPost, scim.Base+"/Users", body)
			x.Equal(http.StatusCreated, code, "%v", got)
			id := got["id"].(string)
			x.Equal(map[string]string{"work": "555-0100"}, d.numbersOf(t, id))

			path := scim.Base + "/Users/" + id
			code, got, _ = d.call(t, d.key, tc.method, path, tc.body)
			x.Equal(http.StatusOK, code, "%v", got)
			code, read, _ := d.call(t, d.key, http.MethodGet, path, nil)
			x.Equal(http.StatusOK, code, "%v", read)
			if tc.want == nil {
				x.NotContains(got, "phoneNumbers")
				x.NotContains(read, "phoneNumbers")
				x.Empty(d.numbers(t, id))
			} else {
				x.Equal([]any{tc.want}, got["phoneNumbers"])
				x.Equal([]any{tc.want}, read["phoneNumbers"])
				x.Equal(map[string]string{tc.want["type"].(string): tc.want["value"].(string)}, d.numbersOf(t, id))
			}
		})
	}
}
