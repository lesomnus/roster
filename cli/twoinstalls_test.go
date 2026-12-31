package cli_test

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/embedded"
	"github.com/lesomnus/roster/rstr"
)

// Two installs of one app's document in one tenant at the same moment (#793):
// two processes of one deployment on one roster database, started together at
// a release that adds something, each installing itself as it starts
// (`embedded.Roster.Install`, `cli.InstallApp`).
//
// Each case is run many times over, in each of these shapes, and what each
// install answered and what was left is tallied and said in the test's log:
//
//   - with a control plane (`rostertest.NewExternal`'s shape, a nomination
//     written) and without (`embedded`'s);
//   - two rosters built on one database, as two processes are, and one roster
//     with two goroutines;
//   - `together`: the two started at one instant and left to run; and `met`:
//     each held at a meeting point until the other reaches it -- before its
//     first write in the tenant, after each `BindingService/List`, and after
//     the read of the holder's version the record is written against -- by a
//     stack wrapped around the deployment's in this test, nothing in the
//     product. So both have read what the other has not yet written, at each
//     check-then-write an install makes. And `met`, staggered: both read the
//     tenant, and the second writes nothing until the first has ended.
//
// And `embedded`: two `embedded.Roster`s opened on one database, each told to
// install, with nothing held and nothing traced.
//
// `ROSTER_TWO_INSTALLS_SAY` set says each run's writes, made and refused.
//
// What each test holds is what one install alone does: both answer without
// error, what is left is what one install alone leaves, read back by alias,
// and no patch of either wrote the app's record lower than it stood (the
// trace reads the row before each). Then one install more, alone, is run and
// read back again.
//
// Before #793 each case failed here: an install was refused a lost version
// or a nomination the other had added, and one that found the other's holder
// at its `Add` wrote release 0 over the other's 2. An install is made on what
// it read now, and starts again where that moved (`internal/provision/appreleases.go`).
// `cli/lostversion_test.go` holds the helpers' reading again, and the verb's
// one attempt.

// installsRuns is how many times each shape of each case is run:
// `ROSTER_TWO_INSTALLS_RUNS` where it says, 5 otherwise.
func installsRuns() int {
	if v, err := strconv.Atoi(os.Getenv("ROSTER_TWO_INSTALLS_RUNS")); err == nil && v > 0 {
		return v
	}

	return 5
}

const (
	twoApp    = "relying"
	twoTenant = "home"
)

// twoReleases is the app's document: release 2 adds a method to `allow`, a
// pattern to `serves`, a method to a role release 1 shipped, and a role.
var twoReleases = []cli.AppRelease{
	{
		Allow:  []string{rstr.HolderService_Get_FullMethodName, rstr.MeService_Get_FullMethodName},
		Serves: []string{"/relying.BookingService/*"},
		Roles:  map[string][]string{"relying-member": {"/relying.BookingService/Book"}},
	},
	{
		Allow:  []string{rstr.HolderService_List_FullMethodName},
		Serves: []string{"/relying.CatalogService/*"},
		Roles: map[string][]string{
			"relying-member": {"/relying.CatalogService/Get"},
			"relying-viewer": {"/relying.CatalogService/List"},
		},
	},
}

func twoDocument(n int) cli.AppInstall {
	return cli.AppInstall{
		Tenant:     twoTenant,
		Administer: []string{"admin"},
		Document:   &cli.AppDocument{Name: twoApp, Releases: twoReleases[:n]},
	}
}

// meeting holds each of two installs at a named point until the other has
// reached it as well, or has ended, or a second has passed.
type meeting struct {
	mu        sync.Mutex
	off       bool
	staggered bool
	// first is closed when the first install has ended.
	first   chan struct{}
	live    int
	waiting map[string]int
	open    map[string]chan struct{}
	missed  []string
}

func newMeeting() *meeting {
	return &meeting{live: 2, waiting: map[string]int{}, open: map[string]chan struct{}{}, first: make(chan struct{})}
}

func (m *meeting) channel(point string) chan struct{} {
	c, ok := m.open[point]
	if !ok {
		c = make(chan struct{})
		m.open[point] = c
	}

	return c
}

func (m *meeting) release(point string) {
	c := m.channel(point)
	select {
	case <-c:
	default:
		close(c)
	}
}

func (m *meeting) arrive(point string) {
	m.mu.Lock()
	if m.off {
		m.mu.Unlock()
		return
	}
	m.waiting[point]++
	c := m.channel(point)
	if m.waiting[point] >= m.live {
		m.release(point)
	}
	m.mu.Unlock()

	select {
	case <-c:
	case <-time.After(time.Second):
		m.mu.Lock()
		m.missed = append(m.missed, point)
		m.release(point)
		m.mu.Unlock()
	}
}

// leave is an install that ended: nobody waits for it any more.
func (m *meeting) leave(i int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i == 0 {
		close(m.first)
	}
	m.live--
	for p, n := range m.waiting {
		if n >= m.live {
			m.release(p)
		}
	}
}

// trace is one install's calls: the meeting it keeps (nil keeps none), how
// many of each it has made, and the last call that answered an error.
type trace struct {
	plane   string
	second  bool
	meet    *meeting
	mu      sync.Mutex
	n       map[string]int
	wrote   bool
	listed  bool
	written []string
	refused []string
	failed  string
	// lowered is each patch that wrote the app's record lower than it
	// stood, or took it off.
	lowered []string
	// hook, where it is set, is called before each call of the tenant's
	// plane, with the method; and before each `RoleService/Get`, which is
	// told to it alone (`tracedRoles.Get`).
	hook func(method string)
}

func newTrace(plane string, meet *meeting) *trace {
	return &trace{plane: plane, meet: meet, n: map[string]int{}}
}

func (tr *trace) sub(plane string) *trace {
	return &trace{plane: plane, meet: tr.meet, n: tr.n, second: tr.second}
}

// call is one call of `method`, held where the meeting says, and recorded.
func (tr *trace) call(method string, write bool, f func() error) error {
	tr.mu.Lock()
	tr.n[method]++
	k := tr.n[method]
	first := write && !tr.wrote
	if write {
		tr.wrote = true
	}
	tr.mu.Unlock()

	if tr.hook != nil {
		tr.hook(method)
	}
	if tr.meet != nil {
		if first && tr.plane == "tenant" {
			tr.meet.arrive(tr.plane + " first write")
			if tr.second && tr.meet.staggered && !tr.meet.off {
				<-tr.meet.first
			}
		}
	}

	err := f()

	tr.mu.Lock()
	listed := tr.listed
	if method == "BindingService/List" && tr.wrote {
		tr.listed = true
	}
	tr.mu.Unlock()

	switch {
	case tr.meet == nil, tr.meet.staggered:
		// Staggered, the two meet once, before the first write: the second
		// then waits for the first to end.
	case method == "BindingService/List":
		// After the look `ensureBinding` makes, before the write it decides.
		tr.meet.arrive(fmt.Sprintf("%s %s #%d", tr.plane, method, k))
	case method == "HolderService/Get versioned" && listed:
		// After the read the record's `labelled` makes, before its patch:
		// the one read of the version after an install's bindings.
		tr.meet.arrive(fmt.Sprintf("%s record's read", tr.plane))
	}

	tr.mu.Lock()
	if write && err == nil {
		tr.written = append(tr.written, tr.plane+" "+method)
	}
	if write && err != nil {
		tr.refused = append(tr.refused, fmt.Sprintf("%s %s: %s %q", tr.plane, method, status.Code(err), status.Convert(err).Message()))
	}
	if err != nil {
		tr.failed = fmt.Sprintf("%s %s", tr.plane, method)
	}
	tr.mu.Unlock()

	return err
}

func traced[T any](tr *trace, method string, write bool, f func() (T, error)) (T, error) {
	var v T
	err := tr.call(method, write, func() error {
		var err error
		v, err = f()
		return err
	})

	return v, err
}

type tracedServer struct {
	rstr.Server
	tr *trace
}

func (s tracedServer) Holder() rstr.HolderServiceServer {
	return tracedHolders{s.Server.Holder(), s.tr}
}
func (s tracedServer) Role() rstr.RoleServiceServer { return tracedRoles{s.Server.Role(), s.tr} }
func (s tracedServer) Binding() rstr.BindingServiceServer {
	return tracedBindings{s.Server.Binding(), s.tr}
}
func (s tracedServer) Nomination() rstr.NominationServiceServer {
	return tracedNominations{s.Server.Nomination(), s.tr}
}
func (s tracedServer) Tenant() rstr.TenantServiceServer {
	return tracedTenants{s.Server.Tenant(), s.tr}
}

type tracedTenants struct {
	rstr.TenantServiceServer
	tr *trace
}

func (s tracedTenants) Add(ctx context.Context, r *rstr.TenantAddRequest) (*rstr.Tenant, error) {
	return traced(s.tr, "TenantService/Add", true, func() (*rstr.Tenant, error) { return s.TenantServiceServer.Add(ctx, r) })
}

type tracedHolders struct {
	rstr.HolderServiceServer
	tr *trace
}

func (s tracedHolders) Add(ctx context.Context, r *rstr.HolderAddRequest) (*rstr.Holder, error) {
	return traced(s.tr, "HolderService/Add", true, func() (*rstr.Holder, error) { return s.HolderServiceServer.Add(ctx, r) })
}

// Get is traced where it reads the version (`labelled`'s read), and passed
// through otherwise.
func (s tracedHolders) Get(ctx context.Context, r *rstr.HolderGetRequest) (*rstr.Holder, error) {
	if !r.GetSelect().GetDateUpdated() {
		return s.HolderServiceServer.Get(ctx, r)
	}
	return traced(s.tr, "HolderService/Get versioned", false, func() (*rstr.Holder, error) { return s.HolderServiceServer.Get(ctx, r) })
}

// Patch is traced, and where it writes the app's record lower than the row
// had it, or takes it off, that is kept: the row is read before the patch,
// which a patch made under its version wrote over unchanged.
func (s tracedHolders) Patch(ctx context.Context, r *rstr.HolderPatchRequest) (*rstr.Holder, error) {
	before, err := s.HolderServiceServer.Get(ctx, rstr.HolderGetRequest_builder{
		Ref: r.GetRef(), Select: rstr.HolderSelect_builder{Labels: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	v, err := traced(s.tr, "HolderService/Patch", true, func() (*rstr.Holder, error) { return s.HolderServiceServer.Patch(ctx, r) })
	if err != nil || r.GetLabels() == nil {
		return v, err
	}
	was, ok := before.GetLabels()[rstr.LabelAppRelease]
	if !ok {
		return v, err
	}
	now, ok := r.GetLabels()[rstr.LabelAppRelease]
	a, _ := strconv.Atoi(was)
	b, _ := strconv.Atoi(now)
	if !ok || b < a {
		s.tr.mu.Lock()
		s.tr.lowered = append(s.tr.lowered, fmt.Sprintf("%s %s to %q", s.tr.plane, was, now))
		s.tr.mu.Unlock()
	}

	return v, err
}

type tracedRoles struct {
	rstr.RoleServiceServer
	tr *trace
}

func (s tracedRoles) Add(ctx context.Context, r *rstr.RoleAddRequest) (*rstr.Role, error) {
	return traced(s.tr, "RoleService/Add", true, func() (*rstr.Role, error) { return s.RoleServiceServer.Add(ctx, r) })
}

// Get is told to the hook, as "RoleService/Get", and passed through: not
// through [trace.call], so a role's read is counted nowhere, meets nobody, and
// is no call that failed.
func (s tracedRoles) Get(ctx context.Context, r *rstr.RoleGetRequest) (*rstr.Role, error) {
	if s.tr.hook != nil {
		s.tr.hook("RoleService/Get")
	}
	return s.RoleServiceServer.Get(ctx, r)
}

func (s tracedRoles) Patch(ctx context.Context, r *rstr.RolePatchRequest) (*rstr.Role, error) {
	return traced(s.tr, "RoleService/Patch", true, func() (*rstr.Role, error) { return s.RoleServiceServer.Patch(ctx, r) })
}

func (s tracedRoles) Widen(ctx context.Context, r *rstr.RoleWidenRequest) (*rstr.Role, error) {
	return traced(s.tr, "RoleService/Widen", true, func() (*rstr.Role, error) { return s.RoleServiceServer.Widen(ctx, r) })
}

type tracedBindings struct {
	rstr.BindingServiceServer
	tr *trace
}

func (s tracedBindings) Add(ctx context.Context, r *rstr.BindingAddRequest) (*rstr.Binding, error) {
	return traced(s.tr, "BindingService/Add", true, func() (*rstr.Binding, error) { return s.BindingServiceServer.Add(ctx, r) })
}

func (s tracedBindings) Patch(ctx context.Context, r *rstr.BindingPatchRequest) (*rstr.Binding, error) {
	return traced(s.tr, "BindingService/Patch", true, func() (*rstr.Binding, error) { return s.BindingServiceServer.Patch(ctx, r) })
}

func (s tracedBindings) List(ctx context.Context, r *rstr.BindingListRequest) (*rstr.BindingListResponse, error) {
	return traced(s.tr, "BindingService/List", false, func() (*rstr.BindingListResponse, error) { return s.BindingServiceServer.List(ctx, r) })
}

type tracedNominations struct {
	rstr.NominationServiceServer
	tr *trace
}

func (s tracedNominations) Add(ctx context.Context, r *rstr.NominationAddRequest) (*rstr.Nomination, error) {
	return traced(s.tr, "NominationService/Add", true, func() (*rstr.Nomination, error) { return s.NominationServiceServer.Add(ctx, r) })
}

// tracedOver is `s` with its stacks, and its control plane's, traced by `tr`:
// what `cli.InstallApp` reads of a server, and nothing else.
func tracedOver(s *cmd.Server, tr *trace) *cmd.Server {
	out := &cmd.Server{Ungated: tracedServer{s.Ungated, tr}}
	if s.Control != nil {
		out.Control = &cmd.Server{Ungated: tracedServer{s.Control.Ungated, tr.sub("control")}}
	}

	return out
}

// installsPair is two installs, and the stack what they left is read from.
type installsPair struct {
	install [2]func(context.Context, cli.AppInstall) ([]string, error)
	traces  [2]*trace
	meet    *meeting
	own     rstr.Server
	control bool
}

type installsShape struct {
	control bool
	// rosters is "two", "one" or "embedded".
	rosters string
	met     bool
	// staggered is `met` with the second install's writes held, once both
	// have read, until the first has ended: two processes that read the
	// tenant at one moment, one of them slower.
	staggered bool
}

func (sh installsShape) String() string {
	plane := "no control plane"
	if sh.control {
		plane = "control plane"
	}
	how := "together"
	if sh.met {
		how = "met"
	}
	if sh.staggered {
		how = "met, the second's writes after the first has ended"
	}
	switch sh.rosters {
	case "two":
		return plane + ", two rosters, " + how
	case "one":
		return plane + ", one roster, " + how
	default:
		return "embedded, two rosters, together"
	}
}

var installsShapes = []installsShape{
	{control: true, rosters: "two"},
	{control: true, rosters: "two", met: true},
	{control: true, rosters: "one"},
	{control: true, rosters: "one", met: true},
	{control: false, rosters: "two"},
	{control: false, rosters: "two", met: true},
	{control: false, rosters: "one"},
	{control: false, rosters: "one", met: true},
	{control: true, rosters: "two", met: true, staggered: true},
	{control: false, rosters: "two", met: true, staggered: true},
	{rosters: "embedded"},
}

// pairFor stands a deployment up in the shape, with `home` and `admin` in it.
func pairFor(t *testing.T, sh installsShape) *installsPair {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	p := &installsPair{control: sh.control}
	if sh.rosters == "embedded" {
		drv, dsn := pdtest.DB(t)
		db := config.DbConfig{Driver: drv, Dsn: dsn, Migrate: true}
		rs := [2]*embedded.Roster{}
		for i := range rs {
			r, err := embedded.Open(ctx, embedded.Config{Db: db, Watch: config.WatchConfig{Broker: config.BrokerNone}})
			x.NoError(err)
			t.Cleanup(func() { r.Close() })
			rs[i] = r
			p.install[i] = func(ctx context.Context, in cli.AppInstall) ([]string, error) { return r.Install(ctx, in) }
		}
		p.own = rs[0].Own()
		_, err := rs[0].Seed(ctx, embedded.Seeding{Tenant: twoTenant, Holder: "admin"})
		x.NoError(err)

		return p
	}

	drv, dsn := pdtest.DB(t)
	c := cmd.Config{
		Db:    config.DbConfig{Driver: drv, Dsn: dsn, Migrate: true},
		Watch: config.WatchConfig{Broker: config.BrokerNone},
	}
	if sh.control {
		cdrv, cdsn := pdtest.DB(t)
		c.Control = cmd.ControlConfig{Db: config.DbConfig{Driver: cdrv, Dsn: cdsn, Migrate: true}}
		k := cli.NewCmdInit(&c)
		k.Writer, k.ErrWriter = io.Discard, io.Discard
		x.NoError(k.Run(ctx, nil))
	}

	built := func() *cmd.Server {
		s, err := cmd.Build(ctx, c)
		x.NoError(err)
		t.Cleanup(func() { s.Close() })
		x.NoError(cli.Ready(ctx, s, c))
		return s
	}
	a := built()
	b := a
	if sh.rosters == "two" {
		b = built()
	}
	p.own = a.Ungated
	if sh.met {
		p.meet = newMeeting()
		p.meet.staggered = sh.staggered
	}
	for i, s := range []*cmd.Server{a, b} {
		tr := newTrace("tenant", p.meet)
		tr.second = i == 1
		p.traces[i] = tr
		ts := tracedOver(s, tr)
		p.install[i] = func(ctx context.Context, in cli.AppInstall) ([]string, error) { return cli.InstallApp(ctx, ts, in) }
	}

	// The tenant, with `admin` administering it as `Tenant.Add` makes them;
	// not by `cmd.Seed`, which refuses a deployment `init` made an operator
	// for.
	_, err := a.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: twoTenant}.Build())
	x.NoError(err)

	return p
}

// alone is one install, held nowhere, which must answer without error.
func (p *installsPair) alone(t *testing.T, in cli.AppInstall) {
	t.Helper()
	_, err := p.once(t.Context(), in)
	require.NoError(t, err)
}

// once is one install, held nowhere.
func (p *installsPair) once(ctx context.Context, in cli.AppInstall) ([]string, error) {
	if p.meet != nil {
		p.meet.mu.Lock()
		p.meet.off = true
		p.meet.mu.Unlock()
		defer func() {
			p.meet.mu.Lock()
			p.meet.off = false
			p.meet.mu.Unlock()
		}()
	}

	return p.install[0](ctx, in)
}

// outcome is what one install answered: "ok", or the code, the error's words
// and the call that answered it.
func (p *installsPair) outcome(i int, err error) string {
	if err == nil {
		return "ok"
	}
	at := ""
	if p.traces[i] != nil {
		p.traces[i].mu.Lock()
		at = p.traces[i].failed
		p.traces[i].mu.Unlock()
	}

	return fmt.Sprintf("%s %q from %s", status.Code(err), err.Error(), at)
}

// both runs the two installs at one instant and answers what each answered.
func (p *installsPair) both(ctx context.Context, in cli.AppInstall) [2]error {
	return p.bothOf(ctx, [2]cli.AppInstall{in, in})
}

// bothOf is [installsPair.both] with each install told its own.
func (p *installsPair) bothOf(ctx context.Context, in [2]cli.AppInstall) [2]error {
	for _, tr := range p.traces {
		if tr != nil {
			tr.mu.Lock()
			tr.n, tr.wrote, tr.listed, tr.written, tr.refused, tr.failed, tr.lowered = map[string]int{}, false, false, nil, nil, "", nil
			tr.mu.Unlock()
		}
	}
	errs := [2]error{}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			<-start
			_, errs[i] = p.install[i](ctx, in[i])
			if p.meet != nil {
				p.meet.leave(i)
			}
		})
	}
	close(start)
	wg.Wait()

	return errs
}

// leftOf reads back, by alias, what an install leaves in `home`: the app's
// holder and its labels, each role and its methods, how many bindings of each
// role there are to each holder (and for whom), and the nominations.
func leftOf(t *testing.T, own rstr.Server) []string {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	out := []string{}

	tn, err := own.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
		Ref: rstr.TenantRef_builder{Alias: proto.String(twoTenant)}.Build(), Select: rstr.TenantSelect_builder{}.Build(),
	}.Build())
	x.NoError(err)
	at := rstr.TenantRef_builder{Id: tn.GetId()}.Build()

	aliases := map[string]string{}
	for _, alias := range []string{twoApp, "admin"} {
		h, err := own.Holder().Get(ctx, rstr.HolderGetRequest_builder{
			Ref:    rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{Alias: proto.String(alias), Tenant: at}.Build()}.Build(),
			Select: rstr.HolderSelect_builder{Labels: proto.Bool(true)}.Build(),
		}.Build())
		if status.Code(err) == codes.NotFound {
			out = append(out, fmt.Sprintf("holder %s: none", alias))
			continue
		}
		x.NoError(err)
		aliases[string(h.GetId())] = alias
		if alias == twoApp {
			labels := []string{}
			for _, k := range slices.Sorted(maps.Keys(h.GetLabels())) {
				labels = append(labels, k+"="+h.GetLabels()[k])
			}
			out = append(out, fmt.Sprintf("holder %s: %s", alias, strings.Join(labels, " ")))
		}
	}

	roles, err := own.Role().List(ctx, rstr.RoleListRequest_builder{
		Filters: []*rstr.RoleFilter{rstr.RoleFilter_builder{Tenant: at}.Build()},
		Select:  rstr.RoleSelect_builder{Alias: proto.Bool(true), Methods: proto.Bool(true)}.Build(),
		Size:    100,
	}.Build())
	x.NoError(err)
	for _, r := range roles.GetItems() {
		if r.GetAlias() == rstr.RoleAppAdministrator || strings.HasPrefix(r.GetAlias(), twoApp) {
			ms := slices.Clone(r.GetMethods())
			slices.Sort(ms)
			out = append(out, fmt.Sprintf("role %s: %s", r.GetAlias(), strings.Join(ms, " ")))
		}
	}

	for id, alias := range aliases {
		bs, err := own.Binding().List(ctx, rstr.BindingListRequest_builder{
			Filters: []*rstr.BindingFilter{rstr.BindingFilter_builder{Holder: rstr.HolderRef_builder{Id: []byte(id)}.Build()}.Build()},
			Select:  rstr.BindingSelect_builder{Role: rstr.RoleSelect_builder{Alias: proto.Bool(true)}.Build(), App: rstr.HolderSelect_builder{}.Build()}.Build(),
			Size:    100,
		}.Build())
		x.NoError(err)
		n := map[string]int{}
		for _, b := range bs.GetItems() {
			k := fmt.Sprintf("binding %s to %s", b.GetRole().GetAlias(), alias)
			if len(b.GetApp().GetId()) > 0 {
				k += " for " + aliases[string(b.GetApp().GetId())]
			}
			n[k]++
		}
		for k, v := range n {
			out = append(out, fmt.Sprintf("%s: %d", k, v))
		}
	}

	ns, err := own.Nomination().List(ctx, rstr.NominationListRequest_builder{
		Filters: []*rstr.NominationFilter{rstr.NominationFilter_builder{Tenant: at}.Build()},
		Select:  rstr.NominationSelect_builder{Name: proto.Bool(true), ActsAs: rstr.HolderSelect_builder{}.Build()}.Build(),
		Size:    100,
	}.Build())
	x.NoError(err)
	nominated := map[string]int{}
	for _, v := range ns.GetItems() {
		nominated[fmt.Sprintf("nomination %s as %s", v.GetName(), aliases[string(v.GetActsAs().GetId())])]++
	}
	for k, v := range nominated {
		out = append(out, fmt.Sprintf("%s: %d", k, v))
	}

	slices.Sort(out)

	return out
}

// installsCase is one case: what is installed alone first (release n, none
// where 0), and the release both are installed at.
type installsCase struct {
	before, both int
}

// runInstalls runs the case in every shape, `installsRuns` times each, and
// holds every run to what one install alone does.
func runInstalls(t *testing.T, c installsCase) {
	for _, sh := range installsShapes {
		t.Run(sh.String(), func(t *testing.T) {
			// What one install alone leaves, in this shape.
			ref := pairFor(t, sh)
			if c.before > 0 {
				ref.alone(t, twoDocument(c.before))
			}
			ref.alone(t, twoDocument(c.both))
			want := leftOf(t, ref.own)

			outcomes := map[string]int{}
			lefts := map[string]int{}
			mended := map[string]int{}
			wrote := map[string]int{}
			refused := map[string]int{}
			missed := []string{}
			failedRuns := 0
			for i := range installsRuns() {
				ok := t.Run(fmt.Sprintf("run %d", i), func(t *testing.T) {
					p := pairFor(t, sh)
					if c.before > 0 {
						p.alone(t, twoDocument(c.before))
					}
					errs := p.both(t.Context(), twoDocument(c.both))
					for j, err := range errs {
						outcomes[p.outcome(j, err)]++
					}
					if p.meet != nil {
						missed = append(missed, p.meet.missed...)
					}
					got := leftOf(t, p.own)
					lefts[diffLeft(want, got)]++

					// Once more, alone.
					_, err := p.once(t.Context(), twoDocument(c.both))
					again := "ok"
					if err != nil {
						again = p.outcome(0, err)
					}
					mended[again+"; "+diffLeft(want, leftOf(t, p.own))]++

					written, lowered := []string{}, []string{}
					for _, tr := range p.traces {
						if tr != nil {
							written = append(written, tr.written...)
							lowered = append(lowered, tr.lowered...)
							for _, v := range tr.refused {
								refused[v]++
							}
						}
					}
					if c.before == c.both {
						wrote["wrote ["+strings.Join(written, ", ")+"]"]++
					}
					if os.Getenv("ROSTER_TWO_INSTALLS_SAY") != "" {
						for j, tr := range p.traces {
							if tr != nil {
								t.Logf("install %d wrote: %s", j, strings.Join(tr.written, ", "))
								t.Logf("install %d was refused: %s", j, strings.Join(tr.refused, ", "))
							}
						}
					}

					require.NoError(t, errs[0], "the first install")
					require.NoError(t, errs[1], "the second install")
					require.Equal(t, want, got, "what both left is what one leaves")
					require.Empty(t, lowered, "the record was written lower than it stood")
					if c.before == c.both {
						require.Empty(t, written, "at the newest release, neither writes")
					}
				})
				if !ok {
					failedRuns++
				}
			}

			t.Logf("one install alone leaves:\n  %s", strings.Join(want, "\n  "))
			t.Logf("%d run(s), %d failed; meetings missed: %d %v", installsRuns(), failedRuns, len(missed), missed)
			for k, v := range outcomes {
				t.Logf("install answered %d time(s): %s", v, k)
			}
			for k, v := range lefts {
				t.Logf("left %d time(s): %s", v, k)
			}
			for k, v := range mended {
				t.Logf("once more alone, %d time(s): %s", v, k)
			}
			for k, v := range refused {
				t.Logf("a write refused %d time(s), in either install: %s", v, k)
			}
			for k, v := range wrote {
				t.Logf("both together, %d time(s): %s", v, k)
			}
		})
	}
}

// diffLeft is what `got` has that `want` does not, and the reverse: "as one
// leaves" where they are the same.
func diffLeft(want, got []string) string {
	extra, lacks := []string{}, []string{}
	for _, v := range got {
		if !slices.Contains(want, v) {
			extra = append(extra, v)
		}
	}
	for _, v := range want {
		if !slices.Contains(got, v) {
			lacks = append(lacks, v)
		}
	}
	if len(extra)+len(lacks) == 0 {
		return "as one leaves"
	}

	return fmt.Sprintf("has [%s], lacks [%s]", strings.Join(extra, "; "), strings.Join(lacks, "; "))
}

// TestTwoInstallsIntoATenantTheAppWasNeverInBothAnswerAndLeaveWhatOneLeaves:
// the app was never installed in the tenant, and both make everything.
func TestTwoInstallsIntoATenantTheAppWasNeverInBothAnswerAndLeaveWhatOneLeaves(t *testing.T) {
	runInstalls(t, installsCase{before: 0, both: 2})
}

// TestTwoInstallsOfTheNextReleaseBothAnswerAndLeaveWhatOneLeaves: the tenant
// records release 1, and both widen it to release 2.
func TestTwoInstallsOfTheNextReleaseBothAnswerAndLeaveWhatOneLeaves(t *testing.T) {
	runInstalls(t, installsCase{before: 1, both: 2})
}

// TestTwoInstallsAtTheNewestReleaseBothAnswerAndWriteNothing: the tenant
// records the newest release already, and neither writes.
func TestTwoInstallsAtTheNewestReleaseBothAnswerAndWriteNothing(t *testing.T) {
	runInstalls(t, installsCase{before: 2, both: 2})
}

// twoDocumentsShapes are the shapes two documents at once are run in: left
// together, on one roster and on two, and held, and staggered; each with a
// control plane and without. Left together, a role the release-1 install
// made was taken as written by the release-2 install, which had planned to
// make it with more, until a role that appears was a sign.
var twoDocumentsShapes = []installsShape{
	{control: true, rosters: "two"},
	{control: false, rosters: "two"},
	{control: true, rosters: "one"},
	{control: false, rosters: "one"},
	{control: true, rosters: "two", met: true},
	{control: false, rosters: "two", met: true},
	{control: true, rosters: "two", met: true, staggered: true},
	{control: false, rosters: "two", met: true, staggered: true},
}

// TestTwoDocumentsAtOnceEndAtTheNewerWithItsMethodsAndNeitherFails: one
// process at a release whose newest is 1 and one at 2, started together in a
// tenant the app was never in, left together, held at each meeting, and
// staggered each way.
// It ends where one install of release 2 alone ends, neither fails, and the
// record is never written lower than it stood.
func TestTwoDocumentsAtOnceEndAtTheNewerWithItsMethodsAndNeitherFails(t *testing.T) {
	for _, sh := range twoDocumentsShapes {
		for _, order := range [][2]int{{1, 2}, {2, 1}} {
			t.Run(fmt.Sprintf("%s, release %d's first", sh, order[0]), func(t *testing.T) {
				ref := pairFor(t, sh)
				ref.alone(t, twoDocument(2))
				want := leftOf(t, ref.own)

				for i := range installsRuns() {
					t.Run(fmt.Sprintf("run %d", i), func(t *testing.T) {
						p := pairFor(t, sh)
						t.Cleanup(func() {
							if !t.Failed() && os.Getenv("ROSTER_TWO_INSTALLS_SAY") == "" {
								return
							}
							for j, tr := range p.traces {
								t.Logf("the install of release %d wrote: %s", order[j], strings.Join(tr.written, ", "))
								t.Logf("the install of release %d was refused: %s", order[j], strings.Join(tr.refused, ", "))
							}
						})
						errs := p.bothOf(t.Context(), [2]cli.AppInstall{twoDocument(order[0]), twoDocument(order[1])})
						require.NoError(t, errs[0], "the install of release %d", order[0])
						require.NoError(t, errs[1], "the install of release %d", order[1])
						require.Equal(t, want, leftOf(t, p.own), "what both left is what release 2 alone leaves")
						for _, tr := range p.traces {
							require.Empty(t, tr.lowered, "the record was written lower than it stood")
						}
					})
				}
			})
		}
	}
}

// soleInstall is one install in a deployment with a control plane, one
// roster, held nowhere, and its trace.
func soleInstall(t *testing.T) (*installsPair, *trace) {
	t.Helper()
	p := pairFor(t, installsShape{control: true, rosters: "one"})

	return p, p.traces[0]
}

// somebodyCalled makes a person of the app's name in `home`, holding a role of
// the tenant's own: somebody's, as an install reads a holder.
func somebodyCalled(t *testing.T, own rstr.Server) []byte {
	t.Helper()
	x := require.New(t)
	ctx := context.WithoutCancel(t.Context())

	at := rstr.TenantRef_builder{Alias: proto.String(twoTenant)}.Build()
	who, err := own.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: twoApp}.Build())
	x.NoError(err)
	staff, err := own.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: at, Alias: "staff", Methods: []string{rstr.MeService_Get_FullMethodName}}.Build())
	x.NoError(err)
	_, err = own.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: staff.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: who.GetId()}.Build(),
	}.Build())
	x.NoError(err)

	return who.GetId()
}

// TestAPersonOfTheAppsNameWhoAppearsBeforeTheHoldersAddRefusesTheInstallAndIsNotLabelled:
// a person called as the app is is made between an install's reading, which
// found nobody of that name, and its `HolderService/Add`. The install is
// refused as it refuses such a person found at its reading, and the person's
// holder carries no `roster.app`: it was labelled the app's, with none of the
// rules a holder found is held to asked.
func TestAPersonOfTheAppsNameWhoAppearsBeforeTheHoldersAddRefusesTheInstallAndIsNotLabelled(t *testing.T) {
	x := require.New(t)

	ref, _ := soleInstall(t)
	somebodyCalled(t, ref.own)
	_, refused := ref.once(t.Context(), twoDocument(2))
	x.Error(refused)

	p, tr := soleInstall(t)
	var who []byte
	tr.hook = func(method string) {
		if method == "HolderService/Add" && who == nil {
			who = somebodyCalled(t, p.own)
		}
	}
	_, err := p.once(t.Context(), twoDocument(2))
	x.Error(err)
	x.Equal(refused.Error(), err.Error(), "refused as a person found at the reading is")
	x.NotNil(who, "nobody appeared")

	got, err := p.own.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
		Ref:    rstr.HolderRef_builder{Id: who}.Build(),
		Select: rstr.HolderSelect_builder{Labels: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	x.NotContains(got.GetLabels(), rstr.LabelApp)
	x.NotContains(got.GetLabels(), rstr.LabelAppRelease)
}

// TestAnInstallMadeWholeBetweenAnothersReadingOfTheHolderAndOfItsRolesDoesNotRefuseItTheAppsOwnRole:
// an install reads that nobody is called as the app, and before it reads the
// roles another install of the same document is made whole. The roles it then
// finds are the app's, of a holder it read as not there: what it read has
// moved, and it starts again, rather than refusing the app its own role as
// one that is not the app's. Both answer, what is left is what one leaves, and
// the record was never written lower than it stood.
func TestAnInstallMadeWholeBetweenAnothersReadingOfTheHolderAndOfItsRolesDoesNotRefuseItTheAppsOwnRole(t *testing.T) {
	x := require.New(t)

	ref, _ := soleInstall(t)
	ref.alone(t, twoDocument(2))
	want := leftOf(t, ref.own)

	p, tr := soleInstall(t)
	ran := false
	var beside error
	tr.hook = func(method string) {
		// The first role read is the reading's first after the holder's;
		// the install run here hears its own calls, and is let through.
		if method != "RoleService/Get" || ran {
			return
		}
		ran = true
		_, beside = p.install[0](context.WithoutCancel(t.Context()), twoDocument(2))
	}
	_, err := p.once(t.Context(), twoDocument(2))
	x.True(ran, "no install was made beside it")
	x.NoError(beside, "the install made whole beside it")
	x.NoError(err, "the install whose reading it moved")
	x.Equal("as one leaves", diffLeft(want, leftOf(t, p.own)))
	x.Empty(tr.lowered, "the record was written lower than it stood")
}

// TestARoleOfAShippedNameThatIsNotTheAppsIsRefusedAtTheFirstAttempt: a role
// of roster's own called as the document's first shipped role, in a tenant the
// app was never in. The holder is as the install read it -- nobody -- so the
// role is somebody else's, and the install is refused in the words it always
// was, at its first attempt: the holder read again on the way to the refusal
// is no sign, and it does not start again.
func TestARoleOfAShippedNameThatIsNotTheAppsIsRefusedAtTheFirstAttempt(t *testing.T) {
	x := require.New(t)

	p, tr := soleInstall(t)
	in := twoDocument(2)
	first := slices.Sorted(maps.Keys(twoReleases[0].Roles))[0]
	_, err := p.own.Role().Add(t.Context(), rstr.RoleAddRequest_builder{
		Tenant:  rstr.TenantRef_builder{Alias: proto.String(twoTenant)}.Build(),
		Alias:   first,
		Methods: []string{rstr.MeService_Get_FullMethodName},
	}.Build())
	x.NoError(err)

	// One attempt reads three roles by their names -- the app's, roster's for
	// an app, the app's own -- none there, then the shipped role by its name
	// and whole: five. A second attempt would read them again.
	reads := 0
	tr.hook = func(method string) {
		if method == "RoleService/Get" {
			reads++
		}
	}
	_, err = p.once(t.Context(), in)
	x.EqualError(err, fmt.Sprintf("%s already has a role %s, and it is not @%s/%s's", twoTenant, first, twoTenant, twoApp))
	x.Equal(5, reads, "one attempt reads a role five times here: ten is a second attempt, and another number is a reading that changed")
}

// TestAnInstallWhoseRecordIsMovedUnderItAtEveryAttemptIsAbortedAfterEightHavingLoweredNothing:
// the tenant records release 1, and at each patch of the app's holder another
// writer moves the record first -- to 0 where it read 1, to 1 where it read 0
// -- so every attempt finds it at neither what it knew nor what it writes.
// After eight the install is refused `Aborted`, and none of its patches wrote
// the record lower than it stood.
func TestAnInstallWhoseRecordIsMovedUnderItAtEveryAttemptIsAbortedAfterEightHavingLoweredNothing(t *testing.T) {
	x := require.New(t)

	p, tr := soleInstall(t)
	p.alone(t, twoDocument(1))

	moves := 0
	tr.hook = func(method string) {
		if method != "HolderService/Patch" {
			return
		}
		ctx := context.WithoutCancel(t.Context())
		ref := rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Alias: proto.String(twoApp), Tenant: rstr.TenantRef_builder{Alias: proto.String(twoTenant)}.Build(),
		}.Build()}.Build()
		h, err := p.own.Holder().Get(ctx, rstr.HolderGetRequest_builder{
			Ref: ref, Select: rstr.HolderSelect_builder{Labels: proto.Bool(true), DateUpdated: proto.Bool(true)}.Build(),
		}.Build())
		x.NoError(err)
		labels := maps.Clone(h.GetLabels())
		labels[rstr.LabelAppRelease] = map[string]string{"0": "1", "1": "0"}[labels[rstr.LabelAppRelease]]
		_, err = p.own.Holder().Patch(ctx, rstr.HolderPatchRequest_builder{
			Ref: rstr.HolderRef_builder{Id: h.GetId()}.Build(), Labels: labels, DateUpdated: h.GetDateUpdated(),
		}.Build())
		x.NoError(err)
		moves++
	}

	_, err := p.once(t.Context(), twoDocument(2))
	x.Equal(codes.Aborted, status.Code(err), "%v", err)
	x.Equal(8, moves, "one move for each attempt")
	x.Empty(tr.lowered)
}

// TestTwoInstallsOfTheFlagsWayAtOnceWithAControlPlaneBothAnswer: the flags'
// way, with a control plane, two at once in each shape: neither fails, and
// what is left is what one leaves.
func TestTwoInstallsOfTheFlagsWayAtOnceWithAControlPlaneBothAnswer(t *testing.T) {
	in := cli.AppInstall{
		Name:       twoApp,
		Tenant:     twoTenant,
		Allow:      twoReleases[0].Allow,
		Serves:     twoReleases[0].Serves,
		Administer: []string{"admin"},
	}
	for _, sh := range installsShapes {
		if !sh.control {
			continue
		}
		t.Run(sh.String(), func(t *testing.T) {
			ref := pairFor(t, sh)
			ref.alone(t, in)
			want := leftOf(t, ref.own)

			for i := range installsRuns() {
				t.Run(fmt.Sprintf("run %d", i), func(t *testing.T) {
					p := pairFor(t, sh)
					errs := p.both(t.Context(), in)
					require.NoError(t, errs[0], "the first install")
					require.NoError(t, errs[1], "the second install")
					require.Equal(t, want, leftOf(t, p.own), "what both left is what one leaves")
				})
			}
		})
	}
}
