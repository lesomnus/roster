package login

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/login/admission"
	"github.com/lesomnus/roster/rstr"
)

type admissionStream struct {
	over
	ctx    context.Context
	events chan *rstr.SyncEvent
}

func (s *admissionStream) Watch(ctx context.Context, _ *rstr.SyncWatchRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[rstr.SyncEvent], error) {
	s.ctx = ctx
	return s, nil
}

func (s *admissionStream) Recv() (*rstr.SyncEvent, error) {
	select {
	case <-s.ctx.Done():
		return nil, s.ctx.Err()
	case v := <-s.events:
		return v, nil
	}
}

type admissionGrants struct {
	rstr.Client
	rstr.HolderServiceClient
	methods [][]string // successive reads, repeating the last answer
	err     error
	asked   int
	at      string
	who     []byte
}

func (g *admissionGrants) Holder() rstr.HolderServiceClient { return g }

func (g *admissionGrants) Reaches(ctx context.Context, in *rstr.HolderReachesRequest, _ ...grpc.CallOption) (*rstr.HolderReachesResponse, error) {
	g.asked++
	g.at, _ = atOf(ctx)
	g.who = in.GetRef().GetId()
	if g.err != nil {
		return nil, g.err
	}
	// A site-only grant cannot keep a tenant-wide admission alive.
	held := g.methods[min(g.asked, len(g.methods))-1]
	return rstr.HolderReachesResponse_builder{Methods: []string{"/*.*/*"}, Everywhere: held}.Build(), nil
}

type admissionDeletes struct {
	requests []*http.Request
	err      error
	slow     string
}

func (d *admissionDeletes) RoundTrip(r *http.Request) (*http.Response, error) {
	d.requests = append(d.requests, r)
	if d.slow != "" && r.URL.Query().Get("client") == d.slow {
		<-r.Context().Done()
		return nil, r.Context().Err()
	}
	if d.err != nil {
		return nil, d.err
	}
	return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
}

// An exact client ID can itself contain characters with meaning in a query.
const payrollClient = "payroll+&all=true"

func admissionWatcher(t *testing.T) (*App, admissionCheck, *admissionGrants, *admissionDeletes) {
	t.Helper()
	check := admissionCheck{tenant: pdid.New(1), holder: pdid.New(2)}
	policies := []admission.Policy{{
		Tenant:  check.tenant.String(),
		Holders: []string{check.holder.String()},
		Clients: []admission.Client{
			{ID: "wiki", Permission: "/login.Wiki/SignIn"},
			{ID: payrollClient, Permission: "/login.Payroll/SignIn"},
		},
	}}
	rules, err := admission.Compile(policies)
	require.NoError(t, err)
	grants, deletes := &admissionGrants{methods: [][]string{nil}}, &admissionDeletes{}
	a := &App{
		admission: rules,
		rechecks:  make(chan admissionCheck, admissionBacklog),
		roster:    grants,
		admin:     hydraAt("https://hydra.example.test", nil),
		outs:      newSignOuts(time.Now()),
	}
	a.admin.client.Transport = deletes
	return a, check, grants, deletes
}

func TestAdmissionChangeRevokesOnlyTheLostClientGrant(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		a, check, grants, deletes := admissionWatcher(t)
		events := make(chan *rstr.SyncEvent)
		a.sync = &admissionStream{events: events}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		grants.methods = [][]string{{"/*.*/*"}, {"/login.Wiki/*"}, {"/login.Payroll/*"}}
		go func() { done <- a.Watch(ctx) }()
		changed := func(tenant, holder pdid.Id) {
			events <- rstr.SyncEvent_builder{
				Tenant: tenant.Bytes(), Holder: holder.Bytes(), Reason: rstr.SyncReason_SYNC_REASON_REACH,
				DateInvalidated: timestamppb.Now(), // never a new sign-out on this event
			}.Build()
		}
		changed(pdid.New(1), check.holder)
		changed(check.tenant, pdid.New(2))
		changed(check.tenant, check.holder)
		synctest.Wait()
		x.Equal(1, grants.asked)
		x.Equal(rstr.AtTenant(check.tenant.String()), grants.at)
		x.Equal(check.holder.Bytes(), grants.who)
		x.Empty(deletes.requests)

		changed(check.tenant, check.holder)
		synctest.Wait()
		x.Len(deletes.requests, 1)
		r := deletes.requests[0]
		x.Equal(http.MethodDelete, r.Method)
		x.Equal("/admin/oauth2/auth/sessions/consent", r.URL.Path)
		x.Equal(url.Values{"subject": {check.holder.String()}, "client": {payrollClient}}, r.URL.Query())

		// A single batch changes the window and removes the wiki grant.
		// Only WINDOW arrives. Both the revocation and deadline matter.
		end := time.Now().Add(time.Hour).UTC()
		events <- rstr.SyncEvent_builder{
			Tenant: check.tenant.Bytes(), Holder: check.holder.Bytes(), Reason: rstr.SyncReason_SYNC_REASON_WINDOW,
			DateUpdated: timestamppb.Now(), DateExpired: timestamppb.New(end),
		}.Build()
		synctest.Wait()
		cancel()
		x.NoError(<-done)
		x.Equal(end, a.outs.firstEnd)
		x.Len(deletes.requests, 2)
		x.Equal(url.Values{"subject": {check.holder.String()}, "client": {"wiki"}}, deletes.requests[1].URL.Query())
	})
}

func TestAdmissionRetryChecksForRestoredGrants(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		a, check, grants, deletes := admissionWatcher(t)
		grants.methods = [][]string{{"/login.Wiki/SignIn"}, {"/*.*/*"}}
		deletes.err = errors.New("temporarily unavailable")
		a.recheckAdmission(t.Context(), check)
		x.Equal(2, grants.asked)
		x.Len(deletes.requests, 1, "a restored grant was revoked on retry")
	})
}

func TestAdmissionRetriesUntriedClientsBeforeASlowOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		a, check, grants, deletes := admissionWatcher(t)
		deletes.slow = payrollClient
		a.recheckAdmission(t.Context(), check)
		x.Equal(admissionAttempts, grants.asked)
		var clients []string
		for _, r := range deletes.requests {
			clients = append(clients, r.URL.Query().Get("client"))
		}
		x.Equal([]string{payrollClient, "wiki", payrollClient, payrollClient}, clients)
	})
}

func TestAdmissionBacklogDoesNotDelayFullSignOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		a, check, grants, deletes := admissionWatcher(t)
		grants.err = errors.New("unavailable")
		events := make(chan *rstr.SyncEvent)
		a.sync = &admissionStream{events: events}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- a.Watch(ctx) }()

		changed := rstr.SyncEvent_builder{
			Tenant: check.tenant.Bytes(), Holder: check.holder.Bytes(), Reason: rstr.SyncReason_SYNC_REASON_REACH,
		}.Build()
		events <- changed
		synctest.Wait() // worker waiting to retry
		for range admissionBacklog + 1 {
			events <- changed
		}
		events <- rstr.SyncEvent_builder{Holder: check.holder.Bytes(), DateInvalidated: timestamppb.Now()}.Build()
		synctest.Wait()
		x.Equal(1, grants.asked, "the stream waited for an admission retry")
		x.Len(a.rechecks, admissionBacklog)
		x.Len(deletes.requests, 2)
		x.Equal("true", deletes.requests[0].URL.Query().Get("all"))
		x.Equal("/admin/oauth2/auth/sessions/login", deletes.requests[1].URL.Path)
		cancel()
		x.NoError(<-done)
	})
}

func TestAdmissionRecheckFailuresAreBoundedAndKeepUpstreamErrorsPrivate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		x := require.New(t)
		a, check, grants, deletes := admissionWatcher(t)
		var lines strings.Builder
		was, out, flags := slog.Default(), log.Writer(), log.Flags()
		t.Cleanup(func() {
			slog.SetDefault(was)
			log.SetOutput(out)
			log.SetFlags(flags)
		})
		slog.SetDefault(slog.New(slog.NewTextHandler(&lines, nil)))
		secret := errors.New("Bearer secret-key")
		grants.err = secret
		a.recheckAdmission(t.Context(), check)
		x.Equal(admissionAttempts, grants.asked)
		x.Empty(deletes.requests, "a failed lookup is no evidence of grant removal")
		x.Contains(lines.String(), "stage=lookup")

		grants.err = nil
		grants.methods = [][]string{{"/login.Wiki/*"}}
		deletes.err = secret
		a.recheckAdmission(t.Context(), check)
		x.Len(deletes.requests, admissionAttempts)
		x.Contains(lines.String(), "stage=revoke")
		x.NotContains(lines.String(), "secret-key")
	})
}
