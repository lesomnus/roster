package signin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/xlitest"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/authcmd"
	"github.com/lesomnus/roster/frontdoor"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/signin"
	"github.com/lesomnus/roster/terminal"
)

// loft is the app's command line, with `auth` mounted.
func (p *place) loft(change ...func(*authcmd.Auth)) *xli.Command {
	return &xli.Command{Name: "loft", Commands: xli.Commands{
		authcmd.NewCmdAuth(func(context.Context) (*authcmd.Auth, error) {
			a := &authcmd.Auth{SignIn: p.client(), TokenFile: p.file + ".token", Env: "LOFT_TOKEN"}
			for _, f := range change {
				f(a)
			}

			return a, nil
		}),
	}}
}

// run is one run of it with nobody at it.
func (p *place) run(stdin string, args ...string) xlitest.Result {
	p.t.Helper()

	return xlitest.Harness{Cmd: p.loft(), Ctx: p.t.Context(), Stdin: stdin}.Run(p.t, append([]string{"auth"}, args...)...)
}

// quiet holds what was printed to have none of the secrets in it, nor the key
// that is kept.
func (p *place) quiet(got xlitest.Result, secrets ...string) {
	p.t.Helper()
	if key, err := p.client().Token(p.t.Context()); err == nil {
		secrets = append(secrets, key)
	}
	text := got.Stdout + got.Stderr
	if got.Err != nil {
		text += got.Err.Error()
	}
	for _, v := range secrets {
		// Without the text: a failure of this is not to print it again.
		require.NotEmpty(p.t, v)
		if strings.Contains(text, v) {
			p.t.Fatal("a secret was printed")
		}
	}
}

// TestTheCommandSignsInWithNobodyAtIt: everything asked is given ahead, the
// password and the code on standard input or from a file, and what is missing is
// refused by its flag's name.
func TestTheCommandSignsInWithNobodyAtIt(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	seed := p.app()
	password := p.kim()

	got := p.run(password+"\n", "login", "--user", "kim", "--password-file", "-")
	x.ErrorContains(got.Err, "--code-file")
	x.Equal(2, pdcmd.ExitCode(got.Err))
	p.quiet(got, password)
	got = p.run("not it\n", "login", "--user", "kim", "--password-file", "-", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.JSONEq(`{"status":"failed","error":"that is not a name and a password of anybody here"}`, got.Stdout)
	x.NotContains(got.Stderr, "Password")
	got = p.run("", "status", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.JSONEq(`{"status":"signed_out"}`, got.Stdout)

	got = p.run(password+"\n"+codeOf(seed)+"\n", "login", "--user", "kim", "--password-file", "-", "--code-file", "-", "--name", "laptop", "--days", "7")
	x.NoError(got.Err)
	x.Equal("signed in\n", got.Stdout)
	x.Empty(got.Stderr)
	p.quiet(got, password)
	p.introspects(p.client())

	got = p.run("", "status", "--json")
	x.NoError(got.Err)
	var v map[string]any
	x.NoError(json.Unmarshal([]byte(got.Stdout), &v))
	delete(v, "expiresAt")
	x.Equal(map[string]any{"status": "signed_in", "source": "key", "keyName": "laptop", "keyAt": p.a.At, "renews": false}, v)
	p.quiet(got)
	got = p.run("", "status")
	x.NoError(got.Err)
	x.Contains(got.Stdout, "signed in with the key laptop, made at "+p.a.At)
	x.Contains(got.Stdout, "and is not renewed")
	p.quiet(got)
}

// TestTheCommandTakesAPasswordFromAFileAndARecoveryCode.
func TestTheCommandTakesAPasswordFromAFileAndARecoveryCode(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.app()
	p.tenant(recoveryCodes)
	set := p.recovery()
	password := p.kim()
	file := filepath.Join(t.TempDir(), "password")
	x.NoError(os.WriteFile(file, []byte(password+"\n"), 0o600))

	got := p.run(set[0], "login", "--user", "kim", "--password-file", file, "--code-file", "-", "--recovery")
	x.NoError(got.Err)
	p.quiet(got, password, set[0])
	p.introspects(p.client())
}

// TestWhichOfSeveralAppsACodeIsFromIsSaid: by the flag, or by the person.
func TestWhichOfSeveralAppsACodeIsFromIsSaid(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.app()
	seed := p.app("work")
	password := p.kim()
	login := []string{"login", "--user", "kim", "--password-file", "-", "--code-file", "-"}

	got := p.run(password+"\n000000\n", login...)
	x.Equal(2, pdcmd.ExitCode(got.Err))
	x.ErrorContains(got.Err, "--code-name")
	x.ErrorContains(got.Err, "work")
	got = p.run(password+"\n000000\n", append(login, "--code-name", "home")...)
	x.Equal(2, pdcmd.ExitCode(got.Err))
	got = p.run(password+"\n"+codeOf(seed)+"\n", append(login, "--code-name", "work")...)
	x.NoError(got.Err)
	p.introspects(p.client())
}

// TestASecondProofIsNotSetUpWithNobodyAtIt: its secret would be printed to a
// log, and nobody would have an app to add it to.
func TestASecondProofIsNotSetUpWithNobodyAtIt(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.tenant(rstr.TenantConfig_builder{SecondFactor: true}.Build())
	got := p.run(p.kim(), "login", "--user", "kim", "--password-file", "-")
	x.Equal(6, pdcmd.ExitCode(got.Err))
	x.ErrorContains(got.Err, "set one up")
	x.NotContains(got.Stdout+got.Stderr, "otpauth")
}

// TestTheCommandNarrowsAndWaitsInTwoRuns: `--no-wait` with what the key may do,
// and `--wait` in another run that says nothing of it again.
func TestTheCommandNarrowsAndWaitsInTwoRuns(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.e.Bind(t, p.e.Role(t, "staff", get), p.e.Kim, nil)

	got := p.run("", "login", "--no-wait", "--allow", get, "--json")
	x.NoError(got.Err)
	var v struct{ Status, UserCode string }
	x.NoError(json.Unmarshal([]byte(got.Stdout), &v))
	x.Equal("pending", v.Status)
	x.Contains(got.Stderr, "loft auth login --wait 60")

	got = p.run("", "login", "--wait", "1")
	x.Equal(7, pdcmd.ExitCode(got.Err))
	p.a.Approve(t, v.UserCode, p.e.Kim)
	got = p.run("", "login", "--wait", "30")
	x.NoError(got.Err)
	p.quiet(got)
	p.introspects(p.client(), get)
	x.Contains(p.run("", "status").Stdout, "it may call "+get+", and nothing else")
}

// TestALogoutThatCouldNotEndTheKeyIsNone: no answer yet, and still signed in.
func TestALogoutThatCouldNotEndTheKeyIsNone(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	x.NoError(p.run(p.kim(), "login", "--user", "kim", "--password-file", "-").Err)

	was := p.a.Http
	p.a.Http = &http.Client{Transport: down{}}
	got := p.run("", "logout")
	x.Equal(7, pdcmd.ExitCode(got.Err))
	x.ErrorContains(got.Err, "could not be ended")
	x.Empty(got.Stdout)
	p.quiet(got)
	p.a.Http = was
	p.introspects(p.client())
}

// TestALogoutPastItsAddressesAllowanceIsNone: ending a key is counted by the
// address it comes from, since each is a call at roster; past the allowance the
// key is as it was, and still signed in here.
func TestALogoutPastItsAddressesAllowanceIsNone(t *testing.T) {
	x := require.New(t)
	p := newPlace(t, func(c *account.Config) {
		c.Limit = frontdoor.AddressLimit{From: "X-Real-IP", Burst: 1, Every: time.Hour}
	})
	from := &addressed{RoundTripper: p.a.Http.Transport}
	p.a.Http = &http.Client{Transport: from}
	x.NoError(p.run(p.kim(), "login", "--user", "kim", "--password-file", "-").Err)
	key := p.kept()

	from.at("203.0.113.9")
	x.NoError(terminal.Account{At: p.a.At, Http: p.a.Http}.End(t.Context(), "rt_somebody"), "the allowance spent")
	var no *terminal.Refused
	x.ErrorAs(terminal.Account{At: p.a.At, Http: p.a.Http}.End(t.Context(), key), &no)
	x.Equal(http.StatusTooManyRequests, no.Status)
	x.Positive(no.RetryAfter)
	x.True(p.alive(key), "roster was asked past the allowance")

	got := p.run("", "logout")
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the key could not be ended, and is kept")
	x.ErrorContains(got.Err, "too many tries were made from here")
	x.Empty(got.Stdout)
	x.Equal(key, p.kept())
	x.True(p.alive(key))

	from.at("")
	x.NoError(p.run("", "logout").Err)
	x.False(p.alive(key))
}

// addressed is every request from an address of its own, as a proxy in front
// of the account app writes it, or from one where one is said.
type addressed struct {
	http.RoundTripper

	mu   sync.Mutex
	n    int
	from string
}

func (a *addressed) at(v string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.from = v
}

func (a *addressed) RoundTrip(r *http.Request) (*http.Response, error) {
	a.mu.Lock()
	a.n++
	from := a.from
	if from == "" {
		from = fmt.Sprintf("198.51.100.%d", a.n%250+1)
	}
	a.mu.Unlock()
	r = r.Clone(r.Context())
	r.Header.Set("X-Real-IP", from)

	return a.RoundTripper.RoundTrip(r)
}

// down is an account app that answers as one that could not ask roster.
type down struct{}

func (down) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("try again")), Request: r}, nil
}

// TestAServerThatDoesNotTakeTheSignInUndoesIt, on the road that ends in a key.
func TestAServerThatDoesNotTakeTheSignInUndoesIt(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	cmd := p.loft(func(a *authcmd.Auth) {
		a.Who = func(ctx context.Context, c credentials.PerRPCCredentials) (string, error) {
			_, err := c.GetRequestMetadata(ctx)
			require.NoError(t, err)

			return "", status.Error(codes.Unauthenticated, "nobody here")
		}
	})
	got := xlitest.Harness{Cmd: cmd, Ctx: t.Context(), Stdin: p.kim()}.Run(t, "auth", "login", "--user", "kim", "--password-file", "-")
	x.ErrorContains(got.Err, "the server did not take the sign-in: nobody here")
	x.Empty(got.Stdout)
	x.NoFileExists(p.file)
}

// TestASignInTheServerCouldNotBeAskedAboutIsKept, on the road that ends in a
// key: the key it made is the sign-in, alive at the account app, and the one it
// took the place of was ended by the sign-in and by nothing after it.
func TestASignInTheServerCouldNotBeAskedAboutIsKept(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	password := p.kim()
	x.NoError(p.run(password, "login", "--user", "kim", "--password-file", "-").Err)
	was := p.kept()

	var refuse error
	login := func() xlitest.Result {
		cmd := p.loft(func(a *authcmd.Auth) {
			a.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { return "kim", refuse }
		})

		return xlitest.Harness{Cmd: cmd, Ctx: t.Context(), Stdin: password}.Run(t, "auth", "login", "--user", "kim", "--password-file", "-")
	}
	refuse = status.Error(codes.Unavailable, "down for a moment")
	got := login()
	x.Equal(7, pdcmd.ExitCode(got.Err))
	x.ErrorContains(got.Err, "the server could not be asked whether it takes the sign-in: down for a moment; `loft auth status` asks again")
	x.Empty(got.Stdout)
	p.quiet(got, password)

	is := p.kept()
	x.NotEqual(was, is)
	x.Contains(p.run("", "status").Stdout, "signed in with the key ")
	cmd := p.loft(func(a *authcmd.Auth) {
		a.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { return "", refuse }
	})
	var v map[string]any
	got = xlitest.Harness{Cmd: cmd, Ctx: t.Context()}.Run(t, "auth", "status", "--json")
	x.Equal(7, pdcmd.ExitCode(got.Err))
	x.NoError(json.Unmarshal([]byte(got.Stdout), &v))
	x.Equal("unconfirmed", v["status"])
	x.Equal("key", v["source"])
	x.Equal(got.Err.Error(), v["error"])
	s, err := p.client().State()
	x.NoError(err)
	x.Equal(signin.Key, s.Road)
	x.Equal(p.e.Kim.String(), s.Subject)
	p.introspects(p.client())
	x.False(p.alive(was), "the sign-in it took the place of was not ended")

	// Refused, it is undone, and its key with it.
	refuse = status.Error(codes.Unauthenticated, "who?")
	got = login()
	x.Equal(4, pdcmd.ExitCode(got.Err))
	x.NoFileExists(p.file)
	x.False(p.alive(is))
}

// TestATokenStaysUntilTheServerHasTakenTheSignIn, on the road that ends in a
// key: the key waits behind the token, alive, and is what `status` asks the
// server about. Taken, the token gives way; refused, the key is ended and the
// token is as it was.
func TestATokenStaysUntilTheServerHasTakenTheSignIn(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	password := p.kim()
	token := p.file + ".token"
	var refuse error
	run := func(args ...string) (xlitest.Result, map[string]any) {
		cmd := p.loft(func(a *authcmd.Auth) {
			a.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { return "kim", refuse }
		})
		got := xlitest.Harness{Cmd: cmd, Ctx: t.Context(), Stdin: password}.Run(t, append([]string{"auth"}, args...)...)
		var v map[string]any
		x.NoError(json.Unmarshal([]byte(got.Stdout), &v), "%q", got.Stdout)
		p.quiet(got, password, "rt_before")

		return got, v
	}
	source := func() pdcmd.Source {
		v, err := (&pdcmd.Login{SignIn: p.client(), TokenFile: token}).Source()
		x.NoError(err)

		return v
	}
	down := status.Error(codes.Unavailable, "down for a moment")
	login := func() string {
		refuse = down
		x.NoError(pdcmd.WriteSecretFile(token, []byte("rt_before")))
		got, v := run("login", "--user", "kim", "--password-file", "-", "--json")
		x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
		x.ErrorContains(got.Err, "the commands are still sent with the token kept in "+token+" until it has taken it; `loft auth status` asks again")
		x.Equal("unconfirmed", v["status"])
		x.Equal("token", v["source"])
		x.Equal("key", v["waiting"].(map[string]any)["source"])
		x.Equal(pdcmd.SourceToken, source())
		p.introspects(p.client())

		return p.kept()
	}

	is := login()
	got, v := run("status", "--json")
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.Equal("unconfirmed", v["status"])
	x.Equal("token", v["source"])
	x.Equal(p.a.At, v["waiting"].(map[string]any)["keyAt"])
	x.Equal(is, p.kept())
	x.Equal(pdcmd.SourceToken, source())

	refuse = nil
	got, v = run("status", "--json")
	x.NoError(got.Err)
	x.Equal("signed_in", v["status"])
	x.Equal("key", v["source"])
	x.Equal("kim", v["account"])
	x.NotContains(v, "waiting")
	x.NoFileExists(token)
	x.Equal(pdcmd.SourceSignIn, source())
	x.Equal(is, p.kept())
	x.True(p.alive(is))

	is = login()
	refuse = status.Error(codes.Unauthenticated, "who?")
	got, v = run("status", "--json")
	x.Equal(4, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the server did not take the sign-in: who?; the commands are sent with the token kept in "+token+", which is as it was")
	x.Equal("failed", v["status"])
	x.Equal("token", v["source"])
	x.NoFileExists(p.file)
	x.False(p.alive(is))
	x.Equal(pdcmd.SourceToken, source())
	refuse = nil
	_, v = run("status", "--json")
	x.Equal(map[string]any{"status": "signed_in", "source": "token", "account": "kim"}, v)
}

// TestATokenIsNotKeptBesideAKeyThatCouldNotBeEnded: the two together are a
// sign-in the server has yet to take, and `status` would give up the token for
// the sign-in it was pasted in place of.
func TestATokenIsNotKeptBesideAKeyThatCouldNotBeEnded(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	x.NoError(p.run(p.kim(), "login", "--user", "kim", "--password-file", "-").Err)
	is := p.kept()

	back := p.endless()
	got := p.run("rt_pasted", "login", "--with-token")
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the token is not kept, since the sign-in here could not be ended: ")
	x.NoFileExists(p.file + ".token")
	x.Equal(is, p.kept())

	back()
	x.NoError(p.run("rt_pasted", "login", "--with-token").Err)
	x.FileExists(p.file + ".token")
	x.NoFileExists(p.file)
	x.False(p.alive(is))
}

// TestARefusalIsWhatIsSaidThoughTheKeyCouldNotBeEnded: the server's no is the
// answer and the exit code, from `login` and from `status`, and the key that is
// left alive is said beside it, with what ends it.
func TestARefusalIsWhatIsSaidThoughTheKeyCouldNotBeEnded(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	password := p.kim()
	token := p.file + ".token"
	var refuse error
	run := func(args ...string) (xlitest.Result, map[string]any) {
		cmd := p.loft(func(a *authcmd.Auth) {
			a.Who = func(context.Context, credentials.PerRPCCredentials) (string, error) { return "kim", refuse }
		})
		got := xlitest.Harness{Cmd: cmd, Ctx: t.Context(), Stdin: password}.Run(t, append([]string{"auth"}, append(args, "--json")...)...)
		p.quiet(got, password)

		return got, object(t, got)
	}
	login := []string{"login", "--user", "kim", "--password-file", "-", "--name", "laptop"}
	no := status.Error(codes.PermissionDenied, "nobody here")
	const undone = "; the key could not be ended, and is kept: "
	ends := "; `loft auth logout` ends it, or removing laptop from your keys at " + p.a.At

	back := p.endless()
	refuse = no
	got, v := run(login...)
	x.Equal(4, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the server did not take the sign-in: nobody here"+undone)
	x.ErrorContains(got.Err, ends)
	x.Equal("failed", v["status"])
	is := p.kept()
	x.True(p.alive(is))
	// What it says to do is what does it.
	back()
	x.NoError(p.run("", "logout").Err)
	x.False(p.alive(is))

	// And the same where `status` is who is told.
	refuse = status.Error(codes.Unavailable, "down")
	x.NoError(pdcmd.WriteSecretFile(token, []byte("rt_before")))
	got, _ = run(login...)
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	back = p.endless()
	refuse = no
	got, v = run("status")
	x.Equal(4, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the server did not take the sign-in: nobody here; the commands are sent with the token kept in "+token+", which is as it was"+undone)
	x.ErrorContains(got.Err, ends)
	x.Equal("failed", v["status"])
	x.Contains(v, "waiting", "it is still kept")
	x.FileExists(token)

	// The other way to be undone: the server took it, and the token before it
	// cannot be removed. That is a failure, and not an account app to try again.
	refuse = nil
	x.NoError(os.Remove(token))
	back()
	x.NoError(p.run("", "logout").Err)
	x.NoError(os.MkdirAll(filepath.Join(token, "in the way"), 0o700))
	p.endless()
	got, v = run(login...)
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "could not be removed, so you are not signed in: ")
	x.ErrorContains(got.Err, ends)
	x.Equal("failed", v["status"])
}

// TestAFileThatCannotBeWrittenIsAFailure, and not somebody to ask again. The key
// was made by then and nobody holds it, so it is ended; and where it cannot be,
// the person is told which one to remove.
func TestAFileThatCannotBeWrittenIsAFailure(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	// A file where the directory is to be, which root is refused too.
	x.NoError(os.WriteFile(filepath.Dir(p.file), nil, 0o600))
	var ended []string
	there := p.a.Http
	p.a.Http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/device/end" {
			ended = append(ended, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		}

		return there.Transport.RoundTrip(r)
	})}
	password := p.kim()
	login := []string{"login", "--user", "kim", "--password-file", "-", "--name", "laptop"}
	got := p.run(password, login...)
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the sign-in could not be kept: ")
	x.NotContains(got.Err.Error(), "ends it")
	x.Len(ended, 1)
	x.False(p.alive(ended[0]))

	// The name is free again, which it is of a key that has ended.
	p.endless()
	got = p.run(password, login...)
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the sign-in could not be kept: ")
	x.ErrorContains(got.Err, "; the key made for it could not be ended: ")
	x.ErrorContains(got.Err, "; removing laptop from your keys at "+p.a.At+" ends it")
}

// TestALogoutSaysBothThingsThatFailed, the token that could not be removed and
// the key that could not be ended, as two sentences.
func TestALogoutSaysBothThingsThatFailed(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	x.NoError(p.run(p.kim(), "login", "--user", "kim", "--password-file", "-").Err)
	x.NoError(os.MkdirAll(filepath.Join(p.file+".token", "in the way"), 0o700))
	back := p.endless()
	got := p.run("", "logout")
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.Regexp(`^the kept token: .*\S; the key could not be ended, and is kept: .*nobody there$`, got.Err.Error())

	// Run again it is the token alone, which is a failure.
	back()
	got = p.run("", "logout")
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorContains(got.Err, "the kept token: ")
	x.NotContains(got.Err.Error(), "; ")
	x.NoFileExists(p.file)
}

// endless is an account app that is not reached to end a key at, until back.
func (p *place) endless() (back func()) {
	there := p.a.Http
	away := *there
	away.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/device/end" {
			return nil, &net.OpError{Op: "dial", Err: errors.New("nobody there")}
		}

		return there.Transport.RoundTrip(r)
	})
	p.a.Http = &away

	return func() { p.a.Http = there }
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestANameInUseIsSaidAsWhichItIs: the account app refuses a key of a name
// that is another's that has not ended, after the proof, and the command says
// whether it is the sign-in kept here or a key this machine does not keep, and
// what to do for each. Nobody was signed out by it.
func TestANameInUseIsSaidAsWhichItIs(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	password := p.kim()
	login := []string{"login", "--user", "kim", "--password-file", "-", "--name", "laptop"}
	x.NoError(p.run(password, login...).Err)
	was := p.kept()

	got := p.run(password, login...)
	x.Equal(ahead, got.Stderr)
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.EqualError(got.Err, "--name: the sign-in kept here is called that, and has not ended: sign out first (`loft auth logout`), or leave --name out")
	x.Equal(was, p.kept())
	x.True(p.alive(was))

	// As one object it is on standard error all the same, and before a password
	// was looked for; and once where the sign-in is in two runs.
	got = p.run("", append(login, "--json")...)
	x.Equal(ahead, got.Stderr)
	x.Equal("failed", object(t, got)["status"])
	got = p.run("", "login", "--no-wait", "--name", "laptop")
	x.True(strings.HasPrefix(got.Stderr, ahead), "%s", got.Stderr)
	got = p.run("", "login", "--wait", "1")
	x.NotContains(got.Stderr, ahead)

	// The kept file gone, the key is one this machine does not keep.
	x.NoError(os.Remove(p.file))
	got = p.run(password, login...)
	x.Empty(got.Stderr)
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.EqualError(got.Err, "--name: a key of yours is called that already: say another --name, or leave it out")
	x.True(p.alive(was))

	// Another name, or none, is no conflict.
	x.NoError(p.run(password, "login", "--user", "kim", "--password-file", "-").Err)
	x.True(p.alive(was))
	got = p.run(password, "login", "--user", "kim", "--password-file", "-")
	x.NoError(got.Err)
	x.Empty(got.Stderr)
}

// ahead is what is said of a name the sign-in kept here has.
const ahead = "The sign-in kept here is called laptop already, and this one is refused at the end unless that one has ended. Sign out first (`loft auth logout`), or leave --name out.\n"

// TestANameOfASignInThatEndedElsewhereIsSaidAndTaken: nothing kept here can tell
// that it ended, so the person is told, and the sign-in is made.
func TestANameOfASignInThatEndedElsewhereIsSaidAndTaken(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	login := []string{"login", "--user", "kim", "--password-file", "-", "--name", "laptop"}
	x.NoError(p.run(p.kim(), login...).Err)
	was := p.kept()

	// A password issued now signs her out of everything before it.
	password := p.kim()
	x.False(p.alive(was))
	got := p.run(password, login...)
	x.NoError(got.Err)
	x.Equal(ahead, got.Stderr)
	x.Equal("signed in\n", got.Stdout)
	x.NotEqual(was, p.kept())
}

func object(t *testing.T, got xlitest.Result) map[string]any {
	t.Helper()
	var v map[string]any
	require.NoError(t, json.Unmarshal([]byte(got.Stdout), &v), "%q", got.Stdout)

	return v
}

// TestANameInUseIsSaidThoughABrowserApprovedIt: the refusal comes by the poll
// then, with another status (`account`'s own test holds the poll to these
// words), and is known by its word all the same, in one run and in two.
func TestANameInUseIsSaidThoughABrowserApprovedIt(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.a.Http = &http.Client{Transport: answering{p.a.Http.Transport, "/device/poll", http.StatusBadRequest,
		`{"error":"refused","error_description":"name: you already have a key called that"}`}}
	const says = "--name: a key of yours is called that already: say another --name, or leave it out"

	got := p.run("", "login", "--device", "--name", "laptop")
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.EqualError(got.Err, says)

	x.NoError(p.run("", "login", "--no-wait", "--name", "laptop").Err)
	got = p.run("", "login", "--wait", "30")
	x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.EqualError(got.Err, says)
}

// TestARefusalWithNoWordIsSaidAsItIs: an account app from before it named the
// field, and a `409` that is about something else.
func TestARefusalWithNoWordIsSaidAsItIs(t *testing.T) {
	for _, says := range []string{"you already have a key called that", "scope: that is in the way"} {
		t.Run(says, func(t *testing.T) {
			x := require.New(t)
			p := newPlace(t)
			password := p.kim()
			login := []string{"login", "--user", "kim", "--password-file", "-", "--name", "laptop"}
			x.NoError(p.run(password, login...).Err)
			p.a.Http = &http.Client{Transport: answering{p.a.Http.Transport, "/device/approve", http.StatusConflict, says + "\n"}}
			got := p.run(password, login...)
			x.Equal(1, pdcmd.ExitCode(got.Err), "%v", got.Err)
			x.EqualError(got.Err, says)
		})
	}
}

// answering is an account app with an answer of this test's own at one route.
type answering struct {
	http.RoundTripper

	path   string
	status int
	body   string
}

func (a answering) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path != a.path {
		return a.RoundTripper.RoundTrip(r)
	}
	h := http.Header{"Content-Type": {"text/plain; charset=utf-8"}}
	if strings.HasPrefix(a.body, "{") {
		h.Set("Content-Type", "application/json")
	}

	return &http.Response{StatusCode: a.status, Header: h, Body: io.NopCloser(strings.NewReader(a.body)), Request: r}, nil
}

// polling is the account app with something between a poll and it.
func (p *place) polling(poll func(http.RoundTripper, *http.Request) (*http.Response, error)) (polls *atomic.Int64) {
	there := p.a.Http
	polls = &atomic.Int64{}
	p.a.Http = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/device/poll" {
			return there.Transport.RoundTrip(r)
		}
		polls.Add(1)

		return poll(there.Transport, r)
	})}
	p.t.Cleanup(func() { p.a.Http = there })

	return polls
}

// slow is a poll that takes a while to get there, or until it is given up on.
func slow(d time.Duration) func(http.RoundTripper, *http.Request) (*http.Response, error) {
	return func(to http.RoundTripper, r *http.Request) (*http.Response, error) {
		select {
		case <-r.Context().Done():
			return nil, r.Context().Err()
		case <-time.After(d):
			return to.RoundTrip(r)
		}
	}
}

// TestAWaitIsOverWhenItWasSaidToBe, though the account app has not answered the
// poll: the command exits 7, the sign-in is pending as it was, and a later run
// finishes that one.
func TestAWaitIsOverWhenItWasSaidToBe(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	got := p.run("", "login", "--no-wait", "--json")
	x.NoError(got.Err)
	begun := object(t, got)

	there := p.a.Http
	// Far past the wait, so that a loaded machine is told from a wait that
	// went on for the answer.
	polls := p.polling(slow(20 * time.Second))
	began := time.Now()
	got = p.run("", "login", "--wait", "1", "--json")
	x.Less(time.Since(began), 10*time.Second)
	x.Equal(7, pdcmd.ExitCode(got.Err), "%v", got.Err)
	x.ErrorIs(got.Err, signin.ErrPending)
	x.Equal(begun, object(t, got), "another sign-in, or not one that is pending")
	x.EqualValues(1, polls.Load())

	p.a.Http = there
	p.a.Approve(t, begun["userCode"].(string), p.e.Kim)
	got = p.run("", "login", "--wait", "30")
	x.NoError(got.Err)
	p.introspects(p.client())
}

// TestNothingIsSentOnceAWaitIsOver.
func TestNothingIsSentOnceAWaitIsOver(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	_, in := p.open(signin.Asking{})
	_, err := in.Browser(t.Context())
	x.NoError(err)

	polls := p.polling(slow(0))
	in, err = p.client().Resume()
	x.NoError(err)
	x.ErrorIs(in.Wait(t.Context(), time.Now().Add(-time.Second)), signin.ErrPending)
	x.Zero(polls.Load())
	_, err = p.client().Resume()
	x.NoError(err)
}

// TestAWaitItsCallerGaveUpOnIsTheCallers, and not one that ran out: the
// context's error, with the sign-in kept.
func TestAWaitItsCallerGaveUpOnIsTheCallers(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	_, in := p.open(signin.Asking{})
	_, err := in.Browser(t.Context())
	x.NoError(err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p.polling(func(to http.RoundTripper, r *http.Request) (*http.Response, error) {
		cancel()

		return slow(20*time.Second)(to, r)
	})
	in, err = p.client().Resume()
	x.NoError(err)
	err = in.Wait(ctx, time.Now().Add(time.Minute))
	x.ErrorIs(err, context.Canceled)
	x.NotErrorIs(err, signin.ErrPending)
	_, err = p.client().Resume()
	x.NoError(err)
}

// TestAKeyThatHasBegunToArriveIsKept, though the wait ends before it is all here:
// it is handed over once, and given up on it would be nobody's, alive in the
// person's list. One that stops in the middle does not hold the command, and is
// no refusal of the account app's.
func TestAKeyThatHasBegunToArriveIsKept(t *testing.T) {
	for name, c := range map[string]struct {
		wait time.Duration
		rest time.Duration
		kept bool
	}{
		"to its end":            {3 * time.Second, 3200 * time.Millisecond, true},
		"and is never all here": {3 * time.Second, time.Minute, false},
		// What an answer has past the wait is beside what is left of it.
		"slowly, well within a long wait": {25 * time.Second, 6500 * time.Millisecond, true},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			p := newPlace(t)
			_, in := p.open(signin.Asking{})
			code, err := in.Browser(t.Context())
			x.NoError(err)
			p.a.Approve(t, code.Code, p.e.Kim)

			// The account app's own answer, whose body comes later than its head.
			real := p.a.Http
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				req, err := http.NewRequestWithContext(r.Context(), r.Method, p.a.At+r.URL.Path, r.Body)
				if err != nil {
					w.WriteHeader(http.StatusBadGateway)
					return
				}
				req.Header = r.Header.Clone()
				res, err := real.Do(req)
				if err != nil {
					w.WriteHeader(http.StatusBadGateway)
					return
				}
				defer res.Body.Close()
				w.Header().Set("content-type", res.Header.Get("content-type"))
				w.WriteHeader(res.StatusCode)
				_ = http.NewResponseController(w).Flush()
				select {
				case <-r.Context().Done():
				case <-time.After(c.rest):
					_, _ = io.Copy(w, res.Body)
				}
			}))
			t.Cleanup(s.Close)
			at, err := url.Parse(s.URL)
			x.NoError(err)
			p.polling(func(_ http.RoundTripper, r *http.Request) (*http.Response, error) {
				r = r.Clone(r.Context())
				r.URL.Host, r.Host = at.Host, at.Host

				return http.DefaultTransport.RoundTrip(r)
			})

			client := p.client()
			in, err = client.Resume()
			x.NoError(err)
			began := time.Now()
			err = in.Wait(t.Context(), began.Add(c.wait))
			x.Less(time.Since(began), 30*time.Second)
			if c.kept {
				x.NoError(err)
				p.introspects(client)

				return
			}
			x.ErrorIs(err, signin.ErrPending)
			_, err = p.client().Resume()
			x.NoError(err, "forgotten, as after a refusal")
		})
	}
}

// alive is whether roster answers `key` for the app.
func (p *place) alive(key string) bool {
	p.t.Helper()
	as, err := p.e.As(p.t.Context())
	require.NoError(p.t, err)
	_, err = pdpb.NewTokenServiceClient(p.e.Dial(p.t)).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: key}.Build())

	return err == nil
}
