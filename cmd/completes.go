// Package cmd, this file: what a process does to complete a tenant, which
// `server/core` asks for and `cli` writes.
package cmd

import (
	"context"

	"github.com/protobuf-orm/ent/dialect"
	"github.com/protobuf-orm/protoc-gen-orm-ent/runtime/enttx"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
)

// Completing is the work a process does to complete a tenant, which a write in
// `server/core` asks for and this package cannot write itself.
//
// # Why a slot the process fills
//
// What it writes is `cli`'s: the front doors' rows in a tenant are what
// `roster login provision` and `roster account provision` write, from the
// configuration of the process, with the method lists of apps this package
// does not import -- and `cli` imports `cmd`, not the other way. So `server/core`
// is handed a function of this package's ([core.Fronting]), wired in [Build]
// and for the admin port, and that function reads this slot at each call, the
// way [keyOwners] is read: filled after the build, by whoever built.
//
// `cli` fills it, where it builds a server: a command at the box and
// `roster serve` (`cli/complete.go`). Left empty on purpose by what builds a
// server and runs no front door: the Wasm build, `embedded`, and this
// package's tests. Empty, a tenant's first name is written alone, as it was
// before #706 -- and a process that builds a server and forgets to fill it is
// that, silently, which is what `cli`'s tests of both places are for.
type Completing struct {
	// Front writes what the front doors this deployment runs need in
	// `tenant`, which has just been given a name, through `s`: the server it
	// was built as, its `Ungated` bound to the transaction the name is written
	// in, and with no frame -- the deployment's own work, whoever wrote the
	// name. Nil writes nothing.
	Front func(ctx context.Context, s *Server, tenant pdid.Id) error
}

// completing is a [Server]'s slot for its [Completing], and the server it
// hands on.
type completing struct {
	Completing

	// s is the server built with this slot, which [completing.front] binds to
	// the transaction it is told of.
	s *Server
}

// Complete fills this server's slot for what completes a tenant; see
// [Completing]. Called once, after [Build] and before anything is served.
func (s *Server) Complete(c Completing) {
	s.completes.Completing = c
}

// front is [core.Fronting]: [Completing.Front] on a copy of the server whose
// `Ungated` is bound to `drv`, as `seedOperator` binds it, with the caller's
// frame taken off. Nothing where the slot is empty.
func (c *completing) front(ctx context.Context, drv dialect.Driver, tenant pdid.Id) error {
	if c.Front == nil || c.s == nil {
		return nil
	}

	at, err := enttx.Rebind(c.s.Ungated, drv)
	if err != nil {
		return err
	}

	in := *c.s
	in.Ungated = at

	return c.Front(frame.Without(ctx), &in, tenant)
}
