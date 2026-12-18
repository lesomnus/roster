package account_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"
	"github.com/lesomnus/payday/web"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/cmd"
	entmigrate "github.com/lesomnus/roster/internal/ent/migrate"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/tenancy"
)

// deployment is a roster fronting two operators, and the account app in front
// of both -- which is the shape the example could not be and this package is
// for. contoso's people arrive through a provider; fabrikam's have passwords.
type deployment struct {
	s        *cmd.Server
	ungated  rstr.Server
	idp      *idp
	app      *httptest.Server
	replica  *httptest.Server
	contoso  pdid.Id
	fabrikam pdid.Id
	erin     []byte

	// tokens is a tenant key per tenant, for [perTenant]: the shape a tenant
	// running its own copy takes, which the deployment key replaced for a
	// roster operator running one for everybody (#76).
	tokens map[string]string

	// grpc is where roster speaks gRPC, for a test that asks it something
	// directly with one of `tokens`.
	grpc string

	// mail is what the app asked to have delivered: the mailbox, and the link.
	mu   sync.Mutex
	mail []struct{ to, link string }

	// asked is every call roster answered on the wire, by method, with the
	// code it answered: what a front door sent, counted where it arrived.
	asked []askedOfRoster
}

type askedOfRoster struct {
	method string
	code   codes.Code
}

// askedOf is how many times roster was asked `method`, and with what answers.
func (d *deployment) askedOf(method string) []codes.Code {
	d.mu.Lock()
	defer d.mu.Unlock()

	out := []codes.Code{}
	for _, v := range d.asked {
		if v.method == method {
			out = append(out, v.code)
		}
	}

	return out
}

// counting is the interceptor that fills [deployment.asked], outermost, so a
// call refused anywhere inside is counted with its refusal.
func (d *deployment) counting(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	res, err := handler(ctx, req)

	d.mu.Lock()
	d.asked = append(d.asked, askedOfRoster{method: info.FullMethod, code: status.Code(err)})
	d.mu.Unlock()

	return res, err
}

func (d *deployment) sent(to string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := len(d.mail) - 1; i >= 0; i-- {
		if d.mail[i].to == to {
			return d.mail[i].link
		}
	}

	return ""
}

// serve stands the app up. `with` is for the settings a test is about rather
// than the ones every test needs -- `terminal`, below, is the only one so far.
func serve(t *testing.T, enrol account.Enrol, with ...func(*account.Config)) *deployment {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	drv, dsn := pdtest.DB(t)
	cdrv, cdsn := pdtest.DB(t)
	key := make([]byte, 32)
	_, err := rand.Read(key)
	x.NoError(err)

	s, err := cmd.Build(ctx, cmd.Config{
		Db:      config.DbConfig{Driver: drv, Dsn: dsn},
		Watch:   config.WatchConfig{Broker: config.BrokerMemory},
		Control: cmd.ControlConfig{Db: config.DbConfig{Driver: cdrv, Dsn: cdsn}},
		Vouch:   cmd.VouchConfig{Keys: []string{"one:" + base64.StdEncoding.EncodeToString(key)}},
	})
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	x.NoError(entmigrate.NewSchema(s.Drv).Create(ctx))
	x.NoError(entmigrate.NewSchema(s.Control.Drv).Create(ctx))
	x.NoError(s.MakeFileTables(ctx))
	x.NoError(s.Control.MakeFileTables(ctx))

	_, err = cmd.Seed(ctx, s, cmd.Seeding{Tenant: "contoso", Holder: "admin", Operator: "ops"})
	x.NoError(err)

	d := &deployment{s: s, ungated: s.Ungated, idp: newIdp(t)}
	t.Setenv("EXAMPLE_SECRET", "unused")

	// The app's one deployment key, on the control plane, allowed only what it
	// asks before a request names a tenant -- the shape `roster account
	// provision` makes since #76. Each tenant below nominates its own holder
	// for it.
	deployed, err := cmd.HolderNamed(ctx, s.Control, "account")
	x.NoError(err)
	deployKey, deploySum, err := keys.Mint(keys.PrefixDeployment)
	x.NoError(err)
	_, err = s.Control.Ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: deployed.Bytes()}.Build(), Alias: "account", Secret: deploySum,
		Methods: account.Resolving,
	}.Build())
	x.NoError(err)

	// Two operators, each with a name this app serves them under, a holder the
	// app is answered as there whose role names what a front door calls -- and,
	// for the tests about a tenant running its own copy, a key for that holder.
	var tokens = map[string]string{}
	for _, alias := range []string{"contoso", "fabrikam"} {
		var tn *rstr.Tenant
		if alias == "contoso" {
			tn, err = s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
				Ref: rstr.TenantRef_builder{Alias: proto.String(alias)}.Build(),
			}.Build())
		} else {
			tn, err = s.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: alias, Name: "Fabrikam Inc"}.Build())
		}
		x.NoError(err)
		at := rstr.TenantRef_builder{Id: tn.GetId()}.Build()
		id, err := pdid.From(tn.GetId())
		x.NoError(err)
		if alias == "contoso" {
			d.contoso = id
		} else {
			d.fabrikam = id
		}

		_, err = s.Ungated.Host().Add(ctx, rstr.HostAddRequest_builder{Tenant: at, Name: alias + ".test"}.Build())
		x.NoError(err)

		// contoso's providers are the fake, twice under two names -- the way an
		// operator has Entra for staff and GitHub for contractors -- because
		// roster refuses a second account at **one** provider for one person,
		// so attaching a second account needs a second provider to attach it at.
		if alias == "contoso" {
			for _, name := range []string{"example", "other"} {
				_, err = s.Ungated.Connection().Add(ctx, rstr.ConnectionAddRequest_builder{
					Tenant: at, Name: name, Issuer: d.idp.URL, ClientId: clientId,
					Scopes: []string{"email"}, SecretRef: "env:EXAMPLE_SECRET",
				}.Build())
				x.NoError(err)
			}
		}

		front, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "account"}.Build())
		x.NoError(err)
		// `account.Calls` and not a list of its own, so that the list `roster
		// account provision` writes is the one these tests prove sufficient --
		// plus `Holder.Add`, which `provision` grants only where a deployment
		// said `enrolling`, and which the enrolment tests below need.
		// (`Holder.Fill` is in `account.Calls` itself.)
		role, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{
			Tenant: at, Alias: "front-door",
			Methods: append(append([]string{}, account.Calls...),
				rstr.HolderService_Add_FullMethodName, rstr.HolderService_Fill_FullMethodName),
		}.Build())
		x.NoError(err)
		_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
			Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
		}.Build())
		x.NoError(err)

		_, err = s.Ungated.Nomination().Add(ctx, rstr.NominationAddRequest_builder{
			Tenant: at, BorrowerId: deployed.Bytes(), Name: "account",
			ActsAs: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
		}.Build())
		x.NoError(err)

		token, sum, err := keys.Mint(keys.PrefixTenant)
		x.NoError(err)
		_, err = s.Ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: front.GetId()}.Build(), Alias: "account", Secret: sum,
			Methods: []string{"/roster.*/*"},
		}.Build())
		x.NoError(err)
		tokens[alias] = token
	}

	// erin, in contoso, arrives through the provider and holds a role naming
	// what the account screens call about her own row.
	erin, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(), Alias: "erin",
	}.Build())
	x.NoError(err)
	d.erin = erin.GetId()
	_, err = s.Ungated.Identity().Add(ctx, rstr.IdentityAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: erin.GetId()}.Build(), Provider: "example", Subject: "3001",
	}.Build())
	x.NoError(err)
	self, err := s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(), Alias: "self",
		Methods: []string{
			"/roster.IdentityService/Attest", "/roster.EmailService/List", "/roster.EmailService/Get",
			"/roster.EmailService/Add", "/roster.EmailService/Claim",
			"/roster.CredentialService/Set", "/roster.CredentialService/Enrol",
		},
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: self.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: erin.GetId()}.Build(),
	}.Build())
	x.NoError(err)

	// bob, in fabrikam, has a password and nothing else.
	bob, err := s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(), Alias: "bob",
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Credential().Set(ctx, rstr.CredentialSetRequest_builder{
		Holder: rstr.HolderRef_builder{Id: bob.GetId()}.Build(), Secret: []byte("correct horse battery staple"),
	}.Build())
	x.NoError(err)
	// And an address, which is where a recovery link goes -- **proved**, because
	// an address nothing has checked names nobody (#48). A link asked for at an
	// unproved one is minted and is a dud, which is what a stranger's address
	// answers and is the right answer for a mailbox roster has nobody's word
	// about.
	//
	// Stamped through `Patch` and not through a link, because a link is the thing
	// under test: `date_verified` is `stamped:`, so the one road to it is a server
	// writing it below the gate, which `Ungated` is.
	row, err := s.Ungated.Email().Add(ctx, rstr.EmailAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: bob.GetId()}.Build(), Address: "bob@fabrikam.com",
	}.Build())
	x.NoError(err)
	_, err = s.Ungated.Email().Patch(ctx, rstr.EmailPatchRequest_builder{
		Ref:          rstr.EmailRef_builder{Id: row.GetId()}.Build(),
		DateVerified: timestamppb.Now(),
		DateUpdated:  row.GetDateUpdated(),
	}.Build())
	x.NoError(err)

	// roster on the wire, twice off one server: gRPC and Connect.
	g, err := s.Grpc(ctx, cmd.Config{}, grpc.ChainUnaryInterceptor(d.counting))
	x.NoError(err)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	go func() { _ = g.Serve(l) }()
	t.Cleanup(func() { g.Stop() })
	d.grpc = l.Addr().String()

	h, err := web.New(config.ServerConfig{Http: config.HttpConfig{AllowWeb: true}}, g)
	x.NoError(err)
	up := httptest.NewServer(h)
	t.Cleanup(up.Close)
	connect, err := url.Parse(up.URL)
	x.NoError(err)

	front := httptest.NewUnstartedServer(nil)
	base, err := url.Parse("http://" + front.Listener.Addr().String())
	x.NoError(err)

	// Sessions sealed into the cookie, the way `roster account serve` runs
	// -- and under one key for two apps, which is what a second replica is.
	seal := make([]byte, authsession.KeySize)
	_, err = rand.Read(seal)
	x.NoError(err)
	sessions := func() *authsession.Sessions {
		sealed, err := authsession.NewSealed(seal)
		x.NoError(err)

		return authsession.New(sealed, authsession.Insecure())
	}

	cfg := account.Config{
		Roster:   l.Addr().String(),
		Connect:  connect,
		Insecure: true,
		Key:      deployKey,
		Base:     base,
		Enrol:    enrol,
		Sessions: sessions(),
		// The fake provider is on this machine, and a deployment whose
		// provider is says so.
		PrivateHosts: onThisMachine(t),
		// Over plain http, like `sessions()` above says: a `Secure` cookie is
		// one this browser would not send back, and a test that lied about the
		// scheme would pass while a deployment over http did not.
		InsecureCookie: true,
		// The page, standing in for the built UI: the round trips end here.
		Static: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("home")) }),
		// The mailer, standing in for one: it keeps what it was asked to send.
		Mail: func(ctx context.Context, to, subject, link string) error {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.mail = append(d.mail, struct{ to, link string }{to, link})

			return nil
		},
	}
	d.tokens = tokens
	for _, w := range with {
		w(&cfg)
	}
	if cfg.Key == "" {
		cfg.Keys = tokens
	}

	a, err := account.New(ctx, cfg)
	x.NoError(err)
	t.Cleanup(func() { a.Close() })

	front.Config.Handler = a.Handler()
	front.Start()
	t.Cleanup(front.Close)
	d.app = front

	// The second replica: the same configuration, its own process's worth of
	// state -- which, with the session in the cookie, is none.
	cfg.Sessions = sessions()
	r, err := account.New(ctx, cfg)
	x.NoError(err)
	t.Cleanup(func() { r.Close() })
	d.replica = httptest.NewServer(r.Handler())
	t.Cleanup(d.replica.Close)

	return d
}

// browser is a client with a jar that arrives under one of the names the app
// serves, whatever address the test server actually listens on.
type browser struct {
	*http.Client
	base string
	host string
}

func (d *deployment) browser(t *testing.T, host string) *browser {
	t.Helper()
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)

	return &browser{
		Client: &http.Client{Jar: jar, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// The provider's round trip crosses to the fake and back; every hop
			// back to the app arrives under the tenant's name.
			if strings.HasPrefix(req.URL.String(), d.app.URL) {
				req.Host = via[0].Host
			}

			return nil
		}},
		base: d.app.URL,
		host: host,
	}
}

func (b *browser) do(t *testing.T, method, path, body string, with func(*http.Request)) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, b.base+path, strings.NewReader(body))
	require.NoError(t, err)
	req.Host = b.host
	if with != nil {
		with(req)
	}
	res, err := b.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)

	return res.StatusCode, string(out)
}

// landed is `do` and **where it ended up**, which is the whole of what a browser
// experiences after pressing *connect*: out to a directory, back to `/callback`,
// and on to this app's own page with a word in the query saying how it went.
func (b *browser) landed(t *testing.T, method, path string) (int, string) {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), method, b.base+path, nil)
	require.NoError(t, err)
	req.Host = b.host

	res, err := b.Do(req)
	require.NoError(t, err)
	defer res.Body.Close()

	return res.StatusCode, res.Request.URL.String()
}

// rpc speaks Connect to the app's origin, the way the page does.
func (b *browser) rpc(t *testing.T, method, body string) (int, string) {
	t.Helper()

	return b.do(t, http.MethodPost, method, body, func(r *http.Request) {
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Connect-Protocol-Version", "1")
	})
}

// TestTheAccountAppFrontsTwoOperators is the whole of P4 in one sitting: the
// providers come from roster, the key comes from the host, the round trip to a
// provider ends in a session, a password does the same one tenant over, and the
// page reaches roster as the person through the app's own origin.
// perTenant serves the app with a tenant key per tenant instead of one
// deployment key: a tenant running its own copy, held once per tenant (#76).
func perTenant(c *account.Config) { c.Key = "" }

// TestATenantKeyPerTenantStillFrontsEach is the shape a deployment key replaced
// for a roster operator, kept for what it still is: a tenant's own `rt_`, held
// once per tenant by whoever the tenants each gave one to. The same two
// answers, the same refusal for a name nobody serves.
func TestATenantKeyPerTenantStillFrontsEach(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited(), perTenant)

	code, body := d.browser(t, "contoso.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"alias":"contoso"`)

	code, body = d.browser(t, "fabrikam.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"Fabrikam Inc"`)

	code, _ = d.browser(t, "nobody.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusNotFound, code)
}

func TestTheAccountAppFrontsTwoOperators(t *testing.T) {
	d := serve(t, account.Invited())

	t.Run("the sign-in page learns who it is for from roster", func(t *testing.T) {
		x := require.New(t)

		code, body := d.browser(t, "contoso.test").do(t, http.MethodGet, "/providers", "", nil)
		x.Equal(http.StatusOK, code, body)
		var v struct {
			Tenant    struct{ Alias, Name string }
			Providers []struct{ Name, Issuer string }
			Password  bool
		}
		x.NoError(json.Unmarshal([]byte(body), &v))
		x.Equal("contoso", v.Tenant.Alias)
		x.Len(v.Providers, 2)
		x.Equal("example", v.Providers[0].Name)
		x.Equal(d.idp.URL, v.Providers[0].Issuer)
		x.NotContains(body, "EXAMPLE_SECRET", "the secret's whereabouts reached the page")

		code, body = d.browser(t, "fabrikam.test").do(t, http.MethodGet, "/providers", "", nil)
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, `"Fabrikam Inc"`)
		x.Contains(body, `"providers":[]`, "fabrikam has no provider and was told otherwise")

		code, _ = d.browser(t, "nobody.test").do(t, http.MethodGet, "/providers", "", nil)
		x.Equal(http.StatusNotFound, code, "a name nobody serves was answered")
	})

	t.Run("somebody contoso knows signs in through the provider", func(t *testing.T) {
		x := require.New(t)
		d.idp.Subject = "3001"
		d.idp.Claims = map[string]any{"email": "erin@contoso.com", "email_verified": true}

		b := d.browser(t, "contoso.test")
		code, body := b.do(t, http.MethodGet, "/login?connection=example", "", nil)
		x.Equal(http.StatusOK, code, "the round trip did not end at the page: %s", body)

		code, body = b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, `"erin"`, "roster answered about somebody else: %s", body)
	})

	t.Run("and a stranger is refused, because the deployment said Invited", func(t *testing.T) {
		x := require.New(t)
		d.idp.Subject = "9999"
		d.idp.Claims = map[string]any{"email": "stranger@contoso.com"}

		b := d.browser(t, "contoso.test")
		code, _ := b.do(t, http.MethodGet, "/login?connection=example", "", nil)
		x.Equal(http.StatusForbidden, code)

		code, _ = b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusUnauthorized, code, "a stranger reached roster")
	})

	t.Run("fabrikam's person signs in with a password, under fabrikam's key", func(t *testing.T) {
		x := require.New(t)

		b := d.browser(t, "fabrikam.test")
		code, body := b.do(t, http.MethodPost, "/session", `{"alias":"bob","password":"correct horse battery staple"}`,
			func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
		x.Equal(http.StatusNoContent, code, body)

		// contoso's key cannot see bob; that this answers is the host having
		// picked fabrikam's.
		code, body = b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, `"bob"`)
	})

	t.Run("somebody signed in attaches a second account to their own row", func(t *testing.T) {
		x := require.New(t)
		d.idp.Subject = "3001"
		d.idp.Claims = map[string]any{"email": "erin@contoso.com"}

		b := d.browser(t, "contoso.test")
		code, _ := b.do(t, http.MethodGet, "/login?connection=example", "", nil)
		x.Equal(http.StatusOK, code)

		// A second account at the **same** provider is refused by roster -- a
		// second one is a link that found the wrong row -- and what a browser
		// gets is its own page back with a word for it, because somebody pressed
		// *connect* and has been to a directory since.
		d.idp.Subject = "3002"
		code, to := b.landed(t, http.MethodPost, "/ways?connection=example")
		x.Equal(http.StatusOK, code, to)
		x.Contains(to, "link=already", "the page was not told why: %s", to)
		x.Contains(to, "at=example")

		// An account roster would not keep -- a subject that is an address --
		// is the page's ordinary failure, and not *already*.
		d.idp.Subject = "erin@contoso.com"
		code, to = b.landed(t, http.MethodPost, "/ways?connection=other")
		x.Equal(http.StatusOK, code, to)
		x.Contains(to, "link=error", "a request roster would not take was said as something else: %s", to)

		// At another provider it lands on her: the provider says who it is, the
		// session says whose account it is for, and the request says nothing.
		d.idp.Subject = "3002"
		code, to = b.landed(t, http.MethodPost, "/ways?connection=other")
		x.Equal(http.StatusOK, code, to)
		x.Contains(to, "link=ok", "a link that worked did not say so: %s", to)

		code, body := b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, `"other"`, "the second account did not land on erin: %s", body)
		x.Contains(body, `"3001"`)
	})

	t.Run("a method the page did not ask for stops at the app", func(t *testing.T) {
		x := require.New(t)

		b := d.browser(t, "fabrikam.test")
		code, _ := b.do(t, http.MethodPost, "/session", `{"alias":"bob","password":"correct horse battery staple"}`,
			func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
		x.Equal(http.StatusNoContent, code)

		code, _ = b.rpc(t, "/roster.TenantService/List", `{}`)
		x.Equal(http.StatusForbidden, code)
	})
}

// TestAStrangerIsEnrolledWhereTheDeploymentSaysSo is the other policy.
//
// The address is one the provider says it checked, which is what makes it a
// name: `arrives`'s `TestAnAddressNobodyCheckedNamesNobody` is the other half.
func TestAStrangerIsEnrolledWhereTheDeploymentSaysSo(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Enrolling())
	d.idp.Subject = "7777"
	d.idp.Claims = map[string]any{"email": "newcomer@contoso.com", "email_verified": true, "name": "New Comer"}

	b := d.browser(t, "contoso.test")
	code, body := b.do(t, http.MethodGet, "/login?connection=example", "", nil)
	x.Equal(http.StatusOK, code, body)

	code, body = b.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"newcomer"`, "the stranger was not enrolled as the local part of their address")

	// In contoso and nowhere else: the key that enrolled them was contoso's.
	vs, err := d.ungated.Holder().List(context.Background(), rstr.HolderListRequest_builder{
		Filters: []*rstr.HolderFilter{rstr.HolderFilter_builder{
			Tenant: rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(),
		}.Build()},
	}.Build())
	x.NoError(err)
	for _, h := range vs.GetItems() {
		x.NotEqual("newcomer", h.GetAlias())
	}
}

// TestTheProfileIsFilledWhereTheTenantSaysSo is a tenant's `fill`: the
// account app's sign-in through a provider gives the profile what the provider
// said, where it has nothing, as the Login App's does.
func TestTheProfileIsFilledWhereTheTenantSaysSo(t *testing.T) {
	signIn := func(t *testing.T, d *deployment, fill bool) *rstr.Holder {
		t.Helper()
		_, err := d.ungated.Tenant().Patch(t.Context(), rstr.TenantPatchRequest_builder{
			Ref: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
			Config: rstr.TenantConfig_builder{
				Profile: rstr.TenantProfile_builder{Fill: fill}.Build(),
			}.Build(),
			DateUpdatedForce: proto.Bool(true),
		}.Build())
		require.NoError(t, err)

		d.idp.Subject = "3001"
		d.idp.Claims = map[string]any{"name": "Erin Hart"}
		d.idp.UserInfo = map[string]any{"picture": d.idp.URL + "/photo"}
		var b bytes.Buffer
		require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, 100, 100))))
		d.idp.Photo = b.Bytes()

		code, body := d.browser(t, "contoso.test").do(t, http.MethodGet, "/login?connection=example", "", nil)
		require.Equal(t, http.StatusOK, code, body)

		v, err := d.ungated.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{
			Ref: rstr.HolderRef_builder{Id: d.erin}.Build(),
		}.Build())
		require.NoError(t, err)

		return v
	}

	t.Run("filled", func(t *testing.T) {
		x := require.New(t)
		v := signIn(t, serve(t, account.Invited()), true)
		x.Equal("Erin Hart", v.GetProfile().GetDisplayName())
		x.True(v.GetPortraitSmall().HasRef() && v.GetPortraitLarge().HasRef(), "a picture is kept at both sizes")
	})
	t.Run("and not, where it does not", func(t *testing.T) {
		x := require.New(t)
		v := signIn(t, serve(t, account.Invited()), false)
		x.Empty(v.GetProfile().GetDisplayName())
		x.False(v.GetPortraitSmall().HasRef() || v.GetPortraitLarge().HasRef())
	})
}

// TestSomebodyRecoversTheirAccountByMail is the recovery flow: a link mailed to
// the address on the row, a mailbox proved, and a **password** handed over --
// not a session -- shown once, with everything issued before it void.
func TestSomebodyRecoversTheirAccountByMail(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	b := d.browser(t, "fabrikam.test")

	// Whatever is typed is accepted, and only the mailbox learns whether a
	// message went out -- so a stranger's address answers the same.
	code, _ := b.do(t, http.MethodPost, "/recover", `{"address":"nobody@fabrikam.com"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusAccepted, code)
	x.Empty(d.sent("nobody@fabrikam.com"), "a link was mailed to nobody")

	// Nor to an address somebody wrote onto their account and nobody proved:
	// it resolves nobody at roster, so the link would be a dud, and mailing it
	// would be sending a dead link to a mailbox nobody here has the word of.
	carol, err := d.s.Ungated.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(), Alias: "carol",
	}.Build())
	x.NoError(err)
	_, err = d.s.Ungated.Email().Add(t.Context(), rstr.EmailAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: carol.GetId()}.Build(), Address: "carol@fabrikam.com",
	}.Build())
	x.NoError(err)
	code, _ = b.do(t, http.MethodPost, "/recover", `{"address":"carol@fabrikam.com"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusAccepted, code)
	x.Never(func() bool { return d.sent("carol@fabrikam.com") != "" }, 500*time.Millisecond, 20*time.Millisecond,
		"a dud link was mailed to an address nobody proved")

	code, _ = b.do(t, http.MethodPost, "/recover", `{"address":"bob@fabrikam.com"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusAccepted, code)

	var link string
	x.Eventually(func() bool { link = d.sent("bob@fabrikam.com"); return link != "" }, 2*time.Second, 20*time.Millisecond,
		"no link was mailed to bob")
	x.Contains(link, "/redeem?")
	x.Contains(link, "token=rl_")
	x.Contains(link, "at="+d.fabrikam.String(), "the link does not name the tenant whose key redeems it")

	// Naming another tenant, it is nothing: a link is redeemed by the key that
	// minted it, and that is the one tried -- not every tenant's in turn.
	other, err := url.Parse(link)
	x.NoError(err)
	q := other.Query()
	q.Set("at", d.contoso.String())
	other.RawQuery = q.Encode()
	code, _ = b.spend(t, other.String())
	x.Equal(http.StatusNotFound, code, "a link was redeemed under another tenant's key")

	// The link, opened and its page answered (`TestAMailedLinkAsksBeforeItIsSpent`):
	// a new password and no session.
	code, page := b.spend(t, link)
	x.Equal(http.StatusOK, code, page)
	x.Contains(page, "Your new password")
	password := between(page, `user-select:all">`, `</code>`)
	x.NotEmpty(password, "the page shows no password: %s", page)

	code, _ = b.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusUnauthorized, code, "a recovery link signed somebody in")

	// Twice is nothing: the link was spent.
	code, _ = b.spend(t, link)
	x.Equal(http.StatusNotFound, code, "a recovery link was redeemed twice")

	// The new password signs bob in; the old one does not.
	code, _ = b.do(t, http.MethodPost, "/session", `{"alias":"bob","password":"`+password+`"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusNoContent, code, "the recovered password does not sign in")
	code, _ = d.browser(t, "fabrikam.test").do(t, http.MethodPost, "/session", `{"alias":"bob","password":"correct horse battery staple"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusUnauthorized, code, "the old password still signs in")
}

// TestSomebodyVerifiesAnAddressOfTheirOwn is the verification flow: an address
// added from the page, a link mailed to **that** address, and a click that
// stamps the row and signs nobody in.
func TestSomebodyVerifiesAnAddressOfTheirOwn(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	d.idp.Subject = "3001"

	// The directory hands over no address, so the one on the row is the
	// page's. One a sign-in hands over is written down at the sign-in
	// (`TestTheAddressADirectoryHandedOverIsKeptHereToo`), and this used to
	// send one that nothing kept.
	d.idp.Claims = map[string]any{}

	b := d.browser(t, "contoso.test")
	code, _ := b.do(t, http.MethodGet, "/login?connection=example", "", nil)
	x.Equal(http.StatusOK, code)

	// Added through the proxy, as the person, with her own reference -- which
	// the page has from `Me.Get` and this test has from the seed.
	code, body := b.rpc(t, "/roster.EmailService/Add", `{"holder":{"id":"`+std(d.erin)+`"},"address":"erin@contoso.com"}`)
	x.Equal(http.StatusOK, code, body)
	var added struct {
		Id           string `json:"id"`
		DateVerified any    `json:"dateVerified"`
	}
	x.NoError(json.Unmarshal([]byte(body), &added))
	x.Nil(added.DateVerified)
	id, err := base64.StdEncoding.DecodeString(added.Id)
	x.NoError(err)

	code, body = b.do(t, http.MethodPost, "/verify", `{"id":"`+base64.RawURLEncoding.EncodeToString(id)+`"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusAccepted, code, body)

	link := d.sent("erin@contoso.com")
	x.Contains(link, "/confirm?", "no link was mailed to the address on the row")
	x.Contains(link, "token=rl_")

	// Answered from a browser with no session at all: the mailbox is the proof.
	code, page := d.browser(t, "contoso.test").spend(t, link)
	x.Equal(http.StatusOK, code, page)
	x.Contains(page, "Address confirmed")

	code, body = b.rpc(t, "/roster.EmailService/List", `{"filters":[{"holder":{"id":"`+std(d.erin)+`"}}]}`)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"dateVerified"`, "the address was confirmed and not stamped: %s", body)
}

// std is bytes as Connect's JSON carries them.
func std(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

func between(s, a, z string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i+len(a):]
	j := strings.Index(s, z)
	if j < 0 {
		return ""
	}

	return s[:j]
}

// TestSomebodyEnrolsAnAuthenticatorAppAndSignsInWithIt is the second factor
// from the page: enrolled through the proxy on their own row, proved at once
// through `/prove` so it counts, and then the two forms -- password, then a
// code -- the way the page sends them.
func TestSomebodyEnrolsAnAuthenticatorAppAndSignsInWithIt(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	d.idp.Subject = "3001"
	d.idp.Claims = map[string]any{"email": "erin@contoso.com"}

	b := d.browser(t, "contoso.test")
	code, _ := b.do(t, http.MethodGet, "/login?connection=example", "", nil)
	x.Equal(http.StatusOK, code)

	// A password first, on her own row: there is none to prove, and a first
	// one is set for somebody -- so it goes in the operator way here.
	_, err := d.ungated.Credential().Set(context.Background(), rstr.CredentialSetRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.erin}.Build(), Secret: []byte("correct horse battery staple"),
	}.Build())
	x.NoError(err)

	code, body := b.rpc(t, "/roster.CredentialService/Enrol", `{"holder":{"id":"`+std(d.erin)+`"},"kind":"totp","name":"phone"}`)
	x.Equal(http.StatusOK, code, body)
	var enrolled struct{ Seed string }
	x.NoError(json.Unmarshal([]byte(body), &enrolled))
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enrolled.Seed)
	x.NoError(err)

	// Not yet proved: the second form does not offer it, so a mis-scanned QR
	// cannot strand her. Proved from the page, it does.
	// A spent step is not accepted twice, so the sign-in below uses the next
	// step's code, which the verifier's window still admits.
	codeAt := func(d int64) string { return vouch.CodeAt(seed, time.Now().Unix()/30+d) }
	code, body = b.do(t, http.MethodPost, "/prove", `{"kind":"totp","name":"phone","secret":"`+codeAt(0)+`"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusNoContent, code, body)

	// The two forms, in a fresh browser, as the page sends them.
	fresh := d.browser(t, "contoso.test")
	code, body = fresh.do(t, http.MethodPost, "/session", `{"alias":"erin","password":"correct horse battery staple"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusOK, code, "the password alone signed her in, or was refused: %s", body)
	x.Contains(body, `"factors":[{"kind":"totp","name":"phone"}]`, "the second form was not told what to ask for: %s", body)

	code, body = fresh.do(t, http.MethodPost, "/session/continue", `{"kind":"totp","name":"phone","secret":"`+codeAt(1)+`"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusNoContent, code, body)

	code, body = fresh.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"erin"`)
}

// TestSomebodyWithNoPasswordProvesAnAuthenticatorApp is the same enrolment for
// somebody who arrived through a provider and has no password: a wrong code is
// a no and leaves the app unconfirmed, and a right one is a yes and confirms it.
//
// The right one was answered *cannot check*, of a seed that was confirmed all
// the same (#757). `/prove` read a continuation as proved, and a continuation
// is minted only where something is left to prove -- for a code, a password.
// With none, roster refused the answer; it says now what was proved, with no
// `ok`, and the page reads that.
func TestSomebodyWithNoPasswordProvesAnAuthenticatorApp(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	d.idp.Subject = "3001"
	d.idp.Claims = map[string]any{"email": "erin@contoso.com"}

	b := d.browser(t, "contoso.test")
	code, _ := b.do(t, http.MethodGet, "/login?connection=example", "", nil)
	x.Equal(http.StatusOK, code)

	code, body := b.rpc(t, "/roster.CredentialService/Enrol", `{"holder":{"id":"`+std(d.erin)+`"},"kind":"totp","name":"phone"}`)
	x.Equal(http.StatusOK, code, body)
	var enrolled struct{ Seed string }
	x.NoError(json.Unmarshal([]byte(body), &enrolled))
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enrolled.Seed)
	x.NoError(err)

	// What `MeService/Get` says she has, and whether the app is unconfirmed.
	phone := func() (kinds []string, unconfirmed bool) {
		t.Helper()

		code, body := b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusOK, code, body)
		var me struct {
			Credentials []struct {
				Kind, Name  string
				Unconfirmed bool
			}
		}
		x.NoError(json.Unmarshal([]byte(body), &me))
		for _, c := range me.Credentials {
			kinds = append(kinds, c.Kind)
			if c.Kind == vouch.KindTotp && c.Name == "phone" {
				unconfirmed = c.Unconfirmed
			}
		}

		return kinds, unconfirmed
	}
	prove := func(secret string) (int, string) {
		t.Helper()

		return b.do(t, http.MethodPost, "/prove", `{"kind":"totp","name":"phone","secret":"`+secret+`"}`,
			func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	}

	kinds, unconfirmed := phone()
	x.Equal([]string{vouch.KindTotp}, kinds, "she has a password, or no authenticator app")
	x.True(unconfirmed)

	// A code no step the verifier's window admits makes: the right one with
	// its first digit moved until it is none of them.
	now := time.Now().Unix() / 30
	right := vouch.CodeAt(seed, now)
	window := []string{vouch.CodeAt(seed, now-1), right, vouch.CodeAt(seed, now+1)}
	wrong := right
	for n := byte(1); slices.Contains(window, wrong); n++ {
		wrong = string('0'+(right[0]-'0'+n)%10) + right[1:]
	}

	code, body = prove(wrong)
	x.Equal(http.StatusUnauthorized, code, body)
	_, unconfirmed = phone()
	x.True(unconfirmed, "a wrong code confirmed an authenticator app")

	code, body = prove(right)
	x.Equal(http.StatusNoContent, code, "a right code was not taken: %s", body)
	_, unconfirmed = phone()
	x.False(unconfirmed, "a right code left the authenticator app unconfirmed")
}

// TestASecondReplicaOpensTheCookie is what sealing the session buys: a
// browser signed in on one replica is that person on the next, with nothing
// shared between them but the key. And a sign-out on either ends the
// delegation for both, because what the cookie held was roster's to end.
func TestASecondReplicaOpensTheCookie(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())

	b := d.browser(t, "fabrikam.test")
	code, body := b.do(t, http.MethodPost, "/session", `{"alias":"bob","password":"correct horse battery staple"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusNoContent, code, body)

	// The same jar, the other replica. Cookies are per host and a port is not
	// part of one, which is also what a load balancer looks like from here.
	first := b.base
	b.base = d.replica.URL
	code, body = b.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusOK, code, "a cookie minted on one replica was anonymous on the other: %s", body)
	x.Contains(body, `"bob"`)

	code, _ = b.do(t, http.MethodDelete, "/session", "", nil)
	x.Equal(http.StatusNoContent, code)

	b.base = first
	code, body = b.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusUnauthorized, code, "a sign-out on one replica left the delegation acting on the other: %s", body)
}

// TestThePageIsToldWhoseStoreItDraws is the account app's `GET /session`: the
// name the page keeps its store under, for the session this browser holds, and
// what the name is for -- a call the page's store makes for any other stops at
// the app. The same person signed in again at the same tenant is the same name,
// so what the page kept while their session was gone is theirs again.
func TestThePageIsToldWhoseStoreItDraws(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())

	b := d.browser(t, "fabrikam.test")
	which := func() (int, string) {
		t.Helper()

		code, body := b.do(t, http.MethodGet, "/session", "", nil)
		if code != http.StatusOK {
			return code, ""
		}
		var v authsession.Which
		x.NoError(json.Unmarshal([]byte(body), &v))

		return code, v.Identity
	}
	signIn := func() {
		t.Helper()

		code, body := b.do(t, http.MethodPost, "/session", `{"alias":"bob","password":"correct horse battery staple"}`,
			func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
		x.Equal(http.StatusNoContent, code, body)
	}
	call := func(identity string) (int, string) {
		t.Helper()

		return b.do(t, http.MethodPost, "/roster.MeService/Get", `{}`, func(r *http.Request) {
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Connect-Protocol-Version", "1")
			r.Header.Set(authsession.IdentityHeader, identity)
		})
	}

	code, _ := which()
	x.Equal(http.StatusUnauthorized, code, "nobody is signed in, and somebody's store was named")

	signIn()
	code, bobs := which()
	x.Equal(http.StatusOK, code)
	x.NotEmpty(bobs)

	code, body := call(bobs)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"bob"`)

	code, _ = call("0123456789abcdef")
	x.Equal(http.StatusUnauthorized, code, "a call made for another store reached roster as bob")

	code, _ = b.do(t, http.MethodDelete, "/session", "", nil)
	x.Equal(http.StatusNoContent, code)
	code, _ = which()
	x.Equal(http.StatusUnauthorized, code, "signed out, and a store was still named")

	signIn()
	_, again := which()
	x.Equal(bobs, again, "the same person at the same tenant was named another store")
}

// TestSomebodyClaimsAnAddressNobodyConfirmed is the road out of a squat, from the
// page's end.
//
// #48 is the rule and `docs/login.md` § *Signing in by address* is the argument.
// What this walks is the part a person can actually do: an address is one person's
// within a tenant, so a row somebody wrote down without checking it makes `Add`
// answer *somebody has it* — and the answer to that is a claim, which mails a link
// to **that mailbox**. Whoever reads it ends up holding the address.
func TestSomebodyClaimsAnAddressNobodyConfirmed(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())

	const theirs = "shared@fabrikam.com"

	// The squatter: somebody else in the same tenant, with the address on their
	// own row and nobody having checked it. Written through `Ungated`, which is
	// what a deployment's own work goes through -- the point is that the row
	// exists, not who wrote it.
	ctx := t.Context()
	alice, err := d.ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(),
		Alias:  "alice",
	}.Build())
	x.NoError(err)
	_, err = d.ungated.Email().Add(ctx, rstr.EmailAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: alice.GetId()}.Build(), Address: theirs,
	}.Build())
	x.NoError(err)

	b := d.browser(t, "fabrikam.test")
	code, body := b.do(t, http.MethodPost, "/session", `{"alias":"bob","password":"correct horse battery staple"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusNoContent, code, body)

	// Whose row this is about. Read off the seed rather than out of `Me.Get`,
	// because what this test is about is the address and not the shape of that
	// answer.
	bob, err := d.ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{
			Slug: rstr.HolderRefBySlug_builder{
				Alias:  proto.String("bob"),
				Tenant: rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(),
			}.Build(),
		}.Build(),
	}.Build())
	x.NoError(err)

	// What the page does when `Email.Add` refuses that address. Which refusal it
	// was is `cmd/squat_test.go`'s subject at the layer -- bob holds no role here,
	// so `Add` would not reach the index anyway, and what this walks is the road
	// out rather than the wall.
	//
	// The claim, then.
	code, body = b.do(t, http.MethodPost, "/claim", `{"address":"`+theirs+`"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusAccepted, code, body)

	var link string
	x.Eventually(func() bool { link = d.sent(theirs); return link != "" }, 2*time.Second, 20*time.Millisecond,
		"no link was mailed to the address being claimed")

	// Clicking it is the ordinary confirm route: the key that minted it confirms
	// it, and nobody is signed in by it.
	code, _ = b.spend(t, link)
	x.Equal(http.StatusOK, code)

	// And the address is bob's now, proved. Alice's row is gone rather than
	// unproved, because two rows cannot hold one address.
	row, err := d.ungated.Email().Get(ctx, rstr.EmailGetRequest_builder{
		Ref: rstr.EmailRef_builder{
			At: rstr.EmailRefByAt_builder{TenantId: d.fabrikam.Bytes(), Address: proto.String(theirs)}.Build(),
		}.Build(),
		Select: rstr.EmailSelect_builder{
			DateVerified: proto.Bool(true),
			Holder:       rstr.HolderSelect_builder{}.Build(),
		}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal(bob.GetId(), row.GetHolder().GetId(), "the address did not change hands")
	x.NotNil(row.GetDateVerified())

	// And a second claim on it is refused, because it is proved now -- the one
	// refusal a person can do nothing about, which is why it is its own answer.
	code, body = b.do(t, http.MethodPost, "/claim", `{"address":"`+theirs+`"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusConflict, code, "a proved address was claimable: %s", body)
}

// names writes where a tenant's people sign in -- `TenantConfig.front_door`,
// through the verb the consoles call and under the version it read.
func (d *deployment) names(t *testing.T, in pdid.Id, door string) {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	ref := rstr.TenantRef_builder{Id: in.Bytes()}.Build()

	got, err := d.ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{
		Ref:    ref,
		Select: rstr.TenantSelect_builder{DateUpdated: proto.Bool(true)}.Build(),
	}.Build())
	x.NoError(err)
	_, err = d.ungated.Tenant().Update(ctx, rstr.TenantUpdateRequest_builder{
		Ref:         ref,
		DateUpdated: got.GetDateUpdated(),
		Config:      rstr.TenantConfig_builder{FrontDoor: door}.Build(),
	}.Build())
	x.NoError(err)
}

// TestTheFrontDoorHandsSomebodyOnToTheirConsole is this app's half of `#62`.
//
// A sign-in started at the tenant's user console ends back there rather than
// here, carrying a link roster minted for **that name** -- and the name is
// checked to be the tenant's before the round trip to the provider, because an
// open redirect with a way in attached is worse than one without. The user console's
// half, spending the link, is `cmd/usersignin_test.go`.
func TestTheFrontDoorHandsSomebodyOnToTheirConsole(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	ctx := t.Context()

	// contoso's console answers at a second name of contoso's, and contoso has
	// named this app as where its people sign in.
	_, err := d.ungated.Host().Add(ctx, rstr.HostAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(), Name: "console.contoso.test",
	}.Build())
	x.NoError(err)
	d.names(t, d.contoso, d.app.URL)

	d.idp.Subject = "3001"
	d.idp.Claims = map[string]any{"email": "erin@contoso.com", "email_verified": true}

	// A browser that stops where this app sends it on to: that name is the
	// console's to answer, and what this test is about is the redirect itself.
	b := d.browser(t, "contoso.test")
	follow := b.CheckRedirect
	b.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Host == "console.contoso.test" {
			return http.ErrUseLastResponse
		}

		return follow(req, via)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		d.app.URL+"/login?connection=example&next="+url.QueryEscape("http://console.contoso.test"), nil)
	x.NoError(err)
	req.Host = "contoso.test"
	res, err := b.Do(req)
	x.NoError(err)
	res.Body.Close()
	x.Equal(http.StatusFound, res.StatusCode, "the round trip did not end in a redirect to the user console")

	to, err := url.Parse(res.Header.Get("Location"))
	x.NoError(err)
	x.Equal("http://console.contoso.test/callback", to.Scheme+"://"+to.Host+to.Path)
	x.True(strings.HasPrefix(to.Query().Get("link"), "rl_"), "no link for the user console in %q", to.String())

	// And signed in here as well, which is what `HandOn` promises: a person who
	// passed through this door is not asked again at it.
	code, body := b.rpc(t, "/roster.MeService/Get", `{}`)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"erin"`)

	t.Run("and a name that is not this tenant's is refused before the round trip", func(t *testing.T) {
		x := require.New(t)

		for _, next := range []string{
			"http://fabrikam.test",          // another tenant's
			"http://nobody.test",            // nobody's
			"http://contoso.test/somewhere", // the tenant's, and more than an origin
			"contoso.test",                  // no scheme
			"javascript:alert(1)",           // not a place a browser is sent
		} {
			nb := d.browser(t, "contoso.test")
			nb.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
			code, body := nb.do(t, http.MethodGet, "/login?connection=example&next="+url.QueryEscape(next), "", nil)
			x.Equal(http.StatusBadRequest, code, "%s: %d %s", next, code, body)
		}
	})
}

// TestATenantPutIntoTheAppLaterIsFrontedWithoutARestart is what reading the
// key's own nominations buys over a list of keys read once at start (#76).
//
// A tenant the app is installed into after it started has a name and a
// nomination the app has never read. The first request for that name is
// answered by roster with a tenant the app does not know, and the app reads its
// nominations again rather than saying nobody serves the name.
func TestATenantPutIntoTheAppLaterIsFrontedWithoutARestart(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	d := serve(t, account.Invited())

	tn, err := d.ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: "northwind", Name: "Northwind"}.Build())
	x.NoError(err)
	at := rstr.TenantRef_builder{Id: tn.GetId()}.Build()
	_, err = d.ungated.Host().Add(ctx, rstr.HostAddRequest_builder{Tenant: at, Name: "northwind.test"}.Build())
	x.NoError(err)
	front, err := d.ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "account"}.Build())
	x.NoError(err)
	role, err := d.ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: at, Alias: "front-door", Methods: account.Calls}.Build())
	x.NoError(err)
	_, err = d.ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
	}.Build())
	x.NoError(err)
	deployed, err := cmd.HolderNamed(ctx, d.s.Control, "account")
	x.NoError(err)
	_, err = d.ungated.Nomination().Add(ctx, rstr.NominationAddRequest_builder{
		Tenant: at, BorrowerId: deployed.Bytes(), ActsAs: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
	}.Build())
	x.NoError(err)

	// Five seconds since the app last read its tenants, which is how soon it
	// reads them again for a tenant it does not know.
	account.Turn(t, tenancy.UnknownRetry)
	code, body := d.browser(t, "northwind.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"alias":"northwind"`)
}

// TestOneTenantCannotStopTheAppForTheOthers is a tenant administrator acting on
// their own rows.
//
// Disabling the holder their tenant nominated for this app -- or narrowing its
// role -- leaves a nomination this app cannot read through. Reading
// nominations failed on the first such tenant, so every tenant behind it went
// unfronted: at start in `roster serve` that was the server's errgroup, and so a
// crash loop for the whole deployment; here, a tenant put into the app later.
func TestOneTenantCannotStopTheAppForTheOthers(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	d := serve(t, account.Invited())

	deployed, err := cmd.HolderNamed(ctx, d.s.Control, "account")
	x.NoError(err)

	installed := func(alias string, disabled bool) {
		tn, err := d.ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: alias, Name: alias}.Build())
		x.NoError(err)
		at := rstr.TenantRef_builder{Id: tn.GetId()}.Build()
		_, err = d.ungated.Host().Add(ctx, rstr.HostAddRequest_builder{Tenant: at, Name: alias + ".test"}.Build())
		x.NoError(err)
		front, err := d.ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: "account"}.Build())
		x.NoError(err)
		role, err := d.ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: at, Alias: "front-door", Methods: account.Calls}.Build())
		x.NoError(err)
		_, err = d.ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
			Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
		}.Build())
		x.NoError(err)
		_, err = d.ungated.Nomination().Add(ctx, rstr.NominationAddRequest_builder{
			Tenant: at, BorrowerId: deployed.Bytes(), ActsAs: rstr.HolderRef_builder{Id: front.GetId()}.Build(),
		}.Build())
		x.NoError(err)

		if disabled {
			_, err = d.ungated.Holder().Disable(ctx, rstr.HolderDisableRequest_builder{
				Ref: rstr.HolderRef_builder{Id: front.GetId()}.Build(), DateUpdated: front.GetDateUpdated(),
			}.Build())
			x.NoError(err)
		}
	}

	// One tenant's administrator turns the app's holder off; another tenant
	// is put into the app after it.
	installed("northwind", true)
	installed("westwind", false)

	// Five seconds since the app last read its tenants, which is how soon it
	// reads them again for a tenant it does not know.
	account.Turn(t, tenancy.UnknownRetry)
	code, body := d.browser(t, "westwind.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"alias":"westwind"`)

	code, _ = d.browser(t, "northwind.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusNotFound, code, "the tenant that turned the app off is not fronted")

	code, body = d.browser(t, "contoso.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusOK, code, body)
}

// TestASessionIsTheTenantsItWasSignedInAt is a browser's cookie at another
// tenant's name.
//
// The cookie is the browser's, and every tenant is here at a name of its own --
// so a session signed in at fabrikam arrived at contoso and was read as signed
// in there. roster refused what the proxy carried for it, but `/claim` had a
// link minted for fabrikam's bob and mailed to an address in contoso.
func TestASessionIsTheTenantsItWasSignedInAt(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	d := serve(t, account.Invited())

	const theirs = "shared@contoso.example"
	carol, err := d.ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(), Alias: "carol",
	}.Build())
	x.NoError(err)
	_, err = d.ungated.Email().Add(ctx, rstr.EmailAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: carol.GetId()}.Build(), Address: theirs,
	}.Build())
	x.NoError(err)

	b := d.browser(t, "fabrikam.test")
	json := func(r *http.Request) { r.Header.Set("Content-Type", "application/json") }
	code, body := b.do(t, http.MethodPost, "/session", `{"alias":"bob","password":"correct horse battery staple"}`, json)
	x.Equal(http.StatusNoContent, code, body)

	// The same browser, the same cookie, at contoso's name.
	b.host = "contoso.test"
	code, body = b.do(t, http.MethodPost, "/claim", `{"address":"`+theirs+`"}`, json)
	x.Equal(http.StatusUnauthorized, code, "a session from fabrikam was signed in at contoso: %s", body)
	time.Sleep(100 * time.Millisecond)
	x.Empty(d.sent(theirs), "a link was mailed for somebody of another tenant")
}

// TestSomebodyDeletesTheirOwnAccountAtTheAccountPage is `MeService.Leave` the
// way a person reaches it: signed in at the page, through the app's own origin,
// as themselves -- and only where their operator offers it, which `/providers`
// says so that the page draws the section where it would work.
func TestSomebodyDeletesTheirOwnAccountAtTheAccountPage(t *testing.T) {
	d := serve(t, account.Invited())
	offers := func(t *testing.T) string {
		t.Helper()
		code, body := d.browser(t, "fabrikam.test").do(t, http.MethodGet, "/providers", "", nil)
		require.Equal(t, http.StatusOK, code, body)

		return body
	}
	signedIn := func(t *testing.T) *browser {
		t.Helper()
		b := d.browser(t, "fabrikam.test")
		code, body := b.do(t, http.MethodPost, "/session", `{"alias":"bob","password":"correct horse battery staple"}`,
			func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
		require.Equal(t, http.StatusNoContent, code, body)

		return b
	}

	t.Run("not offered, not drawn, and refused", func(t *testing.T) {
		x := require.New(t)

		x.Contains(offers(t), `"leave":false`)
		code, _ := signedIn(t).rpc(t, "/roster.MeService/Leave", `{"confirm":"bob"}`)
		x.Equal(http.StatusForbidden, code)
	})

	_, err := d.ungated.Tenant().Patch(t.Context(), rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(),
		Config:           rstr.TenantConfig_builder{Leave: true}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(t, err)

	t.Run("offered, drawn, and done", func(t *testing.T) {
		x := require.New(t)
		x.Contains(offers(t), `"leave":true`)

		b := signedIn(t)
		code, body := b.rpc(t, "/roster.MeService/Leave", `{"confirm":"nobody"}`)
		x.Equal(http.StatusBadRequest, code, "deleted without the alias typed: %s", body)

		code, body = b.rpc(t, "/roster.MeService/Leave", `{"confirm":"bob"}`)
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, "dateErased")

		// And the page's own session went with the account.
		code, _ = b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusUnauthorized, code, "the session that left went on reaching roster")

		code, _ = d.browser(t, "fabrikam.test").do(t, http.MethodPost, "/session",
			`{"alias":"bob","password":"correct horse battery staple"}`,
			func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
		x.NotEqual(http.StatusNoContent, code, "somebody who left signed in again")
	})
}

// TestDeletingAnAccountAsksTheDirectoryAgain: what `MeService.Leave` reads of a
// sign-in through a directory is when the directory says it authenticated them
// (`auth_time`), and not when the round trip happened -- a directory that
// remembers somebody signs them in without asking anything. So the page asks
// it to authenticate them again before deleting (`again=1`: `max_age=0`), and
// what it answers is what is believed.
func TestDeletingAnAccountAsksTheDirectoryAgain(t *testing.T) {
	d := serve(t, account.Invited())
	_, err := d.ungated.Tenant().Patch(t.Context(), rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
		Config:           rstr.TenantConfig_builder{Leave: true}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(t, err)
	d.idp.Subject = "3001"

	// signedIn is erin, through the directory, which says it authenticated
	// her at `at` -- or says nothing, for a zero one.
	signedIn := func(t *testing.T, path string, at time.Time) *browser {
		t.Helper()
		d.idp.Claims = map[string]any{}
		if !at.IsZero() {
			d.idp.Claims["auth_time"] = at.Unix()
		}
		b := d.browser(t, "contoso.test")
		code, body := b.do(t, http.MethodGet, path, "", nil)
		require.Equal(t, http.StatusOK, code, body)

		return b
	}
	leaves := func(t *testing.T, b *browser) (int, string) {
		t.Helper()

		return b.rpc(t, "/roster.MeService/Leave", `{"confirm":"erin"}`)
	}

	t.Run("the page asks the directory to ask again", func(t *testing.T) {
		x := require.New(t)

		signedIn(t, "/login?connection=example", time.Now())
		x.False(d.idp.Asked().Has("max_age"), "an ordinary sign-in asked the directory to ask again")

		signedIn(t, "/login?connection=example&again=1", time.Now())
		x.Equal("0", d.idp.Asked().Get("max_age"))
	})

	t.Run("a directory that remembered them is not a moment ago", func(t *testing.T) {
		x := require.New(t)

		code, body := leaves(t, signedIn(t, "/login?connection=example&again=1", time.Now().Add(-time.Hour)))
		x.Equal(http.StatusBadRequest, code, "a sign-in the directory last asked for an hour ago deleted an account: %s", body)
		x.Contains(body, "failed_precondition")
	})

	t.Run("and one that says nothing is no time at all", func(t *testing.T) {
		x := require.New(t)

		code, body := leaves(t, signedIn(t, "/login?connection=example&again=1", time.Time{}))
		x.Equal(http.StatusBadRequest, code, body)
	})

	t.Run("one that asked them again is", func(t *testing.T) {
		x := require.New(t)

		code, body := leaves(t, signedIn(t, "/login?connection=example&again=1", time.Now()))
		x.Equal(http.StatusOK, code, body)
		x.Contains(body, "dateErased")
	})
}

// TestSomebodyDeletesTheirAccountByMail is the road for somebody whose way in
// cannot be a sign-in a few minutes old, in a tenant whose people have no
// password to sign in with again: erin arrives through a directory that says
// nothing about when it asked her -- GitHub, say -- so deleting from the page
// is refused, and the page mails her a link instead. The link signs nobody in;
// clicking it asks for her alias, and only the answer spends it.
func TestSomebodyDeletesTheirAccountByMail(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited())
	ctx := t.Context()
	_, err := d.ungated.Tenant().Patch(ctx, rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
		Config:           rstr.TenantConfig_builder{Leave: true, Password: proto.Bool(false)}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)
	proved(t, d, d.erin, "erin@contoso.com")

	code, body := d.browser(t, "contoso.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"leaveLink":true`)
	x.Contains(body, `"recover":false`, "a tenant with no passwords offered a recovery link")

	// Signed in through a directory that said nothing about when it asked her.
	d.idp.Subject = "3001"
	d.idp.Claims = map[string]any{}
	b := d.browser(t, "contoso.test")
	code, body = b.do(t, http.MethodGet, "/login?connection=example&again=1", "", nil)
	x.Equal(http.StatusOK, code, body)
	code, body = b.rpc(t, "/roster.MeService/Leave", `{"confirm":"erin"}`)
	x.Equal(http.StatusBadRequest, code, body)
	x.Contains(body, "failed_precondition", "deleting is not refused for the reason this road is for")

	asks := func(b *browser, address string) (int, string) {
		return b.do(t, http.MethodPost, "/leave/link", `{"address":"`+address+`"}`,
			func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	}

	// Not to an address that is not hers and proved, and not for nobody.
	code, _ = asks(b, "bob@fabrikam.com")
	x.Equal(http.StatusForbidden, code, "a link was mailed to somebody else's address")
	code, _ = asks(d.browser(t, "contoso.test"), "erin@contoso.com")
	x.Equal(http.StatusUnauthorized, code, "a link was mailed for a browser signed in as nobody")

	// Mailed to the address as roster holds it, whatever the page typed.
	code, body = asks(b, "Erin@Contoso.com")
	x.Equal(http.StatusAccepted, code, body)
	x.Contains(body, `"address":"erin@contoso.com"`)
	x.Empty(d.sent("Erin@Contoso.com"), "mailed to what the request said rather than what roster holds")
	link := d.sent("erin@contoso.com")
	x.Contains(link, "/leave?")
	x.Contains(link, "token=rl_")
	x.Contains(link, "at="+d.contoso.String(), "the link does not name the tenant whose key spends it")

	u, err := url.Parse(link)
	x.NoError(err)
	token, at := u.Query().Get("token"), u.Query().Get("at")
	answers := func(confirm string) (int, string) {
		return d.browser(t, "contoso.test").do(t, http.MethodPost, "/leave?"+url.Values{"at": {at}}.Encode(),
			url.Values{"token": {token}, "confirm": {confirm}}.Encode(),
			func(r *http.Request) { r.Header.Set("Content-Type", "application/x-www-form-urlencoded") })
	}

	t.Run("it signs nobody in", func(t *testing.T) {
		x := require.New(t)

		// At the door a recovery link is redeemed at, which hands over a password.
		code, _ := d.browser(t, "contoso.test").spend(t, strings.Replace(link, "/leave?", "/redeem?", 1))
		x.Equal(http.StatusNotFound, code, "a link that deletes an account handed over a password")

		// And following it is a page, and no session.
		other := d.browser(t, "contoso.test")
		res, err := other.Get(link)
		x.NoError(err)
		page, _ := io.ReadAll(res.Body)
		res.Body.Close()
		x.Equal(http.StatusOK, res.StatusCode, string(page))
		x.Contains(string(page), "Delete your account")
		code, _ = other.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusUnauthorized, code, "a link that deletes an account signed somebody in")
	})

	t.Run("following it spends nothing", func(t *testing.T) {
		x := require.New(t)

		// What a mail client previewing it, or a scanner following every link
		// in a message, does -- twice -- and the account is where it was.
		for range 2 {
			res, err := d.browser(t, "contoso.test").Get(link)
			x.NoError(err)
			res.Body.Close()
			x.Equal(http.StatusOK, res.StatusCode)
		}
		erased, err := d.s.Ent.Holder.Get(ctx, mustUuid(t, d.erin).Uuid())
		x.NoError(err)
		x.Nil(erased.DateErased, "fetching the link deleted the account")
	})

	t.Run("a mistyped alias asks again, and spends nothing", func(t *testing.T) {
		x := require.New(t)

		code, page := answers("eirn")
		x.Equal(http.StatusBadRequest, code, page)
		x.Contains(page, "Delete your account", "the page did not ask again")
		x.Contains(page, `&quot;erin&quot;`, "the page did not say what to type")
	})

	t.Run("and the alias deletes the account", func(t *testing.T) {
		x := require.New(t)

		code, page := answers("erin")
		x.Equal(http.StatusOK, code, page)
		x.Contains(page, "Your account is deleted")

		v, err := d.s.Ent.Holder.Get(ctx, mustUuid(t, d.erin).Uuid())
		x.NoError(err)
		x.NotNil(v.DateErased)
		code, _ = b.rpc(t, "/roster.MeService/Get", `{}`)
		x.Equal(http.StatusUnauthorized, code, "the session that asked for the link went on reaching roster")
	})

	t.Run("once", func(t *testing.T) {
		x := require.New(t)

		code, _ := answers("erin")
		x.Equal(http.StatusNotFound, code, "a link deleted an account twice")
	})
}

// TestNoMailMeansNoLinkThatDeletesAnAccount: a deployment that cannot deliver
// mail offers no such link -- the page is told so, and asking anyway is
// refused before anything is minted -- and the road left is the operator, who
// erases the account (`roster holder erase`).
func TestNoMailMeansNoLinkThatDeletesAnAccount(t *testing.T) {
	x := require.New(t)
	d := serve(t, account.Invited(), func(c *account.Config) { c.Mail = nil })
	ctx := t.Context()
	_, err := d.ungated.Tenant().Patch(ctx, rstr.TenantPatchRequest_builder{
		Ref:              rstr.TenantRef_builder{Id: d.contoso.Bytes()}.Build(),
		Config:           rstr.TenantConfig_builder{Leave: true, Password: proto.Bool(false)}.Build(),
		DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)
	proved(t, d, d.erin, "erin@contoso.com")

	code, body := d.browser(t, "contoso.test").do(t, http.MethodGet, "/providers", "", nil)
	x.Equal(http.StatusOK, code, body)
	x.Contains(body, `"leave":true`)
	x.Contains(body, `"leaveLink":false`, "a page was offered a link nothing can deliver")

	d.idp.Subject = "3001"
	d.idp.Claims = map[string]any{}
	b := d.browser(t, "contoso.test")
	code, body = b.do(t, http.MethodGet, "/login?connection=example", "", nil)
	x.Equal(http.StatusOK, code, body)

	code, body = b.do(t, http.MethodPost, "/leave/link", `{"address":"erin@contoso.com"}`,
		func(r *http.Request) { r.Header.Set("Content-Type", "application/json") })
	x.Equal(http.StatusNotImplemented, code, body)
	x.Contains(body, "whoever runs it can delete yours")

	n, err := d.s.Ent.Link.Query().Count(ctx)
	x.NoError(err)
	x.Zero(n, "a link was minted that nothing could deliver")
}

// proved writes an address on somebody's row and stamps it, below the gate --
// the way `date_verified` is written by whatever did the checking -- because
// a link is the thing under test.
func proved(t *testing.T, d *deployment, who []byte, address string) {
	t.Helper()
	x := require.New(t)

	row, err := d.ungated.Email().Add(t.Context(), rstr.EmailAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: who}.Build(), Address: address,
	}.Build())
	x.NoError(err)
	_, err = d.ungated.Email().Patch(t.Context(), rstr.EmailPatchRequest_builder{
		Ref:          rstr.EmailRef_builder{Id: row.GetId()}.Build(),
		DateVerified: timestamppb.Now(),
		DateUpdated:  row.GetDateUpdated(),
	}.Build())
	x.NoError(err)
}

// mustUuid is an identifier as the database holds it.
func mustUuid(t *testing.T, b []byte) pdid.Id {
	t.Helper()
	v, err := pdid.From(b)
	require.NoError(t, err)

	return v
}
