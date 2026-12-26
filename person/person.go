// Package person is the third thing an app keeps asking roster, beside
// `standing` and `reach`: who somebody is, for a screen -- their alias, what
// they are called, their title, their department and whether there is a
// picture of them -- asked with one read and kept for a while.
//
// # Why it is a package
//
// `standing`'s reason, D22's: the half that is the same in every app, written
// once and shipped as something apps import. Every app built on roster draws
// people on its pages, and each answered who they are its own way: a copy made
// when somebody first arrived and never read again, an alias of the app's own
// invention, a whole row of somebody read for four fields of it (#715). This is
// the read written once -- selecting what a screen draws and no more, kept as
// long as a name on a screen may be old, and answering as `standing` answers
// when roster cannot be asked.
//
// # What it is, and what stays the app's
//
//   - [People.Of] is who somebody is, asked with `HolderService/Get` and kept
//     for [Kept]; [People.Recheck] drops one person, for an app that knows
//     better.
//
// It has no stream of its own. A rename is not heard: roster's stream wakes
// nobody for one (`docs/baseline.md`, `TestNobodyIsWokenForARename`), so there
// is nothing to follow for it, and a name on a screen may be [Kept] old.
// Somebody suspended or erased is `standing`'s to say, and an app that follows
// `standing`'s stream wires the two by hand -- the function it hands
// `Accounts.Follower` calls [People.Recheck] for the account it is told of:
//
//	accounts.Follower("app.roster", func(ctx context.Context, st standing.Standing) error {
//		people.Recheck(st.Holder)
//		// … and whatever else the app does when somebody's standing changes.
//		return nil
//	})
//
// So does an app that renamed somebody itself, on the roster in its own
// process or over the wire. Nothing here imports `standing`: an app that
// draws names and holds no session asks this alone.
//
// It does not decide who is a person. A holder that is an app's or a front
// door's (`rstr.Holder.NoPerson`) is answered as any holder is, with its alias
// and its name; an app that leaves such holders off a page reads their labels
// itself.
//
// Not here: a picture's bytes (`HolderService/Portrait`, which
// `standing.Methods` holds and a page asks of its own method;
// [Person.Portrait] says whether there is one to ask for), a list of people or
// a search, and the row an app makes of somebody the first time it sees them.
//
// It reaches roster only over the wire, with a `grpc.ClientConnInterface` the
// app dialed: an external roster's data plane, or the one an app runs in its
// own process, served on an in-memory listener. `docs/relying-app.md` is the
// page.
package person

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/otx/log"
	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/pdpb"

	rstr "github.com/lesomnus/roster/rstr"
)

// Person is who somebody is, for a screen.
type Person struct {
	Id     pdid.Id
	Tenant pdid.Id
	Alias  string

	// Name is what they are called: their profile's display name, and where
	// that is blank the name they were added with. It is the rule a token's
	// `name` claim follows -- `called` in `server/me/me.go`, which the Login App
	// fills the claim from -- so an app draws somebody by the name its issuer
	// says (`TestANameIsTheOneATokenSays`). The display name is what every
	// write that renames somebody writes; the name they were added with
	// nothing changes.
	Name string

	Title      string
	Department string

	// Portrait is their picture as roster's row refers to it
	// (`Holder.portrait.variants`): each file's digest and size and its sides
	// in pixels, ascending by width as roster keeps them, and nothing of the
	// image. None is somebody with no picture.
	Portrait []Picture
}

// Picture is one file of somebody's picture: what a page keeps it by, and how
// large it is. The bytes are `HolderService/Portrait`'s to answer.
type Picture struct {
	Digest string // "sha256:" and sixty-four hexadecimal digits
	Size   int64  // in bytes

	Width, Height uint32
}

// own is `p` with nothing in it that what is kept of somebody holds too, so
// that whoever is answered may write to it.
func (p Person) own() Person {
	p.Portrait = slices.Clone(p.Portrait)

	return p
}

// Methods is what an app's role at roster holds for everything here: one
// read of a person (`HolderService/Get`), which `standing.Methods` holds
// already.
var Methods = []string{
	rstr.HolderService_Get_FullMethodName,
}

var (
	// ErrNoPerson is somebody roster does not have: never there, erased or
	// forgotten -- or in a tenant the app's holder cannot see, which is the
	// same answer from where the app asks. It is an answer, and kept as long
	// as one. A caller handed it is answered `NotFound` with this sentence
	// alone. `standing`'s value of the same meaning, in the same words.
	ErrNoPerson = errors.New("no such person")

	// ErrUnreachable is a roster that could not be asked: it refused the app,
	// it was not there, it did not answer within [Wait], or the app's own
	// [Config.As] failed, whose error is found beside it -- and never where
	// the caller's own context ended first, which is the caller's doing. A
	// caller handed it is answered `Unavailable` with this sentence alone, and
	// nothing of roster's or the transport's, which name where roster is
	// dialed. `standing`'s value of the same meaning, in the same words.
	ErrUnreachable = errors.New("roster cannot be asked just now")
)

// answer is an error this package returns: a gRPC status of the package's
// choosing, whose message is the sentence of the package's value `says` and
// nothing else, around `err`, which says everything -- roster's words and the
// transport's among them -- for the app's log, and holds the package's values,
// roster's error and the app's own for [errors.Is] and [errors.As].
//
// The returned error is itself the status, so that gRPC reads the package's
// and not the one roster answered with, which it would find through wrapping:
// an app may hand what it is answered to its own caller as it is, and the
// caller reads neither roster's refusal nor where roster is dialed. An app
// that wraps it before it returns it has chosen its own words. `standing`'s
// own, written again since neither package exports it.
type answer struct {
	code codes.Code
	says error
	err  error
}

func (e *answer) Error() string { return e.err.Error() }
func (e *answer) Unwrap() error { return e.err }

func (e *answer) GRPCStatus() *status.Status { return status.New(e.code, e.says.Error()) }

// nobody is roster saying it has nobody by that identifier.
var nobody error = &answer{codes.NotFound, ErrNoPerson, ErrNoPerson}

// Kept is how long who somebody is, as roster said it, is believed before it
// is asked again -- and that roster has nobody by them, which is an answer
// too. Ten minutes, and not `standing`'s thirty seconds, for two reasons.
// A name on a screen may be minutes old: nothing is decided by it, and a
// rename is heard by no stream, so asking more often only brings the same
// lateness nearer. And each asking is a row of roster's access record, since
// an alias and a name are personal (`docs/relying-app.md`): how long an
// answer is kept is how many rows an app writes about somebody it draws --
// one in ten minutes, however often a page draws them once it has an answer.
// Askings that begin together, before the first of them is answered, each
// ask: nothing here makes one wait on another, as nothing in `standing` does.
const Kept = 10 * time.Minute

// Retry is how long a roster that could not be asked is not asked again
// about the same person, so that one that is down, or one that takes calls
// and says nothing, is not asked once per name drawn. `standing`'s HeldRetry.
const Retry = 5 * time.Second

// Wait is how long roster has to answer one asking, within whatever time the
// caller has: a roster that takes the call and says nothing is one that could
// not be asked ([ErrUnreachable]) once it is over, rather than a page waiting
// out its caller's whole deadline for a name. `standing`'s HeldWait.
const Wait = 5 * time.Second

// wait is [Wait], which a test makes short.
var wait = Wait

// Config is what an app says.
type Config struct {
	// Conn is roster: an external one's data plane, dialed the way the app
	// dials it, or the roster the app runs in its own process, over the
	// in-memory listener (`bufconn`) it serves it on.
	Conn grpc.ClientConnInterface

	// As is a context whose calls roster answers as the app's holder in the
	// tenant its people are in -- `standing.Config.As`, and an app hands the
	// same one to each. Its error is a roster that could not be asked, and
	// passes through as it is.
	As func(ctx context.Context) (context.Context, error)

	// Log is where a roster that could not be asked is said, once each time
	// it is asked and fails. Nil is the logger the context carries.
	Log *slog.Logger

	// Now is the clock what is kept is aged by. Nil is `time.Now`.
	Now func() time.Time
}

// People is who an app's people are, as roster says it: asked when one is
// drawn, and kept for [Kept].
type People struct {
	conn   grpc.ClientConnInterface
	as     func(context.Context) (context.Context, error)
	logger *slog.Logger
	now    func() time.Time
	wait   time.Duration

	// What roster answered about each person [People.Of] was asked about, and
	// when; and how many times anything kept was dropped, which is what tells
	// an answer from one given before a drop.
	mu      sync.Mutex
	known   map[pdid.Id]kept
	dropped uint64
}

type kept struct {
	p   Person
	err error
	at  time.Time
}

// New checks what an app said and answers with its people.
func New(c Config) (*People, error) {
	switch {
	case c.Conn == nil:
		return nil, errors.New("person: Conn: which roster to ask")
	case c.As == nil:
		return nil, errors.New("person: As: who this app is at roster, and in which tenant")
	}

	p := &People{
		conn:   c.Conn,
		as:     c.As,
		logger: c.Log,
		now:    c.Now,
		wait:   wait,
		known:  map[pdid.Id]kept{},
	}
	if p.now == nil {
		p.now = time.Now
	}

	return p, nil
}

func (p *People) log(ctx context.Context) *slog.Logger {
	if p.logger != nil {
		return p.logger
	}

	return log.From(ctx)
}

// failed is what an asking of roster that failed answers: the caller's doing
// where the caller's own context ended, and a roster that could not be asked
// otherwise -- whatever ended it, [Wait] among them.
func failed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return &answer{status.FromContextError(ctx.Err()).Code(), ctx.Err(), fmt.Errorf("the call ended before roster answered: %w", ctx.Err())}
	}

	return &answer{codes.Unavailable, ErrUnreachable, fmt.Errorf("%w: %w", ErrUnreachable, err)}
}

// selected is what [People.Of] reads of a holder: its tenant, its alias, its
// name, its profile and its portrait -- the identifier comes with every row --
// and nothing else. A portrait on the row is digests and sizes, and nothing of
// the image. Never the whole row, which carries the app's `data`, a banner and
// the directory's word of them besides.
func selected() *rstr.HolderSelect {
	return rstr.HolderSelect_builder{
		Tenant:   rstr.TenantSelect_builder{}.Build(),
		Alias:    proto.Bool(true),
		Name:     proto.Bool(true),
		Profile:  proto.Bool(true),
		Portrait: proto.Bool(true),
	}.Build()
}

// pictures is what a row's portrait refers to: its variants, and nothing of the
// original or the crop, which are for whoever edits it. A file referred to by
// anything but a digest is not one roster writes, and is left out.
func pictures(v *pdpb.EditableImage) []Picture {
	var out []Picture
	for _, i := range v.GetVariants() {
		ref := i.GetFile().GetRef()
		if ref.GetDigest() == "" {
			continue
		}
		out = append(out, Picture{Digest: ref.GetDigest(), Size: ref.GetSize(), Width: i.GetWidth(), Height: i.GetHeight()})
	}

	return out
}

// ask is who somebody is now, asked of roster and kept nowhere.
func (p *People) ask(ctx context.Context, who pdid.Id) (Person, error) {
	as, err := p.as(ctx)
	if err != nil {
		return Person{}, failed(ctx, err)
	}
	as, cancel := context.WithTimeout(as, p.wait)
	defer cancel()
	v, err := rstr.NewHolderServiceClient(p.conn).Get(as, rstr.HolderGetRequest_builder{
		Ref:    rstr.HolderRef_builder{Id: who.Bytes()}.Build(),
		Select: selected(),
	}.Build())
	if err != nil {
		if status.Code(err) == codes.NotFound {
			return Person{}, nobody
		}

		return Person{}, failed(ctx, err)
	}
	// Whose they are is drawn beside them and decides nothing, so a tenant
	// the answer did not carry is left zero rather than refused.
	tenant, _ := pdid.From(v.GetTenant().GetId())
	profile := v.GetProfile()
	name := profile.GetDisplayName()
	if name == "" {
		name = v.GetName()
	}

	return Person{
		Id:         who,
		Tenant:     tenant,
		Alias:      v.GetAlias(),
		Name:       name,
		Title:      profile.GetTitle(),
		Department: profile.GetDepartment(),
		Portrait:   pictures(v.GetPortrait()),
	}, nil
}

// Of is who somebody is, by what roster said of them: kept for [Kept], and
// that roster could not be asked for [Retry]. Nobody there -- never there,
// erased, or out of the app's sight -- is [ErrNoPerson], an answer kept as
// long as one; a roster that could not be asked is [ErrUnreachable]; and a
// call that ends while roster is asked is told so, and nothing is kept of it,
// as `standing` learned from Loft. An answer roster gave while
// [People.Recheck] dropped something is not kept either, since it may be from
// before the drop; the next call asks. What is answered is the caller's own,
// and writing to it changes nothing kept.
//
// Each asking is one `HolderService/Get` selecting what [Person] holds, and
// one row of roster's access record (`TestAReadOfSomebodyIsOneRowInKept`).
func (p *People) Of(ctx context.Context, who pdid.Id) (Person, error) {
	now := p.now()
	p.mu.Lock()
	v, ok := p.known[who]
	dropped := p.dropped
	p.mu.Unlock()
	answered := v.err == nil || errors.Is(v.err, ErrNoPerson)
	fresh := ok && (answered && now.Sub(v.at) < Kept || !answered && now.Sub(v.at) < Retry)
	if fresh {
		return v.p.own(), v.err
	}

	r, err := p.ask(ctx, who)
	if err != nil && !errors.Is(err, ErrNoPerson) && !errors.Is(err, ErrUnreachable) {
		// The caller's doing, and nothing is kept of it.
		return Person{}, err
	}
	if errors.Is(err, ErrUnreachable) {
		p.log(ctx).WarnContext(ctx, "roster could not be asked who somebody is", slog.String("holder", who.String()), slog.Any("error", err))
	}
	p.mu.Lock()
	if p.dropped == dropped {
		p.known[who] = kept{p: r, err: err, at: now}
	}
	p.mu.Unlock()

	return r.own(), err
}

// Recheck drops what is kept of somebody, so that the next [People.Of] asks
// roster rather than believing what it said up to [Kept] ago: for an app that
// knows better -- it renamed them itself, or `standing`'s follower told it
// they were suspended or erased.
func (p *People) Recheck(who pdid.Id) {
	p.mu.Lock()
	delete(p.known, who)
	p.dropped++
	p.mu.Unlock()
}
