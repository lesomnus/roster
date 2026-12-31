package cli

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/internal/provision"
)

// TestAKeyWrittenWithoutItsNameIsNotSaidBack, the flag's half
// of the test of that name in `cmd`: `--tenant-key 'acme:rt_…'`, a
// colon for the equals sign, answered with the whole token in the sentence,
// into whatever keeps the process's standard error. It says the form.
func TestAKeyWrittenWithoutItsNameIsNotSaidBack(t *testing.T) {
	for _, given := range []string{"acme:rt_FLAGTOKENSECRET", "rt_FLAGTOKENSECRET"} {
		_, err := keysOf(nil, AccountKeyPrefix, []string{given})
		require.Error(t, err)
		require.Contains(t, err.Error(), "alias=token")
		require.NotContains(t, err.Error(), "FLAGTOKENSECRET")
	}
}

// TestADocumentThatCallsNothingEndsOnTheDeploymentKeyAlone: with no key yet,
// a document that calls nothing at roster is told of the narrowed deployment
// key and of no key of the tenant's own, since a key that allows nothing is
// refused and there is no command to give (#792). An install refuses such a
// document before it reads a key (`refused`, *no release says what the app
// calls at roster*), so this asks [provision.KeysSaid] itself.
func TestADocumentThatCallsNothingEndsOnTheDeploymentKeyAlone(t *testing.T) {
	s := deployment(t)
	tenantCalled(t, s, "acme")

	said, err := provision.KeysSaid(t.Context(), s, "acme", "board", nil, AppDocument{
		Name: "board", Releases: []AppRelease{{Serves: []string{"/board.*/*"}}},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"board has no key yet: roster control key add --narrowed board."}, said)
}
