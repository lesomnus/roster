package scim_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/scim"
)

func TestPreferredLanguageWinsWithinOneOperation(t *testing.T) {
	d := stand(t)
	x := require.New(t)
	u := erin()
	u["preferredLanguage"], u["locale"] = "ko-KR", "en-US"
	code, got, _ := d.call(t, d.key, http.MethodPost, scim.Base+"/Users", u)
	x.Equal(http.StatusCreated, code, "%v", got)
	id := got["id"].(string)
	x.Equal("ko-KR", got["preferredLanguage"])
	x.Equal("ko-KR", d.holder(t, id).GetProfile().GetLocale())

	write := func(method string, body any, want string) {
		t.Helper()
		path := scim.Base + "/Users/" + id
		code, got, _ := d.call(t, d.key, method, path, body)
		x.Equal(http.StatusOK, code, "%v", got)
		if want == "" {
			x.NotContains(got, "preferredLanguage")
		} else {
			x.Equal(want, got["preferredLanguage"])
		}
		x.Equal(want, d.holder(t, id).GetProfile().GetLocale())
	}

	u["preferredLanguage"] = "fr-FR"
	write(http.MethodPut, u, "fr-FR")
	delete(u, "preferredLanguage")
	write(http.MethodPut, u, "en-US")

	// The same request used to switch between languages depending on the
	// order the two members of the JSON object happened to be visited.
	for range 4 {
		write(http.MethodPatch, `{"Operations":[{"op":"replace","value":{"locale":"en-US","preferredLanguage":"ko-KR"}}]}`, "ko-KR")
		write(http.MethodPatch, `{"Operations":[{"op":"replace","value":{"preferredLanguage":"ko-KR","locale":"en-US"}}]}`, "ko-KR")
	}

	// Later operations still replace or clear what an earlier one set.
	both := map[string]any{"op": "replace", "value": map[string]any{coreUser: map[string]any{"preferredLanguage": "de-DE"}, "locale": "fr-FR"}}
	locale := map[string]any{"op": "replace", "path": coreUser + ":locale", "value": "ja-JP"}
	write(http.MethodPatch, patchOf(locale, both), "de-DE")
	write(http.MethodPatch, patchOf(both, locale), "ja-JP")
	write(http.MethodPatch, patchOf(both, map[string]any{"op": "remove", "path": "preferredLanguage"}), "")
}
