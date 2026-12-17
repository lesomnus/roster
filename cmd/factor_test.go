package cmd_test

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
)

// TestSomebodyRemovesASecondFactorOfTheirOwn is `Credential.Erase` on the wire
// the verb that existed, served, with the layer it owed.
//
// A person removes a factor they no longer have -- the phone that was lost --
// by calling the operator's verb about their own row, which is the line. What
// the layer adds: password removal is an operator action, and the row's holder
// is held to `mayReach`, so a plain person cannot take a factor off somebody
// wider than they are.
func TestSomebodyRemovesASecondFactorOfTheirOwn(t *testing.T) {
	const erase = "/roster.CredentialService/Erase"

	x := require.New(t)
	b := keyFor(t, erase)
	ctx := t.Context()

	own := app.HolderRef_builder{Id: b.Who.Bytes()}.Build()

	// A password and a phone, set the operator way.
	_, err := b.Ungated.Credential().Set(ctx, app.CredentialSetRequest_builder{Holder: own, Secret: []byte("correct horse battery staple")}.Build())
	x.NoError(err)
	_, err = b.Ungated.Credential().Enrol(ctx, app.CredentialEnrolRequest_builder{Holder: own, Kind: vouch.KindTotp, Name: "phone"}.Build())
	x.NoError(err)

	// A sign-in of hers a moment old, which is what taking a factor off one's
	// own account takes (`TestASecondFactorOfYourOwnTakesAFreshSignIn`).
	permits(t, ctx, b, b.Contoso, b.Who, "self", erase)
	hers := acting(ctx, b.Token, signedInAt(t, ctx, b, b.Who, []string{erase}, time.Now()))
	cl := app.NewCredentialServiceClient(b.Conn)

	byKind := func(who *app.HolderRef, kind, name string) *app.CredentialRef {
		return app.CredentialRef_builder{
			Kind: app.CredentialRefByKind_builder{Holder: who, Kind: ptr(kind), Name: ptr(name)}.Build(),
		}.Build()
	}

	t.Run("the holder cannot erase their own password", func(t *testing.T) {
		x := require.New(t)

		_, err := cl.Erase(hers, byKind(own, vouch.KindPassword, ""))
		x.Equal(codes.FailedPrecondition, status.Code(err), "a password was removed")
	})

	t.Run("the phone goes, and the password still signs her in", func(t *testing.T) {
		x := require.New(t)

		_, err := cl.Erase(hers, byKind(own, vouch.KindTotp, "phone"))
		x.NoError(err)

		ways, err := b.Ungated.Holder().SignsIn(ctx, app.HolderSignsInRequest_builder{Ref: own}.Build())
		x.NoError(err)
		x.Len(ways.GetCredentials(), 1)
		x.Equal(vouch.KindPassword, ways.GetCredentials()[0].GetKind())

		// Twice is once: erasing what is not there succeeds and removes
		// nothing, which is `Erase`'s rule.
		_, err = cl.Erase(hers, byKind(own, vouch.KindTotp, "phone"))
		x.NoError(err)
	})

	t.Run("and not somebody wider's", func(t *testing.T) {
		x := require.New(t)

		boss := addHolder(t, ctx, b.Server, b.Contoso, "boss")
		theirs := app.HolderRef_builder{Id: boss.Bytes()}.Build()
		permits(t, ctx, b, b.Contoso, boss, "admin", "/roster.HolderService/Erase")
		_, err := b.Ungated.Credential().Enrol(ctx, app.CredentialEnrolRequest_builder{Holder: theirs, Kind: vouch.KindTotp, Name: "key"}.Build())
		x.NoError(err)

		_, err = cl.Erase(hers, byKind(theirs, vouch.KindTotp, "key"))
		x.Equal(codes.PermissionDenied, status.Code(err), "a plain person took a factor off an administrator")
	})
}

func TestAnOperatorErasesAPasswordOnlyWithAnotherWorkingSignIn(t *testing.T) {
	x := require.New(t)
	s, c, out := adminDeployment(t, func(c *cmd.Config) {
		c.Vouch.Keys = []string{"one:" + base64.StdEncoding.EncodeToString(freshKey(t))}
	})
	conn, as := adminPort(t, s, c, out)
	ctx := t.Context()
	b := &built{Server: s}
	tenant := b.tenant(t, ctx, "contoso")
	who := b.holder(t, ctx, tenant, "someone")
	holderRef := app.HolderRef_builder{Id: who.Bytes()}.Build()
	password := app.CredentialRef_builder{
		Kind: app.CredentialRefByKind_builder{Holder: holderRef, Kind: ptr(vouch.KindPassword)}.Build(),
	}.Build()
	verifier := vouch.New(s.Ungated, s.Ungated, vouch.WithKeys(s.Keyring))
	seed := enrolled(t, ctx, s.Ungated.Credential(), verifier, who)
	b.identity(t, ctx, who, "disconnected", "sub-1")
	credentials := app.NewCredentialServiceClient(conn)

	_, err := credentials.Erase(as, password)
	x.Equal(codes.FailedPrecondition, status.Code(err))
	x.ErrorContains(err, "the only way they can sign in")

	b.connected(t, ctx, tenant, "github")
	b.identity(t, ctx, who, "github", "sub-2")
	asHolder := b.asNobody(ctx, who, tenant)
	attempt := app.VouchVerifyRequest_builder{
		Who:    app.VouchWho_builder{Id: who.Bytes()}.Build(),
		Secret: []byte("correct horse battery staple"),
	}.Build()
	first, err := verifier.Verify(asHolder, attempt)
	x.NoError(err)
	x.NotEmpty(first.GetContinuation())

	erased, err := credentials.Erase(as, password)
	x.NoError(err)
	x.True(erased.GetErased())
	erased, err = credentials.Erase(as, password)
	x.NoError(err)
	x.False(erased.GetErased())

	old, err := verifier.Verify(asHolder, attempt)
	x.NoError(err)
	x.False(old.GetOk())
	x.Empty(old.GetContinuation())
	second, err := verifier.Continue(asHolder, app.VouchContinueRequest_builder{
		Continuation: first.GetContinuation(),
		Kind:         vouch.KindTotp,
		Secret:       []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
	}.Build())
	x.NoError(err)
	x.False(second.GetVerified().GetOk())

	methods, err := app.NewHolderServiceClient(conn).SignsIn(as, app.HolderSignsInRequest_builder{Ref: holderRef}.Build())
	x.NoError(err)
	x.Len(methods.GetIdentities(), 2)
	x.Len(methods.GetCredentials(), 1)
	x.Equal(vouch.KindTotp, methods.GetCredentials()[0].GetKind())
}
