package account_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/account"
	rstr "github.com/lesomnus/roster/rstr"
)

// trip is a browser's round trip through a directory, from `path` at this
// app: every address it was sent to on the way, and where it ended with what
// it was answered there.
type trip struct {
	status int
	body   string
	hops   []*url.URL
	end    *url.URL
}

func (b *browser) trip(t *testing.T, method, path string) trip {
	t.Helper()
	x := require.New(t)

	out := trip{}
	follow := b.CheckRedirect
	b.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		out.hops = append(out.hops, req.URL)

		return follow(req, via)
	}
	defer func() { b.CheckRedirect = follow }()

	req, err := http.NewRequestWithContext(t.Context(), method, b.base+path, nil)
	x.NoError(err)
	req.Host = b.host
	res, err := b.Do(req)
	x.NoError(err)
	defer res.Body.Close()
	body, err := io.ReadAll(res.Body)
	x.NoError(err)

	out.status, out.body, out.end = res.StatusCode, string(body), res.Request.URL

	return out
}

// toTheDirectory is every address of the round trip but where it ended: the
// provider's, and the provider's way back to `/callback`. None of them is
// this app's page, and a terminal's code is in none of them.
func (v trip) toTheDirectory() []*url.URL {
	if len(v.hops) == 0 {
		return nil
	}

	return v.hops[:len(v.hops)-1]
}

// TestATerminalsCodeIsStillThereAfterSigningInThroughADirectory is #767.
//
// Somebody who follows a terminal's complete address, `/device?user_code=…`,
// before they are signed in signs in at the page it sends them to. A password
// answers in place and the page keeps the code; a directory takes the browser
// away, and the page it came back to had none. The page hands the code to the
// provider's link, `start` keeps it with the round trip, and `callback` ends
// at the page with it again -- in capitals, as it is matched -- for the page
// to fill in. What the directory is sent and sends back carries nothing of it:
// it is held under the state cookie and nowhere else.
func TestATerminalsCodeIsStillThereAfterSigningInThroughADirectory(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited(), terminal)
	mints(t, d)

	code, body := d.browser(t, "contoso.test").do(t, http.MethodPost, "/device/begin",
		`{"name":"laptop","allow":["/roster.MeService/Get"]}`, nil)
	x.Equal(http.StatusOK, code, body)
	var began struct {
		UserCode string `json:"user_code"`
	}
	x.NoError(json.Unmarshal([]byte(body), &began))

	d.idp.Subject = "3001"
	d.idp.Claims = map[string]any{"email": "erin@contoso.com", "email_verified": true}

	her := d.browser(t, "contoso.test")
	v := her.trip(t, http.MethodGet, "/login?connection=example&user_code="+url.QueryEscape(strings.ToLower(began.UserCode)))
	x.Equal(http.StatusOK, v.status, v.body)
	x.Equal("/", v.end.Path)
	x.Equal(url.Values{"user_code": {began.UserCode}}, v.end.Query(), "the page was not handed the code: %s", v.end)

	x.NotEmpty(v.toTheDirectory())
	for _, at := range v.toTheDirectory() {
		x.NotContains(strings.ToUpper(at.String()), strings.ToUpper(began.UserCode), "the directory saw the code: %s", at)
		x.NotContains(at.String(), "user_code", "the directory saw the code: %s", at)
	}
	x.Equal(d.idp.URL+"/authorize", v.toTheDirectory()[0].Scheme+"://"+v.toTheDirectory()[0].Host+v.toTheDirectory()[0].Path)

	// Signed in, and the code is the one the terminal is waiting on: the page
	// asks what it is for, as it does with a code it loads with.
	code, body = her.do(t, http.MethodGet, "/device/pending?user_code="+v.end.Query().Get("user_code"), "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"laptop"`)
}

// TestACodeThatIsNotShapedLikeOneIsNotCarried: a `user_code` is kept with
// the round trip only where it is what a terminal is given -- eight letters of
// the alphabet a code is written in, a dash in the middle. Anything else is
// dropped and nothing is said: the sign-in goes on, and ends at the page as it
// did without one. It is not looked up, since nobody is signed in yet to count
// a wrong one against.
func TestACodeThatIsNotShapedLikeOneIsNotCarried(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited(), terminal)

	d.idp.Subject = "3001"
	d.idp.Claims = map[string]any{"email": "erin@contoso.com", "email_verified": true}

	for _, v := range []string{
		"BCDF-GHJ",   // too short
		"BCDF-GHJKL", // too long
		"BCDF-GHJA",  // a letter outside the alphabet
		"BCDF-GHJ0",  // and a figure
		"BCDFGHJK",   // no dash
		"BCD-FGHJK",  // the dash elsewhere
		"BCDF\nGHJ",  // a line break
		"BCDF-\nGHJ", // and with the dash
		"BCDF/GHJK",  // a slash
		"BCDF-GH/J",  // and with the dash
	} {
		got := d.browser(t, "contoso.test").trip(t, http.MethodGet, "/login?connection=example&user_code="+url.QueryEscape(v))
		x.Equal(http.StatusOK, got.status, "%q: %s", v, got.body)
		x.Equal("/", got.end.Path, "%q", v)
		x.Empty(got.end.RawQuery, "%q was carried: %s", v, got.end)
	}

	// And one that is, as somebody might have pasted it.
	got := d.browser(t, "contoso.test").trip(t, http.MethodGet, "/login?connection=example&user_code="+url.QueryEscape(" bcdf-ghjk\n"))
	x.Equal(http.StatusOK, got.status, got.body)
	x.Equal(url.Values{"user_code": {"BCDF-GHJK"}}, got.end.Query())
}

// TestATripThatEndsElsewhereCarriesNoCode: only a sign-in that ends at this
// page carries a terminal's code. A link to an account of somebody signed in
// already ends where it ended, with its word for how it went, and one started
// from the tenant's user console goes back there, which has nowhere to put a
// code -- each given one, and each carrying nothing of it.
func TestATripThatEndsElsewhereCarriesNoCode(t *testing.T) {
	const given = "&user_code=BCDF-GHJK"

	t.Run("a link", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited(), terminal)

		d.idp.Subject = "3001"
		d.idp.Claims = map[string]any{"email": "erin@contoso.com", "email_verified": true}
		b := d.browser(t, "contoso.test")
		signedIn := b.trip(t, http.MethodGet, "/login?connection=example")
		x.Equal(http.StatusOK, signedIn.status, signedIn.body)

		d.idp.Subject = "3002"
		v := b.trip(t, http.MethodPost, "/ways?connection=other"+given)
		x.Equal(http.StatusOK, v.status, v.body)
		x.Equal("/", v.end.Path)
		x.Equal(url.Values{"link": {"ok"}, "at": {"other"}}, v.end.Query(), "the link ended elsewhere: %s", v.end)
	})

	t.Run("a sign-in from the user console", func(t *testing.T) {
		x := require.New(t)
		d := serve(t, account.Invited(), terminal)
		_, err := d.ungated.Host().Add(t.Context(), rstr.HostAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(), Name: "console.contoso.test",
		}.Build())
		x.NoError(err)
		d.names(t, d.contoso, d.app.URL)

		d.idp.Subject = "3001"
		d.idp.Claims = map[string]any{"email": "erin@contoso.com", "email_verified": true}

		b := d.browser(t, "contoso.test")
		follow := b.CheckRedirect
		b.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if req.URL.Host == "console.contoso.test" {
				return http.ErrUseLastResponse
			}

			return follow(req, via)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet,
			d.app.URL+"/login?connection=example&next="+url.QueryEscape("http://console.contoso.test")+given, nil)
		x.NoError(err)
		req.Host = "contoso.test"
		res, err := b.Do(req)
		x.NoError(err)
		res.Body.Close()
		x.Equal(http.StatusFound, res.StatusCode)

		to, err := url.Parse(res.Header.Get("Location"))
		x.NoError(err)
		x.Equal("http://console.contoso.test/callback", to.Scheme+"://"+to.Host+to.Path)
		x.Len(to.Query(), 1, "the user console was handed more than its link: %s", to)
		x.True(strings.HasPrefix(to.Query().Get("link"), "rl_"), "no link for the user console in %q", to)
	})
}

// TestARefusedSignInCarriesNoCode: a sign-in the callback refuses says what it
// said, and nothing of a code it was given: the code is carried only to the
// end that leaves somebody signed in at the page. It is good until it lapses,
// and they open the terminal's address again.
func TestARefusedSignInCarriesNoCode(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited(), terminal)

	// Somebody nobody invited.
	d.idp.Subject = "4001"
	d.idp.Claims = map[string]any{"email": "stranger@elsewhere.test", "email_verified": true}

	v := d.browser(t, "contoso.test").trip(t, http.MethodGet, "/login?connection=example&user_code=BCDF-GHJK")
	x.Equal(http.StatusForbidden, v.status, v.body)
	x.Equal("this account has not been invited\n", v.body)
	x.True(strings.HasPrefix(v.end.Path, "/callback/"), "the refusal was not the callback's: %s", v.end)
	x.NotContains(v.end.String(), "user_code")
	x.NotContains(v.end.String(), "BCDF-GHJK")
}
