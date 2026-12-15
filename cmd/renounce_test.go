package cmd_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	entaudit "github.com/lesomnus/roster/internal/ent/audit"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
)

// A key is ended by presenting it: `ApiKeyService/Renounce`, which takes
// nothing and ends the key the call was made with, whatever its list names --
// the one exception to *a credential narrows and never widens*, because
// ending yourself hands nobody anything (#716).

const renounce = app.ApiKeyService_Renounce_FullMethodName

// TestAKeyRenouncesItselfWhateverItsListNames: a key that names nothing but a
// read ends itself, is no token at the next asking, and its name is free for
// another key of the same person -- the next sign-in of a terminal under the
// same name.
func TestAKeyRenouncesItselfWhateverItsListNames(t *testing.T) {
	x := require.New(t)
	b := keyFor(t)
	ctx := t.Context()
	permits(t, ctx, b, b.Contoso, b.Who, "reads", getHolder)

	token, _ := keyForApp(t, ctx, b.Server, b.Who, pdid.Nil, "laptop", getHolder)
	holders := app.NewHolderServiceClient(b.Conn)
	read := app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: b.Who.Bytes()}.Build()}.Build()

	_, err := holders.Get(bearing(ctx, token), read)
	x.NoError(err)

	before := time.Now()
	v, err := app.NewApiKeyServiceClient(b.Conn).Renounce(bearing(ctx, token), app.ApiKeyRenounceRequest_builder{}.Build())
	x.NoError(err, "a key that does not name it cannot end itself")
	x.NotNil(v.GetDateErased())
	x.False(v.GetDateErased().AsTime().Before(before.Truncate(time.Second)), "the moment it took effect is before it was asked")

	_, err = holders.Get(bearing(ctx, token), read)
	x.Equal(codes.Unauthenticated, status.Code(err), "a renounced key is still a token")

	// Erased, not revoked: the name comes free, so the next sign-in under
	// it is a key and not a refusal.
	again, _ := keyForApp(t, ctx, b.Server, b.Who, pdid.Nil, "laptop", getHolder)
	_, err = holders.Get(bearing(ctx, again), read)
	x.NoError(err)
}

// TestAKeyRenouncesOnlyItself: there is nothing in the request to name another
// key with, and two keys of one person each end only themselves.
func TestAKeyRenouncesOnlyItself(t *testing.T) {
	x := require.New(t)
	b := keyFor(t)
	ctx := t.Context()
	permits(t, ctx, b, b.Contoso, b.Who, "reads", getHolder)

	d, err := protoregistry.GlobalFiles.FindDescriptorByName("roster.ApiKeyRenounceRequest")
	x.NoError(err)
	x.Zero(d.(protoreflect.MessageDescriptor).Fields().Len(), "the request has a field to point it with")

	one, _ := keyForApp(t, ctx, b.Server, b.Who, pdid.Nil, "one", getHolder)
	other, _ := keyForApp(t, ctx, b.Server, b.Who, pdid.Nil, "other", getHolder)
	holders := app.NewHolderServiceClient(b.Conn)
	read := app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: b.Who.Bytes()}.Build()}.Build()

	_, err = app.NewApiKeyServiceClient(b.Conn).Renounce(bearing(ctx, one), app.ApiKeyRenounceRequest_builder{}.Build())
	x.NoError(err)

	_, err = holders.Get(bearing(ctx, one), read)
	x.Equal(codes.Unauthenticated, status.Code(err))
	_, err = holders.Get(bearing(ctx, other), read)
	x.NoError(err, "renouncing one key of somebody's ended another")
}

// TestARenouncedKeyIsOnTheTrailUnderRenounce: the erase is a line on the key's
// row, under this verb and by its person.
func TestARenouncedKeyIsOnTheTrailUnderRenounce(t *testing.T) {
	x := require.New(t)
	b := keyFor(t)
	ctx := t.Context()

	token, id := keyForApp(t, ctx, b.Server, b.Who, pdid.Nil, "laptop", getHolder)
	_, err := app.NewApiKeyServiceClient(b.Conn).Renounce(bearing(ctx, token), app.ApiKeyRenounceRequest_builder{}.Build())
	x.NoError(err)

	line, err := b.Ent.Audit.Query().
		Where(entaudit.ObjectIdEQ(id.Uuid()), entaudit.ActionEQ(renounce)).
		Only(ctx)
	x.NoError(err, "the erase is not on the trail under the verb")
	x.Equal(b.Who.Uuid(), line.ActorId, "the trail names somebody other than the key's person")
}

// TestOnlyATenantsKeyRenouncesItself: what is not a tenant's key presented as
// the bearer is refused, `FailedPrecondition`, naming what ends it -- a
// deployment's key as itself and answered as a nominated holder, a call
// through a delegation, a console's session -- and a call with no credential
// is `Unauthenticated`, as any is.
func TestOnlyATenantsKeyRenouncesItself(t *testing.T) {
	b := keyFor(t)
	ctx := t.Context()
	renouncing := func(as context.Context) error {
		_, err := app.NewApiKeyServiceClient(b.Conn).Renounce(as, app.ApiKeyRenounceRequest_builder{}.Build())

		return err
	}

	t.Run("a deployment's key", func(t *testing.T) {
		x := require.New(t)

		err := renouncing(bearing(ctx, b.Token))
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "ended where it was made")
	})

	t.Run("a deployment's key answered as the holder a tenant nominated", func(t *testing.T) {
		x := require.New(t)

		spenderFor(t, ctx, b)
		at := metadata.AppendToOutgoingContext(bearing(ctx, b.Token), keys.HeaderAt, front.AtTenant("contoso"))
		_, err := app.NewMeServiceClient(b.Conn).Get(at, app.MeGetRequest_builder{}.Build())
		x.NoError(err, "the key is not answered as the nominated holder, so this proves nothing")

		err = renouncing(at)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "ended where it was made")
	})

	t.Run("a call through a delegation", func(t *testing.T) {
		x := require.New(t)

		// One that names the verb, so that what refuses it is not the list.
		as := acting(ctx, b.Token, signedInAt(t, ctx, b, b.Who, []string{renounce}, time.Now()))
		err := renouncing(as)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "DelegationService/Revoke")
	})

	t.Run("a call with no credential", func(t *testing.T) {
		x := require.New(t)

		err := renouncing(ctx)
		x.Equal(codes.Unauthenticated, status.Code(err), "%v", err)
	})

	t.Run("a console's session", func(t *testing.T) {
		x := require.New(t)

		s, ctx := build(t, func(c *cmd.Config) { c.SignIn.Enabled = true })
		_, err := s.Ungated.Host().Add(ctx, app.HostAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: s.Contoso.Bytes()}.Build(),
			Name:   "contoso.example",
		}.Build())
		x.NoError(err)
		res, err := s.Ungated.Credential().Issue(ctx, app.CredentialIssueRequest_builder{
			Holder: app.HolderRef_builder{Id: s.ContosoUser.Bytes()}.Build(),
		}.Build())
		x.NoError(err)

		conn := pdtest.Serve(t, s.grpc(t))
		var h metadata.MD
		_, err = app.NewAuthServiceClient(conn).SignIn(metadata.NewOutgoingContext(ctx, arrivingAt(t, "contoso.example")),
			app.AuthSignInRequest_builder{Alias: "someone", Secret: []byte(res.GetSecret())}.Build(), grpc.Header(&h))
		x.NoError(err)
		as := metadata.NewOutgoingContext(ctx, metadata.Join(arrivingAt(t, "contoso.example"), metadata.Pairs("cookie", cookieIn(t, h))))

		_, err = app.NewApiKeyServiceClient(conn).Renounce(as, app.ApiKeyRenounceRequest_builder{}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "AuthService/SignOut")
	})
}

// TestWhatAKeyMayRenounceItIsNotShownToHoldNorHandsOn: the exception is made
// where a key's grant is built and where the gate waives, and nowhere else. A
// key that does not name `Renounce` is not shown as holding it
// (`MeService/Get`), does not hand it on in a delegation, and mints no key
// carrying it; its stored list is as it was.
func TestWhatAKeyMayRenounceItIsNotShownToHoldNorHandsOn(t *testing.T) {
	b := keyFor(t, app.VouchService_Delegate_FullMethodName)
	ctx := t.Context()

	t.Run("it is not shown as held, and not handed on in a delegation", func(t *testing.T) {
		x := require.New(t)

		// Somebody who holds everything of roster's, so that what keeps the
		// method out is the key's list and nothing the person lacks.
		erin := addHolder(t, ctx, b.Server, b.Contoso, "erin")
		permits(t, ctx, b, b.Contoso, erin, "holds-all", "/roster.*/*")
		foo := addHolder(t, ctx, b.Server, b.Contoso, "foo")
		methods := []string{app.MeService_Get_FullMethodName, app.DelegationService_Exchange_FullMethodName}
		token, id := keyForApp(t, ctx, b.Server, erin, pdid.Nil, "laptop", methods...)

		me, err := app.NewMeServiceClient(b.Conn).Get(bearing(ctx, token), app.MeGetRequest_builder{}.Build())
		x.NoError(err)
		x.Contains(me.GetMethods(), app.MeService_Get_FullMethodName)
		x.NotContains(me.GetMethods(), renounce, "a key is shown holding what it may only end itself by")

		// The road a key hands on what it may call, which is held to the
		// key's own list (`Exchange`).
		_, err = app.NewDelegationServiceClient(b.Conn).Exchange(bearing(ctx, token), app.DelegationExchangeRequest_builder{
			App:     app.HolderRef_builder{Id: foo.Bytes()}.Build(),
			Methods: []string{renounce},
		}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "a key handed on what its list does not name: %v", err)
		x.ErrorContains(err, "so you may not hand it on")

		v, err := b.Ungated.ApiKey().Get(ctx, app.ApiKeyGetRequest_builder{Ref: app.ApiKeyRef_builder{Id: id.Bytes()}.Build()}.Build())
		x.NoError(err)
		x.Equal(methods, v.GetMethods(), "the key's stored list changed")
	})

	t.Run("and a deployment's key does not hand it out at a sign-in", func(t *testing.T) {
		x := require.New(t)

		_, err := app.NewVouchServiceClient(b.Conn).Delegate(bearing(ctx, b.Token), app.VouchDelegateRequest_builder{
			Who:     app.VouchWho_builder{Id: b.Who.Bytes()}.Build(),
			Secret:  []byte("correct horse battery staple"),
			Methods: []string{renounce},
		}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		x.ErrorContains(err, "hand it out")
	})

	t.Run("and a key it mints does not carry it", func(t *testing.T) {
		x := require.New(t)

		frank := addHolder(t, ctx, b.Server, b.Contoso, "frank")
		permits(t, ctx, b, b.Contoso, frank, "mints", app.ApiKeyService_Issue_FullMethodName, getHolder)
		token, _ := keyForApp(t, ctx, b.Server, frank, pdid.Nil, "laptop", app.ApiKeyService_Issue_FullMethodName, getHolder)

		_, err := app.NewApiKeyServiceClient(b.Conn).Issue(bearing(ctx, token), app.ApiKeyIssueRequest_builder{
			Holder:  app.HolderRef_builder{Id: frank.Bytes()}.Build(),
			Alias:   "minted",
			Methods: []string{getHolder, renounce},
		}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "a key minted a key carrying what nobody holds: %v", err)
	})
}

// TestSigningOutEndsTheKeyAndRemovesTheFile: `roster sign-out` ends the key
// the terminal is configured with, then removes the file it is read from; a
// credential that is not a tenant's key is refused before anything is called.
func TestSigningOutEndsTheKeyAndRemovesTheFile(t *testing.T) {
	b := keyFor(t)
	ctx := t.Context()
	permits(t, ctx, b, b.Contoso, b.Who, "reads", getHolder)
	addr := servedOnAPort(t, b.Server)
	holders := app.NewHolderServiceClient(b.Conn)
	read := app.HolderGetRequest_builder{Ref: app.HolderRef_builder{Id: b.Who.Bytes()}.Build()}.Build()

	terminal := func(credential cmd.Token) cmd.Config {
		return cmd.Config{Client: cmd.ClientConfig{
			Addr: addr, Insecure: true,
			Auth: cmd.ClientAuthConfig{Scheme: "bearer", Credential: credential},
		}}
	}

	t.Run("a key kept in a file", func(t *testing.T) {
		x := require.New(t)

		token, _ := keyForApp(t, ctx, b.Server, b.Who, pdid.Nil, "laptop", getHolder)
		path := filepath.Join(t.TempDir(), "roster", "key")
		x.NoError(os.MkdirAll(filepath.Dir(path), 0o700))
		x.NoError(os.WriteFile(path, []byte(token+"\n"), 0o600))

		c := terminal(credentialOf("${file:" + path + "}"))
		out := stdoutOf(t, root(t, &c), "sign-out")
		x.Contains(out, "the key is ended")
		x.Contains(out, path)

		_, err := os.Stat(path)
		x.ErrorIs(err, os.ErrNotExist, "the file that held the key is still there")
		_, err = holders.Get(bearing(ctx, token), read)
		x.Equal(codes.Unauthenticated, status.Code(err), "the key still works")
	})

	t.Run("a key given as it is", func(t *testing.T) {
		x := require.New(t)

		token, _ := keyForApp(t, ctx, b.Server, b.Who, pdid.Nil, "desktop", getHolder)
		c := terminal(credentialOf(token))
		out := stdoutOf(t, root(t, &c), "sign-out")
		x.Contains(out, "nothing was removed")

		_, err := holders.Get(bearing(ctx, token), read)
		x.Equal(codes.Unauthenticated, status.Code(err), "the key still works")
	})

	t.Run("not a tenant's key", func(t *testing.T) {
		x := require.New(t)

		c := terminal(credentialOf(b.Token))
		err := root(t, &c).Run(ctx, []string{"sign-out"})
		x.Error(err)
		x.True(strings.Contains(err.Error(), "not a tenant's key"), "%v", err)

		_, err = app.NewMeServiceClient(b.Conn).Get(bearing(ctx, b.Token), app.MeGetRequest_builder{}.Build())
		x.NotEqual(codes.Unauthenticated, status.Code(err), "the deployment's key was ended")
	})
}

// servedOnAPort is `s` on a real listener, which is what a terminal dials.
func servedOnAPort(t *testing.T, s *cmd.Server) string {
	t.Helper()

	g, err := s.Grpc(t.Context(), cmd.Config{})
	require.NoError(t, err)
	l, addr := listening(t)
	t.Cleanup(g.Stop)
	go func() { _ = g.Serve(l) }()

	return addr
}
