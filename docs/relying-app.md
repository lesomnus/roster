# An app that keeps asking

[relying-party.md](relying-party.md) is how somebody's browser signs in to a
product, and [apps.md](apps.md) is which key the product holds beside roster.
This page is what comes after both. An app that has signed somebody in holds a
copy of a decision -- *this is that person, and they may do these things* --
and roster is where it stops being true: they are signed out everywhere,
suspended, erased, or the directory they are in is closed. So the app keeps
asking, for as long as it holds the copy.

That half is the same in every app, and it is `standing`, a package an app
imports -- for D22's reason, the one `frontdoor` was shipped for: written once,
by the repository that knows what the answers mean. It came out of Loft's
`internal/identity`, which wrote it first and runs on its rules, and it is what
levyan, keeping billing accounts that roster accounts own, uses rather than
writing it a second time.

The second half of the copy -- *they may do these things* -- is `reach`, its
sibling: what somebody may call, asked with `HolderService/Reaches`, kept as
long as a standing is, and dropped when the stream says a role, a binding or a
membership reaching them was written ([apps.md](apps.md) § *Asking it:
`reach`*). This page is the first half.

The third thing an app keeps asking is not part of the copy at all: **who
somebody is, for a screen** -- their alias, what they are called, their title
and their department -- which is `person`, asked with one read and kept for
ten minutes (§ *Who somebody is: `person`*, below). Before it, each app
answered it its own way: a copy made when somebody first arrived and never
read again, an alias of the app's own invention, a whole row read for four
fields of it (#715).

| the app asks | the package | asked with | kept |
| --- | --- | --- | --- |
| whether somebody is still in good standing | `standing` | `HolderService/Get`, standing and scheduled bounds | `standing.HeldTtl`, thirty seconds, and dropped by the stream |
| what they may call | `reach` | `HolderService/Reaches` | `standing.HeldTtl`, and dropped by the stream |
| who they are, for a screen | `person` | `HolderService/Get`, the alias, the name and the profile | `person.Kept`, ten minutes, and dropped by the app (`Recheck`) |

## What an app keeps of somebody, and what it asks

Each fact about somebody has one owner, and for all four kinds below it is
roster. What differs is whether an app may keep a copy, and what it does so
that the copy does not go wrong.

| what | an app |
| --- | --- |
| **what somebody signs in with and holds**: their keys, a password, a second factor, their addresses, leaving | keeps no copy, and writes no form of its own to change it: it links to roster's account page. A page of the app's own for the person's keys **for that app** is `relay`, [apps.md](apps.md) § *Giving an app's users API tokens* |
| **who the person signed in is**: alias, name, address | asks roster: `person`, which keeps its answer ten minutes, and `standing.Addresses`, which keeps nothing and asks each time it is called. Its page asks at the app's own origin, by `relay` (§ *Who the person signed in is, for the app's own page: `relay`*, below) |
| **who the others are**, for a list, a picker, a history | keeps a row under roster's identifier for them, the `Holder.id` a token's `sub` is, and draws it through `person`; and, only where the app sorts, searches or joins by them, the alias and the name beside it, **written again after every sign-in** |
| **whether somebody is still good, and what they may call** | never from a copy: `standing` and `reach` |

**What somebody holds is right only at the time it is asked.** A key ended a
minute ago is ended, so there is nothing to copy: the app asks roster for the
list, as itself, for the person its own session names, which `relay` does
([apps.md](apps.md) § *Giving an app's users API tokens*). An app that carries
roster in its own process (`embedded`) has no account page to link to: it makes
its people and gives them passwords itself (§ *What stays the app's*, below).

**The default is no copy of a name.** A row that holds roster's identifier and
the app's own facts is never wrong, since the identifier does not change, and
who it is about is asked when there is a screen to draw. A page of fifty
members is fifty `person.Of`, each kept ten minutes; `person` has no read of a
list.

**A copy of the alias and the name is for what an app sorts, searches or joins
on**: a list ordered by name, a picker that filters as somebody types, a
history read without asking. It is what roster said once and never where a name
comes from. It is wrong after a rename until that person next signs in, because
roster's stream wakes nobody for one ([baseline.md](baseline.md); § *Who
somebody is: `person`*, below). Written once, when they first arrived, and
never again, it is wrong for good (#715).

So it is written again after every sign-in, at the place that makes the row
where there is none: the first call after signing in ([login.md](login.md)
§ *The app's session, and what is in it*). It is written from `person`, asked
then, which holds for every way of signing in -- `People.Recheck` before
`People.Of`, or what is written may be an answer kept from before the rename.
An app that signs people in through the issuer, with a client that asks for
`profile`, has the same two in the ID token it was just handed,
`preferred_username` and `name`; a refreshed token repeats the old ones and
brings nothing up to date ([login.md](login.md) § *What a token says of
somebody*).

**Reading somebody's name or address at roster is a row of the access record**
([operating.md](operating.md) § *Who read whose data*). That is why `person`
keeps an answer, and why an app asks `standing.Addresses` when it needs an
address and not on every draw.

**Standing and reach are the two an app may not copy at all**, past the half
minute their packages keep an answer: § *Asked: what a session is held to*,
below, and [apps.md](apps.md) § *Asking it: `reach`*.

## The three ways an app learns

| | | |
| --- | --- | --- |
| **asked** | `Accounts.Held`, over `Accounts.StandingOf` | on every call a session makes, what roster says now -- believed for `standing.HeldTtl` |
| **heard** | `Accounts.Follow`, or `Accounts.Follower` as a loop | roster's sync stream: what changed, as it changes, while the app is listening |
| **looked again** | `Accounts.Reconcile` and `Accounts.Settle` | every account asked about now and then, for what the stream missed; and an account asked about again before the app acts on what it heard |

Each covers what the one before cannot. Asking is the truth and costs a call, so
it is kept for half a minute. Hearing saves the asking and makes it prompt, and
it replays nothing. Looking again is the only one that sees what was written
while nobody listened, and what is never published at all.

`Accounts.Addresses` is beside them: an account's addresses that somebody
checked, which is what an invitation is found by.

## Wiring it

```go
accounts, err := standing.New(standing.Config{
	// roster's data plane, dialed as the app dials it -- or the roster the
	// app runs in its own process, `embedded.Roster.Dial`.
	Conn: conn,

	// A context whose calls roster answers as the app's holder in the
	// directory its accounts are in.
	As: as,
})
```

`Conn` is a `grpc.ClientConnInterface` and nothing more, so an external roster
and one in the app's process are the same calls. A connection held open for
the stream is dialed with a keepalive -- `grpc.WithKeepaliveParams`, a ping
every thirty seconds and ten seconds' wait -- since without one a path that goes
dark is not noticed and the follower hears nothing more, with nothing to say
so; [operating.md](operating.md) says what roster allows a client that pings,
and `tenancy.Dial` dials with exactly that. `As` is the app's because who
an app is at roster is its shape ([apps.md](apps.md)), and the package holds no
key:

| the app holds | `As` answers the context with |
| --- | --- |
| a deployment key (A, B) | `authorization: Bearer rk_…` and `roster-at: @<the directory>` |
| a tenant key (C) | `authorization: Bearer rt_…`, whose tenant is the directory |
| roster in its own process (`embedded`) | payday's Plain, naming the app's holder: `@<the directory>/<its alias>`, which `embedded.Roster.As` writes |

An app holding a key has `tenancy` write it ([apps.md](apps.md) § *One client
for all three*): it reads the shape off the key's prefix, finds the tenants the
app serves, and answers `As` for one of them. Roster in the app's own process
holds no key, and its `As` is the package's:

```go
// A key, of either kind: the first two rows.
t, err := tenancy.New(tenancy.Config{Conn: conn, Key: key})
accounts, err := standing.New(standing.Config{Conn: conn, As: t.As(acme)})

// roster in the app's own process: payday's Plain, naming the app's holder.
r, err := embedded.Open(ctx, embedded.Config{Db: db, Watch: watch})
conn, err := r.Dial()
accounts, err := standing.New(standing.Config{Conn: conn, As: r.As("home", "loft")})
```

`t.As(acme)` replaces what the context carried of the two, `authorization`
and `roster-at`, so a context can be asked again, for another tenant or the
same.

An app's tests have both rosters to wire it to, in `rostertest`: roster itself,
a deployment of its own (`NewExternal`) or roster in the test's process
(`NewEmbedded`, `embedded` on a temporary database), each with somebody in it, the app installed, and what an
operator does to them -- a suspension, an erasure, a sign-out everywhere --
made where the stream hears it.

```go
e := rostertest.NewExternal(t, rostertest.Allow(standing.Methods...))
accounts, err := standing.New(standing.Config{Conn: e.Dial(t), As: e.As})
// …
e.Suspend(t, e.Kim) // heard on the stream, as an operator's is
```

The issuer for a test of the app's own sign-in is payday's
`auth/authoidc/oidctest`, which holds a relying party to what a real issuer
does; roster's `internal/idptest` is the providers roster signs people in
through, made up, and is not for an app.

An error from `As` is a roster that could not be asked, `standing.ErrUnreachable`,
on every call that asks roster, and passes through beside it -- so an app whose
`As` looks its directory up can still tell *no directory yet* from *roster is
down*.

What the app imports calls roster through `rstr`, the client payday generated
from roster's schema, in a process that links one payday, the newest any of its
modules asks for. A client generated by an earlier payday runs in a process
linking a later one (lesomnus/payday#475), and `go tool pd doctor` in the app
says whether the `rstr` it builds with fits the payday it links, naming what to
upgrade first where it does not (lesomnus/payday#480).

### The role

`standing.Methods` is what the app's role at roster holds for all of this:
`HolderService/Get`, `SyncService/Watch`, `EmailService/List` and
`EmailService/Get` -- and `HolderService/Portrait`, a person's picture, which a
page of the app draws beside the name it read and which is asked of its own
method. It is the part of the role this package asks for; an app
adds what it asks itself -- Loft adds the password check and the tenant read.
`person.Methods` is `HolderService/Get` alone, which `standing.Methods` holds
already, so an app asking both adds nothing for `person`; an app asking
`person` alone is installed with that one method.

```sh
roster --as admin app install --tenant acme \
  --allow /roster.HolderService/Get,/roster.HolderService/Portrait,/roster.SyncService/Watch,/roster.EmailService/List,/roster.EmailService/Get \
  levyan
```

Installing again leaves a role the tenant has as the tenant has it. A role is
changed by patching it, with the whole list:

```sh
roster --as admin role patch @acme/levyan-app '{"methods": ["…"], "date_updated_force": true}'
```

A role without `SyncService/Watch` has the stream refused, and is told so
(below).

### Who somebody is: `person`

A page that draws somebody asks `person`, wired as the other two are -- the
same connection, and the same `As`:

```go
accounts, err := standing.New(standing.Config{Conn: conn, As: as})
reaches, err := reach.New(reach.Config{Conn: conn, As: as})
people, err := person.New(person.Config{Conn: conn, As: as})

// Who somebody is, for a screen: their alias, what they are called, their
// title, their department and whether there is a picture of them.
p, err := people.Of(ctx, holder)

// Somebody suspended or erased is standing's to say: its follower drops them
// here too.
s.Spin = append(s.Spin, accounts.Follower("app.roster", func(ctx context.Context, st standing.Standing) error {
	people.Recheck(st.Holder)
	return nil
}))
```

- **One read, selecting what `person.Person` holds and no more**:
  `HolderService/Get` with a `select` of the tenant, the alias, the name, the
  profile and the portrait, and never the whole row
  (`TestOnlyWhatAPersonHoldsIsAsked`). `Portrait` is what the row refers to:
  each file's digest, size and sides, none where there is no picture, and
  nothing of the image (`TestAPersonsPictureIsWhatTheirRowRefersTo`).
  `Name` is what a token's `name` claim says: the profile's display name, and
  where that is blank the name they were added with
  (`TestANameIsTheOneATokenSays`).
- **Kept ten minutes** (`person.Kept`), and nobody there as long; a roster that
  could not be asked for five seconds (`person.Retry`), and each asking has five
  seconds to be answered (`person.Wait`). Ten minutes and not thirty seconds,
  for two reasons. A name on a screen may be minutes old. And **each asking
  is a row of roster's access record**, since an alias and a name are
  personal (§ *Asked*, below): how long an answer is kept is how many rows an
  app writes about somebody -- one in ten minutes, however often a page draws
  them once it has an answer; askings that begin together before the first is
  answered each ask
  (`TestAReadOfSomebodyIsOneRowInKept`, `TestWhoSomebodyIsIsKeptForKept`). A
  call that ends while roster is asked keeps nothing, as in `standing`.
- **No stream of its own.** A rename is not heard -- roster's stream wakes
  nobody for one ([baseline.md](baseline.md)) -- so there is nothing to
  follow for it, and somebody suspended or erased is `standing`'s to say.
  `People.Recheck` drops one person, for an app that knows better: it just
  renamed them itself, or `standing`'s follower told it somebody was erased
  (`TestRecheckAsksAgainAtOnce`).
- **Its errors are `standing`'s**, as its own values: `person.ErrNoPerson` is
  nobody there -- never there, erased, or in a tenant the app cannot see
  (`TestNobodyIsNoPerson`) -- and `person.ErrUnreachable` a roster that refused
  the app, was not there, did not answer, or an `As` that failed, each handed
  to a caller in the package's words and nothing of where roster is dialed
  (`TestWhatIsAnsweredCanBeHandedToACaller`).
- **It does not decide who is a person**: an app's holder is answered as any
  holder is (`TestAnAppsHolderIsAnsweredAsAHolderIs`), and an app that leaves
  such holders off a page reads their labels itself (`rstr.Holder.NoPerson`).

Not in it: a picture's bytes (`HolderService/Portrait`, which a page asks of its own
method, and of the person signed in by `relay`, next), a list of people or a search, and the row an app makes of somebody the
first time it sees them.

### Who the person signed in is, for the app's own page: `relay`

The first thing a page asks is who is signed in, and an app that wrote a message
of its own for it answered from its copy. `relay` answers it with roster's own
services, registered on the app's server beside the keys
([apps.md](apps.md) § *Giving an app's users API tokens*), and the page asks them
at the app's own origin:

```go
r, err := relay.New(relay.Config{
	Conn: conn, As: as, App: "loft",
	Who:    who,     // the person this request's session names; relay.ErrNobody
	People: people,  // the app's own, so that one read serves the server and the page
})
rstr.RegisterHolderServiceServer(server, r.Holders())
rstr.RegisterEmailServiceServer(server, r.Emails())
```

| the page asks | it is answered | kept |
| --- | --- | --- |
| `HolderService/Get` | what `person` reads, whatever was selected: `id`, `tenant.id`, `alias`, `name`, `profile.title`, `profile.department`, and `portrait.variants`: the digest, the size and the sides of each file of their picture, none where there is none, and never its `original` or its `crop`. `portrait` itself is always set | `person.Kept` |
| `HolderService/Portrait`, where `Get` answered a variant | the bytes of their picture, at the size asked for; `NotFound` where they have none | no |
| `EmailService/List` | `standing.Addresses`: the addresses somebody checked, the one proved first first, each its `address` alone, and no cursor | no |

- **`name` is what they are called**, and not the name they were added with,
  which is what roster's own row says there: the display name, and where that is
  blank the name they were added with, as a token's `name` claim is
  (`TestANameHereIsWhatThePersonIsCalled`). A page draws `name`; one that reads
  `profile.display_name` first and `name` where it is blank is right too.
- **A page asks `Portrait` only where `portrait.variants` is not empty**, and draws
  the pattern otherwise. Somebody with no picture is `NotFound`, which over HTTP is
  a 404 and a red line in the browser's console that a page cannot stop, so it is
  not how a page finds out (`TestThePersonsRowSaysWhetherThereIsAPicture`). A
  digest is what a page keeps a picture by. The row may be `person.Kept` old: for
  that long somebody who has just put a picture up is drawn the pattern, and
  somebody who has just taken theirs away is asked for and answered `NotFound`,
  which is the pattern too.
- **A reference names the person by their identifier, or nobody**: it is left out,
  or has no key set. Any other, their own alias among it, is `PermissionDenied`, and roster is not
  asked (`TestAReferenceToAnybodyElseIsRefused`). Anybody else on a page is the
  app's own to answer, through `person`.
- **One address that is not the person's, and none is answered**: whose each is
  comes off its own row, and a roster that did not read the filter is
  `Unavailable` to the page, with why in the app's log
  (`TestAddressesRosterDidNotNarrowAreNotAnsweredToThePage`).
- **Two pages within `person.Kept` are one read at roster** and one row of the
  access record (`TestTwoPagesWithinKeptAreOneReadAtRoster`), and so is a page
  after the app's own read where `People` is handed over
  (`TestAReadOfTheAppsOwnIsThePagesToo`).
- **The methods it needs are `relay.HoldersMethods` and `relay.EmailsMethods`**,
  held across the tenant, and `standing.Methods` has all four. An
  app that was not allowed them is not told so by roster: its page is answered
  that there is no such person, no picture and no address. The app knows what
  roster does not, that somebody is signed in, so `relay` writes one line in the
  app's log each time roster answers `Get` that they are nobody: they were erased
  since they signed in, or the app does not hold `HolderService/Get` across their
  tenant (`TestAnAppThatMayNotReadPeopleIsAnsweredThatThereIsNobody`). No picture
  and no address are what somebody who has none is answered too, and are not
  logged.
- **`Who` need not say a tenant.** Nothing here reads it. The list of the person's
  keys does ([apps.md](apps.md) § *Giving an app's users API tokens*), and where
  `Who` answers none takes it off the person's row, by the read `Get` makes.

An app's own `GET /session`, or whatever it calls that answer, goes on saying
what is the app's own -- the workspace, what the session is narrowed to -- and
stops answering a name from a copy. **It says the holder's identifier**, the
token's `sub`, for two reasons: the page has it before it asks anything, so the
pattern below is drawn at once; and a page can tell that somebody else has signed
in from another tab, and ask again instead of drawing the last person's name.

**The page's half is `@lesomnus/roster`**, a package for npm (`npm/README.md`).
`@lesomnus/roster/rstr` is the descriptors of the three services `relay`
answers, these two and the keys', for a client the page makes with its own
transport, at the app's own origin; a version is taken that was released at or
before the commit of roster the app's server is built on. And `@lesomnus/roster`
draws somebody who has no photo, from roster's identifier for them and nothing
else, so that one person is one picture in every app: it is what a page draws
where `Get` answers no `portrait.variants`, and for anybody else on it whose photo it does
not have. `HolderAvatar`, in `@lesomnus/roster/react`, is a photo where there is
one and that picture where there is none.

## Asked: what a session is held to

`Accounts.Held(ctx, account, began)` says whether something issued to an account
at `began` -- a session -- is still good. It answers `standing.ErrRefused` when
they were suspended, erased or signed out everywhere since, their directory was
closed, or roster has nobody by them, and `standing.ErrUnreachable` when roster
could not be asked. Both are refusals, the second because what roster would have
said is not known and a session is not served on a guess. The difference is what
the app tells its caller -- *you are signed out*, or *this is not your doing, try
again*.

Either may be handed to the app's own caller as it is: each error the package
returns is itself a gRPC status of its own, `Unauthenticated` for
`ErrRefused` and `Unavailable` for `ErrUnreachable` -- `NotFound` for
`StandingOf` of nobody, and what gRPC says of the context for a call that
ended -- whose message is the package's sentence and nothing else. roster's
refusal and the transport's words, which name where roster is dialed, are in
`err.Error()` for the app's log, and `errors.Is` finds the values and the app's
own error from `As` (`TestWhatIsAnsweredCanBeHandedToACaller`). An app that
wraps the error before it returns it has chosen its own words.

- **What roster said is believed for `standing.HeldTtl`**, thirty seconds, and
  that it could not be asked for `standing.HeldRetry`, five: a roster that is
  down is not asked once per call. Nobody there is an answer, and kept as long
  as one, and `Held` of nobody is `ErrRefused` with `ErrNoPerson` beside it
  (`TestHeldOfNobodyIsNoPersonToo`).
- **roster has `standing.HeldWait` to answer**, five seconds, within whatever
  time the caller has. A roster that takes the call and says nothing -- a
  process frozen, a path that drops what it carries -- is one that could not
  be asked, and kept as one for `HeldRetry`, rather than every call waiting out
  its caller's whole deadline, or for ever where it has none
  (`TestARosterThatDoesNotAnswerCouldNotBeAsked`). Every call that asks roster
  -- `StandingOf`, `Held`, `Addresses`, `Reconcile`, `Settle` -- says
  `ErrUnreachable` of a roster that could not be asked, and none says it where
  the caller's own context ended first (`TestEveryRoadSaysTheSameOfRosterBeingAway`).
- **A call that ends while roster is asked has asked nothing.** A page left
  half loaded, a call that ran out of its own time: the caller's doing, so
  nothing is kept of it, and the account's next call asks. Kept as roster's
  failing, it refused every call the account made for `HeldRetry`, and Loft
  found it as two browser tests failing for no reason they shared
  (`TestACallThatEndsWhileRosterIsAskedSaysNothingOfRoster`).
- **`Accounts.Recheck` drops what is known of an account**, for a change the
  app made itself to be seen at once -- an account it suspended at the roster in
  its own process, where that roster names no broker and so has no stream to
  say so. A call that was already asking
  roster when the account was dropped keeps nothing of its answer, which may be
  from before the drop: the next call asks (`TestWhatIsDroppedWhileRosterIsAskedIsNotKept`).

`Accounts.StandingOf` is the asking with nothing kept. It reads the standing fields
and nothing else -- no name, nothing declared personal -- because a read that
carries a person's data is a row of roster's access record, and a session held
to roster is asked about every thirty seconds; Loft's read of the whole row was
that row, every time (`TestAStandingIsNoReadOfSomebodysData`). That is so of
somebody who is there: 300 sessions in good standing held over four `HeldTtl`
were 1,200 askings and no row. It is not so of somebody roster has not got,
since roster's refusal of a read is a row: ten sessions of people erased since
were 40 askings and 40 rows, and a `Reconcile` of 300 with ten gone was 300
askings and 10 rows at every pass -- a row for each account gone, marked or
not -- as `Settle` is a row for each mark still gone at each look. So an app
ends a session `Held` refused rather than holding it to roster again, and
looks again at everybody on a clock of hours rather than seconds. And it reads the directory's
closing with them: asked from inside a closed directory roster answers nothing
at all, which is a roster that will not answer; asked from outside it, as a
deployment key on its own may be, the closing is the fourth fact
(`TestAClosedDirectoryIsTheFourthFactToAKeyOutsideIt`).

### Signed in through roster's issuer: `relying`

An app that signs people in through roster's issuer with payday's sign-in --
`authoidc.Page` for a page, `authoidc.Terminal` for a command line, and
`authoidc.Blocked` in front of an API that reads the issuer's tokens -- has
the join to all of the above written once, in `relying`: three functions over
one `standing.Accounts`, and no type of its own.

A page lets in who roster serves, and holds each use of the session to
roster's word:

```go
sessions := authsession.New(store)
page, err := authoidc.NewPage(c, sessions, authoidc.WithPageSession(relying.Session(accounts)))
page.Mount(mux)

// and where the app's calls are authenticated:
h := relying.Held(sessions.Handler(), accounts, sessions)
```

`relying.Session` reads the ID token's `sub` as the `Holder.id` it is
([login.md](login.md) § *What a token says of somebody*), refuses a subject
that is no holder's, asks roster about them as the app, and refuses nobody
there -- which is also somebody of a tenant the app does not serve -- and
anybody suspended, erased or of a closed directory. roster not answering is
`authoidc.ErrIssuerUnavailable`, so the page says it could not ask rather than
that the person may not come in. The session is the holder, their tenant and
the whole grant: what somebody may call is the gate's to say at each call
(`reach`). An app that lets in fewer wraps it.

`relying.Held` asks `Accounts.Held` of each use, from the session's
`DateAuthenticated`. Where roster refuses, the session is ended -- the store
forgets it -- and the call is `Unauthenticated`, saying the session ended and
not why, which is on the log at `INFO` once; where roster cannot be asked,
the call is `Unavailable`, the session is kept, and the caller is told nothing
of where roster is. A session with no `DateAuthenticated` is asked about as
begun at the zero time, which roster refuses for anybody ever signed out
everywhere: the safe side.

An API that reads the issuer's tokens asks the same of each token:

```go
h = authoidc.Blocked(h, relying.Withdrawn(accounts))
```

A token is withdrawn where roster refuses its holder at its `auth_time`, or
its subject is no holder's; where roster cannot be asked the call is
`Unavailable` and not a bad token. A token that says no `auth_time` -- an
access token of roster's issuer says none -- is held to `Accounts.Held` with
the present as its start, and kept as that keeps an answer: withdrawn for a
suspension, an erasure, a closed tenant or nobody there, and not for a
sign-out everywhere, which it has no start to hold it to. That sign-out has
the issuer revoke its grants, so no new token is minted from before it and one
already minted runs out within its own life, while `Held` holds a page's
session, which has the ID token's `auth_time`, to all four; where this
process's clock is behind roster's, such a token is refused for that long
after a sign-out everywhere. An API that is to refuse one at the sign-out is
`relying.Api`, below, which holds it to its `iat`
(`TestATokenThatSaysNoSignInIsNotWithdrawnBySigningOutEverywhereAndIsByTheRest`,
`TestATokenThatSaysNoSignInIsWithdrawnOnceItsTenantIsClosed`,
`TestTwoTokensThatSayNoSignInOfOnePersonAskRosterOnce`,
`TestSomebodyOfTheTenantSignsInAtAPageAndTheSessionIsTheirs`,
`TestWhoRosterDoesNotServeIsRefusedAtThePageAndNothingIsMinted`,
`TestASessionIsServedUntilItsPersonIsSuspended`,
`TestSigningOutEverywhereEndsASessionThatBeganBeforeItAndNotOneAfter`,
`TestRosterNotAnsweringKeepsTheSessionAndSaysNothingOfWhereRosterIs`,
`TestATokenIsWithdrawnWhereRosterRefusesItsHolder`).

What it does not do:

- **It ends no session until that session is next used.** payday's
  `authsession.Store` has no way to end an account's sessions; the stream drops
  what was kept of the person, so the next use asks roster again and is
  refused.
- **It cuts no open stream itself.** payday checks an open stream's session
  again on its own clock (`sessions.Recheck()`), and that check, wrapped in
  `relying.Held` as a call's is, comes here.
- **It knows nothing of tenants by host.** A `Page` is one origin, so an app at
  a name a tenant has is one `Page` a tenant.
- **It signs no terminal in.** It is the server a terminal calls that it has
  something for, below.

### A server called from a terminal: `relying.Api`

A command line of the app's signs somebody in by whichever of their ways a
terminal can carry out, or in a browser
([usage/command-line.md](usage/command-line.md)), and is left one of two
credentials: an access token of roster's issuer, where the deployment runs one,
or a key of roster's for the app that says it is a sign-in
([usage/ways-in.md](usage/ways-in.md) § *For an app*). Which of them it was is
nothing to the app's server, which reads both with one handler:

```go
h, err := relying.Api(ctx, relying.ApiConfig{
	Conn: conn, As: as,       // roster, and who the app is there: standing's two
	Accounts: accounts,       // the one the app follows the stream with, or nil
	Issuer:   "https://auth.example.com",
	Audience: "urn:example:widget:api",
	ClientIDs: []string{"widget-cli"},
})
```

**Choose which issuer clients may call this API.** With an issuer, set
`ClientIDs` to the exact OAuth client IDs you accept. For a terminal alone,
use the same client ID as the server's `terminal.Way.ClientId`. Add another
only when that client should have access. If you intend every client the
issuer grants this audience to, set `AnyClient: true` and leave `ClientIDs`
empty. Omitting both or setting both fails at startup. A client ID names
the registered client. It does not identify an installation of a public CLI
or grant the person any method.

An app that publishes a [terminal sign-in](usage/command-line.md)
also calls `terminal.Way.Check` with its other client IDs. This catches an
audience equal to the browser's client ID even when that client has no
place in the API's `ClientIDs`.

Without an issuer omit `Issuer`, `Audience`, `ClientIDs` and `AnyClient`.
The app's role holds `relying.ApiMethods`: `payday.TokenService/Introspect`
and `HolderService/Get`.

- **Both roads answer the person and their tenant** in the `auth.Identity`, and
  the whole grant, narrowed only by what a key names. What the person may do is
  the app's gate's, as with a session.
- **A token** is checked against the issuer's keys, its audience and its end, and
  its person is then asked about: refused if they are suspended, erased, outside
  their access period, of a closed tenant or nobody, and if they signed out
  everywhere since its `iat`. An `iat` is whole seconds, so one issued in the
  second of a sign-out is refused with those before it. `relying.Withdrawn` is
  not needed around it, and does not ask that last one.
- **`Audience` is never a client id.** Hydra types its access tokens as it types
  its ID tokens, so the audience is what tells them apart; an identifier such as
  `urn:example:widget:api` is no client's.
- **A key** is checked with `Introspect`. By default both answers and
  refusals are cached for 30 seconds by the hash of the key. When roster
  cannot be reached the default wait before retrying is five seconds.
  A key's own expiry still applies on every call.
- **What a key allows** is the methods it names. A sign-in that names none is its
  person; any other key that names none opens nothing.
- **A delegation** (`rd_`) is accepted only with `Delegations: true`.
  Use this for a service that receives a delegation given to it or an
  [exchange from another app](apps.md). Each delivery goes to roster as
  the receiving app through `As`. Roster verifies the receiver and checks
  whether the delegation still stands. The handler never caches that answer.
  It returns the holder, tenant, credential ID, expiry and limited methods.
  The holder may be the sending app. Keep the method limit when applying
  your own permissions. A delegation never counts as a terminal sign-in.
- **A refusal says which**: `Unauthenticated`, with an `ErrorInfo` whose reason
  is `SIGNED_OUT` (sign in again) or `NOT_ADMITTED` (that will not help), both in
  the domain `roster`, or payday's `UNKNOWN_TOKEN` for a key that has ended or was
  none, and for a bearer of any other kind, which is not sent to roster.
  `Unavailable` is a roster or an issuer that could not be asked. No bearer at all
  is `auth.ErrNoCredential`, so `auth.Seq` goes on to the page's sessions.

**Choosing how long to cache a key.** For a service that must see a
revocation within five seconds and wants to retry refusals and outages
immediately, set the same policy on either reader.

```go
policy := &relying.KeyCache{Success: 5 * time.Second}
apiConfig.KeyCache = policy    // relying.ApiConfig
httpConfig.KeyCache = policy   // bearer.Config
```

Omitting the policy takes the defaults. In an explicit policy, each zero
disables caching that result. `Success` is for a recognised key, `Refused`
for an unknown key, and `Retry` for a lookup that could not be completed.
Use `&relying.KeyCache{}` to check the key on every request. A negative
duration is a configuration error. This controls only the key lookup.
Account standing, team membership, permissions and rechecking a running
stream each have their own timing.

(`TestBothRoadsOfATerminalAreItsPerson`, `TestAKeyIsHeldToWhatItNames`,
`TestAnApiOptsIntoDelegationsForThisApp`, `TestTheAppBoundsKeyIntrospection`,
`TestAnIssuerNeedsOneExplicitClientPolicy`,
`TestSigningOutEverywhereEndsBothRoads`,
`TestWhoRosterLetsInNowhereIsRefusedOnBothRoads`,
`TestABearerOfAnotherKindIsRefusedAndRosterIsNotHandedIt`,
`TestARosterThatCannotBeAskedIsNotABadCredential`,
`TestADeploymentWithNoIssuerTakesKeysAlone`.)

With the terminal's half before it, a password typed there and the key it is left:
`TestAPersonAtATerminalIsThemAtTheAppsServer`,
`TestASignInNarrowedAtTheTerminalIsHeldToItAtTheAppsServer`,
`TestSigningOutAtTheTerminalEndsTheKeyAtTheAppsServer` and
`TestSigningOutEverywhereSignsTheTerminalOut`. `examples/widget` is a server and
its command line, whole. In a test, `rostertest`'s `SignInFor` is such a sign-in
with nobody typing.

A [scheduled access period](operating.md#holder-access-periods) can end
during a cache hit. Check the current clock on use even if the session was
issued earlier. Updated `standing` and `reach` callers do so. The stream
announces a changed schedule and may stay silent as the boundary passes.

## Heard: the stream

`Accounts.Follow(ctx, on)` holds `SyncService/Watch` open and hands `on` each
account it speaks of, as a `standing.Standing` -- the standing fields as they are
now, which is what the stream carries (`proto/app/sync.proto`). Each one is also
dropped from what this process knows, so the next `Held` asks: that is how a
suspension reaches a session already open at once rather than within
`HeldTtl` (`TestWhatRosterSaysArrivesAsItIsSaid`).

`on` runs beside the stream, in one goroutine of the follower's, one account
at a time, with the follower's context. A slow `on` holds up nothing the stream
says: each account is dropped as its event is read, whatever `on` is doing
(`TestABusyOnHoldsNoLaterDrop`), and what waits for `on` is the latest heard of
each account, so an account spoken of twice while it was busy is handed on once,
as it is now (`TestOnIsHandedTheLatestOfEachAccount`). When the follower stops,
what was not handed on is let go -- the next reconcile is what finds it -- and
`Follow` returns once `on` has.

The stream also says when what somebody may call may have changed
(`SYNC_REASON_REACH`), which is `reach`'s to act on. None of the standing fields on
such an event is news -- a fact that moved is an event of its own -- so
`Follow` passes it by: nothing is dropped for it and `on` is not handed it,
which would otherwise be a standing asked again, and `on` run, for everybody a
role edit reaches (`TestWhatSomebodyMayCallIsNoNewsOfTheirStanding`).

`Accounts.Follower(name, on)` is the same as a loop for payday's `spin.Run`,
named, and it comes marked to run in **every process**:

```go
s.Spin = append(s.Spin, accounts.Follower("levyan.roster-stream", payers.Apply))
```

Every process, because what the stream drops is that process's own knowledge.
Under `spin.lease` an unmarked loop runs in the one process that holds the
lease, and every other replica would go on believing what it was told for
`HeldTtl` -- a session that outlives a suspension in all but one of them, with
nothing to say so -- which no use of it wants, so it is not left to the app to
mark (`TestFollowerIsForEveryProcess`). An app that marks it again with
`spin.InEveryProcess`, as this page used to say to, changes nothing. The price
is that `on` runs once per process for every account the stream speaks of, so
what it does has to be safe to do twice, as writing down state is: a session
ended twice is ended (`TestTheFollowerIsALoopEveryProcessRuns`).

What it promises:

- **What changed while it was open, and nothing else.** Nothing is replayed, and
  opening it again forgets what was known of everybody rather than believing
  answers that may have changed unheard (`TestAStreamOpenedAgainForgetsWhatWasKnown`).
  It forgets when roster says the stream listens -- its response header, sent
  once roster has subscribed the stream and with nothing else -- which is from
  when a write is heard: forgotten when `Watch` returned, which is before, an
  answer asked for in between was believed over a write made in between
  (`TestTheFollowerForgetsWhenTheStreamListens`). An event that names nobody is
  passed by without a word (`TestAnEventAboutNobodyIsPassedBy`): roster sends
  one when a tenant's names changed (`SYNC_REASON_NAMES`), which is no news of
  anybody's standing and drops nothing known
  (`TestATenantsNamesChangingIsNoNewsOfAnybodysStanding`), and keeps it besides
  for a sign of life on a quiet stream.
- **An erasure is heard even when it is the first thing heard of somebody**,
  which it usually is (roster#104,
  `TestAnErasureIsHeardOfSomebodyNothingElseHappenedTo`), and a directory closed
  is heard as an event about each person in it (roster#105,
  `TestADirectoryClosedShutsOutEveryoneInIt`).
- **What roster's operator says at a shell is heard as the same call over the
  wire is** (roster#214). `roster holder disable` on the server's own box is a process
  of its own, which ends once it has answered: what it published itself would
  reach nobody, since the broker it would publish to is its own. So it leaves
  each write in the outbox, in that write's transaction, and the roster that
  serves publishes it -- within a second, or within
  `watch.drain_every` where the deployment has `watch.outbox: true` and says
  one, where it used to be heard only when the app next
  asked. Every command does, `restore @tenant` and `forget` among them
  (`TestWhatAShellSaysArrivesAsItIsSaid`,
  `TestADirectoryRestoredAtTheShellIsHeard`).
- **A refusal is said once, as an error, and asked again rarely.** A role
  without `SyncService/Watch`, a key whose own list of methods leaves it out,
  or a roster with no broker, is not something a retry fixes, so it is said in
  so many words -- `roster role patch` or the key, or `watch.broker` -- and
  asked for again every `standing.RefusedRetry`, which is soon enough that the
  fix is noticed without a restart (`TestAStreamRosterRefusesIsSaidAndThenHeld`,
  `TestARosterThatPublishesNothingIsSaidOnce`). A stream that drops is a
  warning, and opened again within a second, then two, up to thirty. Either is
  said once, with roster's own words beside, and the same ending again is no
  line until a stream has listened in between; an `As` that failed is said as
  the app not being able to be somebody at roster
  (`TestTheSameEndingIsSaidOnce`). A stream that listens is a line at the level
  of information, the first time and each time it is back
  (`TestAStreamListeningIsSaid`).

The roster an app runs in its own process (`embedded`) has the stream its app
named. With `watch.broker: none` it has none, `SyncService/Watch` answers
`Unimplemented`, and every change to its people is the app's own, which calls
`Recheck` after making it; an app does not run the follower for it. With
`memory`, or any broker, the follower is run as for any roster: a write over
the connection is heard as it is made, and one through the deployment's own
door (`Own`), or by another process that opened the same database for a
moment, once the process that runs roster's loops (`Loops`) has drained the
queue, within `watch.drain_every`. Where nothing runs them, nothing queued is
heard. A write over the connection is published by its call and again by the
drain: a standing is told once, since a stream tells it only when it moved,
and what somebody may call is told twice.

## Looked again: what the stream cannot carry

roster's `restore` brings back somebody erased, while the grace lasts, and
`forget` destroys what was left of them. Both write past roster's servers, on
purpose (`server/forget`), and each puts the person on the stream itself, in the
transaction that writes them: a restore is heard as the person back -- an event
with no erasure on it, about somebody the stream said was erased, and with
`date_invalidated` at the restore, since it gives back the account and not the
sign-ins: a session kept through the erasure is one to drop -- and a
forget as the erasure it is, which is news about anybody nobody had erased yet
(`TestARestoreIsHeardAsItIsMade`, `TestAForgetIsHeardAsTheErasureItIs`). They
were not, until roster#214: a restore reached the app as the next event about that
person that was not an erasure, whenever there was one.

What the stream cannot carry is what was said while the app was not listening,
since it replays nothing. And what an app does on hearing of an erasure is
usually not done at once: Loft marks each membership as leaving and waits out
roster's grace before pseudonymizing anything; levyan stops a payer at the end
of the period. That mark is a copy of roster's word, and the word may have been
taken back -- by a restore made while the stream was dropped, or before the app
came up. Hence the rule:

> **A mark is acted on only after asking roster again.**

`Accounts.Settle(ctx, marked, gone, back)` is that one look: roster is asked
about each account the app marked, `gone` is called for the ones it still has
nobody by -- act on the mark -- and `back` for the ones it has again, restored
-- take the mark back. About an account roster cannot answer for, nothing is
decided, and it is asked again at the next look
(`TestAMarkIsActedOnOnlyOnceRosterIsAskedAgain`).

And what the stream missed because nobody was listening -- an erasure while the
app was down, or between a stream dropping and opening again -- is found by
asking about everybody. `Accounts.Reconcile(ctx, accounts, marked)` asks roster
about every account the app holds and answers the marks the stream should have
made (`Reconciled.Gone`) and the ones to take back (`Reconciled.Back`). It
decides nothing and writes nothing: the app puts its marks right, as it makes
them. Two refusals are built in, because each is a wrong configuration made to
look like news:

- **Everything is asked before anything is answered.** A roster that stops
  answering half way answers no marks at all, rather than the half it reached
  (`TestAReconcileThatCannotAskDecidesNothing`).
- **Nobody at all is not believed.** A roster that has none of the accounts,
  when some are unmarked, is far more often the wrong directory or a key that
  sees none of it than everybody having left -- so it answers what it found and
  a `standing.NobodyError`, which an app that marks does not mark on
  (`TestAReconcileThatFindsNobodyIsNotBelieved`).

An app runs both on a clock of its own, as the deployment's work -- one process,
under the lease, `spin.Called` and `spin.Every` -- and a reconcile on request
as well: Loft's operators have `identity reconcile`.

### Does the follower keep its place?

No, and there is no place to keep. A `SyncEvent` carries no sequence and roster
keeps no backlog to resume from, so a restart is a stream opened again, and is
met the same way: what was known is forgotten, and the reconcile pass finds what
was missed. A position would be a promise the stream does not make.

## Addresses

`Accounts.Addresses` is an account's addresses that somebody checked -- roster
holds them as verified, by a link it sent or by the provider the account signed
in through -- as roster stores them, folded. An address nobody checked is not
one of them, and that is the whole of the method: any directory's administrator
may put any address on a person of their own, and a provider passes it on, so an
invitation found by an unchecked address goes to whoever typed it
(`TestOnlyAnAddressSomebodyCheckedIsAnAccounts`). Of somebody erased it answers
the addresses they checked, and no error, since roster lists what outlived
somebody on purpose; of an identifier nobody has, nothing and no error. Whose
each address is, is read off its own row, and where roster listed one that is
somebody else's, as one that did not read the filter would, no address is
returned and the error is `ErrUnreachable`
(`TestAddressesRosterDidNotNarrowAreNotAnswered`).

They come in the order a token's `email` is chosen by: the one proved first
first -- by when it was proved, then by the row's identifier -- so the first is
the address roster's issuer says is theirs ([login.md](login.md)). They came in
the order roster lists an address by, written first first, which named another
address for somebody whose older address was proved later: an app mailed the
first of them while its issuer's token said the other
(`TestTheFirstAddressIsTheOneATokenSays`).

## What stays the app's

- **What a change means.** Loft ends sessions and marks memberships
  `date_leaving`; levyan ends a payer's links when their period does. The
  package hands over `standing.Standing`, which is state, and the app decides
  what that state does to its rows.
- **Anything that writes at roster.** An app running roster in its own process
  makes its people, gives them passwords and suspends them through that
  roster's own door (`embedded.Roster.Own`), or over the connection as
  somebody who may, and calls `Recheck` after where it named no broker. The
  door is for what no caller of the wire may do in that shape, and never for
  something a caller of the app sent unchecked.
- **Who it is at roster**, which `As` says, and the directory, which is the
  app's configuration.

## Where each fact is

| | |
| --- | --- |
| `standing/standing.go` | `Standing`, `Held` and its two lifetimes, `StandingOf`, `Addresses` |
| `standing/follow.go` | the stream, its refusals, and why it runs in every process |
| `standing/reconcile.go` | the mark, the rule, `Settle` and `Reconcile` |
| `person/person.go` | `Person`, `Of`, `Kept` and why it is ten minutes, and why there is no stream |
| `relay/holder.go`, `relay/email.go` | who the person signed in is, answered to the app's own page by roster's own services |
| `relying/relying.go` | `Session`, `Held` and `Withdrawn`: payday's sign-in held to roster's word, and what it does not do |
| `relying/api.go` | `Api`: an app's server called from a terminal, by an issuer's token or a key of roster's |
| `proto/app/sync.proto` | what the stream promises, and why it carries state |
| `server/sync/sync.go` | how roster works out what changed, and an erasure heard on first sight |
| `server/forget/forget.go` | `forget` and `restore`, written past the servers and put on the stream by hand |
| `cmd/config.go` | `Config.Queued`, which is how what a command at a shell writes reaches the stream |
| `login/sync.go` | the Login App's own follower, which carries a sign-out across to Hydra |
