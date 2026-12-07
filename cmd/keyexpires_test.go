package cmd_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
)

// TestAKeyIsNotMintedAlreadyExpired: a key whose expiry is not to come is
// refused, at a terminal and on the wire.
//
// `--expires` is how long a key lasts, and `-1h` -- a sign the wrong way
// round, a variable that came out negative -- was added to now and written. So
// was a `date_expired` in the past, sent to `ApiKeyService/Issue`. Each
// answered a token under *this is the only time it is shown*, and the token
// had already stopped working: refused on its first call as any dead key is,
// with nothing to say that it had never been alive (#276). A delegation was
// always refused one.
func TestAKeyIsNotMintedAlreadyExpired(t *testing.T) {
	t.Run("at a terminal", func(t *testing.T) {
		x := require.New(t)

		c := seedbed(t)
		out, err := initRun(t, c)
		x.NoError(err, "init: %s", out)
		c.Client.As = "admin" // who `init` made, named at the box (#284)

		for _, v := range []string{"-1h", "0", "0s"} {
			err := cli.NewCmdControl(&c).Run(t.Context(), []string{"key", "add", "--allow", "/roster.HolderService/List", "--expires=" + v, "loft"})
			x.Error(err, "--expires %s minted a key", v)
			x.ErrorContains(err, "more than nothing")
		}

		s, err := cmd.Build(t.Context(), c)
		x.NoError(err)
		t.Cleanup(func() { s.Close() })

		vs, err := s.Control.Ungated.ApiKey().List(t.Context(), app.ApiKeyListRequest_builder{}.Build())
		x.NoError(err)
		for _, v := range vs.GetItems() {
			x.NotEqual("loft", v.GetAlias())
		}
	})

	t.Run("on the wire", func(t *testing.T) {
		x := require.New(t)

		const issue = "/roster.ApiKeyService/Issue"
		b := keyFor(t, issue)
		ctx := t.Context()
		permits(t, ctx, b, b.Contoso, b.Who, "self", issue)

		own := app.HolderRef_builder{Id: b.Who.Bytes()}.Build()
		as := acting(ctx, b.Token, signedInAt(t, ctx, b, b.Who, []string{issue}, time.Now()))
		cl := app.NewApiKeyServiceClient(b.Conn)

		_, err := cl.Issue(as, app.ApiKeyIssueRequest_builder{
			Holder: own, Alias: "dead", Methods: []string{issue},
			DateExpired: timestamppb.New(time.Now().Add(-time.Hour)),
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)

		v, err := cl.Issue(as, app.ApiKeyIssueRequest_builder{
			Holder: own, Alias: "alive", Methods: []string{issue},
			DateExpired: timestamppb.New(time.Now().Add(time.Hour)),
		}.Build())
		x.NoError(err)
		x.NotEmpty(v.GetToken())
	})
}

func TestRevokingAnAPIKeyStopsTheTokenAndRetainsTheRow(t *testing.T) {
	x := require.New(t)
	b := keyFor(t)
	ctx := t.Context()
	permits(t, ctx, b, b.Contoso, b.Who, "uses-key", getHolder)
	admin := addHolder(t, ctx, b.Server, b.Contoso, "key-admin")
	methods := []string{getHolder, app.ApiKeyService_Revoke_FullMethodName, app.ApiKeyService_Erase_FullMethodName, app.HolderService_SignsIn_FullMethodName}
	permits(t, ctx, b, b.Contoso, admin, "manages-keys", methods...)
	adminToken, _ := keyForApp(t, ctx, b.Server, admin, pdid.Nil, "manager", methods...)
	token, id := keyForApp(t, ctx, b.Server, b.Who, pdid.Nil, "nightly-sync", getHolder)
	asKey := bearing(ctx, token)
	asAdmin := bearing(ctx, adminToken)
	keys := app.NewApiKeyServiceClient(b.Conn)
	holders := app.NewHolderServiceClient(b.Conn)
	who := app.HolderRef_builder{Id: b.Who.Bytes()}.Build()
	readHolder := app.HolderGetRequest_builder{Ref: who}.Build()
	ref := app.ApiKeyRef_builder{Id: id.Bytes()}.Build()
	revoke := app.ApiKeyRevokeRequest_builder{Ref: ref}.Build()

	_, err := holders.Get(asKey, readHolder)
	x.NoError(err)
	_, err = keys.Revoke(asKey, revoke)
	x.Equal(codes.PermissionDenied, status.Code(err))

	first, err := keys.Revoke(asAdmin, revoke)
	x.NoError(err)
	x.NotNil(first.GetDateRevoked())
	_, err = holders.Get(asKey, readHolder)
	x.Equal(codes.Unauthenticated, status.Code(err))
	second, err := keys.Revoke(asAdmin, revoke)
	x.NoError(err)
	x.True(proto.Equal(first.GetDateRevoked(), second.GetDateRevoked()))

	info, err := holders.SignsIn(asAdmin, app.HolderSignsInRequest_builder{Ref: who}.Build())
	x.NoError(err)
	x.Len(info.GetKeys(), 1)
	x.Equal("nightly-sync", info.GetKeys()[0].GetAlias())
	x.True(proto.Equal(first.GetDateRevoked(), info.GetKeys()[0].GetDateRevoked()))
	x.Nil(info.GetKeys()[0].GetDateExpired())

	erased, err := keys.Erase(asAdmin, ref)
	x.NoError(err)
	x.True(erased.GetErased())
	info, err = holders.SignsIn(asAdmin, app.HolderSignsInRequest_builder{Ref: who}.Build())
	x.NoError(err)
	x.Empty(info.GetKeys())
}
