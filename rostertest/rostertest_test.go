package rostertest_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/reach"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

const get = "/loft.AssetService/Get"

// roster is what [rostertest.External] and [rostertest.Embedded] both are.
type roster interface {
	Dial(t testing.TB, opts ...grpc.DialOption) *grpc.ClientConn
	As(ctx context.Context) (context.Context, error)

	Person(t testing.TB, tenant pdid.Id, alias string) pdid.Id
	Password(t testing.TB, holder pdid.Id) string
	KeyFor(t testing.TB, holder pdid.Id, methods ...string) string
	Suspend(t testing.TB, holder pdid.Id)
	Reinstate(t testing.TB, holder pdid.Id)
	Erase(t testing.TB, holder pdid.Id)
	SignOutEverywhere(t testing.TB, holder pdid.Id)
	Close(t testing.TB, tenant pdid.Id)
	Reopen(t testing.TB, tenant pdid.Id)
	Role(t testing.TB, alias string, methods ...string) *rstr.RoleRef
	Bind(t testing.TB, role *rstr.RoleRef, who pdid.Id, site *rstr.SiteRef) *rstr.BindingRef
}

var (
	_ roster = (*rostertest.External)(nil)
	_ roster = (*rostertest.Embedded)(nil)
)

// TestEachActIsMadeOnBothRosters: every act a test makes happen is made on
// either roster, and is so when it returns -- read back at the box.
func TestEachActIsMadeOnBothRosters(t *testing.T) {
	// The app may ask what a key for it is, and serves `/loft.*/*`, which
	// acme's administrator then holds at it and may hand on.
	allow := rostertest.Allow(append(reach.Methods, pdpb.TokenService_Introspect_FullMethodName)...)

	ex := rostertest.NewExternal(t, allow, rostertest.Serves("/loft.*/*"))
	em := rostertest.NewEmbedded(t, allow)
	for name, r := range map[string]struct {
		roster
		box    rstr.Server
		tenant pdid.Id
	}{
		"of its own":      {ex, ex.Server.Ungated, ex.Acme},
		"in this process": {em, em.Server.Ungated, em.Dir},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			ctx := t.Context()
			holder := func(who pdid.Id) *rstr.Holder {
				v, err := r.box.Holder().Get(ctx, rstr.HolderGetRequest_builder{
					Ref:    rstr.HolderRef_builder{Id: who.Bytes()}.Build(),
					Select: rstr.HolderSelect_builder{All: proto.Bool(true)}.Build(),
				}.Build())
				x.NoError(err)
				return v
			}
			tenant := func() *rstr.Tenant {
				v, err := r.box.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
					Ref:    rstr.TenantRef_builder{Id: r.tenant.Bytes()}.Build(),
					Select: rstr.TenantSelect_builder{DateClosed: proto.Bool(true)}.Build(),
				}.Build())
				x.NoError(err)
				return v
			}

			lee := r.Person(t, r.tenant, "lee")
			x.Equal("lee", holder(lee).GetAlias(), "a person")

			x.NotEmpty(r.Password(t, lee))
			ways, err := r.box.Holder().SignsIn(ctx, rstr.HolderSignsInRequest_builder{Ref: rstr.HolderRef_builder{Id: lee.Bytes()}.Build()}.Build())
			x.NoError(err)
			x.Len(ways.GetCredentials(), 1, "a password")
			x.Equal("password", ways.GetCredentials()[0].GetKind())

			// A key for the app, which the app asks roster about.
			key := r.KeyFor(t, lee, get)
			as, err := r.As(ctx)
			x.NoError(err)
			said, err := pdpb.NewTokenServiceClient(r.Dial(t)).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: key}.Build())
			x.NoError(err)
			x.Equal(lee.Bytes(), said.GetId(), "a key of theirs")
			x.Equal([]string{get}, said.GetGrant().GetActions(), "for the app, with what it was minted with")

			bound := r.Bind(t, r.Role(t, "staff", get), lee, nil)
			b, err := r.box.Binding().Get(ctx, rstr.BindingGetRequest_builder{
				Ref:    bound,
				Select: rstr.BindingSelect_builder{Holder: rstr.HolderSelect_builder{}.Build(), Role: rstr.RoleSelect_builder{App: rstr.HolderSelect_builder{}.Build()}.Build()}.Build(),
			}.Build())
			x.NoError(err)
			x.Equal(lee.Bytes(), b.GetHolder().GetId(), "bound to them")
			x.NotEmpty(b.GetRole().GetApp().GetId(), "a role of the app's")

			r.Suspend(t, lee)
			x.NotNil(holder(lee).GetDateDisabled(), "suspended")
			r.Reinstate(t, lee)
			x.Nil(holder(lee).GetDateDisabled(), "and back")

			r.SignOutEverywhere(t, lee)
			x.NotNil(holder(lee).GetDateInvalidated(), "signed out everywhere")

			r.Close(t, r.tenant)
			x.NotNil(tenant().GetDateClosed(), "the tenant closed")
			r.Reopen(t, r.tenant)
			x.Nil(tenant().GetDateClosed(), "and open again")

			r.Erase(t, lee)
			_, err = r.box.Holder().Get(ctx, rstr.HolderGetRequest_builder{Ref: rstr.HolderRef_builder{Id: lee.Bytes()}.Build()}.Build())
			x.Equal(codes.NotFound, status.Code(err), "erased")
		})
	}
}

// TestAnActOnTheExternalRosterIsHeardOnItsStream: what [rostertest.External]
// makes happen is made over the served stack, so the app's stream hears it,
// as it would not a write through the server in this process.
func TestAnActOnTheExternalRosterIsHeardOnItsStream(t *testing.T) {
	x := require.New(t)
	e := rostertest.NewExternal(t, rostertest.Allow(standing.Methods...))
	as, err := e.As(t.Context())
	x.NoError(err)
	s, err := rstr.NewSyncServiceClient(e.Dial(t)).Watch(as, rstr.SyncWatchRequest_builder{}.Build())
	x.NoError(err)
	// Listening once the header roster sends when it has subscribed is read,
	// as a follower reads it.
	_, err = s.Header()
	x.NoError(err)
	e.Listening(t)

	e.SignOutEverywhere(t, e.Kim)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		v, err := s.Recv()
		x.NoError(err)
		if string(v.GetHolder()) == string(e.Kim.Bytes()) {
			return
		}
	}
	t.Fatal("nothing about them came down the stream")
}
