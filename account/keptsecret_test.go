package account_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// TestAConnectionsKeptSecretIsSentToItsIssuerHereToo: the account app is the
// other front door, and `arrives` does it for both. contoso's administrator
// connects a provider that wants a client secret, over the wire, with the
// secret; erin signs in through it here by the whole round trip, and the
// provider is sent that secret at the exchange. Replaced, the next sign-in
// sends the new one.
func TestAConnectionsKeptSecretIsSentToItsIssuerHereToo(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	ctx := t.Context()

	// The administrator `cmd.Seed` made, with a key of their own.
	admin, err := d.ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(), Alias: proto.String("admin"),
		}.Build()}.Build(),
		Select: rstr.HolderSelect_builder{}.Build(),
	}.Build())
	x.NoError(err)
	token, sum, err := keys.Mint(keys.PrefixTenant)
	x.NoError(err)
	_, err = d.ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: admin.GetId()}.Build(), Alias: "console", Secret: sum,
		Methods: []string{"/roster.*/*"},
	}.Build())
	x.NoError(err)
	conn, err := grpc.NewClient(d.grpc, grpc.WithTransportCredentials(insecure.NewCredentials()))
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })
	as := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)

	connections := rstr.NewConnectionServiceClient(conn)
	v, err := connections.Add(as, rstr.ConnectionAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
		Name:   "okta", Issuer: d.idp.URL, ClientId: clientId, Scopes: []string{"email"},
		Secret: []byte("the-first-secret"),
	}.Build())
	x.NoError(err)
	x.Equal(rstr.SecretKept, v.GetSecretRef())

	_, err = d.ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.erin}.Build(), Provider: "okta", Subject: "erin-at-okta",
	}.Build())
	x.NoError(err)
	d.idp.Subject = "erin-at-okta"
	d.idp.Claims = map[string]any{"email": "erin@contoso.com", "email_verified": true}
	d.idp.Secret = "the-first-secret"

	signsIn := func(t *testing.T) bool {
		t.Helper()
		b := d.browser(t, "contoso.test")
		code, _ := b.do(t, http.MethodGet, "/login?connection=okta", "", nil)
		if code != http.StatusOK {
			return false
		}
		code, body := b.rpc(t, "/roster.MeService/Get", `{}`)

		return code == http.StatusOK && len(body) > 0
	}

	before := d.idp.Exchanges.Load()
	x.True(signsIn(t), "erin did not sign in through a connection that keeps its secret")
	x.Equal(before+1, d.idp.Exchanges.Load())

	t.Run("and replaced, the next sign-in sends the new one", func(t *testing.T) {
		x := require.New(t)
		got, err := connections.Get(as, rstr.ConnectionGetRequest_builder{
			Ref:    rstr.ConnectionRef_builder{Id: v.GetId()}.Build(),
			Select: rstr.ConnectionSelect_builder{DateUpdated: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)
		_, err = connections.Update(as, rstr.ConnectionUpdateRequest_builder{
			Ref: rstr.ConnectionRef_builder{Id: v.GetId()}.Build(), DateUpdated: got.GetDateUpdated(),
			Secret: []byte("the-second-secret"),
		}.Build())
		x.NoError(err)

		d.idp.Secret = "the-second-secret"
		x.True(signsIn(t), "erin did not sign in after the secret was replaced")
	})

	t.Run("and the provider refuses one it was not given", func(t *testing.T) {
		d.idp.Secret = "a-secret-roster-was-never-given"
		require.False(t, signsIn(t), "the provider took a secret it did not issue, so this proves nothing")
	})
}
