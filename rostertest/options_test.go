package rostertest_test

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"fmt"
	"runtime"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/embedded"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
)

// loft is an app's document of two releases: what it calls at roster, the
// verb it calls as itself, what it serves and the roles it ships.
func loft() *embedded.Document {
	return &embedded.Document{Name: "loft", Releases: []embedded.Release{
		{
			Allow:  []string{rstr.HolderService_Get_FullMethodName, rstr.HolderService_Reaches_FullMethodName},
			Itself: []string{rstr.RoleService_List_FullMethodName},
			Serves: []string{"/loft.AssetService/*"},
			Roles:  map[string][]string{"loft-member": {"/loft.AssetService/Get"}},
		},
		{
			Allow:  []string{rstr.HolderService_Reaches_FullMethodName, rstr.SiteService_List_FullMethodName},
			Serves: []string{"/loft.AuditService/*"},
			Roles: map[string][]string{
				"loft-member":  {"/loft.AuditService/List"},
				"loft-auditor": {"/loft.AuditService/List"},
			},
		},
	}}
}

type caller = func(context.Context) (context.Context, error)

// TestAnAppIsInstalledFromItsDocumentOnBothRosters: with `Document`, the
// app's holder records the document's newest release, `NAME-app`,
// `NAME-everything` and the roles the document ships are there with their
// methods, and the app calls each method the document calls and is answered
// -- as itself, and on `External` with the tenant's own key for it too.
func TestAnAppIsInstalledFromItsDocumentOnBothRosters(t *testing.T) {
	d := loft()
	ex := rostertest.NewExternal(t, rostertest.Document(d))
	em := rostertest.NewEmbedded(t, rostertest.Document(d))

	for name, r := range map[string]struct {
		box     rstr.Server
		tenant  pdid.Id
		app     pdid.Id
		kim     pdid.Id
		conn    *grpc.ClientConn
		callers map[string]caller
	}{
		"of its own": {ex.Server.Ungated, ex.Acme, ex.App, ex.Kim, ex.Dial(t), map[string]caller{
			"the deployment key": ex.As, "the tenant's own key": rostertest.Bearer(ex.TenantKey),
		}},
		"in this process": {em.Roster.Own(), em.Dir, em.App, em.Kim, em.Dial(t), map[string]caller{
			"the app": em.As,
		}},
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			ctx := t.Context()

			h, err := r.box.Holder().Get(ctx, rstr.HolderGetRequest_builder{
				Ref:    rstr.HolderRef_builder{Id: r.app.Bytes()}.Build(),
				Select: rstr.HolderSelect_builder{Alias: proto.Bool(true), Labels: proto.Bool(true)}.Build(),
			}.Build())
			x.NoError(err)
			x.Equal("loft", h.GetAlias(), "the app is the document's")
			x.Equal(strconv.Itoa(d.Newest()), h.GetLabels()[rstr.LabelAppRelease], "the newest release recorded")

			for alias, want := range map[string][]string{
				cli.AppRole("loft"):   {rstr.HolderService_Get_FullMethodName, rstr.HolderService_Reaches_FullMethodName, rstr.SiteService_List_FullMethodName},
				cli.EveryRole("loft"): {"/loft.AssetService/*", "/loft.AuditService/*"},
				"loft-member":         {"/loft.AssetService/Get", "/loft.AuditService/List"},
				"loft-auditor":        {"/loft.AuditService/List"},
			} {
				v, err := r.box.Role().Get(ctx, rstr.RoleGetRequest_builder{
					Ref: rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{
						Alias: proto.String(alias), Tenant: rstr.TenantRef_builder{Id: r.tenant.Bytes()}.Build(),
					}.Build()}.Build(),
					Select: rstr.RoleSelect_builder{Methods: proto.Bool(true)}.Build(),
				}.Build())
				x.NoError(err, alias)
				x.ElementsMatch(want, v.GetMethods(), alias)
			}

			calls := map[string]proto.Message{
				rstr.HolderService_Get_FullMethodName: rstr.HolderGetRequest_builder{
					Ref: rstr.HolderRef_builder{Id: r.kim.Bytes()}.Build(), Select: rstr.HolderSelect_builder{}.Build(),
				}.Build(),
				rstr.HolderService_Reaches_FullMethodName: rstr.HolderReachesRequest_builder{Ref: rstr.HolderRef_builder{Id: r.kim.Bytes()}.Build()}.Build(),
				rstr.SiteService_List_FullMethodName:      rstr.SiteListRequest_builder{}.Build(),
				rstr.RoleService_List_FullMethodName:      rstr.RoleListRequest_builder{}.Build(),
			}
			x.ElementsMatch(d.Calls(), keysOf(calls), "a call for each method the document calls")
			for by, as := range r.callers {
				for _, m := range d.Calls() {
					ctx, err := as(ctx)
					x.NoError(err)
					x.NoError(r.conn.Invoke(ctx, m, calls[m], &emptypb.Empty{}), "%s, with %s", m, by)
				}
			}
		})
	}
}

// TestADocumentThatServesNothingNamesNobodyToAdminister: an app whose
// document serves nothing of its own is installed with nobody administering
// it, as such an install refuses `--administer`.
func TestADocumentThatServesNothingNamesNobodyToAdminister(t *testing.T) {
	d := &embedded.Document{Name: "reader", Releases: []embedded.Release{{Allow: []string{rstr.HolderService_Get_FullMethodName}}}}
	for name, box := range map[string]func() (rstr.Server, pdid.Id){
		"of its own": func() (rstr.Server, pdid.Id) {
			e := rostertest.NewExternal(t, rostertest.Document(d))
			return e.Server.Ungated, e.Acme
		},
		"in this process": func() (rstr.Server, pdid.Id) {
			e := rostertest.NewEmbedded(t, rostertest.Document(d))
			return e.Roster.Own(), e.Dir
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, tenant := box()
			_, err := s.Role().Get(t.Context(), rstr.RoleGetRequest_builder{
				Ref: rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{
					Alias: proto.String(cli.EveryRole("reader")), Tenant: rstr.TenantRef_builder{Id: tenant.Bytes()}.Build(),
				}.Build()}.Build(),
			}.Build())
			require.Equal(t, codes.NotFound, status.Code(err), "a role of what it serves, which is nothing")
		})
	}
}

// TestADocumentIsNotGivenBesideWhatItSays: the document says the app's name,
// what it calls and what it serves, so `Document` beside `App`, `Allow` or
// `Serves` fails the test, and says so; so does a nil document.
func TestADocumentIsNotGivenBesideWhatItSays(t *testing.T) {
	for name, tc := range map[string]struct {
		opts []rostertest.Option
		says string
	}{
		"App":    {[]rostertest.Option{rostertest.App("loft"), rostertest.Document(loft())}, "rostertest.Document beside rostertest.App: the document says the app's name, what it calls and what it serves"},
		"Allow":  {[]rostertest.Option{rostertest.Document(loft()), rostertest.Allow(rstr.HolderService_Get_FullMethodName)}, "rostertest.Document beside rostertest.Allow: the document says"},
		"Serves": {[]rostertest.Option{rostertest.Serves("/loft.*/*"), rostertest.Document(loft())}, "rostertest.Document beside rostertest.Serves: the document says"},
		"nil":    {[]rostertest.Option{rostertest.Document(nil)}, "rostertest.Document: no document"},
	} {
		t.Run(name, func(t *testing.T) {
			for roster, stand := range map[string]func(testing.TB){
				"of its own":      func(t testing.TB) { rostertest.NewExternal(t, tc.opts...) },
				"in this process": func(t testing.TB) { rostertest.NewEmbedded(t, tc.opts...) },
			} {
				require.Contains(t, failed(t, stand), tc.says, roster)
			}
		})
	}
}

// TestAKeyRingIsTheDeploymentsAndAnAuthenticatorAppIsKeptUnderIt: with
// `VouchKeys`, somebody of acme enrols an authenticator app and the app asks
// roster its code (`VouchService/Verify`, as a relying app asks it): roster
// kept the factor. Without it the same enrolment is refused as a roster with
// no key ring refuses it.
func TestAKeyRingIsTheDeploymentsAndAnAuthenticatorAppIsKeptUnderIt(t *testing.T) {
	key := make([]byte, 32)
	_, err := rand.Read(key)
	require.NoError(t, err)
	allow := rostertest.Allow(rstr.VouchService_Verify_FullMethodName)

	enrol := func(t *testing.T, e *rostertest.External) (pdid.Id, *rstr.CredentialEnrolResponse, error) {
		admin, err := e.Server.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
			Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
				Alias: proto.String("admin"), Tenant: rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build(),
			}.Build()}.Build(),
			Select: rstr.HolderSelect_builder{}.Build(),
		}.Build())
		require.NoError(t, err)
		who, err := pdid.From(admin.GetId())
		require.NoError(t, err)

		ctx, err := rostertest.Bearer(e.Admin)(t.Context())
		require.NoError(t, err)
		v, err := rstr.NewCredentialServiceClient(e.Dial(t)).Enrol(ctx, rstr.CredentialEnrolRequest_builder{
			Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build(), Kind: vouch.KindTotp, Name: "phone",
		}.Build())

		return who, v, err
	}

	t.Run("with one", func(t *testing.T) {
		x := require.New(t)
		e := rostertest.NewExternal(t, allow, rostertest.VouchKeys("one:"+base64.StdEncoding.EncodeToString(key)))
		who, v, err := enrol(t, e)
		x.NoError(err)

		seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(v.GetSeed())
		x.NoError(err)
		as, err := e.As(t.Context())
		x.NoError(err)
		said, err := rstr.NewVouchServiceClient(e.Dial(t)).Verify(as, rstr.VouchVerifyRequest_builder{
			Who:  rstr.VouchWho_builder{Id: who.Bytes()}.Build(),
			Kind: vouch.KindTotp, Name: "phone",
			Secret: []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
		}.Build())
		x.NoError(err)
		// A second factor proved on its own: the code was theirs, and nobody
		// is signed in by it.
		x.Equal([]string{vouch.KindTotp}, said.GetSatisfied(), "the code of the app roster kept")
		x.Equal(who.Bytes(), said.GetHolder())
		x.False(said.GetOk())
	})

	t.Run("without", func(t *testing.T) {
		x := require.New(t)
		_, _, err := enrol(t, rostertest.NewExternal(t, allow))
		x.Equal(codes.Unimplemented, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "this deployment holds no key to wrap a seed with")
	})
}

// TestAKeyRingIsNotGivenToTheRosterInTheTestsProcess: `VouchKeys` on
// `NewEmbedded` fails the test and says why: `embedded` takes the database and
// the stream, and no key ring.
func TestAKeyRingIsNotGivenToTheRosterInTheTestsProcess(t *testing.T) {
	said := failed(t, func(t testing.TB) {
		rostertest.NewEmbedded(t, rostertest.VouchKeys("one:"+base64.StdEncoding.EncodeToString(make([]byte, 32))))
	})
	require.Contains(t, said, "rostertest.VouchKeys on NewEmbedded: roster in the test's process is embedded, which takes the database and the stream and no key ring")
}

// failed runs `f` with a test that keeps its failure rather than failing, and
// answers what it said; "" where nothing failed.
func failed(t *testing.T, f func(testing.TB)) string {
	t.Helper()
	c := &caught{TB: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		f(c)
	}()
	<-done

	return c.said
}

// caught is a test whose failure is kept, and ends the goroutine it was
// called on as a failed test's does.
type caught struct {
	testing.TB
	said string
}

func (c *caught) Fatalf(format string, args ...any) {
	c.said = fmt.Sprintf(format, args...)
	runtime.Goexit()
}

func (c *caught) Fatal(args ...any) {
	c.said = fmt.Sprint(args...)
	runtime.Goexit()
}

func (c *caught) Errorf(format string, args ...any) { c.said = fmt.Sprintf(format, args...) }

func (c *caught) FailNow() { runtime.Goexit() }

func keysOf[V any](m map[string]V) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)

	return out
}
