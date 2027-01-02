# An app's command line

A person signs in to an app at a terminal the way they sign in to it anywhere,
and the app writes none of it. It mounts a command and says its server's address;
its server says, in one document, where its people sign in. Which ways there are,
what each asks, what is kept and how it ends are roster's.

```console
$ widget auth login
Sign in at Contoso (sso.contoso.com):

  1  with a password, here
  2  in a browser: entra, a security key or any other way

Which [1]: 
Name or address: erin
Password: 
Code from your authenticator app: 
signed in as erin
```

There is a line for what is carried out at the terminal, a password, and one for
the browser, which names what is there: whichever of those it is, the person
picks it on the sign-in page. Enter takes the first. Where the tenant offers no
password a browser is all there is, and nothing is asked: `login` opens one on
this machine, as `--browser` does, or shows an address and a code to approve
anywhere, as `--device` does, where there is none to open, as over SSH.

## What the server says

One document, at `/.well-known/roster-terminal`, by a handler on the standard
library alone:

```go
way := terminal.Way{
	Issuer:   "https://sso.example.com", // where there is an issuer
	ClientId: "widget-cli",              // a public client of it
	Audience: "urn:widget:api",

	Account: "https://account.example.com", // the tenant's account app, and
	App:     "widget",                      // the app's alias in the tenant
}
if err := way.Check("widget-web", "widget-server"); err != nil {
	return err
}
mux.Handle(terminal.WayPath, way.Handler())
```

Call `Check` at startup. Give it the deployment's **other** OAuth client
IDs, including any used for browser sign-in. With only the terminal client,
call `way.Check()`. The terminal needs its own public client ID, and the API
audience must differ from every client ID. The extra names stay on the
server and grant no access. An API accepting only the terminal uses
`ClientIDs: []string{way.ClientId}` in `relying.ApiConfig`.

Either half may be left out. With an issuer a plain sign-in ends with the
issuer's access token, and a refresh token that renews it. With none it ends with
a key of roster's for the app, which says it is a sign-in, names no method and
lasts ninety days. With both, the account app is for a sign-in that is narrowed (`--allow`):
an issuer's token is not narrowed to methods. An app with several tenants answers
by the request, with `terminal.WayOf`. Check each tenant's settings with
its own client IDs when loading them. Both handlers check the document
before replying, and `terminal.AskWay` checks it on receipt.

What the terminal then calls the server with, either of the two, the server reads
with one handler, `relying.Api`, as the person who signed in
([relying-app.md](../relying-app.md) § *A server called from a terminal:
`relying.Api`*). What they may do there is `reach`'s to answer
([apps.md](../apps.md) § *Asking it: `reach`*).

It is roster's document and not payday's (`authoidc`'s), which names an issuer
and nothing else: its reader refuses one that names none, and a deployment with
no issuer is one that signs people in too.

At a deployment, the account app's road needs `account.terminal`, which is off
unless it is said ([ways-in.md](ways-in.md#a-terminal-signed-in-from-a-browser)), and the issuer's a
public client ([login.md](../login.md#a-command-line)).

### `GET /.well-known/roster-terminal`

The document, for a server that writes it some other way and for a client that is
not `signin`. It is answered to anybody, as JSON, and to `HEAD` too. A field left
out is absent, and one a reader does not know is to be passed over. It names an
issuer or an account app, or both.

| field | what it is |
| --- | --- |
| `issuer` | the address of the issuer, `https` |
| `client_id` | the public client a terminal is there; always with `issuer` |
| `audience` | the API identifier, required with `issuer` and distinct from each client ID |
| `scopes` | one OAuth scope per entry, only with `issuer`. Omit for the client's defaults |
| `account` | the address of the tenant's account app, `https` |
| `app` | the app the key is for, by its alias in the tenant; always with `account` |

| status | words | when |
| --- | --- | --- |
| `404` | `nobody signs in from a terminal here` | an empty `Way` disables sign-in |
| `405` | `GET or HEAD` | any other method |
| `500` | `where a terminal signs in could not be read` | lookup failed or the settings are incomplete or invalid |

Use HTTPS for both addresses. HTTP works on `localhost` and loopback IPs.
Paths are allowed. Leave credentials, queries and fragments out. Client
IDs, the audience and the app alias must contain no whitespace.
`terminal/waycontract_test.go` holds this section to `terminal.Way`.

## Mounting it

```go
app.Commands = append(app.Commands, authcmd.NewCmdAuth(func(ctx context.Context) (*authcmd.Auth, error) {
	a, err := authcmd.New("widget", server)
	if err != nil {
		return nil, err
	}
	a.Who = func(ctx context.Context, cred credentials.PerRPCCredentials) (string, error) {
		// Ask the app's own server who this is, and answer what to call them.
	}

	return a, nil
}))
```

and the app's other commands dial with `a.Credentials()`. `examples/widget` is the
whole of an app so made, its server and its command line. `Who` is worth its few
lines. An identity store signs in everybody it knows, which is more people than
the app does: with it a sign-in is done when the server has taken it, and undone
when the server refused it (`Unauthenticated`, `PermissionDenied`). Where the
server could not be asked, the sign-in is kept, since it has ended the one it took
the place of by then, and `login` exits 7 and says that `auth status` asks again.
`--json` answers `unconfirmed` (§ *With nobody at it*).

A token kept with `--with-token` before it gives way once the server has taken the
sign-in, and not before: it cannot be had back from here. Until then both are
kept, the commands are sent with the token, and `login` says so. `auth status`
asks about the sign-in, not the token. Taken, the token is removed. Refused, the
sign-in is undone, the token is left as it was, and it exits 4. Not asked again,
nothing changes and it exits 7. While `<APP>_TOKEN` is set, `status` speaks of that
and leaves both. `--with-token` ends the sign-in before it keeps the token, and
where a key could not be ended it keeps nothing.

With nobody signed in, `auth status` exits 4 and says so in its own words, with
the command that signs in: ``not signed in; `widget auth login` signs in``. An
app that takes a token alone is told ``not signed in; `widget auth login
--with-token` takes a token``, and one that keeps nothing `not signed in` and no
more. A sign-in the issuer will not renew is said the same way. `--json` answers
`signed_out` with no `error` in each (§ *With nobody at it*).

**A key can be valid without permission to call the method `Who` uses.**
For a key supplied through `--with-token`, a key made here or the token in
`<APP>_TOKEN`, only a `PermissionDenied` carrying payday's
`METHOD_NOT_GRANTED` means the server took the credential and could not
answer who it belongs to. Pass through that reason only for the caller's
own credential. Strip it from failures of calls the server makes with its
own credentials. Other refusals, including a tenant outside the grant,
remain failures. A refused paste leaves the previous credential in place.

### When there is no sign-in this time

An app may be run where it cannot make a sign-in: with no server address
configured, or with one that is not `https`. It leaves `SignIn` nil and says why
in `NoSignIn`, and returns no error, so that `status`, `logout` and
`login --with-token` go on working:

```go
if !strings.HasPrefix(server, "https://") {
	return &authcmd.Auth{
		TokenFile: tokenFile, // one for each server
		Env:       "WIDGET_TOKEN",
		NoSignIn:  fmt.Sprintf("needs the server's HTTPS address (WIDGET_SERVER=https://host); %q is not one", server),
	}, nil
}
```

```console
$ widget auth login
widget auth login: there is no sign-in here: needs the server's HTTPS address (WIDGET_SERVER=https://host); "localhost:50051" is not one; --with-token still takes a token made elsewhere
```

It exits 2. Where the app keeps no token, `--with-token` is not named. `status`
says the same reason where nobody is signed in, and exits 4 as ever. With
`NoSignIn` empty a nil `SignIn` is an app that takes a token alone, and `login`
says that. Beside a `SignIn` it is not read.

### An app that knows where its people sign in

Where a person signs in is the server's word, and a password is sent there. A
server that is not the one they meant -- an address mistyped, or taken from a
message -- can name an account app of its own, or the real one and another app of
it, whose key it is then handed. An app that is built for one deployment, or is
told its tenant's addresses, says them, and an answer that names anything else is
refused, exit 6, before anything is sent to where it names:

```go
a, err := authcmd.New("widget", server, authcmd.Pinned(terminal.Way{
	Issuer:   "https://sso.example.com",
	ClientId: "widget-cli",
	Audience: "urn:widget:api",

	Account: "https://account.example.com",
	App:     "widget",
}))
```

It is `Pinned` in `signin.Config` for an app that draws its own, and
`signin.ErrElsewhere`. A field that is set is held to the answer's and one left
out is not, but for the two addresses: with one of them pinned, a sign-in that
would go by the other is refused until that is pinned too. Pin what goes with an
address as well, the client and the audience, or the app: they say what the
credential is good for. The price is that a deployment that moves its issuer or
its account app needs a new build of the command line. An app that anybody may
deploy pins nothing.

Pinning does not say the server is the right one. What it answers is no secret, and
one that repeats the right answer is sent the credential the sign-in ends with. The
address of the server is the app's configuration or the person's own, never a
link's, and `https` holds it to that name.

The host `login` shows, `Sign in at Contoso (sso.contoso.com):`, is where what is
typed after it goes: the account app's, or the Login App's that the issuer sent
the terminal to. It is for a person who knows the name to notice one they do not.
Nothing checks it, the name before it is whatever that host calls itself, and
where nothing is asked nobody is shown it: with `--user` and `--password-file`,
or on the way to a browser with no question before it.

`authcmd.NewCmdLogin`, `NewCmdLogout` and `NewCmdStatus` are the three apart, for
an app that wants them elsewhere in its tree. A process exits with
`pdcmd.ExitCode(err)`.

## With nobody at it

Everything `login` asks can be said ahead. Where standard input is no terminal it
asks nothing: what is missing is refused, by the flag's name.

| | |
| --- | --- |
| `--user NAME` | sign in here, as this name or address |
| `--password-file PATH` | where the password is; `-` is a line of standard input |
| `--code-file PATH` | where the second proof is; `-` is the next line |
| `--code-name NAME` | which of the person's authenticator apps it is from, where they have several |
| `--recovery` | that proof is a recovery code |
| `--agree` | agree to what the issuer asks for the command line. Without it, and with nobody to ask, no password is sent |
| `--browser` | a browser on this machine |
| `--no-browser` | the same, with its address printed and nothing opened |
| `--device` | a code to approve in a browser anywhere |
| `--no-wait`, `--wait SECONDS` | the same in two runs, for an agent whose person sees what a command said once it has ended |
| `--with-token` | a token made elsewhere, on standard input |
| `--allow METHOD`, `--scope TEXT` | end with a key for these methods alone; `--scope` is the app's to read. Where they do not name the method `Who` calls, the server takes the key and refuses that one method, `METHOD_NOT_GRANTED`: it is signed in, and the person is told that the app itself was not asked about them. Any other `PermissionDenied` is the app's no, and the sign-in is undone. **The app's server is on the payday of this roster before its command line signs anybody in narrowed**: one from before that reason refuses the method without it, which is read as a no, exit 4 |
| `--name NAME`, `--days N` | what the key is called in the person's list, and how long it lasts. A name is one sign-in's: signing in again under the name of one that has ended -- signed out, signed out everywhere, past its end -- works, and under the name of one that has not it is refused after the proof (exit 1). Where the sign-in kept here has the name, that is said on standard error before anything is asked, since only the account app knows whether it has ended. The refusal says which it is: the sign-in kept here, which is signed out first or `--name` left out, or a key of theirs this machine does not keep, for which another `--name` is said or it is left out. Left out, a name is made up that is another each time |
| `--json` | what came of it, as one object |

**Named method sets.** The app can give `--allow` a short name for a
list of RPCs. Set `MethodSets` on the `authcmd.Auth` your command returns.
For example, [widget](../../examples/widget/widget.go) lets somebody ask
for `widget auth login --allow read`.

```go
a.MethodSets = map[string][]string{
    "read": {"/widget.WidgetService/Me", "/widget.WidgetService/List"},
}
```

Use exact method names inside a set. Combine sets and individual methods
by repeating `--allow`. The CLI removes duplicates, shows the expansion
on standard error and requests those methods from the account app. An
unknown or empty set, a nested set or a pattern in a set stops the command
before sign-in. A later `--wait` with no new options resumes the original
list even if the app has changed its definition.

The person must hold every requested method. A pattern supplied directly
still needs one grant covering that pattern. Adding a method to a set does
not change an existing key. A deployment that only offers the issuer needs
the account app as well for these narrowed sign-ins.

A password is never a flag's value, which is in the shell's history and in `ps`.
An authenticator app is set up only where standard input is a terminal and so is
standard error, where its secret and its recovery codes are written: with
`2>>login.log` they would be kept in the file, and `login` exits 6 instead.
`<APP>_TOKEN` is ahead of anything kept, for one command or for automation, and
`login` refuses while it is set.

`status` in the object `--json` prints, of `login` and of `status`, is one of
these. `error` is beside each that did not exit 0, but for a `pending` and for
nobody being signed in to begin with, unless the app says why there is no sign-in
(`NoSignIn`).

| `status` | exit | |
| --- | --- | --- |
| `signed_in` | 0 | and the server took it, where the app asks its server (`Who`). `account` is who the app said it is; without it the app was not asked about the person, since it gave no `Who` or the key may not call what it asks |
| `unconfirmed` | 7 | a credential is kept, and the server could not be asked whether it takes it: the one in `waiting` where that is there, and what the commands are sent with where it is not. `login` has signed the person in and is not to be run again; `status` asks again |
| `pending` | 0, 7 | `login` began with `--no-wait`, approval is pending, or an approved request is waiting for the issuer to deliver the login |
| `signed_out` | 4 | of `status` alone: nobody is signed in, or the server says the sign-in has ended |
| `failed` | any but 0 | `login` kept nothing, or says that what it kept could not be ended; `status` found what is kept refused by the server, or not to be read |

After approval, a temporary issuer failure returns `pending` with only
`expiresAt` beside it and exits 7. Run `auth login --wait 60` before that
time to continue without entering the password or user code again.

For a kept token that cannot call `Who`, `auth status --json` reports

```json
{"status":"signed_in","source":"token","methodNotGranted":true}
```

There is no `account`. This establishes neither membership in the app nor
permission to call any other method. A pasted token can allow no methods
at all. When the app supplies no `Who`, both `account` and
`methodNotGranted` are absent.

`source` is what the next command is sent with: `env`, `token`, `issuer` or `key`.
`login` says it of a sign-in it made, `signed_in` and `unconfirmed`. `waiting` is
beside it only where a sign-in is kept behind a token until the server has taken
it, and is an object with the sign-in's own `source`, `expiresAt` and the rest of
what `status` says of one:

| `unconfirmed` with | the next command is sent with |
| --- | --- |
| `"source": "key"`, no `waiting` | the sign-in, which the server has yet to take |
| `"source": "token"`, `"waiting": {"source": "key", …}` | the token kept before, until the server has taken the sign-in |
| `"source": "token"` or `"env"`, no `waiting` | that token, of `status` alone; no sign-in waits |

| exit | |
| --- | --- |
| 0 | signed in; for `status`, somebody is |
| 1 | it failed, or the person said no; a file on this machine that could not be read or written is a failure |
| 2 | the line is wrong, or an answer was needed and nobody is there to give it |
| 4 | refused: a wrong password or code, an address that signs in through its directory, a server that did not take the sign-in, nobody signed in. Where the sign-in it did not take could not be ended after, it is 4 still, and the words say so and what ends it: `logout` again, or the person's own list of keys |
| 6 | not a way in here: no password, no terminals, a second proof a terminal cannot carry out or has yet to be set up, a server that names somewhere to sign in that the app did not pin |
| 7 | no answer yet: a sign-in still pending, too many tries, nobody reached; a sign-in kept that the server could not be asked about (`unconfirmed`) |

## What is kept

By default, `auth login --with-token` saves a separate token for each
server in `<user config dir>/<app>/token-<digest>`. The digest is SHA-256
of the exact server address, including its path and port. Switching back to
that address selects its token again. `auth logout` removes the pasted
token for the selected server. An app that overrides `Auth.TokenFile`
must choose a separate file for each server itself.

The old file `<user config dir>/<app>/token` identifies no server. The auth
commands warn on standard error and leave it untouched. Sign in again at
the intended server, then remove the old file. An explicit `<APP>_TOKEN`
still takes precedence for any server. Set it only for the intended command.

An app whose earlier version signed people in with payday's
`authoidc.Terminal` left that login in `<user config dir>/<app>/login.json`:
the issuer, the client, an access token and, as a rule, a refresh token. An app
that never used it has no such file. `auth login`, once the server has taken the
sign-in, and `auth logout` end it where it is of the issuer and client of the
sign-in kept here. The file is removed, that issuer is asked to revoke its
tokens, and standard error says whether it took the revocation. Any other file
is left as it is, with nothing sent anywhere, and warned about: one of another
issuer or client, one that does not read, and any where the sign-in kept here is
a key or there is none. What ends such a login is signing out with the earlier
version, revoking the app under *Connected apps* at the account page, or signing
out everywhere; the file is then removed by hand. `auth status` only warns.
Standard output and the exit code are the same with the file as without it.

`authcmd.New` sets that default path, and no other is looked for. An app that
kept the login somewhere else sets `Auth.FormerLoginFile` to it, and an empty one
turns all of this off. A login of another issuer or client is never ended here,
and the empty `.lock` file beside it stays. Whether this stays past v1.0.0 is for
[#273](https://github.com/lesomnus/roster/issues/273) to decide.

`<user config dir>/<app>/sign-in.json`, readable by the person alone, and two
files beside it: the issuer's tokens, and a sign-in begun and not finished. It is
one sign-in for one server, and is presented to no other. Signing in again ends
the one before, once the new one is kept: a key at the account app, and the
issuer's tokens by revoking them there, which ends that one grant and not the
new one. If revocation is unconfirmed, or the old login belongs to a
different issuer or client, the new sign-in succeeds with a warning on
standard error. The previous grant may remain valid until it expires.

A sign-in that was made and cannot be written here is ended where it was made, and
`login` exits 1. Where that fails too it says so, with the key to remove from the
person's list or the issuer that was not told.

If the issuer has already exchanged a device code and checking or saving
the new login fails, start a new sign-in. A temporary issuer error before
that exchange leaves the request available to `login --wait 60`. If the login
was saved but removing the pending request failed, the command warns and
uses the new login.

`logout` ends the sign-in where it was made. The issuer's tokens are removed here
first and then revoked there, and it says when the issuer was not told, since what
was not revoked is good until its own end. A key is ended at the account app
first: where that could not be asked, the key may be alive and is kept, and
`logout` exits 7 to be run again.

A sign-in is ended elsewhere too: by the person signing out everywhere, by their
password being changed, by the key being removed at their account page. What is
kept here does not hear of it, and `status` asks the server where the app gave a
`Who`: it then says the sign-in was ended and to sign in again, exits 4, and
answers `--json` with `signed_out` and that sentence in `error`. An account that
is let in nowhere just now is `failed`, and is told that signing in again does not
help.

## Drawing your own

`signin` is everything above but the asking and the printing, and a test holds it
to that: it names no standard stream and opens no browser it was not handed the
function for.

```go
c, err := signin.New(signin.Config{Server: server, File: file})
in, err := c.Open(ctx, signin.Asking{})

ways, err := in.Ways(ctx)                     // Way.Here is what a terminal can carry out
step, err := in.Password(ctx, name, password) // and step.Next is what is asked next
step, err = in.Prove(ctx, signin.Totp, "", code)
step, err = in.Agree(ctx, yes)                // the person's word, and never assumed

code, err := in.Browser(ctx)                  // an address and a code to show
err = in.Wait(ctx, time.Time{})               // now, or in a later run after c.Resume()
```

| `step.Next` | |
| --- | --- |
| `Done` | signed in, and kept |
| `Prove` | one of `step.Factors`. One that is not `Here`, a security key, is a browser's |
| `SetUp` | an authenticator app to add, from `step.SetUp`; its first code is a `Prove`. The recovery codes are good after it, so they are shown after it -- and after a `*signin.Proved` from it too, which is the code taken and a step after it refused: the app is the person's then |
| `Agree` | `step.Client` asks to act as the person, for `step.Scopes` |

A wrong code is `ErrCode`, and what is asked after it is the password: the two
are one attempt, which is what a lockout counts. `ErrPassword`, `ErrNoPassword`,
`*TooMany`, `*Routed` and `ErrTerminalOff` are the refusals a person is told
apart. Every name in an answer was chosen by somebody else: take the control
characters out before printing one. `in.Tenant` is what the far side says it is,
and `in.Host` where it is -- the account app, or the issuer's Login App, which the
password and the code are sent to -- known once `Ways` was asked; `login` shows
both before it asks anything. `Ways` answers each directory apart, with its name
and its address; `login` puts them all on the browser's line, by name alone.

When `SignIn.AwaitingIssuer` is set, it gives the expiry of a request
already approved. Resume with `Wait`. After a successful issuer login use
`SignIn.Replacement` and `SignIn.PendingCleanup` to tell the person about
any remaining cleanup.

`*signin.Client` is a `pdcmd.SignIn`, so `pdcmd.Login{SignIn: c}` is what the
app's commands are sent as, with a token and a variable ahead of it.
