package cmd_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdtest"

	"github.com/lesomnus/roster/cmd"
	"github.com/lesomnus/roster/internal/ent/credential"
	"github.com/lesomnus/roster/internal/ent/email"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/identity"
	app "github.com/lesomnus/roster/rstr"
)

// Where a tenant says its domains' people sign in through their domain's
// connection only (`TenantConfig.routed_only`): somebody with a proved address
// at a mail domain that names a connection is refused every other connection
// and a password, has no account written at another, does not have such an
// address proved by anything but its connection, and does not step out of it
// themselves. What a front door does with it is `login/` and `account/`'s;
// this is roster holding it.

// routedWorld is contoso with three connections, two mail domains that route
// to two of them, and four people: alice, of contoso.example, with accounts at
// entra and at github and a password; bob, an outsider entered with an address
// elsewhere, with an account at github and a password; carol, of both domains,
// with an account at entra and one at okta; and dave, of contoso.example, with
// an account at entra alone.
type routedWorld struct {
	*keyedBuilt

	tenant                  *app.TenantRef
	alice, bob, carol, dave pdid.Id
	admin                   pdid.Id
	adminKey                string
}

const routedPassword = "correct horse battery staple"

func routedFor(t *testing.T, methods ...string) *routedWorld {
	t.Helper()
	x := require.New(t)
	b := keyFor(t, methods...)
	ctx := t.Context()
	w := &routedWorld{keyedBuilt: b, tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()}

	for _, name := range []string{"entra", "github", "okta"} {
		enrolConnection(t, ctx, b.Ungated, w.tenant, name)
	}
	for domain, to := range map[string]string{"contoso.example": "entra", "fabrikam.example": "okta"} {
		_, err := b.Ungated.MailDomain().Add(ctx, app.MailDomainAddRequest_builder{Tenant: w.tenant, Name: domain, Provider: to}.Build())
		x.NoError(err)
	}

	w.alice = addHolder(t, ctx, b.Server, b.Contoso, "alice")
	proves(t, ctx, b.Server, w.alice, "alice@contoso.example")
	mustIdentity(t, ctx, b.Server, w.alice, "entra", "alice-entra")
	mustIdentity(t, ctx, b.Server, w.alice, "github", "4201")
	mustPassword(t, ctx, b, w.alice, routedPassword)

	w.bob = addHolder(t, ctx, b.Server, b.Contoso, "bob")
	proves(t, ctx, b.Server, w.bob, "bob@outside.example")
	mustIdentity(t, ctx, b.Server, w.bob, "github", "4202")
	mustPassword(t, ctx, b, w.bob, routedPassword)

	w.carol = addHolder(t, ctx, b.Server, b.Contoso, "carol")
	proves(t, ctx, b.Server, w.carol, "carol@contoso.example")
	proves(t, ctx, b.Server, w.carol, "carol@fabrikam.example")
	mustIdentity(t, ctx, b.Server, w.carol, "entra", "carol-entra")
	mustIdentity(t, ctx, b.Server, w.carol, "okta", "carol-okta")
	mustIdentity(t, ctx, b.Server, w.carol, "github", "4203")

	w.dave = addHolder(t, ctx, b.Server, b.Contoso, "dave")
	proves(t, ctx, b.Server, w.dave, "dave@contoso.example")
	mustIdentity(t, ctx, b.Server, w.dave, "entra", "dave-entra")

	admin, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Tenant: w.tenant, Alias: z.Ptr("admin")}.Build()}.Build(),
	}.Build())
	x.NoError(err)
	w.admin = mustId(t, admin.GetId())
	w.adminKey = mintFor(t, ctx, b, w.admin, "theirs", []string{"/roster.*/*"}, time.Time{})

	w.routedOnly(t, true)

	return w
}

// routedOnly says the setting, through the verb a console writes with, and
// leaves every other setting as it is.
func (w *routedWorld) routedOnly(t *testing.T, on bool) {
	t.Helper()
	got, err := w.Ungated.Tenant().Get(t.Context(), app.TenantGetRequest_builder{
		Ref: w.tenant, Select: app.TenantSelect_builder{Config: z.Ptr(true), DateUpdated: z.Ptr(true)}.Build(),
	}.Build())
	require.NoError(t, err)
	c := proto.CloneOf(got.GetConfig())
	if c == nil {
		c = app.TenantConfig_builder{}.Build()
	}
	c.SetRoutedOnly(on)
	_, err = w.Ungated.Tenant().Update(t.Context(), app.TenantUpdateRequest_builder{
		Ref: w.tenant, DateUpdated: got.GetDateUpdated(), Config: c,
	}.Build())
	require.NoError(t, err)
}

func (w *routedWorld) accept(ctx context.Context, provider, subject string) (*app.VouchDelegateResponse, error) {
	return app.NewVouchServiceClient(w.Conn).Accept(bearing(ctx, w.Token), app.VouchAcceptRequest_builder{
		Claim: app.VouchClaim_builder{
			Tenant: w.Contoso.Bytes(), Provider: provider, Subject: subject,
		}.Build(),
		Methods: []string{listPeople},
	}.Build())
}

// TestADomainsPersonSignsInThroughTheirDomainsConnectionOnly: somebody the
// company's directory had shut out, who had connected a GitHub account to
// theirs, went on signing in by it (answered OK; right, where the tenant says
// `routed_only`, is `FailedPrecondition` naming the connection they sign in
// through). An outsider through that same connection signs in; somebody of two
// routed domains signs in through either domain's connection; and with the
// setting off everybody signs in as before.
func TestADomainsPersonSignsInThroughTheirDomainsConnectionOnly(t *testing.T) {
	w := routedFor(t, accept, listPeople)
	ctx := t.Context()

	t.Run("through their domain's connection, signed in", func(t *testing.T) {
		x := require.New(t)
		res, err := w.accept(ctx, "entra", "alice-entra")
		x.NoError(err)
		x.Equal(w.alice.Bytes(), res.GetVerified().GetHolder())
	})

	t.Run("through another connection whose account is theirs, refused, naming theirs", func(t *testing.T) {
		x := require.New(t)
		_, err := w.accept(ctx, "github", "4201")
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "claim.provider: ")
		x.Contains(status.Convert(err).Message(), "contoso.example")
		x.Contains(status.Convert(err).Message(), "through entra only")
	})

	t.Run("an outsider through that connection, signed in", func(t *testing.T) {
		x := require.New(t)
		res, err := w.accept(ctx, "github", "4202")
		x.NoError(err)
		x.Equal(w.bob.Bytes(), res.GetVerified().GetHolder())
	})

	t.Run("somebody of two routed domains, through either, and not through a third", func(t *testing.T) {
		x := require.New(t)
		for _, by := range [][2]string{{"entra", "carol-entra"}, {"okta", "carol-okta"}} {
			_, err := w.accept(ctx, by[0], by[1])
			x.NoError(err, "through %s", by[0])
		}
		_, err := w.accept(ctx, "github", "4203")
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	})

	t.Run("somebody suspended is answered as they were, whichever connection", func(t *testing.T) {
		x := require.New(t)
		_, err := w.Ungated.Holder().Disable(ctx, app.HolderDisableRequest_builder{
			Ref: app.HolderRef_builder{Id: w.dave.Bytes()}.Build(),
		}.Build())
		x.NoError(err)
		_, err = w.accept(ctx, "entra", "dave-entra")
		x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
		x.Equal("not to sign in", status.Convert(err).Message())
	})

	t.Run("with the setting off, everybody as before", func(t *testing.T) {
		x := require.New(t)
		w.routedOnly(t, false)
		res, err := w.accept(ctx, "github", "4201")
		x.NoError(err)
		x.Equal(w.alice.Bytes(), res.GetVerified().GetHolder())
	})
}

// TestADomainsPersonsPasswordIsAWrongOne: the setting does to a domain's
// person what `password: false` does to everybody. Their right password was
// answered OK (right is the answer a wrong one gets, which their wrong one
// gets too); a recovery link signed them in (right is a dead link's answer).
// An outsider's password, and theirs with the setting off, sign in.
func TestADomainsPersonsPasswordIsAWrongOne(t *testing.T) {
	const (
		link   = "/roster.VouchService/Link"
		redeem = "/roster.VouchService/Redeem"
	)
	w := routedFor(t, verify, link, redeem, listHolders)
	ctx := t.Context()
	c := app.NewVouchServiceClient(w.Conn)
	as := bearing(ctx, w.Token)

	verified := func(who pdid.Id, secret string) *app.VouchVerifyResponse {
		t.Helper()
		res, err := c.Verify(as, app.VouchVerifyRequest_builder{
			Who: app.VouchWho_builder{Id: who.Bytes()}.Build(), Secret: []byte(secret),
		}.Build())
		require.NoError(t, err)

		return res
	}
	recovered := func(who pdid.Id) *app.VouchDelegateResponse {
		t.Helper()
		made, err := c.Link(as, app.VouchLinkRequest_builder{Who: app.VouchWho_builder{Id: who.Bytes()}.Build()}.Build())
		require.NoError(t, err)
		require.NotEmpty(t, made.GetToken())
		res, err := c.Redeem(as, app.VouchRedeemRequest_builder{Token: made.GetToken(), Methods: []string{listHolders}}.Build())
		require.NoError(t, err)

		return res
	}

	t.Run("a domain's person's right password is answered as a wrong one", func(t *testing.T) {
		x := require.New(t)
		right, wrong := verified(w.alice, routedPassword), verified(w.alice, "not the password at all")
		x.False(right.GetOk())
		x.Empty(right.GetContinuation())
		x.True(proto.Equal(wrong, right), "a right password said something a wrong one does not: %v / %v", right, wrong)
	})

	t.Run("and their recovery link is a dead one", func(t *testing.T) {
		x := require.New(t)
		res := recovered(w.alice)
		x.False(res.GetVerified().GetOk())
		x.Empty(res.GetToken())
	})

	t.Run("an outsider's password and link sign them in", func(t *testing.T) {
		x := require.New(t)
		x.True(verified(w.bob, routedPassword).GetOk())
		x.True(recovered(w.bob).GetVerified().GetOk())
	})

	t.Run("with the setting off, theirs do too", func(t *testing.T) {
		x := require.New(t)
		w.routedOnly(t, false)
		x.True(verified(w.alice, routedPassword).GetOk())
		x.True(recovered(w.alice).GetVerified().GetOk())
	})

	t.Run("and a password is still written for them", func(t *testing.T) {
		w.routedOnly(t, true)
		mustPassword(t, ctx, w.keyedBuilt, w.alice, "another horse battery staple")
	})
}

// TestNoAccountAtAnotherConnectionIsWrittenForADomainsPerson: an account at a
// connection that is not one of theirs was written for a domain's person --
// by their own *connect* through a front door, and by an administrator at a
// port (answered OK; right is `FailedPrecondition`, which a front door tells
// from the `PermissionDenied` it reads as *not linked*). At their own
// connection, and for an outsider, it is written.
func TestNoAccountAtAnotherConnectionIsWrittenForADomainsPerson(t *testing.T) {
	w := routedFor(t)
	ctx := t.Context()
	x := require.New(t)

	// carol loses her accounts at okta and github, so that each is one she has
	// none at; she keeps entra's to sign in by.
	_, err := w.Ent.Identity.Delete().Where(identity.HasHolderWith(holder.IdEQ(w.carol.Uuid())), identity.ProviderIn("okta", "github")).Exec(ctx)
	x.NoError(err)

	// A front door that holds what attests an account across the tenant.
	door := addHolder(t, ctx, w.Server, w.Contoso, "door")
	r, err := w.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
		Tenant: w.tenant, Alias: "a-front-door",
		Methods: []string{accept, app.IdentityService_Attest_FullMethodName},
	}.Build())
	x.NoError(err)
	_, err = w.Ungated.Binding().Add(ctx, app.BindingAddRequest_builder{
		Role: app.RoleRef_builder{Id: r.GetId()}.Build(), Holder: app.HolderRef_builder{Id: door.Bytes()}.Build(),
	}.Build())
	x.NoError(err)
	doorKey := mintFor(t, ctx, w.keyedBuilt, door, "door", []string{"/roster.*/*"}, time.Time{})

	identities := app.NewIdentityServiceClient(w.Conn)
	accounts := func(of pdid.Id) int {
		n, err := w.Ent.Identity.Query().Where(identity.HasHolderWith(holder.IdEQ(of.Uuid())), identity.DateErasedIsNil()).Count(ctx)
		require.NoError(t, err)

		return n
	}

	t.Run("their own connect, refused at another connection and written at theirs", func(t *testing.T) {
		x := require.New(t)
		res, err := app.NewVouchServiceClient(w.Conn).Accept(bearing(ctx, doorKey), app.VouchAcceptRequest_builder{
			Claim:   app.VouchClaim_builder{Tenant: w.Contoso.Bytes(), Provider: "entra", Subject: "carol-entra"}.Build(),
			Methods: []string{app.IdentityService_Attest_FullMethodName},
		}.Build())
		x.NoError(err)
		theirs := acting(ctx, doorKey, res.GetToken())
		attest := func(provider, subject string) error {
			_, err := identities.Attest(theirs, app.IdentityAttestRequest_builder{
				Holder: app.HolderRef_builder{Id: w.carol.Bytes()}.Build(), Provider: provider, Subject: subject,
			}.Build())

			return err
		}

		err = attest("github", "4203")
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "provider: ")
		x.Equal(1, accounts(w.carol))

		x.NoError(attest("okta", "carol-okta"))
		x.Equal(2, accounts(w.carol))
	})

	t.Run("an administrator's, refused at another connection, and written for an outsider", func(t *testing.T) {
		x := require.New(t)
		as := bearing(ctx, w.adminKey)
		_, err := identities.Add(as, app.IdentityAddRequest_builder{
			Holder: app.HolderRef_builder{Id: w.dave.Bytes()}.Build(), Provider: "github", Subject: "4204",
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Equal(1, accounts(w.dave))

		_, err = identities.Add(as, app.IdentityAddRequest_builder{
			Holder: app.HolderRef_builder{Id: w.bob.Bytes()}.Build(), Provider: "okta", Subject: "bob-okta",
		}.Build())
		x.NoError(err)
	})
}

// TestAnAddressAtARoutedDomainIsProvedByItsConnectionAlone: another
// provider's word about an address at a routed domain wrote and stamped it,
// and a link to its mailbox proved it, so that GitHub's *verified* made
// somebody one of the domain's people (each answered OK; right is
// `FailedPrecondition`, saying where the domain's people sign in, and no row).
// Its own connection's word proves it; an address elsewhere is proved as
// before.
func TestAnAddressAtARoutedDomainIsProvedByItsConnectionAlone(t *testing.T) {
	w := routedFor(t)
	ctx := t.Context()
	as := bearing(ctx, w.adminKey)
	emails := app.NewEmailServiceClient(w.Conn)

	identityOf := func(provider, subject string) *app.IdentityRef {
		return app.IdentityRef_builder{Subject: app.IdentityRefBySubject_builder{
			TenantId: w.Contoso.Bytes(), Provider: z.Ptr(provider), Subject: z.Ptr(subject),
		}.Build()}.Build()
	}
	rows := func(address string) int {
		n, err := w.Ent.Email.Query().Where(email.AddressEQ(address), email.DateErasedIsNil()).Count(ctx)
		require.NoError(t, err)

		return n
	}
	attest := func(provider, subject, address string) error {
		_, err := emails.Attest(as, app.EmailAttestRequest_builder{
			Holder:    app.HolderRef_builder{Id: w.alice.Bytes()}.Build(),
			Address:   address,
			VouchedBy: identityOf(provider, subject),
			Verified:  true,
		}.Build())

		return err
	}

	t.Run("on another provider's word, neither written nor stamped", func(t *testing.T) {
		x := require.New(t)
		err := attest("github", "4201", "alice.second@contoso.example")
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "through entra only")
		x.Zero(rows("alice.second@contoso.example"))
	})

	t.Run("on its connection's word, written", func(t *testing.T) {
		x := require.New(t)
		x.NoError(attest("entra", "alice-entra", "alice.second@contoso.example"))
		x.Equal(1, rows("alice.second@contoso.example"))
	})

	t.Run("an address elsewhere, on any provider's", func(t *testing.T) {
		x := require.New(t)
		x.NoError(attest("github", "4201", "alice@outside.example"))
	})

	t.Run("the mailbox's proof of such an address, refused", func(t *testing.T) {
		x := require.New(t)
		v, err := w.Ungated.Email().Add(ctx, app.EmailAddRequest_builder{
			Holder: app.HolderRef_builder{Id: w.bob.Bytes()}.Build(), Address: "bob@contoso.example",
		}.Build())
		x.NoError(err)
		_, err = emails.Claim(as, app.EmailClaimRequest_builder{Ref: app.EmailRef_builder{Id: v.GetId()}.Build()}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "not by a link to its mailbox")

		other, err := w.Ungated.Email().Add(ctx, app.EmailAddRequest_builder{
			Holder: app.HolderRef_builder{Id: w.bob.Bytes()}.Build(), Address: "bob.second@outside.example",
		}.Build())
		x.NoError(err)
		_, err = emails.Claim(as, app.EmailClaimRequest_builder{Ref: app.EmailRef_builder{Id: other.GetId()}.Build()}.Build())
		x.NoError(err, "an address elsewhere is proved by its mailbox as before")
	})
}

// TestADomainsPersonDoesNotStepOutOfItThemselves: a domain's person erased
// their own proved address at the domain, and was then nobody the setting
// held (answered OK; right is `FailedPrecondition`); an administrator's erase
// of it is not refused. And unlinking their last account at their connection
// was taken while a password or an account at another connection was left,
// neither of which signs them in (answered OK; right is the refusal of a last
// way in). An outsider with a password unlinks their account as before.
func TestADomainsPersonDoesNotStepOutOfItThemselves(t *testing.T) {
	w := routedFor(t)
	ctx := t.Context()
	theirs := func(who pdid.Id) context.Context {
		return bearing(ctx, mintFor(t, ctx, w.keyedBuilt, who, "own", []string{"/roster.*/*"}, time.Time{}))
	}
	emails := app.NewEmailServiceClient(w.Conn)
	identities := app.NewIdentityServiceClient(w.Conn)
	address := func(a string) *app.EmailRef {
		return app.EmailRef_builder{At: app.EmailRefByAt_builder{TenantId: w.Contoso.Bytes(), Address: z.Ptr(a)}.Build()}.Build()
	}
	account := func(provider, subject string) *app.IdentityRef {
		return app.IdentityRef_builder{Subject: app.IdentityRefBySubject_builder{
			TenantId: w.Contoso.Bytes(), Provider: z.Ptr(provider), Subject: z.Ptr(subject),
		}.Build()}.Build()
	}
	alice := theirs(w.alice)

	t.Run("their own erase of the address, refused", func(t *testing.T) {
		x := require.New(t)
		_, err := emails.Erase(alice, address("alice@contoso.example"))
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "through entra only")
	})

	t.Run("their last account at their connection is their last way in", func(t *testing.T) {
		x := require.New(t)
		_, err := identities.Erase(alice, account("entra", "alice-entra"))
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.Contains(status.Convert(err).Message(), "only way they can sign in")

		// And the account at another connection is theirs to unlink.
		_, err = identities.Erase(alice, account("github", "4201"))
		x.NoError(err)
	})

	t.Run("an outsider with a password unlinks their account", func(t *testing.T) {
		x := require.New(t)
		_, err := identities.Erase(theirs(w.bob), account("github", "4202"))
		x.NoError(err)
	})

	t.Run("an administrator's erase of the address is not refused", func(t *testing.T) {
		x := require.New(t)
		res, err := emails.Erase(bearing(ctx, w.adminKey), address("alice@contoso.example"))
		x.NoError(err)
		x.True(res.GetErased())
	})
}

// TestAFileSaysWhetherADomainsPeopleSignInThroughItsConnectionOnly:
// `config.routed_only` is a key of a file like the others -- said, changed,
// left as it is by a file that does not mention it, and the file's at a port
// once the file says it.
func TestAFileSaysWhetherADomainsPeopleSignInThroughItsConnectionOnly(t *testing.T) {
	b := keyFor(t, verify)
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "resources.yaml")
	apply := func(body string) {
		t.Helper()
		_, err := enrolApply(t, b, path, body, false)
		require.NoError(t, err)
	}
	const on = "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      routed_only: true\n"

	t.Run("said", func(t *testing.T) {
		x := require.New(t)
		apply(on)
		v := enrolRead(t, b, "acme")
		x.True(v.GetConfig().GetRoutedOnly())
		x.Equal("routed_only", v.GetLabels()[app.LabelDeclaredConfig])
	})

	t.Run("changed, and the dry run says so first", func(t *testing.T) {
		x := require.New(t)
		const off = "resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      routed_only: false\n"
		got, err := enrolApply(t, b, path, off, true)
		x.NoError(err)
		x.Len(got.Rows, 1)
		x.Equal([]string{"config.routed_only"}, got.Rows[0].Fields)
		x.True(enrolRead(t, b, "acme").GetConfig().GetRoutedOnly(), "a dry run wrote")

		apply(off)
		x.False(enrolRead(t, b, "acme").GetConfig().GetRoutedOnly())
		apply(on)
	})

	t.Run("left out, left as it is", func(t *testing.T) {
		x := require.New(t)
		apply("resources:\n  - kind: Tenant\n    alias: acme\n    name: Acme\n    config:\n      leave: true\n")
		x.True(enrolRead(t, b, "acme").GetConfig().GetRoutedOnly(), "taken away for not being mentioned")
	})

	t.Run("the file's at a port, by name", func(t *testing.T) {
		x := require.New(t)
		apply(on)

		ref := app.TenantRef_builder{Alias: z.Ptr("acme")}.Build()
		admin, err := b.Ungated.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: app.HolderRef_builder{Slug: app.HolderRefBySlug_builder{Tenant: ref, Alias: z.Ptr("admin")}.Build()}.Build(),
		}.Build())
		x.NoError(err)
		as := bearing(ctx, mintFor(t, ctx, b, mustId(t, admin.GetId()), "theirs", []string{"/roster.*/*"}, time.Time{}))

		_, err = app.NewTenantServiceClient(b.Conn).Update(as, app.TenantUpdateRequest_builder{
			Ref: ref, DateUpdated: enrolRead(t, b, "acme").GetDateUpdated(),
			Config: app.TenantConfig_builder{RoutedOnly: false}.Build(),
		}.Build())
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
		x.ErrorContains(err, "config.routed_only: ")
		x.True(enrolRead(t, b, "acme").GetConfig().GetRoutedOnly())
	})
}

// TestADomainsPersonSignsInWithAPasswordAtNoDoorOfRostersOwn: the user
// console's sign-in, which asks `Verify` as every form does, signed a domain's
// person in with their password (answered OK; right is the one answer a wrong
// password gets).
func TestADomainsPersonSignsInWithAPasswordAtNoDoorOfRostersOwn(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.SignIn.Enabled = true })
	at := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()

	_, err := b.Ungated.Host().Add(ctx, app.HostAddRequest_builder{Tenant: at, Name: "contoso.example"}.Build())
	x.NoError(err)
	enrolConnection(t, ctx, b.Ungated, at, "entra")
	_, err = b.Ungated.MailDomain().Add(ctx, app.MailDomainAddRequest_builder{Tenant: at, Name: "contoso.example", Provider: "entra"}.Build())
	x.NoError(err)
	proves(t, ctx, b.Server, b.ContosoUser, "someone@contoso.example")
	x.NoError(setFor(ctx, b.Server, b.ContosoUser.Bytes(), routedPassword))
	_, err = b.Ungated.Tenant().Patch(ctx, app.TenantPatchRequest_builder{
		Ref: at, Config: app.TenantConfig_builder{RoutedOnly: true}.Build(), DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	auth := app.NewAuthServiceClient(pdtest.Serve(t, b.grpc(t)))
	_, err = auth.SignIn(metadata.NewOutgoingContext(ctx, arrivingAt(t, "contoso.example")), app.AuthSignInRequest_builder{
		Alias: "someone", Secret: []byte(routedPassword),
	}.Build())
	x.Equal(codes.Unauthenticated, status.Code(err), "%v", err)
}

// TestAnAddressOfARoutedDomainAtTheUserConsoleIsToldWhereItsPeopleSignIn: the
// user console's form, where contoso says its domains' people sign in through
// their domain's connection only and contoso.example routes to entra. An
// address there typed into it was checked as an alias, and answered
// `Unauthenticated`, *no*, whatever the password. Right: no secret checked
// and no failure counted against anybody, and `FailedPrecondition` with where
// the domain's people sign in, in `Accept`'s words -- the same for the right
// password, a wrong one and an address nobody holds. An alias is answered as
// before, and so is an address at a domain that names no connection.
func TestAnAddressOfARoutedDomainAtTheUserConsoleIsToldWhereItsPeopleSignIn(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t, func(c *cmd.Config) { c.SignIn.Enabled = true })
	at := app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build()

	_, err := b.Ungated.Host().Add(ctx, app.HostAddRequest_builder{Tenant: at, Name: "contoso.example"}.Build())
	x.NoError(err)
	enrolConnection(t, ctx, b.Ungated, at, "entra")
	_, err = b.Ungated.MailDomain().Add(ctx, app.MailDomainAddRequest_builder{Tenant: at, Name: "contoso.example", Provider: "entra"}.Build())
	x.NoError(err)
	proves(t, ctx, b.Server, b.ContosoUser, "someone@contoso.example")
	x.NoError(setFor(ctx, b.Server, b.ContosoUser.Bytes(), routedPassword))
	_, err = b.Ungated.Tenant().Patch(ctx, app.TenantPatchRequest_builder{
		Ref: at, Config: app.TenantConfig_builder{RoutedOnly: true}.Build(), DateUpdatedForce: proto.Bool(true),
	}.Build())
	x.NoError(err)

	auth := app.NewAuthServiceClient(pdtest.Serve(t, b.grpc(t)))
	signIn := func(who, secret string) error {
		_, err := auth.SignIn(metadata.NewOutgoingContext(ctx, arrivingAt(t, "contoso.example")), app.AuthSignInRequest_builder{
			Alias: who, Secret: []byte(secret),
		}.Build())

		return err
	}
	failures := func() int32 {
		v, err := b.Ent.Credential.Query().Where(credential.HasHolderWith(holder.IdEQ(b.ContosoUser.Uuid()))).Only(ctx)
		x.NoError(err)

		return v.Failures
	}

	before := failures()
	for _, c := range []struct{ who, secret string }{
		{"someone@contoso.example", routedPassword},
		{"someone@contoso.example", "not the password at all"},
		{"nobody@contoso.example", routedPassword},
	} {
		err := signIn(c.who, c.secret)
		x.Equal(codes.FailedPrecondition, status.Code(err), "%v: %v", c, err)
		x.Contains(status.Convert(err).Message(), "people with an address at contoso.example sign in here through entra only")
	}
	// And as the page sends it now, by `address`.
	_, err = auth.SignIn(metadata.NewOutgoingContext(ctx, arrivingAt(t, "contoso.example")), app.AuthSignInRequest_builder{
		Address: "someone@contoso.example", Secret: []byte(routedPassword),
	}.Build())
	x.Equal(codes.FailedPrecondition, status.Code(err), "%v", err)
	x.Contains(status.Convert(err).Message(), "address: people with an address at contoso.example sign in here through entra only")
	x.Equal(before, failures(), "a failure was counted though no secret was checked")

	x.Equal(codes.Unauthenticated, status.Code(signIn("someone", routedPassword)), "an alias")
	x.Equal(codes.Unauthenticated, status.Code(signIn("someone@elsewhere.example", routedPassword)), "an address at no routed domain")
}
