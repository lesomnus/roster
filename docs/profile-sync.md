# Refreshing display profiles

After defining a Slack or GitHub provider, run a pass on the box that
holds the deployment configuration. A tenant with no external providers
requires no job. Profile refresh runs independently of signing in.

```sh
roster --as admin profile sync --tenant acme --email-domain example.org
```

Use this command as a scheduled job, or append `--interval 6h` to run
immediately and wait six hours between completed passes. Run one worker
per tenant. Each pass opens the same recorded local connection as the
entity commands and checks the operator again. When the configuration
also names a remote client, explicitly select the local database with
`--HAL`. The operator and credentials belong to the deployment.

Each shared source applies to active people in the tenant. A personal
source applies only to its owner while the tenant permits that kind.
The worker updates the separate snapshot for that person and provider.
It leaves the editable profile, portrait, SCIM fields, sign-in links,
email verification and permissions alone.

## Slack

Create a shared Slack provider for each workspace. Set
`spec.slack_secret_ref` on each shared definition to the deployment's
`env:NAME` reference for a token with `users:read` and `users:read.email`
in that workspace. Make those environment variables available to the
worker. Never put a token in a provider definition.

A personal Slack definition selects one of the tenant's shared Slack
providers by its canonical UUID in `spec.slack_provider`. It has no
credential of its own. A missing selection or a removed shared definition
disconnects that personal source. Each refresh checks the holder's
ownership and the tenant's current policy before looking up the member.

The first [lookup by email](https://docs.slack.dev/reference/methods/users.lookupByEmail/)
uses the earliest verified current address in the specified domain.
The domain is exact and lowercase. Choose it when people also keep
personal addresses, since Slack receives the address for this lookup.
Omitting the flag considers all verified addresses.

After the first match, the worker remembers the email row, workspace
and Slack member ID. It reads [that member](https://docs.slack.dev/reference/methods/users.info/)
and checks the same verified address and workspace at each refresh.
It uses the display name, falling back to the real name, a custom
portrait URL, time zone and locale when available. Shared providers
can also supply the title. The worker reuses a lookup for a holder's
shared and personal definitions in the same workspace, keeping the
title on the shared source only.

After the initial pass, [Slack profile events](profile-events.md) can
trigger a refresh for the associated workspace and member. The event
listener accepts one configured team. Scheduled passes cover all the
tenant's workspaces, new people and missed notifications.

## GitHub

The holder must already have a linked account at a connection whose
issuer is `https://github.com`. The connection defaults to `github`.
Shared providers can name a different alias for that issuer. A unique
link is required. Only the numeric subject of that link is sent to
[GitHub's public user endpoint](https://docs.github.com/en/rest/users/users#get-a-user-using-their-id).
No credential of the person's is sent. Only the public name and avatar URL
are used. A change of GitHub login name preserves the numeric ID.

GitHub allows a caller with no credential
[60 requests an hour](https://docs.github.com/en/rest/using-the-rest-api/rate-limits-for-the-rest-api)
from one address, and one with a token 5,000. A tenant whose GitHub sources
apply to more linked people than that gives the worker a token of the
deployment's with `--github-token-file <path>`. The token needs no scope,
since what is read is public. The worker sends it to `api.github.com`
alone, and no provider definition can name one. A token GitHub refuses
fails the GitHub pairs of the pass and keeps their snapshots.

## Missing values and errors

An empty field in a successful response clears that field in the
snapshot, so the next source in the composition can supply it. The
worker retains only HTTPS portrait links on the provider's image hosts.
An inactive holder, missing link, removed verification, changed address,
different workspace, revoked integration or confirmed missing account
clears the snapshot. A later pass can make a fresh association from
the current verified or linked data.

A temporary service or configuration failure preserves the previous
snapshot. The command reports counts of updated, cleared, unchanged and
failed pairs without printing profile data. A single pass with failures
exits unsuccessfully. In interval mode the next pass retries.

When a provider answers that its limit is reached and asks for a wait of
a minute or less, the worker waits and sends the request once more. Any
other limit, or a second one, pauses that integration for the rest of the
pass, and the pairs not asked about are counted failed.

In interval mode people with no snapshot whom this worker has not asked
about yet go first. Each integration then goes on where its limit stopped
it in the last pass and comes round to the start, so everybody is reached
across passes. Somebody whose first request failed waits for their turn
in that round.

A single run has nowhere to remember either. It exits unsuccessfully when
it meets a limit, and the next one begins at the start and asks first
about everybody with no snapshot, those a provider has nothing for among
them. A tenant that meets a limit in every run wants `--interval`, or for
GitHub a token.
