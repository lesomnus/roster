package authcmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/signin"
)

// statusResult is what `status --json` prints. The names are a contract with
// whoever reads them.
type statusResult struct {
	Status    string   `json:"status"`           // signed_in, unconfirmed, signed_out, failed
	Source    string   `json:"source,omitempty"` // env, token, issuer, key
	Account   string   `json:"account,omitempty"`
	Issuer    string   `json:"issuer,omitempty"`
	KeyName   string   `json:"keyName,omitempty"`
	KeyAt     string   `json:"keyAt,omitempty"` // the account app it was made at, and is ended at
	Allow     []string `json:"allow,omitempty"`
	Scope     string   `json:"scope,omitempty"`
	ExpiresAt string   `json:"expiresAt,omitempty"`
	Renews    *bool    `json:"renews,omitempty"`
	Error     string   `json:"error,omitempty"`
}

// NewCmdLogout is `<app> auth logout`: the kept token and the sign-in are
// removed here, and the sign-in is ended where it was made -- its tokens revoked
// at the issuer, its key at the account app.
//
// The issuer's go from here whatever it says, and whether it was told is said. A
// key is ended first, and where that could not be asked it is kept, and this
// fails, 7: nobody was signed out, and it is to be run again. A token made
// elsewhere is only forgotten: it is whoever made it that ends it.
func NewCmdLogout(of Of) *xli.Command {
	return &xli.Command{
		Name:  "logout",
		Brief: "sign out, here and where the sign-in was made",

		Handler: xli.OnRun(func(ctx context.Context, cmd *xli.Command, next xli.Next) error {
			ctx = xli.Into(ctx, cmd)
			a, err := of(ctx)
			if err != nil {
				return coded(err)
			}

			// Each is tried though the other failed.
			was, terr := a.Login().DropToken()
			told := true
			var st signin.State
			var lerr error
			if a.SignIn != nil {
				var serr error
				st, serr = a.SignIn.State()
				var ended bool
				ended, lerr = a.SignIn.Logout(ctx)
				if ended || !errors.Is(serr, signin.ErrNotSignedIn) {
					was, told = true, ended
				}
			}
			if err := errors.Join(terr, lerr); err != nil {
				return coded(err)
			}

			switch {
			case !was:
				cmd.Println("not signed in")
			case told:
				cmd.Println("signed out")
			case st.Road == signin.Key:
				cmd.Printf("signed out here; the key was not ended, and lasts until %s unless you remove %s from your keys at %s\n",
					st.Ends.Local().Format(time.RFC3339), clean(st.Name), clean(st.Account))
			default:
				cmd.Println("signed out here; the issuer was not told, and the sign-in lasts there until it expires")
			}
			if a.env() {
				cmd.Printf("%s is still set, and the commands are still sent with it\n", a.Env)
			}

			return next(ctx)
		}),
	}
}

// NewCmdStatus is `<app> auth status`: how this command line is signed in, until
// when, and as whom where the app can ask. It never prints a token or a key.
//
// It exits 4 when nobody is signed in, which is what a command would exit with
// that was refused for it. A sign-in kept here that the server says has ended is
// nobody signed in, and is said with why, since what was kept is still there. One
// the server could not be asked about is [unconfirmed], 7.
func NewCmdStatus(of Of) *xli.Command {
	return &xli.Command{
		Name:  "status",
		Brief: "say how this command line is signed in",

		Flags: flg.Flags{
			&flg.Switch{Name: "json", Brief: "print it as one JSON object"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cmd *xli.Command, next xli.Next) error {
			ctx = xli.Into(ctx, cmd)
			asJson, _ := flg.Find[bool](cmd, "json")
			res, lines, err := statusOf(ctx, of)
			err = coded(err)
			if asJson {
				if res.Status == "failed" || res.Status == unconfirmed || errors.Is(err, errEnded) {
					res.Error = err.Error()
				}
				err = errors.Join(err, printJson(cmd, res))
			} else {
				for _, v := range lines {
					cmd.Println(v)
				}
			}
			if err != nil {
				return err
			}

			return next(ctx)
		}),
	}
}

// statusOf is what `status` found, for a program and for a person.
func statusOf(ctx context.Context, of Of) (res statusResult, lines []string, err error) {
	failed := func(err error) (statusResult, []string, error) {
		return statusResult{Status: "failed", Source: res.Source}, lines, err
	}
	signedOut := func() (statusResult, []string, error) {
		return statusResult{Status: "signed_out"}, nil, signin.ErrNotSignedIn
	}

	// Of the credential all is said that is known here, but for the server's word.
	notAsked := func(err error) (statusResult, []string, error) {
		what := "token"
		if res.Source == string(signin.Issuer) || res.Source == string(signin.Key) {
			what = "sign-in"
		}
		res.Status = unconfirmed

		return res, lines, unasked(err, "the server could not be asked whether it takes the "+what, "ask again in a while")
	}

	a, err := of(ctx)
	if err != nil {
		return failed(err)
	}
	l := a.Login()
	from, err := l.Source()
	if err != nil {
		return failed(err)
	}
	res.Status = "signed_in"
	switch from {
	case pdcmd.SourceNone:
		return signedOut()
	case pdcmd.SourceEnv:
		res.Source = "env"
		lines = append(lines, "signed in with the token in "+a.Env)
	case pdcmd.SourceToken:
		res.Source = "token"
		lines = append(lines, "signed in with the token kept in "+a.TokenFile)
	case pdcmd.SourceSignIn:
		var stale error
		if a.Who != nil {
			// Renewed first, if it has to be: what the issuer would not renew
			// is a sign-in that ended, and not one the server refused.
			_, err := a.SignIn.Token(ctx)
			switch {
			case errors.Is(err, signin.ErrNotSignedIn):
				return signedOut()
			case errors.Is(err, authoidc.ErrIssuerUnavailable):
				stale = err
			case err != nil:
				return failed(err)
			}
		}
		st, err := a.SignIn.State()
		if errors.Is(err, signin.ErrNotSignedIn) {
			return signedOut()
		} else if err != nil {
			return failed(err)
		}
		lines = append(lines, signedIn(st, &res)...)
		if stale != nil {
			// Kept, and nothing to ask the server with until it is renewed.
			return notAsked(stale)
		}
	}

	ask := func(ctx context.Context) (string, error) { return a.who(ctx, l.Credentials()) }
	if from == pdcmd.SourceSignIn {
		ask = a.whoSignedIn
	}
	name, err := ask(ctx)
	if err != nil && from == pdcmd.SourceSignIn && over(err) {
		// Not the lines said so far: they are of a sign-in that is none.
		return statusResult{Status: "signed_out", Source: res.Source, Issuer: res.Issuer, KeyName: res.KeyName, KeyAt: res.KeyAt}, nil, errEnded
	}
	if err != nil && !refused(err) {
		// It said nothing of the credential, which is as it was: a sign-in
		// `login` kept and could not ask about ends here again.
		return notAsked(err)
	}
	if err != nil {
		return failed(notTaken(err))
	}
	if name != "" {
		res.Account = name
		lines = append(lines, "the server knows it as "+name)
	}

	return res, lines, nil
}

// signedIn is what a sign-in's state says, into `res` and in words.
func signedIn(st signin.State, res *statusResult) (lines []string) {
	res.Source, res.Renews = string(st.Road), &st.Renews
	at := ""
	if !st.Ends.IsZero() {
		res.ExpiresAt = st.Ends.UTC().Format(time.RFC3339)
		at = st.Ends.Local().Format(time.RFC3339)
	}

	if st.Road == signin.Key {
		res.KeyName, res.KeyAt, res.Scope = clean(st.Name), clean(st.Account), clean(st.Scope)
		for _, v := range st.Allow {
			res.Allow = append(res.Allow, clean(v))
		}
		lines = append(lines, fmt.Sprintf("signed in with the key %s, made at %s", res.KeyName, res.KeyAt))
		if len(res.Allow) > 0 {
			lines = append(lines, "it may call "+strings.Join(res.Allow, ", ")+", and nothing else")
		}

		return append(lines, "the key ends at "+at+", and is not renewed")
	}

	res.Issuer = clean(st.Issuer)
	lines = append(lines, fmt.Sprintf("signed in through %s, as its client %s", res.Issuer, clean(st.ClientId)))
	end := "the issuer gave the access token no end"
	if at != "" {
		end = "the access token ends at " + at
	}
	if st.Renews {
		return append(lines, end+", and renews itself")
	}

	return append(lines, end+", and is not renewed")
}
