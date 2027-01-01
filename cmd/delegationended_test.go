package cmd_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// The holder, the app and an administrator should agree with the next
// attempt to spend the delegation. A partial selection should not have to
// expose the holder's invalidation time to answer that question.
func TestDelegationReadsAfterSigningOutEverywhere(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	b := keyFor(t)
	receiver := addHolder(t, ctx, b.Server, b.Contoso, "calendar")
	admin := addHolder(t, ctx, b.Server, b.Contoso, "reviewer")
	permits(t, ctx, b, b.Contoso, receiver, "receiver", app.DelegationService_Get_FullMethodName)
	permits(t, ctx, b, b.Contoso, admin, "delegation-admins", "/roster.*/*")
	permits(t, ctx, b, b.Contoso, b.Who, "member-reads", app.RoleService_List_FullMethodName, app.DelegationService_Get_FullMethodName, app.DelegationService_List_FullMethodName)
	all := []string{"/roster.*/*"}
	self := bearing(ctx, mintFor(t, ctx, b, b.Who, "mine", all, time.Time{}))
	asAdmin := bearing(ctx, mintFor(t, ctx, b, admin, "inspect", all, time.Time{}))
	key := mintFor(t, ctx, b, receiver, "calendar", all, time.Time{})
	asApp := bearing(ctx, key)
	client := app.NewDelegationServiceClient(b.Conn)
	issue := func() *app.DelegationIssueResponse {
		return issuedFor(t, ctx, b, b.Who, receiver, app.RoleService_List_FullMethodName)
	}
	spend := func(v *app.DelegationIssueResponse) error {
		_, err := app.NewRoleServiceClient(b.Conn).List(acting(ctx, key, v.GetToken()), &app.RoleListRequest{})
		return err
	}

	first := issue()
	x.NoError(spend(first))
	read := app.DelegationGetById(first.GetDelegation().GetId())
	before, err := client.Get(asAdmin, read)
	x.NoError(err)
	x.False(before.GetEnded())
	x.True(before.GetDateExpired().AsTime().After(time.Now()))

	_, err = app.NewMeServiceClient(b.Conn).SignOutEverywhere(self, &app.MeSignOutEverywhereRequest{})
	x.NoError(err)
	x.Equal(codes.Unauthenticated, status.Code(spend(first)))
	want := proto.CloneOf(before)
	want.SetEnded(true)
	for _, as := range []context.Context{self, asAdmin, asApp} {
		got, err := client.Get(as, read)
		x.NoError(err)
		x.True(got.GetEnded())
		x.Nil(got.GetHolder().GetDateInvalidated())
		x.Empty(got.GetSecret())
		x.True(proto.Equal(want, got), "the original expiry, version and other fields must be preserved")
	}

	// New credentials are issued after the stored instant, never on the
	// boundary that is intentionally treated as part of the sign-out.
	time.Sleep(2 * time.Millisecond)
	second := issue()
	x.NoError(spend(second))
	for _, as := range []context.Context{self, asAdmin} {
		for _, sel := range []*app.DelegationSelect{
			nil,
			app.DelegationSelect_builder{All: proto.Bool(true)}.Build(),
			{},
			app.DelegationSelect_builder{Methods: proto.Bool(true)}.Build(),
			app.DelegationSelect_builder{Holder: &app.HolderSelect{}, DateExpired: proto.Bool(true)}.Build(),
			app.DelegationSelect_builder{Holder: app.HolderSelect_builder{DateInvalidated: proto.Bool(true)}.Build()}.Build(),
		} {
			original := proto.CloneOf(sel)
			list := app.DelegationListRequest_builder{
				Select: sel, Size: 1, Filters: []*app.DelegationFilter{app.DelegationFilter_builder{Holder: app.HolderById(b.Who.Bytes())}.Build()},
			}.Build()
			for i, item := range []*app.Delegation{first.GetDelegation(), second.GetDelegation()} {
				page, err := client.List(as, list)
				x.NoError(err)
				x.Len(page.GetItems(), 1)
				got := page.GetItems()[0]
				x.Equal(item.GetId(), got.GetId())
				x.Equal(i == 0, got.GetEnded())
				get, err := client.Get(as, app.DelegationGetRequest_builder{Ref: item.Ref(), Select: sel}.Build())
				x.NoError(err)
				x.True(proto.Equal(get, got), "Get and List differ for %v", sel)
				x.Empty(got.GetSecret())
				x.Equal(sel.GetHolder().GetDateInvalidated(), got.GetHolder().HasDateInvalidated())
				if sel != nil && !sel.GetAll() {
					x.Equal(sel.GetDateCreated(), got.HasDateCreated())
					x.Equal(sel.GetDateExpired(), got.HasDateExpired())
					x.Equal(sel.HasHolder(), got.HasHolder())
				}
				x.Equal(i == 0, page.GetNext() != "")
				list.SetAfter(page.GetNext())
			}
			x.True(proto.Equal(original, sel))
		}
	}

	invalidates(t, ctx, b, b.Who)
	x.Equal(codes.Unauthenticated, status.Code(spend(second)))
	again, err := client.Get(asAdmin, read)
	x.NoError(err)
	x.True(proto.Equal(want, again), "a repeat sign-out changed an earlier delegation")
}

// These comparisons use fixed instants so the inclusive boundaries are
// tested even on databases that round the time at different precisions.
func TestDelegationLifetimeIncludesTheInvalidationInstant(t *testing.T) {
	now := time.Now().UTC()
	d := app.Delegation_builder{
		DateCreated: timestamppb.New(now),
		DateExpired: timestamppb.New(now.Add(time.Minute)),
		Holder:      app.Holder_builder{DateInvalidated: timestamppb.New(now)}.Build(),
	}.Build()
	require.True(t, keys.DelegationEnded(d, now))
	d.GetHolder().SetDateInvalidated(timestamppb.New(now.Add(-time.Nanosecond)))
	require.False(t, keys.DelegationEnded(d, now))
	require.True(t, keys.DelegationEnded(d, now.Add(time.Minute)))
	d.ClearDateExpired()
	require.True(t, keys.DelegationEnded(d, now))
}
