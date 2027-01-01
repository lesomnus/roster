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

// Job is one tenant's refresh as the operator asked for it, and what one pass
// leaves the next: where a limit stopped each integration, and whom it was left
// with no snapshot for. That is in the process's memory and nowhere else, so a
// command that runs one pass and exits begins at the first holder every time. A
// Job is for one goroutine.
type Job struct {
	Tenant string
	// Domain narrows which verified addresses Slack may see. It is optional.
	Domain string
	// Secret resolves the reference a shared Slack definition names.
	Secret func(string) (string, error)
	// GithubToken is the deployment's own, and optional. It is sent to
	// api.github.com alone, and no provider definition can name one.
	GithubToken string

	resume resume
	absent map[pair]bool
}

// resume is, for each walk and each integration, the first holder the last pass
// left unasked about for a limit. An integration that met none has no entry. An
// integration is named as in worker.limited.
type resume [walks]map[string][]byte

// A pass is two walks over the tenant's holders. Whoever has no snapshot and was
// not asked about yet goes first, so that the requests a provider allows are not
// spent on people who were asked about while somebody was not.
//
// worker.absent is what tells the two apart: the pairs this job handled and was
// left with no snapshot for, whether the provider had none, the last one was
// cleared or the asking failed. A pair left unasked for a limit is not one of
// them. What is given up is that somebody new whose first asking failed is not
// first again, and waits for their turn in walkRound. An entry of somebody who
// is gone stays until the process ends, and is two identifiers.
const (
	walkNew   = iota // the pairs with no snapshot that are not in absent
	walkRound        // the pairs with a snapshot, and those in absent
	walks
)

// Sync runs one pass through the operator's local, recorded RPC connection.
// A pass that reached its end and left somebody unasked for a provider's limit
// answers [ErrLimited], and the next pass of this Job goes on from there.
func (j *Job) Sync(ctx context.Context, conn grpc.ClientConnInterface) (Report, error) {
	w := j.worker(conn)
	w.resume, w.absent = j.resume, j.absent
	report, err := w.run(ctx, j.Tenant)
	j.resume, j.absent = w.resume, w.absent
	return report, err
}

func (j *Job) worker(conn grpc.ClientConnInterface) *worker {
	return &worker{
		conn: conn, domain: j.Domain, secret: j.Secret, githubToken: j.GithubToken, now: time.Now, wait: wait,
		client: &http.Client{
			Timeout:       10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

type worker struct {
	conn          grpc.ClientConnInterface
	client        *http.Client
	now           func() time.Time
	wait          func(context.Context, time.Duration) error
	secret        func(string) (string, error)
	githubToken   string
	domain        string
	tenant        *rstr.Tenant
	limited       map[string]bool
	shared        map[string]*rstr.ProfileProvider
	slackReadings map[pair]slackReading
	handled       map[pair]bool // the pairs this pass has counted
	absent        map[pair]bool
	resume        resume
	report        Report
}

// ErrLimited is a pass that a provider's limit kept from asking about
// everybody. Whoever was not asked about is counted failed.
var ErrLimited = errors.New("profile sync: a provider's limit was reached before everybody was asked about")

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
	w.slackReadings = make(map[pair]slackReading)
	w.handled = make(map[pair]bool)
	if w.absent == nil {
		w.absent = make(map[pair]bool)
	}
	return nil
}

func selectedProvider() *rstr.ProfileProviderSelect {
	return rstr.ProfileProviderSelect_builder{
		Tenant: &rstr.TenantSelect{}, Owner: &rstr.HolderSelect{}, Spec: proto.Bool(true), DateErased: proto.Bool(true),
	}.Build()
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
	w.shared = make(map[string]*rstr.ProfileProvider)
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
			if p.GetDateErased() != nil {
				continue
			}
			switch p.GetSpec().GetKind() {
			case "slack", "github":
				if p.HasOwner() {
					key := string(p.GetOwner().GetId())
					owned[key] = append(owned[key], p)
				} else {
					w.shared[string(p.GetId())] = p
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
	var stopped resume
	for walk := range stopped {
		at, err := w.walk(ctx, walk, shared, owned)
		if err != nil {
			return w.report, err
		}
		stopped[walk] = at
	}
	// Only a pass that reached its end moves where the next one begins.
	w.resume = stopped
	switch {
	case len(stopped[walkNew]) != 0 || len(stopped[walkRound]) != 0:
		return w.report, ErrLimited
	case w.report.Failed != 0:
		return w.report, errPartial
	}
	return w.report, nil
}

// integration names whose limit a pair is held to, as worker.limited does. It
// is empty where the definition resolves to none, and is then never limited.
func (w *worker) integration(ctx context.Context, h *rstr.Holder, p *rstr.ProfileProvider) string {
	if p.GetSpec().GetKind() == "github" {
		return "github"
	}
	// A pass holds the tenant's shared definitions, so this reads nothing.
	shared, err := w.slackProvider(ctx, h, p)
	if err != nil {
		return ""
	}
	return shared.GetSpec().GetSlackSecretRef()
}

// walk handles the pairs of one walk, each integration beginning at the holder
// the last pass left it at and going round. It answers, for each integration
// that met a limit, the first holder left unasked about.
func (w *worker) walk(ctx context.Context, walk int, shared []*rstr.ProfileProvider, owned map[string][]*rstr.ProfileProvider) (map[string][]byte, error) {
	from, stopped := w.resume[walk], map[string][]byte{}
	// One listing from the start. The first handles a pair once the holder its
	// integration begins at was met. The second handles what is left, which is
	// everybody of an integration whose holder is no longer listed.
	list := func(second bool) error {
		met := map[string]bool{}
		for after := ""; ; {
			page, err := rstr.NewHolderServiceClient(w.conn).List(ctx, rstr.HolderListRequest_builder{
				Filters: []*rstr.HolderFilter{rstr.HolderFilter_builder{Tenant: w.tenant.Ref()}.Build()},
				Select:  selectedHolder(),
				// One source filter per holder. A list admits at most 32.
				Size: 32, After: after,
			}.Build())
			if err != nil {
				return errRead
			}
			type turn struct {
				holder    *rstr.Holder
				providers []*rstr.ProfileProvider
			}
			var (
				turns   []turn
				filters []*rstr.ProfileSourceFilter
			)
			for _, h := range page.GetItems() {
				if !bytes.Equal(h.GetTenant().GetId(), w.tenant.GetId()) || len(h.GetId()) == 0 {
					return errRead
				}
				for name, begin := range from {
					if bytes.Equal(h.GetId(), begin) {
						met[name] = true
					}
				}
				if second && len(met) == len(from) {
					// The first listing handled everybody from here on.
					continue
				}
				var due []*rstr.ProfileProvider
				for _, p := range append(slices.Clip(shared), owned[string(h.GetId())]...) {
					if w.handled[pair{string(h.GetId()), string(p.GetId())}] {
						continue
					}
					if name := w.integration(ctx, h, p); second || from[name] == nil || met[name] {
						due = append(due, p)
					}
				}
				if len(due) > 0 {
					turns = append(turns, turn{h, due})
					filters = append(filters, rstr.ProfileSourceFilter_builder{TenantId: w.tenant.GetId(), Holder: h.Ref()}.Build())
				}
			}
			previous, err := w.sources(ctx, filters, false)
			if err != nil {
				return err
			}
			for _, t := range turns {
				clear(w.slackReadings)
				for _, p := range t.providers {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					k := pair{string(t.holder.GetId()), string(p.GetId())}
					prev := previous[k]
					if (prev != nil || w.absent[k]) != (walk == walkRound) {
						continue
					}
					w.handled[k] = true
					has, err := w.refresh(ctx, t.holder, p, prev)
					if err != nil {
						w.report.Failed++
					}
					switch {
					case errors.Is(err, errLimited):
						if name := w.integration(ctx, t.holder, p); stopped[name] == nil {
							stopped[name] = t.holder.GetId()
						}
					case has:
						delete(w.absent, k)
					default:
						w.absent[k] = true
					}
				}
			}
			if after = page.GetNext(); after == "" || second && len(met) == len(from) {
				return nil
			}
		}
	}
	if err := list(false); err != nil {
		return nil, err
	}
	if len(from) > 0 {
		if err := list(true); err != nil {
			return nil, err
		}
	}
	return stopped, nil
}

// SyncSlackMember handles a directory notification only for an existing
// workspace/member pair. A notification never supplies a profile or establishes
// a new association. The worker still checks the original address and reads
// the current member from Slack. What one pass leaves the next is not touched.
func (j *Job) SyncSlackMember(ctx context.Context, conn grpc.ClientConnInterface, workspace, subject string) (Report, error) {
	return j.worker(conn).member(ctx, j.Tenant, workspace, subject)
}

func (w *worker) member(ctx context.Context, tenant, workspace, subject string) (Report, error) {
	if !teamID.MatchString(workspace) || !memberID.MatchString(subject) {
		return Report{}, errors.New("profile sync: Slack workspace and member are required")
	}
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
		if _, err := w.refresh(ctx, s.GetHolder(), s.GetProvider(), s); err != nil {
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

// refresh answers whether the pair has a snapshot afterwards, as far as this
// worker knows, also where it failed.
func (w *worker) refresh(ctx context.Context, h *rstr.Holder, p *rstr.ProfileProvider, prev *rstr.ProfileSource) (bool, error) {
	has := prev != nil
	if !bytes.Equal(h.GetTenant().GetId(), w.tenant.GetId()) || !bytes.Equal(p.GetTenant().GetId(), w.tenant.GetId()) ||
		p.HasOwner() && !bytes.Equal(p.GetOwner().GetId(), h.GetId()) {
		return has, errRead
	}
	s := rstr.NewProfileSourceServiceClient(w.conn)
	ob, err := w.fetch(ctx, h, p, prev)
	if err != nil {
		return has, err
	}
	switch {
	case ob == nil && prev == nil:
		w.report.Unchanged++
		return false, nil
	case ob == nil:
		if _, err = s.Erase(ctx, prev.Ref()); err != nil {
			return has, err
		}
		w.report.Cleared++
		return false, nil
	case prev == nil:
		_, err = s.Add(ctx, rstr.ProfileSourceAddRequest_builder{
			Holder: h.Ref(), Provider: p.Ref(), TenantId: w.tenant.GetId(),
			Workspace: ob.workspace, Subject: ob.subject, AnchorId: ob.anchor, Values: ob.values,
		}.Build())
	case proto.Equal(prev.GetValues(), ob.values):
		w.report.Unchanged++
		return has, nil
	default:
		_, err = s.Patch(ctx, rstr.ProfileSourcePatchRequest_builder{
			Ref: prev.Ref(), DateUpdated: prev.GetDateUpdated(), Values: ob.values,
		}.Build())
	}
	if err != nil {
		return has, err
	}
	w.report.Updated++
	return true, nil
}

func (w *worker) fetch(ctx context.Context, h *rstr.Holder, p *rstr.ProfileProvider, prev *rstr.ProfileSource) (*observation, error) {
	spec := p.GetSpec()
	policy := w.tenant.GetConfig().GetProfile()
	if p.GetDateErased() != nil || h.NoPerson() || h.AccessState(time.Now()) != "active" || p.HasOwner() && !slices.Contains(policy.GetPersonalTypes(), spec.GetKind()) {
		return nil, nil
	}
	if prev != nil && len(prev.GetAnchorId()) == 0 {
		return nil, nil
	}
	switch spec.GetKind() {
	case "slack":
		return w.slackProfile(ctx, h, p, prev)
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
		ob, err := w.github(ctx, id)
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
