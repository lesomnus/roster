package rostertest_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
	"github.com/lesomnus/roster/internal/doorassert"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

// Kim has no entry role at Door. One route accepts her signed identity
// and applies its own policy. Another on the same host requires a grant.
func TestDoorLetsTheDownstreamDecideWithoutAnEntryRole(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	const (
		host     = "docs.example.com"
		issuer   = "https://door.example.com"
		audience = "page-docs"
		address  = "kim@example.com"
		enter    = "/door.Wiki/Enter"
	)
	e := rostertest.NewExternal(t, rostertest.App("door"), rostertest.Serves("/door.*/*"),
		rostertest.Allow(append(slices.Clone(bearer.Methods), rstr.EmailService_List_FullMethodName)...))
	k := &clock{at: time.Now()}
	keyEnd := k.Now().Add(10 * time.Minute)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	x.NoError(err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	x.NoError(err)
	signer, err := doorassert.New(doorassert.Config{
		Issuer: issuer,
		Signer: doorassert.SignerConfig{Key: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))},
	})
	x.NoError(err)
	d, err := door.New(door.Config{
		Keys: callers(t, bearer.Config{At: e.Connect(t), Key: e.Key, Tenant: "acme", Now: k.Now}),
		App:  "door", Account: "https://account.example.com", Issuer: signer, Now: k.Now,
		Services: []door.Service{
			{ID: "docs", Hosts: []string{host}, Path: "/docs", Authorization: "downstream", Headers: map[string]string{},
				Assertion: &door.AssertionPolicy{Audience: audience, Claims: []string{"email"}, Email: &door.EmailPolicy{Domain: "example.com"}}},
			{ID: "members", Hosts: []string{host}, Path: "/members", Permission: enter},
		},
	})
	x.NoError(err)
	kim := rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build()
	as, err := rostertest.Bearer(e.Admin)(ctx)
	x.NoError(err)
	keys := rstr.NewApiKeyServiceClient(e.Dial(t))
	issue := func(alias, scope string, methods ...string) *rstr.ApiKeyIssueResponse {
		t.Helper()
		v, err := keys.Issue(as, rstr.ApiKeyIssueRequest_builder{
			Holder: kim, App: rstr.HolderRef_builder{Id: e.App.Bytes()}.Build(), Alias: alias, Scope: scope,
			Methods: methods, DateExpired: timestamppb.New(keyEnd),
		}.Build())
		x.NoError(err)
		return v
	}
	ask := func(v *rstr.ApiKeyIssueResponse, method, path string, want int) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("X-Forwarded-Host", host)
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-Method", method)
		r.Header.Set("X-Forwarded-Uri", path)
		r.Header.Set("Authorization", "Bearer "+v.GetToken())
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		x.Equal(want, w.Code, w.Body.String())
		for _, h := range []string{"Authorization", "Cookie", "X-Auth-Request-User", "X-Auth-Request-Email"} {
			x.Empty(w.Header().Values(h))
		}
		if want != 200 {
			x.Empty(w.Header().Values(door.AssertionHeader))
			return ""
		}
		x.Len(w.Header().Values(door.AssertionHeader), 1)
		return w.Header().Get(door.AssertionHeader)
	}

	// Only the site's email rule changes between these requests.
	allow := map[string]bool{address: true}
	site := func(v *rstr.ApiKeyIssueResponse, method string) int {
		t.Helper()
		raw := ask(v, method, "/docs/guide", 200)
		token, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.ES256})
		x.NoError(err)
		x.Equal("door-assertion+jwt", token.Headers[0].ExtraHeaders[jose.HeaderType])
		var a struct {
			jwt.Claims
			Tenant   string `json:"tenant_id"`
			Host     string `json:"host"`
			Method   string `json:"method"`
			Email    string `json:"email"`
			Verified bool   `json:"email_verified"`
		}
		x.NoError(token.Claims(&key.PublicKey, &a))
		x.NoError(a.ValidateWithLeeway(jwt.Expected{Issuer: issuer, Subject: e.Kim.String()}, 0))
		x.Equal(jwt.Audience{audience}, a.Audience)
		x.Equal(e.Acme.String(), a.Tenant)
		x.Equal(host, a.Host)
		x.Equal(method, a.Method)
		x.NotNil(a.Expiry)
		x.NotNil(a.IssuedAt)
		x.Positive(a.Expiry.Time().Sub(a.IssuedAt.Time()))
		x.LessOrEqual(a.Expiry.Time().Sub(a.IssuedAt.Time()), 30*time.Second)
		x.False(a.Expiry.Time().After(keyEnd))
		if !a.Verified || !allow[a.Email] {
			return http.StatusForbidden
		}
		return http.StatusOK
	}

	script := issue("script", host+" read-only")
	x.Empty(script.GetKey().GetMethods())
	mail := e.Server.Ungated.Email()
	row, err := mail.Add(ctx, rstr.EmailAddRequest_builder{Holder: kim, Address: address}.Build())
	x.NoError(err)
	ask(script, "GET", "/docs", 403)
	_, err = mail.Patch(ctx, rstr.EmailPatchRequest_builder{Ref: row.Ref(), DateUpdated: row.GetDateUpdated(), DateVerified: timestamppb.Now()}.Build())
	x.NoError(err)
	x.Equal(200, site(script, "GET"))
	delete(allow, address)
	x.Equal(403, site(script, "GET"))
	allow[address] = true
	x.Equal(200, site(script, "HEAD"))
	ask(script, "GET", "/members", 403)
	ask(script, "GET", "/unregistered", 403)
	ask(script, "POST", "/docs", 403)
	ask(issue("elsewhere", "other.example.com read-only"), "GET", "/docs", 403)
	ask(issue("limited", host+" read-only", enter), "GET", "/docs", 403)

	e.Suspend(t, e.Kim)
	ask(script, "GET", "/docs", 401)
	e.Reinstate(t, e.Kim)
	x.Equal(200, site(script, "GET"))
	_, err = keys.Revoke(as, rstr.ApiKeyRevokeRequest_builder{Ref: script.GetKey().Ref()}.Build())
	x.NoError(err)
	ask(script, "GET", "/docs", 401)
	next := issue("replacement", host+" read-only")
	x.Equal(200, site(next, "GET"))
	k.turn(10 * time.Minute)
	ask(next, "GET", "/docs", 401)
}
