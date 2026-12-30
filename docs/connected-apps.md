# Connected apps

Open **Connected apps** in the account app or under **You** in the user
console. An administrator with access can open the same section on a
holder's details page. **Manage apps** requests a fresh list from the
issuer. The **Keys** table continues to show Roster API keys.

Each row represents one OAuth client at the displayed issuer. Two sign-ins
to the same command-line app on different computers can appear together.
Check the client ID before revoking access. The issuer chooses the name
and a name can be shared by more than one client.

## What revocation does

- **Revoke** ends this holder's grants for the selected client across
  devices. The other clients keep their grants.
- **Revoke all app access** applies to every client for this holder at
  the displayed issuer, including grants absent from the list.
- The confirmation names the issuer and the affected account. A successful
  operation refreshes the list. If a request times out, check the list or
  ask the issuer before assuming the operation failed.

With Hydra, [revoking consent](https://www.ory.com/docs/oauth2-oidc/revoke-consent)
prevents further refresh using the revoked grant. An already issued JWT
can still work at an app that checks it locally until the token expires.
Existing browser sessions and a product's own cookies can survive.
Signing in again may create a fresh grant, sometimes without another prompt.
To prevent future sign-in, change the
[client admission policy](operating.md#granting-and-withdrawing-client-access).
For a broader sign-out, see [the Login App](login.md).

## Enable the integration

Configure the Roster server that serves the data plane and the admin
console. Use the public identifier of the issuer that uses the Roster
holder UUID as its subject. The first adapter supports one Hydra issuer
per deployment. A deployment with no `grants` block makes no issuer calls
for this feature and hides the section. The Login App keeps its own
configuration and can run separately.

```yaml
grants:
  issuer: https://sso.example.org
  hydra:
    admin: http://hydra:4445
```

The corresponding environment variables are `ROSTER_GRANTS_ISSUER` and
`ROSTER_GRANTS_HYDRA_ADMIN`. An authenticated control plane
(`control.db.driver`) is required. Use a private connection to the
administrative endpoint. A dedicated proxy can restrict access to
`GET` and `DELETE` on `/admin/oauth2/auth/sessions/consent`.
The optional `grants.hydra.header` map supplies fixed headers to that
proxy. Header values are redacted by `roster config`. Keep credentials
out of URLs. The browser never needs access to the administrative endpoint.

The issuer setting is an identifier shown to the user. The operator must
pair it with the right admin URL. Roster contacts only the configured
admin endpoint. It never discovers one from an OAuth client's metadata.
The standard Login App can continue to process sign-in and sign-out even
when this integration is disabled.

## Permissions and upgrades

The default [self-service role](usage/permissions.md#what-somebody-does-to-their-own-account)
in new tenants includes both methods for the caller's own holder. An
upgrade preserves existing roles. Review the role in each existing tenant
and add the methods you want to allow. The following example enables both for an existing tenant.

```sh
roster --as admin role get @studio/self-service
roster --as admin role widen @studio/self-service '{"methods":["/roster.HolderService/ConnectedApps","/roster.HolderService/RevokeGrant"]}'
```

Grant just `HolderService/ConnectedApps` for read-only access. A role
cannot broaden a delegation that was already issued. Sign in to the
updated account app again for a fresh delegation. Credentials restricted
to an explicit method list must allow the corresponding calls too.

For another holder, the tenant's caller needs the requested methods and
permission to read how that person signs in across the tenant. Revocation
also checks whether the caller can reach that holder under the rules for
managing credentials. Control-plane operators manage customer holders
through the admin listener. Machine accounts and operator identities
are outside this inventory. The server records the subject through the
[access record](operating.md). The external operation has no Roster
entity mutation for a row admission hook.

## What Hydra can report

Hydra's [list of consent sessions](https://www.ory.com/docs/network/hydra/reference/api/list-o-auth-2-consent-sessions)
can omit authorizations that skipped consent, entries whose remembered
consent period has elapsed and deleted clients. **An empty list does not
prove that there are no active refresh tokens.** The adapter marks its
inventory as partial and groups results by client ID. It unions the granted
scopes and audiences and shows the latest reported grant time. A consent
timestamp cannot tell when a token was last used or will expire. These
fields stay absent when the issuer cannot report them.

The server reads all pages within a bounded request. If a page fails, the
UI reports an error and offers **Retry**. No access token, refresh token,
client secret or raw issuer response is returned.

## Supporting another issuer

Implement `grants.GrantManager` in [server/grants](../server/grants/grants.go)
and select the implementation in [the server configuration](../cmd/grants.go).
The manager receives a tenant and holder resolved by Roster. It describes
its inventory and revocation capabilities, lists client metadata and
revokes one client's grants or all grants. Roster sends the issuer shown
in the confirmation back with the request and refuses it if the issuer
has changed. The adapter owns the translation to the issuer's protocol.
The [Login App](login.md) and the holder UI use separate contracts.
