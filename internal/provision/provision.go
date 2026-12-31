// Package provision installs apps and their roles in a tenant. The roster
// commands and an embedded deployment apply the same documents, ordering
// releases and protecting the tenant's own grants in the same way.
package provision

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/cmd"
	rstr "github.com/lesomnus/roster/rstr"
)

// HolderNamed is a holder called `alias` in the tenant, made if there is none,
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
// administrator refused erasing them (#276). [HolderFound] looks; this writes,
// once the holder is the app's to write.
func HolderNamed(ctx context.Context, s *cmd.Server, at *rstr.TenantRef, alias string, labels map[string]string) ([]byte, bool, error) {
	v, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: alias, Labels: labels}.Build())
	if err == nil {
		return v.GetId(), true, nil
	}
	if status.Code(err) != codes.AlreadyExists {
		return nil, false, err
	}

	got, err := Labelled(ctx, s, rstr.HolderRef_builder{
		Slug: rstr.HolderRefBySlug_builder{Alias: z.Ptr(alias), Tenant: at}.Build(),
	}.Build(), labels)
	if err != nil {
		return nil, false, err
	}

	return got, false, nil
}

// Labelled writes `labels` on the holder `ref` where it lacks them or says
// otherwise, leaving the rest of its labels as they are, and answers with its
// identifier. Nothing is written where nothing would change.
//
// Under the version it read, and read again where that version is lost
// ([readAgainWhereLost]): a patch of the whole map, sent over a version
// another writer has moved, would put back what that writer took away.
// [rstr.LabelAppRelease] is not handed to it: an app's record is written by
// [recordWritten] alone.
func Labelled(ctx context.Context, s *cmd.Server, ref *rstr.HolderRef, labels map[string]string) ([]byte, error) {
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
		next, ok := WithLabels(got.GetLabels(), labels)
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

// HolderFound is the holder called `alias` in the tenant, or nil where there is
// none. It makes nobody and writes nothing: what a provisioner asks before it
// decides whether a holder of its app's name is its own to use
// ([HolderNamed]).
func HolderFound(ctx context.Context, s *cmd.Server, at *rstr.TenantRef, alias string) ([]byte, error) {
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

// Somebodys is why a holder and a role found by an app's name are not the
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
func Somebodys(ctx context.Context, s *cmd.Server, tenant, alias string, who, role []byte, mine map[string]string) (string, error) {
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

// WithLabels is `have` with `want` over it, and whether that differs from
// `have` -- so a row already carrying them is not written again.
func WithLabels(have, want map[string]string) (map[string]string, bool) {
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

// RoleNamed is the role called `alias` in the tenant, or nil when there is none.
func RoleNamed(ctx context.Context, s *cmd.Server, at *rstr.TenantRef, alias string) ([]byte, error) {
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
// The question [EnsureRoleNamed] has to ask before it rewrites a role it finds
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

// EnsureRoleNamed is a role called `alias` holding exactly `methods`.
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
func EnsureRoleNamed(ctx context.Context, s *cmd.Server, at *rstr.TenantRef, alias string, methods []string, labels map[string]string) ([]byte, error) {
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
		next, relabel := WithLabels(got.GetLabels(), labels)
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

// EnsureBinding binds the role to the holder across the tenant, once.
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
func EnsureBinding(ctx context.Context, s *cmd.Server, role, who []byte, labels map[string]string) error {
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
			next, ok := WithLabels(got.GetLabels(), labels)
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
