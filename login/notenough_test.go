package login_test

import (
	"encoding/base32"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
)

// Where a tenant says a password is no way in on its own
// (`TenantConfig.second_factor`, #760), what the Login App does for somebody
// with no second factor: tells Hydra nobody until an authenticator app is set
// up in that sign-in and its first code answered.

// asksASecondFactor says contoso's people need a second factor beside a
// password, as the deployment writes it.
func (d *deployment) asksASecondFactor(t *testing.T) {
	t.Helper()
	_, err := d.s.Ungated.Tenant().Patch(t.Context(), rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
		Config:           rstr.TenantConfig_builder{SecondFactor: true}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(t, err)
}

// setUp is `POST /session/enrol` at a challenge, and its answer where it was
// 200.
func (d *deployment) setUp(t *testing.T, b *http.Client, challenge string) (int, []byte) {
	t.Helper()
	x := require.New(t)

	res := d.post(t, b, "/session/enrol", challenge, map[string]string{"kind": vouch.KindTotp})
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return res.StatusCode, nil
	}

	var v struct {
		Seed    string `json:"seed"`
		Uri     string `json:"uri"`
		Factors []struct {
			Kind string `json:"kind"`
		} `json:"factors"`
	}
	x.NoError(json.NewDecoder(res.Body).Decode(&v))
	x.Contains(v.Uri, "otpauth://totp/", "the set-up carries no address for an app to scan")
	x.Len(v.Factors, 1)
	x.Equal(vouch.KindTotp, v.Factors[0].Kind)
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(v.Seed)
	x.NoError(err)

	return res.StatusCode, seed
}

// TestHydraIsToldNobodyUntilTheSetUpsCodeIsAnswered: erin has a password and
// nothing else, in a tenant that says that is not enough. Her password is
// half of a sign-in that offers nothing and says what may be set up; the
// set-up answers a seed; Hydra is told nobody until its first code is
// answered, and then erin, having proved both.
func TestHydraIsToldNobodyUntilTheSetUpsCodeIsAnswered(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	d.asksASecondFactor(t)
	b := d.browser(t)
	d.hydra.raise("n1", "contoso-web")

	res := d.post(t, b, "/session", "n1", map[string]string{"alias": "erin", "password": password})
	defer res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode, "a password alone finished a sign-in the tenant says it may not")
	var half struct {
		Satisfied []string `json:"satisfied"`
		Available []string `json:"available"`
		Enrol     []string `json:"enrol"`
	}
	x.NoError(json.NewDecoder(res.Body).Decode(&half))
	x.Equal([]string{vouch.KindPassword}, half.Satisfied)
	x.Empty(half.Available)
	x.Equal([]string{vouch.KindTotp}, half.Enrol)

	accept := d.post(t, b, "/accept", "n1", nil)
	accept.Body.Close()
	x.Equal(http.StatusUnauthorized, accept.StatusCode, "a password alone was accepted")

	code, seed := d.setUp(t, b, "n1")
	x.Equal(http.StatusOK, code)

	accept = d.post(t, b, "/accept", "n1", nil)
	accept.Body.Close()
	x.Equal(http.StatusUnauthorized, accept.StatusCode, "a set-up nobody proved was accepted")
	x.Empty(d.hydra.acceptedAs("n1"), "hydra was told somebody before the code")

	res = d.post(t, b, "/session/continue", "n1", map[string]string{
		"kind": vouch.KindTotp, "secret": vouch.CodeAt(seed, time.Now().Unix()/30),
	})
	res.Body.Close()
	x.Equal(http.StatusNoContent, res.StatusCode, "the set-up's first code was refused")

	accept = d.post(t, b, "/accept", "n1", nil)
	accept.Body.Close()
	x.Equal(http.StatusOK, accept.StatusCode)
	x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs("n1"))
	amr, ok := d.hydra.proved("n1")
	x.True(ok)
	x.Equal([]string{vouch.KindPassword, vouch.KindTotp}, amr)
}

// TestASetUpIsAskedOnlyInAnAttemptThatOffersOne: `/session/enrol` with no
// half session, with a signed-in one, and from another origin is refused,
// and the attempt it did not belong to is unmoved.
func TestASetUpIsAskedOnlyInAnAttemptThatOffersOne(t *testing.T) {
	x := require.New(t)
	d := serve(t)

	t.Run("no half session", func(t *testing.T) {
		b := d.browser(t)
		d.hydra.raise("n2", "contoso-web")
		code, _ := d.setUp(t, b, "n2")
		x.Equal(http.StatusUnauthorized, code)
	})

	t.Run("a signed-in session", func(t *testing.T) {
		b := d.browser(t)
		d.hydra.raise("n3", "contoso-web")
		_, status := d.signIn(t, b, "n3", "erin", password)
		x.Equal(http.StatusOK, status)
		code, _ := d.setUp(t, b, "n3")
		x.Equal(http.StatusUnauthorized, code)
	})

	t.Run("another origin", func(t *testing.T) {
		d.asksASecondFactor(t)
		b := d.browser(t)
		d.hydra.raise("n4", "contoso-web")
		res := d.post(t, b, "/session", "n4", map[string]string{"alias": "erin", "password": password})
		res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)

		res = d.ask(t, b, http.MethodPost, "/session/enrol?login_challenge=n4", "text/plain", `{"kind":"totp"}`,
			from("cross-site", "https://elsewhere.example"))
		x.Equal(http.StatusForbidden, res.StatusCode)

		// The attempt is still there for the page's own set-up.
		code, _ := d.setUp(t, b, "n4")
		x.Equal(http.StatusOK, code)
	})
}

// TestADoorWhoseRoleDoesNotHoldEnrolSetsNothingUp: a Login App whose role in
// a tenant has `VouchService/Verify` and not `Enrol` answers the set-up 403,
// which the page draws as a second factor that cannot be offered here, and
// Hydra is told nobody.
func TestADoorWhoseRoleDoesNotHoldEnrolSetsNothingUp(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	d := serve(t)
	d.asksASecondFactor(t)

	role, err := d.s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
		Ref: rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{
			Tenant: rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(), Alias: proto.String("front-door"),
		}.Build()}.Build(),
		Select: rstr.RoleSelect_builder{Methods: proto.Bool(true), DateUpdated: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.Contains(role.GetMethods(), rstr.VouchService_Enrol_FullMethodName)
	_, err = d.s.Ungated.Role().Patch(ctx, rstr.RolePatchRequest_builder{
		Ref: rstr.RoleRef_builder{Id: role.GetId()}.Build(),
		Methods: slices.DeleteFunc(slices.Clone(role.GetMethods()), func(m string) bool {
			return m == rstr.VouchService_Enrol_FullMethodName
		}),
		DateUpdated: role.GetDateUpdated(),
	}.Build())
	x.NoError(err)

	b := d.browser(t)
	d.hydra.raise("n5", "contoso-web")
	res := d.post(t, b, "/session", "n5", map[string]string{"alias": "erin", "password": password})
	res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)

	code, _ := d.setUp(t, b, "n5")
	x.Equal(http.StatusForbidden, code)
	accept := d.post(t, b, "/accept", "n5", nil)
	accept.Body.Close()
	x.Equal(http.StatusUnauthorized, accept.StatusCode)
	x.Empty(d.hydra.acceptedAs("n5"), "hydra was told somebody")
}
