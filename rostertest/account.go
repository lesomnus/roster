package rostertest

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/web"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// acmeName is the name the account app [External.Account] stands up fronts
// acme at: the host a request arrives under, which is how the account app
// finds its tenant.
const acmeName = "acme.test"

// Account is the account app in front of an [External] roster, with the
// terminal's sign-in switched on: the other end of what an app's server
// relays with `terminal.Account` (`Begin`, `Poll`, `Wait`), and somebody there
// to say yes or no to it.
//
// It is the real one, `account.New`, built as the account app's own tests
// build theirs, and with the least of what they build that a terminal's
// sign-in needs: one tenant, acme, at `acme.test`, and no mail. Two apps each
// kept a made-up one instead, and one of them answered as an older account
// app did while its tests passed.
type Account struct {
	// At and Http are what `terminal.Account{At, Http}` takes: the account
	// app's address, and a client that reaches it as acme's name, whatever
	// address the test server is on.
	At   string
	Http *http.Client

	e *External
}

// Account stands the account app up over this roster, once, and stops it when
// the test ends.
//
// The rows are written at the box, before the app starts and reads them: a
// deployment key of the app's own on the control plane, allowed
// [account.Resolving]; in acme a holder the key is answered as, whose role
// names [account.Calls], and the nomination between them; and the name acme
// is reached at. What `roster account provision` writes, by hand, as
// `account`'s tests write it.
func (e *External) Account(t testing.TB) *Account {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	s := e.Server

	deployed, err := cmd.HolderNamed(ctx, s.Control, "account")
	x.NoError(err)
	key, sum, err := keys.Mint(keys.PrefixDeployment)
	x.NoError(err)
	_, err = s.Control.Ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
		Holder: holderRef(deployed), Alias: "account", Secret: sum, Methods: account.Resolving,
	}.Build())
	x.NoError(err)

	acme := tenantRef(e.Acme)
	_, err = s.Ungated.Host().Add(ctx, rstr.HostAddRequest_builder{Tenant: acme, Name: acmeName}.Build())
	x.NoError(err)
	front, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: acme, Alias: "account"}.Build())
	x.NoError(err)
	r, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: acme, Alias: "front-door", Methods: account.Calls}.Build())
	x.NoError(err)
	_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: r.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Nomination().Add(ctx, rstr.NominationAddRequest_builder{
		Tenant: acme, BorrowerId: deployed.Bytes(), Name: "account",
		ActsAs: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
	}.Build())
	x.NoError(err)

	// The same server over Connect, which the page's calls are handed on to.
	h, err := web.New(config.ServerConfig{Http: config.HttpConfig{AllowWeb: true}}, e.grpc)
	x.NoError(err)
	up := httptest.NewServer(h)
	t.Cleanup(up.Close)
	connect, err := url.Parse(up.URL)
	x.NoError(err)

	app := httptest.NewUnstartedServer(nil)
	base, err := url.Parse("http://" + app.Listener.Addr().String())
	x.NoError(err)

	seal := make([]byte, authsession.KeySize)
	_, err = rand.Read(seal)
	x.NoError(err)
	sealed, err := authsession.NewSealed(seal)
	x.NoError(err)

	a, err := account.New(ctx, account.Config{
		Roster:   e.Addr,
		Connect:  connect,
		Insecure: true,
		Key:      key,
		Base:     base,
		// Over plain http, so a cookie without `Secure`, which this client
		// sends back.
		Sessions:       authsession.New(sealed, authsession.Insecure()),
		InsecureCookie: true,
		Terminal:       true,
	})
	x.NoError(err)
	t.Cleanup(func() { a.Close() })

	app.Config.Handler = a.Handler()
	app.Start()
	t.Cleanup(app.Close)

	return &Account{At: app.URL, Http: &http.Client{Transport: named{}}, e: e}
}

// Approve is `who`, signed in at the account app, saying yes to the code a
// terminal was shown -- by the account app's own routes, as its page does it.
//
// They sign in by a password issued them now ([External.Password]), which,
// as `Credential.Issue` does, signs them out of everything issued them
// before.
func (a *Account) Approve(t testing.TB, userCode string, who pdid.Id) {
	t.Helper()
	code, body := a.answer(t, who, `{"user_code":"`+userCode+`"}`)
	require.Equal(t, http.StatusOK, code, body)
}

// Deny is `who`, signed in at the account app, saying no to the code a
// terminal was shown, as [Account.Approve] says yes.
func (a *Account) Deny(t testing.TB, userCode string, who pdid.Id) {
	t.Helper()
	code, body := a.answer(t, who, `{"user_code":"`+userCode+`","deny":true}`)
	require.Equal(t, http.StatusNoContent, code, body)
}

// answer signs `who` in with a password in a browser of their own, and posts
// their answer to `/device/approve`.
func (a *Account) answer(t testing.TB, who pdid.Id, answer string) (int, string) {
	t.Helper()
	x := require.New(t)

	v, err := a.e.Server.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref:    holderRef(who),
		Select: rstr.HolderSelect_builder{Alias: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	alias, password := v.GetAlias(), a.e.Password(t, who)

	jar, err := cookiejar.New(nil)
	x.NoError(err)
	browser := &http.Client{Jar: jar, Transport: named{}}

	in, err := json.Marshal(map[string]string{"alias": alias, "password": password})
	x.NoError(err)
	code, body := a.post(t, browser, "/session", string(in))
	x.Equal(http.StatusNoContent, code, body)

	return a.post(t, browser, "/device/approve", answer)
}

func (a *Account) post(t testing.TB, cl *http.Client, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, a.At+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	res, err := cl.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)

	return res.StatusCode, string(out)
}

// named makes every request arrive under [acmeName], whatever address the test
// server is on: the account app finds its tenant by the host.
type named struct{}

func (named) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Host = acmeName

	return http.DefaultTransport.RoundTrip(r)
}
