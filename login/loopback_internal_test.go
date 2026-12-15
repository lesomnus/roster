package login

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	rstr "github.com/lesomnus/roster/rstr"
)

// TestWhatALoopbackRedirectIs: `http`, the IP literal `127.0.0.1` or `[::1]`,
// any port and any path -- RFC 8252 §7.3's -- and nothing else.
//
// Not `localhost`, which RFC 8252 §8.3 tells a native app not to use and which
// is a name a tenant can claim; and not `https`, which no command line can
// answer on the loopback interface with a certificate a browser takes.
func TestWhatALoopbackRedirectIs(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://127.0.0.1:53117/callback": true,
		"http://127.0.0.1/callback":       true,
		"http://127.0.0.1":                true,
		"http://[::1]:53117/callback":     true,
		"http://[::1]/":                   true,
		"HTTP://127.0.0.1:8000/x?y=z":     true,

		"https://127.0.0.1:53117/callback":  false,
		"http://localhost:53117/callback":   false,
		"http://127.0.0.2:53117/callback":   false,
		"http://[::ffff:127.0.0.1]:1/cb":    false,
		"http://contoso.app.test/callback":  false,
		"https://contoso.app.test/callback": false,
		"http://127.0.0.1.example/callback": false,
		"com.example.app:/callback":         false,
		"":                                  false,
	} {
		require.Equal(t, want, loopback(raw), raw)
	}
}

// names is roster's answer to whose a name is: the tenant by name, `NotFound`
// for any other, and `failing` answered as an error of roster's own.
type names struct {
	rstr.FrontServiceClient
	tenants map[string]string
	failing string
	asked   []string
}

func (n *names) WhoseHost(_ context.Context, in *rstr.FrontWhoseHostRequest, _ ...grpc.CallOption) (*rstr.FrontWhoseHostResponse, error) {
	n.asked = append(n.asked, in.GetHost())
	if in.GetHost() == n.failing {
		return nil, status.Error(codes.Unavailable, "roster is not answering")
	}
	t, ok := n.tenants[in.GetHost()]
	if !ok {
		return nil, status.Error(codes.NotFound, "Host not found")
	}

	return rstr.FrontWhoseHostResponse_builder{Tenant: []byte(t)}.Build(), nil
}

// theNames are the names of [registrationOf]'s deployment: contoso's two and
// fabrikam's one.
func theNames() *names {
	return &names{tenants: map[string]string{
		"contoso.app.test":  "contoso",
		"acme.loft.test":    "contoso",
		"fabrikam.app.test": "fabrikam",
	}}
}

// registrationOf is a Hydra that answers one client's registration, and no
// challenge: what `arrivedAt` falls back to, over [theNames].
func registrationOf(t *testing.T, redirects ...string) *App {
	t.Helper()

	return registrationAnswered(t, theNames(), redirects...)
}

func registrationAnswered(t *testing.T, n *names, redirects ...string) *App {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"client_id": "cli", "redirect_uris": redirects})
	}))
	t.Cleanup(srv.Close)

	return &App{admin: admin{base: srv.URL, client: srv.Client()}, front: n}
}

// TestALoopbackAddressIsNeverATenantsHost: what `arrivedAt` reads a flow's
// tenant from, with loopback addresses in the request and the registration.
//
// The loopback redirect was answered as the name `127.0.0.1`, which no tenant
// answers at; and a registration with one beside the tenant's host was two
// hosts, refused. A client with nothing but loopback addresses is refused
// saying that they name no tenant and what to register beside them.
func TestALoopbackAddressIsNeverATenantsHost(t *testing.T) {
	const asked = "https://issuer.test/oauth2/auth?client_id=cli&redirect_uri=http%3A%2F%2F127.0.0.1%3A53117%2Fcallback"

	t.Run("beside one tenant's host", func(t *testing.T) {
		a := registrationOf(t, "http://127.0.0.1/callback", "https://contoso.app.test/callback", "http://[::1]/callback")
		name, err := a.arrivedAt(t.Context(), asked, "cli")
		require.NoError(t, err)
		require.Equal(t, "contoso.app.test", name)
	})

	t.Run("alone", func(t *testing.T) {
		a := registrationOf(t, "http://127.0.0.1/callback", "http://[::1]/callback")
		_, err := a.arrivedAt(t.Context(), asked, "cli")
		require.ErrorContains(t, err, "a loopback address names no tenant")
		require.ErrorContains(t, err, "register a redirect at the tenant's own host beside them")
		require.ErrorContains(t, err, "roster login doctor")
	})

	t.Run("beside two tenants' hosts", func(t *testing.T) {
		a := registrationOf(t, "http://127.0.0.1/callback", "https://contoso.app.test/callback", "https://fabrikam.app.test/callback")
		_, err := a.arrivedAt(t.Context(), asked, "cli")
		require.ErrorContains(t, err, "contoso.app.test and fabrikam.app.test")
		require.ErrorContains(t, err, "two tenants'")
		require.ErrorContains(t, err, "two answers")
	})
}

// TestARegistrationIsAboutTheOneTenantItsNamesAre: the registration answers a
// flow that named no redirect of its own by **tenants**, as `roster login
// doctor` counts them, and not by hosts. A client of a product served at a name
// per tenant (`login.callbacks`) lists several names of one tenant, and keeps
// one a tenant let go of: neither is a second answer. Two tenants' names are,
// and roster not answering is an error rather than a name nobody has.
func TestARegistrationIsAboutTheOneTenantItsNamesAre(t *testing.T) {
	const asked = "https://issuer.test/oauth2/auth?client_id=cli&redirect_uri=http%3A%2F%2F127.0.0.1%3A53117%2Fcallback"

	t.Run("two names of one tenant", func(t *testing.T) {
		a := registrationOf(t, "http://127.0.0.1/callback", "https://contoso.app.test/callback", "https://acme.loft.test/callback")
		name, err := a.arrivedAt(t.Context(), asked, "cli")
		require.NoError(t, err)
		require.Equal(t, "contoso.app.test", name, "the first a tenant has")
	})

	t.Run("a name nobody has beside a tenant's", func(t *testing.T) {
		a := registrationOf(t, "http://127.0.0.1/callback", "https://gone.loft.test/callback", "https://acme.loft.test/callback")
		name, err := a.arrivedAt(t.Context(), asked, "cli")
		require.NoError(t, err)
		require.Equal(t, "acme.loft.test", name)
	})

	t.Run("names nobody has", func(t *testing.T) {
		a := registrationOf(t, "http://127.0.0.1/callback", "https://gone.loft.test/callback")
		_, err := a.arrivedAt(t.Context(), asked, "cli")
		require.ErrorContains(t, err, "no tenant answers at any of its redirects")
	})

	t.Run("two tenants' after one of nobody's", func(t *testing.T) {
		n := theNames()
		a := registrationAnswered(t, n, "https://gone.loft.test/callback", "https://acme.loft.test/callback",
			"https://fabrikam.app.test/callback", "https://contoso.app.test/callback")
		_, err := a.arrivedAt(t.Context(), asked, "cli")
		require.ErrorContains(t, err, "acme.loft.test and fabrikam.app.test")
		require.ErrorContains(t, err, "two tenants'")
		require.Equal(t, []string{"gone.loft.test", "acme.loft.test", "fabrikam.app.test"}, n.asked, "asked on past the second tenant")
	})

	t.Run("roster not answering", func(t *testing.T) {
		n := theNames()
		n.failing = "gone.loft.test"
		a := registrationAnswered(t, n, "https://gone.loft.test/callback", "https://acme.loft.test/callback")
		_, err := a.arrivedAt(t.Context(), asked, "cli")
		require.Error(t, err, "a roster that did not answer was read as a name nobody has")
		require.Equal(t, codes.Unavailable, status.Code(errors.Unwrap(err)))
	})
}
