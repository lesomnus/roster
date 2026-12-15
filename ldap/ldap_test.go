package ldap_test

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"encoding/base64"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	goldap "github.com/go-ldap/ldap/v3"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	entmigrate "github.com/lesomnus/roster/internal/ent/migrate"
	"github.com/lesomnus/roster/ldap"
	"github.com/lesomnus/roster/ldap/wire"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
	"github.com/lesomnus/roster/server/vouch"
)

// The methods the directory's key holds: what a directory reads, and
// `Verify` for the deployments that bind with passwords.
var reads = []string{
	"/roster.TenantService/Get",
	"/roster.HolderService/Get", "/roster.HolderService/List", "/roster.HolderService/Search",
	"/roster.EmailService/Get", "/roster.EmailService/List", "/roster.PhoneService/List", "/roster.RelationService/List",
	"/roster.GroupService/Get", "/roster.GroupService/List", "/roster.GroupMembershipService/List",
	"/roster.SiteService/Get", "/roster.SiteService/List",
	"/roster.TeamService/Get", "/roster.TeamService/List", "/roster.TeamMembershipService/List",
	"/roster.VouchService/Verify",
}

const (
	password = "correct horse battery staple"
	kimDN    = "uid=kim,ou=people,o=contoso"
	leeDN    = "uid=lee,ou=people,o=contoso"
	peopleDN = "ou=people,o=contoso"
	// The seeded administrator is a person in the tree too. The directory's
	// own holder is not: it would be this name, and no entry has it
	// (`TestAMachineIsNotAPersonInTheDirectory`).
	adminDN     = "uid=admin,ou=people,o=contoso"
	directoryDN = "uid=directory,ou=people,o=contoso"
	contosoDN   = "o=contoso"
)

// deployment is a roster fronting two operators and the directory in front of
// both. contoso has kim (a password and an authenticator app, an app password
// for her NAS, two addresses of which one is verified), lee (a password, an
// app password) and park (disabled); fabrikam has a kim of its own.
type deployment struct {
	s      *cmd.Server
	roster string
	keys   map[string]string
	kimKey string // kim's app password

	// deployed is the directory's one deployment key, nominated in both
	// tenants as their `directory` holder -- what [deployment.serve] hands the
	// directory unless a test asks for [perTenant] (#76).
	deployed string
	leeKey   string // lee's

	contoso, fabrikam pdid.Id
	kim, lee, park    []byte

	// fabrikam's own kim, and their app password: somebody bound in the other
	// tenant, which a bind holds a connection to.
	otherKim    []byte
	otherKimKey string
}

func stand(t *testing.T) *deployment {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()

	drv, dsn := pdtest.DB(t)
	cdrv, cdsn := pdtest.DB(t)
	seal := make([]byte, 32)
	_, err := rand.Read(seal)
	x.NoError(err)

	s, err := cmd.Build(ctx, cmd.Config{
		Db:      config.DbConfig{Driver: drv, Dsn: dsn},
		Watch:   config.WatchConfig{Broker: config.BrokerMemory},
		Control: cmd.ControlConfig{Db: config.DbConfig{Driver: cdrv, Dsn: cdsn}},
		Vouch:   cmd.VouchConfig{Keys: []string{"one:" + base64.StdEncoding.EncodeToString(seal)}},
	})
	x.NoError(err)
	t.Cleanup(func() { s.Close() })
	x.NoError(entmigrate.NewSchema(s.Drv).Create(ctx))
	x.NoError(entmigrate.NewSchema(s.Control.Drv).Create(ctx))
	_, err = cmd.Seed(ctx, s, cmd.Seeding{Tenant: "contoso", Holder: "admin", Operator: "ops"})
	x.NoError(err)

	d := &deployment{s: s, keys: map[string]string{}}
	for _, alias := range []string{"contoso", "fabrikam"} {
		var tn *rstr.Tenant
		if alias == "contoso" {
			tn, err = s.Ungated.Tenant().Get(ctx, rstr.TenantGetRequest_builder{Ref: rstr.TenantRef_builder{Alias: proto.String(alias)}.Build()}.Build())
		} else {
			tn, err = s.Ungated.Tenant().Add(ctx, rstr.TenantAddRequest_builder{Alias: alias, Name: "Fabrikam Inc"}.Build())
		}
		x.NoError(err)
		id, err := pdid.From(tn.GetId())
		x.NoError(err)
		if alias == "contoso" {
			d.contoso = id
		} else {
			d.fabrikam = id
		}
		d.keys[alias] = d.service(t, id, "directory", reads)
	}

	// And the shape since #76: one deployment key, allowed as itself only to
	// find its nominations, answered in each tenant as its `directory`.
	borrower, err := cmd.HolderNamed(ctx, s.Control, "directory")
	x.NoError(err)
	token, sum, err := keys.Mint(keys.PrefixDeployment)
	x.NoError(err)
	_, err = s.Control.Ungated.ApiKey().Add(ctx, rstr.ApiKeyAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: borrower.Bytes()}.Build(), Alias: "directory", Secret: sum,
		Methods: []string{rstr.NominationService_List_FullMethodName},
	}.Build())
	x.NoError(err)
	d.deployed = token
	for _, in := range []pdid.Id{d.contoso, d.fabrikam} {
		at := rstr.TenantRef_builder{Id: in.Bytes()}.Build()
		h, err := s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
			Ref:    rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{Alias: proto.String("directory"), Tenant: at}.Build()}.Build(),
			Select: rstr.HolderSelect_builder{}.Build(),
		}.Build())
		x.NoError(err)
		_, err = s.Ungated.Nomination().Add(ctx, rstr.NominationAddRequest_builder{
			Tenant: at, BorrowerId: borrower.Bytes(), Name: "directory",
			ActsAs: rstr.HolderRef_builder{Id: h.GetId()}.Build(),
		}.Build())
		x.NoError(err)
	}

	d.kim = d.person(t, d.contoso, "kim", "Kim Minji", &rstr.Profile{}, func(p *rstr.Profile) {
		p.SetDisplayName("Minji")
		p.SetDepartment("Platform")
		p.SetEmployeeNo("1001")
		p.SetLocale("ko")
	})
	d.lee = d.person(t, d.contoso, "lee", "Lee Junho", &rstr.Profile{}, func(p *rstr.Profile) {
		p.SetDepartment("Payroll")
		p.SetEmployeeNo("1002")
	})
	d.park = d.person(t, d.contoso, "park", "Park Left", nil, nil)
	d.otherKim = d.person(t, d.fabrikam, "kim", "Kim Other", nil, nil)

	// kim: a verified address and an unverified one, a password, and an
	// authenticator app confirmed by one code.
	d.email(t, d.kim, "kim@contoso.example", true)
	d.email(t, d.kim, "kim.old@contoso.example", false)
	// kim reports to lee, as contoso's directory would say it; and lee is
	// something else to kim, which is not reporting to her.
	for _, v := range []struct {
		holder, other []byte
		label         string
	}{{d.kim, d.lee, "manager"}, {d.lee, d.kim, "mentor"}} {
		_, err := d.s.Ungated.Relation().Add(ctx, rstr.RelationAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: v.holder}.Build(),
			Other:  rstr.HolderRef_builder{Id: v.other}.Build(),
			Labels: map[string]string{v.label: ""},
		}.Build())
		x.NoError(err)
	}
	// And where she is reached: a desk and a mobile -- and the desk again as
	// her `other`, which is the same attribute here and so one value of it.
	for _, n := range []struct{ kind, number string }{
		{"work", "+82 2-123-4567"}, {"mobile", "010-0000-0000"}, {"other", "+82 2-123-4567"},
	} {
		_, err := d.s.Ungated.Phone().Add(ctx, rstr.PhoneAddRequest_builder{
			Holder: rstr.HolderRef_builder{Id: d.kim}.Build(), Number: n.number, Kind: n.kind,
		}.Build())
		x.NoError(err)
	}
	d.setPassword(t, d.kim)
	res, err := s.Ungated.Credential().Enrol(ctx, rstr.CredentialEnrolRequest_builder{
		Holder: rstr.HolderRef_builder{Id: d.kim}.Build(), Kind: vouch.KindTotp,
	}.Build())
	x.NoError(err)
	seed, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(res.GetSeed())
	x.NoError(err)

	// lee: a password. park: gone.
	d.setPassword(t, d.lee)
	_, err = s.Ungated.Holder().Disable(ctx, rstr.HolderDisableRequest_builder{Ref: rstr.HolderRef_builder{Id: d.park}.Build()}.Build())
	x.NoError(err)

	// Where people are: a site with a team kim is on, a team with no site lee
	// is on, and a group with lee and park -- park disabled, so a member the
	// tree must not name.
	seoul := d.site(t, d.contoso, "seoul", "Seoul office")
	d.member(t, d.kim, seoul)
	platform := d.team(t, d.contoso, seoul, "platform", "Platform engineering")
	d.onTeam(t, d.kim, platform)
	nomads := d.team(t, d.contoso, nil, "nomads", "No fixed desk")
	d.onTeam(t, d.lee, nomads)
	payroll := d.group(t, d.contoso, "payroll", "Payroll readers")
	d.inGroup(t, d.lee, payroll)
	d.inGroup(t, d.park, payroll)

	// App passwords: a key on the person's own row, `Me.Get` and nothing else.
	d.kimKey = d.key(t, d.kim, "nas", []string{"/roster.MeService/Get"})
	d.leeKey = d.key(t, d.lee, "jenkins", []string{"/roster.MeService/Get"})
	d.otherKimKey = d.key(t, d.otherKim, "nas", []string{"/roster.MeService/Get"})

	// roster on the wire.
	g, err := s.Grpc(ctx, cmd.Config{})
	x.NoError(err)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	go func() { _ = g.Serve(l) }()
	t.Cleanup(func() { g.Stop() })
	d.roster = l.Addr().String()

	// Confirm kim's authenticator over the wire, as the account app would:
	// until a code has been verified against it, it is a seed and not a factor.
	conn := dialRoster(t, d.roster)
	got, err := rstr.NewVouchServiceClient(conn).Verify(bearing(ctx, d.keys["contoso"]), rstr.VouchVerifyRequest_builder{
		Who: rstr.VouchWho_builder{Id: d.kim}.Build(), Kind: vouch.KindTotp,
		Secret: []byte(vouch.CodeAt(seed, time.Now().Unix()/30)),
	}.Build())
	x.NoError(err)
	// Not `ok`: she has a password too, so one factor proved is a sign-in
	// half done. `satisfied` is what says the code was accepted.
	x.Contains(got.GetSatisfied(), vouch.KindTotp, "the authenticator was not confirmed: %v", got)

	return d
}

func (d *deployment) service(t *testing.T, in pdid.Id, alias string, methods []string) string {
	t.Helper()
	x := require.New(t)
	ctx := t.Context()
	at := rstr.TenantRef_builder{Id: in.Bytes()}.Build()

	h, err := d.s.Ungated.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: at, Alias: alias}.Build())
	x.NoError(err)
	role, err := d.s.Ungated.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: at, Alias: alias, Methods: methods}.Build())
	x.NoError(err)
	_, err = d.s.Ungated.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Holder: rstr.HolderRef_builder{Id: h.GetId()}.Build(),
	}.Build())
	x.NoError(err)

	return d.key(t, h.GetId(), alias, methods)
}

func (d *deployment) key(t *testing.T, holder []byte, alias string, methods []string) string {
	t.Helper()
	x := require.New(t)

	token, sum, err := keys.Mint(keys.PrefixTenant)
	x.NoError(err)
	_, err = d.s.Ungated.ApiKey().Add(t.Context(), rstr.ApiKeyAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: holder}.Build(), Alias: alias, Secret: sum, Methods: methods,
	}.Build())
	x.NoError(err)

	return token
}

func (d *deployment) person(t *testing.T, in pdid.Id, alias, name string, p *rstr.Profile, fill func(*rstr.Profile)) []byte {
	t.Helper()
	if fill != nil {
		fill(p)
	}
	v, err := d.s.Ungated.Holder().Add(t.Context(), rstr.HolderAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: in.Bytes()}.Build(), Alias: alias, Name: name, Profile: p,
	}.Build())
	require.NoError(t, err)

	return v.GetId()
}

func (d *deployment) site(t *testing.T, in pdid.Id, alias, name string) []byte {
	t.Helper()
	v, err := d.s.Ungated.Site().Add(t.Context(), rstr.SiteAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: in.Bytes()}.Build(), Alias: alias, Name: name,
	}.Build())
	require.NoError(t, err)

	return v.GetId()
}

func (d *deployment) member(t *testing.T, holder, site []byte) {
	t.Helper()
	_, err := d.s.Ungated.SiteMembership().Add(t.Context(), rstr.SiteMembershipAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: holder}.Build(), Site: rstr.SiteRef_builder{Id: site}.Build(),
	}.Build())
	require.NoError(t, err)
}

func (d *deployment) team(t *testing.T, in pdid.Id, site []byte, alias, name string) []byte {
	t.Helper()
	req := rstr.TeamAddRequest_builder{Tenant: rstr.TenantRef_builder{Id: in.Bytes()}.Build(), Alias: alias, Name: name}
	if site != nil {
		req.Site = rstr.SiteRef_builder{Id: site}.Build()
	}
	v, err := d.s.Ungated.Team().Add(t.Context(), req.Build())
	require.NoError(t, err)

	return v.GetId()
}

func (d *deployment) onTeam(t *testing.T, holder, team []byte) {
	t.Helper()
	_, err := d.s.Ungated.TeamMembership().Add(t.Context(), rstr.TeamMembershipAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: holder}.Build(), Team: rstr.TeamRef_builder{Id: team}.Build(),
	}.Build())
	require.NoError(t, err)
}

func (d *deployment) group(t *testing.T, in pdid.Id, alias, name string) []byte {
	t.Helper()
	v, err := d.s.Ungated.Group().Add(t.Context(), rstr.GroupAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: in.Bytes()}.Build(), Alias: alias, Name: name,
	}.Build())
	require.NoError(t, err)

	return v.GetId()
}

func (d *deployment) inGroup(t *testing.T, holder, group []byte) {
	t.Helper()
	_, err := d.s.Ungated.GroupMembership().Add(t.Context(), rstr.GroupMembershipAddRequest_builder{
		Holder: rstr.HolderRef_builder{Id: holder}.Build(), Group: rstr.GroupRef_builder{Id: group}.Build(),
	}.Build())
	require.NoError(t, err)
}

func (d *deployment) email(t *testing.T, holder []byte, address string, verified bool) {
	t.Helper()
	req := rstr.EmailAddRequest_builder{Holder: rstr.HolderRef_builder{Id: holder}.Build(), Address: address}
	if verified {
		req.DateVerified = timestamppb.Now()
	}
	_, err := d.s.Ungated.Email().Add(t.Context(), req.Build())
	require.NoError(t, err)
}

func (d *deployment) setPassword(t *testing.T, holder []byte) {
	t.Helper()
	_, err := d.s.Ungated.Credential().Set(t.Context(), rstr.CredentialSetRequest_builder{
		Holder: rstr.HolderRef_builder{Id: holder}.Build(), Secret: []byte(password),
	}.Build())
	require.NoError(t, err)
}

// serve stands the directory up in the mode given and dials it.
func (d *deployment) serve(t *testing.T, mode ldap.Mode, with func(*ldap.Config)) *goldap.Conn {
	t.Helper()
	x := require.New(t)

	cfg := ldap.Config{Roster: d.roster, Insecure: true, Key: d.deployed, Bind: mode}
	if with != nil {
		with(&cfg)
	}
	dir, err := ldap.New(t.Context(), cfg)
	x.NoError(err)
	t.Cleanup(func() { dir.Close() })

	l, err := net.Listen("tcp", "127.0.0.1:0")
	x.NoError(err)
	s := &wire.Server{Handler: dir.Handler()}
	go func() { _ = s.Serve(l) }()
	t.Cleanup(func() { l.Close(); s.Close() })

	c, err := goldap.DialURL("ldap://" + l.Addr().String())
	x.NoError(err)
	t.Cleanup(func() { c.Close() })

	return c
}

func search(t *testing.T, c *goldap.Conn, base string, scope int, filter string, attrs ...string) []*goldap.Entry {
	t.Helper()
	res, err := c.Search(goldap.NewSearchRequest(base, scope, goldap.NeverDerefAliases, 0, 0, false, filter, attrs, nil))
	require.NoError(t, err, filter)

	return res.Entries
}

func dns(entries []*goldap.Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.DN
	}

	return out
}

func TestAnAppPasswordBindsItsOwnerAndNobodyElse(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	c := d.serve(t, ldap.BindKey, nil)

	x.NoError(c.Bind(kimDN, d.kimKey))
	who, err := c.WhoAmI(nil)
	x.NoError(err)
	x.Equal("dn:"+kimDN, who.AuthzID)

	for name, try := range map[string]struct{ dn, pw string }{
		"somebody else's key":           {kimDN, d.leeKey},
		"a key that is not one":         {kimDN, "rt_" + strings.Repeat("x", 40)},
		"the wrong suffix":              {"uid=kim,ou=people,o=fabrikam", d.kimKey},
		"a name that is not a person's": {"cn=kim,ou=people,o=contoso", d.kimKey},
		"the directory's own key":       {kimDN, d.keys["contoso"]},
	} {
		t.Run(name, func(t *testing.T) {
			err := c.Bind(try.dn, try.pw)
			require.True(t, goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials), "%v", err)
		})
	}

	t.Run("an unauthenticated bind is refused rather than taken as anonymous", func(t *testing.T) {
		err := c.UnauthenticatedBind(kimDN)
		require.True(t, goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials), "%v", err)
	})

	t.Run("and a password is refused in this mode, with a hint", func(t *testing.T) {
		x := require.New(t)
		err := c.Bind(leeDN, password)
		x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials), "%v", err)
		x.Contains(err.Error(), "app password")
	})
}

func TestAPasswordBindStopsAtASecondFactor(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	c := d.serve(t, ldap.BindPassword, nil)

	x.NoError(c.Bind(leeDN, password), "lee has a password and nothing else")

	err := c.Bind(leeDN, "not it")
	x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials), "%v", err)

	// kim's password is right, and she has an authenticator app: roster
	// answers a continuation rather than `ok`, and there is no second form
	// here to spend it on. Refused, with the same code a wrong password gets.
	err = c.Bind(kimDN, password)
	x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials), "a second factor was walked around: %v", err)
	x.Contains(err.Error(), "second factor")

	t.Run("in password mode an app password is refused", func(t *testing.T) {
		err := c.Bind(kimDN, d.kimKey)
		require.True(t, goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials), "%v", err)
	})

	t.Run("and either takes both", func(t *testing.T) {
		x := require.New(t)
		c := d.serve(t, ldap.BindEither, nil)
		x.NoError(c.Bind(leeDN, password))
		x.NoError(c.Bind(kimDN, d.kimKey))
		err := c.Bind(kimDN, password)
		x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials), "%v", err)
	})
}

// perTenant serves the directory with a tenant key per tenant instead of one
// deployment key: a tenant running its own copy, held once per tenant.
func perTenant(c *ldap.Config) { c.Key, c.Keys = "", nil }

// TestATenantKeyPerTenantStillServesEachSuffix is the shape the deployment key
// replaced for a roster operator (#76), kept for what it still is.
// otherKimDN is fabrikam's kim, who is not contoso's.
const otherKimDN = "uid=kim,ou=people,o=fabrikam"

func TestATenantKeyPerTenantStillServesEachSuffix(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	c := d.serve(t, ldap.BindKey, func(c *ldap.Config) { perTenant(c); c.Keys = d.keys })

	x.NoError(c.Bind(kimDN, d.kimKey))
	got := search(t, c, contosoDN, goldap.ScopeWholeSubtree, "(uid=lee)", "cn")
	x.Equal([]string{leeDN}, dns(got))

	// And fabrikam, to somebody bound there.
	x.NoError(c.Bind(otherKimDN, d.otherKimKey))
	got = search(t, c, "o=fabrikam", goldap.ScopeWholeSubtree, "(uid=kim)", "cn")
	x.Equal([]string{otherKimDN}, dns(got))
}

func TestASuffixIsATenant(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	c := d.serve(t, ldap.BindKey, nil)

	// Before a bind the root names no tenant: a suffix is a tenant's name, and
	// listing every one this process fronts told anybody who its customers are.
	root := search(t, c, "", goldap.ScopeBaseObject, "(objectClass=*)", "+")
	x.Len(root, 1)
	x.Empty(root[0].GetAttributeValues("namingContexts"))

	x.NoError(c.Bind(kimDN, d.kimKey))
	root = search(t, c, "", goldap.ScopeBaseObject, "(objectClass=*)", "+")
	x.Equal([]string{"o=contoso"}, root[0].GetAttributeValues("namingContexts"))

	contoso := search(t, c, contosoDN, goldap.ScopeWholeSubtree, "(uid=kim)", "entryUUID")
	x.Equal([]string{kimDN}, dns(contoso))

	// A bind is to one tenant. The other's suffix is not there for somebody
	// bound in this one -- it was, and a person in contoso read fabrikam's
	// people -- and the whole server is this tenant.
	_, err := c.Search(goldap.NewSearchRequest("o=fabrikam", goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 0, false, "(uid=kim)", []string{"entryUUID"}, nil))
	x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultNoSuchObject), "contoso's kim read fabrikam: %v", err)
	all := search(t, c, "", goldap.ScopeWholeSubtree, "(objectClass=inetOrgPerson)", "uid")
	x.ElementsMatch([]string{kimDN, leeDN, adminDN}, dns(all))

	// And the same process serves fabrikam, each under its own name, to
	// somebody bound there.
	x.NoError(c.Bind(otherKimDN, d.otherKimKey))
	fabrikam := search(t, c, "o=fabrikam", goldap.ScopeWholeSubtree, "(uid=kim)", "entryUUID")
	x.Equal([]string{otherKimDN}, dns(fabrikam))
	x.NotEqual(contoso[0].GetAttributeValue("entryUUID"), fabrikam[0].GetAttributeValue("entryUUID"), "two kims, one row")
	_, err = c.Search(goldap.NewSearchRequest(contosoDN, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 0, false, "(uid=kim)", []string{"entryUUID"}, nil))
	x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultNoSuchObject), "fabrikam's kim read contoso: %v", err)

	t.Run("a suffix renamed is the same tenant", func(t *testing.T) {
		x := require.New(t)
		c := d.serve(t, ldap.BindKey, func(c *ldap.Config) { c.Bases = map[string]string{"contoso": "dc=contoso,dc=example"} })
		x.NoError(c.Bind("uid=kim,ou=people,dc=contoso,dc=example", d.kimKey))
		got := search(t, c, "dc=contoso,dc=example", goldap.ScopeWholeSubtree, "(uid=lee)", "cn")
		x.Equal([]string{"uid=lee,ou=people,dc=contoso,dc=example"}, dns(got))
		err := c.Bind(kimDN, d.kimKey)
		x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials), "the old suffix still binds: %v", err)
	})

	t.Run("a base outside every suffix is no such object", func(t *testing.T) {
		_, err := c.Search(goldap.NewSearchRequest("o=nobody", goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", nil, nil))
		require.True(t, goldap.IsErrorWithCode(err, goldap.LDAPResultNoSuchObject), "%v", err)
	})

	t.Run("and nothing below the root is read unbound", func(t *testing.T) {
		c := d.serve(t, ldap.BindKey, nil)
		_, err := c.Search(goldap.NewSearchRequest(contosoDN, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", nil, nil))
		require.True(t, goldap.IsErrorWithCode(err, goldap.LDAPResultInsufficientAccessRights), "%v", err)
	})
}

func TestAFilterIsARosterRead(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	c := d.serve(t, ldap.BindKey, nil)
	x.NoError(c.Bind(kimDN, d.kimKey))

	for filter, want := range map[string][]string{
		"(uid=kim)":                                    {kimDN},
		"(uid=KIM)":                                    {kimDN},
		"(cn=*inj*)":                                   {kimDN},
		"(cn=Min*)":                                    {kimDN},
		"(cn=Lee*)":                                    {leeDN},
		"(displayName=minji)":                          {kimDN},
		"(departmentNumber=Payroll)":                   {leeDN},
		"(employeeNumber=1001)":                        {kimDN},
		"(mobile=010*)":                                {kimDN},
		"(manager=" + leeDN + ")":                      {kimDN},
		"(telephoneNumber=+82 2-123-4567)":             {kimDN},
		"(mail=kim@contoso.example)":                   {kimDN},
		"(mail=KIM@contoso.example)":                   {kimDN},
		"(mail=kim.old@contoso.example)":               {},
		"(mail=*)":                                     {kimDN},
		"(&(objectClass=inetOrgPerson)(!(mail=*)))":    {leeDN, adminDN},
		"(|(uid=lee)(cn~=nobody))":                     {leeDN},
		"(cn~=kim)":                                    {},
		"(&(uid=kim)(departmentNumber=Payroll))":       {},
		"(objectClass=inetOrgPerson)":                  {kimDN, leeDN, adminDN},
		"(uid=park)":                                   {},
		"(&(objectClass=person)(|(uid=kim)(uid=lee)))": {kimDN, leeDN},
		"(sn=Minji)":                                   {kimDN},
		"(preferredLanguage=ko)":                       {kimDN},
		"(memberOf=cn=payroll,ou=groups,o=contoso)":    {leeDN},
		"(memberOf=CN=Payroll,OU=Groups,O=Contoso)":    {leeDN},
		"(memberOf=cn=platform,ou=teams,ou=seoul,ou=sites,o=contoso)":      {kimDN},
		"(memberOf=cn=nomads,ou=teams,o=contoso)":                          {leeDN},
		"(memberOf=cn=nobody,ou=groups,o=contoso)":                         {},
		"(memberOf=cn=payroll,ou=groups,o=fabrikam)":                       {},
		"(&(memberOf=cn=payroll,ou=groups,o=contoso)(departmentNumber=x))": {},
	} {
		t.Run(filter, func(t *testing.T) {
			got := search(t, c, peopleDN, goldap.ScopeSingleLevel, filter, "1.1")
			require.ElementsMatch(t, want, dns(got))
		})
	}

	t.Run("the attributes of a person", func(t *testing.T) {
		x := require.New(t)
		got := search(t, c, kimDN, goldap.ScopeBaseObject, "(objectClass=*)")
		x.Len(got, 1)
		e := got[0]
		x.ElementsMatch([]string{"top", "person", "organizationalPerson", "inetOrgPerson"}, e.GetAttributeValues("objectClass"))
		x.Equal("kim", e.GetAttributeValue("uid"))
		x.Equal("Minji", e.GetAttributeValue("cn"), "what she is called now, which is not the name she was added with")
		x.Equal("Minji", e.GetAttributeValue("sn"))
		x.Equal("Minji", e.GetAttributeValue("displayName"))
		x.Equal([]string{"kim@contoso.example"}, e.GetAttributeValues("mail"), "an unverified address was published")
		x.Equal("1001", e.GetAttributeValue("employeeNumber"))
		x.Equal("Platform", e.GetAttributeValue("departmentNumber"))
		x.Equal([]string{"+82 2-123-4567"}, e.GetAttributeValues("telephoneNumber"), "an attribute is a set: a number of two kinds is there once")
		x.Equal([]string{"010-0000-0000"}, e.GetAttributeValues("mobile"))
		x.Equal([]string{leeDN}, e.GetAttributeValues("manager"))

		boss := search(t, c, leeDN, goldap.ScopeBaseObject, "(objectClass=*)", "manager")
		x.Len(boss, 1)
		x.Empty(boss[0].GetAttributeValues("manager"), "a relation that does not say so is not who somebody reports to")
		x.Empty(e.GetAttributeValues("entryUUID"), "an operational attribute answered unasked")

		ops := search(t, c, kimDN, goldap.ScopeBaseObject, "(objectClass=*)", "entryUUID", "uid")
		x.Len(ops, 1)
		x.NotEmpty(ops[0].GetAttributeValue("entryUUID"))
		x.Empty(ops[0].GetAttributeValues("cn"), "an attribute not asked for")
	})

	t.Run("the tree above the people", func(t *testing.T) {
		x := require.New(t)
		org := search(t, c, contosoDN, goldap.ScopeBaseObject, "(objectClass=*)")
		x.Equal([]string{contosoDN}, dns(org))
		x.Equal("contoso", org[0].GetAttributeValue("o"))

		units := search(t, c, contosoDN, goldap.ScopeSingleLevel, "(objectClass=organizationalUnit)", "ou")
		x.ElementsMatch([]string{"ou=people,o=contoso", "ou=groups,o=contoso", "ou=sites,o=contoso", "ou=teams,o=contoso"}, dns(units))

		people := search(t, c, peopleDN, goldap.ScopeBaseObject, "(objectClass=*)", "ou")
		x.Equal([]string{peopleDN}, dns(people))

		_, err := c.Search(goldap.NewSearchRequest("uid=park,ou=people,o=contoso", goldap.ScopeBaseObject, goldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", nil, nil))
		x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultNoSuchObject), "somebody disabled has an entry: %v", err)

		_, err = c.Search(goldap.NewSearchRequest("uid=nobody,ou=people,o=contoso", goldap.ScopeBaseObject, goldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", nil, nil))
		x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultNoSuchObject), "%v", err)
	})
}

func TestPagingReadsEverybodyOnce(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	for i := range 23 {
		d.person(t, d.contoso, fmt.Sprintf("p%02d", i), fmt.Sprintf("Person %02d", i), &rstr.Profile{}, func(p *rstr.Profile) {
			if i%2 == 0 {
				p.SetDepartment("Even")
			}
		})
	}
	c := d.serve(t, ldap.BindKey, func(c *ldap.Config) { c.PageSize = 5 })
	x.NoError(c.Bind(kimDN, d.kimKey))

	once := func(t *testing.T, filter string, want int) {
		t.Helper()
		res, err := c.SearchWithPaging(goldap.NewSearchRequest(peopleDN, goldap.ScopeSingleLevel, goldap.NeverDerefAliases, 0, 0, false, filter, []string{"uid"}, nil), 5)
		require.NoError(t, err)
		seen := map[string]bool{}
		for _, e := range res.Entries {
			require.False(t, seen[e.DN], "%s twice", e.DN)
			seen[e.DN] = true
		}
		require.Len(t, res.Entries, want)
	}

	// 23 numbered, kim, lee and the seeded admin; park is disabled and the
	// directory's own holder is no person, and neither is counted.
	once(t, "(objectClass=inetOrgPerson)", 26)
	// A filter that drops every other row: pages are short, none is missed.
	once(t, "(departmentNumber=Even)", 12)
	// And one the filter alone can drop, since roster has no index for it.
	once(t, "(cn=*1*)", 12)

	t.Run("the client's size limit is honoured", func(t *testing.T) {
		_, err := c.Search(goldap.NewSearchRequest(peopleDN, goldap.ScopeSingleLevel, goldap.NeverDerefAliases, 7, 0, false, "(objectClass=*)", []string{"1.1"}, nil))
		require.True(t, goldap.IsErrorWithCode(err, goldap.LDAPResultSizeLimitExceeded), "%v", err)
	})
}

func TestNothingSecretIsInTheTree(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	c := d.serve(t, ldap.BindEither, nil)
	x.NoError(c.Bind(kimDN, d.kimKey))

	var all strings.Builder
	for _, e := range search(t, c, "", goldap.ScopeWholeSubtree, "(objectClass=*)", "*", "+") {
		all.WriteString(e.DN)
		for _, a := range e.Attributes {
			x.False(strings.EqualFold("userPassword", a.Name), "userPassword in the tree")
			all.WriteString(a.Name)
			all.WriteString(strings.Join(a.Values, ""))
		}
	}
	s := all.String()
	x.NotContains(s, password)
	x.NotContains(s, d.kimKey)
	x.NotContains(s, d.leeKey)
	x.NotContains(s, d.keys["contoso"])
	x.NotContains(s, "rt_")
}

func TestTheDisabledAreNotListed(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	c := d.serve(t, ldap.BindKey, nil)
	x.NoError(c.Bind(kimDN, d.kimKey))

	got := search(t, c, peopleDN, goldap.ScopeSingleLevel, "(objectClass=*)", "uid")
	x.ElementsMatch([]string{kimDN, leeDN, adminDN}, dns(got))

	// And disabling somebody is seen on the very next search: there is no
	// cache to wait out.
	_, err := d.s.Ungated.Holder().Disable(t.Context(), rstr.HolderDisableRequest_builder{Ref: rstr.HolderRef_builder{Id: d.lee}.Build()}.Build())
	x.NoError(err)
	got = search(t, c, peopleDN, goldap.ScopeSingleLevel, "(objectClass=*)", "uid")
	x.ElementsMatch([]string{kimDN, adminDN}, dns(got))
}

func TestLdapIsToldEverything(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	ctx := t.Context()

	_, err := ldap.New(ctx, ldap.Config{Roster: d.roster, Insecure: true})
	x.ErrorContains(err, "Keys")

	_, err = ldap.New(ctx, ldap.Config{Roster: d.roster, Insecure: true, Keys: d.keys, Bases: map[string]string{"nobody": "o=nobody"}})
	x.ErrorContains(err, "no key or nomination for it")

	_, err = ldap.New(ctx, ldap.Config{Roster: d.roster, Insecure: true, Keys: map[string]string{"fabrikam": d.keys["contoso"]}})
	x.ErrorContains(err, "cannot see", "a key for one tenant was taken as another's")
}

// TestATenantsOwnKeyGivenAsTheDeploymentKeyRefusesTheStart: an `rt_` as Key
// started a directory that fronted nobody. It is refused, in a sentence that
// says where a tenant's own key goes.
func TestATenantsOwnKeyGivenAsTheDeploymentKeyRefusesTheStart(t *testing.T) {
	x := require.New(t)
	d := stand(t)

	_, err := ldap.New(t.Context(), ldap.Config{Roster: d.roster, Insecure: true, Key: d.keys["contoso"]})
	x.ErrorContains(err, "Keys")
	x.ErrorContains(err, "--tenant-key")
}

// TestAKeyOfKeysThatIsNoTenantKeyRefusesTheStartByItsAlias: each of Keys is a
// tenant's own key, and one that is not is refused naming the tenant it was
// given for, before roster is asked anything.
func TestAKeyOfKeysThatIsNoTenantKeyRefusesTheStartByItsAlias(t *testing.T) {
	x := require.New(t)
	d := stand(t)

	_, err := ldap.New(t.Context(), ldap.Config{Roster: d.roster, Insecure: true, Keys: map[string]string{"contoso": d.deployed}})
	x.ErrorContains(err, `ldap: Keys: the key for "contoso"`)
	x.ErrorContains(err, ldap.KeyPrefix)
}

func dialRoster(t *testing.T, addr string) *grpc.ClientConn {
	t.Helper()
	c, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { c.Close() })

	return c
}

func bearing(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

func TestGroupsTeamsAndSitesAreTheTree(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	c := d.serve(t, ldap.BindKey, nil)
	x.NoError(c.Bind(kimDN, d.kimKey))

	const (
		payroll  = "cn=payroll,ou=groups,o=contoso"
		seoul    = "ou=seoul,ou=sites,o=contoso"
		platform = "cn=platform,ou=teams,ou=seoul,ou=sites,o=contoso"
		nomads   = "cn=nomads,ou=teams,o=contoso"
	)

	t.Run("a group names its members, and not somebody disabled", func(t *testing.T) {
		x := require.New(t)
		got := search(t, c, "ou=groups,o=contoso", goldap.ScopeSingleLevel, "(objectClass=groupOfNames)")
		x.Equal([]string{payroll}, dns(got))
		x.Equal([]string{leeDN}, got[0].GetAttributeValues("member"), "park is disabled and was named")
		x.Equal("Payroll readers", got[0].GetAttributeValue("description"))

		one := search(t, c, payroll, goldap.ScopeBaseObject, "(member="+leeDN+")", "cn")
		x.Equal([]string{payroll}, dns(one))
		none := search(t, c, payroll, goldap.ScopeBaseObject, "(member="+kimDN+")", "cn")
		x.Empty(none)
	})

	t.Run("a site holds its teams, and a team with no site is under the suffix", func(t *testing.T) {
		x := require.New(t)
		sites := search(t, c, "ou=sites,o=contoso", goldap.ScopeSingleLevel, "(objectClass=*)", "ou")
		x.Equal([]string{seoul}, dns(sites))

		under := search(t, c, seoul, goldap.ScopeWholeSubtree, "(objectClass=*)", "cn", "ou", "member")
		x.ElementsMatch([]string{seoul, "ou=teams," + seoul, platform}, dns(under))
		for _, e := range under {
			if e.DN == platform {
				x.Equal([]string{kimDN}, e.GetAttributeValues("member"))
			}
		}

		got := search(t, c, nomads, goldap.ScopeBaseObject, "(objectClass=groupOfNames)", "member")
		x.Equal([]string{nomads}, dns(got))
		x.Equal([]string{leeDN}, got[0].GetAttributeValues("member"))

		teams := search(t, c, "ou=teams,o=contoso", goldap.ScopeSingleLevel, "(objectClass=*)", "cn")
		x.Equal([]string{nomads}, dns(teams), "a team with a site was listed under the suffix's own ou=teams")
	})

	t.Run("memberOf is the same truth from the person's end", func(t *testing.T) {
		x := require.New(t)
		kim := search(t, c, kimDN, goldap.ScopeBaseObject, "(objectClass=*)", "memberOf")
		x.Equal([]string{platform}, kim[0].GetAttributeValues("memberOf"))
		lee := search(t, c, leeDN, goldap.ScopeBaseObject, "(objectClass=*)", "memberOf")
		x.ElementsMatch([]string{payroll, nomads}, lee[0].GetAttributeValues("memberOf"))
	})

	t.Run("the whole suffix, in one search and in pages, is the same tree", func(t *testing.T) {
		x := require.New(t)
		want := []string{
			contosoDN, peopleDN, "ou=groups,o=contoso", "ou=sites,o=contoso", "ou=teams,o=contoso",
			kimDN, leeDN, adminDN,
			payroll, nomads, seoul, "ou=teams," + seoul, platform,
		}
		whole := search(t, c, contosoDN, goldap.ScopeWholeSubtree, "(objectClass=*)", "1.1")
		x.ElementsMatch(want, dns(whole))

		res, err := c.SearchWithPaging(goldap.NewSearchRequest(contosoDN, goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", []string{"1.1"}, nil), 3)
		x.NoError(err)
		x.ElementsMatch(want, dns(res.Entries))

		// And from the root, the tenant this connection is bound in, once.
		res, err = c.SearchWithPaging(goldap.NewSearchRequest("", goldap.ScopeWholeSubtree, goldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", []string{"1.1"}, nil), 4)
		x.NoError(err)
		all := dns(res.Entries)
		x.ElementsMatch(want, all)
		seen := map[string]bool{}
		for _, dn := range all {
			x.False(seen[dn], "%s twice", dn)
			seen[dn] = true
		}
	})

	t.Run("a name below a site that is not there is no such object", func(t *testing.T) {
		_, err := c.Search(goldap.NewSearchRequest("cn=x,ou=teams,ou=busan,ou=sites,o=contoso", goldap.ScopeBaseObject, goldap.NeverDerefAliases, 0, 0, false, "(objectClass=*)", nil, nil))
		require.True(t, goldap.IsErrorWithCode(err, goldap.LDAPResultNoSuchObject), "%v", err)
	})
}

// TestOneTenantCannotStopTheDirectoryForTheOthers is a tenant disabling the
// holder it nominated for the directory: its own row, its own decision.
//
// Reading the directory's nominations failed on the first tenant that could
// not be read through, which was every tenant's directory -- and in `roster
// serve`, the server's errgroup with it. It is skipped, and said.
func TestOneTenantCannotStopTheDirectoryForTheOthers(t *testing.T) {
	x := require.New(t)
	d := stand(t)
	ctx := t.Context()

	h, err := d.s.Ungated.Holder().Get(ctx, rstr.HolderGetRequest_builder{
		Ref: rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Alias: proto.String("directory"), Tenant: rstr.TenantRef_builder{Id: d.fabrikam.Bytes()}.Build(),
		}.Build()}.Build(),
		Select: rstr.HolderSelect_builder{}.Build(),
	}.Build())
	x.NoError(err)
	_, err = d.s.Ungated.Holder().Disable(ctx, rstr.HolderDisableRequest_builder{Ref: rstr.HolderRef_builder{Id: h.GetId()}.Build()}.Build())
	x.NoError(err)

	c := d.serve(t, ldap.BindKey, nil)
	x.NoError(c.Bind(kimDN, d.kimKey), "contoso was not served")
	root := search(t, c, "", goldap.ScopeBaseObject, "(objectClass=*)", "+")
	x.Equal([]string{"o=contoso"}, root[0].GetAttributeValues("namingContexts"))

	err = c.Bind(otherKimDN, d.otherKimKey)
	x.True(goldap.IsErrorWithCode(err, goldap.LDAPResultInvalidCredentials), "fabrikam, which turned the directory's holder off, was served: %v", err)
}
