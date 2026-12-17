package core

import (
	"context"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/vouch"
)

// Where a tenant says its domains' people sign in through their domain's
// connection only (`TenantConfig.routed_only`), what is written about them is
// held to it as well as what signs them in (`server/vouch`, [vouch.Routed]).
//
//   - **No account at another connection is written for them**
//     ([coreIdentity.Add], and so `Attest`): by the person, by a front door's
//     first link, by an administrator. A way in that would not be let in is
//     not written, as `directorys` writes none at the directory's connection.
//   - **An address at a routed domain is proved by its connection's word
//     alone** ([coreEmail.Attest] on another provider's word, and a mailbox
//     link, [coreEmail.Claim] and [coreEmail.Confirm]). So a domain's person is
//     somebody the domain's own connection vouched for, and another provider's
//     *verified* makes nobody one.
//   - **They do not step out of it themselves**: their own erase of such an
//     address is refused ([coreEmail.Erase]), and neither an account at another
//     connection nor a password is a way in left to them when they unlink their
//     last at their own ([coreIdentity.notTheirLastWayIn]).
//
// Each is `FailedPrecondition`: a rule of the tenant's about the state a write
// would leave, and not about how far the caller reaches (`docs/usage/rules.md`).
// So a front door tells a first link refused for it from one it may not write,
// which is `PermissionDenied` (`arrives.ErrUnlinked`).
//
// The deployment's own work is not asked any of the first three, as it is not
// asked `directorys`: the box writes an account or an address where it must,
// and is also the way back where the directory is down, by turning the setting
// off. The last way in is counted for everybody, as it always was.

// routedOf is who the holder `ref` names is to their tenant ([vouch.Route]),
// read through this stack as every rule here reads: empty where the tenant
// does not say `routed_only`, and where the reference names nobody this caller
// can see, which the write it was asked for refuses as what it is.
func (s Core) routedOf(ctx context.Context, ref *app.HolderRef) (vouch.Route, error) {
	if ref == nil {
		return vouch.Route{}, nil
	}

	v, err := s.Next().Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref:    ref,
		Select: app.HolderSelect_builder{Tenant: app.TenantSelect_builder{Config: z.Ptr(true)}.Build()}.Build(),
	}.Build())
	switch status.Code(err) {
	case codes.OK:
	case codes.NotFound, codes.InvalidArgument:
		return vouch.Route{}, nil
	default:
		return vouch.Route{}, err
	}

	return vouch.Routed(ctx, s.Next(), v.GetTenant(), v.GetId())
}

// routedAccount refuses an account at `provider` written for a domain's person
// whose connections it is not one of.
func (s Core) routedAccount(ctx context.Context, field string, holder *app.HolderRef, provider string) error {
	if s.deployment(ctx) {
		return nil
	}

	r, err := s.routedOf(ctx, holder)
	if err != nil || r.Through(provider) {
		return err
	}

	return status.Errorf(codes.FailedPrecondition,
		"%s: %s, and an account at %s is not written for somebody who has a proved address there",
		field, r.Said(), provider)
}

// routedAddress is the connection a tenant's domains' people sign in through
// for `address`, where the tenant says `routed_only` and the address is at a
// mail domain of it that names one; empty anywhere else. `tenant` is read
// with its settings where it is not already ([routedTenant]).
func (s Core) routedAddress(ctx context.Context, tenant *app.Tenant, address string) (string, error) {
	if !vouch.RoutedOnly(tenant) {
		return "", nil
	}

	return vouch.RoutesTo(ctx, s.Next(), tenant.GetId(), address)
}

// routedTenant is the tenant `id` with its settings, read through this stack.
func (s Core) routedTenant(ctx context.Context, id []byte) (*app.Tenant, error) {
	return s.Next().Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Id: id}.Build(),
		Select: app.TenantSelect_builder{Config: z.Ptr(true)}.Build(),
	}.Build())
}

// provedByMailbox refuses a mailbox's proof of an address at a routed domain
// ([coreEmail.Claim], [coreEmail.Confirm]): such an address is proved by its
// connection's word alone.
func provedByMailbox(field, address, to string) error {
	return status.Errorf(codes.FailedPrecondition,
		"%s: people with an address at %s sign in here through %s only, and such an address is proved by %s's word alone, not by a link to its mailbox",
		field, front.Domain(address), to, to)
}

// ownRoutedAddress refuses a person's own erase of a proved address of theirs
// at a routed domain: they do not step out of being one of its people
// themselves. An administrator's erase is not refused, nor the deployment's.
func (s coreEmail) ownRoutedAddress(ctx context.Context, row *app.Email) error {
	f, framed := frame.From(ctx)
	if !framed || s.deployment(ctx) || row.GetDateVerified() == nil {
		return nil
	}
	if f.Actor.IsZero() || !bytesEq(f.Actor.Bytes(), row.GetHolder().GetId()) {
		return nil
	}

	t, err := s.routedTenant(ctx, row.GetTenantId())
	if err != nil {
		return err
	}
	to, err := s.routedAddress(ctx, t, row.GetAddress())
	if err != nil || to == "" {
		return err
	}

	return status.Errorf(codes.FailedPrecondition,
		"ref: people with an address at %s sign in here through %s only, and you are one of them by this address; it is not erased by you -- an administrator of your organisation erases it",
		front.Domain(row.GetAddress()), to)
}
