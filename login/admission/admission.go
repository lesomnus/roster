// Package admission selects the permission the Login App checks for a
// Hydra client. The grants themselves live in roster.
package admission

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/bearer"
)

// Policy selects a population by stable UUIDs. Omitting Holders includes
// everyone in the tenant, including people who enrol later. Anyone selected
// is denied every client missing from Clients.
type Policy struct {
	Tenant  string   `yaml:"tenant"`
	Holders []string `yaml:"holders"`
	Clients []Client `yaml:"clients"`
}

// Client maps one exact Hydra client ID to a concrete permission at the
// Login App. Roles can grant that permission directly or through a group.
type Client struct {
	ID         string `yaml:"id"`
	Permission string `yaml:"permission"`
}

// Rules is an immutable snapshot of the configuration. Its zero value
// leaves sign-in unchanged.
type Rules struct {
	tenants map[pdid.Id]rule
}

type rule struct {
	holders map[pdid.Id]bool
	clients map[string]string
}

// The wire domains in roster/payday/{tenant,holder}.proto. Login can run
// without the server that registers those domains.
const (
	tenantDomain pdid.Domain = 1
	holderDomain pdid.Domain = 2
)

func validID(id pdid.Id, domain pdid.Domain) bool {
	return id.Domain() == domain && id != pdid.None(domain)
}

// ValidHolder reports whether id can name a holder on the wire. This does
// not establish that the holder exists or belongs to a particular tenant.
func ValidHolder(id pdid.Id) bool {
	return validID(id, holderDomain)
}

func parseID(s string, domain pdid.Domain) (pdid.Id, bool) {
	id, err := pdid.Parse(s)
	return id, err == nil && validID(id, domain) && id.String() == s
}

// ParseTenant reads a tenant identifier in the canonical form required by
// both login.admission and the command that prints the nominee's role.
func ParseTenant(s string) (pdid.Id, bool) {
	return parseID(s, tenantDomain)
}

func validClientID(id string) bool {
	return id != "" && utf8.ValidString(id) && !strings.ContainsFunc(id, func(r rune) bool {
		return r == '*' || unicode.IsSpace(r) || !unicode.IsPrint(r)
	})
}

// Compile validates a complete login.admission list. Omission disables the
// check. An explicit empty list or holder selection is a configuration error
// because it would silently leave everyone unrestricted.
func Compile(policies []Policy) (Rules, error) {
	if policies == nil {
		return Rules{}, nil
	}
	if len(policies) == 0 {
		return Rules{}, errors.New("login.admission: empty list, omit to disable")
	}
	rules := Rules{tenants: make(map[pdid.Id]rule, len(policies))}
	seen := make(map[pdid.Id]bool)
	for i, policy := range policies {
		path := fmt.Sprintf("login.admission[%d]", i)
		tenant, ok := ParseTenant(policy.Tenant)
		if !ok {
			return Rules{}, fmt.Errorf("%s.tenant: expected a canonical tenant UUID", path)
		}
		if _, ok := rules.tenants[tenant]; ok {
			return Rules{}, fmt.Errorf("%s.tenant: duplicate tenant", path)
		}
		r := rule{clients: make(map[string]string, len(policy.Clients))}
		if policy.Holders != nil {
			if len(policy.Holders) == 0 {
				return Rules{}, fmt.Errorf("%s.holders: empty list, omit to include the whole tenant", path)
			}
			r.holders = make(map[pdid.Id]bool, len(policy.Holders))
			for j, value := range policy.Holders {
				holder, ok := parseID(value, holderDomain)
				if !ok {
					return Rules{}, fmt.Errorf("%s.holders[%d]: expected a canonical holder UUID", path, j)
				}
				if seen[holder] {
					return Rules{}, fmt.Errorf("%s.holders[%d]: duplicate holder", path, j)
				}
				seen[holder] = true
				r.holders[holder] = true
			}
		}
		for j, c := range policy.Clients {
			if !validClientID(c.ID) {
				return Rules{}, fmt.Errorf("%s.clients[%d].id: expected an exact client ID without whitespace, control characters or wildcards", path, j)
			}
			if _, ok := r.clients[c.ID]; ok {
				return Rules{}, fmt.Errorf("%s.clients[%d].id: duplicate client", path, j)
			}
			if !bearer.ValidPermission(c.Permission) {
				return Rules{}, fmt.Errorf("%s.clients[%d].permission: expected an exact /package.Service/Method", path, j)
			}
			r.clients[c.ID] = c.Permission
		}
		rules.tenants[tenant] = r
	}
	return rules, nil
}

// Enabled reports whether the tenant has a policy, including a denial of
// all clients for the selected holders.
func (r Rules) Enabled(tenant pdid.Id) bool {
	_, ok := r.tenants[tenant]
	return ok
}

// NeedsReaches reports whether the Login App needs the permission to look
// up grants in this tenant.
func (r Rules) NeedsReaches(tenant pdid.Id) bool {
	return len(r.tenants[tenant].clients) > 0
}

func (r Rules) selectHolder(tenant, holder pdid.Id) (rule, bool) {
	p, ok := r.tenants[tenant]
	return p, ok && (p.holders == nil || p.holders[holder])
}

// Required reports what to check for an authenticated holder. A restricted
// holder with no matching permission must be denied.
func (r Rules) Required(tenant, holder pdid.Id, client string) (permission string, restricted bool) {
	p, ok := r.selectHolder(tenant, holder)
	if !ok {
		return "", false
	}
	return p.clients[client], true
}

// Clients returns a copy of the selected holder's mappings in client ID
// order. It returns nil for an unrestricted holder.
func (r Rules) Clients(tenant, holder pdid.Id) []Client {
	p, ok := r.selectHolder(tenant, holder)
	if !ok {
		return nil
	}
	clients := make([]Client, 0, len(p.clients))
	for id, permission := range p.clients {
		clients = append(clients, Client{ID: id, Permission: permission})
	}
	slices.SortFunc(clients, func(a, b Client) int { return strings.Compare(a.ID, b.ID) })
	return clients
}
