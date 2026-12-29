package cmd_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/require"
)

const signedSite = `
  services:
    - id: docs
      hosts: [docs.example.com]
      permission: /door.Docs/Enter
      assertion:
        audience: docs
        claims: [email, groups, identities]
        email:
          domain: office.example
        group_client: docs-client
        identity_providers: [github]
  assertion:
    issuer: https://door.example.com
    ttl: 15s
    signer:
`

func TestDoorPublicKeysUseTheirOwnListener(t *testing.T) {
	x := require.New(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	x.NoError(err)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	x.NoError(err)
	file := filepath.Join(t.TempDir(), "door.pem")
	text := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	x.NoError(os.WriteFile(file, text, 0600))
	base := `door:
  addr: :4181
  connect: https://roster.example.com
  account: https://account.example.com
  key: rt_local
  app: door
`
	block := base + signedSite + "      key: ${file:" + file + "}\n"
	c, printed, err := rosterSays(t, block, "config")
	x.NoError(err)
	x.Contains(printed, "${file:"+file+"}")
	x.NotContains(printed, "PRIVATE KEY")
	x.NotNil(c.Door.Assertion)
	x.Equal("127.0.0.1:4183", c.Door.Assertion.KeyAddr())
	x.Equal(15*time.Second, c.Door.Assertion.TTL)
	x.Equal("docs-client", c.Door.Services[0].Assertion.GroupClient)
	x.Equal([]string{"github"}, c.Door.Services[0].Assertion.IdentityProviders)
	x.NoError(c.Meant())
	h, err := c.Door.Handlers(nil, nil)
	x.NoError(err)
	x.NotNil(h.JWKS)

	request := func(handler http.Handler, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w
	}
	const jwks = "/.well-known/jwks.json"
	keys := request(h.JWKS, jwks)
	x.Equal(200, keys.Code)
	var public jose.JSONWebKeySet
	x.NoError(json.Unmarshal(keys.Body.Bytes(), &public))
	x.Len(public.Keys, 1)
	x.True(public.Keys[0].IsPublic())
	x.Equal("ES256", public.Keys[0].Algorithm)
	x.NotContains(keys.Body.String(), "PRIVATE KEY")
	x.Equal(404, request(h.JWKS, "/").Code)
	x.NotEqual(200, request(h.ForwardAuth, jwks).Code)

	for _, addr := range []string{":4181", "invalid", ":99999"} {
		c.Door.Assertion.JWKSAddr = addr
		x.ErrorContains(c.Door.Meant(), "door.assertion.jwks_addr")
	}
	missing := strings.Replace(block, file, file+".missing", 1)
	bad, _, err := rosterSays(t, missing, "config")
	x.NoError(err)
	x.ErrorContains(bad.Door.Meant(), "door.assertion.signer.key")
	disabled, _, err := rosterSays(t, base, "config")
	x.NoError(err)
	x.Nil(disabled.Door.Assertion)
	ordinary, err := disabled.Door.Handlers(nil, nil)
	x.NoError(err)
	x.Nil(ordinary.JWKS)
}

func TestDoorDownstreamAuthorizationRequiresExplicitSignedService(t *testing.T) {
	const entry = "      permission: /door.Docs/Enter"
	const downstream = "      authorization: downstream"
	const signing = "      key: ${file:"
	base := strings.Replace(doorBlock("unused"), "${file:unused}", "rk_test", 1)
	config := base + signedSite + signing + startCertificateOf(t).key + "}\n"
	read := func(policy string) error {
		t.Helper()
		c, _, err := rosterSays(t, strings.Replace(config, entry, policy, 1), "config")
		if err != nil {
			return err
		}
		return c.Door.Meant()
	}
	require.NoError(t, read(entry))
	require.NoError(t, read("      authorization: permission\n"+entry))
	require.NoError(t, read(downstream+"\n      headers: {}"))
	for _, policy := range []string{
		"",
		"      authorization: permission",
		"      authorization: downsteam",
		"      authorization: downsteam\n" + entry,
		"      permision: /door.Docs/Enter",
		downstream + "\n" + entry,
		downstream + "\n      app: 01020304-0506-8708-8902-0b0c0d0e0f10",
	} {
		require.Error(t, read(policy), policy)
	}
	// The same validation applies to a service list replaced in the environment.
	t.Setenv("ROSTER_DOOR_SERVICES", `[{"id":"docs","hosts":["docs.example.com"],"authorization":"downstream"}]`)
	require.ErrorContains(t, read(entry), "requires an assertion")
}

func TestDoorTransitConfigKeepsTheCredentialOutOfOutput(t *testing.T) {
	x := require.New(t)
	const transit = `      type: openbao
      address: https://bao.example.com
      key: docs-key
      token: test-transit-token
`
	block := strings.Replace(doorBlock("unused"), "${file:unused}", "rk_test", 1) + signedSite + transit
	c, out, err := rosterSays(t, block, "config")
	x.NoError(err)
	x.NotContains(out, "test-transit-token")
	x.NoError(c.Meant())
	_, err = c.Door.Handlers(nil, nil)
	x.NoError(err, "reading the configuration must not contact OpenBao")
	c.Door.Assertion.Signer.Type = "local"
	err = c.Door.Meant()
	x.ErrorContains(err, "door.assertion.signer")
	x.NotContains(err.Error(), "test-transit-token")
}
