// Package sync is the stream an app holds open to hear that a decision it made
// has stopped being good.
//
// # What it is, in one sentence
//
// A `Holder` watch with almost everything taken out. Every fact it carries is a
// column on that row, and item 4 says why an app should not watch the row
// instead: *a `Holder` changes for reasons nobody needs to hear about.*
//
// # Why it is not HolderService
//
// It reads `Holder` rows, so *Overlay before service* asks whether it is a
// `Holder.Sync` overlay rather than a service of its own.
//
// The answer is **not** that a layer could not do the projection. It could:
// payday generates exactly that shape -- `secretCredential.Watch` hands the
// sink a stream whose `Send` rewrites every item -- and a layer holding a map
// per subscriber is no different in kind from the one this package keeps. That
// argument stood here for a while and it is the *the generated verb answers the
// wrong thing* tell, which is never a wall.
//
// The answer is what an app has to be able to **ask for**. A payday watch
// subscribes to rows: every filter must carry a reference, they are resolved to
// a fixed set of ids before the stream opens, and a row that comes to match
// afterwards is one nothing ever tells the stream about. That is deliberate --
// an equality on a field names a set that moves, and the alternative is a
// walled read per subscriber for every write to the entity. What an app wants
// here is *everybody who signs in, including whoever signs in next*, which is
// not a set of rows and cannot be made into one.
//
// So this is not a projection of a subscription an app could have made. It is a
// subscription an app could not make, whose cost is bounded by how many people
// change rather than by how many people there are -- which is the one case
// *Overlay before service* leaves to a service, and the paragraph it requires
// so that a service which could not write it is the smell caught instead of
// shipped.
//
// Beside that, and smaller: the generated `Watch` carries the whole row and
// every change to it. This carries the person's standing, including both
// schedule bounds, and their tenant's closing. It reports changes to those
// facts and swallows a rename or a re-label.
//
// # How it knows what changed, without being told
//
// In general an RPC cannot say what moved. `watch.Next` answers with
// the method the **call** was dispatched under, so a stamp moved by
// `HolderService/Disable` and one moved by `MeService/SignOutEverywhere` arrive
// under different names, and a write made on the way to somewhere else -- the
// holder that comes with a new tenant -- under a third. A table of those names
// is a table that is wrong the day somebody adds an RPC, and wrong silently.
//
// So it compares state. The facts are columns. The stream keeps what it
// last sent for each person and can then say which of them moved. That is the
// model the watch machinery is built on -- *a stream of state gets cheaper when
// it falls behind, which a stream of deltas cannot* -- applied one level up:
// it keeps just the stamps that affect standing. The row version travels
// with the event for consumers ordering concurrent reads. It changes on
// every edit and has no part in the comparison.
//
// # And the first time it hears about somebody
//
// Ordinarily it sends the facts with no reason, or remembers and says
// nothing where none is set.
//
// The reason is missing because there is nothing to compare against and so no
// movement to name. The facts go anyway: they are what the event carries, they
// are true, and an app diffs them against the session it is holding, which it
// has to do regardless.
//
// The first draft sent **nothing** on first sight, to keep a rename of a
// long-suspended person from waking anybody. That was a hole rather than a
// nicety: a suspension landing just after an app connects is the first thing
// this stream hears about that person, and so was the one event it swallowed.
//
// A first sight with no stamps set normally stays silent. A Schedule
// that clears the last bound is worth sending even then. A consumer may
// have read the previous bound separately and set a timer for it.
//
// # And somebody it cannot read
//
// The read answers `NotFound`, which is also what it answers for somebody in a
// tenant this caller cannot see -- and the first draft of this took every one
// of them for the second, sending nothing. That swallowed the erasure of
// anybody nothing had been written about since the stream opened, which is
// most people: an erasure is usually the only thing that happens to somebody
// in a week, so it is very often the first thing a stream hears of them.
//
// So the two are told apart by the wall's own rule, applied past the wall that
// now hides the row ([Erased]): an erased row in a tenant this caller may see
// is the fact this stream exists to carry, and is sent with its own stamps.
// Anybody else is still nobody's business -- including somebody this stream
// had told about, who was taken for erased the moment a read of them came back
// empty, whatever hid them. And only `NotFound` means either: a read that
// failed for any other reason is not news about the person, and ends the
// stream, which a client already treats as having missed things.
//
// # And a tenant, which is everybody in it
//
// A tenant closing (`TenantService.Close`, #98) is a decision about everybody
// in it at once, and what an app holds is sessions for **people**. So it is
// heard as one event for each person the caller may see, each carrying their
// tenant's `date_closed` beside their own stamps, compared like the others,
// rather than as an event about the tenant that
// every app would need a second index to act on. `sync.proto` says the same
// from the other side.
//
// That means this stream listens to tenants as well as to people: a change to
// a tenant's row is read, and when its closing moved, its people are read
// through the wall and each is told like any other write about them. Which
// costs a list of the tenant's people when a tenant moves, and nothing when a
// tenant is renamed: what is compared for a tenant is the one stamp.
//
// # And what somebody may call
//
// The other half of what an app holds, which `HolderService/Reaches` answers
// and a role, a binding or a membership changes -- none of them a column on the
// person. So a write to one of those is read for who it reaches ([Reached]):
// the person a binding or a membership names, everybody in the group a binding
// names, everybody a role reaches by any of those, everybody in a group or on a
// team that was erased. Each of them the caller may see is told, with their
// facts as they are and `SYNC_REASON_REACH`, once per batch and not at all
// when a fact of theirs moved in it -- an event about them is already on its
// way, and an app drops what it knew of somebody on any event.
//
// It compares nothing, unlike the facts. Whether what a person reaches
// really moved is the policy asked about everybody a role is bound to, at every
// write to the role; and remembering what was sent would be remembering what
// they reach, which this stream never sends. So a rename of a role wakes its
// people, who are asked about once more -- a call each, for a write nobody
// makes often -- and the facts are never touched by it: the memory those
// are compared against is left as it was, so a fact that moved is still told
// by an event of its own, which an app holding sessions waits for. Recorded
// there, a stamp this read early -- written after the batch was taken, its own
// event still to come -- would have been compared against itself and said
// nothing.
//
// # And a tenant's names
//
// A `Host` written, proved or let go of is a name a product is now served at,
// or no longer, and what follows the names -- the Login App registering a
// callback at the issuer (#708) -- has to hear it. So a write to one is read
// for whose it is, through the wall, and an erased one as an erased person is
// ([LetGo]), so that letting go of a name is heard by whoever could see it.
// Each tenant whose names a batch wrote is told once, as `SYNC_REASON_NAMES`
// with no `holder`: an event about nobody, which every follower of the people
// passes by. It carries no names, and no facts: an app that cares asks.
//
// # And what it costs
//
// One entry per person this stream has heard about, for as long as it is held.
// Bounded by how many people change while an app is connected, which is the
// same bound the generated `Watch` has on its own `Seen`.
package sync

import (
	"context"
	"errors"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/payday/pdid"
	"github.com/lesomnus/payday/watch"

	"github.com/lesomnus/roster/internal/ent"
	"github.com/lesomnus/roster/internal/ent/holder"
	"github.com/lesomnus/roster/internal/ent/tenant"
	app "github.com/lesomnus/roster/rstr"
	"github.com/lesomnus/roster/server/bare"
	"github.com/lesomnus/roster/server/pd"
)

// Service is `SyncService` over the server it is handed.
//
// The **walled** one, so what an app hears is narrowed exactly as a read is: a
// tenant's key hears its tenant; a deployment key hears every tenant, or the
// one it names with `roster-at`; a grant made in a site hears the site's
// people, and what reaches them from anywhere in the tenant ([Reaching]).
// That is the whole of the narrowing and there is no field beside it -- two
// answers to *what may this caller see* is the shape of the bug rather than a
// convenience.
//
// `gone` is how somebody the wall hides is told apart from somebody erased
// ([Erased]); nil hears no erasure of anybody this stream had not read before.
// `reached` is who a write to the access model may have changed what they may
// call for ([Reaching]); nil hears none of those writes. `letGo` is how a name
// the wall hides is told apart from one let go of ([LettingGo]); nil hears no
// name let go of.
func Service(s app.Server, w *watch.Watch, gone Gone, reached Reached, letGo LetGo) app.SyncServiceServer {
	return &server{s: s, w: w, gone: gone, reached: reached, letGo: letGo}
}

type server struct {
	app.UnimplementedSyncServiceServer

	s       app.Server
	w       *watch.Watch
	gone    Gone
	reached Reached
	letGo   LetGo
}

// Gone is a person the wall now hides from this caller, if they are hidden for
// having been erased in a tenant the caller may see: their stamps as the row
// keeps them, and false for anybody else.
type Gone func(ctx context.Context, k pdid.Id) (Left, bool, error)

// Left is what an erased row still says, and its tenant's closing.
type Left struct {
	Tenant      []byte
	Invalidated time.Time
	Disabled    time.Time
	Started     time.Time
	Expired     time.Time
	Updated     time.Time
	Erased      time.Time
	Closed      time.Time
}

// Erased is [Gone] on this deployment's database, narrowed by `narrow` --
// **the** scope the walled server narrows by, handed over rather than written
// a second time, so that what may be heard of somebody gone is what could be
// read of them while they were there.
//
// It reads only rows that are erased. A row that is there is the walled
// server's to answer about, and a `NotFound` for one is the wall.
func Erased(db *ent.Client, narrow bare.Scope) Gone {
	return func(ctx context.Context, k pdid.Id) (Left, bool, error) {
		q := db.Holder.Query().Where(holder.Id(k.Uuid()), holder.DateErasedNotNil())
		p, err := narrow.HolderScope(ctx)
		if err != nil {
			return Left{}, false, err
		}
		if p != nil {
			q = q.Where(p)
		}
		v, err := q.
			Select(holder.FieldTenantId, holder.FieldDateInvalidated, holder.FieldDateDisabled, holder.FieldDateErased,
				holder.FieldDateStarted, holder.FieldDateExpired, holder.FieldDateUpdated).
			WithTenant(func(t *ent.TenantQuery) { t.Select(tenant.FieldDateClosed) }).
			Only(ctx)
		if ent.IsNotFound(err) {
			return Left{}, false, nil
		}
		if err != nil {
			return Left{}, false, err
		}

		out := Left{
			Tenant:      v.TenantId[:],
			Invalidated: deref(v.DateInvalidated),
			Disabled:    deref(v.DateDisabled),
			Started:     deref(v.DateStarted),
			Expired:     deref(v.DateExpired),
			Updated:     v.DateUpdated,
			Erased:      deref(v.DateErased),
		}
		if t := v.Edges.Tenant; t != nil {
			out.Closed = deref(t.DateClosed)
		}

		return out, true, nil
	}
}

func deref(v *time.Time) time.Time {
	if v == nil {
		return time.Time{}
	}

	return *v
}

// holderService is the prefix of every RPC of that service, which is how a
// change is known to be about a Holder.
//
// Through `watch.ServiceOf` and not `ServiceDesc.ServiceName`, which is the
// same name without the slashes -- and a prefix test against `/roster.Holder…`
// that is missing the leading one matches nothing, on a stream that stays open
// and looks healthy.
var holderService = watch.ServiceOf(app.HolderService_Get_FullMethodName)

// written is the prefix of every Rpc this app serves, which is what the stream
// subscribes with now that a tenant's row is news as well as a person's: the
// common part of `/roster.HolderService/` and `/roster.TenantService/`. It is
// wider than either, and what is kept is decided by the kind of the key a
// change names -- a person, or a tenant -- which a domain says and a method
// name, for an RPC written by hand, does not.
var written = holderService[:strings.IndexByte(holderService, '.')+1]

type held struct {
	stamps

	// tenant, kept for the one event that cannot read it: a row that is gone
	// answers no `Get`, and an app serving several customers still has to be
	// told which of its sessions to drop.
	tenant string
}

// stamps holds the facts compared by ==. Including the tenant identifier
// or the row version would make a rename look like news.
type stamps struct {
	invalidated time.Time
	disabled    time.Time
	started     time.Time
	expired     time.Time
	erased      time.Time
	closed      time.Time
}

// errCut is what a stream cut off by the broker ends with, in place of
// `watch.ErrBehind`: the same code, and what is so of this stream. payday's
// words are an entity's watch's, which begins again with everything that
// matches now; this one begins with nothing, and a broker that lost its
// connection cuts every stream that had nothing to do with falling behind.
var errCut = status.Error(codes.ResourceExhausted,
	"this stream was cut, because it fell behind or the deployment's broker lost its connection; "+
		"changes may have been missed, and nothing is said again: open another, and ask about whoever you hold")

func (s *server) Watch(req *app.SyncWatchRequest, out grpc.ServerStreamingServer[app.SyncEvent]) error {
	err := s.watch(req, out)
	if errors.Is(err, watch.ErrBehind) {
		return errCut
	}

	return err
}

func (s *server) watch(_ *app.SyncWatchRequest, out grpc.ServerStreamingServer[app.SyncEvent]) error {
	ctx := out.Context()
	was := map[pdid.Id]held{}
	// And each tenant's closing as this stream last saw it, which is what
	// decides whether a change to a tenant's row is news about its people.
	tenants := map[pdid.Id]time.Time{}

	// No snapshot, and `sync.proto` says why at length: a stream that ended is
	// a stream that missed things, and the honest answer to a reconnect is to
	// stop trusting what you hold rather than to ask this for a catch-up it
	// cannot give. `TokenService/Introspect` is the authority; this is the
	// optimisation that saves asking.
	//
	// It is also what keeps the subscription affordable. A snapshot here is
	// every holder this caller can see -- for a deployment key, every holder of
	// every tenant -- which is the read the generated `Watch` refuses to do
	// without filters, and this has none to give it.
	return watch.Stream(ctx, s.w, written, func(watch.Seen) error { return out.SendHeader(nil) },
		func(ks map[pdid.Id]string, _ watch.Seen) error {
			// Whom this batch told anything, so that a person whose facts
			// moved is not told a second time that what they may call might
			// have: the first event already drops what an app knew of them.
			told := sending{ServerStreamingServer: out, about: map[pdid.Id]bool{}}

			// Who the writes to the access model reach, gathered across the
			// batch so that a role and its binding written together are one
			// event each for the people they reach.
			reach := map[pdid.Id]bool{}
			// And whose names it wrote, each told once however many.
			named := map[string]bool{}
			for k, method := range ks {
				var err error
				switch k.Domain() {
				case pd.HolderDomain:
					err = s.one(ctx, told, was, k, method)
				case pd.TenantDomain:
					err = s.people(ctx, told, was, tenants, k)
				case pd.BindingDomain, pd.RoleDomain, pd.GroupDomain, pd.TeamDomain, pd.GroupMembershipDomain, pd.TeamMembershipDomain:
					if s.reached == nil {
						continue
					}
					var who []pdid.Id
					who, err = s.reached(ctx, k)
					for _, v := range who {
						reach[v] = true
					}
				case pd.HostDomain:
					var t []byte
					t, err = s.named(ctx, k)
					if len(t) > 0 {
						named[string(t)] = true
					}
				}
				if err != nil {
					return err
				}
			}

			for k := range reach {
				if told.about[k] {
					continue
				}
				if err := s.reach(ctx, out, k); err != nil {
					return err
				}
			}

			for t := range named {
				if err := s.names(out, []byte(t)); err != nil {
					return err
				}
			}

			return nil
		})
}

// sending is the stream, remembering whom each event it sent was about.
type sending struct {
	grpc.ServerStreamingServer[app.SyncEvent]

	about map[pdid.Id]bool
}

func (s sending) Send(v *app.SyncEvent) error {
	if k, err := pdid.From(v.GetHolder()); err == nil {
		s.about[k] = true
	}

	return s.ServerStreamingServer.Send(v)
}

// one reads a person and sends the facts, if any of them moved.
//
// A read that answers `NotFound` is not an error here and is not silence
// either: the wall narrows this exactly as it narrows any read, so a person in
// a tenant this caller cannot see simply is not their business -- and a person
// whose row is gone is `NotFound` to the same read, which is a fact this stream
// exists to carry. The two are told apart by asking `gone`, which reads an
// erased row through the same narrowing, and by nothing else.
//
// They were told apart by whether this stream had sent anything about them
// before, and somebody it had told about and could no longer read was
// announced as erased, stamped with the moment it noticed. A person something
// hides from this caller without erasing them is not read either -- and an
// app ended their sessions on the word of a stream that had only lost sight of
// them.
func (s *server) one(
	ctx context.Context,
	out grpc.ServerStreamingServer[app.SyncEvent],
	was map[pdid.Id]held,
	k pdid.Id,
	method string,
) error {
	v, err := s.facts(ctx, k)
	if status.Code(err) == codes.NotFound {
		if prior, told := was[k]; told && !prior.erased.IsZero() {
			// Already known to be gone.
			return nil
		}

		return s.first(ctx, out, was, k)
	}
	if err != nil {
		// Not news about the person. The stream ends, which a client already
		// reads as having missed things.
		return err
	}

	reason := app.SyncReason_SYNC_REASON_UNSPECIFIED
	if _, known := was[k]; !known && method == app.HolderService_Schedule_FullMethodName {
		reason = app.SyncReason_SYNC_REASON_WINDOW
	}
	return s.tell(out, was, k, v, v.GetTenant().GetId(), at(v.GetTenant().GetDateClosed()), reason)
}

// standingFields is the same projection for a single holder and every
// person listed when a tenant closes. Only the first needs the tenant edge.
func standingFields() *app.HolderSelect {
	return app.HolderSelect_builder{
		DateUpdated:     ptr(true),
		DateInvalidated: ptr(true),
		DateDisabled:    ptr(true),
		DateStarted:     ptr(true),
		DateExpired:     ptr(true),
		DateErased:      ptr(true),
	}.Build()
}

// facts reads the standing and version through the wall.
func (s *server) facts(ctx context.Context, k pdid.Id) (*app.Holder, error) {
	fields := standingFields()
	fields.SetTenant(app.TenantSelect_builder{DateClosed: ptr(true)}.Build())
	return s.s.Holder().Get(ctx, app.HolderGetRequest_builder{
		Ref:    app.HolderRef_builder{Id: k.Bytes()}.Build(),
		Select: fields,
	}.Build())
}

// reach tells an app that what a person may call may have changed, with their
// facts as they are.
//
// Read through the wall like any other person, so somebody a binding in
// another tenant reaches -- or anybody this caller may not see -- is nobody's
// news here, and is not told; and somebody gone is not either, which their
// erasure says on its own. What this stream remembers of each person's facts
// is left as it was: this compared nothing, and a fact that moved is told by
// the event about their row.
func (s *server) reach(ctx context.Context, out grpc.ServerStreamingServer[app.SyncEvent], k pdid.Id) error {
	v, err := s.facts(ctx, k)
	if status.Code(err) == codes.NotFound {
		return nil
	}
	if err != nil {
		return err
	}

	return out.Send(app.SyncEvent_builder{
		Holder:          k.Bytes(),
		Tenant:          v.GetTenant().GetId(),
		Reason:          app.SyncReason_SYNC_REASON_REACH,
		DateSent:        timestamppb.New(time.Now()),
		DateInvalidated: v.GetDateInvalidated(),
		DateDisabled:    v.GetDateDisabled(),
		DateStarted:     v.GetDateStarted(),
		DateExpired:     v.GetDateExpired(),
		DateUpdated:     v.GetDateUpdated(),
		DateErased:      v.GetDateErased(),
		DateClosed:      v.GetTenant().GetDateClosed(),
	}.Build())
}

// people is a tenant's row having changed, as the news it may be for an app:
// if its closing moved, every person of it the caller may see is told, each
// through [server.tell] like any other write about them -- which is what keeps
// this stream's memory of each person true, so that a person's next write is a
// comparison against what was said rather than a first sight.
//
// A tenant renamed, relabelled or reconfigured is read and compared and says
// nothing: what is kept of a tenant is the one stamp.
func (s *server) people(
	ctx context.Context,
	out grpc.ServerStreamingServer[app.SyncEvent],
	was map[pdid.Id]held,
	tenants map[pdid.Id]time.Time,
	k pdid.Id,
) error {
	v, err := s.s.Tenant().Get(ctx, app.TenantGetRequest_builder{
		Ref:    app.TenantRef_builder{Id: k.Bytes()}.Build(),
		Select: app.TenantSelect_builder{DateClosed: ptr(true)}.Build(),
	}.Build())
	if status.Code(err) == codes.NotFound {
		// A tenant this caller may not see is not their news.
		return nil
	}
	if err != nil {
		return err
	}

	closed := at(v.GetDateClosed())
	prior, told := tenants[k]
	if told && prior.Equal(closed) {
		return nil
	}
	tenants[k] = closed
	if closed.IsZero() && !told {
		// Never seen, and open: a rename of a tenant nothing ever happened to,
		// which is no news about anybody.
		return nil
	}

	// The movement, when this stream saw the tenant before and so saw it
	// move -- which is then the reason for everybody in it, including people
	// it never heard of: what happened to them is that their tenant closed.
	// A tenant seen for the first time already closed is the facts without
	// the movement, as a person seen for the first time is.
	moved := app.SyncReason_SYNC_REASON_UNSPECIFIED
	if told {
		moved = app.SyncReason_SYNC_REASON_CLOSED
		if closed.IsZero() {
			moved = app.SyncReason_SYNC_REASON_REOPENED
		}
	}

	after := ""
	for {
		res, err := s.s.Holder().List(ctx, app.HolderListRequest_builder{
			Filters: []*app.HolderFilter{app.HolderFilter_builder{
				Tenant: app.TenantRef_builder{Id: k.Bytes()}.Build(),
			}.Build()},
			After:  after,
			Select: standingFields(),
		}.Build())
		if err != nil {
			return err
		}
		for _, h := range res.GetItems() {
			who, err := pdid.From(h.GetId())
			if err != nil {
				continue
			}
			if err := s.tell(out, was, who, h, k.Bytes(), closed, moved); err != nil {
				return err
			}
		}
		if after = res.GetNext(); after == "" {
			return nil
		}
	}
}

// tell sends what is true of a person now, if any of it moved since this
// stream last said: the comparison and the send every event goes through.
// `tenant` and `closed` are whose they are and that tenant's closing, which a
// person's row read from a list does not carry -- the caller knows both. And
// `moved` is the reason when the caller saw it happen, or `UNSPECIFIED` for
// this to work it out.
func (s *server) tell(
	out grpc.ServerStreamingServer[app.SyncEvent],
	was map[pdid.Id]held,
	k pdid.Id,
	v *app.Holder,
	tenant []byte,
	closed time.Time,
	moved app.SyncReason,
) error {
	now := held{
		stamps: stamps{
			invalidated: at(v.GetDateInvalidated()),
			disabled:    at(v.GetDateDisabled()),
			started:     at(v.GetDateStarted()),
			expired:     at(v.GetDateExpired()),
			erased:      at(v.GetDateErased()),
			closed:      closed,
		},
		tenant: string(tenant),
	}

	prior, told := was[k]
	if told && now.stamps == prior.stamps {
		// The write was about something nobody needs to hear about, which is
		// most writes: a rename, a profile, a label. This is the sentence item
		// 4 argues the whole service from, and it is one comparison.
		return nil
	}

	was[k] = now

	if !told && now.stamps == (stamps{}) && moved != app.SyncReason_SYNC_REASON_WINDOW {
		// Remember even a silent first sight so the next write is a comparison.
		return nil
	}

	reason := why(prior.stamps, now.stamps, told)
	if moved != app.SyncReason_SYNC_REASON_UNSPECIFIED {
		reason = moved
	}

	return out.Send(app.SyncEvent_builder{
		Holder:          k.Bytes(),
		Tenant:          []byte(now.tenant),
		Reason:          reason,
		DateSent:        timestamppb.New(time.Now()),
		DateInvalidated: v.GetDateInvalidated(),
		DateDisabled:    v.GetDateDisabled(),
		DateStarted:     v.GetDateStarted(),
		DateExpired:     v.GetDateExpired(),
		DateUpdated:     v.GetDateUpdated(),
		DateErased:      v.GetDateErased(),
		DateClosed:      stamp(now.closed),
	}.Build())
}

// first is what this stream says of somebody the wall now hides: gone, if they
// were erased where this caller may see, with the stamps their row keeps; and
// otherwise nothing, since they are nobody's business here -- including
// somebody this stream had told about, who has moved out of this caller's view.
// They are forgotten, so that coming back into it is a first sight. See the
// package comment.
func (s *server) first(
	ctx context.Context,
	out grpc.ServerStreamingServer[app.SyncEvent],
	was map[pdid.Id]held,
	k pdid.Id,
) error {
	if s.gone == nil {
		delete(was, k)

		return nil
	}
	v, ok, err := s.gone(ctx, k)
	if err != nil {
		return err
	}
	if !ok {
		delete(was, k)

		return nil
	}

	// Remembered as gone, so that it is said once.
	was[k] = held{
		stamps: stamps{
			invalidated: v.Invalidated, disabled: v.Disabled, erased: v.Erased, closed: v.Closed,
			started: v.Started, expired: v.Expired,
		},
		tenant: string(v.Tenant),
	}

	return out.Send(app.SyncEvent_builder{
		Holder:          k.Bytes(),
		Tenant:          v.Tenant,
		Reason:          app.SyncReason_SYNC_REASON_ERASED,
		DateSent:        timestamppb.New(time.Now()),
		DateInvalidated: stamp(v.Invalidated),
		DateDisabled:    stamp(v.Disabled),
		DateStarted:     stamp(v.Started),
		DateExpired:     stamp(v.Expired),
		DateUpdated:     stamp(v.Updated),
		DateErased:      stamp(v.Erased),
		DateClosed:      stamp(v.Closed),
	}.Build())
}

// why names the movement, when there was one to see.
//
// Read in the order somebody would: gone, then shut -- the tenant, then the
// person -- then a schedule, then void. A schedule may also invalidate
// earlier sessions. The event carries both facts regardless of the reason.
func why(prior, now stamps, told bool) app.SyncReason {
	switch {
	case !told:
		// See the package comment: the facts without the movement, which is
		// what every event is immediately after a reconnect.
		return app.SyncReason_SYNC_REASON_UNSPECIFIED

	case now.erased.After(prior.erased):
		return app.SyncReason_SYNC_REASON_ERASED

	case now.closed.IsZero() != prior.closed.IsZero():
		if now.closed.IsZero() {
			return app.SyncReason_SYNC_REASON_REOPENED
		}

		return app.SyncReason_SYNC_REASON_CLOSED

	case now.disabled.IsZero() != prior.disabled.IsZero():
		if now.disabled.IsZero() {
			return app.SyncReason_SYNC_REASON_REINSTATED
		}

		return app.SyncReason_SYNC_REASON_SUSPENDED

	case !now.started.Equal(prior.started) || !now.expired.Equal(prior.expired):
		return app.SyncReason_SYNC_REASON_WINDOW

	case now.invalidated.After(prior.invalidated):
		// A restore is heard here too. `forget.Restore` clears `date_erased`
		// and stamps this in the one write, and puts the person on the
		// stream as it does (#214, #279): what an app hears is that
		// everything it holds for them from before is void, on an event with
		// no erasure on it, which says they are back.
		return app.SyncReason_SYNC_REASON_INVALIDATED

	default:
		// A stamp cleared or wound back without a known transition.
		// The event still carries all the facts.
		return app.SyncReason_SYNC_REASON_UNSPECIFIED
	}
}

func at(v *timestamppb.Timestamp) time.Time {
	if v == nil {
		return time.Time{}
	}

	return v.AsTime()
}

func stamp(v time.Time) *timestamppb.Timestamp {
	if v.IsZero() {
		return nil
	}

	return timestamppb.New(v)
}

func ptr[T any](v T) *T { return &v }
