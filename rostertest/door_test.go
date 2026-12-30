package rostertest_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdpb"
	"github.com/lesomnus/payday/slug"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/door"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

// `door` against roster itself and the account front door: here and not beside
// it, as `bearer`'s are. Its own tests are what it makes of a request; these
// are that a key made at roster is what it takes, and that what it tells
// somebody to send is what the front door takes.

const wiki = "wiki.example.com"

// aDoor is roster with the door installed as an app of acme's, and the door,
// whose keys are read by `k`.
func aDoor(t *testing.T, k *clock) (*rostertest.External, *rostertest.Account, *door.Door) {
	t.Helper()
	e := rostertest.NewExternal(t, rostertest.App("door"), rostertest.Allow(bearer.Methods...))
	a := e.Account(t)
	d, err := door.New(door.Config{
		Keys:    callers(t, bearer.Config{At: e.Connect(t), Key: e.Key, Tenant: "acme", Now: k.Now}),
		App:     "door",
		Account: a.At,
	})
	require.NoError(t, err)

	return e, a, d
}

// forwarded is the door's answer about a request, as a proxy asks for it.
func forwarded(d *door.Door, host, method, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-Forwarded-Host", host)
	r.Header.Set("X-Forwarded-Method", method)
	if key != "" {
		r.Header.Set("Authorization", "Bearer "+key)
	}
	w := httptest.NewRecorder()
	d.ServeHTTP(w, r)

	return w
}

// toldBy is what a refusal of the door's says to do.
func toldBy(t *testing.T, w *httptest.ResponseRecorder) (begin, poll toldRequest, help string) {
	t.Helper()
	var v struct {
		Help   string
		SignIn struct{ Begin, Poll toldRequest } `json:"sign_in"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &v), w.Body.String())

	return v.SignIn.Begin, v.SignIn.Poll, v.Help
}

type toldRequest struct {
	Method, Url string
	Json        json.RawMessage
}

// send is that request, as it was written, and the names it is answered.
func (r toldRequest) send(t *testing.T, a *rostertest.Account) (int, map[string]any) {
	t.Helper()
	x := require.New(t)
	req, err := http.NewRequestWithContext(t.Context(), r.Method, r.Url, strings.NewReader(string(r.Json)))
	x.NoError(err)
	req.Header.Set("Content-Type", "application/json")
	res, err := a.Http.Do(req)
	x.NoError(err)
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	x.NoError(err)
	out := map[string]any{}
	x.NoError(json.Unmarshal(raw, &out), "%d %s", res.StatusCode, raw)

	return res.StatusCode, out
}

// TestAPersonsKeyPassesTheDoorWhereItsScopeSays: as them, who hold nothing at
// the door, and no longer than an answer is kept once it is ended at roster.
func TestAPersonsKeyPassesTheDoorWhereItsScopeSays(t *testing.T) {
	x := require.New(t)
	k := &clock{at: time.Now()}
	e, _, d := aDoor(t, k)

	as, err := rostertest.Bearer(e.Admin)(t.Context())
	x.NoError(err)
	made, err := rstr.NewApiKeyServiceClient(e.Dial(t)).Issue(as, rstr.ApiKeyIssueRequest_builder{
		Holder: rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build(), App: rstr.HolderRef_builder{Id: e.App.Bytes()}.Build(),
		Alias: "script", DateExpired: timestamppb.New(k.at.Add(time.Hour)), Scope: "*.example.com",
	}.Build())
	x.NoError(err)

	w := forwarded(d, wiki, "POST", made.GetToken())
	x.Equal(http.StatusOK, w.Code, w.Body)
	x.Equal(e.Kim.String(), w.Header().Get("X-Auth-Request-User"))
	x.Equal(e.Kim.String(), w.Header().Get("X-Auth-Request-Email"))
	x.Equal(http.StatusForbidden, forwarded(d, "wiki.example.org", "POST", made.GetToken()).Code)
	x.Equal(http.StatusUnauthorized, forwarded(d, wiki, "GET", e.KeyFor(t, e.Kim)).Code, "one with no end")

	_, err = e.Server.Ungated.ApiKey().Revoke(t.Context(), rstr.ApiKeyRevokeRequest_builder{
		Ref: rstr.ApiKeyRef_builder{Id: made.GetKey().GetId()}.Build(),
	}.Build())
	x.NoError(err)
	k.turn(bearer.Ttl)
	x.Equal(http.StatusUnauthorized, forwarded(d, wiki, "POST", made.GetToken()).Code)
}

// TestAHolderWithNoSignInIsHandedAKeyForTheDoor: a job, which can approve
// nothing at the front door, by the command `docs/relying-party.md` gives, run as
// it is written there. The key passes as the job where its scope says, and the
// scope is what the command was told.
func TestAHolderWithNoSignInIsHandedAKeyForTheDoor(t *testing.T) {
	x := require.New(t)
	e, _, d := aDoor(t, &clock{at: time.Now()})
	job := e.Person(t, e.Acme, "nightly")

	page, err := os.ReadFile("../docs/relying-party.md")
	x.NoError(err)
	var commands []string
	for line := range strings.Lines(strings.ReplaceAll(string(page), "\\\n", " ")) {
		if strings.HasPrefix(line, "roster ") && strings.Contains(line, " key add ") && strings.Contains(line, " --app door ") {
			commands = append(commands, strings.TrimSpace(line))
		}
	}
	x.Len(commands, 1, "the commands that hand somebody a key for the door")

	key := atTheBox(t, e, commands[0])
	w := forwarded(d, wiki, "GET", key)
	x.Equal(http.StatusOK, w.Code, w.Body)
	x.Equal(job.String(), w.Header().Get("X-Auth-Request-User"))
	x.Equal(http.StatusForbidden, forwarded(d, wiki, "POST", key).Code)
	x.Equal(http.StatusForbidden, forwarded(d, "other.example.com", "GET", key).Code)

	as, err := e.As(t.Context())
	x.NoError(err)
	said, err := pdpb.NewTokenServiceClient(e.Dial(t)).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: key}.Build())
	x.NoError(err)
	x.Equal(wiki+" read-only", said.GetScope())
	x.NotNil(said.GetDateExpired())
}

// atTheBox runs a command of `roster`'s as a page writes it, over the
// deployment's own configuration, and answers what it prints on standard output.
func atTheBox(t *testing.T, e *rostertest.External, line string) string {
	t.Helper()
	x := require.New(t)
	var args []string
	for i, v := range strings.Split(line, "'") {
		if i%2 == 1 {
			args = append(args, v) // quoted, and a word of its own
		} else {
			args = append(args, strings.Fields(v)...)
		}
	}

	r, w, err := os.Pipe()
	x.NoError(err)
	was := os.Stdout
	os.Stdout = w
	c := e.Config
	err = cli.Cmd(&c).Run(t.Context(), args[1:])
	os.Stdout = was
	x.NoError(w.Close())
	x.NoError(err, line)
	out, err := io.ReadAll(r)
	x.NoError(err)

	return strings.TrimSpace(string(out))
}

// TestWhatTheDoorSaysToDoGetsAKeyItTakes: each request sent as the refusal
// writes it, a person who holds nothing at the door saying yes at the front
// door, and the key the poll answers passes at that host, for reading, until they
// sign out everywhere: it is them signed in, as a browser there is.
func TestWhatTheDoorSaysToDoGetsAKeyItTakes(t *testing.T) {
	x := require.New(t)
	k := &clock{at: time.Now()}
	e, a, d := aDoor(t, k)

	w := forwarded(d, wiki, "GET", "")
	x.Equal(http.StatusUnauthorized, w.Code)
	begin, poll, _ := toldBy(t, w)
	status, begun := begin.send(t, a)
	x.Equal(http.StatusOK, status, begun)
	x.NotEmpty(begun["verification_uri_complete"])
	x.NotEmpty(begun["interval"])

	poll.Json = json.RawMessage(strings.Replace(string(poll.Json),
		"<device_code, from what begin answered>", begun["device_code"].(string), 1))
	_, said := poll.send(t, a)
	x.Equal("authorization_pending", said["error"])
	_, said = poll.send(t, a)
	x.Equal("slow_down", said["error"], "sooner than the interval, and not over")

	a.Approve(t, begun["user_code"].(string), e.Kim)
	status, said = poll.send(t, a)
	x.Equal(http.StatusOK, status, said)
	key := said["token"].(string)

	w = forwarded(d, wiki, "GET", key)
	x.Equal(http.StatusOK, w.Code, w.Body)
	x.Equal(e.Kim.String(), w.Header().Get("X-Auth-Request-User"))
	x.Equal(http.StatusForbidden, forwarded(d, wiki, "POST", key).Code)
	x.Equal(http.StatusForbidden, forwarded(d, "other.example.com", "GET", key).Code)

	e.SignOutEverywhere(t, e.Kim)
	k.turn(bearer.Ttl)
	x.Equal(http.StatusUnauthorized, forwarded(d, wiki, "GET", key).Code)
}

// TestTheDoorNamesAKeyAsRosterSpellsOne: whatever the host is, since a name
// roster refuses is refused after the person has said yes.
func TestTheDoorNamesAKeyAsRosterSpellsOne(t *testing.T) {
	_, _, d := aDoor(t, &clock{at: time.Now()})
	for _, host := range []string{
		wiki, "localhost", "127.0.0.1", "3d.example.com", "xn--9d0b.example.com", "-a-.example.com", "--",
		strings.Repeat("a", 63) + ".example.com", strings.Repeat("a", 55) + ".b.example.com", strings.Repeat("a.", 100) + "com",
	} {
		begin, _, _ := toldBy(t, forwarded(d, host, "GET", ""))
		var v struct{ Name string }
		require.NoError(t, json.Unmarshal(begin.Json, &v))
		require.NoError(t, slug.Validate(v.Name), "%s: %s", host, v.Name)
	}
}

// TestTheLongestHostTheDoorAnswersAboutFitsAKeysScope: what it proposes there
// is taken by the front door, and one byte more is a host no key can be for,
// which is said before anybody is sent there to be refused.
func TestTheLongestHostTheDoorAnswersAboutFitsAKeysScope(t *testing.T) {
	x := require.New(t)
	_, a, d := aDoor(t, &clock{at: time.Now()})
	label := strings.Repeat("a", 63)
	host := strings.Join([]string{label, label, label, label[:54]}, ".")
	x.Equal(rstr.MaxKeyScope, len(host+" read-only"))

	begin, _, _ := toldBy(t, forwarded(d, host, "GET", ""))
	status, begun := begin.send(t, a)
	x.Equal(http.StatusOK, status, begun)
	x.NotEmpty(begun["device_code"])

	w := forwarded(d, host+"a", "GET", "")
	x.Equal(http.StatusInternalServerError, w.Code)
	x.Contains(w.Body.String(), "a host no key can be for")
}

// TestTheDoorSaysWhichAnswersOfAPollAreNotOver: `account/device.go` is read for
// every word a poll answers, so that one added there is placed here, and in the
// refusal's words where it is no end.
func TestTheDoorSaysWhichAnswersOfAPollAreNotOver(t *testing.T) {
	x := require.New(t)
	f, err := parser.ParseFile(token.NewFileSet(), "../account/device.go", nil, 0)
	x.NoError(err)
	var words []string
	for _, v := range f.Decls {
		if fn, ok := v.(*ast.FuncDecl); ok && fn.Name.Name == "polled" {
			ast.Inspect(fn, func(n ast.Node) bool {
				if r, ok := n.(*ast.ReturnStmt); ok && len(r.Results) == 3 {
					if l, ok := r.Results[1].(*ast.BasicLit); ok && l.Value != `""` {
						w, err := strconv.Unquote(l.Value)
						x.NoError(err)
						words = append(words, w)
					}
				}
				return true
			})
		}
	}
	goOn, over := []string{"authorization_pending", "slow_down"}, []string{"expired_token", "access_denied", "refused"}
	x.ElementsMatch(append(over, goOn...), words)

	_, _, d := aDoor(t, &clock{at: time.Now()})
	_, _, help := toldBy(t, forwarded(d, wiki, "GET", ""))
	x.Contains(help, "`authorization_pending` is keep asking, `slow_down` is keep asking five seconds slower, and anything else is over")
	for _, w := range over {
		x.NotContains(help, w)
	}
}
