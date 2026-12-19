package portrait

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestWhatRenderRefusesRenderBannerRefusesBeforeATurn: a banner is handed
// over as a portrait is, and held to what a portrait is held to, in the same
// order and before a turn is taken -- so with every turn taken, each is still
// refused at once, with the answer [Render] gives it. And a banner waits for a
// turn as a portrait does: one whose call ends waiting is answered with why
// its call ended, and nothing about the image.
func TestWhatRenderRefusesRenderBannerRefusesBeforeATurn(t *testing.T) {
	of := func(w, h int) []byte {
		var b bytes.Buffer
		require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))))

		return b.Bytes()
	}

	for range AtOnce {
		turns <- struct{}{}
	}
	t.Cleanup(func() {
		for range AtOnce {
			<-turns
		}
	})

	for name, b := range map[string][]byte{
		"too many bytes":                  make([]byte, MaxBytes+1),
		"too large a side":                of(MaxSide+1, 1),
		"too large a side, the other way": of(1, MaxSide+1),
		"not an image":                    []byte("<svg xmlns='http://www.w3.org/2000/svg'/>"),
		"nothing":                         nil,
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			_, want := Render(ctx, b)
			x.Error(want)
			_, err := RenderBanner(ctx, b)
			x.Error(err)
			x.Equal(want.Error(), err.Error())
			x.NoError(ctx.Err(), "it waited for a turn")
		})
	}

	t.Run("a call that ends waiting for a turn is answered as Render answers it", func(t *testing.T) {
		x := require.New(t)
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		until, _ := ctx.Deadline()

		_, err := RenderBanner(ctx, of(64, 32))
		x.ErrorIs(err, context.DeadlineExceeded, "a banner was rendered with every turn taken")
		x.NotErrorIs(err, ErrNotAnImage)
		x.NotErrorIs(err, ErrTooLarge)
		x.False(time.Now().Before(until), "it did not wait for as long as its call lasted")

		gone, cancel := context.WithCancel(t.Context())
		cancel()
		_, want := Render(gone, of(64, 32))
		_, err = RenderBanner(gone, of(64, 32))
		x.ErrorIs(err, context.Canceled)
		x.Equal(want.Error(), err.Error())
	})
}
