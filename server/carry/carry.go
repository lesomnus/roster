// Package carry brings what an earlier build stored into the shape this one
// reads, where a rename cannot: a value that moves somewhere else.
//
// # A person's picture, out of the row
//
// A build before this one kept a picture on the `holder` row, in a JSON column
// `portrait`: three JPEGs at 32, 64 and 128 pixels, each a base64 `data:` URI,
// about six kilobytes a row. This one keeps the picture as two files in the
// plane's store, which the row refers to by digest (`portrait_small`,
// `portrait_large`; `holder.ext.proto`). [Portraits] carries every picture
// from the one to the other: the largest rendition the column holds -- the
// 128, or the image's own size where it was smaller -- uploaded and claimed in
// the row's tenant and written into **both** fields, since a 128 is the
// largest there is of it. The 512 of a carried picture is its 128 until the
// person chooses a picture again.
//
// # What no crash can do
//
// Leave a picture in neither place. A row is written once, in one statement
// that sets the two new fields and empties the old column together, and only
// once its files are claimed. So a process stopped anywhere has, for each
// row, the picture in the old column (and perhaps a file claimed that no row
// refers to yet, which the files' pass takes a hold later) or the picture in
// the new fields and the old column empty. Run again, it skips the rows
// already carried -- the old column is NULL there -- and takes the rest; on a
// database this build made, there is no such column and it does nothing.
//
// # Where the old column is
//
// Not declared any more, so a migration neither makes it nor, on PostgreSQL,
// drops it: it stays, every row NULL once carried. On SQLite it stays too
// until something makes the table again, which a migration does when a
// column's type changes or an index names a column that moved; adding the
// two columns this build declares does not (`TestTheTableIsNotMadeAgain`), so
// the old column is still there when this runs, after the migration made the
// two new ones. A value that cannot be read as a picture is left where it is
// and said at WARN, with the row's identifier; the rest are carried.
package carry

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"uuid"

	"github.com/lesomnus/otx/log"
	"github.com/protobuf-orm/ent/dialect"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/lesomnus/payday/asset"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"
)

// Table and Column are where an earlier build kept a picture.
const (
	Table  = "holder"
	Column = "portrait"
)

// What a carried picture's file is called, and what it is: what `Portray`
// writes (`server/core/portrait.go`).
const (
	fileName  = "portrait.jpg"
	mediaType = "image/jpeg"
)

// page is how many rows are read at a time.
const page = 64

// Carried is what [Portraits] did.
type Carried struct {
	// Pictures is the rows whose picture was moved into the store.
	Pictures int

	// Emptied is the rows whose old column held a portrait with no image in
	// it -- a picture taken away -- and was set NULL.
	Emptied int

	// Left is the rows whose old column held something that is not a picture,
	// left as it was and said in the log.
	Left int
}

// Portraits carries each picture `db`'s `holder` rows hold in the old column
// into `files`, as the package comment says. `dialect` is what `db` speaks.
//
// It is one plane's: its database and its own store.
func Portraits(ctx context.Context, db *sql.DB, d string, files *asset.Store) (Carried, error) {
	var out Carried

	there, err := hasColumn(ctx, db, d)
	if err != nil || !there {
		return out, err
	}
	if files == nil {
		return out, errors.New("carry: there are pictures to carry and no store to carry them into")
	}

	// The rows still to carry, a page at a time, in the order of their
	// identifier. A row left as it was is passed over by the next page's
	// bound and not read again.
	var after any
	for {
		rows, err := next(ctx, db, d, after)
		if err != nil {
			return out, err
		}
		if len(rows) == 0 {
			return out, nil
		}
		after = rows[len(rows)-1].id

		for _, r := range rows {
			if err := carry(ctx, db, d, files, r, &out); err != nil {
				return out, err
			}
		}
	}
}

// row is one row still to carry: its identifier as the driver handed it,
// handed back in the statement that writes it, its tenant, and the old value.
type row struct {
	id     any
	tenant any
	value  string
}

func next(ctx context.Context, db *sql.DB, d string, after any) ([]row, error) {
	q := fmt.Sprintf(`SELECT id, tenant_id, %s FROM %s WHERE %s IS NOT NULL`, Column, Table, Column)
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
		if err := rs.Scan(&r.id, &r.tenant, &v); err != nil {
			return nil, fmt.Errorf("carry: the pictures to carry: %w", err)
		}
		r.value = string(v)
		out = append(out, r)
	}

	return out, rs.Err()
}

// carry is one row.
func carry(ctx context.Context, db *sql.DB, d string, files *asset.Store, r row, out *Carried) error {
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

	if b == nil {
		// A picture taken away, kept as one with no renditions: nothing to
		// carry, and nothing left to say.
		n, err := exec(ctx, db, fmt.Sprintf(`UPDATE %s SET %s = NULL WHERE id = %s AND %s IS NOT NULL`,
			Table, Column, bind(d, 1), Column), r.id)
		if err != nil {
			return fmt.Errorf("carry: %s: %w", who, err)
		}
		out.Emptied += n

		return nil
	}

	tenant, err := idOf(r.tenant)
	if err != nil {
		return fmt.Errorf("carry: %s: its tenant: %w", who, err)
	}
	up, _, err := files.Upload(ctx, tenant, bytes.NewReader(b))
	if err != nil {
		return fmt.Errorf("carry: %s: %w", who, err)
	}
	up.SetName(fileName)
	up.SetMediaType(mediaType)
	kept, err := files.Claim(ctx, tenant, up)
	if err != nil {
		return fmt.Errorf("carry: %s: %w", who, err)
	}
	v, err := valueOf(kept)
	if err != nil {
		return err
	}

	// One statement, and only where the old value is still there: the two
	// fields written and the old column emptied together, so no moment has
	// the picture in neither.
	n, err := exec(ctx, db, fmt.Sprintf(`UPDATE %s SET portrait_small = %s, portrait_large = %s, %s = NULL WHERE id = %s AND %s IS NOT NULL`,
		Table, bind(d, 1), bind(d, 2), Column, bind(d, 3), Column), v, v, r.id)
	if err != nil {
		return fmt.Errorf("carry: %s: %w", who, err)
	}
	out.Pictures += n

	return nil
}

func exec(ctx context.Context, db *sql.DB, q string, args ...any) (int, error) {
	res, err := db.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()

	return int(n), err
}

// portrait is the old column's value as an earlier build wrote it: the
// canonical protobuf JSON of a message `Portrait` with `renditions`, each a
// `size` in pixels and a `uri`. Its names were the storage.
type portrait struct {
	Renditions []struct {
		Size uint32 `json:"size"`
		URI  string `json:"uri"`
	} `json:"renditions"`
}

// largest is the JPEG of the largest rendition `v` holds, and nil for a
// portrait that holds none.
func largest(v string) ([]byte, error) {
	var p portrait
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

// valueOf is `a` as the column holds it: what the generated store writes, the
// canonical protobuf JSON of the message (`entpb.ValueScanner`).
func valueOf(a *pdpb.Asset) (string, error) {
	b, err := protojson.Marshal(a)
	if err != nil {
		return "", err
	}

	return string(b), nil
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
