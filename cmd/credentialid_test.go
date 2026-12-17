package cmd_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/session"
)

// A call says which credential it came with (payday's
// `TokenIntrospectResponse.credential_id`, `frame.Frame.CredentialId`).
//
// It is the identifier of the row the credential is kept as -- the key's, the
// delegation's, the session's -- which is what an app names one by to end it
// or to show it, and never the token or anything made from it. `id` names the
// person a key hangs off, so two keys of one person were one answer.

// TestIntrospectSaysWhichKeyOrDelegationATokenIs: an app asking about a key
// minted for it, and about a delegation issued to it, is answered the row's
// identifier beside the person's.
func TestIntrospectSaysWhichKeyOrDelegationATokenIs(t *testing.T) {
	x := require.New(t)
	b := keyFor(t, introspect)
	ctx := t.Context()

	const y = "/foo.Permission/Y"
	foo := spenderFor(t, ctx, b)
	token, key := keyForApp(t, ctx, b.Server, b.Who, foo.id, "for-foo", y)
	other, otherKey := keyForApp(t, ctx, b.Server, b.Who, foo.id, "for-foo-too", y)

	rd, d, err := keys.Delegate(ctx, b.Ungated, keys.Delegated{
		Holder:  b.Who,
		Issuer:  issuerOf(t, ctx, b),
		Methods: []string{y},
		For:     time.Hour,
	})
	x.NoError(err)

	c := pdpb.NewTokenServiceClient(b.Conn)
	ask := func(as context.Context, token string) *pdpb.TokenIntrospectResponse {
		t.Helper()

		v, err := c.Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: token}.Build())
		require.NoError(t, err)

		return v
	}

	for _, tc := range []struct {
		what  string
		as    context.Context
		token string
		row   []byte
	}{
		{"a key for the app", foo.as, token, key.Bytes()},
		{"another key of the same person", foo.as, other, otherKey.Bytes()},
		{"a delegation issued to the app", bearing(ctx, b.Token), rd, d.GetId()},
	} {
		t.Run(tc.what, func(t *testing.T) {
			x := require.New(t)

			v := ask(tc.as, tc.token)
			x.Equal(b.Who.Bytes(), v.GetId(), "the person is who a token stands for")
			x.Equal(tc.row, v.GetCredentialId(), "the app is not told which credential the token is")
			x.NotContains(string(v.GetCredentialId()), tc.token)
			x.NotEqual(keys.Sum(tc.token), v.GetCredentialId(), "what a token is found by was answered as its name")
		})
	}
}

// TestACallToRosterSaysWhichCredentialItCameWith: roster's own door puts the
// same identifier on the frame of a call to roster, for each road a key or a
// delegation comes in by.
func TestACallToRosterSaysWhichCredentialItCameWith(t *testing.T) {
	x := require.New(t)
	b := keyFor(t, app.HolderService_Get_FullMethodName)
	ctx := t.Context()

	door := auth.InterceptorUnary(pd.App, b.Auth, cmd.Resolver(b.Ungated, b.Control.Ungated), cmd.Public)

	deployment := issuerOf(t, ctx, b)
	foo := spenderFor(t, ctx, b) // a nomination, which roster-at reads
	rt, own := keyForApp(t, ctx, b.Server, b.Who, pdid.Nil, "rosters", app.HolderService_Get_FullMethodName)
	rd, d, err := keys.Delegate(ctx, b.Ungated, keys.Delegated{
		Holder:  b.Who,
		Issuer:  deployment,
		Methods: []string{app.HolderService_Get_FullMethodName},
		For:     time.Hour,
	})
	x.NoError(err)

	for _, tc := range []struct {
		what string
		md   metadata.MD
		row  []byte
		who  pdid.Id
	}{
		{"a deployment key", metadata.Pairs("authorization", "Bearer "+b.Token), deployment, pdid.Nil},
		{"a tenant key", metadata.Pairs("authorization", "Bearer "+rt), own.Bytes(), b.Who},
		{"a delegation", metadata.Pairs("authorization", "Bearer "+b.Token, keys.HeaderActing, rd), d.GetId(), b.Who},
		{"a key narrowed by roster-at", metadata.Pairs("authorization", "Bearer "+b.Token, keys.HeaderAt, front.AtTenant("contoso")), deployment, foo.id},
	} {
		t.Run(tc.what, func(t *testing.T) {
			x := require.New(t)

			var f *frame.Frame
			_, err := door(metadata.NewIncomingContext(ctx, tc.md), nil,
				&grpc.UnaryServerInfo{FullMethod: app.HolderService_Get_FullMethodName},
				func(ctx context.Context, _ any) (any, error) {
					f = frame.Must(ctx)
					return nil, nil
				})
			x.NoError(err)
			x.NotNil(f)
			if tc.who != pdid.Nil {
				x.Equal(tc.who, f.Actor)
			}
			x.Equal(tc.row, f.CredentialId(), "the frame does not say which credential the call came with")
		})
	}
}

// TestASessionSaysWhichSessionItIs: a session kept by roster's store is named
// by its row, read back as the session's credential, and a call made with its
// cookie carries it.
func TestASessionSaysWhichSessionItIs(t *testing.T) {
	x := require.New(t)

	var c cmd.Config
	b, ctx := build(t, func(cc *cmd.Config) {
		cc.SignIn.Enabled = true
		c = *cc
	})
	cs, err := c.Audit.Contents()
	x.NoError(err)

	_, err = b.Ungated.Host().Add(ctx, app.HostAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		Name:   "contoso.example",
	}.Build())
	x.NoError(err)
	res, err := b.Ungated.Credential().Issue(ctx, app.CredentialIssueRequest_builder{
		Holder: app.HolderRef_builder{Id: b.ContosoUser.Bytes()}.Build(),
	}.Build())
	x.NoError(err)

	signIn := app.NewAuthServiceClient(pdtest.Serve(t, b.grpc(t)))
	var h metadata.MD
	_, err = signIn.SignIn(metadata.NewOutgoingContext(ctx, arrivingAt(t, "contoso.example")),
		app.AuthSignInRequest_builder{Alias: "someone", Secret: []byte(res.GetSecret())}.Build(), grpc.Header(&h))
	x.NoError(err)
	cookie := cookieIn(t, h)
	_, value, _ := strings.Cut(cookie, "=")
	id := sessionOf(t, ctx, b.Ent, value)

	v, err := session.New(b.Ent, cs).Get(ctx, value)
	x.NoError(err)
	x.Equal(id.Bytes(), v.CredentialId, "the store does not say which session it answered")

	door := auth.InterceptorUnary(pd.App, b.Auth, cmd.Resolver(b.Ungated, nil), cmd.Public)
	var f *frame.Frame
	_, err = door(metadata.NewIncomingContext(ctx, metadata.Join(arrivingAt(t, "contoso.example"), metadata.Pairs("cookie", cookie))), nil,
		&grpc.UnaryServerInfo{FullMethod: app.HolderService_Get_FullMethodName},
		func(ctx context.Context, _ any) (any, error) {
			f = frame.Must(ctx)
			return nil, nil
		})
	x.NoError(err)
	x.Equal(b.ContosoUser, f.Actor)
	x.Equal(id.Bytes(), f.CredentialId(), "a call made with a session does not say which session")
}
