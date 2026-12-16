package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/z"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/idptest"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/pd"
)

// A portal of workspaces, walked whole (#706, #707, #708, #709): a service
// where somebody signs in once, sees their workspaces, makes one, and sets how
// people sign in to it, built on roster with one deployment key and nothing
// else. `docs/portal.md` is the page this walk holds, step by step.
//
// The portal is its key and the methods it calls. Whatever the walk needs done
// that the key cannot do is an operator's, done at the box before the portal
// starts: the portal's own tenant, the documents, the template and the key.

// portalDocument is the portal's own document: what it sets in a workspace it
// was installed in, called narrowed there, as its holder. It serves nothing of
// its own, so the template installs it with nobody administering it.
const portalDocument = `kind: App
name: portal
releases:
  - allow:
      - /roster.TenantService/Get
      - /roster.TenantService/Update
      - /roster.ConnectionService/Add
      - /roster.HolderService/Add
      - /roster.EmailService/Add
      - /roster.HolderService/Invite
      - /roster.BindingService/Add
`

// The provider the portal's people sign in through, and a workspace's from
// the template: one issuer and one client, so an account at the one is an
// account at the other.
const (
	portalIssuer = "https://accounts.google.com"
	portalClient = "portal-client"
)

// portalDeployment is what the operator declares, with `document` the
// portal's: the three documents under
// `apps:`, the template `workspace`, `login.enrol: enrolling` so that the
// portal's own tenant takes strangers its provider vouches for, and the user
// console's sign-in on the data plane.
func portalDeployment(t *testing.T, document string) func(*cmd.Config) {
	t.Helper()

	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}
	apps := []string{
		write("portal.yaml", document),
		write("loft.yaml", loftDocument),
		write("board.yaml", boardDocument),
	}

	return func(c *cmd.Config) {
		c.Apps = apps
		c.Login.Enrol = "enrolling"
		c.SignIn.Enabled = true
		c.Tenant.Templates = map[string]cmd.TenantTemplate{"workspace": {
			Hosts: []string{"{alias}.loft.example"},
			Connections: []cmd.ConnectionKeys{{
				Name: "google", Issuer: portalIssuer, ClientId: portalClient, SecretRef: "env:GOOGLE_CLIENT_SECRET",
			}},
			Config: &cmd.Settings{
				Password:  z.Ptr(false),
				Enrol:     z.Ptr("invited"),
				FrontDoor: z.Ptr("https://account.loft.example"),
			},
			Apps: []string{"portal", "loft"},
		}}
	}
}

// at is a call with `token`, narrowed with `roster-at` to `where`: a name a
// tenant answers at, or `@alias`.
func at(ctx context.Context, token, where string) context.Context {
	return metadata.AppendToOutgoingContext(bearing(ctx, token), front.HeaderAt, where)
}

// TestAPortalOfWorkspacesIsBuiltWithOneKey walks a portal from the operator's
// setting it up to a workspace its owner ended it in, a subtest a step, over
// the wire, on a deployment built as `serve` builds one. The portal's key lists
// `Provision`, `WhoseAddress` and `Install`, and nothing else; every call it
// makes narrowed to a workspace is answered as the portal's holder there, and
// is held to what the portal's document gave that holder.
func TestAPortalOfWorkspacesIsBuiltWithOneKey(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := frontedDeployment(t, portalDeployment(t, portalDocument))

	// The operator, at the box, once: the two front doors' keys, the
	// portal's own tenant with a name and the connection people sign in to the
	// portal through, and the portal's key.
	door, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)
	account, _, err := provisionAccount(ctx, s, "", "")
	x.NoError(err)

	pt, err := s.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{
		Alias:  "portal",
		Config: rstr.TenantConfig_builder{Password: z.Ptr(false), Enrol: rstr.TenantEnrol_TENANT_ENROL_ENROLLING}.Build(),
	}.Build())
	x.NoError(err)
	portalTenant := pt.GetId()
	portalAt := rstr.TenantRef_builder{Id: portalTenant}.Build()
	for _, c := range []*rstr.ConnectionAddRequest{
		rstr.ConnectionAddRequest_builder{Tenant: portalAt, Name: "google", Issuer: portalIssuer, ClientId: portalClient}.Build(),
		// A provider no template has, for step 9.
		rstr.ConnectionAddRequest_builder{Tenant: portalAt, Name: "elsewhere", Issuer: "https://id.elsewhere.example", ClientId: portalClient}.Build(),
	} {
		_, err = s.Ungated.Connection().Add(ctx, c)
		x.NoError(err)
	}
	answersAt(t, s, portalTenant, "portal.example")

	portal := keyOf(t, s, "portal",
		rstr.TenantService_Provision_FullMethodName,
		rstr.FrontService_WhoseAddress_FullMethodName,
		rstr.TenantService_Install_FullMethodName,
	)
	conn := served(t, s)
	tenants := rstr.NewTenantServiceClient(conn)
	whose := func(t *testing.T, address string) []*rstr.FrontAddressee {
		t.Helper()
		v, err := rstr.NewFrontServiceClient(conn).WhoseAddress(bearing(t.Context(), portal),
			rstr.FrontWhoseAddressRequest_builder{Address: address}.Build())
		require.NoError(t, err)
		return v.GetItems()
	}

	// The Login App's half of a sign-in at the portal: the provider's word
	// about who came back, as `arrives` takes it in every front door, under
	// the portal's tenant's policy.
	login := arrives.New(rstr.NewClient(conn), nil)
	arrive := func(t *testing.T, who arrives.Caller) []byte {
		t.Helper()
		tenant, err := pdid.From(portalTenant)
		require.NoError(t, err)
		who.Tenant = tenant
		who.TenantAlias = "portal"
		id, err := login.Known(at(t.Context(), door, front.AtTenant("portal")),
			arrives.Tenanted(rstr.TenantEnrol_TENANT_ENROL_ENROLLING), &who)
		require.NoError(t, err)
		signedIn, err := signsInAs(t, conn, door, "portal", who.Provider, who.Subject)
		require.NoError(t, err)
		require.Equal(t, id.Bytes(), signedIn)
		return signedIn
	}

	// The company's own IdP, which a workspace's owner brings in step 5.
	acmeIdp := idptest.New(t, "roster-at-acme")

	var (
		alice     []byte // her `sub` at the portal
		workspace *rstr.Tenant
		admin     []byte // @acme/admin, who she is there
		acme      *rstr.TenantRef
	)

	// Each step stands on the one before it, so the walk stops at the first
	// that fails.
	step := func(name string, f func(t *testing.T)) {
		if !t.Run(name, f) {
			t.FailNow()
		}
	}

	step("1. alice signs in to the portal", func(t *testing.T) {
		alice = arrive(t, arrives.Caller{
			Provider: "google", Subject: "g-alice",
			Email: "alice@example.com", Verified: true, Name: "Alice",
		})
	})

	step("2. her address is in the portal's tenant alone", func(t *testing.T) {
		x := require.New(t)
		got := whose(t, "alice@example.com")
		x.Len(got, 1, "she has a workspace before she made one")
		x.Equal(portalTenant, got[0].GetTenant())
		x.Equal(alice, got[0].GetHolder())
		x.True(got[0].GetProved(), "the address her provider vouched for is not proved")
	})

	step("3. a workspace is made for her, and she signs in there", func(t *testing.T) {
		x := require.New(t)
		ctx := t.Context()

		// The portal's own record of the workspace, by an identifier it
		// chose, so that asked again it is told and makes no second one.
		id := pdid.New(pd.TenantDomain).Bytes()
		ask := func() (*rstr.TenantProvisionResponse, error) {
			return tenants.Provision(bearing(ctx, portal), rstr.TenantProvisionRequest_builder{
				Template: "workspace", Id: id, Alias: "acme", Name: "Acme", Owner: alice,
			}.Build())
		}
		v, err := ask()
		x.NoError(err)
		workspace = v.GetTenant()
		acme = rstr.TenantRef_builder{Id: workspace.GetId()}.Build()
		x.Equal(id, workspace.GetId())
		x.Empty(v.GetInvitation(), "an owner who brought her account was invited")

		_, err = ask()
		x.Equal(codes.AlreadyExists, status.Code(err), "a portal that asked again made a second workspace: %v", err)

		// At the workspace's own name, with the same account: a sign-in of
		// its own, which the portal's is not.
		admin = adminOf(t, s, "acme")
		signedIn, err := signsInAt(t, conn, door, "acme.loft.example", "google", "g-alice")
		x.NoError(err)
		x.Equal(admin, signedIn, "her account did not sign her in as the workspace's administrator")
		x.NotEqual(alice, admin, "she is one person in two tenants, and two holders")
	})

	step("4. her address is in both, and which is the workspace is told", func(t *testing.T) {
		x := require.New(t)
		got := map[string][]byte{}
		for _, v := range whose(t, "alice@example.com") {
			x.True(v.GetProved())
			got[string(v.GetTenant())] = v.GetHolder()
		}
		x.Equal(map[string][]byte{
			string(portalTenant):      alice,
			string(workspace.GetId()): admin,
		}, got)
	})

	// The portal narrowed to the workspace, answered as `@acme/portal`.
	narrowed := func(ctx context.Context) context.Context { return at(ctx, portal, front.AtTenant("acme")) }

	// alice at her own workspace's console, at its name, by a link the Login
	// App is handed beside its delegation (`VouchAcceptRequest.at`): a
	// session of roster's that carries what she holds there, which is
	// everything.
	console := func(t *testing.T) context.Context {
		t.Helper()
		x := require.New(t)
		ctx := t.Context()

		res, err := rstr.NewVouchServiceClient(conn).Accept(at(ctx, door, "acme.loft.example"), rstr.VouchAcceptRequest_builder{
			Claim:   rstr.VouchClaim_builder{Tenant: workspace.GetId(), Provider: "google", Subject: "g-alice"}.Build(),
			Methods: []string{rstr.MeService_Get_FullMethodName},
			At:      "acme.loft.example",
		}.Build())
		x.NoError(err)
		x.NotEmpty(res.GetLink())
		var h metadata.MD
		_, err = rstr.NewAuthServiceClient(conn).SignIn(
			metadata.NewOutgoingContext(ctx, metadata.Pairs("x-forwarded-host", "acme.loft.example")),
			rstr.AuthSignInRequest_builder{Link: res.GetLink()}.Build(), grpc.Header(&h))
		x.NoError(err)

		return metadata.NewOutgoingContext(ctx, metadata.Pairs("cookie", cookieOf(t, h)))
	}

	step("5. narrowed, the portal sets how people sign in, and no more", func(t *testing.T) {
		x := require.New(t)
		ctx := narrowed(t.Context())

		me, err := rstr.NewMeServiceClient(conn).Get(ctx, rstr.MeGetRequest_builder{}.Build())
		x.NoError(err)
		x.Equal("portal", me.GetAlias(), "the portal's key was answered as somebody else in the workspace")
		x.Equal(workspace.GetId(), me.GetTenant())

		// The settings: people the company enters by address are linked at
		// their first sign-in through its IdP.
		got, err := tenants.Get(ctx, rstr.TenantGetRequest_builder{
			Ref:    acme,
			Select: rstr.TenantSelect_builder{Config: z.Ptr(true), DateUpdated: z.Ptr(true)}.Build(),
		}.Build())
		x.NoError(err)
		cfg := got.GetConfig()
		cfg.SetEnrol(rstr.TenantEnrol_TENANT_ENROL_EXPECTED)
		_, err = tenants.Update(ctx, rstr.TenantUpdateRequest_builder{
			Ref: acme, Config: cfg, DateUpdated: got.GetDateUpdated(),
		}.Build())
		x.NoError(err, "the portal could not set how people sign in to the workspace")

		// The company's own IdP, which wants a client secret: the company
		// registered roster there, and the portal writes the client and its
		// secret, which the connection keeps.
		acmeIdp.Secret = "the-secret-acme-issued"
		_, err = rstr.NewConnectionServiceClient(conn).Add(ctx, rstr.ConnectionAddRequest_builder{
			Tenant: acme, Name: "acme", Issuer: acmeIdp.URL, ClientId: acmeIdp.Audience, Scopes: []string{"email"},
			Secret: []byte("the-secret-acme-issued"),
		}.Build())
		x.NoError(err, "the portal could not add the company's IdP with its secret")

		t.Run("and cannot read the secret back", func(t *testing.T) {
			_, err := rstr.NewConnectionServiceClient(conn).Reveal(ctx, rstr.ConnectionRevealRequest_builder{
				Ref: rstr.ConnectionRef_builder{At: rstr.ConnectionRefByAt_builder{
					Tenant: acme, Name: z.Ptr("acme"),
				}.Build()}.Build(),
				Issuer: acmeIdp.URL,
			}.Build())
			require.Equal(t, codes.PermissionDenied, status.Code(err), "the portal read a customer's secret back: %v", err)
		})

		// Somebody the company entered by address signs in there through the
		// company's IdP, by the whole round trip, as the Login App walks it:
		// the IdP is sent the secret at the exchange, and the person is linked
		// at their first sign-in.
		t.Run("and somebody signs in through it, the IdP sent its secret", func(t *testing.T) {
			x := require.New(t)
			erlich, err := rstr.NewHolderServiceClient(conn).Add(ctx, rstr.HolderAddRequest_builder{
				Tenant: acme, Alias: "erlich", Name: "Erlich",
			}.Build())
			x.NoError(err)
			_, err = rstr.NewEmailServiceClient(conn).Add(ctx, rstr.EmailAddRequest_builder{
				Holder: rstr.HolderRef_builder{Id: erlich.GetId()}.Build(), Address: "erlich@acme.example",
			}.Build())
			x.NoError(err)

			acmeIdp.Subject = "erlich-at-acme"
			acmeIdp.Claims = map[string]any{"email": "erlich@acme.example", "email_verified": true}
			exchanges := acmeIdp.Exchanges.Load()
			who := roundTrip(t, conn, door, workspace, "acme.loft.example", "acme", acmeIdp)
			x.Equal(exchanges+1, acmeIdp.Exchanges.Load(), "the IdP was not asked for a token")
			x.Equal(erlich.GetId(), who.Bytes(), "the round trip signed somebody else in")

			signedIn, err := signsInAt(t, conn, door, "acme.loft.example", "acme", "erlich-at-acme")
			x.NoError(err)
			x.Equal(erlich.GetId(), signedIn)
		})

		t.Run("and a connection naming a secret of the deployment's is the deployment's to write", func(t *testing.T) {
			x := require.New(t)
			_, err := rstr.NewConnectionServiceClient(conn).Add(ctx, rstr.ConnectionAddRequest_builder{
				Tenant: acme, Name: "acme-confidential", Issuer: "https://login.acme.example", ClientId: "roster-at-acme",
				SecretRef: "env:ACME_CLIENT_SECRET",
			}.Build())
			x.Equal(codes.PermissionDenied, status.Code(err), "the portal named one of the deployment's secrets: %v", err)
			x.Contains(status.Convert(err).Message(), "secret_ref")
		})

		t.Run("and a role its document does not give it is not handed out", func(t *testing.T) {
			x := require.New(t)
			somebody, err := rstr.NewHolderServiceClient(conn).Add(ctx, rstr.HolderAddRequest_builder{
				Tenant: acme, Alias: "dinesh",
			}.Build())
			x.NoError(err)
			_, err = rstr.NewBindingServiceClient(conn).Add(ctx, rstr.BindingAddRequest_builder{
				Role: rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{
					Tenant: acme, Alias: z.Ptr(core.Everyverb),
				}.Build()}.Build(),
				Holder: rstr.HolderRef_builder{Id: somebody.GetId()}.Build(),
			}.Build())
			x.Equal(codes.PermissionDenied, status.Code(err), "the portal made an administrator: %v", err)
			x.Contains(status.Convert(err).Message(), "you do not hold")
		})

		t.Run("and a tenant that never had it installed answers it as nobody", func(t *testing.T) {
			_, err := rstr.NewMeServiceClient(conn).Get(at(t.Context(), portal, front.AtTenant("portal")), rstr.MeGetRequest_builder{}.Build())
			require.Equal(t, codes.Unauthenticated, status.Code(err), "%v", err)
		})
	})

	step("6. bob is added and invited, and the link is spent at the workspace's front door", func(t *testing.T) {
		x := require.New(t)
		ctx := narrowed(t.Context())

		bob, err := rstr.NewHolderServiceClient(conn).Add(ctx, rstr.HolderAddRequest_builder{
			Tenant: acme, Alias: "bob", Name: "Bob",
		}.Build())
		x.NoError(err)
		_, err = rstr.NewEmailServiceClient(conn).Add(ctx, rstr.EmailAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: bob.GetId()}.Build(), Address: "bob@acme.example",
		}.Build())
		x.NoError(err)
		invited, err := rstr.NewHolderServiceClient(conn).Invite(ctx, rstr.HolderInviteRequest_builder{
			Ref: rstr.HolderRef_builder{Id: bob.GetId()}.Build(),
		}.Build())
		x.NoError(err, "the portal could not invite somebody it put in")
		x.NotEmpty(invited.GetToken())

		// The account app at the workspace's name, as it spends one.
		front := at(t.Context(), account, "acme.loft.example")
		vouch := rstr.NewVouchServiceClient(conn)
		spend := func() (*rstr.VouchDelegateResponse, error) {
			return vouch.Redeem(front, rstr.VouchRedeemRequest_builder{
				Token:   invited.GetToken(),
				Methods: []string{rstr.MeService_Get_FullMethodName, rstr.IdentityService_Attest_FullMethodName},
			}.Build())
		}
		res, err := spend()
		x.NoError(err)
		x.True(res.GetVerified().GetOk(), "the workspace's front door could not spend the invitation")
		x.Equal(bob.GetId(), res.GetVerified().GetHolder())

		// He connects an account, as himself: the provider's account at the
		// company's IdP, whose address is not the one entered -- an account
		// is linked by its subject, and the address was never asked.
		_, err = rstr.NewIdentityServiceClient(conn).Attest(
			metadata.AppendToOutgoingContext(front, rstr.HeaderActing, res.GetToken()),
			rstr.IdentityAttestRequest_builder{
				Holder: rstr.HolderRef_builder{Id: bob.GetId()}.Build(), Provider: "acme", Subject: "bob-at-acme",
			}.Build())
		x.NoError(err, "somebody invited could not connect an account")

		res, err = spend()
		x.NoError(err)
		x.False(res.GetVerified().GetOk(), "the invitation outlived his first way in")
		x.Empty(res.GetToken())

		t.Run("and somebody alice made an administrator is not invited by it", func(t *testing.T) {
			x := require.New(t)

			// A second administrator is the first's to make, at her console.
			richard, err := rstr.NewHolderServiceClient(conn).Add(ctx, rstr.HolderAddRequest_builder{
				Tenant: acme, Alias: "richard",
			}.Build())
			x.NoError(err)
			_, err = rstr.NewBindingServiceClient(conn).Add(console(t), rstr.BindingAddRequest_builder{
				Role: rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{
					Tenant: acme, Alias: z.Ptr(core.Everyverb),
				}.Build()}.Build(),
				Holder: rstr.HolderRef_builder{Id: richard.GetId()}.Build(),
			}.Build())
			x.NoError(err, "the workspace's administrator could not make a second")

			_, err = rstr.NewHolderServiceClient(conn).Invite(ctx, rstr.HolderInviteRequest_builder{
				Ref: rstr.HolderRef_builder{Id: richard.GetId()}.Build(),
			}.Build())
			x.Equal(codes.PermissionDenied, status.Code(err), "the portal invited an administrator: %v", err)
			x.Contains(status.Convert(err).Message(), "and you do not")
		})
	})

	step("7. the portal installs a third app by name, and again writes nothing", func(t *testing.T) {
		x := require.New(t)
		install := func() (*rstr.TenantInstallResponse, error) {
			return tenants.Install(bearing(t.Context(), portal), rstr.TenantInstallRequest_builder{
				Ref: acme, App: "board", Administer: [][]byte{admin},
			}.Build())
		}
		v, err := install()
		x.NoError(err)
		x.EqualValues(1, v.GetRelease())
		x.Equal("board", holderIn(t, s, "acme", "board").GetLabels()[rstr.LabelApp])

		rows, trail := madeRows(t, s, "acme"), trailCount(t, s)
		v, err = install()
		x.NoError(err)
		x.Contains(v.GetSaid(), "@acme/board has had release 1 of board, the newest: nothing is widened.")
		x.Equal(rows, madeRows(t, s, "acme"))
		x.Equal(trail, trailCount(t, s), "a second install wrote something")
	})

	step("8. alice ends the portal in her workspace, and it does not put itself back", func(t *testing.T) {
		x := require.New(t)
		ctx := t.Context()

		as := console(t)

		nominations := rstr.NewNominationServiceClient(conn)
		ns, err := nominations.List(as, rstr.NominationListRequest_builder{
			Filters: []*rstr.NominationFilter{rstr.NominationFilter_builder{Tenant: acme}.Build()},
		}.Build())
		x.NoError(err)
		ended := false
		for _, v := range ns.GetItems() {
			if v.GetName() == "portal" {
				_, err := nominations.Erase(as, rstr.NominationRef_builder{Id: v.GetId()}.Build())
				x.NoError(err, "the workspace's administrator could not end the portal there")
				ended = true
			}
		}
		x.True(ended, "the workspace had no nomination of the portal's")

		_, err = rstr.NewMeServiceClient(conn).Get(narrowed(ctx), rstr.MeGetRequest_builder{}.Build())
		x.Equal(codes.Unauthenticated, status.Code(err), "the portal was answered in a workspace that ended it: %v", err)

		_, err = tenants.Install(bearing(ctx, portal), rstr.TenantInstallRequest_builder{Ref: acme, App: "portal"}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "this tenant ended it")
	})

	step("9. carol, whose provider the template has none of, is invited to hers", func(t *testing.T) {
		x := require.New(t)
		ctx := t.Context()
		carol := arrive(t, arrives.Caller{
			Provider: "elsewhere", Subject: "e-carol",
			Email: "carol@elsewhere.example", Verified: true, Name: "Carol",
		})

		v, err := tenants.Provision(bearing(ctx, portal), rstr.TenantProvisionRequest_builder{
			Template: "workspace", Alias: "globex", Name: "Globex", Owner: carol,
		}.Build())
		x.NoError(err)
		x.NotEmpty(v.GetInvitation(), "an owner with no account to bring was not invited")
		is, err := s.Ungated.Identity().List(ctx, rstr.IdentityListRequest_builder{
			Filters: []*rstr.IdentityFilter{rstr.IdentityFilter_builder{
				Holder: rstr.HolderRef_builder{Id: adminOf(t, s, "globex")}.Build(),
			}.Build()},
		}.Build())
		x.NoError(err)
		x.Empty(is.GetItems(), "an account at a provider the template has none of went with her")

		spendAt := func(name string) *rstr.VouchDelegateResponse {
			res, err := rstr.NewVouchServiceClient(conn).Redeem(at(ctx, account, name), rstr.VouchRedeemRequest_builder{
				Token: v.GetInvitation(), Methods: []string{rstr.MeService_Get_FullMethodName},
			}.Build())
			x.NoError(err)
			return res
		}
		x.False(spendAt("acme.loft.example").GetVerified().GetOk(), "another workspace's front door spent her invitation")
		res := spendAt("globex.loft.example")
		x.True(res.GetVerified().GetOk())
		x.Equal(adminOf(t, s, "globex"), res.GetVerified().GetHolder())
	})
}

// roundTrip is one sign-in at the workspace's name through one of its
// connections, as the Login App walks it with `arrives`: the authorization
// request, the provider's answer at the callback, the exchange, and who the
// workspace's policy makes of what the provider said.
func roundTrip(t *testing.T, conn *grpc.ClientConn, door string, workspace *rstr.Tenant, name, connection string, p *idptest.Idp) pdid.Id {
	t.Helper()
	x := require.New(t)
	ctx := at(t.Context(), door, name)

	providers := arrives.New(rstr.NewClient(conn), nil)
	hosts, err := arrives.ParsePrivateHosts(idptest.Loopback)
	x.NoError(err)
	providers.PrivateHosts = hosts

	tenant, err := pdid.From(workspace.GetId())
	x.NoError(err)
	trip, err := providers.Begin(ctx, tenant, workspace.GetAlias(), connection, "https://login.loft.example", "a-state", false)
	x.NoError(err)

	browser := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := browser.Get(trip.URL)
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusFound, res.StatusCode, "the provider did not answer the authorization request")

	back := httptest.NewRequest(http.MethodGet, res.Header.Get("location"), nil)
	back.SetPathValue("tenant", workspace.GetAlias())
	back.SetPathValue("connection", connection)
	who, err := providers.Claim(ctx, trip, back)
	x.NoError(err, "the round trip was not finished")

	id, err := providers.Known(ctx, arrives.Expected(), &who)
	x.NoError(err)

	return id
}

// signsInAt is [signsInAs] with the Login App narrowed to a name the tenant
// answers at, as it is in a flow whose redirect names that name.
func signsInAt(t *testing.T, conn *grpc.ClientConn, door, name, provider, subject string) ([]byte, error) {
	t.Helper()

	ctx := at(t.Context(), door, name)
	me, err := rstr.NewMeServiceClient(conn).Get(ctx, rstr.MeGetRequest_builder{}.Build())
	if err != nil {
		return nil, err
	}
	v, err := rstr.NewVouchServiceClient(conn).Accept(ctx, rstr.VouchAcceptRequest_builder{
		Claim:   rstr.VouchClaim_builder{Tenant: me.GetTenant(), Provider: provider, Subject: subject}.Build(),
		Methods: []string{rstr.MeService_Get_FullMethodName},
	}.Build())
	if err != nil {
		return nil, err
	}
	if !v.GetVerified().GetOk() {
		return nil, status.Error(codes.Unauthenticated, "not signed in")
	}

	return v.GetVerified().GetHolder(), nil
}

// cookieOf is the session cookie a sign-in set, as a browser sends it back.
func cookieOf(t *testing.T, h metadata.MD) string {
	t.Helper()

	cookie := ""
	for _, v := range h.Get("set-cookie") {
		cookie, _, _ = strings.Cut(v, ";")
	}
	require.NotEmpty(t, cookie, "the sign-in set no cookie")

	return cookie
}

// TestAPortalClosesAWorkspaceAndDoesNotRestoreItNarrowed: a portal whose
// document lists `TenantService/Close` closes a workspace narrowed to it, as
// its holder there; from then on it is nobody there, as everybody of a closed
// tenant is, so it does not restore it narrowed; and a key as itself whose list
// names `Restore` restores it -- which is every tenant's, and why the walk's
// key lists neither.
func TestAPortalClosesAWorkspaceAndDoesNotRestoreItNarrowed(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := frontedDeployment(t, portalDeployment(t, strings.Replace(portalDocument,
		"      - /roster.TenantService/Get\n", "      - /roster.TenantService/Get\n      - /roster.TenantService/Close\n", 1)))
	_, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)
	portal := keyOf(t, s, "portal", rstr.TenantService_Provision_FullMethodName, rstr.TenantService_Restore_FullMethodName)
	conn := served(t, s)
	tenants := rstr.NewTenantServiceClient(conn)

	v, err := tenants.Provision(bearing(ctx, portal), rstr.TenantProvisionRequest_builder{Template: "workspace", Alias: "acme"}.Build())
	x.NoError(err)
	acme := rstr.TenantRef_builder{Id: v.GetTenant().GetId()}.Build()
	narrowed := at(ctx, portal, front.AtTenant("acme"))

	_, err = tenants.Close(narrowed, rstr.TenantCloseRequest_builder{Ref: acme}.Build())
	x.NoError(err, "the portal could not close a workspace its document lets it")

	_, err = rstr.NewMeServiceClient(conn).Get(narrowed, rstr.MeGetRequest_builder{}.Build())
	x.Equal(codes.Unauthenticated, status.Code(err), "the portal was somebody in a closed workspace: %v", err)
	_, err = tenants.Restore(narrowed, rstr.TenantRestoreRequest_builder{Ref: acme}.Build())
	x.Equal(codes.Unauthenticated, status.Code(err), "the portal restored a workspace narrowed: %v", err)

	got, err := tenants.Restore(bearing(ctx, portal), rstr.TenantRestoreRequest_builder{Ref: acme}.Build())
	x.NoError(err, "a key as itself whose list names Restore did not restore the workspace")
	x.Nil(got.GetDateClosed())
}

// TestAPortalWhoseDocumentNamesRevealReadsAKeptSecret: the walk's portal
// writes a workspace's connection with its secret and cannot read the secret
// back, since its document does not name `ConnectionService/Reveal`. A portal
// that finishes sign-ins itself names it, and is answered, narrowed, with the
// secret it wrote -- and, as itself, is not.
func TestAPortalWhoseDocumentNamesRevealReadsAKeptSecret(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := frontedDeployment(t, portalDeployment(t, strings.Replace(portalDocument,
		"      - /roster.ConnectionService/Add\n", "      - /roster.ConnectionService/Add\n      - /roster.ConnectionService/Reveal\n", 1)))
	_, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)
	portal := keyOf(t, s, "portal", rstr.TenantService_Provision_FullMethodName)
	conn := served(t, s)

	v, err := rstr.NewTenantServiceClient(conn).Provision(bearing(ctx, portal), rstr.TenantProvisionRequest_builder{Template: "workspace", Alias: "acme"}.Build())
	x.NoError(err)
	acme := rstr.TenantRef_builder{Id: v.GetTenant().GetId()}.Build()
	narrowed := at(ctx, portal, front.AtTenant("acme"))

	connections := rstr.NewConnectionServiceClient(conn)
	_, err = connections.Add(narrowed, rstr.ConnectionAddRequest_builder{
		Tenant: acme, Name: "acme", Issuer: "https://login.acme.example", ClientId: "roster-at-acme",
		Secret: []byte("the-secret-acme-issued"),
	}.Build())
	x.NoError(err)

	reveal := rstr.ConnectionRevealRequest_builder{
		Ref: rstr.ConnectionRef_builder{At: rstr.ConnectionRefByAt_builder{
			Tenant: acme, Name: z.Ptr("acme"),
		}.Build()}.Build(),
		Issuer: "https://login.acme.example",
	}.Build()
	got, err := connections.Reveal(narrowed, reveal)
	x.NoError(err, "a portal whose document names Reveal was not answered")
	x.Equal([]byte("the-secret-acme-issued"), got.GetSecret())

	_, err = connections.Reveal(bearing(ctx, portal), reveal)
	x.Equal(codes.PermissionDenied, status.Code(err), "the portal as itself was answered: %v", err)
}
