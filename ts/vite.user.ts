import { defineConfig, type Plugin } from 'vite'
import react from '@vitejs/plugin-react'
import { fileURLToPath } from 'node:url'

// Every path found from this file's own place, and `PORT`, where it is set, the
// port, strictly: `vite.console.ts` says why, for each.
const here = (p: string): string => fileURLToPath(new URL(p, import.meta.url))

const port = (): { port?: number; strictPort?: boolean } => {
	const v = process.env['PORT']
	if (v === undefined) return {}
	const n = Number(v)
	if (!/^[0-9]+$/.test(v) || n < 1 || n > 65535) {
		throw new Error(`PORT is ${JSON.stringify(v)}, which is no port: a number from 1 to 65535, or unset for the default`)
	}

	return { port: n, strictPort: true }
}

// `VITE_SANDBOX_SIGNED_IN` without `VITE_SANDBOX` is refused, saying so:
// `vite.console.ts` says why.
const signedInNeedsSandbox: Plugin = {
	name: 'roster:sandbox-signed-in',
	configResolved({ env }) {
		if (env['VITE_SANDBOX_SIGNED_IN'] !== undefined && env['VITE_SANDBOX'] === undefined) {
			throw new Error(
				'VITE_SANDBOX_SIGNED_IN is set and VITE_SANDBOX is not: it signs in as the person a sandbox seeds, and without one there is nobody to be -- set VITE_SANDBOX beside it, or leave VITE_SANDBOX_SIGNED_IN out',
			)
		}
	},
}

// The user console: what `server.http` serves at `/` when `server.console.dir`
// names a build. The third of the UIs this package builds from its own root
// over the same `lib/` and `gen/`; `vite.console.ts` is the admin console's and
// `vite.account.ts` is the account app's.
//
// It is `vite.console.ts` line for line, and the four things it repeats are the
// four that bite whoever serves a sandbox -- each of them fails confusingly,
// and none of them is payday's to fix. Written out rather than shared, because
// a shared base config would be one more indirection between the symptom and
// the sentence that explains it, and the whole value of these comments is that
// they are where somebody lands.
export default defineConfig({
	root: here('user'),
	// Its own dependency-optimizer cache, and not the default.
	//
	// The default is `<the nearest package.json>/node_modules/.vite`, which is
	// `ts/` -- one directory for every config. `scripts/e2e.sh` runs several dev
	// servers at once, and a page's modules are invalidated the moment
	// **another** server optimizes a set this one did not: the browser is then
	// answered `504 Outdated Optimize Dep` for modules it already has, and the
	// page never finishes.
	//
	// And one of its own signed in, as `vite.console.ts` says.
	cacheDir: here(`node_modules/.vite-user${process.env['VITE_SANDBOX_SIGNED_IN'] === undefined ? '' : '-signed-in'}`),
	base: '/',
	// The same `public/` as the admin console, which is where `npm run wasm`
	// puts `app.wasm` and `wasm_exec.js`. One module publishes every entry
	// point (`wasm/main.go`), so the two sandboxes are one build and one cache
	// entry, and the page each is comes down to the name it dials.
	publicDir: here('public'),
	build: { outDir: here('dist/user'), emptyOutDir: true },
	plugins: [react(), signedInNeedsSandbox],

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
