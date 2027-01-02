package signin_test

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/signin"
)

// person is somebody at a terminal: what they see, the command's words and what
// they type where it is echoed, and their hands.
type person struct {
	t   *testing.T
	pty *os.File
	out bytes.Buffer // standard output, which is no part of the screen here

	mu     sync.Mutex
	screen strings.Builder
	read   int
	ended  chan error
}

// at runs the command with somebody at it.
func (p *place) at(args ...string) *person {
	p.t.Helper()

	return p.atWith(nil, args...)
}

// atWith is [place.at] with standard error written to `errs`, where it is not
// nil, and not to the terminal.
func (p *place) atWith(errs *os.File, args ...string) *person {
	p.t.Helper()
	x := require.New(p.t)
	pty, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	x.NoError(err)
	p.t.Cleanup(func() { pty.Close() })
	x.NoError(unix.IoctlSetPointerInt(int(pty.Fd()), unix.TIOCSPTLCK, 0))
	n, err := unix.IoctlGetInt(int(pty.Fd()), unix.TIOCGPTN)
	x.NoError(err)
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	x.NoError(err)
	p.t.Cleanup(func() { tty.Close() })

	v := &person{t: p.t, pty: pty, ended: make(chan error, 1)}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := pty.Read(b)
			v.mu.Lock()
			v.screen.Write(b[:n])
			v.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	cmd := p.loft()
	cmd.ReadCloser, cmd.Writer, cmd.ErrWriter = tty, &v.out, io.Writer(tty)
	if errs != nil {
		cmd.ErrWriter = errs
	}
	go func() { v.ended <- cmd.Run(p.t.Context(), append([]string{"auth"}, args...)) }()

	return v
}

// sees waits for words that were not there when it was last asked, and answers
// what came with them.
//
// A command that printed the words and ended at once did not end before them.
// What it wrote last is read off the terminal by a goroutine of its own, and
// the screen looked at here is a copy made before the end was asked about. So
// once the command has ended the screen is looked at for a little longer
// ([settles]), and the end is kept for [person.ends].
func (v *person) sees(words string) string {
	v.t.Helper()
	var over *error
	end := time.Now().Add(30 * time.Second)
	for ; time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		v.mu.Lock()
		all := v.screen.String()
		v.mu.Unlock()
		if i := strings.Index(all[v.read:], words); i >= 0 {
			came := all[v.read : v.read+i+len(words)]
			v.read += i + len(words)
			if over != nil {
				v.ended <- *over
			}

			return came
		}
		if over != nil {
			continue
		}
		select {
		case err := <-v.ended:
			over = &err
			if last := time.Now().Add(settles); last.Before(end) {
				end = last
			}
		default:
		}
	}
	if over != nil {
		v.t.Fatalf("it ended before %q: %v", words, *over)
	}
	v.t.Fatalf("never saw %q", words)

	return ""
}

// settles is how long after a command ended its last words may take to reach
// the screen, on a machine that is doing a great deal else.
const settles = 2 * time.Second

func (v *person) types(s string) {
	v.t.Helper()
	// Once the echo is off, where it is to be: a person is slower than this.
	time.Sleep(100 * time.Millisecond)
	_, err := v.pty.WriteString(s + "\n")
	require.NoError(v.t, err)
}

func (v *person) ends() error {
	v.t.Helper()
	select {
	case err := <-v.ended:
		return err
	case <-time.After(30 * time.Second):
		v.t.Fatal("it did not end")

		return nil
	}
}

func (v *person) saw(s string) bool {
	time.Sleep(50 * time.Millisecond)
	v.mu.Lock()
	defer v.mu.Unlock()

	return strings.Contains(v.screen.String()+v.out.String(), s)
}

// TestAPersonAtATerminalIsAskedHowAndSignsIn: the ways, a name, a password that
// is not echoed, asked again where it was wrong, and a code.
func TestAPersonAtATerminalIsAskedHowAndSignsIn(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	seed := p.app()
	password := p.kim()

	v := p.at("login")
	ways := v.sees("Which [1]: ")
	x.Contains(ways, "Sign in at ")
	x.Contains(ways, " ("+p.host()+"):", "where the password goes is not said")
	x.Contains(ways, "1  with a password, here")
	x.Contains(ways, "2  in a browser, with a security key or any other way")
	v.types("9")
	v.sees("A number from 1 to 2.")
	v.sees("Which [1]: ")
	v.types("")
	v.sees("Name or address: ")
	v.types("kim")
	v.sees("Password: ")
	v.types("not-hers")
	v.sees("not a name and a password")
	v.sees("Name or address: ")
	v.types("kim")
	v.sees("Password: ")
	v.types(password)
	v.sees("Code from your authenticator app: ")
	v.types(codeOf(seed))
	x.NoError(v.ends())
	x.Equal("signed in\n", v.out.String())
	x.False(v.saw(password), "the password is on the screen")
	x.False(v.saw("not-hers"), "the password is on the screen")
	p.introspects(p.client())
}

// directories are two of acme's, by the names and addresses the account app
// answers them with.
func (p *place) directories() {
	p.t.Helper()
	for name, issuer := range map[string]string{"corp": "https://login.example.com/0f3c/v2.0", "github": "https://github.com"} {
		_, err := p.e.Server.Ungated.Connection().Add(p.t.Context(), rstr.ConnectionAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: p.e.Acme.Bytes()}.Build(), Name: name, Issuer: issuer, ClientId: "acme",
		}.Build())
		require.NoError(p.t, err)
	}
}

// elsewhere is a machine with no browser to open, as one reached over SSH is.
func elsewhere(t *testing.T) { t.Setenv("SSH_CONNECTION", "192.0.2.1 50000 192.0.2.2 22") }

// opens is a machine with a browser, and the file the address it was opened at
// is written to.
func opens(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	at := filepath.Join(dir, "opened")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "xdg-open"), []byte("#!/bin/sh\nprintf %s \"$1\" >'"+at+"'\n"), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("DISPLAY", ":0")

	return at
}

// all is the screen so far, with a line's end as it was written.
func (v *person) all() string {
	time.Sleep(50 * time.Millisecond)
	v.mu.Lock()
	defer v.mu.Unlock()

	return strings.ReplaceAll(v.screen.String(), "\r\n", "\n")
}

// userCode is a code as the command shows it.
var userCode = regexp.MustCompile(`approve the code ([A-Z0-9]+(?:-[A-Z0-9]+)*)`)

// approved is Kim approving the code on the screen, signed in at the account
// app by a password, which their tenant takes by then whatever it said before.
func (p *place) approved(v *person) string {
	p.t.Helper()
	p.tenant(rstr.TenantConfig_builder{}.Build())
	m := userCode.FindStringSubmatch(v.all())
	require.Len(p.t, m, 2, "%s", v.all())
	p.a.Approve(p.t, m[1], p.e.Kim)

	return m[1]
}

// TestNothingIsAskedWhereABrowserIsAllThereIs: whichever were answered, the
// person would pick on the page, so they are sent there, with the words the flag
// for it has.
func TestNothingIsAskedWhereABrowserIsAllThereIs(t *testing.T) {
	t.Run("elsewhere", func(t *testing.T) {
		x := require.New(t)
		p := newPlace(t)
		p.tenant(rstr.TenantConfig_builder{Password: proto.Bool(false)}.Build())
		p.directories()
		elsewhere(t)

		v := p.at("login")
		v.sees("and approve the code ")
		v.sees("\r\n\r\n")
		code := p.approved(v)
		x.NoError(v.ends())
		x.Equal("Open this address in a browser, anywhere:\n\n  "+p.a.At+"/device?user_code="+code+"\n\nand approve the code "+code+"\n\n", v.all())
		x.Equal("signed in\n", v.out.String())
		p.introspects(p.client())
	})
	t.Run("on this machine", func(t *testing.T) {
		x := require.New(t)
		p := newPlace(t)
		p.tenant(rstr.TenantConfig_builder{Password: proto.Bool(false)}.Build())
		p.directories()
		opened := opens(t)

		v := p.at("login")
		v.sees("open this address:")
		v.sees("\r\n\r\n")
		v.sees("\r\n\r\n")
		code := p.approved(v)
		x.NoError(v.ends())
		at := p.a.At + "/device?user_code=" + code
		x.Equal("Sign in in the browser that was opened and approve the code "+code+". If none was, open this address:\n\n  "+at+"\n\n", v.all())
		x.Eventually(func() bool {
			b, err := os.ReadFile(opened)
			return err == nil && string(b) == at
		}, 30*time.Second, 10*time.Millisecond, "no browser was opened at it")
		x.Equal("signed in\n", v.out.String())
		p.introspects(p.client())
	})
}

// TestTheBrowserIsOneLineOfWhatIsAsked, however many ways are its, and it says
// them by name. It can be chosen after a password too, where the address typed
// is a directory's.
func TestTheBrowserIsOneLineOfWhatIsAsked(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.tenant(rstr.TenantConfig_builder{RoutedOnly: true}.Build())
	p.directories()
	_, err := p.e.Server.Ungated.MailDomain().Add(t.Context(), rstr.MailDomainAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: p.e.Acme.Bytes()}.Build(), Name: "acme.example", Provider: "corp",
	}.Build())
	x.NoError(err)
	elsewhere(t)

	_, in := p.open(signin.Asking{})
	_, err = in.Ways(t.Context())
	x.NoError(err)

	v := p.at("login")
	v.sees("Which [1]: ")
	x.Regexp(`^Sign in at `+regexp.QuoteMeta(in.Tenant+" ("+p.host()+")")+`:

  1  with a password, here
  2  in a browser: (corp, github|github, corp), a security key or any other way

Which \[1\]: $`, v.all())
	v.types("3")
	v.sees("A number from 1 to 2.")
	v.sees("Which [1]: ")
	v.types("")
	v.sees("Name or address: ")
	v.types("kim@acme.example")
	v.sees("Password: ")
	v.types("whatever")
	v.sees("Which [1]: ")
	v.types("2")
	v.sees("and approve the code ")
	v.sees("\r\n\r\n")
	p.approved(v)
	x.NoError(v.ends())
	x.NotContains(v.all(), "https://login.example.com", "a directory's address")
	x.NotContains(v.all(), "https://github.com", "a directory's address")
	p.introspects(p.client())

	v = p.at("login")
	v.sees("Which [1]: ")
	v.types("1")
	v.sees("Name or address: ")
	v.types("kim")
	v.sees("Password: ")
	v.types(p.kim())
	x.NoError(v.ends())
}

// TestAPersonIsToldTheNameIsKeptHereBeforeTheyAreAsked, once, with a list to
// choose from and with a name given ahead, and is asked all the same.
func TestAPersonIsToldTheNameIsKeptHereBeforeTheyAreAsked(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	password := p.kim()
	x.NoError(p.run(password, "login", "--user", "kim", "--password-file", "-", "--name", "laptop").Err)
	const says = "The sign-in kept here is called laptop already"

	v := p.at("login", "--user", "kim", "--name", "laptop")
	x.Contains(v.sees("Sign in at "), says)
	v.sees("Password: ")
	v.types("not-hers")
	v.sees("not a name and a password")
	x.NotContains(v.sees("Password: "), says, "said once a run")
	v.types(password)
	x.ErrorContains(v.ends(), "--name: the sign-in kept here is called that, and has not ended")

	v = p.at("login", "--name", "laptop")
	x.Contains(v.sees("Sign in at "), says)
	v.sees("Which [1]: ")

	v = p.at("login", "--name", "desk")
	x.NotContains(v.sees("Which [1]: "), says)
}

// TestAPersonSetsAnAuthenticatorAppUpAtATerminal: shown what the app needs, and
// the recovery codes once its first code was good and not before.
func TestAPersonSetsAnAuthenticatorAppUpAtATerminal(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.tenant(rstr.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build())

	v := p.at("login", "--user", "kim")
	before := v.sees("Password: ")
	x.Contains(before, "Sign in at ")
	x.Contains(before, " ("+p.host()+"):", "where the password goes is not said before it is asked")
	v.types(p.kim())
	shown := v.sees("The code it shows: ")
	x.NotContains(shown, "Recovery codes")
	x.NotContains(shown, "Sign in at ", "said once a run")
	m := regexp.MustCompile(`authenticator app:\s+([A-Z2-7]+)\s`).FindStringSubmatch(shown)
	x.Len(m, 2)
	v.types(codeOf(seedOf(t, m[1])))
	codes := v.sees("Recovery codes")
	x.NotEmpty(codes)
	x.NoError(v.ends())
	time.Sleep(50 * time.Millisecond)
	v.mu.Lock()
	after := v.screen.String()[v.read:]
	v.mu.Unlock()
	x.Len(regexp.MustCompile(`(?m)^  [a-z2-7]{5}-[a-z2-7]{5}\r?$`).FindAllString(after, -1), vouch.RecoveryCodes)
	p.introspects(p.client())
}

// TestNothingIsSetUpWhereWhatIsWrittenIsNotReadAtATerminal: at a terminal, with
// standard error to a file, the secret of an app and its recovery codes would
// be kept there.
func TestNothingIsSetUpWhereWhatIsWrittenIsNotReadAtATerminal(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.tenant(rstr.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build())
	log := filepath.Join(t.TempDir(), "login.log")
	f, err := os.Create(log)
	x.NoError(err)
	t.Cleanup(func() { f.Close() })

	v := p.atWith(f, "login", "--user", "kim")
	x.Eventually(func() bool {
		b, err := os.ReadFile(log)
		return err == nil && strings.Contains(string(b), "Password: ")
	}, 30*time.Second, 10*time.Millisecond)
	v.types(p.kim())
	err = v.ends()
	x.Equal(6, pdcmd.ExitCode(err), "%v", err)
	x.ErrorContains(err, "what is written here is not read at a terminal")

	b, err := os.ReadFile(log)
	x.NoError(err)
	v.mu.Lock()
	written := string(b) + v.screen.String() + v.out.String()
	v.mu.Unlock()
	x.NotContains(written, "otpauth")
	x.NotContains(written, "authenticator app:")
	x.NotRegexp(`[A-Z2-7]{16,}`, written, "a seed")
	x.NotRegexp(`[a-z2-7]{5}-[a-z2-7]{5}`, written, "a recovery code")
}

// TestTheRecoveryCodesAreShownThoughWhatFollowsTheAppsCodeFails: once its first
// code was taken the app is theirs, and its codes are shown nowhere else. Here
// the key is narrowed to what Kim does not hold, which is refused after it.
func TestTheRecoveryCodesAreShownThoughWhatFollowsTheAppsCodeFails(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.tenant(rstr.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build())
	password := p.kim()

	v := p.at("login", "--user", "kim", "--allow", get)
	v.sees("Password: ")
	v.types(password)
	shown := v.sees("The code it shows: ")
	m := regexp.MustCompile(`authenticator app:\s+([A-Z2-7]+)\s`).FindStringSubmatch(shown)
	x.Len(m, 2)
	v.types(codeOf(seedOf(t, m[1])))
	v.sees("Recovery codes")
	err := v.ends()
	x.Equal(4, pdcmd.ExitCode(err), "%v", err)
	x.ErrorContains(err, "more than you hold")
	time.Sleep(50 * time.Millisecond)
	v.mu.Lock()
	after := v.screen.String()[v.read:]
	v.mu.Unlock()
	codes := regexp.MustCompile(`(?m)^  ([a-z2-7]{5}-[a-z2-7]{5})\r?$`).FindAllStringSubmatch(after, -1)
	x.Len(codes, vouch.RecoveryCodes)
	x.Equal(1, strings.Count(v.screen.String(), "Recovery codes"), "shown once")

	// The next sign-in asks for a code of the app, and one of those is good.
	c, in := p.open(signin.Asking{})
	step, err := in.Password(t.Context(), "kim", password)
	x.NoError(err)
	x.Equal(signin.Prove, step.Next)
	x.Contains(step.Factors, signin.Factor{Kind: signin.Totp, Here: true})
	step, err = in.Prove(t.Context(), signin.Recovery, "", codes[0][1])
	x.NoError(err)
	x.Equal(signin.Done, step.Next)
	p.introspects(c)
}

// TestAPersonWithSeveralAppsSaysWhich, before the code, which does not last.
func TestAPersonWithSeveralAppsSaysWhich(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.app()
	seed := p.app("work")

	v := p.at("login", "--user", "kim")
	v.sees("Password: ")
	v.types(p.kim())
	list := v.sees("Which authenticator app [1]: ")
	m := regexp.MustCompile(`(\d)  work`).FindStringSubmatch(list)
	x.Len(m, 2)
	v.types(m[1])
	v.sees("Code from your authenticator app: ")
	v.types(codeOf(seed))
	x.NoError(v.ends())
	p.introspects(p.client())
}

// TestAPersonIsNotAskedForEver: three wrong passwords end it, as wrong.
func TestAPersonIsNotAskedForEver(t *testing.T) {
	p := newPlace(t)
	v := p.at("login", "--user", "kim")
	for range 3 {
		v.sees("Password: ")
		v.types("not-hers")
	}
	require.Equal(t, 4, pdcmd.ExitCode(v.ends()))
}

// TestATokenIsPastedUnseen.
func TestATokenIsPastedUnseen(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	v := p.at("login", "--with-token")
	v.sees("Token: ")
	v.types("rt_pasted")
	x.NoError(v.ends())
	x.False(v.saw("rt_pasted"))
	x.FileExists(p.file + ".token")
}

// TestAnInterruptedPromptLeavesATerminalThatEchoes, which the read it leaves
// behind had turned off.
func TestAnInterruptedPromptLeavesATerminalThatEchoes(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	v := p.at("login", "--user", "kim")
	v.sees("Password: ")
	time.Sleep(100 * time.Millisecond)
	echoes := func() bool {
		s, err := unix.IoctlGetTermios(int(v.pty.Fd()), unix.TCGETS)
		x.NoError(err)

		return s.Lflag&unix.ECHO != 0
	}
	x.False(echoes())
	x.NoError(unix.Kill(os.Getpid(), unix.SIGINT))
	x.Equal(1, pdcmd.ExitCode(v.ends()))
	x.True(echoes())
}
