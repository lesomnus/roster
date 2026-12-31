package cmd_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// A key made by signing in at a terminal (`ApiKey.sign_in`) says so, and ends
// with everything else its person was signed in with (#909).

// signInWorld is [keyFor] with an app, and somebody signed in at a browser who
// may mint.
type signInWorld struct {
	*keyedBuilt
	foo     spender
	browser context.Context
}

func signInWorldOf(t *testing.T) signInWorld {
	t.Helper()
	b := keyFor(t, introspect)
	ctx := t.Context()
	w := signInWorld{keyedBuilt: b, foo: spenderFor(t, ctx, b)}
	permits(t, ctx, b, b.Contoso, b.Who, "mints", issueKey, getHolder)
	w.browser = acting(ctx, b.Token, signedInAt(t, ctx, b, b.Who, []string{issueKey}, time.Now()))

	return w
}

func (w signInWorld) issue(as context.Context, whose pdid.Id, alias string, signIn bool) (*app.ApiKeyIssueResponse, error) {
	return app.NewApiKeyServiceClient(w.Conn).Issue(as, app.ApiKeyIssueRequest_builder{
		Holder: app.HolderRef_builder{Id: whose.Bytes()}.Build(),
		App:    app.HolderRef_builder{Id: w.foo.id.Bytes()}.Build(),
		Alias:  alias,
		SignIn: signIn,
	}.Build())
}

func (w signInWorld) introspect(token string) (*pdpb.TokenIntrospectResponse, error) {
	return pdpb.NewTokenServiceClient(w.Conn).Introspect(w.foo.as, pdpb.TokenIntrospectRequest_builder{Token: token}.Build())
}

func (w signInWorld) signOutEverywhere(t *testing.T) time.Time {
	t.Helper()
	v, err := w.Ungated.Holder().Invalidate(t.Context(), app.HolderInvalidateRequest_builder{
		Ref: app.HolderRef_builder{Id: w.Who.Bytes()}.Build(),
	}.Build())
	require.NoError(t, err)

	return v.GetDateInvalidated().AsTime()
}

// TestSigningOutEverywhereEndsASignInAndNoOtherKey, and everything a key is
// read by says so: the app it is for, the person's own page, an administrator's
// two, and the box.
func TestSigningOutEverywhereEndsASignInAndNoOtherKey(t *testing.T) {
	x := require.New(t)
	w := signInWorldOf(t)
	ctx := t.Context()

	terminal, err := w.issue(w.browser, w.Who, "laptop", true)
	x.NoError(err)
	x.True(terminal.GetKey().GetSignIn())
	script, err := w.issue(w.browser, w.Who, "script", false)
	x.NoError(err)

	v, err := w.introspect(terminal.GetToken())
	x.NoError(err)
	x.True(v.GetSignIn(), "the app is not told it is a sign-in")
	x.Empty(v.GetGrant().GetActions())
	v, err = w.introspect(script.GetToken())
	x.NoError(err)
	x.False(v.GetSignIn(), "a key made for a script is said to be a sign-in")

	at := w.signOutEverywhere(t)

	_, err = w.introspect(terminal.GetToken())
	x.Equal(codes.NotFound, status.Code(err), "a sign-in outlived signing out everywhere: %v", err)
	_, err = w.introspect(script.GetToken())
	x.NoError(err, "signing out everywhere ended a key somebody made for a script")

	// said is what a list answers of each: whether it is a sign-in, and when
	// it ended.
	type said struct {
		signIn bool
		ended  *timestamppb.Timestamp
	}
	ends := func(t *testing.T, vs map[string]said) {
		t.Helper()
		x := require.New(t)
		x.True(vs["laptop"].signIn)
		x.NotNil(vs["laptop"].ended, "a sign-in that has ended is listed as one that has not")
		x.True(at.Equal(vs["laptop"].ended.AsTime()), "%v and not %v", vs["laptop"].ended.AsTime(), at)
		x.Contains(vs, "script")
		x.False(vs["script"].signIn)
		x.Nil(vs["script"].ended)
	}

	t.Run("their own page", func(t *testing.T) {
		as := acting(ctx, w.Token, signedInAt(t, ctx, w.keyedBuilt, w.Who, []string{app.MeService_Get_FullMethodName}, time.Now()))
		me, err := app.NewMeServiceClient(w.Conn).Get(as, app.MeGetRequest_builder{}.Build())
		require.NoError(t, err)
		vs := map[string]said{}
		for _, k := range me.GetKeys() {
			vs[k.GetAlias()] = said{k.GetSignIn(), k.GetDateRevoked()}
		}
		ends(t, vs)
	})
	t.Run("HolderService/SignsIn", func(t *testing.T) {
		res, err := w.Ungated.Holder().SignsIn(ctx, app.HolderSignsInRequest_builder{Ref: app.HolderRef_builder{Id: w.Who.Bytes()}.Build()}.Build())
		require.NoError(t, err)
		vs := map[string]said{}
		for _, k := range res.GetKeys() {
			vs[k.GetAlias()] = said{k.GetSignIn(), k.GetDateRevoked()}
		}
		ends(t, vs)
	})
	t.Run("ApiKeyService/List and Get", func(t *testing.T) {
		x := require.New(t)
		sel := app.ApiKeySelect_builder{Alias: z.Ptr(true), SignIn: z.Ptr(true), DateRevoked: z.Ptr(true)}.Build()
		res, err := w.Ungated.ApiKey().List(ctx, app.ApiKeyListRequest_builder{
			Filters: []*app.ApiKeyFilter{app.ApiKeyFilter_builder{Holder: app.HolderRef_builder{Id: w.Who.Bytes()}.Build()}.Build()},
			Select:  sel,
		}.Build())
		x.NoError(err)
		vs := map[string]said{}
		for _, k := range res.GetItems() {
			vs[k.GetAlias()] = said{k.GetSignIn(), k.GetDateRevoked()}
			one, err := w.Ungated.ApiKey().Get(ctx, app.ApiKeyGetRequest_builder{Ref: app.ApiKeyRef_builder{Id: k.GetId()}.Build(), Select: sel}.Build())
			x.NoError(err)
			x.Equal(k.GetDateRevoked().AsTime(), one.GetDateRevoked().AsTime())
		}
		ends(t, vs)
	})
	t.Run("roster key list", func(t *testing.T) {
		x := require.New(t)
		var out bytes.Buffer
		x.NoError(cmd.ListKeys(ctx, &out, w.Server, cmd.Operator{}))
		x.Contains(out.String(), "\tsign-in\tended=")
	})
}

// TestASignInMadeAfterSigningOutEverywhereTakesItsNameAgain: the ended one
// gives up its name, which is what the same terminal asks for again; one that
// is alive keeps it, and so does any other key.
func TestASignInMadeAfterSigningOutEverywhereTakesItsNameAgain(t *testing.T) {
	x := require.New(t)
	w := signInWorldOf(t)

	_, err := w.issue(w.browser, w.Who, "laptop", true)
	x.NoError(err)
	_, err = w.issue(w.browser, w.Who, "laptop", true)
	x.Equal(codes.AlreadyExists, status.Code(err), "a live sign-in lost its name: %v", err)
	_, err = w.issue(w.browser, w.Who, "script", false)
	x.NoError(err)

	w.signOutEverywhere(t)
	browser := acting(t.Context(), w.Token, signedInAt(t, t.Context(), w.keyedBuilt, w.Who, []string{issueKey}, time.Now()))

	_, err = w.issue(browser, w.Who, "script", true)
	x.Equal(codes.AlreadyExists, status.Code(err), "a key that is no sign-in lost its name: %v", err)
	again, err := w.issue(browser, w.Who, "laptop", true)
	x.NoError(err, "the terminal cannot sign in again under its name")
	_, err = w.introspect(again.GetToken())
	x.NoError(err, "a sign-in made after the sign-out is ended by it")
}

// TestOnlySomebodySignedInSaysAKeyIsTheirSignIn: an app may read a sign-in as
// its whole person, so nobody says it of another's key, no key says it, and it
// is not written past the verb.
func TestOnlySomebodySignedInSaysAKeyIsTheirSignIn(t *testing.T) {
	w := signInWorldOf(t)
	ctx := t.Context()

	t.Run("of somebody else's key", func(t *testing.T) {
		x := require.New(t)
		kim := addHolder(t, ctx, w.Server, w.Contoso, "kim")
		_, err := w.issue(w.browser, kim, "kims", false)
		x.NoError(err, "the control: they may make one for them")
		_, err = w.issue(w.browser, kim, "kims-terminal", true)
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
	})
	t.Run("with a key of their own", func(t *testing.T) {
		x := require.New(t)
		token, _ := keyForApp(t, ctx, w.Server, w.Who, pdid.Nil, "mints", issueKey)
		_, err := w.issue(bearing(ctx, token), w.Who, "plain", false)
		x.NoError(err, "the control: the key may mint")
		_, err = w.issue(bearing(ctx, token), w.Who, "widened", true)
		x.Equal(codes.PermissionDenied, status.Code(err), "a key narrowed to one method minted its whole person: %v", err)
	})
	t.Run("on the control plane", func(t *testing.T) {
		_, err := w.Control.Ungated.ApiKey().Issue(ctx, app.ApiKeyIssueRequest_builder{
			Name: "ops", Methods: []string{getHolder}, SignIn: true,
		}.Build())
		require.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
	})
}

// TestAKeyForAnAppEndsItselfAtRosterAndOpensNothingElse: it is no credential
// here for any other method, and is refused there as a string that was never a
// key.
func TestAKeyForAnAppEndsItselfAtRosterAndOpensNothingElse(t *testing.T) {
	x := require.New(t)
	w := signInWorldOf(t)
	ctx := t.Context()
	k, err := w.issue(w.browser, w.Who, "laptop", true)
	x.NoError(err)

	_, err = app.NewMeServiceClient(w.Conn).Get(bearing(ctx, k.GetToken()), app.MeGetRequest_builder{}.Build())
	never, _, merr := keys.Mint(keys.PrefixTenant)
	x.NoError(merr)
	_, none := app.NewMeServiceClient(w.Conn).Get(bearing(ctx, never), app.MeGetRequest_builder{}.Build())
	x.Equal(codes.Unauthenticated, status.Code(err))
	x.Equal(none.Error(), err.Error(), "a real key for an app is told from a string that is none")

	_, err = app.NewApiKeyServiceClient(w.Conn).Renounce(bearing(ctx, k.GetToken()), app.ApiKeyRenounceRequest_builder{}.Build())
	x.NoError(err)
	_, err = w.introspect(k.GetToken())
	x.Equal(codes.NotFound, status.Code(err))
}
