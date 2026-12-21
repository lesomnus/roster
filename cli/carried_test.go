package cli_test

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"testing"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	entaudit "github.com/lesomnus/roster/internal/ent/audit"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/carry"
	"github.com/lesomnus/roster/server/forget"
)

// keeping is a deployment on a database of its own that keeps digests
// (`audit.digest.key`), its schema made, and the configuration it was built
// from, for a command to be run against it.
func keeping(t *testing.T) (*cmd.Server, cmd.Config) {
	t.Helper()
	drv, dsn := pdtest.DB(t)
	c := cmd.Config{
		Db:    config.DbConfig{Driver: drv, Dsn: dsn},
		Watch: config.WatchConfig{Broker: config.BrokerMemory},
	}
	c.Audit.Digest.Key = "base64:" + base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	s, err := cmd.Build(t.Context(), c)
	require.NoError(t, err)
	t.Cleanup(func() { s.Close() })
	require.NoError(t, cli.Migrate(t.Context(), s))

	return s, c
}

// earlier gives `s`'s holders the old column an earlier build's migration
// makes, as a database of that build has it beside this build's.
func earlier(t *testing.T, s *cmd.Server) {
	t.Helper()
	_, err := s.Db.ExecContext(t.Context(), "ALTER TABLE holder ADD COLUMN portrait "+oldColumn(s)+" NULL")
	require.NoError(t, err)
}

// old writes `v` into `alias`'s old column, as the earlier build wrote it.
func old(t *testing.T, s *cmd.Server, alias, v string) {
	t.Helper()
	_, err := s.Db.ExecContext(t.Context(), q(s, `UPDATE holder SET portrait = ? WHERE alias = ?`), v, alias)
	require.NoError(t, err)
}

// hasOld is whether the old column is there.
func hasOld(t *testing.T, s *cmd.Server) bool {
	t.Helper()
	query := `SELECT count(*) FROM pragma_table_info('holder') WHERE name = 'portrait'`
	if s.Dialect == config.DialectPostgres {
		query = `SELECT count(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'holder' AND column_name = 'portrait'`
	}
	var n int
	require.NoError(t, s.Db.QueryRowContext(t.Context(), query).Scan(&n))

	return n == 1
}

// lines is how many lines of the trail are about `id` under `act`.
func lines(t *testing.T, s *cmd.Server, id []byte, act string) int {
	t.Helper()
	n, err := s.Ent.Audit.Query().Where(entaudit.ObjectId(pdid.Id(id).Uuid()), entaudit.Action(act)).Count(t.Context())
	require.NoError(t, err)

	return n
}

// methodsOf is a role's methods as they are kept.
func methodsOf(t *testing.T, s *cmd.Server, id []byte) []string {
	t.Helper()
	v, err := s.Ent.Role.Get(t.Context(), pdid.Id(id).Uuid())
	require.NoError(t, err)

	return v.Methods
}

// TestAMigrationCarriesWhatAnEarlierBuildStored: a migration of a database an
// earlier build kept pictures on the row in, on a deployment that keeps
// digests, carries each picture into the store, takes away one taken away,
// gives `Portrait` to the roles that showed pictures and to no other, clears
// somebody forgotten whose row still referred to files -- a picture, a banner
// -- and erases those, and
// drops the old column -- and `roster trail rows` then finds nothing: each
// row it changed is on the trail as the migration's, one line a row. Run
// again, it does nothing, and a role narrowed after stays narrowed. On
// whichever database the suite runs on.
func TestAMigrationCarriesWhatAnEarlierBuildStored(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, c := keeping(t)
	trailRows := func() error { return cli.Cmd(&c).Run(ctx, []string{"trail", "rows"}) }

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: tn.GetId()}.Build()
	people := map[string][]byte{}
	for _, alias := range []string{"alice", "bob", "carol", "dave", "erin", "fay"} {
		v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: alias}.Build())
		x.NoError(err)
		people[alias] = v.GetId()
	}
	ref := func(alias string) *app.HolderRef { return app.HolderRef_builder{Id: people[alias]}.Build() }
	get := func(alias string) *app.Holder {
		v, err := s.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: ref(alias)}.Build())
		x.NoError(err)
		return v
	}
	portray := func(alias string, b []byte) *app.Holder {
		v, err := s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref(alias), DateUpdated: get(alias).GetDateUpdated(), Image: b}.Build())
		x.NoError(err)
		return v
	}

	// bob had a picture this build carried, and an earlier build took it
	// away; dave had one, and an earlier build forgot him, blanking what it
	// knew of the row and not the two fields.
	bobs := portray("bob", renditionOf(t, 200))
	daves := portray("dave", renditionOf(t, 220))
	_, err = s.Ungated.Holder().Erase(ctx, ref("dave"))
	x.NoError(err)
	cs, err := c.Audit.Contents()
	x.NoError(err)
	policy, err := c.Audit.Policy()
	x.NoError(err)
	_, err = forget.Forget(ctx, s.Ent, s.Assets, pdid.Id(people["dave"]), policy, cs, s.Queue)
	x.NoError(err)
	// The earlier build knew no fields to clear, nor files to erase: his
	// picture's, and a banner a later build had kept of him.
	for _, b := range [][]byte{renditionOf(t, 220)} {
		up, _, err := s.Assets.Upload(ctx, pdid.Id(tn.GetId()), bytes.NewReader(b))
		x.NoError(err)
		up.SetName("portrait.jpg")
		up.SetMediaType("image/jpeg")
		_, err = s.Assets.Claim(ctx, pdid.Id(tn.GetId()), up)
		x.NoError(err)
	}
	up, _, err := s.Assets.Upload(ctx, pdid.Id(tn.GetId()), bytes.NewReader(renditionOf(t, 90)))
	x.NoError(err)
	up.SetName("banner.jpg")
	up.SetMediaType("image/jpeg")
	davesBanner, err := s.Assets.Claim(ctx, pdid.Id(tn.GetId()), up)
	x.NoError(err)
	err = s.Ent.Holder.UpdateOneId(pdid.Id(people["dave"]).Uuid()).
		SetPortraitSmall(daves.GetPortraitSmall()).SetPortraitLarge(daves.GetPortraitLarge()).
		SetBanner(davesBanner).Exec(bare.TrustAdmission(ctx))
	x.NoError(err)

	// The roles: the self-service role every tenant has, as an earlier
	// build wrote it, with no `Portrait`; and five of a tenant's own.
	self, err := s.Ungated.Role().Get(ctx, app.RoleGetRequest_builder{Ref: app.RoleRef_builder{Slug: app.RoleRefBySlug_builder{Tenant: at, Alias: z.Ptr("self-service")}.Build()}.Build()}.Build())
	x.NoError(err)
	_, err = s.Ungated.Role().Narrow(ctx, app.RoleNarrowRequest_builder{Ref: app.RoleRef_builder{Id: self.GetId()}.Build(), Methods: []string{app.HolderService_Portrait_FullMethodName}}.Build())
	x.NoError(err)
	role := func(alias string, methods ...string) []byte {
		v, err := s.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{Tenant: at, Alias: alias, Methods: methods}.Build())
		x.NoError(err)
		return v.GetId()
	}
	gets := role("gets", app.HolderService_Get_FullMethodName)
	lists := role("lists", app.HolderService_List_FullMethodName, app.TenantService_Get_FullMethodName)
	patterned := role("patterned", "/roster.HolderService/*")
	named := role("named", app.HolderService_Get_FullMethodName, app.HolderService_Portrait_FullMethodName)
	other := role("other", app.TenantService_Get_FullMethodName)
	gone := role("gone", app.HolderService_Get_FullMethodName)
	_, err = s.Ungated.Role().Erase(ctx, app.RoleRef_builder{Id: gone}.Build())
	x.NoError(err)

	x.NoError(trailRows(), "the rows before the migration are not as the trail says")

	// What the earlier build has: the old column, alice's picture in it, a
	// smaller one of erin's, bob's taken away, and fay's taken away there
	// before this build saw her, so she never had the two fields.
	earlier(t, s)
	alice, erin := renditionOf(t, 128), renditionOf(t, 48)
	old(t, s, "alice", oldPortrait(t, alice))
	old(t, s, "bob", `{}`)
	old(t, s, "fay", `{}`)
	old(t, s, "erin", fmt.Sprintf(`{"renditions":[{"size":32,"uri":%q},{"size":48,"uri":%q}]}`,
		"data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(renditionOf(t, 32)),
		"data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(erin)))

	x.NoError(cli.Migrate(ctx, s))

	small, large := pictureOf(t, s, people["alice"])
	x.Equal(alice, small, "the 128 is not what the old column held")
	x.Equal(alice, large, "a carried picture's 512 is its 128 until they choose again")
	// And carried on, in the same migration, into the edit beside the two:
	// its one file, at the size it is, and no original (`edits.go`).
	edit := get("alice").GetPortraitImage()
	x.Len(edit.GetVariants(), 1, "the picture carried out of the old column is not carried into its edit")
	x.Equal(get("alice").GetPortraitSmall().GetRef().GetDigest(), edit.GetVariants()[0].GetFile().GetRef().GetDigest())
	x.Equal([]uint32{128, 128}, []uint32{edit.GetVariants()[0].GetWidth(), edit.GetVariants()[0].GetHeight()})
	x.False(edit.HasOriginal())
	x.True(get("bob").HasPortraitImage() && len(get("bob").GetPortraitImage().GetVariants()) == 0, "bob's picture taken away is not an empty edit")
	small, large = pictureOf(t, s, people["erin"])
	x.Equal(erin, small, "the largest rendition is not the one carried")
	x.Equal(erin, large)
	x.False(get("bob").GetPortraitSmall().HasRef() || get("bob").GetPortraitLarge().HasRef(), "a picture taken away came back")
	// The picture taken away is erased where it is taken away, as a server
	// erases one: nothing else takes a file nothing refers to (payday#447).
	for _, a := range []*pdpb.Asset{bobs.GetPortraitSmall(), bobs.GetPortraitLarge()} {
		_, _, _, err = s.Assets.Open(ctx, pdid.Id(tn.GetId()), a.GetRef().GetDigest())
		x.Equal(codes.NotFound, status.Code(err), "a file of bob's picture taken away is still in the store: %v", err)
	}
	fay, err := s.Ent.Holder.Get(ctx, pdid.Id(people["fay"]).Uuid())
	x.NoError(err)
	x.True(fay.PortraitSmall != nil && !fay.PortraitSmall.HasRef(), "a picture taken away before the upgrade is not written as none")
	x.True(fay.PortraitLarge != nil && !fay.PortraitLarge.HasRef())
	for _, alias := range []string{"carol"} {
		x.False(get(alias).GetPortraitSmall().HasRef(), "%s has a picture they did not have", alias)
	}
	dave, err := s.Ent.Holder.Get(ctx, pdid.Id(people["dave"]).Uuid())
	x.NoError(err)
	x.Nil(dave.PortraitSmall, "somebody forgotten still refers to a picture")
	x.Nil(dave.PortraitLarge)
	_, _, _, err = s.Assets.Open(ctx, pdid.Id(tn.GetId()), daves.GetPortraitSmall().GetRef().GetDigest())
	x.Error(err, "a forgotten person's file is still there")
	x.Nil(dave.Banner, "somebody forgotten still refers to a banner")
	_, _, _, err = s.Assets.Open(ctx, pdid.Id(tn.GetId()), davesBanner.GetRef().GetDigest())
	x.Error(err, "a forgotten person's banner is still there")

	x.Contains(methodsOf(t, s, self.GetId()), app.HolderService_Portrait_FullMethodName, "the self-service role")
	x.Equal([]string{app.HolderService_Get_FullMethodName, app.HolderService_Portrait_FullMethodName}, methodsOf(t, s, gets))
	x.Equal([]string{app.HolderService_List_FullMethodName, app.TenantService_Get_FullMethodName, app.HolderService_Portrait_FullMethodName}, methodsOf(t, s, lists))
	x.Equal([]string{"/roster.HolderService/*"}, methodsOf(t, s, patterned))
	x.Equal([]string{app.HolderService_Get_FullMethodName, app.HolderService_Portrait_FullMethodName}, methodsOf(t, s, named))
	x.Equal([]string{app.TenantService_Get_FullMethodName}, methodsOf(t, s, other))
	x.Equal([]string{app.HolderService_Get_FullMethodName, app.HolderService_Portrait_FullMethodName}, methodsOf(t, s, gone), "an erased role is carried too")

	// Carried whole: the column is gone.
	x.False(hasOld(t, s), "the old column is still there with nothing in it")

	// On the trail, one line a row, as the migration's.
	x.NoError(trailRows(), "a row the migration changed is not as the trail says")
	x.Equal(1, lines(t, s, people["alice"], carry.CarriedPortrait))
	x.Equal(1, lines(t, s, people["bob"], carry.CarriedPortrait))
	x.Equal(1, lines(t, s, people["fay"], carry.CarriedPortrait), "a picture taken away before the upgrade is not on the trail")
	x.Equal(1, lines(t, s, people["dave"], carry.ForgottenFiles))
	x.Equal(1, lines(t, s, gets, carry.WidenedRole))
	x.Equal(0, lines(t, s, patterned, carry.WidenedRole))
	x.Equal(0, lines(t, s, named, carry.WidenedRole))

	// Run again: nothing. And a role narrowed now stays narrowed.
	_, err = s.Ungated.Role().Narrow(ctx, app.RoleNarrowRequest_builder{Ref: app.RoleRef_builder{Id: gets}.Build(), Methods: []string{app.HolderService_Portrait_FullMethodName}}.Build())
	x.NoError(err)
	x.NoError(cli.Migrate(ctx, s))
	x.Equal([]string{app.HolderService_Get_FullMethodName}, methodsOf(t, s, gets), "a role narrowed after the carry was widened again")
	x.Equal(1, lines(t, s, people["alice"], carry.CarriedPortrait))
	x.NoError(trailRows())
}

// TestACarryStoppedPartWayIsRepeatedWithoutWritingTwice: a row whose fields
// already refer to the picture its old column holds -- written and recorded,
// and stopped before the old column was emptied -- is written nothing and
// recorded nothing again: only its old column is emptied. A role that covers
// `Portrait` already is passed over the same way.
func TestACarryStoppedPartWayIsRepeatedWithoutWritingTwice(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, c := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: tn.GetId()}.Build()
	v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: "alice"}.Build())
	x.NoError(err)
	fay, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: "fay"}.Build())
	x.NoError(err)

	earlier(t, s)
	alice := renditionOf(t, 128)
	old(t, s, "alice", oldPortrait(t, alice))
	old(t, s, "fay", `{}`)
	x.NoError(cli.Migrate(ctx, s))
	x.Equal(1, lines(t, s, v.GetId(), carry.CarriedPortrait))
	x.Equal(1, lines(t, s, fay.GetId(), carry.CarriedPortrait))

	// As if stopped between the two: the column back, and their values in it.
	earlier(t, s)
	old(t, s, "alice", oldPortrait(t, alice))
	old(t, s, "fay", `{}`)
	did, err := carry.Carry(ctx, carry.Plane{Db: s.Db, Dialect: s.Dialect, Ent: s.Ent, Files: s.Assets, Contents: s.Contents()})
	x.NoError(err)
	x.Equal(carry.Carried{Pictures: 1, Emptied: 1, Dropped: true}, did)
	x.Equal(1, lines(t, s, v.GetId(), carry.CarriedPortrait), "a row already carried was written again")
	x.Equal(1, lines(t, s, fay.GetId(), carry.CarriedPortrait), "a picture already taken away was written again")
	x.NoError(cli.Cmd(&c).Run(ctx, []string{"trail", "rows"}))
}

// TestAValueThatIsNoPictureKeepsTheColumn: a value in the old column that
// cannot be read as a picture is left, and so is the column; the carry is
// unfinished, runs again at the next migration, and widens the roles again,
// so a role narrowed meanwhile is given `Portrait` once more. Resolved by
// writing `{}` (no picture) or a picture into it, the next migration writes
// the row, records it, and drops the column.
func TestAValueThatIsNoPictureKeepsTheColumn(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, c := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: tn.GetId()}.Build()
	carol, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: "carol"}.Build())
	x.NoError(err)
	r, err := s.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{Tenant: at, Alias: "gets", Methods: []string{app.HolderService_Get_FullMethodName}}.Build())
	x.NoError(err)

	earlier(t, s)
	old(t, s, "carol", `{"renditions":1}`)
	x.NoError(cli.Migrate(ctx, s))
	x.True(hasOld(t, s), "the column went with a value in it")
	v, there := stillOld(t, s, "carol")
	x.True(there, "a value that is not a picture was dropped")
	x.JSONEq(`{"renditions":1}`, v, "PostgreSQL keeps JSON in its own spelling")
	x.Contains(methodsOf(t, s, r.GetId()), app.HolderService_Portrait_FullMethodName)

	_, err = s.Ungated.Role().Narrow(ctx, app.RoleNarrowRequest_builder{Ref: app.RoleRef_builder{Id: r.GetId()}.Build(), Methods: []string{app.HolderService_Portrait_FullMethodName}}.Build())
	x.NoError(err)
	x.NoError(cli.Migrate(ctx, s))
	x.Contains(methodsOf(t, s, r.GetId()), app.HolderService_Portrait_FullMethodName, "an unfinished carry did not widen again")

	// Resolved as no picture: carried, recorded, and the column dropped.
	old(t, s, "carol", `{}`)
	x.NoError(cli.Migrate(ctx, s))
	x.False(hasOld(t, s), "the column stayed once the value was resolved")
	x.Equal(1, lines(t, s, carol.GetId(), carry.CarriedPortrait), "the row resolved is not on the trail")
	x.NoError(cli.Cmd(&c).Run(ctx, []string{"trail", "rows"}))
}

// TestWhatARollbackWroteIsCarriedAtThePromotion: an earlier build run again
// over a migrated database makes the old column again, and what it wrote
// meanwhile is carried at the next migration: a picture chosen replaces the
// carried one, a picture taken away is taken away, the files of each are
// erased once it is written, and somebody forgotten keeps no file.
func TestWhatARollbackWroteIsCarriedAtThePromotion(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, c := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: tn.GetId()}.Build()
	ids := map[string][]byte{}
	for _, alias := range []string{"alice", "bob"} {
		v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: alias}.Build())
		x.NoError(err)
		ids[alias] = v.GetId()
	}

	// Promoted once: both pictures carried, the column gone.
	earlier(t, s)
	old(t, s, "alice", oldPortrait(t, renditionOf(t, 128)))
	old(t, s, "bob", oldPortrait(t, renditionOf(t, 120)))
	x.NoError(cli.Migrate(ctx, s))
	x.False(hasOld(t, s))
	was := map[string]string{}
	for alias, id := range ids {
		v, err := s.Ent.Holder.Get(ctx, pdid.Id(id).Uuid())
		x.NoError(err)
		was[alias] = v.PortraitSmall.GetRef().GetDigest()
		x.NotEmpty(was[alias])
	}

	// Rolled back: the earlier build makes its column again, and alice
	// chooses another picture there while bob's is taken away.
	earlier(t, s)
	chosen := renditionOf(t, 100)
	old(t, s, "alice", oldPortrait(t, chosen))
	old(t, s, "bob", `{"renditions":[]}`)

	// Promoted again.
	x.NoError(cli.Migrate(ctx, s))
	small, large := pictureOf(t, s, ids["alice"])
	x.Equal(chosen, small, "a picture chosen during the rollback is not the one kept")
	x.Equal(chosen, large)
	bob, err := s.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: ids["bob"]}.Build()}.Build())
	x.NoError(err)
	x.False(bob.GetPortraitSmall().HasRef() || bob.GetPortraitLarge().HasRef(), "a picture taken away during the rollback came back")
	// And the files the first promotion carried are erased, as a picture
	// replaced or taken away is wherever it is written.
	for alias, d := range was {
		_, _, _, err := s.Assets.Open(ctx, pdid.Id(tn.GetId()), d)
		x.Equal(codes.NotFound, status.Code(err), "%s's picture carried first is still in the store: %v", alias, err)
	}
	x.False(hasOld(t, s))
	x.NoError(cli.Cmd(&c).Run(ctx, []string{"trail", "rows"}))
}

// TestSomebodyErasedAndNotForgottenHasTheirPictureCarried: a person erased
// whom nobody has forgotten is a row still, their picture with it, and the
// servers would not write it. The migration carries it as it carries
// anybody's: the file in their tenant's store, the row referring to it at
// both sizes, one line of the trail, and nothing `trail rows` finds.
func TestSomebodyErasedAndNotForgottenHasTheirPictureCarried(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, c := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: tn.GetId()}.Build()
	v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: "alice"}.Build())
	x.NoError(err)
	_, err = s.Ungated.Holder().Erase(ctx, app.HolderRef_builder{Id: v.GetId()}.Build())
	x.NoError(err)

	earlier(t, s)
	alice := renditionOf(t, 128)
	_, err = s.Db.ExecContext(ctx, q(s, `UPDATE holder SET portrait = ? WHERE id = ?`), oldPortrait(t, alice), pdid.Id(v.GetId()).Uuid())
	x.NoError(err)

	x.NoError(cli.Migrate(ctx, s))
	x.False(hasOld(t, s), "the old column is still there: her picture was not carried")

	row, err := s.Ent.Holder.Get(ctx, pdid.Id(v.GetId()).Uuid())
	x.NoError(err)
	x.NotNil(row.DateErased, "she is erased still")
	x.NotEmpty(row.PortraitSmall.GetRef().GetDigest(), "the row refers to no picture")
	x.Equal(row.PortraitSmall.GetRef().GetDigest(), row.PortraitLarge.GetRef().GetDigest())
	f, _, _, err := s.Assets.Open(ctx, pdid.Id(tn.GetId()), row.PortraitSmall.GetRef().GetDigest())
	x.NoError(err, "the row refers to no file of her tenant's")
	defer f.Close()
	kept, err := io.ReadAll(f)
	x.NoError(err)
	x.Equal(alice, kept, "what was carried is not what the old column held")

	x.Equal(1, lines(t, s, v.GetId(), carry.CarriedPortrait))
	x.NoError(cli.Cmd(&c).Run(ctx, []string{"trail", "rows"}))
}
