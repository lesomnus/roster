package login_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/internal/idptest"
	rstr "github.com/lesomnus/roster/rstr"
)

// TestAConnectionsKeptSecretIsSentToItsIssuerAtEachSignIn: a tenant whose
// provider is its own and wants a client secret is connected by its
// administrator, over the wire, with the secret; somebody signs in through it
// by the whole round trip, and the provider is sent that secret at the
// exchange. Replaced, the next sign-in sends the new one: it is asked of
// roster at each exchange and kept by nothing here.
func TestAConnectionsKeptSecretIsSentToItsIssuerAtEachSignIn(t *testing.T) {
	x := require.New(t)
	p := idptest.New(t, "login-app")
	p.Secret = "the-first-secret"
	p.Subject = "erin-at-okta"
	d := serve(t)
	d.identity(t, "okta", "erin-at-okta")

	connections := rstr.NewConnectionServiceClient(d.conn)
	v, err := connections.Add(d.ops, rstr.ConnectionAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.tenant(t).Bytes()}.Build(),
		Name:   "okta", Issuer: p.URL, ClientId: p.Audience, Scopes: []string{"email", "profile"},
		Secret: []byte("the-first-secret"),
	}.Build())
	x.NoError(err)
	x.Equal(rstr.SecretKept, v.GetSecretRef())

	signsIn := func(t *testing.T, challenge string) int {
		t.Helper()
		d.hydra.raise(challenge, "contoso-web")
		res := d.through(t, d.browser(t), challenge, "okta")

		return res.StatusCode
	}

	before := p.Exchanges.Load()
	x.Equal(http.StatusSeeOther, signsIn(t, "c1"), "the sign-in through a connection that keeps its secret did not finish")
	x.Equal(before+1, p.Exchanges.Load())
	subject, _ := d.hydra.told()
	x.Equal(d.who["contoso"].String(), subject)

	t.Run("and replaced, the next sign-in sends the new one", func(t *testing.T) {
		x := require.New(t)
		got, err := connections.Get(d.ops, rstr.ConnectionGetRequest_builder{
			Ref:    rstr.ConnectionRef_builder{Id: v.GetId()}.Build(),
			Select: rstr.ConnectionSelect_builder{DateUpdated: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)
		_, err = connections.Update(d.ops, rstr.ConnectionUpdateRequest_builder{
			Ref: rstr.ConnectionRef_builder{Id: v.GetId()}.Build(), DateUpdated: got.GetDateUpdated(),
			Secret: []byte("the-second-secret"),
		}.Build())
		x.NoError(err)

		p.Secret = "the-second-secret"
		x.Equal(http.StatusSeeOther, signsIn(t, "c2"), "the sign-in after the secret was replaced did not finish")
	})

	t.Run("and the provider refuses one it was not given", func(t *testing.T) {
		p.Secret = "a-secret-roster-was-never-given"
		require.NotEqual(t, http.StatusSeeOther, signsIn(t, "c3"), "the provider took a secret it did not issue, so this proves nothing")
	})
}
