package core

import (
	"context"

	"github.com/protobuf-orm/ent/dialect"
	"github.com/protobuf-orm/protoc-gen-orm-ent/runtime/enttx"

	"github.com/lesomnus/payday/pdid"

	app "github.com/lesomnus/roster/rstr"
)

// only runs `fn` where two callers asking at once are one caller asking twice.
//
// # Why a count is not a decision
//
// Every other rule in this package looks at the **request**: does this tenant
// match that one, does the caller hold this method, is this subject shaped like
// an address. A look is enough for those, because what it looked at cannot have
// changed by the time the write lands -- it is in the request.
//
// [coreIdentity.Erase] is the exception. What it asks is *how many other ways in
// does this person have*, and the answer is a count of other rows. Two callers
// removing a person's last two ways in each count before either writes, each see
// the other's still there, and both go through -- so the state the rule exists
// to refuse is reached by asking for it twice at once. Forty people, each
// unlinked twice at the same moment: thirty-nine lost on PostgreSQL, four on
// SQLite, which serialises writers and so only leaves the gap between the count
// and the write.
//
// It is not the only one. *A person has one account at a provider* is the
// same count asked by a write that adds to it ([coreIdentity.add]): two
// accounts added at once each counted none, and thirty-eight of forty people
// held both (#279). And *a tenant keeps somebody administering it* is one over
// a tenant's rows ([Core.keepsAdministered]), and so is *a tenant's directory
// provisions through one connection*, asked where a connection is marked to
// provision ([Core.oneMarked]): both lock the tenant's row.
//
// # What they contend for
//
// A transaction is necessary and is not enough. Under READ COMMITTED two
// transactions each take their own snapshot for a read, so both still count
// two, and two erases of **different** rows conflict over nothing.
//
// What makes them one caller is a row they both have to write. The person is
// the obvious one -- it is their set of ways in that is being changed -- so the
// write is on their version column, inside the transaction, before anything is
// counted. The second transaction blocks on that row, and by the time it is let
// through the first has committed and the count it then takes is the true one.
// Whichever way it goes after that, its erase is inside the transaction and
// goes with it.
//
// # The rows it is taken on, and in what order
//
// A person's, for their ways in and what is written onto them; a tenant's,
// for who administers it, the team of no site it names once and the one
// connection its directory provisions through; a site's, for what is put in
// it while it is erased; and a role's, for a binding of it made twice.
//
// Most writes take one. Where a person's and their tenant's are both taken --
// a person suspended, erased or leaving when they are somebody who
// administers the tenant -- it is the **person's first**, and the tenant's
// inside it ([coreHolder.keepsTheirs]). Two transactions that take the same
// two rows in opposite orders can each hold the one the other waits for, and
// PostgreSQL ends one of them as a deadlock, which its caller was answered as
// an internal failure: a suspension took the tenant's and then wrote the
// person's, while an erase of the same person took the person's and then the
// tenant's (#705). It is this way round because a person's row is written
// before anything asks for the tenant's -- `MeService/Leave` signs them out
// everywhere first (`server/me`), and cannot know whether the tenant's will be
// asked for -- and a transaction cannot take a row before one it has already
// written.
//
// No deadlock is asked again. One answered here is an order that is wrong,
// and asking again would hide it.
//
// # And what it is not, which is where the first attempt went
//
// It is not the generated `Patch` with a version precondition and nothing else.
// That compiles to an existence check and no write at all -- D34 recorded it
// about a continuation, and it is the same sentence here a year later -- so two
// callers each validated a version, neither wrote anything, and they contended
// for nothing. It passed on SQLite, which serialises writers anyway, and lost
// thirty-nine of forty on PostgreSQL.
//
// Which is the whole lesson: an optimistic lock is a **write**. A precondition
// with no write beside it is a read with an opinion.
//
// # What it costs
//
// Nothing of the row. The write is of the person's `date_updated` to what it
// already is ([Lock]), and goes around the recorder, so the trail carries the
// write that explains it and no entry for the lock.
//
// It moved the column to now, which was said to cost a console holding the
// row a second read. It cost more: a deployment that checks its rows against
// its trail found a row written past the servers, for a person nobody had
// touched (#279). What two callers contend for is the write, and not what it
// writes.
//
// # And when the caller has already arranged one
//
// Anything reached through a stack rebound onto a transaction somebody else
// opened -- an RPC that writes several rows as one -- arrives here with no
// driver -- see [Core.drv] -- and then this
// runs `fn` in what it was handed, with the swap made on that transaction
// ([Core.tx]). That is not a weaker rule: the outer transaction is the
// serialisation point, and the swap runs inside it against the same row.
//
// It said so for a while and did not: the stack rebuilt on a transaction had
// no lock, so it counted and erased with nothing to contend on, and on
// PostgreSQL two transactions each removing one of somebody's two ways in left
// every one of forty people with none. The lock is carried now ([over]), and
// made on the outer transaction rather than beside it, where it would have
// contended with nothing on PostgreSQL and waited on that transaction itself
// on SQLite.
//
// `fn` is handed the transaction it runs in beside the server, for a caller
// that rebuilds this layer over it ([over]); nil is none, on a stack built
// without a driver and called outside any transaction.
func (s Core) only(ctx context.Context, holder []byte, fn func(next app.Server, tx dialect.Driver) error) error {
	if len(holder) == 0 {
		// A row that reaches nobody. There is no set to be the last of.
		return fn(s.Next(), s.tx)
	}
	if s.drv == nil {
		return s.locked(ctx, s.tx, s.Next(), holder, fn)
	}

	drv, tx, err := dialect.BeginTx(ctx, s.drv)
	if err != nil {
		return err
	}

	next, err := enttx.Rebind(s.Next(), drv)
	if err != nil {
		tx.Rollback()

		return err
	}

	if err := s.locked(ctx, drv, next, holder, fn); err != nil {
		tx.Rollback()

		return err
	}

	return tx.Commit()
}

// locked is the swap and the work, in whatever transaction it was given.
//
// The swap goes **first** so that a caller who is going to lose finds out
// before it has read anything, rather than after: the second transaction blocks
// here, and what it does next is answer a conflict rather than count a set that
// is about to change under it.
func (s Core) locked(ctx context.Context, drv dialect.Driver, next app.Server, holder []byte, fn func(app.Server, dialect.Driver) error) error {
	if s.lock == nil {
		// A stack assembled without one, which is every test that builds a
		// layer by hand. The rule still refuses what it can see; what it cannot
		// do is make two callers see each other.
		return fn(next, drv)
	}

	k, err := pdid.From(holder)
	if err != nil {
		return err
	}

	// The write both callers make, first, so that whoever is going to lose
	// blocks here rather than after counting a set that is about to change
	// underneath them. What it writes is the version column, to what it
	// already is -- so the row is as the trail keeps it, the trail says
	// nothing, and what a reader finds there is the erase that explains it.
	if err := s.lock(ctx, drv, k); err != nil {
		return err
	}

	return fn(next, drv)
}
