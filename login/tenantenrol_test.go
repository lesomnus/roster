package login_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/internal/idptest"
	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
)

// A tenant says who a sign-in through a provider may make a person of in it
// (`TenantConfig.enrol`), under the front door's own `login.enrol`, which it
// narrows and never widens (`arrives.Tenanted`).

// enrolSays writes what contoso says of who a sign-in makes a person of, as the
// deployment writes it.
func (d *deployment) enrolSays(t *testing.T, v rstr.TenantEnrol) {
	t.Helper()
	_, err := d.s.Ungated.Tenant().Patch(t.Context(), rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
		Config:           rstr.TenantConfig_builder{Enrol: v}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(t, err)
}

// enrolDomain is a mail domain of contoso's, routed to a connection or to none.
func (d *deployment) enrolDomain(t *testing.T, name, provider string) {
	t.Helper()
	_, err := d.s.Ungated.MailDomain().Add(t.Context(), rstr.MailDomainAddRequest_builder{
		Tenant:   rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
		Name:     name,
		Provider: provider,
	}.Build())
	require.NoError(t, err)
}

// enrolPeople is how many people contoso has: whether a sign-in made one.
func (d *deployment) enrolPeople(t *testing.T) int {
	t.Helper()
	vs, err := d.s.Ungated.Holder().List(t.Context(), rstr.HolderListRequest_builder{
		Filters: []*rstr.HolderFilter{rstr.HolderFilter_builder{
			Tenant: rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
		}.Build()},
		Size: 100,
	}.Build())
	require.NoError(t, err)

	return len(vs.GetItems())
}

// TestATenantAtDomainsMakesWhomItsOwnDirectoryVouchesFor is the setting the
// owner asked for: at a sign-in through a provider, the tenant's own addresses
// just get in, and anybody else is refused unless they were entered.
//
// *Its own* is the three things together: the provider says the address is
// verified, its domain is one of the tenant's, and that domain names the
// connection they came through. GitHub verifying that somebody reads a
// mailbox at contoso's domain is GitHub's word and not contoso's directory's,
// and made a person under `enrolling`; under `domains` it makes nobody.
func TestATenantAtDomainsMakesWhomItsOwnDirectoryVouchesFor(t *testing.T) {
	_, d := serveGitHub(t, arrives.Tenanted(rstr.TenantEnrol_TENANT_ENROL_ENROLLING))
	p := idptest.New(t, "login-app")
	d.connect(t, p, "entra")
	d.enrolSays(t, rstr.TenantEnrol_TENANT_ENROL_DOMAINS)
	d.enrolDomain(t, "contoso.example", "entra")
	d.enrolDomain(t, "fabrikam.example", "")

	t.Run("verified, at the domain, through its connection: made and signed in", func(t *testing.T) {
		x := require.New(t)
		p.Subject = "dana-at-entra"
		p.Claims = map[string]any{"email": "dana@contoso.example", "email_verified": true, "name": "Dana"}
		d.hydra.raise("c1", "contoso-web")

		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)

		who, err := d.s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
			Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
				Tenant: rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
				Alias:  proto.String("dana"),
			}.Build()}.Build(),
		}.Build())
		x.NoError(err)
		subject, _ := d.hydra.told()
		x.Equal(idOf(t, who.GetId()).String(), subject)
	})

	refused := func(t *testing.T, challenge, connection string) {
		t.Helper()
		x := require.New(t)
		before := d.enrolPeople(t)
		d.hydra.raise(challenge, "contoso-web")

		res := d.through(t, d.browser(t), challenge, connection)
		x.Equal(http.StatusForbidden, res.StatusCode)
		x.Equal(before, d.enrolPeople(t), "somebody was made")
	}

	t.Run("through another connection, verified at the domain: uninvited", func(t *testing.T) {
		// serveGitHub's account: octocat@contoso.example, primary and
		// verified.
		refused(t, "c2", "github")
	})

	t.Run("an address the provider did not verify: uninvited", func(t *testing.T) {
		p.Subject = "eve-at-entra"
		p.Claims = map[string]any{"email": "eve@contoso.example"}
		refused(t, "c3", "entra")
	})

	t.Run("an address at another domain: uninvited", func(t *testing.T) {
		p.Subject = "mallory-at-entra"
		p.Claims = map[string]any{"email": "mallory@elsewhere.example", "email_verified": true}
		refused(t, "c4", "entra")
	})

	t.Run("a mail domain that routes nowhere: uninvited", func(t *testing.T) {
		p.Subject = "frank-at-entra"
		p.Claims = map[string]any{"email": "frank@fabrikam.example", "email_verified": true}
		refused(t, "c5", "entra")
	})
}

// TestSomebodyEnteredArrivesUnderDomainsThroughAnyConnection: `domains` is
// `expected` first, as `enrolling` is and for its reason. Somebody an
// operator entered, at an address anywhere, is admitted through any
// connection that verified it, on the row the operator made.
func TestSomebodyEnteredArrivesUnderDomainsThroughAnyConnection(t *testing.T) {
	x := require.New(t)
	g, d := serveGitHub(t, arrives.Tenanted(rstr.TenantEnrol_TENANT_ENROL_ENROLLING))
	d.enrolSays(t, rstr.TenantEnrol_TENANT_ENROL_DOMAINS)

	dana := d.entered(t, "dana", "dana@elsewhere.example")
	g.Emails = []map[string]any{{"email": "dana@elsewhere.example", "primary": true, "verified": true}}
	before := d.enrolPeople(t)
	d.hydra.raise("c1", "contoso-web")

	res := d.through(t, d.browser(t), "c1", "github")
	x.Equal(http.StatusSeeOther, res.StatusCode)
	subject, _ := d.hydra.told()
	x.Equal(dana.String(), subject)
	x.Equal(before, d.enrolPeople(t), "somebody was made beside the row the operator made")
}

// TestATenantNarrowsItsFrontDoorAndNeverWidensIt: what applies is the narrower
// of the front door's policy and the tenant's, and a tenant that says nothing
// gets the front door's.
//
// The front door's role here holds `HolderService.Add` whatever its policy
// (`serveAs`), so a refusal below is the policy's and not a grant missing.
func TestATenantNarrowsItsFrontDoorAndNeverWidensIt(t *testing.T) {
	stranger := func(t *testing.T, door, tenant rstr.TenantEnrol, address string) (*deployment, int, int) {
		t.Helper()
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Tenanted(door) })
		d.connect(t, p, "entra")
		d.enrolDomain(t, "contoso.example", "entra")
		if tenant != rstr.TenantEnrol_TENANT_ENROL_UNSPECIFIED {
			d.enrolSays(t, tenant)
		}

		before := d.enrolPeople(t)
		p.Subject = "new-at-entra"
		p.Claims = map[string]any{"email": address, "email_verified": true, "name": "New"}
		d.hydra.raise("c1", "contoso-web")
		res := d.through(t, d.browser(t), "c1", "entra")

		return d, res.StatusCode, before
	}
	made := func(t *testing.T, door, tenant rstr.TenantEnrol, address string) {
		t.Helper()
		d, code, before := stranger(t, door, tenant, address)
		require.Equal(t, http.StatusSeeOther, code)
		subject, _ := d.hydra.told()
		require.NotEmpty(t, subject, "hydra was told nobody")
		require.Equal(t, before+1, d.enrolPeople(t))
	}
	refused := func(t *testing.T, door, tenant rstr.TenantEnrol, address string) {
		t.Helper()
		d, code, before := stranger(t, door, tenant, address)
		require.Equal(t, http.StatusForbidden, code)
		subject, _ := d.hydra.told()
		require.Empty(t, subject, "hydra was told about somebody the policy refused")
		require.Equal(t, before, d.enrolPeople(t), "somebody was made")
	}

	const (
		unset     = rstr.TenantEnrol_TENANT_ENROL_UNSPECIFIED
		expected  = rstr.TenantEnrol_TENANT_ENROL_EXPECTED
		domains   = rstr.TenantEnrol_TENANT_ENROL_DOMAINS
		enrolling = rstr.TenantEnrol_TENANT_ENROL_ENROLLING
	)

	t.Run("a tenant at expected under an enrolling front door refuses a stranger", func(t *testing.T) {
		refused(t, enrolling, expected, "new@contoso.example")
	})
	t.Run("a tenant at enrolling under a front door at expected still refuses one", func(t *testing.T) {
		refused(t, expected, enrolling, "new@contoso.example")
	})
	t.Run("a tenant that says nothing under an enrolling front door makes one", func(t *testing.T) {
		made(t, enrolling, unset, "new@elsewhere.example")
	})
	t.Run("a tenant that says nothing under a front door at expected refuses one", func(t *testing.T) {
		refused(t, expected, unset, "new@contoso.example")
	})
	t.Run("a front door at domains, and a tenant that says nothing: its domain's people", func(t *testing.T) {
		made(t, domains, unset, "new@contoso.example")
	})
	t.Run("and nobody else", func(t *testing.T) {
		refused(t, domains, unset, "new@elsewhere.example")
	})
	t.Run("a tenant at domains under a front door at expected refuses even its own", func(t *testing.T) {
		refused(t, expected, domains, "new@contoso.example")
	})
}
