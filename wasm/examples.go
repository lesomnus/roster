//go:build js && wasm

package main

import (
	"context"
	"crypto/rand"
	"embed"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/session"
	"github.com/lesomnus/roster/server/vouch"
)

//go:embed banners/*.svg
var sampleBanners embed.FS

func seedBanner(ctx context.Context, s *cmd.Server, holder *app.Holder, ref *app.HolderRef) error {
	var name string
	switch holder.GetAlias() {
	case "erin", "noah", "loft":
		name = "dawn"
	case "mira", "owen", "relay":
		name = "dusk"
	case "nora", "jules", "atlas":
		name = "tide"
	default:
		return nil
	}
	image, err := sampleBanners.ReadFile("banners/" + name + ".svg")
	if err != nil {
		return err
	}
	_, err = s.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{
		Ref: ref, DateUpdated: holder.GetDateUpdated(), Image: image,
	}.Build())
	if err != nil {
		return fmt.Errorf("seed banner for %s: %w", holder.GetAlias(), err)
	}
	return nil
}

func seedExamples(ctx context.Context, s *cmd.Server, v cmd.Seeded) error {
	now := time.Now().UTC()
	daysAgo := func(days int) *timestamppb.Timestamp {
		return timestamppb.New(now.AddDate(0, 0, -days))
	}
	tenant := app.TenantRef_builder{Id: v.Tenant.Bytes()}.Build()
	admin := app.HolderRef_builder{Id: v.Holder.Bytes()}.Build()
	operator, err := s.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: admin}.Build())
	if err != nil {
		return fmt.Errorf("read sandbox admin profile: %w", err)
	}
	profile := operator.GetProfile()
	if profile == nil {
		profile = app.Profile_builder{}.Build()
	}
	profile.SetAccounts([]*app.ProfileAccount{
		app.ProfileAccount_builder{Service: "GitHub", Handle: "contoso-admin", Url: "https://code.contoso.example/contoso-admin"}.Build(),
	})
	profile.SetLinks([]*app.ProfileLink{
		app.ProfileLink_builder{Name: "Admin handbook", Url: "https://ops.contoso.example/admin"}.Build(),
	})
	if _, err := s.Ungated.Holder().Update(ctx, app.HolderUpdateRequest_builder{
		Ref: admin, DateUpdated: operator.GetDateUpdated(), Profile: profile,
	}.Build()); err != nil {
		return fmt.Errorf("seed sandbox admin profile: %w", err)
	}
	holders := make(map[string]*app.HolderRef)
	for _, row := range []app.HolderAddRequest_builder{
		{
			Alias: "erin", Name: "Erin Cho", DateCreated: daysAgo(90),
			Profile: app.Profile_builder{
				DisplayName: "Erin Cho", Department: "Operations",
				Title: "Operations coordinator", EmployeeNo: "OPS-024", Locale: "ko-KR",
				TimeZone: "Asia/Seoul",
				Accounts: []*app.ProfileAccount{
					app.ProfileAccount_builder{Service: "GitHub", Handle: "erincho", Url: "https://github.com/erincho"}.Build(),
					app.ProfileAccount_builder{Service: "Mastodon", Handle: "@erin@social.example", Url: "https://social.example/@erin"}.Build(),
					app.ProfileAccount_builder{Service: "Matrix", Handle: "@erin:chat.example"}.Build(),
					app.ProfileAccount_builder{Service: "Forum", Url: "https://community.contoso.example/members/erin"}.Build(),
				},
				Links: []*app.ProfileLink{
					app.ProfileLink_builder{Name: "Shift handbook", Url: "https://ops.contoso.example/handbook"}.Build(),
					app.ProfileLink_builder{Name: "Runbook", Url: "https://ops.contoso.example/runbook"}.Build(),
					app.ProfileLink_builder{Name: "On-call schedule", Url: "https://ops.contoso.example/on-call"}.Build(),
					app.ProfileLink_builder{Name: "Operations notes", Url: "https://ops.contoso.example/notes"}.Build(),
				},
			}.Build(),
		},
		{
			Alias: "mira", Name: "Mira Patel", DateCreated: daysAgo(65),
			Profile: app.Profile_builder{
				DisplayName: "Mira Patel", Department: "Engineering",
				Title: "Platform engineer", EmployeeNo: "ENG-018", Locale: "en-GB",
				Accounts: []*app.ProfileAccount{
					app.ProfileAccount_builder{Service: "GitLab", Handle: "mira", Url: "https://code.contoso.example/mira"}.Build(),
				},
				Links: []*app.ProfileLink{
					app.ProfileLink_builder{Name: "Platform runbook", Url: "https://engineering.contoso.example/runbook"}.Build(),
				},
			}.Build(),
		},
		{
			Alias: "nora", Name: "Nora Park", DateCreated: daysAgo(48),
			Profile: app.Profile_builder{DisplayName: "Nora Park", Department: "Support"}.Build(),
		},
		{
			Alias: "owen", Name: "Owen Reed", DateCreated: daysAgo(200),
			DateDisabled: daysAgo(3), DateInvalidated: daysAgo(3),
			Profile: app.Profile_builder{DisplayName: "Owen Reed", Department: "Finance"}.Build(),
		},
		{Alias: "inventory-bot", Name: "Inventory bot", DateCreated: daysAgo(120)},
		{
			Alias: "jules", Name: "Jules Laurent", DateCreated: daysAgo(16),
			DirectorySubject: proto.String("e2a16009-99af-4d96-8c64-6a270a4ae370"),
			DirectoryAddress: proto.String("jules.laurent@contoso.example"),
			DirectoryName:    proto.String("Jules Laurent"),
			Profile: app.Profile_builder{
				DisplayName: "Jules Laurent", Department: "Design", Locale: "fr-FR",
				Accounts: []*app.ProfileAccount{
					app.ProfileAccount_builder{Service: "Mastodon", Handle: "@jules@design.example"}.Build(),
				},
				Links: []*app.ProfileLink{
					app.ProfileLink_builder{Name: "Portfolio", Url: "https://jules.example/portfolio"}.Build(),
					app.ProfileLink_builder{Name: "Design notes", Url: "https://design.contoso.example/notes"}.Build(),
				},
			}.Build(),
		},
		{
			Alias: "noah", Name: "Noah Kim", DateCreated: daysAgo(1),
			Profile: app.Profile_builder{
				Accounts: []*app.ProfileAccount{
					app.ProfileAccount_builder{Service: "Forum", Url: "https://community.contoso.example/members/noah"}.Build(),
				},
				Links: []*app.ProfileLink{
					app.ProfileLink_builder{Name: "Projects", Url: "https://noah.example/projects"}.Build(),
				},
			}.Build(),
		},
	} {
		row.Tenant = tenant
		if row.Profile != nil {
			row.Profile.SetPicture("https://portraits.contoso.example/" + row.Alias + ".svg")
		}
		holder, err := s.Ungated.Holder().Add(ctx, row.Build())
		if err != nil {
			return fmt.Errorf("seed example holder %q: %w", row.Alias, err)
		}
		holders[row.Alias] = app.HolderRef_builder{Id: holder.GetId()}.Build()
		if err := seedBanner(ctx, s, holder, holders[row.Alias]); err != nil {
			return err
		}
	}

	for _, row := range []app.EmailAddRequest_builder{
		{Holder: admin, Address: "admin@contoso.example", DateVerified: daysAgo(7)},
		{Holder: admin, Address: "ops@contoso.example"},
		{Holder: holders["erin"], Address: "erin@contoso.example", DateVerified: daysAgo(65)},
		{Holder: holders["erin"], Address: "erin.backup@contoso.example"},
		{Holder: holders["erin"], Address: "erin.cho@ops.contoso.example", DateVerified: daysAgo(12)},
		{Holder: holders["mira"], Address: "mira@contoso.example", DateVerified: daysAgo(60)},
		{Holder: holders["nora"], Address: "nora@contoso.example", DateVerified: daysAgo(40)},
		{Holder: holders["owen"], Address: "owen@contoso.example", DateVerified: daysAgo(150)},
		{Holder: holders["jules"], Address: "jules@contoso.example"},
	} {
		if _, err := s.Ungated.Email().Add(ctx, row.Build()); err != nil {
			return fmt.Errorf("seed example address %q: %w", row.Address, err)
		}
	}

	// Seed both DNS proof states for the Hosts cards.
	for _, row := range []app.HostAddRequest_builder{
		{Name: "login.contoso.example", Desc: "Employee sign-in", DateCreated: daysAgo(3), DateProved: daysAgo(3)},
		{Name: "ops.seoul.contoso.example", Desc: "Seoul operations", DateCreated: daysAgo(8), DateProved: daysAgo(8)},
		{Name: "preview.contoso.example", Desc: "Preview environment", DateCreated: daysAgo(10)},
		{Name: "docs.contoso.example", Desc: "Staff documentation", DateCreated: daysAgo(20), DateProved: daysAgo(20)},
		{Name: "partners.contoso.example", Desc: "Partner workspace", DateCreated: daysAgo(35)},
	} {
		row.Tenant = tenant
		if _, err := s.Ungated.Host().Add(ctx, row.Build()); err != nil {
			return fmt.Errorf("seed example host %q: %w", row.Name, err)
		}
	}

	// Keep example connections in step with the linked identities below. The
	// client IDs and secret references are for display in the sandbox.
	for _, row := range []app.ConnectionAddRequest_builder{
		{
			Name: "entra", Desc: "Contoso staff directory",
			Issuer:   "https://login.microsoftonline.com/11111111-1111-4111-8111-111111111111/v2.0",
			ClientId: "contoso-sandbox-entra", Scopes: []string{"profile", "email"},
			SecretRef: "env:SANDBOX_ENTRA_SECRET", SubjectClaim: "oid", DateCreated: daysAgo(180),
		},
		{
			Name: "github", Desc: "Engineering sign-in",
			Issuer: "https://github.com", ClientId: "contoso-sandbox-github", Scopes: []string{"read:user"},
			SecretRef: "env:SANDBOX_GITHUB_SECRET", DateCreated: daysAgo(75),
		},
		{
			Name: "google", Desc: "Contractor sign-in",
			Issuer: "https://accounts.google.com", ClientId: "contoso-sandbox-google", Scopes: []string{"email"},
			SecretRef: "env:SANDBOX_GOOGLE_SECRET", DateCreated: daysAgo(30),
		},
		{
			Name: "partner-sso", Desc: "Partner directory",
			Issuer: "https://northwind.example", ClientId: "contoso-sandbox-partners", Scopes: []string{"email"},
			DateCreated: daysAgo(12),
		},
	} {
		row.Tenant = tenant
		if _, err := s.Ungated.Connection().Add(ctx, row.Build()); err != nil {
			return fmt.Errorf("seed example connection %q: %w", row.Name, err)
		}
	}

	for _, row := range []app.MailDomainAddRequest_builder{
		{Name: "contoso.example", Provider: "entra", Desc: "Staff email addresses", DateCreated: daysAgo(150)},
		{Name: "contractors.contoso.example", Provider: "google", Desc: "Contractor email addresses", DateCreated: daysAgo(25)},
		{Name: "partners.example", Desc: "Partner addresses without a provider route", DateCreated: daysAgo(14)},
	} {
		row.Tenant = tenant
		if _, err := s.Ungated.MailDomain().Add(ctx, row.Build()); err != nil {
			return fmt.Errorf("seed example mail domain %q: %w", row.Name, err)
		}
	}

	for _, row := range []app.IdentityAddRequest_builder{
		{Holder: holders["mira"], Provider: "github", Subject: "84319027", DateCreated: daysAgo(60)},
		{Holder: holders["mira"], Provider: "entra", Subject: "3714cc62-23a5-4ad9-8b4f-365821436893", DateCreated: daysAgo(38)},
		{Holder: holders["owen"], Provider: "entra", Subject: "11b7cac5-b060-4649-b46a-fc3aed74e98d", DateCreated: daysAgo(150)},
	} {
		if _, err := s.Ungated.Identity().Add(ctx, row.Build()); err != nil {
			return fmt.Errorf("seed example %s identity: %w", row.Provider, err)
		}
	}

	seoul, err := s.Ungated.Site().Add(ctx, app.SiteAddRequest_builder{
		Tenant: tenant,
		Alias:  "seoul",
		Name:   "Seoul Office",
	}.Build())
	if err != nil {
		return fmt.Errorf("seed example site: %w", err)
	}
	seoulRef := app.SiteRef_builder{Id: seoul.GetId()}.Build()
	if err := seedExampleTeams(ctx, s.Ungated, tenant, seoulRef, holders); err != nil {
		return err
	}

	if err := seedExampleCredentials(ctx, s, holders["erin"], holders["nora"], now); err != nil {
		return err
	}
	if err := seedExampleKeys(ctx, s.Ungated, tenant, admin, holders, now); err != nil {
		return err
	}
	holders["admin"] = admin
	if err := seedExamplePeople(ctx, s, v.Tenant.String(), holders, now); err != nil {
		return err
	}
	return seedExampleApps(ctx, s, tenant, admin, holders)
}

func seedExamplePeople(ctx context.Context, s *cmd.Server, tenant string, people map[string]*app.HolderRef, now time.Time) error {
	for _, row := range []struct{ person, kind, number string }{
		{"admin", "work", "+1 202 555 0100"},
		{"erin", "work", "+1 202 555 0142"},
		{"erin", "mobile", "+1 202 555 0143"},
		{"erin", "home", "+1 202 555 0144"},
		{"erin", "fax", "+1 202 555 0100"},
		{"mira", "mobile", "+1 202 555 0185"},
		{"mira", "work", "+1 202 555 0100 ext. 18"},
		{"nora", "work", "+1 202 555 0130"},
		{"jules", "mobile", "+1 202 555 0159"},
		{"noah", "work", "Extension 241"},
	} {
		if _, err := s.Ungated.Phone().Add(ctx, app.PhoneAddRequest_builder{
			Holder: people[row.person], Kind: row.kind, Number: row.number,
		}.Build()); err != nil {
			return fmt.Errorf("seed %s phone for %s: %w", row.kind, row.person, err)
		}
	}
	for _, row := range []struct{ from, to, relationship string }{
		{"erin", "mira", "reports to"},
		{"nora", "erin", "reports to"},
		{"jules", "erin", "works with"},
		{"erin", "noah", "mentors"},
		{"erin", "admin", "escalates to"},
		{"mira", "admin", "reports to"},
		{"nora", "jules", "works with"},
	} {
		if _, err := s.Ungated.Relation().Add(ctx, app.RelationAddRequest_builder{
			Holder: people[row.from], Other: people[row.to], Labels: map[string]string{"relationship": row.relationship},
		}.Build()); err != nil {
			return fmt.Errorf("seed relation from %s to %s: %w", row.from, row.to, err)
		}
	}
	for _, row := range []struct{ person, code, pin string }{
		{"erin", "EXAMPLE-024", "584293"},
		{"mira", "EXAMPLE-018", "812745"},
		{"admin", "EXAMPLE-001", "395286"},
	} {
		badge, err := s.Ungated.Badge().Enrol(ctx, app.BadgeEnrolRequest_builder{
			Holder: people[row.person], Code: row.code, Pin: row.pin,
		}.Build())
		if err != nil {
			return fmt.Errorf("seed badge for %s: %w", row.person, err)
		}
		if row.person == "mira" {
			if _, err := s.Ungated.Badge().Patch(ctx, app.BadgePatchRequest_builder{
				Ref: app.BadgeRef_builder{Id: badge.GetId()}.Build(), DateUpdated: badge.GetDateUpdated(),
				Failures: proto.Int32(core.BadgeFailures), DateLocked: timestamppb.Now(),
			}.Build()); err != nil {
				return fmt.Errorf("seed locked badge: %w", err)
			}
		}
	}

	store := session.New(s.Ent, audit.Contents{})
	for _, row := range []struct {
		person             string
		age, idle, expires time.Duration
	}{
		{"admin", 20 * time.Minute, time.Hour, 8 * time.Hour},
		{"erin", 0, time.Hour, 8 * time.Hour},
		{"erin", 45 * time.Minute, 15 * time.Minute, 2 * time.Hour},
		{"erin", 6 * time.Hour, 0, 48 * time.Hour},
		{"mira", 2 * time.Hour, 30 * time.Minute, 6 * time.Hour},
		{"mira", 5 * time.Minute, 2 * time.Hour, 24 * time.Hour},
		{"nora", 12 * time.Minute, 45 * time.Minute, 4 * time.Hour},
	} {
		who, err := pdid.From(people[row.person].GetId())
		if err != nil {
			return err
		}
		// Discard the cookie. Only the session clocks are used by the examples.
		v := authsession.Session{Id: who.String(), TenantId: tenant, Key: rand.Text(),
			DateAuthenticated: now.Add(-row.age), Expires: now.Add(row.expires)}
		if row.idle > 0 {
			v.Idle = now.Add(row.idle)
		}
		if err := store.Put(ctx, v); err != nil {
			return fmt.Errorf("seed session for %s: %w", row.person, err)
		}
	}
	return nil
}

func seedExampleTeams(ctx context.Context, s app.Server, tenant *app.TenantRef, site *app.SiteRef, holders map[string]*app.HolderRef) error {
	for _, alias := range []string{"erin", "mira", "nora", "jules"} {
		if _, err := s.SiteMembership().Add(ctx, app.SiteMembershipAddRequest_builder{
			Holder: holders[alias], Site: site,
		}.Build()); err != nil {
			return fmt.Errorf("seed site membership for %s: %w", alias, err)
		}
	}

	roles := make(map[string]*app.RoleRef)
	for _, row := range []app.RoleAddRequest_builder{
		{
			Alias: "seoul-reader", Name: "Site reader",
			Methods: []string{app.HolderService_Get_FullMethodName, app.HolderService_Portrait_FullMethodName, app.HolderService_Banner_FullMethodName, app.HolderService_List_FullMethodName},
		},
		{
			Alias: "seoul-operator", Name: "Site operator",
			Methods: []string{
				app.HolderService_Get_FullMethodName, app.HolderService_Portrait_FullMethodName, app.HolderService_Banner_FullMethodName, app.HolderService_List_FullMethodName, app.HolderService_Update_FullMethodName,
				app.TeamMembershipService_Add_FullMethodName, app.TeamMembershipService_ChangeRole_FullMethodName, app.TeamMembershipService_Erase_FullMethodName,
			},
		},
	} {
		row.Tenant, row.Site = tenant, site
		role, err := s.Role().Add(ctx, row.Build())
		if err != nil {
			return fmt.Errorf("seed team role %s: %w", row.Alias, err)
		}
		roles[row.Alias] = app.RoleRef_builder{Id: role.GetId()}.Build()
	}
	readers, err := s.Group().Add(ctx, app.GroupAddRequest_builder{
		Tenant: tenant, Site: site, Alias: "seoul-readers", Name: "Seoul readers",
	}.Build())
	if err != nil {
		return fmt.Errorf("seed Seoul readers group: %w", err)
	}
	for _, row := range []app.BindingAddRequest_builder{
		{Role: roles["seoul-reader"], Group: app.GroupRef_builder{Id: readers.GetId()}.Build()},
		{Role: roles["seoul-reader"], Holder: holders["mira"]},
		{Role: roles["seoul-reader"], Holder: holders["nora"]},
		{Role: roles["seoul-reader"], Holder: holders["jules"]},
		{Role: roles["seoul-operator"], Holder: holders["erin"]},
	} {
		row.Site = site
		if _, err := s.Binding().Add(ctx, row.Build()); err != nil {
			return fmt.Errorf("seed Seoul role binding: %w", err)
		}
	}

	// A member may manage their team as well, which is not their role: mira
	// keeps hers and is appointed besides (`TeamMembership.date_appointed`).
	type member struct {
		holder, role string
		manager      bool
	}
	for _, example := range []struct {
		alias, name string
		members     []member
	}{
		{alias: "operations", name: "Seoul Operations", members: []member{
			{holder: "erin", role: "seoul-operator"}, {holder: "mira", role: "seoul-reader", manager: true}, {holder: "jules"},
		}},
		{alias: "support", name: "Seoul Support", members: []member{
			{holder: "nora", role: "seoul-reader"}, {holder: "erin"},
		}},
	} {
		team, err := s.Team().Add(ctx, app.TeamAddRequest_builder{
			Tenant: tenant, Site: site, Alias: example.alias, Name: example.name,
		}.Build())
		if err != nil {
			return fmt.Errorf("seed team %s: %w", example.alias, err)
		}
		teamRef := app.TeamRef_builder{Id: team.GetId()}.Build()
		for _, m := range example.members {
			place, err := s.TeamMembership().Add(ctx, app.TeamMembershipAddRequest_builder{
				Team: teamRef, Holder: holders[m.holder], Role: roles[m.role],
			}.Build())
			if err != nil {
				return fmt.Errorf("add %s to team %s: %w", m.holder, example.alias, err)
			}
			if !m.manager {
				continue
			}
			if _, err := s.TeamMembership().Promote(ctx, app.TeamMembershipRef_builder{Id: place.GetId()}.Build()); err != nil {
				return fmt.Errorf("appoint %s a manager of team %s: %w", m.holder, example.alias, err)
			}
		}
	}
	return nil
}

type exampleGroup struct {
	alias, name string
	members     []string
	manager     string
}

type exampleRole struct {
	alias, name string
	methods     []string
	group       string
	holders     []string
}

func seedExampleApps(ctx context.Context, s *cmd.Server, at *app.TenantRef, admin *app.HolderRef, people map[string]*app.HolderRef) error {
	manager, err := s.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
		Tenant: at,
		Alias:  "example-group-manager",
		Name:   "Group manager",
		Methods: []string{
			app.GroupMembershipService_Add_FullMethodName,
			app.GroupMembershipService_Erase_FullMethodName,
		},
	}.Build())
	if err != nil {
		return fmt.Errorf("seed example group manager role: %w", err)
	}
	managerRef := app.RoleRef_builder{Id: manager.GetId()}.Build()
	appAdmin, err := s.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
		Tenant: at, Alias: core.AppAdministrator, Methods: core.ForAnApp,
	}.Build())
	if err != nil {
		return fmt.Errorf("seed example app administrator role: %w", err)
	}
	appAdminRef := app.RoleRef_builder{Id: appAdmin.GetId()}.Build()
	for _, example := range []struct {
		alias, name, service string
		operatorAdmin        bool
		groups               []exampleGroup
		roles                []exampleRole
	}{
		{
			alias: "loft", name: "Loft", service: "/loft.BookingService", operatorAdmin: true,
			groups: []exampleGroup{{alias: "loft-operations", name: "Operations", members: []string{"erin", "mira"}, manager: "erin"}},
			roles: []exampleRole{
				{alias: "loft-viewer", name: "Booking viewer", methods: []string{"Get", "List"}, group: "loft-operations", holders: []string{"nora", "jules"}},
				{alias: "loft-editor", name: "Booking editor", methods: []string{"Cancel"}, holders: []string{"erin"}},
			},
		},
		{
			alias: "atlas", name: "Atlas", service: "/atlas.InventoryService",
			groups: []exampleGroup{
				{alias: "atlas-warehouse", name: "Warehouse", members: []string{"erin", "owen"}},
				{alias: "atlas-pilots", name: "Pilots", members: []string{"jules"}},
			},
			roles: []exampleRole{
				{alias: "atlas-viewer", name: "Inventory viewer", methods: []string{"Get", "List"}, group: "atlas-warehouse", holders: []string{"mira", "noah"}},
				{alias: "atlas-editor", name: "Inventory editor", methods: []string{"Adjust"}, holders: []string{"mira"}},
			},
		},
		{
			alias: "relay", name: "Relay", service: "/relay.DeliveryService",
			groups: []exampleGroup{{alias: "relay-support", name: "Support", members: []string{"nora", "jules"}}},
			roles:  []exampleRole{{alias: "relay-operator", name: "Delivery operator", methods: []string{"List", "Retry"}, group: "relay-support"}},
		},
	} {
		holder, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
			Tenant: at, Alias: example.alias, Name: example.name,
			Labels:  map[string]string{app.LabelApp: example.alias},
			Profile: app.Profile_builder{Picture: "https://portraits.contoso.example/" + example.alias + ".svg"}.Build(),
		}.Build())
		if err != nil {
			return fmt.Errorf("seed %s app holder: %w", example.name, err)
		}
		appRef := app.HolderRef_builder{Id: holder.GetId()}.Build()
		if err := seedBanner(ctx, s, holder, appRef); err != nil {
			return err
		}
		admins := []*app.HolderRef{appRef}
		if example.operatorAdmin {
			admins = append(admins, admin)
		}
		if err := seedExampleAppAccess(ctx, s, at, appRef, appAdminRef, example.alias, example.service, admins); err != nil {
			return fmt.Errorf("seed access for %s example app: %w", example.name, err)
		}

		if err := seedExampleAppHistory(ctx, s.Ungated, at, people, example.alias, holder.GetId()); err != nil {
			return err
		}
		groups := make(map[string]*app.GroupRef, len(example.groups))
		for _, row := range example.groups {
			group, err := s.Ungated.Group().Add(ctx, app.GroupAddRequest_builder{
				Tenant: at, App: appRef, Alias: row.alias, Name: row.name,
			}.Build())
			if err != nil {
				return fmt.Errorf("seed group %s: %w", row.alias, err)
			}
			groupRef := app.GroupRef_builder{Id: group.GetId()}.Build()
			groups[row.alias] = groupRef
			if row.alias == "loft-operations" {
				if _, err := s.Ungated.GroupExposure().Add(ctx, app.GroupExposureAddRequest_builder{Group: groupRef, Client: "loft-console"}.Build()); err != nil {
					return fmt.Errorf("seed group exposure: %w", err)
				}

			}
			for _, member := range row.members {
				var role *app.RoleRef
				if member == row.manager {
					role = managerRef
				}
				if _, err := s.Ungated.GroupMembership().Add(ctx, app.GroupMembershipAddRequest_builder{
					Group: groupRef, Holder: people[member], Role: role,
				}.Build()); err != nil {
					return fmt.Errorf("add %s to group %s: %w", member, row.alias, err)
				}
			}
		}

		for _, row := range example.roles {
			methods := make([]string, 0, len(row.methods))
			for _, method := range row.methods {
				methods = append(methods, example.service+"/"+method)
			}
			role, err := s.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
				Tenant: at, App: appRef, Alias: row.alias, Name: row.name, Methods: methods,
			}.Build())
			if err != nil {
				return fmt.Errorf("seed role %s: %w", row.alias, err)
			}
			roleRef := app.RoleRef_builder{Id: role.GetId()}.Build()
			if row.group != "" {
				if _, err := s.Ungated.Binding().Add(ctx, app.BindingAddRequest_builder{
					Role: roleRef, Group: groups[row.group],
				}.Build()); err != nil {
					return fmt.Errorf("bind role %s to group %s: %w", row.alias, row.group, err)
				}
			}
			for _, alias := range row.holders {
				if _, err := s.Ungated.Binding().Add(ctx, app.BindingAddRequest_builder{
					Role: roleRef, Holder: people[alias],
				}.Build()); err != nil {
					return fmt.Errorf("bind role %s to holder %s: %w", row.alias, alias, err)
				}
			}
		}
	}
	return nil
}

func seedExampleAppHistory(ctx context.Context, s app.Server, tenant *app.TenantRef, people map[string]*app.HolderRef, alias string, id []byte) error {
	now := time.Now().UTC()
	for _, row := range []struct {
		app, person, document, version string
		days                           int
		optional, withdraw             bool
	}{
		{"loft", "admin", "Booking terms", "v2", 10, false, false},
		{"loft", "mira", "Booking terms", "v2", 14, false, false},
		{"loft", "erin", "Booking terms", "v1", 55, false, false},
		{"loft", "erin", "Booking terms", "v2", 14, false, false},
		{"loft", "erin", "Booking reminders", "v1", 13, true, false},
		{"loft", "erin", "Booking reminders", "v1", 2, true, true},
		{"atlas", "mira", "Inventory policy", "v3", 8, false, false},
		{"atlas", "erin", "Inventory policy", "v3", 7, false, false},
		{"relay", "nora", "Delivery terms", "v1", 21, false, false},
		{"relay", "erin", "Delivery terms", "v1", 5, false, false},
	} {
		if alias != row.app {
			continue
		}
		act, seq := app.ConsentAct_CONSENT_ACT_AGREE, int64(1)
		if row.withdraw {
			act, seq = app.ConsentAct_CONSENT_ACT_WITHDRAW, 2
		}
		if _, err := s.Consent().Add(ctx, app.ConsentAddRequest_builder{
			Holder: people[row.person], App: id, TenantId: tenant.GetId(), Document: row.document,
			Version: row.version, Optional: row.optional, Act: act, Seq: seq,
			DateCreated: timestamppb.New(now.AddDate(0, 0, -row.days)),
		}.Build()); err != nil {
			return fmt.Errorf("seed %s consent for %s: %w", alias, row.person, err)
		}
	}
	for _, row := range []struct {
		app, person string
		hours       int
		methods     []string
	}{
		{"loft", "admin", 5, []string{app.MeService_Get_FullMethodName}},
		{"loft", "erin", 1, []string{app.MeService_Get_FullMethodName}},
		{"loft", "mira", 3, []string{app.MeService_Get_FullMethodName}},
		{"atlas", "erin", -1, []string{app.HolderService_Get_FullMethodName}},
		{"atlas", "mira", 8, []string{app.HolderService_List_FullMethodName}},
		{"relay", "nora", 2, []string{app.MeService_Get_FullMethodName}},
		{"relay", "erin", 6, []string{app.HolderService_Get_FullMethodName, app.HolderService_List_FullMethodName}},
	} {
		if alias != row.app {
			continue
		}
		// No corresponding token is issued for these display-only rows.
		if _, err := s.Delegation().Add(ctx, app.DelegationAddRequest_builder{
			Holder: people[row.person], IssuedTo: id, Methods: row.methods, Secret: []byte(rand.Text()),
			DateCreated: timestamppb.New(now.Add(-2 * time.Hour)),
			DateExpired: timestamppb.New(now.Add(time.Duration(row.hours) * time.Hour)),
		}.Build()); err != nil {
			return fmt.Errorf("seed %s delegation for %s: %w", alias, row.person, err)
		}
	}
	return nil
}

func seedExampleAppAccess(ctx context.Context, s *cmd.Server, tenant *app.TenantRef, holder *app.HolderRef, appAdmin *app.RoleRef, alias, service string, admins []*app.HolderRef) error {
	rosterRole, err := s.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
		Tenant: tenant, Alias: alias + "-app",
		Methods: []string{app.HolderService_Reaches_FullMethodName, app.HolderService_Get_FullMethodName},
	}.Build())
	if err != nil {
		return err
	}
	if _, err := s.Ungated.Binding().Add(ctx, app.BindingAddRequest_builder{
		Role: app.RoleRef_builder{Id: rosterRole.GetId()}.Build(), Holder: holder,
	}.Build()); err != nil {
		return err
	}
	own, err := s.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
		Tenant: tenant, Alias: alias + "-everything", App: holder, Methods: []string{service + "/*"},
	}.Build())
	if err != nil {
		return err
	}
	ownRef := app.RoleRef_builder{Id: own.GetId()}.Build()
	for _, who := range admins {
		if _, err := s.Ungated.Binding().Add(ctx, app.BindingAddRequest_builder{Role: ownRef, Holder: who}.Build()); err != nil {
			return err
		}
		if _, err := s.Ungated.Binding().Add(ctx, app.BindingAddRequest_builder{Role: appAdmin, Holder: who, App: holder}.Build()); err != nil {
			return err
		}
	}
	borrower, err := cmd.HolderNamed(ctx, s.Control, alias)
	if err != nil {
		return err
	}
	_, err = s.Ungated.Nomination().Add(ctx, app.NominationAddRequest_builder{
		Tenant: tenant, BorrowerId: borrower.Bytes(), ActsAs: holder, Name: alias,
	}.Build())
	return err
}

func seedExampleCredentials(ctx context.Context, s *cmd.Server, erin, nora *app.HolderRef, now time.Time) error {
	if _, err := s.Ungated.Credential().Set(ctx, app.CredentialSetRequest_builder{
		Holder: erin,
		Secret: []byte(password),
	}.Build()); err != nil {
		return fmt.Errorf("seed Erin's password: %w", err)
	}
	seed, err := vouch.TotpSeed()
	if err != nil {
		return fmt.Errorf("generate example TOTP seed: %w", err)
	}
	wrapped, err := s.Keyring.Wrap(seed)
	if err != nil {
		return fmt.Errorf("wrap example TOTP seed: %w", err)
	}
	if _, err := s.Ungated.Credential().Add(ctx, app.CredentialAddRequest_builder{
		Holder: erin, Kind: vouch.KindTotp, Name: "Work authenticator", Secret: wrapped,
		DateCreated: timestamppb.New(now.AddDate(0, 0, -30)),
		LastStep:    now.Add(-time.Hour).Unix() / 30,
	}.Build()); err != nil {
		return fmt.Errorf("seed Erin's authenticator: %w", err)
	}

	hash, err := vouch.Hash([]byte(password))
	if err != nil {
		return fmt.Errorf("hash example password: %w", err)
	}
	if _, err := s.Ungated.Credential().Add(ctx, app.CredentialAddRequest_builder{
		Holder: nora, Kind: vouch.KindPassword, Secret: hash,
		Failures:     10,
		DateCreated:  timestamppb.New(now.AddDate(0, 0, -46)),
		DateRotated:  timestamppb.New(now.AddDate(0, 0, -8)),
		DateUnlocked: timestamppb.New(now.Add(15 * time.Minute)),
	}.Build()); err != nil {
		return fmt.Errorf("seed Nora's locked password: %w", err)
	}
	return nil
}

func seedExampleKeys(ctx context.Context, s app.Server, tenant *app.TenantRef, admin *app.HolderRef, holders map[string]*app.HolderRef, now time.Time) error {
	inventory := holders["inventory-bot"]
	inventoryMethods := []string{app.HolderService_List_FullMethodName, app.SiteService_List_FullMethodName}
	role, err := s.Role().Add(ctx, app.RoleAddRequest_builder{
		Tenant: tenant, Alias: "inventory-reader", Name: "Inventory reader", Methods: inventoryMethods,
	}.Build())
	if err != nil {
		return fmt.Errorf("seed inventory role: %w", err)
	}
	if _, err := s.Binding().Add(ctx, app.BindingAddRequest_builder{
		Role: app.RoleRef_builder{Id: role.GetId()}.Build(), Holder: inventory,
	}.Build()); err != nil {
		return fmt.Errorf("seed inventory role binding: %w", err)
	}

	issued, err := s.ApiKey().Issue(ctx, app.ApiKeyIssueRequest_builder{
		Holder: admin,
		Name:   "Directory sync",
		Methods: []string{
			app.MeService_Get_FullMethodName,
			"/roster.HolderService/*",
			app.EmailService_List_FullMethodName,
		},
		DateExpired: timestamppb.New(now.AddDate(0, 1, 0)),
	}.Build())
	if err != nil {
		return fmt.Errorf("seed directory sync key: %w", err)
	}
	if _, err := s.ApiKey().Patch(ctx, app.ApiKeyPatchRequest_builder{
		Ref:         app.ApiKeyRef_builder{Id: issued.GetKey().GetId()}.Build(),
		DateUsed:    timestamppb.New(now),
		DateUpdated: issued.GetKey().GetDateUpdated(),
	}.Build()); err != nil {
		return fmt.Errorf("seed directory sync key usage: %w", err)
	}
	for _, row := range []app.ApiKeyIssueRequest_builder{
		{Holder: admin, Name: "Profile reader", Methods: []string{app.MeService_Get_FullMethodName}},
		{Holder: inventory, Name: "Daily inventory", Methods: inventoryMethods, DateExpired: timestamppb.New(now.AddDate(0, 0, 45))},
	} {
		if _, err := s.ApiKey().Issue(ctx, row.Build()); err != nil {
			return fmt.Errorf("seed example key %q: %w", row.Name, err)
		}
	}

	// Discard the tokens. Only the usage history and lifecycle are on display.
	day := 24 * time.Hour
	stamp := func(offset time.Duration) *timestamppb.Timestamp {
		if offset == 0 {
			return nil
		}
		return timestamppb.New(now.Add(offset))
	}
	profile := []string{app.MeService_Get_FullMethodName}
	for _, row := range []struct {
		holder, alias, name    string
		methods                []string
		created, used, expires time.Duration
		revoked                bool
	}{
		{"inventory-bot", "retired-import", "Retired import", []string{app.HolderService_List_FullMethodName}, -80 * day, -34 * day, -30 * day, false},
		{"erin", "ops-sync", "Ops sync", []string{"/roster.HolderService/*", app.SiteService_List_FullMethodName, app.TeamService_List_FullMethodName}, -21 * day, -8 * time.Minute, 14 * day, false},
		{"erin", "profile-cli", "Profile CLI", profile, -12 * day, -3 * time.Hour, 0, false},
		{"erin", "trial-export", "Trial export", inventoryMethods, -day, 0, 6 * time.Hour, false},
		{"erin", "old-laptop", "Old laptop", profile, -48 * day, -5 * day, 0, true},
		{"erin", "weekly-report", "Weekly report", inventoryMethods, -55 * day, -10 * day, -7 * day, false},
		{"mira", "team-viewer", "Team viewer", []string{app.TeamService_List_FullMethodName}, -20 * day, -day, 30 * day, false},
		{"mira", "local-cli", "Local CLI", profile, -2 * day, 0, 0, false},
		{"nora", "support-cli", "Support CLI", profile, -25 * day, -4 * day, -day, false},
	} {
		_, hash, err := keys.Mint(keys.PrefixTenant)
		if err != nil {
			return fmt.Errorf("mint example key %s: %w", row.alias, err)
		}
		key, err := s.ApiKey().Add(ctx, app.ApiKeyAddRequest_builder{
			Holder: holders[row.holder], Alias: row.alias, Name: proto.String(row.name),
			Methods: row.methods, Secret: hash,
			DateCreated: stamp(row.created), DateUsed: stamp(row.used), DateExpired: stamp(row.expires),
		}.Build())
		if err != nil {
			return fmt.Errorf("seed example key %s: %w", row.alias, err)
		}
		if row.revoked {
			if _, err := s.ApiKey().Revoke(ctx, app.ApiKeyRevokeRequest_builder{
				Ref: app.ApiKeyRef_builder{Id: key.GetId()}.Build(),
			}.Build()); err != nil {
				return fmt.Errorf("revoke example key %s: %w", row.alias, err)
			}
		}
	}
	return nil
}
