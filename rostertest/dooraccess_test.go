package rostertest_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/door"
	"github.com/lesomnus/roster/rostertest"
	"github.com/lesomnus/roster/rstr"
)

// One proxy session names Kim at every host. Roster decides which service
// Kim may enter. No clock advance, cache flush or new sign-in between calls.
func TestTheDoorChecksTheCurrentGrantAtEachService(t *testing.T) {
	x := require.New(t)
	ctx := t.Context()
	e := rostertest.NewExternal(t, rostertest.App("door"), rostertest.Allow(bearer.Methods...), rostertest.Serves("/door.*/*"))
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "session=kim" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("X-Auth-Request-User", e.Kim.String())
		w.WriteHeader(http.StatusOK)
	}))
	defer proxy.Close()

	const (
		enter   = "/door.Wiki/Enter"
		payroll = "payroll.example.com"
		reports = "reports.example.com"
		files   = "files.example.com"
	)
	target := e.Person(t, e.Acme, "reports")
	other := e.Person(t, e.Acme, "files")
	d, err := door.New(door.Config{
		Keys:    callers(t, bearer.Config{At: e.Connect(t), Key: e.Key, Tenant: "acme"}),
		App:     "door",
		Account: "https://account.example.com",
		Browser: door.Browser{Auth: proxy.URL},
		Services: []door.Service{
			{ID: "wiki", Hosts: []string{wiki}, Permission: enter},
			{ID: "payroll", Hosts: []string{payroll}, Permission: "/door.Payroll/Enter"},
			{ID: "reports", Hosts: []string{reports}, App: target.String(), Permission: enter},
			{ID: "files", Hosts: []string{files}, App: other.String(), Permission: enter},
		},
	})
	x.NoError(err)

	u := e.Server.Ungated
	tenant := rstr.TenantRef_builder{Id: e.Acme.Bytes()}.Build()
	kim := rstr.HolderRef_builder{Id: e.Kim.Bytes()}.Build()
	app := rstr.HolderRef_builder{Id: e.App.Bytes()}.Build()
	key, err := u.ApiKey().Issue(ctx, rstr.ApiKeyIssueRequest_builder{
		Holder: kim, App: app, Alias: "script",
		Scope: "*.example.com", DateExpired: timestamppb.New(time.Now().Add(time.Hour)),
	}.Build())
	x.NoError(err)
	x.NotEmpty(key.GetToken())

	check := func(host, token string, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("X-Forwarded-Host", host)
		r.Header.Set("X-Forwarded-Method", "GET")
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Forwarded-Uri", "/page")
		if token == "" {
			r.Header.Set("Cookie", "session=kim")
		} else {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		x.Equal(want, w.Code, "%s: %s", host, w.Body)
		x.Empty(w.Header().Get("Authorization"))
		if want == 200 {
			x.Equal(e.Kim.String(), w.Header().Get("X-Auth-Request-User"))
		} else {
			x.Empty(w.Header().Get("X-Auth-Request-User"))
		}
	}

	g, err := u.Group().Add(ctx, rstr.GroupAddRequest_builder{Tenant: tenant, Alias: "wiki-users", App: app}.Build())
	x.NoError(err)
	group := rstr.GroupRef_builder{Id: g.GetId()}.Build()
	member, err := u.GroupMembership().Add(ctx, rstr.GroupMembershipAddRequest_builder{Group: group, Holder: kim}.Build())
	x.NoError(err)
	check(wiki, "", 403) // Membership alone grants nothing.
	_, err = u.Binding().Add(ctx, rstr.BindingAddRequest_builder{Group: group, Role: e.Role(t, "reader", enter)}.Build())
	x.NoError(err)
	check(wiki, "", 200)
	check(payroll, "", 403)
	check(wiki, key.GetToken(), 200)
	check(payroll, key.GetToken(), 403)
	_, err = u.GroupMembership().Erase(ctx, rstr.GroupMembershipRef_builder{Id: member.GetId()}.Build())
	x.NoError(err)
	check(wiki, "", 403)
	check(wiki, key.GetToken(), 403) // The key itself is still valid.

	// This app spells its permission just like the wiki. Door needs a
	// grant to ask about this app, and Kim needs the app's own binding.
	at := rstr.HolderRef_builder{Id: target.Bytes()}.Build()
	reader, err := u.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: tenant, Alias: "read-reports", App: at, Methods: []string{enter},
	}.Build())
	x.NoError(err)
	_, err = u.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: reader.GetId()}.Build(), Holder: kim,
	}.Build())
	x.NoError(err)
	check(reports, "", 503)
	lookup, err := u.Role().Add(ctx, rstr.RoleAddRequest_builder{
		Tenant: tenant, Alias: "read-grants", Methods: []string{rstr.BindingService_List_FullMethodName},
	}.Build())
	x.NoError(err)
	_, err = u.Binding().Add(ctx, rstr.BindingAddRequest_builder{
		Role: rstr.RoleRef_builder{Id: lookup.GetId()}.Build(), Holder: app, App: at,
	}.Build())
	x.NoError(err)
	check(reports, "", 200)
	check(files, "", 503) // The lookup grant is for reports alone.
	check(wiki, "", 403)
	e.Suspend(t, e.Kim)
	check(reports, "", 403)
}
