package core

import (
	"context"
	"time"

	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/moment"
	app "github.com/lesomnus/roster/rstr"
)

// Validate at the precision that survives a round trip through either store.
// The zero time represents an absent bound in consumers.
func validWindow(start, end *timestamppb.Timestamp) error {
	for _, b := range []struct {
		name string
		at   *timestamppb.Timestamp
	}{{"date_started", start}, {"date_expired", end}} {
		if b.at == nil {
			continue
		}
		// SQLite stores Unix nanoseconds. Refuse a value that would wrap
		// there, even on a deployment that currently runs PostgreSQL.
		at := moment.Of(b.at.AsTime())
		if b.at.CheckValid() != nil || !time.Unix(0, at.UnixNano()).Equal(at) {
			return status.Errorf(codes.InvalidArgument, "%s: expected a timestamp representable in Unix nanoseconds", b.name)
		}
	}
	if start != nil && end != nil && !moment.Of(start.AsTime()).Before(moment.Of(end.AsTime())) {
		return status.Error(codes.InvalidArgument, "date_expired: must follow date_started at microsecond precision")
	}
	return nil
}

type scopeDriverKey struct{}

// ScopeDriver is the transaction to use for policy lookups while a holder
// is locked. The scope of a nested read must use the connection already
// held by the writer. The normal query pool is used outside these writes.
func ScopeDriver(ctx context.Context) dialect.Driver {
	driver, _ := ctx.Value(scopeDriverKey{}).(dialect.Driver)
	return driver
}

func scopeOn(ctx context.Context, drv dialect.Driver) context.Context {
	if drv == nil {
		return ctx
	}
	return context.WithValue(ctx, scopeDriverKey{}, drv)
}

// Schedule replaces both bounds. Lock the holder before the tenant as
// Erase does, and hold the write, admin check and revocations together.
// Neither suspension nor ownership of a directory suspension changes.
func (s coreHolder) Schedule(ctx context.Context, req *app.HolderScheduleRequest) (*app.Holder, error) {
	start, end := req.GetDateStarted(), req.GetDateExpired()
	if req.GetClear() == (start != nil || end != nil) {
		return nil, status.Error(codes.InvalidArgument, "give date_started or date_expired, or clear alone")
	}
	if err := validWindow(start, end); err != nil {
		return nil, err
	}
	if req.GetDateUpdated() == nil || req.GetDateUpdated().CheckValid() != nil {
		return nil, status.Error(codes.InvalidArgument, "date_updated: supply the version read from the holder")
	}
	id, err := s.holderOf(ctx, req.GetRef())
	if err != nil {
		return nil, err
	}
	ref := app.HolderRef_builder{Id: id.Bytes()}.Build()
	var out *app.Holder
	err = s.only(ctx, id.Bytes(), func(next app.Server, tx dialect.Driver) error {
		ctx := scopeOn(ctx, tx)
		in := s.over(next, tx)
		old, err := next.Holder().Get(ctx, app.HolderGetRequest_builder{
			Ref: ref, Select: app.HolderSelect_builder{
				Tenant: app.TenantSelect_builder{}.Build(),
				Labels: z.Ptr(true), DateStarted: z.Ptr(true), DateExpired: z.Ptr(true),
			}.Build(),
		}.Build())
		if err != nil {
			return err
		}
		if err := in.mayWriteDeclared(ctx, "ref", old.GetLabels()); err != nil {
			return err
		}
		tenant, err := pdid.From(old.GetTenant().GetId())
		if err != nil {
			return err
		}
		// Check on this transaction, even for a non-admin. The ordinary
		// preflight asks the pool about grants, which can wait forever on
		// our own lock when the deployment has a single connection.
		return in.keepsAdministered(ctx, tenant, true, "scheduling access", func(next app.Server) error {
			patch := app.HolderPatchRequest_builder{Ref: ref, DateUpdated: req.GetDateUpdated()}
			if start == nil {
				patch.DateStartedNull = z.Ptr(true)
			} else {
				patch.DateStarted = timestamppb.New(moment.Of(start.AsTime()))
			}
			if end == nil {
				patch.DateExpiredNull = z.Ptr(true)
			} else {
				patch.DateExpired = timestamppb.New(moment.Of(end.AsTime()))
			}
			now := moment.Now()
			// A gap ends the old credentials. At a natural expiry every
			// check refuses the holder already. On reopening, retire the
			// credentials before the old end disappears from the row.
			retire := old.GetDateExpired() != nil && !now.Before(old.GetDateExpired().AsTime()) ||
				patch.DateExpired != nil && !now.Before(patch.DateExpired.AsTime()) ||
				old.InWindow(now) && patch.DateStarted != nil && now.Before(patch.DateStarted.AsTime())
			if retire {
				patch.DateInvalidated = timestamppb.New(now)
			}
			var err error
			if !retire {
				out, err = versioned(next.Holder().Patch(ctx, patch.Build()))
				return err
			}
			if out, err = in.signsOut(ctx, next, tx, patch.Build()); err != nil {
				return err
			}
			return retireKeys(ctx, next, ref, now)
		})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Sign-out everywhere deliberately preserves a named key that is no sign-in. A
// period ending does not. Retain the rows and their first revocation times for the audit
// trail. Page on the immutable creation order while changing them.
func retireKeys(ctx context.Context, next app.Server, ref *app.HolderRef, now time.Time) error {
	for after := ""; ; {
		page, err := next.ApiKey().List(ctx, app.ApiKeyListRequest_builder{
			Filters: []*app.ApiKeyFilter{app.ApiKeyFilter_builder{Holder: ref}.Build()},
			Select:  app.ApiKeySelect_builder{DateRevoked: z.Ptr(true), DateUpdated: z.Ptr(true)}.Build(),
			Size:    100, After: after,
		}.Build())
		if err != nil {
			return err
		}
		for _, k := range page.GetItems() {
			if k.GetDateRevoked() != nil {
				continue
			}
			if _, err := versioned(next.ApiKey().Patch(ctx, app.ApiKeyPatchRequest_builder{
				Ref:         app.ApiKeyRef_builder{Id: k.GetId()}.Build(),
				DateRevoked: timestamppb.New(now), DateUpdated: k.GetDateUpdated(),
			}.Build())); err != nil {
				return err
			}
		}
		if after = page.GetNext(); after == "" {
			return nil
		}
	}
}
