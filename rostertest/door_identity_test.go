package rostertest_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
	"github.com/lesomnus/roster/internal/doorbrowser"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

// Only the issuer is a fixture. Door obtains its own session cookie from
// the code exchange and checks the subject against the same roster as a key.
func signInAtWiki(t *testing.T, keys *bearer.Callers, who pdid.Id) (door.Site, *http.Cookie) {
	t.Helper()
	x := require.New(t)
	const origin = "https://" + wiki
	issuer := oidctest.New(t)
	issuer.SignInAs(who.String())
	issuer.Register(oidctest.Client{Id: "wiki", Secret: "local-test", Redirects: []string{origin + "/oidc/callback"}})
	var secret, seal doorbrowser.Secret
	x.NoError(secret.UnmarshalText([]byte("local-test")))
	x.NoError(seal.UnmarshalText([]byte(base64.StdEncoding.EncodeToString(make([]byte, 32)))))
	s, err := doorbrowser.Open(t.Context(), []doorbrowser.SiteConfig{{
		ID: "wiki", Origin: origin, Issuer: issuer.URL, ClientID: "wiki", ClientSecret: secret,
		Session: doorbrowser.SessionConfig{Seal: []doorbrowser.Secret{seal}},
	}}, doorbrowser.Secret{}, keys)
	x.NoError(err)
	t.Cleanup(func() { require.NoError(t, s.Close()) })

	begin := httptest.NewRecorder()
	s.ServeHTTP(begin, httptest.NewRequest(http.MethodGet, origin+"/oidc/login?next=/issues", nil))
	x.Equal(http.StatusFound, begin.Code)
	authorize := begin.Header().Get("Location")
	x.True(strings.HasPrefix(authorize, issuer.URL+"/"))
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(authorize)
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusFound, res.StatusCode)
	callback := httptest.NewRequest(http.MethodGet, res.Header.Get("Location"), nil)
	for _, c := range begin.Result().Cookies() {
		callback.AddCookie(c)
	}
	finish := httptest.NewRecorder()
	s.ServeHTTP(finish, callback)
	x.Equal(http.StatusSeeOther, finish.Code, finish.Body.String())
	x.Equal("/issues", finish.Header().Get("Location"))
	for _, c := range finish.Result().Cookies() {
		if c.MaxAge >= 0 && c.Value != "" {
			return s.Sites[wiki], c
		}
	}
	t.Fatal("no site session was issued")
	return nil, nil
}

// Keep both credentials and the clock unchanged while Roster's facts change.
// The app behind the proxy keys ownership on mail and uses the alias for display.
func TestDoorReadsTheSameVerifiedWorkAddressForTheBrowserAndKey(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	const (
		enter = "/door.Wiki/Enter"
		sub   = "X-Auth-Request-User"
		mail  = "X-Auth-Request-Email"
		name  = "X-Auth-Request-Preferred-Username"
		work  = "kim@office.example"
		other = "other.example.com"
	)
	e := rostertest.NewExternal(t, rostertest.App("door"), rostertest.Allow(bearer.Methods...), rostertest.Serves("/door.*/*"))
	e.Bind(t, e.Role(t, "reader", enter), e.Kim, nil)
	k := &clock{at: time.Now()}
	keys := callers(t, bearer.Config{At: e.Connect(t), Key: e.Key, Tenant: "acme", Now: k.Now})
	site, cookie := signInAtWiki(t, keys, e.Kim)
	d, err := door.New(door.Config{
		Keys: keys, App: "door", Account: "https://account.example.com",
		Browser: door.Browser{Sites: map[string]door.Site{wiki: site}},
		Headers: map[string]door.Says{sub: door.Identifier, name: door.Alias},
		Services: []door.Service{
			{ID: "profile", Hosts: []string{wiki}, Path: "/profile", Permission: enter},
			{ID: "issues", Hosts: []string{wiki, other}, Permission: enter,
				Headers: map[string]string{sub: "id", mail: "verified_email", name: "alias"},
				Email:   &door.EmailPolicy{Domain: "office.example"}},
		},
	})
	x.NoError(err)

	u := e.Server.Ungated
	kim := rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build()
	app := rstr.HolderRef_builder{Id: e.App.Bytes()}.Build()
	key, err := u.ApiKey().Issue(ctx, rstr.ApiKeyIssueRequest_builder{
		Holder: kim, App: app, Alias: "script", Scope: wiki + " read-only",
		DateExpired: timestamppb.New(k.Now().Add(time.Hour)),
	}.Build())
	x.NoError(err)
	ask := func(host, method, path string, byKey bool) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("X-Forwarded-Host", host)
		r.Header.Set("X-Forwarded-Method", method)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-Uri", path)
		if byKey {
			r.Header.Set("Authorization", "Bearer "+key.GetToken())
		} else {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		x.Empty(w.Header().Values("Authorization"))
		x.Empty(w.Header().Values("Cookie"))
		if w.Code != http.StatusOK {
			for _, field := range []string{sub, mail, name} {
				x.Empty(w.Header().Values(field))
			}
		}
		return w
	}
	check := func(path string, status int, email, alias string) {
		t.Helper()
		for _, byKey := range []bool{false, true} {
			w := ask(wiki, http.MethodGet, path, byKey)
			x.Equal(status, w.Code, "by key %t, %s", byKey, w.Body)
			if status == http.StatusOK {
				x.Equal([]string{e.Kim.String()}, w.Header().Values(sub))
				x.Equal([]string{alias}, w.Header().Values(name))
				if email == "" {
					x.Empty(w.Header().Values(mail))
				} else {
					x.Equal([]string{email}, w.Header().Values(mail))
				}
			}
		}
	}

	// The usual grants suffice for an alias. Add only the address list
	// to the door's own role set, leaving both the holder and the key alone.
	check("/profile", 200, "", "kim")
	role, err := u.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build(), Alias: "door-addresses",
		Methods: []string{rstr.EmailService_List_FullMethodName},
	}.Build())
	x.NoError(err)
	lookup, err := u.Binding().Add(ctx, rstr.BindingAddRequest_builder{Holder: app, Role: role.Ref()}.Build())
	x.NoError(err)

	add := func(who pdid.Id, address string, verified bool) *rstr.Email {
		t.Helper()
		in := rstr.EmailAddRequest_builder{Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build(), Address: address}
		if verified {
			in.DateVerified = timestamppb.Now()
		}
		v, err := u.Email().Add(ctx, in.Build())
		x.NoError(err)
		return v
	}
	// Same alias and mailbox in another tenant, another person at the
	// right domain in this tenant, and Kim's own personal address.
	add(e.Person(t, e.Beta, "kim"), work, true)
	add(e.Person(t, e.Acme, "lee"), "lee@office.example", true)
	add(e.Kim, "kim@home.example", true)
	check("/issues", 403, "", "")
	row := add(e.Kim, work, false)
	check("/issues", 403, "", "")
	_, err = u.Email().Patch(ctx, rstr.EmailPatchRequest_builder{
		Ref: row.Ref(), DateUpdated: row.GetDateUpdated(), DateVerified: timestamppb.Now(),
	}.Build())
	x.NoError(err)
	check("/issues", 200, work, "kim")

	v, err := u.Holder().Get(ctx, rstr.HolderGetRequest_builder{Ref: kim}.Build())
	x.NoError(err)
	_, err = u.Holder().Realias(ctx, rstr.HolderRealiasRequest_builder{
		Ref: kim, DateUpdated: v.GetDateUpdated(), Alias: "renamed",
	}.Build())
	x.NoError(err)
	check("/issues", 200, work, "renamed")
	x.Equal(http.StatusForbidden, ask(other, http.MethodGet, "/issues", true).Code)
	x.Equal(http.StatusForbidden, ask(wiki, http.MethodPost, "/issues", true).Code)

	alternate := add(e.Kim, "second@office.example", true)
	check("/issues", 403, "", "")
	_, err = u.Email().Erase(ctx, alternate.Ref())
	x.NoError(err)
	check("/issues", 200, work, "renamed")
	_, err = u.Email().Erase(ctx, row.Ref())
	x.NoError(err)
	check("/issues", 403, "", "")

	// Without its list grant the app can read only its own addresses.
	// Kim still has a verified work address and the original service role.
	add(e.Kim, "new@office.example", true)
	check("/issues", 200, "new@office.example", "renamed")
	_, err = u.Binding().Erase(ctx, lookup.Ref())
	x.NoError(err)
	check("/issues", 403, "", "")
	check("/profile", 200, "", "renamed")

	_, err = u.ApiKey().Revoke(ctx, rstr.ApiKeyRevokeRequest_builder{
		Ref: rstr.ApiKeyRef_builder{Id: key.GetKey().GetId()}.Build(),
	}.Build())
	x.NoError(err)
	k.turn(bearer.Ttl)
	x.Equal(http.StatusUnauthorized, ask(wiki, http.MethodGet, "/profile", true).Code)
	x.Equal(http.StatusOK, ask(wiki, http.MethodGet, "/profile", false).Code)
}
