package rstr

import "github.com/lesomnus/roster/rstr/wire"

// Hand-written, beside the generated, for the reason `tenant.go` gives, and
// one of its own: these are the words a caller of roster writes on a request
// -- a header's name, a key's prefix, a name roster gives a row -- and this is
// the package an app imports. Each was defined in a package of the server's,
// so an app imported that package for a constant, with what it links, or wrote
// the string out again; a word written out in two repositories is a word
// spelled differently in one of them (#710). The server's packages define
// their old names from these, and what the server does on reading each is
// written where it reads it.

// HeaderAt is the name a request says it arrived at, and the whole of what a
// front door fronting many tenants has to send.
//
// A caller writes it: the Login App, with one `rk_` narrowed per request by the
// name it declares (#36); a directory; an app holding a deployment key. What
// roster does with it is `server/keys`'s (`keys.At`, `keys.ArrivedAt`), and
// `FrontService.WhoseHost` answers the same question from the other side,
// which is *whose is this name*.
//
// # A name, or a tenant
//
// The value is a name a tenant answers at -- a `Host` -- or [AtTenant] of a
// tenant itself, `@contoso` or `@<its identifier>`. The second is for a caller
// with no name to give: a directory resolves its tenant from a DN, a job from
// its own configuration. It loses nothing beside the first, because the name
// was only ever how the tenant was chosen; what decides whether the key may act
// there is the tenant's `Nomination` for it, either way (#76).
const HeaderAt = wire.HeaderAt

// AtTenant is the value of [HeaderAt] that names a tenant directly, by alias or
// identifier, rather than by a name it answers at.
func AtTenant(ref string) string { return TenantMark + ref }

// SecretKept is what `Connection.secret_ref` says of a connection that keeps
// its client secret itself, sealed (`Connection.secret`), rather than naming
// one of the deployment's.
//
// The server writes it, beside the secret a caller sends, and no caller does:
// `roster:` is roster's own scheme, and a reference written in it is refused
// (`server/core/connection.go`). A front door reads it, and asks for the
// secret at the exchange it spends it in (`ConnectionService/Reveal`,
// `arrives`). One that does not know the word refuses it, as it refuses any
// reference it cannot read.
const SecretKept = "roster:kept"

// TenantMark is what a [HeaderAt] value naming a tenant begins with. Not a
// character a hostname may hold, so the two cannot be mistaken for each other.
const TenantMark = wire.TenantMark

// HeaderActing is where a delegation travels, a [PrefixDelegation]
// credential, and it is deliberately not `authorization`.
//
// An app that has signed somebody in goes on authenticating as itself in
// `authorization`, with its own key, and writes the delegation it was given
// here, to say **who it is acting for**: an attenuation of its own call down
// to one person, not a second identity. Why the pair, and what roster checks
// of it, is `keys.Acting`'s.
const HeaderActing = wire.HeaderActing

// The three prefixes a credential roster mints begins with, which are three
// **kinds** of credential: two of them keys and one a delegation. A caller
// reads the kind off the prefix -- how to authenticate, and which plane it is
// answered on -- and a secret scanner, a reviewer or a search of a log can be
// told the pattern. A prefix is not a secret and grants nothing. Why the kinds
// cannot share one is `server/keys`'s.
const (
	// PrefixDeployment is a key of the control plane: a service of the
	// deployment's operator, minted by `roster control key add`. It holds no
	// tenant, and is narrowed to one by [HeaderAt].
	PrefixDeployment = wire.PrefixDeployment

	// PrefixTenant is a key of somebody inside a tenant, a person or their
	// service, answered as that holder.
	PrefixTenant = wire.PrefixTenant

	// PrefixDelegation is a delegation: an app calling as somebody it has just
	// signed in, minted per sign-in, short-lived, and spent only by the caller
	// it was given to, in [HeaderActing].
	PrefixDelegation = wire.PrefixDelegation
)

// HolderAdministers is the alias of the holder `TenantService/Add` makes a
// tenant with, bound to the role that names everything of the tenant's. A
// program that makes or adopts a tenant reads it to find that holder, which it
// has to be able to name without being told. Why a tenant is made with one is
// `server/core/tenant.go`'s.
const HolderAdministers = "admin"

// RoleAppAdministrator is the alias of the role of roster's an app's
// administrators are bound for the app (`roster app install --administer`): a
// tenant's one role naming the verbs that reach an app's rows, made the first
// time it is needed. The name a tenant would give its own, on purpose; what
// roster holds such a binding to is `server/core/forapp.go`'s.
const RoleAppAdministrator = "app-administrator"

// MaxKeyScope is the most bytes a key's scope is (`ApiKey.scope`): an app's
// identifier of a row of its own, compared by the app and never read by
// roster, which refuses a longer one on the write.
const MaxKeyScope = 256
