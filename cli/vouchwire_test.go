package cli

import (
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	app "github.com/lesomnus/roster/rstr"
)

// TestAShellSaysASecondFactorIsToBeSetUpWithNoContinuation: where a tenant
// says a password is no way in on its own (#760) and roster was asked by
// nobody -- no frame, so no attempt and no continuation -- the answer is what
// was proved and `enrol`, and `answered` says the set-up sentence, as it does
// beside a continuation (`TestAShellSaysASecondFactorIsToBeSetUpAtAPage`),
// and not #759's, which is about a second factor proved with nothing to be
// second to and is untrue of a password. Nothing goes to stdout.
//
// Here rather than at a served deployment: a shell reaches roster over the
// wire, where it is always somebody, and at the box `vouch verify` is
// refused (`client.addr`). What answers this is an app that embeds roster.
func TestAShellSaysASecondFactorIsToBeSetUpWithNoContinuation(t *testing.T) {
	x := require.New(t)

	r, w, err := os.Pipe()
	x.NoError(err)
	was := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = was })

	err = answered(app.VouchVerifyResponse_builder{
		Satisfied: []string{"password"},
		Enrol:     []string{"totp"},
	}.Build(), "", nil)

	os.Stdout = was
	x.NoError(w.Close())
	out, rerr := io.ReadAll(r)
	x.NoError(rerr)

	x.Empty(string(out), "nothing was minted, so there is nothing for stdout")
	x.ErrorContains(err, "an authenticator app is set up at a sign-in page")
	x.ErrorContains(err, "password proved")
	x.NotContains(err.Error(), "nothing for it to be second to")
}

// TestAShellSaysARecoveryLinkHeldAndNothingFinishesIt: roster's dead end for
// a recovery link -- `satisfied` naming the link, and no `ok`, no
// continuation, nothing `available` and no `enrol` (`config.recovery_link`,
// #760) -- is said as what it is, and not as #759's sentence about a second
// factor with nothing to be second to. Nothing goes to stdout.
func TestAShellSaysARecoveryLinkHeldAndNothingFinishesIt(t *testing.T) {
	x := require.New(t)

	r, w, err := os.Pipe()
	x.NoError(err)
	was := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = was })

	err = answered(app.VouchVerifyResponse_builder{Satisfied: []string{"link"}}.Build(), "", nil)

	os.Stdout = was
	x.NoError(w.Close())
	out, rerr := io.ReadAll(r)
	x.NoError(rerr)

	x.Empty(string(out))
	x.ErrorContains(err, "the link held, and nothing finishes it")
	x.ErrorContains(err, "config.recovery_link")
	x.NotContains(err.Error(), "nothing for it to be second to")
}
