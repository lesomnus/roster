// Package profiles resolves presentation fields from one tenant's definitions
// and a holder's current snapshots. It neither fetches data nor writes to the
// holder, and the result does not carry any authentication facts.
package profiles

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"uuid"

	"github.com/lesomnus/payday/slug"

	"github.com/lesomnus/roster/rstr"
)

// Catalog contains all shared providers and at least the private providers
// of the holder being read. Use all owners when checking a tenant-wide edit.
type Catalog struct {
	Providers []*rstr.ProfileProvider
	Policy    *rstr.TenantProfile
}

const local = "roster"

var (
	errReference     = errors.New("profile provider must name an available source by UUID or roster")
	errScope         = errors.New("profile data belongs to another tenant or holder")
	errSlackSecret   = errors.New("a shared Slack provider requires slack_secret_ref in env:NAME form")
	errSlackProvider = errors.New("a personal Slack provider requires slack_provider naming a shared Slack provider in this tenant")
	errManagedSCIM   = errors.New("SCIM profile providers are managed by provisioning connections")
	secretRef        = regexp.MustCompile(`^env:[A-Za-z_][A-Za-z0-9_]*$`)
)

func id(v []byte) string {
	if len(v) != 16 || uuid.UUID(v) == uuid.Nil() {
		return ""
	}
	return uuid.UUID(v).String()
}

func organization(field string) bool {
	return field == "department" || field == "title" || field == "employee_no"
}

// Validate checks a tenant policy and all definitions before a write.
// An inactive personal definition can stay stored when the tenant removes
// a kind. A write to that definition must also check the owner's choice.
func (c Catalog) Validate() error {
	g, err := c.graph(nil, true)
	if err != nil {
		return err
	}
	for _, p := range g.providers {
		if err := g.slackBinding(p); err != nil {
			return err
		}
	}
	return nil
}

// ValidateEdit checks one write against the whole graph. Pass nil when
// removing a definition. An unrelated Slack definition left disconnected
// by an upgrade or retirement can remain until its owner repairs it.
func (c Catalog) ValidateEdit(edited *rstr.ProfileProvider) error {
	return c.ValidateProviderChange(nil, edited)
}

// ValidateProviderChange keeps existing references to an inactive SCIM
// connection in their original fields. They can resume when it is enabled.
func (c Catalog) ValidateProviderChange(was, edited *rstr.ProfileProvider) error {
	if was.GetSpec().GetKind() == "scim" || edited.GetSpec().GetKind() == "scim" {
		return errManagedSCIM
	}
	g, err := c.graph(nil, true)
	if err != nil || edited == nil {
		return err
	}
	if err := g.slackBinding(edited); err != nil {
		return err
	}
	return checkSpec(edited.GetSpec(), edited.HasOwner(), g.fallback,
		g.allowed(edited.GetOwner().GetId(), was.GetSpec().GetBase(), was.GetSpec().GetRules()))
}

// ValidatePolicy refuses new references to a disconnected integration.
func (c Catalog) ValidatePolicy() error {
	return c.ValidatePolicyChange(nil)
}

// ValidatePolicyChange permits an unchanged default or enforced input
// pointing at a paused provisioning connection. A new input must be live.
func (c Catalog) ValidatePolicyChange(was *rstr.TenantProfile) error {
	g, err := c.graph(nil, true)
	if err != nil {
		return err
	}
	return checkPolicy(c.Policy, g.allowed(nil, was.GetDefaultProvider(), was.GetEnforced()))
}

// ValidateChoice checks a preview or a new selection. The empty string
// follows the tenant default. The built-in profile is always available.
func (c Catalog) ValidateChoice(holder *rstr.Holder, choice string) error {
	_, _, err := c.selection(holder, choice, false)
	return err
}

type graph struct {
	providers map[string]*rstr.ProfileProvider
	ordered   []string // dependencies before the compositions that read them
	personal  []string
	fallback  string
}

// A personal Slack provider uses the shared definition for its connection
// only. Each holder still gets a distinct observation tied to their own
// verified address. Only canonical UUIDs are keys of this tenant's graph.
func (g *graph) slackBinding(p *rstr.ProfileProvider) error {
	spec := p.GetSpec()
	if spec.GetKind() != "slack" {
		return nil
	}
	if !p.HasOwner() {
		if !SharedSlack(p) {
			return errSlackSecret
		}
		return nil
	}
	if !SharedSlack(g.providers[spec.GetSlackProvider()]) {
		return errSlackProvider
	}
	return nil
}

// SharedSlack reports whether this is a live Slack integration with its own
// deployment reference. Callers must also check the tenant and provider ID.
func SharedSlack(p *rstr.ProfileProvider) bool {
	s := p.GetSpec()
	return !p.HasOwner() && p.GetDateErased() == nil && !s.GetScimInactive() && s.GetKind() == "slack" && s.GetSlackProvider() == "" &&
		len(s.GetSlackSecretRef()) <= 256 && secretRef.MatchString(s.GetSlackSecretRef())
}

// ActiveSCIM is a live shared definition tied to an immutable connection
// ID. The server separately checks the tenant and the underlying connection.
func ActiveSCIM(p *rstr.ProfileProvider) bool {
	s := p.GetSpec()
	return !p.HasOwner() && p.GetDateErased() == nil && !s.GetScimInactive() && scimSpec(s)
}

func scimSpec(s *rstr.ProfileProviderSpec) bool {
	if s.GetKind() != "scim" || s.GetSlackSecretRef() != "" || s.GetSlackProvider() != "" ||
		s.GetBase() != "" || len(s.GetRules()) != 0 {
		return false
	}
	k, err := uuid.Parse(s.GetConnection())
	return err == nil && k != uuid.Nil() && k.String() == s.GetConnection()
}

func (g *graph) available(ref string, holder []byte) bool {
	if ref == local {
		return true
	}
	p := g.providers[ref]
	return p != nil && !p.GetSpec().GetScimInactive() && g.slackBinding(p) == nil && (p.GetOwner() == nil ||
		bytes.Equal(p.GetOwner().GetId(), holder) && slices.Contains(g.personal, p.GetSpec().GetKind()))
}

// The empty field denotes the base of a composition or the tenant default.
// A retained input must not authorize a new use in a different field.
type visitInput func(field, ref string) error

func (g *graph) allowed(holder []byte, base string, rules []*rstr.ProfileRule) visitInput {
	return func(field, ref string) error {
		if g.available(ref, holder) {
			return nil
		}
		if g.providers[ref].GetSpec().GetScimInactive() {
			if field == "" && base == ref {
				return nil
			}
			for _, r := range rules {
				if r.GetField() == field && slices.Contains(r.GetProviders(), ref) {
					return nil
				}
			}
		}
		return errReference
	}
}

func (c Catalog) selection(h *rstr.Holder, choice string, stored bool) (*graph, string, error) {
	tenant := h.GetTenant().GetId()
	if id(h.GetId()) == "" || id(tenant) == "" {
		return nil, "", errors.New("a holder and tenant are required for a profile")
	}
	g, err := c.graph(tenant, false)
	if err != nil {
		return nil, "", err
	}
	if choice != "" && !g.available(choice, h.GetId()) {
		if !stored {
			return nil, "", errReference
		}
		choice = ""
	}
	if choice == "" {
		choice = g.fallback
	}
	return g, choice, nil
}

// A write needs every reference to resolve. During a read a source can have
// been erased since the policy was saved. Keep its place empty in each list
// so the next source can answer. Never resolve an old reference by alias.
func (c Catalog) graph(tenant []byte, writing bool) (*graph, error) {
	g := &graph{
		providers: make(map[string]*rstr.ProfileProvider, len(c.Providers)),
		personal:  c.Policy.GetPersonalTypes(),
		fallback:  c.Policy.GetDefaultProvider(),
	}
	for _, p := range c.Providers {
		if p.GetDateErased() != nil {
			continue
		}
		key := id(p.GetId())
		if key == "" || g.providers[key] != nil {
			return nil, errors.New("each profile provider needs a distinct UUID")
		}
		if tenant == nil {
			tenant = p.GetTenant().GetId()
		}
		if id(tenant) == "" || !bytes.Equal(tenant, p.GetTenant().GetId()) {
			return nil, errScope
		}
		if owner := p.GetOwner(); owner != nil {
			if id(owner.GetId()) == "" || owner.GetTenant() != nil && !bytes.Equal(owner.GetTenant().GetId(), tenant) {
				return nil, errScope
			}
		}
		g.providers[key] = p
	}
	if g.fallback == "" {
		g.fallback = local
	}

	// A provider is marked false while its dependencies are being visited.
	// Check ownership on every edge, even if the target was visited already.
	done := make(map[string]bool, len(g.providers))
	var visit func(string, []byte) error
	visit = func(key string, owner []byte) error {
		if key == local {
			return nil
		}
		p := g.providers[key]
		if p == nil {
			if u, err := uuid.Parse(key); !writing && err == nil && u != uuid.Nil() && u.String() == key {
				return nil
			}
			return errReference
		}
		private := p.GetOwner().GetId()
		if private != nil && !bytes.Equal(private, owner) {
			return errReference
		}
		if complete, seen := done[key]; seen {
			if !complete {
				return errors.New("profile providers form a cycle")
			}
			return nil
		}
		done[key] = false
		if err := checkSpec(p.GetSpec(), private != nil, g.fallback, func(_, ref string) error {
			return visit(ref, private)
		}); err != nil {
			return err
		}
		done[key] = true
		g.ordered = append(g.ordered, key)
		return nil
	}
	if err := CheckPolicy(c.Policy, func(ref string) error { return visit(ref, nil) }); err != nil {
		return nil, err
	}
	if !g.available(g.fallback, nil) {
		g.fallback = local
	}
	for key, p := range g.providers {
		if err := visit(key, p.GetOwner().GetId()); err != nil {
			return nil, err
		}
	}
	return g, nil
}

// CheckPolicy checks a tenant's allowed personal types and enforced rules.
// visit checks each explicit default or rule input against the shared providers.
func CheckPolicy(policy *rstr.TenantProfile, visit func(string) error) error {
	return checkPolicy(policy, func(_, ref string) error { return visit(ref) })
}

func checkPolicy(policy *rstr.TenantProfile, visit visitInput) error {
	for i, kind := range policy.GetPersonalTypes() {
		switch kind {
		case "slack", "github", "composed":
		default:
			return errors.New("unknown personal profile type")
		}
		if slices.Contains(policy.GetPersonalTypes()[:i], kind) {
			return errors.New("duplicate personal profile type")
		}
	}
	if ref := policy.GetDefaultProvider(); ref != "" {
		if err := visit("", ref); err != nil {
			return fmt.Errorf("default_provider: %w", err)
		}
	}
	if err := checkRules(policy.GetEnforced(), false, visit); err != nil {
		return fmt.Errorf("enforced: %w", err)
	}
	return nil
}

// CheckSharedSpec checks one shared definition for a configuration plan.
// visit validates each explicit reference, including the built-in "roster".
// Use [Catalog.Validate] on the complete graph before applying a plan.
func CheckSharedSpec(s *rstr.ProfileProviderSpec, visit func(string) error) error {
	if s.GetKind() == "scim" {
		return errManagedSCIM
	}
	if s.GetKind() == "slack" && s.GetSlackSecretRef() == "" {
		return errSlackSecret
	}
	return checkSpec(s, false, "", func(_, ref string) error { return visit(ref) })
}

func checkSpec(s *rstr.ProfileProviderSpec, private bool, fallback string, visit visitInput) error {
	if s.GetKind() == "scim" {
		if private || !scimSpec(s) {
			return errors.New("a SCIM profile provider must be shared and name only a connection by canonical UUID")
		}
		return nil
	}
	if s.GetScimInactive() {
		return errManagedSCIM
	}
	if s.GetKind() != "composed" && (s.GetBase() != "" || len(s.GetRules()) != 0) {
		return errors.New("only composed providers can declare a base or rules")
	}
	if ref := s.GetSlackSecretRef(); ref != "" && (private || s.GetKind() != "slack" || len(ref) > 256 || !secretRef.MatchString(ref)) {
		return errors.New("slack_secret_ref requires a shared Slack provider and an env:NAME reference")
	}
	if s.GetSlackProvider() != "" && (!private || s.GetKind() != "slack") {
		return errors.New("only a personal Slack definition can specify slack_provider")
	}
	if connection := s.GetConnection(); connection != "" {
		name, err := slug.ParseAlias(connection)
		if s.GetKind() != "github" || err != nil || name != connection {
			return errors.New("connection requires a GitHub provider and a canonical connection alias")
		}
	}
	switch s.GetKind() {
	case "slack", "github":
		return nil
	case "composed":
		if base := s.GetBase(); base != "" {
			if base == "default" && private {
				base = fallback
			}
			if err := visit("", base); err != nil {
				return err
			}
		}
		return checkRules(s.GetRules(), private, visit)
	default:
		return errors.New("profile provider kind must be slack, github or composed")
	}
}

func checkRules(rules []*rstr.ProfileRule, private bool, visit visitInput) error {
	seen := map[string]bool{}
	for _, rule := range rules {
		field := rule.GetField()
		if !slices.Contains(fields, field) {
			return errors.New("unknown profile field")
		}
		if private && organization(field) {
			return errors.New("personal rules cannot select organization fields")
		}
		if seen[field] || len(rule.GetProviders()) == 0 {
			return fmt.Errorf("%s needs one rule listing at least one provider", field)
		}
		seen[field] = true
		refs := map[string]bool{}
		for _, ref := range rule.GetProviders() {
			if refs[ref] {
				return fmt.Errorf("%s lists a provider twice", field)
			}
			refs[ref] = true
			if err := visit(field, ref); err != nil {
				return fmt.Errorf("%s: %w", field, err)
			}
		}
	}
	return nil
}
