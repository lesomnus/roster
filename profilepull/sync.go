package profilepull

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/roster/bearer"
	"github.com/lesomnus/roster/rstr"
)

// Report counts holder/provider pairs. It contains no directory data.
type Report struct {
	Updated, Cleared, Unchanged, Failed int
}

// Sync runs one pass through the operator's local, recorded RPC connection.
// The optional domain narrows which verified addresses Slack may see.
func Sync(ctx context.Context, conn grpc.ClientConnInterface, tenant, domain string, secret func(string) (string, error)) (Report, error) {
	w := newWorker(conn, domain, secret)
	return w.run(ctx, tenant)
}

func newWorker(conn grpc.ClientConnInterface, domain string, secret func(string) (string, error)) *worker {
	return &worker{conn: conn, domain: domain, secret: secret, client: &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type worker struct {
	conn    grpc.ClientConnInterface
	client  *http.Client
	secret  func(string) (string, error)
	domain  string
	tenant  *rstr.Tenant
	limited map[string]bool
	report  Report
}

var (
	errRead    = errors.New("profile sync: could not read the tenant directory")
	errPartial = errors.New("profile sync: some sources could not be refreshed")
)

func (w *worker) open(ctx context.Context, tenant string) error {
	if tenant == "" || w.domain != "" && !bearer.ValidEmailDomain(w.domain) {
		return errors.New("profile sync: tenant and a valid optional email domain are required")
	}
	v, err := rstr.NewTenantServiceClient(w.conn).Get(ctx, rstr.TenantGetRequest_builder{
		Ref:    rstr.TenantByAlias(tenant),
		Select: rstr.TenantSelect_builder{Config: proto.Bool(true), DateClosed: proto.Bool(true), DateDestroyed: proto.Bool(true)}.Build(),
	}.Build())
	if err != nil || len(v.GetId()) == 0 || v.GetDateClosed() != nil || v.GetDateDestroyed() != nil {
		return errRead
	}
	w.tenant = v
	w.limited = make(map[string]bool)
	return nil
}

func selectedProvider() *rstr.ProfileProviderSelect {
	return rstr.ProfileProviderSelect_builder{Tenant: &rstr.TenantSelect{}, Owner: &rstr.HolderSelect{}, Spec: proto.Bool(true)}.Build()
}

func selectedHolder() *rstr.HolderSelect {
	return rstr.HolderSelect_builder{Tenant: &rstr.TenantSelect{}, Labels: proto.Bool(true), DateDisabled: proto.Bool(true),
		DateStarted: proto.Bool(true), DateExpired: proto.Bool(true)}.Build()
}

func (w *worker) run(ctx context.Context, tenant string) (Report, error) {
	if err := w.open(ctx, tenant); err != nil {
		return Report{}, err
	}
	v := w.tenant
	at := v.Ref()
	var shared []*rstr.ProfileProvider
	owned := map[string][]*rstr.ProfileProvider{}
	for after := ""; ; {
		page, err := rstr.NewProfileProviderServiceClient(w.conn).List(ctx, rstr.ProfileProviderListRequest_builder{
			Filters: []*rstr.ProfileProviderFilter{rstr.ProfileProviderFilter_builder{Tenant: at}.Build()},
			Select:  selectedProvider(),
			Size:    100, After: after,
		}.Build())
		if err != nil {
			return w.report, errRead
		}
		for _, p := range page.GetItems() {
			if !bytes.Equal(p.GetTenant().GetId(), v.GetId()) || len(p.GetId()) == 0 {
				return w.report, errRead
			}
			switch p.GetSpec().GetKind() {
			case "slack", "github":
				if p.HasOwner() {
					key := string(p.GetOwner().GetId())
					owned[key] = append(owned[key], p)
				} else {
					shared = append(shared, p)
				}
			}
		}
		if after = page.GetNext(); after == "" {
			break
		}
	}
	if len(shared) == 0 && len(owned) == 0 {
		return w.report, nil
	}
	for after := ""; ; {
		page, err := rstr.NewHolderServiceClient(w.conn).List(ctx, rstr.HolderListRequest_builder{
			Filters: []*rstr.HolderFilter{rstr.HolderFilter_builder{Tenant: at}.Build()},
			Select:  selectedHolder(),
			// One source filter per holder. A list admits at most 32.
			Size: 32, After: after,
		}.Build())
		if err != nil {
			return w.report, errRead
		}
		var filters []*rstr.ProfileSourceFilter
		for _, h := range page.GetItems() {
			if !bytes.Equal(h.GetTenant().GetId(), v.GetId()) || len(h.GetId()) == 0 {
				return w.report, errRead
			}
			if len(shared) > 0 || len(owned[string(h.GetId())]) > 0 {
				filters = append(filters, rstr.ProfileSourceFilter_builder{TenantId: v.GetId(), Holder: h.Ref()}.Build())
			}
		}
		previous, err := w.sources(ctx, filters, false)
		if err != nil {
			return w.report, err
		}
		for _, h := range page.GetItems() {
			for _, p := range append(slices.Clip(shared), owned[string(h.GetId())]...) {
				if ctx.Err() != nil {
					return w.report, ctx.Err()
				}
				if err := w.refresh(ctx, h, p, previous[pair{string(h.GetId()), string(p.GetId())}]); err != nil {
					w.report.Failed++
				}
			}
		}
		if after = page.GetNext(); after == "" {
			break
		}
	}
	if w.report.Failed != 0 {
		return w.report, errPartial
	}
	return w.report, nil
}

// SyncSlackMember handles a directory notification only for an existing
// workspace/member pair. A notification never supplies a profile or establishes
// a new association. The worker still checks the original address and reads
// the current member from Slack.
func SyncSlackMember(ctx context.Context, conn grpc.ClientConnInterface, tenant, domain, workspace, subject string, secret func(string) (string, error)) (Report, error) {
	if workspace == "" || subject == "" {
		return Report{}, errors.New("profile sync: Slack workspace and member are required")
	}
	w := newWorker(conn, domain, secret)
	if err := w.open(ctx, tenant); err != nil {
		return Report{}, err
	}
	filter := rstr.ProfileSourceFilter_builder{TenantId: w.tenant.GetId(), Workspace: &workspace, Subject: &subject}.Build()
	selected, err := w.sources(ctx, []*rstr.ProfileSourceFilter{filter}, true)
	if err != nil {
		return Report{}, err
	}
	for _, s := range selected {
		if s.GetWorkspace() != workspace || s.GetSubject() != subject || s.GetProvider().GetSpec().GetKind() != "slack" {
			continue
		}
		if err := w.refresh(ctx, s.GetHolder(), s.GetProvider(), s); err != nil {
			w.report.Failed++
		}
	}
	if w.report.Failed > 0 {
		return w.report, errPartial
	}
	return w.report, nil
}

type pair struct{ holder, provider string }

// Read the current snapshots in a batch before making any write. A
// targeted event asks for the selection and holder state in the same call.
func (w *worker) sources(ctx context.Context, filters []*rstr.ProfileSourceFilter, event bool) (map[pair]*rstr.ProfileSource, error) {
	if len(filters) == 0 {
		return nil, nil
	}
	fields := rstr.ProfileSourceSelect_builder{
		Holder: &rstr.HolderSelect{}, Provider: &rstr.ProfileProviderSelect{}, TenantId: proto.Bool(true),
		Workspace: proto.Bool(true), Subject: proto.Bool(true), AnchorId: proto.Bool(true), Values: proto.Bool(true), DateUpdated: proto.Bool(true),
	}
	if event {
		fields.Holder, fields.Provider = selectedHolder(), selectedProvider()
	}
	q := rstr.ProfileSourceListRequest_builder{Filters: filters, Select: fields.Build(), Size: 100}
	rows := map[pair]*rstr.ProfileSource{}
	for {
		page, err := rstr.NewProfileSourceServiceClient(w.conn).List(ctx, q.Build())
		if err != nil {
			return nil, errRead
		}
		for _, prev := range page.GetItems() {
			h, p := prev.GetHolder(), prev.GetProvider()
			if !bytes.Equal(prev.GetTenantId(), w.tenant.GetId()) || len(h.GetId()) == 0 || len(p.GetId()) == 0 {
				return nil, errRead
			}
			rows[pair{string(h.GetId()), string(p.GetId())}] = prev
		}
		q.After = page.GetNext()
		if q.After == "" {
			return rows, nil
		}
	}
}

func (w *worker) refresh(ctx context.Context, h *rstr.Holder, p *rstr.ProfileProvider, prev *rstr.ProfileSource) error {
	if !bytes.Equal(h.GetTenant().GetId(), w.tenant.GetId()) || !bytes.Equal(p.GetTenant().GetId(), w.tenant.GetId()) ||
		p.HasOwner() && !bytes.Equal(p.GetOwner().GetId(), h.GetId()) {
		return errRead
	}
	s := rstr.NewProfileSourceServiceClient(w.conn)
	ob, err := w.fetch(ctx, h, p, prev)
	if err != nil {
		return err
	}
	switch {
	case ob == nil && prev == nil:
		w.report.Unchanged++
		return nil
	case ob == nil:
		if _, err = s.Erase(ctx, prev.Ref()); err != nil {
			return err
		}
		w.report.Cleared++
		return nil
	case prev == nil:
		_, err = s.Add(ctx, rstr.ProfileSourceAddRequest_builder{
			Holder: h.Ref(), Provider: p.Ref(), TenantId: w.tenant.GetId(),
			Workspace: ob.workspace, Subject: ob.subject, AnchorId: ob.anchor, Values: ob.values,
		}.Build())
	case proto.Equal(prev.GetValues(), ob.values):
		w.report.Unchanged++
		return nil
	default:
		_, err = s.Patch(ctx, rstr.ProfileSourcePatchRequest_builder{
			Ref: prev.Ref(), DateUpdated: prev.GetDateUpdated(), Values: ob.values,
		}.Build())
	}
	if err == nil {
		w.report.Updated++
	}
	return err
}

func (w *worker) fetch(ctx context.Context, h *rstr.Holder, p *rstr.ProfileProvider, prev *rstr.ProfileSource) (*observation, error) {
	spec := p.GetSpec()
	policy := w.tenant.GetConfig().GetProfile()
	if h.NoPerson() || h.AccessState(time.Now()) != "active" || p.HasOwner() && !slices.Contains(policy.GetPersonalTypes(), spec.GetKind()) {
		return nil, nil
	}
	if prev != nil && len(prev.GetAnchorId()) == 0 {
		return nil, nil
	}
	switch spec.GetKind() {
	case "slack":
		ref := spec.GetSlackSecretRef()
		if p.HasOwner() && ref != "" {
			return nil, errProvider
		}
		if ref == "" {
			ref = policy.GetSlackSecretRef()
		}
		if ref == "" {
			return nil, nil
		}
		mail, err := w.email(ctx, h, prev.GetAnchorId())
		if err != nil || mail == nil {
			return nil, err
		}
		if w.limited[ref] || !strings.HasPrefix(ref, "env:") || w.secret == nil {
			return nil, errProvider
		}
		token, err := w.secret(ref)
		if err != nil {
			return nil, errProvider
		}
		ob, err := slack(ctx, w.client, token, mail, prev, p.HasOwner())
		if errors.Is(err, errLimited) {
			w.limited[ref] = true
		}
		return ob, err
	case "github":
		name := spec.GetConnection()
		if name == "" {
			name = "github"
		}
		if p.HasOwner() && name != "github" {
			return nil, errProvider
		}
		id, err := w.identity(ctx, h, name)
		if err != nil || id == nil {
			return nil, err
		}
		if prev != nil && (!bytes.Equal(id.GetId(), prev.GetAnchorId()) || id.GetSubject() != prev.GetSubject() || prev.GetWorkspace() != "github.com") {
			return nil, nil
		}
		if w.limited["github"] {
			return nil, errLimited
		}
		ob, err := github(ctx, w.client, id)
		if errors.Is(err, errLimited) {
			w.limited["github"] = true
		}
		return ob, err
	}
	return nil, errProvider
}

// Prefer the earliest verified address, as the Login App does. Once
// matched, check that very row even when another address becomes eligible.
func (w *worker) email(ctx context.Context, h *rstr.Holder, anchor []byte) (*rstr.Email, error) {
	var chosen *rstr.Email
	for after := ""; ; {
		page, err := rstr.NewEmailServiceClient(w.conn).List(ctx, rstr.EmailListRequest_builder{
			Filters: []*rstr.EmailFilter{rstr.EmailFilter_builder{Holder: h.Ref()}.Build()},
			Select:  rstr.EmailSelect_builder{Holder: &rstr.HolderSelect{}, TenantId: proto.Bool(true), Address: proto.Bool(true), DateVerified: proto.Bool(true)}.Build(),
			Size:    100, After: after,
		}.Build())
		if err != nil {
			return nil, errRead
		}
		for _, email := range page.GetItems() {
			if !bytes.Equal(email.GetHolder().GetId(), h.GetId()) || !bytes.Equal(email.GetTenantId(), w.tenant.GetId()) {
				return nil, errRead
			}
			if email.GetDateVerified() == nil || len(anchor) != 0 && !bytes.Equal(email.GetId(), anchor) ||
				w.domain != "" && !strings.HasSuffix(email.GetAddress(), "@"+w.domain) {
				continue
			}
			if chosen == nil || email.GetDateVerified().AsTime().Before(chosen.GetDateVerified().AsTime()) {
				chosen = email
			}
		}
		if after = page.GetNext(); after == "" {
			return chosen, nil
		}
	}
}

func (w *worker) identity(ctx context.Context, h *rstr.Holder, name string) (*rstr.Identity, error) {
	c, err := rstr.NewConnectionServiceClient(w.conn).Get(ctx, rstr.ConnectionGetRequest_builder{
		Ref:    rstr.ConnectionByAt(w.tenant.Ref(), name),
		Select: rstr.ConnectionSelect_builder{Tenant: &rstr.TenantSelect{}, Issuer: proto.Bool(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil || !bytes.Equal(c.GetTenant().GetId(), w.tenant.GetId()) {
		return nil, errRead
	}
	if c.GetIssuer() != "https://github.com" {
		return nil, nil
	}
	var chosen *rstr.Identity
	for after := ""; ; {
		page, err := rstr.NewIdentityServiceClient(w.conn).List(ctx, rstr.IdentityListRequest_builder{
			Filters: []*rstr.IdentityFilter{rstr.IdentityFilter_builder{Holder: h.Ref()}.Build()},
			Select:  rstr.IdentitySelect_builder{Holder: &rstr.HolderSelect{}, TenantId: proto.Bool(true), Provider: proto.Bool(true), Subject: proto.Bool(true)}.Build(),
			Size:    100, After: after,
		}.Build())
		if err != nil {
			return nil, errRead
		}
		for _, id := range page.GetItems() {
			if !bytes.Equal(id.GetHolder().GetId(), h.GetId()) || !bytes.Equal(id.GetTenantId(), w.tenant.GetId()) {
				return nil, errRead
			}
			if id.GetProvider() != name {
				continue
			}
			if chosen != nil {
				return nil, nil
			}
			chosen = id
		}
		if after = page.GetNext(); after == "" {
			return chosen, nil
		}
	}
}
