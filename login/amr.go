package login

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/frontdoor"
	rstr "github.com/lesomnus/roster/rstr"
)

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
// Each of the four places a login is accepted (`acceptLogin`):
//
//   - a browser Hydra remembers (`begin`, on `skip`): none, since nobody was
//     asked anything at this request;
//   - the form (`accept`): what roster said the sign-in the session is of
//     proved (`frontdoor.SignIn.Proved`), in the order it said it -- `password`,
//     or `password` and `totp`, or `password` and `recovery` where a recovery
//     code stood for the factor, so an app that wants the phone for a
//     sensitive act can tell;
//   - a provider's round trip (`callback`): `connection:<name>`, alone, only
//     where the provider says it authenticated them during this round trip
//     ([provedBy]); otherwise none;
//   - a code by itself (`again`), asked of somebody already signed in here:
//     `totp`, alone, since the code is all this request proved (below).
//
// # The words
//
// roster's own kinds, as `VouchFactor.kind` has them -- `password`, `totp`,
// `webauthn`, `recovery`, `link` -- unchanged and not mapped to RFC 8176's: what roster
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
//
// # A code by itself, of somebody already signed in
//
// Somebody this browser is signed in as here, whom a client asks to prove who
// they are again, is asked their authenticator app by itself, and the password
// is not typed again: the owner's word of 2026-12-18 (#757), since people with
// a password and a code both required of them are expected, and the password
// typed at every sensitive act is the worse half. All of these, and only then
// ([App.againFor]):
//
//   - the authorization request says `prompt=login`. `max_age` alone is not it,
//     as it is not for a provider;
//   - this browser holds a finished session of this app's, of the tenant the
//     challenge resolves to. Not of this challenge: the session is of an
//     earlier one, which is the point;
//   - roster still answers for it as that person (`reads`, as `begin` and
//     `accept` ask it);
//   - they have an authenticator app somebody confirmed: a `totp` row of
//     `MeService/Get`'s `credentials` that is not `unconfirmed`, the rows the
//     `credentials` claim is built from.
//
// `/flow` says so as `again`, and the page draws the code first, with the
// ordinary sign-in a press away. `POST /again` takes a code only for an app
// `/flow` offered, checks it with `VouchService/Verify`, about the session's
// person, and accepts the login
// with `["totp"]`. It mints nothing and changes no session: what was proved is
// a code typed now by somebody whose session here stood, and the token says
// that and no more. Anything else is the page as before, and a password there
// is followed by the code as ever.
//
// A security key is not asked by itself. It signs a challenge derived from an
// attempt, and an attempt is begun by proving what begins a sign-in, so it
// would take an attempt begun for somebody a door already knows, and a
// decision on what its wrong answers are counted against. Somebody whose only
// factor is a key is drawn the page and proves the password and the key.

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

// totp is roster's word for an authenticator app, as `VouchFactor.kind` has
// it: written here because this app imports no package of the server's.
const totp = "totp"

// recovery is roster's word for a set of recovery codes, which the
// `credentials` claim leaves out (`claims.go`): written here for [totp]'s
// reason.
const recovery = "recovery"

// errNotAgain is a request that asks nobody's code by itself: no
// `prompt=login`, or no finished session here of the flow's tenant. It is
// [frontdoor.ErrNotSignedIn] to whoever asks `errors.Is`, as a session roster
// no longer answers for is.
var errNotAgain = fmt.Errorf("%w: nobody here is to be asked a code by itself", frontdoor.ErrNotSignedIn)

// againFor is the person a login request may ask a code of by itself, and
// what roster answers of them as themselves: the first three of the package's
// four, and [errNotAgain] or [frontdoor.ErrNotSignedIn] where one does not
// hold. Anything else is roster not answering.
//
// The fourth, a confirmed authenticator app, is read from what this answers
// ([offered]), by `/flow` and by `POST /again` alike.
func (a *App) againFor(ctx context.Context, r *http.Request, v *loginRequest, o *tenant) (pdid.Id, *rstr.MeGetResponse, error) {
	if !prompted(v.Url, "login") {
		return pdid.Nil, nil, errNotAgain
	}

	s, ok := a.door.SignedIn(ctx, r)
	if !ok || s.Tenant != o.id {
		return pdid.Nil, nil, errNotAgain
	}

	me, err := a.reads(ctx, r, o, s.Who.String())
	if err != nil {
		return pdid.Nil, nil, err
	}

	return s.Who, me, nil
}

// againOf is `/flow`'s `again` for a login request: the person, by their
// alias and their name where they have one, and every authenticator app of
// theirs somebody confirmed, in the order roster lists them -- or nil, where
// nobody is to be asked a code by itself.
//
// Said to the browser that holds their session, about them and nobody else.
func (a *App) againOf(ctx context.Context, r *http.Request, v *loginRequest, o *tenant) (map[string]any, error) {
	_, me, err := a.againFor(ctx, r, v, o)
	if errors.Is(err, frontdoor.ErrNotSignedIn) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	factors := []map[string]string{}
	for _, c := range offered(me) {
		factors = append(factors, map[string]string{"kind": c.GetKind(), "name": c.GetName()})
	}
	if len(factors) == 0 {
		return nil, nil
	}

	again := map[string]any{"alias": me.GetAlias(), "factors": factors}
	if name := me.GetName(); name != "" {
		again["name"] = name
	}

	return again, nil
}

// offered is the authenticator apps of somebody's a code by itself may be of:
// each `totp` row of `MeService/Get`'s `credentials` that somebody confirmed,
// in the order roster lists them. The one rule both `/flow` offers by and
// `/again` takes by.
func offered(me *rstr.MeGetResponse) []*rstr.SignInCredential {
	vs := []*rstr.SignInCredential{}
	for _, c := range me.GetCredentials() {
		if c.GetKind() != totp || c.GetUnconfirmed() {
			continue
		}
		vs = append(vs, c)
	}

	return vs
}

// again is `POST /again`: a code by itself, of somebody already signed in
// here, and Hydra told it was proved.
//
// `{kind, name, secret}`, read to the size the second form's is. A kind that is
// not an authenticator app's is 400: a password is the form's, where the code
// follows it, and a security key signs an attempt's challenge, of which there
// is none here. Where any of the package's four does not hold it is 401, one
// answer for every reason, and Hydra is told nothing, so the challenge is
// still there for the form.
//
// # Only a factor `/flow` offered
//
// The fourth is held here, before roster is asked anything: the kind and the
// name posted are one of the apps `/flow` would say for this request
// ([offered]), or the answer is that 401 and `Verify` is not called. Roster's
// `Verify` takes a right code of an app nobody confirmed, and confirms it --
// that is how the account page's `/prove` confirms one -- so left to roster,
// a code by itself was taken for an app `/flow` would not have offered, and
// confirmed it on the way. One rule decides both what is offered and what is
// taken, and confirming an app stays the account page's.
//
// # What says it was proved
//
// `Verify`, with the app's own key in the flow's tenant, about the session's
// person, as the account app's `/prove` asks it -- and the kind in what roster
// answers was `satisfied`, whatever else the answer carries: for somebody
// with a password left it carries a continuation as well, which is dropped
// unused and expires. Not proved is 401. A wrong code is counted by roster on
// the authenticator app's row, since it is the first thing presented, and
// enough of them lock it for a while; a right one by itself does not clear the
// count, which a whole sign-in does.
//
// # What it does not do
//
// Mint, extend or change anything: this app's session is as it was, what it
// says was proved and what it was for included, and roster's delegation and
// its `date_authenticated` do not move. `Delegate` is not called. Nor is the
// way the browser came in forgotten, which is the form's to do: nobody signed
// in another way here.
func (a *App) again(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	challenge := r.URL.Query().Get(Challenge)

	var body struct {
		Kind   string `json:"kind"`
		Name   string `json:"name"`
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil || body.Kind != totp {
		http.Error(w, "no", http.StatusBadRequest)

		return
	}

	o, flowing := tenantOf(ctx)
	v, asked := loginOf(ctx)
	if !flowing || !asked {
		http.Error(w, "no", http.StatusUnauthorized)

		return
	}
	who, me, err := a.againFor(ctx, r, v, o)
	if err != nil {
		if errors.Is(err, frontdoor.ErrNotSignedIn) {
			http.Error(w, "no", http.StatusUnauthorized)

			return
		}
		a.broken(w, r, err)

		return
	}
	if !slices.ContainsFunc(offered(me), func(c *rstr.SignInCredential) bool { return c.GetName() == body.Name }) {
		http.Error(w, "no", http.StatusUnauthorized)

		return
	}

	res, err := a.vouch.Verify(withAt(ctx, o.at), rstr.VouchVerifyRequest_builder{
		Who:    rstr.VouchWho_builder{Id: who.Bytes()}.Build(),
		Kind:   body.Kind,
		Name:   body.Name,
		Secret: []byte(body.Secret),
	}.Build())
	if status.Code(err) == codes.PermissionDenied {
		// A door whose role in this tenant does not hold `Verify`: installed
		// in the tenant with the list of a release before this one
		// (`docs/login.md`, *A door for some tenants only*), and widened by
		// hand. Until then nobody is stuck: the page is told a code by itself
		// is not taken here, and draws the ordinary sign-in.
		slog.WarnContext(ctx, "login: a code by itself is not taken here: this door's role in the tenant does not hold "+
			rstr.VouchService_Verify_FullMethodName, "tenant", o.alias, "err", err)
		http.Error(w, "a code by itself is not taken here", http.StatusForbidden)

		return
	}
	if err != nil {
		a.broken(w, r, err)

		return
	}
	if !slices.Contains(res.GetSatisfied(), totp) {
		http.Error(w, "no", http.StatusUnauthorized)

		return
	}

	// A code typed now, and nothing else this request proved.
	to, err := a.admin.acceptLogin(ctx, challenge, who.String(), a.c.Remember, []string{totp})
	if err != nil {
		a.broken(w, r, err)

		return
	}

	writeJson(w, map[string]string{"redirect_to": to})
}
