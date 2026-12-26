// Package relay answers roster's own services at an app, for the person the
// app's session names. An app's page calls them at the app's own origin:
//
//   - `roster.ApiKeyService` is **the keys the person signed in has for this
//     app**, listed, read and ended.
//   - `roster.HolderService` is **who they are**: their row and their picture.
//   - `roster.EmailService` is **their addresses**, the ones somebody checked.
//
// # Why it is a package
//
// `standing`'s reason, D22's: the half that is the same in every app, written
// once and shipped as something apps import. A page of an app's where somebody
// sees the tokens they have and ends one was a service of the app's own, whose
// server asked roster as the app and narrowed the answer to the person its
// session names, and each app wrote that narrowing again (#808). And who the
// person signed in is, which is the first thing a page asks, was a message of
// each app's own, answered from a copy that a rename left wrong (#809).
//
// # Why it is not a proxy
//
// It passes no request on as it came. roster answers an app every key that is
// for it, whoever's (`server/core/apikey.go`): that is right for the app and
// wrong for a page somebody is signed in to, so a request handed over as it is
// would show one person everybody's keys and let them end any. Each call here
// is made to roster **as the app** ([Config.As]) and **about the person the
// app's session names** ([Config.Who]):
//
//   - `List` is asked with the person and the app in every filter, and answered
//     only where every key that came back is the person's and for this app.
//   - `Get` reads the key and answers it only where it is the person's and for
//     this app. Any other is `NotFound`, in the words a key that never was
//     gets, so the two read alike.
//   - `Revoke` reads it by the same rule first, and then ends it.
//   - `HolderService/Get` is what `person` reads of them, whether there is a
//     picture among it, `Portrait` is the picture, and `EmailService/List` is
//     what `standing`'s `Addresses` answers.
//
// **A reference to a holder names the person, or nothing.** Left out, or with no
// key set, it is the person, and so is their own identifier. Anything else, their
// own alias among it, is `PermissionDenied`, and roster is not asked.
//
// An app registers them on the server its page calls:
//
//	r, err := relay.New(relay.Config{Conn: conn, As: as, Who: who, App: "loft"})
//	rstr.RegisterApiKeyServiceServer(server, r.ApiKeys())
//	rstr.RegisterHolderServiceServer(server, r.Holders())
//	rstr.RegisterEmailServiceServer(server, r.Emails())
//
// # What `name` is
//
// The `name` of the row answered is **what they are called**, and not the name
// they were added with, which is what roster's own row says there: their display
// name, and where that is blank the name they were added with, as a token's
// `name` claim is. So a page draws `name`. One that reads
// `profile.display_name` first and `name` where it is blank, as roster's own
// pages do, is right too, since no display name is answered beside it.
//
// # A key made from the page
//
// [Relay.Minting] is an `http.Handler` of two requests, and not
// `ApiKeyService/Issue`: a key acts as the person, so it is theirs to make,
// which an app is not (`docs/apps.md`, *Giving an app's users API tokens*).
// They make it at roster's front door, by a terminal's sign-in (`terminal`)
// the app's server begins and polls: the page asks to begin, sends the person
// where they say yes, and asks until it is answered the key, once.
//
// Between the two the front door's code waits at the server ([Config.Pending]),
// since whoever holds it is handed the key; the page is given a handle that is
// nothing to anybody but the person who began it.
//
// And **a key is handed only to the person it is for**. A begin names nobody
// and the key is whoever's said yes, so somebody signed in at the app could
// send the address to another and be handed a key that acts as them. So roster
// is asked whose a key is before it is answered, and one that is anybody
// else's is ended.
//
// # What it does not do
//
// It mints no key itself. It writes nothing but the ending, answers for nobody
// but the person signed in -- an app's administrator, who ends anybody's, asks
// roster -- and for no app but its own. Every other method of a service is
// `Unimplemented`. And on the trail an ending is the app's write, since the app
// is who asked.
//
// No answer about a key holds more of the person than their identifier, or of the
// app than its identifier and alias, and the person's own row is the seven
// fields [Relay.Holders] names, whatever was selected: roster answers as the
// app, which may see more of both rows than is a page's to read.
//
// What roster refuses of the request passes as it is, code and words. What it
// refuses of the app -- its key is no good, or it does not hold
// [ApiKeysMethods] for itself -- is none of the person's doing, and
// is [ErrUnreachable] to them and roster's words in the app's log.
//
// It keeps two things: who the person is, which `person` keeps for ten minutes
// ([Config.People]), and a code that waits ([Config.Pending]). Every other call
// asks roster. It reaches roster only over the wire, with a
// `grpc.ClientConnInterface` the app dialed: an external roster's data plane, or
// the one an app runs in its own process, served on an in-memory listener; and
// roster's front door over HTTP.
package relay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	"github.com/lesomnus/roster/person"
	rstr "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/standing"
	"github.com/lesomnus/roster/terminal"
)

// ApiKeysMethods is what [Relay.ApiKeys] asks of roster; a list where
// [Config.Who] answers no tenant reads the person as well, which is
// `HolderService/Get` of [HoldersMethods].
var ApiKeysMethods = []string{
	rstr.ApiKeyService_Get_FullMethodName,
	rstr.ApiKeyService_List_FullMethodName,
	rstr.ApiKeyService_Revoke_FullMethodName,
}

// MintingMethods is what [Relay.Minting] asks of roster: whose a key is before
// it is answered, and the ending of one that is somebody else's.
var MintingMethods = []string{
	pdpb.TokenService_Introspect_FullMethodName,
	rstr.ApiKeyService_Erase_FullMethodName,
}

// HoldersMethods is what [Relay.Holders] asks of roster: the person's row and
// their picture.
var HoldersMethods = []string{
	rstr.HolderService_Get_FullMethodName,
	rstr.HolderService_Portrait_FullMethodName,
}

// EmailsMethods is what [Relay.Emails] asks of roster: the list of the person's
// addresses, and each of them.
var EmailsMethods = []string{
	rstr.EmailService_List_FullMethodName,
	rstr.EmailService_Get_FullMethodName,
}

// Methods is what an app holds at roster for everything here: [ApiKeysMethods],
// [MintingMethods], [HoldersMethods] and [EmailsMethods], in that order. An app
// that uses one part of the package takes that part's list and leaves out the
// others.
//
// How it holds each is not the same:
//
//   - `ApiKeyService`'s, **for itself** (`Binding.app`): the role
//     `app-administrator` names them, and an install binds it to the app for
//     itself where the app serves methods of its own (`roster app install
//     --serves`, or a document's `serves`). Held across the tenant instead, by
//     an install's `--allow`, a read answers the app's own keys and nobody
//     else's, so roster refuses what [Relay.ApiKeys] asks; and `Erase` ends
//     only the key of somebody who holds nothing at roster that the app does
//     not, so one an administrator approved would be left.
//   - `TokenService/Introspect`, **across the tenant**: it is payday's, and in
//     no role of roster's, so an install's `--allow` names it, or what a
//     document's release calls.
//   - `HolderService`'s and `EmailService`'s, **across the tenant** as well,
//     since they read its people. All four are in `standing.Methods`, so an app
//     that holds a session to roster holds them. One that does not is not told
//     so by roster, which answers it as it answers about somebody the app cannot
//     see, and the page is told there is no such person, no picture and no
//     address. The app's own log says it of the first: somebody is signed in, and
//     roster answers that they are nobody. Of the other two nothing tells it from
//     somebody who has none.
//
// A tenant's own key of the app's (`rt_`) lists what is used besides, since a key
// is held to its list.
var Methods = slices.Concat(ApiKeysMethods, MintingMethods, HoldersMethods, EmailsMethods)

var (
	// ErrNobody is what [Config.Who] answers where nobody is signed in. The
	// caller is answered `Unauthenticated` with this sentence, and roster is
	// not asked.
	ErrNobody = errors.New("nobody is signed in")

	// ErrUnreachable is a roster that could not be asked: it refused the app
	// (`Unauthenticated` or `PermissionDenied`), it was not there, it did not
	// answer within [Wait], it answered a list for the person with a row that is
	// not theirs, it said no tenant of theirs where [Config.Who] answered none
	// and one was needed, or the app's own [Config.As] failed, whose error is
	// found beside it -- and never where the caller's own context
	// ended first, which is the caller's doing. A caller is answered
	// `Unavailable` with this sentence alone, and nothing of roster's or the
	// transport's, which names where roster is dialed; the log says which it
	// was. A refusal of the app passed on would read as one of the person: a
	// page told `Unauthenticated` sends them to sign in again, for ever.
	// `person`'s value of the same meaning, in the same words. What roster
	// refuses of the request is an answer, and passes as it is.
	ErrUnreachable = errors.New("roster cannot be asked just now")
)

// Wait is how long roster has to answer one asking, within whatever time the
// caller has. `person`'s Wait. An ending is two askings, and each has it.
const Wait = 5 * time.Second

// wait is [Wait], which a test makes short.
var wait = Wait

// answer is an error whose status is the sentence of the package's value
// `says` and nothing else, around `err`, which says everything. `person`'s
// own, written again since neither package exports it.
type answer struct {
	code codes.Code
	says error
	err  error
}

func (e *answer) Error() string { return e.err.Error() }
func (e *answer) Unwrap() error { return e.err }

func (e *answer) GRPCStatus() *status.Status { return status.New(e.code, e.says.Error()) }

// Config is what an app says.
type Config struct {
	// Conn is roster: an external one's data plane, dialed the way the app
	// dials it, or the roster the app runs in its own process, over the
	// in-memory listener it serves it on.
	Conn grpc.ClientConnInterface

	// As is a context whose calls roster answers as the app's holder in the
	// tenant its people are in: `person.Config.As`, and an app hands the same
	// one to each.
	As func(ctx context.Context) (context.Context, error)

	// Who is the person the request's session names, and their tenant, as
	// roster knows them: a token's `sub` is the holder's identifier.
	// [ErrNobody] is nobody signed in, and any other error is the caller's
	// answer as it is -- but at [Relay.Minting], which is HTTP and answers 500
	// with the error in the log. It is asked first, on every call, and what it
	// answers is the whole of what holds a caller to what is their own: it reads
	// the app's session, and never something the page sent.
	//
	// The tenant is read by [Relay.ApiKeys]' `List` alone, which names the app
	// by its alias there. Zero is right for an app that does not know it, as one
	// that knows its tenant by alias does not, since a token of roster's issuer
	// does not say its identifier: it is then read off the person's own row,
	// which costs one read, kept for `person.Kept`, and is `HolderService/Get`
	// held across the tenant ([HoldersMethods]).
	//
	// A token's `sub` is read with `pdid.Parse`, which takes only an identifier
	// roster or payday made, and no UUID of another version: a test's stand-in
	// makes its people's with `pdid.New`.
	Who func(ctx context.Context) (holder, tenant pdid.Id, err error)

	// App is the app, by the alias it is installed under.
	App string

	// People is the app's own `person.People`, where it has one, so that
	// somebody is read once for the server and for the page. Nil is one made
	// here from Conn and As.
	People *person.People

	// Account is roster's front door, where a terminal signs in: its address as
	// the app's server reaches it and a person's browser opens it. The zero
	// value is none, and [Relay.Minting] then answers 501 to both requests, as
	// a front door with terminals switched off does.
	Account terminal.Account

	// Pending is where a code waits between the two requests of
	// [Relay.Minting]. Nil is this process's memory: a restart loses what was
	// begun, and the person begins again. An app with several replicas hands a
	// store of its own.
	Pending Pending
}

// Relay is roster's services as an app answers them to its page.
type Relay struct {
	conn grpc.ClientConnInterface
	as   func(context.Context) (context.Context, error)
	who  func(context.Context) (holder, tenant pdid.Id, err error)
	app  string
	wait time.Duration

	account  terminal.Account
	pending  Pending
	people   *person.People
	accounts *standing.Accounts
}

// New checks what an app said and answers with its relay.
func New(c Config) (*Relay, error) {
	switch {
	case c.Conn == nil:
		return nil, errors.New("relay: Conn: which roster to ask")
	case c.As == nil:
		return nil, errors.New("relay: As: who this app is at roster, and in which tenant")
	case c.Who == nil:
		return nil, errors.New("relay: Who: the person the app's session names, and their tenant")
	case c.App == "":
		return nil, errors.New("relay: App: which app this is, by the alias it is installed under")
	}

	r := &Relay{
		conn: c.Conn, as: c.As, who: c.Who, app: c.App, wait: wait,
		account: c.Account, pending: c.Pending, people: c.People,
	}
	if r.pending == nil {
		r.pending = newMemory()
	}
	var err error
	if r.people == nil {
		if r.people, err = person.New(person.Config{Conn: c.Conn, As: c.As}); err != nil {
			return nil, fmt.Errorf("relay: %w", err)
		}
	}
	// Asked for addresses alone, of which it keeps nothing, so there is nothing
	// to share with the app's own.
	if r.accounts, err = standing.New(standing.Config{Conn: c.Conn, As: c.As}); err != nil {
		return nil, fmt.Errorf("relay: %w", err)
	}

	return r, nil
}

// person is who is signed in.
func (r *Relay) person(ctx context.Context) (holder, tenant pdid.Id, err error) {
	holder, tenant, err = r.who(ctx)
	if errors.Is(err, ErrNobody) {
		err = &answer{codes.Unauthenticated, ErrNobody, err}
	}

	return holder, tenant, err
}

// themselves is the one rule for a reference to a holder: it names `holder`, who
// is signed in, by their identifier, or it names nobody: it is not there, or has no
// key set, as a page that builds one from nothing sends it. Any other is refused
// with `said`, rather than answered with the person's own: an answer about
// someone who was not asked about reads as theirs.
func themselves(holder pdid.Id, ref *rstr.HolderRef, said string) error {
	if !ref.HasKey() || bytes.Equal(ref.GetId(), holder.Bytes()) {
		return nil
	}

	return status.Error(codes.PermissionDenied, said+"; name nobody")
}

// ask makes one asking of roster, as the app and within [Wait]. What roster
// refuses of the request is answered as it is. The person presents nothing to
// roster here, so its `Unauthenticated` and `PermissionDenied` are of the app.
func ask[Req, Res any](ctx context.Context, r *Relay, call func(context.Context, Req, ...grpc.CallOption) (Res, error), req Req) (Res, error) {
	var none Res
	as, err := r.as(ctx)
	if err != nil {
		return none, failed(ctx, "roster could not be asked for the person signed in", err)
	}
	as, cancel := context.WithTimeout(as, r.wait)
	defer cancel()

	res, err := call(as, req)
	if err == nil {
		return res, nil
	}
	switch status.Code(err) {
	case codes.Unavailable, codes.DeadlineExceeded, codes.Canceled:
		return none, failed(ctx, "roster could not be asked for the person signed in", err)
	case codes.Unauthenticated, codes.PermissionDenied:
		return none, failed(ctx, "roster refused the app, asked for the person signed in", err)
	}

	return none, err
}

// failed is what an asking that roster did not answer, refused the app, or
// answered about somebody else, is: the caller's doing
// where the caller's own context ended, and a roster that could not be asked
// otherwise, with `said` and the error in the log, since the caller is told no
// more than that.
func failed(ctx context.Context, said string, err error) error {
	if ctx.Err() != nil {
		return &answer{status.FromContextError(ctx.Err()).Code(), ctx.Err(), fmt.Errorf("the call ended before roster answered: %w", ctx.Err())}
	}
	log.From(ctx).WarnContext(ctx, said, slog.Any("error", err))

	return &answer{codes.Unavailable, ErrUnreachable, fmt.Errorf("%w: %w", ErrUnreachable, err)}
}
