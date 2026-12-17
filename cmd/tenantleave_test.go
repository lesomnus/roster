package cmd_test

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"
	"github.com/lesomnus/payday/trail"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/ent"
	entaudit "github.com/lesomnus/roster/internal/ent/audit"
	entbinding "github.com/lesomnus/roster/internal/ent/binding"
	entconsent "github.com/lesomnus/roster/internal/ent/consent"
	entcredential "github.com/lesomnus/roster/internal/ent/credential"
	entemail "github.com/lesomnus/roster/internal/ent/email"
	entgroup "github.com/lesomnus/roster/internal/ent/group"
	entholder "github.com/lesomnus/roster/internal/ent/holder"
	enthost "github.com/lesomnus/roster/internal/ent/host"
	entidentity "github.com/lesomnus/roster/internal/ent/identity"
	entmaildomain "github.com/lesomnus/roster/internal/ent/maildomain"
	entrole "github.com/lesomnus/roster/internal/ent/role"
	entsite "github.com/lesomnus/roster/internal/ent/site"
	entteam "github.com/lesomnus/roster/internal/ent/team"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/forget"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/vouch"
)

// A tenant leaving (#98): close, restore while the grace lasts, destroy, and
// its alias held after it. `server/core/close.go` and `server/forget/tenant.go`.

func closes(t *testing.T, ctx context.Context, s app.Server, tenant pdid.Id) *app.Tenant {
	t.Helper()

	v, err := s.Tenant().Close(ctx, app.TenantCloseRequest_builder{
		Ref: app.TenantRef_builder{Id: tenant.Bytes()}.Build(),
	}.Build())
	require.NoError(t, err)

	return v
}

func restores(ctx context.Context, s app.Server, tenant pdid.Id) error {
	_, err := s.Tenant().Restore(ctx, app.TenantRestoreRequest_builder{
		Ref: app.TenantRef_builder{Id: tenant.Bytes()}.Build(),
	}.Build())

	return err
}

// TestAClosedTenantLetsNobodyIn is `TestADisabledHolderIsNotToSignInAndNotSignedIn`
// one level up, and reaches the same places for the same reason: nothing
// generated reads a timestamp, so `date_closed` is what the refusals make it.
// A password, a tenant key and a delegation -- asked of roster and introspected
// by an app in front -- and the tenant's own name at a front door. And a
// restore gives every one of them back, because a close destroys nothing.
func TestAClosedTenantLetsNobodyIn(t *testing.T) {
	const listHolders = "/roster.HolderService/List"

	x := require.New(t)
	b := keyFor(t, verify, introspect)
	ctx := t.Context()

	// Somebody else of contoso who may list, for a call over the wire; the
	// person whose tokens an app introspects holds nothing, as in
	// `TestASuspendedPersonIsSuspendedInFrontOfEveryApp`.
	lister := addHolder(t, ctx, b.Server, b.Contoso, "lister")
	mayList(t, ctx, b, lister, listHolders)

	_, err := b.Ungated.Credential().Set(ctx, app.CredentialSetRequest_builder{
		Holder: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
		Secret: []byte("correct horse battery staple"),
	}.Build())
	x.NoError(err)
	_, err = b.Ungated.Host().Add(ctx, app.HostAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		Name:   "contoso.example.com",
	}.Build())
	x.NoError(err)

	v := vouch.New(b.Ungated, b.Ungated)
	verifies := func() bool {
		res, err := v.Verify(ctx, app.VouchVerifyRequest_builder{
			Who:    app.VouchWho_builder{Id: b.Who.Bytes()}.Build(),
			Secret: []byte("correct horse battery staple"),
		}.Build())
		require.NoError(t, err)

		return res.GetOk()
	}
	// A key of hers for an app, asked about by that app, which is who a key
	// is answered to (`TestAKeyIsAnsweredToTheAppItIsFor`); a delegation by
	// the app it was issued to.
	foo := spenderFor(t, ctx, b)
	key := mintSpent(t, ctx, b, b.Who, foo.id, "hers", []string{"/foo.AssetService/List"}, time.Time{})
	held := delegates(t, ctx, b, b.Who, []string{listHolders}, time.Hour)
	listing := mintFor(t, ctx, b, lister, "theirs", []string{listHolders}, time.Time{})
	tokens := pdpb.NewTokenServiceClient(b.Conn)
	introspects := func(token string) error {
		as := bearing(ctx, b.Token)
		if token == key {
			as = foo.as
		}
		_, err := tokens.Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: token}.Build())

		return err
	}
	lists := func() error {
		_, err := app.NewHolderServiceClient(b.Conn).List(bearing(ctx, listing), app.HolderListRequest_builder{}.Build())

		return err
	}
	whose := func() error {
		_, err := front.New(b.Ungated).WhoseHost(ctx, app.FrontWhoseHostRequest_builder{Host: "contoso.example.com"}.Build())

		return err
	}

	x.True(verifies(), "the control: they sign in to begin with")
	x.NoError(lists())
	x.NoError(introspects(key))
	x.NoError(introspects(held))
	x.NoError(whose())

	got := closes(t, ctx, b.Ungated, b.Contoso)
	x.NotNil(got.GetDateClosed())

	t.Run("nobody of it signs in", func(t *testing.T) {
		require.False(t, verifies())
	})
	t.Run("and what they already held stops working", func(t *testing.T) {
		x := require.New(t)

		x.Equal(codes.Unauthenticated, status.Code(lists()), "a tenant key outlived its tenant closing")
		// A key is for an app of its own tenant, so the app that asks about it
		// is of the closed tenant too, and is let in no more than she is.
		x.Equal(codes.Unauthenticated, status.Code(introspects(key)), "an app in front kept letting them in with a key")
		x.Equal(codes.NotFound, status.Code(introspects(held)), "and with a delegation")
	})
	t.Run("and its name says it is closed", func(t *testing.T) {
		require.Equal(t, codes.FailedPrecondition, status.Code(whose()))
	})

	// Nothing was destroyed, so everything comes back.
	x.NoError(restores(ctx, b.Ungated, b.Contoso))
	x.True(verifies())
	x.NoError(lists())
	x.NoError(introspects(key))
	x.NoError(introspects(held))
	x.NoError(whose())
}

// TestANominationIntoAClosedTenantActsAsNobody: a deployment key narrowed with
// `roster-at` is answered as the holder the tenant nominated, and that holder's
// tenant is closed -- so the key is refused there, as everybody of it is.
func TestANominationIntoAClosedTenantActsAsNobody(t *testing.T) {
	x := require.New(t)
	b := keyFor(t, app.TenantService_Get_FullMethodName)
	ctx := t.Context()

	nominates(t, b.Server, b.Contoso, b.Service, b.Who)
	asks := func() error {
		_, err := app.NewMeServiceClient(b.Conn).Get(arrivedAt(ctx, b.Token, front.AtTenant("contoso")), app.MeGetRequest_builder{}.Build())

		return err
	}
	x.NoError(asks(), "the control: the nomination answers to begin with")

	closes(t, ctx, b.Ungated, b.Contoso)
	x.Equal(codes.Unauthenticated, status.Code(asks()), "a deployment key went on acting inside a closed tenant")
}

// TestClosingIsRefusedWhereNobodyCouldUndoIt.
func TestClosingIsRefusedWhereNobodyCouldUndoIt(t *testing.T) {
	b := keyFor(t)
	ctx := t.Context()

	t.Run("twice, which would restart the grace", func(t *testing.T) {
		x := require.New(t)
		t0 := add(t, ctx, b.Server, "twice")

		closes(t, ctx, b.Ungated, t0)
		_, err := b.Ungated.Tenant().Close(ctx, app.TenantCloseRequest_builder{
			Ref: app.TenantRef_builder{Id: t0.Bytes()}.Build(),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err))
	})

	t.Run("on the control plane, whose one tenant is the deployment", func(t *testing.T) {
		x := require.New(t)
		k := add(t, ctx, b.Control, "operators")

		_, err := b.Control.Ungated.Tenant().Close(ctx, app.TenantCloseRequest_builder{
			Ref: app.TenantRef_builder{Id: k.Bytes()}.Build(),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err))
	})

	t.Run("on a tenant a file declared, from inside it", func(t *testing.T) {
		x := require.New(t)
		t0 := add(t, ctx, b.Server, "declared")
		who := addHolder(t, ctx, b.Server, t0, "someone")
		// The mark `roster resources` leaves, written as it writes it.
		x.NoError(b.Ent.Tenant.UpdateOneId(t0.Uuid()).SetLabels(map[string]string{cmd.Declared: "customers.yaml"}).Exec(bare.TrustAdmission(ctx)))

		// As somebody who may close it -- across the tenant, since a close
		// reaches all of it -- so that what refuses is the file.
		bt := &built{Server: b.Server}
		_, err := b.Ungated.Tenant().Close(bt.as(ctx, who, t0), app.TenantCloseRequest_builder{
			Ref: app.TenantRef_builder{Id: t0.Bytes()}.Build(),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err))
	})

	t.Run("and a tenant is made open", func(t *testing.T) {
		x := require.New(t)

		for _, req := range []*app.TenantAddRequest{
			app.TenantAddRequest_builder{Alias: "born-closed", DateClosed: timestamppb.Now()}.Build(),
			app.TenantAddRequest_builder{Alias: "born-destroyed", DateDestroyed: timestamppb.Now()}.Build(),
			app.TenantAddRequest_builder{Alias: "born-held", Hold: "a case nobody opened"}.Build(),
		} {
			_, err := b.Ungated.Tenant().Add(ctx, req)
			x.Equal(codes.InvalidArgument, status.Code(err), req.GetAlias())
		}
	})
}

// TestARestoreHasAGrace: `tenant.restore_within` after a close, the tenant is
// destroyed and `Restore` refuses -- even before a sweep has got to it, because
// what decides is the window and not how recently something ran.
func TestARestoreHasAGrace(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.Tenant.RestoreWithin = time.Hour })

	closes(t, ctx, b.Ungated, b.Contoso)
	x.NoError(restores(ctx, b.Ungated, b.Contoso), "inside the grace")
	x.Equal(codes.FailedPrecondition, status.Code(restores(ctx, b.Ungated, b.Contoso)), "nothing to undo on an open tenant")

	closes(t, ctx, b.Ungated, b.Contoso)
	x.NoError(b.Ent.Tenant.UpdateOneId(b.Contoso.Uuid()).SetDateClosed(time.Now().Add(-2 * time.Hour)).Exec(bare.TrustAdmission(ctx)))
	x.Equal(codes.FailedPrecondition, status.Code(restores(ctx, b.Ungated, b.Contoso)), "a close restored after its grace ran out")

	vs, err := forget.DueTenants(ctx, b.Ent, time.Now().Add(-time.Hour))
	x.NoError(err)
	x.Contains(vs, b.Contoso)
	x.NotContains(vs, b.Fabrikam)
}

// TestADestroyedTenantLeavesNothingOfItsOwn.
//
// Every person forgotten -- their rows gone and their holder blank -- and every
// other row of the tenant removed, while the row and its alias stay: the trail
// names it by identifier, and the alias is held. The other tenant keeps every
// row it had. And a tenant half destroyed cannot be restored: the first write
// is the stamp.
func TestADestroyedTenantLeavesNothingOfItsOwn(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	// Contoso, with a bit of everything; fabrikam, the same, to stay put.
	stock := func(in pdid.Id, alias string) {
		who := b.holder(t, ctx, in, "erin")
		b.identity(t, ctx, who, "github", "gh-erin-"+alias)
		b.addressOf(t, ctx, who, "erin@"+alias+".example")
		// And what she consented to, which forgetting her leaves and
		// destroying the tenant does not.
		_, err := b.Ungated.Consent().Add(ctx, app.ConsentAddRequest_builder{
			Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(), App: who.Bytes(),
			Document: "terms", Version: "1", Act: app.ConsentAct_CONSENT_ACT_AGREE, Seq: 1,
		}.Build())
		x.NoError(err)
		_, err = b.Ungated.Credential().Set(ctx, app.CredentialSetRequest_builder{
			Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(),
			Secret: []byte("correct horse battery staple"),
		}.Build())
		x.NoError(err)
		b.mayAnything(who, in)
		s := b.site(t, ctx, in, "hq")
		_, err = b.Ungated.Team().Add(ctx, app.TeamAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: in.Bytes()}.Build(), Alias: "ops",
			Site: app.SiteRef_builder{Id: s.Bytes()}.Build(),
		}.Build())
		x.NoError(err)
		_, err = b.Ungated.Group().Add(ctx, app.GroupAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: in.Bytes()}.Build(), Alias: "all",
		}.Build())
		x.NoError(err)
		_, err = b.Ungated.Host().Add(ctx, app.HostAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: in.Bytes()}.Build(), Name: alias + ".example.com",
		}.Build())
		x.NoError(err)
		_, err = b.Ungated.MailDomain().Add(ctx, app.MailDomainAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: in.Bytes()}.Build(), Name: alias + ".example",
		}.Build())
		x.NoError(err)
	}
	stock(b.Contoso, "contoso")
	stock(b.Fabrikam, "fabrikam")

	count := func(in pdid.Id) map[string]int {
		k := in.Uuid()
		n := map[string]int{}
		var err error
		n["role"], err = b.Ent.Role.Query().Where(entrole.TenantId(k)).Count(ctx)
		x.NoError(err)
		n["site"], err = b.Ent.Site.Query().Where(entsite.TenantId(k)).Count(ctx)
		x.NoError(err)
		n["team"], err = b.Ent.Team.Query().Where(entteam.TenantId(k)).Count(ctx)
		x.NoError(err)
		n["group"], err = b.Ent.Group.Query().Where(entgroup.TenantId(k)).Count(ctx)
		x.NoError(err)
		n["host"], err = b.Ent.Host.Query().Where(enthost.TenantId(k)).Count(ctx)
		x.NoError(err)
		n["mail domain"], err = b.Ent.MailDomain.Query().Where(entmaildomain.TenantId(k)).Count(ctx)
		x.NoError(err)
		n["living holder"], err = b.Ent.Holder.Query().Where(entholder.TenantId(k), entholder.AliasNEQ("")).Count(ctx)
		x.NoError(err)
		n["email"], err = b.Ent.Email.Query().Where(entemail.HasHolderWith(entholder.TenantId(k))).Count(ctx)
		x.NoError(err)
		n["identity"], err = b.Ent.Identity.Query().Where(entidentity.HasHolderWith(entholder.TenantId(k))).Count(ctx)
		x.NoError(err)
		n["credential"], err = b.Ent.Credential.Query().Where(entcredential.HasHolderWith(entholder.TenantId(k))).Count(ctx)
		x.NoError(err)
		n["binding"], err = b.Ent.Binding.Query().Where(entbinding.Or(entbinding.HasRoleWith(entrole.TenantId(k)), entbinding.HasHolderWith(entholder.TenantId(k)))).Count(ctx)
		x.NoError(err)
		n["consent"], err = b.Ent.Consent.Query().Where(entconsent.TenantId(k)).Count(ctx)
		x.NoError(err)

		return n
	}
	theirs := count(b.Fabrikam)
	for k, v := range count(b.Contoso) {
		x.Positive(v, "contoso had no %s to begin with, so this proves nothing", k)
	}

	_, err := forget.DestroyTenant(ctx, b.Ent, b.Assets, b.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.ErrorContains(err, "is open", "an open tenant destroyed under the people signed in to it")

	closes(t, ctx, b.Ungated, b.Contoso)
	res, err := forget.DestroyTenant(ctx, b.Ent, b.Assets, b.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.NoError(err)
	x.Positive(res.People)
	x.Positive(res.Rows)

	for k, v := range count(b.Contoso) {
		x.Zero(v, "a destroyed tenant still has its %s", k)
	}
	x.Equal(theirs, count(b.Fabrikam), "destroying one tenant reached another")

	v, err := b.Ent.Tenant.Get(ctx, b.Contoso.Uuid())
	x.NoError(err)
	x.NotNil(v.DateDestroyed)
	x.Equal("contoso", v.Alias, "the alias is held, and the row is what holds it")
	x.Empty(v.Name)
	x.Empty(v.Labels)

	x.Equal(codes.FailedPrecondition, status.Code(restores(ctx, b.Ungated, b.Contoso)), "a destroyed tenant came back")

	// Again is nothing new, which is what lets a sweep finish one that stopped.
	again, err := forget.DestroyTenant(ctx, b.Ent, b.Assets, b.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.NoError(err)
	x.Zero(again.People)
	x.Zero(again.Rows)

	t.Run("and one that stopped part way is finished", func(t *testing.T) {
		x := require.New(t)

		// A tenant stamped and with somebody left: what an interrupted
		// destruction leaves.
		t0 := b.tenant(t, ctx, "halfway")
		b.holder(t, ctx, t0, "left")
		closes(t, ctx, b.Ungated, t0)
		x.NoError(b.Ent.Tenant.UpdateOneId(t0.Uuid()).SetDateDestroyed(time.Now()).Exec(bare.TrustAdmission(ctx)))

		x.Equal(codes.FailedPrecondition, status.Code(restores(ctx, b.Ungated, t0)), "a tenant half destroyed came back")

		vs, err := forget.Unfinished(ctx, b.Ent)
		x.NoError(err)
		x.Equal([]pdid.Id{t0}, vs)
		vs, err = forget.DueTenants(ctx, b.Ent, time.Now().Add(-time.Hour))
		x.NoError(err)
		x.Contains(vs, t0, "the sweep would not have finished it")
	})
}

// TestAHoldStopsEveryDestruction: an operator's hold keeps a tenant as it is.
// A destruction by hand is refused, the sweep passes it by, the people of it
// whose own grace runs out are not forgotten on a clock -- and lifted, the
// sweep finishes what it stopped. Placing and lifting are in the trail.
func TestAHoldStopsEveryDestruction(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.Tenant.RestoreWithin = time.Hour })

	erin := b.holder(t, ctx, b.Contoso, "erin")
	_, err := b.Ungated.Holder().Erase(ctx, app.HolderRef_builder{Id: erin.Bytes()}.Build())
	x.NoError(err)
	closes(t, ctx, b.Ungated, b.Contoso)
	x.NoError(b.Ent.Tenant.UpdateOneId(b.Contoso.Uuid()).SetDateClosed(time.Now().Add(-2 * time.Hour)).Exec(bare.TrustAdmission(ctx)))

	x.Error(forget.Hold(ctx, b.Ungated, b.Contoso, "  "), "a hold nobody can read the reason for")
	x.NoError(forget.Hold(ctx, b.Ungated, b.Contoso, "Contoso v. Fabrikam, 2026-123"))

	_, err = forget.DestroyTenant(ctx, b.Ent, b.Assets, b.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.ErrorIs(err, forget.ErrHeld)

	vs, err := forget.DueTenants(ctx, b.Ent, time.Now().Add(-time.Hour))
	x.NoError(err)
	x.NotContains(vs, b.Contoso, "the sweep would have destroyed a held tenant")

	people, err := forget.Due(ctx, b.Ent, time.Now().Add(time.Hour))
	x.NoError(err)
	x.NotContains(people, erin, "a held tenant's people were forgotten on a clock")

	// And the trail answers to it, as it answers to payday's own holds.
	ans, err := forget.Holds(b.Ent)(ctx, b.Contoso)
	x.NoError(err)
	x.NotNil(ans.Hold)
	x.Contains(ans.Hold.Why, "2026-123")
	ans, err = forget.Holds(b.Ent)(ctx, b.Fabrikam)
	x.NoError(err)
	x.Nil(ans.Hold)

	x.NoError(forget.Lift(ctx, b.Ungated, b.Contoso))
	x.Error(forget.Lift(ctx, b.Ungated, b.Contoso), "lifting what is not there")

	vs, err = forget.DueTenants(ctx, b.Ent, time.Now().Add(-time.Hour))
	x.NoError(err)
	x.Contains(vs, b.Contoso, "lifted, and still not due")
	people, err = forget.Due(ctx, b.Ent, time.Now().Add(time.Hour))
	x.NoError(err)
	x.Contains(people, erin)

	// Both acts are recorded: an operator holding and releasing a customer's
	// records is the kind of thing somebody later asks about.
	n, err := b.Ent.Audit.Query().Where(entaudit.ObjectId(b.Contoso.Uuid())).Count(ctx)
	x.NoError(err)
	x.GreaterOrEqual(n, 3, "close, hold and lift each leave a trail row")
}

// TestAnAliasIsHeldAfterItsTenantIsGone.
//
// A name that found somebody still finds them after the rows are gone, so it
// is not free the moment they are: the destroyed row keeps it for
// `tenant.alias_hold`, and then it is `gone-<identifier>` and anybody may take
// it. An operator may free it sooner, on purpose, and the trail says they did.
func TestAnAliasIsHeldAfterItsTenantIsGone(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	closes(t, ctx, b.Ungated, b.Contoso)
	_, err := forget.DestroyTenant(ctx, b.Ent, b.Assets, b.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.NoError(err)

	_, err = b.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.Equal(codes.AlreadyExists, status.Code(err), "a destroyed tenant's name was free the moment it was destroyed")

	vs, err := forget.DueAliases(ctx, b.Ent, time.Now().Add(-cmd.DefaultAliasHold))
	x.NoError(err)
	x.NotContains(vs, b.Contoso, "held for a year, and due today")
	vs, err = forget.DueAliases(ctx, b.Ent, time.Now().Add(time.Minute))
	x.NoError(err)
	x.Equal([]pdid.Id{b.Contoso}, vs)

	before, err := b.Ent.Audit.Query().Where(entaudit.ObjectId(b.Contoso.Uuid())).Count(ctx)
	x.NoError(err)
	x.NoError(forget.FreeAlias(ctx, b.Ungated, b.Contoso))
	after, err := b.Ent.Audit.Query().Where(entaudit.ObjectId(b.Contoso.Uuid())).Count(ctx)
	x.NoError(err)
	x.Greater(after, before, "the name was released and nothing recorded it")

	v, err := b.Ent.Tenant.Get(ctx, b.Contoso.Uuid())
	x.NoError(err)
	x.Equal(forget.Gone(b.Contoso), v.Alias)
	x.True(strings.HasPrefix(v.Alias, "gone-"))

	_, err = b.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err, "a released name is free")

	vs, err = forget.DueAliases(ctx, b.Ent, time.Now().Add(time.Minute))
	x.NoError(err)
	x.Empty(vs, "a name released once is due again")
}

// TestTheTenantSweepDestroysAndReleases is the two clocks on their own.
func TestTheTenantSweepDestroysAndReleases(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	closes(t, ctx, b.Ungated, b.Contoso)
	x.NoError(b.Ent.Tenant.UpdateOneId(b.Contoso.Uuid()).SetDateClosed(time.Now().Add(-2 * time.Hour)).Exec(bare.TrustAdmission(ctx)))

	// And one an operator began destroying and that stopped part way, which a
	// pass finishes whatever the window -- so that a pass with none has
	// something to be seen to have done.
	halfway := b.tenant(t, ctx, "halfway")
	b.holder(t, ctx, halfway, "left")
	closes(t, ctx, b.Ungated, halfway)
	x.NoError(b.Ent.Tenant.UpdateOneId(halfway.Uuid()).SetDateDestroyed(time.Now()).Exec(bare.TrustAdmission(ctx)))

	contoso := func() *ent.Tenant {
		t.Helper()
		v, err := b.Ent.Tenant.Get(ctx, b.Contoso.Uuid())
		x.NoError(err)

		return v
	}

	// One pass runs at once; it is waited for by what it does, and then the
	// loop is stopped. It waited a fixed time, which a suite under load on
	// PostgreSQL outran.
	pass := func(within, hold time.Duration, done func() bool, why string) {
		t.Helper()
		ctx, stop := context.WithCancel(ctx)
		f := forget.SweepTenants(b.Ent, b.Assets, b.Ungated, within, hold, trail.Policy{}, audit.Contents{}, nil, time.Hour)
		over := make(chan struct{})
		go func() { defer close(over); _ = f(ctx) }()
		x.Eventually(done, 30*time.Second, 10*time.Millisecond, why)
		stop()
		<-over
	}

	pass(0, time.Hour, func() bool {
		vs, err := forget.Unfinished(ctx, b.Ent)
		x.NoError(err)

		return len(vs) == 0
	}, "a destruction that stopped part way was not finished")
	x.Nil(contoso().DateDestroyed, "with no window, destroying is an operator's act")

	pass(time.Hour, time.Hour, func() bool { return contoso().DateDestroyed != nil },
		"the grace ran out and nothing destroyed it")
	x.Equal("contoso", contoso().Alias)

	pass(time.Hour, time.Nanosecond, func() bool { return contoso().Alias == forget.Gone(b.Contoso) },
		"the hold ran out and the name was not released")
}

// TestATenantClosingIsHeardOnEachOfItsPeople: what an app holds is sessions for
// people, so a tenant closing comes down the sync stream as an event for each
// person in it, carrying the tenant's closing beside their own three stamps --
// and is heard by nobody who cannot see the tenant. Over the wire, because only
// a write through the served stack is published.
func TestATenantClosingIsHeardOnEachOfItsPeople(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	ctx, stop := context.WithCancel(ctx)
	defer stop()

	conn := served(t, b.Server)
	b.mayAnything(b.ContosoUser, b.Contoso)
	as := asOverTheWire(ctx, b.ContosoUser)
	other := b.holder(t, ctx, b.Contoso, "other")
	elsewhere := b.holder(t, ctx, b.Fabrikam, "elsewhere")

	canary := b.holder(t, ctx, b.Contoso, "canary")
	c := syncing(t, as, conn, canary)
	tenants := app.NewTenantServiceClient(conn)
	ref := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()

	// The stream sees the tenant before it closes, which is what makes the
	// closing a movement it can name for everybody -- a rename says nothing
	// about anybody, and nothing arrives for it. So it is waited for: a stream
	// that reads the rename once the close has committed sees a tenant for the
	// first time already closed, and has the facts and no movement for anybody.
	was, err := tenants.Get(as, app.TenantGetRequest_builder{
		Ref: ref, Select: app.TenantSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	_, err = tenants.Update(as, app.TenantUpdateRequest_builder{
		Ref: ref, DateUpdated: was.GetDateUpdated(), Name: z.Ptr("Contoso Ltd"),
	}.Build())
	x.NoError(err)
	x.Empty(caughtUp(t, as, conn, c, canary), "a rename said something about somebody")

	_, err = tenants.Close(as, app.TenantCloseRequest_builder{Ref: ref}.Build())
	x.NoError(err)

	want := map[string]bool{string(b.ContosoUser.Bytes()): true, string(other.Bytes()): true}
	for len(want) > 0 {
		v := about2(t, c)
		x.NotEqual(elsewhere.Bytes(), v.GetHolder(), "an app was told about a tenant it cannot read")
		if !want[string(v.GetHolder())] {
			continue
		}
		delete(want, string(v.GetHolder()))

		x.Equal(app.SyncReason_SYNC_REASON_CLOSED, v.GetReason())
		x.NotNil(v.GetDateClosed(), "the fact itself was left off the event")
		x.Equal(b.Contoso.Bytes(), v.GetTenant())
		x.Nil(v.GetDateDisabled(), "a tenant closing is not its people suspended")
	}
}

// TestARestoredTenantIsHeardToo: an app that dropped a tenant's sessions has no
// other way to learn it may stop refusing them. Heard by a deployment key, which
// hears every tenant -- and may close and restore one, which is the operator's
// path over the wire.
func TestARestoredTenantIsHeardToo(t *testing.T) {
	x := require.New(t)
	b := keyFor(t,
		app.SyncService_Watch_FullMethodName,
		app.HolderService_Invalidate_FullMethodName,
		app.TenantService_Get_FullMethodName,
		app.TenantService_Update_FullMethodName,
		app.TenantService_Close_FullMethodName,
		app.TenantService_Restore_FullMethodName,
	)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	as := bearing(ctx, b.Token)
	canary := addHolder(t, ctx, b.Server, b.Contoso, "canary")
	c := syncing(t, as, b.Conn, canary)
	tenants := app.NewTenantServiceClient(b.Conn)
	ref := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()

	// Seen open before it closes, and waited for, as in
	// TestATenantClosingIsHeardOnEachOfItsPeople.
	was, err := tenants.Get(as, app.TenantGetRequest_builder{
		Ref: ref, Select: app.TenantSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	_, err = tenants.Update(as, app.TenantUpdateRequest_builder{Ref: ref, DateUpdated: was.GetDateUpdated(), Desc: z.Ptr("seen")}.Build())
	x.NoError(err)
	x.Empty(caughtUp(t, as, b.Conn, c, canary), "a tenant's description said something about somebody")

	_, err = tenants.Close(as, app.TenantCloseRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	v := about(t, c, b.Who)
	x.Equal(app.SyncReason_SYNC_REASON_CLOSED, v.GetReason())
	x.NotNil(v.GetDateClosed())

	_, err = tenants.Restore(as, app.TenantRestoreRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	v = about(t, c, b.Who)
	x.Equal(app.SyncReason_SYNC_REASON_REOPENED, v.GetReason())
	x.Nil(v.GetDateClosed(), "restored, and the event still says closed")
}

// TestATenantLeavesFromATerminal is the commands, from a shell on the box: close
// and restore, a hold that stops `forget` and is listed, and `forget --reuse`.
// And `@newco` naming a tenant and a person at once is refused rather than
// guessed at, since destroying the wrong one is not a mistake anybody takes back.
func TestATenantLeavesFromATerminal(t *testing.T) {
	x := require.New(t)
	// Alice's key needs a method of some kind; nothing here goes through it.
	b := cliUp(t, "/roster.MeService/Get")
	ctx := t.Context()

	newco := mustId(t, b.Tenant.GetId())
	row := func() *ent.Tenant {
		t.Helper()
		v, err := b.Server.Ent.Tenant.Get(ctx, newco.Uuid())
		require.NoError(t, err)

		return v
	}

	_, err := cliRun(t, &b.Local, "tenant", "close", "@newco")
	x.NoError(err)
	x.NotNil(row().DateClosed)

	_, err = term(t, cli.NewCmdRestore(&b.Local), "@newco")
	x.NoError(err)
	x.Nil(row().DateClosed, "restored, and still closed")

	// Somebody called newco, in another tenant.
	other := add(t, ctx, b.Server, "other")
	addHolder(t, ctx, b.Server, other, "newco")
	_, err = term(t, cli.NewCmdRestore(&b.Local), "@newco")
	x.ErrorContains(err, "#tenant", "a name that is a tenant and a person was guessed at")

	_, err = cliRun(t, &b.Local, "tenant", "close", "@newco")
	x.NoError(err)
	_, err = term(t, cli.NewCmdHold(&b.Local), "place", "--why", "Contoso v. Newco", "@newco#tenant")
	x.NoError(err)
	out, err := term(t, cli.NewCmdHold(&b.Local), "ls")
	x.NoError(err)
	x.Contains(out, "@newco")
	x.Contains(out, "Contoso v. Newco")

	_, err = term(t, cli.NewCmdForget(&b.Local), "@newco#tenant")
	x.ErrorIs(err, forget.ErrHeld)
	x.Nil(row().DateDestroyed)

	_, err = term(t, cli.NewCmdHold(&b.Local), "lift", "@newco#tenant")
	x.NoError(err)
	_, err = term(t, cli.NewCmdForget(&b.Local), "--reuse", "@newco#tenant")
	x.NoError(err)

	v := row()
	x.NotNil(v.DateDestroyed)
	x.Equal(forget.Gone(newco), v.Alias, "--reuse, and the name is still held")
}

// term runs one of the commands that are not entity verbs, as a shell does.
func term(t *testing.T, k *xli.Command, args ...string) (string, error) {
	t.Helper()

	out := &bytes.Buffer{}
	k.Writer = out
	err := k.Run(t.Context(), args)

	return out.String(), err
}

// TestAHoldPlacedWhileATenantIsDestroyedStopsIt: destroying a tenant forgets its
// people one at a time, through the trail and the archive, and a hold an
// operator places while that runs stops it at the next person. Those forgotten
// already stay forgotten; the rest wait, and the sweep finishes once the hold
// is lifted.
func TestAHoldPlacedWhileATenantIsDestroyedStopsIt(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	b.holder(t, ctx, b.Contoso, "erin")
	b.holder(t, ctx, b.Contoso, "frank")
	closes(t, ctx, b.Ungated, b.Contoso)

	left := func() int {
		t.Helper()
		n, err := b.Ent.Holder.Query().Where(entholder.TenantId(b.Contoso.Uuid()), entholder.AliasNEQ("")).Count(ctx)
		x.NoError(err)

		return n
	}
	before := left()
	x.Greater(before, 2)

	// The first person forgotten is the moment a claim arrives: their rows
	// gone and the trail about them blanked in the transaction that forgets
	// them, and the archive's half it owed paid after it (payday#115). The
	// payment, and nothing inside that transaction -- a hold placed from there
	// is a second writer waiting on the first, which SQLite answers with
	// "locked" and no operator's claim ever arrives as.
	var once sync.Once
	b.Ent.Owed.Use(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			v, err := next.Mutate(ctx, m)
			if err == nil && m.Op().Is(ent.OpDelete) {
				once.Do(func() {
					x.NoError(forget.Hold(ctx, b.Ungated, b.Contoso, "a claim that arrived while it ran"))
				})
			}

			return v, err
		})
	})

	_, err := forget.DestroyTenant(ctx, b.Ent, b.Assets, b.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.ErrorIs(err, forget.ErrHeld, "a hold placed while the tenant was destroyed did not stop it")
	x.Equal(before-1, left(), "more than the one person before the hold was forgotten")

	// Lifted, the sweep's list has it, and it finishes.
	x.NoError(forget.Lift(ctx, b.Ungated, b.Contoso))
	vs, err := forget.Unfinished(ctx, b.Ent)
	x.NoError(err)
	x.Contains(vs, b.Contoso)
	_, err = forget.DestroyTenant(ctx, b.Ent, b.Assets, b.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.NoError(err)
	x.Zero(left())
}

// TestAHoldBeforeTheStampLeavesTheTenantWhole: what `DestroyTenant` checks and
// what it stamps are two statements, and a hold placed between them is a
// tenant nothing may destroy. The stamp is written on the condition the check
// found, so it is no write at all -- and the tenant is not left stamped
// destroyed, which is a tenant that can no longer be restored.
func TestAHoldBeforeTheStampLeavesTheTenantWhole(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	closes(t, ctx, b.Ungated, b.Contoso)

	// The read `DestroyTenant` makes first is the moment the hold lands.
	var once sync.Once
	b.Ent.Tenant.Intercept(ent.InterceptFunc(func(next ent.Querier) ent.Querier {
		return ent.QuerierFunc(func(ctx context.Context, q ent.Query) (ent.Value, error) {
			v, err := next.Query(ctx, q)
			once.Do(func() {
				x.NoError(b.Ent.Tenant.UpdateOneId(b.Contoso.Uuid()).
					SetDateHeld(time.Now()).SetHold("a claim that arrived in between").Exec(bare.TrustAdmission(ctx)))
			})

			return v, err
		})
	}))

	_, err := forget.DestroyTenant(ctx, b.Ent, b.Assets, b.Contoso, trail.Policy{}, audit.Contents{}, nil)
	x.ErrorIs(err, forget.ErrHeld)

	v, err := b.Ent.Tenant.Get(ctx, b.Contoso.Uuid())
	x.NoError(err)
	x.Nil(v.DateDestroyed, "a held tenant was stamped destroyed")
	n, err := b.Ent.Holder.Query().Where(entholder.TenantId(b.Contoso.Uuid()), entholder.AliasNEQ("")).Count(ctx)
	x.NoError(err)
	x.NotZero(n)
}

// TestARestoreThatReadBeforeADestroyLeavesItClosed: `Restore` reads the tenant
// and then writes, and the sweep that stamps `date_destroyed` does not ask the
// layer `Restore` is in. A restore that read before the stamp and wrote after
// it opened a tenant whose people were being forgotten. So the write is made
// on what the read decided on -- not destroyed, still closed -- and is refused
// when either moved.
func TestARestoreThatReadBeforeADestroyLeavesItClosed(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	closes(t, ctx, b.Ungated, b.Contoso)

	// A stack whose read of the tenant is followed, before anything else, by
	// the stamp: the order two processes can put the two in.
	racing := tenantsRacing{Overlay: app.NewOverlay(b.Ungated), after: func() {
		x.NoError(b.Ent.Tenant.UpdateOneId(b.Contoso.Uuid()).
			SetDateDestroyed(time.Now()).SetDateUpdated(time.Now()).Exec(bare.TrustAdmission(ctx)))
	}}
	s, err := app.Build(racing, core.Build(cmd.Rules(b.Ent), core.WithPrefix(keys.PrefixTenant)))
	x.NoError(err)

	err = restores(ctx, s, b.Contoso)
	x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)

	v, err := b.Ent.Tenant.Get(ctx, b.Contoso.Uuid())
	x.NoError(err)
	x.NotNil(v.DateDestroyed)
	x.NotNil(v.DateClosed, "a restore that read before the tenant was stamped destroyed opened it after")
}

// tenantsRacing is a stack below `server/core` whose tenant read is followed,
// once, by `after`.
type tenantsRacing struct {
	app.Overlay
	after func()
}

func (s tenantsRacing) Tenant() app.TenantServiceServer {
	return tenantRead{TenantServiceServer: s.Next().Tenant(), after: s.after}
}

type tenantRead struct {
	app.TenantServiceServer
	after func()
}

func (s tenantRead) Get(ctx context.Context, req *app.TenantGetRequest) (*app.Tenant, error) {
	v, err := s.TenantServiceServer.Get(ctx, req)
	if s.after != nil {
		s.after()
	}

	return v, err
}

// TestTwoClosesStampOnce: a close that read an open tenant while another closed
// it is refused rather than stamping again -- the stamp is what the grace runs
// from, and a second one would quietly restart the clock on destroying it. And
// the version a caller sends is still the condition it was, and one that moved
// is answered as every verb answers it.
func TestTwoClosesStampOnce(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	first := time.Now().Add(-time.Minute).Truncate(time.Second)
	racing := tenantsRacing{Overlay: app.NewOverlay(b.Ungated), after: func() {
		x.NoError(b.Ent.Tenant.UpdateOneId(b.Contoso.Uuid()).SetDateClosed(first).SetDateUpdated(time.Now()).Exec(bare.TrustAdmission(ctx)))
	}}
	s, err := app.Build(racing, core.Build(cmd.Rules(b.Ent), core.WithPrefix(keys.PrefixTenant)))
	x.NoError(err)

	_, err = s.Tenant().Close(ctx, app.TenantCloseRequest_builder{
		Ref: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
	}.Build())
	x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)

	v, err := b.Ent.Tenant.Get(ctx, b.Contoso.Uuid())
	x.NoError(err)
	x.True(first.Equal(*v.DateClosed), "a second close restarted the grace: %s", v.DateClosed)

	t.Run("with the version the caller read", func(t *testing.T) {
		x := require.New(t)
		ref := app.TenantRef_builder{Id: b.Fabrikam.Bytes()}.Build()
		was, err := b.Ungated.Tenant().Get(ctx, app.TenantGetRequest_builder{
			Ref: ref, Select: app.TenantSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
		}.Build())
		x.NoError(err)

		// Somebody else wrote in between, so the version is not this one's.
		_, err = b.Ungated.Tenant().Update(ctx, app.TenantUpdateRequest_builder{
			Ref: ref, DateUpdated: was.GetDateUpdated(), Desc: z.Ptr("edited"),
		}.Build())
		x.NoError(err)
		_, err = b.Ungated.Tenant().Close(ctx, app.TenantCloseRequest_builder{Ref: ref, DateUpdated: was.GetDateUpdated()}.Build())
		x.Equal(codes.Aborted, status.Code(err), "a close made on a version that was not the row's, which is the version moving")

		now, err := b.Ungated.Tenant().Get(ctx, app.TenantGetRequest_builder{
			Ref: ref, Select: app.TenantSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
		}.Build())
		x.NoError(err)
		_, err = b.Ungated.Tenant().Close(ctx, app.TenantCloseRequest_builder{Ref: ref, DateUpdated: now.GetDateUpdated()}.Build())
		x.NoError(err)
	})
}
