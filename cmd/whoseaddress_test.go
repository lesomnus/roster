package cmd_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/keys"
)

// addressOn writes `address` onto `who`, proved where `proved` says, and
// answers the row.
func addressOn(t *testing.T, ctx context.Context, s *cmd.Server, who pdid.Id, address string, proved bool) pdid.Id {
	t.Helper()
	x := require.New(t)

	v, err := s.Ungated.Email().Add(ctx, app.EmailAddRequest_builder{
		Holder:  app.HolderRef_builder{Id: who.Bytes()}.Build(),
		Address: address,
	}.Build())
	x.NoError(err)
	k := mustId(t, v.GetId())
	if proved {
		x.NoError(s.Ent.Email.UpdateOneId(k.Uuid()).SetDateVerified(time.Now()).Exec(ctx))
	}

	return k
}

// whoseAddress is every page of `FrontService/WhoseAddress` for `address`,
// asked by `f` `size` at a time.
func whoseAddress(t *testing.T, ctx context.Context, f *front.Server, address string, size int32) []*app.FrontAddressee {
	t.Helper()

	var out []*app.FrontAddressee
	for after := ""; ; {
		v, err := f.WhoseAddress(ctx, app.FrontWhoseAddressRequest_builder{Address: address, Size: size, After: after}.Build())
		require.NoError(t, err)
		out = append(out, v.GetItems()...)
		if after = v.GetNext(); after == "" {
			return out
		}
	}
}

// TestAnAddressIsAnsweredInEveryTenantItIsIn: `FrontService/WhoseAddress`, as
// the deployment's own work asks it, answers each tenant an address is on a
// person's row in, and the holder there, whether it is proved there told
// apart; and leaves out whoever is suspended, erased, of a closed tenant or an
// app's, and an address erased (#707).
func TestAnAddressIsAnsweredInEveryTenantItIsIn(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	f := front.New(b.Ungated, front.WithAddressed(cmd.Addressed(b.Ent)))

	const addr = "somebody@example.com"

	inContoso := b.holder(t, ctx, b.Contoso, "somebody")
	addressOn(t, ctx, b.Server, inContoso, addr, true)
	inFabrikam := b.holder(t, ctx, b.Fabrikam, "somebody")
	addressOn(t, ctx, b.Server, inFabrikam, addr, false)

	t.Run("in two tenants by one address, proved told apart", func(t *testing.T) {
		x := require.New(t)

		got := whoseAddress(t, ctx, f, addr, 0)
		x.Len(got, 2)
		x.Equal(b.Contoso.Bytes(), got[0].GetTenant())
		x.Equal(inContoso.Bytes(), got[0].GetHolder())
		x.True(got[0].GetProved())
		x.Equal(b.Fabrikam.Bytes(), got[1].GetTenant())
		x.Equal(inFabrikam.Bytes(), got[1].GetHolder())
		x.False(got[1].GetProved(), "an address nobody proved is answered, and said so")
	})

	t.Run("spelled in capitals, found", func(t *testing.T) {
		got := whoseAddress(t, ctx, f, "  SomeBody@Example.COM ", 0)
		require.Len(t, got, 2)
	})

	t.Run("and nothing found is an empty answer", func(t *testing.T) {
		x := require.New(t)

		v, err := f.WhoseAddress(ctx, app.FrontWhoseAddressRequest_builder{Address: "nobody@example.com"}.Build())
		x.NoError(err)
		x.Empty(v.GetItems())
		x.Empty(v.GetNext())
	})

	t.Run("a page and the next", func(t *testing.T) {
		x := require.New(t)

		v, err := f.WhoseAddress(ctx, app.FrontWhoseAddressRequest_builder{Address: addr, Size: 1}.Build())
		x.NoError(err)
		x.Len(v.GetItems(), 1)
		x.Equal(b.Contoso.Bytes(), v.GetItems()[0].GetTenant())
		x.NotEmpty(v.GetNext())

		v, err = f.WhoseAddress(ctx, app.FrontWhoseAddressRequest_builder{Address: addr, Size: 1, After: v.GetNext()}.Build())
		x.NoError(err)
		x.Len(v.GetItems(), 1)
		x.Equal(b.Fabrikam.Bytes(), v.GetItems()[0].GetTenant())
		x.Empty(v.GetNext(), "a full last page says there is no more")

		_, err = f.WhoseAddress(ctx, app.FrontWhoseAddressRequest_builder{Address: addr, After: "not a cursor"}.Build())
		x.Equal(codes.InvalidArgument, status.Code(err))
	})

	t.Run("each left out", func(t *testing.T) {
		x := require.New(t)
		now := time.Now()

		// Each in a tenant of its own, since an address is one person's in
		// a tenant.
		suspended := b.holder(t, ctx, add(t, ctx, b.Server, "suspends"), "suspended")
		addressOn(t, ctx, b.Server, suspended, addr, true)
		x.NoError(b.Ent.Holder.UpdateOneId(suspended.Uuid()).SetDateDisabled(now).Exec(ctx))

		erased := b.holder(t, ctx, add(t, ctx, b.Server, "erases"), "erased")
		addressOn(t, ctx, b.Server, erased, addr, true)
		x.NoError(b.Ent.Holder.UpdateOneId(erased.Uuid()).SetDateErased(now).Exec(ctx))

		closed := add(t, ctx, b.Server, "closed")
		inClosed := b.holder(t, ctx, closed, "somebody")
		addressOn(t, ctx, b.Server, inClosed, addr, true)
		x.NoError(b.Ent.Tenant.UpdateOneId(closed.Uuid()).SetDateClosed(now).Exec(ctx))

		apps := add(t, ctx, b.Server, "apps")
		anApp := b.holder(t, ctx, apps, "loft")
		addressOn(t, ctx, b.Server, anApp, addr, true)
		x.NoError(b.Ent.Holder.UpdateOneId(anApp.Uuid()).SetLabels(map[string]string{app.LabelApp: "loft"}).Exec(ctx))

		gone := add(t, ctx, b.Server, "gone")
		inGone := b.holder(t, ctx, gone, "somebody")
		row := addressOn(t, ctx, b.Server, inGone, addr, true)
		x.NoError(b.Ent.Email.UpdateOneId(row.Uuid()).SetDateErased(now).Exec(ctx))

		// And somebody whose label is there and empty is a person, as
		// `Holder.NoPerson` reads it.
		plain := add(t, ctx, b.Server, "plain")
		inPlain := b.holder(t, ctx, plain, "somebody")
		addressOn(t, ctx, b.Server, inPlain, addr, false)
		x.NoError(b.Ent.Holder.UpdateOneId(inPlain.Uuid()).SetLabels(map[string]string{app.LabelApp: "", "team": "a"}).Exec(ctx))

		var holders [][]byte
		for _, v := range whoseAddress(t, ctx, f, addr, 2) {
			holders = append(holders, v.GetHolder())
		}
		x.Equal([][]byte{inContoso.Bytes(), inFabrikam.Bytes(), inPlain.Bytes()}, holders)
	})

	t.Run("and a server told no query answers Unimplemented", func(t *testing.T) {
		_, err := front.New(b.Ungated).WhoseAddress(ctx, app.FrontWhoseAddressRequest_builder{Address: addr}.Build())
		x.Equal(codes.Unimplemented, status.Code(err))
	})
}

// TestOnlyADeploymentKeyAsItselfIsToldWhoseAnAddressIs: over the wire, a
// deployment's key as itself is answered; a tenant's key, the same deployment
// key narrowed with `roster-at`, and a person are refused, each holding the
// method, in a sentence saying it spans tenants. `admin.addr` serves no
// `FrontService` at all, so an operator's session is not asked here.
func TestOnlyADeploymentKeyAsItselfIsToldWhoseAnAddressIs(t *testing.T) {
	x := require.New(t)
	b := keyFor(t, app.FrontService_WhoseAddress_FullMethodName)
	ctx := t.Context()

	const addr = "someone@contoso.example"
	addressOn(t, ctx, b.Server, b.Who, addr, true)
	f := app.NewFrontServiceClient(b.Conn)
	ask := func(ctx context.Context) (*app.FrontWhoseAddressResponse, error) {
		return f.WhoseAddress(ctx, app.FrontWhoseAddressRequest_builder{Address: addr}.Build())
	}
	refused := func(t *testing.T, err error) {
		t.Helper()
		require.Equal(t, codes.PermissionDenied, status.Code(err), "%v", err)
		require.Contains(t, status.Convert(err).Message(), "spans every tenant")
	}

	v, err := ask(bearing(ctx, b.Token))
	x.NoError(err)
	x.Len(v.GetItems(), 1)
	x.Equal(b.Who.Bytes(), v.GetItems()[0].GetHolder())

	permits(t, ctx, b, b.Contoso, b.Who, "asks", app.FrontService_WhoseAddress_FullMethodName)

	t.Run("a tenant's key", func(t *testing.T) {
		hers := mintFor(t, ctx, b, b.Who, "hers", []string{app.FrontService_WhoseAddress_FullMethodName}, time.Time{})
		_, err := ask(bearing(ctx, hers))
		refused(t, err)
	})

	t.Run("a deployment key narrowed to a tenant", func(t *testing.T) {
		nominates(t, b.Server, b.Contoso, b.Service, b.Who)
		_, err := ask(arrivedAt(ctx, b.Token, "@contoso"))
		refused(t, err)
	})

	t.Run("a person", func(t *testing.T) {
		in := frame.Into(ctx, frame.New(b.Who, b.Contoso, frame.Whole()).WithScope(frame.Only(b.Contoso)))
		_, err := front.New(b.Ungated, front.WithAddressed(cmd.Addressed(b.Ent))).WhoseAddress(in,
			app.FrontWhoseAddressRequest_builder{Address: addr}.Build())
		refused(t, err)
	})
}

// TestWhoseAnAddressIsIsOnTheRecordOfEachTenantAndSaysNoAddress: each holder
// answered is a row of the access record under their tenant, naming the
// deployment key that asked, and no row keeps the address it was asked by.
func TestWhoseAnAddressIsIsOnTheRecordOfEachTenantAndSaysNoAddress(t *testing.T) {
	x := require.New(t)
	b := keyFor(t, app.FrontService_WhoseAddress_FullMethodName)
	ctx := t.Context()

	const addr = "someone@contoso.example"
	fabrikam := add(t, ctx, b.Server, "fabrikam")
	there := addHolder(t, ctx, b.Server, fabrikam, "someone")
	addressOn(t, ctx, b.Server, b.Who, addr, true)
	addressOn(t, ctx, b.Server, there, addr, false)
	filed(t, ctx, b.Server, "")

	v, err := app.NewFrontServiceClient(b.Conn).WhoseAddress(bearing(ctx, b.Token),
		app.FrontWhoseAddressRequest_builder{Address: addr}.Build())
	x.NoError(err)
	x.Len(v.GetItems(), 2)

	key := mustId(t, issuerOf(t, ctx, b))
	rs := filed(t, ctx, b.Server, app.FrontService_WhoseAddress_FullMethodName)
	x.Len(rs, 2)
	whose := map[pdid.Id][][]byte{}
	for _, r := range rs {
		x.Equal(key.Uuid(), r.ActorId, "the row names whoever asked")
		whose[pdid.Id(r.TenantId)] = r.Subjects
		x.NotContains(string(r.Value), addr)
		x.NotContains(strings.ToLower(string(r.Value)), "contoso.example")
	}
	x.Equal([][]byte{b.Who.Bytes()}, whose[b.Contoso])
	x.Equal([][]byte{there.Bytes()}, whose[fabrikam])
}

// TestTheTerminalAsksWhoseAnAddressIs is `roster front whose-address`: every
// tenant an address is in, a line each, with a deployment's key.
func TestTheTerminalAsksWhoseAnAddressIs(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	b := cliUp(t, app.FrontService_WhoseAddress_FullMethodName)

	alice := mustId(t, b.Alice.GetId())
	addressOn(t, ctx, b.Server, alice, "alice@newco.example", true)

	_, token := serviceKey(t, b.Server, "admin", app.FrontService_WhoseAddress_FullMethodName)
	ours := b.Hers
	ours.Client.Auth.Credential = credentialOf(token)

	tn := mustId(t, b.Tenant.GetId())
	out, err := cliRun(t, &ours, "front", "whose-address", "Alice@NewCo.example")
	x.NoError(err)
	x.Equal(tn.String()+" "+alice.String()+" proved", strings.TrimSpace(out))

	_, err = cliRun(t, &b.Hers, "front", "whose-address", "alice@newco.example")
	x.Equal(codes.PermissionDenied, status.Code(err), "alice's own key was answered")
}

// TestAKeyThatAsksWhoseAnAddressIsIsToldSo: a deployment's key minted with
// `FrontService/WhoseAddress` is told at the terminal what it is, and a
// customer's, which is refused the method, is told nothing of it.
func TestAKeyThatAsksWhoseAnAddressIsIsToldSo(t *testing.T) {
	x := require.New(t)
	method := []string{app.FrontService_WhoseAddress_FullMethodName}

	v := cmd.Widest(keys.PrefixDeployment, method)
	x.Contains(v, "every customer's")
	x.Contains(v, "where another works")
	x.Empty(cmd.Widest(keys.PrefixTenant, method))
}
