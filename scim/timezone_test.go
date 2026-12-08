package scim_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/scim"
)

// TestADirectorySaysSomebodysTimeZone: the core User's `timezone` (RFC 7643
// §4.1.1) is `Profile.time_zone`, taken in wherever a language is -- a
// create, a replace, a `PATCH` that sets or removes it -- and answered with
// the User. One the time zone database does not know is answered as any
// other value roster refuses, `400 invalidValue`, and the row is as it was.
//
// And what a person wrote of themselves that a directory does not say -- the
// accounts they have elsewhere and their links -- is kept by each of those
// writes: the profile is read and written back with what the directory said
// in it, and nothing else of it is cleared.
func TestADirectorySaysSomebodysTimeZone(t *testing.T) {
	d := stand(t)
	x := require.New(t)

	body := erin()
	body["timezone"] = "Asia/Seoul"
	code, got, _ := d.call(t, d.key, http.MethodPost, scim.Base+"/Users", body)
	x.Equal(http.StatusCreated, code, "%v", got)
	id := got["id"].(string)
	x.Equal("Asia/Seoul", got["timezone"])
	x.Equal("Asia/Seoul", d.holder(t, id).GetProfile().GetTimeZone())

	// What the person wrote of themselves, beside it.
	h := d.holder(t, id)
	p := proto.Clone(h.GetProfile()).(*rstr.Profile)
	p.SetAccounts([]*rstr.ProfileAccount{rstr.ProfileAccount_builder{Service: "GitHub", Handle: "erinkim"}.Build()})
	p.SetLinks([]*rstr.ProfileLink{rstr.ProfileLink_builder{Name: "Blog", Url: "https://erin.example/"}.Build()})
	_, err := d.s.Ungated.Holder().Update(t.Context(), rstr.HolderUpdateRequest_builder{
		Ref: rstr.HolderRef_builder{Id: h.GetId()}.Build(), DateUpdated: h.GetDateUpdated(), Profile: p,
	}.Build())
	x.NoError(err)
	kept := func(t *testing.T) {
		t.Helper()
		p := d.holder(t, id).GetProfile()
		require.Len(t, p.GetAccounts(), 1, "what the person wrote of their accounts is kept")
		require.Equal(t, "erinkim", p.GetAccounts()[0].GetHandle())
		require.Len(t, p.GetLinks(), 1, "and their links")
	}

	t.Run("a replace", func(t *testing.T) {
		x := require.New(t)
		body := erin()
		body["timezone"] = "Europe/Lisbon"
		code, got, _ := d.call(t, d.key, http.MethodPut, scim.Base+"/Users/"+id, body)
		x.Equal(http.StatusOK, code, "%v", got)
		x.Equal("Europe/Lisbon", got["timezone"])
		x.Equal("Europe/Lisbon", d.holder(t, id).GetProfile().GetTimeZone())
		kept(t)
	})

	t.Run("a patch that sets it", func(t *testing.T) {
		x := require.New(t)
		code, got, _ := d.call(t, d.key, http.MethodPatch, scim.Base+"/Users/"+id, map[string]any{
			"schemas":    []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
			"Operations": []map[string]any{{"op": "Replace", "path": "timezone", "value": "America/New_York"}},
		})
		x.Equal(http.StatusOK, code, "%v", got)
		x.Equal("America/New_York", got["timezone"])
		x.Equal("America/New_York", d.holder(t, id).GetProfile().GetTimeZone())
		kept(t)
	})

	t.Run("a name the database does not know", func(t *testing.T) {
		x := require.New(t)
		code, got, _ := d.call(t, d.key, http.MethodPatch, scim.Base+"/Users/"+id, map[string]any{
			"schemas":    []string{"urn:ietf:params:scim:api:messages:2.0:PatchOp"},
			"Operations": []map[string]any{{"op": "Replace", "path": "timezone", "value": "Pacific Standard Time"}},
		})
		x.Equal(http.StatusBadRequest, code, "%v", got)
		x.Equal("invalidValue", got["scimType"])
		x.Contains(got["detail"], "profile.time_zone")
		x.Equal("America/New_York", d.holder(t, id).GetProfile().GetTimeZone())
	})

	t.Run("a patch that removes it", func(t *testing.T) {
		x := require.New(t)
		code, got, _ := d.call(t, d.key, http.MethodPatch, scim.Base+"/Users/"+id, map[string]any{
			"Operations": []map[string]any{{"op": "remove", "path": "timezone"}},
		})
		x.Equal(http.StatusOK, code, "%v", got)
		x.NotContains(got, "timezone")
		x.Empty(d.holder(t, id).GetProfile().GetTimeZone())
		kept(t)
	})
}
