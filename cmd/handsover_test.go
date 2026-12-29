package cmd_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	app "github.com/lesomnus/roster/rstr"
)

// handedOver asks `at` what `methods` hand over where they would be `held`,
// and answers by which grant.
func handedOver(t *testing.T, ctx context.Context, at app.Server, held app.RoleHeld, methods ...string) map[string]*app.RoleHandedOver {
	t.Helper()

	v, err := at.Role().HandsOver(ctx, app.RoleHandsOverRequest_builder{Methods: methods, Held: held}.Build())
	require.NoError(t, err)

	out := map[string]*app.RoleHandedOver{}
	for _, g := range v.GetGrants() {
		require.NotContains(t, out, g.GetGrant(), "one grant was answered twice")
		require.NotEmpty(t, g.GetReadsAs(), g.GetGrant())
		require.NotEmpty(t, g.GetHandsOver(), g.GetGrant())
		require.NotEmpty(t, g.GetMethods(), g.GetGrant())

		out[g.GetGrant()] = g
	}

	return out
}

// TestAPageIsToldWhatAGrantHandsOver: `RoleService/HandsOver` answers, for a
// list of methods and where they would be held, which of them hand over more
// than they read as -- `docs/usage/wide-grants.md`, asked of one list.
//
// # What it was
//
// The page existed and nothing a program could read did. `roster key add`
// printed a note for three of its grants, from a Go constant; of a role or a
// binding, where most of them are made, nothing said anything, and a product's
// own administration had the list to copy (#310). The owner's case was two
// colleagues bound a role naming `ApiKeyService/Issue` so that each could mint
// their own keys, and each minting one on the other's account: nothing at the
// moment of binding said that is what the role was (#274).
//
// The rules each sentence stands on are tested where they are written, and
// named beside the sentence in `server/core/handsover.go`.
func TestAPageIsToldWhatAGrantHandsOver(t *testing.T) {
	b, ctx := build(t)

	const (
		tenant = app.RoleHeld_ROLE_HELD_ACROSS_THE_TENANT
		site   = app.RoleHeld_ROLE_HELD_IN_A_SITE
		own    = app.RoleHeld_ROLE_HELD_NOWHERE
	)

	t.Run("a list that means what it says is answered nothing", func(t *testing.T) {
		x := require.New(t)

		for _, held := range []app.RoleHeld{tenant, site, own} {
			x.Empty(handedOver(t, ctx, b.Ungated, held,
				app.HolderService_Get_FullMethodName,
				app.HolderService_List_FullMethodName,
				app.TeamService_Add_FullMethodName,
				app.VouchService_Redeem_FullMethodName,
				app.EmailService_Confirm_FullMethodName,
			), held)
		}
	})

	t.Run("a person's verb across the tenant is every colleague who holds no more", func(t *testing.T) {
		x := require.New(t)

		got := handedOver(t, ctx, b.Ungated, tenant,
			app.HolderService_Get_FullMethodName,
			app.ApiKeyService_Issue_FullMethodName,
			app.EmailService_Add_FullMethodName,
		)
		// Two of the page's: whose account it writes a way into, and -- of the
		// one of them that mints -- what it mints when it is on a key.
		x.Len(got, 2)
		x.Equal([]string{app.ApiKeyService_Issue_FullMethodName}, got["a-key-that-mints-keys"].GetMethods())
		x.Contains(got["a-key-that-mints-keys"].GetHandsOver(), "the list it was itself minted with is not asked")

		g := got["a-persons-verb-across-the-tenant"]
		x.NotNil(g)
		x.Equal([]string{app.ApiKeyService_Issue_FullMethodName, app.EmailService_Add_FullMethodName}, g.GetMethods(),
			"which of the methods asked about, and not the one that means what it says")
		x.Contains(g.GetHandsOver(), "anybody of the tenant who holds no more")
		x.Contains(g.GetHandsOver(), "each other")
	})

	t.Run("and in a site, the people of that site", func(t *testing.T) {
		x := require.New(t)

		g := handedOver(t, ctx, b.Ungated, site, app.CredentialService_Issue_FullMethodName)["a-persons-verb-across-the-tenant"]
		x.NotNil(g)
		x.Contains(g.GetHandsOver(), "anybody of that site who holds no more")
		x.NotContains(g.GetHandsOver(), "of the tenant")
	})

	t.Run("what is the tenant's as a whole hands over nothing in a site", func(t *testing.T) {
		x := require.New(t)

		// Each is refused, or answers only the caller's own, to somebody who
		// holds it in a site and no wider (`tenantwide.go`, `ofTheWholeTenant`,
		// `mayReadOf`): bound there it is a line of a role that does nothing,
		// and a warning beside it is one that teaches nobody to read the next.
		whole := map[string]string{
			"nominationserviceadd":            app.NominationService_Add_FullMethodName,
			"connectionserviceadd-and-update": app.ConnectionService_Update_FullMethodName,
			"groupexposureserviceadd":         app.GroupExposureService_Add_FullMethodName,
			"sitemembershipserviceadd":        app.SiteMembershipService_Add_FullMethodName,
			"auditservice":                    app.AuditService_List_FullMethodName,
			"holderservicesignsin":            app.HolderService_SignsIn_FullMethodName,
		}
		for grant, method := range whole {
			x.Contains(handedOver(t, ctx, b.Ungated, tenant, method), grant, method)
			x.Empty(handedOver(t, ctx, b.Ungated, site, method), method)
		}
	})

	t.Run("all of roster is one grant, of what it is", func(t *testing.T) {
		x := require.New(t)

		// Answered every grant it covers, it was twenty notes for the
		// commonest binding there is, each saying `/roster.*/*` reads as
		// something it does not (`TestAGrantOfAllOfRosterIsToldOnce`).
		for held, others := range map[app.RoleHeld]string{tenant: "all 22 other grants", site: "all 11 other grants"} {
			got := handedOver(t, ctx, b.Ungated, held, "/roster.*/*", app.CredentialService_Issue_FullMethodName)
			x.Len(got, 1, held)
			x.Equal([]string{"/roster.*/*"}, got["a-pattern"].GetMethods(), held)
			x.Equal("every method roster serves", got["a-pattern"].GetReadsAs(), held)
			x.Contains(got["a-pattern"].GetHandsOver(), "a later release adds", held)
			x.Contains(got["a-pattern"].GetHandsOver(), others, held)
		}

		// What is somebody's own is not a pattern's to hold, and is the one
		// grant there is there, of the method it is.
		got := handedOver(t, ctx, b.Ungated, own, "/roster.*/*")
		x.Len(got, 1)
		x.Equal([]string{app.IdentityService_Attest_FullMethodName}, got["the-self-service-role"].GetMethods())
	})

	t.Run("a narrower pattern is answered each grant it covers, by the grant's methods", func(t *testing.T) {
		x := require.New(t)

		var every []string
		for svc, info := range b.grpc(t).GetServiceInfo() {
			for _, m := range info.Methods {
				every = append(every, "/"+svc+"/"+m.Name)
			}
		}
		got := handedOver(t, ctx, b.Ungated, tenant, append(every, "/roster.HolderService/*")...)
		for _, grant := range []string{
			"a-persons-verb-across-the-tenant",
			"vouchservicelink-with-redeem",
			"vouchserviceaccept",
			"emailserviceclaim-with-confirm",
			"nominationserviceadd",
			"bindingserviceadd",
			"groupexposureserviceadd",
			"sitemembershipserviceadd",
			"a-pattern",
			"holderservicedisable",
			"holderserviceschedule",
			"holderserviceinvite",
			"auditservice",
			"holderservicesignsin",
			"a-key-that-mints-keys",
			"emailserviceattest",
			"vouchserviceleavelink-with-leave",
			"connectionserviceadd-and-update",
			"connectionservicereveal",
			"a-role-bound-to-a-group",
			"syncservicewatch",
			"a-directorys-key",
		} {
			x.Contains(got, grant)
		}
		x.Len(got, 23, "and nothing that is another plane's, or somebody's own")
		x.Equal([]string{"/roster.HolderService/*"}, got["a-pattern"].GetMethods())

		// A service's, for what is that service's and no more, each by the
		// methods of the grant: the pattern is not what *may send recovery
		// links* reads as, `VouchService/Link` is.
		got = handedOver(t, ctx, b.Ungated, tenant, "/roster.VouchService/*")
		x.Len(got, 4)
		x.Equal([]string{app.VouchService_Link_FullMethodName}, got["vouchservicelink-with-redeem"].GetMethods())
		x.Equal([]string{"/roster.VouchService/*"}, got["a-pattern"].GetMethods())

		got = handedOver(t, ctx, b.Ungated, tenant, "/roster.CredentialService/*")
		x.Len(got, 2)
		x.Equal([]string{
			app.CredentialService_Issue_FullMethodName,
			app.CredentialService_Enrol_FullMethodName,
			app.CredentialService_Unlock_FullMethodName,
		}, got["a-persons-verb-across-the-tenant"].GetMethods())

		got = handedOver(t, ctx, b.Ungated, tenant, "/roster.VouchService/*")
		x.Contains(got, "vouchservicelink-with-redeem")
		x.Contains(got, "vouchserviceaccept")
		x.Contains(got, "vouchserviceleavelink-with-leave")
		x.Contains(got, "a-pattern")
		x.Contains(got["a-pattern"].GetHandsOver(), "a later release adds")
	})

	t.Run("the two a front door mails a link by are said of the one that mints", func(t *testing.T) {
		x := require.New(t)

		got := handedOver(t, ctx, b.Ungated, tenant, app.VouchService_Link_FullMethodName)
		x.Contains(got["vouchservicelink-with-redeem"].GetHandsOver(), "every account of the tenant")
		x.Contains(got["vouchservicelink-with-redeem"].GetHandsOver(), "`VouchService/Redeem`")

		got = handedOver(t, ctx, b.Ungated, tenant, app.EmailService_Claim_FullMethodName)
		x.Contains(got["emailserviceclaim-with-confirm"].GetHandsOver(), "no mailbox")

		// And the two a front door calls beside them, which the page did not
		// have: an address proved on the caller's word, and a link that
		// deletes an account, answered to whoever asked (#277).
		got = handedOver(t, ctx, b.Ungated, tenant, app.EmailService_Attest_FullMethodName)
		x.Contains(got["emailserviceattest"].GetHandsOver(), "on the caller's word")

		got = handedOver(t, ctx, b.Ungated, tenant, app.VouchService_LeaveLink_FullMethodName)
		x.Contains(got["vouchserviceleavelink-with-leave"].GetHandsOver(), "`VouchService/Leave`")

		// And where a tenant's people are asked who they are: a connection's
		// writes ask nothing about who arrives through it, and the move of an
		// account's subject is a way in like the other verbs that take a whose
		// (#278).
		got = handedOver(t, ctx, b.Ungated, tenant, app.ConnectionService_Add_FullMethodName, app.ConnectionService_Erase_FullMethodName)
		x.Len(got, 1, "erasing a connection signs nobody in")
		x.Equal([]string{app.ConnectionService_Add_FullMethodName}, got["connectionserviceadd-and-update"].GetMethods())
		x.Contains(got["connectionserviceadd-and-update"].GetHandsOver(), "an administrator's among them")

		got = handedOver(t, ctx, b.Ungated, tenant, app.IdentityService_Resubject_FullMethodName)
		x.Contains(got["a-persons-verb-across-the-tenant"].GetHandsOver(), "holds no more")

		// And erasing somebody, which asks what suspending them asks and was
		// the one of the three the page did not say (#279).
		got = handedOver(t, ctx, b.Ungated, tenant, app.HolderService_Erase_FullMethodName)
		x.Equal([]string{app.HolderService_Erase_FullMethodName}, got["holderservicedisable"].GetMethods())
		x.Contains(got["holderservicedisable"].GetHandsOver(), "wider than whoever is given it included")
	})

	t.Run("a credential that hands out delegations hands out what its holder holds", func(t *testing.T) {
		x := require.New(t)

		// `DelegationService/Issue` is held to what the person may call and
		// not to the list of the credential that asks, as `ApiKeyService/Issue`
		// is (`delegation.go`, `Issue`): a key of erin's that lists it alone
		// hands Foo a delegation carrying a verb the key does not list
		// (`TestSomebodyHandsAnAppADelegationOfTheirOwn`). It was on the page
		// as a person's verb, and not as the key that mints.
		got := handedOver(t, ctx, b.Ungated, tenant, app.DelegationService_Issue_FullMethodName)
		g := got["a-key-that-mints-keys"]
		x.NotNil(g, "a key that lists `DelegationService/Issue` is not told it mints")
		x.Equal([]string{app.DelegationService_Issue_FullMethodName}, g.GetMethods())
		x.Contains(g.GetHandsOver(), "a delegation")
		x.Contains(g.GetHandsOver(), "the list it was itself minted with is not asked")
		x.Contains(got, "a-persons-verb-across-the-tenant", "and still a way into whoever it is of")
	})

	t.Run("what is somebody's own reaches nobody else", func(t *testing.T) {
		x := require.New(t)

		// The tenant's `self-service` role names these, and holds them nowhere:
		// over the caller's own rows. A page drawing that role is told nothing
		// of colleagues, since none is reached (`TestWhatIsSomebodysOwnReachesNobodyElse`).
		x.Empty(handedOver(t, ctx, b.Ungated, own,
			app.ApiKeyService_Issue_FullMethodName,
			app.EmailService_Add_FullMethodName,
			app.CredentialService_Enrol_FullMethodName,
		))

		// One of them is worth knowing even so: whose word it is taken on.
		got := handedOver(t, ctx, b.Ungated, own, app.IdentityService_Attest_FullMethodName)
		x.Len(got, 1)
		x.Contains(got["the-self-service-role"].GetHandsOver(), "on the word of any app")

		// And held across the tenant, it is that app's word.
		got = handedOver(t, ctx, b.Ungated, tenant, app.IdentityService_Attest_FullMethodName)
		x.Contains(got["identityserviceattest"].GetHandsOver(), "vouches for any account")
	})

	t.Run("scheduling can end sessions and retire keys", func(t *testing.T) {
		x := require.New(t)
		const method = app.HolderService_Schedule_FullMethodName
		for held, where := range map[app.RoleHeld]string{tenant: "in the tenant", site: "in that site"} {
			for _, ask := range []string{method, "/roster.HolderService/*"} {
				g := handedOver(t, ctx, b.Ungated, held, ask)["holderserviceschedule"]
				x.NotNil(g, "%s at %s", ask, held)
				x.Equal([]string{method}, g.GetMethods())
				x.Contains(g.GetHandsOver(), where)
				x.Contains(g.GetHandsOver(), "ends sessions")
				x.Contains(g.GetHandsOver(), "revokes API keys")
			}
		}
		x.Empty(handedOver(t, ctx, b.Ungated, own, method))
	})

	t.Run("where it is not said, it is across the tenant", func(t *testing.T) {
		x := require.New(t)

		said := handedOver(t, ctx, b.Ungated, tenant, "/roster.*/*")
		unsaid := handedOver(t, ctx, b.Ungated, app.RoleHeld_ROLE_HELD_UNSPECIFIED, "/roster.*/*")
		x.Len(unsaid, len(said))
		for grant, g := range said {
			x.Equal(g.GetHandsOver(), unsaid[grant].GetHandsOver(), grant)
		}
	})

	t.Run("and a list of nothing is a mistake", func(t *testing.T) {
		x := require.New(t)

		_, err := b.Ungated.Role().HandsOver(ctx, app.RoleHandsOverRequest_builder{}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	})
}

// TestARoleOfTheDeploymentsOwnIsToldOfEveryTenant: asked on the control plane,
// the answer is a deployment's -- every tenant -- since that is where an
// operator's role and a deployment's key are exercised.
//
// The same reason `roster control key add` and `roster key add` print
// different notes (`TestAKeyIsToldWhatItsOwnKindReads`): a sentence written
// for one kind and said of the other is wrong every time it is said of the
// other.
func TestARoleOfTheDeploymentsOwnIsToldOfEveryTenant(t *testing.T) {
	x := require.New(t)
	b := keyFor(t)
	ctx := t.Context()

	every := everyServiceOfRoster(t)
	ours := handedOver(t, ctx, b.Server.Control.Ungated, app.RoleHeld_ROLE_HELD_ACROSS_THE_TENANT, every...)
	theirs := handedOver(t, ctx, b.Server.Ungated, app.RoleHeld_ROLE_HELD_ACROSS_THE_TENANT, every...)

	// A person's verb is what `admin.addr` waives the rule about, and is said
	// as that.
	x.NotContains(ours, "a-persons-verb-across-the-tenant")
	x.Contains(ours["the-same-verbs-at-adminaddr"].GetHandsOver(), "any account of any tenant")
	x.NotContains(theirs, "the-same-verbs-at-adminaddr")

	x.Contains(ours["auditservice"].GetHandsOver(), "every tenant")
	x.NotContains(theirs["auditservice"].GetHandsOver(), "every tenant")

	x.Contains(ours["vouchservicelink-with-redeem"].GetHandsOver(), "every account of every tenant")
	x.Contains(ours["holderserviceschedule"].GetHandsOver(), "in any tenant")

	// And nothing there says *the tenant* of a role that has none.
	for grant, g := range ours {
		x.NotContains(g.GetHandsOver(), "of the tenant", grant)
		x.NotContains(g.GetHandsOver(), "that site", grant)
	}

	// Where it would be held is a customer's question, and is not read here.
	in := handedOver(t, ctx, b.Server.Control.Ungated, app.RoleHeld_ROLE_HELD_IN_A_SITE, every...)
	x.Len(in, len(ours))

	// And all of roster is one grant there too, of every tenant.
	whole := handedOver(t, ctx, b.Server.Control.Ungated, app.RoleHeld_ROLE_HELD_ACROSS_THE_TENANT, "/roster.*/*")
	x.Len(whole, 1)
	x.Contains(whole["a-pattern"].GetHandsOver(), fmt.Sprintf("all %d other grants on the page, in every tenant", len(ours)-1))
}

// everyServiceOfRoster is a pattern of each of roster's services: every grant
// of the page, asked of a list narrower than all of roster, which is answered
// one.
func everyServiceOfRoster(t *testing.T) []string {
	var out []string
	protoregistry.GlobalFiles.RangeFiles(func(f protoreflect.FileDescriptor) bool {
		if f.Package() != "roster" {
			return true
		}
		for i := range f.Services().Len() {
			out = append(out, "/"+string(f.Services().Get(i).FullName())+"/*")
		}
		return true
	})
	require.NotEmpty(t, out)

	return out
}

// TestWhatAGrantHandsOverIsARolesToAsk: it is a method like another, and a
// role names it. It reads nothing of anybody, and is still not everybody's:
// RBAC stays what it is.
func TestWhatAGrantHandsOverIsARolesToAsk(t *testing.T) {
	x := require.New(t)
	b := keyFor(t)
	ctx := t.Context()

	token := mintFor(t, ctx, b, b.Who, "page", []string{"/roster.*/*"}, time.Time{})
	c := app.NewRoleServiceClient(b.Conn)
	req := app.RoleHandsOverRequest_builder{Methods: []string{app.AuditService_List_FullMethodName}}.Build()

	_, err := c.HandsOver(bearing(ctx, token), req)
	x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)

	mayList(t, ctx, b, b.Who, app.RoleService_HandsOver_FullMethodName)

	v, err := c.HandsOver(bearing(ctx, token), req)
	x.NoError(err)
	x.Len(v.GetGrants(), 1)
	x.Equal("auditservice", v.GetGrants()[0].GetGrant())
}
