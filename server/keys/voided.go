package keys

import (
	"context"
	"time"

	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/audit"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/internal/ent"
	entapikey "github.com/lesomnus/roster/internal/ent/apikey"
	entholder "github.com/lesomnus/roster/internal/ent/holder"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/pd"
)

// Voided says whether a key made at `made` was ended by its holder's epoch,
// `Holder.date_invalidated`, which is unset for nobody ever signed out
// everywhere. Only a sign-in is (`ApiKey.sign_in`): any other key is named and
// ended by name, and a sign-out everywhere leaves it as it is.
//
// # The comparison decides, and the stamp says when
//
// Whether a key is honoured is this comparison, made where the key is read, as
// a delegation is ended by the same moment ([findDelegation]), a tie included:
// made in the instant of the sign-out is made before it. The epoch is written
// by several verbs -- somebody signing out, an operator's `Invalidate`, a
// password issued or changed, an access period that ended, an app's nomination
// taken away, a restore -- and one that had to visit the person's keys for
// them to end is one that could forget to.
//
// When it ended is not the comparison's to say. The epoch is the latest
// sign-out and not the one that ended the key, so a key ended at the first of
// two was listed as ended at the second. So each of those verbs also stamps the
// keys it ends, once ([SignOut]), and what a list answers is the stamp.
//
// A verb that forgot to stamp leaves a key that is refused all the same: each
// read that shows somebody's keys asks this of one with no stamp, and answers
// the epoch as `date_revoked` -- `ApiKeyService/Get` and `/List`
// (`server/core`), `HolderService/SignsIn`, `MeService/Get` and `roster key
// list`. It is also what answers for a key minted while the sign-out was being
// written, which the stamp did not see.
func Voided(signIn bool, made time.Time, epoch *time.Time) bool {
	return signIn && epoch != nil && !made.After(*epoch)
}

// SignedOut is the act a sign-in's key is on the trail as when its holder's
// epoch ended it.
const SignedOut = "roster.apikey.signout"

// SignOut stamps `at` on the keys of `who` that the epoch `at` ends
// ([Voided]), as `date_revoked`: what a list says of when they ended. One
// already revoked, or ended by an epoch before this one, keeps its moment.
//
// Every write of a holder's epoch calls it, in the transaction of that write:
// `db` is that transaction's (`core.Core.signsOut` for the verbs of the
// servers, `forget.Restore` for the one beneath them).
//
// # Beneath the servers
//
// Whoever may sign somebody out may not always read their keys -- an
// administrator of a site, a key narrowed to `Invalidate` -- and through the
// wall such a sign-out would have stamped nothing, silently. It takes a person
// and a moment and no key, so there is nothing in it to be pointed elsewhere.
//
// So the trail and the stream are told here, as nothing else tells them of
// such a write: a line for each key, [SignedOut], by whoever `ctx` is framed
// as and keeping of the row what `cs` says; and through `q`, where it is not
// nil, after the trail.
func SignOut(ctx context.Context, db *ent.Client, cs audit.Contents, q bare.Recorder, who pdid.Id, at time.Time) error {
	// Past the servers on purpose, so a hook is asked nothing here: it was
	// asked about the write of the epoch, where it is asked about that.
	trusted := bare.TrustAdmission(ctx)

	vs, err := db.ApiKey.Query().
		Where(entapikey.HasHolderWith(entholder.IdEQ(who.Uuid())), entapikey.SignIn(true),
			entapikey.DateRevokedIsNil(), entapikey.DateErasedIsNil()).
		Select(entapikey.FieldId, entapikey.FieldSignIn, entapikey.FieldDateCreated).
		All(trusted)
	if err != nil {
		return err
	}
	var ids []uuid.UUID
	var on []pdid.Id
	for _, v := range vs {
		if Voided(v.SignIn, v.DateCreated, &at) {
			ids, on = append(ids, v.Id), append(on, pdid.Id(v.Id))
		}
	}
	if len(ids) == 0 {
		return nil
	}

	if err := db.ApiKey.Update().
		Where(entapikey.IdIn(ids...), entapikey.DateRevokedIsNil()).
		SetDateRevoked(at).
		SetDateUpdated(at).
		Exec(trusted); err != nil {
		return err
	}
	if _, err := pd.Record(ctx, db, cs, SignedOut, on); err != nil {
		return err
	}
	if q == nil {
		return nil
	}
	for _, id := range ids {
		if err := q.Record(ctx, bare.Server{Store: bare.Store{Db: db}},
			bare.Change{Method: SignedOut, By: app.ApiKeyService_Patch_FullMethodName, Key: id}); err != nil {
			return err
		}
	}

	return nil
}

// voided is [Voided] of a row read with what it asks.
func voided(v *app.ApiKey) bool {
	return Voided(v.GetSignIn(), v.GetDateCreated().AsTime(), Moment(v.GetHolder().GetDateInvalidated()))
}

// Ended says whether a key, read with what this asks and its holder's epoch,
// is one no more: revoked, past its end, or [Voided].
func Ended(v *app.ApiKey, now time.Time) bool {
	if v.GetDateRevoked() != nil || voided(v) {
		return true
	}
	u := v.GetDateExpired()

	return u != nil && !now.Before(u.AsTime())
}

// Moment is a timestamp as [Voided] reads an epoch, nil where it is unset.
func Moment(v *timestamppb.Timestamp) *time.Time {
	if v == nil {
		return nil
	}
	t := v.AsTime()

	return &t
}
