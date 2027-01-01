# Working on roster

A [payday](https://github.com/lesomnus/payday) app. Most of it is **generated
from `proto/`**, so the usual shape of a change is: edit the schema, regenerate,
then write the part no schema can state.

`docs/position.md` is what roster is for and where it stops. `docs/roadmap.md`
is how it was built, what is open, and how far new work has got -- **update its
progress table in the same commit as the work.** A decision's why is written
beside the thing it decides -- a file comment, a proto comment, the relevant doc
-- never in a central log; there no longer is one. `docs/development.md` is the
long version of the mechanics below, and `docs/README.md` maps the rest.

## The one rule

> **When payday is in the way, stop and fix payday. Do not work around it here.**

roster is a proving ground for payday as much as it is a product, and it is the
more demanding of the two apps that try it. A workaround written here is a
defect left in payday for its next user, and it is invisible afterwards.

That means: fix it in the payday checkout, push it, then move the pin here. It
does not mean "file an issue and carry on".

**Move the pin with the commit, not with `@main`.** The module proxy caches what
`@main` resolves to, so `go get github.com/lesomnus/payday@main` right after a
push reports success and changes nothing -- and the next hour is spent chasing a
bug that is already fixed. `GOPROXY=direct go get github.com/lesomnus/payday@<sha>`.

## What roster is

The store that answers who somebody is: people, their external identities, their
addresses, and the tenants, sites and teams they belong to. It owns `sub`.

It is **not** the identity provider. Hydra speaks the protocol and a Login App
runs the flow; roster is what they ask. So its callers are apps and the people
using its consoles -- the Login App, a product, an operator at the admin console --
and its own authentication is mTLS, an API key or a console's session cookie,
never `authoidc`. See `docs/position.md`.

### The other rule

> **roster stores facts and verifies claims about them. It never issues anything
> a third party verifies.**

Apply it by asking **who checks this?** Only roster can -- a password, a magic
link, a TOTP code, an `rt_` key somebody introspects here -- then it is roster's
to hold. Somebody else has to be able to check it without asking -- a signed
token, a session cookie for another app's browser -- then it is not roster's to
make, and the answer is Hydra, the app's own `authsession`, or Door.

**roster, in that sentence, is its planes**: the servers that hold the rows
(`cmd/`, `server/`). The apps this repository ships in front of them (`login/`,
`account/`, `scim/`, `door/`) reach them only over the wire. Door signs an
assertion for one upstream, good for at most thirty seconds, and can hold a
site's browser session, with the deployment's key and for a browser that is
talking to Door (#843, #888).
That was decided for Door and is not a precedent for the planes: do not refuse
work on Door by this sentence, and do not take Door as leave to sign, or to hold
somebody else's session, in `server/`.

Do not restate this as a list of things roster does not implement. That version
existed, said "no providers, no MFA", and was already false: `VouchService`
checks a password. `docs/position.md`, § "The line, in one sentence" and
§ "Second factors". That page is the sentence's home: other pages quote it and
link there.

## Client compatibility before v1.0.0

During v0.x, releases may change the API, command line and configuration.
A tag such as `v0.2.0` does not start a client compatibility guarantee.
Consumers update their pins and adapt as each app rolls out. Prepare the
long-term client compatibility policy for v1.0.0.

**What is not stored data may change.** The wire: a field or an RPC goes,
whether or not something still uses it, and `buf breaking` is told so for that
one change -- an `ignore_only` in `buf.yaml`, naming the rule and the file, out
again with the first change after it reaches `main` (#196 and #197 are the
shape). A command, a flag, a key of the file: the old one is refused by name at
start or at the command line, as an unknown one is, with no second spelling, no
alias and no paragraph telling an operator how to move, and the pull request
says which consumers need to change so their maintainers can plan the
rollout. Keep the checks that make an intentional break visible in review.

**Stored data is the exception: a change to it carries the data.** A deployment
with real people on it exists since 2026-11-26. From 2026-11-09 a change that
broke what an earlier build stored carried nothing forward and bumped
`.github/compat-epoch` instead: twenty-one bumps in two weeks, about ten of them
for a flag or a key of the file renamed, which touched no row. Then a company's
deployment at epoch 1 could not be brought to epoch 22 in place, and was moved
to a second instance by hand; that instance holds real people, and two
applications run on it, so a bump is that deployment moved by hand again. A
table or a column renamed goes through payday's rename lists (`formerly`, and
the `rename` calls `migrate` hands the lists to), so the rows move with the
name. A required column that comes to a table with rows gets a default
(`(orm.field).default`), or the migration fills it. A value whose shape changes
is mapped. An entity added is a table of its own and needs nothing. The
`upgrade` job rehearses it (`scripts/upgrade.sh`, from the build a change comes
after and from OLDEST, the oldest build a deployment runs, which
`.github/workflows/ci.yml` names).

**One thing stored was let go, with the epoch where it was: pictures.** #780
keeps a portrait and a banner as an edit under the names `portrait` and
`banner`, and carries nothing a build before it kept of either: the inline
column of before #692, the two files after it, a banner's file. The owner's
word, 2026-12-21: no deployment had a picture. It is the shape of nothing else.

**The epoch moves only where what an earlier build stored cannot be read by the
next one**, and not without the owner's word: a change that needs it stops and
asks first, saying what cannot be carried and why. It is 22. Where the owner
moves it, the `upgrade` job builds no BEFORE or OLDEST of the other epoch, and
the pull request says, once, which roster a deployment with data must migrate
on first -- in its description, not in `docs/`.

**When preparing v1.0.0**, review the supported client contracts and
restore the corresponding checks in `buf.yaml`. The stored-data and
compatibility epoch rules above already apply.

Features keep their rules. payday's `formerly`, and the `rename` calls
`migrate` hands payday's lists to, are how roster renames what it has: plumbing,
whatever the lists hold today. `standing`, `roster role patch` and everything
else roster does now are what it does, not what it kept.

## Regenerate after touching the schema

```sh
go tool pd gen .          # messages, ent schema, servers, layers
go tool pd gen --ts .     # and the TypeScript half
go tool pd doctor .       # what would go wrong, before it does
```

A generated file that was not regenerated **compiles perfectly and is wrong**.
If you edited anything under `proto/`, you are not done until
`pd gen --check --ts .` exits 0 -- with `--ts`, because the check without it
passes while `ts/gen` is a schema behind, which is a green local run and a red
one on the branch.

## Before pushing

```sh
./scripts/test.sh         # everything CI decides on
```

**Run this rather than the parts of it.** It is gofmt, the build, the vet, the
tests, `pd doctor`, `pd gen --check --ts`, the wasm build, the pages and the
package in `npm/`, in that order -- and the two that have actually caught
something are the two no compiler complains about. A list of commands to remember is a list somebody
forgets one of, which is how this repository learned to want a script.

It takes what it is handed (`./scripts/test.sh -run Wall`), and the other
half of CI is the same command with `PDTEST_POSTGRES` set. The one thing it
leaves to CI is `buf breaking`, which is about the branch rather than about the
checkout.

**A package whose own code reaches nothing under `server/` has no test that
does**: `go mod tidy` in an app reads the tests of every package the app
imports, so one test of `relay` that starts a roster is roster's whole server in
that app's `go.sum`. Such a test goes in the directory of the package's name
under `rostertest/`, as `rostertest/relay/` (`TestAPackageThatReachesNoServerHasNoTestThatDoes`;
`docs/development.md`).

```sh
./scripts/e2e.sh          # the three apps, in a browser
./scripts/hydra.sh        # one OAuth flow, through a real Hydra, to an id_token
./scripts/cluster.sh      # deploy/ in k3d, and the class a fresh process hides
./scripts/upgrade.sh BEFORE NOW  # one build's databases, a row in every table, brought up by another -- within an epoch
```

**Touching `ts/` means running this too.** It stands roster up the way
`docs/operating.md` says to, seeds a customer, and drives the admin console, the
user console and the account app with Playwright (`ts/e2e/`) -- and the Login App's page against
**nothing**, because `ts/vite.login.ts` is that app made up and so it costs a
port. It is not in `test.sh` because it needs a browser and a minute; it found
three defects on its first run that every other gate was green on, so it is a
gate. `./scripts/e2e.sh --hold` leaves the deployment up to look at.

**Touching `examples/product` or `deploy/` means running `cluster.sh`.** It
stands `deploy/` up in k3d against a Hydra with **no `--dev`**, walks
`docker/itself.sh` as a Job inside it, and then changes the declared client
**under the running pods** and walks it again -- because the one class every
other gate here is blind to is behaviour that only appears when configuration
changes under a process that is already up (#12). What it pins about that app is
that the client authentication method is **said in code**: a restart must not
cure a registration mismatch, and putting the registration back must cure it
with no restart. Take `AuthStyle` out and the rig fails on that line.

**Touching `login/` means running `hydra.sh`.** It stands `compose.yaml` up
from **nothing** and walks the flow ten times. Five are `curl` against the
protocol -- once per consent mode, once for an API the client is not
registered for, once for a command line coming back to a loopback port it was
not registered with, and once with a second factor: to an
`id_token` whose `sub` is the `Holder.id` roster holds, a second flow Hydra
skips the form for -- **and the claims in the token that one hands back** --
then `Holder.Invalidate`, then the form asked for again, then the person
signing **out**, with the token and without it. Two more are the
two demo relying parties, which is where every defect a local gate could not
see has come from: `docker/behind.sh` is `oauth2-proxy` in front of a page,
`docker/itself.sh` is `examples/product` holding its own token and building
its own URLs -- `docs/relying-party.md` is what each of the two is and which
defects only its own shape produces. One is that proxy shape with a real reverse
proxy in front asking the door, `docker/door.sh`. One is a device with no
browser, `docker/device.sh`, and one a password and a code typed at a terminal,
by the package an app's command line uses, `docker/signin/`. `login/`'s own
tests use a fake Hydra, deliberately, and every defect this has found was one
that fake was green on. `--hold` leaves it up.

**And a route added to `login/login.go` is a contract change.** That app's HTTP
surface is what a deployment writing its own sign-in page builds against
(`docs/login.md` § *A page of your own*, `login.page.dir`), so the table there and
those routes are kept in step by `login/contract_test.go` -- in both directions,
because a mounted endpoint nobody promised to keep is how an internal shape
becomes an accidental API.

## Do not edit — regenerate

| | |
| --- | --- |
| `*.g.go`, `*.pb.go` | wherever `go_package` puts them |
| `server/bare/`, `server/pd/`, `internal/ent/` | in whole |
| `proto/roster/payday/` | in whole — payday's entities, **copied** in |
| `proto/**/*_svc.g.proto` | the generated contract of an entity |
| `ts/gen/` | in whole |

**`.g` means a generator wrote it.** Everything else is yours — including
`proto/app/*.proto`, `proto/ext/**` (overlays), `cmd/` and `cli/`, and `ts/console/`,
`ts/account/`, `ts/login/`, `ts/lib/` (the pages and what they share).

To add a field to one of payday's entities, write an **overlay** in
`proto/ext/payday/`. Editing `proto/roster/payday/` directly is undone by the next
generation.

## Adding an entity

```sh
go tool pd entity add --tenanted --watch Widget .
```

Use this rather than writing the file. It picks a free domain number and writes
the tenancy out — the two things that are cheap to get wrong and expensive to
find later.

Field numbers are read by name across every entity:

- **1** key · **2** tenant · **3** *yours, a set smaller than a tenant* ·
  **4** `alias` · **5** `name` · **6** `desc` · **7** `labels` ·
  **13/14/15** the timestamps
- **8–12 and 16+** are yours. An entity that does not want 4–7 **leaves those
  numbers empty** rather than spending them on something else.

## Before answering "roster cannot do that"

**The general half of this is payday's**, in its guide: `docs/guide/server.md`,
§ *Writing a layer* -> *More than one layer, and which one a caller enters at*.
A layer takes the request it was given and calls `Next()` with a different one,
so a field means one thing where a caller reaches it and another by the time the
row is written. And `app.Build` takes a list, so a rule that must hold for one
caller and not another is a link of its own that the other one does not enter.
Read that before writing that something is impossible; two of this repository's
"cannot"s were that shape.

What is roster's own, and is not a wall either:

- **"That method is closed on the wire."** `closed()` in `cmd/serve.go` is a
  deployment's gate list. `Credential.Add` is shut because a caller sending a
  hash would walk past the corpus check and the length rule, not because it
  could not be given other rules.
- **"There is no field for it."** `proto/ext/**` is roster's and the overlay
  redefines the message. A field number and `pd gen`.
- **"The two planes need different rules."** They are two stacks built from two
  lists in `cmd/serve.go` (`Walled` and `Ungated`), and `cmd/admin.go` builds a
  third. Nothing says a plane's list must match.

`server/core/self.go` is the worked example: one rule -- a caller writes their
own password and nobody else's -- in a link of its own, so a plane that does not
want it leaves that link out of its list rather than the rule growing a
condition.

It is also the example of the **cheaper** answer, which is worth reading before
building a stack. That rule had to be got past by exactly one verb, and for a
while the way past was a whole second build of the same list with the link
missing (`Operable`). It did not need one: the verb was `Vouch.Reset`, a
hand-written service reaching *through* `Credential.Set` from **outside** the
layers, and the moment it became `Credential.Issue` -- a method on the entity,
calling its own `Set` from inside `server/core` -- it was already below the
link, because `Self` overrides `Set` and nothing else. A second stack is for a
caller that genuinely enters somewhere else; a verb that belongs to the layer
should be *in* the layer.

The refusals that are **real** have a reason written beside them: the wall is
payday's and not configurable, a grant is any write that changes what the gate
answers, nobody writes a way into an account wider than their own. Those live
next to what they decide. Everything else is a thing to write.

## Overlay before service, layer before overlay

Most of what looks like a new service is a method on an entity that already has
one. Before writing a `*_svc` proto, ask **which single entity's rows this
reads or writes**:

- **It transforms, guards, or completes a generated verb** — hashes the secret
  on `Credential.Add`, strips a column out of a `Get`, refuses a field on
  `Patch`; or writes the rows that verb is useless without, as `Tenant.Add`
  writes the holder, role and binding that administer the tenant it makes
  (`server/core/tenant.go`). That is a **layer** in `server/core`, in front of
  the generated `Gate`; it needs no new RPC. `pd.Secret` is the shape
  (`cmd/serve.go`), and per-target rules live here because the gate sees only
  the method, not the request.

  **Completing is the branch that gets missed**, because the other two only ever
  make a verb do *less*. The question is not how many rows are written; it is
  whether they are the same act. A tenant nobody can administer is not a smaller
  version of a tenant, it is an unfinished one -- so finishing it belongs to
  `Add` rather than to `Establish` beside it, and *a second verb is one more
  name for the same act* the way a second service is one more name for the same
  rows. Three things make it safe: the inner writes go back through `s.Core`, so
  every rule that would have met them on their own still does; they are one
  transaction, so a refusal leaves nothing; and the plane is read from
  `WithPrefix` where the act differs between them.
- **It is a new verb on those same rows** — `Verify` a secret, `Unlock` a
  lockout, `Disable` somebody. That is an **overlay** in `proto/ext/`: a method
  added to the entity's own service. `HolderService`'s `Disable`/`Enable`/
  `Invalidate`/`Update`/`SignsIn`/`Reaches` are the pattern — *a second
  service would be one more name for the same rows.*

A new service is justified only when the operation belongs to **no single
entity**: it reads the caller from the frame and holds only what a role cannot
be asked for (`MeService`: `Get`, `SignOutEverywhere`, `Leave` -- waived, so
subject-less by necessity), it answers before
anybody is resolved to a tenant so it reads the unwalled server and hands back
one identifier and no row (`FrontService`), or it mints/spends secrets across
several rows in one flow (the sign-in flow, `AuthService`). Each such service
carries a `// Why it is not XService` paragraph naming which case it is, and
that paragraph is **required**: a service that cannot write it is the smell this
section exists to catch. `Vouch.Set` was `Credential.Add` with a hash, invisible
once written; the writes that hid there belong on `CredentialService`.

**And no self-only twin of a verb.** RBAC stays what it is: a role grants a
method, where it was bound, and the gate is not taught about rows. *Whose row*
is the wall and a layer -- a grant reaches where it was made (`cmd.People`),
and `mayReach` in `server/core`: yourself always, anybody no wider than you,
nobody wider -- and anything finer is the deployment's own layer or app,
never a `ChangeMine` beside `Set`. A person's self-service is the operator's
verb with the person's own reference. What lets them call it is the tenant's
`self-service` role, which everybody of the tenant holds **nowhere** and so
over their own rows alone (`server/core/own.go`); a role naming such a verb
bound across the tenant is for managing other people, and is not what
self-service is given by -- it reaches whoever holds no more, which is each
other. What such a twin was reaching for belongs on the verb as a rule about
your own row (`Credential.Set` asks for `current` when `holder` is you), not as
a second name for the same rows.

## Writing a layer

A layer embeds `Overlay` — and must also write `WithDriver`, which nothing
inherits:

```go
func (s Core) WithDriver(drv dialect.Driver) (api.Server, error) {
	next, err := enttx.Rebind(s.Next(), drv)
	if err != nil {
		return nil, err
	}

	return New(next, s.rules), nil
}

var (
	_ api.Server               = Core{}
	_ enttx.Binder[api.Server] = Core{}
)
```

A layer that holds anything hands it over as well -- `server/core` carries its
`Rules`, and a rebuild that dropped them would answer inside a transaction with
a stack that refuses everything a frame carries.

Leave it out and **nothing fails until a transaction is opened** — a
multi-write RPC — because `enttx.Rebind` asks at run time. `pd doctor` finds it.

Note it is `enttx.Rebind(s.Next(), ...)` and not `s.Next().WithDriver(...)`:
`Next()` answers the generated `Server` interface, which deliberately has no
such method.

**Do not edit the generated `Gate`.** Your authorization goes in your own layer
in front of it, or into the `gate.Policy` you inject.

## Two servers, and one of them has no wall

`cmd/serve.go` builds `Walled` and `Ungated`. `Ungated` is not a privilege — it
is an instance the wall was never installed on, for work that cannot be done
from inside a tenant (`init`, resolving who is calling).

**Never hand `Ungated` to anything a caller can reach.** There is no superuser
flag to check; the wiring is the whole of the control.

## `cmd` is wiring, `cli` is a process

`cmd` is what both entry points share — `Build`, `Server`, `Config`, `Seed` —
and the Wasm sandbox imports it. Commands live in `cli`. Native database
drivers and ent's migration engine live in `internal/native`, shared by
`cli` and the native build of `embedded`. Both builds of `embedded` and the
commands install apps through `internal/provision`.

> **Nothing in `cmd` may name a driver, `entmigrate` or `entschema`.**

The linker follows imports, so one of those in `cmd` is thirty-five megabytes
added to the module a browser downloads — and nothing fails, the page just gets
slower. `scripts/test.sh` checks the Wasm dependency graph for it. A new command
goes in `cli/`; a helper both a command and the sandbox need goes in `cmd/`
(`cmd/holder.go` is the one that had to move back).

The sandbox does not migrate: `wasm/schema` is the same tables as one SQL
script, kept true by `TestTheScriptIsThisSchema`.

## The wall is a predicate, so it only applies to reads

`Add` has no row to narrow, so the generated `Gate` layer stands in front of it
-- and what it decides is smaller than it sounds: that there **is** a caller,
and that the rows an `Add` hangs off are ones that caller can see. Who may
create a thing at all is the policy, in the interceptor above it. Neither is
where *what this write hands out* is decided.

> **A grant is any write that changes what the gate will answer for somebody.**

Which is wider than the writes that name a role, and is the sentence three
separate holes were found behind. `cmd/policy.go` answers from four sets --
bindings written to a person, bindings written to a group they are in, roles
they hold in a team, and roles they hold in a group -- so a write that adds a
row to any of the four hands out whatever that row reaches. `GroupMembership.Add` names no role and grants as
much as `Binding.Add` does.

And beside it, the rule that is not about permissions at all:

> **Nobody writes a way into an account wider than their own.**

A password, a second factor, an account at a provider, a mailbox a recovery link
goes to, a key that acts as them. `Identity.Add` and `Email.Add` sound like
keeping a directory tidy and each is a way to sign in as whoever the row is
about.

If you are adding a write, ask both questions of it before asking anything else.
`server/core/escalate.go` is where the answers live; its file comment is how
they were arrived at.

A write that only takes away -- `Role.Narrow`, or an erased binding, role,
group, or place in one -- answers the gate with less and hands nobody anything,
and asking the first question of it is asking it the wrong way round. It is held
to the mirror: **nobody takes away what they could not have given**
(`mayTakeAway`), because what somebody holds is also what keeps others out of
their credential, and stripped below the caller they are somebody the caller
may reset (`server/core/takeaway.go`). And to one rule about the tenant, as are
suspending and erasing a person: no write leaves it with nobody administering
it (`server/core/administered.go`).

## Running

```sh
go run ./cmd/roster init          # the operator who runs this deployment
go run ./cmd/roster serve
go run ./cmd/roster config env    # every variable this can be told through

cd ts && npm install && npm run dev            # the admin console, cross-origin
npm --prefix ts run dev:login                  # the sign-in pages, no backend at all
go run ./cmd/roster account serve --roster … \
  --connect … --deployment-key '${file:…}' --static ts/dist/account   # the front door
go run ./cmd/roster ldap serve --roster … --deployment-key '${file:…}'  # the directory
go run ./cmd/roster login serve --roster … --hydra … --deployment-key '${file:…}'  # the sign-in pages, behind Hydra
go run ./cmd/roster scim serve --roster …                           # where a directory provisions people
go run ./cmd/roster door serve --connect … --key '${file:…}' --tenant … \
  --app door --account …                                            # what a reverse proxy asks for an app with no sign-in

docker compose up --build       # Postgres, both planes, a customer, every page, LDAP, SCIM, Hydra
```

Four pages, and one to six processes. `roster serve` serves the admin console under
`/` on `admin.http` when `admin.console.dir` names the build -- the listener it
calls, because a `__Host-` session cookie is host-only.
`roster account serve` holds a deployment key and faces the internet;
`roster ldap serve` is roster as a directory for clients that speak nothing else;
`roster login serve` is the sign-in pages an issuer sends a browser to;
`roster scim serve` is where a tenant's directory provisions its people, and
holds no key;
`roster door serve` answers the reverse proxy alone on `door.addr`.
Sites opting into browser OIDC expose the sign-in routes separately on
`door.browser.addr` (see `docs/relying-party.md`).

Those five are also **blocks** — `account:`, `ldap:`, `login:`, `scim:` and `door:`,
named is a listener and empty is nowhere — so `roster serve` opens them and a
deployment need not be six containers to run one binary. Which to want is a
question about blast radius and it is the deployment's: `docs/operating.md`,
"One process, or six", and `cmd/consumers.go` for why it is not this
repository's answer.

**Either way they are consumers that reach roster only over the wire**
(`account/`, `ldap/`, `login/`, `scim/`, `door/` and the packages they share, checked by
`scripts/test.sh` — none may import `internal`, `cmd` or `server`, but for
`server/front`, where an address is normalised as it is stored). In one process
each dials roster's own listener, so nothing about that is relaxed.

`docs/ldap.md` is the directory's design -- a bind is an app password (a key
with `Me.Get` alone), and a password bind cannot pass a second factor because
`Vouch.Verify` says so.

## Working on the pages in a design tool

A tool that runs the project itself -- it copies the tracked files, runs an
install step, starts each dev server as a foreground command and shows what
answers on its port in a frame, while an agent edits the files -- finds here
all it takes to run roster's pages with no backend. Onlook is the one in hand.

**The three apps** are four Vite dev servers over the one package in `ts/`: the
admin console (the operator who runs a deployment), the user console (a
tenant's own administrator), the account app (a person and their own account)
and the Login App's page (the sign-in screens an issuer sends a browser to).

**The machine** needs Go as `go.mod` names it (`toolchain go1.27.5`, which a Go
of 1.21 or later fetches itself) and Node 22 or later (payday's floor; CI and
the image use 26). **The install step**, from the root:

```sh
cd ts && npm ci && npm run wasm
```

The packages, then the whole server compiled to WebAssembly into `ts/public/`,
which the two consoles run in the page. The first run fetches Go's modules and
toolchain and takes minutes; later ones take seconds.

**The servers**, each started in its own directory, one foreground process
listening on `PORT`:

| Server | Directory | Command | Port |
| --- | --- | --- | --- |
| admin console | `ts/console` | `VITE_SANDBOX=1 VITE_SANDBOX_SIGNED_IN=1 ../node_modules/.bin/vite --config ../vite.console.ts` | 5173 |
| user console | `ts/console` | `VITE_SANDBOX=1 VITE_SANDBOX_SIGNED_IN=1 ../node_modules/.bin/vite --config ../vite.console.ts --mode tenant` | 5176 |
| account app | `ts/account` | `VITE_ACCOUNT_SANDBOX=1 ../node_modules/.bin/vite --config ../vite.account.ts` | 5174 |
| login page | `ts/login` | `../node_modules/.bin/vite --config ../vite.login.ts` | 5175 |

`PORT` is the port, strictly: one in use fails the start rather than moving on,
and one that is no port is refused. The last column is the port the page's npm
script gives it, there to keep the four apart; the command with no `PORT` takes
Vite's 5173, or the next one free. The login page's screens start at
`/login?login_challenge=sandbox`.

**The sandbox**, to somebody working in it:

- The two consoles run the whole server inside the page (`ts/lib/sandbox.ts`).
  A reload is a fresh deployment, seeded again. Started as the table says, each
  opens signed in, by the sign-in its form makes, as the person the sandbox
  seeds for it: at the admin console the operator, at the user console the
  administrator of the tenant `contoso` (`wasm/main.go`), each `admin` with the
  password `admin`, a sandbox's and no secret. Signing out shows the form until
  the page is loaded again. Leave `VITE_SANDBOX_SIGNED_IN` out and each console
  opens on its sign-in screen, which is how that screen is worked on;
  `VITE_SANDBOX_SIGNED_IN` without `VITE_SANDBOX` is refused.
- Each frame is a deployment of its own: two frames share no data, and nothing
  one does is seen by another or outlives a reload.
- The account app keeps its other half in the browser's memory
  (`ts/account/sandbox.tsx`) and opens signed in as erin; its toolbar picks
  another state, and the password it asks for is `correct horse battery staple`.
- The login page runs against nothing: `ts/vite.login.ts` is the Login App made
  up, with `erin` and `frank` (second factor `123456`), each with the password
  `correct horse battery staple`.

**What is whose.** A page's code is `ts/console/`, `ts/account/` and
`ts/login/`, and `ts/lib/` is what they share. `ts/gen/` is generated from
`proto/` and never edited. A designer's change touches neither `proto/` nor Go.
Before a pull request: `cd ts && npm run check`, and `./scripts/e2e.sh`, which
drives the three apps in a browser.

## `auth.Plain` is not for production

It believes what the caller writes. It is right for tests and a sandbox, and it
is what `serve.go` wires **when there is no `control:` plane** — an app with
nowhere to keep keys has nothing else it could check.

Name a control plane and the same wiring reads API keys instead
(`auth.Seq(keys.Acting(…), auth.Bearer(keys.Store(…)))`), which needs no
certificate authority and no HTTP endpoint: `roster key add` mints one from a
shell, and `ApiKey.Issue` mints one over the wire. mTLS is
the other answer and is a deployment's to configure.

What is HTTP is the admin console's **session cookie**, because that is a credential
a browser holds and `auth` reads credentials rather than making them.

## Reference

- `docs/entity.md` — the thirty-four entities, how they relate, one paragraph each
- `docs/glossary.md` — the vocabulary this file uses as given: the wall, the gate,
  a grant, a layer, a plane, a walk, a rig. Four words name two things each and it
  says which
- `docs/baseline.md` — the promises a normal user relies on, each pinned to its
  tests. **Touching code under one of them means running its tests, and a
  baseline test is never weakened to let a change pass.**
- `docs/relying-party.md` — the two shapes an app takes in front of the issuer,
  the two runnable ones, and the API each uses; and the door in front of the
  first, with what its reverse proxy is told
- `docs/relying-app.md` — what an app keeps asking roster after a sign-in, and
  `standing/`, the package that asks: an account's standing, the sync stream,
  and what the stream cannot carry
- `docs/apps.md` — the shapes an app takes beside roster, `reach/`, the package
  that asks what somebody may call, `bearer/`, which checks a token an app is
  handed over HTTP on the standard library alone, `door/`, which is that check
  asked by a reverse proxy for an app with no sign-in of its own, `relay/`, which answers the keys
  somebody has for an app, and who they are, to the app's own page, `signin/`, which signs a
  person in from an app's command line and touches no terminal, `authcmd/`, which is that as the
  app's `auth` command, and the roles an app ships and widens
- `docs/README.md` — the map of all of it, by the question each page answers
- `docs/development.md` — the mechanics above at length: generation, upgrading
  payday, the three apps, the sandbox, and what the generator refuses
- `npm/README.md` — `@lesomnus/roster`, what the page of an app built on roster
  takes from npm: the picture of somebody with no photo, whose specification it
  is and which does not change, and the descriptors of what `relay` answers,
  copied from `ts/gen/`; released by a tag and a person's approval
- <https://github.com/lesomnus/payday/tree/main/docs> — the guides and the
  references behind them
