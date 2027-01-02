// Package authcmd is an app's `auth` command, ready to mount: `<app> auth
// login`, `<app> auth logout`, `<app> auth status`.
//
//	app := &xli.Command{Name: "widget", Commands: xli.Commands{
//		authcmd.NewCmdAuth(func(ctx context.Context) (*authcmd.Auth, error) {
//			server := configOf(ctx).Server // where the app keeps its server's address
//			a, err := authcmd.New("widget", server)
//			if err != nil {
//				return nil, err
//			}
//			a.Who = who // ask the app's server who a credential is
//			return a, nil
//		}),
//	}}
//
// The app says its name and its server's address, and nothing of how a person
// signs in: that is asked of the server (`terminal.Way`), and which ways there
// are, what each asks, and what is kept are `signin`'s. What is here is the
// asking and the printing, which is all of it: lines are printed and lines are
// read, with no menu, no cursor moved, and no library for either, so it reads
// the same over SSH, in a CI log and to a screen reader. An app that wants it to
// look otherwise draws its own over `signin` and takes none of this.
//
// # Asked, or told
//
// At a terminal, `login` asks whether the person signs in here or in a browser,
// where their tenant lets them do either; where a browser is all there is, it
// goes on to that and asks nothing. Everything it asks can be said ahead
// instead, by a flag, or a file, or standard input for the secrets, and where
// standard input is no terminal nothing is ever asked: what is missing is
// refused, by the flag's name. A secret is never a flag's value, which is in the
// shell's history and in `ps`.
//
// What a person is told and asked goes to standard error, and what came of it to
// standard output. Nothing a sign-in carries is printed anywhere, but for what
// setting an authenticator app up is: its secret and its recovery codes, which
// the person has to be shown, at a terminal alone -- where standard input is a
// terminal and so is standard error, which they are written to. With either
// not, `2>>login.log` say, nothing is set up.
//
// # What it exits with
//
// As `pdcmd.ExitCode` has it:
//
//	1  it failed, or the person said no -- a file of this machine's that could
//	   not be read or written among them
//	2  what was asked is wrong, or an answer was needed and nobody is there to give it
//	4  refused: a wrong password or code, an address that signs in through its
//	   directory, a server that did not take the sign-in, though the sign-in
//	   could then not be ended, nobody signed in
//	6  this way is not one here: no password, no terminals, no second proof to be
//	   given at a terminal, a server that names somewhere to sign in that the app
//	   did not pin
//	7  no answer yet: a sign-in still pending, too many tries, nobody reached --
//	   a sign-in made, kept, and not yet taken by a server that could not be
//	   asked about it among them, which `--json` calls `unconfirmed`
//
// # A sign-in the server has yet to take
//
// `login` asks the server of the sign-in it made where the app can ([Auth.Who]),
// and where the server could not be asked keeps it. A token kept before it is
// kept too, and is what the commands are sent with until the server has taken
// the sign-in. `status` asks again: taken, the token gives way; refused, the
// sign-in is undone and the token left.
//
// In `--json`, `source` is what the next command is sent with, and `waiting` is
// the sign-in where that is kept behind a token. So `unconfirmed` with no
// `waiting` is a sign-in the commands are sent with already.
//
// # The sign-in an earlier version kept
//
// An app that signed people in with payday's `authoidc.Terminal` before it took
// this left that login in a file of its own, which nothing here reads as a
// sign-in and whose refresh token may be good still ([Auth.FormerLoginFile]).
// `login`, once the server has taken the sign-in, and `logout` end it where it
// is of the issuer and the client of the sign-in kept here, and leave it
// otherwise; `status` leaves it always. Each says so on standard error, and
// neither standard output nor the exit code is another for it.
package authcmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"syscall"
	"unicode"

	"github.com/lesomnus/xli"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pderr"

	"github.com/lesomnus/roster/signin"
	"github.com/lesomnus/roster/terminal"
)

// Auth is what an app says of its command line's sign-in.
//
// A call is sent with the first of the variable, the kept token, and the
// sign-in there is, as `pdcmd.Login` has it.
type Auth struct {
	// SignIn is how a person signs in. Nil is an app with no such way: its
	// `login` takes a token alone. An app that has one, and cannot make it this
	// time, says why in NoSignIn. Where the app pins where that is, it is
	// pinned there (`signin.Config.Pinned`, [Pinned]).
	SignIn *signin.Client

	// NoSignIn is why there is no sign-in this time, of an app that does sign
	// people in and left SignIn nil: "needs the server's HTTPS address
	// (WIDGET_SERVER=https://host)", say. `login` refuses with it, as it is
	// written here, and `status` says it where nobody is signed in. Without it
	// the person is told that this command line takes a token alone, when it is
	// one setting that is missing. An error from [Of] would say it too, and
	// would take `status`, `logout` and `login --with-token` with it.
	//
	// Empty is an app that takes a token alone by design. Beside a SignIn it is
	// not read.
	NoSignIn string

	// TokenFile is where `login --with-token` keeps what it is given. Empty is
	// a command line that keeps none. When overriding the path chosen by New,
	// give each server a separate file.
	TokenFile string

	legacyTokenFile string

	// FormerLoginFile is where an earlier version of the app, one that signed
	// people in with payday's `authoidc.Terminal`, kept its login. [New] sets
	// it to `authoidc.DefaultLoginFile` of the app's name; an app that gave
	// `authoidc.TerminalConfig.File` a path of its own sets that path.
	//
	// `login` and `logout` end what is in it, where it is of the issuer and the
	// client of the sign-in kept here (`signin.Client.EndFormer`), and say what
	// came of it. Any other is left as it is and warned about, as all are where
	// SignIn is nil. `status` only warns.
	//
	// Empty turns this off: no file is looked at, and nothing is said.
	FormerLoginFile string

	// Env names the environment variable a token is read from ahead of
	// anything kept, `WIDGET_TOKEN` for an app named widget. Empty reads none,
	// and a variable that is blank is one that is not set.
	Env string

	// MethodSets gives --allow a name for a list of full RPC method names.
	// For example, "read" might name the app's Get and List methods. The
	// command expands the list before opening a sign-in. A key already
	// issued never picks up a method added to the set in a later release.
	// A set is nonempty and contains neither patterns nor other sets.
	MethodSets map[string][]string

	// Who asks the app's server who a credential is, and answers what to call
	// them, which is never nothing. Optional.
	//
	// With it a sign-in is done when the server has taken it, and undone when
	// the server refused it, `Unauthenticated` or `PermissionDenied`: an
	// identity store signs in everybody it knows, which is more people than
	// the app does, and a pasted token may be half of one. Where the server
	// could not be asked -- any other error -- the sign-in is kept and the
	// command exits 7, since by then it has ended the one it took the place
	// of; a token kept before it stays, and is what the commands are sent
	// with until `status` has the server's answer. A pasted token is not kept
	// then. The credential is the one to ask with, and not [Auth.Credentials],
	// which may still be somebody else.
	//
	// A `PermissionDenied` it returns is read as the app's no to the person,
	// unless it carries payday's `METHOD_NOT_GRANTED` (`pderr.MethodNotGranted`):
	// the server took the credential but it cannot call this method. This
	// applies to a pasted token too, even when its grant names no method.
	// Neither the person's admission nor any other permission is known.
	// So the error has to be what this server said of this credential. One whose
	// server calls another with a credential of its own, and answers with what
	// that one said, hands this the reason about the wrong credential, and a
	// person the app never admitted is told that they are signed in.
	Who func(ctx context.Context, cred credentials.PerRPCCredentials) (string, error)
}

// Of is the app's [Auth], made when a command runs -- after its configuration
// is read, which is where the server's address is.
//
// The context carries the command that is running (`xli.From`), so that an app
// may append a flag of its own to a command answered here, `--server` say, and
// read it.
type Of func(ctx context.Context) (*Auth, error)

// Option is what an app says to [New] beside its name and its server.
type Option func(*signin.Config)

// Pinned is where the app's people sign in, for an app that knows
// (`signin.Config.Pinned`): `login` signs in there, and exits 6 at a server that
// names anywhere else, with nothing sent to it.
func Pinned(w terminal.Way) Option { return func(c *signin.Config) { c.Pinned = w } }

// New keeps a sign-in under the app's name and a pasted token under both
// the app's name and the exact server address. The variable is `<APP>_TOKEN`.
func New(app, server string, opts ...Option) (*Auth, error) {
	file, err := signin.DefaultFile(app)
	if err != nil {
		return nil, err
	}
	token, err := pdcmd.DefaultTokenFile(app)
	if err != nil {
		return nil, err
	}
	former, err := authoidc.DefaultLoginFile(app)
	if err != nil {
		return nil, err
	}
	conf := signin.Config{Server: server, File: file}
	for _, f := range opts {
		f(&conf)
	}
	c, err := signin.New(conf)
	if err != nil {
		return nil, err
	}

	// Match signin's server comparison, including any path or port. Hash the
	// address so no part of it is interpreted as a path on this machine.
	return &Auth{
		SignIn:          c,
		TokenFile:       fmt.Sprintf("%s-%x", token, sha256.Sum256([]byte(conf.Server))),
		legacyTokenFile: token,
		FormerLoginFile: former,
		Env:             strings.ToUpper(strings.ReplaceAll(app, "-", "_")) + "_TOKEN",
	}, nil
}

func (a *Auth) warnLegacyToken(ctx context.Context) {
	if a.legacyTokenFile == "" || !strings.HasPrefix(a.TokenFile, a.legacyTokenFile+"-") {
		return
	}
	// The old file names no server. Never open, move or remove it.
	if _, err := os.Lstat(a.legacyTokenFile); err == nil {
		fmt.Fprintf(xli.From(ctx).ErrWriter, "Ignoring the old token file %q because it names no server. Sign in to the intended server and remove the old file.\n", a.legacyTokenFile)
	}
}

// formerKept is whether there is a file where an earlier version kept its login.
func (a *Auth) formerKept() bool {
	if a.FormerLoginFile == "" {
		return false
	}
	_, err := os.Lstat(a.FormerLoginFile)

	return err == nil
}

// warnFormer says that there is one, and neither opens it nor asks anybody.
func (a *Auth) warnFormer(ctx context.Context) {
	if !a.formerKept() {
		return
	}
	cmd := xli.From(ctx)
	fmt.Fprintf(cmd.ErrWriter, "An earlier version of this command line kept a sign-in in %q, which may still work. `%s` and `%s` end it where it is of the issuer and client signed in through here.\n",
		a.FormerLoginFile, sibling(cmd, "login"), sibling(cmd, "logout"))
}

// endFormer ends the login an earlier version kept, where it can be told to be
// of the sign-in kept here, and says what came of it. In fixed words: nothing of
// the file and nothing of the issuer's answer is in them. That it could not be
// ended is a warning and no failure of the command's.
func (a *Auth) endFormer(ctx context.Context) {
	was, err := signin.FormerNone, error(nil)
	if a.SignIn != nil {
		was, err = a.SignIn.EndFormer(ctx, a.FormerLoginFile)
	} else if a.formerKept() {
		// No sign-in to hold it against.
		was = signin.FormerLeft
	}

	w := xli.From(ctx).ErrWriter
	switch {
	case err != nil:
		fmt.Fprintf(w, "The sign-in an earlier version of this command line kept in %q could not be removed: %s. It may still work until it expires.\n", a.FormerLoginFile, clean(err.Error()))
	case was == signin.FormerEnded:
		fmt.Fprintf(w, "The sign-in an earlier version of this command line kept in %q was ended at the issuer, and the file removed.\n", a.FormerLoginFile)
	case was == signin.FormerUntold:
		fmt.Fprintf(w, "The sign-in an earlier version of this command line kept in %q was removed here, and the issuer did not confirm that it ended: it may still work there until it expires. Revoking this app under Connected apps at your account page, or signing out everywhere, ends it.\n", a.FormerLoginFile)
	case was == signin.FormerLeft:
		fmt.Fprintf(w, "An earlier version of this command line kept a sign-in in %q. It is not of the issuer and client signed in through here, or does not read, so it is left as it is and nothing was sent anywhere. It may still work until it expires. To end it, sign out with the earlier version, revoke this app under Connected apps at your account page, or sign out everywhere; then remove the file.\n", a.FormerLoginFile)
	}
}

// Login is the same as payday has it, for the app's other commands to be sent
// as.
func (a *Auth) Login() *pdcmd.Login {
	l := &pdcmd.Login{TokenFile: a.TokenFile, Env: a.Env}
	if a.SignIn != nil {
		// Else an interface that holds a nil, which is not a nil interface.
		l.SignIn = a.SignIn
	}

	return l
}

// Credentials are what the app's other commands dial with, over transport
// security only.
func (a *Auth) Credentials() credentials.PerRPCCredentials { return a.Login().Credentials() }

// NewCmdAuth is `<app> auth`, with the three under it.
func NewCmdAuth(of Of) *xli.Command {
	return &xli.Command{
		Name:  "auth",
		Brief: "sign in and out",

		Commands: xli.Commands{NewCmdLogin(of), NewCmdLogout(of), NewCmdStatus(of)},
	}
}

// person is what the server said of whoever a credential is.
type person struct {
	Account          string `json:"account,omitempty"`
	MethodNotGranted bool   `json:"methodNotGranted,omitempty"`
}

// lines is that in words, after how the sign-in was made.
func (p person) lines() []string {
	switch {
	case p.MethodNotGranted:
		return []string{notAskedOf}
	case p.Account != "":
		return []string{"the server knows it as " + p.Account}
	}

	return nil
}

// notAskedOf says what was answered and no more: the server found whose the key
// is and takes it, and refused the method for the key's own list, before the
// app's policy or its handler had a word on the person.
const notAskedOf = "the server takes the key, which may not ask who it is: the app itself was not asked about the person"

// who asks the server who cred is; nobody when the app has no way to ask.
func (a *Auth) who(ctx context.Context, cred credentials.PerRPCCredentials) (person, error) {
	if a.Who == nil {
		return person{}, nil
	}
	v, err := a.Who(ctx, cred)
	// Only the server knows the grant on a pasted token. Its typed refusal
	// of this method says it accepted this credential, even when the token
	// came from the environment or from a previous run.
	if status.Code(err) == pderr.MethodNotGranted.Code() && pderr.ReasonOf(err) == pderr.MethodNotGranted {
		return person{MethodNotGranted: true}, nil
	}

	return person{Account: clean(v)}, err
}

// whoSignedIn asks about the sign-in alone, even with a token ahead of it.
func (a *Auth) whoSignedIn(ctx context.Context) (person, error) {
	return a.who(ctx, (&pdcmd.Login{SignIn: a.SignIn}).Credentials())
}

// undo ends the sign-in that is kept, here and where it was made. Done though
// the command was interrupted, which is halfway through by then.
func (a *Auth) undo(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*authoidc.IssuerTimeout)
	defer cancel()
	_, err := a.SignIn.Logout(ctx)

	return err
}

// undone is err, for which the sign-in that is kept is undone, and whether it
// was. One that was not is said beside err, with what ends it: it is still kept
// here, and a key is alive in the person's list.
//
// The exit code is err's, so what undoing failed with is in the words and not in
// the chain. An account app that was not reached is no answer yet, 7, and a
// program told that asks again, when the answer it is waiting for has come: the
// server refused the sign-in, 4, and will again.
func (a *Auth) undone(ctx context.Context, err error) (bool, error) {
	uerr := a.undo(ctx)
	if uerr == nil {
		return true, err
	}
	ends := fmt.Sprintf("`%s` ends it", sibling(xli.From(ctx), "logout"))
	if st, serr := a.SignIn.State(); serr == nil && st.Road == signin.Key {
		ends += fmt.Sprintf(", or removing %s from your keys at %s", clean(st.Name), clean(st.Account))
	}

	return false, worded{err, fmt.Sprintf("%s; %s; %s", err, uerr, ends)}
}

// sibling is the command beside cmd, by its path: `widget auth status`.
func sibling(cmd *xli.Command, name string) string {
	if p := cmd.Parent(); p != nil {
		return (&xli.UsageError{Cmd: p}).Path() + " " + name
	}

	return "auth " + name
}

func (a *Auth) env() bool { return a.Env != "" && strings.TrimSpace(os.Getenv(a.Env)) != "" }

// clean is a name or a sentence of somebody else's on its way to a terminal:
// nothing in it moves the cursor, colours or reorders the line.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return -1
		}

		return r
	}, s)
}

// exitError is an error that says what the process exits with
// (`pdcmd.ExitCode`).
type exitError struct {
	error
	code int
}

func (e exitError) ExitCode() int { return e.code }
func (e exitError) Unwrap() error { return e.error }

// said is an error with its words cleaned, and all else about it.
type said struct {
	error
}

func (e said) Error() string { return clean(e.error.Error()) }
func (e said) Unwrap() error { return e.error }

// unreached is whether err is that somebody else was not reached: a connection
// that was refused, a name nobody has, a time that ran out, a request the HTTP
// client could not have answered. gRPC's are statuses, which `pdcmd.ExitCode`
// reads itself.
//
// It is a [net.Error], but for one that is this machine's own. A [syscall.Errno]
// has the methods of a net.Error whatever it is of, so a file that may not be
// written would be a server to try again. So the errors a file or a system call
// is told with end the look, and what the network wraps them in -- which comes
// first, from the outside -- is found before them.
func unreached(err error) bool {
	switch v := err.(type) {
	case nil, *fs.PathError, *os.LinkError, *os.SyscallError, syscall.Errno:
		return false
	case net.Error:
		return true
	case interface{ Unwrap() error }:
		return unreached(v.Unwrap())
	case interface{ Unwrap() []error }:
		return slices.ContainsFunc(v.Unwrap(), unreached)
	}

	return false
}

// coded gives an error of a sign-in its exit code, where it has one, and takes
// out of its words what somebody else may have put there. Which it was is in the
// package's own document.
func coded(err error) error {
	if err == nil {
		return nil
	}
	is := func(vs ...error) bool {
		for _, v := range vs {
			if errors.Is(err, v) {
				return true
			}
		}

		return false
	}
	var (
		usage  *xli.UsageError
		named  interface{ ExitCode() int }
		many   *signin.TooMany
		routed *signin.Routed
		no     *signin.Refused
		code   int
	)
	switch {
	case errors.As(err, &usage), errors.As(err, &named):
		return err
	case is(signin.ErrPassword, signin.ErrCode, signin.ErrNotSignedIn), errors.As(err, &routed):
		code = 4
	case is(signin.ErrNoPassword, signin.ErrSetUp, signin.ErrTerminalOff, signin.ErrNoKeys, signin.ErrElsewhere, terminal.ErrNoWay):
		code = 6
	case is(signin.ErrPending), errors.As(err, &many):
		code = 7
	case is(signin.ErrDeclined, context.Canceled):
		code = 1
	case errors.As(err, &no) && (no.Status == http.StatusUnauthorized || no.Status == http.StatusForbidden):
		code = 4
	case errors.As(err, &no) && no.Status >= 500, unreached(err):
		code = 7
	default:
		return said{err}
	}

	return exitError{said{err}, code}
}
