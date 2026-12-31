#!/usr/bin/env bash
# Build the consumer with payday's usual checks plus the native parts of
# roster. Its migration package belongs to a different app from the caller.
set -o errexit
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
out="${1:-examples/embedded/dist}"
go tool pd sandbox build -o "${out}" \
	--deny github.com/lesomnus/roster/cli/... \
	--deny github.com/lesomnus/roster/internal/native/... \
	--deny github.com/lesomnus/roster/internal/ent/migrate \
	examples/embedded
cp examples/embedded/{index.html,worker.js} "${out}/"
cp ts/node_modules/sqlite3-wasm-go/dist/index.es.js "${out}/sqlite.js"
