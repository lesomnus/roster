package cmd_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/protobuf-orm/ent/dialect"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/core"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/me"
	"github.com/lesomnus/roster/server/pd"
)

// locksTaken is the deployment's [core.Lock] with a record beside it: each
// row it is asked for, in the order it is asked, and then the write the real
// one makes.
type locksTaken struct {
	lock core.Lock

	mu   sync.Mutex
	rows []pdid.Id
}

func (l *locksTaken) take(ctx context.Context, drv dialect.Driver, who pdid.Id) error {
	l.mu.Lock()
	l.rows = append(l.rows, who)
	l.mu.Unlock()

	return l.lock(ctx, drv, who)
}

// since is the rows asked for since the last call, and starts the record again.
func (l *locksTaken) since() []pdid.Id {
	l.mu.Lock()
	defer l.mu.Unlock()
	rows := l.rows
	l.rows = nil

	return rows
}

// TestAPersonsRowIsLockedBeforeTheirTenants: an administrator suspended by
// another, one erased by another, and one leaving each take the person's row
// and then the tenant's -- one order wherever both are taken, so that two of
// them at once wait for each other rather than each holding what the other
// waits for (#705). Suspending took the tenant's alone and then wrote the
// person's.
func TestAPersonsRowIsLockedBeforeTheirTenants(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	offersLeave(t, ctx, b.Server, b.Contoso, true)

	// The layer as the deployment builds it, over a walled sink, with the
	// lock it is handed recorded.
	taken := &locksTaken{lock: cmd.Locking(b.Ent)}
	sink, err := pd.NewSink(b.Ent, bare.WithMinter(pd.Minter()), bare.WithScope(pd.Wall()))
	x.NoError(err)
	stack, err := app.Build(sink, core.Build(cmd.Rules(b.Ent), core.On(b.Drv, taken.take)))
	x.NoError(err)
	leaving := me.New(b.Ent, cmd.Everything(b.Ent), me.WithWrites(stack))

	admin := b.holder(t, ctx, b.Contoso, core.Administers)
	everything := mustId(t, b.everything(t, ctx, b.Contoso).GetId())
	administrator := func(alias string) pdid.Id {
		who := b.holder(t, ctx, b.Contoso, alias)
		b.binds(t, who, everything, nil)

		return who
	}
	ref := func(who pdid.Id) *app.HolderRef { return app.HolderRef_builder{Id: who.Bytes()}.Build() }
	by := framed(ctx, admin, b.Contoso)

	for _, c := range []struct {
		name  string
		write func(who pdid.Id) error
	}{
		{"suspended by another administrator", func(who pdid.Id) error {
			_, err := stack.Holder().Disable(by, app.HolderDisableRequest_builder{Ref: ref(who)}.Build())
			return err
		}},
		{"erased by another administrator", func(who pdid.Id) error {
			_, err := stack.Holder().Erase(by, ref(who))
			return err
		}},
		{"leaving", func(who pdid.Id) error {
			token, _, err := keys.Delegate(ctx, b.Ungated, keys.Delegated{
				Holder: who, Issuer: admin.Bytes(), Methods: []string{leaveMe}, Authenticated: time.Now(),
			})
			if err != nil {
				return err
			}
			as := metadata.NewIncomingContext(framed(ctx, who, b.Contoso), metadata.Pairs(keys.HeaderActing, token))
			_, err = leaving.Leave(as, app.MeLeaveRequest_builder{Confirm: "leaving"}.Build())
			return err
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := require.New(t)
			who := administrator(strings.ReplaceAll(c.name, " ", "-"))
			taken.since()

			x.NoError(c.write(who))

			rows := taken.since()
			person, tenant := slices.Index(rows, who), slices.Index(rows, b.Contoso)
			x.NotEqual(-1, tenant, "the tenant's row was not taken: %v", rows)
			x.NotEqual(-1, person, "the person's row was not taken, and their tenant's was: %v", rows)
			x.Less(person, tenant, "the tenant's row was taken before the person's: %v", rows)
		})
	}
}

// TestOneAdministratorSuspendedWhileErasedIsNeverADeadlock: an administrator
// suspended by one administrator while another erases them, the two at once,
// pair after pair. Suspending took the tenant's row and then wrote the
// person's, and erasing took the person's and then the tenant's, so on
// PostgreSQL the two each held what the other waited for and one of them was
// ended as a deadlock and answered as an internal failure (#705). In one order
// the second waits for the first, and each is answered by the rules.
func TestOneAdministratorSuspendedWhileErasedIsNeverADeadlock(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	const pairs = 20
	type pair struct {
		tenant       pdid.Id
		one, two, it pdid.Id
	}
	ps := make([]pair, pairs)
	for i := range ps {
		tn := b.tenant(t, ctx, "deadlock"+string(rune('a'+i)))
		everything := mustId(t, b.everything(t, ctx, tn).GetId())
		two := b.holder(t, ctx, tn, "second")
		it := b.holder(t, ctx, tn, "third")
		b.binds(t, two, everything, nil)
		b.binds(t, it, everything, nil)
		ps[i] = pair{tenant: tn, one: b.holder(t, ctx, tn, core.Administers), two: two, it: it}
	}

	// A pair at a time, both behind one gate, as [TestTwoNarrowingsCannotBothTakeTheLast]
	// starts its own.
	for i, p := range ps {
		ref := app.HolderRef_builder{Id: p.it.Bytes()}.Build()
		errs := answeredByTheRule(
			func() error {
				_, err := b.Walled.Holder().Disable(framed(ctx, p.one, p.tenant), app.HolderDisableRequest_builder{Ref: ref}.Build())
				return err
			},
			func() error {
				_, err := b.Walled.Holder().Erase(framed(ctx, p.two, p.tenant), ref)
				return err
			},
		)

		for n, err := range errs {
			x.NotEqual(codes.Internal, status.Code(err), "pair %d, call %d: %v", i, n, err)
			if err != nil {
				x.NotContains(err.Error(), "deadlock", "pair %d, call %d", i, n)
			}
		}
		x.NoError(errs[1], "pair %d: the erase was not made", i)
	}
}
