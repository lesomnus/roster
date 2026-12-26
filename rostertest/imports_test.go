package rostertest_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// besideTheServer are the packages that reach nothing of `server/` and have a
// test that does, each with why it may. Neither is imported by an app: both are
// built into the page's sandbox, by `wasm`, and by nothing else.
var besideTheServer = map[string]string{
	"github.com/lesomnus/roster/wasm/sandbox": "it is what a message port cannot carry, written on the tables and the contract alone (`internal/ent`, `rstr`); the servers it stands beside are put together by `wasm`, a `main`, and its tests put them together too",
	"github.com/lesomnus/roster/wasm/schema":  "it is a script of SQL and imports nothing of roster's, and its test holds the script to the tables a process makes",
}

// TestAPackageThatReachesNoServerHasNoTestThatDoes: `go mod tidy` in an app
// reads the tests of every package the app imports and writes the checksum of
// every module those tests import, so one test in `relay` that starts a roster
// is the modules of roster's whole server, fetched and listed by every app that
// imports `relay`. Such a test is in the directory of the package's name under
// `rostertest/`. `rostertest`, `cli`, `embedded` and `cmd` each reach
// `server/`, so that one root is what is asked about, of the graph
// `go list -deps -test` answers.
//
// A package under `server/` reaches it by being there. One under `internal/` no
// app imports, nor a `main`, nor a directory of tests alone.
func TestAPackageThatReachesNoServerHasNoTestThatDoes(t *testing.T) {
	const (
		module = "github.com/lesomnus/roster"
		server = module + "/server/"
	)
	type pkg struct {
		ImportPath string
		Name       string
		GoFiles    []string
		Deps       []string
	}
	x := require.New(t)
	c := exec.CommandContext(t.Context(), "go", "list", "-test", "-json=ImportPath,Name,GoFiles,Deps", module+"/...")
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.Output()
	x.NoError(err, "%s", stderr.String())

	pkgs := map[string]pkg{}
	for d := json.NewDecoder(bytes.NewReader(out)); ; {
		var v pkg
		err := d.Decode(&v)
		if errors.Is(err, io.EOF) {
			break
		}
		x.NoError(err)
		pkgs[v.ImportPath] = v
	}

	// reaches is what of `server/` is in a graph, where a package built again for
	// a test is `path [path.test]`.
	reaches := func(paths []string) []string {
		out := []string{}
		for _, v := range paths {
			v, _, _ = strings.Cut(v, " ")
			if strings.HasPrefix(v, server) {
				out = append(out, v)
			}
		}
		slices.Sort(out)

		return slices.Compact(out)
	}

	asked := []string{}
	for path, v := range pkgs {
		switch {
		case strings.Contains(path, " "), strings.HasSuffix(path, ".test"): // what a test is built of
			continue
		case v.Name == "main", len(v.GoFiles) == 0, strings.Contains(path+"/", "/internal/"):
			continue
		case len(reaches(append(v.Deps, path))) > 0, besideTheServer[path] != "":
			continue
		}
		asked = append(asked, path)
		if got := reaches(pkgs[path+".test"].Deps); len(got) > 0 {
			t.Errorf("%s reaches nothing of %s, and its tests reach %s: a test that starts a roster goes in rostertest%s",
				path, server, strings.Join(got, ", "), strings.TrimPrefix(path, module))
		}
	}
	x.Contains(asked, module+"/relay", "it was not asked about, so this proves nothing")
}
