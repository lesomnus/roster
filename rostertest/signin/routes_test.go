package signin_test

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/signin"
	"github.com/lesomnus/roster/terminal"
)

// calling keeps which routes were called.
type calling struct {
	http.RoundTripper

	mu     sync.Mutex
	called map[string]bool
}

func (c *calling) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	c.called[r.Method+" "+r.URL.Path] = true
	c.mu.Unlock()

	return c.RoundTripper.RoundTrip(r)
}

// TestEveryRouteTheTerminalCallsIsInAContract: whatever `signin` asks of the
// app's server and of the account app is a route the manual names, in a section
// another test holds to the code: `docs/usage/ways-in.md` by
// `account/routescontract_test.go` and `account/devicecontract_test.go`,
// `docs/login.md` by `login/contract_test.go`, `docs/usage/command-line.md` by
// `terminal/waycontract_test.go`. The issuer's road is
// `login/terminal_test.go`'s to ask the same of.
func TestEveryRouteTheTerminalCallsIsInAContract(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	c := &calling{RoundTripper: p.a.Http.Transport, called: map[string]bool{}}
	p.a.Http = &http.Client{Transport: c}
	p.tenant(rstr.TenantConfig_builder{SecondFactor: true}.Build())
	password := p.kim()

	// An app set up, a password with its code, a sign-out, and a browser's way.
	_, in := p.open(signin.Asking{})
	step, err := in.Password(t.Context(), "kim", password)
	x.NoError(err)
	x.Equal(signin.SetUp, step.Next)
	_, err = in.Prove(t.Context(), step.Factors[0].Kind, step.Factors[0].Name, codeOf(seedOf(t, step.SetUp.Secret)))
	x.NoError(err)
	_, err = p.client().Logout(t.Context())
	x.NoError(err)
	_, in = p.open(signin.Asking{})
	_, err = in.Browser(t.Context())
	x.NoError(err)
	x.ErrorIs(in.Wait(t.Context(), time.Now().Add(100*time.Millisecond)), signin.ErrPending)

	promised := map[string]bool{}
	for file, route := range map[string]string{
		"usage/ways-in.md":      "(?m)^(?:##### )?`((?:GET|POST) /[\\w/]+)`(?:$|, a JSON body of$)",
		"login.md":              "(?m)^\\| `((?:GET|POST|DELETE) /[\\w/]+)` \\|",
		"usage/command-line.md": "(?m)^### `((?:GET) /[\\w./-]+)`$",
	} {
		b, err := os.ReadFile(filepath.Join("..", "..", "docs", filepath.FromSlash(file)))
		x.NoError(err)
		found := regexp.MustCompile(route).FindAllStringSubmatch(string(b), -1)
		x.NotEmpty(found, file)
		for _, m := range found {
			promised[m[1]] = true
		}
	}
	// Named in a sentence beside the table of its answers.
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "usage", "ways-in.md"))
	x.NoError(err)
	x.Regexp("a poll is `POST\\s+/device/poll`", string(b))
	promised["POST /device/poll"] = true

	want := []string{
		"DELETE /session", "GET " + terminal.WayPath, "GET /providers", "GET /session",
		"POST /device/approve", "POST /device/begin", "POST /device/end", "POST /device/poll",
		"POST /session", "POST /session/continue", "POST /session/enrol",
	}
	got := []string{}
	for v := range c.called {
		got = append(got, v)
		x.True(promised[v], "%s is called and no contract has it", v)
	}
	slices.Sort(want)
	slices.Sort(got)
	x.Equal(want, got, "a route this test drives no way to, or one that is new")
}
