import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import { fileURLToPath } from 'node:url'

// Every path here is found from this file's own place, not from the process's
// directory: `cd ts/console && vite --config ../vite.console.ts` serves what
// `cd ts && vite --config vite.console.ts` serves. A tool that starts each dev
// server in a directory of its own, and holds the listener to being inside it,
// starts this one in `ts/console` (`CLAUDE.md`, *Working on the pages in a
// design tool*).
const here = (p: string): string => fileURLToPath(new URL(p, import.meta.url))

// `PORT`, where it is set, is the port, and strictly: a tool that was told a
// port finds the page there or is told the start failed, rather than finding
// it on the next free one. A `PORT` that is no port is refused, saying so.
// Where it is not set, nothing changes: the npm scripts' `--port`, and Vite's
// own default and its moving on from a port in use. A `--port` on the command
// line still wins over this, as it wins over anything a config says.
const port = (): { port?: number; strictPort?: boolean } => {
	const v = process.env['PORT']
	if (v === undefined) return {}
	const n = Number(v)
	if (!/^[0-9]+$/.test(v) || n < 1 || n > 65535) {
		throw new Error(`PORT is ${JSON.stringify(v)}, which is no port: a number from 1 to 65535, or unset for the default`)
	}

	return { port: n, strictPort: true }
}

// The admin console: one of the two UIs this package builds, each from its own root
// over the same `lib/` and `gen/`. `vite.account.ts` is the other.
//
// What it takes to serve the sandbox, which is two things and neither is
// payday's to fix. Both fail confusingly, which is why they are written out
// rather than left to a README.
export default defineConfig({
	root: here('console'),
	// Its own dependency-optimizer cache, and not the default.
	//
	// The default is `<the nearest package.json>/node_modules/.vite`, which is
	// `ts/` -- one directory for all three configs. `scripts/e2e.sh` runs two
	// dev servers at once, and a page's modules are invalidated the moment the
	// **other** server optimizes a set this one did not: the browser is then
	// answered `504 Outdated Optimize Dep` for modules it already has, and the
	// page never finishes. It cost an afternoon, presenting as the sandbox spec
	// timing out while passing on its own -- because alone, the other server is
	// never driven and so never re-optimizes.
	cacheDir: here('node_modules/.vite-console'),
	base: '/',
	publicDir: here('public'),
	build: { outDir: here('dist/console'), emptyOutDir: true },
	plugins: [react()],

	// The worker `@lesomnus/grpc-dgram` starts is
	// `new URL("./wasm/worker.mjs", import.meta.url)`, and dependency
	// pre-bundling rewrites the module into `.vite/deps/` -- where that relative
	// URL resolves to nothing. The failure is "the worker itself failed", which
	// does not mention bundling.
	optimizeDeps: { exclude: ['@lesomnus/grpc-dgram'] },

	server: {
		// Every interface, not the loopback: this is developed in a container,
		// and a dev server bound to 127.0.0.1 there is one the host's browser
		// cannot reach. `scripts/e2e.sh` still checks and dials 127.0.0.1, which
		// a listener on 0.0.0.0 answers.
		host: true,
		// `PORT`, strictly, where it is set; nothing where it is not.
		...port(),

		// SQLite in a Worker cancels work with a `SharedArrayBuffer`, which does
		// not exist without cross-origin isolation. The symptom is "it works on
		// the other dev server".
		headers: {
			'Cross-Origin-Opener-Policy': 'same-origin',
			'Cross-Origin-Embedder-Policy': 'require-corp',
		},
	},
})
