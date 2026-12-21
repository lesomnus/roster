// Package carry brings what an earlier build stored into the shape this one
// reads, where a rename cannot: a value that moves somewhere else, and what
// a stored row meant that it no longer means.
//
// # A person's picture, out of the row
//
// A build before this one kept a picture on the `holder` row, in a JSON column
// `portrait`: three JPEGs at 32, 64 and 128 pixels, each a base64 `data:` URI,
// about six kilobytes a row. This one keeps the picture as two files in the
// plane's store, which the row refers to by digest (`portrait_small`,
// `portrait_large`; `holder.ext.proto`). [Carry] carries every picture from
// the one to the other: the largest rendition the column holds -- the 128, or
// the image's own size where it was smaller -- uploaded and claimed in the
// row's tenant and written into **both** fields, since a 128 is the largest
// there is of it. The 512 of a carried picture is its 128 until the person
// chooses a picture again. A portrait with no renditions in it -- a picture
// taken away -- writes both fields as no picture, whatever they referred to,
// and is recorded, as a row never written with them is too: the earlier
// build's last line of it sealed it with the old field set.
//
// Either write is a picture replaced or taken away where the fields already
// referred to files -- a database a later build wrote, rolled back and
// promoted again -- and the files they referred to and no longer do are
// erased once it is written, as `server/core` erases them where a picture is
// written: nothing else takes a file nothing refers to (payday#447).
//
// # Who could see a picture still can
//
// A picture was on the rows `HolderService/Get` and `/List` answered, so a
// role that named either of them showed it. This build reads it by a method of
// its own, `HolderService/Portrait`; so each role of the plane, erased ones
// too, that names `Get` or `List` exactly and covers no `Portrait` has
// `Portrait` added -- among them the `self-service` role every tenant an
// earlier build made was given from the list in code as it was then. Roles
// only: a key's list and a delegation's are a machine's, and the account
// app's delegation is given the method at the next sign-in from the list in
// code. A role of an app names that app's methods, and is not read here.
//
// # Somebody forgotten keeps nothing
//
// A person an earlier build forgot on this database -- after a rollback to it
// over a migrated one -- had the columns that build knew blanked, and not the
// fields it did not know: the portrait's two, and the banner. Each such row
// whose fields still refer to a file has them cleared, and the files erased
// once that is written, as `server/forget` erases them.
//
// # On the trail, as every write is
//
// Each row this changes is written through ent in a transaction that records
// it there (`pd.Record`), as an act of the migration's own and with the
// reason the trail keeps: one line of the trail a row, and the row's seal
// written with it. A change written by SQL of its own would be a row the
// trail says is not what it is: `roster trail rows` would find it, a
// deployment that keeps digests would have a finding for every picture
// carried, and nobody would know who widened a role. The old column is no
// field of this build's and no seal covers it, so it is emptied by SQL --
// after the row's new fields are written and recorded, new first and old
// second.
//
// # Once, by the old column itself
//
// It runs where the column is there, after the schema is made (the tables are
// this build's shape then). When it ends with no row holding a value there,
// it drops the column, and that is what carried is from then on: no column,
// nothing to run, and a role a tenant narrows afterwards stays narrowed.
//
// A process stopped anywhere leaves the column, and the next migration does
// again what is left. A row whose fields already refer to what its old value
// gives -- written, and stopped before the old column was emptied -- is
// written nothing and recorded nothing again: only its old column is emptied.
// A role that covers `Portrait` already is passed over. A value that cannot
// be read as a picture keeps the column, and is said at WARN at every
// migration, with the row's identifier, until somebody resolves it --
// writes `{}` (no picture) or a picture into it, which the next migration
// writes and records; not NULL, which leaves a row an earlier build sealed
// with the old field set and nobody recorded since. Until then the roles are
// asked again at each, so one narrowed meanwhile is widened again.
//
// An earlier build that migrates makes the column again, so a deployment
// rolled back by image has it back, and the promotion after carries again:
// what that build wrote meanwhile is read as any earlier build's is.
package carry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"uuid"

	"github.com/lesomnus/otx/log"
	"github.com/protobuf-orm/ent/dialect"

	"github.com/lesomnus/payday/asset"
	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/internal/ent"
	entholder "github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/moment"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/pd"
)

// Table and Column are where an earlier build kept a picture.
const (
	Table  = "holder"
	Column = "portrait"
)

// The acts the migration's lines of the trail are, and why each was made.
const (
	CarriedPortrait = "roster.migrate.portrait"
	WidenedRole     = "roster.migrate.role"
	ForgottenFiles  = "roster.migrate.forgotten"

	whyPortrait  = "the migration carried the picture out of the row and into the plane's file store"
	whyTaken     = "the migration found the picture taken away on the row, and took it away"
	whyRole      = "the migration added HolderService/Portrait: the role named HolderService/Get or List when a picture was on the rows those answer"
	whyForgotten = "the migration found the person forgotten, and took the files the row still referred to"
)

// The methods a role is read for.
var (
	named    = []string{app.HolderService_Get_FullMethodName, app.HolderService_List_FullMethodName}
	portrait = app.HolderService_Portrait_FullMethodName
)

// What a carried picture's file is called, and what it is: what `Portray`
// writes (`server/core/portrait.go`).
const (
	fileName  = "portrait.jpg"
	mediaType = "image/jpeg"
)

// page is how many rows are read at a time.
const page = 64

// Plane is one plane's: its database, the store of this build on it, its
// files and what its trail keeps.
type Plane struct {
	Db       *sql.DB
	Dialect  string
	Ent      *ent.Client
	Files    *asset.Store
	Contents audit.Contents
}

// Carried is what [Carry] did.
type Carried struct {
	// Pictures is the rows whose picture was moved into the store.
	Pictures int

	// Emptied is the rows whose old column held a portrait with no image in
	// it -- a picture taken away -- and was set NULL, the two fields written
	// as no picture.
	Emptied int

	// Left is the rows whose old column held something that is not a picture,
	// left as it was and said in the log.
	Left int

	// Roles is the roles `Portrait` was added to.
	Roles int

	// Forgotten is the people forgotten whose fields were cleared -- the old
	// ones, or the edits. Files is the files erased: theirs, and those of a
	// picture the carry replaced or took away on a row that referred to one.
	Forgotten int
	Files     int

	// Dropped is whether the old column was dropped: everything carried.
	Dropped bool

	// Images is the rows whose old picture fields were carried into the
	// edits beside them (`edits.go`), and Unmeasured the files among them
	// whose size is not known -- the store does not have them, or what it has
	// is no picture's header -- carried at size zero.
	Images     int
	Unmeasured int

	// Recarried is the rows whose edit an earlier build left stale -- it
	// changed the old fields and knew no edit beside them -- carried again
	// from the old fields (`edits.go`).
	Recarried int
}

// Carry does on `p` what the package comment says: what the old column holds
// where it is there, and at every migration the old picture fields into the
// edits beside them.
func Carry(ctx context.Context, p Plane) (Carried, error) {
	var out Carried

	there, err := hasColumn(ctx, p.Db, p.Dialect)
	if err != nil {
		return out, err
	}
	ctx = bare.TrustAdmission(ctx)

	if there {
		if err := inline(ctx, p, &out); err != nil {
			return out, err
		}
	}

	// After the old column's carry, whatever it found: what it wrote into the
	// old fields is carried on from them here, in the same migration.
	if err := edits(ctx, p, &out); err != nil {
		return out, err
	}
	if err := staleEdits(ctx, p, &out); err != nil {
		return out, err
	}
	if err := forgottenEdits(ctx, p, &out); err != nil {
		return out, err
	}

	return out, nil
}

// inline is the carry of the old column, which is there.
func inline(ctx context.Context, p Plane, out *Carried) error {
	if err := portraits(ctx, p, out); err != nil {
		return err
	}
	if err := roles(ctx, p, out); err != nil {
		return err
	}
	if err := forgotten(ctx, p, out); err != nil {
		return err
	}

	// Everything carried is no value left in the column.
	var n int
	if err := p.Db.QueryRowContext(ctx, fmt.Sprintf(`SELECT count(*) FROM %s WHERE %s IS NOT NULL`, Table, Column)).Scan(&n); err != nil {
		return fmt.Errorf("carry: what is left: %w", err)
	}
	if n > 0 {
		log.From(ctx).WarnContext(ctx, "carry: unfinished: a value that is not a picture keeps the old column, and the carry runs again at every migration, roles with it, until it is resolved",
			slog.Int("left", n))

		return nil
	}
	if _, err := p.Db.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE %s DROP COLUMN %s`, Table, Column)); err != nil {
		return fmt.Errorf("carry: the old column, all carried: %w", err)
	}
	out.Dropped = true

	return nil
}

// row is one row still to carry: its identifier as the driver handed it, and
// the old value.
type row struct {
	id    any
	value string
}

func portraits(ctx context.Context, p Plane, out *Carried) error {
	// The rows still to carry, a page at a time, in the order of their
	// identifier. A row left as it was is passed over by the next page's
	// bound and not read again.
	var after any
	for {
		rows, err := next(ctx, p.Db, p.Dialect, after)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		after = rows[len(rows)-1].id

		for _, r := range rows {
			if err := carry(ctx, p, r, out); err != nil {
				return err
			}
		}
	}
}

func next(ctx context.Context, db *sql.DB, d string, after any) ([]row, error) {
	q := fmt.Sprintf(`SELECT id, %s FROM %s WHERE %s IS NOT NULL`, Column, Table, Column)
	args := []any{}
	if after != nil {
		q += ` AND id > ` + bind(d, 1)
		args = append(args, after)
	}
	q += fmt.Sprintf(` ORDER BY id LIMIT %d`, page)

	rs, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("carry: the pictures to carry: %w", err)
	}
	defer rs.Close()

	var out []row
	for rs.Next() {
		var r row
		var v []byte
		if err := rs.Scan(&r.id, &v); err != nil {
			return nil, fmt.Errorf("carry: the pictures to carry: %w", err)
		}
		r.value = string(v)
		out = append(out, r)
	}

	return out, rs.Err()
}

// carry is one row.
func carry(ctx context.Context, p Plane, r row, out *Carried) error {
	who, err := idOf(r.id)
	if err != nil {
		return fmt.Errorf("carry: a holder's identifier: %w", err)
	}
	b, err := largest(r.value)
	if err != nil {
		log.From(ctx).WarnContext(ctx, "carry: a picture that cannot be read is left where it is",
			slog.String("holder", who.String()), slog.Any("err", err))
		out.Left++

		return nil
	}

	v, err := p.Ent.Holder.Query().Where(entholder.IdEQ(who.Uuid())).Only(ctx)
	if err != nil {
		return fmt.Errorf("carry: %s: %w", who, err)
	}

	if b == nil {
		// A picture taken away, kept as one with no renditions, whichever
		// build took it: no picture in either field, as this build writes
		// one taken away, and recorded, whatever the fields held -- a row an
		// earlier build took the picture from never had them, and its last
		// line of the trail sealed it with the old field set, so unrecorded
		// it differs from what the trail says of it. Written nothing only
		// where both are that already: written, and stopped before the old
		// column was emptied.
		if !noPicture(v.PortraitSmall) || !noPicture(v.PortraitLarge) {
			if err := write(ctx, p, who, CarriedPortrait, whyTaken, func(u *ent.HolderUpdateOne) *ent.HolderUpdateOne {
				return u.SetPortraitSmall(&pdpb.Asset{}).SetPortraitLarge(&pdpb.Asset{}).ClearPortraitImage()
			}); err != nil {
				return err
			}
			letGo(ctx, p, v, "", out)
		}
		n, err := empty(ctx, p, r.id)
		if err != nil {
			return fmt.Errorf("carry: %s: %w", who, err)
		}
		out.Emptied += n

		return nil
	}

	// Written and stopped before the old column was emptied: what the row
	// refers to is what the old value gives, and only the old column is left.
	digest := digestOf(b)
	if v.PortraitSmall.GetRef().GetDigest() != digest || v.PortraitLarge.GetRef().GetDigest() != digest {
		tenant := pdid.Id(v.TenantId)
		up, _, err := p.Files.Upload(ctx, tenant, bytes.NewReader(b))
		if err != nil {
			return fmt.Errorf("carry: %s: %w", who, err)
		}
		up.SetName(fileName)
		up.SetMediaType(mediaType)
		kept, err := p.Files.Claim(ctx, tenant, up)
		if err != nil {
			return fmt.Errorf("carry: %s: %w", who, err)
		}
		if err := write(ctx, p, who, CarriedPortrait, whyPortrait, func(u *ent.HolderUpdateOne) *ent.HolderUpdateOne {
			return u.SetPortraitSmall(kept).SetPortraitLarge(kept).ClearPortraitImage()
		}); err != nil {
			return err
		}
		letGo(ctx, p, v, kept.GetRef().GetDigest(), out)
	}

	n, err := empty(ctx, p, r.id)
	if err != nil {
		return fmt.Errorf("carry: %s: %w", who, err)
	}
	out.Pictures += n

	return nil
}

// letGo erases the files `v`'s portrait referred to before it was written --
// the old fields, and the edit beside them, which the write cleared -- but
// for `now`, which it refers to after: once the write is done, passing over a
// digest another row still refers to. A failure fails nothing, and is said at
// ERROR with the digests left, since nothing else takes them.
func letGo(ctx context.Context, p Plane, v *ent.Holder, now string, out *Carried) {
	var gone []string
	for _, a := range filesOf(v.PortraitSmall, v.PortraitLarge, v.PortraitImage) {
		if d := a.GetRef().GetDigest(); d != "" && d != now && !slices.Contains(gone, d) {
			gone = append(gone, d)
		}
	}
	if len(gone) == 0 {
		return
	}

	erased, _, err := pd.AssetErase(ctx, p.Ent, p.Files, pdid.Id(v.TenantId), gone)
	if err != nil {
		left := slices.DeleteFunc(gone, func(d string) bool { return slices.Contains(erased, d) })
		log.From(ctx).ErrorContext(ctx, "carry: the files of a picture replaced or taken away are left in the store, and nothing takes them",
			slog.String("tenant", pdid.Id(v.TenantId).String()), slog.String("holder", pdid.Id(v.Id).String()),
			slog.Any("digests", left), slog.Any("err", err))
	}
	out.Files += len(erased)
}

// write is one holder's row written as `set` says, and recorded as `act` for
// `why`, in one transaction.
func write(ctx context.Context, p Plane, who pdid.Id, act, why string, set func(*ent.HolderUpdateOne) *ent.HolderUpdateOne) error {
	return recorded(ctx, p, who, act, why, func(ctx context.Context, tx *ent.Tx) error {
		return set(tx.Holder.UpdateOneId(who.Uuid())).SetDateUpdated(moment.Now()).Exec(ctx)
	})
}

// recorded runs `w` and records the row `id` as it leaves it, in one
// transaction: as `server/forget` writes and records its own.
func recorded(ctx context.Context, p Plane, id pdid.Id, act, why string, w func(context.Context, *ent.Tx) error) error {
	ctx, err := audit.Because(ctx, why)
	if err != nil {
		return err
	}
	tx, err := p.Ent.Tx(ctx)
	if err != nil {
		return fmt.Errorf("carry: %s: %w", id, err)
	}
	if err := w(ctx, tx); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("carry: %s: %w", id, err)
	}
	if _, err := pd.Record(ctx, tx.Client(), p.Contents, act, []pdid.Id{id}); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("carry: %s: the trail: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("carry: %s: %w", id, err)
	}

	return nil
}

// noPicture is a field written as no picture: set, and naming no file. Not
// a field never written, which is NULL.
func noPicture(a *pdpb.Asset) bool { return a != nil && !a.HasRef() }

// empty sets a row's old column NULL: what it held is in the row's fields.
func empty(ctx context.Context, p Plane, id any) (int, error) {
	res, err := p.Db.ExecContext(ctx, fmt.Sprintf(`UPDATE %s SET %s = NULL WHERE id = %s AND %s IS NOT NULL`,
		Table, Column, bind(p.Dialect, 1), Column), id)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()

	return int(n), err
}

// roles adds `Portrait` to each role of roster's that names `Get` or `List`
// and covers it not.
func roles(ctx context.Context, p Plane, out *Carried) error {
	vs, err := p.Ent.Role.Query().All(ctx)
	if err != nil {
		return fmt.Errorf("carry: the roles: %w", err)
	}
	for _, v := range vs {
		if v.AppId != (uuid.UUID{}) || !Widens(v.Methods) {
			continue
		}
		id := pdid.Id(v.Id)
		methods := append(slices.Clone(v.Methods), portrait)
		if err := recorded(ctx, p, id, WidenedRole, whyRole, func(ctx context.Context, tx *ent.Tx) error {
			return tx.Role.UpdateOneId(v.Id).SetMethods(methods).SetDateUpdated(moment.Now()).Exec(ctx)
		}); err != nil {
			return err
		}
		out.Roles++
		log.From(ctx).InfoContext(ctx, "carry: a role that showed pictures is given HolderService/Portrait",
			slog.String("tenant", pdid.Id(v.TenantId).String()), slog.String("alias", v.Alias), slog.String("role", id.String()))
	}

	return nil
}

// Widens is whether a role holding `methods` is given `Portrait`: it names
// `Get` or `List` exactly, and nothing it holds covers `Portrait`.
func Widens(methods []string) bool {
	if !slices.ContainsFunc(methods, func(m string) bool { return slices.Contains(named, m) }) {
		return false
	}

	return !slices.ContainsFunc(methods, func(m string) bool { return frame.Covers(m, portrait) })
}

// forgotten clears the fields of each person forgotten whose row still
// refers to a file, and erases the files once that is written. Forgotten is
// what `server/forget` finds it to be: erased, and no alias.
func forgotten(ctx context.Context, p Plane, out *Carried) error {
	vs, err := p.Ent.Holder.Query().
		Where(
			entholder.DateErasedNotNil(),
			entholder.AliasEQ(""),
			entholder.Or(entholder.PortraitSmallNotNil(), entholder.PortraitLargeNotNil(), entholder.BannerNotNil()),
		).
		All(ctx)
	if err != nil {
		return fmt.Errorf("carry: who was forgotten: %w", err)
	}
	for _, v := range vs {
		var digests []string
		for _, a := range []*pdpb.Asset{v.PortraitSmall, v.PortraitLarge, v.Banner} {
			if d := a.GetRef().GetDigest(); d != "" && !slices.Contains(digests, d) {
				digests = append(digests, d)
			}
		}
		if len(digests) == 0 {
			continue
		}

		who := pdid.Id(v.Id)
		if err := write(ctx, p, who, ForgottenFiles, whyForgotten, func(u *ent.HolderUpdateOne) *ent.HolderUpdateOne {
			return u.ClearPortraitSmall().ClearPortraitLarge().ClearBanner()
		}); err != nil {
			return err
		}
		out.Forgotten++

		// After the commit, as `server/forget` erases them: a rollback brings
		// rows back and no file. What fails is said at ERROR with what it
		// left, since nothing else takes a file nothing refers to.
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

// digestOf is the digest the store files `b` under.
func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// oldPortrait is the old column's value as an earlier build wrote it: the
// canonical protobuf JSON of a message `Portrait` with `renditions`, each a
// `size` in pixels and a `uri`. Its names were the storage.
type oldPortrait struct {
	Renditions []struct {
		Size uint32 `json:"size"`
		URI  string `json:"uri"`
	} `json:"renditions"`
}

// largest is the JPEG of the largest rendition `v` holds, and nil for a
// portrait that holds none.
func largest(v string) ([]byte, error) {
	var p oldPortrait
	if err := json.Unmarshal([]byte(v), &p); err != nil {
		return nil, fmt.Errorf("not a portrait: %w", err)
	}
	if len(p.Renditions) == 0 {
		return nil, nil
	}

	best := p.Renditions[0]
	for _, r := range p.Renditions[1:] {
		if r.Size > best.Size {
			best = r
		}
	}

	data, ok := strings.CutPrefix(best.URI, "data:image/jpeg;base64,")
	if !ok {
		return nil, errors.New("a rendition that is not a JPEG data URI")
	}
	b, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return nil, fmt.Errorf("a rendition that is not base64: %w", err)
	}
	if len(b) == 0 {
		return nil, errors.New("a rendition with no image in it")
	}

	return b, nil
}

// idOf is an identifier as the driver handed it: sixteen bytes, or its text.
func idOf(v any) (pdid.Id, error) {
	var b []byte
	switch v := v.(type) {
	case []byte:
		b = v
	case string:
		b = []byte(v)
	case [16]byte:
		return pdid.Id(v), nil
	default:
		return pdid.Nil, fmt.Errorf("an identifier of type %T", v)
	}
	if len(b) == 16 {
		return pdid.Id(b), nil
	}

	u, err := uuid.Parse(string(b))
	if err != nil {
		return pdid.Nil, err
	}

	return pdid.Id(u), nil
}

// hasColumn is whether the old column is there to carry from.
func hasColumn(ctx context.Context, db *sql.DB, d string) (bool, error) {
	q := `SELECT 1 FROM pragma_table_info(?) WHERE name = ?`
	if d == dialect.Postgres {
		q = `SELECT 1 FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`
	}

	var one int
	switch err := db.QueryRowContext(ctx, q, Table, Column).Scan(&one); {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("carry: whether there are pictures to carry: %w", err)
	}

	return true, nil
}

// bind is the `n`th placeholder in the dialect `d` speaks.
func bind(d string, n int) string {
	if d == dialect.Postgres {
		return fmt.Sprintf("$%d", n)
	}

	return "?"
}
