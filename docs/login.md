# Signing in

What happens when somebody types a password, end to end, and the HTTP contract a
sign-in page of your own is written against.

Four things in this repository do this for real, and they are the detail behind
every picture below: `login/` is the Login App (`roster login serve`), `account/`
is the front door a customer's own people arrive at, `examples/sso` is a product
app that signs somebody in and reads its own record back, and `examples/product`
is a product app in front of Hydra. `docker/flow.sh` walks the first through a
real Hydra; [relying-party.md](relying-party.md) is the last two.

## Two directions, and one word for both

*Single sign-on* is said of two different things here, and they face opposite
ways.

```
arriving   Entra ────▶ a front door ────▶ roster

           a tenant's own people sign in with the directory their tenant
           already has. The front door is the relying party at Entra, and
           `Connection` is the row that says which.

leaving    roster ────▶ the Login App ────▶ Hydra ────▶ the products

           this deployment's own products share one sign-in. Hydra is the
           issuer, and the Login App tells it who.
```

Neither direction is roster's to walk. In the first, somebody has to send the
tenant's client secret to Entra and check Entra's signature, and
`connection.proto` says that somebody is not roster: roster may keep the secret,
sealed, and hands it to the front door that walks it, which sends it. In the second, somebody has to sign what the
products verify, and [position.md](position.md) says that somebody is Hydra.
What roster does in both is answer *who is this*, once, and own the answer.

The account app walks the first and never the second. The Login App walks both,
because a browser Hydra sent it may still arrive through a directory. § *The user
console, through the front door* is the first direction seen from the user
console, which cannot walk it either and sends the browser to the front door
instead.

## One app, or several

**One app: you do not need Hydra.** The picture below is complete, and nothing is
signed.

**Several apps, one sign-in: you do.** An app's cookie means nothing to the next
product, and the thing that fixes it -- a credential with an issuer, a JWKS
endpoint, expiry, refresh and revocation -- *is* OIDC. Writing it yourself is
writing Hydra.

So the question is never *password or OIDC*. It is **one relying party or many**,
and an air-gapped single app needs neither. [position.md](position.md) § "Single
sign-on does not make roster bigger" is the same decision from roster's side.

## The path, without Hydra

```mermaid
sequenceDiagram
  participant B as browser
  participant A as the product app
  participant R as roster

  B->>A: POST /session<br/>{tenant, alias, password}
  A->>R: VouchService.Verify<br/>who{tenant, alias}, secret
  Note over R: Holder by @tenant/alias<br/>Credential by (holder, "password")<br/>argon2id, constant time<br/>failures, lockout
  R-->>A: {ok, holder, tenant}
  A-->>B: 204<br/>Set-Cookie: session

  B->>A: POST /app.AssetService/List<br/>Cookie: session
  Note over A: cookie → session → frame<br/>wall narrows to tenant
  A-->>B: 200 {items:[…]}
```

**roster never sees *this* browser.** The data plane is called by machines, and
the session is the app's, because a cookie belongs to the origin the browser is
actually talking to.

roster does serve browsers of its own -- the admin console, on the control
plane, and the user console (§ *The user console, through the front door*), on a
cookie roster mints and checks (`AuthService.SignIn`). Neither is a product's,
and nothing about a product's sign-in passes through them.

### What each side answers

| | |
| --- | --- |
| `POST /session` → **204**, no body | The cookie is the answer. What a page needs *about the person* is a request it should make, against the same server and behind the same wall |
| `POST /session` → **401** | Wrong password, unknown person, no such tenant -- one answer for all of them |
| `Vouch.Verify` → `{ok:false}` | Same, and it takes the same time |
| `Vouch.Verify` → `{date_unlocked}` | Too many wrong answers in a row closed the account for a while -- ten and fifteen minutes unless `vouch.lockout` says otherwise |
| `DELETE /session` → **204** | The row is deleted, so the key is dead in every browser at once |
| any RPC → **401** | No cookie, a cookie naming nothing, an expired session, or a session naming somebody since erased |

**Every refusal looks the same on purpose.** An unknown person, a person with no
password and a wrong password are one answer, and the first two burn an argon2
comparison so that they take as long as the third -- otherwise the response time
answers *does this account exist*, which is the question somebody working through
a list of addresses is asking. The one refusal that is distinguishable is a
lockout, which is a deliberate trade: it says the person exists, and the
alternative is somebody locked out being told nothing and trying forever.
`server/vouch`'s package comment has the rest, including what a lockout does
**not** fix. It counts on the account, so whoever can name one can close it from
anywhere; what bounds how many one address closes is the front door's
`limit.address`, which a door on the internet says
([operating.md](operating.md), *A front door on the internet*).

### The app's session, and what is in it

Worth being exact, because *session* is a word people fill in differently and the
mechanism decides what is possible afterwards.

payday's answer is `auth/authsession`: the cookie's value is **32 bytes from
`crypto/rand`**, base64url, and it is a **handle** -- not a token, not a hash of
one, carrying no claims, no signature and no expiry a client can see. What it
handles is a row in the app's own store holding the actor, the tenant, a
`frame.Grant`, an absolute expiry and an idle one. A key naming no row is simply
not a session.

Two consequences follow, and both are the point:

- **Signing somebody out is a delete**, immediate everywhere that cookie was
  used. There is nothing to wait out.
- **The cookie is worthless to any other app.** It names a row in this app, and
  the next product has no such row -- which is exactly what Hydra is for, one
  section down.

Nothing about the person is copied into the row, so a session cannot be a stale
copy of somebody: the name, the teams and the permissions are read when there is
a screen to draw. And an app holding a session keeps **no password** -- the
plaintext passes through its process on the way to roster and is written nowhere.
An app that wants a row of its own for the people it has seen makes it on the
first call *after* signing in rather than at sign-in, so `date_created` there
means *first seen here* rather than *signed in once*. roster's name for the same
person is not copied there unless the app sorts, searches or joins by it, and a
copy is then written again after every sign-in, because one written once is
wrong for good the first time somebody marries ([relying-app.md](relying-app.md)
§ *What an app keeps of somebody, and what it asks*).

## What changes when Hydra is in front

Less than it looks like, and **roster does not get smaller** -- Hydra has no user
database and authenticates nobody. It hands a `login_challenge` to a Login App
and waits to be told a `subject`, and choosing that string is the problem roster
exists for.

```mermaid
sequenceDiagram
  participant B as browser
  participant A as product app
  participant H as Hydra
  participant L as Login App
  participant R as roster

  B->>A: /login
  A->>H: 302
  H->>L: challenge
  Note over L: Entra / GitHub
  L->>R: identity
  R-->>L: Holder.id
  L-->>H: accept{sub}
  H-->>A: code
  A->>H: exchange
  H-->>A: id_token
  A-->>B: Set-Cookie<br/>(the same opaque cookie as above)
```

Line by line, against the no-Hydra picture:

| | without Hydra | with Hydra |
| --- | --- | --- |
| who asks roster | the product app | the **Login App** |
| what it asks | `VouchService.Verify` | `Identity` → `Holder.id` and then `Vouch.Accept`, or `Vouch.Delegate` for a password |
| what the product app gets back | `{ok, holder, tenant}` | an `id_token` carrying the same `sub` |
| the cookie | the app's own, opaque | **unchanged** -- the app's own, opaque |
| a second product | has to sign in again | is already signed in, at Hydra |

The token is used **once**, at the callback, to find out who this is. It is not
stored, not compared on later requests and not given to the browser -- there is
nowhere safe in a browser to keep one. After that, the picture is the one at the
top of this page, so the app-side code barely moves: `authsession` asks for a
`Verify` either way, and what changes is what fills it.

**roster ships the Login App**: `login/`, run as `roster login serve`. It reads
the challenge, draws the same `frontdoor` forms **and the operator's providers**,
and answers `acceptLoginRequest{subject}` with a `Holder.id` either way. The
consent hop then reads the person once, *as them*, and puts `preferred_username`,
`name`, `teams`, a **verified** address and -- for a relying party that grants on
names -- the `groups` shown to that client, and for one that grants on accounts
at a provider, the `identities` linked to them, into the `id_token`, each only
if the client asked for the scope that carries it. What it never puts there is `methods`
-- roster's answer about roster, which a product holding a copy of would hold a
stale one.

Which tenant a flow belongs to comes from the **redirect the authorization
request named**, read out of the challenge over Hydra's admin API and resolved
through that tenant's own `Host` row. Not the hostname the browser arrived at:
Hydra has one `urls.login` for the whole issuer, so every flow lands here under
one name and the arrival host says nothing about anybody.

What a name resolved to is **remembered a minute**, as the account app
remembers one, and then asked about again: which tenant it is, and that
tenant's alias and what it is called. So a name that moved to another tenant
signs that tenant's people in within a minute, and a tenant whose alias or name
changed is addressed and drawn by the new one, with no restart. It was kept for
the life of the process, and a changed alias was every password of that tenant
refused until one (`TestATenantsNewAliasSignsItsPeopleInOnceAMinuteHasPassed`,
`TestANameThatMovedSignsInTheTenantItMovedTo`). A round trip to a provider that
was already under way is finished as the tenant it began with, which is ten
minutes at most.

It was the OAuth **client**, through a map this app was configured with
(`login.clients`), and that had to go: one product serving a hundred tenants is
one client, so a discriminator that is the client forces a Hydra registration per
customer -- for a fact roster already holds. Several clients per tenant still
reach one sign-in, because one sign-in across two products is the case Hydra is
for at all; they resolve here through the redirect each names rather than through
a list.

A browser picks its `redirect_uri` from the set its client registered, and Hydra
refuses anything else -- so what picking another tenant's buys is nothing: the
password is then checked against that tenant's holders, at a front door that is
public anyway. A client whose redirects are several tenants' is the product the
paragraph above is about, and each of its flows is about the tenant whose
redirect it named. `roster login doctor` says so and fails no run for it; it
used to report that client as broken, which was the check saying the opposite
of this page. What it leaves to the product is telling its tenants apart, by
the redirect, because a token says nothing of the tenant (§ *What a token says
of somebody*). The one such client that is broken is one that can do the device
grant: a device flow names no redirect, so of two tenants' it is about neither
(§ *A device with no browser*).

**A tenant's new name is a callback of the clients served at it** (#708). A
product served at a name per tenant (`acme.loft.example`) is one client with a
callback at every name, and Hydra refuses a redirect its client does not list.
Where `login.callbacks` says which names a client is served at, the Login App,
which holds Hydra's admin address, adds the callbacks to that client's
registration as a tenant is given a name:

```yaml
login:
  callbacks:
    - client: loft
      names: ["*.loft.example"]          # an exact name, or *. and one label
      redirects: ["https://{name}/auth/callback"]
      after_logout: ["https://{name}/"]  # may be left out
```

It reads every `Host` name (`HostService/List`, as its key) at start, on each
`SYNC_REASON_NAMES` the stream hears, when the stream comes back, and at least
every minute; and each client's registration at start, after each reading of
the names and every ten seconds, since a deployment that declares its clients
in files writes the whole document at a sync. What is missing is appended by a
JSON patch, an `add` at `/redirect_uris/-` or `/post_logout_redirect_uris/-`
for each URL, and the client is read again; three patches at most in a round,
and what is still missing after that is read again ten seconds on. Each patch
is said in the log at `INFO`, with the client and what it added.

An append sends nothing of what was read, so the Login App puts back no list it
read earlier. Hydra itself reads the client, applies the patch and writes the
whole of it, and has no compare-and-set (a patch's `test` it refuses), so of
two writes at the same moment one may be lost. The Login App's is added again
within the period. Somebody else's -- a sync of the declared client in that
same moment -- is theirs to run again. Two replicas that add the same URL at
once may list it twice, which Hydra takes and which does nothing. Hydra refuses
a `post_logout_redirect_uri` at the scheme, host and port of no redirect, and a
redirect with a fragment, so an entry that would write either is refused at
start.

**It adds and never takes away**, as `resources` and `deploy/clients.yaml` do: a
callback at a name no tenant has does nothing, since a flow that names it
resolves to no tenant and one that names none passes it by, and `roster login
doctor` says which those are for a person to prune. It writes
nothing else of a client and registers none: what a client is stays the
product's. A name no entry covers is left to whoever registers it by hand, so a
customer's own domain is written out as an exact name. A failure -- Hydra down,
a refusal -- is logged as it begins and as it ends and tried again; a sign-in
never waits for it (`TestATenantsNewNameIsACallbackOfTheClientsServedAtIt`,
`TestARegistrationPutBackWithoutTheCallbacksIsMended`,
`TestAPatchAnotherWriterOverwroteIsMadeAgainAndTheirsStands`,
`TestAClientWithNoListsIsGivenThem`,
`TestNothingIsTakenAwayWhenANameGoes`,
`TestAnIssuerThatIsDownIsTriedAgainAndASignInIsAnsweredMeanwhile`). It is
refused beside `login.tenants`: a door outside for some tenants is not to list
every tenant's names.

What follows for a product served at many tenants: a flow of that client that
names no redirect of its own -- a command line's, at a loopback address, or a
device's -- is read off the registration, which has many tenants' names, and is
refused as having two answers. So a command line or a device of such a product
is a client of its own, per tenant, as it was.

### A command line

A command line that signs somebody in through their browser redirects to
the loopback interface on whatever port it could open,
`http://127.0.0.1:<port>/callback` (RFC 8252 §7.3), and that address is the same
on every machine and in every tenant: it **says nothing about the tenant**. A
loopback redirect -- `http`, at the IP literal `127.0.0.1` or `[::1]`, any port,
any path -- is read as a flow that named no redirect, and the client's
registration answers, with the one tenant of its hosts that are not loopback
addresses: each is asked about in the order registered, a name nobody has is
passed by, and several names of one tenant are one answer. So a
command line's client registers its loopback address **beside** a redirect at
the tenant's own host, which nothing redirects to and which is what says whose
it is:

```json
"redirect_uris": ["https://contoso.app.example/callback", "http://127.0.0.1/callback", "http://[::1]/callback"]
```

An app's command line need not write that flow, nor any other: `authcmd` is its
`auth login`, which walks this in a browser, the device grant, or the pages of
this app with a password typed at the terminal
([usage/command-line.md](usage/command-line.md)), and `relying.Api` is who the
access token is at the API it calls ([relying-app.md](relying-app.md) § *A server
called from a terminal: `relying.Api`*).

**What a terminal's client registers**, whole -- `cli` in `compose.yaml`, and
`deploy/clients/cli.json`, which ships it:

- **public**: `token_endpoint_auth_method: none`, and no secret. A binary
  somebody installed keeps none -- one written into it is in every copy, and
  so nobody's -- and PKCE is what proves the code is spent by whoever asked for
  it. It was registered with a secret, which was a registration nobody could
  ship
- **the three grants**: `authorization_code` for the browser,
  `urn:ietf:params:oauth:grant-type:device_code` for a terminal with no browser
  at hand (§ *A device with no browser*), and `refresh_token`, since it keeps
  one and revokes it to sign out
- **the two loopback callbacks**, `http://127.0.0.1/callback` and
  `http://[::1]/callback`, each registered, and **the tenant's host** beside them
- **the `audience` of the API it calls**, which its access token is for
- **both words for a refresh** in its scope, as in `openid offline offline_access
  profile email`. `offline` is Hydra's word and `offline_access` the standard's,
  which `authoidc.Terminal` asks for by default. Consent grants the scopes the
  client asked for.

`roster login doctor` checks a public client with a loopback callback for
the `refresh_token` grant and, if present, both words in `scope`.
[Device-only clients](#a-device-with-no-browser) are exempt.

| what the terminal's registration carries | finding | what the person sees |
| --- | --- | --- |
| No `refresh_token` grant | `fragile` | Once the access token expires, the terminal needs another sign-in. |
| `refresh_token` and only `offline` | `broken` | The default request for `offline_access` fails with `invalid_scope`. |
| `refresh_token` and only `offline_access` | `fragile` | A terminal set to ask for `offline` gets `invalid_scope`. |
| `refresh_token` and neither word | `fragile` | The terminal has no scope it can use to ask for a refresh token. |

A `broken` finding makes the command exit with status 3. A `fragile` finding
alone leaves the exit status at 0. Correct the client's registration at the
issuer and run the check again.

A terminal registers no `post_logout_redirect_uris`. It ends its sign-in by
revoking its refresh token, and no browser comes back to it, so `roster login
doctor` asks a public client with a loopback callback for none
(`TestDoctorAsksNoTerminalWhereItComesBackAfterSigningOut`). `docker/terminal.sh`
walks it on both rigs: the code grant back to a loopback port it was not
registered with, with PKCE and no secret; the person of the tenant whose host it
registered; the access token's `aud`, and its `scope` beside `scp`; the device
grant; a refresh asked by `offline_access`; the spent refresh token refused; and
the refresh token revoked, after which a refresh is refused.

What Hydra (v26.2.0) asks of the registration for **any port** to match is a
registered redirect with the same IP literal, path and query as the request's:
it leaves the port out of the comparison on both sides, so `http://127.0.0.1/callback`
matches `http://127.0.0.1:53117/callback`. `127.0.0.1` and `[::1]` are two
registrations, for a command line that listens on either. `localhost` is not a
loopback address here -- RFC 8252 §8.3 tells a native app not to use it, Hydra
compares it exactly, and it is a name, which a tenant can claim with a `Host` row
and is then that tenant's like any other. A client of loopback addresses alone
names no tenant and every flow of it is refused, saying so; with hosts beside
them that no tenant has, it is refused saying that; and with two tenants'
hosts beside them it is two answers, as without them, refused naming the two.
A roster that does not answer while one is asked about is an error, not a name
nobody has. `roster login doctor` counts tenants the same way and no loopback
address as a tenant's, so a client of one tenant's
host and loopback addresses passes, device grant or not, and one of loopback
addresses alone is reported broken (`TestACommandLinesLoopbackRedirectIsTheTenantItsClientRegistered`,
`TestDoctorCountsNoLoopbackAddressAsATenant`,
`TestARegistrationIsAboutTheOneTenantItsNamesAre`,
`TestDoctorCountsTenantsAsTheLoginAppDoes`).

### Consent

For [an admitted client](#who-may-sign-in-to-a-hydra-client), the consent hop
**grants what the client asked for and draws nothing**, which is
`consent: skip`, the default and a decision: every client this app can have was
registered by the deployment for one of its own operators, and a screen for an app
the operator wrote is a dialog people learn to click through. `consent: ask` draws
one. Neither mode lets a person grant *less* than was asked -- an app that asked
for a scope generally stops working without it, so the choice would be between
*allow* and *allow, then find out something is broken*. And a **device's** flow
is drawn the screen under either: what brings a browser to it is a code, not a
client's redirect, and the consent is the first screen that can say whose device
it is (§ *A device with no browser*).

How a deployment turns it on is [operating.md](operating.md) § "One process, or
six"; `compose.yaml` runs the whole of it, Hydra included.

### Every hop, and the call it makes

The picture above is the shape. This is the wire: every redirect, every endpoint
and every RPC, in order, for the two routes that reach a `Holder.id`.
With [client admission](#who-may-sign-in-to-a-hydra-client), insert
`HolderService/Reaches` as the Login App before each login or consent
approval that requires a permission.

Both are the Login App's, and both are the account app's -- the two front doors
draw the same forms over `ts/lib/signin.tsx` and are the same relying party over
`arrives`. What differs is the ending: the account app finishes at its own cookie,
and this one finishes at `acceptLoginRequest{subject}`. What the two routes share
is the last fact and nothing else, which is the point: the `sub` a product sees
names the same person whichever door they came through. roster is the relying
party in neither -- `connection.proto` says why.

#### A password, with Hydra in front

```mermaid
sequenceDiagram
  autonumber
  participant B as browser
  participant P as product app
  participant H as Hydra
  participant L as Login App
  participant R as roster

  B->>P: GET /login
  P-->>B: 302 → /oauth2/auth?client_id=…
  B->>H: GET /oauth2/auth
  H-->>B: 302 → /login?login_challenge=…

  B->>L: GET /login?login_challenge=…
  L->>H: GET /admin/oauth2/auth/requests/login
  H-->>L: {client, skip, subject, requested_scope}
  Note over L: the redirect it named says which tenant,<br/>and so the roster-at every call below declares
  L-->>B: the page
  B->>L: GET /flow?login_challenge=…
  L-->>B: {brand, client, scope}

  B->>L: POST /session {alias, password}
  L->>R: VouchService.Delegate
  R-->>L: {ok, holder, satisfied, token: rd_…} · {satisfied, available} · {date_unlocked}
  L-->>B: 204 · 200 {factors} · 401

  opt a second factor
    B->>L: POST /session/continue {kind, name, secret}
    L->>R: VouchService.Delegate {continuation}
    L-->>B: 204 · 401
  end

  B->>L: POST /accept?login_challenge=…
  L->>R: MeService.Get, as the person
  L->>H: PUT …/requests/login/accept {subject: Holder.id}
  H-->>L: {redirect_to}
  L-->>B: {redirect_to}
  B->>H: the redirect
  H-->>B: 302 → /consent?consent_challenge=…

  B->>L: GET /consent?consent_challenge=…
  L->>H: GET /admin/oauth2/auth/requests/consent
  L->>R: MeService.Get, as the person
  L->>H: PUT …/requests/consent/accept {grant_scope, session}
  L-->>B: 303 → Hydra
  B->>H: the redirect
  H-->>B: 302 → /callback?code=…
  B->>P: GET /callback?code=…
  P->>H: POST /oauth2/token
  H-->>P: {id_token}
  P-->>B: Set-Cookie: session
```

| | the call | what it settles |
| --- | --- | --- |
| the challenge | `GET /admin/oauth2/auth/requests/login` | which **client**, and the redirect it named -- whose host is the tenant (§ *What a front door needs*). Asked before a form is drawn, so a challenge this app fronts nobody for fails here rather than after somebody has typed a password |
| `skip` | `MeService.Get`, as the person | Hydra already knows this browser, within `remember`. `acceptLogin(v.Subject)` straight away **if this app can still read that person** -- its session is there, its delegation is alive, and it is the subject's. The subject is Hydra's and this app does not second-guess it; what it checks is that the consent hop will be able to fill the claims. Otherwise the form, as if Hydra remembered nothing, and `login_required` for a client that asked for `prompt=none` |
| the page | `GET /flow` | `{brand, client, scope}`, and `again` where somebody signed in here is asked their authenticator app by itself (§ *Asked again*). The page may not ask Hydra and this app may, so this is the one endpoint it has |
| the first form | `VouchService.Delegate` | 204 signed in · 200 one factor proved, another to prove · 401 everything else. `Delegate` and not `Verify` because a yes has to come back with the `rd_` the consent hop reads `Me.Get` with. Where the tenant says `config.routed_only` and what was typed is an address at a mail domain that names a connection (`FrontService.WhereFrom`), roster is not asked: 403 with where that domain's people sign in (§ *A domain's people, through their domain's connection only*) |
| the second form | `VouchService.Delegate` with the continuation | the app holds no half-signed-in state: the continuation is roster's, short-lived and single-use |
| the accept | `MeService.Get`, as the person; `PUT …/login/accept` | **`subject` is the `Holder.id`.** Nobody is named until every form is answered -- accepting after the first would hand a product a token for somebody who proved half of what the deployment asked for. And nobody is named but **the sign-in made at this challenge, still standing**: the session answers the challenge its form was posted at and no other, in that challenge's tenant, and roster is asked who is there before Hydra is told -- signed out of, signed out everywhere or suspended is a 401 and Hydra hears nothing (§ *The last hop answers the sign-in made for it*) |
| the claims | `MeService.Get`, as the person | `preferred_username`, `name`, `teams`, a **verified** address, `groups`, `identities` -- each only if the client asked for the scope that carries it, and each as § *What a token says of somebody* says. Never `methods`. `teams` is the aliases of the person's teams -- an organisation's structure, and nothing a product should grant on. It was `groups`, which relying parties read as permission groups; roster's own `Group`s are in a token only as `groups`, and only the ones a `GroupExposure` shows to the client the token is for (§ *A relying party that grants on groups*) -- what somebody may do is otherwise `HolderService/Reaches` ([apps.md](apps.md)) |
| the grant | `PUT …/consent/accept` | `consent: skip` grants and draws nothing; `ask` draws the screen and `POST /consent` is its answer, told `{redirect_to}` as the accept is. A device's flow is drawn the screen either way. With nobody here to read the subject -- a session that ended between the hops of one flow, or somebody signed out everywhere or suspended between them -- the client is refused with `login_required` (`PUT …/consent/reject`) rather than granted `sub` alone, **whatever it asked for**: the read is also how this hop knows the subject is still somebody |

The delegation this app minted is **kept** after the grant, for as long as Hydra
remembers the browser, because the next flow Hydra answers without a form reads
the claims with it (§ *The app's own session, and why it is not shorter*). Only
where `remember` is zero is it spent at the grant: the cookie is ended there and
the delegation revoked at roster (`Door.End`), since no later flow comes back for
it, and a credential that outlives its use is one somebody has to remember to
revoke. A sign-out through the issuer ends both the same way (§ *Signing out
reaches the issuer*).

#### An account at a provider, with Hydra in front

The same walk with the two forms replaced by a round trip. Everything after the
identity is the password path's last three hops, unchanged.

```mermaid
sequenceDiagram
  autonumber
  participant B as browser
  participant H as Hydra
  participant L as Login App
  participant E as Entra
  participant R as roster

  Note over B,L: /login?login_challenge=… as above
  B->>L: GET /flow?login_challenge=…
  L->>R: ConnectionService.List
  L-->>B: {brand, providers:[{name}], password}

  B->>L: GET /provider?login_challenge=…&connection=entra
  L->>R: ConnectionService.Get
  R-->>L: {issuer, client_id, scopes, secret_ref}
  Note over L: a deployment's secret_ref is resolved here.<br/>roster stores it and never reads it
  L-->>B: 302 → Entra, state in a cookie
  Note over L,E: with a PKCE challenge and a nonce,<br/>and redirect_uri /callback/contoso/entra
  B->>E: the authorization request
  E-->>B: 302 → /callback/contoso/entra?code=…&state=…

  B->>L: GET /callback/contoso/entra
  opt secret_ref is roster:kept
    L->>R: ConnectionService.Reveal {ref, issuer}
    R-->>L: {secret}
  end
  L->>E: POST /token with the verifier and the secret, and verify the id_token and its nonce
  E-->>L: {sub, oid, email, name}
  L->>R: IdentityService.Get {tenant, provider, subject}
  Note over L,R: subject is the claim the connection names:<br/>sub, or oid for Entra
  alt not found, and the connection names oid
    L->>R: IdentityService.Get by the token's sub
    L->>R: IdentityService.Resubject {oid}, once
  end
  alt never seen here
    R-->>L: NotFound
    L->>R: HolderService.Add (Enrol), then IdentityService.Add
  end
  L->>R: VouchService.Accept {provider, subject}
  R-->>L: {holder, delegation}
  L->>R: HolderService.Fill {check_only}
  R-->>L: {initialized, nameless, pictureless}
  opt first external sign-in
    opt missing fields
      L->>E: userinfo or picture as needed
    end
    L->>R: HolderService.Fill {display_name, picture, image}
  end
  L->>H: PUT …/requests/login/accept {subject: Holder.id}
  L-->>B: 303 → Hydra, and on to consent as above
```

| | the call | what it settles |
| --- | --- | --- |
| the buttons | `ConnectionService.List` | what `/flow` answers beside the brand. The **name** and nothing else: the issuer is where the browser is about to go, `secret_ref` is the operator's, and what to call the button is the page's |
| a product's own buttons | `request_url`, and `ConnectionService.List` | a product whose sign-in screen is its own names the button somebody pressed as `connection=<name>` on the authorization request. Hydra keeps the request whole and ignores the parameter, so `GET /login` reads it there and answers with a 303 to `/provider` for that connection instead of the page. A name the tenant has no connection by is the page, which lists what there is: a hint, not an order, and only ever one of the tenant's own |
| the form | `TenantService.Get`, `config.password` | whether there is a password form at all. Not a screen setting: roster **refuses** a password for a tenant with this off (`vouch.Offers`), so the page draws what is already true. Unset is yes |
| which operator | the challenge, again | `/provider` is in a flow, so the `Connection` rows read are the ones the tenant behind the redirect can see -- the call is narrowed to the holder that tenant nominated. fabrikam's challenge cannot reach contoso's directory |
| the redirect | `login.base` | **one origin for the whole app**, because Hydra sends every browser here under one name, and **one path per connection** under it: `<base>/callback/<tenant>/<connection>`, which is what a deployment registers at that provider. Which flow a callback belongs to comes from the state, a nonce naming a row this app kept; the path has to name the connection that flow went to, so a provider's code can only come back through its own connection's door -- one URL for every connection let a server of one tenant's send a browser on to another's provider and be handed the code that came back (a mix-up, RFC 9700 § 4.4) |
| the round trip's own checks | `arrives.Trip` | a **PKCE** challenge (S256) on every connection, whose verifier the exchange sends, so a code injected into somebody else's browser is refused by the provider itself; and on an OpenID connection a **nonce**, which the ID token has to carry back. GitHub issues no ID token, so it has the first and not the second |
| the client secret | `secret_ref`, or `ConnectionService.Reveal` | what the exchange is sent, where the provider wants one. A reference of the deployment's (`env:NAME`) is read here from the door's own environment. `roster:kept` is a secret the connection keeps, sealed under `vouch.keys`, which a tenant's administrator or a portal sent, and it is asked for **at the exchange and not before**, for the issuer the trip began at: a connection moved under a sign-in is not answered, so the issuer it left is never sent the secret given for another. Kept nowhere by this app, and in no log. A door whose role does not name `Reveal` -- one provisioned before it was there -- fails the sign-in and says so in its log: `roster login provision` again, or see `roster login methods`. `TestAConnectionsKeptSecretIsSentToItsIssuerAtEachSignIn` |
| the exchange | the provider's own | the Login App is the relying party, exactly as the account app is. Where the connection's row says the provider is, which is asked only at an address on the internet, and only over `https`, unless the deployment named the host (`login.private_hosts`; [operating.md](operating.md) § *Where a provider is asked*) -- and the issuer the row names now, with no restart when it moves |
| who may sign in | `login.enrol`, the tenant's `config.enrol`, `FrontService.WhereFrom`, `HolderService.SignsIn` | `invited` admits only somebody already linked; `expected` admits somebody an operator entered, matched by the **address** on their row; `domains` admits a stranger too where the tenant's own directory vouches for them -- their address verified, at a mail domain of the tenant that names the connection they arrived through (`WhereFrom`), on an account that is not a personal one at Google (no `hd`); `enrolling` admits any stranger, named by their address where the directory says it is verified and by a name nobody chose where it does not. **The front door's is the ceiling, and a tenant's narrows it**: what applies is the narrower of `login.enrol` and the tenant's `config.enrol`, read at the sign-in, and a tenant that says nothing gets the front door's. An address matches only when it is **proved**, or is an **invitation** -- written by somebody other than the person (`Email.entered_by`), vouched for by no directory, about somebody with no identity, credential or key yet, which `SignsIn` says. An address somebody wrote onto their own account, or a directory handed over unchecked, matches nobody: it would hand whoever arrived verified at that mailbox to the account that claimed it first. **Somebody matched who holds more than this app is not linked by it**: the first link is a way in written by the app, which writes none for anybody who holds what its own role does not -- so somebody entered and given a role is answered `403`, *an administrator of your organisation has to link it for you*, until one does, or links them ahead where the connection's subject is one an administrator knows (§ *Putting people in, and letting them arrive*). **Somebody erased is neither signed in nor made again**, under any of the four: their account and the address they proved are theirs until they are forgotten, and arriving by either they are answered `403`, *this account was deleted here*, until they are brought back or let go (the same section). **An address whose people sign in through another connection counts for nothing**, where the tenant says `config.routed_only`: verified at a mail domain of the tenant that names a connection other than the one they arrived through, it matches no invitation and enrols nobody, and somebody nobody has linked is answered `403`, *people with an address at … sign in here through … only*; nor does a personal Google account (no `hd`) verified at a mail domain that names the connection it arrived through, which is answered `403` whether or not it is linked (§ *A domain's people, through their domain's connection only*). `domains` and `enrolling` need `HolderService.Add`, which `roster login provision` puts on the nominated holder's role and never on the key |
| initial profile | `HolderService.Fill` | Once per new holder after a successful external sign-in. Only blank local fields receive the name and picture. The result never determines access. See [initial values](operating.md#a-picture-from-the-directory) and [display providers](profile-providers.md). |
| the sign-in | `VouchService.Accept` | the claim this app verified, exchanged for a delegation. Not `Verify`: there is no password here to check. Where the tenant says `config.routed_only`, a domain's person through a connection that is not theirs is refused, `FailedPrecondition`, and answered `403` with a sentence naming the connection they sign in through (§ *A domain's people, through their domain's connection only*); any other refusal here is this app failing, `502`, somebody suspended among them |
| the session | `Door.Accept` | minted here for the same reason the password path has one -- the consent hop reads the person **as them** to fill the claims |
| the accept | `PUT …/login/accept` | the `Holder.id`. The same string a password would have produced for the same person, which is what makes Monday-Entra and Saturday-password one `sub` |

**The account app is the same walk with no Hydra**, and it is the shape a
deployment with one relying party should still take: same package, same policy,
two different ends -- the tenant comes from the **host**
(`FrontService.WhoseHost`, so there is a redirect per tenant rather than one for
all of them), and it finishes at the app's own cookie.
`account/account.go`'s `login`/`callback` and `login/provider.go` are the two
endings; everything between them is `arrives`.

And the other direction is done: **signing somebody out in roster reaches
Hydra.** The Login App holds `SyncService` open -- one stream, on its deployment key and naming no tenant, so it hears every tenant's sign-outs, fronted or not -- and when
roster says somebody has been signed out everywhere, suspended or erased it tells
Hydra to forget them -- so the next product they open finds a form rather than a
fresh token. **Every client's grant goes with the browser**: a refresh token
hangs off what somebody granted a client, not off the browser, so a product
holding one refreshed on after a sign-out that only forgot the browser. An
access token already issued is not reached -- a JWT verifies until it expires.
roster does not know Hydra exists and this does not change that: the
stream says what has stopped being good in roster's own vocabulary, to any app
holding a credential, and turning that into a `DELETE` is the Login App's.

A change in permissions (`SYNC_REASON_REACH`) leaves the browser signed in
(`TestWhatSomebodyMayCallIsNoSignOut`). With [client admission](#who-may-sign-in-to-a-hydra-client),
the Login App also [rechecks grants for the affected holder](operating.md#granting-and-withdrawing-client-access)
and asks Hydra to revoke consent for mapped clients that holder can no
longer use (`TestAdmissionChangeRevokesOnlyTheLostClientGrant`). A change
to a tenant's names (`SYNC_REASON_NAMES`) causes the Login App to read
the names again for the issuer's callbacks.

For both kinds of revocation the Login App expects HTTP 204 from the
Hydra admin endpoint. A direct 404 also counts as complete because the
session may be gone already. Every other status, including 200 or 202,
triggers the corresponding retry policy. The Login App never follows
redirects for these requests. If an admin proxy is in front of Hydra,
make sure it passes through the DELETE and Hydra's response.

**What is promised of it, and what is not.** The stream replays nothing, so the
promise has two halves: what an instance heard, and what none did.

- **A sign-out an instance heard is carried until Hydra takes it.** What the
  stream says is written down and a worker tells Hydra, each call given ten
  seconds; one Hydra refuses or does not answer is tried again -- after a
  second, doubling to half a minute -- for as long as the process runs
  (`TestASignOutHydraWouldNotTakeIsTriedUntilItDoes`). What is still owed when
  the process stops is not handed to the next one: it is then a sign-out nobody
  heard, below.
- **Once.** A sign-out carried is not carried again because a stream dropped
  and came back (`TestAStreamThatCameBackSignsNobodyOutAgain`), and a new
  process does not act on a stamp from before it could have missed anything
  (`TestASignOutActedOnLongAgoIsNotActedOnAgain`). It did both, and the first
  write of any kind to a person's row after a restart -- a profile edit, a
  directory's sync -- signed them out of every product for a sign-out made
  months before.
- **A sign-out nobody heard is carried only if the gap was short.** One made
  while no instance was listening is known by the stamp on the person's row and
  nothing else, and an instance is sent that stamp when the row is next
  written, whenever that is. It acts on a stamp it had not heard when the stamp
  is no older than **ten minutes before that instance started**
  (`TestASignOutMadeWhileNobodyListenedIsCarried`) -- long enough for a
  rollout, and what somebody signed out inside it pays is being signed out once
  more. **A sign-out made while no instance listened for more than ten minutes
  is not carried to Hydra.**
- **A browser Hydra still remembers is asked for the form all the same.** That
  Hydra knows a browser is believed only where roster still reads the person
  behind it, which the app asks at every flow
  (`TestABrowserThisAppForgotIsAskedAgain`), and roster stops reading them the
  moment they are signed out everywhere, suspended or erased. So a browser
  Hydra remembers past a sign-out it never heard of is drawn the form.
- **What it leaves is a refresh token.** A grant Hydra was not told to revoke
  goes on refreshing until the token's lifetime, which is the issuer's to set
  -- `ttl.refresh_token`, or a client's own
  `authorization_code_grant_refresh_token_lifespan` and
  `refresh_token_grant_refresh_token_lifespan` -- and **no registration this
  repository ships sets one** (`deploy/clients/product.json`, `compose.yaml`),
  so it is Hydra's default, which on v26.2.0 is thirty days. A deployment
  should set it, as short as its products can bear: it is the bound on
  everything above that is not carried.
- **A sign-in waits for the sign-out before it.** Hydra forgets by subject, so
  a forgetting that lands after somebody's next sign-in takes that sign-in with
  it. While one is on its way, Hydra is told of a sign-in by the same person
  only after it, for five seconds at most
  (`TestASignInIsToldToHydraAfterTheForgettingItFollows`). What that does not
  save is a flow Hydra began while it still remembered the browser -- a page
  that sent its browser to sign in in the moment between the sign-out and Hydra
  hearing of it: Hydra v26.2.0 refuses that flow's code (`invalid_grant`), and
  the flow after it works.
- **A stream roster refuses is asked for again.** No broker
  ([operating.md](operating.md) § *Running more than one*), or a key whose list does not
  name `SyncService/Watch`: the app says so once, as an error, goes on signing
  people in, asks again every ten minutes, and says when roster serves it
  (`TestAStreamRosterRefusesIsAskedForAgain`). Until then it hears nothing, and
  everything it would have heard is a sign-out nobody heard.

### A page of your own, and the contract it writes against

The page in `ts/login/` is **one implementation** of the surface below, not the
surface. A deployment that wants its own sign-in screens builds them and points
`login.page.dir` at the result; one that serves them from its own static server
leaves the setting out and keeps the endpoints. Under one constraint that is not
negotiable: **this app sends no CORS headers**, so the page has to reach
`POST /session` and `POST /accept` as **same origin** -- in practice a proxy
putting the page and this listener under one name.

**And it takes nothing that changes something from any other origin.** Every
`POST` below, and the `DELETE`, is answered 403 when the browser says the request
is another origin's -- `Sec-Fetch-Site`, or `Origin` against `Host` for a browser
that does not say -- so that proxy passes those three headers as the browser
wrote them. Another host of the same domain is another origin, which a cookie's
`SameSite` does not stop; and most of these routes need no cookie at all. A
request that says neither header is not a browser's and is let through. No
screen is drawn inside another site's (`frame-ancestors 'none'`). It is the
account app's rule and the same wrapper, `frontdoor.Guard`
(`TestTheLoginAppsOwnRoutesTakeNoRequestFromAnotherOrigin`).

⚠️ **Empty means this binary serves no page at all**, and what a browser gets at
`/login` is a **404** with *this deployment serves no sign-in page*. It looks
exactly like the issuer being broken, and the two ways to arrive at it are
forgetting the setting and pointing it at a directory that was never built.

Which makes this a contract rather than an internal shape, and it is written down
because there are **four** implementations of it in this repository -- the real app
and the made-up server in `ts/vite.login.ts` on one side, `ts/lib/signin.tsx` and
`frontdoor/web/frontdoor.js` on the other -- and nothing had said what they were
all implementing. To write one against nothing, `npm --prefix ts run dev:login`.

**What a scope is called is the page's to say.** `GET /flow` answers the scopes
a client asked for, by name, and never a line to render. The page in `ts/login/`
has words for `openid`, `profile`, `email`, `identities`, `credentials`,
`offline` and `offline_access`, and shows any other by its name; no route
answers those words, and a page of your own writes its own
([usage/ways-in.md](usage/ways-in.md#where-only-a-page-has-the-answer)).

Every pattern below is mounted by `App.Handler()` (`login/login.go`), except the
four marked `frontdoor`, which are `Door.Handler()`'s and are the same four the
account app serves. `login/contract_test.go` fails when this table and those two
functions stop agreeing, in either direction.

Where [client admission](#who-may-sign-in-to-a-hydra-client) denies a
login or consent, the redirect carries Hydra's refusal. The page follows
`redirect_to` as usual. A failed permission lookup returns HTTP 502
(`TestAdmissionChecksEachClientOfARememberedSession`,
`TestAdmissionChecksTheCurrentGrantAtConsent`,
`TestAdmissionRequiresALiveGrantLookup`).

| mounted as | what it promises a page | pinned by |
| --- | --- | --- |
| `GET /login` | the first screen, as a document. Hydra's own `skip` is answered here instead, with a 303 and no page drawn, when this app can still read the person Hydra remembers -- and with the page when it cannot, or a 303 carrying `login_required` for `prompt=none`; so is an authorization request that named one of the tenant's connections (`connection=`), with a 303 to `/provider` for it; and then a browser that came in last through one of the tenant's connections, with the same 303, unless the client asked with `prompt=login` or `select_account`, a round trip of the browser's is under way, or its session here is one roster ended (§ *The way they came last*) | `TestALoginAppTellsHydraWhoSignedIn` · `TestASecondFlowCarriesTheClaimsToo` · `TestABrowserThisAppForgotIsAskedAgain` · `TestAFlowThatNamesAConnectionGoesStraightThere` · `TestABrowserIsSentBackTheWayItCameOnceHydraHasForgottenIt` · `TestAClientThatAsksForSomebodyToBeAskedGetsThePage` · `TestASessionRosterEndedDrawsThePage` |
| `GET /flow` | `{brand, client, scope, providers, password}` for a login challenge, and `again` beside them where the person this browser is signed in as here is to be asked their authenticator app by itself: `{alias, name, factors: [{kind, name}]}`, `name` left out where they have none, `factors` every authenticator app of theirs somebody confirmed (§ *Asked again*); `{brand, client, scope}` for a consent one, with `providers` empty and `password` false beside them, `{brand, logout}` for a logout one. **403 for a consent this app will not grant** -- an audience its client is not registered for -- with the sentence the client is refused with, whether or not `GET /consent` was asked first; it tells the issuer nothing, being a `GET` a page may ask twice. **The only thing a page may ask**, because what a flow is about is Hydra's to say and only this app may ask Hydra | `TestATenantWithNoPasswordDrawsNoForm` · `TestADeviceIsGrantedOnAScreen` · `TestAnAudienceIsRefusedBeforeAnybodyIsAskedToAllowIt` · `TestSomebodySignedInHereIsAskedTheirAuthenticatorAppByItself` · `TestNobodyIsAskedACodeByItselfWhereItDoesNotHold` · `ts/e2e/login.spec.ts` |
| `/session`, `/session/` | mounted so `frontdoor`'s four below see the whole path. One handler, four routes | `TestALoginAppTellsHydraWhoSignedIn` |
| `POST /session` | *frontdoor.* `{alias\|address, password}` → **204** signed in · **200** `{satisfied, available, factors: [{kind, name, id, challenge}]}` one factor proved and more to prove -- `available` is the kinds, and `factors` the same ones each with what its owner called it, and for a security key the credential's `id` and the `challenge` it is to sign, both absent for any other kind -- with `enrol: ["totp"]` beside an empty `available` where the tenant asks for a second factor and the person has none (§ *A tenant that asks for a second factor*) · **403** `{said, connection}` an address whose people sign in through their domain's connection only, where the tenant says so: no password was checked, `said` is the sentence to show and `connection` the provider to offer · **401** everything else. What was typed is an address where it was sent as `address`, or as `alias` with an `@` in it | `TestALoginAppTellsHydraWhoSignedIn` · `TestASecondFactorIsAskedForAndTheFlowWaitsForIt` · `TestARosterThatIsDownIsNotAWrongPassword` · `TestATypedAddressOfARoutedDomainIsToldWhereItsPeopleSignIn` · `TestTheHalfWayAnswerIsWhatTheContractSays` |
| `POST /session/continue` | *frontdoor.* `{kind, name, secret}` → **204** · **401**. One attempt per first form: the half-session is spent whether the answer was right or not | `TestAWrongSecondFactorFinishesNothing` · `TestAHalfSessionIsOverWhenTheAppSaidItWas` · `TestASignedInBrowserSurvivesAStraySecondForm` |
| `POST /session/enrol` | *frontdoor.* `{kind}` → **200** `{seed, uri, factors, codes}`: an authenticator app set up, unconfirmed, as a step of the attempt the first form began, which `POST /session/continue` then finishes with its first code; `codes` the recovery codes made beside it where the tenant says `recovery_codes`, and `[]` where it does not (§ *Recovery codes*). Only half way, and only after a `POST /session` that said `enrol`. **400** for a kind that is not `totp`; **401** with no half session, a signed-in one, or an attempt roster would not set one up in -- spent, not this rule's, somebody who has a second factor -- and the first form again; **403** where this door's role in the tenant does not hold `VouchService/Enrol`, which a page draws as a second factor that cannot be offered here, and which leaves the attempt as it was | `TestHydraIsToldNobodyUntilTheSetUpsCodeIsAnswered` · `TestASetUpIsAskedOnlyInAnAttemptThatOffersOne` · `TestADoorWhoseRoleDoesNotHoldEnrolSetsNothingUp` · `TestAnAuthenticatorAppIsSetUpBetweenTheTwoForms` · `TestASetUpAnswersTheRecoveryCodesRosterMade` |
| `DELETE /session` | *frontdoor.* Drops this app's session and revokes the delegation, in the tenant the session is of, and forgets the way the browser came in at every tenant. Not part of the flow -- the flow's own ending is `POST /accept` -- and mounted because it is the same handler | `TestSigningOutRevokesEvenAWindowThatHasPassed` · `TestASessionIsEndedInItsOwnTenant` · `TestEveryEndingRevokesTheDelegation` · `TestASignOutForgetsTheWayItCame` |
| `POST /accept` | `{redirect_to}`, and **the hop no other front door has**: it turns a finished sign-in into `acceptLoginRequest{subject}`. A page that leaves this out signs somebody in and never ends the flow. 401 when nobody is signed in, or is half way; when the sign-in was not made at **this** `login_challenge`; and when roster no longer answers for whoever it was. Once Hydra is told, the way the browser came in at this tenant is forgotten: it is now the form | `TestALoginAppTellsHydraWhoSignedIn` · `TestAFlowReachesOnlyItsOwnOperator` · `TestASignInAnswersOnlyTheChallengeItWasMadeFor` · `TestASessionOfOneTenantDoesNotAnswerAnothersChallenge` · `TestAnAcceptAsksRosterWhoIsThere` · `TestASignInByTheFormForgetsTheWay` |
| `POST /again` | `{kind, name, secret}` → `{redirect_to}`, and the other hop that ends a flow: a code by itself, of somebody this browser is signed in as here, whom the client asked with `prompt=login` -- what `/flow` says as `again`. Hydra is told that person, with `amr` `["totp"]`; nothing is minted, and this app's session is as it was. **400** for a kind that is not `totp`; **401** where `/flow` would not say `again`, for an app that is not one `/flow` offered, and for a code roster does not say was proved, one answer for every reason; **403** where this door's role in the tenant does not hold `VouchService/Verify` (§ *A door for some tenants only*), which a page reads as *a code by itself is not taken here* and answers with the ordinary sign-in. Hydra hears nothing from any of them, so the challenge is still there for the form (§ *Asked again*) | `TestSomebodySignedInHereIsAskedTheirAuthenticatorAppByItself` · `TestSomebodyWhoCameThroughAProviderIsAskedTheirAppByItself` · `TestAWrongCodeByItselfTellsHydraNobody` · `TestNobodyIsAskedACodeByItselfWhereItDoesNotHold` · `TestAnAppNobodyConfirmedIsNotAskedByItself` · `TestOnlyACodeIsAskedByItself` · `TestADoorWhoseRoleDoesNotHoldVerifyTakesNoCodeByItself` · `ts/e2e/login.spec.ts` · `docker/flow.sh` |
| `GET /provider` | 302 to the directory this operator's `Connection` names, with the state in a cookie of the trip's own that is this host's alone (`__Host-login_state_<the state's first characters>`; bare under `--insecure-cookie`), at most eight a browser. Every other answer forgets the way the browser came in at this tenant | `TestSomebodyArrivesThroughAProvider` · `TestAProviderFlowReachesOnlyItsOwnOperator` · `TestTheRoundTripsCookieIsThisHostsAlone` · `TestTwoTripsBegunTogetherBothFinish` · `TestARoundTripThatDidNotEndInASignInForgetsTheWay` · `TestANinthCookieOfAKindDropsTheRest` |
| `GET /callback/{tenant}/{connection}` | where a directory sends the browser back: one URL per connection, which is what is registered at that provider. **Not** in a flow: which flow it belongs to comes from the state, and the connection the path names has to be the one that flow went to. A sign-in keeps the way the browser came in at this tenant (`__Host-login_last_<tenant id>`, thirty days), and every other answer, once the flow is known, forgets it; the trip's own cookie is cleared, and no other trip's | `TestACallbackWithoutItsOwnStateIsRefused` · `TestAnAnswerIsHeldToTheRoundTripThatAskedForIt` · `TestAStrangerIsRefusedUnlessTheDeploymentEnrols` · `TestTheWaysCookieIsThisHostsAlone` · `TestARoundTripThatDidNotEndInASignInForgetsTheWay` · `TestNoAnswerSetsOneCookieTwice` |
| `GET /consent` | a screen when `login.consent` is `ask`, a 303 when it is `skip` or Hydra remembered -- to Hydra with the claims, or carrying `login_required` when there is nobody here to read the subject as. **Always a screen for a consent that belongs to a device's flow**, which nothing before it could name the client of. **First, an audience its client is not registered for is refused**, before anything decides whether a screen is drawn: Hydra is told `invalid_target` (`consent/reject`), and a flow its client sent is a 303 to where Hydra says, the client's callback with the error, under `ask` as under `skip`; a device's flow is served the page, not sent to the issuer, and its `/flow` is 403 | `TestTheConsentScreenIsDrawnWhenTheDeploymentAsksForOne` · `TestATokenIsNotHandedOutWithoutTheClaimsItAskedFor` · `TestAConsentWhoseSubjectCannotBeReadIsRefused` · `TestADeviceIsGrantedOnAScreen` · `TestAnAudienceIsRefusedBeforeAnybodyIsAskedToAllowIt` · `docker/device.sh` |
| `POST /consent` | the screen's answer: `{consent_challenge, allow}` → `{redirect_to}`, which is Hydra -- with the grant, or with a refusal for the client where the answer was a no (`consent/reject`) or this app refused. **Told, not redirected**, as `POST /accept` is: the issuer is another origin and a page's `fetch` cannot follow a redirect to one. A yes for a challenge `GET /consent` already refused for its audience -- which only a page that went on past `/flow`'s 403 sends -- reads the request again and refuses it again, since the issuer still answers a consent request it was told is refused (v26.2.0, as `docker/device.sh` found) and this app keeps no state of a challenge | `TestAConsentIsAnsweredWhereThePageCanFollowIt` · `TestTheConsentScreenIsDrawnWhenTheDeploymentAsksForOne` · `ts/e2e/login.spec.ts` · `docker/flow.sh` |
| `GET /logout` | a screen only half the time: drawn when nothing proved a relying party started the sign-out, answered with a 303 when something did. With that 303 this app's own session is ended and its delegation revoked, when the logout is about whoever this browser is signed in as here; and the way the browser came in is forgotten at every tenant, whoever the logout is about | `TestALogoutNobodyProvedAnAppAskedForIsConfirmed` · `TestSigningOutEndsWhatTheIssuerRemembers` · `TestEveryEndingRevokesTheDelegation` · `TestASignOutEndsOnlyItsOwnSubjectsSession` · `TestASignOutForgetsTheWayItCame` · `docker/behind.sh` |
| `POST /logout` | `{logout_challenge, allow}` → `{signed_out, to}`, or `{signed_out: false}` and nowhere to go. **400 for a logout an app did prove it started**, because that one is never drawn. A yes forgets the way the browser came in at every tenant, as `GET /logout`'s 303 does; a no forgets nothing | `TestTheConfirmedSignOutIsTheOneThatEnds` · `TestTheAnswerIsForTheScreenThatWasDrawn` · `TestALogoutChallengeIsAskedAbout` · `TestASignOutForgetsTheWayItCame` |
| `GET /signed-out` | the page a sign-out that asked to come back nowhere ends on. The one screen here with no challenge on it. It forgets the way the browser came in at every tenant: Hydra v26.2.0 sends a browser it has no session for here with no challenge raised, so this is the one thing here that hears of that sign-out | `TestASignOutForgetsTheWayItCame` · `docker/behind.sh` · `ts/e2e/login.spec.ts` |
| `GET /device` | where somebody types the code a device with no browser printed. **The one screen that asks the app nothing** -- Hydra has no getter for a device challenge, so there is no `/flow` for it and no client name to draw | `TestADeviceChallengeIsAnsweredWithWhereToGoNext` · `docker/device.sh` · `ts/e2e/login.spec.ts` |
| `POST /device` | `{device_challenge, user_code}` → `{to}`, which is Hydra, which comes back as an ordinary login challenge. **400 for a code Hydra refused**, one answer for never issued, already used and expired | `TestEveryWrongDeviceCodeIsOneAnswer` · `docker/device.sh` · `ts/e2e/login.spec.ts` |
| `/` | the build, and its assets. `/login`, `/consent`, `/logout`, `/device` and `/signed-out` are rewritten to `/` rather than redirected, so a page is **one document** that reads which screen it is from the challenge in its own URL | `docker/itself.sh` · `ts/e2e/login.spec.ts` |

And the rules, which are the part that is easy to get wrong and the reason
`frontdoor/web/frontdoor.js` exists at all:

- **Three answers where a page expects two.** 204, 200 and 401 -- and the 401 is
  one answer for a wrong password, an unknown person, somebody with no password
  and a tenant this deployment does not serve. roster took care to make those one
  answer; a page that tells them apart undoes it.
- **Never draw the second form from anything the server called it.** roster answers
  what is `satisfied` and what is `available`; what to call a factor and which to
  offer is the page's. The field that would decide it here is refused on purpose.
- **The challenge rides in the query, and nothing believes it without asking
  Hydra.** It was a cookie for half an hour and could not be: Hydra's challenge is
  about two kilobytes against a four-kilobyte cap.
- **Hold nothing.** No token, no continuation, no idea how many steps there are.
  The cookie the app set is the whole of the state, so script on the page has
  nothing to reach.
- **The document is never kept.** `cache-control: no-store` is set for you on
  every screen; a stale copy is a browser posting to a challenge that has been
  spent. What the screen loads is another matter: the bundles beside it are
  named by their content and served `immutable`, like every other page's.
- **A screen's answer is a form of a few kilobytes.** `POST /consent`,
  `POST /logout` and `POST /device` read a form -- urlencoded, or the multipart
  a `FormData` is -- to sixteen kilobytes, which is a challenge and a word or
  two, and answer 413 to more (`TestAScreensAnswerIsReadToASize`).
- **Too many tries from one address is 429.** Where the deployment counts by
  address (`login.limit.address`), `POST /session`, `POST /session/continue`,
  `POST /session/enrol`, `POST /again`, `GET /provider` and `POST /device` answer **429** with `Retry-After` to an
  address past its allowance, before anything is checked
  (`TestEachRoadAtTheLoginAppIsCounted`). It says nothing about anybody: it is
  not a wrong password and nothing typed needs typing again. `frontdoor.js`
  reads it as `{state: 'limited', seconds}`, the seconds `Retry-After` gives (0
  where it gives none), and roster's page says *too many tries were made from
  here; try again in 3 seconds* and leaves the form as it was typed. The body
  is that sentence, for a page that draws what it is answered.
- **An answer you do not recognise is a refusal, not a crash.** Two rows above
  gained a state after they were first written, and a page that draws *this did not
  work* for an unknown answer survives that. It is the one thing asked of a page in
  return for the table being a contract.
- **`POST /accept` may not be left out.** It is the hop that turns a finished
  sign-in into Hydra's answer; a page without it signs somebody in and leaves the
  flow hanging with nothing on screen to say so.
- **And it is called with the challenge the forms were posted with.** A sign-in
  answers the `login_challenge` it was made at and no other, so `/session`,
  `/session/continue`, `/session/enrol` and `/accept` carry the same one: the one in the page's own
  URL.

### What a token says of somebody

One answer for each claim, which is what a product writes against. All of it is
in the `id_token`, each claim only for a client that asked the scope that
carries it; the access token carries nothing of roster's. What it does carry -- `sub`,
`aud`, `client_id`, and the scopes granted, written twice, as `scp`, an array,
and `scope`, a string -- is the issuer's: `scp` is Hydra's own, and `scope` is
RFC 9068's, which a reader of an access token looks for, and Hydra writes it
because it is told `strategies.jwt.scope_claim: both` (`compose.yaml`,
`deploy/hydra.yaml`).

| claim | scope | what it is |
| --- | --- | --- |
| `sub` | `openid` | the `Holder.id`: one person of one tenant, and nobody else in the deployment. It does not change when they are renamed, when their alias changes, or with the way they signed in |
| `preferred_username` | `profile` | their alias, as it is now. One person's within their tenant, and somebody else's to take once it is changed or its holder erased |
| `name` | `profile` | The resolved display name, falling back to the local display name and then the name at creation. Absent when all are empty. |
| `picture`, `zoneinfo`, `locale` | `profile` | Available values from an enabled [profile provider](profile-providers.md). A portrait stored as an image in Roster has no public picture URL. |
| `teams` | `profile` | the aliases of the teams they are in, each once and in order. The site is not said, so a team of one name at two sites is one word. Absent for somebody in none |
| `email`, `email_verified` | `email` | the address they **proved first**, of the ones they still have: the earliest `Email.date_verified`, and of two stamped at one instant the row written first. Proving another address does not change it, and nor does proving it again -- a link confirmed a second time, a directory vouching for it at each sign-in -- since a proof of an address already proved leaves the moment it was first proved; erasing it makes the next one proved the answer, and an address erased and written again is proved anew. An address nobody proved is never said, so `email_verified` is never false, and somebody with none proved has neither claim |
| `groups` | `groups` | the aliases of their groups that are shown to this client, in order; present and empty when none is (§ *A relying party that grants on groups*) |
| `identities` | `identities` | every account at a provider linked to them, each `<provider>:<subject>` (`github:10667035`), in order and each once; present and empty when they have none (§ *A relying party that grants on an account*) |
| `credentials` | `credentials` | the kinds of credential they have here that roster would ask them for -- `password`, `totp`, `webauthn` -- in order and each once; a code nobody ever verified is not among them; present and empty when there is none (§ *A relying party that asks what somebody has*) |
| `amr` | none | what was proved **at this request**, in roster's words for it: `password`, `totp`, `webauthn`, `link`, or `connection:<name>` for a provider that said it authenticated them during this round trip -- and `totp` alone for a code typed by itself, by somebody already signed in, at a request that asked with `prompt=login`; absent where nothing was. Hydra writes it from what the login was accepted with, so no scope asks for it and none withholds it (§ *Asked again*) |

**Every claim is a copy, made when consent is answered.** The person is read
once, at the consent hop -- of every authorization flow, the ones Hydra answers
with no form and no screen included -- and Hydra keeps what it was handed beside
the grant. A refresh mints from that copy and reads nothing of roster's again.
So a change to somebody reaches a product at their next flow through the
authorization endpoint, and what it does to a refresh token already issued is:

| what changed | a refresh token already issued |
| --- | --- |
| they were suspended or erased, signed out everywhere, or their tenant closed | **ended**. The Login App hears it and has Hydra revoke every client's grant for them -- *signing somebody out in roster reaches Hydra*, above |
| a group or team membership changed, or a group was erased | refresh uses the previous `groups` and `teams` until the grant ends. If this removes [permission to sign in](#who-may-sign-in-to-a-hydra-client), the Login App tries to revoke that client's grant |
| a group stopped being shown to the client; an address was proved, erased or moved; an account at a provider was linked to them or taken away; their alias or their name changed | mints on, with the old claims. Nothing tells the Login App |

`amr` is not read from roster and is not in that table. It is what the login
of the flow a token began at was accepted with, and a refresh says it again as
it was: Hydra v26.2.0, refreshing a token whose flow was accepted with
`["password"]`, answers an ID token that says `["password"]` and the same
`auth_time`, however long after (measured against the image, #757). So a
refreshed token's `amr` is what was proved when the grant was made, not since,
and an app that wants something proved now sends the browser through the
authorization endpoint with `prompt=login` (§ *Asked again*).

An access token already issued verifies until it expires, in every row. And no
registration this repository ships sets a refresh lifetime
(`deploy/clients/`), so how long a copy can go on being minted is the issuer's
own default: a relying party that grants on a claim has its client registered
with a short one.

**Every claim but `sub` is the tenant's own word.** One issuer signs for every
tenant, and nothing in a token says which tenant its person is of.
`preferred_username` is one person's within a tenant and so is an address:
contoso and fabrikam can each have an `erin`, and each somebody at
`erin@example.com` with `email_verified: true`, because an address is proved
to its tenant -- by a link a front door mailed for it, on the word of a
directory it connected, or by a key it lets mint such a link and spend it --
and is held against no other tenant's. `groups` and `teams` are names a
tenant's administrator chose, and `identities` the accounts a tenant linked:
one account at a provider may be linked to a person of each. So a product that serves several tenants **keys
its accounts on `sub`**, and never on an address or a username read across
tenants. It tells its tenants apart by the **redirect**: it registers one
`redirect_uri` for each, at a name that tenant claimed, a flow is about the
tenant whose redirect it named, and the code comes back to that redirect and no
other.

A product's page need not write the flow that reads this token: payday's
`authoidc.Page` is it, and `relying.Session` the join -- `sub` read as the
`Holder.id`, roster asked whether the app serves them -- with `relying.Held`
holding the session to roster's word after ([relying-app.md](relying-app.md)
§ *Signed in through roster's issuer: `relying`*).

### Scheduled expiry and refresh

The Login App checks [the holder's access period](operating.md#holder-access-periods)
before approving sign-in and consent, including remembered decisions.
It limits how long it asks Hydra to remember the decision to the remaining
period. A login at another provider can still succeed after this end.
Roster keeps the existing identity link and refuses admission here.

The Login App learns the end from a fresh account read or a schedule
event. Its sign-out worker asks Hydra to revoke the subject's grants and
login sessions at the observed deadline. A newer window supersedes the
old deadline. The worker can retry, but its pending deadlines live in
the process. A restart or missed event can lose an expiry or an extension.

A refresh can race this work or take place without calling the Login App.
Set finite [client token lifetimes](https://www.ory.com/docs/hydra/guides/client-token-expiration)
and [revoke outstanding consent](https://www.ory.com/docs/oauth2-oidc/revoke-consent)
when needed. A resource validating JWTs offline can continue accepting a
token until its expiry. An app with an independent cookie must bound its
session or check standing on use. Neither a shorter remember time nor
signing out of the issuer alone ends a session held by that app.

### Who may sign in to a Hydra client

Erin may sign in to the wiki and Kim to reports. Both use the same Login
App and the same directory. Give the two apps separate Hydra clients and
add this to the Login App's file, using the UUID of their tenant.

```yaml
login:
  admission:
    - tenant: 01a2e9bd-98c3-87b2-8901-972bf2053115
      clients:
        - id: wiki-web
          permission: /login.Wiki/SignIn
        - id: reports-web
          permission: /login.Reports/SignIn
```

Each `id` is the exact, case-sensitive client ID Hydra supplies with the
challenge. Each `permission` names a concrete method in the Login App's
roles. It needs no RPC implementation or extra OAuth scope.
[Grant Erin the first permission and Kim the second](operating.md#granting-and-withdrawing-client-access).
Until then, neither can sign in to either client.

- **Omit `holders` to cover the whole tenant.** Everyone, including a new
  enrollee, needs a grant. A client missing from the list is denied even
  if Hydra has just registered it. An empty or omitted `clients` list
  denies every client.
- **To restrict selected people only**, add `holders` beside `tenant`, for
  example `holders: [01a2e9bf-7556-8713-8902-a028c2fc3022]`. Only those
  holder UUIDs need grants. Losing the last group leaves a person on the
  list. Removing their UUID lifts the restriction. Use this form only with
  [controlled enrolment](#putting-people-in-and-letting-them-arrive) and
  pre-register each person. A new holder starts outside the list.
  For example, with `invited` and [GitHub](operating.md#github), link the
  numeric GitHub account ID to a holder first. Use the holder UUID here.
- Use canonical UUIDs as roster prints them, one entry per tenant.
  `holders: []` and `admission: []` fail at startup. Omitting
  `login.admission` leaves sign-in unchanged, as does leaving a tenant out.

Before approving login and again before granting consent, the Login App
checks the selected holder's tenant-wide permissions (`everywhere`) with
`HolderService/Reaches` as that tenant's nominee. This includes remembered
logins, skipped consent and device flows. An unknown client or missing
grant results in `access_denied`. A failed lookup stops the flow with
HTTP 502. The decision log records `tenant`, `holder`, `client`, `stage`
(`login` or `consent`) and `decision` (`allowed`, `denied` or `unavailable`).
It omits group memberships.

[Enrolment](#putting-people-in-and-letting-them-arrive) determines which
holder an external identity can sign in as. A `GroupExposure` controls
[which names a token carries](#a-relying-party-that-grants-on-groups).
Admission controls new approvals at Hydra. Roster keys and independent
app sessions keep their own rules. Where one proxy uses
one client for several services, use [the door's per-request checks](relying-party.md#who-may-enter-each-service)
to distinguish them. Each app still decides what the person can do inside
it and [how to end an existing session](operating.md#granting-and-withdrawing-client-access).

### A relying party that grants on groups

Some relying parties cannot ask roster what somebody may do: Dependency-Track,
kube-apiserver. They read a list of names out of the token and map each to
permissions of their own. For them the token carries `groups`:

- **Only for a client registered for the `groups` scope** -- in its Hydra
  registration, beside `openid` -- which Hydra refuses to grant to any other.
- **Only the groups shown to that client**: a `GroupExposure` naming the group
  and the client's id, which a tenant's administrator writes
  (`roster group-exposure add`) -- held across the tenant, so somebody bound
  only in the group's site neither shows it nor takes it away. None of the
  person's other groups, whatever they are in.
- **Present whenever the scope is**, and empty when none of their groups is
  shown to the client, so that a relying party syncing its teams from the claim
  takes somebody out of the last one.

Who is in such a group is its managers' and the tenant's administrator's
([usage/permissions.md](usage/permissions.md) § *Its managers*), and what it
lets somebody do is the relying party's mapping, kept there. The claim is the
group's alias, which nothing over the wire renames -- a group's `Update` writes
its name and its note and never its alias, and `Patch` is closed -- so a
mapping written against it stays true.

**It is a copy, read at consent, as every claim is** (§ *What a token says of
somebody*). A refresh reuses it -- nothing recomputes a token's claims at a
refresh yet -- so a name taken away reaches the relying party at the next
sign-in. Dependency-Track re-syncs a person's teams at each
of theirs, which bounds it; for kube-apiserver, whose clients refresh, give the
client a short refresh lifetime in its Hydra registration. A suspension is
not this: the Login App hears it and has Hydra end the person's sessions and
grants, refresh included -- as far as *What is promised of it, and what is
not* goes, above: a suspension no instance was listening for leaves a refresh
token to live out its lifetime, which is the other reason to set one. A token
already issued verifies until it expires.

**kube-apiserver**: map the claim with a prefix
(`claimMappings.groups.prefix: "roster:"`), so that a group's name can never be
one the cluster gives meaning to on its own. roster's aliases cannot spell
`system:` anyway; the prefix keeps it so whatever an alias may hold later.

### A relying party that grants on an account

Some allow lists are written by somebody with no view of roster: a static
site's, kept by whoever runs the site. They cannot name a holder or a group of
roster's, and they can name what the world outside calls somebody -- an
address, or an account at a provider (*GitHub's account 10667035*). For them
the token carries `identities`:

- **Only for a client registered for the `identities` scope**, as `groups` is.
  It is not in `profile` or `email`: account numbers are for a relying party
  registered to be told them.
- **Every account at a provider linked to the person**, each
  `<provider>:<subject>` -- `github:10667035` -- in order and each once, and
  nothing else of it. The provider is the connection's name, which is held to
  an alias's grammar (lower-case letters, digits and single hyphens) and has no
  colon in it; the subject is the provider's own identifier and may hold
  anything, colons included. So **split it at the first colon**.
- **Whichever they signed in through this time, and whether or not any sign-in
  has used it yet.** The claim is roster's word that these accounts are this
  person's, and an account an administrator linked ahead of the person's first
  sign-in is that word too.
- **Present whenever the scope is**, and empty when they have none, for
  `groups`' reason.

Two administrators then say one thing each, on their own side: roster's links
the account to a person, the site's allows the account, and neither alone lets
anybody in. Which means **a relying party that grants on it trusts whoever may
write an identity in that tenant**, exactly as one that grants on `groups`
trusts whoever may write a membership: whoever holds `IdentityService/Add` or
`/Resubject` where the person is, a front door's `Attest` of an account it saw the provider
sign in, a directory provisioning through its connection, an operator at
`admin.addr` ([usage/permissions.md](usage/permissions.md) § *And you cannot
write a way into an account wider than yours*). An account is also a way in,
so those writes are guarded already as what they are. And it is one tenant's
word: a product of several tenants reads it beside the redirect the flow came
back to, as every claim but `sub` (§ *What a token says of somebody*).

**Not the accounts a person lists in their profile.** `profile.accounts` is
what somebody says of themselves -- *I am erinpark at GitHub* -- and anybody
may write any handle there of their own row. It is never in a token, never
matched to an `Identity`, and nothing grants on it ([entity.md](entity.md)
§ *Holder*). The claim is the accounts roster linked, and only those.

It is a copy read at consent, as every claim is: an account linked or taken
away reaches the relying party at the next flow through the authorization
endpoint, and a refresh mints on with the old list.

### A relying party that asks what somebody has

An app that is about to ask somebody to prove who they are again (§ *Asked
again*) may want to know beforehand whether roster would ask them for anything:
somebody whose only way in is a provider that takes no such request leaves the
token without `amr`, and the app would rather say so before it sends them. For
it the token carries `credentials`:

- **Only for a client registered for the `credentials` scope**, as `groups`
  and `identities` are.
- **The kinds of credential they have here that roster would ask them for**,
  in order and each once: `password`, `totp`, `webauthn`. Kinds only -- not a
  credential's name, not when it was changed, not whether it is locked.
- **Not a second factor nobody would be asked for**: a `totp` no code was ever
  verified against, which a sign-in does not offer either. What says so is one
  rule of `server/vouch`'s (`vouch.Unconfirmed`), which `MeService.Get` and
  `HolderService.SignsIn` answer as `SignInCredential.unconfirmed`, so the claim
  and the sign-in cannot say different things.
- **Present whenever the scope is**, and empty when there is none, for
  `identities`' reason: a client can tell *has none* from *was not told*.
  Their accounts at providers are `identities`', and not here.

It is a copy read at consent, as every claim is.

### The app's own session, and why it is not shorter

Set `login.remember` to `0` to ask every time, or to at least `1s`.
Hydra takes whole seconds. The Login App refuses a shorter positive
setting at startup because it would round down to `remember_for=0`,
leaving the lifetime to Hydra. If a holder's access period has less than
one second left, the Login App asks Hydra to remember neither the login
nor the consent.

When remembering a browser, the app's session lasts as long as
`remember` and a minute more.

It was closed at the end of every flow, on a rule that is right in general: a
credential which outlives its use is one somebody has to remember to revoke. The
reading of *its use* was wrong. What the delegation in that session is for is the
**claims**, read as the person by `Me.Get` at the consent hop, and a browser Hydra
remembers comes back for those -- a second product, or the same one opened the next
morning. Closed at the redirect, every one of those flows found no session and
handed back a token carrying `sub` and nothing else.

⚠️ With `remember` set that is **most** of a deployment's tokens, and what it looks
like from a product is an opaque identifier where a name should be.

What makes the longer session affordable is what is in it. `login.Methods` is
`Me.Get` and nothing else, so the delegation reads that one person's own profile
and can do nothing else. It ends where every delegation does, at roster, with
`Holder.Invalidate` -- whether or not this app hears of it. What the app hears
through `Sync.Watch` is for Hydra's memory and not for its own: a browser Hydra
still remembers, after a sign-out that never reached it, is asked for the form
anyway, because the app asks roster at every flow (*What is promised of it, and
what is not*, above). And it has
no idle window, because Hydra's `remember_for` has none -- a second clock under
Hydra's is what produced the hole in the first place.

⚠️ **The store's lifetime is not the session's.** `cli/login.go` set the store to
`remember` and the sessions lasted fifteen minutes: every session the front door
mints carries the expiry of the delegation it holds, payday's `authsession` keeps
a session's own expiry over the store's, and nothing asked roster for anything
but its default (`keys.DelegateFor`). So from fifteen minutes after the form until
Hydra forgot the browser, every flow it answered without a form found no session
here and handed back `sub` alone (#121). The app asks for its delegations to last
`remember` and a minute now (`frontdoor.Config.Lifetime`, `login.outlast`). The
minute is because Hydra's clock starts when the browser returns to it, after this
app's session was minted, so a session lasting exactly `remember` would end a
moment before Hydra stops skipping the form; outliving Hydra costs nothing,
because once it has forgotten the browser the next flow draws the form and the
form mints a session of its own. `TestTheSessionOutlastsWhatHydraRemembers` reads
the cookie a browser is handed, and `TestASignInLastsAsLongAsTheAppSaid` asks
each of the front door's four ways in what it requested.

**And when it is gone anyway, the browser is asked again.** A session ends in more
ways than a clock: a restart under a seal key made at start (`login.seal` left
out) opens none of the cookies the last process sealed, a person erases the
delegation from their account page, a cookie is cleared. Hydra goes on skipping
the form, and this app used to wave the browser through and hand back `sub` alone
for as long as Hydra remembered. So a skipped login is accepted only when this app
can read the person Hydra remembers -- the session is there, its delegation is
alive, and it is the subject's -- and otherwise draws the form, as if Hydra
remembered nothing (`TestABrowserThisAppForgotIsAskedAgain`, and `docker/flow.sh`
against the real Hydra). Whoever answers it, that is safe: the person Hydra
remembers is accepted as before, and Hydra v26.2.0 answers a skipped login accepted
for somebody else by sending the browser back to the authorization request with
`prompt=login`. A client that asked for `prompt=none` is told `login_required`
rather than drawn a form nobody will see. The same check is why the consent hop
reads only its own subject: a session that changed hands between the hops of a
flow is not read into a token that names somebody else
(`TestAConsentReadsOnlyItsOwnSubject`).

**And a token is not handed out short, or for nobody.** What is left at the
consent hop with nobody to read is refused with `login_required`, where it was
granted with `sub` alone. A token missing the claims its client asked for is not
a smaller answer but a wrong one that looks right: the client cannot tell it
from somebody with no name, and a relying party keying its accounts on `email`
fails a long way from here. The sign-in a client starts on hearing
`login_required` is a skipped login this app asks again, so it recovers by
itself; a silent `sub` never did
(`TestATokenIsNotHandedOutWithoutTheClaimsItAskedFor`).

It is refused **whatever the client asked for**. A client that asked for `openid`
and nothing of the person was left granted when the rest was closed, as all it
was ever going to get. But the read is also the one thing at this hop that says
the subject is still somebody -- not signed out everywhere, suspended or erased
since the login was accepted -- and which scope a flow asks for is the
authorization request's to choose, so any flow could be made one that skips it
(`TestAConsentWhoseSubjectCannotBeReadIsRefused`).

The alternative was reading the person with the **operator's** key, which needs no
session at all. It was refused: it would widen this app's role to `Holder.Get`
across the tenant, and it would give up the property that a token's claims are
read *as* the person who just authenticated -- which is what makes it structurally
impossible for one person's claims to end up in another's token.

### The last hop answers the sign-in made for it

A session that lasts hours is a cookie that opens for hours, and nothing on a
server ends a sealed cookie. So what the cookie is good for is held to two
things, and `POST /accept` was held to neither: it told Hydra whoever the cookie
named, for whatever challenge the request named.

- **The challenge its form was answered at.** A session minted by `POST /session`
  or `POST /session/continue` remembers the `login_challenge` on that request (a
  digest of it: a challenge is two kilobytes and the session is the cookie), and
  `POST /accept` answers that challenge and no other, in the tenant it resolves
  to. A later challenge is the form again. That is what a challenge without
  `skip` asks for -- a browser Hydra does not know, or a client that wants a
  sign-in made now (`prompt=login`, `max_age`) -- and it was answered with a
  sign-in hours old, which Hydra then stamped as `auth_time`; a challenge of
  another tenant was answered with this one's person
  (`TestASignInAnswersOnlyTheChallengeItWasMadeFor`,
  `TestASessionOfOneTenantDoesNotAnswerAnothersChallenge`). The page loses
  nothing: it calls `/accept` straight after a sign-in at the same challenge, a
  browser Hydra remembers is answered at `GET /login`, and a provider's round
  trip where it comes back.
- **Somebody roster still answers for.** Signed out here, signed out
  everywhere, suspended, erased: each ends the delegation at roster and none
  reaches a cookie. `GET /login` asked, on Hydra's `skip`; `POST /accept` did
  not, so Hydra was told somebody roster had ended, from any copy of their
  cookie. It asks `Me.Get` as the cookie's person first, in the flow's tenant,
  and a refusal is a 401 with Hydra told nothing
  (`TestAnAcceptAsksRosterWhoIsThere`).

So a cookie that leaks reads one person's own profile until its delegation
ends, and signs nobody in: a challenge its thief raises is not the one it was
made for, and Hydra takes the answer to a challenge only in the browser it
raised it for.

### The way they came last

`GET /login` draws the page whenever Hydra does not answer for the browser:
after `remember`, after a `max_age` the client asked for, after a restart with
no `login.seal`. Somebody whose company signs in at one directory presses the
same button each time, and the directory, which still knows them, asks nothing.
The press was all the page got out of them. So **a browser is sent on by the
connection it last signed in through in this tenant, and where somebody ended
that on purpose, or it did not work, the page waits for them**
(`login/lastway.go`). A client that names a connection (`connection=`, above)
still comes first.

**What is remembered** is one cookie a tenant, `__Host-login_last_<tenant id>`
(bare under `--insecure-cookie`), `HttpOnly`, `SameSite=Lax`, on every path,
its value the connection's name, for thirty days from the last sign-in through
it. It names nobody: which connection, and nothing of who. It is not sealed,
because it is a hint believed as `connection=` is: only where the tenant has a
connection by that name, so one written by hand chooses among the tenant's own
connections and nothing else, and a connection erased or renamed since is the
page. It is written when a provider's round trip ends in a sign-in, with a
challenge or without one (`TestABrowserIsSentBackTheWayItCameOnceHydraHasForgottenIt`,
`TestTheWayItCameIsTheLastOneAndEachTenantsOwn`,
`TestAWayWrittenByHandChoosesAmongTheTenantsOwnConnections`,
`TestAConnectionErasedOrRenamedSinceDrawsThePage`,
`TestTheWaysCookieIsThisHostsAlone`). **`login.remember: 0` keeps none**: it
says every flow is asked, and that stays true; such an app neither writes the
cookie nor follows one (`TestRememberingNothingKeepsNoWay`).

**What forgets it:**

- **A sign-out, every tenant's at once.** A sign-out names a subject and often
  no tenant this app can tell, and what is lost is one press. A logout Hydra was
  told yes to, silent or confirmed, whoever it is about -- unlike this app's
  session, since forgetting this ends nothing; `GET /signed-out`, where Hydra
  v26.2.0 sends a browser it has no session for straight away, raising no
  challenge, so that page is the one thing here that hears of that sign-out;
  and `DELETE /session`. A confirmation answered no forgets nothing
  (`TestASignOutForgetsTheWayItCame`).
- **A round trip that did not end in a sign-in**, this tenant's: every answer of
  the callback but the sign-in -- the provider's `access_denied`, somebody not
  invited, an answer refused -- and every failure of `GET /provider`, a provider
  that cannot be reached among them. Otherwise somebody who picked the wrong
  account at their provider would be sent back to it by every retry, with no
  page to choose on (`TestARoundTripThatDidNotEndInASignInForgetsTheWay`).
- **A sign-in by the form**, this tenant's, once Hydra is told: the way they
  came last is then the form (`TestASignInByTheFormForgetsTheWay`).

**When it is not followed**, and the page is drawn, after Hydra's `skip` is
answered and after `connection=`:

- the client asked that somebody be asked: `prompt` has `login` or
  `select_account` (`TestAClientThatAsksForSomebodyToBeAskedGetsThePage`);
- a round trip of this browser's is under way -- another tab is at the
  provider, or somebody came back from it by the browser's own *back*, and the
  page is the second one's only way to a choice (`TestATripUnderWayDrawsThePage`).
  Each trip has a cookie of its own, `__Host-login_state_<the state's first
  characters>`, so several begun at once in one browser each finish
  (`TestTwoTripsBegunTogetherBothFinish`);
- this browser still holds this app's session in this tenant and roster no
  longer answers for it. The session and its delegation end at the same moment
  by the clock, so one roster refuses was ended by somebody -- signed out
  everywhere, ended from the account page, suspended, erased -- and that is a
  sign-out this browser had not heard of: this tenant's way is forgotten too,
  and the page goes on being drawn. No session here, or one of another tenant,
  says nothing (`TestASessionRosterEndedDrawsThePage`);
- nothing is remembered for this tenant, or what is names no connection it has.

**`max_age` is not on that list.** A browser past it is sent on, and what the
issuer then stamps as `auth_time` is what it stamps today when the button is
pressed: the moment this app answered the challenge, after a round trip to a
provider that, still knowing them, may have asked nothing. `max_age` is not a
promise that somebody typed something; a client that wants somebody asked
sends `prompt=login`, which draws the page and asks the provider again (§
*Asked again*, below).

A browser holds at most eight of either kind, the round trips' or the ways':
setting a ninth drops the others, because a request's headers are what the
proxy in front takes, and neither is worth a sign-in answered 431
(`TestANinthCookieOfAKindDropsTheRest`). And no answer sets one name twice
(`TestNoAnswerSetsOneCookieTwice`). **A page of a deployment's own has nothing
to do for any of it**: the cookies are this app's, set and read by the routes
below, and a page that never sees them is right.

**What it does not reach.** An app that ends its own session and never sends
the browser to the issuer's `end_session_endpoint` has signed nobody out here,
and the next visit goes straight through: to Hydra, while it remembers, and now
to the provider by the way they came, for as long as the provider remembers
them. That was so for as long as `remember`, and is now so for longer; a
sign-out that is to be one goes to the issuer (§ *Signing out reaches the
issuer*, below). Nor does a sign-out whose `id_token_hint` is of a session Hydra
has already ended: Hydra v26.2.0 raises no challenge for one and sends the
browser back to the app, having ended nothing. And a provider that knows the browser by more than one account
asks which: that is its page, and the one place left where somebody chooses.

### Asked again

An app before a sensitive act wants somebody to prove who they are once more,
and to be told what they proved. Its interface is OpenID Connect's own and
names no provider: it sends the browser through the authorization endpoint
with `prompt=login`, and reads `amr` in the ID token that comes back
(`login/amr.go`, #757). **`amr` is what was proved at this request, in roster's
words for it; a request answered from memory, or on the word of a provider that
did not say it asked them now, proved nothing and says none.**

**`prompt=login` reaches the provider.** Hydra raises the challenge with no
`skip` and the page is drawn (§ *The way they came last*); a request that names
a connection the tenant has (`connection=`) still goes straight to it. A round
trip begun for such a challenge asks the provider to authenticate them again,
as `arrives` words it for that provider: `max_age=0` to an OpenID provider,
`prompt=login` with `auth_time` asked for by name to Microsoft's. Google's and
GitHub's take no such request and are sent nothing for it. Every other round
trip asks as it did. `select_account` is not a request to ask again, and nor is
`max_age`, whatever its value
(`TestATripForAClientThatAskedForASignInNowAsksTheProviderAgain`,
`TestATripForPromptLoginAsksMicrosoftByItsOwnWord`,
`TestMaxAgeAloneOrSelectAccountAsksNobodyAgain`,
`TestARequestThatNamesAConnectionAndAsksForASignInNowGoesStraightThereAskingAgain`).

**What the login is accepted with**, at each of the four places one is:

- **the form** (`POST /accept`): what roster said the sign-in the session is of
  proved, in its order -- `["password"]`, `["password","totp"]` -- which is
  `VouchVerifyResponse.satisfied` on the `ok` the form's last step was answered
  with, kept beside the session (`frontdoor.SignIn.Proved`)
  (`TestAFormsSignInTellsHydraWhatWasProved`);
- **a browser Hydra remembers** (`GET /login` on `skip`): none. Hydra v26.2.0
  answers such a flow with an ID token that has no `amr` at all -- not an empty
  one, and not the earlier flow's -- and the `auth_time` of the sign-in it
  remembered (`TestABrowserHydraRemembersTellsItNothingWasProved`);
- **a provider's round trip** (`/callback`): `connection:<name>`, alone, only
  where the provider says it authenticated them (`auth_time`) no earlier than
  the moment this round trip began less a minute. The minute is two clocks:
  the provider's writes `auth_time` and this app's the moment, and one whose
  clock is further behind says nothing, which is the refusing side. One that
  says an earlier time, or none, is not said
  (`TestAProviderIsSaidOnlyWhereItAuthenticatedThemDuringTheTrip`);
- **a code by itself** (`POST /again`, below): `["totp"]`, alone
  (`TestSomebodySignedInHereIsAskedTheirAuthenticatorAppByItself`).

**A code by itself, of somebody already signed in.** Asked to prove who they
are again, somebody this browser is signed in as here is asked their
authenticator app, and not the password: the owner's word of 2026-12-18, since
people with a password and a code both required of them are expected, and the
password typed at every sensitive act is the worse half. It is so where all of
these hold, and only then (`login/amr.go`):

- the authorization request says `prompt=login`; `max_age` alone is not it;
- this browser holds a **finished** session of this app's, of the tenant the
  challenge resolves to -- of an earlier challenge, which is the point;
- roster still answers for it as that person (`MeService/Get` as them, as the
  last hop asks);
- they have an authenticator app somebody confirmed: a `totp` row of
  `MeService/Get`'s `credentials` that is not `unconfirmed`.

Then `/flow` says `again` -- their alias, their name where they have one, and
each such app -- and the page draws the code first, naming them, with
*another way* under it, which is the page as it is without `again`: the
password where the tenant takes one, followed by the code as ever, and the
buttons. Everywhere else is the page as it was: no session here, a half one,
another tenant's, one roster no longer answers for, no confirmed app, no
`prompt=login`. A request that names a connection still goes straight to it,
and the way the browser came in last is still not followed for `prompt=login`
(`TestNobodyIsAskedACodeByItselfWhereItDoesNotHold`,
`TestAnAppNobodyConfirmedIsNotAskedByItself`).

`POST /again` takes the code, `{kind, name, secret}`, with the challenge in
the query as `/accept` has it, **and only for an app `/flow` offered**. A kind
that is not `totp` is 400. Where any of the four does not hold -- the posted
name is not one of the apps `/flow` would say, by the same answer of
`MeService/Get` and the same rule -- it is 401, roster is asked nothing, and
Hydra is told nothing, so the challenge is still there for the form. Roster's
`Verify` would take a right code of an app nobody confirmed, and confirm it, as
the account page's `/prove` asks it to; so one rule decides what is offered and
what is taken, and confirming an app stays the account page's
(`TestAnAppNobodyConfirmedIsNotAskedByItself`). Otherwise the app asks
`VouchService/Verify` about the session's person, with its own key in the
flow's tenant, and the code is proved where `totp` is in what roster answers
was `satisfied`, whatever else the answer carries: a continuation that came
with it, for somebody with a password left, is dropped unused and expires. Not
proved is 401, a locked app among the reasons, as at every door; roster
refusing the call itself is 403 (§ *A door for some tenants only*); any other
error of roster's is this app's *not working*, 502. Proved, Hydra is told that
person with `amr` `["totp"]`, and the page is answered `{redirect_to}`, as
after `/accept` (`TestSomebodyWhoCameThroughAProviderIsAskedTheirAppByItself`,
`TestAWrongCodeByItselfTellsHydraNobody`, `TestOnlyACodeIsAskedByItself`).
`auth_time` is the moment of the accept, as Hydra stamps every one.

It mints nothing: no session, no delegation, and roster's
`date_authenticated` does not move. This app's session is as it was, what its
sign-in proved and the challenge it was made at included, and the way the
browser came in is not forgotten, since nobody signed in another way here.
Wrong codes are counted by roster on the authenticator app's own row, the
first thing presented, and enough of them lock that row for a while; a right
code presented by itself does not clear the count, which a whole sign-in does.
`POST /again` is counted where `login.limit.address` counts, and refused from
another origin, as every `POST` here is.

**Not built.** A security key by itself: a key signs a challenge derived from
an attempt, and an attempt is begun by proving what begins a sign-in, so it
takes an attempt begun for somebody a door already knows, and a decision on
what its wrong answers are counted against. Somebody whose only factor is a key
is drawn the page and proves the password and the key. Nor is a factor asked
after a directory's word at an ordinary sign-in (`Vouch.Accept` answers at
once, as before); nor `acr`, `acr_values` or `max_age` as a way to ask; nor
that everybody have a factor, which is another issue.

**The words** are roster's kinds as `VouchFactor.kind` has them --
`password`, `totp`, `webauthn`, `link` -- and not RFC 8176's: what roster
checked is said in the words it checked it by. A connection's name has an
alias's grammar and could be `totp`, so a provider's sign-in is
`connection:` and the name, as `identities` joins `<provider>:<subject>`; a
name has no colon in it.

**So an app's check is one: `amr` is there, and holds what it wanted.** Without
it nobody could be asked -- somebody whose only way in is a provider that takes
no request to ask again, Google's or GitHub's, whose token then carries no
`amr` unless the provider happened to ask them during the trip -- and what to
do then is the app's: say so and go on, or refuse. `auth_time` alone is not the
check: it is the moment the issuer was answered, which a provider that still
knew somebody answers without asking them anything. The `credentials` scope
says beforehand who has nothing roster would ask for (§ *A relying party that
asks what somebody has*). How much is enough is the app's to say of what `amr`
lists: there is no `acr`, and nothing says beforehand which connection can be
made to ask again. And a refresh says the `amr` of the flow its grant began at
(§ *What a token says of somebody*).

### Signing out reaches the issuer

`/logout` is the third thing Hydra redirects to, beside `/login` and `/consent`,
and half the time it draws nothing: a sign-out that proved a relying party asked is
accepted silently, and one that did not gets a confirmation screen.

Without it, *sign out* is a lie in the most convincing way a deployment can
produce one: the product's own session goes, the next page starts a flow, Hydra
still remembers the browser and answers it **without a form**, and the person who
clicked the button is looking at their name again. Nothing has leaked. They are
still right. So an app that means it sends the browser to the issuer's
`end_session_endpoint` -- `examples/product` reads it off discovery -- and Hydra
redirects here with a `logout_challenge`. payday's `authoidc.Page` makes both
hops itself and keeps the ID token for `id_token_hint`, and `relying` is the
join that ends its session when roster refuses the person
([relying-app.md](relying-app.md) § *Signed in through roster's issuer:
`relying`*).

Three things about that are worth knowing before you deploy it, and each of them
cost a cluster run to find:

- ⚠️ **`rp_initiated` does not mean a relying party asked.** It means the request
  carried an `id_token_hint`. Hydra raises the challenge either way and asks this
  app about it, and `docker/flow.sh` walks both halves against the pinned
  version. Read as the wider thing, it
  refuses every sign-out from an app that does not keep its `id_token`, which is
  most of them -- so there is a **confirmation screen** instead. A third party can
  cause a question; the person who did click *sign out* answers it. It names no
  app, because a request that proved which one is a request this screen is never
  drawn for. And `POST /logout` asks Hydra about the challenge again rather than
  believing the form, so the confirmation cannot be skipped.
- ⚠️ **The redirect back needs `id_token_hint`**, and Hydra says so in as many
  words: *logout failed because query parameter post_logout_redirect_uri is set but
  id_token_hint is missing*. So an app that wants somebody to land back on its own
  page keeps the token for that and nothing else -- `examples/product` does, in its
  session, and pays for it in cookie -- and an app that cannot asks for no redirect
  and signs out onto the issuer's own page.
- ⚠️ **Set `urls.post_logout_redirect`.** That is the page the one that does not
  come back ends on, and left unset it is Hydra's own fallback, whose last line is
  *If you are a user, please contact the administrator.* Every word of it is true,
  and it is the last thing a person sees after clicking *sign out*. The Login App
  serves `/signed-out` for it.

**It ends this app's own session too, and the delegation in it.** A yes to
Hydra -- the silent one, or the confirmed one -- clears this app's cookie in the
browser that asked and revokes the delegation the session held, so a copy of the
cookie is nobody at roster from then on. Two things about that were not so, and
are now:

- The revocation went out **unnarrowed**. A logout challenge names a subject and
  no redirect, so the request is in no tenant's flow, and this app's one key
  calls nothing until it is narrowed: roster refused, the refusal was dropped,
  and the delegation outlived the sign-out by whatever was left of `remember`.
  The same was true wherever a session is ended outside a flow -- the consent
  hop of a deployment with `remember: 0`. A session says which tenant it is of,
  so the revocation is made there whoever asked for it
  (`frontdoor.Config.In`), and one that fails is logged
  (`TestEveryEndingRevokesTheDelegation`).
- It ended **whichever** session the browser held. A logout challenge is about
  one subject, and Hydra raises one for an `id_token_hint` whichever browser
  presents it; a browser signed in here as somebody else had its own cookie
  cleared by it. This app's session is ended only when the challenge's subject
  is the person the cookie names (`TestASignOutEndsOnlyItsOwnSubjectsSession`).
  Hydra is told yes either way: what the challenge is about is its own.

**It does not reach the other products.** Somebody signed in to two apps who signs
out of one ends the issuer's memory and that app's session; the second app's cookie
is its own until it expires. Closing that is **back-channel logout**, one
`store.Del`, and it is the product app's half rather than roster's -- the hop above
is roster to Hydra, and this one is Hydra to whatever holds a session.

### A device with no browser

`/device` is the fourth thing Hydra redirects to, and it is the smallest screen here:
one field, and nothing behind it.

The shape is RFC 8628, the OAuth 2.0 Device Authorization Grant -- a television, a
set-top box, a shell on a server. It asks the issuer for a `device_code` and a short
`user_code`, prints the code and an address, and polls the token endpoint until
somebody has been there. What a person does is open the address on a phone or a
laptop, type the eight characters, and sign in; the device, which never sees any of
that, is handed a token on its next poll. An app's own command line that is such a
device need not write it: payday's `authoidc.Terminal` is the flow (`--device`),
and `relying.Withdrawn` in front of the API the token is for is the join to
roster's word ([relying-app.md](relying-app.md) § *Signed in through roster's
issuer: `relying`*). Its client is the terminal's, which does the device grant beside the code
grant: public, the tenant's host beside its two loopback callbacks, the
audience of its API and both words for a refresh (§ *What changes when Hydra is
in front*, *A command line*), and `docker/terminal.sh` walks its device grant
too, a refresh and the revocation after it.

**Even if the command line always uses the device grant**, register it as
a terminal following `deploy/clients/cli.json`. A client with the device
grant and no `authorization_code` grant looks just like a television that
lets its token expire. `roster login doctor` skips the refresh checks for
such a registration.

**It is not how a terminal gets a roster credential.** That is the account app's
`roster sign-in`, it is a different flow for a different caller, and
`docs/usage/ways-in.md` is where it is written down. The two are worth keeping apart
because they look identical from the outside:

| | what it is for | who runs the protocol |
| --- | --- | --- |
| `roster sign-in` | a **terminal** that wants a roster key (`rt_`) | the account app |
| this | a **device** that wants an OAuth token from this issuer | Hydra |

roster's part is two handlers, and that is on purpose: the code's alphabet, its
lifetime, the `slow_down` a client that polls too fast is told, binding the code to
the device that asked -- all of it is Hydra's, and a second copy here would be a
second set of numbers to get wrong. What Hydra does not do is ask a person, which is
this app's part in every other flow too.

Three things to know before deploying it:

- ⚠️ **Set `urls.device_verification`.** It is what brings a browser here at all;
  unset, Hydra serves its own fallback at `/oauth2/fallbacks/device` and the person
  holding a code is told an administrator has not configured something -- the same
  failure `urls.post_logout_redirect` above exists to avoid. `deploy/hydra.yaml`
  sets it and `docker/device.sh` refuses to pass without it.
- ⚠️ **A device client registers a `redirect_uri` it will never use.** Which tenant
  a flow is about comes from the redirect the authorization request named
  (*Signing in by address, and where the tenant comes from*, below), and a device
  flow has no redirect -- so what answers is the one the client registered, and a
  device client with none resolves to nobody. What that looks like is **the right
  password being refused**, which is why `roster login doctor` reports it as broken
  and says why. Register the tenant's own host; nothing will redirect to it. And
  one tenant's: several names of one tenant are one answer and a name nobody
  has is passed by, but with redirects at two tenants' names a device flow is
  about neither and is refused, which `doctor` reports as broken too. A command line's
  loopback address beside it is not counted (§ *What changes when Hydra is in
  front*, *A command line*), so one client can do both.
- **A device asks for an API as a client's redirect does**: `audience` on its
  `POST /oauth2/device/auth`, for an API its client is registered for, and the
  access token it is handed at the end is for that API -- Hydra's own
  introspection answers `aud: ["urn:roster:demo:api"]` for the token
  `docker/device.sh` polls for (v26.2.0). It is held to the client's
  registration at consent, as every flow's audience is -- and for a device that
  is **before the screen asks anybody**: an audience its client is not
  registered for is refused at `GET /consent`, Hydra told `invalid_target`, and
  the page served rather than the browser sent on to the issuer, whose answer
  to one sent with a device's refusal is a bare `400`. The page's `/flow` is
  403 for it, so what the person sees is *this login is not working … an
  operator has to look at it*, which is so: the client's registration, or the
  app that asked, is what has to change. The operator finds it on this app's
  log, once, at `WARN`, with the client, the audience and that it was a
  device's. It was refused after the person had clicked allow. **The device
  itself is still answered `authorization_pending`** until its code runs out:
  how the issuer ends a device's request is the issuer's, and nothing here
  knows it (`TestAnAudienceIsRefusedBeforeAnybodyIsAskedToAllowIt`;
  `docker/device.sh` walks it).
- **The screen cannot say what is being authorised.** Hydra offers no way to read a
  device challenge -- there is `.../requests/device/accept` and no getter beside it
  -- so there is no `/flow` for this screen, no client name and no brand on it. What
  the device is asking for is named on the **consent** screen, one hop after the
  code is accepted, so a person still sees it before anything is granted.
- **So a device's consent is always drawn**, whatever `login.consent` says and
  whatever Hydra remembers. The sentence above was true of `consent: ask` only:
  under `skip`, the default, there was no consent screen, and somebody who typed
  a code and signed in -- or only typed it, in a browser Hydra remembers -- had
  let a device in with nothing having named it. `skip` rests on a client of the
  deployment's having sent the browser here; a code is typed by somebody who was
  shown one, or sent one. Hydra's consent request has no field that says a device
  began the flow (v26.2.0), so it is told by the request Hydra recorded:
  `…/oauth2/auth?…` for a client's redirect, `…/oauth2/device/verify?client_id=…`
  for a device's code. Anything that is not the first is drawn, so that what this
  app cannot place costs a click and not a grant
  (`TestADeviceIsGrantedOnAScreen`; `docker/device.sh` walks it against the real
  Hydra under `consent: skip`).

A code Hydra refuses is answered **400 with no detail**, one answer for one never
issued, one already spent and one expired. Telling them apart would answer *is this
code real* to whoever is typing, which is what RFC 8628 §5.1 is about — and it is
also the one place this app tells Hydra saying no apart from Hydra not answering, so
that a mistyped code is not reported as a broken deployment.

### Putting people in, and letting them arrive

An operator entering somebody in advance knows their **address**. Whether they
know the subject a directory will assert depends on the claim the connection
reads it from (§ *Which claim is the person*). Where it is one the directory
mints for this app -- Entra's `sub`, one per app registration -- it does not
exist until the first sign-in. Where it is the directory's own identifier of the
person -- Entra's `oid`, the *Object ID* its portal shows -- it is known before,
and the `Identity` row can be written ahead (below). So `invited`, which matches
an `Identity` row, admits nobody through a directory but those somebody linked
by hand, or a directory provisioned ([scim.md](scim.md)).

`expected` is the policy that means what *putting people in* sounds like: a
`Holder` with an `Email` row, matched on the first sign-in and linked to the
identity then, so every sign-in after it is the ordinary lookup. `enrolling` does
the same match first and creates only when there is none -- which is not an
optimisation but a **fix**: without it, entering somebody in advance broke their
sign-in, because the alias an operator chose is the alias `enrolling` derives and
`Holder.Add` answers AlreadyExists.

**`enrolling` makes a person of whoever a directory says signed in, and some
directories are everybody's.** `login.enrol` is one setting for the whole app,
so it is every tenant's and every connection's that does not say otherwise. A
connection at an issuer anybody has an account at -- GitHub, Google,
Microsoft's `common` or `organizations` -- then makes a person of that tenant
out of anybody who signs in there: nothing holds such a connection to one
organisation's accounts, and what Google says of whose account it is (`hd`,
below) is asked only under `domains` and `config.routed_only`. It is the
setting for a deployment where that is meant, or whose tenants connect only
directories of their own.

**A tenant says otherwise with `config.enrol`**, which narrows the front
door's and never widens it: the narrower of the two applies, so a tenant at
`expected` under a front door at `enrolling` makes nobody, and a tenant at
`enrolling` under one at `expected` makes nobody either, because the front
door's role holds no `HolderService.Add` to make anybody with. **That is the
cost of a front door that enrols**: every tenant on it that says nothing is
enrolling, so a deployment whose front door enrols and that has a tenant that
should not, sets that tenant's `enrol`. The setting is read at the sign-in of
somebody nobody has linked yet -- the only sign-in a policy is asked about --
so a change is the next such sign-in's, with no restart.

**`domains` is the one that holds a connection to an organisation's own
accounts.** `expected`'s match comes first, as under `enrolling`, so somebody
an operator entered arrives at whatever address and through whatever
connection verified it. Then a stranger is made only where all three hold: the
provider says the address is verified; its domain, the exact string after the
last `@`, is a `MailDomain` of the tenant; and that mail domain's `provider` is
the connection they arrived through. *Verified* is each provider's word about
its own users: GitHub verifying that somebody reads a mailbox at the
company's domain is not the company's directory saying they are theirs, and
makes nobody. So *our company's addresses just get in, and anybody else is
refused unless they were entered* is a tenant at `domains` with a mail domain
routed to its directory's connection, under a front door at `domains` or
`enrolling`. **At Google, a company's address is not a company's account.**
Anybody may make a personal Google account with an address they read mail at,
and `email_verified` says only that they once did; Google answers for the
address where the token has `hd`, the domain of the Google Workspace or Cloud
organisation the account belongs to. So an arrival through a connection at
Google's issuer whose token has no `hd` is a personal account, which the
organisation's directory does not vouch for: at a domain routed to that
connection it is `403`, *this account has not been invited*, and nobody is
made, and the front door says so once in its log -- the tenant, the provider,
the subject and the domain, and not the address. `hd` is not compared with the
address's domain, since an organisation has more than one domain; the address
being verified on an organisation's account is what makes it the
organisation's. Somebody entered by address still arrives by a personal
account, as by any account that verified it. `hd` is read in a token Google
signed and nowhere else, as `xms_edov` is read only in Microsoft's. A mail domain that routes to no connection admits nobody of its
domain; one whose connection is gone cannot be, since a connection a mail
domain names is not erased, and a name that is no connection is refused when
it is written (`MailDomain.provider`). A mail domain written before that rule
that names no connection is not looked at again: it routes nowhere, and under
`domains` admits nobody until it is written again. Whether a domain routes to
a connection is `FrontService/WhereFrom`, which both front doors' roles hold
always; a front door that runs as a process of its own takes it, and
`HolderService.Add` for `domains`, when its `provision` is run again.

**And a tenant may hold its domains' people to their domain's connection**
(`config.routed_only`). `domains` admits a stranger by their domain's
connection; this refuses the domain's people every other one -- a sign-in, an
account written, a password, an address proved on another provider's word --
and so ends a person of the company who was shut out of its directory going on
signing in by a GitHub account they had connected. An arrival verified at the
company's domain through another connection is then refused before anything is
written: matched to no invitation, linked to nobody, its address not proved;
and an address at that domain typed into a form is told where its people sign
in, with no password checked.
What turning it on does and does not do, and the way back when the directory is
down, is § *A domain's people, through their domain's connection only*.

**A first sign-in under `enrolling` is two writes, the person and then their
account, and the front door keeps them together as far as it can.** Roster has
no one write for both that a front door may call
(`HolderService.Provision` is a directory's). So:

- What the account would be refused for on its form is asked **before anybody
  is made**: a subject that is an address or has a space at an end, and one
  that is no GUID where the connection names people by `oid`. That is a
  connection naming the wrong claim, and everybody who arrives through it is
  answered that this login is not working, as before -- and no longer leaves a
  person behind at every try, with the plain name and no way in.
- Arrivals of one account **take turns** at a front door, so two tabs of one
  new person are one person: the second finds what the first made.
- Two front doors are not one. A person arriving at both in the same moment --
  the Login App and the account app, or two replicas of one -- is looked for
  twice before either writes. Each is signed in as the one person the account
  was linked to; whoever the other made is left with a name nobody chose and no
  way in, and the log says who, as a warning, for an administrator to erase
  (`roster --as admin holder erase`). A front door does not take them back
  itself: erasing a person is not held to what they hold, so a role that
  could would reach everybody in the tenant.

What cannot be asked beforehand is what is about a row. For somebody an
operator entered, a link refused because they hold more than the front door is
the refusal below. For somebody `enrolling` has just made, who holds nothing,
it is a front door whose role lets it make people and not link them, which is
not the role `roster login provision` or `roster account provision` writes; a
front door given such a role still leaves a person at each try, and its log
names each.

Matching asks two things. The **directory** has to say the address is verified:
one that let somebody type an address into their own profile would hand out
whichever account carries it. And the **row** has to be somebody's word that it
is the person arriving -- proved (`date_verified`), or an **invitation**: written
by somebody other than its holder (`Email.entered_by`), vouched for by no
directory, about a holder with no identity, credential or key yet, which
`HolderService.SignsIn` says. Anything else matches nobody.

The second half was missing, and its absence was an account taken in advance. An
address somebody wrote onto their **own** account -- typed at the account page,
or handed over unchecked by a directory that lets its users say any address --
is a claim nobody checked, and matching by it handed whoever arrived verified at
that mailbox to the account that made the claim: the rightful holder's first
sign-in through GitHub was linked to the squatter's account and signed in as it.
Now they are a stranger to the lookup, the policy decides about them as about
anybody, and the address follows the proof to them (`Email.Attest`). An operator
who enters somebody with a password as well, or links them a way in, has given
them a way in, and the address is no invitation; they prove it, or arrive by the
way they were given and connect the directory from the account page.

**Somebody entered and given a role is linked by an administrator, not by the
front door.** The link a first sign-in makes is a way into an account, written
by the front door itself, and nobody writes a way in for somebody who holds
more than they do ([usage/rules.md](usage/rules.md)). A front door's role is
short on purpose, so anybody bound anything it does not name -- an
administrator invited by address is the ordinary case -- is matched and not
linked: a front door that linked whoever it matched would be a way to become
anybody whose address a directory will vouch for. They are answered `403`,
*this account is known here and is not linked yet; an administrator of your
organisation has to link it for you*, at the Login App and at the account app
alike, and the front door says in its log, as a warning and not an error, who
arrived and what to link -- the subject, as the directory asserted it:

```
arrives: known here and not linked, because this front door may not write their way in; … tenant=contoso holder=… provider=entra subject=<what the directory calls them>
```

An administrator of the tenant, or an operator at the box, writes that link,
and the next sign-in is the ordinary lookup:

```sh
roster --as admin identity add '{"holder":{"slug":{"alias":"dana","tenant":{"alias":"contoso"}}},
                      "provider":"entra","subject":"<the subject the log said>"}'
```

**Or link them before they arrive, where the subject is known.** At a
connection that reads `oid`, the subject is the person's Object ID at Entra,
which an administrator of the directory reads off the person's page in its
portal, and the same command writes the link ahead of any sign-in. It is held
to what every way in is held to -- whoever writes it holds no less than the
person -- and an administrator of the tenant does:

```sh
roster --as admin identity add '{"holder":{"slug":{"alias":"dana","tenant":{"alias":"contoso"}}},
                      "provider":"entra","subject":"5d3f1c2a-8b7e-4f6a-9c1d-2e3f4a5b6c7d"}'
```

```
id           01a21710-b918-8c1e-9608-139c908638f3
holder       01a21710-9855-8c8b-8402-8db4e9a3ad38
provider     entra
subject      5d3f1c2a-8b7e-4f6a-9c1d-2e3f4a5b6c7d
tenant_id    01a21710-7a18-8fac-ae01-6e08de137cc7
date_updated 2026-11-26T08:55:01Z
date_created 2026-11-26T08:55:01Z
```

Their first sign-in is then the ordinary lookup, under any `login.enrol`, and
binding them their role first changes nothing. Where the tenant's directory
provisions people over SCIM, `roster scim adopt` writes the same link for
everybody it matched, from the identifier the directory sends
([scim.md](scim.md)).

Where the subject is minted for this app -- a connection reading Entra's `sub`
-- nobody knows it before the first sign-in, and the order is the other one:
enter somebody first and bind them their role after they have arrived once, and
the front door links them itself.

**Or invite them: the third road, and the one that needs nobody to read a
subject.** Each road above has a hole. Matched by their address, somebody is not
let in where they arrive with another address than the one entered, nor where
they were given a role first; handed a password, somebody has to hand it over.
So an administrator added by another was let in by neither without somebody
reading a subject off a provider, and nothing told anybody they were added.
`HolderService/Invite` mints a link for somebody with **no way in yet** -- no
account at a provider, no credential, no key, the test `SignsIn` answers and an
address is matched by -- and answers it to whoever asked, who delivers it, in a
product's words and under its name, as every link is delivered:

```
<config.front_door>/invited?at=<tenant id>&token=<token>
```

The account app's `/invited` asks, then signs them in; and on their account
page, whenever they have no account connected and no password, they are told
they cannot sign in again until they have one, and offered whichever the tenant
offers. Connecting an account is theirs then, at whatever address the provider
says, and so is a first password: the sign-in the link made is fresh. It is
held as `Identity.Add` is -- across the tenant, by somebody who holds no less
than the person -- so an administrator invites another. It is good for seven
days unless asked for less (thirty at the most), is spent again and again until
they have a way in, and a second invitation ends the first
([usage/ways-in.md](usage/ways-in.md) § *An invitation*;
`TestSomebodyInvitedConnectsAnAccountAndSignsInWithIt`,
`TestSomebodyInvitedToATenantWithPasswordsSetsOne`).

Not in a tenant that says `config.routed_only`, for somebody with an address,
proved or not, at a domain that routes to a connection: the tenant has said
its domain's people come through the connection and not by a link. `Invite`
refuses them, and a domain that begins to route after the invitation ends it
(`TestAnInvitationIsForNobodyWhoseDomainRoutes`). They sign in through that
connection; somebody given a role before they ever did is linked by an
administrator (`IdentityService/Add`, above), or is given the role once they
have arrived.

**Nor is somebody linked who already signs in through that provider by another
account.** A proved address names its holder to whoever arrives verified at
it, and that holder may have an account at the same provider already: theirs
at the directory was made again, or the address is somebody else's there now.
roster refuses a second account at one provider, and which of the two it is,
is not a front door's to guess. They are answered `403` too -- *somebody here
already signs in with another account at this provider, under the address
this one carries; an administrator of your organisation has to say which
account is theirs* -- and the log says, as a warning, the subject that arrived
and the one they have. Where it is the same person, an administrator takes the
old account away and links the new one; an account that is somebody's only way
in is not taken away, so they are given another first:

```sh
roster --as admin vouch reset @contoso/dana          # or any other way in; printed once
roster --as admin identity erase <the id of the account they had>
roster --as admin identity add '{"holder":{"slug":{"alias":"dana","tenant":{"alias":"contoso"}}},
                      "provider":"entra","subject":"<the subject the log said>"}'
```

Where it is another person, an administrator enters them on a row of their own
and says whose the address is: a proved address does not change hands by
itself.

**Nor is somebody who was erased signed in, or made again.** An erase stamps
the person and leaves their account at the provider and their addresses theirs,
so that `roster restore` gives back who they were
([operating.md](operating.md) § "Destroying somebody, which an erase does
not"). So somebody arriving by that account, or verified at an address they
proved, is found to be a person who is not here -- under every policy, and
`enrolling` makes nobody in their place. They are answered `403`, *this account
was deleted here; an administrator of your organisation can bring it back, or
let it go*, at the Login App and at the account app alike. It is one sentence
whichever of the two they were found by, and it is said only to whoever the
provider says holds the account or the mailbox: an address the provider did not
check is told nothing. The log says, as a warning, who they were, by identifier
-- their alias came free when they were erased -- and what they were found by:

```
arrives: somebody erased arrived, and was told their account was deleted; … tenant=contoso holder=<their identifier> provider=entra subject=… by="the account they had"
```

An operator brings them back, at the box; or an administrator of the tenant
lets go of what they still hold, after which the next arrival is a stranger's
and the policy decides:

```sh
roster --as admin restore <the holder the log said>                # they are who they were
roster --as admin identity list '{"filters":[{"holder":{"id":"<the holder the log said>"}}]}'
roster --as admin identity erase <the id of the account>    # or: the account is nobody's
roster --as admin email list '{"filters":[{"holder":{"id":"<the holder the log said>"}}]}'
roster --as admin email erase <the id of the address>       # and the address
```

An address they never proved needs none of it: it names nobody, so whoever
arrives verified at it is a stranger, and takes it. And **`holder.forget_after`
is never unless the deployment set it**: where people delete their own account
and come back, set it, or each of them is refused here until an operator forgets
them.

What `enrolling` calls somebody is derived from the address and is **not** the
local part of it: an alias begins with a lowercase letter and holds lowercase
letters, digits and single hyphens, so `first.last` -- which is what a corporate
directory hands out -- is not one. Every run of anything else becomes a hyphen, so
`Erin.Hart@contoso.example` is `erin-hart`; two addresses that fold to the
same word both get in, and the second is the word plus four characters. An alias is
changed afterwards; a refused sign-in is not.

And only from an address the directory says is **verified**, which is the
condition matching asks. An address it does not vouch for is one the person
typed, and somebody who typed `ceo@contoso.example` is not `ceo` here: they are
enrolled -- who arrives is the policy's -- under a name nobody chose, as
somebody with no address at all is, and change it afterwards. Entra says an
address is verified with `xms_edov` and not otherwise
([operating.md](operating.md) § *Any Microsoft account*), so a directory of
people enrolled through Entra without it is a directory of such names.

### Somebody with no account at the directory

An intern, a contractor, a robot: no Entra account, and they still have to sign in.
Nothing above applies to them, because `login.enrol` decides where somebody who
**arrived through a directory** lands.

```sh
roster --as admin holder add @contoso/intern-kim
roster --as admin vouch reset @contoso/intern-kim      # thirty-two bytes, printed once
```

and a role, the way [usage/permissions.md](usage/permissions.md) writes one. The
form takes an alias where it would take an address, and the rest is the password
path at the top of this page. No `Email` row is needed for the sign-in:
`preferred_username` is the alias, and the `email` claim is simply absent, because
`claimsOf` writes a **verified** address or nothing rather than a token that lies.

Two things to know before the first one of these exists.

**`config.password` locks them out.** The two features point opposite ways: an
operator whose people *mostly* arrive through a directory turns the password off,
and the people who cannot use the directory are exactly the ones that refuses.
roster enforces it, so this is not a form that disappears -- it is `Vouch.Verify`
saying no.

**Give them the address they will one day have.** This is the one that shows up
late and reads as a bug. The day the intern gets an Entra account, `expected` and
`enrolling` look for an `Email` row carrying the address the directory vouched for
-- and if the operator never wrote one, there is nothing to match and `enrolling`
makes a **second** `Holder`. One person, two `sub`s, and the first one holds their
history.

```sh
roster --as admin email add '{"holder":{"slug":{"alias":"intern-kim","tenant":{"alias":"contoso"}}},
                   "address":"kim@contoso.example"}'
```

The first sign-in through the directory then finds that row, links the identity to
it, and every sign-in after that is the ordinary lookup. The other way round works
too and is the person's own: signed in with their password, they attach the
provider account from the account page (`Identity.Attest` with their own reference)
-- except at the connection the tenant's directory provisions through, where an
account is the directory's to say and not the person's ([scim.md](scim.md)).

### Which claim is the person

A `Connection` says which claim of the token is a person's subject
(`subject_claim`): `sub` unless it says otherwise. **Entra needs `oid`.** Its v2
`sub` is pairwise -- one per app registration -- so it names somebody to this front
door alone, while `oid` is the same everywhere: what the portal shows, what another
app sees, and what a directory provisioning people sends as their `externalId`.
`oid` comes only with the `profile` scope, and a token without it is refused rather
than read by `sub`, because under the other claim it is somebody else.

An `oid` is a GUID, and a GUID is one spelling here: kept in small letters, as
Entra writes it, and looked for in small letters however it was asked for. A
token, a directory's `externalId` or an operator's `roster identity add` that
says one in capitals names the same person, and not a second. Only where the
connection says `oid`: a `sub` is whatever its provider says, capitals and all.
And only where a provider may issue one: a connection at GitHub's or Google's
issuer that says `oid` is refused where it is written, since nobody would sign
in through it and going back is not the tenant's.

Moving a connection people already sign in through is one line, and nobody is
lost. The front door finds each person by the `sub` their identity was keyed by and
moves it to their `oid` -- once, with the token that carries both
(`IdentityService.Resubject`). Somebody it may not move, because they hold more than
the front door, signs in by the row they had and the front door says so in its log;
an operator moves them with `roster identity resubject`, the `oid` read off the
portal. A tenant moves forward and not back: everybody already moved would be a
stranger under `sub`, so going back is the deployment's.

### The address a directory hands over

It is written down, on that directory's word.

| the directory said | the row |
| --- | --- |
| `email_verified: true` | the address, the voucher, **and the stamp** -- so the token carries `email` |
| nothing, or false | the address and the voucher, **no stamp** -- the address is kept, and nothing claims a check that did not happen |

The second row is the common one and is why this is not a flag the app decides:
Microsoft's endpoint often sends no `email_verified` at all, and the right answer is
to keep the evidence rather than guess. `Email.vouched_by` is *which identity
vouched for it, if one did*, and `Email.Attest` is the second road to
`date_verified`.

It is written at every sign-in, not only the first, so a directory that starts
saying an address is checked is believed about people who arrived before. A
sign-in after the first reads the address first (`EmailService.Get`, which both
front doors hold) and sends nothing when there is nothing to write: the address
is already that person's, and the directory says no check that the row does not
already have. A first sign-in writes with no read, since its address is new more
often than not.

So what roster's log shows of a sign-in is a write when there is one. The one
refusal left is the rule that no front door writes a way into the account of
somebody who holds more than it does ([usage/rules.md](usage/rules.md)): an
administrator whose address at the directory is one roster does not have for
them leaves a `NotFound` and a `PermissionDenied` at every sign-in, and signs in
all the same, until an administrator adds the address to them.

What a magic link is still for is the other thing entirely: an address **nobody**
has vouched for, typed by a person, where the way to find out whether they hold
that mailbox is to send a nonce there and see it come back.

### A tenant with no passwords

An operator whose people all arrive through a directory turns the password off, and
it is **not** *do not draw the form*. `TenantConfig.password` is a fact roster
enforces: `Vouch.Verify` refuses the right password, and `Vouch.Link` mints no
recovery link -- which ends by handing somebody a password, so a link for such a
tenant is a mailbox full of dead ends. The sign-in pages read the same field and
draw no form, and that is the **consequence** rather than the feature. A switch that
only hides a form is a lock somebody sets and does not get.

There are **three** of them, and the third was told last: the user console drew the
form unconditionally until `AuthService.Offers` existed, so for such a tenant it
offered one whose every answer `Vouch.Verify` refused, and said only *no*. The Login
App is told by `/flow` and the account app by `GET /providers`; on the data plane a
page cannot be told by a route (`Server.http` in `cmd/serve.go` says why) and cannot read the tenant
through the wall before it has a frame, so it asks.

Three things it deliberately does not reach:

| | |
| --- | --- |
| `Credential.Set` | a tenant that turns it back on should find its people's passwords where they left them |
| a second factor | not a way in, so a tenant's answer about ways in does not touch it: the row stays as it was. It is asked for where a password is taken, and at a sign-in somebody who arrives through a directory is signed in on the directory's word and asked no factor of roster's (`Vouch.Accept`; [usage/ways-in.md](usage/ways-in.md) § *A second factor*). Asked to prove who they are again, somebody already signed in here is asked their authenticator app by itself, whichever way they came in -- in a tenant with no passwords as in any other (§ *Asked again*, `#757`) |
| another tenant | it is one row's setting, read through the wall on a call that was reading that row anyway |

**Unset is yes.** The field carries presence where everything around it does not,
for exactly that: a tenant that has never said would read *false* for an implicit
bool, and lose the one credential roster holds itself.

### A tenant that asks for a second factor

A tenant whose people are not to be signed in on a password alone says so,
`TenantConfig.second_factor` (`#760`), and like the password's own switch it is
a fact roster acts on rather than a screen a door draws. Every door signs
somebody in on `ok`, so the rule is held where `ok` is answered: a password
proved, and no second factor beside it, is **not `ok`** in such a tenant,
whichever door took it. A rule a door kept would be kept by that door alone.

What each door does with it:

| | |
| --- | --- |
| the Login App, the account app | the first form is half of a sign-in, as for somebody with an authenticator app. Somebody who has one is asked it, exactly as before. Somebody who has none is answered half way with nothing to offer and `enrol: ["totp"]`, and the page sets an authenticator app up in that sign-in (below). Hydra is told nobody until its first code is answered, and then that person with `amr` `["password","totp"]` (`TestHydraIsToldNobodyUntilTheSetUpsCodeIsAnswered`, `TestSomebodyWithAPasswordAloneSetsUpAnAppInTheirSignIn`) |
| the user console, the admin console | `AuthService/SignIn` answers half way with nothing to offer and `enrol: ["totp"]`, and sets no cookie. `AuthService/Enrol` with that continuation sets an authenticator app up in the sign-in, as `Vouch.Enrol` at this door -- public as `SignIn` is, and spent at the tenant it was begun at and by nothing else -- named in the app by the tenant's name, or its alias where it has none; its first code, at `SignIn` with the continuation `Enrol` answered, sets the cookie. A wrong one is the first form again, counted where a wrong code is; a set-up refused is a second proof the page cannot ask for (`TestTheUserConsolesSignInLetsNobodyInOnAPasswordAloneWhereTheTenantSaysSo`, `TestAWrongFirstCodeAtTheUserConsoleSetsNoCookieAndSpendsTheAttempt`, `TestTheUserConsolesSetUpIsRefusedAsADeadAttemptIs`). Whoever runs the deployment is held where their own plane says so: `roster control tenant update` writes `config.second_factor` on the control plane's one tenant, and from then on an operator sets one up at the admin console as anybody does at theirs (`TestAnOperatorIsHeldWhereTheirOwnPlaneSaysSo`) |
| LDAP's bind, `roster vouch` at a shell | half way is no for them, as it was; the shell says an authenticator app is set up at a sign-in page (`TestAShellSaysASecondFactorIsToBeSetUpAtAPage`, `TestAShellSaysASecondFactorIsToBeSetUpWithNoContinuation`) |
| the account page's recovery by mail | finished by what the tenant lists (§ *What finishes a recovery link*); where it lists nothing, it gives nobody of such a tenant a new password, with a second factor or without. The link is spent, the password they had is the one roster still takes, and the page says that whoever administers them gives a new one (`TestARecoveryLinkGivesNobodyANewPasswordWhereTheTenantAsksForASecondFactor`) |

**Held** is an attempt begun by a password -- every form, `Vouch.Verify`,
`Vouch.Delegate`, `AuthService/SignIn`. A recovery link stands where the
password would, and what finishes it is the tenant's list (§ *What finishes a
recovery link*). **Not held**, each for its own reason:

- **an invitation.** It is good until its person has a way in, a second factor
  counts as one, and a set-up left half way would end it; what it is for is
  choosing a password, and that password's first use is where the rule is held
  (`TestARecoveryLinkIsHeldAndAnInvitationIsNot`);
- **a directory's word** -- `Vouch.Accept`, and the link a front door hands a
  browser on it: the directory's to ask (`TestADirectorysWordIsNotHeld`);
- **a key**, which is not a sign-in.

A caller that is nobody -- no frame: an app that embeds roster and asks in its
own process, the box, a test -- is answered the same less the handle: what was
proved and `enrol`, with no `ok`, no continuation and nothing available. It
fails closed, and nothing can be set up from it, since there is no attempt
(`TestAVerifierWithNobodyToMintForHoldsATenantsSecondFactor`).

**What it does not end.** A session or delegation already out runs to its end.
Taking one's own factor off is not refused, and an administrator may take one
off somebody; the next sign-in with a password sets one up again.

**The set-up is a step of the attempt.** `Vouch.Enrol`, with the continuation
the first form was answered, writes an authenticator app nobody has confirmed
yet and answers its seed and its `otpauth://` address once, beside a new
continuation whose one factor is that app; the first code at `Vouch.Continue`
confirms it and finishes the sign-in. It is refused as a dead continuation is
for anything but an attempt that would be answered `enrol` -- the tenant says
so, something that begins a sign-in was proved, no second factor was, and the
person has **no confirmed factor** -- so a password alone cannot set an app up
beside somebody's own and walk past it. A wrong first code spends the attempt,
counted where a wrong code at the second form is, and the next attempt's
set-up replaces the app nobody confirmed. The page draws the address as a QR
code it makes itself: the seed goes nowhere but the page. Where the tenant
also says `recovery_codes`, the set-up hands its person a set of recovery codes
beside the app, which the page shows once the first code is right
(§ *Recovery codes*).

**The first to arrive with the password sets the app up**, and from then on it
is that app's code that is asked. Two habits follow:

- **turn it on before passwords are handed out**, so that the first sign-in
  with one is its owner's;
- **follow a factor taken off somebody with a new password for them**: until
  then, whoever knows the old password arrives with nothing to stop them and
  sets up an app of their own.

Turning it on is refused (`FailedPrecondition`, naming `config.second_factor`
and `vouch.keys`) in a deployment that holds no key to wrap a seed with: nobody
could set an app up, and everybody with a password would be shut out
(`TestTurningTheSecondFactorOnNeedsAKey`). Turning it off is never refused.

### Recovery codes

A person who loses the phone their authenticator app is on has no way in but
somebody taking the factor off them. A small tenant's administrator does that
by hand; whoever runs an app for the public cannot. So a tenant may say that
its people keep **recovery codes**, `TenantConfig.recovery_codes` (`#760`):
**a set** of ten, each good once in place of a second factor. Off unless said,
and apart from `second_factor`: a tenant may ask for a factor and offer no
codes, or offer codes where a factor is each person's own choice. Like that
one it is a fact roster acts on, read at each step and never taken from a
caller, and turning it on is refused in a deployment that holds no
`vouch.keys`, naming `config.recovery_codes` and the key, since a set is kept
under the key a seed is (`TestTurningRecoveryCodesOnNeedsAKey`). Turning it
off is never refused, and ends nothing stored: the codes somebody made stay on
their row, and are neither offered nor taken while the tenant does not say it.

**Who makes a set, and when.** The person, for themselves, at
`CredentialService/Enrol` with kind `recovery`, and nobody else: an
administrator who could make somebody's codes would be handed them, so a
caller who is not the person is `PermissionDenied` whatever they hold. From a
sign-in a few minutes old, as taking one's own factor off is, since a new set
ends the old one and what it hands out stands for the second factor. Only
where the tenant says it, and only beside **a second factor of their own** --
an authenticator app somebody confirmed, or a security key -- since a code
stands where one would (`TestAPersonMakesRecoveryCodesFromAFreshSignIn`,
`TestMakingRecoveryCodesIsRefusedWhereItCouldNotStandForAnything`). The ten
are answered once, lower-case with a hyphen in the middle, and are not
readable again: roster keeps the SHA-256 of each, the whole sealed under the
deployment's key (`server/vouch/recovery.go`). A new set replaces the old one
on the one row a person has (`TestANewSetOfRecoveryCodesEndsTheOld`).

**Where one is taken.** At the second form, in place of the factor, at every
door that has one: the Login App's page and the account page
(`TestARecoveryCodeAtTheSecondFormIsSaidInAmrAndNotInCredentials`,
`TestSomebodyMakesRecoveryCodesAndSignsInWithOne`), either console's
`AuthService/SignIn` (`TestTheUserConsolesSignInTakesARecoveryCode`), and
`Vouch.Continue` and `Delegate` with a continuation
(`TestAFinishedDelegateOnTheLastRecoveryCodeMints`). The codes are offered,
kind `recovery`, **only beside a second factor of their own still to prove,
and always last**, so they are never the only thing left and a page that
submits the first kind it is given goes on submitting the app's. Somebody with
an app and a key whose key is lost proves the app, and is left the key and the
codes (`TestRecoveryCodesAreOfferedLastAndOnlyBesideAFactorOfTheirOwn`). A code
is taken only where it is offered; anywhere else it is a kind they do not
have, the attempt spent (`TestARecoveryCodeIsNotTakenWhereItIsNotOffered`).

**What it stands for, and what it does not.** A code stands where **every**
second factor of theirs would, so a password and a code leave nothing to
prove: `ok`, `satisfied` `["password","recovery"]`, and in a tenant that says
`second_factor` that is the factor it asks for
(`TestARecoveryCodeStandsWhereTheAppWouldAndIsGoodOnce`,
`TestAPasswordAndARecoveryCodeMeetTheSecondFactor`). A token says `recovery`
in `amr`, so an app that wants the phone for a sensitive act can tell; the
`credentials` claim leaves it out, since a code is asked of nobody. It is not
a way in: presented first, at `Verify` or at `Delegate` with no continuation,
it is refused before anybody is looked for
(`TestARecoveryCodePresentedFirstIsRefusedBeforeAnybodyIsLookedFor`). **It is
not asked by itself**: the account page's `/prove` and the Login App's
`/again` take none (`TestSomebodyMakesRecoveryCodesAndSignsInWithOne`,
`TestARecoveryCodeIsNotAskedByItself`).

**Spent by being used.** A code is struck from the set by the write that takes
it, so one code on two attempts at once finishes one of them, and two codes at
once finish both (`TestTwoAttemptsSpendingRecoveryCodesAtOnce`). The last one
struck ends the row. A wrong code is a wrong code: counted where a wrong code
at the second form is, and the attempt spent
(`TestAWrongRecoveryCodeSpendsTheAttemptAndIsCounted`).

**How long they last.** Until used, replaced or taken away. Using one takes
nothing off: the person takes the lost app off and sets up another at the
account page. Taking a factor off does not take the codes, and somebody whose
only other credential is a set of codes has nothing for a code to stand for:
under `second_factor` a password sets an app up again, and that set-up hands a
fresh set that replaces the old (below). An app set up at the account page
hands none, so there the old codes stand beside the new app once it is
confirmed. So **whoever takes a factor off because it was lost with its codes
takes the codes too** -- the person from a fresh sign-in, or whoever
administers them, as any credential
(`TestRecoveryCodesAreTakenAwayAsAnyCredentialIs`).

**Handed in the sign-in that sets an app up.** Somebody who signs in at the
Login App on their way to some app never sees the account page, and would set
an app up and keep no codes. So where the tenant says `recovery_codes`, the
set-up in a sign-in (§ *A tenant that asks for a second factor*) makes a set as
well, in the same step and after the app's row, and `Vouch.Enrol` answers it
once in `codes` beside the seed -- `AuthService/Enrol` at the consoles, and
`POST /session/enrol` at a front door, pass it on and keep it nowhere
(`TestASetUpHandsTenRecoveryCodesWhereTheTenantSaysBoth`,
`TestASetUpHandsNoRecoveryCodesWhereTheTenantSaysSecondFactorAlone`,
`TestTheUserConsolesSetUpAnswersRecoveryCodes`,
`TestASetUpAnswersTheRecoveryCodesRosterMade`). Where the tenant does not say
it, `codes` is empty and nothing else changes.

- **A fresh set, replacing any they had.** Every set-up in a sign-in hands its
  person a set, and what is handed is shown. Somebody with a set and no factor
  is somebody whose factor was taken off, and setting up anew takes the old
  codes for them; a set from a set-up nobody finished was never shown, and
  replacing always is what makes that not matter
  (`TestASetUpReplacesTheRecoveryCodesTheyHad`).
- **It opens nothing until the app is confirmed.** A code is offered only
  beside a second factor of their own, which an app nobody confirmed is not,
  and taken only where it is offered: a wrong first code, or a set-up left
  half way, leaves a set that opens nothing and that the next set-up replaces
  (`TestAWrongFirstCodeLeavesASetThatOpensNothing`).
- **The page shows it once the first code is right.** Held in the page's
  memory while the app is scanned and its first code typed, and not shown
  before: codes for an app that does not work yet are codes for nothing, and
  a wrong first code drops them with the attempt. Once the sign-in is
  finished the page does not go on yet: it shows the ten, says they replace
  any set from before, and goes on from one button, *I have kept them*.
  Somebody who closes the page there is signed in and has kept nothing, and
  makes a new set at the account page.

A set is not asked for in a sign-in on its own: `Vouch.Enrol` with kind
`recovery` is `InvalidArgument`, as every kind but `totp` is, and `enrol`
goes on saying `["totp"]` (`TestRecoveryCodesAreNotAskedForInASignInOnTheirOwn`).

### What finishes a recovery link

A recovery link stands where the password would, and a link that skipped the
second proof would turn a mailbox into an account; one that asked it lets
whoever holds the mailbox and the factor -- often one telephone -- replace a
password. Which of those a tenant wants is its own to say,
`TenantConfig.recovery_link` (`#760`): the kinds that finish a recovery link,
`totp`, `webauthn` and `recovery`, each once, kept in the order written. Unset
is nothing, and so is empty. It is read at each step from the person's tenant,
never taken from a caller (`server/vouch/recoverylink.go`).

**Who it is read for.** Somebody who **owes a second proof**: a second factor
of their own, in any tenant, or a tenant that says `second_factor`. Anybody
else is in on the link alone, and the list is not read
(`TestSomebodyWhoOwesNothingIsInOnTheLinkAloneUnderAnyList`).

**What roster answers them**, in an attempt a recovery link began:

| | |
| --- | --- |
| a second proof is already in `satisfied` | `ok`: one proof of a listed kind finishes it, whatever else they hold (`TestSomebodyWithAnAppAndAKeyIsFinishedByEitherWhereBothAreListed`) |
| factors of their own of kinds listed | a continuation offering each, as after a password -- the name, until when one is locked, a key's credential identifier and challenge -- and a recovery code after them where the next row holds (`TestAListOfTheAppTakesItsCodeAndNotARecoveryCodeNorAKey`) |
| a recovery code may stand | `recovery` listed, the tenant says `recovery_codes`, they keep a set, and a factor of theirs is still unproved, listed or not: the code is offered, last, even alone (`TestAListOfRecoveryTakesACodeWhereTheAppIsNotListed`, `TestARecoveryCodeIsOfferedLastBesideTheListedFactorsAndOnlyFromASet`, `TestAListOfRecoveryTakesNoCodeFromSomebodyWhoseAppWasTakenOff`) |
| no factor of their own, `second_factor`, `totp` listed | as after a password: half way, nothing `available`, `enrol: ["totp"]`; `Vouch.Enrol` on a link's attempt is refused once `totp` is not listed (`TestEnrolIsAnsweredOnlyWhereTotpIsListed`) |
| anything else | **the dead end**: `satisfied: ["link"]` with the holder and the tenant, and no `ok`, no continuation, nothing `available`, no `enrol`; no attempt is written. `Vouch.Redeem` answers it as what it is and not as a dead link, so a door tells the two apart (`TestUnsetIsTheDeadEndForSomebodyWithAnApp`, `TestTheDeadEndWritesNoContinuationRow`) |

A kind that is not listed is not taken at a step: answered as a kind they do
not have, the attempt spent and the comparison's cost burned, nothing counted
and nothing struck; and the list is read at that step
(`TestAKindNotListedSentAnywayCostsTheAttemptAndBurns`). Everything else of a
step is as it was, a wrong code counted on the factor's own row
(`TestAWrongCodeAfterARecoveryLinkIsCountedAsItWas`). An attempt a password
began is not read by the list (`TestAPasswordsAttemptIsAsItWasUnderAnyList`),
and an invitation is not a recovery
(`TestAnInvitationIsAsItWasUnderAnyList`). The shell says the dead end as
what it is (`TestAShellSaysARecoveryLinkHeldAndNothingFinishesIt`).

**Written** where the tenant's other settings are, kept as written
(`TestATenantsRecoveryLinkIsWrittenAndReadBack`, `TestAFileSaysWhatFinishesARecoveryLink`).
A word it does not read and a word twice are `InvalidArgument`
(`TestARecoveryLinkListIsRefusedAWordItDoesNotReadAndAWordTwice`); `recovery`
listed where the tenant does not say `recovery_codes` is `FailedPrecondition`,
on the settings as the write leaves them, so `recovery_codes` turned off under
a list that names it is refused too
(`TestRecoveryInTheListNeedsRecoveryCodesWhicheverIsWrittenLast`). Not
refused: a list in a tenant that does not say `second_factor`, nor `totp` or
`webauthn` where the deployment holds no `vouch.keys`
(`TestARecoveryLinkListIsNotRefusedForWhatNobodyThereHolds`).

**At the account page**, `POST /redeem` draws what roster answered
(`TestTheRecoveryPageDrawsWhatRosterAnswered`): `ok` is the new password,
shown once; an authenticator app's code or a recovery code offered is a second
page, a form each, in roster's order, posting to `POST /redeem/second` with the
continuation in the form -- spendable only by that front door's key, once, for
a few minutes -- and a locked one said to be locked and until when; security
keys alone, or the dead end, is *not recovered by mail*, since a key is asked
for by a script and the page runs none. Somebody with no factor yet, where
`totp` is listed, is handed the password and told the sign-in it begins sets
the app up: roster answered that a set-up is what is left, and that password
is no way in on its own there, which is the reason an invitation is not held.
`POST /redeem/second` is the password where roster answers `ok`, and one page,
`401`, for everything else: the proof was not right or the attempt ran out,
nothing changed, the link is used up
(`TestTheSecondProofOfARecoveryFinishesItOrUsesTheLinkUp`,
`TestTheSecondPageEscapesWhatItIsGivenAndSaysWhatIsLocked`). It is counted,
guarded and listed as `POST /redeem` is.

Not built: a security key at the account page's recovery; a set-up inside it;
the same list for a password, which `second_factor` and `recovery_codes` say
as they did; and the Login App, which offers no recovery.

### A domain's people, through their domain's connection only

A person of the company who arrives through its directory and has also
connected another provider's account -- GitHub, say -- would go on signing in
by that account after the directory had shut them out. A tenant that says
`config.routed_only` ends that, and it is off unless said.

**Who it holds.** A **domain's person** is somebody with an address somebody
proved (`Email.date_verified`) at a mail domain of the tenant whose `provider`
names a connection; **their connections** are the ones the mail domains of
their proved addresses name -- two, for somebody proved at two domains routed
to two. Everybody else is an outsider, an entered contractor at an address
elsewhere among them, and signs in as before. It is asked in one place
(`vouch.Routed`), off the tenant a sign-in already holds, so a tenant that has
not said it pays nothing.

**What it does to a domain's person:**

| | |
| --- | --- |
| a sign-in through another connection | refused by `VouchService.Accept`, `FailedPrecondition`, *claim.provider: people with an address at … sign in here through … only*; both front doors answer `403` with that sentence |
| a password, a recovery link | what `config.password: false` does to everybody, done to them -- the right password is answered as a wrong one and counted as one, a recovery link redeemed is a dead one -- asked only once the secret has held, so the forms tell nobody who is a domain's person. A password is still written for them. Typed by **address**, the forms ask first, below |
| an account at another connection | not written for them, by them (*connect*), by a front door's first link, or by an administrator: `FailedPrecondition` |
| an address at a routed domain | proved by its connection's word alone: another provider's `verified` neither writes nor stamps it, and a mailbox link does not prove it |
| stepping out | their own erase of such an address is refused, an administrator's is not; an account at another connection or a password is no way in left to them, so their last account at their own connection is not unlinked |

**And the front doors ask first.** An arrival whose verified address is at a
routed domain that names another connection has an address that counts for
nothing here: it matches no invitation, enrols nobody and is not attested.
Somebody nobody has linked is answered `403`, *people with an address at …
sign in here through … only*; somebody linked goes on to `Accept`, which
decides. So an entered `alice@contoso.example` arriving through GitHub with
that address verified is neither linked nor proved there, and nothing is left
behind.

**And a personal account at the domain's own connection is refused too.** At
Google, the connection a domain routes to carries both the account the
organisation keeps and a personal account somebody made at an address of the
domain, and roster cannot tell them apart: both say `google`, so `Accept` signs
either in. A token from Google with no `hd` is a personal account (§ *Putting
people in, and letting them arrive*); verified at a domain that routes to the
connection it arrived through, in a tenant that says the setting, it matches no
invitation, enrols nobody, is not attested and is answered `403`, *people with
an address at … sign in here through … with the Google account their
organisation keeps, and this one is a personal account* -- whether or not it is
linked already, so somebody shut out of the organisation's Google does not go
on signing in by a personal one. It is asked before anybody linked is looked
for, and costs a read for a personal Google account and nobody else. Outside
the setting, a personal account already linked signs in as before.

**And so do the forms, for an address.** An address at a routed domain signs
nobody in by a secret, whoever holds it: proved, its holder is a domain's
person; unproved, it names nobody. So where somebody types one, the form says
where that domain's people sign in instead of checking a password -- an answer
about the domain, the same for every address at it, for the right password, a
wrong one and an address nobody holds. It is asked before anybody is looked for
(`FrontService.WhereFrom`, one read of a mail domain), only of a tenant that
says the setting, and nothing is counted against anybody's lockout, since
nobody was tried. Both front doors read the setting where they resolve the
name a browser arrived at, beside it, and keep it as long as they keep that
name: **a change of the setting is the forms' within a minute.**

- both front doors' forms -- the Login App's and the account app's -- answer
  `403` `{said, connection}`, and the page shows the sentence with that
  connection's sign-in under it;
- the account app's recovery form mails nothing and answers `403` with the
  sentence;
- the user console's form is refused `FailedPrecondition`, *address: people
  with an address at … sign in here through … only* (or *alias:*, for a page
  that sends the address as an alias), and the page says it.

Somebody who types an alias, or an address at a domain that names no
connection, is answered as before: the password is checked, and a domain's
person's is a wrong one.

**What turning it on does not do.**

- It ends nothing that has begun. It is asked at a sign-in, and a session at a
  front door runs to its end, and a delegation handed to an app up to a day
  (`delegation.life`). `HolderService/Invalidate` ends one person's at once;
  there is no tenant-wide one.
- It stops no key and no token somebody made: neither is a sign-in, and a token
  carries no door.
- It erases nothing. The accounts at other providers a domain's people already
  connected stay as rows and stop signing them in. To find them today, list the
  tenant's accounts (`roster identity list` with a `tenant_id` filter, which has
  no provider filter) and read the people they belong to; the admin console
  shows each person's on their page (`HolderService/SignsIn`).
- Somebody whose address at a routed domain was proved some other way before --
  a mailbox link, another provider's word -- and who has no account at its
  connection, signs in nowhere until an administrator erases that address or
  links them at the connection.
- The connection a directory provisions through (`Connection.provisions`)
  should be the one its domain names. `HolderService/Provision` writes the
  address it is given **unproved**, and it is proved at the person's first
  sign-in by the provisioning connection's word; where that is not the
  domain's connection, the word is refused, the address stays unproved, and
  the person is no domain's person and is not held by the setting.
- **The way back when the directory is down** is the box: `roster --as admin
  tenant update`, which asks no rule, turns the setting off. A password reset
  does not help, since the password is refused to a domain's person, and a
  tenant's own administrators, if they are of the domain, are shut out with
  everybody else.

### The user console, through the front door

A tenant with no passwords had a user console with no form and, until #62, no
door either. The page cannot send a browser to a directory and finish the round
trip itself: finishing it is being the relying party, and `connection.proto`
decided roster is not. So the front door stays the relying party, and what was
added is one hop at the end.

```mermaid
sequenceDiagram
  participant B as browser
  participant C as user console
  participant F as account app
  participant E as Entra
  participant R as roster

  B->>C: contoso.example
  C->>R: AuthService.Offers
  R-->>C: {password: false, providers: [entra], front_door}
  B->>F: /login?connection=entra&next=https://contoso.example
  Note over F: next is an https origin this tenant answers at, or 400, before anything else
  F->>E: the flow it runs
  E-->>F: (provider, subject)
  F->>R: Vouch.Accept {claim, methods, at: contoso.example}
  R-->>F: {token, link}
  F-->>B: 302 https://contoso.example/callback?link=rl_…
  B->>C: /callback?link=rl_…
  C->>R: AuthService.SignIn {link}
  R-->>C: set-cookie
```

Three things decide the shape, and each is written beside the thing it decides:

| | |
| --- | --- |
| the tenant says where its front door is | `TenantConfig.front_door`. `Offers` hands it to the page, and `Accept` refuses to mint a link for a tenant that has not said -- so it is a fact roster acts on and not a screen setting |
| the link is bound to **where**, not to whom | `Link.at`. A recovery link is spent by the caller that minted it; this one is spent by a browser at roster's own door, so what binds it is the name -- the one `cmd.Hosted` resolves the tenant from -- and a link for one of a tenant's names is refused at another |
| the grant is `Accept`'s | `VouchAcceptRequest.at`, and not a field on `Vouch.Link`: the recovery grant ends in a delegation no wider than the app, and this ends in the person's own session |

What roster never does on this road is check anybody's token. The front door
checks, `Accept` believes it as it always has, and the user console checks a link
roster minted -- which is D19's question answered the same way twice.

**What it costs.** A front door has to be deployed for this tenant, and the tenant
has to write its origin down; two hops and two origins where a password is one;
and a key that may `Accept` may now hand anybody in the tenant their own console,
where before it could act as them within its methods. `VouchAcceptRequest.at` says
why that is the same trust reaching one door further, and what bounds it.

`cmd/usersignin_test.go` walks the whole of it against roster, and
`account/account_test.go` the account app's half.

## A second factor, and whose it is

roster holds it and checks it; the app with the browser decides when to ask.

The secret is a `Credential` row beside the password, verified here for the reason
the password is -- a secret that leaves the store puts the comparison, the counter
and the lockout in two places. Replay is the same: a TOTP step that has been spent
must not work twice, and the row is where that is recorded.

What roster does not decide is whether one was required, whether this browser is
remembered, or what order the prompts come in. The Login App's one decision is that
**Hydra is told nobody** until the second form is answered -- accepting after the
first would hand a product a token for somebody who proved half of what the
deployment asked for, which is worse than having no second factor, because the
operator believes they have one. `scripts/hydra.sh` walks it with an authenticator
in hand.

What the app does **not** have to keep is who passed the first step. `Vouch`
answers with an opaque `continuation` -- short-lived, single-use, resolvable only by
the caller it was issued to -- and the app hands it back with the second secret. So
the two forms are the app's and the fact that both were the same person is
roster's. Beside it come the two things needed to draw the second form: what is
`satisfied` so far, by kind, and what is `available` to this person, each a kind, a
name and a lockout. What does not come is how many steps there are, which method to offer, or
what to call them. The answer that finishes it, `ok`, says what was `satisfied`
too, and nothing of what is available: the Login App tells the issuer, as `amr`
(§ *Asked again*).

## Signing in by address, and where the tenant comes from

Most forms collect an email, and `Email` is unique **per holder** -- so that a
consultant can be one person in two tenants under one address -- which means one
address can name two people. What closes that is not a change to `Email`'s rule but
a second fact: a tenant is the same service under a different operator's own
domain, so the name the browser arrived at says which operator.

```mermaid
sequenceDiagram
  participant F as front door
  participant R as roster

  F->>R: FrontService/WhoseHost "contoso.example.com"
  R-->>F: contoso
  F->>R: Vouch.Verify {tenant: contoso, address: …}
```

Within one tenant an address is unique, so there is one row to find. There is no
form of this that takes an address **alone**: a lookup that could be made without
naming a tenant is one a front door that forgot to think about which one compiles a
wrong answer for -- which is the same reason the tenant is in `Identity`'s key
rather than checked afterwards.

`FrontService/WhoseAddress` takes an address alone, and is not this. It signs
nobody in: it answers a deployment's key, and nobody of a tenant, every tenant
the address is on somebody's row in, for a list somebody then picks a tenant
from -- and the sign-in that follows names the tenant picked, as every sign-in
does. What it answers is no evidence of who anybody is: whether an address is
proved there is each tenant's own word (`front.proto`, `FrontAddressee`).

### And only an address somebody has checked

The row has to carry `date_verified`, or it names nobody. Which is the rule #42
settled about a hostname, said about an address: **a name that resolves somebody may
only be taken by proof.**

It was not read here, and what that cost is worth being exact about, because it is
not the obvious thing. Anybody may add an address to **their own** row -- that is
`mayReach` passing for the caller's own row, and it has to. So somebody could write
an address they do not own onto themselves, and the lookup above resolved them.
Nothing was taken: a recovery link asked for at that address is mailed to that
mailbox, so whoever reads it is signed in as the **squatter**, which costs the
squatter. What it cost the rightful holder is that an address is one person's within
a tenant -- so `Email.Add` answered *somebody has it*, and there was no row for them
to prove and no road to their own address at all.

So two things hold together, and either alone is worse than neither:

| | |
| --- | --- |
| the lookup reads the stamp | an unproved row resolves nobody |
| a proof takes an unproved address | `EmailClaimRequest.holder` — so a squat blocks nobody either |

A claim is a link minted for the address on somebody else's unproved row, naming
whose claim it is. roster does not deliver it, as it does not deliver any of them:
the front door reads the address off the row and mails the token there, so **whoever
reads that mailbox** is who ends up holding the address. Spending it erases the row
that held the address and writes it on the claimant, proved, in one transaction.

**A proved address does not move**, which is where this and #42 differ on purpose. A
DNS name's incumbent cannot be relied on to let go — a domain changes hands and the
old holder is gone — while an address lives inside one tenant whose operator can
erase a row. Letting a proved one move on a second proof would turn one compromised
mailbox into an account somebody else holds.

What it costs a deployment: somebody whose only address came from a directory that
sent no `email_verified` can neither sign in by it nor ask for a recovery link at
it. Which is the honest answer — roster has nobody's word that the mailbox is theirs
— and the road out is the one that was always there. See
[usage/ways-in.md](usage/ways-in.md) § *An account somewhere else — an identity*.

## A person who uses two operators' services

They have two accounts, and that is the whole answer. `Identity` is unique on
`(tenant, provider, subject)`: the same Google account signs up to contoso's
service and to beta's, and those are two Holders with two histories and two sets of
permissions. Nothing here relates them, and nothing should -- a row that spanned
tenants would have no owner, no answer to who may erase it, and no tenant whose
trail it belongs to.

What a service above many tenants may ask is where somebody is:
`FrontService/WhoseAddress` answers a deployment's key each tenant an address is
on a person's row in, and the holder there (#707). It is a read and no row, so
nothing relates the two holders afterwards, and it is no lookup a sign-in is
answered by: a front door still learns its tenant from the name the browser
arrived at, and answering a sign-in for the wrong tenant stays what a lookup
with no tenant is refused for.

Within one tenant, the opposite is on purpose: `Identity` is one-to-many, so the
same human arriving through Entra on Monday and GitHub on Saturday lands on one
Holder with one history.

### What a front door needs

**Which tenant it is**, and a credential the wall can narrow. There are two
shapes and the difference is which of those two the deployment gets from where.

**Self-hosted** -- a roster user running a front door for their own tenant --
holds **one `rt_`**. It resolves to a holder inside that tenant, and the wall
narrows every call with no discipline asked of the app. That is the account
app's shape (`account.tenant_keys`); the Login App has only the other one, and
refuses an `rt_` at start (`cli/login.go`).

**Roster-hosted** -- one instance a roster operator runs for many tenants --
holds **one `rk_`** and declares a name on every call. This page refused that for
a while, and the refusal was right about the thing it named: an `rk_` resolves to
a frame with no tenant and the policy hands it `frame.Everything`, so what kept
contoso's request out of fabrikam's rows would be the app's own code.

It is **answered** rather than waived. A tenant nominates a holder for the app's
key -- a `Nomination` -- and a request that says which name it arrived at is
answered as that holder:

```
authorization: Bearer rk_…          who is calling
roster-at: contoso.example.com      which name this call is about
```

roster resolves the name to its tenant, and the key to the holder that tenant
nominated **for the control-plane holder this key hangs off**, and the frame is
**that holder's**: their bindings, their tenant, and
`grpcx.Limit` counting against them rather than against nothing. A name nothing
claims, or one whose tenant nominated nobody, is refused rather than answered as
the key -- which would hand back the wide frame the caller was narrowing.

It is less on one axis and not on the other. The key already saw every tenant,
so narrowing takes tenants away -- but the frame becomes the nominated holder's
bindings, which are not the key's methods and may be wider. So a nomination is a
way to act as that holder, held by whoever holds the key: it is found by the key
(a key nobody nominated is refused), and writing one is held to the rule a way
into an account is -- nobody nominates a holder wider than themselves. Either that
tenant's administrator or a roster operator may write one. The deployment writes
its own front doors': `roster login provision` and a start in every tenant with a
name, and the write that gives a tenant its first name in that tenant, whoever
writes it (#706) -- so a tenant made and named while the Login App runs is
signed in at with nothing restarted, its nomination included. `server/keys/at.go` is
the mechanism, `proto/app/nomination.proto` the row and why it is not a field on
`Host`.

**And the key's own method list is not carried through.** `keys.At` answers as the
nominated holder with `frame.Whole()`, so what bounds a call inside a flow is that
holder's role -- which is why `roster login provision` writes two different lists:
the key may make only the calls that name no tenant -- *whose* name a flow named,
and the stream of every tenant's sign-outs -- and everything a flow does is the
role's. A key as wide as the role would be one that could do
all of it without naming a tenant, which is the frame this exists to take away.

`roster key add --tenant contoso --holder account --allow …` mints an `rt_`;
`roster account provision` mints one deployment key and, in every tenant with a
name, the holder it is answered as there with the role beside it; and
`cmd/accountkey_test.go` is that fact per call.

The tenant an app names is always the app's **assertion** -- roster never sees the
browser -- and the key is the only thing that assertion is held against.

### What its key has to be allowed

This is what a front door calls, in general. A **self-hosted** one holds it all on
its one `rt_` -- the holder's bindings narrowed by the key's own methods. A
**roster-hosted** one splits it: the key holds only what it calls without naming
a tenant -- for the Login App, `WhoseHost` before a flow's tenant is known, and
the one `SyncService/Watch` stream that hears every tenant -- and the rest is the
role of the holder each tenant nominated. `cli.LoginResolving` and
`cli.LoginMethods` are the Login App's two lists exactly, and each is what it
calls there and no more: what the tenant a name resolved to is called
(`TenantService/Get`) is read as that tenant's nominee and is the role's, so the
key reads no tenant's row as itself; the role holds `Verify` for one call, a
code of somebody already signed in asked by itself, since every sign-in checks
its secret with `Delegate`; and not `Watch`, which is the key's
(`TestTheProvisionedKeyIsNarrowerThanTheRole`,
`TestTheLoginAppsKeyReadsATenantAsWhoThatTenantNominated`). A Login App told
which tenants it serves is the exception, and the next section is it: its key
holds nothing, and the role holds `WhoseHost` and `Watch` as well.

| | |
| --- | --- |
| `/roster.VouchService/Verify` | checking a password, or a code, with nothing handed back to act with: the Login App's role holds it for a code asked by itself of somebody already signed in |
| `/roster.VouchService/Delegate` | checking one **and** getting a credential to act for that person. A separate grant on purpose: an app that only signs people in never needs it |
| `/roster.VouchService/Accept` | a front door that verified a provider's token, exchanging the claim for a delegation |
| `/roster.DelegationService/Revoke` | ending one when somebody signs out |
| `/roster.FrontService/WhoseHost` | which tenant serves the name a browser arrived at |
| `/roster.FrontService/WhereFrom` | where the people at an address authenticate |
| `/roster.MeService/Get` | somebody's own record, through a delegation |
| `/roster.HolderService/Get` | who somebody still is -- a name for a screen, and the periodic recheck that ends a session after somebody leaves |
| `/roster.HolderService/Reaches` | the Login App's own grants for a holder when [client admission](#who-may-sign-in-to-a-hydra-client) requires a permission |
| `/roster.SyncService/Watch` | one stream, held open, that says when somebody's sessions stopped being good, so the recheck above is a fallback rather than the mechanism |
| `/payday.TokenService/Introspect` | only if the app takes API tokens, or asks about a delegation it was given |

Not `CredentialService/Set` -- changing a password belongs to whatever account
portal owns the person -- and no `Holder` writes, since a product does not own the
people it serves. Nor `HolderService/Add`, which only `enrol: enrolling` or
`enrol: domains` adds -- to the role `roster login provision` binds to the Login
App's holder in each tenant, never to its key -- which is what makes it a
deliberate extra rather than a default. The login role always includes
`HolderService/Fill` for one-time initialization of empty profile fields.
It also includes `FrontService/WhereFrom` to read each tenant's enrolment
decision (`config.enrol`).

### A door for some tenants only

A deployment can keep roster, its Login App and its Hydra on its own network for
its tenant of employees, and put **a second Login App and a second Hydra on the
internet for a tenant of outsiders alone** -- so that a break-in of what is
outside reaches that tenant and nothing of the others. The second door is an
app installed in that one tenant, with a key of its own, told which tenants it
serves:

```sh
# The role's list, one method a line: what a flow calls, and the two calls
# such a door makes as its nominee rather than as its key.
roster login methods --tenants

# In `guests` only: the holder `outside`, the role `outside-app` holding that
# list, the binding, and the nomination of the control-plane holder `outside`.
roster --as admin app install --tenant guests \
  --allow "$(roster login methods --tenants | paste -sd, -)" outside

# Its key, on that control-plane holder, holding nothing of its own. Printed
# once; it is the door's `login.deployment_key`.
roster --as admin control key add --narrowed outside
```

```yaml
login:
  tenants: [guests]                 # serve these, ask about no other
  deployment_key: ${file:/run/outside/key}
  hydra: { admin: http://hydra-outside:4445 }
  base: https://login.guests.example
  enrol: expected
  seal: ["${env:LOGIN_SEAL}"]
```

`login.tenants` empty, the default, is every other door's: which tenant claims
a name (`FrontService/WhoseHost`) and the stream of sign-outs
(`SyncService/Watch`) are asked as the key, of no tenant, and the door serves
every tenant that nominated it. **Said**, each of the two is asked as the
nominee in each tenant it names (`roster-at: @guests`): which tenant claims a
name is asked of each in the order given, and the first that claims it is the
flow's -- a name is one tenant's, and roster answers a caller held by a tenant
about that tenant's names alone, another tenant's as a name nobody claims -- and
there is one stream a tenant. A flow whose redirect's host none of them claims
is refused as a name nobody claims is, and **no call goes out naming no
tenant**: what cannot say whose it is -- a session whose tenant could not be
read -- is not sent, and its delegation is left to its own lifetime
(`TestADoorToldItsTenantsAsksAboutNoOther`,
`TestADoorForOneTenantIsInstalledAsTheManualSays`, which runs the commands
above). A tenant added to the list is heard from the next start.

`roster login methods` prints what `roster login provision` gives its role,
`--tenants` that and the two besides; both read `login.enrol` as provision does,
so under `enrolling` or `domains` the list carries `HolderService/Add` --
`ROSTER_LOGIN_ENROL=domains roster login methods --tenants` where the box's own
file says otherwise.

With `login.admission`, add `--tenant-id` and the tenant UUID to every
`roster login methods` invocation, including those with `--tenants`.
Only tenants with client permissions configured need
`/roster.HolderService/Reaches`. For this installation,
[bind the sign-in roles](operating.md#granting-and-withdrawing-client-access)
under the app `@guests/outside`.

**Such a door holds the role it was installed with.** `roster login provision`
rewrites the inside door's role at every start; `roster app install` leaves a
role that is there as the tenant has it. So where a release's `roster login
methods --tenants` lists more than the one the door was installed with did, the
role is widened by hand -- for the releases that added `VouchService/Verify`, a
code asked by itself of somebody already signed in (§ *Asked again*), and
`VouchService/Enrol`, an authenticator app set up in a sign-in where the tenant
asks for a second factor (§ *A tenant that asks for a second factor*;
`TestADoorForOneTenantIsInstalledAsTheManualSays` installs a door with the
list before them and runs this):

```sh
roster --as admin role widen @guests/outside-app '{"methods":["/roster.VouchService/Verify","/roster.VouchService/Enrol"]}'
```

Until it is, nobody is stuck on `Verify`: `POST /again` is refused there as not
allowed, answers 403 and says so in the log, and the page draws the ordinary
sign-in under *a code by itself is not taken here*
(`TestADoorWhoseRoleDoesNotHoldVerifyTakesNoCodeByItself`). Without `Enrol`,
`POST /session/enrol` is refused the same way and says so in the log, and the
page says a second factor is required and none can be offered here: somebody
of a tenant that asks for one, and who has none, does not sign in at that door
until the role is widened (`TestADoorWhoseRoleDoesNotHoldEnrolSetsNothingUp`).

**What it must not do.** Run `roster login provision`: that mints the key named
`login-app` on the holder `login-app` again -- the inside door's, rotated away --
and nominates the door it is given in every tenant with a name. And be called
`login`: its role would be called `login-app`, which is the inside door's role in
every tenant.

**Three things the outside asks of the deployment.**

- **One replica, or routed sticky.** A round trip to a provider is held in the
  process that began it, and the callback that lands on another replica finds
  nothing and is refused. `login.seal` is the only thing two replicas share.
- **roster's data plane is opened to it by the network.** The door reaches
  roster over TLS or in the clear (`login.insecure`) and presents no client
  certificate, so what stands between the internet and roster's gRPC port is a
  rule that lets this door's address reach it and nothing else.
- **Two issuers, one roster.** `sub` is the `Holder.id` whichever Hydra signs
  it, so a relying party that trusts both keys a person by issuer and subject
  together, never by `sub` alone. And each Hydra's clients have identifiers of
  their own: a group is shown to a client by its identifier alone
  (`GroupExposure`), with no issuer, so the two must not share one.

The account app has no such setting yet: put outside, it asks which tenant
claims a name as its deployment key, about every tenant's names -- or, holding
one tenant's own key (`account.tenant_keys`), about that tenant's alone -- and
holds that tenant's `account.Calls`, which issue passwords and mint recovery
links and keys for whoever it signs in.

## Asking roster as the person who just signed in

Every screen that shows somebody their own record needs it -- my identities, my
addresses, sign me out everywhere -- and the two obvious ways are both wrong: the
app's own key belongs to the deployment and sees every tenant it serves, and the
app filtering rows in its own code is the thing that leaks by being forgotten.

So `Vouch.Delegate` is `Verify` and one more thing: on a yes it answers with a
short-lived credential for the person it just proved.

```mermaid
sequenceDiagram
  participant A as app
  participant R as roster

  Note over A,R: POST /session {alias, password}
  A->>R: Vouch.Delegate
  R-->>A: {verified: {ok, holder, tenant}, token, date_expired}

  Note over A,R: later, drawing a page
  A->>R: MeService/Get<br/>authorization: Bearer rk_… (who is calling)<br/>roster-as: rd_… (who the call is about)
```

**It is not a bearer credential on its own.** A delegation says who a call is
*about* while the caller goes on saying who they are, and both are on the request --
which is what makes *bound to the caller it was issued to* a rule rather than a
sentence. One that leaks is worth nothing without the key it was minted for. What it
can do is the intersection: never wider than the person, and never wider than the
methods it was minted with. Signing out revokes it (`Delegation.Revoke`) rather than
leaving a live credential until its clock runs out.

`examples/sso` is the whole of it working, and it is honest about what it does not
reach: a sign-in through a provider never calls `Vouch`, so there is nothing for a
delegation to ride back on, and the page says so rather than falling back to the
app's own credential. `delegation.proto` is the why.

## Where an app's rows live

A caller has to be a row, because roster answers nothing anonymously -- and the
row says nothing about whether a person or a program is behind it. What decides
where an app's rows go is **who runs the instance and how many tenants it
serves**, and [apps.md](apps.md) is that question in full. In short:

**Its identity is a `Holder` in each tenant it acts in.** That is the row a
tenant's trail names, the one whose bindings the tenant administrator decides,
and the one the wall narrows every read and write to. A self-hosted front door
reaches it with an `rt_` on that holder; a roster-hosted one with its `rk_`,
narrowed per request to the holder the tenant nominated for it.

**The control plane holds what a tenant cannot.** A deployment key has to hang
off a control-plane row, because it is answered across tenants when it is not
narrowed -- so a roster-hosted app has one row there, owning its key, and that
row is never who a narrowed call is answered as. The control plane's other rows
are the roster operators themselves. What an unnarrowed `rk_` may do is exactly
its `methods`: two calls for the Login App, none for an app minted
`--narrowed`, and for a job whose work really is every tenant's -- reading the
trail -- whatever that work names.

So the question to ask of a new app is not which plane is for machines. It is
who runs it and for how many tenants. [usage/ways-in.md](usage/ways-in.md) is what
to type for each.

## See also

- [`server/vouch`](../server/vouch) -- the package comment is the detail
- [relying-party.md](relying-party.md) -- the two shapes an app in front takes,
  with a runnable example of each
- [`examples/sso`](../examples/sso) -- a relying party that signs somebody in with
  Google, Entra or GitHub and finds out who they are here
- [position.md](position.md) § "Second factors" -- why holding one is roster's and
  asking for it is not
- payday's [guide/signing-in.md](https://github.com/lesomnus/payday/blob/main/docs/guide/signing-in.md)
  -- how to put one of these in front of any payday app
