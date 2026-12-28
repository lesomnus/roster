import { defineConfig, type Plugin } from 'vite'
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

// `VITE_SANDBOX_SIGNED_IN`, beside `VITE_SANDBOX`, opens the page signed in as
// the person the sandbox seeds (`lib/sandbox-seeded.ts`). Without a sandbox
// there is nobody seeded and the page holds no password, so the flag alone is
// refused, saying so -- read from the resolved configuration, which holds what
// the page will see, from the environment and from a `.env` alike.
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

// Emulate the Go listener for dev and preview. The build contains no mode.
const configEndpoint: Plugin = {
	name: 'roster:console-config',
	configureServer: serveMode,
	configurePreviewServer: serveMode,
}

function serveMode(server: import('vite').ViteDevServer | import('vite').PreviewServer) {
	const mode = server.config.mode === 'tenant' ? 'tenant' : 'operator'
	server.middlewares.use('/console-config.json', (_req, res) => {
		res.setHeader('Content-Type', 'application/json')
		res.setHeader('Cache-Control', 'no-store')
		res.end(JSON.stringify({ mode }))
	})
}

export default defineConfig(({ mode }) => ({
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
	//
	// And one of its own for a server started with `VITE_SANDBOX_SIGNED_IN`,
	// for the same reason: `scripts/e2e.sh` runs this configuration twice at
	// once, on the form and signed in, and two servers optimizing into one
	// directory is the race above.
	cacheDir: here(`node_modules/.vite-console-${mode}${process.env['VITE_SANDBOX_SIGNED_IN'] === undefined ? '' : '-signed-in'}`),
	base: '/',
	publicDir: here('public'),
	build: { outDir: here('dist/console'), emptyOutDir: true },
	plugins: [react(), signedInNeedsSandbox, configEndpoint],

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
}))
