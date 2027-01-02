package authcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"

	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/rbac"

	"github.com/lesomnus/roster/signin"
)

// loginResult is what `login --json` prints. The names are a contract with
// whoever reads them.
type loginResult struct {
	Status                  string `json:"status"` // signed_in, unconfirmed, pending, failed
	VerificationUri         string `json:"verificationUri,omitempty"`
	VerificationUriComplete string `json:"verificationUriComplete,omitempty"`
	UserCode                string `json:"userCode,omitempty"`
	ExpiresAt               string `json:"expiresAt,omitempty"`
	person
	Error string `json:"error,omitempty"`

	// Of a sign-in that was made: what the next command is sent with, and the
	// sign-in where that is not it, as [statusResult] has the two.
	Source  string      `json:"source,omitempty"`
	Waiting *credential `json:"waiting,omitempty"`
}

// unconfirmed is a status of its own, of `login` and of `status`: a credential
// is kept here, and the server could not be asked whether it takes it.
// `signed_in` would be read as the server's yes by a program that looks at
// nothing else, and `failed` as there being nothing kept. The exit code is 7,
// and `error` says why. Which credential it is of is `waiting` where that is
// there, and `source` where it is not.
const unconfirmed = "unconfirmed"

func printJson(cmd *xli.Command, v any) error {
	e := json.NewEncoder(cmd.Writer)
	e.SetEscapeHTML(false) // the address has `&` in it, and is read by people too

	return e.Encode(v)
}

// tokenLimit is the most `--with-token` reads.
const tokenLimit = 16 << 10

// tries is how often a person is asked for a password and a code before it ends.
const tries = 3

// NewCmdLogin is `<app> auth login`: a sign-in kept for the commands after it.
//
// With no flag, at a terminal, it asks which way in, where one of them is carried
// out here, and goes on to a browser where none is. A flag says the way instead,
// and nothing of it is asked twice:
//
//   - `--user` signs in here, with a name or an address and a password, which
//     `--password-file` says where to find; and with a second proof where one is
//     asked for, `--code-file`, which `--recovery` says is a recovery code, and
//     `--code-name` whose where the person has several apps. What
//     an issuer asks the person to agree to is agreed to by `--agree`, and by
//     nothing else unsaid.
//   - `--browser` opens one on this machine and waits, `--no-browser` prints the
//     address of the same, and `--device` shows a code to approve in one
//     anywhere.
//   - `--no-wait` and `--wait` are the last in two runs, for an agent, whose
//     person sees what a command said once it has ended.
//   - `--with-token` takes a token made elsewhere, on standard input.
//
// `--allow`, `--scope`, `--name` and `--days` are about what it ends with: a key
// for those methods, and no more (`signin.Asking`).
func NewCmdLogin(of Of) *xli.Command {
	return &xli.Command{
		Name:  "login",
		Brief: "sign in, here or in a browser, or with a token",

		Flags: flg.Flags{
			&flg.String{Name: "user", Brief: "sign in here, as this name or address, with a password"},
			&flg.String{Name: "password-file", Brief: "read the password from this file, or a line of standard input for -"},
			&flg.String{Name: "code-file", Brief: "read the second proof from this file, or a line of standard input for -"},
			&flg.String{Name: "code-name", Brief: "which of your authenticator apps that proof is from, where you have several"},
			&flg.Switch{Name: "recovery", Brief: "the second proof is a recovery code, and not an authenticator app's"},
			&flg.Switch{Name: "agree", Brief: "agree to what the issuer asks for this command line, without being asked"},

			&flg.Switch{Name: "browser", Brief: "sign in in a browser on this machine"},
			&flg.Switch{Name: "no-browser", Brief: "print the address to open, and open nothing"},
			&flg.Switch{Name: "device", Brief: "approve a code in a browser elsewhere, as over SSH"},
			&flg.Switch{Name: "no-wait", Brief: "begin a sign-in to approve elsewhere, and end without waiting for it"},
			&flg.Int{Name: "wait", Brief: "wait this many seconds for a sign-in to be approved elsewhere, and exit 7 if it is not"},

			&flg.Switch{Name: "with-token", Brief: "read a token made elsewhere from standard input, and keep it"},

			&flg.Strings{Name: "allow", Brief: "limit the key to a method or a set named by the app. Repeat to combine them"},
			&flg.String{Name: "scope", Brief: "end with a key that carries this, for the app to read"},
			&flg.String{Name: "name", Brief: "what to call the key in your list of keys"},
			&flg.Int{Name: "days", Brief: "how many days the key lasts; 90 when not said"},

			&flg.Switch{Name: "json", Brief: "print what came of it as one JSON object"},
		},

		Handler: xli.OnRun(func(ctx context.Context, cmd *xli.Command, next xli.Next) error {
			ctx = xli.Into(ctx, cmd)
			res, err := (&login{cmd: cmd, asker: askerOf(cmd)}).run(ctx, of)
			err = coded(err)
			if asJson, _ := flg.Find[bool](cmd, "json"); asJson {
				switch {
				case err != nil && res.Status == "":
					res = loginResult{Status: "failed", Error: err.Error()}
				case err != nil && res.Status == unconfirmed:
					res.Error = err.Error()
				}
				err = errors.Join(err, printJson(cmd, res))
			} else if err == nil && res.Status == "signed_in" {
				if res.Account != "" {
					cmd.Println("signed in as " + res.Account)
				} else {
					cmd.Println("signed in")
				}
				if res.MethodNotGranted {
					cmd.Println(notAskedOf)
				}
			}
			if err != nil {
				return err
			}

			return next(ctx)
		}),
	}
}

// login is one run of the command.
type login struct {
	*asker
	cmd *xli.Command
	a   *Auth

	user, passwordFile, codeFile, codeName string
	asking                                 signin.Asking
	wait                                   time.Duration
	deviceCode                             signin.Code

	told bool // where the person signs in was said ([login.where])
}

func (l *login) usage(format string, vs ...any) error {
	return &xli.UsageError{Cmd: l.cmd, Err: fmt.Errorf(format, vs...)}
}

func (l *login) on(name string) bool {
	v, _ := flg.Find[bool](l.cmd, name)

	return v
}

// given is whether a flag was, with any value.
func (l *login) given(name string) bool {
	if l.on(name) {
		return true
	}

	return flg.Visit(l.cmd, name, func(string) {}) || flg.Visit(l.cmd, name, func(int) {}) || flg.Visit(l.cmd, name, func([]string) {})
}

// read reads the line, and refuses one that does not go together. Here rather
// than in [xli.Command.Exclusive], which refuses before this runs: `--json`
// answers these too.
func (l *login) read() error {
	here := []string{"user", "password-file", "code-file", "code-name", "recovery", "agree"}
	browser := []string{"browser", "no-browser", "device", "no-wait", "wait"}
	key := []string{"allow", "scope", "name", "days"}
	for _, v := range []struct {
		one  string
		none []string
	}{
		{"with-token", slices.Concat(here, browser, key, []string{"json"})},
		{"user", browser},
		{"browser", []string{"no-browser", "device", "no-wait", "wait"}},
		{"no-wait", []string{"wait"}},
		{"recovery", []string{"code-name"}},
	} {
		if !l.given(v.one) {
			continue
		}
		for _, name := range v.none {
			if l.given(name) {
				return l.usage("%w: --%s, --%s", xli.ErrFlagConflict, v.one, name)
			}
		}
	}

	flg.VisitP(l.cmd, "user", &l.user)
	flg.VisitP(l.cmd, "password-file", &l.passwordFile)
	flg.VisitP(l.cmd, "code-file", &l.codeFile)
	flg.VisitP(l.cmd, "code-name", &l.codeName)
	flg.VisitP(l.cmd, "allow", &l.asking.Allow)
	flg.VisitP(l.cmd, "scope", &l.asking.Scope)
	flg.VisitP(l.cmd, "name", &l.asking.Name)
	if l.given("user") && strings.TrimSpace(l.user) == "" {
		return l.usage("--user: a name, or an address")
	}
	for _, name := range here[1:] {
		if l.given(name) && l.user == "" {
			return l.usage("--%s: with --user, who it is", name)
		}
	}

	n := 0
	if flg.VisitP(l.cmd, "wait", &n) {
		if n <= 0 {
			return l.usage("--wait: a number of seconds over 0")
		}
		// No code lives a day, and a number of seconds past what a Duration
		// holds would be a time in the past.
		l.wait = time.Duration(min(n, 24*60*60)) * time.Second
	}
	if flg.VisitP(l.cmd, "days", &n) {
		if n <= 0 || n > 36500 {
			return l.usage("--days: a number of days over 0")
		}
		l.asking.Life = time.Duration(n) * 24 * time.Hour
	}

	return nil
}

// Expand before choosing a sign-in route. An empty list would ask for the
// person's whole sign-in. Keep the order the person asked for and send
// exactly the same concrete names to be approved, issued and kept.
func (l *login) expandMethods() error {
	if !l.given("allow") {
		return nil
	}
	var methods []string
	expanded := false
	seen := map[string]bool{}
	for _, name := range l.asking.Allow {
		literal := strings.HasPrefix(name, "/")
		set := l.a.MethodSets[name]
		if literal {
			// A pattern typed explicitly is still the server's to judge.
			set = []string{name}
		} else {
			if len(set) == 0 || strings.TrimSpace(name) == "" {
				return l.usage("--allow: name a method or a nonempty method set defined by the app")
			}
			expanded = true
		}
		for _, method := range set {
			if !literal && (strings.Contains(method, "*") || rbac.ValidateMethod(method) != nil) {
				return l.usage("--allow: a method set must contain full method names such as /package.Service/Get")
			}
			if !seen[method] {
				seen[method] = true
				methods = append(methods, method)
			}
		}
	}
	if len(methods) == 0 {
		return l.usage("--allow: at least one method is required")
	}
	if expanded {
		l.say("Requesting only %s.\n", clean(strings.Join(methods, ", ")))
	}
	l.asking.Allow = methods
	return nil
}

// run is what the command does, without how it is printed. A result with an
// error beside it is a sign-in still pending, or one that is kept at a server
// that could not be asked whether it takes it ([login.taken]).
func (l *login) run(ctx context.Context, of Of) (loginResult, error) {
	no := loginResult{}
	if err := l.read(); err != nil {
		return no, err
	}
	a, err := of(ctx)
	if err != nil {
		return no, err
	}
	l.a = a
	a.warnLegacyToken(ctx)

	withToken := l.on("with-token")
	switch {
	case a.env():
		return no, l.usage("the commands are sent with the token in %s, whoever signs in here; unset it to sign in", a.Env)
	case withToken && a.TokenFile == "":
		return no, l.usage("--with-token: this command line keeps no token")
	case withToken:
		return l.withToken(ctx)
	case a.SignIn == nil && a.NoSignIn != "":
		// The reason first: a token is a way around it, and not what is wrong.
		or := ""
		if a.TokenFile != "" {
			or = "; --with-token still takes a token made elsewhere"
		}

		return no, l.usage("there is no sign-in here: %s%s", a.NoSignIn, or)
	case a.SignIn == nil && a.TokenFile == "":
		return no, l.usage("this command line has nothing to sign in with")
	case a.SignIn == nil:
		return no, l.usage("this command line signs in with --with-token")
	}
	if err := l.expandMethods(); err != nil {
		return no, err
	}

	switch {
	case l.on("no-wait") || l.wait > 0:
		return l.twoRuns(ctx)
	case l.user != "" && l.tty == nil && l.passwordFile == "":
		return no, l.usage("--password-file: where the password is, since nobody can be asked here; - is standard input")
	case l.user == "" && l.tty == nil && !l.on("browser") && !l.on("no-browser") && !l.on("device"):
		return no, l.usage("nobody can be asked how to sign in here: say --user with --password-file, --browser, --device, --no-wait or --with-token")
	}

	in, err := l.open(ctx)
	if err != nil {
		return no, err
	}
	switch {
	case l.on("device"):
		err = l.device(ctx, in)
	case l.on("browser"), l.on("no-browser"):
		err = l.local(ctx, in, l.on("no-browser"))
	case l.user != "":
		err = l.here(ctx, in)
	default:
		err = l.ask1(ctx, in)
	}
	return l.complete(ctx, in, l.deviceCode, err)
}

// named is what a name that is taken says to do, by which of two it is; any other
// error is as it was.
//
// It is known by the word the account app says it with and not by the status,
// which another refusal has too. One from before that word says the refusal in
// its own sentence, and that is what the person is told: which it was is not
// guessed. The person who approved it in a browser was told there that the name
// is taken, and is told here what to do about it.
func (l *login) named(in *signin.SignIn, err error) error {
	var no *signin.Refused
	if in.Road != signin.Key || !errors.As(err, &no) || no.Field != signin.FieldName {
		return err
	}
	if in.HoldsName() {
		// Not yet ended, as far as this machine knows: the new key is made
		// before the kept one is ended, so its name is not free yet.
		return worded{err, fmt.Sprintf("--name: the sign-in kept here is called that, and has not ended: sign out first (`%s`), or leave --name out", l.sibling("logout"))}
	}

	// Another machine's, or one whose kept file was removed.
	return worded{err, "--name: a key of yours is called that already: say another --name, or leave it out"}
}

// sibling is the command beside this one, by its path: `widget auth status`.
func (l *login) sibling(name string) string { return sibling(l.cmd, name) }

// choice is one line of the list [login.ask1] asks from.
type choice struct {
	words string
	here  bool
}

// choices is the ways as far as there is something to choose here: a line for
// each that is carried out here, and one for the browser, however many ways are
// its. They all go to the one sign-in page, where the person picks, so the line
// says what is there, by name. It stands where the first of them stood: the
// order of the ways says what the first line is.
//
// A directory's address is not in it, which is long and tells nobody which to
// pick. An app that wants it has it from `signin` ([signin.Way]).
func choices(ways []signin.Way) []choice {
	var vs []choice
	var names []string
	at, other := -1, false
	for _, w := range ways {
		if w.Here {
			vs = append(vs, choice{"with a password, here", true})

			continue
		}
		if at < 0 {
			at = len(vs)
			vs = append(vs, choice{})
		}
		if w.Kind != signin.Directory {
			other = true

			continue
		}
		name := clean(w.Name)
		if name == "" {
			name = "(no name)"
		}
		names = append(names, name)
	}
	if at < 0 {
		return vs
	}

	switch there := strings.Join(names, ", "); {
	case there == "":
		vs[at].words = "in a browser, with a security key or any other way"
	case other:
		vs[at].words = "in a browser: " + there + ", a security key or any other way"
	default:
		vs[at].words = "in a browser: " + there
	}

	return vs
}

// ask1 lists what there is to choose and asks which. Where no way is carried
// out here there is nothing to choose, and it goes on to the browser with
// nothing asked, as `--device` or `--browser` would.
func (l *login) ask1(ctx context.Context, in *signin.SignIn) error {
	ways, err := in.Ways(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(ways, func(w signin.Way) bool { return w.Here }) {
		return l.browser(ctx, in)
	}
	l.say("Sign in at %s (%s):\n\n", clean(in.Tenant), clean(in.Host))
	l.told = true
	vs := choices(ways)
	for i, v := range vs {
		l.say("  %d  %s\n", i+1, v.words)
	}
	l.say("\n")

	for {
		v, err := l.ask(ctx, "Which [1]")
		if err != nil {
			return err
		}
		n := 1
		if v != "" {
			if n, err = strconv.Atoi(v); err != nil || n < 1 || n > len(vs) {
				l.say("A number from 1 to %d.\n", len(vs))

				continue
			}
		}
		if !vs[n-1].here {
			return l.browser(ctx, in)
		}

		err = l.here(ctx, in)
		var routed *signin.Routed
		if !errors.As(err, &routed) {
			return err
		}
		l.say("%s\n", clean(routed.Said))
		l.user = ""
	}
}

// browser is a browser, on this machine where there is one to open.
func (l *login) browser(ctx context.Context, in *signin.SignIn) error {
	if authoidc.Headless() {
		return l.device(ctx, in)
	}

	return l.local(ctx, in, false)
}

// where says where the person signs in, by the name the far side gives and by
// the host what they type is sent to, before the first thing they are asked at
// a terminal; once a run, and not where nothing is asked. [login.ask1] says it
// at the head of its list.
func (l *login) where(ctx context.Context, in *signin.SignIn) error {
	if l.told || l.tty == nil {
		return nil
	}
	if _, err := in.Ways(ctx); err != nil {
		return err
	}
	l.told = true
	l.say("Sign in at %s (%s):\n", clean(in.Tenant), clean(in.Host))

	return nil
}

// here is a password, and what is asked after it.
func (l *login) here(ctx context.Context, in *signin.SignIn) error {
	// Before a password is sent: with nobody to ask, there would be no yes to
	// give at the end of it, and an issuer is never told one that was not said.
	if in.Road == signin.Issuer && l.tty == nil && !l.on("agree") {
		return l.usage("--agree: the issuer asks you to agree to what this command line may do as you, and nobody can be asked here")
	}
	// What was made for them, to be shown once it is good.
	var codes []string

	said := l.user != ""
	for try := 1; ; try++ {
		step, err := l.password(ctx, in)
		for err == nil && step.Next != signin.Done {
			switch step.Next {
			case signin.SetUp:
				codes = step.SetUp.Codes
				step, err = l.setUp(ctx, in, step)
			case signin.Prove:
				step, err = l.prove(ctx, in, step.Factors)
			case signin.Agree:
				step, err = l.agree(ctx, in, step)
			default:
				err = fmt.Errorf("the sign-in asks for %q, which this does not know", step.Next)
			}
			// Once the app's first code was taken, whatever failed after it:
			// the app is theirs then, and these are shown nowhere again.
			var proved *signin.Proved
			if len(codes) > 0 && (err == nil && step.Next != signin.SetUp || errors.As(err, &proved)) {
				l.say("\nRecovery codes, each good once in place of the app. Keep them somewhere else; they are not shown again.\n\n")
				for _, v := range codes {
					l.say("  %s\n", clean(v))
				}
				l.say("\n")
				codes = nil
			}
		}

		again := errors.Is(err, signin.ErrPassword) || errors.Is(err, signin.ErrCode)
		if !again || l.tty == nil || l.passwordFile != "" || try == tries {
			return err
		}
		l.say("%s.\n", err)
		if !said {
			l.user = ""
		}
	}
}

func (l *login) password(ctx context.Context, in *signin.SignIn) (signin.Step, error) {
	var err error
	if l.user == "" || !l.fromFile(l.passwordFile) {
		if err := l.where(ctx, in); err != nil {
			return signin.Step{}, err
		}
	}
	if l.user == "" {
		if l.user, err = l.ask(ctx, "Name or address"); err != nil {
			return signin.Step{}, err
		}
	}
	secret := ""
	if l.fromFile(l.passwordFile) {
		if secret, err = l.secret(ctx, l.passwordFile); err != nil {
			return signin.Step{}, l.usage("--password-file: %w", err)
		}
	} else if secret, err = l.hidden(ctx, "Password"); err != nil {
		return signin.Step{}, err
	}

	return in.Password(ctx, l.user, secret)
}

// fromFile is whether a secret is read where a flag said: at a terminal `-` is
// the person, who is asked and is not echoed.
func (l *login) fromFile(path string) bool { return path != "" && (path != "-" || l.tty == nil) }

// prove asks for one more proof, of the person's that a terminal can carry out.
func (l *login) prove(ctx context.Context, in *signin.SignIn, fs []signin.Factor) (signin.Step, error) {
	no := signin.Step{}
	var apps []signin.Factor
	recovery, key := false, false
	for _, f := range fs {
		switch f.Kind {
		case signin.Totp:
			apps = append(apps, f)
		case signin.Recovery:
			recovery = true
		case signin.Webauthn:
			key = true
		}
	}
	only := l.on("recovery")
	switch {
	case only && !recovery:
		return no, exitError{errors.New("--recovery: you have no recovery codes left here"), 6}
	case len(apps) == 0 && !recovery && key:
		return no, exitError{errors.New("your second proof is a security key, which a terminal cannot carry out: sign in with --browser, or --device"), 6}
	case len(apps) == 0 && !recovery:
		return no, exitError{errors.New("your second proof is none a terminal can carry out: sign in with --browser, or --device"), 6}
	}
	if only {
		apps = nil
	}
	apps, err := l.app(ctx, in, apps, recovery)
	if err != nil {
		return no, err
	}

	code := ""
	if l.fromFile(l.codeFile) {
		if code, err = l.secret(ctx, l.codeFile); err != nil {
			return no, l.usage("--code-file: %w", err)
		}
	} else if l.tty == nil {
		return no, l.usage("--code-file: where the second proof is, since nobody can be asked here; - is standard input")
	} else {
		if err := l.where(ctx, in); err != nil {
			return no, err
		}
		what := "A recovery code"
		switch {
		case len(apps) > 0 && recovery:
			what = "Code from your authenticator app, or a recovery code"
		case len(apps) > 0:
			what = "Code from your authenticator app"
		}
		if key {
			l.say("A security key is for a browser: --browser, or --device.\n")
		}
		if code, err = l.hidden(ctx, what); err != nil {
			return no, err
		}
		// An app's is six digits, and no recovery code is.
		if recovery && !isAppCode(code) {
			apps = nil
		}
	}
	if len(apps) == 0 {
		return in.Prove(ctx, signin.Recovery, "", code)
	}

	return in.Prove(ctx, apps[0].Kind, apps[0].Name, code)
}

// app is the one of the person's authenticator apps the code is to be from,
// asked before the code is, which is good for half a minute.
func (l *login) app(ctx context.Context, in *signin.SignIn, apps []signin.Factor, recovery bool) ([]signin.Factor, error) {
	names := make([]string, 0, len(apps))
	for _, f := range apps {
		if l.codeName != "" && f.Name == l.codeName {
			return []signin.Factor{f}, nil
		}
		name := clean(f.Name)
		if name == "" {
			name = "(no name)"
		}
		names = append(names, name)
	}
	switch {
	case l.codeName != "" && len(apps) > 0:
		return nil, l.usage("--code-name: none of yours is called that; there is %s", strings.Join(names, ", "))
	case len(apps) < 2:
		return apps, nil
	case l.tty == nil:
		return nil, l.usage("--code-name: you have several authenticator apps, %s; say which the code is from", strings.Join(names, ", "))
	}

	if err := l.where(ctx, in); err != nil {
		return nil, err
	}
	for i, v := range names {
		l.say("  %d  %s\n", i+1, v)
	}
	for {
		what := "Which authenticator app [1]"
		if recovery {
			what = "Which authenticator app, or any for a recovery code [1]"
		}
		v, err := l.ask(ctx, what)
		if err != nil {
			return nil, err
		}
		n := 1
		if v != "" {
			if n, err = strconv.Atoi(v); err != nil || n < 1 || n > len(apps) {
				l.say("A number from 1 to %d.\n", len(apps))

				continue
			}
		}

		return apps[n-1 : n], nil
	}
}

func isAppCode(s string) bool {
	s = strings.ReplaceAll(strings.TrimSpace(s), " ", "")

	return len(s) == 6 && strings.Trim(s, "0123456789") == ""
}

// setUp shows what an authenticator app needs, and asks for its first code.
func (l *login) setUp(ctx context.Context, in *signin.SignIn, step signin.Step) (signin.Step, error) {
	// Its secret and the recovery codes beside it are said once and kept
	// nowhere: to a person at a terminal, and never into a file.
	why := ""
	if l.tty != nil && !l.seen {
		why = ", and what is written here is not read at a terminal"
	}
	if l.tty == nil || why != "" || len(step.Factors) == 0 {
		return signin.Step{}, exitError{errors.New("a second proof is asked for here and you have none yet" + why + ": sign in once at a terminal, or with --device, and set one up"), 6}
	}
	if err := l.where(ctx, in); err != nil {
		return signin.Step{}, err
	}
	l.say("\nA second proof is asked for here, and you have none yet. Add this to an authenticator app:\n\n  %s\n\nor open this address on the device the app is on:\n\n  %s\n\n",
		clean(step.SetUp.Secret), clean(step.SetUp.Uri))
	code, err := l.hidden(ctx, "The code it shows")
	if err != nil {
		return signin.Step{}, err
	}

	return in.Prove(ctx, step.Factors[0].Kind, step.Factors[0].Name, code)
}

func (l *login) agree(ctx context.Context, in *signin.SignIn, step signin.Step) (signin.Step, error) {
	yes := l.on("agree")
	if !yes && l.tty == nil {
		return signin.Step{}, l.usage("--agree: the issuer asks, and nobody can be asked here")
	}
	if !yes {
		if err := l.where(ctx, in); err != nil {
			return signin.Step{}, err
		}
		scopes := make([]string, 0, len(step.Scopes))
		for _, v := range step.Scopes {
			scopes = append(scopes, clean(v))
		}
		l.say("\n%s asks to act as you, for: %s\n", clean(step.Client), strings.Join(scopes, ", "))
		v, err := l.yes(ctx, "Do you agree?")
		if err != nil {
			return signin.Step{}, err
		}
		yes = v
	}

	return in.Agree(ctx, yes)
}

// local is a browser on this machine.
func (l *login) local(ctx context.Context, in *signin.SignIn, printed bool) error {
	return in.Local(ctx, func(c signin.Code) error {
		code := ""
		if c.Code != "" {
			code = " and approve the code " + clean(c.Code)
		}
		if !printed && authoidc.OpenBrowser(c.Best()) == nil {
			l.say("Sign in in the browser that was opened%s. If none was, open this address:\n\n  %s\n\n", code, clean(c.Best()))

			return nil
		}
		l.say("Open this address in a browser on this machine%s:\n\n  %s\n\n", code, clean(c.Best()))

		return nil
	})
}

func (l *login) shown(c signin.Code) {
	l.say("Open this address in a browser, anywhere:\n\n  %s\n\nand approve the code %s\n\n", clean(c.Best()), clean(c.Code))
}

// device is a browser anywhere, waited for.
func (l *login) device(ctx context.Context, in *signin.SignIn) error {
	c, err := in.Browser(ctx)
	if err != nil {
		return err
	}
	l.shown(c)
	l.deviceCode = c

	return in.Wait(ctx, time.Time{})
}

func pendingLogin(c signin.Code) loginResult {
	pending := loginResult{
		Status:                  "pending",
		VerificationUri:         clean(c.Address),
		VerificationUriComplete: clean(c.Complete),
		UserCode:                clean(c.Code),
	}
	if !c.Expires.IsZero() {
		pending.ExpiresAt = c.Expires.UTC().Format(time.RFC3339)
	}
	return pending
}

// Both a single run and the run that finishes a pending grant have to
// distinguish an issuer asking us to come back from one that spent the
// code. After consent there is no code for a person to enter again.
func (l *login) complete(ctx context.Context, in *signin.SignIn, c signin.Code, err error) (loginResult, error) {
	switch {
	case errors.Is(err, authoidc.ErrDeviceCodeSpent):
		return loginResult{}, exitError{said{err}, 1}
	case errors.Is(err, signin.ErrPending):
		if !in.AwaitingIssuer.IsZero() {
			c = signin.Code{Expires: in.AwaitingIssuer}
		}
		if errors.Is(err, authoidc.ErrIssuerUnavailable) || !in.AwaitingIssuer.IsZero() {
			return pendingLogin(c), exitError{worded{err, fmt.Sprintf("the issuer has not handed over the sign-in yet. Resume with `%s --wait 60`", l.sibling("login"))}, 7}
		}
		return pendingLogin(c), exitError{fmt.Errorf("the sign-in is still pending, until %s: %w", c.Expires.Local().Format(time.TimeOnly), err), 7}
	case err != nil:
		return loginResult{}, l.named(in, err)
	}

	// Only fixed words go to stderr, including with --json. Neither the
	// previous registration nor an issuer's response belongs in a warning.
	switch in.Replacement {
	case authoidc.ReplacementUnconfirmed:
		l.say("Warning: the issuer did not confirm revocation of the previous login. It may still work until it expires.\n")
	case authoidc.ReplacementSkipped:
		l.say("Warning: the previous login was for another issuer or client. It was not revoked and may still work until it expires.\n")
	}
	if in.PendingCleanup != nil {
		l.say("Warning: the login was saved, but a pending sign-in file could not be removed.\n")
	}
	return l.taken(ctx)
}

// twoRuns is `--no-wait` and `--wait`.
func (l *login) twoRuns(ctx context.Context) (loginResult, error) {
	no := loginResult{}
	in, err := l.begun(ctx)
	if err != nil {
		return no, err
	}
	c := signin.Code{Expires: in.AwaitingIssuer}
	if c.Expires.IsZero() {
		c, err = in.Browser(ctx)
		if err != nil {
			return no, err
		}
	}
	if c.Fresh || l.wait == 0 {
		l.shown(c)
	}
	if l.wait == 0 {
		l.say("Then finish it with:\n\n  %s --wait 60\n\n", (&xli.UsageError{Cmd: l.cmd}).Path())

		return pendingLogin(c), nil
	}
	// A second from now at least, since [login.read] refuses less: a time that
	// has passed is one nothing is sent by, on either road, and the command would
	// answer that nobody approved it without having asked. From here and not
	// from when the command began, since here is where the person can have been
	// shown the code.
	return l.complete(ctx, in, c, in.Wait(ctx, time.Now().Add(l.wait)))
}

// begun is the sign-in an earlier run began, for a `--wait` that asks for
// nothing else, and a new one otherwise -- which answers the earlier one's code
// again where the same was asked for (`signin.SignIn.Browser`).
func (l *login) begun(ctx context.Context) (*signin.SignIn, error) {
	if l.wait > 0 && !l.given("allow") && !l.given("scope") && !l.given("name") && !l.given("days") {
		in, err := l.a.SignIn.Resume()
		if !errors.Is(err, signin.ErrNothingPending) {
			return in, err
		}
	}

	return l.open(ctx)
}

// open begins a sign-in, or says what a person can do of a server that named
// somewhere else to sign in than the app pinned.
//
// Where the name asked for is the sign-in's that is kept here, the person is told
// before they type or approve anything, once a run. It is told and not refused:
// that one may have ended somewhere else, which nothing here can see, and then
// this one is made.
func (l *login) open(ctx context.Context) (*signin.SignIn, error) {
	in, err := l.a.SignIn.Open(ctx, l.asking)
	if errors.Is(err, signin.ErrElsewhere) {
		return nil, worded{err, err.Error() + "; nothing was sent there. Check the address of the server, and if that is right, whether there is a newer version of this command line"}
	}
	if err != nil {
		return nil, err
	}
	if in.HoldsName() {
		l.say("The sign-in kept here is called %s already, and this one is refused at the end unless that one has ended. Sign out first (`%s`), or leave --name out.\n",
			clean(l.asking.Name), l.sibling("logout"))
	}

	return in, nil
}

// taken is what follows a sign-in: the server is asked, and a kept token gives
// way to it.
//
// It is undone only where the server refused it. One that could not be asked
// -- down for a moment, out of time, an answer that is no status -- has said
// nothing of the sign-in, which stays kept: by now it has ended the one it took
// the place of, and undoing it too would leave the person signed in nowhere.
//
// The kept token goes on the server's yes and on nothing else. A token somebody
// pasted cannot be had back from here, so it is not given up for a sign-in the
// server may yet refuse. Until it answers both are kept, and the commands are
// sent with the token, which is ahead: the person is told so, and `status` is
// what asks again and does then what is done here ([statusOf]).
//
// Where the token cannot be removed the sign-in is undone, though the server
// took it: the commands go on being sent with the token, and that is what is
// told.
func (l *login) taken(ctx context.Context) (loginResult, error) {
	who, err := l.a.whoSignedIn(ctx)
	if refused(err) {
		_, err := l.a.undone(ctx, notTaken(err))

		return loginResult{}, err
	}
	var c credential
	if st, serr := l.a.SignIn.State(); serr == nil {
		signedIn(st, &c)
	}
	if err != nil {
		res := loginResult{Status: unconfirmed, Source: c.Source}
		what := "you are signed in, and the server could not be asked whether it takes the sign-in"
		again := fmt.Sprintf("`%s` asks again", l.sibling("status"))
		switch from, serr := l.a.Login().Source(); {
		case serr != nil:
			// A kept token that is not to be sent, which fails every command
			// until it is out of the way. It says that itself, and what to do.
			res.Source, res.Waiting = "", &c
			again = serr.Error()
		case from == pdcmd.SourceToken:
			res.Source, res.Waiting = "token", &c
			again = fmt.Sprintf("the commands are still sent with the token kept in %s until it has taken it; %s", l.a.TokenFile, again)
		}

		return res, unasked(err, what, again)
	}
	// Whether the variable is ahead of the sign-in is not looked at: every road
	// here is through [login.run], which refuses while it is set.
	if _, err := l.a.Login().UseSignIn(); err != nil {
		_, err := l.a.undone(ctx, stillSent(err))

		return loginResult{}, err
	}
	// Here and on no other way out: a sign-in that is undone, or that the server
	// has yet to take, is none to give up an earlier one for.
	l.a.endFormer(ctx)

	return loginResult{Status: "signed_in", Source: c.Source, person: who}, nil
}

// stillSent is a kept token that could not be removed for the sign-in made
// beside it.
func stillSent(err error) error {
	return worded{err, fmt.Sprintf("the commands are still sent with the token kept here before, which could not be removed, so you are not signed in: %s", err)}
}

// pasted is a token nobody has kept yet, to ask the server about.
type pasted string

func (p pasted) Token(context.Context) (string, error) { return string(p), nil }
func (p pasted) Logout(context.Context) (bool, error)  { return false, nil }

func (l *login) withToken(ctx context.Context) (loginResult, error) {
	no := loginResult{}
	var v string
	var err error
	if l.tty != nil {
		v, err = l.hidden(ctx, "Token")
	} else {
		v, err = aside(ctx, func() (string, error) {
			b, err := io.ReadAll(io.LimitReader(l.in, tokenLimit+1))

			return string(b), err
		})
	}
	if err != nil {
		return no, fmt.Errorf("the token could not be read: %w", err)
	}
	if len(v) > tokenLimit {
		return no, l.usage("--with-token: over %d KiB, which no token is", tokenLimit>>10)
	}
	token, err := pdcmd.ParseToken(v)
	if err != nil {
		return no, l.usage("--with-token: %w; it is read from standard input", err)
	}

	who, err := l.a.who(ctx, (&pdcmd.Login{SignIn: pasted(token)}).Credentials())
	if err != nil {
		return no, notTaken(err)
	}
	// Ended here first, though KeepToken ends it too, which keeps the token
	// before it does: with a key that could not be ended, both would be left, as
	// they are of a sign-in the server has yet to take, and `status` would give
	// up the token for the sign-in it was pasted in place of.
	if l.a.SignIn != nil {
		if err := l.a.undo(ctx); err != nil {
			return no, worded{err, fmt.Sprintf("the token is not kept, since the sign-in here could not be ended: %s", err)}
		}
	}
	if err := l.a.Login().KeepToken(ctx, token); err != nil {
		return no, err
	}

	return loginResult{Status: "signed_in", person: who}, nil
}
