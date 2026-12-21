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
// A file the store does not have is carried at a size of zero -- payday's
// word for not known -- and said at WARN with the holder and the digest.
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

		w, h, err := sizeOf(ctx, p, tenant, d)
		if err != nil {
			return nil, fmt.Errorf("carry: %s: %s: %w", who, d, err)
		}
		if w == 0 {
			log.From(ctx).WarnContext(ctx, "carry: the row refers to a file the store does not have; it is carried at a size not known",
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

// sizeOf is the size the file `digest` of `tenant` is, from its header, and
// zero where the store does not have it.
func sizeOf(ctx context.Context, p Plane, tenant pdid.Id, digest string) (int, int, error) {
	f, _, _, err := p.Files.Open(ctx, tenant, digest)
	if status.Code(err) == codes.NotFound {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()

	// The header is near the front of a file roster wrote; the whole of one
	// is at most a mebibyte.
	c, _, err := image.DecodeConfig(io.LimitReader(f, 1<<20))
	if err != nil {
		return 0, 0, fmt.Errorf("not a picture roster keeps: %w", err)
	}

	return c.Width, c.Height, nil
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
