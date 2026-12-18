package cmd_test

import (
	"context"
	"slices"

	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
)

// TestADoorForOneTenantIsInstalledAsTheManualSays: the commands
// `docs/login.md` gives for a Login App that serves the tenants it is told
// (`login.tenants`), run at the box as written there -- the role's list as
// `roster login methods --tenants` prints it, `roster app install … --tenant
// … --allow` with that list, and `roster control key add --narrowed` -- make a
// key that holds nothing as itself and a nominee in that one tenant who may
// ask whose a name is and hear its sign-outs, about that tenant alone.
//
// And the role such a door was installed with is widened by hand, with the
// command the manual gives, when a release's list holds more: installed here
// with the list of the release before `VouchService/Verify` and
// `VouchService/Enrol` were on it, it holds this release's list once widened.
//
// What a door like that asks as the nominee, `FrontService/WhoseHost` and
// `SyncService/Watch`, is what its key asked as itself before; that a role a
// tenant holds can name both, and that a stream opened as the nominee carries
// that tenant's sign-outs, is what this runs rather than reads.
func TestADoorForOneTenantIsInstalledAsTheManualSays(t *testing.T) {
	x := require.New(t)
	b := atTheBox(t)
	ctx := t.Context()

	listed, _, err := boxRun(t, &b.c, "", "login", "methods", "--tenants")
	x.NoError(err)
	methods := strings.Fields(listed)
	x.Contains(methods, app.FrontService_WhoseHost_FullMethodName)
	x.Contains(methods, app.SyncService_Watch_FullMethodName)

	x.Contains(methods, app.VouchService_Verify_FullMethodName)
	x.Contains(methods, app.VouchService_Enrol_FullMethodName)
	before := slices.DeleteFunc(slices.Clone(methods), func(m string) bool {
		return m == app.VouchService_Verify_FullMethodName || m == app.VouchService_Enrol_FullMethodName
	})

	_, said, err := boxRun(t, at(b.c, "admin"), "", "app", "install", "--tenant", "newco", "--allow", strings.Join(before, ","), "outside")
	x.NoError(err, said)
	_, said, err = boxRun(t, at(b.c, "admin"), "", "role", "widen", "@newco/outside-app", `{"methods":["/roster.VouchService/Verify","/roster.VouchService/Enrol"]}`)
	x.NoError(err, said)
	token, said, err := boxRun(t, at(b.c, "admin"), "", "control", "key", "add", "--narrowed", "outside")
	x.NoError(err, said)
	token = strings.TrimSpace(token)
	x.True(strings.HasPrefix(token, "rk_"), "no deployment key printed: %q, %s", token, said)

	// A tenant beside it with a name, and newco's own.
	s, err := cmd.Build(ctx, b.c)
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	other, err := s.Ungated.Tenant().Add(ctx, app.TenantAddRequest_builder{Alias: "beside"}.Build())
	x.NoError(err)
	for tenant, name := range map[string][]byte{"newco.example": b.newco.Bytes(), "beside.example": other.GetId()} {
		_, err := s.Ungated.Host().Add(ctx, app.HostAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: name}.Build(), Name: tenant,
		}.Build())
		x.NoError(err)
	}

	// What the install wrote: the role holds the list, and the key nothing.
	role, err := s.Ungated.Role().Get(ctx, app.RoleGetRequest_builder{
		Ref: app.RoleRef_builder{Slug: app.RoleRefBySlug_builder{
			Tenant: app.TenantRef_builder{Id: b.newco.Bytes()}.Build(), Alias: proto.String(cli.AppRole("outside")),
		}.Build()}.Build(),
		Select: app.RoleSelect_builder{Methods: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.ElementsMatch(cli.LoginTenantMethods(""), role.GetMethods())

	g, err := s.Grpc(ctx, cmd.Config{})
	x.NoError(err)
	conn := pdtest.Serve(t, g)
	as := func(at string) (c context.Context) {
		c = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
		if at != "" {
			c = metadata.AppendToOutgoingContext(c, front.HeaderAt, at)
		}

		return c
	}

	// Whose a name is: newco's answered as the nominee, the other's as
	// nobody's, and nothing at all as the key itself.
	fronts := app.NewFrontServiceClient(conn)
	v, err := fronts.WhoseHost(as("@newco"), app.FrontWhoseHostRequest_builder{Host: "newco.example"}.Build())
	x.NoError(err)
	x.Equal(b.newco.Bytes(), v.GetTenant())
	_, err = fronts.WhoseHost(as("@newco"), app.FrontWhoseHostRequest_builder{Host: "beside.example"}.Build())
	x.Equal(codes.NotFound, status.Code(err), "%v", err)
	_, err = fronts.WhoseHost(as(""), app.FrontWhoseHostRequest_builder{Host: "newco.example"}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err), "the key answered as itself: %v", err)
	_, err = fronts.WhoseHost(as("@beside"), app.FrontWhoseHostRequest_builder{Host: "beside.example"}.Build())
	x.Equal(codes.Unauthenticated, status.Code(err), "a tenant that nominated nobody answered: %v", err)

	// And the stream: opened as the nominee, it carries newco's sign-out.
	stream, err := app.NewSyncServiceClient(conn).Watch(as("@newco"), app.SyncWatchRequest_builder{}.Build())
	x.NoError(err)
	_, err = stream.Header()
	x.NoError(err)

	poker, _, err := boxRun(t, at(b.c, "admin"), "", "key", "add", "--tenant", "newco", "--holder", "admin", "--allow", "/roster.HolderService/Invalidate")
	x.NoError(err)
	poke := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+strings.TrimSpace(poker))
	_, err = app.NewHolderServiceClient(conn).Invalidate(poke, app.HolderInvalidateRequest_builder{
		Ref: app.HolderRef_builder{Id: b.admin.Bytes()}.Build(),
	}.Build())
	x.NoError(err)

	heard := make(chan *app.SyncEvent, 1)
	go func() {
		ev, err := stream.Recv()
		if err == nil {
			heard <- ev
		}
	}()
	select {
	case ev := <-heard:
		who, err := pdid.From(ev.GetHolder())
		x.NoError(err)
		x.Equal(b.admin, who)
		x.NotNil(ev.GetDateInvalidated(), "the event carries no sign-out to end a session by")
	case <-time.After(10 * time.Second):
		t.Fatal("a sign-out in newco did not reach a stream opened as its nominee")
	}
}

// TestALoginAppsTenantsAreAliasesNamedOnce: `login.tenants` is a list of
// tenants' aliases as they are written, each once. An empty entry, one with
// space around it or the `@` a `roster-at` value begins with, and one named
// twice are refused at start, naming the key; a list is otherwise what the
// app asks in, which no word of it should be guessed at.
func TestALoginAppsTenantsAreAliasesNamedOnce(t *testing.T) {
	x := require.New(t)

	x.NoError(cmd.LoginConfig{Tenants: []string{"guests", "partners"}}.Meant())
	for _, vs := range [][]string{{""}, {" guests"}, {"@guests"}, {"guests", "guests"}} {
		err := cmd.LoginConfig{Tenants: vs}.Meant()
		x.ErrorContains(err, "login.tenants", "%q", vs)
	}
}
