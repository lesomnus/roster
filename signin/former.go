package signin

import (
	"context"
	"errors"
	"io/fs"
	"os"

	"github.com/lesomnus/payday/auth/authoidc"
)

// Former is what became of a login payday's terminal kept for an earlier
// version of the app ([Client.EndFormer]).
type Former int

const (
	FormerNone   Former = iota // there is no such file
	FormerLeft                 // it is there and is not this sign-in's: as it was, and nothing sent
	FormerEnded                // removed here, and the issuer took the revocation
	FormerUntold               // removed here, and the issuer did not confirm the revocation
)

// EndFormer ends the login an earlier version of the app kept in file, one that
// signed people in with `authoidc.Terminal`: it is removed here with what was
// begun beside it, and revoked at the issuer. Only where it is of the issuer and
// the client of the sign-in kept here; any other is [FormerLeft]. So it is asked
// while that sign-in is kept, which is after one is made and before
// [Client.Logout].
//
// Whose the file is, is settled by the [terminal.Way] of the sign-in kept here,
// whichever server's, and not by one asked of the server: that one was signed in
// through, and nobody has to be reached to read it. The issuer spoken to is that
// Way's too. A file does not choose where a token is sent.
//
// `State` is asked before `Logout`, since payday's `Logout` removes a file of
// another issuer or client as well, and revokes nothing then: the only copy of a
// token that is still good would be gone, and with it what could end it.
//
// A sign-in that ended in a key has no login of an issuer's to hold the file
// against, whatever issuer its server names, and the file is left.
//
// An error is a file that is this sign-in's whose lock could not be had, or that
// could not be removed, it or what was begun beside it; nothing was sent then.
// The empty `.lock` beside the
// file stays: another command may be waiting on it, and one that made it again
// would hold another lock.
func (c *Client) EndFormer(ctx context.Context, file string) (Former, error) {
	if file == "" || file == c.issuerFile() {
		return FormerNone, nil
	}
	if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) {
		return FormerNone, nil
	}
	k, err := c.read()
	if err != nil || k.Road != Issuer {
		return FormerLeft, nil
	}

	// Not [Client.terminal], which is of the file the sign-in kept here is in.
	t, err := authoidc.NewTerminal(authoidc.TerminalConfig{
		Issuer: k.Way.Issuer, ClientId: k.Way.ClientId, Audience: k.Way.Audience, Scopes: k.Way.Scopes, File: file,
	}, authoidc.WithTerminalClient(c.c.Http))
	if err != nil {
		return FormerLeft, nil
	}
	if _, err := t.State(); err != nil {
		return FormerLeft, nil
	}

	ctx, cancel := context.WithTimeout(ctx, 2*authoidc.IssuerTimeout)
	defer cancel()
	switch revoked, err := t.Logout(ctx); {
	case err != nil:
		return FormerLeft, err
	case revoked:
		return FormerEnded, nil
	}

	return FormerUntold, nil
}
