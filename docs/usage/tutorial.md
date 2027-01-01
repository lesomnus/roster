# Tutorial

One deployment, from nothing to a person signing in and a service calling. About
half an hour, all at a terminal, SQLite only — no Docker, no browser.

Every command and every answer here was run against the shipped `roster.yaml`.
Identifiers and secrets will differ; nothing else should.

## 0. What you are building

A deployment that serves one customer, **newco**:

- `admin` — you, the operator. Runs the deployment. Lives in the control plane.
- `newco/admin` — newco's administrator. Everything, inside newco.
- `newco/alice` — somebody who works there. A password and a laptop key.
- `portal` — your login app. A service of yours, not of newco's.

## 1. Two databases and a server

```sh
cd $(mktemp -d)
cp /path/to/roster.yaml .
roster init
```

```
control plane
  holder admin is 01a0332f-d4d6-8334-a802-98a7402c0dd8
  bound to role "everything" = /roster.*/* -- every RPC roster serves, now and after an upgrade
  password  on standard output, alone

sign in to the admin console as admin. that password is shown once and is not stored -- write it down now.
EQwFb5X74bcKhtm9LbQ1erW23bOXNxxmP672FfKGvkY

there are no customers yet, which is the right state to start in.
the admin console makes the first one -- a tenant, somebody in it, and the
role that lets them administer it. see docs/operating.md.
```

The password is the one line on standard output, and the rest is on standard
error.

Two files appeared beside you: `roster.db` and `roster-control.db`. A key must
not live in the tables it protects, so who may call this deployment is a
different database from who its customers are.

Leave a server running in another terminal:

```sh
roster serve
```

## 2. A customer

Every command from here that reads the database directly says who is at the
shell -- `--as admin`, the operator `init` just made. What it shows or writes of
anybody is on the access record under that name, and a command that does not
say is refused before it opens anything ([cli.md](cli.md#locally-say-who-you-are)).

One write, and it stands the whole thing up:

```sh
roster --as admin tenant add @newco '{"name":"Newco Ltd"}'
```

The tenant, `@newco/admin` in it, a role called `everything` that holds
`/roster.*/*`, and the binding between them. A customer is never made without
somebody who can administer it, because the state where one exists and nobody
can do anything in it is only finishable by an operator reaching inside.

```sh
roster --as admin tenant list -o table
```
```
ALIAS   NAME        AGE
newco   Newco Ltd   4s
```

`@newco/admin` exists and holds everything **inside newco**. Nobody there has
a way to prove who they are yet — that is step 4.

## 3. Somebody who works there

Alice, with a narrower role:

```sh
roster --as admin holder add @newco/alice '{"name":"Alice Nguyen"}'
roster --as admin role   add @newco/support \
  '{"methods":["/roster.HolderService/Get","/roster.HolderService/Portrait","/roster.HolderService/Banner","/roster.HolderService/List","/roster.MeService/Get"]}'

echo '{"role":  {"slug":{"alias":"support","tenant":{"alias":"newco"}}},
       "holder":{"slug": {"alias":"alice",   "tenant":{"alias":"newco"}}}}' \
  | roster --as admin binding add -
```

## 4. Ways in

Three credentials, for three different things.

**A password, for Alice at a browser:**

```sh
roster --as admin vouch reset @newco/alice
```
```
TJCWlQLYd7NmXk1sHmfwUn0LZ0Bo7qUJmRTLwPvZgHo
Shown once. Everything they had signed in with stopped working: a reset that left the old sessions alive would not be a reset.
```

The secret is on **stdout** and the sentence on stderr, so
`PW=$(roster --as admin vouch reset @newco/alice)` is the password and nothing else.

**A key for your login app**, which is a service of yours and not of newco's:

```sh
APP=$(roster --as admin control key add \
        --allow '/roster.VouchService/Verify,/roster.MeService/Get' portal)
```

Naming `portal` created it, on the control plane — the deployment's own
database, not newco's, which is what `control` says. `--allow` is required — everything hands out more
than anybody asked for, and nothing mints a key that silently does not work —
unless `--narrowed` says the key is for an app that always names a tenant
([apps.md](../apps.md)).

**A key for Alice's laptop**, which acts *as her*:

```sh
KEY=$(roster --as admin key add --tenant newco --holder alice \
        --name laptop --allow '/roster.MeService/Get')
```

```sh
roster --as admin key list
```
```
01a0332f-d634-87ba-860e-4c5bf8e59fc9	@owner/portal/default	used=never	/roster.VouchService/Verify,/roster.MeService/Get
01a0332f-d64d-8d70-880e-c31ade371232	@newco/alice/laptop	used=never	/roster.MeService/Get
```

Two planes in one listing. `rk_` for your service, `rt_` for a customer's
person, and the prefix follows from which it is rather than from anything you
typed.

## 5. Your login app checks Alice's password

This is the call your front door makes. `curl` stands in for it:

```sh
SEC=$(printf '%s' "${PW}" | base64 -w0)

curl -sS -X POST http://127.0.0.1:8080/roster.VouchService/Verify \
  -H 'content-type: application/json' -H 'connect-protocol-version: 1' \
  -H "authorization: Bearer ${APP}" \
  -d "{\"who\":{\"tenant\":{\"alias\":\"newco\"},\"alias\":\"alice\"},\"secret\":\"${SEC}\"}"
```
```json
{"ok":true, "holder":"AaAzL9WPhJmTAjnR775IOg==", "tenant":"AaAzL9UtgPCAAVfY/uAN+Q==",
 "dateUnlocked":null, "satisfied":[], "available":[], "continuation":""}
```

And a wrong one:

```json
{"ok":false, "holder":"", "tenant":"", "dateUnlocked":null, …}
```

`ok:false` and not an error — the request was fine, the answer is no. There is
no session, no token and no cookie in that response, and there will not be:
**roster never issues anything a third party verifies**
([position.md](../position.md#the-line-in-one-sentence)). What your app does with
`ok:true` is your app's.

`connect-protocol-version: 1` is required by the transcoder; leave it off and
you get a 404 that looks like a wrong path.

## 6. Alice's own key

```sh
curl -sS -X POST http://127.0.0.1:8080/roster.MeService/Get \
  -H 'content-type: application/json' -H 'connect-protocol-version: 1' \
  -H "authorization: Bearer ${KEY}" -d '{}'
```
```json
{"id":"AaAzL9WPhJmTAjnR775IOg==", "tenant":"AaAzL9UtgPCAAVfY/uAN+Q==",
 "alias":"alice", "name":"Alice Nguyen",
 "methods":["/roster.MeService/Get"],
 "credentials":[{"kind":"password", …}],
 "keys":[{"alias":"laptop", "methods":["/roster.MeService/Get"], "dateUsed":"2026-08-24T09:53:19Z", …}], …}
```

Two things to notice.

**It answered as Alice**, not as the key. An `rt_` resolves to its holder, so a
call made with it is made as them — behind the wall, in their tenant.

**`methods` is the key's, not Alice's.** Her role has three; this key was minted
with one. A key is never wider than the person it hangs off and can be much
narrower:

```sh
curl -sS -X POST http://127.0.0.1:8080/roster.HolderService/List \
  -H 'content-type: application/json' -H 'connect-protocol-version: 1' \
  -H "authorization: Bearer ${KEY}" -d '{}'
```
```json
{"code":"permission_denied","message":"/roster.HolderService/List: this credential is not for that"}
```

Alice may call it. Her laptop may not.

## 7. Which customer is this request for?

If your product resolves a customer by hostname:

```sh
roster --as admin host add '{"tenant":{"alias":"newco"},"name":"newco.example.com"}'

FD=$(roster --as admin control key add \
       --allow '/roster.FrontService/WhoseHost,/roster.VouchService/Verify' frontdoor)

curl -sS -X POST http://127.0.0.1:8080/roster.FrontService/WhoseHost \
  -H 'content-type: application/json' -H 'connect-protocol-version: 1' \
  -H "authorization: Bearer ${FD}" -d '{"host":"newco.example.com"}'
```
```json
{"tenant":"AaAzL9UtgPCAAVfY/uAN+Q=="}
```

A tenant identifier and nothing else, which is what makes it safe to ask before
anybody has authenticated. A name nobody claimed is `not_found`. The identifier
is what `VouchService.Verify` takes as it is, `"who":{"tenant":{"id":…}}`, as a
tenant's alias is `{"alias":…}`.

Note the portal's key could not make that call — it was minted with two methods
and this is a third. That refusal is the system working, and it is what a role
is for.

## 8. Stopping something

```sh
roster --as admin key revoke 01a0332f-d64d-8d70-880e-c31ade371232
```

The next call carrying that key finds nothing. No window, nothing to expire, and
the trail keeps what it was. It works on either plane, and an identifier on
neither is a refusal rather than a shrug.

```sh
roster --as admin vouch unlock @newco/alice     # too many wrong answers closed it (ten, unless vouch.lockout says)
```

## What you have

```
control plane          data plane
  owner/admin            newco
  owner/portal             admin   → everything
  owner/frontdoor          alice   → support, a password, a laptop key
```

Nothing here needed a browser. The admin console does the same acts for an operator
who has no shell, over `admin.http`, through the rules rather than around them —
see [`../operating.md`](../operating.md) § the admin console.

## Where to go next

| | |
| --- | --- |
| more about roles, sites, groups, teams | [permissions.md](permissions.md) |
| SSO instead of passwords | [ways-in.md](ways-in.md) § an account somewhere else, then [`../login.md`](../login.md) |
| what all thirty-five entities are | [`../entity.md`](../entity.md) |
| running this for real | [`../operating.md`](../operating.md) |
