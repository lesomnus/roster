#!/usr/bin/env bash
# Render exactly what the operator would apply. Neither command needs a cluster.
set -euo pipefail
cd "$(dirname "$0")/.."
manifest=$(mktemp)
trap 'rm -- "$manifest"' EXIT
if command -v kustomize >/dev/null; then
    kustomize build examples/shared-cluster >"$manifest"
else
    kubectl kustomize examples/shared-cluster >"$manifest"
fi
SHARED_CLUSTER_MANIFEST="$(realpath "$manifest")" go test -count=1 -v ./cmd \
    -run '^(TestSharedCluster|TestACookieWithoutSecureBesideAnHttpsBaseIsRefused|TestAFrontDoorsAddressLimitIsSaidWhole)$'
