package login_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/internal/ent/email"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/identity"
	"github.com/lesomnus/roster/internal/idptest"
	rstr "github.com/lesomnus/roster/rstr"
)

// Where a tenant says its domains' people sign in through their domain's
// connection only (`TenantConfig.routed_only`), what the Login App does with
// an arrival through another: refuses it before anything is written, and
// answers roster's refusals of it as a page rather than as its own failure.

// routedOnly says contoso's domains' people sign in through their domain's
// connection only, as the deployment writes it.
func (d *deployment) routedOnly(t *testing.T) {
	t.Helper()
	_, err := d.s.Ungated.Tenant().Patch(t.Context(), rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
		Config:           rstr.TenantConfig_builder{RoutedOnly: true}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(t, err)
}

// routedPerson is somebody of contoso with these addresses, each proved.
func (d *deployment) routedPerson(t *testing.T, alias string, addresses ...string) pdid.Id {
	t.Helper()
	x := require.New(t)
	who, err := d.s.Ungated.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(), Alias: alias,
	}.Build())
	x.NoError(err)
	for _, a := range addresses {
		v, err := d.s.Ungated.Email().Add(t.Context(), rstr.EmailAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: who.GetId()}.Build(), Address: a,
		}.Build())
		x.NoError(err)
		_, err = d.s.Ungated.Email().Patch(t.Context(), rstr.EmailPatchRequest_builder{
			Ref: rstr.EmailRef_builder{Id: v.GetId()}.Build(), DateVerified: timestamppb.Now(), DateUpdated: v.GetDateUpdated(),
		}.Build())
		x.NoError(err)
	}

	return idOf(t, who.GetId())
}

// TestAnArrivalThroughAnotherConnectionIsToldWhereTheirDomainSignsIn: three
// arrivals through GitHub of people whose domain's people sign in through
// entra, each refused and each answered `403` with a sentence naming entra.
//
//   - Somebody entered at the company's address, arriving with it verified:
//     the invitation matched, GitHub was linked to them, the address was
//     proved on GitHub's word, and then the sign-in went on (right: nothing
//     matched, linked, proved or left behind).
//   - A domain's person whose GitHub account is linked already, arriving with
//     an address elsewhere: `Accept` refuses them, which was `502`, *this login
//     is not working*.
//   - A domain's person matched by a proved address elsewhere: roster refuses
//     the first link, which was answered as *an administrator has to link it*.
func TestAnArrivalThroughAnotherConnectionIsToldWhereTheirDomainSignsIn(t *testing.T) {
	g, d := serveGitHub(t, arrives.Tenanted(rstr.TenantEnrol_TENANT_ENROL_EXPECTED))
	p := idptest.New(t, "login-app")
	d.connect(t, p, "entra")
	d.enrolDomain(t, "contoso.example", "entra")
	d.routedOnly(t)
	ctx := t.Context()

	refused := func(t *testing.T, challenge string) {
		t.Helper()
		x := require.New(t)
		d.hydra.raise(challenge, "contoso-web")
		res := d.through(t, d.browser(t), challenge, "github")
		x.Equal(http.StatusForbidden, res.StatusCode)
		said, err := io.ReadAll(res.Body)
		x.NoError(err)
		x.Contains(string(said), "through entra only")
		x.NotContains(string(said), "an administrator")
		_, rejected := d.hydra.said()
		x.False(rejected)
	}
	accounts := func(who pdid.Id) int {
		n, err := d.s.Ent.Identity.Query().Where(identity.HasHolderWith(holder.IdEQ(who.Uuid())), identity.DateErasedIsNil()).Count(ctx)
		require.NoError(t, err)

		return n
	}

	t.Run("entered at the company's address: not matched, linked, proved, nor left behind", func(t *testing.T) {
		x := require.New(t)
		octo := d.entered(t, "octo", "octocat@contoso.example")
		people, addresses := d.enrolPeople(t), d.s.Ent.Email.Query().CountX(ctx)

		refused(t, "c1")
		x.Zero(accounts(octo), "GitHub was linked to them")
		row, err := d.s.Ent.Email.Query().Where(email.AddressEQ("octocat@contoso.example"), email.DateErasedIsNil()).Only(ctx)
		x.NoError(err)
		x.Nil(row.DateVerified, "proved on GitHub's word")
		x.Equal(people, d.enrolPeople(t))
		x.Equal(addresses, d.s.Ent.Email.Query().CountX(ctx))
	})

	t.Run("linked already, with an address elsewhere: Accept's refusal is a page", func(t *testing.T) {
		dana := d.routedPerson(t, "dana", "dana@contoso.example")
		_, err := d.s.Ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: dana.Bytes()}.Build(), Provider: "github", Subject: "583231",
		}.Build())
		require.NoError(t, err)
		g.Emails = []map[string]any{{"email": "dana@elsewhere.example", "primary": true, "verified": true}}

		refused(t, "c2")

		_, err = d.s.Ent.Identity.Delete().Where(identity.SubjectEQ("583231")).Exec(ctx)
		require.NoError(t, err)
	})

	t.Run("matched by a proved address elsewhere: the first link's refusal is the same page", func(t *testing.T) {
		x := require.New(t)
		erik := d.routedPerson(t, "erik", "erik@contoso.example", "erik@elsewhere.example")
		g.Emails = []map[string]any{{"email": "erik@elsewhere.example", "primary": true, "verified": true}}

		refused(t, "c3")
		x.Zero(accounts(erik))
	})
}
