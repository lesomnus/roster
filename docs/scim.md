# A directory provisioning people, over SCIM

Without this, roster learns about a person in two ways only: they sign in
through a connection (`enrol`), or an operator writes them down. Nothing
tells it about somebody who has not signed in yet, about what changed about
somebody, or about somebody who **left** -- the one that matters, because a
leaver is refused at their directory and goes on holding whatever they held here
until somebody remembers to suspend them.

SCIM 2.0 (RFC 7643, RFC 7644) is the directory telling it. roster is the
*service provider*: the directory pushes, roster never polls. Entra, Okta,
OneLogin and JumpCloud all push to an endpoint of their customer's naming.
Google Workspace does not, to an app that is not in its own catalogue -- a tenant
on Google is still a sign-in, and a directory read is a separate plan.

It is for the people first, and for the groups a directory keeps them in: who is
in which is the other thing it knows and roster otherwise does not (§ *What it
does with a group*).

## The shape

`scim/` is a **consumer**, like `ldap/`: it reaches roster over the wire, as the
caller that presented the token. Every request carries the directory's tenant
key, and that key -- forwarded, and nothing else with it, never a cookie -- is
what roster answers: its wall, its methods, its role, the trail naming it. The
endpoint decides nothing the key could not.

```
directory ─ HTTPS /scim/v2, Bearer rt_… ─▶ proxy ─▶ scim.addr ─ gRPC, the same rt_ ─▶ roster
```

**A listener of its own.** `scim.addr`, in `roster serve` or `roster scim serve`,
serves `/scim/v2` and nothing else. Not a path on `server.http`: that listener
answers every RPC over Connect, and the one a directory's cloud can reach should
answer SCIM alone -- a proxy rule that forwards a little too much then publishes
SCIM, not everything. A deployment on a private network puts a proxy in front that
exposes this path on a public name, and nothing else of it; limiting that path to
the directory's address ranges is a second fence worth having.

**One tenant per key.** A tenant key is one tenant by being minted in it, so the
endpoint never says which tenant a request is about and refuses a deployment key,
which would have to.

## Setting a tenant up

**First, the connection names people by what the directory will call them.** A
directory sends its own identifier as `externalId`, and a person it provisions
is the person who signs in only where the connection reads that same identifier
out of a token. For Entra that is the object id: `oid` in a token, and
`subject_claim: oid` on the connection ([login.md](login.md) § *Which claim is
the person*) -- Entra's `sub` is one per app, so a directory could never have
named anybody by it. **Nothing refuses a provisioning connection left on
`sub`**: the people it then makes are made, each under an identifier no sign-in
carries, and each is a second person the day they sign in. Moving a connection
people already sign in through is one line and loses nobody (the same section),
so it is done before this and not after.

```sh
roster scim provision --tenant contoso --connection entra
```

marks `entra` as the connection contoso's directory provisions through
(`Connection.provisions`; one a tenant), makes the directory's holder (`scim`), a
role holding what the endpoint calls but the four writes that change a group
(§ *What its key may do*), its binding, and a tenant key listing all of it --
printed once. Running it again is a rotation: the key is replaced, not added to. A
connection a file declares is the file's to mark, `provisions: true` beside it in
`resources.yaml`, or the next start takes it back.

**The connection is the organisation's own door.** One at an issuer anybody can
make an account at -- GitHub's, Google's, Microsoft's `common` and
`organizations`, personal Microsoft accounts -- is refused `provisions`, by the
deployment as much as by the tenant, and so is moving the one that provisions to
such an issuer. `Provision` writes a way in, and what makes that safe on a key a
directory's cloud presents is that it lets in nobody the organisation had not: at
an open door, a key that leaked would name its holder's own account and sign them
in. A door of the organisation's own that lets anybody sign up is the same, and
roster cannot tell it apart -- do not mark one.

The endpoint works on a few requests of a tenant's directory at once and has
the rest wait -- four, unless `scim.concurrency` says another number -- which is
what a directory that sends a dozen at a time meets, and nothing it has to be
told. They are counted for each tenant, by the tenant the key is of, since the
reason they are few is that the rate a tenant's callers are held to is shared
with that tenant's people signing in: one tenant's directory in the middle of a
burst holds no other tenant's back. Asking roster who a key is, for a key not
remembered, is held to the same number for the whole process, since no tenant
is known until it is asked. A number below nought is refused at start.

A request's headers have ten seconds to arrive and 64 KiB to be said in, and a
connection may sit idle two minutes, as at the account app, the Login App and
roster's own `server.http`, `control.http` and `admin.http`. A body is read once
the key is accepted and before a turn is taken, so one that is slow to come
holds nothing anybody else waits for: it has thirty seconds and a megabyte, and
is answered `408` or `413` past them. Nothing of a body is read under no key or
a key nobody has: that is `401`, at once, and the connection ends with it.

### Entra

On the enterprise application, *Provisioning*, *Automatic*:

- **Tenant URL**: the public name the proxy answers at, with `/scim/v2`.
- **Secret token**: the key `provision` printed.
- **Mappings**: `externalId` from **`objectId`** -- the default is `mailNickname`,
  which is a name and not the identifier a sign-in carries, so a person
  provisioned under it would never be the person who signs in. `userName` from
  `userPrincipalName` is how somebody already here is found. Leave `displayName`
  mapped only if names come from the directory: a tenant that keeps names in Slack
  takes it out, and the directory then writes none.
- **Provision Microsoft Entra ID Groups**: on, as it is by default, where the
  groups assigned to the application should be groups here; its mappings are
  left as they are -- `displayName`, `members`, and `externalId` from `objectId`.
  Off, an assigned group still brings its members in as users and makes no
  group.
- **Scope**: the users assigned to the application. A group assigned to it brings
  its direct members and not the members of groups inside it: Entra does not
  follow nesting.

*Provision on demand* with one person is the check before turning it on.

### Microsoft's validator

Microsoft publishes a SCIM validator, and it is a page it hosts
(`scimvalidator.microsoft.com`): the endpoint's address and a key go into a
form, and a person reads the result. Nothing of it runs in CI. What it asks is
published request by request, so the same questions are asked here on every
change (`TestWhatMicrosoftsValidatorAsks`), and the page is for what its
tutorial does not say -- once, against a deployment. Two things to give it:

- **By *Discover schema*.** `/Schemas` lists the attributes this keeps a value
  of its own for and no other, which is what the validator takes it to mean.
  All five discovery routes -- `/ServiceProviderConfig`, `/ResourceTypes`,
  `/Schemas` and one of each -- take the key as every other route does: `401`
  without one, and `409` where the key's tenant has no connection that
  provisions.
- **A GUID for `externalId`**, where the connection names people by `oid`: the
  value it makes up is not one, and a person made under an `externalId` no
  sign-in could carry is refused.

A `userName` is answered lowered, as an address is kept. Whether the validator
compares one without regard to case is one of the things its page is for. An
`externalId` that is a GUID is answered in small letters too, where the
connection names people by `oid`: it is kept and found in the one spelling a
sign-in says, so one sent in capitals is the same person, read back as Entra
writes an `objectId`.

**What the page sent is kept, and asked again on every change.** Each time it
is run against this endpoint, the requests it made become a file under
`scim/testdata/validator`, and `TestWhatMicrosoftsValidatorSent` replays every
one of them and holds each to what the page wanted -- the status roster
answered where the page took it, and the one it wanted where it did not. So
what a run found is found once:

```sh
./scripts/scim-check.sh --fixture scim-check/requests.jsonl > scim/testdata/validator/2026-11-14.jsonl
```

and then `wants` (a status) or `finds` (how many a list holds) is added by hand
to the rows the page's report failed. The first run, 2026-11-14, sent what its
tutorial does not say: one number under every `type` there is, a `manager` who
is a word and nobody's id, `"primary": "true"`, a PATCH whose `Operations` is an
empty list, and a dozen creates in the same few milliseconds -- which is how it
runs its tests, and what `TestTheValidatorAsksAtOnce` asks.

The second, the same day, got as far as reading its answers, and what it found
there no status says:

- **A group with anybody in it was "not the schema of a group".** Its members
  were written `$ref` first, as a map's keys sort, and an object that begins
  with `$ref` is how Json.NET -- which the page's own report is written with,
  `$id` on every object of it -- says *a reference to another object, and
  nothing else*. A reference is written `value` first now, as the RFC's
  examples have one, for a member and for a manager; and the replay holds every
  answer of every run to it.
- **An address of no type was looked for, and not found.** The page makes a
  value up for each `type` a schema names. `/Schemas` named six for a number
  and none for an address, so it sent an address of no type, asked for it back
  by `emails[type eq ""]` and by `emails[primary eq true]`, and found neither
  in an answer that says `"type": "work"` and a `primary` that is a boolean.
  The schema names the one type an address is said under, `work`, and no
  longer lists a `primary` it keeps no value for; and an answer has one `work`
  address, the one the directory said, with any other of theirs as `other`.
- **A manager it makes up is nobody, and is not kept.** It creates a person
  with a word for `manager` and looks for the word in what it reads back. Who
  somebody reports to is a relation between two people here, so a word that
  names nobody is said in the log and not kept -- which the page's *Create a
  new User* reports, and is the one test of its that is not passed. Its tests
  of a manager who is somebody -- added, replaced, removed -- pass.

  **Decided, and not an oversight.** Nothing in roster would read the word: no
  rule, no lookup, nothing but the answer it would be echoed in, and a place to
  keep a value for a test to read back is the data model following a protocol's
  tool. The RFC asks for none of it -- `manager.value` is *the "id" of the SCIM
  resource representing the user's manager*, and whether a reference has to
  name something is the provider's to say (RFC 7643 §2.3.7, *MAY choose to
  enforce referential integrity*). Nor does Entra send one: it makes people
  first and links who they report to in a later update, once both are there.
  The page fills every attribute of its list with a value it makes up, which is
  where the word comes from, and its list is its user's to edit: taking
  `manager` out of it on the *Attributes* tab is how a run is made to say
  nothing about this.

The third, the same day, **passed every test of its but that one**: 30 of 31,
and *Create a new User* failed for the made-up manager and for nothing else. It
read the group with two people in it and took one out (`members[value eq
"…"]`), which is what says the order a reference is written in was what stood
in its way. And told an address is somebody's `work` one, it wrote and read
addresses the way Entra does -- `emails[type eq "work"].value`, with no
`primary` -- so what it asks of an address is now what a directory asks.

**Nothing on its *Settings* tab is changed.** What it starts with is what
roster does: *Supports Deactivation* and *Supports Delete* for a user, *Supports
Delete* for a group, and no *Verbose PATCH*.

**Somewhere for it to call** is `scripts/scim-check.sh`, and the workflow
`scim-check` that runs it on a runner, by hand: *Actions*, *scim-check*, *Run
workflow*. It stands a roster up from nothing with a tenant nobody is in, puts
it behind a Cloudflare tunnel, and prints what to do next -- the five steps at
the page, with the address and the token to paste -- then waits, and ends by
itself three minutes after the page's tests were asked: ten after the last
thing it is asked before that, which is a person at a form. **Nothing is set up
beforehand and nothing is remembered between runs**: the tunnel is one
Cloudflare gives without an account, and the token is made up by the run.

Two things stand between the tunnel and roster's listener, in one process:

- **The token pasted into the page is not roster's key.** It is one the run
  made up. The tenant's key is minted on the runner and never leaves it: what
  the tunnel reaches takes the first and forwards the second. The token is in a
  log anybody may read, so anybody may ask while the run is up -- of a roster
  with nobody in it, on a runner that holds no secret -- and what stands in
  front takes no request larger than roster would read, and keeps no more than
  a page run a hundred times over.
- **Every request and its answer is kept**, without either token, and left as
  the run's artifact. That is what a fixture is written from, where the page
  said something its tutorial does not -- from the requests that are the
  page's, since anybody's may be among them.

One thing is added to what the page sends: an `externalId` on a person made
without one. roster refuses that, a directory always sends one, and the page
sends only what its form was given; what it sent is kept as it sent it.

Where the page will not call a name under `trycloudflare.com`, the environment
`scim-check` may hold a Cloudflare API token (`SCIM_CHECK_CF_API_TOKEN`;
*Cloudflare Tunnel: Edit* on the account, *DNS: Edit* on one zone) and, as
variables, the zone's name and identifier and the account's
(`SCIM_CHECK_ZONE`, `SCIM_CHECK_ZONE_ID`, `SCIM_CHECK_ACCOUNT_ID`). A tunnel
and a record `scim-check-<made up>.<zone>` are then made for the run and taken
away when it ends. What that costs is a secret on the runner the tunnel
reaches, and one that can write any record of the zone: the environment is of
`main` alone, and the zone is one kept for this.

## What it does with a person

| SCIM | roster |
| --- | --- |
| `id` | `Holder.id` |
| `userName`, `emails` | an `Email` row, written **unverified** when they are made, and what the directory last said after that (`Holder.directory_address`); a lookup by `userName` finds a person by any address of theirs, or by the one it last said. Answered, one address is their `work` one and the primary -- the one a directory said, which is what it reads back by `emails[type eq "work"]` -- and any they have here beside it are `other` |
| `externalId` | their `Identity` at the provisioning connection when they are made; written onto somebody already here, kept as said and believed by nothing (`Holder.directory_subject`) |
| `userName` | what the directory looks them up by, kept where it is not their address (`Holder.directory_name`) |
| `displayName` | SCIM display name. When omitted, `name.formatted` can supply it |
| enterprise `department`, `employeeNumber` | SCIM department and employee number |
| `title` | SCIM title, from the core User schema |
| enterprise `manager` | a `Relation` from them to their manager, labelled `manager` |
| `preferredLanguage`, `locale` | SCIM locale, returned as `preferredLanguage`. In one User or one PATCH operation, `preferredLanguage` wins when both are present. A later operation can change or remove the value by either name. |
| `timezone` | SCIM time zone, a name the time zone database knows, or the User is refused `400 invalidValue` |
| `phoneNumbers` | a `Phone` row each, one number a kind (`type`) |
| `active` | a suspension of the directory's, and its lifting |

**The directory owns its SCIM observation.** Roster creates a managed
[SCIM profile provider](profile-providers.md#scim) for the connection
when provisioning is enabled. The first push starts with empty directory
fields. Every profile value already stored in Roster stays where it was.
An update replaces only the fields it sends. A `remove` clears only the
directory value. SCIM responses return what the directory supplied, even
when another provider supplies the name that a person sees on screen.

What it sends that is not kept here --
a postal address, a nickname -- is answered as accepted and written to the log.
An attribute written behind its schema's URN, as RFC 7644 §3.10 allows --
`urn:ietf:params:scim:schemas:core:2.0:User:active`, in a path or as a key of
an operation with no path -- is the attribute it names, and so for a group's
`displayName` and `members`; one behind a URN nothing here is kept of is not
kept, and said.

**A number is written, and replaced when it changes.** The people a directory
provisions hold nothing, and a number is written onto somebody by whoever holds
at least what they do ([entity.md](entity.md) § *Phone*) -- so of what a
directory says about a person who exists, a number is the one thing its word
moves. **Not of somebody who holds more than the directory's key does**: a
tenant's administrator, somebody bound a role. Their number is theirs and their
tenant's to write, as their address is; what the directory says of it is said
in the log (`scim: a number was not kept`, `scim: a number was not taken
away`), left as it is, and the rest of the request is written.

A PUT that omits `phoneNumbers` or sends `null` leaves the numbers alone. A list
on a whole User replaces all numbers, so an empty list clears them. A PATCH
sets or removes the kinds it names. Removing `phoneNumbers` as a whole clears
every kind, including those added earlier in the same PATCH. Only numbers
set after that survive. One number said for two kinds is kept as both
-- a mobile that is also where a desk rings, and Microsoft's validator says one
for all six -- and each is answered. What a directory sends in that field that
is not a number is said in the log and refuses nothing.

**Who somebody reports to is a relation, and one word.** roster keeps who one
person is to another and reads none of it ([entity.md](entity.md) § *Relation*),
so `manager` is a `Relation` from the person to their manager that says
`manager` among its labels: the word this endpoint writes and the LDAP front
reads. One at a time, as a directory says it -- a new manager replaces the old
-- and a row somebody else also wrote into has the word written into it and
taken out of it, in one write, and keeps its identifier and what else it says;
one that said `manager` alone is erased. Where that row changed between the
endpoint's read and its write, nothing is written and the answer is `409`; sent
again, the word is written beside what is there now. Where it was erased in
between, the request goes on: there is no word left to take out, and a new
manager is a row that says `manager` alone. A key minted before the endpoint
called `RelationService/Update` has such a row erased and made again with all it
said, which loses what somebody else wrote where the request ends between the
two; the log says so, once a request, and `provision` mints a key that does not.
A manager who is nobody here is said in the log and refuses nothing.

**A manager is shown while the endpoint speaks of them.** One the directory
deleted, or somebody erased, is not named as anybody's `manager`, the relation
stays as it is, and an operator bringing them back brings the reference back;
one who is suspended is still named. That is asked with nothing personal, as
`members` is, so a relation an operator wrote to a row that is no person would
be named, though a read of it is `404`; nothing the endpoint does writes one.

**A `userName` that is not their address is kept, and they are found by it.** A
directory says two things that are each an address in shape: what it looks
somebody up by, and where they are written to -- Entra's `userPrincipalName`
and its `mail`, which differ wherever an organisation's sign-in name is not its
mail alias. The second is their `Email`. The first is kept beside them
(`Holder.directory_name`) from the request that makes them, since the lookup
that comes next is by it; a `userName` that is no address at all, which is what
some directories send, is kept the same way.

**One thing a person is called.** A `displayName` is that. A `name.formatted` is
read as it where a directory says no `displayName`, and is not a second name
kept beside it -- so `/Schemas` does not list `name`, and a directory that says
both, differently, is taken at its `displayName`.

**A changed address or `externalId` is kept, and not followed.** An address and
an identity are a person's ways in -- a link is mailed to one, a sign-in is the
other -- and they move by the person or an operator, never by a key a
directory's cloud presents. But a word that is dropped is a drift nobody sees.
So what the directory says is kept beside the person as it said it
(`HolderService.Tell`), where no rule reads it and nothing signs in by it, and
the directory is answered with it: the User reads back as written, and a lookup
by a `userName` it changed finds them. The admin console shows where it is none
of somebody's addresses. Once an operator gives them the address and it is the
first of theirs, nothing is kept beside it.

**Somebody already here is matched, not made again.** A directory looks a person
up before it creates them, and the people a tenant had -- signed in already, or
entered by an operator -- are found by their address. A create for an address or
an `externalId` somebody has is refused as `uniqueness`, which is what tells a
directory to match instead. **But a create that meets the person it was
making finishes them.** A create is `Provision` and then the name the directory
looks them up by, where that is not their address; one cut between the two
leaves somebody the lookup by that name does not find. So where the
`externalId` and the address find the same person and the `userName` finds
nobody, they are told the name -- after an `active: false` the create says --
and the answer is `201` with them as they are, nothing else of the body
written. Anything else that finds somebody is `409`, a second create of the
same User among them.

**Found by the address roster has, which is not always what the directory calls
them.** The lookup is by `userName`, and a directory whose `userName` is a
sign-in name (`kim.lee@corp.contoso.example`) while its mail is the address
kept here (`kim@contoso.example`) finds nobody, then creates, and is refused
for the address: `409`, every cycle, with nobody matched and so nobody for
`adopt` to list -- unless they sign in through the connection already, as its
`externalId`, which is a create finished as above. Either end mends it -- the directory maps `userName` from the
attribute that is the address here, or an operator gives the person the other
address (`roster email add`), after which the lookup finds them.

**Whoever already signs in through the connection is the directory's from its
first cycle.** They have an identity at it, which is all *speaks for* asks, so
its first `active: false` is subject to [SCIM protection](#scim-protection) and `adopt` has
nothing to list of them. Until they next sign in they are read back under the
subject their identity has: where the connection moved from `sub` to `oid`, that
is the old one, and the directory's `externalId` for them is kept beside it and
answered once the sign-in moves the identity.

**Whoever does not is matched, and matched is not linked.** Entered by an
operator, or signing in another way: the directory writes its own id onto the
person it found, and that is an identity written onto somebody who exists, the
write its key is not given. So it is kept and believed by nothing, and they are
somebody the directory does **not** speak for -- its `active: false` and its
`DELETE` are refused, `403`, on the day they leave. They are linked by signing
in through the connection, where `login.enrol` matches by address (`expected`,
`enrolling`) -- unless they hold more than the front door does, which every
administrator does, and whom the door may not link -- or by an operator at the
box, which is how those are linked, with `adopt` or `roster identity add`:

```sh
roster --as admin scim adopt --tenant contoso                                  # who, their address, what the directory calls them; and the list's digest
roster --as admin scim adopt --tenant contoso --confirm contoso --of <digest>  # and link them, the list believed
```

The list is where a pair that does not belong together is seen before it is
written -- believing it is a decision about a way into somebody's account, which
is why it is made there and not by the directory. So what is linked is the list
that was read: the first run says its digest on standard error, and the second
links that list or nothing. Where the directory said anything in between --
somebody new on it, an address or an id that moved -- it writes nothing,
prints the list as it is now with its digest, and fails, for it to be read
again. It is the whole list or none of it. The endpoint says so in its log the
first time a directory names somebody it matched, and the admin console says it
on the person. Run it after a directory's first cycle, and again when the log
says so.

The list is of people. A holder an app acts as (`roster app install`) is nobody
who signs in -- one a nomination names, and one whose row says it is no person,
as above, which an app's still does after it is uninstalled -- so one the
directory said an id for is left off it and never linked, and a sentence after
the list names it. Nor does a directory say
anything of its own holder: `Tell` of the caller's own row is refused. Nor of a
holder whose row says it is no person: `Tell` of a front door's or an app's is
`FailedPrecondition` at a port.

**An account at the connection is not somebody's own to write.** Anywhere else
a person may write an account at a provider onto their own row through a front
door that vouches for it, and roster checks nothing more about it
(`IdentityService/Attest`, in the tenant's `self-service` role). At the connection a directory provisions through, that row is who the
directory means: it finds its user by `externalId` through it and speaks for
whoever has one. Somebody who wrote a colleague's id onto their own row would
be that colleague to the directory -- found by its lookup, the reason creating
the colleague is refused as taken, and the row its `active: false` and its
groups land on. So there the write takes `IdentityService/Add` held **across
the tenant**: a front door, which links somebody it saw the provider sign in;
an administrator; `adopt` above. A person's own is refused, and so is the
account page's *connect* for that connection, which is made as them.

**From when the connection provisions, and not before.** A row somebody wrote
on their own account while the connection did not provision is not refused
after the fact, and nothing on an identity says who wrote it: it is who the
directory means from its first request. `roster scim provision` lists nothing
of them. So before a tenant's connection is marked, whoever turns provisioning
on reads the tenant's accounts at providers (`roster identity list`; each says
its provider) for the ones at that connection, beside what the directory calls
each of those people, and a tenant that does not want one written in the
meantime takes `IdentityService/Attest` out of its `self-service` role first.

**Nor theirs to take away.** The same row is what makes somebody one the
directory speaks for. Somebody it made, who also has a password, could
*unlink* the account it made them by, and from then on its `active: false`
was refused, `403`, and its lookup found nobody: they had taken themselves out
of its hands, and went on signing in after it said they had left. So an erase
there, the account page's *unlink*, and a move to another subject
(`IdentityService/Resubject`) each take their verb held **across the
tenant** by a binding -- an administrator; for the move, a front door at their
sign-in -- and not the person's own doing, nor a grant made in a site. The
directory's own word that somebody has left removes no account, and is heard
as before.

**Leaving.** Once [SCIM protection](#scim-protection) permits it,
`active: false` suspends them -- the same suspension `Disable`
writes, refused everywhere -- and `active: true` lifts it. A request is not
all or nothing, as RFC 7644 §3.5.2 would have a PATCH: the endpoint writes it
through roster in several calls and nothing takes back the ones before a
refusal, so `active: false` is written first and stands though what was said
beside it is refused, and `active: true` is written after the rest, so a
request that is refused lets nobody back in. `DELETE` suspends them
and keeps the row: what becomes of it is an operator's decision, and the endpoint
speaks of them no more. A re-hire with the same address is refused as taken until
an operator brings them back -- `roster --as admin holder enable @contoso/dave`
-- after which the directory finds them again, and they are who they were.

**An erase is not something the directory hears.** Somebody erased here -- by an
operator, or by themselves -- is somebody it no longer finds, and making them
again is refused as taken, since an erase leaves their identity and their address
where they were. It fails for them every cycle until they are forgotten -- or
until an administrator erases the identity and the address they left
([operating.md](operating.md) § "Destroying somebody, which an erase does not")
-- and then makes them again, as somebody new. So an operator unassigns a person
in the directory before erasing them here, and the people a directory provisions
do not delete their own account, whatever their tenant offers
(`MeService.Leave`).

**A filter is one attribute, `eq`, and one value**, which is what a directory
asks before it writes. Of a person: `userName`, whoever the directory last
called that (`Holder.directory_name`), else whose address it is, else whoever
it last said the address of (`Holder.directory_address`); `emails.value`, or
`emails[type eq "work"].value` or `emails[primary eq true].value`, the same
without the first; `externalId`, whoever has that account at the connection,
else whoever the directory said it of (`Holder.directory_subject`); and `id`.
Of a group, among the ones it made: `displayName`, without regard to case,
`externalId` and `id`. Any other is `400 invalidFilter`.

**A list with no filter is the people who sign in through its connection.**
A holder whose row says it is no person is not among them: one that carries
`roster.declared`, a front door's, or `roster.app`, which `roster app install`
writes on an app's (`rstr.Holder.NoPerson`, the test the directory asks too,
[ldap.md](ldap.md)). `GET /Users/{id}` of one is `404`, no page and no filter
answers it, and a write that names it as a member is refused as one naming
nobody. Both `startIndex` and `totalResults` count the people the endpoint
can show. An app with an account at this connection takes no place in that
order. The labels that identify a machine are read with the page of accounts,
so counting leaves at most one access record per page of accounts. Somebody
erased between counting and reading the page is skipped.

Each User includes every address, even when roster returns them in several
pages. The primary address appears first and only once. If a later page of
addresses cannot be read, the request fails so the directory can try again.

**The directory lifts its own suspensions and no other.** It is one way: it never
hears that an operator suspended somebody, and restarting its provisioning says
`active` for everybody in scope. So `Holder.directory_standing` says whose a
suspension is,
`Activate` refuses an operator's, an operator's `Disable` or `Enable` makes a
suspension theirs, and somebody the directory deleted is an operator's to bring
back ([operating.md](operating.md) § *Stopping somebody*).

## SCIM protection

**A held departure can leave somebody with access.** Monitor the warning
`SCIM suspension held for review` and route it to the on-call operator. Open
**Tenant settings → SCIM protection** in the admin console. The first
warning for each decision links to that tenant. An unchanged retry updates
the last delivery time and retry count. The decision and its history remain
available even if the process stops before the warning reaches the log.

### Choosing the limits

Every tenant starts with a rolling ten-minute window, a maximum of five
people and a cap of 10% of people linked to the provisioning connection.
Use the smaller allowance. The percentage rounds down with a minimum of one.
With 40 people, four routine suspensions fit. The fifth gets HTTP 409 and a
review ID, and puts the tenant on hold. With 100 people the sixth does.
Count distinct people whose suspension committed in the window, including
approved departures once applied. A suspension keeps the link, so it cannot
shrink the population. The count spans connections in the tenant.

Measure the busiest legitimate offboarding period and choose a window long
enough to cover a provisioning burst. Set the maximum to bound the number
of mistakes a person on call can handle and use the percentage to protect
small directories. The window can be one minute to 24 hours, the maximum
one to a million and the percentage 1 to 100. Editing these limits or
waiting out the window leaves an existing hold in place. A resume also
preserves the count. Another departure over the limit trips the guard again.

The guard runs on PATCH, PUT and DELETE. A held request changes none of the
holder's attributes, even when it also updates a profile. A previously
unlinked holder still gets 403. A new person arriving inactive starts out
inactive in the same transaction. Creation, retries, an already inactive
person and manual suspensions use no places. Other updates and valid
reactivations can proceed during a hold.

With Entra, also configure [accidental deletion prevention](https://learn.microsoft.com/en-us/entra/identity/app-provisioning/accidental-deletions?pivots=app-provisioning)
and its notification address. Entra sees the provisioning cycle. Roster
sees individual requests. Verify a scope change with a small assignment
before widening it. Microsoft's validator intentionally cycles through
several departures. Its disposable test tenant in `scripts/scim-check.sh`
uses a separate 100% limit.

### Reviewing a hold

1. Pause the mistaken sync and check the filter, assignments and affected
   people at the source. Check **Applied** separately. A corrected sync
   can lift directory-owned inactivity. An operator's suspension stays in
   place, including one made later. Review directory deletions individually
   before enabling anybody.
2. Select the mistaken **Held** requests and discard them. For a legitimate
   departure, select the exact requests, check the confirmation count and
   approve with a reason and an expiry of 1 to 60 minutes. Up to 100 reviews
   may be decided together. A protected administrator requires the individual
   operator path below.
3. Ask the directory for a fresh sync of approved departures before expiry.
   Roster never queues a SCIM body for replay. Approval permits one fresh
   request matching the person, connection, link and action. A change to
   the relevant rows or policy requires fresh review. Check for HTTP 409
   and the review ID in the provisioning log. Do not rely on automatic retries.
4. When no review or approval is outstanding, explicitly resume and run the
   corrected sync. Check **Resolved** for discards, expirations and replaced
   requests. Confirm the resulting access for each intended departure.

### Recovery administrators and urgent departures

Only a deployment operator can designate an existing eligible administrator
by holder UUID. Designation grants no roles. There is no automatic selection
or required minimum. Aim for two accounts outside SCIM with direct
tenant-wide grants. An administrator needs an active grant across the
tenant, no scheduled end and a sign-in independent of the provisioning
directory. Check the admin console for a lost grant or unavailable path.
A second issuer can still depend on the same upstream directory.

Test the alternate sign-in with the directory unavailable, including the
required factors, and verify that an administrator can open the review
page. Record a successful drill only after doing it. Repeat after sign-in
or role changes. A designation continues to block automatic suspension if
eligibility lapses. Losing the last usable administrative path also stops
that request, even below the threshold. Neither case alone puts unrelated
departures on hold.

If somebody must lose access now, use the deployment operator's **suspend**
operation, even for a protected holder. This makes the suspension manual.
Verify the holder UUID and have an independent way back in before suspending
the last administrator. The operator command works on the deployment's
database when tenant sign-in is unavailable.

### CLI and permissions

Start with the revision returned by **inspect**. Each command below shows
an independent example. Replace the sample revision, tenant and UUIDs with
the values just reviewed. A selection uses the review UUID and its own
revision. Read the state again after an aborted decision. Use `--reason -`
to read an explanation from standard input and avoid private details in
shell history. Give the exact `--count` when acting on multiple reviews.

```sh
roster --HAL --as admin scim protection inspect --state held @contoso
roster --HAL --as admin scim protection history --page 0 @contoso
roster --HAL --as admin scim protection configure --revision 1 --reason - --window 10m --maximum 5 --percent 10 @contoso
roster --HAL --as admin scim protection approve --revision 2 --reason - --ttl 10m --count 2 @contoso "$first:1" "$second:1"
roster --HAL --as admin scim protection discard --revision 2 --reason - @contoso "$review:1"
roster --HAL --as admin scim protection resume --revision 2 --reason - @contoso
roster --HAL --as admin scim protection designate --revision 1 --reason - @contoso "$holder"
roster --HAL --as admin scim protection drill --revision 2 --reason - @contoso "$holder"
roster --HAL --as admin scim protection remove --revision 3 --reason - @contoso "$holder"
roster --HAL --as admin scim protection suspend --revision 3 --reason - @contoso "$holder"
```

Grant each method across the whole tenant as needed. Never give the
directory its own approval authority.

| TenantService method | What it permits |
| --- | --- |
| `ScimProtection` | Inspect limits, the hold, recovery readiness and pages of 50 decisions |
| `ScimHistory` | Read SCIM decisions and reasons, including one review's timeline with `--review` |
| `ReviewScim` | Approve, discard and resume |
| `ConfigureScim` | Change the three limits |
| `RecoverScim` | Designate, remove, record a drill or suspend a holder, for deployment operators only |

The history shows the actor, time and reason. One batch decision has a
child per review. A later application has its own event. A control-plane
operator's intent and the data-plane action share a trace. See
[SCIM review retention](operating.md#scim-review-retention).

## What it does with a group

| SCIM | roster |
| --- | --- |
| `id` | `Group.id` |
| `displayName` | `Group.name`; the alias is made from it once, with a suffix where another group has it, and stays |
| `externalId` | the label `roster.directory` on the group |
| `members` | a `GroupMembership` each, for the people the endpoint speaks of |

**The directory's own holder makes the group, and so manages it.** Whoever
makes a group manages it ([entity.md](entity.md) § *GroupMembership*), and that
is all that makes a group the directory's to change: its holder is in each group
it made, holding the manager's role there, and its key holds the writes that
change a group -- who is in it, what it is called, whether there is one --
through that role and through no binding. So the key reaches the groups it made and no other, by the
rule every manager is held to and none of the directory's own.

**The label is how it finds them, and no rule reads it.** A group it made
carries `roster.directory`, holding what the directory calls it. The endpoint
speaks of the groups that carry it and of no other: one an operator made is not
found, not changed, and **not taken over** by a directory naming a group alike,
since handing a group to a directory is deciding who says what its bindings
reach. A create, or a rename, under a name one of the directory's own groups
has already -- or a create under an `externalId` one has -- is refused as
`uniqueness`, *a group here is already called that*; an operator's group is not
among those, and the directory's is made beside it.

**A role may be bound to such a group, or a client shown it, as to any other.**
Nothing is refused a directory's group that is not refused every group. What
follows is the administrator's to know when they do it: the directory's holder
is a member, so it holds what is bound to the group, and the directory then says
who else does -- which is what binding a role to a directory's group is for.

**What it is called follows the directory, and the alias does not.** A rename
writes `Group.name` (`Group.Update`). The alias was made from the first name and
is what a token carries for a client the group is shown to (`GroupExposure`), so
a rename in the directory never changes what a relying party grants on.

**The alias is made by the rule for an address, and may carry a suffix.** It
stops at an `@`, drops the digits it begins with and folds punctuation into a
hyphen, so names a directory keeps apart can make one alias -- `R&D` and `R/D`
are both `r-d`, `Sales@EU` and `Sales@US` both `sales`, `2024 Interns` and
`2025 Interns` both `interns` -- and a group an operator made may have it
already. Where it is taken, the directory's group is made under it with a
hyphen and four letters after (`r-d-k3mq`), as a person whose alias is taken
is. So an operator reads a group's alias in roster -- `roster group list` --
before a relying party grants on it, rather than guessing it from the name.

**Who is in it, as far as the directory is told, is the plain members.** Its
own holder is in every group it made and is no member to it; somebody an
administrator appointed to manage one beside it is theirs to take out. A member
is a person the endpoint speaks of, which is who `GET /Users/{id}` answers --
a group inside a group is not followed, and roster has none. Somebody erased
since, or deleted by the directory, keeps their place in roster as an erase
leaves it, and is not among `members`. Who is listed is asked with nothing
personal, so a read of a group leaves no row of the access record for its
members; what that does not ask is whether a row says it is no person, so a
front door's holder or an app's that somebody else put in the group would be
listed, though a read of it is `404`. Nothing the endpoint does puts one there.

**A list of members is written whole or not at all, and so is the request it is
in.** Every id an `add` or a whole list names is looked up before the request
writes anything, and one that is nobody the endpoint speaks of refuses the
request whole, `400 invalidValue`: a `POST` makes no group, so the corrected one
is not refused as taken; a `PUT` changes no name; and a `PATCH` applies none of
its operations, not the ones before the one refused. A member is named by its
`value`, and one named only by `$ref` or `display`, or by an empty `value`,
refuses it the same way. A `remove` of `members` with no `value` at all, or a
`null`, takes everybody out, as RFC 7644 §3.5.2.2 says; one with an empty list
takes nobody out, and a `replace` with an empty list empties the group.
**Somebody is taken out by their place**, whether or not they can still be read:
a `remove` of somebody erased since takes their place away, and a whole list
takes away every plain place whose holder it does not name, those of people
erased or deleted since among them -- so a restore does not put back in a group
somebody the directory took out of it.

**`DELETE` erases the group.** Whoever manages a group may erase it
([entity.md](entity.md) § *GroupMembership*), and the directory's holder
manages each group it made. So a group it deletes is gone: `404` to every way
of asking afterwards -- read, changed, deleted again -- and in no list, which is
what RFC 7644 §3.6 asks and Microsoft's validator checks; and one made under
that name again is another group, with the alias the first had and nobody in
it. What an administrator bound to the group, or showed a client by it, goes
with it, as with any group erased -- and the erase is held to what every one
is: not a group that hands out what the directory's holder does not hold, which
being in it gives, and not the group the tenant is administered through.

**Where its role does not erase, everybody is taken out and the row is kept.**
A tenant says what its managers do by its `group-manager` role, and one whose
managers do not erase groups keeps the directory from it too; a key minted
before this lists no such method. There a `DELETE` does the most a manager of
that tenant may -- every plain place in the group is taken away, the places of
people it no longer speaks of among them, the group is still answered, and the
log says so -- and what becomes of the row is an administrator's.

## Turning it off

Three things were turned on, and each goes by itself.

**The key**, which stops the directory at once and changes nothing else:

```sh
roster --as admin key list                  # the directory's is @contoso/scim/scim
roster --as admin key revoke <its identifier>
```

Every request after that asks roster is `401`, and every write asks it. What
asks roster nothing -- the discovery routes, and an id that is no id -- is
answered from what the endpoint remembers of the key for up to a minute.
Nobody it suspended comes back and nobody it made goes: they are the tenant's people, as they were. `roster scim provision` again
mints another key -- which is also all a rotation is, the key before it ended
by the same command.

**The mark on the connection**, which says the tenant has no directory. On one
`provision` marked, `provisions: false` under the version read:

```sh
roster --as admin connection get -o json <its identifier>    # `dateUpdated` is the version
roster --as admin connection update <its identifier> '{"date_updated":"…","provisions":false}'
```

For a connection a file declares, `provisions: true` taken out of
`resources.yaml` and a restart. The endpoint then answers `409`, *no connection
of this tenant provisions its people* -- every write at once, since a write
asks again, and a read within the minute it keeps a key's tenant for.

**The listener**: the `scim` component out of the overlay, or `scim.addr` out
of the configuration.

What `provision` wrote stays -- the holder `scim`, its role and the binding --
and holds nothing anybody can use without a key.

## What it says in its log

A directory's own provisioning log is where a tenant reads what happened to a
person. Whoever runs the deployment has this one, and three kinds of thing are
in it.

**What was not kept**, at `INFO`: `scim: not kept here` with the attributes a
write named and roster has nowhere for, by name and never by what a path said
of one, `a number was not kept`, `a manager who
is nobody here, so not kept`. The write went on without them.

**What was refused**, at `INFO`, a line a refusal:

```
scim: refused - method=PATCH path=/scim/v2/Users/01a1dc32-… status=403 detail=the directory speaks for the people who sign in through entra, and this is not one of them
scim: refused - method=POST path=/scim/v2/Users status=409 scimType=uniqueness detail=somebody here already has that address
```

The method, the path, the status, the `scimType` where there is one, and the
words the directory was answered with. The path names a resource by identifier;
a filter is never written, since it holds an address. A `WARN` beside it is the
first time a directory names somebody it matched and could not link
(*And matched is not linked*, above).

**That roster did not answer**, at `WARN`, with why:

```
scim: roster did not answer - method=GET path=/scim/v2/Users err=… tls: first record does not look like a TLS handshake
```

The directory is answered `503` and tries again on its next cycle, so this is
the only place the reason is. That one is `scim.insecure` left out in front of
a listener with no TLS ([operating.md](operating.md) § *One process, or six*).
Where roster answered with a failure that says no more -- `Internal`,
`Unknown` -- the directory is answered `500` and the line is `scim:
unexpected`, at `ERROR`, with the error.

Three answers leave no line: `404`, which a directory is told as a matter of
course -- it looks before every create, and after every delete -- `405`, a path
asked by a method it does not take, and `401`, which anybody who reaches the
listener can cause, a bearer that cannot be a key among them. A key roster did
not accept is in roster's own log, as the call that was denied. Nor does a
request whose asker hung up before it was answered, and nothing is written to
it.

## Switching an existing directory to managed profiles

The server creates the managed definition automatically for existing active
connections on startup. Stop the old endpoint and run `roster scim provision`
again for each affected tenant to rotate the key and replace the directory
role. Configure the new key at the directory before restarting pushes. The
new endpoint needs the two methods in the table below. Review any custom
roles that still grant general holder updates.

Request a fresh sync if the directory only sends changes. Historical profile
values remain local and are never inferred to have come from SCIM.
The display policy stays as configured. Existing assignments and account
standing carry on independently.

## What its key may do, and why not more

| method | what for |
| --- | --- |
| `HolderService/Provision` | somebody new: the person, their identity, their address, in one write |
| `HolderService/Deactivate`, `Activate` | a suspension of the directory's, for people who sign in through the connection |
| `HolderService/Get` | find the holder and read directory identifiers |
| `ProfileProviderService/ReadDirectory`, `WriteDirectory` | read and update only the active provisioning connection's profile data |
| `HolderService/Tell` | what it calls somebody, kept beside them: reaches anybody but its own holder, a front door's and an app's, and is believed by nothing |
| `PhoneService/Add`, `Erase`, `List` | where somebody is reached: written onto whoever holds no more than this key does, which is everybody it provisions |
| `RelationService/Add`, `Update`, `Erase`, `List` | who somebody reports to: a record no rule reads |
| `EmailService/Get`, `List`, `IdentityService/Get`, `List` | finding somebody by an address or an `externalId`; asked of roster itself, every person's addresses and accounts at providers |
| `MeService/Get`, `ConnectionService/List` | which tenant the key is, and its provisioning connection |
| `GroupService/Add`, `Get`, `List`, `GroupMembershipService/List` | making a group, which makes its holder the group's manager, and reading the tenant's |
| `GroupService/Update`, `Erase`, `GroupMembershipService/Add`, `Erase` | what a group is called, who is in it and whether there is one -- on the key, and **not bound**: held in each group it made, and so for that group alone |

**Not `Identity.Add`, not an address written or attested, not `Holder.Add`, not
`Holder.Erase`.** Each of those reaches people who already exist, and `Core.mayReach`
answers yes for everybody who holds nothing -- which is most people. A key a
directory's cloud presents from the internet would then be a way into all of them.
`Provision` writes ways in only into the person it makes in the same breath, so
the ways in a key holding it writes are into the people it makes and no one
else -- and only at the organisation's own door, where the account it names is one the organisation made
(§ *Setting a tenant up*). `Deactivate` reaches
the people who sign in through the provisioning connection -- not an app's holder,
not a front door's.

**What it reaches besides is decided, and is more than the people it makes.**
A directory writes its own profile observations for people in the tenant
and can update reporting relationships. Its standard grant excludes the
general `HolderService/Update` method. It makes groups, manages
the ones its holder made, puts anybody of the tenant in them, and erases them
with what was bound to them. It reads every person's addresses, accounts at
providers and numbers. And the directory is whoever holds these verbs: nothing
ties them to the key `provision` minted, except that only the holder who made a
group manages it. The rules page says each where a tenant reads it
([rules.md](usage/rules.md) § *What a directory may do*).

**Not `GroupMembership.Add` through a binding, nor `Group.Erase`.** Bound, each
reaches every group of the tenant: putting somebody into a group nothing is
bound to is asked nothing else, erasing one is the same, and a group shown to
a client is a permission somewhere roster cannot see. So `roster scim
provision` binds the directory's holder everything in the table but the last
row, and mints a key that lists it all -- a key's own list narrows what its
holder holds, and would otherwise narrow those four away. A key minted before
groups were provisioned here lists none of this, and one minted before a
manager could erase a group does not list that: `provision` again, which is a
rotation.

**So a build that has the endpoint call something more needs `provision`
again**, and the new key pasted where the directory keeps the old. Only
`provision` writes the role and the key; `serve` opens the listener and writes
neither. Until then, a request that needs a method the key lacks is answered
`403` with roster's sentence naming the method -- never `404` and never an empty
list, so a directory does not read it as somebody gone. Three are passed over
instead, and said in the log: a number, who somebody reports to, and a group's
erase (above). A key without `RelationService/Update` alone keeps who somebody
reports to all the same, by the older way (above). And a create whose `userName`
is not the person's address, by a key without `Tell`, makes the person and is
answered `403`.

## Where each fact is

| | |
| --- | --- |
| `scim/` | the endpoint: auth, the routes, the mapping, both PATCH dialects |
| `server/core/directory.go` | `Provision`, `Deactivate`, `Activate`, and who a directory speaks for; `Tell`, and what is kept of what it says |
| `cli/scim.go` | `roster scim serve`, `roster scim provision` and `roster scim adopt` |
| `scim/groups.go` | a directory's groups: which it speaks of, and who is in one as far as it says |
| `server/core/group.go` | why its holder manages the groups it makes, and what a manager may do |
| `cmd/consumers.go` | the `scim:` block |
| `deploy/scim/` | the endpoint in the reference deployment: a component an overlay turns on, and the Service its ingress routes to ([deploy/README.md](../deploy/README.md) § *A directory provisioning people*) |
| `compose.yaml` | the same endpoint on a desk, `scim`, at `:8092` |

| the promise | pinned by |
| --- | --- |
| a person's whole life at the endpoint, in Entra's order and dialect | `TestADirectoryProvisionsSomebodyTheWayEntraDoes` |
| somebody already here is matched and not made again | `TestSomebodyAlreadyHereIsMatchedAndNotMadeAgain` |
| and is not suspended by their directory until they are linked; what it calls them is kept and believed by nothing | `TestSomebodyMatchedIsNotSuspendedByTheirDirectoryUntilTheyAreLinked` · `TestWhatADirectorySaysIsKeptAndBelievedByNothing` |
| an operator links who the directory matched, from the list they read, or nothing | `TestAnOperatorLinksWhoTheDirectoryMatched` · `TestAdoptLinksTheListThatWasReadOrNothing` · `TestAdoptsConfirmAndItsDigestGoTogether` |
| a changed `userName` is kept and answered, and the address stays | `TestAChangedUserNameIsKeptAndAnsweredAndTheAddressStays` |
| a User appears once across consecutive pages, even among accounts belonging to apps | `TestAUserOccupiesOnePlaceAcrossPages` |
| a User carries all their addresses, including one matched by a filter on a later page | `TestAUserAnswersWithEveryAddress` · `TestAUserIsNotAnsweredWithHalfTheirAddresses` |
| what Microsoft's validator asks, request by request; and `/Schemas` lists what is kept | `TestWhatMicrosoftsValidatorAsks` · `TestTheSchemaListsWhatIsKept` |
| the page itself, run by a person against a roster stood up for it | `scripts/scim-check.sh`, by the workflow `scim-check` |
| what the page sent each time it was, replayed and held to what it wanted; and a dozen creates at once | `TestWhatMicrosoftsValidatorSent` · `TestTheValidatorAsksAtOnce` |
| one thing a person is called, and which | `TestWhatSomebodyIsCalledIsTheirDisplayName` |
| the language kept when both attributes are present | `TestPreferredLanguageWinsWithinOneOperation` |
| clearing numbers by a whole User or an ordered PATCH | `TestADirectoryClearsAllNumbers` |
| a number is written and replaced, one a kind and one number as many kinds as it is said for; and is left where it is somebody's who holds more than the directory | `TestADirectoryKeepsSomebodysNumbers` · `TestADirectoryLeavesTheNumbersOfSomebodyWiderThanIt` · `TestANumberIsSomebodysAsAnAddressIs` |
| who somebody reports to is one relation, and one word in it | `TestADirectorySaysWhoSomebodyReportsTo` · `TestWhatSomebodyIsToSomebodyIsARecordNothingReads` |
| and the word is written into a row somebody else wrote, which keeps its identifier and what else it says; by an older key it is made again, and the log says so | `TestAManagerIsWrittenIntoTheRowSomebodyElseWrote` · `TestAManagerIsNotWrittenOverARowThatMoved` · `TestAManagersRowErasedInBetweenIsNoRefusal` · `TestARowThatSaidManagerAloneGoesWithTheManager` · `TestAKeyThatUpdatesNoRelationStillKeepsAManager` |
| and a manager the endpoint no longer speaks of is not shown, and is again once an operator brings them back | `TestAManagerTheDirectoryDeletedIsNotShown` · `TestAPageAsksAboutAManagerOnce` |
| a key minted before a method was added goes on provisioning without it | `TestAKeyMintedBeforeNumbersWereKeptStillProvisions` |
| and a request that needs a method the key lacks is `403` naming it, and nobody is said gone; the table above is what the key lists and the role holds | `TestAKeyThatLacksAMethodIsRefusedAndNobodyIsSaidGone` · `TestTheEndpointsKeyIsTheManualsList` |
| the directory lifts only its own suspensions | `TestADirectoryLiftsOnlyItsOwnSuspension` · `TestTheDirectoryDoesNotLiftAnOperatorsSuspension` |
| its key writes a way in only into the people it makes | `TestADirectoryMakesPeopleAndOnlyNewOnes` · `TestTheEndpointTakesATenantKeyAndNothingElse` |
| and what else it reaches: its own profile observations, anybody into a group it made, everybody's addresses, accounts and numbers; and the directory is whoever holds the verbs | `TestADirectorysKeyWritesOnlyTheDirectoryProfile` · `TestADirectorysKeyPutsAnybodyOfTheTenantInTheGroupsItMakes` · `TestADirectorysKeyReadsEveryPersonsAddressesAccountsAndNumbers` · `TestTheDirectoryIsWhoeverHoldsItsVerbs` |
| and makes them only at the organisation's own door | `TestADirectoryProvisionsThroughItsOrganisationsOwnDoor` |
| somebody erased is neither found nor made again until forgotten, or until an administrator erases the identity and the address they left, and its people do not leave on their own | `TestSomebodyErasedHereIsNeitherFoundNorMadeUntilForgotten` · `TestSomebodyTheirDirectoryProvisionsDoesNotLeaveOnTheirOwn` |
| a group's whole life at the endpoint, in Entra's order and dialect | `TestADirectoryProvisionsAGroupTheWayEntraDoes` · `TestAGroupsMembersAreSaidTheRFCsWayToo` |
| its key changes the groups it made and no other | `TestADirectoryChangesTheGroupsItMadeAndNoOther` · `TestADirectorysKeyIsMintedForOneTenantAndOneConnection` |
| a list of members naming nobody here refuses the whole request, and nothing of it is written | `TestARefusedListOfMembersChangesNothing` · `TestAGroupRefusedForItsMembersIsNotMade` · `TestAGroupRefusedForItsMembersKeepsItsName` · `TestAPatchRefusedForOneOperationAppliesNone` |
| a group it deletes is erased, as its manager may, and where its role does not go that far is emptied and kept | `TestADirectoryDeletesAGroupAsFarAsItsRoleGoes` · `TestWhoeverManagesAGroupMayEraseIt` |
| the mark `provision` wrote comes off with `connection update` | `TestTheMarkProvisionWroteComesOffByConnectionUpdate` |
| where a deployment turns it on, the endpoint reaches roster | `scripts/cluster.sh` and `scripts/hydra.sh`, *the directory's endpoint, asked by a key nobody minted* |
