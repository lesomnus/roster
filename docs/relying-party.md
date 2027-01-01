# A relying party, in two shapes

roster sits **below** an issuer, and the thing the three of them -- roster, Hydra
and the Login App -- exist for is a **product** going round the loop. Each of the
three is checked on its own, and that is not the same check.

So there are two runnable products, because an app takes one of two shapes in
front of an OIDC issuer, and the two fail differently. Neither covers the other
and a real deployment has both in it.

| | `behind` | `itself` |
| --- | --- | --- |
| the app is | **oblivious.** It serves bytes and a proxy holds the session | **the relying party.** It exchanges, verifies, and keeps a session of its own |
| what runs | `quay.io/oauth2-proxy/oauth2-proxy:v7.15.6` in front of a page (`static://200` in compose) | `examples/product`, ours |
| the OAuth client | `behind` | `itself` in compose, `product` in `deploy/` |
| the walk | `docker/behind.sh` | `docker/itself.sh` |
| in a real cluster | `scripts/cluster.sh`, as a Job | `scripts/cluster.sh`, as a Job |
| it proves | the issuer is one a **standard third party** accepts -- not our own code being lenient about our own tokens | the pieces an app written against payday actually uses |

`docs/position.md` § *It does not replace a reverse proxy* is why the first one
is the shape half the internal apps are already in: a deployment with several
services does not replace its proxy, it **changes what the proxy points at**.
`docs/login.md` § *What changes when Hydra is in front* is the same picture from
the issuer's side; this document is it from the product's.

## The files

| | |
| --- | --- |
| `examples/product/product.go` | the whole of the `itself` app, one file |
| `examples/product/product_test.go` | its flow against `internal/idptest`, a fake issuer |
| `docker/itself.sh` | the walk: sign in, read the page, sign out, and be asked for a form again |
| `docker/behind.sh` | the same walk for the proxy shape, plus the two asymmetries only it has |
| `docker/door.sh` | the same page through Traefik with a scoped key and a browser cookie, including [OIDC at the door](#browser-sign-in-at-the-door) |
| `docker/door-oidc.yaml` | the two door replicas, their OIDC clients and the Traefik routes for the HTTPS walk |
| `docker/device.sh` | the third shape: a client with **no browser**, RFC 8628 ([`login.md`](login.md) § *A device with no browser*) |
| `docker/terminal.sh` | a terminal: a **public** client, the code grant back to a loopback port with PKCE and no secret, the device grant, a refresh and its revocation ([`login.md`](login.md) § *What changes when Hydra is in front*, *A command line*) |
| `compose.yaml` | the services, their clients, the reverse proxy's two files, and Hydra's six `URLS_*` |
| `deploy/product.yaml`, `deploy/clients/product.json` | `itself` as a manifest and a declared client |
| `deploy/clients/cli.json` | a terminal's client, declared and shipped |
| `scripts/hydra.sh` | stands compose up and runs ten walks |
| `scripts/cluster.sh` | k3d over `deploy/`, and `itself.sh` as a Job inside it |
| `login/doctor.go` | `roster login doctor`: whether the clients are registered in a way any of this works with |

`internal/idptest` is roster's own: the providers roster signs people in
through, made up, and as an issuer it holds a client to little. The issuer for
an app's tests of its own sign-in is payday's `auth/authoidc/oidctest`, which
holds a relying party to what a real issuer does -- an exact redirect, PKCE for
every client, a code spent once. `examples/product` is not on it yet: it sends
no PKCE and no nonce, which its rewrite on payday's `authoidc.Page` mends
([#711](https://github.com/lesomnus/roster/issues/711)).

## The loop, twice

Four diagrams, and every arrow is an endpoint or an RPC that exists. The Login
App's middle is the same in all four and is compressed here -- the hop-by-hop
version, including the second factor and what each answer settles, is
[`docs/login.md`](login.md) § *Every hop, and the call it makes*.

### Behind a proxy, signing in

```mermaid
sequenceDiagram
  autonumber
  participant B as browser
  participant X as oauth2-proxy
  participant H as Hydra
  participant L as Login App
  participant R as roster

  B->>X: GET /
  X-->>B: 302 → /oauth2/start
  B->>X: GET /oauth2/start
  X-->>B: 302 → /oauth2/auth?client_id=behind
  B->>H: GET /oauth2/auth
  H-->>B: 302 → /login?login_challenge=…

  Note over B,R: the Login App, compressed -- docs/login.md § Every hop
  B->>L: GET /login?login_challenge=…
  L->>H: GET /admin/oauth2/auth/requests/login
  H-->>L: {client, skip, subject, requested_scope}
  L-->>B: the form
  B->>L: GET /flow?login_challenge=…
  L-->>B: {brand, client, scope}
  B->>L: POST /session {alias, password}
  L->>R: roster.VouchService/Delegate
  R-->>L: {verified: {ok}, token: rd_…}
  L-->>B: 204, Set-Cookie: the Login App's session
  B->>L: POST /accept?login_challenge=…
  L->>H: PUT …/requests/login/accept {subject: Holder.id}
  L-->>B: {redirect_to}
  B->>H: the redirect
  H-->>B: 302 → /consent?consent_challenge=…
  B->>L: GET /consent?consent_challenge=…
  L->>H: GET /admin/oauth2/auth/requests/consent
  L->>R: roster.MeService/Get, as the person
  L->>H: PUT …/requests/consent/accept {grant_scope, session}
  L-->>B: 303 → Hydra

  B->>H: the redirect
  H-->>B: 302 → /oauth2/callback?code=…
  B->>X: GET /oauth2/callback?code=…
  X->>H: POST /oauth2/token, secret in the header
  H-->>X: {id_token}
  X-->>B: Set-Cookie: the proxy's session, 302 → /
  B->>X: GET /
  X-->>B: 200, the page behind it
  B->>X: GET /oauth2/userinfo
  X-->>B: {"user": "the sub"}
```

The last two arrows are the half a page draws and the half that was empty in the
cluster: the proxy's own endpoint over the proxy's own cookie, answering `sub`
because `oidc_email_claim` says so.

### Behind a proxy, signing out

```mermaid
sequenceDiagram
  autonumber
  participant B as browser
  participant X as oauth2-proxy
  participant H as Hydra
  participant L as Login App
  participant R as roster

  B->>X: GET /oauth2/sign_out?rd=…/oauth2/sessions/logout
  Note over X: it drops its own cookie. It holds no id_token to send on.
  X-->>B: 302 → /oauth2/sessions/logout?client_id=behind
  B->>H: GET /oauth2/sessions/logout
  H-->>B: 302 → /logout?logout_challenge=…

  B->>L: GET /logout?logout_challenge=…
  L->>H: GET /admin/oauth2/auth/requests/logout
  H-->>L: {rp_initiated: false}
  Note over L: no hint, so nobody proved an app asked -- draw the screen
  L-->>B: the confirmation

  B->>L: POST /logout {logout_challenge, allow}
  L->>H: GET /admin/oauth2/auth/requests/logout
  Note over L,H: asked again, not believed from the form
  L->>H: PUT …/requests/logout/accept
  L->>R: roster.DelegationService/Revoke
  L-->>B: {signed_out: true, to}
  B->>H: the redirect
  H-->>B: 302 → urls.post_logout_redirect
  B->>L: GET /signed-out
  L-->>B: 200, a page for a person
```

A **no** is `PUT …/requests/logout/reject` and nowhere to send the browser --
there is no relying party waiting, which is the whole reason the question was
asked.

### The app itself, signing in

```mermaid
sequenceDiagram
  autonumber
  participant B as browser
  participant P as examples/product
  participant H as Hydra
  participant L as Login App
  participant R as roster

  Note over P,H: at startup, once
  P->>H: GET /.well-known/openid-configuration
  H-->>P: {authorization_endpoint, token_endpoint, jwks_uri, end_session_endpoint}

  B->>P: GET /
  Note over P: no session, so begin a flow
  P-->>B: Set-Cookie: product_state=nonce, 302 → /oauth2/auth?client_id=itself
  B->>H: GET /oauth2/auth
  H-->>B: 302 → /login?login_challenge=…

  Note over B,R: the Login App, as above
  B->>L: GET /login, GET /flow, POST /session, POST /accept
  L->>R: roster.VouchService/Delegate, then roster.MeService/Get
  L->>H: PUT …/requests/login/accept, PUT …/requests/consent/accept

  H-->>B: 302 → /callback?code=…
  B->>P: GET /callback?code=…&state=…
  Note over P: the state matches its cookie, and the flow is one this process started
  P->>H: POST /oauth2/token, secret in the header
  H-->>P: {id_token}
  P->>P: verifier.Verify, audience and signature
  Note over P: Mint{Id: sub, Grant: Whole, Held: id_token}
  P-->>B: Set-Cookie: product_session, 303 → /
  B->>P: GET /
  P-->>B: 200, the claims and which of them is the identity
```

Nothing after the callback asks Hydra or roster anything: `GET /` is the sealed
cookie read back, which is what the shape is for.

### The app itself, signing out

```mermaid
sequenceDiagram
  autonumber
  participant B as browser
  participant P as examples/product
  participant H as Hydra
  participant L as Login App
  participant R as roster

  B->>P: GET /sign-out
  Note over P: read the id_token out of the session, then end the session
  P-->>B: 303 → /oauth2/sessions/logout?id_token_hint=…&post_logout_redirect_uri=…
  B->>H: GET /oauth2/sessions/logout
  H-->>B: 302 → /logout?logout_challenge=…

  B->>L: GET /logout?logout_challenge=…
  L->>H: GET /admin/oauth2/auth/requests/logout
  H-->>L: {rp_initiated: true}
  Note over L: the hint proved an app asked -- there is nothing to confirm
  L->>H: PUT …/requests/logout/accept
  L->>R: roster.DelegationService/Revoke
  L-->>B: 303 → …?logout_verifier=…
  B->>H: the redirect
  H-->>B: 302 → the app's own origin
  B->>P: GET /
  P-->>B: 302 → /oauth2/auth, the form asked for again
```

The last two arrows are the assertion, not a flourish: a sign-out that ended the
app's session and not the issuer's comes back here *signed in*, silently, and
that is what made *sign out* a lie.

### Every API in those four

| whose | the call | what it is for |
| --- | --- | --- |
| the product | `GET /`, `GET /callback`, `GET /sign-out`, `GET /healthz` | the whole of `examples/product` |
| `oauth2-proxy` | `GET /oauth2/start`, `/oauth2/callback`, `/oauth2/userinfo`, `/oauth2/sign_out?rd=`, `/ping` | the same four jobs, done by somebody else's code |
| Hydra, public | `GET /.well-known/openid-configuration` · `GET /oauth2/auth` · `POST /oauth2/token` · `GET /oauth2/sessions/logout` · `POST /oauth2/device/auth` · `GET /oauth2/device/verify` | the protocol. A relying party touches only these -- the last two only if it has no browser |
| Hydra, admin | `GET\|PUT /admin/oauth2/auth/requests/{login,consent,logout}[/accept\|/reject]` · `PUT /admin/oauth2/auth/requests/device/accept` · `GET /admin/clients` · `PATCH /admin/clients/{id}` · `DELETE /admin/oauth2/auth/sessions/{consent,login}` | the Login App's side, and **private** -- `login/hydra.go` is all of it, in one file, with no SDK. The `PATCH` adds a tenant's name to the callbacks of a client served at it, appending what is missing and taking nothing away, where `login.callbacks` says (`login/callbacks.go`). The device one has **no getter beside it**, which is why that screen asks the app nothing |
| the Login App | `GET /login` · `GET /consent` · `POST /consent` · `GET /logout` · `POST /logout` · `GET /device` · `POST /device` · `GET /signed-out` · `GET /flow` · `POST /session` · `POST /session/continue` · `POST /session/enrol` · `DELETE /session` · `POST /accept` | the pages Hydra's five `URLS_*` point at, the one endpoint the page may ask (`/flow`), and `frontdoor`'s four (`POST /session` and after) |
| roster, gRPC | `roster.FrontService/WhoseHost` · `roster.VouchService/Delegate` · `roster.DelegationService/Revoke` · `roster.MeService/Get` · `roster.TenantService/Get` · `roster.SyncService/Watch` | the whole of what roster is asked on this route. `WhoseHost` turns the redirect's host into a tenant, before the Login App's key is narrowed to the holder that tenant nominated for it; `Delegate` verifies the secret **and** mints the `rd_` that `Me.Get` is then made with; `Watch` is continuous and in none of the diagrams -- it is how somebody being disabled reaches the sessions already open |

In those diagrams `examples/product` and `oauth2-proxy` learn who the
person is from a token and never call roster. An app that needs to check
the account after sign-in keeps asking roster ([relying-app.md](relying-app.md)).
The [door's OIDC client](#browser-sign-in-at-the-door) does this over HTTP.
The Login App keeps track of the flow with Hydra. It asks roster to prove a
secret, to say who the caller is and to revoke a delegation.

What is not in those four is the **other way in**: `GET /provider` and
`GET /callback/{tenant}/{connection}` on the Login App, where somebody arrives
from Entra or GitHub. That route reads `ConnectionService` for where to send
them, `IdentityService` (and `HolderService.Add`, for somebody new) for who came
back, and `VouchService/Accept` instead of `Delegate` -- and then ends
identically, at `acceptLoginRequest{subject}` with a `Holder.id`. Nothing in
front of the issuer can tell which route a person took, which is the point.
[`docs/login.md`](login.md) § *Every hop* draws it beside this one.

### Why those are HTTP and not RPCs

Every endpoint in the Login App row is **ours, hand-written**: `GET /login`,
`GET /consent`, `GET /flow`, `POST /accept` and the two `/logout`s are
`login/login.go`'s `Handler()`, and the `/session` family is
`frontdoor.Door.Handler()` -- roster's own package, the same three routes the
account app mounts, on the app's own mux. Neither consumer registers a gRPC or
Connect service at all.

So why is the sign-in not `AuthService`? Not because protobuf cannot answer with
a cookie. It can, and `proto/app/auth.proto` says so in as many words: a cookie
is a response header, `set-cookie` is response metadata, and `web.Transcode`
hands one to the browser as the other. `AuthService.SignIn` does exactly that,
and for a while the absence of it here read as *issuing is HTTP*, which is wrong.

The real line is **whose session it is**. `AuthService` mints roster's own
sessions for roster's own browsers -- the admin console, on the admin listener
(`console.Auth(…, s.Sessions)` in `cmd/admin.go`), for operators, and the user
console on the data plane, for a tenant's people -- in roster's session stores. The Login App's cookie is the Login App's: its origin,
its store, its row, its lifetime. CLAUDE.md's second rule is what settles it --
*a session cookie for another app's browser is not roster's to make* -- and so
does the history: `POST /session` was once mounted on every listener that had
HTTP, a twin of `AuthService.SignIn`, and on the data plane it answered an
operator's password with 204 and a cookie that opened nothing. Deleting it is
why `cmd/serve.go` now carries the paragraph *no sign-in route here, and the
absence is the point*.

Which puts the line between the two halves of every diagram above:

| | |
| --- | --- |
| browser ↔ app | HTTP, each app's own. Redirects and `Set-Cookie`, which is what a browser is, and a challenge in a query string, which is what Hydra hands over |
| app ↔ roster | protobuf, generated, over gRPC. The six calls in the table, and nothing else |

That HTTP half is written down as a contract now, because a deployment serving
its own sign-in screens writes code against it:
[`docs/login.md`](login.md) § *A page of your own, and the contract it writes
against*, kept in step with the routes by `login/contract_test.go`.

And the Login App is the one front door with **no** Connect call from the browser
at all -- not even to ask what the flow is about, because that is Hydra's to say
and only this app may ask Hydra. `GET /flow` is that answer relayed, and it is
the only endpoint its page has.

## `behind`: a page with a proxy in front

In `behind`, `oauth2-proxy` holds the session and the page behind it
has never heard of OIDC -- a real one in the deployment, and
`static://200` here, since what is being checked is the proxy. What is worth
reading is the handful of configuration lines that are **decisions** rather than
defaults, from `compose.yaml`:

```yaml
  behind:
    image: quay.io/oauth2-proxy/oauth2-proxy:v7.15.6
    environment:
      OAUTH2_PROXY_OIDC_ISSUER_URL: http://${ISSUER_HOST:-${PUBLIC_HOST:-localhost}}:4444

      # The identity is `sub` and not an address.
      OAUTH2_PROXY_OIDC_EMAIL_CLAIM: sub
      OAUTH2_PROXY_EMAIL_DOMAINS: "*"

      OAUTH2_PROXY_UPSTREAMS: static://200
      OAUTH2_PROXY_WHITELIST_DOMAINS: "hydra.test:4444,login:8091"
```

**`oidc_email_claim = "sub"` is the line every relying party of roster will
want.** oauth2-proxy keys a session on an email by default and refuses a token
that carries none -- and roster puts `email` in a token only when the address is
**verified**, so somebody with no address at all is refused for a reason that is
not about them. It is in the deployment's config with the same paragraph.

**`whitelist_domains` carries the port**, and that is not a detail: a bare
`hydra` does not match `http://hydra.test:4444/...`, and what oauth2-proxy does
with an `rd` it will not follow is send the browser to `/` -- so the sign-out
silently becomes the proxy forgetting its own session and nothing else, which is
the exact lie the second hop exists to prevent.

### What this shape cannot do, and what the issuer does about it

`oauth2-proxy` has no way to put an `id_token` on the sign-out link. So the
logout arrives at Hydra with **no `id_token_hint`**, and two things follow:

- Hydra marks the request not `rp_initiated` -- which reads like *did an app ask*
  and reports something narrower -- and the Login App draws a **confirmation
  screen** rather than refusing. `docs/login.md` § *Signing out reaches the
  issuer* is that decision.
- Hydra refuses a `post_logout_redirect_uri` without a hint, so the app has no
  say in the last page. It is whatever `urls.post_logout_redirect` names, and
  unset that is Hydra's own fallback, whose text tells the person who clicked
  *sign out* to contact an administrator.

`docker/behind.sh` asserts the landing page rather than printing it, because
printing it is how that one shipped:

```sh
case "${l}" in
*/signed-out*) ;;
*fallback*) die "a finished sign-out ends on hydra's fallback page: ${l}" ;;
*) die "a finished sign-out did not end anywhere this deployment named: ${l}" ;;
esac
```

### The asymmetry a page in front of this has to cope with

The same proxy answers a browser with no session two different ways, and the
walk pins both:

```sh
got=$(curl ... -w '%{http_code}' "http://behind.test:4180/oauth2/userinfo")
[ "${got}" = "401" ] || die "a fetch with no session answered ${got}, not 401"
l=$(curl ... -D - "http://behind.test:4180/" | loc)
case "${l}" in
*/oauth2/*) ;;
*) die "a page with no session was not sent to sign in: ${l}" ;;
esac
```

A **page** is a redirect, and since the issuer remembers the browser the whole
chain is silent and the page comes back looking as it did -- while a **fetch**
for the session is a bare 401. So a page that outlives its session, from the
cache or the back button, draws *signed in* over an empty answer, and the only
thing that looks broken is the part that is working. That was reported as *signed
in, but the session shows nothing*. The fix lives in whatever page is in front,
which is why the rule is written down where a page's author can find it.

## `door`: the same page, and a script with a key

The proxy above knows a browser's cookie. A script or an agent working for
somebody gets a redirect to a page it cannot use. **The door** checks a
person's key and tells a script without one how to get one. For browsers,
the door can keep asking the existing sign-in proxy as shown below, or
[handle OIDC for selected sites](#browser-sign-in-at-the-door).
Either way it can [check entry to each service](#who-may-enter-each-service)
before returning the person's ID. The flow below shows the default with no
service policy. See `door/door.go` and [operating.md](operating.md) § *One
process, or six*.

For the delegated flow the rig runs three services beside `behind`. Traefik
(`gate`) serves two sites, `door` runs `roster door serve` and `page` answers
with the headers it received. `docker/door.sh` walks the flow below.

```mermaid
sequenceDiagram
  autonumber
  participant S as script
  participant B as browser
  participant G as reverse proxy
  participant D as door
  participant R as roster
  participant X as oauth2-proxy
  participant P as page

  Note over S,P: a key
  S->>G: GET / , Authorization: Bearer rt_…
  G->>D: GET / , X-Forwarded-Host, X-Forwarded-Method
  D->>R: payday.TokenService/Introspect, kept thirty seconds
  R-->>D: whose key it is, its scope and its end
  D-->>G: 200, X-Auth-Request-User: the sub
  G->>P: GET / , that header, and no Authorization
  P-->>S: 200

  Note over S,P: a cookie
  B->>G: GET / , Cookie
  G->>D: GET / , X-Forwarded-Host, X-Forwarded-Method
  D->>X: GET /oauth2/auth, Cookie
  X-->>D: 202, X-Auth-Request-User: the sub
  D-->>G: 202, what it answered
  G->>P: GET / , that header
  P-->>B: 200
```

In this rig the proxy uses `sub` for its email claim too. The page sees the
same holder UUID for a key and a cookie. A site that needs a work address
can [choose the identity headers](#identity-headers-for-the-application).

### Installing it, and who may have a key

Two commands, at the box, for each tenant whose people it is to know. The first
makes the door's holder there and says what the door's own key may call, and the
second makes that key:

```sh
roster --as admin app install --tenant acme \
  --allow /payday.TokenService/Introspect,/roster.HolderService/Reaches,/roster.HolderService/Get door
(umask 077 && roster --as admin control key add --narrowed door > door.key)
```

```
roster: @acme/door may call 3 method(s) in acme through role door-app.
roster: door's key is answered as @acme/door in acme.
roster: door has no key yet: roster control key add --narrowed door.
```

This installation omits `--serves`. The deployment key is answered in each
tenant as the door's holder there. A tenant that runs a door of its own
gives it a tenant key on that holder and omits `door.tenant`
([installing an app](apps.md#installing-one-roster-app-install)).
Either key goes to `door.key` as a `${file:…}` value
([operating.md](operating.md) § *One process, or six*).

These three permissions cover the identifier and the optional alias.
Only a door that sends a verified address needs the
[additional email read](operating.md#moving-an-application-that-uses-email).

The account front door that `door.account` names has to offer a terminal's
sign-in, `account.terminal`, which is off unless it is said: that is where a key
is asked for and where its person says yes to it.

**Everybody of the tenant may have a key for it.** A key can name its person
without granting a single method (`TestInstallingTheDoorLeavesNothingToBind`).
With `door.services` omitted, the app behind the door decides what the person
may do, just as it does for a browser.

**What holds a key** is three things:

- its scope, the hosts it is good at and whether it only reads (`door/scope.go`);
- its end, which it must have: what a refusal proposes is `door.life`
  ([operating.md](operating.md) § *One process, or six*);
- its person: it is over when they end it, and refused while they are suspended
  and once they are gone ([usage/ways-in.md](usage/ways-in.md) § *Stopping one*).

**Who may make one for somebody else** is whoever may write a way into that
account, by the rule every way in is held to
([usage/wide-grants.md](usage/wide-grants.md) § *Becoming somebody*). A key that
allows nothing is a way to be that person at the door, and no less for allowing
nothing. It is also how a holder with no sign-in, a job or a robot, is handed its
key, since it has nobody to say yes at the front door
(`TestAHolderWithNoSignInIsHandedAKeyForTheDoor`):

```sh
roster --as admin key add --tenant acme --holder nightly --app door --scope 'wiki.example.com read-only' --expires 2160h
```

```
rt_…
key 01a2b1e3-aa00-8c7b-bd0e-01e586c98480 for @acme/nightly, for @acme/door, allowing nothing there and saying who its person is, scope at the app: "wiki.example.com read-only"; it is presented there, and roster refuses it. This is the only time it is shown.
```

It says both, since a key with no scope is good at no host and one with no end is
not taken. At the box it writes what `ApiKeyService/Issue` makes over the wire.

### Who may enter each service

When several services share a sign-in proxy, one cookie can identify the
same person at all of them. Set `door.services` to require an entry
permission for each request by default. This also applies to the door's own OIDC
sessions and to keys. The services can use the verified identity without
calling roster themselves.

Where a service verifies signed requests and manages access itself, it
can [decide entry downstream](door-assertions.md#let-the-site-decide-entry)
for scoped identity-only keys. Other services on the same Door keep the
permission check below.

Here Erin can open the wiki under either name. The same cookie gets a
`403` at payroll unless she also holds its permission.

```yaml
door:
  addr: :4181
  connect: https://roster.example.com
  key: ${file:/run/roster-door/door.key}
  tenant: acme
  app: door
  account: https://account.example.com
  browser:
    auth: http://oauth2-proxy:4180/oauth2/auth
    sign_in: https://auth.example.com/oauth2/start?rd={url}
  services:
    - id: wiki
      hosts: [wiki.example.com, docs.example.com]
      permission: /door.Wiki/Enter
    - id: payroll
      hosts: [staff.example.com]
      path: /payroll
      permission: /door.Payroll/Enter
```

**Grant entry.** Each `permission` names one concrete method in an app's
roles. The door can check a permission such as `/door.Wiki/Enter` without
serving an RPC of that name. By default the app is the door. After the
installation above, the operator can grant Erin entry at the box.

```sh
roster --as admin role add @acme/wiki-entry \
  '{"app":{"slug":{"alias":"door","tenant":{"alias":"acme"}}},"methods":["/door.Wiki/Enter"]}'
echo '{"role":{"slug":{"alias":"wiki-entry","tenant":{"alias":"acme"}}},
       "holder":{"slug":{"alias":"erin","tenant":{"alias":"acme"}}}}' \
  | roster --as admin binding add -
```

To grant entry to a [group of the same app](usage/permissions.md#a-group),
use `group` in place of `holder` in the binding. A member gets entry through
the role. Membership alone grants nothing. The door checks the tenant-wide
permissions in `HolderService/Reaches` (`everywhere`). A binding confined to
a roster site cannot grant entry across the tenant.

**Reuse an app's existing roles.** For a service backed by an existing
roster app, set `app` on that service to the app holder's UUID and
`permission` to its entry permission. In addition to `Reaches`, give the
door's holder `/roster.BindingService/List`
[for that app](apps.md#an-apps-administrators) so it may ask about those
roles. The top-level `door.app` still identifies the app the key is for.

**Match the request.** Give each service a stable, distinct `id` written as
one HTTP token. List aliases together as lowercase hostnames without ports
or trailing dots. The door ignores host case, a final dot and the numeric
port when matching.
A missing `path` covers the host. The longest matching path wins at segment
boundaries, so `/payroll` includes `/payroll/march` and excludes
`/payroll-old`. The query never selects a service. Send a single URI.
A literal comma followed by a slash anywhere in it can also represent
joined headers, so encode such a comma as `%2C` in a query. An empty list,
duplicate IDs or a repeated host and path pair fail at startup.
Include every protected route
before enabling this policy. An unmapped route gets `403`.

Keep `door.addr` private to the reverse proxy. Have it replace client-supplied
`X-Forwarded-Host`, `X-Forwarded-Method`, `X-Forwarded-Proto` and
`X-Forwarded-Uri` with one value each. Send the original path and query
before any prefix rewrite. The door refuses paths with repeated slashes,
dot segments or encoded separators. Keep the
[header replacement rules below](#what-the-proxy-is-told).
A delegated sign-in proxy must return exactly one `X-Auth-Request-User`
containing the holder's canonical UUID. With service checks enabled the
door builds the service's identity headers just as it does for a key.
Check any app that relies on the proxy's extra headers, such as groups,
before switching.

**Keys and revocation in permission mode.** A key must still be unexpired and cover the actual
host and HTTP method. A key scoped to the wiki's first host cannot reach its
alias. The key's holder must have entry, including a job or robot using its
own key. A person's `rt_` key is checked as its holder, even when obtained
by a script on their behalf. A restricted door refuses a deployment key
(`rk_`) or delegation (`rd_`) even beside a valid cookie. If the key names
methods, one must cover the permission at the door itself. Omit `app` for
that case. Any explicit app UUID is refused for such a key.

The door asks roster for the current grant on every check. Once the last
binding granting entry is gone, the next check refuses entry even with the
same cookie. Roster also checks suspension and tenant closure in this query.
The external proxy remains responsible for ending its browser sessions.
Allow up to 30 seconds for cached key and account checks (`bearer.Ttl`).
A caller needing authentication gets a
`401` or a browser sign-in. A signed-in caller without permission gets a
`403` without another login. Failure to check the grant or to identify the
holder in a successful proxy response gets a `503`. The door logs the
service ID and HTTP status for each decision.

### Identity headers for the application

By default the door puts the holder UUID in both `X-Auth-Request-User`
and `X-Auth-Request-Email` for a key or a built-in OIDC session. A
delegated browser session keeps the sign-in proxy's response when there
are no service rules and no profile fields (`alias` or `verified_email`).
An ID-only mapping leaves that behaviour unchanged. The proxy may already
be sending an address. Check what the app receives before turning on
service rules.

Here the wiki needs only a stable identifier. The tracker also looks up
administrators by work address and displays the holder's alias. Both
services use the same door and sign-in proxy.

```yaml
door:
  addr: :4181
  connect: https://roster.example.com
  key: ${file:/run/roster-door/door.key}
  tenant: acme
  app: door
  account: https://account.example.com
  browser:
    auth: http://oauth2-proxy:4180/oauth2/auth
    sign_in: https://auth.example.com/oauth2/start?rd={url}
  headers:
    X-Auth-Request-User: id
  services:
    - id: wiki
      hosts: [wiki.example.com, docs.example.com]
      permission: /door.Wiki/Enter
    - id: tracker
      hosts: [tracker.example.com]
      permission: /door.Tracker/Enter
      headers:
        X-Auth-Request-User: id
        X-Auth-Request-Email: verified_email
        X-Auth-Request-Preferred-Username: alias
      email:
        domain: office.example
```

A service that omits `headers` and `email` inherits both from the door.
A service's `headers` replaces the entire mapping and email policy.
Repeat `X-Auth-Request-User: id` in an override to keep the UUID.
An empty service mapping (`headers: {}`) sends no identity fields.
On a dedicated door you can put the tracker's `headers` and `email`
directly under `door` and omit `services`. Enabling a service list denies
every unmatched route.

| Value | What the application receives |
| --- | --- |
| `id` | The holder's UUID, the same `sub` after a rename. Use it with the tenant to identify an account. |
| `alias` | The current alias for display only. The door omits this header when no alias is available. |
| `verified_email` | Exactly one verified address of this holder in the configured domain. An address is required for entry. |

Only `id` can supply `X-Auth-Request-User`. For `X-Auth-Request-Email`
choose `verified_email` or keep the default `id`. Mapping `alias` to
either name fails at startup.

Every mapping that uses `verified_email` needs an `email.domain` at that
same level. The door refuses an email policy without a corresponding
header at startup. Write a lowercase domain. Only an exact match counts, so
`office.example` excludes `eu.office.example`. The door checks addresses
across all pages for the holder in the correct tenant and considers only
current rows with `date_verified`. The door returns `403` if no address
matches or if several do. It never substitutes the identifier, alias or
an address from a request, token or proxy.

After key scope and any service permission checks, the door looks up the
requested profile fields on every request. Scoped keys, built-in OIDC and
delegated sign-in use the same roster data. With profile fields enabled,
the sign-in proxy must return exactly one `X-Auth-Request-User` containing
the canonical holder UUID, even on a door without service rules. If the
proxy's successful response fails that check or the lookup fails, the
door returns `503` without identity headers.

The next lookup reflects verification, address removal and alias changes.
An ID-only mapping adds no profile reads. The existing key and account
caches keep their own lifetimes.

Follow the [email migration checks](operating.md#moving-an-application-that-uses-email)
before switching an existing app. Configure the proxy to replace or
remove every trusted header, including the optional alias.

### A service that verifies a signature

For a scoped key on a protected service, Door can issue a
[short-lived, audience-bound assertion](door-assertions.md).
It requires an issuer and an explicit service policy. Browser sign-in stays
with the existing provider. Keep the assertion header in the proxy's
replacement list for both paths, even when only one uses it.

### What the proxy is told

The rig's own two files, from `compose.yaml`:

```yaml
entryPoints:
  web:
    address: ":8000"
    http:
      aliasHeadersStrategy: delete
    forwardedHeaders:
      insecure: true
```

```yaml
http:
  routers:
    sites:
      rule: Host(`wiki.behind.test`) || Host(`notes.behind.test`)
      middlewares: [door]
      service: page
  middlewares:
    door:
      forwardAuth:
        address: http://door:4181/
        trustForwardHeader: false
        authResponseHeaders:
          - Authorization
          - X-Door-Assertion
          - X-Auth-Request-User
          - X-Auth-Request-Email
          - X-Auth-Request-Groups
          - X-Auth-Request-Preferred-Username
          - X-Auth-Request-Access-Token
          - X-Forwarded-User
          - X-Forwarded-Email
          - X-Forwarded-Groups
          - X-Forwarded-Preferred-Username
```

**`authResponseHeaders`** is what the app behind believes. Each name in it is
replaced with the door's answer and removed where the answer has none, so the
list has what a sign-in proxy may say and an app may read, whether or not this
one says it: `X-Auth-Request-Groups` left out, a client that wrote `admins` in it
was read by the page. `Authorization` is in it so that a key goes no further than
the door.

Keep `X-Auth-Request-Preferred-Username` in this list even when the holder
has no alias. Traefik then removes any value the caller supplied. Include
custom names from every service's `headers` in the replacement list too.

**`aliasHeadersStrategy: delete`** is for the names no list has. A client's
`X-Auth-Request_User`, `X_Auth-Request-Email`, `X_Forwarded_User` and
`X.Auth.Request.User` are other headers to the proxy, and some app servers read
`_` as `-`. Without the option all four reached the page, whatever was in the
list. Traefik has it from v3.7.12, and its default is to keep them.

**`trustForwardHeader: false`** makes the proxy supply the host, method,
scheme and original request URI the door checks. A client's
`X-Forwarded-Method: GET` on a `POST` must never reach the door. Traefik's
entry point has a setting of its own for whether such headers are believed,
and this is what a `POST` with a key that only reads was
answered under each:

| the entry point | `trustForwardHeader: false` | `trustForwardHeader: true` |
| --- | --- | --- |
| believes nobody (the default) | `403` | `403` |
| believes what it is sent | `403` | **`200`** |

An entry point that believes nobody holds it too, but behind a load balancer it
has to believe the balancer, so that is not the one to rely on. The forward-auth
does not trust them, whatever the entry point does; the rig's entry point
believes them so that the walk holds this line and not the other.

It holds the scheme too. Behind a balancer that ends TLS the proxy says `http`
if the balancer reached it that way, whatever `X-Forwarded-Proto` said. For
the delegated flow above the balancer has to redirect the browser back to
`https://`. For the door's own OIDC sites, keep HTTPS through to Traefik so
that the forwarded scheme matches the registered origin.

**`middlewares: [door]`**, and nothing that turns a `401` or a `403` into a page
or a redirect. The door sends a browser to sign in itself, and such a middleware
would rewrite what a script is told.

Apply the same rules to any reverse proxy.

- Ask the door about every request to the protected service.
- Set `X-Forwarded-Host`, `X-Forwarded-Method`, `X-Forwarded-Proto` and
  `X-Forwarded-Uri` at the proxy, replacing values supplied by the client.
- Replace every identity header and `Authorization` with the door's answer.
  Remove each header where the answer has none.
- Drop header names differing from those only by `_`, `.` or the like.
- Return the door's `401`, `403`, `503` and `302` to the caller unchanged.
- Open `door.addr` to the proxy alone. Whoever reaches it directly can
  write the forwarded headers themselves.

And the sign-in proxy, which is now asked about other hosts than its own, is told
three things (`behind` in `compose.yaml`): its cookie is for the domain the sites
are under, the sites are addresses it may send a browser back to, each with its
port, and it says who somebody is in the headers of its answer
(`set_xauthrequest`).

### What a script is answered, and does next

`401`, with `WWW-Authenticate: Bearer` and a body that says each request that
gets a key, whole:

```json
{
  "error": "unauthorized",
  "reason": "no key was sent",
  "help": "This site is behind a door that takes a person's key. …",
  "sign_in": {
    "begin": {
      "method": "POST",
      "url": "http://account.test:8090/device/begin",
      "json": {
        "name": "wiki-behind-test-cb4444",
        "app": "door",
        "scope": "wiki.behind.test read-only",
        "date_expired": "2027-03-25T17:08:18Z",
        "sign_in": true
      }
    },
    "show": "verification_uri_complete",
    "poll": {
      "method": "POST",
      "url": "http://account.test:8090/device/poll",
      "json": { "device_code": "<device_code, from what begin answered>" }
    },
    "send": "Authorization: Bearer <token, from what poll answered>"
  }
}
```

It sends `begin` as it is written, shows its person the address that answers, and
sends `poll` until it answers a token. The person signs in at the account front
door, is shown where the key is good and until when, and says yes. The key then
passes at that host, for reading. A write with it, or another host, is `403` with
the same steps. The person ends it at the account page, or by signing out
everywhere, and it is refused within thirty seconds (`bearer.Ttl`).

It is a sign-in (`sign_in`; [usage/ways-in.md](usage/ways-in.md) § *A terminal,
signed in from a browser*), because the door passes its person on to the app as it
does one with a session: what they may do there is theirs and not the key's. A
script that has to go on after its person signs out everywhere is handed a key
instead (`roster key add`, `roster me issue-key`, each with `--app`).

### Keeping the sign-in proxy

A browser sees what it saw: with no session it is sent to sign in and comes back
to the address it asked for, and with one it has the page. The app's own token
beside a session reaches the app as it did; a credential of roster's sent there
does not.

A site that moves from the sign-in proxy's forward-auth to the door's loses one
thing it may have leaned on: **its own `401` and `403` are no longer turned into
a redirect to sign in.** A route in front of a sign-in proxy often has a
middleware that does that to every `401` it sees, the app's among them. There is
none here, so what the app answers is what its caller is told.

### Browser sign-in at the door

For a site listed in `door.browser.sites`, the door itself is the OIDC client.
Hydra still manages single sign-on and issues tokens. The door checks the
site's session on each browser request. The app gets the same holder ID
(`sub`) from a browser and from a person's scoped key.

Here Acme's wiki uses the default encrypted cookie. Payroll needs immediate
revocation and keeps its sessions in PostgreSQL. Both use the door installed
above. Other hosts continue through `browser.auth`. Omit `auth` and `sign_in`
when no host uses an external sign-in proxy.

```yaml
door:
  addr: :4181
  connect: https://roster.example.com
  key: ${file:/run/roster-door/door.key}
  tenant: acme
  app: door
  account: https://account.example.com
  browser:
    auth: http://oauth2-proxy:4180/oauth2/auth
    sign_in: https://auth.example.com/oauth2/start?rd={url}
    addr: :4182
    postgres: ${file:/run/roster-door/session-dsn}
    sites:
      - id: wiki
        origin: https://wiki.example.com
        issuer: https://issuer.example.com
        client_id: wiki
        client_secret: ${file:/run/roster-door/wiki-secret}
        session:
          seal:
            - ${file:/run/roster-door/wiki-seal}
      - id: payroll
        origin: https://payroll.example.com
        issuer: https://issuer.example.com
        client_id: payroll
        client_secret: ${file:/run/roster-door/payroll-secret}
        session:
          store: postgres
          lifetime: 1h
          idle: 10m
```

Give each site a stable ID and a distinct host. Cookies on a host can reach
every port and path there. Use HTTPS for both `origin` and `issuer` (HTTP is
allowed on loopback). Match the origin to the scheme, host and port the
browser sends. Use a lowercase host, omit default ports and leave off the
trailing slash. Claim each host for the tenant in
roster and register a confidential Hydra client for each site with
`authorization_code`, response type `code`, scope `openid` and
`client_secret_basic`. Register the exact
callback, here `https://wiki.example.com/oidc/callback` for the wiki.

**Route the two listeners separately.** Keep `door.addr` private. At each
configured origin, forward `GET /oidc/login`, `GET /oidc/callback` and
`POST /oidc/logout` directly to `door.browser.addr`, preserving `Host`. Put
those routes ahead of the app route so the callback can complete without a
session. For the app route, copy the Traefik middleware above and **add
`Cookie` to `authResponseHeaders`**. Keep `Authorization` and the full
identity header list. The door strips its own session and login cookies,
even on a request with a key, and preserves the app's own cookies and
authorization on a successful browser check. Keep the original middleware
on delegated sites. If the old proxy set a cookie for a shared parent
domain, keep that cookie out of the migrated app as well.

Opening a page without a session starts the code flow with PKCE. The door
checks state, nonce, issuer and audience and returns the browser to the
original path and query. An explicit `/oidc/login?next=...` takes a path on
this origin. An external destination gets `400`. A poll with an expired
session gets `401`, a suspended holder gets `403`, and an unavailable
account check gets `503`. When the issuer answers a login with
`access_denied`, Door shows a `403` without starting another login.
A malformed callback gets `400`. A refused key stays refused even beside
a valid session. A script still gets the `sign_in` instructions above.

Both session stores use a temporary cookie to carry the browser through
sign-in. A long path or query can make that cookie exceed 4096 bytes.
Door then answers `414` before redirecting to the issuer. Sign in from a
shorter address on the same site, then open the original link.

**Sign out of this site.** Send a same-origin `POST /oidc/logout` with the
browser's `Origin` header. A successful `204` ends the local sign-in. Land
on a page outside the protected routes. Otherwise the next page can start
a new sign-in and Hydra's existing session can bring the browser straight
back. Ending a session leaves permission to sign in again unchanged.

On HTTPS both modes use a host-only `__Host-roster_door` cookie with
`Secure`, `HttpOnly` and `SameSite=Lax`. The default lifetime is 15 minutes.

- **`cookie`** puts the encrypted session in the cookie. Sign-out clears
  this browser's copy. Another copy can remain valid until fixed expiry.
  The sealed session includes the ID token. Keep the claims small. If
  the resulting cookie would exceed the browser budget, sign-in stops
  before the return redirect. Reduce the claims or use PostgreSQL.
  Give all replicas the same site-specific seal keys, each 32 random bytes
  encoded in standard base64. To rotate, restart the replicas with the new
  key after the current one, then restart with the new key first everywhere.
  Keep the old key until the last cookie it sealed has expired.
- **`postgres`** puts a random session ID in the cookie. Every replica reads
  the session on the primary at each check. The optional `idle` limits time
  between uses within the absolute `lifetime`. Put the connection string in
  the `session-dsn` file above. Use a private schema and a role that can create
  the table and indexes. Protect the table and backups as credentials.
  Checks that start after revocation commits reject those sessions. Requests
  already allowed may finish. Configure failover to preserve committed
  revocations. If the store cannot confirm a session or its deletion, expect
  `503` and retry.

**Revoke one holder's sessions on one site.** On a machine with the site's
Door configuration and database access, pass the site's ID and the holder's
UUID as the app sees it.

```sh
roster door revoke --site payroll --subject 01020304-0506-8708-8902-0b0c0d0e0f10
```

This local command prints the number removed after the database confirms
deletion. It cannot revoke a sealed cookie. Other sites, scoped keys and
the issuer's login stay active. To prevent a new login, withdraw access
separately.

Coordinate rotation of each OIDC client secret with Hydra and restart all
replicas with the new secret. In-flight sign-ins may need to restart.

Both modes check the holder in roster at sign-in and on use, with the
permissions installed above. Each replica can keep roster's answer for
30 seconds (`bearer.Ttl`), so allow that long for account suspension or
sign-out everywhere to reach it. Once Door sees that a sign-out ended an
active holder's session, it clears that site's cookie and deletes the
corresponding row if stored. Opening a page starts login again with the
original path and query. A background poll gets `401` without a redirect.
Newer sign-ins remain valid. The app still decides what the person may do.

**Move one site at a time.** Bring up the new replicas alongside the old
ones. Switch the site's routes and middleware together. Verify a login and
callback on different replicas, compare the ID with a scoped key, inspect
the app's headers and try sign-out. Roll back by restoring the old routes,
middleware and configuration together. Omit `browser.postgres` when no site
uses PostgreSQL and `browser.addr` when no site handles OIDC at the door.
Plan for fresh sign-ins when changing stores or proxies. Retire the old
seal keys or remove the old site's session rows before reusing a store,
so a rollback cannot revive old sessions.

### What the walk asserts that no test can

`door/`'s tests write `X-Forwarded-Host` by hand and read the door's answer
themselves, so what they hold is the door, given a proxy that does as it is told.
`docker/door.sh` reads what reached the page instead:

- the refusal a script reads through the proxy is the one the door wrote, whole,
  and following it to the letter ends in a key that passes;
- what a client writes in an identity header, in any of its spellings, is not
  there, and neither is the key;
- a write is a write and a host is that host, whatever a client's
  `X-Forwarded-…` says;
- a browser that signed in is back at the address it asked for, query and all,
  as the same person the key was.

With the service policy enabled, the walk presents a single proxy cookie
at two services. It checks that the person may enter only the wiki, removes
that grant and checks that the same cookie and key are both refused.

The HTTPS routes in `docker/door-oidc.yaml` start a login on one replica
and send the callback to the other. The wiki uses an encrypted cookie and
notes uses PostgreSQL. The walk checks what reached the app, then signs out
and checks the next poll.

`Authorization` or a group's header taken out of the list, the option on spellings
taken out, `trustForwardHeader` turned on, and `door.browser.sign_in` left unsaid
each stop the walk, at the step that is about it.

## `itself`: the app is the relying party

`examples/product/product.go` is one file and does the whole flow. The APIs it
uses, in the order it uses them.

### Discovery, and the one field the library did not model

```go
p, err := oidc.NewProvider(ctx, *issuer)
...
// `end_session_endpoint` is not in `oidc.Provider`'s struct, so it is read
// off the raw discovery document.
var discovered struct {
	EndSession string `json:"end_session_endpoint"`
}
_ = p.Claims(&discovered)
```

Empty is an issuer that publishes no such endpoint, and signing out is then this
app's half alone -- which is a real deployment and not an error, so the code has
a branch for it (`TestAnIssuerWithNoEndSessionEndpointStillSignsOutHere`).

### How the secret is sent, **said** rather than discovered

```go
endpoint := p.Endpoint()
endpoint.AuthStyle = oauth2.AuthStyleInHeader
```

Two lines, and they are the most expensive two in the file. `p.Endpoint()`
leaves `AuthStyle` unset, which means `golang.org/x/oauth2` **probes**: HTTP
Basic first, the body if the issuer refuses -- then **caches the answer for the
life of the process**.

The cache is the problem. A client registered for one method and later changed to
the other is one this process keeps addressing the old way, with no second try.
It signed nobody in for an hour, hours after the change that caused it, and every
gate was green -- because a gate starts a fresh process and the probe finds the
right answer on its first go.

So the method is in the code, `client_secret_basic` is what every client is
registered with, and `login.AuthMethod` is the same constant on the checking
side:

```go
// login/doctor.go
const AuthMethod = "client_secret_basic"
```

A mismatch now fails the **first** exchange, locally, in `docker/itself.sh`.

### The audience, which is not optional

```go
if _, err := authoidc.New(ctx, authoidc.Config{Issuer: *issuer, Audience: *clientId, AcceptIdToken: true}); err != nil {
	return err
}
```

Built and thrown away, deliberately. `authoidc` is payday's handler for a
**server** reading a token as a credential on an RPC, and this app is a browser
app with no RPCs -- but `authoidc.New` refuses a configuration with no audience
(`authoidc.ErrNoAudience`), and a verifier that skips the audience accepts a
token minted for **any** relying party of the same issuer. So the demo asserts
the thing it would have to get right anyway, and then verifies the browser's
token with the verifier `authoidc.New` would have built internally:

```go
verifier: p.Verifier(&oidc.Config{ClientID: *clientId}),
```

An app with an API behind it keeps the handler instead, without `AcceptIdToken`
-- an API is called with an access token -- and hands it to the interceptor, which is the example in `authoidc.New`'s own doc comment -- with the
audience **that API's own name**, and the browser asking the issuer for a token
for it. A token issued to the page and accepted by several APIs is one any of
them can replay at the others; [apps.md](apps.md) § *People's tokens* is how
each API gets its own, and § *As a person* how one app calls another for
somebody.

### The session, which is payday's and opaque

```go
key := make([]byte, authsession.KeySize)
if _, err := rand.Read(key); err != nil { ... }
sealed, err := authsession.NewSealed(key)
...
opts := []authsession.Option{
	authsession.WithCookie("product_session"),
	authsession.WithLifetime(8 * time.Hour),
}
if *insecure {
	opts = append(opts, authsession.Insecure())
}
```

The key is generated per process here, which is a demo saying so: a restart is
everybody signed out, and a second replica is a cookie neither of them can read.
A product keeps the key.

`Insecure()` drops `Secure` from the cookie, for plain http in development. The
`deploy/` manifests do **not** pass it, because that cluster serves the app over
TLS -- see below.

### Beginning: a nonce in a cookie, not in the state

```go
state := base64.RawURLEncoding.EncodeToString(b)
a.flows[state] = flow{expires: now.Add(10 * time.Minute)}
http.SetCookie(w, &http.Cookie{
	Name: "product_state", Value: state, Path: "/",
	HttpOnly: true, Secure: !a.insecure, SameSite: http.SameSiteLaxMode, MaxAge: 600,
})
http.Redirect(w, r, a.cfg.AuthCodeURL(state), http.StatusFound)
```

The state is a nonce and nothing else; the cookie is what binds one browser to
one trip.

A product whose sign-in screen is its own -- *continue with Google* beside
*continue with GitHub* -- adds the button's connection to the same request,
`connection=google`, and the Login App sends the browser straight to that
provider rather than drawing a page that asks again ([login.md](login.md)
§ *An account at a provider, with Hydra in front*). Hydra ignores a parameter it
does not know, so the request is still a plain authorization request to it.

A browser whose request names none is sent on all the same, to the connection
it last signed in through in the tenant ([login.md](login.md) § *The way they
came last*). A client that wants
somebody **asked** -- a sign-in made now, or a chance to pick another account
-- sends `prompt=login` or `prompt=select_account`, and the page is drawn;
`max_age` alone is not that. And a sign-out that is to be one goes to the
issuer's `end_session_endpoint`: one that ends the product's own session and
nothing else leaves the next sign-in to go straight through.

`a.flows` is in memory, so a restart refuses a flow in progress and so
does a second replica -- `no flow here started with that state`, which the log
says and the browser does not.

### The callback: exchange, verify, then this app's own session

```go
tok, err := a.cfg.Exchange(ctx, r.URL.Query().Get("code"))
raw, ok := tok.Extra("id_token").(string)
id, err := a.verifier.Verify(ctx, raw)
...
_, cookie, err := a.sessions.Mint(ctx, authsession.Session{
	Id:    id.Subject,
	Grant: frame.Whole(),
	Held:  held,
})
```

**`Id: id.Subject` and nothing else** is the point of the demo. It is
`authoidc.Subject`'s whole body:

```go
// payday/auth/authoidc
func Subject(_ context.Context, t *oidc.IDToken) (auth.Identity, error) {
	if t.Subject == "" {
		return auth.Identity{}, fmt.Errorf("%s: the token names nobody", Method)
	}

	return auth.Identity{Id: t.Subject, Grant: frame.Whole(), DateExpired: t.Expiry}, nil
}
```

`sub` is a `Holder.id`, globally unique, and the same one whatever was typed at
the sign-in -- which is what makes keying on it **alone** correct. A relying
party that keyed on `(iss, sub)`, which the spec permits, would make everybody a
new person the day the issuer's hostname changes. One that keyed on
`preferred_username` would lose somebody who is renamed, and one that keyed on
`email` would lose an intern who has none. The claims this app reads after that
are for the page and are not the identity.

`Grant: frame.Whole()` is everything this app lets somebody do, which is read one
page. A product with rows of its own puts its own answer there, and the answer is
roster's: `HolderService/Reaches` for the person, checked against the method being
served with `frame.Covers` -- never a claim in the token, a role's name, or which
group or team somebody is in ([apps.md](apps.md)).

### And the one thing it keeps the token for

```go
held := map[string]string{
	// **Kept, and only for signing out.**
	hint: raw,
}
```

The token is used once as a credential and never read again -- every later
request is answered from the session. What it is kept for is `id_token_hint`,
which the issuer requires before it will send a browser back here after a logout.
It costs cookie: the session is sealed into one, so the token's bytes ride in
every request. A product with a session **store** puts it there and pays nothing.

### Reading it back

```go
v, err := a.sessions.Read(r.Context(), a.sessions.KeyOf(cookiesOf(r)))
...
func cookiesOf(r *http.Request) []string { return r.Header.Values("cookie") }
```

Nothing is asked of the issuer here and nothing of roster. After the callback the
token is spent and this app knows what it wrote down -- which is the whole claim
of the shape: **it never calls roster and holds no roster key.**

### Signing out, which is two halves

```go
held := ""
if v, err := a.sessions.Read(...); err == nil {
	held = v.Held[hint]
}
http.SetCookie(w, a.sessions.End(r.Context(), a.sessions.KeyOf(cookiesOf(r))))

if a.endSession == "" {
	http.Redirect(w, r, "/", http.StatusSeeOther)
	return
}
...
q.Set("client_id", a.cfg.ClientID)
if held != "" {
	q.Set("id_token_hint", held)
	q.Set("post_logout_redirect_uri", a.base)
}
```

Read **before** ending, because the hint is in the session that is about to go.

The second half is the one that was missing, and its absence is the most
convincing bug report a deployment can produce: the cookie is gone, the next page
starts a flow, the issuer still remembers the browser and answers it without a
form, and the person who clicked *sign out* is looking at their name again.
Nothing leaked. It is still wrong to them, and they are right.
`TestSigningOutEndsThisAppsSessionAndNotTheIssuers` pins this app's half -- the
cookie is gone and the next page is a redirect rather than a page, so what
happens next is the issuer's answer. `TestSigningOutAsksTheIssuerToForgetToo`
pins the other: the redirect reaches `end_session_endpoint`, with the hint and
the way back.

**The redirect back is asked for only with the hint**, because Hydra refuses it
without one -- `TestASignOutWithNoSessionAsksForNoRedirect` is that side of the
rule, and a person then gets a sign-out that works and a page that is the
issuer's. Asking anyway was the shape this had for an afternoon, and it turned a
sign-out that quietly did half the job into one that errored.

### When the session has ended, who starts the next sign-in

The issuer sends a browser it knows straight on, by Hydra's `skip` and then by the
way it came last ([login.md](login.md) § *The way they came last*). That begins
when the product sends the browser there. A product that waits with a *sign in*
button of its own has put a press in front of a sign-in that asks nothing, and it
is pressed every time the product's session ends.

`examples/product` has no such button: its `/` answers a request with no session
with the redirect. A product whose server draws its pages does that and is done.

**A page that loads first and asks who is there afterwards** -- a single-page app,
whose first screen is also for somebody who has just signed out -- starts the
sign-in itself for a browser that **was signed in here when the page last
looked**, and shows its button to every other:

| the page finds | it |
| --- | --- |
| a session | sets a mark, `localStorage["<app>.signed-in"] = "1"` |
| no session, and the mark | removes the mark, and then goes to its sign-in route with `location.replace` |
| no session, and no mark | shows the button; when another tab sets the mark (the `storage` event), loads again |
| no answer: a 5xx, the network | shows what it shows for that, and touches nothing |
| somebody pressing *sign out* | removes the mark, **before** the request that signs out |

- **The mark is spent by going**, and only a page with a session sets it. A trip
  that ended with no session therefore ends at the button, and nothing counts or
  times anything to prevent a loop.
- **It says nothing of who**, and decides nothing: a mark written by hand starts
  a sign-in, which a link to the sign-in route does too.
- **`replace`**, so that *back* from the issuer's page is not a page stopped on
  its way out.
- Several tabs lose one session at once. One of them has the mark and goes, and
  the others come back with it.
- Where the page was is the product's to keep over the trip, as for its button.
- A request refused **under an open page** is not yet *no session*: it may be
  another person's by now, or access that was taken away. The page asks again who
  is there and goes by that answer, and only where leaving loses nothing somebody
  was writing.
- Each access to `localStorage` is in a `try`: a browser that refuses it gets the
  button.

With a sign-out that stops at the product (above), the mark keeps the product's
own page from going straight back, and the first press of its button does it all
the same. So the two go together: the mark removed, and the issuer told.

### Before a sensitive act, asking somebody to prove who they are again

A session says somebody signed in, once. Before an act that should not ride on
a session hours old -- a payment, a key handed out, an account deleted -- a
product asks them to prove who they are again, and is told what they proved
([login.md](login.md) § *Asked again*).

**What it sends**: the browser through the authorization endpoint, as for any
sign-in, with `prompt=login`, and `connection=<name>` where it wants one way
and not the page. The issuer draws the sign-in again whatever it remembers, and
a round trip to a provider asks the provider to authenticate them again where
that provider takes such a request.

**What it reads**: `amr` in the ID token that comes back, and whether it holds
what the product wanted. Each answer says what was proved at that request:

- `["totp"]` -- a code from their authenticator app, typed now by somebody
  whose session at the issuer stood. Somebody already signed in there who has
  an app is asked for it by itself, and not for the password again;
- `["password","totp"]` -- or `["password"]` for somebody with no app: the
  whole sign-in again, at the form;
- `["connection:<name>"]` -- a directory that says it asked them during the
  round trip.

The product holds the act to it, **for the person whose `sub` it is**: it
compares `sub` with whoever it has signed in, as it would for any of these, so
that a browser that came back as somebody else does not act for the one who
asked.

**No `amr` means nothing was proved at that request.** Somebody whose only way
in is a provider that takes no request to ask again -- Google's, GitHub's --
comes back with no `amr` unless the provider happened to ask them during the
trip. What to do then is the product's: say so and go on, or refuse. The
`credentials` scope tells it beforehand whether roster would ask them for
anything ([login.md](login.md) § *A relying party that asks what somebody
has*).

**`auth_time` alone is not the check.** It is the moment this issuer was
answered, which a provider that still knew the browser answers without asking
anybody anything; `max_age` is the same, and is not a promise that somebody
typed something. And a refreshed token says the `amr` of the flow its grant
began at, not of the refresh.

### What the walk asserts that no test can

`docker/itself.sh` exists because nothing ran this app. Its own tests use a fake
IdP, and `docker/flow.sh` walks the protocol with `curl` -- building the
end-session URL by hand out of the same values it registered the client with, so
it agrees with itself by construction. What was never checked is **the URLs this
app builds**, and the first one that was wrong was found by a person clicking
sign out in a cluster:

```
Logout failed because query parameter post_logout_redirect_uri is not a
whitelisted as a post_logout_redirect_uri for the client.
```

The walk also carries one rule that is easy to get wrong in a shell:

```sh
case "${l}" in
*error=*)
	die "the issuer refused the flow: ..." ;;
"${BASE}"*code=*) ;;
*) die "the code did not come back to the app: ${l}" ;;
esac
```

**The issuer's refusals come back to the app's own callback**, so matching the
host is not enough to say a flow worked. Checked for the host alone, an `?error=`
read as a success and what surfaced was the app refusing a code the issuer had
never issued.

## What the issuer has to be told

Two sides, and neither is in this repository's gift: the **clients** are
registered at Hydra by whoever owns the product, and Hydra's own **settings** are
a file on the other side of a network.

The client, from `deploy/clients/product.json`:

```json
{
  "client_id": "product",
  "grant_types": ["authorization_code", "refresh_token"],
  "response_types": ["code"],
  "scope": "openid offline offline_access profile email",
  "token_endpoint_auth_method": "client_secret_basic",
  "redirect_uris": ["https://roster-product.roster.svc.cluster.local:5555/callback"],
  "post_logout_redirect_uris": ["https://roster-product.roster.svc.cluster.local:5555"]
}
```

`post_logout_redirect_uris` is the field the `itself` shape needs and the `behind`
shape has no use for -- the app asks to come back to **its own origin**, which is
not its callback, and a registration with only the callback in it is the defect
quoted above. A proxy that cannot send a hint cannot ask, so it registers none.

A client with **no browser** registers differently, and the two fields that differ
are both the device grant rather than a mistake: `token_endpoint_auth_method` is
`none`, because a binary somebody installed cannot hold a secret, and the grant type
is `urn:ietf:params:oauth:grant-type:device_code`. What it keeps is
`redirect_uris` — registered for **nothing but saying which tenant**, since a device
flow carries no redirect and that is what the answer is read off. A device client
with none has the right password refused, and `roster login doctor` says so.

A **command line** that signs somebody in through their browser registers its
loopback addresses beside the tenant's own host:
`"redirect_uris": ["https://contoso.app.example/callback", "http://127.0.0.1/callback", "http://[::1]/callback"]`.
The port is whatever the command opened when it runs, and Hydra matches any port
against a registration of the same address, path and query. A loopback address
says nothing about the tenant, so the tenant comes from the other address, which
nothing redirects to; the same client does the device grant too. It is
**public**, as a device's is -- `none`, no secret, PKCE -- with the code grant,
the device grant and `refresh_token`, and the audience of the API it calls:
`deploy/clients/cli.json` ships it, and `docker/terminal.sh` walks it.
[A command line](login.md#a-command-line) describes the registration and
the checks `roster login doctor` makes.

The clients shipped here carry **both words for a refresh** in their scope,
`offline` (Hydra's) and `offline_access` (the standard's, and what a terminal
asks by default). With `offline` alone the default request fails with
`invalid_scope`. Use the terminal's registration even when the command line
always [uses the device grant](login.md#a-device-with-no-browser). A device-only
registration gives `roster login doctor` no way to tell that it needs a refresh.

And Hydra, six variables of it (`compose.yaml`, and the same six in
`deploy/hydra.yaml`):

| | |
| --- | --- |
| `URLS_SELF_ISSUER` | every URL in the discovery document is built from this, so it has to be a name the **relying party** resolves |
| `URLS_LOGIN`, `URLS_CONSENT` | the Login App's pages |
| `URLS_LOGOUT` | where it asks whether somebody meant to sign out. Missing, Hydra ends the session itself and the app is never asked |
| `URLS_POST_LOGOUT_REDIRECT` | where a hintless sign-out lands. Unset, that is Hydra's administrator-facing fallback |
| `URLS_DEVICE_VERIFICATION` | where somebody holding a code a device printed is sent. Unset, that is another administrator-facing fallback |

## The gates, and what each can see

```sh
roster login doctor --hydra …
./scripts/hydra.sh      # compose: doctor, then ten walks
./scripts/cluster.sh    # k3d over deploy/, and itself.sh as a Job inside it
```

| | what it answers | in |
| --- | --- | --- |
| `roster login doctor` | are the clients registered in a way this stack works with, and what was Hydra **told** | a second |
| `docker/flow.sh` | does a real Hydra's protocol fit the Login App | compose, and a cluster |
| `docker/behind.sh` | does a **standard third party** accept this issuer, and what does its session say | compose, and a cluster |
| `docker/door.sh` | does a **real reverse proxy** do what the door needs of it, and does what a refused script is told get it a key | compose |
| `docker/itself.sh` | do the URLs **our app builds** work | compose, and a cluster |
| `docker/device.sh` | does a client with **no browser** get a token, and does polling before anybody typed the code get nothing | compose |
| `docker/terminal.sh` | does a terminal's **public** client sign in with PKCE and no secret, by the browser and by the device grant, refresh by `offline_access`, and sign out by revoking | compose, and a cluster |
| `scripts/cluster.sh` | does any of it work over the real manifests, with no `--dev` -- including **after the registration changes under the running pods** | k3d |

`login/doctor.go` is the cheapest of them and the one that would have caught
three of the four defects a person found in a browser: a missing
`post_logout_redirect_uris`, a `token_endpoint_auth_method` nothing here sends, a
client whose redirects no tenant answers at. It reports and
changes nothing -- the fix is in a declaration this app cannot reach. A Hydra
that does not answer within ten seconds is reported, on either port, and a probe
that could not be made is reported as not checked.

`compose.yaml` runs Hydra with `--dev`, which **disables critical security
checks** in Hydra's own words, and that is on purpose: taking it out is a
TLS-terminating proxy, a certificate authority every container trusts, and every
URL in every walk. `scripts/cluster.sh` is where that is paid, and three rules
`--dev` was hiding cost a run each:

- a relying party's callback **must be https** -- *http is only allowed for hosts
  with suffix 'localhost'* -- so `examples/product` grew `--tls-cert`/`--tls-key`
  and the rig issues it a certificate from the same CA
- `serve.public.tls.enabled` is **not** implied by setting a certificate path,
  and without it Hydra serves plain http silently while the relying party fails
  with *server gave HTTP response to HTTPS client*
- the Login App answers **404** at `/login` unless `login.page.dir` says where
  the page is, which from a browser looks like the issuer is broken

The two shapes that used to be covered nowhere (roster issue #12, closed) are
both in `scripts/cluster.sh` now, and each needs a cluster for its own reason.
**A registration changed under a running pod** is the `AuthStyle` story above,
invisible to every gate that starts a fresh process: the rig changes the declared
client, re-syncs, and asserts that a sign-in fails, that **restarting the app does
not cure it**, and that putting the registration back cures it with no restart.
**Behind something that ends TLS** is the other: an nginx in front of Hydra with
the issuer's public name, so `X-Forwarded-Proto` is exercised and nothing in the
stack serves its own TLS.

## See also

- [`docs/relying-app.md`](relying-app.md) — what a product that keeps a session
  of its own keeps asking roster afterwards, and the package that asks
- [`docs/login.md`](login.md) § *What changes when Hydra is in front* — the same
  loop from the issuer's side, hop by hop
- [`docs/position.md`](position.md) § *It does not replace a reverse proxy* — why
  the proxy shape is the one most services are already in
- [`examples/sso`](../examples/sso) — the **other** direction: a provider above
  roster, somebody arriving from Google or Entra and roster asked who that is.
  Pointing it at roster's own Hydra would be circular
- [`deploy/README.md`](../deploy/README.md) — the manifests these run over
