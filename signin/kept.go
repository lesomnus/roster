package signin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"time"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/terminal"
)

var _ pdcmd.SignIn = (*Client)(nil)

// kept is the sign-in that counts, as [Config.File] has it: which server it is
// for, which road it came by, and the key where it ended in one. The issuer's
// tokens are payday's to keep, in a file beside this one.
//
// One at a time. A sign-in that is made takes the place of the one before, which
// is ended: two would be a person who believes they are somebody they are not.
type kept struct {
	Server string       `json:"server"`
	Road   Road         `json:"road"`
	Way    terminal.Way `json:"way"`

	Key     string    `json:"key,omitempty"`
	Name    string    `json:"name,omitempty"`
	Allow   []string  `json:"allow,omitempty"`
	Scope   string    `json:"scope,omitempty"`
	Ends    time.Time `json:"ends,omitzero"`
	Subject string    `json:"subject,omitempty"`
}

// pending is a sign-in begun and not finished, in a file beside [Config.File]:
// what a run that ended leaves the next. At the account app that is the device
// code, which is a credential from the moment somebody approves it.
type pending struct {
	Server  string       `json:"server"`
	Way     terminal.Way `json:"way"`
	Road    Road         `json:"road"`
	Asking  Asking       `json:"asking"`
	Expires time.Time    `json:"expires,omitzero"`

	// Walking is that the issuer's grant kept beside this is a sign-in's that
	// is being typed at a terminal, which has spent its code.
	Walking bool `json:"walking,omitempty"`

	Key      *kept           `json:"key,omitempty"` // as it will be kept, but for the key
	Begun    *terminal.Begun `json:"begun,omitempty"`
	Interval time.Duration   `json:"interval,omitempty"`
	Next     time.Time       `json:"next,omitzero"` // not to be asked about before
}

func (c *Client) pendingFile() string { return c.c.File + ".pending" }

// pending is what an earlier run left. One that does not read is none: it is
// minutes old, and another costs nothing.
func (c *Client) pending() (pending, bool) {
	b, err := pdcmd.ReadSecretFile(c.pendingFile())
	if err != nil {
		return pending{}, false
	}
	var p pending
	if json.Unmarshal(b, &p) != nil || p.Road == Key && (p.Key == nil || p.Begun == nil || p.Interval <= 0) {
		return pending{}, false
	}

	return p, true
}

func (c *Client) writePending(p pending) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err := pdcmd.WriteSecretFile(c.pendingFile(), b); err != nil {
		return fmt.Errorf("the sign-in could not be kept: %w", err)
	}

	return nil
}

func remove(file string) error {
	if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	return nil
}

func (c *Client) removePending() error { return remove(c.pendingFile()) }

// read is what is kept, whichever server's; [ErrNotSignedIn] where nothing is.
func (c *Client) read() (kept, error) {
	b, err := pdcmd.ReadSecretFile(c.c.File)
	if errors.Is(err, fs.ErrNotExist) {
		return kept{}, ErrNotSignedIn
	}
	if err != nil {
		return kept{}, fmt.Errorf("the kept sign-in: %w; remove it and sign in again", err)
	}
	var k kept
	if json.Unmarshal(b, &k) != nil {
		return kept{}, fmt.Errorf("the kept sign-in in %s does not read; remove it and sign in again", c.c.File)
	}

	return k, nil
}

// here is what is kept for this server, and still a sign-in: a key past its end
// is none.
func (c *Client) here() (kept, error) {
	k, err := c.read()
	if err != nil {
		return kept{}, err
	}
	if k.Server != c.c.Server || k.Road == Key && (k.Key == "" || !time.Now().Before(k.Ends)) {
		return kept{}, ErrNotSignedIn
	}

	return k, nil
}

// keep makes `k` the sign-in that counts, and ends the one it takes the place
// of. The new one is written first: a run that is stopped between leaves
// somebody signed in, and a key too many in their list.
//
// An issuer's sign-in that another through the issuer takes the place of is
// ended where payday keeps them: the terminal revokes the login it writes over
// ([Client.terminal]). But for two: a kept login of another issuer or another
// client than the new one's -- a server whose way changed between the two
// sign-ins -- is written over and not revoked, since it is not the new
// client's to revoke, and its refresh token is good until its own end or until
// its person signs out everywhere; and a revocation the issuer did not take is
// not said, since the person is signed in all the same.
//
// One that cannot be written is ended where it was made ([Client.unkept]).
func (c *Client) keep(ctx context.Context, k kept) error {
	was, werr := c.read()

	k.Server = c.c.Server
	b, err := json.Marshal(k)
	if err != nil {
		return err
	}
	if err := pdcmd.WriteSecretFile(c.c.File, b); err != nil {
		return c.unkept(ctx, k, fmt.Errorf("the sign-in could not be kept: %w", err))
	}
	if err := c.removePending(); err != nil {
		return fmt.Errorf("the sign-in is kept, and what was pending could not be removed: %w", err)
	}
	if werr != nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*authoidc.IssuerTimeout)
	defer cancel()
	switch {
	case was.Road == Key:
		// Whether or not the account app takes it: this sign-in is made, and
		// what was not ended is in the person's list of keys until its own end.
		_ = c.endKey(ctx, was)
	case k.Road == Key:
		if _, err := c.endIssuer(ctx, was); err != nil {
			return fmt.Errorf("the sign-in is kept, and the one before it could not be removed: %w", err)
		}
	}

	return nil
}

// unkept ends `k`, which was made and could not be kept for `err`, and answers
// err: no machine holds it, so nothing would end it before its own end but the
// person finding it in their list. Done though the caller was cancelled, as the
// sign-in is made by then.
//
// What could not be ended is said beside err, with what ends it by hand, and is
// not in the chain: what failed is the file, whatever the far side said after.
func (c *Client) unkept(ctx context.Context, k kept, err error) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*authoidc.IssuerTimeout)
	defer cancel()
	if k.Road == Key {
		if eerr := c.endKey(ctx, k); eerr != nil {
			return fmt.Errorf("%w; the key made for it could not be ended: %v; removing %s from your keys at %s ends it", err, accountRefusal(eerr), k.Name, k.Way.Account)
		}

		return err
	}
	// payday has written its tokens beside, and revokes them as it removes them.
	switch revoked, eerr := c.endIssuer(ctx, k); {
	case eerr != nil:
		return fmt.Errorf("%w; the tokens made for it could not be removed: %v", err, eerr)
	case !revoked:
		return fmt.Errorf("%w; the issuer at %s was not told, and the sign-in lasts there until it expires", err, k.Way.Issuer)
	}

	return err
}

func (c *Client) endKey(ctx context.Context, k kept) error {
	return c.account(k.Way.Account).End(ctx, k.Key)
}

func (c *Client) endIssuer(ctx context.Context, k kept) (bool, error) {
	t, err := c.terminal(k.Way)
	if err != nil {
		return false, err
	}

	return t.Logout(ctx)
}

// Token is the bearer token a call is sent with: the key, or the issuer's access
// token, renewed first when it has to be. [ErrNotSignedIn] where nobody is
// signed in to this server.
func (c *Client) Token(ctx context.Context) (string, error) {
	k, err := c.here()
	if err != nil {
		return "", err
	}
	if k.Road == Key {
		return k.Key, nil
	}
	t, err := c.terminal(k.Way)
	if err != nil {
		return "", err
	}

	return t.Token(ctx)
}

// Logout forgets the sign-in here and ends it where it was made: a key at the
// account app, by presenting it, and the issuer's tokens by revoking them. One
// begun and not finished is forgotten too.
//
// ended says whether it was ended there: false is a credential that may still be
// good until its own end, and false too where nobody was signed in.
//
// The issuer's go from here first and whatever it answers. A key is ended first:
// where the account app could not be asked, or could not ask roster, the key may
// be alive and this is what can end it, so it is kept and that is an error,
// nobody being signed out. One past its own end is only forgotten.
func (c *Client) Logout(ctx context.Context) (ended bool, err error) {
	k, rerr := c.read()
	p, waiting := c.pending()
	if rerr == nil && k.Road == Key && time.Now().Before(k.Ends) {
		ctx, cancel := context.WithTimeout(ctx, authoidc.IssuerTimeout)
		defer cancel()
		err := c.endKey(ctx, k)
		var no *terminal.Refused
		switch {
		case err == nil:
			ended = true
		case errors.Is(err, terminal.ErrNotAKey), errors.As(err, &no) && no.Status < 500 && no.Status != http.StatusTooManyRequests:
			// It will never be ended so: a string that is no key, or an account
			// app without the route.
		default:
			return false, fmt.Errorf("the key could not be ended, and is kept: %w", accountRefusal(err))
		}
	}
	if err := errors.Join(remove(c.c.File), c.removePending()); err != nil {
		return ended, fmt.Errorf("the kept sign-in: %w", err)
	}
	// A grant that waits for somebody, beside no login of the issuer's.
	if waiting && p.Road == Issuer {
		if t, err := c.terminal(p.Way); err == nil {
			_ = t.Forget(ctx)
		}
	}
	if rerr != nil {
		// Nothing, or what does not read: removed, and not to be ended.
		return false, nil
	}
	if k.Road == Issuer {
		return c.endIssuer(ctx, k)
	}

	return ended, nil
}

// State is what can be said of the sign-in that is kept. Nothing in it is a
// credential.
type State struct {
	Road    Road
	Subject string    // the person, by roster's identifier, where the sign-in said it
	Ends    time.Time // the key's end, or the access token's; zero where it has none
	Renews  bool      // whether it goes on past that by itself

	Issuer, ClientId string // on the issuer's road

	Account string // the account app the key was made at, and
	Name    string // what it is called in the person's list of keys,
	Allow   []string
	Scope   string // on the key's
}

// State is the sign-in kept for this server; [ErrNotSignedIn] where there is
// none, or it ended and does not renew. Nobody is asked, so one that was ended
// elsewhere is still said here.
func (c *Client) State() (State, error) {
	k, err := c.here()
	if err != nil {
		return State{}, err
	}
	if k.Road == Key {
		return State{
			Road: Key, Subject: k.Subject, Ends: k.Ends,
			Account: k.Way.Account, Name: k.Name, Allow: k.Allow, Scope: k.Scope,
		}, nil
	}

	t, err := c.terminal(k.Way)
	if err != nil {
		return State{}, err
	}
	st, err := t.State()
	if err != nil {
		return State{}, err
	}
	if !st.Renews && !st.Expiry.IsZero() && !time.Now().Add(authoidc.RefreshMargin).Before(st.Expiry) {
		return State{}, ErrNotSignedIn
	}

	return State{Road: Issuer, Subject: st.Subject, Ends: st.Expiry, Renews: st.Renews, Issuer: st.Issuer, ClientId: st.ClientId}, nil
}
