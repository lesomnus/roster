package login_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/idptest"
	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
)

// The way they came last: a browser is sent on by the connection it last
// signed in through in a tenant, and where somebody ended that on purpose, or
// it did not work, the page waits for them (`login/lastway.go`).

// cameLast is a deployment that remembers, with contoso's `entra` and erin
// linked to it.
func cameLast(t *testing.T, with ...func(*login.Config)) (*deployment, *idptest.Idp) {
	t.Helper()
	p := idptest.New(t, "login-app")
	d := serveAs(t, login.Skip, func(c *login.Config) {
		c.Remember = time.Hour
		for _, f := range with {
			f(c)
		}
	})
	d.connect(t, p, "entra")
	d.identity(t, "entra", "erin-at-entra")
	p.Subject = "erin-at-entra"

	return d, p
}

// once is a transport that fails the test for an answer setting one cookie
// name twice, which leaves which of the two wins to the browser (RFC 6265
// § 4.1.1). Every browser here goes through it, so every answer these tests
// see is held to it.
type once struct {
	t    *testing.T
	seen *int
}

func (o once) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		return res, err
	}
	names := map[string]bool{}
	for _, c := range res.Cookies() {
		if names[c.Name] {
			o.t.Errorf("%s %s set %s twice: %v", r.Method, r.URL.Path, c.Name, res.Header.Values("Set-Cookie"))
		}
		names[c.Name] = true
	}
	if o.seen != nil {
		*o.seen++
	}

	return res, nil
}

// visitor is [deployment.browser] through [once].
func (d *deployment) visitor(t *testing.T) *http.Client {
	t.Helper()
	b := d.browser(t)
	b.Transport = once{t: t}

	return b
}

// get is a `GET` of this app's, its body closed when the test ends.
func (d *deployment) get(t *testing.T, b *http.Client, path string) *http.Response {
	t.Helper()
	res, err := b.Get(d.app.URL + path)
	require.NoError(t, err)
	t.Cleanup(func() { res.Body.Close() })

	return res
}

// arrive is a login challenge Hydra raised for a browser it does not know, and
// this browser bringing it here.
func (d *deployment) arrive(t *testing.T, b *http.Client, challenge, client string, asking url.Values) *http.Response {
	t.Helper()
	d.hydra.raise(challenge, client)
	if asking != nil {
		d.hydra.mu.Lock()
		d.hydra.asking[challenge] = asking
		d.hydra.mu.Unlock()
	}

	return d.get(t, b, "/login?login_challenge="+url.QueryEscape(challenge))
}

// sentOn is the browser sent to `/provider` for a connection, with no page.
func sentOn(t *testing.T, res *http.Response, challenge, connection string) {
	t.Helper()
	x := require.New(t)
	x.Equal(http.StatusSeeOther, res.StatusCode, "the page was drawn")
	to, err := url.Parse(res.Header.Get("location"))
	x.NoError(err)
	x.Equal("/provider", to.Path)
	x.Equal(connection, to.Query().Get("connection"))
	x.Equal(challenge, to.Query().Get("login_challenge"))
}

// paged is the page drawn.
func paged(t *testing.T, res *http.Response, why string) {
	t.Helper()
	x := require.New(t)
	x.Equal(http.StatusOK, res.StatusCode, why)
	body, err := io.ReadAll(res.Body)
	x.NoError(err)
	x.Equal("the form", string(body), why)
}

// cameIn is a sign-in through a connection, from a challenge of contoso's.
func (d *deployment) cameIn(t *testing.T, b *http.Client, challenge, connection string) {
	t.Helper()
	d.hydra.raise(challenge, "contoso-web")
	res := d.through(t, b, challenge, connection)
	require.Equal(t, http.StatusSeeOther, res.StatusCode)
	require.Contains(t, res.Header.Get("location"), "consent_challenge="+challenge)
}

// onward follows a 303 to `/provider` to its end: the provider, the callback,
// and Hydra told who it is.
func (d *deployment) onward(t *testing.T, b *http.Client, res *http.Response) *http.Response {
	t.Helper()
	x := require.New(t)

	res = d.get(t, b, res.Header.Get("location"))
	x.Equal(http.StatusFound, res.StatusCode)
	res, err := b.Get(res.Header.Get("location"))
	x.NoError(err)
	t.Cleanup(func() { res.Body.Close() })
	x.Equal(http.StatusFound, res.StatusCode)
	back, err := b.Get(res.Header.Get("location"))
	x.NoError(err)
	t.Cleanup(func() { back.Body.Close() })

	return back
}

// tenantOf is a tenant's id, by its alias.
func (d *deployment) tenantOf(t *testing.T, alias string) string {
	t.Helper()
	tn, err := d.s.Ungated.Tenant().Get(t.Context(), rstr.TenantGetRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: proto.String(alias)}.Build(),
	}.Build())
	require.NoError(t, err)
	id, err := pdid.From(tn.GetId())
	require.NoError(t, err)

	return id.String()
}

// linkedAt is [deployment.connect] in a tenant named, and erin there linked
// to it as `subject`.
func (d *deployment) linkedAt(t *testing.T, alias string, p *idptest.Idp, name, subject string) {
	t.Helper()
	x := require.New(t)

	tn, err := d.s.Ungated.Tenant().Get(t.Context(), rstr.TenantGetRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: proto.String(alias)}.Build(),
	}.Build())
	x.NoError(err)
	_, err = d.s.Ungated.Connection().Add(t.Context(), rstr.ConnectionAddRequest_builder{
		Tenant:   rstr.TenantRef_builder{Id: tn.GetId()}.Build(),
		Name:     name,
		Issuer:   p.URL,
		ClientId: p.Audience,
		Scopes:   []string{"email", "profile"},
	}.Build())
	x.NoError(err)
	_, err = d.s.Ungated.Identity().Add(t.Context(), rstr.IdentityAddRequest_builder{
		Holder:   rstr.HolderRef_builder{Id: d.who[alias].Bytes()}.Build(),
		Provider: name,
		Subject:  subject,
	}.Build())
	x.NoError(err)
}

// lastOf is the way-cookie of a tenant this browser holds, or empty.
func (d *deployment) lastOf(t *testing.T, b *http.Client, tenant string) string {
	t.Helper()
	at, err := url.Parse(d.app.URL)
	require.NoError(t, err)
	for _, c := range b.Jar.Cookies(at) {
		if c.Name == "login_last_"+tenant {
			return c.Value
		}
	}

	return ""
}

// hand puts a cookie in the browser as if this app had.
func (d *deployment) hand(t *testing.T, b *http.Client, name, value string) {
	t.Helper()
	at, err := url.Parse(d.app.URL)
	require.NoError(t, err)
	b.Jar.SetCookies(at, []*http.Cookie{{Name: name, Value: value, Path: "/"}})
}

// TestABrowserIsSentBackTheWayItCameOnceHydraHasForgottenIt: somebody who
// signed in through a provider is sent back to it with no page, once Hydra
// has forgotten the browser, and the walk ends in a sign-in; and the same for
// a `max_age` the client asked for, which is not a promise that somebody
// typed something.
func TestABrowserIsSentBackTheWayItCameOnceHydraHasForgottenIt(t *testing.T) {
	for _, c := range []struct {
		name   string
		asking url.Values
	}{
		{"once Hydra has forgotten it", nil},
		{"and past a max_age the client asked for", url.Values{"max_age": {"0"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			d, _ := cameLast(t)
			b := d.visitor(t)
			d.cameIn(t, b, "c1", "entra")

			res := d.arrive(t, b, "c2", "contoso-web", c.asking)
			sentOn(t, res, "c2", "entra")

			back := d.onward(t, b, res)
			x.Equal(http.StatusSeeOther, back.StatusCode)
			x.Contains(back.Header.Get("location"), "consent_challenge=c2")
			x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs("c2"))
		})
	}
}

// TestTheWayItCameIsTheLastOneAndEachTenantsOwn: in a tenant with two
// connections it is the one somebody came through last; in two tenants, each
// its own.
func TestTheWayItCameIsTheLastOneAndEachTenantsOwn(t *testing.T) {
	t.Run("the last of two connections", func(t *testing.T) {
		d, _ := cameLast(t)
		google := idptest.New(t, "login-app")
		google.Subject = "erin-at-google"
		d.linkedAt(t, "contoso", google, "google", "erin-at-google")
		b := d.visitor(t)

		d.cameIn(t, b, "c1", "entra")
		sentOn(t, d.arrive(t, b, "c2", "contoso-web", nil), "c2", "entra")

		d.cameIn(t, b, "c3", "google")
		sentOn(t, d.arrive(t, b, "c4", "contoso-web", nil), "c4", "google")
	})

	t.Run("each tenant its own", func(t *testing.T) {
		d, _ := cameLast(t)
		okta := idptest.New(t, "login-app")
		okta.Subject = "erin-at-okta"
		d.linkedAt(t, "fabrikam", okta, "okta", "erin-at-okta")
		b := d.visitor(t)

		d.cameIn(t, b, "c1", "entra")
		d.hydra.raise("f1", "fabrikam-web")
		res := d.through(t, b, "f1", "okta")
		require.Equal(t, http.StatusSeeOther, res.StatusCode)

		sentOn(t, d.arrive(t, b, "c2", "contoso-web", nil), "c2", "entra")
		sentOn(t, d.arrive(t, b, "f2", "fabrikam-web", nil), "f2", "okta")
	})
}

// TestASignOutForgetsTheWayItCame: after a sign-out the page is drawn, by each
// of the four ways a sign-out reaches this app -- proved, confirmed,
// `/signed-out` and `DELETE /session` -- every tenant's at once; and after a
// confirmation answered no, it is not.
func TestASignOutForgetsTheWayItCame(t *testing.T) {
	for _, c := range []struct {
		name string
		out  func(t *testing.T, d *deployment, b *http.Client)
	}{
		{"proved", func(t *testing.T, d *deployment, b *http.Client) {
			// About somebody else, which ends no session here and forgets
			// all the same.
			d.hydra.askedOf("o1", "contoso-web", d.who["fabrikam"].String(), true)
			res := d.get(t, b, "/logout?logout_challenge=o1")
			require.Equal(t, http.StatusSeeOther, res.StatusCode)
		}},
		{"confirmed", func(t *testing.T, d *deployment, b *http.Client) {
			d.hydra.asked("o1", "contoso-web", false)
			res, err := b.PostForm(d.app.URL+"/logout", url.Values{"logout_challenge": {"o1"}, "allow": {"1"}})
			require.NoError(t, err)
			defer res.Body.Close()
			require.Equal(t, http.StatusOK, res.StatusCode)
			require.True(t, d.hydra.ended("o1"))
		}},
		{"at the page a sign-out ends on", func(t *testing.T, d *deployment, b *http.Client) {
			res := d.get(t, b, "/signed-out")
			require.Equal(t, http.StatusOK, res.StatusCode)
		}},
		{"by DELETE /session", func(t *testing.T, d *deployment, b *http.Client) {
			d.hydra.raise("c9", "contoso-web")
			req, err := http.NewRequest(http.MethodDelete, d.app.URL+"/session?login_challenge=c9", nil)
			require.NoError(t, err)
			res, err := b.Do(req)
			require.NoError(t, err)
			defer res.Body.Close()
			require.Equal(t, http.StatusNoContent, res.StatusCode)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			d, _ := cameLast(t)
			okta := idptest.New(t, "login-app")
			okta.Subject = "erin-at-okta"
			d.linkedAt(t, "fabrikam", okta, "okta", "erin-at-okta")
			b := d.visitor(t)
			d.cameIn(t, b, "c1", "entra")
			d.hydra.raise("f1", "fabrikam-web")
			x.Equal(http.StatusSeeOther, d.through(t, b, "f1", "okta").StatusCode)

			c.out(t, d, b)

			paged(t, d.arrive(t, b, "c2", "contoso-web", nil), "a browser that signed out was sent on")
			paged(t, d.arrive(t, b, "f2", "fabrikam-web", nil), "a browser that signed out was sent on at another tenant")
		})
	}

	t.Run("and a confirmation answered no forgets nothing", func(t *testing.T) {
		x := require.New(t)
		d, _ := cameLast(t)
		b := d.visitor(t)
		d.cameIn(t, b, "c1", "entra")

		d.hydra.asked("o1", "contoso-web", false)
		res, err := b.PostForm(d.app.URL+"/logout", url.Values{"logout_challenge": {"o1"}})
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode)
		x.True(d.hydra.refused("o1"))

		sentOn(t, d.arrive(t, b, "c2", "contoso-web", nil), "c2", "entra")
	})
}

// TestARoundTripThatDidNotEndInASignInForgetsTheWay: after a round trip that
// did not end in a sign-in the page is drawn -- the provider answering
// `access_denied`, somebody it vouched for not invited here, a provider that
// cannot be reached -- or somebody who picked the wrong account is sent back
// to it by every retry.
func TestARoundTripThatDidNotEndInASignInForgetsTheWay(t *testing.T) {
	t.Run("the provider said access_denied", func(t *testing.T) {
		x := require.New(t)
		d, _ := cameLast(t)
		b := d.visitor(t)
		d.cameIn(t, b, "c1", "entra")

		d.hydra.raise("c2", "contoso-web")
		res := d.get(t, b, "/provider?login_challenge=c2&connection=entra")
		x.Equal(http.StatusFound, res.StatusCode)
		at, err := url.Parse(res.Header.Get("location"))
		x.NoError(err)
		back := at.Query().Get("redirect_uri") + "?" + url.Values{
			"error": {"access_denied"}, "state": {at.Query().Get("state")},
		}.Encode()
		res, err = b.Get(back)
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusBadRequest, res.StatusCode)

		paged(t, d.arrive(t, b, "c3", "contoso-web", nil), "a refused round trip was tried again")
	})

	t.Run("somebody not invited", func(t *testing.T) {
		x := require.New(t)
		d, p := cameLast(t)
		b := d.visitor(t)
		d.cameIn(t, b, "c1", "entra")

		p.Subject = "somebody-else-at-entra"
		d.hydra.raise("c2", "contoso-web")
		x.Equal(http.StatusForbidden, d.through(t, b, "c2", "entra").StatusCode)

		paged(t, d.arrive(t, b, "c3", "contoso-web", nil), "an account nobody invited was sent back to its provider")
	})

	t.Run("a provider that cannot be reached", func(t *testing.T) {
		x := require.New(t)
		d, _ := cameLast(t)
		gone := idptest.New(t, "login-app")
		d.linkedAt(t, "contoso", gone, "gone", "erin-at-gone")
		gone.Close()
		b := d.visitor(t)
		d.cameIn(t, b, "c1", "entra")

		d.hydra.raise("c2", "contoso-web")
		res := d.get(t, b, "/provider?login_challenge=c2&connection=gone")
		x.Equal(http.StatusBadGateway, res.StatusCode)

		paged(t, d.arrive(t, b, "c3", "contoso-web", nil), "a round trip that never began was not forgotten")
	})
}

// TestASignInByTheFormForgetsTheWay: after a sign-in by the form the page is
// drawn, since the way somebody came last is then the form.
func TestASignInByTheFormForgetsTheWay(t *testing.T) {
	x := require.New(t)
	d, _ := cameLast(t)
	b := d.visitor(t)
	d.cameIn(t, b, "c1", "entra")

	d.hydra.raise("c2", "contoso-web")
	_, code := d.signIn(t, b, "c2", "erin", password)
	x.Equal(http.StatusOK, code)

	paged(t, d.arrive(t, b, "c3", "contoso-web", nil), "a browser that last signed in by the form was sent to a provider")
}

// TestAClientThatAsksForSomebodyToBeAskedGetsThePage: `prompt=login` and
// `prompt=select_account` draw the page.
func TestAClientThatAsksForSomebodyToBeAskedGetsThePage(t *testing.T) {
	for _, prompt := range []string{"login", "select_account", "consent select_account"} {
		t.Run(prompt, func(t *testing.T) {
			d, _ := cameLast(t)
			b := d.visitor(t)
			d.cameIn(t, b, "c1", "entra")

			paged(t, d.arrive(t, b, "c2", "contoso-web", url.Values{"prompt": {prompt}}), "a client that asked for somebody to be asked was not")
		})
	}
}

// TestATripUnderWayDrawsThePage: a round trip of this browser's under way --
// another tab at the provider, or somebody back from it by the browser's own
// back -- draws the page, which is the second one's only way to a choice.
func TestATripUnderWayDrawsThePage(t *testing.T) {
	x := require.New(t)
	d, _ := cameLast(t)
	b := d.visitor(t)
	d.cameIn(t, b, "c1", "entra")

	d.hydra.raise("c2", "contoso-web")
	res := d.get(t, b, "/provider?login_challenge=c2&connection=entra")
	x.Equal(http.StatusFound, res.StatusCode)

	paged(t, d.arrive(t, b, "c3", "contoso-web", nil), "a browser with a round trip under way was sent on another")
}

// TestTwoTripsBegunTogetherBothFinish: two round trips begun in one browser
// before either came back -- tabs restored, each sent on -- each finish, by
// a cookie of its own.
func TestTwoTripsBegunTogetherBothFinish(t *testing.T) {
	x := require.New(t)
	d, _ := cameLast(t)
	b := d.visitor(t)

	d.hydra.raise("c1", "contoso-web")
	d.hydra.raise("c2", "contoso-web")
	first := d.get(t, b, "/provider?login_challenge=c1&connection=entra")
	x.Equal(http.StatusFound, first.StatusCode)
	second := d.get(t, b, "/provider?login_challenge=c2&connection=entra")
	x.Equal(http.StatusFound, second.StatusCode)

	for _, c := range []struct {
		challenge string
		at        *http.Response
	}{{"c2", second}, {"c1", first}} {
		res, err := b.Get(c.at.Header.Get("location"))
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusFound, res.StatusCode)
		back, err := b.Get(res.Header.Get("location"))
		x.NoError(err)
		defer back.Body.Close()
		x.Equal(http.StatusSeeOther, back.StatusCode, "the round trip begun for %s was not finished", c.challenge)
		x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs(c.challenge))
	}
}

// TestASessionRosterEndedDrawsThePage: a browser still holding this app's
// session in the tenant, whose delegation roster refuses, was signed out by
// somebody -- everywhere, from the account page, suspended -- so the page is
// drawn, and goes on being drawn; a browser with no session here is sent on.
func TestASessionRosterEndedDrawsThePage(t *testing.T) {
	for _, c := range []struct {
		name string
		end  func(t *testing.T, d *deployment)
	}{
		{"signed out everywhere", func(t *testing.T, d *deployment) {
			_, err := d.s.Ungated.Holder().Invalidate(t.Context(), rstr.HolderInvalidateRequest_builder{
				Ref: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			}.Build())
			require.NoError(t, err)
		}},
		{"suspended", func(t *testing.T, d *deployment) {
			_, err := d.s.Ungated.Holder().Disable(t.Context(), rstr.HolderDisableRequest_builder{
				Ref: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			}.Build())
			require.NoError(t, err)
		}},
		{"its delegation erased", func(t *testing.T, d *deployment) {
			vs, err := d.s.Ungated.Delegation().List(t.Context(), rstr.DelegationListRequest_builder{}.Build())
			require.NoError(t, err)
			require.NotEmpty(t, vs.GetItems())
			for _, v := range vs.GetItems() {
				_, err := d.s.Ungated.Delegation().Erase(t.Context(), rstr.DelegationRef_builder{Id: v.GetId()}.Build())
				require.NoError(t, err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			d, _ := cameLast(t)
			b := d.visitor(t)
			d.cameIn(t, b, "c1", "entra")

			c.end(t, d)

			paged(t, d.arrive(t, b, "c2", "contoso-web", nil), "a session roster ended was sent on")
			x.Empty(d.lastOf(t, b, d.tenantOf(t, "contoso")), "the way it came was not forgotten")
			paged(t, d.arrive(t, b, "c3", "contoso-web", nil), "a session roster ended was sent on the second time")
		})
	}

	t.Run("and a browser with no session here is sent on", func(t *testing.T) {
		d, _ := cameLast(t)
		b := d.visitor(t)
		d.cameIn(t, b, "c1", "entra")

		other := d.visitor(t)
		tenant := d.tenantOf(t, "contoso")
		d.hand(t, other, "login_last_"+tenant, d.lastOf(t, b, tenant))

		sentOn(t, d.arrive(t, other, "c2", "contoso-web", nil), "c2", "entra")
	})
}

// TestAConnectionErasedOrRenamedSinceDrawsThePage: the way a browser came is a
// name, believed only where the tenant still has a connection by it.
func TestAConnectionErasedOrRenamedSinceDrawsThePage(t *testing.T) {
	entra := func(t *testing.T, d *deployment) *rstr.Connection {
		t.Helper()
		vs, err := d.s.Ungated.Connection().List(t.Context(), rstr.ConnectionListRequest_builder{}.Build())
		require.NoError(t, err)
		for _, v := range vs.GetItems() {
			if v.GetName() == "entra" {
				return v
			}
		}
		t.Fatal("no connection entra")

		return nil
	}

	t.Run("erased", func(t *testing.T) {
		d, _ := cameLast(t)
		b := d.visitor(t)
		d.cameIn(t, b, "c1", "entra")

		_, err := d.s.Ungated.Connection().Erase(t.Context(), rstr.ConnectionRef_builder{Id: entra(t, d).GetId()}.Build())
		require.NoError(t, err)

		paged(t, d.arrive(t, b, "c2", "contoso-web", nil), "a browser was sent to a connection erased")
	})

	t.Run("renamed", func(t *testing.T) {
		d, _ := cameLast(t)
		b := d.visitor(t)
		d.cameIn(t, b, "c1", "entra")

		was := entra(t, d)
		_, err := d.s.Ungated.Connection().Patch(t.Context(), rstr.ConnectionPatchRequest_builder{
			Ref:         rstr.ConnectionRef_builder{Id: was.GetId()}.Build(),
			Name:        proto.String("work"),
			DateUpdated: was.GetDateUpdated(),
		}.Build())
		require.NoError(t, err)

		paged(t, d.arrive(t, b, "c2", "contoso-web", nil), "a browser was sent to a connection by a name it no longer has")
	})
}

// TestRememberingNothingKeepsNoWay: `remember: 0` says every flow is asked,
// so it writes no way a browser came and follows none handed to it.
func TestRememberingNothingKeepsNoWay(t *testing.T) {
	x := require.New(t)
	d, _ := cameLast(t, func(c *login.Config) { c.Remember = 0 })
	b := d.visitor(t)
	tenant := d.tenantOf(t, "contoso")

	d.cameIn(t, b, "c1", "entra")
	x.Empty(d.lastOf(t, b, tenant), "a deployment that remembers nothing wrote the way somebody came")

	d.hand(t, b, "login_last_"+tenant, "entra")
	paged(t, d.arrive(t, b, "c2", "contoso-web", nil), "a deployment that remembers nothing followed a way handed to it")
}

// TestAWayWrittenByHandChoosesAmongTheTenantsOwnConnections: the cookie is not
// sealed, because it is believed as `connection=` is: a name written into it
// by hand sends a browser to one of the tenant's own connections, the button
// it would have pressed, and to nothing else.
func TestAWayWrittenByHandChoosesAmongTheTenantsOwnConnections(t *testing.T) {
	d, _ := cameLast(t)
	google := idptest.New(t, "login-app")
	d.linkedAt(t, "contoso", google, "google", "erin-at-google")
	okta := idptest.New(t, "login-app")
	d.linkedAt(t, "fabrikam", okta, "okta", "erin-at-okta")
	tenant := d.tenantOf(t, "contoso")

	for i, c := range []struct {
		value string
		to    string
	}{
		{"google", "google"},
		{"entra", "entra"},
		{"okta", ""},    // fabrikam's
		{"nowhere", ""}, // nobody's
		{"%zz", ""},     // not a name at all
		{"https%3A%2F%2Fevil.example", ""},
	} {
		t.Run(c.value, func(t *testing.T) {
			b := d.visitor(t)
			d.hand(t, b, "login_last_"+tenant, c.value)
			challenge := "h" + string(rune('a'+i))
			res := d.arrive(t, b, challenge, "contoso-web", nil)
			if c.to == "" {
				paged(t, res, "a name the tenant has no connection by sent the browser somewhere")

				return
			}
			sentOn(t, res, challenge, c.to)
		})
	}
}

// TestTheWaysCookieIsThisHostsAlone: the way a browser came is kept as the
// round trip's state is (`TestTheRoundTripsCookieIsThisHostsAlone`): one a
// tenant, `__Host-login_last_<tenant id>` wherever cookies are `Secure`,
// `HttpOnly`, `SameSite=Lax`, on every path and no domain, for thirty days, and
// its value names the connection and nobody.
func TestTheWaysCookieIsThisHostsAlone(t *testing.T) {
	x := require.New(t)
	d, _ := cameLast(t, func(c *login.Config) { c.InsecureCookie = false })
	b := d.browser(t)
	b.Jar = nil
	b.Transport = once{t: t}
	d.hydra.raise("c1", "contoso-web")

	res, err := b.Get(d.app.URL + "/provider?login_challenge=c1&connection=entra")
	x.NoError(err)
	defer res.Body.Close()
	x.Len(res.Cookies(), 1)
	state := res.Cookies()[0]

	res, err = b.Get(res.Header.Get("location"))
	x.NoError(err)
	defer res.Body.Close()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, res.Header.Get("location"), nil)
	x.NoError(err)
	req.AddCookie(state)
	back, err := b.Do(req)
	x.NoError(err)
	defer back.Body.Close()
	x.Equal(http.StatusSeeOther, back.StatusCode)

	var last *http.Cookie
	for _, c := range back.Cookies() {
		if strings.HasPrefix(c.Name, "__Host-login_last_") {
			x.Nil(last, "two of them: %v", back.Header.Values("Set-Cookie"))
			last = c
		}
	}
	x.NotNil(last, "the way it came was not kept: %v", back.Header.Values("Set-Cookie"))
	x.Equal("__Host-login_last_"+d.tenantOf(t, "contoso"), last.Name)
	x.Equal("entra", last.Value)
	x.True(last.Secure)
	x.True(last.HttpOnly)
	x.Equal(http.SameSiteLaxMode, last.SameSite)
	x.Equal("/", last.Path)
	x.Empty(last.Domain, "a `__Host-` cookie names no domain, or a browser refuses it")
	x.Equal(30*24*60*60, last.MaxAge)
}

// TestNoAnswerSetsOneCookieTwice: the callback forgets the way at its start
// and keeps it at its end, and says one of the two; no answer of this app's
// sets one name twice (RFC 6265 § 4.1.1). Every browser in this file is held
// to it ([once]); this walks the answers that set more than one.
func TestNoAnswerSetsOneCookieTwice(t *testing.T) {
	x := require.New(t)
	d, p := cameLast(t)
	seen := 0
	b := d.browser(t)
	b.Transport = once{t: t, seen: &seen}
	tenant := d.tenantOf(t, "contoso")

	// A sign-in, whose callback says the way once and keeps it.
	d.cameIn(t, b, "c1", "entra")
	x.Equal("entra", d.lastOf(t, b, tenant))

	// A refusal, whose callback says it once and forgets it.
	p.Subject = "nobody-here"
	d.hydra.raise("c2", "contoso-web")
	x.Equal(http.StatusForbidden, d.through(t, b, "c2", "entra").StatusCode)
	x.Empty(d.lastOf(t, b, tenant))

	// A sign-out, which forgets every tenant's and ends the session.
	p.Subject = "erin-at-entra"
	d.cameIn(t, b, "c3", "entra")
	d.hydra.askedOf("o1", "contoso-web", d.who["contoso"].String(), true)
	x.Equal(http.StatusSeeOther, d.get(t, b, "/logout?logout_challenge=o1").StatusCode)

	x.NotZero(seen)
}

// TestANinthCookieOfAKindDropsTheRest: a browser holds at most eight of a
// kind, because a request's headers are what the proxy in front takes and
// neither kind is worth a login that answers 431.
func TestANinthCookieOfAKindDropsTheRest(t *testing.T) {
	// dropped is the names an answer clears, and set the ones it sets.
	split := func(res *http.Response) (dropped, set []string) {
		for _, c := range res.Cookies() {
			if c.MaxAge < 0 {
				dropped = append(dropped, c.Name)
			} else {
				set = append(set, c.Name)
			}
		}

		return dropped, set
	}

	t.Run("of the ways", func(t *testing.T) {
		x := require.New(t)
		d, _ := cameLast(t)
		b := d.visitor(t)
		var handed []string
		for i := range 8 {
			name := "login_last_00000000-0000-0000-0000-00000000000" + string(rune('0'+i))
			d.hand(t, b, name, "entra")
			handed = append(handed, name)
		}

		d.hydra.raise("c1", "contoso-web")
		back := d.through(t, b, "c1", "entra")
		x.Equal(http.StatusSeeOther, back.StatusCode)
		dropped, set := split(back)
		for _, v := range handed {
			x.Contains(dropped, v)
		}
		x.Contains(set, "login_last_"+d.tenantOf(t, "contoso"))
	})

	t.Run("and seven are kept", func(t *testing.T) {
		x := require.New(t)
		d, _ := cameLast(t)
		b := d.visitor(t)
		for i := range 7 {
			d.hand(t, b, "login_last_00000000-0000-0000-0000-00000000000"+string(rune('0'+i)), "entra")
		}

		d.hydra.raise("c1", "contoso-web")
		back := d.through(t, b, "c1", "entra")
		x.Equal(http.StatusSeeOther, back.StatusCode)
		dropped, _ := split(back)
		for _, v := range dropped {
			x.False(strings.HasPrefix(v, "login_last_00000000"), "an eighth dropped the others: %v", dropped)
		}
	})

	t.Run("of the round trips", func(t *testing.T) {
		x := require.New(t)
		d, _ := cameLast(t)
		b := d.visitor(t)
		var handed []string
		for i := range 8 {
			name := "login_state_" + strings.Repeat(string(rune('a'+i)), 16)
			d.hand(t, b, name, "x")
			handed = append(handed, name)
		}

		d.hydra.raise("c1", "contoso-web")
		res := d.get(t, b, "/provider?login_challenge=c1&connection=entra")
		x.Equal(http.StatusFound, res.StatusCode)
		dropped, set := split(res)
		x.ElementsMatch(handed, dropped)
		x.Len(set, 1)
		x.True(strings.HasPrefix(set[0], "login_state_"))
	})
}
