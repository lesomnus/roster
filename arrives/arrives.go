// Package arrives is a `Connection` row turned into a relying party.
//
// # Why it is not in `frontdoor`
//
// `frontdoor`'s package comment says what it lifted out and what it left: *the
// half that is the same in every app, and the half that is that app's -- its
// provider, its pages, its enrolment policy -- left where it was.* That is
// still right about `examples/sso`, whose provider is three lines of its own
// configuration and has nothing to do with roster.
//
// It is not right about roster's own two front doors. Both read the operator's
// providers out of roster -- `Connection`, added on the admin console's *arrives
// through* panel -- and a `Connection` is roster's vocabulary, not an app's.
// `frontdoor` knows nothing about roster's entities on purpose, so a package
// that turns one into an `oauth2.Config` does not belong inside it.
//
// # Why it is not two copies
//
// Because it was, for an afternoon, and the repository has the same lesson
// written down once already: the Login App's page began as a worse copy of the
// account page's sign-in and the fix was `ts/lib/signin.tsx`. The relying party
// is the larger and more dangerous version of that copy -- the discovery cache,
// the client secret, the nonce, the token verification and the enrolment policy
// -- and a second one drifts silently, because both compile.
//
// # What is still the app's
//
// The state parameter and the cookie that binds a browser to it, where the
// browser is sent afterwards, and which tenant it arrived in. This takes a
// tenant it is given and never works one out: `account/` reads the host and the
// Login App reads Hydra's challenge, and neither answer is available here.
//
// And the route the answer comes back to, `GET /callback/{tenant}/{connection}`
// on the app's own mux: [Providers.Begin] tells each provider that path for
// that connection, and [Providers.Claim] reads which connection it names.
package arrives

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/slug"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
)

// Caller is who a provider said signed in, before this deployment has decided
// whether that is anybody here.
type Caller struct {
	// Which operator they arrived at -- the fact the app established and
	// roster cannot read off a token, carried by the round trip the app began
	// for that tenant ([Trip]).
	Tenant      pdid.Id
	TenantAlias string

	// Provider is the `Connection.name`, which is what `Identity.provider`
	// stores; Subject is the provider's immutable identifier for them, never an
	// address or a username -- the claim the connection names
	// (`Connection.subject_claim`), which is `sub` unless it says otherwise.
	Provider string
	Subject  string

	// sub is the ID token's own `sub`, kept when the connection names another
	// claim as the subject. It is what the person's identity was keyed by
	// before the connection moved to that claim, so [Providers.Known] can find
	// them by it once, and it is who userinfo answers about (OpenID Connect
	// Core 5.3.2). Empty when Subject is the `sub`.
	sub string

	// claim is the claim the connection names its people by
	// (`Connection.subject_claim`), which is what gives Subject a shape where
	// it has one: an `oid` is a GUID ([unkept]). Empty is a connection that
	// names none, and so `sub`.
	claim string

	// What else the token carried, for a policy that names people by it.
	Email    string
	Verified bool
	Name     string

	// Personal is an account its provider says is nobody's but the person's own:
	// at Google, one whose token names no organisation (`hd`). False is an
	// organisation's, or a provider that does not say.
	//
	// It is what a verified address is worth to a tenant's directory: a
	// personal account verified at a domain the tenant routes to this
	// connection is not one of its organisation's people ([Domains],
	// [Providers.personal]). `google.go` says why `hd` and nothing else.
	Personal bool

	// Picture is the token's `picture` claim: where the provider says a
	// picture of them is, when it said so in the token. Entra never does; its
	// userinfo does, and [Providers.Fill] reads that only when a picture is
	// wanted. GitHub's is the account's `avatar_url`.
	Picture string

	// Authenticated is when the provider says it authenticated them: the
	// token's `auth_time`, and zero when it said nothing -- GitHub issues no
	// token to say it in, and Google says it only where its project lets it
	// (`google.go`). Not when this sign-in happened: a provider that
	// remembered them answers without asking, and its `auth_time` is the
	// last time it did ask. [Providers.Begin] with `again` is how an app asks
	// for a moment ago, of a provider that takes the request.
	Authenticated time.Time

	// token is what the exchange handed over, kept for [Providers.Fill] to ask
	// the provider with and for nothing else. Unexported, so it is never in
	// anything an app logs or passes on by accident.
	token *oauth2.Token

	// issuer is the one the connection named when they signed in, which is
	// whose token that is: a row moved since is another provider, and is asked
	// nothing with it.
	issuer string
}

// tokenSub is the ID token's `sub`, whichever claim Subject is.
func (c Caller) tokenSub() string {
	if c.sub != "" {
		return c.sub
	}

	return c.Subject
}

// Enrol decides what happens when somebody signs in at a provider and roster
// has never seen them.
//
// roster cannot answer that: whether a stranger with a valid Google account
// gets an account here, and as whom, is a policy and every deployment has a
// different one. A policy answers with the holder they are; [Providers.Known]
// links the identity to that holder itself, so a policy cannot forget it or
// write it a second way (`server/core/identity.go` has the rules, and they only
// work if everything goes through them). [ErrUninvited] is the answer that says
// no.
type Enrol func(ctx context.Context, c rstr.Client, who Caller) (pdid.Id, error)

// ErrUninvited is what an [Enrol] answers when this person gets no account.
var ErrUninvited = errors.New("arrives: nobody here")

// ErrUnlinked is what [Providers.Known] answers for somebody the policy found
// here whose account this front door may not link: they are who the claim
// says, and writing them this way in is not the front door's.
//
// # Why it is an answer of its own
//
// A first sign-in is linked by the front door's own `IdentityService/Add`,
// and that write is held to what every way in is held to: nobody writes one
// for somebody who holds more than they do (`server/core/escalate.go`). A
// front door holds little, on purpose, so anybody an operator entered **and
// gave a role** -- every administrator invited by address -- is refused it.
//
// That is the rule working. A front door that linked whoever it matched would
// be a way to become anybody whose address a directory will vouch for, and
// the people it is refused are the ones worth becoming. But the refusal came
// back as an error like any other, and an app answered it as its own
// failure: *this login is not working*, at every try, with nothing to say what
// would end it.
//
// So it is told apart, as [ErrUninvited] is: a refusal about this person,
// which an app answers them with, and which an administrator of their tenant
// ends by linking the account. What to link is in the log [Providers.Known]
// writes: a subject the directory mints for this app (Entra's `sub`) is known
// to nobody before the first sign-in. One that is the directory's own
// identifier of the person (Entra's `oid`) is, and an administrator who links
// them ahead of it (`roster identity add`, `roster scim adopt`) is never
// answered this.
var ErrUnlinked = errors.New("arrives: known here, and not this front door's to link")

// ErrAnotherAccount is what [Providers.Known] answers for somebody whose
// address the policy matched to a person who already signs in through this
// provider, by another account.
//
// A proved address names its holder to whoever arrives verified at it
// ([invitation]), and that holder may have an identity at this provider
// already: their account at the directory was made again, or the address is
// somebody else's there now. roster refuses the link -- a second account at
// one provider is a link that found the wrong row
// (`server/core/identity.go`) -- and which of the two it is, is not a front
// door's to guess.
//
// It is a refusal about this arrival, like [ErrUnlinked], and came back the
// same way: as an error an app answered as its own failure. An administrator
// of the tenant ends it, by saying which account is the person's -- the one
// they have taken away and this one linked, or this arrival given a row of its
// own.
var ErrAnotherAccount = errors.New("arrives: the address is somebody's who signs in here by another account at this provider")

// ErrOutsideWindow is a known account before its start or at or after its
// expiry. The link remains authoritative. Returning "unknown" would let an
// enrolling front door replace the same person with a new account.
var ErrOutsideWindow = errors.New("arrives: this account is not available for sign-in")

// ErrErased is what [Providers.Known] answers for somebody who was erased:
// found by the account they had at this provider, or by an address they
// proved.
//
// # Why they are found at all
//
// An erase stamps the person and nothing else. Their alias comes free at once;
// their accounts at providers and their addresses stay theirs, because
// somebody erased can be brought back until they are forgotten (`roster
// restore`), and a restore gives back who they were. So the row a sign-in is
// resolved by is still there, and names somebody who is not.
//
// Nothing here knew that. Arriving by the account they had, they were found
// and handed to `VouchService/Accept`, which refused them as a fault; arriving
// verified at an address they proved, they were matched to it ([invitation])
// and the link to a person who is not there failed. Each came back as an
// error like any other, which an app answered as its own failure, at every
// try -- for as long as nobody forgot them, which is for good where the
// deployment set no `holder.forget_after`.
//
// # What it is instead
//
// A refusal about this arrival, like [ErrUnlinked]: the account was deleted,
// and whoever administers their tenant ends it -- by bringing them back, or
// by letting go of what they hold, so that the next arrival is a stranger's
// and the policy decides. Nobody is made in their place under any policy: the
// account and the address are still theirs to come back to, and a second
// person holding neither would be who they are from then on.
//
// # And who is told
//
// Whoever the provider says holds that account, or holds a mailbox somebody
// here **proved**: the two an arrival is matched by, and what
// [ErrAnotherAccount] and [ErrUnlinked] already answer about. Not an address
// the provider did not check, which is matched to nobody; and not an address
// the erased person never proved, which names nobody and keeps nobody out
// (`server/core/email.go`), so whoever arrives verified at it is a stranger
// and takes it.
var ErrErased = errors.New("arrives: somebody erased, who is their tenant's to bring back or let go")

// Invited refuses everybody roster has not been told about, where *told about*
// means an `Identity` row: this is only reached when there is none, so it is
// the policy that never makes one.
//
// Note what it does **not** do, because it reads as though it should: it does
// not let in somebody an operator entered by name and address. It cannot -- the
// operator does not know the subject a directory will assert, which is an
// opaque identifier issued at that directory and not an address. [Expected] is
// that policy.
func Invited() Enrol {
	return func(context.Context, rstr.Client, Caller) (pdid.Id, error) {
		return pdid.Nil, ErrUninvited
	}
}

// Expected is the operator's invitation: somebody they entered, and nobody
// else. The `Holder` is theirs to make, with an `Email` row carrying the
// address that person will arrive under; the first sign-in finds it and links
// the identity, and every one after that finds the identity.
//
// The address is the identifier an operator always has before the first
// sign-in. A subject the directory mints for this app is not knowable in
// advance, so a policy that matched on nothing else could not admit anybody
// through such a connection.
//
// And the row has to be the operator's word: written by somebody other than
// the person, for somebody with no way in yet -- or proved since. An address a
// person wrote onto their own account is their claim, and admitting by it
// would admit the next person to prove that mailbox **as them**; see
// [invitation].
func Expected() Enrol {
	return func(ctx context.Context, c rstr.Client, who Caller) (pdid.Id, error) {
		id, ok, err := invitation(ctx, c, who)
		if err != nil || !ok {
			if err != nil {
				return pdid.Nil, err
			}

			return pdid.Nil, ErrUninvited
		}

		return id, nil
	}
}

// Enrolling makes an account for anybody the provider vouches for, named by the
// local part of their address -- **after** looking for an invitation, so an
// operator may enter the people they know and let the rest arrive. For a
// deployment where signing in at the operator's own directory *is* the
// invitation, which is a decision about the provider and one to take knowing
// the tenant's key has to hold `HolderService.Add` for it.
//
// The lookup is not an optimisation. Without it, entering somebody in advance
// **breaks** their sign-in: the alias an operator chose is the alias this
// derives, and `Holder.Add` answers AlreadyExists.
//
// # Only an address the provider checked is a name
//
// The alias is read off the address when the provider says the address is
// verified, which is the condition an invitation is found under ([invitation])
// and for the same reason: an address a provider did not check is one the
// person typed. Named by it, the first stranger to type `ceo@` at a directory
// that asks no proof is `ceo` here, in every list an administrator reads and
// every token a product is handed, and whoever that address belongs to is
// `ceo-x7kq` when they arrive. So somebody whose address nobody checked is
// named as somebody with no address is: a name nobody chose ([aliasOf]),
// which is theirs to change. They are enrolled all the same -- who may arrive
// is the policy's, and this is only what they are called.
//
// # And nobody is made whose account roster would not keep
//
// Making somebody and linking their account are two calls: this is the first,
// and [Providers.Known] makes the second. A subject roster keeps none of -- an
// address, where a connection names the wrong claim -- was refused at the
// second, after the first: the person stayed, with the plain alias and no way
// in, and since nothing of theirs was found at the next try, that one made
// another, with a suffix. Three tries left three people (#279). So what the
// link is refused for on its form is asked here, before anybody is made
// ([unkept]). It is the connection's failure, as it was, and the app's to
// answer as its own.
func Enrolling() Enrol {
	return func(ctx context.Context, c rstr.Client, who Caller) (pdid.Id, error) {
		id, ok, err := invitation(ctx, c, who)
		if err != nil {
			return pdid.Nil, err
		}
		if ok {
			return id, nil
		}

		return enrol(ctx, c, who)
	}
}

// enrol makes a person of a stranger, as [Enrolling] does and [Domains] does
// where the tenant's domain says they are its: what is refused before anybody
// is made, the name, and a second try where the name is taken.
func enrol(ctx context.Context, c rstr.Client, who Caller) (pdid.Id, error) {
	if why := unkept(who); why != "" {
		return pdid.Nil, fmt.Errorf("enrol %s/%s: nobody is made, because roster would keep no account for them: the subject %s",
			who.Provider, who.Subject, why)
	}

	named := ""
	if who.Verified {
		named = who.Email
	}
	alias := aliasOf(named)

	v, err := c.Holder().Add(ctx, rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Alias: proto.String(who.TenantAlias)}.Build(),
		Alias:  alias,
		Name:   who.Name,
	}.Build())
	if status.Code(err) == codes.AlreadyExists {
		// Two addresses whose local parts are the same word -- `alice` at
		// two domains, or two people the derivation folded together. Both
		// belong here and one of them cannot have the plain name, so it
		// gets a name nobody chose rather than a refusal: a sign-in that
		// fails because somebody else signed up first is not something the
		// person at the form can do anything about.
		v, err = c.Holder().Add(ctx, rstr.HolderAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Alias: proto.String(who.TenantAlias)}.Build(),
			Alias:  alias + "-" + slug.RandomAliasN(4),
			Name:   who.Name,
		}.Build())
	}
	if err != nil {
		return pdid.Nil, fmt.Errorf("enrol %s: %w", who.Email, err)
	}

	return pdid.From(v.GetId())
}

// unkept is why roster would keep no account for this arrival, whoever it were
// linked to, and empty where it would: what `IdentityService/Add` refuses a
// subject for on its form.
//
// The rule is roster's and is asked of roster's own functions, since a copy of
// it here would be the one that fell behind: [front.Unstable] for what no
// subject is, and [front.GUID] where the connection names its people by `oid`.
// What else that write refuses is about a row -- who the person is, what they
// hold, whether the account is somebody's already -- and cannot be asked
// before there is one.
func unkept(who Caller) string {
	if why := front.Unstable(who.Subject); why != "" {
		return why
	}
	if who.claim == front.ClaimOid && !front.GUID(who.Subject) {
		return "is not a GUID, and this connection names its people by `oid`, which is one"
	}

	return ""
}

// AliasOf is what to call somebody a directory sent, from their address: the
// rule a sign-in that enrols somebody names them by, for a directory that
// provisions them instead (`scim`).
func AliasOf(address string) string { return aliasOf(address) }

// aliasOf is what to call somebody a directory sent, from the address it sent.
//
// # Why the local part is not the answer on its own
//
// It is not an alias, and the common forms are exactly the ones that are not:
// an alias begins with a lowercase letter and holds lowercase letters, digits
// and single hyphens, so `first.last` -- which is what a corporate directory
// hands out -- is refused, and so are `first+tag`, `first_last` and `3rin`.
// This derived the local part unchanged and the first person with a dot in
// their address got a 500 at the end of an otherwise complete sign-in.
//
// So every run of anything else becomes one hyphen, the ends are trimmed, and
// what is left has to start with a letter. `Erin.Hart@contoso.example` is
// `erin-hart`.
//
// # And why it can still answer with a name nobody chose
//
// Because an address may hold nothing an alias can be made of -- `123@`, or a
// local part that is not Latin at all. payday's answer to *a row that needs a
// name before anybody has an opinion about it* is [slug.RandomAlias], which is
// what a server does with an `Add` that named nothing, and it is the right
// answer here for the same reason: a name is changed afterwards and a refused
// sign-in is not.
func aliasOf(address string) string {
	local, _, _ := strings.Cut(address, "@")

	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(local)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			// An alias begins with a letter, so digits before the first one
			// are dropped rather than carried to a name that will be refused.
			if b.Len() == 0 && !(r >= 'a' && r <= 'z') {
				continue
			}
			if dash {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)

		default:
			// A run of anything else is one hyphen, and only once something has
			// been written -- which is what keeps it off both ends.
			dash = b.Len() > 0
		}
	}

	v := b.String()
	if len(v) > slug.AliasMaxLen {
		v = strings.TrimRight(v[:slug.AliasMaxLen], "-")
	}
	if slug.Validate(v) != nil {
		return slug.RandomAlias()
	}

	return v
}

// invitation is the `Holder` a verified address names to somebody arriving at
// it, if it names one.
//
// # Why this is not a new grant
//
// `CLAUDE.md` already says what an `Email` row is: *`Identity.Add` and
// `Email.Add` sound like keeping a directory tidy and each is a way to sign in
// as whoever the row is about.* This is that sentence carried out. Writing the
// row is gated where every grant is (`server/core/escalate.go`, *nobody writes
// a way into an account wider than their own*), an address is unique within a
// tenant so it cannot be claimed twice, and the wall means the row read is one
// this caller could already see.
//
// # The provider must say the address is verified
//
// Without that, a directory that lets somebody type an arbitrary address into
// their own profile is a directory that hands out whichever account carries
// it. `email_verified` is the claim -- or `xms_edov`, which is how Microsoft
// says it (`microsoft.go`) -- and an unverified one is not an answer here: it
// falls through to whatever the policy does with a stranger.
//
// # And the row must be somebody's word that it is them
//
// Which is the half that was missing. This matched whatever row held the
// address, and two of the roads to a row are the holder's own: an address they
// typed onto their account, and one a directory handed over unchecked at their
// sign-in. Each is a claim nobody has checked, and matched by address each
// handed whoever arrived verified at that mailbox to the account that made it.
// Somebody signs in first through a connection that lets its users say any
// address -- any directory's administrator, through Microsoft's sign-in for
// any account -- the address lands on their own row, and the rightful holder's
// first sign-in through GitHub is linked to that account and signed in as it.
// `vouch.byAddress` refuses an unproved row for the same reason.
//
// So a row names somebody arriving in two cases and in no other:
//
//   - **It is proved** (`date_verified`). Somebody showed they read that
//     mailbox, and a verified arrival at it is them.
//   - **It is an invitation.** Somebody other than its holder wrote it
//     (`entered_by`), no directory vouched for it (`vouched_by`), and the
//     holder has no way in yet -- no identity, no credential, no key
//     (`HolderService.SignsIn`, read by [rstr.HolderSignsInResponse.NoWayIn],
//     which is what roster asks of an invitation it mints too). That is an operator entering somebody before
//     they arrive, which is what [Expected] is for, and it lasts until they
//     do: their first sign-in stamps the address, and from then it is proved.
//
// Anything else is a stranger to this lookup, and the policy decides about them
// as about anybody. The address then follows the proof the way it does
// everywhere: [Providers.attest] hands it to `Email.Attest`, which takes an
// address nobody proved from whoever held it.
//
// # And the somebody may have been erased
//
// An address outlives its person until they are forgotten. A proved one is
// still theirs, and what it names is somebody who is not here: the answer is
// [ErrErased], and not a holder to link. One nobody proved is a stranger's to
// this lookup like any other.
func invitation(ctx context.Context, c rstr.Client, who Caller) (pdid.Id, bool, error) {
	if who.Email == "" || !who.Verified {
		return pdid.Nil, false, nil
	}

	v, err := c.Email().Get(ctx, rstr.EmailGetRequest_builder{
		Ref: rstr.EmailRef_builder{
			At: rstr.EmailRefByAt_builder{
				TenantId: who.Tenant.Bytes(),
				// The same normalisation the write is held to, from the same
				// function: a lookup that lowers against a column that does not
				// is an index comparing strings this never compares.
				Address: proto.String(front.Address(who.Email)),
			}.Build(),
		}.Build(),
		Select: rstr.EmailSelect_builder{
			DateVerified: proto.Bool(true),
			EnteredBy:    proto.Bool(true),
			VouchedBy:    rstr.IdentitySelect_builder{}.Build(),
			// With their tenant, which is how somebody erased is told ([gone]).
			Holder: rstr.HolderSelect_builder{
				Tenant:      rstr.TenantSelect_builder{}.Build(),
				DateStarted: proto.Bool(true),
				DateExpired: proto.Bool(true),
			}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		if status.Code(err) != codes.NotFound {
			return pdid.Nil, false, err
		}

		return pdid.Nil, false, nil
	}

	h := v.GetHolder()
	if h == nil || len(h.GetId()) == 0 {
		return pdid.Nil, false, nil
	}
	id, err := pdid.From(h.GetId())
	if err != nil {
		return pdid.Nil, false, err
	}

	if gone(h) {
		// The address outlived its person. One they proved is still theirs,
		// and whoever arrives verified at it is refused as them
		// ([ErrErased]). One nobody proved names nobody, an invitation
		// included -- it was read as one, and asking how somebody who is not
		// there signs in failed the sign-in of whoever holds the mailbox --
		// so they are a stranger, and the address goes to them with the
		// proof ([Providers.attest]).
		if v.GetDateVerified() == nil {
			return pdid.Nil, false, nil
		}

		return pdid.Nil, false, erased(ctx, who, id, "an address they proved")
	}

	if v.GetDateVerified() == nil {
		switch {
		case len(v.GetVouchedBy().GetId()) > 0:
			// A directory's word that it did not check.
			return pdid.Nil, false, nil
		case bytes.Equal(v.GetEnteredBy(), h.GetId()):
			// Their own claim about a mailbox.
			return pdid.Nil, false, nil
		}

		ways, err := c.Holder().SignsIn(ctx, rstr.HolderSignsInRequest_builder{
			Ref: rstr.HolderRef_builder{Id: id.Bytes()}.Build(),
		}.Build())
		if err != nil {
			return pdid.Nil, false, err
		}
		if !ways.NoWayIn() {
			// Somebody who has arrived already: whatever wrote the address, a way
			// into their account is not handed to whoever proves a mailbox now.
			return pdid.Nil, false, nil
		}
	}

	// Only a proved address or a genuine invitation names a person. An
	// unchecked claim cannot prevent whoever owns the mailbox from arriving.
	if !h.InWindow(time.Now()) {
		return pdid.Nil, false, ErrOutsideWindow
	}

	return id, true, nil
}

// Providers is one app's relying-party half.
//
// Every call takes a context the app has already put its own tenant key on --
// the wall is what narrows a `Connection` list to one operator, and this holds
// no key of its own so that it cannot narrow it wrongly.
type Providers struct {
	roster rstr.Client
	secret func(ref string) (string, error)

	// discovery is what a connection's issuer publishes, fetched once for as
	// long as the connection names that issuer ([discovered]).
	discovery sync.Map // tenantId + "\x00" + name -> *discovered

	// arriving is the sign-ins under way here, one at a time for one account
	// ([turns]).
	arriving turns // tenantId + "\x00" + provider + "\x00" + subject

	// own is how a provider is asked anything -- its document, its token
	// endpoint, its keys, its userinfo, its API, a picture on that API's
	// host -- and `dial.go` says what it is held to. anywhere fetches a
	// picture from wherever else a claim pointed, without the token and only
	// on the internet; `fill.go` says why there are two.
	own, anywhere *http.Client

	// PrivateHosts is the hosts off the internet a provider may be at,
	// because the deployment said so: a directory on the premises, a test's
	// on this machine. None is none, and a provider is then asked only at an
	// address on the internet, and only over `https` (`dial.go`).
	PrivateHosts PrivateHosts

	// SlackAPI is where Slack's Web API is, for a tenant whose profiles are
	// filled from Slack (`TenantProfile.slack_secret_ref`). Empty is Slack's
	// own; a test, or a deployment on another Slack, names its own.
	SlackAPI string

	// GitHub is the issuer a connection names to be GitHub's sign-in rather
	// than an OpenID provider's (`github.go`). Empty is github.com's own,
	// `https://github.com`; a test, or a deployment on GitHub Enterprise
	// Server, names its own, whose REST API is then `/api/v3` beside it.
	GitHub string

	// Microsoft is the origin of the Microsoft identity platform a token's
	// `xms_edov` is believed from (`microsoft.go`). Empty is Microsoft's own:
	// its global cloud and its national ones. A test names its own.
	Microsoft string

	// Google is the origin of Google's sign-in, which is asked for
	// `auth_time` by name on every round trip and never to authenticate
	// somebody again (`google.go`). Empty is Google's own,
	// `https://accounts.google.com`. A test names its own.
	Google string
}

// New is the relying party for whatever `Connection` rows the given client can
// see. `secret` turns a `Connection.secret_ref` of the deployment's into the
// client secret it names; roster stores that reference and never reads it. A
// connection that keeps its secret (`roster:kept`) is not `secret`'s: it is
// asked of roster at the exchange ([Providers.Claim]).
func New(c rstr.Client, secret func(ref string) (string, error)) *Providers {
	p := &Providers{roster: c, secret: secret, anywhere: publicClient(public)}

	// Asked of `p` at each connection, so what a deployment names after this
	// -- as it names its GitHub or its Slack -- is what is read.
	p.own = ownClient(p.reaches, p.inTheClear)

	return p
}

// Connections is one tenant's providers, in the order roster lists them.
func (p *Providers) Connections(ctx context.Context, tenant pdid.Id) ([]*rstr.Connection, error) {
	vs, err := p.roster.Connection().List(ctx, rstr.ConnectionListRequest_builder{
		Filters: []*rstr.ConnectionFilter{rstr.ConnectionFilter_builder{
			Tenant: rstr.TenantRef_builder{Id: tenant.Bytes()}.Build(),
		}.Build()},
	}.Build())
	if err != nil {
		return nil, err
	}

	return vs.GetItems(), nil
}

// A Trip is one round trip to a connection, started and not yet finished: the
// authorization request to send the browser with, and what the answer that
// comes back is held to.
//
// The app keeps it beside its own flow, by the state, and hands it back to
// [Providers.Claim] at the callback. Nothing in it but [Trip.URL] is the app's
// to read. The PKCE verifier leaves this process only at the exchange, to the
// provider, and the nonce comes back only inside a token the provider signed:
// they are what prove the answer is this trip's, and the redirect is what the
// exchange has to repeat.
//
// # What it holds the answer to, and why each
//
//   - **The connection.** Every connection has a redirect of its own,
//     `<origin>/callback/<tenant>/<connection>`, and the answer has to come
//     back to the one this trip was sent with. One redirect for every tenant
//     and connection was a mix-up waiting to happen: a tenant's administrator
//     may add a connection to a server of their own, and that server could send
//     the browser on to another tenant's provider, whose code then came back to
//     the one URL every flow shares -- and was exchanged at the first server's
//     token endpoint, on the state of the flow that began there. A redirect per
//     connection is a code that can only arrive at its own connection's door,
//     which is the defence RFC 9700 names; PKCE alone does not give it.
//   - **The PKCE verifier**, S256, on every connection. A code that leaks is
//     worth nothing without it, so a code injected into somebody else's
//     browser -- the other half of the same attack -- is refused at the
//     exchange by the provider itself. GitHub and Microsoft accept it, and a
//     provider that does not ignores it (RFC 7636 § 5).
//   - **The nonce**, on an OpenID connection, held against the ID token's own.
//     GitHub issues no ID token, so there is nothing for one to be in.
//   - **The issuer.** A connection is read again at the callback, and the row
//     may have moved to another issuer since the browser left. The code is the
//     first issuer's, and the exchange would send it -- with the verifier that
//     makes it worth something -- to the second one's token endpoint. So an
//     answer is finished only while the connection still names the issuer the
//     trip went to, and the person starts again otherwise.
type Trip struct {
	// URL is where to send the browser.
	URL string

	tenant     pdid.Id
	alias      string
	connection string
	issuer     string
	redirect   string
	verifier   string
	nonce      string
}

// callbackOf is where a connection's answer comes back: one path per tenant and
// connection under the app's origin, which is what the provider is told and
// what an operator registers there.
func callbackOf(origin, alias, connection string) string {
	return strings.TrimSuffix(origin, "/") + "/callback/" + url.PathEscape(alias) + "/" + url.PathEscape(connection)
}

// Begin starts a round trip to one connection of one tenant. `origin` is where
// the browser reaches this app -- `https://login.example.com` -- and `state`
// is the app's own, which the answer carries back and the app binds to the
// browser.
//
// `again` asks the provider to authenticate them again rather than remember
// them ([asking]) -- for a sign-in that has to be a moment ago, as deleting
// an account does. A provider that honours it answers
// with an `auth_time` of now ([Caller.Authenticated]); one that does not
// answers with the older one, or none, and that is what is believed: nothing
// here takes having asked for a fresh sign-in as having had one. GitHub has
// no such parameter and says no time, so a GitHub sign-in is never one.
// Google takes no such request either, and says when it last asked only
// where its project lets it (`google.go`): a Google sign-in is one when Google
// asked them a moment ago, which it does in a browser it has not signed in.
func (p *Providers) Begin(ctx context.Context, tenant pdid.Id, alias, connection, origin, state string, again bool) (*Trip, error) {
	t := &Trip{tenant: tenant, alias: alias, connection: connection, redirect: callbackOf(origin, alias, connection)}

	cfg, v, err := p.relying(ctx, t)
	if err != nil {
		return nil, err
	}

	t.issuer = v.issuer
	t.verifier = oauth2.GenerateVerifier()
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(t.verifier)}
	if v.gitHub == "" {
		if t.nonce, err = Nonce(); err != nil {
			return nil, err
		}
		opts = append(opts, oidc.Nonce(t.nonce))
		opts = append(opts, asking(v, again)...)
	}
	t.URL = cfg.AuthCodeURL(state, opts...)

	return t, nil
}

// asking is what an OpenID connection's authorization request asks for beyond
// the PKCE challenge and the nonce every one carries: when the person was last
// authenticated, of the provider that says so only when asked by name, and --
// with `again` -- that they be authenticated again rather than remembered.
// Each provider is sent what it documents, and nothing it does not.
//
// `max_age=0` is OpenID Connect's own way to ask again. Microsoft is asked
// with its documented `prompt=login` instead: some Entra tenants answer
// `max_age=0` with an ID token already expired when it reaches the callback.
// Ask for `auth_time` explicitly, since without `max_age` it is optional.
// Its absence remains unknown, never the time this app received the token;
// sensitive operations still require the provider's actual recent time.
// See https://learn.microsoft.com/en-us/entra/identity-platform/v2-protocols-oidc
// and the reproducer at
// https://learn.microsoft.com/en-sg/answers/questions/1377508/oauth-tokens-endpoint-issues-expired-token.
//
// Google is sent neither. Its list of the parameters it takes has no
// `max_age`, its `prompt` has no `login`, and it says it does not support a
// request to authenticate somebody again -- so either is at best ignored
// (RFC 6749 § 3.1) and at worst the reason it refuses the whole request, on
// the very round trip somebody takes before deleting their account. What it
// documents is `auth_time` asked for by name ([authTimeClaims]), and that goes
// on every round trip to it, `again` or not: every sign-in stamps the time its
// provider says ([Caller.Authenticated]), and Google answers an ordinary one
// exactly as it answers one that asked to be a moment ago.
func asking(v *verifier, again bool) []oauth2.AuthCodeOption {
	if v.google {
		return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("claims", authTimeClaims)}
	}
	if !again {
		return nil
	}

	if v.microsoft {
		return []oauth2.AuthCodeOption{
			oauth2.SetAuthURLParam("prompt", "login"),
			oauth2.SetAuthURLParam("claims", authTimeClaims),
		}
	}

	return []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("max_age", "0")}
}

// verifier is a connection's check of what came back, and which claim of a
// token is the person's subject there (`Connection.subject_claim`).
//
// One value rather than a second return, so that what a subject is read by
// cannot come from a different connection than the check did -- and unexported,
// with the token check inside it unexported too. For an authority of more than
// one directory the check go-oidc makes is told to skip the issuer, and what
// stands in for it is [inDirectory]; a caller holding the check alone could run
// the half that skips, so nothing outside this package holds it.
//
// A GitHub connection has no token to check: GitHub issues none, and is asked
// who signed in instead, at the API in `gitHub` (`github.go`). A connection to
// an authority of more than one directory holds each token to the directory
// it names, by the template in `directories` (`microsoft.go`).
type verifier struct {
	id *oidc.IDTokenVerifier

	// issuer is the one the connection named when this was made, which is
	// whose check this is ([Trip]).
	issuer string

	// kept is whether the connection keeps its client secret, which is asked
	// for at the exchange ([Providers.revealed]).
	kept bool

	subject     string
	gitHub      string
	directories string

	// microsoft is whether the issuer is Microsoft's, which is the one place
	// `xms_edov` means anything ([Providers.microsoft]).
	microsoft bool

	// google is whether the issuer is Google's, which is asked for
	// `auth_time` by name and never to authenticate somebody again, and is
	// the one place `hd` means anything ([Providers.google]).
	google bool
}

// relying is this app as the relying party for the connection a trip is to:
// the discovery done, the secret resolved, the redirect fixed.
func (p *Providers) relying(ctx context.Context, t *Trip) (*oauth2.Config, *verifier, error) {
	c, v, err := p.discover(ctx, t.tenant, t.connection)
	if err != nil {
		return nil, nil, err
	}

	// A secret the connection keeps is asked for at the exchange alone
	// ([Providers.revealed]); any other reference is the app's to resolve.
	secret, kept := "", c.GetSecretRef() == rstr.SecretKept
	if ref := c.GetSecretRef(); ref != "" && !kept && p.secret != nil {
		secret, err = p.secret(ref)
		if err != nil {
			return nil, nil, err
		}
	}

	if api := p.gitHub(c.GetIssuer()); api != "" {
		// A claim of an ID token names nobody at a provider that issues none,
		// and reading it as `id` would be a second rule for what the field
		// says.
		if named := c.GetSubjectClaim(); named != "" && named != "sub" {
			return nil, nil, fmt.Errorf("connection %s: GitHub names its people by their account's id, and %q is a claim of an ID token, which GitHub does not issue", t.connection, named)
		}

		return gitHubRelying(c.GetIssuer(), c.GetClientId(), secret, t.redirect, c.GetScopes()), &verifier{issuer: c.GetIssuer(), gitHub: api, kept: kept}, nil
	}

	// The issuer is checked here, against the token's own directory, for an
	// authority whose tokens each name a different one; everywhere else it is
	// checked against the issuer, by the verifier.
	every := directoriesOf(c.GetIssuer(), v)

	return &oauth2.Config{
		ClientID:     c.GetClientId(),
		ClientSecret: secret,
		Endpoint:     v.Endpoint(),
		RedirectURL:  t.redirect,
		Scopes:       append([]string{oidc.ScopeOpenID}, c.GetScopes()...),
	}, &verifier{
		id:          v.Verifier(&oidc.Config{ClientID: c.GetClientId(), SkipIssuerCheck: every != ""}),
		issuer:      c.GetIssuer(),
		kept:        kept,
		subject:     c.GetSubjectClaim(),
		directories: every,
		microsoft:   p.microsoft(c.GetIssuer()),
		google:      p.google(c.GetIssuer()),
	}, nil
}

// discovered is what one issuer publishes, kept for the connection that named
// it.
//
// # Why the issuer is kept beside it
//
// What is fetched once is a fact about an **issuer**: where it signs people
// in, where its token endpoint is, which keys it signs with. It was kept by
// the connection's name alone and never held against the row again, while the
// row is read at every request -- so a connection moved to another issuer, or
// erased and added again under the same name, went on being the first one
// until the process restarted: browsers were sent to the first issuer, its
// keys were believed, and the client's secret, which is read fresh, was posted
// to its token endpoint. A row that names another issuer is another provider
// from the next request on, so the entry is good for the issuer it was
// fetched from and is replaced when the row names another. One entry for a
// connection, as before.
type discovered struct {
	issuer string
	v      *oidc.Provider
}

// discover is one connection of one tenant and what its issuer publishes, the
// second fetched once for that issuer ([discovered]) -- and nil for GitHub's,
// which publishes nothing.
func (p *Providers) discover(ctx context.Context, tenant pdid.Id, name string) (*rstr.Connection, *oidc.Provider, error) {
	c, err := p.roster.Connection().Get(ctx, rstr.ConnectionGetRequest_builder{
		Ref: rstr.ConnectionRef_builder{
			At: rstr.ConnectionRefByAt_builder{
				Tenant: rstr.TenantRef_builder{Id: tenant.Bytes()}.Build(),
				Name:   proto.String(name),
			}.Build(),
		}.Build(),
		Select: rstr.ConnectionSelect_builder{All: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil {
		return nil, nil, err
	}
	if p.gitHub(c.GetIssuer()) != "" {
		return c, nil, nil
	}

	k := tenant.String() + "\x00" + name
	if had, ok := p.discovery.Load(k); ok {
		if had := had.(*discovered); had.issuer == c.GetIssuer() {
			return c, had.v, nil
		}
	}
	v, err := p.discoverAt(ctx, c.GetIssuer())
	if err != nil {
		return nil, nil, fmt.Errorf("discovery at %s: %w", c.GetIssuer(), said(err))
	}
	p.discovery.Store(k, &discovered{issuer: c.GetIssuer(), v: v})

	return c, v, nil
}

// ErrUnfinished is a round trip [Providers.Claim] could not finish for a reason
// of this side's -- the connection or the provider's document could not be
// read, a secret could not be resolved -- rather than an answer it refused. An
// app answers the two differently: one is its own failure, and the other is
// the browser's.
var ErrUnfinished = errors.New("arrives: the round trip could not be finished")

// Claim finishes a round trip [Providers.Begin] started: what the provider
// said, verified -- the exchange and the token check that make the app the
// relying party -- and named for the tenant and connection the trip was to.
//
// `back` is the request the browser came back with, served at
// `GET /callback/{tenant}/{connection}`: the two it names have to be the trip's
// own, which is what makes a redirect per connection a defence rather than a
// spelling ([Trip]). Its context carries whatever the app calls roster with for
// that tenant, as [Providers.Begin]'s did.
//
// The subject is the claim the connection names. A token without it is
// refused rather than read by `sub`: the person would be somebody else under
// the other claim, and a second person is what that makes.
func (p *Providers) Claim(ctx context.Context, t *Trip, back *http.Request) (Caller, error) {
	if t == nil {
		return Caller{}, errors.New("no round trip")
	}
	if back.PathValue("tenant") != t.alias || back.PathValue("connection") != t.connection {
		return Caller{}, fmt.Errorf("the answer came back to the callback of %q at %q, and this round trip was to %q at %q",
			back.PathValue("connection"), back.PathValue("tenant"), t.connection, t.alias)
	}

	cfg, v, err := p.relying(ctx, t)
	if err != nil {
		return Caller{}, fmt.Errorf("%w: %w", ErrUnfinished, err)
	}
	if v.issuer != t.issuer {
		return Caller{}, fmt.Errorf("%w: connection %s was moved to another issuer after this round trip began, and the first one's code is not sent to the second",
			ErrUnfinished, t.connection)
	}
	if v.kept {
		if cfg.ClientSecret, err = p.revealed(ctx, t); err != nil {
			return Caller{}, fmt.Errorf("%w: %w", ErrUnfinished, err)
		}
	}
	who, err := p.exchange(ctx, cfg, v, t, back.URL.Query().Get("code"))
	if err != nil {
		return Caller{}, err
	}
	who.Tenant, who.TenantAlias, who.Provider = t.tenant, t.alias, t.connection
	who.issuer = t.issuer

	return who, nil
}

// revealed is the client secret a connection keeps (`roster:kept`), asked of
// roster at the exchange it is about to be sent in, for the issuer the trip
// went to, in the context the app calls in for the tenant.
//
// Never at [Providers.Begin], which sends no secret anywhere, and kept by
// nothing: asked at each exchange, so a secret replaced is the next
// sign-in's, and one taken away is nobody's from then on.
func (p *Providers) revealed(ctx context.Context, t *Trip) (string, error) {
	v, err := p.roster.Connection().Reveal(ctx, rstr.ConnectionRevealRequest_builder{
		Ref: rstr.ConnectionRef_builder{
			At: rstr.ConnectionRefByAt_builder{
				Tenant: rstr.TenantRef_builder{Id: t.tenant.Bytes()}.Build(),
				Name:   proto.String(t.connection),
			}.Build(),
		}.Build(),
		Issuer: t.issuer,
	}.Build())
	if status.Code(err) == codes.PermissionDenied {
		return "", fmt.Errorf("connection %s keeps its client secret, and this front door may not ask for it: "+
			"its role in the tenant lacks ConnectionService/Reveal -- provision it again, "+
			"or see `roster login methods` for one installed by hand: %w", t.connection, err)
	}
	if err != nil {
		return "", fmt.Errorf("connection %s keeps its client secret, and it could not be had: %w", t.connection, err)
	}

	return string(v.GetSecret()), nil
}

// exchange is the code turned into who signed in: the token, with the trip's
// verifier, and then what it says -- or, for GitHub, what its API says.
func (p *Providers) exchange(ctx context.Context, cfg *oauth2.Config, v *verifier, t *Trip, code string) (Caller, error) {
	if code == "" {
		return Caller{}, errors.New("no code")
	}
	tok, err := cfg.Exchange(p.through(ctx), code, oauth2.VerifierOption(t.verifier))
	if err != nil {
		return Caller{}, said(err)
	}
	if v.gitHub != "" {
		return p.fromGitHub(ctx, v.gitHub, tok)
	}
	raw, ok := tok.Extra("id_token").(string)
	if !ok {
		return Caller{}, errors.New("no id_token")
	}
	id, err := v.id.Verify(ctx, raw)
	if err != nil {
		// The keys are fetched here, by the client the document was fetched
		// with ([Providers.through]), and an answer that is not a set of keys
		// is in the error.
		return Caller{}, said(err)
	}
	if v.directories != "" {
		if err := inDirectory(id, v.directories); err != nil {
			return Caller{}, err
		}
	}
	// The token is this trip's, which is what a nonce is for. A trip with no
	// nonce is one this package did not begin, and gets no token either.
	if t.nonce == "" || id.Nonce != t.nonce {
		return Caller{}, errors.New("the id_token is for another sign-in: its nonce is not this one's")
	}
	var claims struct {
		Email    string `json:"email"`
		Verified bool   `json:"email_verified"`
		Name     string `json:"name"`
		Picture  string `json:"picture"`

		// When the provider last asked them, in seconds since the epoch.
		// Read loosely ([authTime]): a claim nothing here depends on to sign
		// somebody in must not be the reason a sign-in fails.
		AuthTime any `json:"auth_time"`

		// Microsoft's word for `email_verified`, which it does not send.
		DomainVerified any `json:"xms_edov"`

		// Google's word for whose account it is: the organisation's domain,
		// and absent for a personal account. Read loosely, as `auth_time`:
		// a claim of another issuer's that is not a string must not be the
		// reason a sign-in there fails.
		HostedDomain any `json:"hd"`
	}
	if err := id.Claims(&claims); err != nil {
		return Caller{}, err
	}

	who := Caller{
		Subject: id.Subject,
		Email:   claims.Email,
		// `xms_edov` is Microsoft's word, read only in a token Microsoft
		// signed: anywhere else it is a claim like any other somebody may
		// have put there, and an address is verified on the provider's own
		// word and nothing else.
		Verified: claims.Verified || (v.microsoft && domainVerified(claims.DomainVerified)),
		// `hd` is Google's word, read only in a token Google signed, as
		// `xms_edov` is Microsoft's: anywhere else it is nothing, and no
		// account is said to be personal.
		Personal: v.google && !organisation(claims.HostedDomain),
		Name:     claims.Name,
		Picture:  claims.Picture,
		token:    tok,
		claim:    v.subject,
	}
	who.Authenticated = authTime(claims.AuthTime)
	if named := v.subject; named != "" && named != "sub" {
		var all map[string]any
		if err := id.Claims(&all); err != nil {
			return Caller{}, err
		}
		s, _ := all[named].(string)
		if s == "" {
			// Entra leaves `oid` out without the `profile` scope, which is the
			// usual reason, and the one worth saying.
			return Caller{}, fmt.Errorf("the token carries no %q, which this connection names its people by; "+
				"Entra sends `oid` only to a client asking for the `profile` scope", named)
		}
		who.sub, who.Subject = id.Subject, s
	}

	return who, nil
}

// authTime is an `auth_time` claim as a time: seconds since the epoch, which
// OpenID Connect says is a number and some providers write as a string. The
// zero time for anything else, which is a provider that said nothing.
func authTime(v any) time.Time {
	var secs float64
	switch v := v.(type) {
	case float64:
		secs = v
	case string:
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return time.Time{}
		}
		secs = n
	}
	if secs <= 0 {
		return time.Time{}
	}

	return time.Unix(int64(secs), 0)
}

// Known makes sure the claim names somebody here, enrolling them if the
// deployment's policy says so, and links the identity itself so a policy cannot
// forget to or do it a second way. What it answers is the `Holder.id`, which is
// the `sub` of every token minted for them afterwards.
//
// # And it may answer by the subject they had
//
// A connection that names another claim than `sub` (`Connection.subject_claim`)
// finds people who signed in before it did by the `sub` their identity was
// keyed by, and moves that identity to the claim -- once, with the token that
// carries both. When the move is refused -- somebody wider than this front door,
// whom [Core.mayWriteAWayIn] keeps it from writing a way into -- they are
// signed in by the row they had, which is what happened before the connection
// moved, and an operator moves them. `who.Subject` is then that row's subject,
// because it is what `Door.Accept` resolves them by next.
//
// # And a first link it may not write is a refusal, not a failure
//
// The same rule refuses the first link of somebody the policy found who holds
// more than this front door. There is no row they had to sign in by, so they
// are not signed in, and what is answered is [ErrUnlinked]: an app tells them
// an administrator links the account, as it tells a stranger they were not
// invited. So is the link of somebody found by their address who already
// signs in through this provider by another account, which roster refuses as
// a second account at one provider: [ErrAnotherAccount].
//
// # And so is an address whose people sign in elsewhere
//
// Where the tenant says its domains' people sign in through their domain's
// connection only, an address verified at a mail domain of it that routes to
// another connection than this arrival's counts for nothing: it matches no
// invitation and enrols nobody, and somebody nobody has linked is answered
// [ErrRouted] before anything is written. A first link roster refuses for the
// person the policy found, who is one of a domain's people, is [ErrRouted] too.
//
// And a personal account ([Caller.Personal]) verified at a domain that routes
// to this very connection is refused the same way, and before anybody linked
// is looked for: roster cannot tell it from the account the organisation
// keeps, since both arrive through the one connection, so `Accept` would sign
// it in ([Providers.personal]).
//
// # And so is somebody who was erased
//
// Their account here and the address they proved outlive them until they are
// forgotten, so either may be what this arrival is found by. Nobody is signed
// in, linked or made, under any policy, and what is answered is [ErrErased].
//
// # And one account arrives one at a time
//
// A first sign-in looks, finds nobody, and may then make somebody and link
// them. Arrivals of one account take turns at this front door ([turns]), so
// the second finds what the first made. One finished first at another front
// door is found when the link is refused as taken, and whoever it names is
// who this is.
//
// # And it attests on every sign-in, not only the first
//
// Somebody already linked used to be answered before [Providers.attest] was
// reached, so only the sign-in that made the identity ever wrote an address. A
// directory that starts saying an address is verified after people have
// arrived -- an Entra app registration given `xms_edov` one day -- was then
// believed about nobody who had signed in before, and their addresses stayed
// unproved for good. `Email.Attest` is idempotent for exactly this, so the
// returning half calls it too -- where it would write anything, which it reads
// first ([Providers.attestAgain]). The first sign-in calls it with no read.
func (p *Providers) Known(ctx context.Context, enrol Enrol, who *Caller) (pdid.Id, error) {
	// One arrival at a time for one account ([turns]): what follows looks,
	// and then may make somebody and link them, and two arrivals of one new
	// person that both looked first are two people.
	defer p.arriving.take(who.Tenant.String() + "\x00" + who.Provider + "\x00" + who.Subject)()

	// A personal account at the connection of the domain it is verified at,
	// where the tenant says its domains' people sign in through it: not the
	// organisation's account, linked or not ([Providers.personal]).
	if r, err := p.personal(ctx, *who); err != nil {
		return pdid.Nil, err
	} else if r != nil {
		return pdid.Nil, r
	}

	if id, ok, err := p.linked(ctx, who); err != nil || ok {
		return id, err
	}

	if who.sub != "" && who.sub != who.Subject {
		id, ok, err := p.moved(ctx, who)
		if err != nil {
			return pdid.Nil, err
		}
		if ok {
			return id, nil
		}
	}

	// An address whose people sign in through another connection counts for
	// nothing here: it matches no invitation and enrols nobody, and the
	// arrival is refused before anything is written ([ErrRouted]).
	if r, err := p.elsewhere(ctx, *who); err != nil {
		return pdid.Nil, err
	} else if r != nil {
		return pdid.Nil, r
	}

	if enrol == nil {
		enrol = Invited()
	}
	id, err := enrol(ctx, p.roster, *who)
	if err != nil {
		return pdid.Nil, err
	}
	link, err := p.roster.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
		Holder:   rstr.HolderRef_builder{Id: id.Bytes()}.Build(),
		Provider: who.Provider,
		Subject:  who.Subject,
	}.Build())
	if r, ok := RoutedBy(err); ok {
		// The person the policy found is one of a domain's people, whose
		// tenant says they sign in through their domain's connection, and
		// this is another: roster writes them no account here. The same
		// refusal as an address of theirs arriving here ([ErrRouted]), and
		// not [ErrUnlinked] -- no administrator links it.
		slog.InfoContext(ctx, "arrives: not linked, because whoever this is signs in through their domain's connection",
			"tenant", who.TenantAlias, "holder", id.String(), "provider", who.Provider, "subject", who.Subject, "err", err)

		return pdid.Nil, r
	}
	if status.Code(err) == codes.PermissionDenied {
		// roster's answer about this write and this person, and not a fault
		// of anybody's ([ErrUnlinked]). Said here once, for both front doors,
		// with the one thing whoever links them cannot know otherwise: the
		// subject the provider just said.
		slog.WarnContext(ctx, "arrives: known here and not linked, because this front door may not write their way in; "+
			"an administrator of the tenant links them (`roster identity add`)",
			"tenant", who.TenantAlias, "holder", id.String(), "provider", who.Provider, "subject", who.Subject, "err", err)

		return pdid.Nil, ErrUnlinked
	}
	if status.Code(err) == codes.AlreadyExists {
		// Taken since this arrival looked, which is another arrival of the
		// same account, finished first at another front door: the account is
		// there now, and whoever it names is who this is. It was an error like
		// any other, about an account that had just been made for the very
		// person arriving.
		//
		// Whoever the policy made for this arrival is then left, with no way
		// in. That is said, with who: a front door erases nobody -- erasing a
		// person is not held to what they hold, so a role that could take
		// this one back could erase anybody in the tenant -- and an
		// administrator does (`roster holder erase`).
		if has, ok, again := p.linked(ctx, who); again == nil && ok {
			if has != id {
				slog.WarnContext(ctx, "arrives: one new person arrived at two front doors at once, and the other linked their account first; "+
					"whoever was made for them here is left with no way in, for an administrator of the tenant to erase (`roster holder erase`)",
					"tenant", who.TenantAlias, "left", id.String(), "holder", has.String(), "provider", who.Provider, "subject", who.Subject)
			}

			return has, nil
		}

		// Or the person the policy found already signs in through this
		// provider, by another account ([ErrAnotherAccount]): a row that
		// exists already too, and about this arrival and nobody's fault.
		if has, ok := p.accountAt(ctx, id, who.Provider); ok {
			slog.WarnContext(ctx, "arrives: matched by an address of somebody who already signs in through this provider by another account, and not linked; "+
				"an administrator of the tenant says which account is theirs",
				"tenant", who.TenantAlias, "holder", id.String(), "provider", who.Provider, "subject", who.Subject, "has", has, "err", err)

			return pdid.Nil, ErrAnotherAccount
		}
	}
	if err != nil {
		return pdid.Nil, fmt.Errorf("link %s/%s: %w", who.Provider, who.Subject, err)
	}

	p.attest(ctx, id, link, *who)

	return id, nil
}

// linked is who the claim already names here, if it names anybody: the
// ordinary lookup, which every sign-in after the first is.
//
// Somebody erased is still named by the account they had, and is refused
// ([ErrErased]). Anybody else is attested, at every sign-in ([Providers.Known]),
// where that would write anything ([Providers.attestAgain]).
func (p *Providers) linked(ctx context.Context, who *Caller) (pdid.Id, bool, error) {
	v, err := p.identity(ctx, who, who.Subject)
	switch status.Code(err) {
	case codes.OK:
	case codes.NotFound:
		return pdid.Nil, false, nil
	default:
		return pdid.Nil, false, err
	}

	id, err := pdid.From(v.GetHolder().GetId())
	if err != nil {
		return pdid.Nil, false, err
	}
	if gone(v.GetHolder()) {
		return pdid.Nil, false, erased(ctx, *who, id, "the account they had")
	}
	if !v.GetHolder().InWindow(time.Now()) {
		return pdid.Nil, false, ErrOutsideWindow
	}
	p.attestAgain(ctx, id, v, *who)

	return id, true, nil
}

// turns is one arrival at a time under a name, at this front door: a lock by
// key, kept for as long as somebody holds it or waits for it.
//
// # What it is for
//
// A first sign-in is a lookup that finds nobody, and then -- where the policy
// enrols -- two writes: the person, and their account. Nothing makes the three
// one. Four arrivals of one new person at once each found nobody and each
// made somebody; one link landed and three were refused as taken, so three
// tabs were answered *cannot sign in* and three people were left with a name
// nobody chose and no way in (#279).
//
// Roster has no one write for a person and their account that a front door
// may call, and a verb is not added for it; and a front door does not take
// back what it made ([Providers.Known] says why). So the arrivals of one
// account take turns here, and the second finds what the first made.
//
// # What it is not
//
// More than this process. Two front doors -- the Login App and the account
// app, or two replicas of one -- are two of these, and a person arriving at
// both in one moment is still looked for twice before either writes. Each is
// then answered as the one person the account was linked to
// ([Providers.Known]), and whoever the other made is left, and said in the
// log. A round trip is finished by the process that began it, so one of each
// is how a deployment runs them (`docs/operating.md`).
type turns struct {
	mu   sync.Mutex
	held map[string]*turn
}

type turn struct {
	sync.Mutex

	// wanted is how many arrivals hold this turn or wait for it: at none, it
	// is forgotten, so that what is kept is the sign-ins under way and not
	// everybody who ever arrived.
	wanted int
}

// take waits for the turn under `key`, and answers what gives it back.
func (t *turns) take(key string) func() {
	t.mu.Lock()
	if t.held == nil {
		t.held = map[string]*turn{}
	}
	v := t.held[key]
	if v == nil {
		v = &turn{}
		t.held[key] = v
	}
	v.wanted++
	t.mu.Unlock()

	v.Lock()

	return func() {
		v.Unlock()

		t.mu.Lock()
		defer t.mu.Unlock()
		if v.wanted--; v.wanted == 0 {
			delete(t.held, key)
		}
	}
}

// accountAt is the subject somebody already signs in by at a provider, and
// whether they have one. Asked only after a link was refused, to say why; a
// front door that may not ask is one that cannot say, and answers as it did.
func (p *Providers) accountAt(ctx context.Context, holder pdid.Id, provider string) (string, bool) {
	ways, err := p.roster.Holder().SignsIn(ctx, rstr.HolderSignsInRequest_builder{
		Ref: rstr.HolderRef_builder{Id: holder.Bytes()}.Build(),
	}.Build())
	if err != nil {
		return "", false
	}
	for _, v := range ways.GetIdentities() {
		if v.GetProvider() == provider {
			return v.GetSubject(), true
		}
	}

	return "", false
}

// identity is the row a subject at this provider names in this tenant.
func (p *Providers) identity(ctx context.Context, who *Caller, subject string) (*rstr.Identity, error) {
	return p.roster.Identity().Get(ctx, rstr.IdentityGetRequest_builder{
		Ref: rstr.IdentityRef_builder{
			Subject: rstr.IdentityRefBySubject_builder{
				TenantId: who.Tenant.Bytes(),
				Provider: proto.String(who.Provider),
				Subject:  proto.String(subject),
			}.Build(),
		}.Build(),
		Select: rstr.IdentitySelect_builder{
			// With their tenant, which is how somebody erased is told ([gone]).
			Holder: rstr.HolderSelect_builder{
				Tenant:      rstr.TenantSelect_builder{}.Build(),
				DateStarted: proto.Bool(true),
				DateExpired: proto.Bool(true),
			}.Build(),
		}.Build(),
	}.Build())
}

// gone is whether a holder read through a row of theirs -- an identity, an
// address -- has been erased.
//
// An erase stamps the holder and leaves those rows, and an edge is loaded
// through the rows still there: somebody erased comes back as a bare
// reference, the identifier and nothing of them. Every holder has a tenant,
// so one read with its tenant selected that comes back with none was not
// found -- which is how roster reads it of a key's holder and a link's
// (`server/keys`, `server/vouch`). A read that did not select the tenant says
// nothing, and every read this is asked of does.
func gone(h *rstr.Holder) bool { return len(h.GetTenant().GetId()) == 0 }

// erased is [ErrErased], said once in the log for both front doors, as a
// warning: who arrived, as whom, and what ends it. The holder is named by
// identifier because that is all that still names them -- their alias came
// free when they were erased, and may be somebody else's by now.
//
// And by nothing else of theirs. It said their subject at the provider, which
// is declared personal (`Identity.subject`), in a log nothing of roster's
// reaches: once they are forgotten, the line was the one place left that
// tied the identifier their row keeps to who they were at a provider (#280).
// Whoever reads this needs the holder, to bring them back or to list what
// they hold and let it go, and both are done by the identifier.
func erased(ctx context.Context, who Caller, holder pdid.Id, by string) error {
	slog.WarnContext(ctx, "arrives: somebody erased arrived, and was told their account was deleted; "+
		"an operator brings them back (`roster restore`), "+
		"or an administrator of the tenant lets go of what they hold (`roster identity erase`, `roster email erase`)",
		"tenant", who.TenantAlias, "holder", holder.String(), "provider", who.Provider, "by", by)

	return ErrErased
}

// moved finds somebody by the `sub` their identity was keyed by before the
// connection named another claim, and moves it to that claim.
//
// Answers false when there is no such row: they are new under either claim,
// and enrolment decides. A refused move is said and not refused -- they signed
// in by a row the token's own `sub` names, exactly as they did before the
// connection moved -- and `who.Subject` goes back to that row's subject. A row
// whose person was erased is neither: [ErrErased].
func (p *Providers) moved(ctx context.Context, who *Caller) (pdid.Id, bool, error) {
	v, err := p.identity(ctx, who, who.sub)
	switch status.Code(err) {
	case codes.OK:
	case codes.NotFound:
		return pdid.Nil, false, nil
	default:
		return pdid.Nil, false, err
	}

	id, err := pdid.From(v.GetHolder().GetId())
	if err != nil {
		return pdid.Nil, false, err
	}
	if gone(v.GetHolder()) {
		// Not moved, and not signed in by the row they had: nobody is there
		// to be either.
		return pdid.Nil, false, erased(ctx, *who, id, "the account they had, by the `sub` it was keyed by")
	}

	if !v.GetHolder().InWindow(time.Now()) {
		return pdid.Nil, false, ErrOutsideWindow
	}
	if _, err := p.roster.Identity().Resubject(ctx, rstr.IdentityResubjectRequest_builder{
		Ref:     rstr.IdentityRef_builder{Id: v.GetId()}.Build(),
		Subject: who.Subject,
	}.Build()); err != nil {
		slog.WarnContext(ctx, "arrives: signed in by the subject they had; an operator moves them",
			"provider", who.Provider, "holder", id.String(), "err", err)
		who.Subject = who.sub

		return id, true, nil
	}

	return id, true, nil
}

// attestAgain is [Providers.attest] at a sign-in after the first, which reads
// the address first and does not call when the call would write nothing.
//
// # Why it reads
//
// `EmailService/Attest` is held to the rule that a front door writes no way
// into the account of somebody who holds more than it does
// (`server/core/escalate.go`, `mayWriteAWayIn`). So an address written down at
// somebody's first sign-in, before they held anything, was refused at every
// sign-in after they were made an administrator: a `PermissionDenied` at roster
// each time, for a write that would have written nothing. The rule is right and
// is not what changed. Answered before it, `Attest` would tell a caller that
// may call it, and may not read addresses, whose address it is.
//
// # What counts as nothing
//
// Which is the server's to say, read whole (`server/core/email.go`,
// `coreEmail.Attest`), and held to it by a test that runs each case against
// both (`account`, `TestTheFrontDoorSkipsAnAttestationOnlyWhereRosterWouldWriteNothing`):
// the address is a row of this person's, and the directory does not newly say
// it checked an address nobody proved -- it does not say so, or the row is
// stamped already. Whose word the row was written on is not asked: `Attest`
// leaves a row of the same person as it is, whichever account vouched for it.
//
// Anything else calls, as it did: no row, somebody else's row, a proof the row
// does not have, or a read that failed. Reading decides nothing; it only saves
// the call that would do nothing.
//
// # Why a `Get`, and only here
//
// By `(tenant, address)`, the key `Attest` reads by, and a read both front
// doors already hold; neither holds a list of the tenant's addresses, and the
// Login App is given none (`cli.LoginMethods`). A `Get` that finds nothing is
// a `NotFound` in roster's log, which is why the first sign-in does not read
// ([Providers.Known]): its address is new more often than not, and the
// `Attest` that follows says the rest. Here a `NotFound` is a directory saying
// an address roster has not seen for this person, once, and then the row is
// there.
//
// What it costs is one read at every sign-in after the first, in place of a
// call that wrote nothing -- which was a read and a comparison at roster
// already.
//
// # The refusal that remains
//
// Somebody who holds more than the front door, whose address at the directory
// is one roster does not have for them, is refused at every sign-in -- the
// read's `NotFound` and the attestation's `PermissionDenied` -- until an
// administrator adds the address. That is the rule working: their address
// changed at the directory, and a person writes it onto them.
func (p *Providers) attestAgain(ctx context.Context, who pdid.Id, link *rstr.Identity, from Caller) {
	if from.Email == "" {
		return
	}

	held, err := p.roster.Email().Get(ctx, rstr.EmailGetRequest_builder{
		Ref: rstr.EmailRef_builder{At: rstr.EmailRefByAt_builder{
			TenantId: from.Tenant.Bytes(),
			Address:  proto.String(front.Address(from.Email)),
		}.Build()}.Build(),
		Select: rstr.EmailSelect_builder{
			DateVerified: proto.Bool(true),
			Holder:       rstr.HolderSelect_builder{}.Build(),
		}.Build(),
	}.Build())
	if err == nil && attestsNothing(held, who, from.Verified) {
		return
	}

	// Nor an address whose people sign in through another connection: it is
	// not this one's to prove (`EmailService/Attest` refuses it), and the
	// sign-in is `Accept`'s to decide ([ErrRouted]). Asked only where the
	// call would write.
	if r, err := p.elsewhere(ctx, from); err != nil || r != nil {
		return
	}

	p.attest(ctx, who, link, from)
}

// attestsNothing is whether `Attest` would leave `held` as it is, for `who`
// and a directory that said `verified` or not ([Providers.attestAgain]).
func attestsNothing(held *rstr.Email, who pdid.Id, verified bool) bool {
	if !bytes.Equal(held.GetHolder().GetId(), who.Bytes()) {
		return false
	}

	return !verified || held.GetDateVerified() != nil
}

// attest writes down the address the directory just handed over, on the word of
// the identity that carried it.
//
// # Why this is not optional and was missing
//
// The address arrives inside a token the directory signed, names the person
// (`Enrolling` derives an alias from it), and was then **thrown away**. Nothing
// else can put it back: the account page's own route mints a link and mails it,
// and a deployment with no mail has no route at all. So a person who arrived
// through a directory had an account roster could not say the address of, and
// every token minted for them afterwards was missing the claim a product asked
// for.
//
// The schema had been waiting for this. `Email.vouched_by` is *which identity
// vouched for it, if one did*, and it says an address in a provider's claims is
// *only as good as that provider's own check* -- and nothing had ever written
// it.
//
// # Why a failure here is not a failure
//
// Signing somebody in worked. The identity is linked, the `sub` is theirs, and
// what is missing is a convenience -- so refusing the sign-in over it would
// trade the thing that matters for the thing that does not. A tenant whose key
// does not allow `Email.Attest` is the ordinary case of that, and it is a
// deployment choosing not to store addresses rather than a fault.
func (p *Providers) attest(ctx context.Context, who pdid.Id, link *rstr.Identity, from Caller) {
	if from.Email == "" {
		return
	}

	_, _ = p.roster.Email().Attest(ctx, rstr.EmailAttestRequest_builder{
		Holder:  rstr.HolderRef_builder{Id: who.Bytes()}.Build(),
		Address: front.Address(from.Email),

		// Whose word it was, which is the whole of what makes this different
		// from an address somebody typed.
		VouchedBy: rstr.IdentityRef_builder{Id: link.GetId()}.Build(),

		// What the **provider** said, and not what this app thinks. A directory
		// that does not send `email_verified` gets a row with the address and
		// the evidence and no stamp, which is exactly right: the address is
		// kept, and nothing claims a check that did not happen.
		Verified: from.Verified,
	}.Build())
}

// Nonce is a state parameter: 24 bytes, and nothing else.
func Nonce() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}

// States is every round trip to a provider started and not yet finished.
//
// Held here rather than in the state parameter, because the callback arrives
// under the app's own name and not the tenant's, so the tenant has to be
// remembered and the state has to be a nonce and nothing else. A cookie binds
// the browser to it: a callback carrying a state this browser did not start is
// refused, whoever else's it was -- and that cookie is the app's, because this
// package writes no headers.
type States[T any] struct {
	mu sync.Mutex
	by map[string]held[T]
}

type held[T any] struct {
	v       T
	expires time.Time
}

// Held is an empty store.
func Held[T any]() *States[T] { return &States[T]{by: map[string]held[T]{}} }

// StatesHeld is how many round trips a front door holds unfinished at once.
//
// A round trip is begun by a `GET` that asks for no session, so it is
// anybody's to begin, and what it began was held for its ten minutes without
// number -- each insert sweeping everything held, under the lock a callback
// takes too (#277). A sign-in is seconds between its two ends, so this is
// thousands of people signing in at one moment; past it the next is told to
// come back.
const StatesHeld = 4096

// Put remembers one flow, and sweeps whatever has run out while it is here.
// It answers whether it did: not past [StatesHeld].
func (s *States[T]) Put(state string, v T, ttl time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for k, w := range s.by {
		if now.After(w.expires) {
			delete(s.by, k)
		}
	}
	if len(s.by) >= StatesHeld {
		return false
	}
	s.by[state] = held[T]{v: v, expires: now.Add(ttl)}

	return true
}

// Take answers one flow once. A state that names none, or one that has run out,
// is the same answer.
func (s *States[T]) Take(state string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	w, ok := s.by[state]
	delete(s.by, state)
	if !ok || time.Now().After(w.expires) {
		var zero T

		return zero, false
	}

	return w.v, true
}
