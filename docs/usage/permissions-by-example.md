# Permissions, by example

One company, and every way a grant is scoped to a site or to an app, each
run. [permissions.md](permissions.md) says what each row does, rule by rule;
this page takes one tenant and walks the cases in the order a company meets
them. Every command below was run, in this order, against one deployment
made from nothing, and every answer is what it printed. Identifiers and
secrets are shortened (`01a230d6-1949-…`), and both differ on every run.

## What `site` and `app` mean on each row

The same two words are on several rows, and they mean a different thing on
each. Read this table first; each line points at the case below that shows it.

| the field | what writing it means | what leaving it out means | cannot be |
| --- | --- | --- | --- |
| `Role.site` | the role is that site's: it may be **bound** only in that site | a role of the whole tenant, bound anywhere | bound in another site, or across the tenant (case 12) |
| `Role.app` | **whose methods** it names: read by that app alone, and nothing at roster (case 8) | a role of roster's, read by roster alone | a role of roster's naming a method roster does not serve (case 12) |
| `Binding.site` | **where the grant applies**: the people of that site, and what is the site's. This is the scope (case 3) | the whole tenant (case 1) | said with `app` (case 12) |
| `Binding.app` | a role of roster's held **for one app's rows**: that app's roles, groups, their bindings and members, and its keys. An app's administrator (case 10) | the role reaches where `site` says | said with `site`; said of a role of an app's, which says whose it is; said of a role naming more than an app's rows need (case 12) |
| `Group.site` | **whose group it is**: who sees it and lists it (case 5), and where its managers reach (case 7) | the tenant's group, seen by whoever reads groups across the tenant | where its members work, or the scope of a binding to it: it is neither (case 5) |
| `Group.app` | the app's group: it takes that app's roles and no other (case 8) | the tenant's group: it takes roster's roles and no other | bound a role of roster's (case 12) |
| `Team.site` | the team's site: a role held in the team reaches that site; and the team is **named within it** (case 6) | the tenant's team | -- |
| a team's `app` | -- | -- | there is no such field: a team is never an app's (case 12) |
| `TeamMembership.role` | what the person may do, at the team's site (case 6) | a plain member: they see the team's site and hold nothing there | a role of an app's (case 12) |
| `TeamMembership.date_appointed` | the person **manages** that team: they add its members and take them out, and nothing else (case 6) | a plain member | said by `Add`: only `team-membership promote` writes it (case 6) |
| `GroupMembership.role` | the person **manages** that group (case 7) | a plain member: they hold whatever is bound to the group | a role naming more than managing a group (case 12) |
| `SiteMembership` | the person **is of** the site: a grant made there reaches them. It gives them nothing (setup) | the person is of no site: only a grant across the tenant reaches them (case 3) | -- |
| `ApiKey.app` | a key spent at that app, and no credential at roster (case 11) | a key of roster's | naming a method its minter does not hold at the app (case 11) |

Three lines end most of the confusion:

1. **The scope of a grant is the binding's site, or the team's.** Never the
   group's site, and never where a member works (case 5).
2. **`app` on a role says who reads it; `app` on a binding says whose rows
   roster's own verbs reach.** The first is a role of the app's (case 8); the
   second is an app's administrator (case 10).
3. **A membership grants nothing by itself.** Being in a group nothing is bound
   to, on a team with no role, or of a site, opens nothing (cases 2, 3, 6).

### How a row is named on this page

Every reference below is written the short way, as a string. The command line
expands it before anything is sent ([cli.md](cli.md) § *A reference written as
a string*), so these two say the same:

```json
{"site": "@newco/seoul"}
{"site": {"slug": {"alias": "seoul", "tenant": {"alias": "newco"}}}}
```

A team is the exception, since it is named within its site and not its
tenant: it is written `{"slug":{"alias":"ops","site":"@newco/seoul"}}`, the
site inside it short. [§ Acting as one of them](#acting-as-one-of-them) runs
both forms side by side.

## The company

Tenant `newco`, two sites, four people. `alice` and `bob` work in Seoul, `kim`
in Busan, and `park` is of no site. `init` says what it made on standard error,
as in [tutorial.md](tutorial.md) § 1; each `add` below prints the new row's
identifier, annotated here with what it is.

```sh
cd $(mktemp -d)
cp /path/to/roster.yaml .
roster init > operator.password
roster serve > serve.log 2>&1 &

roster --as admin tenant add -o name @newco '{"name":"Newco Ltd"}'
roster --as admin site add -o name @newco/seoul
roster --as admin site add -o name @newco/busan
for who in alice bob kim park; do roster --as admin holder add -o name @newco/$who; done
```
```
01a230d6-1920-…
01a230d6-1949-…      # seoul
01a230d6-196e-…      # busan
01a230d6-1992-…      # alice
01a230d6-19b9-…      # bob
01a230d6-19e2-…      # kim
01a230d6-1a10-…      # park
```

Who is of which site is a `SiteMembership`:

```sh
roster --as admin site-membership add -o name '{"holder":"@newco/alice","site":"@newco/seoul"}'
roster --as admin site-membership add -o name '{"holder":"@newco/bob",  "site":"@newco/seoul"}'
roster --as admin site-membership add -o name '{"holder":"@newco/kim",  "site":"@newco/busan"}'
roster --as admin holder reaches @newco/alice
```
```
01a230d6-1a3a-…
01a230d6-1a61-…
01a230d6-1a83-…
```

`holder reaches` printed nothing: alice is of Seoul and may do nothing there.
Asked at the box with nothing more, `reaches` answers what somebody holds
**at roster**; `'{"app":"@newco/loft"}'` asks it at an app (case 8).

Three roles of roster's:

```sh
roster --as admin role add -o name @newco/directory '{"methods":["/roster.HolderService/Get","/roster.HolderService/List"]}'
roster --as admin role add -o name @newco/helpdesk  '{"methods":["/roster.CredentialService/Issue","/roster.HolderService/Update"]}'
roster --as admin role add -o name @newco/lead      '{"methods":["/roster.TeamMembershipService/Add","/roster.TeamMembershipService/Erase","/roster.TeamMembershipService/List"]}'
roster --as admin role list -o table
```
```
01a230d6-1ac2-…
01a230d6-1ae0-…

NOTE: `/roster.CredentialService/Issue` reads as "may manage somebody's keys, password or addresses", and is a way into the account of anybody of the tenant who holds no more than whoever is given it -- which, given to two people, is each other.
  docs/usage/wide-grants.md#a-persons-verb-across-the-tenant
01a230d6-1b00-…
ALIAS          NAME   AGE
everything     -      0s
self-service   -      0s
directory      -      0s
helpdesk       -      0s
lead           -      0s
```

### Acting as one of them

`--as` names who is at the shell, an operator of the deployment, and a
command at the box is outside every rule. To see what a person may do, call
**as them, over the wire**, with a key of theirs. Each gets one that may call
whatever they hold:

```sh
for who in alice bob kim park; do roster --as admin key add --tenant newco --holder $who --name cli --allow '/roster.*/*' > $who.key; done
```
```
key 01a230d6-1b39-… for @newco/alice, allowing 1 method(s). This is the only time it is shown.

NOTE: `/roster.*/*` is every method roster serves, and every one a later release adds, the day it is
added: whatever whoever it is for holds, and with it the 19 grants
docs/usage/wide-grants.md lists. Grant it only to something that is to act as them
in everything.
…
```

Two shell functions do the rest. `as WHO …` is the command line with WHO's
key; `reset WHO WHOM` is WHO resetting WHOM's password, which has no command
over the wire and is `CredentialService/Issue` over HTTP -- and HTTP takes
protojson, so its reference is the long form:

```sh
as() {
	local who=$1; shift
	ROSTER_CLIENT_ADDR=127.0.0.1:50051 ROSTER_CLIENT_INSECURE=true \
	ROSTER_CLIENT_AUTH_SCHEME=bearer ROSTER_CLIENT_AUTH_CREDENTIAL="$(cat "$who.key")" \
		roster "$@"
}
reset() {
	curl -sS http://127.0.0.1:8080/roster.CredentialService/Issue \
		-H 'content-type: application/json' -H 'connect-protocol-version: 1' \
		-H "authorization: Bearer $(cat "$1.key")" \
		-d "{\"holder\":{\"slug\":{\"alias\":\"$2\",\"tenant\":{\"alias\":\"newco\"}}},\"kind\":\"password\"}"
	echo
}

as park me get
```
```
alias	park
id	01a230d6-1a10-…
tenant	01a230d6-1920-…
may call	
key	cli	01a230d6-1bb1-…	/roster.*/*
```

park may call nothing yet. The short form and the long one ask the same:

```sh
roster --as admin site-membership list -o name '{"filters":[{"site":"@newco/seoul"}]}'
roster --as admin site-membership list -o name '{"filters":[{"site":{"slug":{"alias":"seoul","tenant":{"alias":"newco"}}}}]}'
```
```
01a230d6-1a3a-…
01a230d6-1a61-…
01a230d6-1a3a-…
01a230d6-1a61-…
```

One thing to know before reading the refusals:
everybody holds `HolderService/Get` over their **own** row (the tenant's
`self-service` role, [permissions.md](permissions.md) § *What somebody does to
their own account*). So reading somebody else is refused `NotFound`, not
`PermissionDenied`: the call is let through, and the row is out of reach.

Each case below takes back what it gave at its end, unless the next one uses
it.

## 1. One person, the whole tenant

*park may read everybody.* A binding to park, with no site:

```sh
B=$(roster --as admin binding add -o name '{"role":"@newco/directory","holder":"@newco/park"}'); echo $B
roster --as admin holder reaches @newco/park
```
```
01a230d6-1c51-…
methods    (2)
  /roster.HolderService/Get
  /roster.HolderService/List
every_site true
everywhere (2)
  /roster.HolderService/Get
  /roster.HolderService/List
```

`every_site` and `everywhere`: held across the tenant. park lists everybody,
admin and the people of both sites alike, and may do nothing else:

```sh
as park holder list -o name
reset park kim
```
```
01a230d6-1921-…
01a230d6-1992-…
01a230d6-19b9-…
01a230d6-19e2-…
01a230d6-1a10-…
{"code":"permission_denied","message":"/roster.CredentialService/Issue: no role of yours allows that"}
```

Erasing the binding ends it:

```sh
roster --as admin binding erase $B
as park holder list -o name
```
```
erased true
roster: rpc error: code = PermissionDenied desc = /roster.HolderService/List: no role of yours allows that
```

## 2. A group, the whole tenant

*Whoever is on call may read everybody.* The role is bound to a group, and the
group's members hold it, wherever they work:

```sh
roster --as admin group add -o name @newco/oncall
B=$(roster --as admin binding add -o name '{"role":"@newco/directory","group":"@newco/oncall"}'); echo $B
roster --as admin group-membership add -o name '{"group":"@newco/oncall","holder":"@newco/alice"}'
KIM=$(roster --as admin group-membership add -o name '{"group":"@newco/oncall","holder":"@newco/kim"}'); echo $KIM
roster --as admin holder reaches @newco/kim
as kim holder get -o name @newco/alice
```
```
01a230d6-1cf7-…
01a230d6-1d19-…
01a230d6-1d39-…
01a230d6-1d5d-…
methods    (2)
  /roster.HolderService/Get
  /roster.HolderService/List
every_site true
everywhere (2)
  /roster.HolderService/Get
  /roster.HolderService/List
01a230d6-1992-…
```

kim, of Busan, reads alice, of Seoul. Taking kim out of the group ends it for
kim, and for nobody else:

```sh
roster --as admin group-membership erase $KIM
roster --as admin holder reaches @newco/kim
as kim holder get -o name @newco/alice
```
```
erased true
roster: rpc error: code = NotFound desc = Holder not found
```

`holder reaches` printed nothing for kim. And a group nothing is bound to
holds nothing. With the binding gone, alice
is still in `oncall`, holds nothing, and may read nobody:

```sh
roster --as admin binding erase $B
roster --as admin holder reaches @newco/alice
as alice holder get -o name @newco/bob
```
```
erased true
roster: rpc error: code = NotFound desc = Holder not found
```

## 3. A site's helpdesk

*bob resets the passwords of the people of Seoul, and nobody else's.* The
binding says the site:

```sh
B=$(roster --as admin binding add -o name '{"role":"@newco/helpdesk","holder":"@newco/bob","site":"@newco/seoul"}'); echo $B
roster --as admin holder reaches @newco/bob
```
```

NOTE: `/roster.CredentialService/Issue` reads as "may manage somebody's keys, password or addresses", and is a way into the account of anybody of that site who holds no more than whoever is given it -- which, given to two people of it, is each other.
  docs/usage/wide-grants.md#a-persons-verb-across-the-tenant
01a230d6-1eb1-…
methods (2)
  /roster.CredentialService/Issue
  /roster.HolderService/Update
sites   (1)
  01a230d6-1949-…
```

`sites` and no `every_site`: held in Seoul alone. alice is of Seoul, kim of
Busan, and park of no site:

```sh
reset bob alice
reset bob kim
reset bob park
```
```
{"secret":"Rlh6whv_…"}
{"code":"not_found","message":"Holder not found"}
{"code":"not_found","message":"Holder not found"}
```

What put alice within bob's reach is her `SiteMembership`, written at the
start. It gave her nothing; it made her somebody a grant made in Seoul
reaches. park, of no site, is reached only by a grant across the tenant.

## 4. Read everywhere, write in one site

*bob reads everybody, and resets Seoul's passwords alone.* Two bindings, one
across the tenant and one in the site, each narrowed by itself:

```sh
D=$(roster --as admin binding add -o name '{"role":"@newco/directory","holder":"@newco/bob"}'); echo $D
roster --as admin holder reaches @newco/bob
```
```
01a230d6-1f61-…
methods    (4)
  /roster.CredentialService/Issue
  /roster.HolderService/Get
  /roster.HolderService/List
  /roster.HolderService/Update
sites      (1)
  01a230d6-1949-…
every_site true
everywhere (2)
  /roster.HolderService/Get
  /roster.HolderService/List
```

`methods` is everything he holds anywhere; `everywhere` is the part he holds
across the tenant; `sites` is where the rest reaches. He reads kim, and still
does not reset kim's password:

```sh
as bob holder get -o name @newco/kim
reset bob kim
```
```
01a230d6-19e2-…
{"code":"not_found","message":"Holder not found"}
```

```sh
roster --as admin binding erase $B
roster --as admin binding erase $D
```
```
erased true
erased true
```

## 5. A group bound within a site

*Whoever is on call is Seoul's helpdesk.* The binding to the group says the
site:

```sh
B=$(roster --as admin binding add -o name '{"role":"@newco/helpdesk","group":"@newco/oncall","site":"@newco/seoul"}'); echo $B
KIM=$(roster --as admin group-membership add -o name '{"group":"@newco/oncall","holder":"@newco/kim"}'); echo $KIM
roster --as admin holder reaches @newco/kim
reset kim bob
reset kim park
```
```

NOTE: `/roster.CredentialService/Issue` reads as "may manage somebody's keys, password or addresses", and is a way into the account of anybody of that site who holds no more than whoever is given it -- which, given to two people of it, is each other.
  docs/usage/wide-grants.md#a-persons-verb-across-the-tenant
01a230d6-2020-…
01a230d6-2049-…
methods (2)
  /roster.CredentialService/Issue
  /roster.HolderService/Update
sites   (1)
  01a230d6-1949-…
{"secret":"3vFx0pMx…"}
{"code":"not_found","message":"Holder not found"}
```

kim, who works in Busan, holds it **in Seoul**: she resets bob's password, and
park is out of her reach as he was out of bob's. What she is of decided
nothing; where the binding was made decided everything.

### A group of a site

A group may say a site too, and that is **whose group it is**: who sees it.
Two people may read groups, bob in Seoul and kim in Busan, and kim is in a
group of Seoul's:

```sh
roster --as admin role add -o name @newco/groups '{"methods":["/roster.GroupService/Add","/roster.GroupService/Get","/roster.GroupService/List"]}'
roster --as admin group add -o name @newco/seoul-desk '{"site":"@newco/seoul"}'
roster --as admin group-membership add -o name '{"group":"@newco/seoul-desk","holder":"@newco/kim"}'
G1=$(roster --as admin binding add -o name '{"role":"@newco/groups","holder":"@newco/bob","site":"@newco/seoul"}'); echo $G1
G2=$(roster --as admin binding add -o name '{"role":"@newco/groups","holder":"@newco/kim","site":"@newco/busan"}'); echo $G2
as bob group list -o table
as kim group list -o table
```
```
01a230d6-2154-…
01a230d6-217f-…
01a230d6-21b3-…
01a230d6-21d8-…
01a230d6-21fd-…
ALIAS        NAME   AGE
seoul-desk   -      0s
(none)
```

bob lists `seoul-desk` and not `oncall`, which is the tenant's and seen only
from across it. kim is **in** `seoul-desk` and does not list it. Bind the
helpdesk to this group in Seoul, and kim holds exactly what she held through
`oncall`:

```sh
roster --as admin binding erase $G1
roster --as admin binding erase $G2
roster --as admin binding erase $B
B=$(roster --as admin binding add -o name '{"role":"@newco/helpdesk","group":"@newco/seoul-desk","site":"@newco/seoul"}'); echo $B
roster --as admin holder reaches @newco/kim
reset kim bob
```
```
erased true
erased true
erased true

NOTE: `/roster.CredentialService/Issue` reads as "may manage somebody's keys, password or addresses", and is a way into the account of anybody of that site who holds no more than whoever is given it -- which, given to two people of it, is each other.
  docs/usage/wide-grants.md#a-persons-verb-across-the-tenant
01a230d6-22bd-…
methods (2)
  /roster.CredentialService/Issue
  /roster.HolderService/Update
sites   (1)
  01a230d6-1949-…
{"secret":"Mp6uONkw…"}
```

```sh
roster --as admin binding erase $B
roster --as admin group-membership erase $KIM
```
```
erased true
erased true
```

## 6. A team and its lead

*bob decides who is on the ops team in Seoul.* A team is made in a site and
named within it:

```sh
roster --as admin team add -o name @newco/ops   '{"site":"@newco/seoul"}'
roster --as admin team add -o name @newco/night '{"site":"@newco/seoul"}'
A=$(roster --as admin team-membership add -o name '{"team":{"slug":{"alias":"ops","site":"@newco/seoul"}},"holder":"@newco/alice"}'); echo $A
roster --as admin holder reaches @newco/alice
as alice holder get -o name @newco/bob
```
```
01a230d6-239d-…
01a230d6-23ca-…
01a230d6-23ee-…
sites (1)
  01a230d6-1949-…
roster: rpc error: code = NotFound desc = Holder not found
```

alice is on the team with no role. She is given the sight of the team's site,
so that she can see her own team, and **no method**: she reads nobody. bob's
place carries `lead`:

```sh
L=$(roster --as admin team-membership add -o name '{"team":{"slug":{"alias":"ops","site":"@newco/seoul"}},"holder":"@newco/bob","role":"@newco/lead"}'); echo $L
roster --as admin holder reaches @newco/bob
```
```
01a230d6-2447-…
methods (3)
  /roster.TeamMembershipService/Add
  /roster.TeamMembershipService/Erase
  /roster.TeamMembershipService/List
sites   (1)
  01a230d6-1949-…
```

He takes alice off `ops` and puts her back. Another team of the same site is
not his, and park, of no site, is out of his reach:

```sh
as bob team-membership erase $A
A=$(as bob team-membership add -o name '{"team":{"slug":{"alias":"ops","site":"@newco/seoul"}},"holder":"@newco/alice"}'); echo $A
as bob team-membership add -o name '{"team":{"slug":{"alias":"night","site":"@newco/seoul"}},"holder":"@newco/alice"}'
as bob team-membership add -o name '{"team":{"slug":{"alias":"ops","site":"@newco/seoul"}},"holder":"@newco/park"}'
```
```
erased true
01a230d6-24c5-…
roster: rpc error: code = PermissionDenied desc = /roster.TeamMembershipService/Add: you hold nothing for that team
roster: rpc error: code = NotFound desc = Holder not found
```

`lead` is a role, and a role is what bob may do; deciding who is on one team
needs none. **Appointed** -- `roster --as admin team-membership promote $L` --
bob manages `ops` whatever role his place carries, or none: he adds its members
and takes them out, on `ops` alone, and the appointment gives him nothing
else. Standing him down is `team-membership demote $L`, and his role stays
where it was. An appointment is a grant of the two writes and is made by
somebody who holds both where the team is; a manager does not make another
([permissions.md](permissions.md) § *Its managers*).

**The role on a place is replaced with `team-membership change-role`, or the
place is erased and added again.**
A role on a place is granted at the team's site, so `directory` on alice's
place reads the people of Seoul and nobody else:

```sh
roster --as admin team-membership erase $A
A=$(roster --as admin team-membership add -o name '{"team":{"slug":{"alias":"ops","site":"@newco/seoul"}},"holder":"@newco/alice","role":"@newco/directory"}'); echo $A
roster --as admin holder reaches @newco/alice
as alice holder get -o name @newco/bob
as alice holder get -o name @newco/kim
```
```
erased true
01a230d6-253a-…
methods (2)
  /roster.HolderService/Get
  /roster.HolderService/List
sites   (1)
  01a230d6-1949-…
01a230d6-19b9-…
roster: rpc error: code = NotFound desc = Holder not found
```

## 7. A group's manager

*alice runs a lunch group.* Whoever makes a group manages it. alice is let
make groups across the tenant (the `groups` role of case 5), and makes one:

```sh
roster --as admin team-membership erase $A
G=$(roster --as admin binding add -o name '{"role":"@newco/groups","holder":"@newco/alice"}'); echo $G
as alice group add -o name @newco/lunch
roster --as admin group-membership list -o json '{"filters":[{"group":"@newco/lunch"}],"select":{"holder":{"alias":true},"role":{"alias":true}}}'
roster --as admin role get @newco/group-manager
```
```
erased true
01a230d6-25c3-…
01a230d6-25de-…
{
  "items": [
    {
      "id": "01a230d6-25df-…",
      "holder": {
        "id": "01a230d6-1992-…",
        "alias": "alice"
      },
      "role": {
        "id": "01a230d6-25df-…",
        "alias": "group-manager"
      }
    }
  ]
}
id           01a230d6-25df-…
tenant       01a230d6-1920-…
alias        group-manager
desc         What a group's manager may do to their own group: put people in, take them out, say what it is called, and erase it.
methods      (4)
  /roster.GroupMembershipService/Add
  /roster.GroupMembershipService/Erase
  /roster.GroupService/Update
  /roster.GroupService/Erase
date_updated 2026-12-01T09:01:10Z
date_created 2026-12-01T09:01:10Z
```

She is in it, carrying `group-manager`, which roster made the first time a
group needed it. She puts kim in, and may not make bob a manager: appointing
one is held to what the appointer holds **through a binding**, and hers is a
place in the group.

```sh
as alice group-membership add -o name '{"group":"@newco/lunch","holder":"@newco/kim"}'
as alice group-membership add -o name '{"group":"@newco/lunch","holder":"@newco/bob","role":"@newco/group-manager"}'
```
```
01a230d6-263c-…
roster: rpc error: code = PermissionDenied desc = role: you do not hold "/roster.GroupMembershipService/Add" here, so you may not grant it
```

The tenant's administrator appoints. Here bob is made manager of
`seoul-desk`, the group of Seoul's from case 5, and **the group's site is where
his managing reaches**: he puts alice, of Seoul, in; park, of no site, is out of
his reach, and so is `oncall`, a group of the tenant's:

```sh
roster --as admin group-membership add -o name '{"group":"@newco/seoul-desk","holder":"@newco/bob","role":"@newco/group-manager"}'
as bob group-membership add -o name '{"group":"@newco/seoul-desk","holder":"@newco/alice"}'
as bob group-membership add -o name '{"group":"@newco/seoul-desk","holder":"@newco/park"}'
as bob group-membership add -o name '{"group":"@newco/oncall","holder":"@newco/bob"}'
```
```
01a230d6-2685-…
01a230d6-26ab-…
roster: rpc error: code = NotFound desc = Holder not found
roster: rpc error: code = NotFound desc = Group not found
```

A manager decides who is in the group, and not what it is given. alice may not
bind a role to her own group:

```sh
as alice binding add '{"role":"@newco/directory","group":"@newco/lunch"}'
roster --as admin binding erase $G
```
```
roster: rpc error: code = PermissionDenied desc = /roster.BindingService/Add: no role of yours allows that
erased true
```

## 8. An app's permissions

*People use Loft: park may read documents, and the Loft users' group may edit
them.* An app is installed by the operator, at the box. `--serves` is the
app's methods, `--allow` what it may call at roster:

```sh
roster --as admin app install --tenant newco --allow /roster.HolderService/Reaches --serves '/loft.*/*' --administer admin loft
```
```
roster: @newco/loft may call 1 method(s) in newco through role loft-app.
roster: @newco/loft holds 1 method(s) of its own at itself through role loft-everything.
roster: @newco/admin may hand on loft's methods at @newco/loft through role loft-everything.
roster: newco has role app-administrator, naming the 23 method(s) of roster's that reach an app's rows.
roster: @newco/loft reads and writes what is its own at roster through role app-administrator, for itself.
roster: @newco/admin administers @newco/loft at roster through role app-administrator, for @newco/loft.
roster: loft's key is answered as @newco/loft in newco.
roster: loft has no key yet: roster control key add --narrowed loft.
```

The app's roles say `"app"`. Its group says it too, and takes the app's roles:

```sh
roster --as admin role add -o name @newco/loft-viewer '{"app":"@newco/loft","methods":["/loft.DocService/Get","/loft.DocService/List"]}'
roster --as admin role add -o name @newco/loft-editor '{"app":"@newco/loft","methods":["/loft.DocService/Get","/loft.DocService/List","/loft.DocService/Update"]}'
roster --as admin binding add -o name '{"role":"@newco/loft-viewer","holder":"@newco/park"}'
roster --as admin group add -o name @newco/loft-users '{"app":"@newco/loft"}'
roster --as admin binding add -o name '{"role":"@newco/loft-editor","group":"@newco/loft-users"}'
roster --as admin group-membership add -o name '{"group":"@newco/loft-users","holder":"@newco/kim"}'
```
```
01a230d6-2763-…
01a230d6-2780-…
01a230d6-279e-…
01a230d6-27bc-…
01a230d6-27de-…
01a230d6-27ff-…
```

What each holds is asked **at the app**. Asked at roster, park holds nothing:

```sh
roster --as admin holder reaches @newco/park '{"app":"@newco/loft"}'
roster --as admin holder reaches @newco/kim '{"app":"@newco/loft"}'
roster --as admin holder reaches @newco/park
```
```
methods    (2)
  /loft.DocService/Get
  /loft.DocService/List
every_site true
everywhere (2)
  /loft.DocService/Get
  /loft.DocService/List
methods    (3)
  /loft.DocService/Get
  /loft.DocService/List
  /loft.DocService/Update
every_site true
everywhere (3)
  /loft.DocService/Get
  /loft.DocService/List
  /loft.DocService/Update
```

Loft asks it itself, with a key on its holder: `reaches` with no app named is
asked at the caller, which is Loft. alice holds nothing there:

```sh
roster --as admin key add --tenant newco --holder loft --name loft --allow /roster.HolderService/Reaches > loft.key
as loft holder reaches @newco/park
as loft holder reaches @newco/kim
as loft holder reaches @newco/alice
```
```
key 01a230d6-2873-… for @newco/loft, allowing 1 method(s). This is the only time it is shown.
methods    (2)
  /loft.DocService/Get
  /loft.DocService/List
every_site true
everywhere (2)
  /loft.DocService/Get
  /loft.DocService/List
methods    (3)
  /loft.DocService/Get
  /loft.DocService/List
  /loft.DocService/Update
every_site true
everywhere (3)
  /loft.DocService/Get
  /loft.DocService/List
  /loft.DocService/Update
```

**Loft decides on the answer; roster does not.** When park calls
`/loft.DocService/Get`, Loft asks this and lets him through or not
([../apps.md](../apps.md) § *A person calling the app*). At roster's gate, the
app's methods are nothing:

```sh
as park me get
```
```
alias	park
id	01a230d6-1a10-…
tenant	01a230d6-1920-…
may call	
key	cli	01a230d6-1bb1-…	/roster.*/*
```

## 9. An app's role within a site

*bob edits Loft's documents of Seoul.* A role of an app's is bound in a site
like any other:

```sh
roster --as admin binding add -o name '{"role":"@newco/loft-editor","holder":"@newco/bob","site":"@newco/seoul"}'
as loft holder reaches @newco/bob
```
```
01a230d6-28ff-…
methods (3)
  /loft.DocService/Get
  /loft.DocService/List
  /loft.DocService/Update
sites   (1)
  01a230d6-1949-…
```

Loft is answered `sites` and no `every_site`. What is Seoul's among Loft's
documents is Loft's to know: it keeps bob to the rows it holds of Seoul.
An app that keeps no sites reads `everywhere`, which is empty for bob, and
gives him nothing.

## 10. An app's administrator

*alice decides who uses Loft, and nothing else.* `app-administrator` is a role
of roster's, bound **for the app** (`"app"` on the binding). With it she makes
and binds Loft's roles and groups; with `loft-everything`, Loft's methods at
Loft, she may hand those methods on. A second app, levyan, is installed so
that there is another app's to be refused:

```sh
roster --as admin app install --tenant newco --allow /roster.HolderService/Reaches --serves '/levyan.*/*' --administer admin levyan
roster --as admin binding add -o name '{"role":"@newco/app-administrator","holder":"@newco/alice","app":"@newco/loft"}'
roster --as admin binding add -o name '{"role":"@newco/loft-everything","holder":"@newco/alice"}'
roster --as admin holder reaches @newco/alice
```
```
roster: @newco/levyan may call 1 method(s) in newco through role levyan-app.
roster: @newco/levyan holds 1 method(s) of its own at itself through role levyan-everything.
roster: @newco/admin may hand on levyan's methods at @newco/levyan through role levyan-everything.
roster: newco already has role app-administrator; left as the tenant has it.
roster: @newco/levyan reads and writes what is its own at roster through role app-administrator, for itself.
roster: @newco/admin administers @newco/levyan at roster through role app-administrator, for @newco/levyan.
roster: levyan's key is answered as @newco/levyan in newco.
roster: levyan has no key yet: roster control key add --narrowed levyan.
01a230d6-296e-…

NOTE: `/roster.BindingService/Add`, `/roster.RoleService/Add`, `/roster.RoleService/Widen` reads as "may assign roles", and is everything whoever is given it holds, handed to anybody -- no more than that, and all of it.
  docs/usage/wide-grants.md#bindingserviceadd

NOTE: `/roster.GroupMembershipService/Add` reads as "may put people in groups", and is the role bound to a group of the tenant, handed to whoever it puts in the group, by whoever holds that role -- which a group's manager does, being in it.
  docs/usage/wide-grants.md#a-role-bound-to-a-group
01a230d6-2995-…
methods (23)
  /roster.ApiKeyService/Erase
  /roster.ApiKeyService/Get
  /roster.ApiKeyService/List
  /roster.BindingService/Add
  …
  /roster.RoleService/Widen
apps    (1)
  01a230d6-2736-…
```

`apps` names Loft's holder, and there is no `every_site` and no `everywhere`:
the 23 verbs reach Loft's rows and nothing else. As alice:

```sh
as alice role add -o name @newco/loft-auditor '{"app":"@newco/loft","methods":["/loft.DocService/List"]}'
as alice binding add -o name '{"role":"@newco/loft-auditor","holder":"@newco/kim"}'
as alice group add -o name @newco/loft-reviewers '{"app":"@newco/loft"}'
as alice binding add -o name '{"role":"@newco/loft-viewer","group":"@newco/loft-reviewers"}'
as alice group-membership add -o name '{"group":"@newco/loft-reviewers","holder":"@newco/bob"}'
as alice role list -o table
```
```
01a230d6-29dd-…
01a230d6-2a0a-…
01a230d6-2a36-…
01a230d6-2a67-…
01a230d6-2a98-…
ALIAS             NAME   AGE
loft-everything   -      0s
loft-viewer       -      0s
loft-editor       -      0s
loft-auditor      -      0s
```

Her list of roles is Loft's alone: `role list` answers an app's administrator
that app's rows.

And she is refused the tenant's own rows, and levyan's, each in the words
that say why:

```sh
as alice role add -o name @newco/auditor '{"methods":["/roster.HolderService/List"]}'
as alice binding add -o name '{"role":"@newco/directory","holder":"@newco/kim"}'
as alice role add -o name @newco/levyan-viewer '{"app":"@newco/levyan","methods":["/levyan.ShiftService/List"]}'
as alice group-membership add -o name '{"group":"@newco/oncall","holder":"@newco/bob"}'
```
```
roster: rpc error: code = PermissionDenied desc = app: you hold /roster.RoleService/Add for @newco/loft, and this role is not @newco/loft's
roster: rpc error: code = PermissionDenied desc = role: you hold /roster.BindingService/Add for @newco/loft, and this binding is not @newco/loft's
roster: rpc error: code = PermissionDenied desc = app: you hold /roster.RoleService/Add for @newco/loft, and this role is not @newco/loft's
roster: rpc error: code = PermissionDenied desc = /roster.GroupMembershipService/Add: you hold it for @newco/loft, and @newco/oncall is not @newco/loft's
```

## 11. A key for an app

*park reads Loft's documents from a script.* He mints a key for Loft
himself, naming a method he holds there; one naming a method he does not hold
there is refused:

```sh
as park me issue-key --app loft --name reader --allow /loft.DocService/Get > park-loft.key; head -c 3 park-loft.key; echo
as park me issue-key --app loft --name writer --allow /loft.DocService/Update
as park me get
```
```
key "reader", for @loft, allowing 1 of its method(s); it is presented there, and roster refuses it. This is the only time it is shown.
rt_
roster: rpc error: code = PermissionDenied desc = methods: you do not hold "/loft.DocService/Update" at 01a230d6-2736-…, so you may not grant it
alias	park
id	01a230d6-1a10-…
tenant	01a230d6-1920-…
may call	
key	cli	01a230d6-1bb1-…	/roster.*/*
key	reader	01a230d6-2b6d-…	app=@loft	/loft.DocService/Get
```

The refusal names Loft by its identifier: park may not read Loft's holder, and
a refusal does not show him what he cannot read. The key is spent at Loft,
which asks roster what it is; at roster it is no credential:

```sh
as park-loft me get
```
```
roster: rpc error: code = Unauthenticated desc = Bearer: no such token
```

The rest of it -- its expiry, its scope, ending one -- is
[ways-in.md](ways-in.md) § *A key for an app*.

## 12. What is refused, and what each refusal says

Every write below was tried, and refused. bob is given `binder` --
`/roster.BindingService/Add` across the tenant -- and `helpdesk` in a team, to
show what a grant may hand on:

```sh
roster --as admin role add -o name @newco/binder '{"methods":["/roster.BindingService/Add"]}'
roster --as admin binding add -o name '{"role":"@newco/binder","holder":"@newco/bob"}'
roster --as admin team-membership add -o name '{"team":{"slug":{"alias":"night","site":"@newco/seoul"}},"holder":"@newco/bob","role":"@newco/helpdesk"}'
as bob binding add -o name '{"role":"@newco/directory","holder":"@newco/alice"}'
as bob binding add -o name '{"role":"@newco/helpdesk","holder":"@newco/alice"}'
```
```
01a230d6-2bf7-…

NOTE: `/roster.BindingService/Add` reads as "may assign roles", and is everything whoever is given it holds, handed to anybody -- no more than that, and all of it.
  docs/usage/wide-grants.md#bindingserviceadd
01a230d6-2c1c-…

NOTE: `/roster.BindingService/Add` reads as "may assign roles", and is everything whoever is given it holds, handed to anybody -- no more than that, and all of it.
  docs/usage/wide-grants.md#bindingserviceadd
01a230d6-2c3e-…
roster: rpc error: code = PermissionDenied desc = role: you do not hold "/roster.HolderService/Get" here, so you may not grant it
roster: rpc error: code = PermissionDenied desc = role: you do not hold "/roster.CredentialService/Issue" here, so you may not grant it
```

The rest are refused whoever writes them, the box included, since none is
about what the writer holds:

```sh
roster --as admin role add -o name @newco/seoul-reader '{"site":"@newco/seoul","methods":["/roster.HolderService/Get"]}'
roster --as admin binding add -o name '{"role":"@newco/seoul-reader","holder":"@newco/kim"}'
roster --as admin binding add -o name '{"role":"@newco/seoul-reader","holder":"@newco/kim","site":"@newco/busan"}'
roster --as admin team-membership add -o name '{"team":{"slug":{"alias":"ops","site":"@newco/seoul"}},"holder":"@newco/kim","role":"@newco/loft-viewer"}'
roster --as admin team add -o name @newco/docs '{"site":"@newco/seoul","app":"@newco/loft"}'
roster --as admin role add -o name @newco/loft-reader '{"methods":["/loft.DocService/Get"]}'
roster --as admin binding add -o name '{"role":"@newco/app-administrator","holder":"@newco/kim","app":"@newco/loft","site":"@newco/seoul"}'
roster --as admin binding add -o name '{"role":"@newco/directory","holder":"@newco/kim","app":"@newco/loft"}'
roster --as admin binding add -o name '{"role":"@newco/loft-viewer","holder":"@newco/kim","app":"@newco/loft"}'
roster --as admin group-membership add -o name '{"group":"@newco/oncall","holder":"@newco/bob","role":"@newco/directory"}'
roster --as admin binding add -o name '{"role":"@newco/directory","group":"@newco/loft-users"}'
roster --as admin binding add -o name '{"role":"@newco/loft-viewer","group":"@newco/oncall"}'
roster --as admin binding add -o name '{"role":"@newco/loft-viewer","holder":"@newco/park"}'
```
```
01a230d6-2cb3-…
roster: rpc error: code = PermissionDenied desc = site: this role belongs to a site, so it may only be bound in that site -- and this binding names none, which is the whole tenant
roster: rpc error: code = PermissionDenied desc = site: this role belongs to another site, and a role is bound only where it belongs
roster: rpc error: code = PermissionDenied desc = role: a role of @newco/loft's is bound to a person or to a group of @newco/loft's, and a place on a team carries a role of roster's and no other
roster: REQ: proto: (line 1:2): unknown field "app"
roster: rpc error: code = FailedPrecondition desc = methods: "/loft.DocService/Get" names no method of roster's; an app's methods are written in a role of that app (app)
roster: rpc error: code = InvalidArgument desc = app: a binding is held for an app or in a site, and this says both; one for an app reaches that app's rows wherever they are
roster: rpc error: code = InvalidArgument desc = role: /roster.HolderService/Get: a role of roster's held for an app names only what reaches an app's rows (/roster.RoleService/Add, /roster.RoleService/Get, /roster.RoleService/List, /roster.RoleService/Widen, /roster.RoleService/Narrow, /roster.RoleService/Erase, /roster.BindingService/Add, /roster.BindingService/Get, /roster.BindingService/List, /roster.BindingService/Erase, /roster.GroupService/Add, /roster.GroupService/Get, /roster.GroupService/List, /roster.GroupService/Update, /roster.GroupService/Erase, /roster.GroupMembershipService/Add, /roster.GroupMembershipService/Get, /roster.GroupMembershipService/List, /roster.GroupMembershipService/Erase, /roster.ApiKeyService/Get, /roster.ApiKeyService/List, /roster.ApiKeyService/Erase, /roster.HolderService/Reaches); the gate would hold anything else across the tenant
roster: rpc error: code = InvalidArgument desc = app: this is a role of @newco/loft's, which says whose methods it names; a binding of it says no app
roster: rpc error: code = InvalidArgument desc = role: /roster.HolderService/Get: a role held in a group names only what changes its members (/roster.GroupMembershipService/Add, /roster.GroupMembershipService/Erase, /roster.GroupService/Update, /roster.GroupService/Erase); the gate would hold anything else across the tenant
roster: rpc error: code = PermissionDenied desc = group: @newco/loft-users is a group of @newco/loft's, which is bound a role of @newco/loft's and no other, and @newco/directory is roster's
roster: rpc error: code = PermissionDenied desc = group: a role of @newco/loft's is bound to a person or to a group of @newco/loft's, and @newco/oncall is the tenant's own
roster: rpc error: code = AlreadyExists desc = Binding already exists
```

The same, one line each:

| tried | answered |
| --- | --- |
| handing out a role you do not hold: bob binds `directory` | `role: you do not hold "/roster.HolderService/Get" here, so you may not grant it` |
| a role you hold only in a team, bound across the tenant: bob binds `helpdesk` | `role: you do not hold "/roster.CredentialService/Issue" here, …` -- what counts is what you hold **through a binding** |
| a role of a site's bound across the tenant | `site: this role belongs to a site, so it may only be bound in that site -- …` |
| a role of a site's bound in another site | `site: this role belongs to another site, and a role is bound only where it belongs` |
| an app's role on a team place | `role: a role of @newco/loft's is bound to a person or to a group of @newco/loft's, and a place on a team carries a role of roster's and no other` |
| a team of an app's | `unknown field "app"`: a team has none |
| a role of roster's naming `/loft.DocService/Get` | `methods: "/loft.DocService/Get" names no method of roster's; an app's methods are written in a role of that app (app)` |
| a binding that says `site` and `app` both | `app: a binding is held for an app or in a site, and this says both; …` |
| a binding for an app of a role naming more than an app's rows need | `role: /roster.HolderService/Get: a role of roster's held for an app names only what reaches an app's rows (…)` |
| a binding for an app of the app's own role | `app: this is a role of @newco/loft's, which says whose methods it names; a binding of it says no app` |
| a manager's role naming more than managing | `role: /roster.HolderService/Get: a role held in a group names only what changes its members (…)` |
| a group of the app's bound a role of roster's | `group: @newco/loft-users is a group of @newco/loft's, which is bound a role of @newco/loft's and no other, and @newco/directory is roster's` |
| a role of the app's bound to a group of the tenant's | `group: a role of @newco/loft's is bound to a person or to a group of @newco/loft's, and @newco/oncall is the tenant's own` |
| a second binding of the same grant (case 8 made the first) | `AlreadyExists`: `Binding already exists` |

## I want … → write …

| I want | write | case |
| --- | --- | --- |
| one person to do X everywhere | a binding of the role to them, no `site` | 1 |
| everybody in a group to do X everywhere | a binding of the role to the group, no `site`; people join the group | 2 |
| somebody to do X to the people of one office | a binding to them **with `site`**, and each person of that office a `SiteMembership` | 3 |
| a rotation to do X in one office, whoever is on it | a binding to a group **with `site`**: the binding's site is the scope, the members may be anywhere | 5 |
| somebody to read everywhere and write in one office | two bindings: the read with no `site`, the write with `site` | 4 |
| people who work together in one office, some leading | a team in that site, and a role on a lead's place: it reaches the team's site, and its members are the team's alone | 6 |
| somebody who decides who is on one team | `team-membership promote` of their place, by somebody who holds the team's `Add` and `Erase` where it is; no role | 6 |
| a group vs a team, for *the people of one office* | a **group** bound in the site when it is a list of people to grant to; a **team** when it is how the office is organised and a member's role is part of it. A team carries no guard on who joins it, so map an outside permission to a group | 3, 5, 6 |
| somebody who decides who is in one group | a manager's place in it (`GroupMembership.role`), written by the tenant's administrator | 7 |
| a group only one office sees and manages | the group **with `site`**; it changes nothing of what a binding to it grants | 5, 7 |
| the users of an app, and what each may do there | roles of the app (`"app"` on the role), bound to people or to a group of the app | 8 |
| an app's users narrowed to one office | a binding of the app's role **with `site`**; the app reads `sites` and keeps them to that office's rows | 9 |
| somebody who decides who uses an app | `app-administrator` bound **for the app** (`"app"` on the binding), and the app's own role so they may hand its methods on | 10 |
| a script that calls an app as somebody | a key for the app (`--app`), naming methods they hold there | 11 |
| to know what somebody may do | `roster holder reaches`, at roster or with `"app"` at an app | every case |

## Next

[permissions.md](permissions.md) -- each row and each rule, in full.

[rules.md](rules.md) § *Where a grant reaches* -- the same, one line each,
beside the test that holds it.

[wide-grants.md](wide-grants.md) -- what the `NOTE`s above are about: grants
that hand over more than they read as.
