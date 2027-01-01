package cli_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/cfg"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	entmigrate "github.com/lesomnus/roster/internal/ent/migrate"
)

// The documentation is checked rather than re-read.
//
// Four things a page can name that this repository can answer for itself: a file,
// a command, a test, and an environment variable. Every one of them rots the same
// way -- the tree moves and the sentence does not -- and none of them is caught by
// a compiler, a reviewer or a reader who already knows what was meant.
//
// What made it a test rather than an afternoon: an audit on 2026-09-12 found
// `ts/plan.md` cited eleven times from code and twice from a doc, as the authority
// for four *invariants* and five lettered sections, months after the file was
// retired; `ts/src` cited six times after it became `ts/console` and `ts/lib`;
// four citations of `cl/…`, which is a mangled `cmd/…`; and two commands written
// `roster groupmembership add`, which fail as typed. Not one of those was visible
// to anything.
//
// # What it deliberately does not check
//
// **`docs/roadmap.md`**, which is a record of the tree as each piece of work
// landed: it names files and services that have since gone, each because a later
// row says what replaced them. Checking it would ask history to be current, and
// the file says so in its own second paragraph.
//
// **Configuration keys** written `login.page.dir`, because a proto field path
// (`holder.tenant`) and a key in somebody else's configuration (`urls.login`) are
// spelled exactly the same way, and a check that cannot tell them apart teaches
// people to work around it. `ROSTER_…` is checked instead: it is unambiguous, and
// it is the form an operator copies.
//
// **RPC names**, for the same reason: `Holder.Invalidate` is the doc's shorthand
// for a generated method, a Go method on a layer, and a field on a request
// message, and the three are not distinguishable from the page.

// elsewhere is the paths a comment or a page may name that are not in this tree,
// each with the reason it is not a mistake.
var elsewhere = map[string]string{
	"docs/guide/server.md":        "payday's guide, cited as payday's",
	"docs/guide/signing-in.md":    "payday's guide",
	"docs/guide/files.md":         "payday's guide, cited as payday's",
	"docs/migrating.md":           "payday's migration notes, cited as payday's",
	"ts/src/session.tsx":          "the page payday's `pd new` writes into an app, cited as payday's",
	"consent/strategy_default.go": "Hydra's source, cited with its version",
	"auth/requests/":              "Hydra's admin API path, not a file",
	"ts/plan.md":                  "retired, and named in docs/roadmap.md as retired",
	"PLAN.md":                     "retired; `git log -p -- PLAN.md` is where it is",
	".vite/deps/":                 "vite's own cache directory, at run time",
	"esm/vs/":                     "monaco's layout inside its package",
	"esm/vs/esm/vs/":              "the same, wrong on purpose in a comment about it",
	"./esm/vs/*.js":               "the same",
	"public/":                     "vite's convention, named in a comment about it",
	"ts/public/":                  "`npm run wasm` writes it, so a checkout has no such directory; named in the comment about why it is not counted",
	"assets/":                     "vite's output beside a page's index, under ts/dist/, which a checkout has no copy of; named by the comments about what a browser may keep of it",
	"lib/route.ts":                "relative to ts/console, where the comment is",
	"clients/*.json":              "relative to deploy/, and a glob",
	"migrations/":                 "named to say there is not one",

	// Bare names, which the rule below checks against every file a checkout
	// carries.
	"config.json":   "named to say there is not one; the page is served by the listener it calls",
	"x.json":        "a stand-in for a client's own name, in a comment about how they are named",
	"customers.tsx": "renamed; named in the comment that explains this rule, as the example of one that was",
	"wasm_exec.js":  "Go's own, from GOROOT; `npm run wasm` copies it in and a committed copy would pin the wrong compiler",
	"image.proto":   "payday's, where `payday.EditableImage` and `payday.ImageCrop` are declared",
}

// TestTheDocumentationNamesFilesThatExist reads every backticked path in the
// documentation and in the comments of the code, and opens it.
func TestTheDocumentationNamesFilesThatExist(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	known := []string{
		".go", ".md", ".proto", ".yaml", ".yml", ".json", ".sh", ".ts", ".tsx",
		".js", ".sql", ".html", ".txt", ".mod", ".lock", ".css",
	}
	// looksLikeAFileName is the weaker half of this gate: a token with no `/` at
	// all. `escalate.go`, `holder.proto`, `flow.sh` -- naming the file and leaving
	// the directory to the reader is how this repository has always written them.
	//
	// Those cannot be resolved the way a path is, and trying was measured: drop the
	// `/` requirement below and ~140 correct references go red, because a bare name
	// resolves against neither the root nor the file that says it.
	//
	// So the rule is the one thing still true of a name somebody can follow: **some
	// file in the tree is called that**. `escalate.go` passes. `customers.tsx`,
	// which was a screen until it was renamed, does not -- and that is the whole
	// class this was missing. Four such names had been sitting in comments, pointing
	// at files that stopped existing two renames ago, with nothing to say so.
	looksLikeAFileName := func(s string) bool {
		if strings.Contains(s, "/") || strings.ContainsAny(s, " *…()\"'") {
			return false
		}

		// `.proto`, `.d.ts`: an extension being discussed, not a file.
		if strings.HasPrefix(s, ".") {
			return false
		}

		for _, ext := range known {
			if strings.HasSuffix(s, ext) {
				return true
			}
		}

		return false
	}

	looksLikeAPath := func(s string) bool {
		if !strings.Contains(s, "/") || strings.ContainsAny(s, " *…()\"'") {
			return false
		}
		if strings.Contains(s, "://") || strings.Contains(s, "${") ||
			strings.HasPrefix(s, "/") || strings.HasPrefix(s, "@") {
			return false
		}

		// A path that is **produced** is not a pointer into the tree, and
		// checking one makes this gate answer differently depending on whether
		// somebody has built: `ts/lib/devtools.tsx` names `ts/dist/console/`,
		// which is here after `npm run build` and not in a fresh checkout. It was
		// green on a desk and red in CI, which is the worst thing a gate can be.
		for _, made := range []string{"dist/", "node_modules/", ".vite/", "target/"} {
			if strings.HasPrefix(s, made) || strings.Contains(s, "/"+made) {
				return false
			}
		}
		if strings.HasSuffix(s, "/") {
			return true
		}
		for _, ext := range known {
			if strings.HasSuffix(s, ext) {
				return true
			}
		}

		return false
	}

	named := basenames(t, root)

	for _, f := range sources(t, root) {
		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		page := strings.HasSuffix(f, ".md")
		for i, line := range strings.Split(string(src), "\n") {
			// In a page every line counts; in source only a comment does. A
			// backtick is a raw string in Go and a template literal in
			// TypeScript, and `${base}/` is neither a path nor a mistake.
			if !page && !comment(line) {
				continue
			}

			for _, tok := range regexp.MustCompile("`([^`\n]+)`").FindAllStringSubmatch(line, -1) {
				p := strings.TrimRight(strings.SplitN(tok[1], "#", 2)[0], ",.;:")
				if _, ok := elsewhere[p]; ok {
					continue
				}

				switch {
				case looksLikeAPath(p):
					// Relative to the tree, or to whatever names it -- a comment in
					// `ts/console` may say `lib/route.ts` and mean its neighbour.
					_, here := os.Stat(filepath.Join(root, p))
					_, beside := os.Stat(filepath.Join(root, filepath.Dir(f), p))
					x.True(here == nil || beside == nil,
						"%s:%d names %s, and there is no such file; if it is somebody else's, say so in `elsewhere`", f, i+1, p)

				case looksLikeAFileName(p):
					x.True(named[p],
						"%s:%d names %s, and no file in the tree is called that; if it was renamed, say the name it has now, and if it is produced or somebody else's, say so in `elsewhere`", f, i+1, p)
				}
			}
		}
	}
}

// TestTheDocumentationNamesCommandsThatExist walks the command tree this binary
// actually builds and holds every documented invocation against it.
//
// Backticks and fenced blocks only. Prose says *roster answers* and *roster runs
// twice*, which are sentences rather than commands, and a check that read those
// would be a check somebody turns off.
func TestTheDocumentationNamesCommandsThatExist(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	have := map[string]bool{}
	var walk func(path []string, c *xli.Command)
	walk = func(path []string, c *xli.Command) {
		if len(path) > 0 {
			have[strings.Join(path, " ")] = true
		}
		for _, sub := range c.Commands {
			walk(append(append([]string{}, path...), sub.Name), sub)
		}
	}
	walk(nil, cli.Cmd(&cmd.Config{}))
	x.Greater(len(have), 100, "the command tree did not build")

	word := regexp.MustCompile(`^[a-z][\w-]*$`)
	// Past the root's own flags, which come before the command: `roster --as
	// admin holder get` names `holder get`, and a line that said who is at the
	// shell is checked as one that did not.
	named := regexp.MustCompile(`(?:^|[^-\w])roster\s+(?:(?:--as|--config)\s+\S+\s+|--HAL\s+)*([a-z][\w-]*(?:\s+[a-z][\w-]*)*)`)

	for _, f := range docs(t, root) {
		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		// Only a shell fence holds commands. A `mermaid` note says *roster stores
		// it and never reads it*, which is a sentence, and an unlabelled fence is
		// usually sample output.
		shell := map[string]bool{"sh": true, "bash": true, "shell": true, "console": true}
		fenced := false
		for i, line := range strings.Split(string(src), "\n") {
			if tag, ok := strings.CutPrefix(strings.TrimSpace(line), "```"); ok {
				fenced = !fenced && shell[strings.TrimSpace(tag)]

				continue
			}

			var inside []string
			if fenced {
				inside = []string{line}
			} else {
				for _, m := range regexp.MustCompile("`([^`\n]+)`").FindAllStringSubmatch(line, -1) {
					inside = append(inside, m[1])
				}
			}

			for _, s := range inside {
				for _, m := range named.FindAllStringSubmatch(s, -1) {
					var path []string
					for _, w := range strings.Fields(m[1]) {
						if !word.MatchString(w) {
							break
						}
						path = append(path, w)
					}

					// Every lowercase word has to be part of the command,
					// which is stricter than *the longest prefix resolves* on
					// purpose: that version accepts `roster holder frobnicate`,
					// since `holder` is a command and the rest reads as an
					// argument. An argument in this documentation is `@tenant`,
					// a flag, JSON or `<PLACEHOLDER>`, and every one of those
					// ends the run before this sees it.
					x.True(have[strings.Join(path, " ")],
						"%s:%d says `roster %s`, and no such command exists", f, i+1, m[1])
				}
			}
		}
	}
}

// TestTheDocumentationNamesTestsThatExist keeps a page from claiming a promise is
// pinned by a test that has been renamed out from under it.
//
// `docs/baseline.md` and `docs/login.md` both hold their own version of this over
// the tests they name; this one is the same check over every other page, so a
// name in a paragraph is worth as much as a name in a table.
func TestTheDocumentationNamesTestsThatExist(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	have := map[string]bool{}
	x.NoError(filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, "_test.go") {
			return err
		}
		if strings.Contains(p, "node_modules") {
			return nil
		}

		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range regexp.MustCompile(`(?m)^func (Test\w+)`).FindAllStringSubmatch(string(src), -1) {
			have[m[1]] = true
		}

		return nil
	}))

	// Somebody else's, cited as theirs.
	have["TestOverlappingWritersDoNotFail"] = true // payday's pdtest, cited with its sha

	for _, f := range docs(t, root) {
		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		for i, line := range strings.Split(string(src), "\n") {
			for _, m := range regexp.MustCompile("`(Test\\w+)`").FindAllStringSubmatch(line, -1) {
				x.True(have[m[1]], "%s:%d names %s, and no such test exists", f, i+1, m[1])
			}
		}
	}
}

// TestTheDocumentationNamesVariablesThatAreRead holds every `ROSTER_…` in the
// documentation against what the loader reads.
//
// The two prefixes are the ones the consumers read for themselves rather than
// through the loader (`cli.Cmd`'s `cfg.Reads`), so they are names with an alias
// after them and are documented as such.
func TestTheDocumentationNamesVariablesThatAreRead(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	have := map[string]bool{}
	for _, n := range cfg.New(cmd.Name, &cmd.Config{}).EnvNames() {
		have[n] = true
	}
	x.Greater(len(have), 50, "the loader named nothing")

	perAlias := []string{"ROSTER_ACCOUNT_TENANT_KEY_", "ROSTER_LDAP_TENANT_KEY_"}

	// And what something in this tree reads for itself. `ROSTER_ROOT_PASSWORD` is
	// the image's entrypoint, not a field, and a deployment copies it out of the
	// documentation exactly as it copies a field -- so it is documented, and what
	// makes it not a typo is that a file reads it.
	read := map[string]bool{}
	for _, f := range sources(t, root) {
		if strings.HasSuffix(f, ".md") {
			continue
		}

		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		for _, g := range regexp.MustCompile(`(?:^|[^A-Z0-9_])(ROSTER_[A-Z0-9_]+)`).FindAllStringSubmatch(string(src), -1) {
			read[g[1]] = true
		}
	}

	for _, f := range docs(t, root) {
		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		for i, line := range strings.Split(string(src), "\n") {
			for _, g := range regexp.MustCompile(`(?:^|[^A-Z0-9_])(ROSTER_[A-Z0-9_]+)`).FindAllStringSubmatch(line, -1) {
				m := g[1]
				if have[m] {
					continue
				}

				per := read[m]
				for _, p := range perAlias {
					if strings.HasPrefix(m+"_", p) || strings.HasPrefix(m, p) {
						per = true
					}
				}
				x.True(per, "%s:%d names %s, and no field answers to it and nothing reads it", f, i+1, m)
			}
		}
	}
}

// TestTheDocumentationLinksResolve opens every relative markdown link.
func TestTheDocumentationLinksResolve(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	for _, f := range docs(t, root) {
		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		for i, line := range strings.Split(string(src), "\n") {
			for _, m := range regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`).FindAllStringSubmatch(line, -1) {
				to := strings.SplitN(m[1], "#", 2)[0]
				if to == "" || strings.HasPrefix(to, "http") || strings.HasPrefix(to, "mailto") {
					continue
				}

				_, err := os.Stat(filepath.Join(root, filepath.Dir(f), to))
				x.NoError(err, "%s:%d links to %s, and there is nothing there", f, i+1, to)
			}
		}
	}
}

// TestTheDocumentationMapNamesEveryPage holds `docs/README.md` to the files: every
// page under `docs/`, at any depth, is linked from it.
//
// The links resolving is the other direction, and says nothing of a page nobody
// linked. Three were on no part of the map (#934), two of them something an
// operator has to run before a feature shows anything.
func TestTheDocumentationMapNamesEveryPage(t *testing.T) {
	x := require.New(t)
	dir := filepath.Join(repoRoot(t), "docs")

	src, err := os.ReadFile(filepath.Join(dir, "README.md"))
	x.NoError(err)

	linked := map[string]bool{}
	for _, m := range regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`).FindAllStringSubmatch(string(src), -1) {
		linked[strings.SplitN(m[1], "#", 2)[0]] = true
	}

	pages := 0
	missing := []string{}
	x.NoError(filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}

		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "README.md" {
			return nil
		}

		pages++
		if !linked[rel] {
			missing = append(missing, "docs/"+rel)
		}

		return nil
	}))
	x.NotZero(pages, "no page under docs/, which is this test reading nothing")
	x.Empty(missing, "docs/README.md links to none of these; give each an entry under the question it answers")
}

// TestTheEntityPageIsTheSchema holds `docs/entity.md` to the tables `migrate`
// makes: a row of its glance table for each, a section for each row, and the
// number it says, in words.
//
// Without it six entities were added and the page went on saying thirty-five
// (#932). Four of them had a row and no section, and two were nowhere on the one
// page that gives an entity's domain number in prose.
func TestTheEntityPageIsTheSchema(t *testing.T) {
	x := require.New(t)

	src, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "entity.md"))
	x.NoError(err)
	page := string(src)

	_, glance, ok := strings.Cut(page, "\n## Every entity at a glance\n")
	x.True(ok, "docs/entity.md has no section *Every entity at a glance*")
	glance, _, _ = strings.Cut(glance, "\n## ")

	// A table is named as its entity, lower-cased with nothing between the words.
	tables := map[string]bool{}
	for _, v := range entmigrate.Tables {
		tables[v.Name] = true
	}
	x.NotEmpty(tables, "the schema has no table, which is this test reading nothing")

	count := func(re, in string) map[string]int {
		out := map[string]int{}
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(in, -1) {
			out[m[1]]++
		}

		return out
	}
	rows := count("(?m)^\\|[^|`]*`(\\w+)`[^|]*\\| *\\d+ *\\|", glance)
	sections := count("(?m)^### [^`\n]*`(\\w+)`", page)

	// Every difference is said at once, each by name.
	wrong := []string{}
	rowed := map[string]bool{}
	for name, n := range rows {
		rowed[strings.ToLower(name)] = true
		if n > 1 {
			wrong = append(wrong, fmt.Sprintf("%s has %d rows in the glance table", name, n))
		}
		if !tables[strings.ToLower(name)] {
			wrong = append(wrong, fmt.Sprintf("%s has a row in the glance table, and the schema has no such table", name))
		}
		if sections[name] == 0 {
			wrong = append(wrong, fmt.Sprintf("%s has a row in the glance table and no `###` section", name))
		}
	}
	for name := range tables {
		if !rowed[name] {
			wrong = append(wrong, fmt.Sprintf("the table %s has no row in the glance table", name))
		}
	}
	for name, n := range sections {
		if n > 1 {
			wrong = append(wrong, fmt.Sprintf("%s has %d sections", name, n))
		}
		if rows[name] == 0 {
			wrong = append(wrong, fmt.Sprintf("%s has a section and no row in the glance table", name))
		}
	}
	slices.Sort(wrong)
	x.Empty(wrong, "docs/entity.md is not the schema")

	number, ok := spelled(len(entmigrate.Tables))
	x.True(ok, "the schema has %d tables, and this test spells 21 to 99; teach `spelled` the number", len(entmigrate.Tables))
	for _, said := range []string{
		"\nroster is " + number + " tables ",
		"\n## One story, told " + number + " times\n",
	} {
		x.True(strings.Contains(page, said),
			"docs/entity.md does not say %q, and the schema has %s tables", strings.TrimSpace(said), number)
	}
}

// spelled is a number in words, from 21 to 99, and false outside that rather
// than a guess.
func spelled(n int) (string, bool) {
	if n < 21 || n > 99 {
		return "", false
	}

	tens := []string{"twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}[n/10-2]
	if n%10 == 0 {
		return tens, true
	}

	return tens + "-" + []string{"one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}[n%10-1], true
}

// comment reports whether a line of source is one.
func comment(line string) bool {
	s := strings.TrimSpace(line)

	return strings.HasPrefix(s, "//") || strings.HasPrefix(s, "*") ||
		strings.HasPrefix(s, "/*") || strings.HasPrefix(s, "#")
}

// docs is every page a reader is pointed at, which is every page but the record.
func docs(t *testing.T, root string) []string {
	t.Helper()

	out := []string{"README.md", "CLAUDE.md", "deploy/README.md"}
	for _, dir := range []string{"docs", filepath.Join("docs", "usage")} {
		vs, err := filepath.Glob(filepath.Join(root, dir, "*.md"))
		require.NoError(t, err)

		for _, v := range vs {
			rel, err := filepath.Rel(root, v)
			require.NoError(t, err)
			if rel == filepath.Join("docs", "roadmap.md") {
				continue // the record; see this file's comment
			}
			out = append(out, rel)
		}
	}

	return out
}

// sources is the documentation plus everything with comments in it, because a
// dangling pointer in a comment is the one nobody is looking at.
func sources(t *testing.T, root string) []string {
	t.Helper()

	out := docs(t, root)
	skip := []string{
		"node_modules", string(filepath.Separator) + "dist", "internal/ent/",
		"server/bare/", "server/pd/", "ts/gen/", "npm/gen/", "proto/roster/payday/",
		".git", "rstr/",
	}

	require.NoError(t, filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		for _, s := range skip {
			if strings.Contains(rel, s) {
				if info.IsDir() {
					return filepath.SkipDir
				}

				return nil
			}
		}
		if info.IsDir() {
			return nil
		}

		switch {
		case strings.HasSuffix(p, ".pb.go"), strings.HasSuffix(p, ".g.go"):
			return nil
		case strings.HasSuffix(p, ".go"), strings.HasSuffix(p, ".proto"),
			strings.HasSuffix(p, ".sh"), strings.HasSuffix(p, ".ts"),
			strings.HasSuffix(p, ".tsx"), strings.HasSuffix(p, ".yaml"):
			out = append(out, rel)
		}

		return nil
	}))

	return out
}

// basenames is what every file a checkout carries is called, which is what a
// bare name in a comment is checked against.
//
// A **wider** walk than `sources`: that one skips the generated trees because
// nothing in them is worth reading for pointers, but `holder.proto` lives in
// `proto/roster/payday/` and `entities.ts` in `ts/gen/`, and a comment naming
// either is right.
//
// What it leaves out is what `.gitignore` leaves out, read rather than listed
// here. The first attempt listed `node_modules` and `dist` by hand and passed on
// a desk and failed in CI on `wasm_exec.js`: `ts/public/` is produced by
// `npm run wasm`, so the file was on the disk that ran the test and in no fresh
// checkout. That is the failure `looksLikeAPath`'s own `made` list exists to
// stop, and a second list of produced things is a second thing to keep in step.
func basenames(t *testing.T, root string) map[string]bool {
	t.Helper()

	out := map[string]bool{}
	skip := ignored(t, root)
	require.NoError(t, filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if rel == ".git" || skip[rel] || skip[info.Name()] {
				return filepath.SkipDir
			}

			return nil
		}
		out[info.Name()] = true

		return nil
	}))

	return out
}

// ignored is the directories `.gitignore` names, by path and by bare name.
//
// Git's own rule, for the two shapes this file uses: a pattern with a `/` inside
// it is a path from the root (`ts/public/`), and one without is a name at any
// depth (`dist/`). Only directories -- a pattern for a file cannot be a bare
// name with a known extension, so nothing above would ask about one.
func ignored(t *testing.T, root string) map[string]bool {
	t.Helper()

	b, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	require.NoError(t, err)

	out := map[string]bool{}
	for _, line := range strings.Split(string(b), "\n") {
		v := strings.TrimSpace(line)
		if v == "" || strings.HasPrefix(v, "#") || !strings.HasSuffix(v, "/") {
			continue
		}
		out[strings.Trim(v, "/")] = true
	}

	return out
}

// repoRoot is the tree this test is in, found by looking for `go.mod`.
func repoRoot(t *testing.T) string {
	t.Helper()

	dir, err := os.Getwd()
	require.NoError(t, err)

	for range 8 {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("no go.mod above the working directory")

	return ""
}

// TestTheDesignToolsServersAreTheFiles holds the table of servers in
// `CLAUDE.md`, *Working on the pages in a design tool*, to the files it names.
//
// A tool's agent is handed that file as it is and writes down a directory, a
// command and a port for each server from it, and nothing else; a row that
// drifted from the tree is a page that does not start, in front of somebody who
// cannot read why. So every row's directory is there, the configuration its
// command names is there and serves that directory, its port is the one the
// page's npm scripts give it, and every `ts/vite.*.ts` has a row.
func TestTheDesignToolsServersAreTheFiles(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	src, err := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	x.NoError(err)
	_, section, ok := strings.Cut(string(src), "\n## Working on the pages in a design tool\n")
	x.True(ok, "CLAUDE.md has no section *Working on the pages in a design tool*")
	section, _, _ = strings.Cut(section, "\n## ")

	b, err := os.ReadFile(filepath.Join(root, "ts", "package.json"))
	x.NoError(err)
	var pkg struct{ Scripts map[string]string }
	x.NoError(json.Unmarshal(b, &pkg))

	// The port each configuration is served on by the npm scripts that start
	// it, and Vite's own 5173 for one that gives none.
	serve := regexp.MustCompile(`\bvite --config (vite\.\w+\.ts)((?: --[\w-]+(?: [\w-]+)?)*)`)
	given := regexp.MustCompile(`--port (\d+)`)
	// One Vite configuration serves both consoles, each in its own mode.
	mode := regexp.MustCompile(`--mode ([\w-]+)`)
	server := func(file, args string) string {
		if m := mode.FindString(args); m != "" {
			return file + " " + m
		}
		return file
	}
	scripted := map[string][]string{}
	for name, s := range pkg.Scripts {
		for _, m := range serve.FindAllStringSubmatch(s, -1) {
			p := "5173"
			if g := given.FindStringSubmatch(m[2]); g != nil {
				p = g[1]
			}
			key := server(m[1], m[2])
			scripted[key] = append(scripted[key], name+": "+p)
		}
	}

	row := regexp.MustCompile("^\\| [^|]+ \\| `([^`]+)` \\| `([^`]+)` \\| (\\d+) \\|$")
	config := regexp.MustCompile(`--config (\S+)`)
	rowed := map[string]bool{}
	for _, line := range strings.Split(section, "\n") {
		m := row.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		dir, command, port := m[1], m[2], m[3]

		info, err := os.Stat(filepath.Join(root, dir))
		x.True(err == nil && info.IsDir(), "CLAUDE.md starts a server in %s, and there is no such directory", dir)

		c := config.FindStringSubmatch(command)
		x.NotNil(c, "CLAUDE.md starts a server in %s with %q, which names no configuration", dir, command)
		file := filepath.Join(root, dir, c[1])
		conf, err := os.ReadFile(file)
		x.NoError(err, "CLAUDE.md starts a server in %s with %s, and there is no such file there", dir, c[1])
		x.Contains(string(conf), "root: here('"+filepath.Base(dir)+"')",
			"%s does not serve %s, which CLAUDE.md starts it in", c[1], dir)

		name := filepath.Base(file)
		rowed[name] = true
		ports := scripted[server(name, command)]
		x.NotEmpty(ports, "no npm script serves %s, so nothing says its port", name)
		for _, p := range ports {
			x.True(strings.HasSuffix(p, ": "+port), "CLAUDE.md gives %s the port %s, and the npm script %s", name, port, p)
		}
	}

	pages, err := filepath.Glob(filepath.Join(root, "ts", "vite.*.ts"))
	x.NoError(err)
	x.NotEmpty(pages, "no ts/vite.*.ts, which is this test reading nothing")
	for _, p := range pages {
		x.True(rowed[filepath.Base(p)], "%s is a page CLAUDE.md's table of servers has no row for", filepath.Base(p))
	}
}

// TestTheHydraPinIsOneVersion holds every place that names a Hydra against every
// other, because this repository ran an ancient one for four days without
// noticing.
//
// `oryd/hydra:v2.2.0` was written from Ory's older documentation rather than from
// the registry -- the real tags are `v26.2.0` and `v25.4.0`, and 2.x is from
// before they changed the scheme -- and the pin sat in `compose.yaml`,
// `deploy/kustomization.yaml` and three comments that each said `v2.2.0` about
// Hydra's behaviour. Nothing compared them, and the upgrade was only asked for
// because somebody wanted a feature the old one does not have.
//
// So: the images agree with each other, and a page or a comment that names a
// version names **that** one. What it cannot check is whether the pin is current,
// which is a question for a person with a registry.
func TestTheHydraPinIsOneVersion(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	pinned := map[string][]string{}
	for _, f := range sources(t, root) {
		// A pin is in a manifest. A comment that quotes an old tag while
		// explaining it -- this one does -- is prose.
		if !strings.HasSuffix(f, ".yaml") {
			continue
		}

		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		for _, m := range regexp.MustCompile(`oryd/hydra:(v[\d.]+)`).FindAllStringSubmatch(string(src), -1) {
			pinned[m[1]] = append(pinned[m[1]], f)
		}
		// `deploy/kustomization.yaml` names the image and the tag on two lines.
		for _, m := range regexp.MustCompile(`(?s)name: oryd/hydra\s*\n\s*newTag: "?(v[\d.]+)`).FindAllStringSubmatch(string(src), -1) {
			pinned[m[1]] = append(pinned[m[1]], f)
		}
	}
	x.Len(pinned, 1, "more than one Hydra is pinned here: %v", pinned)

	var only string
	for v := range pinned {
		only = v
	}

	// And a claim about Hydra's behaviour names the version it was read off.
	for _, f := range sources(t, root) {
		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		page := strings.HasSuffix(f, ".md")
		for i, line := range strings.Split(string(src), "\n") {
			if !page && !comment(line) {
				continue
			}
			if strings.Contains(line, "docs/roadmap.md") {
				continue
			}

			for _, m := range regexp.MustCompile(`[Hh]ydra (v[\d.]+)`).FindAllStringSubmatch(line, -1) {
				x.Equal(only, m[1], "%s:%d says Hydra %s and the pin is %s", f, i+1, m[1], only)
			}
		}
	}
}

// TestAnImageIsOneVersionWhereverItIsNamed holds every place that names an
// image by its version against every other: a manifest, a rig's script, a
// page that quotes one.
//
// [TestTheHydraPinIsOneVersion] is this for Hydra, written after the pin was
// wrong for four days. The next one was `oauth2-proxy`: `compose.yaml` took an
// update, and `scripts/cluster.sh` -- which writes the same proxy into a
// manifest of its own -- went on running the version before, beside a page that
// said so of both. What moves a pin moves the file it knows of, so it is the
// tree that is asked whether the others followed.
//
// It read less of the tree than it said: the walk it shared passed over any
// path with `.git` in it, which is `.github/` too, and read no `Dockerfile` --
// so no workflow and no image's base was held. It reads [pinSources].
func TestAnImageIsOneVersionWhereverItIsNamed(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	named := regexp.MustCompile(`\b([a-z0-9.-]+(?:/[a-z0-9._-]+)+):(v\d+\.\d+\.\d+)\b`)

	pinned := map[string]map[string][]string{}
	for _, f := range pinSources(t, root) {
		// Where an image is run, or quoted from where it is: not a comment in
		// Go, which names an old tag to say why it was wrong.
		if strings.HasSuffix(f, ".go") {
			continue
		}

		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		for _, m := range named.FindAllStringSubmatch(string(src), -1) {
			if pinned[m[1]] == nil {
				pinned[m[1]] = map[string][]string{}
			}
			pinned[m[1]][m[2]] = append(pinned[m[1]][m[2]], f)
		}
	}
	x.NotEmpty(pinned, "no image is named by a version anywhere, which is this test reading nothing")

	for image, versions := range pinned {
		x.Len(versions, 1, "%s is named at more than one version: %v", image, versions)
	}
	x.Contains(pinned, "moby/buildkit", "the workflows were not read: BuildKit is named by a version there and nowhere else")
}

// pinSources is every file of the checkout that may name what it runs on: the
// pages, the manifests, the scripts, the sources, the bake file, every
// `Dockerfile` and the workflows. It passes over the directory `.git`, and
// over the two that are no file of the checkout's but what a build or `npm
// ci` leaves, `node_modules` and `dist`; and over `docs/roadmap.md`, the
// record, which names what was pinned then.
func pinSources(t *testing.T, root string) []string {
	t.Helper()

	var out []string
	require.NoError(t, filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			switch info.Name() {
			case ".git", "node_modules", "dist":
				return filepath.SkipDir
			}

			return nil
		}

		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == filepath.Join("docs", "roadmap.md") {
			return nil
		}
		switch filepath.Ext(p) {
		case ".go", ".proto", ".sh", ".ts", ".tsx", ".yaml", ".yml", ".md", ".hcl":
			out = append(out, rel)
		default:
			if strings.HasPrefix(info.Name(), "Dockerfile") {
				out = append(out, rel)
			}
		}

		return nil
	}))

	return out
}

// TestGoIsOneVersionWhereverItIsNamed: the tests run on the Go `go.mod` names,
// to the patch (`toolchain`), and the image is compiled by the Go a
// `Dockerfile` names. `golang:1.27` is the newest 1.27 of the day it is
// built, so the binary pushed could be compiled by a Go no test ran on. Every
// `golang:` image a `Dockerfile` names is `go.mod`'s toolchain, to the patch.
func TestGoIsOneVersionWhereverItIsNamed(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	x.NoError(err)
	m := regexp.MustCompile(`(?m)^toolchain go(\d+\.\d+\.\d+)\s*$`).FindSubmatch(mod)
	x.NotNil(m, "go.mod names no toolchain to the patch")
	toolchain := string(m[1])

	images := regexp.MustCompile(`(?m)^FROM\s+(?:--\S+\s+)*golang:([^\s@]+)`)
	found := 0
	for _, f := range pinSources(t, root) {
		if !strings.HasPrefix(filepath.Base(f), "Dockerfile") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		for _, m := range images.FindAllSubmatch(src, -1) {
			found++
			tag, _, _ := strings.Cut(string(m[1]), "-")
			x.Equal(toolchain, tag, "%s compiles with golang:%s and go.mod's toolchain is go%s", f, m[1], toolchain)
		}
	}
	x.NotZero(found, "no Dockerfile names a golang image, which is this test reading nothing")
}

// TestNodeIsOneVersionWhereverItIsNamed: the pages are built by the Node the
// `Dockerfile` names and checked by the Node each workflow sets up, and it was
// written four times with nothing to hold them alike. Every one is the same.
func TestNodeIsOneVersionWhereverItIsNamed(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	images := regexp.MustCompile(`(?m)^FROM\s+(?:--\S+\s+)*node:([^\s@]+)`)
	setup := regexp.MustCompile(`(?m)^\s*node-version:\s*["']?([^\s"']+)`)
	workflows := filepath.Join(".github", "workflows") + string(filepath.Separator)

	named := map[string][]string{}
	for _, f := range pinSources(t, root) {
		var re *regexp.Regexp
		switch {
		case strings.HasPrefix(filepath.Base(f), "Dockerfile"):
			re = images
		case strings.HasPrefix(f, workflows):
			re = setup
		default:
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		for _, m := range re.FindAllSubmatch(src, -1) {
			v, _, _ := strings.Cut(string(m[1]), "-")
			named[v] = append(named[v], f)
		}
	}
	x.NotEmpty(named, "Node is named nowhere, which is this test reading nothing")
	x.Len(named, 1, "Node is named at more than one version: %v", named)
}

// banned is a phrase the glossary settled against, and what to write instead.
//
// Only phrases where the word names the **wrong thing** rather than reading
// oddly: a `operator` that means a customer organisation is not a style
// preference, it is the reader being told the opposite of what is true.
var banned = []struct{ pattern, instead string }{
	{`\b[Tt]he console\b`, "the admin console, or the user console; `a console` alone is a terminal"},
	{`\bper operator\b`, "per tenant -- an operator runs the deployment and is never a customer"},
	{`\beach operator\b`, "each tenant"},
	{`\bevery operator\b`, "every tenant"},
	{`\boperator it fronts\b`, "tenant it fronts"},
	{`\boperator this app fronts\b`, "tenant this app fronts"},
}

// allowed is where a banned phrase is the subject rather than a use of it.
var allowed = map[string]string{
	"docs/glossary.md": "the page that defines the words quotes them",
}

// TestTheWordsAreTheOnesInTheGlossary holds the documentation and every comment
// to `docs/glossary.md`.
//
// Two words did the damage this exists to stop. **operator** means whoever runs
// the deployment, and `login/` used it for the customer organisation being
// fronted -- so `one key per **operator**` said the opposite of what the code
// does,
// in a file whose whole subject is which tenant a flow belongs to. **console**
// named one page while a second is being designed for a different caller
// entirely (#34), so every unqualified use was about to become ambiguous rather
// than merely terse.
//
// `docs/roadmap.md` is not read, for the reason `docs` gives: it is the record
// of what was done, in the words used at the time.
func TestTheWordsAreTheOnesInTheGlossary(t *testing.T) {
	x := require.New(t)
	root := repoRoot(t)

	for _, f := range sources(t, root) {
		if _, ok := allowed[f]; ok {
			continue
		}

		src, err := os.ReadFile(filepath.Join(root, f))
		x.NoError(err)

		page := strings.HasSuffix(f, ".md")
		for i, line := range strings.Split(string(src), "\n") {
			// A comment or a page: code may call a variable what it likes, and
			// renaming an identifier is not what this is for.
			if !page && !comment(line) {
				continue
			}

			for _, b := range banned {
				if regexp.MustCompile(b.pattern).MatchString(line) {
					x.Fail("a word the glossary settled",
						"%s:%d matches %s; write %s", f, i+1, b.pattern, b.instead)
				}
			}
		}
	}
}
