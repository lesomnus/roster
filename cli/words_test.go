package cli_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestAWordOfTheWireIsWrittenOutOnlyWhereItIsDefined holds the words a caller
// of roster writes on a request to their one definition, in `rstr/wire`, which
// `rstr/wire.go` gives an app its names and their meaning of.
//
// A header's name or a key's prefix written out a second time is a word
// spelled differently in one of the places once one of them moves, and nothing
// fails: the header is not read, the key is taken for a password. Two were
// written out again inside this repository (`ldap.KeyPrefix` and a bearer's
// prefix in `scim`) before the words were in the package an app imports
// (#710). So every Go file outside `rstr/` that is not a test is read, and a
// string literal that is one of the words, whole, is named with the word to
// use instead. Prose that holds one -- a help text, an error's sentence, a
// comment -- is not such a literal.
func TestAWordOfTheWireIsWrittenOutOnlyWhereItIsDefined(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	words := map[string]string{
		"roster-at": "rstr.HeaderAt",
		"roster-as": "rstr.HeaderActing",
		"rk_":       "rstr.PrefixDeployment",
		"rt_":       "rstr.PrefixTenant",
		"rd_":       "rstr.PrefixDelegation",
	}

	skip := ignored(t, root)
	read := 0
	x.NoError(filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if rel == ".git" || rel == "rstr" || info.Name() == "node_modules" || skip[rel] || skip[info.Name()] {
				return filepath.SkipDir
			}

			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}

		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		read++

		ast.Inspect(f, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			v, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if use, ok := words[v]; ok {
				t.Errorf("%s:%d writes %q out; use %s", rel, fset.Position(lit.Pos()).Line, v, use)
			}

			return true
		})

		return nil
	}))

	// A walk that read nothing holds nothing.
	x.Greater(read, 100)
}

// TestRostersFourConsumersDialRosterOnlyWithTenancyDial holds the account
// app, the directory, the Login App and the SCIM endpoint to one dial,
// `tenancy.Dial`, which is the one an app outside this repository is given.
//
// Each held a copy of its own (#710): TLS on the system's roots or plaintext,
// and no keepalive, though the Login App holds a stream open and
// `docs/operating.md` tells a follower of one which keepalive to dial with.
// A fifth copy would be the same drift again, with nothing failing. So the Go
// files of the four that are not tests are read, and a call of gRPC's own
// dial in one is named, with the dial to use instead.
func TestRostersFourConsumersDialRosterOnlyWithTenancyDial(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	read := 0
	for _, pkg := range []string{"account", "ldap", "login", "scim"} {
		x.NoError(filepath.Walk(filepath.Join(root, pkg), func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}

			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}

			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			read++

			// gRPC under whatever name the file imports it as.
			name := ""
			for _, imp := range f.Imports {
				if v, _ := strconv.Unquote(imp.Path.Value); v == "google.golang.org/grpc" {
					name = "grpc"
					if imp.Name != nil {
						name = imp.Name.Name
					}
				}
			}
			if name == "" {
				return nil
			}

			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); !ok || id.Name != name {
					return true
				}
				switch sel.Sel.Name {
				case "NewClient", "Dial", "DialContext":
					t.Errorf("%s:%d dials roster itself with grpc.%s; dial with tenancy.Dial", rel, fset.Position(call.Pos()).Line, sel.Sel.Name)
				}

				return true
			})

			return nil
		}))
	}

	// A walk that read nothing holds nothing.
	x.Greater(read, 20)
}
