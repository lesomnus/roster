# Profile providers

Each tenant can decide which display fields come from Roster, Slack or
GitHub. The built-in `roster` source reads the existing holder and portrait.
With no configuration it remains the only choice. Names, accounts, permissions
and pictures continue to work without a worker, a Slack workspace or a network
connection to any external directory.

The display view leaves the editable profile intact. A change of provider
does not link an account, verify an email, change a sign-in method, move a
holder between groups, or grant access. The stable identifier remains the
holder UUID. The account page and user console show the effective values and
the source of each field. A product can ask for the same view over the API.

## Original profile and first sign-in

A connection authenticates a person. On the first successful external
sign-in for a newly created holder, it can also supply a display name and
[picture](operating.md#a-picture-from-the-directory) for empty local fields.
The Login App and the account app share one initialization state per holder.
Even an empty result completes the attempt. Clearing a field later or
signing in with a second connection leaves the original intact.

Use the original Roster form to edit stored values with the usual permissions.
External values in the preview are read-only. Edit them at the indicated
source. For example, if a composition shows a Slack picture and a Roster
display name, editing the local picture changes the fallback. The display
name changes immediately. A directory can still overwrite fields it manages.

## Sources and choices

A deployment operator sets up Slack workspaces. A tenant administrator
can also create shared GitHub and composed providers and set the default.
A holder can follow that default, choose the built-in profile, or select a
shared or personal provider. The tenant lists the kinds allowed for personal
definitions in `personal_types`. An empty list disables personal definitions.
An administrator may configure a provider without making it the default.

A composed profile can set a base and override individual fields. For each
rule the first nonempty source wins. The fields are `display_name`, `portrait`,
`time_zone`, `locale`, `title`, `department` and `employee_no`. Select sources
by stable provider UUID or `roster`. The base `default` on a private composition
tracks the tenant's current default. References to another tenant, to another
person's private provider, or in a cycle are refused.

The tenant's enforced fields take precedence over every personal selection.
If all their configured sources are empty, the original local value is used.
Only a tenant policy or the local directory can supply title, department
and employee number. SCIM continues to manage the fields it writes.
An uploaded local portrait counts as present even without a picture URL.

## Refresh

A provider reading Slack or GitHub uses a snapshot refreshed by
[the operator's sync command](profile-sync.md). Resolving a display profile
reads local data. A confirmed missing value permits a fallback. A temporary
outage retains the last successful observation. A sign-in never queries
Slack for a picture or name.

## Example tenant

This [resource file](operating.md#declared-rows) selects a Slack display name
and picture where available. Erin may choose a different personal picture.
The department and employee number always come from the local record,
including any values supplied by SCIM.

Save the following as a separate `resources.yaml`. The main deployment
configuration takes file paths in its `resources` list.

```yaml
resources:
  - kind: Tenant
    alias: studio
    config:
      profile:
        default_provider: 018f9a75-0000-8000-8021-000000000002
        personal_types: [slack, github, composed]
        enforced:
          - field: department
            providers: [roster]
          - field: employee_no
            providers: [roster]
  - kind: ProfileProvider
    tenant: studio
    id: 018f9a75-0000-8000-8021-000000000001
    alias: office
    name: Office Slack
    spec:
      kind: slack
      slack_secret_ref: env:STUDIO_SLACK
  - kind: ProfileProvider
    tenant: studio
    id: 018f9a75-0000-8000-8021-000000000002
    alias: company
    name: Company profile
    spec:
      kind: composed
      base: roster
      rules:
        - field: display_name
          providers: [018f9a75-0000-8000-8021-000000000001, roster]
        - field: portrait
          providers: [018f9a75-0000-8000-8021-000000000001, roster]
```

Use distinct provider IDs across the deployment. In the file, list the
tenant, its sources and then the compositions that reference them. Fields
declared by the deployment stay under its control. The operator supplies
the Slack app reference on each shared Slack provider.

When a tenant permits personal Slack definitions, a holder selects an
available shared workspace in the editor. A private definition records the
shared provider UUID in `spec.slack_provider`. It cannot supply a deployment
credential. A person may also select the shared provider directly.

On an initialized deployment, review the plan before applying the file.

```sh
roster resources apply --file resources.yaml --dry-run
roster resources apply --file resources.yaml
```

The example authorizes personal GitHub providers. These use the holder's
existing verified link on the `github` connection. A person cannot supply
a handle to fetch another member's profile. A composition may use the
new provider's UUID for `portrait` and set its base to `default` to follow
the tenant's other choices. Preview before selecting it. Resetting the
choice keeps the definition for later use.

## Operate it

After applying the resources, run a [sync pass](profile-sync.md) on the
deployment. [Slack notifications](profile-events.md) can trigger an earlier
refresh. A linked account, a verified email address and a display provider
are separate records. Removing the association retires its observation.

```sh
roster --as admin profile sync --tenant studio --email-domain example.org
roster --as admin profile-provider resolve -o json @studio/erin
```

With a client authenticated as a holder, these commands show the available
providers, save a personal definition, preview a choice and return to the
tenant default. A credential restricted to specific methods must include
the corresponding personal RPCs.

```sh
roster me profile get -o json
roster me profile save -o json '{"name":"My workspace","spec":{"kind":"slack","slackProvider":"018f9a75-0000-8000-8021-000000000001"}}'
roster me profile save -o json '{"name":"My GitHub","spec":{"kind":"github"}}'
roster me profile preview -o json roster
roster me profile choose "roster"
roster me profile reset
```

Replace `roster` in the preview and choice commands with the returned
provider UUID to use a saved definition. Update a definition with
`roster me profile save`, its ID, the exact version from `dateUpdated`,
the desired name and complete specification. Use `roster me profile erase`
with the personal provider UUID to remove it.

## What clients read

- `ProfileProviderService/Mine` returns the current holder's choices,
  policy, selection and resolved view. Use `preview` with a UUID, `roster`
  or `default` for a read-only preview. `Choose`, `SaveMine` and `EraseMine`
  always derive ownership from the caller.
- `ProfileProviderService/Resolve` reads the display values of a specific
  holder with permission to do so. The actor and tenant of a read about
  another holder are recorded. The directory's original values stay
  available via `HolderService/Get` and `HolderService/List` for editing
  and provisioning.
- `MeService/Get` exposes the effective name and, where configured, the
  effective view. A new ID token requested with [profile scope](login.md)
  can contain the resolved name, picture URL, time zone and locale.
  Already issued tokens retain their original claims.
- `ProfileProvider` and `ProfileSource` are Payday entities. A source
  belongs to one holder and one provider. Only the deployment worker
  manages observations. Provider changes leave the original Holder
  profile and portrait available even when a remote value is cleared.

## Upgrading

The old `config.profile.fill` and `config.profile.slack` settings have
been retired. Old resource files containing them fail validation before
application. The previous sign-in setting could refill blanks on later
visits. Initialization is now automatic and limited to **new holders**.
Every holder present at upgrade is treated as initialized, including any
pre-created accounts that have never signed in. Existing local data stays
in place. Roster cannot reliably distinguish a copied value from one a
person entered.

1. Back up the database, files and declarations together. Record the old
   Slack environment variable reference before changing tenant settings.
   Pause refresh jobs and stop old writers, including the front doors.
2. Remove both retired keys. When Slack was used only for copying at login,
   no replacement is required. Keep the existing default and enforced rules.
   Adding a shared Slack source and running sync can send verified addresses
   for the whole tenant to Slack. Review that scope before enabling it.
3. For a shared Slack provider that previously inherited the tenant setting,
   keep its ID and alias. Move the same `env:NAME` reference to
   `spec.slack_secret_ref` on that provider as in the example above.
   For a provider managed through the CLI, update its definition as the
   deployment operator. Personal definitions with no workspace must be
   rebound by their owner to a shared provider. Roster never guesses which
   workspace to use. Until connected, affected fields use their fallbacks.
4. Migrate the schema using the new binary before a declaration dry run.
   With `db.migrate` enabled, applying a separate file containing
   `resources: []` with `roster resources apply --file empty.yaml`
   prepares the schema. Review the dry run, apply the corrected file
   and compare resolved profiles before restarting synchronization.
5. For rollback, restore the matching backup and declarations with the
   previous binaries. Keep the workers paused until the settings agree.

To rehearse the change in an isolated SQLite deployment, run
`./scripts/profile-upgrade.sh BEFORE NOW`. Each directory needs a
`roster` binary. The earlier version must already support profile providers.
The rehearsal uses a dummy environment reference and makes no Slack calls.
