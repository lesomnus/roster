package cmd_test

import (
	"fmt"
	"strings"
	"testing"

	entsql "github.com/protobuf-orm/ent/dialect/sql"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"

	entholder "github.com/lesomnus/roster/internal/ent/holder"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
)

// zoneRefusedAt is an InvalidArgument whose one violation is at `field`.
func zoneRefusedAt(t *testing.T, err error, field string) {
	t.Helper()
	require.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
	vs := pderr.Violations(err)
	require.Len(t, vs, 1, "%v", err)
	require.Equal(t, field, vs[0].Field, "%v", err)
}

// zoneLinksSaid is a profile with a name, a time zone, an account and a link,
// what the person wrote of themselves.
func zoneLinksSaid() *app.Profile {
	return app.Profile_builder{
		DisplayName: "Erin Park",
		TimeZone:    "Asia/Seoul",
		Accounts: []*app.ProfileAccount{
			app.ProfileAccount_builder{Service: "GitHub", Handle: "erinpark", Url: "https://github.com/erinpark"}.Build(),
		},
		Links: []*app.ProfileLink{
			app.ProfileLink_builder{Name: "Blog", Url: "https://erin.example/blog"}.Build(),
		},
	}.Build()
}

// TestAProfilesTimeZoneAccountsAndLinksAreHeldToTheirForm: what a person says
// of where they are and where else they are is written by them, on their own
// row, up to its form, and refused past it naming the place.
//
// A time zone is a name the time zone database knows, or nothing; `Local` is
// where the server runs and is refused. An account names its service and a
// handle, an address or both, and is listed once. A link has a name and an
// address. Every address is held to what a picture's is, since a page draws
// each as a link: https, a host, nobody's password in it, at most 512 bytes
// (core.MaxElsewhere, where a picture's is 2,048). Five of each.
func TestAProfilesTimeZoneAccountsAndLinksAreHeldToTheirForm(t *testing.T) {
	b, ctx := build(t)
	erin := b.holder(t, ctx, b.Contoso, "erin")
	ref := app.HolderRef_builder{Id: erin.Bytes()}.Build()
	holders := app.NewHolderServiceClient(served(t, b.Server))
	asErin := asOverTheWire(ctx, erin)

	update := func(t *testing.T, change func(p *app.Profile)) error {
		t.Helper()
		got, err := holders.Get(asErin, app.HolderGetRequest_builder{Ref: ref}.Build())
		require.NoError(t, err)
		p := zoneLinksSaid()
		change(p)
		_, err = holders.Update(asErin, app.HolderUpdateRequest_builder{
			Ref: ref, DateUpdated: got.GetDateUpdated(), Profile: p,
		}.Build())

		return err
	}
	account := func(service, handle, url string) *app.ProfileAccount {
		return app.ProfileAccount_builder{Service: service, Handle: handle, Url: url}.Build()
	}
	link := func(name, url string) *app.ProfileLink {
		return app.ProfileLink_builder{Name: name, Url: url}.Build()
	}
	links := func(n int) []*app.ProfileLink {
		vs := make([]*app.ProfileLink, n)
		for i := range vs {
			vs[i] = link(fmt.Sprintf("page %d", i), fmt.Sprintf("https://erin.example/%d", i))
		}

		return vs
	}
	accounts := func(n int) []*app.ProfileAccount {
		vs := make([]*app.ProfileAccount, n)
		for i := range vs {
			vs[i] = account("GitHub", fmt.Sprintf("erin-%d", i), "")
		}

		return vs
	}

	t.Run("they write their own", func(t *testing.T) {
		x := require.New(t)
		x.NoError(update(t, func(*app.Profile) {}))

		got := b.profileOf(t, ctx, erin).GetProfile()
		x.True(proto.Equal(zoneLinksSaid(), got), "%v", got)
	})

	t.Run("time_zone", func(t *testing.T) {
		for _, v := range []string{"", "UTC", "Asia/Seoul", "America/Argentina/Buenos_Aires", "Etc/GMT+9"} {
			require.NoError(t, update(t, func(p *app.Profile) { p.SetTimeZone(v) }), v)
		}
		for _, v := range []string{"Local", "Asia/Nowhere", "asia/seoul", "KST", "+09:00", "../etc/passwd", strings.Repeat("x", 3<<20)} {
			zoneRefusedAt(t, update(t, func(p *app.Profile) { p.SetTimeZone(v) }), "profile.time_zone")
		}
	})

	t.Run("accounts", func(t *testing.T) {
		for name, vs := range map[string][]*app.ProfileAccount{
			"a handle":                  {account("GitHub", "erinpark", "")},
			"an address":                {account("Mastodon", "", "https://social.example/@erin")},
			"one service, two handles":  {account("GitHub", "erin", ""), account("GitHub", "erinpark", "")},
			"at their bounds":           {account(strings.Repeat(wide, core.MaxService), strings.Repeat(wide, core.MaxHandle), "https://x.example/"+strings.Repeat("x", core.MaxElsewhere-len("https://x.example/")))},
			"as many as a profile list": accounts(core.MaxAccounts),
		} {
			require.NoError(t, update(t, func(p *app.Profile) { p.SetAccounts(vs) }), name)
		}

		for _, tc := range []struct {
			field string
			vs    []*app.ProfileAccount
		}{
			{"profile.accounts", accounts(core.MaxAccounts + 1)},
			{"profile.accounts[1].service", []*app.ProfileAccount{account("GitHub", "erin", ""), account("", "erin", "")}},
			{"profile.accounts[0].service", []*app.ProfileAccount{account(strings.Repeat(wide, core.MaxService+1), "erin", "")}},
			{"profile.accounts[0].handle", []*app.ProfileAccount{account("GitHub", strings.Repeat(wide, core.MaxHandle+1), "")}},
			{"profile.accounts[0]", []*app.ProfileAccount{account("GitHub", "", "")}},
			{"profile.accounts[2]", []*app.ProfileAccount{account("GitHub", "erin", ""), account("GitLab", "erin", ""), account("GitHub", "erin", "")}},
			{"profile.accounts[0].url", []*app.ProfileAccount{account("GitHub", "erin", "http://github.com/erin")}},
			{"profile.accounts[0].url", []*app.ProfileAccount{account("GitHub", "erin", "https://x.example/"+strings.Repeat("x", core.MaxElsewhere-len("https://x.example/")+1))}},
		} {
			zoneRefusedAt(t, update(t, func(p *app.Profile) { p.SetAccounts(tc.vs) }), tc.field)
		}
	})

	t.Run("links", func(t *testing.T) {
		require.NoError(t, update(t, func(p *app.Profile) { p.SetLinks(links(core.MaxLinks)) }))
		require.NoError(t, update(t, func(p *app.Profile) {
			p.SetLinks([]*app.ProfileLink{link(strings.Repeat(wide, core.MaxLinkName), "https://erin.example/")})
		}))
		require.NoError(t, update(t, func(p *app.Profile) { p.SetLinks(nil) }))

		bad := func(i int, v *app.ProfileLink) []*app.ProfileLink {
			vs := links(i + 1)
			vs[i] = v

			return vs
		}
		for _, tc := range []struct {
			field string
			vs    []*app.ProfileLink
		}{
			{"profile.links", links(core.MaxLinks + 1)},
			{"profile.links[1].name", bad(1, link("", "https://erin.example/"))},
			{"profile.links[0].name", bad(0, link(strings.Repeat(wide, core.MaxLinkName+1), "https://erin.example/"))},
			{"profile.links[2].url", bad(2, link("Blog", ""))},
			{"profile.links[2].url", bad(2, link("Blog", "javascript:alert(1)"))},
			{"profile.links[2].url", bad(2, link("Blog", "http://erin.example/"))},
			{"profile.links[2].url", bad(2, link("Blog", "https://erin:secret@erin.example/"))},
			{"profile.links[2].url", bad(2, link("Blog", "https:///blog"))},
			{"profile.links[2].url", bad(2, link("Blog", "https://erin.example/"+strings.Repeat("x", core.MaxElsewhere-len("https://erin.example/")+1)))},
		} {
			zoneRefusedAt(t, update(t, func(p *app.Profile) { p.SetLinks(tc.vs) }), tc.field)
		}
	})

	t.Run("and the row is what was last written", func(t *testing.T) {
		got := b.profileOf(t, ctx, erin).GetProfile()
		require.Equal(t, "Asia/Seoul", got.GetTimeZone())
		require.Empty(t, got.GetLinks())
	})
}

// TestAProfileStoredBeforeTheTimeZoneAndLinksReadsAndSavesWithoutThem: a
// profile as an earlier build stored it -- the JSON with none of the three
// members -- reads with them unset, and a save that changes its name writes
// it; and a save that changes the name of one that has them keeps them.
//
// Nothing migrates for them: they are members added to one JSON value.
func TestAProfileStoredBeforeTheTimeZoneAndLinksReadsAndSavesWithoutThem(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	erin := b.holder(t, ctx, b.Contoso, "erin")
	ref := app.HolderRef_builder{Id: erin.Bytes()}.Build()

	q, args := entsql.Dialect(b.Dialect).
		Update(entholder.Table).
		Set(entholder.FieldProfile, `{"displayName":"Erin Park","department":"Payroll","locale":"ko-KR"}`).
		Where(entsql.EQ(entholder.FieldId, erin.Uuid())).
		Query()
	res, err := b.Db.ExecContext(ctx, q, args...)
	x.NoError(err, "%s", q)
	n, err := res.RowsAffected()
	x.NoError(err)
	x.Equal(int64(1), n)

	got := b.profileOf(t, ctx, erin)
	x.Equal("Erin Park", got.GetProfile().GetDisplayName())
	x.Empty(got.GetProfile().GetTimeZone())
	x.Empty(got.GetProfile().GetAccounts())
	x.Empty(got.GetProfile().GetLinks())

	// The person, saving it back with a new name, as a page does.
	asErin := b.asNobody(ctx, erin, b.Contoso)
	saved := func(change func(p *app.Profile)) *app.Profile {
		t.Helper()
		v := b.profileOf(t, ctx, erin)
		p := proto.Clone(v.GetProfile()).(*app.Profile)
		change(p)
		_, err := b.Walled.Holder().Update(asErin, app.HolderUpdateRequest_builder{
			Ref: ref, DateUpdated: v.GetDateUpdated(), Profile: p,
		}.Build())
		x.NoError(err)

		return b.profileOf(t, ctx, erin).GetProfile()
	}

	p := saved(func(p *app.Profile) { p.SetDisplayName("Erin K. Park") })
	x.Equal("Erin K. Park", p.GetDisplayName())
	x.Equal("Payroll", p.GetDepartment())
	x.Empty(p.GetTimeZone())

	said := zoneLinksSaid()
	p = saved(func(p *app.Profile) {
		p.SetTimeZone(said.GetTimeZone())
		p.SetAccounts(said.GetAccounts())
		p.SetLinks(said.GetLinks())
	})
	x.Equal("Asia/Seoul", p.GetTimeZone())

	p = saved(func(p *app.Profile) { p.SetDisplayName("Erin") })
	x.Equal("Erin", p.GetDisplayName())
	x.Equal("Asia/Seoul", p.GetTimeZone())
	x.True(proto.Equal(said.GetAccounts()[0], p.GetAccounts()[0]), "%v", p.GetAccounts())
	x.True(proto.Equal(said.GetLinks()[0], p.GetLinks()[0]), "%v", p.GetLinks())
}

// TestTheTimeZoneAccountsAndLinksAreNotWhatTheOrganisationSays: a person
// changes their own three on their own row, carrying what their organisation
// says of them as it is stored; and a change of one of those is still refused
// with them.
func TestTheTimeZoneAccountsAndLinksAreNotWhatTheOrganisationSays(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	erin := b.holder(t, ctx, b.Contoso, "erin")
	b.organisationSays(t, ctx, erin, organisationSaid.Build())
	asErin := b.asNobody(ctx, erin, b.Contoso)
	holders := b.Walled.Holder()

	for _, f := range core.Organisational {
		x.NotContains([]string{"time_zone", "accounts", "links"}, f.Field)
	}

	said := zoneLinksSaid()
	change := func(who pdid.Id, also func(p *app.Profile)) error {
		v := b.profileOf(t, ctx, who)
		p := proto.Clone(v.GetProfile()).(*app.Profile)
		p.SetTimeZone("Europe/Lisbon")
		p.SetAccounts(said.GetAccounts())
		p.SetLinks(said.GetLinks())
		also(p)
		_, err := holders.Update(asErin, app.HolderUpdateRequest_builder{
			Ref: app.HolderRef_builder{Id: who.Bytes()}.Build(), DateUpdated: v.GetDateUpdated(), Profile: p,
		}.Build())

		return err
	}

	x.NoError(change(erin, func(*app.Profile) {}))
	got := b.profileOf(t, ctx, erin).GetProfile()
	x.Equal("Europe/Lisbon", got.GetTimeZone())
	x.Len(got.GetAccounts(), 1)
	x.Len(got.GetLinks(), 1)
	x.Equal("Payroll", got.GetDepartment())

	err := change(erin, func(p *app.Profile) {
		p.SetTimeZone("Asia/Seoul")
		p.SetDepartment("Treasury")
	})
	refusedAsTheOrganisations(t, err, "profile.department")
	got = b.profileOf(t, ctx, erin).GetProfile()
	x.Equal("Europe/Lisbon", got.GetTimeZone())
	x.Equal("Payroll", got.GetDepartment())
}
