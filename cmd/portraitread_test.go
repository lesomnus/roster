package cmd_test

import (
	"bytes"
	"context"
	"image/jpeg"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent/access"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

const portraitMethod = "/roster.HolderService/Portrait"

// sideOf is the side of the square JPEG `b` is.
func sideOf(t *testing.T, b []byte) int {
	t.Helper()
	m, err := jpeg.Decode(bytes.NewReader(b))
	require.NoError(t, err)
	require.Equal(t, m.Bounds().Dx(), m.Bounds().Dy())

	return m.Bounds().Dx()
}

// TestAPictureIsReadByACallOfItsOwn: a row carries two references to files
// and no bytes, and `HolderService/Portrait` answers the bytes -- to whoever
// sees the person, asked of its own name.
func TestAPictureIsReadByACallOfItsOwn(t *testing.T) {
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	dana := b.holder(t, ctx, b.Contoso, "dana")
	v := b.portrayed(t, ctx, dana, 300)
	ask := func(as context.Context, who pdid.Id, size app.PortraitSize) (*app.HolderPortraitResponse, error) {
		return c.Portrait(as, app.HolderPortraitRequest_builder{
			Ref:  app.HolderRef_builder{Id: who.Bytes()}.Build(),
			Size: size,
		}.Build())
	}

	t.Run("the row carries two digests and the store has the files in their tenant", func(t *testing.T) {
		x := require.New(t)
		for _, a := range []string{v.GetPortraitSmall().GetRef().GetDigest(), v.GetPortraitLarge().GetRef().GetDigest()} {
			x.NotEmpty(a)
			f, _, _, err := b.Assets.Open(ctx, b.Contoso, a)
			x.NoError(err, "the file is not in the person's tenant")
			f.Close()
			_, _, _, err = b.Assets.Open(ctx, b.Fabrikam, a)
			x.Equal(codes.NotFound, status.Code(err), "the file is in another tenant too")
		}
		x.NotEqual(v.GetPortraitSmall().GetRef().GetDigest(), v.GetPortraitLarge().GetRef().GetDigest())
	})

	t.Run("each size, to somebody who holds it", func(t *testing.T) {
		x := require.New(t)
		as := asOverTheWire(ctx, b.grantee(t, ctx, "faces", getHolder, portraitMethod))

		for size, want := range map[app.PortraitSize]struct {
			side   int
			digest string
		}{
			app.PortraitSize_PORTRAIT_SIZE_UNSPECIFIED: {portrait.Small, v.GetPortraitSmall().GetRef().GetDigest()},
			app.PortraitSize_PORTRAIT_SIZE_SMALL:       {portrait.Small, v.GetPortraitSmall().GetRef().GetDigest()},
			app.PortraitSize_PORTRAIT_SIZE_LARGE:       {300, v.GetPortraitLarge().GetRef().GetDigest()},
		} {
			res, err := ask(as, dana, size)
			x.NoError(err, "%v", size)
			x.Equal("image/jpeg", res.GetMediaType())
			x.Equal(want.digest, res.GetDigest())
			x.Equal(want.side, sideOf(t, res.GetImage()), "%v", size)
		}

		// Nobody they cannot see: as `Get` answers.
		other := b.holder(t, ctx, b.Fabrikam, "other")
		b.portrayed(t, ctx, other, 100)
		_, err := ask(as, other, app.PortraitSize_PORTRAIT_SIZE_SMALL)
		_, gerr := c.Get(as, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: other.Bytes()}.Build()}.Build())
		x.Error(gerr)
		x.Equal(status.Code(gerr), status.Code(err), "answered otherwise than Get is: %v", err)

		// Somebody with no picture.
		erin := b.holder(t, ctx, b.Contoso, "erin")
		_, err = ask(as, erin, app.PortraitSize_PORTRAIT_SIZE_SMALL)
		x.Equal(codes.NotFound, status.Code(err), "%v", err)
	})

	// Refused as roster refuses a call about somebody the caller may not ask
	// about: they are not there to be asked about (`NotFound`), as `Update`
	// of somebody else's row is to somebody who holds only their own.
	t.Run("and not to somebody who holds Get alone", func(t *testing.T) {
		x := require.New(t)
		as := asOverTheWire(ctx, b.grantee(t, ctx, "rows", getHolder))

		_, err := c.Get(as, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: dana.Bytes()}.Build()}.Build())
		x.NoError(err)
		_, err = ask(as, dana, app.PortraitSize_PORTRAIT_SIZE_SMALL)
		x.Equal(codes.NotFound, status.Code(err), "%v", err)
	})

	t.Run("a person their own, with no role", func(t *testing.T) {
		x := require.New(t)
		res, err := ask(asOverTheWire(ctx, dana), dana, app.PortraitSize_PORTRAIT_SIZE_LARGE)
		x.NoError(err)
		x.Equal(300, sideOf(t, res.GetImage()))
	})

	t.Run("on the access record, naming the person", func(t *testing.T) {
		x := require.New(t)
		x.NoError(b.Access.Flush(ctx))
		rs, err := b.Ent.Access.Query().Where(access.ActionEQ(portraitMethod), access.KindEQ("read")).All(ctx)
		x.NoError(err)
		seen := 0
		for _, r := range rs {
			if slices.ContainsFunc(r.Subjects, func(v []byte) bool { return bytes.Equal(v, dana.Bytes()) }) {
				seen++
				x.Equal(b.Contoso.Uuid(), r.TenantId)
			}
		}
		x.NotZero(seen, "a picture answered left no row naming whose it is")
	})
}

// TestAPictureWhoseFileIsGoneIsNoPicture: a row that refers to a file the
// store does not have -- a database restored without its files -- answers
// `NotFound`, and says so on the log for an operator.
func TestAPictureWhoseFileIsGoneIsNoPicture(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	c := app.NewHolderServiceClient(served(t, b.Server))
	v := b.portrayed(t, ctx, b.ContosoUser, 64)

	_, err := b.Db.ExecContext(ctx, "DELETE FROM flob_ref")
	x.NoError(err)

	_, err = c.Portrait(asOverTheWire(ctx, b.ContosoUser), app.HolderPortraitRequest_builder{
		Ref: app.HolderRef_builder{Id: v.GetId()}.Build(),
	}.Build())
	x.Equal(codes.NotFound, status.Code(err), "%v", err)
}
