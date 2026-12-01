package account_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
)

// TestATenantSaysWhoTheAccountAppMakesAPersonOf is the Login App's
// `TestATenantAtDomainsMakesWhomItsOwnDirectoryVouchesFor` at this front door,
// which is given the same policy from its own `account.enrol`: under a front
// door that enrols, contoso at `domains` takes a stranger its own connection
// vouches for at its own domain, through the read this app's role holds for it
// (`FrontService/WhereFrom`), and nobody else; and contoso at `expected`
// takes no stranger at all.
func TestATenantSaysWhoTheAccountAppMakesAPersonOf(t *testing.T) {
	says := func(t *testing.T, d *deployment, v rstr.TenantEnrol) {
		t.Helper()
		_, err := d.ungated.Tenant().Patch(t.Context(), rstr.TenantPatchRequest_builder{
			Ref:              rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
			Config:           rstr.TenantConfig_builder{Enrol: v}.Build(),
			DateUpdatedForce: proto.Bool(true),
		}.Build())
		require.NoError(t, err)
		_, err = d.ungated.MailDomain().Add(t.Context(), rstr.MailDomainAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(), Name: "contoso.com", Provider: "example",
		}.Build())
		require.NoError(t, err)
	}
	signIn := func(t *testing.T, d *deployment, subject, address string) (int, string) {
		t.Helper()
		d.idp.Subject = subject
		d.idp.Claims = map[string]any{"email": address, "email_verified": true, "name": "New Comer"}

		b := d.browser(t, "contoso.test")
		code, body := b.do(t, http.MethodGet, "/login?connection=example", "", nil)
		if code != http.StatusOK {
			return code, body
		}

		return b.rpc(t, "/roster.MeService/Get", `{}`)
	}

	t.Run("domains: its own, through the connection its domain names", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Tenanted(rstr.TenantEnrol_TENANT_ENROL_ENROLLING))
		says(t, d, rstr.TenantEnrol_TENANT_ENROL_DOMAINS)

		code, body := signIn(t, d, "7777", "newcomer@contoso.com")
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, `"newcomer"`)
	})

	t.Run("domains: and nobody at another domain", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Tenanted(rstr.TenantEnrol_TENANT_ENROL_ENROLLING))
		says(t, d, rstr.TenantEnrol_TENANT_ENROL_DOMAINS)

		code, body := signIn(t, d, "7778", "stranger@elsewhere.com")
		x.Equal(http.StatusForbidden, code, body)
	})

	t.Run("expected: no stranger, under a front door that enrols", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Tenanted(rstr.TenantEnrol_TENANT_ENROL_ENROLLING))
		says(t, d, rstr.TenantEnrol_TENANT_ENROL_EXPECTED)

		code, body := signIn(t, d, "7779", "newcomer@contoso.com")
		x.Equal(http.StatusForbidden, code, body)
	})

	t.Run("enrolling: still no stranger, under a front door at expected", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Tenanted(rstr.TenantEnrol_TENANT_ENROL_EXPECTED))
		says(t, d, rstr.TenantEnrol_TENANT_ENROL_ENROLLING)

		code, body := signIn(t, d, "7780", "newcomer@contoso.com")
		x.Equal(http.StatusForbidden, code, body)
	})
}
