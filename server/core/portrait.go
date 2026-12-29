package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

// A picture of somebody, in both of its forms.
//
// `profile.picture` says where a picture is, and the portrait is roster's copy
// of one (`Holder.portrait`, an edit: `edit.go`), at the two sizes a screen
// draws (`server/portrait`), each a file in this plane's store that the row
// refers to by digest. What is here keeps the
// two describing **one** picture, and keeps the copy roster's own: nothing a
// caller sends is stored as a portrait, so what a row refers to is what
// roster rendered and not what somebody chose to send.
//
// # Where the files go
//
// Into the store of the plane the row is in, under the row's tenant: each is
// uploaded and then claimed for that tenant (payday's `docs/guide/files.md`
// § 5, a write that does not pass the gate), and the row is written with what
// the claims answered.
//
// # Where they go from
//
// Here as well. Nothing in payday removes a file nothing refers to (payday#447
// took its files' pass out), so the write that replaces a picture or takes it
// away is what erases the files the row referred to before it and does not
// after: [coreHolder.letGo], once the write is done, through the call
// forgetting somebody makes (`pd.AssetErase`), which passes over a digest any
// row of the tenant still refers to -- two people given one image refer to
// one file, and one of them choosing another leaves the other's. After the
// write and never before or instead: a write refused erases nothing, and an
// erase that fails does not fail the write, since the row is what the person
// chose either way. And a write that fails after it claimed its files lets
// those go the same way ([coreHolder.unwritten]): a picture nobody chose,
// which nothing else would take; a digest a row refers to stays, so a refused
// write of the picture the row already has erases nothing. What either
// leaves is said at ERROR with the tenant and the digests, because nothing
// else will take them. Forgetting somebody erases theirs (`server/forget`).

// maxDisplayName is the longest name [coreHolder.Fill] writes. A directory's
// display name is a person's name, and one longer than this is not one -- it is
// left out rather than cut, because a name cut short is a wrong name.
const maxDisplayName = 256

// What a portrait's variant is called on the row: a [portrait.WebP], or the
// one variant of an SVG.
const (
	portraitName    = "portrait.webp"
	portraitSVGName = "portrait.svg"
)

// portraitTypes is what a portrait's variant may be, by the type the row
// says: what roster writes, and the JPEG an earlier build wrote (`edit.go`).
// [coreHolder.Portrait] answers nothing else.
var portraitTypes = []string{portrait.WebP, portrait.SVGType, "image/jpeg"}

// Add refuses a picture URL roster would not hand a page.
//
// The URL is held to the rule `Update` holds a changed one to, since a new
// row's is new. A portrait is not taken from an `Add`: its field is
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
	if req.HasProfilePending() {
		return nil, status.Error(codes.InvalidArgument, "profile_pending is set by the server")
	}
	if req.HasProfileProvider() {
		return nil, status.Error(codes.InvalidArgument, "profile_provider: use ProfileProviderService/Choose")
	}
	if err := validWindow(req.GetDateStarted(), req.GetDateExpired()); err != nil {
		return nil, err
	}
	if err := portrait.CheckURL(req.GetProfile().GetPicture()); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "profile.picture: %s", err)
	}

	q := proto.CloneOf(req)
	labels := q.GetLabels()
	q.SetProfilePending(labels[app.LabelDeclared] == "" && labels[app.LabelApp] == "")
	return s.HolderServiceServer.Add(ctx, q)
}

// Fill is the only write a front door needs for an initial display profile.
// The flag and any blanks we can fill are written with one version check.
// Deleted fields stay deleted, even if the holder uses a different connection.
// A URL and an uploaded portrait both count as an existing picture.
func (s coreHolder) Fill(ctx context.Context, req *app.HolderFillRequest) (*app.HolderFillResponse, error) {
	v, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.HolderSelect_builder{
			Tenant:         app.TenantSelect_builder{}.Build(),
			Labels:         z.Ptr(true),
			ProfilePending: z.Ptr(true),
			DateDisabled:   z.Ptr(true),
			DateStarted:    z.Ptr(true),
			DateExpired:    z.Ptr(true),
			Profile:        z.Ptr(true),
			Portrait:       z.Ptr(true),
			DateUpdated:    z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if err := s.mayWriteDeclared(ctx, "ref", v.GetLabels()); err != nil {
		return nil, err
	}

	if !v.GetProfilePending() || v.NoPerson() || v.HasDateDisabled() || !v.InWindow(time.Now()) {
		return app.HolderFillResponse_builder{Initialized: true}.Build(), nil
	}

	pictureless := v.GetProfile().GetPicture() == "" && !portrayed(v)
	if req.GetCheckOnly() {
		return app.HolderFillResponse_builder{
			Nameless:    v.GetProfile().GetDisplayName() == "",
			Pictureless: pictureless,
		}.Build(), nil
	}

	p := &app.Profile{}
	if v.HasProfile() {
		p = proto.Clone(v.GetProfile()).(*app.Profile)
	}
	patch := app.HolderPatchRequest_builder{
		Ref: v.Ref(), DateUpdated: v.GetDateUpdated(), ProfilePending: z.Ptr(false),
	}
	var edit *edited

	if name := strings.TrimSpace(req.GetDisplayName()); name != "" && p.GetDisplayName() == "" &&
		utf8.RuneCountInString(name) <= maxDisplayName {
		p.SetDisplayName(name)
		patch.Profile = p
	}

	if pictureless {
		// Checked before anything is written, so a refusal writes no half: a
		// name filled and a picture refused would be a call that did
		// something and answered that it did not.
		where := req.GetPicture()
		if err := portrait.CheckURL(where); err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "picture: %s", err)
		}
		if len(req.GetImage()) > 0 {
			// Kept as `Portray` keeps an image with no crop: its original
			// with it.
			rendered, err := portrait.Render(ctx, req.GetImage())
			if err != nil {
				return nil, unrendered(err)
			}
			e, err := s.portraitEdit(ctx, v, rendered, nil)
			if err != nil {
				return nil, err
			}
			edit = e
			patch.Portrait = e.image
		}
		if where != "" {
			p.SetPicture(where)
			patch.Profile = p
		}
	}

	if _, err := s.HolderServiceServer.Patch(ctx, patch.Build()); err != nil {
		if edit != nil {
			s.unwritten(ctx, v, ofPortrait, edit.claimed...)
		}
		return nil, err
	}
	// Written only for somebody with no picture, so nothing is let go
	// today; asked all the same, as every write of a portrait is.
	if edit != nil {
		s.letGo(ctx, v, ofPortrait, portraitOf(v), filesOf(edit.image)...)
	}

	return app.HolderFillResponse_builder{Initialized: true}.Build(), nil
}

// Portray keeps an image as somebody's picture, rendered, renders a new crop
// of the original they have, or takes their picture away (`edit.go` says
// which, by what is sent); either way the profile's URL goes, for the reason
// `holder_svc.ext.proto` gives.
//
// The caller's version is the one written under, as `Update` takes it: this
// replaces a value the caller saw, and the profile it rewrites may have moved
// since.
func (s coreHolder) Portray(ctx context.Context, req *app.HolderPortrayRequest) (*app.Holder, error) {
	crop, err := cropOf(req.HasCrop(), req.GetCrop())
	if err != nil {
		return nil, err
	}
	v, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.HolderSelect_builder{
			Tenant:   app.TenantSelect_builder{}.Build(),
			Labels:   z.Ptr(true),
			Profile:  z.Ptr(true),
			Portrait: z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}
	if err := s.mayWriteDeclared(ctx, "ref", v.GetLabels()); err != nil {
		return nil, err
	}

	// Written under the caller's version, so a write that lands is one on
	// the row as `v` read it, and what it referred to is what `v` says.
	patch := app.HolderPatchRequest_builder{Ref: req.GetRef(), DateUpdated: req.GetDateUpdated()}
	var e *edited
	switch {
	case len(req.GetImage()) > 0:
		rendered, err := portrait.RenderCrop(ctx, req.GetImage(), crop)
		if err != nil {
			return nil, unrendered(err)
		}
		if e, err = s.portraitEdit(ctx, v, rendered, nil); err != nil {
			return nil, err
		}
	case req.HasCrop():
		b, had, err := s.originalOf(ctx, v, ofPortrait, v.GetPortrait())
		if err != nil {
			return nil, err
		}
		rendered, err := portrait.RenderKept(ctx, b, crop)
		if err != nil {
			return nil, rerendered(ctx, v, ofPortrait, err)
		}
		if e, err = s.portraitEdit(ctx, v, rendered, had); err != nil {
			return nil, err
		}
	default:
		e = takenAway()
	}
	patch.Portrait = e.image
	if v.GetProfile().GetPicture() != "" {
		p := proto.Clone(v.GetProfile()).(*app.Profile)
		p.SetPicture("")
		patch.Profile = p
	}

	out, err := versioned(s.HolderServiceServer.Patch(ctx, patch.Build()))
	if err != nil {
		s.unwritten(ctx, v, ofPortrait, e.claimed...)
		return nil, err
	}
	s.letGo(ctx, v, ofPortrait, portraitOf(v), filesOf(patch.Portrait)...)

	return out, nil
}

// picture is which of a holder's two pictures a file is of: what a log line
// about it begins with.
type picture string

const (
	ofPortrait picture = "portrait"
	ofBanner   picture = "banner"
)

// portraitOf is the files of the portrait `v` refers to: its original and
// its variants.
func portraitOf(v *app.Holder) []*pdpb.Asset {
	return filesOf(v.GetPortrait())
}

// letGo erases the files `was` referred to, `had`, that the row, written with
// `now`, refers to no more: once the write is done, and only then. A digest
// another row of the tenant refers to, or another field of this one, is passed
// over (`pd.AssetErase`).
//
// Nothing it meets fails the write that came before it, which stands: the
// person's picture is what they chose whether or not the old files went.
func (s coreHolder) letGo(ctx context.Context, was *app.Holder, of picture, had []*pdpb.Asset, now ...*pdpb.Asset) {
	kept := digests(now...)
	gone := []string{}
	for _, d := range digests(had...) {
		if !slices.Contains(kept, d) {
			gone = append(gone, d)
		}
	}

	s.drop(ctx, was, of, gone, "the files of a picture replaced or taken away")
}

// unwritten erases the files a write claimed, `claimed`, and then did not
// write onto the row of `v`: a picture nobody has, which nothing else would
// take. A digest a row refers to is passed over, so a refused write of the
// picture the row already has erases nothing, and the picture the row has is
// untouched whatever the write was.
func (s coreHolder) unwritten(ctx context.Context, v *app.Holder, of picture, claimed ...*pdpb.Asset) {
	s.drop(ctx, v, of, digests(claimed...), "the files of a picture a write claimed and did not write")
}

// drop is [coreHolder.letGo] and [coreHolder.unwritten]'s erase of `gone` in
// the tenant of `v`. It is not cut short by the caller hanging up once the
// call is answered, and a failure is said, with the tenant and the digests
// left, at ERROR -- `of` and `what` name them -- since nothing takes them
// later.
func (s coreHolder) drop(ctx context.Context, v *app.Holder, of picture, gone []string, what string) {
	if len(gone) == 0 {
		return
	}

	tenant, err := pdid.From(v.GetTenant().GetId())
	switch {
	case err != nil:
	case s.erase == nil:
		err = errNoFiles
	case s.tx != nil:
		// Inside a transaction somebody else opened, the write is not done
		// until they commit, and a rollback would bring back a row whose
		// files were gone. No verb that writes a picture is called in one.
		err = errors.New("the write is inside a transaction this layer did not open, and is not done until it commits")
	}
	var erased []string
	if err == nil {
		erased, err = s.erase(context.WithoutCancel(ctx), tenant, gone)
	}
	if err != nil {
		left := slices.DeleteFunc(slices.Clone(gone), func(d string) bool { return slices.Contains(erased, d) })
		log.From(ctx).ErrorContext(ctx, string(of)+": "+what+" are left in the store, and nothing takes them",
			slog.String("tenant", tenant.String()), slog.Any("digests", left), slog.Any("err", err))
	}
}

// digests is the files `as` refer to, each once.
func digests(as ...*pdpb.Asset) []string {
	out := []string{}
	for _, a := range as {
		if d := a.GetRef().GetDigest(); d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}

	return out
}

// file is one rendering of a picture uploaded and claimed for `tenant` -- the
// row's, which is not always the caller's -- named `name` and of the type
// `kind` on the row: as payday's guide says a write the gate does not see
// claims its own (`docs/guide/files.md` § 5).
//
// Uploaded and then claimed, and not `embedded`: a 512 may pass what a call
// is let carry inline (`assets.max_embedded_size`), and the upload's limit is
// the one that is the store's.
func (s coreHolder) file(ctx context.Context, tenant pdid.Id, b []byte, name, kind string) (*pdpb.Asset, error) {
	up, _, err := s.assets.Upload(ctx, tenant, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	up.SetName(name)
	up.SetMediaType(kind)

	return s.assets.Claim(ctx, tenant, up)
}

// errNoFiles is a stack built with no store, which no plane `cmd` builds is.
var errNoFiles = status.Error(codes.FailedPrecondition, "this server keeps no files, so it keeps no pictures")

// portrayed is whether the row refers to a picture of roster's: a variant.
func portrayed(v *app.Holder) bool {
	return len(v.GetPortrait().GetVariants()) > 0
}

// unrendered is the answer for an image no portrait was made of.
//
// Two answers, because there are two reasons. An image roster will not keep --
// not a picture, or larger than one may be -- is the request's fault, and a
// front door reads that code to keep the URL alone (`arrives/fill.go`). A call
// that ended while it waited its turn to be rendered ([portrait.AtOnce]) said
// nothing wrong: it is answered as any call that ran out of time is, and the
// same image is taken the next time it is sent.
//
// And a crop that makes no rectangle is the request's fault too, at the field
// of it that is wrong (`crop.left`, ...).
//
// An SVG refused says everything it found, each at `image`: one violation a
// finding, reading as the finding does in [portrait.SVGError] (`line 3: a
// <script> element, which runs`), and where there were more than were said,
// a last one counting them.
func unrendered(err error) error {
	if ce := (*portrait.CropError)(nil); errors.As(err, &ce) {
		return pderr.Invalidf(ce.Field, "%s", ce.Why)
	}
	if se := (*portrait.SVGError)(nil); errors.As(err, &se) {
		vs := make([]pderr.Violation, 0, len(se.Findings)+1)
		for _, f := range se.Findings {
			why := f.What
			if f.Line > 0 {
				why = fmt.Sprintf("line %d: %s", f.Line, f.What)
			}
			vs = append(vs, pderr.Violation{Field: "image", Why: why})
		}
		if se.More > 0 {
			vs = append(vs, pderr.Violation{Field: "image", Why: fmt.Sprintf("and %d more", se.More)})
		}

		return pderr.Invalid(vs...)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return status.Errorf(status.FromContextError(err).Code(), "image: %s", err)
	}

	return status.Errorf(codes.InvalidArgument, "image: %s", err)
}

// Portrait answers somebody's picture at one of its two sizes: the last
// variant for `PORTRAIT_SIZE_LARGE`, the first for anything else, which is
// the one variant of a picture smaller than the small size.
//
// The person is read through the layer below as the caller, as `Get` reads
// them, so the wall decides who is there to be asked about exactly as it does
// for `Get`; and the policy asked of this method, before this runs, decides
// whether the caller sees faces at all (`holder_svc.ext.proto`). Then the
// file is read out of the person's tenant in this plane's store.
func (s coreHolder) Portrait(ctx context.Context, req *app.HolderPortraitRequest) (*app.HolderPortraitResponse, error) {
	v, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.HolderSelect_builder{
			Tenant:   app.TenantSelect_builder{}.Build(),
			Portrait: z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	vs := v.GetPortrait().GetVariants()
	var held *pdpb.Asset
	if len(vs) > 0 {
		held = vs[0].GetFile()
		if req.GetSize() == app.PortraitSize_PORTRAIT_SIZE_LARGE {
			held = vs[len(vs)-1].GetFile()
		}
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

	// What the row says the file is, which is one of those roster writes or
	// wrote; anything else is not a file roster wrote, and is not answered.
	kind := held.GetMediaType()
	if !slices.Contains(portraitTypes, kind) {
		log.From(ctx).ErrorContext(ctx, "portrait: the row says the file is of a type roster does not write, and it is not answered",
			append(said, slog.String("media_type", kind))...)

		return nil, status.Error(codes.Internal, "the picture could not be read")
	}

	f, size, _, err := s.assets.Open(ctx, tenant, digest)
	if status.Code(err) == codes.NotFound {
		// The row refers to a file the store does not have: a database
		// restored without its files, or an erase that took what it should
		// not have. Nothing the caller can mend, and something an operator should
		// hear of.
		log.From(ctx).WarnContext(ctx, "portrait: the row refers to a file the store does not have", said...)

		return nil, status.Error(codes.NotFound, "they have no picture")
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	if size > portrait.MaxBytes {
		log.From(ctx).ErrorContext(ctx, "portrait: the file is larger than any picture roster renders, and is not answered",
			append(said, slog.Int64("size", size))...)

		return nil, status.Error(codes.Internal, "the picture could not be read")
	}

	b, err := io.ReadAll(io.LimitReader(f, portrait.MaxBytes+1))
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

	return app.HolderPortraitResponse_builder{Image: b, MediaType: kind, Digest: digest}.Build(), nil
}
