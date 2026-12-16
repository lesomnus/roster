# A portal of workspaces

A portal is a service where somebody signs in once, sees their workspaces,
makes one, and sets how people sign in to it. Each workspace is a tenant of
roster's, and an app -- Loft, say -- serves every workspace from one instance
(shape A of [apps.md](apps.md)). This page is for whoever builds the portal:
the order it does things in, and for each step the method, the key it is
called with and what it is refused. What a method does is said where it is
said already, and linked.

`TestAPortalOfWorkspacesIsBuiltWithOneKey` (`cli/portal_test.go`) walks the
nine steps below, in this order, a subtest each, over the wire, with the
portal's key and nothing else.

## What is roster's and what is the portal's

The mechanism is roster's: a tenant made from a template, an address looked
up across tenants, an app installed, a person invited, each refused where the
rules say. What a business decides is the portal's own, in its own records,
and roster has no field for any of it: who may configure a workspace, which
aliases nobody may have (`login`, `www` and the deployment's own names are
aliases `Provision` writes like any other), how many workspaces one person
makes, what one costs. The portal is asked by a person and answers for them;
roster sees the portal's key. Where a limit is one the portal cannot be
trusted with, the deployment's hook is asked once about each `Provision`,
with the portal's key as the caller ([operating.md](operating.md) § *A hook a
deployment refuses a write by*).

## Set up once, by the operator

Nothing here is the portal's to do; the operator does it at the box, before
the portal starts.

- **The portal's own tenant**, `@portal`, with a name the Login App fronts and
  a connection its people sign in through -- the deployment's Google, say,
  with `enrol: enrolling` so that anybody Google vouches for is somebody
  there. The portal is a relying party of the deployment's issuer for this
  tenant, the *itself* shape of [relying-party.md](relying-party.md).
- **The documents** of every app a workspace may have, under `apps:` -- the
  portal's own among them, since the portal is an app installed in each
  workspace -- and **a template** that names the ones every workspace starts
  with ([usage/customers.md](usage/customers.md) § *One made by a portal*):

  ```yaml
  apps: [/etc/roster/apps/portal.yaml, /etc/roster/apps/loft.yaml, /etc/roster/apps/board.yaml]
  tenant:
    templates:
      workspace:
        hosts: ["{alias}.loft.example"]
        connections:
          - { name: google, issuer: https://accounts.google.com, client_id: …, secret_ref: env:GOOGLE_CLIENT_SECRET }
        config: { password: false, enrol: invited, front_door: https://account.loft.example }
        apps: [portal, loft]
  ```

  `google` there is one client the operator registered once, shared by
  every workspace made from the template: its callback names each
  workspace's alias, and Google's console refuses a wildcard in a redirect
  URI, so each workspace's is added to that client by hand. A template's
  shared connection suits a provider whose registration the deployment can
  add to as workspaces are made; the road for a customer's own Google is
  the customer's own client, added in step 5 ([operating.md](operating.md)
  § *Google*).

  Each is installed in a workspace as its document says, in the write that
  makes it, with the workspace's `admin` administering the ones that serve
  methods of their own ([apps.md](apps.md) § *Installing one*). The portal's
  document lists what the portal calls there (`allow`, step 5) and serves
  nothing, so nobody administers it.
- **The portal's key**, one deployment key on the control-plane holder
  `portal`, whose list is the three methods it calls as itself:

  ```sh
  roster control key add --allow /roster.TenantService/Provision,/roster.FrontService/WhoseAddress,/roster.TenantService/Install portal
  ```

  It lists nothing it calls in a workspace. Narrowed to one, a key is answered
  as the holder that workspace nominated for it, with that holder's bindings,
  and its own list is not consulted ([apps.md](apps.md) § *A -- one instance,
  many tenants*).

## 1. Somebody signs in to the portal

At the portal's own tenant, through the Login App, as any relying party's
person does. The token's `sub` is their `Holder.id` in `@portal`, and their
address is proved there, on the provider's word. That address is what the
portal looks them up by next.

**A portal session does not carry into a workspace.** A session is one
tenant's, and a workspace is another tenant. Entering one is another sign-in,
at the workspace's name, through the Login App reading the tenant from the
redirect ([login.md](login.md) § *What changes when Hydra is in front*); where
the workspace signs people in through the provider they used at the portal,
the provider remembers them, and it is a redirect nobody types at.

## 2. Their workspaces, by an address

`FrontService/WhoseAddress`, with the key as itself: every tenant the address
is on a person's row in, the holder there, and whether it is proved there.
Before they have made one, the answer is `@portal` alone.

**Workspaces are found by an address the portal proved first** -- they signed
in to it through a provider that vouched for it, or by a link to that mailbox.
The answer is a list to sign in from and no evidence of who anybody is:
`proved` is each tenant's own word, and an administrator of any tenant may
write any address onto somebody there. Asked of an address typed into a
search box, it tells whoever typed it every customer that person is in
([usage/wide-grants.md](usage/wide-grants.md) § *`FrontService/WhoseAddress`*).

## 3. A workspace

`TenantService/Provision`, with the key as itself: the template, an alias, a
name, the owner's `sub`, and an identifier of the portal's choosing. The
workspace is made whole in one write -- its connection, its name, its apps
from their documents, and the owner as its `admin`, with their name, their
proved address and their account at the template's provider where it is one
there too ([usage/customers.md](usage/customers.md) § *One made by a
portal*). They sign in at the workspace's name with the same account and are
its administrator.

**What fails half way.** `Provision` is one write, so there is no half of it
to finish. A portal that never heard the answer asks again with the same
identifier and is told `AlreadyExists`, and makes no second workspace; that is
why it sends one. What is not in that write is the portal's own record and the
app's, which are theirs to keep in step.

## 4. Their workspaces, again

`WhoseAddress` of the same address answers both tenants: the portal's, and the
workspace's, with the holder they are there. Which is a workspace is the
portal's record, by the identifier it sent.

## 5. How people sign in to it

The portal narrowed to the workspace -- `roster-at: @acme`, or its name -- is
answered as `@acme/portal`, the holder the template's install made, and may do
there what the portal's document's `allow` gives it and nothing else. **One
document is what the portal may do in a workspace**: its `allow` is what it
sets there. The walk's lists `TenantService/Get` and `Update`,
`ConnectionService/Add`, `HolderService/Add`, `EmailService/Add`,
`HolderService/Invite` and `BindingService/Add`.

**How people sign in differs by workspace, and that is the point.** A
password alone (`config.password`); the deployment's Google from the
template; the company's own IdP, which the portal adds as a connection
(`ConnectionService/Add`) and the settings beside it (`TenantService/Update`,
`config.enrol`). The company's IdP is the portal's to write **whole, its
secret too**: a public client (PKCE, no secret) is a connection with no
secret, and a client with one is sent with the connection's `secret`, which
the connection keeps, sealed under the deployment's key, and `secret_ref` then
says `roster:kept` ([entity.md](entity.md) § *Connection*). The portal does
not read it back -- its document does not name `ConnectionService/Reveal`,
and needs not, since the front doors read it at each sign-in and the portal
signs nobody in there. What stays the deployment's is a **reference** to a
secret of its own (`env:NAME`, which roster's front doors read from their
environment and nothing else): a connection naming one is an operator's or
the box's to write, and the portal narrowed is refused it, on `secret_ref`
([usage/wide-grants.md](usage/wide-grants.md) § *`ConnectionService/Add` and
`Update`*).

**What the company registers at its IdP**, which the portal shows them before
they have a client id to type: the callback,
`<login.base>/callback/<the workspace's alias>/<the connection's name>`, and
the account app's beside it, `<account.base>/callback/…` with the same two
names, where the workspace's front door is the account app. The portal writes
it out itself: `login.base` is the operator's and the two names are the
portal's own choosing -- the alias it provisioned the workspace with, and the
name it will add the connection by. An alias changed later
(`TenantService/Update`) changes the callback with it: from then on the front
doors send the new one, which the IdP refuses until it is registered there too,
so a portal that lets a workspace rename itself shows the new callback to
register first. The people are not lost by it: an account at a provider is
kept by the connection's name and the tenant, not the alias.

**What it cannot do with less than everything**: make an administrator, or
invite somebody who is one, since nobody hands out what they do not hold. The
portal's `BindingService/Add` of `everything` is refused, *you do not hold
"/roster.\*/\*" here*. A second administrator is made by the first, at
roster's user console at the workspace's name ([operating.md](operating.md)
§ *The user console*) -- or the portal's document lists `/roster.*/*`, and
then the portal is every workspace's administrator, its key every customer's
administrator wherever it is nominated, which is the grant
[usage/wide-grants.md](usage/wide-grants.md) § *A pattern* is about.

A tenant that never had the portal installed answers its narrowed key as
nobody, `Unauthenticated`.

## 6. People, invited

The portal narrowed adds somebody with the address they were entered under
(`HolderService/Add`, `EmailService/Add`) and invites them
(`HolderService/Invite`). The link is answered to the portal, which delivers
it in its own words, as `<front_door>/invited?at=<tenant id>&token=<token>`;
roster mails none ([usage/ways-in.md](usage/ways-in.md) § *An invitation*).
The account app at the workspace's front door spends it, and they connect an
account there -- at the company's IdP, say, whose address need not be the one
entered, since an account is linked by its subject. The link is dead once
they have a way in. Somebody who holds more than the portal -- an
administrator the first made -- is not the portal's to invite.

## 7. A second app

`TenantService/Install`, with the key as itself: the app by the name its
document declares, the workspace, and who administers it there. Asked again,
it writes nothing ([apps.md](apps.md) § *Installing one*).

**An app brings its workspaces up** to its newest release itself, at its own
start -- `NominationService/List` and `Install`, with its own key -- and the
portal does not. The portal installs an app the workspace has not got.

## 8. A workspace that ends the portal

The workspace's administrator ends the portal there: its nomination erased,
from the user console's *apps* tab. From then on the portal narrowed to it is
nobody, and its `Install` of itself there is refused, *this tenant ended it*:
a key does not put back what a tenant took away. An operator does, with
`roster app install`.

## 9. Somebody with no account to bring

Somebody who signed in to the portal through a provider the template has none
of -- GitHub, or another company's IdP -- has no account that goes with them.
`Provision` makes their workspace all the same, and answers beside it an
invitation for its `admin`, which the portal delivers. The account app's door
spends it at that workspace and no other.

## A workspace that ends

Closing and destroying are there already ([usage/customers.md](usage/customers.md)
§ *A customer leaving*). **Closing** is `TenantService/Close`, held across the
tenant: the portal closes a workspace where its document lists it, narrowed,
and once it is closed nobody of it gets in, the portal's holder among them.
So **restoring** is not the portal's narrowed: it is an operator's, at
`admin.addr` or with `roster restore`, or a key's as itself whose list names
`Restore` -- and a key as itself is every tenant's, so the walk's key lists
neither (`TestAPortalClosesAWorkspaceAndDoesNotRestoreItNarrowed`).
**Destroying** is no method on the wire: the grace runs out, or `roster forget`
at the box.
