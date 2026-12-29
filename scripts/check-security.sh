#!/usr/bin/env bash
# Local maintainer check. Ask about coverage without reading any alert body.
# The repository's Actions token need not have access to these settings.
set -euo pipefail
cd "$(dirname "$0")/.."
repo='repos/{owner}/{repo}'
failed=0
missing() {
	printf 'CHECK  %s\n' "$*" >&2
	failed=1
}
setting() {
	case "$2" in
	enabled) printf 'OK     %s enabled\n' "$1" ;;
	disabled) missing "$1 disabled" ;;
	*) missing "$1 setting unavailable" ;;
	esac
}
feed() {
	if gh api -X HEAD --silent "$repo/$1"; then
		printf 'OK     %s accessible\n' "$1"
	else
		missing "$1 unavailable"
	fi
}

metadata=$(gh api "$repo" --jq '{default_branch, security: ((.security_and_analysis // {}) | map_values(.status))}')
branch=$(jq -r '.default_branch' <<<"$metadata")
sha=$(gh api "$repo/branches/$branch" --jq '.commit.sha')
printf 'Checking %s at %s\n' "$branch" "$sha"

# Query one dependency per manifest. A count on its own can report zero
# until the dependency connection is requested.
if manifests=$(gh api graphql -F owner='{owner}' -F repo='{repo}' -f query='
	query($owner: String!, $repo: String!) {
		repository(owner: $owner, name: $repo) {
			dependencyGraphManifests(first: 100) {
				nodes { filename parseable exceedsMaxSize dependencies(first: 1) { totalCount } }
			}
		}
	}' --jq '.data.repository.dependencyGraphManifests.nodes'); then
	for file in go.mod ts/package-lock.json npm/package-lock.json; do
		if jq -e --arg file "$file" 'any(.[]; .filename == $file and .parseable and
			.exceedsMaxSize == false and .dependencies.totalCount > 0)' <<<"$manifests" >/dev/null; then
			printf 'OK     %s has indexed dependencies\n' "$file"
		else
			missing "$file missing, unreadable or empty in the dependency graph"
		fi
	done
else
	missing "dependency graph unavailable"
fi

feed vulnerability-alerts
feed dependabot/alerts
settings=$(jq '.security' <<<"$metadata")
for key in secret_scanning secret_scanning_push_protection; do
	setting "$key" "$(jq -r --arg key "$key" '.[$key]' <<<"$settings")"
done
case "$(jq -r '.dependabot_security_updates' <<<"$settings")" in
disabled) echo "OK     Dependabot security update PRs disabled" ;;
enabled) missing "Dependabot security updates enabled alongside Renovate" ;;
*) missing "Dependabot security update setting unavailable" ;;
esac
feed secret-scanning/alerts
feed code-scanning/alerts

# A successful analysis can outlive a change to the selected languages,
# even at the tip of the default branch.
if ! setup=$(gh api "$repo/code-scanning/default-setup" --jq '{state, languages}') ||
	! jq -e '.state == "configured"' <<<"$setup" >/dev/null; then
	missing "CodeQL default setup disabled or unavailable"
elif ! jq -e '.languages | type == "array"' <<<"$setup" >/dev/null; then
	missing "CodeQL default setup languages unavailable"
elif analyses=$(gh api -X GET "$repo/code-scanning/analyses" -f ref="refs/heads/$branch" -F per_page=100 \
	--jq '[.[] | select(.tool.name == "CodeQL") | {category, commit_sha, error}]'); then
	for lang in go javascript-typescript; do
		# Either alias selects the combined JavaScript/TypeScript analysis.
		if ! jq -e --arg lang "$lang" 'any(.languages[]; . == $lang or
			($lang == "javascript-typescript" and (. == "javascript" or . == "typescript")))' \
			<<<"$setup" >/dev/null; then
			missing "CodeQL $lang not selected in default setup"
			continue
		fi
		state=$(jq -r --arg lang "$lang" --arg sha "$sha" '
			[.[] | select(.category == ("/language:" + $lang) and .commit_sha == $sha)][0] |
			if . == null then "missing or pending" elif (.error | length) > 0 then "failed" else "completed" end' <<<"$analyses")
		if [ "$state" = completed ]; then
			printf 'OK     CodeQL %s completed\n' "$lang"
		else
			missing "CodeQL $lang $state"
		fi
	done
else
	missing "CodeQL analyses unavailable"
fi
echo "Coverage only. Review findings, delivery and PR checks separately."
exit "$failed"
