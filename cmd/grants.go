package cmd

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/lesomnus/roster/server/grants"
	"github.com/lesomnus/roster/server/grants/hydra"
)

// GrantsConfig is the deployment's optional issuer for Connected apps.
// Login configuration never silently enables management access.
type GrantsConfig struct {
	// Issuer identifies the public service on the confirmation screen.
	Issuer string `yaml:"issuer"`
	// Hydra names a private administrative endpoint on the server only.
	Hydra HydraConfig `yaml:"hydra"`
}

func (c GrantsConfig) enabled() bool {
	return c.Issuer != "" || c.Hydra.Admin != "" || len(c.Hydra.Header) != 0
}

func (c GrantsConfig) headers() http.Header {
	h := make(http.Header, len(c.Hydra.Header))
	for k, v := range c.Hydra.Header {
		h[k] = []string{v}
	}
	return h
}

func grantsMeant(c Config) error {
	if !c.Grants.enabled() {
		return nil
	}
	g := c.Grants
	if err := hydra.Validate(g.Issuer, g.Hydra.Admin, g.headers()); err != nil {
		return fmt.Errorf("grants: check issuer and hydra.admin: %w", err)
	}
	// A server without a control plane believes callers by name. That
	// mode must never give access to an external issuer's grants.
	if !c.Control.Serves() {
		return errors.New("grants: connected apps require an authenticated deployment with control.db.driver")
	}
	return nil
}

func (c GrantsConfig) manager() (grants.GrantManager, error) {
	if !c.enabled() {
		return nil, nil
	}
	return hydra.New(c.Issuer, c.Hydra.Admin, c.headers())
}
