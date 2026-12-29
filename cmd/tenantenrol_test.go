package cmd_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
)

// A tenant says who a sign-in through a provider may make a person of in it
// (`TenantConfig.enrol`), and a mail domain routes to a connection of its
// tenant or to none. What a front door does with the two is `login/` and
// `account/`'s; this is where each is written and held.

// enrolConnection is a connection of a tenant by `name`, which a mail domain is
// routed to by that name: a mail domain routes to a connection of its tenant,
// or to none ([TestAMailDomainRoutesToAConnectionOfItsTenantOrToNone]).
func enrolConnection(t *testing.T, ctx context.Context, s app.Server, tenant *app.TenantRef, name string) {
	t.Helper()
	_, err := s.Connection().Add(ctx, app.ConnectionAddRequest_builder{
		Tenant: tenant, Name: name, Issuer: "https://" + name + ".example", ClientId: "the-app",
	}.Build())
	require.NoError(t, err)
}

func enrolApply(t *testing.T, b *keyedBuilt, path, body string, dry bool) (cmd.Applied, error) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	rs, err := cmd.ReadResources([]string{path})
	require.NoError(t, err)

	return cmd.ApplyResources(t.Context(), b.Server, rs, dry)
}

func enrolRead(t *testing.T, b *keyedBuilt, alias string) *app.Tenant {
	t.Helper()
	v, err := b.Ungated.Tenant().Get(t.Context(), app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Alias: z.Ptr(alias)}.Build(),
		Select: app.TenantSelect_builder{All: z.Ptr(true)}.Build(),
	}.Build())
	require.NoError(t, err)

	return v
}

// TestAFileSaysWhoATenantEnrols: `config.enrol` is a key of a file like the
// others -- said, changed, left as it is by a file that does not mention it,
// held to its four words, and the file's at a port once the file says it.
func TestAFileSaysWhoATenantEnrols(t *testing.T) {
	b := keyFor(t, verify)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "resources.yaml")
	apply := func(body string) cmd.Applied {
		t.Helper()
		got, err := enrolApply(t, b, path, body, false)
		require.NoError(t, err)

		return got
	}
	const domains = `
resources:
  - kind: Tenant
    alias: acme
    name: Acme
    config:
      enrol: domains
`

	t.Run("said", func(t *testing.T) {
		x := require.New(t)
		apply(domains)
		v := enrolRead(t, b, "acme")
		x.Equal(app.TenantEnrol_TENANT_ENROL_DOMAINS, v.GetConfig().GetEnrol())
		x.Equal("enrol", v.GetLabels()[app.LabelDeclaredConfig])
	})

	t.Run("said again, the same", func(t *testing.T) {
		x := require.New(t)
		x.Equal([]string{"@acme"}, apply(domains).Same)
	})

	t.Run("changed, and the dry run says so first", func(t *testing.T) {
		x := require.New(t)
		const expected = "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      enrol: expected\n"
		got, err := enrolApply(t, b, path, expected, true)
		x.NoError(err)
		x.Len(got.Rows, 1)
		x.Equal("changed", got.Rows[0].Was)
		x.Equal([]string{"config.enrol"}, got.Rows[0].Fields)
		x.Equal(app.TenantEnrol_TENANT_ENROL_DOMAINS, enrolRead(t, b, "acme").GetConfig().GetEnrol(), "a dry run wrote")

		x.Equal([]string{"@acme"}, apply(expected).Changed)
		x.Equal(app.TenantEnrol_TENANT_ENROL_EXPECTED, enrolRead(t, b, "acme").GetConfig().GetEnrol())
	})

	t.Run("left out, left as it is", func(t *testing.T) {
		x := require.New(t)
		apply("resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      leave: true\n")
		v := enrolRead(t, b, "acme")
		x.Equal(app.TenantEnrol_TENANT_ENROL_EXPECTED, v.GetConfig().GetEnrol(), "taken away for not being mentioned")
		x.True(v.GetConfig().GetLeave())
	})

	t.Run("a word that is none of the four is refused, naming the key", func(t *testing.T) {
		x := require.New(t)
		_, err := enrolApply(t, b, path, "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      enrol: everybody\n", false)
		x.ErrorContains(err, "config.enrol")
		x.ErrorContains(err, "invited, expected, domains, enrolling")
		x.Equal(app.TenantEnrol_TENANT_ENROL_EXPECTED, enrolRead(t, b, "acme").GetConfig().GetEnrol())
	})

	t.Run("the file's at a port, by name", func(t *testing.T) {
		x := require.New(t)
		apply(domains)

		ref := app.TenantRef_builder{Alias: z.Ptr("acme")}.Build()
		admin, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Tenant: ref, Alias: z.Ptr("admin")}.Build()}.Build(),
		}.Build())
		x.NoError(err)
		as := bearing(ctx, mintFor(t, ctx, b, mustId(t, admin.GetId()), "theirs", []string{"/roster.*/*"}, time.Time{}))

		_, err = app.NewTenantServiceClient(b.Conn).Update(as, app.TenantUpdateRequest_builder{
			Ref: ref, DateUpdated: enrolRead(t, b, "acme").GetDateUpdated(),
			Config: app.TenantConfig_builder{Enrol: app.TenantEnrol_TENANT_ENROL_ENROLLING}.Build(),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "config.enrol: ")
		x.ErrorContains(err, path)
		x.Equal(app.TenantEnrol_TENANT_ENROL_DOMAINS, enrolRead(t, b, "acme").GetConfig().GetEnrol())
	})
}

// TestASettingAFileDoesNotMentionSurvivesItsApply: applying a file wrote a
// tenant's settings rebuilt from the keys it knew, field by field, and
// `TenantService/Update` replaces them whole -- so a setting it did not know
// was erased by every apply that said anything of the tenant's `config`.
// Before `settle` started from the row, a tenant that said `enrol: domains`
// at a port was back at the front door's own after the next start of a file
// that said `leave: true`.
func TestASettingAFileDoesNotMentionSurvivesItsApply(t *testing.T) {
	x := require.New(t)
	b := keyFor(t, verify)
	path := filepath.Join(t.TempDir(), "resources.yaml")
	const body = "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      leave: true\n"

	_, err := enrolApply(t, b, path, body, false)
	x.NoError(err)

	// Written by the verb a console writes with, as the box does.
	_, err = b.Ungated.Tenant().Update(t.Context(), app.TenantUpdateRequest_builder{
		Ref:         app.TenantRef_builder{Alias: z.Ptr("acme")}.Build(),
		DateUpdated: enrolRead(t, b, "acme").GetDateUpdated(),
		Config: app.TenantConfig_builder{
			Leave: true, Enrol: app.TenantEnrol_TENANT_ENROL_DOMAINS, RoutedOnly: true,
			Profile: app.TenantProfile_builder{PersonalTypes: []string{"composed"}}.Build(),
		}.Build(),
	}.Build())
	x.NoError(err)

	_, err = enrolApply(t, b, path, "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      password: false\n", false)
	x.NoError(err)

	c := enrolRead(t, b, "acme").GetConfig()
	x.False(c.GetPassword())
	x.True(c.GetLeave())
	x.Equal([]string{"composed"}, c.GetProfile().GetPersonalTypes())
	x.Equal(app.TenantEnrol_TENANT_ENROL_DOMAINS, c.GetEnrol(), "a setting the file does not mention was erased by applying it")
	x.True(c.GetRoutedOnly(), "a setting the file does not mention was erased by applying it")
}

// TestATenantsEnrolIsOneOfTheLevels: a number no level is named by is
// refused, rather than kept as a setting every front door reads as none.
func TestATenantsEnrolIsOneOfTheLevels(t *testing.T) {
	x := require.New(t)
	b := keyFor(t, verify)

	got, err := b.Ungated.Tenant().Get(t.Context(), app.TenantGetRequest_builder{
		Ref: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	_, err = b.Ungated.Tenant().Update(t.Context(), app.TenantUpdateRequest_builder{
		Ref:         app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		DateUpdated: got.GetDateUpdated(),
		Config:      app.TenantConfig_builder{Enrol: app.TenantEnrol(9)}.Build(),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	x.ErrorContains(err, "config.enrol")
}

// TestAMailDomainRoutesToAConnectionOfItsTenantOrToNone: `MailDomain.provider`
// named whatever it was written with, and a tenant at `enrol: domains` makes a
// stranger a person by it. So a name that is no connection of the tenant is
// refused as a reference to nobody, on `Add`, on `Update` and from a file; and
// a connection a mail domain routes to is not erased from under it.
func TestAMailDomainRoutesToAConnectionOfItsTenantOrToNone(t *testing.T) {
	b := keyFor(t, verify)
	ctx := t.Context()
	tenant := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()
	domains := app.NewMailDomainServiceClient(b.Conn)
	connections := app.NewConnectionServiceClient(b.Conn)

	// contoso's administrator, as the one `Tenant.Add` made, at a port.
	admin, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Tenant: tenant, Alias: z.Ptr("admin")}.Build()}.Build(),
	}.Build())
	require.NoError(t, err)
	as := bearing(ctx, mintFor(t, ctx, b, mustId(t, admin.GetId()), "theirs", []string{"/roster.*/*"}, time.Time{}))

	_, err = b.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
		Tenant: tenant, Name: "entra", Issuer: "https://login.microsoftonline.com/common/v2.0", ClientId: "the-app",
	}.Build())
	require.NoError(t, err)

	nobody := func(t *testing.T, err error) {
		t.Helper()
		require.Equal(t, codes.NotFound, status.Code(err), "%v", err)
		require.ErrorContains(t, err, "provider: Connection not found")
	}

	t.Run("add: a connection of the tenant, none, and not one it has not", func(t *testing.T) {
		x := require.New(t)
		_, err := domains.Add(as, app.MailDomainAddRequest_builder{Tenant: tenant, Name: "contoso.example", Provider: "entra"}.Build())
		x.NoError(err)
		_, err = domains.Add(as, app.MailDomainAddRequest_builder{Tenant: tenant, Name: "nowhere.example"}.Build())
		x.NoError(err, "a domain that routes nowhere was refused")

		_, err = domains.Add(as, app.MailDomainAddRequest_builder{Tenant: tenant, Name: "typo.example", Provider: "entar"}.Build())
		nobody(t, err)
	})

	t.Run("update: the same", func(t *testing.T) {
		x := require.New(t)
		ref := app.MailDomainRef_builder{At: app.MailDomainRefByAt_builder{Tenant: tenant, Name: z.Ptr("nowhere.example")}.Build()}.Build()
		got, err := domains.Get(as, app.MailDomainGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		_, err = domains.Update(as, app.MailDomainUpdateRequest_builder{
			Ref: ref, DateUpdated: got.GetDateUpdated(), Provider: z.Ptr("entar"),
		}.Build())
		nobody(t, err)

		_, err = domains.Update(as, app.MailDomainUpdateRequest_builder{
			Ref: ref, DateUpdated: got.GetDateUpdated(), Provider: z.Ptr("entra"),
		}.Build())
		x.NoError(err)
	})

	t.Run("from a file, and in its dry run, and not where an earlier row adds the connection", func(t *testing.T) {
		x := require.New(t)
		path := filepath.Join(t.TempDir(), "resources.yaml")
		const typo = `
resources:
  - kind: MailDomain
    tenant: contoso
    name: fabrikam.example
    routes: entar
`
		for _, dry := range []bool{true, false} {
			_, err := enrolApply(t, b, path, typo, dry)
			nobody(t, err)
			x.ErrorContains(err, "fabrikam.example")
		}

		const added = `
resources:
  - kind: Connection
    tenant: contoso
    name: okta
    issuer: https://contoso.okta.example
    client_id: the-app
  - kind: MailDomain
    tenant: contoso
    name: fabrikam.example
    routes: okta
`
		got, err := enrolApply(t, b, path, added, true)
		x.NoError(err)
		x.Len(got.Rows, 2)
		x.Equal("added", got.Rows[1].Was)
		x.NotEmpty(got.Rows[1].Unasked)

		_, err = enrolApply(t, b, path, added, false)
		x.NoError(err)
	})

	t.Run("a connection a mail domain routes to is not erased, and one nothing names is", func(t *testing.T) {
		x := require.New(t)
		ref := app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{Tenant: tenant, Name: z.Ptr("entra")}.Build()}.Build()
		_, err := connections.Erase(as, ref)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "is still named by another row and cannot be erased")
		x.ErrorContains(err, "contoso.example")
		_, err = b.Ungated.Connection().Get(ctx, app.ConnectionGetRequest_builder{Ref: ref}.Build())
		x.NoError(err, "erased from under a mail domain")

		_, err = b.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
			Tenant: tenant, Name: "spare", Issuer: "https://spare.example", ClientId: "the-app",
		}.Build())
		x.NoError(err)
		_, err = connections.Erase(as, app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{Tenant: tenant, Name: z.Ptr("spare")}.Build()}.Build())
		x.NoError(err)
	})
}
