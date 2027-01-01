package signin

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/terminal"
)

// TestTheClientTouchesNoTerminal: the package asks nobody anything and draws
// nothing, so nothing in it may name a standard stream, print, read a terminal,
// or start a program -- a browser among them, which is payday's opener and a
// caller's to hand over.
func TestTheClientTouchesNoTerminal(t *testing.T) {
	x := require.New(t)
	files := token.NewFileSet()
	pkgs, err := parser.ParseDir(files, ".", func(v fs.FileInfo) bool { return !strings.HasSuffix(v.Name(), "_test.go") }, 0)
	x.NoError(err)
	x.NotEmpty(pkgs["signin"].Files)

	never := map[string]bool{
		"os.Stdin": true, "os.Stdout": true, "os.Stderr": true, "os.NewFile": true, "os.OpenFile": true, "os.Open": true,
		"fmt.Print": true, "fmt.Println": true, "fmt.Printf": true, "fmt.Scan": true, "fmt.Scanln": true, "fmt.Scanf": true,
		"authoidc.OpenBrowser": true, "authoidc.Headless": true,
	}
	for name, f := range pkgs["signin"].Files {
		for _, v := range f.Imports {
			path, _ := strconv.Unquote(v.Path.Value)
			switch path {
			case "golang.org/x/term", "github.com/lesomnus/xli", "os/exec", "syscall", "log", "log/slog", "bufio":
				t.Errorf("%s imports %s", name, path)
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch v := n.(type) {
			case *ast.SelectorExpr:
				if on, ok := v.X.(*ast.Ident); ok && never[on.Name+"."+v.Sel.Name] {
					t.Errorf("%s: %s.%s", files.Position(v.Pos()), on.Name, v.Sel.Name)
				}
			case *ast.CallExpr:
				if on, ok := v.Fun.(*ast.Ident); ok && (on.Name == "print" || on.Name == "println") {
					t.Errorf("%s: %s", files.Position(v.Pos()), on.Name)
				}
			}

			return true
		})
	}
}

// TestTheClientLinksNoneOfRosterButItsTerminal: an app's command line takes
// this without roster, and without `rstr`, which registers every message
// roster has when a program starts.
func TestTheClientLinksNoneOfRosterButItsTerminal(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	require.NoError(t, err)
	var of []string
	for _, v := range strings.Fields(string(out)) {
		if strings.HasPrefix(v, "github.com/lesomnus/roster/") {
			of = append(of, v)
		}
	}
	require.Equal(t, []string{"github.com/lesomnus/roster/terminal", "github.com/lesomnus/roster/signin"}, of)
}

// accountApp is a made-up account app that ends keys, and remembers which.
type accountApp struct {
	*httptest.Server
	status int
	ended  []string
}

func newAccountApp(t *testing.T) *accountApp {
	a := &accountApp{status: http.StatusNoContent}
	m := http.NewServeMux()
	m.HandleFunc("POST /device/end", func(w http.ResponseWriter, r *http.Request) {
		a.ended = append(a.ended, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		w.WriteHeader(a.status)
	})
	a.Server = httptest.NewServer(m)
	t.Cleanup(a.Close)

	return a
}

func clientOf(t *testing.T, server, file string) *Client {
	t.Helper()
	c, err := New(Config{Server: server, File: file})
	require.NoError(t, err)

	return c
}

// TestAKeyIsPresentedToTheServerItWasMadeForUntilItEnds: the key a sign-in left
// is what is presented, to that server and to no other, and not past its end;
// a sign-out ends it at the account app, and one that could not be asked has
// signed nobody out.
func TestAKeyIsPresentedToTheServerItWasMadeForUntilItEnds(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	a := newAccountApp(t)
	file := filepath.Join(t.TempDir(), "widget", "sign-in.json")
	c := clientOf(t, "https://widget.example.com", file)

	_, err := c.Token(ctx)
	x.ErrorIs(err, ErrNotSignedIn)
	_, err = c.State()
	x.ErrorIs(err, ErrNotSignedIn)
	ended, err := c.Logout(ctx)
	x.NoError(err, "nobody to sign out is no error")
	x.False(ended)

	way := terminal.Way{Account: a.URL, App: "widget"}
	k := kept{Road: Key, Way: way, Key: "rt_one", Name: "widget-laptop", Allow: []string{"/widget.S/Get"}, Ends: time.Now().Add(time.Hour), Subject: "erin"}
	x.NoError(c.keep(ctx, k))
	st, err := os.Stat(file)
	x.NoError(err)
	x.Equal(os.FileMode(0o600), st.Mode().Perm())

	got, err := c.Token(ctx)
	x.NoError(err)
	x.Equal("rt_one", got)
	s, err := c.State()
	x.NoError(err)
	x.Equal(State{Road: Key, Subject: "erin", Ends: s.Ends, Account: a.URL, Name: "widget-laptop", Allow: k.Allow}, s)
	x.False(s.Ends.IsZero())

	_, err = clientOf(t, "https://other.example.com", file).Token(ctx)
	x.ErrorIs(err, ErrNotSignedIn, "a key was handed to a server it was not made for")

	// The next one takes its place, and it is ended.
	k.Key = "rt_two"
	x.NoError(c.keep(ctx, k))
	x.Equal([]string{"rt_one"}, a.ended)

	// Past its end it is nobody's.
	k.Key, k.Ends = "rt_three", time.Now().Add(-time.Second)
	x.NoError(c.keep(ctx, k))
	_, err = c.Token(ctx)
	x.ErrorIs(err, ErrNotSignedIn)

	k.Key, k.Ends = "rt_four", time.Now().Add(time.Hour)
	x.NoError(c.keep(ctx, k))
	ended, err = c.Logout(ctx)
	x.NoError(err)
	x.True(ended)
	x.Equal([]string{"rt_one", "rt_two", "rt_three", "rt_four"}, a.ended)
	x.NoFileExists(file)

	// Roster could not be asked: the key may be alive, and is kept to try again.
	x.NoError(c.keep(ctx, k))
	a.status = http.StatusServiceUnavailable
	ended, err = c.Logout(ctx)
	x.Error(err)
	x.NotContains(err.Error(), "rt_four")
	x.False(ended)
	got, err = c.Token(ctx)
	x.NoError(err)
	x.Equal("rt_four", got)

	// An account app that will never end it leaves nobody signed in here, and
	// that is said.
	for _, status := range []int{http.StatusUnauthorized, http.StatusNotFound} {
		a.status = status
		x.NoError(c.keep(ctx, k))
		ended, err = c.Logout(ctx)
		x.NoError(err)
		x.False(ended)
		x.NoFileExists(file)
	}

	// Nor could the account app itself be reached; and a key past its end has
	// nobody to be asked about it.
	x.NoError(c.keep(ctx, k))
	a.Close()
	_, err = c.Logout(ctx)
	x.Error(err)
	x.FileExists(file)
	k.Ends = time.Now().Add(-time.Second)
	b, err := json.Marshal(kept{Server: c.c.Server, Road: Key, Way: way, Key: k.Key, Ends: k.Ends})
	x.NoError(err)
	x.NoError(os.WriteFile(file, b, 0o600))
	_, err = c.Logout(ctx)
	x.NoError(err)
	x.NoFileExists(file)
}

// TestAKeyThatCouldNotBeKeptIsEnded: no machine holds it, so it is ended where
// it was made, though the caller has gone; and where that fails too, what ends
// it by hand is said beside why it was not kept.
func TestAKeyThatCouldNotBeKeptIsEnded(t *testing.T) {
	x := require.New(t)
	a := newAccountApp(t)
	// A directory with something in it is no file to write over, for root too.
	file := filepath.Join(t.TempDir(), "sign-in.json")
	x.NoError(os.MkdirAll(filepath.Join(file, "in the way"), 0o700))
	c := clientOf(t, "https://widget.example.com", file)
	k := kept{Road: Key, Way: terminal.Way{Account: a.URL, App: "widget"}, Key: "rt_one", Name: "widget-laptop", Ends: time.Now().Add(time.Hour)}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := c.keep(ctx, k)
	x.ErrorContains(err, "the sign-in could not be kept: ")
	x.NotContains(err.Error(), "ends it")
	x.Equal([]string{"rt_one"}, a.ended)

	a.status = http.StatusServiceUnavailable
	err = c.keep(t.Context(), k)
	x.ErrorContains(err, "the sign-in could not be kept: ")
	x.ErrorContains(err, "; the key made for it could not be ended: ")
	x.ErrorContains(err, "; removing widget-laptop from your keys at "+a.URL+" ends it")
	x.NotContains(err.Error(), "rt_one")
	var no *Refused
	x.False(errors.As(err, &no), "it is the file that failed")
}

// TestAKeptSignInOthersMayReadIsNotPassedOver: neither used, nor taken for
// nobody being signed in.
func TestAKeptSignInOthersMayReadIsNotPassedOver(t *testing.T) {
	x := require.New(t)
	a := newAccountApp(t)
	file := filepath.Join(t.TempDir(), "sign-in.json")
	c := clientOf(t, "https://widget.example.com", file)
	x.NoError(c.keep(t.Context(), kept{Road: Key, Way: terminal.Way{Account: a.URL, App: "widget"}, Key: "rt_sekret", Ends: time.Now().Add(time.Hour)}))
	x.NoError(os.Chmod(file, 0o644))
	_, err := c.Token(t.Context())
	x.ErrorContains(err, "read by others")
	x.NotErrorIs(err, ErrNotSignedIn)
	x.NotContains(err.Error(), "sekret")
}

// TestAPasswordIsSentNowhereInTheClear: whoever names the address, the server
// itself or the issuer by a redirect.
func TestAPasswordIsSentNowhereInTheClear(t *testing.T) {
	x := require.New(t)
	for _, v := range []string{"http://widget.example.com", "widget.example.com", "ftp://widget.example.com", ""} {
		_, err := New(Config{Server: v, File: "f"})
		x.Error(err, v)
	}
	c := clientOf(t, "https://widget.example.com", "f")
	w, err := c.walk()
	x.NoError(err)
	_, err = w.post(t.Context(), &url.URL{Scheme: "http", Host: "login.example.com", Path: "/session"}, map[string]string{"password": "sekret"})
	x.ErrorContains(err, "not https")

	on := httptest.NewServer(http.RedirectHandler("http://login.example.com/login", http.StatusFound))
	t.Cleanup(on.Close)
	_, err = w.follow(t.Context(), on.URL, "login_challenge")
	x.ErrorContains(err, "not https")
}

// TestWhatASignInIsRefusedForIsSaidApart, on a made-up front door: what a
// deployment configures, and a test of the real one would have to be set up
// for.
func TestWhatASignInIsRefusedForIsSaidApart(t *testing.T) {
	var answer func(w http.ResponseWriter)
	password := true
	m := http.NewServeMux()
	m.HandleFunc("GET /providers", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tenant": map[string]string{"alias": "contoso"}, "password": password, "terminal": true,
			"providers": []map[string]string{{"name": "entra", "issuer": "https://login.example.com"}},
		})
	})
	m.HandleFunc("POST /session", func(w http.ResponseWriter, _ *http.Request) { answer(w) })
	m.HandleFunc("POST /session/enrol", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", http.StatusForbidden) })
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	m.Handle(terminal.WayPath, terminal.Way{Account: srv.URL, App: "widget"}.Handler())

	try := func(t *testing.T) (Step, error) {
		in, err := clientOf(t, srv.URL, filepath.Join(t.TempDir(), "f")).Open(t.Context(), Asking{})
		require.NoError(t, err)

		return in.Password(t.Context(), "erin", "sekret")
	}

	t.Run("too many tries", func(t *testing.T) {
		answer = func(w http.ResponseWriter) {
			w.Header().Set("Retry-After", "7")
			http.Error(w, "too many tries", http.StatusTooManyRequests)
		}
		_, err := try(t)
		var many *TooMany
		require.ErrorAs(t, err, &many)
		require.Equal(t, 7*time.Second, many.After)
	})
	t.Run("the front door is down", func(t *testing.T) {
		answer = func(w http.ResponseWriter) { http.Error(w, "cannot sign in", http.StatusInternalServerError) }
		_, err := try(t)
		var no *Refused
		require.ErrorAs(t, err, &no)
		require.Equal(t, http.StatusInternalServerError, no.Status)
		require.NotErrorIs(t, err, ErrPassword)
	})
	t.Run("a security key is a browser's", func(t *testing.T) {
		answer = func(w http.ResponseWriter) {
			_, _ = w.Write([]byte(`{"satisfied":["password"],"factors":[{"kind":"webauthn","name":"yubi"},{"kind":"totp","name":"phone"}]}`))
		}
		step, err := try(t)
		require.NoError(t, err)
		require.Equal(t, Step{Next: Prove, Factors: []Factor{{Kind: Webauthn, Name: "yubi"}, {Kind: Totp, Name: "phone", Here: true}}}, step)
	})
	t.Run("none can be set up here", func(t *testing.T) {
		answer = func(w http.ResponseWriter) { _, _ = w.Write([]byte(`{"factors":[],"enrol":["totp"]}`)) }
		_, err := try(t)
		require.ErrorIs(t, err, ErrSetUp)
	})
	t.Run("no password", func(t *testing.T) {
		password = false
		defer func() { password = true }()
		in, err := clientOf(t, srv.URL, filepath.Join(t.TempDir(), "f")).Open(context.Background(), Asking{})
		require.NoError(t, err)
		ways, err := in.Ways(t.Context())
		require.NoError(t, err)
		require.Equal(t, []Way{{Kind: Directory, Name: "entra", Issuer: "https://login.example.com"}, {Kind: Browser}}, ways)
		require.Equal(t, "contoso", in.Tenant)
		_, err = in.Password(t.Context(), "erin", "sekret")
		require.ErrorIs(t, err, ErrNoPassword)
	})
	t.Run("nowhere to be narrowed", func(t *testing.T) {
		at := httptest.NewServer(terminal.Way{Issuer: "https://sso.example.com", ClientId: "widget-cli", Audience: "urn:widget"}.Handler())
		t.Cleanup(at.Close)
		_, err := clientOf(t, at.URL, "f").Open(t.Context(), Asking{Allow: []string{"/widget.S/Get"}})
		require.ErrorIs(t, err, ErrNoKeys)
	})
}

// TestANameForAKeyIsOne: whatever the machine is called, it is an alias, and
// another each time.
func TestANameForAKeyIsOne(t *testing.T) {
	a, b := nameOf("widget"), nameOf("widget")
	require.NotEqual(t, a, b)
	require.Regexp(t, `^widget[a-z0-9-]*-[a-z0-9]{5}$`, a)
	require.LessOrEqual(t, len(a), 63)
}

// TestAServerThatNamesSomewhereElseThanWhatIsPinnedIsSentNothing, field by
// field and road by road: the refusal comes before the address it named is asked
// anything, and says its host and nothing else it answered.
func TestAServerThatNamesSomewhereElseThanWhatIsPinnedIsSentNothing(t *testing.T) {
	var asked atomic.Int64
	at := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	t.Cleanup(at.Close)
	host := strings.TrimPrefix(at.URL, "http://")
	narrowed := Asking{Allow: []string{"/widget.S/Get"}}

	const sso, account = "https://sso.example.com", "https://account.example.com"
	issuer := terminal.Way{Issuer: at.URL, ClientId: "widget-cli", Audience: "urn:widget", Scopes: []string{"openid", "offline_access"}}
	key := terminal.Way{Account: at.URL, App: "widget"}
	both := issuer
	both.Account, both.App = key.Account, key.App
	with := func(w terminal.Way, change func(*terminal.Way)) terminal.Way {
		change(&w)

		return w
	}

	// A document missing the audience now fails validation before it
	// reaches the pin. A stored answer still has to pass the pin itself.
	t.Run("no audience", func(t *testing.T) {
		asked.Store(0)
		answer := issuer
		answer.Audience = ""
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(answer)
		}))
		t.Cleanup(server.Close)
		client, err := New(Config{Server: server.URL, File: filepath.Join(t.TempDir(), "f"), Pinned: issuer})
		require.NoError(t, err)
		_, err = client.Open(t.Context(), Asking{})
		require.ErrorContains(t, err, "audience")
		require.Zero(t, asked.Load())
		err = client.elsewhere(answer, Issuer)
		require.ErrorIs(t, err, ErrElsewhere)
		require.EqualError(t, err, ErrElsewhere.Error()+": another API at the issuer at "+host)
	})

	for name, c := range map[string]struct {
		pinned, answer terminal.Way
		asking         Asking
		says           string // empty is a sign-in that goes on
	}{
		"an issuer":           {with(issuer, func(w *terminal.Way) { w.Issuer = sso }), issuer, Asking{}, "the issuer at " + host + ", and not the one at sso.example.com"},
		"a client":            {issuer, with(issuer, func(w *terminal.Way) { w.ClientId = "sekret" }), Asking{}, "another client of the issuer at " + host},
		"an audience":         {issuer, with(issuer, func(w *terminal.Way) { w.Audience = "sekret" }), Asking{}, "another API at the issuer at " + host},
		"scopes":              {issuer, with(issuer, func(w *terminal.Way) { w.Scopes = []string{"openid", "sekret"} }), Asking{}, "other scopes at the issuer at " + host},
		"an account app":      {with(key, func(w *terminal.Way) { w.Account = account }), key, Asking{}, "the account app at " + host + ", and not the one at account.example.com"},
		"an app":              {key, with(key, func(w *terminal.Way) { w.App = "sekret" }), Asking{}, "another app at the account app at " + host},
		"no issuer":           {with(both, func(w *terminal.Way) { w.Issuer = sso }), key, Asking{}, "no issuer, and not the one at sso.example.com"},
		"another path":        {with(key, func(w *terminal.Way) { w.Account += "/contoso" }), key, Asking{}, "another account app at " + host},
		"an issuer beside":    {key, both, Asking{}, "the issuer at " + host + ", and this command line knows of none"},
		"an account beside":   {issuer, both, narrowed, "the account app at " + host + ", and this command line knows of none"},
		"what is pinned":      {both, both, Asking{}, ""},
		"narrowed, as pinned": {both, both, narrowed, ""},
		"the issuer alone":    {terminal.Way{Issuer: at.URL}, issuer, Asking{}, ""},
		"its road, and more":  {issuer, both, Asking{}, ""},
		"a slash, an order":   {with(both, func(w *terminal.Way) { w.Account += "/"; w.Scopes = []string{"offline_access", "openid"} }), both, narrowed, ""},
		"nothing pinned":      {terminal.Way{}, both, Asking{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			asked.Store(0)
			server := httptest.NewServer(c.answer.Handler())
			t.Cleanup(server.Close)
			client, err := New(Config{Server: server.URL, File: filepath.Join(t.TempDir(), "f"), Pinned: c.pinned})
			x.NoError(err)
			in, err := client.Open(t.Context(), c.asking)
			if err == nil {
				// What a caller does next, which is what is not to be reached.
				_, werr := in.Password(t.Context(), "erin", "sekret")
				x.Error(werr)
				_, werr = in.Browser(t.Context())
				x.Error(werr)
			}
			if c.says == "" {
				x.NoError(err)
				x.Positive(asked.Load())

				return
			}
			x.Zero(asked.Load(), "the address it named was asked")
			x.ErrorIs(err, ErrElsewhere)
			x.EqualError(err, ErrElsewhere.Error()+": "+c.says)
			x.NotContains(err.Error(), "sekret")
		})
	}
}

// TestWhatIsPinnedIsPinnedWithWhereItIs: a client and no issuer would leave the
// issuer the server's to say.
func TestWhatIsPinnedIsPinnedWithWhereItIs(t *testing.T) {
	for _, v := range []terminal.Way{{ClientId: "widget-cli"}, {Audience: "urn:widget"}, {Scopes: []string{"openid"}}, {App: "widget"}, {Issuer: "https://sso.example.com", App: "widget"}} {
		_, err := New(Config{Server: "https://widget.example.com", File: "f", Pinned: v})
		require.ErrorContains(t, err, "pinned", "%v", v)
	}
}

// TestASignInBegunSomewhereElseThanWhatIsPinnedIsNotGoneOnWith: a run of an
// earlier build left it.
func TestASignInBegunSomewhereElseThanWhatIsPinnedIsNotGoneOnWith(t *testing.T) {
	x := require.New(t)
	file := filepath.Join(t.TempDir(), "f")
	c := Config{Server: "https://widget.example.com", File: file}
	was, err := New(c)
	x.NoError(err)
	x.NoError(was.writePending(pending{
		Server: c.Server, Way: terminal.Way{Issuer: "https://other.example.com", ClientId: "widget-cli"}, Road: Issuer, Expires: time.Now().Add(time.Minute),
	}))
	_, err = was.Resume()
	x.NoError(err)
	c.Pinned = terminal.Way{Issuer: "https://sso.example.com"}
	is, err := New(c)
	x.NoError(err)
	_, err = is.Resume()
	x.ErrorIs(err, ErrNothingPending)
}

// TestARefusalSaysTheFieldItIsAbout, by the word ahead of a colon, and none
// where that is a sentence.
func TestARefusalSaysTheFieldItIsAbout(t *testing.T) {
	for words, field := range map[string]string{
		"name: you already have a key called that": FieldName,
		"date_expired: a key cannot have ended":    "date_expired",
		"you already have a key called that":       "",
		"methods, all: no":                         "",
		": no":                                     "",
		"name":                                     "",
	} {
		no := refusedIn(http.StatusConflict, words)
		require.Equal(t, field, no.Field, words)
		require.EqualError(t, no, words)
	}
}
