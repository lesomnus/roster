package admission_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/login/admission"
)

var (
	acme  = pdid.MustParse("01a1e3ea-730d-8bd1-9e01-13e12bd9722b")
	other = pdid.MustParse("01a1e3ea-730d-8bd1-9e01-13e12bd9722c")
	kim   = pdid.MustParse("01a1e3ea-730d-8bd1-9e02-13e12bd9722d")
	lee   = pdid.MustParse("01a1e3ea-730d-8bd1-9e02-13e12bd9722e")
)

const (
	grafana = "/office.Login/Grafana"
	wiki    = "/office.Login/Wiki"
)

func TestValidHolderRequiresARealHolderIdentifier(t *testing.T) {
	require.True(t, admission.ValidHolder(kim))
	malformed := kim
	malformed[6] = 0x40 // A UUIDv4 with the same domain byte.
	for _, id := range []pdid.Id{pdid.Nil, pdid.None(kim.Domain()), acme, malformed} {
		require.False(t, admission.ValidHolder(id), id.String())
	}
}

func TestOnlySelectedHoldersNeedTheClientsPermission(t *testing.T) {
	x := require.New(t)
	config := []admission.Policy{{
		Tenant:  acme.String(),
		Holders: []string{kim.String()},
		Clients: []admission.Client{
			{ID: "wiki", Permission: wiki},
			{ID: "grafana", Permission: grafana},
		},
	}, {
		Tenant:  other.String(),
		Clients: []admission.Client{{ID: "grafana", Permission: "/another.Login/Allow"}},
	}}
	rules, err := admission.Compile(config)
	x.NoError(err)
	x.True(rules.Enabled(acme))
	x.True(rules.NeedsReaches(acme))

	// Neither the owner's configuration nor a revocation scan can mutate
	// membership or client permissions for requests in flight.
	config[0].Holders[0] = lee.String()
	config[0].Clients[0].Permission = grafana
	clients := rules.Clients(acme, kim)
	x.Equal([]admission.Client{
		{ID: "grafana", Permission: grafana},
		{ID: "wiki", Permission: wiki},
	}, clients)
	clients[0].Permission = wiki
	x.Nil(rules.Clients(acme, lee))

	check := func(tenant, holder pdid.Id, client, want string, restricted bool) {
		t.Helper()
		got, selected := rules.Required(tenant, holder, client)
		x.Equal(restricted, selected, client)
		x.Equal(want, got, client)
	}
	check(acme, kim, "grafana", grafana, true)
	check(acme, kim, "wiki", wiki, true)
	for _, missing := range []string{"", "Grafana", "grafana ", "unknown"} {
		check(acme, kim, missing, "", true)
	}
	check(acme, lee, "grafana", "", false)
	check(acme, lee, "unknown", "", false)
	check(pdid.New(acme.Domain()), kim, "grafana", "", false)
	// Omitting holders covers even a new account. A client ID may name a
	// different permission in that tenant.
	who := pdid.New(kim.Domain())
	check(other, who, "grafana", "/another.Login/Allow", true)
	check(other, who, "wiki", "", true)
}

func TestOmittingPoliciesAndOmittingClientsHaveDifferentEffects(t *testing.T) {
	x := require.New(t)
	disabled, err := admission.Compile(nil)
	x.NoError(err)
	x.Equal(admission.Rules{}, disabled)
	x.False(disabled.Enabled(acme))
	x.False(disabled.NeedsReaches(acme))
	p, restricted := disabled.Required(acme, kim, "grafana")
	x.False(restricted)
	x.Empty(p)
	x.Nil(disabled.Clients(acme, kim))

	for _, clients := range [][]admission.Client{nil, {}} {
		rules, err := admission.Compile([]admission.Policy{{Tenant: acme.String(), Clients: clients}})
		x.NoError(err)
		x.True(rules.Enabled(acme))
		x.False(rules.NeedsReaches(acme))
		x.False(rules.Enabled(other))
		p, restricted := rules.Required(acme, kim, "grafana")
		x.True(restricted)
		x.Empty(p)
		x.Equal([]admission.Client{}, rules.Clients(acme, kim))
	}
}

func TestCompileRejectsAmbiguousOrMalformedPolicies(t *testing.T) {
	reject := func(path string, policies ...admission.Policy) {
		t.Helper()
		got, err := admission.Compile(policies)
		require.ErrorContains(t, err, "login.admission"+path)
		require.Equal(t, admission.Rules{}, got)
	}
	reject(":", []admission.Policy{}...)
	first := admission.Policy{Tenant: acme.String(), Holders: []string{kim.String()}}
	reject("[1].tenant", first, first)
	reject("[0].holders:", admission.Policy{Tenant: acme.String(), Holders: []string{}})
	reject("[0].holders[1]", admission.Policy{Tenant: acme.String(), Holders: []string{kim.String(), kim.String()}})
	reject("[1].holders[0]", first, admission.Policy{Tenant: other.String(), Holders: []string{kim.String()}})
	for _, tenant := range []string{"", "acme", kim.String(), pdid.Nil.String(), pdid.None(acme.Domain()).String(), strings.ToUpper(acme.String())} {
		reject("[0].tenant", admission.Policy{Tenant: tenant})
	}
	for _, holder := range []string{"", "kim", acme.String(), pdid.Nil.String(), pdid.None(kim.Domain()).String(), kim.String() + " "} {
		reject("[0].holders[0]", admission.Policy{Tenant: acme.String(), Holders: []string{holder}})
	}

	valid := admission.Client{ID: "grafana", Permission: grafana}
	for _, client := range []string{"", "grafana", "*", "with space", "wiki\n", "\u200b", "broken\x00", "\xff"} {
		reject("[0].clients[1].id", admission.Policy{Tenant: acme.String(), Clients: []admission.Client{
			valid, {ID: client, Permission: wiki},
		}})
	}
	for _, permission := range []string{"", "/office.Login/*", "/Login/Wiki", "wiki", wiki + " "} {
		reject("[0].clients[0].permission", admission.Policy{Tenant: acme.String(), Clients: []admission.Client{
			{ID: "wiki", Permission: permission},
		}})
	}
}
