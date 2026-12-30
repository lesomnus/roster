package cmd_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/account"
	"github.com/lesomnus/roster/cmd"
	app "github.com/lesomnus/roster/rstr"
)

const grantIssuer = "https://issuer.example"

// Keep the issuer separate from the Roster fixture. A read and both
// kinds of revocation must reach this server under the holder's UUID.
type grantDirectory struct {
	admin   string
	calls   atomic.Int32
	down    atomic.Bool
	mu      sync.Mutex
	subject string
	clients map[string]string
}

func newGrantDirectory(t *testing.T) *grantDirectory {
	t.Helper()
	d := &grantDirectory{clients: map[string]string{"dayoff-cli": "Dayoff CLI", "reports": "Reports"}}
	h := httptest.NewServer(d)
	t.Cleanup(h.Close)
	d.admin = h.URL
	return d
}

func (d *grantDirectory) configure(c *cmd.Config) {
	c.Grants = cmd.GrantsConfig{Issuer: grantIssuer, Hydra: cmd.HydraConfig{Admin: d.admin}}
}

func (d *grantDirectory) expectHolder(subject string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.subject = subject
}

func (d *grantDirectory) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.calls.Add(1)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.down.Load() {
		http.Error(w, "private issuer diagnostic", http.StatusBadGateway)
		return
	}
	q := r.URL.Query()
	if r.URL.Path != "/admin/oauth2/auth/sessions/consent" || q.Get("subject") == "" || q.Get("subject") != d.subject {
		http.Error(w, "unexpected route or subject", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodGet:
		rows := []any{}
		for id, name := range d.clients {
			rows = append(rows, map[string]any{
				"grant_scope": []string{"openid", "offline"},
				"consent_request": map[string]any{
					"subject": d.subject,
					"client":  map[string]string{"client_id": id, "client_name": name, "client_secret": "unrelated-private-value"},
				},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rows)
	case http.MethodDelete:
		switch {
		case q.Get("all") == "true" && !q.Has("client"):
			clear(d.clients)
		case q.Get("client") != "" && !q.Has("all"):
			delete(d.clients, q.Get("client"))
		default:
			http.Error(w, "ambiguous revocation", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (d *grantDirectory) site(t *testing.T) (*built, *keyedBuilt) {
	t.Helper()
	k := keyedFor(t, d.configure, account.Methods...)
	return &built{Server: k.Server, Contoso: k.Contoso, ContosoUser: k.Who}, k
}

func grantsAs(t *testing.T, k *keyedBuilt, who pdid.Id) context.Context {
	t.Helper()
	return bearing(t.Context(), mintFor(t, t.Context(), k, who, "grants", []string{
		app.HolderService_ConnectedApps_FullMethodName, app.HolderService_RevokeGrant_FullMethodName, app.HolderService_SignsIn_FullMethodName,
	}, time.Time{}))
}

func TestConnectedAppsAreOptional(t *testing.T) {
	x := require.New(t)
	b, ctx := build(t)
	conn := served(t, b.Server)
	h := app.NewHolderServiceClient(conn)
	as := asOverTheWire(ctx, b.ContosoUser)
	me, err := app.NewMeServiceClient(conn).Get(as, &app.MeGetRequest{})
	x.NoError(err)
	x.False(me.GetConnectedAppsEnabled())
	ref := app.HolderById(b.ContosoUser.Bytes())
	got, err := h.ConnectedApps(as, app.HolderConnectedAppsRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	x.False(got.GetEnabled())
	x.Empty(got.GetItems())
	_, err = h.RevokeGrant(as, app.HolderRevokeGrantRequest_builder{Ref: ref, Issuer: grantIssuer, All: true}.Build())
	x.Equal(codes.FailedPrecondition, status.Code(err))
}

func TestConnectedAppsSelfService(t *testing.T) {
	x := require.New(t)
	d := newGrantDirectory(t)
	b, k := d.site(t)
	ctx := t.Context()
	h := app.NewHolderServiceClient(k.Conn)
	as := acting(ctx, k.Token, signedInAt(t, ctx, k, k.Who, account.Methods, time.Now()))
	me, err := app.NewMeServiceClient(k.Conn).Get(as, &app.MeGetRequest{})
	x.NoError(err)
	x.True(me.GetConnectedAppsEnabled())
	x.Zero(d.calls.Load(), "discovering the feature should not fetch grants")
	d.expectHolder(b.ContosoUser.String())
	ref := app.HolderById(b.ContosoUser.Bytes())
	list := func() *app.HolderConnectedAppsResponse {
		t.Helper()
		got, err := h.ConnectedApps(as, app.HolderConnectedAppsRequest_builder{Ref: ref}.Build())
		x.NoError(err)
		x.True(got.GetEnabled())
		x.True(got.GetPartial())
		x.Equal(grantIssuer, got.GetIssuer())
		return got
	}
	got := list()
	x.True(got.GetCanRevoke())
	x.True(got.GetCanRevokeAll())
	x.Len(got.GetItems(), 2)
	x.NotContains(got.String(), "unrelated-private-value")
	_, err = h.RevokeGrant(as, app.HolderRevokeGrantRequest_builder{Ref: ref, Issuer: got.GetIssuer(), ClientId: "dayoff-cli"}.Build())
	x.NoError(err)
	kept := list().GetItems()
	x.Len(kept, 1)
	x.Equal("reports", kept[0].GetClientId())
	x.Equal("Reports", kept[0].GetName())
	x.ElementsMatch([]string{"openid", "offline"}, kept[0].GetScopes())
	_, err = h.RevokeGrant(as, app.HolderRevokeGrantRequest_builder{Ref: ref, Issuer: got.GetIssuer(), All: true}.Build())
	x.NoError(err)
	x.Empty(list().GetItems())
}

func TestConnectedAppsReadNamesTheHolder(t *testing.T) {
	x := require.New(t)
	d := newGrantDirectory(t)
	b, k := d.site(t)
	ctx := t.Context()
	alice := b.holder(t, ctx, b.Contoso, "alice")
	d.expectHolder(alice.String())
	b.mayAnything(b.ContosoUser, b.Contoso)
	h := app.NewHolderServiceClient(k.Conn)
	as := grantsAs(t, k, b.ContosoUser)
	ref := app.HolderBySlug("alice", app.TenantById(b.Contoso.Bytes()))
	got, err := h.ConnectedApps(as, app.HolderConnectedAppsRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	x.Len(got.GetItems(), 2)
	rows := filed(t, ctx, b.Server, app.HolderService_ConnectedApps_FullMethodName)
	x.Len(rows, 1)
	x.Equal(b.Contoso.Uuid(), rows[0].TenantId)
	x.Equal(b.ContosoUser.Uuid(), rows[0].ActorId)
	x.Equal([][]byte{alice.Bytes()}, rows[0].Subjects)
	_, err = h.RevokeGrant(as, app.HolderRevokeGrantRequest_builder{Ref: ref, Issuer: grantIssuer, ClientId: "reports"}.Build())
	x.NoError(err)
	rows = filed(t, ctx, b.Server, app.HolderService_RevokeGrant_FullMethodName)
	x.Len(rows, 1)
	x.Equal(b.Contoso.Uuid(), rows[0].TenantId)
	x.Equal(b.ContosoUser.Uuid(), rows[0].ActorId)
	x.Equal([][]byte{alice.Bytes()}, rows[0].Subjects)
}

func TestConnectedAppsAtTheAdminPort(t *testing.T) {
	x := require.New(t)
	d := newGrantDirectory(t)
	s, c, out := adminDeployment(t, d.configure)
	conn, as := adminPort(t, s, c, out)
	who := adminCustomer(t, conn, as, "studio")
	d.expectHolder(mustId(t, who).String())
	h := app.NewHolderServiceClient(conn)
	ref := app.HolderById(who)
	got, err := h.ConnectedApps(as, app.HolderConnectedAppsRequest_builder{Ref: ref}.Build())
	x.NoError(err)
	x.Len(got.GetItems(), 2)
	rows := filed(t, t.Context(), s, app.HolderService_ConnectedApps_FullMethodName)
	x.Len(rows, 1)
	x.Equal(s.Ent.Holder.GetX(t.Context(), mustId(t, who).Uuid()).TenantId, rows[0].TenantId)
	x.Equal(s.Control.Ent.Holder.Query().OnlyIdX(t.Context()), rows[0].ActorId)
	x.Equal([][]byte{who}, rows[0].Subjects)
	_, err = h.RevokeGrant(as, app.HolderRevokeGrantRequest_builder{Ref: ref, Issuer: grantIssuer, All: true}.Build())
	x.NoError(err)
}

func TestConnectedAppsRefuseBeforeCallingTheIssuer(t *testing.T) {
	x := require.New(t)
	d := newGrantDirectory(t)
	b, k := d.site(t)
	ctx := t.Context()
	h := app.NewHolderServiceClient(k.Conn)
	as := grantsAs(t, k, b.ContosoUser)
	mine := app.HolderById(b.ContosoUser.Bytes())
	alice := app.HolderById(b.holder(t, ctx, b.Contoso, "alice").Bytes())
	foreign := app.HolderById(b.holder(t, ctx, b.tenant(t, ctx, "fabrikam"), "alice").Bytes())

	for _, v := range []struct {
		req  app.HolderRevokeGrantRequest_builder
		code codes.Code
	}{
		{app.HolderRevokeGrantRequest_builder{Ref: mine, Issuer: grantIssuer}, codes.InvalidArgument},
		{app.HolderRevokeGrantRequest_builder{Ref: mine, Issuer: grantIssuer, ClientId: "reports", All: true}, codes.InvalidArgument},
		{app.HolderRevokeGrantRequest_builder{Ref: mine, Issuer: "https://old.example", All: true}, codes.FailedPrecondition},
		{app.HolderRevokeGrantRequest_builder{Ref: mine, ClientId: "reports"}, codes.InvalidArgument},
	} {
		_, err := h.RevokeGrant(as, v.req.Build())
		x.Equal(v.code, status.Code(err))
	}
	_, err := h.ConnectedApps(as, app.HolderConnectedAppsRequest_builder{Ref: alice}.Build())
	x.Equal(codes.NotFound, status.Code(err))
	_, err = h.RevokeGrant(as, app.HolderRevokeGrantRequest_builder{Ref: alice, Issuer: grantIssuer, All: true}.Build())
	x.Equal(codes.NotFound, status.Code(err))

	b.mayAnything(b.ContosoUser, b.Contoso)
	_, err = h.ConnectedApps(as, app.HolderConnectedAppsRequest_builder{Ref: foreign}.Build())
	x.Equal(codes.NotFound, status.Code(err))
	_, err = h.RevokeGrant(as, app.HolderRevokeGrantRequest_builder{Ref: foreign, Issuer: grantIssuer, ClientId: "reports"}.Build())
	x.Equal(codes.NotFound, status.Code(err))

	// Seeing another holder's apps doesn't entitle a reader to revoke
	// a more privileged holder's grant.
	help := b.grantee(t, ctx, "support",
		app.HolderService_SignsIn_FullMethodName,
		app.HolderService_ConnectedApps_FullMethodName,
		app.HolderService_RevokeGrant_FullMethodName,
	)
	_, err = h.RevokeGrant(grantsAs(t, k, help), app.HolderRevokeGrantRequest_builder{Ref: mine, Issuer: grantIssuer, All: true}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err))
	x.Zero(d.calls.Load())
}

func TestConnectedAppsRespectDisabledSelfService(t *testing.T) {
	x := require.New(t)
	d := newGrantDirectory(t)
	b, k := d.site(t)
	ctx := t.Context()
	b.withoutSelfService(t, ctx)
	h := app.NewHolderServiceClient(k.Conn)
	as := grantsAs(t, k, b.ContosoUser)
	ref := app.HolderById(b.ContosoUser.Bytes())
	_, err := h.ConnectedApps(as, app.HolderConnectedAppsRequest_builder{Ref: ref}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err))
	_, err = h.RevokeGrant(as, app.HolderRevokeGrantRequest_builder{Ref: ref, Issuer: grantIssuer, All: true}.Build())
	x.Equal(codes.PermissionDenied, status.Code(err))
	x.Zero(d.calls.Load())
}

func TestConnectedAppsReportAnUnavailableIssuer(t *testing.T) {
	x := require.New(t)
	d := newGrantDirectory(t)
	d.down.Store(true)
	b, k := d.site(t)
	h := app.NewHolderServiceClient(k.Conn)
	as := grantsAs(t, k, b.ContosoUser)
	ref := app.HolderById(b.ContosoUser.Bytes())
	_, err := h.ConnectedApps(as, app.HolderConnectedAppsRequest_builder{Ref: ref}.Build())
	x.Equal(codes.Unavailable, status.Code(err))
	x.NotContains(err.Error(), "private issuer diagnostic")
	_, err = h.RevokeGrant(as, app.HolderRevokeGrantRequest_builder{Ref: ref, Issuer: grantIssuer, All: true}.Build())
	x.Equal(codes.Unavailable, status.Code(err))
	x.NotContains(err.Error(), "private issuer diagnostic")
}
