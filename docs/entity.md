# The entities

roster is forty-one tables and the arguments for why each is a table. This
file is the map: the shape they make, and a paragraph on each.

It is **not** where the reasoning lives. Every entity is declared in a `.proto`
under `proto/`, and those carry the argument at length -- why a row rather than
a column, why a timestamp rather than a flag, what was tried first. What is here
is short enough to read in one sitting and points at them.

`docs/position.md` is what roster is for and where it stops. `docs/roadmap.md`
is the order it was built in.

## One story, told forty-one times

Every entity below ends with a line or two about the same deployment, so that
what a row is **next to** is visible from its own section. Read them in order
and they are one walkthrough; read one and it names its neighbours.

The cast is the one the tests use:

| | |
| --- | --- |
| **contoso** | a customer of this deployment, and **fabrikam** is another one |
| **seoul**, **frankfurt** | the two places contoso runs the product |
| **alice** | somebody at contoso, who signs in with a password |
| **erin** | a contoso engineer, who arrives from contoso's Entra |
| **admin** | not at contoso at all — whoever runs this deployment, and the only one of the four who uses the admin console |

Nothing contoso writes is visible to fabrikam, and that is the first fact rather
than a feature: the wall is the only thing here that is never negotiable.

## The shape

Three rows are load-bearing and everything else hangs off one of them.

```mermaid
flowchart TB
  T(["🏢 Tenant<br/>the wall between customers"])
  S(["📍 Site<br/>the wall inside one"])
  H(["👤 Holder<br/>who a request is from"])

  T --> S
  T --> H

  W["ways in<br/>🔒 Credential · 🪪 Identity<br/>📧 Email · 🔑 ApiKey · 📛 Badge"]
  B["with a clock on them<br/>🎫 Delegation · ⏳ Continuation<br/>✨ Link · 🍪 Session"]
  M["what they may do<br/>📜 Role · 🔗 Binding<br/>👥 Group · 🫂 GroupMembership · 📣 GroupExposure<br/>🎽 Team · 🏅 TeamMembership"]
  K["what is kept of them<br/>📞 Phone · 🤝 Relation · ✍️ Consent"]
  F["the front door<br/>🌐 Host · 🔎 HostProof · 🎟️ Nomination<br/>📮 MailDomain · 🔌 Connection"]
  R["the record<br/>📖 Audit · 👁️ Access · 📤 Outbox<br/>🗄️ Archived · 🧾 Owed · 🔏 RowSeal<br/>🏷️ StoreMark"]
  SM["🚩 SiteMembership"]

  H --> W
  H --> B
  H --> M
  H --> K
  S -.->|narrows| M
  H --> SM
  S --> SM
  T --> F
  H -. "recorded in, by identifier<br/>and never by foreign key" .-> R
  T -.-> R
```

**🏢 `Tenant` is the wall.** Every read is narrowed by it, and no row may open
it: there is no binding that makes somebody see another customer.

**👤 `Holder` is who.** A credential resolves to one, the trail names one on
every line, and more foreign keys point at one than at anything else.

**📍 `Site` is the second axis.** A tenant is the wall between customers and a
site is the wall inside one -- a factory, a region, an environment. An entity
that names a site at field 3 is narrowed by both.

The dashed arrows are the exception worth knowing about. 📖 `Audit` and
📤 `Outbox` hold `tenant_id`, `actor_id` and `object_id` as **plain columns and
not foreign keys**, because the trail has to outlive the rows it names -- a
foreign key would mean either that a tenant can never be destroyed, or that
destroying one destroys the record of what was done in it.

## Tenancy

```mermaid
erDiagram
  "🏢 Tenant"  ||--o{  "📍 Site" : "is divided into"
  "🏢 Tenant"  ||--o{  "👤 Holder" : holds
  "📍 Site"    ||--o{  "🚩 SiteMembership" : ""
  "👤 Holder"  ||--o{  "🚩 SiteMembership" : "is in"
  "👤 Holder"  ||--o{  "📞 Phone" : "is reached at"
  "👤 Holder"  ||--o{  "🤝 Relation" : "is something to another"
  "👤 Holder"  ||--o{  "🤝 Relation" : "and another to them"
```

### 🏢 `Tenant` — the wall an app is divided by

payday's rather than each app's, because everything that reads a request reads
it: the wall narrows every query by it, the trail stamps it, a rate limit counts
against it. Its `alias` is unique across the whole deployment, so
`@contoso/arm-01` says which tenant before it says which row. Unlike 👤 `Holder`
payday declares its erase **hard**, with no `date_erased` to stamp, and roster's
overlay switches it off: every row of a tenant is keyed to it, so the row cannot
go while anything of it is there, and `TenantService` has no `Erase`. A tenant leaves by being closed and then destroyed, and the row
stays (below).

It carries one thing an operator decides about itself: `config.password`, which
is whether a password is a way in here. A fact rather than a screen setting --
roster refuses one for a tenant that says no, on every path that ends in
`Vouch.Verify` and on the recovery link that would hand one over. **Unset is
yes**, so a tenant that has never said keeps what it had. And `config.enrol`,
who a sign-in through a provider may make a person of here -- `invited`,
`expected`, `domains` or `enrolling` -- which narrows the front door's own
`enrol` and never widens it; unset is the front door's. `domains` makes a
stranger a person only where their verified address is at one of the tenant's
📮 `MailDomain` rows and that row routes to the 🔌 `Connection` they arrived
through. And `config.routed_only`, off unless said: whether somebody with a
proved address at such a domain signs in through its connection only, and is
refused every other connection and a password. And `config.second_factor`, off
unless said: whether a password signs nobody in without a second factor beside
it, so that somebody with none sets an authenticator app up in their sign-in.
And `config.recovery_codes`, off unless said: whether its people may keep
recovery codes. And `config.recovery_link`, unset nothing: the kinds that
finish a recovery link for somebody who owes a second proof.

And how far it has got in leaving (#98): `date_closed`, after which nobody of it
gets in; `date_destroyed`, after which nothing of it is left but this row, which
keeps its alias for a while so that nobody else can be that name; and
`date_held`, an operator's hold: the tenant is not destroyed and nobody of it is
forgotten on a clock while it is there, and the trail keeps what it has of the
tenant. It does not stop somebody of the tenant being forgotten by name, whose rows
go and whose trail lines stay, nor the tenant's grace running out. Written by
`TenantService.Close` and `Restore`, `roster forget` and `roster hold`, and by
nothing else. [operating.md](operating.md) § "A tenant leaving".

> **contoso** is a `Tenant`, and so is **fabrikam**. Every row below hangs off
> one of them, and a read made in contoso cannot answer with a row of fabrikam's
> -- not because a rule says so on each table, but because the predicate that
> narrows every query is this one edge.

### 👤 `Holder` — who a request is from

The row `cmd.Resolver` turns a credential into, and the row the trail names on
every line it writes. Its `tenant` edge is immutable: moving somebody between
tenants is not a field write, since their whole trail was stamped with where
they were. Erased **softly**, because a deleted holder would leave the trail
saying who while nobody could find out who.

Its `alias` is what a person writes it as within its tenant, and it moves:
`Holder.Realias` is a method of its own so that a deployment may grant renaming
without granting a profile edit -- it writes the **index** every reference
resolves through, where `Update` writes what the row carries about itself. The
old alias comes free, so `@contoso/alice` may later be somebody else; what does
not move is the identifier, which is what a token carries and what the trail
names.

It carries the two facts an app has to hear about. `date_invalidated` is *sign
out everywhere* as a fact rather than as a list of sessions, and `date_disabled`
is *this person is not to sign in, and their rows stay* -- neither a lockout,
which is temporary and belongs to 🔒 `Credential`, nor an erasure. Both are
timestamps rather than flags because the value travels and is monotonic: a
duplicate is a no-op and a stale one cannot un-revoke.

`directory_standing` says whose a suspension is when it is a directory's --
`DIRECTORY_STANDING_INACTIVE`, or `DIRECTORY_STANDING_DELETED` -- because a directory provisioning people is one way and lifts what it
put there and nothing else; an operator's suspension stays the operator's
([scim.md](scim.md)).

`directory_subject`, `directory_address` and `directory_name` are what that
directory **says** and roster does not take as its own: its id for somebody it
matched by their address, an address it says changed, and the name it looks them
up by where that is not their address. The first two would each be a way in if
they were believed -- an 🪪 `Identity`, an 📧 `Email` -- so neither is written,
and the third has nowhere else to be; what was said is kept here instead, where
no rule reads it and nothing signs in by it, so that the two having drifted
apart is something to see. Written by `HolderService.Tell` alone,
and each one person's within a tenant, which is what lets the directory be
answered with what it said.

And a picture, in two forms. `profile.picture` says where one is, and
`portrait` is roster's own copy, a `payday.EditableImage`: the **original**
roster was handed, the file as it came less what says nothing of the image
(its orientation tag kept alone, #783), the **crop** it rendered of it, and
the **variants** it rendered, squares at 128 and 512 pixels a side, ascending
(or one, where the image's own side is 128 or less), WebP with its
transparency, the way up its orientation tag says a photograph is seen -- from
whatever image `Portray` or `Fill` is handed. Or, of an SVG, the drawing as
roster understood it and wrote it again, and one variant, an SVG of the
square, with no size in pixels (#783). The row carries no image: each is a file in the plane's
file store, which the row refers to by digest, with its width and height. The bytes are read by `HolderService/Portrait`, a method
of its own, so seeing somebody's face is granted apart from reading their row
-- [permissions.md](usage/permissions.md) -- and a browser reads them at
`/portraits/{holder}/{size}` on the listener that serves its console, which is
that call over HTTP ([operating.md](operating.md) § *Pictures*).

And a second picture, a wide one: `banner`, an edit as the portrait is, whose
one variant roster renders from whatever image `ChangeBanner` is handed, not cropped unless a crop is sent,
made to fit within 1536 by 512, one WebP with its transparency, whatever it
is of; of an SVG, an SVG of the crop, fitted to no box. What a person's page draws across its head, and what an
app is drawn as where its name is lettered with its mark; the same field
whoever the holder is. Read by `HolderService/Banner`, and at
`/banners/{holder}` (#769).

Each of the two is kept so it can be cropped again (#780): `Portray` and
`ChangeBanner` take a `crop` beside the image, or a crop alone to crop the
original again; the row says the original's digest and size, and
`HolderService/Original` answers its bytes ([operating.md](operating.md)
§ *Pictures*).

And what a person says of themselves beside their name: `profile.time_zone`,
where they are in the day, as the time zone database names it (`Asia/Seoul`);
`profile.accounts`, their accounts elsewhere, each a service and a handle there,
an address of their page there, or both; and `profile.links`, pages they show
with a name each. Theirs to write, as their name is, and none of it what their
organisation says of them. **An account in a profile is what the person says,
and nothing roster proved**: an 🪪 `Identity` is an account at a provider a
sign-in proved, and is what the `identities` claim carries and an app grants
on; a profile's account is never in a token, never matched to an `Identity`,
and no rule reads it.

What an image may be is bounded the same way, since rendering one is the serving
process's memory: JPEG, PNG, GIF or WebP, at most 2 MiB and 2048 pixels a side,
which is read from its header before any of it is decoded; or an SVG, at most
256 KiB and 20,000 elements drawn, held to roster's lists of what a picture is
made of ([operating.md](operating.md) § *Pictures*). A process renders two
at once, and a call beyond those waits its turn for as long as it lasts
([operating.md](operating.md) § *A picture from the directory*).

> **alice** is a `Holder` in contoso. Whatever signs her in -- a password here,
> an account at Entra, a key in a script -- resolves to this one row, and the
> identifier of it is the `sub` every product knows her by. Suspend her and the
> session an app is already holding stops working, which is what `date_disabled`
> is for.

### 📍 `Site` — where a deployment of the product runs

payday's **second axis**: a caller who may see a tenant does not thereby see
every site in it. A row rather than a label because things point at it and
because it has a name people say -- `alias` is unique within the tenant, which
is what makes `@contoso/seoul` something somebody types into a configuration
file. `labels` are the deployment's to keep and nothing reads them: they were
to be what an administrative grant matches on -- *every site in Asia* -- and no
grant does, since a 🔗 `Binding` names one site or none. What is said of a site
is said when it is made: it has `Add` and `Erase`, and no port serves a general
write, so its alias, name, description and labels are changed at the box or by
erasing it and making it again.

> contoso runs the product in **seoul** and in **frankfurt**, so those are two
> `Site` rows in contoso's tenant. fabrikam's own seoul is a different row and
> the two never meet; `alias` is unique within the tenant, not across the
> deployment.

### 🚩 `SiteMembership` — somebody being in a site: who a grant made there reaches

Many-to-many, which is why 👤 `Holder` carries no site of its own: a person works
at one factory and audits another. Both edges are immutable, because moving
somebody between sites is leaving one and joining another, and the trail should
say both happened.

**It gives the person nothing, and says who they are within reach of.**
Writing one changes neither what somebody may do nor what they may see:
`cmd/policy.go` builds the sites a caller is narrowed to out of the site on each
🔗 `Binding` that reaches them and the site of each 🎽 `Team` they are on. What
it changes is the other end. A person carries no site, and a grant made in a
site reaches the people who are in it by one of these rows -- them, and their
addresses, numbers, identities and keys (`cmd/people.go`). It was read by
nothing, and a role bound in one site and naming a person's verbs reached
everybody.

**So it is the tenant's to write.** `Add` and `Erase` are held across the
tenant: a site that could say who is in it would say who is in its own reach.

> alice works in seoul and audits frankfurt, so she has **two** rows here, and
> that is why a `Holder` has no site of its own. What the two rows do **not**
> give her is either site's data -- that is a 🔗 `Binding`, one section down.
> What they do is put her within the reach of seoul's helpdesk and of
> frankfurt's, and of nobody's in tokyo.

### 📞 `Phone` — a number somebody is reached at

A row rather than a field of the profile, for 📧 `Email`'s reasons: a person has
several, they change, and an organisation hands a leaver's number to whoever
sits there next. Kept as it was said -- `02-123-4567`, an extension -- because
nothing compares two numbers, and a form strict enough to would refuse most of
what a directory holds. `kind` is which of somebody's numbers it is, in SCIM's
words (`work`, `mobile`, ...), which are also what an LDAP client asks by.

**One row a person, a number and a kind.** Two people at one number is ordinary
-- a switchboard, a shared desk -- and so is one person's number being two of
theirs: the mobile that is also where their desk rings, which a directory says
once as each and asks for again by either. Nobody lists a number twice as the
same thing, and that is all that is unique about one.

**It is somebody's as an address is.** A number says who somebody is to whoever
reads it, and is where a code is sent the day one is. So it is written onto
somebody, and taken from them, by whoever may write a way into their account
(`mayWriteAWayIn`) and by them -- the rule an address is held to, there before
the first thing that sends to a number. What it does not have yet is what the
sending needs: when it was checked, and one form to compare two by. A tenant's
directory writes the numbers of the people it provisions, who hold nothing, and
replaces one when it changes; the number of somebody who holds more than the
directory does is not its to write ([scim.md](scim.md)).

> erin's desk is `+82 2-123-4567` and her mobile is another row. contoso's
> Entra wrote both, and writes the new one the day she moves desks. The day
> erin is made contoso's administrator her numbers stop following Entra: she
> changes them, or somebody who holds what she does.

### 🤝 `Relation` — one person being something to another, and roster not saying what

Every membership relates a person to a **set**, and nothing related one person
to another -- so who somebody reports to, the first thing an organisation's
directory knows after a name, had nowhere to be kept. This is `holder`, `other`
and labels, one row a pair in one direction, and nothing else.

**roster reads none of it.** What the two are to each other is in the labels: a
`manager` is `other` being who `holder` reports to, which is a word the SCIM
endpoint writes and the LDAP front reads ([scim.md](scim.md),
[ldap.md](ldap.md)) and not a thing the server knows. A kind of relation roster
itself comes to decide something by is given a field of its own, with the
argument for it, the day there is one; reporting to somebody is not that.

**A record and not an input**: no rule reads one and the gate answers nothing
by one, so writing one hands out nothing. A client that
maps *manager* to *may approve* has made a permission roster does not know of.

> erin reports to fred, which contoso's Entra said and nothing here decides
> anything by. An operator who writes that fred is also her mentor adds a word
> to the same row, and the directory moving her to another manager takes its
> own word out and leaves theirs.

## What somebody may do

There are **three** paths from a role to a person, and the gate reads each.

A role handed out by a binding, to somebody or to a group they are in:

```mermaid
erDiagram
  "🏢 Tenant"  ||--o{  "📜 Role" : ""
  "🏢 Tenant"  ||--o{  "👥 Group" : ""
  "📜 Role"    ||--o{  "🔗 Binding" : "is handed out by"
  "🔗 Binding"  }o--o|  "👤 Holder" : "to somebody"
  "🔗 Binding"  }o--o|  "👥 Group" : "or to a group"
  "🔗 Binding"  }o--o|  "📍 Site" : "within"
  "👥 Group"   ||--o{  "🫂 GroupMembership" : ""
  "👤 Holder"  ||--o{  "🫂 GroupMembership" : "is in"
  "👥 Group"   ||--o{  "📣 GroupExposure" : "is shown to a client by"
```

And a role carried by being on a team, which is how the same person is an
operator in Seoul and a reader in Frankfurt:

```mermaid
erDiagram
  "🏢 Tenant"  ||--o{  "🎽 Team" : ""
  "📍 Site"    |o--o{  "🎽 Team" : "narrows"
  "🎽 Team"    ||--o{  "🏅 TeamMembership" : ""
  "👤 Holder"  ||--o{  "🏅 TeamMembership" : "is on"
  "📜 Role"    |o--o{  "🏅 TeamMembership" : "carried by"
```

And a role held **in a group**, which is what makes somebody its manager and
reaches that group alone:

```mermaid
erDiagram
  "👥 Group"   ||--o{  "🫂 GroupMembership" : ""
  "👤 Holder"  ||--o{  "🫂 GroupMembership" : "is in"
  "📜 Role"    |o--o{  "🫂 GroupMembership" : "held in it by"
```

📜 `Role` and 👥 `Group` each carry a nullable site of their own as well, at field
3, and the two are not the same rule. A **role** that names a site may only be
bound in that site -- `server/core` reads the role's site and refuses a binding
made anywhere else. A **group**'s site narrows who can see the group and nothing
more; see below.

> **A grant is any write that changes what the gate will answer for somebody**,
> which is wider than the writes that name a role. `cmd/policy.go` answers from
> four sets -- bindings to a person, bindings to a group they are in, roles
> held in a team (and a team's managers), and roles held in a group -- so a
> row added to any of the four hands out whatever it reaches. `GroupMembership.Add` names no role and grants as much as
> `Binding.Add` does.

### 📜 `Role` — a named set of gRPC methods

Whole method names or patterns -- `/roster.HolderService/Get`,
`/roster.HolderService/*`, `/roster.*/*` -- because a method name is already a
resource and a verb, and a table of resource kinds is a second schema that has
to agree with the first. Empty allows nothing, which is `frame.Grant`'s zero
value and the right way round. A pattern rather than a list because a list is a
snapshot of something that grows. There are no deny rules: permissions are a
union, so read order cannot matter. **A role says whose methods it names**:
`app`, the holder an app is answered as, fixed when the role is made, and none
is roster's own. roster's gate reads roster's roles, an app is answered with its
own, and nobody hands out a method at an app who does not hold it there. On the wire a role is added, erased,
widened or narrowed -- `Role.Widen` adds methods and takes none away, which is
what an app does to the roles it shipped ([apps.md](apps.md)), and
`Role.Narrow` takes them out and adds none, which is what a tenant does in its
console -- and `Patch` is the box's. `Role.HandsOver` reads no row: it says
which of a list of methods hand over more than they read as
([usage/wide-grants.md](usage/wide-grants.md)), which is what a page says
beside a role before binding it.

> contoso writes a role **operator** naming `/roster.HolderService/*`. It says
> nothing about seoul or frankfurt -- a role is what may be done and never
> where.

### 🔗 `Binding` — a role granted to somebody, somewhere

Two nullable subject edges rather than one required subject table, because a
group of one is ceremony people resent -- and since a schema cannot say *exactly
one of these*, both-or-neither is refused in `server/core`. The scope is empty
for the whole tenant or one site. It does not name a team: *the administrator of
a team manages its members* is a product invariant rather than something to
configure, and what carries a role for a team is 🏅 `TeamMembership`.

**Or it is for one app** (`app`, the holder the app is answered as): a role of
roster's bound for an app reaches that app's roles, the bindings of them, its
groups and their memberships, and the keys that are for it (🔑 `ApiKey.app`),
and nothing else of the tenant's. It narrows as a
site narrows, and a binding says one of the two or neither. Only a role of
roster's naming nothing but the verbs that reach an app's rows is bound so, and
the gate counts it for those alone; a binding of an app's own role says no app.
It is what an app's administrator holds ([apps.md](apps.md)).

> contoso binds **operator** to alice **within seoul**. She is an operator there
> -- over seoul's teams and roles, and over the people who are of seoul -- and
> nothing at all in frankfurt: the 🚩 `SiteMembership` she has there says she
> audits the place and hands her none of it. A site's rows come through this
> row, and only through this row.

### 👥 `Group` — a named set of people, and nothing else

The row grants nothing by itself, which is not the same as a group granting
nothing: a binding written to one is held by everybody in it, so **joining is
where the grant lands**. A group that carried permissions would be a role
wearing a membership's clothes, and the two change for different reasons -- who
is in marketing changes weekly, what marketing may do changes when somebody
decides it does.

**Its `site` narrows who can see the group, and not who may be in it.** There is
no rule that a member belongs to the group's site: 🫂 `GroupMembership` carries
no site at all -- it has no field 3, so the second axis does not reach it -- and
`server/core` refuses only a member from another **tenant**. A 👤 `Holder` has no
site of its own either. So a group is the one place where people across several
sites are one subject, which is what it is for.

What scopes the grant is the **binding's** site. A group with members in Seoul
and in Frankfurt, bound to a role within Seoul, gives all of them that role in
Seoul -- `cmd/policy.go` unions the sites off the bindings that reach somebody
and never reads their 🚩 `SiteMembership`. Read *a group in a site* as **whose
group this is**, never as *whose people these are*.

**It says whose it is**: `app`, the holder an app is answered as, fixed when
the group is made, and none is the tenant's own. An app's users are the people
in its groups and the people bound its roles, so a role of an app's is bound to
a person or to a group of that app, and a group of an app's takes that app's
roles and no other: taking somebody out of an app is ending their place in its
group. What ends the app's holder ends its groups, with its roles.

**Its `labels` are whatever its maker keeps of it, and no rule reads one.** A
tenant's directory marks the groups it made with what it calls them
(`roster.directory`, [scim.md](scim.md)), which is how it finds them again and
not what lets it change them: that is managing them, like anybody who makes one.

> contoso makes a group **on-call**, with people from seoul and from frankfurt
> in it. The group grants nothing until a 🔗 `Binding` names it -- and the
> binding's site is what scopes what they get, not the group's.

### 🫂 `GroupMembership` — somebody being in a group

Refused on the same terms `Binding.Add` is, and for the same reason: putting
somebody in a group hands them every binding that names it. Each binding is
checked at the scope it was made in, so a site administrator may add somebody to
a group bound inside their own site and not to one bound across the tenant.

> alice puts erin into **on-call**. She names no role and hands over every
> binding written to that group, which is why this is refused unless alice
> already holds all of it herself.

A membership may also carry a role held **in that group**, which makes its
holder the group's manager: they may put people into it, take them out, say
what it is called (`Group.Update`: its name and its note, never its alias) and
erase it, and do nothing to another group. It is a team administrator's rule,
asked the same way (`server/core/group.go`), and such a role names only those
four writes, since the gate holds it everywhere. Appointing one is held to what the
appointer holds through a binding, so a manager does not make another. A
manager is a member -- outside the group they would protect nothing, having an
accomplice to put in.

**Whoever makes a group manages it.** `Group.Add` by somebody of the tenant
writes their place in the group with it, carrying the tenant's `group-manager`
role -- one a tenant, made the first time it is needed, and a tenant's own of
that name used as it stands. A group nobody manages is an unfinished one: its
maker could put nobody into it without holding the membership writes across the
whole tenant, which is every group there is. It hands out nothing, since a
group just made is bound to nothing and shown to no client; what it changes is
later, and is whoever binds a role to the group deciding that its manager says
who holds it. So the maker is a member, and an administrator who makes a group
takes themselves out when that is not wanted. A group made with nobody of the
tenant asking -- a command at the box, a file's row, a deployment's key -- has
no manager until an administrator appoints one.

**And whoever manages a group may erase it.** A manager already decides
everything a group is to the people in it -- they may take every one of them
out, which leaves a group that gives nobody anything -- and what erasing adds
is the row going, with what an administrator bound to it or showed a client by
it. That is held to what every erase of a group is: nobody erases one that
hands out what they do not hold, which a manager holds by being in it, and
nobody erases the group their tenant is administered through. Their own and no
other, as with its members; a tenant whose `group-manager` does not name
`Group.Erase` keeps its managers from it, as it does from anything else that
role leaves out.

> contoso's administrator makes erin the manager of **dtrack-triage**. erin
> adds a colleague to it, and is refused when she tries the same with
> **on-call**, which somebody else manages. A group erin makes herself is hers
> to manage from the start, and hers to erase when its work is done.

### 📣 `GroupExposure` — a client whose tokens carry a group

For the relying parties that cannot ask roster anything and authorize from a
token alone -- Dependency-Track, kube-apiserver -- by mapping a list of names to
their own permissions. A token for a client registered for the `groups` scope
carries the person's groups that have a row here naming that client, and none
of their other groups. Which group a client sees is a tenant administrator's
row; who is in the group is 🫂 `GroupMembership`'s.

A row and not a list on 👥 `Group`, for every membership's reason -- many to
many, and a fact with a date -- and because a write cannot empty a list.

> contoso's Dependency-Track grants on two names, **dtrack-viewers** and
> **dtrack-triage**, so each of those groups has a row naming Dependency-Track's
> client. erin is in **dtrack-triage** and in **on-call**: her token for
> Dependency-Track says `groups: [dtrack-triage]`, and nothing about on-call.

### 🎽 `Team` — a group of people within one site

Roles are derived from team membership within a site: the same person can be an
operator in Seoul and a reader in Frankfurt, and a role that meant the same
thing everywhere could not say that. The site sits at field 3 -- payday's number
for a set smaller than a tenant -- and a read narrowed to the sites a caller may
see is generated from that one number. `site` is nullable, and a team with no
site is seen by a read of the whole tenant rather than turning up in every
scoped one. Like a 📍 `Site`, a team has `Add` and `Erase` and no write between
them on the wire: its alias, name and description are what `Add` was told.

> seoul has a team **line-1**. It belongs to that site and its alias is unique
> there, so frankfurt may have a `line-1` of its own and they are two teams.

### 🏅 `TeamMembership` — somebody on a team, the role it carries, and whether they manage it

The gate is outermost and never sees which team a call is about, so `policy.of`
unions the methods of a role held in a team into what somebody may **ever**
call, and `server/core` refuses the wrong team per call. Attaching a role here
therefore hands out its methods, and `Add` is refused when it names one the
caller does not hold. `Patch` is held to the same and is not served on any
port; over the wire the role on a place that is there is replaced or cleared
by `ChangeRole`. `role` is a nullable edge and empty is a plain member -- it
used to be a string, and a string is a role nothing reads.

`date_appointed` is since when the person manages the team, and unset is a
plain member: they may add the team's members and take them out
(`TeamMembershipService/Add` and `/Erase`), on this team alone, and nothing
else. It is not the role and neither touches the other. Written by `Promote`
and cleared by `Demote` and nothing else -- stamped, so an `Add` that says it
is refused -- and held to the rules of handing out and taking away as a role
held here is ([usage/permissions.md](usage/permissions.md) § *A team*).

> erin is on **line-1** carrying the role **reader**. The same erin on
> frankfurt's `line-1` could carry **operator** instead, which is the thing a
> role bound across the tenant cannot say.

## Ways in

```mermaid
erDiagram
  "👤 Holder"  ||--o{  "🔒 Credential" : "proves itself with"
  "👤 Holder"  ||--o{  "🪪 Identity" : "arrives as"
  "👤 Holder"  ||--o{  "📧 Email" : "is reachable at"
  "👤 Holder"  ||--o{  "🔑 ApiKey" : "is acted as by"
  "👤 Holder"  ||--o|  "📛 Badge" : "opens a station with"
  "🪪 Identity"  |o--o{  "📧 Email" : "vouched for"
```

> **Nobody writes a way into an account wider than their own.** The first four
> of these are ways to sign in as whoever the row is about, and a badge is a way
> in at a station as them, so all five are refused unless that person's
> permissions are a subset of the caller's.
> `server/core/escalate.go`; its file comment is the whole argument.

### 🔒 `Credential` — a secret somebody proves themselves with **here**

Most people arrive through an external provider and have no row here. This is
the local account: the deployment with no IdP in front of it, and the
break-glass administrator who signs in when everything else is down. Nothing
reads `secret` back: a comparison done anywhere else is a hash that has left the
store, and it puts timing-safe comparison, attempt counting and lockout in two
places that will disagree. `failures` and `date_unlocked` are on the row because
counting attempts anywhere else counts them per process. The unique index is
`(holder, kind, name)` and not `(holder, kind)`, because registering a second
security key is the standard WebAuthn recovery advice.

> alice has a `Credential` of kind `password` here, because contoso wants
> somebody who can sign in when Entra is down. erin has none -- she arrives from
> outside -- and if alice later enrols an authenticator that is a second row,
> kind `totp`, on the same holder.

### 🪪 `Identity` — a subject at a provider, pointing at a holder

A row and not a column because one person has several: the same human arrives
through Entra on Monday and through GitHub on Saturday, and both have to land on
one 👤 `Holder` or they are two people to everything downstream. `subject` must
be what the provider treats as immutable -- a numeric ID, an `oid` -- never a
username or an email, because both get changed and an email gets reassigned.
Unique on `(tenant_id, provider, subject)`: keeping the tenant in the key is
what lets one human sign up to two operators with one Google account.

> erin arrives as `entra` / `oid-9f3…`, which is the identifier Entra promises
> never to change. That pair is unique within contoso, so it lands on one
> `Holder` and never on two -- and that very same `entra` / `oid-9f3…` pair may
> name somebody in fabrikam too, which is what keeping the tenant in the key is
> for and which neither tenant can tell.

Which claim of a token is the subject is the 🔌 `Connection`'s to say
(`subject_claim`), and for Entra it has to be said: its `sub` is pairwise, one
per app registration, so it names erin to one front door and to nothing else
-- not to a directory provisioning her, which says `oid`. A connection moved to
`oid` moves each identity at that person's next sign-in
(`IdentityService.Resubject`): the same row and the same person, once, and only
by a caller who may write a way into them.

### 📧 `Email` — an address somebody uses, and whether anybody checked

A row rather than a key, for three reasons that compound: a person has several,
whether an address is verified has to live somewhere, and an address is not an
identifier -- organisations reassign a leaver's address to a new joiner.
`date_verified` is a nullable timestamp and not a flag, because *when* is the
question asked afterwards. `vouched_by` names the 🪪 `Identity` that vouched for
it, since an address from a provider's claims is only as good as that provider's
own check.

> erin's address is `erin@contoso.com`, and `vouched_by` names the 🪪 `Identity`
> above -- Entra is what asserted it. Whether anybody **checked** is the
> separate `date_verified`, and no request may assert that one: it is declared
> `stamped`, and the generated layer refuses an `Add` that tries. alice adding
> an address to erin's holder is refused unless alice already reaches erin,
> because an address is where a recovery link goes.

### 🔑 `ApiKey` — what one service may call this deployment for

**Two kinds, on two planes, and the prefix says which.** An `rk_` hangs off a
control-plane row -- a roster operator, or the row owning an app they run across
tenants -- and lives in the **control plane**, a second roster in the same
process on its own database, because a key that can open every tenant must not
sit in the tables it opens. An `rt_` hangs off a holder in a tenant and lives
beside them on the data plane, whoever is behind that holder; `ApiKey.Issue`
mints one for somebody, and the same verb with their own reference is how that
somebody mints their own.

They also resolve differently, which is the part a trail shows. An `rt_`
resolves to its holder -- which is why writing one onto somebody is refused on
the same terms their password is. An `rk_` is served **as this row** when it is
not narrowed, so the record names which key asked; narrowed with `roster-at` it
is served as the holder that tenant nominated for it (🎟️ `Nomination`), and the
record names them.

It is not a 🔒 `Credential`: a credential proves *who* and a key grants *what*,
and there is nowhere on a credential to write the second; nor would argon2id at
19 MiB earn what every call from every service would pay for it, against a
dictionary that does not exist for 256 random bits. `methods` is written out in
full rather than a role name, and empty allows nothing.

**And an `rt_` says the app it is spent at** (`app`, the holder that app is
answered as in the key's tenant; none is roster's own). Its methods are that
app's, held to what its minter holds there, and it is no credential at roster:
presented here, it is refused as a key roster does not have is. `Introspect`
answers it to that app alone, and that app and its administrators list and end
the keys that are for it. An `rk_` is the deployment's own and is for no app.

> contoso's nightly shift-report script holds an `rt_` that acts as erin,
> narrowed to the two methods it calls. It is never wider than erin is, and
> revoking it is one row erased -- which is why *sign out everywhere*
> deliberately leaves it alone.

One is different, and says so: `sign_in` is a key its person's own sign-in at a
terminal made. *Sign out everywhere* ends it, as it ends every sign-in, by the
same comparison a 🎟️ `Delegation` is held to: made no later than the holder's
`date_invalidated`. That comparison is what ends it, and the sign-out also writes
its moment on the key as `date_revoked`, so that a key ended by one sign-out is
not said to have ended at the next.

### 📛 `Badge` — what opens a station for somebody, and nothing else

A card that says who it is and a PIN that says it is them, for an app's stations
on a factory floor. One for a person (`holder` is unique), and `code`, what the
card says, unique in the tenant and compared as written. A table of its own and
not a kind of 🔒 `Credential`, because every door roster has walks a person's
credentials -- a sign-in offers each as a second factor, the last-way-in rule
counts them -- and a row nothing signs in with is one no such walk can reach.
The PIN's verifier is its hash sealed under `vouch.keys`, as a TOTP seed is,
because four digits are ten thousand guesses against a copy of the rows; and
five wrong answers lock it until somebody unlocks it (`BadgeService/Unlock`),
unless `vouch.badge.lockout` says otherwise. Written whole by
`BadgeService/Enrol`, checked by `BadgeService/Verify`, which a station's holder
is given and which makes no session.

> park, on contoso's seoul line, has a badge that says `0042-7781`. The station
> at line 3 is a holder bound `BadgeService/Verify` in seoul: it is told park for
> the right PIN, and for a busan card nothing, as for a card nobody has.

## Credentials with a clock on them

```mermaid
erDiagram
  "👤 Holder"  ||--o{  "🎫 Delegation" : "an app acts as"
  "👤 Holder"  ||--o{  "⏳ Continuation" : "is half-proven by"
  "👤 Holder"  ||--o{  "✨ Link" : "is recovered by"
  "👤 Holder"  ||--o{  "🍪 Session" : "holds a console with"
```

Four tables that look alike -- opaque, short-lived, bound to who they were
issued to -- and are deliberately not one table with a `kind`. D16 is why: what
is proved is not what is granted, and **the kind selects the cost**. A
delegation carries `methods` that an interceptor reads; a continuation must
grant nothing at all.

### 🎫 `Delegation` — an app acting **as** the person it just signed in

Minted once `VouchService.Verify` has proved somebody, valid for minutes, and
carried in `roster-as` beside the app's own key in `authorization` -- never
instead of it. A delegation presented alone is nobody: it says who a call is
*about* while the caller still has to say who it is. `methods` is an attenuation
and never a widening; what it may do is the intersection with what that person
may do. Or the person hands an app one of their own
(`DelegationService/Issue`), issued to that app's holder, which lives up to
`delegation.life`, a day unless said, so that the app's page writes as them.

`DelegationService/Get` and `List` compute `ended` even for a partial
selection. A delegation ends at `date_expired` or when the holder's
`date_invalidated` reaches or passes its creation time. Signing out everywhere
leaves the original expiry and version intact. The same rule covers rows
issued before this field was added. A delegation that has not ended still
requires the right app and a holder allowed to sign in. Ending one directly
with `Revoke` or `Erase` removes it from the list.

> alice signs in at the product contoso serves her, and that app gets an `rd_`
> valid for minutes. It sends it in `roster-as` **beside** its own key, so the
> call says who is asking and who it is about, and what it may do is the app's
> needs narrowed by alice's own.

### ⏳ `Continuation` — what has been proved part way through, spendable once

D21 splits a half-finished sign-in in one place: *which browser* is mid-sign-in
is the app's, and *holder H satisfied `password`* is roster's. This is the
second half, and it never makes roster see a browser -- an opaque string in a
request body, no cookie. It carries no `methods` and must grant nothing, because
it names an identity that is only half proved. Spending is an **erase**, which
is the whole of single use: one UPDATE narrowed by `date_erased IS NULL`, so two
concurrent spends resolve to one winner in the database.

> alice's password is right and she has TOTP, so the answer is a `Continuation`
> rather than a plain yes: *this holder satisfied `password`*, spendable once.
> Nothing is minted yet -- proving and minting are different methods, and a
> two-step sign-in is `Delegate` → `Continue` → `Delegate`. The app holds an
> opaque string and pairs it with a cookie of its own; roster never sees her
> browser.

### ✨ `Link` — a way in that roster mints and somebody else delivers, or a mailbox proved

A magic link, and the machine behind a recovery. Ask *who checks this?* and only
roster can -- it resolves nowhere else and revoking it is a delete. Delivery is
deliberately outside roster, and that separation is what makes the air-gapped
case work: with no mail the somebody else is a person, and what they hand over
is a password from `Credential.Issue`. Redeeming one proves the person and nothing
more; any second factor is still asked for.

> alice forgets her password, and the form she asks for a reset on is one
> strangers can fill in -- so roster answers with a token **whether or not alice
> is there**, and that form says nothing about who is here. Sending it is
> somebody else's job. If she has a second factor she is asked for it anyway,
> because a link that skipped one would turn a mailbox into an account.

A third kind since #62: a link `Vouch.Accept` mints for a front door to hand a
browser, spent at the user console's own name for a session of roster's own.
`at` tells it from the other two and both doors read it -- a recovery link is
refused at the user console, and a link for the user console at `Vouch.Redeem`.

And a fourth, which lets nobody in: a link that confirms somebody **leaving**
(`leave`), for a person whose way in cannot be the sign-in a few minutes old that
`MeService.Leave` asks for. `Vouch.LeaveLink` mints it about the person a front
door has signed in, for an address of theirs somebody proved; `Vouch.Leave`
spends it with their alias typed, and they are erased as `Leave` erases them.
Every other door refuses it, and it refuses every other kind.

> erin signed in through GitHub, which never says when it asked her, and her
> tenant offers no passwords. The account page mails her a link; she opens it on
> her phone, types `erin`, and is gone -- and the link opened nothing else on
> the way.

And a fifth, an **invitation** (`invite`, #709): a link `HolderService.Invite`
mints for somebody with no way in yet, answered to whoever asked, who delivers
it. It is the one kind bound to a **tenant** and not to a caller -- any front
door of the person's tenant spends it through `Vouch.Redeem` -- and the one kind
not used up when it is spent: it is good until they have a way in or it runs
out, and a second invitation of theirs erases the first. Every other door
refuses it, and `Redeem` reads it before `issued_to`.

> gavin is entered with the role `everything` by another administrator, who
> invites him. The product they work in mails him the link in its own words; he
> opens it on his phone, closes it, opens it again at his desk, connects his
> GitHub account, and the link is dead from then on.

### 🍪 `Session` — a console's cookie, in a table

`authsession`'s shipped store is right for one replica and **silently wrong**
for two, because a cookie minted on one is unknown to the other -- a failure
that arrives on the day somebody scales up, per request, with nothing in any log
saying why. payday ships the seam and roster ships the table. What is stored is
a **digest** of the cookie value and not the value: a backup of the map it
replaces would be a set of signed-in browsers.

> This row is not a customer's. **admin** signs in to the admin console, and
> the digest of that cookie is a row here on the **control plane** -- alice
> never gets one there, because the admin console is the deployment's and she is
> a customer's; where `sign_in.enabled`, her own session at the user console is
> a row of the data plane. A second replica can read it, which is the whole
> reason it is a table.

## The front door

```mermaid
erDiagram
  "🏢 Tenant"  ||--o{  "🌐 Host" : "answers at"
  "🏢 Tenant"  ||--o{  "🎟️ Nomination" : "says who each app is"
  "🎟️ Nomination" }o--||  "👤 Holder" : "acts as"
  "🏢 Tenant"  ||--o{  "📮 MailDomain" : "routes"
  "🏢 Tenant"  ||--o{  "🔌 Connection" : "authenticates through"
```

Three rows a front door reads **before it knows who anybody is**, which is why
each is a row here rather than a map in every app's configuration.

They are read in order, and only the first is asked with nothing. 🌐 `Host` takes
a name and answers with a tenant -- which is also the first half of narrowing a
deployment key, whose second half is that tenant's 🎟️ `Nomination` for it; `FrontService.WhereFrom` then takes **that
tenant** and an address, because the same mail domain means different things to
two operators. 🔌 `Connection` is the tenant's own configuration and is read once
there is a tenant to read it for.

### 🌐 `Host` — a name a front door answers at

Turns the name a browser arrived at -- `contoso.example.com`, lowercased and
without a port or a last dot -- into a tenant. A row rather than a repeated field on
🏢 `Tenant` because it has to be looked up, and a repeated field is one value to
the database with no index. `name` is unique **across the deployment**, one of
the few constraints that crosses the wall: two operators cannot both own the
same hostname. The read a front door makes happens before anybody has been
resolved to a tenant, so the method that answers it is `FrontService.WhoseHost`,
on the server the wall was never installed on, with a tenant identifier and
nothing else -- and to a caller held by a tenant, about that tenant's names
alone. The generated `HostService` stays behind the wall, for an operator
managing their own names.

> contoso's people arrive at `contoso.example.com`, and one row says that name
> is contoso's. A front door asks before it knows anybody, which is why the read
> is on the unwalled server. fabrikam cannot take that name without publishing a
> record under it, which is the next entity.

### 🎟️ `Nomination` — who a roster-hosted app is, in one tenant

An app a roster operator runs for many tenants holds one deployment key (`rk_`),
and unnarrowed that key sees every tenant. A request that declares the name it
arrived at (`roster-at`) is answered instead as the holder this row names: the
🌐 `Host` says which tenant, and the nomination is found by the **control-plane
holder the presented key hangs off** -- an identifier, `borrower_id`, because that
holder is in another database. One per tenant per app, and the holder must be
that tenant's own. It was a field on 🌐 `Host` (`acts_as`) until two apps had to
arrive at one name and any `rk_` turned out to borrow whatever a name nominated
(#73). A key no tenant nominated is refused rather than answered as itself.
Writing one is a way to act as that holder, so nobody nominates a holder wider
than themselves, and forgetting a holder removes the nominations naming them.
`name` is the app's, for a screen -- a tenant cannot read the control plane
`borrower_id` points into. A deployment key reading nominations as itself is
held to its own; `roster app install` writes them (#75), and the front doors'
own are written by their `provision`, by a start, and by the write that gives a
tenant its first name, in that tenant (#706).

> The Login App and a product both arrive at `contoso.example.com`. contoso has
> two nominations, one per app, so the sign-in is answered as contoso's
> `login-app` and the product's own calls as contoso's `product` -- each with the
> bindings contoso gave it, and each in contoso's trail under that name.

### 🔎 `HostProof` — a name being claimed, and what to publish for it

roster answers with a value, the tenant puts it at `_roster-challenge.<name>` as
a `TXT` record, and `Host.Add` looks it up. A row rather than state on 🌐 `Host`
for one reason that decides it: `Host.name` is unique among the rows that are not
erased, so a claim kept there could not be made for a name somebody already
holds -- which is exactly the case that has to work, because **a name can move**.
Keyed `(tenant, name)` and claiming nothing, so two tenants may be proving one
name at once and whoever's value is published takes it. The token is the only one
in this schema that is **not** a secret and is stored as it is compared: it goes
in public DNS, and anybody who can put a record under a name owns the name, which
is the whole of what is being measured. Spent by an erase the way ⏳
`Continuation` is, and `prove.Sweep` collects the abandoned; one that has run out
is replaced by the tenant's next claim of the same name.

> contoso wants `contoso.example.com`. roster hands them a value, they publish it,
> and the 🌐 `Host` row is written with `date_proved` on it. fabrikam may claim the
> same name and gets a different value; they take it the day they can publish
> theirs, and contoso's row is erased in the same transaction. In an air gap
> nobody does any of this: **admin** writes the 🌐 `Host` row, and `date_proved` is
> unset because there was nothing to check.

### 📮 `MailDomain` — where the people at an address authenticate

*Addresses at `@contoso.com` go to Entra* -- identifier-first routing, which
every multi-tenant front door otherwise rewrites. It hangs off the domain rather
than off a person on purpose: answered per person it is an account-enumeration
oracle, while the answer for `nobody@contoso.com` is the answer for everybody at
contoso. Keyed `(tenant, name)` and not deployment-wide, because this is a hint
one operator holds about their own domains -- two may both say something about
`@gmail.com`.

> contoso says `@contoso.com` goes to `entra`. fabrikam may say something else
> about `@contoso.com` and the two never meet, because `FrontService.WhereFrom`
> is asked with the tenant 🌐 `Host` just resolved. Nothing has to be proved
> here: contoso is only ever saying where **contoso's** people go.

Its `provider` names a 🔌 `Connection` of the tenant, or nothing: a name that is
no connection of the tenant is refused when it is written, and a connection a
mail domain routes to is not erased. It is what a tenant at `config.enrol:
domains` makes a stranger a person by -- the tenant's own directory vouching for
an address at the tenant's own domain -- so a mail domain that routes nowhere
admits nobody of its domain that way.

So it is a hint, and binding where the tenant says so. Where a tenant says
`config.routed_only`, somebody with a proved address at a domain that routes to a
connection signs in through that connection and no other, and no password is a
way in for them; an address at it is proved by that connection's word alone,
and not by another provider's or by its mailbox. Nothing here proves the
domain is the tenant's: saying where contoso's people go is still all it says,
and the setting is contoso saying it of contoso's own people.

### 🔌 `Connection` — which provider one operator's people arrive through

Everything about a connection that varies per tenant but its secret is public
-- `issuer`, `client_id`, `scopes` -- so roster stores it. The client secret is
in one of two places, and `secret_ref` says which. It is **named** here --
`env:CONTOSO_ENTRA_SECRET`, where the deployment keeps it, a string roster
stores and answers with but never reads -- or it is **kept** here, and
`secret_ref` says `roster:kept`. Either way roster does not use it: using it
means doing the OIDC exchange, which is being the relying party, and D19 says
roster is not. The front door that walks the sign-in sends it.

A kept secret is `secret`, sealed under the deployment's `vouch.keys` as a
second factor's seed is, and declared secret: no read answers it, nor the trail, the
access record, a hook, or a log. It is answered by `ConnectionService/Reveal`
alone, to a deployment key narrowed to the tenant -- the front door's -- for
the issuer the asker names. It is the tenant's to send, its administrator's or
a portal's, for an issuer of the tenant's choosing, since the secret is one the
tenant's own provider issued to roster's client; a request sends it in `secret`,
and nothing reads it back. It is sealed for the issuer it came with: an issuer
moved while it stays is refused, to the deployment too, and moving the issuer
sends the secret again with it or takes it away first. A key lost from
`vouch.keys` loses every secret sealed under it, and each is sent again
([operating.md](operating.md) § *Passwords, and what closes an account*).

What a reference names is still the **deployment's** secret, which the front
door sends to the connection's issuer -- so a new reference, and a new issuer
for a connection that has one, are the deployment's to write, never a tenant's.
A tenant may keep the reference or take it away, and a connection with no
secret, a public client, is its own. A connection has a reference or a kept
secret, never both, and a file or a template names no kept one.

`provisions` marks the one connection a tenant's directory provisions its people
through, so the people it makes are linked there and it may suspend those who sign
in through it ([scim.md](scim.md)).

`subject_claim` is which claim of the token is a person's 🪪 `Identity` subject:
`sub` unless it says otherwise, and `oid` for Entra, whose `sub` is one per app.
A tenant moves it forward and not back -- everybody already moved would be a
stranger under the old claim -- so going back is the deployment's.

> `entra` is a `Connection` in contoso: an issuer, a client id, the scopes, and
> `env:CONTOSO_ENTRA_SECRET` saying where the deployment keeps the secret.
> roster stores that string and never reads it, because reading it would mean
> doing the exchange, and doing the exchange is being the relying party.
>
> `okta` is fabrikam's own, which fabrikam's administrator added with the
> secret their Okta issued: `secret_ref` says `roster:kept`, and the Login App
> asks `Reveal` for it at each sign-in, at the exchange.

## Where a profile comes from

What somebody is shown as -- a name, a picture, a title -- may come from
somewhere other than their own row: a Slack workspace, a GitHub account, the
directory that provisions them. Their 👤 `Holder` stays as it is, and choosing
another source changes what is displayed and nothing else: it links no account,
proves no address and grants no access.
[profile-providers.md](profile-providers.md) is how one is set up and chosen.

### 🪞 `ProfileProvider` — a place display values are read from, or a composition of several

Its `spec` says which: a Slack workspace, the GitHub account somebody has
already linked, the directory behind a 🔌 `Connection`, or a composition, which
has an optional base and, for each field, the sources to ask in order. The
built-in source `roster`, which is the person's own row, needs no row here. No
credential is in one: a Slack definition holds a reference the deployment
resolves, and only a shared one may. The one a provisioning connection needs is
roster's to make, and follows the connection by its identifier, so an alias used
again for another directory does not inherit what the first one said
(`proto/app/profile_provider.proto`).

**It is the tenant's, or one person's own, and the wall is the same for both.**
Every row has its own `tenant` edge, and that is how the wall is reached. A
shared definition has nothing more; a personal one also has an `owner`, a 👤
`Holder`, set when it is made and never changed. So an owner says whose a
definition is and never which tenant it is in. Which kinds a person may define
is the tenant's to list, and an empty list is none.

> contoso has a shared provider, **office**, which reads its Slack workspace, and
> lets its people compose their own. erin composes one that takes her picture
> from **office** and the rest from whatever contoso's default is: a second row in
> contoso's tenant, with erin as its `owner`. alice may choose **office** too, and
> a composition of hers that names erin's is refused.

### 📷 `ProfileSource` — what one provider last said of one person

One row a 👤 `Holder` and a 🪞 `ProfileProvider`: the last observation that
succeeded, and not a history of them. It is its holder's, so the wall is reached
through them, and `tenant_id` is their tenant, stamped. `anchor_id` is what
justified the lookup, the proved 📧 `Email`, the linked 🪪 `Identity` or the
provisioning 🔌 `Connection`, so that a snapshot stands on that one and on no
other (`proto/app/profile_source.proto`).
The deployment's worker keeps the Slack and GitHub ones
([profile-sync.md](profile-sync.md)) and the directory writes its own, so
showing a profile reads what is here and asks nobody outside.

**Losing what it stood on clears it, and an outage does not.** An inactive
person, a link that is gone, an address changed or no longer proved, another
workspace, an integration revoked or an account confirmed missing clears the
snapshot, and turning provisioning off retires the directory's. A field that
came back empty clears that field, and the next source in a composition supplies
it. A service that failed to answer leaves the last snapshot as it was.

> A pass finds erin in contoso's Slack by her proved address and keeps what
> **office** said of her in one row; alice's is another. Slack is down for an
> afternoon and both rows stay. The address erin was found by stops being a
> proved one, and the next pass clears hers and leaves alice's.

## What an app keeps here

roster stores facts about people for the apps in front of it, and one kind of
fact is an app's own rather than a person's: what they agreed to of the app's.

### ✍️ `Consent` — one act of somebody's consent to an app's document

An agreement to a document at a version, or the withdrawal of one to a document
the person was free to decline -- each a row, in order, and none ever changed.
The one in force is the latest ([`Consent.seq`](../proto/app/consent.proto)),
which is what `ConsentService.Settled` reads, one index range per document. Every
act is a row because consent is kept as proof: overwriting an agreement with a
withdrawal would leave the trail as the only record of either, and the trail
keeps a write's values only for as long as its own retention does.

What is in force -- which documents, which versions, which may be declined -- is
the app's configuration. The app is the holder the call is made as, stamped and
compared, so an app reads and answers for its own documents and nobody else's.
A scope is the app's word for where a consent holds: empty for the deployment,
or a workspace of the app's. An erase and `forget` leave the rows, and
`consent.keep` after the erase the deployment destroys them.

> When erin first signs in to the product contoso runs, the product records that
> she agreed to its terms at `2026-10` and its privacy policy at `3`: two rows,
> their app the product's own holder in contoso. She signs in again and nothing
> is written. The terms move to `2026-11` and the product asks for them again,
> because a version is a document of its own.

## Directory decisions

[SCIM protection](scim.md#scim-protection) is what stands between a directory's
mistake and everybody it provisions, and it keeps two kinds of row. What was
decided and why is told by the typed events it records beside them, in
[📰 `Event`](#-event--one-operation-what-was-done-by-whom-and-why), with
[🧩 `Fact`](#-fact--one-field-of-one-row-from-a-moment-on) unused.

### 🛟 `ScimProtection` — how many departures a directory may make before somebody looks

A tenant's limits, an explicit hold and its recovery designations, together in
one row, and one row a tenant. It is not a part of the 🏢 `Tenant` row because
the guard has a version of its own: editing a tenant's label cannot clear a
hold, and changing a threshold cannot release one. Nothing outside the process
reaches it but the scoped operations on `TenantService`
(`proto/app/scim.proto`).

> contoso's Entra provisions forty people, and contoso has the limits every
> tenant starts with. Somebody breaks the filter at Entra: within ten minutes
> four of the forty are suspended, and the fifth is not, and puts contoso on
> hold. fabrikam's directory goes on as it was, since the hold is in contoso's
> row.

### 🚪 `ScimDeactivation` — the current decision for one departure

One request of the directory's that somebody leave, and where it has got to,
including a routine suspension nobody had to look at. The rolling count uses its
indexed application time. Unresolved retries share a decision, and a fresh
departure after a reactivation gets a new one, while the one before still counts
until it falls out of the window. This row and 🛟 `ScimProtection` are the
source for policy checks, and never the events that explain them. No SCIM
payload, no profile and no operator's words are kept on it
(`proto/app/scim.proto`), and a resolved one goes under the deployment's audit
policy ([operating.md](operating.md#scim-review-retention)).

> erin was the fifth, and she is in fact leaving. Her row says `held`, and she is
> as she was; Entra asks again and it is the same row, seen once more. **admin**
> approves it, Entra asks again before the approval runs out, and she is
> suspended and the row says so. Brought back, and suspended again a year later,
> she is a new row.

## The record

None of these has a foreign key but 📰 `Event` and 🧩 `Fact`, which is the one
place in the schema that is true: `tenant_id`, `actor_id` and `object_id` are
plain columns, because a record has to outlive what it names. A foreign key
would mean either that a tenant can never be destroyed, or that destroying one
destroys the record of what was done in it. The two that have one are a tenant's
history of its own doings, and leave when they expire or with their tenant.

### 📖 `Audit` — one write that happened, and who made it

Written for every request that changed something, **inside the transaction that
changed it**, so the trail and the data it is about hold or fall together.
Nothing writes one by hand: a deployment refuses `Add`, the one RPC that
writes, since a trail somebody can edit is evidence of nothing. It is filed
under the tenant of the **object** and not the actor -- `object_id` is what a
history is asked with, and filing it under the actor would hide from a tenant
what was done to it.

The wall is the OR of three columns (`tenant_id`, `actor_tenant_id`,
`counterpart_tenant_id`), so both parties to a cross-tenant write can read the
record without either holding a scope wide enough to see the other. `value` is
the row as the event left it, erase included, so a softly erased row's contents
live on here -- which is what the retention policy in `docs/operating.md` is
for, and what `roster forget` destroys per person.

> Every write contoso made above wrote a row here, inside the same transaction:
> whoever made it as the actor, the row they touched as the object, and what it
> looked like afterwards. **admin** signing in to the admin console wrote one too, in
> the control plane's own trail, which contoso cannot read. When contoso has to
> answer *who put erin in on-call*, this is the only table that can.

### 👁️ `Access` — one call that read or wrote somebody's personal data

What the trail is not. The trail holds **writes**, without where they came from,
and its `object_id` is the row that changed; this is who **saw** what -- who
asked, in which tenant, from where, the RPC, whose rows the answer carried, and
how it ended (payday#111). The `access` interceptor writes it from what each
call carried, and a command at the box writes it under the operator `--as`
named (#221); a call that carried nobody's data leaves nothing, and nothing
else writes one -- `AccessService` answers a `Get` and a `List`.

It is kept as the trail is: a kind of the trail's archive, `access`, so the same
passes archive, checkpoint and destroy it with its tenant, under that kind's own
window ([operating.md](operating.md) § *Who read whose data*) -- on the data
plane; no pass runs on the control plane, and its own record is kept for good.
The wall is the OR of `tenant_id` and `actor_tenant_id`.

> **admin** opens alice's row at the admin console, and a row here says so: who,
> from where, which RPC, and that the answer carried alice. contoso, asked who
> looked at her record, reads it under their own tenant.

### 📰 `Event` — one operation: what was done, by whom and why

It comes with payday's Past, and `proto/roster/payday/event.proto` is the
argument for it. roster has one writer of them today, the guard of
[SCIM protection](scim.md#scim-protection), which records a typed event in the
same transaction as each decision. The rows it decides by are 🛟
`ScimProtection` and 🚪 `ScimDeactivation`; an event explains the decision and
its parent batch, and no policy is checked against one. The admin console reads
them through the tenant's scoped history method, `TenantService/ScimHistory`, and
how long they are kept follows the deployment's audit policy
([operating.md](operating.md#scim-review-retention)).

> **admin** discards four of contoso's held departures at once, with one reason.
> That is an event for the decision, which has the reason, and a child of it for
> each of the four. contoso's history at the admin console is where they are
> read.

### 🧩 `Fact` — one field of one row, from a moment on

The other half of payday's Past, which comes with 📰 `Event`:
`proto/roster/payday/fact.proto` is the argument for it. **roster writes none**:
field-level facts are unused, and the table is there because the two come
together.

> erin moves desks and her 📞 `Phone` changes. 📖 `Audit` has the write, and
> there is no row here about it, nor about anything else of contoso's.

### 📤 `Outbox` — a write that has to be published even if this process dies

`payday/watch` publishes in-process once the handler has answered **without an
error**, which leaves a gap: the commit and the publish are two steps, and a
process that stops between them loses the event with nothing to say so. A broker
does not close it -- putting Kafka behind the seam moves the publish, not the
commit. The only thing that closes it is writing the event **in the
transaction**, as a row.

It is normally a project because a stream of deltas needs exactly-once delivery.
payday sends **state**, so a row published twice says the same thing the second
time, at-least-once is correct, and what is left is a table, a recorder and a
loop. Rows are deleted once published, which is the whole difference from
📖 `Audit`: a trail is kept forever, a queue is empty when everything is working.

> The same writes queued an event here, so that an app holding a `SyncService`
> stream hears about alice's suspension even if the process that made it died
> between the commit and the publish. By the time anybody looks, the row is
> usually gone: an empty queue is what working looks like.

### 🗄️ `Archived` — one blob of the trail's archive, as the database accounts for it

A chunk of the archive is named by its digest, so its bytes cannot change
without its name changing. What the name does not say is whether the archive
still holds **what it should** -- a chunk taken away looks like any other
absence. So the account of what should be there is kept where the archive's own
credentials do not reach: a row here before a chunk is written and settled
after, the same for an erase, each signed by the deployment's key, and numbered
by the checkpoint it was first in and first not in. `roster trail verify` reads
the two against each other. Served to nobody, and of no tenant.

> The first pass that moves contoso's older trail rows out of the table writes a
> row here for each chunk before the chunk exists. A chunk gone from the bucket
> a year later is one this table still says should be there.

### 🧾 `Owed` — an erasure the archive still owes

Forgetting somebody is one transaction in the database, and the archive takes
part in no transaction. So the database's half is done in it, and the
archive's half is written down in it as owed: a rollback takes the row with it,
a commit keeps it for whatever pays it -- the process straight after its commit,
or the next pass, which `serve` makes in every deployment whether or not its trail
has a retention window -- and the row goes once both halves are done. `Outbox`'s
shape, for `Outbox`'s reason. A legal hold that keeps part of an erasure keeps
the row.

> `roster forget @contoso/alice` blanks her in the database, and leaves a row
> here saying the archive has the same to do. The pass that does it removes the
> row; one that finds contoso held leaves it, and says whose hold.

### 🔏 `RowSeal` — what vouches for the personal fields of a row

The trail's digest leaves out the fields a kind declared `personal`: a line of
the trail is copied to the archive and kept for years, and a keyed MAC of
somebody's address kept that long is something of them that outlives their
erasure. The seal over those fields lives with the row instead -- one a row,
under the row's own identifier, written in the transaction of the write it
seals, removed with the row and blanked when the person is forgotten. Never on
the trail and never in the archive. Only a deployment that digests its trail
(`audit.digest.key`) writes any.

> With a digest key named, every write of alice's row seals it here. Her address
> altered in the table by somebody with the database's password is a row whose
> seal no longer matches, which `roster trail rows` finds.

### 🏷️ `StoreMark` — what a database says of itself

One row to a database: that it is roster's, which payday last migrated it, and
the number of what payday stores. The migration writes it, and `serve` reads it
before anything else where it does not migrate, so that a database of another
app's, one a newer payday wrote and one nothing has migrated are each refused
by name.

> contoso's deployment says here which payday made its tables. A build whose
> payday knows no such number is refused it, rather than serving rows it would
> misread.

## Every entity at a glance

**Domain** is the number written into the ninth byte of every identifier of that
entity, and the key a per-kind retention policy is written against. It is chosen
once and never reused -- an identifier outlives the row it named, so handing a
retired number to something else makes old trail rows say the wrong word. 1 to
6 are payday's, and so are the last three a byte holds, which is why an app's own
entities start at 7. 📰 `Event` and 🧩 `Fact` are payday's too, and 35 and 36 are
the numbers roster gave them, since payday leaves theirs to the app.

**Declared in** is where the schema is -- `proto/app/` for roster's own, the
copied-in `proto/roster/payday/` for the entities it inherits, and *+ overlay* for the
two it adds fields to in `proto/ext/payday/`. The fields are **not** listed here on purpose: a column list
in prose is wrong on the commit that adds a field, and the declaration is two
clicks away and carries the argument as well.

**Wall** is how the tenant a row belongs to is reached. **Watch** is whether the
entity streams its changes. **Erase** is soft (stamped, and the row stays) or
hard (gone).

**A soft erase destroys nothing, and no act destroys one row of somebody's.** What
somebody takes off their own account -- an address, a number, an account at a
provider, a second factor, a key -- is stamped `date_erased` and read by nothing
from then, and the row stays with its value: the address, the subject, the key's
name. It goes when the whole person is forgotten (`roster forget`, or
`holder.forget_after` after they leave), and at no moment before; the other hard
deletes are a tenant's destruction, a consent past `consent.keep`, the SCIM retention pass, and the expiry
sweeps of sessions, delegations, links, sign-ins half made and claims on a
hostname. So *remove my old address* is answered by an erase and satisfied only by
the forget of the person, and a deployment that owes somebody the destruction of
one datum has no verb for it short of that.

| entity | domain | wall | watch | erase | declared in |
| --- | --- | --- | --- | --- | --- |
| 🏢 `Tenant` | 1 | the wall itself | -- | hard | `proto/roster/payday/tenant.proto` + overlay |
| 👤 `Holder` | 2 | `tenant` edge | yes | soft | `proto/roster/payday/holder.proto` + overlay |
| 📖 `Audit` | 3 | `tenant_id` OR `actor_tenant_id` OR `counterpart_tenant_id` | -- | hard | `proto/roster/payday/audit.proto` |
| 📤 `Outbox` | 4 | `global:` — served to nobody | -- | hard | `proto/roster/payday/outbox.proto` |
| 🗄️ `Archived` | 5 | `global:` — served to nobody | -- | hard | `proto/roster/payday/archived.proto` |
| 👁️ `Access` | 6 | `tenant_id` OR `actor_tenant_id` | -- | hard | `proto/roster/payday/access.proto` |
| 🧾 `Owed` | 254 | `global:` — served to nobody | -- | hard | `proto/roster/payday/owed.proto` |
| 🏷️ `StoreMark` | 253 | `global:` — served to nobody | -- | hard | `proto/roster/payday/storemark.proto` |
| 🔏 `RowSeal` | 255 | `tenant_id` | -- | hard | `proto/roster/payday/rowseal.proto` |
| 📍 `Site` | 7 | `tenant` edge | yes | soft | `proto/app/site.proto` |
| 🪪 `Identity` | 8 | via `holder.tenant`, stamped | yes | soft | `proto/app/identity.proto` |
| 📧 `Email` | 9 | via `holder.tenant`, stamped | yes | soft | `proto/app/email.proto` |
| 📞 `Phone` | 30 | via `holder.tenant`, stamped | -- | soft | `proto/app/phone.proto` |
| 🤝 `Relation` | 31 | via `holder.tenant`, stamped | -- | soft | `proto/app/relation.proto` |
| 🎽 `Team` | 10 | `tenant` edge | yes | soft | `proto/app/team.proto` |
| 🚩 `SiteMembership` | 11 | via `holder.tenant` | yes | soft | `proto/app/membership.proto` |
| 🏅 `TeamMembership` | 12 | via `holder.tenant` | yes | soft | `proto/app/membership.proto` |
| 🔒 `Credential` | 13 | via `holder.tenant` | yes | soft | `proto/app/credential.proto` |
| 🔑 `ApiKey` | 14 | via `holder.tenant` | -- | soft | `proto/app/apikey.proto` |
| 📛 `Badge` | 32 | via `holder.tenant`, stamped | -- | soft | `proto/app/badge.proto` |
| 📜 `Role` | 15 | `tenant` edge | -- | soft | `proto/app/role.proto` |
| 👥 `Group` | 16 | `tenant` edge | -- | soft | `proto/app/group.proto` |
| 🫂 `GroupMembership` | 17 | via `holder.tenant` | -- | soft | `proto/app/membership.proto` |
| 📣 `GroupExposure` | 28 | via `group.tenant` | -- | soft | `proto/app/group.proto` |
| 🔗 `Binding` | 18 | via `role.tenant` | -- | soft | `proto/app/role.proto` |
| 🎫 `Delegation` | 19 | via `holder.tenant` | -- | soft | `proto/app/delegation.proto` |
| 🌐 `Host` | 20 | `tenant` edge | -- | soft | `proto/app/host.proto` |
| 📮 `MailDomain` | 21 | `tenant` edge | -- | soft | `proto/app/host.proto` |
| 🔎 `HostProof` | 26 | `tenant` edge | -- | soft | `proto/app/host.proto` |
| 🎟️ `Nomination` | 27 | `tenant` edge | yes | soft | `proto/app/nomination.proto` |
| ⏳ `Continuation` | 22 | via `holder.tenant` | -- | soft | `proto/app/continuation.proto` |
| ✨ `Link` | 23 | via `holder.tenant` | -- | soft | `proto/app/link.proto` |
| 🍪 `Session` | 24 | via `holder.tenant` | -- | soft | `proto/app/session.proto` |
| 🔌 `Connection` | 25 | `tenant` edge | -- | soft | `proto/app/connection.proto` |
| ✍️ `Consent` | 29 | via `holder.tenant`, stamped | -- | soft | `proto/app/consent.proto` |
| 🪞 `ProfileProvider` | 33 | `tenant` edge | -- | soft | `proto/app/profile_provider.proto` |
| 📷 `ProfileSource` | 34 | via `holder.tenant`, stamped | -- | soft | `proto/app/profile_source.proto` |
| 📰 `Event` | 35 | `tenant` edge | -- | hard | `proto/roster/payday/event.proto` |
| 🧩 `Fact` | 36 | `tenant` edge | -- | hard | `proto/roster/payday/fact.proto` |
| 🛟 `ScimProtection` | 37 | `tenant` edge | -- | soft | `proto/app/scim.proto` |
| 🚪 `ScimDeactivation` | 38 | `tenant` edge | -- | soft | `proto/app/scim.proto` |

`id` is on everything and `date_created` on everything but 🔏 `RowSeal`, and
both are left out above, and so are
`date_updated` and `date_erased` wherever an entity has them. Neither is
everywhere. `date_created` is when the row was made, stamped as it is made: an
`Add` carries the field, and a request at a port that fills it in is refused
(`cmd/undated.go`), since a list is in that order and a cursor is a place in it. `date_updated` is the version a `Patch` compares against, which
📖 `Audit`, 👁️ `Access`, 📤 `Outbox`, 🧾 `Owed` and 🔏 `RowSeal` do not carry -- a
row written once and never revised, or written over whole, has no version to
disagree about. 🏢 `Tenant`, `Event`, `Fact` and the record have no `date_erased`. They erase hard.

Field numbers are read **by name** across every entity, which is what lets one
generator write the same code for all of them:

| | |
| --- | --- |
| **1** | the key |
| **2** | the tenant |
| **3** | a set smaller than a tenant — 📍 `Site` |
| **4–7** | `alias`, `name`, `desc`, `labels` |
| **8–12, 16+** | the app's own |
| **13/14/15** | `date_updated`, `date_erased`, `date_created` |

An entity that does not want 4–7 leaves those numbers **empty** rather than
spending them on something else.

## Where the argument is

| | |
| --- | --- |
| `proto/app/*.proto` | the entity, and the whole argument for it |
| `proto/roster/payday/*.proto` | payday's own, **copied in** — do not edit; write an overlay in `proto/ext/payday/` |
| `internal/ent/migrate/schema.go` | the tables as they are actually created |
| `docs/baseline.md` | what a normal user may rely on, and the test that pins each promise |
| `docs/operating.md` | what an operator does with these |
