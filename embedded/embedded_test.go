package embedded_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"
	"github.com/lesomnus/payday/spin"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/embedded"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/forget"
	"github.com/lesomnus/roster/standing"
)

const (
	home = "home"
	app  = "relying"
)

// database is a temporary database, named and not yet opened.
func database(t *testing.T) config.DbConfig {
	t.Helper()
	drv, dsn := pdtest.DB(t)

	return config.DbConfig{Driver: drv, Dsn: dsn, Migrate: true}
}

// opened is a [embedded.Roster] on `db`, closed when the test ends.
func opened(t *testing.T, db config.DbConfig, broker string) *embedded.Roster {
	t.Helper()
	w := config.WatchConfig{Broker: broker}
	if broker != config.BrokerNone {
		// With no broker nothing is queued, and payday refuses the setting.
		w.DrainEvery = 50 * time.Millisecond
	}
	r, err := embedded.Open(t.Context(), embedded.Config{Db: db, Watch: w})
	require.NoError(t, err)
	t.Cleanup(func() { r.Close() })

	return r
}

// seeded is `home`, administered by `admin`, with the app installed into it
// allowing `allow`, and kim in it.
func seeded(t *testing.T, r *embedded.Roster, allow ...string) (tenant, kim pdid.Id) {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	v, err := r.Seed(ctx, embedded.Seeding{Tenant: home, Holder: rstr.HolderAdministers})
	x.NoError(err)
	_, err = r.Install(ctx, embedded.App{Name: app, Tenant: home, Allow: allow})
	x.NoError(err)

	return v.Tenant, person(t, r.Own(), v.Tenant, "kim")
}

func person(t *testing.T, s rstr.Server, tenant pdid.Id, alias string) pdid.Id {
	t.Helper()
	v, err := s.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{
		Tenant: tenantRef(tenant), Alias: alias, Name: strings.ToUpper(alias),
	}.Build())
	require.NoError(t, err)
	id, err := pdid.From(v.GetId())
	require.NoError(t, err)

	return id
}

func holderRef(id pdid.Id) *rstr.HolderRef { return rstr.HolderRef_builder{Id: id.Bytes()}.Build() }
func tenantRef(id pdid.Id) *rstr.TenantRef { return rstr.TenantRef_builder{Id: id.Bytes()}.Build() }

// as is a context a call over `r`'s connection is made with, as `alias` of
// home.
func as(t *testing.T, r *embedded.Roster, alias string) context.Context {
	t.Helper()
	ctx, err := r.As(home, alias)(t.Context())
	require.NoError(t, err)

	return ctx
}

// holders is a connection's `HolderService`, closed when the test ends.
func holders(t *testing.T, r *embedded.Roster) rstr.HolderServiceClient {
	t.Helper()
	conn, err := r.Dial()
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })

	return rstr.NewHolderServiceClient(conn)
}

// whole is a read of everything of somebody's row.
func whole(who pdid.Id) *rstr.HolderGetRequest {
	return rstr.HolderGetRequest_builder{
		Ref: holderRef(who), Select: rstr.HolderSelect_builder{All: proto.Bool(true)}.Build(),
	}.Build()
}

// TestOpenedOnAnEmptyDatabaseWithMigrateItServes: `Db.Migrate` brings an
// empty database into this build's shape, as `roster serve` does with
// `db.migrate`, and the roster answers over its connection.
func TestOpenedOnAnEmptyDatabaseWithMigrateItServes(t *testing.T) {
	x := require.New(t)
	r := opened(t, database(t), config.BrokerNone)
	_, kim := seeded(t, r, standing.Methods...)

	v, err := holders(t, r).Get(as(t, r, app), whole(kim))
	x.NoError(err)
	x.Equal("kim", v.GetAlias())
}

// TestADatabaseNotInThisShapeIsRefusedAsServeRefusesIt: without
// `Db.Migrate`, a database that is not in this build's shape is refused, in
// the words `roster serve` refuses it with (`cli.Ready`).
func TestADatabaseNotInThisShapeIsRefusedAsServeRefusesIt(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	db := database(t)
	db.Migrate = false

	_, err := embedded.Open(ctx, embedded.Config{Db: db, Watch: config.WatchConfig{Broker: config.BrokerNone}})
	x.Error(err, "a database with no tables was served")

	c := cmd.Config{Db: db, Watch: config.WatchConfig{Broker: config.BrokerNone}}
	s, berr := cmd.Build(ctx, c)
	x.NoError(berr)
	defer s.Close()
	x.EqualError(err, cli.Ready(ctx, s, c).Error(), "not in serve's words")
}

// TestAnUnnamedBrokerIsRefused: the broker is the app's to name, and one it
// did not name is refused by payday's own sentence, as `serve` refuses it.
func TestAnUnnamedBrokerIsRefused(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	db := database(t)

	_, err := embedded.Open(ctx, embedded.Config{Db: db})
	x.Error(err, "an unnamed broker was taken")
	_, want := config.WatchConfig{}.Build(ctx, db)
	x.Error(want)
	x.Contains(err.Error(), want.Error(), "not in payday's words")
}

// TestWhatWasWrittenIsThereWhenOpenedAgain: closed and opened again on the
// same database, what was written is there, and `Install` given again says
// what `roster app install` says of a second run: every row there already,
// left as the tenant has it.
func TestWhatWasWrittenIsThereWhenOpenedAgain(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	db := database(t)

	r, err := embedded.Open(ctx, embedded.Config{Db: db, Watch: config.WatchConfig{Broker: config.BrokerNone}})
	x.NoError(err)
	_, kim := seeded(t, r, standing.Methods...)
	x.NoError(r.Close())

	again := opened(t, db, config.BrokerNone)
	v, err := again.Own().Holder().Get(ctx, whole(kim))
	x.NoError(err)
	x.Equal("kim", v.GetAlias(), "what was written is not there")

	said, err := again.Install(ctx, embedded.App{Name: app, Tenant: home, Allow: standing.Methods})
	x.NoError(err)
	x.Contains(said, home+" already has role "+cli.AppRole(app)+"; left as the tenant has it.")
	x.Contains(said, "this deployment has no control plane, so nothing nominates "+app+" in "+home+" and no key is answered as @"+home+"/"+app+".")
}

// TestACallOverTheConnectionIsMadeAsWhoeverItNames: a call over `Dial` as the
// app's holder is answered as that holder and held to its role; as a person,
// as that person.
func TestACallOverTheConnectionIsMadeAsWhoeverItNames(t *testing.T) {
	x := require.New(t)
	r := opened(t, database(t), config.BrokerNone)
	_, kim := seeded(t, r, rstr.HolderService_Get_FullMethodName)
	conn, err := r.Dial()
	x.NoError(err)
	defer conn.Close()
	me := rstr.NewMeServiceClient(conn)
	hs := rstr.NewHolderServiceClient(conn)

	v, err := me.Get(as(t, r, app), rstr.MeGetRequest_builder{}.Build())
	x.NoError(err)
	x.Equal(app, v.GetAlias(), "the app's holder")

	_, err = hs.Get(as(t, r, app), whole(kim))
	x.NoError(err, "a method its role names")
	_, err = hs.Disable(as(t, r, app), rstr.HolderDisableRequest_builder{Ref: holderRef(kim)}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err), "a method its role does not name: %v", err)

	v, err = me.Get(as(t, r, "kim"), rstr.MeGetRequest_builder{}.Build())
	x.NoError(err)
	x.Equal(kim.Bytes(), v.GetId(), "a person, as that person")
}

// TestInstallLeavesWhatRosterAppInstallLeaves: the holder, labelled the
// app's; `NAME-app` bound to it; and where it serves methods of its own,
// `NAME-everything` and `app-administrator` bound to it and to whoever it
// names to administer it.
func TestInstallLeavesWhatRosterAppInstallLeaves(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	r := opened(t, database(t), config.BrokerNone)
	own := r.Own()

	v, err := r.Seed(ctx, embedded.Seeding{Tenant: home, Holder: rstr.HolderAdministers})
	x.NoError(err)
	_, err = r.Install(ctx, embedded.App{
		Name: app, Tenant: home, Allow: standing.Methods,
		Serves: []string{"/relying.*/*"}, Administer: []string{rstr.HolderAdministers},
	})
	x.NoError(err)

	holder := func(alias string) *rstr.Holder {
		h, err := own.Holder().Get(ctx, rstr.HolderGetRequest_builder{
			Ref:    rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{Alias: proto.String(alias), Tenant: tenantRef(v.Tenant)}.Build()}.Build(),
			Select: rstr.HolderSelect_builder{All: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)
		return h
	}
	bound := func(who *rstr.Holder) []string {
		bs, err := own.Binding().List(ctx, rstr.BindingListRequest_builder{
			Filters: []*rstr.BindingFilter{rstr.BindingFilter_builder{Holder: rstr.HolderRef_builder{Id: who.GetId()}.Build()}.Build()},
			Select:  rstr.BindingSelect_builder{Role: rstr.RoleSelect_builder{Alias: proto.Bool(true)}.Build()}.Build(),
		}.Build())
		x.NoError(err)
		vs := []string{}
		for _, b := range bs.GetItems() {
			vs = append(vs, b.GetRole().GetAlias())
		}
		slices.Sort(vs)
		return vs
	}

	h := holder(app)
	x.Equal(app, h.GetLabels()[rstr.LabelApp], "the holder says it is the app's")
	x.Equal([]string{rstr.RoleAppAdministrator, cli.AppRole(app), cli.EveryRole(app)}, bound(h))
	x.Subset(bound(holder(rstr.HolderAdministers)), []string{rstr.RoleAppAdministrator, cli.EveryRole(app)})
}

// TestAWriteTheWireRefusesIsMadeThroughOwn: nobody sets a password for
// somebody else over the wire, the tenant's administrator included; the
// deployment's own door does.
func TestAWriteTheWireRefusesIsMadeThroughOwn(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	r := opened(t, database(t), config.BrokerNone)
	_, kim := seeded(t, r, standing.Methods...)
	set := rstr.CredentialSetRequest_builder{Holder: holderRef(kim), Secret: []byte("correct horse battery staple")}.Build()

	conn, err := r.Dial()
	x.NoError(err)
	defer conn.Close()
	_, err = rstr.NewCredentialServiceClient(conn).Set(as(t, r, rstr.HolderAdministers), set)
	x.Error(err, "the wire set somebody else's password")

	_, err = r.Own().Credential().Set(ctx, set)
	x.NoError(err)
	ways, err := r.Own().Holder().SignsIn(ctx, rstr.HolderSignsInRequest_builder{Ref: holderRef(kim)}.Build())
	x.NoError(err)
	x.Len(ways.GetCredentials(), 1, "a password")
}

// actors is who the trail says wrote what it holds of `about`, by what each
// line says was done, or of every act where `acts` is empty.
func actors(t *testing.T, r *embedded.Roster, about pdid.Id, acts ...string) []pdid.Id {
	t.Helper()
	vs, err := r.Own().Audit().List(t.Context(), rstr.AuditListRequest_builder{
		Filters: []*rstr.AuditFilter{rstr.AuditFilter_builder{ObjectId: about.Bytes()}.Build()},
	}.Build())
	require.NoError(t, err)
	out := []pdid.Id{}
	for _, v := range vs.GetItems() {
		if len(acts) == 0 || slices.Contains(acts, v.GetAction()) {
			out = append(out, pdid.Id(v.GetActorId()))
		}
	}
	require.NotEmpty(t, out, "the trail says nothing of them, so this proves nothing")

	return out
}

// TestTheThreeActsAreTheDeploymentsWhateverTheFrame: `Seed`, `Install` and
// `Forget`, called in a context with a frame built by hand that names no app,
// write as the deployment and not as that frame's actor -- which a write
// through `Own` in the same context is made as.
func TestTheThreeActsAreTheDeploymentsWhateverTheFrame(t *testing.T) {
	x := require.New(t)
	r := opened(t, database(t), config.BrokerNone)
	tenant, kim := seeded(t, r, standing.Methods...)
	byKim := frame.Into(t.Context(), frame.New(kim, tenant, frame.Whole()).WithScope(frame.Only(tenant)))

	// Through the door, the frame is read as it was built: kim wrote it.
	lee := person(t, r.Own(), tenant, "lee")
	_, err := r.Own().Holder().Invalidate(byKim, rstr.HolderInvalidateRequest_builder{Ref: holderRef(lee)}.Build())
	x.NoError(err)
	x.Contains(actors(t, r, lee), kim, "a hand-built frame was not read as roster's own, so this proves nothing")

	v, err := r.Seed(byKim, embedded.Seeding{Tenant: "other", Holder: rstr.HolderAdministers})
	x.NoError(err)
	x.NotContains(actors(t, r, v.Tenant), kim, "Seed wrote as the frame's actor")

	_, err = r.Install(byKim, embedded.App{Name: "second", Tenant: home, Allow: standing.Methods})
	x.NoError(err)
	second := holderNamed(t, r, tenant, "second")
	x.NotContains(actors(t, r, second), kim, "Install wrote as the frame's actor")

	x.NoError(r.Forget(byKim, lee))
	x.NotContains(actors(t, r, lee, forget.ForgottenHolder), kim, "Forget wrote as the frame's actor")
}

func holderNamed(t *testing.T, r *embedded.Roster, tenant pdid.Id, alias string) pdid.Id {
	t.Helper()
	v, err := r.Own().Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{Alias: proto.String(alias), Tenant: tenantRef(tenant)}.Build()}.Build(),
	}.Build())
	require.NoError(t, err)
	id, err := pdid.From(v.GetId())
	require.NoError(t, err)

	return id
}

// said is how many lines of the trail about `who` still say what was written.
func said(t *testing.T, r *embedded.Roster, who pdid.Id) int {
	t.Helper()
	vs, err := r.Own().Audit().List(t.Context(), rstr.AuditListRequest_builder{
		Filters: []*rstr.AuditFilter{rstr.AuditFilter_builder{ObjectId: who.Bytes()}.Build()},
	}.Build())
	require.NoError(t, err)
	n := 0
	for _, v := range vs.GetItems() {
		if len(v.GetPatch()) > 0 || len(v.GetValue()) > 0 {
			n++
		}
	}

	return n
}

// TestForgetIsWhatRosterForgetDoes: `Forget` destroys what `roster forget`
// destroys and leaves what it leaves -- under a hold, the trail's lines about
// the person, as they were -- since both call one function. Of somebody
// forgotten already it is made again and answers nothing wrong; of an
// identifier nobody had, it answers `NotFound`.
func TestForgetIsWhatRosterForgetDoes(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	db := database(t)
	r := opened(t, db, config.BrokerNone)
	tenant, _ := seeded(t, r, standing.Methods...)
	own := r.Own()

	addressed := func(alias string) pdid.Id {
		who := person(t, own, tenant, alias)
		_, err := own.Email().Add(ctx, rstr.EmailAddRequest_builder{Holder: holderRef(who), Address: alias + "@home.example"}.Build())
		x.NoError(err)
		return who
	}
	bob, carol := addressed("bob"), addressed("carol")
	x.NoError(forget.Hold(ctx, own, tenant, "Home v. Somebody, 2026-1"))

	x.NoError(r.Forget(ctx, bob))
	box := cmd.Config{Db: db, Watch: config.WatchConfig{Broker: config.BrokerNone}}
	k := cli.NewCmdForget(&box)
	k.Writer = io.Discard
	x.NoError(k.Run(ctx, []string{"@" + home + "/carol"}))

	for name, who := range map[string]pdid.Id{"Forget": bob, "roster forget": carol} {
		es, err := own.Email().List(ctx, rstr.EmailListRequest_builder{
			Filters: []*rstr.EmailFilter{rstr.EmailFilter_builder{Holder: holderRef(who)}.Build()},
		}.Build())
		x.NoError(err)
		x.Empty(es.GetItems(), "%s left their address", name)
		_, err = own.Holder().Get(ctx, whole(who))
		x.Equal(codes.NotFound, status.Code(err), "%s left them there: %v", name, err)
		x.NotZero(said(t, r, who), "%s kept nothing of the trail under the hold", name)
	}
	x.Equal(said(t, r, carol), said(t, r, bob), "the two kept different lines of the trail")

	t.Run("somebody forgotten already", func(t *testing.T) {
		require.NoError(t, r.Forget(ctx, bob))
	})
	t.Run("an identifier nobody had", func(t *testing.T) {
		nobody := pdid.New(bob.Domain())
		err := r.Forget(ctx, nobody)
		require.Error(t, err)
		require.Equal(t, codes.NotFound, status.Code(err), "%v", err)
		require.True(t, strings.HasPrefix(status.Convert(err).Message(), nobody.String()), "it does not say whom: %v", err)
	})
}

// TestForgetTellsSomebodyFromSomebodyForgottenAndFromNobodyEver: the three
// cases an app forgetting somebody has to tell apart, by what `Forget`
// answers. Somebody who is there, erased or not, is forgotten, and it answers
// nil. Somebody forgotten already answers nil again, and nothing more of
// them is destroyed. An identifier nobody ever had answers `NotFound`, after
// the identifier, and nothing is written for it: no line of the trail, no
// subject of the access record, nothing queued.
//
// It answered `<id>: ent: holder not found`, a string, so an app asked
// `HolderService/Get` and then the trail before it called `Forget` (#787).
func TestForgetTellsSomebodyFromSomebodyForgottenAndFromNobodyEver(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	db := database(t)
	// `memory` with no loops running, so what is queued stays to be counted;
	// closed by the test, since the access record is written at `Close`.
	r, err := embedded.Open(ctx, embedded.Config{Db: db, Watch: config.WatchConfig{Broker: config.BrokerMemory}})
	x.NoError(err)
	closed := false
	t.Cleanup(func() {
		if !closed {
			r.Close()
		}
	})
	tenant, _ := seeded(t, r, standing.Methods...)
	own := r.Own()

	addresses := func(who pdid.Id) int {
		es, err := own.Email().List(ctx, rstr.EmailListRequest_builder{
			Filters: []*rstr.EmailFilter{rstr.EmailFilter_builder{Holder: holderRef(who)}.Build()},
		}.Build())
		x.NoError(err)
		return len(es.GetItems())
	}
	lines := func(who pdid.Id) int {
		vs, err := own.Audit().List(ctx, rstr.AuditListRequest_builder{
			Filters: []*rstr.AuditFilter{rstr.AuditFilter_builder{ObjectId: who.Bytes()}.Build()},
		}.Build())
		x.NoError(err)
		return len(vs.GetItems())
	}

	there, erased := person(t, own, tenant, "lee"), person(t, own, tenant, "ann")
	for _, who := range []pdid.Id{there, erased} {
		_, err := own.Email().Add(ctx, rstr.EmailAddRequest_builder{Holder: holderRef(who), Address: who.String() + "@home.example"}.Build())
		x.NoError(err)
	}
	_, err = own.Holder().Erase(ctx, holderRef(erased))
	x.NoError(err)

	t.Run("somebody who is there, erased or not", func(t *testing.T) {
		for name, who := range map[string]pdid.Id{"there": there, "erased": erased} {
			require.NoError(t, r.Forget(ctx, who), name)
			require.Zero(t, addresses(who), "%s: their address was left", name)
		}
	})

	t.Run("somebody forgotten already", func(t *testing.T) {
		for name, who := range map[string]pdid.Id{"there": there, "erased": erased} {
			was := lines(who)
			require.NoError(t, r.Forget(ctx, who), name)
			require.Zero(t, addresses(who), name)
			require.GreaterOrEqual(t, lines(who), was, "%s: a line of the trail about them went", name)
			require.Zero(t, said(t, r, who), "%s: the trail says what was written of them", name)
		}
	})

	t.Run("an identifier nobody ever had", func(t *testing.T) {
		nobody := pdid.New(there.Domain())
		was := queued(t, db)

		err := r.Forget(ctx, nobody)
		require.Equal(t, codes.NotFound, status.Code(err), "%v", err)
		require.Equal(t, nobody.String()+": nobody of the customers' database has that identifier", status.Convert(err).Message())

		require.Zero(t, lines(nobody), "the trail has a line of nobody")
		require.Equal(t, was, queued(t, db), "something was queued of nobody")

		closed = true
		require.NoError(t, r.Close())
		vs, err := opened(t, db, config.BrokerNone).Own().Access().List(ctx, rstr.AccessListRequest_builder{}.Build())
		require.NoError(t, err)
		for _, v := range vs.GetItems() {
			for _, s := range v.GetSubjects() {
				require.NotEqual(t, nobody.Bytes(), s, "the access record has nobody as a subject")
			}
		}
	})
}

// TestAPersonAddedByAnErasedIdentifierIsRefused: somebody added through the
// door by an identifier somebody erased has is refused as an identifier that
// is taken, which is how an app tells *erased* from *never there*: one never
// there is made.
func TestAPersonAddedByAnErasedIdentifierIsRefused(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	r := opened(t, database(t), config.BrokerNone)
	tenant, kim := seeded(t, r, standing.Methods...)
	own := r.Own()

	_, err := own.Holder().Erase(ctx, holderRef(kim))
	x.NoError(err)
	_, err = own.Holder().Add(ctx, rstr.HolderAddRequest_builder{Id: kim.Bytes(), Tenant: tenantRef(tenant), Alias: "kim2"}.Build())
	x.Equal(codes.AlreadyExists, status.Code(err), "%v", err)

	fresh := pdid.New(kim.Domain())
	_, err = own.Holder().Add(ctx, rstr.HolderAddRequest_builder{Id: fresh.Bytes(), Tenant: tenantRef(tenant), Alias: "kim3"}.Build())
	x.NoError(err, "one never there")
}

// logs is a log a test reads while it is written.
type logs struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// following is a `standing` follower on `r`'s connection as the app, which
// answers once it listens, and what it is told of each account.
func following(t *testing.T, r *embedded.Roster) <-chan standing.Standing {
	t.Helper()
	conn, err := r.Dial()
	require.NoError(t, err)
	t.Cleanup(func() { conn.Close() })
	l := &logs{}
	a, err := standing.New(standing.Config{Conn: conn, As: r.As(home, app), Log: slog.New(slog.NewTextHandler(l, nil))})
	require.NoError(t, err)

	got := make(chan standing.Standing, 64)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		_ = a.Follow(ctx, func(_ context.Context, v standing.Standing) error {
			got <- v
			return nil
		})
	}()
	require.Eventually(t, func() bool { return strings.Contains(l.String(), "listening to roster's sync stream") },
		10*time.Second, 10*time.Millisecond, "the follower never listened: %s", l.String())

	return got
}

// told waits until the follower is told that `who` is suspended.
func told(t *testing.T, got <-chan standing.Standing, who pdid.Id, what string) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case v := <-got:
			if v.Holder == who && !v.Disabled.IsZero() {
				return
			}
		case <-deadline:
			t.Fatalf("the follower was not told of a suspension made %s", what)
		}
	}
}

// loops runs `r`'s loops until the test ends.
func loops(t *testing.T, r *embedded.Roster) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		_ = spin.Run(ctx, slices.Values(r.Loops()))
	}()
}

// TestWithMemoryAFollowerIsToldOfEveryWrite: with `memory`, a `standing`
// follower on a connection `Dial` made is told of a suspension made over the
// connection, by the call; of one made through `Own`, once the loops run; and
// of one made by a second roster opened on the same database and closed, once
// the first's loops run.
func TestWithMemoryAFollowerIsToldOfEveryWrite(t *testing.T) {
	ctx := t.Context()
	db := database(t)
	r := opened(t, db, config.BrokerMemory)
	tenant, kim := seeded(t, r, standing.Methods...)
	lee, ann := person(t, r.Own(), tenant, "lee"), person(t, r.Own(), tenant, "ann")
	got := following(t, r)

	t.Run("over the connection", func(t *testing.T) {
		_, err := holders(t, r).Disable(as(t, r, rstr.HolderAdministers), rstr.HolderDisableRequest_builder{Ref: holderRef(kim)}.Build())
		require.NoError(t, err)
		told(t, got, kim, "over the connection")
	})

	loops(t, r)
	t.Run("through Own", func(t *testing.T) {
		_, err := r.Own().Holder().Disable(ctx, rstr.HolderDisableRequest_builder{Ref: holderRef(lee)}.Build())
		require.NoError(t, err)
		told(t, got, lee, "through Own")
	})

	t.Run("by a second roster on the same database", func(t *testing.T) {
		second, err := embedded.Open(ctx, embedded.Config{Db: db, Watch: config.WatchConfig{Broker: config.BrokerMemory}})
		require.NoError(t, err)
		_, err = second.Own().Holder().Disable(ctx, rstr.HolderDisableRequest_builder{Ref: holderRef(ann)}.Build())
		require.NoError(t, err)
		require.NoError(t, second.Close())
		told(t, got, ann, "by a second roster that has ended")
	})
}

// TestWithNoneThereIsNoStreamAndNothingIsQueued: with `none`, the stream
// answers `Unimplemented`, and nothing a write makes -- over the connection or
// through `Own` -- is left in the queue.
func TestWithNoneThereIsNoStreamAndNothingIsQueued(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	db := database(t)
	r := opened(t, db, config.BrokerNone)
	_, kim := seeded(t, r, standing.Methods...)

	conn, err := r.Dial()
	x.NoError(err)
	defer conn.Close()
	s, err := rstr.NewSyncServiceClient(conn).Watch(as(t, r, app), rstr.SyncWatchRequest_builder{}.Build())
	if err == nil {
		_, err = s.Recv()
	}
	x.Equal(codes.Unimplemented, status.Code(err), "%v", err)

	_, err = holders(t, r).Disable(as(t, r, rstr.HolderAdministers), rstr.HolderDisableRequest_builder{Ref: holderRef(kim)}.Build())
	x.NoError(err)
	_, err = r.Own().Holder().Enable(ctx, rstr.HolderEnableRequest_builder{Ref: holderRef(kim)}.Build())
	x.NoError(err)

	x.Zero(queued(t, db), "a write was queued that nothing will drain")
}

// queued is how many writes wait in `db`'s queue, read beside the roster at
// the box: the queue answers no RPC.
func queued(t *testing.T, db config.DbConfig) int {
	t.Helper()
	ctx := t.Context()
	box, err := cmd.Build(ctx, cmd.Config{Db: db, Watch: config.WatchConfig{Broker: config.BrokerNone}})
	require.NoError(t, err)
	defer box.Close()
	n, err := box.Ent.Outbox.Query().Count(ctx)
	require.NoError(t, err)

	return n
}

// drained waits until nothing waits in `db`'s queue: every write queued so
// far has been published.
func drained(t *testing.T, db config.DbConfig) {
	t.Helper()
	require.Eventually(t, func() bool { return queued(t, db) == 0 }, 10*time.Second, 20*time.Millisecond,
		"the queue was not drained")
}

// TestWhatWasReadIsOnTheAccessRecordAfterClose: what was read of a person
// over the connection is in the access record once `Close` has returned,
// though no loop ever ran to write it.
func TestWhatWasReadIsOnTheAccessRecordAfterClose(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	db := database(t)

	r, err := embedded.Open(ctx, embedded.Config{Db: db, Watch: config.WatchConfig{Broker: config.BrokerNone}})
	x.NoError(err)
	_, kim := seeded(t, r, standing.Methods...)
	conn, err := r.Dial()
	x.NoError(err)
	_, err = rstr.NewHolderServiceClient(conn).Get(as(t, r, app), whole(kim))
	x.NoError(err)
	x.NoError(r.Close())
	_ = conn.Close()

	_, err = rstr.NewHolderServiceClient(conn).Get(as(t, r, app), whole(kim))
	x.Error(err, "a call was answered after Close")

	again := opened(t, db, config.BrokerNone)
	vs, err := again.Own().Access().List(ctx, rstr.AccessListRequest_builder{}.Build())
	x.NoError(err)
	read := false
	for _, v := range vs.GetItems() {
		for _, s := range v.GetSubjects() {
			if string(s) == string(kim.Bytes()) {
				read = true
			}
		}
	}
	x.True(read, "the read of them is not on the record")
}

// TestAWriteOverTheConnectionIsPublishedTwice: with `memory` and the loops
// running, a write over the connection is published by its call and again as
// the queue drains. What somebody may call is told twice, and a person's
// standing once, since a stream tells it only when it moved from what it
// last said.
func TestAWriteOverTheConnectionIsPublishedTwice(t *testing.T) {
	x := require.New(t)
	db := database(t)
	r := opened(t, db, config.BrokerMemory)
	tenant, kim := seeded(t, r, standing.Methods...)
	// A role nobody holds, through the door, drained before anything is
	// listened for.
	role, err := r.Own().Role().Add(t.Context(), rstr.RoleAddRequest_builder{
		Tenant: tenantRef(tenant), Alias: "reader", Methods: []string{rstr.HolderService_Get_FullMethodName},
	}.Build())
	x.NoError(err)
	loops(t, r)
	drained(t, db)

	conn, err := r.Dial()
	x.NoError(err)
	defer conn.Close()
	s, err := rstr.NewSyncServiceClient(conn).Watch(as(t, r, app), rstr.SyncWatchRequest_builder{}.Build())
	x.NoError(err)
	_, err = s.Header()
	x.NoError(err)

	var mu sync.Mutex
	heard := map[rstr.SyncReason]int{}
	go func() {
		for {
			v, err := s.Recv()
			if err != nil {
				return
			}
			if pdid.Id(v.GetHolder()) != kim {
				continue
			}
			// A standing is told with a reason, or none the first time a
			// stream hears of somebody; what they may call always says so.
			reason := v.GetReason()
			if reason != rstr.SyncReason_SYNC_REASON_REACH {
				reason = rstr.SyncReason_SYNC_REASON_SUSPENDED
			}
			mu.Lock()
			heard[reason]++
			mu.Unlock()
		}
	}()
	count := func(reason rstr.SyncReason) int {
		mu.Lock()
		defer mu.Unlock()
		return heard[reason]
	}

	admin := as(t, r, rstr.HolderAdministers)
	_, err = rstr.NewHolderServiceClient(conn).Disable(admin, rstr.HolderDisableRequest_builder{Ref: holderRef(kim)}.Build())
	x.NoError(err)
	_, err = rstr.NewBindingServiceClient(conn).Add(admin, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Holder: holderRef(kim),
	}.Build())
	x.NoError(err)

	// Once both writes are drained and both counts reached, nothing more can
	// be told of them.
	drained(t, db)
	x.Eventually(func() bool {
		return count(rstr.SyncReason_SYNC_REASON_REACH) >= 2 && count(rstr.SyncReason_SYNC_REASON_SUSPENDED) >= 1
	}, 10*time.Second, 10*time.Millisecond, "a binding was not told twice, by the call and by the drain, or a suspension not once")
	x.Equal(2, count(rstr.SyncReason_SYNC_REASON_REACH), "a binding was told more than twice")
	x.Equal(1, count(rstr.SyncReason_SYNC_REASON_SUSPENDED), "a suspension was told more than once")
}

// TestInstallFromADocumentWidensByWhatTheNextReleaseAdded: an app installed
// from a document of one release, then given the document with a second, has
// its role widened by what the second added, and a method the tenant took out
// of it in between is still out.
func TestInstallFromADocumentWidensByWhatTheNextReleaseAdded(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	r := opened(t, database(t), config.BrokerNone)
	own := r.Own()

	v, err := r.Seed(ctx, embedded.Seeding{Tenant: home, Holder: rstr.HolderAdministers})
	x.NoError(err)

	releases := []embedded.Release{
		{
			Allow:  standing.Methods,
			Serves: []string{"/relying.*/*"},
			Roles:  map[string][]string{"relying-member": {"/relying.BookingService/Book", "/relying.BookingService/Cancel"}},
		},
		{
			Roles: map[string][]string{"relying-member": {"/relying.CatalogService/Get"}},
		},
	}
	install := func(n int) {
		_, err := r.Install(ctx, embedded.App{Tenant: home, Document: &embedded.Document{Name: app, Releases: releases[:n]}})
		x.NoError(err)
	}
	role := func() *rstr.Role {
		v, err := own.Role().Get(ctx, rstr.RoleGetRequest_builder{
			Ref:    rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{Alias: proto.String("relying-member"), Tenant: tenantRef(v.Tenant)}.Build()}.Build(),
			Select: rstr.RoleSelect_builder{Methods: proto.Bool(true), DateUpdated: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)
		return v
	}

	install(1)
	was := role()
	x.Equal([]string{"/relying.BookingService/Book", "/relying.BookingService/Cancel"}, was.GetMethods())

	// What the tenant decided: Cancel taken out.
	_, err = own.Role().Patch(ctx, rstr.RolePatchRequest_builder{
		Ref: rstr.RoleRef_builder{Id: was.GetId()}.Build(), Methods: []string{"/relying.BookingService/Book"}, DateUpdated: was.GetDateUpdated(),
	}.Build())
	x.NoError(err)

	install(2)
	x.Equal([]string{"/relying.BookingService/Book", "/relying.CatalogService/Get"}, role().GetMethods())
}

// TestADocumentParsedFromBytesInstallsWhatItsFileDoes: an app that embeds its
// document hands the bytes to [embedded.ParseDocument], and `Install` leaves
// what [embedded.ReadDocument] of the same file and `Install` leave, in a
// roster of its own: the same sentences and the same roles (#790).
func TestADocumentParsedFromBytesInstallsWhatItsFileDoes(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	doc := []byte("kind: App\nname: " + app + "\nreleases:\n" +
		"  - allow: [/roster.HolderService/Reaches]\n" +
		"    serves: [/relying.*/*]\n" +
		"    roles:\n      relying-member: [/relying.BookingService/Book]\n" +
		"  - roles:\n      relying-member: [/relying.CatalogService/Get]\n")
	p := filepath.Join(t.TempDir(), "relying.yaml")
	x.NoError(os.WriteFile(p, doc, 0o600))

	byPath, err := embedded.ReadDocument(p)
	x.NoError(err)
	byBytes, err := embedded.ParseDocument("relying.yaml", doc)
	x.NoError(err)

	// What one roster is left with by an install of `d`: what it said, and
	// each role the app is given or ships with its methods.
	left := func(d *embedded.Document) ([]string, map[string][]string) {
		r := opened(t, database(t), config.BrokerNone)
		v, err := r.Seed(ctx, embedded.Seeding{Tenant: home, Holder: rstr.HolderAdministers})
		x.NoError(err)
		said, err := r.Install(ctx, embedded.App{Tenant: home, Document: d, Administer: []string{rstr.HolderAdministers}})
		x.NoError(err)

		roles := map[string][]string{}
		for _, alias := range []string{app + "-app", app + "-everything", "relying-member"} {
			role, err := r.Own().Role().Get(ctx, rstr.RoleGetRequest_builder{
				Ref:    rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{Alias: proto.String(alias), Tenant: tenantRef(v.Tenant)}.Build()}.Build(),
				Select: rstr.RoleSelect_builder{Methods: proto.Bool(true)}.Build(),
			}.Build())
			x.NoError(err, alias)
			roles[alias] = role.GetMethods()
		}

		return said, roles
	}

	saidByPath, rolesByPath := left(byPath)
	saidByBytes, rolesByBytes := left(byBytes)
	x.NotEmpty(saidByPath)
	x.Equal(saidByPath, saidByBytes)
	x.Equal(rolesByPath, rolesByBytes)
	x.Equal([]string{"/relying.BookingService/Book", "/relying.CatalogService/Get"}, rolesByBytes["relying-member"])
}

// Native callers can prepare an app with either API and pass it directly to
// the other. Even an error found only after reading the tenant must keep its
// command status. A corrected install can use the same document.
func TestARefusedInstallCanUseTheSameDocumentAgain(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	r := opened(t, database(t), config.BrokerNone)
	seed, err := r.Seed(ctx, embedded.Seeding{Tenant: home, Holder: rstr.HolderAdministers})
	x.NoError(err)

	releases := []cli.AppRelease{{Allow: standing.Methods}}
	doc := &embedded.Document{Name: app, Releases: releases}
	in := cli.AppInstall{Tenant: home, Document: doc, From: 1}
	_, err = r.Install(ctx, in)
	x.ErrorContains(err, "--from 1")
	x.Equal(2, cli.Status(err))

	ref := rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
		Tenant: tenantRef(seed.Tenant), Alias: proto.String(app),
	}.Build()}.Build()
	read := rstr.HolderGetRequest_builder{Ref: ref, Select: rstr.HolderSelect_builder{Labels: proto.Bool(true)}.Build()}.Build()
	_, err = r.Own().Holder().Get(ctx, read)
	x.Equal(codes.NotFound, status.Code(err))

	in.From = 0
	_, err = r.Install(ctx, in)
	x.NoError(err)
	got, err := r.Own().Holder().Get(ctx, read)
	x.NoError(err)
	x.Equal("1", got.GetLabels()[rstr.LabelAppRelease])
}

// The browser worker has exactly one database connection. The legal hold
// lookup must share the transaction that is erasing the trail. Asking the
// pool again would wait for this same call to return the connection.
func TestForgetChecksHoldsOnTheOnlyConnection(t *testing.T) {
	x := require.New(t)
	db := database(t)
	db.MaxOpenConns = 1
	r := opened(t, db, config.BrokerNone)
	tenant, kim := seeded(t, r, standing.Methods...)
	lee := person(t, r.Own(), tenant, "lee")

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	x.NotZero(said(t, r, kim))
	x.NoError(r.Forget(ctx, kim))
	x.Zero(said(t, r, kim))

	x.NoError(forget.Hold(ctx, r.Own(), tenant, "retain the trail"))
	x.NoError(r.Forget(ctx, lee))
	x.NotZero(said(t, r, lee))
}
