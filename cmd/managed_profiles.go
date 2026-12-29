package cmd

import (
	"context"
	"fmt"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/core"
)

// The same transaction lock, recorder and watcher as other deployment writes.
// This path only reconciles system-owned definitions for existing connections.
func (s *Server) profileManager() core.Core {
	return core.New(s.sink.WithWatch(s.Watch), core.Rules{}, core.On(s.Drv, Locking(s.Ent)))
}

// EnsureSCIMProviders runs once before serving a data plane. New connections
// create their provider in the transaction that enables provisioning.
func (s *Server) EnsureSCIMProviders(ctx context.Context) error {
	if err := s.profileManager().EnsureSCIMProviders(bare.TrustAdmission(ctx)); err != nil {
		return fmt.Errorf("initialize SCIM profile providers: %w", err)
	}
	return nil
}

// EnsureSCIMProvider makes the one existing connection ready for issuance
// of a SCIM key, even when the console has not started since the upgrade.
func (s *Server) EnsureSCIMProvider(ctx context.Context, c *app.Connection) error {
	return s.profileManager().EnsureSCIMProvider(bare.TrustAdmission(ctx), c)
}
