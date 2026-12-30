package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/terminal"
)

// NewCmdSignIn is `roster sign-in`: a key for this terminal, without a clipboard.
//
// It prints a URL and eight characters, and waits. Somebody opens the URL in a
// browser they are already signed in at, types the characters, sees what the
// terminal asked to be allowed, and says yes; this then writes the key it is
// handed. RFC 8628, the device grant, which is the shape every CLI with a *go
// here and type this* screen uses -- and it is polling rather than anything
// cleverer, because the machine running this may have no browser and nothing
// that can be called back.
//
// # It talks to the account app, not to roster
//
// Which is the whole of the design and is `account/device.go`'s argument: a
// terminal holds no credential, roster answers nothing without one, and making it
// answer *something* without one would be an unmetered guessing surface with no
// frame to count against (`cmd/serve.go`, `Public`). The front door already holds
// a key, already knows which operator a host belongs to, and already mints an
// `rt_` as the person -- so it does the flow and roster does not change.
//
// So `--at` is an account app's base URL, and there is no `client.addr` in this
// command at all. What comes back is an ordinary tenant key: it belongs to the
// person who approved it, is never wider than they are, and is revoked from the
// same page as an app password; and it is a sign-in, so *sign out everywhere*
// ends it. With `--app` it is a key for that app
// (`ApiKey.app`), spent there and refused at roster; without, one of roster's.
func NewCmdSignIn(c *cmd.Config) *xli.Command {
	return &xli.Command{
		Name:  "sign-in",
		Brief: "a key for this terminal, approved in a browser",

		Flags: flg.Flags{
			&flg.String{
				Name:  "at",
				Brief: "the account app to sign in at, e.g. https://account.contoso.example",
			},
			&flg.String{
				Name:  "name",
				Brief: "what to call this terminal, unique among your keys",
			},
			&flg.String{
				Name:  "app",
				Brief: "the app the key is for, by its alias in the tenant; none is a key of roster's",
			},
			scopeFlag(),
			&flg.Strings{
				Name:  "allow",
				Brief: "the methods it may call; repeat it, or comma separate; with --app it may be left out",
			},
			&flg.String{
				Name:  "out",
				Brief: "write the key here instead of printing it",
			},
		},

		Handler: xli.OnRun(func(ctx context.Context, cl *xli.Command, next xli.Next) error {
			at, _ := flg.Find[string](cl, "at")
			if at == "" {
				return invocation(errors.New("--at: which account app to sign in at"))
			}
			name, _ := flg.Find[string](cl, "name")
			if name == "" {
				name, _ = os.Hostname()
			}

			scope, err := scopeOf(cl)
			if err != nil {
				return err
			}
			raw, _ := flg.Find[[]string](cl, "allow")
			allow, err := cmd.MethodsOf("--allow", raw)
			if err != nil {
				return invocation(err)
			}
			// Refused rather than defaulted, which is `roster key add`'s decision:
			// a credential nobody chose the reach of is either wider than somebody
			// meant or narrower than works. But for a key for an app, which may
			// allow nothing and says whose it is there.
			of, _ := flg.Find[string](cl, "app")
			if len(allow) == 0 && of == "" {
				return invocation(errors.New("--allow: what this terminal may call, e.g. /roster.MeService/Get; only a key for an app (--app) may allow nothing"))
			}

			// Over `https`, since what comes back is a key; `http` is taken
			// for this machine alone, which is a development rig.
			u, err := url.Parse(at)
			if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && thisMachine(u.Hostname()))) {
				return invocation(fmt.Errorf("--at %s: an https address of the account app; http is taken for this machine alone", at))
			}

			// A client that gives up on one request, which the default never
			// does: a front door that took a connection and said nothing held
			// this command for as long as it liked.
			//
			// What is said to the person -- where to go, what to type, that it
			// is waiting -- on standard error, and the key alone on standard
			// output. All of it was on standard output, so `roster sign-in …
			// > key` put the code to type in the file and nothing on the
			// terminal, and nobody could approve it (#284).
			say := func(format string, vs ...any) (int, error) { return fmt.Fprintf(cl.ErrWriter, format, vs...) }
			key, err := SignIn(ctx, say, &http.Client{Timeout: 30 * time.Second}, strings.TrimSuffix(at, "/"), name, of, scope, allow)
			if err != nil {
				return err
			}

			out, _ := flg.Find[string](cl, "out")
			if out == "" {
				// stdout, so `$(roster sign-in …)` is the key and nothing else --
				// the shape `roster key add` answers in, and for its reason.
				fmt.Fprintf(os.Stdout, "%s\n", key)
				say("this is the only time it is shown. `client.auth.credential` is where a configuration reads one, as ${file:/path} where it is kept in a file.\n")

				return nil
			}

			if err := keep(out, key); err != nil {
				return err
			}
			say("written to %[1]s. `client.auth.credential: ${file:%[1]s}` reads it.\n", out)

			return nil
		}),
	}
}

// keep writes a key a terminal was handed into the file `--out` names.
//
// `0600` in a directory made at `0700`: it is a credential, and the file is the
// only thing keeping it. Through [writeKey] -- written beside and moved into
// place -- because that is what makes the mode true. It was `os.WriteFile`
// with `0600`, which is the mode of a file it **creates**: one that is already
// there keeps its own, and the file a second sign-in writes to is the one the
// first left, or one somebody made by hand, readable by whoever it was
// readable by (#276).
func keep(out, key string) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return err
	}

	return writeKey(out, key)
}

// SignIn walks the flow: begin, say where to go, and wait until somebody has
// answered or the code has run out.
//
// A caller of `terminal`, the client an app imports, and in the same words it
// always said. Exported, and taking both the printer and the client, for one
// reason: this and `account/device.go` were written from the same document,
// which is exactly when two halves drift -- one of them renames `user_code` or
// stops sending `authorization_pending` and nothing notices.
// `account/device_test.go` drives this against the real front door, so the two
// are held together by a test rather than by both having been read once.
//
// `app` is the app the key is for, by its alias in the tenant the front door
// answers for (`ApiKey.app`), and empty is a key of roster's: then it is not
// sent, and the request is the one it always was. `scope` is the app's own word
// about the key (`ApiKey.scope`), sent as it is given, and not sent when empty;
// the front door refuses one with no app. It sends no `date_expired` or
// `delegate`; `terminal.Asking` has them.
//
// It always sends `sign_in`: this is somebody signing in at the terminal they
// are at, so the key ends when they sign out everywhere (`ApiKey.sign_in`). A
// key for a script is `roster me issue-key`, which says nothing of the kind.
func SignIn(ctx context.Context, say func(string, ...any) (int, error), cl *http.Client, at, name, app, scope string, allow []string) (string, error) {
	door := terminal.Account{At: at, Http: cl}

	v, err := door.Begin(ctx, terminal.Asking{Name: name, App: app, Allow: allow, Scope: scope, SignIn: true})
	if no := (*terminal.Refused)(nil); errors.As(err, &no) {
		return "", fmt.Errorf("%s: %s", at, no.Words)
	}
	if err != nil {
		return "", err
	}

	// The code first and on its own line, because it is what somebody is about to
	// type, and the complete URL after it for anybody whose terminal makes a link
	// clickable -- RFC 8628 §3.3.1's `verification_uri_complete`, which is the
	// same thing a QR code carries.
	_, _ = say("\n  open      %s\n  and type  %s\n\n", v.VerificationUri, v.UserCode)
	if v.VerificationUriComplete != "" {
		_, _ = say("  or open   %s\n\n", v.VerificationUriComplete)
	}
	_, _ = say("waiting, for up to %s...\n", time.Until(v.Expires).Round(time.Second).String())

	key, err := door.Wait(ctx, v)
	var no *terminal.Refused
	switch {
	case err == nil:
		return key, nil
	case errors.As(err, &no) && no.Status == http.StatusBadRequest:
		// Somebody said yes and roster would not make the key, in the
		// sentence the page they said it at showed them: a method they do
		// not hold, a name they already use. The code is finished, so
		// waiting would be for its clock.
		return "", fmt.Errorf("roster would not make the key: %s", no.Words)
	case errors.As(err, &no):
		return "", fmt.Errorf("%s: %s", at, no.Words)
	case ctx.Err() != nil:
		return "", context.Cause(ctx)
	}

	// `terminal.ErrDenied` and `terminal.ErrExpired` are said in this
	// command's words already.
	return "", err
}

// thisMachine is whether a host is this machine's own name for itself.
func thisMachine(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}
