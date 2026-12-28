package cli

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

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

// holderNamed is a holder called `alias` in the tenant, made if there is none,
// and whether this call made it.
//
// Whether it was made is the question the callers have to ask next, and it is
// why this no longer answers with the row alone. A holder that was already
// there is somebody's: a person a tenant called `account`, its administrator
// called `admin`, an app's holder from before. Handing it an app's role hands
// whoever signs in as it the app's methods, and answering the app's key as it
// hands the app whatever it already held -- so a holder found is looked at
// ([holdingOf]) before it is used, and a holder made needs nothing.
//
// `labels` are written on a holder it makes, and added to one it finds; nil
// writes none. A front door's own holder is declared by the configuration that
// turns the front door on, and carries [cmd.Declared] to say so.
//
// **So it is not how a holder is looked at**, and it was: finding one and
// labelling it were this one call, made before anything had decided whose the
// holder was. A person a provisioner then declined to use had been marked as
// the configuration's all the same -- read-only at every port, their own
// administrator refused erasing them (#276). [holderFound] looks; this writes,
// once the holder is the app's to write.
func holderNamed(ctx context.Context, s *cmd.Server, at *rstr.TenantRef, alias string, labels map[string]string) ([]byte, bool, error) {
	v, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: alias, Labels: labels}.Build())
	if err == nil {
		return v.GetId(), true, nil
	}
	if status.Code(err) != codes.AlreadyExists {
		return nil, false, err
	}

	got, err := labelled(ctx, s, rstr.HolderRef_builder{
		Slug: rstr.HolderRefBySlug_builder{Alias: z.Ptr(alias), Tenant: at}.Build(),
	}.Build(), labels)
	if err != nil {
		return nil, false, err
	}

	return got, false, nil
}

// labelled writes `labels` on the holder `ref` where it lacks them or says
// otherwise, leaving the rest of its labels as they are, and answers with its
// identifier. Nothing is written where nothing would change.
//
// Under the version it read, and read again where that version is lost
// ([readAgainWhereLost]): a patch of the whole map, sent over a version
// another writer has moved, would put back what that writer took away.
// [rstr.LabelAppRelease] is not handed to it: an app's record is written by
// [recordWritten] alone.
func labelled(ctx context.Context, s *cmd.Server, ref *rstr.HolderRef, labels map[string]string) ([]byte, error) {
	var id []byte
	err := readAgainWhereLost(func() (*timestamppb.Timestamp, error) {
		got, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
			Ref:    ref,
			Select: rstr.HolderSelect_builder{Labels: z.Ptr(true), DateUpdated: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return nil, err
		}
		id = got.GetId()
		next, ok := withLabels(got.GetLabels(), labels)
		if !ok {
			return nil, nil
		}
		_, err = s.Ungated.Holder().Patch(ctx, rstr.HolderPatchRequest_builder{
			Ref: rstr.HolderRef_builder{Id: got.GetId()}.Build(), Labels: next, DateUpdated: got.GetDateUpdated(),
		}.Build())

		return got.GetDateUpdated(), err
	}, func() (*timestamppb.Timestamp, error) {
		return holderVersion(ctx, s, rstr.HolderRef_builder{Id: id}.Build())
	})
	if err != nil {
		return nil, err
	}

	return id, nil
}

// holderVersion is the holder's `date_updated`, as a patch is sent against.
func holderVersion(ctx context.Context, s *cmd.Server, ref *rstr.HolderRef) (*timestamppb.Timestamp, error) {
	got, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref:    ref,
		Select: rstr.HolderSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	return got.GetDateUpdated(), nil
}

// lostVersionTries is how many times [readAgainWhereLost] patches before it
// returns the refusal.
const lostVersionTries = 5

// readAgainWhereLost runs `once` -- a read, a decision made from it, and the
// patch it decides on, if any, sent under the `date_updated` it read -- and
// runs it again where that version was lost: the patch refused
// `FailedPrecondition`, and the row, read again by `version`, at another
// `date_updated` than the one sent. So the helper decides again from what is
// there now, by its own rule: nothing left to write, and it is done.
//
// Told by the row, not by the refusal's words: a refusal where `date_updated`
// did not move is some other test the patch did not pass, and it is returned
// as it is, and so is the last of [lostVersionTries]. `once` answers the
// version it sent, nil where it wrote nothing.
//
// Two installs at once each patched what they read, and one was refused for
// writing what the other had written already (#793). Every caller of these
// helpers meets it the same way: both ways of an install, and what `serve`
// provisions as it starts.
func readAgainWhereLost(once func() (*timestamppb.Timestamp, error), version func() (*timestamppb.Timestamp, error)) error {
	for i := 1; ; i++ {
		sent, err := once()
		if sent == nil || status.Code(err) != codes.FailedPrecondition || i == lostVersionTries {
			return err
		}
		now, rerr := version()
		if rerr != nil || proto.Equal(now, sent) {
			return err
		}
	}
}

// holderFound is the holder called `alias` in the tenant, or nil where there is
// none. It makes nobody and writes nothing: what a provisioner asks before it
// decides whether a holder of its app's name is its own to use
// ([holderNamed]).
func holderFound(ctx context.Context, s *cmd.Server, at *rstr.TenantRef, alias string) ([]byte, error) {
	v, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{
			Slug: rstr.HolderRefBySlug_builder{Alias: z.Ptr(alias), Tenant: at}.Build(),
		}.Build(),
		Select: rstr.HolderSelect_builder{}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return v.GetId(), nil
}

// somebodys is why a holder and a role found by an app's name are not the
// app's to take, or "" where they are: the holder holds something of its own
// -- a role, a way in -- so the app would be answered as them; or the role is
// bound to others, who would be handed the app's methods by its rewriting.
//
// And, for a provisioner that labels what it makes (`mine`), a holder or a
// role that does not carry that label is the tenant's, bound or not. Whether
// a role is bound today is not whose it is: a tenant's own role `account`,
// described and bound to nobody yet, was patched to the account app's forty
// methods and labelled declared, read-only at every port from then on. The
// label is what the provisioner writes on what it makes, so it is what says a
// row is the provisioner's. `roster scim provision` labels nothing (its rows
// are a command's and not a file's), so it passes nil and keeps the rule
// above alone.
//
// `who` nil is nobody of that name yet, and `role` nil no such role. Asked
// before anything is written, by every provisioner that finds its rows by
// name.
func somebodys(ctx context.Context, s *cmd.Server, tenant, alias string, who, role []byte, mine map[string]string) (string, error) {
	if mine != nil {
		if who != nil {
			got, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
				Ref:    rstr.HolderRef_builder{Id: who}.Build(),
				Select: rstr.HolderSelect_builder{Labels: z.Ptr(true)}.Build(),
			}.Build())
			if err != nil {
				return "", err
			}
			if !carries(got.GetLabels(), mine) {
				return fmt.Sprintf("@%s/%s was not made by this provisioner -- it carries no %s -- and is the tenant's",
					tenant, alias, labelsSaid(mine)), nil
			}
		}
		if role != nil {
			got, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
				Ref:    rstr.RoleRef_builder{Id: role}.Build(),
				Select: rstr.RoleSelect_builder{Labels: z.Ptr(true)}.Build(),
			}.Build())
			if err != nil {
				return "", err
			}
			if !carries(got.GetLabels(), mine) {
				return fmt.Sprintf("the tenant's role %q was not made by this provisioner -- it carries no %s -- and is the tenant's",
					alias, labelsSaid(mine)), nil
			}
		}
	}
	if who != nil {
		h, err := holdingOf(ctx, s, who, role)
		if err != nil {
			return "", err
		}
		if h.wayIn() || len(h.roles) > 0 {
			return fmt.Sprintf("@%s/%s is already somebody's -- it holds %s -- and this would answer the app as them", tenant, alias, h), nil
		}
	}
	if role != nil {
		others, err := boundToOthers(ctx, s, role, who)
		if err != nil {
			return "", err
		}
		if others {
			return fmt.Sprintf("the tenant's role %q is bound to others, and rewriting it would hand them the app's methods", alias), nil
		}
	}

	return "", nil
}

// carries is whether `have` holds every label of `want`, as `want` says it.
func carries(have, want map[string]string) bool {
	for k, v := range want {
		if w, ok := have[k]; !ok || w != v {
			return false
		}
	}

	return true
}

// labelsSaid is labels as a sentence says them: `roster.declared: config: login`.
func labelsSaid(labels map[string]string) string {
	out := []string{}
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		out = append(out, k+": "+labels[k])
	}

	return strings.Join(out, ", ")
}

// withLabels is `have` with `want` over it, and whether that differs from
// `have` -- so a row already carrying them is not written again.
func withLabels(have, want map[string]string) (map[string]string, bool) {
	changed := false
	next := make(map[string]string, len(have)+len(want))
	for k, v := range have {
		next[k] = v
	}
	for k, v := range want {
		if next[k] != v {
			next[k] = v
			changed = true
		}
	}

	return next, changed
}

// holding is what a holder already has: what an app answered as it would be
// answered with too, and the ways somebody signs in as it.
type holding struct {
	roles       []string
	credentials int
	identities  int
	emails      int
	keys        int
}

// wayIn is whether somebody signs in as this holder: a person, or a row people
// share. An app's role on it is that somebody's.
func (h holding) wayIn() bool { return h.credentials+h.identities+h.emails > 0 }

func (h holding) empty() bool { return len(h.roles) == 0 && !h.wayIn() && h.keys == 0 }

func (h holding) String() string {
	out := []string{}
	if len(h.roles) > 0 {
		out = append(out, "role "+strings.Join(h.roles, ", "))
	}
	for _, v := range []struct {
		n    int
		what string
	}{
		{h.credentials, "credential"}, {h.identities, "identity"}, {h.emails, "email"}, {h.keys, "key"},
	} {
		if v.n > 0 {
			out = append(out, fmt.Sprintf("%d %s(s)", v.n, v.what))
		}
	}
	if len(out) == 0 {
		return "nothing"
	}

	return strings.Join(out, "; ")
}

// holdingOf reads what `who` holds, leaving out bindings to `except`: the
// roles being given, which a second run finds already bound and which are not
// news. And a binding of roster's for `who` itself (`Binding.app`), which is
// what `roster app install` writes so that an app reads and writes what is its
// own, and is not news either.
func holdingOf(ctx context.Context, s *cmd.Server, who []byte, except ...[]byte) (holding, error) {
	ref := rstr.HolderRef_builder{Id: who}.Build()
	out := holding{}

	seen := map[string]bool{}
	after := ""
	for {
		vs, err := s.Ungated.Binding().List(ctx, rstr.BindingListRequest_builder{
			Filters: []*rstr.BindingFilter{rstr.BindingFilter_builder{Holder: ref}.Build()},
			Size:    100,
			After:   after,
		}.Build())
		if err != nil {
			return holding{}, err
		}
		for _, v := range vs.GetItems() {
			r := v.GetRole().GetId()
			if bytes.Equal(v.GetApp().GetId(), who) {
				continue
			}
			if slices.ContainsFunc(except, func(e []byte) bool { return bytes.Equal(r, e) }) || seen[string(r)] {
				continue
			}
			seen[string(r)] = true

			got, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
				Ref:    rstr.RoleRef_builder{Id: r}.Build(),
				Select: rstr.RoleSelect_builder{Alias: z.Ptr(true)}.Build(),
			}.Build())
			if status.Code(err) == codes.NotFound {
				// A binding whose role is gone gives nobody anything
				// (`docs/usage/permissions.md`), so it is nothing held. Read
				// as a failure, it stopped every later install of an app whose
				// role had been erased.
				continue
			}
			if err != nil {
				return holding{}, err
			}
			out.roles = append(out.roles, got.GetAlias())
		}
		if after = vs.GetNext(); after == "" {
			break
		}
	}

	cs, err := s.Ungated.Credential().List(ctx, rstr.CredentialListRequest_builder{
		Filters: []*rstr.CredentialFilter{rstr.CredentialFilter_builder{Holder: ref}.Build()},
	}.Build())
	if err != nil {
		return holding{}, err
	}
	out.credentials = len(cs.GetItems())

	is, err := s.Ungated.Identity().List(ctx, rstr.IdentityListRequest_builder{
		Filters: []*rstr.IdentityFilter{rstr.IdentityFilter_builder{Holder: ref}.Build()},
	}.Build())
	if err != nil {
		return holding{}, err
	}
	out.identities = len(is.GetItems())

	es, err := s.Ungated.Email().List(ctx, rstr.EmailListRequest_builder{
		Filters: []*rstr.EmailFilter{rstr.EmailFilter_builder{Holder: ref}.Build()},
	}.Build())
	if err != nil {
		return holding{}, err
	}
	out.emails = len(es.GetItems())

	ks, err := s.Ungated.ApiKey().List(ctx, rstr.ApiKeyListRequest_builder{
		Filters: []*rstr.ApiKeyFilter{rstr.ApiKeyFilter_builder{Holder: ref}.Build()},
	}.Build())
	if err != nil {
		return holding{}, err
	}
	out.keys = len(ks.GetItems())

	return out, nil
}

// roleNamed is the role called `alias` in the tenant, or nil when there is none.
func roleNamed(ctx context.Context, s *cmd.Server, at *rstr.TenantRef, alias string) ([]byte, error) {
	v, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
		Ref: rstr.RoleRef_builder{
			Slug: rstr.RoleRefBySlug_builder{Alias: z.Ptr(alias), Tenant: at}.Build(),
		}.Build(),
		Select: rstr.RoleSelect_builder{}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	return v.GetId(), nil
}

// boundToOthers is whether `role` is bound to anybody but `who`.
//
// The question [ensureRoleNamed] has to ask before it rewrites a role it finds
// by name: a tenant's own role of the same name, bound to its people, would be
// rewritten to an app's methods -- and every one of them would hold those.
//
// A binding whose holder is erased is nobody's: an erase leaves it hanging, on
// purpose (#279), and whoever reads one reads past it. Counted, it held the
// name of a provisioner's holder that was erased, and the command refused for
// good with a role bound to others that was bound to nobody.
func boundToOthers(ctx context.Context, s *cmd.Server, role, who []byte) (bool, error) {
	after := ""
	for {
		vs, err := s.Ungated.Binding().List(ctx, rstr.BindingListRequest_builder{
			Filters: []*rstr.BindingFilter{rstr.BindingFilter_builder{Role: rstr.RoleRef_builder{Id: role}.Build()}.Build()},
			Size:    100,
			After:   after,
		}.Build())
		if err != nil {
			return false, err
		}
		for _, v := range vs.GetItems() {
			if len(v.GetGroup().GetId()) > 0 {
				return true, nil
			}
			if bytes.Equal(v.GetHolder().GetId(), who) {
				continue
			}
			h, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
				Ref:    rstr.HolderRef_builder{Id: v.GetHolder().GetId()}.Build(),
				Select: rstr.HolderSelect_builder{DateErased: z.Ptr(true)}.Build(),
			}.Build())
			if status.Code(err) == codes.NotFound {
				continue
			}
			if err != nil {
				return false, err
			}
			if h.GetDateErased() == nil {
				return true, nil
			}
		}
		if after = vs.GetNext(); after == "" {
			return false, nil
		}
	}
}

// ensureRoleNamed is a role called `alias` holding exactly `methods`.
//
// An ensure, run at every provision: made when there is none, and patched to
// `methods` when it is there and holds other methods or lacks a label, rather
// than left alone. The role is what this binary calls as the app, so it is
// written from what the binary says and not from whatever the row says.
//
// And not written when it is as it should be: it was patched at every run, a
// `/roster.RoleService/Patch` in every tenant fronted at every start, where
// the rest of what a provisioner ensures is kept from being a row changed in
// every tenant at a restart.
func ensureRoleNamed(ctx context.Context, s *cmd.Server, at *rstr.TenantRef, alias string, methods []string, labels map[string]string) ([]byte, error) {
	v, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: at, Alias: alias, Methods: methods, Labels: labels,
	}.Build())
	if err == nil {
		return v.GetId(), nil
	}
	if status.Code(err) != codes.AlreadyExists {
		return nil, err
	}

	var id []byte
	err = readAgainWhereLost(func() (*timestamppb.Timestamp, error) {
		got, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
			Ref: rstr.RoleRef_builder{
				Slug: rstr.RoleRefBySlug_builder{Alias: z.Ptr(alias), Tenant: at}.Build(),
			}.Build(),
			// `date_updated` because a patch is refused without the version it
			// is against -- which is the rule keeping two writers from each
			// thinking they wrote last.
			Select: rstr.RoleSelect_builder{DateUpdated: z.Ptr(true), Labels: z.Ptr(true), Methods: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return nil, err
		}
		id = got.GetId()
		next, relabel := withLabels(got.GetLabels(), labels)
		if !relabel && slices.Equal(got.GetMethods(), methods) {
			return nil, nil
		}
		_, err = s.Ungated.Role().Patch(ctx, rstr.RolePatchRequest_builder{
			Ref:         rstr.RoleRef_builder{Id: got.GetId()}.Build(),
			Methods:     methods,
			Labels:      next,
			DateUpdated: got.GetDateUpdated(),
		}.Build())

		return got.GetDateUpdated(), err
	}, func() (*timestamppb.Timestamp, error) {
		got, err := s.Ungated.Role().Get(ctx, rstr.RoleGetRequest_builder{
			Ref:    rstr.RoleRef_builder{Id: id}.Build(),
			Select: rstr.RoleSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return nil, err
		}
		return got.GetDateUpdated(), nil
	})
	if err != nil {
		return nil, err
	}

	return id, nil
}

// ensureBinding binds the role to the holder across the tenant, once.
//
// # Looked for first, and a second refused
//
// This used to `Add` and treat `AlreadyExists` as done, when `Binding` had no
// unique index for it to come back with, since the same role may rightly be
// bound to the same holder at two sites. So every start added one more: a
// deployment found with sixty-three identical `login-app` bindings on one
// holder, one per name per restart. They grant nothing extra and are noise in
// every screen and every audit of who holds what.
//
// So it is looked for first. And a second tenant-wide binding of the pair is
// refused `AlreadyExists` now (`core.Bound`), which is taken as bound: two
// writers that both looked and found none -- two installs at once (#793) --
// leave one.
//
// The tenant-wide one is what this writes, so a binding of the same pair at a
// site is not it and does not count. Its labels are written under the version
// read, and read again where that version is lost ([readAgainWhereLost]).
func ensureBinding(ctx context.Context, s *cmd.Server, role, who []byte, labels map[string]string) error {
	vs, err := s.Ungated.Binding().List(ctx, rstr.BindingListRequest_builder{
		Filters: []*rstr.BindingFilter{rstr.BindingFilter_builder{
			Role:   rstr.RoleRef_builder{Id: role}.Build(),
			Holder: rstr.HolderRef_builder{Id: who}.Build(),
		}.Build()},
	}.Build())
	if err != nil {
		return err
	}
	for _, v := range vs.GetItems() {
		if len(v.GetSite().GetId()) != 0 {
			continue
		}
		if len(labels) == 0 {
			return nil
		}

		ref := rstr.BindingRef_builder{Id: v.GetId()}.Build()
		read := func() (*rstr.Binding, error) {
			return s.Ungated.Binding().Get(ctx, rstr.BindingGetRequest_builder{
				Ref:    ref,
				Select: rstr.BindingSelect_builder{Labels: z.Ptr(true), DateUpdated: z.Ptr(true)}.Build(),
			}.Build())
		}

		return readAgainWhereLost(func() (*timestamppb.Timestamp, error) {
			got, err := read()
			if err != nil {
				return nil, err
			}
			next, ok := withLabels(got.GetLabels(), labels)
			if !ok {
				return nil, nil
			}
			_, err = s.Ungated.Binding().Patch(ctx, rstr.BindingPatchRequest_builder{
				Ref: ref, Labels: next, DateUpdated: got.GetDateUpdated(),
			}.Build())

			return got.GetDateUpdated(), err
		}, func() (*timestamppb.Timestamp, error) {
			got, err := read()
			if err != nil {
				return nil, err
			}
			return got.GetDateUpdated(), nil
		})
	}

	_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role:   rstr.RoleRef_builder{Id: role}.Build(),
		Holder: rstr.HolderRef_builder{Id: who}.Build(),
		Labels: labels,
	}.Build())
	if err != nil && status.Code(err) != codes.AlreadyExists {
		return err
	}

	return nil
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
