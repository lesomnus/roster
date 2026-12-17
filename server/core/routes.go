package core

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/z"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/quote"
)

// A mail domain routes to a connection of its tenant, or to none.
//
// `MailDomain.provider` was a hint nothing read but `FrontService.WhereFrom`,
// and nothing checked it named anything. Since a tenant may say
// `config.enrol: domains` it is what a stranger is made a person by -- the
// tenant's directory vouching for an address at the tenant's domain -- so a
// name that is no connection's is a domain whose people that setting admits
// nobody of, said by nothing. So a write names a connection the tenant has
// (`Add`, `Update`, and `Patch`, which is how a file writes one), and a
// connection a mail domain names is not erased from under it. Empty routes
// nowhere, as it did.
//
// Rows written before this are not read again: one that names no connection
// goes on naming none, routes nowhere, and admits nobody under `domains`
// until somebody writes it.

// routesTo refuses a mail domain's provider that is no connection of the
// tenant `tenant` refers to, in the words a reference to nobody is answered
// in. Read below the rules and through the wall, as [Core.connectionOf]
// reads one: a caller who writes the tenant's mail domains is asking about the
// tenant's own connections.
func (s Core) routesTo(ctx context.Context, tenant *app.TenantRef, provider string) error {
	if provider == "" {
		return nil
	}
	// The form's rule speaks first, as it does where nothing is looked up: a
	// name longer than any connection's is that, and not a name nobody has.
	if err := sized("provider", provider, MaxIdentifier); err != nil {
		return err
	}

	_, err := s.Next().Connection().Get(ctx, app.ConnectionGetRequest_builder{
		Ref: app.ConnectionRef_builder{
			At: app.ConnectionRefByAt_builder{Tenant: tenant, Name: z.Ptr(provider)}.Build(),
		}.Build(),
		Select: app.ConnectionSelect_builder{Name: z.Ptr(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return status.Errorf(codes.NotFound,
			"provider: Connection not found: this tenant has no connection called %s; a mail domain routes to one of its tenant's connections, by name, or to none",
			quote.Sent(provider))
	}

	return err
}

// routedFrom is the name of a mail domain of `tenant` that routes to the
// connection `name`, and empty where none does. Every page is read: one more
// mail domain than a page holds is a domain whose route was not looked at.
func (s Core) routedFrom(ctx context.Context, tenant []byte, name string) (string, error) {
	after := ""
	for {
		vs, err := s.Next().MailDomain().List(ctx, app.MailDomainListRequest_builder{
			Filters: []*app.MailDomainFilter{
				app.MailDomainFilter_builder{Tenant: app.TenantRef_builder{Id: tenant}.Build()}.Build(),
			},
			After:  after,
			Select: app.MailDomainSelect_builder{Name: z.Ptr(true), Provider: z.Ptr(true)}.Build(),
		}.Build())
		if err != nil {
			return "", err
		}
		for _, v := range vs.GetItems() {
			if v.GetProvider() == name {
				return v.GetName(), nil
			}
		}

		after = vs.GetNext()
		if after == "" {
			return "", nil
		}
	}
}

// stoodOn refuses erasing a connection a mail domain of its tenant routes to,
// naming the domain: the state the erase would leave is a domain that routes
// to nothing, and the code is the one a row something else names is refused
// with (`docs/usage/rules.md`).
func (s Core) stoodOn(ctx context.Context, got *app.Connection) error {
	domain, err := s.routedFrom(ctx, got.GetTenant().GetId(), got.GetName())
	if err != nil || domain == "" {
		return err
	}

	return status.Errorf(codes.FailedPrecondition,
		"ref: Connection %s is still named by another row and cannot be erased: the mail domain %s routes to it; route that domain to another connection, or to none, first",
		quote.Sent(got.GetName()), quote.Sent(domain))
}
