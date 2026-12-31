#!/usr/bin/env bash
# Everything CI decides on, in one command, so that a green run at a desk means
# what a green run there means.
#
# It did not, and that is why this exists. roster's gates were a list in
# `CLAUDE.md` for somebody to remember, and the two that got forgotten were the
# two no compiler complains about: a generated file that was not regenerated
# **compiles perfectly and is wrong**, and `gofmt` cares about a rename that
# nothing else in the repository notices. Both were found by a red push after a
# green afternoon. A gate nobody can run in one command is a gate that runs
# after the push.
#
# It takes whatever it is handed, so the ordinary narrowing still works:
#
#     ./scripts/test.sh                  # the gate
#     ./scripts/test.sh -run Wall        # while working on one thing
#
# `PDTEST_POSTGRES` is obeyed by the tests rather than by this, so the other
# half of CI is the same command with it set -- everything roster generates is
# SQL, and SQLite is permissive in the directions that hide a mistake:
#
#     PDTEST_POSTGRES='postgres://app:app@127.0.0.1:5432/app?sslmode=disable' ./scripts/test.sh
#
# # What it does not cover
#
# `buf breaking`, which CI runs against `origin/main`. That is a question about
# this branch's relationship to the branch rather than about this checkout, it
# needs a ref a shallow clone does not have, and breaking the wire on purpose is
# a migration somebody argues for in a review -- from the first app's launch on;
# until then it is a one-time exception in `buf.yaml` (CLAUDE.md). It is the one
# thing that can be red here after this is green.
set -o errexit
set -o pipefail

__root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${__root}"

# First because it is the cheapest thing here and the only one whose answer is
# the same on every machine. `node_modules` is filtered rather than excluded by
# path, because gofmt walks what it is given and a vendored Go file in there is
# nobody's to format.
echo "== gofmt"
if v="$(gofmt -l . | grep -v node_modules || true)"; [ -n "${v}" ]; then
	echo "not gofmt'd:" >&2
	echo "${v}" >&2
	echo >&2
	echo "    gofmt -w ${v}" >&2
	exit 1
fi

echo "== roster"
go build ./...
go vet ./...
# The suite, which includes the documentation: `cli/docs_test.go` opens every
# path, command, test name, variable and link the pages and the comments name.
# That is here rather than in a script of its own because it needs the command
# tree this binary builds, which is a Go call and not a `--help` to parse.
go test -count=1 "$@" ./...

# What no compiler and no test can see.
#
# `doctor` is the one that finds a layer with no `WithDriver` -- which fails at
# run time, only inside a transaction, and only once somebody calls a
# multi-write RPC. `gen --check` is the one that finds the file a commit did not
# carry.
#
# `--ts` because that is what CI runs, and the check without it passes while
# `ts/gen` is a schema behind: a green local run and a red one on the branch.
# It needs the plugin, so a checkout with no `node_modules` is told to install
# rather than told the TypeScript is fine.
echo "== what no compiler and no test can see"
if [ ! -x ts/node_modules/.bin/protoc-gen-es ]; then
	echo "no protoc-gen-es, so the TypeScript half cannot be checked:" >&2
	echo >&2
	echo "    npm ci --prefix ts" >&2
	exit 1
fi
go tool pd doctor .
go tool pd gen --check --ts .

# That the account app is a consumer and only a consumer (`account/`): it
# reaches roster over the wire with a key
# an operator minted, and if it could reach past that it would be the second
# thing in this repository that can. `server/front` is the one exception --
# `Hostname`, a pure function both sides have to agree on.
# The directory (`ldap/`) is held to the same: a second consumer, the same
# one exception (`front.Address`, so an address is looked up as it is stored).
# `arrives/` is held to it too, though no process is it: it is the relying-party
# half both front doors import, so anything it reaches, they reach. It takes the
# same `server/front` exception the account app does, and for the same reason --
# normalising an address is one function and a copy of it is an index comparing
# strings roster never compares.
#
# So is the Login App (`login/`), with the same exception for the same reason:
# a host is named as it is stored (`front.Hostname`), and what else it reads
# of roster is `rstr` and `frontdoor`.
#
# And `standing/`, which no process here is either: it is what an app in
# another repository imports to keep asking roster after a sign-in, and an app
# beside roster has the wire and nothing else. `reach/` is its sibling, for
# what somebody may call, and is held to the same. And `terminal/`, the client
# of the account app's terminal sign-in an app imports, which reaches less
# than any of them -- the standard library alone, held by its own test -- and
# is in this list for what the list is: what a client of roster imports. So is
# `bearer/`, which checks a token an app was handed, over HTTP, and is held to
# the standard library the same way, and `door/`, which is `bearer` answering a
# reverse proxy (#819).
#
# And `frontdoor/`, the sign-in an app mounts: the account app and the Login
# App import it, so anything it reaches, they reach. It writes the two headers,
# and takes their names from `rstr` (#710).
#
# And `tenancy/`, the layer an app writes to call roster as one tenant or
# another: the tenants it serves, and the context a call goes out with (#710).
# It is what an app in another repository imports first, so it reaches roster
# as one does.
#
# And `relying/`, what a relying party of roster's issuer adds to payday's
# sign-in: it asks roster through `standing` and reaches it as `standing` does
# (#711).
#
# And `person/`, the third thing an app keeps asking beside `standing` and
# `reach`: who somebody is, for a screen (#715).
#
# And `relay/`, roster's own services answered at an app for the person its
# session names (#808).
#
# And `signin/`, how an app's command line signs a person in, with `authcmd/`,
# the commands over it: a password goes through the front doors as a browser's
# does, and a program somebody installs carries none of roster's server (#909).
#
# `rostertest/` is on the other side: roster itself for a test, built from
# `cmd` and `cli`, so a consumer that imported it would reach roster around
# the wire as surely as one importing `cmd`. Their tests stand it up, which
# this reads nothing of: it reads a package's own imports. So is `embedded/`,
# roster inside an app's own process, which `rostertest` is built on (#713):
# an app imports it, and a consumer that did would hold roster's own door.
echo "== the consumers reach roster only over the wire"
for pkg in ./account/ ./arrives/ ./authcmd/ ./bearer/ ./door/ ./frontdoor/ ./ldap/ ./login/ ./person/ ./profilepull/ ./reach/ ./relay/ ./relying/ ./scim/ ./signin/ ./standing/ ./tenancy/ ./terminal/; do
	if go list -f '{{join .Imports "\n"}}' "${pkg}" | grep -E '^github.com/lesomnus/roster/(internal|cmd|server/|rostertest$|embedded$)' | grep -v '^github.com/lesomnus/roster/server/front$'; then
		echo "${pkg} imports a server package; it is a consumer and reaches roster over the wire" >&2
		exit 1
	fi
done

# That the sandbox still does not carry what only a process can use.
#
# `cli/` exists so that the database engines and ent's migration engine are
# linked into `roster` and not into the module a browser downloads (`cli/cli.go`
# says why, with the megabytes). Nothing fails when that slips: the page works,
# and it works thirty-five megabytes heavier. So it is checked here, over the
# **Wasm** build, which is the graph that matters -- `go list -deps` under
# `GOOS=js` is exactly what the linker will follow. `rostertest/` and
# `embedded/` are outside roster's own entry point. The second entry point
# below uses the public embedding API, just as a consumer would (#913).
echo "== the sandboxes carry no engine they cannot use"
deps="$(GOOS=js GOARCH=wasm go list -deps ./wasm ./examples/embedded/wasm)"
if grep -E '^(ariga\.io/atlas|github.com/jackc/pgx|github.com/hashicorp/hcl|github.com/zclconf/go-cty|github.com/lesomnus/roster/internal/ent/migrate$)' <<<"${deps}"; then
	echo "the wasm module links a migration engine or a driver it cannot open; see cli/cli.go" >&2
	exit 1
fi
# Nor the language a `Watch` filter is written in. CEL compiles the filters of
# payday's `ResourceService`, which roster serves from neither the process nor
# the page, and it was in both by an import alone: `server/pd` imports
# `payday/resource` for the recorder every app wires, and that package carried
# cel-go until payday#163 moved it into a package of its own. That was 9.8 MB
# of the module and 36 packages, for a filter nothing here reads. A process
# that one day serves the filters imports it in `cli/`, as it does a driver.
if grep -E '^(cel\.dev/|github.com/google/cel-go|github.com/antlr4-go/)' <<<"${deps}"; then
	echo "the wasm module links CEL, which compiles Watch filters for a ResourceService it does not serve; see payday's docs/migrating.md" >&2
	exit 1
fi
# And what no graph shows: a method called by index anywhere the sandbox can
# reach keeps every exported method of every type, used or not -- 33 MB of the
# module until payday#170, through a package the sandbox has to link. Only the
# linker's own dump says so, and reading it is a test in the suite above,
# `wasm/sandbox/link_test.go`.

# That roster still builds for the browser, which is a promise `ts/` already
# makes -- there is a `wasm` script and a sandbox that loads what it produces --
# and one that is kept only by being checked.
echo "== for the browser"
GOOS=js GOARCH=wasm go build ./...
# Have payday check and build the consumer with the tags the browser uses.
./examples/embedded/build.sh

# Locally this command checks the pages too, and the package an app's page takes
# (`npm/`). In CI the required ts job runs those same builds on a separate
# runner, even if the Go suite fails.
if [ "${ROSTER_CI_TS_JOB:-0}" != 1 ]; then
	echo "== the pages"
	npm --prefix ts run build

	echo "== the package an app's page takes"
	if [ ! -x npm/node_modules/.bin/tsc ]; then
		echo "npm/ has no node_modules, so its package cannot be checked:" >&2
		echo >&2
		echo "    npm ci --prefix npm" >&2
		exit 1
	fi
	npm --prefix npm run check
	npm --prefix npm test
	npm --prefix npm run build
fi
