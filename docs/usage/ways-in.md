# Ways in

Creating somebody writes **no credential**. This page is the ones you can write
for them, what each is, and who checks it.

## The rule that decides which is which

> roster stores facts and verifies claims about them. It never issues anything a
> third party verifies.

Ask **who checks this?** If only roster can — a password, a TOTP code, a key
somebody introspects here — it is roster's to hold. If somebody else has to be
able to check it without asking — a signed token, a session cookie for another
app's browser — it is not roster's to make, and the answer is Hydra or the app's
own session. [position.md](../position.md#the-line-in-one-sentence) is the line
applied, and says what the apps roster ships in front of itself may make.

So there is no "roster login token". What roster answers is *yes, that was
them*, and what an app does with the answer is the app's.

## At a glance

| | what it is | who presents it | where it is checked |
| --- | --- | --- | --- |
| a **password** | an argon2id verifier on a `Credential` row | a person, to your front door | `VouchService.Verify`, here |
| **`rk_`** deployment key | a control-plane row; presents **as itself**, or -- naming a tenant with `roster-at` -- as the holder that tenant nominated for it | an app you run across tenants | the auth interceptor, every request |
| **`rt_`** tenant key | a data-plane row; **resolves to its holder**, and is for roster or for one app | a customer's script, or their app | the same interceptor, for one of roster's; `Introspect`, by the app it is for and nobody else, for an app's |
| **`rd_`** delegation | short-lived, bound to the key it was issued to: minutes at a sign-in, `delegation.life` at most, a day unless said, when somebody hands one to an app | an app, *beside* its own key | the same interceptor |
| an **identity** | `(tenant, provider, subject)` — an account somewhere else | nobody; it is a fact, not a secret | whoever verified the provider |
| a **second factor** | TOTP seed, or a WebAuthn credential | a person, after the first factor | `VouchService.Verify` |
| an **invitation** | a `Link` row (`invite`), its hash; for somebody with no way in yet | whoever was handed it, at the tenant's front door | `VouchService.Redeem`, by a caller of their tenant |
| a **badge** and a PIN | a `Badge` row: what the card says, and the PIN's hash sealed under `vouch.keys` | a person, at an app's station; no way into roster | `BadgeService.Verify`, asked by the station's holder |

## A password

For a person at a browser. Two ways to write one:

```sh
roster --as admin vouch reset @newco/alice                        # generated here, printed once
printf '%s' "${PW}" | roster --as admin vouch set --password-stdin @newco/alice
```

`reset` generates thirty-two random bytes, because a secret the caller chose is
a secret the caller knows. `set` writes one somebody else chose — never as an
argument, since an argument is in the shell history and in the process list.

Neither can tell you what a password *was*: what is stored is a hash.

An account that wrong answers closed opens again by itself, and sooner if you
say so. The count is the account's, whoever typed the answers and from
wherever; a front door on the internet also counts the tries of each address,
where its deployment says how to read one (`limit.address`,
[operating.md](../operating.md), *A front door on the internet*):

```sh
roster --as admin vouch unlock @newco/alice
```

The same three acts are on the admin console, on a person's own panel. Nothing is only
in one of them.

### If the one locked out is the operator

The operator `roster init` made lives on the **control plane**, a different
database from the people above, so the same three are under `roster control`:

```sh
roster --as admin control vouch reset @admin                      # generated here, printed once
roster --as admin control vouch unlock @admin
```

This is the way back for a deployment with **one** operator who has lost the
password `init` printed: every other door that writes a password needs a
credential, and theirs is the one gone. Use `reset` rather than `set` for it:
`reset` also signs out everything the old password opened, because a recovery
that leaves the old sessions alive is not one. `roster control vouch set` is
there too, and changes the password only.

The person is looked up and never created, so a typo is refused rather than
becoming a second operator. A second operator is the admin console's
*issue a password*, or `roster issue password`.

### If a deployment names a leaked-password corpus

```yaml
vouch:
  breached: /var/lib/roster/pwned-sha1.txt
```

Then every door refuses a password somebody has already lost, including these
commands and including a reset — which is a fact about the secret rather than
about the door it came through. The file is SHA-1, uppercase hex, one per line,
**sorted**; roster checks the order at startup, because an unsorted file answers
*no* to things that are in it.

### Using it

Your front door — a login app, an account portal, a product's session
endpoint — asks roster:

```
VouchService.Verify { who: {tenant: {alias: "newco"}, alias: "alice"}, secret: … }
  → { ok: true, holder: …, tenant: … }
```

and then mints whatever **it** uses for a session. roster does not mint that,
which is the rule at the top of this page.

The tenant and the alias are what somebody typed into a form, and roster folds
them to small letters before it looks: `Alice` at `Newco` is `alice` at
`newco`, as `Alice@Newco.Example` has always been `alice@newco.example`. It is
the same at `Delegate`, at a mailed link, and at roster's own sign-in. Nowhere
else: a reference in any other call is exact.

If your front door would rather be handed something it can call roster with,
`VouchService.Delegate` is `Verify` plus an `rd_` — see § a delegation.

## A deployment key — `rk_`

For an app **you** run -- you being a roster operator -- that has to reach more
than one tenant, or that a tenant cannot be asked to hold a key for: the Login
App, a product you host for your customers, a job that reads the trail. The key
hangs off a row of the control plane, which is why the command says `control`:
it writes to the other database.

It answers two ways. **Unnarrowed**, as itself, across every tenant, allowed
exactly its `--allow` -- the job reading the trail, or the Login App asking which
tenant a name is before it knows whose flow a challenge is. **Narrowed**, with `roster-at: <a name
a tenant answers at>`, as the holder that tenant nominated for this key, with
that holder's bindings: everything a product does for one of your customers.
[apps.md](../apps.md) is which of those an app needs, and the shapes it can take.

A key narrowed to a tenant needs that tenant to have nominated somebody for it,
which `roster app install --tenant T --allow … NAME` does: the holder, its role,
the binding and the nomination, once -- and with `--serves`, the app's first
role at itself and roster's verbs for it ([apps.md](../apps.md#installing-one-roster-app-install)).

Something a **tenant** runs -- their CI, their sync job, their own copy of an app
-- is a holder in their tenant with an `rt_` ([below](#a-tenant-key--rt_)).

```sh
roster --as admin control key add --allow '/roster.VouchService/Verify,/roster.MeService/Get' loft
```

```
rk_rCHP-AyXhX7cbNIjgLLL8udW6hOchSQKHzRkcpMWWwc
key 01a03322-… for @loft, allowing 2 method(s). This is the only time it is shown.
```

Printed to **stdout** and the sentence to stderr, so `$(roster control key add …)`
is the key and nothing else. Shown once; what is stored is a hash.

Naming a holder **creates** it. A caller of your own is not a row anybody sets
up on purpose before they need it, and the control plane has one tenant so an
alias names one of them.

`--allow` is required in both directions: everything hands out more than anybody
asked for, and nothing mints a key that silently does not work. The one key with
nothing on it that works is said so:

```sh
roster --as admin control key add --narrowed levyan
```

It is refused as itself and answered as whoever each tenant nominated -- the key
for a product that always knows which tenant a request is about, so a request
that forgets `roster-at` is refused rather than run across all of them.

Write it however reads best — the flag repeats, and each occurrence may itself
be a comma-separated list:

```sh
roster --as admin control key add \
  --allow /roster.VouchService/Verify \
  --allow /roster.MeService/Get \
  loft
```

Flags come before the name, as everywhere in this CLI.

**A deployment key is not walled by tenant when it is not narrowed.** It is the
widest credential this deployment issues. Some methods are wider than they look and the command says so
when you grant one:

```
NOTE: `/roster.AuditService/List` reaches the audit trail, which holds the contents of every
write in this deployment, in every tenant, for as long as the retention policy
keeps them. A deployment's key is not walled by tenant. Grant it only to
something that has to read other customers' history.
```

`--expires 720h` bounds one. Empty is forever, which is what an unattended app wants.

**At the control listener it is whose it is.** A key's list names methods and no
plane, and `control.addr` answers the same services over other rows: there
`HolderService` is the people who run this deployment, and `ApiKeyService` the
keys of the apps they run. So there a key calls what its **holder** was bound on
the control plane, of what its own list names -- and the holder that
`roster control key add` made for `loft` above is bound nothing, so a key made
for an app calls nothing there:

```
/roster.HolderService/List: at this listener a key calls what its holder was bound on the control plane, and no role of theirs allows that
```

A key for a job that does manage the deployment's own rows hangs off somebody
who may: an operator -- `roster control key add --allow … admin` names one who
is there, and makes nobody -- or a holder of the control plane bound a role for
the job with `roster control role add` and `roster control binding add`, as an
operator is.

**And it is not the deployment.** A deployment key calls its list in every
tenant, and is held in calling it to what anybody at a port is: it does not take
a tenant's last administrator away, or the deployment's last operator
([permissions.md](permissions.md)), and does not write a row a file declares
([operating.md](../operating.md#declared-rows)). The first is a command's at
the box and an operator's at `admin.addr`; the second is the file's.

## A tenant key — `rt_`

For **one of a customer's people**, or their machine. It resolves to that
holder, so a call made with it is made *as them* — behind the wall, narrowed to
their tenant, and never wider than what they hold.

```sh
roster --as admin key add --tenant newco --holder alice --allow '/roster.HolderService/Get'
```

Naming a holder who is not there is a **refusal**, unlike `roster control key
add`. A customer's people are the customer's, and a command that made one by
mentioning them would write rows into somebody else's tenant by typo.

**It is told what it reaches, which is its tenant's.** A method wider than it
reads is said when the key is minted, as it is of a deployment key, and what
is said is this kind's: the trail a tenant key reads is its own tenant's, where
whoever it is for is allowed the read across the tenant.

```
NOTE: `/roster.AuditService/List` reaches the audit trail of its tenant, which holds the
contents of every write there, of rows long since erased too, for as long as
the retention policy keeps them. It reads it where whoever it is for is allowed
to across the tenant. Grant it only to something that has to read that history.
```

Three other ways to get one, all the same row:

| | |
| --- | --- |
| `ApiKeyService.Issue` on `server.addr` | a customer's own admin, for somebody in their tenant |
| `ApiKeyService.Issue` on `admin.addr` | an operator, from the admin console |
| `ApiKeyService.Issue` with your **own** reference | a person, for themselves — the same verb, and the app or shell is what passes only their reference |

As themselves, from their own terminal, that last one is:

```sh
roster me get                                        # what you are, and your keys
roster me issue-key --name laptop --allow '/roster.MeService/Get'
roster me revoke-key 01a03382-5adb-8788-bf0e-c99210575d01
```

`roster me` is remote only. Every method answers from the caller and a local run
has none — it opens the database instead of calling a server.

**An app password is one of these.** A client that has a password field and
nothing else -- an LDAP client, a mail client -- cannot pass a second factor,
so what goes in that field is a key minted for that app alone, with `Me.Get`
as its only method: enough for `roster ldap serve` to read whose it is, and
nothing else if it leaks. The account page mints one from the app's name
(*mint an app password*); revoking it from the same list ends that one app.
[../ldap.md](../ldap.md) § The bind.

Two rules hold whichever door was used, and they are why this is safe to offer
at all:

- **Nobody mints a key wider than themselves.** The methods on it must be ones
  the minter holds. A key for an app may name none (§ *A key for an app*), and
  then there is nothing for this rule to hold.
- **Nobody mints a key on an account they cannot reach.** A key *is* the person,
  so one written on the administrator's row is a credential for the
  administrator.

The local CLI is outside both, like every local command -- see
[cli.md](cli.md) § "Two modes".

### A key for an app

A key says **the app it is spent at** (`ApiKey.app`, the holder that app is
answered as in the tenant), and none is a key of roster's own -- every key
above. A key for an app names that app's methods, and is held to what its
minter holds **at that app**: somebody who holds `/loft.BookingService/Cancel`
at Loft mints a key for Loft naming it, and is refused the same key for levyan,
or for roster.

```sh
roster --as admin key add --tenant newco --holder alice --app loft --allow '/loft.BookingService/Cancel'
```

**It may allow nothing**, which a key of roster's own may not. Some apps read
only whose a key is and its scope, and keep what the person may do themselves,
as they do for a browser; a method in a key for one of them says nothing anybody
reads. So `--allow` may be left out with `--app`, here and at `roster me
issue-key` and `roster sign-in`, and `methods` left empty at
`ApiKeyService.Issue`:

```sh
roster me issue-key --app loft --name laptop
```

Such a key says who its person is at the app, and the app's own word about it,
and nothing more: `Introspect` answers it with no method and never with every
one, and an app that asks what a key may do refuses it every call
([../apps.md](../apps.md) § *Giving an app's users API tokens*). There is no
method in it to be held to what its minter holds at the app, so somebody who
holds nothing there may have one, as everybody of the tenant may sign in there.
**Whose it is, is held as every key is**: nobody mints one on an account they
cannot reach, and whoever may write a way into an account may mint it one,
whatever they hold at the app ([wide-grants.md](wide-grants.md) § *A person's
verb, across the tenant*). Without an app it is refused, and a delegation that
allows nothing is refused whatever app it is for: a delegation is for acting at
roster.

`ApiKeyService.Issue` takes `app` the same way, on this plane alone: an `rk_`
is the deployment's own and is for no app. So does a person minting their own:
`roster me issue-key --app loft …`, and the account page's form to mint a key,
which takes the app's alias and leaves it empty for one of roster's. The app is somebody of the key's
tenant, and nothing more is asked of it.

**It is no credential at roster.** Presented here -- in `authorization`, or
beside `roster-as` -- a key for an app is refused as a key roster does not have
is, and nothing says whose it is: its methods are the app's, and a name they
share with one of roster's (`/roster.HolderService/Erase` written into a key for
Loft) opens nothing here. What somebody is told of their keys, by `MeService.Get`
and `HolderService.SignsIn`, says each one's `app`, and its alias in `app_alias`;
the account page draws it `@loft`, and `roster me get` and `roster key list`
print `app=@…`, each saying nothing of a key of roster's. What ends the app's
holder ends the keys that are for it, whoever's they are.

**It may carry the app's own word about it, its scope** (`ApiKey.scope`): an
identifier of a row of the app's that lists what the key reaches there -- one
collection of Loft's assets, say. It is given when the key is minted, by
`ApiKeyService.Issue`'s `scope`, a terminal's (§ *For an app*) or `--scope`,
which each command that takes `--app` for a key takes beside it, and never
changed; `Introspect` answers it to the app as it was given, and the app
narrows by it. **roster does not read it**: no rule compares it, and the key
is exactly as wide here and at the app as its methods say, so an app that
does not narrow by its scope has a key as wide as its methods. At most 256
bytes, and only on a key for an app: one of roster's that says one is
refused, `InvalidArgument` on `scope`, since no app is there to read it. It is
not a note about somebody; an app puts an identifier there. Wherever a key is
listed its scope is said with it -- `MeService.Get` and `HolderService.SignsIn`
(`SignInKey.scope`), `ApiKeyService`'s `Get` and `List`, the account page and
the user console beside the methods, and `roster me get` and `roster key list`
as `scope="…"` after `app=@…` -- and nothing of a key that carries none.

**It is the app's row.** The app itself and its administrators, who hold
roster's verbs for it, list the keys that are for it -- of one person, or of
everybody -- read one and end one, whoever's it is; none of roster's and none
of another app's ([../apps.md](../apps.md) § *Giving an app's users API
tokens*). Minting one stays the person's: at a terminal's sign-in that names
the app (§ *For an app*), or by the app as them, through a delegation naming
`ApiKeyService/Issue` that they handed it (§ *One somebody hands an app*). Each
road takes the app's scope.

### A terminal, signed in from a browser

A machine with no browser -- a server over SSH, a container, somebody's laptop on
a fresh checkout -- gets its key without anybody copying one:

```sh
roster sign-in --at https://account.contoso.example \
  --name laptop --allow /roster.MeService/Get --out ~/.roster/key
```

```
  open      https://account.contoso.example/device
  and type  WDJB-MJHT

waiting, for up to 15m0s...
```

Somebody opens that page in a browser they are **already signed in at**, types the
eight characters, sees what the terminal asked to be allowed, and says yes; the
command writes the key and stops. That is RFC 8628, the device grant -- the same
flow every CLI with a *go here and type this* screen uses -- and it is polling
rather than anything cleverer, because a machine in that position has nothing that
can be called back. A poll is posted, with the terminal's own code in its body
and in no address; a wrong code typed costs whoever typed it, ten of them stop
any code of theirs being answered for a quarter of an hour; one code is one key,
whoever says yes how many times; and a front door holds a thousand and
twenty-four terminals waiting and tells the next to come back.

**The complete address fills the code in**: `verification_uri_complete`,
`/device?user_code=…`, sends the browser to the account page with the code in
its query, and the page puts it in the field. Somebody not signed in yet signs
in first, and still finds it there: a password answers in place, and a
directory's round trip carries it back (#767). The page hands it to each
provider's link, the front door keeps it with the round trip -- trimmed, in
capitals, and only where it is shaped like a code, never looked up -- and ends
a sign-in that leaves somebody signed in at the page at `/?user_code=…`. Only
that end carries it: a sign-in that is refused drops it, and so do connecting
an account and a sign-in from the user console. The code is good until it
lapses, and the address opens the page with it again. It is in no address the
directory sees, and being filled in is all it is: nothing is approved by
arriving.

What it says to you is on standard error; without `--out`, the key is the one
line on standard output, so `roster sign-in … > key` keeps the key and the
terminal still shows what to type.

What comes out is an ordinary `rt_`: it belongs to the person who approved it, is
**never wider than they are**, appears in their keys beside the app passwords, and
is revoked from the same list. Two consequences of that worth knowing before the
first one:

- **A deployment has to turn this on**: `account.terminal`, off unless said,
  because it is a door into an account. Off, the command is told so rather than
  waiting (`docs/operating.md` § "One process, or six").
- **You can only sign a terminal in for methods your own role names.** A key acts
  as you, so `ApiKeyService/Issue` refuses one naming anything you do not hold --
  and a *waived* method is not a held one, so a role that names nothing cannot
  approve even `Me.Get`. What that means in practice is that the people who are to
  do this hold a role naming both:

  ```sh
  roster --as admin role add @contoso/terminals \
    '{"methods":["/roster.ApiKeyService/Issue","/roster.MeService/Get"]}'
  ```

  It is the same constraint an app password is under, and it is deliberately not
  special-cased: the rule that refuses it is the one that stops anybody handing out
  more than they hold, and a waiver is about *calling* rather than about holding.
- **It is the front door that does this, not roster.** `--at` is an account app,
  which is the thing that holds a key, knows which operator a host belongs to and
  can see who is signed in. `account/device.go` says why roster itself answers
  none of it.

**It is a sign-in, and says so** (`ApiKey.sign_in`): the command asks for one,
where a key somebody made for a script is not one. Two things follow:

- **It ends when they sign out everywhere**, and with a password changed or
  issued and with a restore, as every sign-in of theirs does -- and no other key
  does (§ *Stopping one*). It is no token from that moment, every list says when
  it ended -- the first of them, however often they sign out after it -- and the same terminal signing in again takes its name.
- **An app may take it as the person.** `Introspect` answers `sign_in`, and a
  sign-in for an app that names no method is them there: an app whose methods
  roster does not know has nothing to put in the list. A key made for a script
  that names nothing opens nothing ([../relying-app.md](../relying-app.md)
  § *A server called from a terminal*).

Which is why nobody may say it but the person, of a key of their own, while
signed in: `ApiKeyService/Issue` refuses `sign_in` for somebody else's key, and
from a caller whose own credential is a key, `PermissionDenied`. A front door
says it of the keys whose `begin` asked for a sign-in (`sign_in`, below) **and of
no other** (`TestOnlyABeginThatAsksForASignInIsOne`), and the page says to the
person approving which of the two it is, since the same empty list of methods is
them at the app in one and nothing in the other. So a key an app's page began for
a script (`relay`'s minting) goes on when they sign out everywhere, as one made on
the account page does.

#### Signing a terminal out

```sh
roster sign-out
```

ends the key this terminal calls with, and then removes it from the file
`sign-in --out` wrote, where `client.auth.credential` reads it as
`${file:…}`. The key first: it is `ApiKeyService/Renounce`, which takes nothing
and ends the key the call was made with, **whatever its list names** -- a key
asked for with nothing but `/roster.MeService/Get` signs out all the same,
because ending yourself hands nobody anything. It is erased as `Erase` erases
one, so it is no token at the next asking and the next `sign-in --name laptop`
takes the name again. The file second, and where that fails the command says
the key is already ended; a key configured as it is, or from the environment,
is ended and nothing is removed, which it says.

It ends that key and no other: the request has nothing to name one with. And
only a tenant's key: the command refuses, before it calls anything, where the
configured credential is not an `rt_`, and roster refuses the rest,
`FailedPrecondition`, each naming what ends it -- a deployment's key is ended
where it was made, a call through a delegation is ended by
`DelegationService/Revoke`, a console's session by `AuthService/SignOut`. A key
for an app is no credential at roster for anything but this, ending itself; a
terminal that holds one ends it at the front door that signed it in, `POST
/device/end` (below), which needs to be told no address but that one.

#### For an app

`--app` names the app the key is for (§ *A key for an app*), by its alias in
the tenant the front door answers for; none is a key of roster's, as above.

```sh
roster sign-in --at https://account.contoso.example \
  --app loft --name laptop --allow /loft.AssetService/Get
```

The person approving is shown the app beside the terminal's name and what it
asked to be allowed -- it is part of what they approve -- and the key minted is
for that app: held to what they hold **at that app**, or refused as a terminal
asking more than its approver holds is; answered to that app at `Introspect`,
and no credential at roster.

**It may name nothing**: with an app, `allow` may be empty or left out, and so
may `--allow`, and whoever approves may be anybody of the tenant, whatever they
hold at the app. What that is depends on `sign_in`, and the page says which
(`/device/pending` answers `methods` as `[]`, and `sign_in`):

- a sign-in that names nothing, which `roster sign-in --app` without `--allow`
  is: the app is told it is them, signed in there, and may let it do what they
  can;
- any other key that names nothing: the key allows nothing there, and says who
  they are;
- a sign-in that names methods: signed in as them, and only for those.

**It may carry the app's scope, and it may end.** A terminal asks for both as
`ApiKeyService/Issue` takes them, `scope` and `date_expired`; `roster sign-in`
asks for the first, `--scope`, and for no end. The person
approving is shown both beside the rest: the scope as it will be kept, said to
be the app's own word that roster does not read, and when the key ends or that
it does not (`/device/pending` answers `scope`, empty for none, and
`date_expired`, absent for a key that does not end). A key asked for with no
end never ends, as before; nothing in a deployment's file bounds how long a
key lives, so any end after now is taken, and an end that passed while the
code waited is refused at the yes, `400`, in `Issue`'s words.

**Anybody may begin one**, as before -- and so an app's own server begins one for
the person in front of its page, and an app's own command line may, against the
same request `roster sign-in` sends. Nothing is minted without the person's approval
at the front door. Neither writes the client: it is `terminal`
(`terminal/terminal.go`), the one `roster sign-in` is a caller of, which imports
the standard library alone. An app's server begins with `Begin`, hands the code
to its page, and waits with `Wait` in a request of its own; a page does not
begin one itself, since a browser's request from another origin is refused by
the account app's guard (`frontdoor.Guard`). The request is what such a client
writes against:

`POST /device/begin`, a JSON body of

| field | what it is |
| --- | --- |
| `name` | what the key will be called, in the spelling a key's name is kept in; empty is `terminal` |
| `allow` | the methods it may call, in full: of the app's where `app` names one, of roster's where it does not; empty or absent, only with `app` and without `delegate`, is a key that names nothing, which is its person where `sign_in` is said and opens nothing where it is not |
| `app` | the app the key is for, by its alias in the tenant the request arrived at; absent or empty is a key of roster's |
| `scope` | the app's own word about the key, kept as it is sent and answered to the app by `Introspect` (§ *A key for an app*); only with `app`, at most 256 bytes; absent or empty is a key that carries none |
| `date_expired` | when the key stops working, as RFC 3339 writes a time, and after now; absent is a key that does not end |
| `delegate` | `true`: what is asked for is a delegation issued to `app`, for that app to act as the person at roster, and not a key; `allow` is then roster's methods, and `app` is required |
| `sign_in` | `true`: a person is signing in at what asks, so the key ends when they sign out everywhere, and an app may take one that names nothing as them; absent or `false` is any other key; not with `delegate` |

and answered RFC 8628 §3.2's `device_code`, `user_code`, `verification_uri`,
`verification_uri_complete`, `expires_in` and `interval`; a poll is `POST
/device/poll` with `{"device_code": …}`, answered `200` with the token once,
or `400` with one of §3.5's errors or one of the front door's own:

| answer | when |
| --- | --- |
| `{"token": …}` | somebody said yes and roster made it: the key, or with `delegate` the delegation; once, and the code is over |
| `{"error": "authorization_pending"}` | nobody has answered yet, or a yes failed for want of the front door or of roster and not because roster refused it (`500`, *the key could not be made*); keep polling |
| `{"error": "slow_down"}` | sooner than `interval` after the last poll; keep polling, five seconds slower |
| `{"error": "access_denied"}` | the person said no; over |
| `{"error": "refused", "error_description": …}` | the person said yes and roster would not make it -- a method they do not hold, a name they already use, an app that is nobody, an end that passed while the code waited, a delegation longer than roster allows -- in the sentence the approval page showed them, and nothing more; over, and no second yes is taken. `roster sign-in` prints *roster would not make the key:* and the sentence, and exits `1` |
| `{"error": "expired_token"}` | the code ran out, was never one, or was answered and told already |

What `begin` refuses, each in these words:

| status | words | when |
| --- | --- | --- |
| `501` | `this deployment does not sign terminals in` | `account.terminal` is off |
| `404` | `no operator here serves this name` | no tenant answers at the name the request arrived at |
| `400` | `…: this request has no such field` | the body names a field that is none of the above, which is named |
| `400` | `a name and what to allow` | the body is not that JSON |
| `400` | `allow: which methods the app may call as you; a delegation that allows nothing opens no door` | `delegate` is said, and `allow` is empty |
| `400` | `allow: which methods this terminal may call; only a key for an app may allow nothing` | `allow` is empty, and `app` is not said |
| `400` | `app: a delegation is issued to an app; name the one that is to act for you` | `delegate` is said, and `app` is not |
| `501` | `this deployment does not let an app act for somebody here: delegation.life is not set for this front door` | `delegate` is said, and the front door was handed no `delegation.life` |
| `400` | `scope: a delegation carries none; a scope is the word of the app a key is for` | `delegate` is said, with a `scope` |
| `400` | `date_expired: a delegation lasts delegation.life, which is what the person approving is told` | `delegate` is said, with a `date_expired` |
| `400` | `sign_in: a delegation is no key, and signing out everywhere ends it already; ask for one or the other` | `delegate` is said, with `sign_in` |
| `400` | `scope: this key is roster's own and for no app, so no app is there to read a scope; a scope is the word of the app a key is for, and nothing here reads it` | a `scope`, and no `app` |
| `400` | `scope: at most … bytes, and this is …` | a `scope` of more than 256 bytes, and how many |
| `400` | `date_expired: when the key stops working, as RFC 3339 writes a time` | a `date_expired` that is not a time |
| `400` | `date_expired: a key cannot have already expired` | a `date_expired` that is not after now |
| `503` | `too many terminals are waiting to be approved here; try again in a minute` | a thousand and twenty-four are waiting, with `retry-after: 60` |
| `500` | `cannot begin` | the front door could not make a code |

**`begin` does not look `app` up**: it takes any well-formed alias and says
nothing of it, since a request nobody signed would otherwise be told whether a
name is somebody of the tenant -- and roster does not tell an app's holder from
a person's. The person approving is shown the name that was asked for, and one
that is nobody of the tenant is refused there, `404` in the words a name nobody
serves is. `TestTheTerminalsBeginningIsWhatTheManualSays`
holds the three tables to `account/device.go`, as `login/contract_test.go` holds
the Login App's routes to theirs; a `…` in the words is a value the refusal
fills in.

**A field it does not know is refused, naming it**, where it was dropped: a
body that wrote `scopes` for `scope` began a terminal whose key would carry no
scope, which at the app that narrows by one is a key wider than its client
meant. The approval is held to the same rule (`deny` misspelled was a yes); a
poll is not, since nothing it carries changes what is minted. An account app from
before `sign_in` refuses it so too, and `roster sign-in` and what a
[door](../relying-party.md) proposes both send it: the account app is updated
before either.

**An app may ask to act for the person instead** (`delegate`): what its page
writes for them -- putting somebody into its group because they pressed the
button -- it then writes **as them**, through a delegation they approved here
(§ *One somebody hands an app*). The page they approve at says so, in a
delegation's words and not a key's: that this app will act as them at roster,
what it may call, and for how long and until when (`/device/pending` answers
`delegate` and `life`, in seconds: `delegation.life` as the front door read it
from its own file). Their yes mints it with `DelegationService/Issue`, as them
-- held to what they may call at roster, or refused in a delegation's words,
`403` -- ending that long after the yes, which is what they were told; where
roster's own `delegation.life` is shorter, roster refuses it and they are told so,
`409`, and nothing is minted; either way the poll is told `refused`, in the
words they were shown. The poll answers
`{"token": "rd_…"}` once, as it answers a key, and the app presents it beside
its own key in `roster-as`. The same switch opens it, `account.terminal`, and
off it is told so at once, `501`, as a terminal is; and a front door that was
handed no `delegation.life` offers none, `501` saying so, and still signs a
terminal in. Anybody may begin one;
nothing is minted without the person's approval.

> **The other device grant.** A deployment with Hydra in front has a second one,
> and it is not this: the Login App's `/device` screen, where a person types a code
> a **television** printed so that the device gets an **OAuth token** out of the
> issuer. Same RFC, different caller, and neither replaces the other -- this one
> hands out an `rt_` and that one hands out nothing roster issues. See
> [../login.md](../login.md) § *A device with no browser*.

#### What a front door answers of itself, and a code it is asked about

The routes a client of this front door reads beside `begin` and `poll`, for a
page of somebody's own and for a command line. Each answer is JSON unless it
says otherwise, an unknown field in one is to be passed over, and a refusal is
its words as plain text. `TestTheFrontDoorsRoutesAreWhatTheManualSays` holds
these tables to `account/account.go` and `account/device.go`.

Signing in and out at a front door is `POST /session`, `POST /session/continue`,
`POST /session/enrol` and `DELETE /session`, and they are the same handler here as
at the Login App: [../login.md](../login.md) § *A page of your own, and the
contract it writes against* has them, and no `login_challenge` goes with them
here.

##### `GET /providers`

Which operator answers at this name, and how its people sign in. No cookie and
no key.

| field | what it is |
| --- | --- |
| `tenant` | the operator: `alias` and `name` |
| `providers` | whom its people may arrive through, each a `name` and an `issuer`; `[]` for none |
| `password` | whether a password signs somebody in here |
| `terminal` | whether this front door signs terminals in; `false`, and `begin` is `501` |
| `leave` | whether somebody may delete their own account |
| `recover` | whether a recovery link can be had here |
| `leaveLink` | whether a link that deletes an account can be had here |
| `secondFactor` | whether a password needs a second factor beside it |
| `recoveryCodes` | whether somebody may keep recovery codes |

| status | words | when |
| --- | --- | --- |
| `404` | `no operator here serves this name` | no tenant answers at the name the request arrived at |
| `502` | `cannot read providers` | roster did not answer |
| `502` | `cannot read the operator` | roster did not answer |

##### `GET /session`

Who is signed in here, by their cookie: what a page asks before it draws, and a
command line that has just signed somebody in, to say who.

| field | what it is |
| --- | --- |
| `identity` | a name for what this session may see, for a page to name its store by; no credential |
| `id` | the person, by roster's identifier |
| `tenantId` | and their tenant |

| status | words | when |
| --- | --- | --- |
| `401` | `nobody is signed in` | no cookie, one that has ended, or a sign-in that is half way |

##### `GET /device/pending`

What the code in `?user_code=` asks for, for the page that shows it to the
person approving, who is signed in here by their cookie.

| field | what it is |
| --- | --- |
| `name` | what the key will be called |
| `app` | the app it is for, by its alias; empty is a key of roster's |
| `methods` | what it may call; `[]` is a key that names nothing |
| `delegate` | `true`: the app acting as them, and not a key |
| `sign_in` | `true`: a sign-in, which ends when they sign out everywhere, and which an app may take as them where `methods` is `[]`; `false` is any other key, and with `delegate` |
| `expires` | when the **code** lapses |
| `scope` | the app's own word about the key, empty for none; absent with `delegate` |
| `date_expired` | when the **key** ends; absent for one that does not, and with `delegate` |
| `life` | how long the app may act as them, in seconds; only with `delegate` |

| status | words | when |
| --- | --- | --- |
| `501` | `this deployment does not sign terminals in` | `account.terminal` is off |
| `404` | `no operator here serves this name` | no tenant answers at the name the request arrived at |
| `403` | `no` | nobody is signed in here |
| `429` | `too many codes that were not one; wait a while` | ten wrong codes, for a quarter of an hour |
| `404` | `that is not a code this is waiting for` | it lapsed, was answered, is another operator's, or was never one |

##### `POST /device/approve`

The person's yes or no, by their cookie: a JSON body of

| field | what it is |
| --- | --- |
| `user_code` | the code |
| `deny` | `true` is no; absent is yes |

A no is `204`. A yes is `200` with the `name` of what was made, which the
terminal's next poll carries away. A refusal after a yes is roster's, finishes
the code, and is what the poll is told as `refused`; the two `500`s leave it
waiting for another try.

One that is about a field of what was asked for names it ahead of a colon, as
`begin`'s do and as roster's own do, and a client tells the refusals apart by that
word and not by the status. `name` is a name that is taken, and no other refusal of
a yes begins with it.

| status | words | when |
| --- | --- | --- |
| `501` | `this deployment does not sign terminals in` | `account.terminal` is off |
| `404` | `no operator here serves this name` | no tenant answers at the name the request arrived at; or, after a yes, the app is nobody of the tenant |
| `403` | `no` | nobody is signed in here |
| `400` | `…: this request has no such field` | the body names a field that is neither, which is named |
| `400` | `user_code` | the body is not that JSON |
| `429` | `too many codes that were not one; wait a while` | ten wrong codes, for a quarter of an hour |
| `404` | `that is not a code this is waiting for` | it lapsed, was answered, is another operator's, or was never one |
| `403` | `a terminal cannot be allowed more than you hold` | a method they do not hold |
| `409` | `name: you already have a key called that` | a key of theirs has the name; a sign-in that has ended gives its name up and is not one |
| `400` | `…` | what `ApiKeyService/Issue` refuses in the request, in its words |
| `500` | `the key could not be made` | roster did not answer |
| `409` | `this front door would let the app act as you for longer than …` | with `delegate`: than roster's own `delegation.life`, so nothing was made |
| `400` | `the app named is this front door, which does not hand itself a delegation` | with `delegate` |
| `400` | `the app named is you; an app acts for you, and you are not one` | with `delegate` |
| `403` | `an app cannot be allowed to act as you for more than you may call` | with `delegate` |
| `500` | `the delegation could not be made` | with `delegate`, and roster did not answer |

##### `POST /device/end`

A terminal signs out: it presents the key it was given, as
`Authorization: Bearer rt_…`, with no body and no cookie, and that key is
ended -- it and no other, since there is nothing in the request to name one
with. A key for an app is ended here because it is no credential at roster and
its terminal may know no other address; a key of roster's own the same way.

`204` is that the string is no key now. It is the answer the first time, the
second time, and to an `rt_` that was never a key: roster does not tell an
ended key from a string that was none, so neither does this, and a client that
hears it may forget the key. A key whose person is suspended, or whose tenant is
closed, is answered so as well and is honoured by nobody, but its row is still
there if they are let back in.

| status | words | when |
| --- | --- | --- |
| `401` | `the key to end, as a bearer` | no bearer, or one that is no tenant's key: an `rk_`, an `rd_`, an issuer's token. It is sent to nobody |
| `503` | `the key could not be ended just now; try again` | roster did not answer; nothing is known of the key, so keep it |
| `429` | `too many tries were made from here; try again in …` | where `account.limit.address` is said, an address past its allowance, with `Retry-After`; roster is not asked and the key is as it was, so keep it |

It needs no `account.terminal`: a deployment that has stopped signing terminals
in has not stopped the ones it signed in from signing out.

#### Where only a page has the answer

The routes above were written under one rule: **nothing is on a screen of
roster's that a route does not answer**, so that a client that is not the page
can show it as well. These are the places where that does not hold, each with
its reason. No client but a browser reads any of them today.

| route | what it answers | why |
| --- | --- | --- |
| `GET /redeem`, `GET /confirm`, `GET /leave`, `GET /invited` | a page that says what the link does and asks | where a mailed link lands. It spends nothing and asks nobody, so there is no value to answer |
| `POST /redeem`, `POST /redeem/second`, `POST /confirm`, `POST /leave` | a page: the new password, shown once; a second proof asked for; the address that was confirmed; the account deleted, and when it is forgotten; or why not. A link that is not one, and a failure, are plain text | what the page before it posts. They answer no JSON, so a screen of an app's own that recovers an account, confirms an address or deletes one has nothing to read. That is not built, and waits for its first client |
| `POST /invited` | this front door's session cookie and `303` to `/`, or a page | its result is a browser's session here |
| `GET /callback/{tenant}/{connection}` | a redirect, or a refusal as plain text | the end of a browser's round trip through a provider, and nothing else is ever where it arrives |

`POST /leave/link`, which mails the link that deletes an account, answers JSON
as the routes above do: `202`, with the `address` and `date_expired`.

**Connecting a provider, once the provider's answer is taken, ends at this front
door's own page**, whichever way it went: `302` to
`/?link=<how>&at=<connection>`, where `at` is the connection's name. The page
reads how it went from its own address.

| `link` | what happened |
| --- | --- |
| `ok` | the account is connected |
| `taken` | that account is somebody's way in here already, theirs or another person's |
| `already` | they have another account at that provider connected |
| `routed` | they are one of a domain's people, who sign in through their domain's connection alone, and this is another |
| `error` | anything else; why is in this front door's log |

A client that is not the page is never where this arrives. That it went well is
also in the person's identities (`IdentityService/List`); why it did not is
nowhere else.

**Two things a page shows are the page's own**, and no route answers them:

- **How long a key may last.** The key form offers never, 30 days, 90 days and
  a year (`ts/lib/expiry.ts`). The wire takes an instant, `date_expired`, so
  any life is one, and a command line offers its own (`auth login --days`).
- **What a scope is called.** The consent page has words for the scopes it
  knows and shows any other by its name (`ts/login/main.tsx`). The Login App
  answers the names a client asked for and never a line to render:
  [../login.md](../login.md#a-page-of-your-own-and-the-contract-it-writes-against).

## A delegation — `rd_`

For an app that is drawing a person their own record and should not do it with
its own reach.

It is minted by `VouchService.Delegate` (a password checked, and a credential
back in one call), `Accept` (a front door that verified an SSO token vouches for
who it saw), or `Redeem` (a magic link). It lives for minutes, is single-use in
the ways that matter, and is **bound to the key that asked for it**. Or the
person hands one to an app themselves, which lives longer (§ *One somebody
hands an app*).

It rides beside that key rather than instead of it:

```
authorization: Bearer rk_…      # who is presenting
roster-as:     rd_…             # who the call is about
```

Both, and that is what makes it checkable — a delegation on its own is refused.
It cannot be presented with `auth.Plain` or mTLS at all, because those name a
caller without resolving to a row and there is nothing to compare.

An app asks for one at the moment it needs it, and a shell can too:
`roster vouch delegate` prints one for scripting the same flow, bound to the
key in `client.auth` exactly as an app's would be.

### One somebody hands an app

An app's page that writes for a person -- puts somebody into the app's group
because its administrator pressed the button -- writes as that person, through a
delegation they handed it at roster:

```
DelegationService/Issue { holder: erin, app: @contoso/foo, methods: [...] }
  → rd_…, once, and the row
```

Foo then presents its own key and the token beside it, as above, and is answered
**as erin**: within the methods, held to what erin holds, and the trail names
her. A key Foo mints for her that way carries whatever `scope` Foo's request
gives it, as one she minted herself would (§ *A key for an app*). Another app presenting the token is refused, and so is the token alone;
`Introspect` answers it to Foo and nobody else.

- **It is the person's own act.** Everybody of a tenant may hand an app a
  delegation of their own, since the tenant's `self-service` role names
  `DelegationService/Issue`; a tenant that does not want it takes it out as it
  takes any of them out. One for somebody else is held to the rule every way in
  is: nobody writes a way into an account wider than their own.
- **It adds nothing.** Each method is one of roster's that the person may call
  at all -- through a binding, a team, a group, over what is their own, or asked
  of nobody -- and one they may call nowhere is refused, naming it.
- **It is issued to an app of the person's own tenant**, live, and not to the
  person themselves.
- **It lives a day at most**, `delegation.life` from now unless the deployment
  says otherwise; none is that bound, and a later end is refused saying it
  ([../operating.md](../operating.md) § *Stopping somebody*).
- **What ends it** is what ends every delegation of theirs: its end; the app
  ending it, with the token (`DelegationService/Revoke`, the app's: it ends what
  the caller was issued); the person ending it by reference
  (`DelegationService/Erase`, which `self-service` names); signing out
  everywhere, a suspension, an erasure. Each stops it at the next call.

`Exchange` still refuses a caller acting through a delegation; `Issue` does not,
since a person's road to it from a browser is the account app acting for them.
But the app such a call came through is not handed one by it: a front door
approves for another app, never for itself (`InvalidArgument`, `app: the app
this call came through is not handed a delegation by it`).

### What a key means, to the app that was handed one

A token somebody pastes into a script means something only here, so the app that
receives it has to ask:

```
payday.TokenService/Introspect { token: "rt_…" }
  → who it stands for, and what it was narrowed to
```

**A key is answered to the app it is for, and to no other** (§ *A key for an
app*): the app asking is the holder the key says, by its own key or by a
deployment key narrowed to the holder its tenant nominated for it, as a
delegation is answered only to the app it was issued to. Asked by anybody else
-- another app, the tenant's administrator -- it is answered what a token that
is none is answered, `NotFound: no such token`, and nothing says it is a key
or whose. **A key of roster's own is answered to no app**: it is spent by
presenting it to roster. So a script that calls Loft holds a key minted for
Loft, and one that calls roster a key of roster's. What is answered is whose
it is, the tenant, the key's methods, its dates, and its `scope` as it was
given, empty for a key that carries none; two keys of one person for one app
are answered each its own. And `sign_in`, whether it is a terminal its person
signed in at.

What was answered is half of what the key may do: the other is what its person
holds at the app now, `HolderService/Reaches`, and the call is served where both
cover it. `bearer` is a package that asks both, for an app that speaks HTTP
([../apps.md](../apps.md) § *Checking one over HTTP: `bearer`*).

The app asks with **its own** key, which is the whole of the trust decision and is
per app. Two things about the answer: it is about the **holder** rather than the
key, so an app resolves it against its own rows; and it sees only **this plane's**
keys -- the `rk_`s `roster control key add` mints live in the other database, and there is
no query from one to the other, so they are not refused here, they are invisible.

## Somebody's own record

```
MeService.Get {}      # takes nothing, answers about the caller
```

Their identifiers, addresses, teams, every method they may call, and the three
ways in that resolve to them -- the credentials roster holds, the provider accounts
somebody else does, and the keys that act as them. The method list is the union the
server enforces, so what a page shows and what it is allowed to do cannot drift.

It needs **no role**: requiring one to learn that you hold none is a deployment
where a new account cannot be told what it is for. `MeService/SignOutEverywhere`
is waived for the same reason -- it cannot be pointed at anybody else, and only
a subject-less method can be waived at all. Taking one of your own accounts at
a provider away is `IdentityService/Erase` with its identifier, as an address
is `EmailService/Erase`: the tenant's `self-service` role, which everybody
holds over what is their own, names it.

### Changing your own password

```
CredentialService.Set { ref: <you>, current: …, secret: … }
```

It asks for the password you hold, and **signs you out everywhere**: every
session and delegation the old one opened, the one that made the change among
them. A password is changed because somebody else may have it, and whoever
that is was signed in already. So the next thing a page does after *changed*
is sign in again, with the new one. It is the stamp `HolderService/Invalidate`
leaves, so it ends the terminals signed in as you and touches no other key: a key
is revoked by name. A link already out
for you goes with the sessions -- a recovery link, one that deletes the
account, one a front door handed a browser -- and so does a sign-in that was
waiting for its second factor. A link that confirms an address does not, since
it signs nobody in.

### Deleting your own account

```
MeService.Leave {confirm: "alice"}   # your alias, as it is
```

Where the tenant offers it (`config.leave`, off unless somebody turned it on),
a person deletes their own account: their holder is erased the way an operator's
`roster holder erase` erases one, after they are signed out everywhere -- both,
or neither: an erase that is refused, as the last administrator's is, leaves
them signed in. Nothing
is destroyed yet -- the operator can `roster restore` them while
`holder.forget_after` lasts, and they are forgotten from when it ends, by the first
pass after it -- and every app
holding a session for them hears it on the sync stream.

**Until they are forgotten, they cannot simply come back.** Their alias is free
at once, and their addresses and their accounts at providers are still theirs,
for a restore to give back. So signing in again through the provider they used,
or through one that vouches for an address they proved, makes them no new
account, whatever the front door's `enrol`: they are answered *this account was
deleted here; an administrator of your organisation can bring it back, or let it
go*. And `holder.forget_after` is **never** unless the deployment set it, which
makes that for good. A product that lets its people leave and come back sets it
([operating.md](../operating.md) § "Destroying somebody, which an erase does
not"); otherwise each of them waits for an operator to forget them.

Leaving is not for somebody their tenant's directory provisions, though: whoever
signs in through the connection it provisions through is the directory's to
remove ([scim.md](../scim.md)), and `MeService.Get` names that connection as
`provisioned_through`, so the account page offers them no such section.

It is waived like the two above, and asks for one more thing they do not: that
the person **proved who they are a few minutes ago** (`server/me.LeaveWithin`,
five), by the sign-in the credential the call came with carries -- its
`date_authenticated`, and never when the credential itself was minted. The
account page's is the sign-in made there, and a page open since the morning signs
in again first and comes back to the section; through a directory, it asks the
directory to authenticate them again (`max_age=0`, and `prompt=login` at
Microsoft's), and what counts is when the directory says it did (`auth_time`).

Not every directory can say. GitHub never does. Google takes no request to
authenticate anybody again, and says when it last did only to an app that asks
for it by name -- every round trip to it does -- and only where the app's Google
project lets it ([operating.md](../operating.md#google)): a sign-in through
Google counts when Google has just asked them, which it does in a browser it has
not signed in, and never where the project does not let it say. Somebody whose
ways in are those signs in with a password instead, where they have one -- and a
first password of their own asks for what deleting does, a sign-in a few minutes
old (`CredentialService/Set`), so the session that could not delete cannot get
them one either: a way in that outlives the session asking for it is worth more
to whoever holds that session than the deletion was.

Their road is a **link that deletes the account**, and does nothing else. The
account page offers it when it refuses them, and mails it to an address on
their account that somebody proved: `VouchService.LeaveLink`, which the front
door asks about the person signed in at it, for the address they pick. It lasts
a quarter of an hour (`server/vouch.LeaveFor`, the recovery link's window, for
the recovery link's reason), and following it opens a page that asks for their
alias, typed, before anything happens -- so a mail client previewing the link,
or a scanner following every link in a message, deletes nothing. The answer
spends it (`VouchService.Leave`), and they leave as `Leave` would have them
leave: signed out everywhere, erased as themselves, restorable by the operator
until they are forgotten.

It is held to every rule `Leave` asks but the age of a sign-in, which the
mailbox has just proved instead: the tenant offers leaving, its directory does
not provision them, no file declares them. Those are asked when the link is
minted, so that nothing is mailed that could not be spent, and again when it is
spent, since anything may have changed in between; a mistyped alias, or any
other refusal, leaves the link unspent. The address has to still be theirs and
still proved when it is spent, and nothing may have ended their sign-ins since
it was minted: a password changed or issued, or *sign out everywhere*, ends a
link already out as it ends a session. And it signs nobody in: it mints no
delegation, no session and no password, and the doors the other links are
spent at -- `Vouch.Redeem`, the user console, `Email.Confirm` -- each refuse
it. A caller allowed both methods can delete anybody it can see, which is why
they are a front door's grant and nobody's own; from a shell, as the front
door's key, they are `roster vouch leave-link` and `roster vouch leave`.

A **recovery link**, where the tenant offers passwords, is the longer way round:
it hands them a password, and a sign-in with it is a moment ago. It is a way in,
to somebody who wants to leave, which is why the page offers the other link
instead. And for somebody who owes a second proof -- who has a second factor
of their own, or whose tenant asks one of everybody (`config.second_factor`) --
what finishes the link is the tenant's list (`config.recovery_link`, § *A
second factor*): with nothing listed, the account page's recovery by mail hands
them no password, and whoever administers them gives a new one.

And that is where the cost lands. A link can be had only where the deployment
can send mail -- `account.mail`, the SMTP server the front door delivers through
([operating.md](../operating.md) § *The front door's mail*): roster mints the
link and sends nothing, and the front door sends it -- and only to an address that
was checked. Where the block is left out, as it ships, somebody whose only way in
is GitHub, or Google without the setting, cannot delete their own account, the
account page says so, and whoever runs the tenant does it for them (`roster holder
erase`).

From a terminal it is a key handed over in a browser, which carries **the
browser's** sign-in:

```sh
roster sign-in --at https://account.contoso.example --allow /roster.MeService/Leave   # approve it at a page you signed in to a moment ago
roster me leave --confirm alice                                                       # within five minutes of that sign-in
```

That road is narrower than `Leave` itself, and it is worth knowing why before
offering it. `roster sign-in` mints a key, and minting one is `ApiKeyService/Issue`,
which is not waived: a person whose role does not name it has no terminal road,
and deletes their account from the account page. And the key is only as recent as
the browser's sign-in, so approving it from a page signed in an hour ago is a key
an hour old in the only sense that counts.

A key issued from another key carries that one's sign-in however new it is, so a
key that has been in a config file for a month mints nothing fresher. A key an
administrator minted for somebody carries no sign-in of theirs at all, and neither
does a session at the admin console or the user console, nor a directory that does
not say when it last authenticated them -- GitHub, which has no such claim, and
Google where its project does not let it: all are refused with *sign in again*.

Everything else a person does about their own row is the **operator's verb with
their own reference**: `IdentityService/Erase` to take a provider account
back, `ApiKeyService/Issue` and `/Erase` for their own keys. Attaching a
provider account is a front door's word, `IdentityService/Attest`, below. There is no self-only twin
of a verb anywhere in roster. What lets somebody call one about themselves is
their tenant's `self-service` role, which everybody of it holds over what is
their own and nobody is bound ([permissions.md](permissions.md) § *What
somebody does to their own account*); somebody else's row is not one such a call
sees. `examples/sso` draws all of it.

## An account somewhere else — an identity

Not a secret and not something roster checks. It is the fact *this person is
`entra:e1b2c3`*, so that a front door which has verified an Entra token can ask
roster who that is.

```sh
roster --as admin identity add '{"holder":{"slug":{"alias":"alice","tenant":{"alias":"newco"}}},
                      "provider":"entra","subject":"e1b2c3"}'
```

Unique per `(tenant, provider, subject)`. roster is **not** the relying party:
it does not hold your OIDC client secret, does not validate the provider's
token, and has no opinion about which provider you use. `Connection` is where a
deployment keeps what a *login app* needs to talk to a provider, and even that
is configuration rather than proof.

`Email` is the same species — a fact used to find somebody, and to send a
recovery link to:

```sh
roster --as admin email add '{"holder":{"slug":{"alias":"alice","tenant":{"alias":"newco"}}},
                   "address":"alice@newco.example"}'
```

`date_verified` is **not** a field a caller writes. It is stamped by whatever
did the verifying, and `Add` refuses a request carrying one.

The account page lists all of your addresses under **addresses**. It reads
the remaining pages automatically, including after a reload. If a page fails
to load, the addresses already shown stay in place. Choose **Retry** to
fetch the missing page.

⚠️ **And an address nobody has checked names nobody.** Signing in by an address, and
asking for a recovery link at one, both read that stamp — so the row above is a
contact detail and not yet a way in. Two consequences worth knowing before you
write one:

- Somebody whose only address came from a directory that sent no `email_verified`
  cannot sign in by it. They sign in through the directory, which is how they got
  here; the road to the address resolving them is proving it from the account page,
  or `Email.Attest` stamping it the day that directory starts saying so.
- **A proof may take an address nobody proved.** An address is one person's within a
  tenant, so a row somebody wrote down without checking it would otherwise keep the
  rightful holder out for good — `Add` answers *somebody has it* and there is no
  second row to be had. So a claim is minted for the address on such a row, the link
  goes to the **mailbox**, and whoever reads it ends up holding it. A proved address
  does not move; see [../login.md](../login.md) § *Signing in by address*.
- **The row above, written by you about somebody else, is an invitation** -- for as
  long as they have no way in. Who wrote a row is stamped on it (`entered_by`, the
  caller and never the request), and `login.enrol: expected` admits somebody
  arriving verified at an address only when it is proved, or is an operator's word
  about a person who has not arrived. An address somebody wrote onto their **own**
  row invites nobody; see [../login.md](../login.md) § *Putting people in, and
  letting them arrive*.
- **Or the tenant lets its own directory make them.** A tenant's `config.enrol`
  narrows the front door's `enrol` for that tenant, and never widens it. At
  `domains`, somebody nobody entered is made a person at their first sign-in only
  where the provider says their address is verified, the address is at one of
  the tenant's mail domains, and that domain routes to the connection they came
  through -- so the company's own directory lets the company's own people in,
  and another provider's word about the same address makes nobody. The domain
  is routed to the connection, which has to be there first, since a mail domain
  routes to a connection of its tenant or to none:

  ```sh
  roster --as admin mail-domain add '{"tenant":{"alias":"newco"},"name":"newco.example","provider":"entra"}'
  ```

  and the tenant says `enrol: domains`, on the admin console's page of the
  tenant or in a file of resources ([../operating.md](../operating.md)). A front
  door at `domains` or `enrolling` is one that may make people at all.
- **And the tenant may hold its domains' people to their domain's connection.**
  Where it says `config.routed_only`, somebody with a proved address at a mail
  domain of it that routes to a connection signs in through that connection and
  no other: another connection's sign-in is refused, a password is answered as a
  wrong one, no account at another connection is written for them, and an
  address at such a domain is proved by its connection's word alone -- not by
  another provider's, and not by its mailbox. An address at such a domain typed
  into a form -- either front door's sign-in, the account app's recovery, the
  user console's -- is told where that domain's people sign in, with no password
  checked; an alias, or an address at a domain that names no connection, is
  answered as before, so a domain's person who types their alias is told their
  right password is a wrong one. What it does not do -- end what has
  begun, take away what they connected before -- is
  [../login.md](../login.md) § *A domain's people, through their domain's
  connection only*.

> Writing an identity or an address onto somebody's row is a way to sign in as
> them. Both are guarded by the same rule a password is: nobody writes a way
> into an account wider than their own.

### A second directory, added by the person themselves

An operator with two `Connection` rows -- Entra and GitHub, say -- has people who
arrived through one of them and may want both. That is the account page's *signs
in with* section: a row per directory the operator offers, where the one they
arrived through says who they are there and offers to unlink, and the one they
have not used offers **connect**. Pressing it is a round trip to that directory
and back, and what lands on their row is `Identity.Attest` with their own
reference, **made as them** through the delegation their sign-in handed the
account app: the provider proves the account, which is the front door's part,
and roster takes its word for it only from an app that holds
`IdentityService/Attest` across the tenant, which `roster account provision`
binds it. And roster is asked what it is asked of any call of theirs -- that
their session still stands when the round trip ends, and that their tenant lets
them (`IdentityService/Attest` in its `self-service` role, or a role of their
own).

What it does not do, each for a reason:

- **It does not offer the directory they already use.** roster refuses a second
  identity at one provider -- *a second one is a link that found the wrong row*
  (`server/core/identity.go`) -- so a button for it would be a trip to a
  directory that ends in a refusal.
- **It does not link another connection for one of a domain's people**, where
  the tenant says `config.routed_only`: they sign in through their domain's, and
  *connect* elsewhere ends in a refusal, which the page says in words of its own.
- **It does not link the directory their tenant provisions through.** An
  account there is who the tenant's directory means by somebody, so it is the
  directory's to say and not the person's ([scim.md](../scim.md)): *connect*
  for that connection ends in a refusal, since the write is made as them.
  Somebody is linked there by signing in through it where the front door
  matches them by address, or by an operator.
- **The operator's console has no such button.** A subject is issued at the
  directory and does not exist until somebody signs in there, so an operator
  cannot write one; what they can do instead is write the `Email` row the first
  sign-in matches (`../login.md` § *Putting people in, and letting them arrive*).
  The admin console lists what somebody signs in with and can take one away.

**Unlinking is refused where nothing would be left to sign in by**, whoever
asks. What is left has to work: an account at a directory the tenant still has
a `Connection` to, or a password in a tenant that takes passwords
(`config.password`). An account at a directory the operator has since removed
is a row and not a way in, and so is a password where passwords are off; a
second factor never was one. Somebody left with only those is given another way
in first. For one of a domain's people, where the tenant says
`config.routed_only`, what is left has to be an account at their domain's
connection: an account elsewhere and a password sign them in nowhere.

**And the account a directory provisions them through is not theirs to
unlink.** It is what their tenant's directory finds them by, and what lets it
suspend them when they leave; unlinked, they would be out of its hands. Taking
one away there is an administrator's ([scim.md](../scim.md)).

## An invitation

For somebody put in who has **no way in yet** -- no account at a provider, no
credential, no key -- and nobody to read a subject off a provider or hand over
a password. roster mints a link and answers it to whoever asked; delivering it
is theirs, in their own words and under their own name, as every link roster
mints is delivered:

```sh
roster --as admin holder invite '{"ref":{"slug":{"alias":"erlich","tenant":{"alias":"newco"}}}}'
```

```
token        rl_…
date_expired 2026-12-22T09:00:00Z
```

**The line to deliver** is the account app's, at the origin the tenant names as
its front door:

```
<config.front_door>/invited?at=<tenant id>&token=<token>
```

roster builds no URL of a front door's (`TenantConfig.front_door`). The page
there asks before anything happens, signs them in, and lands on their account
page, which tells them -- whenever they have no account connected and no
password -- that they cannot sign in again until they have one, and offers
whichever the tenant offers. Both are theirs to do then: the sign-in the link
made is a fresh one, which a first password takes
(§ *Changing your own password*).

**A tenant that asks for a second factor** (`config.second_factor`, § *A
second factor*) does not hold the invitation to it: the link signs them in,
and so does the first password they choose there, as anywhere else. The rule
is held at that password's first use as a way in -- their next sign-in with
it sets an authenticator app up -- since a set-up left half way at the link
would leave them with neither (`TestARecoveryLinkIsHeldAndAnInvitationIsNot`).

**How long.** Seven days, unless the request asks for less
(`date_expired`); more than thirty days is refused.

**How it ends.** When they have a way in -- an account connected, a password,
a key -- or when it runs out, or when a second invitation of theirs is minted,
which replaces it. Until then it is not used up: whoever opened it on a
telephone and closed it opens it again at a desk. What that means is plain:
until then whoever holds the link is that person, which is so of it before its
first use too.

**Who may.** Whoever may write a way into the person's account -- across the
tenant, holding no less than they do -- which is an administrator of the
tenant; held in a site, it is refused ([wide-grants.md](wide-grants.md)
§ *`HolderService/Invite`*). Refused, each in words of its own: somebody who
can sign in already, somebody suspended, a closed tenant, an app's holder, and
somebody with an address at a domain that routes to a connection, in a tenant
that says `config.routed_only`, who signs in through it.

**Who spends it** is any caller of the person's tenant that holds
`VouchService/Redeem` -- the front door they open it at -- and not the caller
that asked for it: a caller of another tenant, and a deployment's key as
itself, are answered as for a link that is none
(`TestAnInvitationIsSpentInItsOwnTenantOnly`). Every other door refuses it,
and it is spent at none of theirs (`TestAnInvitationIsNoOtherKindOfLink`).

**A tenant made for somebody with no account to bring** answers one too:
`TenantService/Provision`, whose owner has no account at any provider of the
template's, answers an invitation for the new tenant's `admin` beside the
tenant, in `invitation` and `invitation_expired`, minted in the same write, and
the portal that asked delivers it as any other
(`TestAnOwnerWithNoAccountToBringIsInvitedAsTheAdministrator`;
[customers.md](customers.md) § *One made by a portal*).

## A second factor

```
CredentialService.Enrol { ref: …, kind: "totp" | "webauthn" | "recovery", name: "phone" }
VouchService.Verify     { who: …, kind: "totp", secret: "123456" }
```

A TOTP **seed** is the one secret roster has to be able to read back — computing
the code somebody is about to type means holding it — so it is wrapped with a
key the deployment keeps outside the database:

```yaml
vouch:
  keys: ["2026a:base64-of-32-bytes", "2025a:…"]   # current one first
```

A deployment with no `vouch.keys` is refused when somebody tries to enrol,
rather than storing a seed in the clear.

**A second factor is not a way in.** Six digits and a thirty-second window is
not a sign-in on its own, and somebody whose only credential is a seed cannot
sign in with it. Proved on its own it is **said**: `Verify` answers what was
proved, `satisfied: ["totp"]`, with no `ok`, no continuation and nothing
`available`, so whoever asked knows the code was right and that nobody is
signed in; `Delegate` mints nothing from it. That is how the account page
confirms an authenticator app for somebody with no password, who arrived
through a directory.

**Taking your own off takes having just signed in.** Within five minutes of
proving who you are, by the credential the call came with -- so at your account
page, a moment after signing in there with the factor itself. A key of yours
and a page left open are refused: what is left when a second factor goes is
the password alone, and a credential that merely acts as you must not be what
decides that. Somebody who has lost the phone asks whoever administers them,
who takes it off as they would reset a password.

**It is asked for wherever a password is taken**, roster's own sign-in
included. Somebody who has proved one -- a factor counts from the first code
that verifies -- is not signed in by their password at the user console or the
admin console: `AuthService.SignIn` answers what is left and a `continuation`
with no cookie, and a second call carries that and the code.

```
AuthService.SignIn { alias: …, secret: <the password> }                     -> { available: [{kind: "totp"}], continuation: "vc_…" }
AuthService.SignIn { address: …, secret: <the password> }                   -> the same, by a proved address
AuthService.SignIn { continuation: "vc_…", kind: "totp", secret: <the code> } -> a cookie
```

`secret` is what is proved at each step, as bytes: the password beside the
alias, the code beside the continuation.

A person names themselves at the user console as at a front door's form: by
their alias, or by a **proved** address of theirs, `AuthSignInRequest.address`
-- exactly one of the two, and the page sends what was typed as an address
where it has an `@`. An address nobody proved, or nobody holds, is answered
as a wrong password is.

One attempt per password: a wrong code spends the continuation, and is counted
where a wrong password is. A link a front door hands a browser is the one
sign-in there that asks no second factor, since the directory that checked the
person is what the link stands for.

**A tenant may say a password is no way in on its own.** Where
`config.second_factor` is set, a password signs nobody in without a second
factor beside it, at any door: somebody with one is asked it, as above;
somebody with none is answered half way with nothing `available` and
`enrol: ["totp"]`, the kinds that may be set up to finish it. A recovery link
stands where the password would, and what finishes it is the tenant's list
(*What finishes a recovery link*, below).

```
VouchService.Enrol { continuation: "vc_…", kind: "totp" } -> { seed, uri: "otpauth://…", verified: { available: [{kind: "totp"}], continuation: "vc_…" } }
VouchService.Continue { continuation: "vc_…", kind: "totp", secret: <the first code> } -> ok, satisfied: ["password", "totp"]
```

`Enrol` is a step of that attempt, not a way to add a factor: it is answered
only where the attempt would be answered `enrol` -- the tenant says so, a
password or a link was proved and no second factor, the person has **none
confirmed**, and where a link began it the tenant lists `totp` among what
finishes one -- and is the same refusal as a dead continuation everywhere else,
so a password cannot set up an app beside somebody's own. The continuation is
spent; the app is written unconfirmed, replacing one of the same name nobody
confirmed; the first code confirms it and signs them in. The two front doors'
pages draw it, with a QR code, and so do both consoles, whose sign-in is the
same step at roster's own door:

```
AuthService.SignIn { alias: "…", secret: <the password> } -> { continuation: "vc_…", enrol: ["totp"] }, and no cookie
AuthService.Enrol { continuation: "vc_…", kind: "totp" } -> { seed, uri: "otpauth://…", available: [{kind: "totp"}], continuation: "vc_…" }
AuthService.SignIn { continuation: "vc_…", kind: "totp", secret: <the first code> } -> the cookie
```

`AuthService.Enrol` needs no credential, as `SignIn` does not, and takes only
an attempt that door began; the app is named by the tenant's name. An operator
is held where the control plane's own tenant says so (`roster control tenant
update`), at the admin console. A bind or a shell fails closed.
A caller that is nobody -- no frame -- is answered the same less the handle,
with no `ok`.
Not held: an invitation (§ *An invitation*), a directory's word, a key.
Turning it on in a deployment with no `vouch.keys` is refused, naming both.
[login.md](../login.md) § *A tenant that asks for a second factor* is the
whole of it, with the two habits it asks of whoever runs the tenant.

**A tenant may let its people keep recovery codes.** Where
`config.recovery_codes` is set, somebody with a second factor of their own --
an authenticator app they confirmed, or a security key -- may make **a set** of
ten **recovery codes**, each good once in place of that factor, for the day
the phone is lost. They make it themselves, at the account page a moment after
signing in there; nobody else can make anybody's, and nobody can read one
back.

```
CredentialService.Enrol { ref: <yourself>, kind: "recovery" } -> { codes: ["abcde-fghij", … ten] }
```

Somebody whose tenant also asks for a second factor, and who sets their
authenticator app up in a sign-in, is handed a set there: once the app's first
code is right, the page shows the ten before it goes on, and *I have kept
them* goes on. That set replaces any you had before, and is the only time it
is shown; close the page there and you are signed in with nothing kept, and
make a new set at the account page.

```
VouchService.Enrol { continuation: "vc_…", kind: "totp" } -> { seed, uri, codes: ["abcde-fghij", … ten], verified: { continuation: "vc_…" } }
```

The ten are shown **once**: keep them somewhere apart from the phone, on paper
or in a password manager. At the second form of any sign-in -- the Login App's
page, the account page, either console -- *use a recovery code* swaps the
code's field for one that takes a recovery code; case, hyphens and spaces do
not matter. A right one signs you in in place of the app, and is spent; a
wrong one is a wrong code.

```
VouchService.Continue { continuation: "vc_…", kind: "recovery", secret: "abcde-fghij" } -> ok, satisfied: ["password", "recovery"]
```

A code is offered only beside a factor still to prove, after the password, and
never by itself: it is not a way in, and an app that asks you to prove who you
are again asks the app, not a code. A token says `recovery` in `amr`, so an app
can tell. **Make a new set** whenever you have used some or think they are
seen: it ends the old one. Using one takes nothing off: take the lost app off
at the account page and set up another. And where the app was lost **with**
the codes, take the codes away too -- yourself from a fresh sign-in, or
whoever administers you -- since taking a factor off leaves them standing.
[login.md](../login.md) § *Recovery codes* is the whole of it.

**What finishes a recovery link is the tenant's to say.** A recovery link
stands where the password would, and for somebody who **owes a second proof**
-- who has a second factor of their own (an authenticator app they confirmed,
a security key), in any tenant, or whose tenant says `second_factor` -- it is
finished by what `config.recovery_link` lists, in the words `available` uses:

```yaml
config:
  second_factor: true
  recovery_codes: true
  recovery_link: [totp, recovery]
```

| `recovery_link` | a link mailed to somebody who owes a second proof is finished by |
|---|---|
| unset, or `[]` | nothing: it hands no password, and whoever administers them gives one |
| `[totp, webauthn, recovery]` | any one of them |
| `[totp]` | a code of their authenticator app, and nothing else |
| `[recovery]` | one of their recovery codes, and nothing else |

Somebody who owes none -- no factor of their own, in a tenant that does not
say `second_factor` -- is in on the link alone, as before, and the list is not
read for them. For anybody else, what is offered after the link is what they
have of the kinds listed: each factor of their own whose kind is listed, and a
recovery code last where `recovery` is listed, the tenant says
`recovery_codes`, they keep a set and a factor of theirs is still unproved,
listed or not. **One proof of a listed kind finishes it**: somebody with an
app and a key is asked both at a sign-in and one of them here. A kind that is
not listed is neither offered nor taken; sent anyway, it is answered as a kind
they do not have, and the attempt is spent. Somebody with no factor yet, in a
tenant that says `second_factor`, may set an authenticator app up in the
link's attempt where `totp` is listed, as after a password. Where nothing
listed is theirs, roster answers what was proved and nothing else --
`satisfied: ["link"]`, no `ok`, no continuation, nothing `available`, no
`enrol` -- so a door tells *the link held, and nothing here finishes it* from
*not a link*. The link is spent either way. An attempt a password began is not
touched by the list, and neither is an invitation. `recovery` listed where the
tenant does not say `recovery_codes` is refused, and so is `recovery_codes`
turned off under a list that names it.

The account page takes what it can draw in plain HTML: after the link, where
roster offers an authenticator app's code or a recovery code, it asks for one
(a form each, a locked one said to be locked and until when), and a right one
shows the new password, once. A wrong one, or an attempt run out, uses the link
up, and another is asked for at the sign-in page. **A security key is not
taken there**, since it is asked for by a script; where a key is all that is
offered, the page says the account is not recovered by mail. Somebody with no
factor yet, where `totp` is listed, is handed the password and told the sign-in
it begins sets the app up: that password is no way in on its own there, and its
first use is where the rule is held. Nor is a set-up done at that page, and the
Login App offers no recovery at all.

The choice between `[totp]` and `[recovery]` is the one the list is for. A
mailbox and an authenticator app are often one telephone: `[totp]` lets
whoever holds that telephone replace a password, and `[recovery]` asks for
something kept elsewhere, at the cost of a word with their administrator for
whoever kept no codes. A password's second factor is not chosen by this list:
`second_factor` and `recovery_codes` say that, as they did.

**At a sign-in, a directory's word is followed by no factor of roster's.**
Somebody who arrives through a provider is signed in on the directory's word,
at the account app and at the Login App alike: `VouchService.Accept` answers at
once, whatever factor of roster's they have proved. What stood between them and
that sign-in was the directory's to ask.

**Asked to prove who they are again, somebody already signed in is asked their
authenticator app by itself**, whichever way they came in. An app before a
sensitive act sends them through the issuer with `prompt=login`; the Login App,
where this browser is signed in there as somebody with an authenticator app
they confirmed, draws the code first and checks it with `VouchService.Verify`,
and the token says `amr` `["totp"]`. The password is not asked again; the
ordinary sign-in is one press away. [login.md](../login.md) § *Asked again* is
when, and what is not built: a security key by itself.

**Whoever runs the deployment has one too**, enrolled from a shell on the box,
since that is where an operator is managed and the admin console's work is
customers. An authenticator app; a security key is registered by a browser at
the name it will be asked for at.

```sh
roster --as admin control vouch enrol @admin        # an otpauth:// URI, once, on stdout
roster --as admin control vouch prove --code-stdin @admin
```

It counts from the code that proves it, and the admin console asks for it from
then on. An operator who has lost the app is somebody at the box again:
`roster --as admin control credential list` names the row, and `control
credential erase` takes it away.

## A badge and a PIN, at a station

For an app whose stations people walk up to -- a line on a factory floor, a
time clock -- and present a card and four digits. roster holds the badge and
answers whether the PIN is the one for it; what the station does then is the
app's. **It is no way into roster**: no sign-in takes one, it is never offered
as a second factor, and the rule that keeps somebody's last way in does not
count it.

An administrator of the tenant's people writes it, the code the card says and a
PIN, which makes the badge or replaces all of it -- the code, the PIN, the count
and the lock. One for a person. The request goes on stdin, `-`, and the PIN in it
from a variable, so it is in no shell's history and no process list:

```sh
printf '{"holder": "@contoso/park", "code": "0042-7781", "pin": "%s"}' "${PIN}" \
  | roster --as admin badge enrol -
roster --as admin badge unlock '{"holder": "@contoso/park"}'
roster --as admin badge list
roster --as admin badge erase 01a1e7ef-…
```

`BadgeService/Enrol`, `/Unlock` and `/Erase` are held to the rule every way in
is: nobody writes one for somebody who holds more than they do. A code another
person of the tenant has is refused, `AlreadyExists`, naming the field and
nobody; it is compared as written, so a reader that spells one card two ways
makes them one before it asks. Nothing of it is in the `self-service` role: a
person has no door to set their own PIN at.

**A PIN is decimal digits**, four at least unless the deployment says more
(`vouch.badge`, [operating.md](../operating.md) § *Passwords, and what closes an
account*), and twelve at most. **Five wrong PINs in a row lock the badge** until
somebody unlocks it, unless the deployment gives the lock a time. A deployment
with no `vouch.keys` holds no badge: the PIN's hash is sealed under it, because
a hash of four digits keeps nothing from a copy of the rows, and each verb says
so, `Unimplemented`.

The station asks, as a holder of the tenant bound a role that names
`BadgeService/Verify`:

```
BadgeService.Verify { code: "0042-7781", pin: "2580" }  -> { ok: true, holder: …, tenant: … }
BadgeService.Verify { code: "0042-7781", pin: "1111" }  -> { }
BadgeService.Verify { code: "0042-7781", pin: "2580" }  -> { locked: true }   # after five wrong
```

In `VouchService.Verify`'s habit: `ok` is false, one answer at one cost, for a
code nobody has, a wrong PIN, somebody suspended or erased or of a closed
tenant, and somebody the station's grant does not reach -- **bound in a site, a
station checks the badges of that site's people**, and one of somebody outside
it is a code nobody has. `locked` beside it is a person at a station being told
to go and ask. Anything else is roster not having answered. It makes no session,
no delegation and nothing to sign out of.

`HolderService.SignsIn` says somebody's badge beside their ways in -- that there
is one, when its PIN was set, whether it is locked -- and never what it says.
The trail has each write -- an enrolment, a wrong PIN counted under the station
that asked, the lock, the unlock, an erase -- and never the PIN. The access
record has each verification that answered somebody, under their tenant, naming
the station and the badge; [apps.md](../apps.md) § *A station that reads badges*
is the app's side of it.

## Scheduling holder access

A temporary account can have either bound or both. Access starts **at**
`date_started` and ends **at** `date_expired`, so the start is included and
the end excluded. Without bounds a holder has the same access as before.
Use RFC 3339 timestamps. Roster stores them in UTC to the microsecond and
refuses an end that is no later than the start at that precision. Both
timestamps must fit in signed Unix nanoseconds on either database, so
the same window survives a move between backends.

```sh
roster --as admin holder add @newco/guest \
  '{"date_started":"2027-01-01T00:00:00Z","date_expired":"2027-07-01T00:00:00Z"}'
roster --as admin holder window @newco/guest
```

`holder window` prints one JSON object with the holder's `id`, `state`,
`date_started`, `date_expired`, `date_disabled` and exact `date_updated`.
A missing bound reads as `null`. The holder is `scheduled` before the
start, `active` within the window and `expired` from the end onward.
A suspension takes precedence and shows `disabled` with both bounds
still visible. The same commands under `roster control holder` manage
the deployment's own accounts.

In the admin console or user console, hover over **Enable** in the
holder's account status controls. The tooltip shows scheduled starts and
expiry times in UTC and updates the status when the browser clock reaches
a boundary. Enabling a suspended holder leaves their access period in place.

**Each replacement covers both bounds.** To extend or shorten the
window, include the start again to keep it. Omitting one bound removes
it. To remove both, send `clear` alone beside the version. Read the window
before each change and replace the sample `date_updated` below with the
one you read. If another write intervenes, the server answers `Aborted`.
Read the new window before deciding whether to retry.

```sh
roster --as admin holder schedule @newco/guest \
  '{"date_updated":"2026-12-01T12:30:00.123456Z","date_started":"2027-01-01T00:00:00Z","date_expired":"2027-10-01T00:00:00Z"}'
roster --as admin holder window @newco/guest
roster --as admin holder schedule @newco/guest \
  '{"date_updated":"2026-12-02T15:30:00.654321Z","clear":true}'
```

Over the wire, grant `/roster.HolderService/Get` to inspect the window
and `/roster.HolderService/Schedule` to change it. Permission to edit a
profile alone cannot change the window. Ordinary tenant changes must
leave an active administrator without a scheduled end. Each successful
replacement goes on the trail.

Changing the window leaves a manual or SCIM suspension in place.
Lifting a suspension preserves the window. Expiry keeps the holder,
linked identities and audit history. Reopening an expired window requires
a fresh sign-in and fresh API keys. Moving the start into the future on
an active holder also ends their existing credentials. Extending a
still-active period before its deadline preserves existing credentials
within their own lifetimes. See [what happens at the boundary](../operating.md#holder-access-periods)
for active streams, caches, and tokens issued by another system.

## Stopping one

```sh
roster --as admin key list                  # both planes, with what each may call
roster --as admin key revoke 01a03322-…           # now, on whichever plane holds it
```

The `key revoke` CLI command calls `ApiKeyService/Erase`, which stops the key
and removes it from live reads. The trail keeps the erased row.

The holder's Keys menu offers two API actions. `Revoke` calls
`ApiKeyService/Revoke`, which keeps the row visible with its revocation time
and permanently rejects its token. `Erase` also removes the row from the list.

`Revoke` keeps the key's name taken, since the row stays; `Erase` frees it for
another key of the person's. Both name a key by reference, and are called by a
role that names them. A key ending **itself** is the third road, and names
nothing: `ApiKeyService/Renounce`, which any key of a tenant's may call whatever
its list names, ends the key the call was made with as `Erase` does --
`roster sign-out` (§ *Signing a terminal out*).

Alongside [the access window](#scheduling-holder-access), a role can grant
each of these actions separately.

| | |
| --- | --- |
| `HolderService/Disable` | they are not to sign in. Sessions, tenant keys and delegations they held stop working |
| `HolderService/Enable` | the other direction, and a separate grant on purpose |
| `HolderService/Invalidate` | everything issued **before now** is void. No undo, and no time to give — the server stamps it |

`Invalidate` is *sign out everywhere* as a **fact** rather than as a list: one
timestamp, which roster answers and each app compares its own sessions against.
There is no registry of live sessions here and there will not be. A link roster
minted for the person before it is void with them -- a recovery link, one that
deletes the account, one a front door handed a browser -- so a recovery
followed, which ends in a password issued, ends every link asked for before it.
So is a sign-in begun before it and waiting for its second factor. A link that
confirms an address is not, since it signs nobody in; what stops that one is
what stops every link -- the person suspended or erased, or their tenant closed.

**`Enable` lifts the suspension.** A suspension alone leaves sessions intact.
If the holder's window is open and the session is still valid, the same
cookie works again once the holder is enabled. If somebody else had access
to the account, use `Invalidate` before enabling it so that session stays
closed.

**`roster restore` does not bring them back.** Somebody erased cannot be
`Invalidate`d first -- no verb reads them -- so a restore does it itself: it
stamps the same moment in the write that brings the person back, and nothing
issued before it answers again
([operating.md](../operating.md) § "Destroying somebody, which an erase does not").

It ends **a terminal's sign-in**, which is a key and says it is one
(`ApiKey.sign_in`; § *A terminal, signed in from a browser*), and it
**deliberately does not touch any other API key**. A key is named, listed and
revoked one at a time; killing somebody's scripts silently under "sign out
everywhere" is an outage with nothing anywhere saying why. That is a second act
and it has a second name — `roster key revoke`, or `roster me revoke-key` for
your own. A restore is no different: a key of somebody erased answers again
with them, unless it was revoked while they were gone, which `roster key list`
and `roster key revoke` do for somebody erased as for anybody.

Each is a verb of its own on the CLI, and they are ordinary RPCs — remote with
a role that names them, local through `Ungated` like everything else:

```sh
roster --as admin holder disable @newco/alice     # and what they hold stops working
roster --as admin holder enable @newco/alice      # the other direction
roster --as admin holder invalidate @newco/alice  # everything issued before now is void
```

The server stamps the time — there is none to give, so a stale clock cannot
un-suspend anybody, and a suspension cannot lose a race with somebody editing a
profile. `roster --as admin holder signs-in @newco/alice` is the read beside them: how
somebody signs in, every key of theirs included, with no verifier anywhere in the answer. And
`roster sync watch` is where a stop can be seen landing — one line per event,
the same stream every app holds. It writes `roster: listening` to standard error
once the server has subscribed it: a change made after that line is heard, and
one made before it may not be. The line is about this stream and says nothing of
any app's.

The same shape holds for every other overlay verb, so there is nothing a
console can do that a terminal cannot: `roster holder reaches`, `holder search`, `tenant update`,
`host update`, `mail-domain update`, `connection update`, `email claim` and
`email confirm` are one line each in `cli/entity.go`, taking the request as
JSON the way the generated verbs do.

## Next

[permissions.md](permissions.md) — what somebody may do once they are in.
