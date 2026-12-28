package cmd_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/auth/authsession"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/session"
)

func readWindow(t *testing.T, h app.HolderServiceClient, as context.Context, ref *app.HolderRef) *app.Holder {
	t.Helper()
	v, err := h.Get(as, app.HolderGetRequest_builder{
		Ref: ref,
		Select: app.HolderSelect_builder{
			DateStarted: proto.Bool(true), DateExpired: proto.Bool(true),
			DateDisabled: proto.Bool(true), DateUpdated: proto.Bool(true),
		}.Build(),
	}.Build())
	require.NoError(t, err)
	return v
}

// A tenant administrator replaces the period on the same person. Neither
// extending it nor clearing it can lift a separate suspension.
func TestTheHoldersWindowAndSuspensionAreIndependent(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, keepingRows)
	h := app.NewHolderServiceClient(served(t, b.Server))
	admin := b.holder(t, ctx, b.Contoso, core.Administers)
	as := asOverTheWire(ctx, admin)
	who := b.ContosoUser
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()
	read := func() *app.Holder { return readWindow(t, h, as, ref) }

	was := read()
	x.Nil(was.GetDateStarted())
	x.Nil(was.GetDateExpired())
	start := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	from := timestamppb.New(start)
	until := timestamppb.New(start.Add(2 * time.Hour))

	editor := b.holder(t, ctx, b.Contoso, "editor")
	b.binds(t, editor, b.role(t, ctx, "profile-editor", app.HolderService_Update_FullMethodName), nil)
	_, err := h.Schedule(asOverTheWire(ctx, editor), app.HolderScheduleRequest_builder{
		Ref: ref, DateUpdated: was.GetDateUpdated(), DateExpired: until,
	}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err), "profile updates do not grant control over account access")
	_, err = h.Schedule(as, app.HolderScheduleRequest_builder{Ref: ref, DateExpired: until}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "a replacement needs the version read")

	for _, bad := range []app.HolderScheduleRequest_builder{
		{},
		{DateStarted: from, Clear: true},
		{DateStarted: until, DateExpired: from},
		{DateStarted: from, DateExpired: from},
		{DateStarted: from, DateExpired: timestamppb.New(start.Add(time.Nanosecond))},
		{DateExpired: &timestamppb.Timestamp{Nanos: -1}},
		{DateStarted: timestamppb.New(time.Date(2300, 1, 1, 0, 0, 0, 0, time.UTC))},
		{DateExpired: timestamppb.New(time.Date(1600, 1, 1, 0, 0, 0, 0, time.UTC))},
	} {
		bad.Ref, bad.DateUpdated = ref, was.GetDateUpdated()
		_, err := h.Schedule(as, bad.Build())
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", bad.Build())
	}
	x.True(proto.Equal(was, read()))

	replace := func(begin, end *timestamppb.Timestamp, clear bool) *app.Holder {
		t.Helper()
		_, err := h.Schedule(as, app.HolderScheduleRequest_builder{
			Ref: ref, DateUpdated: read().GetDateUpdated(),
			DateStarted: begin, DateExpired: end, Clear: clear,
		}.Build())
		x.NoError(err)
		return read()
	}
	got := replace(from, until, false)
	x.True(proto.Equal(from, got.GetDateStarted()))
	x.True(proto.Equal(until, got.GetDateExpired()))
	_, err = h.Disable(as, app.HolderDisableRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	disabled := read().GetDateDisabled()
	x.NotNil(disabled)

	later := timestamppb.New(start.Add(24 * time.Hour))
	got = replace(nil, later, false)
	x.Nil(got.GetDateStarted())
	x.True(proto.Equal(later, got.GetDateExpired()))
	x.True(proto.Equal(disabled, got.GetDateDisabled()))

	_, err = h.Enable(as, app.HolderEnableRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	got = read()
	x.Nil(got.GetDateDisabled())
	x.True(proto.Equal(later, got.GetDateExpired()), "lifting a suspension cleared an expiry")

	_, err = h.Disable(as, app.HolderDisableRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	disabled = read().GetDateDisabled()
	x.NotNil(disabled)
	got = replace(nil, nil, true)
	x.Nil(got.GetDateStarted())
	x.Nil(got.GetDateExpired())
	x.True(proto.Equal(disabled, got.GetDateDisabled()))
	x.Equal(who.Bytes(), got.GetId())

	lines := 0
	for _, v := range linesAbout(t, ctx, b.Ent, who) {
		if v.Action == app.HolderService_Schedule_FullMethodName {
			x.Equal(admin.Uuid(), v.ActorId)
			x.Equal(b.Contoso.Uuid(), v.TenantId)
			lines++
		}
	}
	x.Equal(3, lines, "one audit entry per successful replacement")
}

// No sweeper is running. The browser has its original cookie, the app its
// delegation and the script a key with no expiry of its own.
func TestClosingAHoldersWindowEndsIssuedAccessAndRefusesSignIn(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	b := keyedFor(t, func(c *cmd.Config) { c.SignIn.Enabled = true },
		app.HolderService_Get_FullMethodName, app.HolderService_Schedule_FullMethodName)
	mayList(t, ctx, b, b.Who, listHolders)
	const host = "contoso.example"
	const password = "correct horse battery staple"
	answersAt(t, b.Server, b.Contoso, host)
	x.NoError(setFor(ctx, b.Server, b.Who.Bytes(), password))

	h := app.NewHolderServiceClient(b.Conn)
	as := bearing(ctx, b.Token)
	ref := app.HolderRef_builder{Id: b.Who.Bytes()}.Build()
	replace := func(start, end *timestamppb.Timestamp) {
		t.Helper()
		_, err := h.Schedule(as, app.HolderScheduleRequest_builder{
			Ref: ref, DateUpdated: readWindow(t, h, as, ref).GetDateUpdated(),
			DateStarted: start, DateExpired: end,
		}.Build())
		x.NoError(err)
	}
	site := metadata.NewOutgoingContext(ctx, arrivingAt(t, host))
	login := func(want codes.Code) string {
		t.Helper()
		var hdr metadata.MD
		_, err := app.NewAuthServiceClient(b.Conn).SignIn(site,
			app.AuthSignInRequest_builder{Alias: "someone", Secret: []byte(password)}.Build(), grpc.Header(&hdr))
		x.Equal(want, status.Code(err), "%v", err)
		cookie := cookieOf(hdr)
		x.Equal(want == codes.OK, cookie != "")
		return cookie
	}
	past := timestamppb.New(time.Now().Add(-time.Hour))
	future := timestamppb.New(time.Now().Add(time.Hour))
	replace(future, nil)
	login(codes.Unauthenticated)
	replace(past, future)
	cookie := login(codes.OK)
	key := mintFor(t, ctx, b, b.Who, "script", []string{listHolders}, time.Time{})
	delegation := delegates(t, ctx, b, b.Who, []string{listHolders}, 0)
	check := func(want codes.Code) {
		t.Helper()
		for name, call := range map[string]context.Context{
			"session":    metadata.AppendToOutgoingContext(site, "cookie", cookie),
			"key":        bearing(ctx, key),
			"delegation": acting(ctx, b.Token, delegation),
		} {
			_, err := h.List(call, app.HolderListRequest_builder{}.Build())
			x.Equal(want, status.Code(err), "%s: %v", name, err)
		}
	}
	check(codes.OK)

	// Race the server's idle renewal with an early cutoff. Either can
	// commit first, but neither ordering can give access past the cutoff.
	store := session.New(b.Ent, audit.Contents{})
	_, value, _ := strings.Cut(cookie, "=")
	renew := func() error { return store.Renew(ctx, value, time.Now().Add(time.Minute)) }
	x.NoError(renew())
	cutoff := app.HolderScheduleRequest_builder{
		Ref: ref, DateUpdated: readWindow(t, h, as, ref).GetDateUpdated(), DateExpired: past,
	}.Build()
	done := make(chan error, 1)
	go func() { done <- renew() }()
	_, err := h.Schedule(as, cutoff)
	raced := <-done
	x.NoError(err)
	x.True(raced == nil || errors.Is(raced, authsession.ErrNoSession), "%v", raced)
	x.ErrorIs(renew(), authsession.ErrNoSession)
	check(codes.Unauthenticated)
	login(codes.Unauthenticated)

	replace(nil, future)
	x.ErrorIs(renew(), authsession.ErrNoSession)
	check(codes.Unauthenticated)

	// A natural expiry has no writer at the boundary. Move the stored
	// deadline behind the clock without running Schedule's revocations.
	// Reopening is now the first opportunity to retire those credentials.
	cookie = login(codes.OK)
	key = mintFor(t, ctx, b, b.Who, "second", []string{listHolders}, time.Time{})
	delegation = delegates(t, ctx, b, b.Who, []string{listHolders}, 0)
	check(codes.OK)
	_, err = b.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
		Ref: ref, DateUpdated: readWindow(t, h, as, ref).GetDateUpdated(), DateExpired: past,
	}.Build())
	x.NoError(err)
	check(codes.Unauthenticated)
	replace(nil, future)
	check(codes.Unauthenticated)
	login(codes.OK)
}

// A schedule holds the person's row during its admin check, even in a
// deployment where no second connection is available.
func TestScheduleUsesOneConnection(t *testing.T) {
	b, ctx := build(t, func(c *cmd.Config) { c.Db.MaxOpenConns = 1 })
	admin := b.holder(t, ctx, b.Contoso, core.Administers)
	h := b.Walled.Holder()
	as, cancel := context.WithTimeout(framed(ctx, admin, b.Contoso), 5*time.Second)
	defer cancel()
	ref := app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build()
	v, err := h.Get(as, app.HolderGetRequest_builder{Ref: ref}.Build())
	require.NoError(t, err)
	_, err = h.Schedule(as, app.HolderScheduleRequest_builder{Ref: ref, DateUpdated: v.GetDateUpdated(), DateExpired: timestamppb.New(time.Now().Add(-time.Minute))}.Build())
	require.NoError(t, err)
}

// A request authorized while this account was still active can be in
// flight when the administrator moves its start forward. The issue must
// either be refused or be among the keys retired by that change.
func TestAScheduleAndASelfIssuedKeyAreOrdered(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	admin := b.holder(t, ctx, b.Contoso, core.Administers)
	who := b.ContosoUser
	as := b.as(ctx, who, b.Contoso)
	op := framed(ctx, admin, b.Contoso)
	ref := app.HolderRef_builder{Id: who.Bytes()}.Build()
	v, err := b.Walled.Holder().Get(op, app.HolderGetRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	issue := func(alias string) (*app.ApiKeyIssueResponse, error) {
		return b.Walled.ApiKey().Issue(as, app.ApiKeyIssueRequest_builder{
			Holder: ref, Alias: alias, Methods: []string{app.MeService_Get_FullMethodName},
		}.Build())
	}
	first, err := issue("before")
	x.NoError(err)
	type result struct {
		value *app.ApiKeyIssueResponse
		err   error
	}
	done := make(chan result, 1)
	go func() {
		r, err := issue("racing")
		done <- result{r, err}
	}()
	_, err = b.Walled.Holder().Schedule(op, app.HolderScheduleRequest_builder{
		Ref: ref, DateUpdated: v.GetDateUpdated(), DateStarted: timestamppb.New(time.Now().Add(time.Hour)),
	}.Build())
	other := <-done
	x.NoError(err)
	keys := []*app.ApiKeyIssueResponse{first}
	if other.err == nil {
		keys = append(keys, other.value)
	} else {
		x.Equal(codes.Unauthenticated, status.Code(other.err), "%v", other.err)
	}
	for _, k := range keys {
		got, err := b.Ungated.ApiKey().Get(ctx, app.ApiKeyGetRequest_builder{
			Ref:    app.ApiKeyRef_builder{Id: k.GetKey().GetId()}.Build(),
			Select: app.ApiKeySelect_builder{DateRevoked: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)
		x.NotNil(got.GetDateRevoked())
	}
	_, err = issue("after")
	x.Equal(codes.Unauthenticated, status.Code(err), "%v", err)
}
