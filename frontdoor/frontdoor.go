// Package frontdoor is the sign-in an app would otherwise write itself.
//
// D22 says what this is and why it is a package rather than a service: *the
// wish behind this is right -- somebody building an app wants to put up their
// brand and write their business logic, not to learn what a second factor
// costs. Handing them a store and a list of RPCs leaves the hardest, most
// security-shaped part of the job on their desk. The answer is to write that
// part and ship it as something they import. The answer is not to serve it.*
//
// # It is not roster, and the name is the point
//
// D22 again: *a login flow is not a list of people. Needing a second name is
// the signal that this is a second product in one repository rather than roster
// growing.* Everything here runs in the app's process, sets the app's cookie on
// the app's domain, and issues nothing roster does not.
//
// # What it carries, and what it deliberately does not
//
// D21 draws the line and this package is on both sides of it, once each:
//
//   - *which browser is mid-sign-in* is the **app's**, so this holds a cookie
//     and the string roster gave it, in the app's process;
//   - *what has been proved about this person* is **roster's**, so this holds
//     none of it -- no attempt state, no list of factors, no idea how many
//     steps there are.
//
// And the screen is nobody's business here. This answers what a second form
// needs to draw itself -- what is satisfied, what is available -- and never
// what to call it, which order to offer, or how many are enough. That is D21's
// three answers and three refusals, and the failure mode to watch for is a
// field that describes what to render: D22 says to refuse it however small it
// looks.
//
// # Why it was written last
//
// D24 §6, and its reason: *extracting first means guessing what to extract.
// What 4 and 5 turn out to need is the specification, and it is not knowable in
// advance.* So this is `examples/sso` after the screens were written, with the
// half that is the same in every app lifted out and the half that is that app's
// -- its provider, its pages, its enrolment policy -- left where it was.
//
// Two of those three moved later, and only for roster's **own** front doors:
// `arrives` is a `Connection` row turned into a relying party, with the
// enrolment policy beside it, because the account app and the Login App read
// the same rows and a second copy of that code drifts silently. It is a
// separate package rather than a file here for the reason its own comment
// gives: this one knows nothing about roster's entities on purpose. An app with
// a provider of its own still has one of its own.
package frontdoor

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/auth/authsession"
	"github.com/lesomnus/payday/frame"
	"github.com/lesomnus/payday/pdid"

	rstr "github.com/lesomnus/roster/rstr"
)

// ErrNotSignedIn is a request from a browser that has not finished.
//
// One error for a session that never existed, one that is half way, and one
// from a sign-in this package did not do -- because to a page they are one
// thing: there is no credential here to act with.
var ErrNotSignedIn = errors.New("frontdoor: this session cannot act for anybody")

// ErrUnknownHost is [Config.Tenant] saying this deployment serves nobody under
// the name the browser arrived at.
var ErrUnknownHost = errors.New("frontdoor: no operator here serves this name")

// Config is what an app has to say.
type Config struct {
	// Sessions is the app's own, on the app's domain. This package never makes
	// one: a cookie's name, its lifetime and whether it is `Secure` are
	// decisions about a deployment, not about signing in.
	Sessions *authsession.Sessions

	// Vouch is roster's sign-in flow, as this app authenticates to it: the two
	// forms that prove somebody and mint a delegation for them (`Delegate`,
	// `Accept`).
	Vouch rstr.VouchServiceClient

	// Delegation is roster's delegation surface, which is where a sign-out ends
	// one: `Revoke` moved onto the entity it was always about, off the sign-in
	// flow that mints them.
	Delegation rstr.DelegationServiceClient

	// Methods is what the delegation is minted with, and it is the list this
	// app's own screens need rather than the list the person holds. A
	// delegation narrows to the intersection, so asking for less than they may
	// do is free and asking for more buys nothing.
	//
	// Required. An empty one mints a credential that opens no door, which
	// roster refuses -- and refusing here says so before a person has typed a
	// password.
	Methods []string

	// Tenant answers which operator a request arrived at, from the host it
	// arrived under, by identifier or by alias: what `VouchWho.tenant` takes.
	//
	// Supplied rather than done here, because a deployment that serves one
	// operator knows the answer at build time and one that serves many asks
	// roster -- `FrontService.WhoseHost`, whose identifier is passed as it is
	// -- and both are a line the app writes.
	//
	// A name this deployment serves nobody under is [ErrUnknownHost], and that
	// is the only error a person is ever told "no" for. Everything else --
	// a roster that cannot be reached, a lookup that failed -- is this
	// deployment being broken, and is answered as broken. The distinction is
	// asked of the app because only the app knows which of its two answers is
	// which; getting it wrong in the safe direction costs a page saying
	// something is down, and in the other it costs somebody being told their
	// correct password was wrong.
	Tenant func(ctx context.Context, host string) (*rstr.VouchTenant, error)

	// TenantOf is the tenant a host is, by identifier, for an app where every
	// tenant has a name of its own -- the account app. Set, a session is held to
	// it: one signed in at another tenant's host is nobody here ([Door.Who],
	// [Door.Acting]). Left nil by an app at one name for every tenant, which
	// holds the tenant in its flow instead -- the Login App.
	TenantOf func(ctx context.Context, host string) (pdid.Id, error)

	// Half is how long a browser has to answer a second form.
	//
	// Shorter than roster's own hold on the attempt, so that this app is the
	// one that gives up first and the browser is told rather than finding out
	// from a refusal it cannot explain. Zero takes [HalfLife].
	Half time.Duration

	// Lifetime is how long a sign-in lasts: the delegation roster mints for it,
	// and so the session, which never outlives what it holds.
	//
	// This and not the store's own lifetime, which a session minted here never
	// reaches: `authsession` fills a session's expiry from the store only when
	// the session came without one, and every session here comes with the
	// delegation's. So a Login App whose store was set to Hydra's eight hours
	// signed people in for fifteen minutes, and every token Hydra issued without
	// a form for the rest of the eight carried `sub` and nothing else (#121).
	//
	// Zero takes roster's default, `keys.DelegateFor`, which is minutes -- right
	// for an app whose session is somebody at its own page, and wrong for one
	// whose session is read later by a flow nobody is watching.
	Lifetime time.Duration

	// For is what a sign-in made here is for, read from the request that
	// finishes it -- the first form, or the second -- and kept with the session
	// that request mints ([SignIn.For]).
	//
	// For an app whose sign-in is a step of something else. The Login App's
	// answers one of Hydra's challenges, and a session a form minted for one
	// challenge is not one to answer another with: a sealed cookie opens until
	// its own clock runs out, so without this the last sign-in a browser made
	// answered every flow raised after it. This package gives the answer no
	// meaning and compares it with nothing. It is the app's to read back and to
	// hold a request to, and the app's to keep small: it rides under the
	// session, which may be the cookie.
	//
	// Left nil by an app whose sign-in is for its own pages, the account app,
	// and then nothing is kept. A sign-in on a provider's word or a link's
	// ([Door.Accept], [Door.Redeem]) is not asked either: the app finishing one
	// is already where it was for.
	For func(r *http.Request) string

	// In is the context a call about a session is made in: the one handed
	// over, narrowed to the tenant the session is of.
	//
	// For an app whose one credential is narrowed call by call, to a tenant it
	// says each time -- the Login App's deployment key, with `roster-at`. What
	// such an app does while somebody signs in is narrowed by the request they
	// are signing in at. Ending a session is not always asked from inside one:
	// a sign-out that arrives through an issuer names a subject and no tenant,
	// so the revocation went out unnarrowed, was refused, and the delegation
	// outlived the cookie it had been ended with (#278). A session says which
	// tenant it is of, so [Door.End] asks this with that, whoever called it.
	//
	// Left nil by an app whose requests are already in a tenant -- the account
	// app, where the host is -- and then the context is used as handed over.
	In func(ctx context.Context, tenant pdid.Id) context.Context

	// Routed is where the people at an address typed into the first form sign
	// in, where the tenant says its domains' people sign in through their
	// domain's connection only (`TenantConfig.routed_only`) and the address's
	// domain names one: the connection, and the sentence the person is told.
	// Nil where the tenant does not say it, or the domain names nothing, and
	// the form goes on to roster as it would have.
	//
	// Asked before roster is, with the request's context, and only for what
	// was typed as an address. What it answers is about the domain and not
	// about anybody at it -- the same for every address of the domain, whoever
	// holds it or nobody -- and an address at such a domain signs nobody in by
	// a secret where the tenant says so, so the person is told where they sign
	// in rather than that their right password is a wrong one. Nobody was
	// tried, so nothing counts against anybody's lockout.
	//
	// The app's to supply, because what the tenant says is something the app
	// already holds (or does not) where its form arrives; a tenant that has
	// not said it must cost nothing here. Left nil, nothing is asked.
	Routed func(ctx context.Context, address string) (*Routed, error)

	// Issuer is what an authenticator app set up in a sign-in here shows in
	// its list (`VouchEnrolRequest.issuer`), for the request's context: the
	// name the person knows the place by, as the account page's own set-up
	// says it, so that somebody with accounts at two can tell the entries
	// apart. Nil, or empty, is roster's own default.
	Issuer func(ctx context.Context) string
}

// Routed is where the people at a typed address sign in instead of by a
// secret here: [Config.Routed]'s answer, which the first form answers `403`
// with, as `{"said": …, "connection": …}`.
type Routed struct {
	// Connection is the connection they sign in through, by the name a page's
	// providers carry, so that the page can offer it.
	Connection string `json:"connection"`

	// Said is the sentence the person is told.
	Said string `json:"said"`
}

// HalfLife is how long a half-signed-in browser has, when nothing says
// otherwise.
const HalfLife = 4 * time.Minute

// Door is the two forms and the credential they end in.
//
// It holds nothing of its own: what this app keeps for a browser -- the
// delegation it acts with, or the continuation it is half way through -- rides
// in the session, under [authsession.Session.Held], so that where the session
// lives is the one answer to how many replicas this app runs. A map beside the
// store was the earlier shape, and a sealed cookie has no map to be beside.
type Door struct {
	c Config
}

// New checks what an app said and answers with the door.
func New(c Config) (*Door, error) {
	switch {
	case c.Sessions == nil:
		return nil, errors.New("frontdoor: Sessions: the cookie is the app's, so the app makes it")
	case c.Vouch == nil:
		return nil, errors.New("frontdoor: Vouch: which roster this signs in against")
	case c.Delegation == nil:
		return nil, errors.New("frontdoor: Delegation: where a sign-out ends the delegation it minted")
	case len(c.Methods) == 0:
		return nil, errors.New("frontdoor: Methods: a delegation that allows nothing opens no door")
	case c.Tenant == nil:
		return nil, errors.New("frontdoor: Tenant: which operator a request arrived at")
	case c.Lifetime < 0:
		// Refused rather than read as the default, for `keys.Delegated`'s
		// reason: an app that computed a duration and got the sign wrong would
		// otherwise sign people in for a length of time nobody chose.
		return nil, errors.New("frontdoor: Lifetime: a sign-in cannot have already ended")
	}

	if c.Half <= 0 {
		c.Half = HalfLife
	}

	return &Door{c: c}, nil
}

// Guard holds a front door's own routes to two things a browser says of a
// request, and is what an app wraps its whole mux in.
//
// # No request from another origin changes anything
//
// [Door.Proxy] asks for a header a form cannot set, and that is what stops
// another site there. The routes an app writes by hand asked for nothing, and
// `SameSite=Lax` on the cookie was the whole of it -- which is about another
// **site**. Another host of the same registrable domain is the same site: the
// organisation's blog, a second app of the tenant's. Its form's POST carries
// the cookie, and a body is read here whatever its content type. So a form
// there approved a terminal's code as whoever was signed in, and the terminal
// was handed their key; and `POST /session`, which needs no cookie, signed a
// browser in as somebody of any site's choosing (#277).
//
// What a browser says is `Sec-Fetch-Site`, and before 2023 `Origin`; a method
// that only reads is not asked, and a request that says neither is not a
// browser's -- a terminal, an app -- and is let through, as it has no cookie
// to be carried along with (`net/http.CrossOriginProtection`, which is all of
// that rule).
//
// # And no page of it is drawn inside another's
//
// A page with one button on it -- *approve*, *delete my account* -- drawn
// invisibly inside somebody else's is that button pressed by a click meant for
// something else.
func Guard(next http.Handler) http.Handler {
	origin := http.NewCrossOriginProtection()
	origin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "this is asked by this site's own page, and by no other", http.StatusForbidden)
	}))

	return origin.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")

		next.ServeHTTP(w, r)
	}))
}

// Handler is `POST /session`, `POST /session/continue`, `POST /session/enrol`
// and `DELETE /session`.
//
// Mounted on the app's mux, beside the app's own pages. It is a handler and not
// a server, which is D22's whole shape: this runs where the browser already is.
func (d *Door) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /session", d.signIn)
	m.HandleFunc("POST /session/continue", d.finish)
	m.HandleFunc("POST /session/enrol", d.enrol)
	m.HandleFunc("DELETE /session", d.SignOut)

	return m
}

// Acting is the context a call to roster is made in, for this browser.
//
// The pair `roster-as` carries: this app's own credential, which the connection
// already attaches, and the person it is acting for. A browser that signed in
// some other way -- through a provider, where roster never checked a secret --
// has no delegation and gets [ErrNotSignedIn], which is a refusal rather than a
// quiet fall back to the app's own credential. That fall back is the mistake
// D23 exists to prevent, and it is the one an app makes by accident.
func (d *Door) Acting(ctx context.Context, r *http.Request) (context.Context, error) {
	_, token, ok := d.whole(ctx, r)
	if !ok {
		return nil, ErrNotSignedIn
	}

	return metadata.AppendToOutgoingContext(ctx, rstr.HeaderActing, token), nil
}

// Who is the person this browser is, or nothing.
//
// For a page that draws a name before it makes a call. It reads the session and
// not the delegation, so a browser half way through gets nothing -- which is
// the same answer [Door.Acting] gives and for the same reason.
func (d *Door) Who(ctx context.Context, r *http.Request) (pdid.Id, bool) {
	who, _, ok := d.whole(ctx, r)

	return who, ok
}

// A SignIn is a finished sign-in this browser still holds, as the app that made
// it reads it back: who signed in, at which tenant, and what the sign-in was
// for where the app said ([Config.For]) -- empty where it did not, and for a
// sign-in on a provider's word or a link's.
type SignIn struct {
	Who    pdid.Id
	Tenant pdid.Id
	For    string

	// Proved is what roster said this sign-in proved, in roster's words for it
	// and in the order it said them (`VouchVerifyResponse.satisfied`): a
	// password; a password and a code; a link. None for a session [Door.Accept]
	// minted, since roster verified nothing there -- the app checked the
	// provider, and says so itself where it reports what was proved.
	Proved []string
}

// SignedIn is [Door.Who] with the rest of what the session says of itself, for
// an app that answers for a sign-in rather than drawing a name: the Login App
// tells Hydra who signed in, and has to know the sign-in is the one this
// request is about.
//
// It reads the session and not the delegation, as [Door.Who] does. Whether the
// sign-in still stands is roster's to say, and an app that is about to act on
// one asks: a call made with [Door.Acting] is refused for a delegation that has
// ended, and nothing in a cookie is.
func (d *Door) SignedIn(ctx context.Context, r *http.Request) (SignIn, bool) {
	v, who, _, ok := d.held(ctx, r)
	if !ok {
		return SignIn{}, false
	}
	tenant, err := pdid.Parse(v.TenantId)
	if err != nil {
		return SignIn{}, false
	}

	return SignIn{Who: who, Tenant: tenant, For: v.Held[heldFor], Proved: strings.Fields(v.Held[heldProved])}, true
}

// whole is the signed-in session this request carries -- who, and the
// delegation this app acts with for them -- or nothing: no cookie, a dead
// session, or one that is only half way.
//
// # And a session is the tenant's it was signed in at
//
// Where every tenant has a name of its own ([Config.TenantOf]), a session is
// held to the tenant of the host it arrives at. A cookie is the browser's, so a
// session minted at one tenant's host arrived at another's and was read as
// signed in there: the proxy and roster refused what it asked, but the account
// app's `/claim` had a link minted and mailed.
func (d *Door) whole(ctx context.Context, r *http.Request) (pdid.Id, string, bool) {
	_, who, token, ok := d.held(ctx, r)

	return who, token, ok
}

// held is [Door.whole] with the session it was read from, for what is named
// after the session itself: the store a page keeps for it ([Door.Which]).
func (d *Door) held(ctx context.Context, r *http.Request) (authsession.Session, pdid.Id, string, bool) {
	v, err := d.c.Sessions.Read(ctx, d.keyOf(r))
	if err != nil {
		return authsession.Session{}, pdid.Nil, "", false
	}
	token := v.Held[heldToken]
	if token == "" {
		return authsession.Session{}, pdid.Nil, "", false
	}
	if d.c.TenantOf != nil {
		if here, err := d.c.TenantOf(ctx, r.Host); err != nil || here.String() != v.TenantId {
			return authsession.Session{}, pdid.Nil, "", false
		}
	}
	who, err := pdid.Parse(v.Id)
	if err != nil {
		return authsession.Session{}, pdid.Nil, "", false
	}

	return v, who, token, true
}

// Which is `GET /session` for an app whose page keeps a store: the session
// this browser holds, as payday names a store for it -- `authsession.Which`,
// its `identity` made by `authsession.IdentityOf` -- or 401 for none, and for
// one that is only half way.
//
// # Why a page asks
//
// A page's query layer says its store's name on every call
// (`authsession.IdentityHeader`), and [Door.Proxy] hands on only a call whose
// name is the session's: the cookie is every tab's, so whoever signed in last
// in any tab is who the next call is made as, and a page still holding the
// store of the one before is refused rather than reading this person's rows
// into it. The name is made of the session, which the page cannot read; so it
// asks here before it draws, and again whenever a call is refused.
//
// It is apart from [Door.Handler] because not every app that signs people in
// draws a store -- the Login App does not, and a route it mounted without
// using would be one its own contract has to keep.
func (d *Door) Which() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, _, _, ok := d.held(r.Context(), r)
		if !ok {
			http.Error(w, "nobody is signed in", http.StatusUnauthorized)
			return
		}

		w.Header().Set("content-type", "application/json")
		w.Header().Set("cache-control", "no-store")
		_ = json.NewEncoder(w).Encode(authsession.Which{
			Identity: authsession.IdentityOf(v),
			Id:       v.Id,
			TenantId: v.TenantId,
		})
	})
}

// keyOf is the session key this request carries.
//
// Through `Sessions.KeyOf` and never `r.Cookie`, and the difference is not
// pedantry: the cookie's **name** is unexported state on the `*Sessions`
// (`Insecure()` renames it), and `KeyOf` takes the last value of that name
// while `r.Cookie` takes the first. Two cookies of one name and the two halves
// resolve different sessions -- roster authenticating one browser while this
// app hands over another's credential.
func (d *Door) keyOf(r *http.Request) string {
	return d.c.Sessions.KeyOf(r.Header.Values("Cookie"))
}

// expires is when a delegation asked for now stops working: [Config.Lifetime]
// from now, or nothing, which is roster's default.
//
// Asked on every way in -- both forms, a provider's claim, a link -- because the
// session each of them mints carries this, and a way in that left it out would
// be a sign-in that lasts minutes beside three that last hours.
func (d *Door) expires() *timestamppb.Timestamp {
	if d.c.Lifetime == 0 {
		return nil
	}

	return timestamppb.New(time.Now().Add(d.c.Lifetime))
}

// signIn is the first form.
//
// Three answers and they are three status codes, which is what lets a page read
// this without a boolean in a body: **204** signed in, **200** one factor
// proved and more to prove, **401** everything else.
//
// The last one is one answer for a wrong password, an unknown person and
// somebody with no password at all -- which roster already took care to make
// one, and which this must not undo. A lockout is the exception roster reports
// and this does not pass on: a page saying "try again in fifteen minutes" would
// re-expose what the 401 is hiding.
//
// And a fourth, which hides nothing because it is about nobody: **403** for an
// address whose people sign in through their domain's connection only, where
// the tenant says so ([Config.Routed]), answered before roster is asked.
func (d *Door) signIn(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var body struct {
		Alias    string `json:"alias"`
		Address  string `json:"address"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}

	tenant, err := d.c.Tenant(ctx, r.Host)
	if err != nil {
		if errors.Is(err, ErrUnknownHost) {
			// Reached under a name this deployment does not serve. Same answer
			// as a wrong password: which of the two it was is not this
			// browser's to learn.
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}

		// Anything else is this deployment's, and saying "no" to it is the one
		// mistake `frontdoor.js` documents in as many words: *a proxy answering
		// 502 is not a wrong password, and a page that said 'no' to it sends
		// somebody to type their password again at a server that is down.* A
		// deployment that asks roster which operator serves a name -- which is
		// the deployment `FrontService` exists for -- turned its own outage
		// into a wrong password here, while the identical outage one call later
		// at `Delegate` answered 500 and read as broken.
		http.Error(w, "cannot sign in", http.StatusInternalServerError)
		return
	}

	// An address whose people sign in through their domain's connection, where
	// the tenant says they do: no secret is checked, and the person is told
	// where they sign in ([Config.Routed]). What was typed is an address where
	// the form said so, as roster's own pages do for anything with an `@` in
	// it, and where a page of a deployment's own sent one as `alias`, which no
	// alias holds -- so an alias, and an address at any other domain, go to
	// roster as before.
	typed := body.Address
	if typed == "" {
		typed = body.Alias
	}
	if d.c.Routed != nil && strings.Contains(typed, "@") {
		routed, err := d.c.Routed(ctx, typed)
		if err != nil {
			slog.ErrorContext(ctx, "frontdoor: where the people at a typed address sign in", "err", err)
			http.Error(w, "cannot sign in", http.StatusInternalServerError)
			return
		}
		if routed != nil {
			w.Header().Set("content-type", "application/json")
			w.Header().Set("cache-control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(routed)
			return
		}
	}

	who := rstr.VouchWho_builder{Tenant: tenant}
	if body.Address != "" {
		who.Address = body.Address
	} else {
		who.Alias = body.Alias
	}

	res, err := d.c.Vouch.Delegate(ctx, rstr.VouchDelegateRequest_builder{
		Who:         who.Build(),
		Secret:      []byte(body.Password),
		Methods:     d.c.Methods,
		DateExpired: d.expires(),
	}.Build())
	if err != nil {
		// A refusal roster made about the **request** rather than about the
		// person -- a method this app may not hand out, a tenant it may not
		// reach. Said to the log and not to the browser.
		http.Error(w, "cannot sign in", http.StatusInternalServerError)
		return
	}

	d.answer(w, r, res)
}

// finish is the second form.
func (d *Door) finish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var body struct {
		Kind   string `json:"kind"`
		Name   string `json:"name"`
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}

	key := d.keyOf(r)

	// Read, and only a half-session will do. A signed-in browser's delegation
	// rides in a session under the same cookie -- a browser has one or the
	// other -- so a second form that ended whatever it found would end a
	// delegation without revoking it: one stray POST, a retry, a page that
	// fires twice, and somebody's cookie still resolves while every call
	// answers that this session cannot act. Found once; a delegation is never
	// this call's to spend.
	//
	// `Read` is what enforces [Config.Half]: a half-session is minted to
	// expire that soon, and a dead session is no session.
	//
	// Ended before roster is asked, so this browser gets one attempt at the
	// second form per first form where the store keeps sessions. Where the
	// cookie is the store there is nothing to end, and roster's own rule --
	// a continuation is single-use -- is the whole of it.
	v, err := d.c.Sessions.Read(ctx, key)
	if err != nil || v.Held[heldContinuation] == "" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}
	_ = d.c.Sessions.End(ctx, key)

	res, err := d.c.Vouch.Delegate(ctx, rstr.VouchDelegateRequest_builder{
		Continuation: v.Held[heldContinuation],
		Kind:         body.Kind,
		Name:         body.Name,
		Secret:       []byte(body.Secret),
		Methods:      d.c.Methods,
		DateExpired:  d.expires(),
	}.Build())
	if err != nil {
		http.Error(w, "cannot sign in", http.StatusInternalServerError)
		return
	}

	if !res.GetVerified().GetOk() && res.GetVerified().GetContinuation() == "" {
		// A wrong code, an attempt that expired, one somebody else spent: one
		// answer, and the half-session is already gone -- so a wrong code
		// costs the first form again, which is where the lockout counts.
		http.SetCookie(w, d.c.Sessions.End(ctx, key))
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}

	// The old one is gone whatever comes next: a session's grant is written
	// when it is minted and nothing widens one, which is the right direction
	// for the one thing a session carries.
	d.answer(w, r, res)
}

// enrol sets an authenticator app up as a step of the sign-in this browser is
// half way through, where roster answered `enrol`: the tenant says a password
// is no way in on its own, and the person has no second factor to prove.
//
// Only a half-session will do, as at the second form, and for its reason: a
// signed-in browser's delegation rides under the same cookie. roster spends
// the attempt and answers a new one whose one factor is the app just set up;
// that one is kept in a half-session minted now, so the browser has
// [Config.Half] from here to type the first code at `/session/continue`, as
// it had after the first form. The answer is the seed and its URI, shown once,
// the factor the code is sent with, and the recovery codes roster made beside
// the app where the tenant lets its people keep a set.
//
// roster's no is **401**, and ends the half-session: the attempt is spent, and
// what is left is the first form again. A **403** is roster refusing the call
// itself -- an app whose role does not hold `VouchService/Enrol`, installed
// with an earlier release's list -- said to the log once, and to the page as
// what it says of an attempt it cannot finish.
func (d *Door) enrol(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	var body struct {
		Kind string `json:"kind"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}

	key := d.keyOf(r)
	v, err := d.c.Sessions.Read(ctx, key)
	if err != nil || v.Held[heldContinuation] == "" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}

	issuer := ""
	if d.c.Issuer != nil {
		issuer = d.c.Issuer(ctx)
	}

	res, err := d.c.Vouch.Enrol(ctx, rstr.VouchEnrolRequest_builder{
		Continuation: v.Held[heldContinuation],
		Kind:         body.Kind,
		Issuer:       issuer,
	}.Build())
	switch status.Code(err) {
	case codes.OK:
	case codes.PermissionDenied:
		slog.WarnContext(ctx, "frontdoor: an authenticator app is not set up in a sign-in here: this app's role does not hold "+
			rstr.VouchService_Enrol_FullMethodName, "tenant", v.TenantId, "err", err)
		http.Error(w, "a second factor is not set up here", http.StatusForbidden)
		return
	case codes.InvalidArgument:
		http.Error(w, "no", http.StatusBadRequest)
		return
	default:
		http.Error(w, "cannot sign in", http.StatusInternalServerError)
		return
	}

	next := res.GetVerified().GetContinuation()
	if next == "" {
		// A dead attempt, a spent one, one that is not this rule's: one
		// answer, and the first form again.
		http.SetCookie(w, d.c.Sessions.End(ctx, key))
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}

	_ = d.c.Sessions.End(ctx, key)
	_, cookie, err := d.c.Sessions.Mint(ctx, authsession.Session{
		Id:       v.Id,
		TenantId: v.TenantId,
		Grant:    frame.Grant{},
		Expires:  time.Now().Add(d.c.Half),
		Held:     map[string]string{heldContinuation: next},
	})
	if err != nil {
		http.Error(w, "cannot sign in", http.StatusInternalServerError)
		return
	}

	http.SetCookie(w, cookie)
	w.Header().Set("content-type", "application/json")
	w.Header().Set("cache-control", "no-store")
	// `codes` is the set of recovery codes roster made beside the app, where
	// the tenant lets its people keep one, and none where it does not: handed
	// on once, as the seed is, and kept nowhere here -- not in the
	// half-session, not in a cookie, not in a log line. The page shows them
	// once the first code is right.
	_ = json.NewEncoder(w).Encode(struct {
		Seed    string   `json:"seed"`
		Uri     string   `json:"uri"`
		Factors []factor `json:"factors"`
		Codes   []string `json:"codes"`
	}{
		Seed:    res.GetSeed(),
		Uri:     res.GetUri(),
		Factors: factorsOf(res.GetVerified().GetAvailable()),
		Codes:   append([]string{}, res.GetCodes()...),
	})
}

// SignOut ends both halves.
//
// Exported as well as routed, because an app has its own reasons to end a
// session -- signing out everywhere is one, and it is the one that would
// otherwise leave this app's own cookie alive after roster had been told the
// opposite.
//
// The delegation is **revoked** and not merely forgotten. Forgetting it leaves
// a live credential for that person in roster's table until its own clock runs
// out, which is what D23 said *revoking it is a delete* about.
func (d *Door) SignOut(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, d.End(r.Context(), r))
	w.WriteHeader(http.StatusNoContent)
}

// End is [Door.SignOut] without the answer: the session dropped, the delegation
// revoked, and the cookie that says so handed back rather than written.
//
// A seam rather than a second copy, because not every app ends a session by
// answering `DELETE /session`. A Login App finishes at a **redirect** -- the
// flow is over and Hydra holds what the browser came for -- and a handler that
// wrote 204 on the way there would win the response. Whatever writes the
// cookie, what happens to the delegation is the same and is here.
//
// And whoever calls it, the revocation is made in the tenant the **session**
// is of, where the app says how ([Config.In]): what the caller's request was
// about is not asked.
func (d *Door) End(ctx context.Context, r *http.Request) *http.Cookie {
	key := d.keyOf(r)

	// `Take` and not `Read`: dead or alive. A session that expired here first
	// is exactly the one whose delegation is otherwise left live in roster's
	// table until its own clock runs out, and the sign-out is the last thing
	// that will ever hold a reference to it.
	if v, err := d.c.Sessions.Take(ctx, key); err == nil && v.Held[heldToken] != "" {
		as := ctx
		if tenant, err := pdid.Parse(v.TenantId); err == nil && d.c.In != nil {
			as = d.c.In(ctx, tenant)
		}

		// Best effort, and after the local drop. A roster that cannot be
		// reached must not stop somebody signing out of this app; what is lost
		// is a row that expires on its own.
		//
		// Lost, and said. It was dropped without a word, and a revocation that
		// roster **refused** every time looked exactly like one that worked.
		if _, err := d.c.Delegation.Revoke(as, rstr.DelegationRevokeRequest_builder{Token: v.Held[heldToken]}.Build()); err != nil {
			slog.WarnContext(ctx, "frontdoor: a session was ended and its delegation was not revoked; it lives until its own clock runs out",
				"holder", v.Id, "tenant", v.TenantId, "err", err)
		}
	}

	return d.c.Sessions.End(ctx, key)
}

// answer mints the cookie the last call earned, and says which of the three
// this was.
func (d *Door) answer(w http.ResponseWriter, r *http.Request, res *rstr.VouchDelegateResponse) {
	ctx := r.Context()
	v := res.GetVerified()

	who, tenant, err := ids(v.GetHolder(), v.GetTenant())
	if err != nil {
		if c := v.GetContinuation(); c == "" && !v.GetOk() {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}

		http.Error(w, "cannot sign in", http.StatusInternalServerError)
		return
	}

	if c := v.GetContinuation(); c != "" {
		// Half way, which is a third answer and not a refusal.
		//
		// A session with an **empty grant**: the browser carries a cookie that
		// names nobody it may act as, and the continuation stays here. payday
		// anticipated the shape -- `Session.Expires` may be set by a `Verify`,
		// *which is how an app gives a short session to somebody who has not
		// finished a second factor.*
		_, cookie, err := d.c.Sessions.Mint(ctx, authsession.Session{
			Id:       who.String(),
			TenantId: tenant.String(),
			Grant:    frame.Grant{},
			Expires:  time.Now().Add(d.c.Half),
			Held:     map[string]string{heldContinuation: c},
		})
		if err != nil {
			http.Error(w, "cannot sign in", http.StatusInternalServerError)
			return
		}

		http.SetCookie(w, cookie)
		w.Header().Set("content-type", "application/json")
		w.Header().Set("cache-control", "no-store")
		w.WriteHeader(http.StatusOK)

		// What the second form needs to draw itself, and nothing else. Not how
		// many steps there are, not which to offer, not what to call them --
		// D21's three refusals, and D22 says to refuse the field that describes
		// what to render however small it looks. `enrol` is roster's word that
		// nothing is offered and what may be set up instead (`/session/enrol`),
		// set only then: a fact about the attempt, not a screen.
		_ = json.NewEncoder(w).Encode(struct {
			Satisfied []string `json:"satisfied"`
			Available []string `json:"available"`
			Factors   []factor `json:"factors"`
			Enrol     []string `json:"enrol,omitempty"`
		}{
			Satisfied: v.GetSatisfied(),
			Available: kindsOf(v.GetAvailable()),
			Factors:   factorsOf(v.GetAvailable()),
			Enrol:     v.GetEnrol(),
		})

		return
	}

	if !v.GetOk() || res.GetToken() == "" {
		http.Error(w, "no", http.StatusUnauthorized)
		return
	}

	_, cookie, err := d.c.Sessions.Mint(ctx, authsession.Session{
		Id:       who.String(),
		TenantId: tenant.String(),

		// Everything this person may do, which is what signing in at this app's
		// own page means. The delegation is narrower on purpose and they are
		// not the same thing: this grant is what the **session** allows against
		// this app, and the delegation is what this app may ask roster.
		Grant: frame.Whole(),

		// Never outliving what this app was given to act with: a session that
		// outlived its delegation would be somebody signed in to a page that
		// cannot be drawn.
		Expires: res.GetDateExpired().AsTime(),
		Held:    d.holds(r, res.GetToken(), v.GetSatisfied()),
	})
	if err != nil {
		http.Error(w, "cannot sign in", http.StatusInternalServerError)
		return
	}

	http.SetCookie(w, cookie)
	w.WriteHeader(http.StatusNoContent)
}

// holds is what a session a form finished keeps beside who it is: the
// delegation, what roster said the sign-in proved ([proving]), and what the
// sign-in was for where the app says ([Config.For]).
//
// Asked of the request that finished the sign-in, so of the second form where
// there is one: that is the request the delegation came back on, and the
// half-session before it names nobody yet.
func (d *Door) holds(r *http.Request, token string, proved []string) map[string]string {
	held := proving(token, proved)
	if d.c.For != nil {
		if v := d.c.For(r); v != "" {
			held[heldFor] = v
		}
	}

	return held
}

// proving is what a session minted on roster's `ok` keeps: the delegation, and
// what that answer says was satisfied, the kinds joined by a space -- a kind is
// a word of roster's, with no space in it. Kept where there is something to
// keep, so a session roster proved nothing for keeps no key for it.
func proving(token string, proved []string) map[string]string {
	held := map[string]string{heldToken: token}
	if len(proved) > 0 {
		held[heldProved] = strings.Join(proved, " ")
	}

	return held
}

// Accept signs somebody in on a claim this app has already checked, and holds
// the delegation beside the session exactly as a password sign-in does.
//
// # The seam D23 left, from the other side
//
// A sign-in through a provider never calls `Vouch`, so there was nothing for a
// delegation to ride back on -- and an app that minted its own session anyway
// ended up with a browser that is signed in and a `/me` that answers a refusal.
// `examples/sso` had exactly that, and its own comment said the exchange *is a
// decision nobody has taken*.
//
// It is taken: `Vouch.Accept`, D49. roster does not check the token -- being
// the relying party is what `connection.proto` decided roster is not -- so the
// app checks it and this hands the claim over.
//
// # Why it is here and not in the app
//
// Because everything after the claim is the part that is the same in every app
// that does this: the delegation, the session that must not outlive it, and the
// pair of headers a later call carries. That is what `frontdoor` is, and an app
// doing it itself is an app that gets the *must not outlive it* wrong once.
//
// # What the app still owns
//
// The exchange, the state parameter, and which tenant the browser arrived in.
// This takes the claim and nothing about the browser's journey to it.
func (d *Door) Accept(ctx context.Context, w http.ResponseWriter, c Claim) error {
	return d.AcceptChecked(ctx, w, c, nil)
}

// AcceptChecked is [Door.Accept] with one last check as the person being
// signed in. The callback receives the acting context for their new
// delegation. The browser still holds the previous session, if any.
// A refusal leaves the browser untouched and ends the unused delegation.
func (d *Door) AcceptChecked(ctx context.Context, w http.ResponseWriter, c Claim, check func(context.Context) error) error {
	_, err := d.accept(ctx, w, c, "", check)

	return err
}

// A Claim is who a provider said signed in, as this app checked it: which
// tenant it is answering for, the connection by its name, and the subject that
// connection names them by.
type Claim struct {
	Tenant   string
	Provider string
	Subject  string

	// Authenticated is when the provider says it authenticated them -- the ID
	// token's `auth_time` -- and zero when it did not say. It is what the
	// delegation minted for them carries as the moment they proved who they
	// are (`VouchClaim.authenticated`), and what deleting an account reads.
	Authenticated time.Time
}

// HandOn is [Door.Accept] that also asks roster for a **link**: one this app
// hands the browser, and the user console at `at` -- a name the person's own
// tenant answers at -- spends for a session of roster's own. The browser is
// signed in here as well, exactly as `Accept` signs it in, because the person
// arrived at this door and a door that checked somebody and kept no session
// would ask them again on the way back.
//
// What comes back is the link and nothing else this app should keep: it is
// for the browser, once, within minutes (`vouch.LinkAtFor`), and the one place
// it belongs is the redirect that carries it away. `VouchAcceptRequest.at`
// says what roster refuses -- a tenant that has named no front door, a name
// that is not the tenant's -- and both come back as errors here.
//
// The app owns two things this does not: which name to send the browser to,
// which it must have checked is the tenant's **before** the round trip to the
// provider (an open redirect with a way in attached is worse than one
// without), and the route at that name the link is delivered to.
func (d *Door) HandOn(ctx context.Context, w http.ResponseWriter, c Claim, at string) (string, error) {
	if at == "" {
		return "", ErrNotSignedIn
	}

	res, err := d.accept(ctx, w, c, at, nil)
	if err != nil {
		return "", err
	}
	if res.GetLink() == "" {
		return "", ErrNotSignedIn
	}

	return res.GetLink(), nil
}

// accept exchanges a verified claim for a delegation and issues the cookie
// once every check on that delegation has passed.
func (d *Door) accept(ctx context.Context, w http.ResponseWriter, c Claim, at string, check func(context.Context) error) (*rstr.VouchDelegateResponse, error) {
	if c.Provider == "" || c.Subject == "" {
		return nil, ErrNotSignedIn
	}

	id, err := pdid.Parse(c.Tenant)
	if err != nil {
		return nil, err
	}

	claim := rstr.VouchClaim_builder{
		Tenant:   id.Bytes(),
		Provider: c.Provider,
		Subject:  c.Subject,
	}
	if !c.Authenticated.IsZero() {
		claim.DateAuthenticated = timestamppb.New(c.Authenticated)
	}

	res, err := d.c.Vouch.Accept(ctx, rstr.VouchAcceptRequest_builder{
		Claim:       claim.Build(),
		Methods:     d.c.Methods,
		DateExpired: d.expires(),
		At:          at,
	}.Build())
	if err != nil {
		return nil, err
	}

	who, err := pdid.From(res.GetVerified().GetHolder())
	if err != nil {
		return nil, err
	}

	if check != nil {
		if res.GetToken() == "" {
			return nil, ErrNotSignedIn
		}
		as := metadata.AppendToOutgoingContext(ctx, rstr.HeaderActing, res.GetToken())
		if err := check(as); err != nil {
			if _, revokeErr := d.c.Delegation.Revoke(ctx, rstr.DelegationRevokeRequest_builder{Token: res.GetToken()}.Build()); revokeErr != nil {
				slog.WarnContext(ctx, "frontdoor: could not revoke an unused delegation", "holder", who, "tenant", id, "err", revokeErr)
			}
			return nil, err
		}
	}

	_, cookie, err := d.c.Sessions.Mint(ctx, authsession.Session{
		Id:       who.String(),
		TenantId: id.String(),

		// The same two as a password sign-in, and the same reasons: everything
		// this person may do against **this app**, and never outliving the
		// delegation this app was given to act with.
		Grant:   frame.Whole(),
		Expires: res.GetDateExpired().AsTime(),
		Held:    map[string]string{heldToken: res.GetToken()},
	})
	if err != nil {
		return nil, err
	}

	http.SetCookie(w, cookie)

	return res, nil
}

// What this app holds for one browser, under the session: one of two things.
//
// A **delegation** for somebody who has finished, and a **continuation** for
// somebody half way. A browser has exactly one at a time -- finishing swaps
// the second for the first -- and each is one string that means nothing
// outside roster: a delegation is a live row there until revoked, and a
// continuation is spent there, once. Neither is a copy of anything about the
// person, which is what [authsession.Session.Held] is for and what it is not.
//
// Under the session rather than in a map beside it, so that the answer to
// "how many replicas" is the store's alone -- and so that there is an answer
// at all when the store is the cookie (`authsession.Sealed`), which is how the
// account app runs. What that changes is said where it is paid: the second
// form and the sign-out.
//
// And beside a delegation, where the app said ([Config.For]): what the sign-in
// that earned it was for. Not about the person either -- it is about the
// sign-in, and is the app's own word handed back to it. And what roster said
// that sign-in proved, where it proved anything ([proving]): about the sign-in
// too, and roster's word handed back as it was said.
const (
	heldToken        = "token"
	heldContinuation = "continuation"
	heldFor          = "for"
	heldProved       = "proved"
)

func ids(holder, tenant []byte) (pdid.Id, pdid.Id, error) {
	who, err := pdid.From(holder)
	if err != nil {
		return pdid.Nil, pdid.Nil, err
	}

	at, err := pdid.From(tenant)
	if err != nil {
		return pdid.Nil, pdid.Nil, err
	}

	return who, at, nil
}

// factor is one second factor a page may offer, with what the page needs to
// offer it: for a security key, the credential identifier the browser has to
// be told to look for, and the challenge the key is to sign. `available` keeps
// the kinds alone, for the pages that read only that.
//
// The challenge is roster's, and is this attempt's (`vouch.ChallengeOf`). A
// page made one up, and this passed on whatever came back: an assertion was
// checked against the challenge written beside it, so one that had been seen
// once answered again (#275). It is handed to the page and is not the
// continuation, which stays here.
type factor struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Id        string `json:"id,omitempty"`
	Challenge string `json:"challenge,omitempty"`
}

func factorsOf(vs []*rstr.VouchFactor) []factor {
	out := make([]factor, 0, len(vs))
	for _, v := range vs {
		out = append(out, factor{Kind: v.GetKind(), Name: v.GetName(), Id: v.GetCredentialId(), Challenge: v.GetChallenge()})
	}

	return out
}

func kindsOf(vs []*rstr.VouchFactor) []string {
	out := make([]string, 0, len(vs))
	for _, v := range vs {
		out = append(out, v.GetKind())
	}

	return out
}

// Redeem spends a recovery link and signs the browser in as the person it was
// minted for, the way [Door.Accept] signs a browser in on a provider's word.
//
// The same shape and the same reason: roster proves the person (`Vouch.Redeem`
// checks the link and mints the delegation) and this package does the one
// thing that has to be done right once -- the session that must not outlive
// the delegation, and the pair of headers a later call carries. An app that
// did it itself gets the *must not outlive* wrong once.
//
// What the app owns is what the link was for: `Redeem` proves a mailbox, and
// whether that is enough to sign in, or only enough to hand the person a new
// password (`Credential.Issue`), is the app's policy and not this package's.
func (d *Door) Redeem(ctx context.Context, w http.ResponseWriter, token string) error {
	if token == "" {
		return ErrNotSignedIn
	}
	res, err := d.c.Vouch.Redeem(ctx, rstr.VouchRedeemRequest_builder{
		Token:       token,
		Methods:     d.c.Methods,
		DateExpired: d.expires(),
	}.Build())
	if err != nil {
		return err
	}
	v := res.GetVerified()
	if !v.GetOk() || res.GetToken() == "" {
		return ErrNotSignedIn
	}
	who, tenant, err := ids(v.GetHolder(), v.GetTenant())
	if err != nil {
		return err
	}

	_, cookie, err := d.c.Sessions.Mint(ctx, authsession.Session{
		Id:       who.String(),
		TenantId: tenant.String(),
		Grant:    frame.Whole(),
		Expires:  res.GetDateExpired().AsTime(),
		Held:     proving(res.GetToken(), v.GetSatisfied()),
	})
	if err != nil {
		return err
	}
	http.SetCookie(w, cookie)

	return nil
}
