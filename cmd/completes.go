// Package cmd, this file: what a process does to complete a tenant, which
// `server/core` asks for and `cli` writes.
package cmd

import (
	"context"

	"github.com/protobuf-orm/ent/dialect"
	"github.com/protobuf-orm/protoc-gen-orm-ent/runtime/enttx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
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

	// Install installs the app this deployment declares as `app` (`apps:`)
	// in `tenant`, whose alias is `alias`, through `s`, as [Completing.Front]
	// is handed it, with `administer` administering it and putting back what
	// the tenant took away where `mends` says so: what a template's apps are,
	// for `TenantService/Provision`, and what `TenantService/Install` is
	// ([core.Installing]). Nil installs nothing, and both are refused.
	Install func(ctx context.Context, s *Server, tenant pdid.Id, alias string, app string, administer [][]byte, mends bool) (core.Installed, error)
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

	in, err := c.bound(drv)
	if err != nil {
		return err
	}

	return c.Front(frame.Without(ctx), in, tenant)
}

// install is [core.Installing]: [Completing.Install] on a copy of the server
// bound to `drv`, as [completing.front] is, and `Unimplemented` where the slot
// is empty -- the Wasm build and `embedded`, which read no app's document.
//
// `ctx` is the one [core.AsTheDeployment] made, and is handed on as it is:
// the frame is off already, and the caller it set aside is what the trail
// names on every row.
func (c *completing) install(ctx context.Context, drv dialect.Driver, tenant pdid.Id, alias string, app string, administer [][]byte, mends bool) (core.Installed, error) {
	if c.Install == nil || c.s == nil {
		return core.Installed{}, status.Errorf(codes.Unimplemented,
			"installing %s: this process reads no app's document, so it installs none", app)
	}

	in, err := c.bound(drv)
	if err != nil {
		return core.Installed{}, err
	}

	return c.Install(frame.Without(ctx), in, tenant, alias, app, administer, mends)
}

// bound is a copy of the server whose `Ungated` is bound to `drv`.
func (c *completing) bound(drv dialect.Driver) (*Server, error) {
	at, err := enttx.Rebind(c.s.Ungated, drv)
	if err != nil {
		return nil, err
	}

	in := *c.s
	in.Ungated = at

	return &in, nil
}

// provision is [core.Provisioning]: `write` handed `Ungated` bound to `drv`,
// as [completing.front] binds it, and the context [core.AsTheDeployment]
// makes -- the frame set aside, the caller kept for the trail, admission
// trusted. Not the slot's: it reads no app's document, so every server built
// with this slot provisions, the Wasm build and `embedded` among them.
func (c *completing) provision(ctx context.Context, drv dialect.Driver, write func(context.Context, app.Server) error) error {
	if c.s == nil {
		return status.Error(codes.Unimplemented, "this server is not built yet, so it provisions nothing")
	}

	at, err := enttx.Rebind(c.s.Ungated, drv)
	if err != nil {
		return err
	}

	return write(core.AsTheDeployment(ctx), at)
}
