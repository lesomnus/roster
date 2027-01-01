package profilepull

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"uuid"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/rstr"
)

var slackRef = regexp.MustCompile(`^env:[A-Za-z_][A-Za-z0-9_]*$`)

// A private provider chooses a shared one by UUID. A full pass already has
// the tenant's directory. An event needs just the referenced definition.
func (w *worker) slackProvider(ctx context.Context, h *rstr.Holder, p *rstr.ProfileProvider) (*rstr.ProfileProvider, error) {
	if p.HasOwner() {
		s := p.GetSpec()
		if !bytes.Equal(p.GetOwner().GetId(), h.GetId()) || s.GetSlackSecretRef() != "" || s.GetConnection() != "" {
			return nil, errProvider
		}
		id, err := uuid.Parse(s.GetSlackProvider())
		if err != nil || id == uuid.Nil() || id.String() != s.GetSlackProvider() {
			return nil, nil
		}
		if w.shared != nil {
			p = w.shared[string(id[:])]
		} else {
			p, err = rstr.NewProfileProviderServiceClient(w.conn).Get(ctx, rstr.ProfileProviderGetRequest_builder{
				Ref: rstr.ProfileProviderById(id[:]), Select: selectedProvider(),
			}.Build())
			if status.Code(err) == codes.NotFound {
				return nil, nil
			}
			if err != nil {
				return nil, errRead
			}
		}
		if p == nil || !bytes.Equal(p.GetId(), id[:]) {
			return nil, nil
		}
	}
	s := p.GetSpec()
	if !bytes.Equal(p.GetTenant().GetId(), w.tenant.GetId()) || p.HasOwner() || p.GetDateErased() != nil ||
		s.GetKind() != "slack" || s.GetSlackProvider() != "" || s.GetConnection() != "" ||
		len(s.GetSlackSecretRef()) > 256 || !slackRef.MatchString(s.GetSlackSecretRef()) {
		return nil, nil
	}
	return p, nil
}

type slackReading struct {
	ob  *observation
	err error
}

// All the definitions using one workspace for one holder see the same
// observation within one walk of a pass, even during an outage. Never share a
// result across holders or across different shared providers.
func (w *worker) slackProfile(ctx context.Context, h *rstr.Holder, p *rstr.ProfileProvider, prev *rstr.ProfileSource) (*observation, error) {
	shared, err := w.slackProvider(ctx, h, p)
	if err != nil || shared == nil {
		return nil, err
	}
	k := pair{string(h.GetId()), string(shared.GetId())}
	reading, ok := w.slackReadings[k]
	if !ok {
		reading.ob, reading.err = w.readSlack(ctx, h, shared.GetSpec().GetSlackSecretRef(), prev)
		w.slackReadings[k] = reading
	}
	ob := reading.ob
	if ob == nil || reading.err != nil {
		return nil, reading.err
	}
	if prev != nil && (!bytes.Equal(prev.GetAnchorId(), ob.anchor) || prev.GetSubject() != ob.subject || prev.GetWorkspace() != ob.workspace) {
		return nil, nil
	}
	if !p.HasOwner() {
		return ob, nil
	}
	// Keep organization fields on the shared source alone. Do not mutate
	// its values when a personal definition is the first one refreshed.
	v := ob.values
	personal := *ob
	personal.values = rstr.ProfileValues_builder{
		DisplayName: v.GetDisplayName(), Picture: v.GetPicture(), TimeZone: v.GetTimeZone(), Locale: v.GetLocale(),
	}.Build()
	return &personal, nil
}

func (w *worker) readSlack(ctx context.Context, h *rstr.Holder, ref string, prev *rstr.ProfileSource) (*observation, error) {
	mail, err := w.email(ctx, h, prev.GetAnchorId())
	if err != nil || mail == nil {
		return nil, err
	}
	if w.secret == nil {
		return nil, errProvider
	}
	if w.limited[ref] {
		return nil, errLimited
	}
	token, err := w.secret(ref)
	if err != nil {
		return nil, errProvider
	}
	ob, err := w.slack(ctx, token, mail, prev)
	if errors.Is(err, errLimited) {
		w.limited[ref] = true
	}
	return ob, err
}
