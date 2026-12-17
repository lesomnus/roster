package cmd_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
)

// TestACallerOfATenantIsToldWhoseNameOfItsOwnNamesAlone: `FrontService/WhoseHost`
// answers a caller held by a tenant about that tenant's names, and of another
// tenant's answers as of a name nobody claims; a caller held by no tenant -- a
// deployment's key as itself -- is answered about every name, as before.
//
// # What it was
//
// The row is read through no wall, and the method had no rule for a caller
// inside a tenant, unlike `WhereFrom` beside it (#277). So a holder of
// fabrikam's whose role named it -- a door outside, installed as an app in
// fabrikam alone -- was answered contoso's identifier for contoso's name
// (right: `NotFound`), and *this tenant is closed* for a closed one's (right:
// `NotFound` as well, since that is the other tenant's fact too).
func TestACallerOfATenantIsToldWhoseNameOfItsOwnNamesAlone(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)

	names := map[string]pdid.Id{"contoso.example": b.Contoso, "fabrikam.example": b.Fabrikam}
	for name, tenant := range names {
		_, err := b.Ungated.Host().Add(ctx, app.HostAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: tenant.Bytes()}.Build(), Name: name,
		}.Build())
		x.NoError(err)
	}

	theirs := b.holder(t, ctx, b.Fabrikam, "outside")

	f := front.New(b.Ungated)
	ask := func(name string, of pdid.Id, who pdid.Id) (*app.FrontWhoseHostResponse, error) {
		c := ctx
		if of != pdid.Nil {
			c = b.as(ctx, who, of)
		}

		return f.WhoseHost(c, app.FrontWhoseHostRequest_builder{Host: name}.Build())
	}

	// fabrikam's caller: its own name answered, contoso's as nobody's.
	v, err := ask("fabrikam.example", b.Fabrikam, theirs)
	x.NoError(err)
	x.Equal(b.Fabrikam.Bytes(), v.GetTenant())

	_, err = ask("contoso.example", b.Fabrikam, theirs)
	x.Equal(codes.NotFound, status.Code(err), "a caller of fabrikam was answered whose contoso's name is: %v", err)
	_, nobodys := ask("nobody.example", b.Fabrikam, theirs)
	x.Equal(status.Convert(nobodys).Message(), status.Convert(err).Message(),
		"another tenant's name is answered in other words than a name nobody claims")

	// A caller held by no tenant is answered about both, as before.
	for name, tenant := range names {
		v, err := ask(name, pdid.Nil, pdid.Nil)
		x.NoError(err, name)
		x.Equal(tenant.Bytes(), v.GetTenant(), name)
	}

	// And contoso closed is contoso's to be told, not fabrikam's.
	ref := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()
	tn, err := b.Ungated.Tenant().Get(ctx, app.TenantGetRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	_, err = b.Ungated.Tenant().Close(ctx, app.TenantCloseRequest_builder{Ref: ref, DateUpdated: tn.GetDateUpdated()}.Build())
	x.NoError(err)

	_, err = ask("contoso.example", b.Fabrikam, theirs)
	x.Equal(codes.NotFound, status.Code(err), "a caller of fabrikam was told contoso is closed: %v", err)
	_, err = ask("contoso.example", pdid.Nil, pdid.Nil)
	x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
}
