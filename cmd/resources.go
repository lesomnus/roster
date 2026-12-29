package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/protobuf-patch/patch"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/pd"
)

// Declaring a deployment's rows in a file, and applying them at start.
//
// # What this is for
//
// A `Connection` is a customer's directory: an issuer, a client id, the scopes,
// and the reference to a secret roster stores and never reads. It is
// configuration by every test one can put to it -- it is written once, it is
// the same on every replica, and somebody who loses it rebuilds it from what
// they wrote down. What it was until now is a row somebody typed into a
// console, which is a deployment that cannot be stood up twice the same way.
//
// So the rows that are configuration are declared beside the configuration:
// `resources:` in `roster.yaml` names files, this reads them, and `serve`
// applies them before it serves. A file in a ConfigMap makes that GitOps
// without roster knowing what Kubernetes is -- editing it changes the hash,
// which replaces the pod, which applies it.
//
// # Three rules, and each of them is a decision
//
// **It adds and it updates. It never erases.** A resource dropped from a file
// leaves its row where it is. That is not laziness: `Connection.Update` exists
// because erase-and-add on a provider is a gap in service and, under a
// mistyped name, every identity through it orphaned silently. A reconciler that
// deleted what it no longer saw would do that on a bad merge. Removing a row is
// a person's act, with the admin console or the terminal.
//
// **It writes as somebody.** Every row carries `Audit.actor_id`, and a
// provisioner that wrote as nobody would leave a trail that says a row appeared.
// So there is a `provisioner` holder in the control plane -- made here, on
// first run -- and every write below is framed as them. It has no password and
// no key: it is not something that signs in, it is something the trail can
// name.
//
// **What it writes, it owns.** A row this applied carries [Declared], and
// `server/core` refuses a write to it from anybody else. The alternative is a
// console edit that survives until the next restart and then vanishes, which is
// worse than being told no -- see `server/core/declared.go`.
//
// # What is not here, and why
//
// `Holder`, `Credential`, `Identity` and `Email` are people and the ways into
// their accounts. A file that made those is a file that grants access to
// whoever can write it, and `server/core/escalate.go` is a whole document about
// not doing that by accident.
//
// `Role` and `Binding` are the same argument one step further out -- *a grant
// is any write that changes what the gate will answer for somebody* -- and they
// are a better idea than they look, because RBAC in git is reviewed RBAC. They
// are left out **for now** rather than refused: it is a decision to take on
// purpose and not one to arrive at because a provisioner happened to support
// them.
//
// `Tenant.config` **is** here, since #67: the two settings that decide how a
// tenant signs in are configuration by the same test a `Connection` passes,
// and a deployment that could declare the directory and not the switch that
// says whether passwords are a way in could not be stood up twice the same
// way. [Settings] is the one rule that makes it safe to declare.

// Declared is the label a provisioned row carries, and its value is the file
// that declared it.
//
// A label rather than a field, because it is true of every entity this touches
// and adding a column to four of them for it would be four migrations for one
// fact. The cost is `Holder.Profile`'s -- labels are where an app puts what the
// schema does not name, and this spends one of those names.
const Declared = app.LabelDeclared

// Provisioner is the control-plane holder every write below is framed as.
const Provisioner = "provisioner"

// Resource is one declared row: what kind, and its fields.
//
// Shaped like a Kubernetes object because that is what somebody writing one
// expects, and not because roster knows anything about Kubernetes. `kind` picks
// the entity and the rest is that entity's own vocabulary -- the same names its
// proto uses, so a person reading `docs/entity.md` can write one.
type Resource struct {
	Kind string `yaml:"kind"`

	// Tenant is the customer this hangs off, by alias. Every kind below but
	// `Tenant` needs one.
	Tenant string `yaml:"tenant"`

	// Alias is a `Tenant`'s; Name is what every other kind is called, and
	// Desc every kind's note: both in [ConnectionKeys], with what else a
	// `Connection` is written by.
	Alias          string `yaml:"alias"`
	ConnectionKeys `yaml:",inline"`

	// Id is a tenant or provider identifier as roster prints one, which it is made
	// under where it is not there; empty is one roster mints. See
	// [ApplyResources].
	Id string `yaml:"id"`

	// Connection: whether the tenant's directory provisions its people
	// through it (`docs/scim.md`). Only the active provisioning connection
	// supplies a managed SCIM profile provider for the tenant.
	Provisions bool `yaml:"provisions"`

	// MailDomain: which of the tenant's connections an address at this domain
	// is routed to. Empty routes nowhere, as on `Add`.
	Routes string `yaml:"routes"`

	// Tenant: what it has decided about itself. See [Settings] for the one
	// rule that makes it declarable.
	Config *Settings `yaml:"config"`

	// Spec is the definition of a shared ProfileProvider. Personal providers
	// can only be managed by their holder.
	Spec *ProfileSpec `yaml:"spec"`

	// From is the file this came out of, which is what the row's label says
	// so that a refusal can name it.
	From string `yaml:"-"`

	// Where in From it is, for a refusal to name.
	line, col int

	// nothing is a file that declares no row, handed on as one so that
	// [ApplyResources] says so: it is no row.
	nothing bool

	// A tenant referring to new definitions, or a dry run reporting
	// a dependency on a provider it did not actually write.
	waitForProfiles bool
}

// ConnectionKeys is a connection as a file writes one: what a resources file
// reads of a `Connection` but its `kind`, its `tenant` and `provisions`, and
// what a template's `connections` are ([TenantTemplate]). One struct, so that
// the two are written by the same words.
type ConnectionKeys struct {
	Name string `yaml:"name"`
	Desc string `yaml:"desc"`

	Issuer    string   `yaml:"issuer"`
	ClientId  string   `yaml:"client_id"`
	Scopes    []string `yaml:"scopes"`
	SecretRef string   `yaml:"secret_ref"`

	// SubjectClaim is which claim of the ID token is a person's subject,
	// `sub` when left out. `oid` for Entra; `Connection.subject_claim` says
	// why.
	SubjectClaim string `yaml:"subject_claim"`
}

// add is the connection these keys write, in `tenant`, with `labels`.
func (k ConnectionKeys) add(tenant *app.TenantRef, labels map[string]string) *app.ConnectionAddRequest {
	return app.ConnectionAddRequest_builder{
		Tenant: tenant, Name: k.Name, Desc: k.Desc,
		Issuer: k.Issuer, ClientId: k.ClientId, Scopes: k.Scopes, SecretRef: k.SecretRef,
		SubjectClaim: k.SubjectClaim,
		Labels:       labels,
	}.Build()
}

// Settings is `Tenant.config` as a file declares it, and every field is a
// pointer for one reason: **a key absent from the file leaves the setting as
// it is.** `password` has presence in the schema on purpose -- *unset is yes*
// -- and a file that read an absent key as `false` would lock a tenant out of
// the one credential roster holds itself by not mentioning it. So the file is
// applied field by field over what the row already says, and `config:` left
// out altogether touches nothing.
//
// And what it leaves is not the file's. The keys an entry says are recorded on
// the row ([DeclaredConfig]) and refused from a port as the rest of a declared
// row is; the keys it does not say are the tenant's own to write, since no
// start puts them back.
//
// The two together are how a tenant signs in, and they are configuration by
// every test the kinds above pass: the front door is an origin the deployment
// runs and routes, and whether a password is a way in is one bool that
// `Vouch.Verify` enforces -- the security-relevant half, and the one worth
// reading in a diff.
type Settings struct {
	Password  *bool            `yaml:"password"`
	FrontDoor *string          `yaml:"front_door"`
	Profile   *ProfileSettings `yaml:"profile"`

	// Leave is whether the tenant's people may delete their own account
	// (`TenantConfig.leave`). Off unless a file says so, and a file that does
	// not mention it leaves it as it is.
	Leave *bool `yaml:"leave"`

	// Enrol is who a sign-in through a provider may make a person of in the
	// tenant (`TenantConfig.enrol`): `invited`, `expected`, `domains` or
	// `enrolling`, under the front door's own `enrol`, which it narrows and
	// never widens. A file that does not mention it leaves it as it is, and
	// unset is the front door's.
	Enrol *string `yaml:"enrol"`

	// RoutedOnly is whether people with an address at one of the tenant's
	// mail domains that names a connection sign in through that connection
	// only (`TenantConfig.routed_only`). Off unless a file says so, and a
	// file that does not mention it leaves it as it is.
	RoutedOnly *bool `yaml:"routed_only"`

	// SecondFactor is whether a password signs nobody of the tenant in without
	// a second factor beside it (`TenantConfig.second_factor`). Off unless a
	// file says so, and a file that does not mention it leaves it as it is.
	// Said `true` in a deployment that holds no `vouch.keys`, the start is
	// refused, as every write that turns it on there is.
	SecondFactor *bool `yaml:"second_factor"`

	// RecoveryCodes is whether the tenant's people may keep recovery codes,
	// each good once in place of a second factor
	// (`TenantConfig.recovery_codes`). Off unless a file says so, and a file
	// that does not mention it leaves it as it is. Said `true` in a deployment
	// that holds no `vouch.keys`, the start is refused, as every write that
	// turns it on there is.
	RecoveryCodes *bool `yaml:"recovery_codes"`

	// RecoveryLink is the kinds that finish a recovery link for somebody who
	// owes a second proof (`TenantConfig.recovery_link`): `totp`, `webauthn`,
	// `recovery`, as `recovery_link: [totp, recovery]`. A file that does not
	// mention it leaves it as it is, and `[]` written is the empty list, which
	// is nothing. A word roster does not read there, a word twice, and
	// `recovery` where the tenant does not say `recovery_codes` are refused at
	// the start, as every write of them is.
	RecoveryLink *[]string `yaml:"recovery_link"`
}

// ProfileSettings is the policy for selecting a tenant's profiles. Omitted
// fields keep their values. A shared provider's deployment reference belongs
// on its own ProfileProvider resource.
type ProfileSettings struct {
	DefaultProvider *string        `yaml:"default_provider"`
	PersonalTypes   *[]string      `yaml:"personal_types"`
	Enforced        *[]ProfileRule `yaml:"enforced"`
}

// Resources is a file of them.
type Resources struct {
	Resources []Resource `yaml:"resources"`
}

// Applied is what a run did, for a caller that wants to say so.
type Applied struct {
	Added   []string
	Changed []string
	Same    []string

	// Left is what a file declares of a tenant that is closed or destroyed,
	// or under one: not written, and not looked at. See [ApplyResources].
	Left []string

	// Nothing is the files that declare no row.
	Nothing []string

	// Rows is each row the run looked at, in the order of the files: what
	// `resources apply` prints a line of.
	Rows []AppliedRow
}

// AppliedRow is one row a run looked at: what it did with it (`added`,
// `changed`, `same` or `left`), its kind and name, and for a row changed, the
// keys that change, by the names the file writes them.
type AppliedRow struct {
	Was    string
	Kind   string
	Name   string
	Fields []string

	// Unasked is, in a dry run, what was not asked of the row because only
	// the writes before it could answer it, and why; empty where everything
	// the run asks was asked. See [ApplyResources].
	Unasked string
}

// ReadResources reads the files named, in order, and refuses what nothing
// reads.
//
// **Strictly, as the configuration file is read**: a key the file's top level
// does not hold, and a key the entry's kind does not read -- one another kind
// reads among them -- is refused by the file, where it is in it and its name.
// It was a plain `yaml.Unmarshal` into one struct for every kind, so a file
// whose one key was `resource:` declared nothing and said nothing, `clientId`
// was passed over and `client_id` then refused as empty, and `routes` on a
// `Host` was taken and dropped. A file is what a deployment is stood up from,
// and a word in it that is read as nothing is a row somebody will look for.
//
// And what a run would stop at half way is refused here, before anything is
// opened: a `kind` this does not apply ([checkResources]).
//
// A file that declares nothing is not refused -- one may be emptied on
// purpose -- and is handed on as one, for [ApplyResources] to say.
func ReadResources(paths []string) ([]Resource, error) {
	out := []Resource{}
	for _, p := range paths {
		rs, err := readResourceFile(p)
		if err != nil {
			return nil, fmt.Errorf("resources: %w", err)
		}
		if len(rs) == 0 {
			out = append(out, Resource{From: p, nothing: true})
		}
		out = append(out, rs...)
	}
	if err := checkResources(out); err != nil {
		return nil, err
	}

	return out, nil
}

// kindsRead is the keys each kind reads, as the file writes them; a key whose
// value is not nil is a block, and these are the keys it reads.
//
// [Resource] is one struct for all kinds, so what decodes into it cannot say
// which kind a key is of. This does, and is the one list of it: a key a kind
// is given here and not read by its apply would be one more word taken and
// dropped.
var kindsRead = map[string]keysRead{
	"Tenant": {
		"kind": nil, "alias": nil, "id": nil, "name": nil, "desc": nil,
		"config": {
			"password": nil, "front_door": nil, "leave": nil, "enrol": nil, "routed_only": nil, "second_factor": nil, "recovery_codes": nil, "recovery_link": nil,
			"profile": {
				"default_provider": nil, "personal_types": nil,
				"enforced": profileRuleKeys,
			},
		},
	},
	"ProfileProvider": {
		"kind": nil, "tenant": nil, "id": nil, "alias": nil, "name": nil,
		"spec": {"kind": nil, "base": nil, "rules": profileRuleKeys, "slack_secret_ref": nil, "connection": nil},
	},
	"Connection": {
		"kind": nil, "tenant": nil, "name": nil, "desc": nil,
		"issuer": nil, "client_id": nil, "scopes": nil, "secret_ref": nil, "subject_claim": nil, "provisions": nil,
	},
	"Host": {
		"kind": nil, "tenant": nil, "name": nil, "desc": nil,
	},
	"MailDomain": {
		"kind": nil, "tenant": nil, "name": nil, "desc": nil, "routes": nil,
	},
}

// kindsApplied is the kinds in the order a refusal lists them.
var kindsApplied = []string{"Tenant", "Connection", "Host", "MailDomain", "ProfileProvider"}

type keysRead map[string]keysRead

func (k keysRead) String() string {
	return strings.Join(slices.Sorted(maps.Keys(k)), ", ")
}

// readResourceFile is one file's rows, each knowing where in the file it is.
func readResourceFile(p string) ([]Resource, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", p, err)
	}
	f, err := parser.ParseBytes(b, 0)
	if err != nil {
		// A misplaced credential could be in a line beside the mistake.
		return nil, fmt.Errorf("%s: %s", p, yaml.FormatError(err, false, false))
	}

	at := func(n ast.Node, key string, why string, args ...any) error {
		pos := posOf(n)
		return fmt.Errorf("%s:%d:%d: %s: %s", p, pos.Line, pos.Column, key, fmt.Sprintf(why, args...))
	}

	var body ast.Node
	for i, d := range f.Docs {
		if d.Body == nil || isComment(d.Body) {
			continue
		}
		if body != nil {
			return nil, at(d.Body, fmt.Sprintf("document %d", i+1), "a resources file is one document; put its rows under the first one's resources")
		}
		body = d.Body
	}
	if body == nil {
		return nil, nil
	}

	top, ok := pairsOf(body)
	if !ok {
		return nil, at(body, "resources", "want a block whose one key is resources, not %s", body.Type())
	}
	var list ast.Node
	for _, kv := range top {
		k := resourceWord(kv.Key)
		if k != "resources" {
			return nil, at(kv.Key, k, "nothing reads this key; a resources file holds one, resources")
		}
		list = kv.Value
	}
	if list == nil || list.Type() == ast.NullType || isComment(list) {
		return nil, nil
	}
	seq, ok := list.(*ast.SequenceNode)
	if !ok {
		return nil, at(list, "resources", "want a list of rows, not %s", list.Type())
	}

	out := make([]Resource, 0, len(seq.Values))
	for i, n := range seq.Values {
		entry := fmt.Sprintf("resources[%d]", i)
		kvs, ok := pairsOf(n)
		if !ok {
			return nil, at(n, entry, "want a row -- kind and its keys -- not %s", n.Type())
		}

		kind := ""
		var kindAt ast.Node
		for _, kv := range kvs {
			if resourceWord(kv.Key) == "kind" {
				kind, kindAt = resourceWord(kv.Value), kv.Value
			}
		}
		if kindAt == nil || kind == "" {
			return nil, at(n, entry, "says no kind; one of %s", strings.Join(kindsApplied, ", "))
		}
		read, ok := kindsRead[kind]
		if !ok {
			// Named rather than ignored. A `kind` this does not know is a typo
			// or a thing somebody expected to work, and either way a silent
			// skip is the worst answer -- and refused here, it is refused
			// before anything is written.
			return nil, at(kindAt, entry+".kind", "%q is not a kind this applies; one of %s", kind, strings.Join(kindsApplied, ", "))
		}
		if err := readOnly(at, kvs, entry, "a "+kind, read); err != nil {
			return nil, err
		}

		r := Resource{}
		if err := yaml.NodeToValue(n, &r); err != nil {
			return nil, at(n, entry, "%s", yaml.FormatError(err, false, false))
		}

		// Where the file is read, with its name, before anything is opened:
		// the server refuses it too, without the file. And not in roster's
		// own scheme, which names a secret a connection keeps: a file knows
		// no secret, and a reference is how it names one.
		if err := core.ReferencedInAFile(r.SecretRef); err != nil {
			for _, kv := range kvs {
				if resourceWord(kv.Key) == "secret_ref" {
					return nil, at(kv.Key, entry+".secret_ref", "%s", err.Error())
				}
			}
		}
		// A tenant's identifier, where the file says one, as roster prints a
		// tenant's: one of another form is no row the run could make, and the
		// store would say so only at the write, which a dry run stops short of.
		for _, kv := range kvs {
			if resourceWord(kv.Key) != "id" {
				continue
			}
			if r.Kind == "ProfileProvider" {
				if !profileIdentifier(r.Id) {
					return nil, at(kv.Key, entry+".id", "expected a profile provider UUID")
				}
			} else if !tenantIdentifier(r.Id) {
				return nil, at(kv.Key, entry+".id", "%q is not a tenant's identifier; "+
					"write one as roster prints a tenant's, or leave id out for roster to make one", r.Id)
			}
		}
		pos := posOf(n)
		r.From, r.line, r.col = p, pos.Line, pos.Column
		out = append(out, r)
	}

	return out, nil
}

// tenantIdentifier is whether `v` is a tenant's identifier written as roster
// writes one: an identifier roster makes, of a tenant, and not the nil one.
func tenantIdentifier(v string) bool {
	id, err := pdid.Parse(v)

	return err == nil && !id.IsZero() && id.Domain() == pd.TenantDomain && id.String() == v
}

// readOnly refuses a key `read` does not hold, under `key`, and looks into each
// block it does.
func readOnly(at func(ast.Node, string, string, ...any) error, kvs []*ast.MappingValueNode, key, whose string, read keysRead) error {
	for _, kv := range kvs {
		k := resourceWord(kv.Key)
		sub, ok := read[k]
		if !ok {
			// Reject retired settings before decoding a row. The old Slack
			// setting may contain a credential, so never echo its value.
			if strings.HasSuffix(key, ".config.profile") && (k == "fill" || k == "slack" || k == "slack_secret_ref") {
				return at(kv.Key, key+"."+k, "remove this setting. Blank profile fields are initialized once. "+
					"For Slack, declare a shared ProfileProvider with the deployment's env:NAME reference in spec.slack_secret_ref "+
					"and select its UUID in config.profile.default_provider")
			}
			if strings.HasSuffix(key, ".spec") && k == "slack_provider" {
				return at(kv.Key, key+"."+k, "only personal providers can select a shared Slack source. Declare a shared ProfileProvider with spec.slack_secret_ref set to env:NAME")
			}
			return at(kv.Key, key+"."+k, "%s does not read this key; it reads %s", whose, read)
		}
		if sub == nil || kv.Value == nil || kv.Value.Type() == ast.NullType {
			continue
		}
		if item, list := sub["[]"]; list {
			seq, ok := kv.Value.(*ast.SequenceNode)
			if !ok {
				return at(kv.Value, key+"."+k, "want a list of rules")
			}
			for i, node := range seq.Values {
				field := fmt.Sprintf("%s.%s[%d]", key, k, i)
				pairs, ok := pairsOf(node)
				if !ok {
					return at(node, field, "want a rule with %s", item)
				}
				if err := readOnly(at, pairs, field, "a profile rule", item); err != nil {
					return err
				}
			}
			continue
		}
		inner, ok := pairsOf(kv.Value)
		if !ok {
			return at(kv.Value, key+"."+k, "want a block of %s, not %s", sub, kv.Value.Type())
		}
		if err := readOnly(at, inner, key+"."+k, whose+"'s "+k, sub); err != nil {
			return err
		}
	}

	return nil
}

// pairsOf is a mapping's keys and values, whether it holds one or several: the
// parser hands a mapping of one key over as that one pair.
func pairsOf(n ast.Node) ([]*ast.MappingValueNode, bool) {
	switch v := n.(type) {
	case *ast.MappingNode:
		return v.Values, true
	case *ast.MappingValueNode:
		return []*ast.MappingValueNode{v}, true
	}

	return nil, false
}

// posOf is where a node begins as somebody reading the file sees it: a
// mapping at its first key, where the parser's own token is the colon after it.
func posOf(n ast.Node) *token.Position {
	if kvs, ok := pairsOf(n); ok && len(kvs) > 0 {
		return kvs[0].Key.GetToken().Position
	}

	return n.GetToken().Position
}

// Keys and kinds are compared as YAML values. Rendering a node would keep
// the quotes a serializer put around a string.
func resourceWord(n ast.Node) string {
	if v, ok := n.(*ast.StringNode); ok {
		return v.Value
	}

	return strings.TrimSpace(n.String())
}

func isComment(n ast.Node) bool {
	_, ok := n.(*ast.CommentGroupNode)
	return ok || n.Type() == ast.CommentType
}

// checkResources refuses, before anything is written, what a run would stop
// at half way or apply twice: a kind this does not apply, and two entries
// that declare one row. A file has been refused a kind already as it was
// read, with the line; this is for a caller that hands rows in too.
//
// Two entries of one row were applied in turn, the second over the first: `+`
// and then `~`, and `~` twice at every start after, with a row that is
// whichever came last. Refused naming both, since which is meant is the
// person's to say.
func checkResources(rs []Resource) error {
	seen := map[string]Resource{}
	for _, r := range rs {
		if r.nothing {
			continue
		}
		if _, ok := kindsRead[r.Kind]; !ok {
			return fmt.Errorf("resources: %s: %q is not a kind this applies; one of %s",
				r.where(), r.Kind, strings.Join(kindsApplied, ", "))
		}

		// Two tenants of one identifier: the run would make the first and
		// refuse the second, and a dry run, which makes neither, would promise
		// both. Refused here, before either is written.
		if r.Kind == "Tenant" && r.Id != "" {
			if was, ok := seen["id "+r.Id]; ok {
				return fmt.Errorf("resources: %s: %s %s: %s declares %s for %s, and one identifier is one tenant's; "+
					"take it out of one of them", r.where(), r.Kind, named(r), was.where(), r.Id, named(was))
			}
			seen["id "+r.Id] = r
		}

		if r.Kind == "ProfileProvider" && r.Id != "" {
			if was, ok := seen["id "+r.Id]; ok {
				return r.refused(fmt.Errorf("id: %s declares the same provider UUID", was.where()))
			}
			seen["id "+r.Id] = r
		}

		id := r.Kind + " " + rowOf(r)
		if rowOf(r) == "" {
			// No row to be the same as: the kind's own refusal says what
			// is missing.
			continue
		}
		if was, ok := seen[id]; ok {
			return fmt.Errorf("resources: %s: %s %s: %s declares it too, and two entries declare one row; "+
				"take one of them out", r.where(), r.Kind, named(r), was.where())
		}
		seen[id] = r
	}

	return checkProfileResources(rs, seen)
}

// rowOf is what makes a row one row, by kind: the key its apply finds it by.
// A `Host`'s name is one row across the deployment, and every other kind but
// a `Tenant` is one within its tenant.
func rowOf(r Resource) string {
	switch r.Kind {
	case "Tenant":
		return r.Alias
	case "Host":
		return r.Name
	case "ProfileProvider":
		return r.Tenant + "/" + r.Alias
	}
	if r.Tenant == "" || r.Name == "" {
		return ""
	}

	return r.Tenant + "/" + r.Name
}

// refused is a refusal of `r`, by where it is declared and what it is called
// -- not by an index across every file read, which is no line of any of them.
func (r Resource) refused(err error) error {
	return fmt.Errorf("resources: %s: %s %s: %w", r.where(), r.Kind, named(r), err)
}

// where is where a row is declared, for a refusal to name: its file and line,
// or its kind where a caller handed it in without a file.
func (r Resource) where() string {
	switch {
	case r.From == "":
		return r.Kind
	case r.line == 0:
		return r.From
	}

	return fmt.Sprintf("%s:%d:%d", r.From, r.line, r.col)
}

// ApplyResources writes what the files declared, as the provisioner.
//
// Idempotent by checking: each kind is read, added where it is not there, and
// written over where what the file says differs from the row -- every key the
// file writes, a key left out being empty. So a first run creates, a second
// with the same file writes nothing, and one with a field edited writes that
// row.
//
// `dry` answers what it would do and writes nothing, which is what a person
// wants before a deployment does it for them.
//
// # A dry run says what the run would say
//
// Each row goes the run's own way, through every rule the write is held to,
// and stops short of the write alone ([core.Dry]); so a row the run would
// refuse is refused, in the run's words and with its status, and the rows
// after it are not looked at, as the run does not look at them. It read the
// rows and answered from what it found, and so promised `+` for a row the
// run refused: a connection's name that is no alias, an issuer not written as
// it is compared, a claim the provider does not issue, a tenant's front door
// that is no origin, a host's or a mail domain's name not written as it is
// compared, and any row of a tenant that is not there.
//
// What only a write can answer is said rather than promised: what is asked of
// a tenant an earlier row of the files adds, which is not there yet to be
// asked about; of a connection that provisions where an earlier row moves
// which of the tenant's does, since one of a tenant's does and which is asked
// of the rows as written; and of a mail domain that routes to a connection an
// earlier row adds, which is not there to be found ([AppliedRow.Unasked]).
//
// # A tenant may say its identifier
//
// A deployment made again -- a new instance, or after the compatibility epoch
// moved -- declared its tenant here and had it made under an identifier minted
// then, and whatever keeps roster's tenant by its identifier had to be
// anchored again. `roster tenant add` takes one, but the file is applied
// before anybody can run a command, and what it declares in the tenant needs
// the tenant first. So a `Tenant` may say `id`: where nobody of its alias is
// there it is made under it, and where it is there under it the row is
// applied as any other. A tenant's identifier is not changed, so a file that
// says another one than the tenant of the alias has, or one another tenant
// has, is refused at that row, naming the alias and both; a dry run asks the
// same reads and says the same.
//
// # A tenant that is leaving is left as it is
//
// A file finds its tenant by alias, and looked at nothing else of it. So a
// file that still declared a tenant somebody had closed and destroyed wrote it
// back at the next start -- its name, its settings, a connection and a host,
// onto a row with nobody in it that no sweep visits again -- and once the
// alias was given back, made a second tenant of that name and stopped at the
// host the first one held, which stops `serve` (#279). And a tenant closed at
// the box went on being edited by its file while everybody of it was shut
// out.
//
// A file does not close a tenant and does not bring one back: those are an
// operator's acts, at the box. So what a file declares of a tenant that is
// closed or destroyed -- the tenant, and every row it names that tenant for --
// is not written and not compared, and is answered as [Applied.Left]. It is
// said in the log, as a warning, each time the files are applied, with the
// files to take it out of: a start is not stopped by it, and nobody is left
// to find out a year on that the file still says so. A closed tenant that is
// restored is the file's again at the next start.
func ApplyResources(ctx context.Context, s *Server, rs []Resource, dry bool) (Applied, error) {
	// What a file declares is the deployment's own, and no hook it names is
	// asked about it (`cmd/hook.go`): the file is the deployment saying so.
	ctx = bare.TrustAdmission(ctx)

	out := Applied{}
	if err := checkResources(rs); err != nil {
		return out, err
	}

	// A file that declares nothing is said, once a run, which for `serve` is
	// once a start: it is not wrong -- a file may be emptied on purpose --
	// but one somebody expected a customer of is otherwise found out when the
	// customer is not there. It was said by nothing: `serve` logged its counts
	// only where a file declared something.
	declared := []Resource{}
	for _, r := range rs {
		if !r.nothing {
			declared = append(declared, r)
			continue
		}
		out.Nothing = append(out.Nothing, r.From)
		log.From(ctx).InfoContext(ctx, "resources: a file declares nothing", slog.String("file", r.From))
	}
	rs = declared
	if len(rs) == 0 {
		return out, nil
	}

	as, err := asProvisioner(ctx, s, dry)
	if err != nil {
		return out, err
	}
	if dry {
		as = core.Dry(as)
	}

	// The stack the **admin console** writes a customer through, and for its
	// reason: the provisioner is a holder of the control plane, so a layer
	// whose judgements read the data plane finds it holding nothing --
	// `Granted` looks for its bindings where they are not. That did not matter
	// while a declared tenant was one row; it does now that `Tenant.Add` writes
	// the role that administers it, and granting is refused for anything the
	// granter does not hold.
	at, err := Admin(s)
	if err != nil {
		return out, err
	}

	// Said however the run ends: a file that stops a start further down is
	// read by somebody who should be told this as well.
	leaving := leavers{}
	defer leaving.said(ctx)

	// What a dry run has answered and not written, which what is asked of a
	// row after it reads: the tenants it adds, and their connections, as
	// `alias/name`; and the tenants a connection of which it marks or unmarks
	// as the one that provisions.
	adds, marks := map[string]bool{}, map[string]bool{}
	providers, newProviders := map[string]bool{}, map[string]bool{}
	for _, r := range rs {
		if r.Kind == "ProfileProvider" && r.Id != "" {
			providers[r.Id] = true
		}
	}
	var pending []Resource

	for _, r := range rs {
		// Every kind is one of these: [checkResources] refused any other
		// before anything was written.
		apply := map[string]func(context.Context, app.Server, Resource) (string, []string, error){
			"Tenant":          applyTenant,
			"ProfileProvider": applyProfileProvider,
			"Connection":      applyConnection,
			"Host":            applyHost,
			"MailDomain":      applyMailDomain,
		}[r.Kind]

		// Whose it is, before anything of it is read or written: a tenant
		// that is leaving is not the file's.
		left, err := leaving.left(as, at, r)
		if err != nil {
			return out, r.refused(err)
		}
		if left {
			out.Left = append(out.Left, named(r))
			out.Rows = append(out.Rows, AppliedRow{Was: "left", Kind: r.Kind, Name: named(r)})

			continue
		}

		switch r.Kind {
		case "Tenant":
			r.waitForProfiles = r.needsProfiles(providers)
		case "ProfileProvider":
			r.waitForProfiles = dry && (adds[r.Tenant] || r.needsProfiles(newProviders))
		}
		was, fields, err := apply(as, at, r)
		unasked := ""
		if dry {
			was, unasked, err = leaving.dry(r, was, fields, err, adds, marks)
		}
		if err != nil {
			return out, r.refused(err)
		}

		if r.Kind == "ProfileProvider" && was == "added" && r.Id != "" {
			newProviders[r.Id] = true
		}
		if r.waitForProfiles && was != "same" {
			if dry {
				unasked = "profile references are checked after the declared rows have been written"
			} else {
				r.waitForProfiles = false
				pending = append(pending, r)
			}
		}
		what := named(r)
		switch was {
		case "added":
			out.Added = append(out.Added, what)
		case "changed":
			out.Changed = append(out.Changed, what)
		default:
			out.Same = append(out.Same, what)
		}
		out.Rows = append(out.Rows, AppliedRow{Was: was, Kind: r.Kind, Name: what, Fields: fields, Unasked: unasked})
	}

	for _, r := range pending {
		if _, _, err := applyTenant(as, at, r); err != nil {
			return out, r.refused(err)
		}
	}
	return out, nil
}

// made is what a write answered, with a dry run's write that would have been
// made ([core.ErrDry]) answered as made.
func made(err error) error {
	if errors.Is(err, core.ErrDry) {
		return nil
	}

	return err
}

// dry is what a dry run answers of `r`, once it has been through every rule
// its write is held to and answered `was` and `err`: what the store says of a
// write as well, which the write was stopped short of, and what cannot be
// asked before the writes ahead of it are made ([ApplyResources]).
func (l leavers) dry(r Resource, was string, fields []string, err error, adds, marks map[string]bool) (string, string, error) {
	if r.Kind == "Tenant" {
		if err == nil && was == "added" {
			adds[r.Alias] = true
		}

		return was, "", err
	}

	// A row of a tenant an earlier row adds: the tenant is there when the run
	// writes the row, and not when this asks. What reads it -- a connection
	// that provisions reads its tenant, and the others of it -- answers that
	// it is not there, which the run does not.
	if adds[r.Tenant] {
		if status.Code(err) != codes.NotFound {
			return was, "", err
		}

		return "added", fmt.Sprintf("@%s is added by an earlier row; what is asked of it is asked when the run has written it", r.Tenant), nil
	}

	// A mail domain that routes to a connection an earlier row adds: the
	// connection is there when the run writes the domain, and not when this
	// asks, so the write's refusal of a route to nobody is the run's to ask.
	if r.Kind == "Connection" && err == nil && was == "added" {
		adds[r.Tenant+"/"+r.Name] = true
	}
	if r.Kind == "MailDomain" && status.Code(err) == codes.NotFound && adds[r.Tenant+"/"+r.Routes] {
		return was, fmt.Sprintf("routes to %s, which an earlier row adds; that it is there is asked when the run has written it", r.Routes), nil
	}

	// A connection that provisions, of a tenant one of whose connections an
	// earlier row marks or unmarks: one of a tenant's provisions, and which
	// is asked of the rows as the run has written them.
	moves := r.Kind == "Connection" &&
		(was == "added" && r.Provisions || was == "changed" && slices.Contains(fields, "provisions"))
	if moves {
		if marks[r.Tenant] && (err == nil || status.Code(err) == codes.FailedPrecondition) {
			return was, fmt.Sprintf("an earlier row moves which connection of @%s provisions; "+
				"one of a tenant's does, and which is asked when the run has written that row", r.Tenant), nil
		}
		if err == nil {
			marks[r.Tenant] = true
		}
	}
	if err != nil {
		return was, "", err
	}

	// A tenant that is not there is said by the store, below where the write
	// stopped, in these words: the run's own refusal of the row.
	if v := l[r.Tenant]; v != nil && v.missing != nil {
		return was, "", v.missing
	}

	return was, "", nil
}

// named is what a resource is called in what a run answers: a tenant by its
// alias, and every other kind by its tenant's and its own name -- a host and a
// mail domain as well, which were their name alone and so printed alike and
// said nothing of whose they were.
func named(r Resource) string {
	if r.Kind == "Tenant" {
		return "@" + r.Alias
	}

	if r.Kind == "ProfileProvider" {
		return "@" + r.Tenant + "/" + r.Alias
	}
	return "@" + r.Tenant + "/" + r.Name
}

// leavers is the tenants a run found closed or destroyed, by alias, and what
// the files still declare of each: see [ApplyResources].
type leavers map[string]*leaver

type leaver struct {
	// state is `closed` or `destroyed`, and empty for a tenant that is
	// neither: open, or not there yet.
	state string
	since time.Time

	// What of it the files declare, and which files.
	left  []string
	files []string

	// missing is how the tenant not being there was answered: what the store
	// answers a write into it, which a dry run says for it.
	missing error
}

// left is whether `r` is, or is under, a tenant that is closed or destroyed.
// Asked once of each tenant, through the stack the rest is written through.
func (l leavers) left(ctx context.Context, s app.Server, r Resource) (bool, error) {
	alias := r.Tenant
	if r.Kind == "Tenant" {
		alias = r.Alias
	}
	if alias == "" {
		// Nothing to ask about: the kind's own refusal says what is missing.
		return false, nil
	}

	v, ok := l[alias]
	if !ok {
		v = &leaver{}
		l[alias] = v

		got, err := s.Tenant().Get(ctx, app.TenantGetRequest_builder{
			Ref:    app.TenantRef_builder{Alias: proto.String(alias)}.Build(),
			Select: app.TenantSelect_builder{DateClosed: proto.Bool(true), DateDestroyed: proto.Bool(true)}.Build(),
		}.Build())
		switch {
		case status.Code(err) == codes.NotFound:
			// Nobody of that alias: a tenant the file makes, or a row whose
			// own kind says its tenant is not there.
			v.missing = err
		case err != nil:
			return false, err
		case got.GetDateDestroyed() != nil:
			v.state, v.since = "destroyed", got.GetDateDestroyed().AsTime()
		case got.GetDateClosed() != nil:
			v.state, v.since = "closed", got.GetDateClosed().AsTime()
		}
	}
	if v.state == "" {
		return false, nil
	}

	v.left = append(v.left, named(r))
	if from := r.From; from != "" && !slices.Contains(v.files, from) {
		v.files = append(v.files, from)
	}

	return true, nil
}

// said tells the log about each tenant the files still declare and that is
// leaving, in the order of their aliases: once a run, which for `serve` is
// once a start.
func (l leavers) said(ctx context.Context) {
	for _, alias := range slices.Sorted(maps.Keys(l)) {
		v := l[alias]
		if v.state == "" {
			continue
		}

		what := "resources: a file still declares a tenant that was destroyed. Nothing of it or under it is written, " +
			"and nothing brings it back: take it, and what is declared under it, out of the file"
		if v.state == "closed" {
			what = "resources: a file declares a tenant that is closed. It and what is declared under it are left as they are " +
				"until it is restored (`roster restore`); if it is to go, take them out of the file"
		}
		log.From(ctx).WarnContext(ctx, what,
			slog.String("tenant", "@"+alias),
			slog.String(v.state, v.since.Format(time.RFC3339)),
			slog.Any("files", v.files),
			slog.Any("left", v.left))
	}
}

// asProvisioner is the context every write goes out on: the control plane's
// `provisioner` holder, framed as the actor.
//
// Made here on first run rather than by `init`, because a deployment that has
// already been initialised -- which is every one this is useful to -- would
// otherwise need a second visit to get one.
//
// `frame.Everything` because this writes across every tenant and the wall is
// what it would otherwise be narrowed by. It is `Ungated` either way; what the
// frame buys is the **trail**, which now says which rows a file wrote.
//
// A dry run looks them up and never makes them, nor binds them: it was made
// before `dry` was looked at, so a dry run on a deployment never served with a
// file added the holder and its binding, two lines on the control plane's
// trail, under *nothing was written*. Where they are not there yet the reads
// are framed as nobody, which is what the trail would have named had a dry run
// written anything: the provisioner, made by the run that does.
func asProvisioner(ctx context.Context, s *Server, dry bool) (context.Context, error) {
	if s.Control == nil {
		return nil, errors.New("resources: no control plane, and the provisioner is a holder in it")
	}
	if dry {
		who, err := ControlHolder(ctx, s.Control, Provisioner)
		if status.Code(err) == codes.NotFound {
			who, err = pdid.Nil, nil
		}
		if err != nil {
			return nil, err
		}

		return frame.Into(ctx, frame.New(who, pdid.Nil, frame.Whole()).WithScope(frame.Everything)), nil
	}

	// The same call `roster key add` makes for a service, which is what this
	// is: a row in the control plane's one tenant, made if it is not there.
	who, err := HolderNamed(ctx, s.Control, Provisioner)
	if err != nil {
		return nil, err
	}

	// And holding what it hands out, which is new since `Tenant.Add` began
	// writing the role that administers the tenant it makes: declaring a
	// customer is now granting `/roster.*/*` inside it, and `mayGrant` reads
	// what the **caller** holds. A provisioner bound to nothing could make no
	// tenant at all -- refused at the role, with the tenant rolled back.
	//
	// The control plane's own `everything`, which is the one `roster init`
	// binds its operator to, whichever of the two came first ([allow]). One
	// role and not a second of the provisioner's own, so it holds what an
	// operator holds and no more.
	if err := allowProvisioner(ctx, s.Control, who); err != nil {
		return nil, err
	}

	// `frame.Everything` because this writes across every tenant, and the wall
	// is what would otherwise narrow it. The server is `Ungated` either way;
	// what the frame buys is the **trail**, which now names which rows a file
	// wrote rather than saying they appeared -- and, since the tenant's settings
	// go through `Update`, the scope is also what `mayUpdateDeclared` reads to
	// tell the file's own writer from a caller at a port. This said
	// `frame.Everything` for as long as it existed and passed no scope at all,
	// which nothing noticed while every kind was written with `Patch`.
	return frame.Into(ctx, frame.New(who, pdid.Nil, frame.Whole()).WithScope(frame.Everything)), nil
}

// labelsOf is what a declared row carries: the file it came from, so that a
// refusal from a port can say where the row is written. A row made by a Go
// call rather than a file -- a test, the sandbox -- carries its kind. A
// tenant carries one more ([tenantLabelsOf]).
//
// The labels are the file's as the rest of the row is: written whole, this
// alone, whenever the row is, so that a label written beside it anywhere else
// goes at the next start that writes the row.
func labelsOf(r Resource) map[string]string {
	if r.From == "" {
		return map[string]string{Declared: r.Kind}
	}

	return map[string]string{Declared: r.From}
}

// DeclaredConfig is the label a declared tenant carries beside [Declared]:
// the keys of its `config` the entry says, which are the file's, where the
// keys it leaves out are left as they are and are the tenant's own to write
// (`server/core/tenant.go`, `Update`).
const DeclaredConfig = app.LabelDeclaredConfig

// tenantLabelsOf is what a declared tenant carries: [labelsOf], and which keys
// of `config` the entry says ([DeclaredConfig]). Written every time the row
// is, and the row is written whenever what it records differs from the file,
// so that a key taken out of the file is the tenant's from the next start.
func tenantLabelsOf(r Resource) map[string]string {
	out := labelsOf(r)
	out[DeclaredConfig] = strings.Join(r.Config.said(), ",")

	return out
}

// said is the keys a file's `config:` says, as the file writes them, in the
// order [configDiffers] lists them; none for a `config:` left out.
func (c *Settings) said() []string {
	if c == nil {
		return nil
	}
	out := []string{}
	for _, v := range []struct {
		key  string
		said bool
	}{
		{"password", c.Password != nil},
		{"front_door", c.FrontDoor != nil},
		{"profile.default_provider", c.Profile != nil && c.Profile.DefaultProvider != nil},
		{"profile.personal_types", c.Profile != nil && c.Profile.PersonalTypes != nil},
		{"profile.enforced", c.Profile != nil && c.Profile.Enforced != nil},
		{"leave", c.Leave != nil},
		{"enrol", c.Enrol != nil},
		{"routed_only", c.RoutedOnly != nil},
		{"second_factor", c.SecondFactor != nil},
		{"recovery_codes", c.RecoveryCodes != nil},
		{"recovery_link", c.RecoveryLink != nil},
	} {
		if v.said {
			out = append(out, v.key)
		}
	}

	return out
}

// The resource kinds. Each is the same shape and the shape is the point: a read,
// `Add` where there is nothing, and where the row differs from the file a
// write over it, against the version the read found. So the first run
// creates, the second writes nothing, and one with a field edited writes that
// row, saying which keys change.
//
// What none of them writes twice is the **name**. A `Connection.name` is what
// `Identity.provider` points at, a `Host.name` is what a tenant is resolved
// through and a `MailDomain.name` is what an address is routed by -- so a
// renamed one is a **different resource**, and the old row stays because this
// erases nothing. `Update` on each of these refuses the name for the same
// reason (`proto/ext/app/host_svc.ext.proto` and its neighbours); this is that
// rule arrived at from the other side.

func applyTenant(ctx context.Context, s app.Server, r Resource) (string, []string, error) {
	if r.Alias == "" {
		return "", nil, errors.New("alias")
	}

	// The identifier the file says, which a tenant is made under and is never
	// moved to: whatever keeps the tenant keeps it by its identifier. A file
	// has been held to its form as it was read; this is for a caller that
	// hands rows in too.
	var said pdid.Id
	if r.Id != "" {
		if !tenantIdentifier(r.Id) {
			return "", nil, fmt.Errorf("id: %q is not a tenant's identifier", r.Id)
		}
		said = pdid.MustParse(r.Id)
	}

	if err := r.Config.check(); err != nil {
		return "", nil, err
	}

	got, err := s.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Alias: proto.String(r.Alias)}.Build(),
		Select: app.TenantSelect_builder{All: proto.Bool(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		add := app.TenantAddRequest_builder{
			Alias: r.Alias, Name: r.Name, Desc: r.Desc, Labels: tenantLabelsOf(r),
		}
		if !said.IsZero() {
			// Nobody of the alias, and the identifier may be somebody else's:
			// the tenant it names is not this one under another alias.
			theirs, err := s.Tenant().Get(ctx, app.TenantGetRequest_builder{
				Ref:    app.TenantRef_builder{Id: said.Bytes()}.Build(),
				Select: app.TenantSelect_builder{Alias: proto.Bool(true)}.Build(),
			}.Build())
			switch {
			case err == nil:
				return "", nil, fmt.Errorf("%s is @%s's and the file says it of @%s; %s: "+
					"say one no other tenant has, or take id out", said, theirs.GetAlias(), r.Alias, tenantIdKept)
			case status.Code(err) != codes.NotFound:
				return "", nil, err
			}
			add.Id = said.Bytes()
		}
		if r.Config != nil {
			add.Config = settle(nil, r.Config)
			if r.waitForProfiles {
				p := add.Config.GetProfile()
				p.SetDefaultProvider("")
				p.SetEnforced(nil)
			}
		}
		_, err = s.Tenant().Add(ctx, add.Build())

		return "added", nil, made(err)
	}
	if err != nil {
		return "", nil, err
	}
	if !said.IsZero() && !bytes.Equal(got.GetId(), said.Bytes()) {
		return "", nil, fmt.Errorf("@%s is %s and the file says %s; %s: "+
			"say the one it has, or take id out", r.Alias, pdid.Id(got.GetId()), said, tenantIdKept)
	}

	// The settings as they will be: what the row says, with the fields the
	// file mentions written over it. Compared against the row's own so that a
	// file mentioning nothing, or nothing new, is "same".
	next := settle(got.GetConfig(), r.Config)
	fields := differs(
		"name", got.GetName() != r.Name,
		"desc", got.GetDesc() != r.Desc,
	)
	fields = append(fields, configDiffers(settle(got.GetConfig(), nil), next)...)
	labels := tenantLabelsOf(r)
	// Which keys of `config` the file says is on the row as well, and a row
	// that records other ones than the file says is written, with no key of
	// its own changed: a key taken out of the file, or a row written by a
	// build before the label, which then held every key the file's.
	keys, ok := got.GetLabels()[DeclaredConfig]
	if len(fields) == 0 && declared(got.GetLabels()) && ok && keys == labels[DeclaredConfig] {
		return "same", nil, nil
	}
	if r.waitForProfiles {
		return "changed", fields, nil
	}
	// `Update` and not `Patch`, which the three below use: it is the verb the
	// consoles call, so the one rule about a front door -- an origin and
	// nothing more -- meets a file exactly as it meets a form.
	up := app.TenantUpdateRequest_builder{
		Ref:         app.TenantRef_builder{Id: got.GetId()}.Build(),
		Name:        proto.String(r.Name),
		Desc:        proto.String(r.Desc),
		Labels:      labels,
		DateUpdated: got.GetDateUpdated(),
	}
	if r.Config != nil {
		up.Config = next
	}
	_, err = s.Tenant().Update(ctx, up.Build())

	return "changed", fields, made(err)
}

// tenantIdKept is what a file is told that says, for a tenant, an identifier
// another one has, or another than its own: a tenant's is not changed.
const tenantIdKept = "a tenant's identifier is not changed"

// settle is a tenant's settings with what a file said written over them, as a
// message of its own -- `Update` replaces the settings whole, so what it is
// handed has to carry what the file did not mention as it already is.
//
// # It starts from the row, and not from the keys it knows
//
// It rebuilt the message field by field, and so carried the fields it named
// and dropped every other: a setting added to `TenantConfig` and not taught
// here was erased from every declared tenant at the next start, whatever the
// file said of anything else. So it is the stored message, copied, with the
// keys the file says written over it; a field this does not know is carried
// as the row has it.
func settle(cur *app.TenantConfig, said *Settings) *app.TenantConfig {
	out := app.TenantConfig_builder{}.Build()
	if cur != nil {
		out = proto.Clone(cur).(*app.TenantConfig)
	}
	if said == nil {
		return out
	}

	if said.Password != nil {
		out.SetPassword(*said.Password)
	}
	if said.FrontDoor != nil {
		out.SetFrontDoor(*said.FrontDoor)
	}
	if said.Leave != nil {
		out.SetLeave(*said.Leave)
	}
	if said.RoutedOnly != nil {
		out.SetRoutedOnly(*said.RoutedOnly)
	}
	if said.SecondFactor != nil {
		out.SetSecondFactor(*said.SecondFactor)
	}
	if said.RecoveryCodes != nil {
		out.SetRecoveryCodes(*said.RecoveryCodes)
	}
	if said.RecoveryLink != nil {
		out.SetRecoveryLink(slices.Clone(*said.RecoveryLink))
	}
	if said.Enrol != nil {
		// Held to the four words before anything was written ([Settings.check]).
		out.SetEnrol(enrolWords[*said.Enrol])
	}
	if p := said.Profile; p != nil {
		profile := app.TenantProfile_builder{}.Build()
		if out.HasProfile() {
			profile = out.GetProfile()
		}
		if p.DefaultProvider != nil {
			profile.SetDefaultProvider(*p.DefaultProvider)
		}
		if p.PersonalTypes != nil {
			profile.SetPersonalTypes(slices.Clone(*p.PersonalTypes))
		}
		if p.Enforced != nil {
			profile.SetEnforced(profileRules(*p.Enforced))
		}

		// Absent rather than empty when there is nothing in it, so a tenant
		// that never mentioned a profile reads as one that never did.
		if proto.Size(profile) == 0 {
			out.ClearProfile()
		} else {
			out.SetProfile(profile)
		}
	}

	return out
}

// enrolWords is `config.enrol` as a file writes it: the words `login.enrol`
// takes (`arrives.ParseEnrol`), and no word for unset -- a file that leaves
// the key out leaves the setting as it is.
var enrolWords = map[string]app.TenantEnrol{
	"invited":   app.TenantEnrol_TENANT_ENROL_INVITED,
	"expected":  app.TenantEnrol_TENANT_ENROL_EXPECTED,
	"domains":   app.TenantEnrol_TENANT_ENROL_DOMAINS,
	"enrolling": app.TenantEnrol_TENANT_ENROL_ENROLLING,
}

// check refuses what a file says of a setting that no write could carry.
func (c *Settings) check() error {
	if c == nil || c.Enrol == nil {
		return nil
	}
	if _, ok := enrolWords[*c.Enrol]; !ok {
		return fmt.Errorf("config.enrol: %q is not one of invited, expected, domains, enrolling", *c.Enrol)
	}

	return nil
}

func applyConnection(ctx context.Context, s app.Server, r Resource) (string, []string, error) {
	at, err := tenantRef(ctx, s, r)
	if err != nil {
		return "", nil, err
	}

	got, err := s.Connection().Get(ctx, app.ConnectionGetRequest_builder{
		Ref: app.ConnectionRef_builder{
			At: app.ConnectionRefByAt_builder{Tenant: at, Name: proto.String(r.Name)}.Build(),
		}.Build(),
		Select: app.ConnectionSelect_builder{All: proto.Bool(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		add := r.add(at, labelsOf(r))
		add.SetProvisions(r.Provisions)
		_, err = s.Connection().Add(ctx, add)

		return "added", nil, made(err)
	}
	if err != nil {
		return "", nil, err
	}
	fields := differs(
		"desc", got.GetDesc() != r.Desc,
		"issuer", got.GetIssuer() != r.Issuer,
		"client_id", got.GetClientId() != r.ClientId,
		"scopes", !same(got.GetScopes(), r.Scopes),
		"secret_ref", got.GetSecretRef() != r.SecretRef,
		"subject_claim", got.GetSubjectClaim() != r.SubjectClaim,
		"provisions", got.GetProvisions() != r.Provisions,
	)
	if len(fields) == 0 && declared(got.GetLabels()) {
		return "same", nil, nil
	}
	v, err := s.Connection().Patch(ctx, app.ConnectionPatchRequest_builder{
		Ref:          app.ConnectionRef_builder{Id: got.GetId()}.Build(),
		Desc:         proto.String(r.Desc),
		Issuer:       proto.String(r.Issuer),
		ClientId:     proto.String(r.ClientId),
		Scopes:       r.Scopes,
		SecretRef:    proto.String(r.SecretRef),
		SubjectClaim: proto.String(r.SubjectClaim),
		Provisions:   proto.Bool(r.Provisions),
		Labels:       labelsOf(r),
		DateUpdated:  got.GetDateUpdated(),
	}.Build())
	if err != nil || len(r.Scopes) > 0 || len(got.GetScopes()) == 0 {
		return "changed", fields, made(err)
	}

	// Scopes left out are none, as every other key left out is empty. A list
	// has no presence in `Patch` -- empty there is *not said* -- so the row
	// kept the scopes a file once asked for, was found changed, and was
	// written again at every start. Emptied here, against the version the
	// patch left.
	doc, err := patch.New(string((&app.Connection{}).ProtoReflect().Descriptor().FullName()),
		patch.Target(patch.Name("date_updated")).Test(patch.Msg(
			patch.F(patch.Name("seconds"), patch.Int64(v.GetDateUpdated().GetSeconds())),
			patch.F(patch.Name("nanos"), patch.Int32(v.GetDateUpdated().GetNanos())),
		)),
		patch.Target(patch.Name("scopes")).Assign(patch.List()),
	)
	if err != nil {
		return "", nil, err
	}
	_, err = s.Connection().Apply(ctx, app.ConnectionApplyRequest_builder{
		Ref:   app.ConnectionRef_builder{Id: got.GetId()}.Build(),
		Patch: doc,
	}.Build())

	return "changed", fields, err
}

func applyHost(ctx context.Context, s app.Server, r Resource) (string, []string, error) {
	at, err := tenantRef(ctx, s, r)
	if err != nil {
		return "", nil, err
	}

	got, err := s.Host().Get(ctx, app.HostGetRequest_builder{
		Ref:    app.HostRef_builder{Name: proto.String(r.Name)}.Build(),
		Select: app.HostSelect_builder{All: proto.Bool(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		_, err = s.Host().Add(ctx, app.HostAddRequest_builder{
			Tenant: at, Name: r.Name, Desc: r.Desc, Labels: labelsOf(r),
		}.Build())

		return "added", nil, made(err)
	}
	if err != nil {
		return "", nil, err
	}

	// Whose row it found, which it did not look at: a name is one row across
	// the deployment, so the row of that name may be another tenant's. A file
	// that said a name is contoso's, where it was fabrikam's, applied *changed*
	// with the name still fabrikam's -- and marked fabrikam's row as the
	// file's, which its own tenant then could not erase (#277). A file does not
	// take a name: it is refused, before a dry run says otherwise.
	theirs, err := s.Tenant().Get(ctx, app.TenantGetRequest_builder{Ref: at, Select: app.TenantSelect_builder{}.Build()}.Build())
	if err != nil {
		return "", nil, err
	}
	if !bytes.Equal(got.GetTenant().GetId(), theirs.GetId()) {
		return "", nil, fmt.Errorf("%s is held by another tenant, and a file does not take a name: "+
			"declared for %s here, and their row would have to be erased first", r.Name, r.Tenant)
	}

	fields := differs("desc", got.GetDesc() != r.Desc)
	if len(fields) == 0 && declared(got.GetLabels()) {
		return "same", nil, nil
	}
	_, err = s.Host().Patch(ctx, app.HostPatchRequest_builder{
		Ref:         app.HostRef_builder{Id: got.GetId()}.Build(),
		Desc:        proto.String(r.Desc),
		Labels:      labelsOf(r),
		DateUpdated: got.GetDateUpdated(),
	}.Build())

	return "changed", fields, made(err)
}

func applyMailDomain(ctx context.Context, s app.Server, r Resource) (string, []string, error) {
	at, err := tenantRef(ctx, s, r)
	if err != nil {
		return "", nil, err
	}

	// Where an address at this domain is routed: one of the tenant's own
	// connections, **by name**, and empty routes nowhere -- which is what `Add`
	// already means by an empty one.
	ref := app.MailDomainRef_builder{
		At: app.MailDomainRefByAt_builder{Tenant: at, Name: proto.String(r.Name)}.Build(),
	}.Build()

	got, err := s.MailDomain().Get(ctx, app.MailDomainGetRequest_builder{
		Ref:    ref,
		Select: app.MailDomainSelect_builder{All: proto.Bool(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		_, err = s.MailDomain().Add(ctx, app.MailDomainAddRequest_builder{
			Tenant: at, Name: r.Name, Desc: r.Desc, Provider: r.Routes, Labels: labelsOf(r),
		}.Build())

		return "added", nil, made(err)
	}
	if err != nil {
		return "", nil, err
	}
	fields := differs(
		"desc", got.GetDesc() != r.Desc,
		"routes", got.GetProvider() != r.Routes,
	)
	if len(fields) == 0 && declared(got.GetLabels()) {
		return "same", nil, nil
	}
	_, err = s.MailDomain().Patch(ctx, app.MailDomainPatchRequest_builder{
		Ref:         app.MailDomainRef_builder{Id: got.GetId()}.Build(),
		Desc:        proto.String(r.Desc),
		Provider:    proto.String(r.Routes),
		Labels:      labelsOf(r),
		DateUpdated: got.GetDateUpdated(),
	}.Build())

	return "changed", fields, made(err)
}

// differs is the names, of pairs of a name and whether it changes, that
// change: what a `~` says after it, by the names the file writes them.
func differs(pairs ...any) []string {
	out := []string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1].(bool) {
			out = append(out, pairs[i].(string))
		}
	}

	return out
}

// configDiffers is which of a tenant's settings change, as `config.<key>`.
func configDiffers(was, next *app.TenantConfig) []string {
	return differs(
		"config.password", was.HasPassword() != next.HasPassword() || was.GetPassword() != next.GetPassword(),
		"config.front_door", was.GetFrontDoor() != next.GetFrontDoor(),
		"config.profile.default_provider", was.GetProfile().GetDefaultProvider() != next.GetProfile().GetDefaultProvider(),
		"config.profile.personal_types", !slices.Equal(was.GetProfile().GetPersonalTypes(), next.GetProfile().GetPersonalTypes()),
		"config.profile.enforced", !slices.EqualFunc(was.GetProfile().GetEnforced(), next.GetProfile().GetEnforced(), func(a, b *app.ProfileRule) bool { return proto.Equal(a, b) }),
		"config.leave", was.GetLeave() != next.GetLeave(),
		"config.enrol", was.GetEnrol() != next.GetEnrol(),
		"config.routed_only", was.GetRoutedOnly() != next.GetRoutedOnly(),
		"config.second_factor", was.GetSecondFactor() != next.GetSecondFactor(),
		"config.recovery_codes", was.GetRecoveryCodes() != next.GetRecoveryCodes(),
		"config.recovery_link", !slices.Equal(was.GetRecoveryLink(), next.GetRecoveryLink()),
	)
}

// tenantRef is the customer a resource hangs off, and a refusal when it names
// none: everything but a `Tenant` is inside one, and a resource that forgot to
// say which would otherwise land wherever the first query looked.
func tenantRef(ctx context.Context, s app.Server, r Resource) (*app.TenantRef, error) {
	if r.Tenant == "" {
		return nil, errors.New("tenant")
	}
	if r.Name == "" {
		return nil, errors.New("name")
	}

	return app.TenantRef_builder{Alias: proto.String(r.Tenant)}.Build(), nil
}

// declared is whether a row already carries the label, so that a row somebody
// made by hand and then declared is **changed** rather than reported the same.
func declared(labels map[string]string) bool {
	_, ok := labels[Declared]

	return ok
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}

// allowProvisioner has the provisioner hold the control plane's `everything`,
// and is a no-op on the second run.
//
// The role is [allow]'s to find or write, and it writes it on a control plane
// nobody has run `roster init` on -- which is not only a test or the sandbox:
// `deploy/` starts `serve` first, and its operator comes after (#268).
func allowProvisioner(ctx context.Context, s *Server, who pdid.Id) error {
	t, err := s.Ent.Tenant.Query().First(ctx)
	if err != nil {
		return fmt.Errorf("resources: the control plane has no owner: %w", err)
	}
	if err := allow(ctx, s.Ungated, pdid.Id(t.Id), who); err != nil {
		return fmt.Errorf("resources: what the provisioner holds: %w", err)
	}

	return nil
}
