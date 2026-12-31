# Grants that hand over more than they read as

A role is a list of method names, and most of them mean what they say. These
do not. Each is something a careful administrator has granted, or would, on
the strength of how it reads -- and each hands over an account, a tenant, or
everything a tenant ever wrote.

None of them is a defect. Each is in [rules.md](rules.md) as a rule that holds,
or as something roster leaves on purpose. What is here is what the rule
**lets through**: what somebody holding the grant can do that the name does
not say. Each example is something a served deployment did, or what a test
named beside it holds.

Read it before binding a role to somebody, before minting a key, and before
writing a role whose methods end in `*`. A terminal says these when a role is
written or bound: `roster role add`, `role widen` and `binding add` print each
one the grant they made hands over, with its heading here, and a grant of all
of roster once, as what it is ([below](#what-says-so-when-one-is-granted)).

| | reads as | is |
| --- | --- | --- |
| [A person's verb, across the tenant](#a-persons-verb-across-the-tenant) | *may manage keys*, *may add an address*, *may hand out badges* | every colleague who holds no more |
| [`HolderService/Invite`](#holderserviceinvite) | *may invite people* | everybody who has not arrived and holds no more |
| [`VouchService/Link` with `Redeem`](#vouchservicelink-with-redeem) | *may send recovery links* | every account of the tenant |
| [`VouchService/Accept`](#vouchserviceaccept) | *may sign people in* | a credential for anybody, on the caller's word |
| [`ConnectionService/Add` and `Update`](#connectionserviceadd-and-update) | *may set up sign-in through a directory* | everybody who signs in through it |
| [`EmailService/Claim` with `Confirm`](#emailserviceclaim-with-confirm) | *may confirm addresses* | any address, proved with no mailbox |
| [`EmailService/Attest`](#emailserviceattest) | *may record a directory's address* | an address proved on the caller's word |
| [`IdentityService/Attest`](#identityserviceattest) | *may connect the accounts people sign in with* | any account a person connects through it, on its word |
| [`NominationService/Add`](#nominationserviceadd) | *may install an app* | an app's key answered as somebody |
| [The same verbs at `admin.addr`](#the-same-verbs-at-adminaddr) | an operator's helpdesk role | any account in any tenant |
| [`BindingService/Add`](#bindingserviceadd) | *may assign roles* | everything its holder holds, to anybody |
| [A role bound to a group](#a-role-bound-to-a-group) | *this team gets this role* | its manager decides who holds it |
| [`GroupExposureService/Add`](#groupexposureserviceadd) | *may show a group to an app* | whatever that app grants on the name |
| [`SiteMembershipService/Add`](#sitemembershipserviceadd) | *may say who works where* | who is within a site's helpdesk's reach |
| [A pattern](#a-pattern) | `/roster.HolderService/*` | every method of it, and the next one added |
| [`HolderService/Disable`](#holderservicedisable) | *may suspend an account* | anybody's, the administrator's included |
| [`HolderService/Schedule`](#holderserviceschedule) | *may change an account's access window* | can extend access or end sessions and permanently revoke API keys |
| [`VouchService/LeaveLink` with `Leave`](#vouchserviceleavelink-with-leave) | *may mail a link that deletes an account* | anybody's account, deleted |
| [`AuditService`](#auditservice) | *may read the audit log* | what every write said, of every row |
| [`HolderService/SignsIn`](#holderservicesignsin) | *may see how somebody signs in* | everybody's keys and sessions, by name |
| [`SyncService/Watch`](#syncservicewatch) | *may hear when a sign-in stops being good* | when everybody in sight is suspended, erased, signed out or closed, unrecorded |
| [`FrontService/WhoseAddress`](#frontservicewhoseaddress) | *may look an address up* | in which of every customer's organisations somebody is |
| [A deployment key](#a-deployment-key) | a key for one app | its list, in every tenant |
| [`TenantService/Provision`](#tenantserviceprovision) | *may make a customer* | a tenant with the deployment's secrets and names, and anybody's account, or a link answered to the caller, as its administrator |
| [`TenantService/Install`](#tenantserviceinstall) | *may bring an app up* | any app the deployment declares, in any tenant, and the people it names given the app's methods |
| [`ConnectionService/Reveal`](#connectionservicereveal) | *may finish a sign-in through a directory* | the client secret of every connection a tenant keeps one for |
| [A key that mints keys](#a-key-that-mints-keys) | a key that lists one method | everything its holder holds |
| [A directory's key](#a-directorys-key) | a sync job | makes people, writes directory profile values, reads everybody's addresses and accounts, and can suspend linked people within SCIM limits |
| [The `self-service` role](#the-self-service-role) | a role nobody is bound | on for everybody the moment a method is in it |

## Becoming somebody

### A person's verb, across the tenant

`ApiKeyService/Issue`, `DelegationService/Issue`, `CredentialService/Issue`,
`/Enrol`, `/Unlock`, `IdentityService/Add`, `/Resubject`, `EmailService/Add`,
`PhoneService/Add`, `BadgeService/Enrol`, `BadgeService/Unlock` -- each writes
a way into an account, and each takes a *whose*. A badge is a way in at every
station that asks, as whoever it was written for, and a badge unlocked is five
guesses more at it.

**Reads as** *may manage their keys*. **Is** *may write a way into anybody who
holds no more than they do* -- which, bound to two people, is each other.

> contoso wants its people to mint their own keys, and binds kim and park a
> role naming `ApiKeyService/Issue`.
>
> 1. kim calls `ApiKey.Issue {holder: park}`. A key.
> 2. `MeService/Get` with that key answers **park**. So does every product that
>    asks roster who is calling.

The rule that holds is that nobody writes a way into an account **wider** than
their own, and kim is not narrower than park. Somebody bound nothing at all is
reached the same way, by anybody who holds one of these.

**A key for an app that allows nothing is among these ways in**, and what
decides whose it may be is the same rule and no other. A key's list is held to
what its maker holds because a method is being handed out; a list that names
nothing hands nothing out. So whoever holds `ApiKeyService/Issue` across the
tenant mints one for anybody who holds no more at roster than they do, whatever
the caller holds at the app -- and **at an app that reads only whose a key is,
they are anybody who holds no more at roster than they do**. Whoever may write a
way into an account may act as that person at an app; this is that, in one call
(`TestWhoeverMayWriteAWayIntoAnAccountMayMakeItAKeyThatAllowsNothing`,
`TestNobodyMakesAKeyThatAllowsNothingForAnAccountWiderThanTheirs`). It matters
most where a tenant took `ApiKeyService/Issue` out of `self-service` and gave
somebody the verb across the tenant: there a key for another person at an app
once named only methods its maker held at it, and now may also name none.

**It is for** a helpdesk and an administrator: somebody whose work is other
people's accounts. **It is not what self-service is given by.** What somebody
does to their own account is their tenant's `self-service` role, which nobody
is bound and which reaches nobody else
([permissions.md](permissions.md) § *What somebody does to their own account*).
Bound in a site, one of these reaches the people of that site and no further.

### `HolderService/Invite`

**Reads as** *may invite people*. **Is** a way into anybody of the tenant with
no way in yet who holds no more than the caller.

> 1. An administrator enters erlich with the role `everything`, and calls
>    `Holder.Invite {ref: erlich}`. The link is answered **to the caller**.
> 2. Whoever holds it opens it at the tenant's account app, and is erlich --
>    and is, each time it is opened, until erlich has a way in of his own.

It is held to the rule about whose account a way in is written into, as a
person's verb is, and is refused bound in a site: it is held across the tenant
or not at all (`TestInvitingIsHeldAcrossTheTenantAndOverNobodyWider`). What it
reaches is everybody who has not arrived yet, which is who an administrator who
puts people in is putting in.

**It is for** an administrator, and a product that puts people into a tenant
and delivers the link in its own words ([ways-in.md](ways-in.md) §
*An invitation*).

### `VouchService/Link` with `Redeem`

**Reads as** *may send recovery links*. **Is** every account of the tenant.

> 1. Somebody whose role names both calls `Vouch.Link` for the administrator's
>    address. roster sends nothing: the link is answered **to the caller**,
>    who is expected to mail it.
> 2. They call `Vouch.Redeem` with it themselves, and are the administrator.

Neither is held to the rule about whose account a way in is written into, and
cannot be: a front door holds nothing, and has to mail a link to anybody who
asks at it. So the grant is the whole of the control.

**It is for** a front door -- the app a tenant's people sign in at -- and for
nothing and nobody else. `roster account provision` writes the role that names
them. `roster key add` says so when a key's methods name `Link`
(`TestALinkIsAWayInThatSomebodyElseDelivers`).

### `VouchService/Accept`

**Reads as** *may sign people in*. **Is** a credential for anybody, minted on
the caller's word that a provider signed them in. It checks nothing itself.

**It is for** a front door that ran the provider's flow, and `roster key add`
says so (`TestNobodyAcceptsWithoutBeingAllowedTo`). An app that checks a
password through `Vouch.Verify` does not need it.

### `ConnectionService/Add` and `Update`

**Reads as** *may set up sign-in through a directory*. **Is** the account of
everybody who signs in through that connection, an administrator's among them.

A connection says where a tenant's people are asked who they are, and roster
believes the answer. Somebody's account at a provider is kept by the
connection's **name**, so a connection moved to another issuer -- or erased and
added again under the same name -- is where those people are asked from the next
sign-in on, and whoever the new issuer says they are is who signs in.

> contoso binds its helpdesk lead a role naming `ConnectionService/*`, to set up
> a second directory. The connection the administrator signs in through keeps no
> secret. The lead moves its issuer to one they run, which says the
> administrator's subject, and signs in as the administrator.

What is kept: it is held across the tenant, so a role bound in a site writes no
connection; a tenant cannot move a connection that carries one of the
deployment's secrets, nor give one a secret of the deployment's
(`TestAConnectionsSecretGoesWhereTheDeploymentSays`); a secret a connection
keeps is sealed for the issuer it was sent with, so moving the issuer asks for
the secret again or takes it away, and the new issuer is never sent the old
one (`TestAConnectionKeepsItsSecretSealedForTheIssuerItWasGivenFor`); and a connection a file
declares is written from the file. What is not asked is who arrives through it,
and it cannot be: that is everybody, on purpose.

Where the front door links a first sign-in by address (`enrol: expected`), it
also reaches somebody who has never signed in through it: a new connection whose
issuer says a person's proved address is verified is linked to that person.

**It is for** whoever administers the tenant, and nobody narrower. `Erase`
alone signs nobody in.

### `EmailService/Claim` with `Confirm`

**Reads as** *may confirm addresses*. **Is** any address, proved, with no
mailbox read.

> 1. Somebody whose role names both writes `ceo@contoso.example` onto their own
>    account. Writing an address onto your own account is nobody's to refuse.
> 2. `Email.Claim` answers the link that proves it -- to the caller.
> 3. `Email.Confirm` spends it. The address is theirs, and proved.

A proved address names them to every relying party that reads one, and its
owner cannot take it back: a proved address does not change hands.

**It is for** a front door, which mints the link as itself and mails it. Neither
verb is somebody's own to call, and `Confirm` alone is one step from this the
day `Claim` is granted beside it.

### `EmailService/Attest`

**Reads as** *may record the address a directory handed over*. **Is** an
address proved on the caller's word, with no mailbox read and no link sent.

It is what a front door calls when somebody signs in through a provider that
says their address is verified: the address is written down as proved, on the
word of that sign-in. roster cannot see the sign-in. What it asks is that the
person has an account at a directory to be the word's source, and that they
hold no more than the caller.

> A key that lists `EmailService/Attest` names a colleague who signs in through
> the tenant's directory, and an address. The address is theirs and proved, and
> if somebody had written it onto their own account without proving it, it has
> been taken from them.

**It is for** a front door. Beside `Claim` with `Confirm` it is the shorter
road to the same place, and it is not somebody's own to call.

### `IdentityService/Attest`

**Reads as** *may connect the accounts people sign in with*. **Is** whoever
holds it vouches for any account a person of the tenant connects through it.

A person calls it, about their own row, through the delegation an app was
handed at their sign-in; roster takes it from an app that holds it across the
tenant, and from no other. What it takes on the app's word is the round trip
to the provider, which roster cannot see: an app that says a subject is the
person's has given them that account as a way in.

**It is for** a front door that makes the round trip itself, as the account
app does.

### `NominationService/Add`

**Reads as** *may install an app in the tenant*. **Is** naming who an app's
deployment key is answered **as** here. Whoever is named is who the app is,
with everything they hold.

It is held to the rule about a way in -- nobody nominates somebody wider than
themselves -- and to a binding across the tenant.

### The same verbs at `admin.addr`

`admin.addr` is the data plane with no wall, behind an operator's session. The
rule about whose account a way in is written into reads what the caller is
bound in the tenant, and an operator is bound nothing there, so **it is not
asked**.

**Reads as** an operator's helpdesk role. **Is** `CredentialService/Issue`,
`IdentityService/Add` or `EmailService/Add` on any account of any tenant, an
administrator's included. [operating.md](../operating.md) § *`admin.addr` is
root* says the same of the port.

## Handing out

### `BindingService/Add`

**Reads as** *may assign roles*. **Is** everything its holder holds, handed to
anybody -- no more than that, and all of it.

Nobody hands out what they do not hold, so this never makes more than there
was. What it does is spread: an administrator who gives one person
`BindingService/Add` beside `/roster.*/*` has let that person make
administrators. `RoleService/Add` and `/Widen` are the same act one step
earlier, since a role is written to be bound. And it is at every app they hold
something: what they hold at Loft, through a role of Loft's, they hand out at
Loft (`Role.app`), with the one verb of roster's.

Held **for one app** (`Binding.app`, [permissions.md](permissions.md) § *Held
for one app*), it spreads no wider than that app: an app's administrator who
holds `BindingService/Add` for Loft makes a second administrator of Loft, binds
Loft's roles to anybody of the tenant and puts anybody in Loft's groups -- and
makes nobody anything at another app or across the tenant. Read *administrator
of Loft* as **somebody who decides who uses Loft**, which is every person of the
tenant they can name.

### A role bound to a group

**Reads as** *this group gets this role*. **Is** handing the role to whoever
manages the group, to give out.

> 1. kim may make groups, and makes `platform`. Whoever makes a group manages
>    it.
> 2. An administrator binds `deployer` to `platform`.
> 3. kim puts whoever kim likes into `platform`. Each of them is a deployer.

Putting somebody into a group asks whether the one doing it holds what the
group hands out, and a manager is in the group and holds it
(`TestAGroupBoundToARoleStillAsksWhoeverJoinsSomebody`). kim could not have
bound the role: that asks for `BindingService/Add` and for holding `deployer`.
But whoever binds it has chosen kim as who gives it out.

**Before binding a role to a group, read who manages it.**

### `GroupExposureService/Add`

**Reads as** *may show a group to an app*. **Is** whatever that app grants on
the group's name, which roster cannot see.

> contoso's cluster maps the group `cluster-admins` to its administrators.
> Whoever may write a `GroupExposure` naming that group and the cluster's
> client has decided who administers the cluster: everybody in the group, from
> their next token (`TestATokenCarriesTheGroupsShownToItsClient`).

It is held across the tenant for this reason
(`TestWhoAGroupIsShownToIsTheTenantsToSay`), and whoever manages such a group
holds the same decision from the other end.

### `SiteMembershipService/Add`

**Reads as** *may say who works where*. **Is** saying who is within reach of
every grant made in that site.

> Seoul's helpdesk resets the password of somebody of Seoul. Whoever puts
> lee, of Busan, into Seoul has given Seoul's helpdesk lee's password.

It is held across the tenant, since a site that could say who is in it would
say who is in its own reach.

### A pattern

**Reads as** `/roster.HolderService/*`. **Is** every method that service has,
and every one a later release adds to it, the day it is added.

`/roster.*/*` is the tenant: that is what `everything` holds, and the role a
tenant is made with. It holds every grant on this page, and is said as that,
once: a role or a key that names it is not told each of them. A pattern
narrower than that is still a grant of methods nobody had read when it was
written, and is told each grant it covers, by the grant's own methods.

## Stopping somebody

### `HolderService/Disable`

**Reads as** *may suspend an account*. **Is** anybody's they can see, wider
than themselves included.

> contoso's helpdesk is bound `HolderService/Disable` across the tenant. It
> suspends the administrator, whose keys and sessions stop at once.

It is not held to the rule about a way in, on purpose: it makes nobody anybody,
and somebody on call has to be able to stop a compromised account that is
wider than they are. What is kept is that a tenant is left with somebody
administering it. `HolderService/Invalidate` -- *sign them out everywhere* --
is the same.

So is `HolderService/Erase`. It reads as *may delete an account* and is
anybody's, an administrator's among them: whoever holds it across the tenant
erases somebody who holds more than they do, and what is kept is the last
administrator and a row a file declares. An erase destroys nothing and an
operator brings the person back (`roster restore`) until they are forgotten,
which is why it asks what suspending does and not what writing a way in does.

### `HolderService/Schedule`

**Reads as** *may change an account's access window*. **Is** the power to
extend or end access for people within reach, including administrators.

> A helpdesk moves an active holder's start to next Monday. Roster ends
> their sessions and permanently revokes their API keys. Moving the start
> back today still leaves the holder needing a fresh sign-in and new keys.

The same applies when a change puts the end at or before the present.
Removing an end can restore access to an expired account, but a manual
or directory suspension stays in place. Ordinary tenant changes must
leave an active administrator with no scheduled end. See
[Scheduling holder access](ways-in.md#scheduling-holder-access).

### `VouchService/LeaveLink` with `Leave`

**Reads as** *may mail a link that deletes an account*. **Is** anybody's
account the caller can see, deleted, where the tenant lets its people leave.

`LeaveLink` answers the link to its caller, for the caller to mail, as
`VouchService/Link` does; `Leave` spends one and asks for the person's alias,
which the caller knows.

> A key that lists both names the tenant's administrator and one of their
> proved addresses. It is answered the link, and spends it.

What is kept: the address has to be one of the person's that somebody proved, a
tenant has to offer leaving at all (`TenantConfig.leave`), a tenant is left with
somebody administering it, and an operator can bring the account back until it
is forgotten.

**It is for** a front door, which asks about whoever is signed in at it and
mails the link to them. Neither verb is somebody's own to call.

## Reading

### `AuditService`

**Reads as** *may read the audit log*. **Is** what every write said: a line
of the trail carries what the write set, for rows long since erased too. It
carries the row the write left as well only for a kind the deployment keeps at
`audit.content: value`; at the default that is empty, and a line is what was
set and by whom. Not what the schema calls personal or secret -- names,
addresses and verifiers are on the trail as having been set, and never as what
to.

It is held across the tenant. On a deployment key it is every tenant
(`TestADeploymentKeyReadsEveryTenantsTrail`), and minting a key says which it
is: `roster control key add` of every tenant's, `roster key add` of the key's
own (`TestAKeyIsToldWhatItsOwnKindReads`).

### `HolderService/SignsIn`

**Reads as** *may see how somebody signs in*. **Is** every person's keys by
name, what each key may call, and where they are signed in. Held across the
tenant, it is what turns `ApiKeyService/List` from *my keys* into
*everybody's* (`TestAnOperatorSeesHowSomebodyElseSignsIn`).

**It is for** an auditor and an administrator.

### `SyncService/Watch`

**Reads as** *may hear when a sign-in stops being good*, which is what an app
that signs people in holds it for. **Is** the identifier, the tenant and four
moments -- suspended, erased, signed out everywhere, their tenant closed -- of
everybody in its holder's sight, held alone and with no other method: across
the tenant, everybody of it. No row travels on it, and no row of the access
record is written for it, so who was told of whom is not on the record.

**It is for** an app's own key, and not for a person.

### `FrontService/WhoseAddress`

**Reads as** *may look an address up*. **Is** in which of every customer's
organisations somebody is, and who they are in each: every tenant the address
is on a person's row in, by identifier, and whether it is proved there. It is
answered to a deployment's key as itself and to nothing else -- a customer's
key, a person, and a deployment key narrowed with `roster-at` are refused
(`TestOnlyADeploymentKeyAsItselfIsToldWhoseAnAddressIs`) -- so it is held on
the deployment's own plane, and there it is every tenant.

`proved` is each tenant's own word. Whoever administers a tenant may write an
address onto anybody of it and say it proved ([`EmailService/Attest`](#emailserviceattest)),
so the answer is a list somebody signs in from, and no evidence of who anybody
is. And an address nobody proved is answered too: an invitation is one, and so
is an address somebody typed onto their own account.

> A portal is minted a key with it to show somebody their workspaces, and asks
> of whatever address is typed into its search box. Whoever types
> `cfo@contoso.example` learns every customer that person is in.

Each holder answered is a row of the access record, under their tenant, naming
the key, and the row keeps no address
(`TestWhoseAnAddressIsIsOnTheRecordOfEachTenantAndSaysNoAddress`).

**It is for** a service above many tenants, which asks it only of an address
its person has proved to it first -- signed in to it, by a link to that mailbox
or a provider that vouched for it.

## Keys

### A deployment key

`roster control key add` mints an `rk_`. **Reads as** a key for one app. **Is**
its list of methods in **every tenant** of the deployment, unless it is
narrowed -- and narrowed, it is whoever each tenant nominated for it.

> A key minted with `/roster.HolderService/*` for an app that manages one
> customer's people lists, suspends and renames every customer's.

`--narrowed` is the key for an app that always knows which tenant a request is
about. A key that reads across tenants on purpose -- a job that exports the
trail -- is the other kind, and should be the only kind that is not narrowed
([ways-in.md](ways-in.md) § *A deployment key*).

### `TenantService/Provision`

**Reads as** *may make a customer*: a portal's key that lists it alone, and no
`TenantService/Add`. **Is** a tenant of any shape the deployment declares in
`tenant.templates` -- with the deployment's secrets behind its connections and
its names under the deployment's domains -- and, as that tenant's first
administrator, the account of anybody of **any** tenant the caller names; or,
where that somebody has no account at the template's providers, an
invitation answered to the caller, which signs in as the tenant's
administrator until they have a way in of their own.

> A portal's key is read off its host. Whoever has it names, as the owner of a
> tenant they make, the administrator of another customer. That administrator's
> account at the template's provider is linked to the new tenant's
> administrator, and signs in there as them.

What is kept: the caller names a template and never what is in it, so no
method, secret, host or connection is theirs to choose
(`TestAKeyThatListsProvisionAloneMakesATenantFromATemplate`); a tenant's holder
is refused it whatever they hold, and a key that lists `Add` is not one that
lists it (`TestProvisionIsTheDeploymentsAlone`); the owner is somebody already here,
suspended, erased, of a closed tenant or an app's holder refused
(`TestAnOwnerWhoCannotBeTheFirstAdministratorIsRefused`); and only the owner's
accounts at the template's own providers go with them, so the new tenant
reaches no other sign-in of theirs
(`TestAnOwnersAccountGoesWithThemOnlyWhereItIsOneAtTheTemplatesProvider`); and
an invitation is answered only for an owner with no account to bring, for the
tenant just made and nobody else, and is spent only by that tenant's own front
door (`TestAnOwnerWithNoAccountToBringIsInvitedAsTheAdministrator`). What
is not asked is whether the owner agreed, and roster cannot ask it: whoever
holds the key is the portal, and the portal is who says somebody signed in to
it.

**It is for** a portal that signs people in first and makes them a tenant
after; nothing it makes reaches any tenant but the one made
([customers.md](customers.md) § *One made by a portal*).

### `TenantService/Install`

**Reads as** *may bring an app up*: an app's key that lists it to bring its
tenants up to its newest release at its start, or a portal's beside
`Provision`. **Is** any app the deployment declares under `apps` put into
**any** tenant that is open, with every method its document gives it there,
and the people of that tenant the caller names given the app's own methods and
roster's verbs for it.

> An app's key is read off its host. Whoever has it puts every app the
> deployment declares into every customer, whether or not they asked for it,
> and names somebody of each to administer it.

What is kept: the caller names an app and never a method, so what is written
is what the deployment's own document declares
(`TestAKeyThatListsInstallPutsADeclaredAppIntoATenant`); a tenant's holder is
refused it whatever they hold, and so is a key narrowed to one
(`TestInstallIsTheDeploymentsAlone`); and what a tenant took away is not put
back by a key -- an app the tenant ended is refused, and a role or a binding
of the app's that the tenant took out is left as it is, for an operator to put
back (`TestATenantThatEndedAnAppIsRefusedToAKeyAndMendedByAnOperator`). What is
not asked is whether a tenant wanted the app; that is the portal's to know, or
the app's, which asks `NominationService/List` which tenants nominated it
([apps.md](../apps.md) § *Installing one*).

**It is for** an app that brings the tenants it is in up to its newest
release, and a portal that offers a second app to a workspace already there.

### `ConnectionService/Reveal`

**Reads as** *may finish a sign-in through a directory*, which is what a front
door lists it for. **Is** the client secret of every connection of the tenant
that keeps one -- the one thing roster answers that is a credential at
somebody else's issuer. Whoever has it can ask that issuer for tokens as
roster's client there, and with the client id and a callback the issuer
allows, can stand in for roster's sign-in at it.

> A portal's document lists `Reveal` beside `ConnectionService/Add`, in the
> belief that writing a customer's directory with its secret needs both.
> Whoever has the portal's key reads, narrowed to each tenant the portal was
> installed in, the secret every one of those customers gave their directory.

What is kept: it is answered only to a deployment key narrowed to a tenant
that nominated its app, and only when the holder it is answered as holds it
across the tenant; a key as itself, a tenant's key, a person and a session
are refused whatever they hold, and a key narrowed to another tenant is told
of no such connection (`TestAKeptSecretIsRevealedToAFrontDoorAlone`). It is
answered for the issuer the asker names, so a connection moved since is not
answered with the secret it was given for another; and nothing answers the
secret but this, and this is on no trail
(`TestAKeptSecretIsInNoAnswerButReveal`).

**It is for** the Login App and the account app, whose roles name it (`roster
login methods`).
A portal that writes a connection's secret does not need it to
(`TestAPortalOfWorkspacesIsBuiltWithOneKey`).

### A key that mints keys

A key, or a delegation, that lists `ApiKeyService/Issue` or
`DelegationService/Issue`. **Reads as** a
narrow credential: its list says one method. **Is** as wide as whoever it
is for. What a caller may put on a key is what its **holder** is bound, and
the list on the credential it called with is not asked -- so a key that lists
`Issue` and nothing else mints a second key, for its own holder, listing
anything they hold.

> A build job is given a key on an administrator's account listing
> `ApiKeyService/Issue` alone, to mint short-lived keys for its steps.
> Whoever reads that job's environment mints one listing `/roster.*/*`.

`DelegationService/Issue` is the same act, for a delegation: what one carries
is asked of what the person it is of may call, and not of the list of the
credential that asks. It is handed to any holder of the tenant but them -- an
app's, or anybody's, since roster does not tell an app from a person -- and
everybody holds it over their own, in the tenant's `self-service` role.

> erin's key lists `DelegationService/Issue` and nothing else. With it Foo is
> handed a delegation of erin's naming `GroupMembershipService/Add`, which the
> key does not list, and Foo puts people into its group as erin
> (`TestSomebodyHandsAnAppADelegationOfTheirOwn`).

It is meant. A terminal is signed in this way: the account page's delegation
lists the dozen methods the page calls, and when somebody approves
`roster sign-in` it mints the key the terminal asked for, as wide as the
person approving and no wider, or, for an app and naming no method, as their
sign-in there, which the page says before they approve it
(`TestATerminalIsNeverAllowedMoreThanWhoeverApprovesIt`,
`TestOnlyABeginThatAsksForASignInIsOne`). So a key that has to
be narrow does not list `Issue`, and a key that has to mint is put on a holder
bound only what it should hand out -- which is the bound that is asked
(`TestAKeyThatMintsKeysMintsWhatItsHolderHolds`).

One thing such a key does not mint is a sign-in (`sign_in`), which names no
method and is its whole person at an app that takes it so (`relying.Api`): that
wants the person signed in, and a call that came with a key is refused it. **A
delegation that lists `Issue` does mint one**, since it is how the account page
does: an app handed it can be the person at any app of the tenant
(`TestOnlySomebodySignedInSaysAKeyIsTheirSignIn`).

A **delegation** an app is handed at a sign-in (`Exchange`) is the other way
round: it is for the methods the app may itself call, by its key's list and by
what it is bound, and for no other ([rules.md](rules.md)).

### A directory's key

**Reads as** a sync job. **Is** a key on the internet that makes people in the
tenant and can suspend people linked to its connection. SCIM protection holds
requests that exceed the tenant's limits, target a designated recovery
administrator or take the last working path into tenant administration
(`TestADirectoryCannotSuspendTheLastAdministrator` ·
`TestADirectoryKeepsAWorkingAdministrator`).

It makes only new people, writes no way into anybody already here, and lifts
only a suspension it made ([scim.md](../scim.md)). It reaches more than the
people it makes and signs in, and that is decided:

- It updates the managed directory profile and reporting relationships.
  The standard role leaves the original profile intact
  (`TestADirectorysKeyWritesOnlyTheDirectoryProfile`).
- It makes groups, manages the ones its holder made, puts anybody of the tenant
  in them, and erases them with what was bound to them
  (`TestADirectorysKeyPutsAnybodyOfTheTenantInTheGroupsItMakes`).
- It reads every person's addresses, accounts at providers and numbers
  (`TestADirectorysKeyReadsEveryPersonsAddressesAccountsAndNumbers`).
- The directory is whoever holds these verbs: nothing ties them to the key
  `roster scim provision` minted, except that only the holder who made a group
  manages it (`TestTheDirectoryIsWhoeverHoldsItsVerbs`).

Those permissions can still disrupt access or change an administrator's
displayed name where the tenant uses SCIM for it. Keep an administrator with
a direct role binding and an independent sign-in path outside the directory.

## What everybody holds

### The `self-service` role

**Reads as** a role nobody is bound. **Is** held by everybody of the tenant,
over what is their own, the moment a method is in it.

It names only what is somebody's own to do, and a write that would put
anything else there is refused. Of what it does name, one is worth knowing:
`IdentityService/Attest` writes an account at a provider onto the caller's own
row on the word of any app the tenant bound it across the tenant
([`IdentityService/Attest`](#identityserviceattest)). Not at the connection the
tenant's directory provisions through: an account there is who the directory
means by somebody, so it is the directory's to say, and one's own write is
refused ([scim.md](../scim.md)). A tenant whose people do not link a second
directory themselves takes it out:

```sh
roster --as admin role narrow @newco/self-service '{"methods":["/roster.IdentityService/Attest"]}'
```

## What says so when one is granted

**A list of methods can be asked.** `RoleService/HandsOver` answers this page
for one list: which of its methods are here, what each reads as, and what it
is where it would be held. It is what a page asks before a role is bound,
widened or put on a key, so that what it says beside the button is this page
and not a copy of it.

```sh
roster --as admin role hands-over '{"methods":["/roster.ApiKeyService/Issue","/roster.HolderService/Get"]}'
```

```
grants (2)
  grant      a-persons-verb-across-the-tenant
  methods    (1)
    /roster.ApiKeyService/Issue
  reads_as   may manage somebody's keys, password or addresses
  hands_over a way into the account of anybody of the tenant who holds no more than whoever is given it -- which, given to two people, is each other
  grant      a-key-that-mints-keys
  methods    (1)
    /roster.ApiKeyService/Issue
  reads_as   on a key, one method
  hands_over listed on a key or a delegation, everything whoever it is for holds across the tenant: the key or the delegation it mints lists anything they are bound, and the list it was itself minted with is not asked
```

`grant` is the heading here, as its link is written. `methods` is the grant's
own methods that the ones asked about cover, by their whole names: asked of
`/roster.CredentialService/*`, *a person's verb* is answered
`CredentialService/Issue`, `/Enrol` and `/Unlock`, since the pattern is not
what the grant reads as, and [a pattern](#a-pattern) is answered the pattern.
A method that covers every grant here -- `/roster.*/*` -- is answered one,
[a pattern](#a-pattern), saying how many others it holds where it would be
held. A list that means what it says is answered nothing.

Where it would be held is `held`, and it changes the answer, because a sentence
said of the wrong place is one nobody reads the next time:

| `held` | |
| --- | --- |
| `ROLE_HELD_ACROSS_THE_TENANT` | a binding that names no site. Not said is read as this, the widest |
| `ROLE_HELD_IN_A_SITE` | a binding that names a site, or a role held in a team. A person's verb reaches the people of that site; what is held across the tenant or not at all -- the trail, `SiteMembershipService/Add` -- hands over nothing there and is not answered |
| `ROLE_HELD_NOWHERE` | the tenant's `self-service` role, which reaches nobody else |

Asked of the control plane -- `roster control role hands-over` -- the answer is
a deployment's: every tenant, since that is where an operator's role and a
deployment key are exercised.

One entry above is not about a method and is not answered: a deployment key.
Whoever is making one knows it is one. A role bound to a group is answered of
`GroupMembershipService/Add`, the verb it is handed out by, and a directory's
key of the directory's verbs, `HolderService/Provision`, `/Deactivate` and
`/Tell`.

**A key is told at the terminal.** `roster key add` and `roster control key
add` print a note when a key's methods reach the trail, `VouchService/Accept`,
`VouchService/Link` or `DelegationService/Issue`, naming the method and the
pattern that named it, and the note is the one for that kind of key -- a
tenant's, or every tenant's (`TestAKeyThatMintsDelegationsIsToldSo`). A key
that lists all of roster is told that, once, with how many grants of this page
it holds.

**A role is told at the terminal, where it is written or bound.** After
`roster role add`, `role widen` and `binding add` have made their write and
printed the row, each asks `RoleService/HandsOver` on the same connection, as
the same caller, and prints on standard error what it answered, a grant to a
line with its heading here:

```
NOTE: `/roster.ApiKeyService/Issue` reads as "may manage somebody's keys, password or addresses", and is a way into the account of anybody of the tenant who holds no more than whoever is given it -- which, given to two people, is each other.
  docs/usage/wide-grants.md#a-persons-verb-across-the-tenant
```

A pattern is told each grant it covers by the grant's methods, and the pattern
that named them:

```
NOTE: `/roster.CredentialService/Issue`, `/roster.CredentialService/Enrol`, `/roster.CredentialService/Unlock` (named by `/roster.CredentialService/*`) reads as "may manage somebody's keys, password or addresses", and is a way into the account of anybody of the tenant who holds no more than whoever is given it -- which, given to two people, is each other.
  docs/usage/wide-grants.md#a-persons-verb-across-the-tenant

NOTE: `/roster.CredentialService/*` reads as "the methods a service has today", and is every method it covers, and every one a later release adds, the day it is added.
  docs/usage/wide-grants.md#a-pattern
```

And all of roster -- binding `everything`, which is how a second administrator
is made -- is one note (`TestAGrantOfAllOfRosterIsToldOnce`):

```
NOTE: `/roster.*/*` reads as "every method roster serves", and is every one a later release adds too, the day it is added: all 22 other grants on the page, across the tenant, which is the tenant itself, as `everything` holds it.
  docs/usage/wide-grants.md#a-pattern
```

`role add` asks of the methods the role names, and `role widen` of the ones it
added, where the role can be held widest: across the tenant, in its site where
it is a site's, nowhere where it is the tenant's `self-service` role. `binding
add` asks of the methods of the role it bound, where the binding was made:
across the tenant, or in its site. A role that names an app (`Role.app`) names
that app's methods, which are not on this page, and it and its bindings print
nothing; a role of roster's bound for an app is roster's and is asked about as
any. On `roster control`'s tree the answer is a deployment's.

What the answer is, stdout is: `-o json` and a pipe read the row alone. A
caller who may not call `RoleService/HandsOver` is told, in one line with the
code, that what the write hands over could not be asked. Either way the exit
status is the write's.

**Nothing refuses.** A page that asks may still not say, and a write does not
wait until it is said to be meant: the owner's decision of 2026-11-15
([#310](https://github.com/lesomnus/roster/issues/310)).
