package relying_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/server/keys"
)

// Issue the test delegation through the same writer the account app and
// DelegationService.Exchange use. Introspection runs over the real listener.
func (v *terminal) delegation(t *testing.T, who, to pdid.Id) (string, []byte, time.Time) {
	t.Helper()
	raw, row, err := keys.Delegate(t.Context(), v.e.Server.Ungated, keys.Delegated{Holder: who, Issuer: to.Bytes(), Methods: []string{reads}, For: time.Minute})
	require.NoError(t, err)
	return raw, row.GetId(), row.GetDateExpired().AsTime()
}

func TestAnApiOptsIntoDelegationsForThisApp(t *testing.T) {
	x := require.New(t)
	counter := new(countTokens)
	v := newTerminal(t, counter.observe, func(c *relying.ApiConfig) { c.Delegations = true })
	key := v.e.SignInFor(t, v.e.Kim)
	signed, err := v.call(key)
	x.NoError(err)
	x.True(signed.SignIn)
	x.True(signed.Grant.AnyAction())

	token, credential, end := v.delegation(t, v.e.Kim, v.e.App)
	counter.n.Store(0)
	for range 2 {
		id, err := v.call(token)
		x.NoError(err)
		x.Equal(v.e.Kim.String(), id.Id)
		x.Equal(v.e.Acme.String(), id.TenantId)
		x.Equal(credential, id.CredentialId)
		x.Equal(auth.MethodBearer, id.Method)
		x.Equal(end, id.DateExpired)
		x.False(id.SignIn)
		x.True(id.Grant.Allows(reads))
		x.False(id.Grant.Allows(writes))
	}
	x.EqualValues(2, counter.n.Load(), "the receiver is checked for each delivery")
	x.NoError(keys.Undelegate(t.Context(), v.e.Server.Ungated, token, v.e.App))
	code, reason := v.told(token)
	x.Equal(codes.Unauthenticated, code)
	x.Equal("payday UNKNOWN_TOKEN", reason)
	_, err = v.call(key)
	x.NoError(err)
	x.EqualValues(3, counter.n.Load(), "the sign-in key uses a separate cache")
}

func TestDelegationChecksUseTheCurrentAppAndStanding(t *testing.T) {
	x := require.New(t)
	v := newTerminal(t, func(c *relying.ApiConfig) {
		c.Delegations = true
		c.Issuer, c.Audience, c.ClientIDs = "", "", nil
	})
	other := v.e.Person(t, v.e.Acme, "other-app")
	elsewhere, _, _ := v.delegation(t, v.e.Kim, other)
	code, reason := v.told(elsewhere)
	x.Equal(codes.Unauthenticated, code)
	x.Equal("payday UNKNOWN_TOKEN", reason)
	token, _, end := v.delegation(t, v.e.Kim, v.e.App)
	_, err := v.call(token)
	x.NoError(err)
	v.now = end
	code, _ = v.told(token)
	x.Equal(codes.Unauthenticated, code, "the consumer observes expiry even before the server's clock")
	v.now = time.Now()
	v.conn.away.Store(true)
	code, _ = v.told(token)
	x.Equal(codes.Unavailable, code)
	v.conn.away.Store(false)
	v.e.Suspend(t, v.e.Kim)
	code, _ = v.told(token)
	x.Equal(codes.Unauthenticated, code)
}

func TestADelegationNeedsOptInEvenWhenItIsForTheApp(t *testing.T) {
	counter := new(countTokens)
	v := newTerminal(t, counter.observe)
	token, _, _ := v.delegation(t, v.e.Kim, v.e.App)
	code, _ := v.told(token)
	require.Equal(t, codes.Unauthenticated, code)
	require.Zero(t, counter.n.Load())
}
