package login

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/roster/arrives"
	"github.com/lesomnus/roster/frontdoor"
)

// The other way in: an account at a provider, ending where the password ends.
//
// # Why it is the same ending
//
// `POST /accept` turns this app's own session into `acceptLoginRequest`. So
// does this, and by the same call -- the provider round trip replaces the two
// forms and nothing after them. What Hydra is told is a `Holder.id` either way,
// which is the whole reason the same person may sign in with Entra on Monday
// and a password on Saturday and be one `sub` to a product.
//
// # What is this app's and not `arrives`'
//
// The state parameter and the cookie that binds a browser to it, and the
// challenge. The challenge is the part no other front door has: the account app
// finishes at its own page, and this one has to come back to a flow Hydra
// started, so the challenge is remembered beside the tenant rather than put in
// the redirect -- a provider sends a browser only to a URL it was registered
// with, and one per flow is not that.

// stateCookie is the kind that binds a browser to the round trips it started,
// one a trip ([App.trips]).
const stateCookie = "login_state_"

// stateKey is how many of a state's characters name its cookie.
const stateKey = 16

// trips is the round trips' cookies: `login_state_<the state's first
// characters>`, each holding the whole state, and `__Host-` in front wherever
// cookies are `Secure`, which is everywhere but a development rig.
//
// # One a trip
//
// It was one cookie, `login_state`, so a second trip begun in the same browser
// overwrote the first, whose callback was then answered `no`. With the page in
// between nobody pressed two buttons in one second; a browser sent on by the
// way it came last (`lastway.go`) and restoring its tabs begins several trips
// at once. So each has its own, which its callback finds by the state it was
// handed and clears alone.
//
// **The name decides nothing.** The binding is what it was: the callback
// compares the whole value with the whole state, so a name two states share,
// or one written by hand, finishes no trip that is not this browser's.
//
// # `__Host-`
//
// The session's cookie has always had the prefix, so that another host of the
// same domain cannot write one over it. This one had not, and it is what a
// callback is held to: a host beside this one could set it, and with it choose
// which of its own round trips a browser's callback finished. The account app's
// took the prefix for that (#277, `account.App.stateName`); this is the same
// cookie one front door along (#278).
func (a *App) trips() cookies {
	return cookies{prefix: stateCookie, insecure: a.c.InsecureCookie}
}

// tripOf is the key a state's cookie goes by, or false for a state no round
// trip here began -- too short, or of characters `arrives.Nonce` does not
// write, which no cookie may be named by.
func tripOf(state string) (string, bool) {
	if len(state) < stateKey {
		return "", false
	}
	key := state[:stateKey]
	for _, c := range key {
		if !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_') {
			return "", false
		}
	}

	return key, true
}

// A flow is one round trip to a provider, started and not yet finished.
//
// `begun` is when it was, which is what a provider's word that it authenticated
// somebody is held against at the callback ([provedBy]).
type flow struct {
	tenant     *tenant
	trip       *arrives.Trip
	challenge  string
	client     string
	connection string
	begun      time.Time
}

// provider starts a sign-in through one of the tenant's providers.
//
// `?connection=entra` names it. Left out, an tenant with exactly one provider
// goes there and one with several is refused, because guessing would send
// somebody to a directory they are not in.
func (a *App) provider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	o, ok := tenantOf(ctx)
	if !ok {
		http.Error(w, "no", http.StatusBadRequest)

		return
	}

	// Every answer but the one that leaves for the provider forgets the way
	// this browser came in at this tenant: a round trip that did not begin is
	// one that did not end in a sign-in (`lastway.go`).
	name := r.URL.Query().Get("connection")
	if name == "" {
		cs, err := a.arrives.Connections(ctx, o.id)
		if err != nil || len(cs) != 1 {
			a.forget(w, o.id)
			http.Error(w, "connection: which provider", http.StatusBadRequest)

			return
		}
		name = cs[0].GetName()
	}

	state, err := arrives.Nonce()
	if err != nil {
		a.forget(w, o.id)
		a.broken(w, r, err)

		return
	}
	// The provider is asked to authenticate them again where the client asked
	// for somebody to be asked (`amr.go`), as `arrives` words it for that
	// provider. Read off the login request `inFlow` read, so Hydra is asked
	// once a request.
	again := false
	var clientID string
	if v, ok := loginOf(ctx); ok {
		again = prompted(v.Url, "login")
		clientID = v.Client.Id
	}

	key, _ := tripOf(state)
	trip, err := a.arrives.Begin(ctx, o.id, o.alias, name, a.origin(r), state, again)
	if err != nil {
		a.forget(w, o.id)
		if status.Code(err) == codes.NotFound {
			http.Error(w, "connection: no such provider here", http.StatusNotFound)

			return
		}
		a.broken(w, r, err)

		return
	}
	if !a.flows.Put(state, flow{
		tenant: o, trip: trip, challenge: r.URL.Query().Get(Challenge),
		client: clientID, connection: name, begun: time.Now(),
	}, 10*time.Minute) {
		// As many round trips are under way as this holds (`arrives.StatesHeld`).
		a.forget(w, o.id)
		w.Header().Set("retry-after", "30")
		http.Error(w, "too many sign-ins are under way here; try again in a moment", http.StatusServiceUnavailable)
		return
	}

	a.trips().set(w, r, key, state, 600)
	http.Redirect(w, r, trip.URL, http.StatusFound)
}

// callback finishes the round trip, and the flow with it.
//
// It carries no challenge of its own: every flow of a connection comes back to
// that connection's one registered URL, so which flow this is comes from the
// state and nowhere else -- and the connection the URL names has to be the one
// that flow went to (`arrives.Trip`).
func (a *App) callback(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	// This trip's cookie, found by the state it was handed and cleared alone:
	// another tab's trip is still under way. Cleared as it was set, since a
	// browser takes no `__Host-` cookie that is not `Secure`, a clearing one
	// included.
	state := r.URL.Query().Get("state")
	key, named := tripOf(state)
	if named {
		a.trips().drop(w, key)
	}
	held, ok := a.trips().read(r, key)
	if !named || !ok || held != state {
		// One answer for a missing cookie, a missing parameter and a mismatch:
		// saying which would tell whoever sent this browser how far they got.
		http.Error(w, "no", http.StatusBadRequest)

		return
	}
	f, ok := a.flows.Take(state)
	if !ok {
		http.Error(w, "no", http.StatusBadRequest)

		return
	}

	o := f.tenant
	as := withTenant(withAt(ctx, o.at), o)

	// Forget the previous connection on a failed round trip. An admitted
	// sign-in replaces it. A client denied access to this account leaves
	// the previous session and its connection alone.
	a.forget(w, o.id)

	who, err := a.arrives.Claim(as, f.trip, r)
	if err != nil {
		if errors.Is(err, arrives.ErrUnfinished) {
			a.broken(w, r, err)

			return
		}
		slog.WarnContext(ctx, "login: a provider's answer was refused",
			"tenant", o.alias, "err", err)
		http.Error(w, "no", http.StatusBadRequest)

		return
	}

	// Somebody this tenant has never seen is the one decision that is not
	// roster's and not this app's.
	holder, err := a.arrives.Known(as, a.c.Enrol, &who)
	if err != nil {
		if errors.Is(err, arrives.ErrUninvited) {
			http.Error(w, "this account has not been invited", http.StatusForbidden)

			return
		}
		if errors.Is(err, arrives.ErrUnlinked) {
			// Somebody the tenant has, whose first link is not this app's to
			// write: they hold more than it does. A refusal like the one
			// above, and not this app failing -- `arrives` has said in the
			// log what an administrator links.
			http.Error(w, "this account is known here and is not linked yet; "+
				"an administrator of your organisation has to link it for you", http.StatusForbidden)

			return
		}
		if errors.Is(err, arrives.ErrAnotherAccount) {
			// Their address is somebody's here who signs in through this
			// provider already, by another account: a refusal too, and not
			// one this app can end by linking.
			http.Error(w, "somebody here already signs in with another account at this provider, under the address this one carries; "+
				"an administrator of your organisation has to say which account is theirs", http.StatusForbidden)

			return
		}
		if errors.Is(err, arrives.ErrOutsideWindow) {
			http.Error(w, "this account is not available for sign-in", http.StatusForbidden)

			return
		}
		if errors.Is(err, arrives.ErrErased) {
			// Somebody erased, whose account at the provider and whose proved
			// address are theirs until they are forgotten: a refusal too, and
			// not this app failing. One sentence whichever of the two they
			// were found by, and nothing of who they were -- `arrives` has
			// said that in the log, for whoever ends it.
			http.Error(w, "this account was deleted here; "+
				"an administrator of your organisation can bring it back, or let it go", http.StatusForbidden)

			return
		}
		var routed *arrives.Routed
		if errors.As(err, &routed) {
			// Somebody of a domain whose people sign in here through another
			// connection, where the tenant says they do: a refusal too, and
			// the page says which connection.
			http.Error(w, routed.Sentence(), http.StatusForbidden)

			return
		}
		a.broken(w, r, err)

		return
	}

	// What the tenant fills their profile with, where it has nothing --
	// which is the tenant's to say, and is nothing unless it said so. After
	// `Known`, so it is about somebody this tenant has; and never a reason to
	// refuse them, which is why a failure is only said.
	if err := a.arrives.Fill(as, holder, who); err != nil {
		slog.WarnContext(ctx, "login: the profile was not filled",
			"provider", who.Provider, "holder", holder.String(), "err", err)
	}

	// The session, for the same reason the password half has one: the consent
	// hop reads this person's record **as them** to fill the token's claims,
	// and there is no other credential here that may.
	var checked *checkedLogin
	err = a.door.AcceptChecked(as, w, frontdoor.Claim{
		Tenant: o.id.String(), Provider: who.Provider, Subject: who.Subject, Authenticated: who.Authenticated,
	}, func(acting context.Context) error {
		me, err := a.readAs(acting, holder.String())
		if err != nil || f.challenge == "" {
			return err
		}
		// Ask as the nominee, before replacing the browser's session.
		// A refusal here also retires the unused delegation.
		checked, err = a.checkLogin(ctx, o, f.client, me)
		if err != nil {
			omitCookie(w, a.last().name(o.id.String()))
		}
		return err
	})
	if err != nil {
		if errors.Is(err, errAdmissionDenied) {
			to, err := a.admin.refuseLogin(ctx, f.challenge, "access_denied", admissionDenied)
			if err != nil {
				a.broken(w, r, err)
				return
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		if errors.Is(err, frontdoor.ErrNotSignedIn) {
			http.Error(w, "this account is not available for sign-in", http.StatusForbidden)
			return
		}
		// A domain's person through a connection that is not theirs, where
		// their tenant says they sign in through their own: roster's refusal,
		// and a page, not this login failing. Any other refusal of `Accept`
		// is answered as it was -- somebody suspended among them.
		if routed, ok := arrives.RoutedBy(err); ok {
			http.Error(w, routed.Sentence(), http.StatusForbidden)

			return
		}
		a.broken(w, r, err)

		return
	}

	// A round trip somebody started at this page rather than from a flow --
	// there is no challenge to answer and nothing to redirect to but the app.
	if f.challenge == "" {
		a.cameBy(w, r, o.id, f.connection)
		http.Redirect(w, r, "/", http.StatusSeeOther)

		return
	}

	// What the provider proved at this request, where it said it asked them
	// during this round trip, and nothing otherwise (`amr.go`).
	to, err := a.acceptLogin(ctx, f.challenge, checked, provedBy(f, who.Authenticated))
	if err != nil {
		a.broken(w, r, err)

		return
	}

	a.cameBy(w, r, o.id, f.connection)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// origin is where a provider sends the browser back under: `Base` if the
// deployment named one, else this request's own origin. Each connection's
// redirect is a path of its own beneath it (`arrives.Trip`), which is what a
// deployment registers with that provider:
// `https://login.example.com/callback/<tenant>/<connection>`.
//
// One origin for every tenant, unlike the account app's -- which has a host per
// tenant and derives it per request. Hydra sends every browser to this app
// under one name, so a host per tenant would be a name this app does not have;
// the tenant is a path segment instead, and which flow a callback belongs to is
// the state's to say.
func (a *App) origin(r *http.Request) string {
	if a.c.Base != nil {
		return a.c.Base.String()
	}
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}

	return scheme + "://" + r.Host
}
