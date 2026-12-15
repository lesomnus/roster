package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/z"

	"github.com/lesomnus/payday/config"

	"github.com/lesomnus/roster/cmd"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
)

// A tenant made from a template the deployment declares (#706), as a process
// makes one: with the front doors nominated in it and its apps installed from
// their documents, which `cmd`'s own tests cannot, since the slot that does
// both is `cli`'s ([completes]).

// loftDocument is an app's document as the app ships it.
const loftDocument = `kind: App
name: loft
releases:
  - allow: [/roster.HolderService/Get, /roster.MeService/Get]
    serves: [/loft.*/*]
    roles:
      loft-user: [/loft.BoardService/*]
`

// templated is the configuration of a deployment that declares `loft`,
// installing the app `loft` from `document`, in a directory of the test's.
func templated(t *testing.T, document string) func(*cmd.Config) {
	t.Helper()

	file := filepath.Join(t.TempDir(), "loft.yaml")
	require.NoError(t, os.WriteFile(file, []byte(document), 0o600))

	return func(c *cmd.Config) {
		c.Apps = []string{file}
		c.Tenant.Templates = map[string]cmd.TenantTemplate{"loft": {
			Hosts: []string{"{alias}.loft.example"},
			Connections: []cmd.ConnectionKeys{{
				Name: "google", Issuer: "https://accounts.google.com", ClientId: "loft-client", SecretRef: "env:GOOGLE_CLIENT_SECRET",
			}},
			Config: &cmd.Settings{Password: z.Ptr(false), Enrol: z.Ptr("invited")},
			Apps:   []string{"loft"},
		}}
	}
}

// erinOf is somebody of `tenant` with an account at Google, through a
// connection of their tenant at the client a template's is, and an address
// they proved.
func erinOf(t *testing.T, s *cmd.Server, tenant []byte) []byte {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	at := rstr.TenantRef_builder{Id: tenant}.Build()

	_, err := s.Ungated.Connection().Add(ctx, rstr.ConnectionAddRequest_builder{
		Tenant: at, Name: "work", Issuer: "https://accounts.google.com", ClientId: "loft-client",
	}.Build())
	x.NoError(err)
	v, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "erin", Name: "Erin"}.Build())
	x.NoError(err)
	_, err = s.Ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: v.GetId()}.Build(), Provider: "work", Subject: "g-erin",
	}.Build())
	x.NoError(err)
	e, err := s.Ungated.Email().Add(ctx, rstr.EmailAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: v.GetId()}.Build(), Address: "erin@contoso.example",
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Email().Patch(ctx, rstr.EmailPatchRequest_builder{
		Ref: rstr.EmailRef_builder{Id: e.GetId()}.Build(), DateVerified: timestamppb.Now(), DateUpdated: e.GetDateUpdated(),
	}.Build())
	x.NoError(err)

	return v.GetId()
}

// keyOf mints a deployment key on the control-plane holder `alias`, allowed
// `methods` as itself, made where there is none.
func keyOf(t *testing.T, s *cmd.Server, alias string, methods ...string) string {
	t.Helper()
	ctx := t.Context()

	who, err := cmd.HolderNamed(ctx, s.Control, alias)
	require.NoError(t, err)
	token, err := mintNamed(ctx, s.Control.Ungated, who.Bytes(), alias, methods, keys.PrefixDeployment)
	require.NoError(t, err)

	return token
}

// signsInAs is who the Login App's key `door` is told an account at
// `provider` with `subject` is, in the tenant called `tenant`: what it asks
// once the provider has said who came back from it.
func signsInAs(t *testing.T, conn *grpc.ClientConn, door, tenant string, provider, subject string) ([]byte, error) {
	t.Helper()

	ctx := metadata.AppendToOutgoingContext(bearing(t.Context(), door), front.HeaderAt, front.AtTenant(tenant))
	me, err := rstr.NewMeServiceClient(conn).Get(ctx, rstr.MeGetRequest_builder{}.Build())
	if err != nil {
		return nil, err
	}
	v, err := rstr.NewVouchServiceClient(conn).Accept(ctx, rstr.VouchAcceptRequest_builder{
		Claim: rstr.VouchClaim_builder{
			Tenant: me.GetTenant(), Provider: provider, Subject: subject,
		}.Build(),
		Methods: []string{rstr.MeService_Get_FullMethodName},
	}.Build())
	if err != nil {
		return nil, err
	}

	return v.GetVerified().GetHolder(), nil
}

// adminOf is `@<tenant>/admin`'s identifier.
func adminOf(t *testing.T, s *cmd.Server, tenant string) []byte {
	t.Helper()

	v, err := s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Tenant: rstr.TenantRef_builder{Alias: z.Ptr(tenant)}.Build(), Alias: z.Ptr(core.Administers),
		}.Build()}.Build(),
	}.Build())
	require.NoError(t, err)

	return v.GetId()
}

// TestAKeyAsItselfMakesATenantFromATemplateThatIsSignedInToAtOnce: a portal's
// deployment key, listing `Provision` and nothing else, makes `newco` from the
// template whole, over the wire at the data plane: the Login App's key is
// answered for at the name at once, the app's key is answered as the app's
// holder there, and the owner signs in through the template's connection with
// the account they had, and is `@newco/admin`.
func TestAKeyAsItselfMakesATenantFromATemplateThatIsSignedInToAtOnce(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := frontedDeployment(t, templated(t, loftDocument))

	door, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)
	portal := keyOf(t, s, "portal", rstr.TenantService_Provision_FullMethodName)
	owner := erinOf(t, s, tenantCalled(t, s, "contoso"))
	conn := served(t, s)

	v, err := rstr.NewTenantServiceClient(conn).Provision(bearing(ctx, portal), rstr.TenantProvisionRequest_builder{
		Template: "loft", Alias: "newco", Owner: owner,
	}.Build())
	x.NoError(err)
	x.Equal("newco", v.GetTenant().GetAlias())

	who, err := answeredAs(t, conn, door, "newco")
	x.NoError(err, "the Login App was refused at the tenant it was made for")
	x.Equal("@newco/"+core.LoginRole, who)

	loft := keyOf(t, s, "loft")
	me, err := rstr.NewMeServiceClient(conn).Get(
		metadata.AppendToOutgoingContext(bearing(ctx, loft), front.HeaderAt, front.AtTenant("newco")), rstr.MeGetRequest_builder{}.Build())
	x.NoError(err, "the app's key was refused at the tenant it was installed in")
	x.Equal("loft", me.GetAlias())
	x.Equal(v.GetTenant().GetId(), me.GetTenant())

	signedIn, err := signsInAs(t, conn, door, "newco", "google", "g-erin")
	x.NoError(err)
	x.Equal(adminOf(t, s, "newco"), signedIn, "the owner's account at Google did not sign them in as the tenant's administrator")
}

// TestAProvisionWhoseAppIsRefusedLeavesNothing: an app whose document names
// a method of roster's that roster does not serve is refused at its install,
// and the provision with it: nothing of the tenant is at the data plane.
func TestAProvisionWhoseAppIsRefusedLeavesNothing(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	s := frontedDeployment(t, templated(t, strings.Replace(loftDocument,
		"/roster.MeService/Get]", "/roster.MeService/Nothing]", 1)))

	_, err := s.Ungated.Tenant().Provision(ctx, rstr.TenantProvisionRequest_builder{
		Template: "loft", Alias: "newco",
	}.Build())
	x.Error(err)

	_, err = s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: z.Ptr("newco")}.Build(),
	}.Build())
	x.Equal(codes.NotFound, status.Code(err), "a refused provision left its tenant: %v", err)
	hs, err := s.Ungated.Host().List(ctx, rstr.HostListRequest_builder{}.Build())
	x.NoError(err)
	x.Empty(hs.GetItems(), "a refused provision left its name")
}

// TestATenantIsProvisionedAtTheBox: `roster tenant provision`, a command at
// the box, makes the tenant as a key does over the wire, reading the app's
// document when it is asked and not before.
func TestATenantIsProvisionedAtTheBox(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	c, _ := initialised(t)
	templated(t, loftDocument)(&c)

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	owner := erinOf(t, s, tenantCalled(t, s, "contoso"))
	// `owner` as any `bytes` field is written in a request: base64.
	req, err := json.Marshal(map[string]any{"template": "loft", "alias": "newco", "owner": owner})
	x.NoError(err)
	root := Cmd(&c)
	out := &bytes.Buffer{}
	root.Writer = out
	x.NoError(root.Run(ctx, []string{"tenant", "provision", string(req)}), "%s", out)

	is, err := s.Ungated.Identity().List(ctx, rstr.IdentityListRequest_builder{
		Filters: []*rstr.IdentityFilter{rstr.IdentityFilter_builder{
			Holder: rstr.HolderRef_builder{Id: adminOf(t, s, "newco")}.Build(),
		}.Build()},
	}.Build())
	x.NoError(err)
	x.Len(is.GetItems(), 1)

	_, err = s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Tenant: rstr.TenantRef_builder{Alias: z.Ptr("newco")}.Build(), Alias: z.Ptr("loft"),
		}.Build()}.Build(),
	}.Build())
	x.NoError(err, "the template's app was not installed at the box")
}

// TestAServeWhoseAppsCannotBeReadDoesNotStart: `apps:` a document that does
// not read, two documents of one name, and a template that installs an app
// none of them declares, each refused naming the key ([declaredApps]).
func TestAServeWhoseAppsCannotBeReadDoesNotStart(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}
	loft := write("loft.yaml", loftDocument)
	again := write("again.yaml", loftDocument)
	broken := write("broken.yaml", "kind: App\nname: loft\nreleases: [{allow: [nothing]}]\n")

	for _, v := range []struct {
		name string
		apps []string
		says string
	}{
		{"a document that does not read", []string{broken}, "apps[0]: " + broken},
		{"a file that is not there", []string{filepath.Join(dir, "none.yaml")}, "apps[0]: "},
		{"two of one name", []string{loft, again}, "apps[1]: " + again + " declares loft, as apps[0] does"},
		{"a template's app none declares", nil, "tenant.templates.loft.apps[0]: no document of apps declares loft"},
	} {
		t.Run(v.name, func(t *testing.T) {
			c := cmd.Config{}
			templated(t, loftDocument)(&c)
			c.Apps = v.apps
			_, err := declaredApps(c)
			require.Error(t, err)
			require.Contains(t, err.Error(), v.says)
		})
	}
}

// madeRows is what a tenant holds, in a form two tenants are compared by:
// each row by what it is called and says, and nothing of identifiers or time.
func madeRows(t *testing.T, s *cmd.Server, tenant string) []string {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	tn, err := s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
		Ref:    rstr.TenantRef_builder{Alias: z.Ptr(tenant)}.Build(),
		Select: rstr.TenantSelect_builder{All: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	at := rstr.TenantRef_builder{Id: tn.GetId()}.Build()

	out := []string{"tenant config " + tn.GetConfig().String()}
	aliasOf := map[string]string{}
	hs, err := s.Ungated.Holder().List(ctx, rstr.HolderListRequest_builder{
		Filters: []*rstr.HolderFilter{rstr.HolderFilter_builder{Tenant: at}.Build()},
	}.Build())
	x.NoError(err)
	for _, v := range hs.GetItems() {
		aliasOf[string(v.GetId())] = v.GetAlias()
		labels := v.GetLabels()
		out = append(out, "holder "+v.GetAlias()+" "+v.GetName()+" "+rowLabelsSaid(labels))
	}
	rs, err := s.Ungated.Role().List(ctx, rstr.RoleListRequest_builder{
		Filters: []*rstr.RoleFilter{rstr.RoleFilter_builder{Tenant: at}.Build()},
	}.Build())
	x.NoError(err)
	for _, v := range rs.GetItems() {
		aliasOf[string(v.GetId())] = v.GetAlias()
		ms := slices.Clone(v.GetMethods())
		slices.Sort(ms)
		out = append(out, "role "+v.GetAlias()+" "+strings.Join(ms, ",")+" "+rowLabelsSaid(v.GetLabels()))
	}
	bs, err := s.Ungated.Binding().List(ctx, rstr.BindingListRequest_builder{}.Build())
	x.NoError(err)
	for _, v := range bs.GetItems() {
		role, ok := aliasOf[string(v.GetRole().GetId())]
		if !ok {
			continue
		}
		out = append(out, "binding "+role+" to "+aliasOf[string(v.GetHolder().GetId())]+" for "+aliasOf[string(v.GetApp().GetId())])
	}
	ns, err := s.Ungated.Nomination().List(ctx, rstr.NominationListRequest_builder{
		Filters: []*rstr.NominationFilter{rstr.NominationFilter_builder{Tenant: at}.Build()},
	}.Build())
	x.NoError(err)
	for _, v := range ns.GetItems() {
		out = append(out, "nomination "+v.GetName()+" as "+aliasOf[string(v.GetActsAs().GetId())])
	}
	cs, err := s.Ungated.Connection().List(ctx, rstr.ConnectionListRequest_builder{
		Filters: []*rstr.ConnectionFilter{rstr.ConnectionFilter_builder{Tenant: at}.Build()},
	}.Build())
	x.NoError(err)
	for _, v := range cs.GetItems() {
		out = append(out, "connection "+v.GetName()+" "+v.GetIssuer()+" "+v.GetClientId()+" "+v.GetSecretRef())
	}
	ns2, err := s.Ungated.Host().List(ctx, rstr.HostListRequest_builder{
		Filters: []*rstr.HostFilter{rstr.HostFilter_builder{Tenant: at}.Build()},
	}.Build())
	x.NoError(err)
	for _, v := range ns2.GetItems() {
		out = append(out, "host "+strings.Replace(v.GetName(), tenant, "{alias}", 1))
	}
	admin := rstr.HolderRef_builder{Id: adminOf(t, s, tenant)}.Build()
	es, err := s.Ungated.Email().List(ctx, rstr.EmailListRequest_builder{
		Filters: []*rstr.EmailFilter{rstr.EmailFilter_builder{Holder: admin}.Build()},
	}.Build())
	x.NoError(err)
	for _, v := range es.GetItems() {
		out = append(out, "email "+v.GetAddress()+" proved "+boolSaid(v.GetDateVerified() != nil))
	}
	is, err := s.Ungated.Identity().List(ctx, rstr.IdentityListRequest_builder{
		Filters: []*rstr.IdentityFilter{rstr.IdentityFilter_builder{Holder: admin}.Build()},
	}.Build())
	x.NoError(err)
	for _, v := range is.GetItems() {
		out = append(out, "identity "+v.GetProvider()+" "+v.GetSubject())
	}

	slices.Sort(out)

	return out
}

func rowLabelsSaid(v map[string]string) string {
	ks := make([]string, 0, len(v))
	for k, w := range v {
		ks = append(ks, k+"="+w)
	}
	slices.Sort(ks)

	return strings.Join(ks, ",")
}

func boolSaid(v bool) string {
	if v {
		return "yes"
	}

	return "no"
}

// TestAProvisionLeavesTheRowsTheCommandsLeaveOneAfterAnother: what one
// `Provision` writes in one transaction -- where some of the rules its rows
// meet read the database past that transaction -- is row for row what the
// commands write one after another, each committed before the next, on a
// tenant `Add` made: `tenant add`, `connection add`, `host add`,
// `app install --file` with `--administer admin`, and the owner's name,
// address and account written onto `admin`. On SQLite, and on PostgreSQL
// where the suite is run there.
func TestAProvisionLeavesTheRowsTheCommandsLeaveOneAfterAnother(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	with := templated(t, loftDocument)
	s := frontedDeployment(t, with)
	var c cmd.Config
	with(&c)
	_, _, err := provisionKey(ctx, s, LoginResolving, "")
	x.NoError(err)
	owner := erinOf(t, s, tenantCalled(t, s, "contoso"))

	_, err = s.Ungated.Tenant().Provision(ctx, rstr.TenantProvisionRequest_builder{
		Template: "loft", Alias: "provisioned", Owner: owner,
	}.Build())
	x.NoError(err)

	// The same, one command after another.
	tm := c.Tenant.Templates["loft"]
	tn, err := s.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{
		Alias:  "commanded",
		Config: rstr.TenantConfig_builder{Password: z.Ptr(false), Enrol: rstr.TenantEnrol_TENANT_ENROL_INVITED}.Build(),
	}.Build())
	x.NoError(err)
	at := rstr.TenantRef_builder{Id: tn.GetId()}.Build()
	k := tm.Connections[0]
	_, err = s.Ungated.Connection().Add(ctx, rstr.ConnectionAddRequest_builder{
		Tenant: at, Name: k.Name, Issuer: k.Issuer, ClientId: k.ClientId, SecretRef: k.SecretRef,
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Host().Add(ctx, rstr.HostAddRequest_builder{Tenant: at, Name: "commanded.loft.example"}.Build())
	x.NoError(err)
	doc, err := ReadAppDocument(c.Apps[0])
	x.NoError(err)
	_, err = InstallApp(ctx, s, AppInstall{Tenant: "commanded", Document: doc, Administer: []string{core.Administers}})
	x.NoError(err)
	admin := rstr.HolderRef_builder{Id: adminOf(t, s, "commanded")}.Build()
	h, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref: admin, Select: rstr.HolderSelect_builder{DateUpdated: z.Ptr(true)}.Build(),
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Holder().Patch(ctx, rstr.HolderPatchRequest_builder{Ref: admin, Name: z.Ptr("Erin"), DateUpdated: h.GetDateUpdated()}.Build())
	x.NoError(err)
	e, err := s.Ungated.Email().Add(ctx, rstr.EmailAddRequest_builder{Holder: admin, Address: "erin@contoso.example"}.Build())
	x.NoError(err)
	_, err = s.Ungated.Email().Patch(ctx, rstr.EmailPatchRequest_builder{
		Ref: rstr.EmailRef_builder{Id: e.GetId()}.Build(), DateVerified: timestamppb.Now(), DateUpdated: e.GetDateUpdated(),
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{Holder: admin, Provider: "google", Subject: "g-erin"}.Build())
	x.NoError(err)

	x.Equal(madeRows(t, s, "commanded"), madeRows(t, s, "provisioned"))
}

// TestAnOperatorAtTheAdminPortProvisionsATenant: an operator signed in at
// `admin.addr` of a running `roster serve` makes a tenant from a template as
// a key does at `server.addr`, by the same function: the app installed, and
// the owner on `admin`.
func TestAnOperatorAtTheAdminPortProvisionsATenant(t *testing.T) {
	x := require.New(t)
	ctx, stop := context.WithCancel(t.Context())
	c, password := initialised(t)
	templated(t, loftDocument)(&c)

	s, err := cmd.Build(ctx, c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	owner := erinOf(t, s, tenantCalled(t, s, "contoso"))

	held := func() (net.Listener, string) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		x.NoError(err)
		t.Cleanup(func() { _ = l.Close() })

		return l, l.Addr().String()
	}
	grpcL, grpcAddr := held()
	adminL, adminAddr := held()
	c.Server.ServerConfig = config.ServerConfig{Addr: grpcAddr}
	c.Admin.ServerConfig = config.ServerConfig{Addr: adminAddr}

	done := make(chan error, 1)
	go func() { done <- NewCmdServe(&c).Run(cmd.Held(ctx, grpcL, adminL), nil) }()
	t.Cleanup(func() {
		stop()
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			t.Error("serve did not stop")
		}
	})

	admin, err := grpc.NewClient(adminAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	x.NoError(err)
	t.Cleanup(func() { admin.Close() })

	var h metadata.MD
	for i := 0; ; i++ {
		select {
		case err := <-done:
			x.FailNow("serve stopped before the admin port answered", "%v", err)
		default:
		}

		_, err = rstr.NewAuthServiceClient(admin).SignIn(t.Context(),
			rstr.AuthSignInRequest_builder{Alias: "admin", Secret: []byte(password)}.Build(), grpc.Header(&h))
		if err == nil {
			break
		}
		x.Less(i, 200, "the admin port never answered: %v", err)
		time.Sleep(50 * time.Millisecond)
	}
	var cookie *http.Cookie
	for _, v := range (&http.Response{Header: http.Header{"Set-Cookie": h.Get("set-cookie")}}).Cookies() {
		if v.Value != "" {
			cookie = v
		}
	}
	x.NotNil(cookie, "the operator init made was not signed in")
	as := metadata.NewOutgoingContext(t.Context(), metadata.Pairs("cookie", cookie.Name+"="+cookie.Value))

	_, err = rstr.NewTenantServiceClient(admin).Provision(as, rstr.TenantProvisionRequest_builder{
		Template: "loft", Alias: "newco", Owner: owner,
	}.Build())
	x.NoError(err)

	is, err := s.Ungated.Identity().List(t.Context(), rstr.IdentityListRequest_builder{
		Filters: []*rstr.IdentityFilter{rstr.IdentityFilter_builder{
			Holder: rstr.HolderRef_builder{Id: adminOf(t, s, "newco")}.Build(),
		}.Build()},
	}.Build())
	x.NoError(err)
	x.Len(is.GetItems(), 1)
	_, err = s.Ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Tenant: rstr.TenantRef_builder{Alias: z.Ptr("newco")}.Build(), Alias: z.Ptr("loft"),
		}.Build()}.Build(),
	}.Build())
	x.NoError(err, "the template's app was not installed at the admin port")
}

// TestATemplatesAppThatServesNothingIsInstalledWithNobodyAdministeringIt: a
// template installs each app with `admin` administering it where the app
// serves methods of its own, and one whose document serves nothing with
// nobody, since there is nothing of it to hand on -- where it refused every
// provision, on `administer`, a field the caller never sent. Each app's rows
// are those the command leaves: `--administer admin` for the first, nobody
// for the second. And `Install`, whose caller names somebody to administer
// such an app, is still refused on `administer`.
func TestATemplatesAppThatServesNothingIsInstalledWithNobodyAdministeringIt(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	reports := filepath.Join(t.TempDir(), "reports.yaml")
	x.NoError(os.WriteFile(reports, []byte(reportsFirst), 0o600))
	with := func(c *cmd.Config) {
		templated(t, loftDocument)(c)
		c.Apps = append(c.Apps, reports)
		tm := c.Tenant.Templates["loft"]
		tm.Apps = []string{"loft", "reports"}
		c.Tenant.Templates["loft"] = tm
	}
	s := frontedDeployment(t, with)
	var c cmd.Config
	with(&c)

	_, err := s.Ungated.Tenant().Provision(ctx, rstr.TenantProvisionRequest_builder{Template: "loft", Alias: "provisioned"}.Build())
	x.NoError(err, "a template's app that serves nothing refused the provision")

	// The same, one command after another.
	tm := c.Tenant.Templates["loft"]
	tn, err := s.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{
		Alias:  "commanded",
		Config: rstr.TenantConfig_builder{Password: z.Ptr(false), Enrol: rstr.TenantEnrol_TENANT_ENROL_INVITED}.Build(),
	}.Build())
	x.NoError(err)
	at := rstr.TenantRef_builder{Id: tn.GetId()}.Build()
	k := tm.Connections[0]
	_, err = s.Ungated.Connection().Add(ctx, rstr.ConnectionAddRequest_builder{
		Tenant: at, Name: k.Name, Issuer: k.Issuer, ClientId: k.ClientId, SecretRef: k.SecretRef,
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Host().Add(ctx, rstr.HostAddRequest_builder{Tenant: at, Name: "commanded.loft.example"}.Build())
	x.NoError(err)
	_, err = InstallApp(ctx, s, AppInstall{Tenant: "commanded", Document: documentOf(t, loftDocument), Administer: []string{core.Administers}})
	x.NoError(err)
	_, err = InstallApp(ctx, s, AppInstall{Tenant: "commanded", Document: documentOf(t, reportsFirst)})
	x.NoError(err)

	x.Equal(madeRows(t, s, "commanded"), madeRows(t, s, "provisioned"))
	x.Equal("1", holderIn(t, s, "provisioned", "reports").GetLabels()[rstr.LabelAppRelease])

	t.Run("and Install that names somebody to administer it is refused on administer", func(t *testing.T) {
		x := require.New(t)
		declaring(t, s, loftDocument, reportsFirst)
		tenantCalled(t, s, "contoso")
		_, err := s.Ungated.Tenant().Install(t.Context(), rstr.TenantInstallRequest_builder{
			Ref: rstr.TenantRef_builder{Alias: z.Ptr("contoso")}.Build(), App: "reports",
			Administer: [][]byte{adminOf(t, s, "contoso")},
		}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
		x.Contains(err.Error(), "administer: people hold the app's own methods, which reports's document's serves names; it names none")
	})
}
