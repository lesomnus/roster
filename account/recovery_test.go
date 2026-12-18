package account_test

import (
	"encoding/base32"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
)

// TestSomebodyMakesRecoveryCodesAndSignsInWithOne: where contoso lets its
// people keep recovery codes (#760), erin, signed in a moment ago with her
// password and her authenticator app, makes a set through the proxy, as the
// page does; `/providers` says the tenant's word; the second form offers the
// codes after the app, and a code at `/session/continue` signs her in. A code
// is not taken by itself at `/prove`, and the same code is not taken twice.
func TestSomebodyMakesRecoveryCodesAndSignsInWithOne(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	ctx := t.Context()
	asJson := func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }

	_, err := d.ungated.Credential().Set(ctx, rstr.CredentialSetRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.erin}.Build(), Secret: []byte("correct horse battery staple"),
	}.Build())
	x.NoError(err)
	enrolled, err := d.ungated.Credential().Enrol(ctx, rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.erin}.Build(), Kind: vouch.KindTotp, Name: "phone",
	}.Build())
	x.NoError(err)
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enrolled.GetSeed())
	x.NoError(err)
	codeAt := func(d int64) string { return vouch.CodeAt(seed, time.Now().Unix()/30+d) }

	_, err = d.ungated.Tenant().Patch(ctx, rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
		Config:           rstr.TenantConfig_builder{RecoveryCodes: true}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	code, body := d.browser(t, "contoso.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"recoveryCodes":true`)

	// Signed in with both, which confirms the app on the way: `/prove` as
	// the page does, then the two forms.
	b := d.browser(t, "contoso.test")
	code, body = b.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`, asJson)
	x.Equal(http.StatusNoContent, code, "an app nobody confirmed was asked: %s", body)
	code, body = b.do(t, http.MethodPost, "/prove", `{"kind":"totp","name":"phone","secret":"`+codeAt(-1)+`"}`, asJson)
	x.Equal(http.StatusNoContent, code, body)

	in := d.browser(t, "contoso.test")
	code, body = in.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`, asJson)
	x.Equal(http.StatusOK, code, body)
	code, body = in.do(t, http.MethodPost, "/session/continue", `{"kind":"totp","name":"phone","secret":"`+codeAt(0)+`"}`, asJson)
	x.Equal(http.StatusNoContent, code, body)

	code, body = in.rpc(t, "/roster.CredentialService/Enrol", `{"holder":{"id":"`+std(d.erin)+`"},"kind":"recovery"}`)
	x.Equal(http.StatusOK, code, body)
	var made struct{ Codes []string }
	x.NoError(json.Unmarshal([]byte(body), &made))
	x.Len(made.Codes, vouch.RecoveryCodes)

	code, body = in.do(t, http.MethodPost, "/prove", `{"kind":"recovery","secret":"`+made.Codes[0]+`"}`, asJson)
	x.NotEqual(http.StatusNoContent, code, "a recovery code was taken by itself: %s", body)

	again := d.browser(t, "contoso.test")
	code, body = again.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`, asJson)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"factors":[{"kind":"totp","name":"phone"},{"kind":"recovery","name":""}]`, body)
	code, body = again.do(t, http.MethodPost, "/session/continue", `{"kind":"recovery","secret":"`+made.Codes[0]+`"}`, asJson)
	x.Equal(http.StatusNoContent, code, "the code `/prove` was handed was spent there, or a code did not sign her in: %s", body)
	code, body = again.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"recovery"`)

	twice := d.browser(t, "contoso.test")
	code, body = twice.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`, asJson)
	x.Equal(http.StatusOK, code, body)
	code, _ = twice.do(t, http.MethodPost, "/session/continue", `{"kind":"recovery","secret":"`+made.Codes[0]+`"}`, asJson)
	x.Equal(http.StatusUnauthorized, code, "a recovery code was good twice")
}
