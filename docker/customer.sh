#!/bin/sh
# Its "once" is a file on a volume, so a seed that **grows** -- a role with one
# more method, a key for a service that did not exist last week -- does not
# reach a deployment that has already been stood up. `docker compose down -v`
# is how to get it, and `scripts/hydra.sh` does that on every run for exactly
# this reason.
# The first customer, once, and the keys the account app and the directory
# front them with.
#
# `roster init` seeds no customer on purpose -- the admin console makes the first one
# the same way it makes the hundredth -- and a stack somebody brings up to work
# on the account page needs one already there, with a person who has a
# password and a host that resolves to them. So this is `docs/operating.md`'s
# recipe run by a container: the four writes, a password, a host, and a key
# for the app, written to a file the `account` service reads.
#
# Once, decided by the key file: a key is minted exactly once, so its presence
# is the marker. It reads the databases directly, as a shell on the box would.
set -eu

: "${SEED_CUSTOMER:=contoso}"
: "${SEED_USER:=erin}"
# Who is at the shell: the operator `docker/entrypoint.sh` had `init` make. A
# command here that reads or writes the database names them, and what it writes
# of anybody is on the access record under that name (#221).
: "${SEED_OPERATOR:=admin}"
: "${SEED_PASSWORD:=correct horse battery staple}"
: "${PUBLIC_HOST:=localhost}"
: "${ACCOUNT_STATE:=/var/lib/roster-account}"

key="${ACCOUNT_STATE}/account.key"
if [ -e "${key}" ]; then
	exit 0
fi
mkdir -p "${ACCOUNT_STATE}"

echo "roster: standing ${SEED_CUSTOMER} up, once" >&2

t="${SEED_CUSTOMER}"
u="${SEED_USER}"
roster --as "${SEED_OPERATOR}" tenant add "@${t}" >/dev/null
roster --as "${SEED_OPERATOR}" holder add "@${t}/${u}" >/dev/null
# The `everything` role arrives with the tenant (`server/core/tenant.go`), so
# this binds to it rather than writing a second one.
printf '{"role":{"slug":{"alias":"everything","tenant":{"alias":"%s"}}},"holder":{"slug":{"alias":"%s","tenant":{"alias":"%s"}}}}' "${t}" "${u}" "${t}" \
	| roster --as "${SEED_OPERATOR}" binding add - >/dev/null
printf '%s' "${SEED_PASSWORD}" | roster --as "${SEED_OPERATOR}" vouch set --password-stdin "@${t}/${u}" >/dev/null 2>&1
# Every name a browser reaches this tenant at, and there are three of them
# because this rig publishes on some and resolves others inside its own network.
#
# All of them, and not just the public one, because a `Host` row is what says
# which tenant a name is -- and #36 made the Login App read it: a flow resolves
# to a tenant through the **redirect** the authorization request named.
# `roster login doctor` is what tells a deployment it forgot one. Not
# `127.0.0.1`, where the demo product and its command line are sent back: a
# loopback address says nothing about the tenant (#450), and those clients
# are contoso's by `product.test`, registered beside it.
#
#	${PUBLIC_HOST}   the user console, the account app, a browser
#	behind.test      `oauth2-proxy`, inside the compose network
#	product.test     the relying party that is the app itself
#	account.test     the account app, inside the compose network (`docker/door.sh`)
for h in "${PUBLIC_HOST}" behind.test product.test account.test; do
	printf '{"tenant":{"alias":"%s"},"name":"%s"}' "${t}" "${h}" | roster --as "${SEED_OPERATOR}" host add - >/dev/null
done

# The directory is installed into the tenant like any roster-hosted app: its
# holder there, a role naming what a directory reads -- and `Verify`, so that
# `LDAP_BIND=password` works when somebody sets it (`docs/ldap.md` § The key
# this process holds) -- the binding, and the nomination its key is answered
# through. The key itself is minted below, with the others.
roster app install --tenant "${t}" \
	--allow /roster.TenantService/Get,/roster.HolderService/Get,/roster.HolderService/List,/roster.HolderService/Search,/roster.EmailService/Get,/roster.EmailService/List,/roster.PhoneService/List,/roster.RelationService/List,/roster.GroupService/Get,/roster.GroupService/List,/roster.GroupMembershipService/List,/roster.SiteService/Get,/roster.SiteService/List,/roster.TeamService/Get,/roster.TeamService/List,/roster.TeamMembershipService/List,/roster.VouchService/Verify directory >/dev/null

# The door is installed the same way (`docker/door.sh`), and what its own key may
# do is `bearer.Methods`, since reading somebody's key is all it asks of roster.
#
# It serves a method nobody calls. A key cannot allow nothing yet, so the door has
# `/door.Door/Pass` for a person's key to name, a role of the door's naming it,
# and that role bound to whoever is to have a key. The day a key may allow
# nothing (#819), `--serves`, the role, the binding and `ROSTER_DOOR_ALLOW` in
# `compose.yaml` go.
roster app install --tenant "${t}" \
	--allow /payday.TokenService/Introspect,/roster.HolderService/Reaches,/roster.HolderService/Get \
	--serves '/door.*/*' door >/dev/null
printf '{"tenant":{"alias":"%s"},"alias":"door-visitor","app":{"slug":{"alias":"door","tenant":{"alias":"%s"}}},"methods":["/door.Door/Pass"]}' "${t}" "${t}" \
	| roster --as "${SEED_OPERATOR}" role add - >/dev/null
printf '{"role":{"slug":{"alias":"door-visitor","tenant":{"alias":"%s"}}},"holder":{"slug":{"alias":"%s","tenant":{"alias":"%s"}}}}' "${t}" "${u}" "${t}" \
	| roster --as "${SEED_OPERATOR}" binding add - >/dev/null

# To a file first and moved into place, so a half-written key is never read.
# The directory's and the Login App's first and the account app's last, because
# the account app's is the marker this script's "once" is decided by.
umask 077
# The Login App's, through the command rather than by hand: one `rk_` for the
# whole deployment and, per name above, the holder that name borrows -- the
# holder, its role and the nomination, all of them idempotent.
#
# It was a `key add --tenant … --holder login-app` here with the method list
# spelled out, beside a `holder add`, a `role add` and a `binding add` that spelt
# it again. `roster login provision` is the one place that list lives now
# (`cli.LoginMethods`), which is what stopped it being written three times and
# drifting once -- and it is the command `deploy/` runs, so this rig exercises it
# rather than a hand-rolled equivalent of it.
roster login provision --out "${ACCOUNT_STATE}" >/dev/null
# The directory's one deployment key, allowed as itself only to find the
# tenants that nominated it (#76).
roster --as "${SEED_OPERATOR}" control key add --allow /roster.NominationService/List directory 2>/dev/null >"${ACCOUNT_STATE}/directory.key.tmp"
mv "${ACCOUNT_STATE}/directory.key.tmp" "${ACCOUNT_STATE}/directory.key"
# The door's, which allows nothing as itself: every call it makes names the
# tenant that nominated it.
roster --as "${SEED_OPERATOR}" control key add --narrowed door 2>/dev/null >"${ACCOUNT_STATE}/door.key.tmp"
mv "${ACCOUNT_STATE}/door.key.tmp" "${ACCOUNT_STATE}/door.key"
# The account app's, through the command rather than by hand, for the reason
# the Login App's is: `account.Calls` is the one place that list lives, and this
# is the command a deployment runs. It was a `holder add`, a binding to
# `everything` and a `key add --allow '/roster.*/*'` here -- a front door as
# wide as the tenant, because the list was long to spell. Last, and written
# whole or not at all, because this file is the marker "once" is decided by.
roster account provision --out "${ACCOUNT_STATE}" >/dev/null
