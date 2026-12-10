package core

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

// A picture of somebody, in both of its forms.
//
// `profile.picture` says where a picture is, and the portrait is roster's copy
// of one, at the two sizes a screen draws (`server/portrait`), each a file in
// this plane's store that the row refers to by digest. What is here keeps the
// two describing **one** picture, and keeps the copy roster's own: nothing a
// caller sends is stored as a portrait, so what a row refers to is what
// roster rendered and not what somebody chose to send.
//
// # Where the files go
//
// Into the store of the plane the row is in, under the row's tenant: each is
// uploaded and then claimed for that tenant (payday's `docs/guide/files.md`
// § 5, a write that does not pass the gate), and the row is written with what
// the claims answered. Nothing is erased here. A picture replaced or taken
// away is a file no row refers to, and the files' pass takes it a hold later
// (§ 9), so a write that fails after its claim leaves nothing a pass will not
// tidy. Forgetting somebody erases theirs at once (`server/forget`).

// maxDisplayName is the longest name [coreHolder.Fill] writes. A directory's
// display name is a person's name, and one longer than this is not one -- it is
// left out rather than cut, because a name cut short is a wrong name.
const maxDisplayName = 256

// What a portrait's file is called, and what it is, on the row.
const (
	portraitName = "portrait.jpg"
	portraitType = "image/jpeg"
)

// MaxPortraitFile is the largest file [coreHolder.Portrait] answers. Nothing
// roster renders is near it -- the 512 of a photograph is tens of kilobytes
// -- so a file larger than this is not one roster wrote, and is not handed to
// anybody.
const MaxPortraitFile = 1 << 20

// Add refuses a picture URL roster would not hand a page.
//
// The URL is held to the rule `Update` holds a changed one to, since a new
// row's is new. A portrait is not taken from an `Add`: its two fields are
// stamped, so the generated gate refuses a request that sets them, and the
// one way to give somebody a picture is an image, by `Portray`.
func (s coreHolder) Add(ctx context.Context, req *app.HolderAddRequest) (*app.Holder, error) {
	// A person is no site's, so making one is the tenant's as a whole
	// ([Core.acrossTheTenant]): a grant made in a site reaches the people who
	// are in it (`cmd.People`), and does not add to the tenant's.
	if err := s.acrossTheTenant(ctx, app.HolderService_Add_FullMethodName); err != nil {
		return nil, err
	}

	return s.add(ctx, req)
}

// add is [coreHolder.Add] for a verb of this layer's own that makes somebody
// -- a directory's `Provision` -- which is asked about itself where it
// arrives, and not about `Add`.
func (s coreHolder) add(ctx context.Context, req *app.HolderAddRequest) (*app.Holder, error) {
	if err := portrait.CheckURL(req.GetProfile().GetPicture()); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "profile.picture: %s", err)
	}

	return s.HolderServiceServer.Add(ctx, req)
}

// Fill writes the blanks, and only the blanks; `holder_svc.ext.proto` says why
// it is a method of its own.
//
// The row is read and written under the version that read saw, so a person
// saving their profile in between is not overwritten by a sign-in: the write is
// refused, and the next sign-in finds the blank filled or not.
//
// # What counts as having a picture
//
// Either form. Somebody whose profile names a picture URL has chosen one, even
// with no portrait -- a URL somebody typed is not fetched, so it never has one
// -- and a portrait made from their directory would be a second picture, of
// somebody they may not want to be shown as. So a picture is filled for
// somebody with **neither**, and both halves of it at once: the URL the
// provider gave, when a browser can fetch it, and the portrait its image makes.
func (s coreHolder) Fill(ctx context.Context, req *app.HolderFillRequest) (*app.HolderFillResponse, error) {
	v, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.HolderSelect_builder{
			Tenant:        app.TenantSelect_builder{}.Build(),
			Labels:        z.Ptr(true),
			Profile:       z.Ptr(true),
			PortraitSmall: z.Ptr(true),
			PortraitLarge: z.Ptr(true),
			DateUpdated:   z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if err := s.mayWriteDeclared(ctx, "ref", v.GetLabels()); err != nil {
		return nil, err
	}

	p := &app.Profile{}
	if v.HasProfile() {
		p = proto.Clone(v.GetProfile()).(*app.Profile)
	}
	patch := app.HolderPatchRequest_builder{Ref: req.GetRef(), DateUpdated: v.GetDateUpdated()}
	wrote := false

	if name := strings.TrimSpace(req.GetDisplayName()); name != "" && p.GetDisplayName() == "" &&
		utf8.RuneCountInString(name) <= maxDisplayName {
		p.SetDisplayName(name)
		wrote = true
	}

	pictureless := p.GetPicture() == "" && !portrayed(v)
	if pictureless {
		// Checked before anything is written, so a refusal writes no half: a
		// name filled and a picture refused would be a call that did
		// something and answered that it did not.
		where := req.GetPicture()
		if err := portrait.CheckURL(where); err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "picture: %s", err)
		}
		if len(req.GetImage()) > 0 {
			rendered, err := portrait.Render(ctx, req.GetImage())
			if err != nil {
				return nil, unrendered(err)
			}
			small, large, err := s.keep(ctx, v, rendered)
			if err != nil {
				return nil, err
			}
			patch.PortraitSmall, patch.PortraitLarge = small, large
			pictureless = false
			wrote = true
		}
		if where != "" {
			p.SetPicture(where)
			pictureless = false
			wrote = true
		}
	}

	if wrote {
		patch.Profile = p
		if _, err := s.HolderServiceServer.Patch(ctx, patch.Build()); err != nil {
			return nil, err
		}
	}

	return app.HolderFillResponse_builder{Pictureless: pictureless, Nameless: p.GetDisplayName() == ""}.Build(), nil
}

// Portray keeps an image as somebody's picture, rendered, or takes their
// picture away; either way the profile's URL goes, for the reason
// `holder_svc.ext.proto` gives.
//
// The caller's version is the one written under, as `Update` takes it: this
// replaces a value the caller saw, and the profile it rewrites may have moved
// since.
func (s coreHolder) Portray(ctx context.Context, req *app.HolderPortrayRequest) (*app.Holder, error) {
	v, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.HolderSelect_builder{
			Tenant:  app.TenantSelect_builder{}.Build(),
			Labels:  z.Ptr(true),
			Profile: z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if err := s.mayWriteDeclared(ctx, "ref", v.GetLabels()); err != nil {
		return nil, err
	}

	patch := app.HolderPatchRequest_builder{Ref: req.GetRef(), DateUpdated: req.GetDateUpdated()}
	if len(req.GetImage()) == 0 {
		patch.PortraitSmall, patch.PortraitLarge = none(), none()
	} else {
		rendered, err := portrait.Render(ctx, req.GetImage())
		if err != nil {
			return nil, unrendered(err)
		}
		small, large, err := s.keep(ctx, v, rendered)
		if err != nil {
			return nil, err
		}
		patch.PortraitSmall, patch.PortraitLarge = small, large
	}
	if v.GetProfile().GetPicture() != "" {
		p := proto.Clone(v.GetProfile()).(*app.Profile)
		p.SetPicture("")
		patch.Profile = p
	}

	return versioned(s.HolderServiceServer.Patch(ctx, patch.Build()))
}

// keep puts a rendered portrait into the store, for the tenant of `v` -- the
// row's, which is not always the caller's -- and answers what the row is to
// refer to: each file uploaded and claimed, as payday's guide says a write the
// gate does not see claims its own (`docs/guide/files.md` § 5).
//
// Uploaded and then claimed, and not `embedded`: a 512 may pass what a call
// is let carry inline (`assets.max_embedded_size`), and the upload's limit is
// the one that is the store's. Where the two sizes are one image they are one
// file, both fields one digest.
func (s coreHolder) keep(ctx context.Context, v *app.Holder, p portrait.Portrait) (*pdpb.Asset, *pdpb.Asset, error) {
	if s.assets == nil {
		return nil, nil, errNoFiles
	}
	tenant, err := pdid.From(v.GetTenant().GetId())
	if err != nil {
		return nil, nil, err
	}

	small, err := s.file(ctx, tenant, p.Small.JPEG)
	if err != nil {
		return nil, nil, err
	}
	if bytes.Equal(p.Small.JPEG, p.Large.JPEG) {
		return small, small, nil
	}
	large, err := s.file(ctx, tenant, p.Large.JPEG)
	if err != nil {
		return nil, nil, err
	}

	return small, large, nil
}

// file is one rendering of a portrait uploaded and claimed for `tenant`.
func (s coreHolder) file(ctx context.Context, tenant pdid.Id, b []byte) (*pdpb.Asset, error) {
	up, _, err := s.assets.Upload(ctx, tenant, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	up.SetName(portraitName)
	up.SetMediaType(portraitType)

	return s.assets.Claim(ctx, tenant, up)
}

// errNoFiles is a stack built with no store, which no plane `cmd` builds is.
var errNoFiles = status.Error(codes.FailedPrecondition, "this server keeps no files, so it keeps no pictures")

// portrayed is whether the row refers to a picture of roster's.
func portrayed(v *app.Holder) bool {
	return v.GetPortraitSmall().HasRef() || v.GetPortraitLarge().HasRef()
}

// unrendered is the answer for an image no portrait was made of.
//
// Two answers, because there are two reasons. An image roster will not keep --
// not a picture, or larger than one may be -- is the request's fault, and a
// front door reads that code to keep the URL alone (`arrives/fill.go`). A call
// that ended while it waited its turn to be rendered ([portrait.AtOnce]) said
// nothing wrong: it is answered as any call that ran out of time is, and the
// same image is taken the next time it is sent.
func unrendered(err error) error {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return status.Errorf(status.FromContextError(err).Code(), "image: %s", err)
	}

	return status.Errorf(codes.InvalidArgument, "image: %s", err)
}

// none is a portrait taken away: an asset that names no file, written as that
// rather than as nothing.
//
// Nothing would be right for the row and wrong for every page showing it. A
// page's store reads a field that is absent from an answer as a field that
// was not selected, and keeps what it had -- so a portrait cleared to nothing
// goes on being drawn by the page that cleared it. An empty one is a value, and
// replaces the old.
func none() *pdpb.Asset { return &pdpb.Asset{} }

// Portrait answers somebody's picture at one of its two sizes.
//
// The person is read through the layer below as the caller, as `Get` reads
// them, so the wall decides who is there to be asked about exactly as it does
// for `Get`; and the policy asked of this method, before this runs, decides
// whether the caller sees faces at all (`holder_svc.ext.proto`). Then the
// file is read out of the person's tenant in this plane's store.
func (s coreHolder) Portrait(ctx context.Context, req *app.HolderPortraitRequest) (*app.HolderPortraitResponse, error) {
	large := req.GetSize() == app.PortraitSize_PORTRAIT_SIZE_LARGE
	sel := app.HolderSelect_builder{Tenant: app.TenantSelect_builder{}.Build()}
	if large {
		sel.PortraitLarge = z.Ptr(true)
	} else {
		sel.PortraitSmall = z.Ptr(true)
	}
	v, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{Ref: req.GetRef(), Select: sel.Build()}.Build())
	if err != nil {
		return nil, err
	}

	held := v.GetPortraitSmall()
	if large {
		held = v.GetPortraitLarge()
	}
	if !held.HasRef() {
		return nil, status.Error(codes.NotFound, "they have no picture")
	}
	if s.assets == nil {
		return nil, errNoFiles
	}
	tenant, err := pdid.From(v.GetTenant().GetId())
	if err != nil {
		return nil, err
	}
	who, err := pdid.From(v.GetId())
	if err != nil {
		return nil, err
	}
	digest := held.GetRef().GetDigest()
	said := []any{slog.String("holder", who.String()), slog.String("digest", digest)}

	f, size, _, err := s.assets.Open(ctx, tenant, digest)
	if status.Code(err) == codes.NotFound {
		// The row refers to a file the store does not have: a database
		// restored without its files, or a pass that took what it should not
		// have. Nothing the caller can mend, and something an operator should
		// hear of.
		log.From(ctx).WarnContext(ctx, "portrait: the row refers to a file the store does not have", said...)

		return nil, status.Error(codes.NotFound, "they have no picture")
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	if size > MaxPortraitFile {
		log.From(ctx).ErrorContext(ctx, "portrait: the file is larger than any picture roster renders, and is not answered",
			append(said, slog.Int64("size", size))...)

		return nil, status.Error(codes.Internal, "the picture could not be read")
	}

	b, err := io.ReadAll(io.LimitReader(f, MaxPortraitFile+1))
	if err == nil && int64(len(b)) != size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		log.From(ctx).ErrorContext(ctx, "portrait: the file could not be read", append(said, slog.Any("err", err))...)

		return nil, status.Error(codes.Internal, "the picture could not be read")
	}

	// On the access record, said here because nothing else can see it: the
	// record reads whose data an answer carried off the fields the schema
	// declares personal, and a picture comes back as bytes in a message that
	// declares none. It is the person's face, answered to whoever asked, so
	// it is a read of them, as `Get`'s answer of the same row would be.
	access.Saw(ctx, access.Subject{Id: who, Tenant: tenant})

	return app.HolderPortraitResponse_builder{Image: b, MediaType: portraitType, Digest: digest}.Build(), nil
}
