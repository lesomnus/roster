// Package bearer is the half of an app that is handed a token: whose it is,
// and what it may do at the app, asked of roster over HTTP with the standard
// library alone.
//
// Two kinds of token arrive in an app's `authorization`, and each leaves the
// app a question only roster answers:
//
//   - a person's key for the app, an `rt_` ([Callers.Key]): whose it is, and
//     what it was narrowed to, which is `TokenService/Introspect`;
//   - an access token of the issuer's, for the app's audience
//     ([Callers.Subject]): whether the person it names is still in good
//     standing, which the signature the app checked does not say.
//
// And of both, what the person may call at the app, `HolderService/Reaches`.
// The answer is a [Caller], and [Caller.May] is what an app's gate asks.
//
// # Both halves, every time
//
// A key says what it was narrowed to, and not what its person holds. The two
// part: a role is taken away and the key still names its methods, and a key
// made at roster's shell is made as wide as whoever made it said. So what
// `Introspect` answers is never what a key may do, and an app that read it so
// let a key do what its person may not. [Caller.May] is one pattern of the
// key's **and** one of the person's, each covering the method on its own.
//
// # Why it is a package, and why it is not `standing` and `reach`
//
// `standing`'s reason, D22's: the half that is the same in every app, written
// once by the repository that knows what the answers mean. `standing` and
// `reach` are that half for an app that speaks gRPC, and dear to one that does
// not: `rstr` registers every message roster has when a program starts, so the
// linker can drop none of them, and darak's 11 MB were 20 MB with the three
// calls it needed. These are those three calls as JSON, on roster's HTTP
// listener (`server.http`, with `allow_web`), which serves the same methods
// behind the same gate. An app that dials roster already wants `standing` and
// `reach`, whose stream drops an answer at once.
//
// What it costs is that nothing here is generated, so no compiler says when the
// schema moves. Its tests do: they hold each field read here to the field of
// that name in roster's own descriptors, and ask a roster that is running.
//
// # What it is not
//
// It does not check a signature: whether a token of the issuer's is one, for
// this app and not yet over, is the app's OIDC library's, before
// [Callers.Subject]. It holds no stream, so changes reach an app within
// [Ttl] by default. [KeyCache] can change the time for keys. [Callers.Recheck]
// is for a change the app made itself. It takes no `rd_` and no password.
package bearer

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lesomnus/roster/rstr/wire"
)

// Methods is what an app's role at roster holds for authentication: whose a
// key is (`TokenService/Introspect`, which is payday's, so `/roster.*/*` does
// not name it), what somebody may call (`HolderService/Reaches`), and whether
// they are in good standing (`HolderService/Get`). [Callers.Profile] with
// an email domain needs `/roster.EmailService/List` in addition.
var Methods = []string{introspect, reaches, get}

const (
	introspect = "/payday.TokenService/Introspect"
	reaches    = "/roster.HolderService/Reaches"
	get        = "/roster.HolderService/Get"
	listEmails = "/roster.EmailService/List"
)

const (
	// Ttl is the default lifetime of a key lookup and the time between
	// checks of standing and reach. It matches `standing.HeldTtl`.
	Ttl = 30 * time.Second

	// Retry is the default wait after an unavailable roster.
	Retry = 5 * time.Second

	// Wait is how long roster has to answer one asking, within whatever time
	// the caller has: `standing.HeldWait`.
	Wait = 5 * time.Second
)

var (
	// ErrRefused is a token that is none, and the app's caller is told so: 401.
	//
	// A key that was never one, has ended or run out, is for another app, or
	// whose person is suspended or gone -- which roster answers alike, so that
	// a string somebody found says nothing -- and a subject who is suspended,
	// erased, signed out everywhere since, or nobody.
	ErrRefused = errors.New("the token is refused")

	// ErrUnreachable is a roster that could not be asked: not there, not
	// answering within [Wait], refusing the app itself, or answering what is
	// no answer of roster's. It is a refusal too, since what roster would have
	// said is not known, and it is **not** the caller's doing: 503, and never
	// that their token is bad, which sends them to make another.
	//
	// A tenant that is closed is this: every credential of it is refused, the
	// app's own there among them, so nobody is let in and nothing is said of
	// their token.
	ErrUnreachable = errors.New("roster cannot be asked just now")
)

// SignedOut is the [ErrRefused] of an otherwise active holder whose
// sign-in predates a sign-out everywhere. A browser app can end its local
// session in the same tenant and offer a fresh sign-in.
type SignedOut struct{ Tenant string }

func (*SignedOut) Error() string {
	return ErrRefused.Error() + ": signed out everywhere since it was issued"
}

func (*SignedOut) Unwrap() error { return ErrRefused }

// KeyCache sets how long to keep each kind of key introspection result.
// A nil policy uses the defaults. In an explicit policy each zero duration
// disables caching that result, so &KeyCache{} always asks roster.
// A key's own expiry still applies. Standing and reach have their own clocks.
type KeyCache struct {
	Success time.Duration // roster recognised the key
	Refused time.Duration // roster said the key was unknown
	Retry   time.Duration // roster could not be asked
}

func defaults() KeyCache { return KeyCache{Success: Ttl, Refused: Ttl, Retry: Retry} }

// Effective checks the policy and returns a copy for the life of a handler.
// Both the HTTP and the gRPC readers use this rule.
func (p *KeyCache) Effective() (KeyCache, error) {
	if p == nil {
		return defaults(), nil
	}
	if p.Success < 0 || p.Refused < 0 || p.Retry < 0 {
		return KeyCache{}, errors.New("KeyCache: durations must be zero or positive")
	}
	return *p, nil
}

// Config is what an app says.
type Config struct {
	// At is roster's data plane over HTTP: the address of `server.http`, whose
	// `allow_web` is on. Not the gRPC listener's, and not the account app's.
	At string

	// Key is the app's own: a deployment key (`rk_`), or a key of the tenant's
	// for the app's holder there (`rt_`).
	Key string

	// Tenant is whose people call the app, by alias or identifier: which
	// tenant a deployment key is narrowed to, and required with one. A
	// tenant's own key says its tenant, so it is refused beside one.
	Tenant string

	// Http is what asks. Nil is a client of this package's own. It follows no
	// redirect whichever it is: a call carries the app's key and somebody's
	// token, and both would go where the answer pointed.
	Http *http.Client

	// KeyCache sets the lifetime of key lookups only. Nil uses [Ttl]
	// for successes and refusals, and [Retry] for an unavailable server.
	KeyCache *KeyCache

	// Now is the clock what is kept is aged by. Nil is `time.Now`.
	Now func() time.Time
}

// Caller is who a call came from and what they may do.
type Caller struct {
	// Holder is the person, by the identifier the issuer's `sub` is: what an
	// app keeps its own rows by.
	Holder string

	// Tenant is whose they are.
	Tenant string

	// Credential is which key it was -- the identifier `ApiKeyService` lists
	// and ends it by, and nothing of the token -- for a log, and for an app
	// that ends the key a call came with. Empty from [Callers.Subject].
	Credential string

	// Scope is the app's own word about the key (`ApiKey.scope`), which roster
	// keeps and does not read: **an app that mints keys with one narrows by it
	// here**, since [Caller.May] does not. Empty from [Callers.Subject].
	Scope string

	// SignIn says the key was made by its person signing in, at a terminal
	// (`ApiKey.sign_in`), and not for a script: it ends when they sign out
	// everywhere, and one that names no method is read by an app that has no
	// methods of its own as them. [Caller.May] does not read it, so a key that
	// names nothing may do nothing there. False from [Callers.Subject].
	SignIn bool

	// Expires is when the key ends, zero for one that does not. Zero from
	// [Callers.Subject], whose token says its own.
	Expires time.Time

	// HolderExpires is the exclusive end of the holder's access period
	// at the last check. Zero means the holder has no scheduled end.
	HolderExpires time.Time

	byKey bool     // true only for an introspected key
	key   []string // what the key was narrowed to
	whole bool     // there is no key to narrow them, or it narrows nothing
	holds []string // what the person holds at the app, across the tenant
}

// May says whether the call may be `method`, a method the app serves or a
// permission it declares: whether the person holds it at the app across their
// tenant, and the key they came with names it. No for the zero Caller.
func (c Caller) May(method string) bool {
	return (c.whole || covered(c.key, method)) && covered(c.holds, method)
}

// Callers is an app's callers, by the tokens they came with.
type Callers struct {
	roster   roster
	now      func() time.Time
	keyCache KeyCache

	// What roster answered, and how many times anything kept was dropped,
	// which tells an answer from one given before a drop.
	//
	// A key is kept by the hash of its token, so that a memory read out of the
	// process holds nobody's credential.
	mu       sync.Mutex
	keys     map[[sha256.Size]byte]kept[Caller]
	reach    map[string]kept[reachesResponse]
	standing map[string]kept[standing]
	dropped  uint64
}

// New checks what an app said and answers with its callers. It asks roster
// nothing, so an app starts while roster is down.
func New(c Config) (*Callers, error) {
	at, err := url.Parse(c.At)
	if err != nil || at.Host == "" || (at.Scheme != "http" && at.Scheme != "https") {
		return nil, errors.New("bearer: At: where roster answers over HTTP, as http:// or https:// and a host")
	}

	to := ""
	switch {
	case strings.HasPrefix(c.Key, wire.PrefixDeployment):
		if c.Tenant == "" {
			return nil, errors.New("bearer: Tenant: which tenant the deployment key is narrowed to")
		}
		to = wire.TenantMark + c.Tenant
	case strings.HasPrefix(c.Key, wire.PrefixTenant):
		if c.Tenant != "" {
			return nil, errors.New("bearer: Tenant: a tenant's own key says which tenant it is of")
		}
	default:
		return nil, fmt.Errorf("bearer: Key: the app's own key, which begins %q or %q", wire.PrefixDeployment, wire.PrefixTenant)
	}

	cache, err := c.KeyCache.Effective()
	if err != nil {
		return nil, fmt.Errorf("bearer: %w", err)
	}
	h := &http.Client{}
	if c.Http != nil {
		*h = *c.Http
	}
	h.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	v := &Callers{
		roster:   roster{at: strings.TrimSuffix(at.String(), "/"), key: c.Key, to: to, http: h, wait: wait},
		keyCache: cache,
		now:      c.Now,
		keys:     map[[sha256.Size]byte]kept[Caller]{},
		reach:    map[string]kept[reachesResponse]{},
		standing: map[string]kept[standing]{},
	}
	if v.now == nil {
		v.now = time.Now
	}

	return v, nil
}

// Key is who a person's key for the app stands for: the `rt_` a script sends
// as `authorization: Bearer`, without the word.
//
// Any other string is [ErrRefused] with nothing asked: a key of the
// deployment's is the app's own kind and never a caller's, and a password or a
// token of the issuer's sent here by mistake is not handed on to anybody.
//
// Signing out everywhere ends the keys that are sign-ins ([Caller.SignIn]) and
// no other, which is roster's rule and not this package's: any other key is
// named and ended by name. Such an end lands here as every end of a key does,
// within the lifetime set by [Config.KeyCache].
//
// A kept answer never lets a key past its own end.
func (c *Callers) Key(ctx context.Context, token string) (Caller, error) {
	return c.key(ctx, token, false)
}

// FreshKey checks the key and the holder's current grants without reading
// or filling either cache. Use it before issuing a new credential.
func (c *Callers) FreshKey(ctx context.Context, token string) (Caller, error) {
	return c.key(ctx, token, true)
}

func (c *Callers) key(ctx context.Context, token string, fresh bool) (Caller, error) {
	if !strings.HasPrefix(token, wire.PrefixTenant) {
		return Caller{}, fmt.Errorf("%w: not a person's key, which begins %q", ErrRefused, wire.PrefixTenant)
	}

	read := func() (Caller, error) { return c.roster.introspect(ctx, token) }
	var v Caller
	var err error
	if fresh {
		v, err = read()
	} else {
		v, err = ask(ctx, c, c.keys, sha256.Sum256([]byte(token)), c.keyCache, read)
	}
	if err != nil {
		return Caller{}, err
	}
	if fresh && (!ValidID(v.Holder) || !ValidID(v.Tenant)) {
		return Caller{}, fmt.Errorf("%w: missing holder or tenant", ErrUnreachable)
	}
	if !v.Expires.IsZero() && !c.now().Before(v.Expires) {
		return Caller{}, fmt.Errorf("%w: it ended at %s", ErrRefused, v.Expires.Format(time.RFC3339))
	}

	return c.reaching(ctx, v, fresh)
}

// Subject is who an access token of the issuer's names, by the `sub` and the
// time it was issued (`iat`), once the app has checked the token itself: its
// signature, its issuer, its end, and that its audience is the app.
//
// What the signature cannot say is asked here: [ErrRefused] is somebody
// suspended, erased or signed out everywhere since `issued`, and a subject
// that is no holder of the app's tenant. An `iat` is
// whole seconds, so a token issued in the second of a sign-out is refused with
// the ones before it, and the next one is not. A sign-out alone is also
// reported as [SignedOut].
//
// [Caller.May] then says what the **person** may do. A token that says less --
// its `scope` -- is the app's to hold it to.
func (c *Callers) Subject(ctx context.Context, sub string, issued time.Time) (Caller, error) {
	id, err := parseId(sub)
	if err != nil {
		return Caller{}, fmt.Errorf("%w: %q is not how roster names somebody", ErrRefused, sub)
	}

	holder := formatId(id)
	v, err := ask(ctx, c, c.standing, holder, defaults(), func() (standing, error) { return c.roster.standing(ctx, id) })
	if err != nil {
		return Caller{}, err
	}
	if !v.active(c.now()) {
		return Caller{}, fmt.Errorf("%w: suspended, outside the access period, erased or their directory closed", ErrRefused)
	}
	if issued.Before(v.invalidated) {
		return Caller{}, &SignedOut{Tenant: v.tenant}
	}

	return c.reaching(ctx, Caller{Holder: holder, Tenant: v.tenant, whole: true}, false)
}

// reaching is `v` with what its person holds at the app.
func (c *Callers) reaching(ctx context.Context, v Caller, fresh bool) (Caller, error) {
	read := func() (reachesResponse, error) { return c.roster.reaches(ctx, v.Holder, "") }
	var holds reachesResponse
	var err error
	if fresh {
		holds, err = read()
	} else {
		holds, err = ask(ctx, c, c.reach, v.Holder, defaults(), read)
	}
	if err != nil {
		return Caller{}, err
	}
	// The holder's window is a separate clock from the key's. Even a
	// cached identity-only key must stop working at the known cutoff.
	// Reaches supplies the window so a key needs no additional Get grant.
	if !wire.InWindow(c.now(), holds.DateStarted, holds.DateExpired) {
		return Caller{}, fmt.Errorf("%w: outside the access period", ErrRefused)
	}
	v.holds = holds.Everywhere
	v.HolderExpires = holds.DateExpired

	return v, nil
}

// Recheck drops what is kept of a person and of every key of theirs, so that
// the next call asks roster: for a change the app made itself, a key it ended
// from its own page.
func (c *Callers) Recheck(holder string) {
	if id, err := parseId(holder); err == nil {
		holder = formatId(id)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.reach, holder)
	delete(c.standing, holder)
	for k, v := range c.keys {
		if v.v.Holder == holder {
			delete(c.keys, k)
		}
	}
	c.dropped++
}

// kept is an answer, and when it was asked for.
type kept[T any] struct {
	v   T
	err error
	at  time.Time
}

// fresh says whether an answer is still believed: a refusal is an answer, and
// a roster that could not be asked is none.
func (v kept[T]) fresh(now time.Time, policy KeyCache) bool {
	// A pre-start Reaches response names no permissions. Ask again
	// at the inclusive start rather than holding that denial for Ttl.
	if r, ok := any(v.v).(reachesResponse); ok && v.at.Before(r.DateStarted) && !now.Before(r.DateStarted) {
		return false
	}
	return now.Sub(v.at) < v.lifetime(policy)
}

func (v kept[T]) lifetime(policy KeyCache) time.Duration {
	switch {
	case v.err == nil:
		return policy.Success
	case errors.Is(v.err, ErrUnreachable):
		return policy.Retry
	case errors.Is(v.err, ErrRefused):
		return policy.Refused
	default:
		return 0
	}
}

// maxKept is how many answers are kept before the ones that say nothing are let
// go of. Anybody may send a string that begins as a key does, and each is an
// answer to keep.
const maxKept = 4096

// ask is what is kept under `k`, or what `from` says now.
//
// A call that ended while roster was asked has asked nothing, and nothing is
// kept of it: that is the caller's doing, and the next call is not refused for
// it. Nor is an answer kept that was given while something was dropped, since
// it may be from before what dropped it ([Callers.Recheck]).
func ask[K comparable, T any](ctx context.Context, c *Callers, m map[K]kept[T], k K, policy KeyCache, from func() (T, error)) (T, error) {
	now := c.now()
	c.mu.Lock()
	v, ok := m[k]
	dropped := c.dropped
	c.mu.Unlock()
	if ok && v.fresh(now, policy) {
		return v.v, v.err
	}

	v = kept[T]{at: now}
	v.v, v.err = from()
	if v.lifetime(policy) == 0 || ctx.Err() != nil {
		return v.v, v.err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dropped != dropped {
		return v.v, v.err
	}
	if len(m) >= maxKept {
		// The ones nobody will ask for again, and then every refusal: what a
		// flood of made-up tokens fills this with, and never an answer about
		// somebody.
		for u, w := range m {
			if !w.fresh(now, policy) || w.err != nil {
				delete(m, u)
			}
		}
	}
	m[k] = v

	return v.v, v.err
}

// covered says whether one of `held` covers `want` on its own: never their
// union, which would stand in for a pattern nobody holds.
func covered(held []string, want string) bool {
	return want != "" && slices.ContainsFunc(held, func(v string) bool { return covers(v, want) })
}

// covers is payday's `frame.Covers`, which a test holds it to: a method is
// three parts, `/package.Service/Method`, and a pattern is the same three with
// any of them `*`, whole; a string of another shape covers itself alone.
func covers(held, want string) bool {
	if held == want {
		return true
	}
	h, ok := parts(held)
	if !ok {
		return false
	}
	w, ok := parts(want)
	if !ok {
		return false
	}
	for i := range h {
		if h[i] != "*" && h[i] != w[i] {
			return false
		}
	}

	return true
}

// parts is a method's package, service and method. The package ends at the last
// dot, since one has dots in it.
func parts(v string) ([3]string, bool) {
	rest, ok := strings.CutPrefix(v, "/")
	if !ok {
		return [3]string{}, false
	}
	full, method, _ := strings.Cut(rest, "/")
	i := strings.LastIndex(full, ".")
	if i <= 0 || i == len(full)-1 || method == "" || strings.Contains(method, "/") {
		return [3]string{}, false
	}

	return [3]string{full[:i], full[i+1:], method}, true
}
