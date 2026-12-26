package keys

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAnEmptyListIsNothingAndNeverEverything: a key's list as `Introspect`
// answers it and as roster reads its own, where none is encoded as a flag that is
// off beside an empty list, and no other way.
func TestAnEmptyListIsNothingAndNeverEverything(t *testing.T) {
	for name, methods := range map[string][]string{"none": nil, "an empty one": {}} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)

			g := grantOf(methods)
			x.False(g.GetAnyAction())
			x.Empty(g.GetActions())

			// Its own end, which every key of roster's may call, and nothing else.
			own := grantOfKey(methods)
			x.False(own.AnyAction())
			x.Equal([]string{Renounce}, own.Actions())
		})
	}
}
