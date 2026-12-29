// Package account is roster's own front door: the app a customer's people sign
// in at and manage their own account through.
//
// It is the shippable half of what `examples/sso` teaches. The example is one
// operator, one provider from its configuration, and a page of hand-written
// JSON routes; this is many operators, their providers read from roster, and a
// browser that speaks Connect to this origin and is handed on to roster as the
// person. Nothing below the app changes between the two -- roster still answers
// *who is this subject* and nothing else.
//
// The example stays, and not because it is small: it is fifteen hundred lines
// and two thousand of tests, and this session's own migration touched it. It
// stays because **this** package is multi-tenant, so it never walks the path a
// single-tenant app walks -- one organisation, one provider, and a policy about
// a stranger a provider vouches for. `examples/sso/approval.go` is that policy
// and there is nothing like it here, because an operator has already made the
// people this app serves.
//
// # It is a consumer, and only a consumer
//
// This package imports `rstr` (the generated clients), `frontdoor`, payday's
// `authsession`, and one function from `server/front` -- `Hostname`, exported
// there so that both sides normalise a name the same way and neither may
// disagree. Never a server **stack**, `internal/*` or `cmd/*`: it reaches
// roster over the wire with a credential an operator minted, and if it could
// reach past that the account app would be the second thing in this repository
// that can, which is one more than there should be. `scripts/test.sh` refuses
// the import rather than trusting this paragraph.
//
// # One key, narrowed to the tenant every call is about
//
// An unnarrowed deployment key resolves to a frame with no tenant and the policy
// hands it `frame.Everything`; on an internet-facing app that would be an actor
// reaching every tenant's rows, kept out of the wrong ones by nothing but this
// code. So the app never calls as that: every call about a host names the
// tenant the host resolved to (`roster-at`), and roster answers it as the holder
// that tenant nominated for this app's key -- the wall does the narrowing, per
// request. [Config.Key] is that key, and the tenants are its own nominations
// (#76, `docs/apps.md`).
//
// [Config.Keys], one `rt_` per tenant, is for a tenant running its own copy: a
// tenant key resolves to a holder inside its tenant already, and
// `cmd/accountkey_test.go` is the fact it rests on.
//
// # The providers are roster's rows, not this app's configuration
//
// Which provider a tenant's people arrive through is a `Connection`: issuer,
// client id, scopes, and *where the deployment keeps the secret* (`secret_ref`,
// `env:CONTOSO_ENTRA_SECRET`), a string roster stores and never reads. This app
// reads the rows with the tenant's key, resolves the reference ([Config.Secret]),
// and does the OIDC exchange -- being the relying party, which is what roster
// is not. An operator adds a provider in the admin console and this app offers it on
// the next sign-in page it draws; there is nothing to restart.
//
// # What is this deployment's to decide
//
// Exactly one thing, as in the example: a provider says *subject 1078… signed
// in* and roster has never heard of them. Whether a stranger with a valid
// account gets one here, and as whom, is [Enrol], and two are shipped.
package account

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/frontdoor"
	"github.com/lesomnus/roster/mail"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/tenancy"
)

// Config is what a deployment says.
type Config struct {
	// Roster is where the data plane speaks gRPC, for this app's own calls.
	Roster string

	// Connect is where the same server speaks Connect over HTTP -- the
	// `server.http` listener -- which is what the browser's calls are handed on
	// to (`frontdoor.Door.Proxy`).
	Connect *url.URL

	// Insecure dials `Roster` without TLS. A development setting.
	Insecure bool

	// Keys is one tenant key per tenant this app fronts, by the tenant's
	// alias. Minted by an operator -- the admin console's *arrives through* panel, or
	// `roster key add --tenant contoso --holder account` -- for a holder in that
	// tenant whose role names what a front door calls (see [Methods]).
	Keys map[string]string

	// Key is the other way to front many tenants: one deployment key (`rk_`),
	// minted for this app on the control plane, and every call narrowed to the
	// holder the tenant it is about nominated for it (`roster-at`,
	// `docs/apps.md`). Which tenants those are is read from the key's own
	// nominations, by `tenancy` -- at start, and again when a name arrives for
	// a tenant not yet read, no sooner than five seconds after the last
	// reading -- so a tenant this app is installed into after it started is
	// fronted without a restart. The key itself needs [Resolving] and nothing
	// else; everything in [Calls] is the nominated holder's role.
	//
	// One of Key and Keys. Keys is a tenant running its own copy with an `rt_`.
	Key string

	// Base is this app's public origin, the one every provider's redirect is
	// under: `https://login.example.com`, and each connection registered there
	// as `https://login.example.com/callback/<tenant>/<connection>`. Empty
	// derives it from each request, which suits one tenant behind one name and
	// nothing else, since a provider will only send a browser back to a URL it
	// was told about.
	Base *url.URL

	// Secret turns a `Connection.secret_ref` into the client secret it names.
	// Nil is [EnvSecret].
	Secret func(ref string) (string, error)

	// Enrol is what happens to somebody a provider vouches for and roster has
	// never seen. Nil is [Invited]: nobody.
	Enrol Enrol

	// SlackAPI is the Login App's `login.Config.SlackAPI`: where Slack's Web
	// API is, for a tenant that fills its profiles from Slack.
	SlackAPI string

	// GitHub is the Login App's `login.Config.GitHub`: the issuer that is
	// GitHub's sign-in rather than an OpenID provider's.
	GitHub string

	// Microsoft is the Login App's `login.Config.Microsoft`: the origin whose
	// tokens' `xms_edov` is Microsoft's word.
	Microsoft string

	// Google is the Login App's `login.Config.Google`: the origin of Google's
	// sign-in, which is asked for `auth_time` the way Google documents it.
	Google string

	// PrivateHosts is the Login App's `login.Config.PrivateHosts`: the hosts
	// off the internet a tenant's provider may be at, none unless said.
	PrivateHosts arrives.PrivateHosts

	// Sessions is this app's own cookie. Never roster's.
	Sessions *authsession.Sessions

	// InsecureCookie drops `Secure` from the cookies this app sets itself, for
	// a page served over plain http in development. It is the same setting
	// `Sessions` is built with and is here because this app sets one cookie of
	// its own -- the state of a provider flow -- and that one is not
	// `authsession`'s to mark.
	//
	// **A deployment fact and not a guess.** This read `r.TLS != nil`, which is
	// nil in every deployment that ends TLS at an ingress -- which is this one,
	// since this app faces the internet -- so the state cookie of an OIDC flow
	// went out without `Secure` over https. `X-Forwarded-Proto` would answer it
	// too and is a header a client can write; what the scheme actually is, is
	// something the deployment knows and the request does not.
	InsecureCookie bool

	// Terminal is whether `roster sign-in` works here, and an app asking to act
	// for somebody (`delegate`): see [cmd.AccountConfig]'s field of the same
	// name for why it is off unless a deployment says so. Off, the four
	// `/device` endpoints answer 501 and the page draws nothing.
	Terminal bool

	// DelegationLife is `delegation.life`, read from the file this app was
	// started with, or handed the value `roster serve` read: how long a
	// delegation an app asks for at a terminal's sign-in lives. The person
	// approving is told it, and what is minted ends that long after their
	// yes. The command always hands it what the file says, the
	// configuration's default included; zero is a front door that was not
	// told, and it offers no delegation -- a key, still, as before.
	DelegationLife time.Duration

	// Static is the page, or nil for a placeholder that says where the API is.
	Static http.Handler

	// Mail delivers what roster mints and does not deliver: a recovery link,
	// a verification link, a link that deletes an account. `to` is the address
	// on the row and never anything a request said; `link` is the URL that
	// finishes the flow at this app, and [Letter] is the message it goes out
	// in. Nil is a deployment that cannot, and the flows say so with 501 --
	// and `/providers` with `recover` and `leaveLink` false -- rather than
	// minting a link nobody will ever read.
	//
	// What fills it is the deployment's (`account.mail`, `package mail`):
	// roster mints, and this app delivers, which is D19's line. An error it
	// answers is logged with the address cut to its domain and nothing of the
	// link, and the recovery form answers the browser the same whatever it
	// was. How much is handed to it is this app's to limit, and `outbox.go`
	// says how.
	Mail func(ctx context.Context, to, subject, link string) error

	// Limit is how many tries one address may make here, and where the
	// address is read (`account.limit.address`). Unset, nothing is counted.
	//
	// What is counted is [limited]'s routes: the tries of somebody not signed
	// in at a secret, at a provider's round trip, and at having mail sent.
	// `frontdoor/limit.go` says why by address, and why the address is the
	// deployment's to say.
	Limit frontdoor.AddressLimit
}

// Methods is what the delegation this app mints for a person allows: exactly
// the calls the account screens make, each with the person's own reference,
// which the page passes and this app never takes from a request. The gate
// still has to let the person call each one -- a delegation narrows to the
// intersection -- and what does is their tenant's `self-service` role, which
// everybody of it holds over what is their own (`server/core`, `own.go`). So
// a tenant that does not want self-service key minting takes `ApiKey.Issue`
// out of that role. `Email.Claim` is not on it, and a person's delegation
// does not carry it past the gate: the link that confirms an address is minted
// by this app, as itself, and mailed (`verify` below).
var Methods = []string{
	rstr.MeService_Get_FullMethodName,
	rstr.MeService_SignOutEverywhere_FullMethodName,
	rstr.MeService_Leave_FullMethodName,
	rstr.ProfileProviderService_Mine_FullMethodName,
	rstr.ProfileProviderService_Choose_FullMethodName,
	rstr.ProfileProviderService_SaveMine_FullMethodName,
	rstr.ProfileProviderService_EraseMine_FullMethodName,
	rstr.HolderService_Get_FullMethodName,
	rstr.HolderService_Update_FullMethodName,
	rstr.HolderService_Portray_FullMethodName,
	rstr.HolderService_Portrait_FullMethodName,
	rstr.HolderService_ChangeBanner_FullMethodName,
	rstr.HolderService_Banner_FullMethodName,
	rstr.HolderService_Original_FullMethodName,
	rstr.ApiKeyService_List_FullMethodName,
	rstr.ApiKeyService_Erase_FullMethodName,
	// *Connect*: the account the round trip to a provider proved, written
	// onto the person's row on this app's word ([App.callback]).
	rstr.IdentityService_Attest_FullMethodName,
	rstr.IdentityService_Erase_FullMethodName,
	rstr.EmailService_List_FullMethodName,
	rstr.EmailService_Get_FullMethodName,
	rstr.EmailService_Add_FullMethodName,
	rstr.EmailService_Erase_FullMethodName,
	rstr.ApiKeyService_Issue_FullMethodName,
	rstr.CredentialService_Set_FullMethodName,
	rstr.CredentialService_Enrol_FullMethodName,
	rstr.CredentialService_Erase_FullMethodName,
	rstr.DelegationService_List_FullMethodName,
	rstr.DelegationService_Erase_FullMethodName,
	// An app asking, at a terminal's sign-in, to act for the person: the
	// approval mints its delegation as them ([App.deviceDelegate]).
	rstr.DelegationService_Issue_FullMethodName,
}

// Calls is what this app calls **as itself**, with the tenant's key, and the
// whole of it: what a key minted for this app has to allow, and what `roster
// account provision` writes into the role it makes. `cmd/accountkey_test.go`
// is what each of them buys, and `account_test.go` fronts two tenants on
// exactly this list.
//
// [Methods] is inside it, and that is not a convenience. A delegation is never
// wider than the key that asked for it (`mayDelegate` in `server/vouch`), so a
// key that could not call `Email.Add` could not mint a delegation carrying it,
// and the page would draw a section every answer to which is refused.
//
// What is **not** here is `Holder.Add`. Making people is a wider grant than
// signing them in, and [Enrolling] and [Domains] are the policies that need
// it -- so `provision` adds it where a deployment wrote `enrol: enrolling` or
// `enrol: domains` down, and never by default. `cli.LoginMethods` draws the same line for the same reason.
// Resolving is what [Config.Key] is allowed as itself, before a call names a
// tenant: which tenant a name is, and which tenants nominated it.
var Resolving = []string{
	rstr.FrontService_WhoseHost_FullMethodName,
	rstr.NominationService_List_FullMethodName,
}

var Calls = append([]string{
	rstr.TenantService_Get_FullMethodName,
	rstr.FrontService_WhoseHost_FullMethodName,
	rstr.ConnectionService_List_FullMethodName,
	rstr.ConnectionService_Get_FullMethodName,
	// The client secret a connection keeps, at the exchange it is spent in
	// (`cli.LoginMethods` says why it is held always).
	rstr.ConnectionService_Reveal_FullMethodName,
	rstr.IdentityService_Get_FullMethodName,
	// A first sign-in's link, as itself: the account a provider vouched for,
	// written onto somebody already here who has none there
	// (`arrives.Providers`). Held across the tenant, as whoever links
	// somebody else holds it.
	rstr.IdentityService_Add_FullMethodName,
	// Whether the person an invitation names has arrived yet
	// (`cli.LoginMethods` says why).
	rstr.HolderService_SignsIn_FullMethodName,
	// Whether an address's domain routes to the connection somebody arrived
	// through, for a tenant at `config.enrol: domains` (`cli.LoginMethods`
	// says why it is held always).
	rstr.FrontService_WhereFrom_FullMethodName,
	rstr.VouchService_Verify_FullMethodName,
	rstr.VouchService_Delegate_FullMethodName,
	// Setting an authenticator app up as a step of a sign-in, where the
	// tenant says a password is no way in on its own and the person has no
	// second factor (`config.second_factor`, #760): the attempt `Delegate` or
	// `Redeem` answered, and nobody named, so it widens nothing.
	rstr.VouchService_Enrol_FullMethodName,
	rstr.VouchService_Accept_FullMethodName,
	rstr.VouchService_Link_FullMethodName,
	rstr.VouchService_Redeem_FullMethodName,
	// A link that deletes the signed-in person's account and signs nobody in,
	// minted about them and mailed to an address of theirs, and spent from
	// that mailbox (`/leave`).
	rstr.VouchService_LeaveLink_FullMethodName,
	rstr.VouchService_Leave_FullMethodName,
	rstr.DelegationService_Revoke_FullMethodName,
	rstr.CredentialService_Issue_FullMethodName,
	// The link that confirms an address, minted by this app as itself and
	// mailed (`verify`), and spent by what its page posts. `Claim` is here
	// and not on [Methods]: it answers the link to its caller, and through
	// the page's road that caller was a browser.
	rstr.EmailService_Claim_FullMethodName,
	rstr.EmailService_Confirm_FullMethodName,

	// What a tenant's profile setting fills at a sign-in here, as the Login
	// App's does (`cli.LoginMethods` says why it is held always).
	rstr.HolderService_Fill_FullMethodName,

	// Moving somebody to the claim their connection now names, at their next
	// sign-in here (`cli.LoginMethods` says why it is held always).
	rstr.IdentityService_Resubject_FullMethodName,

	// The address a directory hands over at a sign-in here, written down on
	// that directory's word (`arrives.Providers.attest`; `cli.LoginMethods`
	// says why it is held always). It was missing from this list, and the
	// write's failure is not a failure -- the sign-in worked -- so a sign-in
	// here never wrote the address down, and nothing said so.
	rstr.EmailService_Attest_FullMethodName,
}, Methods...)

// EnvSecret resolves `env:NAME` and refuses every other scheme. A second scheme
// -- a file, a secrets manager -- is a deployment's to add through
// [Config.Secret]; roster's own vocabulary for a row's reference is this one.
// It is the row's own, and not the configuration file's: a value of the file
// kept somewhere else is the loader's to read, written `${env:NAME}` or
// `${file:/path}`.
//
// Its refusals name **no app**, though this package is one. Three things call
// it -- the account app, the directory and the Login App -- and a message that
// said `account:` to somebody running `roster login serve` has told them to go
// and read about a setting their deployment may not have. The caller says
// which setting; this says what is wrong with the reference.
func EnvSecret(ref string) (string, error) {
	name, ok := strings.CutPrefix(ref, "env:")
	if !ok || name == "" {
		// **Not repeated.** What is written where a reference belongs and is
		// not one is, more often than anything else, the secret itself -- and
		// this refusal is a line in a start-up log. It quoted the value, so
		// the mistake this exists to catch put the secret where logs are kept
		// (#276). A reference that does resolve to a name is quoted below: a
		// name is not a secret.
		return "", errors.New("secret_ref: only env:NAME is understood here, and what is written is not that. " +
			"it is not repeated, since a secret written where a reference belongs is what this usually is")
	}
	v, ok := os.LookupEnv(name)
	if !ok {
		return "", fmt.Errorf("secret_ref %q: %s is not set", ref, name)
	}

	return v, nil
}

// ErrUnknownHost is a name this app serves nobody under.
var ErrUnknownHost = errors.New("account: no operator here serves this name")

// tenant is one tenant this app fronts, resolved once at start.
type tenant struct {
	id    pdid.Id
	alias string
	key   string

	// at is what every call about this tenant declares with `roster-at`: the
	// tenant itself, when the key is a deployment key narrowed to whoever the
	// tenant nominated. Empty for a tenant key, which is in its tenant already.
	at string

	// routedOnly is whether the tenant says its domains' people sign in
	// through their domain's connection only (`TenantConfig.routed_only`): set
	// on the copy [App.tenantOf] keeps for a name, read beside the name and
	// believed as long, so the form asks it before anybody is looked for at
	// no read of its own.
	routedOnly bool

	// name is what the tenant is called, read beside `routedOnly` and kept as
	// long: what an authenticator app set up in a sign-in here is listed as
	// (`frontdoor.Config.Issuer`).
	name string
}

// on is a context whose calls go out as this tenant's: its key, and the tenant
// named when the key needs narrowing.
func (t *tenant) on(ctx context.Context) context.Context {
	return context.WithValue(ctx, keyKey{}, cred{key: t.key, at: t.at})
}

// App is the front door.
type App struct {
	c      Config
	conn   *grpc.ClientConn
	roster rstr.Client
	front  rstr.FrontServiceClient
	vouch  rstr.VouchServiceClient
	door   *frontdoor.Door

	// ten is which tenants this app fronts, and with what a call about each
	// goes out, as roster says ([App.fronted], [App.found]).
	ten *tenancy.Tenancy

	mu      sync.RWMutex
	byId    map[pdid.Id]*tenant
	byAlias map[string]*tenant

	// hosts is which tenant a name resolved to, asked of roster once per name
	// and remembered. A negative answer is remembered too, briefly, so that a
	// crawler cannot make every request a round trip.
	hosts sync.Map // front.Hostname(host) -> hostAnswer

	// misses counts the names nobody is served at, which is what decides when
	// [App.forget] sweeps.
	misses atomic.Int64

	// arrives is the relying-party half: the `Connection` rows, the discovery,
	// the exchange and the enrolment. Shared with the Login App, because both
	// front doors read the same rows and a second copy drifts.
	arrives *arrives.Providers

	// devices is every terminal waiting to be signed in, by both of its codes.
	// See `device.go` for why the flow is here and not in roster.
	devices *devices

	// out is what this app has mailed lately and what is on its way: the
	// limits `outbox.go` says, which every route to [Config.Mail] asks first.
	out *outbox

	// flows is every sign-in or link started and not yet finished, by state.
	flows *arrives.States[flow]

	// limit counts [limited]'s routes by the address they come from, or is
	// nil where [Config.Limit] says nothing.
	limit *frontdoor.Limiter
}

type hostAnswer struct {
	t     *tenant
	until time.Time
}

// New dials roster once and resolves each key to its tenant, so a key for
// contoso that cannot see contoso is refused at start rather than at somebody's
// first sign-in.
func New(ctx context.Context, c Config) (*App, error) {
	switch {
	case c.Roster == "":
		return nil, errors.New("account: Roster: where the data plane speaks gRPC")
	case c.Connect == nil:
		return nil, errors.New("account: Connect: where the same server speaks Connect over HTTP")
	case len(c.Keys) == 0 && c.Key == "":
		return nil, errors.New("account: Keys or Key: one tenant key per tenant this app fronts, or one deployment key; none is nobody to front")
	case len(c.Keys) > 0 && c.Key != "":
		return nil, errors.New("account: Keys and Key: one way to front tenants, not two")
	case c.Sessions == nil:
		return nil, errors.New("account: Sessions: the cookie is the app's, so the app makes it")
	case strings.HasPrefix(c.Key, rstr.PrefixTenant):
		// `tenancy` reads the shape off the prefix and would take an `rt_`
		// here as its own tenant's; a tenant's own key is said in Keys, by
		// its tenant's alias, as `ldap` says it.
		return nil, fmt.Errorf("account: Key: a tenant's own key (%s) goes in Keys (--tenant-key alias=%s…), by its tenant's alias; Key is one deployment key", rstr.PrefixTenant, rstr.PrefixTenant)
	}
	for alias, key := range c.Keys {
		if !strings.HasPrefix(key, rstr.PrefixTenant) {
			return nil, fmt.Errorf("account: Keys: the key for %q is not a tenant key (%s…), and each of Keys is one", alias, rstr.PrefixTenant)
		}
	}
	if c.Secret == nil {
		c.Secret = EnvSecret
	}
	if c.Enrol == nil {
		c.Enrol = Invited()
	}
	limit, err := frontdoor.NewLimiter(c.Limit)
	if err != nil {
		return nil, fmt.Errorf("account: Limit: %w", err)
	}

	// The credential of every call is whichever tenant's key the context
	// carries, put there by `resolve` from the host the request arrived under.
	// A call made with none goes out with none and is refused by roster, which
	// is the right answer for a request nobody resolved.
	//
	// Dialed as any app dials roster (`tenancy.Dial`), which is also the
	// keepalive `docs/operating.md` tells a follower.
	conn, err := tenancy.Dial(c.Roster, tenancy.Dialing{
		Insecure: c.Insecure,
		Options: auth.Inject(auth.ProviderFunc(func(ctx context.Context) context.Context {
			if k, ok := keyOf(ctx); ok {
				ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+k.key)
				if k.at != "" {
					ctx = metadata.AppendToOutgoingContext(ctx, front.HeaderAt, k.at)
				}
			}

			return ctx
		})),
	})
	if err != nil {
		return nil, fmt.Errorf("account: %w", err)
	}

	a := &App{
		c:       c,
		conn:    conn,
		roster:  rstr.NewClient(conn),
		front:   rstr.NewFrontServiceClient(conn),
		vouch:   rstr.NewVouchServiceClient(conn),
		byId:    map[pdid.Id]*tenant{},
		byAlias: map[string]*tenant{},
		flows:   arrives.Held[flow](),
		devices: held(),
		out:     newOutbox(),
		limit:   limit,
	}
	a.arrives = arrives.New(arrives.WithFront(a.roster, a.front), c.Secret)
	a.arrives.SlackAPI = c.SlackAPI
	a.arrives.GitHub = c.GitHub
	a.arrives.Microsoft = c.Microsoft
	a.arrives.Google = c.Google
	a.arrives.PrivateHosts = c.PrivateHosts

	a.ten, err = tenancy.New(tenancy.Config{Conn: conn, Key: c.Key, Keys: c.Keys, Now: clock})
	if err != nil {
		conn.Close()

		return nil, fmt.Errorf("account: %w", err)
	}
	if err := a.fronted(ctx); err != nil {
		conn.Close()

		return nil, err
	}

	a.door, err = frontdoor.New(frontdoor.Config{
		Sessions:   c.Sessions,
		Vouch:      rstr.NewVouchServiceClient(conn),
		Delegation: rstr.NewDelegationServiceClient(conn),
		Methods:    Methods,
		Tenant: func(ctx context.Context, host string) (*rstr.VouchTenant, error) {
			t, err := a.tenantOf(ctx, host)
			if err != nil {
				return nil, frontdoor.ErrUnknownHost
			}

			return rstr.VouchTenant_builder{Id: t.id.Bytes()}.Build(), nil
		},
		// And held to it: every tenant is here at names of its own, and a
		// browser's cookie goes to all of them.
		TenantOf: func(ctx context.Context, host string) (pdid.Id, error) {
			t, err := a.tenantOf(ctx, host)
			if err != nil {
				return pdid.Nil, frontdoor.ErrUnknownHost
			}

			return t.id, nil
		},
		// Where the people at a typed address sign in, for a tenant that says
		// its domains' people sign in through their domain's connection only:
		// read off the tenant `resolve` put here, which `tenantOf` read the
		// setting with, so a tenant that has not said it is asked nothing more.
		Routed: func(ctx context.Context, address string) (*frontdoor.Routed, error) {
			t, ok := tenantFrom(ctx)
			if !ok || !t.routedOnly {
				return nil, nil
			}
			r, err := a.arrives.Typed(t.on(ctx), t.id.Bytes(), address)
			if err != nil || r == nil {
				return nil, err
			}

			return &frontdoor.Routed{Connection: r.Connection, Said: r.Sentence()}, nil
		},
		// What an authenticator app set up in a sign-in here is listed as:
		// the tenant's name, or its alias, as the page's own set-up says it.
		Issuer: func(ctx context.Context) string {
			t, ok := tenantFrom(ctx)
			if !ok {
				return ""
			}
			if t.name != "" {
				return t.name
			}

			return t.alias
		},
	})
	if err != nil {
		conn.Close()

		return nil, err
	}

	return a, nil
}

// Close hangs up.
func (a *App) Close() error { return a.conn.Close() }

// Handler is the whole app on one mux.
//
// The two forms and the sign-out at `/session`, and which session the browser
// holds at its `GET`, by the name the page's store goes by; `/login` and
// `/callback` for a
// provider's round trip, `/ways` for the same round trip by somebody already
// signed in who is attaching a second account; `/providers` for what the
// sign-in page draws; every `/roster.*` call handed on as the person; and the
// page itself under everything else.
func (a *App) Handler() http.Handler {
	m := http.NewServeMux()

	m.Handle("/session", a.door.Handler())
	m.Handle("/session/", a.door.Handler())
	// Which session this browser holds, by the name the page's store goes by
	// for it (`frontdoor.Door.Which`): asked before the page draws, and again
	// when a call is refused for its session.
	m.Handle("GET /session", a.door.Which())
	m.HandleFunc("GET /providers", a.providers)
	m.HandleFunc("GET /login", a.login)
	m.HandleFunc("POST /ways", a.addWay)

	// A terminal, which has no browser and no credential: `device.go`.
	m.HandleFunc("POST /device/begin", a.deviceBegin)
	// No method on the pattern: one would leave every other method to the page
	// below, and a poll asked by its address is told so ([App.devicePoll]).
	m.HandleFunc("/device/poll", a.devicePoll)
	m.HandleFunc("GET /device", a.devicePage)
	m.HandleFunc("GET /device/pending", a.devicePending)
	m.HandleFunc("POST /device/approve", a.deviceApprove)
	m.HandleFunc("GET /callback/{tenant}/{connection}", a.callback)
	m.HandleFunc("POST /recover", a.recover)
	// A mailed link is a `GET` that asks and a `POST` that does: see
	// [App.asking].
	m.HandleFunc("GET /redeem", a.asking(redeemAsk))
	m.HandleFunc("POST /redeem", a.redeem)
	// The second proof a recovery asks where the tenant lists one this page
	// takes ([App.redeemSecond]): the second half of `POST /redeem`.
	m.HandleFunc("POST /redeem/second", a.redeemSecond)
	m.HandleFunc("GET /invited", a.asking(invitedAsk))
	m.HandleFunc("POST /invited", a.invited)
	m.HandleFunc("POST /verify", a.verify)
	m.HandleFunc("POST /claim", a.claim)
	m.HandleFunc("POST /prove", a.prove)
	m.HandleFunc("GET /confirm", a.asking(confirmAsk))
	m.HandleFunc("POST /confirm", a.confirm)
	m.HandleFunc("POST /leave/link", a.leaveLink)
	m.HandleFunc("GET /leave", a.leaving)
	m.HandleFunc("POST /leave", a.leave)
	// Every `/roster.<Service>/<Method>` is the page speaking Connect to this
	// origin, handed on as the person; everything else is the page itself. One
	// handler for both because `ServeMux` matches a prefix only up to a slash,
	// and a service name has a dot where the slash would be.
	proxy := a.door.Proxy(a.c.Connect, a.bearer)
	page := a.c.Static
	if page == nil {
		page = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "roster account: no page is configured; the API is at /session, /providers and /roster.*", http.StatusNotFound)
		})
	}
	m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/roster.") {
			proxy.ServeHTTP(w, r)
			return
		}
		page.ServeHTTP(w, r)
	})

	// Whatever changes something is asked by this origin's own page, or by
	// what is not a browser; and no page here is drawn inside another's.
	//
	// And where the deployment says, a try is counted against the address it
	// came from before anything else is done with it ([Config.Limit]): before
	// `resolve` as well, which may ask roster whose a name is.
	return a.limit.Only(a.resolve(frontdoor.Guard(m)), limited...)
}

// limited is what [Config.Limit] counts here: every request by somebody not
// signed in that tries a secret, starts a provider's round trip or has mail
// sent.
//
//   - the first form and its continuation, which roster checks a secret at
//     and counts the lockout by (`frontdoor.Door.Handler`), and an
//     authenticator app set up between the two, which writes a seed;
//   - a provider's round trip begun to sign in, held open here for ten
//     minutes, as many as `arrives.StatesHeld`;
//   - a recovery asked for, which mails a link;
//   - a mailed link spent: one that recovers an account, and the second
//     proof that recovery may ask, which roster checks a secret at and counts
//     as it counts the second form; one that confirms an address, one that
//     deletes an account, and an invitation, which whoever asked delivered.
//     Each is a secret, and its page (the `GET`) spends nothing and asks
//     roster nothing;
//   - a terminal asking for a code, which is held here for a quarter of an
//     hour, as many as [TerminalsWaiting], as a provider's round trip is.
//
// Not what a signed-in person does -- `/ways`, `/verify`, `/claim`, `/prove`,
// `/leave/link`, a terminal approved, the page's own calls to roster -- which
// a session they already hold stands behind; not what a provider sends a
// browser back with (`/callback`); not a terminal's poll, which tries nothing
// that can be guessed (a device code is twenty-four random bytes), asks
// roster nothing, and comes every few seconds from a client that reads RFC
// 8628's answers, of which `429` is none; not the page and its assets.
var limited = []string{
	"POST /session",
	"POST /session/continue",
	"POST /session/enrol",
	"GET /login",
	"POST /recover",
	"POST /redeem",
	"POST /redeem/second",
	"POST /invited",
	"POST /confirm",
	"POST /leave",
	"POST /device/begin",
}

// resolve puts the tenant a request is about -- and its key -- in the context,
// so that everything below makes its calls as that operator's front door.
//
// A name this app serves nobody under is not refused here: the page is still
// served, and it is the page that says so, from `/providers`.
func (a *App) resolve(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if t, err := a.tenantOf(ctx, r.Host); err == nil {
			ctx = withTenant(ctx, t)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// forget remembers, for a few seconds, that nobody is served at `name` -- so a
// burst for a name that is not here asks roster once rather than once each.
//
// And sweeps what has run out, every so often. A `Host` header is whatever the
// client wrote, so this was a map that grew by one entry per name anybody ever
// sent and was never read again; now an entry lasts its ten seconds and is gone.
func (a *App) forget(name string) {
	a.hosts.Store(name, hostAnswer{until: time.Now().Add(10 * time.Second)})
	if a.misses.Add(1)%256 != 0 {
		return
	}

	now := time.Now()
	a.hosts.Range(func(k, v any) bool {
		if h := v.(hostAnswer); h.t == nil && now.After(h.until) {
			a.hosts.Delete(k)
		}

		return true
	})
}

// whoseHost is `FrontService.WhoseHost` about a name, asked as [tenantOf] says:
// with the deployment key, or with each tenant's key until one claims it. A
// name none claims is the last refusal, `NotFound` like any other.
func (a *App) whoseHost(ctx context.Context, name string) (*rstr.FrontWhoseHostResponse, error) {
	req := rstr.FrontWhoseHostRequest_builder{Host: name}.Build()
	if a.c.Key != "" {
		return a.front.WhoseHost(withKey(ctx, a.c.Key), req)
	}

	ts := a.tenants()
	slices.SortFunc(ts, func(l, r *tenant) int { return strings.Compare(l.alias, r.alias) })

	err := status.Error(codes.NotFound, "Host not found")
	for _, t := range ts {
		var res *rstr.FrontWhoseHostResponse
		res, err = a.front.WhoseHost(withKey(ctx, t.key), req)
		if status.Code(err) != codes.NotFound {
			return res, err
		}
	}

	return nil, err
}

// tenantOf is which operator a name means, asked of roster once and remembered.
//
// Asked with the deployment key where there is one, which roster answers about
// every name. With a tenant key per tenant ([Config.Keys]) it is asked with
// each in turn until one claims the name: roster answers a caller held by a
// tenant about that tenant's names and no other's (`server/front`), so a key
// of one tenant asking about another's name is told nobody claims it. It was
// asked with any one of them, which was right while `WhoseHost` answered
// every caller about every name. A name is one tenant's, so at most one key
// claims it; they are asked in the order of their tenants' aliases, so which
// is asked first does not hang on a map's.
func (a *App) tenantOf(ctx context.Context, host string) (*tenant, error) {
	name := front.Hostname(host)
	if v, ok := a.hosts.Load(name); ok {
		h := v.(hostAnswer)
		if time.Now().Before(h.until) {
			if h.t == nil {
				return nil, ErrUnknownHost
			}

			return h.t, nil
		}
	}

	res, err := a.whoseHost(ctx, name)
	if err != nil {
		if status.Code(err) == codes.NotFound || status.Code(err) == codes.InvalidArgument {
			a.forget(name)

			return nil, ErrUnknownHost
		}

		return nil, err
	}

	id, err := pdid.From(res.GetTenant())
	if err != nil {
		return nil, err
	}
	t, ok := a.tenant(id)
	if !ok && a.c.Key != "" {
		// A tenant this app was put into after it last read its nominations,
		// asked of `tenancy` with no key of this app's on the context: what
		// `ctx` carries is the host's tenant's, where it carries one, and
		// `tenancy` writes its own reads' metadata while this connection's
		// provider appends a key wherever [keyOf] finds one -- two
		// `authorization`. The request's deadline is kept.
		if t, ok, err = a.found(withKey(ctx, ""), id); err != nil {
			return nil, err
		}
	}
	if !ok {
		// roster serves this name for an operator this app holds no key for:
		// nobody to act as, so the same answer as a name nobody serves.
		a.forget(name)

		return nil, ErrUnknownHost
	}

	// And the one setting the sign-in form asks before anybody is looked for
	// (`routed_only`, `frontdoor.Config.Routed`), read beside the name and kept
	// as long: one read a name a minute, the Login App's (`login/at.go`), and
	// none at a sign-in. On a copy, since the tenant is every name's.
	tn, err := a.roster.Tenant().Get(t.on(ctx), rstr.TenantGetRequest_builder{
		Ref:    rstr.TenantRef_builder{Id: t.id.Bytes()}.Build(),
		Select: rstr.TenantSelect_builder{Name: proto.Bool(true), Config: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, fmt.Errorf("what %s says of where its people sign in: %w", t.alias, err)
	}
	held := *t
	held.routedOnly = tn.GetConfig().GetRoutedOnly()
	held.name = tn.GetName()
	a.hosts.Store(name, hostAnswer{t: &held, until: time.Now().Add(time.Minute)})

	return &held, nil
}

// bearer is the credential a proxied call goes out with: the key of the tenant
// this request resolved to.
func (a *App) bearer(ctx context.Context, host string) (frontdoor.Bearer, error) {
	t, ok := tenantFrom(ctx)
	if !ok {
		return frontdoor.Bearer{}, ErrUnknownHost
	}

	return frontdoor.Bearer{Token: t.key, At: t.at}, nil
}

// providers is what the sign-in page draws: which operator this is, and the
// providers their people arrive through. Public fields only -- the issuer is
// where a browser is about to be sent anyway -- and never `secret_ref`.
func (a *App) providers(w http.ResponseWriter, r *http.Request) {
	t, ok := tenantFrom(r.Context())
	if !ok {
		http.Error(w, "no operator here serves this name", http.StatusNotFound)
		return
	}

	cs, err := a.connections(r.Context(), t)
	if err != nil {
		fmt.Fprintf(os.Stderr, "account: providers for %s: %v\n", t.alias, err)
		http.Error(w, "cannot read providers", http.StatusBadGateway)
		return
	}

	tn, err := a.roster.Tenant().Get(t.on(r.Context()), rstr.TenantGetRequest_builder{
		Ref: rstr.TenantRef_builder{Id: t.id.Bytes()}.Build(),
		Select: rstr.TenantSelect_builder{
			// What the page draws of the tenant, and no more: this is answered
			// to anybody, and it answered the tenant's labels too, which are
			// where a deployment puts what the schema does not name.
			Alias: proto.Bool(true), Name: proto.Bool(true),
			Config: proto.Bool(true),
		}.Build(),
	}.Build())
	if err != nil {
		http.Error(w, "cannot read the operator", http.StatusBadGateway)
		return
	}

	type provider struct {
		Name   string `json:"name"`
		Issuer string `json:"issuer"`
	}
	out := struct {
		Tenant struct {
			Alias string `json:"alias"`
			Name  string `json:"name"`
		} `json:"tenant"`
		Providers []provider `json:"providers"`
		Password  bool       `json:"password"`

		// Whether a terminal may ask for a key here, so the page draws that
		// section only where it would work rather than offering a form whose
		// every answer is a 501.
		Terminal bool `json:"terminal"`

		// Whether the tenant lets its people delete their own account
		// (`TenantConfig.leave`), so the page draws that section where roster
		// would do it and nowhere else -- with `MeService.Get`'s
		// `provisioned_through`, which names the people it would not.
		Leave bool `json:"leave"`
		// What roster says, and not this app's guess. It was `true` here for as
		// long as this endpoint existed, which made a tenant whose people all
		// arrive through a directory draw a form nobody could use.

		// Whether a recovery link can be had here: the tenant offers passwords,
		// which is what a link ends in (`vouch.Offers`), and this deployment
		// can deliver one.
		Recover bool `json:"recover"`

		// Whether a link that deletes an account can be had here: the tenant
		// lets its people leave, and this deployment can deliver one. It is
		// the road to deleting an account for somebody whose way in cannot say
		// when it asked them, so the page offers it only where it would arrive
		// -- and where it would not, says whoever runs the tenant deletes it.
		LeaveLink bool `json:"leaveLink"`

		// Whether the tenant says a password signs nobody in without a second
		// factor beside it (`TenantConfig.second_factor`), so the page says so
		// above the second factors of somebody with a password and none.
		// roster's word, read with the rest; what the page does with it is the
		// page's.
		SecondFactor bool `json:"secondFactor"`

		// Whether the tenant lets its people keep recovery codes
		// (`TenantConfig.recovery_codes`), so the page offers to make a set
		// beside a second factor of somebody's own. roster's word, as the one
		// above is; roster refuses a set where it does not hold.
		RecoveryCodes bool `json:"recoveryCodes"`
	}{
		Password: tn.OffersPassword(), Providers: []provider{}, Terminal: a.c.Terminal, Leave: tn.GetConfig().GetLeave(),
		Recover:   tn.OffersPassword() && a.c.Mail != nil,
		LeaveLink: tn.GetConfig().GetLeave() && a.c.Mail != nil,

		SecondFactor:  tn.GetConfig().GetSecondFactor(),
		RecoveryCodes: tn.GetConfig().GetRecoveryCodes(),
	}
	out.Tenant.Alias = tn.GetAlias()
	out.Tenant.Name = tn.GetName()
	for _, c := range cs {
		out.Providers = append(out.Providers, provider{Name: c.GetName(), Issuer: c.GetIssuer()})
	}

	w.Header().Set("content-type", "application/json")
	w.Header().Set("cache-control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// connections is the tenant's providers, read with the tenant's own key.
func (a *App) connections(ctx context.Context, t *tenant) ([]*rstr.Connection, error) {
	return a.arrives.Connections(t.on(ctx), t.id)
}

// origin is where a provider sends the browser back under: `Base` if the
// deployment named one, else this request's own origin. Each connection's
// redirect is a path of its own beneath it (`arrives.Trip`), which is what a
// deployment registers with that provider:
// `https://contoso.example/callback/contoso/entra`.
func (a *App) origin(r *http.Request) string {
	if a.c.Base != nil {
		return a.c.Base.String()
	}

	return a.scheme(r) + "://" + r.Host
}

// scheme is how this app is reached, where no `Base` says: `https`, wherever
// its own cookies are `Secure`.
//
// It was what the request said of itself -- `https` if the connection was TLS
// or `X-Forwarded-Proto` said so, and `http` otherwise. Behind what terminates
// TLS the connection never is, and the header is whoever sent the request's to
// write or leave out; so a recovery link a stranger asked for went out as
// `http://`, and so did the address a provider is told to send a browser back
// to (#277). An app whose cookies are `Secure` works over `https` and nothing
// else, so that is what it says, whatever a request says. A development rig,
// which said its cookies are not, is read as it was.
func (a *App) scheme(r *http.Request) string {
	if !a.c.InsecureCookie || r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		return "https"
	}

	return "http"
}

// A flow is one round trip to a provider, started and not yet finished. It is
// held by state in an [arrives.States]; the cookie below binds the browser to
// it, so a callback carrying a state this browser did not start is refused.
type flow struct {
	tenant *tenant
	trip   *arrives.Trip
	link   bool
	who    pdid.Id // for a link: whose account is being added to

	// next is where the browser goes back to when the sign-in was started from
	// the tenant's user console rather than from this page: that console's own
	// origin, checked to be the tenant's before the round trip, and nil for a
	// sign-in that ends here.
	next *url.URL

	// code is a terminal's code the page held when the sign-in was started
	// from it, for the page the browser comes back to to fill in (#767):
	// trimmed, in capitals, kept only where it is shaped like one
	// ([shapedCode]) and never looked up. Only a sign-in that ends here
	// carries one -- not a link, nor one started from the user console, which
	// has nowhere to put it -- and only to the end that leaves somebody signed
	// in at this page; a refusal drops it, and the code is good until it
	// lapses. Held here, under the state cookie, and in no address the
	// directory sees.
	code string
}

// stateCookie is the round trip's cookie, by the name [App.stateName] gives it.
const stateCookie = "account_state"

// stateName is the name the round trip's cookie goes by: `__Host-` in front of
// it wherever cookies are `Secure`, which is everywhere but a development rig.
//
// The session's cookie has always had the prefix, so that another host of the
// same domain cannot write one over it. This one had not, and it is what a
// callback is held to: a host beside this one could set it, and with it choose
// which of its own round trips a browser's callback finished (#277).
func (a *App) stateName() string {
	if a.c.InsecureCookie {
		return stateCookie
	}

	return "__Host-" + stateCookie
}

// login starts a sign-in through one of the tenant's providers.
//
// `?connection=entra` names it; left out, a tenant with exactly one provider
// goes there, and one with several is asked, since guessing would send a
// person to a directory they are not in.
//
// `&next=https://contoso.example` is the user console saying the browser came
// from it: the round trip ends there instead of here, with a link roster
// minted for that name (`VouchAcceptRequest.at`). See [App.nextOf] for what is
// accepted.
//
// `&again=1` asks the provider to authenticate them again rather than remember
// them, for a sign-in that has to be a moment ago -- the page asks for one
// before somebody deletes their account (`MeService.Leave`). What the provider
// answers is what is believed, and one that takes no such request -- GitHub,
// Google -- is asked nothing more ([arrives.Providers.Begin]).
//
// `&user_code=WDJB-MJHT` is the page saying it holds a terminal's code, from
// the complete address somebody followed before signing in: the round trip
// ends at the page with it again, for the page to fill in ([flow]'s `code`).
func (a *App) login(w http.ResponseWriter, r *http.Request) {
	a.start(w, r, false, pdid.Nil)
}

// present is who roster says is at this browser, asked now: `Me.Get` through
// the delegation their session holds.
//
// # Why the cookie is not asked
//
// The sealed cookie says who signed in, and it opens until its own clock runs
// out. Whether that sign-in still stands is roster's to say: signed out of,
// signed out everywhere, suspended, erased -- each ends the delegation there
// and none of them reaches a cookie. A call the page makes of roster goes as
// the person and is refused by all of those. What this app does for the person
// **with its own key** has to ask the same thing first, or it is the one road
// a session that ended still walks: it linked a provider's account, claimed an
// address and answered whether a password was theirs, from any copy of the
// cookie (#277).
//
// And the answer says what they may do of their own accord ([lets]), which is
// the second thing a write made for them has to ask.
func (a *App) present(r *http.Request, t *tenant) (*rstr.MeGetResponse, bool) {
	as, err := a.door.Acting(r.Context(), r)
	if err != nil {
		return nil, false
	}

	me, err := rstr.NewMeServiceClient(a.conn).Get(t.on(as), rstr.MeGetRequest_builder{}.Build())
	if err != nil || len(me.GetId()) == 0 {
		return nil, false
	}

	return me, true
}

// lets is whether roster lets somebody call `method` themselves: a role of
// theirs names it, or it is among what everybody of their tenant does to their
// own account (`MeGetResponse.own`).
//
// Asked before this app writes for them with its own key, which is bound the
// method for everybody: a tenant that took a method out of `self-service` has
// turned it off for its people (`docs/usage/permissions.md`), and that was the
// page's button and nothing behind it.
func lets(me *rstr.MeGetResponse, method string) bool {
	return slices.Contains(me.GetOwn(), method) ||
		slices.ContainsFunc(me.GetMethods(), func(v string) bool { return frame.Covers(v, method) })
}

// addWay is the same round trip by somebody already signed in, attaching what
// the provider proves to **their** account. The session says whose; the
// request never does.
//
// Somebody roster says is there, and may ([App.present], [lets]).
func (a *App) addWay(w http.ResponseWriter, r *http.Request) {
	t, ok := tenantFrom(r.Context())
	if !ok {
		http.Error(w, "no operator here serves this name", http.StatusNotFound)
		return
	}
	me, ok := a.present(r, t)
	if !ok {
		http.Error(w, "no", http.StatusForbidden)
		return
	}
	if !lets(me, rstr.IdentityService_Attest_FullMethodName) {
		http.Error(w, "your organisation does not let its people connect an account themselves", http.StatusForbidden)
		return
	}
	who, err := pdid.From(me.GetId())
	if err != nil {
		http.Error(w, "no", http.StatusForbidden)
		return
	}

	a.start(w, r, true, who)
}

func (a *App) start(w http.ResponseWriter, r *http.Request, link bool, who pdid.Id) {
	ctx := r.Context()
	t, ok := tenantFrom(ctx)
	if !ok {
		http.Error(w, "no operator here serves this name", http.StatusNotFound)
		return
	}

	name := r.URL.Query().Get("connection")
	if name == "" {
		cs, err := a.connections(ctx, t)
		if err != nil || len(cs) != 1 {
			http.Error(w, "connection: which provider", http.StatusBadRequest)
			return
		}
		name = cs[0].GetName()
	}

	// Where the browser came from, when it came from the tenant's user console:
	// checked **before** the round trip, because an open redirect with a way in
	// attached is worse than one without.
	next, err := a.nextOf(ctx, r.URL.Query().Get("next"), t)
	if err != nil {
		http.Error(w, "next: "+err.Error(), http.StatusBadRequest)
		return
	}

	// A terminal's code the page held, carried back to it -- by a sign-in that
	// ends at this page, and in the shape of one or not at all: one that is not
	// is dropped and nothing is said, and none is looked up here, where nobody
	// is signed in to count a wrong one against.
	code := ""
	if !link && next == nil {
		code = shapedCode(r.URL.Query().Get("user_code"))
	}

	state, err := arrives.Nonce()
	if err != nil {
		http.Error(w, "cannot start", http.StatusInternalServerError)
		return
	}
	trip, err := a.arrives.Begin(t.on(ctx), t.id, t.alias, name, a.origin(r), state, !link && r.URL.Query().Get("again") == "1")
	if err != nil {
		if status.Code(err) == codes.NotFound {
			http.Error(w, "connection: no such provider here", http.StatusNotFound)
			return
		}
		fmt.Fprintf(os.Stderr, "account: %s/%s: %v\n", t.alias, name, err)
		http.Error(w, "cannot start", http.StatusInternalServerError)
		return
	}
	if !a.flows.Put(state, flow{tenant: t, trip: trip, link: link, who: who, next: next, code: code}, 10*time.Minute) {
		// As many round trips are under way as this holds (`arrives.StatesHeld`).
		w.Header().Set("retry-after", "30")
		http.Error(w, "too many sign-ins are under way here; try again in a moment", http.StatusServiceUnavailable)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     a.stateName(),
		Value:    state,
		Path:     "/",
		HttpOnly: true,
		Secure:   !a.c.InsecureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   600,
	})
	http.Redirect(w, r, trip.URL, http.StatusFound)
}

// callback finishes the round trip: at the URL registered for the connection
// the flow went to, which is the one it has to come back to (`arrives.Trip`).
//
// A sign-in that ends here ends at the page, and at the page with the
// terminal's code where the flow carries one ([codeAt]): after `Accept` has
// made the session, and nowhere else. Every other end -- each refusal, a
// link's `/?link=…`, the user console's `next` -- carries none.
func (a *App) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	http.SetCookie(w, &http.Cookie{Name: a.stateName(), Path: "/", MaxAge: -1, HttpOnly: true, Secure: !a.c.InsecureCookie})

	state := r.URL.Query().Get("state")
	c, err := r.Cookie(a.stateName())
	if err != nil || state == "" || c.Value != state {
		// One answer for a missing cookie, a missing parameter and a
		// mismatch: saying which would tell whoever sent this browser how far
		// they got.
		http.Error(w, "no", http.StatusBadRequest)
		return
	}
	f, ok := a.flows.Take(state)
	if !ok {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}

	as := f.tenant.on(ctx)

	who, err := a.arrives.Claim(as, f.trip, r)
	if err != nil {
		if errors.Is(err, arrives.ErrUnfinished) {
			fmt.Fprintf(os.Stderr, "account: %s: %v\n", f.tenant.alias, err)
			http.Error(w, "cannot finish", http.StatusInternalServerError)
			return
		}
		fmt.Fprintf(os.Stderr, "account: %s: a provider's answer was refused: %v\n", f.tenant.alias, err)
		http.Error(w, "no", http.StatusBadRequest)
		return
	}

	if f.link {
		// Written **as the person**, through the delegation their session
		// holds now, and not with this app's key as it was: the provider has
		// proved the subject, which is this app's part; whether they are still
		// signed in, and whether their tenant lets them, is roster's, and a
		// write made as them is asked both. A round trip is ten minutes long,
		// and one begun before somebody signed out finished after it.
		//
		// `Attest`, which is taken only through a delegation whose app holds
		// it across the tenant: this app's role is roster's reason to believe
		// the round trip happened (`server/core`, `identity.go`).
		err := status.Error(codes.Unauthenticated, "nobody is signed in")
		if now, ok := a.door.Who(ctx, r); ok && now == f.who {
			var theirs context.Context
			if theirs, err = a.door.Acting(ctx, r); err == nil {
				_, err = a.roster.Identity().Attest(f.tenant.on(theirs), rstr.IdentityAttestRequest_builder{
					Holder:   rstr.HolderRef_builder{Id: f.who.Bytes()}.Build(),
					Provider: who.Provider,
					Subject:  who.Subject,
				}.Build())
			}
		}
		// Back to the page, whichever way it went, with a word for it.
		//
		// A browser is here because somebody pressed *connect* on their own
		// account page and has been to a directory and back; a plain-text status
		// leaves them on a page with their answer and no way back to the account
		// it was about -- and the answer they get most is *taken*, since a
		// provider account already on somebody else's row is the ordinary
		// mistake. The page draws the word in the section the button was in.
		//
		// The statuses are gone rather than moved: there is no caller here but
		// the form, and the success path always redirected.
		why := "error"
		switch status.Code(err) {
		case codes.OK:
			why = "ok"
		case codes.FailedPrecondition:
			// They are one of a domain's people, whose tenant says they sign
			// in through their domain's connection, and this is another:
			// roster writes them no account at it (`server/core/routed.go`).
			why = "routed"
		case codes.AlreadyExists:
			// Either the account is on a row already, theirs or somebody
			// else's, or they have another account at this provider: roster
			// answers both as a row that exists already, and the page says
			// which.
			why = "taken"
			if _, err := a.roster.Identity().Get(as, rstr.IdentityGetRequest_builder{
				Ref: rstr.IdentityRef_builder{
					Subject: rstr.IdentityRefBySubject_builder{
						TenantId: f.tenant.id.Bytes(),
						Provider: proto.String(who.Provider),
						Subject:  proto.String(who.Subject),
					}.Build(),
				}.Build(),
			}.Build()); status.Code(err) == codes.NotFound {
				why = "already"
			}
		default:
			fmt.Fprintf(os.Stderr, "account: link %s/%s: %v\n", who.Provider, who.Subject, err)
		}
		http.Redirect(w, r, "/?link="+why+"&at="+url.QueryEscape(who.Provider), http.StatusFound)

		return
	}

	// Somebody this tenant has never seen is the one decision that is not
	// roster's and not this package's: [Enrol].
	if err := a.known(as, &who); err != nil {
		if errors.Is(err, ErrUninvited) {
			http.Error(w, "this account has not been invited", http.StatusForbidden)
			return
		}
		if errors.Is(err, arrives.ErrUnlinked) {
			// Somebody the tenant has, whose first link is not this app's to
			// write: they hold more than it does. A refusal like the one
			// above, and not this app failing -- `arrives` has said in the
			// log what an administrator links.
			http.Error(w, "this account is known here and is not linked yet; "+
				"an administrator of your organisation has to link it for you", http.StatusForbidden)
			return
		}
		if errors.Is(err, arrives.ErrAnotherAccount) {
			// Their address is somebody's here who signs in through this
			// provider already, by another account: a refusal too, and not
			// one this app can end by linking.
			http.Error(w, "somebody here already signs in with another account at this provider, under the address this one carries; "+
				"an administrator of your organisation has to say which account is theirs", http.StatusForbidden)
			return
		}
		if errors.Is(err, arrives.ErrOutsideWindow) {
			http.Error(w, "this account is not available for sign-in", http.StatusForbidden)
			return
		}
		if errors.Is(err, arrives.ErrErased) {
			// Somebody erased, whose account at the provider and whose proved
			// address are theirs until they are forgotten: a refusal too, and
			// not this app failing. One sentence whichever of the two they
			// were found by, and nothing of who they were -- `arrives` has
			// said that in the log, for whoever ends it.
			http.Error(w, "this account was deleted here; "+
				"an administrator of your organisation can bring it back, or let it go", http.StatusForbidden)
			return
		}
		var routed *arrives.Routed
		if errors.As(err, &routed) {
			// Somebody of a domain whose people sign in here through another
			// connection, where the tenant says they do: a refusal too, and
			// the page says which connection.
			http.Error(w, routed.Sentence(), http.StatusForbidden)
			return
		}
		fmt.Fprintf(os.Stderr, "account: %s/%s: %v\n", who.Provider, who.Subject, err)
		http.Error(w, "cannot sign in", http.StatusInternalServerError)
		return
	}

	if f.next != nil {
		// Started from the tenant's user console, which is where the browser
		// goes back to -- carrying a link roster minted for **that name** and
		// that console spends for a session of roster's own. This app keeps a
		// session as well, as `HandOn` says, so the person is signed in at both
		// doors they passed through.
		at := front.Hostname(f.next.Host)
		handed, err := a.door.HandOn(as, w, claimOf(f.tenant, who), at)
		if routed, ok := arrives.RoutedBy(err); ok {
			// roster's refusal of a domain's person through a connection that
			// is not theirs: a page, as below.
			http.Error(w, routed.Sentence(), http.StatusForbidden)
			return
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "account: hand %s/%s on to %s: %v\n", who.Provider, who.Subject, at, err)
			http.Error(w, "cannot sign in", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, f.next.String()+"/callback?link="+url.QueryEscape(handed), http.StatusFound)

		return
	}

	// `Accept` resolves the claim on roster's side and mints the delegation;
	// the session is this app's and says nothing about the provider.
	if err := a.door.Accept(as, w, claimOf(f.tenant, who)); err != nil {
		// A domain's person through a connection that is not theirs, where
		// their tenant says they sign in through their own: roster's refusal,
		// and a page, not this app failing. Any other refusal of `Accept` is
		// answered as it was -- somebody suspended among them.
		if routed, ok := arrives.RoutedBy(err); ok {
			http.Error(w, routed.Sentence(), http.StatusForbidden)
			return
		}
		fmt.Fprintf(os.Stderr, "account: accept %s/%s: %v\n", who.Provider, who.Subject, err)
		http.Error(w, "cannot sign in", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, codeAt(f.code), http.StatusFound)
}

// claimOf is what this app checked at a provider, as roster is handed it.
func claimOf(t *tenant, who arrives.Caller) frontdoor.Claim {
	return frontdoor.Claim{
		Tenant:        t.id.String(),
		Provider:      who.Provider,
		Subject:       who.Subject,
		Authenticated: who.Authenticated,
	}
}

// nextOf is the origin a sign-in started from the user console goes back to,
// or nil for one started here.
//
// The name has to be one **this** tenant answers at -- `WhoseHost`, the same
// lookup that decided which tenant this request is about -- and an origin and
// nothing more, because the route the link is delivered to is the user
// console's to name and not the caller's. One answer for a name nobody serves
// and a name another tenant does: which of the two it was is not the browser's
// to learn at a form strangers reach.
//
// And `https`, wherever this app's own cookies are `Secure`. What is sent
// there is the link that ends in the person's whole session at that console,
// and `/login` is a `GET` anybody can write: `next=http://<the tenant's name>`
// was taken, and the link travelled in the clear (#277).
func (a *App) nextOf(ctx context.Context, v string, t *tenant) (*url.URL, error) {
	if v == "" {
		return nil, nil
	}

	bad := errors.New("an https origin this tenant answers at, and nothing after the host")

	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && !(u.Scheme == "http" && a.c.InsecureCookie)) || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, bad
	}
	// By identifier: each name keeps a copy of its tenant (`tenantOf`).
	at, err := a.tenantOf(ctx, u.Host)
	if err != nil || at.id != t.id {
		return nil, bad
	}

	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

// known makes sure the claim names somebody here, enrolling them if the
// deployment's policy says so, and fills what their profile lacks where their
// tenant says to (`TenantProfile`). The holder is not answered: `Door.Accept`
// resolves the same claim again on roster's side, where the delegation is
// minted.
//
// A profile left unfilled is said and not refused, as the Login App says it:
// the person is signed in either way, and their next sign-in tries again.
func (a *App) known(ctx context.Context, who *Caller) error {
	holder, err := a.arrives.Known(ctx, a.c.Enrol, who)
	if err != nil {
		return err
	}
	if err := a.arrives.Fill(ctx, holder, *who); err != nil {
		fmt.Fprintf(os.Stderr, "account: %s/%s: the profile was not filled: %v\n", who.Provider, who.Subject, err)
	}

	return nil
}

// The two things a request carries below `resolve`: the tenant it is about,
// and -- for the outgoing calls -- that tenant's key.

type tenantKey struct{}
type keyKey struct{}

func withTenant(ctx context.Context, t *tenant) context.Context {
	return t.on(context.WithValue(ctx, tenantKey{}, t))
}

func tenantFrom(ctx context.Context) (*tenant, bool) {
	t, ok := ctx.Value(tenantKey{}).(*tenant)

	return t, ok && t != nil
}

// cred is what a call goes out with: a key, and the tenant it is narrowed to
// when it is a deployment key.
type cred struct{ key, at string }

// withKey is a call with a key and no tenant named: the reads a deployment key
// makes as itself, or a tenant key, which needs none.
func withKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, keyKey{}, cred{key: key})
}

func keyOf(ctx context.Context) (cred, bool) {
	k, ok := ctx.Value(keyKey{}).(cred)

	return k, ok && k.key != ""
}

// Fronts is how many tenants this app fronts as of now, for the log: with a
// deployment key that is what its nominations said when last read, which grows
// as tenants are found.
func (a *App) Fronts() int { return len(a.tenants()) }

// tenants is every tenant this app fronts, as of now.
func (a *App) tenants() []*tenant {
	a.mu.RLock()
	defer a.mu.RUnlock()

	out := make([]*tenant, 0, len(a.byAlias))
	for _, t := range a.byAlias {
		out = append(out, t)
	}

	return out
}

func (a *App) tenant(id pdid.Id) (*tenant, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()

	t, ok := a.byId[id]

	return t, ok
}

// turned is how far a test has turned [clock] on (`export_test.go`); a
// deployment has no way to. Atomic, since the test turns it while the app's
// handlers read it.
var turned atomic.Int64

// clock is the clock this app hands `tenancy`, by which it reads its tenants
// again: the time, turned on by [turned].
func clock() time.Time { return time.Now().Add(time.Duration(turned.Load())) }

// fronted is every tenant this app fronts at start, as `tenancy` says: the
// tenants that nominated [Config.Key], or each of [Config.Keys], read with
// what each will be called with. `ctx` is the start's and carries no [cred]:
// `tenancy` writes its own reads' metadata, and this connection's provider
// appends a key wherever [keyOf] finds one.
//
// A tenant key whose tenant cannot be read refuses the start, as it did:
// whoever gave it means that tenant fronted, and is told so before somebody's
// first sign-in is.
//
// # One tenant is left out, not the app
//
// A nominated tenant that cannot be read as the app there is left out and said
// once at `WARN`, by `tenancy`, and the rest are fronted. It used to fail the
// whole app -- and in `roster serve` the app shares the server's errgroup, so
// the server with it. Everything that makes the read fail is the tenant's own
// to do: disable the holder it nominated, narrow that holder's role. So one
// tenant's administrator, acting on their own rows, crash-looped the
// deployment every other tenant signs in through.
func (a *App) fronted(ctx context.Context) error {
	served, err := a.ten.Serves(ctx)
	switch {
	case err != nil && a.c.Key != "":
		return fmt.Errorf("account: which tenants nominated this app's key: %w", err)
	case err != nil:
		return fmt.Errorf("account: %w", err)
	}
	if len(a.c.Keys) > 0 {
		if left := a.ten.LeftOut(); len(left) > 0 {
			return fmt.Errorf("account: the key for %q cannot see %q: %w", left[0].Tenant, left[0].Tenant, left[0].Err)
		}
	}

	for _, v := range served {
		if _, err := a.keep(ctx, v); err != nil {
			return err
		}
	}

	return nil
}

// found is a tenant this app does not front yet, named by `WhoseHost`, asked
// of `tenancy`: which reads the nominations again where five seconds have
// passed since it last read them (`tenancy.UnknownRetry`), and otherwise
// answers what it read then. Not served is `ok` false, as a name nobody
// serves is. `ctx` carries no [cred], for the reason [App.fronted] gives.
//
// The five seconds are what a host pointed at this app by a tenant that never
// nominated it costs: it read every nomination again at each such request.
// So a tenant put in after the app started is fronted without a restart once
// five seconds have passed since the app last read its tenants, and not at
// the first request for its name.
func (a *App) found(ctx context.Context, id pdid.Id) (*tenant, bool, error) {
	if _, _, err := a.ten.Bearer(ctx, id); err != nil {
		if errors.Is(err, tenancy.ErrNotServed) {
			return nil, false, nil
		}

		return nil, false, err
	}

	served, err := a.ten.Serves(ctx)
	if err != nil {
		return nil, false, err
	}
	i := slices.IndexFunc(served, func(v tenancy.Tenant) bool { return v.Id == id })
	if i < 0 {
		return nil, false, nil
	}

	t, err := a.keep(ctx, served[i])
	if err != nil {
		return nil, false, err
	}

	return t, true, nil
}

// keep makes `v` a tenant this app fronts, with what `tenancy` says a call
// about it goes out with, and answers it.
//
// # The tenants this app fronts only ever gain one
//
// A tenant that withdrew its nomination stays here until the app starts
// again, and roster refuses the calls made about it, as it always did. That
// is not `tenancy`'s answer, which drops such a tenant at its next reading,
// but this app's, kept on purpose: the change that made `tenancy` say which
// tenants this app fronts moved no behaviour it did not name. A tenant already
// here is kept as it is.
func (a *App) keep(ctx context.Context, v tenancy.Tenant) (*tenant, error) {
	key, at, err := a.ten.Bearer(ctx, v.Id)
	if err != nil {
		return nil, fmt.Errorf("account: %s: %w", v.Alias, err)
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	if t, ok := a.byId[v.Id]; ok {
		return t, nil
	}
	t := &tenant{id: v.Id, alias: v.Alias, key: key, at: at}
	a.byId[t.id] = t
	a.byAlias[t.alias] = t

	return t, nil
}

// recover starts a recovery: a link mailed to the address a person names.
//
// roster answers the same for an address that is here and one that is not --
// a token either way -- and so does this: 202 whatever was typed, because a
// form a stranger can fill in must not be an oracle for who is here. What
// differs is whether a message goes out, and only the mailbox learns that.
//
// The link proves the mailbox and nothing more, and what it buys is decided in
// `redeem`: a new password, shown once, rather than a session -- so a mailbox
// read once is a password the person changes, not an account somebody holds.
//
// What does not depend on the address is answered at once: a deployment that
// cannot send mail, and a tenant whose people have no password -- which
// `/providers` has said to the page already, and which says nothing about
// anybody -- and, where the tenant says its domains' people sign in through
// their domain's connection only, an address at a domain that names one, which
// is about the domain and nobody at it. Everything that does depend on who the
// address is happens after the answer, in the background: whether a link would
// work for whoever it names ([redeemable]), whether the address has had its
// allowance of these (`outbox.go`), the link, the message. So the form answers
// the same, and as fast, for every address of a domain and however often.
func (a *App) recover(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, ok := tenantFrom(ctx)
	if !ok {
		http.Error(w, "no operator here serves this name", http.StatusNotFound)
		return
	}
	if a.c.Mail == nil {
		http.Error(w, "this deployment cannot send mail, so it cannot recover an account this way", http.StatusNotImplemented)
		return
	}

	// A recovery ends in a password (`redeem`), and a tenant that offers none
	// has nothing for one to hand over: roster mints such a tenant nothing but
	// a link that resolves to nobody (`vouch.Offers`). Refused as `/providers`
	// says `recover: false` -- the tenant's configuration, which the page reads
	// already -- and in the words leaving's refusal uses for the same kind of
	// no.
	tn, err := a.roster.Tenant().Get(t.on(ctx), rstr.TenantGetRequest_builder{
		Ref:    rstr.TenantRef_builder{Id: t.id.Bytes()}.Build(),
		Select: rstr.TenantSelect_builder{Config: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil {
		http.Error(w, "cannot read the operator", http.StatusBadGateway)
		return
	}
	if !tn.OffersPassword() {
		http.Error(w, "nobody here signs in with a password, so there is none to recover; sign in the way you do", http.StatusForbidden)
		return
	}

	var body struct {
		Address string `json:"address"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil || body.Address == "" {
		http.Error(w, "address: where to send the link", http.StatusBadRequest)
		return
	}
	address := front.Address(body.Address)

	// An address whose people sign in through their domain's connection only,
	// where the tenant says they do: no recovery link signs anybody there in
	// (`vouch.Routed`, which refuses one where it is redeemed), so none is
	// mailed, and the person is told where they sign in. About the domain and
	// nobody at it -- `FrontService/WhereFrom`, one read, the same for every
	// address of the domain whoever holds it -- so it is answered at once, as
	// what does not depend on the address is; and asked only of a tenant that
	// says so, read above.
	if tn.GetConfig().GetRoutedOnly() {
		routed, err := a.arrives.Typed(t.on(ctx), t.id.Bytes(), address)
		if err != nil {
			fmt.Fprintf(os.Stderr, "account: recover at %s: %v\n", t.alias, err)
			http.Error(w, "cannot read the operator", http.StatusBadGateway)
			return
		}
		if routed != nil {
			http.Error(w, routed.Sentence(), http.StatusForbidden)
			return
		}
	}

	// One of the messages that may be on their way at once, taken here and not
	// in the background, so that a flood of this form is a flood of 202s and
	// not of goroutines each holding a connection.
	done, ok := a.out.slot()
	if !ok {
		dropped(address)
		w.WriteHeader(http.StatusAccepted)
		return
	}

	base := a.redirectBase(r)
	go func() {
		defer done()

		// A minute for roster's two answers, so that a roster that stops
		// answering cannot hold a slot for ever. The message bounds itself
		// (`account.mail.timeout`).
		ctx := context.WithoutCancel(ctx)
		ask, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()

		// roster would answer a token whether or not the address is here, so
		// that the answer says nothing; this app, holding the tenant's key, may
		// ask -- and mails only a link that would work, so that a form a
		// stranger can fill in is not a way to have this deployment send mail
		// anywhere, nor dead links to anybody.
		row, err := a.roster.Email().Get(t.on(ask), rstr.EmailGetRequest_builder{
			Ref: rstr.EmailRef_builder{
				At: rstr.EmailRefByAt_builder{TenantId: t.id.Bytes(), Address: proto.String(address)}.Build(),
			}.Build(),
			Select: rstr.EmailSelect_builder{
				DateVerified: proto.Bool(true),
				Holder: rstr.HolderSelect_builder{
					DateDisabled: proto.Bool(true),
					DateStarted:  proto.Bool(true),
					DateExpired:  proto.Bool(true),
					Tenant:       rstr.TenantSelect_builder{Config: proto.Bool(true), DateClosed: proto.Bool(true)}.Build(),
				}.Build(),
			}.Build(),
		}.Build())
		if err != nil || !redeemable(row) {
			return
		}

		// Counted before the link is minted, so that a form asked again and
		// again about one person writes nothing once their allowance is spent.
		if wait, ok := a.out.take(forRecovery, address, ""); !ok {
			spent(address, wait)
			return
		}

		res, err := a.vouch.Link(t.on(ask), rstr.VouchLinkRequest_builder{
			Who: rstr.VouchWho_builder{Tenant: rstr.VouchTenant_builder{Id: t.id.Bytes()}.Build(), Address: address}.Build(),
		}.Build())
		if err != nil {
			fmt.Fprintf(os.Stderr, "account: recover at %s: %s\n", t.alias, mail.Redact(err.Error()))
			return
		}
		if err := a.c.Mail(ctx, address, "Recover your account", linkAt(base, "/redeem", res.GetToken(), t)); err != nil {
			unsent(address, err)
		}
	}()

	w.WriteHeader(http.StatusAccepted)
}

// redeemable is whether a recovery link minted for the address on `row` would
// work: exactly what `Vouch.Link` mints a real link for, and nothing it would
// answer with a link to nobody. Read with the row's holder and its tenant
// selected.
//
// roster cannot say which it minted -- its answer is the same token-shaped
// thing either way, so that asking is not a way to learn who is here -- and so
// this app, which holds the tenant's key and may ask, asks what roster asks
// before it mints, in the same order:
//
//   - `byAddress`: a row at that address (an erased one is not read), a holder
//     on it (an erased holder is not read either), and the address proved --
//     an unproved row names nobody (#42);
//   - `Link`: the tenant offers passwords, through the same predicate
//     `vouch.Offers` asks (`rstr.Tenant.OffersPassword`), since a recovery
//     ends in one. The holder must be within their access period, free
//     of suspension and in an open tenant.
//
// What spending a link refuses of its holder -- erased, suspended, a tenant
// closed (`vouch.row`) -- is in that list too, so a link this says would work
// is one that works when it is followed, unless one of those changes first.
//
// One more refusal of roster's is not asked here, and is asked before this
// instead. Where a tenant says its domains' people sign in through their
// domain's connection only (`config.routed_only`), roster refuses one of them
// a recovery link where it is redeemed, once it has held, and not where it is
// minted, so that minting tells nobody who is one. An address at a domain that
// names a connection is answered before anything is looked up ([App.recover]):
// nothing is mailed, and the page says where its people sign in -- an answer
// about the domain, which under that setting signs nobody in by a secret,
// whoever holds the address. What is left is a domain's person asking at
// another address of theirs, at a domain that names nothing: the link goes out
// and is refused where it is redeemed, since telling that address's holder
// from anybody else's would be saying who is one.
// `TestARecoveryLinkGoesOutOnlyWhereItWouldWork` holds this and roster to the
// same answer, state by state.
//
// A tenant that did not come back with the holder is a no rather than
// `OffersPassword`'s yes for a tenant nobody read: unread, the last two
// questions would pass without being asked.
func redeemable(row *rstr.Email) bool {
	h := row.GetHolder()
	switch {
	case len(h.GetId()) == 0,
		row.GetDateVerified() == nil,
		h.GetTenant() == nil,
		!h.GetTenant().OffersPassword(),
		h.GetDateDisabled() != nil,
		!h.InWindow(time.Now()),
		h.GetTenant().GetDateClosed() != nil:
		return false
	}

	return true
}

// redeem finishes a recovery: the link proves the mailbox, and the person is
// handed a new password, once.
//
// Not a session. `Vouch.Redeem` would mint one, and this app asks it to, then
// uses it for nothing but the proof: what somebody who has lost their password
// needs is a password, and `Credential.Issue` makes one -- and voids everything
// issued before it, which is what recovering from a takeover requires. Their
// own row asks for the current password on `Set` and there is none to give,
// which is exactly why this road exists.
//
// It is the answer to the page the link opens ([App.asking]), and not the link
// itself: the link fetched changes nothing.
//
// # What roster answered, and the page
//
// For somebody who owes a second proof, what finishes a recovery link is
// their tenant's to say (`TenantConfig.recovery_link`), and roster answers
// by it:
//
//   - `ok`: the password ([App.handOver]).
//   - A continuation offering an authenticator app's code or a recovery code:
//     the second page ([secondPage]), whose answer is [App.redeemSecond].
//   - A continuation offering only security keys: `noSecond`. A key is not
//     taken here; this page is plain HTML and runs no script.
//   - A continuation offering nothing, whose `enrol` says an authenticator app
//     may be set up: the password, and a sentence saying the sign-in it
//     begins sets the app up. The continuation is left to run out.
//   - The link held and nothing finishes it (`satisfied` names it, with no
//     `ok` and no continuation): `noSecond`.
//   - Anything else: the link is not one.
//
// The fourth is not this page deciding for roster. roster answered that the
// link held, that nothing of theirs is left to prove, and that a set-up is
// what is left. What this page hands is a password, which is no way in on its
// own in that tenant, and its first use is where the app is set up: the
// reason roster gives for not holding an invitation (`vouch.redeemInvite`).
// The set-up is not done here, since a password is what this road is for.
func (a *App) redeem(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// The tenant the link names, whose key minted it and is the one that
	// redeems it; see [App.finish].
	token, t, ok := a.answered(w, r)
	if !ok {
		return
	}
	as := t.on(ctx)
	res, err := a.vouch.Redeem(as, rstr.VouchRedeemRequest_builder{
		Token:   token,
		Methods: []string{rstr.MeService_Get_FullMethodName},
	}.Build())
	if err != nil {
		http.Error(w, "this link is not one, or is no longer", http.StatusNotFound)
		return
	}
	v := res.GetVerified()

	switch {
	case v.GetOk():
		a.handOver(w, as, t, v.GetHolder(), "")

	case v.GetContinuation() != "" && slices.ContainsFunc(v.GetAvailable(), takenHere):
		page(w, http.StatusOK, secondPage(t, v.GetContinuation(), v.GetAvailable()))

	case v.GetContinuation() != "" && len(v.GetAvailable()) > 0:
		// Security keys, and nothing this page takes.
		page(w, http.StatusForbidden, noSecond)

	case v.GetContinuation() != "" && slices.Contains(v.GetEnrol(), vouchTotp):
		a.handOver(w, as, t, v.GetHolder(), setUpNext)

	case v.GetContinuation() == "" && slices.Contains(v.GetSatisfied(), vouchLink):
		// The link held, it is spent, and roster says nothing here finishes
		// it: said, where it would be *this link is not one*.
		page(w, http.StatusForbidden, noSecond)

	default:
		http.Error(w, "this link is not one, or is no longer", http.StatusNotFound)
	}
}

// The words roster answers in, as `server/vouch` names them; this app reaches
// roster over the wire alone, so they are written here.
const (
	vouchTotp     = "totp"
	vouchRecovery = "recovery"
	vouchLink     = "link"
)

// takenHere is whether this page takes a factor roster offers: an
// authenticator app's code, or a recovery code. A security key is not, since
// it is asked for by a script.
func takenHere(f *rstr.VouchFactor) bool {
	return f.GetKind() == vouchTotp || f.GetKind() == vouchRecovery
}

// redeemSecond is the second page's answer: the second proof, in the attempt
// the link began, and the password where roster finishes it.
//
// The continuation rides in the form, as the link's token does on the page
// before it: it is spendable only by this front door's key, once, for a few
// minutes. No session and no cookie. Every way of not finishing -- a wrong
// code, an attempt run out or spent, a kind this page does not take, an
// answer asking for more -- is one page: the attempt is single use, so it is
// over, and the link is used up with it.
func (a *App) redeemSecond(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	t, ok := a.linkTenant(r)
	if !ok {
		http.Error(w, "this link is not one, or is no longer", http.StatusNotFound)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}
	cont, kind := r.PostForm.Get("continuation"), r.PostForm.Get("kind")
	if cont == "" || (kind != vouchTotp && kind != vouchRecovery) {
		page(w, http.StatusUnauthorized, notSecond)
		return
	}

	as := t.on(ctx)
	res, err := a.vouch.Delegate(as, rstr.VouchDelegateRequest_builder{
		Continuation: cont,
		Kind:         kind,
		Name:         r.PostForm.Get("name"),
		Secret:       []byte(r.PostForm.Get("secret")),
		Methods:      []string{rstr.MeService_Get_FullMethodName},
	}.Build())
	if err != nil {
		fmt.Fprintf(os.Stderr, "account: second proof after redeem at %s: %v\n", t.alias, err)
		page(w, http.StatusUnauthorized, notSecond)
		return
	}
	if !res.GetVerified().GetOk() {
		page(w, http.StatusUnauthorized, notSecond)
		return
	}

	a.handOver(w, as, t, res.GetVerified().GetHolder(), "")
}

// handOver gives `holder` a new password and shows it once, with `note`
// beneath it: the end of a recovery, wherever roster finished it.
func (a *App) handOver(w http.ResponseWriter, as context.Context, t *tenant, holder []byte, note string) {
	reset, err := a.roster.Credential().Issue(as, rstr.CredentialIssueRequest_builder{
		Holder: rstr.HolderRef_builder{Id: holder}.Build(),
	}.Build())
	if status.Code(err) == codes.PermissionDenied {
		// Refused, and not failed. Most often it is the rule about a way
		// in: they hold a role of roster's this front door does not, and
		// a front door writes no credential of somebody who holds more
		// than it (`server/core/escalate.go`, `mayReach`), so a mailbox
		// does not become such an account's password. But roster says no
		// more than the code, and the same code is this app's own key not
		// allowed `CredentialService/Issue`, or a roster that cannot say
		// what anybody holds; so the page says what is true of all three,
		// and why is the log's, in the server's sentence
		// (`docs/operating.md`). The link is spent by now: `Vouch.Redeem`
		// cannot know a password is what it is spent for, and this app
		// cannot ask before it is.
		fmt.Fprintf(os.Stderr, "account: no password after redeem at %s: %v\n", t.alias, err)
		page(w, http.StatusForbidden, notByMail)
		return
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "account: reset after redeem at %s: %v\n", t.alias, err)
		http.Error(w, "the link is good and the password could not be made; ask an operator", http.StatusInternalServerError)
		return
	}

	page(w, http.StatusOK, fmt.Sprintf(recovered, htmlEscape(reset.GetSecret()), note))
}

// secondPage is the page that asks the second proof of a recovery: one form
// for each factor roster offered that this page takes, in roster's order. A
// security key among them is passed over; one that is locked gets no form
// and is said to be locked, and until when.
func secondPage(t *tenant, cont string, available []*rstr.VouchFactor) string {
	at := htmlEscape(url.Values{"at": {t.id.String()}}.Encode())

	var b strings.Builder
	for _, f := range available {
		if !takenHere(f) {
			continue
		}

		what := "One of your recovery codes"
		if f.GetKind() == vouchTotp {
			what = "The code your authenticator app shows"
			if n := f.GetName(); n != "" {
				what = "The code your authenticator app <strong>" + htmlEscape(n) + "</strong> shows"
			}
		}
		if u := f.GetDateUnlocked(); u != nil && u.AsTime().After(time.Now()) {
			fmt.Fprintf(&b, "<p>%s: too many wrong tries; it is locked until %s.</p>\n",
				what, htmlEscape(u.AsTime().UTC().Format("2 January 2006, 15:04 UTC")))
			continue
		}

		mode := ""
		if f.GetKind() == vouchTotp {
			mode = ` inputmode="numeric"`
		}
		fmt.Fprintf(&b, secondForm, at, htmlEscape(cont), htmlEscape(f.GetKind()), htmlEscape(f.GetName()), what, mode)
	}

	return fmt.Sprintf(secondAsk, b.String())
}

// invited spends an invitation (`HolderService.Invite`) and signs the browser
// in as the person it was minted for, and the browser lands on the account
// page.
//
// Whoever asked for it delivered it, in its own words, as
// `<config.front_door>/invited?at=<tenant id>&token=<token>`; this is the page
// that line opens ([App.asking]), and the answer to it. A session, unlike a
// recovery's: somebody invited has no password to be given back, and what
// they need is to be in, to connect an account or set a password of their own
// -- which the account page offers them whenever they have neither, and which
// the sign-in this opens is fresh enough for (`CredentialService/Set`).
//
// The link is not spent by this: it is good until they have a way in, so one
// opened on a telephone and closed opens again at a desk (`Link.invite`).
func (a *App) invited(w http.ResponseWriter, r *http.Request) {
	token, t, ok := a.answered(w, r)
	if !ok {
		return
	}
	if err := a.door.Redeem(t.on(r.Context()), w, token); err != nil {
		if !errors.Is(err, frontdoor.ErrNotSignedIn) {
			fmt.Fprintf(os.Stderr, "account: invitation at %s: %v\n", t.alias, err)
		}
		page(w, http.StatusNotFound, notInvited)
		return
	}

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// asking is where a mailed link lands: a page that says what the link does and
// asks, and spends nothing. What the page posts is what acts.
//
// Nothing, because a link is fetched by more than the person it was sent to: a
// mail client previewing it, a gateway following every link in a message. The
// link that deletes an account was written this way from the start
// ([App.leaving]). The one that recovers an account and the one that confirms
// an address did the whole act on the fetch -- on a `HEAD` too, which a mux
// answers on a `GET` pattern -- so where mail is scanned, the scanner replaced
// the person's password and was shown the new one, and proved an address for
// whoever had written it onto their account; and `POST /recover` takes an
// address from anybody (#277).
//
// roster is not asked whether the link is one. Asking is a call per fetch for
// anybody who can write a URL, and what it would add -- *this link is no
// longer* a click earlier -- the answer says anyway.
func (a *App) asking(form string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("token")
		t, ok := a.linkTenant(r)
		if token == "" || !ok {
			http.Error(w, "this link is not one, or is no longer", http.StatusNotFound)
			return
		}

		page(w, http.StatusOK, fmt.Sprintf(form, htmlEscape(url.Values{"at": {t.id.String()}}.Encode()), htmlEscape(token)))
	}
}

// answered reads what a link's page posted: the token, under the tenant the
// link named. It has answered the request itself when it says no.
//
// Read to a size, as every other body here is: a form was the one thing
// `ParseForm` read to Go's own ten megabytes.
func (a *App) answered(w http.ResponseWriter, r *http.Request) (string, *tenant, bool) {
	t, ok := a.linkTenant(r)
	if !ok {
		http.Error(w, "this link is not one, or is no longer", http.StatusNotFound)
		return "", nil, false
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "no", http.StatusBadRequest)
		return "", nil, false
	}

	token := r.PostForm.Get("token")
	if token == "" {
		http.Error(w, "this link is not one, or is no longer", http.StatusNotFound)
		return "", nil, false
	}

	return token, t, true
}

// verify mails a link that proves one of the signed-in person's addresses.
//
// The row is read as the person, through their delegation, and the link is
// minted by this app as itself: `Email.Claim` answers the link to whoever
// calls it, so it is not a call the page makes -- it is not on [Methods] -- and
// the reason there is a route here at all is delivery: the app mails, roster
// does not. The address is read off the row, never from the request.
func (a *App) verify(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if a.c.Mail == nil {
		http.Error(w, "this deployment cannot send mail, so it cannot verify an address this way", http.StatusNotImplemented)
		return
	}
	as, err := a.door.Acting(ctx, r)
	if err != nil {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	t, ok := tenantFrom(ctx)
	if !ok {
		http.Error(w, "no operator here serves this name", http.StatusNotFound)
		return
	}
	as = t.on(as)

	var body struct {
		Id string `json:"id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}
	id, err := base64.RawURLEncoding.DecodeString(body.Id)
	if err != nil || len(id) != 16 {
		http.Error(w, "id: which address", http.StatusBadRequest)
		return
	}
	ref := rstr.EmailRef_builder{Id: id}.Build()

	// Read as the person, so that what they cannot see they cannot verify;
	// and the row's holder compared with the session's, because a role that
	// reads addresses reads the tenant's addresses and this button is about
	// their own. The link is then minted as this app -- the key that mints a
	// link is the key that confirms it, and the click comes from a mail
	// client with no session.
	who, _ := a.door.Who(ctx, r)
	row, err := a.roster.Email().Get(as, rstr.EmailGetRequest_builder{
		Ref:    ref,
		Select: rstr.EmailSelect_builder{Address: proto.Bool(true), Holder: rstr.HolderSelect_builder{}.Build()}.Build(),
	}.Build())
	if err != nil || !bytesEqual(row.GetHolder().GetId(), who.Bytes()) {
		http.Error(w, "no", http.StatusNotFound)
		return
	}
	by := string(who.Bytes())
	done, ok := a.sending(w, forConfirm, row.GetAddress(), by)
	if !ok {
		return
	}
	defer done()

	res, err := a.roster.Email().Claim(t.on(ctx), rstr.EmailClaimRequest_builder{Ref: ref}.Build())
	if err != nil {
		if status.Code(err) == codes.PermissionDenied {
			http.Error(w, "no", http.StatusForbidden)
			return
		}
		fmt.Fprintf(os.Stderr, "account: verify %s: %s\n", mail.Mask(row.GetAddress()), mail.Redact(err.Error()))
		http.Error(w, "cannot start", http.StatusInternalServerError)
		return
	}

	if !a.post(ctx, w, forConfirm, row.GetAddress(), by, "Confirm your address", a.finish(r, "/confirm", res.GetToken(), t)) {
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

// claim mails a link for an address somebody **else** holds and nobody proved.
//
// The road out of a squat, and the reason there has to be one: an address is one
// person's within a tenant, so a row written down without being checked kept the
// rightful holder from adding it at all -- `Email.Add` answers *somebody has it*,
// and there is no second row to be had (#48).
//
// # What is different from `verify` above, and what is not
//
// Not the delivery, which is the whole shape either way: roster mints and this app
// mails, so the token goes to the **mailbox** and whoever reads it is who ends up
// holding the address. Not the key it is minted with, which is this app's for the
// reason that one gives -- the key that mints a link is the key that confirms it,
// and the click comes from a mail client with no session.
//
// What is different is where the address comes from. `verify` reads it off a row
// the person holds and never from the request; there is no such row here, so the
// request names it -- and what keeps that from being a way to mail anybody is that
// roster refuses the mint unless the address is already on an unproved row in this
// operator's tenant. So the set of addresses this can reach is the set `POST
// /recover` can already reach, and for the same reason.
//
// The claim is the **signed-in person's**, read off the session and never from the
// request: an endpoint that took a holder would be a way to put an address on
// somebody else's account, which is `mayWriteAWayIn`'s case and not something to
// offer a page.
func (a *App) claim(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if a.c.Mail == nil {
		http.Error(w, "this deployment cannot send mail, so it cannot claim an address this way", http.StatusNotImplemented)
		return
	}
	t, ok := tenantFrom(ctx)
	if !ok {
		http.Error(w, "no operator here serves this name", http.StatusNotFound)
		return
	}
	// Somebody roster says is there, who may add an address themselves: the
	// link this mints ends with one on their account ([App.present], [lets]).
	me, ok := a.present(r, t)
	if !ok {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	if !lets(me, rstr.EmailService_Add_FullMethodName) {
		http.Error(w, "your organisation does not let its people add an address themselves", http.StatusForbidden)
		return
	}
	who, err := pdid.From(me.GetId())
	if err != nil {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}

	var body struct {
		Address string `json:"address"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}
	address := strings.ToLower(strings.TrimSpace(body.Address))
	if address == "" {
		http.Error(w, "address: which address", http.StatusBadRequest)
		return
	}
	by := string(who.Bytes())
	done, ok := a.sending(w, forConfirm, address, by)
	if !ok {
		return
	}
	defer done()

	res, err := a.roster.Email().Claim(t.on(ctx), rstr.EmailClaimRequest_builder{
		Ref: rstr.EmailRef_builder{
			At: rstr.EmailRefByAt_builder{TenantId: t.id.Bytes(), Address: proto.String(address)}.Build(),
		}.Build(),
		Holder: rstr.HolderRef_builder{Id: who.Bytes()}.Build(),
	}.Build())
	if err != nil {
		switch status.Code(err) {
		case codes.NotFound:
			// Nobody in this tenant holds it, so there is nothing to claim -- and
			// the answer is what a person can act on: add it, which now works.
			http.Error(w, "nobody here holds that address", http.StatusNotFound)
		case codes.FailedPrecondition:
			// Somebody proved it. Said rather than folded into the above, because
			// it is the one refusal a person cannot do anything about and a page
			// that offered *claim it* should stop offering it.
			http.Error(w, "somebody has proved that address", http.StatusConflict)
		case codes.PermissionDenied:
			http.Error(w, "no", http.StatusForbidden)
		default:
			fmt.Fprintf(os.Stderr, "account: claim %s: %s\n", mail.Mask(address), mail.Redact(err.Error()))
			http.Error(w, "cannot start", http.StatusInternalServerError)
		}
		return
	}

	if !a.post(ctx, w, forConfirm, address, by, "Confirm your address", a.finish(r, "/confirm", res.GetToken(), t)) {
		return
	}

	w.WriteHeader(http.StatusAccepted)
}

// sending asks the limits `outbox.go` says about a message somebody signed in
// asked for, before its link is minted -- so that a refusal mints nothing --
// and holds one of the slots for messages on their way. It answers 429 or 503
// itself when the message may not go.
func (a *App) sending(w http.ResponseWriter, kind, to, by string) (func(), bool) {
	if wait, ok := a.out.may(kind, to, by); !ok {
		tooSoon(w, wait)
		return nil, false
	}
	done, ok := a.out.slot()
	if !ok {
		busy(w, to)
		return nil, false
	}

	return done, true
}

// post spends the allowances for a message whose link is minted, and sends it.
// It answers 429 or 502 itself when the message does not go, and true when it
// went.
//
// Spent here, after roster minted the link and so said the message may go,
// rather than in [App.sending]: a request roster refuses -- an address that is
// not the asker's -- then costs the address nothing, and one person cannot
// spend another's allowance by asking about their address.
func (a *App) post(ctx context.Context, w http.ResponseWriter, kind, to, by, subject, link string) bool {
	if wait, ok := a.out.take(kind, to, by); !ok {
		tooSoon(w, wait)
		return false
	}
	if err := a.c.Mail(ctx, to, subject, link); err != nil {
		unsent(to, err)
		http.Error(w, "cannot send", http.StatusBadGateway)
		return false
	}

	return true
}

// confirm spends a verification link. Nobody is signed in by it, and nobody
// need be signed in to answer its page: the key that minted it confirms it.
//
// The page's answer, as [App.redeem] is: [App.asking].
func (a *App) confirm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	if token, t, ok := a.answered(w, r); ok {
		res, err := a.roster.Email().Confirm(t.on(ctx), rstr.EmailConfirmRequest_builder{Token: token}.Build())
		if err != nil {
			http.Error(w, "this link is not one, or is no longer", http.StatusNotFound)
			return
		}

		page(w, http.StatusOK, fmt.Sprintf(confirmed, htmlEscape(res.GetEmail().GetAddress())))
	}
}

// leaveLink mails the signed-in person a link that deletes their account, to
// an address of theirs somebody proved: the road for somebody whose way in
// cannot be a sign-in a few minutes old, which deleting from the page asks.
//
// The person is who roster says the session's delegation is -- `Me.Get`, as
// them -- and never anything the request said, so a session roster no longer
// honours asks for nothing. The address is checked by roster to be one of
// theirs that somebody proved, and what is mailed to is the address roster
// answers with. The link is minted as this app, because the key that mints it
// is the key that spends it and the click comes from a mailbox, with no
// session and maybe in another browser.
func (a *App) leaveLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if a.c.Mail == nil {
		http.Error(w, "this deployment cannot send mail, so it cannot mail a link that deletes an account; "+
			"whoever runs it can delete yours", http.StatusNotImplemented)
		return
	}
	as, err := a.door.Acting(ctx, r)
	if err != nil {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	t, ok := tenantFrom(ctx)
	if !ok {
		http.Error(w, "no operator here serves this name", http.StatusNotFound)
		return
	}

	var body struct {
		Address string `json:"address"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil || body.Address == "" {
		http.Error(w, "address: which of your addresses to send it to", http.StatusBadRequest)
		return
	}

	me, err := rstr.NewMeServiceClient(a.conn).Get(t.on(as), rstr.MeGetRequest_builder{}.Build())
	if err != nil {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	by := string(me.GetId())
	done, ok := a.sending(w, forLeaving, front.Address(body.Address), by)
	if !ok {
		return
	}
	defer done()

	res, err := a.vouch.LeaveLink(t.on(ctx), rstr.VouchLeaveLinkRequest_builder{
		Who:     rstr.VouchWho_builder{Id: me.GetId()}.Build(),
		Address: body.Address,
	}.Build())
	if err != nil {
		switch status.Code(err) {
		case codes.PermissionDenied, codes.FailedPrecondition:
			// roster's own words, which are the person's to read: their
			// organisation does not let them, its directory keeps them, or the
			// address is not one of theirs that anybody proved.
			http.Error(w, status.Convert(err).Message(), http.StatusForbidden)
		default:
			fmt.Fprintf(os.Stderr, "account: leave link at %s: %v\n", t.alias, err)
			http.Error(w, "cannot start", http.StatusInternalServerError)
		}
		return
	}

	if !a.post(ctx, w, forLeaving, res.GetAddress(), by, "Delete your account", a.finish(r, "/leave", res.GetToken(), t)) {
		return
	}

	w.Header().Set("content-type", "application/json")
	w.Header().Set("cache-control", "no-store")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(struct {
		Address     string    `json:"address"`
		DateExpired time.Time `json:"date_expired"`
	}{res.GetAddress(), res.GetDateExpired().AsTime()})
}

// leaving is where a link that deletes an account lands: a page that asks for
// the alias typed before anything happens, and spends nothing.
//
// Nothing, because a link is fetched by more than the person it was sent to:
// a mail client previewing it, a scanner following every link in a message.
// One that deleted an account on a GET would delete it for them. The page asks,
// and [App.leave] is what the answer is posted to.
func (a *App) leaving(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("token")
	t, ok := a.linkTenant(r)
	if token == "" || !ok {
		http.Error(w, "this link is not one, or is no longer", http.StatusNotFound)
		return
	}

	page(w, http.StatusOK, leaveForm(token, t, ""))
}

// leave is the page's answer: the link spent and the account deleted, as
// `Vouch.Leave` does both -- or the page again, saying why not, with the link
// still good where nothing about it was wrong.
func (a *App) leave(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	token, t, ok := a.answered(w, r)
	if !ok {
		return
	}
	confirm := r.PostForm.Get("confirm")

	res, err := a.vouch.Leave(t.on(ctx), rstr.VouchLeaveRequest_builder{Token: token, Confirm: confirm}.Build())
	if err != nil {
		switch status.Code(err) {
		case codes.NotFound:
			http.Error(w, "this link is not one, or is no longer", http.StatusNotFound)
		case codes.InvalidArgument:
			// The alias, mistyped: the link is unspent, so the page asks again.
			page(w, http.StatusBadRequest, leaveForm(token, t, status.Convert(err).Message()))
		case codes.PermissionDenied, codes.FailedPrecondition:
			page(w, http.StatusForbidden, fmt.Sprintf(notLeft, htmlEscape(status.Convert(err).Message())))
		default:
			fmt.Fprintf(os.Stderr, "account: leave at %s: %v\n", t.alias, err)
			http.Error(w, "the account could not be deleted just now; try the link again", http.StatusInternalServerError)
		}
		return
	}

	var forgotten time.Time
	if f := res.GetDateForgotten(); f != nil {
		forgotten = f.AsTime()
	}
	page(w, http.StatusOK, fmt.Sprintf(left, htmlEscape(leftSaying(forgotten))))
}

// leftSaying is what somebody who has just deleted their account is told
// happens to it next. `forgotten` is the moment their grace runs out, and the
// zero time where the deployment names none.
//
// # What is done, and not more
//
// It said *Until <date>, when it is forgotten ... after that, everything held
// about you is destroyed*, and four things about that were not so (#280). The
// date is when the grace runs out: the forget is made by the first pass after
// it, up to `holder.every` later, and a restore works until that pass. A
// legal hold on the tenant stops the clock, and nobody tells the person. What
// they agreed to is kept past them as proof, for `consent.keep`, which is for
// good unless the deployment says otherwise. And the trail and the access
// record keep what was done and who read their data, by identifier -- and the
// second, a word somebody looked them up by, for its own window.
//
// This is said to somebody at the moment they leave, and is what they will
// hold the deployment to. So it says *from* the date, and what is kept. The
// words only: what is done is `server/forget`'s.
func leftSaying(forgotten time.Time) string {
	const kept = "Two things are kept past that. What you agreed to, for as long as it is kept as proof that you did. " +
		"And the record of what was done and of who read your data, which says an identifier where your account was and nothing you were called."

	if forgotten.IsZero() {
		return "Whoever runs it can bring it back if you ask them, until they forget it, which no date here does by itself: " +
			"what is held about you is destroyed when they do, and a legal claim on the organisation's records puts that off for as long as it lasts. " + kept
	}

	return fmt.Sprintf("From %s it is forgotten: what is held about you is destroyed at the first pass after that day, and not before. "+
		"Until that pass, whoever runs it can bring it back if you ask them; and a legal claim on the organisation's records puts it off for as long as the claim lasts. "+kept,
		forgotten.UTC().Format("2 January 2006"))
}

// page answers one of the plain pages a mailed link ends at, which nothing
// should keep: not a cache, and not the next site, since the address the page
// was asked at carries a link that deletes an account.
func page(w http.ResponseWriter, code int, body string) {
	w.Header().Set("content-type", "text/html; charset=utf-8")
	w.Header().Set("cache-control", "no-store")
	w.Header().Set("referrer-policy", "no-referrer")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, body)
}

// leaveForm is the question the link asks, and `note` what was wrong with the
// last answer, or nothing.
func leaveForm(token string, t *tenant, note string) string {
	if note != "" {
		note = `<p style="color:#b00">` + htmlEscape(note) + `</p>`
	}

	return fmt.Sprintf(leaveAsk, htmlEscape(url.Values{"at": {t.id.String()}}.Encode()), htmlEscape(token), note)
}

// finish is the URL a mailed link finishes at: `Base` if the deployment named
// one, else this request's own origin.
//
// It names the tenant (`at`), because the link may finish at one origin for
// every tenant (`Base`), and the tenant is which key redeems it. It was found by
// trying every tenant's key in turn -- for a request anybody can send, which
// was one call to roster per tenant this app fronts, per request.
func (a *App) finish(r *http.Request, path, token string, t *tenant) string {
	return linkAt(a.redirectBase(r), path, token, t)
}

// linkAt is [App.finish] from a base read off the request already, for a link
// minted after the request was answered.
func linkAt(base *url.URL, path, token string, t *tenant) string {
	u := *base
	u.Path = path
	u.RawQuery = url.Values{"token": {token}, "at": {t.id.String()}}.Encode()

	return u.String()
}

// linkTenant is the tenant a mailed link names, or nobody.
func (a *App) linkTenant(r *http.Request) (*tenant, bool) {
	id, err := pdid.Parse(r.URL.Query().Get("at"))
	if err != nil {
		return nil, false
	}

	return a.tenant(id)
}

func (a *App) redirectBase(r *http.Request) *url.URL {
	if a.c.Base != nil {
		u := *a.c.Base

		return &u
	}

	return &url.URL{Scheme: a.scheme(r), Host: r.Host}
}

func htmlEscape(v string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", "\"", "&quot;").Replace(v)
}

// What a link that recovers an account and one that confirms an address ask
// before anything happens ([App.asking]): what the link does, one button, and
// what to do with a message nobody asked for. The tenant in the action, the
// token in the form.
const redeemAsk = `<!doctype html><meta charset="utf-8"><title>recover your account</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>Recover your account</h1>
<p>You will be shown a new password, <strong>once</strong>. The one you had stops working, and everything you are signed in to is signed out.</p>
<form method="post" action="/redeem?%s">
<input type="hidden" name="token" value="%s">
<p><button type="submit">make me a new password</button></p>
</form>
<p>Did not ask for this? Close this page: nothing has happened, and the link stops working by itself a few minutes after it was sent.</p></main>`

const confirmAsk = `<!doctype html><meta charset="utf-8"><title>confirm your address</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>Confirm your address</h1>
<p>Somebody asked to have the address this message reached recorded as theirs. Confirming says that it is, and signs nobody in.</p>
<form method="post" action="/confirm?%s">
<input type="hidden" name="token" value="%s">
<p><button type="submit">this address is mine</button></p>
</form>
<p>Did not ask for this? Close this page, and do not confirm: the address would be recorded as somebody else's. Nothing has happened, and the link stops working by itself a few minutes after it was sent.</p></main>`

// What an invitation asks before anything happens, and where one that is not
// one ends.
const invitedAsk = `<!doctype html><meta charset="utf-8"><title>you are invited</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>You are invited</h1>
<p>You were given an account here, and this link signs you in to it. Once in, connect an account you sign in with elsewhere, or set a password: until you do, this link is the only way in.</p>
<form method="post" action="/invited?%s">
<input type="hidden" name="token" value="%s">
<p><button type="submit">sign me in</button></p>
</form>
<p>Not expecting this? Close this page: nothing has happened.</p></main>`

const notInvited = `<!doctype html><meta charset="utf-8"><title>not invited</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>This invitation is not one, or is no longer</h1>
<p>It ends once you have a way to sign in of your own, and after the days it was good for. If you have one, <a href="/">sign in</a>; if not, ask whoever invited you for another.</p></main>`

// What a recovery link ends at for somebody who owes a second proof where
// nothing this page takes finishes it: their tenant lists nothing of theirs
// (`config.recovery_link`), or only a security key, which is not taken here.
// True of both: the link is spent, and no password is given.
//
// Who asks is not said, here or on the second page: it is the tenant, where
// it says `second_factor`, and the person themselves where the factor is one
// they chose to have, and the page is told neither.
const noSecond = `<!doctype html><meta charset="utf-8"><title>not recovered</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>This account is not recovered by mail</h1>
<p>A second proof is asked before a recovery link gives a new password here, and this page has nothing it can take for one. Nothing has changed: your password is the one you had, and this link is used up.</p>
<p>Whoever administers your organisation can give you a new password.</p></main>`

// What a recovery asks where roster offers a second proof this page takes:
// a form each ([secondPage]), `%s`.
const secondAsk = `<!doctype html><meta charset="utf-8"><title>one more proof</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>One more proof</h1>
<p>A second proof is asked before a new password is shown. Give one of these.</p>
%s<p>A wrong one uses this link up, and nothing changes: ask for another at the sign-in page.</p></main>`

// One of [secondAsk]'s forms: the tenant in the action as `/redeem` has it,
// then the continuation, the kind, the name, what is asked and the input's
// mode.
const secondForm = `<form method="post" action="/redeem/second?%s">
<input type="hidden" name="continuation" value="%s">
<input type="hidden" name="kind" value="%s">
<input type="hidden" name="name" value="%s">
<p><label>%s <input name="secret" autocomplete="one-time-code"%s required></label></p>
<p><button type="submit">make me a new password</button></p>
</form>
`

// What the second proof ends at where it did not finish the recovery: a
// wrong code, an attempt run out or spent, or more asked. One page for all.
const notSecond = `<!doctype html><meta charset="utf-8"><title>not recovered</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>Not recovered</h1>
<p>That proof was not right, or this recovery has run out. Nothing has changed: your password is the one you had.</p>
<p>The link is used up. Ask for another at the sign-in page.</p></main>`

// What a recovery adds beneath the password where the tenant asks for an
// authenticator app and the person has none yet.
const setUpNext = `<p>Your organisation asks for an authenticator app as well. You set one up when you sign in with this password.</p>`

// What a recovery link ends at where roster refused this app the password:
// for somebody who holds a role of roster's that this front door does not,
// and for the two faults of a deployment that answer the same code. True of
// all three, and so it says what happened and who mends it, and not why.
const notByMail = `<!doctype html><meta charset="utf-8"><title>not recovered</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>A new password could not be given through this page</h1>
<p>Nothing has changed: your password is the one you had, and this link is used up.</p>
<p>An administrator of your organisation gives you a new password -- at the admin console, on your panel, or with <code>roster vouch reset</code> -- and so can the operator of this service.</p></main>`

// The two pages those end at. Plain HTML, because a person arriving from a
// mail client has no session and the page has one thing to say.
const recovered = `<!doctype html><meta charset="utf-8"><title>recovered</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>Your new password</h1>
<p>Sign in with it now, then change it. It is shown <strong>once</strong>; everything you were signed in to before has been signed out.</p>
<p><code style="font-size:1.2rem;user-select:all">%s</code></p>
%s<p><a href="/">Sign in</a></p></main>`

const confirmed = `<!doctype html><meta charset="utf-8"><title>confirmed</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>Address confirmed</h1>
<p><code>%s</code> is yours, as of now. Nothing was signed in by this link.</p>
<p><a href="/">Back to your account</a></p></main>`

// And the three a link that deletes an account ends at: the question, what
// happened, and why it did not.
const leaveAsk = `<!doctype html><meta charset="utf-8"><title>delete your account</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>Delete your account</h1>
<p>You will not be able to sign in again, nor to anything that signs you in through this account, and every app that holds a session for you is told. Nothing is destroyed at once: until the account is forgotten, whoever runs it can bring it back if you ask them.</p>
<form method="post" action="/leave?%s">
<input type="hidden" name="token" value="%s">
<p><label>Type your alias, as it is, to confirm <input name="confirm" autocomplete="off" required></label></p>
%s
<p><button type="submit">delete my account</button></p>
</form>
<p>Did not ask for this, or changed your mind? Close this page: nothing has happened, and the link stops working by itself a few minutes after it was sent. It signs nobody in.</p></main>`

const left = `<!doctype html><meta charset="utf-8"><title>deleted</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>Your account is deleted</h1>
<p>You are signed out everywhere, and every app that held a session for you has been told. %s</p></main>`

const notLeft = `<!doctype html><meta charset="utf-8"><title>not deleted</title>
<main style="font-family:system-ui;max-width:32rem;margin:3rem auto;padding:0 1rem">
<h1>Your account is not deleted</h1>
<p>%s</p></main>`

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}

	return true
}

// prove confirms a second factor the signed-in person has just enrolled --
// one code from the authenticator app they scanned -- so that it counts from
// now on, rather than at their next sign-in.
//
// `Vouch.Verify` is the front door's call, made with the tenant's key about
// the session's person, and it is what proves a factor; roster leaves an
// unproved authenticator app off the second form so that a mis-scanned QR is
// found here and not when somebody is already half in and cannot finish. A
// security key needs no proving: the ceremony that enrolled it was one.
//
// # What says it was proved
//
// The kind asked, in what roster answers was `satisfied`, whatever else the
// answer carries. A second factor alone signs nobody in, so `ok` is false
// either way; and a continuation is there only for somebody who has something
// left to prove, which for a code is a password. This read the continuation,
// and somebody with no password -- who arrived through a directory -- was told
// *cannot check* of a code that was right and a seed that was confirmed
// (#757): roster had refused the answer, where it now says what was proved
// with no `ok` and no continuation.
func (a *App) prove(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, ok := tenantFrom(ctx)
	if !ok {
		http.Error(w, "no operator here serves this name", http.StatusNotFound)
		return
	}
	// Somebody roster says is there ([App.present]): the check below is made
	// with this app's key about whoever is named, and for a cookie whose
	// session had ended it went on saying whether a password was theirs.
	me, ok := a.present(r, t)
	if !ok {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	who, err := pdid.From(me.GetId())
	if err != nil {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}

	var body struct {
		Kind   string `json:"kind"`
		Name   string `json:"name"`
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil || body.Kind == "" {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}

	res, err := a.vouch.Verify(t.on(ctx), rstr.VouchVerifyRequest_builder{
		Who:    rstr.VouchWho_builder{Id: who.Bytes()}.Build(),
		Kind:   body.Kind,
		Name:   body.Name,
		Secret: []byte(body.Secret),
	}.Build())
	if err != nil {
		http.Error(w, "cannot check", http.StatusBadGateway)
		return
	}
	if !slices.Contains(res.GetSatisfied(), body.Kind) {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
