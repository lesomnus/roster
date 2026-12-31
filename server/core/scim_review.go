package core

import (
	"context"
	"slices"
	"time"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/past"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/scimdeactivation"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
)

// An approval never replays a payload and never suspends anybody. It changes
// the one decision a matching delivery may consume before its deadline.
func (s coreTenant) ReviewScim(ctx context.Context, req *app.TenantReviewScimRequest) (*emptypb.Empty, error) {
	return s.changeScim(ctx, req, app.TenantService_ReviewScim_FullMethodName, nil, func(at Core, tenant pdid.Id, v *app.ScimProtection, reason string) error {
		var state string
		var until *timestamppb.Timestamp
		switch req.GetDecision() {
		case "resume":
			if len(req.GetItems()) != 0 || req.GetTtlSeconds() != 0 {
				return status.Error(codes.InvalidArgument, "resume takes neither a selection nor an approval lifetime")
			}
			return at.resumeScim(ctx, tenant, v, reason)
		case "approve":
			if req.GetTtlSeconds() < 60 || req.GetTtlSeconds() > 3600 {
				return status.Error(codes.InvalidArgument, "ttl_seconds: choose 60 to 3600 seconds")
			}
			until = timestamppb.New(time.Now().Add(time.Duration(req.GetTtlSeconds()) * time.Second))
			state = "approved"
		case "discard":
			if req.GetTtlSeconds() != 0 {
				return status.Error(codes.InvalidArgument, "discard takes no approval lifetime")
			}
			state = "discarded"
		default:
			return status.Error(codes.InvalidArgument, "decision: choose approve, discard or resume")
		}
		selections := req.GetItems()
		if len(selections) == 0 || len(selections) > 100 {
			return status.Error(codes.InvalidArgument, "items: choose 1 to 100 reviews")
		}

		// Check every selection before starting the batch. Processing never
		// expands a list into all pending changes or all members of a directory.
		items := make([]*app.ScimDeactivation, 0, len(selections))
		seen := map[pdid.Id]bool{}
		for _, selection := range selections {
			id, err := sentId(selection.GetId())
			if err != nil || id.Domain() != pd.ScimDeactivationDomain || seen[id] {
				return status.Error(codes.InvalidArgument, "items: expected distinct SCIM review identifiers")
			}
			seen[id] = true
			item, err := at.Next().ScimDeactivation().Get(ctx, app.ScimDeactivationGetById(id.Bytes()).WithSelect(func(s *app.ScimDeactivationSelect) {
				s.SetAll(true)
				s.SetTenant(&app.TenantSelect{})
			}))
			if err != nil {
				return err
			}
			if !bytesEq(item.GetTenant().GetId(), tenant.Bytes()) {
				return status.Error(codes.NotFound, "no such review in this tenant")
			}
			d := item.GetData()
			if d.GetRevision() != selection.GetRevision() || !(item.GetState() == "held" || state == "discarded" && item.GetState() == "approved") {
				return status.Error(codes.Aborted, "a selected SCIM review has changed. Read it again before deciding")
			}
			if state == "approved" {
				if err := at.mayApproveScim(ctx, tenant, item, v.GetData()); err != nil {
					return err
				}
				d.SetDateExpired(until)
			}
			items = append(items, item)
		}
		return at.decideScim(ctx, tenant, items, state, reason)
	})
}

func (s Core) mayApproveScim(ctx context.Context, tenant pdid.Id, v *app.ScimDeactivation, control *app.ScimControl) error {
	who := pdid.Id(v.GetHolderId())
	trigger := v.GetData().GetTrigger()
	if trigger == "last_admin" || trigger == "recovery" || scimDesignated(control, who) {
		return status.Error(codes.FailedPrecondition, "a protected administrator requires an individual deployment operator decision")
	}
	current, err := scimCurrent(ctx, s.Next(), tenant, v, control)
	if err != nil {
		return err
	}
	if !current {
		return status.Error(codes.Aborted, "the directory, holder or policy changed. Discard the old review and request a fresh sync")
	}
	last, err := s.lastAdmin(ctx, s.tx, tenant, who)
	if err != nil {
		return err
	}
	if last {
		return status.Error(codes.FailedPrecondition, "the last administrator requires an individual deployment operator decision")
	}
	return nil
}

func (s Core) decideScim(ctx context.Context, tenant pdid.Id, items []*app.ScimDeactivation, state, reason string) error {
	st, err := pd.Past(s.Next(), s.tx, audit.Contents{})
	if err != nil {
		return err
	}
	children := make([]past.Child, 0, len(items))
	for _, v := range items {
		d := v.GetData()
		d.SetRevision(d.GetRevision() + 1)
		_, err := s.Next().ScimDeactivation().Patch(ctx, app.ScimDeactivationPatchRequest_builder{
			Ref: v.Ref(), DateUpdated: v.GetDateUpdated(), State: z.Ptr(state), Data: d,
		}.Build())
		if err != nil {
			return err
		}
		children = append(children, past.Child{Event: scimItemEvent(state, v)})
	}
	scoped := scimPastContext(ctx, tenant)
	if len(children) == 1 {
		one := children[0].Event
		one.Reason = reason
		_, _, err = past.Begin(scoped, st, one)
		return err
	}
	scoped, parent, err := past.Begin(scoped, st, past.Event{Kind: "scim.reviewed", Subject: tenant, Reason: reason,
		Value: app.ScimChange_builder{Affected: uint32(len(items)), Action: state}.Build()})
	if err != nil {
		return err
	}
	_, err = parent.Batch(scoped, children)
	return err
}

func (s Core) resumeScim(ctx context.Context, tenant pdid.Id, v *app.ScimProtection, reason string) error {
	if !v.GetData().HasDateHeld() {
		return status.Error(codes.FailedPrecondition, "this tenant has no SCIM hold")
	}
	db := ent.NewClient(ent.Driver(s.tx))
	open, err := db.ScimDeactivation.Query().Where(scimdeactivation.TenantId(tenant.Uuid()), scimdeactivation.DateErasedIsNil(), scimdeactivation.StateIn("held", "approved")).Exist(ctx)
	if err != nil {
		return err
	}
	if open {
		return status.Error(codes.FailedPrecondition, "resolve pending SCIM reviews before resuming")
	}
	v.GetData().ClearDateHeld()
	v.GetData().SetDateResumed(timestamppb.Now())
	if err := saveScimControl(ctx, s.Next(), tenant, v); err != nil {
		return err
	}
	return s.recordScim(ctx, tenant, "resumed", reason, &app.ScimChange{})
}

// Designation grants no authority. It adds one more reason to stop an
// automated departure, even if eligibility changes after the last drill.
func (s coreTenant) RecoverScim(ctx context.Context, req *app.TenantRecoverScimRequest) (*emptypb.Empty, error) {
	if !s.operators {
		call, ok := access.Of(ctx)
		_, remote := frame.From(ctx)
		if remote || !ok {
			return nil, status.Error(codes.PermissionDenied, "SCIM recovery requires a deployment operator")
		}
		if actor, _ := call.Operator(); actor.IsZero() {
			return nil, status.Error(codes.PermissionDenied, "name the deployment operator")
		}
	}
	who, err := sentId(req.GetHolder())
	if err != nil || who.Domain() != pd.HolderDomain {
		return nil, status.Error(codes.InvalidArgument, "holder: name a holder by ID")
	}
	// A designation may outlive an erased holder. Removal checks the
	// tenant's list itself and touches no holder row.
	locked := who.Bytes()
	if req.GetAction() == "remove" {
		locked = nil
	}
	return s.changeScim(ctx, req, app.TenantService_RecoverScim_FullMethodName, locked, func(at Core, tenant pdid.Id, v *app.ScimProtection, reason string) error {
		data := v.GetData()
		list := data.GetRecovery()
		i := slices.IndexFunc(list, func(d *app.ScimDesignation) bool { return bytesEq(d.GetHolder(), who.Bytes()) })
		var kind string
		switch req.GetAction() {
		case "designate", "drill":
			admins, err := at.recovery(ctx, at.tx, tenant)
			if err != nil {
				return err
			}
			if !admins[who].Eligible {
				return status.Error(codes.FailedPrecondition, "choose an active tenant administrator with independent sign-in and no scheduled end")
			}
			if req.GetAction() == "designate" {
				if i >= 0 {
					return status.Error(codes.AlreadyExists, "this administrator is already designated")
				}
				data.SetRecovery(append(list, app.ScimDesignation_builder{Holder: who.Bytes()}.Build()))
				kind = "designated"
			} else {
				if i < 0 {
					return status.Error(codes.FailedPrecondition, "designate the administrator before recording a successful drill")
				}
				list[i].SetDateDrilled(timestamppb.Now())
				kind = "drilled"
			}
		case "remove":
			if i < 0 {
				return status.Error(codes.NotFound, "no such designation")
			}
			data.SetRecovery(slices.Delete(list, i, i+1))
			kind = "removed"
		case "suspend":
			if _, err := at.Holder().Disable(ctx, app.HolderDisableRequest_builder{Ref: app.HolderById(who.Bytes())}.Build()); err != nil {
				return err
			}
			pending, err := scimPending(ctx, at.Next(), tenant, who.Bytes())
			if err != nil {
				return err
			}
			if pending != nil {
				if _, err := at.scimTransition(ctx, tenant, pending, "stale", nil); err != nil {
					return err
				}
			}
			kind = "suspended"
		default:
			return status.Error(codes.InvalidArgument, "action: choose designate, remove, drill or suspend")
		}
		if err := saveScimControl(ctx, at.Next(), tenant, v); err != nil {
			return err
		}
		return at.recordScim(ctx, tenant, kind, reason, app.ScimChange_builder{Holder: who.Bytes(), Affected: 1}.Build())
	})
}
