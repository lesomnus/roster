package account_test

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authsession"
)

// TestTheFrontDoorsRoutesAreWhatTheManualSays is
// `TestTheTerminalsBeginningIsWhatTheManualSays` for the routes a client reads
// beside it: what `/providers`, `/device/pending`, `/device/approve` and
// `/device/end` take and answer is written against by a page and by a command
// line of another repository's. A field or a refusal on one side alone fails.
//
// It reads the source for that test's reason, and each route is driven in the
// tests of its own.
func TestTheFrontDoorsRoutesAreWhatTheManualSays(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "docs", "usage", "ways-in.md"))
	require.NoError(t, err)
	src := ""
	for _, f := range []string{"account.go", "device.go"} {
		b, err := os.ReadFile(f)
		require.NoError(t, err)
		src += string(b)
	}

	for _, r := range []struct {
		route string
		funcs []string

		// fields are the names in the answer, or in the body where the route
		// takes one, as the source writes them: of `/providers` the answer's
		// own, and not those of the provider declared above it.
		fields *regexp.Regexp
	}{
		{"GET /providers", []string{"func (a *App) providers("}, regexp.MustCompile("(?m)^\t\t(?:\\w+ .*|\\} )`json:\"(\\w+)\"`$")},
		{"GET /device/pending", []string{"func (a *App) devicePending(", "func (a *App) offered("}, regexp.MustCompile(`(?m)(?:^\t\t"(\w+)": |out\["(\w+)"\] =)`)},
		{"POST /device/approve", []string{"func (a *App) deviceApprove(", "func (a *App) offered(", "func (a *App) deviceDelegate("}, regexp.MustCompile("(?m)^\t\t\\w+ .*`json:\"(\\w+)\"`$")},
		{"POST /device/end", []string{"func (a *App) deviceEnd("}, nil},
	} {
		t.Run(r.route, func(t *testing.T) {
			x := require.New(t)
			x.Contains(src, `m.HandleFunc("`+r.route+`"`, "nothing is mounted there")

			body := ""
			for _, f := range r.funcs {
				v := funcOf(src, f)
				x.NotEmpty(v, "no %s", f)
				body += v + "\n"
			}

			_, section, ok := strings.Cut(string(doc), "\n##### `"+r.route+"`\n")
			x.True(ok, "docs/usage/ways-in.md has no section of it")
			if i := regexp.MustCompile(`\n#{1,5} `).FindStringIndex(section); i != nil {
				section = section[:i[0]]
			}
			fields, refusals := map[string]bool{}, map[string]bool{}
			for _, m := range regexp.MustCompile("(?m)^\\| `(\\w+)` \\| [^|]+\\|$").FindAllStringSubmatch(section, -1) {
				fields[m[1]] = true
			}
			for _, m := range regexp.MustCompile("(?m)^\\| `(\\d+)` \\| `([^`]+)` \\| [^|]+\\|$").FindAllStringSubmatch(section, -1) {
				refusals[m[1]+" "+m[2]] = true
			}

			read := map[string]bool{}
			if r.fields != nil {
				for _, m := range r.fields.FindAllStringSubmatch(body[max(0, strings.Index(body, "out := struct {")):], -1) {
					read[m[1]+strings.Join(m[2:], "")] = true
				}
				x.NotEmpty(read, "this test no longer finds a field in the source")
			}
			x.Equal(read, fields, "the fields the manual names are not the route's")

			statuses := map[string]int{
				"StatusBadRequest": 400, "StatusUnauthorized": 401, "StatusForbidden": 403, "StatusNotFound": 404,
				"StatusConflict": 409, "StatusTooManyRequests": 429, "StatusInternalServerError": 500,
				"StatusNotImplemented": 501, "StatusBadGateway": 502, "StatusServiceUnavailable": 503,
			}
			answered := map[string]bool{}
			said := regexp.MustCompile(`(?:http\.Error\(w|a\.refused\(w, v), (?:(?:fmt\.Sprintf\()?"([^"]+)"(?:, name\))?|status\.Convert\(err\)\.Message\(\)), http\.(Status\w+)\)`)
			for _, m := range said.FindAllStringSubmatch(body, -1) {
				code, ok := statuses[m[2]]
				x.True(ok, "a refusal answered %s, which this test does not know the number of", m[2])
				words := strings.ReplaceAll(m[1], "%s", "…")
				if words == "" {
					words = "…" // roster's own
				}
				// A sentence that goes on to name roster is cut short in the manual:
				// `cli/docs_test.go` reads what follows the word as a command.
				if before, _, ok := strings.Cut(words, "roster "); ok {
					words = before + "…"
				}
				answered[strconv.Itoa(code)+" "+words] = true
			}
			x.Len(said.FindAllString(body, -1), strings.Count(body, "http.Error(")+strings.Count(body, "a.refused("), "a refusal written in a way this test does not read")
			// A route [limited] counts is answered the limiter's too, with
			// `Retry-After`, before it is reached (`frontdoor.Limiter`).
			_, counted, ok := strings.Cut(src, "\nvar limited = []string{\n")
			x.True(ok, "this test no longer finds what is counted")
			counted, _, _ = strings.Cut(counted, "\n}\n")
			if strings.Contains(counted, `"`+r.route+`",`) {
				answered["429 too many tries were made from here; try again in …"] = true
				x.Regexp("(?m)^\\| `429` \\| [^|]+\\| [^|]*`Retry-After`[^|]*\\|$", section, "the manual does not say when to try again")
			}
			x.Equal(answered, refusals, "the refusals the manual names are not the route's")
			// The word a client knows a name that is taken by (`signin.FieldName`).
			// The page is answered it in the test of the route, and the terminal.
			names := []string{}
			for v := range answered {
				if _, words, _ := strings.Cut(v, " "); strings.HasPrefix(words, "name: ") {
					names = append(names, v)
				}
			}
			if r.route == "POST /device/approve" {
				x.Equal([]string{"409 name: you already have a key called that"}, names)
			} else {
				x.Empty(names)
			}
		})
	}
}

// TestWhoIsSignedInIsWhatTheManualSays is the same for `GET /session`, whose
// answer is payday's type and whose words are `frontdoor`'s.
func TestWhoIsSignedInIsWhatTheManualSays(t *testing.T) {
	x := require.New(t)
	doc, err := os.ReadFile(filepath.Join("..", "docs", "usage", "ways-in.md"))
	x.NoError(err)
	_, section, ok := strings.Cut(string(doc), "\n##### `GET /session`\n")
	x.True(ok, "docs/usage/ways-in.md has no section of it")
	section, _, _ = strings.Cut(section, "\n#")

	app, err := os.ReadFile("account.go")
	x.NoError(err)
	x.Contains(string(app), `m.Handle("GET /session", a.door.Which())`, "it is not answered there")
	door, err := os.ReadFile(filepath.Join("..", "frontdoor", "frontdoor.go"))
	x.NoError(err)
	body := funcOf(string(door), "func (d *Door) Which(")
	x.NotEmpty(body)
	x.Contains(body, "authsession.Which{")

	fields, documented := []string{}, []string{}
	for v, i := reflect.TypeFor[authsession.Which](), 0; i < v.NumField(); i++ {
		fields = append(fields, v.Field(i).Tag.Get("json"))
	}
	for _, m := range regexp.MustCompile("(?m)^\\| `(\\w*[a-zA-Z]\\w*)` \\| [^|]+\\|$").FindAllStringSubmatch(section, -1) {
		documented = append(documented, m[1])
	}
	x.Equal(fields, documented, "the fields the manual names are not the route's")
	x.Equal(1, strings.Count(body, "http.Error("), "a refusal the manual may not have")
	x.Contains(body, `http.Error(w, "nobody is signed in", http.StatusUnauthorized)`)
	x.Contains(section, "| `401` | `nobody is signed in` |")
}

// TestHowConnectingAProviderWentIsWhatTheManualSays is the same for the word a
// link's round trip ends with, `/?link=…`: the page reads it from its own
// address, so a word the callback writes and the manual does not have is a way
// it went that nobody was told of, and one the page has no sentence for.
func TestHowConnectingAProviderWentIsWhatTheManualSays(t *testing.T) {
	x := require.New(t)
	doc, err := os.ReadFile(filepath.Join("..", "docs", "usage", "ways-in.md"))
	x.NoError(err)
	_, table, ok := strings.Cut(string(doc), "\n| `link` | what happened |\n| --- | --- |\n")
	x.True(ok, "docs/usage/ways-in.md has no table of them")
	table, _, _ = strings.Cut(table, "\n\n")

	app, err := os.ReadFile("account.go")
	x.NoError(err)
	body := funcOf(string(app), "func (a *App) callback(")
	x.NotEmpty(body)
	x.Contains(body, `http.Redirect(w, r, "/?link="+why+"&at="+url.QueryEscape(who.Provider), http.StatusFound)`,
		"it does not end where the manual says")

	written, documented := map[string]bool{}, map[string]bool{}
	for _, m := range regexp.MustCompile(`\bwhy :?= "(\w+)"`).FindAllStringSubmatch(body, -1) {
		written[m[1]] = true
	}
	for _, m := range regexp.MustCompile("(?m)^\\| `(\\w+)` \\| [^|]+\\|$").FindAllStringSubmatch(table, -1) {
		documented[m[1]] = true
	}
	x.NotEmpty(written, "this test no longer finds a word in the source")
	x.Equal(written, documented, "the ways the manual names are not the callback's")
}
