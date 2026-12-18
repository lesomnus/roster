package login_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/frontdoor"
	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
)

// limitClock is a clock that stands still until a test moves it, for what a
// door counts by address.
type limitClock struct{ at time.Time }

func (c *limitClock) now() time.Time { return c.at }

// limitedBy is a deployment whose door counts by the address in
// `CF-Connecting-IP`, `burst` at once and one more every `every`, on `clock`.
func limitedBy(t *testing.T, burst int, every time.Duration, clock *limitClock) *deployment {
	t.Helper()

	return serveAs(t, login.Skip, func(c *login.Config) {
		c.Limit = frontdoor.AddressLimit{From: "CF-Connecting-IP", Burst: burst, Every: every, Now: clock.now}
	})
}

// limitTry is one `method path` at the door from `from`, as a proxy writes
// it, with a form body or JSON.
func (d *deployment) limitTry(t *testing.T, method, path, from, contentType, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, d.app.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	if from != "" {
		req.Header.Set("CF-Connecting-IP", from)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	t.Cleanup(func() { res.Body.Close() })

	return res
}

// limitPassword is the first form at challenge `c`, as erin, with `secret`.
func (d *deployment) limitPassword(t *testing.T, c, from, secret string) *http.Response {
	t.Helper()

	return d.limitTry(t, http.MethodPost, "/session?login_challenge="+url.QueryEscape(c), from,
		"application/json", `{"alias":"erin","password":"`+secret+`"}`)
}

// limitAsked is how many calls roster has answered so far, of any method.
func (d *deployment) limitAsked() int {
	d.mu.Lock()
	defer d.mu.Unlock()

	return len(d.asked)
}

// TestADoorToldNothingCountsNoAddress pins what a Login App does where
// `login.limit.address` is not said, as every one did before it: a hundred
// tries from one address are each answered as a wrong password is, and each
// reaches roster.
func TestADoorToldNothingCountsNoAddress(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	d.hydra.raise("c1", "contoso-web")

	for i := range 100 {
		res := d.limitPassword(t, "c1", "203.0.113.9", "wrong")
		x.Equal(http.StatusUnauthorized, res.StatusCode, "try %d", i+1)
	}
	x.Equal(100, d.askedOf(rstr.VouchService_Delegate_FullMethodName))
}

// TestOneAddressTriesNoMoreThanItsAllowance: a door told to count by
// `CF-Connecting-IP`, twenty at once and one more every three seconds.
//
// # What it was
//
// Nothing counted by who was asking. The lockout counts on the account, so
// whoever could name one closed it from wherever they were, and went on to
// the next; `server.limit` counts by tenant and is off unless said. Every try
// reached roster (right: the twenty-first from one address at once is `429`
// with `Retry-After`, and roster never hears of it).
//
// # What the account is left with
//
// Twenty wrong passwords for one account, from one address, at once: the
// tenth closed it for `vouch.lockout.for` (fifteen minutes) and started its
// count again from none, and the ten after it were answered as closed and
// counted nothing. So it is closed once, until fifteen minutes after the
// tenth, with no failure counted against the next quarter of an hour -- and
// the address has nothing left to close another with until its bucket fills.
func TestOneAddressTriesNoMoreThanItsAllowance(t *testing.T) {
	x := require.New(t)
	clock := &limitClock{at: time.Unix(1_800_000_000, 0)}
	d := limitedBy(t, 20, 3*time.Second, clock)
	d.hydra.raise("c1", "contoso-web")

	before := time.Now()
	for i := range 20 {
		res := d.limitPassword(t, "c1", "203.0.113.9", "wrong")
		x.Equal(http.StatusUnauthorized, res.StatusCode, "try %d", i+1)
	}
	res := d.limitPassword(t, "c1", "203.0.113.9", "wrong")
	x.Equal(http.StatusTooManyRequests, res.StatusCode, "the twenty-first try at once was answered")
	x.Equal("3", res.Header.Get("Retry-After"))
	x.Equal(20, d.askedOf(rstr.VouchService_Delegate_FullMethodName), "roster heard of a try past the allowance")

	// The account: closed once, by the tenth, and nothing counted since.
	v, err := d.s.Ungated.Credential().Get(t.Context(), rstr.CredentialGetRequest_builder{
		Ref: rstr.CredentialRef_builder{Kind: rstr.CredentialRefByKind_builder{
			Holder: rstr.HolderRef_builder{Id: d.who["contoso"].Bytes()}.Build(),
			Kind:   proto.String(vouch.KindPassword),
		}.Build()}.Build(),
		Select: rstr.CredentialSelect_builder{Failures: proto.Bool(true), DateUnlocked: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.Zero(v.GetFailures(), "the tries after the lock were counted")
	x.NotNil(v.GetDateUnlocked(), "twenty wrong passwords did not close the account")
	x.WithinRange(v.GetDateUnlocked().AsTime(), before.Add(vouch.LockFor-time.Second), time.Now().Add(vouch.LockFor))

	// Another address, at the same moment, is served.
	res = d.limitPassword(t, "c1", "198.51.100.4", "wrong")
	x.Equal(http.StatusUnauthorized, res.StatusCode, "another address was held to the first one's allowance")
	x.Equal(21, d.askedOf(rstr.VouchService_Delegate_FullMethodName))

	// And three seconds on, the first has one more.
	clock.at = clock.at.Add(3 * time.Second)
	res = d.limitPassword(t, "c1", "203.0.113.9", "wrong")
	x.Equal(http.StatusUnauthorized, res.StatusCode, "one more was not allowed after three seconds")
	res = d.limitPassword(t, "c1", "203.0.113.9", "wrong")
	x.Equal(http.StatusTooManyRequests, res.StatusCode, "more than one was allowed after three seconds")
	x.Equal(22, d.askedOf(rstr.VouchService_Delegate_FullMethodName))
}

// TestEachRoadAtTheLoginAppIsCounted: the first form, its continuation, a
// code typed by itself, a provider's round trip begun and a device's code
// typed, each from an address past its allowance, are `429` and nothing else
// -- roster is asked nothing, and Hydra is handed no code.
func TestEachRoadAtTheLoginAppIsCounted(t *testing.T) {
	x := require.New(t)
	clock := &limitClock{at: time.Unix(1_800_000_000, 0)}
	d := limitedBy(t, 1, time.Hour, clock)
	d.hydra.raise("c1", "contoso-web")
	d.hydra.printed("d1", "BCDF-GHJK")

	// The allowance spent, on a form that is not one.
	spent := d.limitTry(t, http.MethodPost, "/session?login_challenge=c1", "203.0.113.9", "application/json", "{")
	x.Equal(http.StatusBadRequest, spent.StatusCode)

	for _, road := range []struct{ method, path, contentType, body string }{
		{http.MethodPost, "/session?login_challenge=c1", "application/json", `{"alias":"erin","password":"` + password + `"}`},
		{http.MethodPost, "/session/continue?login_challenge=c1", "application/json", `{"kind":"totp","secret":"123456"}`},
		{http.MethodPost, "/session/enrol?login_challenge=c1", "application/json", `{"kind":"totp"}`},
		{http.MethodPost, "/again?login_challenge=c1", "application/json", `{"kind":"totp","secret":"123456"}`},
		{http.MethodGet, "/provider?login_challenge=c1&connection=entra", "", ""},
		{http.MethodPost, "/device", "application/x-www-form-urlencoded", "device_challenge=d1&user_code=BCDF-GHJK"},
	} {
		asked := d.limitAsked()
		res := d.limitTry(t, road.method, road.path, "203.0.113.9", road.contentType, road.body)
		x.Equal(http.StatusTooManyRequests, res.StatusCode, "%s %s was not counted", road.method, road.path)
		x.NotEmpty(res.Header.Get("Retry-After"), "%s %s", road.method, road.path)
		x.Equal(asked, d.limitAsked(), "%s %s asked roster past the allowance", road.method, road.path)
	}
	_, sent := d.hydra.sent("d1")
	x.False(sent, "a device's code was handed to Hydra past the allowance")
}
