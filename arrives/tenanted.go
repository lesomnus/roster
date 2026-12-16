package arrives

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
)

// What a tenant says about who a sign-in may make a person of in it
// (`TenantConfig.enrol`), under what the front door says for every tenant.
//
// # The front door's is the ceiling
//
// A front door's policy is a deployment's, written down once (`login.enrol`,
// `account.enrol`), and it is what `provision` grants the front door's role
// by: `HolderService.Add` where it makes people, and nothing of the kind where
// it does not. A tenant's is read at the sign-in, and narrows it. It never
// widens it: a tenant saying `enrolling` under a front door at `expected`
// would be a setting the front door's role cannot carry out, and a deployment
// that decided its front door makes nobody did not decide that for every
// tenant but the ones that say otherwise.
//
// So what applies is the narrower of the two ([narrower]), and a tenant that
// says nothing is the front door's -- which is the cost of a front door that
// enrols: every tenant on it that should not, says so.

// ParseEnrol is the policy a front door's `enrol` names: `invited`, which
// empty is, `expected`, `domains` or `enrolling`.
func ParseEnrol(v string) (rstr.TenantEnrol, error) {
	switch v {
	case "", "invited":
		return rstr.TenantEnrol_TENANT_ENROL_INVITED, nil
	case "expected":
		return rstr.TenantEnrol_TENANT_ENROL_EXPECTED, nil
	case "domains":
		return rstr.TenantEnrol_TENANT_ENROL_DOMAINS, nil
	case "enrolling":
		return rstr.TenantEnrol_TENANT_ENROL_ENROLLING, nil
	}

	return 0, fmt.Errorf("%q is not one of invited, expected, domains, enrolling", v)
}

// Policy is the [Enrol] a level names. Unset, and anything this build does not
// know, is [Invited]: what is not understood admits nobody.
func Policy(v rstr.TenantEnrol) Enrol {
	switch v {
	case rstr.TenantEnrol_TENANT_ENROL_EXPECTED:
		return Expected()
	case rstr.TenantEnrol_TENANT_ENROL_DOMAINS:
		return Domains()
	case rstr.TenantEnrol_TENANT_ENROL_ENROLLING:
		return Enrolling()
	}

	return Invited()
}

// Tenanted is a front door's own policy, `door`, as each tenant narrows it: the
// one [Enrol] both of roster's front doors are given.
//
// It reads the tenant's setting at the sign-in it is asked about, with
// `TenantService/Get`, which the front door's role holds for what else it
// reads of the tenant; so a tenant's change is the next sign-in's, and not the
// front door's next start's. A front door at `invited` reads nothing, since
// nothing is narrower. A policy is asked only of somebody nobody has linked
// ([Providers.Known]), so whoever signs in by an account already theirs pays
// nothing for it.
func Tenanted(door rstr.TenantEnrol) Enrol {
	return func(ctx context.Context, c rstr.Client, who Caller) (pdid.Id, error) {
		at := narrower(door, rstr.TenantEnrol_TENANT_ENROL_UNSPECIFIED)
		if at > rstr.TenantEnrol_TENANT_ENROL_INVITED {
			t, err := c.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
				Ref:    rstr.TenantRef_builder{Id: who.Tenant.Bytes()}.Build(),
				Select: rstr.TenantSelect_builder{Config: proto.Bool(true)}.Build(),
			}.Build())
			if err != nil {
				return pdid.Nil, fmt.Errorf("enrol: what @%s says of who arrives: %w", who.TenantAlias, err)
			}
			at = narrower(door, t.GetConfig().GetEnrol())
		}

		return Policy(at)(ctx, c, who)
	}
}

// narrower is the policy that applies: the front door's, or the tenant's where
// it says one and that one is narrower. Unset on the front door's side is
// `invited`, as an unset `enrol` is; a level past any this build knows is no
// level at all on either side, and so is never wider than what is known.
func narrower(door, tenant rstr.TenantEnrol) rstr.TenantEnrol {
	if door <= rstr.TenantEnrol_TENANT_ENROL_UNSPECIFIED || door > rstr.TenantEnrol_TENANT_ENROL_ENROLLING {
		door = rstr.TenantEnrol_TENANT_ENROL_INVITED
	}
	if tenant <= rstr.TenantEnrol_TENANT_ENROL_UNSPECIFIED || tenant > rstr.TenantEnrol_TENANT_ENROL_ENROLLING {
		// Unset is the front door's. One this build does not know was
		// written by a later one, and is refused on the way in by this one
		// (`server/core`); read here, it is not taken as wider than the door.
		return door
	}

	return min(door, tenant)
}

// Domains is [Expected], and a stranger made a person, as [Enrolling] makes
// one, where the tenant's own directory is who vouched for them: the provider
// says the address is verified, its domain is a `MailDomain` of the tenant,
// and that mail domain routes to the connection they arrived through
// (`MailDomain.provider`). Anybody else is [ErrUninvited].
//
// # Why the connection as well as the domain
//
// Because *verified* is each provider's word about its own users. GitHub
// verifies that somebody reads a mailbox at `contoso.example`; it does not
// say Contoso's directory has them, and somebody Contoso let go keeps the
// mailbox's proof at GitHub for as long as GitHub keeps it. The tenant says
// which connection is its directory by naming it on the domain, and that
// directory's word about its own domain is the one a person is made on.
//
// # And the organisation's account, where the connection has personal ones
//
// At Google, the connection a domain routes to has two kinds of account at
// the domain's addresses: the one the organisation keeps, and a personal one
// anybody may make with an address they read mail at -- and `email_verified`
// says only that they once did. So a [Caller.Personal] arrival is not vouched
// for by the tenant's directory, whatever its address: [routed] answers no,
// and they are [ErrUninvited]. Somebody entered by address still arrives by
// [Expected]'s half, through whatever connection verified it.
//
// # The read
//
// Whether a domain routes to a connection is `FrontService/WhereFrom`, the
// one read that answers it to a front door narrowed to its tenant. It is no
// entity's, so `c` has to be a client that asks it as well: the one
// [WithFront] makes, which roster's front doors hand [New]. Handed any other,
// this admits the invited and refuses the rest as a fault of the front door's,
// and makes nobody.
func Domains() Enrol {
	return func(ctx context.Context, c rstr.Client, who Caller) (pdid.Id, error) {
		id, ok, err := invitation(ctx, c, who)
		if err != nil {
			return pdid.Nil, err
		}
		if ok {
			return id, nil
		}

		ours, err := routed(ctx, c, who)
		if err != nil {
			return pdid.Nil, err
		}
		if !ours {
			return pdid.Nil, ErrUninvited
		}

		return enrol(ctx, c, who)
	}
}

// routed is whether the tenant's own directory vouched for this arrival's
// address: verified, at a domain of the tenant's that names the connection
// they came through, on an account that is not a personal one there.
func routed(ctx context.Context, c rstr.Client, who Caller) (bool, error) {
	if who.Email == "" || !who.Verified || who.Provider == "" || !strings.Contains(who.Email, "@") {
		return false, nil
	}
	f, ok := c.(fronted)
	if !ok {
		return false, errNoFront
	}

	v, err := f.Front().WhereFrom(ctx, rstr.FrontWhereFromRequest_builder{
		Tenant:  who.Tenant.Bytes(),
		Address: who.Email,
	}.Build())
	if err != nil {
		return false, fmt.Errorf("enrol: where %s's people sign in: %w", who.Email, err)
	}

	if v.GetProvider() == "" || v.GetProvider() != who.Provider {
		return false, nil
	}
	if who.Personal {
		// Said once, where the domain would have admitted them, for the
		// administrator who asks why somebody at the right address was turned
		// away -- and not the address.
		slog.InfoContext(ctx, "arrives: not made a person, because a personal account is not the organisation's, whatever its address",
			"tenant", who.TenantAlias, "provider", who.Provider, "subject", who.Subject, "domain", front.Domain(who.Email))

		return false, nil
	}

	return true, nil
}

// errNoFront is [Domains] handed a client that cannot ask where an address's
// people sign in.
var errNoFront = errors.New("enrol: domains: this front door's client of roster asks no FrontService; it is made with arrives.WithFront")

type fronted interface {
	Front() rstr.FrontServiceClient
}

type withFront struct {
	rstr.Client
	front rstr.FrontServiceClient
}

func (c withFront) Front() rstr.FrontServiceClient { return c.front }

// WithFront is `c`, and `front` beside it for a policy that asks where an
// address's people sign in ([Domains]). `rstr.Client` is every entity's
// service and `FrontService` is no entity's, so the one is not reached through
// the other.
func WithFront(c rstr.Client, front rstr.FrontServiceClient) rstr.Client {
	return withFront{c, front}
}
