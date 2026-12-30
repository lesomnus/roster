package signin_test

import (
	"encoding/base32"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/vouch"
	"github.com/lesomnus/roster/server/vouch/vouchtest"
	"github.com/lesomnus/roster/signin"
	"github.com/lesomnus/roster/terminal"
)

const get = "/loft.AssetService/Get"

// place is an app with no issuer: roster, its account app, and the app's own
// server, which says no more than where a terminal signs in.
type place struct {
	t      *testing.T
	e      *rostertest.External
	a      *rostertest.Account
	server string
	file   string
}

func newPlace(t *testing.T, with ...func(*account.Config)) *place {
	t.Helper()
	e := rostertest.NewExternal(t,
		rostertest.Allow(append([]string{rstr.VouchService_Verify_FullMethodName}, relying.ApiMethods...)...),
		rostertest.Serves("/loft.*/*"),
		rostertest.VouchKeys("one:"+base64.StdEncoding.EncodeToString(make([]byte, 32))))
	a := e.Account(t, with...)
	m := http.NewServeMux()
	m.Handle(terminal.WayPath, terminal.Way{Account: a.At, App: "relying"}.Handler())
	s := httptest.NewServer(m)
	t.Cleanup(s.Close)

	return &place{t: t, e: e, a: a, server: s.URL, file: filepath.Join(t.TempDir(), "loft", "sign-in.json")}
}

// client is one run of the command line.
func (p *place) client() *signin.Client {
	p.t.Helper()
	c, err := signin.New(signin.Config{Server: p.server, File: p.file, Http: p.a.Http})
	require.NoError(p.t, err)

	return c
}

func (p *place) open(a signin.Asking) (*signin.Client, *signin.SignIn) {
	p.t.Helper()
	c := p.client()
	in, err := c.Open(p.t.Context(), a)
	require.NoError(p.t, err)

	return c, in
}

// host is where the account app is, as what is typed is sent there.
func (p *place) host() string {
	p.t.Helper()
	u, err := url.Parse(p.a.At)
	require.NoError(p.t, err)

	return u.Host
}

// kim is Kim's password, issued now, and tenant what acme says of its people.
func (p *place) kim() string { return p.e.Password(p.t, p.e.Kim) }

func (p *place) tenant(c *rstr.TenantConfig) {
	p.t.Helper()
	_, err := p.e.Server.Ungated.Tenant().Patch(p.t.Context(), rstr.TenantPatchRequest_builder{
		Ref: rstr.TenantRef_builder{Id: p.e.Acme.Bytes()}.Build(), Config: c, DateUpdatedForce: proto.Bool(true),
	}.Build())
	require.NoError(p.t, err)
}

// app gives Kim an authenticator app that was confirmed, which is when it is
// asked for, and answers its seed. It is confirmed with the step before, so that
// this one's code is unspent.
func (p *place) app(name ...string) []byte {
	p.t.Helper()
	x := require.New(p.t)
	called := strings.Join(name, "")
	ctx, err := p.e.As(p.t.Context())
	x.NoError(err)
	res, err := p.e.Server.Ungated.Credential().Enrol(p.t.Context(), rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Id: p.e.Kim.Bytes()}.Build(), Kind: vouch.KindTotp, Name: called,
	}.Build())
	x.NoError(err)
	seed := seedOf(p.t, res.GetSeed())
	got, err := rstr.NewVouchServiceClient(p.e.Dial(p.t)).Verify(ctx, rstr.VouchVerifyRequest_builder{
		Who:  rstr.VouchWho_builder{Id: p.e.Kim.Bytes()}.Build(),
		Kind: vouch.KindTotp, Name: called, Secret: []byte(vouchtest.CodeBefore(seed)),
	}.Build())
	x.NoError(err)
	x.Contains(got.GetSatisfied(), vouch.KindTotp)

	return seed
}

var recoveryCodes = rstr.TenantConfig_builder{RecoveryCodes: true}.Build()

// recovery is a set of recovery codes of Kim's.
func (p *place) recovery() []string {
	p.t.Helper()
	res, err := p.e.Server.Ungated.Credential().Enrol(p.t.Context(), rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Id: p.e.Kim.Bytes()}.Build(), Kind: vouch.KindRecovery,
	}.Build())
	require.NoError(p.t, err)

	return res.GetCodes()
}

func seedOf(t *testing.T, v string) []byte {
	t.Helper()
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(v)
	require.NoError(t, err)

	return seed
}

func codeOf(seed []byte) string { return vouch.CodeAt(seed, time.Now().Unix()/30) }

// introspects holds the credential that is kept to be a key roster answers the
// app for, as Kim's, allowing no more than `methods`.
func (p *place) introspects(c *signin.Client, methods ...string) {
	p.t.Helper()
	x := require.New(p.t)
	key, err := c.Token(p.t.Context())
	x.NoError(err)
	as, err := p.e.As(p.t.Context())
	x.NoError(err)
	said, err := pdpb.NewTokenServiceClient(p.e.Dial(p.t)).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: key}.Build())
	x.NoError(err)
	x.Equal(p.e.Kim.Bytes(), said.GetId())
	x.ElementsMatch(methods, said.GetGrant().GetActions())
}

// TestAPasswordTypedAtATerminalEndsInAKey: from a terminal, with no browser
// anywhere, Kim's name and password are a key for the app that names nothing
// and has an end, and is hers to roster.
func TestAPasswordTypedAtATerminalEndsInAKey(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	c, in := p.open(signin.Asking{})
	x.Equal(signin.Key, in.Road)

	ways, err := in.Ways(t.Context())
	x.NoError(err)
	x.Equal([]signin.Way{{Kind: signin.Password, Here: true}, {Kind: signin.Browser}}, ways)
	x.NotEmpty(in.Tenant)
	x.Equal(p.host(), in.Host, "what is typed goes to the account app")

	// A wrong one is said as one, and leaves the sign-in to go on with.
	password := p.kim()
	_, err = in.Password(t.Context(), "kim", "not it")
	x.ErrorIs(err, signin.ErrPassword)
	_, err = c.Token(t.Context())
	x.ErrorIs(err, signin.ErrNotSignedIn)

	step, err := in.Password(t.Context(), "kim", password)
	x.NoError(err)
	x.Equal(signin.Step{Next: signin.Done}, step)
	p.introspects(c)

	// A later run finds it, and what can be said of it.
	s, err := p.client().State()
	x.NoError(err)
	x.Equal(signin.Key, s.Road)
	x.Equal(p.e.Kim.String(), s.Subject)
	x.Equal(p.a.At, s.Account)
	x.False(s.Renews)
	x.WithinDuration(time.Now().Add(signin.DefaultLife), s.Ends, time.Minute)

	// And signing in again while signed in is not refused for the key's name.
	_, in = p.open(signin.Asking{})
	step, err = in.Password(t.Context(), "kim", password)
	x.NoError(err)
	x.Equal(signin.Done, step.Next)
}

// TestANarrowedSignInAllowsWhatItWasNarrowedTo, for as long as it was said, and
// is refused in roster's words where the person does not hold it.
func TestANarrowedSignInAllowsWhatItWasNarrowedTo(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	asking := signin.Asking{Allow: []string{get}, Name: "laptop", Life: time.Hour}
	password := p.kim()

	_, in := p.open(asking)
	_, err := in.Password(t.Context(), "kim", password)
	var no *signin.Refused
	x.ErrorAs(err, &no)
	x.Contains(no.Words, "more than you hold")

	p.e.Bind(t, p.e.Role(t, "staff", get), p.e.Kim, nil)
	c, in := p.open(asking)
	step, err := in.Password(t.Context(), "kim", password)
	x.NoError(err)
	x.Equal(signin.Done, step.Next)
	p.introspects(c, get)
	s, err := c.State()
	x.NoError(err)
	x.Equal("laptop", s.Name)
	x.WithinDuration(time.Now().Add(time.Hour), s.Ends, time.Minute)
}

// TestACodeIsAskedForBesideThePassword: with an authenticator app, a password is
// half of it; a wrong code spends the password, and the right one, or a recovery
// code in its place, ends in a key.
func TestACodeIsAskedForBesideThePassword(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.tenant(recoveryCodes)
	seed := p.app()
	set := p.recovery()
	password := p.kim()

	c, in := p.open(signin.Asking{})
	step, err := in.Password(t.Context(), "kim", password)
	x.NoError(err)
	x.Equal(signin.Prove, step.Next)
	kinds := []string{}
	for _, f := range step.Factors {
		x.True(f.Here, f.Kind)
		kinds = append(kinds, f.Kind)
	}
	x.ElementsMatch([]string{signin.Totp, signin.Recovery}, kinds)

	_, err = in.Prove(t.Context(), signin.Totp, "", "000000")
	x.ErrorIs(err, signin.ErrCode)
	_, err = in.Prove(t.Context(), signin.Totp, "", codeOf(seed))
	x.ErrorIs(err, signin.ErrCode, "the password was spent with the wrong code")
	_, err = c.Token(t.Context())
	x.ErrorIs(err, signin.ErrNotSignedIn)

	_, err = in.Password(t.Context(), "kim", password)
	x.NoError(err)
	code := codeOf(seed)
	step, err = in.Prove(t.Context(), signin.Totp, "", code[:3]+" "+code[3:]+"\n")
	x.NoError(err)
	x.Equal(signin.Done, step.Next)
	p.introspects(c)

	c, in = p.open(signin.Asking{})
	_, err = in.Password(t.Context(), "kim", password)
	x.NoError(err)
	step, err = in.Prove(t.Context(), signin.Recovery, "", set[0])
	x.NoError(err)
	x.Equal(signin.Done, step.Next)
	p.introspects(c)
}

// TestAnAuthenticatorAppIsSetUpAtTheTerminal: where the tenant asks for a second
// proof and Kim has none, the password is answered what an app needs, and the
// app's first code ends the sign-in.
func TestAnAuthenticatorAppIsSetUpAtTheTerminal(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.tenant(rstr.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build())

	c, in := p.open(signin.Asking{})
	step, err := in.Password(t.Context(), "kim", p.kim())
	x.NoError(err)
	x.Equal(signin.SetUp, step.Next)
	x.Contains(step.SetUp.Uri, "otpauth://totp/")
	x.Len(step.SetUp.Codes, vouch.RecoveryCodes)
	x.Len(step.Factors, 1)

	step, err = in.Prove(t.Context(), step.Factors[0].Kind, step.Factors[0].Name, codeOf(seedOf(t, step.SetUp.Secret)))
	x.NoError(err)
	x.Equal(signin.Done, step.Next)
	p.introspects(c)
}

// TestAnAppSetUpIsTheirsThoughWhatFollowsItsCodeFails: the code taken is a
// [*signin.Proved], around what the hop after it was refused, and a wrong code
// is no such thing.
func TestAnAppSetUpIsTheirsThoughWhatFollowsItsCodeFails(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	p.tenant(rstr.TenantConfig_builder{SecondFactor: true, RecoveryCodes: true}.Build())
	password := p.kim()

	// Narrowed to what Kim does not hold, which the account app refuses
	// after the code.
	_, in := p.open(signin.Asking{Allow: []string{get}})
	step, err := in.Password(t.Context(), "kim", password)
	x.NoError(err)
	x.Equal(signin.SetUp, step.Next)
	_, err = in.Prove(t.Context(), step.Factors[0].Kind, step.Factors[0].Name, "000000")
	x.ErrorIs(err, signin.ErrCode)
	var proved *signin.Proved
	x.False(errors.As(err, &proved), "a code that was not taken was taken")

	step, err = in.Password(t.Context(), "kim", password)
	x.NoError(err)
	x.Equal(signin.SetUp, step.Next)
	seed, codes := seedOf(t, step.SetUp.Secret), step.SetUp.Codes
	_, err = in.Prove(t.Context(), step.Factors[0].Kind, step.Factors[0].Name, codeOf(seed))
	x.ErrorAs(err, &proved)
	var no *signin.Refused
	x.ErrorAs(err, &no, "what it wraps is read through it")
	x.Equal(http.StatusForbidden, no.Status)
	x.Contains(err.Error(), "more than you hold")

	// The app is hers, and so are the codes.
	c, in := p.open(signin.Asking{})
	step, err = in.Password(t.Context(), "kim", password)
	x.NoError(err)
	x.Equal(signin.Prove, step.Next)
	kinds := []string{}
	for _, f := range step.Factors {
		kinds = append(kinds, f.Kind)
	}
	x.ElementsMatch([]string{signin.Totp, signin.Recovery}, kinds)
	step, err = in.Prove(t.Context(), signin.Recovery, "", codes[0])
	x.NoError(err)
	x.Equal(signin.Done, step.Next)
	p.introspects(c)
}

// TestABrowsersWayIsBegunInOneRunAndFinishedInAnother.
func TestABrowsersWayIsBegunInOneRunAndFinishedInAnother(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	_, err := p.client().Resume()
	x.ErrorIs(err, signin.ErrNothingPending)

	_, in := p.open(signin.Asking{})
	code, err := in.Browser(t.Context())
	x.NoError(err)
	x.True(code.Fresh)
	x.Contains(code.Best(), code.Code)
	x.True(code.Expires.After(time.Now()))

	// Asked for again, it is the same one; asked for otherwise, another.
	_, in = p.open(signin.Asking{})
	again, err := in.Browser(t.Context())
	x.NoError(err)
	x.False(again.Fresh)
	x.Equal(code.Code, again.Code)

	in, err = p.client().Resume()
	x.NoError(err)
	x.ErrorIs(in.Wait(t.Context(), time.Now().Add(100*time.Millisecond)), signin.ErrPending)

	p.a.Approve(t, code.Code, p.e.Kim)
	c := p.client()
	in, err = c.Resume()
	x.NoError(err)
	x.NoError(in.Wait(t.Context(), time.Now().Add(time.Minute)))
	p.introspects(c)
	_, err = c.Resume()
	x.ErrorIs(err, signin.ErrNothingPending)

	_, in = p.open(signin.Asking{Name: "laptop"})
	code, err = in.Browser(t.Context())
	x.NoError(err)
	x.True(code.Fresh)
	was, err := c.Token(t.Context())
	x.NoError(err)
	p.a.Deny(t, code.Code, p.e.Kim)
	x.ErrorIs(in.Wait(t.Context(), time.Time{}), signin.ErrDeclined)
	// The sign-in that was there is there. At roster it is over, since `Deny`
	// signs Kim in by a password issued now, which ends what was before it.
	is, err := c.Token(t.Context())
	x.NoError(err)
	x.Equal(was, is)
}

// TestALocalBrowserIsHandedTheAddress, and nothing opens one but the caller.
func TestALocalBrowserIsHandedTheAddress(t *testing.T) {
	x := require.New(t)
	p := newPlace(t)
	c, in := p.open(signin.Asking{})
	x.NoError(in.Local(t.Context(), func(code signin.Code) error {
		p.a.Approve(t, code.Code, p.e.Kim)

		return nil
	}))
	p.introspects(c)
}

// TestAnAddressRoutedToADirectoryIsToldWhere: no password was checked, and it is
// not said to be a wrong one.
func TestAnAddressRoutedToADirectoryIsToldWhere(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	p := newPlace(t)
	s := p.e.Server.Ungated
	acme := rstr.TenantRef_builder{Id: p.e.Acme.Bytes()}.Build()
	_, err := s.Connection().Add(ctx, rstr.ConnectionAddRequest_builder{
		Tenant: acme, Name: "entra", Issuer: "https://login.example.com", ClientId: "acme",
	}.Build())
	x.NoError(err)
	_, err = s.MailDomain().Add(ctx, rstr.MailDomainAddRequest_builder{Tenant: acme, Name: "acme.example", Provider: "entra"}.Build())
	x.NoError(err)
	p.tenant(rstr.TenantConfig_builder{RoutedOnly: true}.Build())

	_, in := p.open(signin.Asking{})
	_, err = in.Password(ctx, "kim@acme.example", "whatever")
	var routed *signin.Routed
	x.ErrorAs(err, &routed)
	x.Equal("entra", routed.Connection)
	x.NotEmpty(routed.Said)

	ways, err := in.Ways(ctx)
	x.NoError(err)
	x.Contains(ways, signin.Way{Kind: signin.Directory, Name: "entra", Issuer: "https://login.example.com"})
}

// TestTerminalsOffIsSaidBeforeAnybodyTypes, on every way.
func TestTerminalsOffIsSaidBeforeAnybodyTypes(t *testing.T) {
	x := require.New(t)
	p := newPlace(t, func(c *account.Config) { c.Terminal = false })
	_, in := p.open(signin.Asking{})
	_, err := in.Ways(t.Context())
	x.ErrorIs(err, signin.ErrTerminalOff)
	_, err = in.Password(t.Context(), "kim", "whatever")
	x.ErrorIs(err, signin.ErrTerminalOff)
	_, err = in.Browser(t.Context())
	x.ErrorIs(err, signin.ErrTerminalOff)
}
