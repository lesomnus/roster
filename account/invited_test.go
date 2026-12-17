package account_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// invitedBy is an invitation for a person entered into `tenant` with the role
// `everything`, minted by an administrator of it over the wire, and the line
// whoever delivers it writes: `<front door>/invited?at=<tenant id>&token=<token>`.
func invitedBy(t *testing.T, d *deployment, tenant pdid.Id, alias, address string) ([]byte, string) {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	at := rstr.TenantRef_builder{Id: tenant.Bytes()}.Build()

	everything, err := d.ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: at, Alias: "everything-" + alias, Methods: []string{"/roster.*/*"},
	}.Build())
	x.NoError(err)
	bind := func(who []byte) {
		_, err := d.ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
			Role: rstr.RoleRef_builder{Id: everything.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: who}.Build(),
		}.Build())
		x.NoError(err)
	}

	// The administrator, with a key of their own.
	head, err := d.ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "head-" + alias}.Build())
	x.NoError(err)
	bind(head.GetId())
	token, sum, err := keys.Mint(keys.PrefixTenant)
	x.NoError(err)
	_, err = d.ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: head.GetId()}.Build(), Alias: "head", Secret: sum, Methods: []string{"/roster.*/*"},
	}.Build())
	x.NoError(err)

	// Whom they put in: a row, a role and an address, and no way in.
	who, err := d.ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: alias}.Build())
	x.NoError(err)
	bind(who.GetId())
	_, err = d.ungated.Email().Add(ctx, rstr.EmailAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: who.GetId()}.Build(), Address: address,
	}.Build())
	x.NoError(err)

	conn, err := grpc.NewClient(d.grpc, grpc.WithTransportCredentials(insecure.NewCredentials()))
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })
	v, err := rstr.NewHolderServiceClient(conn).Invite(
		metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token),
		rstr.HolderInviteRequest_builder{Ref: rstr.HolderRef_builder{Id: who.GetId()}.Build()}.Build())
	x.NoError(err)

	return who.GetId(), d.app.URL + "/invited?" + url.Values{"at": {tenant.String()}, "token": {v.GetToken()}}.Encode()
}

// TestSomebodyInvitedConnectsAnAccountAndSignsInWithIt: an administrator
// entered with `everything` -- whom a front door links to no account, since
// they hold more than it does -- is let in by the link, connects an account
// at a provider whose address is not the one entered, and signs in with it
// afterwards; and the link is dead from then on.
func TestSomebodyInvitedConnectsAnAccountAndSignsInWithIt(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	gavin, link := invitedBy(t, d, d.contoso, "gavin", "gavin@hooli.example")

	b := d.browser(t, "contoso.test")

	// Its page asks, and spends nothing.
	u, err := url.Parse(link)
	x.NoError(err)
	code, page := b.do(t, http.MethodGet, u.RequestURI(), "", nil)
	x.Equal(http.StatusOK, code, page)
	x.Contains(page, "You are invited")
	code, _ = b.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusUnauthorized, code, "the page of an invitation signed somebody in")

	// Answered, it signs them in and lands on the account page.
	code, page = b.spend(t, link)
	x.Equal(http.StatusOK, code, page)
	x.Equal("home", page, "an invitation did not land on the account page")
	code, body := b.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"gavin"`)

	// An account whose address is not the one entered.
	d.idp.Subject = "gavin-at-the-directory"
	d.idp.Claims = map[string]any{"email": "gavin.b@example.com", "email_verified": true}
	code, to := b.landed(t, http.MethodPost, "/ways?connection=example")
	x.Equal(http.StatusOK, code, to)
	x.Contains(to, "link=ok", "somebody invited could not connect an account: %s", to)

	// Dead now that they have a way in.
	code, _ = d.browser(t, "contoso.test").spend(t, link)
	x.Equal(http.StatusNotFound, code, "an invitation outlived their first way in")

	// And the account signs them in.
	again := d.browser(t, "contoso.test")
	code, _ = again.do(t, http.MethodGet, "/login?connection=example", "", nil)
	x.Equal(http.StatusOK, code)
	code, body = again.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"`+std(gavin)+`"`, "the account they connected does not sign them in: %s", body)
}

// TestSomebodyInvitedToATenantWithPasswordsSetsOne: the same, at a tenant whose
// people have passwords -- the link signs them in fresh enough to set a first
// one of their own, which signs them in afterwards.
func TestSomebodyInvitedToATenantWithPasswordsSetsOne(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	russ, link := invitedBy(t, d, d.fabrikam, "russ", "russ@fabrikam.com")

	b := d.browser(t, "fabrikam.test")
	code, page := b.spend(t, link)
	x.Equal(http.StatusOK, code, page)

	// Opened again on another device before they have a way in: good.
	code, _ = d.browser(t, "fabrikam.test").spend(t, link)
	x.Equal(http.StatusOK, code, "an invitation was good once only")

	code, body := b.rpc(t, "/roster.CredentialService/Set",
		`{"holder":{"id":"`+std(russ)+`"},"secret":"`+std([]byte("a password russ chose himself"))+`"}`)
	x.Equal(http.StatusOK, code, "somebody invited could not set a first password: %s", body)

	code, _ = d.browser(t, "fabrikam.test").spend(t, link)
	x.Equal(http.StatusNotFound, code, "an invitation outlived their password")

	code, _ = d.browser(t, "fabrikam.test").do(t, http.MethodPost, "/session",
		`{"alias":"russ","password":"a password russ chose himself"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusNoContent, code, "the password they set does not sign them in")
}
