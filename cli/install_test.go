package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/z"

	"github.com/lesomnus/payday/admission"

	"github.com/lesomnus/roster/cmd"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
)

// An app the deployment declares, installed in a tenant over the wire (#706):
// `TenantService/Install`, as a process does it, from the app's document
// ([installDeclared]). `cmd/install_test.go` holds who may and what is refused
// before the install is asked.

// loftNext is `loftDocument` with a second release: one more method of
// roster's, and one more of its own for `loft-user`.
const loftNext = loftDocument + `  - allow: [/roster.HolderService/List]
    roles:
      loft-user: [/loft.CardService/Read]
`

// boardDocument is a second app that serves methods of its own.
const boardDocument = `kind: App
name: board
releases:
  - allow: [/roster.MeService/Get]
    serves: [/board.*/*]
`

// documentOf reads `body` as an app's document.
func documentOf(t *testing.T, body string) *AppDocument {
	t.Helper()

	file := filepath.Join(t.TempDir(), "app.yaml")
	require.NoError(t, os.WriteFile(file, []byte(body), 0o600))
	d, err := ReadAppDocument(file)
	require.NoError(t, err)

	return d
}

// declaring has `s` install from `docs`, as `roster serve` does from the
// documents `apps:` names, read once.
func declaring(t *testing.T, s *cmd.Server, docs ...string) {
	t.Helper()

	m := map[string]*AppDocument{}
	for _, v := range docs {
		d := documentOf(t, v)
		m[d.Name] = d
	}
	completesWith(s, cmd.Config{}, func() (map[string]*AppDocument, error) { return m, nil })
}

// installing is a deployment that declares `loft`, `contoso` in it with
// `erin`, and a key on the control-plane holder `portal` that lists `Install`
// alone, on a channel listener: the deployment, contoso's identifier, erin's,
// the key and the connection.
type installing struct {
	s       *cmd.Server
	contoso []byte
	erin    []byte
	key     string
	conn    *grpc.ClientConn
}

func installingFor(t *testing.T, with func(*cmd.Config), docs ...string) *installing {
	t.Helper()

	s := frontedDeployment(t, with)
	if len(docs) == 0 {
		docs = []string{loftDocument}
	}
	declaring(t, s, docs...)
	in := &installing{s: s, contoso: tenantCalled(t, s, "contoso")}
	in.erin = erinOf(t, s, in.contoso)
	in.key = keyOf(t, s, "portal", rstr.TenantService_Install_FullMethodName)
	in.conn = served(t, s)

	return in
}

// install is `Install` of `name` into `tenant` with the key, with `administer`
// administering it.
func (in *installing) install(t *testing.T, tenant, name string, administer ...[]byte) (*rstr.TenantInstallResponse, error) {
	t.Helper()

	return rstr.NewTenantServiceClient(in.conn).Install(bearing(t.Context(), in.key), rstr.TenantInstallRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: z.Ptr(tenant)}.Build(), App: name, Administer: administer,
	}.Build())
}

// atTheBox is the same as the deployment's own work in this process: what an
// operator and a command at the box are.
func (in *installing) atTheBox(t *testing.T, tenant, name string, administer ...[]byte) (*rstr.TenantInstallResponse, error) {
	t.Helper()

	return in.s.Ungated.Tenant().Install(t.Context(), rstr.TenantInstallRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: z.Ptr(tenant)}.Build(), App: name, Administer: administer,
	}.Build())
}

// roleIn is the role `alias` of `tenant`, or nil where there is none.
func roleIn(t *testing.T, s *cmd.Server, tenant, alias string) *rstr.Role {
	t.Helper()

	v, err := s.Ungated.Role().Get(t.Context(), rstr.RoleGetRequest_builder{
		Ref: rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{
			Tenant: rstr.TenantRef_builder{Alias: z.Ptr(tenant)}.Build(), Alias: z.Ptr(alias),
		}.Build()}.Build(),
		Select: rstr.RoleSelect_builder{Methods: z.Ptr(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return nil
	}
	require.NoError(t, err)

	return v
}

// holderIn is the holder `alias` of `tenant`, with its labels.
func holderIn(t *testing.T, s *cmd.Server, tenant, alias string) *rstr.Holder {
	t.Helper()

	v, err := s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Tenant: rstr.TenantRef_builder{Alias: z.Ptr(tenant)}.Build(), Alias: z.Ptr(alias),
		}.Build()}.Build(),
		Select: rstr.HolderSelect_builder{Labels: z.Ptr(true)}.Build(),
	}.Build())
	require.NoError(t, err)

	return v
}

// trailCount is how many rows the data plane's trail holds.
func trailCount(t *testing.T, s *cmd.Server) int {
	t.Helper()

	return len(trailOf(t, s))
}

func trailOf(t *testing.T, s *cmd.Server) []*rstr.Audit {
	t.Helper()

	out := []*rstr.Audit{}
	after := ""
	for {
		vs, err := s.Ungated.Audit().List(t.Context(), rstr.AuditListRequest_builder{Size: 100, After: after}.Build())
		require.NoError(t, err)
		out = append(out, vs.GetItems()...)
		if after = vs.GetNext(); after == "" {
			return out
		}
	}
}

// TestAKeyThatListsInstallPutsADeclaredAppIntoATenant: a deployment key as
// itself, whose list names `Install` and nothing else, puts the app the
// deployment declares into a tenant that is there, with the person it names
// administering it: the app's holder recorded at the newest release, its
// roles, erin holding the app's methods and roster's verbs for it, and the
// app's key answered as its holder there. The answer is the release and what
// was written, as the command says it.
func TestAKeyThatListsInstallPutsADeclaredAppIntoATenant(t *testing.T) {
	x := require.New(t)
	in := installingFor(t, nil)

	v, err := in.install(t, "contoso", "loft", in.erin)
	x.NoError(err)
	x.EqualValues(1, v.GetRelease())
	x.Contains(v.GetSaid(), "@contoso/loft has had release 1 of loft.")
	x.Contains(v.GetSaid(), "@contoso/erin administers @contoso/loft at roster through role app-administrator, for @contoso/loft.")

	h := holderIn(t, in.s, "contoso", "loft")
	x.Equal("loft", h.GetLabels()[rstr.LabelApp])
	x.Equal("1", h.GetLabels()[rstr.LabelAppRelease])
	x.ElementsMatch([]string{"/roster.HolderService/Get", "/roster.MeService/Get"}, roleIn(t, in.s, "contoso", AppRole("loft")).GetMethods())
	x.NotNil(roleIn(t, in.s, "contoso", "loft-user"))

	rows := madeRows(t, in.s, "contoso")
	x.Contains(rows, "binding loft-everything to erin for ")
	x.Contains(rows, "binding app-administrator to erin for loft")
	x.Contains(rows, "nomination loft as loft")

	loft := keyOf(t, in.s, "loft")
	me, err := rstr.NewMeServiceClient(in.conn).Get(
		metadata.AppendToOutgoingContext(bearing(t.Context(), loft), front.HeaderAt, front.AtTenant("contoso")), rstr.MeGetRequest_builder{}.Build())
	x.NoError(err, "the app's key was refused at the tenant it was installed in")
	x.Equal("loft", me.GetAlias())
}

// TestALaterReleaseIsBroughtUpOverTheWire: the deployment's document gains a
// release, and the same call brings the tenant up to it: `loft-app` widened by
// the method it added, `loft-user` by its own, and a method the tenant's
// administrator took out of `loft-user` stays out.
func TestALaterReleaseIsBroughtUpOverTheWire(t *testing.T) {
	x := require.New(t)
	in := installingFor(t, nil)
	ctx := t.Context()

	_, err := in.install(t, "contoso", "loft")
	x.NoError(err)
	_, err = in.s.Ungated.Role().Narrow(ctx, rstr.RoleNarrowRequest_builder{
		Ref:     rstr.RoleRef_builder{Id: roleIn(t, in.s, "contoso", "loft-user").GetId()}.Build(),
		Methods: []string{"/loft.BoardService/*"},
	}.Build())
	x.NoError(err)

	declaring(t, in.s, loftNext)
	v, err := in.install(t, "contoso", "loft")
	x.NoError(err)
	x.EqualValues(2, v.GetRelease())
	x.Contains(v.GetSaid(), "@contoso/loft has had release 2 of loft, and had had 1.")

	x.ElementsMatch([]string{"/roster.HolderService/Get", "/roster.MeService/Get", "/roster.HolderService/List"},
		roleIn(t, in.s, "contoso", AppRole("loft")).GetMethods())
	x.Equal([]string{"/loft.CardService/Read"}, roleIn(t, in.s, "contoso", "loft-user").GetMethods(),
		"a method the tenant took out of a role was put back")
	x.Equal("2", holderIn(t, in.s, "contoso", "loft").GetLabels()[rstr.LabelAppRelease])
}

// TestAnInstallAtTheNewestReleaseWritesNothing: asked again when the tenant
// records the newest release, `Install` writes no row -- nothing on the trail,
// nothing changed -- and answers the release. And with `app-administrator`
// there already, which another app's install made: the role is used as it
// is, and not added again, which a transaction does not survive.
func TestAnInstallAtTheNewestReleaseWritesNothing(t *testing.T) {
	x := require.New(t)
	in := installingFor(t, nil, loftDocument, boardDocument)

	_, err := in.install(t, "contoso", "board", in.erin)
	x.NoError(err)
	_, err = in.install(t, "contoso", "loft", in.erin)
	x.NoError(err, "a second app in a tenant with app-administrator was refused")

	rows, trail := madeRows(t, in.s, "contoso"), trailCount(t, in.s)
	v, err := in.install(t, "contoso", "loft", in.erin)
	x.NoError(err)
	x.EqualValues(1, v.GetRelease())
	x.Contains(v.GetSaid(), "@contoso/loft has had release 1 of loft, the newest: nothing is widened.")
	x.Equal(rows, madeRows(t, in.s, "contoso"))
	x.Equal(trail, trailCount(t, in.s), "a run with nothing to write wrote something")
}

// TestTheTrailNamesTheKeyOnEveryRowOfAnInstall: every row an install by a key
// writes names the key, and the action is `Install`.
func TestTheTrailNamesTheKeyOnEveryRowOfAnInstall(t *testing.T) {
	x := require.New(t)
	in := installingFor(t, nil)
	ctx := t.Context()

	who, err := cmd.ControlHolder(ctx, in.s.Control, "portal")
	x.NoError(err)
	ks, err := in.s.Control.Ungated.ApiKey().List(ctx, rstr.ApiKeyListRequest_builder{
		Filters: []*rstr.ApiKeyFilter{rstr.ApiKeyFilter_builder{Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build()}.Build()},
	}.Build())
	x.NoError(err)
	x.Len(ks.GetItems(), 1)
	key := ks.GetItems()[0].GetId()

	_, err = in.install(t, "contoso", "loft", in.erin)
	x.NoError(err)

	n := 0
	for _, v := range trailOf(t, in.s) {
		if v.GetAction() != rstr.TenantService_Install_FullMethodName {
			continue
		}
		n++
		x.Equal(key, v.GetActorId(), "a row of the install named somebody else")
	}
	// The holder, its label, three roles of the app's and app-administrator,
	// five bindings, the nomination, the record.
	x.GreaterOrEqual(n, 10)
}

// TestATenantThatEndedAnAppIsRefusedToAKeyAndMendedByAnOperator: of an app
// installed in a tenant, a nomination the tenant erased refuses a key, which
// writes nothing; a binding and a role of the app's that the tenant took out
// are left as they are by a key, and said; and the deployment's own run --
// an operator, the box -- puts each back, as the command does.
func TestATenantThatEndedAnAppIsRefusedToAKeyAndMendedByAnOperator(t *testing.T) {
	t.Run("a nomination that is gone", func(t *testing.T) {
		x := require.New(t)
		in := installingFor(t, nil)
		ctx := t.Context()
		_, err := in.install(t, "contoso", "loft", in.erin)
		x.NoError(err)

		ns, err := in.s.Ungated.Nomination().List(ctx, rstr.NominationListRequest_builder{
			Filters: []*rstr.NominationFilter{rstr.NominationFilter_builder{Tenant: rstr.TenantRef_builder{Id: in.contoso}.Build()}.Build()},
		}.Build())
		x.NoError(err)
		for _, v := range ns.GetItems() {
			if v.GetName() == "loft" {
				_, err := in.s.Ungated.Nomination().Erase(ctx, rstr.NominationRef_builder{Id: v.GetId()}.Build())
				x.NoError(err)
			}
		}
		rows := madeRows(t, in.s, "contoso")

		_, err = in.install(t, "contoso", "loft", in.erin)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "this tenant ended it")
		x.Contains(status.Convert(err).Message(), "An operator puts it back: roster app install --tenant contoso --file …")
		x.Equal(rows, madeRows(t, in.s, "contoso"), "a refused install wrote something")

		_, err = in.atTheBox(t, "contoso", "loft", in.erin)
		x.NoError(err)
		x.Contains(madeRows(t, in.s, "contoso"), "nomination loft as loft")
	})
	t.Run("a binding and a role that are gone", func(t *testing.T) {
		x := require.New(t)
		in := installingFor(t, nil)
		ctx := t.Context()
		_, err := in.install(t, "contoso", "loft", in.erin)
		x.NoError(err)
		installed := madeRows(t, in.s, "contoso")

		app := roleIn(t, in.s, "contoso", AppRole("loft"))
		bs, err := in.s.Ungated.Binding().List(ctx, rstr.BindingListRequest_builder{
			Filters: []*rstr.BindingFilter{rstr.BindingFilter_builder{Role: rstr.RoleRef_builder{Id: app.GetId()}.Build()}.Build()},
		}.Build())
		x.NoError(err)
		x.Len(bs.GetItems(), 1)
		_, err = in.s.Ungated.Binding().Erase(ctx, rstr.BindingRef_builder{Id: bs.GetItems()[0].GetId()}.Build())
		x.NoError(err)
		_, err = in.s.Ungated.Role().Erase(ctx, rstr.RoleRef_builder{Id: roleIn(t, in.s, "contoso", EveryRole("loft")).GetId()}.Build())
		x.NoError(err)
		taken := madeRows(t, in.s, "contoso")

		v, err := in.install(t, "contoso", "loft", in.erin)
		x.NoError(err)
		x.Contains(v.GetSaid(), "@contoso/loft holds role loft-app no more: the tenant took it out, and it is left so; an operator's install puts it back.")
		x.Contains(v.GetSaid(), "contoso has no role loft-everything, which @contoso/loft held: the tenant took it out, and it is left so; an operator's install puts it back.")
		x.Equal(taken, madeRows(t, in.s, "contoso"), "a key put back what the tenant took away")

		_, err = in.atTheBox(t, "contoso", "loft", in.erin)
		x.NoError(err)
		x.Equal(installed, madeRows(t, in.s, "contoso"), "the box did not put the app back as it was")
	})
	t.Run("an install begun and not finished", func(t *testing.T) {
		x := require.New(t)
		in := installingFor(t, nil)
		_, err := in.s.Ungated.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: in.contoso}.Build(), Alias: "loft",
			Labels: map[string]string{rstr.LabelApp: "loft", rstr.LabelAppRelease: "0"},
		}.Build())
		x.NoError(err)

		v, err := in.install(t, "contoso", "loft")
		x.NoError(err, "release 0 never reached its nomination, and a key's run is to finish it")
		x.EqualValues(1, v.GetRelease())
		x.Contains(madeRows(t, in.s, "contoso"), "nomination loft as loft")
	})
}

// TestAnInstallThatNeedsAnOperatorsJudgementIsRefused: a holder of the app's
// name that holds something of its own, which the command takes only with
// `--adopt`, and an app installed with no record of a release, which the
// command records as the newest unless `--from` says otherwise, are each
// refused over the wire, naming the command, and to every caller; nothing is
// written.
func TestAnInstallThatNeedsAnOperatorsJudgementIsRefused(t *testing.T) {
	t.Run("a holder of the app's name that holds something", func(t *testing.T) {
		x := require.New(t)
		in := installingFor(t, nil)
		ctx := t.Context()
		at := rstr.TenantRef_builder{Id: in.contoso}.Build()
		h, err := in.s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "loft"}.Build())
		x.NoError(err)
		r, err := in.s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: at, Alias: "readers", Methods: []string{"/roster.HolderService/Get"}}.Build())
		x.NoError(err)
		_, err = in.s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
			Role: rstr.RoleRef_builder{Id: r.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: h.GetId()}.Build(),
		}.Build())
		x.NoError(err)
		rows := madeRows(t, in.s, "contoso")

		for _, ask := range []func(*testing.T, string, string, ...[]byte) (*rstr.TenantInstallResponse, error){in.install, in.atTheBox} {
			_, err = ask(t, "contoso", "loft")
			x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
			x.Contains(status.Convert(err).Message(), "roster app install --tenant contoso --file … --adopt")
		}
		x.Equal(rows, madeRows(t, in.s, "contoso"))
	})
	t.Run("an app installed with no record of a release", func(t *testing.T) {
		x := require.New(t)
		in := installingFor(t, nil)
		_, err := InstallApp(t.Context(), in.s, AppInstall{Tenant: "contoso", Name: "loft", Allow: []string{"/roster.MeService/Get"}})
		x.NoError(err)
		rows := madeRows(t, in.s, "contoso")

		for _, ask := range []func(*testing.T, string, string, ...[]byte) (*rstr.TenantInstallResponse, error){in.install, in.atTheBox} {
			_, err = ask(t, "contoso", "loft")
			x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
			x.Contains(status.Convert(err).Message(), "records no release of loft")
			x.Contains(status.Convert(err).Message(), "roster app install --tenant contoso --file … --from n")
		}
		x.Equal(rows, madeRows(t, in.s, "contoso"))
	})
}

// TestTheCommandAndInstallLeaveTheSameRows: `roster app install --file` with
// `--administer erin` in one tenant and `Install` by a key with erin's
// identifier in another leave the same rows, row for row.
func TestTheCommandAndInstallLeaveTheSameRows(t *testing.T) {
	x := require.New(t)
	in := installingFor(t, nil)
	commanded := tenantCalled(t, in.s, "commanded")
	erinOf(t, in.s, commanded)

	_, err := InstallApp(t.Context(), in.s, AppInstall{Tenant: "commanded", Document: documentOf(t, loftDocument), Administer: []string{"erin"}})
	x.NoError(err)
	_, err = in.install(t, "contoso", "loft", in.erin)
	x.NoError(err)

	x.Equal(madeRows(t, in.s, "commanded"), madeRows(t, in.s, "contoso"))
}

// TestAProvisionInstallsTwoAppsThatServeMethods: a template whose two apps
// each serve methods of their own installs both, the second using the
// `app-administrator` the first made -- an `Add` of it again, refused as
// `AlreadyExists`, ended the transaction the provision is.
func TestAProvisionInstallsTwoAppsThatServeMethods(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	board := filepath.Join(t.TempDir(), "board.yaml")
	x.NoError(os.WriteFile(board, []byte(boardDocument), 0o600))
	s := frontedDeployment(t, func(c *cmd.Config) {
		templated(t, loftDocument)(c)
		c.Apps = append(c.Apps, board)
		tm := c.Tenant.Templates["loft"]
		tm.Apps = []string{"loft", "board"}
		c.Tenant.Templates["loft"] = tm
	})

	_, err := s.Ungated.Tenant().Provision(ctx, rstr.TenantProvisionRequest_builder{Template: "loft", Alias: "newco"}.Build())
	x.NoError(err)

	rows := madeRows(t, s, "newco")
	x.Contains(rows, "binding app-administrator to loft for loft")
	x.Contains(rows, "binding app-administrator to board for board")
	x.Equal(1, len(slices.DeleteFunc(slices.Clone(rows), func(v string) bool { return !strings.HasPrefix(v, "role app-administrator ") })))
}

// TestNoHookIsAskedAboutAnInstall: a policy the deployment is asked about
// every write of `TenantService` by is asked about none of an install's rows,
// which are the deployment's own work.
func TestNoHookIsAskedAboutAnInstall(t *testing.T) {
	x := require.New(t)
	asked := []string{}
	in := installingFor(t, func(c *cmd.Config) {
		c.Admission = cmd.Admission{
			Policy: admission.Func(func(_ context.Context, v admission.Call) error {
				asked = append(asked, v.Method)
				return nil
			}),
			Writes: []string{"/roster.TenantService/*"},
		}
	})

	_, err := in.install(t, "contoso", "loft", in.erin)
	x.NoError(err)
	x.Empty(asked)
}

// TestATenantIsBroughtUpAtTheBox: `roster tenant install` at the box installs
// as the verb does, reading the app's document when it is asked; and a tenant
// that needs `--from` is refused there too, naming the command that says it.
func TestATenantIsBroughtUpAtTheBox(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	c, _ := initialised(t)
	templated(t, loftDocument)(&c)

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	tenantCalled(t, s, "contoso")
	tenantCalled(t, s, "fabrikam")
	_, err = InstallApp(ctx, s, AppInstall{Tenant: "fabrikam", Name: "loft", Allow: []string{"/roster.MeService/Get"}})
	x.NoError(err)

	run := func(tenant string) (string, error) {
		req, err := json.Marshal(map[string]any{"app": "loft"})
		x.NoError(err)
		root := Cmd(&c)
		out := &bytes.Buffer{}
		root.Writer = out
		err = root.Run(ctx, []string{"tenant", "install", "@" + tenant, string(req)})
		return out.String(), err
	}

	out, err := run("contoso")
	x.NoError(err, "%s", out)
	x.Contains(out, "has had release 1 of loft")
	x.Equal("1", holderIn(t, s, "contoso", "loft").GetLabels()[rstr.LabelAppRelease])

	_, err = run("fabrikam")
	x.Error(err)
	x.Contains(err.Error(), "--from n")
}

// reportsFirst is an app whose first release calls roster and serves nothing,
// and reportsNext the same with a second release that first serves methods
// of its own and ships a role.
const (
	reportsFirst = `kind: App
name: reports
releases:
  - allow: [/roster.MeService/Get]
`
	reportsNext = reportsFirst + `  - serves: [/reports.*/*]
    roles:
      reports-user: [/reports.ReportService/*]
`
)

// TestAReleaseThatServesForTheFirstTimeIsBroughtUpByAKey: a tenant that has
// had only releases that serve nothing never had `NAME-everything`, nor
// `app-administrator` bound for the app, so a key that brings it up to the
// first release that serves makes them, as the command does -- with
// `app-administrator` there already, another app's -- and is not told the
// tenant took them out. The key's `Install` and the command, each walked
// through the same two releases in a tenant of its own, leave the same rows.
func TestAReleaseThatServesForTheFirstTimeIsBroughtUpByAKey(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	in := installingFor(t, nil, reportsFirst, boardDocument)
	commanded := tenantCalled(t, in.s, "commanded")
	erinOf(t, in.s, commanded)

	_, err := in.install(t, "contoso", "board")
	x.NoError(err)
	_, err = in.install(t, "contoso", "reports")
	x.NoError(err)
	_, err = InstallApp(ctx, in.s, AppInstall{Tenant: "commanded", Document: documentOf(t, boardDocument)})
	x.NoError(err)
	_, err = InstallApp(ctx, in.s, AppInstall{Tenant: "commanded", Document: documentOf(t, reportsFirst)})
	x.NoError(err)
	x.Nil(roleIn(t, in.s, "contoso", EveryRole("reports")))

	declaring(t, in.s, reportsNext, boardDocument)
	v, err := in.install(t, "contoso", "reports")
	x.NoError(err)
	x.EqualValues(2, v.GetRelease())
	for _, said := range v.GetSaid() {
		x.NotContains(said, "took it out", "a role that was never there was said taken out")
	}
	_, err = InstallApp(ctx, in.s, AppInstall{Tenant: "commanded", Document: documentOf(t, reportsNext)})
	x.NoError(err)

	rows := madeRows(t, in.s, "contoso")
	x.Contains(rows, "binding reports-everything to reports for ")
	x.Contains(rows, "binding app-administrator to reports for reports")
	x.Equal(madeRows(t, in.s, "commanded"), rows)
}
