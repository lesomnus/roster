# Nox package

Roster installs the compiled Nox archive from this directory. `nox-revision`
records the exact upstream commit, and `package-lock.json` records the archive's
integrity. [Nox source](https://github.com/lesomnus/nox)

Run the updater from the Roster repository to fetch, pack and pin upstream `main`.

```sh
./scripts/update-nox.sh
npm ci --prefix ts
npm run check --prefix ts
```

The **Update Nox** workflow checks upstream daily after it reaches Roster `main`.
It builds the three UIs and stages changes on `deps/nox-main`. Set the repository
secret `NOX_UPDATE_TOKEN` to a Roster-scoped token with write access to Contents
and Pull requests to have the workflow open or refresh the PR with regular CI.
The workflow summary links to the staged update when the secret is absent.

The scoped Monaco override in `package.json` keeps roster's existing Monaco
version. Nox declares an optional `^0.55.0` editor peer; this app consumes only
the core UI entry and does not use `@lesomnus/nox/editor`.
