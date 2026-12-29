// Package login is the Login App: the box Hydra hands a `login_challenge` to,
// and the one that answers `acceptLoginRequest{subject}`.
//
// # What it is, in one paragraph
//
// Hydra speaks OIDC and has no user database. It stops mid-flow, redirects the
// browser here, and waits to be told a `subject` -- and choosing that string is
// the problem roster exists for. This app draws the form, asks roster whether
// the secret is somebody's, and hands the `Holder.id` back as the subject. What
// each product then trusts is a token Hydra signed, with a `sub` that is a row
// in roster rather than a provider's own identifier.
//
// # It is a consumer
//
// Like `account/` and `ldap/` it reaches roster **only over the wire**, and
// `scripts/test.sh` holds it to it: this package may not import `internal`,
// `cmd` or `server`. What it does import is `frontdoor` -- the two forms, the
// half session, the delegation held beside the cookie -- and `arrives`, which
// is a `Connection` row turned into a relying party. Both because everything up
// to the last hop is the same sign-in every front door does. The last hop is
// all that differs: `Door.Accept` ends a login in a cookie of its own, and this
// ends it in `acceptLoginRequest`.
//
// # Two ways in, one ending
//
// A password, checked by roster; or an account at a directory, where this app
// is the relying party and roster is deliberately not. They meet at the
// `Holder.id`, which is what Hydra is told either way -- so a person who signs
// in with Entra on Monday and a password on Saturday is one `sub` to every
// product. `provider.go` is the second one, and the only thing about it that is
// not the account app's shape is the redirect: one URL for every tenant,
// because Hydra sends every browser here under one name.
//
// # Which tenant, and where that comes from
//
// Not from the hostname the browser arrived at. `account/` resolves the
// browser's `Host` because it has nothing else, and here that host says
// nothing: Hydra sends every browser to this app under one name. What says it
// arrives with the browser all the same -- the challenge, which Hydra answers
// about over the admin API with the authorization request whole, and the
// **redirect** that request named is at a name a tenant claimed (`at.go`). So
// which tenant a flow belongs to is Hydra's word and a `Host` row of roster's,
// rather than a header the browser wrote or a mapping this app was configured
// with -- and it is re-derived from the challenge on every request, never
// carried in anything the browser holds.
//
// The key follows from it: **one** deployment key (`rk_`) for every tenant,
// and every call about a flow goes out with `roster-at` saying the name that
// flow resolved through, so that roster answers it as the holder that tenant
// nominated for this app. Two calls name no tenant: the one that asks which
// tenant a name is, and the stream that hears every tenant's sign-outs. See
// `docs/login.md`, § *What a front door needs*, for why one key narrowed per
// request is not the wide credential it looks like. A deployment that lists
// the tenants this app serves (`login.tenants`) has those two asked as the
// nominee of each, and no call that names no tenant ([Config.Tenants]).
package login

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/frontdoor"
	"github.com/lesomnus/roster/login/admission"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/tenancy"
)

// Methods is what a delegation this app mints is allowed to do.
//
// One method. This app draws no account screens: what it needs the person for
// is the claims that go in the token, and `Me.Get` answers all of them at once
// -- alias, name, addresses, teams. A delegation narrows to the intersection of
// this and what the person may do, so asking for less than they hold is free
// and asking for more buys nothing.
var Methods = []string{rstr.MeService_Get_FullMethodName}

// Challenge is the query parameter every request in a flow carries.
//
// The same name Hydra redirects with, so the page needs no template: it lands
// on `/login?login_challenge=…` and reads its own URL.
//
// # Why not a cookie
//
// It was one, for half an hour. Hydra's challenge is an opaque string of about
// two kilobytes and a cookie is capped at four, which is close enough that the
// first real flow through `compose.yaml` returned 400 with nothing set. A limit
// that near is not one to design against.
//
// Nothing is lost by carrying it in the open. A challenge is not a secret --
// the browser arrived holding it, in its address bar -- and it is not trusted
// either: what a request may do is decided by looking it up **at Hydra**, and a
// browser that sends a different valid one gets that flow rather than this
// one's. The tenant is never the browser's word in either shape.
const Challenge = "login_challenge"

// consentChallenge is the second one Hydra redirects with.
const consentChallenge = "consent_challenge"

// logoutChallenge is the third.
const logoutChallenge = "logout_challenge"

// Config is what a deployment has to say.
type Config struct {
	// Admission maps Hydra clients to permissions at this app for the
	// selected tenants and holders. Omitted, it changes no sign-in.
	Admission []admission.Policy

	// Roster is where the data plane speaks gRPC.
	Roster string

	// Insecure dials roster without TLS.
	Insecure bool

	// Hydra is its admin API, e.g. `http://hydra:4445`. Private by
	// construction: anybody who reaches it can sign anybody in as anybody.
	Hydra string

	// HydraHeader is sent with every admin call, for a deployment that put a
	// proxy in front of that port. Its arrangement, not this app's.
	HydraHeader http.Header

	// Sessions is this app's own, holding one browser between the first form
	// and the consent screen. It is not the login: what a product ends up with
	// is Hydra's, and this one is closed as soon as the flow finishes.
	Sessions *authsession.Sessions

	// Key is the **one** credential this instance holds, and a deployment key
	// (`rk_`).
	//
	// It was one `rt_` per tenant, in a map keyed by alias, and the tenant a
	// flow belonged to was read off the OAuth client so that the right key
	// could be picked. Two things per tenant for a roster operator to write, and
	// one of them a secret to distribute and rotate.
	//
	// # An `rk_` used to be refused here, and what changed
	//
	// `docs/login.md` argued against it: an `rk_` resolves to a frame with no
	// tenant, the policy hands it `frame.Everything`, and what keeps contoso's
	// request out of fabrikam's rows is this app's own code. That objection was
	// right and is answered rather than waived -- a `Nomination` names the
	// holder a tenant nominates for this app's key, so every call goes out with
	// `roster-at` and is answered as that holder, in that tenant, with their
	// bindings and nothing wider (`server/keys/at.go`, #43, #73).
	//
	// So the wall is still what separates tenants. What differs is that it is
	// applied per **request** rather than per process, and that adding a tenant
	// is a `Host` row rather than a key.
	//
	// Two calls go out without `roster-at`, and they are the two that have to:
	// the one that asks which tenant a name is, since its answer is what the
	// rest are narrowed by (`at.go`), and [App.Watch], which hears every tenant
	// -- which is what an `rk_` is for.
	//
	// Where [Config.Tenants] names tenants, those two go out narrowed as well,
	// and no call goes out naming none.
	Key string

	// Tenants is the tenants this app serves, by alias, and empty is every
	// tenant that nominated its key (`login.tenants`).
	//
	// Said, it serves those and asks about no other. Which tenant claims a
	// name is asked as its nominee in each, `roster-at: @<alias>`, in this
	// order, and the first that claims it is the flow's: a name is one
	// tenant's, and roster answers a caller held by a tenant about that
	// tenant's names alone (`server/front`), so at most one does. A name none
	// of them claims is refused as a name nobody claims is. Sign-outs are
	// heard on one stream a tenant, each as the nominee there. And a call
	// that names no tenant is not sent at all ([errNoTenant]): the key holds
	// nothing of its own, so it would be refused anyway, and what is not sent
	// is answered about nobody.
	//
	// It is for a door outside -- a second Login App and a second Hydra on the
	// internet for a tenant of outsiders alone, installed in that tenant as an
	// app (`docs/login.md`, *A door for some tenants only*) -- so that a
	// break-in of it reaches that tenant and learns nothing of the others: not
	// which tenant claims a name, and not whose sessions end.
	Tenants []string

	// Limit is how many tries one address may make here, and where the
	// address is read (`login.limit.address`). Unset, nothing is counted.
	//
	// What is counted is [limited]'s routes: the tries at a secret, and at a
	// provider's round trip. `frontdoor/limit.go`
	// says why by address, and why the address is the deployment's to say.
	Limit frontdoor.AddressLimit

	// Now checks account windows and ages name lookups. Nil is time.Now.
	Now func() time.Time

	// Refused is how long a sync stream roster refused is left before it is
	// asked for again ([App.Watch]). Zero is ten minutes, which is what every
	// deployment gets: nothing under `login:` writes this.
	Refused time.Duration

	// Remember is how long Hydra should skip the form, and the consent screen,
	// for a browser that has already been through them. Zero asks every time.
	// A positive duration must be at least a second, Hydra's unit.
	//
	// Zero also keeps no way a browser came in: every flow is asked, so the
	// page is drawn whatever connection somebody signed in through last, and
	// nothing of it is written or read (`lastway.go`).
	//
	// It is this app's own session's clock as well, and a little more
	// ([outlast]): every flow Hydra answers without a form reads the claims with
	// that session, so it has to be there for the last of them.
	Remember time.Duration

	// Consent is whether the consent hop draws a screen; see [Consent].
	Consent Consent

	// Base is this app's public origin, the one every provider's redirect is
	// under: `https://login.example.com`, and each connection registered there
	// as `https://login.example.com/callback/<tenant>/<connection>`. Empty
	// derives it from each request, which suits a development deployment and
	// nothing else, since a provider will only send a browser back to a URL it
	// was told about.
	//
	// One for the whole app, not one per tenant: Hydra sends every browser
	// here under one name. Which flow a callback belongs to comes from the
	// state, and the URL only has to name the connection that flow went to.
	Base *url.URL

	// Secret turns a `Connection.secret_ref` into the client secret it names.
	// Nil is [account.EnvSecret]'s vocabulary, wired by the command.
	Secret func(ref string) (string, error)

	// Enrol is what happens to somebody a provider vouches for and roster has
	// never seen. Nil is [arrives.Invited]: nobody.
	Enrol arrives.Enrol

	// SlackAPI is where Slack's Web API is, for a tenant that fills its
	// profiles from Slack; empty is Slack's own ([arrives.Providers.SlackAPI]).
	// Whether a tenant fills at all, and from where, is the tenant's own
	// setting (`TenantProfile`), read at each sign-in.
	SlackAPI string

	// GitHub is the issuer that is GitHub's sign-in rather than an OpenID
	// provider's; empty is github.com's own ([arrives.Providers.GitHub]).
	GitHub string

	// Microsoft is the origin whose tokens' `xms_edov` is Microsoft's word;
	// empty is Microsoft's own clouds ([arrives.Providers.Microsoft]).
	Microsoft string

	// Google is the origin of Google's sign-in, which is asked for `auth_time`
	// the way Google documents it; empty is Google's own
	// ([arrives.Providers.Google]).
	Google string

	// PrivateHosts is the hosts off the internet a tenant's provider may be
	// at, which is the deployment's to say and is none unless it does
	// ([arrives.Providers.PrivateHosts]): a provider is otherwise asked only
	// at an address on the internet.
	PrivateHosts arrives.PrivateHosts

	// InsecureCookie drops `Secure` from the cookies this app sets itself, for
	// a page served over plain http in development. It is the same setting
	// `Sessions` is built with and is here because this app sets two kinds of
	// cookie of its own -- the state of a provider's round trip, one a trip
	// ([App.trips]), and the way a browser came in last, one a tenant
	// ([App.last]) -- and those are not `authsession`'s to mark. A deployment fact and not a
	// guess from the request, for the reason `account.Config.InsecureCookie`
	// gives.
	//
	// The comment here said this app sets no cookie of its own, from before it
	// had a provider's round trip to bind a browser to.
	InsecureCookie bool

	// Callbacks is which of the deployment's names each OAuth client is
	// served at, and its callbacks there, which [App.Callbacks] adds to the
	// client's registration at the issuer (`login.callbacks`). Empty adds
	// nothing.
	Callbacks []Callback

	// Mend is how often [App.Callbacks] reads each client's registration and
	// puts back what it should list. Zero is ten seconds, which is what every
	// deployment gets: nothing under `login:` writes this.
	Mend time.Duration

	// Page is the sign-in page, when a deployment serves its own rather than
	// the one embedded here. What it may not leave out is the last hop --
	// `POST /accept` -- because that is the half no other front door has.
	Page http.Handler
}

// Consent is what happens at the consent hop.
type Consent int

const (
	// Skip grants what the client asked for and draws nothing. The default, and
	// right for the clients this app can have: every one of them was registered
	// by this deployment for one of its own tenants.
	//
	// For a browser one of those clients sent here. A device's flow is drawn a
	// screen under either mode ([App.consent]): what brings a browser to it is
	// a code, and nothing before the consent can say whose device it is.
	Skip Consent = iota

	// Ask draws a screen and grants nothing until somebody says so.
	Ask
)

// ParseConsent is [Consent] as a deployment writes it.
func ParseConsent(v string) (Consent, error) {
	switch v {
	case "", "skip":
		return Skip, nil
	case "ask":
		return Ask, nil
	}

	return Skip, fmt.Errorf("%q is not one of skip, ask", v)
}

// App is the Login App.
type App struct {
	c    Config
	conn *grpc.ClientConn

	roster rstr.Client
	me     rstr.MeServiceClient
	sync   rstr.SyncServiceClient

	// vouch is the door's own client, and asked by this app itself for one
	// thing: a code of somebody already signed in, asked again (`amr.go`).
	vouch rstr.VouchServiceClient

	// front is the one read that happens before anybody is narrowed: which
	// tenant claims a name. It is the unwalled server's, which is the whole
	// argument `server/front` makes about itself.
	front rstr.FrontServiceClient
	door  *frontdoor.Door
	admin admin

	// outs is who roster's stream has said stopped being good, and whom Hydra
	// is still to be told to forget. This process's, from when it starts
	// (`login/sync.go`).
	outs *signOuts

	admission admission.Rules
	rechecks  chan admissionCheck

	// arrives is the relying-party half, shared with the account app: the
	// `Connection` rows, the discovery, the exchange and the enrolment.
	arrives *arrives.Providers

	// limit counts [limited]'s routes by the address they come from, or is
	// nil where [Config.Limit] says nothing.
	limit *frontdoor.Limiter

	// flows is every round trip to a provider started and not yet finished.
	flows *arrives.States[flow]

	// known is what a name resolved to, so that a flow costs one round trip to
	// roster rather than two per hop.
	//
	// Keyed on the **host**, which is what is read off the authorization
	// request, and holding what the two reads answered: which tenant claims
	// that name, and what it is called. Both are facts a deployment changes
	// rarely and a flow reads several times -- the sign-in page, the accept, the
	// consent -- so this is a cache and not state: dropping it costs round trips
	// and nothing else.
	//
	// What it deliberately does not hold is a **negative**: a name nothing
	// claims is refused and not remembered, so the `Host` row a tenant has just
	// written works on their next attempt rather than after a restart.
	known *hosts

	// renamed says the deployment's names may have changed: the stream said
	// so, or came back ([App.Callbacks]).
	renamed chan struct{}
}

// tenant is one customer, as a flow found them.
//
// No key on it, unlike the version this replaces: the credential is the app's
// one `rk_` and `at` is what narrows it -- the name whose `Host` row nominated
// the holder this call is answered as.
type tenant struct {
	id    pdid.Id
	alias string
	name  string
	at    string

	// routedOnly is whether the tenant says its domains' people sign in
	// through their domain's connection only (`TenantConfig.routed_only`),
	// read with the rest of this in `at` and believed as long: what the form
	// asks before anybody is looked for, at no read of its own.
	routedOnly bool
}

// New dials roster once and resolves each key to its tenant, so a key that
// cannot see the tenant it is for is refused at start rather than at
// somebody's first sign-in.
func New(ctx context.Context, c Config) (*App, error) {
	switch {
	case c.Roster == "":
		return nil, errors.New("login: Roster: where the data plane speaks gRPC")
	case c.Hydra == "":
		return nil, errors.New("login: Hydra: where its admin API answers")
	case c.Sessions == nil:
		return nil, errors.New("login: Sessions: the cookie is the app's, so the app makes it")
	case c.Key == "":
		return nil, errors.New("login: Key: the one deployment key this app holds; none is nobody to be")
	case c.Remember != 0 && c.Remember < time.Second:
		return nil, fmt.Errorf("login: Remember: use zero or at least 1s, got %s", c.Remember)
	case c.Refused < 0:
		// Refused rather than read as the default, as `standing.New` does: a
		// duration whose sign came out wrong is not one to guess at.
		return nil, errors.New("login: Refused: a wait cannot be over before it begins")
	}
	rules, err := admission.Compile(c.Admission)
	if err != nil {
		return nil, err
	}
	limit, err := frontdoor.NewLimiter(c.Limit)
	if err != nil {
		return nil, fmt.Errorf("login: Limit: %w", err)
	}

	// **Not** a check that the key is an `rk_`, which is a real mistake and is
	// refused one package out (`cli/login.go`). It is a fact about a prefix
	// `server/keys` owns, and this app may import no server package but
	// `server/front` -- so the check lives where the configuration is read, and
	// this stays a consumer.

	// The credential of every call is whichever tenant's key the context
	// carries, put there by `flow` from the challenge the request named. A call
	// made with none goes out with none and is refused by roster, which is the
	// right answer for a request no flow resolved.
	// One credential on every call, and `roster-at` on every call a flow made.
	//
	// It was the credential that varied -- one `rt_` per tenant, picked from the
	// challenge -- and now it is the narrowing. A call with no name attached goes
	// out as the deployment key itself, which is `frame.Everything`: two callers
	// do that on purpose (`at` and [App.Watch]) and everything else runs inside a
	// flow, where `inFlow` has already put a name in the context. Where
	// [Config.Tenants] is said, those two name a tenant too, and a call naming
	// none is not sent.
	opts := auth.Inject(auth.ProviderFunc(func(ctx context.Context) context.Context {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+c.Key)
		if at, ok := atOf(ctx); ok {
			ctx = metadata.AppendToOutgoingContext(ctx, front.HeaderAt, at)
		}

		return ctx
	}))
	if len(c.Tenants) > 0 {
		opts = append(opts,
			grpc.WithChainUnaryInterceptor(func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, o ...grpc.CallOption) error {
				if _, ok := atOf(ctx); !ok {
					return errNoTenant(method)
				}

				return invoker(ctx, method, req, reply, cc, o...)
			}),
			grpc.WithChainStreamInterceptor(func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, o ...grpc.CallOption) (grpc.ClientStream, error) {
				if _, ok := atOf(ctx); !ok {
					return nil, errNoTenant(method)
				}

				return streamer(ctx, desc, cc, method, o...)
			}),
		)
	}

	// Dialed as any app dials roster (`tenancy.Dial`): the keepalive it pings
	// with is the one `docs/operating.md` tells a follower, and this app is
	// one, holding `SyncService/Watch` open (`sync.go`).
	conn, err := tenancy.Dial(c.Roster, tenancy.Dialing{Insecure: c.Insecure, Options: opts})
	if err != nil {
		return nil, fmt.Errorf("login: %w", err)
	}

	a := &App{
		admission: rules,
		c:         c,
		conn:      conn,
		roster:    rstr.NewClient(conn),
		me:        rstr.NewMeServiceClient(conn),
		sync:      rstr.NewSyncServiceClient(conn),
		vouch:     rstr.NewVouchServiceClient(conn),
		front:     rstr.NewFrontServiceClient(conn),
		admin:     hydraAt(c.Hydra, c.HydraHeader),
		flows:     arrives.Held[flow](),
		limit:     limit,
		known:     &hosts{at: map[string]*tenant{}},

		renamed: make(chan struct{}, 1),

		// From now: what a sign-out first heard is held against is when this
		// process started, and this is where it does.
		outs: newSignOuts(time.Now()),
	}
	if len(c.Admission) > 0 {
		a.rechecks = make(chan admissionCheck, admissionBacklog)
	}
	a.arrives = arrives.New(arrives.WithFront(a.roster, a.front), c.Secret)
	a.arrives.SlackAPI = c.SlackAPI
	a.arrives.GitHub = c.GitHub
	a.arrives.Microsoft = c.Microsoft
	a.arrives.Google = c.Google
	a.arrives.PrivateHosts = c.PrivateHosts

	// Nothing per tenant is resolved here, because there is nothing to resolve:
	// who this app fronts is every tenant with a `Host` row, and that is a
	// question a flow asks rather than a list a start-up walks. What the old
	// shape bought by walking one -- *a key that cannot see the tenant it is for
	// is refused at start rather than at somebody's first sign-in* -- is bought
	// instead by the key being one, and `roster login doctor` is where a
	// deployment asks whether its registrations resolve.

	a.door, err = frontdoor.New(frontdoor.Config{
		Sessions:   c.Sessions,
		Vouch:      a.vouch,
		Delegation: rstr.NewDelegationServiceClient(conn),
		Methods:    Methods,
		Lifetime:   lifetime(c.Remember),

		// The host is not read. `frontdoor` asks for a tenant per request and
		// takes a `ctx` to answer from, which is the whole of what this app
		// needs: `flow` has already put the tenant there, resolved from the
		// challenge through Hydra.
		Tenant: func(ctx context.Context, host string) (*rstr.VouchTenant, error) {
			o, ok := tenantOf(ctx)
			if !ok {
				return nil, frontdoor.ErrUnknownHost
			}

			return rstr.VouchTenant_builder{Id: o.id.Bytes()}.Build(), nil
		},

		// What a sign-in made at this door is for: the login challenge its form
		// was answered at. `accept` holds a session to it.
		For: func(r *http.Request) string {
			return madeFor(r.URL.Query().Get(Challenge))
		},

		// And where a call about a session is made: narrowed to the session's
		// own tenant, named as itself. A sign-out that arrives through Hydra
		// is in no flow -- a logout challenge names a subject and no redirect
		// -- so there is no name to narrow by, and `roster-at` takes a tenant
		// as well as a name ([front.AtTenant]). The nomination that decides
		// who this key is there is the same either way, so the delegation is
		// recognised as this app's own.
		In: func(ctx context.Context, tenant pdid.Id) context.Context {
			return withAt(ctx, front.AtTenant(tenant.String()))
		},

		// Where the people at a typed address sign in, for a tenant that says
		// its domains' people sign in through their domain's connection only:
		// read off the tenant `inFlow` resolved, which `at` read the setting
		// with, so a tenant that has not said it is asked nothing more.
		Routed: func(ctx context.Context, address string) (*frontdoor.Routed, error) {
			o, ok := tenantOf(ctx)
			if !ok || !o.routedOnly {
				return nil, nil
			}
			r, err := a.arrives.Typed(ctx, o.id.Bytes(), address)
			if err != nil || r == nil {
				return nil, err
			}

			return &frontdoor.Routed{Connection: r.Connection, Said: r.Sentence()}, nil
		},

		// What an authenticator app set up in a sign-in here is listed as: the
		// tenant's name, which the page is branded with, or its alias.
		Issuer: func(ctx context.Context) string {
			o, ok := tenantOf(ctx)
			if !ok {
				return ""
			}
			if o.name != "" {
				return o.name
			}

			return o.alias
		},
	})
	if err != nil {
		conn.Close()

		return nil, err
	}

	return a, nil
}

// madeFor is the mark a session carries of the login challenge its form was
// answered at ([frontdoor.Config.For]), and what `accept` compares with the
// challenge it is asked to answer.
//
// The challenge's SHA-256 and not the challenge, for the reason [Challenge]
// gives for not being a cookie: Hydra's is about two kilobytes, and where the
// session is sealed into the cookie a second copy of it there is past what a
// browser keeps. A digest names the challenge as well as the challenge does,
// and nothing here needs it back.
func madeFor(challenge string) string {
	if challenge == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(challenge))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// errNoTenant is a call that names no tenant, from an app told which tenants
// it serves ([Config.Tenants]): refused here, before it is sent.
//
// Every call such an app makes names one of its tenants, so this is reached
// only by what cannot say whose it is: a session whose tenant could not be
// read, ended here without its delegation being revoked at roster, which then
// lives until its own lifetime runs out (`frontdoor.Door.End` says so in the
// log). Sent, it would be the key as itself, which holds nothing.
func errNoTenant(method string) error {
	return status.Errorf(codes.FailedPrecondition,
		"login: %s names no tenant, and this app serves the tenants login.tenants names and asks about no other", method)
}

// outlast is how much longer this app's session lives than Hydra remembers the
// browser.
//
// Hydra's clock starts when the browser comes back to it with the verifier,
// which is after the session here was minted, so a session that lasted exactly
// `remember` would end a moment before Hydra stops skipping the form -- and a
// flow in that moment would find nobody to read. A minute is a great deal more
// than the moment and nothing beside `remember`. Outliving Hydra costs nothing:
// once Hydra has forgotten the browser the next flow draws the form, and the
// form mints a session of its own.
const outlast = time.Minute

// lifetime is what this app asks roster's delegations to last, given how long
// Hydra remembers a browser.
//
// Nothing, which is roster's default, when Hydra remembers nothing: then every
// flow draws the form, and the session is ended at the consent hop that reads
// it (`grant`).
func lifetime(remember time.Duration) time.Duration {
	if remember <= 0 {
		return 0
	}

	return remember + outlast
}

// Close hangs up.
func (a *App) Close() error { return a.conn.Close() }

// Handler is the app, as routes.
func (a *App) Handler() http.Handler {
	m := http.NewServeMux()

	// Where Hydra sends the browser. Both serve the same page, which reads
	// which screen it is from the challenge in its own URL.
	m.HandleFunc("GET /login", a.begin)
	m.HandleFunc("GET /consent", a.consent)
	m.HandleFunc("POST /consent", a.decide)

	// What the page needs about a flow, and the only thing it asks for. Unlike
	// the admin console and the account page there is not one Connect call from this
	// browser: what a flow is about is Hydra's to say, and only this app may
	// ask Hydra.
	m.HandleFunc("GET /flow", a.flow)

	// The sign-in protocol, behind the flow the challenge names.
	m.Handle("/session", a.inFlow(a.signsOut(a.door.Handler())))
	m.Handle("/session/", a.inFlow(a.signsOut(a.door.Handler())))

	// What turns a finished sign-in into Hydra's answer.
	m.Handle("POST /accept", a.inFlow(http.HandlerFunc(a.accept)))

	// And what turns a code into one, for somebody already signed in here whom
	// a client asked to prove who they are again (`amr.go`).
	m.Handle("POST /again", a.inFlow(http.HandlerFunc(a.again)))

	// The other way in. `/provider` is in a flow and `/callback` is not: a
	// provider sends the browser back to the one URL registered for that
	// connection, and which flow that is comes from the state.
	m.Handle("GET /provider", a.inFlow(http.HandlerFunc(a.provider)))
	m.HandleFunc("GET /callback/{tenant}/{connection}", a.callback)

	// The third screen Hydra redirects to, and the one that is a screen only
	// half the time: drawn when nothing proved a relying party started the
	// sign-out, and answered without drawing when something did.
	m.HandleFunc("GET /logout", a.logout)
	m.HandleFunc("POST /logout", a.leave)

	// And the fourth: where somebody types the code a device with no browser
	// printed. It asks Hydra nothing before drawing, because Hydra has no getter
	// for a device challenge -- see `login/device.go`, which is the whole of this
	// half.
	m.HandleFunc("GET /device", a.device)
	m.HandleFunc("POST /device", a.verify)

	// Where a sign-out ends when it asked to come back nowhere. Hydra's
	// `urls.post_logout_redirect`, and the only screen here that is not part of
	// a flow: there is no challenge on it and nothing to look up, because by
	// the time a browser arrives the thing it is about is already over.
	//
	// It exists because the alternative is Hydra's fallback page, which tells a
	// person who clicked *sign out* that an administrator has not configured
	// something.
	//
	// And it is the one thing here that hears of a sign-out Hydra had no
	// session for: v26.2.0 sends that browser straight to
	// `urls.post_logout_redirect` and raises no challenge
	// (`consent/strategy_default.go`, `issueLogoutVerifier`). So the way it
	// came in is forgotten here, every tenant's (`lastway.go`).
	m.HandleFunc("GET /signed-out", func(w http.ResponseWriter, r *http.Request) {
		a.forgetAll(w, r)
		a.page().ServeHTTP(w, r)
	})

	// The built page, and its assets.
	m.Handle("/", a.page())

	// Whatever changes something is asked by this origin's own page, or by
	// what is not a browser; and no page here is drawn inside another's.
	//
	// Nothing a flow needs is turned away by it. Hydra sends a browser here
	// with a redirect and a provider sends it back with one, and those are
	// navigations that land on a `GET`; every `POST` and the one `DELETE` are
	// the page's own, to the origin it was served from. They were answered
	// whoever sent them, and most of them need no cookie: a consent, a
	// sign-out's confirmation and a device's code are bound by a challenge in
	// the body, and `POST /session` signs a browser in as whoever its body
	// names (#278).
	//
	// And where the deployment says, a try is counted against the address it
	// came from before anything else is done with it ([Config.Limit]).
	return a.limit.Only(frontdoor.Guard(m), limited...)
}

// signsOut is `frontdoor`'s routes with `DELETE /session` forgetting the way
// this browser came in, every tenant's, as every sign-out here does
// (`lastway.go`). Before the door answers, which writes the status.
func (a *App) signsOut(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete && r.URL.Path == "/session" {
			a.forgetAll(w, r)
		}
		next.ServeHTTP(w, r)
	})
}

// limited is what [Config.Limit] counts here: every request that tries a
// secret, and every provider's round trip begun.
//
//   - the first form and its continuation, which roster checks a secret at
//     and counts the lockout by (`frontdoor.Door.Handler`), and an
//     authenticator app set up between the two, which writes a seed;
//   - a provider's round trip begun, which this app holds one of open for ten
//     minutes, as many as `arrives.StatesHeld`, all of them one sender's to
//     fill otherwise;
//   - a device's code typed, which Hydra checks and this app hands on: the
//     check and its window are Hydra's, and how often one address may type
//     at it is this;
//   - a code typed by itself, asked again of somebody signed in here: roster
//     checks it and counts the wrong ones on the authenticator app's row, and
//     how often one address may try is this.
//
// Not what a provider sends a browser back with (`/callback`), which carries
// a state only the round trip's own browser holds; not the last hop, the
// consent or a sign-out, which try no secret; not the page and its assets.
var limited = []string{
	"POST /session",
	"POST /session/continue",
	"POST /session/enrol",
	"GET /provider",
	"POST /device",
	"POST /again",
}

// begin is the redirect from Hydra: the start of one browser's flow.
func (a *App) begin(w http.ResponseWriter, r *http.Request) {
	challenge := r.URL.Query().Get(Challenge)

	// Asked for now, though nothing on the page needs it: a challenge that
	// names a client this app fronts nobody for is a misconfiguration, and the
	// place to find out is here rather than after somebody has typed a
	// password into a form that was never going to work.
	v, o, err := a.whose(r.Context(), challenge)
	if err != nil {
		a.broken(w, r, err)

		return
	}

	// Hydra already knows who this is -- a browser that signed in for another
	// client, within `remember` -- and there is no form to draw **if this app
	// knows them as well**. The subject is Hydra's own and this app does not
	// second-guess it. What it checks is that it can still do what a skipped
	// form leaves to it: read that person, as them, for the claims at the
	// consent hop.
	//
	// It used to take that for granted, and a browser outlives this app's
	// session in more ways than a clock. A restart under a seal key made at
	// start opens none of the cookies the last process sealed; a person can
	// erase the delegation from their account page; a cookie can be cleared.
	// Each was a browser Hydra waved through and a token with `sub` and nothing
	// else in it, for as long as Hydra remembered (#121). So a browser this app
	// cannot read as Hydra's subject is asked again, as if Hydra had remembered
	// nothing.
	//
	// Asking again is safe whoever answers. The person Hydra remembers signs in
	// and is accepted as before. Somebody else is Hydra's to answer, and v26.2.0
	// answers a skipped login accepted for another subject by sending the
	// browser back to the authorization request with `prompt=login` -- a fresh
	// sign-in, which the next flow through here is.
	if v.Skip {
		me, err := a.reads(r.Context(), r, o, v.Subject)
		switch {
		case err == nil:
			// Answered from memory, so nothing was proved at this request and
			// Hydra is told none (`amr.go`).
			to, err := a.answerLogin(w, r, o, challenge, v.Client.Id, me, nil)
			if err != nil {
				a.broken(w, r, err)

				return
			}

			http.Redirect(w, r, to, http.StatusSeeOther)

			return

		case !errors.Is(err, frontdoor.ErrNotSignedIn):
			a.broken(w, r, err)

			return

		// Except where the client asked for no screen at all. `prompt=none` is
		// a renewal in a frame nobody looks at, and a form drawn there is a
		// page that never answers: `login_required` is what such a client is
		// waiting for, and what sends it to a sign-in somebody can see.
		case prompted(v.Url, "none"):
			to, err := a.admin.refuseLogin(r.Context(), challenge, "login_required",
				"this browser has to sign in again before its claims can be read")
			if err != nil {
				a.broken(w, r, err)

				return
			}

			http.Redirect(w, r, to, http.StatusSeeOther)

			return
		}
	}

	// A product that drew its own buttons names the one somebody pressed, and
	// the browser goes there rather than to a page asking them again.
	if name := connectionNamed(v.Url); name != "" && a.offers(r.Context(), o, name) {
		toProvider(w, r, challenge, name)

		return
	}

	// And a browser that came in through a connection last goes that way
	// again, where nothing says somebody is to be asked (`lastway.go`).
	if name, ok := a.cameLast(r.Context(), w, r, v, o); ok {
		toProvider(w, r, challenge, name)

		return
	}

	a.page().ServeHTTP(w, r)
}

// connectionNamed is the connection an authorization request names, as
// `connection`, or empty.
//
// # Why the authorization request, and why that word
//
// A product whose sign-in screen is its own -- *continue with Google* beside
// *continue with GitHub*, on the product's host -- has already asked the
// question this app's page would ask, and the only thing that reaches here from
// it is the request it sent Hydra. Hydra keeps that whole (`request_url`) and
// ignores a parameter it does not know, as OAuth 2.0 says a server does, so
// the product says which one in the request and nothing else has to change.
// `connection` because it is this app's own word for the thing
// (`/provider?connection=`) and the account app's (`/login?connection=`).
//
// It is a hint and not an order: a name this tenant has no connection by is
// the page, which lists what there is. And it chooses only among the tenant's
// own connections, which a link to `/provider` could do already.
func connectionNamed(request string) string {
	u, err := url.Parse(request)
	if err != nil {
		return ""
	}

	return u.Query().Get("connection")
}

// prompted is whether the authorization request asked for `prompt` value v,
// read from where `connectionNamed` reads: the request Hydra kept whole.
func prompted(request, v string) bool {
	u, err := url.Parse(request)
	if err != nil {
		return false
	}

	return slices.Contains(strings.Fields(u.Query().Get("prompt")), v)
}

// reads is `subject`, read as them with this browser's session: the call the
// consent hop fills the claims from, so asking it is asking whether that hop
// will be able to.
//
// [frontdoor.ErrNotSignedIn] when it cannot -- no session here, one that has
// ended, one whose delegation roster no longer takes (erased from the person's
// account page, or by an operator), or one that is **somebody else's**. The
// last is a browser Hydra and this app remember as two people, or whose
// session changed hands between the hops of one flow, and its claims are not
// the subject's to carry: a token names one person, and what it says about
// them is read as that person or not at all. Anything else is roster being
// unreachable, which the caller answers as broken.
//
// One of those is told apart, for `begin`, as [errRefused]: a session roster
// refuses the delegation of. It is still [frontdoor.ErrNotSignedIn] to
// whoever asks `errors.Is` of that, which is every other caller.
func (a *App) reads(ctx context.Context, r *http.Request, o *tenant, subject string) (*rstr.MeGetResponse, error) {
	as, err := a.door.Acting(withAt(ctx, o.at), r)
	if err != nil {
		return nil, err
	}

	return a.readAs(as, subject)
}

// readAs checks the delegation for both an existing session and a provider
// callback that has just received a delegation for this sign-in.
func (a *App) readAs(as context.Context, subject string) (*rstr.MeGetResponse, error) {
	me, err := a.me.Get(as, rstr.MeGetRequest_builder{}.Build())
	switch {
	case status.Code(err) == codes.Unauthenticated:
		return nil, errRefused
	case err != nil:
		return nil, err
	}

	id, err := pdid.From(me.GetId())
	if err != nil || id.String() != subject {
		return nil, frontdoor.ErrNotSignedIn
	}

	// A holder can reach the end between the delegation check and this
	// answer. The local decision also applies when Watch is unavailable.
	if !a.eligible(id, me) {
		return nil, errRefused
	}

	return me, nil
}

// errRefused is [frontdoor.ErrNotSignedIn] where the session is there and roster
// refused its delegation: somebody ended it, since the two end at the same
// moment by the clock ([App.cameLast]).
var errRefused = fmt.Errorf("%w: roster no longer answers for its delegation", frontdoor.ErrNotSignedIn)

// offers is whether a tenant has a connection by that name.
func (a *App) offers(ctx context.Context, o *tenant, name string) bool {
	cs, err := a.arrives.Connections(withAt(ctx, o.at), o.id)
	if err != nil {
		slog.WarnContext(ctx, "login: the connection a flow named could not be looked for; drawing the page", "err", err)

		return false
	}
	for _, c := range cs {
		if c.GetName() == name {
			return true
		}
	}

	return false
}

// accept is the last hop: the sign-in just made at this challenge becomes
// Hydra's answer to it.
//
// # The sign-in made for this challenge, and no other
//
// It was whoever the cookie named, for whatever challenge the request named. A
// sealed cookie opens until its own clock runs out -- `remember` and a minute
// -- so the last sign-in a browser made answered every challenge raised after
// it with no form drawn: one of another tenant, and one Hydra raised because
// its client wanted a sign-in made now (`prompt=login`, `max_age`), which was
// then stamped `auth_time` for a sign-in hours old (#278).
//
// What the page does is narrower than that, and is the whole of what is
// answered. It calls this straight after a form at the same challenge, so a
// session answers the challenge its form was posted at ([madeFor]) and is of
// the tenant that challenge resolves to. The other two ways a login is
// accepted do not come through here: a browser Hydra remembers is answered at
// `begin`, and a provider's round trip at `callback`.
//
// # And roster is asked who is there
//
// The cookie says who signed in. Whether that sign-in still stands is
// roster's: signed out of, signed out everywhere, suspended, erased -- each
// ends the delegation there and none reaches a cookie. So Hydra was told
// somebody roster had ended, from any copy of their cookie, and the consent
// hop granted where the request asked for no claim. `reads` is asked first,
// as `begin` asks it of a browser Hydra remembers and the account app asks
// before it writes for somebody (`account.App.present`): `Me.Get` as the
// cookie's person, in the flow's tenant, answering as that person.
//
// Every refusal is one answer and tells Hydra nothing, so the challenge is
// still there for the form.
func (a *App) accept(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	challenge := r.URL.Query().Get(Challenge)

	o, flowing := tenantOf(ctx)
	v, asked := loginOf(ctx)
	s, ok := a.door.SignedIn(ctx, r)
	if !flowing || !asked || !ok || s.For == "" || s.For != madeFor(challenge) || s.Tenant != o.id {
		// Not signed in, or half way; or signed in for something else. Each
		// is the same to a caller: there is nobody here to name for this.
		http.Error(w, "no", http.StatusUnauthorized)

		return
	}

	me, err := a.reads(ctx, r, o, s.Who.String())
	if err != nil {
		if errors.Is(err, frontdoor.ErrNotSignedIn) {
			http.Error(w, "no", http.StatusUnauthorized)

			return
		}
		a.broken(w, r, err)

		return
	}

	// What the sign-in the session is of proved, as roster said it and in its
	// order: a password, or a password and a code (`amr.go`).
	to, err := a.answerLogin(w, r, o, challenge, v.Client.Id, me, s.Proved)
	if err != nil {
		a.broken(w, r, err)

		return
	}

	// The way they came last is now the form.
	a.forget(w, o.id)
	writeJson(w, map[string]string{"redirect_to": to})
}

// logout is Hydra asking whether somebody meant it, and this says yes.
//
// # Why it draws nothing
//
// `consent: skip`'s argument, one screen along: every client this app can front
// was registered by the deployment for one of its own tenants, so a *sign
// out* that arrived from one of them is a person who clicked *sign out*. A
// confirmation screen there is the dialog people learn to click through, and it
// is in the way of the thing they asked for rather than of a thing they did
// not.
//
// What the screen is actually for is the other case, and it is answered without
// one: a logout that **no relying party started** -- somebody typed the URL, or
// a page they were reading loaded it as an image -- is refused rather than
// asked about. A nuisance a third party can cause is not something to hand a
// person a button for.
//
// # What it ends, and what it does not
//
// Hydra's session for that browser, which is the one that was making *sign out*
// a lie: the product's own session was already gone and the next page came back
// signed in because the issuer still remembered.
//
// It does **not** reach the other products. A person signed in to two apps who
// signs out of one ends the issuer's memory and that app's session, and the
// second app's cookie is its own until it expires. Ending that is back-channel
// logout, which is a thing each product grows -- `docs/login.md` says so beside
// this.
func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	challenge := r.URL.Query().Get(logoutChallenge)
	if challenge == "" {
		a.broken(w, r, errors.New("login: no challenge"))

		return
	}

	v, err := a.admin.logout(ctx, challenge)
	if err != nil {
		a.broken(w, r, err)

		return
	}
	if !v.RpInitiated {
		// Nobody **proved** an app asked, which is a narrower thing than
		// nobody asking, and the first cut of this read it as the wider one
		// and refused. What `rp_initiated` actually reports is whether the
		// request carried an `id_token_hint`: no hint, `RPInitiated: false`, and
		// it asks this app anyway. Read off Hydra's own
		// `consent/strategy_default.go` at v2.2.0 and still true at the pinned
		// version, which `docker/flow.sh` asserts from both ends rather than
		// from a file nobody here can see -- so a relying party that signs
		// somebody out
		// without sending the token back got a page saying `no`, which is the
		// defect the cluster found.
		//
		// The answer the spec gives is the one a refusal was standing in for:
		// **ask the person**. A third party can cause a question and nothing
		// else, and the person who did click sign out gets to say yes. Drawn
		// rather than rendered, like the consent screen and for the same
		// reason -- one screen, not two of them in two technologies.
		a.page().ServeHTTP(w, r)

		return
	}

	to, err := a.admin.acceptLogout(ctx, challenge)
	if err != nil {
		a.broken(w, r, err)

		return
	}

	// This app's own session too, for the browser that has the one being
	// signed out of. It lasts as long as Hydra's memory of the same browser, so
	// a person signing out with one open is exactly a person who would
	// otherwise sign in again and find the old one waiting.
	//
	// And the way this browser came in, at every tenant and whoever the
	// logout is about: forgetting it ends nothing, and a sign-out is somebody
	// meaning the next sign-in to ask them (`lastway.go`).
	a.left(w, r, v)
	a.forgetAll(w, r)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// left ends this browser's own session for a logout Hydra was just told yes
// to, where the logout is about whoever this browser is signed in as.
//
// # Only its own subject's
//
// A logout challenge is about one subject's session at Hydra, and Hydra says
// whose (`subject`, with a hint or without one). It is raised for a hint
// whichever browser presents it, so the browser that arrives here with a
// challenge is not thereby the one the challenge is about. This ended the
// arriving browser's session all the same: somebody signed in here who opened
// a logout about somebody else had their own cookie cleared (#278). What is
// about somebody else at the issuer is Hydra's to end, and was told so above.
//
// # And the delegation with it
//
// `Door.End` drops the session and revokes the delegation it held, in the
// tenant the session is of ([frontdoor.Config.In]) -- which this request
// could not have said, since a logout is in no flow.
func (a *App) left(w http.ResponseWriter, r *http.Request, v *logoutRequest) {
	ctx := r.Context()

	who, ok := a.door.Who(ctx, r)
	if !ok || who.String() != v.Subject {
		return
	}

	http.SetCookie(w, a.door.End(ctx, r))
}

// leave is the confirmation screen's answer, for the logout nobody proved a
// relying party started.
//
// A no is Hydra's `logout/reject` and nowhere to send the browser: there is no
// waiting relying party to redirect to, because that is the whole reason the
// question was asked. The page says so and stays where it is.
func (a *App) leave(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !answered(w, r) {
		return
	}
	challenge := r.FormValue(logoutChallenge)

	// Asked again rather than trusted from the form: a browser that posts the
	// challenge of a logout an app **did** start would otherwise skip the
	// confirmation this endpoint exists to collect. It is the same read the
	// GET made and Hydra is the one holding the answer.
	v, err := a.admin.logout(ctx, challenge)
	if err != nil {
		a.broken(w, r, err)

		return
	}
	if v.RpInitiated {
		http.Error(w, "no", http.StatusBadRequest)

		return
	}

	if r.FormValue("allow") == "" {
		if err := a.admin.rejectLogout(ctx, challenge); err != nil {
			a.broken(w, r, err)

			return
		}

		writeJson(w, map[string]any{"signed_out": false})

		return
	}

	to, err := a.admin.acceptLogout(ctx, challenge)
	if err != nil {
		a.broken(w, r, err)

		return
	}

	a.left(w, r, v)
	a.forgetAll(w, r)
	writeJson(w, map[string]any{"signed_out": true, "to": to})
}

// consent is the second redirect: what the client is asking for, and whether
// anybody has to be asked about it.
//
// Hydra's own `skip` is answered first and is not a mode: it means this browser
// has already consented and Hydra remembered, so there is nothing to ask and
// asking again is the dialog people learn to click through.
//
// # A device's is always asked about
//
// Neither of those is an argument about a device. `skip` rests on where the
// browser came from -- a client of this deployment's sent it here, so whoever
// is looking at the screen was just at that client -- and a device's flow
// begins with a code somebody was shown, or sent. The screen the code is typed
// at cannot name the client (`login/device.go`), and said the consent screen
// does *before anything is granted*; under `skip` there was no consent screen,
// so a code typed and a sign-in were a device granted with nothing having said
// whose (#278). So a consent that belongs to a device's flow is drawn,
// whatever the deployment's mode and whatever Hydra remembers.
func (a *App) consent(w http.ResponseWriter, r *http.Request) {
	v, o, err := a.asking(r.Context(), r.URL.Query().Get(consentChallenge))
	if err != nil {
		a.broken(w, r, err)

		return
	}

	// An audience its client is not registered for, refused before anything
	// decides whether a screen is drawn: a screen would ask somebody to allow
	// what this app is about to refuse whatever they answer.
	//
	// A flow its client sent goes back to that client with the refusal, as one
	// nobody is asked about does, under `ask` as under `skip`. A device's is
	// still served the page, and not sent to the issuer: what the issuer
	// answers a browser it is sent with a device's refusal is a bare `400` of
	// its own. The page asks `/flow`, which answers `403` for this challenge,
	// and draws what it draws for an answer it cannot go on from: *an operator
	// has to look at it*, which is so -- the client's registration, or the app
	// that asked, is what has to change, and neither is the person's.
	if aud := stray(v); aud != "" {
		to, err := a.refuseTarget(r.Context(), v, aud)
		if err != nil {
			a.broken(w, r, err)

			return
		}
		if sentByItsClient(v.Url) {
			http.Redirect(w, r, to, http.StatusSeeOther)

			return
		}
		a.page().ServeHTTP(w, r)

		return
	}

	if (v.Skip || a.c.Consent == Skip) && sentByItsClient(v.Url) {
		if to, ok := a.grant(w, r, v, o); ok {
			http.Redirect(w, r, to, http.StatusSeeOther)
		}

		return
	}

	// The page, which will ask `/flow` what this client wants. Drawn here
	// rather than rendered here, so there is one screen and not two of them in
	// two technologies.
	a.page().ServeHTTP(w, r)
}

// sentByItsClient is whether a consent is for a request a client sent the
// browser to Hydra with -- an authorization request -- which is the one kind
// that may be granted with no screen.
//
// # What Hydra says of a device's flow, and what it does not
//
// Nothing by name. The consent request of v26.2.0 has no field that says a
// device began the flow -- read off the image, a device's beside a client's
// redirect's: the same keys in both -- and there is no getter for a device
// challenge to ask instead. What differs is the request Hydra recorded,
// `request_url`:
//
//	a client's redirect   <issuer>/oauth2/auth?client_id=…&redirect_uri=…&…
//	a device's code       <issuer>/oauth2/device/verify?client_id=…
//
// the second being where the browser brought the code, for the login request
// and the consent request alike. It is the field `login/at.go` already reads
// for the tenant, and has always found no redirect in for a device.
//
// # Read towards a screen
//
// As *is the authorization endpoint*, not as *is not the verification
// endpoint*. A request this cannot place -- empty, unparseable, an endpoint a
// later Hydra raises a consent from -- is then drawn, which costs somebody a
// click on a screen that names the client. Read the other way, an endpoint
// renamed would be a device granted with nothing drawn, and nothing would say
// so. `docker/device.sh` holds the reading against the real Hydra: its walk
// runs under `consent: skip` and passes only if the screen was drawn.
//
// By the end of the path, so that an issuer served under a prefix is the same
// issuer.
func sentByItsClient(request string) bool {
	u, err := url.Parse(request)

	return err == nil && strings.HasSuffix(u.Path, "/oauth2/auth")
}

// flow is what the page needs about the challenge in its own URL, and the only
// thing it asks this app for.
func (a *App) flow(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// The sign-out screen, which is the one shape that asks nothing of roster.
	// What it needs is that it **is** that screen and who this deployment is
	// for; there is no client, because a logout with a client is one Hydra
	// marked `rp_initiated` and this app never draws.
	if c := r.URL.Query().Get(logoutChallenge); c != "" {
		v, err := a.admin.logout(ctx, c)
		if err != nil {
			a.broken(w, r, err)

			return
		}
		if v.RpInitiated {
			http.Error(w, "no", http.StatusBadRequest)

			return
		}

		// A brand when there is one to be sure of. This app fronts a list of
		// tenants, and a logout names a subject rather than a client, so
		// with several of them **which** customer's person this is cannot be
		// told from the request -- and a brand picked from the first row would
		// be a guess drawn on a screen. With one, it is not a guess.
		//
		// And there is no longer a way to know there is one. This app fronts
		// whoever has a `Host` row rather than a configured list, so *how many
		// tenants are there* is a question about the deployment's rows and not
		// about this process -- and the sign-out hop carries no challenge to
		// resolve one from. So the screen is unbranded here, which is what it
		// already was for every deployment fronting more than one.
		writeJson(w, map[string]any{"brand": "", "logout": true})

		return
	}

	var (
		v   *loginRequest
		o   *tenant
		err error

		client string
		scope  []string
	)
	if c := r.URL.Query().Get(consentChallenge); c != "" {
		var req *consentRequest
		if req, o, err = a.asking(ctx, c); err == nil {
			// A consent this app will not grant is no screen to draw. Asked
			// here and not remembered: `/flow` is a `GET` a page may ask
			// twice, so it tells the issuer nothing, and it answers the same
			// whether or not `GET /consent` refused the challenge first.
			if aud := stray(req); aud != "" {
				http.Error(w, strayWhy(req, aud), http.StatusForbidden)

				return
			}
			client, scope = named(req.Client), req.Scope
		}
	} else if v, o, err = a.whose(ctx, r.URL.Query().Get(Challenge)); err == nil {
		client, scope = named(v.Client), v.Scope
	}
	if err != nil {
		a.broken(w, r, err)

		return
	}

	// The ways in, for a login screen. A consent screen has a person already
	// and asks this for the client and the scopes alone.
	ways := []map[string]any{}
	password := false
	if v != nil {
		// What roster says, not what this app assumes. A tenant whose people
		// all arrive through a directory turns the password off, and
		// `Vouch.Verify` refuses one -- so a form drawn here would be a form
		// that cannot work.
		tn, err := a.roster.Tenant().Get(withAt(ctx, o.at), rstr.TenantGetRequest_builder{
			Ref:    rstr.TenantRef_builder{Id: o.id.Bytes()}.Build(),
			Select: rstr.TenantSelect_builder{Config: proto.Bool(true)}.Build(),
		}.Build())
		if err != nil {
			a.broken(w, r, err)

			return
		}
		password = tn.OffersPassword()

		cs, err := a.arrives.Connections(withAt(ctx, o.at), o.id)
		if err != nil {
			a.broken(w, r, err)

			return
		}
		for _, c := range cs {
			// The name and the issuer, and nothing else. `secret_ref` is the
			// tenant's and never leaves this process; the client id is
			// theirs too.
			//
			// The issuer is here because it is the only honest way for a page
			// to know **whose** directory this is. A `Connection` may be
			// called `entra`, `ms` or `work` -- that is the tenant's label,
			// and drawing a vendor's mark from it would be drawing from a
			// label, which D22 refuses. A host is a fact:
			// `login.microsoftonline.com` is Microsoft whatever the row is
			// called. It is also where the browser is about to go, so it is
			// not a thing being disclosed.
			//
			// What is still refused is a field that says which mark to draw.
			// The page reads the host and decides.
			ways = append(ways, map[string]any{
				"name":   c.GetName(),
				"issuer": c.GetIssuer(),
			})
		}
	}

	answer := map[string]any{
		"brand":     o.name,
		"client":    client,
		"scope":     scope,
		"providers": ways,
		"password":  password,
	}

	// And, for a login screen, the person who may be asked their authenticator
	// app by itself, where everything that takes holds (`amr.go`).
	if v != nil {
		again, err := a.againOf(ctx, r, v, o)
		if err != nil {
			a.broken(w, r, err)

			return
		}
		if again != nil {
			answer["again"] = again
		}
	}

	writeJson(w, answer)
}

// answerSize is as much of a screen's answer as is read.
//
// Each of the three forms is a challenge and a word or two. A challenge is the
// large part, about two kilobytes of Hydra's choosing, and it reached the page
// as an address -- so it is no longer than what is in front of this app lets an
// address be, which is commonly eight kilobytes. Twice that, so that the body
// limit is never the first thing a long challenge meets.
const answerSize = 16 << 10

// answered reads what a screen posted, to a size, and has answered the request
// itself when it says no.
//
// `r.FormValue` read it, which is Go's own ten megabytes of a form and a
// multipart one onto the disk past thirty-two -- for routes anybody may post
// to with no cookie. After this the form is parsed, so `r.FormValue` reads
// what is here and nothing more.
//
// In either shape, as before. This app's page posts a plain form; a page of a
// deployment's own may post a `FormData`, which is multipart, and was read. It
// is read from the same bounded body, so all of one fits in the memory it is
// allowed and none of it reaches a disk.
func answered(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, answerSize)

	// `ParseForm` first and by itself: `ParseMultipartForm` calls it, and then
	// answers *not multipart* over whatever it said, a body past its size
	// included.
	err := r.ParseForm()
	if err == nil {
		if err = r.ParseMultipartForm(answerSize); errors.Is(err, http.ErrNotMultipart) {
			err = nil
		}
	}
	if err != nil {
		var much *http.MaxBytesError
		if errors.As(err, &much) {
			http.Error(w, "that is more than an answer", http.StatusRequestEntityTooLarge)

			return false
		}
		http.Error(w, "no", http.StatusBadRequest)

		return false
	}

	return true
}

// named is what to call a client on a screen.
func named(c client) string {
	if c.Name != "" {
		return c.Name
	}

	return c.Id
}

// decide is the screen's answer, and the only two there are.
//
// # `{redirect_to}`, and not a redirect
//
// Where the browser goes next is Hydra's to say, and it is said to the page
// rather than done to it: `POST /accept`'s shape, and for its reason. The page
// asks with `fetch`, and this answered a 303 to the issuer -- another origin,
// which sends no CORS headers, so the `fetch` failed where a browser's own
// navigation would have gone on. The screen's two buttons stayed disabled and
// `consent: ask` could not be got past in a browser at all (#278). Nothing here
// saw it: a walk with curl follows anything, and the page's spec ran against a
// made-up server whose redirect was to itself.
func (a *App) decide(w http.ResponseWriter, r *http.Request) {
	if !answered(w, r) {
		return
	}
	challenge := r.FormValue(consentChallenge)

	if r.FormValue("allow") == "" {
		to, err := a.admin.rejectConsent(r.Context(), challenge)
		if err != nil {
			a.broken(w, r, err)

			return
		}

		// The credential goes the same way it does on a yes, which is now
		// *stays, unless nothing is remembered*. A no is about this client and
		// not about the person: Hydra still remembers who they are, and the
		// next product they open is a flow that needs the claims.
		if a.c.Remember <= 0 {
			http.SetCookie(w, a.door.End(r.Context(), r))
		}
		writeJson(w, map[string]string{"redirect_to": to})

		return
	}

	v, o, err := a.asking(r.Context(), challenge)
	if err != nil {
		a.broken(w, r, err)

		return
	}

	if to, ok := a.grant(w, r, v, o); ok {
		writeJson(w, map[string]string{"redirect_to": to})
	}
}

// grant reads the person once, as them, and answers Hydra. What it hands back
// is where Hydra says the browser goes next -- to the client with a code, or
// with the refusal this hop made -- and false where it has answered the
// request itself, as broken.
//
// Handed back and not redirected to, because its two callers tell a browser
// differently: one Hydra sent here is redirected (`consent`), and a page that
// asked with `fetch` is told (`decide`).
//
// The only place this app keeps what it read of anybody. What it reads is
// `Me.Get`, which answers everything a claim could come from in one call, and
// what it puts in the token is decided by the scope the client asked for --
// `claimsOf`. `begin` and `accept` ask the same call and keep none of the
// answer: what they want of it is that somebody is there to give one.
//
// # Only the audiences the client is registered for, by their exact name
//
// An access token names the APIs it is for (`aud`), and each API takes only
// the ones naming it (`docs/apps.md`, "People's tokens") -- so which client may
// hold a token for which API is the client's registration. Hydra checks a
// requested audience against it, and checks it as a URL: scheme, host, and a
// path prefix. An audience that is a URN has a scheme and nothing else, so a
// client registered for one `urn:` audience was issued tokens for **any** --
// registered for Loft's, it got levyan's and one that names nothing.
// Compared here as strings, exactly, and anything else refused: the client is
// sent back with `invalid_target` (RFC 8707) and nobody's token.
//
// Asked first at `GET /consent`, before a screen is drawn, so that nobody is
// asked to allow what is refused after they do (`consent`). And asked here
// again, by the same [stray]: a `POST /consent` needs no `GET` before it, and a
// deployment's own page may never ask this app's. A yes for a challenge the
// `GET` already refused -- which only a page that went on past `/flow`'s `403`
// sends -- reads the request again and refuses it again: the issuer still
// answers a consent request it was told is refused (v26.2.0, `docker/device.sh`),
// which is also why `/flow` can answer `403` for one, and this app keeps no
// state of a challenge to tell it was refused before.
func (a *App) grant(w http.ResponseWriter, r *http.Request, v *consentRequest, o *tenant) (string, bool) {
	ctx := r.Context()

	if aud := stray(v); aud != "" {
		to, err := a.refuseTarget(ctx, v, aud)
		if err != nil {
			a.broken(w, r, err)

			return "", false
		}

		return to, true
	}

	me, err := a.reads(ctx, r, o, v.Subject)
	if errors.Is(err, frontdoor.ErrNotSignedIn) {
		// Nobody here to read the subject with, and reading them needs a
		// credential nobody here holds.
		//
		// This used to be **every** flow after the first, because the session
		// was closed at each redirect -- see the end of this function -- and
		// then every flow from fifteen minutes after the form, because the
		// session lasted that long whatever `remember` said (#121). A skipped
		// login is asked again now when this app cannot read the person
		// (`begin`), so what is left here is a session that ended between the
		// hops of one flow: a consent screen left open past it, a cookie cleared
		// in another tab -- or somebody signed out everywhere, suspended or
		// erased between them, which is the same answer from roster.
		//
		// And it is refused rather than granted with `sub` alone, which it was.
		// A token missing the claims its client asked for is not a smaller
		// answer, it is a wrong one that looks right: the client cannot tell it
		// from a person who has no name, and a relying party that keys accounts
		// on `email` fails somewhere far from here. `login_required` says what
		// happened, and the sign-in a client starts on hearing it is a skipped
		// login this app asks again.
		//
		// **Whatever the client asked for.** A client that asked for nothing but
		// `sub` was still granted, on the reading that `sub` is all it was ever
		// going to get. But the read is also the one place this hop asks
		// whether the subject is still somebody, and the scope is the
		// authorization request's to choose: a flow narrowed to `openid` was a
		// consent granted, and tokens minted, for a person roster had ended
		// (#278). Nobody to read is nobody to grant for.
		to, err := a.admin.refuseConsent(ctx, v.Challenge, "login_required",
			"this browser has to sign in again before its claims can be read")
		if err != nil {
			a.broken(w, r, err)

			return "", false
		}

		return to, true
	}
	if err != nil {
		a.broken(w, r, err)

		return "", false
	}

	allowed, err := a.admits(ctx, o.id, me, v.Client.Id, "consent")
	if err != nil {
		a.broken(w, r, err)

		return "", false
	}
	var to string
	if allowed {
		to, err = a.admin.acceptConsent(ctx, v.Challenge, v, claimsOf(me, v.Scope, v.Client.Id), a.remember(me))
	} else {
		to, err = a.admin.refuseConsent(ctx, v.Challenge, "access_denied", admissionDenied)
	}
	if err != nil {
		a.broken(w, r, err)

		return "", false
	}

	// And the session **stays**, for as long as Hydra will skip the form.
	//
	// It used to end here, on the rule that a credential which outlives its use
	// is a credential somebody has to remember to revoke. The rule is right and
	// the reading of *its use* was wrong: what this delegation is for is the
	// claims above, and a browser Hydra remembers comes back for those again --
	// a second product, or the same one opened tomorrow morning. Ended here,
	// every one of those flows found no session and put nothing but `sub` in
	// the token, which with `remember` set is most of the tokens a deployment
	// issues. It was written down as a known consequence, in the branch above,
	// and it was a defect: a page reading its own token saw an opaque
	// identifier twice and no name, and reported the sign-in as broken.
	//
	// It is still bounded, by the same clock Hydra uses (`cli/login.go`), and
	// it is still narrow: [Methods] is `Me.Get` alone about one person.
	//
	// `Remember` of zero is a deployment that asks every time, so there is no
	// later flow to hold anything for and the credential goes at the redirect:
	// the cookie cleared and the delegation revoked. The second half was said
	// and not so while the revocation went out in this request's context,
	// which no flow narrowed (#278); `Door.End` makes it in the session's own
	// tenant.
	if a.c.Remember <= 0 {
		http.SetCookie(w, a.door.End(ctx, r))
	}

	return to, true
}

// stray is the first audience a consent asks for that its client is not
// registered for, by its exact name, or nothing ([App.grant] says why exactly).
func stray(v *consentRequest) string {
	for _, aud := range v.Audience {
		if !slices.Contains(v.Client.Audience, aud) {
			return aud
		}
	}

	return ""
}

// strayWhy is the sentence a stray audience is refused with: to the client,
// through the issuer, and to a page that asks `/flow` about it.
func strayWhy(v *consentRequest, aud string) string {
	return fmt.Sprintf("%s is not an audience client %s is registered for", aud, v.Client.Id)
}

// refuseTarget tells the issuer a consent is refused for a stray audience,
// `invalid_target`, and answers where it says the browser goes.
//
// And says so on this app's log. Without it the only trace was what the issuer
// was told, and an operator sent to look by a person at *this login is not
// working* -- which is what a device's person is drawn -- would find nothing
// here: which client, which audience, and whether it was a device's flow, which
// is the one that draws that screen.
func (a *App) refuseTarget(ctx context.Context, v *consentRequest, aud string) (string, error) {
	slog.WarnContext(ctx, "login: an audience its client is not registered for is refused",
		"client", v.Client.Id, "audience", aud, "device", !sentByItsClient(v.Url))

	return a.admin.refuseConsent(ctx, v.Challenge, "invalid_target", strayWhy(v, aud))
}

// asking is the consent request and the tenant it belongs to.
func (a *App) asking(ctx context.Context, challenge string) (*consentRequest, *tenant, error) {
	v, err := a.admin.consent(ctx, challenge)
	if err != nil {
		return nil, nil, err
	}

	name, err := a.arrivedAt(ctx, v.Url, v.Client.Id)
	if err != nil {
		return nil, nil, err
	}

	o, err := a.at(ctx, name)
	if err != nil {
		return nil, nil, err
	}

	// Hydra answers the challenge it was asked about, and the rest of this
	// reads it from there rather than from the URL again.
	if v.Challenge == "" {
		v.Challenge = challenge
	}

	return v, o, nil
}

// whose is the tenant a challenge belongs to.
//
// The challenge is read from Hydra on every request that names one, so which
// tenant a flow is about is never something the browser carries. What is cached
// is one step further in -- the name to tenant hop -- and `login/at.go` says why
// that is a cache rather than state.
func (a *App) whose(ctx context.Context, challenge string) (*loginRequest, *tenant, error) {
	v, err := a.admin.login(ctx, challenge)
	if err != nil {
		return nil, nil, err
	}

	name, err := a.arrivedAt(ctx, v.Url, v.Client.Id)
	if err != nil {
		return nil, nil, err
	}

	o, err := a.at(ctx, name)
	if err != nil {
		return nil, nil, err
	}

	return v, o, nil
}

// inFlow puts the tenant a request's challenge names into its context, and the
// login request Hydra answered about it beside the tenant ([withLogin]).
func (a *App) inFlow(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		challenge := r.URL.Query().Get(Challenge)
		if challenge == "" {
			http.Error(w, "no", http.StatusBadRequest)

			return
		}

		v, o, err := a.whose(r.Context(), challenge)
		if err != nil {
			a.broken(w, r, err)

			return
		}

		next.ServeHTTP(w, r.WithContext(withLogin(withTenant(withAt(r.Context(), o.at), o), v)))
	})
}

// broken is everything that is this deployment's fault rather than the
// browser's, which from a page is one answer and from a log is the whole of it.
//
// One answer because the alternatives all tell a browser something about the
// deployment: which client is unknown, that Hydra is down, that a challenge was
// already spent. None of that is a person's to learn from a login page, and all
// of it is an tenant's to read here.
func (a *App) broken(w http.ResponseWriter, r *http.Request, err error) {
	slog.ErrorContext(r.Context(), "login", "path", r.URL.Path, "err", err)
	http.Error(w, "this login is not working", http.StatusBadGateway)
}
