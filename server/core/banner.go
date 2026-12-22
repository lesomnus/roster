package core

import (
	"context"
	"io"
	"log/slog"
	"slices"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

// A holder's banner (`Holder.banner`): a second picture, a wide one, kept as
// an edit (`edit.go`) whose one variant is a file in this plane's store, which
// the row refers to by digest.
//
// Built as the portrait is (`portrait.go`), and sharing what the portrait's
// two methods share: the file uploaded and claimed for the row's tenant
// ([coreHolder.file]), the files a write replaced let go once it is done
// ([coreHolder.letGo]), and those a refused write claimed let go at once
// ([coreHolder.unwritten]). The banner is a picture of its own: what writes
// it touches neither the portrait nor `profile.picture`, and what writes those
// leaves it as it was.

// What a banner's variant is called on the row: a [portrait.WebP], or the
// one variant of an SVG.
const (
	bannerName    = "banner.webp"
	bannerSVGName = "banner.svg"
)

// bannerTypes is what a banner's variant may be, by the type the row says:
// what roster writes, and the PNG or the JPEG an earlier build wrote
// (`edit.go`). [coreHolder.Banner] answers nothing else.
var bannerTypes = []string{portrait.WebP, portrait.SVGType, "image/png", "image/jpeg"}

// ChangeBanner keeps an image as somebody's banner, rendered, renders a new
// crop of the original they have, or takes their banner away (`edit.go` says
// which, by what is sent); `holder_svc.ext.proto` says why it is a method of
// its own.
//
// The caller's version is the one written under, as `Portray` takes it.
func (s coreHolder) ChangeBanner(ctx context.Context, req *app.HolderChangeBannerRequest) (*app.Holder, error) {
	crop, err := cropOf(req.HasCrop(), req.GetCrop())
	if err != nil {
		return nil, err
	}
	v, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.HolderSelect_builder{
			Tenant: app.TenantSelect_builder{}.Build(),
			Labels: z.Ptr(true),
			Banner: z.Ptr(true),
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
		rendered, err := portrait.RenderBannerCrop(ctx, req.GetImage(), crop)
		if err != nil {
			return nil, unrendered(err)
		}
		if e, err = s.bannerEdit(ctx, v, rendered, nil); err != nil {
			return nil, err
		}
	case req.HasCrop():
		b, had, err := s.originalOf(ctx, v, ofBanner, v.GetBanner())
		if err != nil {
			return nil, err
		}
		rendered, err := portrait.RenderBannerKept(ctx, b, crop)
		if err != nil {
			return nil, rerendered(ctx, v, ofBanner, err)
		}
		if e, err = s.bannerEdit(ctx, v, rendered, had); err != nil {
			return nil, err
		}
	default:
		e = takenAway()
	}
	patch.Banner = e.image

	out, err := versioned(s.HolderServiceServer.Patch(ctx, patch.Build()))
	if err != nil {
		s.unwritten(ctx, v, ofBanner, e.claimed...)
		return nil, err
	}
	s.letGo(ctx, v, ofBanner, filesOf(v.GetBanner()), filesOf(patch.Banner)...)

	return out, nil
}

// Banner answers somebody's banner, its first variant, as
// [coreHolder.Portrait] answers their picture: the person read through the layer below as the caller, as `Get`
// reads them, and the file read out of their tenant in this plane's store.
func (s coreHolder) Banner(ctx context.Context, req *app.HolderBannerRequest) (*app.HolderBannerResponse, error) {
	v, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{
		Ref: req.GetRef(),
		Select: app.HolderSelect_builder{
			Tenant: app.TenantSelect_builder{}.Build(),
			Banner: z.Ptr(true),
		}.Build(),
	}.Build())
	if err != nil {
		return nil, err
	}

	var held *pdpb.Asset
	if vs := v.GetBanner().GetVariants(); len(vs) > 0 {
		held = vs[0].GetFile()
	}
	if !held.HasRef() {
		return nil, status.Error(codes.NotFound, "they have no banner")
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
	if !slices.Contains(bannerTypes, kind) {
		log.From(ctx).ErrorContext(ctx, "banner: the row says the file is of a type roster does not write, and it is not answered",
			append(said, slog.String("media_type", kind))...)

		return nil, status.Error(codes.Internal, "the banner could not be read")
	}

	f, size, _, err := s.assets.Open(ctx, tenant, digest)
	if status.Code(err) == codes.NotFound {
		// As a portrait's: a database restored without its files, or an
		// erase that took what it should not have.
		log.From(ctx).WarnContext(ctx, "banner: the row refers to a file the store does not have", said...)

		return nil, status.Error(codes.NotFound, "they have no banner")
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	if size > portrait.MaxBytes {
		log.From(ctx).ErrorContext(ctx, "banner: the file is larger than any banner roster renders, and is not answered",
			append(said, slog.Int64("size", size))...)

		return nil, status.Error(codes.Internal, "the banner could not be read")
	}

	b, err := io.ReadAll(io.LimitReader(f, portrait.MaxBytes+1))
	if err == nil && int64(len(b)) != size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		log.From(ctx).ErrorContext(ctx, "banner: the file could not be read", append(said, slog.Any("err", err))...)

		return nil, status.Error(codes.Internal, "the banner could not be read")
	}

	// On the access record, for the portrait's reason: the bytes come back in
	// a message that declares nothing personal, and they are a picture the
	// person chose of themselves, answered to whoever asked.
	access.Saw(ctx, access.Subject{Id: who, Tenant: tenant})

	return app.HolderBannerResponse_builder{Image: b, MediaType: kind, Digest: digest}.Build(), nil
}
