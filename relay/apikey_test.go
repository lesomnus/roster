package relay_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/person"
	"github.com/lesomnus/roster/relay"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
)

const (
	loft = "loft"
	get  = "/loft.AssetService/Get"
)

// roster is what the two of [rostertest] both are, as these tests use it.
type roster interface {
	Dial(t testing.TB, opts ...grpc.DialOption) *grpc.ClientConn
	As(ctx context.Context) (context.Context, error)
	Person(t testing.TB, tenant pdid.Id, alias string) pdid.Id
	KeyFor(t testing.TB, holder pdid.Id, methods ...string) string
}

// place is one of the two rosters an app's people can be in: the tenant, kim
// and lee in it, the app's holder there, and the deployment's own door.
type place struct {
	roster
	box           rstr.Server
	tenant        pdid.Id
	kim, lee, app pdid.Id
}

// onBoth runs a test on roster in this process and on one of its own. The app
// serves methods of its own, and is allowed at roster what checks a key it is
// handed and what `standing` asks, and nothing else: that it holds the rest of
// [relay.Methods] is its install's doing.
func onBoth(t *testing.T, f func(t *testing.T, p place)) {
	t.Helper()
	opts := []rostertest.Option{
		rostertest.App(loft),
		rostertest.Allow(append([]string{pdpb.TokenService_Introspect_FullMethodName}, standing.Methods...)...),
		rostertest.Serves("/loft.*/*"),
	}
	t.Run("in this process", func(t *testing.T) {
		e := rostertest.NewEmbedded(t, opts...)
		f(t, place{e, e.Roster.Own(), e.Dir, e.Kim, e.Person(t, e.Dir, "lee"), e.App})
	})
	t.Run("of its own", func(t *testing.T) {
		e := rostertest.NewExternal(t, opts...)
		f(t, place{e, e.Server.Ungated, e.Acme, e.Kim, e.Person(t, e.Acme, "lee"), e.App})
	})
}

// key is a key of somebody's for the app, by its identifier, and its token.
func (p place) key(t testing.TB, who pdid.Id) (id []byte, token string) {
	t.Helper()
	token = p.KeyFor(t, who, get)
	v, err := p.introspect(t, token)
	require.NoError(t, err)

	return v.GetCredentialId(), token
}

// introspect is what roster says of a token to the app that was handed it.
func (p place) introspect(t testing.TB, token string) (*pdpb.TokenIntrospectResponse, error) {
	t.Helper()
	as, err := p.As(t.Context())
	require.NoError(t, err)

	return pdpb.NewTokenServiceClient(p.Dial(t)).Introspect(as, pdpb.TokenIntrospectRequest_builder{Token: token}.Build())
}

// issue is a key of somebody's for another app, or of roster's own where `app`
// is nobody, made at the box.
func (p place) issue(t testing.TB, who, app pdid.Id, method string) []byte {
	t.Helper()
	req := rstr.ApiKeyIssueRequest_builder{Holder: byId(who), Name: "another", Methods: []string{method}}
	if app != pdid.Nil {
		req.App = byId(app)
	}
	v, err := p.box.ApiKey().Issue(t.Context(), req.Build())
	require.NoError(t, err)

	return v.GetKey().GetId()
}

// asking is roster as the relay asks it: it counts every call, keeps which
// method each was of, and runs `after` on each answer.
type asking struct {
	asked atomic.Int32
	after func(res any)

	mu   sync.Mutex
	each []string
}

// methods is what roster was asked, each call in order.
func (a *asking) methods() []string {
	a.mu.Lock()
	defer a.mu.Unlock()

	return slices.Clone(a.each)
}

func (a *asking) option() grpc.DialOption {
	return grpc.WithUnaryInterceptor(func(ctx context.Context, method string, req, res any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		a.asked.Add(1)
		a.mu.Lock()
		a.each = append(a.each, method)
		a.mu.Unlock()
		err := invoke(ctx, method, req, res, cc, opts...)
		if err == nil && a.after != nil {
			a.after(res)
		}

		return err
	})
}

// signedIn is the app's session naming `who`.
func (p place) signedIn(who pdid.Id) func(context.Context) (pdid.Id, pdid.Id, error) {
	return func(context.Context) (pdid.Id, pdid.Id, error) { return who, p.tenant, nil }
}

// keys is what the app answers its page with `who` signed in.
func (p place) keys(t testing.TB, who pdid.Id) (rstr.ApiKeyServiceServer, *asking) {
	t.Helper()
	a := &asking{}

	return serves(t, relay.Config{Conn: p.Dial(t, a.option()), As: p.As, Who: p.signedIn(who), App: loft}), a
}

func serves(t testing.TB, c relay.Config) rstr.ApiKeyServiceServer {
	t.Helper()
	r, err := relay.New(c)
	require.NoError(t, err)

	return r.ApiKeys()
}

func byId(id pdid.Id) *rstr.HolderRef { return rstr.HolderRef_builder{Id: id.Bytes()}.Build() }

func theKey(id []byte) *rstr.ApiKeyRef { return rstr.ApiKeyRef_builder{Id: id}.Build() }

func list(fs ...*rstr.ApiKeyFilter) *rstr.ApiKeyListRequest {
	return rstr.ApiKeyListRequest_builder{Filters: fs}.Build()
}

func ids(vs *rstr.ApiKeyListResponse) [][]byte {
	out := [][]byte{}
	for _, v := range vs.GetItems() {
		out = append(out, v.GetId())
	}

	return out
}

// TestAListIsThePersonsKeysForTheApp: and none of another person's, of another
// app's or of roster's own -- whether nobody is named or the person is.
func TestAListIsThePersonsKeysForTheApp(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		one, _ := p.key(t, p.kim)
		two, _ := p.key(t, p.kim)
		p.key(t, p.lee)
		p.issue(t, p.kim, p.Person(t, p.tenant, "levyan"), "/levyan.BillService/Get")
		p.issue(t, p.kim, pdid.Nil, rstr.MeService_Get_FullMethodName)

		keys, _ := p.keys(t, p.kim)
		for name, req := range map[string]*rstr.ApiKeyListRequest{
			"no filter":                       list(),
			"a filter of nothing":             list(&rstr.ApiKeyFilter{}),
			"a reference with no key":         list(rstr.ApiKeyFilter_builder{Holder: &rstr.HolderRef{}}.Build()),
			"the person, by their identifier": list(rstr.ApiKeyFilter_builder{Holder: byId(p.kim)}.Build()),
		} {
			asked := proto.CloneOf(req)
			vs, err := keys.List(t.Context(), req)
			x.NoError(err, name)
			x.ElementsMatch([][]byte{one, two}, ids(vs), name)
			x.True(proto.Equal(asked, req), "%s: the request is the caller's, and is as it was", name)
		}

		// And the rest of the request is passed: one a page, and the next.
		first, err := keys.List(t.Context(), rstr.ApiKeyListRequest_builder{Size: 1}.Build())
		x.NoError(err)
		x.Len(first.GetItems(), 1)
		second, err := keys.List(t.Context(), rstr.ApiKeyListRequest_builder{Size: 1, After: first.GetNext()}.Build())
		x.NoError(err)
		x.ElementsMatch([][]byte{one, two}, append(ids(first), ids(second)...))

		vs, err := keys.List(t.Context(), list(rstr.ApiKeyFilter_builder{Ref: theKey(two)}.Build()))
		x.NoError(err)
		x.Equal([][]byte{two}, ids(vs), "a filter's ref")
	})
}

// TestAListNamingAnybodyElseIsRefused: in any filter, and the person by another
// form of reference as well, and roster is not asked.
func TestAListNamingAnybodyElseIsRefused(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		keys, a := p.keys(t, p.kim)
		slug := rstr.HolderRef_builder{Slug: rstr.HolderRefBySlug_builder{
			Alias: proto.String("kim"), Tenant: rstr.TenantRef_builder{Id: p.tenant.Bytes()}.Build(),
		}.Build()}.Build()
		for name, req := range map[string]*rstr.ApiKeyListRequest{
			"somebody else":             list(rstr.ApiKeyFilter_builder{Holder: byId(p.lee)}.Build()),
			"somebody else, second":     list(&rstr.ApiKeyFilter{}, rstr.ApiKeyFilter_builder{Holder: byId(p.lee)}.Build()),
			"the person by their alias": list(rstr.ApiKeyFilter_builder{Holder: slug}.Build()),
			"an identifier of nothing":  list(rstr.ApiKeyFilter_builder{Holder: rstr.HolderRef_builder{Id: []byte{}}.Build()}.Build()),
		} {
			_, err := keys.List(t.Context(), req)
			require.Equal(t, codes.PermissionDenied, status.Code(err), name)
			require.ErrorContains(t, err, "name nobody", name)
		}
		require.Zero(t, a.asked.Load(), "roster was asked")
	})
}

// unsaid is the app's session naming `who`, at an app that does not know their
// tenant.
func unsaid(who pdid.Id) func(context.Context) (pdid.Id, pdid.Id, error) {
	return func(context.Context) (pdid.Id, pdid.Id, error) { return who, pdid.Nil, nil }
}

// TestATenantTheAppDoesNotSayIsReadOffThePersonsRow: the list is the one an app
// that says it is answered, and the person is read once within `person.Kept`,
// and not at all where the app says it or the request is refused.
func TestATenantTheAppDoesNotSayIsReadOffThePersonsRow(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		one, _ := p.key(t, p.kim)
		two, _ := p.key(t, p.kim)
		p.key(t, p.lee)
		p.issue(t, p.kim, p.Person(t, p.tenant, "levyan"), "/levyan.BillService/Get")

		said, a := p.keys(t, p.kim)
		want, err := said.List(t.Context(), list())
		x.NoError(err)
		x.ElementsMatch([][]byte{one, two}, ids(want))
		x.Equal([]string{rstr.ApiKeyService_List_FullMethodName}, a.methods(), "an app that says the tenant is asked nothing more")

		a = &asking{}
		keys := serves(t, relay.Config{Conn: p.Dial(t, a.option()), As: p.As, Who: unsaid(p.kim), App: loft})
		_, err = keys.List(t.Context(), list(rstr.ApiKeyFilter_builder{Holder: byId(p.lee)}.Build()))
		x.Equal(codes.PermissionDenied, status.Code(err))
		x.Empty(a.methods(), "roster was asked for a request that is refused")

		for range 2 {
			vs, err := keys.List(t.Context(), list())
			x.NoError(err)
			x.True(proto.Equal(want, vs), "%v", vs)
		}
		x.Equal([]string{
			rstr.HolderService_Get_FullMethodName,
			rstr.ApiKeyService_List_FullMethodName,
			rstr.ApiKeyService_List_FullMethodName,
		}, a.methods(), "the person is read once")
	})
}

// TestATenantNobodySaysIsNoList: an app that says no tenant and may not read
// people, and a person whose row says none, are `Unavailable` in the package's
// one sentence, with why in the app's log alone and no list asked for. A roster
// that could not be asked is `person`'s own answer.
func TestATenantNobodySaysIsNoList(t *testing.T) {
	why := "roster answers nothing about the person signed in"
	unanswered := func(t *testing.T, p place, after func(any)) {
		t.Helper()
		x := require.New(t)
		a := &asking{after: after}
		keys := serves(t, relay.Config{Conn: p.Dial(t, a.option()), As: p.As, Who: unsaid(p.kim), App: loft})
		var said bytes.Buffer
		vs, err := keys.List(log.Into(t.Context(), slog.New(slog.NewTextHandler(&said, nil))), list())
		x.Nil(vs)
		x.ErrorIs(err, relay.ErrUnreachable)
		x.Equal(codes.Unavailable, status.Code(err))
		x.Equal(relay.ErrUnreachable.Error(), status.Convert(err).Message())
		x.Equal(1, strings.Count(said.String(), "\n"), said.String())
		x.Contains(said.String(), "level=WARN")
		x.Contains(said.String(), "Config.Who answered no tenant")
		x.Contains(said.String(), why)
		x.Contains(said.String(), "HolderService/Get")
		x.Equal([]string{rstr.HolderService_Get_FullMethodName}, a.methods())
	}

	opts := []rostertest.Option{rostertest.App(loft), rostertest.Allow(rstr.SyncService_Watch_FullMethodName), rostertest.Serves("/loft.*/*")}
	t.Run("in this process", func(t *testing.T) {
		e := rostertest.NewEmbedded(t, opts...)
		unanswered(t, place{roster: e, kim: e.Kim}, nil)
	})
	t.Run("of its own", func(t *testing.T) {
		e := rostertest.NewExternal(t, opts...)
		unanswered(t, place{roster: e, kim: e.Kim}, nil)
	})
	t.Run("a row with none", func(t *testing.T) {
		onBoth(t, func(t *testing.T, p place) {
			unanswered(t, p, func(res any) {
				if v, ok := res.(*rstr.Holder); ok {
					v.ClearTenant()
				}
			})
		})
	})
	t.Run("a roster that is not there", func(t *testing.T) {
		x := require.New(t)
		keys := serves(t, relay.Config{
			Conn: silent{err: status.Error(codes.Unavailable, "dial tcp 10.0.0.7:8080: connection refused")},
			As:   func(ctx context.Context) (context.Context, error) { return ctx, nil },
			Who:  unsaid(pdid.New(pdid.Domain(2))), App: loft,
		})
		var said bytes.Buffer
		_, err := keys.List(log.Into(t.Context(), slog.New(slog.NewTextHandler(&said, nil))), list())
		x.ErrorIs(err, person.ErrUnreachable)
		x.Equal(codes.Unavailable, status.Code(err))
		x.Equal(relay.ErrUnreachable.Error(), status.Convert(err).Message())
		x.NotContains(said.String(), why, "which is for an app that may not read people")
	})
}

// TestTheMethodsAreTheFourPartsInOrder: with nothing twice.
func TestTheMethodsAreTheFourPartsInOrder(t *testing.T) {
	x := require.New(t)
	x.Equal(slices.Concat(relay.ApiKeysMethods, relay.MintingMethods, relay.HoldersMethods, relay.EmailsMethods), relay.Methods)
	x.Len(slices.Compact(slices.Sorted(slices.Values(relay.Methods))), len(relay.Methods))
}

// TestEachPartAsksRosterWhatItsOwnListSays: nothing outside it, and all of it --
// and a list of keys where the app says no tenant, the person's row besides.
func TestEachPartAsksRosterWhatItsOwnListSays(t *testing.T) {
	asks := func(t *testing.T, want []string, a *asking) {
		t.Helper()
		require.ElementsMatch(t, want, slices.Compact(slices.Sorted(slices.Values(a.methods()))))
	}
	onBoth(t, func(t *testing.T, p place) {
		p.address(t, p.kim, "kim@one.example", time.Now())
		id, _ := p.key(t, p.kim)
		keys, a := p.keys(t, p.kim)
		for method, err := range each(t.Context(), keys, id) {
			require.NoError(t, err, method)
		}
		asks(t, relay.ApiKeysMethods, a)

		a = &asking{}
		_, err := serves(t, relay.Config{Conn: p.Dial(t, a.option()), As: p.As, Who: unsaid(p.kim), App: loft}).List(t.Context(), list())
		require.NoError(t, err)
		asks(t, []string{rstr.ApiKeyService_List_FullMethodName, rstr.HolderService_Get_FullMethodName}, a)

		r, a := p.page(t, p.kim)
		_, err = r.Holders().Get(t.Context(), whoIs(nil))
		require.NoError(t, err)
		_, err = r.Holders().Portrait(t.Context(), &rstr.HolderPortraitRequest{})
		require.Equal(t, codes.NotFound, status.Code(err))
		asks(t, relay.HoldersMethods, a)

		r, a = p.page(t, p.kim)
		vs, err := r.Emails().List(t.Context(), &rstr.EmailListRequest{})
		require.NoError(t, err)
		require.Len(t, vs.GetItems(), 1)
		asks(t, relay.EmailsMethods, a)
	})
	t.Run("minting", func(t *testing.T) {
		p := minted(t, nil, serving()...)
		b := p.begin(t, p.kim, laptop)
		p.account.Approve(t, b.UserCode, p.lee)
		is(t, p.poll(p.kim, b.Handle), "refused", someoneElses)
		asks(t, relay.MintingMethods, p.roster)
	})
}

// TestAListNamingAnotherAppIsThisApps: this answers for one app, whatever a
// filter names.
func TestAListNamingAnotherAppIsThisApps(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		mine, _ := p.key(t, p.kim)
		levyan := p.Person(t, p.tenant, "levyan")
		p.issue(t, p.kim, levyan, "/levyan.BillService/Get")

		keys, _ := p.keys(t, p.kim)
		vs, err := keys.List(t.Context(), list(rstr.ApiKeyFilter_builder{App: byId(levyan)}.Build()))
		require.NoError(t, err)
		require.Equal(t, [][]byte{mine}, ids(vs))
	})
}

// unread is a roster that does not read the filter this build sends, as one of
// another wire does not: each list is asked with none.
type unread struct{ grpc.ClientConnInterface }

func (u unread) Invoke(ctx context.Context, method string, req, res any, opts ...grpc.CallOption) error {
	switch v := req.(type) {
	case *rstr.ApiKeyListRequest:
		v = proto.CloneOf(v)
		v.SetFilters(nil)
		req = v
	case *rstr.EmailListRequest:
		v = proto.CloneOf(v)
		v.SetFilters(nil)
		req = v
	}

	return u.ClientConnInterface.Invoke(ctx, method, req, res, opts...)
}

// TestAListRosterDidNotNarrowIsNotAnswered: one key that is another person's, or
// for another app, and the page is answered none, not its own person's, and no
// cursor. Why is in the app's log, with nothing of the key.
func TestAListRosterDidNotNarrowIsNotAnswered(t *testing.T) {
	refused := func(t *testing.T, keys rstr.ApiKeyServiceServer, req *rstr.ApiKeyListRequest, hidden ...string) {
		t.Helper()
		x := require.New(t)
		var said bytes.Buffer
		ctx := log.Into(t.Context(), slog.New(slog.NewTextHandler(&said, nil)))
		vs, err := keys.List(ctx, req)
		x.Nil(vs)
		x.ErrorIs(err, relay.ErrUnreachable)
		x.Equal(codes.Unavailable, status.Code(err))
		x.Equal(relay.ErrUnreachable.Error(), status.Convert(err).Message())
		x.Equal(1, strings.Count(said.String(), "\n"), said.String())
		x.Contains(said.String(), "level=WARN")
		x.Contains(said.String(), "not of one wire")
		x.Contains(said.String(), loft)
		for _, v := range hidden {
			x.NotContains(said.String(), v)
		}
	}
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		p.key(t, p.kim)
		id, _ := p.key(t, p.lee)
		theirs, err := p.box.ApiKey().Get(t.Context(), rstr.ApiKeyGetRequest_builder{Ref: theKey(id)}.Build())
		x.NoError(err)
		x.NotEmpty(theirs.GetName())
		key, err := pdid.From(id)
		x.NoError(err)
		hidden := []string{theirs.GetName(), key.String(), p.lee.String(), p.kim.String()}

		conn := unread{p.Dial(t)}
		as, err := p.As(t.Context())
		x.NoError(err)
		vs, err := rstr.NewApiKeyServiceClient(conn).List(as, list(rstr.ApiKeyFilter_builder{Holder: byId(p.kim)}.Build()))
		x.NoError(err)
		x.Contains(ids(vs), id, "roster narrowed the list, so this proves nothing")

		keys := serves(t, relay.Config{Conn: conn, As: p.As, Who: p.signedIn(p.kim), App: loft})
		refused(t, keys, list(), hidden...)

		// The person's own, and for another app by what its row says.
		another, a := p.keys(t, p.kim)
		a.after = func(res any) {
			for _, v := range res.(*rstr.ApiKeyListResponse).GetItems() {
				v.GetApp().SetAlias("levyan")
			}
		}
		refused(t, another, list(), "levyan")
	})
}

// TestAKeyIsReadByWhoseItIs: the person's own is answered with what was selected
// of it, and with whose and which app's it is.
func TestAKeyIsReadByWhoseItIs(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		id, _ := p.key(t, p.kim)
		keys, _ := p.keys(t, p.kim)
		for name, r := range map[string]struct {
			sel  *rstr.ApiKeySelect
			said bool
		}{
			"no select":          {nil, true},
			"the methods":        {rstr.ApiKeySelect_builder{Methods: proto.Bool(true)}.Build(), true},
			"nothing":            {&rstr.ApiKeySelect{}, false},
			"edges of their own": {rstr.ApiKeySelect_builder{Holder: rstr.HolderSelect_builder{Name: proto.Bool(true)}.Build(), App: rstr.HolderSelect_builder{Name: proto.Bool(true)}.Build()}.Build(), false},
		} {
			v, err := keys.Get(t.Context(), rstr.ApiKeyGetRequest_builder{Ref: theKey(id), Select: r.sel}.Build())
			require.NoError(t, err, name)
			require.Equal(t, id, v.GetId(), name)
			require.Equal(t, p.kim.Bytes(), v.GetHolder().GetId(), name)
			require.Equal(t, loft, v.GetApp().GetAlias(), name)
			require.Equal(t, r.said, len(v.GetMethods()) > 0, name)
		}
	})
}

// TestAnAnswerHoldsNothingElseOfTheHolderOrTheApp: than the holder's identifier,
// and the app's identifier and alias, whatever was selected -- and roster is
// asked for no more.
func TestAnAnswerHoldsNothingElseOfTheHolderOrTheApp(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		ref := byId(p.kim)
		was, err := p.box.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		_, err = p.box.Holder().Patch(t.Context(), rstr.HolderPatchRequest_builder{
			Ref: ref, DateUpdated: was.GetDateUpdated(), Labels: map[string]string{"desk": "4F"},
			Profile: rstr.Profile_builder{DisplayName: "Kim Minji", Title: "Archivist"}.Build(),
		}.Build())
		x.NoError(err)
		id, _ := p.key(t, p.kim)

		all := rstr.HolderSelect_builder{All: proto.Bool(true)}.Build()
		wide := rstr.ApiKeySelect_builder{All: proto.Bool(true), Holder: all, App: all}.Build()

		// Asked by the app with no relay between, it is all there to be answered.
		as, err := p.As(t.Context())
		x.NoError(err)
		v, err := rstr.NewApiKeyServiceClient(p.Dial(t)).Get(as, rstr.ApiKeyGetRequest_builder{Ref: theKey(id), Select: wide}.Build())
		x.NoError(err)
		x.Equal("Archivist", v.GetHolder().GetProfile().GetTitle(), "roster does not answer the app this, so this proves nothing")
		x.Equal("4F", v.GetHolder().GetLabels()["desk"])
		x.NotNil(v.GetApp().GetDateCreated())

		holder := rstr.Holder_builder{Id: p.kim.Bytes()}.Build()
		app := rstr.Holder_builder{Id: p.app.Bytes(), Alias: loft}.Build()
		keys, a := p.keys(t, p.kim)
		var came []*rstr.ApiKey
		a.after = func(res any) {
			switch v := res.(type) {
			case *rstr.ApiKey:
				came = append(came, proto.CloneOf(v))
			case *rstr.ApiKeyListResponse:
				for _, v := range v.GetItems() {
					came = append(came, proto.CloneOf(v))
				}
			}
		}
		for name, sel := range map[string]*rstr.ApiKeySelect{
			"no select":              nil,
			"all":                    rstr.ApiKeySelect_builder{All: proto.Bool(true)}.Build(),
			"all of the two as well": wide,
			"all of the two alone":   rstr.ApiKeySelect_builder{Holder: all, App: all}.Build(),
		} {
			came = nil
			v, err := keys.Get(t.Context(), rstr.ApiKeyGetRequest_builder{Ref: theKey(id), Select: sel}.Build())
			x.NoError(err, name)
			vs, err := keys.List(t.Context(), rstr.ApiKeyListRequest_builder{Select: sel}.Build())
			x.NoError(err, name)
			x.Len(vs.GetItems(), 1, name)
			x.Len(came, 2, name)
			for _, v := range append(came, v, vs.GetItems()[0]) {
				x.True(proto.Equal(holder, v.GetHolder()), "%s: of the holder: %v", name, v.GetHolder())
				x.True(proto.Equal(app, v.GetApp()), "%s: of the app: %v", name, v.GetApp())
			}
		}
	})
}

// TestAKeyOfSomebodyElsesReadsAsOneThatNeverWas: another person's, one for
// another app and one of roster's own are `NotFound` in the words a key that
// never was gets, read or ended.
func TestAKeyOfSomebodyElsesReadsAsOneThatNeverWas(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		keys, _ := p.keys(t, p.kim)
		theirs, _ := p.key(t, p.lee)

		// The app administers another app as well, so that roster answers it the
		// keys for that one, and what refuses one here is this package.
		levyan := p.Person(t, p.tenant, "levyan")
		_, err := p.box.Binding().Add(t.Context(), rstr.BindingAddRequest_builder{
			Holder: byId(p.app), App: byId(levyan),
			Role: rstr.RoleRef_builder{Slug: rstr.RoleRefBySlug_builder{
				Alias: proto.String(rstr.RoleAppAdministrator), Tenant: rstr.TenantRef_builder{Id: p.tenant.Bytes()}.Build(),
			}.Build()}.Build(),
		}.Build())
		require.NoError(t, err)
		another := p.issue(t, p.kim, levyan, "/levyan.BillService/Get")
		as, err := p.As(t.Context())
		require.NoError(t, err)
		_, err = rstr.NewApiKeyServiceClient(p.Dial(t)).Get(as, rstr.ApiKeyGetRequest_builder{Ref: theKey(another)}.Build())
		require.NoError(t, err, "roster does not answer the app the other's key, so this proves nothing")

		never := pdid.New(pdid.Domain(14)).Bytes()
		_, want := keys.Get(t.Context(), rstr.ApiKeyGetRequest_builder{Ref: theKey(never)}.Build())
		require.Equal(t, codes.NotFound, status.Code(want))

		for name, id := range map[string][]byte{
			"never was":           never,
			"another person's":    theirs,
			"for another app":     another,
			"one of roster's own": p.issue(t, p.kim, pdid.Nil, rstr.MeService_Get_FullMethodName),
		} {
			_, err := keys.Get(t.Context(), rstr.ApiKeyGetRequest_builder{Ref: theKey(id)}.Build())
			require.Equal(t, want.Error(), errText(err), name)
			_, err = keys.Revoke(t.Context(), rstr.ApiKeyRevokeRequest_builder{Ref: theKey(id)}.Build())
			require.Equal(t, want.Error(), errText(err), name)
		}
	})
}

func errText(err error) string {
	if err == nil {
		return ""
	}

	return err.Error()
}

// TestAKeyOfSomebodyElsesIsNotEnded: and it works at roster afterwards.
func TestAKeyOfSomebodyElsesIsNotEnded(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		id, token := p.key(t, p.lee)
		keys, _ := p.keys(t, p.kim)
		_, err := keys.Revoke(t.Context(), rstr.ApiKeyRevokeRequest_builder{Ref: theKey(id)}.Build())
		require.Equal(t, codes.NotFound, status.Code(err))

		v, err := p.introspect(t, token)
		require.NoError(t, err, "the key was ended")
		require.Equal(t, p.lee.Bytes(), v.GetId())
	})
}

// TestAKeyThePersonEndsIsEndedAtRosterByTheApp: roster says it is no token, and
// the trail that the app's holder ended it.
func TestAKeyThePersonEndsIsEndedAtRosterByTheApp(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		id, token := p.key(t, p.kim)
		keys, _ := p.keys(t, p.kim)
		res, err := keys.Revoke(t.Context(), rstr.ApiKeyRevokeRequest_builder{Ref: theKey(id)}.Build())
		x.NoError(err)
		x.NotNil(res.GetDateRevoked())

		_, err = p.introspect(t, token)
		x.Equal(codes.NotFound, status.Code(err), "the key still works")
		v, err := p.box.ApiKey().Get(t.Context(), rstr.ApiKeyGetRequest_builder{Ref: theKey(id)}.Build())
		x.NoError(err)
		x.True(res.GetDateRevoked().AsTime().Equal(v.GetDateRevoked().AsTime()), "roster's own stamp is the answer")

		vs, err := p.box.Audit().List(t.Context(), rstr.AuditListRequest_builder{
			Filters: []*rstr.AuditFilter{rstr.AuditFilter_builder{ObjectId: id}.Build()},
		}.Build())
		x.NoError(err)
		by := [][]byte{}
		for _, v := range vs.GetItems() {
			if v.GetAction() == rstr.ApiKeyService_Revoke_FullMethodName {
				by = append(by, v.GetActorId())
			}
		}
		x.Equal([][]byte{p.app.Bytes()}, by, "who the trail says ended it")
	})
}

// TestAKeyIsNamedByItsIdentifier: by nothing else, and roster is not asked.
func TestAKeyIsNamedByItsIdentifier(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		keys, a := p.keys(t, p.kim)
		for name, ref := range map[string]*rstr.ApiKeyRef{
			"its alias":  rstr.ApiKeyRef_builder{Slug: rstr.ApiKeyRefBySlug_builder{Alias: proto.String("ci"), Holder: byId(p.kim)}.Build()}.Build(),
			"its secret": rstr.ApiKeyRef_builder{Secret: []byte("hash")}.Build(),
			"nothing":    {},
			"no ref":     nil,
		} {
			_, err := keys.Get(t.Context(), rstr.ApiKeyGetRequest_builder{Ref: ref}.Build())
			require.Equal(t, codes.InvalidArgument, status.Code(err), name)
			_, err = keys.Revoke(t.Context(), rstr.ApiKeyRevokeRequest_builder{Ref: ref}.Build())
			require.Equal(t, codes.InvalidArgument, status.Code(err), name)
		}
		require.Zero(t, a.asked.Load(), "roster was asked")
	})
}

// each is every method served, asked about the key `id`.
func each(ctx context.Context, keys rstr.ApiKeyServiceServer, id []byte) map[string]error {
	_, l := keys.List(ctx, list())
	_, g := keys.Get(ctx, rstr.ApiKeyGetRequest_builder{Ref: theKey(id)}.Build())
	_, r := keys.Revoke(ctx, rstr.ApiKeyRevokeRequest_builder{Ref: theKey(id)}.Build())

	return map[string]error{"List": l, "Get": g, "Revoke": r}
}

// TestWithNobodySignedInRosterIsNotAsked: each method is `Unauthenticated`, and
// any other error of the app's own is the answer as it is.
func TestWithNobodySignedInRosterIsNotAsked(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		id, _ := p.key(t, p.kim)
		a := &asking{}
		conn := p.Dial(t, a.option())
		who := func(err error) rstr.ApiKeyServiceServer {
			return serves(t, relay.Config{Conn: conn, As: p.As, App: loft, Who: func(context.Context) (pdid.Id, pdid.Id, error) {
				return p.kim, p.tenant, err
			}})
		}
		for name, err := range each(t.Context(), who(relay.ErrNobody), id) {
			require.Equal(t, codes.Unauthenticated, status.Code(err), name)
			require.ErrorIs(t, err, relay.ErrNobody, name)
		}
		down := status.Error(codes.Unavailable, "the sessions are being moved")
		for name, err := range each(t.Context(), who(down), id) {
			require.Equal(t, down, err, name)
		}
		require.Zero(t, a.asked.Load(), "roster was asked")
	})
}

// TestNoAnswerHoldsASecret: not one selected, and not one roster itself had
// answered, which it does not -- so it is put in each answer on its way here.
func TestNoAnswerHoldsASecret(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		x := require.New(t)
		id, _ := p.key(t, p.kim)
		keys, a := p.keys(t, p.kim)
		put := 0
		a.after = func(res any) {
			switch v := res.(type) {
			case *rstr.ApiKey:
				v.SetSecret([]byte("hash"))
				put++
			case *rstr.ApiKeyListResponse:
				for _, v := range v.GetItems() {
					v.SetSecret([]byte("hash"))
					put++
				}
			}
		}
		sel := rstr.ApiKeySelect_builder{All: proto.Bool(true), Secret: proto.Bool(true)}.Build()

		vs, err := keys.List(t.Context(), rstr.ApiKeyListRequest_builder{Select: sel}.Build())
		x.NoError(err)
		x.Len(vs.GetItems(), 1)
		x.Empty(vs.GetItems()[0].GetSecret(), "List")
		v, err := keys.Get(t.Context(), rstr.ApiKeyGetRequest_builder{Ref: theKey(id), Select: sel}.Build())
		x.NoError(err)
		x.Empty(v.GetSecret(), "Get")
		x.Equal(2, put, "no secret was put, so this proves nothing")

		// Revoke answers a stamp, and has no field for one.
		x.Nil((&rstr.ApiKeyRevokeResponse{}).ProtoReflect().Descriptor().Fields().ByName("secret"))
	})
}

// TestARefusalOfRostersPassesAsItIs: one of the request, its code and its words.
func TestARefusalOfRostersPassesAsItIs(t *testing.T) {
	onBoth(t, func(t *testing.T, p place) {
		req := rstr.ApiKeyListRequest_builder{After: "no cursor"}.Build()
		as, err := p.As(t.Context())
		require.NoError(t, err)
		_, want := rstr.NewApiKeyServiceClient(p.Dial(t)).List(as, req)
		require.Equal(t, codes.InvalidArgument, status.Code(want))

		keys, _ := p.keys(t, p.kim)
		_, err = keys.List(t.Context(), req)
		require.Equal(t, want.Error(), errText(err))
	})
}

// TestWhatRosterRefusesOfTheAppIsNotThePersonsAnswer: an app that does not hold
// [relay.Methods] for itself, and one whose key is no good, are each
// `Unavailable` in one sentence, and what roster said is in the app's log.
func TestWhatRosterRefusesOfTheAppIsNotThePersonsAnswer(t *testing.T) {
	refused := func(t *testing.T, c relay.Config, id []byte, code codes.Code) {
		t.Helper()
		var said bytes.Buffer
		ctx := log.Into(t.Context(), slog.New(slog.NewTextHandler(&said, nil)))
		for method, err := range each(ctx, serves(t, c), id) {
			require.ErrorIs(t, err, relay.ErrUnreachable, method)
			require.Equal(t, codes.Unavailable, status.Code(err), method)
			require.Equal(t, relay.ErrUnreachable.Error(), status.Convert(err).Message(), method)
		}
		require.Equal(t, 3, strings.Count(said.String(), "level=WARN"), said.String())
		require.Equal(t, 3, strings.Count(said.String(), "roster refused the app"), said.String())
		require.Equal(t, 3, strings.Count(said.String(), "code = "+code.String()+" desc = "), said.String())
	}

	// With no methods of its own the app is not its own administrator, and what
	// it is allowed of `ApiKeyService` across the tenant reaches its own keys alone.
	opts := []rostertest.Option{rostertest.App(loft), rostertest.Allow(relay.Methods...)}
	key := func(t *testing.T, p place) []byte {
		return p.issue(t, p.kim, p.app, get)
	}
	config := func(t *testing.T, p place) relay.Config {
		return relay.Config{Conn: p.Dial(t), As: p.As, Who: p.signedIn(p.kim), App: loft}
	}
	t.Run("in this process", func(t *testing.T) {
		e := rostertest.NewEmbedded(t, opts...)
		p := place{roster: e, box: e.Roster.Own(), tenant: e.Dir, kim: e.Kim, app: e.App}
		refused(t, config(t, p), key(t, p), codes.PermissionDenied)
	})
	t.Run("of its own", func(t *testing.T) {
		e := rostertest.NewExternal(t, opts...)
		p := place{roster: e, box: e.Server.Ungated, tenant: e.Acme, kim: e.Kim, app: e.App}
		id, c := key(t, p), config(t, p)
		refused(t, c, id, codes.PermissionDenied)

		c.As = rostertest.At("rk_nobody", "acme")
		refused(t, c, id, codes.Unauthenticated)
	})
}

// silent is a roster that takes a call and says nothing until it ends, or
// answers `err` where there is one.
type silent struct {
	grpc.ClientConnInterface
	err error
}

func (s silent) Invoke(ctx context.Context, _ string, _, _ any, _ ...grpc.CallOption) error {
	if s.err != nil {
		return s.err
	}
	<-ctx.Done()

	return status.FromContextError(ctx.Err()).Err()
}

// TestARosterThatCouldNotBeAskedIsSaidInOneSentence: one that is not there, one
// that does not answer in [relay.Wait] and an `As` that failed are each
// `Unavailable`, with nothing of where roster is dialed; and a call whose caller
// left is the caller's doing.
func TestARosterThatCouldNotBeAskedIsSaidInOneSentence(t *testing.T) {
	relay.ShortenWait(t, 20*time.Millisecond)
	id := pdid.New(pdid.Domain(14)).Bytes()
	as := func(ctx context.Context) (context.Context, error) { return ctx, nil }
	who := place{tenant: pdid.New(pdid.Domain(1))}.signedIn(pdid.New(pdid.Domain(2)))
	noKey := errors.New("the key file is gone")
	for name, c := range map[string]relay.Config{
		"not there":      {Conn: silent{err: status.Error(codes.Unavailable, "dial tcp 10.0.0.7:8080: connection refused")}, As: as},
		"says nothing":   {Conn: silent{}, As: as},
		"no key to call": {Conn: silent{}, As: func(context.Context) (context.Context, error) { return nil, noKey }},
	} {
		c.Who, c.App = who, loft
		for method, err := range each(t.Context(), serves(t, c), id) {
			require.ErrorIs(t, err, relay.ErrUnreachable, "%s: %s", name, method)
			require.Equal(t, codes.Unavailable, status.Code(err), "%s: %s", name, method)
			require.Equal(t, relay.ErrUnreachable.Error(), status.Convert(err).Message(), "%s: %s", name, method)
			require.Equal(t, name == "no key to call", errors.Is(err, noKey), "%s: %s", name, method)
		}
	}

	left, cancel := context.WithCancel(t.Context())
	cancel()
	for method, err := range each(left, serves(t, relay.Config{Conn: silent{}, As: as, Who: who, App: loft}), id) {
		require.Equal(t, codes.Canceled, status.Code(err), method)
		require.NotErrorIs(t, err, relay.ErrUnreachable, method)
	}
}

// TestWhatIsNotServedIsUnimplemented: a key is minted by the person, and an app
// is not them; nor is anything else of the service here.
func TestWhatIsNotServedIsUnimplemented(t *testing.T) {
	keys := serves(t, relay.Config{
		Conn: silent{}, App: loft,
		As:  func(ctx context.Context) (context.Context, error) { return ctx, nil },
		Who: place{}.signedIn(pdid.New(pdid.Domain(2))),
	})
	ctx := t.Context()
	_, issue := keys.Issue(ctx, &rstr.ApiKeyIssueRequest{})
	_, add := keys.Add(ctx, &rstr.ApiKeyAddRequest{})
	_, patch := keys.Patch(ctx, &rstr.ApiKeyPatchRequest{})
	_, erase := keys.Erase(ctx, &rstr.ApiKeyRef{})
	_, renounce := keys.Renounce(ctx, &rstr.ApiKeyRenounceRequest{})
	for name, err := range map[string]error{"Issue": issue, "Add": add, "Patch": patch, "Erase": erase, "Renounce": renounce} {
		require.Equal(t, codes.Unimplemented, status.Code(err), name)
	}
}

// TestARelayIsNotMadeOfHalfAConfig: each of the four is needed, and the refusal
// names the one that is not there.
func TestARelayIsNotMadeOfHalfAConfig(t *testing.T) {
	for name, without := range map[string]func(*relay.Config){
		"Conn": func(c *relay.Config) { c.Conn = nil },
		"As":   func(c *relay.Config) { c.As = nil },
		"Who":  func(c *relay.Config) { c.Who = nil },
		"App":  func(c *relay.Config) { c.App = "" },
	} {
		c := relay.Config{
			Conn: silent{}, App: loft,
			As:  func(ctx context.Context) (context.Context, error) { return ctx, nil },
			Who: place{}.signedIn(pdid.New(pdid.Domain(2))),
		}
		_, err := relay.New(c)
		require.NoError(t, err)
		without(&c)
		_, err = relay.New(c)
		require.ErrorContains(t, err, "relay: "+name+":")
	}
}
