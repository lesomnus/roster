# Refreshing display profiles

After defining a Slack or GitHub provider, run a pass on the box that
holds the deployment configuration. A tenant with no external providers
requires no job. The existing sign-in setting that fills blank fields works
independently.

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

Give the worker access to the Slack token through an `env:NAME` reference
set by the deployment on the shared provider or in the tenant's profile
settings. A personal Slack source always uses the tenant setting. Scope
the integration to the intended workspace with `users:read` and
`users:read.email`.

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
can also supply the title.

After the initial pass, [Slack profile events](profile-events.md) can
trigger a refresh for the associated workspace and member. Keep a
scheduled pass for new people and missed notifications.

## GitHub

The holder must already have a linked account at a connection whose
issuer is `https://github.com`. The connection defaults to `github`.
Shared providers can name a different alias for that issuer. A unique
link is required. Only the numeric subject of that link is sent to
[GitHub's public user endpoint](https://docs.github.com/en/rest/users/users#get-a-user-using-their-id).
No sign-in credential is sent. Only the public name and avatar URL
are used. A change of GitHub login name preserves the numeric ID.

## Missing values and errors

An empty field in a successful response clears that field in the
snapshot, so the next source in the composition can supply it. The
worker retains only HTTPS portrait links on the provider's image hosts.
An inactive holder, missing link, removed verification, changed address,
different workspace, revoked integration or confirmed missing account
clears the snapshot. A later pass can make a fresh association from
the current verified or linked data.

A temporary service or configuration failure preserves the previous
snapshot. A rate limit pauses further requests to that integration for
the rest of the pass. The command reports counts of updated, cleared,
unchanged and failed pairs without printing profile data. A single pass
with failures exits unsuccessfully. In interval mode the next pass retries.
