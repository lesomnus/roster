package core

import (
	"context"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/z"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/pd"
	"github.com/lesomnus/roster/server/profiles"
)

// Read through the caller's holder scope before consulting a source. A
// directory can know someone by address before they link their account.
// Include inactive people, as the SCIM endpoint does for subsequent edits.
func directoryHolder(ctx context.Context, at app.Server, ref *app.HolderRef) (*app.Holder, error) {
	h, err := at.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref: ref, Select: app.HolderSelect_builder{
			Labels: z.Ptr(true), DirectoryStanding: z.Ptr(true),
			Tenant: app.TenantSelect_builder{DateClosed: z.Ptr(true), DateDestroyed: z.Ptr(true)}.Build(),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	t := h.GetTenant()
	if len(t.GetId()) == 0 || t.HasDateClosed() || t.HasDateDestroyed() {
		return nil, status.Error(codes.FailedPrecondition, "the tenant is unavailable")
	}
	f, known := frame.From(ctx)
	if h.NoPerson() || h.GetDirectoryStanding() == app.DirectoryStanding_DIRECTORY_STANDING_DELETED ||
		known && bytesEq(f.Actor.Bytes(), h.GetId()) {
		return nil, status.Error(codes.NotFound, "no such person in the directory")
	}
	return h, nil
}

// The connection a worker observed can be retired while the request is
// in flight. A replacement may have the same name but has a different ID.
func directoryConnection(ctx context.Context, at app.Server, tenant, id []byte) (*app.Connection, error) {
	k, err := sentId(id)
	if err != nil || k.Domain() != pd.ConnectionDomain {
		return nil, pderr.Invalidf("connection", "an immutable connection ID is required")
	}
	c, err := at.Connection().Get(ctx, app.ConnectionGetRequest_builder{
		Ref: app.ConnectionById(id), Select: app.ConnectionSelect_builder{
			Tenant: &app.TenantSelect{}, Name: z.Ptr(true), Provisions: z.Ptr(true),
			Issuer: z.Ptr(true), SubjectClaim: z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil && status.Code(err) != codes.NotFound {
		return nil, err
	}
	if err != nil || !c.GetProvisions() || !bytesEq(c.GetTenant().GetId(), tenant) {
		return nil, status.Error(codes.FailedPrecondition, "this connection does not provision the tenant")
	}
	return c, nil
}

func directoryObservation(ctx context.Context, at app.Server, h *app.Holder, p *app.ProfileProvider) (*app.ProfileSource, error) {
	who, err := pdid.From(h.GetId())
	if err != nil {
		return nil, err
	}
	ctx = context.WithValue(ctx, profileReadKey{}, profileRead{holder: who})
	row, err := at.ProfileSource().Get(ctx, app.ProfileSourceGetByPair(h.Ref(), p.Ref()))
	if status.Code(err) == codes.NotFound {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !directoryAnchor(h, p, row) {
		return nil, status.Error(codes.FailedPrecondition, "the directory observation does not match this connection and holder")
	}
	return row, nil
}

func directoryAnchor(h *app.Holder, p *app.ProfileProvider, row *app.ProfileSource) bool {
	k, err := pdid.From(row.GetAnchorId())
	who, errWho := pdid.From(h.GetId())
	return err == nil && errWho == nil && profiles.ActiveSCIM(p) &&
		bytesEq(p.GetTenant().GetId(), h.GetTenant().GetId()) && bytesEq(row.GetTenantId(), h.GetTenant().GetId()) &&
		bytesEq(row.GetHolder().GetId(), h.GetId()) && bytesEq(row.GetProvider().GetId(), p.GetId()) &&
		k.String() == p.GetSpec().GetConnection() && row.GetWorkspace() == k.String() && row.GetSubject() == who.String()
}

// ReadDirectory returns only the current directory's own observation. Do
// not round-trip a local edit or another provider's fallback through SCIM.
func (s coreProfileProvider) ReadDirectory(ctx context.Context, req *app.ProfileProviderReadDirectoryRequest) (*app.ProfileProviderReadDirectoryResponse, error) {
	at := s.Next()
	h, err := directoryHolder(ctx, at, req.GetHolder())
	if err != nil {
		return nil, err
	}
	c, err := directoryConnection(ctx, at, h.GetTenant().GetId(), req.GetConnection())
	if err != nil {
		return nil, err
	}
	p, err := SCIMProvider(ctx, at, c)
	if err != nil && status.Code(err) != codes.NotFound {
		return nil, err
	}
	out := &app.ProfileProviderReadDirectoryResponse{}
	if err == nil && profiles.ActiveSCIM(p) {
		row, err := directoryObservation(ctx, at, h, p)
		if err != nil {
			return nil, err
		}
		if row != nil {
			out.SetValues(row.GetValues())
			out.SetDateUpdated(row.GetDateUpdated())
		}
	}
	who, _ := pdid.From(h.GetId())
	tenant, _ := pdid.From(h.GetTenant().GetId())
	access.Saw(ctx, access.Subject{Id: who, Tenant: tenant})
	return out, nil
}

func (s coreProfileProvider) WriteDirectory(ctx context.Context, req *app.ProfileProviderWriteDirectoryRequest) (*emptypb.Empty, error) {
	h, err := directoryHolder(ctx, s.Next(), req.GetHolder())
	if err != nil {
		return nil, err
	}
	if !req.HasValues() || len(req.GetFields()) == 0 {
		return nil, pderr.Invalidf("fields", "supply values and the fields to change")
	}
	if err := s.writeDirectory(ctx, h, req, nil); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

// Take the holder's lock before its tenant's, as a profile edit does.
// Provision already holds its own transaction, so the same write is part
// of the creation of the person, their address and their identity.
func (s Core) writeDirectory(ctx context.Context, h *app.Holder, req *app.ProfileProviderWriteDirectoryRequest, linked *app.Connection) error {
	return s.only(ctx, h.GetId(), func(next app.Server, tx dialect.Driver) error {
		return s.locked(ctx, tx, next, h.GetTenant().GetId(), func(next app.Server, _ dialect.Driver) error {
			current, err := directoryHolder(ctx, next, h.Ref())
			if err != nil {
				return err
			}
			c, err := directoryConnection(ctx, next, current.GetTenant().GetId(), req.GetConnection())
			if err != nil {
				return err
			}
			// The identity just provisioned was checked against this
			// connection before the transaction began.
			if linked != nil && (linked.GetName() != c.GetName() || linked.GetIssuer() != c.GetIssuer() ||
				subjectClaimOf(linked.GetSubjectClaim()) != subjectClaimOf(c.GetSubjectClaim())) {
				return status.Error(codes.FailedPrecondition, "the provisioning connection has changed")
			}
			p, err := EnsureSCIMProvider(ctx, next, c)
			if err != nil {
				return err
			}
			return storeDirectory(ctx, next, current, p, req)
		})
	})
}

func storeDirectory(ctx context.Context, at app.Server, h *app.Holder, p *app.ProfileProvider, req *app.ProfileProviderWriteDirectoryRequest) error {
	row, err := directoryObservation(ctx, at, h, p)
	if err != nil {
		return err
	}
	out := &app.ProfileValues{}
	if row.GetValues() != nil {
		out = proto.CloneOf(row.GetValues())
	}
	if err := mergeDirectory(out, req.GetValues(), req.GetFields()); err != nil {
		return err
	}
	who, _ := pdid.From(h.GetId())
	ctx = context.WithValue(ctx, profileReadKey{}, profileRead{holder: who})
	if row == nil {
		_, err = at.ProfileSource().Add(ctx, app.ProfileSourceAddRequest_builder{
			Holder: h.Ref(), Provider: p.Ref(), AnchorId: req.GetConnection(),
			Subject: who.String(), Workspace: p.GetSpec().GetConnection(), Values: out,
		}.Build())
	} else if !proto.Equal(out, row.GetValues()) {
		_, err = versioned(at.ProfileSource().Patch(ctx, app.ProfileSourcePatchRequest_builder{
			Ref: row.Ref(), DateUpdated: row.GetDateUpdated(), Values: out,
		}.Build()))
	}
	return err
}

func mergeDirectory(dst, v *app.ProfileValues, fields []string) error {
	if v.GetPicture() != "" {
		return pderr.Invalidf("values.picture", "portraits are outside the directory profile")
	}
	seen := map[string]bool{}
	for _, f := range fields {
		if seen[f] {
			return pderr.Invalidf("fields", "duplicate directory profile field")
		}
		seen[f] = true
		switch f {
		case "display_name":
			dst.SetDisplayName(v.GetDisplayName())
		case "time_zone":
			dst.SetTimeZone(v.GetTimeZone())
		case "locale":
			dst.SetLocale(v.GetLocale())
		case "title":
			dst.SetTitle(v.GetTitle())
		case "department":
			dst.SetDepartment(v.GetDepartment())
		case "employee_no":
			dst.SetEmployeeNo(v.GetEmployeeNo())
		default:
			return pderr.Invalidf("fields", "unknown directory profile field")
		}
	}
	return validProfileSource("", "", dst)
}
