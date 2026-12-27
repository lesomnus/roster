package ldap_test

import (
	"testing"

	goldap "github.com/go-ldap/ldap/v3"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/ldap"
	rstr "github.com/lesomnus/roster/rstr"
)

// The last letter of Νίκος is a final sigma. Both it and σ match Σ.
// A one-level search asks Holder.Search for candidates before applying the
// filter. It must agree with the same filter applied to the entry directly.
func TestACommonNameMatchesInBothSearchScopes(t *testing.T) {
	d := stand(t)
	c := d.serve(t, ldap.BindKey, nil)
	require.NoError(t, c.Bind(kimDN, d.kimKey))
	d.renamed(t, d.kim, rstr.Profile_builder{DisplayName: "Νίκος"}.Build())

	for _, filter := range []string{
		"(cn=Νίκος)", "(cn=ΝΊΚΟΣ)", "(&(uid=kim)(cn=ΝΊΚΟΣ))",
		"(cn=ΝΊ*ΟΣ)", "(cn=*ΚΟΣ)", "(cn=*ΚΟΣ*)",
	} {
		t.Run(filter, func(t *testing.T) {
			for _, scope := range []struct {
				base string
				mode int
			}{{kimDN, goldap.ScopeBaseObject}, {peopleDN, goldap.ScopeSingleLevel}} {
				got := search(t, c, scope.base, scope.mode, filter, "1.1")
				require.Equal(t, []string{kimDN}, dns(got), scope.base)
			}
		})
	}
}
