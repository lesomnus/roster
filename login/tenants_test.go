package login_test

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/login"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// TestADoorToldItsTenantsAsksAboutNoOther: a Login App with `login.tenants:
// [contoso]`, its key holding nothing of its own and its nominee in contoso
// holding the role's list, signs contoso's people in, refuses a flow whose
// redirect is fabrikam's, carries contoso's sign-outs to Hydra and hears none
// of fabrikam's -- and no call it makes reaches roster naming no tenant, or
// naming fabrikam.
//
// # What it was
//
// Two calls went out as the key itself, of no tenant: which tenant claims a
// name (`FrontService/WhoseHost`, answered about **any** name), and the
// sign-out stream (`SyncService/Watch`, every tenant's holders, with the
// moment each was signed out, suspended or erased). So a door outside for a
// tenant of outsiders, installed in that tenant alone, learned which tenant
// claims every name and whose sessions end everywhere; there was no setting
// that kept it to its own (right: `login.tenants`, both asked as the nominee).
func TestADoorToldItsTenantsAsksAboutNoOther(t *testing.T) {
	x := require.New(t)
	d := serveFor(t, login.Skip, nil, []string{"contoso"})
	ctx := t.Context()

	go func() { _ = d.a.Watch(ctx) }()

	// contoso's flow signs somebody in.
	b := d.browser(t)
	d.hydra.raise("c1", "contoso-web")
	res, err := b.Get(d.app.URL + "/login?login_challenge=c1")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusOK, res.StatusCode)
	_, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code)
	subject, _ := d.hydra.told()
	x.Equal(d.who["contoso"].String(), subject)

	// fabrikam's is refused, as a name nobody claims is.
	b = d.browser(t)
	d.hydra.raise("f1", "fabrikam-web")
	res, err = b.Get(d.app.URL + "/login?login_challenge=f1")
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusBadGateway, res.StatusCode)

	// A sign-out in contoso reaches Hydra.
	erin := d.who["contoso"]
	x.Eventually(func() bool {
		_, err := rstr.NewHolderServiceClient(d.conn).Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{
			Ref: rstr.HolderRef_builder{Id: erin.Bytes()}.Build(),
		}.Build())
		x.NoError(err)

		return slices.Contains(d.hydra.forgot(), erin.String())
	}, 10*time.Second, 100*time.Millisecond, "a sign-out in contoso never reached hydra")

	// One in fabrikam does not arrive at all: fabrikam's, then contoso's
	// again, and once the second is carried the first would have been.
	other := d.who["fabrikam"]
	_, err = rstr.NewHolderServiceClient(d.conn).Invalidate(operating(t, d, "fabrikam"), rstr.HolderInvalidateRequest_builder{
		Ref: rstr.HolderRef_builder{Id: other.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	marker := addPerson(t, ctx, d, "marker")
	_, err = rstr.NewHolderServiceClient(d.conn).Invalidate(d.ops, rstr.HolderInvalidateRequest_builder{
		Ref: rstr.HolderRef_builder{Id: marker.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	x.Eventually(func() bool { return d.hydra.times(marker.String()) > 0 },
		10*time.Second, 20*time.Millisecond, "the stream stopped carrying anything")
	x.NotContains(append(d.hydra.forgot(), d.hydra.ungrants()...), other.String(), "a sign-out in fabrikam reached this door")

	// And every call it made named contoso.
	calls := d.doorCalls()
	x.NotEmpty(calls)
	seen := map[string]bool{}
	for _, c := range calls {
		seen[c.method] = true
		x.Contains([]string{"@contoso", "contoso.app.test"}, c.at, "%s went to roster naming %q", c.method, c.at)
	}
	x.True(seen[rstr.FrontService_WhoseHost_FullMethodName], "%v", calls)
	x.True(seen[rstr.SyncService_Watch_FullMethodName], "%v", calls)
}

// TestADoorToldNoTenantsAsksTwoThingsAsItsKey pins what a Login App does where
// `login.tenants` is empty, as every deployment's did before it: which tenant
// claims a name, and the sign-out stream, are asked as its key, naming no
// tenant -- and nothing else is.
func TestADoorToldNoTenantsAsksTwoThingsAsItsKey(t *testing.T) {
	x := require.New(t)
	d := serve(t)
	ctx := t.Context()

	go func() { _ = d.a.Watch(ctx) }()

	b := d.browser(t)
	d.hydra.raise("c1", "contoso-web")
	_, code := d.signIn(t, b, "c1", "erin", password)
	x.Equal(http.StatusOK, code)

	x.Eventually(func() bool {
		return slices.ContainsFunc(d.doorCalls(), func(c doorCall) bool { return c.method == rstr.SyncService_Watch_FullMethodName })
	}, 10*time.Second, 20*time.Millisecond, "the stream was never opened")

	none := map[string]bool{}
	for _, c := range d.doorCalls() {
		if c.at == "" {
			none[c.method] = true
		}
	}
	x.Equal(map[string]bool{
		rstr.FrontService_WhoseHost_FullMethodName: true,
		rstr.SyncService_Watch_FullMethodName:      true,
	}, none)
}

// operating is a caller who may do anything in `alias`, over the wire, for a
// test that writes there: written through `Ungated`, a write tells no stream.
func operating(t *testing.T, d *deployment, alias string) context.Context {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	tn, err := d.s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: proto.String(alias)}.Build(),
	}.Build())
	x.NoError(err)
	at := rstr.TenantRef_builder{Id: tn.GetId()}.Build()

	who, err := d.s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "operating"}.Build())
	x.NoError(err)
	role, err := d.s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: at, Alias: "operating", Methods: []string{"/roster.*/*"},
	}.Build())
	x.NoError(err)
	_, err = d.s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role:   rstr.RoleRef_builder{Id: role.GetId()}.Build(),
		Holder: rstr.HolderRef_builder{Id: who.GetId()}.Build(),
	}.Build())
	x.NoError(err)
	token, sum, err := keys.Mint(keys.PrefixTenant)
	x.NoError(err)
	_, err = d.s.Ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: who.GetId()}.Build(), Alias: "operating", Secret: sum,
		Methods: []string{"/roster.*/*"},
	}.Build())
	x.NoError(err)

	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}
