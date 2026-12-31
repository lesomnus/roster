#!/usr/bin/env bash
# One OAuth flow through a real Hydra, against a real roster, end to end.
#
# `scripts/test.sh` checks that the Login App compiles and that its own tests
# pass, and those run against a **fake** Hydra -- right for what they are about
# (which operator a challenge resolves to, and what ends up in the token) and
# blind to the protocol around it. Two things were wrong there with every other
# gate green: Hydra's challenge does not fit in a cookie, and the app's own
# environment variables were reported as typos by the loader.
#
# So this is the gate for the half only the real thing has. It stands
# `compose.yaml` up -- Postgres, both planes, a customer, Hydra, its client, the
# Login App -- and walks an authorization-code flow to an `id_token`, checking
# that its `sub` is the `Holder.id` roster holds for the person who typed the
# password.
#
#     ./scripts/hydra.sh            # up, walk, down
#     ./scripts/hydra.sh --hold     # leave it up to look at
#     ROSTER_DEV_IMAGE=... ./scripts/hydra.sh   # with an image already built
#
# Not in `scripts/test.sh` for `scripts/e2e.sh`'s reason: it needs an engine and
# a minute. CI runs it as a job of its own.
set -o errexit
set -o pipefail

__root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${__root}"

# The issuer answers to a name **this network** resolves, because the two demo
# relying parties read its discovery document and every URL in it is built from
# here. `hydra.test` is an alias on the service; `compose.yaml` says the rest. A
# person running `docker compose up` by hand leaves this alone and gets
# `localhost`, which is what their own browser wants.
export ISSUER_HOST=hydra.test

# Keep the extra issuer and the two replicas in the lifecycle of this test.
export COMPOSE_FILE=compose.yaml:docker/door-oidc.yaml

hold=0
if [ "${1:-}" = "--hold" ]; then
	hold=1
	shift
fi

down() {
	if [ "${hold}" = "1" ]; then
		echo
		echo "left up. 'COMPOSE_FILE=${COMPOSE_FILE} docker compose down -v' when you are done with it"
		return
	fi
	docker compose down -v >/dev/null 2>&1 || true
}
trap down EXIT

# From nothing, every time.
#
# `customer.sh` decides it has already run by one file on a volume, so a seed
# that grows -- a role with one more method, a key for a service that did not
# exist last week -- never reaches a deployment that is already there. That is
# fine for `docker compose up`, which is a thing to look at, and wrong for a
# gate: a run whose answer depends on what a previous run left is not a gate.
# It cost an afternoon here, as `PermissionDenied` for a method the seed had
# been granting for an hour.
echo "== from nothing"
docker compose down -v >/dev/null 2>&1 || true
# And the project's volumes by name, which `down -v` does not take when compose
# did not label them. Two runs started in the same minute -- `compose.yaml`
# fixes the project's name, so two checkouts are one project -- left three such
# volumes behind, one of them carrying the file `customer.sh` reads as *already
# seeded*: the next run skipped the seed and stopped at a person who was never
# made. Nothing is said when there are none to remove.
for v in postgres state witness account; do
	docker volume rm "roster_${v}" >/dev/null 2>&1 || true
done

echo "== up"
# `login` rather than the default set, because its dependencies are everything
# this walk needs and nothing it does not: the account app and the directory are
# other gates' business.
#
# This is the step that waits: `login` depends on `customer` having **completed**,
# so when it returns the tenant is seeded and the app has its key.
#
# `--build` unless an image is handed in as `ROSTER_DEV_IMAGE`, which
# `compose.yaml` runs instead of building one. That is CI, where the binaries are
# compiled once and this job gets the image they were copied into; like
# `scripts/cluster.sh`'s, what is handed in has to be this checkout's.
build=--build
if [ -n "${ROSTER_DEV_IMAGE:-}" ]; then
	build=
fi
docker compose up -d ${build} login >/dev/null

# `customer.sh` has already run -- `login` waits on it -- so the person exists
# and this is the identifier the token has to name.
#
# The first of two: a `Holder` carries its `Tenant`, and that has an `id` of its
# own, so the render answers with both.
#
# Taken with `%%` and not `| head -1`. That pipeline is safe *here*, and safe by
# size rather than by construction: `sed` block-buffers its output, so two matches
# are one write and `head` cannot leave before it. Past that buffer `sed` writes
# twice, `head` leaves after the first, and `set -o pipefail` makes the SIGPIPE
# the pipeline's status -- so a render that grew an `id`, or a `list` where this
# is a `get`, would fail here having read nothing wrong. `said` in
# `scripts/cluster.sh` is the same class with the size against it, which is how
# that one was found.
echo "== who erin is, to roster"
# As the operator `init` made, which a read at the box names on the access
# record (#221).
# `|| true`: a person who is not there is the command failing, and with
# `errexit` and `pipefail` that ended the script on this line, before the
# sentence below that says what is wrong.
ids="$(docker compose exec -T -e "OPERATOR=${ROSTER_ROOT_USER:-admin}" roster sh -lc \
	'roster --as "${OPERATOR}" holder get -o json "@${SEED_CUSTOMER:-contoso}/${SEED_USER:-erin}" 2>/dev/null' \
	| sed -n 's/.*"id": "\([^"]*\)".*/\1/p' || true)"
sub="${ids%%$'\n'*}"
if [ -z "${sub}" ]; then
	echo "the seeded person is not there; 'docker compose logs customer'" >&2
	exit 1
fi
echo "   ${sub}"

# **And who heard the trail's newest checkpoint** (payday#115). Not a flow, and
# here anyway, because this is the one gate that brings `compose.yaml` up: it
# keeps an archive under a key `init` writes on the first start
# (`docker/entrypoint.sh`), and names two witnesses, and the pass every start
# runs ends in a checkpoint they are told of. A witness that cannot hear stops
# nothing -- the act logs it and carries on -- so a key written somewhere other
# than where it is named, or a witness's volume it cannot write, is red here or
# nowhere.
echo "== who heard the trail's newest checkpoint"
heard="$(docker compose exec -T roster sh -lc 'roster trail verify 2>&1')" || {
	printf 'the trail does not verify:\n%s\n' "${heard}" >&2
	exit 1
}
case "${heard}" in
*"heard by store:/var/lib/roster-witness: checkpoint "*) echo "   the store witness, and the chain held to it" ;;
*)
	printf "the trail's witness heard no checkpoint:\n%s\n" "${heard}" >&2
	exit 1
	;;
esac

# **And whether the directory's endpoint reaches roster** (#86). Not a flow
# either, and here for the witness's reason: nothing else brings `compose.yaml`'s
# `scim` up. A key nobody minted says it in one answer -- roster refusing the
# key is the endpoint having asked roster, where a dial that fails answers that
# roster did not answer. Asked on the compose network, from the dev image,
# which has curl in it.
echo "== the directory's endpoint, asked by a key nobody minted"
docker compose up -d --no-deps scim >/dev/null
asked="$(docker compose run --rm --no-deps --entrypoint curl roster \
	-sS -m 20 --retry 10 --retry-connrefused --retry-delay 1 \
	-H 'Authorization: Bearer rt_nobody' \
	http://scim:8092/scim/v2/ServiceProviderConfig 2>&1)" || true
case "${asked}" in
*"the key was not accepted"*) echo "   it asked roster, and roster refused the key" ;;
*)
	printf 'the SCIM endpoint did not reach roster:\n%s\n' "${asked}" >&2
	exit 1
	;;
esac

# A key that may manage her grants, sign her out and give her an authenticator, for the steps of
# the walk that are about her rather than about a flow. `erin` holds the seeded
# `everything` role and `mayReach` passes for your own row, so this is her doing
# both to herself -- which is the same write an operator makes and needs nobody
# wider to exist.
echo "== a key that may sign her out"
# A name of this run's own, because a key's name is unique per holder and this
# script is run again on the same volumes.
gate="hydra-gate-${RANDOM}${RANDOM}"
invalidate="$(docker compose exec -T -e "GATE=${gate}" -e "OPERATOR=${ROSTER_ROOT_USER:-admin}" roster sh -lc \
	'roster --as "${OPERATOR}" key add --tenant "${SEED_CUSTOMER:-contoso}" --holder "${SEED_USER:-erin}" \
		--name "${GATE}" \
		--allow /roster.HolderService/Invalidate,/roster.CredentialService/Enrol,/roster.VouchService/Verify,/roster.HolderService/ConnectedApps,/roster.HolderService/RevokeGrant \
		2>/dev/null' | tr -d "\r\n")"
case "${invalidate}" in rt_*) ;; *) echo "no key to sign her out with: ${invalidate}" >&2; exit 1;; esac

# Before any of it: are the clients registered in a way this stack works with?
#
# It is the cheapest gate here and the one that would have caught three of the
# four defects a person found in a browser this week -- a missing
# `post_logout_redirect_uris`, a `token_endpoint_auth_method` nothing here
# sends, a client named in `login.clients` that Hydra has never heard of. The
# walks below exercise the stack; this asks whether the stack is put together
# right, which is a different question and a much faster one.
echo
echo "== the clients, as hydra has them"
# In the **roster** container and not the login one, which is new with #36: the
# check now asks *do this client's redirects resolve to exactly one tenant*, and
# that answer is roster's rows rather than Hydra's -- so it needs the database.
# Run where there is none, the check says it was skipped rather than passing, and
# a skipped check that reads as a pass is the thing this whole script is against.
#
# No `--client`, because there is no list any more: every client Hydra holds is
# asked about, and which tenant each belongs to comes from its redirect.
docker compose run --rm --no-deps --entrypoint roster roster \
	login doctor --hydra http://hydra:4445

# The walk, twice: once as deployed, and once with the consent screen on.
#
# In the dev image and on the compose network, so nothing has to be published
# and it works wherever the engine is.
#
# `--no-deps`, and it is not a nicety. Without it `run` sees that `--build`
# above gave the services a new image, **recreates** `roster` and `customer`,
# and starts the walk while the seed is still running -- so the password is
# refused and the failure reads like the app. It cost a red CI to find, on a
# machine with nothing cached, and never happened on a desk where the volumes
# were already warm.
walk() {
	echo
	echo "== the flow, consent=$1"
	docker compose run --rm --no-deps --entrypoint /usr/local/bin/flow.sh \
		-e "EXPECT_SUB=${sub}" -e "CONSENT=$1" -e "INVALIDATE_KEY=${invalidate}" \
		-e "FACTOR=${FACTOR:-}" -e "CHECK_GRANTS=${CHECK_GRANTS:-}" login "${@:2}"
}

walk skip "$@"

# And an API the demo client is not registered for. Hydra compares a requested
# audience with the registration as a URL, and these are URNs -- a scheme and
# nothing else -- so it lets any of them through for a client registered for
# one. The Login App is what refuses it, at `GET /consent` before any screen
# is drawn, and this is that refusal against a real Hydra rather than the
# harness's. A device asking one is `docker/device.sh`'s last step.
echo
echo "== and an API the client is not registered for"
docker compose run --rm --no-deps --entrypoint /usr/local/bin/flow.sh \
	-e "EXPECT_SUB=${sub}" -e "CONSENT=skip" -e "AUDIENCE=urn:roster:other:api" -e "EXPECT_REFUSED=1" \
	login "$@"

# And a terminal: the command line's client, `cli`, which is public. It
# redirects to the loopback interface on whatever port it opened, which its
# registration does not say, and a loopback address says nothing about the
# tenant (#450) -- so the code has to come back to that port, and the person has
# to be the one of the tenant its other redirect is at. With PKCE and no secret,
# then the device grant, a refresh asked by `offline_access`, and the refresh
# token revoked (`docker/terminal.sh`).
echo
echo "== and a terminal, which keeps no secret"
docker compose run --rm --no-deps --entrypoint /usr/local/bin/terminal.sh \
	-e "EXPECT_SUB=${sub}" login "$@"

# The second mode, which is a different app: the setting is read at start.
# Put back afterwards, so `--hold` leaves what `compose.yaml` describes.
echo
echo "== again, with the consent screen on"
LOGIN_CONSENT=ask docker compose up -d --no-deps login >/dev/null
CHECK_GRANTS=1 walk ask "$@"
LOGIN_CONSENT=skip docker compose up -d --no-deps login >/dev/null

# The other kind of relying party, before the factor walk changes what a
# password is worth: `oauth2-proxy` in front of a page, which is the shape half
# the deployment's apps are in and the one that produced the last two defects.
echo
echo "== and the same issuer, seen by somebody else's relying party"
docker compose up -d --no-deps --wait behind >/dev/null
docker compose run --rm --no-deps --entrypoint /usr/local/bin/behind.sh login "$@"

# And the same proxy asked by another: a reverse proxy whose forward-auth is the
# door, in front of a page, for a script with a key and a browser with a cookie
# (`docker/door.sh`). The account app is what a script is sent to for its key,
# and nothing before this needed it.
echo
echo "== and a script with a key, through a reverse proxy that asks the door"
# The local OIDC clients' callback hosts determine their tenant.
docker compose exec -T -e "OPERATOR=${ROSTER_ROOT_USER:-admin}" roster sh -ec '
	for host in wiki.behind.test notes.behind.test; do
		printf "{\"tenant\":{\"alias\":\"%s\"},\"name\":\"%s\"}" "${SEED_CUSTOMER:-contoso}" "${host}" \
			| roster --as "${OPERATOR}" host add - >/dev/null
	done'
docker compose up -d --no-deps account door page gate >/dev/null
# The second Login App limits this person at this tenant. Both identifiers
# come from the holder read above, and change on every run of the seed.
# The two replicas depend on the issuer's network namespace.
# Send the fixture as a Compose config so it works on a remote engine too.
DOOR_TENANT_ID="${ids#*$'\n'}" DOOR_HOLDER_ID="${sub}" DOOR_PAGE="$(cat docker/door-page.mjs)" \
	docker compose up -d door-issuer door-login door-first door-second door-services signed-page >/dev/null
# The walk changes a role between requests. The customer fixture runs the
# local CLI against this test database without an operator token on the wire.
docker compose run --rm --no-deps --entrypoint /usr/local/bin/door.sh \
	-e "EXPECT_SUB=${sub}" -e DOOR_OIDC=1 customer "$@"

# And the other one, which fails differently: an app that holds the token and
# builds its own URLs. What `flow.sh` cannot check is exactly those, because it
# builds them itself out of what it registered the client with.
echo
echo "== and the same issuer, seen by an app that is the relying party itself"
docker compose up -d --no-deps --wait product >/dev/null
docker compose run --rm --no-deps --entrypoint /usr/local/bin/itself.sh login "$@"

# And the third kind of client: one with no browser at all.
#
# RFC 8628, which is the half of #14 that is the issuer's rather than the account
# app's -- a device gets a token out of this deployment, where `roster sign-in` gets
# a roster key out of a front door. Run before the factor walk, because the
# password alone has to be worth a sign-in for it.
echo
echo "== and a device with no browser, through the issuer"
docker compose run --rm --no-deps --entrypoint /usr/local/bin/device.sh \
	-e "EXPECT_SUB=${sub}" login "$@"

# And a name given while all of it runs, with nothing restarted (#708).
#
# `compose.yaml` says the `demo` client is served at every name under
# `callbacks.test`. A name contoso is given now is heard by the Login App on
# its stream and added to the client's callbacks at Hydra, by a patch; the
# walk then signs her in at it. Which is also the thing the Login App's own
# tests cannot say against their fake: the client's **secret** works after the
# patch, since Hydra reads the whole client and writes it back -- `flow.sh`
# spends the code with it, and the refresh token. Then the name goes, and the
# doctor says its callback is at a name no tenant has; nothing takes it away.
echo
echo "== and a name given while it runs, at which she signs in"
named="c${RANDOM}${RANDOM}.callbacks.test"
host="$(docker compose exec -T -e "OPERATOR=${ROSTER_ROOT_USER:-admin}" -e "NAMED=${named}" roster sh -lc \
	'printf "{\"tenant\":{\"alias\":\"%s\"},\"name\":\"%s\"}" "${SEED_CUSTOMER:-contoso}" "${NAMED}" \
		| roster --as "${OPERATOR}" host add -o json - 2>/dev/null' \
	| sed -n 's/.*"id": "\([^"]*\)".*/\1/p' || true)"
host="${host%%$'\n'*}"
[ -n "${host}" ] || { echo "no name was given to contoso" >&2; exit 1; }
i=0
# A `case` and not `| grep -q`, which leaves early and makes `curl`'s SIGPIPE
# the pipeline's status under `pipefail`.
until case "$(docker compose run --rm --no-deps --entrypoint curl login -sS http://hydra:4445/admin/clients/demo 2>/dev/null || true)" in
	*"https://${named}/callback"*) true ;; *) false ;; esac; do
	i=$((i + 1))
	[ "${i}" -lt 30 ] || { echo "the Login App never added https://${named}/callback to demo; 'docker compose logs login'" >&2; exit 1; }
	sleep 1
done
echo "   https://${named}/callback is demo's"
docker compose run --rm --no-deps --entrypoint /usr/local/bin/flow.sh \
	-e "EXPECT_SUB=${sub}" -e "CONSENT=skip" -e "INVALIDATE_KEY=${invalidate}" \
	-e "CALLBACK=https://${named}/callback" -e "AFTER_LOGOUT=https://${named}/" \
	login "$@"

docker compose exec -T -e "OPERATOR=${ROSTER_ROOT_USER:-admin}" -e "HOST=${host}" roster sh -lc \
	'roster --as "${OPERATOR}" host erase "${HOST}" >/dev/null'
# In `customer`, which has the database and `login.callbacks` both.
said="$(docker compose run --rm --no-deps --entrypoint roster customer \
	login doctor --hydra http://hydra:4445 2>&1 || true)"
case "${said}" in
*fragile*"https://${named}/callback"*) echo "   the doctor says it is at a name no tenant has" ;;
*) printf '%s\n' "${said}" >&2; echo "the doctor did not say https://${named}/callback is at a name no tenant has" >&2; exit 1 ;;
esac

# And last, because it gives her an authenticator and does not take it away:
# from here on the password alone is half of a sign-in.
echo
echo "== and with a second factor on her account"
FACTOR=totp walk skip "$@"

# And the same at a terminal, by the package an app's command line uses
# (`docker/signin`, over `signin`): a password and a code typed where there is no
# browser, on a device grant of the public client.
#
# After everything, because the issuer answers to another name for it. A terminal
# takes an issuer in the clear at a loopback address and nowhere else, so for
# this one walk it is `127.0.0.1`, which the walk dials as the service it is; and
# with `--hold` it is put back, so what is left up is what the rest of this was
# run on.
#
# And it lets a device ask every second rather than every five, since the walk
# signs in twice and waits that long each time with nothing left to happen.
echo
echo "== and a password and a code typed at a terminal"
ISSUER_HOST=127.0.0.1 DEVICE_INTERVAL=1s docker compose up -d --no-deps hydra >/dev/null
docker compose run --rm --no-deps --entrypoint /usr/local/bin/signin-walk \
	-e "EXPECT_SUB=${sub}" -e "INVALIDATE_KEY=${invalidate}" login "$@"
if [ "${hold}" = "1" ]; then
	docker compose up -d --no-deps hydra >/dev/null
fi
