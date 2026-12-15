package cmd_test

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	entaudit "github.com/lesomnus/roster/internal/ent/audit"
	entholder "github.com/lesomnus/roster/internal/ent/holder"
	entlink "github.com/lesomnus/roster/internal/ent/link"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/vouch"
)

const (
	setPassword = "/roster.CredentialService/Set"
	everything  = "/roster.*/*"
)

// invitingBed is a tenant with an administrator, a front door and somebody
// to invite: contoso answers at `contoso.example`, nominates `front` for the
// deployment key (account.Calls, as the account app's), and `admin` holds all
// of roster across it, with a key of their own.
type invitingBed struct {
	*keyedBuilt
	ctx context.Context

	front    pdid.Id
	admin    pdid.Id
	adminKey string

	holders app.HolderServiceClient
	vouches app.VouchServiceClient
}

func newInvitingBed(t *testing.T, with func(*cmd.Config)) *invitingBed {
	t.Helper()

	b := keyedFor(t, with, account.Calls...)
	ctx := t.Context()

	answersAt(t, b.Server, b.Contoso, "contoso.example")
	front := addHolder(t, ctx, b.Server, b.Contoso, "front")
	nominates(t, b.Server, b.Contoso, b.Service, front)
	permits(t, ctx, b, b.Contoso, front, "fronts", redeem, setPassword, confirmEmail, leaveByLink)

	admin := addHolder(t, ctx, b.Server, b.Contoso, "head")
	permits(t, ctx, b, b.Contoso, admin, "administers", everything)

	return &invitingBed{
		keyedBuilt: b, ctx: ctx,
		front: front, admin: admin, adminKey: addedKey(t, ctx, b, admin, []string{everything}),
		holders: app.NewHolderServiceClient(b.Conn),
		vouches: app.NewVouchServiceClient(b.Conn),
	}
}

// person is somebody entered into contoso with the role `everything`, and no
// way in.
func (b *invitingBed) person(t *testing.T, alias string) pdid.Id {
	t.Helper()

	who := addHolder(t, b.ctx, b.Server, b.Contoso, alias)
	permits(t, b.ctx, b.keyedBuilt, b.Contoso, who, "everything-"+alias, everything)

	return who
}

func (b *invitingBed) invite(t *testing.T, as context.Context, who pdid.Id) (*app.HolderInviteResponse, error) {
	t.Helper()

	return b.holders.Invite(as, app.HolderInviteRequest_builder{Ref: app.HolderRef_builder{Id: who.Bytes()}.Build()}.Build())
}

func (b *invitingBed) invited(t *testing.T, who pdid.Id) string {
	t.Helper()

	v, err := b.invite(t, bearing(b.ctx, b.adminKey), who)
	require.NoError(t, err)
	require.NotEmpty(t, v.GetToken())

	return v.GetToken()
}

// atFront is a call as the front door contoso nominated.
func (b *invitingBed) atFront() context.Context {
	return arrivedAt(b.ctx, b.Token, "contoso.example")
}

// redeems spends a link as `as`, for `methods`, and answers the delegation.
func (b *invitingBed) redeems(t *testing.T, as context.Context, token string, methods ...string) (*app.VouchDelegateResponse, error) {
	t.Helper()
	if len(methods) == 0 {
		methods = []string{getMe}
	}

	return b.vouches.Redeem(as, app.VouchRedeemRequest_builder{Token: token, Methods: methods}.Build())
}

func (b *invitingBed) lets(t *testing.T, as context.Context, token string) bool {
	t.Helper()

	res, err := b.redeems(t, as, token)
	require.NoError(t, err)

	return res.GetVerified().GetOk() && res.GetToken() != ""
}

// TestAnInvitationIsGoodUntilTheyHaveAWayIn: an invitation is spent and
// spent again by somebody with no way in, signs them in fresh enough to set a
// first password of their own, and is dead once they have one -- a password,
// or an account at a provider.
func TestAnInvitationIsGoodUntilTheyHaveAWayIn(t *testing.T) {
	b := newInvitingBed(t, nil)

	t.Run("a first password", func(t *testing.T) {
		x := require.New(t)
		erlich := b.person(t, "erlich")
		token := b.invited(t, erlich)

		x.True(b.lets(t, b.atFront(), token), "an invitation did not let them in")
		res, err := b.redeems(t, b.atFront(), token, getMe, setPassword)
		x.NoError(err)
		x.True(res.GetVerified().GetOk(), "an invitation opened once was not good the second time")
		x.Equal(erlich.Bytes(), res.GetVerified().GetHolder())

		// As them, through the delegation the second spend answered: a first
		// password takes a sign-in a few minutes old, and this one is.
		as := metadata.NewOutgoingContext(b.ctx, metadata.Pairs(
			"authorization", "Bearer "+b.Token, keys.HeaderAt, "contoso.example", keys.HeaderActing, res.GetToken()))
		_, err = app.NewCredentialServiceClient(b.Conn).Set(as, app.CredentialSetRequest_builder{
			Holder: app.HolderRef_builder{Id: erlich.Bytes()}.Build(),
			Secret: []byte("a password of erlich's own choosing"),
		}.Build())
		x.NoError(err, "somebody let in by an invitation could not set a first password")

		x.False(b.lets(t, b.atFront(), token), "an invitation outlived their first way in")
	})

	t.Run("an account at a provider", func(t *testing.T) {
		x := require.New(t)
		jared := b.person(t, "jared")
		token := b.invited(t, jared)
		x.True(b.lets(t, b.atFront(), token))

		mustIdentity(t, b.ctx, b.Server, jared, "github", "jared-at-github")
		x.False(b.lets(t, b.atFront(), token), "an invitation outlived an account connected")
	})
}

// TestASecondInvitationEndsTheFirst: the last one is the one that works.
func TestASecondInvitationEndsTheFirst(t *testing.T) {
	x := require.New(t)
	b := newInvitingBed(t, nil)
	erlich := b.person(t, "erlich")

	first := b.invited(t, erlich)
	second := b.invited(t, erlich)

	x.False(b.lets(t, b.atFront(), first), "a first invitation outlived the second")
	x.True(b.lets(t, b.atFront(), second))

	n, err := b.Ent.Link.Query().Where(entlink.DateErasedIsNil()).Count(b.ctx)
	x.NoError(err)
	x.Equal(1, n, "an invitation replaced is a row left open")
}

// TestInviteIsForSomebodyWithNoWayIn: each refusal of `HolderService/Invite`,
// in words of its own, and how long one is good for.
func TestInviteIsForSomebodyWithNoWayIn(t *testing.T) {
	b := newInvitingBed(t, nil)
	as := bearing(b.ctx, b.adminKey)

	refused := func(t *testing.T, who pdid.Id, code codes.Code, says string) {
		t.Helper()

		_, err := b.invite(t, as, who)
		require.Equal(t, code, status.Code(err), "%v", err)
		require.Contains(t, status.Convert(err).Message(), says)
	}

	t.Run("somebody who can sign in already", func(t *testing.T) {
		gilfoyle := b.person(t, "gilfoyle")
		require.NoError(t, setFor(b.ctx, b.Server, gilfoyle.Bytes(), "correct horse battery staple"))
		refused(t, gilfoyle, codes.FailedPrecondition, "they can sign in already")

		dinesh := b.person(t, "dinesh")
		addedKey(t, b.ctx, b.keyedBuilt, dinesh, []string{getMe})
		refused(t, dinesh, codes.FailedPrecondition, "they can sign in already")
	})
	t.Run("somebody suspended", func(t *testing.T) {
		monica := b.person(t, "monica")
		_, err := b.Ungated.Holder().Disable(b.ctx, app.HolderDisableRequest_builder{Ref: app.HolderRef_builder{Id: monica.Bytes()}.Build()}.Build())
		require.NoError(t, err)
		refused(t, monica, codes.FailedPrecondition, "suspended")
	})
	t.Run("an app's holder", func(t *testing.T) {
		v, err := b.Ungated.Holder().Add(b.ctx, app.HolderAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
			Alias:  "loft",
			Labels: map[string]string{app.LabelApp: "loft"},
		}.Build())
		require.NoError(t, err)
		refused(t, mustId(t, v.GetId()), codes.FailedPrecondition, "an app's holder")
	})
	t.Run("too long, or already over", func(t *testing.T) {
		x := require.New(t)
		ron := b.person(t, "ron")
		ref := app.HolderRef_builder{Id: ron.Bytes()}.Build()

		for _, at := range []time.Time{time.Now().Add(31 * 24 * time.Hour), time.Now().Add(-time.Minute)} {
			_, err := b.holders.Invite(as, app.HolderInviteRequest_builder{Ref: ref, DateExpired: timestamppb.New(at)}.Build())
			x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		}

		v, err := b.invite(t, as, ron)
		x.NoError(err)
		x.WithinDuration(time.Now().Add(vouch.InviteFor), v.GetDateExpired().AsTime(), time.Minute, "empty is seven days")

		at := time.Now().Add(30 * 24 * time.Hour).Add(-time.Minute)
		v, err = b.holders.Invite(as, app.HolderInviteRequest_builder{Ref: ref, DateExpired: timestamppb.New(at)}.Build())
		x.NoError(err)
		x.WithinDuration(at, v.GetDateExpired().AsTime(), time.Millisecond)
	})
	t.Run("a closed tenant, asked with no frame", func(t *testing.T) {
		x := require.New(t)
		fabrikam := add(t, b.ctx, b.Server, "fabrikam")
		laurie := addHolder(t, b.ctx, b.Server, fabrikam, "laurie")
		ref := app.HolderRef_builder{Id: laurie.Bytes()}.Build()

		// The deployment's own work passes the rule about who may, as there,
		// and is written naming nobody: `issued_to` empty and not null, which
		// PostgreSQL refused as a nil.
		v, err := b.Ungated.Holder().Invite(b.ctx, app.HolderInviteRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		row, err := b.Ent.Link.Query().Where(entlink.Invite(true), entlink.DateErasedIsNil(), entlink.HasHolderWith(entholder.Id(laurie.Uuid()))).Only(b.ctx)
		x.NoError(err)
		x.NotNil(row.IssuedTo)
		x.Empty(row.IssuedTo, "an invitation nobody asked for names somebody")

		// And read as well as written: a caller of fabrikam's spends it.
		answersAt(t, b.Server, fabrikam, "fabrikam.example")
		front := addHolder(t, b.ctx, b.Server, fabrikam, "front")
		nominates(t, b.Server, fabrikam, b.Service, front)
		permits(t, b.ctx, b.keyedBuilt, fabrikam, front, "fronts", redeem)
		res, err := b.redeems(t, arrivedAt(b.ctx, b.Token, "fabrikam.example"), v.GetToken())
		x.NoError(err)
		x.True(res.GetVerified().GetOk(), "an invitation the deployment made was not spent at the person's tenant")
		x.Equal(laurie.Bytes(), res.GetVerified().GetHolder())

		_, err = b.Ungated.Tenant().Close(b.ctx, app.TenantCloseRequest_builder{Ref: app.TenantRef_builder{Id: fabrikam.Bytes()}.Build()}.Build())
		x.NoError(err)
		_, err = b.Ungated.Holder().Invite(b.ctx, app.HolderInviteRequest_builder{Ref: ref}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "closed")
	})
}

// TestInvitingIsHeldAcrossTheTenantAndOverNobodyWider: it writes a way into an
// account, so it is held as `Identity.Add` is -- over nobody who holds more
// than the caller -- and across the tenant: held in a site only, it is
// refused.
func TestInvitingIsHeldAcrossTheTenantAndOverNobodyWider(t *testing.T) {
	b := newInvitingBed(t, nil)
	invite := app.HolderService_Invite_FullMethodName

	t.Run("a caller who holds less than the person", func(t *testing.T) {
		x := require.New(t)
		hr := addHolder(t, b.ctx, b.Server, b.Contoso, "hr")
		permits(t, b.ctx, b.keyedBuilt, b.Contoso, hr, "invites", invite)
		as := bearing(b.ctx, addedKey(t, b.ctx, b.keyedBuilt, hr, []string{invite}))

		_, err := b.invite(t, as, b.person(t, "erlich"))
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)

		// And somebody who holds nothing is nobody wider.
		_, err = b.invite(t, as, addHolder(t, b.ctx, b.Server, b.Contoso, "intern"))
		x.NoError(err)
	})

	t.Run("a caller who holds it in a site only", func(t *testing.T) {
		x := require.New(t)
		seoul, err := b.Ungated.Site().Add(b.ctx, app.SiteAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Alias: "seoul",
		}.Build())
		x.NoError(err)
		at := app.SiteRef_builder{Id: seoul.GetId()}.Build()

		lead := addHolder(t, b.ctx, b.Server, b.Contoso, "lead")
		newcomer := addHolder(t, b.ctx, b.Server, b.Contoso, "newcomer")
		for _, who := range []pdid.Id{lead, newcomer} {
			_, err := b.Ungated.SiteMembership().Add(b.ctx, app.SiteMembershipAddRequest_builder{
				Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(), Site: at,
			}.Build())
			x.NoError(err)
		}
		role, err := b.Ungated.Role().Add(b.ctx, app.RoleAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Alias: "seoul-admin",
			Site: at, Methods: []string{everything},
		}.Build())
		x.NoError(err)
		_, err = b.Ungated.Binding().Add(b.ctx, app.BindingAddRequest_builder{
			Role: app.RoleRef_builder{Id: role.GetId()}.Build(), Holder: app.HolderRef_builder{Id: lead.Bytes()}.Build(), Site: at,
		}.Build())
		x.NoError(err)

		_, err = b.invite(t, bearing(b.ctx, addedKey(t, b.ctx, b.keyedBuilt, lead, []string{everything})), newcomer)
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
	})
}

// TestAnInvitationIsSpentInItsOwnTenantOnly: bound to the person's tenant and
// not to who minted it, so any front door of that tenant spends it -- and a
// caller of another tenant, the deployment's bare key and a Login App's key
// are each answered as for a token that is none, or not let ask at all.
func TestAnInvitationIsSpentInItsOwnTenantOnly(t *testing.T) {
	x := require.New(t)
	b := newInvitingBed(t, nil)
	token := b.invited(t, b.person(t, "erlich"))

	// Another tenant's front door, through the same key: what `roster-at`
	// names decides, and fabrikam's door is not contoso's.
	fabrikam := add(t, b.ctx, b.Server, "fabrikam")
	answersAt(t, b.Server, fabrikam, "fabrikam.example")
	theirs := addHolder(t, b.ctx, b.Server, fabrikam, "front")
	nominates(t, b.Server, fabrikam, b.Service, theirs)
	permits(t, b.ctx, b.keyedBuilt, fabrikam, theirs, "fronts", redeem)
	x.False(b.lets(t, arrivedAt(b.ctx, b.Token, "fabrikam.example"), token), "another tenant's front door spent an invitation")

	// The deployment's key as itself, which holds Redeem and is of no tenant.
	x.False(b.lets(t, bearing(b.ctx, b.Token), token), "the deployment's bare key spent an invitation")

	// A Login App's key, which holds no Redeem: refused before anything is read.
	login := keyed(t, b.ctx, b.keyedBuilt, "login", cli.LoginMethods)
	_, err := b.redeems(t, bearing(b.ctx, login), token)
	x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)

	// And the account app's, at contoso: not the caller that asked (the
	// administrator), and spent.
	x.True(b.lets(t, b.atFront(), token), "the person's own tenant's front door could not spend an invitation")
}

// TestAnInvitationIsNoOtherKindOfLink: the discriminator is read on every
// door. A recovery, a verify, a departure and a console link are none of
// them spent as an invitation is -- by another caller of the tenant -- and an
// invitation is spent by none of their doors.
func TestAnInvitationIsNoOtherKindOfLink(t *testing.T) {
	b := newInvitingBed(t, func(c *cmd.Config) { c.SignIn.Enabled = true })
	offersLeave(t, b.ctx, b.Server, b.Contoso, true)
	erlich := b.person(t, "erlich")
	mailbox := proves(t, b.ctx, b.Server, erlich, "erlich@contoso.example")

	t.Run("the other kinds, spent by another caller of the tenant", func(t *testing.T) {
		for _, tc := range []struct {
			kind string
			row  func(*app.LinkAddRequest_builder)
		}{
			{"a recovery", func(*app.LinkAddRequest_builder) {}},
			{"a verify", func(v *app.LinkAddRequest_builder) { v.Email = app.EmailRef_builder{Id: mailbox.GetId()}.Build() }},
			{"a departure", func(v *app.LinkAddRequest_builder) {
				v.Email = app.EmailRef_builder{Id: mailbox.GetId()}.Build()
				v.Leave = proto.Bool(true)
			}},
			{"a console link", func(v *app.LinkAddRequest_builder) { v.At = "contoso.example" }},
		} {
			t.Run(tc.kind, func(t *testing.T) {
				token, sum, err := vouch.MintLink()
				require.NoError(t, err)
				v := app.LinkAddRequest_builder{
					Holder:      app.HolderRef_builder{Id: erlich.Bytes()}.Build(),
					Secret:      sum,
					IssuedTo:    b.admin.Bytes(),
					DateExpired: timestamppb.New(time.Now().Add(time.Hour)),
				}
				tc.row(&v)
				_, err = b.Ungated.Link().Add(b.ctx, v.Build())
				require.NoError(t, err)

				require.False(t, b.lets(t, b.atFront(), token), "%s was spent as an invitation", tc.kind)
			})
		}
	})

	t.Run("an invitation, at the other kinds' doors", func(t *testing.T) {
		x := require.New(t)
		token := b.invited(t, erlich)

		_, err := b.vouches.Leave(b.atFront(), app.VouchLeaveRequest_builder{Token: token, Confirm: "erlich"}.Build())
		x.Equal(codes.NotFound, status.Code(err), "an invitation was spent as a departure: %v", err)

		_, err = app.NewEmailServiceClient(b.Conn).Confirm(b.atFront(), app.EmailConfirmRequest_builder{Token: token}.Build())
		x.Equal(codes.NotFound, status.Code(err), "an invitation was spent as a verify: %v", err)

		_, err = app.NewAuthServiceClient(b.Conn).SignIn(metadata.NewOutgoingContext(b.ctx, arrivingAt(t, "contoso.example")),
			app.AuthSignInRequest_builder{Link: token}.Build())
		x.Equal(codes.Unauthenticated, status.Code(err), "an invitation was spent at the user console: %v", err)

		x.True(b.lets(t, b.atFront(), token), "an invitation is spent by Redeem")
	})
}

// TestAnInvitationIsForNobodyWhoseDomainRoutes: in a tenant that says
// `routed_only`, somebody with an address at a domain that routes to a
// connection -- proved or not -- is sent there and not invited, and a domain
// that begins to route after the invitation makes the link dead. A tenant
// whose domain routes and that does not say it is not that.
func TestAnInvitationIsForNobodyWhoseDomainRoutes(t *testing.T) {
	b := newInvitingBed(t, nil)
	arrivesThrough(t, b.Server, b.Contoso, "entra")
	at := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()

	routes := func(t *testing.T, tenant *app.TenantRef, domain string) {
		t.Helper()

		_, err := b.Ungated.MailDomain().Add(b.ctx, app.MailDomainAddRequest_builder{Tenant: tenant, Name: domain, Provider: "entra"}.Build())
		require.NoError(t, err)
	}
	entered := func(t *testing.T, who pdid.Id, address string) {
		t.Helper()

		_, err := b.Ungated.Email().Add(b.ctx, app.EmailAddRequest_builder{
			Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(), Address: address,
		}.Build())
		require.NoError(t, err)
	}

	// Said nowhere yet: the domain routes, and contoso does not say
	// `routed_only`.
	routes(t, at, "contoso.example")
	erlich := b.person(t, "erlich")
	entered(t, erlich, "erlich@contoso.example")
	b.invited(t, erlich)

	_, err := b.Ungated.Tenant().Patch(b.ctx, app.TenantPatchRequest_builder{
		Ref: at, Config: app.TenantConfig_builder{RoutedOnly: true}.Build(), DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(t, err)

	t.Run("an unproved address at a routed domain is refused", func(t *testing.T) {
		x := require.New(t)
		dinesh := b.person(t, "dinesh")
		entered(t, dinesh, "dinesh@contoso.example")

		_, err := b.invite(t, bearing(b.ctx, b.adminKey), dinesh)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "sign in here through entra only")
		x.Contains(status.Convert(err).Message(), "linked by an administrator (IdentityService/Add)")
	})

	t.Run("a domain that begins to route ends the link", func(t *testing.T) {
		x := require.New(t)
		richard := b.person(t, "richard")
		entered(t, richard, "richard@hooli.example")
		token := b.invited(t, richard)
		x.True(b.lets(t, b.atFront(), token))

		routes(t, at, "hooli.example")
		x.False(b.lets(t, b.atFront(), token), "an invitation outlived its domain beginning to route")
	})
}

// TestTheTrailSaysWhoInvitedWhomAndNoLineSaysTheToken: the invitation is a
// row on the trail, written by whoever invited and about whom, and the token
// is on none of it nor on any line the deployment logs.
func TestTheTrailSaysWhoInvitedWhomAndNoLineSaysTheToken(t *testing.T) {
	x := require.New(t)
	b := newInvitingBed(t, nil)
	erlich := b.person(t, "erlich")

	said := &heard{}
	g, err := b.Grpc(log.Into(t.Context(), slog.New(slog.NewJSONHandler(said, &slog.HandlerOptions{Level: slog.LevelDebug}))), cmd.Config{})
	x.NoError(err)
	conn := pdtest.Serve(t, g)

	v, err := app.NewHolderServiceClient(conn).Invite(bearing(b.ctx, b.adminKey),
		app.HolderInviteRequest_builder{Ref: app.HolderRef_builder{Id: erlich.Bytes()}.Build()}.Build())
	x.NoError(err)
	token := v.GetToken()
	_, err = app.NewVouchServiceClient(conn).Redeem(b.atFront(), app.VouchRedeemRequest_builder{Token: token, Methods: []string{getMe}}.Build())
	x.NoError(err)
	_, err = app.NewVouchServiceClient(conn).Redeem(b.atFront(), app.VouchRedeemRequest_builder{Token: token + "x", Methods: []string{getMe}}.Build())
	x.NoError(err)

	rows, err := b.Ent.Audit.Query().Where(entaudit.DomainEQ(uint32(pd.LinkDomain))).All(b.ctx)
	x.NoError(err)
	x.NotEmpty(rows, "an invitation is not on the trail")
	found := false
	for _, r := range rows {
		for _, c := range [][]byte{r.Patch, r.Value} {
			x.NotContains(string(c), token, "the trail holds the token")
		}
		if r.ActorId == b.admin.Uuid() && strings.Contains(r.Action, "Invite") {
			found = true
		}
	}
	x.True(found, "the trail does not say who invited")

	said.mu.Lock()
	defer said.mu.Unlock()
	x.NotContains(said.b.String(), token, "a line of the log holds the token")
}
