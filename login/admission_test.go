package login_test

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/login"
	"github.com/lesomnus/roster/login/admission"
	"github.com/lesomnus/roster/rstr"
)

const (
	wikiSignIn    = "/login.Wiki/SignIn"
	payrollSignIn = "/login.Payroll/SignIn"
)

func restrictErin(t *testing.T) func(*deployment, *login.Config) {
	return func(d *deployment, c *login.Config) {
		c.Remember = time.Hour
		c.Admission = []admission.Policy{{
			Tenant:  d.tenantOf(t, "contoso"),
			Holders: []string{d.who["contoso"].String()},
			Clients: []admission.Client{
				{ID: "contoso-web", Permission: wikiSignIn},
				{ID: "contoso-mobile", Permission: payrollSignIn},
			},
		}}
	}
}

func (d *deployment) nominee(t *testing.T) (*rstr.TenantRef, *rstr.HolderRef) {
	t.Helper()
	tenant := rstr.TenantRef_builder{Id: d.tenant(t).Bytes()}.Build()
	app := rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
		Tenant: tenant, Alias: proto.String("login-app"),
	}.Build()}.Build()

	return tenant, app
}

// The tenant's nominee can read grants. Erin can sign in to the wiki through
// a group of that nominee. No GroupExposure or extra delegation is involved.
func (d *deployment) admitToWiki(t *testing.T) (*rstr.GroupMembershipRef, *rstr.BindingRef) {
	t.Helper()
	x := require.New(t)
	ctx, u := t.Context(), d.s.Ungated
	tenant, app := d.nominee(t)
	reader, err := u.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: tenant, Alias: "read-admission", Methods: []string{rstr.HolderService_Reaches_FullMethodName},
	}.Build())
	x.NoError(err)
	lookup, err := u.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: reader.GetId()}.Build(), Holder: app,
	}.Build())
	x.NoError(err)

	role, err := u.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: tenant, App: app, Alias: "wiki-login", Methods: []string{wikiSignIn},
	}.Build())
	x.NoError(err)
	g, err := u.Group().Add(ctx, rstr.GroupAddRequest_builder{
		Tenant: tenant, App: app, Alias: "wiki-users",
	}.Build())
	x.NoError(err)
	group := rstr.GroupRef_builder{Id: g.GetId()}.Build()
	_, err = u.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Group: group,
	}.Build())
	x.NoError(err)
	member, err := u.GroupMembership().Add(ctx, rstr.GroupMembershipAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(), Group: group,
	}.Build())
	x.NoError(err)

	return rstr.GroupMembershipRef_builder{Id: member.GetId()}.Build(), rstr.BindingRef_builder{Id: lookup.GetId()}.Build()
}

// An external account can be recognized before the client is allowed.
func TestRefusedLoginLeavesProfileInitializationForTheFirstSuccess(t *testing.T) {
	x := require.New(t)
	g, d := serveGitHub(t, arrives.Invited(), restrictErin(t))
	d.identity(t, "github", "583231")
	d.admitToWiki(t)
	ref := rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build()
	name := func() string {
		v, err := d.s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		return v.GetProfile().GetDisplayName()
	}
	d.hydra.raiseWith("refused", "contoso-mobile", "openid")
	back := d.through(t, d.browser(t), "refused", "github")
	x.Equal("/refused", back.Header.Get("Location"))
	x.Empty(name())
	g.User["name"] = "The first accepted name"
	d.hydra.raiseWith("accepted", "contoso-web", "openid")
	d.through(t, d.browser(t), "accepted", "github")
	x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs("accepted"))
	x.Equal("The first accepted name", name())
}

// One browser signs in once. Registration at Hydra and a remembered login
// still leave two decisions to make for two clients, even with openid alone.
func TestAdmissionChecksEachClientOfARememberedSession(t *testing.T) {
	x := require.New(t)
	_, d := serveGitHub(t, arrives.Invited(), restrictErin(t))
	d.identity(t, "github", "583231")
	d.admitToWiki(t)
	b := d.browser(t)
	erin := d.who["contoso"].String()
	d.hydra.raiseWith("first", "contoso-web", "openid")
	back := d.through(t, b, "first", "github")
	x.Equal(http.StatusSeeOther, back.StatusCode)
	x.Equal(erin, d.hydra.acceptedAs("first"))
	res := d.get(t, b, back.Header.Get("Location"))
	x.Equal(http.StatusSeeOther, res.StatusCode)
	x.Equal("/done", res.Header.Get("Location"))

	for _, c := range []struct{ challenge, client string }{
		{"payroll", "contoso-mobile"},
		{"new", "contoso-new"},
	} {
		d.hydra.raiseWith(c.challenge, c.client, "openid")
		d.hydra.remembers(c.challenge, c.client, erin)
		res := d.get(t, b, "/login?login_challenge="+c.challenge+"&client_id=contoso-web")
		x.Equal(http.StatusSeeOther, res.StatusCode)
		x.Empty(d.hydra.acceptedAs(c.challenge))
		x.Equal("access_denied", d.hydra.refusedLogin(c.challenge))
		x.Equal("/refused", res.Header.Get("Location"))
	}

	// The refusal leaves this browser signed in for the wiki. Its grant
	// confers no right to read the group name, even when asking for groups.
	d.hydra.raiseWith("wiki", "contoso-web", "openid", "groups")
	d.hydra.remembers("wiki", "contoso-web", erin)
	res = d.get(t, b, "/login?login_challenge=wiki")
	x.Equal(http.StatusSeeOther, res.StatusCode)
	x.Equal(erin, d.hydra.acceptedAs("wiki"))
	x.Equal("/consent?consent_challenge=wiki", res.Header.Get("Location"))
	res = d.get(t, b, res.Header.Get("Location"))
	x.Equal("/done", res.Header.Get("Location"))
	_, claims := d.hydra.told()
	x.Equal([]any{}, claims["groups"])

	// A fresh callback for the same linked GitHub account cannot skip the check.
	d.hydra.raiseWith("again", "contoso-mobile", "openid", "groups")
	back = d.through(t, d.browser(t), "again", "github")
	x.Equal(http.StatusSeeOther, back.StatusCode)
	x.Equal("/refused", back.Header.Get("Location"))
	x.Empty(d.hydra.acceptedAs("again"))
	x.Equal("access_denied", d.hydra.refusedLogin("again"))
}

// Remove the membership directly, with no watch event or clock advance.
// A screen left open before the change must check again on its yes.
func TestAdmissionChecksTheCurrentGrantAtConsent(t *testing.T) {
	for _, tc := range []struct {
		name       string
		how        login.Consent
		remembered bool
		device     bool
		screen     bool
	}{
		{name: "automatic", how: login.Skip},
		{name: "remembered", how: login.Ask, remembered: true},
		{name: "manual", how: login.Ask, screen: true},
		{name: "device", how: login.Skip, remembered: true, device: true, screen: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			d := serveFor(t, tc.how, nil, nil, restrictErin(t))
			member, _ := d.admitToWiki(t)
			b := d.browser(t)
			d.hydra.raiseWith("wiki", "contoso-web", "openid")
			if tc.device {
				d.hydra.printedFor("wiki", "contoso-web")
			}
			to, code := d.signIn(t, b, "wiki", "erin", password)
			x.Equal(http.StatusOK, code)
			x.Equal("/consent?consent_challenge=wiki", to)
			if tc.remembered {
				d.hydra.consents("wiki")
			}
			if tc.screen {
				res := d.get(t, b, to)
				x.Equal(http.StatusOK, res.StatusCode)
			}
			_, err := d.s.Ungated.GroupMembership().Erase(t.Context(), member)
			x.NoError(err)
			if tc.screen {
				res, err := b.PostForm(d.app.URL+"/consent", url.Values{
					"consent_challenge": {"wiki"}, "allow": {"1"},
				})
				x.NoError(err)
				code, to := whereTo(t, res)
				x.Equal(http.StatusOK, code)
				x.Equal("/denied", to)
			} else {
				res := d.get(t, b, to)
				x.Equal(http.StatusSeeOther, res.StatusCode)
				x.Equal("/denied", res.Header.Get("Location"))
			}
			d.hydra.mu.Lock()
			defer d.hydra.mu.Unlock()
			x.Equal("access_denied", d.hydra.refusal)
			x.Equal(1, d.hydra.refusals["wiki"])
			x.Zero(d.hydra.grants["wiki"])
		})
	}
}

func TestAdmissionRequiresALiveGrantLookup(t *testing.T) {
	x := require.New(t)
	d := serveFor(t, login.Skip, nil, nil, restrictErin(t))
	_, lookup := d.admitToWiki(t)
	b := d.browser(t)
	d.hydra.raiseWith("first", "contoso-web", "openid")
	to, code := d.signIn(t, b, "first", "erin", password)
	x.Equal(http.StatusOK, code)
	x.Equal("/consent?consent_challenge=first", to)

	// Only the nominee lost Reaches. Erin still has the exact same grant.
	_, err := d.s.Ungated.Binding().Erase(t.Context(), lookup)
	x.NoError(err)
	res := d.get(t, b, to)
	x.Equal(http.StatusBadGateway, res.StatusCode)
	d.hydra.raiseWith("second", "contoso-web", "openid")
	_, code = d.signIn(t, d.browser(t), "second", "erin", password)
	x.Equal(http.StatusBadGateway, code)
	x.Empty(d.hydra.acceptedAs("second"))
	x.Empty(d.hydra.refusedLogin("second"))
	x.Zero(d.hydra.refusedConsent("first"))
	d.hydra.mu.Lock()
	defer d.hydra.mu.Unlock()
	x.Zero(d.hydra.grants["first"])
}

// Two tenants share a registered client, a password and a holder alias.
// Only the first tenant restricts all of its people.
func TestAdmissionUsesTheTenantOfTheFlow(t *testing.T) {
	x := require.New(t)
	d := serveFor(t, login.Skip, nil, nil, func(d *deployment, c *login.Config) {
		c.Admission = []admission.Policy{{Tenant: d.tenantOf(t, "contoso")}}
	})
	const (
		here  = "https://contoso.app.test/callback"
		there = "https://fabrikam.app.test/callback"
	)
	d.hydra.commandLine("first", "shared", here, here, there)
	to, code := d.signIn(t, d.browser(t), "first", "erin", password)
	x.Equal(http.StatusOK, code)
	x.Equal("/refused", to)
	x.Empty(d.hydra.acceptedAs("first"))
	x.Equal("access_denied", d.hydra.refusedLogin("first"))

	d.hydra.commandLine("second", "shared", there, here, there)
	_, code = d.signIn(t, d.browser(t), "second", "erin", password)
	x.Equal(http.StatusOK, code)
	x.Equal(d.who["fabrikam"].String(), d.hydra.acceptedAs("second"))
	x.Zero(d.askedOf(rstr.HolderService_Reaches_FullMethodName))
}

// An explicit selection leaves other holders alone, even in the same tenant
// and even where the nominee has no permission to look up grants.
func TestAdmissionSelectsHoldersByID(t *testing.T) {
	x := require.New(t)
	d := serveFor(t, login.Skip, nil, nil, restrictErin(t))
	dana := addPerson(t, t.Context(), d, "dana")
	_, err := d.s.Ungated.Credential().Set(t.Context(), rstr.CredentialSetRequest_builder{
		Holder: rstr.HolderRef_builder{Id: dana.Bytes()}.Build(), Secret: []byte(password),
	}.Build())
	x.NoError(err)
	d.saidOf(t, "dana", "contoso", "dana", "openid")
	x.Equal(dana.String(), d.hydra.acceptedAs("dana"))
	x.Zero(d.askedOf(rstr.HolderService_Reaches_FullMethodName))
	d.hydra.mu.Lock()
	defer d.hydra.mu.Unlock()
	x.Equal(1, d.hydra.grants["dana"])
}

// A permission can appear in Reaches.methods at the nominee and in
// Reaches.everywhere at a different app. Neither admits Erin to payroll.
func TestAdmissionRequiresATenantWideGrantAtTheNominee(t *testing.T) {
	x := require.New(t)
	d := serveFor(t, login.Skip, nil, nil, restrictErin(t))
	d.admitToWiki(t)
	ctx, u := t.Context(), d.s.Ungated
	tenant, app := d.nominee(t)
	erin := rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build()
	payroll := func(owner *rstr.HolderRef, alias string) *rstr.RoleRef {
		role, err := u.Role().Add(ctx, rstr.RoleAddRequest_builder{
			Tenant: tenant, App: owner, Alias: alias, Methods: []string{payrollSignIn},
		}.Build())
		x.NoError(err)

		return rstr.RoleRef_builder{Id: role.GetId()}.Build()
	}

	site, err := u.Site().Add(ctx, rstr.SiteAddRequest_builder{Tenant: tenant, Alias: "seoul"}.Build())
	x.NoError(err)
	role := payroll(app, "payroll")
	_, err = u.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Holder: erin, Role: role, Site: rstr.SiteRef_builder{Id: site.GetId()}.Build(),
	}.Build())
	x.NoError(err)
	other := rstr.HolderRef_builder{Id: addPerson(t, ctx, d, "other-app").Bytes()}.Build()
	_, err = u.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Holder: erin, Role: payroll(other, "other-payroll"),
	}.Build())
	x.NoError(err)

	d.hydra.raiseWith("limited", "contoso-mobile", "openid")
	to, code := d.signIn(t, d.browser(t), "limited", "erin", password)
	x.Equal(http.StatusOK, code)
	x.Equal("/refused", to)
	x.Empty(d.hydra.acceptedAs("limited"))
	x.Equal("access_denied", d.hydra.refusedLogin("limited"))

	_, err = u.Binding().Add(ctx, rstr.BindingAddRequest_builder{Holder: erin, Role: role}.Build())
	x.NoError(err)
	d.hydra.raiseWith("whole", "contoso-mobile", "openid")
	_, code = d.signIn(t, d.browser(t), "whole", "erin", password)
	x.Equal(http.StatusOK, code)
	x.Equal(d.who["contoso"].String(), d.hydra.acceptedAs("whole"))
}

// A change over the wire is also news for existing consents. The watcher
// must ask Hydra to revoke the wiki alone, leaving payroll and SSO in place.
func TestAdmissionCarriesMembershipRemovalToHydra(t *testing.T) {
	x := require.New(t)
	d := serveFor(t, login.Skip, nil, nil, restrictErin(t))
	member, _ := d.admitToWiki(t)
	ctx, u := t.Context(), d.s.Ungated
	tenant, app := d.nominee(t)
	erin := d.who["contoso"]
	role, err := u.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: tenant, App: app, Alias: "payroll", Methods: []string{payrollSignIn},
	}.Build())
	x.NoError(err)
	_, err = u.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: erin.Bytes()}.Build(),
	}.Build())
	x.NoError(err)

	// The operator removing the membership must hold what it gives.
	_, err = u.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{
			Tenant: tenant, Alias: proto.String("wiki-login"),
		}.Build()}.Build(),
		Holder: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Tenant: tenant, Alias: proto.String("poker"),
		}.Build()}.Build(),
	}.Build())
	x.NoError(err)
	d.saidOf(t, "wiki", "contoso", "erin", "openid")
	x.Equal(erin.String(), d.hydra.acceptedAs("wiki"))

	listen(t, d).open()
	removed, err := rstr.NewGroupMembershipServiceClient(d.conn).Erase(d.ops, member)
	x.NoError(err)
	x.True(removed.GetErased())
	x.Eventually(func() bool {
		d.hydra.mu.Lock()
		defer d.hydra.mu.Unlock()

		return len(d.hydra.revoked) > 0
	}, 10*time.Second, 20*time.Millisecond)
	x.Zero(d.hydra.times(erin.String()))
	x.NotContains(d.hydra.ungrants(), erin.String())
	d.hydra.mu.Lock()
	defer d.hydra.mu.Unlock()
	x.Equal(1, d.hydra.grants["wiki"])
	x.Equal([]url.Values{{"subject": {erin.String()}, "client": {"contoso-web"}}}, d.hydra.revoked)
}

// With prompt=login a signed-in person can prove a code alone at /again.
// Their first sign-in may have happened while they still held the grant.
func TestAdmissionRechecksACodeOnlyLogin(t *testing.T) {
	x := require.New(t)
	d := serveFor(t, login.Skip, nil, nil, restrictErin(t))
	member, _ := d.admitToWiki(t)
	erin := d.who["contoso"]
	seed := d.enrolApp(t, erin, "phone")
	b := d.browser(t)
	d.withCode(t, b, "first", seed)
	x.Equal(erin.String(), d.hydra.acceptedAs("first"))

	d.askedAgain("again")
	_, err := d.s.Ungated.GroupMembership().Erase(t.Context(), member)
	x.NoError(err)
	code, to := whereTo(t, d.codeAgain(t, b, "again", "phone", nextCode(seed)))
	x.Equal(http.StatusOK, code)
	x.Equal("/refused", to)
	x.Empty(d.hydra.acceptedAs("again"))
	x.Equal("access_denied", d.hydra.refusedLogin("again"))
}
