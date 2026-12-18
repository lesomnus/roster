package vouch_test

import (
	"crypto/sha256"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/server/vouch"
)

// TestASetIsTenCodesOfTenCharactersKeptAsDigestsUnderTheKey: a set is ten
// codes of ten characters of the base32 alphabet, answered lower-case with one
// hyphen in the middle; what is kept is the keyring's wrap of each code's
// SHA-256 one after another, so no code is in the row and none in what the
// row unwraps to.
func TestASetIsTenCodesOfTenCharactersKeptAsDigestsUnderTheKey(t *testing.T) {
	x := require.New(t)
	k := keyring(t)

	shown, stored, err := vouch.NewRecoveryCodes(k)
	x.NoError(err)
	x.Len(shown, vouch.RecoveryCodes)
	x.Equal(10, vouch.RecoveryCodes)

	shape := regexp.MustCompile(`^[a-z2-7]{5}-[a-z2-7]{5}$`)
	seen := map[string]bool{}
	for _, c := range shown {
		x.Regexp(shape, c)
		x.False(seen[c], "one code twice in a set")
		seen[c] = true
	}

	inside, err := k.Unwrap(stored)
	x.NoError(err)
	x.Len(inside, vouch.RecoveryCodes*sha256.Size)
	for _, c := range shown {
		bare := strings.ReplaceAll(c, "-", "")
		x.NotContains(string(stored), bare, "a code is in the row")
		x.NotContains(string(inside), bare, "a code is in what the row unwraps to")

		sum := sha256.Sum256([]byte(bare))
		x.Contains(string(inside), string(sum[:]), "what is kept is not the digest of the code")
	}
}

// TestACodeIsProvedWhateverItsCaseHyphensAndSpaces: proving one ignores case,
// hyphens and spaces; it answers step zero, so nothing counts a step for it;
// and a code from another set, or one left out of this one, is not it.
func TestACodeIsProvedWhateverItsCaseHyphensAndSpaces(t *testing.T) {
	x := require.New(t)
	k := keyring(t)
	v := vouch.Recovery{Keys: k}

	shown, stored, err := vouch.NewRecoveryCodes(k)
	x.NoError(err)

	c := shown[3]
	for _, typed := range []string{c, strings.ToUpper(c), strings.ReplaceAll(c, "-", ""), " " + c[:2] + " " + c[2:] + " "} {
		ok, step, err := v.Compare(stored, []byte(typed), 0)
		x.NoError(err)
		x.True(ok, "%q", typed)
		x.Zero(step, "a recovery code counted a step")
	}

	other, _, err := vouch.NewRecoveryCodes(k)
	x.NoError(err)
	ok, _, err := v.Compare(stored, []byte(other[0]), 0)
	x.NoError(err)
	x.False(ok, "a code of another set was taken")

	ok, _, err = v.Compare(stored, []byte(c[:len(c)-1]), 0)
	x.NoError(err)
	x.False(ok, "a code short of a character was taken")

	t.Run("and under another key it is not read", func(t *testing.T) {
		_, _, err := vouch.Recovery{Keys: keyring(t, "two")}.Compare(stored, []byte(c), 0)
		require.ErrorIs(t, err, vouch.ErrWrongKey)
	})

	t.Run("and burning one costs a comparison, with nothing to compare against", func(t *testing.T) {
		v.Burn([]byte(c))
	})
}

// TestARecoveryRowIsNoWayInAndNoFactorOfOnesOwn: `recovery` begins no
// sign-in, is not a second factor of somebody's own, is never unconfirmed,
// and is not something to `Set`: codes are made, not set.
func TestARecoveryRowIsNoWayInAndNoFactorOfOnesOwn(t *testing.T) {
	x := require.New(t)

	x.False(vouch.Begins(vouch.KindRecovery))
	x.False(vouch.OwnFactor(vouch.KindRecovery, 0))
	x.False(vouch.OwnFactor(vouch.KindRecovery, 5))
	x.False(vouch.Unconfirmed(vouch.KindRecovery, 0))
	x.ErrorContains(vouch.Settable(vouch.KindRecovery), "Enrol")

	x.True(vouch.OwnFactor(vouch.KindTotp, 5))
	x.False(vouch.OwnFactor(vouch.KindTotp, 0), "an app nobody confirmed is a factor of their own")
	x.True(vouch.OwnFactor(vouch.KindWebAuthn, 0))
	x.False(vouch.OwnFactor(vouch.KindPassword, 0))
}
