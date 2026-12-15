package cmd_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/protobuf-orm/ent/dialect"
	"github.com/protobuf-orm/protoc-gen-orm-ent/runtime/enttx"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/spin"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/prove"
)

// namesIn is a tenant's administrator over the wire, a stream they hold open,
// and the names they write with -- over the wire, because what publishes is
// the interceptor on the served stack.
type namesIn struct {
	b      *built
	who    pdid.Id
	in     pdid.Id
	as     context.Context
	c      <-chan *app.SyncEvent
	conn   *grpc.ClientConn
	canary pdid.Id
	hosts  app.HostServiceClient
	zone   map[string][]string
}

func namesFollowed(t *testing.T, b *built, ctx context.Context, conn *grpc.ClientConn, zone map[string][]string, in pdid.Id, alias string) *namesIn {
	t.Helper()

	who := b.holder(t, ctx, in, alias)
	b.mayAnything(who, in)
	as := asOverTheWire(ctx, who)
	canary := b.holder(t, ctx, in, alias+"-canary")

	return &namesIn{
		b: b, who: who, in: in, as: as, c: syncing(t, as, conn, canary), conn: conn, canary: canary,
		hosts: app.NewHostServiceClient(conn), zone: zone,
	}
}

// prove claims a name, publishes what the claim asks for, and takes it over
// the wire.
func (n *namesIn) prove(t *testing.T, name string) *app.Host {
	t.Helper()

	c := claiming(t, n.b, n.who, n.in, name)
	n.zone[prove.Record+"."+name] = []string{c.GetToken()}
	v, err := n.hosts.Add(n.as, app.HostAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: n.in.Bytes()}.Build(),
		Name:   name,
	}.Build())
	require.NoError(t, err)

	return v
}

// named reads until an event about nobody arrives, and holds it to what such
// an event is: the tenant, the reason, when it was sent, and nothing else.
func named(t *testing.T, c <-chan *app.SyncEvent) *app.SyncEvent {
	t.Helper()

	for {
		v := about2(t, c)
		if len(v.GetHolder()) > 0 {
			continue
		}
		require.Equal(t, app.SyncReason_SYNC_REASON_NAMES, v.GetReason())
		require.NotNil(t, v.GetDateSent())
		require.Nil(t, v.GetDateInvalidated(), "an event about a tenant's names carried a person's fact")
		require.Nil(t, v.GetDateDisabled(), "an event about a tenant's names carried a person's fact")
		require.Nil(t, v.GetDateErased(), "an event about a tenant's names carried a person's fact")
		require.Nil(t, v.GetDateClosed(), "an event about a tenant's names carried a person's fact")

		return v
	}
}

// namesHeard is what of `vs` is about nobody.
func namesHeard(vs []*app.SyncEvent) []*app.SyncEvent {
	var out []*app.SyncEvent
	for _, v := range vs {
		if len(v.GetHolder()) == 0 {
			out = append(out, v)
		}
	}

	return out
}

// TestATenantWhoseNamesChangedIsToldAboutNobody: a `Host` of a tenant written,
// proved or let go of is heard as `SYNC_REASON_NAMES`, about nobody, naming
// the tenant and not the names -- what a Login App registering a callback at
// each of a product's names follows (#708).
func TestATenantWhoseNamesChangedIsToldAboutNobody(t *testing.T) {
	x := require.New(t)
	published := map[string][]string{}
	b, ctx := build(t, zone(published))
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	conn := served(t, b.Server)
	n := namesFollowed(t, b, ctx, conn, published, b.Contoso, "admin")

	v := n.prove(t, "acme.loft.example")
	x.Equal(b.Contoso.Bytes(), named(t, n.c).GetTenant(), "a name written was not heard as its tenant's")

	t.Run("and let go of", func(t *testing.T) {
		x := require.New(t)
		x.Empty(namesHeard(caughtUp(t, n.as, conn, n.c, n.canary)), "one name written was heard twice")

		_, err := n.hosts.Erase(n.as, app.HostRef_builder{Id: v.GetId()}.Build())
		x.NoError(err)
		x.Equal(b.Contoso.Bytes(), named(t, n.c).GetTenant(), "a name let go of was not heard as its tenant's")
	})
}

// TestANameProvedOverAnotherTenantsIsHeardByBoth: a tenant that proves a name
// another holds takes it, and the other lets go of it in the same transaction
// (`Host`'s *The name is unique across the deployment, and it can move*). Each
// of the two tenants' names changed, and each is told, on a stream of its own:
// the one that took it by its call, and the one that lost it once the drain
// has published the release, which is a write past the servers and is said by
// nothing else (`cmd.Releasing`).
func TestANameProvedOverAnotherTenantsIsHeardByBoth(t *testing.T) {
	x := require.New(t)
	published := map[string][]string{}
	b, ctx := build(t, zone(published), func(c *cmd.Config) { c.Watch.DrainEvery = 50 * time.Millisecond })
	ctx, stop := context.WithCancel(ctx)
	conn := served(t, b.Server)
	contoso := namesFollowed(t, b, ctx, conn, published, b.Contoso, "admin")
	fabrikam := namesFollowed(t, b, ctx, conn, published, b.Fabrikam, "admin")

	fabrikam.prove(t, "shared.example.com")
	x.Equal(b.Fabrikam.Bytes(), named(t, fabrikam.c).GetTenant())
	x.Empty(namesHeard(caughtUp(t, contoso.as, conn, contoso.c, contoso.canary)), "a name another tenant wrote was heard here")

	// The taker is told by its call, with nothing draining.
	contoso.prove(t, "shared.example.com")
	x.Equal(b.Contoso.Bytes(), named(t, contoso.c).GetTenant(), "the tenant that took the name was not told")
	x.Empty(namesHeard(caughtUp(t, fabrikam.as, conn, fabrikam.c, fabrikam.canary)),
		"the tenant that lost the name was told before anything drained")

	// And the one that lost it, once the drain has run.
	spun := make(chan error, 1)
	go func() { spun <- spin.Run(ctx, slices.Values(b.Spin)) }()
	t.Cleanup(func() {
		stop()
		<-spun
	})
	x.Equal(b.Fabrikam.Bytes(), named(t, fabrikam.c).GetTenant(), "the tenant that lost the name was not told")
}

// TestATenantIsNotToldOfAnotherTenantsNames: a name written in a tenant this
// stream may not read is nobody's news here.
func TestATenantIsNotToldOfAnotherTenantsNames(t *testing.T) {
	x := require.New(t)
	published := map[string][]string{}
	b, ctx := build(t, zone(published))
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	conn := served(t, b.Server)
	contoso := namesFollowed(t, b, ctx, conn, published, b.Contoso, "admin")
	fabrikam := namesFollowed(t, b, ctx, conn, published, b.Fabrikam, "admin")

	v := contoso.prove(t, "contoso.example.com")
	named(t, contoso.c)
	_, err := contoso.hosts.Erase(contoso.as, app.HostRef_builder{Id: v.GetId()}.Build())
	x.NoError(err)
	named(t, contoso.c)

	x.Empty(namesHeard(caughtUp(t, fabrikam.as, conn, fabrikam.c, fabrikam.canary)), "a tenant was told of another's names")
}

// TestTwoNamesInOneTransactionAreOneEvent: a stream tells a tenant once for
// what a batch of writes did to its names, however many.
func TestTwoNamesInOneTransactionAreOneEvent(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	conn := served(t, b.Server)
	n := namesFollowed(t, b, ctx, conn, nil, b.Contoso, "admin")

	// One transaction, as an RPC of roster's own that composes writes opens
	// one, and published once it commits.
	err := b.Watch.Transaction(ctx, app.HostService_Add_FullMethodName, func(ctx context.Context) error {
		drv, tx, err := dialect.BeginTx(ctx, b.Drv)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		s, err := enttx.Rebind(b.Ungated, drv)
		if err != nil {
			return err
		}
		for _, name := range []string{"one.example.com", "two.example.com"} {
			if _, err := s.Host().Add(ctx, app.HostAddRequest_builder{
				Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(),
				Name:   name,
			}.Build()); err != nil {
				return err
			}
		}

		return tx.Commit()
	})
	x.NoError(err)

	x.Equal(b.Contoso.Bytes(), named(t, n.c).GetTenant())
	x.Empty(namesHeard(caughtUp(t, n.as, conn, n.c, n.canary)), "two names were told twice")
}
