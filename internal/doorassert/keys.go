package doorassert

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"strings"

	"github.com/go-jose/go-jose/v4"
)

const maxKeys = 16

type localKeys struct {
	private *ecdsa.PrivateKey
	public  []*ecdsa.PublicKey
}

func readLocal(c SignerConfig) (*localKeys, error) {
	if c.Address != "" || c.Mount != "" || c.Token != "" || c.CA != "" {
		return nil, errors.New("door.assertion.signer: a local signer takes only key and previous")
	}
	if len(c.Previous) >= maxKeys {
		return nil, errors.New("door.assertion.signer.previous: use at most 15 previous public keys")
	}
	private := privateKey(c.Key)
	if private == nil || private.Curve != elliptic.P256() {
		return nil, errors.New("door.assertion.signer.key: expected a P-256 private key in PKCS#8 or SEC1 PEM")
	}
	keys := &localKeys{private: private, public: []*ecdsa.PublicKey{&private.PublicKey}}
	for _, raw := range c.Previous {
		public := publicKey(raw)
		if public == nil || public.Curve != elliptic.P256() {
			return nil, errors.New("door.assertion.signer.previous: expected P-256 public keys in PKIX PEM")
		}
		for _, other := range keys.public {
			if public.Equal(other) {
				return nil, errors.New("door.assertion.signer.previous: each public key must be distinct")
			}
		}
		keys.public = append(keys.public, public)
	}
	return keys, nil
}

// PEM decoders skip text before a block. Require one key per value so a
// misplaced file or a second private key cannot silently select a signer.
func oneBlock(raw string) *pem.Block {
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "-----BEGIN ") || strings.Count(s, "-----BEGIN ") != 1 {
		return nil
	}
	b, rest := pem.Decode([]byte(s))
	if b == nil || len(rest) != 0 || len(b.Headers) != 0 {
		return nil
	}
	return b
}

func privateKey(raw string) *ecdsa.PrivateKey {
	b := oneBlock(raw)
	if b == nil {
		return nil
	}
	switch b.Type {
	case "EC PRIVATE KEY":
		k, _ := x509.ParseECPrivateKey(b.Bytes)
		return k
	case "PRIVATE KEY":
		k, _ := x509.ParsePKCS8PrivateKey(b.Bytes)
		key, _ := k.(*ecdsa.PrivateKey)
		return key
	}
	return nil
}

func publicKey(raw string) *ecdsa.PublicKey {
	b := oneBlock(raw)
	if b == nil || b.Type != "PUBLIC KEY" {
		return nil
	}
	k, _ := x509.ParsePKIXPublicKey(b.Bytes)
	key, _ := k.(*ecdsa.PublicKey)
	return key
}

// One key has the same ID on every replica, regardless of storage backend.
func publicJWK(key *ecdsa.PublicKey) (jose.JSONWebKey, error) {
	if key == nil || key.Curve != elliptic.P256() || key.X == nil || key.Y == nil {
		return jose.JSONWebKey{}, errors.New("door assertion: expected a P-256 public key")
	}
	jwk := jose.JSONWebKey{Key: key, Algorithm: string(jose.ES256), Use: "sig"}
	sum, err := jwk.Thumbprint(crypto.SHA256)
	if err != nil {
		return jose.JSONWebKey{}, err
	}
	jwk.KeyID = base64.RawURLEncoding.EncodeToString(sum)
	return jwk, nil
}
