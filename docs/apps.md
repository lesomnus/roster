# An app beside roster, in three shapes

A product -- Loft, levyan, anything that keeps its own rows and asks roster who
somebody is -- runs in one of three shapes, and the shape decides which key it
holds, how it sends a request, whose name ends up in a tenant's trail, and
which tenants it may reach. This page is that decision, and what an app's own
code can and cannot hide about it.

## Four questions, and where each is answered

**What is an app, here?** A holder of the tenant, and no row of its own: the
holder its key is answered as there. A role, a group or a key that names that
holder in `app` is the app's, and none is roster's or the tenant's own. A roster
operator puts an app into a tenant with `roster app install`, which writes the
holder, a role of roster's for what the app may call at roster, a role of the
app's for what it serves, and who administers it -- § [What an app is,
here](#what-an-app-is-here).

**How is a call decided?** A call to roster is decided by roster: who the
credential is, a role of roster's naming the method, the rows that grant
reaches, the rules every caller is held to, and, for a write a deployment names,
its own hook. A call to the app is decided by
the app: it learns who the person is from the credential they came with, asks
roster what they may call **at this app** (`HolderService/Reaches`, answered of
the app's roles alone), and serves the method where one pattern covers it.
`reach` is that question as a Go package -- § [How a call is
decided](#how-a-call-is-decided).

**How does an app give its people API tokens?** It mints none itself: a key
for the app (`ApiKey.app`) is minted by `ApiKeyService/Issue` as the person,
held to what they hold at the app, or allowing nothing there where the app reads
only whose a key is -- by the app's server through a delegation
the person approved at the front door, or by a terminal's sign-in they approve
there. The app lists and ends the keys that are for it, and checks one it is
handed with `TokenService/Introspect`, which answers a key to the app it is for
and to no other -- § [Giving an app's users API
tokens](#giving-an-apps-users-api-tokens).

**How does an app read its people, and what each may do?** They are the
members of its groups and the people bound its roles, read with the lists of
those rows, which answer the app its own, take `app` and bring along what a row
names (`select`); what each may call is `Reaches`, and
`SyncService/Watch` says when either may have changed. A holder labelled
`roster.app` or `roster.declared` is not a person -- § [Reading an app's users
and what each may do](#reading-an-apps-users-and-what-each-may-do).

It is about an app as a **caller of roster** and as a **caller of other apps**.
How a person's browser signs in to it is [relying-party.md](relying-party.md);
the Login App, which is the first app that took the roster-hosted shape, is
[login.md](login.md). The words are [glossary.md](glossary.md)'s: a **roster
operator** runs the deployment and is a holder of the control plane; a
**tenant administrator** is a roster user whose bindings administer their tenant.

## What an app is, here

**An app is a holder of the tenant.** There is no row of an app's own: what
roster knows of one is the holder it is answered as in a tenant -- the one its
own `rt_` hangs off (C), or the one the tenant nominated for its deployment key
(A and B, § *The three shapes*). Everything else that is the app's says so by
naming that holder:

| row | says whose it is by | and none is |
| --- | --- | --- |
| `Role` | `app`, fixed when it is made: a role of the app's names the app's methods, and is read by that app's `Reaches` and by nothing else | a role of roster's, read by roster's gate |
| `Group` | `app`, fixed when it is made: a group of the app's takes the app's roles and no other | the tenant's own |
| `Binding` | of an app's role, nothing: the role says. Of a role of roster's, `app`, which narrows it to that app's rows (§ *An app's administrators*) | across the tenant, or in a site |
| `ApiKey` | `app`: a key spent at the app, and no credential at roster | a key of roster's, answered to no app |
| a delegation | `issued_to`, the holder that presents it | -- |

So one tenant holds many apps, and each is answered its own. Loft's holder,
installed as below, lists roles and groups and is answered Loft's and not
levyan's, and asks what somebody may call and is answered of Loft's roles
alone; levyan's holder asks the same of the same person and is answered of
levyan's. What ends an app's holder ends what is its own -- its roles, its
groups, the bindings and the keys that are for it -- in one act, and a restore
of the holder brings back none of them (`server/core/takeaway.go`).

### Installing one: `roster app install`

A roster operator does it, at the box, once per tenant (#75):

```sh
roster --as admin app install --tenant acme \
  --allow '/roster.HolderService/Reaches,/roster.SyncService/Watch' \
  --serves '/loft.*/*' \
  --administer admin \
  loft
```

```
roster: @acme/loft may call 2 method(s) in acme through role loft-app.
roster: @acme/loft holds 1 method(s) of its own at itself through role loft-everything.
roster: @acme/admin may hand on loft's methods at @acme/loft through role loft-everything.
roster: acme has role app-administrator, naming the 23 method(s) of roster's that reach an app's rows.
roster: @acme/loft reads and writes what is its own at roster through role app-administrator, for itself.
roster: @acme/admin administers @acme/loft at roster through role app-administrator, for @acme/loft.
roster: loft's key is answered as @acme/loft in acme.
roster: loft has no key yet: roster control key add --narrowed loft.
```

Row by row, and the flag each comes from:

| it writes | from | what for |
| --- | --- | --- |
| the holder `@acme/loft`, made if there is none, labelled `roster.app: loft` | `APP` | who the app is in the tenant |
| `loft-app`, a role of roster's, bound to the holder | `--allow`, required: methods roster serves, and nothing else | what the app may call at roster |
| `loft-everything`, a role of the app's (`Role.app`), bound to the holder and to each person `--administer` names, by alias | `--serves`, the app's methods as patterns | the app holds what the roles it ships will name; the people hold the app's methods at the app and hand them on there |
| `app-administrator`, a role of roster's naming `core.ForAnApp`, made the first time a tenant needs it, bound **for the app** (`Binding.app`) to the holder and to the same people | `--serves` | the app reads and writes what is its own as itself; the people are its administrators at roster (§ *An app's administrators*) |
| a holder `loft` on the control plane, made if new, and a `Nomination` in the tenant answering a key on it as `@acme/loft` | `APP` | a deployment key (A, B); a C app's `rt_` never asks it |

It mints no key, and says which command does:
`roster control key add --narrowed loft` for A and B, and for C a tenant key
on the holder it made,
listing every method the app calls with it -- of `loft-app`, and of
`app-administrator` where it writes its roles or reads its keys -- since a key
narrows its holder and never widens it:

```sh
roster --as admin key add --tenant acme --holder loft --name loft \
  --allow '/roster.HolderService/Reaches,/roster.SyncService/Watch'
```

With no `--serves` there is neither `loft-everything` nor `app-administrator`,
and `--administer` without it is refused; a name that is nobody of the tenant is
refused before anything is written, and so is a `loft-everything` already there
that is roster's or another app's, a `loft-app` that is not roster's, and an
`app-administrator` of the tenant's naming more than reaches an app's rows. A
role of roster's naming what roster does not serve -- `--allow '/loft.*/*'` --
is refused by the write itself, after the holder is made, which a second run
finds holding nothing and takes.

It is the roster operator's because of the last two flags. What somebody holds is
held at an app, and nobody hands out what they do not hold there -- so nobody in
the tenant holds anything at an app that has just arrived, and nobody could give
the app's holder its first role there, or themselves the right to manage it. The
tenant's administrators' own role is not written to: binding a role of the
app's is `BindingService/Add`, which they hold, and what they bind is held to
what they hold at the app. From then on the holder's bindings, its roles and
the nomination are the tenant's. Installing again leaves a role the tenant
reshaped as they have it, and puts back a nomination or binding that is gone --
it is how an operator puts an app back after a tenant ended it, which the tenant
usually cannot do itself: nominating the app's holder needs what it holds.
`roster app uninstall --tenant acme loft` ends the nomination, and leaves the
holder, its roles and their bindings, as it always left the first; the tenant
administrator can end the nomination from the user console's *apps* tab. The Login App and the account app do this for themselves at start, in
every tenant with a name that is not being destroyed -- so for them ending it
lasts until the next start.

**Or from the app's document** (#714). An app ships what it needs of roster
as one document, and the operator installs from it in place of `--allow` and
`--serves`:

```yaml
# loft.yaml
kind: App
name: loft
releases:
  - allow:  [/roster.HolderService/Reaches, /roster.SyncService/Watch]
    itself: [/roster.RoleService/Add, /roster.RoleService/Widen]
    serves: [/loft.BookingService/*, /loft.CatalogService/*]
    roles:
      loft-member: [/loft.BookingService/Book, /loft.BookingService/Cancel]
  - allow:  [/roster.HolderService/Portrait]
    serves: [/loft.AuditService/*]
    roles:
      loft-member:  [/loft.CatalogService/Get]
      loft-auditor: [/loft.AuditService/List]
```

```sh
roster --as admin app install --tenant acme --file loft.yaml --administer admin
```

**A release is what that release added.** The first entry is release 1, the
second release 2. `allow` is what `--allow` is, the methods of roster's the
app calls (`loft-app`); `serves` is what `--serves` is, the app's own methods
as patterns (`loft-everything`); `itself` is the verbs of `app-administrator`
the app calls as itself, each one it names, which widens nothing and is what a
key of the app's is held to beside `allow`; `roles` is the roles the app ships,
by alias, each with the methods that release gave it, each covered by what the
document serves as of that release. They are the app's (`Role.app`). A
program that carries roster builds the same as an `embedded.Document` -- from
`standing.Methods`, `reach.Methods`, `tenancy.MethodsOf` and its own, or with
`embedded.ReadDocument` of a file or `embedded.ParseDocument` of its bytes --
and hands it to `embedded.Roster.Install`. The file is read as a `resources` file is: a key nothing
reads, a value of the wrong type, a method that is none, an `itself` that is
no verb of `app-administrator`, and a role's method the document does not
serve by then are refused with the file, the line and the column, before
anything is opened. `--file` beside `--allow` or `--serves` is refused, and so
is an `APP` that is not the document's `name`; with `--file`, `APP` may be
left out.

**`--file -` reads the document from standard input** (#791), for a roster
in a container and a document on the operator's side of `docker compose exec
-T` or `kubectl exec -i`; a refusal names it `stdin` where it names a path
(`--file: stdin:3:5: …`). More than 1 MiB of it is refused, not cut: YAML cut
at a line can read as a shorter document, and an install of part of one
records a release the tenant did not have. `-` is standard input only there:
in `apps:` of the configuration, and to `embedded.ReadDocument`, it is a file
called `-`.

**An app writes its document once** (#790). A program that carries roster
does not have the file where it runs, so it embeds it (`go:embed`) and hands
the same bytes to the roster in its process -- `embedded.ParseDocument(name,
b)`, then `Install` -- and to its guide, for an operator's `--file`. The bytes
are read as strictly as the file, and a refusal names `name` where it names
the path, with no flag before it (`relying.yaml:3:5: …`); with `name` empty
it begins at the line and the column.

**The tenant records the last release applied**, as the label
`roster.app.release` on the app's holder, beside `roster.app`: roster's to
write, at the box, and refused in a request at any port as the two beside it
are. Which of four a tenant is decides what a run does:

| the tenant | what install does |
| --- | --- |
| the app is not in it: no holder, or one with no record and none of the app's roles | what the flags do, `loft-app` of every release's `allow`, `loft-everything` of every release's `serves`, each shipped role of what every release gave it; release **0** recorded in the first write, and the newest in the last |
| it records release n, 0 among them | each role that is there widened, as `RoleService/Widen` widens, by what the releases **after n** gave it and by nothing else; a shipped role a release after n first names made; **a shipped role that is gone said and not made again**; the record written. Where n is the newest, nothing is widened |
| it records a release above the document's newest | said, and nothing is done: the record is never lowered |
| the app's holder and roles are there and no record -- installed with the flags, or before there was one | recorded as the newest release and **given nothing**, each role said with what of the document it does not hold. `--from n` says the tenant has had release n, and it is the second row |

So **a release of the app that calls one more method is one more entry and
one command, run in each tenant**; the operator copies no list. A role is
never compared with the document's whole, so a method a tenant's
administrator took out of `loft-member` with `Role.Narrow` stays out, and what
they added stays. What is put back where it is gone is what the flags put back
-- `loft-app`, `loft-everything`, `app-administrator`, the bindings and the
nomination -- since that is how an operator puts an app back; a role the app
ships is not, since a tenant that erased one meant it. **A release, once
shipped, is never edited**: a tenant recorded at it has had it, and an edit
reaches none of them -- a change is a new entry. Nothing can tell that one was
edited, so this is the rule. The flags' way records nothing, and a tenant
installed with it is the last row the first time a document is applied.

**Release 0 is an install that was begun and not finished.** A first install
writes it with the holder, or with `roster.app` on a holder that was there,
and the newest release in its last write; so one a refusal, a failed write or
a cancelled command stopped half way records 0, and the next run finishes it:
every role there widened by what every release gave it, every role the app
ships that is not there made, and the same rows a run never stopped leaves.
The one difference from a first run is a `loft-app` that was there before the
app's holder: a first run leaves it as the tenant has it, and the run that
finishes a stopped one widens it. `--from` beside 0 is refused, and the flags'
way writes no 0.

`--dry-run` reads and says everything -- each row it would make, each role it
would widen and by what, the record it would write, the keys -- and writes
nothing; the run after it says the same sentences. **A key does not follow a
role**: a key is a list written when it is minted, and an install changes
none. Each live key of the app's presented to roster -- on the control plane's
holder, and on the tenant's with no `app` -- is said, at every run, with the
methods of every release's `allow` and `itself` it does not cover and the
`roster control key add` or `roster key add` line that mints one that does; a
narrowed deployment key lists nothing and falls short of nothing. With no key
of either kind it ends on two sentences, one for each kind (#792): *loft has
no key yet: roster control key add --narrowed loft.*, for an app the
deployment runs, and *a key of acme's own that covers every method loft's
document calls: roster key add --tenant acme --holder loft --allow '…'.*, with
every method of every release's `allow` and `itself`, for an app the tenant
runs (C), where the control plane is somebody else's. A document calls
something at roster always, since one whose releases `allow` nothing is
refused; were it not to, the second would not be said, as a key that allows
nothing is refused. The flags' way ends on the first alone: it reads no key of
the tenant's own.
`roster app uninstall` leaves the record on the holder, as it leaves the label
beside it.

**Two at once are each answered** (#793). Two processes of one deployment
started together, each installing the app in the same tenant as it starts --
`embedded.Roster.Install`, the command, `cli.InstallApp` -- both answer, and
leave what one install alone leaves. **An install is made on what it read.**
What it finds written as it was about to write it, it takes as written: a
binding the other made, a record already at the release it writes. Where it
finds what it read is no longer so, it does not go on with that plan and
starts again from its reading: a holder, a role or a nomination it read as
not there and finds there when it adds it, a record that is neither what it
read nor what it writes, and a role it ships found not of the holder it read,
where the holder of the app's name is not as it read it either. **The record
is never lowered**: it is written from what the install knows it to be, and by
nothing else. A version another writer moved under a patch is read again, and
the patch decided again. What an install answers is what its last reading
says is so; after eight attempts it is refused `Aborted`, which only a mistake
reaches, and run again it is made on what is there then. Over the wire
(below) it is one attempt.

**A template installs the same way.** A deployment that names the app's
document under `apps:` and the app in a template of `tenant.templates`
([operating.md](operating.md) § *A tenant from a template*) has each tenant
`TenantService/Provision` makes installed as `roster app install --file …
--administer admin` installs it -- each that serves methods of its own; one
that serves none as the command installs it with no `--administer`, since it
has nothing of its own to hand on -- in the write that makes the tenant: the same
rows, the newest release recorded, and a refusal of it refuses the tenant. What
it does not do is say anything: the keys an install would say fall short are
not said, and a release added later is brought up as for any other tenant.

**Over the wire it is `TenantService/Install`** (#706): the app by the name
its document declares -- one of `apps:`, and no other -- a tenant, and the
people who administer it there by their `Holder.id`s, as `--administer`. It
is the command, in one transaction, answering the release the tenant is
recorded at and the sentences the command prints. Only the deployment calls
it, as `Provision`: a deployment key as itself whose list names it, an
operator at `admin.addr`, `roster tenant install` at the box. A tenant that is
closed is refused, and so is one destroyed; the next run after a restore finds
it. `--adopt` and `--from` are not there: a tenant that needs either -- a
holder of the app's name that holds something, an app installed with no record
of a release -- is refused, to every caller, with the command that says it.
**What a tenant took away is not put back by a key**: of an app installed
there (a release of 1 or more recorded), a nomination that is gone refuses the
key -- the tenant ended it, and an operator puts it back, since the tenant
usually cannot (above) -- and a binding or a role of the app's that is gone is left as the tenant has
it, and said. An operator and the box put each back, as the command does.
Asked again at the newest release, it writes nothing. Two at once: the
verb's writes are one transaction, which on PostgreSQL a refused `Add` ends,
so it is one attempt, and one that finds the other's row where it read none
is refused `Aborted` with nothing of it kept in the tenant: sent again, it is
made on what is there then.

**An app brings its tenants up at its own start** with it: its deployment key,
listing `NominationService/List` and `TenantService/Install`, asks as itself
which tenants nominated it -- the account app does the same -- and calls
`Install` for each, with no one to administer it. A release that calls one more
method is then one more entry in the document the deployment names and a
restart, and no operator walks the tenants. A tenant that ended the app is
refused, and the app goes on to the next. No package of roster's does this for
an app; it is the two calls.

**A program that carries roster inside itself** imports `embedded` (#713),
and not `cmd`, `cli`, `server/...` or `internal/...`. `embedded.Open` on a
database -- brought into this build's shape where `Db.Migrate` says so, and
otherwise refused in `roster serve`'s words -- and a broker the app names
answers a roster served on an in-memory listener only that process reaches,
which is why it may believe whoever a call names (payday's Plain). Its
surface is the whole of it:

| | |
| --- | --- |
| `Dial` | a connection to it, for `standing`, `reach`, `person`, `relay`, `tenancy` and the app's own clients |
| `As(tenant, alias)` | a call over that connection as somebody: the app's holder, or a person the app has already authenticated |
| `Own` | the deployment's own door, `rstr.Server`, with no wall and no gate |
| `Loops` | roster's named loops, for the app's own `spin.Run` in the process that serves |
| `Seed`, `Install`, `Forget` | a customer made, an app installed (`roster app install`), somebody forgotten (`roster forget`, with roster's holds) |
| `Close` | the listener stopped, the access record written once more, the database given back |

`Install` is `roster app install`, and answers the same sentences: an
`embedded.App` holds the argument and the flags by their names, and its
`Document` is `--file` -- an `embedded.Document`, with its
`embedded.Release`s, built in the program or read with
`embedded.ReadDocument` or `embedded.ParseDocument` -- so a release of the app that adds a method is the
document given to `Install` again. Such a
deployment has no control plane, so the table's last row is not written -- no
holder there, no nomination, no key listed -- and it says so: *this
deployment has no control plane, so nothing nominates shale in acme and no key
is answered as @acme/shale.* Everything else is written, read first and
refused as above.

`Forget` is `roster forget`, and answers the three cases an app that forgets
somebody has to tell apart (#787). Nil is somebody forgotten: now, whoever
was there, erased or not, or already, which is made again and destroys
nothing more. `codes.NotFound` -- `status.Code(err) == codes.NotFound` -- is
an identifier nobody ever had, and nothing is written for it; its message
begins with the identifier, and the app's own row of them is the stale one.
Anything else is a failure, and is no status. So the app asks nothing before
it: not `HolderService/Get`, which says `NotFound` of somebody erased too,
who still has everything a forgetting takes, and not the trail.

**`Own` is for what no caller of the wire may do in this shape** -- a tenant
made, a password set for somebody else, an address stamped proved on the
deployment's word, every tenant listed -- and never for something a caller of
the app sent unchecked: nothing narrows what it reads and nothing asks who may
call it. What is written through it is the deployment's own on the trail. A
frame is one app's, and roster's stacks read a frame the app's own chain made
as no frame (lesomnus/payday#474), so a call through `Own` from a request of
the app's is made as nobody and not as that request's caller; a frame
**built by hand** with no app is read as roster's own, and is given its app
or taken off (`frame.Without`). `Seed`, `Install` and `Forget` take it off
themselves. Nothing else is named beside the door -- no *add a person*, no
*suspend*, no adoption: each would be one app's shape of a call the door or
the connection already answers.

**The stream is the one the app named.** With `watch.broker: none` there is
none: `SyncService/Watch` answers `Unimplemented`, and the app calls
`Recheck` after an act of its own. With `memory`, or any broker, every write
is queued in its own transaction, so that a write through `Own`, and one by
another process that opened the same database for a moment, are published by
the process that runs `Loops` -- and only there: where nothing runs them,
nothing queued is ever published, and the access record is written only at
`Close`. Two processes that each run them on one database with `memory`
publish what each drained itself; more than one process that serves names a
broker they share (`postgres`). The package comment says what a follower is
told of a write made over the connection, which is published twice.

**An app that carries roster carries roster's payday.** `embedded.Open`
refuses, by payday's own check, a binary whose payday is not the one roster
was generated with: *this was generated by a different payday than the one
linked in: github.com/lesomnus/roster/server/pd was generated by payday …,
and this binary links payday … -- it is github.com/lesomnus/roster's (…):
upgrade github.com/lesomnus/roster first, to a version of it generated with
payday …*. Not in the package, each written down there: an adoption, a console
or a listener, any setting of roster's but the database and the stream, and a
broker for several serving processes on SQLite.

**In a browser worker** (#913, #914), leave `Db` empty. Each call opens a
separate in-memory SQLite database with one connection and loads the tables
from `wasm/schema`. Closing a connection from `Dial` leaves that database
alive. Close those connections and then call `Roster.Close` to discard it.
Opening again starts empty, even in the same worker.

```go
r, err := embedded.Open(ctx, embedded.Config{
    Watch: config.WatchConfig{Broker: config.BrokerNone},
})
```

Use `config.BrokerMemory` with the app's loops if the demo needs a stream.
Other brokers and any database settings are refused. Use
`embedded.ParseDocument` on the bytes shipped with the app. `ReadDocument`
requires a filesystem. Keep the demo's names and data local to the worker.
Anyone running the page controls its copy of roster, including `Own` and
`As`.

[Album](../examples/embedded/wasm/main.go) uses the public API to install
its role, read a name and check that the role cannot suspend that person.
It also forgets them and opens another roster. See
[the worker setup](development.md#the-sandbox) to build and run it.

**Roster's own front doors are declared.** The Login App and the account app
write their rows in every tenant at start -- the holder, its role, the binding
and the nomination -- because the deployment's configuration turned them on, so
those rows carry `roster.declared` and are read-only to everybody at a port: no
tenant ends them, narrows them or disables them (`server/core/declared.go`).
Turning one off is taking it out of the configuration, then erasing what is left
from the box ([operating.md](operating.md), *Declared rows*). An app installed
with `app install` is not declared: it is the operator's act, and the tenant's
from then on.

**An installed app's holder says it is an app's.** `install` labels the holder
it makes, or takes with `--adopt`, `roster.app`, the name the app was installed
under, and a second run puts it back where it is gone; `uninstall` leaves it,
since the holder is still an app's. A tenant's holders are not all people, and
**a directory built on roster skips a holder that carries either label,
`roster.declared` or `roster.app`**, as roster's own do -- the LDAP directory,
the SCIM endpoint and `roster scim adopt` ask that one test
(`rstr.Holder.NoPerson`) -- rather than leaving out itself by name. Both are
roster's to write, and a request at a port that carries either is refused.
Nothing reads `roster.app` to decide what anybody may do; `install` reads it to
know the app's own holder again.

**A holder of the app's name that is already there is not taken silently.** It
is somebody's -- a person, an earlier app holder with a key and a role -- and
the app's key would be answered with everything it holds, while whoever signs
in as it would hold the app's methods. `install` refuses it unless it is the
app's own -- it carries `roster.app` with the app's name, so a second run goes
on whatever it holds, the app's own key among it -- or holds nothing but the
app's own role, and `--adopt` says to use it anyway, printing what it held. The start-up provisioning of roster's own apps skips such a
tenant and says why, rather than failing for every tenant. A holder of the
app's name that carries another app's `roster.app`, or none, is refused as
before, whatever key it holds.

**Somebody has to hold an app's methods at the app before they can grant them.**
Nobody hands out what they do not hold, and it is asked at the app the role
names: what somebody holds at roster hands out nothing at an app, and the other
way round. A tenant's first administrator is bound `/roster.*/*`, which is
nothing at Loft. So a roster operator, at the box, starts it: `roster app
install --serves … --administer …` binds the people it names a role of the
app's naming its methods, and from there it is the tenant's to hand on, at that
app.

### The roles an app ships

An app that comes with roles -- Loft's owner, administrator, manager, member
and auditor -- writes them into the tenant itself, as the holder it is there,
and from then on they are the tenant's: bound to people in the user console,
given more methods or fewer there (`Role.Widen`, `Role.Narrow`), replaced or
erased. Nothing here is a privilege only an app has; it is three ordinary facts
lined up.

1. **The app holds what it writes.** A role is a grant when it is written, and
   nobody hands out what they do not hold at the app it names
   (`server/core/escalate.go`). So an app is installed with its own package in
   a role of its own (`--serves`), and writes and widens its roles with the
   verbs `app-administrator` names, which `install` binds it for itself:

   ```sh
   roster --as admin app install --tenant acme \
     --allow '/roster.HolderService/Reaches,/roster.SyncService/Watch' \
     --serves '/loft.*/*' \
     --administer admin \
     loft
   ```

   A pattern, and not today's list of its methods: the app widens its roles by
   methods it has not written yet, and holding the pattern is what lets it.
   It gives nobody anything at the app, which asks roster about whoever calls
   it and is never called as itself.
2. **The people it is to be administered by hold them too** (`--administer`),
   or nobody in the tenant could bind the roles the app writes: binding one is
   a grant at the app, and a tenant's first administrator holds nothing there.
   And they hold roster's verbs for the app (`app-administrator`), which is
   what binding one is at roster.
3. **The app writes with `Role.Add`, and widens with `Role.Widen`.** At its
   own setup -- `loft init` -- each role it ships is added under its alias, as a
   role of its own (`app` is the holder it is), and one already there is the
   tenant's and left as it is. At an upgrade that
   brings a method -- an RPC a member may call, a permission method -- each
   role is widened by it with `RoleService/Widen`, which adds and never takes
   away: a method the role already holds or covers is not added, nothing new
   is no write, and a role the tenant narrowed stays narrowed in everything the
   upgrade did not bring. `Patch` stays closed on the wire; a widen is a patch
   the layer makes, held to the same rule over the role's whole list
   (`proto/ext/app/role_svc.ext.proto`, `server/core/widen.go`).

What the app widens by is its own to keep: the methods each role gains with a
release, and not each role's whole list, or an upgrade puts back what a tenant
took out -- with `Role.Narrow`, in the user console, one method at a time. A
role the tenant made wider than the app holds -- a method the app does not hold
at itself -- is refused a widen, as a patch of it would be, and is the tenant
administrator's to change, who holds what is in it.

**Or the app ships them in its document**, and the operator's install writes
and widens them (§ *Installing one*): its `roles`, each with what each release
gave it, made as the app's at the first `roster app install --file` in a
tenant and widened at each later one by what the releases since the tenant's
record added -- the same rule as above, kept by roster rather than by the app.
The release a tenant has had is on the app's holder there
(`roster.app.release`), so a release that adds a method is one more entry in
the document and the same command run in each tenant; what is put back where
it is gone is the flags' rows, and a shipped role the tenant erased is said and
not made again. An app that writes its roles itself, at its own setup, keeps
its own record of the release, as Loft keeps its ledger.

Somebody has to be bound to the first of them. An administrator of the tenant
does it, or an app's administrator (§ *An app's administrators*), who holds
`BindingService/Add` for the app and the app's methods at it; an app's setup
that names its first owner does it itself, with the `BindingService/Add` it
holds for itself -- a grant like any other, and one the app holds at itself. A role of the app's is bound to a person
or to a group of the app's (§ *An app's groups*), and held in no team. An app running roster in its own process writes the same
rows through that roster's own door (`embedded.Roster.Own`), and calls `Holders.Recheck` after where it named no broker.

## The three shapes

| | **A** roster-hosted, shared | **B** roster-hosted, one per tenant | **C** self-hosted |
| --- | --- | --- | --- |
| who runs the instance | a roster operator | a roster operator | the tenant |
| how many tenants one instance serves | many | one | one |
| its rows | one database, partitioned by tenant | its own database, or a shared one partitioned by tenant | the tenant's own |
| the key it holds | one `rk_` | one `rk_` | one `rt_` |
| where that key's holder is | the control plane | the control plane | the tenant |
| who it acts as in a tenant | the holder that tenant **nominated** for it | the holder that tenant nominated for it | the holder its key hangs off |
| what a request carries | `authorization: Bearer rk_…` and `roster-at: <the name it arrived at>` | the same, with `roster-at` fixed in its configuration | `authorization: Bearer rt_…` |
| whose name is in the tenant's trail | the nominated holder | the nominated holder | the key's holder |
| who decides what it may do there | the tenant administrator, by that holder's bindings | the same | the same |
| may it act in another tenant | yes, wherever it was nominated | no, provided each instance has its own control-plane holder (below) | no |

The Login App is A when a roster operator runs it for everybody and C when a
tenant runs their own; glossary, *the Login App*.

## A -- one instance, many tenants

```
control plane   @owner/loft ── rk_ (one key; every live key here borrows)

tenant acme     Host  loft.acme.example           names say which tenant
                @acme/loft                        who the app is here
                Nomination  borrower=@owner/loft → @acme/loft
                Binding     role loft-app → @acme/loft

tenant beta     Host  loft.beta.example
                @beta/loft
                Nomination  borrower=@owner/loft → @beta/loft
                Binding     …
```

A request says which tenant it is about -- by a name the tenant answers at, or
by the tenant itself when the app has no name to give (a directory has a DN, a
job its own configuration):

```
authorization: Bearer rk_…
roster-at: loft.acme.example        or        roster-at: @acme
```

roster resolves the name to its tenant through the `Host` (or takes the tenant
as written), then finds the
`Nomination` in that tenant for **the control-plane holder the key hangs off**,
and answers the call as that holder: their bindings, their tenant, the wall
narrowing every read (`server/keys/at.go`). Nothing about the frame is the
key's own -- its `methods` are not consulted on a narrowed call.

What the key's `methods` are for is the call that **does not** name a tenant,
across all of them, as the key. The Login App has two: `WhoseHost`, because it
has to work out whose flow a challenge is before it can narrow, and
`SyncService/Watch`, one stream that hears every tenant's sign-outs -- and none,
where `login.tenants` says which tenants it serves: then it asks both as its
nominee in each ([login.md](login.md), *A door for some tenants only*). A product
that always knows which tenant a request is about has none, and is minted with
nothing on it:

```sh
roster --as admin control key add --narrowed loft
```

which is refused as itself and answered as whoever each tenant nominated (#74).
An app that has to learn which tenants it serves adds one method:
`--allow /roster.NominationService/List` (§ *One client for all three*).

An app above many tenants that shows somebody **their** tenants -- a portal
listing *my workspaces* -- asks `FrontService/WhoseAddress` with its key as
itself: every tenant an address is on a person's row in, the holder there, and
whether the address is proved there, which is that tenant's word. It is a wide
grant (`usage/wide-grants.md`), every customer's people by address, so the app
asks it only of an address its person has proved to it first, and the list it
draws is where they may sign in, each sign-in naming its tenant.
[portal.md](portal.md) is such a portal built whole, with one key: the
workspace made, the portal narrowed to it as the app installed there, and what
its document lets it set.

Three things follow from the nomination being found by the key.

- **A key nobody nominated is refused.** It does not borrow whoever a name
  pointed at; that was `Host.acts_as`, and any `rk_` could (#73).
- **Two apps arrive at one name as two holders.** The Login App narrows to the
  host of a product's redirect, which is the name the product is served at; the
  product narrows to the same name. Two nominations, one per app.
- **Nominating is a way in.** Writing one hands whoever holds the key that
  holder's bindings, so nobody nominates a holder wider than themselves
  (`server/core/nomination.go`).

Setting a tenant up for an A app is `roster app install` in that tenant (§
*Installing one*), and a `Host` for its name, if it is reached by one. A roster
operator does it, once per tenant (#75).

**Every live key on the app's control-plane holder borrows through the
nomination**, not only the one just minted: `install` names them. Rotate by
minting the new key with `--name`, then revoking the old one.

## B -- one instance per tenant

The same as A, with `roster-at` written into the instance's configuration
rather than taken from the request, because there is only one answer.

**Give each instance its own control-plane holder** (`@owner/loft-acme`,
`@owner/loft-beta`). The nomination is found by the key's holder, so instances
sharing one holder share every nomination: acme's instance could name beta's
host and be answered as beta's holder. A holder per instance is what makes
*only acme nominated this one* true in roster, and it is the line that confines
the instance -- not the configuration.

**roster confines who the instance is, and not what its database holds.** Two
instances on one database with one database login are one instance as far as
the rows go: whichever of them is compromised reads every tenant's, whatever
roster would have answered. A shared database needs its own per-tenant
confinement -- a login per tenant with row-level security, or a schema per
tenant. roster cannot do that half.

## C -- the tenant runs it

One `rt_`, on a holder in the tenant, minted by the tenant (`ApiKey.Issue`) or
for them (`roster key add --tenant … --holder …`, § *Installing one*). It
resolves to that holder, in that tenant, with that holder's bindings narrowed
further by the key's own `methods`. No `roster-at`: there is nothing to narrow,
and a request carrying one with an `rt_` is refused.

The tenant sees the holder in their own directory and can revoke the key, which
is the property C is chosen for. Loft runs in this shape, and
[loft.md](loft.md) is what it asks of roster, step by step, and what each step
is on roster today.

**C, held several times.** Somebody who is not a roster operator -- a third party
integrating with several of your customers -- cannot hold an `rk_`: the control
plane is the roster operator's. It holds one `rt_` per customer that minted one,
each answering in that customer's tenant alone. That is not a fourth shape, just
C for each tenant, and it needs nothing from roster that C does not.

The account app and `ldap serve` take `--tenant-key alias=rt_…` for exactly this case,
a tenant running its own copy. Run by a roster operator for everybody they are A,
each with one deployment key (#76).

## How a call is decided

Two calls, decided in two places: one to roster, which roster decides, and one
to the app, which the app decides with what roster answers it about the person.

### A call to roster

In the order it happens ([usage/rules.md](usage/rules.md) § *In what order a
call is decided*):

1. **Who is calling**, by the credential: a console's session cookie; a key --
   an `rt_` as its holder, an `rk_` as itself or, with `roster-at`, as whoever
   that tenant nominated for it; or a delegation in `roster-as` beside the key
   that presents it, answered as the person it is about
   ([usage/ways-in.md](usage/ways-in.md) § *A delegation*). A key's own
   methods, and a delegation's, narrow what its holder holds and never widen
   it. A key for an app is no credential here at all.
2. **The gate**: a role of roster's names the method -- held through a
   binding, a place on a team, a manager's place in a group, or the tenant's
   `self-service` role. An app's roles are not read here: a role of Loft's
   naming `/roster.HolderService/Erase` gives nothing at roster.
3. **The wall**: which rows that grant reaches. Never another tenant's; inside
   the tenant, where the caller holds *the method this call is* -- across the
   tenant, in a site, in a team, in a group they manage, over their own rows
   alone (`self-service`), or **for an app** (`Binding.app`), that app's rows
   ([usage/permissions.md](usage/permissions.md) § *Held for one app*). A row
   out of reach is answered as a row nobody has.
4. **The rules** that hold whoever is asking, one line each in
   [usage/rules.md](usage/rules.md). The three an app's author meets first:
   - **A grant is at one app**: a role of an app's gives nothing at roster, a
     role of roster's names what roster serves -- `/loft.*/*` in one is refused
     where it is written -- and `Reaches` is answered of the app asking
     ([§ Nobody is given more than they were
     given](usage/rules.md#nobody-is-given-more-than-they-were-given)).
   - **Nobody hands out what they do not hold**, asked at the app the role
     names: why an app is installed with `--serves`, and why its first
     administrators are named by `--administer`
     ([§ Nobody hands out what they do not
     hold](usage/rules.md#nobody-hands-out-what-they-do-not-hold)).
   - **Nobody writes a way into an account wider than their own**: a key or a
     delegation for somebody other than the caller is one, compared at roster
     ([§ Nobody writes a way into an account wider than their
     own](usage/rules.md#nobody-writes-a-way-into-an-account-wider-than-their-own-or-takes-one-away)).
5. **The deployment's hook**, where it has one: a write its `hook:` names that
   everything above let through is asked of a service the deployment runs
   (`roster.hook.v1.HookService/Review`), which may refuse it and do nothing
   else; a read or a way in is never asked
   ([operating.md](operating.md#a-hook-a-deployment-refuses-a-write-by)).

### A person calling the app

Whatever the shape, a request from a person arrives with one of:

| credential | how the app checks it |
| --- | --- |
| a session of the app's own, made when they signed in (a password through `VouchService/Verify`, or the issuer's tokens) | the app's own store; and held to roster on every call (`standing`, [relying-app.md](relying-app.md)) |
| an access token from the issuer, `aud` = this app | the issuer's keys (`/.well-known/jwks.json`, JWT access tokens); `aud` must name **this** API; `sub` is a `Holder.id`. See *People's tokens* below |
| an `rt_` of the person's **for this app** (`ApiKey.app`; a script) | `payday.TokenService/Introspect`, which answers a key to the app it is for and to no other: the holder, tenant, the key's methods, its scope and which key it is (`credential_id`, the key's identifier). A key of roster's, or another app's, is answered as a token that is none (§ *Giving an app's users API tokens*) |
| an `rd_` this app was given | `Introspect` answers only the receiving app and supplies the delegation's `credential_id`. To use [`relying.Api`](relying-app.md#a-server-called-from-a-terminal-relyingapi), set `Delegations: true`. |

and then asks roster what that person may call **at the app**, with
`HolderService/Reaches`, and decides with `frame.Covers` against the method being
called -- reading `everywhere` if the app has no sites of its own. An app asks
about itself, and the answer is of its own roles (`Role.app`): what somebody holds
at roster, or at another app, is not in it. Naming another app, or `roster`, is
answered only to a caller who holds `/roster.BindingService/List` across the
tenant -- or, naming an app, for that app (§ *An app's administrators*) -- since
it adds up what those lists already answer them, which an app installed with
`reach.Methods` does not. `methods` is the gate's union,
which roster's wall then narrows for a grant bound at one site or held in a
team; an app with no such wall would hand that grant everywhere. `everywhere`
is the part that needs no narrowing. And a suspended holder reaches nothing:
their credentials are refused before any of this, and an SSO token minted
before the suspension is answered with nothing to cover.

**What is read to answer it** is the bindings of the app's roles that reach the
person: to them, and to a group of the app's they are in (`cmd/policy.go`).
A role of an app's is held in no team and is no manager's role, so nothing else
carries one. There is no denial and no exclusion: what somebody may call is
the union of what reaches them, and taking it away is ending a binding or a
place in a group (§ *Reading an app's users and what each may do*).

The app's own
permissions are its own RPCs, and anything finer than one RPC is a **method of a
permission service** the app declares in its own proto package -- for example
`loft.AdminService/SeeEveryTenant` -- named in a role like any other
method. **A role says whose methods it names** (`Role.app`, the holder the app
is answered as): a role of Loft's is read by Loft and by nobody else, and gives
nothing at roster or at another app, whatever its methods are called -- a
method's name is no app's, and two apps may both serve one. A role is a bundle
of those; an app asks about the permission and never
about the role's name, so a role can be split or renamed without the app
noticing. Nor about which group or team somebody is in: a membership nothing is
bound to is guarded by nothing ([usage/permissions.md](usage/permissions.md) §
*Membership is not a permission*).

A key's own `methods` -- this app's, since the key is for it -- are not part
of that: `Reaches` answers for the person,
so a call that came with a key whose list is narrower than its holder's is the
app's to hold to that list, as `Introspect` answers it, and `reach` says yes
wherever the holder may. So is a key's scope, which is the app's own word and
which nothing of roster's or payday's narrows by (§ *Giving an app's users API
tokens*). A delegation adds nothing either: an `rd_` the app was
given names who it is about, and what that holder may call at the app is
`Reaches` of them again.

Every shape asks the same questions in the same order, so this half of an app is
written once, here: `reach`, below. What the app may keep of the person beside
that, and what it asks roster each time, is [relying-app.md](relying-app.md)
§ *What an app keeps of somebody, and what it asks*.

### Asking it: `reach`

The paragraphs above, as a package an app imports beside `standing`
([relying-app.md](relying-app.md)) and wires the same way -- the same
connection, and the same `As` saying who the app is in the tenant:

```go
reaches, err := reach.New(reach.Config{Conn: conn, As: as})

// In the app's gate -- payday's gate.Policy.May -- for every call, where an
// error is the caller's answer: PermissionDenied for a method denied,
// Unavailable for a roster that could not be asked, in the package's words.
err = reaches.May(ctx, call.Actor, call.Action)

// And inside a method, for a permission finer than it:
err = reaches.May(ctx, call.Actor, "/loft.Permission/BookForOthers")

// Marked to run in every process, as standing's follower is:
s.Spin = append(s.Spin, reaches.Follower("loft.roster-reach"))
```

- **`Holders.May` is `Reaches` and `frame.Covers`**, read from `everywhere`:
  what an app with no sites of its own grants on. It is the app asking about
  itself, so the answer is of the app's own roles, and it names no app. `Holders.Reach` hands over
  the whole answer -- for an app that narrows by sites itself, and for a page
  that draws what somebody may do.
- **Kept for `standing.HeldTtl`**, half a minute, which is how long a session
  is held to roster too: a change there lands in an app no later than one
  number says. A roster that could not be asked is not asked again for
  `standing.HeldRetry`, and a call that ends while roster is asked keeps
  nothing, as `standing` learned from Loft. `Holders.Recheck` drops one holder
  at once, for a change the app made itself on the roster in its own process
  where that roster names no broker, and so has no stream.
- **Dropped when roster says so.** roster's stream says when what somebody may
  call may have changed -- a role, a binding or a membership that reaches them
  was written, or a group or a team they are in was erased,
  `SYNC_REASON_REACH` (`proto/app/sync.proto`) -- and the follower
  drops what is kept of anybody it hears of, a suspension or an erasure as
  much as a role. `standing`'s follower passes those events by, so an app
  running both holds two streams, one each. Both pass by an event about
  nobody, which is what a tenant's names changing is (`SYNC_REASON_NAMES`),
  and drop nothing for it.
- **A roster that cannot be asked is a refusal**: `reach.ErrUnreachable`,
  which is `standing`'s own, so an app tells its caller *this is not your
  doing* the same way whichever asked. So is one that does not answer within
  `standing.HeldWait`, five seconds, and an `As` that failed, whose error is
  beside it; `ReachOf`, `Reach` and `May` all say it.
- **What it answers may be handed to the caller as it is.** Each error is
  itself a gRPC status of the package's: `ErrDenied`, and nobody there, is
  `PermissionDenied`; `ErrUnreachable` is `Unavailable`; a call that ended is
  what gRPC says of its context; `ReachOf` of nobody is `NotFound`. Its message
  is the package's sentence and nothing else -- not roster's refusal, not the
  method, not where roster is dialed -- while `err.Error()` says everything for
  the app's log, and `errors.Is` still finds the values and the app's own error
  from `As` (`TestWhatIsAnsweredCanBeHandedToACaller`). An app that wraps the
  error before it returns it has chosen its own words. A method roster does not say they may
  call is `reach.ErrDenied`; so is anybody roster has nobody by, and anybody
  suspended, who reaches nothing.
- **What its role holds**: `reach.Methods`, which is `HolderService/Reaches`
  and `SyncService/Watch`, beside `standing.Methods`.

`reach/reach.go` and `reach/follow.go` are the package, and its tests run both
rosters, as `standing`'s do. An app's tests can run them too: `rostertest` is
roster itself for a test, a deployment of its own on a loopback port
(`NewExternal`) or roster in the test's process (`NewEmbedded`, which is
`embedded` on a temporary database), with the app
installed and the acts a test makes happen -- a role of the app's and a binding
of it (`Role`, `Bind`), a suspension -- made where the stream hears them. A
test then meets the wire the app will meet, and keeps no double of it. The
issuer for a test of the app's own sign-in is payday's `auth/authoidc/oidctest`,
which holds a relying party to what a real issuer does.

An app that ships a document installs from it in its tests too:
`rostertest.Document(d)`, with the document an operator installs from
(`embedded.ReadDocument`), installs the app on either roster as `roster app
install --file` does, in place of `Allow` and `Serves` -- so a test meets the
release recorded on the app's holder and the roles the document ships, and
the app keeps no list beside the file for its tests. The tenant's own key for
the app (`External.TenantKey`) allows every method the document calls
(`Document.Calls`). And a test of a roster that keeps second factors asks for
the deployment's key ring by `rostertest.VouchKeys`, as an operator writes
`vouch.keys`; it is `NewExternal`'s alone, since `embedded` takes no key ring
(#788). Neither is a way to set anything else of roster's configuration: a
test's roster is one a deployment could be.

### One request, end to end

Loft in acme, shape C, installed as above with `VouchService/Verify` and
`HolderService/Get` in its `--allow` as well, and its key listing them. erin,
Loft's administrator, has made a role of Loft's, `loft-member`, naming
`/loft.AssetService/Get` and `/loft.Permission/BookForOthers`, bound it to
`loft-users`, a group of Loft's, and put fred in the group:

```
fred   ─ POST /session {login: fred, password} ─▶ loft
loft   ─ Bearer rt_(loft) ─▶ VouchService/Verify {who: {alias: fred}, kind: password, secret}
       ◀─ {ok: true, holder: <fred>, tenant: <acme>}             # the tenant is the key's
loft   ─ HolderService/Reaches {ref: {id: <fred>}}               # at Loft: it names neither app nor roster
       ◀─ {methods: [/loft.AssetService/Get, /loft.Permission/BookForOthers],
           every_site: true, everywhere: [the same]}             # loft-member, through loft-users
loft   ─ its own session for fred ─▶ fred

fred   ─ the session ─▶ /loft.AssetService/Get
loft   ─ standing: Held(fred, when the session began)            # HolderService/Get, kept half a minute
       ─ reach: May(fred, /loft.AssetService/Get)                # the answer above, kept as long
       → one pattern of everywhere covers it → served

erin   ─ GroupMembershipService/Erase {fred's place in loft-users} ─▶ roster
roster ─ SyncService/Watch ─▶ loft: fred, SYNC_REASON_REACH
loft   ─ reach's follower drops fred; at his next call Reaches answers {methods: []}
       → reach.ErrDenied → PermissionDenied
```

Nothing in it is Loft's to work out but what a method means: who fred is, what
he may call there and when that stopped are each one call, answered by roster
as Loft's holder.

### People's tokens

A page that signs somebody in gets an **ID token**: it says to that page who
signed in, and its `aud` is the page's own client. It is not for calling an API.
Sent to two APIs that both accept `aud=<page>`, either one can replay it at the
other as that person -- a log line or a compromised container is enough.

So each API is an **audience**, a name of its own (`urn:example:api:loft`), and a
page asks the issuer for one access token per API it calls, sent only to that
API:

- the issuer issues access tokens as JWTs (`STRATEGIES_ACCESS_TOKEN=jwt`,
  `deploy/hydra.yaml`), signed by the keys it publishes;
- the page's client is allowed the APIs' audiences (`"audience": [...]` in its
  registration), and asks with `audience=` -- silently, once it is signed in,
  since the issuer remembers the session; the Login App grants what was asked;
- the API takes only an access token whose `aud` names it, which an ID token
  (aud = a client) never does.

Nothing else changes: `sub` is the holder, and what they may call is still
`HolderService/Reaches`, never a claim in the token. `docker/flow.sh` walks it
against Hydra.

### An app that cannot ask

What this page asks of an app is that it calls `HolderService/Reaches`. Some
relying parties cannot -- Dependency-Track, kube-apiserver -- and grant on a
list of names in the token instead. For them a client is registered for the
`groups` scope, and its tokens carry the person's groups that a tenant's
administrator showed to that client and nothing else of their membership
([login.md](login.md) § *A relying party that grants on groups*). It is a copy
that lives as long as the token, which is why an app that can ask still does,
and never grants on `groups` or `teams` itself.

### A station that reads badges

An app whose people walk up to something -- a line's terminal, a time clock --
and present a card and a PIN asks roster whether the PIN is the one for that
card. **The station is a holder of the tenant**, or the app its stations belong
to is: bound a role that names `BadgeService/Verify`, and bound it **in a site**
where the stations are a site's, so that a station in Seoul checks the badges of
Seoul's people and a Busan card is a card nobody has to it. It asks with its own
key, and the tenant is its own; the request names none.

```
BadgeService.Verify { code: <what the card says>, pin: <the digits typed> }
  -> { ok: true, holder: <the person>, tenant: <their tenant> }
  -> { }                  # nobody's card, a wrong PIN, somebody stopped, somebody out of reach
  -> { locked: true }     # too many wrong PINs; somebody who administers them unlocks it
```

Write the station against the three answers and nothing else: `ok` is whoever
`holder` is, `locked` is a person to send to whoever administers them, and
anything that is not an answer -- an error, a timeout -- is roster not having
answered, so the station waits. `ok` is never told apart from `{}` by anything
but itself, so a station cannot learn who a card is without its PIN.

What the station holds afterwards is **the app's own**: a presence, the row
the app writes on that answer to say this person is at this station, which
payday's `auth.Represent` reads at each call the station makes for them -- the
station the caller, the person the actor (payday's guide, *Work at a shared
device, or through an agent*). It is not a session of roster's: `Verify` makes
no session, no delegation and nothing to sign out of, and nothing of roster's
asks whether a station still has somebody at it. Who may do what at the app
once they are there is `HolderService/Reaches`, as for anybody.

Each verification that answered somebody is on the access record, under their
tenant, naming the station and the badge. Badges are written by whoever
administers the tenant's people (`BadgeService/Enrol`,
[usage/ways-in.md](usage/ways-in.md) § *A badge and a PIN, at a station*), not by
the app.

## Giving an app's users API tokens

What it is for: a page of the app's own where somebody mints a token for a
script, narrowed to some of what they may do at the app, sees the tokens they
have, and ends one; and a command line of the app's that signs in. The token
is a key **for the app** (`ApiKey.app`): spent at the app, answered there by
`Introspect`, and no credential at roster -- a script that calls Loft holds a
key for Loft, and one that calls roster a key of roster's
([usage/ways-in.md](usage/ways-in.md) § *A key for an app*).

**Minting one is the person's own**, since a key acts as them: it is
`ApiKeyService/Issue`, called as the person, with their own reference and the
app, and held to what they hold **at that app** -- each method one they hold
there, or it is refused. What it may be narrowed to is some of those methods,
with a name and, if it is to stop, an end (`date_expired`) -- and, finer than
any method, whatever the app narrows it to itself, by the key's **scope**
(below). An app's server is
not the person, and is given two roads to the call:

- **Through a delegation the person approved.** The app's page begins a
  terminal's sign-in asking to act for them (`delegate`), naming
  `/roster.ApiKeyService/Issue`; the person approves it at the front door, and
  the app's server polls and keeps the `rd_`, beside its own key and never in a
  browser. From then on, for as long as the delegation lives
  (`delegation.life`, a day at most), it mints as them, for whatever its page
  offers ([usage/ways-in.md](usage/ways-in.md) § *One somebody hands an app*).
  A delegation that lists `ApiKeyService/Issue` is a key that mints keys
  ([usage/wide-grants.md](usage/wide-grants.md) § *A key that mints keys*): each
  key it mints is held to what the person holds at the app, and not to the
  delegation's own list.
- **One key at a time, approved at a terminal's sign-in.** The app's server, or
  its command line, begins one naming the app, the key's name and what it may
  call -- and its scope and its end, if it has them -- the person approves that
  key at the front door, shown each of them, and the poll answers it once to
  whoever holds the code ([usage/ways-in.md](usage/ways-in.md) § *For an app*).
  Where they say yes and roster will not make the key -- a method they do not
  hold at the app, a name they already use -- the next poll answers
  `{"error": "refused", "error_description": …}`, in the sentence they were
  shown, and the code is over, so the app's page can say so at once.

**A key for an app may allow nothing**, by either road and at `roster me
issue-key --app` and `roster key add --app`: its list of methods is empty, and
all it says is who its person is there, its scope and its end. It is for an app
that reads only that and keeps what the person may do itself, as it does for a
browser -- one that declares no methods has nothing to put in a key -- and
anybody of the tenant may have one, whatever they hold at the app. A key of
roster's own that allows nothing is refused still, and so is a delegation. What
such a key opens is the app's to say, by what the app asks:

- **An app that asks what the key may do refuses it every call.** That is one
  that checks a key as below, both questions asked: `bearer`'s `Caller.May` is
  no to every method, whatever the person holds
  (`TestAKeyThatAllowsNothingSaysWhoAndMayDoNothing`), and an app on payday's
  wall is answered a list with nothing in it. Nothing changes for an app that
  did as this page says.
- **An app that reads only whose the key is, is open by it to that person**, as
  their sign-in there is -- and to whoever may write a way into their account,
  who may mint them one ([usage/wide-grants.md](usage/wide-grants.md) § *A
  person's verb, across the tenant*). An app of that kind that lets in fewer
  than everybody who may sign in asks so itself.
- **A terminal's sign-in is told from a key made for a script** (`sign_in` at
  `Introspect`; [usage/ways-in.md](usage/ways-in.md) § *A terminal, signed in
  from a browser*). A server called from both reads a sign-in that allows
  nothing as its person and refuses the other, which is what `relying.Api` does
  ([relying-app.md](relying-app.md) § *A server called from a terminal:
  `relying.Api`*).

**A key is a sign-in only where what asks for it says so** (`sign_in`), by either
road. An app's own command line does (`terminal.Asking.SignIn`), since a person
signs in at it. A page making a key for a script does not, and `relay`'s
`Minting`, below, never does: that key goes on when its person signs out
everywhere, is ended by name, and opens nothing at `relying.Api` where it names
nothing (`TestAKeyAPageMakesIsNoSignInAndATerminalsIs`).

Nothing is minted without the person's yes at the front door, and the switch
that opens both is the deployment's `account.terminal`.

**The client of both is roster's**: `terminal` (`terminal/terminal.go`), the
one `roster sign-in` is a caller of, which imports the standard library alone
and is held to the front door by the front door's own tests. The app's server
begins with `Begin`, hands the code to its page, and waits with `Wait` in a
request of its own, or asks once with `Poll`; the page does not begin one
itself, since a browser's request from another origin is refused by the
account app's guard (`frontdoor.Guard`), and what the poll answers is kept on
the server. Its tests have the account app in `rostertest`
(`External.Account`), the real one in front of roster for a test, with
somebody there to approve the code or deny it.

**The second road is a handler an app mounts**: `relay`'s `Minting`, the two
requests a page needs and nothing of a delegation, so that no app writes them
around `terminal` by hand. It stands behind whatever puts the app's session in
the request's context, and is told the front door's address:

```go
r, err := relay.New(relay.Config{
	// Conn, As, Who and App, as below, and
	Account: terminal.Account{At: "https://account.acme.example"},
})
mux.Handle("/keys/", http.StripPrefix("/keys", r.Minting()))
```

| The page posts, in JSON | and is answered |
| --- | --- |
| `/keys/begin` `{"name", "allow": […], "scope", "date_expired"}`, the last two if it has them, and `allow` left out for a key that allows nothing | `200` `{"handle", "user_code", "verification_uri", "verification_uri_complete", "expires_in", "interval"}`: where to send the person, and how often to ask |
| `/keys/poll` `{"handle"}` | `200` `{"token"}`, once; or `400` `{"error"}`, one of `authorization_pending`, `slow_down`, `access_denied`, `expired_token`, and `refused` with `error_description` |

The names and the words are the front door's
([usage/ways-in.md](usage/ways-in.md) § *For an app*), and so are the status and
the sentence, in plain text, of what it refuses. `401` is nobody signed in at the app,
`502` a front door or a roster that could not be asked, and `501` an app that
named no front door.

- **The page names no app.** The key is for `Config.App`, and `app`,
  `delegate` or `sign_in` in the body is refused, as any field not named above is
  (`TestTheKeyIsForTheAppWhateverThePageSent`).
- **The device code stays on the server**, in this process's memory or in the
  store an app with several replicas hands (`Config.Pending`). The page holds a
  handle, and another person's, one that lapsed and one that never was are each
  `expired_token` (`TestAHandleIsNothingToAnybodyButWhoBeganIt`).
- **A key is handed only to the person it is for.** A begin names nobody, and
  the key is whoever's said yes at the front door: somebody signed in at Loft
  could begin one, send erin the address, and be handed a key that acts as her.
  So the server asks roster whose a key is before it answers it, and one that is
  anybody's but the person's its session names is ended, its name free again,
  and the page is told `refused`
  (`TestAKeySomebodyElseApprovedIsEndedAndNotAnswered`). One that could not be
  checked, or not ended, is `502` and handed to nobody, with the key's
  identifier, where it is known, in the app's log.
- **What it needs** (`relay.MintingMethods`) is `TokenService/Introspect`, which `--allow` names, and
  `ApiKeyService/Erase` for the app itself, which `app-administrator` does.
  Held across the tenant by `--allow` instead, `Erase` does not end the key of
  somebody who holds something at roster the app does not
  (`TestAnAppChecksAKeyByIntrospectAcrossTheTenantAndEndsOneByEraseForItself`).
- **The front door sees one address, the app's**, for everybody's begin, where
  a deployment counts tries by address: its `429` and its `Retry-After` pass to
  the page.

**The app's own list is the keys that are for it.** `app-administrator` names
`ApiKeyService`'s `Get`, `List`, `Revoke` and `Erase`, and `install` binds it to the app
for itself -- in C, its key lists them too -- so Loft, as itself, and Loft's
administrators list the keys that are for Loft, of one person or of everybody,
read one, and end one whoever's it is. A key of roster's, or for another app, is not seen by them and not ended,
refused naming Loft; their own keys are theirs as ever. So Loft's page asks
roster as Loft, for the person its own session says is there, with a filter
naming them, and holds that page to its own session, since roster answers Loft
every key for Loft whoever asks it to. A browser cannot ask roster itself:
roster takes no token of the issuer's, and its session's cookie is its own
host's. Ending one is on the trail as Loft's own write. A tenant installed
before `ApiKeyService`'s verbs were among these holds an `app-administrator`
naming fewer, which is used as it stands until somebody widens it.

**`relay` is that list and that ending**, a package an app imports, so that its
server does not write the narrowing itself -- and who the person signed in is,
beside them ([relying-app.md](relying-app.md) § *Who the person signed in is, for
the app's own page: `relay`*). It answers `roster.ApiKeyService` at
the app: `List`, `Get` and `Revoke`, each made to roster as the app and about
the person the app's session names, and nothing else of the service. The app's
page then calls `roster.ApiKeyService` at the app's own origin, with roster's
own messages:

```go
r, err := relay.New(relay.Config{
	Conn: conn,    // roster, as `standing` and `person` are given it
	As:   as,      // and who the app is there, the same function
	Who:  who,     // the person this request's session names, and their tenant where the app knows it; relay.ErrNobody
	App:  "loft",  // the alias it is installed under
})
rstr.RegisterApiKeyServiceServer(server, r.ApiKeys())
```

- **It passes no request on as it came**, since roster answers Loft everybody's
  keys for Loft. A list is given the person and the app in every filter; one
  naming anybody else is refused `PermissionDenied`, and one naming another app
  is this app's (`TestAListNamingAnybodyElseIsRefused`).
- **What roster answers a list is held to the person, key by key.** A filter
  holds only where roster read it, and a roster of another wire than the app's
  build may not. So whose each key is, and for which app, is read off the key,
  and where one is not the person's or not for this app nothing is answered:
  `Unavailable`, with why in the app's log
  (`TestAListRosterDidNotNarrowIsNotAnswered`). An app moves its pin with the
  roster it calls.
- **A key is named by its identifier**, and one that is another person's, for
  another app or roster's own is `NotFound`, in the words a key that never was
  gets, whether it is read or ended
  (`TestAKeyOfSomebodyElsesReadsAsOneThatNeverWas`).
- **`Who` is what holds a page to its own session.** It reads the session and
  never what the page sent. Nobody signed in is `Unauthenticated`, and roster is
  not asked. A token's `sub` is the holder's identifier, read with `pdid.Parse`,
  which takes only an identifier roster or payday made: a test's stand-in makes
  its people's with `pdid.New`.
- **The tenant `Who` answers is read by `List` alone**, which names the app by its
  alias there. An app that does not know it -- one that knows its tenant by alias,
  since a token of roster's issuer does not say its identifier -- answers none, and
  it is read off the person's own row: one read, kept for `person.Kept`, with
  `HolderService/Get` held across the tenant
  (`TestATenantTheAppDoesNotSayIsReadOffThePersonsRow`). Where roster answers
  nothing about the person either, nothing is listed: `Unavailable`, with why in
  the app's log (`TestATenantNobodySaysIsNoList`).
- **What it needs is `relay.ApiKeysMethods`, `ApiKeyService`'s three, held for the app
  itself**, which `install` gives an app that serves methods, as above. Held
  across the tenant by `--allow` alone, roster refuses the app. Each other part
  has a list of its own, held across the tenant by `--allow` but for `Erase`:
  `relay.MintingMethods`, above, and `relay.HoldersMethods` and
  `relay.EmailsMethods`, who the person is ([relying-app.md](relying-app.md)).
  `relay.Methods` is the four together, and an app takes the lists of the parts it
  registers (`TestEachPartAsksRosterWhatItsOwnListSays`).
- **An answer about a key holds the person's identifier and nothing else of them**, and of
  the app its identifier and alias, whatever was selected
  (`TestAnAnswerHoldsNothingElseOfTheHolderOrTheApp`).
- **What roster refuses of the request passes as it is**, code and words. **What
  it refuses of the app** -- a key that is no good, or methods it does not hold
  for itself -- is not the person's to be told, and is `Unavailable` in the
  package's one sentence (`relay.ErrUnreachable`), as a roster that is not there
  is, with roster's words in the app's log
  (`TestWhatRosterRefusesOfTheAppIsNotThePersonsAnswer`).

`ApiKeyService/Issue` is not in it: minting is the person's own, by the two roads
above, and `relay` has the second as `Minting`.

**Checking one it is handed** is two questions: whose key it is, and what they
may call. `TokenService/Introspect`, asked as the app, answers a key for the
app with its holder, its tenant, its methods, its scope and its identifier
(`credential_id`), and anybody else
-- another app, the tenant's administrator -- with `NotFound: no such token`;
then `Reaches` says what the holder may call at the app, and the call is
served where both cover it: the key's methods are the app's to hold it to. A key
ended is none at the next ask. `/payday.TokenService/Introspect` is payday's
and not under `/roster.*/*`, so an app that checks keys names it in `--allow`.

`credential_id` is the key's identifier -- the one `ApiKeyService/List` answers
it with and `/Erase` ends it by -- or, for an `rd_`, the delegation's, and
nothing of the token. `id` names the person, so two keys of erin's are one `id`
and two `credential_id`s. payday puts it on the frame of the call the token
came with, `frame.Must(ctx).CredentialId()`, so a handler can name the key a
call came with: to show it, or to end it. So an app ends the key it was handed
-- a task's, once the task is done -- by the identifier it was answered, with
`Revoke` or `Erase` as itself, and no list and nobody picking from one.

**A terminal's sign-out** ends the key its sign-in was handed. A key of
roster's ends itself by being presented: `ApiKeyService/Renounce` takes
nothing, ends the key the call was made with whatever its list names, and
erases it as `Erase` does, so its name is free for the next sign-in --
`roster sign-out` is that call, and then removes the file `sign-in --out`
wrote ([usage/ways-in.md](usage/ways-in.md) § *Signing a terminal out*). A key
for the app is no credential at roster but for that one call, and its terminal
may know no address of roster's, so it is presented to the front door that signed
it in, `POST /device/end`, which ends it the same way ([usage/ways-in.md](usage/ways-in.md)
§ `POST /device/end`). The app may end one as well, by the identifier
`Introspect` answered, with `Erase` as itself.

The whole of it, as Loft:

```
loft   ─ POST /device/begin {app: loft, delegate: true, allow: [/roster.ApiKeyService/Issue]} ─▶ account app   # once
erin   ─ signed in at the account app, types the code ─▶ "loft will act as you at roster", until when ─▶ yes
loft   ─ POST /device/poll {device_code} ─▶ account app
       ◀─ {token: rd_…}                                         # kept on Loft's server, beside erin's session

loft   ─ Bearer <Loft's key> + roster-as: rd_… ─▶ ApiKeyService/Issue
           {holder: {id: <erin>}, app: {id: <Loft's holder>}, alias: ci, methods: [/loft.AssetService/Get],
            scope: "share:0193…"}                                # Loft's own row, which roster does not read
       ◀─ {token: rt_…, key}                                    # shown to erin once
loft   ─ as itself ─▶ ApiKeyService/List {filters: [{holder: {id: <erin>}}]}    # her keys for Loft
loft   ─ as itself ─▶ ApiKeyService/Erase {id: <the key>}                       # and ending one, its id from the list or from Introspect's credential_id

ci     ─ Bearer rt_… ─▶ loft, at /loft.AssetService/Get
loft   ─ as itself ─▶ TokenService/Introspect {token: rt_…}
       ◀─ {id: <erin>, tenant_id: <acme>, grant: {actions: [/loft.AssetService/Get]}, scope: "share:0193…", credential_id: <the key>}
loft   ─ Reaches(erin) covers it, and so does the key; the share lists the asset → served
```

**A command line of the app's** mounts one command and says its server's
address: `authcmd` is `<app> auth login`, `logout` and `status`, ready made, and
`signin` under it is the same with nothing printed, for one drawn otherwise
([usage/command-line.md](usage/command-line.md)). The app writes no sign-in and
decides none. Its server says where its people sign in, one document
(`terminal.Way`), and the person gives a password at the terminal, with a code
where one is asked for, or opens a browser for what a terminal cannot do. What it
holds afterwards is one of two credentials, and the server reads either as the
person with one handler, `relying.Api` ([relying-app.md](relying-app.md) § *A
server called from a terminal: `relying.Api`*), and asks `reach` what they may do:

- **where the document names an issuer**, the issuer's access token for the app's
  audience (§ *People's tokens*), which renews. The client is a public one,
  registered with a loopback address beside a redirect at the tenant's own host,
  since a loopback redirect says nothing of the tenant
  ([login.md](login.md) § *What changes when Hydra is in front*);
- **where it names the account app**, an `rt_` for the app, by the second road
  above, that says it is a sign-in. It names no method, and is its person there,
  unless the sign-in was narrowed (`--allow`); and it has an end.

`examples/widget` is such an app, whole: one server, one command line, and a test
that signs in with nobody at it.

### Checking one over HTTP: `bearer`

`reach` and `standing` are an app's that dials roster, and cost one that does
not: `rstr` registers every message roster has when a program starts, so an app
that makes three calls links all of them, and gRPC beside. `bearer` is the two
questions above for an app that speaks HTTP, on the standard library alone -- it
asks roster's HTTP listener (`server.http`, with `allow_web`), which answers the
same methods behind the same gate:

```go
callers, err := bearer.New(bearer.Config{
	At:     "http://roster:8080",  // server.http.addr, and not the gRPC one
	Key:    key,                   // the app's own, rk_ or rt_
	Tenant: "acme",                // whose people call it; none beside an rt_
})

// `authorization: Bearer rt_…`, a person's key for the app.
who, err := callers.Key(ctx, token)
// Or an access token of the issuer's, once its signature, issuer, end and
// audience are checked: its `sub` and its `iat`.
who, err := callers.Subject(ctx, sub, issued)

switch {
case errors.Is(err, bearer.ErrRefused):     // 401: the token is none, or no more
case errors.Is(err, bearer.ErrUnreachable): // 503: roster could not be asked
case !who.May("/loft.AssetService/Get"):    // 403
}
```

- **`Caller.May` is both halves**: one pattern of the key's covers the method,
  and one of what its person holds at the app does. A key alone says neither --
  a role taken away leaves the key naming its methods, and a key made at
  roster's shell names whatever whoever made it said
  (`TestAKeyMayDoWhatBothItAndItsPersonMay`). It reads `everywhere`, so a role
  held at one site is not handed across the tenant.
- **A token that is none and a roster that cannot be asked are two answers**,
  and neither lets anybody in. A wrong address, the app's own key refused and a
  role that lacks a method are the second, so a mistake in the app's
  configuration is never told to a person as a bad token, which sends them to
  make another (`TestARosterThatRefusesTheAppIsNoWordAboutTheToken`).
- **Kept for `standing.HeldTtl`**, half a minute, a refusal as much as an
  answer, and a key no later than its own end; a roster that could not be asked,
  for five seconds. There is no stream, so a key ended and a suspension land
  within that; `Callers.Recheck` drops one person and every key of theirs, for
  a key the app ended from its own page.
- **`Caller.Scope` is the app's to narrow by**, as it is on payday's frame
  (below): `May` does not read it.
- **What its role holds** is `bearer.Methods`: `TokenService/Introspect`, which
  is payday's and which `/roster.*/*` does not name, `HolderService/Reaches` and
  `HolderService/Get`.

Nothing in it is generated, so its tests are what a compiler would have been:
each field it reads is held to the field of that name in roster's descriptors
(`TestEachFieldATokenCheckReadsIsAFieldOfRosters`). An app's tests run it against roster
itself: `rostertest.External.Connect` is the address.

**An app with no sign-in of its own, behind a reverse proxy**, checks nothing
itself: `door`, the package, is this check as what the proxy's forward-auth asks,
with a key's scope saying at which hosts it is good, and a refusal that says how
to get one. A deployment runs it from roster's image, as `roster door serve` or
the `door:` block of `roster serve` ([operating.md](operating.md)
§ *One process, or six*). It declares no method, so everybody of the tenant may
have a key for it. Installing it, and what the proxy must be told, are
[relying-party.md](relying-party.md) § *`door`: the same page, and a script with
a key*.

### A key that reaches some of the app's rows

A method says *which calls*; what a hosting service's access token also says
is *which of its rows* -- this token reaches these two repositories. That is
the key's **scope** (`ApiKey.scope`): the app's own word about the key, given
when it is minted (`ApiKeyService/Issue`'s `scope`, through either road above,
or `--scope` at `roster key add`, `roster me issue-key` and `roster sign-in`,
beside `--app`)
and answered back by `Introspect` as it was given (payday's
`TokenIntrospectResponse.scope`). Put an **identifier** there, of a row the app
keeps that lists what the key reaches, and not a description of anybody: it
is said on the trail, and wherever the key is listed.

**What roster does with it** is keep it, bound it (256 bytes at most, and only
on a key for an app: one of roster's that says one is refused, since no app is
there to read it), never change it after the mint, answer it to the app the
key is for and to no other, and show it beside the key's methods wherever the
key is listed -- to the person, at the account page and in `MeService.Get`; to
the app and its administrators, in `ApiKeyService`'s `Get` and `List`; to
whoever reads how somebody signs in. **What it does not do** is read it: no
rule compares it, `mayGrant` holds the methods as it did, nothing of roster's
or payday's narrows a call by it, and the key is exactly as wide at roster and
at the app as its methods say. **An app that does not narrow by its scope has
a key as wide as its methods.**

As Loft: erin keeps her drawings in collections, and wants a key for a
printer that reaches one of them.

1. **Loft keeps the row.** erin's page writes a share of Loft's own, a row in
   Loft's database that lists the collection, `share 0193…`, and asks roster
   for a key whose scope is `share:0193…` (through the delegation she handed
   Loft, or a terminal's sign-in naming Loft).
2. **The key carries its identifier.** roster keeps `share:0193…` on the key
   and reads none of it.
3. **Loft's handler narrows by it.** payday puts what `Introspect` answered on
   the frame each call is served with, so `frame.Must(ctx).TokenScope()` is
   `share:0193…` for a call made with that key, and empty for any other
   credential. Loft's scope beside its wall -- or the handler of
   `/loft.AssetService/Get` -- reads the share and serves only what it lists;
   a path that does not go through Loft's walled reads checks it too, since
   nothing payday generates will (payday's guide, *A token that reaches some
   of your rows*).

It is the key's and not erin's: two keys of hers for Loft carry two, so
whatever Loft keeps by actor -- what erin may see, worked out once -- keeps
nothing of it. And it narrows only: what the key may call is still its
methods, held to what erin holds at Loft, and `Reaches` of erin.

## Reading an app's users and what each may do

**An app's users are the people in its groups and the people bound its
roles.** A group says whose it is (`Group.app`, the holder the app is answered
as; none is the tenant's own), fixed when it is made, and the two are kept to
each other where a binding is written: a role of Loft's is bound to a person or
to a group of Loft's, and a group of Loft's takes Loft's roles and no other
([usage/permissions.md](usage/permissions.md) § *A group*). So Loft's list of
who uses it is the members of its groups beside the people bound its roles,
and `Reaches` at Loft answers each of them what the group's roles give.

**The reads are the lists of those rows**, which the app holds for itself
through `app-administrator` and which answer it its own rows: its roles
(`RoleService/List`), its groups (`GroupService/List`), the places in a group
(`GroupMembershipService/List`, filtered by the group) and the bindings of a
role (`BindingService/List`, filtered by the role). `RoleService/List`,
`GroupService/List`, `BindingService/List` and `ApiKeyService/List` take a
filter by `app`, the rows whose `app` is that holder, so an app whose role of
roster's names one of those lists across the tenant still asks for its own;
filtered by another app, an app's administrator is answered nothing. A binding
of an app's role says no `app` -- its role does -- so the bindings filtered by
`app` are the ones **for** the app, of `app-administrator`, and the people
bound its roles are the bindings of each of its roles. Every list takes a
`select`, as a `Get` does, and brings along what a row names -- the person on a
membership, their alias and labels -- where a row it did not select is its
reference alone. As Loft, over the wire:

```sh
roster role list '{"filters": [{"app": {"slug": {"alias": "loft", "tenant": {"alias": "acme"}}}}]}'
roster group list '{"filters": [{"app": {"slug": {"alias": "loft", "tenant": {"alias": "acme"}}}}]}'
roster group-membership list -o json '{"filters": [{"group": {"slug": {"alias": "loft-users", "tenant": {"alias": "acme"}}}}],
                                       "select": {"holder": {"alias": true, "labels": true}}}'
roster binding list -o json '{"filters": [{"role": {"slug": {"alias": "loft-member", "tenant": {"alias": "acme"}}}}],
                              "select": {"holder": {"alias": true}, "group": {"alias": true}}}'
```

**Not every holder in those lists is a person.** The app's own holder is bound
its `NAME-everything`, and is the manager of every group it made, so a member
of it: whoever makes a group manages it. A holder labelled `roster.app` --
an installed app, this one among them -- or `roster.declared` -- a front door of
roster's -- is no person, and a directory or a list of people built on these
reads leaves it out (`rstr.Holder.NoPerson`), selecting the holder's `labels`
to tell:

```json
{"items": [{"id": "…", "holder": {"id": "…", "alias": "loft", "labels": {"roster.app": "loft"}}},
           {"id": "…", "holder": {"id": "…", "alias": "fred"}}]}
```

**A person's picture is not on their row.** A row's `portrait` carries
references to files, its variants (128 pixels a side, then 512), and the
bytes are `HolderService/Portrait`, a method of its own, which the app's role
names beside `HolderService/Get` where the app draws faces (`standing.Methods`
has both). A page of the app draws one from what `Portrait` answers -- the
image, of the type its `media_type` says (a WebP, an SVG, or a JPEG an earlier
build kept), and its digest, which is the row's, so an app keeps a picture by digest and asks
again only when the row's digest moves. `/portraits/{holder}/{size}` on a
listener of roster's is the same call for a browser, and answers to the cookie
of somebody signed in at roster, which an app's own page does not hold
([operating.md](operating.md) § *Pictures*). The person signed in has theirs at
the app's own origin, by `relay` ([relying-app.md](relying-app.md)). **An app that needs pixels of a
picture reads its type first**: an SVG is kept as a drawing and roster makes
no raster of it, so an app that cannot draw one -- into a PDF, say, or an
e-mail -- draws it itself or draws its placeholder. A browser draws one as an
`img` as it draws any picture.

**What each may do** is `Reaches` of them, at the app (§ *A person calling the
app*), and **when that changes** is the stream: `SyncService/Watch` says
`SYNC_REASON_REACH` of anybody a role, a binding or a membership reaching them
was written for, or a group or a team they are in erased, and `standing`'s
events say a person suspended, signed out everywhere or erased and a tenant
closed ([relying-app.md](relying-app.md) § *Heard: the stream*). `reach`'s
follower and `standing`'s are the two that hear them. A tenant's names
changing -- a `Host` written, proved or let go of -- is said as well, about
nobody (`SYNC_REASON_NAMES`), for what registers a product's names elsewhere,
the Login App among them; an app that cares asks `HostService/List`.

Taking somebody out of Loft is ending their place in its group, or their
binding: there is no exclusion and no denial, and nothing for a reader to
subtract. *Everybody of the company may use Loft* is then not one binding to
the directory's `employees`, which somebody else keeps -- a person in it would
hold Loft's role for as long as they were in it. Somebody puts them in Loft's
group: an administrator, or the app at a first sign-in by a rule of its own,
and an app that enrols people itself is the one that remembers whom it took
out.

### An app's groups

Whoever makes a group manages it, whichever app's it is, and a group's
managers are as they are for every group: a finer hand than the app's whole.
What ends the app's holder ends its groups, in the act that ends its roles,
the bindings for it (§ *An app's administrators*) and the keys for it,
whoever's they are, and a restore of the holder brings back none of the four.

### An app's administrators

**An app's administrator holds roster's verbs for that one app**, and what they
hand out at the app. The first is `app-administrator`, a role of roster's bound
**for the app** (`Binding.app`): its roles, the bindings of them, its groups
and their memberships, and nothing else of the tenant's
([usage/permissions.md](usage/permissions.md) § *Held for one app*). The second
is a role of the app's naming its methods -- `loft-everything` -- since binding
one of the app's roles hands out what it names at the app, and nobody hands out
what they do not hold there.

With both, Loft's administrator makes Loft's roles and groups, binds the one to
the other and to people, puts people in Loft's groups and takes them out, and
lists all of it -- and none of another app's or the tenant's, which they are
refused writing and do not see. They name the people they bind or put in by
alias or identifier, as a group's manager names the people they put in: the
write reads the person through the wall as the write it is, and a grant of no
site reaches the whole tenant. What neither of them holds is a read of the
tenant's people (`HolderService/List`, `/Search`), so they name somebody they
were told of.

The first are whoever `roster app install --administer` names, with nothing
else bound to them; the app's own holder is bound `app-administrator` for
itself, so the app reads and writes what is its own as itself.

They hand both on as they hold them: `app-administrator` for Loft, and Loft's
role, to a second person, who can then do the same. What is held for Loft is
handed out for Loft and no wider, so they make nobody an administrator across
the tenant or of another app. The gate counts the binding for those verbs and
no other: whatever `app-administrator` names, it calls nothing else of
roster's for them. And it is roster's, so a helpdesk that holds no such verb
does not reset their password.

`Reaches` at Loft is answered to them, with nothing else bound to them:
`app-administrator` names `HolderService/Reaches`, and held for Loft alone it
is answered at Loft and refused at roster and at every other app
([§ A person calling the app](#a-person-calling-the-app)). What they are told
of themselves at roster says the verbs among `methods`, names Loft in `apps`,
and holds none of them in `everywhere`.

**Where they do it is the command line, over the wire, as themselves** -- with a
key of roster's in `client.auth`, or one `roster sign-in` got them
([usage/cli.md](usage/cli.md)) -- since roster's consoles have no page of
an app's administrator's yet: their *roles* and *groups* tabs make the tenant's
own, and send no `app`, which a role or a group made by somebody who holds
`Add` for one app alone is refused without. Binding a role is the same form for
everybody, and an app's role says whose it is. As erin, Loft's administrator:

```sh
roster role add @acme/loft-auditor '{"app": {"slug": {"alias": "loft", "tenant": {"alias": "acme"}}}, "methods": ["/loft.AuditService/List"]}'
echo '{"role":  {"slug": {"alias": "loft-auditor", "tenant": {"alias": "acme"}}},
       "holder": {"slug": {"alias": "fred",         "tenant": {"alias": "acme"}}}}' \
  | roster binding add -
roster holder reaches @acme/fred '{"app": {"slug": {"alias": "loft", "tenant": {"alias": "acme"}}}}'
```

and a role of the tenant's own is refused her, naming the app:

```
roster: rpc error: code = PermissionDenied desc = app: you hold /roster.RoleService/Add for @acme/loft, and this role is not @acme/loft's
```

### An app that puts people in

An app whose own screens add people to a tenant -- *invite a colleague* --
writes the person through roster (`HolderService/Add`, and their address), and
then asks for an **invitation** for them (`HolderService/Invite`): a link
roster answers to the app, and the app delivers it, in its own words, in the
person's language and under its own name, which roster has none of. The line it
delivers is the tenant's front door's:

```
<config.front_door>/invited?at=<tenant id>&token=<token>
```

The person opens it at the account app, is signed in, and connects an account
or sets a password of their own there. It is held as every way into an account
is: the app's holder holds `HolderService/Invite` across the tenant, and
invites nobody who holds more than it does -- so a colleague given a role the
app does not hold is invited by an administrator, or given the role once they
have arrived ([usage/ways-in.md](usage/ways-in.md) § *An invitation*;
[usage/wide-grants.md](usage/wide-grants.md) § *`HolderService/Invite`*).

A portal that makes the tenant itself (`TenantService/Provision`) asks for
nothing more: where the owner it names has no account at the template's
providers, the answer carries their invitation as `@<alias>/admin` beside the
tenant, and the portal delivers that line the same way
([usage/customers.md](usage/customers.md) § *One made by a portal*).

## An app calling another app

Loft calling levyan about acme has to show levyan it is `@acme/loft`, and its
own credential cannot: an `rk_` does not introspect on the data plane, and
`roster-at` is a header only roster reads. So it exchanges one (#74):

```
loft   ─ rk_ + roster-at: @acme ─▶ DelegationService/Exchange{app: @acme/levyan, methods}
       ◀─ rd_…   (about @acme/loft, issued to @acme/levyan, fifteen minutes)
loft   ─ Bearer rd_… ─▶ levyan
levyan ─ rk_ + roster-at: @acme ─▶ TokenService/Introspect(rd_…)
       ◀─ @acme/loft, acme, the methods
levyan ─ HolderService/Reaches(@acme/loft) → covers → serves it, or not
```

- **It is a delegation turned round.** An ordinary one is about somebody else and
  issued to the caller; this is about the caller and issued to the app it names.
  Only that app is told who it names -- the sender, and every other caller, get the
  `NotFound` a string that was never a token gets.
- **Checked by roster.** It is opaque and the receiver asks, because roster
  issues nothing a third party verifies on its own (`CLAUDE.md`, *the other
  rule*).
- **One tenant.** The app is the caller's own tenant's holder; the receiver
  introspects narrowed to that tenant too, which is how the issuer binding
  matches.
- **`methods` are the receiver's.** What the token is for at levyan --
  `/levyan.InvoiceService/Get` -- which roster neither knows nor checks. levyan
  narrows by them as it would by a key's, and still decides with `Reaches`.
- **What each side's role needs.** The sender `/roster.DelegationService/Exchange`;
  the receiver `/payday.TokenService/Introspect`. Both go in the `--allow` an app is
  installed with.

### As a person

Acting **as a person** at another app -- Loft calling levyan on erin's behalf
-- is not the exchange above with a person put into it (#83). Loft signs
people in through the issuer, so what it holds of erin is the issuer's tokens
and no `rd_`: a delegation is what a login app holds, and a product never does
([relying-party.md](relying-party.md)). The proof of the person is the one the
issuer already makes for this -- an access token for the API it is spent at,
*People's tokens* above -- and the exchange goes beside it as the proof of the
app:

```
loft   ─ authorize, audience=urn:example:api:levyan ─▶ issuer      (erin's browser, signed in)
       ◀─ JWT {sub: erin, aud: levyan, client_id: loft}
loft   ─ rk_ + roster-at: @acme ─▶ DelegationService/Exchange{app: @acme/levyan, methods}
       ◀─ rd_…   (about @acme/loft, issued to @acme/levyan)
loft   ─ the JWT and the rd_ ─▶ levyan, at a method meant for an app acting for somebody
levyan ─ the issuer's keys → aud, client_id;  Introspect(rd_) → @acme/loft
levyan ─ Reaches(erin), Reaches(@acme/loft) → both cover → serves it, or not
```

- **Two proofs, and the receiver binds them.** The token's `client_id` has to
  be the client of the app the `rd_` names, and erin has to be in that app's
  tenant. A product is one client in every tenant (#36), so the receiver maps
  a client to an app once, in its own configuration -- roster holds no OAuth
  clients. Either proof alone is nothing: a token that leaked, without the
  app's key; the app's key, without somebody who signed in.
- **The app's ceiling is its holder's bindings.** What Loft may do for people
  at levyan is a permission method levyan declares --
  `levyan.AdminService/ActForPeople`, say -- in a role of levyan's, which a
  tenant administrator who holds it at levyan binds to `@acme/loft`, and levyan
  reads with `Reaches` on that holder. What
  is served is what both cover: never wider than erin, never wider than the
  app, and never a claim in either token.
- **The token is erin's whole credential at that API** -- the one erin's own
  page would present. So the receiver takes one minted for another app's client
  only at the methods meant for it, or Loft holds everything erin may do at
  levyan.
- **Minutes, not an hour.** Hydra v26.2.0 makes an access token live an hour
  unless the client says otherwise, and a refresh token makes another without
  erin. The delegating client gets a short lifespan of its own
  (`authorization_code_grant_access_token_lifespan`) and no refresh token, or
  *erin is at Loft* means *erin was, today*.
- **What ends it.** `Reaches` is live, so a suspension or a removed binding
  stops the next call, within whatever the receiver caches. Signing out
  everywhere voids roster's credentials and, through the Login App, the
  issuer's session and every client's grant -- and not a JWT already issued,
  which verifies until it expires. A receiver that must stop sooner follows `SyncService/Watch` and
  refuses a token issued before `date_invalidated`, the way `login/sync.go`
  ends sessions -- `standing` is that follower as a package
  ([relying-app.md](relying-app.md)); one holding something that lasts -- a stream, a media session
  -- ends that there too. roster down is a refusal: the JWT verifies, and
  `Reaches` does not answer.
- **A page left open renews with the receiver's session, not a refresh
  token.** The two proofs start it, once. After that the receiver keeps a
  session of its own for *this app, acting for this person* -- bound to the
  tenant, the app's holder and the person, held by the app's server and never
  its browser, with an end that renewing does not move. Each renewal brings a
  fresh `rd_`, so an app whose nomination ended is refused at the next one,
  and asks `Reaches` about both again. Signing out everywhere changes neither
  answer, so the receiver follows `SyncService/Watch` from the start and ends
  the session there; the app ending its own session ends this one too. A
  refresh token instead would mint erin's whole credential at levyan, with
  nobody present, for as long as it lived.

**What it is not.** A delegation about erin, minted from Loft's own
(`roster-as`) and issued to levyan: that is the shape for a **login app**, which
does hold an `rd_`, and it is not built. `Exchange` refuses a caller acting
through a delegation, because a token minted from one outlives whatever revokes
the first; lifting that takes an expiry capped by the first, a revocation that
reaches both, and an actor `Introspect` can name -- which payday's response has
no field for. Nor a token roster signs with an `act` claim in it: roster issues
nothing a third party verifies on its own. Hydra v26.2.0 offers no token
exchange (`grant_types_supported`), and one that did would name the same
client the access token's `client_id` already does.

### Writing for its administrator, at roster

What Loft's page **writes at roster** because somebody pressed a button --
erin, Loft's administrator, putting fred into `loft-users` -- Loft writes **as
erin**, through a delegation she approved at roster, and not as itself. So it is
held to what erin holds there, as if she had made the call, and the trail names
her as who did it, Loft as the caller, and the delegation. What Loft does for itself -- its setup, the roles it ships, a key ended
from its page -- it still does as itself.

```
loft   ─ POST /device/begin {app: loft, delegate: true, allow: [/roster.GroupMembershipService/Add]} ─▶ account app
       ◀─ device_code, user_code, verification_uri          (Loft's page sends erin there)
erin   ─ signed in at the account app, types the code ─▶ "loft will act as you at roster", the methods
erin   ─ yes ─▶ account app ─ DelegationService/Issue{holder: erin, app: @acme/loft, methods}, as erin ─▶ roster
loft   ─ POST /device/poll {device_code} ─▶ account app
       ◀─ {token: rd_…}  (once; erin's, issued to @acme/loft, a day at most: `delegation.life`)
loft   ─ Bearer <Loft's own key> + roster-as: rd_… ─▶ GroupMembershipService/Add{loft-users, fred}
       ◀─ answered as erin, held to what erin holds for Loft
trail  ─ actor erin, caller @acme/loft, presence roster-as:<the delegation>
```

- **One approval, for as long as it lives.** Loft keeps the token on its server,
  never in the browser, beside erin's session at Loft, and asks again when it
  runs out. Loft ends it with the token (`DelegationService/Revoke`, the
  app's); erin ends it from her own list (`DelegationService/Erase`, which
  `self-service` names); signing out everywhere, a suspension and an erasure
  end it at the next call.
- **It adds nothing.** It names roster's methods, each one erin may call at all;
  what is served is what she may do, never wider than her and never Loft's
  own reach.
- **Only Loft can spend it**: beside Loft's own key. Another app presenting it,
  or the token alone, is refused, and `Introspect` answers it to Loft alone.
- **The switch is `account.terminal`**, which opens a terminal's sign-in and
  this; anybody may begin one, and nothing is minted without erin's yes
  ([usage/ways-in.md](usage/ways-in.md) § *For an app* and § *One somebody hands
  an app*).

## One client for all three

An app's business logic wants to say *as this tenant, call roster*. Which
credential and which header that takes is the shape's, and is decided from the
key and from roster rather than from configuration: the key's prefix says how
to authenticate, roster says which tenants. `tenancy` is that layer, a package
an app imports:

```go
conn, err := tenancy.Dial("roster.example.com:443", tenancy.Dialing{})
t, err := tenancy.New(tenancy.Config{Conn: conn, Key: key})

served, err := t.Serves(ctx)           // the tenants this instance serves, by alias
ctx, err = t.Roster(ctx, tenant)       // calls answered as the app's holder there
accounts, err := standing.New(standing.Config{Conn: conn, As: t.As(tenant)})
```

It is given a connection and one key -- or `Keys`, a tenant's alias to its own
`rt_`, for several tenants each with a key of its own -- and asks roster nothing
until it is asked. **The prefix says the shape**, and what it asks roster in
each:

- **An `rk_`** with no `Tenant` is A: the tenants are the key's own
  nominations. `NominationService/List`, asked as the bare key, answers its own
  nominations and nobody else's -- roster holds a key to its own `borrower_id`
  (`server/core/nomination.go`) -- every page of them; then each one's alias by
  `TenantService/Get`, asked as the app there (`roster-at: @<tenant>`, which
  names it with no `Host` to look up). A tenant whose read fails -- the holder
  it nominated suspended, or its role narrowed, which are the tenant's own to
  do -- is said once at `WARN` and left out, rather than failing the app for
  every other tenant.
- **An `rk_`** with a `Tenant` is B: one tenant, by alias or identifier, read
  once by `TenantService/Get` at `roster-at` naming it. Nothing is listed. The
  same binary as A, a different configuration.
- **An `rt_`** is C: the tenant's own key, whose tenant is the key's, by
  `MeService/Get`, and its alias by `TenantService/Get`, once.
- **`Keys`** is each tenant read by `TenantService/Get` by its alias, as its
  key; one whose read fails is left out, as in A.

`Roster` answers a context whose calls are answered as the app's holder in that
tenant: the bearer, and for an `rk_` `roster-at` naming the tenant by
identifier, written into the outgoing metadata, so it needs no interceptor and
works on any connection. A tenant this instance does not serve is
`ErrNotServed`. `As` is the same in the shape `standing`, `reach`, `person` and
`relay` take.

**An app whose accounts are in one tenant asks for that tenant**, not for a
list of one. `One` is what `Serves` answers where that is exactly one -- read
with the same ages, so in A an instance a second tenant comes to nominate stops
being answered one after a minute -- and where it is none or several it is
`ErrNotServed` saying how many, and where the last reading left some out, how
many of those too, `LeftOut` saying why: an instance whose one tenant could not
be read as the app is told apart from one given none. A tenant left out is not
counted, so one served and one left out is the one served. A reading that
failed is that failure, not `ErrNotServed`. `AsOne` is `As` for it, asking
`One` and then `Roster` at each call rather than once, so an app hands it to
its clients before roster has been reached:

```go
tenant, err := t.One(ctx)              // the one tenant, or ErrNotServed and how many
accounts, err := standing.New(standing.Config{Conn: conn, As: t.AsOne()})
```

**It takes no name and compares none.** An app whose configuration names its
tenant compares that name with `Tenant.Alias` itself, in a line of its own;
`New` refuses `Tenant` beside an `rt_` already, and a second name held here
would be a rule for one caller.

**What is known is kept, and asked again by need.** A key cannot **watch** its
nominations (a watch names rows by reference), so it lists them again: `Serves`
answers what was read within the last minute (`ServedTtl`), and `Roster` for a
tenant not among those known reads them again, no more often than every five
seconds (`UnknownRetry`) -- so a tenant that installs the app is found when one
of its people arrives. Listed again, a tenant already known keeps what was read
of it, and only a tenant newly nominated is read: a tenant's alias is as of when
it was first read, since the layer is how the app calls roster as itself in a
tenant and not where it reads a tenant's name. A read that failed keeps nothing
of what is served, and its error is the answer for five seconds before roster
is asked again, unless it ended because its caller's context did; each call the layer makes has five seconds to be answered
(`CallWait`), sooner where the caller's context ends first. B and C are read
once.

**A refusal says what to allow.** Where roster refuses the listing or a read,
the error names the method the key or the app's role lacks, and
`tenancy.MethodsOf(config)` is the methods the layer calls in that shape, from
which an install's `--allow` is built beside `standing.Methods`,
`reach.Methods` and `person.Methods`.

**`Dial`** is the connection an app would otherwise assemble: TLS 1.2 at least
against the system's roots or a `Ca` of its own, or `Insecure`; and the
keepalive a follower of the stream is told to use ([operating.md](operating.md)
§ *A stream held open*), a ping every thirty seconds and ten seconds' wait, with
no ping while no stream is open. It injects no credential.

roster's own four consumers dial roster with `Dial` -- the account app,
`ldap serve`, `login` and `scim` -- and a test fails where one of the four
dials it itself (`TestRostersFourConsumersDialRosterOnlyWithTenancyDial`).
**Both front doors ask `tenancy` which tenants they front now, and each still
writes the key onto each call itself.**

**`ldap serve` asks which tenants, and as whom**, once at start: `Serves`;
`LeftOut`, the tenants that reading left out and why, on which it refuses to
start where it was given a tenant key that cannot read its tenant;
`Tenant.Holder`, the holder a nomination names, which it leaves out of a
tenant's people; and `Bearer`, the key and the `roster-at` a call about a
tenant carries. It writes the key by an injecting provider of its own rather
than by `Roster`: a bind by app password is `MeService/Get` bearing the
password the client presented, and that credential travels the same road the
directory's key does, so one road carries both.

**The account app asks at start**, `Serves`, `LeftOut` and `Bearer` as
`ldap serve` does, refusing to start on the same tenant key; **and again when a
name arrives for a tenant it does not front**, by `Bearer`, which reads the
nominations again no sooner than five seconds after its last reading. What it
fronts only ever gains a tenant, until it starts again, as it always did: one
that withdrew its nomination stays, and roster refuses the calls made about
it. It writes the key by a provider of its own as well, from the tenant a
request resolved to, which is also what the browser's calls are handed on to
roster with.

**No token for another app.** This section drew a `Token` beside `Roster`, over
`DelegationService/Exchange`, naming the app's holder in a tenant for calling
another app. Nothing in this repository but a test calls `Exchange`, and none
of the apps built on roster does, so it is left out until something calls it.

What this layer **cannot** hide, and should not try to:

- **Whether another tenant can be reached at all.** A can, B and C cannot, and
  that is a fact about the product, not a detail of authentication. The layer
  answers `ErrNotServed`; the business logic decides what a feature that crosses
  tenants does in a shape that has none.
- **Setting a tenant up.** A needs `roster app install` per tenant; C needs a
  key the tenant mints. That is operations, written down beside the shape, not
  code.
- **The database.** B on a shared database is confined in roster and nowhere
  else unless the app's database login is.

## What an app keeps here

An app asks roster who somebody is, and it may also keep one thing of its own
here: **what they agreed to** of its documents -- its terms of use, its privacy
policy, a newsletter somebody may decline. `ConsentService` is a ledger of it,
for every app that asks (`proto/app/consent.proto`).

Which documents are in force, at which version, and which may be declined stays
the app's configuration; roster stores what each account did about them. An
app records with `Agree` -- every document it asks for at once, each at the
version that was read, which writes nothing for one already agreed to -- and
`Withdraw` for an optional one, and before it serves somebody it asks `Settled`
which of its documents they owe. Each act is a row and none is changed, so the
agreement, its withdrawal and an agreement again are three rows, and the one in
force is the latest.

**An app's consents are its own.** The app is the holder the call is made as --
its key's, or the one a deployment key is answered as in the tenant -- written
onto every act and compared on every read: `List` and `Get` answer nothing of
another app's, and `Settled` counts nothing of theirs. A **scope** is the app's
word for where a consent holds, empty for the whole deployment: an app keeps its
deployment's terms at the empty scope, and a workspace's own policy later is the
same rows with the workspace as their scope.

The role an app is installed with names the methods it uses. One that records,
asks and lists names three; one that lets somebody decline an optional document
adds `Withdraw`, and one that reads a single act adds `Get`:

```sh
roster --as admin app install --tenant acme \
  --allow '/roster.ConsentService/Agree,/roster.ConsentService/Settled,/roster.ConsentService/List' \
  loft
```

Nothing writes a consent as a row: the generated writes are closed on the wire,
and the app, the act and its place in the ledger are stamped. Once the account
is erased its consents stay as proof, and the deployment destroys them
`consent.keep` later ([operating.md](operating.md) § *Destroying somebody*) --
no app sweeps a ledger it shares.

## Where each fact is

| | |
| --- | --- |
| `proto/app/nomination.proto` | the nomination, and why it left `Host` |
| `server/keys/at.go` | narrowing a deployment key, and what it does not narrow |
| `server/core/nomination.go` | the two questions a nomination is asked |
| `cli/control.go`, `narrowedFlag` | a deployment key with nothing on it |
| `cli/login.go`, `nominate` | the Login App setting itself up in every tenant |
| `cli/app.go`, `internal/provision/app.go` | `roster app install` / `uninstall` covers every row it writes, and what it refuses first |
| `internal/provision/appdocument.go`, `internal/provision/appreleases.go` | an app's document, how it is read, and what `roster app install --file` does with a tenant by the release it records |
| `server/core/forapp.go` | `app-administrator` and `ForAnApp`: roster's verbs held for one app |
| `server/core/holder.go`, `reachedAt` | which app a `Reaches` is answered at, and to whom |
| `cmd/policy.go`, `HeldAt` | what is read to answer it: the bindings of the app's roles that reach somebody |
| `reach/reach.go`, `reach/follow.go` | what somebody may call, asked, kept and dropped: `Holders.May` |
| `person/person.go` | who somebody is, for a screen: `People.Of`, kept ten minutes, and the third thing an app keeps asking ([relying-app.md](relying-app.md)) |
| `relay/relay.go`, `relay/apikey.go` | the keys somebody has for the app, answered at the app to the person its session names |
| `relay/minting.go`, `relay/pending.go` | a key made from the app's page: the two requests, and where a code waits between them |
| `relay/holder.go`, `relay/email.go` | who that person is, answered the same way: their row, their picture, their addresses ([relying-app.md](relying-app.md)) |
| `server/sync/reach.go` | who a write to a role, a binding or a membership reaches, for the stream |
| `proto/ext/app/role_svc.ext.proto`, `server/core/widen.go` | `Role.Widen`: what an app adds to the roles it ships, and the rule it is held to |
| `server/core/narrow.go` | `Role.Narrow`: what a tenant takes out of a role, what it may take, and the administrator it may not |
| `server/core/handsover.go` | `Role.HandsOver`: which of a list of methods hand over more than they read as, for an app's own page that binds a role |
| `server/core/apikey.go`, `server/keys/service.go` | a key for an app: minted as the person, listed and ended by the app, answered to it alone by `Introspect` |
| `proto/app/consent.proto`, `server/core/consent.go` | an app's ledger of consent, and why every act is a row |
| `tenancy/tenancy.go`, `tenancy/dial.go` | the layer an app calls roster through: the shape by the key's prefix, the tenants it serves, and the dial |
| `account/account.go`, `ldap/ldap.go` | two consumers in the A shape, each a caller of it that writes its key itself |
| `ts/lib/tenant/apps.tsx` | the *apps* tab, in both consoles |
| `docker/flow.sh` | an access token for one API, naming the client that asked for it |
| [login.md](login.md) § *What a front door needs* | the same arrangement from the Login App's side |
| [operating.md](operating.md) | `roster login provision`, and when a tenant's first name is nominated in |
