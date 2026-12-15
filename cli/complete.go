package cli

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/cmd"
	rstr "github.com/lesomnus/roster/rstr"
)

// What a process does to complete a tenant, handed to the server it built
// ([cmd.Completing]): today, the front doors nominated in a tenant given its
// first name, in the write that gives it (#706).
//
// # Which front doors
//
// The Login App and the account app, each where the control plane has a live
// holder of its name -- the holder its deployment key hangs off, which
// `provision` or a start made ([provisionDeploymentKey]). None is a deployment
// that runs no such front door, and nothing is written for it, and nothing is
// made at the control plane. `directory`, `scim` and an app `app install`
// installed are none of this: each is provisioned by a command of its own.
//
// # What is written
//
// What each provision writes, by the one function that writes it in a tenant
// ([nominateIn]): the holder, the role, the binding, the nomination, each
// declared. The role's methods are read from this process's configuration --
// `login.enrol` and `account.enrol` -- so in five processes those two settings
// are in `serve`'s file as well as the app's, or a role written here lacks what
// `enrolling` adds until the next `provision` (`docs/operating.md`).
//
// A tenant already nominated in, for that door's key, is not touched: a second
// name writes nothing, and a role a deployment narrowed at the box stays as it
// is. Only `provision` and a start rewrite a role's list; they still walk every
// tenant, and are what rewrites a role for a release and what repairs.

// completes fills `s`'s slot with what this process does to complete a tenant,
// under `c`, the configuration it was built from. Both places `cli` builds a
// server call it ([unnamed], `roster serve`), so the method lists are taken
// from the configuration once, here.
func completes(s *cmd.Server, c cmd.Config) {
	doors := []frontDoorOf{
		{alias: provisioned, methods: loginMethodsFor(c.Login.Enrol), declaredBy: "config: login"},
		{alias: accountProvisioned, methods: policyMethods(account.Calls, c.Account.Enrol), declaredBy: "config: account"},
	}

	s.Complete(cmd.Completing{
		Front: func(ctx context.Context, s *cmd.Server, tenant pdid.Id) error {
			return frontIn(ctx, s, tenant, doors)
		},
	})
}

// frontDoorOf is one front door's rows in a tenant: its name, its role's
// methods, and the label they carry.
type frontDoorOf struct {
	alias      string
	methods    []string
	declaredBy string
}

// frontIn nominates each of `doors` this deployment runs in `tenant`, unless
// the tenant is nominated in already for that door's key.
func frontIn(ctx context.Context, s *cmd.Server, tenant pdid.Id, doors []frontDoorOf) error {
	if s.Control == nil {
		return nil
	}

	at := rstr.TenantRef_builder{Id: tenant.Bytes()}.Build()
	for _, d := range doors {
		borrower, err := cmd.ControlHolder(ctx, s.Control, d.alias)
		if status.Code(err) == codes.NotFound {
			// A front door this deployment does not run.
			continue
		}
		if err != nil {
			return err
		}

		_, err = s.Ungated.Nomination().Get(ctx, rstr.NominationGetRequest_builder{
			Ref: rstr.NominationRef_builder{
				Borrower: rstr.NominationRefByBorrower_builder{Tenant: at, BorrowerId: borrower.Bytes()}.Build(),
			}.Build(),
			Select: rstr.NominationSelect_builder{}.Build(),
		}.Build())
		if err == nil {
			continue
		}
		if status.Code(err) != codes.NotFound {
			return err
		}

		if _, err := nominateIn(ctx, s, tenant, d.alias, d.methods, borrower, d.declaredBy, toLog); err != nil {
			return err
		}
	}

	return nil
}
