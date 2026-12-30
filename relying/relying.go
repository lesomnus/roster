// Package relying is what a relying party of roster's issuer adds to payday's
// sign-in: the session a page signs somebody into is held to roster's word,
// and so is a token an API is handed.
//
// # Why it is a package
//
// payday ships the protocol: `authoidc.Page`, a page's relying party ending in
// an `authsession` session; `authoidc.Terminal`, a terminal's sign-in; and
// `authoidc.Blocked`, a question asked of each token an API is handed. What
// roster's manual asks of a relying party of **its** issuer, and no OIDC
// library can know, is one thing (`docs/relying-app.md`): somebody signed out
// everywhere, suspended, erased, or whose tenant closed, stops being served --
// and [standing] is how an app asks. Each of three apps wrote the join between
// the two by hand; a fourth had none, and a person suspended at roster went on
// calling it until their token ran out. This is the join, written once
// (#711, lesomnus/payday#476).
//
// # What it is
//
//   - [Session] is who a page lets in, given to `authoidc.WithPageSession`:
//     the ID token's `sub` read as a `Holder.id`, roster asked about them as
//     the app, and the session theirs -- the holder, their tenant, the whole
//     grant.
//   - [Held] wraps the handler `authsession.Sessions.Handler` answers, so that
//     each use of a session is held to roster's word, and a session roster
//     refuses is ended.
//   - [Withdrawn] is `authoidc.Blocked`'s question, answered by roster, for an
//     API that reads the issuer's tokens.
//   - [Api] is the whole handler of a server called from a terminal, which is
//     handed the issuer's tokens or roster's keys (#909).
//
// All of them ask through one [standing.Accounts], which keeps what roster said
// for [standing.HeldTtl] and drops it when roster's stream speaks of the
// person, so none of them is a call to roster on every request.
//
// # What it does not do
//
// It ends no session until that session is next used. payday's
// `authsession.Store` has no way to end an account's sessions, so a session
// roster refused is ended by [Held] the next time it is presented: the stream
// ([standing.Accounts.Follow]) drops what was kept of the person, the next use
// asks roster again, and that use is refused and the session forgotten.
//
// It cuts no open stream itself. payday checks an open stream's session again
// on its own clock (`authsession.Sessions.Recheck`), and that check, wrapped
// in [Held] as a call's is, comes here.
//
// It knows nothing of tenants by host. A `Page` is one origin, so an app at a
// name a tenant has is one `Page` a tenant, each with the [standing.Accounts]
// of that tenant.
//
// And it signs no terminal in: `authoidc.Terminal` holds the issuer's tokens and
// `terminal` a key of roster's, and the API either is presented to is [Api]'s.
//
// It reaches roster only through [standing], over the wire, and imports
// nothing of roster's server.
package relying

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/auth"
	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	"github.com/lesomnus/roster/standing"
)

// Session is who a page lets in: payday's PageSession, answered by roster.
//
// The ID token's `sub` is a `Holder.id` -- one person of one tenant, the
// Login App's answer to the issuer (`docs/login.md`, *What a token says of
// somebody*) -- and is read as one. A subject that is not one is refused: this
// issuer's subjects are roster's holders, and a token that names something
// else is not one of its.
//
// roster is asked about that holder as the app ([standing.Accounts.StandingOf],
// which is asked every time and kept nowhere). Nobody there is refused, and
// that is also somebody of a tenant this app does not serve, since the app
// asks as its holder in its own tenant and sees nobody else's. So is anybody
// suspended, erased, outside their access period or whose tenant is closed.
// An earlier sign-out leaves this new sign-in possible. If roster cannot
// answer, the error wraps `authoidc.ErrIssuerUnavailable` so the page
// can tell the person that sign-in is temporarily unavailable.
//
// What it answers is the holder, their tenant, and the whole grant: what
// somebody may call is the app's gate's to say at each call (`reach`), not
// the session's. It sets nothing else; payday fills
// `authsession.Session.DateAuthenticated` from `auth_time` and keeps the ID
// token.
//
// An app that lets in fewer -- only who holds a method of its own, say --
// wraps what this answers, and refuses there.
func Session(a *standing.Accounts) authoidc.PageSession {
	return func(ctx context.Context, s authoidc.PageSignedIn) (authsession.Session, error) {
		holder, err := pdid.Parse(s.IdToken.Subject)
		if err != nil {
			return authsession.Session{}, fmt.Errorf("relying: the ID token's subject is no holder's, and this issuer's subjects are roster's holders: %w", err)
		}

		st, err := a.StandingOf(ctx, holder)
		switch {
		case errors.Is(err, standing.ErrNoPerson):
			return authsession.Session{}, fmt.Errorf("relying: roster has nobody this app serves by the ID token's subject: %w", err)
		case errors.Is(err, standing.ErrUnreachable):
			return authsession.Session{}, fmt.Errorf("%w: %w", authoidc.ErrIssuerUnavailable, err)
		case err != nil:
			// The browser left while roster was asked: its doing, and no
			// refusal of anybody.
			return authsession.Session{}, err
		case !a.CanSignIn(st):
			return authsession.Session{}, errors.New("relying: roster says this holder is suspended, erased, outside their access period or their directory is closed")
		}

		return authsession.Session{
			Id:       holder.String(),
			TenantId: st.Tenant.String(),
			Grant:    frame.Whole(),
		}, nil
	}
}

// ended is what a call on a session roster refused is told: that the session
// ended, and not why -- the reason is the person's, and is on the log.
var ended = status.Error(codes.Unauthenticated, "the session has ended; sign in again")

// Held holds each use of a session to roster's word, and ends one roster
// refuses.
//
// `h` is the handler `sessions.Handler()` answers -- or `sessions.Recheck()`,
// for an open stream checked again -- and `a` asks roster as the app. For an
// identity `h` made, roster is asked whether the session, begun at the
// identity's `DateAuthenticated`, still holds ([standing.Accounts.Held]):
//
//   - Where roster refuses -- suspended, erased, signed out everywhere since
//     the session began, their tenant closed, or nobody there -- the session
//     is ended, so the store forgets it, and the call is `Unauthenticated`,
//     saying the session ended and not why. Why is said on the server's log at
//     `INFO`, once: the next call presents a session the store no longer
//     holds, which `h` refuses before anything here is asked.
//   - Where roster cannot be asked, the call is `Unavailable` and the session
//     is kept. What the caller is told is [standing]'s sentence and nothing
//     else: the address roster was dialled at, which roster's and the
//     transport's words name, is in the error's text for the app's log and
//     not in its status.
//   - Where `h` identified nobody, or failed, its answer passes as it is.
//
// A session with no `DateAuthenticated` -- an issuer that sent no
// `auth_time` -- is asked about as it is, as begun at the zero time: roster
// then refuses it if the person was ever signed out everywhere, which is the
// safe side.
func Held(h auth.Handler, a *standing.Accounts, sessions *authsession.Sessions) auth.Handler {
	return auth.HandlerFunc(func(ctx context.Context) (auth.Identity, error) {
		id, err := h.Handle(ctx)
		if err != nil {
			return id, err
		}

		holder, err := pdid.Parse(id.Id)
		if err == nil {
			err = a.Held(ctx, holder, id.DateAuthenticated)
			if err == nil {
				return id, nil
			}
			if !errors.Is(err, standing.ErrRefused) {
				// roster could not be asked, or the caller left: either is
				// answered as standing words it, and the session is kept.
				return auth.Identity{}, err
			}
		} else {
			err = fmt.Errorf("the session names no holder: %w", err)
		}

		if md, ok := metadata.FromIncomingContext(ctx); ok {
			if key := sessions.KeyOf(md.Get("cookie")); key != "" {
				sessions.End(ctx, key)
			}
		}
		log.From(ctx).InfoContext(ctx, "relying: a session roster refuses was ended", "holder", id.Id, "err", err.Error())

		return auth.Identity{}, ended
	})
}

// Withdrawn is authoidc.Blocked's question, answered by roster.
//
//	h = authoidc.Blocked(h, relying.Withdrawn(accounts))
//
// A token whose identity says when its person signed in (`DateAuthenticated`)
// is withdrawn where roster refuses what was issued to its holder then
// ([standing.Accounts.Held]): suspended, erased, signed out everywhere since,
// their tenant closed, or nobody there. What roster said is kept for
// [standing.HeldTtl] and dropped when the stream speaks of the person.
//
// A token that says no such time is held to roster with the present as its
// start: withdrawn where its holder is suspended, erased, of a closed tenant,
// or nobody, and not for a sign-out everywhere, since a start that is now is
// before no sign-out everywhere that has happened. roster's issuer puts
// `auth_time` in the ID token and not in the access token, so an API reading
// access tokens has no start to hold one to; taken as the zero time, every
// token of anybody ever once signed out everywhere would be withdrawn for ever
// after, which is a lock-out and not the safe side. A sign-out everywhere ends
// the issuer's grants -- the Login App has the issuer revoke them -- so no new
// token is minted from before it, and one already minted runs out within its
// own life. [Held], for a page's session, has the ID token's `auth_time` and
// holds it to the sign-out time as well. Both enforce the access period.
// [standing.Accounts.Held] keeps what roster said, so a token of somebody
// roster has nobody for costs one row of roster's access record per
// [standing.HeldTtl] even when used many times. The one
// thing the present costs: where this process's clock is behind roster's, a
// token is refused for that long after its person signs out everywhere, which
// errs to the side of refusing.
//
// A token whose subject is no holder's is withdrawn. Where roster cannot be
// asked it answers [standing]'s error, which is `Unavailable` with
// [standing]'s sentence alone, and the call is refused that way rather than
// as a bad token.
func Withdrawn(a *standing.Accounts) func(ctx context.Context, id auth.Identity) (bool, error) {
	return func(ctx context.Context, id auth.Identity) (bool, error) {
		holder, err := pdid.Parse(id.Id)
		if err != nil {
			return true, nil
		}

		began := id.DateAuthenticated
		if began.IsZero() {
			began = time.Now()
		}

		switch err := a.Held(ctx, holder, began); {
		case err == nil:
			return false, nil
		case errors.Is(err, standing.ErrRefused):
			return true, nil
		default:
			return false, err
		}
	}
}
