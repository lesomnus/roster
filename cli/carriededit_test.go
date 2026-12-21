package cli_test

import (
	"bytes"
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/otx/log"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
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

// uploaded is `b` kept in `tenant`'s store and claimed, named `name`, as a
// build's write of a picture keeps its files.
func uploaded(t *testing.T, ctx context.Context, s *cmd.Server, tenant pdid.Id, b []byte, name string) *pdpb.Asset {
	t.Helper()
	up, _, err := s.Assets.Upload(ctx, tenant, bytes.NewReader(b))
	require.NoError(t, err)
	up.SetName(name)
	up.SetMediaType("image/jpeg")
	a, err := s.Assets.Claim(ctx, tenant, up)
	require.NoError(t, err)

	return a
}

// earlierWrote is what a build that knows no edits writes of `who`'s
// picture: the old field `column` set to `a` -- an empty asset for a picture
// taken away -- and the edit beside it left as it was. By SQL, as the
// database such a build wrote has it.
func earlierWrote(t *testing.T, s *cmd.Server, who []byte, column string, a *pdpb.Asset) {
	t.Helper()
	v, err := protojson.Marshal(a)
	require.NoError(t, err)
	_, err = s.Db.ExecContext(t.Context(), q(s, `UPDATE holder SET `+column+` = ? WHERE id = ?`), string(v), pdid.Id(who).Uuid())
	require.NoError(t, err)
}

// kept is whether `tenant`'s store holds the file `digest`.
func keptIn(t *testing.T, ctx context.Context, s *cmd.Server, tenant pdid.Id, digest string) bool {
	t.Helper()
	f, _, _, err := s.Assets.Open(ctx, tenant, digest)
	if status.Code(err) == codes.NotFound {
		return false
	}
	require.NoError(t, err)
	f.Close()

	return true
}

// filesOfEdit is every digest an edit refers to: its original and variants.
func filesOfEdit(e *pdpb.EditableImage) []string {
	out := []string{}
	if d := e.GetOriginal().GetFile().GetRef().GetDigest(); d != "" {
		out = append(out, d)
	}
	for _, v := range e.GetVariants() {
		out = append(out, v.GetFile().GetRef().GetDigest())
	}

	return out
}

// pictured is somebody in a tenant of their own with a portrait and a banner
// this build kept, an original beside each: their row, and the tenant.
func pictured(t *testing.T, ctx context.Context, s *cmd.Server, tenant []byte, alias string, image []byte) *app.Holder {
	t.Helper()
	x := require.New(t)
	v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: app.TenantRef_builder{Id: tenant}.Build(), Alias: alias}.Build())
	x.NoError(err)
	ref := app.HolderRef_builder{Id: v.GetId()}.Build()
	v, err = s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref, DateUpdated: v.GetDateUpdated(), Image: image}.Build())
	x.NoError(err)
	v, err = s.Ungated.Holder().ChangeBanner(ctx, app.HolderChangeBannerRequest_builder{Ref: ref, DateUpdated: v.GetDateUpdated(), Image: image}.Build())
	x.NoError(err)
	x.True(v.GetPortraitImage().HasOriginal() && v.GetBannerImage().HasOriginal())

	return v
}

// TestAnEditAnEarlierBuildLeftStaleIsCarriedAgainFromTheOldFields: a build
// that knows no edits, run over this one's database, gives somebody another
// picture -- the old fields another picture's files -- and leaves the edit
// beside them the picture before. The old fields are right: the migration
// writes the edit again of their files at the sizes they are, with no
// original and no crop, and erases the stale edit's files, so `Original` has
// nothing to answer and a new crop asks for the image. Run again, it writes
// nothing.
func TestAnEditAnEarlierBuildLeftStaleIsCarriedAgainFromTheOldFields(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, _ := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	tenant := pdid.Id(tn.GetId())
	was := pictured(t, ctx, s, tn.GetId(), "alice", renditionOf(t, 600))
	stale := append(filesOfEdit(was.GetPortraitImage()), filesOfEdit(was.GetBannerImage())...)

	small := uploaded(t, ctx, s, tenant, renditionOf(t, 96), "portrait.jpg")
	large := uploaded(t, ctx, s, tenant, renditionOf(t, 200), "portrait.jpg")
	wide := uploaded(t, ctx, s, tenant, renditionOf(t, 150), "banner.jpg")
	earlierWrote(t, s, was.GetId(), "portrait_small", small)
	earlierWrote(t, s, was.GetId(), "portrait_large", large)
	earlierWrote(t, s, was.GetId(), "banner", wide)

	did := carryOnce(t, ctx, s)
	x.Equal(1, did.Recarried)
	x.Zero(did.Images)

	got := pictures(t, s, was.GetId())
	variants := func(e *pdpb.EditableImage) [][]any {
		out := [][]any{}
		for _, i := range e.GetVariants() {
			out = append(out, []any{i.GetFile().GetRef().GetDigest(), i.GetWidth(), i.GetHeight()})
		}
		return out
	}
	x.Equal([][]any{
		{small.GetRef().GetDigest(), uint32(96), uint32(96)},
		{large.GetRef().GetDigest(), uint32(200), uint32(200)},
	}, variants(got.GetPortraitImage()))
	x.Equal([][]any{{wide.GetRef().GetDigest(), uint32(150), uint32(150)}}, variants(got.GetBannerImage()))
	for _, e := range []*pdpb.EditableImage{got.GetPortraitImage(), got.GetBannerImage()} {
		x.False(e.HasOriginal(), "the stale original is still the edit's")
		x.False(e.HasCrop(), "the stale crop is still the edit's")
	}
	for _, d := range stale {
		x.False(keptIn(t, ctx, s, tenant, d), "a file of the stale edit is still in the store")
	}
	for _, a := range []*pdpb.Asset{small, large, wide} {
		x.True(keptIn(t, ctx, s, tenant, a.GetRef().GetDigest()), "a file the old fields refer to was erased")
	}
	x.Equal(1, lines(t, s, was.GetId(), carry.CarriedImage))

	ref := app.HolderRef_builder{Id: was.GetId()}.Build()
	for _, picture := range []app.HolderPicture{app.HolderPicture_HOLDER_PICTURE_PORTRAIT, app.HolderPicture_HOLDER_PICTURE_BANNER} {
		_, err = s.Ungated.Holder().Original(ctx, app.HolderOriginalRequest_builder{Ref: ref, Picture: picture}.Build())
		x.Equal(codes.NotFound, status.Code(err), "%v: %v", picture, err)
	}
	_, err = s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
		Ref: ref, DateUpdated: got.GetDateUpdated(), Crop: pdpb.ImageCrop_builder{Left: 0.25}.Build(),
	}.Build())
	x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	x.Contains(status.Convert(err).Message(), "send the image")

	x.Equal(carry.Carried{}, carryOnce(t, ctx, s), "a second run wrote something")
}

// TestAnEditOfAPictureAnEarlierBuildTookAwayIsWrittenEmpty: the old fields
// emptied by a build that knows no edits, the edit left; it is written an
// empty edit, not null, and its files are erased.
func TestAnEditOfAPictureAnEarlierBuildTookAwayIsWrittenEmpty(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, _ := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	tenant := pdid.Id(tn.GetId())
	was := pictured(t, ctx, s, tn.GetId(), "alice", renditionOf(t, 600))
	stale := append(filesOfEdit(was.GetPortraitImage()), filesOfEdit(was.GetBannerImage())...)

	for _, column := range []string{"portrait_small", "portrait_large", "banner"} {
		earlierWrote(t, s, was.GetId(), column, &pdpb.Asset{})
	}

	did := carryOnce(t, ctx, s)
	x.Equal(1, did.Recarried)
	slices.Sort(stale)
	x.Equal(len(slices.Compact(stale)), did.Files, "the portrait's original and the banner's are one file")

	got := pictures(t, s, was.GetId())
	for _, e := range []*pdpb.EditableImage{got.GetPortraitImage(), got.GetBannerImage()} {
		x.NotNil(e, "a picture taken away is carried as no edit")
		x.True(proto.Equal(&pdpb.EditableImage{}, e), "%v", e)
	}
	for _, d := range stale {
		x.False(keptIn(t, ctx, s, tenant, d), "a file of the stale edit is still in the store")
	}
	x.Equal(carry.Carried{}, carryOnce(t, ctx, s), "a second run wrote something")
}

// TestAFileOfAStaleEditAnotherRowRefersToIsNotErased: two people of a
// tenant with one image are one set of files; the edit of the one whose
// picture an earlier build took away is carried again, and the files the
// other's edit refers to stay.
func TestAFileOfAStaleEditAnotherRowRefersToIsNotErased(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, _ := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	tenant := pdid.Id(tn.GetId())
	alice := pictured(t, ctx, s, tn.GetId(), "alice", renditionOf(t, 600))
	bob := pictured(t, ctx, s, tn.GetId(), "bob", renditionOf(t, 600))
	shared := filesOfEdit(bob.GetPortraitImage())
	x.Equal(filesOfEdit(alice.GetPortraitImage()), shared, "one image is not one set of files")

	earlierWrote(t, s, alice.GetId(), "portrait_small", &pdpb.Asset{})
	earlierWrote(t, s, alice.GetId(), "portrait_large", &pdpb.Asset{})

	did := carryOnce(t, ctx, s)
	x.Equal(1, did.Recarried)
	x.Zero(did.Files)
	x.Empty(pictures(t, s, alice.GetId()).GetPortraitImage().GetVariants())
	for _, d := range shared {
		x.True(keptIn(t, ctx, s, tenant, d), "a file another person's edit refers to was erased")
	}
	x.True(proto.Equal(bob.GetPortraitImage(), pictures(t, s, bob.GetId()).GetPortraitImage()), "the other person's edit was written")
}

// TestEditsInAgreementWithTheirPicturesAreNotWritten: what this build writes
// -- a picture, a crop of it, a banner, a picture taken away -- has edits
// whose variants are the old fields' files, and the migration writes none of
// them, now or when run again.
func TestEditsInAgreementWithTheirPicturesAreNotWritten(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s, _ := keeping(t)

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	alice := pictured(t, ctx, s, tn.GetId(), "alice", renditionOf(t, 600))
	ref := app.HolderRef_builder{Id: alice.GetId()}.Build()
	_, err = s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
		Ref: ref, DateUpdated: alice.GetDateUpdated(), Crop: pdpb.ImageCrop_builder{Left: 0.25, Rotation: 30}.Build(),
	}.Build())
	x.NoError(err)
	bob := pictured(t, ctx, s, tn.GetId(), "bob", renditionOf(t, 64))
	_, err = s.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: app.HolderRef_builder{Id: bob.GetId()}.Build(), DateUpdated: bob.GetDateUpdated()}.Build())
	x.NoError(err)
	held := storeFiles(t, s)

	for range 2 {
		x.Equal(carry.Carried{}, carryOnce(t, ctx, s), "a row in agreement was written")
	}
	x.NoError(cli.Migrate(ctx, s))
	x.Equal(held, storeFiles(t, s))
	for _, who := range [][]byte{alice.GetId(), bob.GetId()} {
		x.Zero(lines(t, s, who, carry.CarriedImage))
	}
}

// TestAFileWhoseBytesAreNotAPictureIsCarriedAtSizeZero: a file the store has
// whose header is no picture's does not stop the migration: it is carried at
// a size not known, said at WARN as that, and counted.
func TestAFileWhoseBytesAreNotAPictureIsCarriedAtSizeZero(t *testing.T) {
	x := require.New(t)
	s, _ := keeping(t)
	said := &bytes.Buffer{}
	ctx := log.Into(t.Context(), slog.New(slog.NewJSONHandler(said, nil)))

	tn, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
	x.NoError(err)
	tenant := pdid.Id(tn.GetId())
	v, err := s.Ungated.Holder().Add(ctx, app.HolderAddRequest_builder{Tenant: app.TenantRef_builder{Id: tn.GetId()}.Build(), Alias: "alice"}.Build())
	x.NoError(err)
	junk := uploaded(t, ctx, s, tenant, []byte("this is no picture's header, and no picture"), "banner.jpg")
	earlierWrote(t, s, v.GetId(), "banner", junk)

	did := carryOnce(t, ctx, s)
	x.Equal(1, did.Images)
	x.Equal(1, did.Unmeasured)

	got := pictures(t, s, v.GetId())
	x.Len(got.GetBannerImage().GetVariants(), 1)
	x.Equal(junk.GetRef().GetDigest(), got.GetBannerImage().GetVariants()[0].GetFile().GetRef().GetDigest())
	x.Zero(got.GetBannerImage().GetVariants()[0].GetWidth())
	x.Zero(got.GetBannerImage().GetVariants()[0].GetHeight())

	line := ""
	for l := range strings.Lines(said.String()) {
		if strings.Contains(l, "header is no picture") {
			line = l
		}
	}
	x.NotEmpty(line, "the log does not say the file is no picture: %s", said)
	x.Contains(line, `"level":"WARN"`)
	x.Contains(line, pdid.Id(v.GetId()).String())
	x.Contains(line, junk.GetRef().GetDigest())
}
