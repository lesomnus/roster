// Package relay answers roster's own services at an app, for the person the
// app's session names. An app's page calls `roster.ApiKeyService` at the app's
// own origin, and what answers is **the keys the person signed in has for this
// app**, listed, read and ended.
//
// # Why it is a package
//
// `standing`'s reason, D22's: the half that is the same in every app, written
// once and shipped as something apps import. A page of an app's where somebody
// sees the tokens they have and ends one was a service of the app's own, whose
// server asked roster as the app and narrowed the answer to the person its
// session names, and each app wrote that narrowing again (#808).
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
//   - `List` is asked with the person and the app in every filter.
//   - `Get` reads the key and answers it only where it is the person's and for
//     this app. Any other is `NotFound`, in the words a key that never was
//     gets, so the two read alike.
//   - `Revoke` reads it by the same rule first, and then ends it.
//
// An app registers it on the server its page calls:
//
//	r, err := relay.New(relay.Config{Conn: conn, As: as, Who: who, App: "loft"})
//	rstr.RegisterApiKeyServiceServer(server, r.ApiKeys())
//
// # What it does not do
//
// It mints no key: that is the person's own act, which an app is not
// (`docs/apps.md`, *Giving an app's users API tokens*). It writes nothing but
// the ending, answers for nobody but the person signed in -- an app's
// administrator, who ends anybody's, asks roster -- and for no app but its
// own. Every other method is `Unimplemented`. And on the trail an ending is
// the app's write, since the app is who asked.
//
// No answer holds more of the person than their identifier, or of the app than
// its identifier and alias, whatever was selected: roster answers as the app,
// which may see more of both rows than is a page's to read.
//
// What roster refuses of the request passes as it is, code and words. What it
// refuses of the app -- its key is no good, or it does not hold [Methods] -- is
// none of the person's doing, and is [ErrUnreachable] to them and roster's words
// in the app's log.
//
// It keeps nothing: each call asks roster. It reaches roster only over the
// wire, with a `grpc.ClientConnInterface` the app dialed: an external roster's
// data plane, or the one an app runs in its own process, served on an
// in-memory listener.
package relay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"

	rstr "github.com/lesomnus/roster/rstr"
)

// Methods is what an app holds at roster for everything here, and it holds them
// **for itself** (`Binding.app`): the role `app-administrator` names them, and
// an install binds it to the app for itself where the app serves methods of its
// own (`roster app install --serves`, or a document's `serves`). Held across the
// tenant instead, by an install's `--allow`, they reach the app's own keys and
// nobody else's, and roster refuses what is asked here. A tenant's own key of
// the app's (`rt_`) lists them besides, since a key is held to its list.
var Methods = []string{
	rstr.ApiKeyService_Get_FullMethodName,
	rstr.ApiKeyService_List_FullMethodName,
	rstr.ApiKeyService_Revoke_FullMethodName,
}

var (
	// ErrNobody is what [Config.Who] answers where nobody is signed in. The
	// caller is answered `Unauthenticated` with this sentence, and roster is
	// not asked.
	ErrNobody = errors.New("nobody is signed in")

	// ErrUnreachable is a roster that could not be asked: it refused the app
	// (`Unauthenticated` or `PermissionDenied`), it was not there, it did not
	// answer within [Wait], or the app's own [Config.As] failed, whose error is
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
	// answer as it is. It is asked first, on every call, and what it answers is
	// the whole of what holds a caller to their own keys: it reads the app's
	// session, and never something the page sent.
	Who func(ctx context.Context) (holder, tenant pdid.Id, err error)

	// App is the app, by the alias it is installed under.
	App string
}

// Relay is roster's services as an app answers them to its page.
type Relay struct {
	conn grpc.ClientConnInterface
	as   func(context.Context) (context.Context, error)
	who  func(context.Context) (holder, tenant pdid.Id, err error)
	app  string
	wait time.Duration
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

	return &Relay{conn: c.Conn, as: c.As, who: c.Who, app: c.App, wait: wait}, nil
}

// person is who is signed in.
func (r *Relay) person(ctx context.Context) (holder, tenant pdid.Id, err error) {
	holder, tenant, err = r.who(ctx)
	if errors.Is(err, ErrNobody) {
		err = &answer{codes.Unauthenticated, ErrNobody, err}
	}

	return holder, tenant, err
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

// failed is what an asking that roster did not answer, or refused the app, is: the caller's doing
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
