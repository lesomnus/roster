package relying_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/lesomnus/xli/cfg/ref"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

const (
	pageClient = "widget"
	apiClient  = "widget-api"
	secret     = "widget's secret"

	// apiRedirect is where the API's tests have the issuer send a code: a
	// loopback address nothing listens on, since the code is read off the
	// redirect and never followed.
	apiRedirect = "http://127.0.0.1/back"
)

// conn is roster as the app dials it, which a test can take away: while
// `away`, every call goes to an address nothing listens on, as a roster that
// went down is.
type conn struct {
	up, down grpc.ClientConnInterface
	gone     string
	away     atomic.Bool

	// asked counts the standings asked of roster.
	asked atomic.Int64
}

func (c *conn) to() grpc.ClientConnInterface {
	if c.away.Load() {
		return c.down
	}
	return c.up
}

func (c *conn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	if method == rstr.HolderService_Get_FullMethodName {
		c.asked.Add(1)
	}
	return c.to().Invoke(ctx, method, args, reply, opts...)
}

func (c *conn) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return c.to().NewStream(ctx, desc, method, opts...)
}

// nowhere is a connection to a loopback address nothing listens on, and the
// address.
func nowhere(t *testing.T) (*grpc.ClientConn, string) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	c, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })

	return c, addr
}

// logs is what was said on the server's log.
type logs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// app is an app relying on roster's issuer: roster itself, payday's issuer
// standing in for the one roster's Login App sits behind, a page signed in
// through it with [relying.Session], and an API behind [relying.Held] and
// [relying.Withdrawn].
type app struct {
	t        *testing.T
	e        *rostertest.External
	is       *oidctest.Issuer
	conn     *conn
	accounts *standing.Accounts
	store    *authsession.MemStore
	sessions *authsession.Sessions
	srv      *httptest.Server
	logs     *logs
}

func newApp(t *testing.T) *app {
	t.Helper()
	x := require.New(t)
	a := &app{t: t, e: rostertest.NewExternal(t), is: oidctest.New(t), store: authsession.NewMemStore(), logs: &logs{}}

	down, gone := nowhere(t)
	a.conn = &conn{up: a.e.Dial(t), down: down, gone: gone}
	var err error
	a.accounts, err = standing.New(standing.Config{Conn: a.conn, As: a.e.As})
	x.NoError(err)

	mux := http.NewServeMux()
	a.srv = httptest.NewServer(mux)
	t.Cleanup(a.srv.Close)

	var s ref.String
	x.NoError(s.UnmarshalText([]byte(secret)))
	a.sessions = authsession.New(a.store, authsession.Insecure())
	page, err := authoidc.NewPage(authoidc.PageConfig{
		Issuer:       a.is.URL,
		ClientId:     pageClient,
		ClientSecret: s,
		Origin:       a.srv.URL,
	}, a.sessions,
		authoidc.WithPageSession(relying.Session(a.accounts)),
		authoidc.WithPageLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	x.NoError(err)
	page.Mount(mux)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "signed in")
	})

	a.is.Register(oidctest.Client{Id: pageClient, Secret: secret, Redirects: []string{page.Redirect()}, PostLogout: []string{a.srv.URL + "/"}})
	a.is.Register(oidctest.Client{Id: apiClient, Secret: secret, Redirects: []string{apiRedirect}})

	return a
}

// signIn walks the page's flow as a browser does, as `sub`, and answers the
// status it ended on and the session's key, which is empty where none was
// minted.
func (a *app) signIn(sub string) (int, string) {
	a.t.Helper()
	x := require.New(a.t)
	a.is.SignInAs(sub)
	jar, err := cookiejar.New(nil)
	x.NoError(err)
	res, err := (&http.Client{Jar: jar}).Get(a.srv.URL + "/oidc/login")
	x.NoError(err)
	res.Body.Close()

	u, err := url.Parse(a.srv.URL)
	x.NoError(err)
	for _, c := range jar.Cookies(u) {
		if c.Name == authsession.InsecureCookie {
			return res.StatusCode, c.Value
		}
	}

	return res.StatusCode, ""
}

// call is a call to the app's API with a session's cookie, through
// [relying.Held], and what was said on the log while it was made.
func (a *app) call(key string) (auth.Identity, error) {
	ctx := log.Into(a.t.Context(), slog.New(slog.NewTextHandler(a.logs, nil)))
	ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("cookie", authsession.InsecureCookie+"="+key))
	return relying.Held(a.sessions.Handler(), a.accounts, a.sessions).Handle(ctx)
}

// kept is whether the store still holds the session of `key`.
func (a *app) kept(key string) bool {
	_, err := a.store.Get(a.t.Context(), key)
	return err == nil
}

// token is an ID token the issuer signs for `sub`, by the code grant walked
// by hand: what an API that reads the issuer's tokens is handed.
func (a *app) token(sub string) string {
	a.t.Helper()
	x := require.New(a.t)
	ctx := a.t.Context()
	a.is.SignInAs(sub)
	p, err := oidc.NewProvider(ctx, a.is.URL)
	x.NoError(err)
	ep := p.Endpoint()
	ep.AuthStyle = oauth2.AuthStyleInHeader
	c := oauth2.Config{ClientID: apiClient, ClientSecret: secret, Endpoint: ep, RedirectURL: apiRedirect, Scopes: []string{oidc.ScopeOpenID}}
	verifier := oauth2.GenerateVerifier()

	stop := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := stop.Get(c.AuthCodeURL("state", oauth2.S256ChallengeOption(verifier)))
	x.NoError(err)
	res.Body.Close()
	back, err := url.Parse(res.Header.Get("Location"))
	x.NoError(err)
	tok, err := c.Exchange(ctx, back.Query().Get("code"), oauth2.VerifierOption(verifier))
	x.NoError(err)
	raw, _ := tok.Extra("id_token").(string)
	x.NotEmpty(raw)

	return raw
}

// api is a call to an API that reads the issuer's tokens, with
// [relying.Withdrawn] in front of it in [authoidc.Blocked]. It takes the ID
// token on purpose: that is the one of roster's issuer's tokens that says an
// `auth_time`, which is what [relying.Withdrawn] is asked about here. One that
// says none, as its access tokens do not, is [said].
func (a *app) api(raw string) (auth.Identity, error) {
	a.t.Helper()
	h, err := authoidc.New(a.t.Context(), authoidc.Config{Issuer: a.is.URL, Audience: apiClient, AcceptIdToken: true})
	require.NoError(a.t, err)
	ctx := metadata.NewIncomingContext(a.t.Context(), metadata.Pairs(auth.Header, auth.BearerScheme+" "+raw))
	return authoidc.Blocked(h, relying.Withdrawn(a.accounts)).Handle(ctx)
}

// nextSecond waits until the clock is past the next whole second: `auth_time`
// is in whole seconds, so a sign-in after something roster stamped is one in a
// later second than it.
func nextSecond() {
	time.Sleep(time.Until(time.Now().Truncate(time.Second).Add(time.Second)))
}

func TestSomebodyOfTheTenantSignsInAtAPageAndTheSessionIsTheirs(t *testing.T) {
	x := require.New(t)
	a := newApp(t)

	code, key := a.signIn(a.e.Kim.String())
	x.Equal(http.StatusOK, code)
	x.NotEmpty(key)

	v, err := a.store.Get(t.Context(), key)
	x.NoError(err)
	x.Equal(a.e.Kim.String(), v.Id, "the holder")
	x.Equal(a.e.Acme.String(), v.TenantId, "their tenant")
	x.Equal(frame.Whole(), v.Grant, "the whole grant: what they may call is the gate's to say")
	x.False(v.DateAuthenticated.IsZero(), "payday fills it from auth_time")
	x.NotEmpty(v.Held[authoidc.HeldIdToken], "payday keeps the ID token")

	id, err := a.call(key)
	x.NoError(err)
	x.Equal(a.e.Kim.String(), id.Id)
}

func TestWhoRosterDoesNotServeIsRefusedAtThePageAndNothingIsMinted(t *testing.T) {
	a := newApp(t)
	suspended := a.e.Person(t, a.e.Acme, "sam")
	a.e.Suspend(t, suspended)
	erased := a.e.Person(t, a.e.Acme, "eve")
	a.e.Erase(t, erased)

	for _, c := range []struct {
		name string
		sub  string
	}{
		{"a subject that is no holder's", "alice"},
		{"nobody roster knows", pdid.New(a.e.Kim.Domain()).String()},
		{"somebody suspended", suspended.String()},
		{"somebody erased", erased.String()},
		{"somebody of a tenant the app does not serve", a.e.Person(t, a.e.Beta, "bo").String()},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			code, key := a.signIn(c.sub)
			x.Equal(http.StatusForbidden, code, "refused, and not as a page that could not ask")
			x.Empty(key)
			x.Zero(a.store.Len(), "nothing is minted")
		})
	}
}

func TestRosterNotAnsweringIsThePagesCouldNotBeAsked(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	a.conn.away.Store(true)

	code, key := a.signIn(a.e.Kim.String())
	x.Equal(http.StatusBadGateway, code, "the page could not ask, which is not a refusal of the person")
	x.Empty(key)
	x.Zero(a.store.Len())
}

func TestASessionIsServedUntilItsPersonIsSuspended(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = a.accounts.Follow(ctx, nil)
	}()
	t.Cleanup(func() { stop(); <-done })
	a.e.Listening(t)

	_, key := a.signIn(a.e.Kim.String())
	_, err := a.call(key)
	x.NoError(err, "served, and roster's word kept for HeldTtl")

	// Heard on the stream, which drops what was kept of them: the next use
	// asks roster, with no HeldTtl waited out.
	a.e.Suspend(t, a.e.Kim)
	x.Eventually(func() bool {
		_, err := a.call(key)
		return err != nil
	}, 5*time.Second, 20*time.Millisecond)

	x.False(a.kept(key), "the session is gone from the store")
	_, err = a.call(key)
	x.ErrorIs(err, authsession.ErrNoSession, "and the next use is a session nobody holds")
}

func TestARefusedSessionIsToldItEndedAndTheLogSaysWhyOnce(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	_, key := a.signIn(a.e.Kim.String())
	a.e.Suspend(t, a.e.Kim)
	a.accounts.Recheck(a.e.Kim)

	_, err := a.call(key)
	x.Equal(codes.Unauthenticated, status.Code(err))
	x.Contains(status.Convert(err).Message(), "ended")
	x.NotContains(status.Convert(err).Message(), "suspended", "why is the person's, and not the caller's")

	_, err = a.call(key)
	x.ErrorIs(err, authsession.ErrNoSession)
	said := a.logs.String()
	x.Equal(1, strings.Count(said, "a session roster refuses was ended"), said)
	x.Contains(said, "level=INFO")
	x.Contains(said, a.e.Kim.String())
}

func TestSigningOutEverywhereEndsASessionThatBeganBeforeItAndNotOneAfter(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	_, before := a.signIn(a.e.Kim.String())
	_, err := a.call(before)
	x.NoError(err)

	a.e.SignOutEverywhere(t, a.e.Kim)
	a.accounts.Recheck(a.e.Kim)
	nextSecond()
	code, after := a.signIn(a.e.Kim.String())
	x.Equal(http.StatusOK, code, "signed out everywhere before now is no refusal of a sign-in")

	_, err = a.call(before)
	x.Equal(codes.Unauthenticated, status.Code(err))
	x.False(a.kept(before))

	_, err = a.call(after)
	x.NoError(err)
	x.True(a.kept(after))
}

func TestRosterNotAnsweringKeepsTheSessionAndSaysNothingOfWhereRosterIs(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	_, key := a.signIn(a.e.Kim.String())

	a.conn.away.Store(true)
	a.accounts.Recheck(a.e.Kim)
	_, err := a.call(key)
	x.Equal(codes.Unavailable, status.Code(err))
	x.ErrorIs(err, standing.ErrUnreachable)
	x.Contains(err.Error(), a.conn.gone, "the app's log is told where roster was dialled")
	x.NotContains(status.Convert(err).Message(), a.conn.gone, "and the caller is not")
	x.NotContains(status.Convert(err).Message(), "127.0.0.1")
	x.True(a.kept(key), "the session is kept")

	a.conn.away.Store(false)
	a.accounts.Recheck(a.e.Kim)
	_, err = a.call(key)
	x.NoError(err, "and served once roster answers")
}

func TestATokenIsWithdrawnWhereRosterRefusesItsHolder(t *testing.T) {
	a := newApp(t)
	suspended := a.e.Person(t, a.e.Acme, "sam")
	a.e.Suspend(t, suspended)
	erased := a.e.Person(t, a.e.Acme, "eve")
	a.e.Erase(t, erased)

	t.Run("somebody of the tenant", func(t *testing.T) {
		x := require.New(t)
		id, err := a.api(a.token(a.e.Kim.String()))
		x.NoError(err)
		x.Equal(a.e.Kim.String(), id.Id)
	})
	for _, c := range []struct {
		name string
		sub  string
	}{
		{"a subject that is no holder's", "alice"},
		{"nobody roster knows", pdid.New(a.e.Kim.Domain()).String()},
		{"somebody suspended", suspended.String()},
		{"somebody erased", erased.String()},
		{"somebody of a tenant the app does not serve", a.e.Person(t, a.e.Beta, "bo").String()},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			_, err := a.api(a.token(c.sub))
			x.ErrorContains(err, "withdrawn")
		})
	}
}

func TestATokenIsWithdrawnOnceItsHolderIsSuspended(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	raw := a.token(a.e.Kim.String())
	_, err := a.api(raw)
	x.NoError(err)

	a.e.Suspend(t, a.e.Kim)
	a.accounts.Recheck(a.e.Kim)
	_, err = a.api(raw)
	x.ErrorContains(err, "withdrawn")
}

func TestSigningOutEverywhereWithdrawsATokenOfASignInBeforeItAndNotOneAfter(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	before := a.token(a.e.Kim.String())

	a.e.SignOutEverywhere(t, a.e.Kim)
	a.accounts.Recheck(a.e.Kim)
	nextSecond()
	after := a.token(a.e.Kim.String())

	_, err := a.api(before)
	x.ErrorContains(err, "withdrawn")
	_, err = a.api(after)
	x.NoError(err)
}

func TestATokenIsNotWithdrawnWhereRosterCannotBeAsked(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	raw := a.token(a.e.Kim.String())

	a.conn.away.Store(true)
	_, err := a.api(raw)
	x.Equal(codes.Unavailable, status.Code(err), "come back, and not a bad token")
	x.NotContains(err.Error(), "withdrawn")
	x.NotContains(status.Convert(err).Message(), a.conn.gone, "nothing of where roster is")
}

// said is an API that reads tokens which say no sign-in time, as an access
// token of roster's issuer says none, with [relying.Withdrawn] in front of it
// in [authoidc.Blocked].
func said(a *standing.Accounts, ctx context.Context, holder pdid.Id) (auth.Identity, error) {
	h := auth.HandlerFunc(func(context.Context) (auth.Identity, error) {
		return auth.Identity{Id: holder.String(), Method: authoidc.Method}, nil
	})
	return authoidc.Blocked(h, relying.Withdrawn(a)).Handle(ctx)
}

func TestATokenThatSaysNoSignInIsNotWithdrawnBySigningOutEverywhereAndIsByTheRest(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()

	t.Run("signed out everywhere", func(t *testing.T) {
		x := require.New(t)
		lee := a.e.Person(t, a.e.Acme, "lee")
		a.e.SignOutEverywhere(t, lee)
		_, err := said(a.accounts, ctx, lee)
		x.NoError(err, "no start to hold it to, and the issuer's grants are ended")

		nextSecond()
		_, err = a.api(a.token(lee.String()))
		x.NoError(err, "and a token whose sign-in came after is not withdrawn either")
	})
	t.Run("suspended", func(t *testing.T) {
		sam := a.e.Person(t, a.e.Acme, "sam")
		a.e.Suspend(t, sam)
		_, err := said(a.accounts, ctx, sam)
		require.ErrorContains(t, err, "withdrawn")
	})
	t.Run("erased", func(t *testing.T) {
		eve := a.e.Person(t, a.e.Acme, "eve")
		a.e.Erase(t, eve)
		_, err := said(a.accounts, ctx, eve)
		require.ErrorContains(t, err, "withdrawn")
	})
	t.Run("nobody", func(t *testing.T) {
		_, err := said(a.accounts, ctx, pdid.New(a.e.Kim.Domain()))
		require.ErrorContains(t, err, "withdrawn")
	})
}

func TestATokenThatSaysNoSignInIsWithdrawnOnceItsTenantIsClosed(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	ctx := t.Context()
	_, err := said(a.accounts, ctx, a.e.Kim)
	x.NoError(err)

	a.e.Close(t, a.e.Acme)
	a.accounts.Recheck(a.e.Kim)

	// Asked from inside the closed directory, roster answers nothing at all,
	// and the call is refused as one that could not be asked.
	_, err = said(a.accounts, ctx, a.e.Kim)
	x.Equal(codes.Unavailable, status.Code(err))

	// Asked from outside it, the closing is a fact, and the token withdrawn.
	box := a.e.Config
	box.Client.As = "admin"
	reader, _, err := cli.ControlKey(ctx, &box, "reader", "", []string{rstr.HolderService_Get_FullMethodName}, nil)
	x.NoError(err)
	outside, err := standing.New(standing.Config{Conn: a.e.Dial(t), As: rostertest.Bearer(reader)})
	x.NoError(err)
	_, err = said(outside, ctx, a.e.Kim)
	x.ErrorContains(err, "withdrawn")
}

func TestTwoTokensThatSayNoSignInOfOnePersonAskRosterOnce(t *testing.T) {
	x := require.New(t)
	a := newApp(t)
	ctx := t.Context()
	nobody := pdid.New(a.e.Kim.Domain())

	for _, who := range []pdid.Id{a.e.Kim, nobody} {
		before := a.conn.asked.Load()
		_, err := said(a.accounts, ctx, who)
		_, again := said(a.accounts, ctx, who)
		x.Equal(err == nil, again == nil, "the same answer twice")
		x.Equal(int64(1), a.conn.asked.Load()-before, "roster asked once for two calls")
	}
}
