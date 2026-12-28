package cmd_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/session"
)

// The holder a user key names, the control-plane app and the app nominated
// in a tenant can each have a different period. Write the boundaries alone
// so no revocation or cleanup can account for a refusal.
func TestTheHoldersWindowBoundsIntrospectionAndStreams(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	b := keyFor(t, introspect)
	front := spenderFor(t, ctx, b)
	methods := []string{app.HolderService_Get_FullMethodName}
	api := mintSpent(t, ctx, b, b.Who, front.id, "for-foo", methods, time.Time{})
	rt := mintFor(t, ctx, b, b.Who, "for-roster", methods, time.Time{})
	rd, _, err := keys.Delegate(ctx, b.Ungated, keys.Delegated{
		Holder: b.Who, Issuer: front.id.Bytes(), Methods: methods, For: time.Hour,
	})
	x.NoError(err)
	change := func(s *cmd.Server, id pdid.Id, start, end *timestamppb.Timestamp) {
		t.Helper()
		_, err := s.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
			Ref: app.HolderRef_builder{Id: id.Bytes()}.Build(), DateUpdatedForce: proto.Bool(true),
			DateStarted: start, DateStartedNull: proto.Bool(start == nil),
			DateExpired: end, DateExpiredNull: proto.Bool(end == nil),
		}.Build())
		x.NoError(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	past := timestamppb.New(now.Add(-time.Minute))
	soon := timestamppb.New(now.Add(time.Minute))
	later := timestamppb.New(now.Add(2 * time.Minute))
	change(b.Server, b.Who, past, later)
	change(b.Server, front.id, nil, soon)

	ask := func(token string) (*pdpb.TokenIntrospectResponse, error) {
		return pdpb.NewTokenServiceClient(b.Conn).Introspect(front.as, pdpb.TokenIntrospectRequest_builder{Token: token}.Build())
	}
	who, err := ask(api)
	x.NoError(err)
	x.Nil(who.GetDateExpired(), "an unbounded key would otherwise look usable to Door")
	_, err = ask(rd)
	x.NoError(err)

	// Streams take their deadline from the identity. A bound on the
	// nominee also holds when the key acts on a user's behalf.
	store := keys.Store(b.Control.Ungated, b.Ungated)
	id, err := store.Lookup(ctx, rt)
	x.NoError(err)
	x.True(id.DateExpired.Equal(later.AsTime()))
	via := func(acting bool) (auth.Identity, error) {
		md := metadata.Pairs("authorization", "Bearer "+b.Token, keys.HeaderAt, "@contoso")
		if acting {
			md.Set(keys.HeaderActing, rd)
		}
		return b.Auth.Handle(metadata.NewIncomingContext(ctx, md))
	}
	for _, acting := range []bool{false, true} {
		id, err := via(acting)
		x.NoError(err)
		x.True(id.DateExpired.Equal(soon.AsTime()))
	}
	change(b.Server, b.Who, nil, past)
	for _, token := range []string{api, rd} {
		_, err := ask(token)
		x.Equal(codes.NotFound, status.Code(err))
	}
	_, err = store.Lookup(ctx, rt)
	x.Equal(codes.Unauthenticated, status.Code(err))
	change(b.Server, b.Who, nil, later)
	change(b.Server, front.id, soon, nil)
	for _, acting := range []bool{false, true} {
		_, err := via(acting)
		x.Equal(codes.Unauthenticated, status.Code(err))
	}

	deployment, err := store.Lookup(ctx, b.Token)
	x.NoError(err)
	change(b.Control, b.Service, nil, past)
	_, err = store.Lookup(ctx, b.Token)
	x.Equal(codes.Unauthenticated, status.Code(err))
	_, err = cmd.Resolver(b.Ungated, b.Control.Ungated).Resolve(ctx, deployment)
	x.ErrorIs(err, auth.ErrNoCredential)
	_, err = cmd.OperatorNamed(ctx, b.Server, "loft")
	x.ErrorContains(err, "access period")
}

// After sixteen minutes of a thirty-minute idle window the session is
// due a renewal. An account ending four minutes from now must not shorten
// that renewal. Its deadline can be extended before it falls due.
func TestTheSessionStoresItsOwnEndAndChecksTheHolders(t *testing.T) {
	x := require.New(t)
	b := keyFor(t)
	ctx := t.Context()
	store := session.New(b.Ent, audit.Contents{})
	now := time.Now().UTC().Truncate(time.Second)
	value := authsession.Session{
		Key: "session", Id: b.Who.String(), Grant: frame.Whole(),
		Expires: now.Add(time.Hour), Idle: now.Add(14 * time.Minute),
	}
	x.NoError(store.Put(ctx, value))
	at := func(end time.Time) {
		t.Helper()
		_, err := b.Ungated.Holder().Patch(ctx, app.HolderPatchRequest_builder{
			Ref:         app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
			DateExpired: timestamppb.New(end), DateUpdatedForce: proto.Bool(true),
		}.Build())
		x.NoError(err)
	}
	at(now.Add(4 * time.Minute))
	sessions := authsession.New(store, authsession.WithIdle(30*time.Minute))
	got, err := sessions.Read(ctx, value.Key)
	x.NoError(err)
	x.True(got.Expires.Equal(value.Expires))
	x.True(got.Idle.After(now.Add(29 * time.Minute)))
	at(now.Add(2 * time.Hour))
	kept, err := store.Get(ctx, value.Key)
	x.NoError(err)
	x.True(kept.Until().Equal(got.Idle))
	x.False(kept.Dead(now.Add(20 * time.Minute)))
	at(now.Add(-time.Minute))
	_, err = store.Get(ctx, value.Key)
	x.ErrorIs(err, authsession.ErrNoSession)
	x.ErrorIs(store.Renew(ctx, value.Key, value.Expires), authsession.ErrNoSession)
	value.Key = "late"
	x.ErrorIs(store.Put(ctx, value), authsession.ErrNobody)
	x.NoError(store.Del(ctx, "session"))
}
