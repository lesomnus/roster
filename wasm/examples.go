//go:build js && wasm

package main

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/vouch"
)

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
		holder, err := s.Ungated.Holder().Add(ctx, row.Build())
		if err != nil {
			return fmt.Errorf("seed example holder %q: %w", row.Alias, err)
		}
		holders[row.Alias] = app.HolderRef_builder{Id: holder.GetId()}.Build()
	}

	for _, row := range []app.EmailAddRequest_builder{
		{Holder: admin, Address: "admin@contoso.example", DateVerified: daysAgo(7)},
		{Holder: admin, Address: "ops@contoso.example"},
		{Holder: holders["erin"], Address: "erin@contoso.example", DateVerified: daysAgo(65)},
		{Holder: holders["erin"], Address: "erin.backup@contoso.example"},
		{Holder: holders["mira"], Address: "mira@contoso.example", DateVerified: daysAgo(60)},
		{Holder: holders["nora"], Address: "nora@contoso.example", DateVerified: daysAgo(40)},
		{Holder: holders["owen"], Address: "owen@contoso.example", DateVerified: daysAgo(150)},
		{Holder: holders["jules"], Address: "jules@contoso.example"},
	} {
		if _, err := s.Ungated.Email().Add(ctx, row.Build()); err != nil {
			return fmt.Errorf("seed example address %q: %w", row.Address, err)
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
	if err := seedExampleKeys(ctx, s.Ungated, tenant, admin, holders["inventory-bot"], now); err != nil {
		return err
	}
	return seedExampleApps(ctx, s, tenant, admin, holders)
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
			Labels: map[string]string{app.LabelApp: example.alias},
		}.Build())
		if err != nil {
			return fmt.Errorf("seed %s app holder: %w", example.name, err)
		}
		appRef := app.HolderRef_builder{Id: holder.GetId()}.Build()
		admins := []*app.HolderRef{appRef}
		if example.operatorAdmin {
			admins = append(admins, admin)
		}
		if err := seedExampleAppAccess(ctx, s, at, appRef, appAdminRef, example.alias, example.service, admins); err != nil {
			return fmt.Errorf("seed access for %s example app: %w", example.name, err)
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

func seedExampleKeys(ctx context.Context, s app.Server, tenant *app.TenantRef, admin, inventory *app.HolderRef, now time.Time) error {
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

	// A historical key already past its expiry when this sandbox starts.
	_, hash, err := keys.Mint(keys.PrefixTenant)
	if err != nil {
		return fmt.Errorf("mint historical example key: %w", err)
	}
	if _, err := s.ApiKey().Add(ctx, app.ApiKeyAddRequest_builder{
		Holder: inventory, Alias: "retired-import", Name: proto.String("Retired import"),
		Methods:     []string{app.HolderService_List_FullMethodName},
		Secret:      hash,
		DateCreated: timestamppb.New(now.AddDate(0, 0, -80)),
		DateUsed:    timestamppb.New(now.AddDate(0, 0, -34)),
		DateExpired: timestamppb.New(now.AddDate(0, 0, -30)),
	}.Build()); err != nil {
		return fmt.Errorf("seed historical inventory key: %w", err)
	}
	return nil
}
