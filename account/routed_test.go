package account_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/internal/ent/email"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/identity"
	rstr "github.com/lesomnus/roster/rstr"
)

// TestAnArrivalThroughAnotherConnectionIsToldWhereTheirDomainSignsInHereToo
// is the Login App's
// `TestAnArrivalThroughAnotherConnectionIsToldWhereTheirDomainSignsIn` at the
// other front door, and its *connect*. Where contoso says its domains' people
// sign in through their domain's connection only, and contoso.com routes to
// `example`:
//
//   - somebody entered at contoso.com, arriving through `other` with it
//     verified, was matched, linked and their address proved on `other`'s
//     word (right: `403`, naming `example`, and nothing written);
//   - a domain's person whose `other` account is linked was refused by
//     `Accept`, answered `500`, *cannot sign in*;
//   - one matched by a proved address elsewhere had their first link refused,
//     answered as *an administrator has to link it*;
//   - and *connect* at `other` came back as `link=error`, *could not be added*
//     (right: a word of its own, `routed`).
func TestAnArrivalThroughAnotherConnectionIsToldWhereTheirDomainSignsInHereToo(t *testing.T) {
	d := serve(t, account.Expected())
	ctx := t.Context()
	at := rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build()
	_, err := d.ungated.MailDomain().Add(ctx, rstr.MailDomainAddRequest_builder{Tenant: at, Name: "contoso.com", Provider: "example"}.Build())
	require.NoError(t, err)
	_, err = d.ungated.Tenant().Patch(ctx, rstr.TenantPatchRequest_builder{
		Ref: at, Config: rstr.TenantConfig_builder{RoutedOnly: true}.Build(), DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(t, err)
	proved(t, d, d.erin, "erin@contoso.com")

	person := func(alias string, addresses ...string) []byte {
		t.Helper()
		who, err := d.ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: alias}.Build())
		require.NoError(t, err)
		for _, a := range addresses {
			proved(t, d, who.GetId(), a)
		}

		return who.GetId()
	}
	accounts := func(who []byte) int {
		n, err := d.s.Ent.Identity.Query().Where(identity.HasHolderWith(holder.IdEQ(mustUuid(t, who).Uuid())), identity.DateErasedIsNil()).Count(ctx)
		require.NoError(t, err)

		return n
	}
	refused := func(t *testing.T) {
		t.Helper()
		x := require.New(t)
		code, body := d.browser(t, "contoso.test").do(t, http.MethodGet, "/login?connection=other", "", nil)
		x.Equal(http.StatusForbidden, code, "a refusal was answered as the app's own failure: %s", body)
		x.Contains(body, "through example only")
		x.NotContains(body, "an administrator")
	}

	t.Run("connect at another connection, a word of its own", func(t *testing.T) {
		x := require.New(t)
		d.idp.Subject = "3001"
		d.idp.Claims = map[string]any{"email": "erin@contoso.com", "email_verified": true}
		b := d.browser(t, "contoso.test")
		code, _ := b.do(t, http.MethodGet, "/login?connection=example", "", nil)
		x.Equal(http.StatusOK, code)

		d.idp.Subject = "3010"
		d.idp.Claims = map[string]any{"email": "erin@elsewhere.com", "email_verified": true}
		code, to := b.landed(t, http.MethodPost, "/ways?connection=other")
		x.Equal(http.StatusOK, code, to)
		x.Contains(to, "link=routed", "the page was not told why: %s", to)
		x.Equal(1, accounts(d.erin))
	})

	t.Run("entered at the domain: not matched, linked, proved, nor left behind", func(t *testing.T) {
		x := require.New(t)
		dana, err := d.ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "dana"}.Build())
		x.NoError(err)
		_, err = d.ungated.Email().Add(ctx, rstr.EmailAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: dana.GetId()}.Build(), Address: "dana@contoso.com",
		}.Build())
		x.NoError(err)
		people, addresses := d.people(t), d.s.Ent.Email.Query().CountX(ctx)

		d.idp.Subject = "3011"
		d.idp.Claims = map[string]any{"email": "dana@contoso.com", "email_verified": true}
		refused(t)
		x.Zero(accounts(dana.GetId()))
		row, err := d.s.Ent.Email.Query().Where(email.AddressEQ("dana@contoso.com"), email.DateErasedIsNil()).Only(ctx)
		x.NoError(err)
		x.Nil(row.DateVerified)
		x.Equal(people, d.people(t))
		x.Equal(addresses, d.s.Ent.Email.Query().CountX(ctx))
	})

	t.Run("linked already: Accept's refusal is a page", func(t *testing.T) {
		_, err := d.ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: d.erin}.Build(), Provider: "other", Subject: "3012",
		}.Build())
		require.NoError(t, err)
		d.idp.Subject = "3012"
		d.idp.Claims = map[string]any{"email": "erin@elsewhere.com", "email_verified": true}
		refused(t)
	})

	t.Run("matched by a proved address elsewhere: the first link's refusal is the same page", func(t *testing.T) {
		fay := person("fay", "fay@contoso.com", "fay@elsewhere.com")
		d.idp.Subject = "3013"
		d.idp.Claims = map[string]any{"email": "fay@elsewhere.com", "email_verified": true}
		refused(t)
		require.Zero(t, accounts(fay))
	})
}

// TestARecoveryForAnAddressOfARoutedDomainSaysWhereItsPeopleSignIn: where
// contoso says its domains' people sign in through their domain's connection
// only, and contoso.com routes to `example`, the recovery form answered `202`
// for an address there and mailed its holder a link that roster refuses where
// it is redeemed -- a dead link, and nothing said of why. Right: nothing
// mailed, no link minted, and `403` with where the domain's people sign in,
// the same for an address somebody holds and one nobody does: under that
// setting such an address signs nobody in by a secret, whoever holds it, so the
// answer is about the domain.
//
// An address at a domain that names no connection is answered as before, and
// a tenant that has not said it is asked nothing more: no
// `FrontService/WhereFrom`.
func TestARecoveryForAnAddressOfARoutedDomainSaysWhereItsPeopleSignIn(t *testing.T) {

	t.Run("an address at a routed domain: nothing mailed, and where its people sign in", func(t *testing.T) {
		x := require.New(t)
		d := routedAccount(t, true)
		b := d.browser(t, "contoso.test")
		before := d.links(t)
		for _, address := range []string{"erin@contoso.com", "nobody@contoso.com"} {
			code, _, body := b.asks(t, "/recover", `{"address":"`+address+`"}`)
			x.Equal(http.StatusForbidden, code, body)
			x.Contains(body, "people with an address at contoso.com sign in here through example only")
		}
		x.Never(func() bool { return d.count("erin@contoso.com") > 0 }, 300*time.Millisecond, 20*time.Millisecond,
			"a link went out that is refused where it is redeemed")
		x.Equal(before, d.links(t))
	})

	t.Run("an address at a domain that names nothing: as before", func(t *testing.T) {
		x := require.New(t)
		d := routedAccount(t, true)
		code, _, body := d.browser(t, "contoso.test").asks(t, "/recover", `{"address":"gus@plain.com"}`)
		x.Equal(http.StatusAccepted, code, body)
		x.Eventually(func() bool { return d.count("gus@plain.com") == 1 }, 5*time.Second, 20*time.Millisecond)
	})

	t.Run("a tenant that has not said it: as before, and no WhereFrom", func(t *testing.T) {
		x := require.New(t)
		d := routedAccount(t, false)
		where := len(d.askedOf(rstr.FrontService_WhereFrom_FullMethodName))
		code, _, body := d.browser(t, "contoso.test").asks(t, "/recover", `{"address":"erin@contoso.com"}`)
		x.Equal(http.StatusAccepted, code, body)
		x.Eventually(func() bool { return d.count("erin@contoso.com") == 1 }, 5*time.Second, 20*time.Millisecond)
		x.Len(d.askedOf(rstr.FrontService_WhereFrom_FullMethodName), where)
	})
}

// routedAccount is contoso with contoso.com routed to `example` and plain.com
// to nothing, erin proved at contoso.com and gus at plain.com, each with a
// password, and contoso saying `routed_only` where `said`.
func routedAccount(t *testing.T, said bool) *deployment {
	t.Helper()
	x := require.New(t)
	d := serve(t, account.Invited())
	ctx := t.Context()
	at := rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build()
	for name, provider := range map[string]string{"contoso.com": "example", "plain.com": ""} {
		_, err := d.ungated.MailDomain().Add(ctx, rstr.MailDomainAddRequest_builder{Tenant: at, Name: name, Provider: provider}.Build())
		x.NoError(err)
	}
	if said {
		_, err := d.ungated.Tenant().Patch(ctx, rstr.TenantPatchRequest_builder{
			Ref: at, Config: rstr.TenantConfig_builder{RoutedOnly: true}.Build(), DateUpdatedForce: proto.Bool(true),
		}.Build())
		x.NoError(err)
	}
	proved(t, d, d.erin, "erin@contoso.com")
	gus, err := d.ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "gus"}.Build())
	x.NoError(err)
	proved(t, d, gus.GetId(), "gus@plain.com")
	for _, who := range [][]byte{d.erin, gus.GetId()} {
		_, err = d.ungated.Credential().Set(ctx, rstr.CredentialSetRequest_builder{
			Holder: rstr.HolderRef_builder{Id: who}.Build(), Secret: []byte(routedSecret),
		}.Build())
		x.NoError(err)
	}

	return d
}

// routedSecret is erin's and gus's password here.
const routedSecret = "correct horse battery staple"

// TestATypedAddressOfARoutedDomainIsToldWhereItsPeopleSignInHereToo is the
// Login App's `TestATypedAddressOfARoutedDomainIsToldWhereItsPeopleSignIn` at
// the account app's form: an address at contoso.com, with the right password,
// a wrong one, or held by nobody, was taken to roster and answered `401`, the
// right password counted as a wrong one. Right: `403` with where its people
// sign in and `VouchService` not asked. The page sends what has an `@` as
// `address`, which signs in by a proved address at a domain that names
// nothing (gus); an alias is answered as before; and a tenant that has not
// said it asks no `FrontService/WhereFrom` at the form.
func TestATypedAddressOfARoutedDomainIsToldWhereItsPeopleSignInHereToo(t *testing.T) {
	delegated := func(d *deployment) int { return len(d.askedOf(rstr.VouchService_Delegate_FullMethodName)) }

	t.Run("an address at a routed domain: where its people sign in, and no secret checked", func(t *testing.T) {
		x := require.New(t)
		d := routedAccount(t, true)
		b := d.browser(t, "contoso.test")
		for _, body := range []string{
			`{"address":"erin@contoso.com","password":"` + routedSecret + `"}`,
			`{"address":"erin@contoso.com","password":"not it"}`,
			`{"address":"nobody@contoso.com","password":"` + routedSecret + `"}`,
			// A page of a deployment's own that sends what was typed as `alias`.
			`{"alias":"Erin@Contoso.com","password":"` + routedSecret + `"}`,
		} {
			before := delegated(d)
			code, _, said := b.asks(t, "/session", body)
			x.Equal(http.StatusForbidden, code, "%s: %s", body, said)
			var v struct{ Said, Connection string }
			x.NoError(json.Unmarshal([]byte(said), &v), said)
			x.Equal("example", v.Connection)
			x.Contains(v.Said, "people with an address at contoso.com sign in here through example only")
			x.Equal(before, delegated(d), "VouchService was asked: %s", body)
		}
	})

	t.Run("an alias, and an address at a domain that names nothing: as before", func(t *testing.T) {
		x := require.New(t)
		d := routedAccount(t, true)
		before := delegated(d)
		code, _, said := d.browser(t, "contoso.test").asks(t, "/session", `{"alias":"erin","password":"`+routedSecret+`"}`)
		x.Equal(http.StatusUnauthorized, code, "a domain's person's password, by their alias: %s", said)
		code, _, said = d.browser(t, "contoso.test").asks(t, "/session", `{"address":"gus@plain.com","password":"`+routedSecret+`"}`)
		x.Equal(http.StatusNoContent, code, said)
		x.Equal(before+2, delegated(d))
	})

	t.Run("a tenant that has not said it: nothing changes, and no WhereFrom", func(t *testing.T) {
		x := require.New(t)
		d := routedAccount(t, false)
		b := d.browser(t, "contoso.test")
		// The name resolved first, as the page's own load does.
		code, _ := b.do(t, http.MethodGet, "/providers", "", nil)
		x.Equal(http.StatusOK, code)
		where := len(d.askedOf(rstr.FrontService_WhereFrom_FullMethodName))
		code, _, said := b.asks(t, "/session", `{"address":"erin@contoso.com","password":"`+routedSecret+`"}`)
		x.Equal(http.StatusNoContent, code, said)
		x.Len(d.askedOf(rstr.FrontService_WhereFrom_FullMethodName), where)
	})
}
