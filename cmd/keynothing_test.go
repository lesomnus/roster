package cmd_test

import (
	"context"
	"testing"
	"time"

	"github.com/lesomnus/z"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/cli"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/keys"
)

// A key for an app may allow nothing (#819).
//
// Every key that allowed nothing was refused, so an app that reads only whose a
// key is had to serve a method nobody calls, a role naming it and a binding of
// that role to whoever was to have a key. A key for an app says who its person
// is there whatever it allows; one of roster's own says what it allows and
// nothing else, and is refused as it was.

// nothingWorld is Contoso with Foo, which may introspect, and four people: kim,
// who holds nothing at roster or at Foo; wide, who may erase people; and two who
// hold `Issue` and `HolderService/Get` across the tenant, of whom one holds `y`
// at Foo.
type nothingWorld struct {
	*keyedBuilt
	foo               spender
	kim, wide         pdid.Id
	desk, deskAtFoo   context.Context
	siteDesk, herself context.Context
}

const atFoo = "/foo.Permission/Y"

func nothingWorldOf(t *testing.T) nothingWorld {
	t.Helper()
	x := require.New(t)
	b := keyFor(t, introspect)
	ctx := t.Context()
	w := nothingWorld{keyedBuilt: b, foo: spenderFor(t, ctx, b)}

	who := func(alias string) (pdid.Id, context.Context) {
		id := addHolder(t, ctx, b.Server, b.Contoso, alias)

		return id, bearing(ctx, mintFor(t, ctx, b, id, alias, []string{issueKey, getHolder}, time.Time{}))
	}
	holdsAtFoo := func(who pdid.Id, alias string) {
		r, err := b.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Alias: alias, Methods: []string{atFoo},
			App: app.HolderRef_builder{Id: w.foo.id.Bytes()}.Build(),
		}.Build())
		x.NoError(err)
		_, err = b.Ungated.Binding().Add(ctx, app.BindingAddRequest_builder{
			Role:   app.RoleRef_builder{Id: r.GetId()}.Build(),
			Holder: app.HolderRef_builder{Id: who.Bytes()}.Build(),
		}.Build())
		x.NoError(err)
	}

	w.kim = addHolder(t, ctx, b.Server, b.Contoso, "kim")
	w.wide = addHolder(t, ctx, b.Server, b.Contoso, "wide")
	permits(t, ctx, b, b.Contoso, w.wide, "erases", eraseHolder)

	var id pdid.Id
	id, w.desk = who("desk")
	permits(t, ctx, b, b.Contoso, id, "desk", issueKey, getHolder)
	id, w.deskAtFoo = who("desk-at-foo")
	permits(t, ctx, b, b.Contoso, id, "desk-at-foo", issueKey, getHolder)
	holdsAtFoo(id, "foo-desk")

	// Somebody who holds `Issue` as everybody of the tenant does, over what is
	// their own, and the method at Foo.
	id, w.herself = who("herself")
	holdsAtFoo(id, "foo-herself")

	// And somebody who holds it in one site, and the method at Foo.
	id, w.siteDesk = who("site-desk")
	holdsAtFoo(id, "foo-site-desk")
	site, err := b.Ungated.Site().Add(ctx, app.SiteAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Alias: "seoul",
	}.Build())
	x.NoError(err)
	r, err := b.Ungated.Role().Add(ctx, app.RoleAddRequest_builder{
		Tenant: app.TenantRef_builder{Id: b.Contoso.Bytes()}.Build(), Alias: "site-desk", Methods: []string{issueKey, getHolder},
	}.Build())
	x.NoError(err)
	_, err = b.Ungated.Binding().Add(ctx, app.BindingAddRequest_builder{
		Role:   app.RoleRef_builder{Id: r.GetId()}.Build(),
		Holder: app.HolderRef_builder{Id: id.Bytes()}.Build(),
		Site:   app.SiteRef_builder{Id: site.GetId()}.Build(),
	}.Build())
	x.NoError(err)

	return w
}

// issues is a key of `whose` for Foo, allowing `methods`, asked for by `as`.
func (w nothingWorld) issues(as context.Context, whose pdid.Id, alias string, methods ...string) (string, error) {
	v, err := app.NewApiKeyServiceClient(w.Conn).Issue(as, app.ApiKeyIssueRequest_builder{
		Holder:  app.HolderRef_builder{Id: whose.Bytes()}.Build(),
		App:     app.HolderRef_builder{Id: w.foo.id.Bytes()}.Build(),
		Alias:   alias,
		Methods: methods,
	}.Build())

	return v.GetToken(), err
}

// TestWhoeverMayWriteAWayIntoAnAccountMayMakeItAKeyThatAllowsNothing.
//
// A list that names nothing hands nothing out, so what decides whose key somebody
// makes is the rule every way in is held to, and not what they hold at the app: a
// caller who holds `Issue` across the tenant and nothing at Foo makes one for
// somebody who holds no more at roster than they do, and Foo reads it as that
// person. The same caller is refused the method they do not hold there, as ever.
func TestWhoeverMayWriteAWayIntoAnAccountMayMakeItAKeyThatAllowsNothing(t *testing.T) {
	x := require.New(t)
	w := nothingWorldOf(t)

	_, err := w.issues(w.desk, w.kim, "named", atFoo)
	x.Equal(codes.PermissionDenied, status.Code(err), "a method they do not hold at Foo: %v", err)

	token, err := w.issues(w.desk, w.kim, "nothing")
	x.NoError(err)
	v, err := pdpb.NewTokenServiceClient(w.Conn).Introspect(w.foo.as, pdpb.TokenIntrospectRequest_builder{Token: token}.Build())
	x.NoError(err)
	x.Equal(w.kim.Bytes(), v.GetId(), "whose it is")
	x.False(v.GetGrant().GetAnyAction())
	x.Empty(v.GetGrant().GetActions())
}

// TestNobodyMakesAKeyThatAllowsNothingForAnAccountWiderThanTheirs: refused for
// `holder`, and in the words one that names a method they do hold at the app is
// refused in.
func TestNobodyMakesAKeyThatAllowsNothingForAnAccountWiderThanTheirs(t *testing.T) {
	x := require.New(t)
	w := nothingWorldOf(t)

	_, named := w.issues(w.deskAtFoo, w.wide, "named", atFoo)
	x.Equal(codes.PermissionDenied, status.Code(named), "%v", named)
	x.Contains(status.Convert(named).Message(), "holder: they hold "+eraseHolder)

	for who, as := range map[string]context.Context{"holds nothing at Foo": w.desk, "holds the method at Foo": w.deskAtFoo} {
		_, err := w.issues(as, w.wide, "nothing")
		x.Equal(codes.PermissionDenied, status.Code(err), "%s: %v", who, err)
		x.Equal(status.Convert(named).Message(), status.Convert(err).Message(), who)
	}

	// And they do make one that names it, so what refused them is whose it was.
	_, err := w.issues(w.deskAtFoo, w.kim, "named", atFoo)
	x.NoError(err)
}

// TestWhoeverMintsForNobodyElseMintsNoKeyThatAllowsNothingForThem: `Issue` held
// as everybody holds it, over their own, or in one site, makes no key of another
// person's; and a list that names nothing is no way round it.
func TestWhoeverMintsForNobodyElseMintsNoKeyThatAllowsNothingForThem(t *testing.T) {
	w := nothingWorldOf(t)

	for who, as := range map[string]context.Context{"over their own": w.herself, "in one site": w.siteDesk} {
		t.Run(who, func(t *testing.T) {
			x := require.New(t)
			_, named := w.issues(as, w.kim, "named", atFoo)
			x.Equal(codes.NotFound, status.Code(named), "%v", named)
			_, err := w.issues(as, w.kim, "nothing")
			x.Equal(codes.NotFound, status.Code(err), "%v", err)
			x.Equal(status.Convert(named).Message(), status.Convert(err).Message())
		})
	}
}

// TestAKeyOfRostersOwnThatAllowsNothingIsRefusedInTheRulesWords: on the data
// plane by `Issue`; and on the control plane, whose keys are for no app, whether
// or not one is named.
func TestAKeyOfRostersOwnThatAllowsNothingIsRefusedInTheRulesWords(t *testing.T) {
	x := require.New(t)
	b := keyFor(t)
	ctx := t.Context()
	const says = "methods: a key of roster's own that allows nothing opens no door"

	her := app.HolderRef_builder{Id: b.Who.Bytes()}.Build()
	_, err := app.NewApiKeyServiceClient(b.Conn).Issue(
		bearing(ctx, mintFor(t, ctx, b, b.Who, "mints", []string{issueKey}, time.Time{})),
		app.ApiKeyIssueRequest_builder{Holder: her, Alias: "nothing"}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	x.Contains(status.Convert(err).Message(), says)

	control := b.Control.Ungated.ApiKey()
	_, err = control.Issue(ctx, app.ApiKeyIssueRequest_builder{HolderAlias: z.Ptr("portal"), Alias: "nothing"}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	x.Contains(status.Convert(err).Message(), says)
	_, err = control.Issue(ctx, app.ApiKeyIssueRequest_builder{HolderAlias: z.Ptr("portal"), Alias: "nothing", App: her}.Build())
	x.Equal(codes.InvalidArgument, status.Code(err), "%v", err)
	x.Contains(status.Convert(err).Message(), "app:")

	vs, err := b.Control.Ungated.Holder().List(ctx, app.HolderListRequest_builder{Size: 100}.Build())
	x.NoError(err)
	for _, v := range vs.GetItems() {
		x.NotEqual("portal", v.GetAlias(), "a refused key left its holder behind")
	}
}

// TestAKeyWhoseRowNamesNoMethodAllowsNothing: such a row may be written at the
// box, and what the store reads of it is a grant of nothing but the key's own
// end, and never of everything.
func TestAKeyWhoseRowNamesNoMethodAllowsNothing(t *testing.T) {
	x := require.New(t)
	b := keyFor(t)
	ctx := t.Context()
	permits(t, ctx, b, b.Contoso, b.Who, "reads", getHolder)
	token := mintFor(t, ctx, b, b.Who, "nothing", nil, time.Time{})

	id, err := keys.Store(nil, b.Ungated).Lookup(ctx, token)
	x.NoError(err)
	x.False(id.Grant.AnyAction())
	x.False(id.Grant.Allows(getHolder))
	x.Equal([]string{keys.Renounce}, id.Grant.Actions())

	_, err = app.NewHolderServiceClient(b.Conn).Get(bearing(ctx, token), app.HolderGetRequest_builder{
		Ref: app.HolderRef_builder{Id: b.Who.Bytes()}.Build(),
	}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err), "%v", err)
}

// TestACommandMakesAKeyThatAllowsNothingForAnAppAlone: `key add`, `me issue-key`
// and `sign-in` take no `--allow` beside `--app`, and refuse it without, in the
// rule's words; `control key add`, whose keys are for no app, refuses as it did.
func TestACommandMakesAKeyThatAllowsNothingForAnAppAlone(t *testing.T) {
	const says = "--allow: a key of roster's own that allows nothing is not a key"

	t.Run("key add", func(t *testing.T) {
		x := require.New(t)
		b := atTheBox(t)
		for _, alias := range []string{"@newco/alice", "@newco/loft"} {
			_, _, err := boxRun(t, at(b.c, "admin"), "", "holder", "add", alias)
			x.NoError(err)
		}
		add := []string{"key", "add", "--tenant", "newco", "--holder", "alice"}

		_, _, err := boxRun(t, at(b.c, "admin"), "", add...)
		x.ErrorContains(err, says)

		_, said, err := boxRun(t, at(b.c, "admin"), "", append(add, "--app", "loft")...)
		x.NoError(err, said)
		x.Contains(said, "for @newco/loft, allowing nothing there and saying who its person is")

		s, err := cmd.Build(t.Context(), b.c)
		x.NoError(err)
		defer s.Close()
		k, err := pdid.Parse(keyIdSaid(t, said))
		x.NoError(err)
		v, err := s.Ungated.ApiKey().Get(t.Context(), app.ApiKeyGetRequest_builder{Ref: app.ApiKeyRef_builder{Id: k.Bytes()}.Build()}.Build())
		x.NoError(err)
		x.Empty(v.GetMethods())
	})

	t.Run("control key add", func(t *testing.T) {
		b := atTheBox(t)
		_, _, err := boxRun(t, at(b.c, "admin"), "", "control", "key", "add", "portal")
		require.EqualError(t, err, "--allow: a key that allows nothing is not a key; name the methods, or say --narrowed")
	})

	t.Run("me issue-key", func(t *testing.T) {
		x := require.New(t)
		b := cliUp(t, issueKey, "/roster.MeService/Get")
		_, err := b.Server.Ungated.Holder().Add(t.Context(), app.HolderAddRequest_builder{
			Tenant: app.TenantRef_builder{Id: b.Tenant.GetId()}.Build(), Alias: "loft",
		}.Build())
		x.NoError(err)

		_, err = cliRun(t, &b.Hers, "me", "issue-key", "--name", "nothing")
		x.ErrorContains(err, says)

		// She holds nothing at loft.
		token := stdoutOf(t, root(t, &b.Hers), "me", "issue-key", "--app", "loft", "--name", "nothing")
		x.Contains(token, keys.PrefixTenant)
	})

	t.Run("sign-in", func(t *testing.T) {
		c := cmd.Config{}
		err := cli.NewCmdSignIn(&c).Run(t.Context(), []string{"--at", "http://127.0.0.1:1"})
		require.ErrorContains(t, err, "only a key for an app (--app) may allow nothing")

		// With one it goes on to ask, here an address nobody answers at.
		err = cli.NewCmdSignIn(&c).Run(t.Context(), []string{"--at", "http://127.0.0.1:1", "--app", "loft"})
		require.Error(t, err)
		require.NotContains(t, err.Error(), "--allow")
	})
}
