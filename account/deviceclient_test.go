package account_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/frontdoor"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/keys"
	client "github.com/lesomnus/roster/terminal"
)

// The client an app imports is held to the account app here (#711).
//
// `terminal` is the client of `/device/begin` and `/device/poll` that
// `roster sign-in` uses and an app's server or command line imports, and it is
// held to the wire where the wire is: against the real account app, as the
// command always was. Two apps wrote a client of their own because roster's
// was in `cli`, and one of them polled in a way this app refuses; these tests
// are what the one they import is held to.

// door is the account app as an app's server reaches it: under the tenant's
// name, whatever address the test server is on.
func door(d *deployment) client.Account {
	return client.Account{At: d.app.URL, Http: &http.Client{Transport: hostIs{name: "contoso.test"}}}
}

// approving is erin, signed in at the account app's page with her password.
func approving(t *testing.T, d *deployment) *browser {
	t.Helper()

	her := d.browser(t, "contoso.test")
	code, body := her.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	require.Equal(t, http.StatusNoContent, code, body)

	return her
}

// approves is her yes, or her no, to the code `user` at the page.
func approves(t *testing.T, her *browser, user string, deny bool) (int, string) {
	t.Helper()
	body := `{"user_code":"` + user + `"}`
	if deny {
		body = `{"user_code":"` + user + `","deny":true}`
	}

	return her.do(t, http.MethodPost, "/device/approve", body, nil)
}

// TestAnAppBeginsATerminalAndWaitsForItApart: an app's server begins one,
// hands the code to the page in front of the person, and waits in a request
// of its own, with nothing kept between the two but what `Begun` says. The
// wait carries the key away once, and a second finds the code over.
func TestAnAppBeginsATerminalAndWaitsForItApart(t *testing.T) {
	x := require.New(t)

	d := serve(t, account.Invited(), terminal)
	mints(t, d)
	her := approving(t, d)

	before := time.Now()
	b, err := door(d).Begin(t.Context(), client.Asking{Name: "laptop", Allow: []string{"/roster.MeService/Get"}})
	x.NoError(err)
	x.NotEmpty(b.DeviceCode)
	x.Regexp(`^[A-Z]{4}-[A-Z]{4}$`, b.UserCode)
	x.True(strings.HasSuffix(b.VerificationUri, "/device"), b.VerificationUri)
	x.Equal(b.VerificationUri+"?user_code="+b.UserCode, b.VerificationUriComplete)
	x.Equal(5*time.Second, b.Interval)
	x.WithinRange(b.Expires, before.Add(15*time.Minute), time.Now().Add(15*time.Minute))

	// The page is handed the code, and she says yes to it.
	code, body := approves(t, her, b.UserCode, false)
	x.Equal(http.StatusOK, code, body)

	// Another request, another value: what the server kept is the device
	// code, the end and the interval -- shortened, since she has answered
	// and the first poll is the one that carries it.
	kept := client.Begun{DeviceCode: b.DeviceCode, Expires: b.Expires, Interval: 10 * time.Millisecond}
	key, err := door(d).Wait(t.Context(), kept)
	x.NoError(err)
	x.True(strings.HasPrefix(key, "rt_"), "the wait came back with something that is not a key: %q", key)

	code, body = her.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, "laptop", "the key is not on her row: %s", body)

	_, err = door(d).Wait(t.Context(), kept)
	x.ErrorIs(err, client.ErrExpired, "a code was answered twice")
}

// TestAnAppsTerminalAsksForAScopeAndAnEndAndTheKeyCarriesBoth: `scope` and
// `date_expired` sent as `Asking` says them, and the key approved is
// answered to the app at `Introspect` with both.
func TestAnAppsTerminalAsksForAScopeAndAnEndAndTheKeyCarriesBoth(t *testing.T) {
	x := require.New(t)

	d := serve(t, account.Invited(), terminal)
	mints(t, d)
	_, asLoft := appOfTerminals(t, d)
	her := approving(t, d)

	ends := time.Now().Add(30 * 24 * time.Hour).UTC().Truncate(time.Second)
	b, err := door(d).Begin(t.Context(), client.Asking{
		Name: "cams", App: "loft", Allow: []string{"/loft.AssetService/Get"}, Scope: "assets:01", DateExpired: ends,
	})
	x.NoError(err)
	code, body := approves(t, her, b.UserCode, false)
	x.Equal(http.StatusOK, code, body)
	key, err := door(d).Poll(t.Context(), b.DeviceCode)
	x.NoError(err)

	conn, err := grpc.NewClient(d.grpc, grpc.WithTransportCredentials(insecure.NewCredentials()))
	x.NoError(err)
	t.Cleanup(func() { conn.Close() })
	res, err := pdpb.NewTokenServiceClient(conn).Introspect(
		metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer "+asLoft),
		pdpb.TokenIntrospectRequest_builder{Token: key}.Build())
	x.NoError(err)
	x.Equal("assets:01", res.GetScope(), "the key does not carry the scope it was asked for")
	x.True(ends.Equal(res.GetDateExpired().AsTime()), "the key does not end when it was asked to: %v", res.GetDateExpired())
}

// TestAnAppAsksThroughTheClientToActForSomebody: `delegate` sent as
// `Asking` says it, and what the poll carries away is a delegation of
// erin's, issued to Loft.
func TestAnAppAsksThroughTheClientToActForSomebody(t *testing.T) {
	x := require.New(t)

	d := serve(t, account.Invited(), terminal, lived(core.DelegationLife))
	mints(t, d)
	loft, _ := appOfTerminals(t, d)
	her := approving(t, d)

	b, err := door(d).Begin(t.Context(), client.Asking{
		Name: "loft", App: "loft", Allow: []string{"/roster.MeService/Get"}, Delegate: true,
	})
	x.NoError(err)

	// The page is told it is the app acting as her.
	code, body := her.do(t, http.MethodGet, "/device/pending?user_code="+b.UserCode, "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"delegate":true`)

	code, body = approves(t, her, b.UserCode, false)
	x.Equal(http.StatusOK, code, body)
	token, err := door(d).Poll(t.Context(), b.DeviceCode)
	x.NoError(err)
	x.True(strings.HasPrefix(token, keys.PrefixDelegation), "the poll answered something other than a delegation: %q", token)

	row, err := d.ungated.Delegation().Get(context.Background(), rstr.DelegationGetRequest_builder{
		Ref: rstr.DelegationRef_builder{Secret: keys.Sum(token)}.Build(),
		Select: rstr.DelegationSelect_builder{
			IssuedTo: new(true), Methods: new(true), Holder: rstr.HolderSelect_builder{}.Build(),
		}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal(d.erin, row.GetHolder().GetId())
	x.Equal(loft, row.GetIssuedTo())
	x.Equal([]string{"/roster.MeService/Get"}, row.GetMethods())
}

// TestEachAnswerOfAPollIsTheClientsOwn: every answer `/device/poll` gives is
// one `Poll` tells apart -- pending, slow down, denied, refused with roster's
// sentence, expired, the token once and expired after -- and an answer that is
// not the contract's JSON is a `*Refused` by its status: a poll it could not
// read, and a deployment that does not sign terminals in. A `405` it cannot be
// made to meet here, since `Poll` always posts.
func TestEachAnswerOfAPollIsTheClientsOwn(t *testing.T) {
	d := serve(t, account.Invited(), terminal)
	mints(t, d)
	her := approving(t, d)
	cl := door(d)
	begin := func(t *testing.T, allow string) client.Begun {
		t.Helper()
		b, err := cl.Begin(t.Context(), client.Asking{Name: "laptop", Allow: []string{allow}})
		require.NoError(t, err)

		return b
	}

	t.Run("pending, then sooner than the interval", func(t *testing.T) {
		x := require.New(t)
		b := begin(t, "/roster.MeService/Get")

		_, err := cl.Poll(t.Context(), b.DeviceCode)
		x.ErrorIs(err, client.ErrPending)
		_, err = cl.Poll(t.Context(), b.DeviceCode)
		x.ErrorIs(err, client.ErrSlowDown)
	})

	t.Run("denied", func(t *testing.T) {
		x := require.New(t)
		b := begin(t, "/roster.MeService/Get")
		code, body := approves(t, her, b.UserCode, true)
		x.Equal(http.StatusNoContent, code, body)

		_, err := cl.Poll(t.Context(), b.DeviceCode)
		x.ErrorIs(err, client.ErrDenied)
	})

	t.Run("refused, in roster's sentence", func(t *testing.T) {
		x := require.New(t)
		b := begin(t, "/roster.HolderService/Erase")
		code, body := approves(t, her, b.UserCode, false)
		x.Equal(http.StatusForbidden, code, body)

		_, err := cl.Poll(t.Context(), b.DeviceCode)
		var no *client.Refused
		x.True(errors.As(err, &no), "%v", err)
		x.Equal(client.Refused{Status: http.StatusBadRequest, Words: "a terminal cannot be allowed more than you hold"}, *no)
	})

	t.Run("a code that is none", func(t *testing.T) {
		_, err := cl.Poll(t.Context(), "not-a-device-code")
		require.ErrorIs(t, err, client.ErrExpired)
	})

	t.Run("the token once, and over after", func(t *testing.T) {
		x := require.New(t)
		b := begin(t, "/roster.MeService/Get")
		code, body := approves(t, her, b.UserCode, false)
		x.Equal(http.StatusOK, code, body)

		token, err := cl.Poll(t.Context(), b.DeviceCode)
		x.NoError(err)
		x.True(strings.HasPrefix(token, "rt_"), "%q", token)
		_, err = cl.Poll(t.Context(), b.DeviceCode)
		x.ErrorIs(err, client.ErrExpired)
	})

	t.Run("a poll it could not read", func(t *testing.T) {
		_, err := cl.Poll(t.Context(), "")
		var no *client.Refused
		require.True(t, errors.As(err, &no), "%v", err)
		require.Equal(t, client.Refused{Status: http.StatusBadRequest, Words: "device_code"}, *no)
	})

	t.Run("a deployment that does not sign terminals in", func(t *testing.T) {
		off := serve(t, account.Invited())
		_, err := door(off).Poll(t.Context(), "not-a-device-code")
		var no *client.Refused
		require.True(t, errors.As(err, &no), "%v", err)
		require.Equal(t, client.Refused{Status: http.StatusNotImplemented, Words: "this deployment does not sign terminals in"}, *no)
	})
}

// TestEachRefusalOfABeginIsTheAccountAppsWords: what `/device/begin`
// refuses is a `*Refused` with its status, its words, and what `Retry-After`
// said -- switched off, a body it refuses, too many terminals waiting, and
// an address past its allowance.
func TestEachRefusalOfABeginIsTheAccountAppsWords(t *testing.T) {
	refusal := func(t *testing.T, err error) client.Refused {
		t.Helper()
		var no *client.Refused
		require.True(t, errors.As(err, &no), "%v", err)

		return *no
	}
	asking := client.Asking{Name: "laptop", Allow: []string{"/roster.MeService/Get"}}

	t.Run("switched off", func(t *testing.T) {
		d := serve(t, account.Invited())
		_, err := door(d).Begin(t.Context(), asking)
		require.Equal(t, client.Refused{Status: http.StatusNotImplemented, Words: "this deployment does not sign terminals in"}, refusal(t, err))
	})

	t.Run("a body it refuses", func(t *testing.T) {
		d := serve(t, account.Invited(), terminal)
		_, err := door(d).Begin(t.Context(), client.Asking{Name: "laptop"})
		require.Equal(t, client.Refused{Status: http.StatusBadRequest, Words: "allow: which methods this terminal may call; only a key for an app may allow nothing"}, refusal(t, err))
	})

	t.Run("too many waiting", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited(), terminal)
		cl := door(d)
		for range account.TerminalsWaiting {
			_, err := cl.Begin(t.Context(), asking)
			x.NoError(err)
		}
		_, err := cl.Begin(t.Context(), asking)
		x.Equal(client.Refused{
			Status:     http.StatusServiceUnavailable,
			Words:      "too many terminals are waiting to be approved here; try again in a minute",
			RetryAfter: time.Minute,
		}, refusal(t, err))
	})

	t.Run("an address past its allowance", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited(), terminal, func(c *account.Config) {
			c.Limit = frontdoor.AddressLimit{From: frontdoor.Peer, Burst: 1, Every: time.Hour}
		})
		cl := door(d)
		_, err := cl.Begin(t.Context(), asking)
		x.NoError(err)
		_, err = cl.Begin(t.Context(), asking)
		x.Equal(client.Refused{
			Status:     http.StatusTooManyRequests,
			Words:      "too many tries were made from here; try again in 60 minutes",
			RetryAfter: time.Hour,
		}, refusal(t, err))
	})
}
