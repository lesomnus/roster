// Package signin signs a person in to an app from a terminal, and touches no
// terminal.
//
// It is given the address of the app's server, and from there on it is a list
// of questions with answers: which ways in there are, is this password theirs,
// what else is to be proved, what is the issuer asking them to agree to. Asking
// a person those things and drawing what comes back is the caller's. `authcmd`
// is a caller that prints lines and reads lines, ready to mount; an app that
// wants another shape of it writes one over this.
//
// Nothing here reads standard input or writes to standard output or error,
// opens a browser it was not handed the function for, or knows whether there is
// a person at all. A test holds it to that.
//
//	c, _ := signin.New(signin.Config{Server: "https://widget.example.com", File: file})
//	in, _ := c.Open(ctx, signin.Asking{})
//	ways, _ := in.Ways(ctx)                       // draw them
//	step, _ := in.Password(ctx, "erin", password) // and what is next
//	step, _ = in.Prove(ctx, signin.Totp, "", code)
//	step, _ = in.Agree(ctx, true)                 // step.Next == signin.Done
//
//	conn, _ := dial(grpc.WithPerRPCCredentials((&pdcmd.Login{SignIn: c}).Credentials()))
//
// # Two roads, and neither has a route of its own
//
// Where the app's server names an issuer, the sign-in is a device grant
// (`authoidc.Terminal`), and between its beginning and its end this answers the
// Login App as the page of it does: `/device`, `/flow`, `/session`,
// `/session/continue`, `/session/enrol`, `/accept`, `/consent`, with one cookie
// jar. It ends with the issuer's tokens, which renew.
//
// Where it names none, or the sign-in is narrowed ([Asking.Allow]), it is the
// account app: a key for the app is asked for as any terminal asks
// (`terminal.Account.Begin`), and approved by the person this has just signed
// in. It ends with that key, which says it is a sign-in (`ApiKey.sign_in`) and
// so is its person at the app's server (`relying.Api`), names no method unless it
// was narrowed to some, and has an end.
//
// Which it is, and at which addresses, the app does not say and need not know
// ([terminal.Way]).
//
// # What a terminal can carry out
//
// A password, a code from an authenticator app, a recovery code, and setting an
// authenticator app up. A directory and a security key are a browser's: the
// first is a page of somebody else's, and the second signs for the page it is
// on. [Way.Here] and [Factor.Here] say which is which, and that is this
// package's knowledge and not the server's. For those there is
// [SignIn.Browser], an address and a code to open anywhere, and [SignIn.Local],
// a browser on this machine.
package signin

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lesomnus/payday/auth/authoidc"

	"github.com/lesomnus/roster/terminal"
)

// DefaultLife is how long a key a sign-in ends with lasts where [Asking.Life]
// says nothing: ninety days, which is what `door` proposes for one.
const DefaultLife = 90 * 24 * time.Hour

// Config is what a command line says of itself.
type Config struct {
	// Server is the address of the app's server, `https://widget.example.com`,
	// which is asked where a person signs in ([terminal.AskWay]). `http` is
	// taken for this machine alone.
	Server string

	// File is where the sign-in is kept; see [DefaultFile]. Two more are kept
	// beside it, by this name and a suffix.
	//
	// What is kept is one server's, and is presented to no other: a command
	// line pointed at another server finds nobody signed in. One that is to be
	// signed in to several at once gives each a file.
	File string

	// Http is what every request goes through, its Transport and its Timeout;
	// nil is the usual one. Its cookie jar is not used: each sign-in has one
	// of its own.
	Http *http.Client

	// Pinned is where this command line's people sign in, where whoever builds
	// it knows: an app with one deployment, or one that is told its tenant's
	// addresses beside the server's. Zero is the server's word, whatever it is.
	//
	// The server's answer is where a password is typed, or read from a file and
	// sent with nobody looking. One that is not the server the person meant can
	// name an account app of its own, or the real issuer and another API of it,
	// whose token is then sent to that server. With this, an answer that names
	// anything else is [ErrElsewhere], from [Client.Open], before anything is
	// sent to where it names.
	//
	// Each field that is set is held to the answer's, and one left empty is not:
	//
	//   - Issuer and Account are where a person is sent. Where one is pinned, a
	//     sign-in that would go by the other is refused too, unless that is
	//     pinned as well: a server would only have to name both.
	//   - ClientId, Audience and App say what the credential is good for. The
	//     address may be the real one and these not: another app's alias at the
	//     pinned account app is a key for that app, handed to this server. An app
	//     that pins an address pins these with it.
	//   - Scopes are what is asked for there. The consent shows them to a person,
	//     and nobody reads it under `--agree`.
	//
	// It does not say that the server is the one it is taken for. The right
	// answer is no secret, and a server that repeats it is sent the credential
	// the sign-in ends with: that the address is right is [Config.Server]'s, and
	// HTTPS holds the server to it.
	//
	// Nor is a sign-in kept before this was pinned held to it: until it is
	// signed out or signed in over, its credential is presented to
	// [Config.Server] and to nobody else, and it is renewed and ended at the
	// issuer or the account app it was made at, whichever that was.
	Pinned terminal.Way
}

// DefaultFile is `<user config dir>/<app>/sign-in.json`.
func DefaultFile(app string) (string, error) {
	d, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}

	return filepath.Join(d, app, "sign-in.json"), nil
}

// Client is a command line's sign-in: how one is made ([Client.Open]), and the
// one that is kept.
//
// It is a `pdcmd.SignIn`, so a `pdcmd.Login` holds it where it would hold an
// `*authoidc.Terminal`.
type Client struct {
	c Config
}

// New checks what a command line says. Nothing is asked of anybody yet.
func New(c Config) (*Client, error) {
	u, err := url.Parse(c.Server)
	if err != nil || !terminal.Private(u) {
		return nil, fmt.Errorf("signin: %q: the address of the app's server is https; http is taken for this machine alone", c.Server)
	}
	if c.File == "" {
		return nil, errors.New("signin: file: where the sign-in is kept")
	}
	if err := checkPinned(c.Pinned); err != nil {
		return nil, err
	}

	return &Client{c: c}, nil
}

// Asking is what a sign-in is to end with, where it is not simply the person.
//
// The zero value is that: everything they may do at the app, which the app's
// server says. Allow or Scope narrows it, and a narrowed sign-in ends with a key
// of roster's whether or not there is an issuer, since an issuer's token is not
// narrowed to methods.
type Asking struct {
	Allow []string // the app's methods the key may call, in full; empty is a key that lists none
	Scope string   // the app's own word about the key; roster does not read it

	// Name and Life are of the key, and unused where the sign-in ends with the
	// issuer's tokens. An empty Name is one made up of the app and this
	// machine, another each time, since a person's keys each have their own;
	// a Life of zero is [DefaultLife].
	Name string
	Life time.Duration
}

func (a Asking) narrowed() bool { return len(a.Allow) > 0 || a.Scope != "" }

// Road is what a sign-in ends with.
type Road string

const (
	Issuer Road = "issuer" // the issuer's tokens, which renew
	Key    Road = "key"    // a key of roster's for the app, which does not
)

// Why a sign-in did not come to be. Each is matched with [errors.Is], but for
// the four that carry something, [TooMany], [Routed], [Refused] and [Proved],
// which are matched with [errors.As].
var (
	// ErrPassword is a name and a password that are nobody's here: one answer
	// for a wrong one, for nobody of the name, and for somebody with none.
	ErrPassword = errors.New("that is not a name and a password of anybody here")

	// ErrCode is a second proof that was not one, or came too late. The first
	// is spent with it: what is asked next is the password again.
	ErrCode = errors.New("that code was not taken; begin again with the password")

	// ErrNoPassword is a tenant whose people sign in some other way.
	ErrNoPassword = errors.New("nobody signs in with a password here")

	// ErrSetUp is a tenant that asks for a second proof this person has none
	// of, at a deployment that lets none be set up while signing in.
	ErrSetUp = errors.New("a second proof is asked for here, and none can be set up while signing in; sign in at the account page and set one up there")

	// ErrTerminalOff is a deployment whose account app signs no terminal in,
	// `account.terminal`.
	ErrTerminalOff = errors.New("this deployment does not sign terminals in: account.terminal is off")

	// ErrNoKeys is a sign-in that was narrowed, at an app whose server names no
	// account app to make a key at.
	ErrNoKeys = errors.New("a sign-in cannot be narrowed here: the server names no account app to make a key at")

	// ErrElsewhere is a server that names somewhere to sign in that is not where
	// [Config.Pinned] says. Nothing was sent there. Its words name the hosts.
	ErrElsewhere = errors.New("the server names somewhere this command line does not sign in at")

	// ErrDeclined is the person saying no.
	ErrDeclined = errors.New("the sign-in was turned away")

	// ErrNothingPending is [Client.Resume] with nothing to go on with.
	ErrNothingPending = errors.New("no sign-in has been begun here")

	// ErrPending means [SignIn.Wait] can continue this request later, even
	// when the issuer is temporarily unavailable after consent.
	ErrPending = authoidc.ErrLoginPending

	// ErrNotSignedIn is that nobody is signed in to this server here, or that
	// the sign-in ended.
	ErrNotSignedIn = authoidc.ErrNotSignedIn
)

// TooMany is a deployment that counts tries by address, and has counted enough.
// It says nothing of what was typed.
type TooMany struct {
	After time.Duration // how long to wait; zero where it was not said
}

func (e *TooMany) Error() string {
	if e.After <= 0 {
		return "too many tries were made from here; try again later"
	}

	return fmt.Sprintf("too many tries were made from here; try again in %s", e.After)
}

// Routed is an address whose people sign in through their domain's directory
// and by no password: a browser's way.
type Routed struct {
	Connection string // the directory, by the name [Way.Name] has it
	Said       string // the sentence for the person
}

func (e *Routed) Error() string { return e.Said }

// Proved is a proof that was taken, and what followed it failing: the code of
// an authenticator app that was just set up, after which the app is the
// person's and the recovery codes made beside it are good, though the sign-in
// did not come to be. Err is why, and is what [errors.Is] and [errors.As] read
// through it.
type Proved struct {
	Err error
}

func (e *Proved) Error() string { return e.Err.Error() }
func (e *Proved) Unwrap() error { return e.Err }

// Refused is any other no, in the words it was given in.
type Refused struct {
	Status int
	Words  string

	// Field is the field of what was asked for that the refusal is about, which
	// the account app names ahead of a colon (`docs/usage/ways-in.md`):
	// [FieldName], or one this package does not know. Empty is one that names
	// none, as an account app from before it named them answers.
	Field string
}

// FieldName is [Refused.Field] for a name the person already has a key of
// ([Asking.Name]), whichever way it was approved.
const FieldName = "name"

// refusedIn is a [Refused] of an answer in words.
func refusedIn(status int, words string) *Refused {
	field, _, ok := strings.Cut(words, ": ")
	if !ok || strings.Trim(field, "abcdefghijklmnopqrstuvwxyz_") != "" {
		field = ""
	}

	return &Refused{Status: status, Words: words, Field: field}
}

func (e *Refused) Error() string { return e.Words }

// Kinds of second proof, as roster names them.
const (
	Totp     = "totp"     // a code from an authenticator app
	Recovery = "recovery" // a recovery code
	Webauthn = "webauthn" // a security key, which is a browser's
)

// Factor is one second proof the person has.
type Factor struct {
	Kind string // [Totp], [Recovery], [Webauthn], or one this package does not know
	Name string // which of theirs, where they have several of the kind

	// Here is whether a terminal can carry it out. One that is not Here is
	// proved by signing in with [SignIn.Browser] or [SignIn.Local] instead.
	Here bool
}

// Way is one way in, for a list of them.
type Way struct {
	Kind WayKind

	// Here is whether a terminal can carry it out: hand it to
	// [SignIn.Password]. One that is not is [SignIn.Browser]'s, or
	// [SignIn.Local]'s, which are the same two whichever of them it is: what
	// the person presses in the browser is theirs.
	Here bool

	Name   string // a directory's, as the tenant calls it
	Issuer string // and its address, which says whose it is
}

// WayKind is what a [Way] is.
type WayKind string

const (
	Password  WayKind = "password"  // a name and a password, typed here
	Directory WayKind = "directory" // the tenant's directory, in a browser
	Browser   WayKind = "browser"   // the sign-in page, in a browser: a security key, or any of the others
)

// Next is what a [Step] waits for.
type Next string

const (
	Done  Next = "done"   // signed in, and kept
	Prove Next = "prove"  // one of Factors, with [SignIn.Prove]
	SetUp Next = "set-up" // an authenticator app to add, and then its code, with [SignIn.Prove]
	Agree Next = "agree"  // the person's yes or no, with [SignIn.Agree]
)

// Step is what a proof was answered.
type Step struct {
	Next Next

	// Factors is what may be proved, for [Prove]; for [SetUp], the one that was
	// just made.
	Factors []Factor

	// SetUp is there for [SetUp] alone.
	SetUp *NewFactor

	// Client and Scopes are who asks to act for the person and for what, for
	// [Agree].
	Client string
	Scopes []string
}

// NewFactor is an authenticator app being set up. All of it is said once, here,
// and is kept nowhere.
type NewFactor struct {
	Secret string // what is typed into the app
	Uri    string // the same as `otpauth://`, for a picture of it or a link

	// Codes are the recovery codes made beside it, where the tenant lets its
	// people keep them. They are good once the app's first code was: show them
	// then, and where that [SignIn.Prove] answered a [*Proved] too.
	Codes []string
}

// Code is a sign-in to be finished in a browser. All of it is to be shown.
type Code struct {
	Address  string // where to go
	Complete string // the same with the code filled in; empty where none was given
	Code     string // what to type there, or to see there
	Expires  time.Time

	// Fresh is that this call began it, and not an earlier one, whose code is
	// still good.
	Fresh bool
}

// Best is the address to show: the one with the code filled in, if there is one.
func (c Code) Best() string {
	if c.Complete != "" {
		return c.Complete
	}

	return c.Address
}

// Open asks the app's server where a person signs in, and answers a sign-in to
// go on with. Nothing else is asked yet and nothing kept changes until it is
// [Done].
//
// [terminal.ErrNoWay] is a server that names nowhere, and [ErrNoKeys] one that
// can make no narrowed sign-in; [ErrElsewhere] is one that names somewhere else
// than [Config.Pinned].
func (c *Client) Open(ctx context.Context, a Asking) (*SignIn, error) {
	if a.Life < 0 {
		return nil, errors.New("signin: life: a key cannot have already ended")
	}
	if len(a.Allow) == 0 {
		a.Allow = nil // as it reads back from the file ([SignIn.Browser])
	}
	w, err := terminal.AskWay(ctx, c.c.Http, c.c.Server)
	if err != nil {
		return nil, err
	}

	road := Issuer
	if w.Issuer == "" || a.narrowed() {
		road = Key
	}
	if road == Key && w.Account == "" {
		return nil, ErrNoKeys
	}
	if err := c.elsewhere(w, road); err != nil {
		return nil, err
	}

	return &SignIn{Road: road, c: c, way: w, asking: a}, nil
}

// Resume answers the sign-in an earlier run began in a browser or approved
// through [SignIn.Agree], for [SignIn.Wait]. It returns [ErrNothingPending]
// when there is none or the code has run out.
func (c *Client) Resume() (*SignIn, error) {
	p, ok := c.pending()
	if !ok || p.Walking || p.Server != c.c.Server || !time.Now().Before(p.Expires) {
		return nil, ErrNothingPending
	}
	// Begun by a build that pinned something else, or nothing.
	if c.elsewhere(p.Way, p.Road) != nil {
		return nil, ErrNothingPending
	}

	s := &SignIn{Road: p.Road, c: c, way: p.Way, asking: p.Asking}
	if p.Road == Issuer && p.Approved {
		s.AwaitingIssuer = p.Expires
	}
	return s, nil
}

// SignIn is one sign-in on its way. It is one person's and one goroutine's.
type SignIn struct {
	// Road is what it ends with.
	Road Road

	// Tenant is whom the person signs in at, by the name their pages carry, and
	// is known once [SignIn.Ways] or [SignIn.Password] was asked.
	Tenant string

	// Host is where what the person types is sent, with its port where it has
	// one -- the account app's, or the issuer's Login App's -- known when
	// Tenant is. Tenant is what the far side says it is; this is where the far
	// side is, which the app's server named and nobody else checked.
	Host string

	// AwaitingIssuer is the deadline of a grant the person has already
	// approved at the terminal. Continue with Wait without showing a code.
	AwaitingIssuer time.Time

	// Replacement reports what the issuer did with the previous login.
	// PendingCleanup reports a failure to remove pending files. Both are
	// meaningful after an issuer login was stored and neither undoes it.
	Replacement    authoidc.LoginReplacement
	PendingCleanup error

	c      *Client
	way    terminal.Way
	asking Asking

	w             *walk // the browser this is being, from the first question on
	ways          []Way // empty is not asked yet: there is always the browser
	issuer        *authoidc.Terminal
	issuerExpires time.Time
}

// Ways is what the person may choose among, in the order to offer them: a
// password first where there is one, then the tenant's directories, and last a
// browser, which is always there and is the way for a security key.
func (s *SignIn) Ways(ctx context.Context) ([]Way, error) {
	if len(s.ways) > 0 {
		return s.ways, nil
	}

	ask := s.accountWays
	if s.Road == Issuer {
		ask = s.issuerWays
	}
	v, err := ask(ctx)
	if err != nil {
		return nil, err
	}

	s.Tenant, s.Host = v.tenant, s.w.base.Host
	if v.password {
		s.ways = append(s.ways, Way{Kind: Password, Here: true})
	}
	for _, p := range v.providers {
		s.ways = append(s.ways, Way{Kind: Directory, Name: p.Name, Issuer: p.Issuer})
	}
	s.ways = append(s.ways, Way{Kind: Browser})

	return s.ways, nil
}

type provider struct {
	Name   string `json:"name"`
	Issuer string `json:"issuer"`
}

type waysAnswer struct {
	tenant    string
	password  bool
	providers []provider
}

// Password proves the person by their name, or an address of theirs, and a
// password.
//
// [ErrPassword], [ErrNoPassword], a [*TooMany] and a [*Routed] are its
// refusals, and after any of them it may be asked again.
func (s *SignIn) Password(ctx context.Context, who, password string) (Step, error) {
	ways, err := s.Ways(ctx)
	if err != nil {
		return Step{}, err
	}
	if ways[0].Kind != Password {
		return Step{}, ErrNoPassword
	}

	return s.first(ctx, who, password)
}

// Prove answers a [Step] that waits for a second proof, or for the first code of
// an authenticator app that was just set up. name is [Factor.Name], and may be
// empty where there is one of the kind.
//
// [ErrCode] is a wrong one, after which the password is asked again: the two are
// one attempt, which is what a lockout counts.
//
// A [*Proved] is a proof that was taken and a step after it that failed: what
// was set up is the person's from then on, and its recovery codes are to be
// shown all the same. It wraps the step's error, which reads through it.
func (s *SignIn) Prove(ctx context.Context, kind, name, secret string) (Step, error) {
	if s.w == nil {
		return Step{}, errors.New("signin: nothing was proved yet")
	}

	return s.second(ctx, kind, name, secret)
}

// Agree answers a [Step] that waits for the person's word, with it. A no is
// [ErrDeclined], and ends the sign-in.
func (s *SignIn) Agree(ctx context.Context, yes bool) (Step, error) {
	if s.w == nil || s.w.consent == nil {
		return Step{}, errors.New("signin: nothing was asked to agree to")
	}

	return s.agree(ctx, yes)
}

// Browser begins the sign-in in a browser on whatever machine, and answers the
// address and the code to show. Where an earlier run asked for the same and
// nobody has finished it, it answers that one again.
//
// Nothing is waited for: [SignIn.Wait] does, now or in a later run.
func (s *SignIn) Browser(ctx context.Context) (Code, error) {
	if s.Road == Issuer {
		return s.issuerBrowser(ctx)
	}

	return s.accountBrowser(ctx)
}

// Wait waits until the sign-in [SignIn.Browser] began is finished, and keeps it.
// A zero until waits until its code runs out; past any other it is [ErrPending],
// and the sign-in stays for the next call. A request in flight is given up on
// then too, and none is made where until has passed already.
func (s *SignIn) Wait(ctx context.Context, until time.Time) error {
	if s.Road == Issuer {
		return s.issuerWait(ctx, until)
	}

	return s.accountWait(ctx, until)
}

// HoldsName is whether the sign-in kept here for this server is a key that has
// not passed its end, made at the account app this one asks at, under the name
// this one asks for ([Asking.Name]). roster frees a name only from a sign-in
// that has ended, so such a one is what the account app refuses this for --
// unless it was ended somewhere else, which nothing kept here can tell.
func (s *SignIn) HoldsName() bool {
	if s.Road != Key || s.asking.Name == "" {
		return false
	}
	k, err := s.c.here()

	return err == nil && k.Road == Key && k.Way.Account == s.way.Account && k.Name == s.asking.Name
}

// Local signs in through a browser on this machine and waits for it. open is
// handed the address, and what it does with it -- open a browser, print it -- is
// the caller's; an error of its does not end the wait, since the person may
// still get there.
//
// Through the issuer the browser comes back here by itself, to a listener on
// loopback, and [Code.Code] is empty. At the account app there is a code to
// approve, and Local is [SignIn.Browser] and [SignIn.Wait].
func (s *SignIn) Local(ctx context.Context, open func(Code) error) error {
	if s.Road == Issuer {
		return s.issuerLocal(ctx, open)
	}
	c, err := s.accountBrowser(ctx)
	if err != nil {
		return err
	}
	_ = open(c)

	return s.accountWait(ctx, time.Time{})
}
