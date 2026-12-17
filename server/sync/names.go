package sync

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/host"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
)

// LetGo is the tenant of a name the wall now hides from this caller, if it is
// hidden for having been let go of in a tenant the caller may see -- erased,
// by its tenant or by another's proof of it -- and false for anything else.
//
// It is [Gone] for a `Host`: letting go of a name is heard by whoever could
// see the name, and the walled server answers nothing about an erased row.
type LetGo func(ctx context.Context, k pdid.Id) ([]byte, bool, error)

// LettingGo is [LetGo] on this deployment's database, narrowed by `narrow`,
// **the** scope the walled server narrows by, as [Erased] is: what may be
// heard of a name let go of is what could be read of it while it was held.
//
// It reads only rows that are erased. A row that is there is the walled
// server's to answer about, and a row that is not there at all -- a destroyed
// tenant's -- is said by nothing.
func LettingGo(db *ent.Client, narrow bare.Scope) LetGo {
	return func(ctx context.Context, k pdid.Id) ([]byte, bool, error) {
		q := db.Host.Query().Where(host.Id(k.Uuid()), host.DateErasedNotNil())
		p, err := narrow.HostScope(ctx)
		if err != nil {
			return nil, false, err
		}
		if p != nil {
			q = q.Where(p)
		}
		v, err := q.Select(host.FieldTenantId).Only(ctx)
		if ent.IsNotFound(err) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}

		return v.TenantId[:], true, nil
	}
}

// named is whose a written `Host` is, for a caller that may hear of it: read
// through the wall, and where the wall hides it, through [LetGo]. Nil for a
// name this caller may not see, and for one that is not there at all.
func (s *server) named(ctx context.Context, k pdid.Id) ([]byte, error) {
	v, err := s.s.Host().Get(ctx, app.HostGetRequest_builder{
		Ref: app.HostRef_builder{Id: k.Bytes()}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		if s.letGo == nil {
			return nil, nil
		}
		t, ok, err := s.letGo(ctx, k)
		if err != nil || !ok {
			return nil, err
		}

		return t, nil
	}
	if err != nil {
		return nil, err
	}

	return v.GetTenant().GetId(), nil
}

// names tells an app that a tenant's names changed: about nobody, with no
// facts, and without the names, which an app that cares asks for.
func (s *server) names(out interface{ Send(*app.SyncEvent) error }, tenant []byte) error {
	return out.Send(app.SyncEvent_builder{
		Tenant:   tenant,
		Reason:   app.SyncReason_SYNC_REASON_NAMES,
		DateSent: timestamppb.New(time.Now()),
	}.Build())
}
