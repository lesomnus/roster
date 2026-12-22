// Package tenancy is the layer an app writes to call roster as one tenant or
// another: which tenants this instance serves, and a context whose calls roster
// answers as the app's holder in one of them. The key's prefix says how to
// authenticate; roster says which tenants.
//
// # Why it is a package
//
// Because every app beside roster writes it, and five apps outside this
// repository wrote it again, each its own way. Which credential a call goes out
// with and which header names the tenant is the app's shape (`docs/apps.md`),
// and the shape can be read off the key rather than said in configuration:
// [rstr.PrefixDeployment] is one instance answered in each tenant that
// nominated it, [rstr.PrefixTenant] is a tenant's own key. Business logic says
// *as this tenant* and nothing more.
//
// `ldap serve` is its caller for which tenants it fronts and as whom, read once
// at start ([Tenancy.Serves], [Tenancy.LeftOut], [Tenancy.Bearer]), and writes
// the key onto each call itself. The account app is its caller for which
// tenants it fronts, at start and again by [Tenancy.Bearer] for a tenant it
// does not front yet, and writes the key onto each call itself too.
//
// # The three shapes, by the key's prefix
//
//   - **An `rk_` and no [Config.Tenant]**: one instance, many tenants. The
//     tenants are the key's own nominations, listed by
//     `NominationService/List` asked as the bare key, every page; each one's
//     alias by `TenantService/Get` asked as the app there (`roster-at`),
//     selecting the alias and nothing else.
//   - **An `rk_` and a [Config.Tenant]**: one instance, one tenant. Nothing is
//     listed; the tenant's identifier and alias are read once, by
//     `TenantService/Get` at `roster-at: @<Tenant>`.
//   - **An `rt_`**: the tenant's own key. The tenant is the key's, by
//     `MeService/Get`, and its alias by `TenantService/Get`, once.
//
// And [Config.Keys], several tenants each with an `rt_` of its own: each
// tenant's identifier by `TenantService/Get` by its alias, as its key.
//
// [New] asks roster nothing. What is read is read at the first asking, kept,
// and asked again by need ([ServedTtl], [UnknownRetry]); a read that failed
// keeps nothing of what is served, and is answered for [UnknownRetry] before
// roster is asked again. Each call to roster is bounded by [CallWait].
//
// # What a call goes out with
//
// [Tenancy.Roster] sets the bearer, and for an `rk_` `roster-at` naming the
// tenant by identifier, in the context's outgoing metadata, replacing what it
// carried of the two, as
// `docs/relying-app.md` § *Wiring it* shows: it works on any connection and
// needs no interceptor, and [Dial] injects no credential. [Tenancy.As] is the
// same in the shape `standing.Config.As` and `reach.Config.As` take.
//
// # An app of one tenant
//
// An app whose accounts are in one tenant asks for that tenant, not for a
// list of one: [Tenancy.One] is what [Tenancy.Serves] answers where that is
// exactly one, and [ErrNotServed] saying how many where it is not, and
// [Tenancy.AsOne] is [Tenancy.As] for it, the tenant asked at each call. Two
// apps built on roster each wrote that step around [Tenancy.Serves] (#789).
// It takes no name and compares none: an app whose configuration names its
// tenant compares it with [Tenant.Alias] itself.
//
// # What it does not do
//
// No token for another app. `docs/apps.md` drew one over
// `DelegationService/Exchange`; nothing in this repository but a test calls
// that, and none of the five apps does, so it is left out until something
// calls it.
//
// It imports `rstr`, gRPC and payday's `pdid`, and nothing of the server's:
// it reaches roster over the wire, as the other clients do (`scripts/test.sh`).
package tenancy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	rstr "github.com/lesomnus/roster/rstr"
)

// Config is how an app reaches roster. Exactly one of Key and Keys is set.
type Config struct {
	// Conn is roster's data plane; [Dial] makes one. Required.
	Conn grpc.ClientConnInterface

	// Key is one [rstr.PrefixDeployment] key or one [rstr.PrefixTenant] key,
	// and its prefix is the shape.
	Key string

	// Tenant is, beside a deployment key, the one tenant it is for, by alias
	// or identifier: one instance for one tenant, and nothing listed. Refused
	// beside a tenant key, which is its tenant's already.
	Tenant string

	// Keys is a tenant's alias to its own [rstr.PrefixTenant] key, for several
	// tenants each with a key of its own.
	Keys map[string]string

	// Log is where a tenant left out is said. Nil is `slog.Default()`.
	Log *slog.Logger

	// Now is the clock what is known is aged by. Nil is `time.Now`.
	Now func() time.Time
}

// Tenant is a tenant this instance serves.
type Tenant struct {
	Id pdid.Id

	// Alias is the tenant's alias as of when it was first read, and is not
	// read again while the tenant is served: this is how an app calls roster
	// as itself in a tenant, and not where it reads a tenant's name.
	Alias string

	// Holder is who the app is answered as in the tenant, where the reading
	// that found the tenant says so: a nomination's `acts_as`, taken again at
	// each listing, and `MeService/Get` for a tenant's own key. Zero for a
	// deployment key with [Config.Tenant] and for [Config.Keys], whose
	// readings do not say: a call spent on it there would be one more method
	// every install of every app has to allow, for an answer few apps want.
	// `ldap` wants it, to leave its own holder out of a tenant's people.
	Holder pdid.Id
}

// Left is a tenant a reading left out, and why: its read as the app there
// failed. Tenant is the alias for [Config.Keys] and the identifier for a
// nomination, which is what the reading had of it.
type Left struct {
	Tenant string
	Err    error
}

// ErrNotServed is a tenant this instance does not serve: not among the key's
// nominations, not the tenant it was configured for, not the key's own. A
// fact about the product's shape, which the caller decides what to do with
// (`docs/apps.md` § *One client for all three*).
var ErrNotServed = errors.New("this instance does not serve that tenant")

// ServedTtl is how long the tenants last read are what [Tenancy.Serves]
// answers before it reads them again. A key cannot watch its nominations --
// a watch names rows by reference, and a key's nominations are rows of every
// tenant -- so it lists them again, and a tenant that stopped nominating the
// app is no longer answered within this long.
const ServedTtl = time.Minute

// UnknownRetry is how often, at most, [Tenancy.Roster] asked about a tenant
// not among those known reads them again. A tenant that nominates the app
// after it last read them is found when one of its people arrives, which is
// a call about that tenant; this keeps a run of calls about a tenant that is
// not served -- a crawler at a name, say -- from being a listing each.
//
// It is also how long a read that failed is answered before roster is asked
// again, as `standing.HeldRetry` is for the same reason: while roster cannot
// be reached, every call about a tenant not yet known would otherwise make a
// failing call of its own, one after another.
const UnknownRetry = 5 * time.Second

// CallWait is how long roster has to answer each call this package makes,
// within whatever time the caller's context has. A read holds every other
// caller that wants one behind it, so a roster that takes a call and says
// nothing would otherwise hold them all for as long as the caller's context
// lasts, which is for ever where it has no deadline. The number is
// `standing.HeldWait`'s, for the same reason.
const CallWait = 5 * time.Second

// callWait is [CallWait], which a test makes short.
var callWait = CallWait

// shape is what the configuration's keys say this instance is.
type shape int

const (
	// many is a deployment key and no tenant: the key's nominations.
	many shape = iota
	// one is a deployment key for one tenant.
	one
	// own is a tenant's own key.
	own
	// several is a tenant key per tenant ([Config.Keys]).
	several
)

// shapeOf reads only which of Key, Tenant and Keys is set, and the key's
// prefix; ok is false for a configuration [New] refuses on its shape.
func shapeOf(c Config) (shape, bool) {
	switch {
	case c.Key != "" && len(c.Keys) > 0:
		return 0, false
	case len(c.Keys) > 0:
		return several, c.Tenant == ""
	case strings.HasPrefix(c.Key, rstr.PrefixDeployment):
		if c.Tenant == "" {
			return many, true
		}
		return one, true
	case strings.HasPrefix(c.Key, rstr.PrefixTenant):
		return own, c.Tenant == ""
	default:
		return 0, false
	}
}

// MethodsOf is the methods the layer calls in the shape `c` is, so that an
// install's `--allow` is built from it beside `standing.Methods` and
// `reach.Methods`. It reads only the shape: which of Key, Tenant and Keys is
// set, and the key's prefix. None for a shape [New] refuses.
//
// With a deployment key and no tenant, `NominationService/List` is the key's
// own, asked before any tenant is named, and `TenantService/Get` the app's
// role's in each tenant; with a tenant key both are the key's, and its
// holder's role.
func MethodsOf(c Config) []string {
	s, ok := shapeOf(c)
	if !ok {
		return nil
	}

	switch s {
	case many:
		return []string{rstr.NominationService_List_FullMethodName, rstr.TenantService_Get_FullMethodName}
	case own:
		return []string{rstr.MeService_Get_FullMethodName, rstr.TenantService_Get_FullMethodName}
	default:
		return []string{rstr.TenantService_Get_FullMethodName}
	}
}

// Tenancy is the tenants an app serves at roster, and the calls it makes as
// each.
type Tenancy struct {
	nominations rstr.NominationServiceClient
	tenants     rstr.TenantServiceClient
	me          rstr.MeServiceClient

	shape  shape
	key    string
	tenant string
	keys   map[string]string
	log    *slog.Logger
	now    func() time.Time

	// reading is held while roster is read, so that callers who all find
	// the tenants stale read them once; and leaving, the tenants the reading
	// under way has left out so far, is held by it.
	reading sync.Mutex
	leaving []Left

	// What was last read and when, and the tenants whose read failed and
	// was said, so a tenant left out is said once and not at every reading;
	// and the last read that failed and when, answered until [UnknownRetry]
	// has passed since; and the tenants the last reading left out.
	mu       sync.Mutex
	known    map[pdid.Id]served
	left     []Left
	read     time.Time
	ok       bool
	warned   map[string]bool
	failed   error
	failedAt time.Time
}

// served is a tenant known, with what a call about it goes out with.
type served struct {
	Tenant
	key string
	at  string
}

// New checks what an app said and answers its tenancy. It asks roster
// nothing.
func New(c Config) (*Tenancy, error) {
	switch {
	case c.Conn == nil:
		return nil, errors.New("tenancy: Conn: which roster to ask")
	case c.Key == "" && len(c.Keys) == 0:
		return nil, errors.New("tenancy: Key or Keys: one key, or a tenant key per tenant; none is nobody to call roster as")
	case c.Key != "" && len(c.Keys) > 0:
		return nil, errors.New("tenancy: Key and Keys: one way to call roster, not two")
	case c.Key != "" && !strings.HasPrefix(c.Key, rstr.PrefixDeployment) && !strings.HasPrefix(c.Key, rstr.PrefixTenant):
		// A delegation among them: it is spent beside the key of the app it
		// was given to, in its own header, and is never a bearer on its own.
		return nil, fmt.Errorf("tenancy: Key: a deployment key (%s) or a tenant key (%s), and this is neither; a delegation (%s) is never a bearer on its own",
			rstr.PrefixDeployment, rstr.PrefixTenant, rstr.PrefixDelegation)
	case strings.HasPrefix(c.Key, rstr.PrefixTenant) && c.Tenant != "":
		return nil, errors.New("tenancy: Tenant: a tenant key is its tenant's already, and names no other")
	case len(c.Keys) > 0 && c.Tenant != "":
		return nil, errors.New("tenancy: Tenant: each of Keys is its tenant's already, and names no other")
	}
	for alias, key := range c.Keys {
		switch {
		case alias == "":
			return nil, errors.New("tenancy: Keys: a key for a tenant with no alias")
		case key == "":
			return nil, fmt.Errorf("tenancy: Keys: %q: no key", alias)
		case !strings.HasPrefix(key, rstr.PrefixTenant):
			return nil, fmt.Errorf("tenancy: Keys: %q: a tenant key (%s) each, and this is not one", alias, rstr.PrefixTenant)
		}
	}

	s, _ := shapeOf(c)
	t := &Tenancy{
		nominations: rstr.NewNominationServiceClient(c.Conn),
		tenants:     rstr.NewTenantServiceClient(c.Conn),
		me:          rstr.NewMeServiceClient(c.Conn),

		shape:  s,
		key:    c.Key,
		tenant: c.Tenant,
		keys:   c.Keys,
		log:    c.Log,
		now:    c.Now,
		warned: map[string]bool{},
	}
	if t.log == nil {
		t.log = slog.Default()
	}
	if t.now == nil {
		t.now = time.Now
	}

	return t, nil
}

// Serves is the tenants this instance serves, by alias. What was last read is
// answered where that was within [ServedTtl], and otherwise they are read
// again; in a shape of one tenant they are read once.
func (t *Tenancy) Serves(ctx context.Context) ([]Tenant, error) {
	known, err := t.knowing(ctx, t.stale)
	if err != nil {
		return nil, err
	}

	out := make([]Tenant, 0, len(known))
	for _, v := range known {
		out = append(out, v.Tenant)
	}
	slices.SortFunc(out, func(l, r Tenant) int { return strings.Compare(l.Alias, r.Alias) })

	return out, nil
}

// LeftOut is the tenants the last reading left out, each with why: what
// [Config.Keys] holds a key for and the key cannot read, or a tenant that
// nominated the app and cannot be read as the app there. Empty after a reading
// that left none out, and before any reading. A reading that failed is not
// one: what the one before it left out is answered.
//
// Each is said once at `WARN` as well, as it is left out; this is for a caller
// that decides something on it, as `ldap` refuses to start where a tenant it
// was given a key for is one.
func (t *Tenancy) LeftOut() []Left {
	t.mu.Lock()
	defer t.mu.Unlock()

	return slices.Clone(t.left)
}

// Roster is a context whose calls roster answers as the app's holder in
// `tenant`: the bearer, and for a deployment key `roster-at` naming the
// tenant by identifier, written into its outgoing metadata. A tenant not among
// those known is read again, no more often than [UnknownRetry], and then
// served or [ErrNotServed].
//
// It sets the two, it does not add to them: the context it answers carries
// exactly one `authorization`, the app's for `tenant`, and for a deployment
// key exactly one `roster-at`, that tenant's -- for a tenant's own key none,
// whatever `ctx` carried. Added to a context that carried them already, a
// call would go out with two of each: two `roster-at` that differ roster
// refuses, and of two `authorization` the first is read, so with
// [Config.Keys] a call meant for one tenant would be made with another
// tenant's key. So a context can be handed on and asked again for another
// tenant, as the account app asks for the tenant a mailed link names on a
// request it answered for the host's. Every other key of its outgoing
// metadata is kept as it was -- [rstr.HeaderActing] above all, the person a
// call acts for -- and its incoming metadata is not touched.
func (t *Tenancy) Roster(ctx context.Context, tenant pdid.Id) (context.Context, error) {
	v, err := t.serving(ctx, tenant)
	if err != nil {
		return nil, err
	}

	return v.on(ctx), nil
}

// Bearer is what a call about `tenant` goes out with, for a caller that
// writes it onto a call itself: the key, and the `roster-at` that names the
// tenant, empty for a tenant's own key. It is [Tenancy.Roster] without the
// context -- the same reading for a tenant not known, the same
// [ErrNotServed] -- for a caller whose calls carry a credential by a road of
// their own, as `ldap`'s do, where the binding client's own password travels
// the road the directory's key does.
func (t *Tenancy) Bearer(ctx context.Context, tenant pdid.Id) (key, at string, err error) {
	v, err := t.serving(ctx, tenant)
	if err != nil {
		return "", "", err
	}

	return v.key, v.at, nil
}

// serving is `tenant` as known, read again first where it is not known and
// [UnknownRetry] has passed, or [ErrNotServed].
func (t *Tenancy) serving(ctx context.Context, tenant pdid.Id) (served, error) {
	known, err := t.knowing(ctx, func(now time.Time) bool {
		t.mu.Lock()
		_, ok := t.known[tenant]
		t.mu.Unlock()

		return !ok && t.unknown(now)
	})
	if err != nil {
		return served{}, err
	}

	v, ok := known[tenant]
	if !ok {
		return served{}, ErrNotServed
	}

	return v, nil
}

// As is [Tenancy.Roster] for one tenant, in the shape `standing.Config.As`
// and `reach.Config.As` take.
func (t *Tenancy) As(tenant pdid.Id) func(ctx context.Context) (context.Context, error) {
	return func(ctx context.Context) (context.Context, error) { return t.Roster(ctx, tenant) }
}

// One is the one tenant this instance serves: what [Tenancy.Serves] answers,
// where that is exactly one, for an app whose accounts are in one tenant. It
// is that reading, with its ages: in a shape of one tenant read once, and in a
// shape of many asked again after [ServedTtl], so an instance a second tenant
// comes to nominate stops being answered one.
//
// Where it serves none or several, it is an error that wraps [ErrNotServed]
// and says how many; where the last reading left some out, it says how many
// of those as well, and [Tenancy.LeftOut] says why, so an instance whose one
// tenant could not be read as the app is told apart from one given none. A
// tenant left out is not counted as served and is not refused on: one served
// and one left out is the one served, as [Tenancy.Serves] answers it. A
// reading that failed is that failure, as [Tenancy.Serves] returns it.
//
// # No name is taken and none is compared
//
// An app whose configuration names its tenant compares that name with
// [Tenant.Alias] itself, in a line of its own. [New] already refuses
// [Config.Tenant] beside a tenant's own key, which is its tenant's already;
// a second name held here would be a rule for one caller.
func (t *Tenancy) One(ctx context.Context) (Tenant, error) {
	served, err := t.Serves(ctx)
	if err != nil {
		return Tenant{}, err
	}
	if len(served) == 1 {
		return served[0], nil
	}

	if left := t.LeftOut(); len(left) > 0 {
		return Tenant{}, fmt.Errorf("tenancy: an app of one tenant, and this instance serves %d, its last reading leaving %d out (LeftOut says why): %w",
			len(served), len(left), ErrNotServed)
	}

	return Tenant{}, fmt.Errorf("tenancy: an app of one tenant, and this instance serves %d: %w", len(served), ErrNotServed)
}

// AsOne is [Tenancy.As] for the one tenant, in the shape `standing.Config.As`
// and `reach.Config.As` take. Which tenant that is is asked at each call --
// [Tenancy.One], then [Tenancy.Roster] of it -- and not when AsOne is called,
// so an app hands it to its clients before roster has been reached, and a
// call made while the instance serves none or several is refused as
// [Tenancy.One] refuses.
func (t *Tenancy) AsOne() func(ctx context.Context) (context.Context, error) {
	return func(ctx context.Context) (context.Context, error) {
		v, err := t.One(ctx)
		if err != nil {
			return nil, err
		}

		return t.Roster(ctx, v.Id)
	}
}

// stale is whether [Tenancy.Serves] reads again at `now`.
func (t *Tenancy) stale(now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	switch {
	case !t.ok:
		return true
	case t.shape == one || t.shape == own:
		return false
	default:
		return now.Sub(t.read) >= ServedTtl
	}
}

// unknown is whether a tenant not known is read again for at `now`.
func (t *Tenancy) unknown(now time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	switch {
	case !t.ok:
		return true
	case t.shape == one || t.shape == own:
		return false
	default:
		return now.Sub(t.read) >= UnknownRetry
	}
}

// knowing is the tenants known, read again first where `again` says so -- by
// one caller at a time, each asking `again` once it is its turn, so callers
// that found them stale together read them once. Within [UnknownRetry] of a
// read that failed, its error is the answer and roster is not asked -- but
// for one that ended because its caller's context did, which keeps nothing.
func (t *Tenancy) knowing(ctx context.Context, again func(now time.Time) bool) (map[pdid.Id]served, error) {
	if again(t.now()) {
		t.reading.Lock()
		defer t.reading.Unlock()

		now := t.now()
		if again(now) {
			t.mu.Lock()
			failed, failedAt, was := t.failed, t.failedAt, t.known
			t.mu.Unlock()
			if failed != nil && now.Sub(failedAt) < UnknownRetry {
				return nil, failed
			}

			known, err := t.readAll(ctx, was)
			t.mu.Lock()
			if err != nil {
				// A read ended by the caller's own context ending is the
				// caller's doing, and nobody else is answered with it: it
				// keeps nothing, as `standing` keeps nothing of one.
				if ctx.Err() == nil {
					t.failed, t.failedAt = err, now
				}
				t.mu.Unlock()

				return nil, err
			}
			slices.SortFunc(t.leaving, func(l, r Left) int { return strings.Compare(l.Tenant, r.Tenant) })
			t.known, t.read, t.ok, t.failed, t.left = known, now, true, nil, t.leaving
			t.mu.Unlock()
		}
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	return t.known, nil
}

// readAll reads the tenants served, as the shape says; `known` is what was
// read before.
//
// # Its reads carry nothing of the caller's
//
// They are the app's own questions -- the listing of nominations, a tenant's
// alias, `MeService/Get` -- so each goes out with outgoing metadata that is
// this package's alone: the bearer, and `roster-at` where the read is made in
// a tenant. The caller's context lends its deadline, its cancellation and its
// values, and none of its outgoing metadata: a caller's
// [rstr.HeaderActing] is the person its own call acts for, and carried onto
// these, roster would read the app's own question as a call acting for that
// person -- and refuse it, or answer what that person may see.
func (t *Tenancy) readAll(ctx context.Context, known map[pdid.Id]served) (map[pdid.Id]served, error) {
	ctx = metadata.NewOutgoingContext(ctx, metadata.MD{})
	t.leaving = nil

	switch t.shape {
	case many:
		return t.nominated(ctx, known)
	case one:
		return t.theOne(ctx)
	case own:
		return t.itsOwn(ctx)
	default:
		return t.each(ctx)
	}
}

// nominated is the tenants that nominated the deployment key.
//
// Listed with the key as itself, which roster answers with its own
// nominations and nobody else's (`server/core/nomination.go`): no tenant is
// named before the app knows which there are. A tenant's alias is then read
// **as the app there**, narrowed to that tenant, so a nomination that names a
// holder who may not read their own tenant is found out here rather than at a
// call some business logic makes there.
//
// # One tenant is left out, not the app
//
// Found out, it is said and that tenant is not served. Everything that makes
// the read fail is the tenant's own to do -- suspend the holder it nominated,
// narrow that holder's role -- so failing the listing for it would let one
// tenant's administrator, acting on their own rows, stop the app for every
// other tenant. That was so of the account app once, which shared the
// server's process and crash-looped the deployment.
//
// # A tenant known is not read again
//
// Listed again, a nomination of a tenant among those `known` keeps what was
// read of it, and only one not known is read: the listing is asked every
// [ServedTtl], and a read of every tenant's alias each time would be as many
// calls as tenants, for aliases that did not change. A tenant no longer
// nominated is not in what this answers, and one left out for a failed read
// is not known, so it is read again.
func (t *Tenancy) nominated(ctx context.Context, known map[pdid.Id]served) (map[pdid.Id]served, error) {
	out := map[pdid.Id]served{}
	bare := bearer(ctx, t.key)

	after := ""
	for {
		vs, err := bounded(bare, func(ctx context.Context) (*rstr.NominationListResponse, error) {
			return t.nominations.List(ctx, rstr.NominationListRequest_builder{Size: 100, After: after}.Build())
		})
		if err != nil {
			return nil, refused(err, rstr.NominationService_List_FullMethodName, "this app's key, as itself")
		}

		for _, v := range vs.GetItems() {
			id, err := pdid.From(v.GetTenant().GetId())
			if err != nil {
				return nil, fmt.Errorf("tenancy: a nomination's tenant: %w", err)
			}
			holder, err := pdid.From(v.GetActsAs().GetId())
			if err != nil {
				return nil, fmt.Errorf("tenancy: a nomination's holder: %w", err)
			}
			if s, ok := known[id]; ok {
				// The nomination as it is now: a tenant may name another
				// holder for the app and keep the nomination.
				s.Holder = holder
				out[id] = s
				continue
			}

			s := served{Tenant: Tenant{Id: id, Holder: holder}, key: t.key, at: rstr.AtTenant(id.String())}
			tn, err := t.get(s.on(ctx), rstr.TenantGetRequest_builder{
				Ref:    rstr.TenantRef_builder{Id: id.Bytes()}.Build(),
				Select: rstr.TenantSelect_builder{Alias: proto.Bool(true)}.Build(),
			}.Build())
			if err != nil {
				t.leftOut(id.String(), refused(err, rstr.TenantService_Get_FullMethodName, "the app's role in the tenant"))
				continue
			}
			t.readIt(id.String())

			s.Alias = tn.GetAlias()
			out[id] = s
		}

		if after = vs.GetNext(); after == "" {
			return out, nil
		}
	}
}

// theOne is the one tenant a deployment key is for, named at `roster-at` as
// it was configured, by alias or identifier, and called about afterwards by
// identifier.
func (t *Tenancy) theOne(ctx context.Context) (map[pdid.Id]served, error) {
	ref := rstr.TenantRef_builder{Alias: proto.String(t.tenant)}
	if id, err := pdid.Parse(t.tenant); err == nil {
		ref = rstr.TenantRef_builder{Id: id.Bytes()}
	}

	at := served{key: t.key, at: rstr.AtTenant(t.tenant)}
	tn, err := t.get(at.on(ctx), rstr.TenantGetRequest_builder{
		Ref:    ref.Build(),
		Select: rstr.TenantSelect_builder{Alias: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, refused(err, rstr.TenantService_Get_FullMethodName, fmt.Sprintf("the app's role in %s", t.tenant))
	}
	id, err := pdid.From(tn.GetId())
	if err != nil {
		return nil, fmt.Errorf("tenancy: %s: %w", t.tenant, err)
	}

	return map[pdid.Id]served{id: {Tenant: Tenant{Id: id, Alias: tn.GetAlias()}, key: t.key, at: rstr.AtTenant(id.String())}}, nil
}

// itsOwn is the tenant a tenant key is its own: which it is, by
// `MeService/Get`, and its alias.
func (t *Tenancy) itsOwn(ctx context.Context) (map[pdid.Id]served, error) {
	as := bearer(ctx, t.key)
	me, err := bounded(as, func(ctx context.Context) (*rstr.MeGetResponse, error) {
		return t.me.Get(ctx, rstr.MeGetRequest_builder{}.Build())
	})
	if err != nil {
		return nil, refused(err, rstr.MeService_Get_FullMethodName, "this app's key")
	}
	id, err := pdid.From(me.GetTenant())
	if err != nil {
		return nil, fmt.Errorf("tenancy: the key's tenant: %w", err)
	}
	holder, err := pdid.From(me.GetId())
	if err != nil {
		return nil, fmt.Errorf("tenancy: the key's holder: %w", err)
	}

	tn, err := t.get(as, rstr.TenantGetRequest_builder{
		Ref:    rstr.TenantRef_builder{Id: id.Bytes()}.Build(),
		Select: rstr.TenantSelect_builder{Alias: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, refused(err, rstr.TenantService_Get_FullMethodName, "this app's key, or its holder's role")
	}

	return map[pdid.Id]served{id: {Tenant: Tenant{Id: id, Alias: tn.GetAlias(), Holder: holder}, key: t.key}}, nil
}

// each is the tenants of [Config.Keys], each read by its alias as its own
// key. A tenant whose read fails is said and left out, for the reason
// [Tenancy.nominated] gives.
func (t *Tenancy) each(ctx context.Context) (map[pdid.Id]served, error) {
	out := map[pdid.Id]served{}
	for alias, key := range t.keys {
		tn, err := t.get(bearer(ctx, key), rstr.TenantGetRequest_builder{
			Ref:    rstr.TenantRef_builder{Alias: proto.String(alias)}.Build(),
			Select: rstr.TenantSelect_builder{}.Build(),
		}.Build())
		if err != nil {
			t.leftOut(alias, refused(err, rstr.TenantService_Get_FullMethodName, fmt.Sprintf("the key for %s, or its holder's role", alias)))
			continue
		}
		t.readIt(alias)

		id, err := pdid.From(tn.GetId())
		if err != nil {
			return nil, fmt.Errorf("tenancy: %s: %w", alias, err)
		}
		out[id] = served{Tenant: Tenant{Id: id, Alias: alias}, key: key}
	}

	return out, nil
}

// leftOut is a tenant the reading under way leaves out because its read
// failed ([Tenancy.LeftOut]). It is said once at `WARN`, and again only once it
// was read in between.
func (t *Tenancy) leftOut(tenant string, err error) {
	t.leaving = append(t.leaving, Left{Tenant: tenant, Err: err})

	t.mu.Lock()
	said := t.warned[tenant]
	t.warned[tenant] = true
	t.mu.Unlock()
	if said {
		return
	}

	t.log.Warn("tenancy: a tenant this app is given cannot be read as the app there; not serving it",
		slog.String("tenant", tenant), slog.Any("err", err))
}

// readIt is a tenant read, whose failing is said again from now on.
func (t *Tenancy) readIt(tenant string) {
	t.mu.Lock()
	delete(t.warned, tenant)
	t.mu.Unlock()
}

// get is `TenantService/Get`, bounded.
func (t *Tenancy) get(ctx context.Context, req *rstr.TenantGetRequest) (*rstr.Tenant, error) {
	return bounded(ctx, func(ctx context.Context) (*rstr.Tenant, error) { return t.tenants.Get(ctx, req) })
}

// bounded is a call to roster under [CallWait], or sooner where the caller's
// context ends first.
func bounded[Res any](ctx context.Context, call func(context.Context) (Res, error)) (Res, error) {
	ctx, cancel := context.WithTimeout(ctx, callWait)
	defer cancel()

	return call(ctx)
}

// on is a context whose calls go out as the app's holder in this tenant: its
// key the one bearer, and its `roster-at` the one, or none for a tenant's own
// key.
func (s served) on(ctx context.Context) context.Context {
	return outgoing(ctx, s.key, s.at)
}

// bearer is a context whose calls go out with `key` alone: the one bearer, and
// no `roster-at`.
func bearer(ctx context.Context, key string) context.Context {
	return outgoing(ctx, key, "")
}

// outgoing is `ctx` with its outgoing metadata carrying exactly one
// `authorization`, `key`'s, and exactly one `roster-at`, `at`, or none where
// `at` is empty; every other key of it is kept as it was, `roster-as` above
// all, since in the context [Tenancy.Roster] answers it is the person the
// caller's own call acts for. Keys are compared as gRPC folds them, which
// [metadata.FromOutgoingContext] does, and [metadata.MD.Set] and
// [metadata.MD.Delete] do too. For the layer's own reads `ctx` carries
// nothing by then ([Tenancy.readAll]), so it is the two alone.
func outgoing(ctx context.Context, key, at string) context.Context {
	md, _ := metadata.FromOutgoingContext(ctx)
	if md == nil {
		md = metadata.MD{}
	}

	md.Set("authorization", "Bearer "+key)
	if at == "" {
		md.Delete(rstr.HeaderAt)
	} else {
		md.Set(rstr.HeaderAt, at)
	}

	return metadata.NewOutgoingContext(ctx, md)
}

// refused is a read that failed, said with the method it called; where roster
// refused it, with whose list lacks the method, which is what to allow.
func refused(err error, method, whose string) error {
	if status.Code(err) == codes.PermissionDenied {
		return fmt.Errorf("tenancy: roster refused %s; %s has to allow it: %w", method, whose, err)
	}

	return fmt.Errorf("tenancy: %s: %w", method, err)
}
