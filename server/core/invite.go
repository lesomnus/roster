package core

import (
	"context"
	"time"

	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/moment"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
)

// Invite mints an invitation for somebody with no way in yet, and answers it
// once to whoever asked, who delivers it (`holder_svc.ext.proto`; the row is
// `Link.invite`, and `vouch.Server.Redeem` spends it).
//
// # The order is who, then whom
//
// Whether the caller may, before anything about the person is said: held
// across the tenant ([Core.acrossTheTenant]) and over somebody who holds no
// more than they do ([Core.mayWriteAWayIn]), since it writes a way into an
// account -- the rule `Identity.Add` is held to. Only then the refusals that
// are about the person, each in words of its own, which tell a caller who may
// invite them nothing they could not read.
//
// # One at a time
//
// The person's row is locked, an earlier invitation of theirs erased and this
// one written, in one transaction: the last one is the one that works, and two
// asked at once are one after the other.
func (s coreHolder) Invite(ctx context.Context, req *app.HolderInviteRequest) (*app.HolderInviteResponse, error) {
	if err := s.acrossTheTenant(ctx, app.HolderService_Invite_FullMethodName); err != nil {
		return nil, err
	}
	if req.GetRef() == nil {
		return nil, status.Error(codes.InvalidArgument, "ref: whom to invite")
	}

	expires, err := inviteExpires(req.GetDateExpired())
	if err != nil {
		return nil, err
	}

	// Through the wall, as the caller: somebody they cannot see is nobody.
	who, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.HolderSelect_builder{
			Labels:       z.Ptr(true),
			DateDisabled: z.Ptr(true), DateStarted: z.Ptr(true), DateExpired: z.Ptr(true),
			Tenant: app.TenantSelect_builder{Config: z.Ptr(true), DateClosed: z.Ptr(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	ref := app.HolderRef_builder{Id: who.GetId()}.Build()
	if err := s.mayWriteAWayIn(ctx, "ref", ref); err != nil {
		return nil, err
	}

	switch {
	case who.NoPerson():
		return nil, status.Error(codes.FailedPrecondition,
			"ref: that is an app's holder, which is no person and is not invited; an app signs in with a key")
	case !who.InWindow(time.Now()):
		return nil, status.Error(codes.FailedPrecondition, "ref: cannot invite somebody outside their access period")
	case who.GetDateDisabled() != nil:
		return nil, status.Error(codes.FailedPrecondition,
			"ref: they are suspended, and somebody not to sign in is somebody not to invite")
	case who.GetTenant().GetDateClosed() != nil:
		return nil, status.Error(codes.FailedPrecondition,
			"ref: their tenant is closed, and nobody of it signs in")
	}

	none, err := vouch.NoWayIn(ctx, s.Next(), who.GetId())
	if err != nil {
		return nil, err
	}
	if !none {
		return nil, status.Error(codes.FailedPrecondition,
			"ref: they can sign in already; an invitation is for somebody with no way in yet")
	}

	if r, err := vouch.Addressed(ctx, s.Next(), who.GetTenant(), who.GetId()); err != nil {
		return nil, err
	} else if r.Holds() {
		return nil, r.Invited()
	}

	// Whoever asked, for the trail and as every link names one; it is not what
	// binds an invitation, which is the tenant (`Link.invite`). The deployment's
	// own work names nobody: empty and not nil, which is the deployment itself
	// (`Link.issued_to`) -- a nil is SQL NULL on PostgreSQL, and the column is
	// NOT NULL -- and is nobody's to spend by that column.
	issuer := []byte{}
	if f, ok := frame.From(ctx); ok && !f.Actor.IsZero() {
		issuer = f.Actor.Bytes()
	}

	token, sum, err := vouch.MintLink()
	if err != nil {
		return nil, err
	}

	holder, err := pdid.From(who.GetId())
	if err != nil {
		return nil, err
	}

	var row *app.Link
	err = s.atomicallyOn(ctx, "invite them", func(next app.Server, drv dialect.Driver) error {
		return s.locked(ctx, drv, next, holder.Bytes(), func(next app.Server, _ dialect.Driver) error {
			if err := endInvitations(ctx, next, ref); err != nil {
				return err
			}

			row, err = next.Link().Add(ctx, app.LinkAddRequest_builder{
				Holder:      ref,
				Secret:      sum,
				IssuedTo:    issuer,
				Invite:      z.Ptr(true),
				DateExpired: timestamppb.New(expires),
			}.Build())

			return err
		})
	})
	if err != nil {
		return nil, err
	}

	return app.HolderInviteResponse_builder{
		Token: token,
		// The row's, as `vouch` answers a link's: what was stored.
		DateExpired: row.GetDateExpired(),
	}.Build(), nil
}

// inviteExpires is when an invitation asked to end at `u` ends: in
// [vouch.InviteFor] where nothing was said, and refused past
// [vouch.InviteWithin] or in the past.
func inviteExpires(u *timestamppb.Timestamp) (time.Time, error) {
	now := time.Now()
	if u == nil {
		return moment.Of(now.Add(vouch.InviteFor)), nil
	}

	at := u.AsTime()
	switch {
	case !at.After(now):
		return time.Time{}, status.Error(codes.InvalidArgument,
			"date_expired: an invitation cannot have already expired")
	case at.After(now.Add(vouch.InviteWithin)):
		return time.Time{}, status.Error(codes.InvalidArgument,
			"date_expired: an invitation lasts thirty days at the most")
	}

	return moment.Of(at), nil
}

// endInvitations erases every invitation of `who`'s still here, through
// `next`: the one about to be written replaces them.
func endInvitations(ctx context.Context, next app.Server, who *app.HolderRef) error {
	var ended [][]byte
	for after := ""; ; {
		page, err := next.Link().List(ctx, app.LinkListRequest_builder{
			Filters: []*app.LinkFilter{app.LinkFilter_builder{Holder: who}.Build()},
			Select:  app.LinkSelect_builder{Invite: z.Ptr(true)}.Build(),
			Size:    100,
			After:   after,
		}.Build())
		if err != nil {
			return err
		}
		for _, v := range page.GetItems() {
			if v.GetInvite() {
				ended = append(ended, v.GetId())
			}
		}
		if after = page.GetNext(); after == "" {
			break
		}
	}

	for _, id := range ended {
		if _, err := next.Link().Erase(ctx, app.LinkRef_builder{Id: id}.Build()); err != nil {
			return err
		}
	}

	return nil
}
