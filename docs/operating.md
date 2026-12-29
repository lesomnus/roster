# Running roster

The deployment's page: which database, what opens a port, how many processes,
what grows and what deletes it. What to **type** to manage customers, ways in and
permissions is [usage/](usage/); the fastest way to see it all working is the
quick start in [../README.md](../README.md#quick-start).

Every setting is a key of the configuration file and a variable beside it, and
this page names the ones a decision hangs on, not all of them:
`roster config env` lists every variable, each the key it is in capitals
(`audit.checkpoints.key` is `ROSTER_AUDIT_CHECKPOINTS_KEY`), and a key the file
names that nothing reads is refused at start, by name.

A duration or a count less than none is refused at start too, by its key: each
would be read as if it were not written. Nought is what each key's own
description says it is. The one left is `server.timeout` (and `control.timeout`,
`admin.timeout`), how long a call that came with no deadline of its own is
given: thirty seconds unsaid, and less than none is **no deadline at all**.

**The environment beside the file.** A variable beats the file, and one set
empty clears what the file says (`ROSTER_SERVER_HTTP_ADDR=` opens no `http`
listener whatever the file names). A key the file names that nothing reads is
refused, but a `ROSTER_` variable that names no key is said on standard error --
*… is set and nothing reads it*, a misspelt one among them -- and the process goes on, so read
that line where a setting seems not to take. The file may also name a variable
itself, `${env:NAME}`, in any key. `server.addr` unsaid is `:50051`, on every
interface; the other listeners open nowhere unless named.

**A value kept somewhere else** -- an app's keys and seals, the front door's
mail credentials, a client's credential, a certificate -- is written where it
is kept: `${file:/run/secrets/x}` or `${env:NAME}`, as the whole value, or the
value itself, which a file is no place for where it is a key. `roster config`
prints a reference as it is written and a key written as itself as
`<redacted>`. A variable or a flag takes the value itself, or one reference as
the whole of it: a shell is handed one in single quotes,
`--deployment-key '${file:/run/key}'`. The words written without `${}`,
`file:/path` and `env:NAME`, are refused at start, saying how to write one. In
a file Docker Compose reads, `${` is Compose's own, and a reference for roster
is written `$${env:NAME}`; a Kubernetes manifest hands `${…}` on as it is
written. A value is read where the process starts or the app is built, and one
that is replaced takes a restart.

**A list or a map in a variable** is written in YAML's flow form, as the file
would write it on one line: `ROSTER_VOUCH_KEYS='["one:…", "two:…"]'`,
`ROSTER_LDAP_BASES='{acme: "dc=acme,dc=example"}'`. A map may also be written as
pairs parted by commas, `acme=o=acme,newco=o=newco`, which cuts a value that holds
commas of its own: an LDAP suffix of more than one part is written in the flow
form, and a value that is no suffix -- what the pairs would make of one -- is
refused at start.

## What grows, and what makes it shrink

Every write is a row, and most rows stay. What makes a table shrink is one of
three things: a window the deployment names, a sweep on a clock of roster's own,
or a command somebody types. Each is said where it is configured; this is all of
them in one place.

| table | what makes it shrink |
| --- | --- |
| `audit`, the data plane's trail | a window: `audit.retain` and the blocks under `audit.by` ([The audit trail](#the-audit-trail)), and nothing else. Every row a sweep, a forget or a tenant destroyed removes **adds** a line to it, saying the row went |
| `audit` and `access`, the control plane's | nothing: neither is swept |
| `access`, the data plane's record of who read whose data | a window of its own, `audit.by.access`, and nothing else; `serve` says at start while none is named ([Who read whose data](#who-read-whose-data)) |
| `session`, and `delegation` | a sweep every hour, of those past their expiry |
| `continuation` and `link`, sign-in attempts and the links mailed | a sweep every ten minutes, of those past their expiry |
| `hostproof`, claims of a hostname | a sweep every day, of those past their expiry |
| `outbox` | the drain, which runs in a `serve` that holds a broker. A command at the box writes here wherever there is a broker, so a deployment that names one and runs no `serve` grows it |
| a person's rows -- their addresses, numbers, accounts at a provider, secrets, badges, keys, sessions, memberships and bindings | `holder.forget_after` after they are erased, or `roster forget`. Their own row stays, blank ([Destroying somebody](#destroying-somebody-which-an-erase-does-not)) |
| a closed tenant's rows | `tenant.restore_within` after the close, or by hand. The tenant's own row stays, blank ([A tenant leaving](#a-tenant-leaving)) |
| `consent` | `consent.keep` after the person's erase |
| a plane's files (`flob_*`, or `assets.dir`), a person's picture | the write that replaces a picture or takes it away, once it is done; a person forgotten, or a tenant destroyed, takes theirs at once. Nothing else: `serve` runs no loop over the files, and a file one of those left -- an erase that failed, said at ERROR with the tenant and the digests -- stays until somebody erases it ([Pictures](#pictures)) |

**What is erased over the wire is kept as a row for good**, but for what those
destroy: a binding, a membership, a role, a group, a team, a site, an identity,
an address, a key revoked or run out. An erase stamps the row and leaves it, so
that the trail's lines about it name something. The only deletes in roster's own
code are in `server/forget` -- `roster forget` and the windows above that run it --
and in the four sweeps.

## Which database

Either, and the trade is size rather than capability. Everything roster generates
is SQL, and both are exercised by the suite.

| | |
| --- | --- |
| **SQLite on a volume** | one machine, one process, nothing else to run. What `deploy/` ships with, and enough for a deployment whose whole population is one company's people |
| **Postgres** | more than one replica, or a backup story somebody else already owns. Required for `watch.broker: postgres`, which is what a second replica needs |

```yaml
db:
  driver: sqlite3
  dsn: "file:roster.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
```

Four things in that DSN. `foreign_keys` is what the schema relies on: a row is
not written naming one that is not there, and none is deleted from under the
rows that name it. The SQLite roster is built with has it on whether a DSN asks
or not -- SQLite as it is distributed leaves it off unless asked, and this
build's default is the other way -- so it is written out to be read rather than
to switch anything. The spelling that does switch something is
`foreign_keys(0)`, which turns it off, and nothing else in roster refuses what
that lets through. The other three are there because leaving them out fails
quietly.
`busy_timeout` is how long a connection waits for a lock before failing the
statement -- the driver's own default is a **minute**, so a lock held by a shell
command reads as a request that hangs rather than an error naming the statement.
`journal_mode(WAL)` lets readers and writers proceed together; under the default
rollback journal a long read blocks every write, and it is a property of the file,
set once and kept.

And `_txlock=immediate`, which is not a pragma at all -- it is how Go begins a
transaction, and the one of the four an operator has no way to reason about from
the database's own documentation. Two overlapping write RPCs, each reading the row
it is about before changing it, are the one case SQLite refuses to *wait* for, so
the second is refused at once and `busy_timeout` is never consulted. payday adds
it to a SQLite DSN written as a `file:` name that does not say it
(`config.DbConfig.Open`, which carries the measurements); a bare path is a
filename to SQLite and is left as it is, so it goes without. It is written out
here because a DSN is the one place an operator can see what their database was
asked for.

The driver is named by whatever registers it, so Postgres is `pgx` and not
`postgres`, and a name nothing registered is refused at startup rather than
falling back.

**`db.migrate` is off by default**, and `serve` then looks at the database before
it answers anything and refuses one that is not the shape `internal/ent`
describes, printing the SQL that is missing -- before that, one that does not
say this build's payday migrated it (`storemark`), which a database an earlier
build made says once it has been migrated -- and, after it, one whose file
store's tables (`flob_*`, [Pictures](#pictures)) are not there or not this
build's, naming the plane and the tables; with `assets.dir` the data plane's
are not asked after, and the control plane's always are. That is what you want
N replicas of; run the migration as its own step. `control.db.migrate` is the
same switch for the other plane, and both are read. `roster init` is that step for a new deployment:
it makes both planes' tables whatever the switches say, since no other command
is. The others that make tables ask them first -- `serve`, `login provision`,
`resources apply` and `control key add` make a plane's only where its switch
is on, and otherwise refuse a database without them -- and every other command
alters none. The two that open both planes, `resources apply` and `control key
add`, ask both before they read anything, the operator `--as` names among it:
the data plane's, then the control plane's, as a start asks them, refused in a
start's words naming the plane. `resources apply` makes no plane's first tables, whatever the
switch: on a deployment neither `init` nor `serve` has made, it says so and
writes nothing.

**An upgrade with the switch off** has no command of its own. Its migration is
one start, or one `roster init`, of the new build with `ROSTER_DB_MIGRATE=true`
and `ROSTER_CONTROL_DB_MIGRATE=true` set for that process alone; the replicas
then start with the switch as the file has it. `init` on a deployment that has
an operator makes the tables, and then answers `this deployment has an operator
already` and exits 1.

**On PostgreSQL, two processes that migrate one database take turns.** The second
logs `valid: another process is migrating this database; waiting for it` and
goes on when the first is done, so a probe has to give a start as long as a
migration takes. The turn is a session's lock: migrate through an address that
reaches the database directly, and not through a pooler in transaction mode.
**On SQLite nothing takes a turn, and on neither is there one around what
`resources` declares**: of two processes started together, one may exit -- in the
database's words, or with a refusal about a row that is as the file declares --
and starts clean when it is started again, since each plane's migration is whole
or not at all and nothing was made twice.

**A migration is derived at each start, from the schema.** There is no file of
migrations: the database is compared with the tables this build declares
(`internal/ent/migrate`), and what differs is applied, whole or not at all, for
each plane -- the data plane's, then the control plane's. On PostgreSQL it drops
nothing. **On SQLite a change to a column makes the table again from the
schema's columns**, and a column the schema does not declare goes, with what it
held; a column of an earlier build kept on SQLite is kept only while nothing
else of its table changes.

**In `deploy/` the migration is the init container's.** `roster login provision`
runs in the pod before `serve` and brings both planes to this build's shape
first -- the data plane, then the control plane, each a migration of its own --
and the Deployment is `Recreate`, since a SQLite file is one process's: the pod
before is gone when the new one's init container starts. So a build that cannot
migrate is a pod at `Init:Error` with nothing serving behind it, and what it
refused is in that container's log and not in `roster`'s:

```sh
kubectl logs deploy/roster -c provision
```

**A migration refuses an index the schema declares that PostgreSQL left
invalid** (payday#176). A build `CONCURRENTLY` writes the index into the catalog
before it builds it, and one that does not finish -- a timeout, a cancel, a
deadlock -- leaves it there, kept up by every write and read by nothing; a
migration finds an index by its name, so it would take that one for made. It is
how a deployment that builds an index ahead of an upgrade, so that the table
takes writes meanwhile, ends up with one. The refusal names the plane, the index
and its table, and gives the statements that make it again: run each on its own
and outside a transaction, then migrate again. With `db.migrate` off, `serve`
logs one and starts, since an index that only costs time is not worth an outage
on the next restart; and an invalid index the schema does not declare -- your
own, or the `_ccnew` a `REINDEX CONCURRENTLY` left -- is only logged.

**It also refuses a column the schema does not declare that takes no row without
a value** (payday#228): NOT NULL, with no default and nothing that makes one.
Such a column is one an earlier build declared and this one does not -- a field
taken out of the schema, or out of an overlay. A migration on PostgreSQL drops
no column, and `serve`'s check asks only after what is missing, so the database
reads as this build's shape; but nothing this build writes gives the column a value, so every
row written to its table is refused from then on, in whichever handler writes
there first. The refusal names the plane, the table and the column, and gives
the statement that drops it -- and on PostgreSQL the one that gives it a default
instead, which keeps what it holds and lets a row be written without it. Drop it
if nothing reads it any more, or give it a default, then migrate again. With
`db.migrate` off, `serve` refuses it too and does not start: unlike an invalid
index, it is not a cost to every write but the end of every write to its table.
A column the schema does not declare that is nullable or has a default is left
alone on PostgreSQL, and on SQLite until a change to another column of its
table makes the table again without it; a table the schema does not declare is
left alone on both.

A build started on a database a **later** one migrated meets the same check from
the other side, and starts where what the later build added is a table, or a
column that takes a row without a value. Where it is refused, the statement it
prints drops what the later build wrote there. Going back is the copy taken
before the upgrade ([below](#backing-it-up)), and not that statement.

**Two builds serving one database at once**, as a rolling update has them for a
while, was not run. From the code, the older build writes its own columns by
name: it goes on writing where what the newer one added is a table, or a column
that is nullable or has a default, and its writes to a table fail where the
newer one added a NOT NULL column with no default, or a unique index. `deploy/`
is `Recreate`, so it does not have two.

**A column that comes to a table which already has rows** needs something for
the rows already there. A field with no default is a NOT NULL column with none,
and adding one to a table with rows is refused by SQLite and by Postgres alike:
that is a release that does not start. So a field added to an existing entity
says what the rows already there should hold -- `(orm.field).default`, which the
generator gives the column as well as the server, so every row already there
holds it rather than NULL -- or the migration fills it; an entity added is a
table of its own, and needs nothing. CI migrates empty databases and cannot see this, which is what
`scripts/upgrade.sh` is for: one build makes a deployment's databases, a row
goes into every table, and another starts on them twice. The `upgrade` job runs
it from two builds: the one a change comes after -- a pull request's base, or
what `main` was before a push -- and the oldest a deployment runs, OLDEST,
which `.github/workflows/ci.yml` names, with which deployment runs what, and
moves forward when the one on the oldest build moves: to the oldest any of them
then runs.

**An upgrade within the compatibility epoch is in place.** The new build is
started on the databases the old one made, and at start `serve` brings each
plane to its shape where `db.migrate` is on -- a table, a column or an index an
earlier build made under another name moved to this build's first, then an
index PostgreSQL left invalid and a column this build does not declare that
takes no row without a value refused, by name, with the statement to run, then
what the schema declares made -- and where it is off, refuses a database that
is not its shape, printing the SQL that is missing (above). A change to what
roster stores carries what is stored ([CLAUDE.md](../CLAUDE.md)): a rename goes
through payday's rename lists, so the rows move with the name; a required
column that comes to a table with rows has a default, or the migration fills
it; a value whose shape changes is mapped. A flag, a command or a key of the
file that goes is refused by name at start or at the command line, and the
release that took it out says it.

**Not from another compatibility epoch.** `.github/compat-epoch` is a number,
and it moves only where what an earlier build stored cannot be read by the
next one, on the owner's word. A build whose number is not the commit's is one
the commit keeps nothing of: the `upgrade` job does not build it, migrates
nothing it made, and says so, and the pull request that moves it names the
build a deployment with data migrates on first. A deployment of an earlier
epoch is made again, as a new instance, rather than upgraded in place.

What a migration here carries by itself is an addition: a table, a column that
is nullable or has a default, an index over rows that do not repeat, and a
table, column or index renamed through the rename lists. A change to the
schema that is anything else -- a column retyped or made NOT NULL over rows
that hold none, a unique index over rows that may repeat -- has no step of its
own to run in, between the old shape and the new one, and the database keeps
no record of which build's shape it holds: it is carried by a step written for
it beside the migration, or it is a change whose rows cannot be carried, and
then it is the epoch's, and the owner's to allow.

### Backing it up

Two databases, and a few things beside them that no row holds.

**A SQLite database being served is three files, and a copy of one of them is
not a backup.** The DSN above is `journal_mode(WAL)`: a write is in
`roster.db-wal` first and reaches `roster.db` when the log is folded in -- after
a thousand pages of it or so, and when the last connection closes. Copied beside
a running `serve`, `roster.db` alone is a file that opens, passes `PRAGMA
integrity_check`, and lacks whatever the log still held: every table, on a
deployment young enough. Either of two ways takes all of it:

- **Through SQLite, while it serves**: its online backup -- `.backup`, `VACUUM
  INTO`, or the same call from a driver -- which reads through the log and
  writes one whole file. The image has no shell and no `sqlite3`, so in a
  cluster that is a container of yours on the same claim: an ephemeral
  container beside `roster`, or a Job.
- **Stopped**: once nothing holds the file the log is folded in, and the one
  file is everything. `deploy/` is one replica, so that is an outage as long as
  the copy takes.

Both planes, as near one moment as can be: a key on the control plane names a
holder there, and a nomination on the data plane names it back.

**Postgres** is backed up as that Postgres already is; nothing of it is roster's
to say.

**And what a restore needs that is not in either:**

| | |
| --- | --- |
| `vouch.keys` | what every second factor's seed, every badge's PIN and every client secret a connection keeps is sealed under ([below](#passwords-and-what-closes-an-account)). Restored without the key a seed was sealed with, the people who enrolled have a factor nobody can check; without the key a connection's secret was sealed with, nobody signs in through it until the secret is sent again |
| `audit.checkpoints.key`, the archive and its witnesses | the trail's own account of itself ([The audit trail](#the-audit-trail)): kept apart from the database on purpose, so each is backed up as itself. A database restored behind its archive is accepted as a restore, and that section says how |

**A person's picture is in the database**, as two files the row refers to by
digest, unless `assets.dir` names a directory for the data plane's: then that
directory is a third thing to back up, from the same moment as the database. A
database restored without the files its rows refer to draws no picture for
those people, and says so at WARN, naming the person and the file, each time one
is asked for ([Pictures](#pictures)).

`login.seal` and the keys the consumers hold are not on the list: with another
seal people sign in again and lose nothing, and `roster login provision` mints a
key where there is none.

## The two planes

roster runs twice in one process, on two databases: the **data plane** holds
customers, their people and the apps acting in their tenants, and the **control
plane** holds who runs this deployment -- the roster operators, and one row per app
they run across tenants, owning that app's deployment key.
A key must not live in the tables it protects, which is why the second is a
database and not a reserved tenant. There is no query from one to the other.

```yaml
control:
  db:
    driver: sqlite3
    dsn: "file:roster-control.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate"
  # Where a shell reaches it, and empty is nowhere. Bind it somewhere only the
  # deployment's operators reach: what it answers is who runs this deployment
  # and the deployment keys of their apps.
  addr: "127.0.0.1:50052"
```

**Leave `control` out and the deployment believes its callers** -- `auth.Plain`,
which says so once in the log. That is right for a checkout and for the sandbox,
and is not something to serve anywhere else.

`roster init` refuses a configuration with no `control.db`, and the reason is what
happens to the deployments that add one later. `ApiKey.Issue` works perfectly
under `Plain`: a name is written, a row lands on the data plane, and nothing reads
it because `auth.Bearer` is not in the chain. An expiry is optional, so the row
stays. Name a control plane afterwards and every key minted while nobody was
checking becomes a working credential at once, issued by nobody. That is not a
migration.

Writing the block with no `db:` in it is refused by name for the same reason: what
decides whether the plane exists is `control.db.driver` and nothing else, so an
address alone built a server that read no key, honoured no delegation and opened
no port, while the only line in the log was the `Plain` warning.

**`control.db` is another database than `db`, and one named twice is refused.**
Who runs the deployment and who is a customer of it are told apart by which
database their row is in -- the sessions of each plane are a table of its own,
and so are the holders and what they are bound. In one database a customer's
administrator, signed in on the data plane, is an operator at `admin.addr` with
the cookie they were given. So a file that names the same database in both
blocks is refused when it is read, and one that names it by two spellings when
it is served: the tenant `roster init` wrote for whoever runs the deployment is
looked for on the data plane, and found there only if the two are one.

## The first operator

```sh
roster init
```

```
control plane
  holder admin is 019ff2...
  bound to role "everything" = /roster.*/* -- every RPC roster serves, now and after an upgrade
  password  on standard output, alone

sign in to the admin console as admin. that password is shown once and is not stored -- write it down now.

there are no customers yet, which is the right state to start in.
the admin console makes the first one -- a tenant, somebody in it, and the
role that lets them administer it. see docs/operating.md.
```

That is standard error. The password it made is the one line on standard
output, `kQ9x...`, so `roster init > password` keeps it and nothing else;
one given with `--password-stdin` is printed nowhere.

One person -- the operator who runs this deployment, in the control plane -- and
the role and binding that let them. Nothing in the data plane at all. `--operator`
names them something other than `admin`.

That row cannot arrive over the API: a tenant is not put up from inside one, so
the first row of a deployment has nowhere else to come from, and `init` writes it
through the server instance the process holds. The role and binding are not a
convenience either -- permissions are deny-by-default, and there is no way out of
that from the API, because writing the first role needs a binding only writing the
first role could give.

The role is `everything`, and what it holds is a **pattern**. A list written at
`init` is a snapshot: the next release adds an RPC the first operator cannot call
and cannot grant themselves either, since granting is refused for anything the
granter does not already hold. It is still an ordinary row -- unbind it and it is
gone.

Use **Operators** (`/operator`) in the admin console to manage the deployment's
holders, including accounts used only with API keys. Adding a holder creates
an account without credentials or grants. For a new console user, set a password
on their detail page, then open **Operator roles** (`/role`) and bind the holder
to a role with the required methods. **Operator trail** (`/trail`) shows the
control plane's audit records. These pages are available before selecting a
customer. Their RPCs use the operator session on `admin.http` under `/control/`.

The password is shown once and stored as an argon2id hash. There is no
`--password` flag on purpose -- an argument is in the shell history and the
process list, which is the same rule `roster key add` is on -- and
`--password-stdin` reads one from a pipe, which is what a container entrypoint
uses. One that was given is not printed back, since what a container prints is
its log; only one `init` made is shown. **Running `init` twice is an error** rather than a no-op: one that quietly
did nothing is one somebody runs against the wrong deployment and believes. What
makes a run the second is an operator -- somebody on the control plane who signs
in -- and the refusal names them.

**`init` may come after `serve`**, and on a deployment that declares
[resources](#declaring-the-rows-that-are-configuration) it does: `serve` applies them as a holder of the control
plane, `provisioner`, and writes the role it holds, so the control plane is not
empty when the operator's turn comes. That is not a second run. `init` binds the
operator to the role that is there (#268) -- on a cluster, once the pod is up:

```sh
kubectl exec -i deploy/roster -c roster -- roster --config /config/config.yaml init --password-stdin < password
```

`init` writes no customer. A tenant *is* a customer, and one written by a command
is a customer nobody asked for -- so the first act after `init` is the same act as
the hundredth: [usage/customers.md](usage/customers.md).

## Signing in on the data plane

```yaml
sign_in:
  enabled: true     # default false
```

Off, `AuthService` is not registered on the data plane at all and a caller gets
`Unimplemented` -- not a refusal, which would be a method somebody can count
answers from. On, a **roster user** signs in to roster itself, and the cookie
they get names a holder of that plane, so every read it makes is narrowed by the
wall to their own tenant.

A request that carries a key as well is answered as the key, and refused if the
key is wrong: a header is a caller saying who is asking, and a cookie is what a
browser sends whether or not anybody meant it.

**Which tenant is the name they arrived at.** A `Host` row says which tenant
answers at which name, and a name nothing claims is a refusal that says so. That
is the only place the answer could come from: this request has no tenant field,
and one would be a caller naming the tenant it would like its guesses checked
against.

Behind a terminator the public name is `X-Forwarded-Host` and `Host` is whatever
the internal Service is called, so roster reads the first and falls back to the
second. A deployment whose proxy does not set it will resolve to the internal
name, and no `Host` row will claim that -- which fails loudly rather than
signing somebody in to the wrong tenant.

**So the name is whatever the request says it is.** A caller that reaches the
listener with nothing in front sends `X-Forwarded-Host` itself, and is asking
at whichever tenant's name it wrote. That hands over nothing a tenant's own
name in DNS does not -- the same form, the same lockout -- unless the
deployment was counting on a name being reachable from only some networks. One
that is puts a proxy in front that sets the header rather than passing it on.

What it costs is what any public sign-in costs: whoever reaches the port may
guess passwords. The lockout in `vouch.lockout` is what makes that expensive,
and this being off by default is what keeps the surface off a port that is
reachable by design.

## Holder access periods

[Set either boundary or both](usage/ways-in.md#scheduling-holder-access).
The access period belongs to the account. Keep the clocks of the roster
servers, Login App and relying applications synchronized. Include the
operator's time zone offset on input. Store and compare instants in UTC.

| Where | When access stops |
| --- | --- |
| Roster | A request at or after the end fails even if no worker has run. Passwords, links, external identities, console sessions, API keys, nominations and delegations use the holder's current period. The account and its external links stay present, so automatic enrollment cannot create a replacement. |
| Streams | The credential and holder deadlines known when the stream opens both apply. Reconnect after an extension if the stream ends at the old deadline. The normal stream recheck interval applies to changes made while it is open. |
| Door and relying apps | Updated `standing`, `reach` and `bearer` callers compare known bounds to their clock on use. A shortened period can take up to the normal 30-second cache lifetime to reach them. A key refused before the start may likewise need up to 30 seconds for a cached refusal to clear. Door checks configured service grants afresh. |
| LDAP | A bind with a known end is checked again at the next search from that instant onward. A subsequent change can take up to the normal five-minute recheck interval. SCIM activation still represents the directory's suspension decision. |
| Hydra and independent apps | See [the issuer boundary](login.md#scheduled-expiry-and-refresh). Configure finite lifetimes and check account standing at the resource when an exact cutoff is required. |

Roster checks a credential's own end independently. Scheduling its owner
does not turn a key with no expiry into a time-limited key acceptable to
Door. Before reopening an expired period, roster invalidates previous
sign-ins and revokes existing keys in the same transaction. Grant
`/roster.HolderService/Schedule` only to administrators trusted to change
access. A tenant should retain an active administrator without an end
date, including when the others have overlapping temporary periods.
Retain the deployment operator's recovery access.

## The user console

```yaml
server:
  console:
    dir: /usr/share/roster/console     # empty serves no page
```

The page behind that door: a **roster user** signs in and sees their own tenant
-- their people, how those people arrive, the organisation, what each may do,
and the trail. `roster serve` serves the built page at `/` on `server.http` when
`dir` names it, and that listener is the whole of what the page calls.

**It is served where it signs in, and that is not a preference.** The session is
a `__Host-` cookie, host-only, so a page and every listener it calls have to be
one host -- and the name in the address bar is also what decides *which tenant*
the sign-in was about. So a tenant's people open the name their tenant claims,
and the page is for whoever claims it. There is nothing to configure and nowhere
to configure it.

**A tenant whose people arrive through a directory signs in through its front
door.** The page has no form for them and cannot run the round trip itself
([login.md](login.md) § *The user console, through the front door*). What it
can do is send them: the tenant writes the origin of its account app down as
`TenantConfig.front_door` -- in **Directory** under tenant settings --
and the sign-in page draws a button per `Connection` pointing there. The front
door signs them in as it always has and hands the browser back with a link
roster minted for this name, which the page spends for the same session a
password ends in. Nothing is configured on the deployment's side: the front door
is the tenant's to name, as its providers are.

**`server.console.dir` with `sign_in.enabled` off is refused**, rather than
serving a page whose form is answered `Unimplemented` by a method that is not on
the wire. That combination looks like a working deployment from the outside,
which is the only kind of mistake worth refusing at startup.

### One Console build for both listeners

Build `ts/dist/console` once and serve that directory on both listeners.
Set `server.console.dir` and `admin.console.dir` to the installed directory
on their respective deployments. The container image installs it at
`/usr/share/roster/console`. Update deployments that used the former
`/usr/share/roster/user` path when upgrading.

On startup the Console reads `GET /console-config.json` on the same origin.
The server sends `{"mode":"tenant"}` on `server.http` and
`{"mode":"operator"}` on `admin.http`. Forward this request to the serving
listener and preserve its `Cache-Control: no-store` header. The UI requires
this response before signing in. Deploy the updated server with the bundle.

A tenant member opens `/holder` on their own host. The page uses the tenant ID
from `Me.Get` and the server scopes requests to that tenant. An operator
chooses a tenant and opens `/tenant/@contoso/holder` on the admin host.
Only the admin listener serves operator management under `/control/`.
Each listener authenticates its own users and enforces its own permissions.

## A tenant registers its own hostname

```yaml
host:
  resolver: ""      # the system's; "1.1.1.1:53" for one of its own; "none" to
                    # not ask at all
```

A `Host` row turns the name a browser arrived at into a tenant, and `name` is
unique **across the deployment** -- so the first writer took a name and the
rightful owner was refused. The conclusion used to be a permission nothing could
enforce: *do not put `/roster.HostService/Add` on a role a tenant's own
administrators hold*. Every other row a tenant needs is theirs to write, and this
one was not.

It is theirs now, and what makes it safe is a proof. **Two roads to a row, and
`Host.date_proved` is which one it was:**

| who | how |
| --- | --- |
| a tenant's own administrator | claim the name, publish what roster asks for, take it |
| a roster operator | write the row. Whoever routed the name is writing it |

Neither is second class. A front door resolves a name whichever road wrote it
(`FrontService.WhoseHost`, `cmd.Hosted`, `keys.At`), because an unproved row was
written by somebody who was trusted to.

### The exchange, which is two calls and one DNS record

The tenant's road, from the user console or from a terminal with their own `rt_`
in `client.auth`:

```sh
roster host-proof add '{"tenant":{"alias":"contoso"},"name":"contoso.example.com"}'
# token   roster-verify=8f3a...

# at whatever holds contoso.example.com's DNS:
#   _roster-challenge.contoso.example.com.  IN  TXT  "roster-verify=8f3a..."

roster host add '{"tenant":{"alias":"contoso"},"name":"contoso.example.com"}'
```

The second call is where the lookup happens -- **there is no third verb**. A
tenant who has not published yet is refused, saying which record is missing and
what it should say, so pressing the button again is the whole of what a retry is.

A lookup that could not be made is refused apart from that, as `Unavailable`,
and in one sentence whatever failed. What the resolver said -- its address, the
server it was sent to, whether that server's name exists -- is in the log
instead, under `host: could not ask DNS whether a claim's record is there`:
which servers are asked is what the claimed name's zone lists, and a tenant
writes its own zone.

The operator's road is the same second call and nothing before it:

```sh
roster --as admin host add '{"tenant":{"alias":"contoso"},"name":"contoso.example.com"}'
```

Which is what the CLI run **locally** already is. A local command has no caller
to be -- it writes through the unwalled server, the way `init` and `key add` do
-- so the proof is not asked for and `date_proved` is left unset. That is the
same door every other rule in `server/core/escalate.go` waives itself at, and it
is a line of wiring rather than a permission: whoever holds the configuration
file the `db` block is in is already the deployment.

**Claiming holds nothing.** Two tenants may be claiming one name at once, each
with a value of its own, and whoever publishes theirs takes it. A claim is good
for a day (`prove.For`) and `prove.Sweep` collects the abandoned. One that has run
out is refused by `host add`, saying to make another, and `host-proof add` for the
same name does: it answers a new value to publish, and the old one proves nothing.
While a claim is still good a second `host-proof add` is refused as it was, since
its value is the one already published or about to be.

### A name can move, and the incumbent is not asked

Proving requires present control of DNS, and whoever has that has the name
whatever a row here says. So the latest proof wins: the incumbent's row is erased
and the new one written in one transaction. What that costs is worth knowing --
**their people stop being able to sign in at that name**, with no warning, and
where it is written down is their own trail: the row that held the name, as
`roster.host.release`, by whoever took it. A name a file declares
(`resources:`) is not taken this way: the file is where it is written from, and
a proof of it is refused until whoever runs the deployment takes it out.

### Why roster resolves DNS at all, having said it should not

`proto/app/host.proto` used to say roster is meant to run in an air gap, which is
the same reason the breached-password corpus is a file and a magic link is
delivered by somebody else. That answered the wrong question: an air-gapped
deployment has no tenant registering its own hostnames either. What it has is an
operator with a shell, which is the second road above, and `host.resolver: none`
is how it says so -- a claim is then refused naming the setting rather than timing
out on a resolver that is not there.

**The query goes to the servers that hold the zone, not to a cache**, which is
not fastidiousness. A recursive resolver caches *negative* answers and the
negative TTL comes from the zone's own SOA minimum -- five minutes to an hour --
so somebody who publishes a record and presses the button is otherwise refused by
an `NXDOMAIN` their resolver remembered thirty seconds ago, twice, and concludes
roster is broken. ACME does it the same way for the same reason.

**Finding** those servers is ordinary lookups -- which servers hold the zone,
and where each of them is -- so a deployment whose resolver answers for its
customers' domains out of an internal zone names one that does not: that is what
`host.resolver` is for, and it is the only thing it is for. Every one of those
lookups goes to it, so nothing about a zone is asked of the system's resolver
once another is named. A name that is an alias (`CNAME`) is not taken for a
zone, whatever name servers a resolver answers with for it: the record is
looked for in the zone the alias is written in.

## The listeners

Six of roster's own at most, and which open is what the configuration named.

| | who calls it | |
| --- | --- | --- |
| `server.addr` | product apps | gRPC, **walled** and gated. Keys, and -- only where `sign_in.enabled` -- the session a roster user signed in for: the sign-in is served here and on the listener below alike, since one is the other transcoded |
| `server.http.addr` | anything that cannot speak gRPC, and a roster user's browser | the same, transcoded (Connect, gRPC-Web) where `server.http.allow_web` says so. Serves the **user console** and the sign-in behind it; a console with no `allow_web` is refused at start |
| `control.addr` | the roster operators' shells, and their jobs | who runs this deployment and the deployment keys of the apps they run. Takes an `rk_`, asked what its **holder** is bound on the control plane, and an operator's session from the admin listener |
| `control.http.addr` | the same, over HTTP | the same RPCs, transcoded where `control.http.allow_web` says so. **No page**, and no sign-in: with neither `allow_web` nor `allow_pprof` it would answer nothing, and is refused at start |
| `admin.addr` / `.http.addr` | a roster operator's browser | **customers**: the data plane with no wall, behind an operator's session. Serves the **admin console** and the sign-in behind it, the second transcoded where `admin.http.allow_web` says so; a console with no `allow_web` is refused at start |

An `http` listener whose `addr` is empty is not opened, and its `allow_web`
and `origins` then say nothing and do nothing: one is switched off by its
address alone, `ROSTER_CONTROL_HTTP_ADDR=""` over the shipped `roster.yaml`
among them.

And one for each consumer `roster serve` is told to run beside them --
`account.addr`, `ldap.addr` (and `ldap.addr_tls`), `login.addr`, `scim.addr`,
`door.addr` -- which are those apps' and not roster's: [One process, or six](#one-process-or-six).

```yaml
admin:
  addr: "127.0.0.1:50053"
  http:
    addr: "127.0.0.1:8081"
    allow_web: true
    origins: ["http://localhost:5173"]
```

`admin` needs a control plane and is refused without one: the port takes a session
cookie and resolves it against *that* database's holders, so with no control plane
there is nobody to be.

Three ports rather than two because it can be nothing else. The product port is
walled and an operator has no tenant in that database, so it would show them
nothing; and the control port already registers `roster.HolderService` over its
own rows, so the customer-facing one cannot join it under the same name. The rule
that falls out is one sentence:

> **Who is calling** and **what they hold** are control plane questions. What they
> are operating on is the data plane.

A browser cannot speak gRPC, so a port with no `http` block is a port no page
can reach. `server.http` is the wrong one for the **admin** console: it fronts
the walled data plane, where an operator's session names nobody. It is the only
right one for the **user** console, for the same reason read the other way --
that is where a roster user's session names somebody.

### A stream held open

roster sends nothing on a sync stream nothing happens on, so a connection that
died without a word looks like a quiet tenant to whoever holds it. What tells
the two apart is gRPC's keepalive, a ping each side may send. Where
`server.keepalive` leaves a key unsaid, roster's own are:

| key | unsaid is | what it is |
| --- | --- | --- |
| `server.keepalive.time` | a minute | how long the server waits before asking an idle connection whether it is there |
| `server.keepalive.timeout` | twenty seconds | how long it waits for the answer before hanging up |
| `server.keepalive.min_time` | twenty seconds | how often a client may ask the same of the server |

A value the file says is kept as it says it. `control` and `admin` are left to
gRPC's, a ping after two hours and a client allowed one every five minutes.

**A follower dials with a ping every thirty seconds and ten seconds' wait**
(`keepalive.ClientParameters{Time: 30 * time.Second, Timeout: 10 * time.Second}`
in Go), and so learns of a connection that died within forty seconds. A client
that asks more often than `min_time` is hung up on, `ENHANCE_YOUR_CALM` and
`too_many_pings`: a deployment that raises `min_time` raises what its followers
dial with first.

**roster's own front doors dial with the same two numbers** (`tenancy.Dial`):
the account app, the directory, the Login App and the SCIM endpoint, as
processes of their own or as blocks of `serve`. None pings while nothing is
open on its connection, so the one that pings is the Login App's, which holds
`SyncService/Watch`: a path to roster gone dark under it is given up ten
seconds after a ping goes unanswered, where it waited on its caller. So a
deployment that raises `min_time` above thirty seconds has roster hang up on
its own Login App's stream, `too_many_pings`, as on any follower's.

**An age with no grace ends no stream.** `max_connection_age` asks a client to
move once its connection is that old, and gRPC then waits for every stream open
on it for as long as `max_connection_age_grace` says, which is for ever where
nothing does. A sync stream is open for as long as its follower holds it, so an
age alone moves no follower. `serve` says so as it starts, at `WARN`, where a
listener's file says the first and not the second; nothing is defaulted for the
grace.

### Stopping

Told to stop (`SIGTERM`, or Ctrl-C), a process gives **one grace of five
seconds, from the signal, to every listener it has**, whatever a deployment
opened: roster's own and the front doors `roster serve` runs beside them stop
together, and none begins after another has finished. A listener takes no new
connection and answers the calls it holds, **whether they came over gRPC or
through a page's HTTP listener**: the HTTP listeners stop first, and the gRPC
server behind them once they have, inside the same five seconds. What is still
open when they are up is cut, which is every stream, since a stream never ends
on its own. The directory's LDAP connections are closed at the signal. The
loops stop at the signal too and give the lease back, and once the listeners
have stopped the access record is written once more. `docker stop` waits ten
seconds before it kills, and Kubernetes thirty.

## The admin console

```yaml
admin:
  addr: "127.0.0.1:50053"
  http:
    addr: "127.0.0.1:8081"
    allow_web: true
  console:
    dir: /usr/share/roster/console    # empty serves no page
```

`roster serve` serves the built page at `/` on `admin.http` when `dir` names it,
and that listener is the whole of what the page calls: the sign-in, *who am I*,
and the customers.

**One host, and nothing to configure.** The session is carried in a `__Host-`
cookie -- host-only, no `Domain` -- so a page and every listener it calls have to
be the same host. The page used to be served by `control.http` and told to call
`admin.http` at an origin of its own, which a browser cannot do at all: the
cookie does not travel, every call arrives as nobody, and the screen is drawn
anyway.

Signing in is `AuthService.SignIn` on **this** listener, and the cookie travels
as `set-cookie` response metadata, which `web.Transcode` hands to the browser as
a header. It is opaque: 32 bytes from `crypto/rand` naming a row, `HttpOnly`,
`SameSite=Lax` and `__Host-` prefixed, so signing out is a delete that takes
effect at once.

**The control listener serves no page.** What it answers is what a shell asks
of the deployment's own rows -- `roster holder list` with `client.addr` naming
it, and an `rk_` rather than a cookie. (`roster control …` is the same rows read
at the box, from the database, and dials nothing:
[usage/cli.md](usage/cli.md).) Managing who runs the deployment is a
terminal's job; a browser's is customers.

**And a key is asked there what its holder holds.** The same services answer
on both planes, and a key's list says which methods and not which rows: a key
made for an app that suspends a customer's people would otherwise list the
operators here and suspend one. So at this listener a key calls what its list
names **and** its holder was bound on the control plane, which for an app's
holder is nothing. A shell's key hangs off an operator, or off a holder bound a
role for the job ([usage/ways-in.md](usage/ways-in.md#a-deployment-key--rk_)).
On `server.addr` nothing changed: there a deployment key's list is the whole of
what it may call.

**The sessions are in a table**, on the control plane, because an operator is a
holder of that plane. In memory they were right for one replica and *silently
wrong* for two -- a cookie minted on one is unknown to the other, intermittently,
per request, with nothing in any log saying why -- and lost on restart besides,
so a deploy signed everybody out. Two properties of the table are worth knowing:
the cookie value is not in it (what is stored is a digest, so a copy of the rows
is not a set of live cookies), and a session dies with the person, because the
holder is an edge. Expired rows are collected hourly by `session.Sweep`, which
nothing depends on for correctness -- `authsession` checks both clocks when it
reads one.

**And what is written of a session is on the trail**, of the plane it is a row
of: an operator's on the control plane's, and a roster user's
(`sign_in.enabled`) on the data plane's. The sign-in that made it is
`roster.session.mint`, the sign-out that ended it `roster.session.end`, and its
idle clock moving `roster.session.use` -- at most once in half an idle window,
for a session that is being used -- each by whoever the session is of and under
their tenant; the sweep's collection is `roster.session.expire`. A line says
which session and when, and nothing of the cookie or of what the row keeps of
it.

### `admin.addr` is root, and a role on it is not a fence

Standing here comes from the **port** rather than from a role, which is what
lets an air gap have a roster operator instead of a mail server. Say what that
means plainly: **this port is root.** It is the data plane with no wall, and the
rule in `server/core` about whose account a way in is written into -- *their
permissions are a subset of yours* -- reads bindings the caller has none of, so
on this port it refuses nothing. Every verb that writes a way into somebody's
account is answered here for any account of any tenant, an administrator's
included:

- a key or a delegation that acts as them (`ApiKey.Issue`, `Delegation.Issue`);
- a password, a second factor, and a lock cleared (`Credential.Issue`, `Enrol`,
  `Unlock`), and a badge and its lock (`Badge.Enrol`, `Unlock`);
- an account at a provider, or its subject moved (`Identity.Add`, `Resubject`),
  and an address or a number a link or a code goes to (`Email.Add`,
  `Phone.Add`).

That is the list `server/core/handsover.go` keeps, and
[wide-grants.md](usage/wide-grants.md) § *The same verbs at `admin.addr`* is its
page. And this is the silent one: those verbs carry the rule on the data plane,
and nothing about the call says which port it arrived at.

So a role granted on this port is narrower than it looks: the methods it names
are the ones a caller may reach, and the rule that would have narrowed *whose
rows* is not running. Granting any of the verbs above is granting the account.
`cmd/admin.go` is where that is written down beside the wiring.

**What makes that acceptable is that it is no longer the only door.** A tenant's
own administrator signs in on the data plane (`sign_in.enabled`) and works
through the **walled** plane, where both rules are in force and the wall narrows
every read to their tenant. So the deployment's root is for what only somebody
outside every tenant can do -- making and unmaking tenants, and the recovery a
tenant with one administrator has nobody inside it for -- and a tenant's own
work has a door of its own.

It stays root rather than being trimmed to that list. A root that can be
surprised by what it cannot do is worse than one that is documented, and the
answer to *should an operator be doing this?* is a question about the deployment
rather than a method table.

## One process, or six

`roster serve`, `roster account serve`, `roster ldap serve`, `roster login
serve`, `roster scim serve` and `roster door serve` are six commands of one
binary. A deployment that wants them all can be six containers, or one:

```yaml
account:
  addr: :8090
  base: https://account.contoso.example
  page: { dir: /usr/share/roster/account }
  terminal: true                          # `roster sign-in`, and an app asking to act for somebody; off unless said
  # private_hosts: [idp.corp.example]     # a provider off the internet, or in plain http; none unless named
  # deployment_key: left out -- one rk_ made at start, narrowed per request to
  # the holder each tenant nominated. A process of its own names it: ${file:…}
  # from `roster account provision`. (`tenant_keys:` is a tenant running its own copy.)
  # limit:                                # tries one address may make; nothing is counted unless said
  #   address: { from: CF-Connecting-IP, burst: 20, every: 3s }   # the header its proxy writes, or peer

ldap:
  addr: :389
  bind: key
  deployment_key: ${file:/run/roster/directory.key}  # `roster --as admin control key add --allow … directory`,
                                                     # and `roster app install … directory` per tenant
  # max_conns: 1024                       # connections held at once; 0 or left out is 1024, never no bound
  # max_conns_per_addr: 256               # of them from one address, an IPv6 one counted with its /64; 0 is 256

login:                                    # only with Hydra in front; see login.md
  addr: :8091
  hydra: { admin: http://hydra:4445 }      # an address and no credential; a proxy's goes in hydra.header,
                                          # whose values are never printed
  # deployment_key: left out -- one rk_ made at start, narrowed per request. A
  # process of its own names it: ${file:…} from `roster login provision`, or
  # the key itself in ROSTER_LOGIN_DEPLOYMENT_KEY
  # tenants: [guests]                     # serve these alone, asking about no other; every tenant that
                                          # nominated the key if left out (login.md, A door for some tenants only)
  # callbacks:                            # a tenant's new name, added to the callbacks of the client
  #   - client: loft                      # served at it; adds, never takes away, registers no client
  #     names: ["*.loft.example"]         # an exact name, or *. and one label; refused beside tenants
  #     redirects: ["https://{name}/auth/callback"]
  #     after_logout: ["https://{name}/"]

  consent: skip                           # ask draws a screen instead; a device's flow is always drawn one
  base: https://login.contoso.example     # the origin every connection's redirect is under
  enrol: invited                          # invited | expected | domains | enrolling; a tenant's config.enrol narrows it
  # private_hosts: [idp.corp.example]     # as account's: where a provider may be asked
  page: { dir: /usr/share/roster/login }
  remember: 1h                            # how long Hydra skips the form; 0 asks every time, and keeps no way a browser came in
  seal: ["${env:LOGIN_SEAL}"]
  # limit:                                # as account's (A front door on the internet, below)
  #   address: { from: CF-Connecting-IP, burst: 20, every: 3s }

scim:                                     # where a directory provisions people; see scim.md
  addr: :8092                             # a listener of its own, and /scim/v2 is all it serves
  # concurrency: 4                        # requests of one tenant's directory worked on at once; below nought is refused

door:                                     # what a reverse proxy's forward-auth asks, for an app with no sign-in of its own
  addr: :4181                             # for that proxy alone, never the internet; every path is the door
  key: ${file:/run/roster-door/door.key}  # the door's own: an rk_ with tenant, or a tenant's rt_ without
  tenant: acme
  app: door                               # its alias at roster, which a person's key is for
  # connect: http://roster:8080           # server.http with allow_web; this deployment's own if left out
  # account: https://account.example.com  # where a refusal sends for a key; account.base if left out
  # life: 2160h                           # how long the key it proposes lasts; ninety days if left out
  # headers: { X-Auth-Request-User: id, X-Auth-Request-Email: id }   # default mapping when the door builds the headers
  # browser:                              # leave out for keys only, or delegate browsers as below
  #   auth: http://oauth2-proxy:4180/oauth2/auth
  #   sign_in: https://auth.example.com/oauth2/start?rd={url}
```

**An address carries no credential.** `login.hydra.admin`, `login.base`,
`account.base`, and the door's `door.connect`, `door.account`,
`door.browser.auth` and `door.browser.sign_in` are printed by `roster config` as
the file writes them and logged where the app starts, so one written with
anything between `://` and `@` is refused at start, by its key and without the
address. A proxy in front of Hydra's admin API that wants a credential is given
it in `login.hydra.header`,
`Name: value`, whose values `roster config` never prints.

**A tenant's new name is a callback at the issuer** where `login.callbacks`
says which names a client is served at: the Login App adds the client's
callbacks at each such name to its registration, `PATCH /admin/clients/{id}`,
as a tenant is given one, and puts them back within ten seconds when a sync of
declared clients writes the document without them ([login.md](login.md),
§ *What changes when Hydra is in front*). Its key then holds `HostService/List`
as itself, which `roster login provision` and every start mint it with. An
entry with no client, no name or no redirect, a name of another shape, a URL
with no `{name}` in its host, with a fragment or that is no `https` URL (`http`
only at a loopback address), an `after_logout` at the scheme, host and port of
none of the entry's redirects, the same client twice, and `callbacks` beside `tenants` are
refused at start by their key. It takes nothing away: `roster login doctor`
says a callback at a name no tenant has, for a person to prune.

**A Login App of its own, outside, for some tenants only.** `roster login serve`
as a process of its own, with a Hydra of its own, on the internet for a tenant
of outsiders, is installed in that tenant as an app and not provisioned:
`roster --as admin app install --tenant guests --allow "$(roster login methods
--tenants | paste -sd, -)" outside`, `roster --as admin control key add
--narrowed outside` for its `login.deployment_key`, and `login.tenants:
[guests]`. Then which tenant a name is and whose sessions end are asked as its
nominee in `guests`, and nothing it calls names no tenant or another one. It
must not run `roster login provision`, which rotates the inside door's key away
and nominates it everywhere, nor be called `login`, whose role would be the
inside door's `login-app`. It is one replica or routed sticky, since a
provider's round trip is held in the process; it reaches roster's data plane
with no client certificate, so that port is opened to it by the network and to
nothing else outside; and relying parties of both issuers key a person by issuer
and subject together, with client identifiers that differ between the two
Hydras. [login.md](login.md), *A door for some tenants only*, is all of it, and
says what the account app would reach outside, where it has no such setting.

**How many connections the directory holds is the deployment's to say.**
`ldap.max_conns` is how many it holds at once, and `ldap.max_conns_per_addr`
how many of them one address has, an IPv6 address counted with the /64 it is
in. **0 or left out is the default**, 1024 and 256 -- never *no bound* -- and
`roster config` shows the default where the key is left out. One more
than either is closed with nothing said, and a line is logged once a minute
while that goes on. A deployment whose every host keeps a connection of its own
open, as SSSD does, has as many clients as it has hosts and raises the first;
one whose clients arrive through one proxy or one NAT has the second between
them and raises that. What the bound protects is the process's file
descriptors: each connection is one, and inside `roster serve` they are roster's
own, shared with the database and every port roster answers on, so a directory
allowed more than the process has to spare takes roster down with it rather than
itself. Each connection is also a goroutine and up to 64 KiB being read before a
bind, so 1024 strangers cost about a hundred megabytes at the most. Raise it
with the descriptor limit (`ulimit -n`, a container's `nofile`) raised beside
it, or run the directory as a process of its own. A number below nought is
refused at start, naming the key.

`account.terminal` is **off unless a deployment says so**, and it is the one
setting in that block that opens a door into an account: it lets a machine with no
browser ask for a key, and an app ask to act for somebody at roster (a delegation
issued to it, `delegate`), each approved by the person in a page they are already
signed in at ([usage/ways-in.md](usage/ways-in.md) § *A terminal, signed in from a
browser*). Off, those endpoints answer 501 to both and the page draws no form for
them. The second also needs the front door to know `delegation.life`, which
`roster serve` and `roster account serve` always hand it from the file, the
default a day; a front door handed none offers no delegation, `501` saying so,
and still signs a terminal in. A key a terminal asks for may say when it ends
(`date_expired`) and carry the app's scope, each shown to the person before
they say yes; nothing in this file bounds how long such a key lives, so one
asked for with no end never ends, as a key minted any other way. The blunt
control is a different thing and turns off more: take `ApiKeyService/Issue` out
of the tenant's `self-service` role and **no** self-service key can be minted,
the page's own app passwords included
([usage/permissions.md](usage/permissions.md) § *What somebody does to their
own account*).

**The account app says `https` of itself.** `account.base` is its origin where
it has one. A deployment that fronts several tenants' names has none to name,
and what the app then hands out -- a mailed link, the address a provider sends a
browser back to, where a terminal is told to go -- is the name the request
arrived at, under `https`: its cookies are `Secure`, so it works over nothing
else, and what a request says of its own scheme is the sender's to write. For
the same reason a sign-in begun at a tenant's console (`next`) goes back to an
`https` origin of that tenant's or is refused. A development rig that said its
cookies are not `Secure` (`--insecure-cookie`) is read as it says. Beside an
`https` base it is refused at start, naming both keys, for the account app and
the Login App alike: `deploy/config.yaml` turns the switch on beside an `http`
base, and an overlay that says its own base inherits it.

**What is in front of the account app passes three headers as the browser wrote
them.** `Host`, because which tenant a request is about is the name it arrived
at. And `Origin` and `Sec-Fetch-Site`, because whatever changes something there
-- a sign-in, a terminal approved, a link asked for -- is taken from the app's
own page and from no other origin: another site's form is refused, and so is a
form on another host of the same domain, which a cookie's `SameSite` does not
stop. A request that carries neither header is not a browser's and is let
through, since it has no cookie that came along by itself: that is a terminal
running `roster sign-in`. No page of the app is drawn inside another site's
(`frame-ancestors 'none'`).

**And so does what is in front of the Login App**, for the second reason: a
sign-in, the last hop, a consent answered, a sign-out confirmed and a device's
code typed are taken from its own page and from no other origin, and most of
them need no cookie, so nothing else stood in the way. What Hydra and a
provider send a browser there with are redirects, which only read and are not
asked where they are from. `Host` it reads for nothing about a tenant -- which
tenant a flow is about is Hydra's word -- but a browser that says no
`Sec-Fetch-Site`, which is one reaching it over plain http at a name that is not
`localhost`, is believed by its `Origin` against the `Host` the request arrived
with: a development rig behind something that rewrites `Host` answers that
browser 403.

### A front door on the internet

The account app and the Login App are what a deployment puts on the internet,
and this is together what such a deployment sets, and what each does and does
not stop.

**`limit.address`, under `account:` and `login:`, counts the tries of one
address**, and nothing is counted unless it is said:

```yaml
login:            # and account:
  limit:
    address:
      from: CF-Connecting-IP   # the header the deployment's proxy writes the client's address in; peer is the connection's own
      burst: 20                # how many tries one address may make at once
      every: 3s                # and how often one more is allowed after that
```

A try is a request by somebody not signed in at a secret, at a provider's round
trip or at having mail sent: the first form and its continuation, a provider's
round trip begun, and at the Login App a device's code typed, and at the account
app a recovery asked for, a mailed link spent (one that recovers an account,
and the second proof that recovery may ask; one that confirms an address or
deletes one) and a terminal's code asked for. One past
the allowance is answered `429` with `Retry-After` and a sentence, and nothing
else happens: roster is not asked, no secret is checked, nothing counts against
anybody's lockout, no round trip is begun and no mail is sent. A page and its
assets, what a provider sends a browser back with, a terminal's poll and
whatever a signed-in person does are not counted. An IPv4 address is one count
and an IPv6 address is counted with its /64; at most 65,536 addresses are
remembered, the one idle longest forgotten first, which costs it nothing but a
full allowance. All three keys are said or none is, and a header's name must be
one; otherwise the door does not start, naming the key.

**A page's server lists no directory.** A directory of the build with no
`index.html` in it (`/assets/`, `/assets`) is answered as a name that is no
file: `404` at the account page and the Login App's, the document at the two
consoles. Nothing says what is in it, or that it is there.

**`from` is the deployment's to say, because only it knows.** Behind an ingress
every request arrives from the ingress, so counting the connection's own address
(`peer`) is one allowance for everybody; `peer` is for a door nothing stands in
front of. A header named is the deployment saying **every request reaches the
door through a proxy that sets it**. Where that is not true -- the door's port
reachable some other way, or a proxy that passes on what the client sent --
whoever reaches it that way writes the header themselves, and either evades the
limit with a new address each time or spends somebody else's. The first address
is read where the header holds a list, and nothing else of it: there is no list
of trusted proxies and no walk of `X-Forwarded-For`. A request with no address
there is counted with every other such, so a proxy that stops writing the header
does not open the door, and that is logged once a minute while it goes on.

**`server.limit`** (`rate`, `burst`) is roster's own, off unless said, and
counts by tenant. A front door's calls are all of the tenant a request is about,
so it bounds what one tenant's door asks of roster and nothing about who is
asking it.

**`vouch.lockout`** counts on the account: ten wrong answers in a row close it
for fifteen minutes unless said ([below](#passwords-and-what-closes-an-account)).
What it stops is guessing at one account, ten tries a quarter of an hour. What it
does not stop is closing one: whoever can name an account closes it from
anywhere, as often as they like. With `limit.address` an address closes no more
accounts than its allowance reaches -- with the numbers above two at once, then
one every thirty seconds -- and twenty tries at one account close it once, by
the tenth, the ten after it answered as closed and counting nothing.

**Two replicas are two counts.** `limit.address` and `server.limit` are each
counted in the process that answers, so two replicas of a door are two
allowances for every address; the lockout is a row, and counts once. A Login App is one replica or routed sticky anyway, since a
provider's round trip is held in the process
([login.md](login.md), *A door for some tenants only*).

**The breached-password check is at setting a password, not at trying one.**
`vouch.breached` refuses a password from the corpus when it is set
(`Credential.Set`); a try at a password is checked against the account's own,
and the lockout and this limit are what bound how many.

### The front door's mail

The account app mails three links roster mints for it: one that **recovers** an
account (a password, shown once), one that **confirms** an address, and one that
**deletes** an account for somebody whose way in cannot say when it asked them
([usage/ways-in.md](usage/ways-in.md)). roster mints and sends nothing; the front
door delivers -- D19's line, held: the SMTP client is `package mail`, which only
the front door's process builds, from `account.mail`, in `roster account serve`
and in the account app `roster serve` runs alike.

```yaml
account:
  mail:
    addr: smtp.postmarkapp.com:587          # host:port; empty sends nothing
    username: ${env:SMTP_USER}              # or as itself: apikey
    password: ${env:SMTP_PASSWORD}          # or ${file:/run/secrets/smtp}; this file is no place for it
    from: "Contoso <no-reply@mail.contoso.example>"
    tls: starttls                           # starttls (default) | implicit (465) | none
    timeout: 30s                            # one message, dial to last answer
```

`username` is written as itself -- a provider's is often a fixed word like
`apikey` -- or as a reference, for a provider whose username is a credential
too (SES's is derived from an access key), and `roster config` prints it as it
is written. `password` is a secret: written where it is kept, since a file is
no place for one, and printed as `<redacted>` where it is written as itself.
`tls: starttls` refuses a server that
does not offer STARTTLS rather than speaking to it in the clear; `implicit` is TLS
from the first byte, which is port 465; `none` is the clear, and reaches only this
machine or a host named in `plaintext_hosts` -- a sink in development, never a
provider -- and never with a password. A port left out is 587, 465 or 25 by the
mode. Every one of those is checked when the process starts, not at the first
message somebody waits for.

**Left out, the door cannot send, which is how it shipped.** The three flows
answer 501, `/providers` says `recover: false` and `leaveLink: false`, and the
page says to ask whoever runs the tenant. Nothing else changes.

**What goes out** is plain text in the account app's language: what the link is
for, the link on a line of its own, and what to do with a message nobody asked
for -- the link is the one thing in it to follow. **Following it does nothing.**
Each of the three opens a page that says what the link does and asks, and the
page's answer is what spends it: a link is fetched by more than the person it
was sent to -- a mail client previewing it, a gateway following every link in a
message -- and a link that acted on the fetch would have replaced a password, or
proved an address, for them. A recovery link goes only where
it would work: to an address somebody proved, of somebody not suspended, in a
tenant that is open and offers passwords -- exactly what roster mints a working
link for, asked by the front door before it asks roster for one. The recovery
form answers the browser the same whether a message went or not, and a failure
to send is the log's, never the form's. At a tenant whose people have no
password, the form answers 403 instead, as `/providers` has already told the page
with `recover: false`: that is the tenant's configuration and says nothing about
anybody. The confirmation and deletion links are asked for by somebody signed
in, and a failure is said to them as *cannot send*.

**Somebody who holds a role of roster's is not given a password by mail.** A
front door writes no credential of somebody who holds more than its own role
does ([usage/rules.md](usage/rules.md)), and a mailbox is not to become an
administrator's password. Their link is mailed as anybody's is, so the form
still says nothing about who is here, and the page it opens answers `403`:
*A new password could not be given through this page*, nothing has changed and
the link is used up, and an administrator of their organisation gives them a
new one -- at the admin console, on their panel, or with `roster vouch reset`
([usage/ways-in.md](usage/ways-in.md) § *A password*) -- or the operator does.
The link is spent by then: roster cannot tell what a link is spent for before
it is.

The same page answers two faults of the deployment, since roster refuses all
three with one code and the page says nothing it could not say of each. The
account app's log says which, in roster's own sentence, on the line
`account: no password after redeem at <tenant>: …`:

- `holder: they hold <a method> and you do not, so you may not write their
  credential` is the rule above, and is meant: the person is given a password
  by an administrator.
- `this server cannot say what anybody holds, so it will not let you write
  their credential` is a roster wired without what the rule reads, which the
  shipped build is not.
- Anything else is the app's own key refused `CredentialService/Issue`: its
  role is not the one `roster account provision` writes, and is to be made
  again.

**A recovery followed ends the links before it.** Somebody who asked three
times has three links, and each works until one is followed: that one hands
over a password, a password issued signs them out everywhere, and a link roster
minted before that moment is no link -- the other two, and a deletion link
already out, are refused as an expired one is. So is every such link once the
person changes their password or signs out everywhere. A confirmation is not
ended, since it signs nobody in.

**What the log carries** is the address cut to its domain and the server's code:
never the link, its token, or a whole address. A server that refuses a recipient
says who, and that is cut out too.

**How much it sends is limited.** The recovery form is one anybody may fill in,
and unlimited it would be a stranger filling somebody's mailbox from your
address -- and your provider suspending the account for the complaints. So:

- **An address** is sent three of one kind -- recovery, confirmation, deletion --
  and then one every twenty minutes, counted for each person signed in who asks,
  and for the recovery form by the address alone. A link lasts fifteen, so that
  is a fresh one about as often as the last runs out, and three is somebody
  asking again while the first is slow to arrive.
- **A person signed in** may have five sent, of every kind together, and then one
  every ten minutes: enough to confirm a few addresses and ask again, and the
  limit that holds one account, since `/verify` mails whatever address somebody
  writes onto their own row.
- **Eight at most are on their way at once**, and one more is dropped and logged
  rather than queued. A front door's mail is a trickle and a provider answers in
  well under a second; a server that stops answering then holds eight
  connections, not one per request.

Per person, because shared it could be held spent: somebody who wrote another's
address onto their own row and asked for its confirmation every twenty minutes
would keep its owner from ever being sent the confirmation that claims it back.
What one person has sent an address spends nothing of what another may send it,
and the person's own allowance is what bounds them. The recovery form has nobody
to count by, so a stranger there can spend an address's allowance -- with links
sent to its owner, which work for them. What is counted is a message this set
out to send, whether or not the mail server took it -- never a request refused
before one would, and the recovery form counts only what
it sends, so a stranger typing addresses adds nothing. It answers 202 whatever
the limits did, so a message held back there is the log's
(`not sent, its recovery messages are spent`). Confirming, claiming and the
deletion link are asked for by somebody signed in, and answer them 429 with
`Retry-After`, or 503 when eight are already on their way (`dropped`, in the
log). `account/outbox.go` holds the numbers.

**The limits are per process.** They are counted in memory, as the codes of a
terminal signing in are: a restart forgets them, and N replicas of the account app
allow N times as much. Nor do they bound a list: somebody holding many real
addresses can have each sent its allowance. Put the front door behind an edge that
limits each client, as you would any form a stranger can fill in.

**Deliverability is the provider's and yours.** Send from a domain of your own
through a transactional provider -- Amazon SES, Postmark, Mailgun, Resend, NHN
Cloud Email, or whichever your organisation already has -- and publish the SPF,
DKIM and DMARC records it gives you for that domain, so that what it signs is
what `from` says. A message from a domain that says nothing about who may send
for it goes to spam, or nowhere, and a recovery link that never arrives is a
person locked out. Gmail's SMTP is for development only: it caps how much a day,
its terms are a person's mailbox and not a deployment's, and it sends as the
Gmail account rather than as your domain.

**In development, Mailpit** catches everything and sends nothing. `compose.yaml`
runs one beside the account app and reads it at `http://localhost:8025`;
`scripts/e2e.sh` runs one for the browser specs, which read what was sent through
its API. The block for one:

```yaml
account:
  mail:
    addr: mailpit:1025
    from: "Contoso <no-reply@contoso.example>"
    tls: none
    plaintext_hosts: [mailpit]              # a sink on the network, named
```

**Named is a listener and empty is nowhere**, which is what `control` and `admin`
already do. `roster serve` opens whichever are named, in the same errgroup as the
server, so a front door that cannot come up is a start-up failure rather than a
deployment that is half there.

**And a key unsaid is a key made at start.** `account.deployment_key` and `login.deployment_key` left
out in one process are the rows `roster account provision` and `roster login
provision` would have written -- for each app, one `rk_` and, in each tenant with a
`Host` row, a holder, a role holding exactly what the app calls as itself, one
binding, and the nomination that answers the key as that holder -- with the tokens
kept in memory. That is one replica, and a restart is a rotation: the
account page asks everybody to sign in again, which is all a rotation costs, since
the key is a row like any other whichever way it was made. A tenant that registers
its first name later is nominated in by the write that gives it the name, with
nothing restarted (§ *The key cannot exist before this has run once*), and the
account app finds it at a request for that name without one, once five seconds
have passed since it last read its tenants: a name pointed at the app by a tenant that never
nominated it would otherwise have it list every nomination again at each
request. In five processes nothing is made
for you: each `provision` writes its keys into a directory the app's own process
reads with `${file:}`, and a key that was written down is left exactly as written --
a reference that resolves to nothing is a refusal, never a fresh key made quietly
over it. The role is written as exactly the app's list on every run, so a release
whose app calls something more -- the account app's `EmailService/Attest`, which
it was missing, or both apps' `FrontService/WhereFrom`, which a tenant at
`config.enrol: domains` is read with -- is a restart in one process and
`provision` run again in five. So is an `enrol` moved to `domains` or
`enrolling`, which is what puts `HolderService/Add` on the role.
A tenant given its first name is nominated in by the process that writes the
name -- `serve`, or a command at the box -- with the role's list as **that**
process reads `login.enrol` and `account.enrol`. So in five processes those two
settings are in `serve`'s file as well as each app's, or a role written there
lacks `HolderService/Add` until the next `provision`.
The directory's key is still yours to write either way:
`roster --as admin control key add --allow /roster.NominationService/List directory`, and
`roster app install --tenant … --allow … directory` in each tenant it serves.

**A sign-in through a provider is finished by the process that began it.** The
Login App and the account app keep a round trip to a provider in memory for its
ten minutes, so with two replicas a browser that comes back to the other one is
answered `400` and starts again, and a restart ends the round trips under way.
Run one replica of each, or keep a browser at the replica it began at. A
sign-in by password has no such state.

One replica is also what makes a first sign-in one person. Under `enrolling` or
`domains` a front door looks for an account, and where there is none makes the person and
links them; arrivals of one account take turns inside a process, and nothing
orders them across two. Somebody new who arrives at two replicas in one moment
is signed in at both as one person, and may leave a second, with a name nobody
chose and no way in, which the log names as a warning and an administrator
erases ([login.md](login.md) § *Putting people in, and letting them arrive*).

**A seal unsaid is one too**, and costs the same kind of thing. `account.seal` and
`login.seal` left out are a key made at start, so a second replica opens none of
the sessions the first sealed and neither does the process after a restart. The
account page asks everybody to sign in again; the Login App asks each browser
Hydra still remembers for the form once more, at the next product it opens. It
used to wave that browser through and hand back a token carrying `sub` alone, for
as long as Hydra remembered ([login.md](login.md) § *The app's own session, and
why it is not shorter*). Name one -- 32 base64 bytes, as `${env:}` or `${file:}` --
where either of those matters.

Each of the three is a **consumer**: it reaches roster over the wire with its own
key and cannot reach past it, in one process exactly as in five -- each with one
`rk_` narrowed per request to the holder each tenant nominated for it
([apps.md](apps.md)), or, run by a tenant for itself, that tenant's `rt_`. `scripts/test.sh`
refuses the import rather than trusting anybody to remember. Their own designs are
[ldap.md](ldap.md) and [login.md](login.md); `account/`'s package comment is the
third.

`scim:` is a fourth, and holds no key at all: each request forwards the
directory's own tenant key and nothing else, so what it may do is that key's and
its role's. It is a listener of its own rather than a path on `server.http`,
because that listener answers every RPC over Connect and the one exposed to a
directory's cloud should answer SCIM alone ([scim.md](scim.md)).

`account.roster` and `account.connect` are left out above on purpose: in one
process they default to this deployment's own listeners, and writing them again in
the file that already says `server.addr` is one more place for two answers to
drift.

**Each block dials that listener as any consumer would, so with TLS unless it is
told not to.** A `server:` with no `tls:` -- `roster.yaml`'s, and a pod network's
-- speaks plain gRPC, and each block there says `insecure: true`
(`account.insecure`, `ldap.insecure`, `login.insecure`, `scim.insecure`).
Without it the account app and the directory do not start, the Login App's sync
stream never connects, and the SCIM endpoint answers every call `503`; the
message is *first record does not look like a TLS handshake*, which reads like
a certificate problem and is a missing line.

**Open `door.addr` to the reverse proxy alone.** The door trusts the proxy
to set `X-Forwarded-Host`, `X-Forwarded-Method`, `X-Forwarded-Proto` and
`X-Forwarded-Uri`. Anyone who reaches the listener directly can write them.
Probe the socket for liveness. The door asks roster over `server.http`,
using the scheme in `door.connect`. A missing key file stops `roster serve`
and `roster door serve` at startup. The command that makes the key still
runs. See [relying-party.md](relying-party.md)
for installation, key scopes and the reverse proxy settings.

With `door.browser` omitted the door accepts keys only.
`door.browser.auth` delegates browser requests to the configured sign-in
proxy. To let the door handle OIDC for selected hosts, set
`door.browser.sites` and route their login, callback and logout endpoints to
a separate `door.browser.addr`. Each site defaults to encrypted cookies and
can opt into PostgreSQL for immediate session revocation. See the
[two-site example](relying-party.md#browser-sign-in-at-the-door) for cookie
filtering at the proxy, key rotation and rollback.

Set [`door.services`](relying-party.md#who-may-enter-each-service) to require a
current permission for each service behind this door. The policy applies to
both browser modes and to keys. With it enabled, roster must be reachable
on every request and every protected host and path must match a service.

**A flag of their own commands is the setting it says.** `roster account serve`,
`roster ldap serve`, `roster login serve`, `roster scim serve` and `roster
door serve` read the same blocks, and each flag that says one of their settings is bound to it: `--listen`
is `ldap.addr` to `roster ldap serve`, and `--help` prints the variable beside it,
`[$ROSTER_LDAP_ADDR]`. The loader applies a flag over the file and the
environment, and only when it was given, so an empty value is a value --
`--listen=` clears what the file says rather than leaving it, and
`--insecure=false` turns off an `insecure: true` the file wrote. The same holds for
the flags elsewhere that say a setting: `--hydra` of `roster login doctor` is
`login.hydra.admin`, `--file` of `roster resources apply` is `resources`, and
`--archive` of `roster trail read` is `audit.archive`. What is
not a setting is read as it was: `--tenant-key alias=rt_…` and the `--base` of
`roster ldap serve` add to the block's map rather than replace it.

**A key is written where it is kept**, `${file:/path}` or `${env:NAME}`, as
every value kept somewhere else is (the top of this page). A tenant's
own copy of the account app or the directory is given its `rt_` in one of two
forms, merged: in the block's `tenant_keys`, by alias, or in the environment,
one variable per tenant holding the key -- `ROSTER_ACCOUNT_TENANT_KEY_<ALIAS>`,
`ROSTER_LDAP_TENANT_KEY_<ALIAS>`. `--tenant-key alias=rt_…` takes the key, which is in the
process list and says so. Do **not** name a `ROSTER_` variable in a reference:
the configuration loader reads those as the settings of the same name, so
`${env:ROSTER_LOGIN_SEAL}` is read as `login.seal` itself as well, and one that
names no setting is said on standard error as a misspelt one is.

### Moving an application that uses email

Use [the door's header mapping](relying-party.md#identity-headers-for-the-application)
to opt a service into `verified_email` and optionally `alias`. On a dedicated
door serving just the tracker, add these fields to the existing `door` block.

```yaml
door:
  headers:
    X-Auth-Request-User: id
    X-Auth-Request-Email: verified_email
    X-Auth-Request-Preferred-Username: alias
  email:
    domain: office.example
```

**Limit the read.** The [standard installation](relying-party.md#installing-it-and-who-may-have-a-key)
already grants `/roster.HolderService/Get` for the holder and alias. For
`verified_email`, grant `/roster.EmailService/List` to the door's own role
in that tenant. For the example installation, run this at the box.

```sh
roster --as admin role widen @acme/door-app '{"methods":["/roster.EmailService/List"]}'
```

If the door uses a tenant key with a list of methods, that list must
also cover the read. Leave the person's scoped key and the deployment
key's own grants unchanged. The door filters its query to the authenticated
holder. The permission itself can expose other addresses the role may
read in that tenant. Use a separate door and holder if other services
should have no such access.

**Diagnose an unexpected refusal.** Check the door's effective permissions
before changing anybody's email. Without an explicit
`/roster.EmailService/List` grant, roster can limit the result to the
door holder's own addresses. A query for another holder then succeeds
with an empty list. The door returns `403`, just as it does when no
verified address matches or more than one does. If roster refuses the
RPC itself or the lookup cannot finish, the door returns `503`.

**Check existing accounts.** Before the switch, match each tenant and
holder UUID to the application's current email, administrator list and
ownership records. Compare the selected address to what the old proxy
sent. A domain match and verification alone cannot establish exclusive
ownership. Roster enforces uniqueness within a tenant. People in different
tenants can share an address, and an organisation can reassign it later.
Resolve conflicts before enabling the mapping. When an address changes
hands, review the old account and require an explicit transfer before
granting the new holder its data or privileges. Prefer a stable holder ID
for ownership and keep the alias for display.

**Test the rollout.** Replace every identity header at the
[reverse proxy](relying-party.md#what-the-proxy-is-told). Try a browser
and a scoped key for the same holder. Check in the application that both
retain the same administrator rights and access to existing records.
Try an ordinary member too. Check that an absent alias leaves no header
and a missing or ambiguous verified address gives `403`. To roll back,
restore the mapping and proxy configuration together before removing the
extra permission.

Each request for profile fields adds a fresh holder read and, for
`verified_email`, one or more address reads. Budget for that traffic and
the associated [access records](#who-read-whose-data). Keep addresses,
aliases and credentials out of ordinary request logs.

### The key cannot exist before this has run once

`roster login serve` refuses to start without its deployment key, and the key
answers in a tenant only once it is nominated there: by this, in every tenant
with a name when it runs, and in a tenant given its first name afterwards by the
write that gives the name.

```sh
roster login provision --out /run/roster-login
```

Two halves, and neither takes a list of tenants.

**Once:** one deployment key (`rk_`), on a control-plane holder, written to
`<out>/login-app.key` -- so `login.deployment_key` is `${file:/run/roster-login/login-app.key}`
and there is no Secret at all. What it allows is what the app calls before a
flow names a tenant, and nothing else: which tenant a name is
(`FrontService/WhoseHost`), and the one stream that hears every tenant's
sign-outs (`SyncService/Watch`). As itself it reads no tenant's row.

**Per tenant that registered a name:** this deployment's own front door inside
that tenant -- a `login-app` holder, a role holding what the app calls as itself,
one binding -- and a `Nomination` saying the key's control-plane holder is
answered as it there, which is what roster narrows the one key **to** on every
call. Found off the `Host` rows rather than a list, because a tenant that
registered a name is a tenant this app fronts (#42). Once per tenant, whatever
number of names it has, and it touches no other app's nomination: two
roster-hosted apps arriving at one name are two nominations, not one field to
fight over (#73).

**And in the write that gives a tenant its first name** (#706): whoever writes
it -- an operator at the admin console, a command at the box, a file applied, a
tenant proving its own -- the same rows are written in that tenant, in the same
transaction, for each front door whose holder this has made on the control
plane; a failure refuses the name. They are the deployment's work and not the
caller's, so a tenant administrator proving a name holds nothing of the Login
App's role for it, and gains nothing by it. A tenant already nominated in is not
touched by a further name: this, and a start, are what rewrite a role's list.

A deployment with no names yet is **said and not refused**, because this runs on
every start and a fresh volume has nothing to nominate. It replaces rather than
adds -- a key cannot be read back, so a restart is a rotation -- and it writes
a tenant's role again where it holds another list than this build's app calls,
so both lists are this build's from its first start; a role already as it should
be is not written.

**What it did not make is the tenant's.** A holder or a role called `login-app`
that does not carry the label it writes on what it makes
(`roster.declared: config: login`) is the tenant's own, bound to somebody or
not: that tenant is skipped and said on stderr, and nothing of it is written.
The account app's provisioning is the same under `account`.

**A tenant's first name declared in `resources:` is nominated in on the start
that applies it**, from the very first. The write that gives the name nominates
the app's holder where it is at the control plane (#706), and this makes that
holder with the key, so the order decides who nominates and not whether: run
before the server -- an init container, as `deploy/` does -- the holder is
there when the file is applied and the write nominates; in one process the key
made at start is made after the file is applied, and the pass made with it
walks every tenant with a name then, the new one included; and run by hand after
a first `serve`, its own pass does the same. What a second start is still owed
is the key alone: a server whose `login.deployment_key` names a file that is not
there yet serves without the Login App, says so, and reads the file at its next
start. A name written by hand rather than by file is nominated in the write, as
above.

Beside the process is where it belongs: an `initContainer` in Kubernetes, a line
before `ExecStart` on a box. `deploy/` is that, as manifests.

### Granting and withdrawing client access

For [the wiki and reports example](login.md#who-may-sign-in-to-a-hydra-client),
start with the provisioned Login App in `acme` and two existing holders.
Copy the tenant UUID into `login.admission`. Check the holder IDs before
granting anything. The resulting bindings follow the holders across renames.

```sh
roster --as admin tenant get -o name @acme
ERIN_ID=$(roster --as admin holder get -o name @acme/erin)
echo "$ERIN_ID"
roster --as admin holder get -o name @acme/kim
```

Grant Erin the wiki directly. Grant Kim reports through a group owned by
the same app. Save the IDs of the binding and membership for removal.

```sh
roster --as admin role add @acme/wiki-login \
  '{"app":"@acme/login-app","methods":["/login.Wiki/SignIn"]}'
wiki_binding=$(roster --as admin binding add -o name \
  '{"role":"@acme/wiki-login","holder":"@acme/erin"}')

roster --as admin role add @acme/reports-login \
  '{"app":"@acme/login-app","methods":["/login.Reports/SignIn"]}'
roster --as admin group add @acme/report-readers '{"app":"@acme/login-app"}'
roster --as admin binding add '{"role":"@acme/reports-login","group":"@acme/report-readers"}'
kim_membership=$(roster --as admin group-membership add -o name \
  '{"group":"@acme/report-readers","holder":"@acme/kim"}')

roster --as admin holder reaches @acme/erin '{"app":"@acme/login-app"}'
roster --as admin holder reaches @acme/kim '{"app":"@acme/login-app"}'
```

Check `everywhere` for exactly the intended grants. A site binding is
insufficient. Audit wildcard roles and limit who can grant roles or
[manage the group](usage/permissions.md#its-managers). Adding a member
can give them sign-in to every client the group's roles allow.

**Roll out the same policy** to `roster serve` (including where it handles
the first `Host`), `roster login provision` and every `roster login serve`.
Run provisioning again and restart with the new key, or restart the
single process that provisions its own key. Provisioning adds
`/roster.HolderService/Reaches` to the nominee's role only in tenants
with mapped clients. The deployment key stays unchanged in scope.
Check provisioning warnings about unknown tenants or holders. You can
stage a policy before those rows exist. A known holder in the wrong
tenant stops provisioning before key rotation. Run `roster login doctor`
where it can open the database and verify the UUIDs at cutover, since a
missing ID leaves someone unrestricted. If a tenant lost its last Host
when you changed policy, provision again after restoring a Host. Adding
a Host preserves an existing nomination and the role it already holds.

For a [manual installation](login.md#a-door-for-some-tenants-only), use
its nominated holder for roles and groups. Check its method list with
`roster login methods --tenants --tenant-id 01a2e9bd-98c3-87b2-8901-972bf2053115`,
substituting the tenant UUID.
Try each person at both clients, including a second sign-in with the same
browser. Check each decision in the Login App log.

**To withdraw access**, remove the binding or membership and check
`holder reaches` again for other grants.

```sh
roster --as admin binding erase "$wiki_binding"
roster --as admin group-membership erase "$kim_membership"
```

The Login App rechecks grants on each holder event and asks Hydra to
revoke consent for each mapped client now denied. A permission change
can arrive as `SYNC_REASON_REACH` or together with another holder change.
Each instance queues up to 1,024 checks and makes up to three attempts,
reading grants again on every retry. A missed event, full queue, restart
or exhausted retries can leave grants live. Configuration changes alone
send no event.

For a rollout or a missed withdrawal, repeat the cleanup for each affected
holder and client, including any client removed from the file. From the
private admin network, set `HYDRA_ADMIN` to the Hydra admin origin.
Use Erin's original holder UUID to [revoke her wiki consent](https://www.ory.com/docs/network/hydra/reference/api/revoke-o-auth-2-consent-sessions)
while preserving her other clients' grants and Hydra login session.

```sh
status=$(curl --fail --show-error --silent --get --request DELETE \
  --output /dev/null --write-out '%{http_code}' \
  --data-urlencode "subject=${ERIN_ID:?}" --data-urlencode 'client=wiki-web' \
  "${HYDRA_ADMIN%/}/admin/oauth2/auth/sessions/consent")
printf 'Expected HTTP 204, received %s\n' "$status"
test "$status" = 204
```

A refresh or another grant change can race revocation. Check the current
grant and retry cleanup as needed. Set finite [access and refresh token
lifetimes](https://www.ory.com/docs/hydra/guides/client-token-expiration).
An offline JWT verifier may accept the token until expiry. End any session
the app maintains itself. Where withdrawal must take effect immediately,
check the subject's standing and current permission on each request.

### Which to run

Five processes, when the blast radius is worth the pods: the account app and the
Login App face the internet and hold the credentials for every tenant they front,
while the control plane holds every key and the database. In one process a bug in the first
reaches the second; in five that is a kernel boundary rather than a code one.

One process, when it is not. A deployment that is six containers to run one
binary against one database pays for it in configuration, upgrades and things to
watch, and gets a boundary it may never have needed. `compose.yaml` runs the
five-process shape; this file's own configuration is the one-process one.

## Declaring the rows that are configuration

A `Connection` is a customer's directory: an issuer, a client id, the scopes, and
a reference to a secret roster stores and never reads. It is configuration by
every test one can put to it -- written once, the same on every replica, rebuilt
from what somebody wrote down -- and a row typed into a console is a deployment
that cannot be stood up twice the same way.

```yaml
# resources.yaml
resources:
  - kind: Tenant
    alias: contoso
    id: 0199e000-0000-8000-8001-000000000001   # where it must be the tenant it was; see below
    name: Contoso
    config:                              # how the tenant signs in; see below
      password: false                    # everybody arrives through a directory
      front_door: https://account.contoso.example
      profile: { fill: true }            # a sign-in fills a blank name and picture
      leave: false                       # whether people may delete their own account
      enrol: domains                     # who a sign-in makes a person of, under the front door's enrol
      routed_only: false                 # whether a domain's people sign in through its connection only
      second_factor: false               # whether a password signs nobody in without a second factor beside it
      recovery_codes: false              # whether people may keep recovery codes, each good once in place of a second factor
      recovery_link: []                  # what finishes a recovery link for somebody who owes a second proof: totp, webauthn, recovery
  - kind: Connection
    tenant: contoso
    name: entra
    issuer: https://login.microsoftonline.com/<tenant>/v2.0
    client_id: <the app registration>
    scopes: [email, profile]
    secret_ref: env:ENTRA_SECRET     # roster stores this and never reads it
    subject_claim: oid               # Entra's sub is one per app; oid is the person
  - kind: Host
    tenant: contoso
    name: contoso.example
  - kind: MailDomain
    tenant: contoso
    name: contoso.example
    routes: entra
```

`serve` applies these before it serves, and `roster resources apply --dry-run`
says what a file would do before a restart does it. In Kubernetes that is GitOps
without roster knowing what Kubernetes is: the file is in a ConfigMap, editing it
changes the hash, the pod is replaced, and the new one applies it.

```
$ roster resources apply --dry-run
+ Host @contoso/login.contoso.example
~ Connection @contoso/entra: issuer, scopes
  Tenant @contoso
  MailDomain @contoso/contoso.example

(dry run; nothing was written)
```

One line a row: `+` for a row it adds, `~` for one it changes, with the keys
that change as the file writes them, two spaces for one that is as the file
says, and `!` for one of a tenant that is closed or destroyed, which is left as
it is. A run that stops at a row prints what it did before it. A dry run writes
no row and alters no table: it looks the provisioner up and does not make it,
and asks of both databases what `serve` asks before it serves, without
migrating either.

**A dry run says of each row what the run would say**, a refusal as much as a
write: each row goes through every rule its write is held to and stops short of
the write alone, so a row the run would refuse is refused, in the run's words
and with its exit status, and the rows after it are not looked at, as the run
does not look at them. What only the writes ahead of a row can answer is said
under it rather than promised: what is asked of a tenant an earlier row adds,
which is not there yet to be asked about -- a connection that provisions reads
its tenant -- and of a connection that provisions where an earlier row moves
which of the tenant's does.

```
$ roster resources apply --dry-run
+ Tenant @fabrikam
+ Connection @fabrikam/entra
    not asked yet: @fabrikam is added by an earlier row; what is asked of it is asked when the run has written it

(dry run; nothing was written)
```

**A file is read as the configuration is.** A key its top level does not hold,
and a key the row's `kind` does not read -- one another kind reads among them --
is refused, by the file, where the key is in it and its name; so is a `kind`
this does not apply, before anything is written. A file that declares nothing
is not refused, and is said: `serve` logs it as it starts, and `resources apply`
says it on standard error.

**A connection is held to a form**, from a file as from a console. Its `name`
is an alias -- lower-case letters, digits and single hyphens, beginning with a
letter -- because it is the `provider` of every identity through it and a
segment of its redirect (§ *Where a provider sends people back*), and `Entra`
beside `entra` would be one directory twice. Its `issuer` is an address as the
provider publishes it: written `https://` (or `http://`, § *Where a provider is
asked*), with a host in small letters, and with no query, fragment or password
-- `https://GitHub.com` is refused, since a front door reads an issuer as it is
written and would not know it for GitHub's. Its `client_id`
is not empty. Its `secret_ref`, where it has one, is a reference: a scheme of
small letters, a colon and the rest -- `env:NAME` is what roster's own front
doors read, and a front door of your own may read `file:` or a word of its own.
One with no scheme is refused without being said back, since it is most often
the secret itself; roster does not know which schemes a front door reads, so a
secret that happens to look like `abc:def` is not caught. And it names its
people by `oid` only where the provider may issue one: not at GitHub's, and not
at Google's. A row that is none of that is
refused where it is written, with the field it was, rather than at somebody's
sign-in.

Four properties, each deliberate:

- **It never erases.** A resource dropped from the file leaves its row where it
  is, because erase-and-add on a provider is a gap in service and, under a
  mistyped name, every identity through it orphaned silently. Removing a row is a
  person's act.
- **A declared row is what the file says.** A key left out of an entry is
  empty -- a `desc`, a `secret_ref`, a `subject_claim`, `routes`, and `scopes`,
  which a file that once asked for some takes back by not saying them -- with one
  exception: a tenant's `config`, whose keys left out leave the setting as it is
  (below). So a row made by hand and then declared becomes the file's: its name,
  description and labels are what the file says, which for a tenant declared by
  its alias alone is no name, no description, and the labels that say it is
  declared and which keys of its `config` the file says. Two entries that declare one row, in one file or two, are refused,
  naming both, before anything is written; and a file applied twice writes
  nothing the second time.
- **It writes as somebody.** A `provisioner` holder in the control plane, framed
  as the actor of every write, so the trail names which rows a file wrote. It has
  no password and no key.
- **What it writes, it owns.** A declared row carries `roster.declared` and is
  **read-only** at a port: an edit is refused, and so is an erase, which used to
  pass and came back at the next start. The cost is real -- fixing a declared row
  during an outage becomes a git round trip -- so a deployment that would rather
  have the text field declares fewer things. A tenant is the one kind the file
  owns only in part (below).

**And it leaves a tenant that is leaving alone.** What a file declares of a tenant
that is closed or destroyed -- the tenant, and every row declared under it -- is
not written and not compared; `serve` starts, and says at each start which files
still declare it. Closing and destroying are an operator's acts and a file does
neither, nor undoes either: [A tenant leaving](#a-tenant-leaving).

**A tenant's settings are applied field by field.** `config.password` and
`config.front_door` are how a tenant signs in -- the switch `Vouch.Verify`
enforces, and the origin the user console sends a browser to -- and they are
configuration by the same test a `Connection` passes. A key absent from the file
leaves that setting as it is: `password` has presence on purpose (*unset is yes*),
so a file that does not mention it never turns passwords off by omission, and
`config:` left out altogether touches nothing. A `front_door` is an origin and
nothing more, from a file exactly as from a form. `config.leave` is whether the
tenant's people may delete their own account (`MeService.Leave`), off unless a
file or the admin console says so, and like the others a file that does not mention it
leaves it as it is. `config.enrol` is who a sign-in through a provider may make
a person of in the tenant -- `invited`, `expected`, `domains` or `enrolling`,
the words of `login.enrol` -- and narrows the front door's own `enrol`, never
widening it; left out, it is left as it is, and a tenant that never said one
gets the front door's ([login.md](login.md) § *Putting people in, and letting
them arrive*). Over the wire, and to `roster tenant update`, it is the enum's
name, `"enrol":"TENANT_ENROL_DOMAINS"`, inside a `config` that `Update` writes
whole, so the rest of the settings go with it as they are. `config.routed_only`
is whether people with a proved address at one of the tenant's mail domains that
names a connection sign in through that connection only -- refused every other
connection and a password -- off unless said, and left as it is by a file that
does not mention it, and `"routed_only":true` in the `config` that `roster
tenant update` sends whole. Before turning it on, read what it does not do
([login.md](login.md) § *A domain's people, through their domain's connection
only*): it ends no session already out, the accounts the domain's people
connected elsewhere stay and stop signing them in, and somebody whose address
there was proved another way and who has no account at its connection signs in
nowhere until an administrator erases the address or links them. Where the
directory is down, the way back is the box: `roster --as admin tenant update`
asks no rule and turns it off; a password reset does not help, since the
password is what it refuses them. `config.second_factor` is whether a password
signs nobody of the tenant in without a second factor beside it: off unless said,
left as it is by a file that does not mention it, and `"second_factor":true` in
the `config` that `roster tenant update` sends whole. Said, somebody with no
second factor sets an authenticator app up at their next sign-in with a
password, as a step of it ([login.md](login.md) § *A tenant that asks for a
second factor*). It needs `vouch.keys`: turned on in a deployment that holds
none, by a file, a port or the box, it is refused naming both, since nobody
could set an app up and everybody with a password would be shut out. Turn it on
before passwords are handed out, since whoever first signs in with a password
chooses the app. `config.recovery_codes` is whether the tenant's people may keep
recovery codes -- a set of ten each makes for themselves, each good once in
place of a second factor -- under the same three rules: off unless said, left
as it is by a file that does not mention it, and refused naming `vouch.keys`
where the deployment holds none, since a set is kept under that key. Turned
off, the codes people made stay and are neither offered nor taken
([login.md](login.md) § *Recovery codes*). `config.recovery_link` is what
finishes a recovery link for somebody who owes a second proof -- a factor of
their own, or a tenant that says `second_factor` -- as a list of `totp`,
`webauthn` and `recovery`, kept as written: left as it is by a file that does
not mention it, `[]` written is the empty list, and a word it does not read, a
word twice, or `recovery` where the tenant does not say `recovery_codes` is
refused, as is `recovery_codes` turned off under a list that names it. Unset is
nothing, and that is what a caller of `Vouch.Redeem` sees changed: where a link
was followed by the second factor it asked of somebody with one, it is now the
dead end -- `satisfied: ["link"]` and no `ok`, no continuation, nothing
`available`, no `enrol` -- until the tenant lists what finishes it
([usage/ways-in.md](usage/ways-in.md) § *A second factor*). And a setting the file does not say is carried as the row has
it, whatever the setting: applying a file writes the tenant's settings as they
are stored with what the file says written over them, so a setting added to
roster after the file was written is not erased by it.

**So a declared tenant is the file's in part.** What the file says is the
file's: its `alias`, its `name` and `desc` (said or empty, and written either
way), its labels (written whole, the file's own alone, whenever the row is), and
each key of `config` the entry says. A change of one of those at a port is
refused, naming the field and the file:

```
config.password: this is declared in /etc/roster/resources.yaml and is changed there, not here
```

The keys of `config` the entry leaves out are the tenant's own, written by
whoever may call `TenantService/Update` -- the tenant's own administrator
among them -- since no start puts them back. A
field sent with the value it has is no change, so a form that sends the whole
tenant back is refused only for what it changes. Which keys the entry says is on
the row, in the label `roster.declared.config` (`password,front_door`, or empty
where the entry says none), written each time the file is applied; so a key
taken out of the file is the tenant's from the next start, with the value it had.
A declared tenant written by a build before that label is the file's whole, every
key of its `config` included, until the first start on a build that writes it,
which prints the tenant as `~` once. At the box, `roster tenant update` writes
every field of a declared tenant, as it does of any declared row: whoever is at
the shell has the file too, and what it changes of what the file says, the next
start puts back.

**A tenant may say its identifier**, `id`, as roster prints one: it is for a
deployment made again -- a new instance, or after the compatibility epoch moved
-- whose tenant must be the tenant it was to whatever keeps it by its
identifier, an app that anchors its rows on it or a [policy file](usage/file-policy.md).
Where nobody of the alias is there, the tenant is made under it; where it is
there under it, the row is applied as any other; left out, roster makes one. A
tenant's identifier is not changed, so a file that says another than the one
the tenant of the alias has, or one another tenant has, is refused at that row,
naming the alias and both identifiers, and nothing of the row is written; so
is one that is not a tenant's identifier, where the file is read, and two
entries that say one. A dry run says each of these as the run would.

**A declared tenant is there before `init` is.** `serve` makes it at its first
start, and `init` comes after (§ *The first operator*), so what `init` says last
is the customers there are -- how many, and which a file declared and which were
made before it -- rather than that there are none:

```sh
roster init
```

```
control plane
  holder admin is 019ff2...
  bound to role "everything" = /roster.*/* -- every RPC roster serves, now and after an upgrade
  password  on standard output, alone

sign in to the admin console as admin. that password is shown once and is not stored -- write it down now.

there is 1 customer already, declared by the resources serve applies.
```

What is **not** declarable is `Holder`, `Credential`, `Identity` and `Email`:
people and the ways into their accounts. A file that made those is a file that
grants access to whoever can write it. `Role` and `Binding` are the same argument
one step out and are left out for now rather than refused.

### Where a provider sends people back

Each connection has a redirect of its own, under the front door's origin
(`login.base`, `account.base`):

```
https://login.contoso.example/callback/contoso/entra
                                       ^tenant ^connection
```

That URL, exactly, is what is registered at the provider as the redirect URI
-- for each front door that offers the connection, since the account app's
origin is its own. A sign-in sent to any other is refused by the provider before
it reaches roster, and one that comes back to a URL naming another connection
than the flow went to is refused by the front door.

**One redirect per connection is the point.** It was one URL for every tenant
and every connection, `/callback`, and a tenant's administrator may connect a
server of their own: a browser sent there could be sent on to another tenant's
provider, whose code then came back to the one URL every flow shared and was
exchanged at the first server's token endpoint -- a mix-up (RFC 9700 § 4.4).
Beside it, every round trip carries a **PKCE** challenge (S256), so a code is
worth nothing without the verifier only the front door that asked holds, and an
OpenID one a **nonce** the ID token has to carry back.

### Where a provider is asked

A `Connection` says where its provider is, and one with no secret is its
tenant's administrator's to write, issuer and all. So a front door asks a
provider only at **an address on the internet**: for its document -- which is
at the sign-in link, before anybody has signed in -- at the token endpoint and
for the keys that document names, at its userinfo, and for a picture on that
host. This machine, a private network, a link's own addresses and with them the
cloud's metadata service are refused where the connection is made, whatever the
name resolved to and whenever it last did. No redirect is followed off the host
that was asked, and each request is given five seconds to connect and ten in
all.

A directory on the premises is at one of those addresses, and saying so is the
**deployment's**, for each front door that offers the connection:

```yaml
login:
  private_hosts: [idp.corp.example, 10.20.0.0/16]   # a name, an address or a network
account:
  private_hosts: [idp.corp.example, 10.20.0.0/16]
```

A name is that host and no other, on any port, and whatever it resolves to is
your word about a name of your own; an address or a network is held against the
address actually connected to. None unless said, and what is written is checked
at start. Nothing a tenant writes says it. Nor does declaring the row in
`resources.yaml`: the rule is about the address, so a declared connection to a
host inside is named here as well. A sign-in through a provider at an address
nobody named answers *cannot start* (the Login App: *this login is not
working*), and the front door's log says which address, and `private_hosts`.
What a provider answered instead of what was asked for is in that log too, cut
to a line.

**And over `https`, anywhere you did not name.** A request to a token endpoint
carries the code and the client's secret, and the keys that come back are what
every token of the connection is believed by; in plain `http` both are
anybody's on the way. So a provider written `http://` -- the issuer, or
anything its document names -- is asked only at a host `private_hosts` names:
by its name, by its address, or by a network that address is in, which is how
a directory on your own network is said to be yours. Anywhere else the
sign-in answers as above, and the log says *plain `http`* and the setting.
roster takes the row either way: where a provider is, is said to a front
door, so it is the front door that refuses.

**Through your proxy, where the environment names one.** `HTTPS_PROXY`,
`HTTP_PROXY` and `NO_PROXY` are read as Go reads them, when the front door
starts, and a connection to the proxy is made wherever the proxy is: it is your
own host, named by you, as a `private_hosts` entry is. For a request that goes
out through it, **where the provider is, is the proxy's to refuse** -- the front
door connects to the proxy and never sees the address the proxy then connects
to, so nothing above is asked of it. A deployment that sends its way out
through a proxy has put the proxy in charge of which addresses a tenant's
issuer may be at: configure it to refuse your own network, its own machine and
the metadata service. `private_hosts` then matters for what `NO_PROXY` sends
direct, which the front door still dials itself and holds to the rule above --
and for a provider written `http://`, which is asked through the proxy only
where its host is named as the address writes it, by name or by address: what
a name resolves to is the one thing the proxy does not say.

**A connection is the issuer its row names now.** Moved to another issuer -- or
erased and added again under the same name -- it is the new one from the next
sign-in on, with no restart. A round trip already on its way to the first
issuer is not finished at the second, and the person starts again.

**And its people come with it.** Somebody's account at a provider is kept by
the connection's name and the subject it called them by, so everybody who
signed in through the connection before is asked at the new issuer now, and is
whoever it says they are. Moving a connection is therefore deciding who its
people are, which is why writing one is on the page of grants that are wider
than they read ([usage/wide-grants.md](usage/wide-grants.md#connectionserviceadd-and-update)).
A tenant cannot move a connection that carries one of the deployment's
secrets; one that carries none, it can.

### GitHub

GitHub signs people in with OAuth 2.0 and no OpenID Connect -- there is no
discovery document and no ID token -- so a front door asks GitHub's API who
signed in instead (`arrives/github.go`). A connection is GitHub's when its
**issuer** is GitHub's, the same fact the sign-in page draws GitHub's mark
from; the name is still yours:

```yaml
  - kind: Connection
    tenant: contoso
    name: github
    issuer: https://github.com           # GitHub's, and nothing else makes it so
    client_id: <the app's client id>
    secret_ref: env:GITHUB_SECRET        # GitHub wants the secret at its token endpoint
```

- **Register a GitHub App or an OAuth app** with the connection's callback --
  `https://<the Login App>/callback/<tenant>/<connection>`, and the account
  app's when it offers GitHub too. One connection is one client id for both
  front doors, and an OAuth app has one callback URL, so a deployment whose two
  front doors both offer GitHub registers a GitHub App, which takes several.
  Register the URL itself and not a path above it: GitHub sends a browser to
  any path **under** a registered callback, so a callback of `.../callback`
  would answer for every connection of every tenant, which is the one thing a
  redirect per connection is there to stop. A GitHub App needs the *Email
  addresses* account permission (read-only); its permissions are its scopes.
- **The person is their account's `id`**, the number GitHub never changes or
  hands to somebody else -- not their username, which they may change and
  somebody else may then take. `subject_claim` names a claim of an ID token, so
  it says nothing for GitHub: a connection at `https://github.com` that says
  `oid` is refused where it is written, and a sign-in through any GitHub
  connection that says it is refused.
- **Their address is the primary one**, from `GET /user/emails`, and verified
  only when GitHub says so. That is the condition `expected` matches an
  invitation under, and the stamp on the address roster keeps. The connection
  asks for `user:email` whatever `scopes` says; an account whose addresses
  GitHub will not say -- a GitHub App without the permission -- signs in with
  none.
- **github.com.** A front door told its GitHub is elsewhere
  (`login.Config.GitHub`, `account.Config.GitHub`) reads that host as GitHub
  Enterprise Server, with the API at `/api/v3` beside it; nothing in the
  configuration file says so yet.
- **The token is spent at the sign-in**, for the two questions and the
  picture, and kept nowhere: roster needs who somebody is, not a credential for
  their GitHub.

### Any Microsoft account

One Entra directory is the connection at the top of this section. *Sign in
with Microsoft* for anybody is Microsoft's authority for more than one
directory, and it is a connection too:

```yaml
  - kind: Connection
    tenant: contoso
    name: microsoft
    issuer: https://login.microsoftonline.com/common/v2.0   # any account
    client_id: <the app registration>
    scopes: [email, profile]
    secret_ref: env:MICROSOFT_SECRET
```

| issuer | who arrives | the registration's *supported account types* |
| --- | --- | --- |
| `.../common/v2.0` | any work, school or personal account | any directory and personal accounts |
| `.../organizations/v2.0` | any work or school account | any directory |
| `.../9188040d-6c67-4c5b-b112-36a304b66dad/v2.0` | personal accounts only | personal accounts |

The first two publish a document whose issuer says `{tenantid}` where a
directory goes, and each token names the one its person is in, as `iss` and as
`tid`. A front door accepts that one difference and holds every token to it --
its `iss` has to be the template with its own `tid` in it -- and refuses any
other document that names an issuer the connection does not. Personal accounts
alone are not this shape: `consumers` publishes the one directory they are all
in, so the connection names that directory's issuer, which is the third row.

- **Who somebody is**: `sub` by default, one per app registration, or
  `subject_claim: oid`, the same for every app and needing the `profile` scope.
  `oid` is a GUID; `sub` is a string of the app registration's own and is not
  one. Each is unique on its own, so either names one person whichever
  directory they came from.
- **What their address is worth.** Microsoft sends no `email_verified`. What it
  sends instead is `xms_edov`, *the address's domain is one the person's
  directory has proved it owns* -- an optional claim the registration has to ask
  for, in the manifest's `optionalClaims.idToken` beside `email`. An address is
  verified on that and on nothing else -- and on that only in a token
  Microsoft's own sign-in issued (`login.microsoftonline.com`, or one of its
  national clouds): the same claim from any other issuer is whatever that
  issuer meant by it. Without it, any directory's
  administrator can put any address on a user of their own, and a front door
  that matched an invitation by the bare `email` of a token from any directory
  would hand that user whichever account carries it -- the mistake known as
  nOAuth. So with no `xms_edov` every address from Microsoft is kept
  unverified: `expected` finds nobody through it by address, `domains` makes
  nobody by it, `enrolling` names nobody by it, and a tenant's Slack is asked about nobody by it. Microsoft's
  manifest reference says a registration for personal accounts as well as
  directories cannot use optional claims; where that holds, nothing a `common`
  connection hands over is verified, and people are found by their subject.
- **Leave `acceptMappedClaims` off.** It lets a claims-mapping policy rewrite
  what the token says, and on a registration for any directory, any directory's
  administrator can write one for it -- `xms_edov` included. Microsoft's own
  warning says the same; a guide that adds `xms_edov` by turning it on is
  trading the check for the claim.
- **A directory is not a tenant here.** Everybody who arrives through the
  connection is in the tenant it belongs to, whichever directory they came from;
  which tenant is the front door's to say, as it is for every connection.

### Google

Google's sign-in is an OpenID provider, and a connection to it is one like any
other:

```yaml
  - kind: Connection
    tenant: contoso
    name: google
    issuer: https://accounts.google.com
    client_id: <the OAuth client's id>
    scopes: [email, profile]
    secret_ref: env:GOOGLE_SECRET
```

- **Register an OAuth client** of the *Web application* type in the project's
  Google Auth Platform (*Clients*), with the connection's callback as an
  authorized redirect URI -- `https://<the Login App>/callback/<tenant>/<connection>`,
  and the account app's when it offers Google too. One client takes several.
  Google's console refuses a wildcard there, so a template's shared Google
  connection is one more redirect URI on that client, by hand, for every
  tenant made from it; a customer's own Google is their own client
  ([portal.md](portal.md) § *Set up once, by the operator*).
- **The person is their `sub`**, which Google never hands to anybody else, and
  their address is verified on Google's `email_verified`. Google's tokens carry
  no `oid`, so a connection at its issuer that says `subject_claim: oid` is
  refused where it is written.
- **When Google asked them** is the one thing to set up beyond the client.
  Somebody deleting their own account (`MeService.Leave`) has to have proved who
  they are a few minutes ago, which through a directory is when the directory
  says it asked them (`auth_time`). Google says it only to an app that asks for
  it by name -- every round trip to Google's issuer does, in the `claims`
  parameter -- and only where the project is published, verified, and has
  *Session age claims* turned on (Google Auth Platform, *Settings*, *Advanced
  Settings*). It is off until somebody turns it on, and while it is off nobody
  deletes their account, or gives themselves a first password, on a Google
  sign-in: the account page mails them a link that deletes the account where
  it can send mail, and otherwise it is you who deletes it
  ([usage/ways-in.md](usage/ways-in.md#deleting-your-own-account)).
- **A company's address is not a company's account.** Anybody may make a
  personal Google account with an address they read mail at, and Google's
  `email_verified` says only that they once did. Google answers for the
  address where the token has `hd`, the domain of the Google Workspace or
  Cloud organisation the account belongs to, which a front door reads at
  Google's issuer and nowhere else. So a mail domain routed to a connection at
  Google admits the organisation's accounts only: under `enrol: domains` a
  personal account at that domain is made nobody, and under
  `config.routed_only` it is refused, linked or not ([login.md](login.md)
  § *Putting people in, and letting them arrive*). `hd` is
  not compared with the address's domain, since an organisation has more than
  one. A tenant upgraded keeps whoever a personal account made a person before;
  roster cannot say which of them those are, since it never kept `hd`. What it
  can say is who arrived through that connection: the identities at it
  (`roster identity list` with a `tenant_id` filter, which has no provider
  filter, read for the connection's name; the admin console shows each
  person's on their page, `HolderService/SignsIn`), for an administrator who
  knows the organisation's people to read.
- **Google does not ask again when asked.** Its guide says it does not support
  reauthentication requests; it lists no `max_age` among the parameters it
  takes, and its `prompt` has no `login`. So a front door sends it neither, and a
  Google sign-in is a moment ago only when Google has just asked them -- which it
  does in a browser it has not signed in, such as a private window.

### Pictures

A person's picture is kept twice, at 128 and at 512 pixels a side (or the
image's own side where it is smaller), as WebPs roster renders from what it is
handed -- by the person (`HolderService.Portray`), an administrator, or a front
door filling a blank (below) -- beside the image it was made from. The row
carries no image: `portrait` is an edit whose variants refer to the two files
in the plane's file store by digest, the 128 first, or one where the picture
is smaller ([entity.md](entity.md)). The data plane's store is `assets.dir` where it is
written and the data plane's own database otherwise, in tables a migration
(`roster init`, or a start with `db.migrate: true`) makes beside roster's
(`flob_*`); the control plane's, an operator's picture, is
the control plane's database always. payday's `assets.database: true` is that
default written out, so the line an operator writes, if any, is `dir`; both
together refuse the start.

**Read by a method of its own.** The bytes are `HolderService/Portrait`, which
the policy asks by its own name: seeing somebody's face is granted apart from
reading their row. **A role, key or delegation that names `HolderService/Get`
and is to show pictures names `HolderService/Portrait` too; `HolderService/*`
has it.** Everybody may read their own, as they may `Get` their own row.
Whose picture a caller may ask for is whom `Get` answers: somebody they may not
read is `NotFound`, as `Get` is.

**And at an address, for a browser.** `server.http`, where the user console is,
`admin.http`, where the admin console is, and `control.http` each answer

```
GET /portraits/{holder}/{size}?v={digest}
```

`{holder}` the person's identifier as roster writes one, `{size}` `small` or
`large`, and `v`, which may be left out, the digest the row holds for that
size -- the first variant's, or the last's. It is `HolderService/Portrait` over HTTP, served through that listener's
own chain: its limiter counts it, the access record has it, and the policy is
asked it. A browser sends no `payday-identity` with an
image, and a session with none is served as its cookie's: the picture is
answered to whoever's cookie the browser holds, which, for a picture of
somebody else, is right -- it is who is looking. A picture is `image/webp`,
`image/svg+xml` (below), or `image/jpeg` (one a build before #783 kept), as
the row says, inline, `X-Content-Type-Options: nosniff` and

```
Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline'; sandbox
```

on every answer, 200, 304 and `HEAD` alike, with the digest as its `ETag`; one
asked for at the digest the row holds is `Cache-Control: private,
max-age=31536000, immutable`, so a page of a hundred people is fetched once a
browser, and one asked for otherwise is `private, no-cache`. The admin console's
or the user console's own build may not have a `portraits` of its own: `serve` refuses to start, naming
the setting. **With `limit` set on a listener**, a page of people drawn for the
first time is a call a picture, as many as the page shows.

**A picture replaced is erased where it is written.** The files the row
referred to before a write of its picture -- `Portray`, or an `Update` naming
another picture, which takes the portrait away -- and does not refer to after it are erased once that write is done, and not
before: a write that is refused erases nothing. A file another person of the
tenant refers to stays, since one image is one file. Forgetting somebody erases
theirs once their row is blank, and destroying a tenant empties its store.

**Nothing else takes a file.** `serve` runs no loop over the files, so a file
nothing refers to stays until it is erased. An erase that fails does not fail
the write before it, and is said at ERROR, naming the tenant and the digests it
left in the store -- or, for a tenant destroyed, its namespace -- for an
operator to erase. A write that fails after it put the picture's files in the
store lets those go the same way, but for a file a row refers to -- the
picture the person already had stays whatever the write was -- and says at
ERROR what it could not erase.

**A banner, beside the portrait.** A holder -- a person or an app -- has a
second picture, a wide one (`Holder.banner`, #769): what a person's page draws
across its head, and what an app is drawn as where its name is lettered with
its mark. A page, not the row, says how it is drawn. It is handed over as a
portrait is, by `HolderService.ChangeBanner` (an empty image takes it away),
and held to what a portrait is held to: JPEG, PNG, GIF (its first frame),
WebP or SVG (below), a raster at most 2 MiB and 2048 pixels a side, read from its header before
anything is decoded, and rendered in the same turns, so a process renders two
images at once of either kind. What is kept is one file, the variant of an
edit as the portrait is (below):

- **Not cropped unless asked.** It is made to fit within 1536 pixels across
  and 512 down, its shape kept -- scaled by the smaller of the two that would
  fit each side, as it is seen once its orientation tag is honoured -- and one
  that already fits is kept at its own size. Sent with a crop (below), it is
  the rectangle the crop keeps, made to fit the same way.
- **One WebP**, lossy at 90 with its transparency kept, whatever it is of: a
  logo and its lettering on nothing, 1536 by 512, is about 10 KB, a
  photograph about 20 KB. Nothing is refused for its weight.

It is `banner.webp` in the same store, under the row's tenant,
the first of `banner`'s variants, and read by a method of its own, `HolderService/Banner`, asked by its own name:
**a role that names `HolderService/Portrait` shows no banner until it names
`HolderService/Banner` too**; `HolderService/*` has both, and everybody may
read and change their own, by the `self-service` role a tenant is made with.
**A tenant an earlier build made has that role as it was written then**,
without `ChangeBanner` and `Banner`: no migration adds them, since the role is
the tenant's own to narrow and nothing stored says whether one that has it so
meant it so. Until somebody widens it (`roster role widen`,
[permissions.md](usage/permissions.md)), nobody of that tenant changes or sees
their own banner. Over HTTP, on the same three listeners, at

```
GET /banners/{holder}?v={digest}
```

answered as a portrait is -- the chain, the access record, the `ETag`, `v` and
the cache, `HEAD` and 304, the policy -- as `image/webp`, `image/svg+xml`, or the `image/png` or
`image/jpeg` a build before #783 kept, as the method said. A console's build
may not have a `banners` of its own either. A banner
replaced or taken away is erased where it is written, as a picture is, and a
write refused lets go what it claimed; `ChangeBanner` touches neither the
portrait nor `profile.picture`, and neither `Portray` nor `Update` touches the
banner. Forgetting somebody clears it and erases its file with the portrait's.

**Each is kept so it can be cropped again** (#780). `portrait` and `banner`
are each a `payday.EditableImage` ([entity.md](entity.md)): the **original** roster was handed, the **crop** it
rendered of it, and the **variants** it rendered -- the portrait's two sizes,
the banner's one -- each a file and its width and height. The crop is what
roster rendered, so a page that offers to crop again starts where the
picture is. **The original is the file as it was handed over, less what is not
the image** (#783): nothing is decoded and encoded again to keep it, so no
detail goes and it is never heavier than what was sent. What is taken out is
what a camera, a phone or an editor writes about the picture:

| | kept | taken out |
| --- | --- | --- |
| JPEG | every segment a decoder reads; JFIF; the ICC profile; Adobe's colour marker | EXIF but its orientation, its thumbnail, XMP, IPTC, comments, every other application segment, anything after the end of the image |
| PNG | the critical chunks; transparency, gamma, chromaticities, sRGB, the ICC profile, colour signalling, significant bits, background, pixel dimensions, palette hints; an animation's frames | text of every kind, the time, EXIF but its orientation, any chunk not on the list, anything after `IEND` |
| GIF | every frame and its control block; the loop count; an ICC profile | comments, plain text, XMP and every other application block, anything after the trailer |
| WebP | the image, its alpha, the ICC profile, an animation's chunks | EXIF but its orientation, XMP, any chunk not on the list, anything after the file's own length |

**The orientation is kept, alone.** A phone held upright stores its photograph
on its side with a tag that says to turn it; where the tag says anything but
upright, the EXIF block is written again holding that one tag, 26 bytes of it,
so a crop made again later turns it as the first render did. A file that
cannot be walked to its end -- a segment past the end, no end of the image --
is not an image, and is refused as one. What a decoder passes over, this
passes over and does not keep: in a JPEG, bytes between two segments that
begin no marker, and `FF 00` outside a scan. A GIF that ends early, or meets
a block that is none, after at least one whole image is kept as far as its
last whole block, and nothing is added to it: no trailer, since a decoder and
a browser read its first frame without one. An animation cut off inside its
third frame keeps its first two, and a control block with no image after it
is not kept; one with no whole image is refused. It is `original.jpg`, `original.png`,
`original.gif` or `original.webp` in the same store, of the type it was sent
as, and its width and height on the row are the way up it is seen. What is
drawn is rendered from what is kept, not from what arrived, so the two are of
one image. An animated GIF is kept whole and drawn as its first frame; an
animated WebP is not read, as it was not. `Portrait` answers the portrait's
first variant at the small size and its last at the large; `Banner` the
banner's one.

**An SVG is a picture** (#783): a drawing, kept as one and never made into
pixels, since a browser draws it at whatever size it is given. What begins
with `<` (after a byte-order mark and space) and is none of the four rasters
by its first bytes is read as one, as a portrait, a banner, or a picture a
directory gave (`Fill`). An SVG is a document, and one opened by its address
runs what it holds in the origin that served it, so **what is kept is not the
file: it is what roster understood of it, written again** from fixed lists of
elements and attributes, every value escaped by roster. It is read as XML,
UTF-8, with XML's five entities and no others, and:

- **taken** where every element is a shape, text, paint, a clip, a mask, a
  marker or a filter, and every attribute one a picture is made of: the lists
  are `server/portrait/svglists.go`'s;
- **refused**, saying what and on which line, where it holds what runs
  (`script`, an `on…` attribute, CSS `expression(` or `javascript:`), what
  holds a page (`foreignObject`, anything of XHTML), a picture inside the
  picture (`image`, `feImage`), a link (`a`), what moves (`animate`, `set`,
  …), any other element or attribute off the lists, a reference to anything
  but something in the same file (an `href` that is not `#name`, a `url()` to
  anything but `#…`, `xml:base`, an `image-set()`), CSS that imports or
  escapes, an escape in any attribute (a browser reads one as CSS, where
  `u\72l(` is `url(`), a `DOCTYPE` that declares entities or any other
  declaration, a processing instruction, or what is not well-formed XML. The
  answer is `InvalidArgument`, one violation at `image` for each finding --
  `line 3: a <script> element, which runs`, or the finding alone where it is
  of the whole file -- up to eight, and a last one, `and 4 more`, where there
  were more; its message is those joined, and a finding says at most 200
  bytes, however long a name the file gave it;
- **left out without a word**, as a photograph's metadata is: comments,
  `metadata`, `title` and `desc` with what is in them, every element and
  attribute of an editor's own namespace (Inkscape's, Sodipodi's, RDF,
  Adobe's), `data-*`, `aria-*`, `role`, `tabindex`, a `DOCTYPE` with no
  declarations, the XML declaration, and the space between elements.

**It must say how large it is**: a `viewBox` of four numbers, or a `width` and
a `height` as plain numbers or in `px`. One that says neither -- a `width` of
`100%`, say -- is refused, `it does not say how large it is`. What is kept
says the box one way, a `viewBox` and a `width` and a `height` that are its
sides, so an `img` draws it at that size by default and a crop is fractions of
it. It is `original.svg`, `image/svg+xml`, its width and height on the row the
box's sides, each rounded to a whole number.

**Its crop is an outer `svg`.** A portrait's one variant, `portrait.svg`, and a
banner's, `banner.svg`, are SVGs too: the kept drawing inside an `svg` of
roster's whose box is what the crop keeps, turned as the crop says, with a
clip of roster's own around the drawing, so nothing the drawing's own style
says undoes the crop. Where the crop is the whole box unturned the variant is
the original, one file. A portrait's is the largest centred square, answered
at both sizes; a banner's is fitted to no box, since 1536 by 512 is a size in
pixels and an SVG has none. A crop of an SVG is refused only where it keeps
no rectangle -- not for less than a pixel, which a vector does not have -- and
a new crop of one kept reads the original again.

**What it costs.** At most 256 KiB handed over, 64 elements deep at most, and
at most 20,000 elements drawn once each `use` is followed to what it repeats;
more is refused, `it draws N shapes once its use elements are followed`, and
so is a `use` of itself or of nothing. It takes no turn to render: nothing is
decoded to pixels, and reading it is milliseconds. What a `url(#…)` repeats
-- a marker, a pattern, a filter -- is not counted, and is bounded by the
256 KiB and by being drawn over the pixels shown. Every answer of a picture's
route carries the policy above, the second lock on the same door: nothing a
picture holds runs, fetches or reaches the origin's cookies even so, and
`style-src 'unsafe-inline'` is there because a drawing's own sheet is how it is
coloured.

**What it does not give.** A raster of it, to an app that cannot draw an SVG:
an app that needs pixels reads a picture's type first ([apps.md](apps.md)).
And the same letters on every machine: text is drawn in the font the reader's
machine has, and one it lacks is drawn in another.

**What a build before #783 kept is answered as it is.** Its variants are JPEGs
over white (`portrait.jpg`) and a banner's PNG or JPEG (`banner.png`,
`banner.jpg`), and its original a PNG or a JPEG encoded again, upright in its
pixels; each is answered as the type the row says, and nothing is rewritten or
migrated. A new crop of such an original renders WebP from it and writes the
original back as it was. A file the row says is of any other type is not one
roster wrote: it is said at ERROR and answered `Internal`. Whatever it is, a
file of a picture is answered only within 2 MiB, which nothing roster writes
passes: an original is never heavier than what was sent, and the heaviest
variant there is -- noise, with noise for its transparency, at the banner's
size -- is 1.44 MB.

`Portray` and `ChangeBanner` each take a `crop` (a `payday.ImageCrop`: the
fraction cut from each edge, and a turn in degrees clockwise about what the
four keep; outside the image is transparent), and a
write goes one of four ways:

| `image` | `crop` | what is written |
| --- | --- | --- |
| sent | none, or all zero | the image, as above, and its original; a portrait's crop the centred square, or none where it is square, a banner's none |
| sent | sent | the same, of that crop; a portrait is the largest centred square of it, and the crop written is that square's |
| none | sent, even all zero | a new crop of the original the row has: read from the store and rendered again, the original written back as it was, the variants replaced |
| none | none | the picture taken away: an empty edit |

A crop that keeps no rectangle -- an edge cut by less than nothing, two that
meet, less than a pixel left -- is refused, `InvalidArgument`, at its field
(`crop.left`, `crop.right`, …), before anything is read. A new crop of a
picture with no original -- none, or an edit kept without one -- is
`FailedPrecondition`, `image: there is no original of it to crop: send the
image`; so is one whose original the store does not have, which is said at
WARN. Files go as they went: what the row referred to before the write and
does not after is erased once it is written -- an original a new crop keeps
is still referred to -- and a write refused lets go of what it claimed, which
is never the original the row had. `Fill` keeps a picture a directory gave
with its original, as `Portray` with no crop.

**Who reads the original.** The row says the original's digest, width and
height, and not its pixels; `HolderService/Original` answers them, naming
`picture` -- `HOLDER_PICTURE_PORTRAIT` or `HOLDER_PICTURE_BANNER`. It is asked
by its own name, as `Banner` is: a role that names `Portrait` and `Banner` is
not answered it, `HolderService/*` is, and everybody may read their own by
`self-service` -- a tenant made from this build on. **A tenant an earlier build
made has `self-service` without it**, as it had it without the banner's two,
and for the same reason no migration adds it:

```sh
roster --as admin role widen @newco/self-service '{"methods":["/roster.HolderService/Original"]}'
```

It is `NotFound`, `they have no original of it`, for somebody whose picture
has none, on the access record as any read of a person, and has no address
over HTTP. `roster holder original` asks it; `holder portray` and `holder
change-banner` take the crop as a field of their request.

**Where a page draws it.** The admin console and the user console draw a
holder's banner on their page, in the profile above its header, and the
account page draws a person's own in *you*, beside their picture; nothing else
does -- not a row of a list, not the badge, not the sign-in pages. It is read
as a picture is: by the route above at the row's digest on the consoles'
listeners, and by `HolderService/Banner` on a page with no listener of
roster's behind it (the sandbox, the account page). A caller who may not call
`Banner` is drawn none and asks for none. **A person's is drawn filled**:
across the width it is given, at most 160 CSS pixels high, cropped from its
middle. **An app's is drawn whole**, from the left, since it is the app's name
lettered with its mark: the consoles' page says so of a holder labelled
`roster.app` ([apps.md](apps.md)), and a page that has not read the labels
draws it filled. Whoever may call `ChangeBanner` is offered *add a banner*,
or *another* and *take it away*; the page sends the file as it was picked
where it is within 2048 pixels a side, so its transparency is kept, and one
larger drawn smaller with nothing under it, as a PNG, or over white as a JPEG
where that PNG is over 2 MiB -- as it sends a portrait. An SVG is sent as it
was picked, never drawn, and refused in the page where it is over 256 KiB.
Every page draws a picture, SVG or not, as an `img`, and none puts one into
its markup or opens one as a page.

**What a build before #780 kept is not carried.** A deployment's migration
writes no picture, erases no file and drops no column for it; on the owner's
word, no deployment had a picture:

- a `holder.portrait` an earlier build kept inline, before #692, reads as no
  picture;
- the two files of a portrait after it, `portrait_small` and
  `portrait_large`, are columns this build does not read, left in place, and
  the files stay in the store, referred to by nothing;
- a banner's one file, as `holder.banner` kept it before it was an edit,
  reads as no picture, and its file stays in the store, referred to by
  nothing.

Somebody whose picture an earlier build kept has none, and may choose one
again. A row a build before this one wrote a picture on, one since taken away
included, differs from its last line under `roster trail rows` until it is
accepted (`--accept`), and so does a row a build gone back to wrote.

**Going back.** A build from #692 up to this one, started on a database this
one migrated, takes `holder.portrait` for the column an earlier build kept
pictures in, empties it and drops it, so every picture chosen since is taken
away. A build before #692 keeps its own pictures in that column and leaves
what it finds there, and one it writes itself is its inline document, which
this build reads as no picture (the first bullet above). Either way, the way
back is the copy of both databases taken before the upgrade.

### A picture from the directory

To keep a picture or name up to date after sign-in, use
[profile providers](profile-providers.md). The setting below only fills
empty local fields.

A tenant may have a sign-in fill what its people's profiles lack: a display
name, and a picture, which roster keeps at the two sizes a screen draws
(`portrait`, [entity.md](entity.md); § *Pictures*). It is the **tenant's** setting,
`config.profile`, because tenants differ on it -- one wants nothing copied out of
its directory, one keeps its pictures in Entra, where Teams puts them, one
keeps them in Slack:

```yaml
  - kind: Tenant
    alias: contoso
    config:
      profile:
        fill: true                       # unset is no
        slack: env:CONTOSO_SLACK_TOKEN   # optional; see below
```

Or the checkbox in either console's tenant settings, for a tenant no file
declares. Only blanks, once: what a person or an administrator wrote stays,
nothing watches a source afterwards, and emptying a field is how somebody asks
for the source's again at their next sign-in. The front doors read the setting
at each sign-in through a provider and write with `HolderService.Fill`, which
their roles hold whatever a tenant says -- it writes only blanks and reads
nothing back.

Without `slack`, the source is the directory the person signed in through, and
what the connection needs for the picture depends on where that directory keeps
one:

| directory | where the picture is | what the connection needs |
| --- | --- | --- |
| Google | the token's `picture`, a URL anybody can fetch | `profile` among its scopes, which a Google sign-in asks for anyway. Nothing to consent to beyond the sign-in. The URL is kept as `profile.picture`, beside roster's copy |
| Entra | behind Microsoft Graph, where userinfo points | `User.Read` among its scopes, **consented for the whole directory first** (below). The URL is not kept, since no browser holds the token it needs |
| GitHub | the account's `avatar_url`, which the sign-in already read | nothing. github.com's is a URL anybody can fetch and is kept as `profile.picture`; GitHub Enterprise Server's is on its own host, so it is fetched with the token and the URL is not kept |
| anything else | the token's `picture`, else userinfo's | `profile`. A picture on the provider's own API host is fetched with the token, as Entra's is, and from inside the network only where `private_hosts` names that host (§ *Where a provider is asked*); one anywhere else only over https from an address on the internet, whatever was named -- so a directory inside the network that keeps pictures on another inside host gives none |

**What a picture may be, and what one costs.** An image handed to roster -- by a
front door here, or by a person setting their own (`HolderService.Portray`, which
needs no role) -- is JPEG, PNG, GIF or WebP, at most 2 MiB and at most 2048 pixels
a side. Its size is read from its header, and one larger is refused before any of
it is decoded: a front door then keeps the URL alone, where the directory gave one
a browser can fetch, and a page that takes a camera's photograph makes it smaller
before it sends it. roster's own do -- the admin console, the user console and the
account app draw a larger image to 2048 pixels on its longer side, the way up the
person sees it, and send that, with nothing under it, as a PNG. Rendering is the serving process's memory for as long as it
takes -- the image decoded whole -- and what a file weighs says little of that:
the largest image there is costs up to 94 MiB for half a second or so, as twenty-five
kibibytes of progressive JPEG, turned and cropped, its original kept and its
variants encoded as WebP (which is about 5 MiB of that, for the 512). So a process renders **two at once**, and a call
beyond those waits its turn for as long as the call lasts; one that ends waiting
is answered as a call that ran out of time is, and the next sign-in, or the next
try, sends the image again. About 190 MiB is the most pictures take of a process,
whoever sends what.

**Entra: the consent before the scope.** A scope added to a connection is asked
for at the next sign-in, and Entra asks each person for a permission the
directory has not consented to as a whole. Where its user consent is off, that
is *admin approval required*, and nobody signs in through that directory until
an administrator consents -- and with `password: false`, nobody signs in at all.
So, in this order:

1. The app registration's **API permissions**. Microsoft Graph `User.Read`
   (delegated) is there by default, since the portal adds it to every
   registration; **Grant admin consent** for the directory, and its status reads
   *Granted*. The button consents to everything in that list for everybody in
   the directory. `User.Read` is the signed-in person's own profile and photo,
   while they are signed in, and nobody else's. Adding the OpenID permissions
   `openid`, `profile` and `email` to the list first makes the sign-in itself
   ask nobody, somebody new included.
2. Then `scopes: [email, profile, User.Read]` on the connection.

`fill` with the scope still unchanged is safe either way: the name is filled,
and a picture Graph refuses is a warning in the log naming `User.Read`, with the
next sign-in trying again.

**From Slack, where people keep theirs.** A directory has whatever was typed
when the account was made; Slack has the photograph its owner chose. With
`slack`, the tenant is filled from its workspace and its directory is asked for
nothing: at a sign-in whose profile has a blank, the front door asks Slack who
it has under the address the person signed in with (`users.lookupByEmail`), and
fills the blank with their **real name** and the **picture they chose** --
Slack's placeholder is nobody's picture and is left out. A person with nothing
blank costs Slack nothing; somebody Slack does not have, or has deactivated, is
left as they were.

**Only by an address the directory says is verified** -- `email_verified`, or
Microsoft's `xms_edov` (§ *Any Microsoft account*). One it does not vouch for
is one the person typed, and looking them up by it would give them the name
and the photograph of whoever that address belongs to; such a sign-in is
filled with nothing, and the blanks wait for one that carries a checked
address. A tenant that signs in through Entra and fills from Slack therefore
needs `xms_edov` in its tokens.

`slack` is a reference, in a `Connection.secret_ref`'s words: where the
deployment keeps the token -- `env:NAME`, in the front door's environment --
and not the token. And it is **the deployment's to write**: what it names is
one of the deployment's secrets, which the front door sends to Slack, so roster
refuses a new one from a tenant's own administrator, who may keep it or take it
away. The file declaring the tenant is where it is written, or an operator at
the admin port. A connection's `secret_ref` is held to the same rule, and so is
moving the issuer of a connection that has one: a reference is the deployment
naming its own secret, and the issuer is where that secret is sent.

The token is a Slack app's, installed in that workspace with two bot scopes
and nothing else:

```yaml
# The app's manifest, at api.slack.com/apps -> Create New App -> From a manifest.
display_information:
  name: roster
oauth_config:
  scopes:
    bot: [users:read, users:read.email]
```

*Install to Workspace* hands over the *Bot User OAuth Token* (`xoxb-…`), which
goes in the front door's environment under the name `slack` names. It reads
everybody's profile in the workspace, address included, so it is kept like any
other secret; a token short of a scope is a warning at the sign-in naming the
one it lacks.

### Declared rows

Two things declare rows: this file, and the configuration that turns on one of
roster's own front doors -- `login provision` and the in-process account app
write the front door's holder, role, binding and nomination in every tenant with
a name, labelled `roster.declared: config: login` / `config: account`. A tenant
that is being destroyed is passed by, and said on stderr: nothing is written
into one that is gone. Either
way the row is read-only to everybody who reaches it through a port: a tenant
administrator, the user console, the admin console, a deployment key. Not
edited, not suspended, not erased, and not renamed: what applies the file finds
a row by the name the file says, and would make a second. A tenant is read-only
in what the file says of it, and the keys of its `config` the file leaves out
are its own (§ *Declaring the rows that are configuration*).

And the label is theirs alone to write. A request that carries
`roster.declared` is refused at every port, whoever sent it, so a row is
read-only because a file says it is and never because a caller said a file did.

**What the provisioners write that is not declared.** The rest of what they
write carries no label and is an operator's like any row: the control plane's
`provisioner` and its binding to `everything`, which applying a file makes; each
front door's holder on the control plane and the key minted on it, which a
restart replaces; and every row `roster scim provision` and `roster app install`
write, which are a command's, run once, and not a file's. The holder `roster app
install` makes carries `roster.app` instead, which says it is an app's to a
directory and makes nothing read-only ([apps.md](apps.md)). A provisioner that labels what it makes takes, of a
holder or a role of its name, only one carrying its label, and says a tenant it
skips; `scim provision`, which labels nothing, refuses a holder that holds
something or a role bound to others, and takes one that does not.

Turning one off is two steps, and neither is at a console:

1. Take it out of where it is declared -- the resource out of the file; the front
   door out of the configuration and its manifests (the init container
   included) -- and deploy.
2. Erase what is left, from a shell on the box: `roster ... erase` reading the
   database directly is the deployment's own work, which a declared row allows.

A declared **tenant** is the one that is not erased, since no tenant is: it is
closed at the box and then destroyed, and its file leaves it alone from the
close on -- [A tenant leaving](#a-tenant-leaving) has the steps.

And one field of a declared row is not the box's either: a declared tenant's
`alias`, which is what its file finds it by. `roster tenant patch` refuses to
change it while the row carries the label, because the next start would find
nobody of the old alias and make a second tenant. Take the tenant out of the
file and the label off the row first, rename it, and declare it again by the
new alias if a file is to own it.

### The CLI on the box is the deployment

`roster <entity> <verb>` with `--config` opens the databases itself and calls
the servers in the same process, with no wall and no gate -- there is no caller
to ask anything of, so there is no frame, and the trail names nobody for what it
writes (two exceptions: `resources apply` frames itself as `provisioner`, and
the lines `trail rows --accept` writes name the operator `--as` names, since an
acceptance is somebody's).
It is what a deployment does before anybody can sign in -- `init`, migrations,
`login provision` -- and the way out of a broken one.

It is not a door that can be locked from inside roster: whoever has a shell in
the pod has the database files and the configuration, keys included, and could
write the rows without the CLI. What guards it is who may open that shell
(`kubectl exec` on the namespace). Day-to-day work goes over the wire instead --
`client.addr` with your own credential (`roster sign-in` makes one for a
terminal) -- where the gate decides and the trail names you.

**What it writes reaches the apps that follow the stream**, as a call over the
wire does. A command is a process of its own that ends once it has answered, so
it publishes nothing itself -- the broker it would publish to is its own -- and
instead leaves every write in the outbox, in that write's own transaction. The
`serve` process drains the outbox wherever there is a broker, whatever
`watch.outbox` says, so `roster holder disable` reaches an app within a second
-- and with no `serve` running, when one next starts. `watch.drain_every` says
another interval beside `watch.outbox: true` alone: with no outbox it is
refused at start, so leave it out. `forget` and `restore`, which write past the servers, put the person
there themselves. With `watch.broker: none` there is no stream, and nothing is
queued. A row of the queue says which row was written, by what and by whom,
and nothing of what was written: a name written at the box waits there as an
identifier until a `serve` drains it.

**What it reads and writes of anybody is on the access record, naming you**
([below](#who-read-whose-data)). Say who you are with `--as`, an operator of the
control plane by alias -- the same person the admin console signs in, so a
reviewer finds your reads at the admin console and at the shell under one name.
It takes any holder of the control plane that is not stopped, an operator or
not (below):

```sh
roster --as admin holder get @newco/alice
roster --as admin control holder list
roster --as admin key list
```

- **Every entity command, `key list`, and every command that writes
  somebody's way in** (below), on a deployment with a control plane, is
  refused without it before anything is opened -- `restore` of a tenant as of a
  person -- and refused when it names nobody
  or a disabled operator. It is a flag only, never the file or the
  environment: those are everybody's who opens a shell on the box, and a name
  written there would be one person named for whoever ran the command.
- A row is written **before the answer is printed**, and a read whose row cannot
  be written is refused rather than shown. A row of a write is in the write's own
  transaction, as over the wire, so a write whose row cannot be written is not
  made.
- The row names the operator as `actor_id`, held by the control plane's tenant,
  and says where the call came from as `shell:<user>@<host>` -- the shell's user
  and host, which in a pod is the image's user and the pod's name. What the
  control tree reads is on the control plane's own record.
- It is your word and not a credential. Whoever holds a shell here holds the
  database and could read it with no command at all; the record is for the
  operator who reads through the command, and what it guarantees is that such a
  read of somebody's rows is never left out of it, nor recorded as nobody's --
  how somebody signs in among them (`holder signs-in`), which names the person
  and each account of theirs it printed. The one read the record leaves out on
  purpose is not made here: what somebody is told of themselves (`roster me`)
  is asked over the wire, by them, and leaves no row
  ([below](#who-read-whose-data)).
- What the call may do is unchanged: it carries no frame, so it is still the
  deployment's own work, under no rule about callers. `--as` is read by the
  record and by nothing else.
- It takes any holder of the control plane that is not stopped: an operator,
  and also a service `control key add` made, the provisioner or the Login App's
  holder. A deployment whose operators are all disabled has nobody else to
  name, and naming a service is its way back:
  `roster --as provisioner control holder enable @owner/admin`.
- A deployment with no control plane has no operators to name: its rows name
  nobody, from this shell, and `--as` is refused there.

`roster scim adopt` is asked too: it lists people, by address. The other
commands print no field anybody's row declares personal -- identifiers, keys,
secrets made for the occasion -- and those that write nobody's way in need no
`--as`. Given, it is looked up by
every command that opens the database, and a name that is nobody's, or
somebody's who is stopped, is refused before anything is written; so is any
name before `roster init` has made the control plane's tables, since nobody
can be named there yet. Then:

- **Kept**, by the commands that write somebody's way in or their standing:
  `key add`, `key revoke`, `control key add`, `vouch reset|set|unlock` and
  `control vouch reset|set|unlock|enrol|prove`, and `restore` of a person. Each write is
  a call at the shell by who `--as` names, and leaves the row of the access
  record that `roster --as … <entity> <verb>` of the same write leaves. Each
  is refused without it where there is a control plane, as above; where there
  is none, nobody can be named and they leave none.
- **Kept** by `trail accept`, as who accepted, where `--by` would have said it;
  `--by` stays for where `--as` is not given, and the two together are refused.
- **Checked, and kept nowhere**, by the rest: `init`, `hold`, `forget`,
  `restore` of a tenant, `trail`'s other commands, `app install|uninstall`,
  `resources apply` and the `provision` commands.
  None of them writes anybody's way in, or a row a person is named in.

`cli/recorded_test.go` holds every command that opens the database to one or
the other, and every read of a person's rows to a record or a reason.

**A watch at the box is refused under `watch.broker: memory`.** It would
subscribe to this process's own broker, which nothing the deployment does
publishes to, and after its first answer hear nothing on a stream that looks
open. Watch over the wire (`client.addr`), where the serving process answers and
records it; or name a broker every process hears (`postgres`), under which the
watch at the box hears the deployment and whoever it shows is on the record
before they are printed -- each once, the first time, however often the stream
shows them after ([below](#who-read-whose-data)). It does not follow the outbox: the serving process deletes what
it drains, so a command reading it would race the drain, and one draining it
would take the events from the subscribers they were for.

## Passwords, and what closes an account

```yaml
vouch:
  breached: /var/lib/roster/leaked.txt   # unset checks nothing
  keys: [one:<32 bytes, base64>]         # required before anybody enrols a factor
  lockout:
    failures: 10        # wrong answers in a row that close an account
    for: 15m
  password:
    min_length: 8
    no_reuse: 0         # former passwords refused; 0 keeps none
  badge:                # a station's badge and PIN, apart from a password
    pin:
      min_length: 4     # decimal digits; never fewer than 4, never more than 12
    lockout:
      failures: 5       # wrong PINs in a row that lock a badge
      for: 0s           # 0s, or unset: locked until somebody unlocks it
```

Those are the defaults, so a file that says nothing gets them, and all of them are
checked by roster and nowhere else because only roster sees a password. The
lockout counts on the credential row, so a wrong sign-in and a wrong *current*
password on a change count together, and a second factor's wrong answers count
against the first.

There is no composition rule -- an uppercase, a digit, a symbol -- on purpose: the
guidance that once asked for those (NIST 800-63B) now asks not to. A length and
the corpus below are what it recommends instead. And there is no *never lock*: an
account that cannot be locked can be guessed at forever, so a deployment that
wants that writes a number large enough to say so.

**The corpus** is SHA-1, uppercase hex, one per line, **sorted** -- the format the
well-known list is published in, and `sort -u` is enough to make one. A file
rather than a service, because the deployment this is most careful about has no
network at all; the lookup halves the file rather than loading it, so its size
costs nothing but disk. Named, it is a **refusal**: `Credential.Set` answers
`FailedPrecondition` and the person picks again. The order is verified at startup
rather than trusted, because an unsorted file answers *no* to things that are in
it -- the quiet direction in the one feature whose whole job is to say yes.

**`vouch.badge`** is a station's, and nothing about a password reads it
([usage/ways-in.md](usage/ways-in.md) § *A badge and a PIN, at a station*). A PIN
is four digits unless said, and a `min_length` under four or over twelve is
refused at start. Five wrong PINs lock a badge **until somebody unlocks it**
(`BadgeService/Unlock`): four digits are enough with the card in hand only while
guessing stops after a few tries, and a lock that lifts every quarter of an hour
is four hundred and eighty guesses a day at a found badge. A deployment that would
rather it lifted says how long, and the count starts again from none once it has.
A badge's PIN is sealed under `vouch.keys` as a seed is, so a deployment with no
key holds no badge.

**A deployment with stations has a row of the access record for every badge
that opened one**, under the tenant of whoever it opened for, naming the station:
a read of who somebody is, at every change of shift. It is the record that grows
fastest there, and `audit.by.access` is its window
([below](#who-read-whose-data)).

**`vouch.keys`** is what a second factor's seed is sealed under, and a deployment
with no key refuses to enrol rather than storing one in the clear. Each is
`name:base64`, a name given once (two of one name are refused at start), and in
`ROSTER_VOUCH_KEYS` the list is written in the flow form, `'["one:…"]'`. Every replica
holds the whole set, so order only decides which key new seeds are sealed with:
rotate in two phases, giving every replica the new key *second* first, and only
then moving it to the front.

A third thing is sealed under it: **a client secret a connection keeps**
(`secret_ref: roster:kept`, [entity.md](entity.md) § *Connection*), which a
tenant's administrator or a portal sends for the tenant's own provider. A
deployment with no key refuses to keep one, naming this setting, and a
reference of the deployment's (`env:`) needs none. Rotated, a kept secret opens
with the key that sealed it as long as that key is in the set. **A key taken
out, or lost, costs every secret sealed under it**: nobody signs in through
those connections, the front door's log says the secret was sealed with a key
this deployment no longer holds, and each secret is sent again -- by whoever
sent it, from their provider's console, where a new one may be made -- before
anybody does. Nothing seals a secret again under a newer key.

What to type -- `roster vouch reset|set|unlock`, and the same three RPCs from a
console -- is [usage/ways-in.md](usage/ways-in.md). An operator who has lost
their own console password is `roster --as admin control vouch reset @admin` from a
shell on the box; with one operator there is no other way back. Two rules run over all of
them, and they are the reason that page exists as well as this one: nobody hands
out a method they do not hold, and nobody writes a way into an account wider than
their own ([usage/permissions.md](usage/permissions.md),
`server/core/escalate.go`).

## Stopping somebody

Three facts an operator writes about a person, and three methods because a role is
a list of methods:

| | |
| --- | --- |
| `HolderService/Disable` | they are not to sign in, and their rows stay. A session, a tenant key and a delegation they already held all stop working |
| `HolderService/Enable` | the other direction, and a separate grant on purpose |
| `HolderService/Invalidate` | everything issued **before now** is void. No undo, and no time to give -- the server stamps it |

Neither is a lockout, which is temporary, automatic and belongs to a password, and
neither is `Erase`, which is deletion. Three things to know before handing them
out: **`Invalidate` does not touch an API key** (a key is named, listed and
revoked one at a time, because killing somebody's scripts silently under *sign out
everywhere* is an outage with nothing saying why); they **do not require a
version**, because a suspension that fails when somebody edits a profile is one
that editing a profile in a loop can prevent; and **nothing stops you suspending
an administrator**, which is a denial of service rather than an escalation and is
deliberately not covered by the escalation rules.

How an app in front hears about it is one stream, `SyncService.Watch`, and that is
the app's half: [login.md](login.md) § *Signing out reaches the issuer* and
`sync.proto`.

**A call is refused at once, and a stream left open within `stream.recheck`.** A
call carries its credential every time; a stream carries one once, when it
opens, and a `Watch` is then served until somebody hangs up. So every stream is
asked again, on a clock, what it was asked as it opened -- who this is, and
whether they may -- and one whose caller is now refused is ended, in the words
a stream cut for any reason is: *reconnect*.

```yaml
stream:
  recheck: 5m     # the default. How long somebody stopped may still be served by a stream they had open
```

Shorter is a few more reads for each open stream, and nothing else. There is no
value that leaves a stream unasked.

**A delegation somebody hands an app lives a day at most.** It is what an app's
page writes for a person with (`DelegationService/Issue`, [usage/ways-in.md](usage/ways-in.md)
§ *One somebody hands an app*), approved once rather than at every sign-in, so
its bound is the deployment's:

```yaml
delegation:
  life: 24h       # the default. No delegation handed to an app ends later than this from when it is made
```

A later end asked for is refused, saying this bound, and none takes it. It is
stopped sooner as every delegation of theirs is: a suspension, signing out
everywhere, an erasure, and the person ending it.

The account app reads the same key from the file it was started with, and
inside `roster serve` is handed the value the deployment read: it tells
somebody approving an app's delegation how long it lasts, and mints it to end
that long after their yes. A front door whose file says longer than roster's is
refused at the approval, and the person is told so.

A connection bound at the LDAP directory is held to the same rule by the
directory, which asks roster about whoever bound it every five minutes it
searches in. That number is the directory's own and this setting does not move
it ([ldap.md](ldap.md) § *How long a bind lasts*).

**A directory that provisions people suspends them too**, through verbs of its
own -- `HolderService/Deactivate` and `Activate` -- and it is the same suspension:
one `date_disabled`, refused everywhere `Disable` is. What differs is whose it is
(`Holder.directory_standing`). The directory lifts what it put there and nothing
else, since
restarting its provisioning says `active` for everybody in scope; an operator's
`Disable` or `Enable` makes a suspension theirs, and somebody the directory deleted
is an operator's to bring back ([scim.md](scim.md)). An erase it does not hear at
all: unassign somebody in the directory before erasing them here, or it can
neither find nor make them until they are forgotten -- or an administrator
erases the identity and the address they left -- and makes them again after.

**And it suspends only the people it speaks for**: those who sign in through the
connection it provisions through. Somebody who was here before it -- entered by
an operator, or signing in another way -- is matched by their address and is not
one of them until they are linked, so its suspension of them is refused.
`roster --as <operator> scim adopt --tenant …` lists who that is, and links them
once the list is believed ([scim.md](scim.md) § *What it does with a person*).

## A hook a deployment refuses a write by

roster's rules are roster's, and some of what they leave a deployment wants a
say in: which groups its people may leave, who may take whom out of one,
suspending somebody wider than oneself ([usage/rules.md](usage/rules.md) §
*What is not a rule, on purpose*). A **hook** is where it says so: a service the
deployment runs, which roster asks about each write it names once every rule of
roster's has let the write through, and which may refuse it. That is all it
can do. It cannot allow what roster refused, change a write or add one.

```yaml
hook:
  addr: hook.internal:9443       # the service asked; none is no hook
  ca: ${file:/etc/roster/hook-ca.pem}   # what its certificate is verified by
  timeout: 2s                    # unless said; at most 30s
  writes:                        # which writes it is asked about
    - /roster.GroupMembershipService/*
    - /roster.HolderService/Disable
  ways_in: false                 # unless said; true asks it about ways in too
```

`writes` are written as a role's methods are, where a `*` is a whole part, and a
write no pattern covers asks nobody. It is dialled over TLS, and its
certificate is verified against `ca` where one is named -- a PEM bundle, a value
of the file as a listener's `tls.client_ca` is, since a hook is usually behind
an authority of the deployment's own -- and against the system's roots where
none is. `insecure: true` dials it without TLS, as `ldap.insecure` dials
roster. No client certificate is presented. With no `hook:` nothing of this is
installed. Refused as the server starts, each by its key: an address with no
`writes`; `writes`, a timeout, `ca` or `insecure` with no address; a timeout
below none or past thirty seconds; `ca` beside `insecure`, a `ca` that cannot
be read, and one that holds no certificate; `ways_in` with no address; and a
pattern that covers no method roster serves, only reads, or a way in where
`ways_in` is not said -- `/roster.*/*` is taken as every write but those. How many questions wait on it at once is payday's
bound, thirty-two, and is not a setting.

An app that runs roster in its own process hands `cmd` the same thing in Go
rather than naming a service: `cmd.Config.Admission`, payday's
`admission.Policy` and the patterns it is asked about -- `embedded` exposes no
such setting, so an app that needs one still builds the server with `cmd`. Its
answers are told a caller in the same words a service's are.

**What it is told** is `proto/hook/v1/hook.proto`, package `roster.hook.v1`:
`HookService.Review(WriteReview) returns (WriteVerdict)`. It is asked inside the
write's transaction, before it commits, **once for each row the write
writes**, and always under the method the caller called: `Holder.Disable` asks
about the person it suspends and about each row it writes besides, every one as
`/roster.HolderService/Disable`, and never under the generated write
underneath. A review is that method; who is asking -- the kind and identifier
of the person or key, their tenant, whether they arrived by a session, a key
or a delegation and which, and whom they act for; the request as it was sent;
the entity and the row's identifier and tenant -- absent where roster could
not tell it, which `proto/hook/v1/hook.proto` says when, and never because a
row is in none; the row before and the row after, either absent where there is none; and the row's `labels` before and
after, lifted out. Nothing secret is in it: what the schema declares a secret
is cleared from the request and from both rows, and no credential of the
caller's is sent on.

**Of a `TenantService/Provision` it is asked once**, about the tenant's row,
with the caller as who is asking and `Provision`'s request as the request, and
not about the rows the template writes after it -- the `admin` and the roles
of every tenant, the connections, the names, the apps and the owner's accounts
-- which are the deployment's own work, as what a file of resources declares
is. A hook that limits how many tenants are made names `Provision` and counts
the tenants.

**Of a `TenantService/Install` it is asked nothing.** No row of it is the
caller's: what it writes is what the deployment's own document declares, and
the holder's record of a release is a label no port may write. So a pattern
that names `Install` alone is refused as the server starts -- *what it writes
is what the deployment's own document declares; a deployment that would not
have it made lists it on no key* -- and a wider one, `/roster.TenantService/*`
or `/roster.*/*`, leaves it out, as it leaves out a read.

**What it answers** is `refused` and `why`. A refusal undoes the whole write,
and its caller is told `PermissionDenied`, *refused by this deployment's hook:
"…"*, with its words cut to eighty bytes and quoted. It is on the access
record as any refusal is, by its code, and the hook's words are not kept
there: they are on the log, a warning with the method, the entity, the row and
the words. Nothing is on the
trail: nothing was written.

**When it does not answer** -- past its timeout or the caller's deadline,
whichever is sooner; nothing listening; an answer that is an error -- the
write is refused too, `Unavailable`, *this deployment's hook did not answer,
and nothing was written*, and the log has an error naming the method and the
entity and nothing of the request. A hook is never taken to have said *go on*
by saying nothing, so a hook that is down stops every write it names -- an
administrator's write about somebody else's way in among them, such as a badge
given to somebody (`BadgeService/Enrol`): a deployment that wants its hook
asked before one is written names it in `writes`, and while the hook is down
none is written and everybody still signs in.

**And only those.** A deployment whose hook is down is still one its people
get into: what the hook is not asked about -- a write no pattern covers, a
read, a sign-in where `ways_in` is not said, a wrong password counted -- is let
through before anything
waits on the hook, so it is not held up even while thirty-two writes the hook
is asked about wait on it, each until its deadline. A further write it is
asked about, with all thirty-two waiting, is refused at once, `Unavailable`,
*admission policy is busy*. That is on PostgreSQL. **SQLite takes one write at a
time**, so there a write waiting on its hook holds every other write, of any
kind, until the hook answers or the write's deadline passes: a deployment on
SQLite with a hook that is down signs people in a `hook.timeout` late.

**A way in asks it only where the file says so.** A way in is how somebody
gets in or stays in: signing in, proving a secret, spending a link, a
delegation or a session minted, a person setting or recovering their own
password, second factor or key, an address being proved, and what a sign-in
writes on a provider's word (`waysIn` in `cmd/hook.go` is the list, each with
why). A method that a person or a front door calls to get somebody in and an
administrator calls for somebody else is one: `CredentialService/Issue` is the
password a recovery link gives, `ApiKeyService/Issue` a person's own key, and
`IdentityService/Add` the account a first sign-in links. Without `ways_in`, a pattern naming one is refused at start, and a
wider one leaves them out, so that a hook that is down shuts nobody out. With
`ways_in: true` they are asked about as any write is: a hook that does not
answer then shuts out everybody who signs in that way, an administrator at a
console among them, and the box, which asks no hook, is where it is put right.
Making a person is not a way in: a
hook that covers `HolderService/Add` is asked about a person a first sign-in
makes where a tenant enrols them (`login.enrol: enrolling` or `domains`), so while such a
hook is down nobody new is made, and everybody who exists still signs in. Nor
is it asked about a read; about
the control plane's own rows; about what roster writes for itself -- a sweep, a
session, what a file of `resources` declares, `init`; or about a command at a
shell on the box, which has no caller.

A hook in Go, which refuses any write of a row that was labelled `frozen`
(`examples/hook`, built and run by its tests):

```go
type hook struct {
	rstr.UnimplementedHookServiceServer
}

// Review refuses a write of a row that was frozen, and lets every other be.
func (hook) Review(ctx context.Context, r *rstr.WriteReview) (*rstr.WriteVerdict, error) {
	if r.GetLabelsBefore()["frozen"] == "true" {
		return rstr.WriteVerdict_builder{
			Refused: true,
			Why:     "this row is frozen; the people team takes the label off",
		}.Build(), nil
	}

	return &rstr.WriteVerdict{}, nil
}
```

## The audit trail

**Forever, until you say otherwise.** That is the default and it is deliberate: a
version upgrade is not the right thing to decide how long a deployment's evidence
lasts. It is also the one table that never stops growing -- every write is a row,
and unlike a session there is nothing stale to collect; a trail row is not
expired, it is old.

The mechanism is payday's (`trail`, `config.AuditConfig`), because the `Audit`
entity is payday's and every app on it has the same problem. What is roster's is
the values.

```yaml
audit:
  profile: pipa                  # a starting point, with its arithmetic
  archive: /var/lib/roster/audit # where a row goes when it leaves
  checkpoints:
    key: /run/secrets/roster-checkpoints.pem  # what signs the archive's account; required with an archive
    witnesses: ["log:", "store:/var/lib/roster-witness"]  # who hears each checkpoint outside both
  every: 24h                     # how often the policy is applied
  by:
    holder:
      profile: gdpr              # a holder may be a person, so this is the strict one
    host:
      profile: forever           # a hostname is not personal data
```

`retain` is operational -- what the admin console can show, what a query costs, how big
the disk is. `destroy` is the obligation, normally years the longer of the two.
Between them the row lives in `archive`: a store in that directory with a namespace
per tenant, a gzipped chunk per kind and month, and a namespace of its own for rows two
tenants may both read.

**A row can outlive `destroy` by up to a month.** Destroying is by chunk, and a
chunk goes when the newest row in it is past `destroy`. A chunk holds rows of
one month, and a month that can receive no more is folded into one chunk for
each kind and tenant -- so a row written on the first is destroyed with the
rows written on the last. An obligation to have destroyed something by a day
is met by a `destroy` a month shorter.

`by:` is why it is two clocks *per kind* rather than two clocks: what was done to a
person has to stop existing eventually, and an operating record of what a machine
did usually has the opposite requirement, so one clock over the table forces the
shorter of the two onto everything. The kinds are the names the schema registered;
`roster trail prune --kind nonsense --older-than 1h --dry-run` lists them. (With
no window `prune` is a pass of what `audit:` says, of every kind, and refuses a
`--kind`.)

A kind's block is **the whole of that kind's window**: `profile`, `retain`,
`destroy` and `discard` written there are read in place of the deployment's, and
nothing of the deployment's is taken for what the block leaves out.
`profile: forever` is how a block says a kind is kept for good. What a block may
say besides is not about how long. `content:` is how much of a write to that kind
a line of the trail keeps -- `fields`, which fields were written; `patch`, what
each was set to, which is the default; `value`, the row the write left as well --
over `audit.content`, which says it for every kind. `min:` is that kind's floor.
A block that says only those keeps the deployment's window:

```yaml
audit:
  retain: 2160h
  archive: /var/lib/roster/audit
  checkpoints:
    key: /run/secrets/roster-checkpoints.pem
  by:
    host:
      content: value             # what a hostname's row was left as, on every write; the window is the deployment's
```

```sh
roster trail profiles
```

```
forever          retain=forever  destroy=forever  kept, on purpose: an operating record of what a machine did is not personal data and usually has the opposite requirement
gdpr             retain=2160h0m0s destroy=17520h0m0s GDPR names no figure -- Article 5(1)(e) asks for a stated limit rather than a particular one, and two years is a convention rather than a citation. Argue with it
hipaa            retain=2160h0m0s destroy=52560h0m0s HIPAA 45 CFR 164.316(b)(2)(i): documentation retained six years
pci              retain=2160h0m0s destroy=8760h0m0s PCI-DSS 10.5.1: one year of audit history, the last three months immediately available
pipa             retain=2160h0m0s destroy=8760h0m0s 개인정보의 안전성 확보조치 기준: access records kept at least one year
pipa-sensitive   retain=2160h0m0s destroy=17520h0m0s 개인정보의 안전성 확보조치 기준: two years for unique identifiers, sensitive data, or a larger processor
sox              retain=2160h0m0s destroy=61320h0m0s SOX, via 17 CFR 210.2-06: audit records retained seven years

A starting point and not a guarantee: what a deployment must keep depends on what it processes and for whom.
```

`61320h` is unreadable; *seven years, because 17 CFR 210.2-06 says seven years* is
a thing a reviewer can disagree with, and that is all a profile is for. It is **a
starting point and not a compliance guarantee** -- what a deployment is obliged to
keep depends on what it processes, for whom, and where, none of which roster knows.
Anything written beside a profile wins.

**A window with nowhere to put what leaves it is refused**, at startup:

```
audit.retain names a window and audit.archive names nowhere to put what
leaves it; set audit.archive, or audit.discard: true to say the rows are
meant to go
```

Because that configuration *works*: the sweep runs, the table stops growing, every
graph an operator watches improves, and what it is doing is destroying the trail.

**And so is a block that cannot be meant.** Each of these started, ran, and did
something other than what its file says, with nothing anywhere to say so:

| what the file says | what came of it | what to write |
| --- | --- | --- |
| `discard: true` beside `digest.key` -- the deployment's, or a kind's other than `access` | a pass that discards a line carries its digest nowhere, so `trail rows` found every row nobody had written since its window `not-on-trail` | `archive` and `destroy` in place of `discard`, or no digest key |
| `destroy` with no `retain`, the deployment's or a kind's | nothing left the database, while the policy read *destroyed after …*; only what was in the archive already was destroyed | `retain` beside it |
| a `store:` witness in a directory inside `archive` | whoever takes the archive takes its witness with it | a directory of its own, or `log:` |
| `discard: true` with no `retain`, the deployment's or a kind's | no row ever left | `retain`, or no `discard` |
| a kind's block with nothing in it | the kind was kept for ever while the rest left | the kind's window, floor or content, or no block |
| `every` with no window anywhere, no `archive` and no `digest.key` | no pass ran | a window, or no `every` |
| `checkpoints.hear_within` with no witness | nothing read it | a witness, or no `hear_within` |
| a `retain`, `destroy`, `every`, `hear_within` or floor that is less than no time | read as not written: for ever, a day, twice `every`, no floor | how long |
| a block under `by:` for `audit`, `outbox`, `archived`, `owed`, `row-seal` or `store-mark` | nothing: no line of the trail is about a row of the trail's own tables | no block |

The first three are two things that cannot both be meant, and the rest are
settings nothing reads. `serve` and every command that opens the database
refuse each, before anything is opened, in a sentence that names the key and
says what to write.

Three that look the same are read, and are left. `checkpoints.key`, `.dir` and
`.trust` with no `archive` are what the archive of a `prune --archive` is signed and
checkpointed by, for a deployment that names none. `min` is what the
deployment's own windows are held to at start -- a window under its floor is
refused -- though a tenant of roster's answers no window for a floor to raise.
And `every` with no window is still twice how long a witness may go without
hearing the newest checkpoint, where one is named and `hear_within` is not.

Nothing sweeps the **control plane's** trail. It is the record of the deployment's
own operations, it grows by the key and by an operator's session rather than by
the request -- a line when one signs in and when they sign out, and a few an hour
while their console is in use -- and it is the last thing anybody wants a clock
deleting from.

**With `archive` or `digest.key` and no window**, the trail's pass runs all the
same, at start and then every `every`: it moves and destroys nothing for its
age, pays the erasures owed, and with an archive checks it against its account,
folds a month's chunks into one and takes a checkpoint. `roster trail prune`
with no window is that pass there.

**A line names who did it, and through whom.** `actor_id` and `actor_tenant_id`
are who the call was answered as. Where it came through a delegation (`roster-as`)
that is the person, and three more columns say the rest: `caller_id` and
`caller_tenant_id` the holder whose key presented it -- the app a person handed
one to, or a front door, which on a deployment key narrowed with `roster-at` is
the holder that tenant nominated for it -- and `presence` which delegation,
`roster-as:<its id>`. A deployment key presenting one as itself is named by the
key's own row, in no tenant (`caller_tenant_id` the nil identifier). A call made
with no delegation leaves the three NULL. What was answered is the person's: the
caller is recorded and not asked, since the delegation is what it may do for
them.

**A line is under the verb its caller asked for, and what the deployment writes
of itself is under a name of its own.** When a key was last used
(`ApiKey.date_used`) is written as the key is read, at most once an hour for a
key, on the trail of the plane the key is a row of -- the control plane's for a
deployment key. That line is `roster.apikey.use`, about the key and by nobody. It
was filed under the verb of whatever call the key had been presented for, so the
trail read for who called `HolderService/Add` answered keys beside the people.

**Nor does anything check it.** The control plane is handed what the trail keeps
of each kind's writes (`content:`) and nothing else of `audit:`, so its lines keep
no digest, and `trail rows` and `trail verify` read the data plane's database and
the data plane's archive. A row changed in the control plane's database by hand
-- an operator stopped there, say -- with every line of that plane's trail
removed is found by neither, and `roster control` has no `trail` beneath it.
What guards those rows is who may write that database.

```sh
roster trail prune                                # apply the policy now, per kind
roster trail prune --dry-run                      # what that pass would take, and nothing is changed
roster trail prune --older-than 2160h --dry-run   # a window of your own: how many
roster trail read --archive /var/lib/roster/audit # read an archive back
roster trail purge --older-than 61320h --dry-run  # which chunks would go
roster trail verify --full                        # the archive against the database's account of it, and the digest of what it found
roster trail accept --of sha256:… --full --why "a pass the 10-21 crash stopped"  # once somebody has looked at that
roster trail rows                                 # the live rows against what the trail says they were left as, and its digest
roster --as admin trail rows --accept --of sha256:… --why "the 10-20 migration set them"  # once somebody has looked at each
roster trail owed                                 # the erasures owed and not paid yet: how many, since when, and what a legal hold keeps
```

`prune` with no window applies **the deployment's own policy**, which is what
somebody putting it in cron means; `--older-than` makes it a manual act instead,
and a manual window does not consult `by:`, so `--older-than 1ns` with no `--kind`
reaches the kinds the policy keeps forever. `--before` is the same window as an
instant, and one that has not come yet is refused as `--older-than 0` is: a
window of nothing is everything.

**A dry run changes nothing, on either road.** With a window it counts the rows
older than it, and says where the same line without `--dry-run` would put them.
With none it says what the pass would take: for each kind the policy names and
for everything else, how many rows are past the window and whether they would
go to the archive or nowhere; each chunk of the archive that would be
destroyed; and how many erasures owed it would pay. `--kind`, `--archive` and
`--discard` are read with a window of your own and no other way, so a `prune`
with no window that is given one is refused by the flag's name, where it used
to pass it over and apply the policy.

**A command at the box says what it did, on stderr.** The pass is written for
`serve`'s clock: it logs what it did and what it could not, and goes on, so that
a database that blinked is tried again a day later. `prune` with no window runs
the same pass, and prints the policy and then every line the pass logs -- how
many rows of which kind and tenant moved or were discarded, what the archive
lost at the end of its window, the checkpoint it ended in:

```
time=2026-10-22T03:12:09Z level=INFO msg="trail: the retention window" kind=* tenant=019ff2ab-… before=2026-07-24T03:12:09Z moved=1204 discarded=0
time=2026-10-22T03:12:09Z level=INFO msg="trail: a checkpoint" k=41 blobs=96
```

A line that carries an `err` is something the pass set out to do and could not
-- an archive that cannot be written, a witness that did not hear -- and
`prune` **exits non-zero** when there was one, saying how many and the first.
It used to print the policy and exit 0 whatever came of the pass, since a
command builds no logger and the lines went nowhere. Nothing leaves the
database that was not written first, so a pass that failed is run again once
what it names is mended -- and see `unkept`, under
[Who heard the newest checkpoint](#who-heard-the-newest-checkpoint), for what
one such pass leaves the next verification to find. The other `trail`
commands print what their work logs in the same way -- a chunk the account
does not have that a `purge` or a check of the rows passed over, a witness
that did not answer a `verify` -- and fail for what they fail for already.
These lines are stderr's whatever `otel:` says: a schedule that runs them
keeps what the job printed.

`prune` writes each chunk whole **before** it
deletes anything, and deletes the rows that are in the chunk rather than re-running
the query -- so the one failure it can leave is rows in both places, which is the
direction to fail in. Nothing takes a lock, so `read` reads the archive as a whole
(`--archive`, or the files named on the command line) and a row two runs both archived is
dropped by whichever read sees both. `read` opens no database, which is the point
of keeping the archive. Each line it prints is when, what, about which row and by
whom, and a `-` in the last column is a line by nobody: a sweep's, or a command's
at the box ([above](#the-cli-on-the-box-is-the-deployment)). `purge` destroys by
chunk and never by row, and there is nothing after it.

**The database keeps an account of what the archive holds**, written before every
change to it, and what a pass and `purge` destroy is decided by that account: by
the month it recorded for a chunk rather than the labels on the chunk, and never a
chunk it does not account for, which is left where it is and logged. So `purge`
opens the database, where `read` still does not -- and `read` checks nothing, which
is what `verify` is for. It compares the archive with the account and with the
latest checkpoint, `--full` reads every chunk whole, and it fails when it found
something, which makes it the one to schedule. What it finds is a reason to look;
`accept` is somebody who has, saying the archive is right -- a chunk restored from
a backup, a pass a crash stopped. Every pass ends with a checkpoint of the
account: keep them apart from the archive, `audit.checkpoints.dir` on a disk that
refuses deletion.

**What `verify` proves, and what it cannot.** It proves that the archive holds
the chunks the database's account says it holds, under the labels the account
recorded, and with `--full` that each chunk's bytes are the ones it is named by;
that every row of the account and every checkpoint is signed by a key the
deployment trusts; and that the checkpoints follow one another up to the newest
a witness heard. That is the archive and its account, and nothing else. It reads
no line of the trail that is still in the database, which is all of them until
a window has moved some, nor a row of the access record there; and it reads no
live row, which is `trail rows`. A deployment that names no archive has no
account and no checkpoint -- there is nothing for a witness to hear -- and
`verify` is refused there (`--archive: which directory`): what stands for that
deployment's trail is `trail rows` alone.

**An acceptance is of what was looked at** (payday#115). `verify` prints, on
stderr, the digest of what it found and the latest acceptances the checkpoints
keep, newest first:

```
digest sha256:…
accepted at checkpoint 41, 2026-10-21T03:12:09Z, by ops@bastion: a pass the 10-21 crash stopped (unaccounted 2)
```

`accept` takes that digest back, `--of`, and verifies again -- `--full` when the
one looked at was -- and is refused when that finds anything else: a finding
that turned up after somebody looked is not taken in beside the ones they
did. Run `verify` again, look at what it finds now, and accept its digest. Who
accepts is the operator `--as` names and the shell they are at, as `trail rows
--accept` says it; where `--as` is not given it is `--by`, the user and host of
the shell when that does not say either, and the two together are refused.
`--why` is required. Both are kept where the archive's own word is: in the
checkpoint the acceptance ends in, which every checkpoint after it names, so
that what was accepted is held to the key as the archive is, and in a receipt
of its own (`accept`). An acceptance nobody can explain later is a finding
hidden, so it says who, why and of what.

**An archive is kept with a key** that signs its account and its checkpoints
(payday#115): `audit.checkpoints.key`, a file or the PEM document itself in
`ROSTER_AUDIT_CHECKPOINTS_KEY`. `serve` and every `trail` command refuse an
`audit.archive` without one, and the refusal says how to make one:

```sh
openssl genpkey -algorithm ed25519 -out checkpoints.pem   # mounted as a secret, apart from the database's and the archive's credentials
```

There is no key everybody knows to fall back on: one would sign forgeries for
anybody the day it reached a deployment. For a deployment being tried, `roster init`
gives a configuration that names an archive and no key one of its own,
`<archive>-checkpoints.pem` beside the archive, and prints where; name it before
`serve`. `.gitignore` keeps it out of a commit, since a key that signs is never
committed.

The same key signs **every row of the account** as it is written, and each
checkpoint names the one before it (lesomnus/payday#58), so a row changed
after the latest checkpoint is found too. Every act ends in a checkpoint of its
own, and while the rows do not add up to the latest one nothing is checkpointed:
every act still does what it does and then fails at the checkpoint after it, and
says so, until `accept` (payday#66). `verify` is clean as soon as `accept` is
done.

**The live rows can be checked too** (payday#102). With `audit.digest.key`, every
row of the trail keeps a keyed digest of the row its write left, bound to the
row of the trail that keeps it (payday#115). The key is a file of `openssl rand
-base64 32` mounted as a secret, or `base64:` and the key in
`ROSTER_AUDIT_DIGEST_KEY`, and keys rotated out go in `audit.digest.previous`.
Give an old key there as a **file**, wherever the configuration may be printed:
`roster config` redacts `audit.digest.key` and prints `audit.digest.previous` as
written, so one written `base64:` is the key in clear.

`trail rows` digests every row again -- live, or erased and not yet forgotten --
and compares it with the newest row of the trail about it: in the database, or
in the archive once `prune` has moved it there, read through the archive's
account as `read` reads it. Then it goes the other way, over everything the
trail is about that is no row. It fails on any finding, and prints each:

- **differs**: a row somebody changed in the database past the servers, or
  brought back from an erase;
- **forged**: a row whose newest line of the trail keeps a digest that is not
  that line's -- copied onto it from another, or not one roster made;
- **no-digest**: a row whose newest line keeps none, though it was written
  after digests began;
- **not-on-trail**: a row nothing on the trail is about -- one somebody added in
  the database past the servers;
- **key-not-held**: a row digested under a key `trail rows` was not given, and
  `unheld-key` names the key;
- **missing**: a row the trail says is there and is not -- one somebody removed
  in the database past the servers.

A check run with a key other than the one `serve` writes with, or against a
deployment that writes with none, finds every row, rather than passing. Two
things it may count instead, and only because the deployment says so beside
the key:

- **`audit.digest.since`** is when the deployment began keeping digests, RFC
  3339 or a date (`ROSTER_AUDIT_DIGEST_SINCE`). A row of the trail written before
  it with no digest is counted as from before, not found. A deployment that had
  a key from its first write leaves it out. One that was given its key later
  sets it to when -- the earliest row of the trail that keeps a digest is no
  later, and a since later than that is refused by the check -- and takes it
  out once those rows are accepted, since a row made to look as old as that is
  counted with them.
- **`audit.digest.retired`** is the fingerprints of keys let go, as
  `unheld-key` prints them: what was digested under one is counted, not found.

**What a check covers is every field** (payday#115). The digest covers every
field but the ones declared personal -- a credential's verifier and a sign-in
binding among them: a keyed MAC of a secret is no copy of it, and no way to test
a guess at it without the key. A line of the trail is copied to the archive and
kept for years, past the row and past the person, so it keeps no MAC of what
is personal; that is **the row's seal**, a MAC of the whole row kept beside it
in the database alone (`rowseal`), for exactly as long as the row: written in
the transaction of every write that leaves it, removed with it, and never on the
trail or in the archive. Its key is derived from `audit.digest.key`, so there
is nothing more to configure or rotate. A personal field changed past the
servers **differs**, and so does a row whose seal was taken off; a seal put back
from an earlier write is **forged**. A person forgotten leaves a seal that says
so and nothing of what they were, and the check counts the row as **forgotten**
and vouches for what its digest covers, until the next write seals it again.

**What `rows` proves, and what it cannot.** It proves one thing of each row:
that the row is as the newest line of the trail about it says the last write
left it. A digest binds the row to that line's identifier, its moment and its
action, and to nothing else the line says; and of the lines about a row only
the newest is read. So *all match* is said of the rows, and not of the trail.
Each of these was made in a database by hand, and both `rows` and `verify`
answered that nothing was wrong:

- a line's `actor_id`, `actor_tenant_id`, `tenant_id` or `patch` rewritten --
  who did it, whose trail it is read in, and what it set -- the newest line's
  among them;
- any line but the newest about its row rewritten, or removed;
- a line added with a moment in the past;
- the newest lines about a row removed and the row put back as the line before
  them left it, its seal with it: a write undone with its record. A `store:`
  witness was named, and hears nothing of this, since what a witness hears is
  the archive's checkpoints.

What `rows` does find of a line is what the list of findings above says: the
newest line's action or moment changed, its digest taken off or copied in, or
the newest line removed while the row stays as it left it. A line that a pass has moved to
the archive is in a chunk named by its bytes, which `verify --full` reads; a
line still in the database is as whoever can write the database left it.

Nor does it read everything. The access record is read by neither check: rows
of it removed, or rewritten, are found by nothing. The control plane's rows
are not read (above, *Nor does anything check it*). And it has a line, `not checked:`,
for a kind declared off the trail, which never prints, because roster declares
none: what is not read is said here and not by the command.

A destruction **by hand** carries nothing forward, where a pass does (below):
`prune --older-than … --discard` and `purge` take the newest lines about rows
that are still there, and each such row is `not-on-trail` at the next check
until it is accepted.

What roster itself writes or removes past its servers is on the trail as
that act, so it is no finding: a tenant destroyed and what went with it, a
person forgotten and their rows, a person brought back, a name taken from the
tenant that held it, a session made, used and ended at roster's own door, and
what the sweeps collect -- a session, an attempt, a link, a delegation or a
claim past its expiry, a consent past its keep. A line that says a row went is
filed under the tenant the row was of, as the lines about the row were: a
tenant's own reader of its trail is answered what was collected or destroyed of
theirs, and a hold on that tenant keeps the line. It names nobody where a sweep
or a command at the box removed the row, since neither is a holder; the act it
is recorded as says which. A session made before #280 is the one that is a
finding: its identifier says no kind, so the check prints `not-on-trail unknown
<id>` for it and `--accept` accepts no row of it, and there is nothing to do
but wait -- it is gone when its twelve hours are over and the sweep has passed.

Before a pass destroys, out of the archive, the newest row of the trail
about a row that is still there, it carries that row's digest forward, so a row
nobody wrote since its window is still checked. A row of the trail a pass
*discards* from the database is carried nowhere, which is why a `discard` beside
`audit.digest.key` is refused at start (above).

What a command at the box writes is called on the trail what the same act is
called over the wire, on every line of it, so one name finds every reset
however it was made: `vouch reset` and `control vouch reset` are
`/roster.CredentialService/Issue`, `vouch set` `/Set` and `vouch unlock`
`/Unlock`; `key add` and `control key add` mint as
`/roster.ApiKeyService/Issue` (and a holder `control key add` makes is a
`/roster.HolderService/Add`); `key revoke` is `/roster.ApiKeyService/Erase`.
What has no RPC has a name of roster's own, written in `action` where an RPC's
name is. These are all of them, and the row each line is about is the one its
`object_id` names:

| the name | what writes it | what the line is about (`object_id`) |
| --- | --- | --- |
| `roster.alias.free` | `roster forget`, and the sweep once `tenant.alias_hold` is past: a destroyed tenant's alias freed, or ahead of the hold with `roster forget --reuse` | the tenant |
| `roster.apikey.use` | a call made with a key, at most once an hour a key | the API key: its last use, by nobody |
| `roster.consent.destroy` | the consents' sweep: a consent of somebody erased, once `consent.keep` is past | the consent |
| `roster.continuation.expire` | the sweep of a sign-in's attempts, of one past `date_expired` | the continuation |
| `roster.delegation.expire` | the delegations' sweep, of one past `date_expired` | the delegation |
| `roster.hold.lift` | `roster hold lift` | the tenant |
| `roster.hold.place` | `roster hold place` | the tenant |
| `roster.holder.forget` | `roster forget`, and the sweep once `holder.forget_after` is past: somebody erased, forgotten | the person, and a line for each row that went with them |
| `roster.holder.restore` | `roster restore`: somebody erased, brought back | the person |
| `roster.host.release` | a proof of a name another tenant holds (`HostService/Add`), which takes it from them | the host that held it, on its own tenant's trail |
| `roster.hostproof.expire` | the claims' sweep, of a claim to a name past `date_expired` | the host proof (`HostProof`) |
| `roster.link.expire` | the sweep of links, of one past `date_expired` | the link |
| `roster.session.end` | a sign-out at roster's own door | the session |
| `roster.session.expire` | the sessions' sweep | the session |
| `roster.session.mint` | a sign-in at roster's own door | the session |
| `roster.session.revoke` | an administrator ends one holder session | the session |
| `roster.session.use` | a call that moved a session's idle clock, at most once in half an idle window | the session |
| `roster.tenant.destroy` | `roster forget @tenant`, and the sweep once `tenant.restore_within` is past: a closed tenant destroyed | the tenant, and a line for each row that went with it |
| `roster.trail.rows.accept` | `roster trail rows --accept` | each row accepted, of whatever kind |

Lines a build before #780 wrote at a migration, which no build writes now:
`roster.migrate.portrait`, a picture carried from the row into the store,
or one taken away written as none, about the person;
`roster.migrate.role`, a role that named `HolderService/Get` or `/List`
given `HolderService/Portrait`, about the role; and
`roster.migrate.forgotten`, somebody forgotten whose row still referred to
a picture, its fields cleared, about the person.

`TestTheTrailsOwnNamesAreTheManualsTable` holds the table to the names the code
declares, both ways.

A row a migration rewrote is a finding until somebody has looked. `trail rows`
prints, on stderr, the digest of what it found, and `--accept --of <that digest>
--why` checks again and puts what it found on the trail as accepted, one row
each -- gone ones as gone -- and is refused when the check now finds anything
else: a row somebody changed after the check that was looked at is not accepted
with the ones that were (payday#115). Each row is on the trail as the act it is
(`roster.trail.rows.accept`). A
forged row and a key not given are not accepted: look at the row of the trail,
or give the key.

**Who accepted, and why.** Who is the operator `--as` names, and the shell they
are at -- `roster --as admin trail rows --accept …` -- or the shell alone when
`--as` is not given; there is no `--by` as `trail accept` has. Each line the
acceptance writes names that operator as its actor, so the trail says who
accepted each row. A row that is gone is filed under no tenant where `--as`
names an operator, and otherwise under the tenant of the newest line about it.
The why is **not** on the trail: a line has nowhere to keep one. It is said on stderr with who and the digest, in the command's last two
lines, and nowhere else:

```
time=2026-10-22T03:12:09Z level=INFO msg="trail: rows accepted as they are" by="admin (ops@bastion)" of=sha256:… why="the 10-20 migration set them" rows=12 gone=0 sealed=0
accepted 12 row(s) and 0 gone, and sealed 0 from before seals, by admin (ops@bastion); the trail says they are what they are now
```

Keep what the command printed where an acceptance has to be explained later.
An acceptance of the archive is different: `trail accept` keeps who and why in
the checkpoint it ends in.

**A row whose newest write sealed nothing** -- written before its kind
declared the field personal -- is counted **from before seals**: no finding,
since nothing can be said of what it was, and nothing vouches for its personal
fields either. `trail rows` says how many, every run, and an acceptance of that
check is what seals them -- run when it found nothing else, since rows from
before seals are no finding:

```sh
roster trail rows                                                   # `12 row(s) from before seals: ...`, and its digest
roster trail rows --accept --of sha256:… --why "sealing what was written before the field was personal"
roster trail rows                                                   # no rows from before seals
```

Each is on the trail as the act it is, and the acceptance is of what was looked
at, as every one is: the digest names the rows it seals, and a row changed
after the check is refused with it. Until it runs, a personal field changed
past the servers in one of those rows is not found.

**A database restored from a backup** older than the latest checkpoint has
numbered fewer checkpoints than the store keeps: `verify` finds it `behind`
(and `unaccounted`, the chunks written since the backup), and nothing is
checkpointed either. Its own latest checkpoints are from before the backup, so
a chunk taken away since would look like one the backup never had -- and so
would one somebody took away and then hid by rolling the database back. So a
database behind the store is also checked against the newest checkpoint the
deployment vouches for: each chunk that one says the archive held, and it holds
no more and the database has no row of, is `lost`. Look at every `lost` and
every `missing` before accepting: the restore accounts for what was written
since the backup, and a chunk gone since is either one a pass destroyed at the
end of its window, which the deployment's log says, or one somebody took.

Once somebody has looked, `accept` takes it on only as the restore it is:
`--restored` names the checkpoint the backup holds, which is the number `behind`
says the database has numbered (0 for a backup from before the first), and an
acceptance with none, with another number, or of a database that is not behind
is refused. Its checkpoint is numbered after the store's newest and names it as
the one before, so the checkpoints from after the backup stay what the archive
held (payday#70).

```sh
roster trail verify --full   # `behind` (the database has numbered 38 checkpoints, and the store keeps one numbered 41), `unaccounted`, `lost`
roster trail accept --of sha256:… --full --restored 38 --why "the database restored from the backup of 10-01; each lost chunk looked at"
roster trail verify --full   # clean
```

Every row is signed as it is written, so a row with no signature is one somebody
took the signature off: `unsigned`, a finding.

**A history no trusted key signed.** A deployment whose key was changed while
the one before it was left out of `audit.checkpoints.trust` has rows and
checkpoints signed by a key nobody trusts. Each is `forged`, nothing is
destroyed on their word, and no act takes a checkpoint after them: each does
what it does and then says so in its error
(`no trusted key signed the checkpoints the store keeps`). Put the old key's
public half back in `audit.checkpoints.trust`, which is what a rotation means --
or, once somebody has looked, run `accept` once. It signs the rows as they stand
and names the checkpoint the database numbered last as the one before its own,
which takes in the history from before the key.

```sh
roster trail verify                                                         # `forged`, what the key before signed
roster trail accept --of sha256:… --why "signed by the key before 10-22, which was not kept"
roster trail verify                                                         # clean
```

`--archive` of `prune`, `purge` and `accept` names the archive
`audit.archive` already is, or one for a deployment that names none. The account
is of one archive: rows written into a second would be rows the first is found to
be missing, and an acceptance or a purge read against a second would take every
chunk of the first for missing. Each is refused.

A **legal hold** is the one thing a manual window does answer to: what one is on is
left by `prune --discard` and by `purge`, which say how much they kept and go ahead
for everything else. `--discard` writes no row into the archive, whether or not
`audit.archive` names one; given beside `--archive` it is refused, since the two say
two things about the same rows. A hold is a tenant's: an operator places one with `roster hold
place --why … @tenant` (§ "A tenant leaving"), and the trail keeps what it holds of
that tenant from then until it is lifted -- the lines that say a row of the
tenant's went among them, what a sweep collected and what somebody forgotten
took with them, so that a row the hold keeps the making of is not one the check
then finds `missing`.

### Who heard the newest checkpoint

A checkpoint names the one before it, so the chain below the newest is checked.
The newest itself is known only to the database's count and to the checkpoint
store, and whoever can write the database and take objects out of the store can
cut the chain short there: take the newest checkpoints away, wind the count back,
and the next act numbers past what is left. Nothing in the two says so. A
**witness** is somewhere neither reaches that heard each checkpoint as it was
taken (payday#115):

```yaml
audit:
  checkpoints:
    witnesses: ["log:", "store:/var/lib/roster-witness"]
```

- **`store:<dir>`** keeps every checkpoint it hears, signed as it was, in a
  directory of its own, and answers a verification. Its worth is where it is: a
  volume of its own, mounted with credentials neither the database's nor the
  archive's, and best on storage that refuses deletion -- a `store:` on the disk
  the archive is on is no witness, since whoever takes checkpoints out of the one
  takes them out of the other.
- **`log:`** writes a line for every checkpoint, `trail: a checkpoint, heard`
  with `k`, `digest` and `prev`, and records the gauge `payday.trail.checkpoint`
  at its number. It answers nothing: the monitoring outside is the witness, and
  it is one only with the alerts below on it. It needs no volume, which makes it
  the one a box with a single disk can name.

A witness that cannot hear stops nothing: the act says so in the log, and the
next pass tells it again, oldest first, with every checkpoint taken before it
was named -- a hundred a pass. `serve` and the `trail` commands refuse a scheme
this binary does not open, a witness named twice, and witnesses with no archive
to hear. `deploy/`'s `trail` component and `compose.yaml` name both, each store
on a volume of its own; `deploy/`'s base and `roster.yaml` name none, because
they keep no archive (the component and the file say why).

`verify` asks each witness what it heard last, holds the chain to every one that
answers, and prints on stderr what each did:

```
heard by store:/var/lib/roster-witness: checkpoint 41, sha256:…, at 2026-10-22T03:12:09Z
```

No act takes a checkpoint under a number a witness has heard and the database
has not numbered, since that is the count wound back and the number about to be
taken again; an acceptance is numbered past every number a witness heard, and a
database behind one is accepted only as a restore (`--restored`), as one behind
the store is. What a verification can find of them, and what to do about each:

- **`unkept` -- "the chain was cut short there"**: a witness heard a checkpoint
  past the newest the store keeps. Somebody took the newest checkpoints away, or
  the store or the database came back from an older copy. Look before anything
  else -- while the database is behind what a witness heard, no act takes a
  checkpoint, and each says so in its error. If the checkpoint store is on
  storage that keeps versions, the checkpoints are still there behind a delete
  marker: recover them and verify again. If the database or the store was
  restored from a backup and the deployment's own records say so, look at every
  `lost` and `missing` and accept it as the restore it is -- `--restored` when
  `verify` says it is the database that is behind. If neither, it is an
  incident: keep the witness's store and the logs as they are, which are what
  the chain said, take the credentials that reach the database and the archive
  away from whoever had them, and accept only once it is understood, saying what
  happened in `--why`. An `unkept` below the newest is a checkpoint taken out of
  the middle, and is the same -- **or it is one pass that could not write.** A
  pass numbers its checkpoint in the database and then writes it to the store,
  so one that ran while the store could not be written -- it is the archive's
  own volume unless `audit.checkpoints.dir` names another, and a volume gone
  read-only is what this was seen on -- took a number the store never
  kept, and the next checkpoint that is kept *names none as the one before it,
  and the store does not keep 1*. No witness is needed to find it and none
  heard the number. What tells it from an incident is the deployment's own
  record of that pass: `roster trail prune` exited non-zero with `trail: the
  checkpoint of a pass` and the disk's error among its lines, and `serve`
  logged the same. If the record says so, accept it, naming the pass in
  `--why`; a pass that works afterwards does not clear it, and nothing but an
  acceptance does.
- **`rewritten` -- "heard it as …, and again as …: the count was wound back and
  the number taken again"**: a witness heard one number as two statements. Every
  witness was away, or kept from hearing, while the newest checkpoints were
  taken away and numbered again -- told all of it once it was back, a witness's
  newest is the deployment's newest, so only the pairs below the head say it.
  Each pair is a finding of its own until an acceptance takes it in, and an
  acceptance takes in only the pairs it was shown: one wound back after it is
  found after it. Find out when the witnesses could not hear (the log says, at
  every act that told one) and what took the numbers away -- a restore is the
  answer that needs no incident -- then accept the pairs, naming it.
  `rewritten` is also a checkpoint the store keeps as other than a witness heard
  it, which is a checkpoint written over: an incident, as above.
- **`unheard`**: the newest checkpoint the store keeps is older than
  `audit.checkpoints.hear_within` (twice `audit.every` when it is empty), and no
  witness that answers heard it. Either the witnesses cannot hear -- the log says
  which and why at every act: an unmounted volume, a full disk, credentials gone
  -- or somebody is keeping them from hearing so that a cut would go unseen.
  Mend the witness; the next pass tells it everything it missed, and the finding
  is gone once it has heard the newest. There is nothing to accept. A run before
  the first checkpoint is heard says a witness heard `nothing yet`, which is no
  finding.
- **`forged` -- "witness … answers that it heard it, and its signature is not
  good"**: what a witness answered is not what the deployment signed, so
  somebody wrote to the witness. The witness's storage is meant to be written by
  roster alone: find who else can, take that away, and put the store back from
  its storage's own versions. Until then the chain is not held to that witness,
  and the others still are.

**And the alerts, which make `log:` a witness.** Wherever the deployment's logs
and metrics go (`otel:`, § "What it prints"), alert on two things, and a third
for a deployment that takes a checkpoint at least every pass:

- the gauge going down -- `payday_trail_checkpoint <
  max_over_time(payday_trail_checkpoint[30d])`, or that system's spelling of it:
  a count wound back;
- the logs holding two lines `trail: a checkpoint, heard` of one `k` with two
  `digest`s: a number taken again;
- and the gauge not moving for longer than two passes: a deployment whose
  witnesses were stopped from hearing.

Without them `log:` tells nobody. `store:` needs none, since `verify` asks it.

### Who read whose data

Beside the trail, and kept by it: payday's access record (payday#111). The trail
is what was **written**; this is who **saw** what -- a row for each call that
read, wrote or carried somebody's personal data, naming who asked, from where,
the RPC, whose rows, and how it ended. What an operator reads of a customer's
people through `admin.addr` is filed under that customer and names the operator.

**What somebody is told of themselves is the one read that leaves no row**, on
purpose. `MeService/Get` answers its caller their own alias, name, addresses and
accounts, and takes no subject, so it cannot be pointed at anybody else: it is
somebody reading what is theirs, themselves or through an app acting as them --
a front door, the Login App filling a token's claims, the account page, the SCIM
endpoint and the LDAP front asking whose key they were handed. That is not
somebody reading somebody else's data, and a row for every page somebody loads
would bury the rows a review is for. So **what an app is told of the person who
is using it is not on the record**: the claims a relying party is handed at a
sign-in, the second factor a front door is told to ask for, the address a
leaving link is mailed to. What the same app reads of anybody through the
directory is -- a `HolderService/Get` is a row whoever it is of, the caller
included -- and so is how somebody signs in (`HolderService/SignsIn`: their
subjects at providers, and what their keys and factors are called), which names
the person and each account it answered.

A row is under the tenant of whoever was read, whoever read them and however much
of the row they asked for: an operator's, a deployment key's, a `select` of two
fields. A call that was refused is under the tenant of the row it asked for by
identifier -- another tenant's person asked for across the wall is on that
tenant's record, naming who asked -- and under the caller's own where it named
nothing that exists.

**A refusal is on the record only where the request named somebody by
identifier.** A `Get` by an alias nobody has, a lookup by an address nobody has
and a search that finds nobody leave no row: they named no row. A refused call
that sent an identifier is a row naming it, one nobody has included. A refused
`Watch` is not, whatever it named: a stream is refused before what it asked for
is read. And a call refused before roster takes it as anybody's -- no
credential, a key that does not list the method, a rate limit -- leaves none.

**Who a row names is who made the call, which is not always who was looking.**
Through the LDAP front it is the front's own holder in the tenant, whoever bound:
every read on a bound connection is made with the key the front holds for that
tenant ([ldap.md](ldap.md) § *Whose eyes a search uses*), so the record says the
directory read somebody and not for whom. What a front door reads with a
deployment key names the key, which is held by no tenant; and at the box it is
whoever `--as` named. *Whose rows* are the rows that held what was shown: a read
of an address names the address by its identifier, and not the person.

***From where* is the address at the other end of the connection, and nothing
else.** No setting names a proxy roster would believe yet, and `X-Forwarded-For`
is not read. So behind a terminator it is the terminator's address, and a read
made through a front door -- the account page, the Login App, the SCIM endpoint,
the LDAP front -- comes from that process's. Over gRPC it is an address, and over
HTTP an address and a port.

**A watch says each person once, for the life of the stream.** Its row is of the
first time it showed them: somebody in a stream's first answer and in every
change it sends for a month is one row, from its first second. A watch names its
rows by identifier, so the row says who was watched; it does not say how often
they were shown, nor for how long. A stream its caller hangs up within that
first second is a row all the same, written as it ends: its `result` is how the
stream ended, which for a hang-up reads `Unknown`, and it keeps nothing of the
request.

A read's row is written a second after it, by a loop every process runs, and the
loop writes what it holds once more as the process stops; a process killed
outright loses its last second.

**At a listener a read is answered whether or not its row can be written.** The
rows wait in the process's memory and are tried again each second, and each try
that fails is a warning with how many wait: `access: the record could not be
written; it is tried again`. What waits is lost two ways, each an error in the
log, and both are worth an alert. Past a hundred thousand rows the oldest are
dropped: `access: the record could not be written, and the oldest reads waiting
for it were dropped`. And a process that stops with rows it could not write
loses them: `access: the record waiting to be written was lost as the process
stopped` (`... as the server stopped`, for what it answered while its listeners
drained). A write is the other way round -- its row is in its own transaction, so
a write of somebody's data whose row cannot be written is not made -- and so is
a read at the box.

A command at a shell on the box is recorded too, naming the operator `--as`
named and the shell it ran in ([above](#the-cli-on-the-box-is-the-deployment));
its reads are written before they are printed, since a command's process ends
before a second is up.

**It grows by the read, and nothing bounds it until you say.** A row for each
call and each tenant whose people it showed -- a `List` of a hundred people is
one row naming a hundred -- kept in the database for good, which is the default
for the trail's reason: roster destroys nothing nobody asked it to. `serve` says
so as it starts, as a warning, until a window is named or `profile: forever`
says for good is meant: `access: the access record has no window ...`. What
writes most of it:

- **A directory front that polls.** An LDAP search of a whole tenant is a row for
  each page of a hundred people and, where it asks for `mail` or a number, four
  more a page for each of the two, since a list is asked about thirty-two
  people at once: for ten thousand people who each have both, nine hundred rows
  a search, naming each of them three times. Asked for `manager` it is up to
  four more a page, for the calls that found somebody with a relation, and a
  row for each read of a manager the search had not already read; asked for a
  group's `member`, a row for every thirty-two members. Its lists of who is in
  which group write none. A sign-in lookup -- `(uid=…)`, `(mail=…)`, the two
  in an `|`, `(entryUUID=…)` -- is a row for each read that found somebody,
  one or two, and none for a name nobody has ([ldap.md](ldap.md) § Search). A SCIM
  `GET /Users` with no filter counts everybody the directory provisions on
  every page it is asked for, by one call each that reads nothing personal and
  leaves no row; what the count leaves is a row for each page of their
  accounts at the connection that roster lists, ten for two hundred people. The
  people the page shows are three rows each, and a fourth where they have a
  number. A lookup by filter that finds somebody is three rows, or four, and
  one that finds nobody is none. A group's `members` are read with nothing
  personal, and leave no row.
- **A refused call**, one row, from anybody with a credential: holding nothing
  is no bar to being refused. `server.limit.rate` is what bounds how fast, and is
  off until it is set.

It is a kind of the trail's, `access`, so the same passes keep it, on a window of
its own -- with no archive, or with the deployment's:

```yaml
audit:
  by:
    access:
      retain: 2160h      # ninety days in the database,
      discard: true      # and then destroyed, with no copy kept
```

```yaml
audit:
  archive: /var/lib/roster/audit
  checkpoints:
    key: /run/secrets/roster-checkpoints.pem   # an archive is signed, as the trail's is
  by:
    access:
      profile: pipa-sensitive      # ninety days in the database, two years in the archive
```

The window is the data plane's. **The control plane's own record is never
swept**: no pass runs on that plane, whose trail is the deployment's own and is
on no clock, so what `roster control access list` answers is kept for good. It
is small -- operators reading operators, and the names `key list` prints.

Nothing serves it over the wire yet: `AccessService` is registered on no port,
and `roster trail read` passes over its rows. **Nor does any command read it once
it has left the database**: under a window with an archive a row is in the
`access` table until `retain` and in the archive from then until `destroy`, and
nothing here reads the archive's half yet -- so `retain` is how far back a review
can look with a command. At the box it is the `access`
table of each plane, and the entity commands read it like any other: `actor_id`
and `actor_tenant_id` say who -- for a call through a delegation, the person,
and nothing of the app that presented it, which is the trail's to say
([The audit trail](#the-audit-trail)) -- `tenant_id` whose record it is, `action` the
RPC, `kind` `read`, `write` or `download`, `subjects` whose rows, and `value` an
`AccessDetail` holding where the call came from and how a read was asked.
There is **no filter by whom was read**: `subjects` is a list with no index, so
*who read alice* is every row of her tenant read and searched, in SQL or in
what `access list -o json` prints -- where `subjects` are base64, as JSON
writes bytes, and not the UUIDs the other columns are; the default output prints
each as the identifier it is. Both are left for later.

```sh
roster --as admin access list -o json '{"filters":[{"actor_id":"019ff2ab-..."}]}'   # what one operator did
roster --as admin access list -o json '{"filters":[{"tenant_id":"019ff2ab-..."}]}'  # whose data, by customer
roster --as admin control access list -o json                                       # the control plane's own
roster --as admin access get 019ff2ab-...                                         # one row, whole
```

**A row keeps how a read was asked, and none of the words it was asked by.** For
a read that answered, `value` holds the request as the RPC's own message
(`request`), with every word taken out and the field it was in left to say that
it was given:

- an identifier stays, and so do a boolean, a number and an enum: which row,
  what was selected, a page's size, which way round;
- every string goes, and every run of bytes that is not an identifier: an alias,
  a name, an address, a subject, a number, a fragment searched for, what a
  provider is called, a cursor, a secret. A field the schema declares
  `personal` or `secret` goes whatever it holds.

| a read | what its row keeps of the request |
| --- | --- |
| `Get` by identifier | the identifier, and the `select` |
| `Get` by name | that it was by `slug`, with an alias; the tenant's identifier, or that the tenant was named by alias; the `select` |
| `HolderService/Search` | that a fragment (`q`), a department or an employee number was given; its filters, as a `List`'s; the page's size |
| `EmailService/Get` by address | the tenant's identifier, and that an address was given |
| `IdentityService/Get` by subject | the tenant's identifier, and that a provider and a subject were given |
| `PhoneService/Get` by number | whose it is, as a reference is kept, and that a number and a kind were given |
| `List` | each filter -- a row or a tenant by identifier, or that one was named by alias; a filter by labels as a filter with nothing in it -- the size, `reverse`, and the `select`. Not the cursor, nor that there was one: it is the last row's place in the order, which for an order by name is a name |
| `Watch` | its filters, which name rows by identifier, and `skip_snapshot` |
| a key, a delegation, a session, a link or a continuation by its `secret` | that it was read by `secret`, and nothing of it |
| a write, and a call that was refused | nothing of the request |

So reading the record names nobody's personal data -- a row holds identifiers,
and how each read was asked -- and it leaves no row of its own. The same columns
answer SQL, for a review that wants a window of time: `SELECT ... FROM access
WHERE actor_id = '019ff2ab-...' AND date_created >= ...`.

### A key that can read the trail can read everything

A deployment key is the **deployment's**, and unnarrowed it is every tenant in it
-- the wall narrows nothing for it. `Audit.patch` is what each write set -- and
`Audit.value` the row it left, for a kind kept at `audit.content: value` -- so one
method answers every table's contents, in every tenant, across all time, including
rows long since deleted. What it does not answer is what the schema declared
personal or secret: a person's names, addresses and identities are on the trail as
having been set, and never as what to (payday#92). It is the single widest read this deployment has, and
`roster control key add` says so when a key's methods reach it. No **role** reaches
it that way, because a holder is walled to their own tenant -- and a deployment key
narrowed with `roster-at` is answered as one of those.

### There is no RPC for any of it

`AuditService` answers reads and refuses every write -- *the trail is written by
what happened, not by anybody asking* -- and a retention RPC beside it would be
the exception that makes the sentence false. What a trail is worth is that the
credential which lets somebody act is not the credential that lets them erase the
record of having acted. There is a second, sharper reason in roster's own wiring:
`cmd/policy.go` matches methods by **pattern**, so a role or key holding
`/roster.*/*` -- which `init` writes -- picks up a new method the moment it is
generated, with nobody deciding. So both doors need the database: a shell on the
box, or `serve` applying the policy on its own clock.

## Destroying somebody, which an erase does not

`roster holder erase` makes somebody **unreachable and destroys nothing**: the row
keeps their alias, name and profile, and their addresses and identities keep
theirs. The trail holds that each was set and when, and not what to -- they are
declared personal (payday#92), so the row is the only copy. That is right for
*this person has left*. Nor does it erase what hung on them: their places in
sites, teams and groups and the relations others have to them are still
listed, each naming somebody `get` answers `NotFound` for
([customers.md](usage/customers.md#removing-somebody) says what a reader does
about it).
For *destroy what you hold about them* there is a second act:

```sh
roster forget @contoso/erin        # now, because they asked
roster forget                      # everything a clock is done waiting for: what `serve`'s loops do, at once
roster forget --dry-run            # who that would be
roster --as admin restore @contoso/erin       # undo the erase, while there is one to undo
```

```yaml
holder:
  forget_after: 720h   # 30 days after an erase. empty is never
  every: 24h
```

**Nobody of the control plane is forgotten, restored or held.** The three commands
open the customers' database and no other, and the control plane has no forget
window: its people are the deployment's own operators and the holders its own
callers hang off. `roster forget @admin` names a customer's `admin` where there is
one, and never the operator. So an operator erased with `roster control holder
erase` cannot be brought back, and their row keeps what it said -- alias, name,
verifier, second factor -- for as long as `control.db` is kept; the erase says so
before it is made. Stop an operator who may return with `control holder disable`.
An operator who asks for what is held about them to be destroyed is answered by
hand, in `control.db`, until the commands for that plane are made.

**With no name it is every loop `serve` runs for this, once.** What earlier forgets
still owe the trail is paid; everybody erased for longer than `holder.forget_after`
is forgotten; the consents kept for longer than `consent.keep` past their account
are destroyed; the closed tenants past `tenant.restore_within` are destroyed, and any
whose destruction stopped is finished; and the aliases held for `tenant.alias_hold`
are given back. Each part is the function its loop calls, so a deployment that runs
this from cron and one that leaves it to `serve` end the same. Something that fails
-- one person, one tenant -- is said where it fails and does not stop the rest; the
command then exits non-zero, having said at the end what failed, and the next run
takes it. Under `--dry-run` it prints who and what, and how many consents and debts,
and changes nothing.

**Two triggers and one act.** A request has no grace -- they asked, and the clock a
regulator counts is already running (GDPR Article 12(3) gives a month;
개인정보보호법's 시행령 reads *지체 없이* as five days). An account closing has one, and
that window is **operational rather than legal**: a mistaken deletion, a
compromised account deleting things, a billing dispute.

**`restore` is what makes the window a grace.** Without it, thirty days and then
destruction is a delay. It refuses somebody already forgotten, which is the honest
answer: a forgotten holder has no alias, so there is no name left to bring back.

**Each is made on what is so when it is made.** A pass reads who is due once, and
then asks each of them again inside the transaction that destroys them: somebody
you restored while it ran is left as the restore left them, and so is everybody of
a tenant you held while it ran. The log says who was left and why (`forget: left,
having been due when the pass began`), and `roster forget` prints it. A restore and
a forget of one person at the same moment end one way or the other, and whichever
came second says what the first did: `restore` that they have been forgotten,
`forget @contoso/erin` that they were restored while it was being decided, and
that it destroyed nothing -- run it again if it is still meant. And nothing is
written for somebody forgotten: a binding, a place in a team, an address or any
other row that names a person, written at the moment they are forgotten, is either
taken with them or refused. That refusal is `Internal` over the wire, in payday's
words for a write whose record failed (`record the write by` the method); why --
that whoever it names was forgotten while it was being written -- is on the log
at `ERROR`, under `answered Internal over a cause its words do not say`. Asked
again, the same write is answered that there is nobody of that name.

**It gives back the account, and not the sign-ins.** A restore stamps the moment
everything issued before it is void, as `roster holder invalidate` does and in the
same write: a delegation a front door held, a session at a console, a link mailed
before the erase and a sign-in half made do not answer again, and an app holding a
session for them hears so on the sync stream. They sign in again. Somebody erased
cannot be signed out everywhere first -- no verb reads them -- so the restore is
where it is done, and one who left by themselves was signed out before the erase
already.

**A key is not ended by it.** Signing somebody out everywhere ends no key, on
purpose ([usage/ways-in.md](usage/ways-in.md) § *Stopping one*), and a restore
is the same: a key that was theirs answers again the moment they are back. Where an
account was erased because somebody else was in it, revoke its keys **while it is
erased**, and then restore:

```sh
roster --as admin key list                 # an erased person's keys are listed with everybody's
roster --as admin key revoke 01a03322-…   # now, and for good
roster --as admin restore @contoso/erin
```

**And it says when their name is somebody else's.** An erase frees the alias at
once, so somebody new may be called it by the time of a restore, which then refuses
in words: who has the name now, and the rename that makes way. It names them by
identifier and prints no name -- `restore` shows nothing anybody's row
declares personal; the first command it gives is the read that does. Somebody erased is renamed by nothing, so it is the other who is:

```sh
roster --as admin holder get -o json 01a03b71-…        # whoever has the name now: their alias, and their dateUpdated, whole
roster --as admin holder realias 01a03b71-… '{"alias":"erin-2","date_updated":"2026-11-17T03:45:23.443111678Z"}'
roster --as admin restore 01a0332f-…                   # the one who was erased, by identifier
```

`@contoso/erin` names two people then, and `restore` and `forget` refuse to choose:
each says who they are, by identifier, and which was erased and when. The same
refusal is made where it is what their directory called them that somebody else is
called now (`directory_name`, `directory_subject`, `directory_address`), and which
of the two the directory means is yours to say.

**Until they are forgotten, what they held is still held.** An erase stamps the
person and nothing else. Their alias is anybody's to take at once. Their
addresses and their accounts at providers stay theirs, because a restore gives
back who they were -- and so, for as long as they are neither restored nor
forgotten:

- nobody else is written that address or that account (`AlreadyExists`). An
  address they never proved is the exception it is everywhere: it names nobody,
  and goes to whoever proves it;
- somebody arriving at a front door by that account, or verified at an address
  they proved, is refused under every `enrol` -- `403`, *this account was deleted
  here; an administrator of your organisation can bring it back, or let it go*
  -- and nobody is made in their place ([login.md](login.md) § *Putting people
  in, and letting them arrive*);
- a directory that provisions them is refused as taken, every cycle
  ([scim.md](scim.md)).

It ends one of three ways. `roster restore` brings them back. `roster forget`
destroys everything. Or one thing they hold is let go and the rest kept -- by
an administrator of the tenant, or an operator at the box -- having found it by
a list filtered to them:

```sh
roster --as admin identity list '{"filters":[{"holder":{"id":"<their identifier>"}}]}'
roster --as admin identity erase <the id of the account>
roster --as admin email erase <the id of the address>
roster --as admin phone erase <the id of the number>
```

Each is held to the rule a way in is taken away by -- whoever holds everything
the person held ([usage/rules.md](usage/rules.md)) -- and an account is not held
to *nobody removes their last way in*: they are erased, and nothing signs them
in. Restored afterwards, they are who they were without it.

**And `forget_after` is never unless you set it.** Left empty, an erase holds an
address and an account for good, and somebody who comes back is refused at the
door until an operator runs `roster forget` for them. That is right where an
operator erases people and means it. It is wrong for **a product whose people
delete their own account and come back** (`config.leave`,
[usage/customers.md](usage/customers.md)): set the window to as long as a
mistaken deletion should be undoable, and they are refused within it and arrive
as somebody new after it.

What goes: everything that says *this person reaches here, signs in there, holds
this* -- addresses, identities, verifiers, API keys, sessions, attempts, links, and
the rows that say what they may do, and any app's nomination to act as them. A link
that names an address of theirs goes with the address, whoever it was mailed for:
somebody else's claim of it has nothing left to prove, and is not left to be read as
a link that signs its claimant in. The `Holder` row **stays, blank**: its
identifier is `Audit.actor_id` and twenty-four foreign keys point at it, and what makes
it personal data is that it *resolves*. Emptied, it is a stable pseudonym reaching
nothing.

**Blank is every column the schema declares personal**: the alias, the name, the
description, the labels, the profile, `data`, their picture, and what their
directory called them (`directory_subject`, `directory_address`,
`directory_name`). What the row still says is its identifier, its tenant, when it
was made, erased, suspended and signed out everywhere, and whether their
directory suspended them and what it said (`directory_standing`: inactive, or
deleted).

The trail keeps its **events** and loses its **contents**, in the database and in
the archive both -- the actor, the action, the object and the time stay, and so do
which fields the write touched (`fields`), the line's keyed digest (`digest`) and
which fields that covers (`digest_fields`): numbers, and a MAC that is of no
personal field; `value` and `patch` go. Most of what they held of the person was never there: a field
declared personal is on the trail as a value at no level. What `forget` blanks is
the rest -- what was written about them in free text, and rows written before
payday#92. Both halves matter and they pull against each other: a version that
destroyed the rows would let somebody erase the evidence of what was done *to*
them by asking to be forgotten. The archive is reached only if `audit.archive` is
set; archives you keep elsewhere are yours to reach.

**What is written about somebody is theirs too, and is on the trail at no level.**
The schema declares personal the fields that hold somebody's own -- an address
(`Email.address`), a number (`Phone.number`), their subject at a provider
(`Identity.subject`), and on their row what the paragraph above lists -- and the
ones that hold what was *written about* them or about what is theirs: a key's
`alias` and `desc`, a credential's `name`, and the `labels` of a binding, a relation
and a nomination, with a nomination's `name`. These seven said nothing until #280,
and the trail's line said them: *Hana Kim's laptop*, *manager*, *asked on 11-02*. A
line says now that the field was set and never what to; the keyed digest leaves it
out, and the row's seal covers it; and the row is the one copy, answered to
whoever may read the row, found by its alias as before, and gone with its person.
What a field holds that is about no one -- a role's name, what a key may do, a
hostname -- says that too (`personal: false`), and
`TestEveryFieldSaysWhetherItIsSomebodys` holds every field of every entity to
saying one or the other. A deployment that had rows of those five kinds before is
told so by `roster trail rows`, which counts them **from before seals** until they
are written again or accepted (§ *The audit trail*, *a row whose newest write sealed
nothing*); and
the lines its trail already kept still say what they said, until their own window
or a forget of the person reaches them.

**Nobody is written into what is about no one.** A tenant, a group, a team, a site
and a role say what they are called and what is said of them on the trail, as
values, and no forget reaches that: one named after a person keeps the name. So
does **why a tenant is held** (`roster hold place --why`): it is the deployment's
note, and the trail saying why a hold was placed is the point of writing one.
Write a case there -- *Contoso v. Fabrikam, 2026-123* -- and not somebody's name.

**The access record is not reached, and holds nothing they were called.** A row
of it names whose data a call carried by identifier, which stays as the trail's
actor does: theirs, which is the blank row's, and those of their addresses,
accounts and numbers, which are rows that are gone and so resolve to nothing. Of
what a read asked for a row keeps how and not what by (§ *Who read whose data*):
a `Get` that named them by alias, a search for their name and a lookup by their
address each say that much and hold no alias, name or address. What is left of
somebody forgotten is identifiers that resolve to nothing, until the row's own
window runs out (`audit.by.access`).

**One transaction, and the archive's half owed in it.** The person's rows, the
holder blanked and the trail's rows about them in the database are one transaction,
and the archive, which takes part in no transaction, is *owed* in it (payday#115): a
row of payday's `owed` table for each thing forgotten, which a rollback takes with
the rest. It is paid as soon as the transaction commits; a payment that fails, or a
process that stops before it, leaves the debt to the trail's next pass, which pays
what is owed before it moves anything, and `roster forget` says how much is still
owed -- and, when the payment failed, says why on stderr and exits non-zero, though
the person is forgotten in the database. A trail row a legal hold is on stays as it was, and its debt with it:
`roster forget` says how many and whose, and the pass after the hold is lifted erases
them -- nobody runs anything again. `roster trail owed` says what the deployment owes
at any moment: how many, since when, and how many each tenant's hold keeps -- or
kept when it was last paid, where that hold has been lifted since. The rows'
seals are owed with the archive's half and paid with it (payday#144), so the
transaction takes no turn with a pass.

**That pass runs in every deployment.** Where `audit:` names a retention window it
is the trail's own (`roster.trail`). Where it names none -- the default, a trail kept
for ever -- `serve` spins a loop that does the first thing a pass does and nothing
else of one (`roster.owed`, on the trail's clock, `audit.every` or a day): it pays
what forgets already made still owe, and applies no window to anything, so a trail
kept for ever is still kept for ever. And `roster forget` with no name pays the same
debts first, for a deployment that runs the command instead or does not want to wait
for the loop; `--dry-run` says how many are owed and since when, and pays nothing.
Naming somebody again does not do it: a second `roster forget @contoso/erin` reaches
their own line and not those of the address and the key that went with them, whose
identifiers only the debt still has.

**What somebody consented to stays past them.** An app's record of their
consents (`ConsentService`, [apps.md](apps.md) § *What an app keeps here*) is
what shows afterwards that they agreed, so neither the erase nor `forget` takes
it: the blank holder is what it points at. It is destroyed `consent.keep` after
the erase, by the deployment and not by any app, with each row on the trail as
destroyed:

```yaml
consent:
  keep: 26280h   # three years after an erase. empty is for good
  every: 24h
```

A tenant an operator holds keeps them as it keeps everything, a restore inside
the window gives them back with the person, and a tenant destroyed takes them
with it. Both are asked where a consent is destroyed, and not only when the pass
reads which are due: one of somebody restored, or of a tenant held, while the pass
ran is kept.

**What `consent.keep` destroys is the row, and the trail still says it.** A consent
declares nothing personal -- it is a document's name, a version, a client and
identifiers -- so the line of the trail that recorded the agreement says it whole:
which document, which version, through which client, and whose, by the holder's
identifier. That line stays for as long as the trail keeps lines (`audit:`), past
the row, and `roster.consent.destroy` beside it says when the row went. A deployment
that means an agreement to be gone after `consent.keep` gives the trail a window no
longer than that; kept for ever, the trail goes on saying that the identifier
agreed.

## A tenant from a template

What a portal makes a tenant of (#706; [usage/customers.md](usage/customers.md)
§ *One made by a portal*) is declared in two keys:

```yaml
# The documents of the apps this deployment hosts (apps.md): what
# `roster app install --file` reads, named once.
apps:
  - /etc/roster/apps/loft.yaml

tenant:
  templates:
    loft:                                   # what TenantService/Provision names
      hosts: ["{alias}.loft.example"]       # each with one {alias}, the tenant's
      connections:                          # as a resources file's Connection, less kind, tenant and provisions
        - name: google
          issuer: https://accounts.google.com
          client_id: …
          secret_ref: env:GOOGLE_CLIENT_SECRET
      config:                               # as a resources file's Tenant config
        password: false
        enrol: invited
      apps: [loft]                          # by the name its document declares
```

A template is copied once. `TenantService/Provision` writes the tenant with
its `config`, its connections, its hosts with `{alias}` replaced -- unproved,
as any name the deployment writes, and so a name the front doors answer at --
and each app installed as `roster app install --file … --administer admin`
installs it -- each that serves methods of its own, and one that serves none
with nobody to administer it -- in one transaction; nothing it writes is declared, so the rows are
the tenant's, and a template changed or taken out later changes no tenant made
before. A deployment with no templates answers every `Provision` that it
declares none of that name.

`serve` reads every document of `apps` as it starts; a command at the box reads
them when a `Provision` arrives, so a document that does not read stops no
other command. Refused as the server starts, each by its key: a template whose
name is no alias; a host with no `{alias}`, with two, or that is no host name
with an alias in its place, and two hosts alike; a connection whose name,
issuer, client id, claim or secret reference roster refuses of any connection,
and two of one name; a `config` roster refuses; an app no document of `apps`
declares; and of `apps`, a document that does not read and two of one name.
An app installed by a template makes its holder at the control plane, as
`app install` does; that is another database, so a `Provision` refused after
it leaves that holder, with no key.

The same documents are what `TenantService/Install` installs from, in a tenant
already there, and what an app brings its tenants up to at its own start
([apps.md](apps.md) § *Installing one*); a command at the box reads them when
an `Install` arrives, as for a `Provision`.

## A tenant leaving

A person's lifecycle one level up, in four steps (#98):

```sh
roster --as admin tenant close @newco         # nobody of it gets in; nothing is destroyed
roster --as admin restore @newco              # while tenant.restore_within lasts
roster forget @newco                          # destroy it now; it has to be closed first
roster forget                                 # and every one whose grace has run out
roster forget --reuse @newco                  # free its alias now rather than in a year
roster hold place --why "Contoso v. Fabrikam, 2026-123" @newco   # it is not destroyed, and the trail keeps what it has of it
roster hold lift @newco
roster hold ls
```

```yaml
tenant:
  restore_within: 720h   # 30 days after a close it is destroyed. empty is never: destroying is by hand
  alias_hold: 8760h      # its alias stays taken a year after. empty is a year
  every: 24h
```

**There is no erase.** These steps are the whole of how a tenant ends.
`TenantService` has no `Erase`: every port answers it as a method nobody
serves, `Unimplemented` (`404` over HTTP). `roster tenant --help` offers no
`erase`, and `roster tenant erase` typed all the same prints a sentence that
names the two steps above and exits non-zero, having opened nothing.
Every row of a tenant is keyed to its row, so the row does not go: destroyed, it
stays, blank.

**Close** stamps `Tenant.date_closed` and destroys nothing. From then nobody of the
tenant gets in, on every door at once: `Vouch.Verify` and every other sign-in say
no; a session, a tenant key and a delegation of its people stop working, at roster
and at `Introspect` for the apps in front; a deployment key nominated into it acts
as nobody; and its hosts answer `FrontService.WhoseHost` with *this tenant is
closed*, which is what its people at a bookmark need to read. Apps hear of it on the
sync stream, as an event for each person in it carrying `date_closed`, and the Login
App makes Hydra forget each of them. `TenantService.Close` is the verb -- a role or a
key that names it **through a binding across the tenant** may close a tenant over the
wire, including the tenant's own administrator, who is then locked out with everybody
else; one that names it only in a site or a team is refused, since a close reaches
everybody ([usage/permissions.md](usage/permissions.md) § *A site*). A tenant a file
declares is not closed over the wire, as it is not edited there; it is closed at the
box, with the command above, since a file has no key that closes one. And the control
plane's one tenant cannot be closed at all.

**Restore** is what makes the window a grace, as for a person: the tenant comes back
exactly as it was, keys and all, until `restore_within` has run out -- and refused
after it even if the sweep has not got there yet, because what decides is the window
and not when something ran. With no window, a close can be restored until somebody
destroys the tenant. On the trail it is `TenantService/Restore`, whether it was made
over the wire or by `roster --as admin restore @newco` at the box.

**Destroy** takes what is left: every person forgotten as `roster forget` forgets
anybody, every other row of the tenant removed -- roles, bindings, groups, sites and
teams and their memberships, connections, mail domains, hosts and their proofs,
nominations -- and the tenant row blank. What stays is its identifier, which the trail
names it by, and the blank holders, for the same reason. The trail keeps its events
and follows its own windows; its people's contents go as each is forgotten. The first
write is `date_destroyed`, so a restore cannot get between, and running it again
finishes one that stopped -- which the sweep does on its own, wherever it stopped. It
finds a stamped tenant by what is left of it: somebody not yet forgotten, a row of
any of those kinds, or a name on its own row. So one that stopped after its last
person, with only its rows to go, is finished at the next pass; and so is anything
written into a tenant after it was destroyed, since a destroyed tenant holds
nothing. Each of those writes is
made on what was decided: the stamp only on a tenant still closed and held by nobody,
and a restore only on one not yet stamped, so the two cannot cross.

**Nothing is written into a tenant that is destroyed.** A row of any kind that names
its tenant -- a person, a site, a team, a role, a group, a name or a claim on one, a
mail domain, a connection, a nomination -- is refused there with `FailedPrecondition`,
at `admin.addr` and at the box alike, and so is `TenantService.Update`: the row says
nothing about itself again. What is still written on it is the deployment's own: the
alias given back, and an operator's hold, which keeps what the trail has of the tenant,
keeps its alias from being given back, and stops a destruction that is under way. A **closed** tenant is not this. Whoever
runs the deployment still writes in one, at `admin.addr` and at the box, which is how
a customer is put right before it is restored.

**A file does not close a tenant, and does not bring one back.** From the close on,
what a `resources:` file declares of the tenant -- the tenant itself, and every
connection, name and mail domain declared under it -- is left exactly as it is:
nothing is written and nothing is compared, while the tenant is closed and after it
is destroyed. `serve` starts all the same, and says at every start, as a warning,
which tenant and which files (`resources: a file declares a tenant that is closed`,
`… that was destroyed`); `roster resources apply --dry-run` marks each such row `!`.
Restored, the tenant is the file's again at the next start. So a declared tenant
leaves in three steps:

1. Close it, at the box.
2. Take it, and what is declared under it, out of the file, and deploy.
3. Let `restore_within` run out, or `roster forget @tenant`.

Left in the file past the day its alias is free again, it declares a tenant nobody
is, and the next start makes a new one of that name.

**A hold stops the tenant being destroyed, and keeps what the trail has of it.**
`roster hold place` writes `Tenant.date_held` and what it is for; while it is there
`forget` refuses the tenant, the sweep passes it by, its people whose own grace runs
out are not forgotten on the clock nor their consents destroyed, the alias of one
already destroyed is not given back by the clock or by `--reuse`, and the trail keeps
what it holds of it. A hold placed while a tenant is being destroyed stops it at the
next person: those forgotten before it stay forgotten. One placed while a pass over
the people is running stops that pass at the next person in the same way. It is a
command and not an RPC on purpose: a tenant's administrator lifting the hold on
their own records is what a hold exists to prevent. Placing and lifting are in the
trail.

**Two things it does not stop.** *Somebody of the tenant forgotten by name.*
`roster forget @newco/erin` under a hold destroys their rows and blanks their own, as
it does anybody's: a request to be forgotten has a regulator's clock on it, and a
dispute between two companies does not stop that. What the hold keeps of them is the
trail's lines about them and about what was theirs, as they were, until it lifts,
and the first pass after that erases them. The command says so each time it happens
-- whose hold and what for, how many rows went, how many lines are kept -- and no
flag asks for it: if the claim is about that person's rows, do not run it. *And the
tenant's own grace.* `restore_within` is counted from the close whatever holds the
tenant. A tenant closed and then held for longer than the window can be neither
restored, since its grace ran out, nor destroyed, since it is held; and **lifting the
hold lets the next pass destroy it**. Nothing waits from where it was when the hold
was placed: every clock is where it is now. `roster hold place` on a closed tenant
prints until when it can still be restored, and what lifting the hold does after
that. If the tenant is to come back, restore it while the grace lasts and hold it
open.

**Nobody is restored into a tenant that is destroyed.** A destruction a hold stopped
part way leaves some of the tenant's people there, and `roster restore` of one who
had been erased is refused, saying when the tenant was destroyed: an account is
somebody of a tenant, and there is none for them to be of. They are forgotten with
the rest when the hold lifts.

**The alias is held.** A name that found somebody still finds them after the rows
are gone -- former people typing it into a sign-in form, bookmarks, mail, a QR
sticker with it printed on -- and a tenant that took it the next day would be that
name to all of them; the sharp case is somebody doing it on purpose. So the
destroyed row keeps it for `alias_hold`, and then it becomes `gone-<identifier>` and
anybody may take it. Which aliases were freed is told by that exact name, so one
somebody chose that begins `gone-` is held and freed like any other. A restore never
meets the hold, because the alias never left.
`--reuse` frees one sooner on purpose, and the trail records that it did. A hostname
is freed at once: taking one again needs proof (#42), which is the rule an alias hold
only approximates.

## What it prints

One line per call, on stderr, pretty-printed: the method, the status, how long it
took, and the trace and span ids when a caller sent some. Health checks are left
out. That is `otel:` with nothing written in it -- write a `logger` provider there
and the same records go wherever it says, with traces and metrics beside them
(`roster config env` for the variables). A collector is an `otlp` exporter, in the
collector's own words, which is how a cluster whose apps send to a collector on
the node has roster's records go with theirs:

```yaml
otel:
  exporters:
    otlp:
      endpoint: http://otel-collector.observability:4317   # http:// is plaintext
  providers:
    logger:
      exporters: [otlp]
```

A call its caller cancelled is the caller's doing, whatever the database said
of the read it interrupted: it is answered `Canceled`, its one line is the
call's own (`.CX`, a warning), and it is not among roster's faults. A call whose
deadline passed is answered `DeadlineExceeded`, and what it was waiting on is
still on the log at `ERROR` -- a slow store is found by that line -- as is a
store roster could not ask for a caller who was still there (`keys: could not
ask whether a credential is good`, answered `Unavailable`).

The trail is not this: the trail is what
was written and by whom, kept; this is what was asked, as it happens. One thing
in it is the trail's to be watched for, with a deployment that keeps an archive:
the checkpoints the `log:` witness tells, and the alerts on them in § "Who heard
the newest checkpoint".

`otel:` is read by the processes that serve. A command at a shell builds none
of it: what its work logs -- `roster trail prune`'s pass, `roster forget` --
it prints on stderr, where whoever ran it is looking (§ "The audit trail").

## Running more than one

Everything a request reads is in the database: sessions, keys, delegations,
failure counts, lockouts, the TOTP replay window, continuations and magic links
are all rows, re-read on every request, and a second replica holds nothing the
first one needs to answer. **The trail is the exception.** `audit.archive`,
`audit.checkpoints.dir` and a `store:` witness are directories on the disk of the
process that writes them, and the pass that moves lines out of the database into
them runs in whichever process holds its lease -- so with a disk each, the trail
ends up in two places and verifies at neither. Each has to be one directory every
process mounts. `serve` says so once as it starts, at `WARN`, naming the keys,
where `spin.lease` is of several processes and any of the three is set; nothing is
refused, since roster cannot see whether a path is shared.

**`Watch` crosses replicas only if you say which broker.** There is no default,
deliberately: memory is right for one process and silently wrong for two, and a
setting that guessed would guess wrong exactly when a deployment grows.

```yaml
watch:
  broker: postgres
control:
  watch:
    broker: postgres
```

That is `LISTEN`/`NOTIFY` on the database the rows are already in -- no second
address, nothing to stand up. It is scoped to a database, so the two planes stay
separate without either being told to. Leave `watch.dsn` empty unless the writes go
through a pooler, which `LISTEN` cannot cross.

With `memory`, a client watching one replica never hears about a write that landed
on another, and nothing reports it: the stream stays open and the client looks
connected. `serve` says so once as it starts, at `WARN`, where `memory` is beside a
`spin.lease` of several processes (`postgres`) on either plane -- naming
`control.watch.broker` where the control plane's is the one -- and refuses
nothing: one process may hold such a lease.

What a file declares (`resources`) is applied by `serve` as it starts, before it
serves and past what publishes a write: a declared role whose methods changed is
said to no follower, so a follower of another replica keeps what it had until its
own copy runs out, thirty seconds in `reach`. `none` is honest instead -- it refuses `Watch` outright, so a client is
told rather than left listening. What no broker promises is that nothing is missed:
a notification reaches whoever is listening at that moment and is then forgotten,
so a subscriber that falls behind is cut, `ResourceExhausted`, and so is every
subscriber of a `postgres` broker that lost its connection. An entity's `Watch`
re-reads a snapshot when it reconnects. The sync stream has none: it says
nothing again, and a follower opens another and asks about whoever it holds. An **outbox** answers the other question -- it makes an event survive a
crash between the commit and the publish -- and needs a broker to be worth
anything. Its drain runs wherever there is a broker, with the setting or
without: a command at a shell writes there whatever this file says (§ *The CLI
on the box is the deployment*).

**The background loops run in one replica only if you say how.** The sweeps,
the trail's retention or what pays its debts, the forget window and the outbox drain are each a loop,
and `spin.lease` says which process runs it -- named, like the broker, and for the
same reason: `local` runs every loop in every process, which is right for one and
silently wrong for two.

```yaml
spin:
  lease: postgres
```

Each loop is then held by a session advisory lock on the database the rows are
in, and runs in whichever replica holds it; when that replica goes, its locks go
with its connection and another takes each loop within a few seconds. A host
that vanishes rather than exits is noticed by TCP keepalives the lease asks for,
within about a minute. Both planes' loops are under the one lease, named
`roster.*` and `roster.control.*`; a lease of several over a plane whose
database is SQLite is refused at start, since each process would be a
deployment of its own; who holds what is the database's to say:

```sql
SELECT a.pid, a.client_addr, a.backend_start, l.objid
FROM pg_locks l JOIN pg_stat_activity a USING (pid)
WHERE l.locktype = 'advisory' AND l.classid = 1885631344 AND l.objsubid = 2;
```

`ROSTER_SPIN_LEASE` in an environment. Leave `spin.dsn` empty unless the
database is reached through a pooler in transaction mode, which a session lock
does not survive. `none` is a replica that runs no loop at all. What no lease
promises is that a loop never runs twice at once: a replica cut off from the
database goes on for up to a ping, five seconds, after another has taken its
loops. roster's are fine with that. The expiry sweeps delete what is already past
its time, and a pass says on the trail that a row went only where its own delete
removed it, so two at once say each row once; the two forget windows act one person or one tenant at a time and log a
failure and carry on, and payday's drain and retention are written for it. A loop
added here has to be too.

The rest of the checklist:

- **Set a maximum connection age, and its grace.** `server.keepalive.max_connection_age`
  and `max_connection_age_grace`, and the same under `control` and `admin`. Unset
  means a gRPC client holds its connection forever, so a replica added to the
  pool gets no traffic until something else disconnects. An age with no grace
  ends no stream that is open (§ *A stream held open*), so a follower of the
  sync stream stays where it is. The HTTP transcoders balance per request and
  are unaffected.
- **The same `vouch.keys`, in the same order, everywhere** -- see above for why the
  rotation is two phases.
- **The same breached-password corpus, or none.** It gates setting a password and
  never verifying one, so the difference shows up as a password rejected on one
  attempt and accepted on the retry.
- **Rate limits are per process.** `grpcx.Limiter`'s memory implementation counts
  in one, so N replicas mean N times the limit. The interface is the seam if that
  matters. The account app's limits on mail are counted the same way (*The front
  door's mail*, above).
- **Bound the connections.** `db.max_open_conns` (and `control.db.max_open_conns`)
  is the most a process's pool opens on a plane's database; unset is no bound.
  Each process holds, beside its pools, two connections a plane for a `postgres`
  broker -- one listening, one publishing -- and one for the lease. So what is
  to stay under the server's `max_connections` is the number of processes times
  the pool, and three more for each on the data plane's database and two on the
  control plane's, with whatever else connects to it. Past it a call is refused
  in PostgreSQL's words (`too many clients already`).
- **The trail's directories on one filesystem every process mounts**:
  `audit.archive`, `audit.checkpoints.dir` and any `store:` witness, as above.
- **Seed once, out of band.** `docker/entrypoint.sh` keeps an *already seeded*
  marker on a local volume; that is a dev-image convenience and not a lock.

### Testing against the database you actually run

The suite is SQLite unless `PDTEST_POSTGRES` names a server, and the two disagree
in the direction that hides mistakes -- a missing once-only guarantee looks like a
working one when the second writer dies instead of racing.

```sh
PDTEST_POSTGRES=postgres://roster:...@localhost:5432/roster?sslmode=disable \
  go test ./... -count=1
```

Worth running before anything that touches spending a handle: a continuation, a
link, a delegation. `postgres:18` as it comes is enough.

And under the race detector, for anything two callers can reach at once. The
tests that race callers against each other -- in `cmd` -- check what the database
ends with, and that can be right while the code races on the way there; CI's
`race` job runs them this way on every push:

```sh
PDTEST_POSTGRES=postgres://roster:...@localhost:5432/roster?sslmode=disable \
  go test -race -count=1 -timeout 30m ./cmd/
```

## Talking to it over TLS

A key travels on **every call**, so a cleartext connection between two machines has
given it away. On the client side that is payday's `DialConfig`:

```yaml
roster:
  addr: roster:50051
  token: ${PRODUCT_ROSTER_TOKEN}     # the app's own variable, not one of roster's
  tls:
    ca: ${file:/etc/ssl/private-ca.pem}
```

Nothing written down is plaintext, and it warns once. Serving TLS is the
deployment's: either roster's own listeners (`tls:` beside `server.addr`,
`control.addr` or `admin.addr`, and `ldap.tls`) or a terminator in front, which
is what `deploy/` assumes and what `scripts/cluster.sh` exercises. The account
app, the Login App and the SCIM endpoint speak plain HTTP and have no `tls:` of
their own: each is always behind one.

**A block's `tls:` is its gRPC listener's alone.** The `http.addr` beside it
-- `server.http`, `control.http`, `admin.http` -- is plain whatever the block
says, and is for a terminator in front that holds the certificate; `serve`
says so once as it starts, for each block that says both. A block whose
`tls.client_ca` asks every caller for a certificate and that names an
`http.addr` is refused at start: the plain port would answer whoever the
certificate keeps out.

## Locally, in one command

```sh
docker compose up --build
```

roster on Postgres, both planes, both consoles, one customer already stood up
(`contoso`, with `erin` in it), the account app, the directory, and -- for the
shape a deployment with several products has -- Hydra with the Login App beside
it, plus two demo relying parties. The two consoles are the two callers: the
admin console at `:8081` is the operator who runs it, and the user console at
`:8080` is somebody inside `contoso` looking at their own organisation.
[../README.md](../README.md#quick-start) has the ports and the passwords, and
[relying-party.md](relying-party.md) is what the two demos are for.

```sh
./scripts/hydra.sh          # up from nothing, one OAuth flow to a token, down
./scripts/hydra.sh --hold   # leave it up to look at
./scripts/e2e.sh            # the pages, in a browser, against a real roster
./scripts/cluster.sh        # deploy/ in k3d, with TLS ending in front of it
```

The first operator in that stack comes from the environment, applied **once** by
the image's entrypoint rather than by the CLI: `ROSTER_ROOT_USER` and
`ROSTER_ROOT_PASSWORD`, handed over on a pipe the way `POSTGRES_PASSWORD` is. A
password in an environment variable is visible in `docker inspect` and in the
compose file; this image is a development image and has no `_FILE` variant.
`ROSTER_ADMIN_*` is *not* that prefix -- that one is roster's own, for the admin
listener.

The trail in that stack is kept as § "The audit trail" describes: an archive on
the state volume, signed with a key of the deployment's own that `init` writes
beside it on the first start -- the entrypoint names it to `serve` and not to
`init` until it is there -- and heard by `log:` and by a store on a volume of its
own (§ "Who heard the newest checkpoint"). `roster trail verify`, run in the
`roster` container, says what the store heard.

## What is not here

- **`Binding` cannot be re-pointed.** Its edges are immutable, so changing who
  holds what is a delete and an add. That is the safe direction, and it is worth
  knowing before writing a console screen that looks like an edit.
- **No second factor beyond a code and a key.** TOTP and WebAuthn, and nothing that
  has to be *delivered* -- no SMS, no push, no emailed code -- because sending is
  not roster's. What roster keeps for a key is the public key and the **signature
  counter**, which is why verification is here at all: a counter kept in two places
  is two answers. A key does not begin a sign-in, so somebody's only credential
  cannot be one.
- **Nothing sends the magic link.** `Vouch.Link` mints one and answers with it
  once; `Vouch.Redeem` spends it, and a person with a second factor is still asked
  for it, because a link that skipped one would turn a mailbox into an account.
  With no mail the *somebody else* is a person, and what they hand over is a
  password from `Credential.Issue`. The same holds for every link: one that
  confirms an address, and one that deletes an account (`Vouch.LeaveLink`), are
  minted here and delivered by a front door -- the account app, from
  `account.mail` ([above](#the-front-doors-mail)); with none named it sends
  none of them and says so.
- **Nothing here signs a token.** If several products need one sign-in, that is
  Hydra in front and roster answering it: [login.md](login.md). Do not reach for a
  JWT minted here -- [position.md](position.md) § "The line, in one sentence" is
  why.
