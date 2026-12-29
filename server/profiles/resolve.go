package profiles

import (
	"bytes"
	"errors"
	"maps"
	"strings"

	"github.com/lesomnus/roster/rstr"
)

var fields = []string{"display_name", "portrait", "time_zone", "locale", "department", "title", "employee_no"}

// Current uses the saved choice. Losing the selected provider restores the
// tenant default without changing the holder's choice or editable fields.
func (c Catalog) Current(holder *rstr.Holder, sources []*rstr.ProfileSource) (*rstr.EffectiveProfile, error) {
	return c.resolve(holder, sources, holder.GetProfileProvider(), true)
}

// Resolve previews an explicit choice. Empty previews the tenant default,
// independently of what the holder has saved.
func (c Catalog) Resolve(holder *rstr.Holder, sources []*rstr.ProfileSource, choice string) (*rstr.EffectiveProfile, error) {
	return c.resolve(holder, sources, choice, false)
}

// Each field travels with its original source through any number of
// compositions. A stored portrait has a source even without a picture URL.
type value struct{ text, source string }
type profile map[string]value

type values interface {
	GetDisplayName() string
	GetPicture() string
	GetTimeZone() string
	GetLocale() string
	GetDepartment() string
	GetTitle() string
	GetEmployeeNo() string
}

func read(source string, p values) profile {
	out := profile{}
	for field, text := range map[string]string{
		"display_name": p.GetDisplayName(), "portrait": p.GetPicture(),
		"time_zone": p.GetTimeZone(), "locale": p.GetLocale(), "department": p.GetDepartment(),
		"title": p.GetTitle(), "employee_no": p.GetEmployeeNo(),
	} {
		if text != "" && (source == local || strings.TrimSpace(text) != "") {
			out[field] = value{text, source}
		}
	}
	return out
}

func original(h *rstr.Holder) profile {
	p := read(local, h.GetProfile())
	if p["display_name"].source == "" && h.GetName() != "" {
		p["display_name"] = value{h.GetName(), local}
	}
	if len(h.GetPortrait().GetVariants()) > 0 {
		p["portrait"] = value{source: local}
	}
	return p
}

// Read only observations of this holder. The catalog supplies the
// definition and its owner. A stale observation cannot restore a provider.
func (g *graph) snapshots(h *rstr.Holder, sources []*rstr.ProfileSource) (map[string]profile, error) {
	tenant := h.GetTenant().GetId()
	all := map[string]profile{local: original(h)}
	for _, s := range sources {
		if s.GetDateErased() != nil {
			continue
		}
		key := id(s.GetProvider().GetId())
		if key == "" || !bytes.Equal(s.GetHolder().GetId(), h.GetId()) || !bytes.Equal(s.GetTenantId(), tenant) {
			return nil, errScope
		}
		for _, edge := range []*rstr.Tenant{s.GetHolder().GetTenant(), s.GetProvider().GetTenant()} {
			if edge != nil && !bytes.Equal(edge.GetId(), tenant) {
				return nil, errScope
			}
		}
		p := g.providers[key]
		if p == nil || p.GetSpec().GetKind() == "composed" {
			continue
		}
		if owner := p.GetOwner(); owner != nil && !bytes.Equal(owner.GetId(), h.GetId()) {
			return nil, errScope
		}
		if !g.available(key, h.GetId()) {
			continue
		}
		if _, duplicate := all[key]; duplicate {
			return nil, errors.New("duplicate profile source for this holder and provider")
		}
		all[key] = read(key, s.GetValues())
	}
	return all, nil
}

func first(all map[string]profile, rule *rstr.ProfileRule) (value, bool) {
	for _, key := range rule.GetProviders() {
		if v, ok := all[key][rule.GetField()]; ok {
			return v, true
		}
	}
	return value{}, false
}

func (c Catalog) resolve(h *rstr.Holder, sources []*rstr.ProfileSource, choice string, stored bool) (*rstr.EffectiveProfile, error) {
	g, selected, err := c.selection(h, choice, stored)
	if err != nil {
		return nil, err
	}
	all, err := g.snapshots(h, sources)
	if err != nil {
		return nil, err
	}

	// Evaluate each composition exactly once. Keep missing values missing
	// here so that a later candidate in the caller's list still gets a turn.
	for _, key := range g.ordered {
		spec := g.providers[key].GetSpec()
		if spec.GetKind() != "composed" || !g.available(key, h.GetId()) {
			continue
		}
		base := spec.GetBase()
		if base == "default" {
			base = g.fallback
		}
		out := profile{}
		maps.Copy(out, all[base])
		for _, rule := range spec.GetRules() {
			if v, ok := first(all, rule); ok {
				out[rule.GetField()] = v
			}
		}
		all[key] = out
	}

	// Only the tenant chooses where organization fields come from.
	// Explicitly choosing local also keeps an empty personal field empty.
	out := maps.Clone(all[local])
	for f, v := range all[g.fallback] {
		if selected != local || organization(f) {
			out[f] = v
		}
	}
	for f, v := range all[selected] {
		if !organization(f) {
			out[f] = v
		}
	}
	for _, rule := range c.Policy.GetEnforced() {
		// An enforced list that runs out may use the stored value, never
		// the holder's preferred replacement for that field.
		f := rule.GetField()
		v, ok := first(all, rule)
		if !ok {
			v = all[local][f]
		}
		out[f] = v
	}

	origins := make(map[string]string, len(out))
	for f, v := range out {
		if v.source != "" {
			origins[f] = v.source
		}
	}
	return rstr.EffectiveProfile_builder{
		Provider: selected,
		Sources:  origins,
		Values: rstr.ProfileValues_builder{
			DisplayName: out["display_name"].text,
			Picture:     out["portrait"].text,
			TimeZone:    out["time_zone"].text,
			Locale:      out["locale"].text,
			Title:       out["title"].text,
			Department:  out["department"].text,
			EmployeeNo:  out["employee_no"].text,
		}.Build(),
	}.Build(), nil
}
