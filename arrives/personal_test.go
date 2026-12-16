package arrives

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/idptest"
	rstr "github.com/lesomnus/roster/rstr"
)

// TestGoogleSaysWhoseAccountItIsAndNobodyElseDoes: at Google's issuer, a token
// with no `hd` is a personal account, and one with an `hd` -- whatever domain
// it names -- is an organisation's. At any other issuer `hd` is nothing, in
// both directions: a token without it is not called personal, and one with it
// is not read.
func TestGoogleSaysWhoseAccountItIsAndNobodyElseDoes(t *testing.T) {
	ctx := t.Context()
	tenant := pdid.New(1)

	arrive := func(t *testing.T, google bool, claims map[string]any) Caller {
		t.Helper()
		idp := idptest.New(t, "app")
		idp.Subject = "erin-at-the-provider"
		idp.Claims = claims
		p := onThisMachine(t, &roster{
			connection: rstr.Connection_builder{Name: "example", Issuer: idp.URL, ClientId: "app"}.Build(),
		})
		if google {
			// The fake, as Google's sign-in.
			p.Google = idp.URL
		}

		trip, err := p.Begin(ctx, tenant, "contoso", "example", "https://account.example", "the-state", false)
		require.NoError(t, err)
		who, err := p.Claim(ctx, trip, comesBack(t, trip))
		require.NoError(t, err)

		return who
	}
	at := func(hd any) map[string]any {
		v := map[string]any{"email": "erin@contoso.example", "email_verified": true}
		if hd != nil {
			v["hd"] = hd
		}

		return v
	}

	t.Run("at Google", func(t *testing.T) {
		x := require.New(t)
		x.True(arrive(t, true, at(nil)).Personal, "a token naming no organisation was taken for an organisation's")
		x.True(arrive(t, true, at("")).Personal, "an empty `hd` was taken for an organisation")
		x.False(arrive(t, true, at("contoso.example")).Personal)
		x.False(arrive(t, true, at("contoso-group.example")).Personal,
			"an organisation's account at its other domain was taken for a personal one")
	})

	t.Run("anywhere else", func(t *testing.T) {
		x := require.New(t)
		x.False(arrive(t, false, at(nil)).Personal, "a provider that says nothing of it was taken to say an account is personal")
		x.False(arrive(t, false, at("contoso.example")).Personal)

		// Nor is a claim of another issuer's the reason a sign-in fails.
		x.False(arrive(t, false, at(float64(7))).Personal)
	})
}

// TestAPersonalAccountIsNotADomainsUnderDomains: under `domains`, an arrival
// at a domain routed to the connection it came through is made a person when
// it is the organisation's account, and refused when it is a personal one --
// and the log says so, with the tenant, the provider, the subject and the
// domain, and not the address.
func TestAPersonalAccountIsNotADomainsUnderDomains(t *testing.T) {
	ctx := t.Context()

	said := &bytes.Buffer{}
	was := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(said, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })

	who := Caller{
		Tenant: pdid.New(1), TenantAlias: "contoso", Provider: "google", Subject: "subject-4417",
		Email: "hana.kim@contoso.example", Verified: true, Name: "Hana Kim",
	}

	t.Run("the organisation's account is made", func(t *testing.T) {
		x := require.New(t)
		r := &roster{}
		_, err := Domains()(ctx, WithFront(r, routesTo("google")), who)
		x.NoError(err)
		x.Len(r.added, 1)
	})

	t.Run("a personal one at the same address is not", func(t *testing.T) {
		x := require.New(t)
		said.Reset()
		r := &roster{}
		personal := who
		personal.Personal = true
		_, err := Domains()(ctx, WithFront(r, routesTo("google")), personal)
		x.True(errors.Is(err, ErrUninvited), "%v", err)
		x.Empty(r.added, "a personal account was made one of the organisation's people")

		line := said.String()
		x.Contains(line, "personal account", "%s", line)
		for _, v := range []string{"contoso", "google", "subject-4417", "contoso.example"} {
			x.Contains(line, v, "%s", line)
		}
		x.NotContains(line, "hana.kim@", "the log names the address: %s", line)
	})

	t.Run("and where the domain would not have admitted them anyway, nothing is said", func(t *testing.T) {
		x := require.New(t)
		said.Reset()
		personal := who
		personal.Personal = true
		_, err := Domains()(ctx, WithFront(&roster{}, routesTo("entra")), personal)
		x.True(errors.Is(err, ErrUninvited), "%v", err)
		x.Empty(said.String())
	})
}

// routesTo is a `FrontService` whose every address routes to one connection.
func routesTo(connection string) rstr.FrontServiceClient { return routes{to: connection} }

type routes struct {
	rstr.FrontServiceClient
	to string
}

func (r routes) WhereFrom(context.Context, *rstr.FrontWhereFromRequest, ...grpc.CallOption) (*rstr.FrontWhereFromResponse, error) {
	return rstr.FrontWhereFromResponse_builder{Provider: r.to}.Build(), nil
}
