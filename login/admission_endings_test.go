package login_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/internal/idptest"
	"github.com/lesomnus/roster/login"
	"github.com/lesomnus/roster/rstr"
)

// When nothing is remembered, a refusal ends the flow at whichever hop
// saw the grant disappear. Even a copy of the old cookie must stop working.
func TestAdmissionDenialEndsAnUnrememberedSession(t *testing.T) {
	for _, stage := range []string{"login", "consent"} {
		t.Run(stage, func(t *testing.T) {
			x := require.New(t)
			d := serveFor(t, login.Skip, nil, nil, restrictErin(t), func(_ *deployment, c *login.Config) {
				c.Remember = 0
			})
			member, _ := d.admitToWiki(t)
			b := d.browser(t)
			at, err := url.Parse(d.app.URL)
			x.NoError(err)
			before := d.delegations(t)
			d.hydra.raiseWith("wiki", "contoso-web", "openid")
			res := d.post(t, b, "/session", "wiki", map[string]string{"alias": "erin", "password": password})
			res.Body.Close()
			x.Equal(http.StatusNoContent, res.StatusCode)
			x.Len(d.delegations(t), len(before)+1)
			still := d.kept(t, b)

			var consent string
			if stage == "consent" {
				code, to := whereTo(t, d.post(t, b, "/accept", "wiki", nil))
				x.Equal(http.StatusOK, code)
				x.Equal("/consent?consent_challenge=wiki", to)
				consent = to
			}
			_, err = d.s.Ungated.GroupMembership().Erase(t.Context(), member)
			x.NoError(err)
			if stage == "login" {
				code, to := whereTo(t, d.post(t, b, "/accept", "wiki", nil))
				x.Equal(http.StatusOK, code)
				x.Equal("/refused", to)
				x.Equal("access_denied", d.hydra.refusedLogin("wiki"))
			} else {
				res := d.get(t, b, consent)
				x.Equal(http.StatusSeeOther, res.StatusCode)
				x.Equal("/denied", res.Header.Get("Location"))
				x.Equal(1, d.hydra.refusedConsent("wiki"))
			}
			x.Empty(b.Jar.Cookies(at))
			x.ElementsMatch(before, d.delegations(t))
			d.hydra.remembers("next", "contoso-web", d.who["contoso"].String())
			x.Equal(http.StatusOK, still("/login?login_challenge=next").StatusCode)
		})
	}
}

// Dana is signed in through Entra. Trying Erin's GitHub account for a
// different client must leave Dana's session and choice of provider intact.
func TestAdmissionDenialAtAProviderPreservesThePreviousSession(t *testing.T) {
	x := require.New(t)
	_, d := serveGitHub(t, arrives.Invited(), restrictErin(t))
	d.identity(t, "github", "583231")
	d.admitToWiki(t)
	p := idptest.New(t, "login-app")
	p.Subject = "dana-at-entra"
	d.connect(t, p, "entra")
	dana := addPerson(t, t.Context(), d, "dana")
	_, err := d.s.Ungated.Identity().Add(t.Context(), rstr.IdentityAddRequest_builder{
		Holder:   rstr.HolderRef_builder{Id: dana.Bytes()}.Build(),
		Provider: "entra", Subject: p.Subject,
	}.Build())
	x.NoError(err)

	b := d.browser(t)
	d.cameIn(t, b, "first", "entra")
	x.Equal(dana.String(), d.hydra.acceptedAs("first"))
	x.Equal("/done", d.get(t, b, "/consent?consent_challenge=first").Header.Get("Location"))
	tenant := d.tenantOf(t, "contoso")
	x.Equal("entra", d.lastOf(t, b, tenant))
	at, err := url.Parse(d.app.URL)
	x.NoError(err)
	cookies, before := b.Jar.Cookies(at), d.delegations(t)

	d.hydra.raiseWith("payroll", "contoso-mobile", "openid")
	back := d.through(t, b, "payroll", "github")
	x.Equal(http.StatusSeeOther, back.StatusCode)
	x.Equal("/refused", back.Header.Get("Location"))
	x.Equal("access_denied", d.hydra.refusedLogin("payroll"))
	x.Equal("entra", d.lastOf(t, b, tenant))
	x.ElementsMatch(cookies, b.Jar.Cookies(at))
	x.ElementsMatch(before, d.delegations(t))

	d.hydra.remembers("again", "contoso-web", dana.String())
	x.Equal(http.StatusSeeOther, d.get(t, b, "/login?login_challenge=again").StatusCode)
	x.Equal(dana.String(), d.hydra.acceptedAs("again"))
}
