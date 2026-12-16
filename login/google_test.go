package login_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/internal/idptest"
	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
)

// TestGoogleIsAskedWhenItLastAskedThem: Google says when it last authenticated
// somebody only to an app that asks for `auth_time` by name, so every round
// trip to Google's sign-in asks -- and asks nothing Google does not take. Any
// other provider is asked neither, because what it says unasked is all a
// sign-in here has ever read of it.
func TestGoogleIsAskedWhenItLastAskedThem(t *testing.T) {
	for _, c := range []struct {
		name   string
		google bool
	}{
		{"Google", true},
		{"any other provider", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			p := idptest.New(t, "login-app")
			d := serveAs(t, login.Skip, func(cfg *login.Config) {
				if c.google {
					// The fake, as Google's sign-in.
					cfg.Google = p.URL
				}
			})
			d.connect(t, p, "google")
			d.identity(t, "google", "erin-at-google")
			p.Subject = "erin-at-google"
			d.hydra.raise("c1", "contoso-web")

			res := d.through(t, d.browser(t), "c1", "google")
			x.Equal(http.StatusSeeOther, res.StatusCode)

			asked := p.Asked()
			if c.google {
				x.JSONEq(`{"id_token":{"auth_time":{"essential":true}}}`, asked.Get("claims"))
			} else {
				x.False(asked.Has("claims"), "a provider that is not Google was asked in Google's words")
			}
			x.False(asked.Has("max_age"), "a sign-in nobody asked to be a moment ago asked the provider to ask again")
			x.False(asked.Has("prompt"))
		})
	}
}

// TestAtGoogleACompanysAddressIsNotACompanysAccount: under `domains`, with
// contoso.example routed to a connection at Google, a stranger was made a
// person of contoso by any Google account verified at an address there -- and
// anybody may make a personal Google account with an address they once read
// mail at, which `email_verified` then says. Right: the account the
// organisation keeps (`hd`) is made a person, at any of the organisation's
// domains; a personal one at the same address is `403` and nobody is made;
// and somebody an administrator entered by address still arrives by a
// personal account, which is how `expected` has always matched them. At an
// issuer that is not Google's, `hd` is nothing, whether it is there or not.
func TestAtGoogleACompanysAddressIsNotACompanysAccount(t *testing.T) {
	g := idptest.New(t, "login-app")
	d := serveAs(t, login.Skip, func(c *login.Config) {
		c.Enrol = arrives.Tenanted(rstr.TenantEnrol_TENANT_ENROL_DOMAINS)
		// The fake, as Google's sign-in.
		c.Google = g.URL
	})
	d.connect(t, g, "google")
	d.enrolDomain(t, "contoso.example", "google")

	// And a provider that is not Google, which says `hd` as anybody may.
	e := idptest.New(t, "login-app")
	d.connect(t, e, "entra")
	d.enrolDomain(t, "fabrikam.example", "entra")

	arrive := func(t *testing.T, p *idptest.Idp, connection, challenge, subject string, claims map[string]any) (*http.Response, string) {
		t.Helper()
		p.Subject, p.Claims = subject, claims
		d.hydra.raise(challenge, "contoso-web")
		res := d.through(t, d.browser(t), challenge, connection)
		said, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		res.Body.Close()

		return res, string(said)
	}
	made := func(t *testing.T, p *idptest.Idp, connection, challenge, subject string, claims map[string]any) {
		t.Helper()
		x := require.New(t)
		before := d.enrolPeople(t)
		res, said := arrive(t, p, connection, challenge, subject, claims)
		x.Equal(http.StatusSeeOther, res.StatusCode, said)
		x.Equal(before+1, d.enrolPeople(t), "nobody was made")
	}

	t.Run("the organisation's account at a routed domain is made a person", func(t *testing.T) {
		made(t, g, "google", "c1", "dana-at-contoso",
			map[string]any{"email": "dana@contoso.example", "email_verified": true, "hd": "contoso.example"})
	})

	t.Run("a personal one at the same domain is not", func(t *testing.T) {
		x := require.New(t)
		before := d.enrolPeople(t)
		res, said := arrive(t, g, "google", "c2", "dana-personal",
			map[string]any{"email": "dana2@contoso.example", "email_verified": true})
		x.Equal(http.StatusForbidden, res.StatusCode, said)
		x.Contains(said, "not been invited")
		x.Equal(before, d.enrolPeople(t), "a personal account was made one of contoso's people")
		_, told := d.hydra.said()
		x.False(told, "hydra was told about somebody the policy refused")
	})

	t.Run("one whose `hd` is another of the organisation's domains is made", func(t *testing.T) {
		made(t, g, "google", "c3", "erik-at-contoso",
			map[string]any{"email": "erik@contoso.example", "email_verified": true, "hd": "contoso-group.example"})
	})

	t.Run("a personal one who was entered by address arrives", func(t *testing.T) {
		x := require.New(t)
		fay := d.entered(t, "fay", "fay@contoso.example")
		before := d.enrolPeople(t)
		res, said := arrive(t, g, "google", "c4", "fay-personal",
			map[string]any{"email": "fay@contoso.example", "email_verified": true})
		x.Equal(http.StatusSeeOther, res.StatusCode, said)
		subject, _ := d.hydra.told()
		x.Equal(fay.String(), subject)
		x.Equal(before, d.enrolPeople(t))
	})

	t.Run("`hd` at another issuer is nothing, there or not", func(t *testing.T) {
		made(t, e, "entra", "c5", "gus-at-fabrikam",
			map[string]any{"email": "gus@fabrikam.example", "email_verified": true})
		made(t, e, "entra", "c6", "hal-at-fabrikam",
			map[string]any{"email": "hal@fabrikam.example", "email_verified": true, "hd": "fabrikam.example"})
	})
}

// TestAtGoogleAPersonalAccountIsNotTheOrganisationsUnderRoutedOnly: where
// contoso says its domains' people sign in through their domain's connection
// only, and contoso.example routes to a connection at Google, somebody shut
// out of the organisation's Google went on signing in by a personal Google
// account at their company address -- through the same connection, which
// roster cannot tell from the organisation's, so `Accept` signed them in.
// Right: a personal account verified at contoso.example through that
// connection is `403`, with a sentence that says it is personal, whether or not
// it is linked; the organisation's account signs in. And a tenant that has not
// said it signs a linked personal account in as before.
func TestAtGoogleAPersonalAccountIsNotTheOrganisationsUnderRoutedOnly(t *testing.T) {
	setUp := func(t *testing.T, only bool) (*idptest.Idp, *deployment) {
		t.Helper()
		g := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) {
			c.Enrol = arrives.Tenanted(rstr.TenantEnrol_TENANT_ENROL_DOMAINS)
			c.Google = g.URL
		})
		d.connect(t, g, "google")
		d.enrolDomain(t, "contoso.example", "google")
		if only {
			d.routedOnly(t)
		}

		return g, d
	}
	arrive := func(t *testing.T, d *deployment, g *idptest.Idp, challenge, subject string, claims map[string]any) (int, string) {
		t.Helper()
		g.Subject, g.Claims = subject, claims
		d.hydra.raise(challenge, "contoso-web")
		res := d.through(t, d.browser(t), challenge, "google")
		said, err := io.ReadAll(res.Body)
		require.NoError(t, err)
		res.Body.Close()

		return res.StatusCode, string(said)
	}
	personal := map[string]any{"email": "dana@contoso.example", "email_verified": true}
	refused := func(t *testing.T, code int, said string, d *deployment) {
		t.Helper()
		x := require.New(t)
		x.Equal(http.StatusForbidden, code, said)
		x.Contains(said, "people with an address at contoso.example sign in here through google with the Google account their organisation keeps")
		x.Contains(said, "personal account")
		_, told := d.hydra.said()
		x.False(told, "hydra was told about a personal account")
	}

	t.Run("not linked: refused, and nobody made", func(t *testing.T) {
		g, d := setUp(t, true)
		before := d.enrolPeople(t)
		code, said := arrive(t, d, g, "c1", "dana-personal", personal)
		refused(t, code, said, d)
		require.Equal(t, before, d.enrolPeople(t))
	})

	t.Run("linked: refused all the same", func(t *testing.T) {
		g, d := setUp(t, true)
		d.identity(t, "google", "dana-personal")
		code, said := arrive(t, d, g, "c1", "dana-personal", personal)
		refused(t, code, said, d)
	})

	t.Run("the organisation's account signs in", func(t *testing.T) {
		x := require.New(t)
		g, d := setUp(t, true)
		d.identity(t, "google", "dana-at-contoso")
		code, said := arrive(t, d, g, "c1", "dana-at-contoso",
			map[string]any{"email": "dana@contoso.example", "email_verified": true, "hd": "contoso.example"})
		x.Equal(http.StatusSeeOther, code, said)
		subject, _ := d.hydra.told()
		x.Equal(d.who["contoso"].String(), subject)
	})

	t.Run("a tenant that has not said it signs a linked personal account in", func(t *testing.T) {
		x := require.New(t)
		g, d := setUp(t, false)
		d.identity(t, "google", "dana-personal")
		code, said := arrive(t, d, g, "c1", "dana-personal", personal)
		x.Equal(http.StatusSeeOther, code, said)
		subject, _ := d.hydra.told()
		x.Equal(d.who["contoso"].String(), subject)
	})
}
