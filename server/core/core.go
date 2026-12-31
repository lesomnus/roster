// Package core is what roster means that no schema can state.
//
// The schema says an identity is a `(provider, subject)` pair unique across the
// deployment. It cannot say that a subject which looks like an email address is
// almost certainly the wrong value, or that one person having two accounts at
// one provider is a link that went wrong rather than a fact. Those are
// judgements, and this is where they live.
package core

import (
	"context"
	"time"

	"github.com/protobuf-orm/ent/dialect"
	"github.com/protobuf-orm/protoc-gen-orm-ent/runtime/enttx"

	"github.com/lesomnus/payday/asset"
	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/grants"
	"github.com/lesomnus/roster/server/prove"
	"github.com/lesomnus/roster/server/vouch"
)

// Core is the layer that answers what this app decided.
type Core struct {
	app.Overlay

	// rules is what a caller holds, which `cmd` reads for `gate.Policy` and
	// hands over rather than this package asking a second time. See [Rules].
	rules Rules

	// lock is a write on somebody's own row that nothing asked for. See
	// [Core.only]: it is what makes two callers removing a person's last two
	// ways in contend for something, and there is nothing in the generated API
	// that does it -- a `Patch` carrying only a version test compiles to an
	// existence check and no write at all, which is D34's finding arriving in a
	// second place.
	//
	// Supplied rather than done here, for `Rules`' reason: it is a write
	// against ent, and this package deliberately holds no client. `cmd` has
	// one and already reads it directly, with the same argument.
	lock Lock

	// drv is what this stack was built on, for the one judgement here that a
	// read cannot make on its own.
	//
	// Nearly every rule in this package is *look, then refuse* -- and a look is
	// enough when what it looks at is the request. [coreIdentity.Erase] is the
	// exception: what it looks at is a **count** of other rows, and a count
	// taken outside a transaction is a fact about a moment that has passed. See
	// [Core.only].
	//
	// Nil is a stack assembled without one, which is every test that builds a
	// layer by hand. The rule reads that as *the caller has arranged the
	// transaction* and does its work in whatever it was handed, which is also
	// what it does inside a transaction somebody else opened.
	drv dialect.Driver

	// tx is the transaction this stack runs on when somebody else opened it: an
	// RPC that puts several writes into one ([Core.WithDriver]), or a rule of
	// this layer's own that began one ([over]).
	// It has no driver then, and a rule that writes more than once makes its
	// writes in this one rather than refusing for want of one -- which is how
	// such a rule tells it apart from a stack built without a driver at all
	// ([Core.atomically]) -- and the write `only` contends on is made on it
	// ([Core.only]).
	tx dialect.Driver

	// breached answers whether a secret is one somebody has already lost, when
	// the deployment has a corpus. It is the same question `server/vouch` asks,
	// handed to this layer because `Credential.Set` now writes here -- nil is a
	// deployment with no corpus, which refuses no secret.
	breached Breached

	// keyring is what wraps a TOTP seed, handed to this layer because
	// `Credential.Enrol` makes one here now. The zero value holds no key, which
	// is a deployment that cannot store a second factor -- `Enrol` refuses a
	// `totp` there rather than writing a seed nothing can read back. It is the
	// same keyring `server/vouch` verifies a code with, so a factor enrolled
	// here is one that plane can check.
	keyring vouch.Keyring

	// prefix is which plane a minted key belongs to -- `rk_` on the control
	// plane, `rt_` on the data plane -- handed to this layer because
	// `ApiKey.Mint` makes the secret here now. It is a fact about the server
	// that answered and never a field, so a caller cannot ask one port for the
	// other's kind. The zero value is `keys.PrefixTenant`'s empty sibling, which
	// `Mint` refuses rather than mint an unprefixed key.
	prefix string

	// operators is whether every caller of this stack is one of the
	// deployment's operators -- the admin port's, and nothing else's. What it
	// decides is [Core.deployment]: the writes only the deployment may make,
	// which name its secrets. Not `mayWriteDeclared`, which holds a declared
	// row against an operator at the admin console as well -- the file owns
	// the row, whoever is at a screen.
	operators  bool
	endSession func(context.Context, pdid.Id, pdid.Id) error

	// grantManager is optional and serves only the data plane's holders.
	grantManager grants.GrantManager

	// lockout is the deployment's numbers for `Credential.Set`'s own-row
	// re-authentication, which counts a wrong current password the way a
	// wrong sign-in counts -- on the same columns, so the same numbers.
	lockout vouch.Lockout

	// password is what a new password has to be, beyond not being leaked.
	password Password

	// badges is what a station's badge and PIN are held to (`vouch.badge`),
	// which `BadgeService` reads and nothing about a password does.
	badges Badge

	// restoreWithin is `tenant.restore_within`: how long after a tenant closed
	// [coreTenant.Restore] may still undo it. Zero is no window, which makes
	// destroying an operator's act and leaves a close undoable until then.
	restoreWithin time.Duration

	// delegationLife is `delegation.life`: how long a delegation somebody
	// hands an app may live. Zero is [DelegationLife].
	delegationLife time.Duration

	// proving is how a tenant's claim on a hostname is checked, and nil is a
	// deployment that cannot check one.
	//
	// Nil is a real thing to be and it is not a switch: a deployment with no
	// route to DNS -- an air gap -- has a roster operator writing `Host` rows
	// with a shell, which is the other road to one and needs none of this. So
	// nil refuses a **tenant's** claim, naming the setting, and leaves the
	// operator's path exactly as it was.
	proving prove.Resolver

	// assets is this plane's store, which a person's picture is kept in:
	// `Portray` and `Fill` put the files there and `Portrait` reads them out
	// (`portrait.go`). Nil is a stack built for a test that keeps no files,
	// where a picture is refused.
	assets *asset.Store

	// erase takes the files of a picture replaced or taken away out of
	// [Core.assets], passing over what a row still refers to: `pd.AssetErase`
	// on this plane's rows. Nil with no store.
	erase Erase
}

// Erase takes the files `digests` of `tenant` out of a plane's store and
// answers which it took, leaving a digest a row of the tenant still refers
// to: `pd.AssetErase` on that plane's rows and store, handed in because this
// layer holds no ent client.
type Erase func(ctx context.Context, tenant pdid.Id, digests []string) (erased []string, err error)

// Password is the deployment's rules for a password somebody chooses, applied
// where every password arrives: `Credential.Set`, whoever calls it.
//
// # What is here and what is not
//
// A minimum length, because a short password is guessable offline whatever
// else it is, and the leaked-corpus check beside it (`WithBreached`) is what
// catches the long ones that are known. No composition rule -- an uppercase, a
// digit, a symbol -- because the guidance that once asked for those (NIST
// 800-63B) now asks not to: they make passwords harder to remember and not
// harder to guess. A ceiling, because hashing is deliberately slow and a
// megabyte of password is a request that costs a second.
//
// And, off unless asked for, a memory of what a password was: NoReuse is how
// many former verifiers are kept and refused. Not recommended by the same
// guidance, and asked for by enough regulation to be a setting rather than
// an absence.
type Password struct {
	// MinLength is the fewest bytes accepted; zero is [DefaultMinLength].
	MinLength int

	// NoReuse is how many of a person's former passwords are refused, most
	// recent first; zero keeps none and refuses none.
	NoReuse int
}

// DefaultMinLength is eight, which is where the guidance draws the line for a
// password a person chooses.
const DefaultMinLength = 8

// MaxSecretLength is the ceiling on what is hashed at all.
const MaxSecretLength = 1024

// Or is this with the default filled in where it says nothing.
func (p Password) Or() Password {
	if p.MinLength <= 0 {
		p.MinLength = DefaultMinLength
	}
	if p.NoReuse < 0 {
		p.NoReuse = 0
	}

	return p
}

// Breached is whether a secret is in a corpus of leaked ones. Nil refuses none.
type Breached func(ctx context.Context, secret []byte) (bool, error)

// WithBreached gives the layer the corpus check, so a credential write can
// refuse a leaked secret without a service reaching back for the rule.
func WithBreached(v Breached) Option { return func(s *Core) { s.breached = v } }

// WithKeyring gives the layer the key a TOTP seed is wrapped with, so
// `Credential.Enrol` can make a second factor without a service holding the
// crypto. Left out, the layer holds no key and refuses a `totp` enrolment.
func WithKeyring(v vouch.Keyring) Option { return func(s *Core) { s.keyring = v } }

// WithPrefix gives the layer the plane a minted key belongs to (`rk_`/`rt_`),
// so `ApiKey.Mint` can make the secret without a service choosing which port's
// kind it is. One per stack; see `server/keys`.
func WithPrefix(v string) Option { return func(s *Core) { s.prefix = v } }

// WithLockout gives the layer the deployment's lockout numbers, for the
// re-authentication a person's own `Credential.Set` asks for.
func WithLockout(v vouch.Lockout) Option { return func(s *Core) { s.lockout = v } }

// Operated says every caller of this stack is one of the deployment's
// operators, which the admin port's is and no other: see [Core.deployment].
func Operated() Option { return func(s *Core) { s.operators = true } }

// WithPassword gives the layer what a new password has to be.
func WithPassword(v Password) Option { return func(s *Core) { s.password = v } }

// WithRestoreWithin gives the layer `tenant.restore_within`, for
// `Tenant.Restore` to refuse a close whose grace has run out.
func WithRestoreWithin(v time.Duration) Option { return func(s *Core) { s.restoreWithin = v } }

// WithDelegationLife gives the layer `delegation.life`, for
// `Delegation.Issue` to bound what it mints by.
func WithDelegationLife(v time.Duration) Option { return func(s *Core) { s.delegationLife = v } }

// DelegationLife is how long a delegation somebody hands an app may live
// where `delegation.life` says nothing: a day. Long enough that an app's page
// asks once in a working day and not at every write; short enough that a
// delegation nobody ended is gone by the next.
const DelegationLife = 24 * time.Hour

// WithProving gives the layer what answers whether a hostname's challenge is
// published; nil is a deployment that cannot ask. See [Core.proving].
func WithProving(v prove.Resolver) Option { return func(s *Core) { s.proving = v } }

// WithAssets gives the layer the store of the plane it is built on, where a
// person's picture is kept. See [Core.assets].
func WithAssets(v *asset.Store) Option { return func(s *Core) { s.assets = v } }

// WithErase gives the layer how its plane's store lets a file go, for a write
// that replaces or takes away somebody's picture. See [Core.erase].
func WithErase(v Erase) Option { return func(s *Core) { s.erase = v } }

// Rules is what this layer has to know about a caller and cannot work out.
//
// All four answers come from the same rows `gate.Policy` reads -- bindings, group
// memberships, team memberships -- and `cmd` reads them against ent, because
// working out what somebody may do cannot itself require permission. Asking
// again here would be a second implementation of one question, and two
// implementations of one question drift.
//
// A zero value refuses everything a frame carries, which is the safe direction
// for a stack somebody assembled without it.
type Rules struct {
	// Holds answers whether somebody may call a method, for a team. See [Holds].
	Holds Holds

	// Granted is every method somebody holds **through a binding**, which is
	// what they may pass on. See [Granted].
	Granted Granted

	// Joining is what a group holds, which is what putting somebody into it
	// hands them. See [Joining].
	Joining Joining

	// Holding is everything somebody holds by any path, which is what
	// [Core.mayReach] compares. See [Holding].
	Holding Holding

	// Giving is what one row hands whoever it names -- a binding, a place on
	// a team, a manager's place in a group -- which is what erasing it takes
	// away. Nil is a stack that cannot say, and such an erase is refused
	// rather than made. See [Giving].
	Giving Giving

	// Appointing is what a place on a team hands its holder by carrying an
	// appointment -- [TeamManaging] at the team's site -- which is what
	// standing them down, or erasing the place, takes away. Nil is a stack
	// that cannot say, and either is refused rather than made. See
	// [Appointing].
	Appointing Appointing

	// Releasing lets go of the `Host` row holding a name, whoever's it is. Nil
	// is a stack that cannot, and taking a name is refused rather than
	// attempted. See [Releasing].
	Releasing Releasing

	// SigningOut says on the keys a sign-out everywhere ends when it did. Nil
	// is a stack that cannot, and they are ended all the same, by the epoch
	// alone. See [SigningOut].
	SigningOut SigningOut

	// Fronting writes, in a tenant just given a name, what the front doors
	// this deployment runs need there. Nil is a stack whose deployment runs
	// none, or that cannot say, and a name is then written alone. See
	// [Fronting].
	Fronting Fronting

	// Templates is the tenants this deployment declares, by name
	// (`tenant.templates`), which `TenantService/Provision` makes. None is a
	// deployment that declares none, whose `Provision` makes nothing. See
	// [Template].
	Templates map[string]Template

	// Provisioning writes, as the deployment, every row of a provision after
	// the tenant's own. Nil is a stack that cannot, and `Provision` is refused
	// before anything is written. See [Provisioning].
	Provisioning Provisioning

	// Installing installs an app this deployment declares in a tenant, on
	// the transaction the tenant is written in, which a template naming apps
	// asks. Nil is a stack that cannot, and such a template is refused. See
	// [Installing].
	Installing Installing

	// Held is the same union as [Rules.Holding] at one app, in the shape a
	// page reads: the method patterns, the sites, and whether a binding
	// reaches the whole tenant. It is what `Holder.Reaches` answers with and,
	// at roster, what `MeService.Get` answers about the caller -- one
	// function, so the two cannot disagree. Nil is a stack that cannot say,
	// and `Reaches` says so.
	Held Held

	// Everywhere is [Held] without a site or a team: what `Holder.Reaches`
	// answers as `everywhere`, and at roster what a rule here asks of somebody
	// across the tenant.
	Everywhere Everywhere

	// Administered is whether a tenant still has somebody administering it,
	// which a narrowing that could leave it without anybody asks before and
	// after it writes. Nil is a stack that cannot say, and such a narrowing is
	// refused rather than made. See [Administered].
	Administered Administered

	// Recovery checks the sign-in paths of the tenant's administrators
	// inside the directory decision's transaction.
	Recovery Recovery

	// Sited is what is still a site's, which erasing one asks. Nil is a stack
	// that cannot say, and a site is then erased as it always was. See [Sited].
	Sited Sited

	// Bound is whether a role is already bound to somebody in a place, which
	// binding it there asks: a grant is made once. Nil is a stack that cannot
	// say, and a binding is then made as it always was. See [Bound].
	Bound Bound

	// Unsited is whether a tenant already has a team of a name in no site,
	// which making one asks. Nil is a stack that cannot say. See [Unsited].
	Unsited Unsited

	// Named is a tenant's role by its alias, which making a group asks to find
	// the role its maker manages it by. Nil is a stack that cannot say, and a
	// group is then made with nobody managing it, as every group was before a
	// maker managed theirs. See [Named].
	Named Named

	// Borrower is the control-plane holder a deployment key hangs off -- what a
	// `Nomination` names as `borrower_id`. The key is in another database and
	// this package holds no client of either, so `cmd`, which has both, says.
	// Nil is a stack that cannot, and a deployment key reading nominations is
	// refused rather than shown every app's. See [coreNomination.List].
	Borrower Borrower

	// Serves is whether a pattern covers a method this deployment serves,
	// which a role of roster's is held to where it is written. Nil is a stack
	// that cannot say, and a role is then taken as written, as every role was
	// before roster asked. See [Serves].
	Serves Serves

	// TenantOf is the tenant a holder is of, read past the wall, which
	// `IdentityService/Attest` asks of the app a delegation was issued to:
	// its grant vouches only where it is held, in the person's own tenant. Nil
	// is a stack that cannot say, and such a word is not taken. See
	// [TenantOf].
	TenantOf TenantOf

	// Resident is a holder of a tenant a reference names, read past the wall,
	// which a key's `app` is asked of: a person minting their own key for an
	// app does not read the app's row, and it is somebody of their tenant all
	// the same. Nil is a stack that cannot say, and the app is then read as
	// the caller reads one. See [Resident].
	Resident Resident

	// Voided is when the sign-ins among some keys were ended by their
	// holders' epoch, which reading a key answers as `date_revoked`. Nil is a
	// stack that cannot say, and a key is then answered as its row is. See
	// [Voided].
	Voided Voided

	// Calls is whether somebody may call a method at roster at all, as the
	// gate answers it of them, which what a delegation of theirs names is
	// asked: it narrows them and adds nothing. Nil is a stack that cannot
	// say, and such a delegation is refused rather than minted. See [Calls].
	Calls Calls
}

// Calls answers nil where `who`, of `tenant`, may call `method` at roster --
// held through any binding, in a team, through a group, over what is their
// own, or asked of nobody -- and `PermissionDenied` where they may not.
type Calls func(ctx context.Context, who, tenant pdid.Id, method string) error

// Resident answers the live holder of `tenant` that `ref` names, by its
// identifier or by its alias there, and `NotFound` where it names nobody of
// that tenant -- erased, of another, or nobody at all, told apart by nothing.
type Resident func(ctx context.Context, tenant pdid.Id, ref *app.HolderRef) (pdid.Id, error)

// Voided answers, of the keys named, those that are a sign-in somebody's
// sign-out everywhere ended (`keys.Voided`) and whose row does not say when
// (`keys.SignOut`), each by its identifier with its holder's epoch.
//
// Read past the wall, because whoever reads a key does not always read whose
// it is: an app lists the keys that are for it and may see none of their
// holders. What it adds to a key the caller was already answered is when that
// key stopped working.
type Voided func(ctx context.Context, keys [][]byte) (map[pdid.Id]time.Time, error)

// Serves answers whether `pattern` covers at least one method a port of this
// deployment registers, either plane's: what a role of roster's may name.
//
// # A role of roster's names what roster serves
//
// A role names methods and, since `Role.app`, whose. One of roster's that
// names `/loft.*/*` is read by roster's gate alone, which never asks about a
// method of Loft's, and by no app: it grants nothing anywhere, and whoever
// wrote it believes it does. So it is refused where it is written, `Role.Add`
// and `Role.Widen` and the `Patch` both reach, and named for what it is:
// an app's methods are written in a role of that app. Whoever writes it -- at
// a port, at the box, by what applies a file -- since the mistake is the same.
//
// A role of an app's is taken as written: roster does not know an app's
// methods.
type Serves func(pattern string) bool

// TenantOf answers the tenant `who` is of, and the nil identifier where `who`
// is no live holder -- nobody, or of no tenant.
type TenantOf func(ctx context.Context, who pdid.Id) (pdid.Id, error)

// Borrower answers which control-plane holder the deployment key `key` hangs
// off, or `NotFound` where there is no such key.
type Borrower func(ctx context.Context, key pdid.Id) (pdid.Id, error)

// Releasing erases the `Host` row that holds a name, across every tenant, on
// the driver it is handed.
//
// The one write in this package that reaches past the wall, and it is a function
// rather than a server for exactly that reason: what `Host.Add` needs when a
// tenant proves a name somebody else holds is *this row, by this name, gone*,
// and handing over a server that could see every tenant's rows would be handing
// over far more than that. CLAUDE.md's rule is that `Ungated` is never given to
// anything a caller can reach; this is what obeying it looks like when a caller
// legitimately has to.
//
// It takes the driver for `Lock`'s reason: the caller is already inside a
// transaction, and a write on the client this was built from would be a write
// outside it -- so the release and the insert could not be undone together.
//
// A name nothing holds is **not** an error. Taking a name that was free is the
// ordinary case, and a function that refused it would make the caller ask first,
// which is a read that the insert already answers.
type Releasing func(ctx context.Context, drv dialect.Driver, name string) error

// SigningOut stamps `at` on the keys of `who` that are a sign-in their epoch
// `at` ends (`keys.SignOut`), on `drv`, the transaction the epoch is written
// in. A function and not a server for [Releasing]'s reason: whoever may sign
// somebody out may not always read their keys.
type SigningOut func(ctx context.Context, drv dialect.Driver, who pdid.Id, at time.Time) error

// Fronting writes what the front doors this deployment runs need in a tenant
// that has just been given a name, on `drv`, the transaction the name is
// written in.
//
// # Why writing a name completes a tenant
//
// A tenant is signed in to only where it has nominated the front doors' keys:
// a holder of the Login App's and of the account app's, a role each, a binding
// each, and the nomination that answers the door's key as that holder there.
// Those were written by `roster login provision`, `roster account provision`
// and `roster serve`'s start, for every tenant with a name -- so a tenant given
// its first name while roster ran was refused at its sign-in until something
// restarted (#706). A tenant with a name and no front door is not a smaller
// tenant but an unfinished one, which is CLAUDE.md's *completing* branch: the
// rows go in the write that gives the name, on both roads to one, whoever
// writes it ([coreHost.Add]).
//
// # Why a function, and the driver
//
// What is written is the deployment's own work and not the caller's: a
// tenant's administrator proving a name does not hold, and is not asked to
// hold, what the Login App's role names. So it is written through the server
// with no wall, which this package is never handed ([Releasing]'s reason); and
// which front doors there are is a question about the control plane, which is
// another database and is built after this stack (`cmd`, as for [Borrower]).
// It takes the driver for `Releasing`'s reason: the row and what completes it
// are one transaction, and a failure of either leaves neither.
//
// `tenant` is the tenant the name was written into. A tenant already
// nominated in is left as it is: `provision` and a start rewrite a role's
// list, and a name does not.
type Fronting func(ctx context.Context, drv dialect.Driver, tenant pdid.Id) error

// Held is what somebody may call and where at the app `of`, as the gate
// decides it at roster: of the roles that name that app's methods, and
// [pdid.Nil] is roster's own. At roster it is `me.Held`'s answer, from one
// function. `apps` is what a binding of a role of roster's that reaches them
// is for (`Binding.app`), each once in the order of their identifiers, and
// none at an app.
type Held func(ctx context.Context, who, of pdid.Id) (methods []string, sites, apps []pdid.Id, every bool, err error)

// Everywhere is the part of [Held] that needs no narrowing: what somebody holds
// at the app `of` through a binding across the whole tenant.
// `HolderReachesResponse.everywhere` says who reads it; the rules here that ask
// what somebody holds across the tenant ask it of roster, [pdid.Nil].
type Everywhere func(ctx context.Context, who, of pdid.Id) ([]string, error)

// Administered is whether a tenant has somebody who could use `method` across
// the whole of it: a person there and not suspended, holding a pattern that
// covers it on its own through a binding with no site -- to them, or to a group
// of the tenant's they are in.
//
// On the driver it is handed, as [Releasing] writes on it: what is asked inside
// a transaction is asked about what that transaction has written, which is how
// a narrowing learns what it leaves before it is committed. Nil reads the rows
// as they are.
type Administered func(ctx context.Context, drv dialect.Driver, tenant pdid.Id, method string) (bool, error)

// Named is a tenant's role of an alias, or nil when it has none: read for a
// rule, and not for a caller.
//
// Past the wall and the second axis on purpose. Whoever makes a group manages
// it by a role of the whole tenant ([Manages]), and somebody who sees one site
// does not see a role that belongs to none -- so asked as them, the role is
// not there, a second is made, and the tenant's alias refuses it. Which role
// a maker holds cannot depend on what the maker can see.
//
// On the driver it is handed, as [Administered] is: the role made for one
// group is the one the next group in the same transaction finds.
type Named func(ctx context.Context, drv dialect.Driver, tenant pdid.Id, alias string) (*NamedRole, error)

// NamedRole is what [Named] answers with: which role, what it names, and the
// site it belongs to -- [pdid.Nil] for none.
type NamedRole struct {
	Id      pdid.Id
	Methods []string
	Site    pdid.Id
}

// holding is [Rules.Holding], or [Rules.Granted] where a stack was assembled
// before there were two answers.
//
// A fallback rather than a requirement, because the two are the same for every
// deployment that has no teams and no groups -- and a stack built without the
// wider one should refuse conservatively rather than answer as though nobody
// held anything, which is the direction that lets a credential be written.
func (r Rules) holding() Holding {
	if r.Holding != nil {
		return r.Holding
	}
	if r.Granted == nil {
		return nil
	}

	return Holding(r.Granted)
}

// New puts this layer in front of `next`, over [form]: what is written is held
// to its lengths and its spelling between this layer and the store, so that
// it is asked of every write this layer makes or passes on, and of no read.
func New(next app.Server, rules Rules, opts ...Option) Core {
	// Over `next` with two things in front of it that are asked of the writes
	// themselves, and not of any one verb ([fronted]).
	s := Core{Overlay: app.NewOverlay(fronted(next)), rules: rules}
	for _, opt := range opts {
		opt(&s)
	}
	s.lockout = s.lockout.Or(vouch.DefaultLockout)
	s.password = s.password.Or()
	s.badges = s.badges.Or()

	return s
}

// Option is something this layer is told beside its rules.
type Option func(*Core)

// Lock is a write on somebody's own row that nothing asked for, made on the
// driver it is handed so that it lands inside whatever transaction is open.
//
// It exists because two callers have to contend for something and the schema's
// own version is not reachable as a write: see [Core.only].
//
// The row is a person's, a tenant's, a site's or a role's, told apart by the
// identifier. A site's and a role's is one that is still there: that the
// caller who took the lock first erased it is what the second has to be
// told. And the write changes nothing of the row. What is contended for is
// the write, and not what it writes.
type Lock func(ctx context.Context, drv dialect.Driver, who pdid.Id) error

// On is the driver this stack was built on and the write one rule takes to
// serialise on; see [Core.drv] and [Lock].
func On(drv dialect.Driver, lock Lock) Option {
	return func(s *Core) {
		s.drv = drv
		s.lock = lock
	}
}

// Build makes a builder of this layer so that it can be stacked.
func Build(rules Rules, opts ...Option) app.Builder { return builder{rules, opts} }

type builder struct {
	rules Rules
	opts  []Option
}

func (b builder) Build(next app.Server) (app.Server, error) {
	return New(next, b.rules, b.opts...), nil
}

var (
	_ app.Server               = Core{}
	_ enttx.Binder[app.Server] = Core{}
)

// WithDriver answers with this stack running on `drv`.
//
// Every layer writes this and none can inherit it: an overlay holds what is
// behind it and has no way to make itself again, so a layer that did not write
// it would be missing from the rebuilt stack and the requests inside the
// transaction would go around it.
func (s Core) WithDriver(drv dialect.Driver) (app.Server, error) {
	next, err := enttx.Rebind(s.Next(), drv)
	if err != nil {
		return nil, err
	}

	// The driver is **not** carried over: this stack is being rebound onto a
	// transaction somebody else opened, and a rule that began its own inside
	// that one would be a transaction nested in a transaction. What it is told
	// instead is that transaction ([Core.tx]).
	//
	// Everything else is, because the rebuilt stack is the same stack: a
	// `Credential.Set` inside a transaction still refuses a leaked secret and wraps a
	// seed with the deployment's key, a `Tenant.Restore` still keeps its grace,
	// and `only` still takes its lock. See [over].
	return s.over(next, drv), nil
}

// fronted is `next` with what is asked of every write in front of it, once
// each: what is written has a length and a form ([form]), and nothing is
// added under a tenant that is destroyed ([living]). The second is asked
// last, so that a write refused for its form is told so whichever tenant it
// names.
//
// Once, because both rebind themselves onto a transaction (`WithDriver`): a
// server that was rebound arrives here carrying them already, and putting
// them on again would ask each question twice of every write inside one.
func fronted(next app.Server) app.Server {
	if _, ok := next.(form); ok {
		return next
	}

	return formed(alive(next))
}

// over is this layer again, over a server rebound onto the transaction `tx`.
//
// A copy of this one with the server and the driver swapped, and not a list of
// what to carry. The list was written out twice for a while, which is one
// option added in one place away from a stack that quietly stops refusing
// leaked passwords inside a transaction -- and then it was written once and
// still fell behind the options: the restore grace, the lock `only` takes and
// whether everybody at the port is an operator stayed behind, so a transaction
// could restore a tenant whose grace had run out, two transactions each removed
// one of somebody's last two ways in, and the admin port's operators were nobody in
// particular inside a transaction. A copy carries what is added next.
func (s Core) over(next app.Server, tx dialect.Driver) Core {
	in := s
	in.Overlay = app.NewOverlay(fronted(next))
	in.drv = nil
	in.tx = tx

	return in
}
