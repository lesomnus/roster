# A signed identity for a scoped key

Some services check the signature on the identity they receive. A browser
already has a path through their OpenID Connect provider. A script with
[a Door key](relying-party.md#door-the-same-page-and-a-script-with-a-key)
has no ID token. On an explicitly configured service, Door can sign a
short-lived assertion for the proxy to send to that service.

The assertion says which holder made a particular kind of request. The
service still decides what that person may see. There is no login, refresh
or token endpoint for an assertion. The caller never receives one.

## Two routes to one service

For [Page](https://github.com/lesomnus/page), keep the browser route to its
usual sign-in proxy. The browser route supplies the existing issuer's ID
token and removes `X-Door-Assertion`. Send a scoped-key request to Door's
private forward-auth listener. Only this route supplies the assertion.
Route both to the same production host and keep the guest listener separate.

Door accepts an expiring key only for the host, method and app it covers.
It checks the holder's tenant, status and access period, then reads the
requested facts before signing. By default Door also requires a current
service grant. A service with this option accepts key
requests for `GET` and `HEAD` only. Browser authentication does not mint an
assertion. A Door site session on its own supplies no OIDC token to Page.

Here is a Door serving one such key route. Replace the names with the
deployment's own. Set up the [ordinary Door grants](relying-party.md#installing-it-and-who-may-have-a-key)
and the [service permission](relying-party.md#who-may-enter-each-service) first.

```yaml
door:
  addr: :4181
  connect: https://roster.example.com
  tenant: acme
  key: ${file:/run/door/roster.key}
  account: https://account.example.com
  app: door
  assertion:
    issuer: https://door.example.com
    jwks_addr: 127.0.0.1:4183
    ttl: 30s
    signer:
      type: local
      key: ${file:/run/door/key.pem}
  services:
    - id: app
      hosts: [app.example.com]
      permission: /door.App/Enter
      headers: {}
      assertion:
        audience: page-app
        claims: [groups]
        group_client: browser
```

Omit both assertion blocks to keep the existing behavior. Only services
with their own `assertion` opt in. An issuer needs at least one such service.
Each service needs its own exact audience. The example uses `headers: {}`
to omit the ordinary identity headers on this service. The signed fields
are selected separately. The issuer, audience, client for group visibility
and providers are deployment settings. A caller cannot choose them.

### Let the site decide entry

Use `authorization: downstream` when the receiving application verifies the
assertion and applies the complete access policy on every request. For
example, Page can maintain a site's allow list without a second set of
roles and bindings for its readers in Roster. Keep the Door installation,
its app credential and the issuer above. Replace the services list with
the following to delegate entry at Docs and keep the usual gate at Wiki.

```yaml
services:
  - id: docs
    hosts: [docs.example.com]
    authorization: downstream
    headers: {}
    assertion:
      audience: page-docs
      claims: [email]
      email:
        domain: example.com
  - id: wiki
    hosts: [wiki.example.com]
    permission: /door.Wiki/Enter
```

For Docs, approve a key for the Door app with a short expiry, scope
`docs.example.com read-only` and **no RPC methods**. A key naming any
actions or patterns, or granting all actions, gets 403 here. Door still
checks revocation, the holder, host, method and verified claims. The
[Door app's read permissions](#permissions-at-roster) still apply.
After verification, Page decides whether that address can see Docs. When
Page applies a changed site policy it can return its own 403 to the same
caller without a change in Roster.

Downstream authorization requires a service assertion. Omit both the
service-level `app` and `permission`. Door rejects conflicting settings
and unknown modes at startup. Omitting `authorization` or specifying
`authorization: permission` requires a concrete entry permission, even
on a signed route. A request outside the configured routes still gets 403.

Route only key requests to the downstream rule. Door answers a browser
cookie alone on that route with 401 and key instructions. Keep the browser
on its existing OIDC proxy. [Login admission](login.md#who-may-sign-in-to-a-hydra-client)
applies to Hydra approvals and does not govern API keys. Check the site's
inherited rules and the fields it trusts for both paths. Keep permission
mode where a separate entry decision is required or where an application
relies on the proxy alone to grant access.

### Choosing the fields

Omit `claims` for the subject and the required request fields alone. To
add all three optional claims, replace the first example's assertion block for `app` with
the following. Only ask for what the downstream policy consumes.

```yaml
assertion:
  audience: page-app
  claims: [email, groups, identities]
  email:
    domain: office.example
  group_client: browser
  identity_providers: [github]
```

| Claim | Door's selection |
| --- | --- |
| `email` | Exactly one current verified mailbox of this holder in this tenant matching the lowercase domain, excluding subdomains. Missing or ambiguous matches deny entry with 403. Door sends the address and `email_verified: true` together. |
| `groups` | Current group aliases of this holder that have a current [exposure](login.md#a-relying-party-that-grants-on-groups) to the configured client. Client names are case sensitive. |
| `identities` | Linked accounts from the selected provider aliases, in the form `provider:subject`. A GitHub rule uses the provider's stable subject. |

Requesting a field requires its matching selection policy. Both the
ordinary `verified_email` header and the assertion must use the same
domain when a service requests both. The first address proved at an OIDC
login may differ from that domain's address. Compare the issuer's rules
and the selected values before rollout. A group-only site need not
request email. Match the browser client's group exposure when both
routes are to see the same groups.

A requested list with no matches is an empty array. An unrequested field
is absent. Door checks for sufficient read permissions before interpreting
an empty group or account list. A failed, partial or timed-out lookup stops
issuance with 503. The next request reads the facts again. Separate RPCs
do not share a transaction.

### Permissions at Roster

Grant these methods to the Door application's role in the tenant. Keep
the person's key and the default installation grants unchanged.

| Requested field | Additional Roster access |
| --- | --- |
| `email` | `/roster.EmailService/List` |
| `groups` | `/roster.GroupMembershipService/List` and `/roster.GroupExposureService/List` tenant-wide. An installation serving its own permission methods also needs `/roster.BindingService/List` as explained below. |
| `identities` | `/roster.IdentityService/List` tenant-wide |

For groups or identities, Door checks its own effective grants with
`/roster.MeService/Get`. A tenant key with a method list must cover this
call and the list methods it uses, alongside the ordinary Door calls.
An app-scoped group reader may see just some memberships. With app grants
for a group read, or site grants for either read, Door additionally asks
`/roster.HolderService/Reaches` about its own tenant-wide methods at
Roster. Its role then needs `/roster.BindingService/List`. Door does not
call that list endpoint directly. An app with `--serves` normally has an
app-scoped role already.

These permissions can cover other people in the tenant. Use a dedicated
Door account for services needing these reads. Include the extra requests
and access records in capacity planning. See also
[the email migration checks](operating.md#moving-an-application-that-uses-email).

## Verifier contract

Use a distinct issuer, signing keys and verification policy for this
purpose. See [RFC 8725 §3.12](https://www.rfc-editor.org/rfc/rfc8725.html#section-3.12).
Configure the issuer and JWKS location ahead of time. Door publishes a
key set and provides no discovery document.

- Accept a single compact JWS of at most 8192 bytes in
  `X-Door-Assertion`. The header holds the raw token. Refuse duplicates,
  mixed browser credentials and fallback to another authentication method
  on failure.
- Require protected `typ=door-assertion+jwt`, `alg=ES256` and `kid`.
  Select the named P-256 signing key from the configured public key set.
  The ID is the unpadded base64url SHA-256
  [JWK thumbprint](https://www.rfc-editor.org/rfc/rfc7638.html).
  Keep private keys and keys for other purposes out of this key set.
- Verify the signature. Require exact `iss` and one string `aud`. Bind the
  audience to the permitted site and listener. Require canonical holder
  UUID `sub` and configured tenant UUID `tenant_id`. Compare `host` to the
  actual lowercased DNS hostname without port or trailing dot and `method`
  to the actual request method. Repeat the checks even on cache hits.
- Require integer Unix seconds `iat` and `exp` with a positive lifetime of
  at most 30 seconds. Reject future issuance beyond five seconds of clock
  difference. Reject at or after expiry, including on a cache hit.
- Consume only the explicitly selected facts above. Verify their types.
  Accept an email for policy only when the verified flag is boolean true.
  Keep the service's own authorization checks and 403 response.

A deployment may shorten `ttl` to any whole number of seconds from 1 to 30.
Door caps expiry at both the source key's end and the holder's access end.
It checks the key and current grants again on every signed request, without
the ordinary key cache. Revocation stops new issuance on the next check.
With offline verification an assertion already issued remains usable until
its own expiry. The host and method binding does not cover an individual
path or guarantee single use.

## Signing keys and rotation

Publish only `GET` and `HEAD` for `/.well-known/jwks.json` on the separate
listener `jwks_addr`, which defaults to `127.0.0.1:4183`. In the example,
terminate TLS at a proxy for that exact path. Keep the private
forward-auth listener inaccessible to clients. Use HTTPS for the issuer
and key server. HTTP on loopback is available for local tests.

**Local** is the default signer. Generate one dedicated P-256 key and keep
it in a file readable only by the service. All replicas should use the
same active key. Restarting Door reloads the file. Unreadable or invalid
key material prevents startup.

```sh
umask 077
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out key.pem
openssl pkey -in key.pem -pubout -out public.pem
```

The private key can be PKCS#8 or SEC1 PEM. Under `signer.previous`, supply
up to 15 other public keys in PKIX PEM, for example
`previous: ["${file:/run/door/old-public.pem}"]`. Before changing the active
key, include the next public key in the set across replicas. Allow time
for verifier caches to refresh. Switch the active key and retain the old
public key until the last old assertion expires, including clock differences.

**OpenBao** can hold the private key instead. Replace the whole `signer`
block with this one. The key must be an existing Transit `ecdsa-p256` key.

```yaml
signer:
  type: openbao
  address: https://bao.example.com
  mount: transit
  key: door
  token: ${file:/run/door/bao-token}
  ca: ${file:/run/door/bao-ca.pem}
```

Omit `ca` to use the system roots. The token needs `read` on
`transit/keys/door` and `update` on `transit/sign/door/sha2-256`. Adjust
the paths for a different mount or key name. Each assertion reads key
metadata and requests a [Transit signature](https://openbao.org/docs/api/secret/transit/#sign-data)
pinned to that version. Protect the link and the signing input, which
contains the selected identity fields. Restart Door after replacing a token
file. OpenBao errors stop issuance with 503. There is no local fallback.

The JWKS contains the current and previous available Transit public keys.
Keep both versions active while issued assertions may still arrive.
Space rotations by at least the assertion lifetime plus verifier refresh
and clock allowances. Account for the verifier's retry interval on a new
key ID. Retiring a key cannot invalidate cached public keys immediately.

## Proxy and rollout

1. Use a separate proxy route for scoped-key requests to this host. Preserve
   the original host, method, scheme and URI. Keep using the existing
   browser route and its ID token for interactive sign-in.
2. Apply [the header replacement rules](relying-party.md#what-the-proxy-is-told)
   to both routes. Replace or remove `X-Door-Assertion` and all trusted
   identity and credential headers. Pass only the intended credential to
   each upstream. Do not log it, put it in a browser response, or forward
   a person's Roster key to the site.
3. Configure the verifier for one production site. In Page,
   `access.door.sites` explicitly selects the existing base-only staff
   issuer's policy. Keep previews, public sites and guest hosts separate.
4. Check an allowed person and a refused person by both routes. Check
   missing claims, removal of a membership, key expiry and rotation.
   Preserve the site's own 403. Roll back by disabling the key route first,
   then removing the site binding and the signing configuration when unused.
