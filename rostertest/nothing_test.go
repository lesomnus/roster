package rostertest_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/terminal"
)

// theirs is Kim calling roster as herself: with a key of roster's of her own that
// lists `ApiKeyService/Issue`, which everybody of a tenant holds over what is
// theirs.
func theirs(t *testing.T, e *rostertest.External) context.Context {
	t.Helper()
	v, err := e.Server.Ungated.ApiKey().Issue(t.Context(), rstr.ApiKeyIssueRequest_builder{
		Holder: rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build(), Alias: "hers", Methods: []string{rstr.ApiKeyService_Issue_FullMethodName},
	}.Build())
	require.NoError(t, err)
	as, err := rostertest.Bearer(v.GetToken())(t.Context())
	require.NoError(t, err)

	return as
}

// TestAKeyForAnAppMayAllowNothing: made by its person, who holds nothing at the
// app, with a scope and an end, and answered to the app with both, whose it is,
// and a grant of nothing: no action, and not any.
func TestAKeyForAnAppMayAllowNothing(t *testing.T) {
	allow := rostertest.Allow(pdpb.TokenService_Introspect_FullMethodName)
	ex := rostertest.NewExternal(t, allow)
	em := rostertest.NewEmbedded(t, allow)
	hers, err := em.Roster.As(rostertest.Directory, "kim")(t.Context())
	require.NoError(t, err)

	for name, r := range map[string]struct {
		roster
		kim, app pdid.Id
		hers     context.Context
	}{
		"of its own":      {ex, ex.Kim, ex.App, theirs(t, ex)},
		"in this process": {em, em.Kim, em.App, hers},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			ends := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
			made, err := rstr.NewApiKeyServiceClient(r.Dial(t)).Issue(r.hers, rstr.ApiKeyIssueRequest_builder{
				Holder: rstr.HolderRef_builder{Id: r.kim.Bytes()}.Build(), App: rstr.HolderRef_builder{Id: r.app.Bytes()}.Build(),
				Alias: "ci", Scope: "wiki.example.com", DateExpired: timestamppb.New(ends),
			}.Build())
			x.NoError(err)

			as, err := r.As(t.Context())
			x.NoError(err)
			said, err := pdpb.NewTokenServiceClient(r.Dial(t)).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: made.GetToken()}.Build())
			x.NoError(err)
			x.Equal(r.kim.Bytes(), said.GetId())
			x.Equal("wiki.example.com", said.GetScope())
			x.True(ends.Equal(said.GetDateExpired().AsTime()))
			x.False(said.GetGrant().GetAnyAction(), "a key that allows nothing was answered as one that allows everything")
			x.Empty(said.GetGrant().GetActions())
		})
	}
}

// TestAKeyThatAllowsNothingSaysWhoAndMayDoNothing: `bearer` answers whose it is
// and its scope, and no to every method, those its person holds at the app among
// them; and at roster itself it is what any key for an app is, no credential.
func TestAKeyThatAllowsNothingSaysWhoAndMayDoNothing(t *testing.T) {
	x := require.New(t)
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "all-of-loft", "/loft.*/*"), e.Kim, nil)
	key := e.KeyFor(t, e.Kim)

	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})
	v, err := c.Key(t.Context(), key)
	x.NoError(err)
	x.Equal(e.Kim.String(), v.Holder)
	for _, m := range []string{read, write, "/loft.FileService/*", "/loft.*/*", "/*.*/*", "*", ""} {
		x.False(v.May(m), "%q", m)
	}
	named, err := c.Key(t.Context(), e.KeyFor(t, e.Kim, read))
	x.NoError(err)
	x.True(named.May(read), "she holds it, so what said no is the key")

	me := rstr.NewMeServiceClient(e.Dial(t))
	refused := func(token string) error {
		as, err := rostertest.Bearer(token)(t.Context())
		x.NoError(err)
		_, err = me.Get(as, rstr.MeGetRequest_builder{}.Build())
		x.Equal(codes.Unauthenticated, status.Code(err), "%v", err)

		return err
	}
	x.Equal(refused("rt_made-up").Error(), refused(key).Error())
}

// TestATerminalForAnAppMayAskForNothing: begun through `terminal` with an app and
// no `allow`, approved by somebody who holds nothing at the app, and answered.
func TestATerminalForAnAppMayAskForNothing(t *testing.T) {
	x := require.New(t)
	e, a, term := aTerminal(t)

	b, err := term.Begin(t.Context(), terminal.Asking{Name: "laptop", App: "relying", Scope: "wiki.example.com"})
	x.NoError(err)
	a.Approve(t, b.UserCode, e.Kim)
	b.Interval = 10 * time.Millisecond
	key, err := term.Wait(t.Context(), b)
	x.NoError(err)

	as, err := e.As(t.Context())
	x.NoError(err)
	said, err := pdpb.NewTokenServiceClient(e.Dial(t)).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: key}.Build())
	x.NoError(err)
	x.Equal(e.Kim.Bytes(), said.GetId())
	x.Equal("wiki.example.com", said.GetScope())
	x.False(said.GetGrant().GetAnyAction())
	x.Empty(said.GetGrant().GetActions())
}
