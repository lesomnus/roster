package account_test

import (
	"net/http"
	"testing"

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
