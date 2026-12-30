package keys

import (
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	app "github.com/lesomnus/roster/rstr"
)

// Voided says whether a key made at `made` was ended by its holder's epoch,
// `Holder.date_invalidated`, which is unset for nobody ever signed out
// everywhere. Only a sign-in is (`ApiKey.sign_in`): any other key is named and
// ended by name, and a sign-out everywhere leaves it as it is.
//
// # A comparison where a key is read, and no write
//
// It is how a delegation is ended by the same moment ([findDelegation]), a tie
// included: made in the instant of the sign-out is made before it. The moment
// is written by several verbs -- somebody signing out, an operator's
// `Invalidate`, a password issued or changed, a restore -- and one that had to
// visit the person's keys as well is one that could forget to.
//
// What a write would have given for nothing is that a list says so, so each
// read that shows somebody's keys asks this and answers the epoch as
// `date_revoked`: `ApiKeyService/Get` and `/List` (`server/core`),
// `HolderService/SignsIn`, `MeService/Get` and `roster key list`.
func Voided(signIn bool, made time.Time, epoch *time.Time) bool {
	return signIn && epoch != nil && !made.After(*epoch)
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
