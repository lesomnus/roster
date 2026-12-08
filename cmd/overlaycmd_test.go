package cmd_test

import (
	"fmt"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// TestTheTerminalReachesEveryOverlayVerb is D58 kept: a method an overlay
// added is a command, or a console can do something a terminal cannot. The
// seven that arrived with the two UIs, each called over the wire as a
// customer's person holding a key that names them -- walled and gated like
// any caller -- with the request as JSON the way the generated verbs take it.
func TestTheTerminalReachesEveryOverlayVerb(t *testing.T) {
	const (
		tenantUpdate     = "/roster.TenantService/Update"
		hostUpdate       = "/roster.HostService/Update"
		domainUpdate     = "/roster.MailDomainService/Update"
		connectionUpdate = "/roster.ConnectionService/Update"
		reaches          = "/roster.HolderService/Reaches"
		listBindings     = "/roster.BindingService/List"
		search           = "/roster.HolderService/Search"
		claim            = "/roster.EmailService/Claim"
		confirm          = "/roster.EmailService/Confirm"
	)

	b := cliUp(t, tenantUpdate, hostUpdate, domainUpdate, connectionUpdate, reaches, listBindings, search, claim, confirm)
	ctx := t.Context()
	at := app.TenantRef_builder{Id: b.Tenant.GetId()}.Build()
	id := func(v []byte) string {
		k, err := pdid.From(v)
		require.NoError(t, err)
		return k.String()
	}
	version := func(v interface{ GetDateUpdated() *timestamppb.Timestamp }) string {
		return v.GetDateUpdated().AsTime().Format(time.RFC3339Nano)
	}

	t.Run("tenant update", func(t *testing.T) {
		x := require.New(t)
		tn, err := b.Server.Ungated.Tenant().Get(ctx, app.TenantGetRequest_builder{Ref: at}.Build())
		x.NoError(err)

		out, err := cliRun(t, &b.Hers, "tenant", "update", "@newco",
			fmt.Sprintf(`{"date_updated":%q,"name":"Newco Ltd"}`, version(tn)))
		x.NoError(err, out)

		v, err := b.Server.Ungated.Tenant().Get(ctx, app.TenantGetRequest_builder{Ref: at}.Build())
		x.NoError(err)
		x.Equal("Newco Ltd", v.GetName())
		x.Equal("newco", v.GetAlias())
	})

	t.Run("host update", func(t *testing.T) {
		x := require.New(t)
		h, err := b.Server.Ungated.Host().Add(ctx, app.HostAddRequest_builder{Tenant: at, Name: "newco.example.com"}.Build())
		x.NoError(err)

		out, err := cliRun(t, &b.Hers, "host", "update",
			id(h.GetId()), fmt.Sprintf(`{"date_updated":%q,"desc":"production"}`, version(h)))
		x.NoError(err, out)

		v, err := b.Server.Ungated.Host().Get(ctx, app.HostGetRequest_builder{Ref: app.HostRef_builder{Id: h.GetId()}.Build()}.Build())
		x.NoError(err)
		x.Equal("production", v.GetDesc())
	})

	t.Run("mail-domain update", func(t *testing.T) {
		x := require.New(t)
		d, err := b.Server.Ungated.MailDomain().Add(ctx, app.MailDomainAddRequest_builder{Tenant: at, Name: "newco.example"}.Build())
		x.NoError(err)
		enrolConnection(t, ctx, b.Server.Ungated, at, "directory")

		out, err := cliRun(t, &b.Hers, "mail-domain", "update",
			id(d.GetId()), fmt.Sprintf(`{"date_updated":%q,"provider":"directory"}`, version(d)))
		x.NoError(err, out)

		v, err := b.Server.Ungated.MailDomain().Get(ctx, app.MailDomainGetRequest_builder{Ref: app.MailDomainRef_builder{Id: d.GetId()}.Build()}.Build())
		x.NoError(err)
		x.Equal("directory", v.GetProvider())
	})

	t.Run("connection update", func(t *testing.T) {
		x := require.New(t)
		c, err := b.Server.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
			Tenant: at, Name: "entra", Issuer: "https://login.example/v1", ClientId: "old",
		}.Build())
		x.NoError(err)

		out, err := cliRun(t, &b.Hers, "connection", "update",
			id(c.GetId()), fmt.Sprintf(`{"date_updated":%q,"client_id":"new"}`, version(c)))
		x.NoError(err, out)

		v, err := b.Server.Ungated.Connection().Get(ctx, app.ConnectionGetRequest_builder{Ref: app.ConnectionRef_builder{Id: c.GetId()}.Build()}.Build())
		x.NoError(err)
		x.Equal("new", v.GetClientId())
		x.Equal("entra", v.GetName())
	})

	t.Run("holder reaches", func(t *testing.T) {
		x := require.New(t)
		out, err := cliRun(t, &b.Hers, "holder", "reaches", "@newco/alice", `{"roster": true}`)
		x.NoError(err, out)
		x.Contains(out, reaches, "what alice reaches did not list the method she called this with")
	})

	t.Run("holder search", func(t *testing.T) {
		x := require.New(t)
		out, err := cliRun(t, &b.Hers, "holder", "search", `{"q":"ali"}`)
		x.NoError(err, out)
		x.Contains(out, "alice")
		x.NotContains(out, "bob")
	})

	t.Run("email claim, then confirm", func(t *testing.T) {
		x := require.New(t)
		e, err := b.Server.Ungated.Email().Add(ctx, app.EmailAddRequest_builder{
			Holder: app.HolderRef_builder{Id: b.Alice.GetId()}.Build(), Address: "alice@newco.example",
		}.Build())
		x.NoError(err)

		out, err := cliRun(t, &b.Hers, "email", "claim", "-o", "protojson", id(e.GetId()))
		x.NoError(err, out)
		token := regexp.MustCompile(`rl_[A-Za-z0-9_-]+`).FindString(out)
		x.NotEmpty(token, "no link in: %s", out)

		out, err = cliRun(t, &b.Hers, "email", "confirm", fmt.Sprintf(`{"token":%q}`, token))
		x.NoError(err, out)

		v, err := b.Server.Ungated.Email().Get(ctx, app.EmailGetRequest_builder{Ref: app.EmailRef_builder{Id: e.GetId()}.Build()}.Build())
		x.NoError(err)
		x.NotNil(v.GetDateVerified(), "confirmed from a terminal and not stamped")
	})
}

// TestTheTerminalChangesAPlaceOnATeamAndASitesName is D58 for the verbs a
// console reached and a terminal did not: the role on somebody's place
// (`ChangeRole`), whether they manage the team (`Promote`, `Demote`), and
// what a site is called (`Rename`) -- each called over the wire as a
// customer's person holding a key that names them.
func TestTheTerminalChangesAPlaceOnATeamAndASitesName(t *testing.T) {
	const (
		changeRole = "/roster.TeamMembershipService/ChangeRole"
		promote    = "/roster.TeamMembershipService/Promote"
		demote     = "/roster.TeamMembershipService/Demote"
		addMember  = "/roster.TeamMembershipService/Add"
		eraseMem   = "/roster.TeamMembershipService/Erase"
		rename     = "/roster.SiteService/Rename"
	)

	b := cliUp(t, changeRole, promote, demote, addMember, eraseMem, rename, getHolder)
	ctx := t.Context()
	at := app.TenantRef_builder{Id: b.Tenant.GetId()}.Build()
	id := func(v []byte) string {
		k, err := pdid.From(v)
		require.NoError(t, err)
		return k.String()
	}

	site, err := b.Server.Ungated.Site().Add(ctx, app.SiteAddRequest_builder{Tenant: at, Alias: "seoul"}.Build())
	require.NoError(t, err)
	team, err := b.Server.Ungated.Team().Add(ctx, app.TeamAddRequest_builder{Tenant: at, Alias: "ops"}.Build())
	require.NoError(t, err)
	reader, err := b.Server.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{Tenant: at, Alias: "reader", Methods: []string{getHolder}}.Build())
	require.NoError(t, err)
	place, err := b.Server.Ungated.TeamMembership().Add(ctx, app.TeamMembershipAddRequest_builder{
		Team: app.TeamRef_builder{Id: team.GetId()}.Build(), Holder: app.HolderRef_builder{Id: b.Bob.GetId()}.Build(),
	}.Build())
	require.NoError(t, err)
	row := func(t *testing.T) *app.TeamMembership {
		t.Helper()
		v, err := b.Server.Ungated.TeamMembership().Get(ctx, app.TeamMembershipGetRequest_builder{
			Ref: app.TeamMembershipRef_builder{Id: place.GetId()}.Build(),
		}.Build())
		require.NoError(t, err)
		return v
	}

	t.Run("team-membership change-role", func(t *testing.T) {
		x := require.New(t)
		out, err := cliRun(t, &b.Hers, "team-membership", "change-role", id(place.GetId()), fmt.Sprintf(`{"role":{"id":%q},"date_updated":%q}`,
			id(reader.GetId()), row(t).GetDateUpdated().AsTime().Format(time.RFC3339Nano)))
		x.NoError(err, out)
		x.Equal(reader.GetId(), row(t).GetRole().GetId())
	})

	t.Run("team-membership promote, then demote", func(t *testing.T) {
		x := require.New(t)
		out, err := cliRun(t, &b.Hers, "team-membership", "promote", fmt.Sprintf(`{"id":%q}`, id(place.GetId())))
		x.NoError(err, out)
		x.NotNil(row(t).GetDateAppointed())

		out, err = cliRun(t, &b.Hers, "team-membership", "demote", fmt.Sprintf(`{"id":%q}`, id(place.GetId())))
		x.NoError(err, out)
		x.Nil(row(t).GetDateAppointed())
		x.Equal(reader.GetId(), row(t).GetRole().GetId(), "standing down took the role")
	})

	t.Run("site rename", func(t *testing.T) {
		x := require.New(t)
		out, err := cliRun(t, &b.Hers, "site", "rename", id(site.GetId()),
			fmt.Sprintf(`{"date_updated":%q,"name":"Seoul Office"}`, site.GetDateUpdated().AsTime().Format(time.RFC3339Nano)))
		x.NoError(err, out)

		v, err := b.Server.Ungated.Site().Get(ctx, app.SiteGetRequest_builder{Ref: app.SiteRef_builder{Id: site.GetId()}.Build()}.Build())
		x.NoError(err)
		x.Equal("Seoul Office", v.GetName())
		x.Equal("seoul", v.GetAlias())
	})
}
