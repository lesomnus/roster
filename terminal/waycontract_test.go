package terminal_test

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/terminal"
)

// TestWhereATerminalSignsInIsWhatTheManualSays is
// `account.TestTheFrontDoorsRoutesAreWhatTheManualSays` for the one route an
// app's server answers: its fields and its refusals, in both directions, since
// a command line and a server of two releases read it.
func TestWhereATerminalSignsInIsWhatTheManualSays(t *testing.T) {
	x := require.New(t)
	doc, err := os.ReadFile(filepath.Join("..", "docs", "usage", "command-line.md"))
	x.NoError(err)
	_, section, ok := strings.Cut(string(doc), "\n### `GET "+terminal.WayPath+"`\n")
	x.True(ok, "docs/usage/command-line.md has no section of it")
	section, _, _ = strings.Cut(section, "\n#")

	fields, documented := []string{}, []string{}
	for v, i := reflect.TypeFor[terminal.Way](), 0; i < v.NumField(); i++ {
		name, omit, _ := strings.Cut(v.Field(i).Tag.Get("json"), ",")
		x.Equal("omitempty", omit, "%s: the manual says a field left out is absent", name)
		fields = append(fields, name)
	}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\| [^|]+\\|$").FindAllStringSubmatch(section, -1) {
		documented = append(documented, m[1])
	}
	x.Equal(fields, documented, "the fields the manual names are not the document's")

	src, err := os.ReadFile("way.go")
	x.NoError(err)
	_, body, ok := strings.Cut(string(src), "\nfunc WayOf(")
	x.True(ok)
	body, _, _ = strings.Cut(body, "\n}\n")
	statuses := map[string]int{"StatusMethodNotAllowed": 405, "StatusInternalServerError": 500, "StatusNotFound": 404}
	answered, refusals := map[string]bool{}, map[string]bool{}
	said := regexp.MustCompile(`http\.Error\(res, "([^"]+)", http\.(Status\w+)\)`).FindAllStringSubmatch(body, -1)
	x.Len(said, strings.Count(body, "http.Error("), "a refusal written in a way this test does not read")
	for _, m := range said {
		code, ok := statuses[m[2]]
		x.True(ok, "a refusal answered %s, which this test does not know the number of", m[2])
		answered[strconv.Itoa(code)+" "+m[1]] = true
	}
	for _, m := range regexp.MustCompile("(?m)^\\| `(\\d+)` \\| `([^`]+)` \\| [^|]+\\|$").FindAllStringSubmatch(section, -1) {
		refusals[m[1]+" "+m[2]] = true
	}
	x.Equal(answered, refusals, "the refusals the manual names are not the route's")
}
