package doorassert

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-jose/go-jose/v4"
)

// OpenBao receives the JWS signing input. The private key stays in Transit.
// Read only the key metadata and ask Transit to sign with a specific version.
type openBao struct {
	base, key, token string
	client           *http.Client
}

var (
	errTransit = errors.New("door: OpenBao Transit unavailable")
	baoSegment = regexp.MustCompile(`^[a-zA-Z0-9_-][a-zA-Z0-9_.-]*$`)
)

func newOpenBao(c SignerConfig) (*openBao, error) {
	const field = "door.assertion.signer."
	u, err := url.Parse(c.Address)
	if err != nil || !validIssuer(c.Address) || u.EscapedPath() != "" && u.EscapedPath() != "/" {
		return nil, errors.New(field + "address must be an HTTPS origin (HTTP only on loopback)")
	}
	if c.Mount == "" {
		c.Mount = "transit"
	}
	for part := range strings.SplitSeq(c.Mount, "/") {
		if !baoSegment.MatchString(part) {
			return nil, errors.New(field + "mount must be a relative OpenBao mount path")
		}
	}
	if !baoSegment.MatchString(c.Key) {
		return nil, errors.New(field + "key must name an OpenBao Transit key")
	}
	if len(c.Previous) > 0 {
		return nil, errors.New(field + "previous is only for local keys")
	}
	c.Token = strings.TrimSpace(c.Token)
	if c.Token == "" || strings.ContainsFunc(c.Token, func(r rune) bool { return r < '!' || r > '~' }) {
		return nil, errors.New(field + "token must contain one OpenBao token")
	}
	t := &http.Transport{IdleConnTimeout: time.Minute}
	if c.CA != "" {
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(c.CA)) || u.Scheme != "https" {
			return nil, errors.New(field + "ca requires a PEM certificate bundle and HTTPS")
		}
		t.TLSClientConfig = &tls.Config{RootCAs: roots}
	}
	return &openBao{
		base: strings.TrimSuffix(c.Address, "/") + "/v1/" + c.Mount,
		key:  c.Key, token: c.Token,
		client: &http.Client{
			Transport:     t,
			Timeout:       5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Keep the token, signing input and Transit error bodies out of errors and logs.
func (b *openBao) call(ctx context.Context, method, path string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, body)
	if err != nil {
		return errTransit
	}
	req.Header.Set("X-Vault-Token", b.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := b.client.Do(req)
	if err != nil {
		return errTransit
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return errTransit
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(raw) > limit || json.Unmarshal(raw, out) != nil {
		return errTransit
	}
	return nil
}

type transitKey struct {
	Name      string `json:"name"`
	Type      string `json:"type"`
	Signing   bool   `json:"supports_signing"`
	Deleted   bool   `json:"soft_deleted"`
	Latest    int    `json:"latest_version"`
	Available int    `json:"min_available_version"`
	Minimum   int    `json:"min_decryption_version"`
	Keys      map[int]struct {
		Public string `json:"public_key"`
	} `json:"keys"`
}

func (b *openBao) read(ctx context.Context) (transitKey, error) {
	var res struct {
		Data transitKey `json:"data"`
	}
	err := b.call(ctx, http.MethodGet, "/keys/"+b.key, nil, &res)
	k := res.Data
	if err != nil || k.Name != b.key || k.Type != "ecdsa-p256" || !k.Signing || k.Deleted ||
		k.Latest < max(1, k.Available, k.Minimum) {
		return transitKey{}, errTransit
	}
	return k, nil
}

func (k transitKey) public(version int) (*ecdsa.PublicKey, error) {
	key := publicKey(k.Keys[version].Public)
	if key == nil || key.Curve != elliptic.P256() {
		return nil, errTransit
	}
	return key, nil
}

// Keep the previous public key for assertions already in flight. Transit
// drops old versions as the operator retires them.
func (b *openBao) keys(ctx context.Context) ([]*ecdsa.PublicKey, error) {
	k, err := b.read(ctx)
	if err != nil {
		return nil, err
	}
	var keys []*ecdsa.PublicKey
	for v := k.Latest; v >= max(1, k.Available, k.Minimum, k.Latest-1); v-- {
		key, err := k.public(v)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, nil
}

// A request owns this snapshot. Rotation between choosing the kid and
// signing must never pair the old header with a signature from a new key.
type transitSigner struct {
	bao     *openBao
	ctx     context.Context
	version int
	key     *ecdsa.PublicKey
}

func (b *openBao) signer(ctx context.Context) (jose.OpaqueSigner, error) {
	k, err := b.read(ctx)
	if err != nil {
		return nil, err
	}
	pub, err := k.public(k.Latest)
	if err != nil {
		return nil, err
	}
	return &transitSigner{bao: b, ctx: ctx, version: k.Latest, key: pub}, nil
}

func (s *transitSigner) Algs() []jose.SignatureAlgorithm {
	return []jose.SignatureAlgorithm{jose.ES256}
}

func (s *transitSigner) Public() *jose.JSONWebKey {
	return &jose.JSONWebKey{Key: s.key, Algorithm: string(jose.ES256), Use: "sig"}
}

func (s *transitSigner) SignPayload(payload []byte, alg jose.SignatureAlgorithm) ([]byte, error) {
	if alg != jose.ES256 {
		return nil, jose.ErrUnsupportedAlgorithm
	}
	req, err := json.Marshal(struct {
		Input      []byte `json:"input"`
		Version    int    `json:"key_version"`
		Marshaling string `json:"marshaling_algorithm"`
	}{payload, s.version, "jws"})
	if err != nil {
		return nil, errTransit
	}
	var res struct {
		Data struct {
			Version   int    `json:"key_version"`
			Signature string `json:"signature"`
		} `json:"data"`
	}
	err = s.bao.call(s.ctx, http.MethodPost, "/sign/"+s.bao.key+"/sha2-256", bytes.NewReader(req), &res)
	if err != nil || res.Data.Version != s.version {
		return nil, errTransit
	}
	encoded, ok := strings.CutPrefix(res.Data.Signature, "vault:v"+strconv.Itoa(s.version)+":")
	if !ok {
		return nil, errTransit
	}
	sig, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(sig) != 64 {
		return nil, errTransit
	}
	digest := sha256.Sum256(payload)
	if !ecdsa.Verify(s.key, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return nil, errTransit
	}
	return sig, nil
}
