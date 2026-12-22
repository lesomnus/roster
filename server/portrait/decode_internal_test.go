package portrait

import (
	"image"
	"image/draw"
	"math/rand/v2"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestTheHeaviestVariantIsWithinWhatIsHandedOver: what a read of a variant
// answers is bounded by [MaxBytes], and nothing holds a variant to it when it
// is written. What makes that sound is this: the heaviest file roster can
// render -- noise, with noise for its transparency, at the largest a banner
// is -- is within it (measured, 1.44 MB).
func TestTheHeaviestVariantIsWithinWhatIsHandedOver(t *testing.T) {
	x := require.New(t)
	r := rand.New(rand.NewPCG(7, 7))
	n := image.NewNRGBA(image.Rect(0, 0, BannerWide, BannerHigh))
	for i := range n.Pix {
		n.Pix[i] = uint8(r.IntN(256))
	}
	m := image.NewRGBA(n.Bounds())
	draw.Draw(m, m.Bounds(), n, image.Point{}, draw.Src)

	b, err := encode(m)
	x.NoError(err)
	t.Logf("%d bytes", len(b))
	x.LessOrEqual(len(b), MaxBytes)
	_, err = decode(b, WebP)
	x.NoError(err, "the heaviest variant is one x/image cannot read")
}
