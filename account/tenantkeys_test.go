package account_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
)

// TestEachTenantKeyAsksAboutItsOwnTenantsNames: an account app holding a
// tenant key per tenant (`account.tenant_keys`) finds which tenant a name is
// by asking with each key until one claims it, so a name of each of its
// tenants resolves, and a name of a tenant it holds no key for resolves to
// nobody.
//
// # What it was
//
// It asked with any one of its keys, which was right while
// `FrontService/WhoseHost` answered every caller about every name. roster
// answers a caller held by a tenant about that tenant's names alone now, so
// asked with contoso's key, fabrikam's name was nobody's, and fabrikam's
// people were told *no operator here serves this name* (right: fabrikam's
// sign-in).
func TestEachTenantKeyAsksAboutItsOwnTenantsNames(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	d := serve(t, account.Invited(), perTenant)

	// A third tenant with a name, which this app holds no key for.
	tn, err := d.ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: "northwind", Name: "Northwind"}.Build())
	x.NoError(err)
	_, err = d.ungated.Host().Add(ctx, rstr.HostAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: tn.GetId()}.Build(), Name: "northwind.test",
	}.Build())
	x.NoError(err)

	for _, tt := range []struct{ name, says string }{
		{"contoso.test", `"alias":"contoso"`},
		{"fabrikam.test", `"alias":"fabrikam"`},
	} {
		code, body := d.browser(t, tt.name).do(t, http.MethodGet, "/providers", "", nil)
		x.Equal(http.StatusOK, code, "%s: %s", tt.name, body)
		x.Contains(body, tt.says, tt.name)
	}

	code, body := d.browser(t, "northwind.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusNotFound, code, "a name of a tenant this app holds no key for was served: %s", body)
}
