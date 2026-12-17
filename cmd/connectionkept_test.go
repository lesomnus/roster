package cmd_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/otx/otxtest"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdtest"
	"go.opentelemetry.io/otel/attribute"

	"github.com/lesomnus/roster/cmd"
	entconnection "github.com/lesomnus/roster/internal/ent/connection"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
)

// A connection keeps its client secret, sealed, for a tenant whose provider is
// its own (`Connection.secret`, `server/core/connection.go`).

// keptSecret is a client secret as a provider issues one.
const keptSecret = "8Q~a-client-secret-of-contosos-own-okta"

// keptBed is a deployment with a control plane and three callers of contoso's
// connections over the wire: its administrator, with a key of their own; the
// front door, a deployment key narrowed to the holder contoso nominated for
// it, whose role names what a front door calls; and the deployment, the same
// key as itself, whose list names everything.
type keptBed struct {
	*keyedBuilt

	connections app.ConnectionServiceClient
	contoso     *app.TenantRef

	admin, front, deployment context.Context

	// adminToken is the administrator's key, and frontOwn a tenant's key of
	// the front door's own holder, which may call everything it holds.
	adminToken, frontOwn string
}

func keptBedFor(t *testing.T, with func(*cmd.Config)) *keptBed {
	t.Helper()
	ctx := t.Context()

	b := keyedFor(t, with, "/roster.*/*")
	nominates(t, b.Server, b.Contoso, b.Service, b.Who)
	permits(t, ctx, b, b.Contoso, b.Who, "front-door",
		app.ConnectionService_Add_FullMethodName,
		app.ConnectionService_Update_FullMethodName,
		app.ConnectionService_Get_FullMethodName,
		app.ConnectionService_Reveal_FullMethodName,
	)

	// The administrator `Tenant.Add` made it with, bound to the role that
	// names everything of the tenant's.
	v, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{
			Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Alias: z.Ptr(app.HolderAdministers),
		}.Build()}.Build(),
		Select: app.HolderSelect_builder{}.Build(),
	}.Build())
	require.NoError(t, err)
	admin := mustId(t, v.GetId())
	adminToken := mintFor(t, ctx, b, admin, "admin", []string{"/roster.*/*"}, time.Time{})
	frontOwn := mintFor(t, ctx, b, b.Who, "front-door", []string{"/roster.*/*"}, time.Time{})

	return &keptBed{
		keyedBuilt:  b,
		connections: app.NewConnectionServiceClient(b.Conn),
		contoso:     app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
		admin:       bearing(ctx, adminToken),
		front:       arrivedAt(ctx, b.Token, app.AtTenant("contoso")),
		deployment:  bearing(ctx, b.Token),
		adminToken:  adminToken,
		frontOwn:    frontOwn,
	}
}

// add is a connection of contoso's at `issuer`, as `as` adds it.
func (b *keptBed) add(as context.Context, name, issuer string, with func(*app.ConnectionAddRequest_builder)) (*app.Connection, error) {
	req := app.ConnectionAddRequest_builder{Tenant: b.contoso, Name: name, Issuer: issuer, ClientId: "the-app"}
	if with != nil {
		with(&req)
	}

	return b.connections.Add(as, req.Build())
}

// read is the row as the deployment's own work reads it, past every layer
// that clears a secret: `secret_ref`, the sealed bytes, and the issuer.
func (b *keptBed) read(t *testing.T, name string) *app.Connection {
	t.Helper()
	v, err := b.Ungated.Connection().Get(t.Context(), app.ConnectionGetRequest_builder{
		Ref:    app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{Tenant: b.contoso, Name: z.Ptr(name)}.Build()}.Build(),
		Select: app.ConnectionSelect_builder{All: z.Ptr(true)}.Build(),
	}.Build())
	require.NoError(t, err)

	return v
}

// update writes `with` over the row `name` as `as`, under the version read.
func (b *keptBed) update(t *testing.T, as context.Context, name string, with func(*app.ConnectionUpdateRequest_builder)) error {
	t.Helper()
	v := b.read(t, name)
	req := app.ConnectionUpdateRequest_builder{
		Ref:         app.ConnectionRef_builder{Id: v.GetId()}.Build(),
		DateUpdated: v.GetDateUpdated(),
	}
	with(&req)
	_, err := b.connections.Update(as, req.Build())

	return err
}

// reveal asks for `name`'s secret as `as`, for `issuer`.
func (b *keptBed) reveal(as context.Context, name, issuer string) (string, error) {
	v, err := b.connections.Reveal(as, app.ConnectionRevealRequest_builder{
		Ref:    app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{Tenant: b.contoso, Name: z.Ptr(name)}.Build()}.Build(),
		Issuer: issuer,
	}.Build())
	if err != nil {
		return "", err
	}

	return string(v.GetSecret()), nil
}

// sealedUnder holds a stored secret to being sealed, under the key named, and
// to not holding what it seals.
func sealedUnder(t *testing.T, key string, stored []byte, plain string) {
	t.Helper()
	require.True(t, bytes.HasPrefix(stored, []byte(key+".")), "the secret is not sealed under %q", key)
	require.False(t, bytes.Contains(stored, []byte(plain)), "the row holds the secret in the clear")
}

// keyring is `vouch.keys` as a deployment writes it, of the keys named.
func keyring(t *testing.T, names ...string) []string {
	t.Helper()
	out := []string{}
	for _, n := range names {
		out = append(out, n+":"+base64.StdEncoding.EncodeToString(freshKey(t)))
	}

	return out
}

const (
	okta     = "https://contoso.okta.example"
	elsewher = "https://idp.attacker.example"
)

// TestAConnectionKeepsItsSecretSealedForTheIssuerItWasGivenFor: whoever may
// write a connection may give it a secret -- a tenant's administrator, a
// deployment key narrowed to the tenant, the deployment -- and it is sealed
// under the deployment's keyring, with `secret_ref` saying `roster:kept`
// beside it; and the eight rules a write of one is held to, each by name.
func TestAConnectionKeepsItsSecretSealedForTheIssuerItWasGivenFor(t *testing.T) {
	b := keptBedFor(t, nil)

	t.Run("a tenant's administrator gives one, and it is sealed", func(t *testing.T) {
		x := require.New(t)
		v, err := b.add(b.admin, "okta", okta, func(r *app.ConnectionAddRequest_builder) { r.Secret = []byte(keptSecret) })
		x.NoError(err)
		x.Equal(app.SecretKept, v.GetSecretRef())
		x.Empty(v.GetSecret(), "the answer to the write carried the secret")

		got := b.read(t, "okta")
		x.Equal(app.SecretKept, got.GetSecretRef())
		sealedUnder(t, "one", got.GetSecret(), keptSecret)
	})

	t.Run("and so does a deployment key narrowed to the tenant, and the deployment", func(t *testing.T) {
		x := require.New(t)
		_, err := b.add(b.front, "portal-made", okta, func(r *app.ConnectionAddRequest_builder) { r.Secret = []byte(keptSecret) })
		x.NoError(err)
		_, err = b.add(b.deployment, "deployment-made", okta, func(r *app.ConnectionAddRequest_builder) { r.Secret = []byte(keptSecret) })
		x.NoError(err)
		x.Equal(app.SecretKept, b.read(t, "portal-made").GetSecretRef())
		x.Equal(app.SecretKept, b.read(t, "deployment-made").GetSecretRef())
	})

	// 1. Theirs, to the issuer they name: with a new issuer, and over a
	// reference of the deployment's, which a tenant could take away anyway.
	t.Run("one sent with a new issuer, over the deployment's reference, is the tenant's", func(t *testing.T) {
		x := require.New(t)
		_, err := b.add(b.deployment, "entra", "https://login.microsoftonline.com/contoso/v2.0",
			func(r *app.ConnectionAddRequest_builder) { r.SecretRef = "env:CONTOSO_ENTRA_SECRET" })
		x.NoError(err)

		x.NoError(b.update(t, b.admin, "entra", func(r *app.ConnectionUpdateRequest_builder) {
			r.Issuer = z.Ptr(okta)
			r.Secret = []byte(keptSecret)
		}))
		got := b.read(t, "entra")
		x.Equal(okta, got.GetIssuer())
		x.Equal(app.SecretKept, got.GetSecretRef())
		sealedUnder(t, "one", got.GetSecret(), keptSecret)
	})

	// 2. One or the other.
	t.Run("one beside a reference of the deployment's is refused", func(t *testing.T) {
		x := require.New(t)
		_, err := b.add(b.deployment, "both", okta, func(r *app.ConnectionAddRequest_builder) {
			r.Secret = []byte(keptSecret)
			r.SecretRef = "env:CONTOSO_SECRET"
		})
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "secret")

		err = b.update(t, b.deployment, "okta", func(r *app.ConnectionUpdateRequest_builder) {
			r.Secret = []byte(keptSecret)
			r.SecretRef = z.Ptr("env:CONTOSO_SECRET")
		})
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	})

	// 3. One road for one thing.
	t.Run("one sent empty is refused, and says what takes one away", func(t *testing.T) {
		x := require.New(t)
		err := b.update(t, b.admin, "okta", func(r *app.ConnectionUpdateRequest_builder) { r.Secret = []byte{} })
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "secret_ref empty")
		x.Equal(app.SecretKept, b.read(t, "okta").GetSecretRef())
	})

	// 4. roster's own scheme is roster's to write.
	t.Run("a reference in roster's scheme without a secret is refused", func(t *testing.T) {
		x := require.New(t)
		for _, as := range []context.Context{b.admin, b.deployment} {
			_, err := b.add(as, "word", okta, func(r *app.ConnectionAddRequest_builder) { r.SecretRef = app.SecretKept })
			x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
			x.Contains(status.Convert(err).Message(), "send it as secret")

			err = b.update(t, as, "okta", func(r *app.ConnectionUpdateRequest_builder) { r.SecretRef = z.Ptr("roster:other") })
			x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		}

		_, err := b.add(b.deployment, "public", okta, nil)
		x.NoError(err)
		err = b.update(t, b.deployment, "public", func(r *app.ConnectionUpdateRequest_builder) { r.SecretRef = z.Ptr(app.SecretKept) })
		x.Equal(codes.InvalidArgument, status.Code(err), "a connection that keeps nothing was said to keep a secret: %v", err)
	})

	t.Run("and the word sent back whole changes nothing", func(t *testing.T) {
		x := require.New(t)
		was := b.read(t, "okta")
		x.NoError(b.update(t, b.admin, "okta", func(r *app.ConnectionUpdateRequest_builder) {
			r.SecretRef = z.Ptr(app.SecretKept)
			r.Issuer = z.Ptr(okta)
			r.Scopes = []string{"email", "profile"}
		}))
		got := b.read(t, "okta")
		x.Equal(app.SecretKept, got.GetSecretRef())
		x.Equal(was.GetSecret(), got.GetSecret(), "a form sent back whole changed the secret")
	})

	// 6. The secret was given for the issuer it was given with.
	t.Run("a new issuer over a secret that stays kept is refused to everybody", func(t *testing.T) {
		x := require.New(t)
		for _, as := range []context.Context{b.admin, b.front, b.deployment} {
			err := b.update(t, as, "okta", func(r *app.ConnectionUpdateRequest_builder) { r.Issuer = z.Ptr(elsewher) })
			x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
			x.Contains(status.Convert(err).Message(), "send the secret again")
		}
		_, err := b.Ungated.Connection().Update(t.Context(), app.ConnectionUpdateRequest_builder{
			Ref: app.ConnectionRef_builder{Id: b.read(t, "okta").GetId()}.Build(), DateUpdated: b.read(t, "okta").GetDateUpdated(),
			Issuer: z.Ptr(elsewher),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "the box moved a kept secret's issuer: %v", err)
		x.Equal(okta, b.read(t, "okta").GetIssuer())
	})

	// 5. Taken away, or replaced by a reference: the secret goes in the same
	// write, and who may name a reference is `maySend`'s.
	t.Run("a reference over a kept secret takes it, and is the deployment's", func(t *testing.T) {
		x := require.New(t)
		err := b.update(t, b.admin, "okta", func(r *app.ConnectionUpdateRequest_builder) { r.SecretRef = z.Ptr("env:FABRIKAM_SECRET") })
		x.Equal(codes.PermissionDenied, status.Code(err), "a tenant named one of the deployment's secrets: %v", err)

		x.NoError(b.update(t, b.deployment, "deployment-made", func(r *app.ConnectionUpdateRequest_builder) {
			r.SecretRef = z.Ptr("env:CONTOSO_SECRET")
		}))
		got := b.read(t, "deployment-made")
		x.Equal("env:CONTOSO_SECRET", got.GetSecretRef())
		x.Empty(got.GetSecret(), "the kept secret outlived the reference that replaced it")
	})

	t.Run("and one taken away goes, and then the issuer may move", func(t *testing.T) {
		x := require.New(t)
		x.NoError(b.update(t, b.admin, "portal-made", func(r *app.ConnectionUpdateRequest_builder) {
			r.SecretRef = z.Ptr("")
			r.Issuer = z.Ptr(elsewher)
		}))
		got := b.read(t, "portal-made")
		x.Empty(got.GetSecretRef())
		x.Empty(got.GetSecret(), "the kept secret outlived being taken away")
		x.Equal(elsewher, got.GetIssuer())
	})

	// 7. RFC 6749, appendix A.2, and never said back.
	t.Run("one that is no client secret is refused, and not repeated", func(t *testing.T) {
		for name, secret := range map[string]string{
			"a line end pasted with it": keptSecret + "\n",
			"a tab inside it":           "8Q~a\tsecret",
			"a letter beyond ASCII":     "8Q~a-sécret",
			"a space before it":         " " + keptSecret,
			"a space after it":          keptSecret + " ",
			"more than 4096 bytes":      strings.Repeat("s", core.MaxClientSecret+1),
		} {
			t.Run(name, func(t *testing.T) {
				x := require.New(t)
				err := b.update(t, b.admin, "okta", func(r *app.ConnectionUpdateRequest_builder) { r.Secret = []byte(secret) })
				x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
				x.NotContains(status.Convert(err).Message(), strings.TrimSpace(secret)[:4], "the refusal said the secret back")
			})
		}
		x := require.New(t)
		err := b.update(t, b.admin, "okta", func(r *app.ConnectionUpdateRequest_builder) { r.Secret = []byte(keptSecret + "\r\n") })
		x.Contains(status.Convert(err).Message(), "line end")
		x.NoError(b.update(t, b.admin, "okta", func(r *app.ConnectionUpdateRequest_builder) {
			r.Secret = []byte(strings.Repeat("s", core.MaxClientSecret))
		}), "a secret of the most bytes there may be was refused")
	})

	// 8. A deployment with no key keeps none.
	t.Run("a deployment with no key keeps none, and says which setting", func(t *testing.T) {
		x := require.New(t)
		none := keptBedFor(t, withoutKeyring)
		_, err := none.add(none.admin, "okta", okta, func(r *app.ConnectionAddRequest_builder) { r.Secret = []byte(keptSecret) })
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "vouch.keys")

		_, err = none.add(none.admin, "public", okta, nil)
		x.NoError(err, "a public client needs no key")
	})
}

// TestAPatchWritesNoSecretAndKeepsTheRulesOfOne: `Patch` is the deployment's
// own writers', which know no secret; a reference in roster's scheme, one
// that replaces a kept secret and the issuer of one that stays kept are held
// there as everywhere.
func TestAPatchWritesNoSecretAndKeepsTheRulesOfOne(t *testing.T) {
	b := keptBedFor(t, nil)
	ctx := t.Context()
	_, err := b.add(b.admin, "okta", okta, func(r *app.ConnectionAddRequest_builder) { r.Secret = []byte(keptSecret) })
	require.NoError(t, err)

	patch := func(with func(*app.ConnectionPatchRequest_builder)) error {
		v := b.read(t, "okta")
		req := app.ConnectionPatchRequest_builder{Ref: app.ConnectionRef_builder{Id: v.GetId()}.Build(), DateUpdated: v.GetDateUpdated()}
		with(&req)
		_, err := b.Ungated.Connection().Patch(ctx, req.Build())

		return err
	}

	t.Run("a secret on it is refused", func(t *testing.T) {
		err := patch(func(r *app.ConnectionPatchRequest_builder) { r.Secret = []byte(keptSecret) })
		require.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
	})
	t.Run("and roster's own scheme", func(t *testing.T) {
		err := patch(func(r *app.ConnectionPatchRequest_builder) { r.SecretRef = z.Ptr("roster:other") })
		require.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
		require.NoError(t, patch(func(r *app.ConnectionPatchRequest_builder) { r.SecretRef = z.Ptr(app.SecretKept) }),
			"the word on a row that says it was refused")
	})
	t.Run("and a new issuer under a secret that stays", func(t *testing.T) {
		err := patch(func(r *app.ConnectionPatchRequest_builder) { r.Issuer = z.Ptr(elsewher) })
		require.Equal(t, codes.FailedPrecondition, status.Code(err), "%v", err)
	})
	t.Run("and a reference takes the secret with it", func(t *testing.T) {
		x := require.New(t)
		x.NoError(patch(func(r *app.ConnectionPatchRequest_builder) { r.SecretRef = z.Ptr("env:CONTOSO_SECRET") }))
		got := b.read(t, "okta")
		x.Equal("env:CONTOSO_SECRET", got.GetSecretRef())
		x.Empty(got.GetSecret())
	})
}

// TestAFileAndATemplateNameNoSecretRosterKeeps: a resources file and a
// template know no `secret`, and refuse a `secret_ref` in roster's own
// scheme where they are read: a file would be a secret in a file, and a
// reference is how a file names one.
func TestAFileAndATemplateNameNoSecretRosterKeeps(t *testing.T) {
	file := func(key string) string {
		return "resources:\n  - kind: Tenant\n    alias: newco\n  - kind: Connection\n    tenant: newco\n    name: okta\n" +
			"    issuer: https://idp.example.test\n    client_id: abc\n    " + key + "\n"
	}

	t.Run("a file's roster:kept", func(t *testing.T) {
		_, err := cmd.ReadResources(declare(t, file("secret_ref: roster:kept")))
		require.ErrorContains(t, err, "secret_ref")
		require.ErrorContains(t, err, "roster's own scheme")
	})
	t.Run("a file's secret", func(t *testing.T) {
		_, err := cmd.ReadResources(declare(t, file("secret: "+keptSecret)))
		require.Error(t, err)
		require.NotContains(t, err.Error(), keptSecret, "the refusal said the secret back")
	})
	t.Run("a template's roster:kept", func(t *testing.T) {
		err := core.TemplatesMeant("tenant.templates", map[string]core.Template{"workspace": {
			Hosts: []string{"{alias}.example.test"},
			Connections: []*app.ConnectionAddRequest{app.ConnectionAddRequest_builder{
				Name: "okta", Issuer: okta, ClientId: "abc", SecretRef: app.SecretKept,
			}.Build()},
		}})
		require.ErrorContains(t, err, "secret_ref")
		require.ErrorContains(t, err, "roster's own scheme")
	})
}

// TestAnErasedConnectionTakesItsSecretWithIt: what erases a connection that
// keeps a secret empties the column and the word first, in the same write --
// nothing brings an erased connection back, so a secret left on its row would
// be kept for nobody.
func TestAnErasedConnectionTakesItsSecretWithIt(t *testing.T) {
	x := require.New(t)
	b := keptBedFor(t, nil)
	ctx := t.Context()

	v, err := b.add(b.admin, "okta", okta, func(r *app.ConnectionAddRequest_builder) { r.Secret = []byte(keptSecret) })
	x.NoError(err)
	_, err = b.connections.Erase(b.admin, app.ConnectionRef_builder{Id: v.GetId()}.Build())
	x.NoError(err)

	raw, err := b.Ent.Connection.Query().Where(entconnection.NameEQ("okta")).Only(ctx)
	x.NoError(err)
	x.NotNil(raw.DateErased, "the connection was not erased")
	x.Empty(raw.SecretRef)
	x.Empty(raw.Secret, "an erased connection kept its secret")
}

// TestAKeptSecretIsRevealedToAFrontDoorAlone: `ConnectionService/Reveal`
// answers a deployment key narrowed to the tenant, whose holder there holds
// it, and refuses everybody else whatever their role names; another tenant's
// connection is not there, and one that keeps none, or names another issuer
// than asked, is said so in its own words.
func TestAKeptSecretIsRevealedToAFrontDoorAlone(t *testing.T) {
	b := keptBedFor(t, nil)
	ctx := t.Context()

	_, err := b.add(b.admin, "okta", okta, func(r *app.ConnectionAddRequest_builder) { r.Secret = []byte(keptSecret) })
	require.NoError(t, err)
	_, err = b.add(b.admin, "public", okta, nil)
	require.NoError(t, err)

	t.Run("a deployment key narrowed to the tenant is answered", func(t *testing.T) {
		got, err := b.reveal(b.front, "okta", okta)
		require.NoError(t, err)
		require.Equal(t, keptSecret, got)
	})

	delegation := delegates(t, ctx, b.keyedBuilt, b.Who, []string{app.ConnectionService_Reveal_FullMethodName}, 5*time.Minute)
	for name, as := range map[string]context.Context{
		"a tenant's administrator with /roster.*/*":       b.admin,
		"a tenant's key of the front door's own holder":   bearing(ctx, b.frontOwn),
		"a delegation the deployment key acts by":         acting(ctx, b.Token, delegation),
		"a deployment key as itself, whose list names it": b.deployment,
	} {
		t.Run("and "+name+" is refused", func(t *testing.T) {
			_, err := b.reveal(as, "okta", okta)
			require.Equal(t, codes.PermissionDenied, status.Code(err), "%v", err)
		})
	}
	// The front door's holder, whose role names it, in a frame no credential
	// came with: what a tenant's administrator at a console is, to this rule.
	t.Run("and its holder in process, with no key, is refused", func(t *testing.T) {
		as := frame.Into(ctx, frame.New(b.Who, b.Contoso, frame.Whole()).WithScope(frame.Only(b.Contoso)))
		_, err := b.Walled.Connection().Reveal(as, app.ConnectionRevealRequest_builder{
			Ref: app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{Tenant: b.contoso, Name: z.Ptr("okta")}.Build()}.Build(), Issuer: okta,
		}.Build())
		require.Equal(t, codes.PermissionDenied, status.Code(err), "%v", err)
	})
	t.Run("and a call with no frame is refused", func(t *testing.T) {
		_, err := b.Ungated.Connection().Reveal(ctx, app.ConnectionRevealRequest_builder{
			Ref: app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{Tenant: b.contoso, Name: z.Ptr("okta")}.Build()}.Build(), Issuer: okta,
		}.Build())
		require.Equal(t, codes.PermissionDenied, status.Code(err), "%v", err)
	})
	t.Run("and a narrowed key whose holder there does not hold it is refused", func(t *testing.T) {
		x := require.New(t)
		fabrikam := add(t, ctx, b.Server, "fabrikam")
		who := addHolder(t, ctx, b.Server, fabrikam, "front")
		nominates(t, b.Server, fabrikam, b.Service, who)
		permits(t, ctx, b.keyedBuilt, fabrikam, who, "reads", app.ConnectionService_Get_FullMethodName)
		_, err := b.Ungated.Connection().Add(ctx, app.ConnectionAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: fabrikam.Bytes()}.Build(), Name: "okta", Issuer: okta, ClientId: "abc",
			Secret: []byte(keptSecret),
		}.Build())
		x.NoError(err)

		_, err = b.connections.Reveal(arrivedAt(ctx, b.Token, app.AtTenant("fabrikam")), app.ConnectionRevealRequest_builder{
			Ref: app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{
				Tenant: app.TenantRef_builder{Id: fabrikam.Bytes()}.Build(), Name: z.Ptr("okta"),
			}.Build()}.Build(),
			Issuer: okta,
		}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)

		t.Run("and another tenant's connection is not there", func(t *testing.T) {
			_, err := b.connections.Reveal(b.front, app.ConnectionRevealRequest_builder{
				Ref: app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{
					Tenant: app.TenantRef_builder{Id: fabrikam.Bytes()}.Build(), Name: z.Ptr("okta"),
				}.Build()}.Build(),
				Issuer: okta,
			}.Build())
			require.Equal(t, codes.NotFound, status.Code(err), "%v", err)
		})
	})

	t.Run("and an operator at the admin port is refused", func(t *testing.T) {
		x := require.New(t)
		s, c, out := adminDeployment(t, func(c *cmd.Config) { c.Vouch.Keys = keyring(t, "one") })
		conn, as := adminPort(t, s, c, out)
		tn, err := app.NewTenantServiceClient(conn).Add(as, app.TenantAddRequest_builder{Alias: "contoso"}.Build())
		x.NoError(err)
		at := app.TenantRef_builder{Id: tn.GetId()}.Build()
		connections := app.NewConnectionServiceClient(conn)
		_, err = connections.Add(as, app.ConnectionAddRequest_builder{
			Tenant: at, Name: "okta", Issuer: okta, ClientId: "abc", Secret: []byte(keptSecret),
		}.Build())
		x.NoError(err, "an operator could not give a connection a secret")

		_, err = connections.Reveal(as, app.ConnectionRevealRequest_builder{
			Ref:    app.ConnectionRef_builder{At: app.ConnectionRefByAt_builder{Tenant: at, Name: z.Ptr("okta")}.Build()}.Build(),
			Issuer: okta,
		}.Build())
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
	})

	t.Run("one that keeps none is said so", func(t *testing.T) {
		_, err := b.reveal(b.front, "public", okta)
		require.Equal(t, codes.FailedPrecondition, status.Code(err), "%v", err)
		require.Contains(t, status.Convert(err).Message(), "keeps no client secret")
	})

	// A connection moved while a sign-in was under way: the secret sent with
	// the move is the new issuer's, and is not sent to the old one.
	t.Run("and one moved under a sign-in is not sent to the issuer it left", func(t *testing.T) {
		x := require.New(t)
		x.NoError(b.update(t, b.admin, "okta", func(r *app.ConnectionUpdateRequest_builder) {
			r.Issuer = z.Ptr(elsewher)
			r.Secret = []byte("the-new-issuers-secret")
		}))
		_, err := b.reveal(b.front, "okta", okta)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "issuer")

		got, err := b.reveal(b.front, "okta", elsewher)
		x.NoError(err)
		x.Equal("the-new-issuers-secret", got)
	})

	t.Run("and the issuer is asked", func(t *testing.T) {
		_, err := b.reveal(b.front, "okta", "")
		require.Equal(t, codes.InvalidArgument, status.Code(err), "%v", err)
	})
}

// TestAKeptSecretOutlivesARotationAndNotItsKey: a keyring that rolls forward
// still opens what the older key sealed, and seals what is sent next under the
// new one; a deployment whose key is gone opens nothing it sealed, and says
// the secret is sent again.
func TestAKeptSecretOutlivesARotationAndNotItsKey(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	first := keyring(t, "one")
	b := keptBedFor(t, func(c *cmd.Config) { c.Vouch.Keys = first })
	_, err := b.add(b.admin, "okta", okta, func(r *app.ConnectionAddRequest_builder) { r.Secret = []byte(keptSecret) })
	x.NoError(err)

	again := func(t *testing.T, keys []string) *keptBed {
		t.Helper()
		c := b.Config
		c.Vouch.Keys = keys
		s, err := cmd.Build(ctx, c)
		require.NoError(t, err)
		t.Cleanup(func() { s.Close() })
		k := *b
		kb := *b.keyedBuilt
		kb.Server, kb.Conn = s, served(t, s)
		k.keyedBuilt = &kb
		k.connections = app.NewConnectionServiceClient(kb.Conn)

		return &k
	}

	t.Run("rotated, it opens with the key that sealed it", func(t *testing.T) {
		x := require.New(t)
		r := again(t, append(keyring(t, "two"), first...))
		got, err := r.reveal(r.front, "okta", okta)
		x.NoError(err)
		x.Equal(keptSecret, got)

		x.NoError(r.update(t, r.admin, "okta", func(u *app.ConnectionUpdateRequest_builder) { u.Secret = []byte("a-second-secret") }))
		sealedUnder(t, "two", r.read(t, "okta").GetSecret(), "a-second-secret")
		got, err = r.reveal(r.front, "okta", okta)
		x.NoError(err)
		x.Equal("a-second-secret", got)
	})

	t.Run("and with its key gone it is sent again", func(t *testing.T) {
		x := require.New(t)
		r := again(t, keyring(t, "three"))
		_, err := r.reveal(r.front, "okta", okta)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "vouch.keys")
		x.Contains(status.Convert(err).Message(), "sent again")

		x.NoError(r.update(t, r.admin, "okta", func(u *app.ConnectionUpdateRequest_builder) { u.Secret = []byte("sent-again") }))
		got, err := r.reveal(r.front, "okta", okta)
		x.NoError(err)
		x.Equal("sent-again", got)
	})
}

// TestAKeptSecretIsInNoAnswerButReveal: the secret, and the bytes it is
// sealed as, are in no answer of `Get` or `List`, nor the answer to the write
// that gave it; in no line of the trail, of the write and of the read; in no
// row of the access record; on no stream; and in nothing the server logs of a
// refusal. And `Reveal` leaves no row of either record.
func TestAKeptSecretIsInNoAnswerButReveal(t *testing.T) {
	x := require.New(t)
	b := keptBedFor(t, keepingRows)
	ctx := t.Context()

	stream, err := app.NewSyncServiceClient(b.Conn).Watch(b.deployment, app.SyncWatchRequest_builder{}.Build())
	x.NoError(err)

	// The port again, logging where this test reads, and refused on it: a
	// secret of no form, one beside a reference, and a reveal of one that
	// keeps none.
	said := otxtest.New(t)
	g, err := b.Grpc(said.Into(ctx), cmd.Config{})
	x.NoError(err)
	logged := app.NewConnectionServiceClient(pdtest.Serve(t, g))
	_, err = logged.Add(b.admin, app.ConnectionAddRequest_builder{
		Tenant: b.contoso, Name: "pasted", Issuer: okta, ClientId: "abc", Secret: []byte(keptSecret + "\n"),
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	_, err = logged.Add(b.admin, app.ConnectionAddRequest_builder{
		Tenant: b.contoso, Name: "both", Issuer: okta, ClientId: "abc", Secret: []byte(keptSecret), SecretRef: "env:X",
	}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)

	added, err := b.add(b.admin, "okta", okta, func(r *app.ConnectionAddRequest_builder) { r.Secret = []byte(keptSecret) })
	x.NoError(err)
	x.NoError(b.update(t, b.admin, "okta", func(r *app.ConnectionUpdateRequest_builder) {
		r.Secret = []byte(keptSecret)
		r.Scopes = []string{"email"}
	}))
	sealed := b.read(t, "okta").GetSecret()
	sealedUnder(t, "one", sealed, keptSecret)

	holds := func(t *testing.T, what string, b []byte) {
		t.Helper()
		require.False(t, bytes.Contains(b, []byte(keptSecret)), "%s holds the secret", what)
		require.False(t, bytes.Contains(b, sealed), "%s holds the sealed secret", what)
	}
	wire := func(t *testing.T, what string, m proto.Message) {
		t.Helper()
		out, err := proto.Marshal(m)
		require.NoError(t, err)
		holds(t, what, out)
	}

	wire(t, "the answer to Add", added)
	got, err := b.connections.Get(b.admin, app.ConnectionGetRequest_builder{
		Ref:    app.ConnectionRef_builder{Id: added.GetId()}.Build(),
		Select: app.ConnectionSelect_builder{All: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	wire(t, "Get", got)
	got, err = b.connections.Get(b.admin, app.ConnectionGetRequest_builder{
		Ref:    app.ConnectionRef_builder{Id: added.GetId()}.Build(),
		Select: app.ConnectionSelect_builder{Secret: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	wire(t, "Get selecting the column by name", got)
	vs, err := b.connections.List(b.admin, app.ConnectionListRequest_builder{}.Build())
	x.NoError(err)
	x.NotEmpty(vs.GetItems())
	wire(t, "List", vs)

	trail, access := trailRows(t, b), accessRows(t, b)
	revealed, err := b.reveal(b.front, "okta", okta)
	x.NoError(err)
	x.Equal(keptSecret, revealed)
	x.Equal(trail, trailRows(t, b), "Reveal wrote a line of the trail")
	x.Equal(access, accessRows(t, b), "Reveal wrote a row of the access record")

	audits, err := b.Ent.Audit.Query().All(ctx)
	x.NoError(err)
	x.NotEmpty(audits)
	for _, v := range audits {
		holds(t, "the trail's patch of "+v.Action, v.Patch)
		holds(t, "the trail's row of "+v.Action, v.Value)
	}
	rows, err := b.Ent.Access.Query().All(ctx)
	x.NoError(err)
	for _, v := range rows {
		holds(t, "the access record", fmt.Appendf(nil, "%+v", *v))
	}

	_, err = logged.Reveal(b.admin, app.ConnectionRevealRequest_builder{
		Ref:    app.ConnectionRef_builder{Id: added.GetId()}.Build(),
		Issuer: okta,
	}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
	_, err = logged.Reveal(b.front, app.ConnectionRevealRequest_builder{
		Ref:    app.ConnectionRef_builder{Id: added.GetId()}.Build(),
		Issuer: okta,
	}.Build())
	x.NoError(err)
	lines := said.Records()
	x.NotEmpty(lines, "the port logged nothing, so the log proves nothing")
	for _, r := range lines {
		line := r.Body().String()
		r.WalkAttributes(func(kv attribute.KeyValue) bool {
			line += " " + string(kv.Key) + "=" + kv.Value.Emit()
			return true
		})
		holds(t, "a line of the log", []byte(line))
	}

	// Something the stream does carry, so that what came before it is known
	// to have been sent, and then everything it sent.
	_, err = app.NewHolderServiceClient(b.Conn).Disable(b.admin, app.HolderDisableRequest_builder{
		Ref: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	for {
		ev, err := stream.Recv()
		x.NoError(err)
		wire(t, "the stream", ev)
		if bytes.Equal(ev.GetHolder(), b.Who.Bytes()) {
			break
		}
	}
}

// trailRows and accessRows count the two records.
func trailRows(t *testing.T, b *keptBed) int {
	t.Helper()
	n, err := b.Ent.Audit.Query().Count(t.Context())
	require.NoError(t, err)

	return n
}

func accessRows(t *testing.T, b *keptBed) int {
	t.Helper()
	n, err := b.Ent.Access.Query().Count(t.Context())
	require.NoError(t, err)

	return n
}
