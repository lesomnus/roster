package login_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/roster/login"
	"github.com/stretchr/testify/require"
)

// A Hydra with nothing in it but clients, which is all `Doctor` reads.
func clients(t *testing.T, have map[string]map[string]any) string {
	t.Helper()

	m := http.NewServeMux()
	m.HandleFunc("GET /admin/clients", func(w http.ResponseWriter, r *http.Request) {
		out := []map[string]any{}
		for _, v := range have {
			out = append(out, v)
		}
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	m.HandleFunc("GET /admin/clients/{id}", func(w http.ResponseWriter, r *http.Request) {
		v, ok := have[r.PathValue("id")]
		if !ok {
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)

			return
		}
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	})

	s := httptest.NewServer(m)
	t.Cleanup(s.Close)

	return s.URL
}

// good is a client registered the way this stack needs, which is the shape
// every case below breaks one field of.
func good() map[string]any {
	return map[string]any{
		"client_id":                  "app",
		"client_name":                "app",
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"scope":                      "openid offline offline_access profile email",
		"redirect_uris":              []string{"https://app.test/callback"},
		"post_logout_redirect_uris":  []string{"https://app.test"},
		"token_endpoint_auth_method": login.AuthMethod,
	}
}

// TestDoctorPassesAClientRegisteredTheWayThisStackNeeds, which is the case that
// has to be silent or none of the others are worth anything.
func TestDoctorPassesAClientRegisteredTheWayThisStackNeeds(t *testing.T) {
	x := require.New(t)

	at := clients(t, map[string]map[string]any{"app": good()})
	found, err := login.Doctor(context.Background(), at, "", nil, at_(t, "app.test", "contoso"))
	x.NoError(err)
	x.Empty(found)
}

// TestDoctorPassesAPublicClient, a page that signs people in with PKCE.
//
// It has no secret to send in any header, so `none` is its registration rather
// than a mistake -- and the first cut of the check refused it as broken, which
// failed a deployment's sync for the one shape a browser app can take.
func TestDoctorPassesAPublicClient(t *testing.T) {
	x := require.New(t)

	page := good()
	page["token_endpoint_auth_method"] = login.PublicAuthMethod
	page["grant_types"] = []string{"authorization_code"}
	page["scope"] = "openid profile email"

	at := clients(t, map[string]map[string]any{"app": page})
	found, err := login.Doctor(context.Background(), at, "", nil, at_(t, "app.test", "contoso"))
	x.NoError(err)
	x.Empty(found)
}

// TestDoctorAsksNoTerminalWhereItComesBackAfterSigningOut: a public client with a
// loopback callback is a terminal's, and it has no `post_logout_redirect_uris`
// to register. It signs out by revoking its refresh token, and no browser comes
// back to it -- so the finding said of every other client with the code grant
// is advice about a URL nothing will ever redirect to.
func TestDoctorAsksNoTerminalWhereItComesBackAfterSigningOut(t *testing.T) {
	x := require.New(t)

	cli := good()
	cli["client_id"] = "cli"
	cli["token_endpoint_auth_method"] = login.PublicAuthMethod
	cli["grant_types"] = []string{"authorization_code", login.DeviceGrant, "refresh_token"}
	cli["redirect_uris"] = []string{"https://app.test/callback", "http://127.0.0.1/callback", "http://[::1]/callback"}
	delete(cli, "post_logout_redirect_uris")

	at := clients(t, map[string]map[string]any{"cli": cli})
	found, err := login.Doctor(context.Background(), at, "", nil, at_(t, "app.test", "contoso"))
	x.NoError(err)
	x.Empty(found, "a terminal was asked where it comes back after signing out: %+v", found)
}

// Start with the registrations the deployment ships. Break one field at
// a time to separate a missing grant from the two spellings of the scope.
func TestDoctorChecksTerminalRefresh(t *testing.T) {
	shipped := func(t *testing.T, name string) map[string]any {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "deploy", "clients", name+".json"))
		require.NoError(t, err)
		var v map[string]any
		require.NoError(t, json.Unmarshal(data, &v))
		require.Equal(t, name, v["client_id"])

		return v
	}
	whose := at_(t, "roster-product.roster.svc.cluster.local", "contoso")
	t.Run("as shipped", func(t *testing.T) {
		at := clients(t, map[string]map[string]any{"cli": shipped(t, "cli"), "product": shipped(t, "product")})
		found, err := login.Doctor(t.Context(), at, "", nil, whose)
		require.NoError(t, err)
		require.Empty(t, found)
	})

	for _, tc := range []struct {
		name   string
		change map[string]any
		how    login.Severity
		says   string
		costs  string
	}{
		{"no refresh grant", map[string]any{"grant_types": []string{"authorization_code", login.DeviceGrant}},
			login.Fragile, "grant_types does not carry refresh_token", "sign in again"},
		{"offline only", map[string]any{"scope": "openid offline profile email"},
			login.Broken, "lacks offline_access", "invalid_scope"},
		{"offline_access only", map[string]any{"scope": "openid offline_access profile email"},
			login.Fragile, "lacks offline", "invalid_scope"},
		{"neither scope", map[string]any{"scope": "openid profile email"},
			login.Fragile, "neither offline nor offline_access", "sign in again"},
		{"a prefix is not a scope", map[string]any{"scope": "openid offline_access_extra profile email"},
			login.Fragile, "neither offline nor offline_access", "sign in again"},
		// A loopback client with only the code grant is still a terminal.
		// With both fields wrong, the missing grant alone explains the cost.
		{"no grant or scopes", map[string]any{"grant_types": []string{"authorization_code"}, "scope": "openid"},
			login.Fragile, "grant_types does not carry refresh_token", "sign in again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			v := shipped(t, "cli")
			maps.Copy(v, tc.change)
			at := clients(t, map[string]map[string]any{"cli": v})
			found, err := login.Doctor(t.Context(), at, "", nil, whose)
			x.NoError(err)
			x.Len(found, 1)
			x.Equal("cli", found[0].About)
			x.Equal(tc.how, found[0].Severity)
			x.Contains(found[0].What, tc.says)
			x.Contains(found[0].Costs, tc.costs)
		})
	}
}

// TestDoctorFindsWhatCostAnHourEach: one case per defect a person found in a
// browser. Each of these was a deployment nobody could sign in to, or a
// sign-out that ended somewhere it should not, and each was invisible to every
// other gate this repository has.
func TestDoctorFindsWhatCostAnHourEach(t *testing.T) {
	for _, tc := range []struct {
		name   string
		break_ func(map[string]any)
		how    login.Severity
		says   string
	}{
		{
			// The one that stopped every sign-in: registered for the body,
			// while every relying party here sends the header.
			name:   "the wrong token_endpoint_auth_method",
			break_: func(v map[string]any) { v["token_endpoint_auth_method"] = "client_secret_post" },
			how:    login.Broken,
			says:   "client_secret_post",
		},
		{
			name:   "no token_endpoint_auth_method at all",
			break_: func(v map[string]any) { delete(v, "token_endpoint_auth_method") },
			how:    login.Broken,
			says:   "names no token_endpoint_auth_method",
		},
		{
			// The one that ended a sign-out on the issuer's error page.
			name:   "no post_logout_redirect_uris",
			break_: func(v map[string]any) { delete(v, "post_logout_redirect_uris") },
			how:    login.Fragile,
			says:   "post_logout_redirect_uris",
		},
		{
			name:   "no redirect_uris",
			break_: func(v map[string]any) { delete(v, "redirect_uris") },
			how:    login.Broken,
			says:   "redirect_uris",
		},
		{
			name:   "no openid in the scope",
			break_: func(v map[string]any) { v["scope"] = "profile email" },
			how:    login.Broken,
			says:   "openid",
		},
		{
			name:   "no authorization_code",
			break_: func(v map[string]any) { v["grant_types"] = []string{"refresh_token"} },
			how:    login.Broken,
			says:   "authorization_code",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)

			v := good()
			tc.break_(v)

			at := clients(t, map[string]map[string]any{"app": v})
			found, err := login.Doctor(context.Background(), at, "", nil, at_(t, "app.test", "contoso"))
			x.NoError(err)
			x.Len(found, 1)
			x.Equal(tc.how, found[0].Severity)
			x.Contains(found[0].What, tc.says)
			x.NotEmpty(found[0].Costs, "a finding that cannot say what it costs is a preference")
		})
	}
}

// TestDoctorKnowsWhichDirectionCosts: the two ways a client and this app's
// configuration can disagree, and only one of them refuses anybody.
//
// TestDoctorKnowsWhichDirectionCosts, in the shape #36 left it.
//
// It used to be a pair about `login.clients`: a client named here that Hydra has
// never heard of is harmless (no flow can be raised for it), and a client Hydra
// holds that nothing here claims is broken (every flow for it reaches a page
// saying the login is not working). The list is gone, so the second half is
// asked of roster's rows instead -- does any redirect of this client resolve to
// a tenant. Resolving to several is not that direction: it is one product
// serving them, which is said and does not fail a run, unless the client has a
// flow that names no redirect.
func TestDoctorKnowsWhichDirectionCosts(t *testing.T) {
	t.Run("a redirect no tenant answers at", func(t *testing.T) {
		x := require.New(t)

		at := clients(t, map[string]map[string]any{"app": good()})

		// A resolver that claims a different name, so `app.test` is nobody's.
		found, err := login.Doctor(context.Background(), at, "", nil, at_(t, "elsewhere.test", "contoso"))
		x.NoError(err)
		x.Len(found, 1)
		x.Equal(login.Broken, found[0].Severity)
		x.Equal("app", found[0].About)
		x.Contains(found[0].What, "no tenant answers at any of its redirect_uris")
	})

	// One client of several tenants, which is what reading the tenant off the
	// redirect is for: one product serving a hundred tenants is one client
	// (`login/at.go`). It was reported **Broken**, which fails a run, for the
	// registration the design asks for. Nothing about it stops anybody signing
	// in, so it is said and the run passes -- with what it leaves to the
	// product, because a token names no tenant.
	t.Run("and redirects of two tenants are one product serving both", func(t *testing.T) {
		x := require.New(t)

		both := good()
		both["redirect_uris"] = []string{"https://app.test/callback", "https://other.test/callback"}

		at := clients(t, map[string]map[string]any{"app": both})
		found, err := login.Doctor(context.Background(), at, "", nil, twoTenants)
		x.NoError(err)
		x.Len(found, 1)
		x.Equal(login.Fragile, found[0].Severity, "a client of several tenants was reported as one nobody can sign in through")
		x.Equal("app", found[0].About)
		x.Contains(found[0].What, "contoso and fabrikam")

		// What is true of it: a flow is about the tenant whose redirect it
		// named, and telling tenants apart is the product's, by that redirect.
		x.Contains(found[0].Costs, "the tenant whose redirect it named")
		x.Contains(found[0].Costs, "a token says nothing of the tenant")
	})

	// Except where a flow names no redirect. A device flow carries none, so
	// which tenant it is about is read off the client's registration
	// (`login/device.go`) -- and of two tenants' redirects that has two
	// answers, which the app refuses rather than picks between. That one does
	// stop somebody, with a code in their hand.
	t.Run("but not where the client can do the device grant", func(t *testing.T) {
		x := require.New(t)

		both := good()
		both["redirect_uris"] = []string{"https://app.test/callback", "https://other.test/callback"}
		both["grant_types"] = []string{"authorization_code", "refresh_token", login.DeviceGrant}

		at := clients(t, map[string]map[string]any{"app": both})
		found, err := login.Doctor(context.Background(), at, "", nil, twoTenants)
		x.NoError(err)
		x.Len(found, 1)
		x.Equal(login.Broken, found[0].Severity)
		x.Contains(found[0].What, "device grant")
		x.Contains(found[0].What, "contoso and fabrikam")
		x.Contains(found[0].Costs, "names no redirect")
	})

	t.Run("and a run that could not ask says so", func(t *testing.T) {
		x := require.New(t)

		at := clients(t, map[string]map[string]any{"app": good()})
		found, err := login.Doctor(context.Background(), at, "", nil, nil)
		x.NoError(err)
		x.Len(found, 1)
		x.Equal(login.Fragile, found[0].Severity, "a check that was skipped is not a check that passed")
		x.Contains(found[0].What, "not asked")
	})
}

// at_ is a resolver that claims one name for one tenant, which is what `good()`
// registers a redirect on.
func at_(t *testing.T, name, alias string) login.Whose {
	t.Helper()

	return func(_ context.Context, host string) (string, error) {
		if host == name {
			return alias, nil
		}

		return "", errNobody
	}
}

// errNobody is what a resolver answers for a name nothing claims, which is what
// `FrontService.WhoseHost` answers with `NotFound`.
var errNobody = errors.New("no tenant answers at that name")

// twoTenants is a resolver for a product two tenants are served by: contoso at
// `app.test`, fabrikam at `other.test`.
func twoTenants(_ context.Context, host string) (string, error) {
	switch host {
	case "app.test":
		return "contoso", nil
	case "other.test":
		return "fabrikam", nil
	}

	return "", errNobody
}

// TestDoctorPutsWhatIsBrokenFirst, because a deployment reads the first line.
func TestDoctorPutsWhatIsBrokenFirst(t *testing.T) {
	x := require.New(t)

	v := good()
	delete(v, "post_logout_redirect_uris")
	v["token_endpoint_auth_method"] = "client_secret_post"

	at := clients(t, map[string]map[string]any{"app": v})
	found, err := login.Doctor(context.Background(), at, "", nil, at_(t, "app.test", "contoso"))
	x.NoError(err)
	x.Len(found, 2)
	x.Equal(login.Broken, found[0].Severity)
	x.Equal(login.Fragile, found[1].Severity)
}

// hydra is one whose settings can be varied, for the half of `Doctor` that is
// about what Hydra was **told**. Those settings are not on any API, so what is
// faked here is what Hydra *does*: where it sends a browser.
type issuer struct {
	endSession bool
	methods    []string
	afterOut   string // where an end-session with no session lands
	toForm     string // where an authorize lands

	// What Hydra refuses before it decides where to send a browser, which it
	// answers at the client's own redirect: a flow with no PKCE challenge
	// where it enforces PKCE, and a code flow for a client in `refuses` -- one
	// registered for the device grant alone.
	pkce    bool
	refuses []string
}

func serving(t *testing.T, v issuer) string {
	t.Helper()

	m := http.NewServeMux()
	m.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		doc := map[string]any{
			"issuer":                                "https://issuer.test",
			"token_endpoint_auth_methods_supported": v.methods,
		}
		if v.endSession {
			doc["end_session_endpoint"] = "http://" + r.Host + "/oauth2/sessions/logout"
		}
		w.Header().Set("content-type", "application/json")
		_ = json.NewEncoder(w).Encode(doc)
	})
	m.HandleFunc("GET /oauth2/sessions/logout", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, v.afterOut, http.StatusFound)
	})
	m.HandleFunc("GET /oauth2/auth", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if slices.Contains(v.refuses, q.Get("client_id")) ||
			(v.pkce && (q.Get("code_challenge") == "" || q.Get("code_challenge_method") != "S256")) {
			http.Redirect(w, r, q.Get("redirect_uri")+"?error=invalid_request", http.StatusFound)

			return
		}
		http.Redirect(w, r, v.toForm, http.StatusFound)
	})

	s := httptest.NewServer(m)
	t.Cleanup(s.Close)

	return s.URL
}

func well() issuer {
	return issuer{
		endSession: true,
		methods:    []string{"client_secret_post", login.AuthMethod, "none"},
		afterOut:   "https://login.test/signed-out",
		toForm:     "https://login.test/login?login_challenge=x",
	}
}

// TestDoctorAsksHydraToDoTheThingsItsSettingsDecide: what Hydra was configured
// with is on the other side of a network, in a file and some environment
// variables, and on no API at all. What is answerable is what it **does**.
func TestDoctorAsksHydraToDoTheThingsItsSettingsDecide(t *testing.T) {
	for _, tc := range []struct {
		name string
		with func(*issuer)
		how  login.Severity
		says string
	}{
		{
			// The one that made a successful sign-out read as a broken
			// deployment: Hydra's own fallback page tells whoever clicked the
			// button to contact an administrator.
			name: "urls.post_logout_redirect unset",
			with: func(v *issuer) { v.afterOut = "https://issuer.test/oauth2/fallbacks/logout/callback" },
			how:  login.Broken,
			says: "urls.post_logout_redirect",
		},
		{
			name: "urls.login unset",
			with: func(v *issuer) { v.toForm = "https://issuer.test/oauth2/fallbacks/error?error=x" },
			how:  login.Broken,
			says: "urls.login",
		},
		{
			name: "no end_session_endpoint",
			with: func(v *issuer) { v.endSession = false },
			how:  login.Broken,
			says: "end_session_endpoint",
		},
		{
			// The registration and the issuer have to agree, and a client can
			// be registered for a method the issuer does not offer.
			name: "the issuer does not offer the method every app here sends",
			with: func(v *issuer) { v.methods = []string{"client_secret_post"} },
			how:  login.Broken,
			says: login.AuthMethod,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)

			v := well()
			tc.with(&v)

			at := clients(t, map[string]map[string]any{"app": good()})
			found, err := login.Doctor(context.Background(), at, serving(t, v), nil, at_(t, "app.test", "contoso"))
			x.NoError(err)
			x.Len(found, 1)
			x.Equal(tc.how, found[0].Severity)
			x.Contains(found[0].What, tc.says)
			x.Empty(found[0].About, "a finding about the deployment names no client")
		})
	}

	t.Run("all of it as it should be", func(t *testing.T) {
		x := require.New(t)

		at := clients(t, map[string]map[string]any{"app": good()})
		found, err := login.Doctor(context.Background(), at, serving(t, well()), nil, at_(t, "app.test", "contoso"))
		x.NoError(err)
		x.Empty(found)
	})
}

// TestDoctorSaysWhenItCouldNotLook, which is the difference between a check and
// a check that passes for the wrong reason.
//
// The public endpoints are derived from the admin address unless a deployment
// says otherwise, and a derivation can be wrong. Silence there would be a green
// run that asked nothing.
func TestDoctorSaysWhenItCouldNotLook(t *testing.T) {
	x := require.New(t)

	at := clients(t, map[string]map[string]any{"app": good()})
	found, err := login.Doctor(context.Background(), at, "http://127.0.0.1:1", nil, at_(t, "app.test", "contoso"))
	x.NoError(err)
	x.Len(found, 1)
	x.Equal(login.Fragile, found[0].Severity)
	x.Contains(found[0].What, "did not answer")
	x.Contains(found[0].Costs, "--public")
}

// silent is a Hydra that takes a connection and a question and answers nothing:
// a pod still starting behind a Service that already routes to it.
func silent(t *testing.T) string {
	t.Helper()

	return routed(t, map[string]http.HandlerFunc{"/": holds})
}

// holds answers nothing for as long as it is asked.
func holds(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }

// stalls sends its headers and the first byte of a body, and no more.
func stalls(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("content-type", "application/json")
	_, _ = io.WriteString(w, "[")
	_ = http.NewResponseController(w).Flush()
	<-r.Context().Done()
}

// discovers answers a discovery document whose end_session_endpoint is `end`,
// or `/end` of the server that is asked where that is empty.
func discovers(end string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		at := end
		if at == "" {
			at = "http://" + r.Host + "/end"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                "https://issuer.test",
			"end_session_endpoint":                  at,
			"token_endpoint_auth_methods_supported": []string{login.AuthMethod},
		})
	}
}

// routed is a server of these routes alone.
func routed(t *testing.T, routes map[string]http.HandlerFunc) string {
	t.Helper()

	m := http.NewServeMux()
	for at, h := range routes {
		m.HandleFunc(at, h)
	}
	s := httptest.NewServer(m)
	t.Cleanup(s.Close)

	return s.URL
}

// impatient is a context that outlasts the clock one question to Hydra has, and
// a check that what was asked under it did not need to: about ten seconds, and
// not the twenty-five the context has.
func impatient(t *testing.T) (context.Context, func()) {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	t.Cleanup(cancel)
	began := time.Now()

	return ctx, func() {
		t.Helper()
		require.Less(t, time.Since(began), 20*time.Second, "a Hydra that says nothing was waited for")
	}
}

// TestDoctorWaitsForNoHydraThatSaysNothing, on either of its ports. It asked
// with no clock, so the check Job of a deployment neither passed nor failed for
// as long as the connection stayed open (#935).
func TestDoctorWaitsForNoHydraThatSaysNothing(t *testing.T) {
	t.Run("the admin port", func(t *testing.T) {
		t.Parallel()
		x := require.New(t)

		at := silent(t)
		ctx, soon := impatient(t)
		_, err := login.Doctor(ctx, at, "", nil, at_(t, "app.test", "contoso"))
		soon()
		x.ErrorContains(err, at)
	})

	t.Run("the public port", func(t *testing.T) {
		t.Parallel()
		x := require.New(t)

		at, public := clients(t, map[string]map[string]any{"app": good()}), silent(t)
		ctx, soon := impatient(t)
		found, err := login.Doctor(ctx, at, public, nil, at_(t, "app.test", "contoso"))
		soon()
		x.NoError(err)
		x.Len(found, 1)
		x.Equal(login.Fragile, found[0].Severity)
		x.Contains(found[0].What, "did not answer at "+public)
	})

	// Here and not beside `DoctorCallbacks`'s other tests, so that the three
	// wait together.
	t.Run("the admin port, asked about callbacks", func(t *testing.T) {
		t.Parallel()
		x := require.New(t)

		at := silent(t)
		ctx, soon := impatient(t)
		_, err := login.DoctorCallbacks(ctx, at, nil, []login.Callback{{Client: "loft"}}, nil)
		soon()
		x.ErrorContains(err, at)
	})

	// An answer that begins and does not end is not one: the clock is on the
	// whole of it.
	for _, tc := range []struct {
		name string
		list http.HandlerFunc
		says string
	}{
		{"the admin port, half way through its clients", stalls, "GET clients:"},
		{"the admin port, half way through one client", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `[{"client_id":"app"}]`)
		}, "GET clients/app:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := require.New(t)

			at := routed(t, map[string]http.HandlerFunc{"GET /admin/clients": tc.list, "GET /admin/clients/{id}": stalls})
			ctx, soon := impatient(t)
			_, err := login.Doctor(ctx, at, "", nil, at_(t, "app.test", "contoso"))
			soon()
			x.ErrorContains(err, tc.says)
		})
	}

	// A probe that could not be made is a setting nobody read, and is said. It
	// was passed by, so a run that had asked neither was a clean one.
	const discovery, end, auth = "GET /.well-known/openid-configuration", "GET /end", "GET /oauth2/auth"
	onward := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://login.test/login", http.StatusFound)
	}
	for _, tc := range []struct {
		name   string
		routes map[string]http.HandlerFunc
		says   string
	}{
		{"the public port, half way through its discovery document",
			map[string]http.HandlerFunc{discovery: stalls},
			"its public endpoints did not answer at "},
		{"the public port, asked to end a session",
			map[string]http.HandlerFunc{discovery: discovers(""), end: holds, auth: onward},
			"its end_session_endpoint did not answer at "},
		{"the public port, asked to start a flow",
			map[string]http.HandlerFunc{discovery: discovers(""), end: onward, auth: holds},
			"its authorization endpoint did not answer at "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			x := require.New(t)

			at, public := clients(t, map[string]map[string]any{"app": good()}), routed(t, tc.routes)
			ctx, soon := impatient(t)
			found, err := login.Doctor(ctx, at, public, nil, at_(t, "app.test", "contoso"))
			soon()
			x.NoError(err)
			x.Len(found, 1, "%v", found)
			x.Equal(login.Fragile, found[0].Severity)
			x.Contains(found[0].What, tc.says+public)
		})
	}

	// Whatever it failed with: nobody is listening here, and nothing is waited
	// for.
	t.Run("a probe that is refused", func(t *testing.T) {
		t.Parallel()
		x := require.New(t)

		l, err := net.Listen("tcp", "127.0.0.1:0")
		x.NoError(err)
		gone := "http://" + l.Addr().String() + "/end"
		x.NoError(l.Close())

		at := clients(t, map[string]map[string]any{"app": good()})
		public := routed(t, map[string]http.HandlerFunc{discovery: discovers(gone), auth: onward})
		began := time.Now()
		found, err := login.Doctor(t.Context(), at, public, nil, at_(t, "app.test", "contoso"))
		x.Less(time.Since(began), 5*time.Second)
		x.NoError(err)
		x.Len(found, 1, "%v", found)
		x.Equal(login.Fragile, found[0].Severity)
		x.Contains(found[0].What, "its end_session_endpoint did not answer at "+gone)
	})
}

// device is a client with no browser, registered the way one has to be.
//
// Three fields differ from [good] and each is the device grant rather than a
// mistake: the grant type is RFC 8628's, there is no `authorization_code` beside
// it, the auth method is `none` because a binary somebody installed cannot hold a
// client secret, and there is no `post_logout_redirect_uris` because a device has
// no browser session to end.
//
// `redirect_uris` stays, and it is the one worth reading: a device flow never
// sends a browser anywhere, so this is registered for nothing but saying which
// tenant it belongs to. `login/device.go` says why that is the cost rather than
// the bug.
func device() map[string]any {
	return map[string]any{
		"client_id":                  "app",
		"client_name":                "the one with no browser",
		"grant_types":                []string{login.DeviceGrant, "refresh_token"},
		"response_types":             []string{"code"},
		"scope":                      "openid offline offline_access profile email",
		"redirect_uris":              []string{"https://app.test/callback"},
		"token_endpoint_auth_method": login.PublicAuthMethod,
	}
}

// TestDoctorPassesADeviceClient, and it is here because the checks were written
// before there was such a thing as one.
//
// A device client registered exactly as it should be would have been reported
// **Broken** for having no `authorization_code` and **Fragile** for having no
// `post_logout_redirect_uris` -- two loud rows about a correct registration, which
// is how a deployment learns to stop reading this.
func TestDoctorPassesADeviceClient(t *testing.T) {
	x := require.New(t)

	at := clients(t, map[string]map[string]any{"app": device()})
	found, err := login.Doctor(context.Background(), at, "", nil, at_(t, "app.test", "contoso"))
	x.NoError(err)
	x.Empty(found, "a correctly registered device client was reported: %+v", found)
}

// A device without the code grant needs no refresh token even if one of
// its registered redirects happens to be a loopback address.
func TestDoctorPassesADeviceWithoutRefresh(t *testing.T) {
	v := device()
	v["grant_types"] = []string{login.DeviceGrant}
	v["scope"] = "openid profile email"
	v["redirect_uris"] = []string{"https://app.test/callback", "http://127.0.0.1/callback"}

	at := clients(t, map[string]map[string]any{"app": v})
	found, err := login.Doctor(t.Context(), at, "", nil, at_(t, "app.test", "contoso"))
	require.NoError(t, err)
	require.Empty(t, found)
}

// TestADeviceClientWithNoRedirectIsToldWhyItNeedsOne.
//
// The same field as [good]'s case and a different sentence, because the reason is
// different and the wrong reason sends somebody looking for the wrong thing. An
// ordinary client needs a redirect because Hydra sends a browser to it. A device
// client never redirects and still needs one, because `login/at.go` reads which
// tenant a flow is about off the redirect and a device flow carries none -- so
// what a deployment sees without it is the right password being refused.
func TestADeviceClientWithNoRedirectIsToldWhyItNeedsOne(t *testing.T) {
	x := require.New(t)

	v := device()
	delete(v, "redirect_uris")

	at := clients(t, map[string]map[string]any{"app": v})
	found, err := login.Doctor(context.Background(), at, "", nil, at_(t, "app.test", "contoso"))
	x.NoError(err)
	x.Len(found, 1)
	x.Equal(login.Broken, found[0].Severity)
	x.Contains(found[0].What, "device grant")
	x.Contains(found[0].Costs, "which tenant",
		"the finding does not say why a client that never redirects needs a redirect")
}

// loopbackTenant is a resolver under which a loopback address is a tenant's
// name -- as `127.0.0.1` can be, a `Host` row being any name -- beside
// `app.test`'s, so that a check which asked about one would be seen to.
func loopbackTenant(_ context.Context, host string) (string, error) {
	switch host {
	case "app.test":
		return "contoso", nil
	case "127.0.0.1", "::1":
		return "fabrikam", nil
	}

	return "", errNobody
}

// TestDoctorCountsNoLoopbackAddressAsATenant: a command line's loopback
// redirect, beside a tenant's host, is that tenant's client and passes; and
// with nothing beside it, it is a client of nobody.
//
// The loopback address was asked about like any host, so a deployment with a
// `Host` row for `127.0.0.1` had the client reported as two tenants' -- and
// broken, with the device grant -- and one without it had a client of
// loopback addresses alone told only that no tenant answers at them. The Login
// App reads no tenant off a loopback address (`login/at.go`), and the check
// says what it does.
func TestDoctorCountsNoLoopbackAddressAsATenant(t *testing.T) {
	beside := []string{"http://127.0.0.1/callback", "https://app.test/callback", "http://[::1]/callback"}

	t.Run("beside one tenant's host", func(t *testing.T) {
		x := require.New(t)

		v := good()
		v["redirect_uris"] = beside

		at := clients(t, map[string]map[string]any{"app": v})
		found, err := login.Doctor(context.Background(), at, "", nil, loopbackTenant)
		x.NoError(err)
		x.Empty(found, "a loopback address was counted as a tenant: %+v", found)
	})

	t.Run("and with the device grant", func(t *testing.T) {
		x := require.New(t)

		v := good()
		v["redirect_uris"] = beside
		v["grant_types"] = []string{"authorization_code", "refresh_token", login.DeviceGrant}

		at := clients(t, map[string]map[string]any{"app": v})
		found, err := login.Doctor(context.Background(), at, "", nil, loopbackTenant)
		x.NoError(err)
		x.Empty(found, "a loopback address was counted as a tenant: %+v", found)
	})

	t.Run("alone", func(t *testing.T) {
		x := require.New(t)

		v := good()
		v["redirect_uris"] = []string{"http://127.0.0.1/callback", "http://[::1]/callback"}

		at := clients(t, map[string]map[string]any{"app": v})
		found, err := login.Doctor(context.Background(), at, "", nil, loopbackTenant)
		x.NoError(err)
		x.Len(found, 1)
		x.Equal(login.Broken, found[0].Severity)
		x.Equal("app", found[0].About)
		x.Contains(found[0].What, "no tenant answers at any of its redirect_uris")
		x.Contains(found[0].What, "a loopback address names none")
	})
}

// TestDoctorCountsTenantsAsTheLoginAppDoes: the table `arrivedAt` is held to
// (`TestARegistrationIsAboutTheOneTenantItsNamesAre`), given to the doctor, so
// that the two agree. A client with the device grant -- whose flows name no
// redirect -- registered at two names of one tenant, or at a name nobody has
// beside a tenant's, is one tenant's and passes; at two tenants' it is broken.
func TestDoctorCountsTenantsAsTheLoginAppDoes(t *testing.T) {
	whose := func(_ context.Context, host string) (string, error) {
		switch host {
		case "contoso.app.test", "acme.loft.test":
			return "contoso", nil
		case "fabrikam.app.test":
			return "fabrikam", nil
		}

		return "", errNobody
	}
	for what, c := range map[string]struct {
		redirects []string
		broken    bool
	}{
		"two names of one tenant":             {[]string{"https://contoso.app.test/callback", "https://acme.loft.test/callback"}, false},
		"a name nobody has beside a tenant's": {[]string{"https://gone.loft.test/callback", "https://acme.loft.test/callback"}, false},
		"two tenants'":                        {[]string{"https://acme.loft.test/callback", "https://fabrikam.app.test/callback"}, true},
	} {
		t.Run(what, func(t *testing.T) {
			x := require.New(t)

			v := good()
			v["redirect_uris"] = append([]string{"http://127.0.0.1/callback"}, c.redirects...)
			v["grant_types"] = []string{"authorization_code", "refresh_token", login.DeviceGrant}

			at := clients(t, map[string]map[string]any{"app": v})
			found, err := login.Doctor(context.Background(), at, "", nil, whose)
			x.NoError(err)
			if !c.broken {
				x.Empty(found, "%+v", found)

				return
			}
			x.Len(found, 1)
			x.Equal(login.Broken, found[0].Severity)
			x.Contains(found[0].What, "contoso and fabrikam")
		})
	}
}

// TestDoctorProbesUrlsLoginWithAClientHydraWillAnswer: where Hydra sends a
// browser to sign in is asked by starting a flow, and the flow was started
// for the first client by id that had a redirect, with no PKCE challenge. A
// public client under enforced PKCE, or one of the device grant alone, is
// refused by Hydra before it decides where to send anybody, at the client's
// own redirect -- so with such a client first a `urls.login` that pointed
// nowhere passed: answered nothing; right is Broken.
//
// The client is one with the `authorization_code` grant and a redirect, the
// flow carries an S256 challenge so that a public client and a deployment
// that enforces PKCE for every client are answered as a confidential one is,
// and where no client can start such a flow the check is said not to have
// been made rather than passed.
func TestDoctorProbesUrlsLoginWithAClientHydraWillAnswer(t *testing.T) {
	nowhere := func() issuer {
		v := well()
		v.toForm = "https://issuer.test/oauth2/fallbacks/error?error=x"
		v.refuses = []string{"a-device"}

		return v
	}
	public := func() map[string]any {
		v := good()
		v["client_id"] = "a-cli"
		v["token_endpoint_auth_method"] = login.PublicAuthMethod

		return v
	}
	aDevice := func() map[string]any {
		v := device()
		v["client_id"] = "a-device"

		return v
	}

	for _, tc := range []struct {
		name string
		have map[string]map[string]any
		pkce bool
	}{
		{"the first client is public, and PKCE is enforced", map[string]map[string]any{"a-cli": public()}, true},
		{"the first client is a device's", map[string]map[string]any{"a-device": aDevice(), "app": good()}, false},
		{"PKCE is enforced for every client", map[string]map[string]any{"app": good()}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)

			v := nowhere()
			v.pkce = tc.pkce
			found, err := login.Doctor(context.Background(), clients(t, tc.have), serving(t, v), nil, at_(t, "app.test", "contoso"))
			x.NoError(err)

			var said []string
			for _, f := range found {
				if f.About == "" {
					said = append(said, f.Severity.String()+" "+f.What)
				}
			}
			x.Equal([]string{"broken urls.login does not point at this app"}, said)
		})
	}

	t.Run("only a device client", func(t *testing.T) {
		x := require.New(t)

		v := well()
		v.refuses = []string{"a-device"}
		found, err := login.Doctor(context.Background(), clients(t, map[string]map[string]any{"a-device": aDevice()}),
			serving(t, v), nil, at_(t, "app.test", "contoso"))
		x.NoError(err)
		x.Len(found, 1, "%+v", found)
		x.Equal(login.Fragile, found[0].Severity)
		x.Empty(found[0].About)
		x.Contains(found[0].What, "urls.login")
		x.Contains(found[0].What, "not checked")
	})
}

// TestDoctorSaysWhatIsWrongWithACallbackOfANameEachWay: of `login.callbacks`,
// a client the issuer does not hold is broken; a name covered whose callback
// its client does not list is broken, since its people are refused by the
// issuer; and a callback of the entry's shape at a name no tenant has is
// fragile, since it does nothing and the Login App takes nothing away. A
// registration that lists what it should, and callbacks no entry shapes, say
// nothing.
func TestDoctorSaysWhatIsWrongWithACallbackOfANameEachWay(t *testing.T) {
	x := require.New(t)
	ctx := context.Background()

	served := good()
	served["client_id"] = "loft"
	served["redirect_uris"] = []string{
		"https://acme.loft.test/auth/callback",
		"https://gone.loft.test/auth/callback",
		"https://loft.test/by-hand",
	}
	served["post_logout_redirect_uris"] = []string{"https://acme.loft.test/", "https://beta.loft.test/"}
	at := clients(t, map[string]map[string]any{"loft": served})
	cs := []login.Callback{
		{Client: "loft", Names: []string{"*.loft.test"}, Redirects: []string{"https://{name}/auth/callback"}, AfterLogout: []string{"https://{name}/"}},
		{Client: "nowhere", Names: []string{"*.nowhere.test"}, Redirects: []string{"https://{name}/cb"}},
	}

	found, err := login.DoctorCallbacks(ctx, at, nil, cs, []string{"acme.loft.test", "beta.loft.test", "contoso.app.test"})
	x.NoError(err)

	said := func(s login.Severity, about, what string) bool {
		return slices.ContainsFunc(found, func(f login.Finding) bool {
			return f.Severity == s && f.About == about && strings.Contains(f.What, what)
		})
	}
	x.True(said(login.Broken, "nowhere", "hydra has no such client"), "%v", found)
	x.True(said(login.Broken, "loft", "https://beta.loft.test/auth/callback"), "a name covered and not listed: %v", found)
	x.True(said(login.Fragile, "loft", "https://gone.loft.test/auth/callback"), "a callback at a name nobody has: %v", found)
	x.Len(found, 3, "%v", found)

	t.Run("and nothing of a registration that lists what it should", func(t *testing.T) {
		x := require.New(t)
		clean := good()
		clean["client_id"] = "loft"
		clean["redirect_uris"] = []string{"https://acme.loft.test/auth/callback", "https://loft.test/by-hand"}
		clean["post_logout_redirect_uris"] = []string{"https://acme.loft.test/"}
		at := clients(t, map[string]map[string]any{"loft": clean})
		found, err := login.DoctorCallbacks(ctx, at, nil, cs[:1], []string{"acme.loft.test", "contoso.app.test"})
		x.NoError(err)
		x.Empty(found)
	})
}
