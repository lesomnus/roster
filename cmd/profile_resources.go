package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/slug"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/profiles"
)

// ProfileSpec is the spec of a shared provider in a resources file.
// Provider references in compositions and policies are stable UUIDs.
// The alias only names the resource being reconciled.
type ProfileSpec struct {
	Kind           string        `yaml:"kind"`
	Base           string        `yaml:"base"`
	Rules          []ProfileRule `yaml:"rules"`
	SlackSecretRef string        `yaml:"slack_secret_ref"`
	Connection     string        `yaml:"connection"`
}

type ProfileRule struct {
	Field     string   `yaml:"field"`
	Providers []string `yaml:"providers"`
}

var profileRuleKeys = keysRead{"[]": {"field": nil, "providers": nil}}

func profileRules(rules []ProfileRule) []*app.ProfileRule {
	var out []*app.ProfileRule
	for _, rule := range rules {
		out = append(out, app.ProfileRule_builder{Field: rule.Field, Providers: slices.Clone(rule.Providers)}.Build())
	}
	return out
}

func (s *ProfileSpec) message() *app.ProfileProviderSpec {
	return app.ProfileProviderSpec_builder{
		Kind: s.Kind, Base: s.Base, Rules: profileRules(s.Rules), SlackSecretRef: s.SlackSecretRef, Connection: s.Connection,
	}.Build()
}

func profileIdentifier(v string) bool {
	id, err := pdid.Parse(v)
	return err == nil && !id.IsZero() && id.Domain() == pd.ProfileProviderDomain && id.String() == v
}

// Check references while reading the files. Like a connection and a
// mail domain, a definition must precede a composition which names it.
// A tenant's policy can refer forward because it is applied last.
func checkProfileResources(rs []Resource, seen map[string]Resource) error {
	earlier := map[string]bool{}
	for _, r := range rs {
		at := r.Tenant
		if r.Kind == "Tenant" {
			at = r.Alias
		}
		err := r.checkProfile(func(ref string) error {
			if ref == "roster" {
				return nil
			}
			if !profileIdentifier(ref) {
				return errors.New("expected roster or a profile provider UUID")
			}
			source, declared := seen["id "+ref]
			if !declared {
				// An existing shared definition is checked by the server.
				return nil
			}
			if source.Tenant != at {
				return errors.New("profile provider belongs to another tenant")
			}
			if r.Kind == "ProfileProvider" && !earlier[ref] {
				return errors.New("declare each source before the profile provider that uses it")
			}
			return nil
		})
		if err != nil {
			return r.refused(err)
		}
		if r.Kind == "ProfileProvider" && r.Id != "" {
			earlier[r.Id] = true
		}
	}
	return nil
}

func (r Resource) checkProfile(visit func(string) error) error {
	if r.Kind == "Tenant" && r.Config != nil && r.Config.Profile != nil {
		return profiles.CheckPolicy(settle(nil, r.Config).GetProfile(), visit)
	}
	if r.Kind != "ProfileProvider" {
		return nil
	}
	if r.Tenant == "" {
		return errors.New("tenant")
	}
	if alias, err := slug.ParseAlias(r.Alias); err != nil || alias != r.Alias || alias == "roster" || alias == "default" {
		return errors.New("alias: expected a canonical profile provider alias")
	}
	if r.Id != "" && !profileIdentifier(r.Id) {
		return errors.New("id: expected a profile provider UUID")
	}
	if r.Spec == nil {
		return errors.New("spec: expected a shared profile provider definition")
	}
	return profiles.CheckSharedSpec(r.Spec.message(), visit)
}

func applyProfileProvider(ctx context.Context, s app.Server, r Resource) (string, []string, error) {
	at := app.TenantRef_builder{Alias: proto.String(r.Tenant)}.Build()
	var id []byte
	if r.Id != "" {
		id = pdid.MustParse(r.Id).Bytes()
	}
	spec := r.Spec.message()
	service := s.ProfileProvider()
	got, err := service.Get(ctx, app.ProfileProviderGetRequest_builder{
		Ref:    app.ProfileProviderRef_builder{Slug: app.ProfileProviderRefBySlug_builder{Tenant: at, Alias: proto.String(r.Alias)}.Build()}.Build(),
		Select: app.ProfileProviderSelect_builder{All: proto.Bool(true), Owner: &app.HolderSelect{}}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		// A dry run may not reach the database constraint checking id.
		if id != nil {
			_, err = service.Get(ctx, app.ProfileProviderGetRequest_builder{
				Ref:    app.ProfileProviderRef_builder{Id: id}.Build(),
				Select: &app.ProfileProviderSelect{},
			}.Build())
			if err == nil {
				return "", nil, errors.New("id: already names another profile provider")
			}
			if status.Code(err) != codes.NotFound {
				return "", nil, err
			}
		}
		if !r.waitForProfiles {
			_, err = service.Add(ctx, app.ProfileProviderAddRequest_builder{
				Id: id, Tenant: at, Alias: r.Alias, Name: r.Name, Labels: labelsOf(r), Spec: spec,
			}.Build())
			return "added", nil, made(err)
		}
		return "added", nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	if got.HasOwner() {
		return "", nil, errors.New("a personal profile provider cannot be declared")
	}
	if got.GetSpec().GetKind() == "scim" {
		return "", nil, errors.New("a connection manages this SCIM provider. Change provisions on its Connection row")
	}
	if id != nil && !bytes.Equal(id, got.GetId()) {
		return "", nil, fmt.Errorf("id: %s already has a different profile provider UUID", named(r))
	}
	fields := differs("name", got.GetName() != r.Name, "spec", !proto.Equal(got.GetSpec(), spec))
	if len(fields) == 0 && declared(got.GetLabels()) {
		return "same", nil, nil
	}
	if !r.waitForProfiles {
		_, err = service.Patch(ctx, app.ProfileProviderPatchRequest_builder{
			Ref:  app.ProfileProviderRef_builder{Id: got.GetId()}.Build(),
			Name: proto.String(r.Name), Labels: labelsOf(r), Spec: spec, DateUpdated: got.GetDateUpdated(),
		}.Build())
	}
	return "changed", fields, made(err)
}

// A tenant can select a provider in the same file that creates them both.
// Create the tenant first, then apply the selection after its providers
// exist. An existing tenant keeps its policy until the final update.
func (r Resource) needsProfiles(ids map[string]bool) bool {
	switch r.Kind {
	case "ProfileProvider":
		return ids[r.Spec.Base] || usesProfile(r.Spec.Rules, ids)
	case "Tenant":
		if r.Config == nil || r.Config.Profile == nil {
			return false
		}
		p := r.Config.Profile
		return p.DefaultProvider != nil && ids[*p.DefaultProvider] || p.Enforced != nil && usesProfile(*p.Enforced, ids)
	}
	return false
}

func usesProfile(rules []ProfileRule, ids map[string]bool) bool {
	for _, r := range rules {
		for _, ref := range r.Providers {
			if ids[ref] {
				return true
			}
		}
	}
	return false
}
