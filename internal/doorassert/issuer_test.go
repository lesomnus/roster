package doorassert

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/door"
)

func localFixture(t *testing.T) (Config, *ecdsa.PrivateKey) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	raw, err := x509.MarshalPKCS8PrivateKey(k)
	require.NoError(t, err)
	return Config{
		Issuer: "https://door.example.com",
		Signer: SignerConfig{Key: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}))},
	}, k
}

func previousPEM(t *testing.T, k *ecdsa.PrivateKey) string {
	t.Helper()
	raw, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: raw}))
}

func exampleRequest(now time.Time) door.Assertion {
	return door.Assertion{
		Subject:  "218c1a99-8581-4729-80a1-f2dea59dc3d0",
		TenantID: "f752cdde-3682-4241-a6dd-2856ca0b03af",
		Host:     "docs.example.com", Method: "GET", Audience: "urn:page:docs",
		Until: now.Add(time.Hour),
	}
}

func publicSet(t *testing.T, i *Issuer) jose.JSONWebKeySet {
	t.Helper()
	w := httptest.NewRecorder()
	i.JWKS().ServeHTTP(w, httptest.NewRequest("GET", "/.well-known/jwks.json", nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "application/jwk-set+json", w.Header().Get("Content-Type"))
	require.Equal(t, strconv.Itoa(w.Body.Len()), w.Header().Get("Content-Length"))
	var set jose.JSONWebKeySet
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &set))
	require.NotEmpty(t, set.Keys)
	for _, key := range set.Keys {
		require.True(t, key.IsPublic())
		require.Equal(t, "ES256", key.Algorithm)
		require.Equal(t, "sig", key.Use)
		sum, err := key.Thumbprint(crypto.SHA256)
		require.NoError(t, err)
		require.Equal(t, base64.RawURLEncoding.EncodeToString(sum), key.KeyID)
	}
	return set
}

func checkToken(t *testing.T, raw string, set jose.JSONWebKeySet) map[string]any {
	t.Helper()
	token, err := jose.ParseSignedCompact(raw, []jose.SignatureAlgorithm{jose.ES256})
	require.NoError(t, err)
	kid := token.Signatures[0].Protected.KeyID
	keys := set.Key(kid)
	require.Len(t, keys, 1)
	payload, err := token.Verify(keys[0])
	require.NoError(t, err)

	encoded, _, _ := strings.Cut(raw, ".")
	header, err := base64.RawURLEncoding.DecodeString(encoded)
	require.NoError(t, err)
	var got map[string]string
	require.NoError(t, json.Unmarshal(header, &got))
	require.Equal(t, map[string]string{"typ": "door-assertion+jwt", "alg": "ES256", "kid": kid}, got)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(payload, &fields))
	return fields
}

func TestServiceAssertionContract(t *testing.T) {
	cfg, _ := localFixture(t)
	i, err := New(cfg)
	require.NoError(t, err)
	now := time.Unix(1800000000, 750000000)
	i.now = func() time.Time { return now }
	keys := publicSet(t, i)
	require.Len(t, keys.Keys, 1)
	a := exampleRequest(now)
	want := map[string]any{
		"iss": cfg.Issuer, "sub": a.Subject, "tenant_id": a.TenantID,
		"aud": a.Audience, "host": a.Host, "method": a.Method,
		"iat": float64(now.Unix()), "exp": float64(now.Unix() + 30),
	}
	check := func() {
		t.Helper()
		raw, err := i.Issue(t.Context(), a)
		require.NoError(t, err)
		require.Equal(t, want, checkToken(t, raw, keys))
	}
	check()

	a.Method = "HEAD"
	a.Until = now.Add(4 * time.Second)
	a.Groups, a.Identities = []string{}, []string{}
	want["method"], want["exp"] = "HEAD", float64(a.Until.Unix())
	want["groups"], want["identities"] = []any{}, []any{}
	check()

	a.Email = "test@example.com"
	a.Groups, a.Identities = []string{"readers"}, []string{"github:1234"}
	want["email"], want["email_verified"] = a.Email, true
	want["groups"], want["identities"] = []any{"readers"}, []any{"github:1234"}
	check()
}

func TestOverlapDuringLocalRotation(t *testing.T) {
	old, previous := localFixture(t)
	first, err := New(old)
	require.NoError(t, err)
	a := exampleRequest(time.Now())
	oldToken, err := first.Issue(t.Context(), a)
	require.NoError(t, err)
	cfg, current := localFixture(t)
	der, err := x509.MarshalECPrivateKey(current)
	require.NoError(t, err)
	cfg.Signer = SignerConfig{
		Type: "local", Key: string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})),
		Previous: []string{previousPEM(t, previous)},
	}
	cfg.TTL = 10 * time.Second
	second, err := New(cfg)
	require.NoError(t, err)
	both := publicSet(t, second)
	require.Len(t, both.Keys, 2)
	checkToken(t, oldToken, both)
	cfg.Signer.Previous = nil
	third, err := New(cfg)
	require.NoError(t, err)
	only := publicSet(t, third)
	require.Len(t, only.Keys, 1)
	require.Empty(t, only.Key(publicSet(t, first).Keys[0].KeyID))
	newToken, err := second.Issue(t.Context(), a)
	require.NoError(t, err)
	checkToken(t, newToken, both)
	claims := checkToken(t, newToken, only)
	require.Equal(t, float64(10), claims["exp"].(float64)-claims["iat"].(float64))
}

func TestLocalSignerRejectsAmbiguousKeysAndConfiguration(t *testing.T) {
	valid, current := localFixture(t)
	pub := previousPEM(t, current)
	other, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	require.NoError(t, err)
	der, err := x509.MarshalPKCS8PrivateKey(other)
	require.NoError(t, err)
	wrong := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	check := func(c Config) {
		t.Helper()
		err := c.Validate()
		require.Error(t, err)
		require.NotContains(t, err.Error(), "BEGIN")
		require.NotContains(t, err.Error(), "sensitive")
	}
	for _, signer := range []SignerConfig{
		{}, {Key: "sensitive"}, {Key: pub}, {Key: wrong},
		{Key: "sensitive\n" + valid.Signer.Key}, {Key: valid.Signer.Key + valid.Signer.Key},
		{Key: valid.Signer.Key, Previous: []string{valid.Signer.Key}},
		{Key: valid.Signer.Key, Previous: []string{pub}},
		{Key: valid.Signer.Key, Previous: []string{previousPEM(t, other)}},
		{Type: "local", Key: valid.Signer.Key, Token: "sensitive"},
		{Type: "sensitive", Key: valid.Signer.Key},
	} {
		check(Config{Issuer: valid.Issuer, Signer: signer})
	}
	for _, issuer := range []string{"", "relative", "http://example.com", "https://sensitive@host", "https://example.com:65536", "https://example.com:", "https://host?token=sensitive", "https://host#fragment"} {
		check(Config{Issuer: issuer, Signer: valid.Signer})
	}
	for _, ttl := range []time.Duration{time.Millisecond, -time.Second, 31 * time.Second} {
		check(Config{Issuer: valid.Issuer, Signer: valid.Signer, TTL: ttl})
	}
	for _, issuer := range []string{valid.Issuer, "https://auth.example.com/door", "http://localhost:4183", "http://[::1]:4183", "http://127.0.0.1:4183"} {
		require.NoError(t, (Config{Issuer: issuer, Signer: valid.Signer, TTL: time.Second}).Validate())
	}
}

func TestSigningStopsAtTheCredentialBoundary(t *testing.T) {
	cfg, _ := localFixture(t)
	i, err := New(cfg)
	require.NoError(t, err)
	now := time.Unix(1800000000, 0)
	i.now = func() time.Time { return now }
	refuse := func(ctx context.Context, a door.Assertion) {
		t.Helper()
		raw, err := i.Issue(ctx, a)
		require.ErrorIs(t, err, errIssue)
		require.Empty(t, raw)
	}
	for _, change := range []func(*door.Assertion){
		func(a *door.Assertion) { a.Until = now },
		func(a *door.Assertion) { a.Until = now.Add(999 * time.Millisecond) },
		func(a *door.Assertion) { a.Subject = "sensitive" },
		func(a *door.Assertion) { a.TenantID = "" },
		func(a *door.Assertion) { a.Host = "*" },
		func(a *door.Assertion) { a.Audience = "a,b" },
		func(a *door.Assertion) { a.Method = "POST" },
		func(a *door.Assertion) { a.Groups = []string{strings.Repeat("sensitive", 1024)} },
	} {
		a := exampleRequest(now)
		change(&a)
		refuse(t.Context(), a)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	a := exampleRequest(now)
	refuse(ctx, a)
	i.signer = func(context.Context) (jose.Signer, error) { return nil, errors.New("sensitive") }
	refuse(t.Context(), a)
	i, err = New(cfg)
	require.NoError(t, err)
	a.Until = now.Add(2 * time.Second)
	i.now = func() time.Time { return now }
	sign := i.signer
	i.signer = func(ctx context.Context) (jose.Signer, error) {
		now = a.Until
		return sign(ctx)
	}
	refuse(t.Context(), a)
}

func TestPublicKeysAreReadOnlyAndReturnNoPartialSet(t *testing.T) {
	cfg, k := localFixture(t)
	i, err := New(cfg)
	require.NoError(t, err)
	handler := i.JWKS()
	check := func(method string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(method, "/.well-known/jwks.json", nil))
		require.Equal(t, status, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.Empty(t, w.Body.String())
		return w
	}
	require.NotEmpty(t, check("HEAD", 200).Header().Get("Content-Length"))
	require.Equal(t, "GET, HEAD", check("POST", 405).Header().Get("Allow"))
	for _, bad := range [][]*ecdsa.PublicKey{nil, {&k.PublicKey, nil}, {&k.PublicKey, &k.PublicKey}} {
		i.keys = func(context.Context) ([]*ecdsa.PublicKey, error) { return bad, nil }
		check("GET", 503)
	}
	i.keys = func(context.Context) ([]*ecdsa.PublicKey, error) { return nil, errors.New("sensitive") }
	check("GET", 503)
}

func TestConcurrentSigningUsesOneLocalKey(t *testing.T) {
	cfg, _ := localFixture(t)
	i, err := New(cfg)
	require.NoError(t, err)
	a := exampleRequest(time.Now())
	keys := publicSet(t, i)
	for n := range 12 {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			t.Parallel()
			v := a
			v.Audience = "docs-" + strconv.Itoa(n)
			token, err := i.Issue(t.Context(), v)
			require.NoError(t, err)
			require.Equal(t, v.Audience, checkToken(t, token, keys)["aud"])
		})
	}
}
