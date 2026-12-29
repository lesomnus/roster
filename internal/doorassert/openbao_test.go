package doorassert

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/require"

	"github.com/lesomnus/roster/door"
)

func TestOpenBaoConfiguration(t *testing.T) {
	x := require.New(t)
	base := SignerConfig{Type: "openbao", Key: "door", Address: "https://bao.example.test:8200", Token: "private-fixture"}
	client, err := newOpenBao(base)
	x.NoError(err)
	x.Equal("https://bao.example.test:8200/v1/transit", client.base)
	for _, change := range []func(*SignerConfig){
		func(c *SignerConfig) { c.Address = "http://bao.example.test" },
		func(c *SignerConfig) { c.Address = "https://login@bao.example.test" },
		func(c *SignerConfig) { c.Address += "/path" },
		func(c *SignerConfig) { c.Address += "?option" },
		func(c *SignerConfig) { c.Address = "https://bao.example.test:70000" },
		func(c *SignerConfig) { c.Key = "" },
		func(c *SignerConfig) { c.Key = "a/b" },
		func(c *SignerConfig) { c.Mount = "../transit" },
		func(c *SignerConfig) { c.Mount = "a//b" },
		func(c *SignerConfig) { c.Token = "" },
		func(c *SignerConfig) { c.Token += "\r\nnext" },
		func(c *SignerConfig) { c.CA = "invalid" },
		func(c *SignerConfig) { c.Previous = []string{"local"} },
	} {
		c := base
		change(&c)
		_, err := newOpenBao(c)
		x.ErrorContains(err, "door.assertion.signer.")
		x.NotContains(err.Error(), base.Token)
	}
}

// A Transit rotation between reading the key and sending the signing
// input must still give the upstream a matching kid and signature.
func TestOpenBaoSigningAndRotation(t *testing.T) {
	x := require.New(t)
	private := map[int]*ecdsa.PrivateKey{}
	public := map[int]map[string]string{}
	for n := 1; n <= 3; n++ {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		x.NoError(err)
		der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
		x.NoError(err)
		public[n] = map[string]string{"public_key": string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))}
		private[n] = key
	}
	var reads, latest, minimum atomic.Int32
	latest.Store(1)
	minimum.Store(1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Vault-Token") != "fixture" {
			w.WriteHeader(403)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/team/transit/keys/door":
			reads.Add(1)
			version := int(latest.Load())
			keys := map[int]map[string]string{}
			for i := int(minimum.Load()); i <= version; i++ {
				keys[i] = public[i]
			}
			// The first read names key 1. Key 2 becomes current before sign.
			latest.CompareAndSwap(1, 2)
			json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{
				"name": "door", "type": "ecdsa-p256", "supports_signing": true,
				"latest_version": version, "min_decryption_version": minimum.Load(), "keys": keys,
			}})
		case "POST /v1/team/transit/sign/door/sha2-256":
			var in struct {
				Version    int    `json:"key_version"`
				Input      []byte `json:"input"`
				Marshaling string `json:"marshaling_algorithm"`
			}
			if json.NewDecoder(r.Body).Decode(&in) != nil || in.Marshaling != "jws" || len(in.Input) == 0 ||
				in.Version < int(minimum.Load()) || in.Version > int(latest.Load()) {
				w.WriteHeader(400)
				return
			}
			digest := sha256.Sum256(in.Input)
			rv, sv, err := ecdsa.Sign(rand.Reader, private[in.Version], digest[:])
			if err != nil {
				t.Error(err)
				w.WriteHeader(500)
				return
			}
			var sig [64]byte
			rv.FillBytes(sig[:32])
			sv.FillBytes(sig[32:])
			fmt.Fprintf(w, `{"data":{"key_version":%d,"signature":"vault:v%d:%s"}}`, in.Version, in.Version, base64.RawURLEncoding.EncodeToString(sig[:]))
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	conf := SignerConfig{Type: "openbao", Key: "door", Mount: "team/transit", Address: server.URL + "/", Token: "fixture\n",
		CA: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))}
	issuer, err := New(Config{Issuer: "https://door.example.test", Signer: conf})
	x.NoError(err)
	x.Zero(reads.Load())
	assertion := door.Assertion{Subject: "11111111-1111-4111-8111-111111111111", TenantID: "22222222-2222-4222-8222-222222222222",
		Audience: "handbook", Method: "GET", Host: "handbook.example.test", Until: time.Now().Add(time.Minute)}
	keys := func() []jose.JSONWebKey {
		w := httptest.NewRecorder()
		issuer.JWKS().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/.well-known/jwks.json", nil))
		x.Equal(200, w.Code)
		var jwks jose.JSONWebKeySet
		x.NoError(json.Unmarshal(w.Body.Bytes(), &jwks))
		return jwks.Keys
	}
	raw, err := issuer.Issue(t.Context(), assertion)
	x.NoError(err)
	issued, err := jose.ParseSigned(raw, []jose.SignatureAlgorithm{jose.ES256})
	x.NoError(err)
	overlap := keys()
	x.Len(overlap, 2)
	x.Equal(issued.Signatures[0].Header.KeyID, overlap[1].KeyID)
	_, err = issued.Verify(overlap[1])
	x.NoError(err)
	x.True(private[2].PublicKey.Equal(overlap[0].Key))
	next, err := issuer.Issue(t.Context(), assertion)
	x.NoError(err)
	updated, err := jose.ParseSigned(next, []jose.SignatureAlgorithm{jose.ES256})
	x.NoError(err)
	x.Equal(updated.Signatures[0].Header.KeyID, overlap[0].KeyID)
	_, err = updated.Verify(overlap[0])
	x.NoError(err)
	latest.Store(3)
	x.True(private[3].PublicKey.Equal(keys()[0].Key))
	minimum.Store(3)
	x.Len(keys(), 1)
}

func TestOpenBaoRequiresTheSelectedVersionAndItsSignature(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err)
	for _, answer := range []string{
		`{"key_version":2,"signature":"vault:v2:ignored"}`,
		`{"key_version":1,"signature":"vault:v2:ignored"}`,
		`{"key_version":1,"signature":"vault:v1:incomplete"}`,
		`{"key_version":1,"signature":"vault:v1:` + base64.RawURLEncoding.EncodeToString(make([]byte, 64)) + `"}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(w, `{"data":%s}`, answer)
		}))
		b, err := newOpenBao(SignerConfig{Type: "openbao", Key: "door", Address: server.URL, Token: "fixture"})
		require.NoError(t, err)
		s := transitSigner{bao: b, ctx: t.Context(), version: 1, key: &key.PublicKey}
		sig, err := s.SignPayload([]byte("fixture"), jose.ES256)
		server.Close()
		require.ErrorIs(t, err, errTransit)
		require.Empty(t, sig)
	}
}

func TestOpenBaoRefusalsAndErrors(t *testing.T) {
	x := require.New(t)
	var redirected atomic.Bool
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Store(true) }))
	defer destination.Close()
	for _, status := range []int{200, 307, 403, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			x := require.New(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", destination.URL)
				w.WriteHeader(status)
				fmt.Fprint(w, `{"errors":["private-fixture"]}`)
			}))
			defer server.Close()
			b, err := newOpenBao(SignerConfig{Type: "openbao", Key: "door", Address: server.URL, Token: "private-fixture"})
			x.NoError(err)
			_, err = b.keys(t.Context())
			x.ErrorIs(err, errTransit)
			x.NotContains(err.Error(), "private-fixture")
			s := transitSigner{bao: b, ctx: t.Context(), version: 1}
			_, err = s.SignPayload([]byte("private-input"), jose.ES256)
			x.ErrorIs(err, errTransit)
			x.NotContains(err.Error(), "private-input")
			x.NotContains(err.Error(), "private-fixture")
			_, err = s.SignPayload(nil, jose.ES384)
			x.ErrorIs(err, jose.ErrUnsupportedAlgorithm)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			_, err = b.signer(ctx)
			x.ErrorIs(err, errTransit)
		})
	}
	x.False(redirected.Load())
}
