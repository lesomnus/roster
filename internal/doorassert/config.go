// Package doorassert signs the short-lived identity that Door sends to a
// particular upstream. The signing key belongs to that Door deployment.
package doorassert

import (
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Config selects the issuer and signing key shared by the services which
// explicitly request an assertion. TTL defaults to thirty seconds.
type Config struct {
	Issuer string        `yaml:"issuer"`
	TTL    time.Duration `yaml:"ttl"`
	Signer SignerConfig  `yaml:"signer"`
}

// SignerConfig selects a local P-256 key or an OpenBao Transit key. For a
// local key Previous holds only public keys, in order to overlap rotations.
type SignerConfig struct {
	Type     string   `yaml:"type"`
	Key      string   `yaml:"key"`
	Previous []string `yaml:"previous"`
	Address  string   `yaml:"address"`
	Token    string   `yaml:"token"`
	Mount    string   `yaml:"mount"`
	CA       string   `yaml:"ca"`
}

const maxLife = 30 * time.Second

// Validate checks settings and key material without talking to a key server.
func (c Config) Validate() error {
	_, err := New(c)
	return err
}

func validIssuer(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?# \t\r\n") || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return false
		}
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback())
}
