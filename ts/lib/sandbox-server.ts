/**
 * roster's sandbox server, as a page starts one: `start({ server })`.
 *
 * It is the only file here that says which server that is -- the module, the
 * worker that runs it, and its name among the sandboxes of the origin. What a
 * page wants of the start is `sandbox.ts`'s.
 *
 * Everything is said under the calling page's **base**, because each page's
 * Vite config serves `public/` with it: the origin's root is right while the
 * base is `/` and is a 404 that reads as "the sandbox never comes up" the
 * moment a deployment moves it.
 *
 * # The worker is ours, and it has to be
 *
 * Two things must be in the **same realm** and neither package can put them
 * there for the other. `sqlite3-wasm-go` installs the global the Go driver
 * looks for; `@lesomnus/grpc-dgram` runs the module that looks for it.
 * Importing the driver on the main thread installs it in the wrong realm, and
 * what you get is the instance exiting with
 *
 *     sqlite3-wasm: globalThis["sqlite3-wasm-go"] is not installed
 *
 * which names the problem exactly and does not say that the answer is two lines
 * in a file of your own -- `sandbox-worker.ts`, beside this one.
 *
 * @module
 */

import type { Server } from '@lesomnus/payday/sandbox'

// With `?worker&url`, which Vite answers with the URL of the worker **built**,
// its imports bundled, in `vite build` as on the dev server.
import worker from './sandbox-worker.ts?worker&url'

export const server: Server = {
	name: 'roster',

	worker,

	// What `npm run wasm` writes into `public/`.
	url: import.meta.env.BASE_URL + 'app.wasm',
	wasmExec: import.meta.env.BASE_URL + 'wasm_exec.js',
}
