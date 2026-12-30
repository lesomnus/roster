package account_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/frontdoor"
)

// TestEachRoadAtTheAccountAppIsCounted: where `account.limit.address` says
// how an address is read, every road of the account app by somebody not
// signed in that tries a secret, begins a provider's round trip, has mail
// sent or holds a terminal's code -- the two forms, a sign-in through a
// provider, a recovery, the three mailed links spent, a terminal's code asked
// for -- is `429` from an address past its allowance, and nothing else
// happens: roster is asked nothing and nothing is mailed. Counted by nothing,
// each was answered whoever asked and however often.
func TestEachRoadAtTheAccountAppIsCounted(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited(), func(c *account.Config) {
		c.Terminal = true
		c.Limit = frontdoor.AddressLimit{From: "X-Real-IP", Burst: 1, Every: time.Hour}
	})
	b := d.browser(t, "fabrikam.test")
	from := func(r *http.Request) { r.Header.Set("X-Real-IP", "203.0.113.9") }
	asJson := func(r *http.Request) { from(r); r.Header.Set("Content-Type", "application/json") }
	asForm := func(r *http.Request) { from(r); r.Header.Set("Content-Type", "application/x-www-form-urlencoded") }

	// The allowance spent, on a form that is not one.
	code, _ := b.do(t, http.MethodPost, "/session", "{", asJson)
	x.Equal(http.StatusBadRequest, code)

	for _, road := range []struct {
		method, path, body string
		with               func(*http.Request)
	}{
		{http.MethodPost, "/session", `{"alias":"bob","password":"correct horse battery staple"}`, asJson},
		{http.MethodPost, "/session/continue", `{"kind":"totp","secret":"123456"}`, asJson},
		{http.MethodPost, "/session/enrol", `{"kind":"totp"}`, asJson},
		{http.MethodGet, "/login", "", from},
		{http.MethodPost, "/recover", `{"address":"bob@fabrikam.com"}`, asJson},
		{http.MethodPost, "/redeem?at=" + d.fabrikam.String(), "token=rl_x", asForm},
		{http.MethodPost, "/redeem/second?at=" + d.fabrikam.String(), "continuation=vc_x&kind=totp&secret=123456", asForm},
		{http.MethodPost, "/confirm?at=" + d.fabrikam.String(), "token=x", asForm},
		{http.MethodPost, "/leave?at=" + d.fabrikam.String(), "token=x&confirm=bob", asForm},
		{http.MethodPost, "/device/begin", `{"name":"laptop","allow":["/roster.MeService/Get"]}`, asJson},
		{http.MethodPost, "/device/end", "", func(r *http.Request) { from(r); r.Header.Set("Authorization", "Bearer rt_x") }},
	} {
		d.mu.Lock()
		asked, mailed := len(d.asked), len(d.mail)
		d.mu.Unlock()

		code, body := b.do(t, road.method, road.path, road.body, road.with)
		x.Equal(http.StatusTooManyRequests, code, "%s %s was not counted: %s", road.method, road.path, body)
		// What a mailed link's page, which draws what it is answered, and
		// `roster sign-in` show.
		x.Equal("too many tries were made from here; try again in 60 minutes\n", body, "%s %s", road.method, road.path)

		d.mu.Lock()
		x.Equal(asked, len(d.asked), "%s %s asked roster past the allowance", road.method, road.path)
		x.Equal(mailed, len(d.mail), "%s %s mailed past the allowance", road.method, road.path)
		d.mu.Unlock()
	}

	// What a signed-in person's page and a terminal's poll ask is not counted.
	code, _ = b.do(t, http.MethodGet, "/providers", "", from)
	x.Equal(http.StatusOK, code)
	code, _ = b.do(t, http.MethodPost, "/device/poll", `{"device_code":"x"}`, asJson)
	x.Equal(http.StatusBadRequest, code)
	code, _ = b.do(t, http.MethodPost, "/roster.MeService/Get", `{}`, func(r *http.Request) {
		asJson(r)
		r.Header.Set("Connect-Protocol-Version", "1")
	})
	x.Equal(http.StatusUnauthorized, code)
}
