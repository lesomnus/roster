# Permissions

Deny by default. A caller may call a method when something written down says so,
and nothing does until you write it.

This page is ordered by rule. [permissions-by-example.md](permissions-by-example.md)
takes one company and runs every way a grant is scoped to a site or to an app,
case by case, with what `site` and `app` mean on each row.

## The one thing the gate reads

A **role** is a list of methods. A **binding** attaches one to somebody.

```sh
roster --as admin role add @newco/support '{"methods":["/roster.HolderService/Get",
                                            "/roster.HolderService/Portrait",
                                            "/roster.HolderService/Banner",
                                            "/roster.HolderService/List"]}'

echo '{"role":  {"slug":{"alias":"support","tenant":{"alias":"newco"}}},
       "holder":{"slug": {"alias":"alice",  "tenant":{"alias":"newco"}}}}' \
  | roster --as admin binding add -
```

A method is written in full — `/roster.HolderService/Get` — and `*` is allowed
in either half:

| | |
| --- | --- |
| `/roster.HolderService/Get` | one method |
| `/roster.HolderService/*` | every method of one service |
| `/roster.*/*` | every RPC roster serves, now and after an upgrade |

A pattern is evaluated rather than expanded, so two replicas on different
versions agree about what somebody holds.

**A person's picture is a method of its own.** Reading somebody's row is
`HolderService/Get`; seeing their face is `HolderService/Portrait`, which
answers the picture's bytes, and which a page asks before it draws one -- with
nothing to ask about, it draws the placeholder. So a role, key or delegation
that names `HolderService/Get` and is to show pictures names
`HolderService/Portrait` too; `HolderService/*` has it. A role a build
before #692 wrote, when a picture was on the rows `Get` and `List` answered,
names no `Portrait`, and nothing widens it at a migration now: it is widened
by hand, as the banner's methods and `Original` are below
([operating.md](../operating.md#pictures)).
Whom it answers about
is whom `Get` does, and everybody may see their own
([What somebody does to their own account](#what-somebody-does-to-their-own-account)).

**A banner is a method of its own too.** A holder's banner, the wide picture
beside the portrait, is `HolderService/Banner`, and a role that names
`HolderService/Portrait` shows no banner until it names `HolderService/Banner`
as well; `HolderService/*` covers both. Nothing a role held was taken away for
it, so no role was widened for it either
([operating.md](../operating.md#pictures)). That is so of `self-service` too:
a tenant is made with `HolderService/ChangeBanner` and `/Banner` in it, and a
tenant an earlier build made has the role as that build wrote it, so nobody
there changes or sees their own banner until somebody gives the role the two:

```sh
roster --as admin role widen @newco/self-service '{"methods":["/roster.HolderService/ChangeBanner","/roster.HolderService/Banner"]}'
```

**The original a picture is cropped from is a method of its own, the third.**
A portrait and a banner each keep the image they were made from, so a page can
crop it again (#780), and `HolderService/Original` answers it: the image as
it was handed over, larger than anything a page draws, and kept for its owner
and whoever edits their pictures. A role that names `HolderService/Portrait`
and `HolderService/Banner` is not answered it until it names
`HolderService/Original` too; `HolderService/*` covers it. A tenant is made
with it in `self-service`, and a tenant an earlier build made has the role as
that build wrote it, so nobody there reads their own original until somebody
gives the role it -- a new crop sent without it is still written:

```sh
roster --as admin role widen @newco/self-service '{"methods":["/roster.HolderService/Original"]}'
```

A role is given more with `role widen`, which adds methods and takes none away
-- one it already holds, or a pattern of it covers, is not added twice:

```sh
roster --as admin role widen @newco/support '{"methods":["/roster.HolderService/Search"]}'
```

It is what an app gives the roles it shipped at an upgrade, over the wire
([apps.md](../apps.md) § *The roles an app ships*), and it is a grant like any
other write here: every method the role would hold has to be yours to hand out.

Some methods hand over more than they read as -- *may send recovery links* is
every account of the tenant -- and `role hands-over` says which of a list are
those, before it is written into a role or bound
([wide-grants.md](wide-grants.md) § *What says so when one is granted*):

```sh
roster --as admin role hands-over '{"methods":["/roster.VouchService/Link"]}'
```

And after: `role add`, `role widen` and `binding add` print on standard error
each grant the write made that hands over more than it reads as -- what it
reads as, what it is where it is held, and its heading on that page -- below the
row they print as ever; of all of roster, `/roster.*/*`, one note saying so. Nothing is refused, stdout is the row alone, and the
exit status is the write's.

And fewer with `role narrow`, which takes out every entry a method you name
covers -- so a pattern takes everything under it -- and adds none:

```sh
roster --as admin role narrow @newco/support '{"methods":["/roster.HolderService/Search"]}'
```

A method you name that the role still reaches through something left in it is
refused, rather than answered as taken out: narrowing a role holding
`/roster.HolderService/*` by `/roster.HolderService/Search` would leave it
calling exactly that. Take the pattern out, and widen by what it should keep.
The user console's *roles* tab does both, a method at a time.

`/roster.*/*` deliberately does **not** cover payday's own package —
`TokenService` is outside it. A deployment that wants it grants it on
purpose.

## What a caller may see

Two separate questions, and both are answered before your code runs:

- **the wall** narrows every read to the tenants the caller belongs to. It is a
  predicate on the query, so it applies to reads and not to `Add` — there is no
  row yet to narrow.
- **the gate** decides whether the method may be called at all, and for an `Add`
  it also checks that the rows the new row hangs off are ones this caller can
  see.

Neither is a thing you configure. The wall comes from the credential and the
gate from the roles.

## Four ways a binding reaches somebody

`cmd/policy.go` answers from four sets, and a binding's site narrows rather
than widens. Getting this wrong in either direction is how permission systems leak,
so it is worth reading once:

| | | |
| --- | --- | --- |
| **Binding** → holder | a role written to one person | widens |
| **Binding** → group | a role written to a **group**, so everybody in it | widens |
| **TeamMembership** | a role of roster's held inside one team | widens, at the team's site |
| **TeamMembership** appointed | a team's manager (`date_appointed`), whatever their role | widens, to that team's `Add` and `Erase` of members, at the team's site |
| **GroupMembership** with a role | a manager's, for one group: its maker's, or somebody appointed | widens, to that group's membership writes and its name |
| **Binding.site** | the same role, but only within one site | narrows |

**A binding is made once.** One role to one person or one group in one place is
one row, and adding it again answers `AlreadyExists`, where "in one place" is a
site or the whole tenant. Two rows of one grant were a grant somebody took away
and still held: erased from the list, and still answered. One that was erased
may be made again.

> **A grant is any write that changes what the gate will answer for somebody.**

Which is wider than the writes that name a role. `GroupMembership.Add` names
none and hands over every binding written to that group; `ApiKey.Issue` names none
and hands over a credential that acts as somebody, and so does
`NominationService/Add` -- an app's key answered as somebody in this tenant. All
of them are refused unless the caller already holds what they are handing out.

## A group

People who belong together for the purpose of being granted things at once.

```sh
roster --as admin group add @newco/oncall

echo '{"group": {"slug":{"alias":"oncall","tenant":{"alias":"newco"}}},
       "holder":{"slug": {"alias":"alice", "tenant":{"alias":"newco"}}}}' \
  | roster --as admin group-membership add -

echo '{"role": {"slug":{"alias":"support","tenant":{"alias":"newco"}}},
       "group":{"slug":{"alias":"oncall", "tenant":{"alias":"newco"}}}}' \
  | roster --as admin binding add -
```

A group is a **tenant-wide** set. Its members may sit in different sites, which
is the difference from a team.

**A group says whose it is** (`app`, the holder an app is answered as; none is
the tenant's own), fixed when it is made. An app's users are the people in its
groups and the people bound its roles, so a role of an app's is bound to a
person or to a group of **that** app, and a group of an app's takes that app's
roles and no other:

```
group: a role of @newco/loft's is bound to a person or to a group of @newco/loft's, and @newco/oncall is the tenant's own
group: @newco/loft-users is a group of @newco/loft's, which is bound a role of @newco/loft's and no other, and @newco/support is roster's
```

So taking somebody out of an app is ending their place in its group, or their
binding, and there is no exclusion to write. Bound to a group somebody else
keeps -- the directory's `employees` -- a person would hold the app's role for
as long as they were in it. A role of roster's bound to a group of the tenant's
is as it always was. What ends the app's holder ends its groups, with its roles,
and a restore of the holder brings back neither.

### Its managers

**Whoever makes a group manages it**: `group add` by somebody of the tenant
puts them in it, carrying the tenant's `group-manager` role, which roster makes
the first time a group needs it. A group made at the box, by a file, or by a
deployment's key has nobody of the tenant making it, and no manager.

Anybody else is appointed. A membership that carries a role held **in the
group** makes its holder the group's manager:

```sh
# Only where nobody of the tenant has made a group yet: the first time one is,
# this role is made with it, naming these four.
roster --as admin role add @newco/group-manager \
  '{"methods": ["/roster.GroupMembershipService/Add", "/roster.GroupMembershipService/Erase", "/roster.GroupService/Update", "/roster.GroupService/Erase"]}'

echo '{"group": {"slug":{"alias":"oncall","tenant":{"alias":"newco"}}},
       "holder":{"slug": {"alias":"bob",   "tenant":{"alias":"newco"}}},
       "role":  {"slug": {"alias":"group-manager", "tenant":{"alias":"newco"}}}}' \
  | roster --as admin group-membership add -
```

bob may now put people into `oncall`, take them out, say what it is called
(`group update`: its name and its note, never its alias) and erase it -- which
is held to what every erase of a group is: nobody erases one that hands out
what they do not hold -- and do none of that to any other group -- the gate lets him through for the method, and `server/core`
refuses every group but the one he holds it in. Being a plain member of a group
is not managing it.

- **Such a role is roster's, names those four methods and nothing else**, and
  belongs to no site: a role of an app's is refused, since it names nothing a
  manager does at roster. The gate holds a role held in a group everywhere; only these writes are
  narrowed back to the group. A tenant's own `group-manager` naming fewer is
  used as it stands -- one whose managers do not rename groups keeps them so --
  and one naming anything else is refused where a group is made.
- **Appointing a manager is held to what the appointer holds through a
  binding**, so a manager does not make another. A tenant's administrator does.
- **A place's role is said when the place is made.** Over the wire it is not
  changed on a place that is there: a member is made a manager, or a manager
  stood down, by taking their place away and adding it again with the role or
  without. A group's own name and note are changed (`group update`); its alias
  is not.
- **A manager is a member.** Kept out of the group they would protect nothing,
  since they could put an accomplice in.
- **It does not replace the rule below.** A group bound to a role still asks
  whoever puts somebody in to hold what it hands out; a manager is a member and
  holds it already.
- **Managing a group is not seeing it.** The wall narrows by where somebody's
  bindings reach, as for every read: a group of a site through a binding there,
  a group of no site through a binding across the tenant.

## A site

A place: a region, an office, a subsidiary. It bounds what a binding reaches.

```sh
roster --as admin site add @newco/eu

roster --as admin role add @newco/eu-support \
  '{"site":{"slug":{"alias":"eu","tenant":{"alias":"newco"}}},
    "methods":["/roster.HolderService/Get","/roster.HolderService/Portrait","/roster.HolderService/Banner"]}'

echo '{"role":  {"slug":{"alias":"eu-support","tenant":{"alias":"newco"}}},
       "holder":{"slug": {"alias":"alice",     "tenant":{"alias":"newco"}}},
       "site":  {"slug": {"alias":"eu",        "tenant":{"alias":"newco"}}}}' \
  | roster --as admin binding add -
```

A binding with no site reaches the whole tenant. One made in a site reaches that
site alone — and that is also the scope the escalation rule compares, so a site
administrator can grant inside their site and not across the tenant.

**What is said of a site is said when it is made**, but for its name, which
`site rename` changes under the version read. Its alias, its description and
its labels are not changed over the wire, since no port serves a general write
([cli.md](cli.md)). At the box `roster site patch` changes them; otherwise a
site is erased and made again, which takes what is in it out first (below).
And **nothing reads a site's labels**: a binding names one site or none, and no
grant selects sites by a label.

**Each thing somebody holds reaches where it was given, whatever else they
hold.** A call is narrowed to where its caller holds *the method it is*.
Somebody bound a role that reads teams across the tenant, and another that
erases them in Seoul, reads every team and erases Seoul's: the first role shows
them Busan's team and does not carry the second one there.

### The people of a site

A person is in a site by a `SiteMembership` -- several, if they work at one and
audit another -- and **a grant made in a site reaches the people who are in
it**, and what is theirs: their addresses, numbers, identities, keys, where
they are signed in.

```sh
echo '{"holder":{"slug":{"alias":"park","tenant":{"alias":"newco"}}},
       "site":  {"slug":{"alias":"eu",  "tenant":{"alias":"newco"}}}}' \
  | roster --as admin site-membership add -
```

That is a site's helpdesk. Bind somebody a role naming
`CredentialService/Issue` and `HolderService/Update` in `eu`, and they reset
the password of somebody of `eu` and edit their profile. Somebody of another
site is `NotFound` to them, as a team of another site is. Three things it does
not make them:

- **Who is of a site is not the site's to say.** `SiteMembership`'s `Add` and
  `Erase` are held across the tenant: otherwise somebody bound in `eu` puts
  anybody in `eu`, and is then their helpdesk.
- **Nor is a person theirs to make or erase.** `HolderService/Add` and `/Erase`
  are the tenant's as a whole; a site suspends somebody of its own
  (`HolderService/Disable`), which stops them, and does not take them out of the
  tenant.
- **Nor does it reach somebody wider than they are**, of their site or not: the
  tenant's administrator who is of `eu` is seen, and the rule about writing a
  way in ([below](#and-you-cannot-write-a-way-into-an-account-wider-than-yours))
  refuses their password as it always did.

Somebody reads and writes what is **their own** wherever they are, or nowhere:
what is narrowed is the reach of a grant. And a place in a team or a group is
read where the team or group is -- a `TeamMembership` of another site's team is
not there either.

**Somebody of no site** is seen and reached by whoever holds the method across
the tenant, and by themselves: no grant made in a site reaches them. That is
everybody a directory provisions, until the tenant says which site they are
of -- and everybody, in a tenant that uses no sites, where nothing here
changes anything.

**To let a site see the whole tenant and act on its own**, bind the read
across the tenant and the write in the site. The two are narrowed apart,
since each call is narrowed by the method it is:

```sh
# kim reads everybody of newco ...
echo '{"role":  {"slug":{"alias":"directory","tenant":{"alias":"newco"}}},
       "holder":{"slug":{"alias":"kim",      "tenant":{"alias":"newco"}}}}' \
  | roster --as admin binding add -

# ... and resets the password of somebody of eu.
echo '{"role":  {"slug":{"alias":"helpdesk","tenant":{"alias":"newco"}}},
       "holder":{"slug":{"alias":"kim",     "tenant":{"alias":"newco"}}},
       "site":  {"slug":{"alias":"eu",      "tenant":{"alias":"newco"}}}}' \
  | roster --as admin binding add -
```

Bound to a group everybody is in, the first is a tenant whose people all see
each other, whichever site they are of.

**A site is erased when nothing is in it.** A role, a binding, a team and a
group may each be a site's, and one still there refuses the erase, which says
what is left: a binding that outlived its site would go on counting for a place
nobody can see any more. Take them out, and then the site. A binding of a role
that was erased since is still one of them: it gives nobody anything, and is
erased like any other. It holds when two act at once: of an erase and something
put in the site in the same moment, one is refused -- the erase because the
site has something in it, or the other because there is no such site.

**A row a read is asked to bring along is read by its own rule.** A `Get` may
ask for the rows its row points at (`select`: a membership's team, the team's
site, a role). Each is narrowed as it is when asked for by itself -- to the
tenant, and to the sites the caller sees -- and one out of reach comes back as
its reference alone, as it does when nobody asked for it.

**And what is the tenant's as a whole needs a binding across it.** A role that
reaches somebody only in a site or only in a team writes none of these, whatever
its methods say:

- the tenant itself: `TenantService`'s `Close`, `Restore` and `Update` --
  shutting everybody out, letting them back, and setting how all of them sign in
  (`config.password`, `config.leave`, `config.enrol`, `config.routed_only`,
  `config.second_factor`, `front_door`);
- the directories its people arrive through (`Connection`), the names it answers
  at and the claims to them (`Host`, `HostProof`), where an address at its
  domains signs in (`MailDomain`), who an app's key is answered as
  (`Nomination`), and the sites it is divided into (`Site`) -- every write of
  each;
- which relying party's tokens carry a group (`GroupExposure`), shown and taken
  away. The group may be a site's, and what its name means at that party is
  not: it grants there whatever that party grants on it, which no rule here can
  measure;
- a person made or erased (`HolderService/Add`, `/Erase` -- their own, by
  leaving, is theirs), and who is of which site (`SiteMembership`'s `Add` and
  `Erase`);
- a team or a group of **no** site, made: it is the tenant's, and somebody
  bound in a site makes one in that site;
- the trail (`AuditService`), read. A line of it is about whatever was written,
  wherever, and carries what the write said.
- a connection's kept client secret (`ConnectionService/Reveal`), read -- and
  that by a front door's deployment key narrowed to the tenant alone: a person,
  a session and a tenant's key are refused it whatever they hold
  ([wide-grants.md](wide-grants.md) § *`ConnectionService/Reveal`*).

The gate counts every place a role reaches, which is right for rows a site
narrows; none of these is a site's. Rows that carry a site -- roles, bindings,
teams, groups -- are scoped by it, and the granting rules above hold them to it.

A role that names a site may only be bound in that site.

`SiteMembership` is **who a grant made in a site reaches**, and nothing else:
being of a site gives somebody no sight of it and nothing to do there. What
does is a binding made in that site, to them.

## Held for one app

A binding narrows a role of roster's by a site, or **by an app** (`app`, the
holder the app is answered as) -- never both. Held for an app, it reaches what
is that app's and nothing else of the tenant's:

- a role whose `app` it is, and a binding of such a role;
- a binding of a role of roster's that is for that app;
- a group whose `app` it is (§ *A group*), and a place in such a group;
- a key whose `app` it is ([ways-in.md](ways-in.md) § *A key for an app*),
  whoever's key it is.

```sh
echo '{"role":  {"slug":{"alias":"app-administrator","tenant":{"alias":"newco"}}},
       "holder":{"slug":{"alias":"alice",            "tenant":{"alias":"newco"}}},
       "app":   {"slug":{"alias":"loft",             "tenant":{"alias":"newco"}}}}' \
  | roster --as admin binding add -
```

That is **an app's administrator**: alice makes Loft's roles and groups, binds
the one to the other and to people, puts people in and takes them out, lists
Loft's roles, bindings, groups and members -- and sees nothing of another app's
or the tenant's, refused writing any of it:

```
role: you hold /roster.BindingService/Add for @newco/loft, and this binding is not @newco/loft's
```

What it takes:

- **A role of roster's naming nothing but the verbs that reach an app's rows**:
  `RoleService`'s `Add`, `Get`, `List`, `Widen`, `Narrow` and `Erase`,
  `BindingService`'s `Add`, `Get`, `List` and `Erase`, `GroupService`'s `Add`,
  `Get`, `List`, `Update` and `Erase`, `GroupMembershipService`'s `Add`,
  `Get`, `List` and `Erase`, `ApiKeyService`'s `Get`, `List` and `Erase`, and
  `HolderService/Reaches`, each by its whole name -- and not
  `ApiKeyService/Issue`: minting a key is the person's own. One naming anything else is
  refused a binding for an app, as a manager's role naming anything else is.
  roster makes `app-administrator`, naming these, the first time it is needed
  (`roster app install`), and a tenant's own of that name naming fewer is used
  as it stands.
- **The gate counts it for those verbs and no other**, whatever the role names
  after it is bound: for anything else of roster's it is as if it were not
  held.
- **Each of them is held to the app's rows** unless the caller also holds it
  across the tenant: a list answers the app's rows, a read of another row is
  `NotFound`, and a write of one is refused, as above. A role or a group made by
  somebody who holds `Add` for one app alone is the app's, and is refused
  without that `app` rather than given it. `Reaches` held for one app alone is
  answered at that app, and refused at roster and at every other app.
- **Held for an app and in a site both**, they are two grants, and each
  reaches what it reaches: a list answers the rows of that site and the rows
  of that app, each once, and a write is let through where either reaches the
  row. Neither reaches past itself by the other: a binding of the site's role
  to somebody who is not of the site is `NotFound`, as it is to the grant in
  the site alone, and a row that is neither the site's nor the app's is
  refused as above.
- **A binding of an app's own role says no app**: the role says whose it is.
- **What they hand out at the app itself** -- its methods, in a role of the
  app's -- is a role of the app's bound to them as well (§ *You cannot hand out
  what you do not hold*).

- **What ends the app's holder ends the bindings for it**, with its roles, its
  groups and the keys for it, whoever's they are, and a restore of the holder
  brings back none of the four.

`MeService/Get` and `Reaches` at roster say the verbs among `methods`, as the
gate would let them through -- *may they ever call this* -- and say which apps
they are held for in `apps`, beside `sites`, each once in the order of their
identifiers. `everywhere` holds none of them: it is what is held across the
whole tenant. `Reaches` at that app is answered to them ([apps.md](../apps.md)).

## A team

A set of people **within a site**, each holding a role in it.

```sh
roster --as admin team add @newco/eu-ops '{"site":{"slug":{"alias":"eu","tenant":{"alias":"newco"}}}}'

echo '{"team":  {"slug": {"alias":"eu-ops","site":{"slug":{"alias":"eu","tenant":{"alias":"newco"}}}}},
       "holder":{"slug": {"alias":"alice", "tenant":{"alias":"newco"}}},
       "role":  {"slug":{"alias":"eu-support","tenant":{"alias":"newco"}}}}' \
  | roster --as admin team-membership add -
```

**A team is named within its site, not its tenant.** `TeamRefBySlug` carries a
`site`, so a team created without one can only be referred to by identifier:

```sh
roster --as admin team list -o name  # and use the identifier
```

A team of no site is the tenant's, and its name is unique among the tenant's
teams of no site: a second `board` there answers `AlreadyExists`, as a second
`eu-ops` in `eu` does.

**What is said of a team is said when it is made**: its site
never changes, and over the wire neither do its alias, its name and its
description. `roster team patch` at the box changes those; otherwise the team
is erased and another made, and its people added to that one. The role on
somebody's place in it is replaced, or cleared, by `team-membership
change-role`, under the version read.

The role a team membership names is granted at the team's site — a team with no
site answers the tenant. Which is why attaching a role to somebody *is* granting
it, and is checked as one.

### Its managers

A member is **appointed** to manage their team, and the appointment is not a
role: it is a moment on their place (`TeamMembership.date_appointed`), written
by `team-membership promote` and cleared by `team-membership demote`. Neither
reads or writes the role, the place or when they joined.

```sh
roster --as admin team-membership promote 01a1e7f0-…   # since now, alice manages eu-ops
roster --as admin team-membership demote 01a1e7f0-…    # and is a member again, with the role she had
```

A manager may put people into **that team** and take them out
(`TeamMembershipService/Add` and `/Erase`), and nothing else: not another team
of the site or of another, not a member's role (`ChangeRole`), not appointing
or standing down a manager (`Promote`, `Demote`), not the team itself. The gate
lets them through for the two methods, and `server/core` refuses every team but
the one they manage -- as for a role held in a team.

In the user console, open **You → Your teams** and select the team's name.
The Site column says **Tenant-wide** for a team with no site. Check it when a
site has a team of the same name. Reading the list takes
`TeamMembershipService/List`. On a team you manage, **add somebody** lets you
choose a holder (with `HolderService/List`) and add them without a role. To
remove an ordinary member, choose **take out of team** in their row's menu.

- **What they put in or take out is held to what they hold through a
  binding**, as for anybody. A manager adds somebody with no role; naming one
  they hold by no binding is refused. They take out somebody whose place gives
  nothing they do not hold, so not a member carrying such a role, and not
  another manager -- the appointment is what that place gives -- nor
  themselves.
- **Appointing is held to what the appointer holds through a binding**:
  `Promote` asks for the method on the team, and for both `Add` and `Erase`
  held where the team is -- its site, or across the tenant. An appointment does
  not give `Promote`, so a manager does not make another. Standing a manager
  down is held the other way round (below), and so is taking out, or erasing
  the team of, somebody appointed. `change-role` takes away the role alone, and
  the appointment stays.
- **Each is said once.** Promoting a manager answers the place with the moment
  they were appointed and writes nothing; demoting a member writes nothing.
  Neither takes a version: each sets a state, and replaces nothing read.
- **A team erased appoints nobody.** What the appointment gave goes with the
  team, as a role held there does.
- **Somebody made a manager by a role before** -- a role naming the team's
  membership writes, held in the team -- holds that role still, and is not
  appointed: the two are different facts, and nothing turned one into the
  other.

## Group or team?

Both put people together and they answer different questions.

| | group | team |
| --- | --- | --- |
| scope | the whole tenant | one site |
| members | may be in any site | of that site |
| carries a role | no — a **binding** to the group does | a member may hold one, or none |
| used for | *grant these people this* | *these people work together here* |

A group is a handle you point a binding at. A team is the organisation's own
structure, and a member's role in it is optional.

### Membership is not a permission, outside roster either

What somebody may do is the union of their bindings, the bindings of their
groups and the roles they hold in teams -- and roster guards every write to it:
joining a group is refused unless you hold what the group's bindings hand out.
**A membership nothing is bound to is guarded by nothing**, because it hands out
nothing roster knows of.

So an app must not grant on membership. It asks `HolderService/Reaches` and
checks the method it is about to serve ([apps.md](../apps.md#how-a-call-is-decided)); anything finer
than one RPC is a method of a permission service the app declares. A product that
checked *is she on the ops team* would be granting something any holder of
`TeamMembership.Add` could hand out, past the rule above.

A client that can only grant on membership -- an LDAP client reading `memberOf`
([ldap.md](../ldap.md)), a relying party reading a token's `groups`
([login.md](../login.md) § *A relying party that grants on groups*) -- gets its
guard from the group's managers.

**Give the group managers**, and decide who manages it (§ *Its managers*).
Only they, and whoever may change every group's members, put somebody in; a
token carries the group only to a client a `GroupExposure` shows it to. The
membership is then guarded by who may change it, and what it grants is the
relying party's mapping.

A relying party that grants on an account at a provider -- a token's
`identities`, `github:10667035`, against an allow list written by somebody with
no view of roster ([login.md](../login.md) § *A relying party that grants on
an account*) -- gets its guard from whoever may link an account to a person in
the tenant, as one granting on `groups` gets it from whoever may change a
membership. Every linked account is in the claim, one an administrator linked
before anybody signed in with it included. A link is also a way in, so it is
held already to § *And you cannot write a way into an account wider than
yours*: read who holds `IdentityService/Add` and `/Resubject` before adding
such a relying party, as you read who manages a group.

A role naming what the group grants is a second guard only in a group of an
app's. A role of roster's names what roster serves, so `/ext.jenkins.Admin/*` is
refused in one (§ *A role of roster's names what roster serves*); a role of an
app's names what it likes, and is bound to a person or to a group of that app
(§ *A group*), so joining such a group is refused to anybody who does not hold
the role at the app. A team carries no guard at all, so map an external
permission to a group and never to a team.

## You cannot hand out what you do not hold

Every write above is refused if the caller does not already hold what the write
hands over:

```
methods: you do not hold "/roster.HolderService/Erase" here, so you may not grant it
```

Each method must be covered by **one** thing the caller holds, on its own.
Asking whether the union covers it would let somebody holding every service of a
package hand out the package — true today and wrong the moment a service is
added.

What counts is what they hold **wide**, through a binding. A role held inside
one team does not let them write a tenant-wide binding of it, because that would
be widening a scope rather than passing a permission on.

And what they hold **at the app** the role names (`Role.app`; none is roster's
own). A method is a name, and the same name at two apps is two grants: what
somebody holds at roster hands out nothing at Loft, and what they hold at Loft
nothing at roster or at levyan. The refusal names the app:

```
methods: you do not hold "/loft.BookingService/Cancel" at @acme/loft, so you may not grant it
```

A role of an app's is bound to a person or to a group of that app (§ *A group*),
and held in no team: a place on a team carries a role of roster's, and one of
an app's is refused, naming the app --

```
role: a role of @acme/loft's is bound to a person or to a group of @acme/loft's, and a place on a team carries a role of roster's and no other
```

-- so the app's own lists are everybody who holds anything at it. It takes no alias roster
finds a role of its own by -- `self-service`, `group-manager`, `everything`,
`app-administrator`, `login-app`, `account`, `scim` -- and it ends with the app: erasing the holder
the app is answered as erases the roles of it in the same act, and a restore of
the holder does not bring them back.

A key is at an app too (`ApiKey.app`; none is roster's own): its methods are
the methods of the app it is for, so somebody who holds
`/loft.BookingService/Cancel` at Loft mints a key for Loft naming it, and is
refused the same key for levyan or for roster, as above
([ways-in.md](ways-in.md) § *A key for an app*).

And **for what it is held for** (§ *Held for one app*): what somebody holds
across the tenant they hand out across it or for any app, and what they hold
for one app they hand out **for that app** and no wider. So an app's first
administrator makes a second, and makes nobody anything at another app or
across the tenant. Taking away is the mirror.

### A role of roster's names what roster serves

A role with no `app` is read by roster's gate and by nothing else, so one that
names a method no port of this deployment serves would grant nothing anywhere.
It is refused where it is written -- `Role.Add`, `Role.Widen`, at a port and at
the box alike -- and said for what it is:

```
methods: "/loft.*/*" names no method of roster's; an app's methods are written in a role of that app (app)
```

A role of an app's is taken as written: roster does not know an app's methods.

### And the reason the first role can be written at all

The rule is waived where there is **no caller**: `roster init`, a seed, and the
local CLI, which all write through the instance the deployment does its own work
through. That is the only place it is waived, and every later grant descends
from somebody who already held it.

So a command succeeding at a shell says nothing about whether a caller could
make the same write. If you are working out what a role needs, test it as a
caller -- `client.addr` with a key ([cli.md](cli.md)), or the tutorial's last
section.

## Taking away is held the other way round

A narrowing hands nobody anything, and neither does erasing a binding, a role, a
group, a team, or somebody's place in a group or a team -- so none of them is
asked what you could grant of what is left. Each is asked about what it takes,
at the scope it was given at: the binding's role where the binding was made, a
role's methods where it may be bound, a group's bindings each where it was made
(and a manager's role, across the tenant), a team's role at the team's site,
and what a team's manager is appointed to there -- and erasing a team is that
for every role held in it and every manager of it, since a team erased hands
out nothing. Standing a team's manager down (`Demote`) is the appointment's
alone:

```
methods: you do not hold "/roster.HolderService/Erase" here, so you may not take it away
```

Nobody takes away what they could not have given. What somebody holds is also
what keeps others out of their account -- you may write somebody's credential
only if they hold nothing you do not (below) -- so somebody who could strip an
administrator below their own could then reset the administrator's password.
Taking only what you hold leaves everybody holding at least what you do not. A
tenant's administrator holds what the tenant was given, and a group's manager
holds what their group is bound to by being in it, so it asks nothing of either.

What a row gave is read from the row, and not as whoever erases it sees its
role. A role of the whole tenant is in no site, so somebody who holds the erase
in one site does not read it -- and a binding made there of such a role, or a
place on a team or a manager's place in a group that carries one, is still
taken away only by somebody who holds what it names.

And **a row that gives nothing any more is taken away by whoever may erase
where it is**: a binding of a role that was erased, or to a group that was; a
place on a team that was erased, or in a group that was. Nothing is taken from
anybody, so nothing is asked about what you hold. That is how a site is emptied
after a role bound in it was erased.

Suspending somebody is not a taking away: their bindings stay, so everything
above still sees what they hold, and somebody on call has to be able to suspend
a compromised account wider than they are.

And one rule about the tenant rather than the caller: no write leaves it with
nobody administering it. Somebody administers a tenant when they are there and
not suspended, and hold `/roster.*/*` through a binding with no site, to them
or to a group they are in; a write that takes that from the last of them is
refused, since nobody in the tenant could put it back --

```
taking /roster.*/* out of everything leaves nobody administering the tenant -- …
erasing role everything leaves nobody administering the tenant -- …
```

-- whichever way it would: narrowing the role, erasing it, unbinding it,
erasing the group it is bound to or somebody's place in it, or suspending or
erasing the person. Give it to somebody else first. It is about the write and
nothing else: an administrator may give up their own administration while
somebody else keeps theirs, and a tenant nobody administers across the whole of
it is not refused anything for it. Two such writes at once each wait for the
other, so they cannot both take the last. A command at the box is the
deployment's, and is not held to it; nor is a directory suspending somebody it
removed (`HolderService/Deactivate`), whose word about who works there is not
refused. A deployment key **is** held to it, in a customer's tenant and on the
control plane alike: a key is what the deployment handed an app, and not the
deployment.

## And you cannot write a way into an account wider than yours

The second rule, and the one that does not look like permissions. Resetting a
password is a way to become somebody, so every write that adds one is refused
unless that person's permissions are a subset of the caller's:

| | |
| --- | --- |
| `CredentialService/Set`, `/Issue`, `/Unlock` | their secret |
| `CredentialService/Enrol` | their second factor |
| `IdentityService/Add`, `/Attest` | an account at a provider that signs in as them |
| `EmailService/Add` | a mailbox a recovery link is sent to |
| `PhoneService/Add` | a number, which says who they are to whoever reads it, and is where a code is sent the day one is |
| `ApiKeyService/Add`, `/Issue`, `DelegationService/Issue` | a key, or a delegation handed to an app, that **acts as** them |
| `BadgeService/Enrol`, `/Unlock` | a badge, which opens every station that asks as them |
| `NominationService/Add`, `/Patch` | an app's deployment key answered **as** them in this tenant |

The account and the mailbox are worth reading twice before granting. They sound like keeping a
directory tidy, and each is a way to sign in as whoever the row is about: link an
account you control to somebody's `Holder`, or put a mailbox you read on it and
ask for a link.

**What counts as theirs is wider than what they may hand out.** Somebody
provisioned as an administrator through a `TeamMembership`, or through a `Group`,
holds those permissions *for this rule* even though they may not bind them
anywhere. The two readings differ on purpose: missing a path in the first rule
refuses a grant somebody could have made, which is a conversation, and missing one
in the second lets an administrator be reset by anybody.

**And it is compared at roster.** What a role of an app's gives is not counted,
on either side: an account's ways in are roster's, and a person who uses Loft is
no wider for it than a tenant's administrator who holds nothing there. So
whoever may write a way into an account may act as that person at an app. What
is roster's counts wherever it is held: an app's own holder is wider than a
caller who does not hold what its role at roster names. And a verb held for one
app (§ *Held for one app*) is roster's: an app's administrator is wider than a
helpdesk that holds no such verb, and no wider than whoever holds it across the
tenant.

**Three verbs are not held to it, and cannot be. Each is every account of the
tenant.** A front door -- the app a tenant's people sign in at -- holds nothing
of its own, and has to sign anybody in:

| | |
| --- | --- |
| `VouchService/Link` with `/Redeem` | `Link` answers a way into somebody's account **to whoever asked**, since roster sends nothing and the caller is who mails it; `Redeem` spends one. Whoever may call both asks for an administrator's and spends it themselves |
| `VouchService/Accept` | mints a credential for anybody, on the caller's word that a provider signed them in |

So these are granted to a front door and to nothing else: `roster account
provision` writes the role that names all three and `roster login provision`
the one that names `Accept`, and no person's role should. *May send recovery links* reads like a helpdesk's
permission and is the tenant. `roster key add` says so when a key's methods name
one.

**Taking one away is asked the same.** `EmailService/Erase`,
`PhoneService/Erase` and `IdentityService/Erase` are refused unless that
person's permissions are a subset of the caller's, as `ApiKeyService/Erase`, `DelegationService/Erase`
and `BadgeService/Erase` are: an address erased is the mail-borne way back gone, and -- an address being
one person's in a tenant -- free to be written onto another row, which the
caller's own is.

Changing your own is always allowed, and nothing here stops you **suspending** an
administrator -- that is a denial of service rather than an escalation, and it is
deliberately not covered. `server/core/escalate.go` is both rules, with the file
comment that says how they were arrived at.

⚠️ On `admin.addr` these are **waived**, because an operator's standing there comes
from the port rather than from a role: [operating.md](../operating.md) § *`admin.addr` is
root, and a role on it is not a fence* is the whole of it.

## What somebody does to their own account

For [Connected apps](../connected-apps.md), the two holder methods below
let a person review or revoke their own OAuth grants when the deployment
has an issuer integration. Existing tenants keep their current role.

Their address, their numbers, their keys, their password, their profile:
somebody changes their own with **no role bound to them**. Every tenant is made
with a role called `self-service`, and everybody of the tenant holds it -- over
what is their own, and over nobody else's.

```sh
roster --as admin role get @newco/self-service
```

```
…
methods      (28)
  /roster.HolderService/Get
  /roster.HolderService/Update
  /roster.HolderService/Portray
  /roster.HolderService/Portrait
  /roster.HolderService/ChangeBanner
  /roster.HolderService/Banner
  /roster.HolderService/Original
  /roster.EmailService/Get
  /roster.EmailService/List
  /roster.EmailService/Add
  /roster.EmailService/Erase
  /roster.PhoneService/Get
  /roster.PhoneService/List
  /roster.PhoneService/Add
  /roster.PhoneService/Erase
  /roster.IdentityService/Attest
  /roster.IdentityService/Erase
  /roster.CredentialService/Set
  /roster.CredentialService/Enrol
  /roster.CredentialService/Erase
  /roster.ApiKeyService/List
  /roster.ApiKeyService/Issue
  /roster.ApiKeyService/Erase
  /roster.DelegationService/List
  /roster.DelegationService/Erase
  /roster.HolderService/ConnectedApps
  /roster.HolderService/RevokeGrant
  /roster.DelegationService/Issue
…
```

It is the entity's own verb each time, with the person's own reference:
`EmailService/Erase` of their address, and not a second verb beside it. What
makes it theirs alone is where they hold it, which is nowhere: a call is
narrowed to where its caller holds the method ([A site](#a-site)), so one held
in no site and not across the tenant reaches the caller's own rows. Somebody
else's address is `NotFound` to them.

**`HolderService/Update` is the whole profile, and what an organisation says
of somebody is not theirs to change.** It is one verb and it replaces all of
it: a person writes their own name, picture, locale, time zone, accounts
elsewhere and links, and whatever an app keeps in `data` beside them. Three
fields are what their organisation says of them -- `department`, `employee_no`
and `title` -- fixed in roster and no tenant's setting: on their own row, a
profile that differs from what is stored in one of them is refused,
`PermissionDenied`, naming the field (`profile.department: it is what your
organisation says of you, …`), and the row is as it was. One
that carries all three as they are stored is written, so a page that reads the
profile, changes the name and sends the whole of it back is not refused; one
that leaves one out where one is stored would clear it, and is refused.
Whoever holds the verb otherwise than over their own row -- bound a role
naming it, across the tenant, in a site or on a team; a directory's
provisioner -- writes the three for anybody they reach, their own among them,
and so does the box. An app acting for somebody through a delegation is that
person, and the three are kept from it too. What is asked is whether the
caller holds the verb by any binding, place on a team or group at all, not
whether that one reaches their own row: the two differ only for somebody who
administers a site they are not of.

**It is the tenant's to narrow.** Take a method out and nobody of the tenant
does that to their own account any more:

```sh
# nobody mints a key for themselves
roster --as admin role narrow @newco/self-service '{"methods":["/roster.ApiKeyService/Issue"]}'
```

Erase the role and there is none of it. It names only what is on the list
above: a write that would put `HolderService/Erase` there is refused, and one
that got there another way is not held through it.

`EmailService/Claim` is **not** on the list, though an address is confirmed
from somebody's own page. It answers the link that proves an address to
whoever called it, and a link is spent by whoever minted it -- so a person who
may call it is one verb, `EmailService/Confirm`, from proving an address they
do not read. Both are a front door's: the account app mints the link as itself
and mails it.

`IdentityService/Add` is not on it either: it writes an account under any
provider's name and any subject, with no proof. What is on it is
`IdentityService/Attest`, which roster takes about one's own row only through
the delegation a sign-in handed an app that holds it across the tenant: the
account app makes the round trip to the provider and vouches for what it saw.

**So a role that names these verbs is for somebody who manages other people.**
`EmailService/Add` in a role bound across the tenant is *may add an address to
anybody who holds no more than I do* -- which, bound to everybody so that each
could manage their own, was everybody over everybody else. Nobody needs that
binding to manage their own, and it should not be given for it.

`MeService.Get` answers what is theirs to do apart from what they hold: `own`,
beside `methods`. `HolderService/Reaches` does not answer it at all: it is not
something somebody holds over anybody.

## Whose ways in somebody reads

A key's row says what it is called, what it may call and when it was last used
-- never the key -- and a delegation's says where somebody is signed in. Reading
one is not writing one, so nothing is compared. It is read by **whose it is**,
and by whoever holds **`HolderService/SignsIn` across the tenant**.

| holds | reads |
| --- | --- |
| `ApiKeyService/List`, however it reaches them | their own keys; a list that names nobody is their own |
| and `HolderService/SignsIn`, by a binding with no site | everybody's, an administrator's among them |
| `ApiKeyService/List` or `/Get` **for an app** (§ *Held for one app*) | and the keys that are for that app, of anybody: a list that names nobody is their own and those |

`SignsIn` answers **all** of somebody's accounts, credentials and keys, and not
a page of them: it has no cursor, and it is what is read to end the keys of an
account.

So a role that lets people mint and end their own keys can be bound to everybody
without showing anybody anybody else's, and an auditor is the reads and
`SignsIn` and nothing that writes. `DelegationService`'s reads and
`HolderService/SignsIn` itself go by the same rule. Ending somebody else's key is
a write, and is held to the rule above -- but for a key for an app, ended by
whoever holds `ApiKeyService/Erase` for that app, whoever's key it is: what it
takes away is a way in at that app and nowhere else. Held for an app alone,
`Erase` ends nobody's key of roster's or of another app's, refused naming the
app.

## Seeing what somebody holds

```sh
roster --as admin binding list -o wide
roster --as admin role get @newco/support
roster --as admin role list -o wide
```

Each `list` is a page of twenty, and `-o wide` does not say when there are
more: `-n` and `--next` ask for the rest ([cli.md](cli.md#how-anything-is-named)).

`role list`, `group list`, `binding list` and `api-key list` take an app, as
they take a tenant or a holder: the rows whose `app` is that holder, of what
the caller may see. With none they answer every row the caller may see, as
before, and an app's administrator is answered that app's rows either way and
nothing for another app's. There is no filter for roster's own: a reference
that names nothing is refused, `InvalidArgument`, as it is for every edge a
list takes.

```sh
roster --as admin role list '{"filters":[{"app":{"slug":{"alias":"loft","tenant":{"alias":"newco"}}}}]}'
```

and, as the person themselves, over the wire:

```
MeService.Get → { alias, tenant, methods: ["/roster.*/*"], own: [...], sites, every_site, teams }
```

`methods` is what they hold **at roster**, of roster's roles: a role of an
app's gives nothing here, and is what that app is answered with
(`HolderService/Reaches`, [../apps.md](../apps.md)). It comes back as the
**pattern**, not what it expands to. A page that
expanded it would show what exists in one binary.

Each list in that answer is in an order a page can rely on. `sites` says each
site once, in the order of their identifiers, which is the order the sites were
made in, and `HolderService/Reaches` with `roster` says the same of somebody
else, to whoever holds `/roster.BindingService/List` across the tenant:
`roster holder reaches @newco/kim '{"roster": true}'`. Teams are
in the order of their sites' aliases and then their own, groups of their
aliases; addresses are the proved ones in the order they were proved and then
the rest; and how somebody signs in -- accounts, credentials, keys -- is in the
order each was made, which is the order `HolderService/SignsIn` answers an
administrator in.

## Next

[permissions-by-example.md](permissions-by-example.md) — the same rows on one
company, every case run, and a table of *I want … → write …*.

[rules.md](rules.md) — every rule on this page and the rest, one line each,
beside the test that holds it.

[wide-grants.md](wide-grants.md) — the grants that hand over more than they
read as, each with an example. Read it before binding a role to somebody.

[tutorial.md](tutorial.md) — all of it once, on a deployment that answers.
