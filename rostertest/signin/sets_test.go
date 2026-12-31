package signin_test

import (
	"encoding/json"
	"testing"

	"github.com/lesomnus/xli/xlitest"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/payday/pdcmd"

	"github.com/lesomnus/roster/authcmd"
)

func (p *place) withSets(sets map[string][]string, stdin string, args ...string) xlitest.Result {
	p.t.Helper()
	cmd := p.loft(func(a *authcmd.Auth) { a.MethodSets = sets })
	return xlitest.Harness{Cmd: cmd, Ctx: p.t.Context(), Stdin: stdin}.Run(p.t, append([]string{"auth", "login"}, args...)...)
}

func TestNamedMethodsAreExpandedBeforeTheSignIn(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	const list = "/loft.AssetService/List"
	const search = "/loft.AssetService/Search"
	p.e.Bind(t, p.e.Role(t, "staff", get, list, search), p.e.Kim, nil)
	sets := map[string][]string{"read": {get, list}, "find": {list, search}}
	password := p.kim()
	got := p.withSets(sets, password+"\n", "--user", "kim", "--password-file", "-", "--allow", "read", "--allow", "find", "--allow", get)
	x.NoError(got.Err)
	p.quiet(got, password)
	x.Contains(got.Stderr, get+", "+list+", "+search)
	p.introspects(p.client(), get, list, search)
	st, err := p.client().State()
	x.NoError(err)
	x.Equal([]string{get, list, search}, st.Allow)
	x.Equal([]string{get, list}, sets["read"])
}

func TestAMethodSetIsGrantedOnlyInFull(t *testing.T) {
	p := newPlace(t)
	p.e.Bind(t, p.e.Role(t, "staff", get), p.e.Kim, nil)
	got := p.withSets(map[string][]string{"read": {get, "/loft.AssetService/List"}}, p.kim()+"\n", "--user", "kim", "--password-file", "-", "--allow", "read")
	require.ErrorContains(t, got.Err, "more than you hold")
	_, err := p.client().State()
	require.Error(t, err)
}

func TestApprovalKeepsTheMethodsRequestedByTheFirstRun(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.e.Bind(t, p.e.Role(t, "staff", get), p.e.Kim, nil)
	got := p.withSets(map[string][]string{"read": {get}}, "", "--no-wait", "--allow", "read", "--json")
	x.NoError(got.Err)
	var reply struct{ Status, UserCode string }
	x.NoError(json.Unmarshal([]byte(got.Stdout), &reply))
	x.Equal("pending", reply.Status)
	x.Contains(got.Stderr, get)
	p.a.Approve(t, reply.UserCode, p.e.Kim)
	// A later CLI release can have a different set. The person approved
	// the list from the first command.
	got = p.withSets(map[string][]string{"read": {get, "/loft.AssetService/List"}}, "", "--wait", "30")
	x.NoError(got.Err)
	p.introspects(p.client(), get)
}

func TestInvalidMethodSetsStopBeforeAskingForCredentials(t *testing.T) {
	p := newPlace(t)
	sets := map[string][]string{
		"empty": {}, "all": {"/loft.AssetService/*"}, "nested": {"read"}, "broken": {get, "/bad"}, "read": {get},
	}
	for _, bad := range []string{"unknown", "empty", "all", "nested", "broken", ""} {
		got := p.withSets(sets, "", "--allow", "read", "--allow", bad, "--user", "kim", "--password-file", "-")
		require.Equal(t, 2, pdcmd.ExitCode(got.Err), "set %q: %v", bad, got.Err)
		require.ErrorContains(t, got.Err, "--allow")
		require.NotContains(t, got.Stderr, "Password")
	}
}
