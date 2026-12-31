# Working on roster

The rules are in [CLAUDE.md](../CLAUDE.md) -- what is generated, what is yours,
what to run before pushing. This page is the part that is background rather than
rule: why the packages are arranged as they are, what the generation loop is, and
what the generator refuses.

## Where to start reading

| | |
| --- | --- |
| `cmd/serve.go` | the stack written out -- which layers, in which order, and which server the wall is on. Deliberately not hidden behind a `payday.Serve(cfg)` |
| `proto/app/identity.proto` | an entity. The `(payday.entity)` option at the bottom is where the domain byte, the tenant wall, the `List` and the `Watch` come from |
| `cli/cli.go` | why the commands and the database drivers are a package of their own, in megabytes |
| `server/core/` | every rule no schema can state, each in a file named after it |

## Two names, and the reason for each

The generated messages are Go package `rstr` and proto package `roster`, which is
why the binary lives in `cmd/roster/` rather than beside them.

**`rstr` and not `api`**, because these messages are meant to be imported by
other apps, and `api` is what every payday app calls its own generated package --
a product importing roster's would be aliasing one of the two in every file that
mentions both.

**proto package `roster` and not `app`**, because protobuf's file registry and
payday's `pdid` domains are per **process**: two payday apps link into one binary
only if their proto packages differ. The reference app does, and a product
embedding roster's sign-in flow will.

To put the messages somewhere else, change `option go_package` in
`proto/app/*.proto` and regenerate. Every entity has to say the same one -- an
app is one Go package for everything generated, because the ent schemas of two
packages cannot have an edge between them and the tenant wall is an edge.
`pd gen` refuses the alternative rather than generating an app whose wall has
nothing to stand on.

**And one file in a second proto package, `roster.hook.v1`**: `proto/hook/v1/hook.proto`,
the contract of the service a deployment names to refuse writes, which roster
calls and does not serve. It is versioned apart from the entities, and in the
same Go package as everything generated, since an app is one; so
`proto/app/apikey.proto` says `option (payday.app) = {}`, which tells `pd gen`
that `roster` is the package payday's entities are copied into.

## Generating

```sh
go tool pd gen .          # messages, servers, ent schema, layers
go tool pd gen --ts .     # and the TypeScript half
go tool pd doctor .       # what would go wrong before it does
```

`pd gen --check --ts .` is what CI runs: a generated file that was not
regenerated **compiles perfectly and is wrong**.

`pd gen` also pins the buf dependencies the first time, which is not a
convenience. `buf dep update` compiles the workspace before it writes the lock,
and this app's schema names `Tenant` -- which does not exist until a generation
has copied payday's entities into `proto/roster/payday/`. So there is exactly one
moment it can run: inside `pd gen`, between those two things.

## Upgrading payday

```sh
GOPROXY=direct go get github.com/lesomnus/payday@<sha>
go tool pd gen . && go tool pd gen --ts .
```

By commit and not `@main`: the module proxy caches what `@main` resolves to, so a
`go get` right after a push reports success and changes nothing.

The weekly [Payday compatibility check](../.github/workflows/payday.yml)
also runs on request. It resolves payday's main to a commit and builds the
checked-in packages against it using a temporary module file. This catches
interface changes that would stop an app importing `embedded` or `rostertest`
from compiling (#817). It leaves release builds on the pin.

Passing that check says the code compiles. To start two generated servers in
one process, choose one payday version and regenerate **both** applications
with it. A useful check in the importing app is to start its server alongside
`rostertest.NewExternal` or `rostertest.NewEmbedded`. Roster's own tests run
both in `TestAnAppIsInstalledFromItsDocumentOnBothRosters` and exercise
`Store.Renew` in `TestTheIdleClockIsTheOneColumnThatMoves`.

payday owns some of this app's schema -- `Tenant`, `Holder`, `Audit`, `Outbox`,
and the four the record is kept with (`Access`, `Archived`, `Owed`, `RowSeal`) --
so a field added to one of them there arrives in `internal/ent` here the next
time you generate, and **nothing about that is loud on its own**. It compiles,
the tests pass against a database the tests just created, and the first sign of
trouble is a column that is not there in the one handler that reads it.

Two things refuse rather than trusting anybody to remember:

- **a `pd gen` that did not happen.** `server/pd/pd.g.go` carries the payday it
  came out of, and `pd.NewSink` refuses a binary linking a different one.
- **a migration that did not happen.** `serve` looks at the database before it
  answers anything and refuses one that is not the shape `internal/ent`
  describes, printing the SQL that is missing.

Neither says anything when it cannot -- a `replace`, a workspace, a build with no
version are all somebody developing. While developing, `db.migrate: true` swaps
the second refusal for `ent.Schema.Create`; that is a decision about who may
alter tables, so it should be made on purpose rather than left on. There is no
migrations directory. What a change means for a running deployment is written
beside the change, and a change to what roster stores carries what is stored: a
rename through payday's rename lists, a default for a required column that comes
to a table with rows, a mapping for a value whose shape changes. The
compatibility epoch moves only where what an earlier build stored cannot be read
by the next one, and only on the owner's word, asked before the change is
written ([CLAUDE.md](../CLAUDE.md)).

## Adding an entity

```sh
go tool pd entity add --tenanted --watch Widget .
go tool pd entity list .
```

Rather than writing the file: it picks a domain nothing else has and writes the
tenancy out, which are the two things that are cheap to get wrong and expensive
to find later. CLAUDE.md has the field-number convention that is read by name
across every entity.

## The pages

```sh
cd ts && npm install
npm run dev              # the admin console, against a running roster
npm run dev:sandbox      # sign in directly with one of four sandbox accounts
npm run dev:user         # the user console, against a running roster
npm run dev:user:sandbox # the same sandbox with the Contoso sign-in form
npm run dev:account:sandbox # the account UI with sample APIs in browser memory
npm run dev:login        # the sign-in pages, with a made-up server behind them
```

The three apps are Console (`ts/console/`), Account (`ts/account/`) and
Login (`ts/login/`). They share `ts/lib/` and the generated client in `ts/gen/`.

The Console has one entry point, `ts/console/main.tsx`, and one production
bundle, `ts/dist/console`. The serving listener chooses the mode at runtime
through `/console-config.json`. In development, Vite serves the same endpoint.
Run `npm run dev:sandbox` and click an account below the sign-in form.
The operator accounts are `admin` (full access) and `viewer` (read-only
directory access). The Contoso and Northwind buttons each sign in as that
tenant’s own `admin`. Sign out to switch accounts. Changes survive the switch
because the same WASM worker stays alive. Reloading resets the sandbox.

The regular form signs in operators by default. The optional
`dev:tenant:sandbox` command uses the Contoso form instead.

Both deployments use the same navigation, resource pages and router.
Operators can pick a tenant. Tenant members connect to their own host,
where the server determines their tenant and the sign-in methods available.

What is worth reading is what is **not** in them: nothing declares which query a
write invalidates, nothing pushes a new row into a list, and nothing joins up the
tenant shown beside a row with the one at the top of the page. That falls out of
the reads going through the framework -- `useQuery` makes the call, so the store
knows which rows were drawn, and everything drawing a changed row re-renders at
once. `ts/lib/store.ts` is the whole of the local store, including the IndexedDB
mirror that makes a reload draw the page it had; leaving out one field turns the
mirror off.

**A store is its caller's.** The server names one for the session the browser
holds -- `AuthService.Which` on a console's listener, `GET /session` at the
account app -- every call the store's queries make says that name
(`payday-identity`), and a call is served only as the session it names, at the
session handler or at `frontdoor.Door.Proxy`. The cookie is every tab's, so
whoever signed in last in any tab is who a page's next call is made as; a page
still holding the store of the person before is refused rather than reading this
person's rows into it. So a page opens its store once somebody is signed in, not
for its lifetime: it asks again who is signed in when a call is refused and lets
go of the store if that is somebody else now, forgets it on a sign-out in any tab,
and deletes every other caller's mirror once its own is open (`ts/lib/caller.ts`).
A sign-out whose forget could not reach this browser's copy is said on the form
it ends at (`stillHere`), since only the person can take it off the browser
then.

`pd gen --ts .` writes `ts/gen/`, including `entities.ts` -- one declaration per
entity, which is what the store is built from: what the ORM's schema says of it,
from `entities.g.ts` beside it, and payday's fields. Nothing there is behaviour, and
nothing is generated per service: `ts/lib/client.ts` turns a descriptor into a
client in one line.

**Nothing imports upward.** A specifier starting with `./` names a file in the
same directory; anything crossing one says `#lib/...` or `#gen/...`. Those are
Node subpath imports, declared in `ts/package.json` and nowhere else -- `tsc`,
`vite build` and the dev server each read that one field, so there is no alias in
any of the three Vite configs to be kept in step with it. And `#` cannot be the
start of an npm package name, so nobody has to work out whether a path is a
dependency.
`ts/imports.mjs` refuses a `../`, and `npm run check` runs it before either
`tsc`. It reads the three apps, `ts/lib/` and `ts/e2e/`; the shape of `ts/gen/`
is the generator's to decide.

React is a **peer** dependency of payday and an optional one. `payday/store` and
`payday/query` know nothing about it; `payday/react` is a few hooks (`useQuery`,
`useCall`, `useRow`, `useWrites`) of `useSyncExternalStore` over them.

### The sandbox

The account page uses `@lesomnus/nox` for Section surfaces, forms, tables and
buttons. Layout lives in `ts/account/style.css`; it does not load
the consoles' global control styles. Shared sign-in and picture behavior accepts
the shared Nox controls used by the other pages as well.
Settings start directly with the profile section, without introductory copy.
Each panel is a Nox `Section` within `SectionLayout`, using its native surface,
padding and content gaps rather than the Card wrapper and shadow.
Settings share a 600px maximum width with the account toolbar. It contains only
the company mark and a labelled sign-out icon; appearance follows the system.
Its padding is 8px and outer radius is 20px. Including the 1px border gives a 9px
button inset, so the button's 11px radius has the same corner centres. The Nox
default button stays transparent until hover. The toolbar floats
16px below the viewport edge as a rounded translucent island, with a blurred
backdrop over the full-width badge scene. Its sticky track ends with the opening,
so the rising settings push the toolbar out rather than leaving it over the forms.
Both use 16px side gutters on narrow
screens. The opening scene has no corner headings, footer copy or action button;
scrolling continues to the settings below it over a fixed scene background.
Nox is not published to npm yet, so `ts/vendor/README.md` records the upstream
commit and the unmodified `npm pack` archive installed by `npm ci`. The Docker
page stage copies that archive before installing dependencies too.

The account opens with `ts/account/badge.tsx`. Its plate, clasp and
necklace are Three.js/WebGL meshes built by `ts/account/badge-model.ts`: a
bevelled extruded plate with a real slot, a flat metal crimp over two overlapping
strap ends, and a
long ribbon with two broad faces and thin edges. The ribbon has a rectangular
cross-section, a woven bump texture, and the existing company mark and name
repeated along both faces. It deforms and twists in three dimensions; it is not
a tube or a stroked SVG path. `ts/lib/badge-ribbon.ts` simulates its centreline
with pinned ends, fixed link lengths, uniform flexural stiffness, air drag and
weak buoyancy acting on the centre of mass. A seeded random stream gives each
mount different, smoothly changing gusts. The strip is 21.30 world units long,
twice the accepted initial length, with the same simulation and mesh resolution.
A heading lasts 14–24 seconds and
transitions with a 4-second response, giving the longer strip time to travel before
turning. Long-span bending stiffness and a single broad torsional mode suppress
small wrinkles without pinning creases at fixed material indices.
A weak, damped torsional spring gradually favours a broad face over an edge-on
fold. It treats both faces equally, so it relaxes lingering twists without
snapping sections over or holding the ribbon rigidly flat. Weaker centre-of-mass
confinement permits a wider drifting range while depth contact is retained.
There are no per-particle rest positions, remembered creases or fixed twist
patterns. A rounded starting curve avoids the old initial cusp. Minimum-twist
cross-section transport, temporal director smoothing and damped torsional motion let
the folds move along the material. There is no scripted fall, upward kick or
repeating wave cycle. Its material
coordinates are fixed too, so the printed marks do not stretch or slide.
This constrains a ribbon centreline rather than simulating a full cloth surface.

The scene builds its lighting environment locally and fetches no model or HDR
assets. The background and WebGL canvas stay fixed in the viewport. Scrolling
raises the badge within that view in world space; only its clamp pulls the free
ribbon, which retains its inertia. The scroll lift is eased and speed-limited
on the same clock as the physics, and reverses on scroll-back. After two viewport
heights the entire loop is above the view, so drawing pauses until scroll-back.
The settings scroll in front of the fixed scene in a separate document layer.
The card itself rises
from below the viewport over 2.4 seconds, using a monotone curve with zero speed
and acceleration at both ends. The initial loose loop hangs below the card;
moving clamp points pull it upward through the physics. A damped momentum pickup
during ascent lets the free ribbon coast upward after the card stops, with no
impulse at the stop and no repeated rise of the card. The motion and simulation
share a bounded clock so slow frames do not make the mount jump ahead of the
cloth. Reduced motion starts in the final pose; the HTML fallback keeps its CSS
entrance. The card gently
rocks forward/back around the portrait. Raycast hover settles the
badge exactly front-facing and still, while the cloth keeps moving; stable hit
bounds prevent hover flicker. Animation pauses outside the viewport and in
background tabs, reduced motion is still, and GPU draws are capped at 30fps
with a rounding tolerance so a 60Hz refresh does not accidentally drop to 20fps.
The default pose is front-facing; pointer coordinates use the viewport centre
with no constant yaw/pitch/roll offset. The card rotates around its portrait,
whose centre is placed at the viewport centre, accounting for the preview bar above
the canvas. Pointer translation follows a radial cubic ease-out: with
`s = min(distance / (0.45 * min(viewportWidth, viewportHeight)), 1)`, its radius
is `0.48 * (1 - (1 - s)^3)` world units. The incremental response falls to zero
at the cutoff and stays capped beyond it. Translation is eased over time,
settles back to centre on hover and is still for reduced motion. Tracking uses
the entire viewport, including the toolbar above the hero. Only the attachment
points move with the card; the free ribbon retains its world-space inertia.
The card is scaled to 84% to give the moving fold more room.
The original physical materials (plastic clearcoat, fabric sheen) and
up-to-1.5x pixel density are retained; there is no total pixel cap. There is no
floor or floor shadow. The crimp flexes slightly with the ribbon's drift, and
both overlapping pinned ends and their short clamped exit tangents follow its
rear plates. There is no hook or split
ring. The ribbon's particles,
velocity history and mesh remain in world space. Only the two attachment points
follow the clasp, interpolated across 120Hz simulation steps, so mouse-driven
turns pull the ribbon through its constraints rather than rotating it as a child
of the badge. Contact over the card's footprint keeps the whole cross-section
behind the card. Free sections are not swept along by an infinite rotating plane.
Adaptive forward/backward length projection handles abrupt attachment changes
without letting transient stretch persist.
A short return section inside the crimp joins the strip into a closed
band. Its fixed length counts toward the same total material length; the mesh is
watertight across both this connection and the texture seam. Position constraints
and velocity constraints are solved separately so length/bend/contact corrections
do not inject artificial spin. Bulk angular drag preserves local bending and
translation inertia; a weak depth envelope keeps the floating band from rolling
edge-on. Idle geometry tests measure the actual band plane for fast rotation and
flips, alongside the length, attachment and closed-surface checks.
The 96-link physical centreline drives a separate display surface: 576 free
curve intervals and 48 intervals through the held return. Smooth fairing blends
in gradually after the clamped necks, then a closed centripetal spline is sampled
by arc length. Length corrections preserve both ends and their endpoint slopes,
so smoothing neither stretches the strip nor breaks its joins. Physical bend
constraints prevent one-link corners; a coherent parallel-transport frame with
unwrapped roll replaces independent per-section orientation choices. This keeps
the broad faces from flipping or pinching on tight turns. The compressed ends
blend smoothly into the full strap width. Geometry tests check both triangles
of each broad-face quad and adjacent surface directions under rapid clasp turns.
The renderer disposes its owned
GPU resources on unmount. The settings and other pages do not load the Three.js
chunk until the scene mounts.

The front is real HTML in `ts/account/badge-front.tsx`, backed by the settings
editor's same holder query. A 1024×1448 CSS surface is projected through the
badge and camera matrices, preserving perspective while it rotates and scrolls.
The physical front plate stays in WebGL; the HTML leaves the slot and crimp
unpainted. The face has a round portrait slightly above centre, the existing name
and alias treatment, a five-digit Nox `CompactNumber` at the lower left, and only
the company mark at the lower right. It has no department or other printed copy.
Prefixed employee IDs retain their stored value; their numeric part is displayed
in five slots (for example `E-1042` becomes `01042`).
Clicking the name or employee number edits it in place with only a background
change, retaining the text's type and position and the alias. There are no field
borders, underlines, hints or action buttons. Enter or blur saves, Escape cancels,
and IME composition does not submit. An eager completion guard prevents a blur
from repeating an Enter save or committing a cancelled draft. Success is announced
only to assistive technology; failures remain visible. Focus and active editing hold the card
front-facing even when the pointer leaves. A one-field save clones the current
profile and retains its other values, with `dateUpdated` for optimistic locking.
Settings inputs track fresh server values until edited locally; unsaved local
fields survive card writes rather than being reset by the shared query update.
The photo area uploads the original file through `Holder.Portray`, using the
same 2 MiB limit as the settings picker; it also offers removal. Native HTML
images can display remote URLs without drawing them into a canvas texture.
Write controls follow Update/Portray permissions. The original Roster profile
stays editable when a directory supplies the displayed values. The preview
names the source of each field.
Offscreen card controls are inert, so tabbing through settings cannot focus a
hidden card. The same face becomes a static usable card if WebGL is unavailable
or its context is lost. The account settings follow the scene in normal document
order.

For account UI work, `npm run dev:account:sandbox` opens the real page at
`http://localhost:5174` with its API responses made up **inside the browser**
(`ts/account/sandbox.tsx`). No roster process, Docker, Wasm build or API server
is needed. The preview bar switches between an account, the sign-in, an empty
account, a second-factor sign-in, a directory-managed account and limited
permissions. It starts signed in as `erin`; the sign-in fixture uses
`erin` / `correct horse battery staple`, and the MFA fixture uses `frank` with
the same password and code `123456`. The preview bar says which to use.

Profile, addresses, passwords, factors, sessions and keys can be changed in
memory. Resetting or reloading restores the fixture, and no store mirror is
written to IndexedDB. Provider round trips and security keys are simulated;
mail endpoints show the sent state without sending mail or delivering a link.
The terminal preview recognises `DEMO-CODE`. This is for drawing and interacting
with the UI, not checking authentication or authorization. Only a development
build with `VITE_ACCOUNT_SANDBOX=1` imports it; ordinary `dev:account` still
uses the real account backend.

`npm run test:account:sandbox` drives this preview with Playwright and no backend.
`./scripts/e2e.sh` includes it alongside the three apps against their own servers.

`npm run dev:sandbox` compiles the server into the page -- `GOOS=js GOARCH=wasm`,
SQLite in a Worker, a message port instead of HTTP/2. A reload is a fresh
deployment. One instance serves a server per listener a deployment would open
-- the control plane, the data plane with no wall that the admin console's
tenants screen reaches at `admin.http`, and the walled one the user console
reaches -- and a page dials each by name on the same socket. Each of the three
refuses what its listener refuses, `Patch` and `Apply` among it, but by its door
named `dev`, which the devtools panel's edits go through and no deployment has.
The cookie cannot work over a message port, so `wasm/sandbox`
remembers who signed in -- a sandbox being a sandbox, and `wasm/main.go` says how
far that goes.

It does not migrate: `wasm/schema` is the same tables as one SQL script, kept
true by `TestTheScriptIsThisSchema`.

An [app that embeds roster](apps.md) has its own entry point. Try
[Album](../examples/embedded/wasm/main.go) from the repository root with
the Go toolchain and payday version pinned in `go.mod`. An app with generated
servers of its own follows [Upgrading payday](#upgrading-payday) first.

```sh
npm ci --prefix ts
./examples/embedded/build.sh
(cd ts && npx playwright install chromium)
E2E_SANDBOX=wasm ./scripts/e2e.sh e2e/embedded.spec.ts
```

The build runs `go tool pd sandbox build` on the consumer and writes the
standalone page to the example's `dist` directory. The browser test builds
another copy and serves it through the preview server. To serve the files
yourself, use HTTPS or localhost, `application/wasm` for the module and the
headers `Cross-Origin-Opener-Policy: same-origin` and
`Cross-Origin-Embedder-Policy: require-corp`. SQLite needs cross-origin
isolation and permission to start a blob worker. In the
[module worker](../examples/embedded/worker.js), load `sqlite3-wasm-go`
and the matching Go runtime before starting the module. The page needs
only those static files. An app still has to keep its own native drivers,
migrations and filesystem dependencies out of the worker.

## The page's package

`npm/` is `@lesomnus/roster`, what the **page** of an app built on roster takes
from npm: the picture of somebody with no photo, and the descriptors of what the
app's own server answers through `relay`. `npm/README.md` is what it is to an
app, with the picture's specification. It is no part of `ts/`, whose pages are
roster's own, and roster's pages do not import it.

```sh
npm ci --prefix npm
npm --prefix npm run check
npm --prefix npm test          # packs it and installs it in an empty project, among the rest
npm --prefix npm run build
```

- **What it exports of the wire is `ts/gen/`'s**, copied before each of the three
  by `npm/scripts/gen.mjs` into a directory git ignores: three services' files
  and whatever they import, followed to the end. So a change of the schema is in
  the package with the `pd gen --ts .` that writes it, and there is no second copy
  to fall behind. The script refuses a file that imports anything but
  `@bufbuild/protobuf`, since an app would have to install that too.
- **The picture does not change.** `npm/src/identicon.vectors.json` is fixed
  identifiers and what each draws; a change that makes one of them draw anything
  else changes the face of everybody in every app that has the package. A new look
  is a new function.

**A release is a tag, and then a person.** `version` in `npm/package.json` is
moved by a pull request; `npm/v<version>` is tagged on `main`;
`.github/workflows/npm.yaml` checks, builds and **stages** it, which nobody can
install; and a person makes it real:

```sh
npm stage list @lesomnus/roster
npm stage approve <stage-id>
```

The workflow holds no token. npm trusts it by the repository, the workflow's file
and the environment it runs in, and that is set up once, by the owner:

1. The repository's environment `npm`, whose deployment policy admits the tags
   `npm/v*` and nothing else.
2. The first version, published by a person from `npm/`
   (`npm publish --access public`): npm registers a trusted publisher only for a
   package that exists. It carries no provenance, since no workflow built it.
3. The trusted publisher, at npmjs.com under the package's settings: repository
   `lesomnus/roster`, workflow `npm.yaml`, environment `npm`. A registration that
   publishes nothing within two days lapses, and is made again.

## A browser cannot speak gRPC

Which is why every listener can have an `http` block beside it:

```yaml
server:
  http:
    addr: ":8080"
    allow_web: true
    origins: ["http://localhost:5173"]
```

What answers there is the **same** server -- the same interceptors, the same
credential, the same wall -- speaking Connect and gRPC-Web. A Connect call is a
POST with a JSON body, so it is also what to reach for from a shell:

```sh
curl -sX POST http://localhost:8080/roster.HolderService/List \
  -H 'Content-Type: application/json' -H 'Connect-Protocol-Version: 1' \
  -H "Authorization: Bearer ${KEY}" -d '{}'
```

Under TLS the same listener carries native gRPC as well, by ALPN.

**The sign-in is not a route.** It was `POST /session` on every listener that had
HTTP, on the reasoning that issuing a credential is HTTP because `auth` reads one
and never makes one. Half true: a cookie is a response header, and `web.Transcode`
hands `set-cookie` metadata to the browser as one -- so the admin console's sign-in is
`AuthService.SignIn`, an RPC like every other call the page makes. It also
removed what the route cost, which was the data plane's port answering an
operator's password with a cookie that opened nothing.

## Where a test that starts a roster goes

In the directory of the package's name under `rostertest/`, as
`rostertest/relay/`, which holds test files alone, where the package is one
whose own code reaches nothing under `server/`: `person`, `reach`, `relay`,
`relying`, `standing`, `tenancy`, `frontdoor` and whatever else an app imports
to call roster. `bearer`'s and `door`'s are in `rostertest/` itself. The
reason is the app's: `go mod tidy` reads the tests of every package it imports
and writes the checksum of every module those tests import, so an app that
imported `relay` and nothing else of roster's had the database drivers and the
migration engine of its server to fetch and list.

A test that asks a stand-in -- a connection that says nothing, a stream the test
writes -- stays beside the package, and it is the one that may use the package's
`export_test.go`: a test in `rostertest/` cannot reach it, and nothing is made
public for one that would like to. A test that wants both is two tests, or asks
what is seen from outside.
`TestAPackageThatReachesNoServerHasNoTestThatDoes` asks `go list` this of every
package here, and names the two that are excepted and why.

## Running the suite with every write asked of a hook

```sh
ROSTERTEST_ADMIT_EVERYTHING=1 go test ./...
```

builds every data plane the suite builds with a policy that lets every write
through, asked about every write a hook could be (`/roster.*/*`), over every
entity payday's admission can be installed for (`cmd.AdmitEverything`). The
suite passes with it as it does without. That is what holds the promise a hook
rests on: payday guards a direct write of an entity it protects, so every write
roster makes beneath its own servers -- a sweep, a session the store writes, a
lock, what `server/forget` destroys -- either goes through them or says it is
the deployment's own (`bare.TrustAdmission`), and a write that does neither
fails here and nowhere else. A test that writes a row past the servers to set
something up says so the same way. The variable is read in a test binary
alone; `go test` of one package takes it too.

## What the generator refuses

Every one of these fails **quietly** when it is left out, which is why none of
them is a convention:

| | what it costs to forget |
| --- | --- |
| `domain:` | identifiers that say nothing about what they name |
| a domain twice | an identifier that lies about what it names |
| tenancy unsaid | every row outside the wall, with nothing failing |
| `watch:` with no version | a stale answer overwriting a fresh one, on the client |
| `watch:` with no `ref` filter | a stream that cannot say which rows it is about |
| an overlay on payday's own field number | `alias` quietly becoming whatever the overlay said |
| a list order not ending in the key | a page that repeats a row or skips one |

And one warning rather than a refusal, because a small table is a real thing: a
list order no index covers. An alias that is not a name is refused at generation
and again at run time.

## See also

- [CLAUDE.md](../CLAUDE.md) -- the rules, and the gates to run before pushing
- [docs/baseline.md](baseline.md) -- the promises, each pinned to its tests
- [docs/roadmap.md](roadmap.md) -- what was built, in order, and what it cost
- payday's [guides](https://github.com/lesomnus/payday/tree/main/docs) -- the
  framework this is written against

### Shared Nox presentation

Console, Account and Login use the pinned Nox package documented in
`ts/vendor/README.md`. `ts/lib/presentation.tsx` provides the theme, labelled
native controls and sign-in adapters. The Console uses `ts/lib/console.tsx`
for navigation and `ts/lib/tenant/` for shared tenant components.

`ts/lib/style.css` arranges the consoles and Login App using Nox theme tokens;
Account keeps its badge and page layout in `ts/account/style.css`. Tables keep
their native semantics and scroll inside narrow screens. Add/edit forms use a
Nox drawer with focus containment, Escape dismissal and focus restoration.

Keep form and section geometry stable when showing temporary feedback. After
a successful edit, let the updated value, row or control show the result
without inserting a separate success message into the layout.
