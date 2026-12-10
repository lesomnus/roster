package cmd_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// TestAReplacedPictureIsTakenByThePassAndTheCurrentOneIsNot: nothing is erased
// where a picture is written. A picture replaced, or taken away, is a file no
// row refers to, and the files' pass takes it once it has waited out the hold
// (`assets.hold`); the file a row still refers to it leaves.
func TestAReplacedPictureIsTakenByThePassAndTheCurrentOneIsNot(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.Assets.Hold = time.Nanosecond })

	first := b.portrayed(t, ctx, b.ContosoUser, 64).GetPortraitSmall().GetRef().GetDigest()
	now := b.portrayed(t, ctx, b.ContosoUser, 100).GetPortraitSmall().GetRef().GetDigest()
	x.NotEqual(first, now)

	kept := func(digest string) bool {
		t.Helper()
		f, _, _, err := b.Assets.Open(ctx, b.Contoso, digest)
		if status.Code(err) == codes.NotFound {
			return false
		}
		x.NoError(err)
		f.Close()

		return true
	}
	x.True(kept(first), "the replaced file was erased where the picture was written")

	// Two passes: the first finds the file nobody refers to and lets it go,
	// the second erases it once it has waited the hold out.
	for range 2 {
		_, err := pd.AssetTidy(ctx, b.Ent, b.Assets)
		x.NoError(err)
		time.Sleep(time.Millisecond)
	}
	x.False(kept(first), "the pass left a file no row refers to")
	x.True(kept(now), "the pass took the file the row refers to")

	// A picture taken away is the same: an empty asset refers to nothing.
	v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()}.Build())
	x.NoError(err)
	_, err = b.Ungated.Holder().Portray(ctx, app.HolderPortrayRequest_builder{
		Ref: app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build(), DateUpdated: v.GetDateUpdated(),
	}.Build())
	x.NoError(err)
	for range 2 {
		_, err := pd.AssetTidy(ctx, b.Ent, b.Assets)
		x.NoError(err)
		time.Sleep(time.Millisecond)
	}
	x.False(kept(now), "the pass left the file of a picture taken away")
}
