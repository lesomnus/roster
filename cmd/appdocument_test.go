package cmd_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/keys"
)

// An app's document (#714): what an app needs of roster, shipped by the app
// release by release, which `roster app install --file` installs a tenant from
// and brings a tenant up to. The tenant records the last release applied
// (`roster.app.release`), and a later run widens each role by what the
// releases after it added and by nothing else -- so what a tenant's
// administrator took out is not put back.

// loftReleases is the document `docs/apps.md` shows, release by release.
var loftReleases = []cli.AppRelease{
	{
		Allow:  []string{"/roster.HolderService/Reaches", "/roster.SyncService/Watch"},
		Itself: []string{"/roster.RoleService/Add", "/roster.RoleService/Widen"},
		Serves: []string{"/loft.BookingService/*", "/loft.CatalogService/*"},
		Roles: map[string][]string{
			"loft-member": {"/loft.BookingService/Book", "/loft.BookingService/Cancel"},
		},
	},
	{
		Allow:  []string{"/roster.HolderService/Portrait"},
		Serves: []string{"/loft.AuditService/*"},
		Roles: map[string][]string{
			"loft-member":  {"/loft.CatalogService/Get"},
			"loft-auditor": {"/loft.AuditService/List"},
		},
	},
}

// loftAt is loft's document as of its release `n`.
func loftAt(n int) *cli.AppDocument {
	return &cli.AppDocument{Name: "loft", Releases: slices.Clone(loftReleases[:n])}
}

// docBed is a deployment `init` was run on, with a tenant acme and its
// administrator `admin`, both planes, and the server built on them.
func docBed(t *testing.T) (cmd.Config, *cmd.Server, *app.TenantRef) {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	c := seedbed(t)
	out, err := initRun(t, c)
	x.NoError(err, "init: %s", out)
	c.Client.As = "admin"

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	acme, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "acme"}.Build())
	x.NoError(err)

	return c, s, app.TenantRef_builder{Id: acme.GetId()}.Build()
}

// roleIn is the role `alias` of the tenant: its methods, and whose it is.
func roleIn(t *testing.T, s *cmd.Server, at *app.TenantRef, alias string) (*app.Role, error) {
	t.Helper()

	return s.Ungated.Role().Get(t.Context(), app.RoleGetRequest_builder{
		Ref:    app.RoleRef_builder{Slug: app.RoleRefBySlug_builder{Alias: proto.String(alias), Tenant: at}.Build()}.Build(),
		Select: app.RoleSelect_builder{Methods: proto.Bool(true), DateUpdated: proto.Bool(true), App: app.HolderSelect_builder{}.Build()}.Build(),
	}.Build())
}

func methodsIn(t *testing.T, s *cmd.Server, at *app.TenantRef, alias string) []string {
	t.Helper()
	v, err := roleIn(t, s, at, alias)
	require.NoError(t, err, "no role %s", alias)

	return v.GetMethods()
}

// holderIn is the holder `alias` of the tenant, with its labels.
func holderIn(t *testing.T, s *cmd.Server, at *app.TenantRef, alias string) *app.Holder {
	t.Helper()
	v, err := s.Ungated.Holder().Get(t.Context(), app.HolderGetRequest_builder{
		Ref:    app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Alias: proto.String(alias), Tenant: at}.Build()}.Build(),
		Select: app.HolderSelect_builder{Labels: proto.Bool(true), DateUpdated: proto.Bool(true)}.Build(),
	}.Build())
	require.NoError(t, err)

	return v
}

// narrowed is the role `alias` taken down to `methods`, as a tenant's
// administrator does it.
func narrowed(t *testing.T, s *cmd.Server, at *app.TenantRef, alias string, methods ...string) {
	t.Helper()
	v, err := roleIn(t, s, at, alias)
	require.NoError(t, err)
	_, err = s.Ungated.Role().Patch(t.Context(), app.RolePatchRequest_builder{
		Ref: app.RoleRef_builder{Id: v.GetId()}.Build(), Methods: methods, DateUpdated: v.GetDateUpdated(),
	}.Build())
	require.NoError(t, err)
}

func installed(t *testing.T, s *cmd.Server, in cli.AppInstall) []string {
	t.Helper()
	said, err := cli.InstallApp(t.Context(), s, in)
	require.NoError(t, err)

	return said
}

// TestAnAppIsInstalledFromItsDocument: a tenant the app is not in is the
// flags' steps, each role made of what every release gave it -- `loft-app` of
// every `allow`, `loft-everything` of every `serves`, each role the app ships
// of every release's methods for it, as the app's -- and the record written
// as the newest release. `uninstall` leaves the record.
func TestAnAppIsInstalledFromItsDocument(t *testing.T) {
	x := require.New(t)
	c, s, at := docBed(t)

	said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), Administer: []string{"admin"}})

	x.Equal([]string{"/roster.HolderService/Reaches", "/roster.SyncService/Watch", "/roster.HolderService/Portrait"}, methodsIn(t, s, at, "loft-app"))
	x.Equal([]string{"/loft.BookingService/*", "/loft.CatalogService/*", "/loft.AuditService/*"}, methodsIn(t, s, at, "loft-everything"))
	x.Equal([]string{"/loft.BookingService/Book", "/loft.BookingService/Cancel", "/loft.CatalogService/Get"}, methodsIn(t, s, at, "loft-member"))
	x.Equal([]string{"/loft.AuditService/List"}, methodsIn(t, s, at, "loft-auditor"))
	x.Equal(core.ForAnApp, methodsIn(t, s, at, core.AppAdministrator))

	loft := holderIn(t, s, at, "loft")
	for _, alias := range []string{"loft-member", "loft-auditor", "loft-everything"} {
		v, err := roleIn(t, s, at, alias)
		x.NoError(err)
		x.Equal(loft.GetId(), v.GetApp().GetId(), "%s is not the app's", alias)
	}
	x.Equal("loft", loft.GetLabels()[app.LabelApp])
	x.Equal("2", loft.GetLabels()[app.LabelAppRelease], "the newest release is not recorded")

	x.Contains(said, "@acme/loft may call 3 method(s) in acme through role loft-app.")
	x.Contains(said, "@acme/loft ships role loft-member in acme, naming 3 method(s) of its own.")
	x.Contains(said, "@acme/loft has had release 2 of loft.")
	x.Contains(said, "loft's key is answered as @acme/loft in acme.")

	t.Run("and uninstalling leaves the record", func(t *testing.T) {
		x := require.New(t)
		x.NoError(cli.NewCmdApp(&c).Run(t.Context(), []string{"uninstall", "--tenant", "acme", "loft"}))
		x.Equal("2", holderIn(t, s, at, "loft").GetLabels()[app.LabelAppRelease])
	})
}

// TestALaterReleaseWidensEachRoleByWhatItAddedAndNothingMore: a tenant that
// records release 1 is brought to release 2 by what release 2 added --
// `loft-app` by its `allow`, `loft-everything` by its `serves`, a role the app
// ships by what it gave that role -- and by nothing else, so a method the
// tenant's administrator took out of a role stays out. A role release 2 first
// names is made, and the record moves to 2. Run again, nothing is widened.
func TestALaterReleaseWidensEachRoleByWhatItAddedAndNothingMore(t *testing.T) {
	x := require.New(t)
	_, s, at := docBed(t)

	installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(1), Administer: []string{"admin"}})
	x.Equal("1", holderIn(t, s, at, "loft").GetLabels()[app.LabelAppRelease])

	// What the tenant decided: each of the three kinds narrowed.
	narrowed(t, s, at, "loft-app", "/roster.HolderService/Reaches")
	narrowed(t, s, at, "loft-everything", "/loft.BookingService/*")
	narrowed(t, s, at, "loft-member", "/loft.BookingService/Book")

	said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})

	x.Equal([]string{"/roster.HolderService/Reaches", "/roster.HolderService/Portrait"}, methodsIn(t, s, at, "loft-app"),
		"/roster.SyncService/Watch, which the tenant took out, was put back")
	x.Equal([]string{"/loft.BookingService/*", "/loft.AuditService/*"}, methodsIn(t, s, at, "loft-everything"))
	x.Equal([]string{"/loft.BookingService/Book", "/loft.CatalogService/Get"}, methodsIn(t, s, at, "loft-member"))
	x.Equal([]string{"/loft.AuditService/List"}, methodsIn(t, s, at, "loft-auditor"), "a role release 2 first names was not made")
	x.Equal("2", holderIn(t, s, at, "loft").GetLabels()[app.LabelAppRelease])

	x.Contains(said, "acme's role loft-app is widened by 1 method(s) of loft's releases after 1: /roster.HolderService/Portrait.")
	x.Contains(said, "acme's role loft-member is widened by 1 method(s) of loft's releases after 1: /loft.CatalogService/Get.")
	x.Contains(said, "@acme/loft ships role loft-auditor in acme, naming 1 method(s) of its own.")
	x.Contains(said, "@acme/loft has had release 2 of loft, and had had 1.")

	t.Run("and a widen adds only what nothing in the role covers", func(t *testing.T) {
		x := require.New(t)
		_, s, at := docBed(t)

		installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(1)})
		narrowed(t, s, at, "loft-member", "/loft.*/*")
		installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})
		x.Equal([]string{"/loft.*/*"}, methodsIn(t, s, at, "loft-member"))
	})

	t.Run("and run again, nothing is widened", func(t *testing.T) {
		x := require.New(t)

		was, err := roleIn(t, s, at, "loft-member")
		x.NoError(err)
		said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})
		x.Contains(said, "@acme/loft has had release 2 of loft, the newest: nothing is widened.")
		x.Contains(said, "acme already has role loft-member; left as the tenant has it.")
		now, err := roleIn(t, s, at, "loft-member")
		x.NoError(err)
		x.True(proto.Equal(was.GetDateUpdated(), now.GetDateUpdated()), "a role was written")
	})
}

// TestAShippedRoleThatIsGoneIsSaidAndNotMadeAgain: a role a release up to the
// one the tenant records shipped, and the tenant erased, was taken out on
// purpose. It is said, and not made again; the rest are widened and the record
// moves.
func TestAShippedRoleThatIsGoneIsSaidAndNotMadeAgain(t *testing.T) {
	x := require.New(t)
	_, s, at := docBed(t)

	installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(1)})
	v, err := roleIn(t, s, at, "loft-member")
	x.NoError(err)
	_, err = s.Ungated.Role().Erase(t.Context(), app.RoleRef_builder{Id: v.GetId()}.Build())
	x.NoError(err)

	said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})
	x.Contains(said, "acme has no role loft-member, which release 1 of loft shipped: somebody took it out, and it is not made again.")
	_, err = roleIn(t, s, at, "loft-member")
	x.Equal(codes.NotFound, status.Code(err), "the role the tenant erased was made again")
	x.Equal([]string{"/loft.AuditService/List"}, methodsIn(t, s, at, "loft-auditor"))
	x.Equal("2", holderIn(t, s, at, "loft").GetLabels()[app.LabelAppRelease])

	// What the flags put back is put back -- a binding, the nomination --
	// since that is how an operator puts an app back after a tenant ended it.
	t.Run("but the app's binding and the nomination are put back", func(t *testing.T) {
		x := require.New(t)
		ctx := t.Context()

		v, err := roleIn(t, s, at, "loft-app")
		x.NoError(err)
		bound := func() []*app.Binding {
			bs, err := s.Ungated.Binding().List(ctx, app.BindingListRequest_builder{
				Filters: []*app.BindingFilter{app.BindingFilter_builder{Role: app.RoleRef_builder{Id: v.GetId()}.Build()}.Build()},
			}.Build())
			x.NoError(err)
			return bs.GetItems()
		}
		x.Len(bound(), 1)
		_, err = s.Ungated.Binding().Erase(ctx, app.BindingRef_builder{Id: bound()[0].GetId()}.Build())
		x.NoError(err)
		x.Empty(bound())
		ns, err := s.Ungated.Nomination().List(ctx, app.NominationListRequest_builder{}.Build())
		x.NoError(err)
		x.Len(ns.GetItems(), 1)
		_, err = s.Ungated.Nomination().Erase(ctx, app.NominationRef_builder{Id: ns.GetItems()[0].GetId()}.Build())
		x.NoError(err)

		said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})
		x.Contains(said, "loft's key is answered as @acme/loft in acme.")
		x.Len(bound(), 1, "the app's binding of loft-app was not put back")
		ns, err = s.Ungated.Nomination().List(ctx, app.NominationListRequest_builder{}.Build())
		x.NoError(err)
		x.Len(ns.GetItems(), 1)
		_, err = roleIn(t, s, at, "loft-member")
		x.Equal(codes.NotFound, status.Code(err), "the role the tenant erased was made again")
	})
}

// TestATenantInstalledBeforeTheRecordIsGivenNothingAndToldWhatItLacks: an app
// installed with the flags, which record nothing, is in the tenant with no
// release recorded. Which it had is written nowhere, and taking it for the
// first would give back what the tenant took out since; so it is recorded as
// the newest and given nothing, and each role is said with what of the
// document it does not hold. `--from n` says it had release n instead, and it
// is then brought from n.
func TestATenantInstalledBeforeTheRecordIsGivenNothingAndToldWhatItLacks(t *testing.T) {
	flags := cli.AppInstall{
		Name: "loft", Tenant: "acme",
		Allow:  []string{"/roster.HolderService/Reaches"},
		Serves: []string{"/loft.BookingService/*", "/loft.CatalogService/*"},
	}

	t.Run("given nothing", func(t *testing.T) {
		x := require.New(t)
		_, s, at := docBed(t)
		installed(t, s, flags)
		x.NotContains(holderIn(t, s, at, "loft").GetLabels(), app.LabelAppRelease, "the flags' way recorded a release")

		said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})
		x.Equal([]string{"/roster.HolderService/Reaches"}, methodsIn(t, s, at, "loft-app"))
		x.Equal([]string{"/loft.BookingService/*", "/loft.CatalogService/*"}, methodsIn(t, s, at, "loft-everything"))
		_, err := roleIn(t, s, at, "loft-member")
		x.Equal(codes.NotFound, status.Code(err), "a role was made for a tenant given nothing")
		x.Equal("2", holderIn(t, s, at, "loft").GetLabels()[app.LabelAppRelease])

		x.Contains(said, "acme's role loft-app lacks 2 method(s) of loft's document, and is given none: /roster.SyncService/Watch, /roster.HolderService/Portrait.")
		x.Contains(said, "acme's role loft-everything lacks 1 method(s) of loft's document, and is given none: /loft.AuditService/*.")
		x.Contains(said, "acme has no role loft-member, which loft's document ships: it is not made, since @acme/loft was installed before a release was recorded.")
		x.Contains(said, "@acme/loft was installed before a release was recorded: it is recorded at release 2 of loft, and given nothing.")
	})

	t.Run("and --from says which release it had", func(t *testing.T) {
		x := require.New(t)
		_, s, at := docBed(t)
		installed(t, s, flags)

		said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), From: 1})
		x.Equal([]string{"/roster.HolderService/Reaches", "/roster.HolderService/Portrait"}, methodsIn(t, s, at, "loft-app"))
		x.Equal([]string{"/loft.BookingService/*", "/loft.CatalogService/*", "/loft.AuditService/*"}, methodsIn(t, s, at, "loft-everything"))
		x.Equal([]string{"/loft.AuditService/List"}, methodsIn(t, s, at, "loft-auditor"))
		x.Contains(said, "acme has no role loft-member, which release 1 of loft shipped: somebody took it out, and it is not made again.")
		x.Equal("2", holderIn(t, s, at, "loft").GetLabels()[app.LabelAppRelease])

		// And with a record, --from is refused: the record says.
		_, err := cli.InstallApp(t.Context(), s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), From: 1})
		x.ErrorContains(err, "--from 1: @acme/loft records release 2 already")
	})
}

// TestARecordAboveTheDocumentsIsSaidAndNothingIsDone: a tenant brought to
// release 2, then handed release 1's document -- an older build of the app --
// is said, and nothing is written: the record is never lowered.
func TestARecordAboveTheDocumentsIsSaidAndNothingIsDone(t *testing.T) {
	x := require.New(t)
	_, s, at := docBed(t)

	installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})
	narrowed(t, s, at, "loft-app", "/roster.HolderService/Reaches")
	was := holderIn(t, s, at, "loft")

	said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(1)})
	x.Equal("@acme/loft records release 2 of loft, and this document's newest is 1: nothing is done.", said[0])
	now := holderIn(t, s, at, "loft")
	x.Equal("2", now.GetLabels()[app.LabelAppRelease])
	x.True(proto.Equal(was.GetDateUpdated(), now.GetDateUpdated()), "the holder was written")
	x.Equal([]string{"/roster.HolderService/Reaches"}, methodsIn(t, s, at, "loft-app"))
}

// TestADryRunWritesNothingAndSaysWhatTheRunThenSays: a dry run reads and
// says everything -- each row it would make, each role it would widen and by
// what, the record it would write, the keys -- and writes nothing; the run
// after it says the same sentences. As the command, too.
func TestADryRunWritesNothingAndSaysWhatTheRunThenSays(t *testing.T) {
	x := require.New(t)
	c, s, at := docBed(t)

	// A first install, dry: nothing of the app is there after it.
	first := cli.AppInstall{Tenant: "acme", Document: loftAt(1), Administer: []string{"admin"}}
	first.DryRun = true
	dry := installed(t, s, first)
	_, err := s.Ungated.Holder().Get(t.Context(), app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Alias: proto.String("loft"), Tenant: at}.Build()}.Build(),
	}.Build())
	x.Equal(codes.NotFound, status.Code(err), "a dry run made the app's holder")
	_, err = roleIn(t, s, at, "loft-app")
	x.Equal(codes.NotFound, status.Code(err), "a dry run made a role")
	_, err = cmd.ControlHolder(t.Context(), s.Control, "loft")
	x.Equal(codes.NotFound, status.Code(err), "a dry run made the app's holder at the control plane")
	first.DryRun = false
	x.Equal(dry, installed(t, s, first), "the run said other than its dry run")

	// A widen, dry.
	narrowed(t, s, at, "loft-member", "/loft.BookingService/Book")
	next := cli.AppInstall{Tenant: "acme", Document: loftAt(2), DryRun: true}
	dry = installed(t, s, next)
	x.Contains(dry, "acme's role loft-member is widened by 1 method(s) of loft's releases after 1: /loft.CatalogService/Get.")
	x.Equal([]string{"/loft.BookingService/Book"}, methodsIn(t, s, at, "loft-member"))
	x.Equal("1", holderIn(t, s, at, "loft").GetLabels()[app.LabelAppRelease])
	_, err = roleIn(t, s, at, "loft-auditor")
	x.Equal(codes.NotFound, status.Code(err))

	// As the command: the same sentences, and one more saying nothing was
	// written.
	file := filepath.Join(t.TempDir(), "loft.yaml")
	x.NoError(os.WriteFile(file, []byte(loftDocument), 0o600))
	out, err := stderrOf(t, cli.NewCmdApp(&c), "install", "--tenant", "acme", "--file", file, "--dry-run")
	x.NoError(err, out)
	for _, line := range dry {
		x.Contains(out, "roster: "+line+"\n")
	}
	x.Contains(out, "roster: a dry run: nothing above was written.")

	next.DryRun = false
	x.Equal(dry, installed(t, s, next), "the run said other than its dry run")
	x.Equal([]string{"/loft.BookingService/Book", "/loft.CatalogService/Get"}, methodsIn(t, s, at, "loft-member"))
}

// TestAnInstallSaysWhichKeysFallShort: a key does not follow a role, so an
// install says, of each key of the app's presented to roster that is live,
// what of every release's `allow` and `itself` it does not cover, and the
// command that mints one that does; a narrowed deployment key falls short of
// nothing. A key for an app, a revoked key and an expired one are not said.
// No key is changed, dry or not.
func TestAnInstallSaysWhichKeysFallShort(t *testing.T) {
	x := require.New(t)
	c, s, at := docBed(t)
	ctx := t.Context()

	installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(1)})
	loft := mustId(t, holderIn(t, s, at, "loft").GetId())

	_, narrow, err := cli.ControlKey(ctx, &c, "loft", "narrow", nil, nil)
	x.NoError(err)
	_, listed, err := cli.ControlKey(ctx, &c, "loft", "listed", []string{"/roster.HolderService/Reaches"}, nil)
	x.NoError(err)
	_, short := keyForApp(t, ctx, s, loft, pdid.Nil, "short", "/roster.HolderService/Reaches", "/roster.SyncService/Watch")
	_, whole := keyForApp(t, ctx, s, loft, pdid.Nil, "whole", "/roster.*/*")
	_, forApp := keyForApp(t, ctx, s, loft, loft, "for-the-app", "/loft.BookingService/Book")
	_, revoked := keyForApp(t, ctx, s, loft, pdid.Nil, "revoked", "/roster.HolderService/Reaches")
	_, err = s.Ungated.ApiKey().Revoke(ctx, app.ApiKeyRevokeRequest_builder{Ref: app.ApiKeyRef_builder{Id: revoked.Bytes()}.Build()}.Build())
	x.NoError(err)
	_, sum, err := keys.Mint(keys.PrefixTenant)
	x.NoError(err)
	ended, err := s.Ungated.ApiKey().Add(ctx, app.ApiKeyAddRequest_builder{
		Holder: app.HolderRef_builder{Id: loft.Bytes()}.Build(), Alias: "ended", Secret: sum,
		Methods: []string{"/roster.HolderService/Reaches"}, DateExpired: timestamppb.New(time.Now().Add(-time.Hour)),
	}.Build())
	x.NoError(err)

	for _, dry := range []bool{true, false} {
		said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), DryRun: dry})
		all := "/roster.HolderService/Reaches,/roster.SyncService/Watch,/roster.HolderService/Portrait,/roster.RoleService/Add,/roster.RoleService/Widen"

		x.Contains(said, "key "+narrow.String()+" on loft is narrowed: it lists nothing, is answered as @acme/loft in acme, and falls short of nothing.")
		x.Contains(said, "key "+listed.String()+" on loft does not cover 4 method(s) loft's document calls: "+
			"/roster.SyncService/Watch, /roster.HolderService/Portrait, /roster.RoleService/Add, /roster.RoleService/Widen; "+
			"one that does: roster control key add --allow '"+all+"' loft.")
		x.Contains(said, "key "+short.String()+" on @acme/loft does not cover 3 method(s) loft's document calls: "+
			"/roster.HolderService/Portrait, /roster.RoleService/Add, /roster.RoleService/Widen; "+
			"one that does: roster key add --tenant acme --holder loft --allow '"+all+"'.")
		x.Contains(said, "key "+whole.String()+" on @acme/loft covers every method loft's document calls.")
		for _, k := range []pdid.Id{forApp, revoked, mustId(t, ended.GetId())} {
			x.NotContains(strings.Join(said, "\n"), k.String(), "a key that is not presented to roster, or not live, was said")
		}
	}

	v, err := s.Ungated.ApiKey().Get(ctx, app.ApiKeyGetRequest_builder{
		Ref: app.ApiKeyRef_builder{Id: short.Bytes()}.Build(), Select: app.ApiKeySelect_builder{Methods: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal([]string{"/roster.HolderService/Reaches", "/roster.SyncService/Watch"}, v.GetMethods(), "an install changed a key")
}

// TestWithNoKeyYetADocumentsInstallEndsOnBothKeys: an app with no key of
// either kind is told of each (#792) -- the narrowed deployment key, and a key
// of the tenant's own listing every method the document calls, in the order
// the *does not cover* sentences list them -- dry or not; and the second
// command, run as printed, mints a key the next install says covers it all,
// and neither sentence is said again.
func TestWithNoKeyYetADocumentsInstallEndsOnBothKeys(t *testing.T) {
	x := require.New(t)
	c, s, _ := docBed(t)

	all := "/roster.HolderService/Reaches,/roster.SyncService/Watch,/roster.HolderService/Portrait,/roster.RoleService/Add,/roster.RoleService/Widen"
	first := "loft has no key yet: roster control key add --narrowed loft."
	second := "a key of acme's own that covers every method loft's document calls: roster key add --tenant acme --holder loft --allow '" + all + "'."

	var said []string
	for _, dry := range []bool{true, false} {
		said = installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), DryRun: dry})
		x.GreaterOrEqual(len(said), 2)
		x.Equal([]string{first, second}, said[len(said)-2:], "dry run %v", dry)
	}

	// As printed: the words after `roster`, the one quoted list unquoted.
	_, line, ok := strings.Cut(strings.TrimSuffix(said[len(said)-1], "."), ": roster ")
	x.True(ok)
	args := strings.Fields(line)
	for i, v := range args {
		args[i] = strings.Trim(v, "'")
	}
	x.Equal("key", args[0])
	stdoutOf(t, cli.NewCmdKey(&c), args[1:]...)

	again := strings.Join(installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)}), "\n")
	x.Contains(again, " on @acme/loft covers every method loft's document calls.")
	x.NotContains(again, "no key yet")
	x.NotContains(again, "a key of acme's own")
}

// TestWithAKeyOfEitherKindNeitherNoKeySentenceIsSaid: a deployment key on the
// app's control-plane holder, or a key of the tenant's own on its holder
// there, is said as it is, and neither of the two sentences an app with no
// key is told.
func TestWithAKeyOfEitherKindNeitherNoKeySentenceIsSaid(t *testing.T) {
	for _, tc := range []struct {
		name string
		says string
		mint func(t *testing.T, c *cmd.Config, s *cmd.Server, at *app.TenantRef)
	}{
		{"a deployment key", " on loft is narrowed: ", func(t *testing.T, c *cmd.Config, s *cmd.Server, at *app.TenantRef) {
			_, _, err := cli.ControlKey(t.Context(), c, "loft", "narrow", nil, nil)
			require.NoError(t, err)
		}},
		{"a key of the tenant's own", " on @acme/loft does not cover 4 method(s) ", func(t *testing.T, c *cmd.Config, s *cmd.Server, at *app.TenantRef) {
			loft := mustId(t, holderIn(t, s, at, "loft").GetId())
			keyForApp(t, t.Context(), s, loft, pdid.Nil, "short", "/roster.HolderService/Reaches")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			c, s, at := docBed(t)
			installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(1)})
			tc.mint(t, &c, s, at)

			for _, dry := range []bool{true, false} {
				said := strings.Join(installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), DryRun: dry}), "\n")
				x.Contains(said, tc.says)
				x.NotContains(said, "no key yet")
				x.NotContains(said, "a key of acme's own")
			}
		})
	}
}

// TestTheListsWayEndsAsItDid: installed with `--allow` and `--serves`, an app
// with no key is told of the narrowed deployment key alone (#792 is the
// document's): the lists' way reads no key of the tenant's own.
func TestTheListsWayEndsAsItDid(t *testing.T) {
	x := require.New(t)
	_, s, _ := docBed(t)

	said := installed(t, s, cli.AppInstall{Name: "loft", Tenant: "acme", Allow: []string{"/roster.HolderService/Reaches"}, Serves: []string{"/loft.*/*"}})
	x.Equal("loft has no key yet: roster control key add --narrowed loft.", said[len(said)-1])
	x.NotContains(strings.Join(said, "\n"), "a key of acme's own")
}

// TestWhatAnAppCallsIsEveryAllowThenEveryItselfEachOnce: `Calls` is every
// release's `allow`, then every release's `itself`, in the order the releases
// name them, and a method a later release names again, or names in both, is
// there once -- the list an install holds each key to (#788).
func TestWhatAnAppCallsIsEveryAllowThenEveryItselfEachOnce(t *testing.T) {
	d := loftAt(2)
	d.Releases = append(d.Releases, cli.AppRelease{
		Allow:  []string{"/roster.SyncService/Watch", "/roster.RoleService/Add", "/roster.HolderService/Get"},
		Itself: []string{"/roster.RoleService/Widen", "/roster.BindingService/Add"},
	})

	require.Equal(t, []string{
		"/roster.HolderService/Reaches", "/roster.SyncService/Watch", "/roster.HolderService/Portrait",
		"/roster.RoleService/Add", "/roster.HolderService/Get",
		"/roster.RoleService/Widen", "/roster.BindingService/Add",
	}, d.Calls())
}

// strictRefusals are the documents [TestAnAppsDocumentIsReadStrictly]
// refuses, each with what its refusal says.
var strictRefusals = func() []struct {
	name string
	body string
	says []string
} {
	head := "kind: App\nname: loft\nreleases:\n"
	return []struct {
		name string
		body string
		says []string
	}{
		{
			"a top-level key nothing reads",
			"kind: App\nname: loft\nrelease:\n  - allow: [/roster.HolderService/Reaches]\n",
			[]string{":3:1: ", "release: ", "nothing reads this key"},
		},
		{
			"a key of a release nothing reads",
			head + "  - allow: [/roster.HolderService/Reaches]\n    serve: [/loft.*/*]\n",
			[]string{":5:5: ", "releases[0].serve: ", "a release does not read this key"},
		},
		{
			"a kind that is not App",
			"kind: Tenant\nname: loft\n",
			[]string{":1:7: ", "kind: ", `"Tenant" is not a kind this reads`},
		},
		{
			"a list where a string goes",
			"kind: App\nname: [loft]\n",
			[]string{":2:7: ", "name: ", "want a string"},
		},
		{
			"a string where a list goes",
			head + "  - allow: /roster.HolderService/Reaches\n",
			[]string{":4:12: ", "releases[0].allow: ", "want a list"},
		},
		{
			"a method that is none",
			head + "  - allow: [/roster.HolderService/Reaches, roster.HolderService.Get]\n",
			[]string{":4:44: ", "releases[0].allow[1]: ", "is not a method"},
		},
		{
			"an itself that is no verb of app-administrator",
			head + "  - allow: [/roster.HolderService/Reaches]\n    itself: [/roster.HolderService/Get]\n",
			[]string{":5:14: ", "releases[0].itself[0]: ", "no verb of app-administrator"},
		},
		{
			"a role's method outside serves",
			head + "  - allow: [/roster.HolderService/Reaches]\n    serves: [/loft.BookingService/*]\n" +
				"  - roles:\n      loft-member: [/loft.BookingService/Book, /loft.AuditService/List]\n",
			[]string{":7:48: ", "releases[1].roles.loft-member[1]: ", "not among what the app serves as of release 2"},
		},
		{
			"a role served only by a later release",
			head + "  - allow: [/roster.HolderService/Reaches]\n    roles:\n      loft-member: [/loft.BookingService/Book]\n" +
				"  - serves: [/loft.BookingService/*]\n",
			[]string{":6:21: ", "releases[0].roles.loft-member[0]: ", "as of release 1"},
		},
		{
			"a role install writes itself",
			head + "  - allow: [/roster.HolderService/Reaches]\n    serves: [/loft.*/*]\n    roles:\n      loft-app: [/loft.A/B]\n",
			[]string{":7:7: ", "releases[0].roles.loft-app: ", "a role install writes itself"},
		},
		{
			"a name roster takes for no alias",
			"kind: App\nname: Loft\nreleases:\n  - allow: [/roster.HolderService/Reaches]\n",
			[]string{":2:7: ", "name: ", "Loft is no alias roster takes"},
		},
		{
			"a role's alias roster takes for none",
			head + "  - allow: [/roster.HolderService/Reaches]\n    serves: [/loft.*/*]\n    roles:\n      Loft Member: [/loft.A/B]\n",
			[]string{":7:7: ", "releases[0].roles.Loft Member: ", "is no alias a role takes"},
		},
		{
			"a role called what roster keeps",
			head + "  - allow: [/roster.HolderService/Reaches]\n    serves: [/loft.*/*]\n    roles:\n      group-manager: [/loft.A/B]\n",
			[]string{":7:7: ", "releases[0].roles.group-manager: ", "roster's own"},
		},
		{
			"a role's list longer than a role holds",
			head + "  - allow: [/roster.HolderService/Reaches]\n    serves: [/loft.*/*]\n    roles:\n      loft-member: [/loft.A/" + strings.Repeat("x", 260) + "]\n",
			[]string{":7:7: ", "releases[0].roles.loft-member: ", "at most 255 bytes"},
		},
		{
			"a document that allows nothing",
			head + "  - serves: [/loft.*/*]\n",
			[]string{"releases: ", "allows nothing installs nothing"},
		},
	}
}()

// TestAnAppsDocumentIsReadStrictly: a key nothing reads, a value of the wrong
// type, a method that is none, a verb the app calls as itself that is no verb
// of `app-administrator`, and a role's method the document does not serve by
// that release, are each refused with the file, the line and the column,
// before anything is opened -- as a `resources` file is read. That one release
// was edited after it shipped is not something a document can show, and is
// not asked.
func TestAnAppsDocumentIsReadStrictly(t *testing.T) {
	for _, tc := range strictRefusals {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			p := filepath.Join(t.TempDir(), "loft.yaml")
			x.NoError(os.WriteFile(p, []byte(tc.body), 0o600))

			_, err := cli.ReadAppDocument(p)
			x.Error(err)
			x.ErrorContains(err, p, "the refusal does not name the file")
			for _, s := range tc.says {
				x.ErrorContains(err, s)
			}
		})
	}

	t.Run("and a document a program built is held to the same", func(t *testing.T) {
		x := require.New(t)
		_, s, _ := docBed(t)

		d := loftAt(1)
		d.Releases[0].Itself = []string{"/roster.HolderService/Get"}
		_, err := cli.InstallApp(t.Context(), s, cli.AppInstall{Tenant: "acme", Document: d})
		x.ErrorContains(err, "--file: releases[0].itself[0]: /roster.HolderService/Get is no verb of app-administrator")
	})

	t.Run("what the manual shows is read", func(t *testing.T) {
		x := require.New(t)
		p := filepath.Join(t.TempDir(), "loft.yaml")
		x.NoError(os.WriteFile(p, []byte(loftDocument), 0o600))

		d, err := cli.ReadAppDocument(p)
		x.NoError(err)
		x.Equal("loft", d.Name)
		x.Len(d.Releases, 2)
		x.Equal([]string{"/roster.HolderService/Portrait"}, d.Releases[1].Allow)
		x.Equal([]string{"/loft.AuditService/List"}, d.Releases[1].Roles["loft-auditor"])
	})
}

// TestAnAppsDocumentByBytesIsTheDocumentByItsPath: `cli.ParseAppDocument`
// is the reading `cli.ReadAppDocument` gives a file, over the file's bytes
// (#790).
func TestAnAppsDocumentByBytesIsTheDocumentByItsPath(t *testing.T) {
	x := require.New(t)
	p := filepath.Join(t.TempDir(), "loft.yaml")
	x.NoError(os.WriteFile(p, []byte(loftDocument), 0o600))

	byPath, err := cli.ReadAppDocument(p)
	x.NoError(err)
	byBytes, err := cli.ParseAppDocument("loft.yaml", []byte(loftDocument))
	x.NoError(err)
	x.Equal(byPath, byBytes)
}

// TestAnAppsDocumentByBytesIsRefusedInTheSameSentence: each document refused
// by its path is refused by its bytes in the same sentence, less the flag and
// with the name where the path was: every document
// [TestAnAppsDocumentIsReadStrictly] refuses, and one that does not parse,
// one that declares no app and two documents.
func TestAnAppsDocumentByBytesIsRefusedInTheSameSentence(t *testing.T) {
	cases := slices.Clone(strictRefusals)
	for _, tc := range []struct{ name, body string }{
		{"a document that does not parse", "kind: App\nname: [loft\n"},
		{"a document that declares no app", "# nothing but a comment\n"},
		{"two documents", loftDocument + "---\nkind: App\nname: shale\n"},
	} {
		cases = append(cases, struct {
			name string
			body string
			says []string
		}{tc.name, tc.body, nil})
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			p := filepath.Join(t.TempDir(), "loft.yaml")
			x.NoError(os.WriteFile(p, []byte(tc.body), 0o600))

			_, byPath := cli.ReadAppDocument(p)
			x.Error(byPath)
			_, byBytes := cli.ParseAppDocument("loft.yaml", []byte(tc.body))
			x.Error(byBytes)

			want, ok := strings.CutPrefix(byPath.Error(), "--file: "+p)
			x.True(ok, "the refusal by the path does not begin with the flag and the path: %s", byPath)
			x.Equal("loft.yaml"+want, byBytes.Error())
		})
	}
}

// TestAnAppsDocumentByBytesWithNoNameIsRefusedAtTheLineAndTheColumn: with an
// empty name a refusal begins at the line and the column, as `go/token`
// prints a position with no file, and one with no position at the sentence.
func TestAnAppsDocumentByBytesWithNoNameIsRefusedAtTheLineAndTheColumn(t *testing.T) {
	x := require.New(t)

	_, err := cli.ParseAppDocument("", []byte("kind: Tenant\nname: loft\n"))
	x.EqualError(err, `1:7: kind: "Tenant" is not a kind this reads; an app's document is kind: App`)

	_, err = cli.ParseAppDocument("", nil)
	x.EqualError(err, "declares no app; write kind: App, its name and its releases")
}

// installFromStdin is `roster app install --tenant acme --administer admin
// --file -` with `in` as its standard input, and what it said.
func installFromStdin(t *testing.T, c cmd.Config, in []byte) (string, error) {
	t.Helper()
	k := cli.NewCmdApp(&c)
	k.ReadCloser = io.NopCloser(bytes.NewReader(in))

	return stderrOf(t, k, "install", "--tenant", "acme", "--administer", "admin", "--file", "-")
}

// TestAnAppsDocumentFromStdinIsInstalledAsByItsPath: `--file -` reads the
// document from standard input (#791), and writes and says what the same
// document by its path does, in a roster of its own.
func TestAnAppsDocumentFromStdinIsInstalledAsByItsPath(t *testing.T) {
	x := require.New(t)

	byPathC, byPath, byPathAt := docBed(t)
	file := filepath.Join(t.TempDir(), "loft.yaml")
	x.NoError(os.WriteFile(file, []byte(loftDocument), 0o600))
	saidByPath, err := stderrOf(t, cli.NewCmdApp(&byPathC), "install", "--tenant", "acme", "--administer", "admin", "--file", file)
	x.NoError(err, saidByPath)

	byStdinC, byStdin, byStdinAt := docBed(t)
	saidByStdin, err := installFromStdin(t, byStdinC, []byte(loftDocument))
	x.NoError(err, saidByStdin)

	x.NotEmpty(saidByPath)
	x.Equal(saidByPath, saidByStdin)
	x.Equal(rowsOf(t, byPath, byPathAt), rowsOf(t, byStdin, byStdinAt))
}

// TestAnAppsDocumentFromStdinIsRefusedAsStdin: a refusal of standard input
// names it `stdin` where it names a path, with the line and the column; empty
// standard input declares no app; and more than 1 MiB is refused, not cut,
// though what is within the bound reads as a document. Nothing is written.
func TestAnAppsDocumentFromStdinIsRefusedAsStdin(t *testing.T) {
	c, s, at := docBed(t)
	over := loftDocument + strings.Repeat("# "+strings.Repeat("x", 78)+"\n", (1<<20)/80+1)
	_, err := cli.ParseAppDocument("", []byte(over[:1<<20]))
	require.NoError(t, err, "what is within the bound reads as a document, so a cut would have installed it")

	for _, tc := range []struct {
		name string
		in   string
		says string
	}{
		{"a refusal at a line and a column", "kind: Tenant\nname: loft\n", `--file: stdin:1:7: kind: "Tenant" is not a kind this reads; an app's document is kind: App`},
		{"empty", "", "--file: stdin: declares no app; write kind: App, its name and its releases"},
		{"more than 1 MiB", over, "--file: stdin: more than 1 MiB, and an app's document is read whole or not at all"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := installFromStdin(t, c, []byte(tc.in))
			require.EqualError(t, err, tc.says)
		})
	}

	_, err = s.Ungated.Holder().Get(t.Context(), app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Alias: proto.String("loft"), Tenant: at}.Build()}.Build(),
	}.Build())
	require.Equal(t, codes.NotFound, status.Code(err), "a refused install wrote the app's holder")
}

// loftDocument is the document `docs/apps.md` shows.
var loftDocument = func() string {
	b, err := os.ReadFile(filepath.Join("..", "docs", "apps.md"))
	if err != nil {
		panic(err)
	}
	_, block, ok := strings.Cut(string(b), "```yaml\n# loft.yaml\n")
	if !ok {
		panic("docs/apps.md shows no app's document")
	}
	block, _, _ = strings.Cut(block, "```")

	return block
}()

// TestAnAppsDocumentIsNotGivenBesideTheFlags: `--file` says what `--allow`
// and `--serves` would, so either beside it is refused, and so is an `APP`
// that is not the document's name; `--from` and `--dry-run` are the
// document's, and refused without one. Nothing is written.
func TestAnAppsDocumentIsNotGivenBesideTheFlags(t *testing.T) {
	c, s, at := docBed(t)
	file := filepath.Join(t.TempDir(), "loft.yaml")
	require.NoError(t, os.WriteFile(file, []byte(loftDocument), 0o600))

	for _, tc := range []struct {
		args []string
		says string
	}{
		{[]string{"--file", file, "--allow", "/roster.HolderService/Reaches"}, "--file: the document says what --allow and --serves would"},
		{[]string{"--file", file, "--serves", "/loft.*/*"}, "--file: the document says what --allow and --serves would"},
		{[]string{"--file", file, "shale"}, "APP shale: the document is loft's"},
		{[]string{"--file", file, "--from", "3"}, "--from 3: a release of loft's document, 1 to 2"},
		{[]string{"--allow", "/roster.HolderService/Reaches", "--from", "1", "loft"}, "--from: a release of the app's document"},
		{[]string{"--allow", "/roster.HolderService/Reaches", "--dry-run", "loft"}, "--dry-run: with --file"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			err := cli.NewCmdApp(&c).Run(t.Context(), append([]string{"install", "--tenant", "acme"}, tc.args...))
			require.ErrorContains(t, err, tc.says)
		})
	}

	_, err := s.Ungated.Holder().Get(t.Context(), app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Alias: proto.String("loft"), Tenant: at}.Build()}.Build(),
	}.Build())
	require.Equal(t, codes.NotFound, status.Code(err), "a refused install wrote the app's holder")

	t.Run("and the document's name is the app's, with APP or without", func(t *testing.T) {
		x := require.New(t)
		x.NoError(cli.NewCmdApp(&c).Run(t.Context(), []string{"install", "--tenant", "acme", "--file", file, "loft"}))
		x.Equal("2", holderIn(t, s, at, "loft").GetLabels()[app.LabelAppRelease])
	})
}

// rowsOf is what an install leaves in the tenant of the app's: each role of
// it by alias with its methods and whose it is, how many bindings the app's
// holder and acme's administrator have, the record, and the nominations.
func rowsOf(t *testing.T, s *cmd.Server, at *app.TenantRef) map[string]string {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	loft := holderIn(t, s, at, "loft")
	out := map[string]string{"record": loft.GetLabels()[app.LabelAppRelease]}
	for _, alias := range []string{"loft-app", "loft-everything", "loft-member", "loft-auditor", core.AppAdministrator} {
		v, err := roleIn(t, s, at, alias)
		if status.Code(err) == codes.NotFound {
			out[alias] = "none"
			continue
		}
		x.NoError(err)
		whose := "roster's"
		if len(v.GetApp().GetId()) > 0 {
			whose = "the app's"
			x.Equal(loft.GetId(), v.GetApp().GetId())
		}
		out[alias] = whose + ": " + strings.Join(v.GetMethods(), " ")
	}
	for _, alias := range []string{"loft", "admin"} {
		bs, err := s.Ungated.Binding().List(ctx, app.BindingListRequest_builder{
			Filters: []*app.BindingFilter{app.BindingFilter_builder{Holder: app.HolderRef_builder{Id: holderIn(t, s, at, alias).GetId()}.Build()}.Build()},
		}.Build())
		x.NoError(err)
		out["bindings of "+alias] = strconv.Itoa(len(bs.GetItems()))
	}
	ns, err := s.Ungated.Nomination().List(ctx, app.NominationListRequest_builder{}.Build())
	x.NoError(err)
	out["nominations"] = strconv.Itoa(len(ns.GetItems()))

	return out
}

// TestAnInstallStoppedHalfWayIsFinishedByTheNext: a first install records
// release 0 in its first write -- an install begun, and no release applied --
// and the newest in its last. One stopped between the two, by a refusal, a
// failed write or a cancelled command, is finished by the next run: every
// role there widened by what every release gave it and every role the app
// ships made, ending with the rows of a run that was never stopped. It was
// read as an app installed before there was a record, given nothing and
// recorded at the newest, and the roles it had not reached were made by
// nothing after.
func TestAnInstallStoppedHalfWayIsFinishedByTheNext(t *testing.T) {
	_, clean, cleanAt := docBed(t)
	installed(t, clean, cli.AppInstall{Tenant: "acme", Document: loftAt(2), Administer: []string{"admin"}})
	want := rowsOf(t, clean, cleanAt)

	t.Run("stopped by a refusal after the holder is made", func(t *testing.T) {
		x := require.New(t)
		_, s, at := docBed(t)

		// A method roster does not serve, which only the deployment can say:
		// refused at the write of loft-app, after the holder's.
		bad := loftAt(2)
		bad.Releases = slices.Clone(bad.Releases)
		bad.Releases[1].Allow = []string{"/roster.NoSuchService/Get"}
		_, err := cli.InstallApp(t.Context(), s, cli.AppInstall{Tenant: "acme", Document: bad, Administer: []string{"admin"}})
		x.ErrorContains(err, "names no method of roster's")
		x.Equal("0", holderIn(t, s, at, "loft").GetLabels()[app.LabelAppRelease], "a begun install does not say so")

		said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), Administer: []string{"admin"}})
		x.Contains(said, "an install of loft in acme was begun and not finished: it is finished now, and @acme/loft has had release 2 of loft.")
		x.Equal(want, rowsOf(t, s, at))
	})

	t.Run("stopped after the holder and loft-app are made", func(t *testing.T) {
		x := require.New(t)
		_, s, at := docBed(t)
		ctx := t.Context()

		// What such a run leaves, written at the box: the holder begun, and
		// loft-app as far as the write of it went.
		_, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{
			Tenant: at, Alias: "loft", Labels: map[string]string{app.LabelApp: "loft", app.LabelAppRelease: "0"},
		}.Build())
		x.NoError(err)
		_, err = s.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
			Tenant: at, Alias: "loft-app", Methods: []string{"/roster.HolderService/Reaches"},
		}.Build())
		x.NoError(err)

		said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), Administer: []string{"admin"}})
		x.Contains(said, "acme's role loft-app is widened by 2 method(s) of loft's releases after 0: /roster.SyncService/Watch, /roster.HolderService/Portrait.")
		x.Equal(want, rowsOf(t, s, at))

		_, err = cli.InstallApp(ctx, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), From: 1})
		x.ErrorContains(err, "records release 2 already")
	})

	t.Run("and --from beside a begun install is refused", func(t *testing.T) {
		x := require.New(t)
		_, s, at := docBed(t)
		_, err := s.Ungated.Holder().Add(t.Context(), app.HolderAddRequest_builder{
			Tenant: at, Alias: "loft", Labels: map[string]string{app.LabelApp: "loft", app.LabelAppRelease: "0"},
		}.Build())
		x.NoError(err)

		_, err = cli.InstallApp(t.Context(), s, cli.AppInstall{Tenant: "acme", Document: loftAt(2), From: 1})
		x.ErrorContains(err, "--from 1: an install of loft in acme was begun and not finished")
		x.ErrorContains(err, "run it again without --from")
	})

	t.Run("but a first run leaves a loft-app that was there before the holder alone", func(t *testing.T) {
		x := require.New(t)
		_, s, at := docBed(t)
		_, err := s.Ungated.Role().Add(t.Context(), app.RoleAddRequest_builder{
			Tenant: at, Alias: "loft-app", Methods: []string{"/roster.HolderService/Reaches"},
		}.Build())
		x.NoError(err)

		said := installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})
		x.Contains(said, "acme already has role loft-app; left as the tenant has it.")
		x.Equal([]string{"/roster.HolderService/Reaches"}, methodsIn(t, s, at, "loft-app"))
	})
}

// TestARoleOfTheAppsThatWasErasedIsMadeAgainByAnInstall: a binding whose
// role is gone gives nobody anything, and was read as a role the app's holder
// held -- `Role not found` -- so after `loft-app` was erased no install of the
// app ran again. It is passed over, and an install by the flags and one from
// the document each make `loft-app` again and bind it.
func TestARoleOfTheAppsThatWasErasedIsMadeAgainByAnInstall(t *testing.T) {
	erased := func(t *testing.T, s *cmd.Server, at *app.TenantRef) {
		t.Helper()
		v, err := roleIn(t, s, at, "loft-app")
		require.NoError(t, err)
		_, err = s.Ungated.Role().Erase(t.Context(), app.RoleRef_builder{Id: v.GetId()}.Build())
		require.NoError(t, err)
	}
	boundToTheApp := func(t *testing.T, s *cmd.Server, at *app.TenantRef) {
		t.Helper()
		x := require.New(t)
		v, err := roleIn(t, s, at, "loft-app")
		x.NoError(err, "loft-app was not made again")
		bs, err := s.Ungated.Binding().List(t.Context(), app.BindingListRequest_builder{
			Filters: []*app.BindingFilter{app.BindingFilter_builder{
				Role:   app.RoleRef_builder{Id: v.GetId()}.Build(),
				Holder: app.HolderRef_builder{Id: holderIn(t, s, at, "loft").GetId()}.Build(),
			}.Build()},
		}.Build())
		x.NoError(err)
		x.Len(bs.GetItems(), 1, "loft-app was not bound to the app again")
	}

	t.Run("by the flags", func(t *testing.T) {
		_, s, at := docBed(t)
		in := cli.AppInstall{Name: "loft", Tenant: "acme", Allow: []string{"/roster.HolderService/Reaches"}}
		installed(t, s, in)
		erased(t, s, at)
		installed(t, s, in)
		boundToTheApp(t, s, at)
	})

	t.Run("from the document", func(t *testing.T) {
		x := require.New(t)
		_, s, at := docBed(t)
		installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})
		erased(t, s, at)
		installed(t, s, cli.AppInstall{Tenant: "acme", Document: loftAt(2)})
		boundToTheApp(t, s, at)
		x.Equal([]string{"/roster.HolderService/Reaches", "/roster.SyncService/Watch", "/roster.HolderService/Portrait"}, methodsIn(t, s, at, "loft-app"))
	})
}
