package rostertest_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

// `bearer` against roster itself: here and not beside it, as `terminal`'s are,
// so that an app which takes that package is not handed roster's own
// dependencies to keep the sums of. Its own tests are what it makes of an
// answer; these are that the answers are roster's.

const (
	read  = "/loft.FileService/Read"
	write = "/loft.FileService/Write"
)

// newRoster is a roster with the app installed as one that checks keys is, and
// where it answers over HTTP.
func newRoster(t *testing.T, opts ...rostertest.Option) (*rostertest.External, string) {
	t.Helper()
	e := rostertest.NewExternal(t, append([]rostertest.Option{
		rostertest.App("loft"), rostertest.Allow(bearer.Methods...), rostertest.Serves("/loft.*/*"),
	}, opts...)...)

	return e, e.Connect(t)
}

func callers(t *testing.T, c bearer.Config) *bearer.Callers {
	t.Helper()
	v, err := bearer.New(c)
	require.NoError(t, err)

	return v
}

// clock is a clock a test turns.
type clock struct {
	mu sync.Mutex
	at time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.at
}

func (c *clock) turn(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// counted is a client that says how often each method was asked.
type counted struct {
	mu    sync.Mutex
	asked map[string]int
}

func (c *counted) RoundTrip(r *http.Request) (*http.Response, error) {
	c.mu.Lock()
	if c.asked == nil {
		c.asked = map[string]int{}
	}
	c.asked[r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]]++
	c.mu.Unlock()

	return http.DefaultTransport.RoundTrip(r)
}

func (c *counted) client() *http.Client { return &http.Client{Transport: c} }

func (c *counted) of(method string) int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.asked[method]
}

func end(t *testing.T, e *rostertest.External, credential string) {
	t.Helper()
	id, err := pdid.Parse(credential)
	require.NoError(t, err)
	_, err = e.Server.Ungated.ApiKey().Revoke(t.Context(), rstr.ApiKeyRevokeRequest_builder{
		Ref: rstr.ApiKeyRef_builder{Id: id.Bytes()}.Build(),
	}.Build())
	require.NoError(t, err)
}

// TestAKeyMayDoWhatBothItAndItsPersonMay: whose a key is, and that what it may
// do is never what it says alone -- a key wider than its person, which is what
// a role taken away leaves, does no more than they may -- nor what they hold
// alone.
func TestAKeyMayDoWhatBothItAndItsPersonMay(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	both := e.Bind(t, e.Role(t, "editor", "/loft.FileService/*"), e.Kim, nil)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)

	for _, as := range []struct {
		name string
		c    bearer.Config
	}{
		{"a deployment key", bearer.Config{At: at, Key: e.Key, Tenant: "acme"}},
		{"a deployment key, and the tenant by its identifier", bearer.Config{At: at + "/", Key: e.Key, Tenant: e.Acme.String()}},
		{"the tenant's own key", bearer.Config{At: at, Key: e.TenantKey}},
	} {
		t.Run(as.name, func(t *testing.T) {
			x := require.New(t)
			v, err := callers(t, as.c).Key(ctx, e.KeyFor(t, e.Kim, read))
			x.NoError(err)
			x.Equal(e.Kim.String(), v.Holder)
			x.Equal(e.Acme.String(), v.Tenant)
			x.NotEmpty(v.Credential)
			x.True(v.Expires.IsZero())
			x.True(v.May(read))
			x.False(v.May(write), "they hold it, and the key does not name it")
			for _, m := range []string{"", "/loft.FileService", "/loft.Other/Read", "/roster.HolderService/Get"} {
				x.False(v.May(m), "%q", m)
			}
		})
	}

	wide := e.KeyFor(t, e.Kim, read, write)
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})
	v, err := c.Key(ctx, wide)
	x.NoError(err)
	x.True(v.May(write))

	_, err = e.Server.Ungated.Binding().Erase(ctx, both)
	x.NoError(err)
	c.Recheck(strings.ToUpper(e.Kim.String()))
	v, err = c.Key(ctx, wide)
	x.NoError(err)
	x.True(v.May(read))
	x.False(v.May(write), "the key still names it, and they hold it no more")
}

// TestAGrantAtOneSiteIsNotEverywhere: an app that narrows by no site is not
// told of a role held at one, as `reach.Reach.Covers` is not.
func TestAGrantAtOneSiteIsNotEverywhere(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	site, err := e.Server.Ungated.Site().Add(ctx, rstr.SiteAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build(), Alias: "seoul",
	}.Build())
	x.NoError(err)
	e.Bind(t, e.Role(t, "local", read), e.Kim, rstr.SiteRef_builder{Id: site.GetId()}.Build())

	v, err := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"}).Subject(ctx, e.Kim.String(), time.Now())
	x.NoError(err)
	x.False(v.May(read))
}

// TestATokenThatIsNoneIsRefused: in one way, whatever is wrong with it, and
// what cannot be a person's key is asked of nobody.
func TestATokenThatIsNoneIsRefused(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	n := &counted{}
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Http: n.client()})
	refused := func(token, why string) {
		t.Helper()
		_, err := c.Key(ctx, token)
		x.ErrorIs(err, bearer.ErrRefused, why)
		x.NotErrorIs(err, bearer.ErrUnreachable, why)
		if strings.HasPrefix(token, "rt_") {
			x.NotContains(err.Error(), token, "a log reads this")
		}
	}

	for _, v := range []string{"", "rt", "Bearer rt_x", e.Key, "rd_x", "eyJhbGciOiJSUzI1NiJ9.e30.x", "a password"} {
		refused(v, "no person's key: "+v)
	}
	x.Zero(n.of("Introspect"), "a string that is another credential is handed to nobody")

	refused("rt_made-up", "never one")
	refused(e.TenantKey, "a key of roster's, which is for no app")

	key := e.KeyFor(t, e.Kim, read)
	v, err := c.Key(ctx, key)
	x.NoError(err)

	e.Suspend(t, e.Kim)
	c.Recheck(v.Holder)
	refused(key, "their person is suspended")
	e.Reinstate(t, e.Kim)
	c = callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})
	_, err = c.Key(ctx, key)
	x.NoError(err, "and let back")

	end(t, e, v.Credential)
	c.Recheck(v.Holder)
	refused(key, "ended")

	key = e.KeyFor(t, e.Kim, read)
	_, err = c.Key(ctx, key)
	x.NoError(err)
	e.Erase(t, e.Kim)
	c.Recheck(v.Holder)
	refused(key, "their person is erased")
}

// TestAKeyIsAnsweredToTheAppItIsForAlone: a second app of the tenant's is told
// what it is told of a string nobody made.
func TestAKeyIsAnsweredToTheAppItIsForAlone(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)

	// levyan, which may ask roster all that loft may, for itself.
	s, acme := e.Server.Ungated, rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build()
	h, err := s.Holder().Add(ctx, rstr.HolderAddRequest_builder{Tenant: acme, Alias: "levyan"}.Build())
	x.NoError(err)
	levyan := rstr.HolderRef_builder{Id: h.GetId()}.Build()
	r, err := s.Role().Add(ctx, rstr.RoleAddRequest_builder{Tenant: acme, Alias: "levyan-app", Methods: bearer.Methods}.Build())
	x.NoError(err)
	_, err = s.Binding().Add(ctx, rstr.BindingAddRequest_builder{Role: rstr.RoleRef_builder{Id: r.GetId()}.Build(), Holder: levyan}.Build())
	x.NoError(err)
	own, err := s.ApiKey().Issue(ctx, rstr.ApiKeyIssueRequest_builder{Holder: levyan, Alias: "levyan", Methods: bearer.Methods}.Build())
	x.NoError(err)

	_, err = callers(t, bearer.Config{At: at, Key: own.GetToken()}).Key(ctx, key)
	x.ErrorIs(err, bearer.ErrRefused)
	_, err = callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"}).Key(ctx, key)
	x.NoError(err, "and loft is")
}

// TestAKeyIsGoodNoLaterThanItSays: what roster said is kept half a minute, and
// a key that ends within it ends when it said.
func TestAKeyIsGoodNoLaterThanItSays(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)

	k := &clock{at: time.Now()}
	ends := k.at.Add(bearer.Ttl / 2).Truncate(time.Millisecond)
	as, err := rostertest.Bearer(e.Admin)(ctx)
	x.NoError(err)
	made, err := rstr.NewApiKeyServiceClient(e.Dial(t)).Issue(as, rstr.ApiKeyIssueRequest_builder{
		Holder: rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build(), App: rstr.HolderRef_builder{Id: e.App.Bytes()}.Build(),
		Alias: "ci", Methods: []string{read}, DateExpired: timestamppb.New(ends), Scope: "share:0193",
	}.Build())
	x.NoError(err)

	n := &counted{}
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Http: n.client(), Now: k.Now})
	v, err := c.Key(ctx, made.GetToken())
	x.NoError(err)
	x.True(ends.Equal(v.Expires), "%s and %s", ends, v.Expires)
	x.Equal("share:0193", v.Scope, "the app's own word, as it gave it")

	k.turn(bearer.Ttl / 2)
	_, err = c.Key(ctx, made.GetToken())
	x.ErrorIs(err, bearer.ErrRefused)
	x.Equal(1, n.of("Introspect"), "roster was not asked to know it")
}

// TestARosterThatRefusesTheAppIsNoWordAboutTheToken: the app's key, its role,
// its tenant and its address are the app's own, and a mistake in one is never
// told to a person as a bad token.
func TestARosterThatRefusesTheAppIsNoWordAboutTheToken(t *testing.T) {
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)

	// An app whose role names all but `Introspect`, as one installed for
	// `/roster.*/*` does.
	less, lessAt := newRoster(t, rostertest.Allow(bearer.Methods[1:]...))
	less.Bind(t, less.Role(t, "reader", read), less.Kim, nil)
	lessKey := less.KeyFor(t, less.Kim, read)

	for _, tc := range []struct {
		name  string
		c     bearer.Config
		token string
	}{
		{"its key is none", bearer.Config{At: at, Key: "rk_none", Tenant: "acme"}, key},
		{"a tenant that did not nominate it", bearer.Config{At: at, Key: e.Key, Tenant: "beta"}, key},
		{"a role without Introspect", bearer.Config{At: lessAt, Key: less.Key, Tenant: "acme"}, lessKey},
		{"an address beside roster's", bearer.Config{At: at + "/api", Key: e.Key, Tenant: "acme"}, key},
		{"the gRPC listener", bearer.Config{At: "http://" + e.Addr, Key: e.Key, Tenant: "acme"}, key},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := require.New(t)
			v, err := callers(t, tc.c).Key(ctx, tc.token)
			x.ErrorIs(err, bearer.ErrUnreachable)
			x.NotErrorIs(err, bearer.ErrRefused)
			x.False(v.May(read))
			x.NotContains(err.Error(), tc.token)
			x.NotContains(err.Error(), tc.c.Key)
		})
	}
}

// TestAClosedTenantIsNoWordAboutTheToken: roster refuses the app there as it
// refuses everybody of it, so nobody is let in, and a key that will work again
// when the tenant is opened is not called a bad one.
func TestAClosedTenantIsNoWordAboutTheToken(t *testing.T) {
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)
	e.Close(t, e.Acme)
	for name, c := range map[string]bearer.Config{
		"a deployment key":     {At: at, Key: e.Key, Tenant: "acme"},
		"the tenant's own key": {At: at, Key: e.TenantKey},
	} {
		c := callers(t, c)
		_, err := c.Key(ctx, key)
		require.ErrorIs(t, err, bearer.ErrUnreachable, name)
		_, err = c.Subject(ctx, e.Kim.String(), time.Now())
		require.ErrorIs(t, err, bearer.ErrUnreachable, name)
	}

	e.Reopen(t, e.Acme)
	_, err := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"}).Key(ctx, key)
	require.NoError(t, err)
}

func TestTheHttpReaderCanCacheOnlySuccessfulKeyLookups(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)
	k, n := &clock{at: time.Now()}, &counted{}
	policy := bearer.KeyCache{Success: 5 * time.Second}
	c := callers(t, bearer.Config{At: at, Key: e.TenantKey, Http: n.client(), Now: k.Now, KeyCache: &policy})
	policy.Success = time.Hour
	for _, delay := range []time.Duration{0, 4 * time.Second, time.Second} {
		k.turn(delay)
		_, err := c.Key(ctx, key)
		x.NoError(err)
	}
	x.Equal(2, n.of("Introspect"))
	x.Equal(1, n.of("Reaches"), "key lifetime is independent of the holder's permissions")
	for range 2 {
		_, err := c.Key(ctx, "rt_missing")
		x.ErrorIs(err, bearer.ErrRefused)
	}
	x.Equal(4, n.of("Introspect"))
}

// TestWhatRosterSaidIsKeptForTtl: one asking of each for half a minute, and
// Recheck drops a person and every key of theirs.
func TestWhatRosterSaidIsKeptForTtl(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	key := e.KeyFor(t, e.Kim, read)

	k, n := &clock{at: time.Now()}, &counted{}
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Http: n.client(), Now: k.Now})
	asked := func(introspect, reaches, get int, why string) {
		t.Helper()
		x.Equal([]int{introspect, reaches, get}, []int{n.of("Introspect"), n.of("Reaches"), n.of("Get")}, why)
	}
	for range 3 {
		_, err := c.Key(ctx, key)
		x.NoError(err)
		_, err = c.Subject(ctx, e.Kim.String(), k.Now())
		x.NoError(err)
		_, err = c.Key(ctx, "rt_made-up")
		x.ErrorIs(err, bearer.ErrRefused)
	}
	asked(2, 1, 1, "each once, a refusal among them, and what they hold once for both")

	v, err := c.Key(ctx, key)
	x.NoError(err)
	end(t, e, v.Credential)
	k.turn(bearer.Ttl - time.Nanosecond)
	_, err = c.Key(ctx, key)
	x.NoError(err, "believed for Ttl")
	k.turn(time.Nanosecond)
	_, err = c.Key(ctx, key)
	x.ErrorIs(err, bearer.ErrRefused, "and no longer")

	key = e.KeyFor(t, e.Kim, read)
	v, err = c.Key(ctx, key)
	x.NoError(err)
	end(t, e, v.Credential)
	c.Recheck(v.Holder)
	_, err = c.Key(ctx, key)
	x.ErrorIs(err, bearer.ErrRefused, "dropped at once")
}

// TestASubjectIsHeldToRostersWord: what a signature does not say -- that they
// were signed out everywhere since, suspended, erased, or were never anybody
// of this tenant's.
func TestASubjectIsHeldToRostersWord(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	e.Bind(t, e.Role(t, "reader", read), e.Kim, nil)
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme"})
	began := time.Now()

	v, err := c.Subject(ctx, strings.ToUpper(e.Kim.String()), began)
	x.NoError(err)
	x.Equal(e.Kim.String(), v.Holder, "as roster spells it, whoever spelt it")
	x.Equal(e.Acme.String(), v.Tenant)
	x.Empty(v.Credential)
	x.True(v.May(read))
	x.False(v.May(write))

	for _, sub := range []string{"", "kim", "not-an-identifier", pdid.New(pdid.Domain(2)).String(), e.Person(t, e.Beta, "lee").String()} {
		_, err := c.Subject(ctx, sub, began)
		x.ErrorIs(err, bearer.ErrRefused, "%q", sub)
	}

	key := e.KeyFor(t, e.Kim, read)
	e.SignOutEverywhere(t, e.Kim)
	c.Recheck(v.Holder)
	_, err = c.Subject(ctx, v.Holder, began)
	x.ErrorIs(err, bearer.ErrRefused, "issued before it")
	_, err = c.Key(ctx, key)
	x.NoError(err, "a key is ended by name")
	_, err = c.Subject(ctx, v.Holder, time.Time{})
	x.ErrorIs(err, bearer.ErrRefused, "issued nobody says when")
	_, err = c.Subject(ctx, v.Holder, time.Now().Add(time.Second))
	x.NoError(err, "and after it")

	e.Suspend(t, e.Kim)
	c.Recheck(v.Holder)
	_, err = c.Subject(ctx, v.Holder, time.Now().Add(time.Second))
	x.ErrorIs(err, bearer.ErrRefused)

	e.Reinstate(t, e.Kim)
	e.Erase(t, e.Kim)
	c.Recheck(v.Holder)
	_, err = c.Subject(ctx, v.Holder, time.Now().Add(time.Second))
	x.ErrorIs(err, bearer.ErrRefused)
}

// TestEachFieldATokenCheckReadsIsAFieldOfRosters: nothing in `bearer` is
// generated, so this is what a compiler would have said. `bearer/wire.go` is
// read: each message there names the one of roster's it is in its comment, each
// of its fields is one of that message's by the name protojson writes and of a
// kind its Go type reads, and a message inside it is the one that field is of.
func TestEachFieldATokenCheckReadsIsAFieldOfRosters(t *testing.T) {
	x := require.New(t)
	f, err := parser.ParseFile(token.NewFileSet(), "../bearer/wire.go", nil, parser.ParseComments)
	x.NoError(err)

	type message struct {
		d      protoreflect.MessageDescriptor
		fields *ast.FieldList
	}
	messages := map[string]message{}
	ast.Inspect(f, func(n ast.Node) bool {
		v, ok := n.(*ast.TypeSpec)
		if !ok || v.Doc == nil {
			return true
		}
		s, ok := v.Type.(*ast.StructType)
		if !ok {
			return true
		}
		name, _, _ := strings.Cut(strings.Fields(v.Doc.Text())[0]+" ", " ")
		d, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(strings.TrimSuffix(name, ".")))
		if err != nil {
			return true // a type that is not a message
		}
		messages[v.Name.Name] = message{d.(protoreflect.MessageDescriptor), s.Fields}
		return true
	})
	// Every struct with a JSON name is one, so that a comment reworded does not
	// take its message out of what is held.
	tagged := 0
	ast.Inspect(f, func(n ast.Node) bool {
		if v, ok := n.(*ast.TypeSpec); ok {
			if s, ok := v.Type.(*ast.StructType); ok && len(s.Fields.List) > 0 && s.Fields.List[0].Tag != nil {
				tagged++
				x.Contains(messages, v.Name.Name, "its comment names no message of roster's")
			}
		}
		return true
	})
	x.Equal(37, tagged)

	for name, m := range messages {
		for _, f := range m.fields.List {
			json, _, _ := strings.Cut(reflect.StructTag(strings.Trim(f.Tag.Value, "`")).Get("json"), ",")
			at := fmt.Sprintf("%s.%s", name, f.Names[0].Name)
			fd := m.d.Fields().ByJSONName(json)
			x.NotNil(fd, "%s: %s has no field written %q", at, m.d.FullName(), json)

			want := fd.Kind().String()
			if fd.Message() != nil {
				want = string(fd.Message().FullName())
			}
			if fd.IsList() {
				want = "repeated " + want
			}
			got := typeName(f.Type)
			if v, ok := messages[strings.TrimPrefix(got, "[]")]; ok {
				repeated := strings.HasPrefix(got, "[]")
				got = string(v.d.FullName())
				if repeated {
					got = "repeated " + got
				}
			} else {
				got = map[string]string{
					"string": "string", "bool": "bool", "int32": "int32", "[]byte": "bytes", "[]string": "repeated string",
					"time.Time": "google.protobuf.Timestamp", "[][]byte": "repeated bytes",
				}[got]
			}
			x.Equal(want, got, at)
		}
	}
}

// typeName is a field's type as it is written.
func typeName(v ast.Expr) string {
	switch v := v.(type) {
	case *ast.Ident:
		return v.Name
	case *ast.ArrayType:
		return "[]" + typeName(v.Elt)
	case *ast.SelectorExpr:
		return typeName(v.X) + "." + v.Sel.Name
	}

	return fmt.Sprintf("%T", v)
}

// TestWhatATokenCheckSaysOfRosterIsRosters: the methods `bearer` names without
// the generated names of them, and the clocks it says are `standing`'s.
func TestWhatATokenCheckSaysOfRosterIsRosters(t *testing.T) {
	x := require.New(t)
	x.Equal([]string{
		pdpb.TokenService_Introspect_FullMethodName,
		rstr.HolderService_Reaches_FullMethodName,
		rstr.HolderService_Get_FullMethodName,
	}, bearer.Methods)
	x.Equal(standing.HeldTtl, bearer.Ttl)
	x.Equal(standing.HeldRetry, bearer.Retry)
	x.Equal(standing.HeldWait, bearer.Wait)
}

// TestATokenCheckReadsAPatternAsPaydayDoes: every string here held by both the
// key and its person, asked of every other, so that the two rules part on none
// of them.
func TestATokenCheckReadsAPatternAsPaydayDoes(t *testing.T) {
	vs := []string{
		"/", "//", "*", "/*", "/*/*", "/*.*/*", "/*.*/Get", "/*.Asset/*",
		"/loft.Asset/Get", "/loft.Asset/*", "/loft.*/*", "/loft.*/Get", "/loft.Asset/List", "/loft.Book/Get",
		"/loft.v1.Asset/Get", "/loft.v1.*/*", "/loft.*/v1", "/a.b.c.D/E", "/a.b.*/*", "/a.*.D/E",
		"loft.Asset/Get", "/Asset/Get", "/Asset/*", "/.Asset/Get", "/loft./Get", "/loft.Asset/", "/loft.Asset",
		"/loft.Asset/Get/More", "/loft.Asset/*/*", "/loft.As*/Get", "/loft.Asset/G*", "/loft.Asset/Get ",
	}
	for _, held := range vs {
		c := callers(t, bearer.Config{At: "http://roster.test", Key: "rk_x", Tenant: "acme", Http: &http.Client{
			Transport: holding(held),
		}})
		v, err := c.Key(t.Context(), "rt_x")
		require.NoError(t, err)
		for _, want := range vs {
			require.Equal(t, frame.Covers(held, want), v.May(want), "%q covers %q", held, want)
		}
	}
}

// holding is a roster that says a key and its person hold one pattern.
type holding string

func (v holding) RoundTrip(r *http.Request) (*http.Response, error) {
	say := fmt.Sprintf(`{"id":"AQIDBAUGBwgJCgsMDQ4PEA==","grant":{"anyTenant":true,"anySet":true,"actions":[%q]},"everywhere":[%q]}`, v, v)

	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(say)), Request: r}, nil
}

// TestATerminalsSignInSaysSoAndEndsWithEverythingElse: told from a key made for
// a script, and ended by its person signing out everywhere, within [bearer.Ttl]
// as any end of a key is.
func TestATerminalsSignInSaysSoAndEndsWithEverythingElse(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e, at := newRoster(t)
	now := &clock{at: time.Now()}
	c := callers(t, bearer.Config{At: at, Key: e.Key, Tenant: "acme", Now: now.Now})

	terminal, script := e.SignInFor(t, e.Kim, read), e.KeyFor(t, e.Kim, read)
	v, err := c.Key(ctx, terminal)
	x.NoError(err)
	x.True(v.SignIn)
	v, err = c.Key(ctx, script)
	x.NoError(err)
	x.False(v.SignIn)

	e.SignOutEverywhere(t, e.Kim)
	now.turn(bearer.Ttl)
	_, err = c.Key(ctx, terminal)
	x.ErrorIs(err, bearer.ErrRefused)
	_, err = c.Key(ctx, script)
	x.NoError(err)
}
