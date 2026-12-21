package carry

import (
	"context"
	"database/sql"
	"fmt"
	"image"
	"io"
	"log/slog"
	"slices"

	// The formats roster's pictures are kept in, registered for
	// `image.DecodeConfig`.
	_ "image/jpeg"
	_ "image/png"

	"github.com/lesomnus/otx/log"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/payday/asset"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/internal/ent"
	entholder "github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/server/pd"
)

// # A picture, into an edit that can be made again
//
// A build before this one kept a holder's pictures as their files alone:
// `portrait_small` and `portrait_large`, and `banner`. This one keeps each as
// an edit (`portrait_image`, `banner_image`, #780): the original, the crop
// rendered of it, and the files rendered. A picture kept before has no
// original, and none can be made; what it has are its files. So [edits]
// carries each row whose new field is NULL and whose old fields are not into
// the new field: its `variants` the files the old fields refer to -- one
// where the two of a portrait are one digest, ascending by width -- each with
// the size its file is, read from the file's header in the store; no
// `original`, no `crop`. Old fields that refer to nothing, a picture taken
// away, are carried as an empty edit, not as nothing, so the row is not met
// again. No file is written, moved or erased.
//
// A file the store does not have, or has and whose bytes begin with no
// picture's header, is carried at a size of zero -- payday's word for not
// known -- and said at WARN with the holder, the digest and which of the two
// it was; it does not stop the migration. An error of the store's own does:
// that is the store, and the next migration is the retry.
//
// # An edit an earlier build left stale
//
// While the three old fields are there, they are what a build that does not
// know the edits writes, so where a row's edit and its old fields disagree
// the old fields are right. A deployment rolled back to such a build and
// brought forward again has rows whose picture that build replaced or took
// away, with the edit beside it still the picture before -- its original
// among it, which a new crop would bring back. So, after the NULL edits are
// filled, [staleEdits] reads every row with an edit that is not forgotten
// and compares the digests its variants refer to with those its old fields
// do; where they differ the edit is written again from the old fields as a
// NULL one is, recorded under the same act with a reason of its own, and
// then the files the edit referred to and the row no longer does -- its
// original, its variants -- are erased ([pd.AssetErase] passes over any a
// row still refers to). An erase that fails is said at ERROR and does not
// fail the migration. Where they agree nothing is written, so a row a build
// that knows the edits wrote is never touched, and a second run writes
// nothing. It is a read of every row with a picture at every migration, in
// pages of [page], and it ends with the three old fields (#780's second
// part).
//
// At every migration, and not only while the old column above is there: a
// build that knew only the old fields, run again over this one's database,
// writes them alone, and what it wrote is carried at the next. After the old
// column's carry, so a database of the build before both is carried twice in
// one migration, the old column to the old fields and the old fields to the
// edits; and where that carry writes the old fields it clears the edit beside
// them, which is then carried again from what it wrote. Run again, it finds
// nothing.
//
// The old fields are read by SQL of its own, as the old column is, so that
// the build that takes them out of the schema changes nothing here but to
// drop them; the edits are written through ent and recorded, as every write
// here is ([write]).
//
// Somebody forgotten is not carried: what they kept is cleared, not moved.
// And a row an earlier build forgot whose edits still refer to a file -- the
// earlier build knew no such fields -- has them cleared, and the files
// erased once that is written ([forgottenEdits]).

// CarriedImage is the act a picture carried into its edit is on the trail as.
const (
	CarriedImage = "roster.migrate.image"

	whyImage = "the migration carried the picture's files into the edit beside them, which keeps what a picture was made from"

	whyStale = "an earlier build changed the picture and left the edit beside it as the picture before; the migration made the edit again of the picture's files"
)

// edit is one row still to carry into its edits: its identifier and tenant as
// the driver handed them, its three old fields as they are stored, and which
// of its two edits are NULL.
type edit struct {
	id, tenant           any
	small, large, banner sql.NullString
	portrait, wide       bool
}

func edits(ctx context.Context, p Plane, out *Carried) error {
	var after any
	for {
		rows, err := nextEdits(ctx, p, after)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		after = rows[len(rows)-1].id

		for _, r := range rows {
			if err := carryEdit(ctx, p, r, out); err != nil {
				return err
			}
		}
	}
}

// nextEdits is the next rows to carry: an edit NULL beside old fields that
// are not, of somebody not forgotten.
func nextEdits(ctx context.Context, p Plane, after any) ([]edit, error) {
	q := `SELECT id, tenant_id, portrait_small, portrait_large, banner, portrait_image IS NULL, banner_image IS NULL FROM holder
WHERE ((portrait_image IS NULL AND (portrait_small IS NOT NULL OR portrait_large IS NOT NULL)) OR (banner_image IS NULL AND banner IS NOT NULL))
AND NOT (date_erased IS NOT NULL AND alias = '')`
	args := []any{}
	if after != nil {
		q += ` AND id > ` + bind(p.Dialect, 1)
		args = append(args, after)
	}
	q += fmt.Sprintf(` ORDER BY id LIMIT %d`, page)

	rs, err := p.Db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("carry: the pictures to carry into edits: %w", err)
	}
	defer rs.Close()

	var out []edit
	for rs.Next() {
		var r edit
		if err := rs.Scan(&r.id, &r.tenant, &r.small, &r.large, &r.banner, &r.portrait, &r.wide); err != nil {
			return nil, fmt.Errorf("carry: the pictures to carry into edits: %w", err)
		}
		out = append(out, r)
	}

	return out, rs.Err()
}

// carryEdit is one row.
func carryEdit(ctx context.Context, p Plane, r edit, out *Carried) error {
	who, err := idOf(r.id)
	if err != nil {
		return fmt.Errorf("carry: a holder's identifier: %w", err)
	}
	tenant, err := idOf(r.tenant)
	if err != nil {
		return fmt.Errorf("carry: %s: its tenant: %w", who, err)
	}

	var portrait, wide *pdpb.EditableImage
	if r.portrait && (r.small.Valid || r.large.Valid) {
		if portrait, err = editOf(ctx, p, who, tenant, out, r.small, r.large); err != nil {
			return err
		}
	}
	if r.wide && r.banner.Valid {
		if wide, err = editOf(ctx, p, who, tenant, out, r.banner); err != nil {
			return err
		}
	}
	if portrait == nil && wide == nil {
		return nil
	}

	if err := write(ctx, p, who, CarriedImage, whyImage, func(u *ent.HolderUpdateOne) *ent.HolderUpdateOne {
		if portrait != nil {
			u = u.SetPortraitImage(portrait)
		}
		if wide != nil {
			u = u.SetBannerImage(wide)
		}
		return u
	}); err != nil {
		return err
	}
	out.Images++

	return nil
}

// editOf is the edit the old fields `olds` of `who` make: each file they
// refer to once, as a variant of the size its file is, ascending by width.
// None is an empty edit.
func editOf(ctx context.Context, p Plane, who, tenant pdid.Id, out *Carried, olds ...sql.NullString) (*pdpb.EditableImage, error) {
	var variants []*pdpb.Image
	var seen []string
	for _, v := range olds {
		if !v.Valid {
			continue
		}
		a := &pdpb.Asset{}
		if err := unmarshal.Unmarshal([]byte(v.String), a); err != nil {
			return nil, fmt.Errorf("carry: %s: a picture's file as it is stored: %w", who, err)
		}
		d := a.GetRef().GetDigest()
		if d == "" || slices.Contains(seen, d) {
			continue
		}
		seen = append(seen, d)

		w, h, unknown, err := sizeOf(ctx, p, tenant, d)
		if err != nil {
			return nil, fmt.Errorf("carry: %s: %s: %w", who, d, err)
		}
		if unknown != "" {
			log.From(ctx).WarnContext(ctx, "carry: "+unknown+"; it is carried at a size not known",
				slog.String("holder", who.String()), slog.String("digest", d))
			out.Unmeasured++
		}
		variants = append(variants, pdpb.Image_builder{File: a, Width: uint32(w), Height: uint32(h)}.Build())
	}
	slices.SortStableFunc(variants, func(a, b *pdpb.Image) int { return int(a.GetWidth()) - int(b.GetWidth()) })

	return pdpb.EditableImage_builder{Variants: variants}.Build(), nil
}

// unmarshal reads a field as the store wrote it, as payday's runtime reads
// it: its canonical protobuf JSON, names it does not know passed over.
var unmarshal = protojson.UnmarshalOptions{DiscardUnknown: true}

// sizeOf is the size the file `digest` of `tenant` is, from its header; or
// zero, and why it is not known, where the store does not have it or its
// bytes begin with no picture's header. An error is the store's own.
func sizeOf(ctx context.Context, p Plane, tenant pdid.Id, digest string) (int, int, string, error) {
	f, _, _, err := p.Files.Open(ctx, tenant, digest)
	if status.Code(err) == codes.NotFound {
		return 0, 0, "the row refers to a file the store does not have", nil
	}
	if err != nil {
		return 0, 0, "", err
	}
	defer f.Close()

	// The header is near the front of a file roster wrote; the whole of one
	// is at most a mebibyte.
	c, _, err := image.DecodeConfig(io.LimitReader(f, 1<<20))
	if err != nil {
		return 0, 0, "the row refers to a file whose header is no picture's", nil
	}

	return c.Width, c.Height, "", nil
}

// stale is one row with an edit: as [edit], with the two edits as they are
// stored, NULL or not.
type stale struct {
	edit
	portraitImage, bannerImage sql.NullString
}

// staleEdits carries again each edit an earlier build left stale beside old
// fields it changed, as the package comment says.
func staleEdits(ctx context.Context, p Plane, out *Carried) error {
	var after any
	for {
		rows, err := nextStale(ctx, p, after)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		after = rows[len(rows)-1].id

		for _, r := range rows {
			if err := recarry(ctx, p, r, out); err != nil {
				return err
			}
		}
	}
}

// nextStale is the next rows with an edit, of somebody not forgotten.
func nextStale(ctx context.Context, p Plane, after any) ([]stale, error) {
	q := `SELECT id, tenant_id, portrait_small, portrait_large, banner, portrait_image, banner_image FROM holder
WHERE (portrait_image IS NOT NULL OR banner_image IS NOT NULL)
AND NOT (date_erased IS NOT NULL AND alias = '')`
	args := []any{}
	if after != nil {
		q += ` AND id > ` + bind(p.Dialect, 1)
		args = append(args, after)
	}
	q += fmt.Sprintf(` ORDER BY id LIMIT %d`, page)

	rs, err := p.Db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("carry: the edits to compare with their pictures: %w", err)
	}
	defer rs.Close()

	var out []stale
	for rs.Next() {
		var r stale
		if err := rs.Scan(&r.id, &r.tenant, &r.small, &r.large, &r.banner, &r.portraitImage, &r.bannerImage); err != nil {
			return nil, fmt.Errorf("carry: the edits to compare with their pictures: %w", err)
		}
		out = append(out, r)
	}

	return out, rs.Err()
}

// recarry is one row: each edit whose variants are not the files its old
// fields refer to, written again from them, and the files it referred to and
// the row does not now erased once that is written.
func recarry(ctx context.Context, p Plane, r stale, out *Carried) error {
	who, err := idOf(r.id)
	if err != nil {
		return fmt.Errorf("carry: a holder's identifier: %w", err)
	}
	tenant, err := idOf(r.tenant)
	if err != nil {
		return fmt.Errorf("carry: %s: its tenant: %w", who, err)
	}

	was := []*pdpb.EditableImage{}
	var portrait, wide *pdpb.EditableImage
	for _, k := range []struct {
		held sql.NullString
		olds []sql.NullString
		into **pdpb.EditableImage
	}{
		{r.portraitImage, []sql.NullString{r.small, r.large}, &portrait},
		{r.bannerImage, []sql.NullString{r.banner}, &wide},
	} {
		if !k.held.Valid {
			continue
		}
		e := &pdpb.EditableImage{}
		if err := unmarshal.Unmarshal([]byte(k.held.String), e); err != nil {
			return fmt.Errorf("carry: %s: a picture's edit as it is stored: %w", who, err)
		}
		old, err := digestsOf(who, k.olds...)
		if err != nil {
			return err
		}
		if slices.Equal(old, variantDigests(e)) {
			continue
		}
		if *k.into, err = editOf(ctx, p, who, tenant, out, k.olds...); err != nil {
			return err
		}
		was = append(was, e)
	}
	if portrait == nil && wide == nil {
		return nil
	}

	if err := write(ctx, p, who, CarriedImage, whyStale, func(u *ent.HolderUpdateOne) *ent.HolderUpdateOne {
		if portrait != nil {
			u = u.SetPortraitImage(portrait)
		}
		if wide != nil {
			u = u.SetBannerImage(wide)
		}
		return u
	}); err != nil {
		return err
	}
	out.Recarried++

	// What the stale edits referred to: [pd.AssetErase] passes over any of it
	// a row still refers to, this one among them -- a variant the old fields
	// still name, now in the new edit.
	var gone []string
	for _, e := range was {
		for _, a := range filesOf(e) {
			if d := a.GetRef().GetDigest(); d != "" && !slices.Contains(gone, d) {
				gone = append(gone, d)
			}
		}
	}
	if len(gone) == 0 {
		return nil
	}
	erased, _, err := pd.AssetErase(ctx, p.Ent, p.Files, tenant, gone)
	if err != nil {
		left := slices.DeleteFunc(slices.Clone(gone), func(d string) bool { return slices.Contains(erased, d) })
		log.From(ctx).ErrorContext(ctx, "carry: the files of an edit carried again are left in the store, and nothing takes them",
			slog.String("tenant", tenant.String()), slog.String("holder", who.String()),
			slog.Any("digests", left), slog.Any("err", err))
	}
	out.Files += len(erased)

	return nil
}

// digestsOf is the digests the old fields `olds` of `who` refer to, each
// once, sorted.
func digestsOf(who pdid.Id, olds ...sql.NullString) ([]string, error) {
	out := []string{}
	for _, v := range olds {
		if !v.Valid {
			continue
		}
		a := &pdpb.Asset{}
		if err := unmarshal.Unmarshal([]byte(v.String), a); err != nil {
			return nil, fmt.Errorf("carry: %s: a picture's file as it is stored: %w", who, err)
		}
		if d := a.GetRef().GetDigest(); d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	slices.Sort(out)

	return out, nil
}

// variantDigests is the digests an edit's variants refer to, each once,
// sorted.
func variantDigests(e *pdpb.EditableImage) []string {
	out := []string{}
	for _, v := range e.GetVariants() {
		if d := v.GetFile().GetRef().GetDigest(); d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	slices.Sort(out)

	return out
}

// forgottenEdits clears the edits of each person forgotten whose row still
// refers to a file in them, and erases the files once that is written, as
// [forgotten] does for the old fields.
func forgottenEdits(ctx context.Context, p Plane, out *Carried) error {
	vs, err := p.Ent.Holder.Query().
		Where(
			entholder.DateErasedNotNil(),
			entholder.AliasEQ(""),
			entholder.Or(entholder.PortraitImageNotNil(), entholder.BannerImageNotNil()),
		).
		All(ctx)
	if err != nil {
		return fmt.Errorf("carry: who was forgotten: %w", err)
	}
	for _, v := range vs {
		var digests []string
		for _, a := range filesOf(v.PortraitImage, v.BannerImage) {
			if d := a.GetRef().GetDigest(); d != "" && !slices.Contains(digests, d) {
				digests = append(digests, d)
			}
		}
		if len(digests) == 0 {
			continue
		}

		who := pdid.Id(v.Id)
		if err := write(ctx, p, who, ForgottenFiles, whyForgotten, func(u *ent.HolderUpdateOne) *ent.HolderUpdateOne {
			return u.ClearPortraitImage().ClearBannerImage()
		}); err != nil {
			return err
		}
		out.Forgotten++

		erased, _, err := pd.AssetErase(ctx, p.Ent, p.Files, pdid.Id(v.TenantId), digests)
		if err != nil {
			left := slices.DeleteFunc(slices.Clone(digests), func(d string) bool { return slices.Contains(erased, d) })
			log.From(ctx).ErrorContext(ctx, "carry: a forgotten person's files are left in the store, and nothing takes them",
				slog.String("tenant", pdid.Id(v.TenantId).String()), slog.String("holder", who.String()),
				slog.Any("digests", left), slog.Any("err", err))
		}
		out.Files += len(erased)
		log.From(ctx).InfoContext(ctx, "carry: somebody forgotten no longer refers to a picture",
			slog.String("holder", who.String()), slog.Int("files", len(erased)))
	}

	return nil
}

// filesOf is every file the fields `ms` refer to.
func filesOf(ms ...proto.Message) []*pdpb.Asset {
	out := []*pdpb.Asset{}
	for _, m := range ms {
		for a := range asset.Within(m) {
			out = append(out, a)
		}
	}

	return out
}
