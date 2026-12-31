package relying_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/standing"
)

const (
	audience = "urn:example:widget:api"
	reads    = "/widget.Files/Read"
	writes   = "/widget.Files/Write"
)

// terminal is an app's server called from a terminal: roster with the app
// installed, an issuer whose tokens are typed as Hydra's are, and
// [relying.Api] over both.
type terminal struct {
	t        *testing.T
	e        *rostertest.External
	is       *oidctest.Issuer
	conn     *conn
	accounts *standing.Accounts
	now      time.Time
	h        auth.Handler
}

func newTerminal(t *testing.T, with ...func(*relying.ApiConfig)) *terminal {
	t.Helper()
	x := require.New(t)
	v := &terminal{
		t: t, is: oidctest.New(t), now: time.Now(),
		e: rostertest.NewExternal(t, rostertest.App("widget"), rostertest.Allow(relying.ApiMethods...), rostertest.Serves("/widget.*/*")),
	}
	down, gone := nowhere(t)
	v.conn = &conn{up: v.e.Dial(t), down: down, gone: gone}
	now := func() time.Time { return v.now }

	var err error
	v.accounts, err = standing.New(standing.Config{Conn: v.conn, As: v.e.As, Now: now})
	x.NoError(err)
	c := relying.ApiConfig{Conn: v.conn, As: v.e.As, Accounts: v.accounts, Issuer: v.is.URL, Audience: audience, ClientIDs: []string{"widget-cli"}, Now: now}
	for _, w := range with {
		w(&c)
	}
	v.h, err = relying.Api(t.Context(), c)
	x.NoError(err)

	return v
}

// token is an access token of the issuer's as Hydra writes one, issued at `at`.
func (v *terminal) token(sub string, at time.Time, with map[string]any) string {
	v.t.Helper()
	claims := map[string]any{
		"iss": v.is.URL, "sub": sub, "aud": []string{audience}, "client_id": "widget-cli", "jti": pdid.New(v.e.Kim.Domain()).String(),
		"iat": at.Unix(), "nbf": at.Unix(), "exp": time.Now().Add(time.Hour).Unix(), "scp": []string{"openid"}, "ext": map[string]any{},
	}
	for k, w := range with {
		claims[k] = w
	}

	return v.is.Sign("JWT", claims)
}

func (v *terminal) call(token string) (auth.Identity, error) {
	return v.h.Handle(metadata.NewIncomingContext(v.t.Context(), metadata.Pairs(auth.Header, auth.BearerScheme+" "+token)))
}

// told is what a caller reads when payday's interceptor answers with `err`:
// the code and the reason beside it.
func (v *terminal) told(token string) (codes.Code, string) {
	v.t.Helper()
	intercept := auth.InterceptorUnary("roster", v.h, nil, auth.PublicDefault)
	ctx := metadata.NewIncomingContext(v.t.Context(), metadata.Pairs(auth.Header, auth.BearerScheme+" "+token))
	_, err := intercept(ctx, nil, &grpc.UnaryServerInfo{FullMethod: reads}, func(context.Context, any) (any, error) { return nil, nil })
	require.Error(v.t, err)
	for _, d := range status.Convert(err).Details() {
		if i, ok := d.(*errdetails.ErrorInfo); ok {
			return status.Code(err), i.GetDomain() + " " + i.GetReason()
		}
	}

	return status.Code(err), ""
}

// TestBothRoadsOfATerminalAreItsPerson: an access token of the issuer's and a
// sign-in kept as a key of roster's answer the same person, in the same
// tenant, whole.
func TestBothRoadsOfATerminalAreItsPerson(t *testing.T) {
	v := newTerminal(t)
	for name, token := range map[string]string{
		"an access token": v.token(v.e.Kim.String(), time.Now(), nil),
		"a sign-in's key": v.e.SignInFor(t, v.e.Kim),
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			id, err := v.call(token)
			x.NoError(err)
			x.Equal(v.e.Kim.String(), id.Id)
			x.Equal(v.e.Acme.String(), id.TenantId)
			x.True(id.Grant.AnyAction())
			x.True(id.Grant.Allows(writes))
		})
	}
}

// TestAKeyIsHeldToWhatItNames, a sign-in among them; and one that names nothing
// and is no sign-in opens nothing.
func TestAKeyIsHeldToWhatItNames(t *testing.T) {
	v := newTerminal(t)
	for name, c := range map[string]struct {
		token         string
		reads, writes bool
	}{
		"a key that names a method":     {v.e.KeyFor(t, v.e.Kim, reads), true, false},
		"a sign-in that names a method": {v.e.SignInFor(t, v.e.Kim, reads), true, false},
		"a key that names nothing":      {v.e.KeyFor(t, v.e.Person(t, v.e.Acme, "sam")), false, false},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			id, err := v.call(c.token)
			x.NoError(err)
			x.False(id.Grant.AnyAction())
			x.Equal(c.reads, id.Grant.Allows(reads))
			x.Equal(c.writes, id.Grant.Allows(writes))
		})
	}
}

// TestSigningOutEverywhereEndsBothRoads, and a sign-in after it is one. A key
// made for a script goes on.
func TestSigningOutEverywhereEndsBothRoads(t *testing.T) {
	x := require.New(t)
	v := newTerminal(t)
	before, key, script := v.token(v.e.Kim.String(), time.Now(), nil), v.e.SignInFor(t, v.e.Kim), v.e.KeyFor(t, v.e.Kim, reads)
	for _, token := range []string{before, key, script} {
		_, err := v.call(token)
		x.NoError(err)
	}

	nextSecond()
	v.e.SignOutEverywhere(t, v.e.Kim)

	// Kept until its half-minute is over, as `bearer` keeps one, and then not.
	_, err := v.call(key)
	x.NoError(err)
	v.now = v.now.Add(relying.KeyTtl)

	code, why := v.told(before)
	x.Equal(codes.Unauthenticated, code)
	x.Equal("roster "+relying.ReasonSignedOut, why)
	code, why = v.told(key)
	x.Equal(codes.Unauthenticated, code)
	x.Equal("payday UNKNOWN_TOKEN", why)
	_, err = v.call(script)
	x.NoError(err, "a key made for a script was ended")

	nextSecond()
	for _, token := range []string{v.token(v.e.Kim.String(), time.Now(), nil), v.e.SignInFor(t, v.e.Kim)} {
		_, err := v.call(token)
		x.NoError(err, "a sign-in after it is refused")
	}
}

// TestWhoRosterLetsInNowhereIsRefusedOnBothRoads.
func TestWhoRosterLetsInNowhereIsRefusedOnBothRoads(t *testing.T) {
	x := require.New(t)
	v := newTerminal(t)
	sam := v.e.Person(t, v.e.Acme, "sam")
	token, key := v.token(sam.String(), time.Now(), nil), v.e.SignInFor(t, sam)
	_, err := v.call(key)
	x.NoError(err)

	v.e.Suspend(t, sam)
	v.accounts.Recheck(sam)
	for _, w := range []string{token, key} {
		code, why := v.told(w)
		x.Equal(codes.Unauthenticated, code)
		x.Equal("roster "+relying.ReasonNotAdmitted, why, "what the stream said of them is not read over the kept answer")
	}

	for name, sub := range map[string]string{
		"nobody": pdid.New(v.e.Kim.Domain()).String(), "no holder": "alice", "another tenant's": v.e.Person(t, v.e.Beta, "bo").String(),
	} {
		code, why := v.told(v.token(sub, time.Now(), nil))
		x.Equal(codes.Unauthenticated, code, name)
		x.Equal("roster "+relying.ReasonNotAdmitted, why, name)
	}
}

// TestABearerOfAnotherKindIsRefusedAndRosterIsNotHandedIt.
func TestABearerOfAnotherKindIsRefusedAndRosterIsNotHandedIt(t *testing.T) {
	x := require.New(t)
	v := newTerminal(t)
	v.conn.away.Store(true)
	for _, token := range []string{"rk_abc", "rd_abc", "anything", v.e.Key} {
		code, why := v.told(token)
		x.Equal(codes.Unauthenticated, code, "%s", token)
		x.Equal("payday UNKNOWN_TOKEN", why)
	}
	for name, token := range map[string]string{
		"another audience": v.token(v.e.Kim.String(), time.Now(), map[string]any{"aud": []string{"urn:example:other"}}),
		"an id token":      v.token(v.e.Kim.String(), time.Now(), map[string]any{"nonce": "n"}),
		"run out":          v.token(v.e.Kim.String(), time.Now().Add(-2*time.Hour), map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}),
	} {
		code, _ := v.told(token)
		x.Equal(codes.Unauthenticated, code, name)
	}

	_, err := v.h.Handle(metadata.NewIncomingContext(t.Context(), metadata.MD{}))
	x.ErrorIs(err, auth.ErrNoCredential, "the next handler is not asked")
}

// TestARosterThatCannotBeAskedIsNotABadCredential, and is asked again soon.
func TestARosterThatCannotBeAskedIsNotABadCredential(t *testing.T) {
	x := require.New(t)
	v := newTerminal(t)
	token, key := v.token(v.e.Kim.String(), time.Now(), nil), v.e.SignInFor(t, v.e.Kim)
	v.conn.away.Store(true)
	for _, w := range []string{token, key} {
		code, _ := v.told(w)
		x.Equal(codes.Unavailable, code)
	}

	v.conn.away.Store(false)
	v.now = v.now.Add(relying.KeyRetry)
	for _, w := range []string{token, key} {
		_, err := v.call(w)
		x.NoError(err)
	}
}

// TestACallThatEndedKeepsNothing: it is the caller's doing, and the next is
// not refused for it.
func TestACallThatEndedKeepsNothing(t *testing.T) {
	x := require.New(t)
	v := newTerminal(t)
	key := v.e.SignInFor(t, v.e.Kim)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := v.h.Handle(metadata.NewIncomingContext(ctx, metadata.Pairs(auth.Header, auth.BearerScheme+" "+key)))
	x.Equal(codes.Canceled, status.Code(err), "%v", err)
	_, err = v.call(key)
	x.NoError(err)
}

// TestADeploymentWithNoIssuerTakesKeysAlone.
func TestADeploymentWithNoIssuerTakesKeysAlone(t *testing.T) {
	x := require.New(t)
	v := newTerminal(t, func(c *relying.ApiConfig) { c.Issuer, c.Audience, c.ClientIDs, c.Accounts = "", "", nil, nil })
	id, err := v.call(v.e.SignInFor(t, v.e.Kim))
	x.NoError(err)
	x.Equal(v.e.Kim.String(), id.Id)
	code, why := v.told(v.token(v.e.Kim.String(), time.Now(), nil))
	x.Equal(codes.Unauthenticated, code)
	x.Equal("payday UNKNOWN_TOKEN", why)

	for _, c := range []relying.ApiConfig{
		{As: v.e.As}, {Conn: v.conn}, {Conn: v.conn, As: v.e.As, Issuer: v.is.URL}, {Conn: v.conn, As: v.e.As, Audience: audience},
	} {
		_, err := relying.Api(t.Context(), c)
		x.Error(err)
	}
}
