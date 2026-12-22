package core

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/z"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/access"
	"github.com/lesomnus/payday/asset"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/portrait"
)

// A holder's two pictures as edits that can be made again (#780):
// `Holder.portrait` and `banner`, each a `payday.EditableImage` -- the
// original roster was handed, the crop it rendered of it, and the files it
// rendered. `Portrait` and `Banner` answer the variants; `Original` the
// original.
//
// # The four ways a write goes
//
// `Portray` and `ChangeBanner` are sent an image, a crop, both, or neither:
//
//   - an image, with no crop or one of zeros: kept as it was before, and its
//     original with it; the portrait's crop the centred square, the banner
//     whole;
//   - an image and a crop: the same, of that crop;
//   - a crop and no image, even one of zeros: a new crop of the original
//     the row already has, read from the store and rendered again
//     ([portrait.RenderKept]); the original is written back as it was, the
//     same `payday.Asset`, and nothing is uploaded for it. Refused where the
//     row has no original, saying to send the image;
//   - neither: the picture is taken away, the field written as an empty
//     `payday.EditableImage` rather than as nothing: a page's store reads a
//     field absent from an answer as one that was not selected, and would
//     go on drawing the picture it had.
//
// Every file is uploaded and claimed by this layer for the row's tenant
// ([coreHolder.file]), as a picture's always were: payday claims the files of
// a field that holds them on a write that passes its gate, and these fields
// are stamped, so no write of them does. What the row referred to and no
// longer does is erased once the write is done ([coreHolder.letGo]) -- an
// original a new crop keeps is still referred to, and stays -- and what a write that failed claimed is erased
// ([coreHolder.unwritten]), which is never an original the row already had.
//
// # What each file is
//
// The original is the file handed over less what is not the image
// (`server/portrait`'s `strip.go`), of the type it came as, and every
// variant is a WebP (#783). An SVG is the one other kind: its original is
// what roster understood of it, written again, and its one variant an SVG
// too, of the crop (`server/portrait`'s `svg.go`); where the variant is the
// original's own bytes the two are one file, as any two equal files a write
// uploads are. A row an earlier build wrote -- JPEG variants, a
// banner's PNG, an original encoded again as a PNG or a JPEG -- is answered
// as what it is, by the type the row says, and nothing of it is rewritten; a
// new crop of such an original renders WebP from it and writes the original
// back as it was. A type that is on no list below is not a file roster
// wrote: said at ERROR and answered `Internal`.
//
// And whatever it is, a file is answered only within [portrait.MaxBytes],
// which no file roster writes passes: an original is never heavier than the
// image it was made from, and the heaviest variant is well within it.

// What an original's file is called on the row, by what it is: every type
// `Original` answers.
var originalNames = map[string]string{
	"image/jpeg":     "original.jpg",
	"image/png":      "original.png",
	"image/gif":      "original.gif",
	portrait.WebP:    "original.webp",
	portrait.SVGType: "original.svg",
}

// errNoOriginal is a new crop asked of a picture with no original to crop.
var errNoOriginal = status.Error(codes.FailedPrecondition, "image: there is no original of it to crop: send the image")

// cropOf is the crop a write of a picture was sent, checked: nil where none
// was, and refused at its field where it makes no rectangle -- before any
// image is read or any file opened.
func cropOf(has bool, c *pdpb.ImageCrop) (*pdpb.ImageCrop, error) {
	if !has {
		return nil, nil
	}
	if err := portrait.CheckCrop(c); err != nil {
		return nil, unrendered(err)
	}

	return c, nil
}

// edited is what a write of a picture writes, and what it uploaded to do so.
type edited struct {
	// image is the field's value.
	image *pdpb.EditableImage

	// claimed is every file this write uploaded and claimed: what a write
	// that fails lets go of. Never the original a new crop keeps.
	claimed []*pdpb.Asset
}

// uploads is the files one write of a picture uploads, each once: where two
// of what it renders are the same bytes -- an original small enough to be
// its own variant -- they are one file, as the portrait's two sizes are, and
// each place on the row names it as what it is there.
type uploads struct {
	s      coreHolder
	v      *app.Holder
	of     picture
	tenant pdid.Id
	done   []upload
	out    *edited
}

type upload struct {
	b []byte
	a *pdpb.Asset
}

// put is `b` uploaded and claimed, or the file already uploaded of the same
// bytes, named `name` and of the type `kind` where the row refers to it here.
func (u *uploads) put(ctx context.Context, b []byte, name, kind string) (*pdpb.Asset, error) {
	for _, d := range u.done {
		if bytes.Equal(d.b, b) {
			a := proto.Clone(d.a).(*pdpb.Asset)
			a.SetName(name)
			a.SetMediaType(kind)
			return a, nil
		}
	}

	a, err := u.s.file(ctx, u.tenant, b, name, kind)
	if err != nil {
		// What it claimed so far, the write will not be made with.
		u.s.unwritten(ctx, u.v, u.of, u.out.claimed...)
		return nil, err
	}
	u.done = append(u.done, upload{b, a})
	u.out.claimed = append(u.out.claimed, a)

	return a, nil
}

// begin is the uploads of one write of a picture of `v`.
func (s coreHolder) begin(v *app.Holder, of picture) (*uploads, error) {
	if s.assets == nil {
		return nil, errNoFiles
	}
	tenant, err := pdid.From(v.GetTenant().GetId())
	if err != nil {
		return nil, err
	}

	return &uploads{s: s, v: v, of: of, tenant: tenant, out: &edited{}}, nil
}

// imageOf is one file of a picture and its size, as the field keeps it.
func imageOf(a *pdpb.Asset, w, h int) *pdpb.Image {
	return pdpb.Image_builder{File: a, Width: uint32(w), Height: uint32(h)}.Build()
}

// kept is the original a write writes: the one `o` is, uploaded, or, where a
// new crop was rendered of the one the row has, `had` as it was.
func (u *uploads) kept(ctx context.Context, o portrait.Original, had *pdpb.Image) (*pdpb.Image, error) {
	if had != nil {
		return proto.Clone(had).(*pdpb.Image), nil
	}
	a, err := u.put(ctx, o.Image, originalNames[o.MediaType], o.MediaType)
	if err != nil {
		return nil, err
	}

	return imageOf(a, o.Width, o.Height), nil
}

// portraitEdit uploads what `p` rendered of `v`'s portrait and answers what
// the row is to be written with. `had` is the original a new crop was
// rendered of, kept as it is; nil uploads `p.Original`.
//
// Each uploaded and claimed by [coreHolder.file]. Where the two
// sizes are one image they are one file, and one variant.
func (s coreHolder) portraitEdit(ctx context.Context, v *app.Holder, p portrait.Portrait, had *pdpb.Image) (*edited, error) {
	u, err := s.begin(v, ofPortrait)
	if err != nil {
		return nil, err
	}
	original, err := u.kept(ctx, p.Original, had)
	if err != nil {
		return nil, err
	}

	sizes := []portrait.Rendition{p.Small}
	if !bytes.Equal(p.Small.Image, p.Large.Image) {
		sizes = append(sizes, p.Large)
	}
	var variants []*pdpb.Image
	name := portraitName
	if p.MediaType == portrait.SVGType {
		name = portraitSVGName
	}
	for _, r := range sizes {
		a, err := u.put(ctx, r.Image, name, p.MediaType)
		if err != nil {
			return nil, err
		}
		variants = append(variants, imageOf(a, r.Side, r.Side))
	}
	u.out.image = pdpb.EditableImage_builder{Original: original, Crop: p.Crop, Variants: variants}.Build()

	return u.out, nil
}

// bannerEdit is [coreHolder.portraitEdit] for a banner: one variant.
func (s coreHolder) bannerEdit(ctx context.Context, v *app.Holder, b portrait.Banner, had *pdpb.Image) (*edited, error) {
	u, err := s.begin(v, ofBanner)
	if err != nil {
		return nil, err
	}
	original, err := u.kept(ctx, b.Original, had)
	if err != nil {
		return nil, err
	}
	name := bannerName
	if b.MediaType == portrait.SVGType {
		name = bannerSVGName
	}
	a, err := u.put(ctx, b.Image, name, b.MediaType)
	if err != nil {
		return nil, err
	}
	u.out.image = pdpb.EditableImage_builder{Original: original, Crop: b.Crop, Variants: []*pdpb.Image{imageOf(a, b.Width, b.Height)}}.Build()

	return u.out, nil
}

// takenAway is a picture taken away: an empty `payday.EditableImage`, not
// nothing (the comment at the head of this file says why).
func takenAway() *edited {
	return &edited{image: &pdpb.EditableImage{}}
}

// filesOf is every file the fields `ms` refer to: an asset, or each inside
// an edit (`asset.Within`).
func filesOf(ms ...proto.Message) []*pdpb.Asset {
	out := []*pdpb.Asset{}
	for _, m := range ms {
		for a := range asset.Within(m) {
			out = append(out, a)
		}
	}

	return out
}

// originalOf reads the original `held` of `v`'s picture `of` out of the
// store, for a new crop: [errNoOriginal] where there is none to read, or the
// store has lost it, which the log says at WARN.
func (s coreHolder) originalOf(ctx context.Context, v *app.Holder, of picture, held *pdpb.EditableImage) ([]byte, *pdpb.Image, error) {
	o := held.GetOriginal()
	if !o.GetFile().HasRef() {
		return nil, nil, errNoOriginal
	}
	b, err := s.read(ctx, v, of, o.GetFile())
	if errors.Is(err, errGone) {
		return nil, nil, errNoOriginal
	}
	if err != nil {
		return nil, nil, err
	}

	return b, o, nil
}

// errGone is a file the row refers to and the store does not have.
var errGone = errors.New("the store does not have the file")

// read is the original `held` of `v`, whose picture `of` it is, read whole
// out of their tenant in this plane's store, within [portrait.MaxBytes]:
// [errGone], said at WARN, where the store does not have it -- a database
// restored without its files, or an erase that took what it should not have
// -- and `Internal`, said at ERROR, where it is larger than any original
// roster keeps or cannot be read.
func (s coreHolder) read(ctx context.Context, v *app.Holder, of picture, held *pdpb.Asset) ([]byte, error) {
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
		log.From(ctx).WarnContext(ctx, string(of)+": the row refers to an original the store does not have", said...)

		return nil, errGone
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	if size > portrait.MaxBytes {
		log.From(ctx).ErrorContext(ctx, string(of)+": the original is larger than any roster keeps, and is not read",
			append(said, slog.Int64("size", size))...)

		return nil, status.Error(codes.Internal, "the original could not be read")
	}

	b, err := io.ReadAll(io.LimitReader(f, portrait.MaxBytes+1))
	if err == nil && int64(len(b)) != size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		log.From(ctx).ErrorContext(ctx, string(of)+": the original could not be read", append(said, slog.Any("err", err))...)

		return nil, status.Error(codes.Internal, "the original could not be read")
	}

	return b, nil
}

// rerendered is the answer for a new crop of an original kept that was not
// rendered: the crop's fault, or the call's ending, as [unrendered] says; or
// an original the store holds that is not one -- nothing the caller sent --
// said at ERROR and answered `Internal`.
func rerendered(ctx context.Context, v *app.Holder, of picture, err error) error {
	if errors.Is(err, portrait.ErrCrop) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return unrendered(err)
	}
	log.From(ctx).ErrorContext(ctx, string(of)+": the original kept could not be rendered again",
		slog.String("holder", pdid.Id(v.GetId()).String()), slog.Any("err", err))

	return status.Error(codes.Internal, "the original could not be read")
}

// Original answers the original of one of somebody's pictures, as
// [coreHolder.Portrait] answers their picture: the person read through the
// layer below as the caller, as `Get` reads them, with the field of that
// picture; the file read out of their tenant in this plane's store; and the
// read on the access record. `holder_svc.ext.proto` says why it is a method
// of its own.
func (s coreHolder) Original(ctx context.Context, req *app.HolderOriginalRequest) (*app.HolderOriginalResponse, error) {
	sel := app.HolderSelect_builder{Tenant: app.TenantSelect_builder{}.Build()}
	of := ofPortrait
	switch req.GetPicture() {
	case app.HolderPicture_HOLDER_PICTURE_PORTRAIT:
		sel.Portrait = z.Ptr(true)
	case app.HolderPicture_HOLDER_PICTURE_BANNER:
		sel.Banner = z.Ptr(true)
		of = ofBanner
	default:
		return nil, pderr.Invalidf("picture", "which picture: %s or %s",
			app.HolderPicture_HOLDER_PICTURE_PORTRAIT, app.HolderPicture_HOLDER_PICTURE_BANNER)
	}
	v, err := s.HolderServiceServer.Get(ctx, app.HolderGetRequest_builder{Ref: req.GetRef(), Select: sel.Build()}.Build())
	if err != nil {
		return nil, err
	}

	held := v.GetPortrait()
	if of == ofBanner {
		held = v.GetBanner()
	}
	o := held.GetOriginal()
	if !o.GetFile().HasRef() {
		return nil, status.Error(codes.NotFound, "they have no original of it")
	}

	// What the row says the file is, which is one of the four roster keeps
	// (`originalNames`); anything else is not a file roster wrote, and is not
	// answered.
	kind := o.GetFile().GetMediaType()
	if _, ok := originalNames[kind]; !ok {
		log.From(ctx).ErrorContext(ctx, string(of)+": the row says the original is of a type roster does not write, and it is not answered",
			slog.String("holder", pdid.Id(v.GetId()).String()), slog.String("media_type", kind))

		return nil, status.Error(codes.Internal, "the original could not be read")
	}

	b, err := s.read(ctx, v, of, o.GetFile())
	if errors.Is(err, errGone) {
		return nil, status.Error(codes.NotFound, "they have no original of it")
	}
	if err != nil {
		return nil, err
	}

	// On the access record, for the portrait's reason; and the more so, the
	// original being what the crop cut away as well.
	tenant, err := pdid.From(v.GetTenant().GetId())
	if err != nil {
		return nil, err
	}
	access.Saw(ctx, access.Subject{Id: pdid.Id(v.GetId()), Tenant: tenant})

	return app.HolderOriginalResponse_builder{
		Image:     b,
		MediaType: kind,
		Digest:    o.GetFile().GetRef().GetDigest(),
		Width:     o.GetWidth(),
		Height:    o.GetHeight(),
	}.Build(), nil
}
