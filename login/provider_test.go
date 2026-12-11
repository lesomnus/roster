package login_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/internal/idptest"
	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
)

// The other way in, against a directory that agrees with everybody.
//
// `scripts/hydra.sh` walks the password half through a real Hydra with curl and
// cannot walk this one: there is no provider in `compose.yaml` to be redirected
// to. So this is where the round trip is held -- the state cookie, the
// exchange, the `Identity`, and that what Hydra is told is the same `Holder.id`
// a password would have produced.

// connect writes one of contoso's providers, pointing at the fake.
func (d *deployment) connect(t *testing.T, p *idptest.Idp, name string) {
	t.Helper()
	x := require.New(t)

	tn, err := d.s.Ungated.Tenant().Get(t.Context(), rstr.TenantGetRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
	}.Build())
	x.NoError(err)

	// No `secret_ref`: a public client, so nothing here has to resolve one.
	// What a reference costs is `account/account_test.go`'s subject.
	_, err = d.s.Ungated.Connection().Add(t.Context(), rstr.ConnectionAddRequest_builder{
		Tenant:   rstr.TenantRef_builder{Id: tn.GetId()}.Build(),
		Name:     name,
		Issuer:   p.URL,
		ClientId: p.Audience,
		Scopes:   []string{"email", "profile"},
	}.Build())
	x.NoError(err)
}

// through walks the whole round trip: the button, the directory, the callback.
func (d *deployment) through(t *testing.T, b *http.Client, challenge, name string) *http.Response {
	t.Helper()
	x := require.New(t)

	res, err := b.Get(d.app.URL + "/provider?login_challenge=" + url.QueryEscape(challenge) +
		"&connection=" + url.QueryEscape(name))
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusFound, res.StatusCode, "the button did not leave for the provider")

	// The directory, which redirects back at once.
	res, err = b.Get(res.Header.Get("location"))
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusFound, res.StatusCode)

	back, err := b.Get(res.Header.Get("location"))
	x.NoError(err)
	t.Cleanup(func() { back.Body.Close() })

	return back
}

// TestSomebodyArrivesThroughAProvider is the port's whole claim: a directory's
// answer ends where a password ends, at `acceptLoginRequest{Holder.id}`.
func TestSomebodyArrivesThroughAProvider(t *testing.T) {
	x := require.New(t)
	p := idptest.New(t, "login-app")
	d := serve(t)
	b := d.browser(t)

	d.connect(t, p, "entra")
	p.Subject = "erin-at-entra"

	// The identity, written by an tenant: `enrol: invited` is the default and
	// this person was expected.
	_, err := d.s.Ungated.Identity().Add(t.Context(), rstr.IdentityAddRequest_builder{
		Holder:   rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
		Provider: "entra",
		Subject:  "erin-at-entra",
	}.Build())
	x.NoError(err)

	d.hydra.raise("c1", "contoso-web")

	res := d.through(t, b, "c1", "entra")
	x.Equal(http.StatusSeeOther, res.StatusCode)
	x.Contains(res.Header.Get("location"), "consent_challenge=c1")

	subject, _ := d.hydra.told()
	x.Equal(d.who["contoso"].String(), subject, "hydra was told the wrong subject")

	// And the claims, which need a session this app minted for the person --
	// the reason the callback signs them in here rather than only telling
	// Hydra. A provider sign-in that skipped it would answer a token with a
	// `sub` and nothing else.
	res, err = b.Get(d.app.URL + "/consent?consent_challenge=c1")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusSeeOther, res.StatusCode)

	_, claims := d.hydra.told()
	x.Equal("erin", claims["preferred_username"])
	x.Equal("Erin of contoso", claims["name"])
}

// TestAStrangerIsRefusedUnlessTheDeploymentEnrols is the policy, both ways.
//
// The directory vouching for somebody is not this deployment saying they have
// an account: `Invited` is the default and it is the one that refuses.
func TestAStrangerIsRefusedUnlessTheDeploymentEnrols(t *testing.T) {
	t.Run("invited refuses", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serve(t)

		d.connect(t, p, "entra")
		p.Subject = "nobody-here"
		p.Claims = map[string]any{"email": "stranger@contoso.example"}
		d.hydra.raise("c1", "contoso-web")

		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusForbidden, res.StatusCode)

		_, told := d.hydra.said()
		x.False(told, "hydra was told about somebody with no account")
	})

	t.Run("enrolling makes them", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Enrolling() })

		d.connect(t, p, "entra")
		p.Subject = "new-at-entra"
		p.Claims = map[string]any{"email": "dana@contoso.example", "email_verified": true, "name": "Dana"}
		d.hydra.raise("c1", "contoso-web")

		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)

		// Named by the local part of the address -- one the directory says it
		// checked, since one it did not is nobody's name -- which is
		// `Enrolling`'s whole policy and the one thing a deployment cannot
		// change without writing its own.
		who, err := d.s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
			Ref: rstr.HolderRef_builder{
				Slug: rstr.HolderRefBySlug_builder{
					Tenant: rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
					Alias:  proto.String("dana"),
				}.Build(),
			}.Build(),
			Select: rstr.HolderSelect_builder{Name: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)
		x.Equal("Dana", who.GetName())

		id, err := pdid.From(who.GetId())
		x.NoError(err)
		subject, _ := d.hydra.told()
		x.Equal(id.String(), subject)
	})
}

// TestACallbackWithoutItsOwnStateIsRefused: the state cookie is what binds one
// browser to one round trip, and a callback is the one hop somebody else can
// aim at this app.
func TestACallbackWithoutItsOwnStateIsRefused(t *testing.T) {
	x := require.New(t)
	p := idptest.New(t, "login-app")
	d := serve(t)
	b := d.browser(t)

	d.connect(t, p, "entra")
	p.Subject = "erin-at-entra"
	d.hydra.raise("c1", "contoso-web")

	res, err := b.Get(d.app.URL + "/provider?login_challenge=c1&connection=entra")
	x.NoError(err)
	defer res.Body.Close()
	to, err := url.Parse(res.Header.Get("location"))
	x.NoError(err)
	state := to.Query().Get("state")
	x.NotEmpty(state)
	back := to.Query().Get("redirect_uri")

	// The right state, in a browser that did not start it.
	other := d.browser(t)
	res, err = other.Get(back + "?code=the-code&state=" + url.QueryEscape(state))
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusBadRequest, res.StatusCode)

	// And the browser that did start it, with somebody else's answer.
	res, err = b.Get(back + "?code=the-code&state=not-the-one")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusBadRequest, res.StatusCode)

	_, told := d.hydra.said()
	x.False(told, "hydra was told about a flow nobody started")
}

// TestAnAnswerIsHeldToTheRoundTripThatAskedForIt: what comes back from a
// provider is believed for the round trip that asked for it and no other --
// the connection it went to, the PKCE verifier only this app holds, and the
// nonce the ID token has to carry back (`arrives.Trip`).
func TestAnAnswerIsHeldToTheRoundTripThatAskedForIt(t *testing.T) {
	// The request carries all three, and the exchange the verifier: the fake
	// holds its code to the challenge and the redirect, as a provider does, so
	// a sign-in that reaches Hydra is one whose verifier met its challenge.
	t.Run("a challenge, a nonce and the connection's own redirect", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serve(t)
		d.connect(t, p, "entra")
		d.identity(t, "entra", "erin-at-entra")
		p.Subject = "erin-at-entra"
		d.hydra.raise("c1", "contoso-web")

		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)

		asked := p.Asked()
		x.Equal(d.app.URL+"/callback/contoso/entra", asked.Get("redirect_uri"))
		x.Equal("S256", asked.Get("code_challenge_method"))
		x.NotEmpty(asked.Get("code_challenge"))
		x.NotEmpty(asked.Get("nonce"))
		x.NotEqual(asked.Get("state"), asked.Get("nonce"), "the nonce is the state again")
	})

	t.Run("a token for another sign-in is refused", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serve(t)
		d.connect(t, p, "entra")
		d.identity(t, "entra", "erin-at-entra")
		p.Subject = "erin-at-entra"
		p.Claims = map[string]any{"nonce": "another-sign-ins"}
		d.hydra.raise("c1", "contoso-web")

		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusBadRequest, res.StatusCode)
		_, told := d.hydra.said()
		x.False(told, "a token minted for another sign-in signed somebody in")
	})

	// What the provider answers with is believed only if the provider would
	// stand behind it: a token for this client, signed with a key it publishes,
	// from a code it agreed to redeem. A deployment's checks used to walk these
	// with a fake provider in front of the whole stack (roster.hday.dev, #33);
	// they are this app's, so they are here.
	for _, tc := range []struct {
		name  string
		bad   func(p *idptest.Idp)
		claim string
	}{
		{"a token for another client is refused", func(p *idptest.Idp) { p.Claims = map[string]any{"aud": "another-app"} }, "audience"},
		{"a token nobody at the issuer signed is refused", func(p *idptest.Idp) { p.Forge = true }, "signature"},
		{"a code the provider turns down signs nobody in", func(p *idptest.Idp) { p.Refuse = "the code has expired" }, "exchange"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			p := idptest.New(t, "login-app")
			d := serve(t)
			d.connect(t, p, "entra")
			d.identity(t, "entra", "erin-at-entra")
			p.Subject = "erin-at-entra"
			tc.bad(p)
			d.hydra.raise("c1", "contoso-web")

			res := d.through(t, d.browser(t), "c1", "entra")
			x.NotEqual(http.StatusSeeOther, res.StatusCode, "a bad %s was let through", tc.claim)
			x.GreaterOrEqual(res.StatusCode, 400)
			accepted, _ := d.hydra.said()
			x.Zero(accepted, "a bad %s signed somebody in", tc.claim)
		})
	}

	// An answer is used once. The browser that started the flow comes back
	// through the same callback -- the code and state it carried -- after the
	// sign-in finished: nothing is redeemed again and nobody is signed in twice.
	t.Run("an answer is believed once", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serve(t)
		d.connect(t, p, "entra")
		d.identity(t, "entra", "erin-at-entra")
		p.Subject = "erin-at-entra"
		d.hydra.raise("c1", "contoso-web")

		b := d.browser(t)
		res, err := b.Get(d.app.URL + "/provider?login_challenge=c1&connection=entra")
		x.NoError(err)
		res.Body.Close()
		x.Equal(http.StatusFound, res.StatusCode)
		res, err = b.Get(res.Header.Get("location"))
		x.NoError(err)
		res.Body.Close()
		x.Equal(http.StatusFound, res.StatusCode)
		callback := res.Header.Get("location")

		res, err = b.Get(callback)
		x.NoError(err)
		res.Body.Close()
		x.Equal(http.StatusSeeOther, res.StatusCode)
		accepted, _ := d.hydra.said()
		x.Equal(1, accepted)

		res, err = b.Get(callback)
		x.NoError(err)
		res.Body.Close()
		x.Equal(http.StatusBadRequest, res.StatusCode, "a used callback was taken again")
		x.Equal(int32(1), p.Exchanges.Load(), "a used code was sent to the provider again")
		accepted, _ = d.hydra.said()
		x.Equal(1, accepted, "a used callback signed somebody in again")
	})

	// The mix-up. A tenant's administrator may connect a server of their own;
	// a browser sent there can be sent on to another connection's provider,
	// and that provider's code comes back to the URL registered for **its**
	// connection, carrying the first flow's state. With one callback for every
	// connection that code was exchanged at the first server, which is the
	// code handed to whoever runs it.
	t.Run("an answer at another connection's door is refused, and its code goes nowhere", func(t *testing.T) {
		x := require.New(t)
		honest := idptest.New(t, "login-app")
		theirs := idptest.New(t, "login-app")
		d := serve(t)
		d.connect(t, honest, "entra")
		d.connect(t, theirs, "theirs")
		d.hydra.raise("c1", "contoso-web")

		b := d.browser(t)
		res, err := b.Get(d.app.URL + "/provider?login_challenge=c1&connection=theirs")
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusFound, res.StatusCode)
		to, err := url.Parse(res.Header.Get("location"))
		x.NoError(err)
		x.Equal(d.app.URL+"/callback/contoso/theirs", to.Query().Get("redirect_uri"))

		// What the other provider would have answered with, at the URL it is
		// registered with, on this flow's state.
		res, err = b.Get(d.app.URL + "/callback/contoso/entra?code=the-code&state=" + url.QueryEscape(to.Query().Get("state")))
		x.NoError(err)
		defer res.Body.Close()
		x.Equal(http.StatusBadRequest, res.StatusCode)

		x.Zero(theirs.Exchanges.Load(), "a code that came back through another connection's door was handed to this one's token endpoint")
		x.Zero(honest.Exchanges.Load())
		_, told := d.hydra.said()
		x.False(told)
	})
}

// identity links contoso's erin to a subject at a connection, the way an
// operator would: so a sign-in through it is somebody, whatever else it says.
func (d *deployment) identity(t *testing.T, provider, subject string) {
	t.Helper()

	_, err := d.s.Ungated.Identity().Add(t.Context(), rstr.IdentityAddRequest_builder{
		Holder:   rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
		Provider: provider,
		Subject:  subject,
	}.Build())
	require.NoError(t, err)
}

// TestAProviderFlowReachesOnlyItsOwnOperator: the challenge decides which
// tenant's `Connection` rows are read, so fabrikam's client cannot walk into
// contoso's directory.
func TestAProviderFlowReachesOnlyItsOwnOperator(t *testing.T) {
	x := require.New(t)
	p := idptest.New(t, "login-app")
	d := serve(t)

	d.connect(t, p, "entra")
	d.hydra.raise("f1", "fabrikam-web")

	res, err := d.browser(t).Get(d.app.URL + "/provider?login_challenge=f1&connection=entra")
	x.NoError(err)
	defer res.Body.Close()
	x.Equal(http.StatusNotFound, res.StatusCode, "fabrikam reached contoso's provider")
}

// TestATenantWithNoPasswordDrawsNoForm: `/flow` says what roster says.
//
// The page cannot be the place this is decided -- `Vouch.Verify` refuses a
// password for such a tenant either way -- so what is checked here is that the
// two agree, and that the form is not drawn under a door that is shut.
func TestATenantWithNoPasswordDrawsNoForm(t *testing.T) {
	x := require.New(t)
	p := idptest.New(t, "login-app")
	d := serve(t)

	d.connect(t, p, "entra")
	d.hydra.raise("c1", "contoso-web")

	asks := func() (bool, []any) {
		t.Helper()
		res, err := d.browser(t).Get(d.app.URL + "/flow?login_challenge=c1")
		x.NoError(err)
		defer res.Body.Close()
		var v struct {
			Password  bool  `json:"password"`
			Providers []any `json:"providers"`
		}
		x.NoError(json.NewDecoder(res.Body).Decode(&v))

		return v.Password, v.Providers
	}

	// The control: unset is yes, which is what every tenant that has never
	// said reads.
	form, providers := asks()
	x.True(form)
	x.Len(providers, 1)

	tn, err := d.s.Ungated.Tenant().Get(t.Context(), rstr.TenantGetRequest_builder{
		Ref:    rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
		Select: rstr.TenantSelect_builder{DateUpdated: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	_, err = d.s.Ungated.Tenant().Update(t.Context(), rstr.TenantUpdateRequest_builder{
		Ref:         rstr.TenantRef_builder{Id: tn.GetId()}.Build(),
		DateUpdated: tn.GetDateUpdated(),
		Config:      rstr.TenantConfig_builder{Password: proto.Bool(false)}.Build(),
	}.Build())
	x.NoError(err)

	form, providers = asks()
	x.False(form, "the form is drawn under a door roster has shut")
	x.Len(providers, 1, "the directory is still a way in")

	// And the door: the right password, refused.
	_, code := d.signIn(t, d.browser(t), "c1", "erin", password)
	x.Equal(http.StatusUnauthorized, code)
}

// TestSomebodyTheOperatorEnteredIsTheSamePerson is the other half of what a
// deployment asked for: people put in by hand, and people who arrive.
//
// An tenant entering somebody knows their **address**, and not always the
// subject a directory will assert -- one it mints for this app is known to
// nobody before. So the first sign-in is matched by the one and linked to the
// other, and every sign-in after it is the ordinary `Identity` lookup.
func TestSomebodyTheOperatorEnteredIsTheSamePerson(t *testing.T) {
	// `expected` is the whole policy: the people an tenant entered, and
	// nobody else. Before this existed, `invited` was the only refusing policy
	// and it could admit nobody at all through a directory.
	t.Run("expected admits them and refuses a stranger", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Expected() })
		d.connect(t, p, "entra")

		dana := d.entered(t, "dana", "dana@contoso.example")
		p.Subject = "dana-at-entra"
		p.Claims = map[string]any{"email": "Dana@Contoso.Example", "email_verified": true}
		d.hydra.raise("c1", "contoso-web")

		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		subject, _ := d.hydra.told()
		x.Equal(dana.String(), subject, "a new holder was made for somebody already entered")

		// Nobody else.
		p.Subject = "mallory-at-entra"
		p.Claims = map[string]any{"email": "mallory@contoso.example", "email_verified": true}
		d.hydra.raise("c2", "contoso-web")
		res = d.through(t, d.browser(t), "c2", "entra")
		x.Equal(http.StatusForbidden, res.StatusCode)
	})

	// The condition, and the only thing matching adds over what `Email.Add`
	// already is: a directory that lets somebody type an address into their own
	// profile must not thereby hand out whichever account carries it.
	t.Run("an unverified address matches nothing", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Expected() })
		d.connect(t, p, "entra")

		d.entered(t, "dana", "dana@contoso.example")
		p.Subject = "not-dana"
		p.Claims = map[string]any{"email": "dana@contoso.example"}
		d.hydra.raise("c1", "contoso-web")

		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusForbidden, res.StatusCode)
	})

	// And the bug the lookup closes on the other policy: entering somebody in
	// advance used to **break** their sign-in, because the alias an tenant
	// chose is the alias `Enrolling` derives and `Holder.Add` answers
	// AlreadyExists.
	t.Run("enrolling finds them rather than colliding", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Enrolling() })
		d.connect(t, p, "entra")

		dana := d.entered(t, "dana", "dana@contoso.example")
		p.Subject = "dana-at-entra"
		p.Claims = map[string]any{"email": "dana@contoso.example", "email_verified": true}
		d.hydra.raise("c1", "contoso-web")

		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		subject, _ := d.hydra.told()
		x.Equal(dana.String(), subject)

		// And a stranger still gets one, which is what the policy is for.
		p.Subject = "new-at-entra"
		p.Claims = map[string]any{"email": "erin2@contoso.example", "email_verified": true}
		d.hydra.raise("c2", "contoso-web")
		res = d.through(t, d.browser(t), "c2", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)
	})
}

// TestAnAddressNobodyVouchedForInvitesNobody is the other half of an invitation:
// what is **not** one, however verified the arrival at it.
//
// A sign-in matched whatever row held the address, so a row nobody had checked
// was enough -- and two roads to such a row are the holder's own. Whoever wrote
// a victim's address down first was handed the victim when they arrived:
// linked to the squatter's account, and signed in as it. A row names somebody
// arriving when it is proved, or when it is an operator's invitation to
// somebody who has not arrived yet (`arrives.invitation`), and in no other case.
func TestAnAddressNobodyVouchedForInvitesNobody(t *testing.T) {
	const address = "dana@contoso.example"

	// whose answers whose the address is now, and whether anybody proved it.
	whose := func(t *testing.T, d *deployment) (pdid.Id, bool) {
		t.Helper()
		v, err := d.s.Ungated.Email().Get(t.Context(), rstr.EmailGetRequest_builder{
			Ref: rstr.EmailRef_builder{
				At: rstr.EmailRefByAt_builder{TenantId: d.tenant(t).Bytes(), Address: proto.String(address)}.Build(),
			}.Build(),
			Select: rstr.EmailSelect_builder{
				DateVerified: proto.Bool(true),
				Holder:       rstr.HolderSelect_builder{}.Build(),
			}.Build(),
		}.Build())
		require.NoError(t, err)

		return idOf(t, v.GetHolder().GetId()), v.GetDateVerified() != nil
	}

	// A connection that lets its users say any address and checks none --
	// any directory's administrator, through Microsoft's sign-in for any
	// account -- and the address arriving unchecked is kept on the squatter's
	// row, with the directory as its voucher.
	t.Run("a directory's unchecked word", func(t *testing.T) {
		x := require.New(t)
		anyone := idptest.New(t, "login-app")
		honest := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Enrolling() })
		d.connect(t, anyone, "anyone")
		d.connect(t, honest, "entra")

		anyone.Subject = "mallory"
		anyone.Claims = map[string]any{"email": address}
		d.hydra.raise("c1", "contoso-web")
		res := d.through(t, d.browser(t), "c1", "anyone")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		mallory, _ := d.hydra.told()

		// Dana, verified, through a directory that checks.
		honest.Subject = "dana-at-entra"
		honest.Claims = map[string]any{"email": address, "email_verified": true}
		d.hydra.raise("c2", "contoso-web")
		res = d.through(t, d.browser(t), "c2", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		dana, _ := d.hydra.told()
		x.NotEqual(mallory, dana, "dana was signed in as the account that wrote her address down first")

		// And the address followed the proof, to her.
		at, proved := whose(t, d)
		x.Equal(dana, at.String())
		x.True(proved)
	})

	// And the same word on a row nobody signs in to -- the identity that
	// carried it gone, the person never having arrived -- is still a word
	// nobody checked. What a directory did not verify is no invitation,
	// whatever else is true of the row.
	t.Run("a directory's unchecked word, on nobody yet", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Expected() })
		d.connect(t, p, "entra")

		nobody, err := d.s.Ungated.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: d.tenant(t).Bytes()}.Build(),
			Alias:  "nobody",
		}.Build())
		x.NoError(err)
		voucher, err := d.s.Ungated.Identity().Add(t.Context(), rstr.IdentityAddRequest_builder{
			Holder:   rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			Provider: "anyone",
			Subject:  "whoever",
		}.Build())
		x.NoError(err)
		_, err = d.s.Ungated.Email().Add(t.Context(), rstr.EmailAddRequest_builder{
			Holder:    rstr.HolderRef_builder{Id: nobody.GetId()}.Build(),
			Address:   address,
			VouchedBy: rstr.IdentityRef_builder{Id: voucher.GetId()}.Build(),
		}.Build())
		x.NoError(err)

		p.Subject = "dana-at-entra"
		p.Claims = map[string]any{"email": address, "email_verified": true}
		d.hydra.raise("c1", "contoso-web")
		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusForbidden, res.StatusCode, "a directory's unchecked word invited whoever proved the address")
	})

	// An address a person wrote onto their own row, as themselves: their claim
	// about a mailbox, whatever way in they wrote it with -- and they need not
	// still have it, so the claim is read by who wrote it and not by whether
	// they can sign in now.
	t.Run("their own claim", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Expected() })
		d.connect(t, p, "entra")

		mallory, err := d.s.Ungated.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: d.tenant(t).Bytes()}.Build(),
			Alias:  "mallory",
		}.Build())
		x.NoError(err)
		// As her: a frame naming her, which is what any credential of hers
		// resolves to.
		as := frame.Into(t.Context(), frame.New(idOf(t, mallory.GetId()), d.tenant(t), frame.Whole()).WithScope(frame.Only(d.tenant(t))))
		_, err = d.s.Ungated.Email().Add(as, rstr.EmailAddRequest_builder{
			Holder:  rstr.HolderRef_builder{Id: mallory.GetId()}.Build(),
			Address: address,
		}.Build())
		x.NoError(err)

		p.Subject = "dana-at-entra"
		p.Claims = map[string]any{"email": address, "email_verified": true}
		d.hydra.raise("c1", "contoso-web")
		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusForbidden, res.StatusCode, "an address somebody wrote onto their own account invited whoever proved it")
	})

	// An operator's word is an invitation for somebody who has not arrived,
	// and not a way into an account somebody already signs in to: erin has a
	// password, so the address an operator added to her row is not handed to
	// whoever proves that mailbox next.
	t.Run("somebody who has arrived already", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Expected() })
		d.connect(t, p, "entra")

		_, err := d.s.Ungated.Email().Add(t.Context(), rstr.EmailAddRequest_builder{
			Holder:  rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			Address: address,
		}.Build())
		x.NoError(err)

		p.Subject = "dana-at-entra"
		p.Claims = map[string]any{"email": address, "email_verified": true}
		d.hydra.raise("c1", "contoso-web")
		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusForbidden, res.StatusCode, "an operator's address on somebody who signs in already handed them a stranger")
	})

	// And what still names somebody, whoever wrote it: an address they proved.
	// The verified arrival at that mailbox is the person who proved it.
	t.Run("a proved address is still theirs", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Expected() })
		d.connect(t, p, "entra")

		v, err := d.s.Ungated.Email().Add(t.Context(), rstr.EmailAddRequest_builder{
			Holder:  rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			Address: address,
		}.Build())
		x.NoError(err)
		_, err = d.s.Ungated.Email().Patch(t.Context(), rstr.EmailPatchRequest_builder{
			Ref:          rstr.EmailRef_builder{Id: v.GetId()}.Build(),
			DateVerified: timestamppb.Now(),
			DateUpdated:  v.GetDateUpdated(),
		}.Build())
		x.NoError(err)

		p.Subject = "dana-at-entra"
		p.Claims = map[string]any{"email": address, "email_verified": true}
		d.hydra.raise("c1", "contoso-web")
		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		subject, _ := d.hydra.told()
		x.Equal(d.who["contoso"].String(), subject)
	})
}

// tenant is contoso's identifier.
func (d *deployment) tenant(t *testing.T) pdid.Id {
	t.Helper()

	tn, err := d.s.Ungated.Tenant().Get(t.Context(), rstr.TenantGetRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
	}.Build())
	require.NoError(t, err)

	return idOf(t, tn.GetId())
}

func idOf(t *testing.T, b []byte) pdid.Id {
	t.Helper()
	id, err := pdid.From(b)
	require.NoError(t, err)

	return id
}

// TestADottedAddressSignsIn is the derivation, through the whole flow.
//
// A corporate directory hands out `first.last@`, and an alias holds no dots --
// so this reached `acceptLoginRequest` and died at `Holder.Add` with
// InvalidArgument, at the end of an otherwise complete sign-in. `arrives`
// derives a name a row may have now, and the two people whose addresses fold to
// the same word both get in.
func TestADottedAddressSignsIn(t *testing.T) {
	x := require.New(t)
	p := idptest.New(t, "login-app")
	d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Enrolling() })
	d.connect(t, p, "entra")

	named := func(challenge, subject, email string) string {
		t.Helper()
		p.Subject = subject
		p.Claims = map[string]any{"email": email, "email_verified": true}
		d.hydra.raise(challenge, "contoso-web")

		res := d.through(t, d.browser(t), challenge, "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode, "%s could not sign in", email)

		id, _ := d.hydra.told()
		who, err := d.s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
			Ref:    rstr.HolderRef_builder{Id: pdid.MustParse(id).Bytes()}.Build(),
			Select: rstr.HolderSelect_builder{Alias: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)

		return who.GetAlias()
	}

	x.Equal("erin-hart", named("c1", "eh-at-entra", "Erin.Hart@contoso.example"))

	// And the collision: a different person whose address folds to the same
	// word. One of them cannot have the plain name, and neither is refused --
	// a sign-in that fails because somebody signed up first is not something
	// the person at the form can do anything about.
	other := named("c2", "eh2-at-entra", "erin_hart@contoso.example")
	x.NotEqual("erin-hart", other)
	x.Contains(other, "erin-hart-")
}

// TestTheAddressADirectoryHandedOverIsKept.
//
// It was thrown away. The address arrives inside a token the directory signed
// and names the person -- `Enrolling` derives an alias from it -- and then no
// row held it, so the account had no address roster could say and every token
// afterwards was missing the claim a product asked for. Nothing else could put
// it back: the account page's route mints a link and mails it, and this
// deployment has no mail.
func TestTheAddressADirectoryHandedOverIsKept(t *testing.T) {
	address := func(t *testing.T, d *deployment, who pdid.Id) *rstr.Email {
		t.Helper()
		vs, err := d.s.Ungated.Email().List(t.Context(), rstr.EmailListRequest_builder{
			Filters: []*rstr.EmailFilter{rstr.EmailFilter_builder{
				Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build(),
			}.Build()},
		}.Build())
		require.NoError(t, err)
		if len(vs.GetItems()) == 0 {
			return nil
		}

		// Listed narrow and read wide: a list answers what a list answers, and
		// what this is about is the stamp and the voucher.
		v, err := d.s.Ungated.Email().Get(t.Context(), rstr.EmailGetRequest_builder{
			Ref: rstr.EmailRef_builder{Id: vs.GetItems()[0].GetId()}.Build(),
			Select: rstr.EmailSelect_builder{
				All:       proto.Bool(true),
				VouchedBy: rstr.IdentitySelect_builder{All: proto.Bool(true)}.Build(),
			}.Build(),
		}.Build())
		require.NoError(t, err)

		return v
	}

	t.Run("verified, so it is stamped and the token carries it", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Enrolling() })
		d.connect(t, p, "entra")

		p.Subject = "dana-at-entra"
		p.Claims = map[string]any{"email": "Dana@Contoso.Example", "email_verified": true, "name": "Dana"}
		d.hydra.raise("c1", "contoso-web")

		// **One browser for the whole walk.** A second one has no session, so
		// the consent hop reads nobody and fills no claims -- which is a real
		// answer (`grant` handles it) and makes an assertion about claims pass
		// for the wrong reason.
		b := d.browser(t)
		res := d.through(t, b, "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		id, _ := d.hydra.told()
		who := pdid.MustParse(id)

		v := address(t, d, who)
		x.NotNil(v, "the address the directory handed over was thrown away")

		// Normalised on the way in, the way every other write is.
		x.Equal("dana@contoso.example", v.GetAddress())

		// Stamped, because the directory said it had checked.
		x.NotNil(v.GetDateVerified())

		// And **whose word it was**, which is the difference between this and
		// an address somebody typed.
		x.Equal("entra", v.GetVouchedBy().GetProvider())

		// The consequence: a product asking for the `email` scope gets one.
		res, err := b.Get(d.app.URL + "/consent?consent_challenge=c1")
		x.NoError(err)
		defer res.Body.Close()
		_, claims := d.hydra.told()
		x.Equal("dana@contoso.example", claims["email"])
		x.Equal(true, claims["email_verified"])
	})

	// The half that matters for a directory that does not send the claim --
	// which is common, and is why this is not a flag this app decides.
	t.Run("unverified, so it is kept and nothing is claimed", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) { c.Enrol = arrives.Enrolling() })
		d.connect(t, p, "entra")

		p.Subject = "eve-at-entra"
		p.Claims = map[string]any{"email": "eve@contoso.example", "name": "Eve"}
		d.hydra.raise("c1", "contoso-web")

		b := d.browser(t)
		res := d.through(t, b, "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		id, _ := d.hydra.told()

		v := address(t, d, pdid.MustParse(id))
		x.NotNil(v, "the address was dropped for not being verified")
		x.Equal("eve@contoso.example", v.GetAddress())

		// Kept, with the evidence, and **not** stamped: a later decision is
		// made on what the provider said rather than on a flag somebody set.
		x.Nil(v.GetDateVerified())
		x.Equal("entra", v.GetVouchedBy().GetProvider())

		// And the token says nothing, which is `claimsOf`'s rule: the verified
		// address or no claim.
		res, err := b.Get(d.app.URL + "/consent?consent_challenge=c1")
		x.NoError(err)
		defer res.Body.Close()
		_, claims := d.hydra.told()
		x.NotContains(claims, "email")
	})

	// The half that is about **time**: the directory starts saying so after the
	// person has already been linked -- an app registration given `xms_edov`
	// one day -- and the next sign-in is what writes it. It did not: `Known`
	// answered somebody it had a row for before reaching `attest`, so only the
	// sign-in that made the identity ever wrote an address, and everybody who
	// had signed in before the registration changed stayed unproved for good.
	t.Run("verified later, so the next sign-in stamps it", func(t *testing.T) {
		x := require.New(t)
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) {
			c.Enrol = arrives.Enrolling()
			c.Microsoft = p.URL
		})
		d.connect(t, p, "entra")

		p.Subject = "frank-at-entra"
		p.Claims = map[string]any{"email": "frank@contoso.example", "name": "Frank"}
		d.hydra.raise("c1", "contoso-web")
		res := d.through(t, d.browser(t), "c1", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		id, _ := d.hydra.told()
		who := pdid.MustParse(id)
		x.Nil(address(t, d, who).GetDateVerified())

		// Microsoft's word for it, which is the case this was found on.
		p.Claims = map[string]any{"email": "frank@contoso.example", "name": "Frank", "xms_edov": true}
		d.hydra.raise("c2", "contoso-web")
		b := d.browser(t)
		res = d.through(t, b, "c2", "entra")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		again, _ := d.hydra.told()
		x.Equal(id, again, "the second sign-in was somebody else")

		v := address(t, d, who)
		x.NotNil(v.GetDateVerified(), "a directory that started saying so was not believed")
		x.Equal("entra", v.GetVouchedBy().GetProvider())

		res, err := b.Get(d.app.URL + "/consent?consent_challenge=c2")
		x.NoError(err)
		defer res.Body.Close()
		_, claims := d.hydra.told()
		x.Equal("frank@contoso.example", claims["email"])
	})
}

// TestAProfileIsFilledFromTheProviderWhereItHasNothing is a tenant's `fill`
// through the whole round trip, in Entra's shape: a name in the token, and the
// picture behind userinfo and a token -- the one moment anything here has one.
func TestAProfileIsFilledFromTheProviderWhereItHasNothing(t *testing.T) {
	// erin is contoso's person, linked to the directory's subject, with
	// whatever the directory will say about them.
	erin := func(t *testing.T, fill bool, photo []byte) (*idptest.Idp, *deployment) {
		t.Helper()
		p := idptest.New(t, "login-app")
		d := serve(t)
		d.connect(t, p, "entra")
		d.profile(t, rstr.TenantProfile_builder{Fill: fill}.Build())

		_, err := d.s.Ungated.Identity().Add(t.Context(), rstr.IdentityAddRequest_builder{
			Holder:   rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			Provider: "entra",
			Subject:  "erin-at-entra",
		}.Build())
		require.NoError(t, err)

		p.Subject = "erin-at-entra"
		p.Claims = map[string]any{"name": "Erin Hart"}
		p.UserInfo = map[string]any{"picture": p.URL + "/photo"}
		p.Photo = photo

		return p, d
	}
	signIn := func(t *testing.T, d *deployment, challenge string) {
		t.Helper()
		d.hydra.raise(challenge, "contoso-web")
		res := d.through(t, d.browser(t), challenge, "entra")
		require.Equal(t, http.StatusSeeOther, res.StatusCode, "the sign-in did not finish")
	}
	profile := func(t *testing.T, d *deployment) (*rstr.Profile, []string) {
		t.Helper()
		v, err := d.s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
			Ref: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
		}.Build())
		require.NoError(t, err)
		// The files its row refers to, by digest: a picture is both.
		sizes := []string{}
		for _, a := range []*pdpb.Asset{v.GetPortraitSmall(), v.GetPortraitLarge()} {
			if a.HasRef() {
				sizes = append(sizes, a.GetRef().GetDigest())
			}
		}

		return v.GetProfile(), sizes
	}

	t.Run("filled, and the picture fetched with the token", func(t *testing.T) {
		x := require.New(t)
		p, d := erin(t, true, face(t, 200))

		signIn(t, d, "c1")
		got, sizes := profile(t, d)
		x.Equal("Erin Hart", got.GetDisplayName())
		x.Len(sizes, 2, "a picture is kept at both sizes")
		x.Empty(got.GetPicture(), "a URL only a token can fetch was kept for browsers")
		x.EqualValues(1, p.Photos.Load())

		// Somebody with a picture is not asked about again: the next sign-in
		// fetches nothing from the directory.
		signIn(t, d, "c2")
		x.EqualValues(1, p.Photos.Load(), "a picture was fetched for somebody who has one")
	})

	t.Run("not unless the tenant says so", func(t *testing.T) {
		x := require.New(t)
		p, d := erin(t, false, face(t, 200))

		signIn(t, d, "c1")
		got, sizes := profile(t, d)
		x.Empty(got.GetDisplayName())
		x.Empty(sizes)
		x.Zero(p.Photos.Load())
	})

	// A directory answering with something that is not a picture costs the
	// picture and nothing else: the person is signed in, and the name is
	// still theirs.
	t.Run("and a picture that cannot be kept does not stop a sign-in", func(t *testing.T) {
		x := require.New(t)
		_, d := erin(t, true, []byte("<html>not a picture</html>"))

		signIn(t, d, "c1")
		got, sizes := profile(t, d)
		x.Equal("Erin Hart", got.GetDisplayName())
		x.Empty(sizes)
	})
}

// profile is what contoso says about filling its people's profiles, written
// as the deployment writes it -- which a Slack reference has to be.
func (d *deployment) profile(t *testing.T, how *rstr.TenantProfile) {
	t.Helper()
	_, err := d.s.Ungated.Tenant().Patch(t.Context(), rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Alias: proto.String("contoso")}.Build(),
		Config:           rstr.TenantConfig_builder{Profile: how}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(t, err)
}

// face is a picture a directory might hold of somebody.
func face(t *testing.T, side int) []byte {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, side, side))))

	return b.Bytes()
}

// TestATenantsSlackFillsWhatTheProfileLacks is a tenant that names its Slack
// workspace: it is filled from the person's Slack profile, found by the address
// they signed in with -- the real name and the picture they chose -- and its
// directory is asked for nothing.
func TestATenantsSlackFillsWhatTheProfileLacks(t *testing.T) {
	// slack is a workspace with erin in it, counting the questions it is asked.
	slack := func(t *testing.T) (*httptest.Server, *atomic.Int32) {
		t.Helper()
		asked := &atomic.Int32{}
		img := face(t, 200)
		var s *httptest.Server
		m := http.NewServeMux()
		m.HandleFunc("/users.lookupByEmail", func(w http.ResponseWriter, r *http.Request) {
			asked.Add(1)
			w.Header().Set("content-type", "application/json")
			if r.Header.Get("authorization") != "Bearer xoxb-test" || r.URL.Query().Get("email") != "erin@contoso.example" {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "users_not_found"})

				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "user": map[string]any{"profile": map[string]any{
				"real_name": "Erin Hart", "image_512": s.URL + "/erin.png", "is_custom_image": true,
			}}})
		})
		m.HandleFunc("/erin.png", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(img) })
		s = httptest.NewServer(m)
		t.Cleanup(s.Close)

		return s, asked
	}
	erin := func(t *testing.T, s *httptest.Server, email string) (*idptest.Idp, *deployment) {
		t.Helper()
		p := idptest.New(t, "login-app")
		d := serveAs(t, login.Skip, func(c *login.Config) {
			c.SlackAPI = s.URL

			// What the deployment resolves a reference with; the token it
			// names is the workspace's.
			c.Secret = func(ref string) (string, error) {
				if ref != "env:CONTOSO_SLACK" {
					return "", errors.New("not a reference this deployment has")
				}

				return "xoxb-test", nil
			}
		})
		d.connect(t, p, "entra")
		d.profile(t, rstr.TenantProfile_builder{Fill: true, SlackSecretRef: "env:CONTOSO_SLACK"}.Build())
		_, err := d.s.Ungated.Identity().Add(t.Context(), rstr.IdentityAddRequest_builder{
			Holder:   rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			Provider: "entra",
			Subject:  "erin-at-entra",
		}.Build())
		require.NoError(t, err)

		// What the directory would say, which nobody is to read -- but for
		// the address, which is who Slack is asked about and is one the
		// directory checked.
		p.Subject = "erin-at-entra"
		p.Claims = map[string]any{"name": "Erin of Entra", "email": email, "email_verified": true}
		p.UserInfo = map[string]any{"picture": p.URL + "/photo"}
		p.Photo = face(t, 200)

		return p, d
	}
	signIn := func(t *testing.T, d *deployment, challenge string) *rstr.Holder {
		t.Helper()
		d.hydra.raise(challenge, "contoso-web")
		res := d.through(t, d.browser(t), challenge, "entra")
		require.Equal(t, http.StatusSeeOther, res.StatusCode, "the sign-in did not finish")
		v, err := d.s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
			Ref: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
		}.Build())
		require.NoError(t, err)

		return v
	}

	t.Run("from Slack, and not from the directory", func(t *testing.T) {
		x := require.New(t)
		s, asked := slack(t)
		p, d := erin(t, s, "erin@contoso.example")

		v := signIn(t, d, "c1")
		x.Equal("Erin Hart", v.GetProfile().GetDisplayName())
		x.True(v.GetPortraitSmall().HasRef() && v.GetPortraitLarge().HasRef(), "a picture is kept at both sizes")
		x.Zero(p.Photos.Load(), "the directory was asked for a picture Slack was to give")
		x.EqualValues(1, asked.Load())

		// Filled once: a second sign-in asks Slack nothing.
		signIn(t, d, "c2")
		x.EqualValues(1, asked.Load(), "Slack was asked about somebody with nothing blank")
	})

	t.Run("and somebody Slack does not have is left as they were", func(t *testing.T) {
		x := require.New(t)
		s, _ := slack(t)
		p, d := erin(t, s, "erin.elsewhere@contoso.example")

		v := signIn(t, d, "c1")
		x.Empty(v.GetProfile().GetDisplayName(), "the directory's name was used for a tenant on Slack")
		x.False(v.GetPortraitSmall().HasRef() || v.GetPortraitLarge().HasRef())
		x.Zero(p.Photos.Load())
	})
}
