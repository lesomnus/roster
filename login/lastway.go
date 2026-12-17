package login

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/frontdoor"
)

// The way they came last: a browser is sent on by the connection it last
// signed in through in this tenant, and where somebody ended that on purpose,
// or it did not work, the page waits for them.
//
// # Why
//
// `GET /login` draws the page whenever Hydra does not answer for the browser:
// after `remember`, after a `max_age` the client asked for, after a restart
// with no `login.seal`. Somebody whose company signs in at one directory
// presses the same button each time, and the directory, which still knows
// them, asks nothing. The press is all the page got out of them. A client can
// skip the page by naming the connection (`connectionNamed`), which is each
// client's to do and goes straight on after a sign-out too; this is the same
// redirect, made from what the browser did last rather than from what a
// client said.
//
// # What is remembered
//
// One cookie a tenant, `login_last_<tenant id>`, its value the connection's
// name, for thirty days from the last sign-in through it. It names nobody:
// which connection, and nothing of who.
//
// **Not sealed, because it is a hint and is believed as `connection=` is**:
// only through [App.offers], so it chooses among the tenant's own connections
// and nothing else, and a name the tenant no longer has is the page. Somebody
// who writes one by hand has pressed a button the page would have shown them.
//
// `login.remember: 0` says every flow is asked, and that stays true here: such
// an app neither writes this nor reads it.
//
// # What forgets it
//
//   - **A sign-out, every tenant's at once.** A sign-out names a subject and
//     often no tenant this app can tell, and what is lost is one press. A
//     logout Hydra was told yes to, silent or confirmed, whoever it is about:
//     unlike the session ([App.left]) forgetting this ends nothing. `GET
//     /signed-out`, which is where Hydra v26.2.0 sends a browser it has no
//     session for straight away, raising no challenge
//     (`consent/strategy_default.go`, `issueLogoutVerifier`), so it is the one
//     thing here that hears of that sign-out. And `DELETE /session`.
//   - **A round trip that did not end in a sign-in**, this tenant's: every
//     answer of `callback` but the sign-in, once the flow is known, and every
//     failure of `provider`. Otherwise somebody who picked the wrong account at
//     their provider is sent back to it by every retry, with no page to choose
//     on.
//   - **A sign-in by the form**, this tenant's, when Hydra was told: the way
//     they came last is then the form.
//
// And where this browser still holds a session here that roster no longer
// answers for ([App.cameLast]).

// lastCookie is the kind the way a browser came in last is kept in, one a
// tenant.
const lastCookie = "login_last_"

// lastFor is how long a browser keeps the way it came in, from the last
// sign-in through it.
const lastFor = 30 * 24 * 60 * 60

// last is the kind, as this deployment marks its cookies.
func (a *App) last() cookies {
	return cookies{prefix: lastCookie, insecure: a.c.InsecureCookie}
}

// remembers is whether this app keeps the way a browser came in at all.
func (a *App) remembers() bool { return a.c.Remember > 0 }

// cameBy remembers that this browser signed in at a tenant through a
// connection.
func (a *App) cameBy(w http.ResponseWriter, r *http.Request, tenant pdid.Id, connection string) {
	if !a.remembers() {
		return
	}
	a.last().set(w, r, tenant.String(), url.QueryEscape(connection), lastFor)
}

// forget is the way this browser came in at one tenant, forgotten.
func (a *App) forget(w http.ResponseWriter, tenant pdid.Id) {
	if !a.remembers() {
		return
	}
	a.last().drop(w, tenant.String())
}

// forgetAll is the way this browser came in at every tenant, forgotten: a
// sign-out.
func (a *App) forgetAll(w http.ResponseWriter, r *http.Request) {
	if !a.remembers() {
		return
	}
	a.last().dropAll(w, r)
}

// cameLast is the connection this browser is sent on to, for a login request
// Hydra did not answer and no client named a connection for, or false where
// the page is drawn.
//
// Not followed, and the page drawn, where:
//
//  1. the client asked that somebody be asked -- `prompt` has `login` or
//     `select_account`. Not `max_age`: a browser past it is sent on, and
//     what the issuer then stamps is what it stamps when the button is
//     pressed, since `max_age` is not a promise that somebody typed
//     something;
//  2. a round trip of this browser's is under way: another tab is at the
//     provider, or somebody came back from it with the browser's own *back*,
//     and the second has no other way to a choice;
//  3. this browser holds this app's session in this tenant and roster no
//     longer answers for it. The session and its delegation end at the same
//     moment by the clock, so one that opens with a delegation roster
//     refuses was ended by somebody -- signed out everywhere, ended from the
//     account page, suspended, erased -- which is a sign-out this browser had
//     not heard of, and this tenant's is forgotten too. No session, or one of
//     another tenant, says nothing. Roster not answering is the page, said in
//     the log as [App.offers] says its own;
//  4. there is no way remembered for this tenant, or it names a connection the
//     tenant does not offer.
//
// Read in that order but for the fourth's cookie, which is looked for first:
// with none there is nothing to follow, and nothing to ask roster about.
func (a *App) cameLast(ctx context.Context, w http.ResponseWriter, r *http.Request, v *loginRequest, o *tenant) (string, bool) {
	if !a.remembers() {
		return "", false
	}
	raw, ok := a.last().read(r, o.id.String())
	if !ok {
		return "", false
	}
	name, err := url.QueryUnescape(raw)
	if err != nil || name == "" {
		return "", false
	}

	if prompted(v.Url, "login") || prompted(v.Url, "select_account") {
		return "", false
	}

	if len(a.trips().names(r)) > 0 {
		return "", false
	}

	if s, ok := a.door.SignedIn(ctx, r); ok && s.Tenant == o.id {
		_, err := a.reads(ctx, r, o, s.Who.String())
		switch {
		case errors.Is(err, errRefused):
			a.forget(w, o.id)

			return "", false

		case err != nil && !errors.Is(err, frontdoor.ErrNotSignedIn):
			slog.WarnContext(ctx, "login: whether roster still answers for this browser's session could not be asked; drawing the page", "err", err)

			return "", false
		}
	}

	if !a.offers(ctx, o, name) {
		return "", false
	}

	return name, true
}

// toProvider sends the browser on to one of the flow's tenant's connections,
// as the page's button would: the way a client named, or the way the browser
// came last.
func toProvider(w http.ResponseWriter, r *http.Request, challenge, connection string) {
	http.Redirect(w, r, "/provider?"+url.Values{Challenge: {challenge}, "connection": {connection}}.Encode(), http.StatusSeeOther)
}
