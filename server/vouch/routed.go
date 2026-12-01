package vouch

import (
	"context"
	"slices"
	"strings"

	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
)

// A domain's people sign in through their domain's connection, where their
// tenant says so (`TenantConfig.routed_only`).
//
// # Who that is
//
// Somebody with an address somebody proved (`date_verified`) at a mail
// domain of their tenant whose `provider` names a connection -- a routed
// domain. Their connections are the ones the routed domains of their proved
// addresses name; somebody with proved addresses at two routed domains has
// two. Anybody else is an outsider, whom the setting does not hold.
//
// # Why one function
//
// Because it is asked in two packages -- here, at a sign-in, and in
// `server/core`, where a way in is written or an address proved or taken away
// -- and two answers to who is a domain's person would be two settings. It
// lives here for [Offers]' reason: `server/core` imports this package, and
// this one imports nothing of that one's.
//
// # What it costs
//
// Nothing, for a tenant that has not said the setting: it is read off the
// tenant the caller already has in hand, before anything else is asked. Said,
// it is the holder's addresses, one indexed list, and one indexed read of a
// mail domain per distinct domain of a proved one -- usually one.
//
// # Read below the caller
//
// It is a rule, and a rule is not narrowed by how far its caller reaches: `s`
// is the store the rules of whoever calls read through -- the unwalled one
// here, `Next()` in `server/core`. A front door's role holds `Email.Get` and
// no list, and the answer cannot depend on that.

// Route is who a holder is to a tenant that says `routed_only`: the routed
// domains of their proved addresses, and the connections those name. Empty is
// somebody the setting does not hold, which everybody is where it is unsaid.
type Route struct {
	Domains     []string
	Connections []string
}

// Holds is whether this is a domain's person.
func (r Route) Holds() bool { return len(r.Connections) > 0 }

// Through is whether `provider` is one of their connections, which for
// somebody the setting does not hold is any.
func (r Route) Through(provider string) bool {
	return !r.Holds() || slices.Contains(r.Connections, provider)
}

// Said is where they sign in, as a sentence: "people with an address at
// contoso.example sign in here through entra only".
func (r Route) Said() string {
	return "people with an address at " + strings.Join(r.Domains, " or ") +
		" sign in here through " + strings.Join(r.Connections, " or ") + " only"
}

// RoutedOnly is whether a tenant says its domains' people sign in through
// their domain's connection only. A nil tenant has said nothing.
func RoutedOnly(t *app.Tenant) bool { return t.GetConfig().GetRoutedOnly() }

// Routed is who `holder` is to `t`, read through `s`: [Route]'s empty answer,
// with nothing read, where the tenant does not say `routed_only`.
//
// `t` is the holder's tenant with its `config`, as the caller already read it;
// its identifier is what the mail domains are looked for in.
func Routed(ctx context.Context, s app.Server, t *app.Tenant, holder []byte) (Route, error) {
	if !RoutedOnly(t) || len(holder) == 0 {
		return Route{}, nil
	}

	seen := map[string]bool{}
	out := Route{}

	// Every page: one more address than a page holds is a proof that was not
	// looked at.
	after := ""
	for {
		vs, err := s.Email().List(ctx, app.EmailListRequest_builder{
			Filters: []*app.EmailFilter{
				app.EmailFilter_builder{Holder: app.HolderRef_builder{Id: holder}.Build()}.Build(),
			},
			After:  after,
			Select: app.EmailSelect_builder{Address: z.Ptr(true), DateVerified: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return Route{}, err
		}
		for _, v := range vs.GetItems() {
			if v.GetDateVerified() == nil {
				continue
			}
			domain := front.Domain(v.GetAddress())
			if domain == "" || seen[domain] {
				continue
			}
			seen[domain] = true

			to, err := RoutesTo(ctx, s, t.GetId(), domain)
			if err != nil {
				return Route{}, err
			}
			if to == "" {
				continue
			}
			out.Domains = append(out.Domains, domain)
			if !slices.Contains(out.Connections, to) {
				out.Connections = append(out.Connections, to)
			}
		}

		after = vs.GetNext()
		if after == "" {
			break
		}
	}

	slices.Sort(out.Domains)
	slices.Sort(out.Connections)

	return out, nil
}

// RoutesTo is the connection a mail domain of `tenant` names, by the domain
// of `address` (an address, or a bare domain), and empty where the tenant
// has no such domain or it names none.
func RoutesTo(ctx context.Context, s app.Server, tenant []byte, address string) (string, error) {
	name := front.Domain(address)
	if name == "" {
		return "", nil
	}

	v, err := s.MailDomain().Get(ctx, app.MailDomainGetRequest_builder{
		Ref: app.MailDomainRef_builder{
			At: app.MailDomainRefByAt_builder{
				Tenant: app.TenantRef_builder{Id: tenant}.Build(),
				Name:   z.Ptr(name),
			}.Build(),
		}.Build(),
		Select: app.MailDomainSelect_builder{Provider: z.Ptr(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	return v.GetProvider(), nil
}
