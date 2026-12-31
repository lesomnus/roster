package cli

import (
	"context"
	"os"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/cmd"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/keys"
)

// What a front door needs before it can be one, made where it is used.
//
// One deployment key on the control plane, allowed only what the app asks
// before a request names a tenant; and in each tenant it fronts a holder of its
// own, a role holding exactly what it calls as itself, the binding between them,
// and the nomination that answers the key as that holder there. `roster login
// provision` has written those for the Login App since #36 and #73; this is the
// same for the account app since #76, and the helpers the two share. Neither
// makes a tenant: a customer is the tenant's, and a command that made one by
// mentioning it would be a way to write rows into somebody else's by typo.
//
// # Which tenants
//
// The ones with a `Host` row. A tenant that registered a name is a tenant a
// front door fronts (#42), so *who do we front* is a query and not a list. A
// tenant with no name yet is unreachable from a browser whatever key the app
// holds, so there is nothing to nominate in, and one that registers its first
// name after this ran is nominated in by the write that gives the name, by the
// same function ([nominateIn], `cli/complete.go`) -- which the running app then
// finds for itself, by its own nominations, without a restart. This still walks
// every tenant: it is what rewrites a role for a release, and what repairs.
//
// # Where the key goes
//
// Into a file when `out` names a directory -- `roster account provision`, run
// beside a process of its own -- and into memory when it does not, which is
// what `roster serve` asks for when `account.deployment_key` and `account.tenant_keys` say nothing: a key made at
// start, which is one replica, exactly as `account.seal` reads an empty value.
// Either way the row is a key like any other. It is in the trail, it can be
// revoked, and a restart is a rotation -- so what a deployment gives up by
// writing nothing down is only what a rotation costs, which is that the
// account page asks everybody to sign in again.

// accountProvisioned is what the account app's rows are called, so that a
// later run finds them and a person reading a list can tell them from
// somebody's. `docker/customer.sh` has minted a holder and a key of this name
// by hand for as long as it existed, which is what makes this the replacement
// for a runbook step rather than a second name for one.
const accountProvisioned = core.AccountRole

func accountDoor(enrol string) frontDoorOf {
	return frontDoorOf{
		alias:      accountProvisioned,
		methods:    policyMethods(account.Calls, enrol),
		declaredBy: "config: account",
	}
}

// provisionAccount ensures the account app's rows in every tenant that has a
// name, mints its one deployment key, and answers with the key and how many
// tenants nominated its holder.
func provisionAccount(ctx context.Context, s *cmd.Server, enrol string, out string) (string, int, error) {
	if out != "" {
		if err := os.MkdirAll(out, 0o700); err != nil {
			return "", 0, err
		}
	}

	// One key, the account app's own on the control plane, allowed only what it
	// asks before a request names a tenant; and in each tenant with a name, the
	// holder it is answered as there. The Login App's arrangement, by the same
	// two functions (#76).
	token, borrower, err := provisionDeploymentKey(ctx, s, accountProvisioned, account.Resolving, out)
	if err != nil {
		return "", 0, err
	}
	n, err := nominate(ctx, s, accountDoor(enrol), borrower)
	if err != nil {
		return "", 0, err
	}

	return token, n, nil
}

// mintNamed replaces the key called `alias` on a holder, and answers with the
// token once.
//
// Replaced rather than added to: a key's alias is unique per holder and a key
// cannot be read back, so the row from the last run is of no use to anybody
// and is one more thing that would answer if it leaked. A restart is a
// rotation, and nothing accumulates.
func mintNamed(ctx context.Context, at rstr.Server, who []byte, alias string, methods []string, prefix string) (string, error) {
	if err := eraseKeyNamed(ctx, at, who, alias); err != nil {
		return "", err
	}

	token, sum, err := keys.Mint(prefix)
	if err != nil {
		return "", err
	}
	add := func() error {
		_, err := at.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: who}.Build(), Alias: alias,
			Secret: sum, Methods: methods,
		}.Build())

		return err
	}
	if err := add(); status.Code(err) == codes.AlreadyExists {
		// Another run minted one between the erase and this -- two provisions
		// at once. The key to keep is this run's, which is the one about to be
		// written to a file; theirs is erased again, once.
		if err := eraseKeyNamed(ctx, at, who, alias); err != nil {
			return "", err
		}
		if err := add(); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}

	return token, nil
}

// eraseKeyNamed erases the key called `alias` on a holder, if there is one.
func eraseKeyNamed(ctx context.Context, at rstr.Server, who []byte, alias string) error {
	v, err := at.ApiKey().Get(ctx, rstr.ApiKeyGetRequest_builder{
		Ref: rstr.ApiKeyRef_builder{
			Slug: rstr.ApiKeyRefBySlug_builder{Holder: rstr.HolderRef_builder{Id: who}.Build(), Alias: z.Ptr(alias)}.Build(),
		}.Build(),
		Select: rstr.ApiKeySelect_builder{}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return nil
	}
	if err != nil {
		return err
	}

	_, err = at.ApiKey().Erase(ctx, rstr.ApiKeyRef_builder{Id: v.GetId()}.Build())

	return err
}

// writeKey puts a token into a file that is either whole or not there.
//
// `0600` in a directory made at `0700`: what is written is a credential, and
// the only reader is the process beside it. Written beside and moved into
// place, because that reader waits on the file's existence (`docker/account.sh`)
// and a half-written key is a refused start with nothing saying why.
//
// The leftover of a run that died between the two is removed first: `WriteFile`
// keeps the mode of a file that is already there, so a `.tmp` somebody made
// readable would have handed its mode to the key written into it.
func writeKey(path, token string) error {
	tmp := path + ".tmp"
	if err := os.Remove(tmp); err != nil && !os.IsNotExist(err) {
		return err
	}

	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(token + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}

	return os.Rename(tmp, path)
}
