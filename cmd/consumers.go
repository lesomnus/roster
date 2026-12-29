package cmd

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/xli/cfg"
	"github.com/lesomnus/xli/cfg/ref"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
	browserconfig "github.com/lesomnus/roster/internal/doorbrowser/config"
	"github.com/lesomnus/roster/login/admission"
	"github.com/lesomnus/roster/server/front"
)

// The consumers, as configuration.
//
// `roster account serve`, `roster ldap serve`, `roster login serve`, `roster
// scim serve` and `roster door serve` are separate processes that reach roster over the wire,
// and `scripts/test.sh` holds them to it: none of those packages may import
// `internal`, `cmd` or `server` (`server/front` excepted, for how an address
// and a host are written as they are stored).
// That is what makes them proof that roster's wire API is enough, and none of
// it changes here.
//
// What changes is where they are **told** things. They took flags and nothing
// else, so a deployment that wanted all three wrote one configuration file and
// two command lines -- and `roster config env` could list the variables of the
// file and not of the other two.
//
// Now they are blocks, the shape `control:` and `admin:` already have: named is
// a listener, empty is nowhere. `roster serve` opens whichever are named, and
// the separate commands stay for a deployment that wants the process boundary.
// Both paths build the same thing from the same values.
//
// # Why a deployment might still want three processes
//
// The account app faces the internet and holds one tenant key per tenant.
// The control plane holds every key and the database. In one process a bug in
// the first reaches the second; in three, that is a kernel boundary rather than
// a code one. Worth the pods for a deployment that has them, and a lot of
// ceremony for one that does not -- which is why it is the deployment's answer
// and not this file's.
//
// Nothing is weakened by the shorter answer: in one process the account app
// still dials roster's own listener, so it is still a caller with a key, still
// walled, and still unable to import what it must not.

// Token is a key an app holds -- a deployment key, a tenant key, a seal --
// as the loader holds a secret: the key itself, `${env:NAME}` or
// `${file:/path}` in the file, and from a variable or a flag the key itself or
// one reference as the whole value. `roster config` prints a reference as it
// is written and the key itself as `<redacted>`.
//
// The whitespace around it goes, because what wrote a file of one almost
// certainly ended it with a newline, and nothing at the edges of a key can be
// part of it.
//
// What a file of the loader's says is read once, where the app is built, as a
// key named any other way was: a key that is replaced takes a restart.
type Token = cfg.SecretOf[string, cfg.TrimSpaceDecoder]

// AccountConfig is the front door a customer's people sign in at.
//
// Empty `addr` is nowhere, like `control.addr`: a deployment that runs the
// account app as its own process leaves this out and `roster account serve`
// reads it from flags instead.
type AccountConfig struct {
	// Addr is where it listens. Empty is nowhere.
	Addr string `yaml:"addr"`

	// Roster is where roster's data plane speaks gRPC, and Connect is where
	// the same server speaks HTTP -- the page's own calls are handed on there.
	//
	// Both default to this deployment's own listeners when the account app runs
	// inside `roster serve`, because writing them again in the file that
	// already says `server.addr` is one more place for two answers to drift.
	// It is a default and not a shortcut: the call still goes out on a socket,
	// with a key, and comes back through the wall.
	Roster  string `yaml:"roster"`
	Connect string `yaml:"connect"`

	// Insecure dials roster without TLS.
	Insecure bool `yaml:"insecure"`

	// Base is this app's public origin, which every provider has registered as
	// the redirect.
	Base string `yaml:"base"`

	// Page is the built account page, served by this app. Empty serves none,
	// which is an API and no front end -- right for a deployment that puts the
	// page somewhere else.
	//
	// A block of one field rather than `static:` beside the rest, because
	// `admin.console.dir` is already the name for "the built UI directory
	// for this listener" and a reader who has seen one should be able to guess
	// the other. The flag is still `--static`, which is what it was.
	Page PageConfig `yaml:"page"`

	// Enrol is who a provider may sign in: `invited`, `expected`, `domains`
	// or `enrolling`. See [LoginConfig.Enrol], which says what each is.
	Enrol string `yaml:"enrol"`

	// PrivateHosts is the hosts off the internet this front door may ask a
	// provider at, each a name, an address or a network: `idp.corp.example`,
	// `10.20.0.5`, `10.20.0.0/16`.
	//
	// A `Connection` says where its provider is, and a connection with no
	// secret is its tenant's administrator's to write. So a front door asks a
	// provider -- for its document, at its token endpoint, for its keys and
	// its userinfo -- only at an address on the internet, and refuses this
	// machine, a private network, a link's own addresses and with them the
	// cloud's metadata service, whatever the name it was given resolves to.
	// A directory on the premises is at one of those, and which hosts inside
	// are a provider's is the deployment's to say: here, and nowhere a tenant
	// writes. A row this deployment's own file declares is held to it like
	// any other, since the rule is about the address.
	//
	// Named rather than a switch, as [MailConfig.PlaintextHosts] is and for
	// its reason: a switch would open every address inside to every tenant's
	// row. Empty is none.
	//
	// It is about what this process connects to itself. Where the environment
	// names a proxy (`HTTPS_PROXY`), a request goes out through that and where
	// the provider is, is the proxy's to refuse; this then holds only what
	// `NO_PROXY` sends direct.
	PrivateHosts []string `yaml:"private_hosts"`

	// TenantKeys is one tenant key per tenant fronted, by alias.
	//
	// Each a [Token]: a key is a secret and this file is not a place for one,
	// so a deployment writes where it is kept, `${env:NAME}` or
	// `${file:/path}`. The environment is the other form, merged with these:
	// one variable per tenant, `ROSTER_ACCOUNT_TENANT_KEY_<ALIAS>`, holding the
	// key. And `--tenant-key alias=rt_…` takes the key, which is in the process
	// list and says so.
	//
	// One of this and [AccountConfig.DeploymentKey]: a tenant running its own
	// copy names its `rt_` here.
	//
	// **Both empty, inside `roster serve`, is a key made at start**: the rows
	// `roster account provision` writes -- one deployment key, and in every
	// tenant with a `Host` row a holder, a role holding what the app calls as
	// itself, a binding and the nomination -- with the token kept in memory,
	// which is one replica: the reading [AccountConfig.Seal] gives an empty
	// value. A restart is a rotation. `roster account serve` still refuses with
	// neither, because somebody typed that one and a process whose only job is
	// the front door has nothing to do without a key.
	TenantKeys map[string]Token `yaml:"tenant_keys"`

	// DeploymentKey is one deployment key for every tenant fronted, narrowed on each call
	// to the holder that tenant nominated for it -- the shape the Login App
	// takes, and the one a roster operator running this for many tenants wants
	// (#76, `docs/apps.md`). A [Token], written where it is kept:
	// `${file:/run/roster-account/account.key}` is what `roster account
	// provision` writes. A tenant this app is put into later is fronted at the
	// first request for one of its names, with no restart.
	DeploymentKey Token `yaml:"deployment_key"`

	// Seal is the key sessions are sealed into the cookie under, 32 bytes of
	// base64, each a [Token]. Repeat to rotate: the first seals and every one
	// opens. Empty is a key made at start, which is one replica.
	Seal []Token `yaml:"seal"`

	// Terminal is whether a machine with no browser may ask for a key here:
	// `roster sign-in` prints a code, somebody types it into this app in a page
	// they are already signed in at, and the command is handed the key. RFC 8628,
	// and `account/device.go` says why the flow is in this app and not in roster.
	//
	// And whether an app may ask the same way to act for somebody at roster:
	// begun with `delegate`, the yes mints a delegation issued to the app
	// (`DelegationService/Issue`) rather than a key. One switch opens both, since
	// both are a door into an account a person approves at this page.
	//
	// **Off unless a deployment says so.** It is a door into an account, and the
	// narrowest default is what this repository does with those -- `Public` names
	// nothing and `login.enrol` is `invited`. Off, the endpoints answer 501 the
	// way the mail flows do when nothing can deliver, so a terminal -- or an app
	// asking to act for somebody -- is told rather than left polling for fifteen
	// minutes on a code nobody can approve.
	//
	// The blunt control beside it is not the same thing: granting no role that
	// names `ApiKey.Issue` turns off **every** self-service key, the page's own
	// app passwords included. This turns off one door and leaves the page alone.
	Terminal bool `yaml:"terminal"`

	// InsecureCookie drops `Secure`, for a page served over plain http in
	// development. Beside an `https` base it is refused ([secureBeside]).
	InsecureCookie bool `yaml:"insecure_cookie"`

	// Mail is how this front door delivers the links roster mints for it: a
	// recovery link, a link that confirms an address, a link that deletes an
	// account. Empty is a door that cannot, which is what it was: the flows
	// answer 501 and `/providers` offers none of them.
	Mail MailConfig `yaml:"mail"`

	// Limit is how many tries one address may make here; see [DoorLimit].
	Limit DoorLimit `yaml:"limit"`
}

// DoorLimit is what a front door on the internet counts (`account.limit`,
// `login.limit`).
type DoorLimit struct {
	// Address is how many tries one address may make at what a door counts
	// (`frontdoor/limit.go` says what, and why): a sign-in's forms, a
	// provider's round trip begun, a mailed link asked for or spent. Unset,
	// nothing is counted, which is what a door did.
	Address AddressLimit `yaml:"address"`
}

// AddressLimit is counting by the address a request comes from.
//
// **Where the address is, is the deployment's to say.** Behind an ingress
// every request comes from the ingress, and a limit by that is one bucket for
// everybody, so nothing is counted until [AddressLimit.From] says where.
type AddressLimit struct {
	// From is the header the deployment's proxy writes the client's address
	// in -- `CF-Connecting-IP`, `X-Real-IP`, `X-Forwarded-For`, of which the
	// first address is read -- or `peer`, the connection's own address, for a
	// door nothing stands in front of.
	//
	// A header named is the deployment saying every request reaches the door
	// through a proxy that writes it. Where one does not, whoever sent it
	// wrote the header, and is counted as the address they wrote: somebody
	// else's, or a new one each time. A request with no address there to read
	// is counted with every other such, and said in the log.
	From string `yaml:"from"`

	// Burst is how many tries one address may make at once, and Every how
	// often one more is allowed after that. Both are said wherever From is:
	// a number nobody measured is not this file's to pick.
	Burst int           `yaml:"burst"`
	Every time.Duration `yaml:"every"`
}

// meant refuses a limit that cannot be what was meant, naming its keys under
// `block`.
func (c AddressLimit) meant(block string) error {
	at := block + ".limit.address"
	switch {
	case c.From == "" && (c.Burst != 0 || c.Every != 0):
		return fmt.Errorf("%[1]s.from: where the address is, a header or peer; %[1]s.burst and %[1]s.every count nothing without it", at)
	case c.From == "":
		return nil
	case c.From != "peer" && !headerToken(c.From):
		return fmt.Errorf("%s.from: %q is neither peer nor the name of a header", at, c.From)
	case c.Burst < 1:
		return fmt.Errorf("%s.burst: how many tries one address may make at once, at least 1; it is %d", at, c.Burst)
	case c.Every <= 0:
		return fmt.Errorf("%s.every: how often one more try is allowed after the burst, a duration such as 3s; it is %s", at, c.Every)
	}

	return nil
}

// headerToken is whether `v` is a header's name as RFC 9110 spells a token.
func headerToken(v string) bool {
	if v == "" {
		return false
	}
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", r):
		default:
			return false
		}
	}

	return true
}

// MailConfig is the SMTP server the front door sends through
// (`package mail`). roster mints the links and this delivers them, which is
// D19's line: no server of roster's sends mail.
//
// One server, in the shape every transactional provider documents -- an
// address, a username, a password, a sender -- because the provider is the
// deployment's choice and SMTP is what all of them speak.
type MailConfig struct {
	// Addr is the server, `host:port`, as every dial in this file is
	// written. Empty sends nothing. A port left out is the one `tls` uses:
	// 587, 465, or 25.
	Addr string `yaml:"addr"`

	// Username and Password sign in. The password is a secret of the loader's
	// and is written where it is kept, `${env:NAME}` or `${file:/path}`: this
	// file is not a place for one, [AccountConfig.DeploymentKey]'s rule for the same
	// reason, and `roster config` prints one written as itself as
	// `<redacted>`. The username is a value that may be kept somewhere else
	// and usually is not: written as itself and printed so, or a reference,
	// because some providers' usernames are credentials too (SES's is derived
	// from an access key). Empty signs in as nobody.
	Username ref.String `yaml:"username"`
	Password cfg.Secret `yaml:"password"`

	// From is who a message is from: `Contoso <no-reply@contoso.example>`.
	// An address of a domain the provider was told is yours, so that what it
	// signs for that domain (SPF, DKIM) is what the message says it is from.
	From string `yaml:"from"`

	// Tls is how the connection is protected: `starttls`, the default, which
	// refuses a server that does not offer it; `implicit`, TLS from the first
	// byte, which is port 465; or `none`, in the clear, which reaches only this
	// machine or a host [MailConfig.PlaintextHosts] names.
	Tls string `yaml:"tls"`

	// PlaintextHosts is the hosts besides this machine that `tls: none` may
	// reach: a sink on the network in development, `mailpit` in a compose
	// file. Named rather than a switch, so that pointing `addr` at a provider
	// does not leave the connection in the clear.
	PlaintextHosts []string `yaml:"plaintext_hosts"`

	// Timeout bounds one message, from the dial to the server's last answer.
	// Empty is 30s.
	Timeout time.Duration `yaml:"timeout"`
}

// On is whether the front door sends mail.
func (c MailConfig) On() bool { return c.Addr != "" }

// Serves is whether this deployment answers a front door.
func (c AccountConfig) Serves() bool { return c.Addr != "" }

// Meant refuses an `account:` block whose values are not of their form, as
// [ScimConfig.Meant] does: each started and was found at the first request
// that read it. Asked by [Build] where the block is served, and by `roster
// account serve`; the flag is named beside the key, since this cannot tell
// which said it.
func (c AccountConfig) Meant() error {
	if err := webOrigin("account.base (--base)", c.Base); err != nil {
		return err
	}
	if err := secureBeside("account", c.Base, c.InsecureCookie); err != nil {
		return err
	}
	if err := c.Limit.Address.meant("account"); err != nil {
		return err
	}

	return dirThere("account.page.dir (--static)", c.Page.Dir)
}

// secureBeside refuses a front door's cookies without `Secure` where its base
// is `https`.
//
// `insecure_cookie` is for a page served over plain http, where a browser
// would not send a `Secure` cookie back. Beside an `https` base it is every
// browser handed its session without the flag, which is what an overlay got
// that said its own base and inherited the switch from `deploy/config.yaml`:
// told once at start, by a line of payday's that named no key.
func secureBeside(block, base string, insecure bool) error {
	if !insecure {
		return nil
	}
	u, err := url.Parse(base)
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return nil
	}

	return fmt.Errorf("%[1]s.insecure_cookie (--insecure-cookie) is on and %[1]s.base (--base) is https: "+
		"its cookies would go to every browser without Secure. take %[1]s.insecure_cookie out; it is for a page served over plain http", block)
}

// PageConfig is a built page, as a directory.
type PageConfig struct {
	// Dir is `ts/dist/account`, or wherever the build was put.
	Dir string `yaml:"dir"`
}

// LdapConfig is roster as a directory, for clients that speak nothing else.
type LdapConfig struct {
	// Addr speaks LDAP, offering StartTLS when `tls` is given. AddrTls speaks
	// LDAPS and needs it. Both empty is nowhere.
	Addr    string `yaml:"addr"`
	AddrTls string `yaml:"addr_tls"`

	// Roster is where roster's data plane speaks gRPC, defaulting to this
	// deployment's own for the reason [AccountConfig.Roster] gives.
	Roster string `yaml:"roster"`

	// Insecure dials roster without TLS.
	Insecure bool `yaml:"insecure"`

	// TenantKeys is one tenant key per tenant fronted, by alias, each a
	// [Token]. See [AccountConfig.TenantKeys];
	// `ROSTER_LDAP_TENANT_KEY_<ALIAS>` is merged with it.
	TenantKeys map[string]Token `yaml:"tenant_keys"`

	// DeploymentKey is one deployment key instead, answered in each tenant as the holder
	// that tenant nominated for it -- `roster control key add --allow
	// /roster.NominationService/List directory`, then `roster app install
	// directory` per tenant with the directory's role. A [Token]. One of this
	// and TenantKeys (#76).
	DeploymentKey Token `yaml:"deployment_key"`

	// Bases is a tenant's suffix, by alias. `o=<alias>` where none is given.
	Bases map[string]string `yaml:"bases"`

	// Bind is what a bind's password may be: `key`, an app password the person
	// minted, which is the default; `password`, their own; or `either`.
	Bind string `yaml:"bind"`

	// Tls is this server's certificate. Given, it offers StartTLS and enables
	// `addr_tls`.
	Tls TlsConfig `yaml:"tls"`

	// RequireTls refuses a bind in the clear: a client must StartTLS or arrive
	// on LDAPS first.
	RequireTls bool `yaml:"require_tls"`

	// MaxConns is how many connections the directory holds at once, and
	// MaxConnsPerAddr how many of them one address has (an IPv6 address
	// counted with the /64 it is in); one more is closed with nothing said.
	// Nought, in the file or in a `Config` made in Go, is the default:
	// 1024 and 256, `ldap/wire`'s, which `roster`'s command line also puts
	// here before the file is read so that `roster config` shows them. It is
	// never *no bound*. Below nought is refused ([LdapConfig.Meant]). What a connection
	// costs, and so what raising either spends, is said beside the defaults
	// (`ldap/wire/listen.go`).
	MaxConns        int `yaml:"max_conns"`
	MaxConnsPerAddr int `yaml:"max_conns_per_addr"`
}

// Serves is whether this deployment answers LDAP.
func (c LdapConfig) Serves() bool { return c.Addr != "" || c.AddrTls != "" }

// Meant refuses an `ldap:` block whose values are not of their form; see
// [AccountConfig.Meant].
//
// A suffix holds an `=`, and one that does not is what a suffix written with
// its own commas in `ROSTER_LDAP_BASES` becomes: the environment parts a map's
// pairs at commas, so `acme=dc=acme,dc=example` is two tenants, the second
// called `dc` under `example`. The flow form, `{acme: "dc=acme,dc=example"}`,
// is read whole.
//
// And a bound on connections below nought, which cannot be meant: nought is
// the default, as it is left unsaid, so that a program carrying roster in its
// own process starts a directory without knowing either number.
func (c LdapConfig) Meant() error {
	for alias, suffix := range c.Bases {
		if !strings.Contains(suffix, "=") {
			return fmt.Errorf("ldap.bases.%s (--base): %q is no suffix, which is attributes and their values, as "+
				"dc=acme,dc=example. In ROSTER_LDAP_BASES a suffix with commas is written in the flow form, "+
				"'{acme: \"dc=acme,dc=example\"}': written as pairs, the commas part it", alias, suffix)
		}
	}
	if c.MaxConns < 0 {
		return fmt.Errorf("ldap.max_conns: %d connections at once cannot be meant; write how many the directory "+
			"holds, or leave it out (or 0) for 1024", c.MaxConns)
	}
	if c.MaxConnsPerAddr < 0 {
		return fmt.Errorf("ldap.max_conns_per_addr: %d connections from one address cannot be meant; write how many "+
			"one address has, or leave it out (or 0) for 256", c.MaxConnsPerAddr)
	}

	return nil
}

// ScimConfig is roster as a SCIM 2.0 endpoint: where a directory pushes the
// people it provisions (`docs/scim.md`).
//
// A listener of its own and not a path on `server.http`, though a deployment
// exposes it at a path: that listener answers every RPC over Connect, so a
// proxy rule that forwarded a little too much would publish all of it to the
// directory's cloud. Here a rule that forwards too much publishes SCIM.
type ScimConfig struct {
	// Addr speaks HTTP, the path `/scim/v2`. Empty is nowhere.
	Addr string `yaml:"addr"`

	// Roster is where the data plane speaks gRPC, defaulting to this
	// deployment's own for the reason [AccountConfig.Roster] gives.
	Roster string `yaml:"roster"`

	// Insecure dials roster without TLS.
	Insecure bool `yaml:"insecure"`

	// Concurrency is how many requests of one tenant's directory are worked
	// on at once, counted by the tenant the key is of: a directory's cycle is
	// a burst, and the rate a tenant's callers are held to is shared with its
	// people signing in. Asking roster who a key is, for a key not
	// remembered, is held to the same number for the process. Four when
	// nought or unsaid; below nought is refused ([ScimConfig.Meant]).
	Concurrency int `yaml:"concurrency"`
}

// Serves is whether this deployment answers SCIM.
func (c ScimConfig) Serves() bool { return c.Addr != "" }

// Meant refuses a `scim:` block that cannot be meant, as [AuditMeant] does an
// `audit:` one: a `concurrency` below nought was read as four with nothing
// said.
func (c ScimConfig) Meant() error {
	if c.Concurrency < 0 {
		return fmt.Errorf("scim.concurrency: %d requests at once cannot be meant; write how many of one "+
			"tenant's directory are worked on together, or leave it out for four", c.Concurrency)
	}

	return nil
}

// DoorConfig is the door: what a reverse proxy's forward-auth asks about each
// request to an app with no sign-in of its own (`package door`, #819).
//
// A listener of its own and not a path on `server.http`, for [ScimConfig]'s
// reason: that listener answers every RPC over Connect, and a proxy rule that
// forwarded a little too much would publish all of it.
//
// **And not one for the internet.** It is asked by the reverse proxy and by
// nothing else. It believes `X-Forwarded-Host` and `X-Forwarded-Method`, since
// they are the proxy's words about the request, and whoever reaches it directly
// writes both themselves.
type DoorConfig struct {
	// Addr speaks HTTP, and every path of it is the door: a forward-auth is
	// told one address, and which it is asked at is not read. Empty is nowhere.
	Addr string `yaml:"addr"`

	// Connect is roster's data plane over HTTP, `server.http` with its
	// `allow_web` on, spelled as [AccountConfig.Connect] is. Inside `roster
	// serve` it defaults to this deployment's own, for the reason
	// [AccountConfig.Roster] gives ([Config.ServedDoor]).
	Connect string `yaml:"connect"`

	// Key is the door's own at roster, a [Token]: a deployment key, narrowed to
	// Tenant, or a key of the tenant's, which says its tenant itself.
	Key Token `yaml:"key"`

	// Tenant is whose people the door knows, by alias or identifier: required
	// with a deployment key, and refused beside a tenant's own.
	Tenant string `yaml:"tenant"`

	// App is the door's alias at roster, which a person's key is for.
	App string `yaml:"app"`

	// Account is the account front door as a caller reaches it, where the
	// refusal says a key is asked for. Written out and never called. Inside
	// `roster serve` it defaults to [AccountConfig.Base] where that is said.
	Account string `yaml:"account"`

	// Life is how long the key a refusal proposes lasts. Unsaid is ninety days
	// ([door.Life]).
	Life time.Duration `yaml:"life"`

	// Headers maps each header to id, alias or verified_email. By default
	// X-Auth-Request-User and X-Auth-Request-Email both carry the holder ID.
	Headers map[string]string `yaml:"headers"`

	// Email selects the domain for verified_email. A service inherits
	// headers and email together or replaces both with its own policy.
	Email *door.EmailPolicy `yaml:"email"`

	// Assertion names the issuer used only by services opting into a
	// signed identity for scoped keys. Its public keys have their own socket.
	Assertion *DoorAssertion `yaml:"assertion"`

	// Services restricts entry by host and path for both keys and browsers.
	// Omit it to keep the app responsible for all access decisions.
	Services []door.Service `yaml:"services"`

	// Browser is how a request without a key can sign in.
	Browser DoorBrowser `yaml:"browser"`
}

// DoorSite and DoorSession are the per-site settings a process can supply
// alongside the door's own. The database driver stays in the serving process.
type DoorSite = browserconfig.SiteConfig
type DoorSession = browserconfig.SessionConfig

// DoorBrowser serves the named sites itself. Other hosts can still use
// the deployment's existing sign-in proxy.
type DoorBrowser struct {
	// Addr serves the browser's OIDC routes. Only the reverse proxy may
	// reach the separate forward-auth listener at DoorConfig.Addr.
	Addr string `yaml:"addr"`

	// Sites opt in by origin. Postgres is the shared connection string
	// for those which need immediate session revocation.
	Sites    []DoorSite `yaml:"sites"`
	Postgres Token      `yaml:"postgres"`

	// Auth is the sign-in proxy's forward-auth endpoint.
	Auth string `yaml:"auth"`

	// SignIn is where a browser Auth answered 401 is sent, `{url}` in it being
	// the address that was asked for. Empty passes the 401 on.
	SignIn string `yaml:"sign_in"`
}

// Serves is whether this deployment answers a forward-auth.
func (c DoorConfig) Serves() bool { return c.Addr != "" }

// Meant checks the listeners without contacting Roster, an issuer or a store.
func (c DoorConfig) Meant() error {
	_, err := c.build(nil, nil)
	return err
}

// Build makes a key-only door or one delegating to an external proxy.
// A site that manages its own sessions needs [DoorConfig.BuildWithSites].
func (c DoorConfig) Build(log *slog.Logger) (*door.Door, error) {
	return c.BuildWithSites(log, nil)
}

// BuildWithSites opens the configured sites after validation. Both kinds
// of credentials are checked against the same tenant and caller cache.
func (c DoorConfig) BuildWithSites(log *slog.Logger, open func(*bearer.Callers) (map[string]door.Site, error)) (*door.Door, error) {
	h, err := c.Handlers(log, open)
	if err != nil {
		return nil, err
	}
	return h.ForwardAuth, nil
}

// Handlers binds the forward-auth and public keys to the same issuer.
func (c DoorConfig) Handlers(log *slog.Logger, open func(*bearer.Callers) (map[string]door.Site, error)) (*DoorHandlers, error) {
	if len(c.Browser.Sites) != 0 && open == nil {
		return nil, errors.New("door.browser.sites: the browser listener must be opened with the door")
	}
	return c.build(log, open)
}

func (c DoorConfig) build(log *slog.Logger, open func(*bearer.Callers) (map[string]door.Site, error)) (*DoorHandlers, error) {
	// `door.New` refuses one in Account itself; asked here as well, so that the
	// four are refused in the same words.
	for _, v := range []struct{ key, address string }{
		{doorKeys["At"], c.Connect},
		{doorKeys["Account"], c.Account},
		{doorKeys["Browser.Auth"], c.Browser.Auth},
		{"door.browser.sign_in", c.Browser.SignIn},
	} {
		if err := noCredential(v.key, v.address); err != nil {
			return nil, err
		}
	}

	key, err := c.Key.Value()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", doorKeys["Key"], err)
	}
	keys, err := bearer.New(bearer.Config{At: c.Connect, Key: key, Tenant: c.Tenant})
	if err != nil {
		return nil, doorWorded(err)
	}

	b := c.Browser
	if (b.Addr != "") != (len(b.Sites) != 0) {
		return nil, errors.New("door.browser.addr and door.browser.sites: the browser routes need both an address and a site")
	}
	if b.Addr != "" {
		_, port, err := net.SplitHostPort(b.Addr)
		if _, portErr := strconv.ParseUint(port, 10, 16); err != nil || portErr != nil {
			return nil, errors.New("door.browser.addr: expected an address with a numeric port, as :4182")
		}
		if b.Addr == c.Addr {
			return nil, errors.New("door.browser.addr: use a separate address from door.addr for the public browser routes")
		}
	}
	if err := browserconfig.Check(b.Sites, b.Postgres); err != nil {
		return nil, err
	}

	headers, err := door.ParseHeaders(c.Headers)
	if err != nil {
		return nil, doorWorded(err)
	}
	// Validation precedes opening the sites, so door.New cannot yet
	// see which cookies those sites need.
	for name := range headers {
		if len(b.Sites) > 0 && (strings.EqualFold(name, "Cookie") || strings.EqualFold(name, "Set-Cookie")) {
			return nil, fmt.Errorf("door.headers: %s is reserved for browser sessions", name)
		}
	}

	args := door.Config{
		Keys:     keys,
		App:      c.App,
		Account:  c.Account,
		Life:     c.Life,
		Headers:  headers,
		Email:    c.Email,
		Services: c.Services,
		Browser:  door.Browser{Auth: b.Auth, SignIn: b.SignIn},
		Log:      log,
	}
	h := &DoorHandlers{}
	if c.Assertion != nil {
		signer, err := c.Assertion.open(c.Addr, b.Addr)
		if err != nil {
			return nil, err
		}
		args.Issuer = signer
		h.JWKS = publicKeys(signer.JWKS())
	}
	d, err := door.New(args)
	if err != nil {
		return nil, doorWorded(err)
	}
	h.ForwardAuth = d
	if open == nil || len(b.Sites) == 0 {
		return h, nil
	}

	args.Browser.Sites, err = open(keys)
	if err != nil {
		return nil, err
	}
	// A missing site would silently fall through to the external proxy.
	if len(args.Browser.Sites) != len(b.Sites) {
		return nil, errors.New("door.browser.sites: the opened sites must match the configured sites")
	}
	for _, site := range b.Sites {
		u, err := url.Parse(site.Origin)
		if err != nil || args.Browser.Sites[strings.ToLower(u.Hostname())] == nil {
			return nil, fmt.Errorf("door.browser.sites: site %q was not opened", site.ID)
		}
	}
	h.ForwardAuth, err = door.New(args)
	if err != nil {
		return nil, doorWorded(err)
	}
	return h, nil
}

// doorKeys is the block's name for each field `door.New` and `bearer.New`
// refuse, with the flag beside it where there is one.
var doorKeys = map[string]string{
	"At":            "door.connect (--connect)",
	"Key":           "door.key (--key)",
	"Tenant":        "door.tenant (--tenant)",
	"App":           "door.app (--app)",
	"Account":       "door.account (--account)",
	"Life":          "door.life",
	"Headers":       "door.headers",
	"Email":         "door.email",
	"Email.Domain":  "door.email.domain",
	"Issuer":        "door.assertion",
	"Services":      "door.services",
	"Browser.Auth":  "door.browser.auth",
	"Browser.Sites": "door.browser.sites",
}

// doorWorded is a refusal of `door.New` or `bearer.New`, which begins with the
// package and the field, beginning with the block's key instead.
func doorWorded(err error) error {
	_, rest, _ := strings.Cut(err.Error(), ": ")
	field, why, _ := strings.Cut(rest, ": ")
	key, ok := doorKeys[field]
	if !ok {
		return err
	}

	return fmt.Errorf("%s: %s", key, strings.ReplaceAll(why, "Browser.SignIn", "door.browser.sign_in"))
}

// ServedDoor is `door:` as `roster serve` opens it, with what the rest of the
// file says already: this deployment's own HTTP listener as `connect`, and the
// front door's own origin as `account`.
//
// A default and not a shortcut, as [AccountConfig.Roster] says. Where there is
// no such listener to default to, the start is refused. So is one with no
// control plane, where the door's own key would be read: the door started, and
// every caller's key was answered 503. A `door.connect` that is said may be
// another roster's, and is left to be asked.
func (c Config) ServedDoor() (DoorConfig, error) {
	d := c.Door
	if d.Connect == "" {
		if c.Server.Http.Addr == "" || !c.Server.Http.AllowWeb {
			return d, errors.New("door.connect: the door asks roster over HTTP, and this deployment answers no call there. " +
				"name server.http.addr and turn server.http.allow_web on, or say door.connect")
		}
		if !c.Control.Serves() {
			return d, errors.New("door: the door asks roster with a key of its own, and control.db.driver names no database, so " +
				"no key is read and nobody would be let in. name a control plane, or another roster in door.connect, or take the block out")
		}
		d.Connect = "http://" + c.Server.Http.Addr
	}
	if d.Account == "" {
		d.Account = c.Account.Base
	}

	return d, nil
}

// LoginConfig is the Login App: the box Hydra hands a `login_challenge` to.
//
// The third consumer, and the one whose settings are not all roster's -- it has
// an `hydra` block, because the glue is the glue. Everything else reads like
// the two above: named is a listener, empty is nowhere, and the key is written
// where it is kept.
type LoginConfig struct {
	// Addr is where it listens. Empty is nowhere.
	Addr string `yaml:"addr"`

	// Roster is where the data plane speaks gRPC, defaulting to this
	// deployment's own for the reason [AccountConfig.Roster] gives.
	Roster string `yaml:"roster"`

	// Insecure dials roster without TLS.
	Insecure bool `yaml:"insecure"`

	// Hydra is the one thing here that is not roster's.
	Hydra HydraConfig `yaml:"hydra"`

	// DeploymentKey is the **one** credential this instance holds, a [Token],
	// and it is a deployment key (`rk_`).
	//
	// # It was a map, and both maps are gone
	//
	// `keys` was one `rt_` per tenant fronted, by alias, and `clients` said which
	// OAuth clients were whose so that the right key could be picked. Two things
	// per customer for a roster operator to write, one of them a secret to
	// distribute and rotate -- and the client map forced a **Hydra registration
	// per customer**, because a discriminator that is the client cannot tell two
	// tenants of one product apart.
	//
	// Now: one key, and which tenant a flow is about comes from the redirect the
	// authorization request named, resolved through that tenant's own `Host` row.
	// So adding a customer is a row they write themselves (#42) and nothing here
	// changes. `login/at.go` is the resolution and why the client could not stay.
	//
	// # Why an `rk_` is allowed to be this app's credential now
	//
	// `docs/login.md` refused one: an `rk_` resolves to a frame with no tenant,
	// so what separated customers would be this app's own code. A `Nomination`
	// answers it rather than waiving it -- every call goes out with `roster-at`
	// and is answered as the holder that tenant nominated for this app's key,
	// with their bindings and nothing wider (#43, #73). The wall is still what
	// separates them; it is applied per request instead of per process.
	//
	// **Empty, inside `roster serve`, is a key made at start**, with the
	// nominations that go with it -- what `roster login provision` writes,
	// without the file -- kept in memory, which is one replica. It needs the
	// control plane an `rk_` lives in, and `roster login serve` still refuses
	// with none, for [AccountConfig.TenantKeys]'s reason.
	DeploymentKey Token `yaml:"deployment_key"`

	// Tenants is the tenants this app serves, by alias. Empty, the default,
	// is every tenant that nominated its key, which is what `roster login
	// provision` does in every tenant with a name.
	//
	// Said, it serves those and asks about no other: which tenant claims a
	// name is asked as its nominee in each, in this order, and sign-outs are
	// heard on one stream a tenant, each as the nominee there -- the two calls
	// that otherwise go out as the key itself, of no tenant
	// (`login.Config.Tenants`). Its key then holds nothing of its own and is
	// minted `--narrowed`; the nominee's role holds what `roster login methods
	// --tenants` prints. It is a door outside for a tenant of outsiders, and
	// `docs/login.md`, *A door for some tenants only*, is how one is set up.
	Tenants []string `yaml:"tenants"`

	// Admission restricts sign-in to particular OAuth clients for a tenant
	// or named holders in it. The tenant and holders are named by their
	// identifiers. A covered holder must have the permission for the client
	// and cannot sign in to an unlisted one. Omission leaves sign-in unchanged.
	Admission []admission.Policy `yaml:"admission"`

	// Callbacks is which of this deployment's names each OAuth client is
	// served at, and the callbacks it has there: the Login App, which holds
	// the issuer's admin address, adds them to the client's registration as a
	// tenant is given a name (#708, `login/callbacks.go`).
	//
	//	callbacks:
	//	  - client: loft
	//	    names: ["*.loft.example"]
	//	    redirects: ["https://{name}/auth/callback"]
	//	    after_logout: ["https://{name}/"]
	//
	// It adds and it never takes away, and it registers no client: a client is
	// the product's, and the one named here is one the issuer already holds.
	// Empty, the default, registers nothing and the key is minted as it was.
	// Refused beside [LoginConfig.Tenants]: a door outside for some tenants is
	// not to list every tenant's names.
	Callbacks []LoginCallback `yaml:"callbacks"`

	// Base is this app's public origin, which every provider has registered as
	// the redirect: `https://login.example.com`.
	//
	// **One for the whole app**, unlike the account app's, which has a host per
	// tenant. Hydra sends every browser here under one name, so there is one
	// callback and which tenant it belongs to comes from the state. An
	// tenant adding a `Connection` registers this URL with their directory.
	Base string `yaml:"base"`

	// Enrol is who a directory may sign in. Empty is `invited`.
	//
	//	invited    only somebody already linked -- an `Identity` row somebody
	//	           wrote, naming the subject that directory asserts
	//	expected   somebody an tenant entered, matched by the **address** on
	//	           their row, and nobody else
	//	domains    that, and a stranger whose address the directory says is
	//	           verified, at a mail domain of the tenant that names the
	//	           connection they arrived through
	//	enrolling  that, and any stranger, named by the local part of their
	//	           address where the directory says it is verified
	//
	// It is the ceiling for every tenant this front door serves, and each may
	// narrow it with its own `config.enrol` (`TenantConfig.enrol`), read at
	// the sign-in; none widens it. So a front door at `enrolling` makes a
	// person of anybody a directory vouches for in every tenant that has not
	// said otherwise, and a tenant that should not have that says so.
	//
	// `expected` is what an tenant means by *putting people in*, and
	// `invited` is not: the subject a directory asserts is issued there and is
	// not knowable in advance, so an tenant entering somebody has their
	// address and nothing else. `invited` can therefore admit nobody at all
	// through a directory, which is right for a deployment that writes
	// `Identity` rows itself and is a trap for one that does not.
	//
	// Matching adds one condition over what an `Email` row already is (*a way
	// to sign in as whoever the row is about*, `CLAUDE.md`): the directory has
	// to say the address is **verified**. One that lets somebody type an
	// address into their own profile would otherwise hand out whichever account
	// carries it. A name is read off an address on the same condition: a
	// stranger whose address nobody checked is enrolled under a name nobody
	// chose, and not under whatever they typed before the `@`.
	//
	// `enrolling` and `domains` need the key to hold `HolderService.Add`, which
	// the one `roster login provision` mints does not: making people is a
	// wider grant than signing them in, and `--enrol` is what says so out
	// loud.
	Enrol string `yaml:"enrol"`

	// PrivateHosts is the hosts off the internet this app may ask a provider
	// at; see [AccountConfig.PrivateHosts], which says why it asks only
	// outside unless told.
	PrivateHosts []string `yaml:"private_hosts"`

	// Consent is what happens at the consent hop: `skip`, which grants what the
	// client asked for and draws nothing, or `ask`, which draws a screen.
	//
	// Empty is `skip`, and that is a decision rather than an omission. A
	// client is registered with Hydra by whoever runs this deployment, for its
	// own tenants' apps, so the ordinary one is first-party, and a consent
	// screen for an app the tenant wrote is a dialog people learn to click
	// through. `ask` is for a deployment that registers clients somebody else
	// wrote, where the screen is the whole point.
	//
	// A device's flow (RFC 8628) is drawn the screen whichever this says: the
	// screen its code is typed at cannot name the client, so the consent is
	// where somebody first sees whose device they are letting in.
	Consent string `yaml:"consent"`

	// Remember is how long Hydra should skip the form for a browser that has
	// already signed in. Use at least one second to remember a browser.
	// Zero asks every time. The Login App then forgets the connection
	// the browser used last and draws the page (`login/lastway.go`).
	Remember time.Duration `yaml:"remember"`

	// Seal is the key sessions are sealed into the cookie under; see
	// [AccountConfig.Seal]. A second replica has to be able to open one.
	//
	// The session here lasts as long as [LoginConfig.Remember]: it is this
	// app's half of the same fact Hydra keeps, and what it holds is a
	// delegation narrowed to `Me.Get` about one person. It was closed at the
	// redirect for a while, which made every flow after the first hand back a
	// token with no name and no address in it.
	Seal []Token `yaml:"seal"`

	// InsecureCookie drops `Secure`, for a page served over plain http in
	// development. Beside an `https` base it is refused ([secureBeside]).
	InsecureCookie bool `yaml:"insecure_cookie"`

	// Page is the built sign-in page (`ts/dist/login`). Empty serves none: the
	// app embeds no page, and `/login` answers 404, *this deployment serves no
	// sign-in page*. A directory that is not there is refused at start.
	Page PageConfig `yaml:"page"`

	// Limit is how many tries one address may make here; see [DoorLimit].
	Limit DoorLimit `yaml:"limit"`
}

// LoginCallback is one client's callbacks at the names it is served at
// ([LoginConfig.Callbacks]).
type LoginCallback struct {
	// Client is the client's id at the issuer, which holds it already.
	Client string `yaml:"client"`

	// Names is which of the deployment's `Host` names the client is served
	// at: each an exact name, or `*.` before a name, where `*` is exactly one
	// label. A name no entry covers is nobody's here, and is left to whoever
	// registers it by hand: a customer's own domain is written out.
	Names []string `yaml:"names"`

	// Redirects and AfterLogout are URLs with `{name}` once, in the host,
	// written for every name covered into the client's `redirect_uris` and
	// `post_logout_redirect_uris`. AfterLogout may be left out.
	Redirects   []string `yaml:"redirects"`
	AfterLogout []string `yaml:"after_logout"`
}

// callbackName is what a callback's URL says a name is in.
const callbackName = "{name}"

// meant refuses an entry of `login.callbacks` not of its form, naming its key.
func (c LoginCallback) meant(key string) error {
	switch {
	case c.Client == "":
		return fmt.Errorf("%s.client: which client of the issuer's these are callbacks of", key)
	case len(c.Names) == 0:
		return fmt.Errorf("%s.names: which names the client is served at, as an exact name or *. before a name", key)
	case len(c.Redirects) == 0:
		return fmt.Errorf("%s.redirects: the callback at each name, as https://{name}/callback", key)
	}
	for i, v := range c.Names {
		if err := callbackPattern(v); err != nil {
			return fmt.Errorf("%s.names[%d]: %q %w", key, i, v, err)
		}
	}
	for _, f := range []struct {
		key string
		vs  []string
	}{{"redirects", c.Redirects}, {"after_logout", c.AfterLogout}} {
		for i, v := range f.vs {
			if err := callbackURL(v, c.Names); err != nil {
				return fmt.Errorf("%s.%s[%d]: %q %w", key, f.key, i, v, err)
			}
		}
	}

	// The issuer refuses a `post_logout_redirect_uri` at no registered
	// redirect's origin, and the whole patch that carried it, so an
	// `after_logout` that would be one is refused here rather than at every
	// round.
	for i, v := range c.AfterLogout {
		if !slices.ContainsFunc(c.Redirects, func(r string) bool { return callbackOrigin(r) == callbackOrigin(v) }) {
			return fmt.Errorf("%s.after_logout[%d]: %q is at the scheme, host and port of none of the entry's redirects, and the issuer refuses one that is", key, i, v)
		}
	}

	return nil
}

// callbackOrigin is a callback's scheme, host and port, `{name}` and all, as
// the issuer compares a sign-out's URL with the redirects.
func callbackOrigin(v string) string {
	u, err := url.Parse(strings.Replace(v, callbackName, "name.callback.invalid", 1))
	if err != nil {
		return ""
	}

	return u.Scheme + "://" + u.Hostname() + ":" + u.Port()
}

// callbackPattern refuses a name of `login.callbacks` that is neither a name
// as a `Host` holds one nor `*.` before one, `*` being exactly one label.
func callbackPattern(v string) error {
	name, _ := strings.CutPrefix(v, "*.")
	if front.Hostname(name) != name || name == "" {
		return fmt.Errorf("is no name as a Host holds one: in small letters, with no port and no dot at its end")
	}
	if why := front.NotHostname(name); why != "" {
		return fmt.Errorf("is no pattern: %s; a pattern is an exact name, or *. before a name, where * is one label", why)
	}

	return nil
}

// callbackURL refuses a callback of `login.callbacks` with no `{name}`, with
// it twice or outside the host, with a fragment, or that is no `https` URL.
// `http` is taken only where every name the entry covers is a loopback
// address, which is what the Login App reads an `http` redirect as anywhere
// (`login/at.go`): `127.0.0.1` or `::1`.
func callbackURL(v string, names []string) error {
	if strings.Count(v, callbackName) != 1 {
		return fmt.Errorf("says %s once, in the host, where it says %d times", callbackName, strings.Count(v, callbackName))
	}
	const marker = "name.callback.invalid"
	u, err := url.Parse(strings.Replace(v, callbackName, marker, 1))
	if err != nil || u.Host == "" || !strings.Contains(u.Hostname(), marker) {
		return fmt.Errorf("is no URL with %s in its host, as https://{name}/callback", callbackName)
	}
	if u.User != nil {
		return fmt.Errorf("carries a credential before its host")
	}
	if strings.Contains(v, "#") {
		return fmt.Errorf("carries a fragment, which the issuer refuses in a redirect")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		for _, n := range names {
			if n != "127.0.0.1" && n != "::1" {
				return fmt.Errorf("is http at %s, which is no loopback address; a callback is https but at 127.0.0.1 or ::1", n)
			}
		}

		return nil
	}

	return fmt.Errorf("is no https URL")
}

// HydraConfig is where Hydra's admin API answers.
type HydraConfig struct {
	// Admin is its base URL, e.g. `http://hydra:4445`.
	//
	// **Private by construction.** Anybody who reaches this can sign anybody in
	// as anybody, so what protects it is that it is not routable rather than a
	// credential. A deployment that puts a proxy in front says so with [Header].
	Admin string `yaml:"admin"`

	// Header is sent with every admin call, as `Name: value`, for that proxy.
	// The deployment's arrangement and not this app's. A secret to the loader,
	// since a header for a proxy is a credential: `roster config` prints none
	// of its values.
	Header map[string]string `yaml:"header" cfg:",secret"`
}

// Serves is whether this deployment answers a login flow.
func (c LoginConfig) Serves() bool { return c.Addr != "" }

// Meant refuses a `login:` block whose values are not of their form; see
// [AccountConfig.Meant].
func (c LoginConfig) Meant() error {
	if c.Remember != 0 && c.Remember < time.Second {
		return fmt.Errorf("login.remember: use zero or at least 1s, got %s", c.Remember)
	}
	if err := webOrigin("login.hydra.admin (--hydra)", c.Hydra.Admin); err != nil {
		return err
	}
	if err := webOrigin("login.base (--base)", c.Base); err != nil {
		return err
	}
	if err := secureBeside("login", c.Base, c.InsecureCookie); err != nil {
		return err
	}
	if err := c.Limit.Address.meant("login"); err != nil {
		return err
	}
	if _, err := admission.Compile(c.Admission); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, v := range c.Tenants {
		switch {
		case v == "" || v != strings.TrimSpace(v) || strings.HasPrefix(v, front.TenantMark):
			return fmt.Errorf("login.tenants: %q: a tenant's alias, as it is written, with no %q before it", v, front.TenantMark)
		case seen[v]:
			return fmt.Errorf("login.tenants: %s is named twice; name each tenant once", v)
		}
		seen[v] = true
	}
	if len(c.Callbacks) > 0 && len(c.Tenants) > 0 {
		return fmt.Errorf("login.callbacks: said beside login.tenants, and a door outside for some tenants is not to list " +
			"every tenant's names; the door every tenant signs in at registers its callbacks")
	}
	clients := map[string]bool{}
	for i, v := range c.Callbacks {
		key := fmt.Sprintf("login.callbacks[%d]", i)
		if err := v.meant(key); err != nil {
			return err
		}
		if clients[v.Client] {
			return fmt.Errorf("%s.client: %s is named twice; one entry a client, with every name it is served at", key, v.Client)
		}
		clients[v.Client] = true
	}

	return dirThere("login.page.dir (--static)", c.Page.Dir)
}

// TlsConfig is a certificate and the key that goes with it, each a value of
// the file as a listener's `tls:` is: `${file:/path}`, `${env:NAME}` or the
// PEM itself. `roster config` prints `cert` and leaves `key` out, by its name.
//
// They are read when the listener is built, so a certificate that is
// replaced takes a restart.
type TlsConfig struct {
	Cert ref.String `yaml:"cert"`
	Key  ref.String `yaml:"key"`
}

// IsSet is whether a certificate was named.
func (c TlsConfig) IsSet() bool { return !c.Cert.IsZero() || !c.Key.IsZero() }
