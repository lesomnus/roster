package cmd

import (
	"context"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"uuid"

	"github.com/protobuf-orm/ent/dialect/sql"
	"github.com/protobuf-orm/ent/dialect/sql/sqljson"
	"github.com/protobuf-orm/ent/dialect/sql/sqlpage"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/email"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/predicate"
	"github.com/lesomnus/roster/internal/ent/tenant"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/front"
	"github.com/lesomnus/roster/server/pd"
)

// Addressed is [front.Addressed] on this deployment's database: every row of
// an address across the tenants, a page at a time, for
// `FrontService/WhoseAddress` (#707).
//
// One statement, the address's rows joined to their holder and their tenant,
// and not a read per tenant: read through the index `Email.by_address`
// (`address`, `date_created`, `id`), which is the order the page is in and
// what its cursor names. Past the wall, since the method is the deployment's
// own question across every tenant and `server/front` decides who may ask it.
//
// What is left out is said in the statement rather than sifted afterwards, so
// that a page is as long as it says: an erased address; a holder erased or
// suspended; a tenant closed; and a holder that is no person, an app's or a
// front door's own -- [app.Holder.NoPerson], its two labels, each set and not
// empty.
//
// Paged as a List is, by payday's own helper (`sqlpage`), with a List's
// numbers for an address (`pd.EmailPageSize`, `pd.EmailPageLimit`).
func Addressed(db *ent.Client) front.Addressed {
	order := []sqlpage.Order{{Column: email.FieldDateCreated}, {Column: email.FieldId}}

	return func(ctx context.Context, address string, size int, after string) ([]front.Addressee, string, error) {
		size = sqlpage.Size(size, pd.EmailPageSize, pd.EmailPageLimit)

		past := func(*sql.Selector) {}
		if after != "" {
			var (
				at time.Time
				id uuid.UUID
			)
			if err := sqlpage.Decode(after, &at, &id); err != nil {
				return nil, "", status.Errorf(codes.InvalidArgument, "after: %s", err)
			}
			p, err := sqlpage.After(order, []any{at, id})
			if err != nil {
				return nil, "", status.Errorf(codes.InvalidArgument, "after: %s", err)
			}
			past = p
		}

		// The joins are a predicate's, so that ent reads the rows it knows
		// the columns of; they narrow, and add no row, since each address
		// has one holder and each holder one tenant.
		now := time.Now()
		joined := predicate.Email(func(s *sql.Selector) {
			h := sql.Table(holder.Table)
			t := sql.Table(tenant.Table)
			s.Join(h).On(s.C(email.HolderColumn), h.C(holder.FieldId))
			s.Join(t).On(s.C(email.FieldTenantId), t.C(tenant.FieldId))
			s.Where(sql.And(
				sql.IsNull(h.C(holder.FieldDateErased)),
				sql.IsNull(h.C(holder.FieldDateDisabled)),
				sql.Or(sql.IsNull(h.C(holder.FieldDateStarted)), sql.LTE(h.C(holder.FieldDateStarted), now)),
				sql.Or(sql.IsNull(h.C(holder.FieldDateExpired)), sql.GT(h.C(holder.FieldDateExpired), now)),
				sql.IsNull(t.C(tenant.FieldDateClosed)),
				sql.Not(labelled(h.C(holder.FieldLabels), app.LabelApp)),
				sql.Not(labelled(h.C(holder.FieldLabels), app.LabelDeclared)),
			))
			past(s)
		})
		rows, err := db.Email.Query().
			Where(email.AddressEQ(address), email.DateErasedIsNil(), joined).
			Order(email.ByDateCreated(), email.ById()).
			Limit(size+1).
			Select(email.FieldTenantId, email.HolderColumn, email.FieldDateVerified, email.FieldDateCreated).
			All(ctx)
		if err != nil {
			return nil, "", err
		}

		// One row more than the page, as a List asks, which is how there
		// being more is told without a count.
		next := ""
		if len(rows) > size {
			rows = rows[:size]
			last := rows[len(rows)-1]
			if next, err = sqlpage.Encode(last.DateCreated, last.Id); err != nil {
				return nil, "", status.Error(codes.Internal, "could not say where the next page begins")
			}
		}

		out := make([]front.Addressee, len(rows))
		for i, r := range rows {
			out[i] = front.Addressee{
				Tenant: pdid.Id(r.TenantId),
				Holder: pdid.Id(r.HolderId),
				Proved: r.DateVerified != nil,
			}
		}

		return out, next, nil
	}
}

// labelled is whether the labels in `column` carry `key`, set and not empty:
// what [app.Holder.NoPerson] reads one label as, said in SQL.
func labelled(column, key string) *sql.Predicate {
	return sql.And(
		sqljson.HasKey(column, sqljson.Path(key)),
		sqljson.ValueNEQ(column, "", sqljson.Path(key)),
	)
}
