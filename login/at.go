package login

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
)

// Which tenant a flow is about, and where that comes from.
//
// # It is the domain, and which domain took finding
//
// Not the one the browser arrived at. Hydra has **one** `urls.login` for the
// whole issuer, so every flow lands on this app under one name and the arrival
// host says nothing about anybody. `Config.Base` has said so all along -- *Hydra
// sends every browser here under one name.*
//
// The domain that does say is the **redirect** the authorization request named:
//
//	1. contoso.app.example          the product, which is contoso's
//	2. hydra.example/oauth2/auth?client_id=product
//	                              &redirect_uri=https://contoso.app.example/callback
//	3. login.example/login?login_challenge=…       always this host
//	4. Hydra, asked about the challenge, answers with `request_url` -- step 2,
//	   whole -- and `redirect_uri` is in it
//
// So the host at step 1 reaches this app at step 4, and `FrontService.WhoseHost`
// turns it into a tenant. Which means a tenant is served because it registered a
// `Host` row, and not because a roster operator wrote it into this app's
// configuration.
//
// # What it replaces, and why that had to go
//
// The OAuth **client**, through a map of client to tenant. It works and it does
// not scale: one product serving a hundred tenants is one client, so the
// discriminator forced a client per tenant -- a Hydra registration per customer,
// for a fact roster already holds.
//
// # Can a browser lie about it
//
// Only within the set its client registered; Hydra refuses a `redirect_uri` that
// is not one of them, before any of this. So the question is what picking
// another tenant's registered redirect buys, and the answer is **nothing**: the
// password is then checked against that tenant's holders, whose passwords this
// person does not have -- and that tenant's own front door is public anyway, so
// there was never anything to reach that could not be reached.
//
// It is worth saying because it looks like the thing `auth.proto` refuses a
// tenant field for. That refusal is about a caller **holding a key**, which can
// reach a port it could not reach a front door through; here the caller is an
// anonymous browser and both doors are public, so there is no asymmetry to
// exploit. The lockout and `grpcx.Limit` count against the named tenant either
// way, reachable directly too.
//
// What is left is one narrow case: a tenant whose product is **not** public
// sharing an OAuth client with one that is. That is registration hygiene, and
// `roster login doctor` says of a client whose redirects are several tenants'
// that it is one -- and fails no run for it, because it is the registration
// the section above took the tenant off the client for. Each of its flows is
// about the tenant whose redirect it named. What that leaves to the product is
// telling its tenants apart, which a token does not do for it.

// remembered is how long what a name resolved to is believed before it is asked
// about again.
//
// A minute, which is what the account app keeps a name for (`App.tenantOf`)
// and what `docs/usage/rules.md` says of a front door: it may go on answering
// for a name it resolved for up to a minute.
//
// # Why there is one at all
//
// There was none, and what was kept was three facts that each change: which
// tenant a name is, and that tenant's alias and its name. A name that moved to
// another tenant went on being the first one's here, so its new tenant's
// people were refused with the right password. A tenant renamed was drawn
// under its old name. And an alias changed was every password sign-in of that
// tenant answered 401 -- a sign-in is addressed by the alias -- until the
// process was restarted.
const remembered = time.Minute

// hosts is what a name resolved to, for [remembered] after it was asked.
//
// A cache and not state: every entry can be recomputed from two reads, so
// dropping the whole thing costs round trips and nothing else. Nothing negative
// is kept, so a `Host` row written a moment ago is honoured on the next attempt
// rather than after a minute. And an entry that has run out is not refreshed in
// place but resolved again from the name, both reads: the tenant, its alias and
// what it is called are each read afresh.
type hosts struct {
	mu sync.RWMutex
	at map[string]*tenant

	// until is when each entry of `at` stops being believed.
	until map[string]time.Time
}

func (h *hosts) get(name string, now time.Time) (*tenant, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	o, ok := h.at[name]

	return o, ok && now.Before(h.until[name])
}

func (h *hosts) put(name string, o *tenant, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.until == nil {
		h.until = map[string]time.Time{}
	}
	h.at[name] = o
	h.until[name] = now.Add(remembered)
}

// now is the clock an entry of [hosts] is aged by.
func (a *App) now() time.Time {
	if a.c.Now != nil {
		return a.c.Now()
	}

	return time.Now()
}

// at is the tenant that claims a name.
//
// Two reads, and only the first goes out as the deployment key with **no**
// `roster-at`, which is the one place in this app that is deliberate rather
// than incidental: it is the read that decides what the narrowing will be, so
// it cannot be narrowed by it. That is what an `rk_` is for, and `keys.At` says
// so from the other side. Where the deployment said which tenants this app
// serves ([Config.Tenants]) it is asked as the nominee in each of those
// instead ([App.whoseHost]), and the narrowing is decided by which of them
// claims the name.
//
// The second is narrowed by the name the first was asked about. It used not to
// be, on the reading that it too comes before the narrowing -- and it does not:
// once the name has answered with a tenant, the name is what narrows. Sent
// unnarrowed, it needed `TenantService/Get` on the key itself, and a key that
// holds that as itself reads any tenant's whole row, by identifier or by alias,
// whether this app fronts it or not. As the holder the tenant nominated it
// reads that tenant's row, which is the only one this needs
// (`cli.LoginResolving`).
func (a *App) at(ctx context.Context, name string) (*tenant, error) {
	if name == "" {
		return nil, fmt.Errorf("login: nothing in this flow says which name it is about")
	}
	if o, ok := a.known.get(name, a.now()); ok {
		return o, nil
	}

	res, err := a.whoseHost(ctx, name)
	if err != nil {
		// Unchanged, `NotFound` and all: a name nothing claims is a deployment
		// that has not written a `Host` row, and `broken` is what a browser is
		// told either way.
		return nil, fmt.Errorf("login: no tenant answers at %q: %w", name, err)
	}

	id, err := pdid.From(res.GetTenant())
	if err != nil {
		return nil, err
	}

	v, err := a.roster.Tenant().Get(withAt(ctx, name), rstr.TenantGetRequest_builder{
		Ref: rstr.TenantRef_builder{Id: id.Bytes()}.Build(),
		// The alias as well as the name, and the alias is the one that is
		// load-bearing: it is what `arrives` names a tenant by when it enrols
		// somebody, and a `Select` that asked for the name alone answered an
		// empty one -- which reached `Tenant not found` two hops later, on a
		// tenant that is plainly there. The old shape read the alias off the
		// configuration's map key and so never asked for it.
		//
		// And its config, for the one setting the form asks before anybody is
		// looked for (`routed_only`, `frontdoor.Config.Routed`): in this read,
		// so that a tenant that has not said it costs no read of its own.
		Select: rstr.TenantSelect_builder{Alias: proto.Bool(true), Name: proto.Bool(true), Config: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil {
		// A tenant that claimed the name and nominated nobody for this app's
		// key, or whose nominee may not read it: `roster login provision`
		// writes both at the next start.
		return nil, fmt.Errorf("login: %q is %s and this key cannot read it as the holder that tenant nominated: %w", name, id, err)
	}

	alias := v.GetAlias()
	who := &tenant{id: id, alias: alias, name: v.GetName(), at: name, routedOnly: v.GetConfig().GetRoutedOnly()}
	if who.name == "" {
		who.name = alias
	}
	a.known.put(name, who, a.now())

	return who, nil
}

// whoseHost is `FrontService.WhoseHost` about a name: as the key itself, or,
// where [Config.Tenants] is said, as the nominee in each of those tenants in
// turn until one claims it.
//
// roster answers a caller held by a tenant about that tenant's names and no
// other's, and a name is one tenant's, so at most one claims it and the order
// decides nothing but how many are asked. A name none of them claims is
// `NotFound`, as one nobody claims is to the key. A tenant that refuses the
// question -- it nominated nobody for this key, or its nominee's role does not
// name the method -- is passed over, so that one tenant's mistake is not every
// tenant's sign-in; its refusal is what is answered if no other claims the
// name, so that the log says what to put right.
func (a *App) whoseHost(ctx context.Context, name string) (*rstr.FrontWhoseHostResponse, error) {
	req := rstr.FrontWhoseHostRequest_builder{Host: name}.Build()
	if len(a.c.Tenants) == 0 {
		return a.front.WhoseHost(ctx, req)
	}

	var refused error
	for _, alias := range a.c.Tenants {
		res, err := a.front.WhoseHost(withAt(ctx, front.AtTenant(alias)), req)
		if err == nil {
			return res, nil
		}
		if status.Code(err) != codes.NotFound && refused == nil {
			refused = fmt.Errorf("%s: %w", alias, err)
		}
	}
	if refused != nil {
		return nil, refused
	}

	return nil, status.Error(codes.NotFound, "Host not found")
}

// arrivedAt is the name a flow is about, from the authorization request or from
// the client that made it.
//
// `request_url` is the whole of step 2 above, so the ordinary answer is the
// `redirect_uri` in it. It can be absent and legitimately so: RFC 6749 §3.1.2.3
// makes the parameter optional for a client that registered exactly one, and
// Hydra then uses the registered one without writing it into the URL it
// recorded. The device grant has no redirect at all.
//
// So the fallback is the client's own registration, and the condition on it is
// **one tenant**. Each host of its redirects that is not a loopback address is
// asked about, in the order registered: a name nobody has is passed by, and
// the first a tenant has is the answer -- unless a later one is another
// tenant's, which is a flow with two answers and not something to pick
// between, refused naming the two. Several names of one tenant are one answer,
// which is the client of a product served at a name per tenant
// (`login.callbacks`) with one tenant in it; and a name a tenant has let go of
// stays registered, since nothing takes a callback away, and is passed by. A
// roster that did not answer is an error and not a name nobody has. Under
// `login.tenants` a name of a tenant this door does not serve is nobody's, so
// this door signs nobody in to it. `roster login doctor` counts tenants the
// same way, and is where a deployment finds out before somebody tries to sign
// in.
//
// # A command line's redirect is no answer
//
// A [loopback] redirect -- `http://127.0.0.1:<port>/callback`, where a command
// line signing somebody in through their browser is listening -- is read as a
// request that named none, and the registration answers: the tenant of its
// redirects that are not loopback addresses. It was read as the name
// `127.0.0.1`, which is no tenant's, and a registration with one beside the
// tenant's host was two hosts, which broke the device grant of that client
// too. So a command line is registered with its loopback address **beside**
// the tenant's own host, and a client of loopback addresses alone is about
// nobody.
func (a *App) arrivedAt(ctx context.Context, requested, client string) (string, error) {
	if h := redirectHost(requested); h != "" {
		return h, nil
	}

	v, err := a.admin.registered(ctx, client)
	if err != nil {
		return "", fmt.Errorf("login: %q named no redirect a tenant answers at and its client could not be read: %w", client, err)
	}

	var (
		one       string
		whose     []byte
		hosts     bool
		loopbacks bool
		asked     = map[string]bool{}
	)
	for _, u := range v.Redirects {
		if loopback(u) {
			loopbacks = true

			continue
		}
		h := front.Hostname(hostOf(u))
		if h == "" || asked[h] {
			continue
		}
		asked[h], hosts = true, true

		res, err := a.whoseHost(ctx, h)
		if status.Code(err) == codes.NotFound {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("login: %q named no redirect a tenant answers at, and whose %s is could not be asked: %w", client, h, err)
		}
		switch {
		case one == "":
			one, whose = h, res.GetTenant()
		case !bytes.Equal(whose, res.GetTenant()):
			return "", fmt.Errorf(
				"login: %q named no redirect a tenant answers at, and its client is registered across %s and %s, "+
					"which are two tenants', so which tenant this flow is about has two answers (roster login doctor)",
				client, one, h)
		}
	}
	switch {
	case one != "":
		return one, nil
	case hosts:
		return "", fmt.Errorf("login: %q named no redirect a tenant answers at, and no tenant answers at any of its redirects (roster login doctor)", client)
	case loopbacks:
		return "", fmt.Errorf(
			"login: %q named no redirect a tenant answers at, and its client registered loopback addresses alone; "+
				"a loopback address names no tenant, so register a redirect at the tenant's own host beside them (roster login doctor)",
			client)
	}

	return "", fmt.Errorf("login: %q named no redirect and its client has none registered", client)
}

// redirectHost is the host of the `redirect_uri` in an authorization URL, or
// empty where there is none to read.
//
// Empty for anything malformed as well, deliberately: what follows is the
// fallback above, which asks Hydra rather than this app's parsing. And empty
// for a [loopback] redirect, which says nothing about the tenant.
func redirectHost(requested string) string {
	if requested == "" {
		return ""
	}

	u, err := url.Parse(requested)
	if err != nil {
		return ""
	}

	to := u.Query().Get("redirect_uri")
	if loopback(to) {
		return ""
	}

	return front.Hostname(hostOf(to))
}

// loopback is whether a redirect is a loopback address: `http`, at the IP
// literal `127.0.0.1` or `[::1]`, on any port and with any path.
//
// It is where a command line that signs somebody in through their browser
// sends that browser back, on whatever port it could open (RFC 8252 §7.3), and
// it says nothing about the tenant: it is the same address on every machine and
// in every tenant. So it is never read as a tenant's host, here or in `roster
// login doctor`; a flow that names one is a flow that named no redirect, and a
// registration's answer leaves them out.
//
// The two literals and not `localhost`: RFC 8252 §8.3 tells a native app not to
// use it, and it is a name, which a tenant can claim with a `Host` row like any
// other. Nor the rest of `127.0.0.0/8`, which no command line is told to use.
func loopback(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}

	h := u.Hostname()

	return h == "127.0.0.1" || h == "::1"
}

// hostOf is the host of a URL, without the port, or empty.
func hostOf(raw string) string {
	if raw == "" {
		return ""
	}

	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}

	return u.Host
}
