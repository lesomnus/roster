package core

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/profiles"
)

// The refresh worker owns observations. A tenant administrator controls
// which sources to use, never what those sources reported about a person.
type coreProfileSource struct {
	Core
	app.ProfileSourceServiceServer
}

func (s Core) ProfileSource() app.ProfileSourceServiceServer {
	return coreProfileSource{s, s.Next().ProfileSource()}
}

var sourceDenied = status.Error(codes.PermissionDenied, "only the deployment's profile worker may access source rows")

func (s coreProfileSource) Get(ctx context.Context, req *app.ProfileSourceGetRequest) (*app.ProfileSource, error) {
	if !inProcess(ctx) {
		return nil, sourceDenied
	}
	return s.ProfileSourceServiceServer.Get(ctx, req)
}

func (s coreProfileSource) List(ctx context.Context, req *app.ProfileSourceListRequest) (*app.ProfileSourceListResponse, error) {
	if !inProcess(ctx) {
		return nil, sourceDenied
	}
	return s.ProfileSourceServiceServer.List(ctx, req)
}

func (s coreProfileSource) Erase(ctx context.Context, req *app.ProfileSourceRef) (*app.ProfileSourceEraseResponse, error) {
	if !inProcess(ctx) {
		return nil, sourceDenied
	}
	return s.ProfileSourceServiceServer.Erase(ctx, req)
}

func (s coreProfileSource) Add(ctx context.Context, req *app.ProfileSourceAddRequest) (*app.ProfileSource, error) {
	if !inProcess(ctx) {
		return nil, sourceDenied
	}
	h, err := profileHolder(ctx, s.Next(), req.GetHolder())
	if err != nil {
		return nil, err
	}
	if len(req.GetTenantId()) != 0 && !bytes.Equal(req.GetTenantId(), h.GetTenant().GetId()) {
		return nil, pderr.Invalidf("tenant_id", "does not match the holder")
	}
	var out *app.ProfileSource
	err = s.sourceEdit(ctx, h, func(next app.Server, h *app.Holder) error {
		p, err := next.ProfileProvider().Get(ctx, req.GetProvider().Pick())
		if err != nil {
			return err
		}
		row := app.ProfileSource_builder{
			AnchorId: req.GetAnchorId(), Subject: req.GetSubject(), Workspace: req.GetWorkspace(), Values: req.GetValues(),
		}.Build()
		if err := validateObservation(ctx, next, h, p, row); err != nil {
			return err
		}
		q := proto.CloneOf(req)
		q.SetHolder(h.Ref())
		q.SetProvider(p.Ref())
		out, err = next.ProfileSource().Add(ctx, q)
		return err
	})
	return out, err
}

func (s coreProfileSource) Patch(ctx context.Context, req *app.ProfileSourcePatchRequest) (*app.ProfileSource, error) {
	if !inProcess(ctx) {
		return nil, sourceDenied
	}
	v, err := s.ProfileSourceServiceServer.Get(ctx, req.GetRef().Pick())
	if err != nil {
		return nil, err
	}
	h, err := profileHolder(ctx, s.Next(), v.GetHolder().Ref())
	if err != nil {
		return nil, err
	}
	var out *app.ProfileSource
	err = s.sourceEdit(ctx, h, func(next app.Server, h *app.Holder) error {
		old, err := next.ProfileSource().Get(ctx, v.Pick())
		if err != nil {
			return err
		}
		if req.GetAnchorIdNull() || req.HasAnchorId() && !bytes.Equal(req.GetAnchorId(), old.GetAnchorId()) ||
			req.HasSubject() && req.GetSubject() != old.GetSubject() || req.HasWorkspace() && req.GetWorkspace() != old.GetWorkspace() {
			return status.Error(codes.FailedPrecondition, "disconnect the previous account before replacing the source")
		}
		if req.GetValuesNull() || !req.HasValues() {
			return pderr.Invalidf("values", "supply the whole current observation")
		}
		p, err := next.ProfileProvider().Get(ctx, old.GetProvider().Pick())
		if err != nil {
			return err
		}
		old.SetValues(req.GetValues())
		if err := validateObservation(ctx, next, h, p, old); err != nil {
			return err
		}
		q := proto.CloneOf(req)
		q.SetRef(old.Ref())
		out, err = versioned(next.ProfileSource().Patch(ctx, q))
		return err
	})
	return out, err
}

func (s coreProfileSource) sourceEdit(ctx context.Context, h *app.Holder, fn func(app.Server, *app.Holder) error) error {
	return s.only(ctx, h.GetId(), func(next app.Server, tx dialect.Driver) error {
		return s.locked(ctx, tx, next, h.GetTenant().GetId(), func(next app.Server, _ dialect.Driver) error {
			current, err := profileHolder(ctx, next, h.Ref())
			if err != nil {
				return err
			}
			if current.GetDateDisabled() != nil || !current.InWindow(time.Now()) {
				return status.Error(codes.FailedPrecondition, "the holder is inactive")
			}
			return fn(next, current)
		})
	})
}

func validateObservation(ctx context.Context, next app.Server, h *app.Holder, p *app.ProfileProvider, row *app.ProfileSource) error {
	if p.GetSpec().GetKind() == "scim" {
		return pderr.Invalidf("provider", "directory observations are written through WriteDirectory")
	}
	if !bytes.Equal(h.GetTenant().GetId(), p.GetTenant().GetId()) || p.HasOwner() && !bytes.Equal(p.GetOwner().GetId(), h.GetId()) {
		return pderr.Invalidf("provider", "must belong to this tenant and be available to this holder")
	}
	if row.GetValues() == nil {
		return pderr.Invalidf("values", "supply the observation, even if empty")
	}
	if p.HasOwner() {
		v := row.GetValues()
		if v.GetDepartment() != "" || v.GetTitle() != "" || v.GetEmployeeNo() != "" {
			return pderr.Invalidf("values", "a personal provider cannot supply organization fields")
		}
	}
	for _, word := range []string{row.GetWorkspace(), row.GetSubject()} {
		if word == "" || strings.ContainsFunc(word, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return pderr.Invalidf("source", "expected a workspace and a subject without spaces or control characters")
		}
	}
	if _, err := sentId(row.GetAnchorId()); err != nil {
		return pderr.Invalidf("anchor_id", "a linked identity or verified address is required")
	}
	ok, err := profileAnchor(ctx, next, h, p, row)
	if err != nil {
		return err
	}
	if !ok {
		return status.Error(codes.FailedPrecondition, "the source has no current account or verified address for this holder")
	}
	return nil
}

// Recheck the exact row that justified the lookup. An address or a provider
// subject can later be assigned to a different person, or linked anew.
func profileAnchor(ctx context.Context, next app.Server, h *app.Holder, p *app.ProfileProvider, row *app.ProfileSource) (bool, error) {
	policy := h.GetTenant().GetConfig().GetProfile()
	spec := p.GetSpec()
	if len(row.GetAnchorId()) == 0 || p.HasOwner() && !slices.Contains(policy.GetPersonalTypes(), spec.GetKind()) {
		return false, nil
	}
	switch spec.GetKind() {
	case "scim":
		if !directoryAnchor(h, p, row) {
			return false, nil
		}
		_, err := directoryConnection(ctx, next, h.GetTenant().GetId(), row.GetAnchorId())
		if status.Code(err) == codes.FailedPrecondition {
			return false, nil
		}
		return err == nil, err
	case "slack":
		shared := p
		if p.HasOwner() {
			k, err := pdid.Parse(spec.GetSlackProvider())
			if err != nil || k.String() != spec.GetSlackProvider() || spec.GetSlackSecretRef() != "" {
				return false, nil
			}
			shared, err = next.ProfileProvider().Get(ctx, app.ProfileProviderGetById(k.Bytes()))
			if status.Code(err) == codes.NotFound {
				return false, nil
			}
			if err != nil {
				return false, err
			}
		}
		if !profiles.SharedSlack(shared) || !bytes.Equal(h.GetTenant().GetId(), shared.GetTenant().GetId()) {
			return false, nil
		}
		email, err := next.Email().Get(ctx, app.EmailGetById(row.GetAnchorId()))
		if status.Code(err) == codes.NotFound {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return email.GetDateVerified() != nil && bytes.Equal(h.GetId(), email.GetHolder().GetId()) && bytes.Equal(h.GetTenant().GetId(), email.GetTenantId()), nil
	case "github":
		provider := spec.GetConnection()
		if provider == "" {
			provider = "github"
		}
		v, err := next.Identity().Get(ctx, app.IdentityGetById(row.GetAnchorId()))
		if status.Code(err) == codes.NotFound {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return row.GetWorkspace() == "github.com" && v.GetProvider() == provider && v.GetSubject() == row.GetSubject() &&
			bytes.Equal(h.GetId(), v.GetHolder().GetId()) && bytes.Equal(h.GetTenant().GetId(), v.GetTenantId()), nil
	}
	return false, nil
}

func currentProfileSources(ctx context.Context, next app.Server, h *app.Holder, c profiles.Catalog) ([]*app.ProfileSource, error) {
	k, err := pdid.From(h.GetId())
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, profileReadKey{}, profileRead{holder: k})
	byID := map[string]*app.ProfileProvider{}
	for _, p := range c.Providers {
		if p.GetSpec().GetKind() == "scim" && !profiles.ActiveSCIM(p) {
			continue
		}
		byID[string(p.GetId())] = p
	}
	q := app.ProfileSourceListRequest_builder{
		Filters: []*app.ProfileSourceFilter{app.ProfileSourceFilter_builder{Holder: h.Ref()}.Build()}, Size: 100,
	}
	var out []*app.ProfileSource
	for {
		page, err := next.ProfileSource().List(ctx, q.Build())
		if err != nil {
			return nil, err
		}
		for _, v := range page.GetItems() {
			p := byID[string(v.GetProvider().GetId())]
			if p == nil {
				continue
			}
			live, err := profileAnchor(ctx, next, h, p, v)
			if err != nil {
				return nil, err
			}
			if live {
				out = append(out, v)
			}
		}
		q.After = page.GetNext()
		if q.After == "" {
			return out, nil
		}
	}
}
