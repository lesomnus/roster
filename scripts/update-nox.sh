#!/usr/bin/env bash
set -euo pipefail

ts=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../ts" && pwd)
repository=https://github.com/lesomnus/nox.git
old_package=$(cd "$ts" && node -p 'require("./package.json").dependencies["@lesomnus/nox"]')
if [[ ! $old_package =~ ^file:vendor/lesomnus-nox-[a-zA-Z0-9.-]+\.tgz$ ]]; then
	printf 'Expected a vendored @lesomnus/nox package, found %s\n' "$old_package" >&2
	exit 1
fi
old_archive=${old_package#file:}

latest=$(git ls-remote --exit-code "$repository" refs/heads/main | cut -f1)
if [[ -f $ts/vendor/nox-revision && -f $ts/$old_archive && $(cat "$ts/vendor/nox-revision") == "$latest" ]]; then
	printf 'Nox is already up to date at %s\n' "$latest"
	exit 0
fi

work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
git clone --depth 1 --branch main "$repository" "$work/nox"
revision=$(git -C "$work/nox" rev-parse HEAD)
version=$(cd "$work/nox" && node -p 'require("./package.json").version')
archive="vendor/lesomnus-nox-${version}-${revision:0:12}.tgz"

mkdir -p "$work/roster"
cp "$ts/package.json" "$ts/package-lock.json" "$work/roster/"
cp -R "$ts/vendor" "$work/roster/"
(
	cd "$work/nox"
	npm ci --no-audit --no-fund
	npm pack --quiet --pack-destination "$work"
)
cp "$work/lesomnus-nox-${version}.tgz" "$work/roster/$archive"
(
	cd "$work/roster"
	npm install --package-lock-only --ignore-scripts --no-audit --no-fund "file:$archive"
)

mv "$work/roster/$archive" "$ts/$archive"
mv "$work/roster/package.json" "$work/roster/package-lock.json" "$ts/"
printf '%s\n' "$revision" > "$ts/vendor/nox-revision"
if [[ $old_archive != "$archive" ]]; then
	rm -- "$ts/$old_archive"
fi
printf 'Pinned Nox %s at %s\n' "$version" "$revision"
