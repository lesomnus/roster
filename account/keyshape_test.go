package account_test

import (
	"crypto/rand"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/auth/authsession"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
)

// refusedAtStart is what `account.New` answers `with` told, beside everything
// else it needs: whatever it refuses on the shape of a key, it refuses before
// roster is asked anything, so nothing listens at Roster.
func refusedAtStart(t *testing.T, with func(*account.Config)) error {
	t.Helper()
	seal := make([]byte, authsession.KeySize)
	_, err := rand.Read(seal)
	require.NoError(t, err)
	sealed, err := authsession.NewSealed(seal)
	require.NoError(t, err)

	c := account.Config{
		Roster:   "127.0.0.1:1",
		Connect:  &url.URL{Scheme: "http", Host: "127.0.0.1:1"},
		Insecure: true,
		Sessions: authsession.New(sealed),
	}
	with(&c)
	a, err := account.New(t.Context(), c)
	if err == nil {
		a.Close()
	}

	return err
}

// TestATenantsOwnKeyGivenAsTheDeploymentKeyRefusesTheStart: an `rt_` as Key
// is a tenant's own key where a deployment key belongs. It is refused, in a
// sentence that says where a tenant's own key goes.
func TestATenantsOwnKeyGivenAsTheDeploymentKeyRefusesTheStart(t *testing.T) {
	x := require.New(t)

	err := refusedAtStart(t, func(c *account.Config) { c.Key = rstr.PrefixTenant + "contoso" })
	x.ErrorContains(err, "Keys")
	x.ErrorContains(err, "--tenant-key")
}

// TestAKeyOfKeysThatIsNoTenantKeyRefusesTheStartByItsAlias: each of Keys is a
// tenant's own key, and one that is not is refused naming the tenant it was
// given for, before roster is asked anything.
func TestAKeyOfKeysThatIsNoTenantKeyRefusesTheStartByItsAlias(t *testing.T) {
	x := require.New(t)

	err := refusedAtStart(t, func(c *account.Config) {
		c.Keys = map[string]string{"contoso": rstr.PrefixDeployment + "contoso"}
	})
	x.ErrorContains(err, `account: Keys: the key for "contoso"`)
	x.ErrorContains(err, rstr.PrefixTenant)
}
