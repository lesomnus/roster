package cli

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/provision"
	"github.com/lesomnus/roster/login/admission"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
)

// What a process does to complete a tenant, handed to the server it built
// ([cmd.Completing]): the front doors nominated in a tenant given its first
// name, in the write that gives it, and an app the deployment declares
// installed in one (#706).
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
// declared. The role's methods come from this configuration. In separate
// processes `login.enrol`, `login.admission` and `account.enrol` belong in
// `serve`'s file as well as the app's. A role written here without them lacks
// what those policies add until the next `provision` (`docs/operating.md`).
//
// A tenant already nominated in, for that door's key, is not touched: a second
// name writes nothing, and a role a deployment narrowed at the box stays as it
// is. Only `provision` and a start rewrite a role's list; they still walk every
// tenant, and are what rewrites a role for a release and what repairs.

// completes fills `s`'s slot with what this process does to complete a tenant,
// under `c`, the configuration it was built from: a command at the box
// ([unnamed]), which reads the documents of `apps:` when a tenant is
// provisioned and not before, so that a document that does not read stops no
// `roster tenant ls`.
func completes(s *cmd.Server, c cmd.Config) error {
	return completesWith(s, c, sync.OnceValues(func() (map[string]*AppDocument, error) { return declaredApps(c) }))
}

// completesWith is [completes] with the documents of `apps:` read by `apps`:
// `roster serve` reads them as it starts ([declaredApps]) and hands them
// here. The method lists are taken from the configuration once, here.
func completesWith(s *cmd.Server, c cmd.Config, apps func() (map[string]*AppDocument, error)) error {
	login, err := loginDoor(c.Login)
	if err != nil {
		return err
	}
	doors := []frontDoorOf{login, accountDoor(c.Account.Enrol)}

	s.Complete(cmd.Completing{
		Front: func(ctx context.Context, s *cmd.Server, tenant pdid.Id) error {
			return frontIn(ctx, s, tenant, doors)
		},
		Install: func(ctx context.Context, s *cmd.Server, tenant pdid.Id, alias string, name string, administer [][]byte, mends bool) (core.Installed, error) {
			return installDeclared(ctx, s, apps, alias, name, administer, mends)
		},
	})

	return nil
}

// installDeclared installs the app `apps:` declares as `name` in the tenant
// `alias`, from its document, with each holder of `administer` administering
// it: `roster app install --file` for a template's app
// (`TenantService/Provision`), and for `TenantService/Install`, which is told
// whether to put back what the tenant took away (`mends`; [provision.OverTheWire]). An
// app no document declares is [core.ErrUndeclared], and somebody to
// administer an app whose document serves nothing is [core.ErrServesNothing],
// which each meets in its own way.
//
// Refused as `FailedPrecondition` in the words the install has, where those
// are not a status already, since what a refusal here says is about the
// deployment's own documents and rows, to the deployment.
//
// The install makes the app's holder at the control plane where there is none.
// That is another database and not in the write's transaction: making it
// again is a no-op, and one left behind by a refusal is a holder with no key.
func installDeclared(ctx context.Context, s *cmd.Server, apps func() (map[string]*AppDocument, error), alias, name string, administer [][]byte, mends bool) (core.Installed, error) {
	docs, err := apps()
	if err != nil {
		return core.Installed{}, status.Error(codes.FailedPrecondition, err.Error())
	}
	d, ok := docs[name]
	if !ok {
		return core.Installed{}, core.ErrUndeclared
	}
	if len(administer) > 0 && !provision.Serves(d) {
		return core.Installed{}, core.ErrServesNothing
	}

	// By alias, as `--administer` names them; each is of the tenant, which
	// the caller's half asked already.
	people := make([]string, 0, len(administer))
	for _, id := range administer {
		v, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
			Ref:    rstr.HolderRef_builder{Id: id}.Build(),
			Select: rstr.HolderSelect_builder{Alias: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return core.Installed{}, err
		}
		people = append(people, v.GetAlias())
	}

	said, release, err := provision.InstallAsked(ctx, s, AppInstall{Tenant: alias, Document: d, Administer: people}, &provision.OverTheWire{Mends: mends})
	if err != nil {
		if _, ok := status.FromError(err); ok {
			return core.Installed{}, err
		}

		return core.Installed{}, status.Errorf(codes.FailedPrecondition, "installing %s: %v", name, err)
	}

	return core.Installed{Release: release, Said: said}, nil
}

// declaredApps reads the documents `apps:` names, by the name each declares,
// and refuses -- naming the key -- one that does not read, two that declare
// one name, and a template that installs an app none of them declares.
func declaredApps(c cmd.Config) (map[string]*AppDocument, error) {
	out := map[string]*AppDocument{}
	at := map[string]int{}
	for i, p := range c.Apps {
		key := fmt.Sprintf("apps[%d]", i)
		d, err := provision.ReadAppDocument(key, p)
		if err != nil {
			return nil, err
		}
		if j, ok := at[d.Name]; ok {
			return nil, fmt.Errorf("%s: %s declares %s, as apps[%d] does; an app is one document", key, p, d.Name, j)
		}
		out[d.Name], at[d.Name] = d, i
	}

	for _, name := range slices.Sorted(maps.Keys(c.Tenant.Templates)) {
		for i, a := range c.Tenant.Templates[name].Apps {
			if _, ok := out[a]; !ok {
				return nil, fmt.Errorf("tenant.templates.%s.apps[%d]: no document of apps declares %s", name, i, a)
			}
		}
	}

	return out, nil
}

// frontDoorOf is one front door's rows in a tenant: its name, its role's
// methods, and the label they carry.
type frontDoorOf struct {
	alias      string
	methods    []string
	admission  admission.Rules
	declaredBy string
}

// methodsIn adds the permission to ask about a holder's grants only where
// the Login App has a client to check. A policy denying every client needs
// no lookup. The deployment key and the person's delegation keep their lists.
func (d frontDoorOf) methodsIn(tenant pdid.Id) []string {
	if d.admission.NeedsReaches(tenant) {
		return append(slices.Clip(d.methods), rstr.HolderService_Reaches_FullMethodName)
	}

	return d.methods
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

		if _, err := nominateIn(ctx, s, tenant, d, borrower, toLog); err != nil {
			return err
		}
	}

	return nil
}
