package cli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"

	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/frame"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/keys"
)

// AppDocument is what an app needs of roster, as the app ships it: what
// `roster app install --file` reads, and what a program that carries roster
// builds as an `embedded.Document` and hands to `embedded.Roster.Install` --
// from `standing.Methods`, `reach.Methods`,
// `tenancy.MethodsOf` and its own -- in place of the four flags (#714).
//
// # A release is what that release added
//
// The first of `Releases` is release 1, the second release 2, and each says
// only what it added: the methods of roster's the app came to call, the
// patterns of its own it came to serve, the methods each role it ships came
// to name. A tenant records the last release applied there
// ([rstr.LabelAppRelease]), and a later install widens each role by what the
// releases after it gave that role and by nothing else -- so a method a
// tenant's administrator took out of a role stays out, which comparing the
// role with the document's whole would put back. That is loft's ledger of
// releases, the rule this takes.
//
// So **a release, once shipped, is never edited**: a tenant recorded at it
// has had it, and what is changed in it reaches no such tenant. A change is a
// new release. Nothing here can tell that one was edited; the manual says the
// rule.
//
// # Brought up by the app itself
//
// A document the deployment names under `apps:` is installed over the wire
// too (`TenantService/Install`, #706), and that is how an app brings the
// tenants it is in up to its newest release at its own start: with its
// deployment key as itself, `NominationService/List` says which tenants
// nominated it, and `Install` for each brings one up. A tenant that ended the
// app is refused to the key, and stays as it is. No package does this for an
// app; it is those two calls (`docs/apps.md`).
type AppDocument struct {
	// Name is the app's: its holder's alias in a tenant, and the
	// control-plane holder its deployment key hangs off -- what `APP` is.
	Name string
	// Releases is what each release added, the first being release 1.
	Releases []AppRelease
}

// AppRelease is what one release of an app added.
type AppRelease struct {
	// Allow is the methods of roster's the app came to call: `NAME-app`,
	// what `--allow` is.
	Allow []string
	// Itself is the verbs of `app-administrator` the app came to call as
	// itself -- its roles, its keys. Each is one [core.ForAnApp] names. It
	// widens nothing, since `app-administrator` names them all already; it is
	// what a key of the app's is held to beside `Allow`.
	Itself []string
	// Serves is the app's own methods it came to serve, as patterns:
	// `NAME-everything`, what `--serves` is.
	Serves []string
	// Roles is the roles the app ships, by alias, each with the methods this
	// release gave it. Each method is one the document serves as of this
	// release.
	Roles map[string][]string
}

// Newest is the number of the document's last release, which an install
// records.
func (d AppDocument) Newest() int { return len(d.Releases) }

// Calls is every method of roster's the app calls as of its newest release:
// every release's `allow`, then every release's `itself`, each once, in the
// order the releases name them. It is what a key of the app's has to cover --
// the list an install says each key falls short of, and the one
// `rostertest` mints the tenant's own key for the app with (#788).
func (d AppDocument) Calls() []string {
	out := d.allow(0)
	for _, m := range d.itself(0) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}

	return out
}

// allow is what the releases from `from` on, counted from 0, gave
// `NAME-app`; serves, `NAME-everything`; itself, the verbs the app calls as
// itself; role, the role `alias`. Each method once, in the order the releases
// name them.
func (d AppDocument) allow(from int) []string {
	return d.gathered(from, func(r AppRelease) []string { return r.Allow })
}

func (d AppDocument) serves(from int) []string {
	return d.gathered(from, func(r AppRelease) []string { return r.Serves })
}

func (d AppDocument) itself(from int) []string {
	return d.gathered(from, func(r AppRelease) []string { return r.Itself })
}

func (d AppDocument) role(from int, alias string) []string {
	return d.gathered(from, func(r AppRelease) []string { return r.Roles[alias] })
}

func (d AppDocument) gathered(from int, of func(AppRelease) []string) []string {
	out := []string{}
	for _, r := range d.Releases[min(from, len(d.Releases)):] {
		for _, m := range of(r) {
			if !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}

	return out
}

// shipped is the roles the document ships, each once, by alias in order.
func (d AppDocument) shipped() []string {
	out := []string{}
	for _, r := range d.Releases {
		for alias := range r.Roles {
			if !slices.Contains(out, alias) {
				out = append(out, alias)
			}
		}
	}
	slices.Sort(out)

	return out
}

// servedBy is whether a release up to `n`, counted from 1, serves something:
// whether a tenant recorded at `n` has had `NAME-everything` and
// `app-administrator` for the app, which [AppDocument.firstNamed] asks of a
// shipped role.
func (d AppDocument) servedBy(n int) bool {
	for _, r := range d.Releases[:min(n, len(d.Releases))] {
		if len(r.Serves) > 0 {
			return true
		}
	}

	return false
}

// firstNamed is the release, counted from 1, that first names the role
// `alias`; 0 is none.
func (d AppDocument) firstNamed(alias string) int {
	for i, r := range d.Releases {
		if _, ok := r.Roles[alias]; ok {
			return i + 1
		}
	}

	return 0
}

// refused is the first thing of the document that is refused, by where it
// is (`releases[1].roles.loft-member[0]`) and why; "" where nothing is.
// [ReadAppDocument] says it with the file, the line and the column, and
// [InstallApp] with the place alone, for a document a program built and gave
// `embedded.Roster.Install`.
func (d AppDocument) refused() (string, string) {
	if d.Name == "" {
		return "name", "the app's name, as APP is: its holder's alias in a tenant"
	}
	// What `HolderService/Add` and `RoleService/Add` would refuse of the
	// names it gives, asked by their own rules: the app's name is its
	// holder's alias, at the tenant and the control plane, and the two roles
	// install writes after it are called by it.
	for _, v := range []string{d.Name, AppRole(d.Name), EveryRole(d.Name)} {
		if err := core.Spelled("alias", v); err != nil {
			return "name", fmt.Sprintf("%s is no alias roster takes: %s", v, refusal(err))
		}
	}
	if core.Keeps(EveryRole(d.Name)) {
		return "name", fmt.Sprintf("%s is roster's own, and a role of the app's is called it", EveryRole(d.Name))
	}
	if len(d.Releases) == 0 {
		return "releases", "what each release of the app added; a document with none installs nothing"
	}

	reserved := []string{AppRole(d.Name), EveryRole(d.Name), core.AppAdministrator}
	for i, r := range d.Releases {
		at := fmt.Sprintf("releases[%d]", i)
		for _, f := range []struct {
			key string
			ms  []string
		}{{"allow", r.Allow}, {"itself", r.Itself}, {"serves", r.Serves}} {
			for j, m := range f.ms {
				if !isMethod(m) {
					return fmt.Sprintf("%s.%s[%d]", at, f.key, j), notAMethod(m)
				}
			}
		}
		for j, m := range r.Itself {
			if !slices.Contains(core.ForAnApp, m) {
				return fmt.Sprintf("%s.itself[%d]", at, j), fmt.Sprintf("%s is no verb of %s; the app calls as itself one of %s",
					m, core.AppAdministrator, strings.Join(core.ForAnApp, ", "))
			}
		}

		served := []string{}
		for _, v := range d.Releases[:i+1] {
			served = append(served, v.Serves...)
		}
		aliases := []string{}
		for alias := range r.Roles {
			aliases = append(aliases, alias)
		}
		slices.Sort(aliases)
		for _, alias := range aliases {
			if alias == "" {
				return at + ".roles", "a role the app ships is called something"
			}
			if slices.Contains(reserved, alias) {
				return fmt.Sprintf("%s.roles.%s", at, alias), fmt.Sprintf("%s is a role install writes itself; the roles the app ships are called otherwise", alias)
			}
			if err := core.Spelled("alias", alias); err != nil {
				return fmt.Sprintf("%s.roles.%s", at, alias), fmt.Sprintf("%q is no alias a role takes: %s", alias, refusal(err))
			}
			if core.Keeps(alias) {
				// `RoleService/Add`'s `keptBy`, for a role of an app's.
				return fmt.Sprintf("%s.roles.%s", at, alias), fmt.Sprintf("%s is roster's own: roster finds a role of its own by it, and the roles the app ships are the app's", alias)
			}
			for j, m := range r.Roles[alias] {
				if !isMethod(m) {
					return fmt.Sprintf("%s.roles.%s[%d]", at, alias, j), notAMethod(m)
				}
				if !slices.ContainsFunc(served, func(s string) bool { return frame.Covers(s, m) }) {
					return fmt.Sprintf("%s.roles.%s[%d]", at, alias, j), fmt.Sprintf("%s is not among what the app serves as of release %d (%s); "+
						"a role the app ships names the app's own methods", m, i+1, strings.Join(served, ", "))
				}
			}
		}
	}
	// Each role as a first install writes it, held to the bound a role's list
	// is held to ([keys.Listed]); named where the last release that adds to
	// it is.
	last := func(of func(AppRelease) bool) int {
		k := 0
		for i, r := range d.Releases {
			if of(r) {
				k = i
			}
		}
		return k
	}
	for _, f := range []struct {
		key string
		ms  []string
		in  func(AppRelease) bool
	}{
		{"allow", d.allow(0), func(r AppRelease) bool { return len(r.Allow) > 0 }},
		{"serves", d.serves(0), func(r AppRelease) bool { return len(r.Serves) > 0 }},
	} {
		if err := keys.Listed(f.key, f.ms); err != nil {
			return fmt.Sprintf("releases[%d].%s", last(f.in), f.key), fmt.Sprintf("every release's %s is one role's list: %s", f.key, refusal(err))
		}
	}
	for _, alias := range d.shipped() {
		if err := keys.Listed(alias, d.role(0, alias)); err != nil {
			at := last(func(r AppRelease) bool { _, ok := r.Roles[alias]; return ok })
			return fmt.Sprintf("releases[%d].roles.%s", at, alias), fmt.Sprintf("what every release gives %s is one role's list: %s", alias, refusal(err))
		}
	}
	if len(d.allow(0)) == 0 {
		// As `--allow` is refused empty: an app with nothing bound acts as a
		// holder that may do nothing, an installation that silently does not
		// work.
		return "releases", "no release says what the app calls at roster (allow); a role that allows nothing installs nothing"
	}

	return "", ""
}

// refusal is what a rule of the server's says, without the code it is
// answered with.
func refusal(err error) string {
	return status.Convert(err).Message()
}

// isMethod is whether `v` is one method or pattern, written as `--allow`
// takes one.
func isMethod(v string) bool {
	out, err := cmd.MethodsOf("", []string{v})
	return err == nil && len(out) == 1 && out[0] == v
}

func notAMethod(v string) string {
	return fmt.Sprintf("%q is not a method, which is written in full -- /<package>.<Service>/<Method>, as /roster.HolderService/Get -- "+
		"with * for a whole part, as /roster.HolderService/*", v)
}

// ReadAppDocument reads the document at `path`, **strictly, as a `resources`
// file is read** (`cmd.ReadResources`): a key nothing reads, a value of the
// wrong type, a method that is none, a verb the app calls as itself that is
// no verb of `app-administrator`, and a role's method the document does not
// serve by that release, are each refused with the file, the line and the
// column, before anything is opened.
func ReadAppDocument(path string) (*AppDocument, error) {
	return readAppDocument("--file", path)
}

// readAppDocument is [ReadAppDocument], each refusal naming `key`: the flag,
// or the key of the configuration that named the file (`apps[0]`).
func readAppDocument(key, path string) (*AppDocument, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", key, err)
	}

	return parseAppDocument(key, path, b)
}

// ParseAppDocument is [ReadAppDocument]'s reading over the bytes `b` (#790):
// a program that embeds its one document (`go:embed`) hands roster the same
// bytes an operator hands `--file`. A refusal says `name` where
// [ReadAppDocument] says the path, and no flag before it --
// `NAME:LINE:COLUMN: key: why`, and `NAME: why` where it has no position.
// With `name` empty a refusal begins at the line and the column, or at the
// sentence, as `go/token` prints a position with no file.
func ParseAppDocument(name string, b []byte) (*AppDocument, error) {
	return parseAppDocument("", name, b)
}

// parseAppDocument is the one reading of a document, of [ReadAppDocument],
// [ParseAppDocument] and `--file -` alike, each refusal naming `key` where
// there is one and then `name`.
func parseAppDocument(key, name string, b []byte) (*AppDocument, error) {
	r := docReader{key: key, name: name, nodes: map[string]ast.Node{}}
	f, err := parser.ParseBytes(b, 0)
	if err != nil {
		return nil, fmt.Errorf("%s%w", r.head(": "), err)
	}

	var body ast.Node
	for i, d := range f.Docs {
		if d.Body == nil || docComment(d.Body) {
			continue
		}
		if body != nil {
			return nil, r.at(d.Body, fmt.Sprintf("document %d", i+1), "an app's document is one document")
		}
		body = d.Body
	}
	if body == nil {
		return nil, r.say("declares no app; write kind: App, its name and its releases")
	}

	out, err := r.document(body)
	if err != nil {
		return nil, err
	}
	if at, why := out.refused(); at != "" {
		n, ok := r.nodes[at]
		if !ok {
			n = body
		}
		return nil, r.at(n, at, "%s", why)
	}

	return out, nil
}

// docReader is one document being read, and where in it each thing a refusal
// may name is. `key` is the flag or the configuration's key that named it, ""
// for none, and `name` the file, `stdin`, or what a program called its bytes.
type docReader struct {
	key   string
	name  string
	nodes map[string]ast.Node
}

// head is what a refusal begins with: the key and the name, each where there
// is one, and `sep` after the name.
func (r docReader) head(sep string) string {
	out := ""
	if r.key != "" {
		out = r.key + ": "
	}
	if r.name != "" {
		out += r.name + sep
	}

	return out
}

// say is a refusal with no position.
func (r docReader) say(why string) error {
	return errors.New(r.head(": ") + why)
}

func (r docReader) at(n ast.Node, key string, why string, args ...any) error {
	pos := docPos(n)
	return fmt.Errorf("%s%d:%d: %s: %s", r.head(":"), pos.Line, pos.Column, key, fmt.Sprintf(why, args...))
}

func (r docReader) document(body ast.Node) (*AppDocument, error) {
	top, ok := docPairs(body)
	if !ok {
		return nil, r.at(body, "kind", "want a block of kind, name and releases, not %s", body.Type())
	}

	out := &AppDocument{}
	kind := false
	for _, kv := range top {
		switch k := docKey(kv); k {
		case "kind":
			v, err := r.text(kv.Value, k)
			if err != nil {
				return nil, err
			}
			if v != "App" {
				return nil, r.at(kv.Value, k, "%q is not a kind this reads; an app's document is kind: App", v)
			}
			kind = true
		case "name":
			v, err := r.text(kv.Value, k)
			if err != nil {
				return nil, err
			}
			out.Name = v
			r.nodes[k] = kv.Value
		case "releases":
			r.nodes[k] = kv.Value
			seq, ok, err := r.list(kv.Value, k)
			if err != nil {
				return nil, err
			}
			if !ok {
				continue
			}
			for i, n := range seq.Values {
				v, err := r.release(n, fmt.Sprintf("releases[%d]", i))
				if err != nil {
					return nil, err
				}
				out.Releases = append(out.Releases, v)
			}
		default:
			return nil, r.at(kv.Key, k, "nothing reads this key; an app's document reads kind, name, releases")
		}
	}
	if !kind {
		return nil, r.at(body, "kind", "says no kind; an app's document is kind: App")
	}

	return out, nil
}

func (r docReader) release(n ast.Node, at string) (AppRelease, error) {
	out := AppRelease{Roles: map[string][]string{}}
	r.nodes[at] = n
	if n.Type() == ast.NullType {
		return out, nil
	}
	kvs, ok := docPairs(n)
	if !ok {
		return out, r.at(n, at, "want a release -- allow, itself, serves, roles -- not %s", n.Type())
	}
	for _, kv := range kvs {
		k := docKey(kv)
		key := at + "." + k
		var err error
		switch k {
		case "allow":
			out.Allow, err = r.methods(kv.Value, key)
		case "itself":
			out.Itself, err = r.methods(kv.Value, key)
		case "serves":
			out.Serves, err = r.methods(kv.Value, key)
		case "roles":
			r.nodes[key] = kv.Value
			if kv.Value == nil || kv.Value.Type() == ast.NullType {
				continue
			}
			roles, ok := docPairs(kv.Value)
			if !ok {
				return out, r.at(kv.Value, key, "want the roles the app ships, each by its alias with its methods, not %s", kv.Value.Type())
			}
			for _, role := range roles {
				alias := docKey(role)
				if _, ok := out.Roles[alias]; ok {
					return out, r.at(role.Key, key+"."+alias, "named twice in one release")
				}
				ms, err := r.methods(role.Value, key+"."+alias)
				if err != nil {
					return out, err
				}
				r.nodes[key+"."+alias] = role.Key
				out.Roles[alias] = ms
			}
		default:
			return out, r.at(kv.Key, key, "a release does not read this key; it reads allow, itself, roles, serves")
		}
		if err != nil {
			return out, err
		}
	}

	return out, nil
}

// methods is a list of strings, each where it is for a refusal to name.
func (r docReader) methods(n ast.Node, at string) ([]string, error) {
	r.nodes[at] = n
	seq, ok, err := r.list(n, at)
	if err != nil || !ok {
		return nil, err
	}
	out := make([]string, 0, len(seq.Values))
	for i, v := range seq.Values {
		key := fmt.Sprintf("%s[%d]", at, i)
		s, err := r.text(v, key)
		if err != nil {
			return nil, err
		}
		r.nodes[key] = v
		out = append(out, s)
	}

	return out, nil
}

// list is a sequence, or nothing where the value is left empty.
func (r docReader) list(n ast.Node, at string) (*ast.SequenceNode, bool, error) {
	if n == nil || n.Type() == ast.NullType {
		return nil, false, nil
	}
	seq, ok := n.(*ast.SequenceNode)
	if !ok {
		return nil, false, r.at(n, at, "want a list, not %s", n.Type())
	}

	return seq, true, nil
}

// text is a string, and not a number, a list or a block that reads as one.
func (r docReader) text(n ast.Node, at string) (string, error) {
	v, ok := n.(*ast.StringNode)
	if !ok {
		return "", r.at(n, at, "want a string, not %s", n.Type())
	}

	return v.Value, nil
}

// docPairs is a mapping's keys and values, whether it holds one or several:
// the parser hands a mapping of one key over as that one pair.
func docPairs(n ast.Node) ([]*ast.MappingValueNode, bool) {
	switch v := n.(type) {
	case *ast.MappingNode:
		return v.Values, true
	case *ast.MappingValueNode:
		return []*ast.MappingValueNode{v}, true
	}

	return nil, false
}

// docPos is where a node begins as somebody reading the file sees it: a
// mapping at its first key.
func docPos(n ast.Node) *token.Position {
	if kvs, ok := docPairs(n); ok && len(kvs) > 0 {
		return kvs[0].Key.GetToken().Position
	}

	return n.GetToken().Position
}

func docKey(kv *ast.MappingValueNode) string {
	if v, ok := kv.Key.(*ast.StringNode); ok {
		return v.Value
	}

	return strings.TrimSpace(kv.Key.String())
}

func docComment(n ast.Node) bool {
	_, ok := n.(*ast.CommentGroupNode)
	return ok || n.Type() == ast.CommentType
}
