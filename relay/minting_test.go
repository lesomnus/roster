package relay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/relay"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/terminal"
)

// door is roster's front door as the app reaches it: it counts what is asked of
// it, and keeps what no page and no log may hold.
type door struct {
	mu      sync.Mutex
	next    http.RoundTripper
	asked   int
	secrets []string // each device code and each key it answered
}

func (d *door) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := d.next.RoundTrip(r)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked++
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(res.Body)
	res.Body.Close()
	res.Body = io.NopCloser(bytes.NewReader(raw))
	var v struct {
		DeviceCode string `json:"device_code"`
		Token      string `json:"token"`
	}
	_ = json.Unmarshal(raw, &v)
	for _, s := range []string{v.DeviceCode, v.Token} {
		if s != "" {
			d.secrets = append(d.secrets, s)
		}
	}

	return res, err
}

// last is the last secret the front door answered, which after a poll that was
// answered a key is that key.
func (d *door) last() string { return d.secrets[len(d.secrets)-1] }

// page is an app that mounts [relay.Relay.Minting], with roster and its front
// door behind it, and a page for whoever is signed in.
type page struct {
	place
	e       *rostertest.External
	account *rostertest.Account
	door    *door
	roster  *asking
	config  relay.Config
	said    *bytes.Buffer // the app's log
	h       http.Handler
}

type session struct{}

// minted is an app installed as `opts` say, at which kim and lee hold `get`.
func minted(t *testing.T, change func(*relay.Config), opts ...rostertest.Option) *page {
	t.Helper()
	e := rostertest.NewExternal(t, append([]rostertest.Option{rostertest.App(loft)}, opts...)...)
	p := &page{
		place:   place{e, e.Server.Ungated, e.Acme, e.Kim, e.Person(t, e.Acme, "lee"), e.App},
		e:       e,
		account: e.Account(t),
		roster:  &asking{},
		said:    &bytes.Buffer{},
	}
	role, err := p.box.Role().Add(t.Context(), rstr.RoleAddRequest_builder{
		Tenant: rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build(), App: byId(e.App), Alias: "staff", Methods: []string{get},
	}.Build())
	require.NoError(t, err)
	for _, who := range []pdid.Id{p.kim, p.lee} {
		_, err = p.box.Binding().Add(t.Context(), rstr.BindingAddRequest_builder{
			Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Holder: byId(who),
		}.Build())
		require.NoError(t, err)
	}

	p.door = &door{next: p.account.Http.Transport}
	p.config = relay.Config{
		Conn: p.Dial(t, p.roster.option()), As: p.As, App: loft,
		Account: terminal.Account{At: p.account.At, Http: &http.Client{Transport: p.door}},
		Who: func(ctx context.Context) (pdid.Id, pdid.Id, error) {
			who, ok := ctx.Value(session{}).(pdid.Id)
			if !ok {
				return pdid.Nil, pdid.Nil, relay.ErrNobody
			}

			return who, e.Acme, nil
		},
	}
	if change != nil {
		change(&p.config)
	}
	p.h = mounts(t, p.config)

	return p
}

// serving is what an app that serves methods and checks keys is installed with.
func serving() []rostertest.Option {
	return []rostertest.Option{
		rostertest.Allow(pdpb.TokenService_Introspect_FullMethodName),
		rostertest.Serves("/loft.*/*"),
	}
}

func mounts(t *testing.T, c relay.Config) http.Handler {
	t.Helper()
	r, err := relay.New(c)
	require.NoError(t, err)
	m := http.NewServeMux()
	m.Handle("/keys/", http.StripPrefix("/keys", r.Minting()))

	return m
}

// said is what the page was answered. Its body is in no failure's message:
// it may hold a key or a handle.
type said struct {
	code   int
	header http.Header
	body   string
	fields []string

	Handle      string `json:"handle"`
	UserCode    string `json:"user_code"`
	Uri         string `json:"verification_uri"`
	Complete    string `json:"verification_uri_complete"`
	ExpiresIn   int    `json:"expires_in"`
	Interval    int    `json:"interval"`
	Token       string `json:"token"`
	Error       string `json:"error"`
	Description string `json:"error_description"`
}

func (p *page) ask(who pdid.Id, method, path, kind, body string) said {
	ctx := log.Into(context.Background(), slog.New(slog.NewTextHandler(p.said, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if who != pdid.Nil {
		ctx = context.WithValue(ctx, session{}, who)
	}
	req := httptest.NewRequestWithContext(ctx, method, "/keys"+path, strings.NewReader(body))
	if kind != "" {
		req.Header.Set("content-type", kind)
	}
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, req)

	v := said{code: w.Code, header: w.Header(), body: w.Body.String()}
	if w.Header().Get("content-type") == "application/json" {
		_ = json.Unmarshal(w.Body.Bytes(), &v)
		all := map[string]any{}
		_ = json.Unmarshal(w.Body.Bytes(), &all)
		v.fields = slices.Sorted(maps.Keys(all))
	}

	return v
}

func (p *page) post(who pdid.Id, path, body string) said {
	return p.ask(who, http.MethodPost, path, "application/json", body)
}

const laptop = `{"name":"laptop","allow":["` + get + `"]}`

// begin is a begin that is answered.
func (p *page) begin(t *testing.T, who pdid.Id, body string) said {
	t.Helper()
	v := p.post(who, "/begin", body)
	require.Equal(t, http.StatusOK, v.code)

	return v
}

func (p *page) poll(who pdid.Id, handle string) said {
	return p.post(who, "/poll", `{"handle":"`+handle+`"}`)
}

// is holds an answer to one of the front door's words, and to no key in it.
func is(t *testing.T, v said, word, description string) {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, v.code)
	require.Equal(t, word, v.Error)
	require.Equal(t, description, v.Description)
	require.True(t, v.Token == "", "a key was answered")
}

// keysOf is every key somebody has, by name.
func (p *page) keysOf(t *testing.T, who pdid.Id) map[string]*rstr.ApiKey {
	t.Helper()
	vs, err := p.box.ApiKey().List(t.Context(), rstr.ApiKeyListRequest_builder{
		Filters: []*rstr.ApiKeyFilter{rstr.ApiKeyFilter_builder{Holder: byId(who)}.Build()},
	}.Build())
	require.NoError(t, err)
	out := map[string]*rstr.ApiKey{}
	for _, v := range vs.GetItems() {
		out[v.GetAlias()] = v
	}

	return out
}

// approves is `who` saying yes at the front door to what roster may refuse, and
// what its page showed them.
func approves(t *testing.T, p *page, userCode string, who pdid.Id) (int, string) {
	t.Helper()
	x := require.New(t)
	v, err := p.box.Holder().Get(t.Context(), rstr.HolderGetRequest_builder{Ref: byId(who)}.Build())
	x.NoError(err)
	jar, err := cookiejar.New(nil)
	x.NoError(err)
	browser := &http.Client{Jar: jar, Transport: p.account.Http.Transport}
	post := func(path string, body map[string]string) (int, string) {
		raw, err := json.Marshal(body)
		x.NoError(err)
		res, err := browser.Post(p.account.At+path, "application/json", bytes.NewReader(raw))
		x.NoError(err)
		defer res.Body.Close()
		out, err := io.ReadAll(res.Body)
		x.NoError(err)

		return res.StatusCode, strings.TrimSpace(string(out))
	}
	code, _ := post("/session", map[string]string{"alias": v.GetAlias(), "password": p.e.Password(t, who)})
	x.Equal(http.StatusNoContent, code)

	return post("/device/approve", map[string]string{"user_code": userCode})
}

const someoneElses = "the key was approved by somebody other than the person signed in here, and was ended"

// TestAKeyBegunAtTheAppAndApprovedByThePersonIsAnsweredOnce: with the names the
// front door answers less the device code; it works at the app, as theirs, and
// the handle is nothing afterwards.
func TestAKeyBegunAtTheAppAndApprovedByThePersonIsAnsweredOnce(t *testing.T) {
	x := require.New(t)
	p := minted(t, nil, serving()...)

	end := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	b := p.begin(t, p.kim, `{"name":"laptop","allow":["`+get+`"],"scope":"share:1","date_expired":"`+end.Format(time.RFC3339)+`"}`)
	x.Equal([]string{"expires_in", "handle", "interval", "user_code", "verification_uri", "verification_uri_complete"}, b.fields)
	x.Equal("no-store", b.header.Get("cache-control"))
	x.True(len(b.Handle) == 43, "thirty-two bytes, base64url")
	x.Equal(p.account.At+"/device", b.Uri)
	x.Equal(b.Uri+"?user_code="+b.UserCode, b.Complete)
	x.Equal(900, b.ExpiresIn)
	x.Equal(5, b.Interval)

	p.account.Approve(t, b.UserCode, p.kim)
	v := p.poll(p.kim, b.Handle)
	x.Equal(http.StatusOK, v.code)
	x.Equal([]string{"token"}, v.fields)
	x.Equal("no-store", v.header.Get("cache-control"))

	k, err := p.introspect(t, v.Token)
	x.NoError(err)
	x.Equal(p.kim.Bytes(), k.GetId())
	x.Equal([]string{get}, k.GetGrant().GetActions())
	x.Equal("share:1", k.GetScope())
	x.True(end.Equal(k.GetDateExpired().AsTime()), "the end the page asked for")

	is(t, p.poll(p.kim, b.Handle), "expired_token", "")
}

// TestAPageMayAskForAKeyThatAllowsNothing: the key is always for the app, so
// `allow` may be left out, and what the page is answered says who its person is
// there and allows them nothing.
func TestAPageMayAskForAKeyThatAllowsNothing(t *testing.T) {
	for name, body := range map[string]string{
		"left out": `{"name":"laptop","scope":"share:1"}`,
		"empty":    `{"name":"laptop","scope":"share:1","allow":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			x := require.New(t)
			p := minted(t, nil, serving()...)
			b := p.begin(t, p.kim, body)
			p.account.Approve(t, b.UserCode, p.kim)
			v := p.poll(p.kim, b.Handle)
			x.Equal(http.StatusOK, v.code)

			k, err := p.introspect(t, v.Token)
			x.NoError(err)
			x.Equal(p.kim.Bytes(), k.GetId())
			x.Equal("share:1", k.GetScope())
			x.False(k.GetGrant().GetAnyAction())
			x.Empty(k.GetGrant().GetActions())
		})
	}
}

// TestTheKeyIsForTheAppWhateverThePageSent: a page that names an app, or asks
// for a delegation, is refused with the front door not asked, and the key made
// is for [relay.Config.App].
func TestTheKeyIsForTheAppWhateverThePageSent(t *testing.T) {
	x := require.New(t)
	p := minted(t, nil, serving()...)
	for field, body := range map[string]string{
		"app":      `{"name":"laptop","app":"levyan","allow":["` + get + `"]}`,
		"delegate": `{"name":"laptop","delegate":true,"allow":["` + get + `"]}`,
	} {
		v := p.post(p.kim, "/begin", body)
		x.Equal(http.StatusBadRequest, v.code, field)
		x.Equal(field+": this request has no such field\n", v.body)
	}
	x.Zero(p.door.asked, "the front door was asked")

	b := p.begin(t, p.kim, laptop)
	p.account.Approve(t, b.UserCode, p.kim)
	x.Equal(http.StatusOK, p.poll(p.kim, b.Handle).code)
	v, err := p.box.ApiKey().Get(t.Context(), rstr.ApiKeyGetRequest_builder{
		Ref:    theKey(p.keysOf(t, p.kim)["laptop"].GetId()),
		Select: rstr.ApiKeySelect_builder{App: &rstr.HolderSelect{}}.Build(),
	}.Build())
	x.NoError(err)
	x.Equal(p.app.Bytes(), v.GetApp().GetId())
}

// TestAKeyDeniedIsAccessDeniedAndOneRosterWillNotMakeIsRefused: the second in
// the sentence the person was shown, and each is over.
func TestAKeyDeniedIsAccessDeniedAndOneRosterWillNotMakeIsRefused(t *testing.T) {
	p := minted(t, nil, serving()...)
	b := p.begin(t, p.kim, laptop)
	p.account.Deny(t, b.UserCode, p.kim)
	is(t, p.poll(p.kim, b.Handle), "access_denied", "")
	is(t, p.poll(p.kim, b.Handle), "expired_token", "")

	b = p.begin(t, p.kim, `{"name":"laptop","allow":["/loft.AssetService/Erase"]}`)
	code, shown := approves(t, p, b.UserCode, p.kim)
	require.Equal(t, http.StatusForbidden, code)
	is(t, p.poll(p.kim, b.Handle), "refused", shown)
	is(t, p.poll(p.kim, b.Handle), "expired_token", "")
}

// TestAKeySomebodyElseApprovedIsEndedAndNotAnswered: the page is told so, the
// key is none at roster, its name is free, and what else they have is as it
// was.
func TestAKeySomebodyElseApprovedIsEndedAndNotAnswered(t *testing.T) {
	x := require.New(t)
	p := minted(t, nil, serving()...)

	b := p.begin(t, p.kim, laptop)
	p.account.Approve(t, b.UserCode, p.lee)
	other, token := p.key(t, p.lee)
	x.Contains(p.keysOf(t, p.lee), "laptop", "no key was made, so this proves nothing")

	is(t, p.poll(p.kim, b.Handle), "refused", someoneElses)
	_, err := p.introspect(t, p.door.last())
	x.Equal(codes.NotFound, status.Code(err), "the key still works")
	x.NotContains(p.keysOf(t, p.lee), "laptop")
	is(t, p.poll(p.kim, b.Handle), "expired_token", "")

	v, err := p.introspect(t, token)
	x.NoError(err, "another key of theirs was ended")
	x.Equal(other, v.GetCredentialId())

	// The name is theirs to use again, at once.
	b = p.begin(t, p.lee, laptop)
	p.account.Approve(t, b.UserCode, p.lee)
	x.Equal(http.StatusOK, p.poll(p.lee, b.Handle).code)
}

// TestAHandleIsNothingToAnybodyButWhoBeganIt: another session is answered as one
// that never was is, the front door is not asked, and the one who began it is
// answered the key afterwards. One that lapsed reads the same.
func TestAHandleIsNothingToAnybodyButWhoBeganIt(t *testing.T) {
	x := require.New(t)
	kept := &counted{}
	p := minted(t, func(c *relay.Config) { c.Pending = kept }, serving()...)
	b := p.begin(t, p.kim, laptop)
	p.account.Approve(t, b.UserCode, p.kim)

	x.NoError(kept.Keep(t.Context(), "lapsed", relay.Waiting{Holder: p.kim, DeviceCode: "code", Expires: time.Now().Add(-time.Second)}))
	was := p.door.asked
	theirs, never, lapsed := p.poll(p.lee, b.Handle), p.poll(p.lee, "never"), p.poll(p.kim, "lapsed")
	is(t, theirs, "expired_token", "")
	x.True(theirs.body == never.body && never.body == lapsed.body, "the three are told apart")
	x.Equal(was, p.door.asked, "the front door was asked")

	x.Equal(http.StatusOK, p.poll(p.kim, b.Handle).code)
}

// TestACodeNobodyAnsweredIsPendingAndOneAskedTooSoonIsSlowDown: as the front
// door says each, and the code is still good.
func TestACodeNobodyAnsweredIsPendingAndOneAskedTooSoonIsSlowDown(t *testing.T) {
	p := minted(t, nil, serving()...)
	b := p.begin(t, p.kim, laptop)
	is(t, p.poll(p.kim, b.Handle), "authorization_pending", "")
	is(t, p.poll(p.kim, b.Handle), "slow_down", "")
	p.account.Approve(t, b.UserCode, p.kim)
	require.Equal(t, http.StatusOK, p.poll(p.kim, b.Handle).code)
}

// TestWithNobodySignedInTheFrontDoorIsNotAsked: nor roster, and nor is either
// where the app's own session could not be read, which is no answer that sends
// somebody to sign in.
func TestWithNobodySignedInTheFrontDoorIsNotAsked(t *testing.T) {
	var broken error
	p := minted(t, func(c *relay.Config) {
		who := c.Who
		c.Who = func(ctx context.Context) (pdid.Id, pdid.Id, error) {
			if broken != nil {
				return pdid.Nil, pdid.Nil, broken
			}
			return who(ctx)
		}
	}, serving()...)
	b := p.begin(t, p.kim, laptop)
	p.account.Approve(t, b.UserCode, p.kim)
	was := p.door.asked
	require.Equal(t, http.StatusUnauthorized, p.post(pdid.Nil, "/begin", laptop).code)
	require.Equal(t, http.StatusUnauthorized, p.poll(pdid.Nil, b.Handle).code)

	broken = errors.New("dial tcp 10.0.0.7:6379: connection refused")
	for _, v := range []said{p.post(p.kim, "/begin", laptop), p.poll(p.kim, b.Handle)} {
		require.Equal(t, http.StatusInternalServerError, v.code)
		require.False(t, strings.Contains(v.body, "10.0.0.7"), "the page was told where the sessions are")
	}
	require.Contains(t, p.said.String(), "10.0.0.7")
	require.Equal(t, was, p.door.asked, "the front door was asked")
	require.Zero(t, p.roster.asked.Load(), "roster was asked")
}

// TestAMintingRequestIsAPostOfJsonWithTheFieldsItNames: anything else is
// refused, and the front door is not asked.
func TestAMintingRequestIsAPostOfJsonWithTheFieldsItNames(t *testing.T) {
	x := require.New(t)
	p := minted(t, nil, serving()...)
	for path, body := range map[string]string{"/begin": laptop, "/poll": `{"handle":"never"}`} {
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPut} {
			v := p.ask(p.kim, method, path, "application/json", body)
			x.Equal(http.StatusMethodNotAllowed, v.code, "%s %s", method, path)
			x.Equal(http.MethodPost, v.header.Get("allow"))
		}
		for _, kind := range []string{"", "text/plain", "application/x-www-form-urlencoded"} {
			x.Equal(http.StatusUnsupportedMediaType, p.ask(p.kim, http.MethodPost, path, kind, body).code, "%s %q", path, kind)
		}
		v := p.post(p.kim, path, `{"handles":"a"}`)
		x.Equal(http.StatusBadRequest, v.code, path)
		x.Equal("handles: this request has no such field\n", v.body)
		x.Equal(http.StatusBadRequest, p.post(p.kim, path, "no json").code, path)
		x.Equal(http.StatusBadRequest, p.post(p.kim, path, `{"handle":"`+strings.Repeat("a", 9<<10)+`"}`).code, path)
	}
	x.Zero(p.door.asked, "the front door was asked")

	v := p.ask(p.kim, http.MethodPost, "/begin", "application/json; charset=utf-8", laptop)
	x.Equal(http.StatusOK, v.code)
}

// TestWithNoFrontDoorBothAre501: as a front door with terminals switched off
// answers them.
func TestWithNoFrontDoorBothAre501(t *testing.T) {
	p := minted(t, func(c *relay.Config) { c.Account = terminal.Account{} }, serving()...)
	for path, body := range map[string]string{"/begin": laptop, "/poll": `{"handle":"never"}`} {
		v := p.post(p.kim, path, body)
		require.Equal(t, http.StatusNotImplemented, v.code, path)
		require.Equal(t, "this deployment does not sign terminals in\n", v.body, path)
	}
}

// counted is a store of an app's own, which counts, and fails with `err`.
type counted struct {
	mu                 sync.Mutex
	kept               map[string]relay.Waiting
	keep, find, forget int
	err                error
}

func (c *counted) Keep(_ context.Context, handle string, w relay.Waiting) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keep++
	if c.err != nil {
		return c.err
	}
	if c.kept == nil {
		c.kept = map[string]relay.Waiting{}
	}
	c.kept[handle] = w

	return nil
}

func (c *counted) Find(_ context.Context, handle string) (relay.Waiting, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.find++
	w, ok := c.kept[handle]

	return w, ok, c.err
}

func (c *counted) Drop(_ context.Context, handle string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.forget++
	delete(c.kept, handle)

	return c.err
}

// TestACodeWaitsWhereTheAppSays: in the [relay.Pending] it handed, until the
// code is over, so a second replica answers what the first began; and one that
// fails is `500`, with what it said in the log.
func TestACodeWaitsWhereTheAppSays(t *testing.T) {
	x := require.New(t)
	kept := &counted{}
	p := minted(t, func(c *relay.Config) { c.Pending = kept }, serving()...)

	b := p.begin(t, p.kim, laptop)
	x.Equal([3]int{1, 0, 0}, [3]int{kept.keep, kept.find, kept.forget})
	w := kept.kept[b.Handle]
	x.Equal(p.kim, w.Holder)
	x.True(w.DeviceCode == p.door.last(), "the front door's code is what is kept")
	x.WithinDuration(time.Now().Add(15*time.Minute), w.Expires, time.Minute)

	p.h = mounts(t, p.config) // another replica
	is(t, p.poll(p.kim, b.Handle), "authorization_pending", "")
	x.Equal([3]int{1, 1, 0}, [3]int{kept.keep, kept.find, kept.forget})
	p.account.Approve(t, b.UserCode, p.kim)
	x.Equal(http.StatusOK, p.poll(p.kim, b.Handle).code)
	x.Equal([3]int{1, 2, 1}, [3]int{kept.keep, kept.find, kept.forget})
	x.Empty(kept.kept)

	kept.err = errors.New("the store is being moved")
	for _, v := range []said{p.post(p.kim, "/begin", laptop), p.poll(p.kim, b.Handle)} {
		x.Equal(http.StatusInternalServerError, v.code)
		x.False(strings.Contains(v.body, "being moved"), "the page was told of the store")
	}
	x.Equal(2, strings.Count(p.said.String(), "the store is being moved"))
}

// TestThisProcesssMemoryDropsWhatHasLapsed: whenever something is kept.
func TestThisProcesssMemoryDropsWhatHasLapsed(t *testing.T) {
	x := require.New(t)
	m, size := relay.Memory()
	ctx := t.Context()
	x.NoError(m.Keep(ctx, "one", relay.Waiting{Expires: time.Now().Add(-time.Second)}))
	x.NoError(m.Keep(ctx, "two", relay.Waiting{Expires: time.Now().Add(time.Hour)}))
	x.Equal(1, size())
	_, ok, err := m.Find(ctx, "one")
	x.NoError(err)
	x.False(ok)
	_, ok, err = m.Find(ctx, "two")
	x.NoError(err)
	x.True(ok)
	x.NoError(m.Drop(ctx, "two"))
	x.NoError(m.Drop(ctx, "two"), "one that is not kept is no error")
	x.Zero(size())
}

// TestAnAppChecksAKeyByIntrospectAcrossTheTenantAndEndsOneByEraseForItself: how
// each of the two has to be held at roster. A key that could not be checked, or
// not ended, is answered to nobody, and the log says a key was made.
func TestAnAppChecksAKeyByIntrospectAcrossTheTenantAndEndsOneByEraseForItself(t *testing.T) {
	mint := func(t *testing.T, p *page, by pdid.Id, then ...func(*testing.T, *page)) said {
		b := p.begin(t, p.kim, laptop)
		p.account.Approve(t, b.UserCode, by)
		for _, f := range then {
			f(t, p)
		}
		v := p.poll(p.kim, b.Handle)
		if v.code == http.StatusBadGateway {
			require.True(t, v.Token == "" && !strings.Contains(v.body, p.door.last()), "the key was answered")
			require.False(t, strings.Contains(p.said.String(), p.door.last()), "the key is in the log")
			is(t, p.poll(p.kim, b.Handle), "expired_token", "")
		}

		return v
	}
	// wider makes lee wider at roster than the app is: after the yes, since
	// `Approve` hands lee a password as an operator who holds nothing there.
	wider := func(t *testing.T, p *page) {
		role, err := p.box.Role().Add(t.Context(), rstr.RoleAddRequest_builder{
			Tenant: rstr.TenantRef_builder{Id: p.tenant.Bytes()}.Build(), Alias: "helpdesk",
			Methods: []string{rstr.HolderService_List_FullMethodName},
		}.Build())
		require.NoError(t, err)
		_, err = p.box.Binding().Add(t.Context(), rstr.BindingAddRequest_builder{
			Role: rstr.RoleRef_builder{Id: role.GetId()}.Build(), Holder: byId(p.lee),
		}.Build())
		require.NoError(t, err)
	}
	t.Run("introspect not held", func(t *testing.T) {
		p := minted(t, nil, rostertest.Allow(rstr.HolderService_Get_FullMethodName), rostertest.Serves("/loft.*/*"))
		require.Equal(t, http.StatusBadGateway, mint(t, p, p.kim).code)
		require.Contains(t, p.said.String(), "a key was made that could not be checked")
		require.Contains(t, p.keysOf(t, p.kim), "laptop")
	})
	t.Run("both held across the tenant", func(t *testing.T) {
		// Held so, an ending is held to roster's reach rule: somebody who holds
		// nothing at roster is reached, and somebody wider there than the app is
		// not.
		p := minted(t, nil, rostertest.Allow(relay.Methods...))
		is(t, mint(t, p, p.lee), "refused", someoneElses)
		require.NotContains(t, p.keysOf(t, p.lee), "laptop")

		require.Equal(t, http.StatusBadGateway, mint(t, p, p.lee, wider).code)
		k, ok := p.keysOf(t, p.lee)["laptop"]
		require.True(t, ok, "the key was ended, and the app does not hold the ending of it")
		id, err := pdid.From(k.GetId())
		require.NoError(t, err)
		require.Contains(t, p.said.String(), "could not be ended")
		require.Contains(t, p.said.String(), "key="+id.String())

		// And one of the person's own needs no ending.
		require.Equal(t, http.StatusOK, mint(t, p, p.kim).code)
	})
	t.Run("introspect across the tenant and erase for itself", func(t *testing.T) {
		p := minted(t, nil, serving()...)
		is(t, mint(t, p, p.lee, wider), "refused", someoneElses)
		require.NotContains(t, p.keysOf(t, p.lee), "laptop")
		require.Equal(t, http.StatusOK, mint(t, p, p.kim).code)
	})
}

// TestAKeyIsCheckedThoughThePageLeft: a page that ends its request while the
// front door hands the key over leaves no key of somebody else's behind.
func TestAKeyIsCheckedThoughThePageLeft(t *testing.T) {
	p := minted(t, nil, serving()...)
	b := p.begin(t, p.kim, laptop)
	p.account.Approve(t, b.UserCode, p.lee)

	ctx, leave := context.WithCancel(context.WithValue(t.Context(), session{}, p.kim))
	leave()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/keys/poll", strings.NewReader(`{"handle":"`+b.Handle+`"}`))
	req.Header.Set("content-type", "application/json")
	p.h.ServeHTTP(httptest.NewRecorder(), req)
	require.NotContains(t, p.keysOf(t, p.lee), "laptop")
}

// TestWhatTheFrontDoorRefusesPassesAsItIs: its status, its words and its
// `Retry-After`; and an end that is none, which would have been passed on as no
// end at all, is refused in its words too.
func TestWhatTheFrontDoorRefusesPassesAsItIs(t *testing.T) {
	x := require.New(t)
	p := minted(t, nil, serving()...)
	for body, words := range map[string]string{
		`{"allow":["` + get + `"],"date_expired":"2001-01-01T00:00:00Z"}`: "date_expired: a key cannot have already expired",
		`{"allow":["` + get + `"],"date_expired":"0001-01-01T00:00:00Z"}`: "date_expired: a key cannot have already expired",
		`{"allow":["` + get + `"],"date_expired":"tomorrow"}`:             "date_expired: when the key stops working, as RFC 3339 writes a time",
	} {
		v := p.post(p.kim, "/begin", body)
		x.Equal(http.StatusBadRequest, v.code, body)
		x.Equal(words+"\n", v.body)
	}

	b := p.begin(t, p.kim, laptop)
	p.door.next = answers(func(w http.ResponseWriter) {
		w.Header().Set("retry-after", "60")
		http.Error(w, "too many", http.StatusServiceUnavailable)
	})
	for _, v := range []said{p.post(p.kim, "/begin", laptop), p.poll(p.kim, b.Handle)} {
		x.Equal(http.StatusServiceUnavailable, v.code)
		x.Equal("60", v.header.Get("retry-after"))
		x.Equal("too many\n", v.body)
	}

	// And the code was not over by it.
	p.door.next = p.account.Http.Transport
	is(t, p.poll(p.kim, b.Handle), "authorization_pending", "")
}

type answers func(w http.ResponseWriter)

func (f answers) RoundTrip(*http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	f(w)

	return w.Result(), nil
}

type unreached struct{ err error }

func (u unreached) RoundTrip(r *http.Request) (*http.Response, error) {
	if u.err != nil {
		return nil, u.err
	}
	<-r.Context().Done()

	return nil, r.Context().Err()
}

// TestAFrontDoorThatCouldNotBeAskedIs502: one that is not there, one that says
// nothing in [relay.Wait] and one that answers what is not its contract, with
// nothing of where it is dialed or of what it answered; and the code is good
// once it is back.
func TestAFrontDoorThatCouldNotBeAskedIs502(t *testing.T) {
	x := require.New(t)
	kept := &counted{}
	p := minted(t, func(c *relay.Config) { c.Pending = kept }, serving()...)
	b := p.begin(t, p.kim, laptop)
	patient := p.h
	relay.ShortenWait(t, 20*time.Millisecond)
	p.h = mounts(t, p.config)

	for name, next := range map[string]http.RoundTripper{
		"not there":    unreached{errors.New("dial tcp 10.0.0.7:8080: connection refused")},
		"says nothing": unreached{},
		"another's answer": answers(func(w http.ResponseWriter) {
			w.Header().Set("content-type", "text/plain")
			_, _ = io.WriteString(w, `{"token":"rt_misplaced"}`)
		}),
	} {
		p.door.next = next
		for i, v := range []said{p.post(p.kim, "/begin", laptop), p.poll(p.kim, b.Handle)} {
			x.Equal(http.StatusBadGateway, v.code, name+" "+strconv.Itoa(i))
			x.Equal("roster's front door cannot be asked just now\n", v.body, name)
		}
	}
	x.Contains(p.said.String(), "10.0.0.7", "the app's log says why")
	x.False(strings.Contains(p.said.String(), "misplaced"), "what it answered is in the log")

	p.door.next = p.account.Http.Transport
	p.h = patient
	is(t, p.poll(p.kim, b.Handle), "authorization_pending", "")
}

// TestNoAnswerHoldsADeviceCodeAndNoLogASecret: through a key answered, one ended
// and one that could not be checked, no answer to the page holds a device code,
// and the app's log holds none, no handle and no key.
func TestNoAnswerHoldsADeviceCodeAndNoLogASecret(t *testing.T) {
	x := require.New(t)
	down := false
	p := minted(t, func(c *relay.Config) {
		conn := c.Conn
		c.Conn = switched{conn, &down}
	}, serving()...)

	var answers, handles []string
	mint := func(by pdid.Id) {
		b := p.begin(t, p.kim, laptop)
		answers = append(answers, b.body, p.poll(p.kim, b.Handle).body)
		p.account.Approve(t, b.UserCode, by)
		answers = append(answers, p.poll(p.kim, b.Handle).body, p.poll(p.kim, b.Handle).body)
		handles = append(handles, b.Handle)
	}
	mint(p.lee)
	mint(p.kim)
	down = true
	mint(p.lee)

	keys := 0
	x.Len(p.door.secrets, 6, "three codes and three keys")
	for _, s := range p.door.secrets {
		x.False(strings.Contains(p.said.String(), s), "a device code or a key is in the log")
		if strings.HasPrefix(s, "rt_") {
			keys++
			continue
		}
		for _, a := range answers {
			x.False(strings.Contains(a, s), "a device code was answered")
		}
	}
	x.Equal(3, keys)
	for _, h := range handles {
		x.False(strings.Contains(p.said.String(), h), "a handle is in the log")
	}
	x.Contains(p.said.String(), "a key was made that could not be checked", "nothing was logged, so this proves nothing")
}

// switched is roster that is not there while `down`.
type switched struct {
	grpc.ClientConnInterface
	down *bool
}

func (s switched) Invoke(ctx context.Context, method string, req, res any, opts ...grpc.CallOption) error {
	if *s.down {
		return status.Error(codes.Unavailable, "connection refused")
	}

	return s.ClientConnInterface.Invoke(ctx, method, req, res, opts...)
}
