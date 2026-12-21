package cmd_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image/color"
	"log/slog"
	"slices"
	"testing"

	"github.com/lesomnus/flob"
	"github.com/lesomnus/otx/log"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/server/portrait"

	app "github.com/lesomnus/roster/rstr"
)

// kept is whether the store of `b`'s data plane holds the file `digest` of
// `tenant`.
func (b *built) kept(t *testing.T, ctx context.Context, tenant pdid.Id, digest string) bool {
	t.Helper()

	f, _, _, err := b.Assets.Open(ctx, tenant, digest)
	if status.Code(err) == codes.NotFound {
		return false
	}
	require.NoError(t, err)
	f.Close()

	return true
}

// painted gives somebody a picture of `side` pixels in `c`, as an
// administrator would, and answers their row: [built.portrayed] in a colour of
// the caller's, since two sides of one image are one small file.
func (b *built) painted(t *testing.T, ctx context.Context, who pdid.Id, side int, c color.Color) *app.Holder {
	t.Helper()
	x := require.New(t)
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()

	v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	v, err = b.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
		Ref: ref, DateUpdated: v.GetDateUpdated(), Image: face(t, side, c),
	}.Build())
	x.NoError(err)

	return v
}

// filesOf is the digests a row's picture refers to, each once.
func filesOf(v *app.Holder) []string {
	out := []string{}
	for _, a := range []string{v.GetPortraitSmall().GetRef().GetDigest(), v.GetPortraitLarge().GetRef().GetDigest()} {
		if a != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}

	return out
}

// TestAPictureReplacedIsErasedWhereItIsWritten: a picture replaced was a file
// no row referred to, left for payday's files' pass to take a hold later. That
// pass is gone from payday (payday#447): nothing removes a file nothing
// refers to, so every picture a person ever had would stay in the store, and
// forgetting them would erase only the one their row named that day. The
// write that replaces a picture erases what the row referred to before it,
// once it is done, and leaves what it refers to now.
func TestAPictureReplacedIsErasedWhereItIsWritten(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	first := filesOf(b.portrayed(t, ctx, b.ContosoUser, 300))
	x.Len(first, 2, "a picture of 300 is two files")
	now := filesOf(b.painted(t, ctx, b.ContosoUser, 200, color.White))
	x.Len(now, 2)

	for _, d := range first {
		x.NotContains(now, d)
		x.False(b.kept(t, ctx, b.Contoso, d), "a file of the picture replaced is still in the store")
	}
	for _, d := range now {
		x.True(b.kept(t, ctx, b.Contoso, d), "a file of the picture written is not in the store")
	}
}

// TestAPictureTakenAwayIsErasedWhereItIsTakenAway: a picture taken away --
// by `Portray` with no image, or by a profile naming another picture, which
// takes the portrait with it -- is files no row refers to, which nothing
// takes now but the write that took it away.
func TestAPictureTakenAwayIsErasedWhereItIsTakenAway(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()
	read := func() *app.Holder {
		v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)

		return v
	}

	t.Run("by Portray", func(t *testing.T) {
		x := require.New(t)
		was := filesOf(b.portrayed(t, ctx, b.ContosoUser, 300))
		x.NotEmpty(was)

		_, err := b.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref, DateUpdated: read().GetDateUpdated()}.Build())
		x.NoError(err)
		for _, d := range was {
			x.False(b.kept(t, ctx, b.Contoso, d), "a file of the picture taken away is still in the store")
		}
	})

	t.Run("by a profile naming another picture", func(t *testing.T) {
		x := require.New(t)
		was := filesOf(b.portrayed(t, ctx, b.ContosoUser, 300))
		x.NotEmpty(was)

		_, err := b.Ungated.Holder().Update(ctx, app.HolderUpdateRequest_builder{
			Ref:         ref,
			Profile:     app.Profile_builder{Picture: "https://example.com/somebody.jpg"}.Build(),
			DateUpdated: read().GetDateUpdated(),
		}.Build())
		x.NoError(err)
		x.Empty(filesOf(read()))
		for _, d := range was {
			x.False(b.kept(t, ctx, b.Contoso, d), "a file of the portrait the profile took away is still in the store")
		}
	})
}

// TestOnePictureOfTwoPeopleStaysWithTheOneWhoKeepsIt: two people of one
// tenant given the same image refer to the same files, since a file is kept
// by its digest. One of them choosing another picture erases nothing the
// other still refers to: the erase passes over a digest a row still names.
func TestOnePictureOfTwoPeopleStaysWithTheOneWhoKeepsIt(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	other := b.holder(t, ctx, b.Contoso, "twin")

	shared := filesOf(b.portrayed(t, ctx, b.ContosoUser, 300))
	x.Equal(shared, filesOf(b.portrayed(t, ctx, other, 300)), "one image is not one pair of files")

	b.painted(t, ctx, b.ContosoUser, 200, color.White)
	for _, d := range shared {
		x.True(b.kept(t, ctx, b.Contoso, d), "a file another person's picture refers to was erased")
	}

	res, err := b.Ungated.Holder().Portrait(ctx, app.HolderPortraitRequest_builder{
		Ref: app.HolderRef_builder{Id: other.Bytes()}.Build(), Size: app.PortraitSize_PORTRAIT_SIZE_LARGE,
	}.Build())
	x.NoError(err, "the other person's picture cannot be read")
	x.Equal(300, sideOf(t, res.GetImage()))
}

// TestOnePictureOfPeopleOfTwoTenantsIsKeptByEach: a file is a row's only
// when its bytes were sent for the row's tenant (payday's files, since
// payday#514), and roster sends a picture's bytes for the tenant of the person
// it is of. So a person of one tenant and a person of another given the same
// image each keep it in their own tenant's namespace, each read it back, and
// one of them choosing another picture erases nothing of the other's.
func TestOnePictureOfPeopleOfTwoTenantsIsKeptByEach(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	other := b.holder(t, ctx, b.Fabrikam, "twin")
	read := func(who pdid.Id) *app.HolderPortraitResponse {
		res, err := b.Ungated.Holder().Portrait(ctx, app.HolderPortraitRequest_builder{
			Ref: app.HolderRef_builder{Id: who.Bytes()}.Build(), Size: app.PortraitSize_PORTRAIT_SIZE_LARGE,
		}.Build())
		x.NoError(err)

		return res
	}

	shared := filesOf(b.portrayed(t, ctx, b.ContosoUser, 300))
	x.Equal(shared, filesOf(b.portrayed(t, ctx, other, 300)), "one image is not one pair of files")
	for _, d := range shared {
		x.True(b.kept(t, ctx, b.Contoso, d), "a file of the picture is not in the first tenant's namespace")
		x.True(b.kept(t, ctx, b.Fabrikam, d), "a file of the picture is not in the second tenant's namespace")
	}
	x.Equal(300, sideOf(t, read(b.ContosoUser).GetImage()))
	x.Equal(300, sideOf(t, read(other).GetImage()))

	b.painted(t, ctx, b.ContosoUser, 200, color.White)
	for _, d := range shared {
		x.False(b.kept(t, ctx, b.Contoso, d), "a file of the picture replaced is still in its tenant's namespace")
		x.True(b.kept(t, ctx, b.Fabrikam, d), "a file of another tenant's person's picture was erased")
	}
	x.Equal(300, sideOf(t, read(other).GetImage()), "the other tenant's person's picture cannot be read")
}

// TestAWriteOfAPictureThatIsRefusedErasesNothing: the erase is after the
// write, never before it and never instead of it, so a write that does not
// happen leaves the picture the person has where it is.
func TestAWriteOfAPictureThatIsRefusedErasesNothing(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()

	v := b.portrayed(t, ctx, b.ContosoUser, 300)
	was := filesOf(v)
	stale := v.GetDateUpdated()
	v = b.painted(t, ctx, b.ContosoUser, 200, color.White)
	now := filesOf(v)

	// Refused once its image was rendered and kept: the row had moved.
	_, err := b.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
		Ref: ref, DateUpdated: stale, Image: face(t, 100, color.Black),
	}.Build())
	x.Error(err, "written against a row that had moved")
	// And taking it away, refused the same way.
	_, err = b.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref, DateUpdated: stale}.Build())
	x.Error(err)
	// An image that is none.
	_, err = b.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
		Ref: ref, DateUpdated: v.GetDateUpdated(), Image: []byte("GIF89a, or so it says"),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err))
	// A profile naming a picture that is not one.
	_, err = b.Ungated.Holder().Update(ctx, app.HolderUpdateRequest_builder{
		Ref: ref, Profile: app.Profile_builder{Picture: "javascript:alert(1)"}.Build(), DateUpdated: v.GetDateUpdated(),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err))

	for _, d := range now {
		x.True(b.kept(t, ctx, b.Contoso, d), "a refused write erased the picture the row refers to")
	}
	for _, d := range was {
		x.False(b.kept(t, ctx, b.Contoso, d))
	}
}

// rendered is the digests the store keeps `image` under once roster has
// rendered it, each once: what a write of it claims.
func rendered(t *testing.T, ctx context.Context, image []byte) []string {
	t.Helper()
	p, err := portrait.Render(ctx, image)
	require.NoError(t, err)

	out := []string{}
	for _, b := range [][]byte{p.Small.JPEG, p.Large.JPEG} {
		sum := sha256.Sum256(b)
		if d := "sha256:" + hex.EncodeToString(sum[:]); !slices.Contains(out, d) {
			out = append(out, d)
		}
	}

	return out
}

// TestAWriteOfAPictureThatFailsLeavesNoFileBehind: a write of a portrait
// puts the picture's files in the store before it writes the row, and one
// refused there -- the row had moved -- left them: a rendering of somebody's
// face that no row refers to, that nothing takes and that no line names. The
// files it claimed and did not write are let go as a picture replaced is,
// passing over a digest a row still refers to, so a refused write of the
// image the row already has erases nothing; the picture the row has stays.
func TestAWriteOfAPictureThatFailsLeavesNoFileBehind(t *testing.T) {
	b, ctx := build(t)
	ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()

	stale := b.portrayed(t, ctx, b.ContosoUser, 300).GetDateUpdated()
	has := filesOf(b.painted(t, ctx, b.ContosoUser, 200, color.White))
	refused := func(t *testing.T, image []byte) {
		t.Helper()
		_, err := b.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{Ref: ref, DateUpdated: stale, Image: image}.Build())
		require.Error(t, err, "written against a row that had moved")
	}

	t.Run("of another image", func(t *testing.T) {
		x := require.New(t)
		image := face(t, 100, color.Black)
		claimed := rendered(t, ctx, image)
		x.NotEmpty(claimed)

		refused(t, image)
		for _, d := range claimed {
			x.NotContains(has, d)
			x.False(b.kept(t, ctx, b.Contoso, d), "a file the refused write claimed is still in the store")
		}
		for _, d := range has {
			x.True(b.kept(t, ctx, b.Contoso, d), "a refused write erased the picture the row refers to")
		}
	})

	t.Run("of the image the row has", func(t *testing.T) {
		x := require.New(t)
		image := face(t, 200, color.White)
		x.Equal(has, rendered(t, ctx, image))

		refused(t, image)
		for _, d := range has {
			x.True(b.kept(t, ctx, b.Contoso, d), "a refused write of the picture the row has erased it")
		}
	})
}

// unerasing is stores whose every erase fails.
type unerasing struct{ flob.Stores }

func (s unerasing) Use(id string) flob.Store { return unerased{s.Stores.Use(id)} }

type unerased struct{ flob.Store }

func (s unerased) Erase(context.Context, flob.Digest) error { return errors.New("the disk said no") }
func (s unerased) Unwrap() flob.Store                       { return s.Store }

// TestAnEraseThatFailsFailsNotTheWrite: the person's picture is what they
// chose whether or not the old files went, so an erase that fails leaves the
// write as it was answered. What it left is said at ERROR with the tenant and
// the digests, because there is no pass behind it any more to take them.
func TestAnEraseThatFailsFailsNotTheWrite(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.AssetStores = unerasing{flob.NewMemStores()} })
	said := &bytes.Buffer{}
	ctx = log.Into(ctx, slog.New(slog.NewJSONHandler(said, nil)))

	was := filesOf(b.portrayed(t, ctx, b.ContosoUser, 300))
	now := filesOf(b.painted(t, ctx, b.ContosoUser, 200, color.White))
	for _, d := range append(slices.Clone(was), now...) {
		x.True(b.kept(t, ctx, b.Contoso, d))
	}

	x.Contains(said.String(), `"level":"ERROR"`)
	x.Contains(said.String(), "nothing takes them")
	x.Contains(said.String(), b.Contoso.String(), "the line names no tenant")
	for _, d := range was {
		x.Contains(said.String(), d, "the line names no digest it left")
	}
}

// TestServeRunsNoLoopOverTheFiles: payday took its files' pass out, and the
// loop roster ran it as, `roster.assets`, with it. Neither plane names one.
func TestServeRunsNoLoopOverTheFiles(t *testing.T) {
	x := require.New(t)
	s, _, _ := adminDeployment(t, nil)

	for _, name := range append(loops(s.Spin), loops(s.Control.Spin)...) {
		x.NotContains(name, "assets", "a loop over the files")
	}
	x.Contains(loops(s.Spin), "roster.tenants", "the loops were not read")
}

// TestAFileThatSaysAssetsHoldDoesNotStart: `assets.hold` and `assets.every`
// were how long a file nothing referred to waited, and how often the pass
// looked. Both went with the pass, and a file that still says one is refused
// by payday's loader as a key nothing reads, naming it, rather than started as
// though files still went.
func TestAFileThatSaysAssetsHoldDoesNotStart(t *testing.T) {
	for key, file := range map[string]string{
		"assets.hold":  "assets:\n  hold: 24h\n",
		"assets.every": "assets:\n  every: 1h\n",
	} {
		t.Run(key, func(t *testing.T) {
			err := elsewhereRun(t, file, "serve")
			require.Error(t, err)
			require.Contains(t, err.Error(), key)
			require.Contains(t, err.Error(), "nothing reads this key")
		})
	}
}
