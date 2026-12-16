package arrives

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
)

// Where a tenant says its domains' people sign in through their domain's
// connection only (`TenantConfig.routed_only`), an address at a mail domain of
// it that routes to a connection counts for nothing when it arrives through
// another.
//
// roster holds the rule wherever it is asked -- `VouchService/Accept` signs no
// domain's person in through another connection, `IdentityService/Add` writes
// them no account at one, `EmailService/Attest` proves no such address on
// another provider's word -- and that is what holds every front door. This is
// roster's own two asking first, so that nothing is written that would be
// refused after it: an address matched to an invitation and the account
// linked to whoever it names, the address proved on GitHub's word, and then
// the sign-in refused, would leave a dead link and a proof that is not one.
// So such an arrival matches no invitation, enrols nobody and is not attested;
// and somebody nobody has linked is answered [ErrRouted], with the domain and
// the connection its people sign in through.
//
// # And a personal account at the domain's own connection
//
// The setting says a domain's people sign in through their domain's
// connection, so that somebody the organisation shut out of its directory is
// shut out here. At Google, the connection is the same for the account the
// organisation keeps and for a personal account somebody made at an address of
// the domain ([Caller.Personal], `google.go`): both say `google`, and roster
// signs either in through it. So a personal account verified at a domain that
// routes to the connection it arrived through, in a tenant that says the
// setting, is refused here as one through another connection is -- matched to
// no invitation, enrolled by no policy, not attested -- and, unlike that one,
// whether or not it is linked already, since `Accept` cannot tell it apart
// ([Providers.personal]). It costs a read, for a personal account and nobody
// else.

// ErrRouted is the refusal of somebody who arrived through a connection that
// is not the one their domain's people sign in through: an address of theirs
// at a mail domain that routes elsewhere, where the tenant says its domains'
// people sign in through their own. Every such refusal is a [*Routed], which
// says where -- and so is that of a personal account at the domain's own
// connection ([Providers.personal]), whose sentence says it is personal.
//
// It is a refusal about this arrival, like [ErrUninvited], and an app answers
// the person with it: they sign in through the connection it names, which is
// nothing an administrator ends but by changing what the tenant says.
var ErrRouted = errors.New("arrives: an address whose people sign in here through another connection")

// Routed is [ErrRouted] with where: the domain and the connection its people
// sign in through, where this package decided it, and roster's own sentence
// where roster refused (`Accept`, or the first link; [RoutedBy]).
type Routed struct {
	Domain     string
	Connection string

	said string

	// personal is a personal account at the domain's own connection
	// ([Providers.personal]), which Connection is.
	personal bool
}

func (r *Routed) Error() string {
	if r.personal {
		return fmt.Sprintf("%s: %s routes to %s, through the account its organisation keeps, and this one is a personal account", ErrRouted, r.Domain, r.Connection)
	}
	if r.Domain != "" {
		return fmt.Sprintf("%s: %s routes to %s", ErrRouted, r.Domain, r.Connection)
	}

	return fmt.Sprintf("%s: %s", ErrRouted, r.said)
}

func (r *Routed) Is(target error) bool { return target == ErrRouted }

// Sentence is what the person is told: through which connection people of
// their domain sign in here.
func (r *Routed) Sentence() string {
	if r.personal {
		return fmt.Sprintf("people with an address at %s sign in here through %s with the Google account their organisation keeps, and this one is a personal account; sign in with your organisation's", r.Domain, r.Connection)
	}
	if r.Domain != "" {
		return fmt.Sprintf("people with an address at %s sign in here through %s only; sign in through it", r.Domain, r.Connection)
	}

	return "this account does not sign you in here: " + r.said
}

// RoutedBy is roster's refusal of a domain's person through another connection
// as a [*Routed], where `err` is one: `VouchService/Accept`'s, of
// `claim.provider`, and `IdentityService/Add`'s, of `provider`. Each is
// `FailedPrecondition` (`server/core/routed.go`), which no other refusal of
// either is but `Accept`'s of `at`; the field tells the two apart.
func RoutedBy(err error) (*Routed, bool) {
	s, ok := status.FromError(err)
	if !ok || s.Code() != codes.FailedPrecondition {
		return nil, false
	}
	for _, field := range []string{"claim.provider: ", "provider: "} {
		if said, ok := strings.CutPrefix(s.Message(), field); ok {
			return &Routed{said: said}, true
		}
	}

	return nil, false
}

// Typed is where the people at an address somebody typed into a form sign in,
// where that is through a connection: a [*Routed] naming the domain and the
// connection, and nil for an address at a domain that names none, or at no mail
// domain of the tenant at all.
//
// It is about the domain and about nobody at it. It asks
// `FrontService/WhereFrom` and nothing else -- one indexed read of a mail
// domain, the same for every address of that domain and for `nobody@` as for
// anybody -- and so it is asked before anybody is looked for, and tells nobody
// whether the address is anybody's. The caller has read that the tenant says
// `routed_only` and asks only then: under it, an address at such a domain signs
// nobody in by a secret, whoever holds it (`vouch.Routed`), so a form that says
// where its people sign in instead says nothing the secret's answer would not.
//
// Nil where this front door's client asks no `FrontService` ([WithFront]), as
// [Providers.elsewhere] is: roster holds the rule all the same, and the form
// answers as a wrong secret.
func (p *Providers) Typed(ctx context.Context, tenant []byte, address string) (*Routed, error) {
	if !strings.Contains(address, "@") {
		return nil, nil
	}
	f, ok := p.roster.(fronted)
	if !ok {
		return nil, nil
	}

	v, err := f.Front().WhereFrom(ctx, rstr.FrontWhereFromRequest_builder{
		Tenant:  tenant,
		Address: address,
	}.Build())
	if err != nil {
		return nil, fmt.Errorf("where the people at a typed address sign in: %w", err)
	}
	to := v.GetProvider()
	if to == "" {
		return nil, nil
	}

	return &Routed{Domain: front.Domain(address), Connection: to}, nil
}

// elsewhere is the refusal of this arrival's address, where it counts for
// nothing here: verified, at a mail domain of the tenant that routes to a
// connection other than the one they arrived through, and the tenant says its
// domains' people sign in through their own. Nil anywhere else -- and where
// this front door's client asks no `FrontService` ([WithFront]), which roster
// holds the rule against all the same.
//
// What it reads is where the domain routes, and then, only where that is
// another connection, whether the tenant says so: so an arrival whose address
// routes nowhere, or to where they came through, costs one read.
func (p *Providers) elsewhere(ctx context.Context, who Caller) (*Routed, error) {
	to, err := p.routesTo(ctx, who)
	if err != nil || to == "" || to == who.Provider {
		return nil, err
	}
	if only, err := p.routedOnly(ctx, who); err != nil || !only {
		return nil, err
	}

	domain := front.Domain(who.Email)
	slog.InfoContext(ctx, "arrives: an address whose people sign in through another connection counts for nothing here",
		"tenant", who.TenantAlias, "provider", who.Provider, "subject", who.Subject, "domain", domain, "routes", to)

	return &Routed{Domain: domain, Connection: to}, nil
}

// personal is the refusal of a personal account ([Caller.Personal]) verified at
// a mail domain of the tenant that routes to the very connection it arrived
// through, where the tenant says its domains' people sign in through their
// domain's connection: it is not the account the organisation keeps, and is
// not let in as one. Nil anywhere else, and for anybody whose provider does not
// say their account is personal, who costs no read.
//
// Asked before an account already linked is looked for, unlike [elsewhere]:
// roster refuses a sign-in through another connection at `Accept`, and cannot
// refuse this one there, since it arrives through the domain's own.
func (p *Providers) personal(ctx context.Context, who Caller) (*Routed, error) {
	if !who.Personal {
		return nil, nil
	}
	to, err := p.routesTo(ctx, who)
	if err != nil || to == "" || to != who.Provider {
		return nil, err
	}
	if only, err := p.routedOnly(ctx, who); err != nil || !only {
		return nil, err
	}

	// Not the address: an administrator asking why somebody at the right one
	// was turned away is answered by the domain, the provider and the subject.
	domain := front.Domain(who.Email)
	slog.InfoContext(ctx, "arrives: a personal account at an address whose people sign in through this connection with their organisation's account counts for nothing here",
		"tenant", who.TenantAlias, "provider", who.Provider, "subject", who.Subject, "domain", domain)

	return &Routed{Domain: domain, Connection: to, personal: true}, nil
}

// routesTo is the connection the mail domain of this arrival's verified
// address routes to, and empty where it routes to none, the address is none
// the provider checked, or this front door's client asks no `FrontService`
// ([WithFront]) -- which roster holds its rules against all the same.
func (p *Providers) routesTo(ctx context.Context, who Caller) (string, error) {
	if who.Email == "" || !who.Verified || who.Provider == "" || !strings.Contains(who.Email, "@") {
		return "", nil
	}
	f, ok := p.roster.(fronted)
	if !ok {
		return "", nil
	}

	v, err := f.Front().WhereFrom(ctx, rstr.FrontWhereFromRequest_builder{
		Tenant:  who.Tenant.Bytes(),
		Address: who.Email,
	}.Build())
	if err != nil {
		return "", fmt.Errorf("where %s's people sign in: %w", who.Email, err)
	}

	return v.GetProvider(), nil
}

// routedOnly is whether the arrival's tenant says its domains' people sign in
// through their domain's connection only (`TenantConfig.routed_only`).
func (p *Providers) routedOnly(ctx context.Context, who Caller) (bool, error) {
	t, err := p.roster.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
		Ref:    rstr.TenantRef_builder{Id: who.Tenant.Bytes()}.Build(),
		Select: rstr.TenantSelect_builder{Config: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil {
		return false, fmt.Errorf("what @%s says of where its people sign in: %w", who.TenantAlias, err)
	}

	return t.GetConfig().GetRoutedOnly(), nil
}
