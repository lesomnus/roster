#!/usr/bin/env bash
# Rehearse the change from config.profile.fill/slack to an explicit shared
# provider. BEFORE must already support ProfileProvider, unlike the oldest
# build used by scripts/upgrade.sh. Both arguments are directories with a
# roster binary. All state here belongs to this temporary SQLite deployment.
#
# Save a deployment's database and its declarations together before rollout.
# Reuse the provider's ID and the deployment's existing env:NAME reference.
# Keep the old display policy. Making Slack the tenant default would change
# what everyone sees, even people who never chose it. This test never runs
# profile sync or asks Slack for anything.
set -euo pipefail
umask 077

before="${1:?usage: scripts/profile-upgrade.sh BEFORE NOW}/roster"
now="${2:?usage: scripts/profile-upgrade.sh BEFORE NOW}/roster"
die() { echo "profile upgrade: $*" >&2; exit 1; }
for bin in "${before}" "${now}"; do
	[[ -x "${bin}" ]] || die "no executable ${bin}"
done
work="$(mktemp -d)"
trap 'rm -rf -- "${work}"' EXIT
pragmas='_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate&_timefmt=auto'
cat >"${work}/config.yaml" <<EOF
db:
  driver: sqlite3
  dsn: "file:${work}/roster.db?${pragmas}"
  migrate: true
watch: {broker: memory}
spin: {lease: local}
control:
  db:
    driver: sqlite3
    dsn: "file:${work}/control.db?${pragmas}"
    migrate: true
  watch: {broker: memory}
EOF

# A shell's ROSTER_* settings must never point the rehearsal at a real store.
digest="base64:$(head -c 32 /dev/urandom | base64)"
run() {
	local bin="$1"
	shift
	if ! env -i ROSTER_AUDIT_DIGEST_KEY="${digest}" HOME="${work}" PATH="${PATH}" \
		"${bin}" --config "${work}/config.yaml" "$@" 2>"${work}/command.log"; then
		cat "${work}/command.log" >&2
		return 1
	fi
}
old() { run "${before}" --as admin "$@"; }
new() { run "${now}" --as admin "$@"; }

id=018f9a75-0000-8000-8021-000000000001
ref=env:ACME_PROFILE_SLACK
file="${work}/resources.yaml"
cat >"${file}" <<EOF
resources:
  - kind: Tenant
    alias: acme
    name: Acme
    config:
      profile:
        fill: true
        slack: "${ref}"
        personal_types: [composed]
  - kind: ProfileProvider
    tenant: acme
    alias: shared
    id: ${id}
    name: Shared
    spec: {kind: slack}
EOF
printf '%s' 'temporary account for the profile upgrade test' | run "${before}" init --password-stdin >/dev/null
old resources apply --file "${file}"
old holder add @acme/kim '{"profile":{"displayName":"Kim","timeZone":"Asia/Seoul","department":"Accounts"}}' >/dev/null
old holder add @acme/blank '{}' >/dev/null
old tenant get -o json @acme | jq -e --arg ref "${ref}" \
	'.config.profile | .fill == true and .slackSecretRef == $ref' >/dev/null || die "legacy tenant profile missing"
old profile-provider get -o json @acme/shared | jq -e --arg id "${id}" \
	'.id == $id and .spec.kind == "slack" and .spec.slackSecretRef == null' >/dev/null || die "expected tenant inheritance"
for who in kim blank; do
	old holder get -o json "@acme/${who}" | jq -S . >"${work}/${who}.json"
done

# A dry run checks schema readiness without migrating. Use the normal CLI
# to make the new column first, with no resources to change.
printf 'resources: []\n' >"${work}/empty.yaml"
new resources apply --file "${work}/empty.yaml"

cat >"${file}" <<EOF
resources:
  - kind: Tenant
    alias: acme
    name: Acme
    config:
      profile:
        default_provider: roster
        personal_types: [composed]
  - kind: ProfileProvider
    tenant: acme
    alias: shared
    id: ${id}
    name: Shared
    spec: {kind: slack, slack_secret_ref: "${ref}"}
EOF

# Compare the rows, including their versions. The plan must not write them,
# and the second apply must leave the versions from the first one alone.
rows() {
	new tenant get -o json @acme | jq -S .
	new profile-provider get -o json @acme/shared | jq -S .
}
rows >"${work}/initial"
new resources apply --file "${file}" --dry-run >"${work}/dry"
rows | cmp - "${work}/initial" || die "the dry run changed a row"
grep '^~ ' "${work}/dry" >"${work}/plan" || die "no transition planned"
new resources apply --file "${file}" >"${work}/applied"
cmp "${work}/plan" "${work}/applied" || die "the plan and the writes differ"
rows >"${work}/updated"
new resources apply --file "${file}" >"${work}/repeat"
grep -q '^[+~!]' "${work}/repeat" && die "a second apply was not a no-op"
rows | cmp - "${work}/updated" || die "the repeat changed a row"

new profile-provider get -o json @acme/shared | jq -e --arg id "${id}" --arg ref "${ref}" \
	'.id == $id and .spec.kind == "slack" and .spec.slackSecretRef == $ref' >/dev/null || die "lost the provider or its reference"
new tenant get -o json @acme | jq -e '
	.config.profile.defaultProvider == "roster" and .config.profile.personalTypes == ["composed"] and
	.labels["roster.declared.config"] == "profile.default_provider,profile.personal_types"
' >/dev/null || die "the tenant policy or its declared keys changed unexpectedly"

for who in kim blank; do
	new holder get -o json "@acme/${who}" | jq -eS 'select(.profilePending != true) | del(.profilePending)' \
		| cmp - "${work}/${who}.json" || die "existing holder ${who} changed or became pending"
done
new holder add @acme/lee '{}' >/dev/null
new holder get -o json @acme/lee | jq -e '.profilePending == true' >/dev/null || die "new holder not pending"
new trail rows >/dev/null
echo "profile upgrade: ok, same provider and profiles, only the new holder pending"
