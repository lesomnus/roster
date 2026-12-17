package cmd_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/frame"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// TestAFrameAnotherAppMadeIsNoFrameAtRoster: roster's walled stack serves a
// frame its own chain made, and one built by hand that records no app, as it
// always did; a frame another app's chain made, in a process that carries
// roster inside itself, is no frame there, and is refused as a call with
// nobody on it is (lesomnus/payday#474). So an app's request does not reach
// roster as that request's caller, whatever context the app hands on.
func TestAFrameAnotherAppMadeIsNoFrameAtRoster(t *testing.T) {
	b := keyFor(t)
	ctx := t.Context()
	as := atTheDataPlane(t, ctx, b)
	mine, ok := frame.From(as)
	require.True(t, ok)

	get := func(ctx context.Context) error {
		_, err := b.Walled.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
		}.Build())
		return err
	}

	nobody := get(frame.Without(as))
	require.Error(t, nobody, "the walled stack answered a call with nobody on it")

	t.Run("a frame built by hand is read as it is", func(t *testing.T) {
		require.NoError(t, get(as))
	})
	t.Run("a frame roster's chain made is read as roster's", func(t *testing.T) {
		require.NoError(t, get(frame.Into(ctx, mine.WithApp(pd.App))))
	})
	t.Run("a frame another app's chain made is no frame", func(t *testing.T) {
		err := get(frame.Into(ctx, mine.WithApp("loft")))
		require.Error(t, err, "roster served another app's caller as its own")
		require.Equal(t, nobody.Error(), err.Error())
	})
}
