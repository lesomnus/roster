package cli_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/lesomnus/otx/log"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/carry"
	"github.com/lesomnus/roster/server/forget"
)

// storeFiles is how many files the plane's store holds, in every tenant.
func storeFiles(t *testing.T, s *cmd.Server) int {
	t.Helper()
	var n int
	require.NoError(t, s.Db.QueryRowContext(t.Context(), `SELECT count(*) FROM flob_ref`).Scan(&n))

	return n
}

// asEarlier is `who`'s row as a build before the edits left it: the old
// picture fields as this one wrote them, and the two edits NULL -- written
// by SQL, as that build's database has them.
func asEarlier(t *testing.T, s *cmd.Server, who []byte) {
	t.Helper()
	_, err := s.Db.ExecContext(t.Context(), q(s, `UPDATE holder SET portrait_image = NULL, banner_image = NULL WHERE id = ?`), pdid.Id(who).Uuid())
	require.NoError(t, err)
}

// pictures is `who`'s row as this build reads it.
func pictures(t *testing.T, s *cmd.Server, who []byte) *app.Holder {
	t.Helper()
	v, err := s.Ungated.Holder().Get(t.Context(), app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: who}.Build()}.Build())
	require.NoError(t, err)

	return v
}

// carryOnce is the carry, run on `s`'s data plane as a migration runs it.
func carryOnce(t *testing.T, ctx context.Context, s *cmd.Server) carry.Carried {
	t.Helper()
	did, err := carry.Carry(ctx, carry.Plane{Db: s.Db, Dialect: s.Dialect, Ent: s.Ent, Files: s.Assets, Contents: s.Contents()})
	require.NoError(t, err)

	return did
}

// TestPicturesAnEarlierBuildKeptAreCarriedIntoEditsWithTheirSizes: a row
// whose picture an earlier build kept as its files alone -- a portrait at two
// sizes, one small enough to be one file, a banner, a picture taken away --
// and whose edits are NULL is carried at the migration: each edit's variants
// the files the old fields refer to, the same assets, ascending by width,
// each with the size its file is; no original and no crop; a picture taken
// away an empty edit. No file is written, and each row is one line of the
// trail, which `trail rows` then finds as it is. Run again, it writes
// nothing.
func TestPicturesAnEarlierBuildKeptAreCarriedIntoEditsWithTheirSizes(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, c := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	at := app.TenantRef_builder{Id: tn.GetId()}.Build()
	people := map[string][]byte{}
	for _, alias := range []string{"alice", "bob", "carol", "dana"} {
		v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: at, Alias: alias}.Build())
		x.NoError(err)
		people[alias] = v.GetId()
	}
	ref := func(alias string) *app.HolderRef { return app.HolderRef_builder{Id: people[alias]}.Build() }

	// alice: a portrait at both sizes and a banner. bob: a portrait one file
	// at both. carol: a picture taken away. dana: nothing.
	_, err = s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref("alice"), DateUpdated: pictures(t, s, people["alice"]).GetDateUpdated(), Image: renditionOf(t, 600)}.Build())
	x.NoError(err)
	_, err = s.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{Ref: ref("alice"), DateUpdated: pictures(t, s, people["alice"]).GetDateUpdated(), Image: renditionOf(t, 300)}.Build())
	x.NoError(err)
	_, err = s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref("bob"), DateUpdated: pictures(t, s, people["bob"]).GetDateUpdated(), Image: renditionOf(t, 100)}.Build())
	x.NoError(err)
	_, err = s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref("carol"), DateUpdated: pictures(t, s, people["carol"]).GetDateUpdated(), Image: renditionOf(t, 100)}.Build())
	x.NoError(err)
	_, err = s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref("carol"), DateUpdated: pictures(t, s, people["carol"]).GetDateUpdated()}.Build())
	x.NoError(err)
	for _, alias := range []string{"alice", "bob", "carol", "dana"} {
		asEarlier(t, s, people[alias])
	}
	alice, bob, carol := pictures(t, s, people["alice"]), pictures(t, s, people["bob"]), pictures(t, s, people["carol"])
	x.False(alice.HasPortraitImage() || alice.HasBannerImage(), "the row is not as an earlier build left it")
	held := storeFiles(t, s)

	x.NoError(cli.Migrate(ctx, s))

	x.Equal(held, storeFiles(t, s), "the carry wrote or erased a file")
	variants := func(v *pdpb.EditableImage) [][]any {
		out := [][]any{}
		for _, i := range v.GetVariants() {
			out = append(out, []any{i.GetFile().GetRef().GetDigest(), i.GetWidth(), i.GetHeight()})
		}
		return out
	}

	got := pictures(t, s, people["alice"])
	x.False(got.GetPortraitImage().HasOriginal(), "a picture an earlier build kept has no original")
	x.False(got.GetPortraitImage().HasCrop())
	x.Equal([][]any{
		{alice.GetPortraitSmall().GetRef().GetDigest(), uint32(128), uint32(128)},
		{alice.GetPortraitLarge().GetRef().GetDigest(), uint32(512), uint32(512)},
	}, variants(got.GetPortraitImage()))
	x.True(proto.Equal(alice.GetPortraitSmall(), got.GetPortraitImage().GetVariants()[0].GetFile()), "a variant is not the asset the old field is")
	x.Equal([][]any{{alice.GetBanner().GetRef().GetDigest(), uint32(300), uint32(300)}}, variants(got.GetBannerImage()))
	x.False(got.GetBannerImage().HasOriginal())

	got = pictures(t, s, people["bob"])
	x.Equal([][]any{{bob.GetPortraitSmall().GetRef().GetDigest(), uint32(100), uint32(100)}}, variants(got.GetPortraitImage()), "one file at both sizes is one variant")
	x.False(got.HasBannerImage(), "a banner nobody had was carried")

	got = pictures(t, s, people["carol"])
	x.False(carol.GetPortraitSmall().HasRef())
	x.True(got.HasPortraitImage(), "a picture taken away is not carried as an empty edit")
	x.Empty(got.GetPortraitImage().GetVariants())

	got = pictures(t, s, people["dana"])
	x.False(got.HasPortraitImage() || got.HasBannerImage(), "somebody with no picture was given an edit")

	for _, alias := range []string{"alice", "bob", "carol"} {
		x.Equal(1, lines(t, s, people[alias], carry.CarriedImage), alias)
	}
	x.Equal(0, lines(t, s, people["dana"], carry.CarriedImage))
	x.NoError(cli.Cmd(&c).Run(ctx, []string{"trail", "rows"}), "a row the carry wrote is not as the trail says")

	// Run again: nothing.
	x.Equal(carry.Carried{}, carryOnce(t, ctx, s), "a second run wrote something")
	x.NoError(cli.Migrate(ctx, s))
	for _, alias := range []string{"alice", "bob", "carol"} {
		x.Equal(1, lines(t, s, people[alias], carry.CarriedImage), "%s was carried twice", alias)
	}
}

// TestAPictureWhoseFileTheStoreLacksIsCarriedAtSizeZero: a file a row
// refers to and the store does not have is carried all the same, at a size
// of zero, which payday reads as not known, and the log says which holder
// and which file.
func TestAPictureWhoseFileTheStoreLacksIsCarriedAtSizeZero(t *testing.T) {
	x := require.New(t)
	s, _ := keeping(t)
	said := &bytes.Buffer{}
	ctx := log.Into(t.Context(), slog.New(slog.NewJSONHandler(said, nil)))

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: app.TenantRef_builder{Id: tn.GetId()}.Build(), Alias: "alice"}.Build())
	x.NoError(err)
	v, err = s.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{Ref: app.HolderRef_builder{Id: v.GetId()}.Build(), DateUpdated: v.GetDateUpdated(), Image: renditionOf(t, 200)}.Build())
	x.NoError(err)
	asEarlier(t, s, v.GetId())
	lost := v.GetBanner().GetRef().GetDigest()
	x.NoError(s.Assets.Erase(ctx, pdid.Id(tn.GetId()), lost))

	did := carryOnce(t, ctx, s)
	x.Equal(1, did.Images)
	x.Equal(1, did.Unmeasured)

	got := pictures(t, s, v.GetId())
	x.Len(got.GetBannerImage().GetVariants(), 1)
	x.Equal(lost, got.GetBannerImage().GetVariants()[0].GetFile().GetRef().GetDigest())
	x.Zero(got.GetBannerImage().GetVariants()[0].GetWidth())
	x.Zero(got.GetBannerImage().GetVariants()[0].GetHeight())

	line := ""
	for l := range strings.Lines(said.String()) {
		if strings.Contains(l, "does not have") {
			line = l
		}
	}
	x.NotEmpty(line, "the log does not say which file the store lacks: %s", said)
	x.Contains(line, `"level":"WARN"`)
	x.Contains(line, pdid.Id(v.GetId()).String())
	x.Contains(line, lost)
}

// TestSomebodyForgottenByAnEarlierBuildKeepsNoEdit: an earlier build that
// forgets somebody blanks the fields it knows, and not the two edits it does
// not; a row it forgot whose edits still refer to files has them cleared at
// the migration and the files erased -- the original among them -- recorded
// as the migration's.
func TestSomebodyForgottenByAnEarlierBuildKeepsNoEdit(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, c := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	tenant := pdid.Id(tn.GetId())
	v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: app.TenantRef_builder{Id: tn.GetId()}.Build(), Alias: "dave"}.Build())
	x.NoError(err)
	who := pdid.Id(v.GetId())
	_, err = s.Ungated.Holder().Erase(ctx, app.HolderRef_builder{Id: v.GetId()}.Build())
	x.NoError(err)
	cs, err := c.Audit.Contents()
	x.NoError(err)
	policy, err := c.Audit.Policy()
	x.NoError(err)
	_, err = forget.Forget(ctx, s.Ent, s.Assets, who, policy, cs, s.Queue)
	x.NoError(err)

	// What a later build kept of him, which the earlier build that forgot
	// him did not know to clear: an original and a variant of each picture.
	file := func(side int, name string) *pdpb.Asset {
		up, _, err := s.Assets.Upload(ctx, tenant, bytes.NewReader(renditionOf(t, side)))
		x.NoError(err)
		up.SetName(name)
		up.SetMediaType("image/jpeg")
		a, err := s.Assets.Claim(ctx, tenant, up)
		x.NoError(err)
		return a
	}
	edit := func(original, variant *pdpb.Asset) *pdpb.EditableImage {
		return pdpb.EditableImage_builder{
			Original: pdpb.Image_builder{File: original, Width: 70, Height: 70}.Build(),
			Variants: []*pdpb.Image{pdpb.Image_builder{File: variant, Width: 60, Height: 60}.Build()},
		}.Build()
	}
	portrait := edit(file(70, "original.jpg"), file(60, "portrait.jpg"))
	banner := edit(file(71, "original.jpg"), file(61, "banner.jpg"))
	x.NoError(s.Ent.Holder.UpdateOneId(who.Uuid()).SetPortraitImage(portrait).SetBannerImage(banner).Exec(bare.TrustAdmission(ctx)))

	did := carryOnce(t, ctx, s)
	x.Equal(1, did.Forgotten)
	x.Equal(4, did.Files)

	row, err := s.Ent.Holder.Get(ctx, who.Uuid())
	x.NoError(err)
	x.Nil(row.PortraitImage, "somebody forgotten still has a portrait")
	x.Nil(row.BannerImage, "somebody forgotten still has a banner")
	for _, e := range []*pdpb.EditableImage{portrait, banner} {
		for _, d := range []string{e.GetOriginal().GetFile().GetRef().GetDigest(), e.GetVariants()[0].GetFile().GetRef().GetDigest()} {
			_, _, _, err := s.Assets.Open(ctx, tenant, d)
			x.Error(err, "a forgotten person's file is still there")
		}
	}
	x.Equal(1, lines(t, s, v.GetId(), carry.ForgottenFiles))

	x.Equal(carry.Carried{}, carryOnce(t, ctx, s), "a second run wrote something")
}
