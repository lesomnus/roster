package cmd

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/lesomnus/roster/door"
	"github.com/lesomnus/roster/internal/doorassert"
)

// DoorAssertion configures the issuer for the services selecting assertions.
// The key set is the only public resource of this issuer.
type DoorAssertion struct {
	Issuer   string        `yaml:"issuer"`
	JWKSAddr string        `yaml:"jwks_addr"`
	TTL      time.Duration `yaml:"ttl"`
	Signer   DoorSigner    `yaml:"signer"`
}

// DoorSigner uses the same secret loader as the Door's Roster key. A local
// signer takes a private key and optional previous public keys. For Transit,
// key names the remote key and token authenticates Door to OpenBao.
type DoorSigner struct {
	Type     string  `yaml:"type"`
	Key      Token   `yaml:"key"`
	Previous []Token `yaml:"previous"`
	Address  string  `yaml:"address"`
	Token    Token   `yaml:"token"`
	Mount    string  `yaml:"mount"`
	CA       Token   `yaml:"ca"`
}

// DoorHandlers keeps the proxy's decision endpoint apart from the key set.
// A deployment with no assertions leaves JWKS nil and opens no extra socket.
type DoorHandlers struct {
	ForwardAuth *door.Door
	JWKS        http.Handler
}

// KeyAddr defaults to a loopback listener for a local verifier or TLS proxy.
func (a DoorAssertion) KeyAddr() string {
	if a.JWKSAddr == "" {
		return "127.0.0.1:4183"
	}
	return a.JWKSAddr
}

func (a DoorAssertion) open(private, browser string) (*doorassert.Issuer, error) {
	addr := a.KeyAddr()
	_, port, err := net.SplitHostPort(addr)
	if _, portErr := strconv.ParseUint(port, 10, 16); err != nil || portErr != nil {
		return nil, errors.New("door.assertion.jwks_addr: expected an address with a numeric port")
	}
	if addr == private || addr == browser {
		return nil, errors.New("door.assertion.jwks_addr: give the key set a separate listener")
	}
	s := a.Signer
	cfg := doorassert.SignerConfig{Type: s.Type, Address: s.Address, Mount: s.Mount}
	if cfg.Key, err = s.Key.Value(); err != nil {
		return nil, fmt.Errorf("door.assertion.signer.key: %w", err)
	}
	if cfg.Token, err = s.Token.Value(); err != nil {
		return nil, fmt.Errorf("door.assertion.signer.token: %w", err)
	}
	if cfg.CA, err = s.CA.Value(); err != nil {
		return nil, fmt.Errorf("door.assertion.signer.ca: %w", err)
	}
	for i, previous := range s.Previous {
		key, err := previous.Value()
		if err != nil {
			return nil, fmt.Errorf("door.assertion.signer.previous[%d]: %w", i, err)
		}
		cfg.Previous = append(cfg.Previous, key)
	}
	return doorassert.New(doorassert.Config{Issuer: a.Issuer, TTL: a.TTL, Signer: cfg})
}

func publicKeys(handler http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/.well-known/jwks.json", handler)
	return mux
}
