package login

import "time"

// Asked again, and what the token says was proved.
//
// # The rule, in one sentence
//
// `amr` is what was proved at this request, in roster's words for it; a request
// answered from memory, or on the word of a provider that did not say it asked
// them now, proved nothing and says none.
//
// So an app before a sensitive act sends the browser through the authorization
// endpoint with `prompt=login`, and its check is one: `amr` is there, and holds
// what it wanted. `auth_time` alone is not that check -- it is the moment the
// issuer was answered, which a provider that still knew somebody answers
// without asking them anything (#757).
//
// # Who says it
//
// Each of the three places a login is accepted (`acceptLogin`):
//
//   - a browser Hydra remembers (`begin`, on `skip`): none, since nobody was
//     asked anything at this request;
//   - the form (`accept`): what roster said the sign-in the session is of
//     proved (`frontdoor.SignIn.Proved`), in the order it said it -- `password`,
//     or `password` and `totp`;
//   - a provider's round trip (`callback`): `connection:<name>`, alone, only
//     where the provider says it authenticated them during this round trip
//     ([provedBy]); otherwise none.
//
// # The words
//
// roster's own kinds, as `VouchFactor.kind` has them -- `password`, `totp`,
// `webauthn`, `link` -- unchanged and not mapped to RFC 8176's: what roster
// checked is said in the words it checked it by. A provider's sign-in is
// `connection:` and the connection's name. A connection's name has an alias's
// grammar and could be `totp`, and the prefix is what keeps the two apart, as
// the `identities` claim joins `<provider>:<subject>` (`claims.go`); a name has
// no colon in it, so whoever reads one splits it at the first.
//
// # Asking again
//
// A round trip begun for a challenge whose authorization request has `prompt`
// with `login` asks the provider to authenticate them again, as `arrives` words
// it for that provider: `max_age=0` to an OpenID provider, `prompt=login` to
// Microsoft. Google's and GitHub's take no such request and are sent nothing
// for it, so a sign-in through them says when the provider last asked, or
// nothing, and the token carries no `amr` unless that was during this round
// trip. `select_account` is not a request to ask again, and nor is `max_age`,
// whatever its value: neither promises that somebody typed something.

// clockApart is how far behind this app's clock a provider's may say it
// authenticated somebody and be taken as having done it during the round trip.
//
// The provider's clock and this one's are two clocks: `auth_time` is written by
// the provider, and the moment the round trip began by this app. A provider
// that says it authenticated them within the minute before the trip began is
// taken as now; one whose clock is further behind says nothing, which is the
// refusing side -- a token with no `amr` is an app deciding what to do, and one
// with an `amr` nobody earned is an app misled.
const clockApart = time.Minute

// provedBy is what a provider's round trip proved at this request: its
// connection, where the provider says it authenticated them (`authenticated`,
// its `auth_time`) no earlier than the trip began less [clockApart], and none
// where it said nothing or an earlier time.
func provedBy(f flow, authenticated time.Time) []string {
	if authenticated.IsZero() || authenticated.Before(f.begun.Add(-clockApart)) {
		return nil
	}

	return []string{"connection:" + f.connection}
}
