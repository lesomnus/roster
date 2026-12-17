package login_test

import (
	"encoding/json"
	"fmt"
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

// typedAt posts the first form at a fresh challenge, as the page or a page of
// a deployment's own sends it, and answers the status and the body.
func (d *deployment) typedAt(t *testing.T, challenge string, body map[string]string) (int, string) {
	t.Helper()
	d.hydra.raise(challenge, "contoso-web")
	res := d.post(t, d.browser(t), "/session", challenge, body)
	defer res.Body.Close()
	said, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	return res.StatusCode, string(said)
}

// TestATypedAddressOfARoutedDomainIsToldWhereItsPeopleSignIn: where contoso
// says its domains' people sign in through their domain's connection only,
// and contoso.example routes to entra, an address at contoso.example typed at
// the form was taken to roster, which checked the password and answered a
// right one as a wrong one: `401`, *no*, and a failure counted against the
// person. Right: no secret checked, `VouchService` not asked, and `403` with
// where the domain's people sign in, the same for the right password, a wrong
// one and an address nobody holds -- since under that setting such an address
// signs nobody in by a secret whoever holds it, the answer is about the domain
// and says nothing the wrong secret's did not.
//
// An alias is not an address, and an address at a domain that names no
// connection is not routed: both go to roster as before. And a tenant that
// has not said it is asked nothing more: no `FrontService/WhereFrom`.
func TestATypedAddressOfARoutedDomainIsToldWhereItsPeopleSignIn(t *testing.T) {
	routed := func(t *testing.T, said bool) *deployment {
		t.Helper()
		x := require.New(t)
		d := serve(t)
		d.connect(t, idptest.New(t, "login-app"), "entra")
		d.enrolDomain(t, "contoso.example", "entra")
		d.enrolDomain(t, "plain.example", "")
		if said {
			d.routedOnly(t)
		}
		// dana is one of contoso.example's people; fern has an address at a
		// domain that names no connection, and is nobody's but her own.
		for alias, address := range map[string]string{"dana": "dana@contoso.example", "fern": "fern@plain.example"} {
			who := d.routedPerson(t, alias, address)
			_, err := d.s.Ungated.Credential().Set(t.Context(), rstr.CredentialSetRequest_builder{
				Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build(), Secret: []byte(password),
			}.Build())
			x.NoError(err)
		}

		return d
	}
	delegated := func(d *deployment) int { return d.askedOf(rstr.VouchService_Delegate_FullMethodName) }

	t.Run("an address at a routed domain: where its people sign in, and no secret checked", func(t *testing.T) {
		d := routed(t, true)
		for i, body := range []map[string]string{
			{"address": "dana@contoso.example", "password": password},
			{"address": "dana@contoso.example", "password": "not it"},
			{"address": "nobody@contoso.example", "password": password},
			// The page's one field, which an address is typed into.
			{"alias": "Dana@Contoso.example", "password": password},
		} {
			x := require.New(t)
			before := delegated(d)
			code, said := d.typedAt(t, fmt.Sprintf("r%d", i), body)
			x.Equal(http.StatusForbidden, code, "%v: %s", body, said)
			var v struct{ Said, Connection string }
			x.NoError(json.Unmarshal([]byte(said), &v), said)
			x.Equal("entra", v.Connection)
			x.Contains(v.Said, "people with an address at contoso.example sign in here through entra only")
			x.Equal(before, delegated(d), "VouchService was asked: %v", body)
		}
	})

	t.Run("an alias, and an address at a domain that names nothing: as before", func(t *testing.T) {
		x := require.New(t)
		d := routed(t, true)

		before := delegated(d)
		code, said := d.typedAt(t, "a1", map[string]string{"alias": "dana", "password": password})
		x.Equal(http.StatusUnauthorized, code, "a domain's person's password, by their alias: %s", said)
		x.Equal(before+1, delegated(d))

		code, said = d.typedAt(t, "a2", map[string]string{"address": "fern@plain.example", "password": password})
		x.Equal(http.StatusNoContent, code, said)
		x.Equal(before+2, delegated(d))
	})

	t.Run("a tenant that has not said it: nothing changes, and no WhereFrom", func(t *testing.T) {
		x := require.New(t)
		d := routed(t, false)
		where := d.askedOf(rstr.FrontService_WhereFrom_FullMethodName)
		code, said := d.typedAt(t, "n1", map[string]string{"address": "dana@contoso.example", "password": password})
		x.Equal(http.StatusNoContent, code, said)
		x.Equal(where, d.askedOf(rstr.FrontService_WhereFrom_FullMethodName))
	})
}
