package signin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/lesomnus/payday/auth/authoidc"

	"github.com/lesomnus/roster/terminal"
)

// handedOver is how long the issuer has to hand the tokens over once the person
// is through: the interval it asked for, and what a slow one adds.
const handedOver = time.Minute

// issuerFile is where the issuer's login is kept, beside [Config.File], which
// says whether it is the one that counts.
func (c *Client) issuerFile() string { return c.c.File + ".issuer" }

// terminal is payday's half of the issuer's road: the grant, and the login it
// keeps and renews.
//
// A sign-in through it revokes the login it writes over
// ([authoidc.WithReplacedLoginRevoked]), which roster may say because its
// issuer is Hydra: Hydra ends the tokens of the one grant a revoked token was
// issued by, so the sign-in before is ended and the one just made is not. An
// issuer that ended every grant of the person at the client would end both.
// `scripts/hydra.sh` asks the real one (`docker/signin`).
func (c *Client) terminal(w terminal.Way, opts ...authoidc.TerminalOption) (*authoidc.Terminal, error) {
	return authoidc.NewTerminal(authoidc.TerminalConfig{
		Issuer: w.Issuer, ClientId: w.ClientId, Audience: w.Audience, Scopes: w.Scopes, File: c.issuerFile(),
	}, append([]authoidc.TerminalOption{authoidc.WithTerminalClient(c.c.Http), authoidc.WithReplacedLoginRevoked()}, opts...)...)
}

func (s *SignIn) grant() (*authoidc.Terminal, error) {
	if s.issuer == nil {
		t, err := s.c.terminal(s.way)
		if err != nil {
			return nil, err
		}
		s.issuer = t
	}

	return s.issuer, nil
}

// issuerWays begins the device grant and goes as far as the Login App's form,
// which is the first place that knows whose people these are.
//
//  1. Hydra, at the grant's verification address, sends the browser to the
//     Login App's `/device` with a `device_challenge`.
//  2. `POST /device`, with the code the grant was begun with, answers where to
//     go on.
//  3. Hydra, there, sends the browser to `/login` with a `login_challenge`.
//  4. `GET /flow` says the ways in.
//
// The code is spent at the second, whatever comes after, so the grant is one of
// this sign-in's own and is marked so ([pending.Walking]): a later run that
// showed it to somebody would have them refused.
func (s *SignIn) issuerWays(ctx context.Context) (waysAnswer, error) {
	no := waysAnswer{}
	t, err := s.grant()
	if err != nil {
		return no, err
	}
	if err := t.Forget(ctx); err != nil {
		return no, err
	}
	if err := s.c.writePending(pending{Server: s.c.c.Server, Way: s.way, Road: Issuer, Walking: true}); err != nil {
		return no, err
	}
	d, err := t.Begin(ctx)
	if err != nil {
		return no, err
	}
	s.issuerExpires = d.Expires
	w, err := s.c.walk()
	if err != nil {
		return no, err
	}

	at, err := w.follow(ctx, d.VerificationUri, "device_challenge")
	if err != nil {
		return no, err
	}
	a, err := w.form(ctx, at.ResolveReference(&url.URL{Path: "device"}), url.Values{
		"device_challenge": {at.Query().Get("device_challenge")}, "user_code": {d.UserCode},
	})
	if err != nil {
		return no, err
	}
	if a.status != http.StatusOK {
		return no, a.refused()
	}
	var next struct {
		To string `json:"to"`
	}
	if err := a.json(&next); err != nil {
		return no, err
	}
	if at, err = w.follow(ctx, next.To, "login_challenge"); err != nil {
		return no, err
	}
	w.base, w.query = at, url.Values{"login_challenge": {at.Query().Get("login_challenge")}}

	if a, err = w.get(ctx, w.at("flow")); err != nil {
		return no, err
	}
	if a.status != http.StatusOK {
		return no, a.refused()
	}
	var flow struct {
		Brand     string     `json:"brand"`
		Password  bool       `json:"password"`
		Providers []provider `json:"providers"`
	}
	if err := a.json(&flow); err != nil {
		return no, err
	}
	s.w = w

	return waysAnswer{tenant: flow.Brand, password: flow.Password, providers: flow.Providers}, nil
}

// issuerAccept is the hop that turns a finished sign-in into the issuer's: the
// Login App tells Hydra who it was, and Hydra asks whether the client may have
// what it wants. That is asked of every device grant, whatever the deployment
// does for a browser (`login.App.consent`), so it is where this always stops.
func (s *SignIn) issuerAccept(ctx context.Context) (Step, error) {
	a, err := s.w.post(ctx, s.w.at("accept"), nil)
	if err != nil {
		return Step{}, err
	}
	at, err := s.redirected(ctx, a, "consent_challenge")
	if err != nil {
		return Step{}, err
	}

	challenge := url.Values{"consent_challenge": {at.Query().Get("consent_challenge")}}
	if a, err = s.w.get(ctx, at.ResolveReference(&url.URL{Path: "flow", RawQuery: challenge.Encode()})); err != nil {
		return Step{}, err
	}
	if a.status != http.StatusOK {
		return Step{}, a.refused()
	}
	var flow struct {
		Client string   `json:"client"`
		Scope  []string `json:"scope"`
	}
	if err := a.json(&flow); err != nil {
		return Step{}, err
	}
	s.w.consent = at

	return Step{Next: Agree, Client: flow.Client, Scopes: flow.Scope}, nil
}

// redirected goes where a `{redirect_to}` says.
func (s *SignIn) redirected(ctx context.Context, a answer, param string) (*url.URL, error) {
	if a.status != http.StatusOK {
		return nil, a.refused()
	}
	var v struct {
		To string `json:"redirect_to"`
	}
	if err := a.json(&v); err != nil {
		return nil, err
	}

	return s.w.follow(ctx, v.To, param)
}

func (s *SignIn) agree(ctx context.Context, yes bool) (Step, error) {
	t, err := s.grant()
	if err != nil {
		return Step{}, err
	}
	at, form := s.w.consent, url.Values{"consent_challenge": {s.w.consent.Query().Get("consent_challenge")}}
	s.w.consent = nil
	if yes {
		form.Set("allow", "1")
	}
	a, err := s.w.form(ctx, at.ResolveReference(&url.URL{Path: "consent"}), form)
	if err != nil {
		return Step{}, err
	}
	if !yes {
		// The Login App has the no. Hydra leaves the device's request waiting
		// until its code runs out, and nobody waits for it here.
		s.c.forgetWalk(ctx, t)
		s.w, s.ways = nil, nil

		return Step{}, ErrDeclined
	}
	if _, err := s.redirected(ctx, a, ""); err != nil {
		return Step{}, err
	}
	// Earlier, the user code had been entered but no consent was given, so
	// another run had nothing it could finish. Now it can resume the poll
	// without repeating the password or offering the spent user code.
	if err := s.c.writePending(pending{
		Server: s.c.c.Server, Way: s.way, Road: Issuer, Asking: s.asking, Expires: s.issuerExpires, Approved: true,
	}); err != nil {
		s.c.forgetWalk(ctx, t)
		return Step{}, err
	}
	s.AwaitingIssuer = s.issuerExpires
	if err := s.issuerWait(ctx, time.Now().Add(handedOver)); err != nil {
		return Step{}, fmt.Errorf("the issuer did not hand the sign-in over: %w", err)
	}

	return Step{Next: Done}, nil
}

// forgetWalk drops a grant whose code is spent, with what says so.
func (c *Client) forgetWalk(ctx context.Context, t *authoidc.Terminal) {
	if t.Forget(context.WithoutCancel(ctx)) == nil {
		_ = c.removePending()
	}
}

func (s *SignIn) issuerBrowser(ctx context.Context) (Code, error) {
	t, err := s.grant()
	if err != nil {
		return Code{}, err
	}
	// One whose code a sign-in at a terminal has spent, this one's or an
	// earlier run's that ended half way, is none to show anybody.
	if p, ok := s.c.pending(); ok && (p.Walking || p.Approved) {
		if err := t.Forget(ctx); err != nil {
			return Code{}, err
		}
	}
	s.w, s.ways = nil, nil
	s.AwaitingIssuer = time.Time{}
	d, err := t.Begin(ctx)
	if err != nil {
		return Code{}, err
	}
	if err := s.c.writePending(pending{
		Server: s.c.c.Server, Way: s.way, Road: Issuer, Asking: s.asking, Expires: d.Expires,
	}); err != nil {
		return Code{}, err
	}

	return Code{
		Address: d.VerificationUri, Complete: d.VerificationUriComplete, Code: d.UserCode, Expires: d.Expires, Fresh: d.Fresh,
	}, nil
}

func (s *SignIn) issuerWait(ctx context.Context, until time.Time) error {
	t, err := s.grant()
	if err != nil {
		return err
	}
	err = t.Finish(ctx, until)
	if err == nil || errors.Is(err, authoidc.ErrLoginKept) {
		return s.keepIssuer(ctx, t, err)
	}
	// A cancellation while waiting can be resumed. Cancellation while
	// checking a token is different, as the issuer has spent the code.
	if errors.Is(err, ErrPending) || (ctx.Err() != nil && errors.Is(err, ctx.Err()) && !errors.Is(err, authoidc.ErrDeviceCodeSpent)) {
		return err
	}
	s.AwaitingIssuer = time.Time{}
	return errors.Join(err, s.c.removePending())
}

// issuerLocal is payday's sign-in on loopback, whose printing goes nowhere and
// whose browser is the caller's function.
func (s *SignIn) issuerLocal(ctx context.Context, open func(Code) error) error {
	t, err := s.c.terminal(s.way, authoidc.WithBrowser(func(at string) error {
		return open(Code{Address: at, Fresh: true})
	}))
	if err != nil {
		return err
	}
	err = t.Login(ctx, authoidc.LoginOptions{Out: io.Discard})
	if err != nil && !errors.Is(err, authoidc.ErrLoginKept) {
		return err
	}
	return s.keepIssuer(ctx, t, err)
}

// The issuer file and the app's marker have separate commits. A cleanup
// warning from either one must leave the new login usable. A marker write
// failure still ends the new issuer login through Client.unkept.
func (s *SignIn) keepIssuer(ctx context.Context, t *authoidc.Terminal, cleanup error) error {
	s.AwaitingIssuer = time.Time{}
	err := s.c.keep(ctx, kept{Road: Issuer, Way: s.way})
	pendingErr := s.c.removePending()
	if err != nil {
		return errors.Join(err, pendingErr)
	}
	s.Replacement = t.Replacement()
	s.PendingCleanup = errors.Join(cleanup, pendingErr)
	return nil
}
