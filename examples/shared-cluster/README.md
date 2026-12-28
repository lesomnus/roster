# Roster on a shared cluster

This Kustomize overlay shows how to restrict the listeners in the
[reference deployment](../../deploy/README.md), serve the Login App behind
a TLS gateway and budget requests. The base and its HTTP test rig stay as
they are. The example assumes the namespace `roster` and one replica.

## Check the example locally

From the repository root, with Go and either Kustomize or kubectl installed:

```sh
./scripts/check-shared-cluster.sh
```

Expect `TestSharedCluster` and the cookie and address startup tests to pass.
The same command runs in CI. It renders the overlay without connecting to a
cluster, checks the complete ingress allow-list against the workload labels,
and loads the mounted configuration and environment through Roster's CLI.
It checks all five Hydra redirects, both address limits and the tenant budget.
An HTTPS base with an insecure cookie fails startup (#499). The rig's HTTP
base and insecure cookie together pass startup, so the test separately
requires the HTTPS origin and a secure cookie. Update the expected origin,
callers and budgets in [the test](../../cmd/sharedcluster_test.go) when
adapting the example.

## Who can connect

Use a network plugin that **enforces ingress NetworkPolicy** on these pods.
Kubernetes can accept a policy without enforcing it. The policies selecting
a pod are [additive](https://kubernetes.io/docs/concepts/services-networking/network-policies/).
Check for broader grants and allow the corresponding egress at the sources.
Keep control of pod creation, labels and workload edits in the trusted
namespaces. The namespace and pod labels on a cross-namespace peer must
match together.

| Destination | TCP | Allowed source pods |
| --- | --- | --- |
| Roster admin console | 8071 | Only `roster-admin-gateway` in `roster-ops` |
| Roster control and admin gRPC | 8060, 8070 | No other pod |
| Login App | 8091 | Only `login-gateway` in `roster-edge` |
| Roster data | 8080, 8081 | Pods labelled `roster.example.test/data=true` in `roster-apps` and the optional `roster-account` in `roster` |
| Hydra admin | 4445 | Roster server and the client registration and check Jobs in `roster` |
| Hydra public | 4444 | The example product and client check Job in `roster`, plus `login-gateway` in `roster-edge` |

The gateway and account names above are values of `app.kubernetes.io/name`.
Supply separate gateway pods. The public gateway must never proxy admin
paths. Restrict the admin gateway to operators and authenticate them. The
Login App shares the server pod, so every container there has the same
network access to Hydra. Restrict host networking and node access separately.

## What to set at the edge

Terminate TLS for `https://login.example.test` and forward only to the Login
App. Replace this origin in [the server](server.yaml) and
[Hydra's browser redirects](hydra.yaml) together. Keep
`ROSTER_LOGIN_INSECURE_COOKIE=false`.

The gateway must **overwrite** `X-Real-IP` on every request with one verified
client address and prevent direct access. Roster reads the first address.
When the client connects directly use `peer`. Behind a proxy that would
give all its clients one allowance.

- The Login App and account app each allow 20 attempts per address at once
  and refill one every three seconds. Excess attempts get 429 and
  `Retry-After` before a password is checked.
- The base runs no account app. For a separate `roster account serve`
  Deployment in this overlay, use `envFrom` with `configMapRef.name` set to
  `roster-account-limits`. Kustomize adds the hash. Supply the account app's
  own HTTPS base, secure cookie, key, mail and ingress policy. It calls
  `roster-data` on **both** 8080 for gRPC (`account.roster`) and 8081 for the
  page's Connect calls (`account.connect`). Match the transport to the
  [data listeners](../../docs/operating.md). Admit only its trusted gateway
  and apply the same header rule.
- `server.limit` budgets 100 calls per second per tenant with a burst of 200.
  Measure normal traffic before choosing these numbers. Both budgets are
  per process. Two replicas can spend twice the allowance. Divide it across
  replicas or enforce an aggregate limit at the edge.
- [Account lockout](../../docs/operating.md#a-front-door-on-the-internet)
  counts wrong answers on one account in the database across replicas.
  The default is ten wrong answers followed by a fifteen-minute lockout.

## Before rollout

1. Supply the [site-specific settings](../../deploy/README.md#before-this-is-safe),
   including secrets, storage, resource budgets, pinned images and DNS. The
   example retains the rig's internal issuer and demo client. Set the issuer,
   certificate, client callbacks and public routes for your installation.
2. In staging verify each allowed caller reaches its intended Service and that
   the client Jobs complete. With the same listeners known to be up, try fresh
   connections from an unrelated pod, a pod with the right label in another
   namespace and a pod with the wrong label in the trusted namespace. All
   must fail on 8071 and 4445. Check the pod addresses too, including 8060 and
   8070. Stop rollout if a forbidden connection succeeds.
3. Walk a sign-in through TLS. Inspect the redirects, certificate and the
   cookie's Secure flag. Confirm the gateway overwrites a supplied address
   and the limits hold under representative load across replicas. Rendering
   cannot prove those properties or that the network plugin enforces the rules.
