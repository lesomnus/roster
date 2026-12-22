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

// TestSomebodyWithAPasswordAloneSetsUpAnAppInTheirSignIn: where contoso says
// a password signs nobody in without a second factor (#760), erin, who has a
// password and nothing else, is half way after the first form and offered
// nothing; the set-up answers a seed, its first code signs her in, and the
// page is told the tenant's word at `/providers`. A wrong first code is 401
// and the first form again: the set-up is not asked a second time on that
// attempt.
func TestSomebodyWithAPasswordAloneSetsUpAnAppInTheirSignIn(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	ctx := t.Context()

	_, err := d.ungated.Credential().Set(ctx, rstr.CredentialSetRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.erin}.Build(), Secret: []byte("correct horse battery staple"),
	}.Build())
	x.NoError(err)
	_, err = d.ungated.Tenant().Patch(ctx, rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
		Config:           rstr.TenantConfig_builder{SecondFactor: true}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	code, body := d.browser(t, "contoso.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"secondFactor":true`)

	asJson := func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }
	firstForm := func(b *browser) {
		t.Helper()
		code, body := b.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`, asJson)
		x.Equal(http.StatusOK, code, "the password alone signed her in, or was refused: %s", body)
		x.Contains(body, `"factors":[]`, body)
		x.Contains(body, `"enrol":["totp"]`, body)
	}
	setUp := func(b *browser) []byte {
		t.Helper()
		code, body := b.do(t, http.MethodPost, "/session/enrol", `{"kind":"totp"}`, asJson)
		x.Equal(http.StatusOK, code, body)
		var v struct{ Seed, Uri string }
		x.NoError(json.Unmarshal([]byte(body), &v))
		x.Contains(v.Uri, "otpauth://totp/")
		seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(v.Seed)
		x.NoError(err)

		return seed
	}

	t.Run("a wrong first code", func(t *testing.T) {
		b := d.browser(t, "contoso.test")
		firstForm(b)
		seed := setUp(b)
		wrong := vouch.CodeAt(seed, time.Now().Unix()/30-20)
		code, body := b.do(t, http.MethodPost, "/session/continue", `{"kind":"totp","secret":"`+wrong+`"}`, asJson)
		x.Equal(http.StatusUnauthorized, code, body)

		code, body = b.do(t, http.MethodPost, "/session/enrol", `{"kind":"totp"}`, asJson)
		x.Equal(http.StatusUnauthorized, code, "a spent attempt set an app up: %s", body)
		code, _ = b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusUnauthorized, code)
	})

	t.Run("the first code", func(t *testing.T) {
		b := d.browser(t, "contoso.test")
		firstForm(b)
		code, _ := b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusUnauthorized, code, "a password alone signed her in")

		seed := setUp(b)
		code, body := b.do(t, http.MethodPost, "/session/continue",
			`{"kind":"totp","secret":"`+vouch.CodeAt(seed, time.Now().Unix()/30)+`"}`, asJson)
		x.Equal(http.StatusNoContent, code, body)

		code, body = b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, `"erin"`)
	})
}

// TestARecoveryLinkGivesNobodyANewPasswordWhereTheTenantAsksForASecondFactor:
// in a tenant that says a password is no way in on its own (#760) and lists
// nothing as finishing a recovery link (`config.recovery_link`), a recovery
// link for somebody with no second factor is held and finished by nothing.
// So the link is spent and no password is given: 403 and the page that says
// so, and the password they had is still the one roster takes -- and is held
// as before.
func TestARecoveryLinkGivesNobodyANewPasswordWhereTheTenantAsksForASecondFactor(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	ctx := t.Context()
	_, err := d.ungated.Tenant().Patch(ctx, rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(),
		Config:           rstr.TenantConfig_builder{SecondFactor: true}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	asJson := func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }
	b := d.browser(t, "fabrikam.test")
	code, _ := b.do(t, http.MethodPost, "/recover", `{"address":"bob@fabrikam.com"}`, asJson)
	x.Equal(http.StatusAccepted, code)
	var link string
	x.Eventually(func() bool { link = d.sent("bob@fabrikam.com"); return link != "" }, 2*time.Second, 20*time.Millisecond,
		"no link was mailed to bob")

	code, page := b.spend(t, link)
	x.Equal(http.StatusForbidden, code, page)
	x.Contains(page, "This account is not recovered by mail")
	x.NotContains(page, "Your new password")

	code, _ = b.spend(t, link)
	x.Equal(http.StatusNotFound, code, "the link was not spent")

	code, body := d.browser(t, "fabrikam.test").do(t, http.MethodPost, "/session",
		`{"alias":"bob","password":"correct horse battery staple"}`, asJson)
	x.Equal(http.StatusOK, code, "the password bob had is not the one roster takes: %s", body)
	x.Contains(body, `"enrol":["totp"]`, body)
}
