package cmd_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/ent/credential"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/server/vouch/vouchtest"
)

func TestADirectoryKeepsAWorkingAdministrator(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	as := b.directory(t, ctx)
	x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{FrontDoor: "https://account.contoso.example"}.Build()))

	h, err := b.provision(as, "erin", erinOid, "erin@contoso.example")
	x.NoError(err)
	erin := mustId(t, h.GetId())
	b.binds(t, erin, mustId(t, b.everything(t, ctx, b.Contoso).GetId()), nil)
	backup := b.holder(t, ctx, b.Contoso, core.Administers)
	request := app.HolderDeactivateRequest_builder{Ref: h.Ref(), Deleted: true}.Build()

	// Erin can sign in through the directory. The original administrator
	// still holds the role but has no way in. A different tenant's
	// administrator with a password cannot help either.
	b.sets(t, ctx, b.holder(t, ctx, b.Fabrikam, core.Administers), routedPassword)
	_, err = b.Walled.Holder().Deactivate(as, request)
	x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	row, err := b.Ent.ScimDeactivation.Query().Only(ctx)
	x.NoError(err)
	x.Equal("last_admin", row.Data.GetTrigger())
	x.Equal("delete", row.Data.GetAction())

	// With a real second path the same request can proceed. A protected
	// departure has consumed no slot and has not tripped a tenant hold.
	b.sets(t, ctx, backup, routedPassword)
	removed, err := b.Walled.Holder().Deactivate(as, request)
	x.NoError(err)
	x.NotNil(removed.GetDateDisabled())
	x.Equal(app.DirectoryStanding_DIRECTORY_STANDING_DELETED, removed.GetDirectoryStanding())
}

func TestRecoveryNeedsAnActiveAdministratorWithoutAnEnd(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	l := newLastAdmin(t, b, ctx, "recovery")
	read := func() map[pdid.Id]core.RecoveryAdmin {
		got, err := cmd.Recovery(b.Ent)(ctx, nil, l.tenant, pdid.Nil)
		x.NoError(err)
		return got
	}

	only := read()
	x.Len(only, 1)
	x.True(only[l.admin].Direct)
	x.False(only[l.admin].Eligible, "holding the role does not prove a sign-in path")
	b.sets(t, ctx, l.admin, routedPassword)
	l.throughAGroup(t, ctx)
	group := read()[l.admin]
	x.False(group.Direct)
	x.True(group.Eligible)
	x.False(group.Managed)

	second := l.second(t, ctx)
	b.sets(t, ctx, second, routedPassword)
	ref := app.HolderById(second.Bytes())
	schedule := func(start, end *timestamppb.Timestamp) {
		h, err := b.Ungated.Holder().Get(ctx, app.HolderGetById(second.Bytes()))
		x.NoError(err)
		_, err = b.Ungated.Holder().Schedule(ctx, app.HolderScheduleRequest_builder{
			Ref: ref, DateUpdated: h.GetDateUpdated(), DateStarted: start, DateExpired: end, Clear: start == nil && end == nil,
		}.Build())
		x.NoError(err)
	}
	x.True(read()[second].Eligible)
	tomorrow := timestamppb.New(time.Now().Add(24 * time.Hour).Truncate(time.Second))
	schedule(nil, tomorrow)
	x.False(read()[second].Eligible)
	schedule(tomorrow, nil)
	x.NotContains(read(), second)
	schedule(nil, nil)
	_, err := b.Ungated.Holder().Disable(ctx, app.HolderDisableRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	x.NotContains(read(), second)
}

func TestRecoveryChecksTheTenantAndTheDirectory(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	as := b.directory(t, ctx)
	h, err := b.provision(as, "erin", erinOid, "")
	x.NoError(err)
	who := mustId(t, h.GetId())
	b.binds(t, who, mustId(t, b.everything(t, ctx, b.Contoso).GetId()), nil)
	read := func() core.RecoveryAdmin {
		admins, err := cmd.Recovery(b.Ent)(ctx, nil, b.Contoso, pdid.Nil)
		x.NoError(err)
		x.Contains(admins, who)
		return admins[who]
	}

	at := app.TenantById(b.Contoso.Bytes())
	x.True(read().Managed)
	x.False(read().Eligible)
	b.sets(t, ctx, who, routedPassword)
	x.True(read().Eligible, "the local password works independently of the directory")
	_, err = b.Ent.Credential.Update().Where(credential.HolderIdEQ(who.Uuid())).
		SetDateUnlocked(time.Now().Add(time.Hour)).Save(ctx)
	x.NoError(err)
	x.False(read().Eligible, "an unavailable password")
	_, err = b.Ent.Credential.Update().Where(credential.HolderIdEQ(who.Uuid())).ClearDateUnlocked().Save(ctx)
	x.NoError(err)

	const door = "https://account.contoso.example"
	x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{Password: proto.Bool(false), FrontDoor: door}.Build()))
	x.False(read().Eligible, "the tenant disabled passwords")
	_, err = b.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
		Tenant: at, Name: "also-entra", Issuer: "https://login.microsoftonline.com/contoso/v2.0", ClientId: "another-app",
	}.Build())
	x.NoError(err)
	mustIdentity(t, ctx, b.Server, who, "also-entra", "erin-same-directory")
	x.False(read().Eligible, "a second name for the same issuer")
	enrolConnection(t, ctx, b.Ungated, at, "other")
	mustIdentity(t, ctx, b.Server, who, "other", "erin-other")
	x.True(read().Eligible, "an independent issuer")
	_, err = b.Ungated.MailDomain().Add(ctx, app.MailDomainAddRequest_builder{
		Tenant: at, Name: "contoso.example", Provider: "entra",
	}.Build())
	x.NoError(err)
	proves(t, ctx, b.Server, who, "erin@contoso.example")
	x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{RoutedOnly: true, FrontDoor: door}.Build()))
	routed := read()
	x.True(routed.SignIn)
	x.False(routed.Independent, "only the provisioning directory is permitted")
	x.False(routed.Eligible)
}

// Both people can use the directory. Keep a way in when the directory
// itself is down, even if it asks for both departures at once.
func TestTwoDeparturesKeepAnIndependentAdministrator(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	as := b.directory(t, ctx)
	x.NoError(decides(t, b.Server, b.Contoso, app.TenantConfig_builder{FrontDoor: "https://account.contoso.example"}.Build()))
	_, err := b.Ungated.Tenant().ConfigureScim(ctx, app.TenantConfigureScimRequest_builder{
		Ref: app.TenantById(b.Contoso.Bytes()), Revision: 1, Reason: "allow both departures by volume",
		Policy: app.ScimPolicy_builder{WindowSeconds: 600, Maximum: 2, Percent: 100}.Build(),
	}.Build())
	x.NoError(err)

	role := mustId(t, b.everything(t, ctx, b.Contoso).GetId())
	admin := func(alias, oid string) pdid.Id {
		h, err := b.provision(as, alias, oid, "")
		x.NoError(err)
		id := mustId(t, h.GetId())
		b.binds(t, id, role, nil)
		return id
	}
	depart := func(who pdid.Id) func() error {
		return func() error {
			_, err := b.Walled.Holder().Deactivate(as, app.HolderDeactivateRequest_builder{
				Ref: app.HolderById(who.Bytes()),
			}.Build())
			return err
		}
	}
	erin, fred := admin("erin", erinOid), admin("fred", fredOid)
	b.sets(t, ctx, erin, routedPassword)
	x.Equal(codes.FailedPrecondition, status.Code(depart(erin)()), "the only independent sign-in")

	b.sets(t, ctx, fred, routedPassword)
	errs := answeredByTheRule(depart(erin), depart(fred))
	x.ElementsMatch([]codes.Code{codes.OK, codes.FailedPrecondition},
		[]codes.Code{status.Code(errs[0]), status.Code(errs[1])}, "%v", errs)
	admins, err := cmd.Recovery(b.Ent)(ctx, nil, b.Contoso, pdid.Nil)
	x.NoError(err)
	x.NotEqual(admins[erin].Eligible, admins[fred].Eligible)
}

func TestRecoveryNeedsASecondProofTheUserConsoleCanAskFor(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	admin := b.holder(t, ctx, b.Contoso, core.Administers)
	b.sets(t, ctx, admin, routedPassword)
	x.NoError(decides(t, b.Server, b.Contoso, keeping()))
	eligible := func() bool {
		admins, err := cmd.Recovery(b.Ent)(ctx, nil, b.Contoso, pdid.Nil)
		x.NoError(err)
		return admins[admin].Eligible
	}
	_, err := b.Ungated.Credential().Enrol(ctx, app.CredentialEnrolRequest_builder{
		Holder: app.HolderById(admin.Bytes()), Kind: vouch.KindWebAuthn, Name: "key",
		Attestation: vouchtest.New(t).Register(t, vouchtest.Challenge(t)),
	}.Build())
	x.NoError(err)
	x.False(eligible(), "the key is registered at a different origin")
	_, err = b.Ungated.Credential().Enrol(ctx, app.CredentialEnrolRequest_builder{
		Holder: app.HolderById(admin.Bytes()), Kind: vouch.KindRecovery,
	}.Build())
	x.NoError(err)
	x.True(eligible(), "a recovery code can finish the local sign-in")
}
