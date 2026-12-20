#!/usr/bin/env bash
# CI runs each part against its own PostgreSQL service. One test process
# still owns a whole top-level test, including all its subtests.
set -euo pipefail
cd "$(dirname "$0")/.."
: "${PDTEST_POSTGRES:?set PDTEST_POSTGRES to the test database}"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
flags=(-count=1 -timeout 30m)
case "${1:-}/${2:-}" in
postgres/other)
	# .test includes external tests and their helpers. A new package that
	# reaches pdtest (including via rostertest) or pgx joins automatically.
	# wasm/schema imports pdtest for its update flag and checks SQLite SQL.
	go list -test -json=ImportPath,Deps ./... | jq -r '
		select(.ImportPath | endswith(".test"))
		| select(.Deps | index("github.com/lesomnus/payday/pdtest") or index("github.com/jackc/pgx/v5"))
		| .ImportPath | rtrimstr(".test")
		| select(. != "github.com/lesomnus/roster/cmd" and . != "github.com/lesomnus/roster/wasm/schema")
	' >"$work/packages"
	mapfile -t packages <"$work/packages"
	if [ "${#packages[@]}" = 0 ]; then
		echo "no PostgreSQL test packages found" >&2
		exit 1
	fi
	# The go job already inspects the Wasm linker's dump.
	flags+=(-skip '^TestTheSandboxLetsTheLinkerPruneMethods$')
	;;
postgres/[12]|race/[12])
	if [ "$1" = race ]; then flags+=(-race); fi
	packages=(./cmd)

	go test "${flags[@]}" -list '^(Test|Fuzz|Example)' ./cmd |
		python3 scripts/cmd-parts.py "$1" "$2" >"$work/tests"
	read -r probe <"$work/tests"
	flags+=(-run "^($(paste -sd '|' "$work/tests"))$")
	;;
*)
	echo "usage: $0 postgres {1|2|other} or $0 race {1|2}" >&2
	exit 2
	;;
esac

# Print each package's result and the output of failed tests. Keep go's
# exit status even if the failure was in a build before the first test.
status=0
go test "${flags[@]}" -json "${packages[@]}" >"$work/results" || status=$?
jq -rj -s '
	(map(select(.Action == "fail" and .Test != null) | [.Package, .Test])) as $failed
	| .[]
	| select(.Action == "output" or .Action == "build-output")
	| select(.Test == null or ([.Package, .Test] as $k | any($failed[]; . == $k)))
	| .Output' "$work/results"
if [ "$status" != 0 ]; then exit "$status"; fi

if [ "$2" != other ]; then
	# A successful go test can also mean no tests matched the expression.
	jq -r 'select(.Action == "run" and (.Test | contains("/") | not)) | .Test' "$work/results" >"$work/ran"
	diff -u <(sort "$work/tests") <(sort "$work/ran")
	echo "$(wc -l <"$work/ran") top-level tests ran in cmd"
	jq -rs '[.[] | select(.Action == "pass" and .Test != null and (.Test | contains("/") | not))]
		| sort_by(.Elapsed) | reverse | .[] | select(.Elapsed >= 5) | "\(.Elapsed | round) \(.Test)"' "$work/results"
	jq -es --arg probe "$probe" 'any(.[]; .Test == $probe and .Action == "pass")' "$work/results" >/dev/null || {
		echo "::error::$probe did not pass on PostgreSQL"
		exit 1
	}
fi
