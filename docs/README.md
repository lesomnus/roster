# roster's documentation

Five questions, and the page that answers each. Every fact is meant to live in
exactly one of them: where two pages touch the same ground, one of them says so
and links.

## 1. Is this the right thing?

[position.md](position.md) -- what roster owns, where it stops, and why the line
is worded as a test (*who checks this?*) rather than as a list of features. Read
this before deciding it cannot do something: two of the "cannot"s in this
repository's history were a layer away.

## 2. Get it running

[../README.md#quick-start](../README.md#quick-start) is `docker compose up` and
five commands from a checkout, which `TestTheQuickStartRunsAsWritten` reads off
the page and types.

[usage/tutorial.md](usage/tutorial.md) is the same ground slowly: an empty
directory, a customer, somebody who signs in, a service that calls. `cmd/tutorial_test.go`
runs it, so the page and the binary cannot disagree.

## 3. Use it

Task-shaped, in this order. Everything here is the CLI, and every command is a
client for exactly the RPC of that name.

| | |
| --- | --- |
| [usage/cli.md](usage/cli.md) | the two modes, how anything is named, what a reference looks like in JSON, and its short form as a string |
| [usage/customers.md](usage/customers.md) | a tenant, the people in it, standing one up |
| [profile-providers.md](profile-providers.md) | shared and personal display profiles, field preferences and synchronization, which is a job somebody has to run: [profile-sync.md](profile-sync.md) |
| [connected-apps.md](connected-apps.md) | review and revoke OAuth client grants at an external issuer |
| [usage/ways-in.md](usage/ways-in.md) | passwords, keys, delegations, provider accounts, second factors -- and stopping one |
| [usage/command-line.md](usage/command-line.md) | an app's command line: the `auth` command to mount, where its server says people sign in, and drawing one of your own; `examples/widget` is one, run |
| [usage/permissions.md](usage/permissions.md) | roles, bindings, groups, sites, teams, and what you may hand out |
| [usage/permissions-by-example.md](usage/permissions-by-example.md) | one company, every way a grant is scoped to a site or an app, each run: what `site` and `app` mean on each row |
| [usage/rules.md](usage/rules.md) | every rule a call is held to, one line each, with the test that holds it -- and what roster leaves to a deployment |
| [usage/wide-grants.md](usage/wide-grants.md) | the grants that hand over more than they read as, each with an example: read before binding a role or minting a key |

## 4. Run it

[operating.md](operating.md) -- which database, the two planes, the listeners, the
admin console and the user console, one process or six, a hook that refuses writes, the audit trail and
its retention, destroying somebody, replicas, TLS.

[usage/file-policy.md](usage/file-policy.md) — deployment-owned roles, groups
and bindings from a read-only file.

[ldap.md](ldap.md) is the directory, for the clients on a network that speak LDAP
and nothing else.

[scim.md](scim.md) is the other direction: a directory provisioning its people
into roster -- Entra, Okta -- and their leaving.

[profile-sync.md](profile-sync.md) is the job an operator schedules so that a
Slack or GitHub profile source shows anything, `roster profile sync`: what it
asks each of them, and what clears what it kept.

[profile-events.md](profile-events.md) is that job listening for Slack's events,
so that a change there is seen between two passes. It is off until it is asked
for.

## 5. Sign people in

[login.md](login.md) -- the path a password takes, what changes when Hydra is in
front, every hop and the call it makes, and the HTTP contract a sign-in page of
your own is written against.

[relying-party.md](relying-party.md) -- the two shapes an app in front takes, with
a runnable example of each, what a reverse proxy that asks roster's door is told,
and which gate can see what.

[door-assertions.md](door-assertions.md) -- the signed identity the door makes for
a scoped key, for an upstream that checks a signature: its configuration, its
keys, and what the upstream has to check.

[apps.md](apps.md) -- what an app's author arrives asking, as **[four
questions](apps.md#four-questions-and-where-each-is-answered)** at the top of the
page: what an app is here, how a call is decided, how an app gives its people
API tokens, and how it reads its people and what each may do -- each answered
in a paragraph, with a link to the section that says the rest. Then the three
shapes a product takes **beside** roster (roster-hosted for many tenants,
roster-hosted for one, self-hosted): which key it holds, how a request says
which tenant it is about, whose name lands in the trail, and `tenancy`, the
one client an app calls roster through in any of them, with what it cannot hide
about the difference. `bearer`, which checks a token an app is handed over HTTP,
for one that does not dial roster; and `door`, which is that check for an app
with no sign-in of its own, run as `roster door serve`, and which can hand an app that
checks a signature an assertion of whose scoped key it was
([door-assertions.md](door-assertions.md)). `relay`, which answers the keys somebody has
for the app, and who they are, to the app's own page. And `embedded`, roster inside an app's own process: its
connection, the deployment's own door and what it is not for, the stream the
app names, and who runs roster's loops there.

[loft.md](loft.md) -- the worked case: Loft, a product on roster, step by step
as it is built -- one self-hosted deployment for one tenant, shape C -- with what
of roster carries each step and what it is on roster today; then the portal
proposed for it, and what of roster it needs, which is there now.

[portal.md](portal.md) -- a portal of workspaces, built on roster with one
deployment key: somebody signs in once, sees their workspaces, makes one and
sets how people sign in to it. What is roster's and what is the portal's, and
each step's method, key and refusals, in the order a test walks them.

[relying-app.md](relying-app.md) -- what an app keeps asking roster about the
people it signed in, and `standing`, the package that does it: an account's
standing held to on every call, the sync stream followed in every process, and
what the stream cannot carry -- whatever was said while the app was not
listening -- asked about again before an app acts; `person`, the third thing
an app keeps asking, who somebody is for a screen, kept ten minutes; and
`relying`, which holds payday's sign-in through roster's issuer -- a page's
session, an API's token -- to the same word.

[../npm/README.md](../npm/README.md) -- `@lesomnus/roster`, what an app's
**page** takes from npm: the picture every app draws of somebody with no photo,
with its specification, and the descriptors of what `relay` answers at the app's
own server.

## Reference

| | |
| --- | --- |
| [entity.md](entity.md) | the thirty-five tables, drawn, with a paragraph each |
| [glossary.md](glossary.md) | the words -- the wall, the gate, a grant, a layer, a plane -- and the four that name two things |
| [baseline.md](baseline.md) | the promises a normal user relies on, each pinned to the tests that hold it |
| [development.md](development.md) | working on roster: generation, upgrading payday, the pages, the sandbox, releasing the package in `npm/` |
| [Security](../SECURITY.md) | private reporting, alert review, coverage checks and credential rotation |
| [roadmap.md](roadmap.md) | how it was built, in order, and what each thing cost to get wrong first |

## Where a *why* lives

Beside the thing it decides -- the proto comment, the layer's file comment, the
`server/core` file named after the rule. There is no central log of decisions and
there deliberately is not one: [roadmap.md](roadmap.md) is the record of what
happened, and the reasoning is next to the code it constrains.
