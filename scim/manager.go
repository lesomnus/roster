package scim

import (
	"bytes"
	"context"
	"maps"
	"net/http"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	rstr "github.com/lesomnus/roster/rstr"
)

// Who somebody reports to (#253): the enterprise schema's `manager`, kept as a
// `Relation` from the person to their manager.
//
// # The one word this endpoint and the LDAP front share
//
// roster does not say what a relation is: it keeps `holder`, `other` and
// labels, and reads none of them (`relation.proto`). So what makes one *who
// they report to* is [managerLabel] among its labels, written here and read
// by `ldap/` as `manager`, and by nothing in the server.
//
// # One manager, as a directory says it
//
// `manager` is single-valued, so the one a directory says is theirs replaces
// whoever was. A relation is one row a pair and may say more than one thing,
// so the word is taken out of the row it was in -- and the row with it when
// that was all it said -- rather than the row erased for what somebody else
// wrote into it.
//
// # The word is written into the row
//
// A row that says something else too is updated, once, with all it is to say
// and under the version it was read at (`Relation.Update`), and keeps its
// identifier. It was erased and made again, and a request that ended between
// the two left no row: what somebody else had written was gone, and the
// directory sending the request again could not know of it. Where the row
// moved since it was read, the write is refused and answered `409`, and the
// directory's next try reads it afresh. One erased since it was read has
// nothing left in it to keep: taking the word out of it is done, and putting it
// in adds a row that says `manager` alone.

// managerLabel is the label that says `other` is who `holder` reports to.
const managerLabel = "manager"

// managerPath is where the enterprise schema keeps it, lowercased as [changes]
// compares paths.
var managerPath = strings.ToLower(enterpriseSchema) + ":manager"

// relationsOf is what somebody is to anybody, as roster lists it.
//
// A key that may not list them answers none, and says it could not, for
// [Server.phonesOf]'s reason: a key minted before relations were kept names
// none of this, and what it does name should go on working.
func (s *Server) relationsOf(ctx context.Context, holder []byte) ([]*rstr.Relation, bool, error) {
	var out []*rstr.Relation

	after := ""
	for {
		vs, err := s.roster.Relation().List(ctx, rstr.RelationListRequest_builder{
			Filters: []*rstr.RelationFilter{rstr.RelationFilter_builder{
				Holder: rstr.HolderRef_builder{Id: holder}.Build(),
			}.Build()},
			After: after,
		}.Build())
		if status.Code(err) == codes.PermissionDenied {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		out = append(out, vs.GetItems()...)

		after = vs.GetNext()
		if after == "" {
			return out, true, nil
		}
	}
}

// bosses is whether each manager a request has come upon is there to be shown,
// by their id, so that a page of people who report to one person asks about
// that person once. It is one request's, and nothing of it is kept after.
type bosses map[string]bool

// managerOf is who somebody reports to, by their id, or nil.
//
// Somebody erased since, or deleted by the directory, is not named: their
// relation stays as it is, and `GET /Users/{id}` of them is `404`. Asked by
// [Server.present], so that a manager shown is no row of the access record;
// and so a relation an operator wrote to a row that is no person is named,
// which nothing the endpoint does writes ([Server.reports]).
func (s *Server) managerOf(ctx context.Context, t *tenancy, seen bosses, holder []byte) ([]byte, error) {
	vs, _, err := s.relationsOf(ctx, holder)
	if err != nil {
		return nil, err
	}
	for _, v := range vs {
		if _, ok := v.GetLabels()[managerLabel]; !ok {
			continue
		}
		who := v.GetOther().GetId()
		there, ok := seen[string(who)]
		if !ok {
			if there, err = s.present(ctx, t, who); err != nil {
				return nil, err
			}
			seen[string(who)] = there
		}
		if there {
			return who, nil
		}
	}

	return nil, nil
}

// reports writes who a write says somebody reports to: nobody, or one person
// this endpoint speaks of.
//
// Somebody it does not speak of -- not provisioned yet, or not a person -- is
// said in the log and changes nothing, rather than refusing the write: a
// directory sends a manager with everything else it knows of somebody, and
// the rest of that is not wrong.
func (s *Server) reports(ctx context.Context, r *http.Request, t *tenancy, holder []byte, c *changes) error {
	if c.manager == nil {
		return nil
	}

	var want []byte
	if *c.manager != "" {
		id, ok := parseId(*c.manager)
		if ok {
			_, err := s.read(ctx, t, id)
			var nf *problem
			switch {
			case err == nil:
			case asProblem(err, &nf) && nf.status == http.StatusNotFound:
				ok = false
			default:
				return err
			}
		}
		if !ok || bytes.Equal(id, holder) {
			s.c.Log.InfoContext(r.Context(), "scim: a manager who is nobody here, so not kept", "path", r.URL.Path)

			return nil
		}
		want = id
	}

	have, may, err := s.relationsOf(ctx, holder)
	if err != nil {
		return err
	}
	if !may {
		s.c.Log.InfoContext(r.Context(), "scim: this key keeps no relations, so a manager was not kept", "path", r.URL.Path)

		return nil
	}

	ref := rstr.HolderRef_builder{Id: holder}.Build()
	put := func(other []byte, labels map[string]string) error {
		_, err := s.roster.Relation().Add(ctx, rstr.RelationAddRequest_builder{
			Holder: ref,
			Other:  rstr.HolderRef_builder{Id: other}.Build(),
			Labels: labels,
		}.Build())

		return err
	}
	drop := func(v *rstr.Relation) error {
		_, err := s.roster.Relation().Erase(ctx, rstr.RelationRef_builder{Id: v.GetId()}.Build())
		if status.Code(err) == codes.NotFound {
			return nil
		}

		return err
	}
	told := false
	// say writes what a row says, whole, and answers whether the row was there
	// to write.
	say := func(v *rstr.Relation, labels map[string]string) (bool, error) {
		_, err := s.roster.Relation().Update(ctx, rstr.RelationUpdateRequest_builder{
			Ref:         rstr.RelationRef_builder{Id: v.GetId()}.Build(),
			Labels:      labels,
			DateUpdated: v.GetDateUpdated(),
		}.Build())
		switch status.Code(err) {
		case codes.NotFound:
			return false, nil
		case codes.PermissionDenied:
		default:
			return true, err
		}

		// A key minted before the endpoint called that verb. The row is erased
		// and made again, as it was for every key.
		if !told {
			told = true
			s.c.Log.WarnContext(r.Context(), "scim: this key does not hold RelationService/Update, so a relation was erased and made again; "+
				"`roster scim provision` mints a key that does", "path", r.URL.Path)
		}
		if err := drop(v); err != nil {
			return true, err
		}

		return true, put(v.GetOther().GetId(), labels)
	}

	said := false
	for _, v := range have {
		_, is := v.GetLabels()[managerLabel]
		same := want != nil && bytes.Equal(v.GetOther().GetId(), want)
		switch {
		case is && same:
			said = true

		case is:
			// Who they reported to, and do not now. The word comes out of the
			// row, and the row goes when that was all it said.
			rest := maps.Clone(v.GetLabels())
			delete(rest, managerLabel)
			if len(rest) == 0 {
				err = drop(v)
			} else {
				_, err = say(v, rest)
			}
			if err != nil {
				return err
			}

		case same:
			// Already something to them, by somebody else's word: that row
			// says this as well now.
			with := maps.Clone(v.GetLabels())
			if with == nil {
				with = map[string]string{}
			}
			with[managerLabel] = ""
			there, err := say(v, with)
			if err != nil {
				return err
			}
			// Erased since it was read, it is nobody's word any more, and the
			// manager is given a row below as one with none is.
			said = there
		}
	}
	if want != nil && !said {
		return put(want, map[string]string{managerLabel: ""})
	}

	return nil
}
