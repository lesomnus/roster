package login_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
)

// Recovery codes at the Login App (`TenantConfig.recovery_codes`, #760): a
// code at the second form stands where the app's would, a token says
// `recovery` in `amr`, and the `credentials` claim leaves the codes out.

// keepsRecoveryCodes says contoso's people may keep recovery codes, as the
// deployment writes it, and makes erin a set.
func (d *deployment) keepsRecoveryCodes(t *testing.T) []string {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	_, err := d.s.Ungated.Tenant().Patch(ctx, rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
		Config:           rstr.TenantConfig_builder{RecoveryCodes: true}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	res, err := d.s.Ungated.Credential().Enrol(ctx, rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
		Kind:   vouch.KindRecovery,
	}.Build())
	x.NoError(err)
	x.Len(res.GetCodes(), vouch.RecoveryCodes)

	return res.GetCodes()
}

// TestARecoveryCodeAtTheSecondFormIsSaidInAmrAndNotInCredentials: erin, with
// a password, an authenticator app and recovery codes, gives a code in place
// of the app's; Hydra is told `["password","recovery"]`, and the token's
// `credentials` says the password and the app and not the codes, which are
// asked of nobody.
func TestARecoveryCodeAtTheSecondFormIsSaidInAmrAndNotInCredentials(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	d.enrolTotp(t, t.Context(), d.who["contoso"])
	set := d.keepsRecoveryCodes(t)
	b := d.browser(t)

	d.hydra.raiseWith("c1", "contoso-web", "openid", "credentials")
	res := d.post(t, b, "/session", "c1", map[string]string{"alias": "erin", "password": password})
	res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	res = d.post(t, b, "/session/continue", "c1", map[string]string{"kind": vouch.KindRecovery, "secret": set[0]})
	res.Body.Close()
	x.Equal(http.StatusNoContent, res.StatusCode, "a recovery code did not finish the sign-in")
	res = d.post(t, b, "/accept", "c1", nil)
	res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	amr, ok := d.hydra.proved("c1")
	x.True(ok, "hydra was told nothing was proved")
	x.Equal([]string{vouch.KindPassword, vouch.KindRecovery}, amr)

	res, err := b.Get(d.app.URL + "/consent?consent_challenge=c1")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)
	_, claims := d.hydra.told()
	x.Equal([]any{vouch.KindPassword, vouch.KindTotp}, claims["credentials"], "the codes were said as something roster asks for")
}

// TestARecoveryCodeIsNotAskedByItself: `/again` takes no recovery code, for
// somebody it would ask their app of, and Hydra is told nothing.
func TestARecoveryCodeIsNotAskedByItself(t *testing.T) {
	x := require.New(t)
	d := serveAs(t, login.Skip, func(c *login.Config) { c.Remember = time.Hour })
	seed := d.enrolApp(t, d.who["contoso"], "phone")
	set := d.keepsRecoveryCodes(t)
	b := d.browser(t)
	d.withCode(t, b, "c1", seed)
	d.askedAgain("c2")

	res := d.post(t, b, "/again", "c2", map[string]string{"kind": vouch.KindRecovery, "secret": set[0]})
	res.Body.Close()
	x.Equal(http.StatusBadRequest, res.StatusCode)
	x.Empty(d.hydra.acceptedAs("c2"), "hydra was told somebody")
}
