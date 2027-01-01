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
	Status string `json:"status"` // signed_in, unconfirmed, signed_out, failed
	credential
	person
	Error string `json:"error,omitempty"`

	// Waiting is a sign-in kept behind the token the commands are sent with,
	// until the server has taken it.
	Waiting *credential `json:"waiting,omitempty"`
}

// credential is what a call may be sent with, and what can be said of it. As
// `source` in what is printed it is what the next command is sent with.
type credential struct {
	Source    string   `json:"source,omitempty"` // env, token, issuer, key
	Issuer    string   `json:"issuer,omitempty"`
	KeyName   string   `json:"keyName,omitempty"`
	KeyAt     string   `json:"keyAt,omitempty"` // the account app it was made at, and is ended at
	Allow     []string `json:"allow,omitempty"`
	Scope     string   `json:"scope,omitempty"`
	ExpiresAt string   `json:"expiresAt,omitempty"`
	Renews    *bool    `json:"renews,omitempty"`
}

// NewCmdLogout is `<app> auth logout`: the kept token and the sign-in are
// removed here, and the sign-in is ended where it was made -- its tokens revoked
// at the issuer, its key at the account app.
//
// The issuer's go from here whatever it says, and whether it was told is said. A
// key is ended first, and where that could not be asked it is kept, and this
// fails, 7: nobody was signed out, and it is to be run again. A token made
// elsewhere is only forgotten: it is whoever made it that ends it.
//
// A login an earlier version of the app kept ([Auth.FormerLoginFile]) is ended
// with them where it is of the same issuer and client, and is said on standard
// error alone.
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

			a.warnLegacyToken(ctx)
			// Before the sign-in goes, which is what says whose that file is.
			a.endFormer(ctx)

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
			if terr != nil && lerr != nil {
				// Two things that failed, and two sentences. The code is the
				// sign-in's where that is no answer yet: run again it is ended,
				// and what is said then is the token.
				return coded(worded{errors.Join(lerr, terr), fmt.Sprintf("%s; %s", terr, lerr)})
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
// that was refused for it, and says so in its own words, with the command that
// signs in. A sign-in kept here that the server says has ended is nobody signed
// in, and is said with why, since what was kept is still there. So is nobody
// signed in where there is no sign-in this time ([Auth.NoSignIn]). One the
// server could not be asked about is [unconfirmed], 7.
//
// It is also what finishes a `login` that could not ask: a sign-in kept behind a
// token is asked about again, and takes the token's place or is undone.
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
		return statusResult{Status: "failed", credential: credential{Source: res.Source}, Waiting: res.Waiting}, lines, err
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
	a.warnLegacyToken(ctx)
	a.warnFormer(ctx)
	signedOut := func() (statusResult, []string, error) {
		return statusResult{Status: "signed_out"}, nil, a.notSignedIn(ctx)
	}
	l := a.Login()
	from, err := l.Source()
	if err != nil {
		return failed(err)
	}
	res.Status = "signed_in"
	switch from {
	case pdcmd.SourceNone:
		if a.NoSignIn != "" {
			// In words of its own: [signin.ErrNotSignedIn] says to sign in
			// again, which is a `login` that refuses them.
			err := worded{signin.ErrNotSignedIn, "not signed in; there is no sign-in here: " + a.NoSignIn}

			return statusResult{Status: "signed_out", Error: clean(err.Error())}, nil, err
		}

		return signedOut()
	case pdcmd.SourceEnv:
		// A sign-in kept here is not asked about under it, one that waits behind
		// a token included. `login` refuses while it is set, so whoever set it
		// did so after and means it, and nothing they keep is changed for it.
		res.Source = "env"
		lines = append(lines, "signed in with the token in "+a.Env)
	case pdcmd.SourceToken:
		if a.SignIn != nil {
			// A token with a sign-in behind it is one thing: a sign-in the
			// server has yet to take ([login.taken]). Each otherwise ends the
			// other, a sign-in that was taken with UseSignIn and a token that
			// is kept before it is.
			if st, err := a.SignIn.State(); err == nil {
				return a.waited(ctx, st)
			}
		}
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
		lines = append(lines, signedIn(st, &res.credential)...)
		if stale != nil {
			// Kept, and nothing to ask the server with until it is renewed.
			return notAsked(stale)
		}
	}

	ask := func(ctx context.Context) (person, error) { return a.who(ctx, l.Credentials()) }
	if from == pdcmd.SourceSignIn {
		ask = a.whoSignedIn
	}
	who, err := ask(ctx)
	if err != nil && from == pdcmd.SourceSignIn && over(err) {
		// Not the lines said so far: they are of a sign-in that is none.
		return statusResult{Status: "signed_out", credential: credential{Source: res.Source, Issuer: res.Issuer, KeyName: res.KeyName, KeyAt: res.KeyAt}}, nil, errEnded
	}
	if err != nil && !refused(err) {
		// It said nothing of the credential, which is as it was: a sign-in
		// `login` kept and could not ask about ends here again.
		return notAsked(err)
	}
	if err != nil {
		// Keep the source visible without announcing a refused credential
		// as signed in.
		lines = nil
		switch from {
		case pdcmd.SourceEnv:
			lines = []string{"the commands are sent with the token in " + a.Env}
		case pdcmd.SourceToken:
			lines = []string{"the commands are sent with the token kept in " + a.TokenFile}
		}
		return failed(notTaken(err))
	}
	res.person = who
	lines = append(lines, who.lines()...)

	return res, lines, nil
}

// notSignedIn is nobody being signed in, in this command's words.
// [signin.ErrNotSignedIn] is still what it is, and its own sentence is not said:
// that names the package it is of, and tells somebody to sign in again who may
// never have signed in here. The command that signs in is said with it where
// this app has one.
func (a *Auth) notSignedIn(ctx context.Context) error {
	words := "not signed in"
	switch {
	case a.SignIn != nil:
		words += fmt.Sprintf("; `%s` signs in", sibling(xli.From(ctx), "login"))
	case a.TokenFile != "":
		words += fmt.Sprintf("; `%s --with-token` takes a token", sibling(xli.From(ctx), "login"))
	}

	return worded{signin.ErrNotSignedIn, words}
}

// waited is a sign-in kept behind a token, asked about again: what [login.taken]
// does on the server's answer is done here on it.
func (a *Auth) waited(ctx context.Context, st signin.State) (statusResult, []string, error) {
	var c credential
	of := signedIn(st, &c)
	now := "the commands are sent with the token kept in " + a.TokenFile
	res := statusResult{credential: credential{Source: "token"}, Waiting: &c}
	undone := func(err error) (statusResult, []string, error) {
		ok, err := a.undone(ctx, err)
		if ok {
			res.Waiting = nil
		}
		res.Status = "failed"

		return res, nil, err
	}

	// Renewed first, as statusOf has it, and what is said is of what came of it.
	_, err := a.SignIn.Token(ctx)
	if st, serr := a.SignIn.State(); err == nil && serr == nil {
		c = credential{}
		of = signedIn(st, &c)
	}
	left := func(err error) error { return worded{err, err.Error() + "; " + now + ", which is as it was"} }
	switch {
	case errors.Is(err, signin.ErrNotSignedIn):
		return undone(left(worded{err, "the sign-in ended before the server had taken it"}))
	case errors.Is(err, authoidc.ErrIssuerUnavailable):
	case err != nil:
		res.Status = "failed"

		return res, nil, err
	}
	var who person
	if err == nil {
		who, err = a.whoSignedIn(ctx)
	}
	switch {
	case refused(err):
		return undone(left(notTaken(err)))
	case err != nil:
		res.Status = unconfirmed

		return res, append([]string{now + ", until the server has taken the sign-in"}, of...),
			unasked(err, "the server could not be asked whether it takes the sign-in", now+" until it has; ask again in a while")
	}
	if _, err := a.Login().UseSignIn(); err != nil {
		return undone(stillSent(err))
	}

	of = append(of, "the token kept before it gave way to it, and is removed")

	return statusResult{Status: "signed_in", credential: c, person: who}, append(of, who.lines()...), nil
}

// signedIn is what a sign-in's state says, into `res` and in words.
func signedIn(st signin.State, res *credential) (lines []string) {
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
