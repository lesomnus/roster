# What roster is, and where it stops

roster began as one thing: **an employee directory that does not depend on an
external identity provider.** People, the addresses they use, and the link
between them — held by us, in our schema, so that changing IdP is changing a
login screen rather than changing the record of who works here.

Everything since has been that sentence answering its own consequences. This
document is the boundary, so that the next good idea can be measured against it
rather than argued about.

## The line, in one sentence

> **roster stores facts and verifies claims about them. It never issues anything
> a third party verifies.**

Measure a proposal with one question: **who checks this?** If roster is the only
thing that can, roster may hold it. If anybody else has to be able to check it
without asking roster, it is not roster's to make.

That is the whole boundary, and the rest of this document is it applied. It
replaces an earlier version that listed things roster does not implement —
"providers, MFA, magic links" — which the code has always contradicted, since
verifying a password is precisely what a provider does. The list made roster
look as though it had already overrun itself and left every new feature to be
argued from nothing.

| inside | outside |
| --- | --- |
| verify a password | run a login flow |
| mint and check a magic link | send the mail |
| verify a TOTP code or a WebAuthn assertion | decide when a second factor is needed |
| an opaque API key a product app asks about | a signed token a product app verifies alone |
| the admin and user consoles' own cookie, where roster is the server the browser is talking to | a session cookie for somebody else's browser |

The two columns are not the same kind of thing, and that is the whole of it:
**verifying is a question answered in one place, now. Issuing is a credential
that outlives the answer and has to be believed by people who cannot ask.**

**roster, in that sentence and in that table, is its planes**: the servers
that hold the rows, and what they answer. The binary also ships apps that stand
in front of them and reach them only over the wire, in one process or in five,
as anybody's app would: the Login App, the account app, the SCIM endpoint and
Door. What one of those makes
for the site it fronts is made in front, by an app, and the right-hand column is
somebody's to do: Hydra's, an app's, and for its last two rows Door's as well.
Where a deployment turns it on, Door
[signs an assertion](door-assertions.md), good for at most thirty seconds, that
one upstream verifies alone, and it can
[hold a site's browser session](relying-party.md#browser-sign-in-at-the-door).
The signing key is the deployment's, the browser is talking to Door, and the
planes behind it still only answer.
[What bounds it](#a-reverse-proxy-still-routes-the-traffic) is below. It is not
a precedent for the planes: a proposal that has them sign, or keep a session for
somebody else's browser, is measured by the sentence as before.

## What roster owns

| | |
| --- | --- |
| **Who a request is from** | `Holder` -- a person, or an app acting in a tenant; nothing but a label a directory reads (`roster.app`, `roster.declared`) says which. Its identifier is the `sub` every product knows them by, which is why it is roster's and not a provider's |
| **How they sign in elsewhere** | `Identity` — `(tenant, provider, subject)`, unique, so Entra at work and GitHub for the same human is one person |
| **Addresses** | `Email`, several per person, each with whether anybody checked it |
| **Where else they are reached, and who they are to each other** | `Phone`, a number and what it is to them, written onto somebody by whoever may write an address there; `Relation`, one person being something to another -- a manager, as a directory says it -- with roster not saying what |
| **How they sign in here** | `Credential` — a password when there is no provider in front, and the second factor beside it. Verified here, never handed out |
| **Where they belong** | `Tenant`, `Site`, `Team`, and the memberships between |
| **Who may call this** | `ApiKey` in both planes — `rk_` on the control plane for an app a roster operator runs across tenants, `rt_` on a holder in a tenant — and `Role`/`Group`/`Binding` in both as well |
| **On whose behalf** | `Delegation` — a short-lived credential an app holds for somebody it just signed in, or that somebody handed it. Never a bearer on its own, and never wider than the person |
| **Which name is whose** | `Host` — the name a front door answers at, and the tenant it belongs to — and `MailDomain`, where the people at an address authenticate |
| **Who an app is, in each tenant** | `Nomination` — the holder a deployment key is answered as in one tenant, so a roster-hosted app acts there as one of that tenant's own ([apps.md](apps.md)) |

A credential is verified here and never handed out. One secret roster keeps is
handed out, and it is nobody's way in here: a connection's **client secret**,
where a tenant gives its connection one to keep, is roster's client's credential
at that tenant's provider. It is sealed, and answered to the front door that
sends it to that provider (`ConnectionService/Reveal`) and to nothing else;
roster does not do the exchange it is for ([entity.md](entity.md) §
*Connection*).

The first four are the original sentence. The last two are what it costs to
serve the first four to more than one product.

## What roster is not

**Not an identity provider.** roster does not implement OIDC, does not issue
tokens anybody else verifies, and does not run a login flow. Ory Hydra is the
protocol and a Login App is the flow. roster answers the question they both ask
— *who is this?* — and owns the answer.

One qualification, because the earlier wording said "or hold a session" and the
code says otherwise: roster **does** hold a session for its own consoles, through
`payday/auth/authsession`. That is not an exception to anything. A cookie is set
by the server the browser is talking to, and for the admin console that server is
roster. What roster does not do is mint a session for **somebody else's**
browser — Loft's cookie is Loft's, and login.md draws where the split falls.
Door, where it signs a site's people in, is the same answer and not a second
qualification: the browser is talking to Door, which is an app in front of the
planes ([above](#the-line-in-one-sentence)).

**Not a product's own database.** Loft keeps its own rows and anchors them to
roster's identifiers. What roster holds is what every product would otherwise
hold a stale copy of.

**Not a policy engine.** See below, which is the point of this document.

## The same line, beside the others

Every identity product draws these lines somewhere. Read across, and roster's
is one column further out than the rest:

| | holds people and checks their own secrets | runs the login flow, sends the mail, stands as the relying party at Entra or Google | draws the screens | issues tokens others verify |
| --- | --- | --- | --- | --- |
| Keycloak | one server | the same server | the same server, themed | the same server |
| Zitadel | one server | the same server | Login V2 is an app of its own | the same server |
| Ory | Kratos | **Kratos** -- its flows, its courier, its social sign-in | an app of its own | Hydra |
| **roster** | roster | **a front door** -- the account app, the Login App, or one a deployment writes | the user console and the account app | Hydra |

The third column is where most of them cut, and it is the ordinary cut: Ory is
headless, Zitadel moved its login page out, and Entra answers at
login.microsoftonline.com and myaccount.microsoft.com. roster's two pages are
that cut and nothing more.

The second column is roster's own. Kratos, Zitadel and Keycloak run the flow,
deliver the mail and stand as the relying party **inside** the identity server,
and send only the page outside. roster sends those out too. That is the whole
of why every question about signing in through a directory ends at *a front
door has to exist*, and why [login.md](login.md) opens with two directions.

It is the directory's lineage rather than the identity provider's, and the first
sentence of this document already said so. An LDAP server neither mails nor
federates; the single sign-on product above it does. roster keeps that seat and
leaves the seat above to a front door and to Hydra. What the seat costs is one
more component to deploy. What it buys is a store that runs wherever a database
does -- an air gap, a browser page -- and verifies nothing it did not mint.

**And why the two pages are two.** The screens could be drawn on either: both
draw what the caller may call, and a screen for one's own record and a screen
for one's tenant are views. What cannot move is the door. The account app *is*
the front door -- the relying party, the mailer, the enrolment policy -- and
roster cannot take that in without crossing the line above. The user console is
roster's own door, on roster's own cookie, where the person acts with their whole
role and no app between. A screen moved from the user console to the account
app does not change what it shows; it changes whose call it is made as, and how
wide the app's key has to be.

## Single sign-on does not make roster bigger

The request that tests the line hardest sounds like this: *somebody proven by
roster should be accepted by every internal system, without another call to
roster.* It is a fair requirement and it needs a signed token, since a verifier
that asks nobody has to be able to check the signature itself.

**The signature is Hydra's, not roster's.** What roster would take on by signing
is an issuer, a JWKS endpoint, key rotation, expiry weighed against revocation,
audience scoping, refresh, and front-channel logout. That is not a list of hard
parts; it is Ory's feature list, and building it is building Hydra.

And roster does not shrink when Hydra arrives — Hydra has **no user database and
does not authenticate anybody**. It waits to be told a `subject`, and choosing
that string is exactly the problem roster was built for: Entra's own subject
would make one human two the first time they arrive through GitHub. Drawn out:

```mermaid
sequenceDiagram
  participant B as browser
  participant A as product app
  participant H as Hydra
  participant L as Login App
  participant E as Entra / GitHub
  participant R as roster

  B->>A: /login
  A->>H: /oauth2/auth
  H->>L: login_challenge
  L->>E: the flow it runs
  E-->>L: (provider, subject)

  L->>R: ① Identity → Holder.id, which is `sub`
  L->>R: ② Vouch.Delegate a password, Vouch.Redeem a link
  L->>R: ③ the tenant, and the token's other claims

  L-->>H: acceptLoginRequest{subject: Holder.id}
  H-->>A: code
  Note over A: exchange, verify, keep a session
  A->>R: ④ MeService — names, teams
```

- **① is the one that cannot be moved.** Use Entra's `oid` as `sub` and the
  same human arriving through GitHub is a second person to every system
  downstream.
- **② only if this deployment has a password or a magic link at all.** A
  provider-only deployment does not call it.
- **③** because Hydra does not know what a tenant is either.
- **④ is not sign-in.** It is the ordinary reading login.md describes — a
  product app anchors a row and reads names when there is a screen to draw.

**roster is in the flow once, at sign-in, and beside it afterwards — never in
the per-request path.** No session check and no token check reaches it, which is
the property the request was actually after, had without roster signing
anything. And the caller list is unchanged by any of it — the Login App, the
account app, and roster's own two pages — which is the sign it is the right
shape.

The Console (`ts/console/`) runs on both planes. Operators open the admin
listener and tenant members open their tenant's host. Each listener issues
its own session cookie. What no customer's browser does is ask roster on the
way to a product's page.

roster ships those callers, and none of them moves the line. The account app
(`account/`, `roster account serve`) is a login app: a separate process holding
one deployment key narrowed per request to the holder each tenant nominated for
it (#76), or one tenant key per tenant it fronts, doing the OIDC exchange with
the providers an operator wrote down as `Connection` rows, minting the delegation through
`Vouch.Accept`/`Delegate`, and handing the page's calls on to roster as the
person. It is a consumer -- it reaches roster only over the wire -- and
`examples/sso` stays beside it, for a reason that is not its size: the account
app fronts **many** operators, resolved by host, so a single-tenant consumer is
a path nothing else in this repository walks. That is the ordinary shape -- one
app, one organisation, its own provider, its own answer about a stranger -- and
`examples/sso` is the only thing that keeps it honest.

Worth knowing: this does not remove each app's own session. A browser has
nowhere safe to keep a token, so a product app exchanges what Hydra gave it for
an opaque cookie of its own. `payday/auth/authsession` is that, and the only
thing it asks the app for is a `Verify` — which with roster behind it is one
call.

### Two things called a login app

The diagram above says **Login App** and the paragraph above says *login app*,
and they are not the same box. The difference is one hop at the end, and it is
the hop that decides whether you need Hydra at all.

| | where the login ends | what roster ships |
| --- | --- | --- |
| a login app | a cookie of its own | `frontdoor`, a package an app imports |
| **Hydra's** Login App | `acceptLoginRequest{subject}` | `login/`, and `roster login serve` |

`frontdoor` is a library and not an example. `account/` imports it and so does
`examples/sso`: `Door.Handler` is the password and second-factor forms,
`Door.Accept` turns a `(provider, subject)` a provider vouched for into a
person and a session, `Door.Acting` makes a request that person, and
`Door.Proxy` hands their calls on. An app that wants its own sign-in has most
of one already.

The Hydra glue is here now, and it is a consumer like the other two: `login/`, a process
that reads a `login_challenge`, draws the form through the same `frontdoor`, and
answers `acceptLoginRequest{subject}` with a `Holder.id`. This document said for
months that writing it was small and that the identity half did not change; both
turned out to be true, and the second is why nothing else moved -- the last hop
is `Door.Who` instead of a cookie, and everything before it is the sign-in every
front door does.

**It moves no line.** roster still signs nothing: the token a product verifies
is Hydra's, and what this app contributes is the one string Hydra has no way to
choose. It is a caller on the list above rather than an exception to it, holds
one credential -- an `rk_` narrowed per request, and an `rt_` is refused at
start -- and reaches roster only over the wire.

What it does take on is a **wire contract with somebody else's product** --
Hydra's admin API (its login, consent, logout and device requests, its
clients, and the sessions it forgets), whose field names break this at run time
if they change. That is the whole of the coupling and it is in one file
(`login/hydra.go`), spoken with `net/http`, so `go.mod` still names no client
of Hydra's.

Which of the two you want is the table below: one relying party, or many.

### A reverse proxy still routes the traffic

A site may delegate browser login to `oauth2-proxy` or opt into
[Door's OIDC client](relying-party.md#browser-sign-in-at-the-door) (#843).
Either way the reverse proxy routes the request and passes the verified
identity to the application. With built-in sign-in Door holds the site's
session, Hydra handles single sign-on and roster checks who the subject is.

The standalone Door process can also [sign a scoped-key request for a
specific upstream](door-assertions.md). This is an explicit responsibility
of that proxy component. Its signing key belongs to the deployment and can
stay in OpenBao. The directory still answers questions about keys and facts
over the same API. Hydra remains the issuer for interactive logins. A Door
assertion can live for at most 30 seconds, goes only to the selected service
and carries no refresh or login grant.

`Door.Proxy` is a different operation. It proxies the account page's own
calls to roster as the person.

A deployment with several services can also keep all its existing proxies
and point them at Hydra once there is a Login App. The `sub` they pass to
each service is then a `Holder.id`.

The alternative, for a deployment that is not ready for Hydra, is to leave the
flow alone and resolve the identity at the app boundary: `oauth2-proxy` passes
Entra's subject, and the app asks roster once per session who that is. It costs
a lookup in every app rather than one, and until it happens the identifier in
the token is the provider's -- which is the thing that is expensive to undo,
because by then it is in each app's own rows.

### One relying party, or many

Since "after roster says yes" keeps coming up: roster answers whether a secret
is somebody's, and the session belongs to whatever the browser talks to. So the
boundary is not id/pw versus OIDC — it is **one relying party versus many**:

| | needs Hydra? |
| --- | --- |
| one app, its own login | **no.** The app calls `Vouch.Verify`, sets its own cookie, and its `auth.Resolver` reads it back |
| several apps, one sign-in | **yes.** App A's cookie means nothing to app B, and a signed credential with an issuer, a JWKS, expiry and revocation *is* OIDC |

The no-Hydra half is `payday/auth/authsession` — an opaque cookie, a `Session`
row the serving app owns, revocation as a delete — and roster's own consoles run
on it. An opaque session key is worth nothing to a second app **by
construction**; that is not a shortcoming to fix, it is the reason the table
ends in Hydra, and the line at the top of this document is why roster does not
go there instead.

## Second factors

The same line, one factor along.

**roster's.** The secret is a `Credential` row and roster verifies it, because a
secret that leaves the store puts the comparison, the attempt counter and the
lockout in two places that will disagree. Replay is the same argument: a TOTP
step that has been spent must not work twice, and the row is the only place that
can be recorded.

WebAuthn is worth naming separately, because a public key **is not a secret** —
the reason a password hash must not travel does not apply to it. What keeps
verification here anyway is the **signature counter**, which is state that has
to advance exactly once per assertion. So roster verifies, and takes the
relying-party id and the origin as arguments: those are the browser's half and
roster has no browser.

The **challenge** is roster's. It was the third argument, and an argument is
whatever its presenter says: an assertion checked against the challenge written
beside it is good more than once, and a key that reports no counter -- a
passkey kept by a platform never does -- was a second factor again for whoever
had seen one. What makes an assertion good once has to be minted, remembered
and spent, and the continuation is already all three. So what a key signs at a
second step is derived from the attempt it answers, and roster says it with
the attempt.

**Not roster's.** When to ask again, whether to remember a browser, what order
to prompt in, and what `amr`/`acr` gets reported to Hydra. All flow, and flow is
where the browser is.

**But a tenant's word that a password is no way in on its own is roster's**
(`config.second_factor`), as `password` and `routed_only` are, and for their
reason: every door gates on `ok`, and a rule a door kept would be kept by that
door alone. Held in a Login App, it left the account page -- where a password
is changed and an account at a provider linked -- a door a password opens. So
where a tenant says it, an attempt a password began is not `ok` until a second
factor is proved beside it -- or a recovery code, where the tenant lets its
people keep them, which stands where theirs would
([login.md](login.md#recovery-codes)) -- and somebody who has none sets an
authenticator app up as a step of that attempt
([login.md](login.md#a-tenant-that-asks-for-a-second-factor)).

roster answers **what factors somebody has**, which is a fact about a person and
therefore the kind of thing this app is for. Beyond that tenant's word, it does
not answer whether one was enough -- but for one more word of the tenant's:
**what finishes a recovery link** (`config.recovery_link`), for somebody who
owes a second proof. A link stands where the password would, and one proof of
a kind the tenant lists finishes it, with nothing listed nothing; for that road
roster answers how many, because the list is the tenant's word on it and every
door gates on `ok` ([usage/ways-in.md](usage/ways-in.md) § *A second factor*).

**And one thing in between.** *Which browser* is mid-sign-in is the app's — it
is a cookie, and cookies are the app's. But *what has been proven so far about
this person* is roster's: an app showing a second form should not have to
remember who passed the first, since remembering it is the one part of the
process an app developer was trying not to have. So `Vouch` answers with an
opaque, short-lived `continuation` that only roster can resolve, and the app
passes it back. roster still never sees a browser.

Where that stops, in one line:

> roster answers **what has been satisfied, what this person has, and what it
> is waiting for.** It does not answer **how many are needed, which one to
> offer, or what to call them.**

So "step 2 of 2" is not something roster says — how many are enough is
sufficiency, and sufficiency was left to the caller, but for the one answer a
tenant's `second_factor` gives above. Kratos' flows carry the UI as
well, and that is why the shape of a Kratos login form belongs to Kratos.

## Authorization: what roster does

Three things, and they are chosen to be the ones an employee directory actually
needs.

**1. The tenant wall.** Every row belongs to a tenant and no read a caller
reaches crosses one. This is payday's and is not configurable — there is no rule
anybody can write that turns it off.

What it needs instead is wiring. The wall is a predicate on a server instance,
and roster deliberately runs one it was never installed on, for the work that
cannot be done from inside a tenant. Which of the two a hand-written service
reads is an ordinary line: `Vouch.Link` read the unwalled one and could mint a
spendable way into another organisation.

**2. Roles bound at a scope.** A `Role` is a list of RPCs. A `Binding` grants it
to a `Holder` or a `Group`, either across the tenant or within one `Site`. This
is Kubernetes' shape: `Site` is a namespace, a role with no site is a
`ClusterRole`, a binding with one is a `RoleBinding`.

**3. Built-in rules about roster's own entities.** "The administrator of a team
manages its members" is not configuration — it is true of every deployment there
will be, so it is roster's rule, in roster's layer, tested once. A configurable
invariant is one that every deployment configures identically until one of them
gets it wrong.

That is the whole of it. Union only, no deny rules, no conditions, no
inheritance.

## Where roster stops, exactly

The line is **transitivity**. roster answers questions of the form:

    does this subject hold a role that allows this method, here?

One lookup, a union, an answer. What it cannot answer, and will not grow to:

- **Permissions inherited through a graph.** "Alice may edit this document
  because it is in a folder owned by a team she is in." Every hop is a join, the
  hops are not known in advance, and the answer depends on the shape of data
  roster does not hold.
- **Permissions computed from other permissions.** `viewer = editor +
  parent.viewer` — a rewrite rule, evaluated recursively.
- **Permissions on arbitrary objects.** roster knows about people, teams, sites
  and its own rows. A product's documents, repositories and machines are the
  product's, and roster has no name for them.

**That is Zanzibar**, and it is solved: SpiceDB and OpenFGA are the open
implementations. They exist because of exactly those three things — relation
rewrites, graph traversal, and doing it consistently at a scale where the
consistency needs its own protocol.

So the rule is short:

> If the question needs a **graph**, it is not roster's. If it needs a **list**,
> it is.

A deployment that reaches the line runs an authorization service beside roster
and feeds it roster's memberships. That is the intended shape, not a defeat:
roster is where the memberships are true, and a relationship engine is where
they are traversed.

## What we deliberately do not have, and what it would take

| | why not | what it would cost |
| --- | --- | --- |
| deny rules | order stops mattering without them, and a precedence table is a thing nobody holds in their head | a decision about precedence, forever |
| `resourceNames` | `gate.Policy` cannot see what a call is **about**; only who is asking. So object rules are layers, and a declarative form needs a seam payday does not have | a payday change |
| nested groups | one join becomes a traversal, which is the line above | see Zanzibar |
| conditions / ABAC | "during working hours", "from this network" — an expression language, and then a debugger for it | a language |

Escalation prevention **is** here, and used to be the last row of that table.
`server/core/escalate.go` holds two rules, and it took three goes to state
either of them widely enough.

**Nobody hands out what they do not hold.** Which applies to every write that
changes what the gate will answer for somebody, and not only to the writes that
name a role: `Role.Add` and `Patch`, `Binding.Add`, `TeamMembership.Add` and
`Patch`, `GroupMembership.Add`, and the methods on an API key. The last two name
no role and hand over as much as one. Beside it sits the schema's own rule that
a role scoped to a site is bound only in that site.

**And nobody writes a way into an account wider than their own.** A password,
a second factor, an account at a provider, a mailbox a recovery link goes to,
or a key that acts as them -- all of them are ways to be that person, and all of
them are refused unless that person's permissions are a subset of the writer's.

The two rules read *held* differently, on purpose. What may be handed out is
what somebody holds through a binding; what counts as theirs for the second rule
is everything they hold by any path, a group and a team included. Missing a path
in the first refuses a grant somebody could have made, which is a conversation.
Missing one in the second is an administrator that reads as holding nothing, and
anybody who may reset a password can become them.

[usage/permissions.md](usage/permissions.md) has both rules as an operator meets
them, and `server/core/escalate.go` is the code.

## Two planes, one schema

roster runs twice in one process — a data plane holding customers, their people
and the apps acting in their tenants, a control plane holding the roster
operators and the rows that own the deployment's keys. Same schema, different
instance, and a `Holder` means the same thing in both: whoever a request is
from, without saying whether a person or a program is behind it.

That is not a trick. It is what the first sentence of this document implies once
more than one product asks the question: somebody has to say which products may
ask, and the thing that answers "who is this" is the thing that should answer it.

## See also

- [roadmap.md](roadmap.md) — the order it was built in, and what is open
- [login.md](login.md) — what happens when somebody signs in, end to end
