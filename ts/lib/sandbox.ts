/**
 * A console's server, in the page. Both of them use this one.
 *
 * A reload is a fresh deployment: two new databases, `roster init` run again,
 * nothing left over. Somebody working on either console starts no backend,
 * migrates nothing, and does not have to remember what state they left it in.
 *
 * One module because one `app.wasm` publishes every entry point a deployment
 * would open a listener for (`wasm/main.go`) -- so the admin console and the
 * user console are one download and one compile, and which one a page is comes
 * down to the name it dials.
 *
 * # It answers with a transport and nothing else
 *
 * Which is the whole reason a sandbox is worth having: everything above is
 * transport-blind, so the sandbox and a real server are the same code with a
 * different argument. Code that only ever ran against a fake is code that has
 * never run.
 *
 *	createDrpcTransport(sock.dial())        // sandbox
 *	createConnectTransport({ baseUrl })     // a real server
 *
 * # Signing in works, and the cookie does not
 *
 * `AuthService` is served for real and the password is checked by the same
 * `vouch`, so a wrong one is refused on screen. What cannot work is the cookie:
 * a message port has no browser cookie jar, so `set-cookie` reaches nobody.
 *
 * The server behind it is `auth.Plain`, so every call after the sign-in is
 * vouched for whether or not the cookie stuck — which is what lets this file
 * answer a transport and nothing above it know the difference. The cost is that
 * a wrong password refuses the sign-in and does not lock the rest of the page.
 * That is a sandbox being a sandbox; see `wasm/main.go`.
 *
 * # What used to be here
 *
 * The download, counted; the module compiled from one half of the split body
 * while the other half was counted; and the Cache API entry with its
 * `If-None-Match` revalidation, because a browser will not keep a
 * seventy-megabyte entry in its own HTTP cache whatever the server answers.
 * All of it is `@lesomnus/payday/sandbox` now, which is where it belonged —
 * every payday app's page has the same problem and would solve it the same
 * way. What is left here is the two things that are roster's: the entry points
 * a page dials beside the default one, and the name of the cache.
 *
 * # Two things will bite whoever serves this
 *
 * Neither is payday's to fix and both fail confusingly.
 *
 *   - **`Cross-Origin-Opener-Policy: same-origin` and
 *     `Cross-Origin-Embedder-Policy: require-corp`.** SQLite in a Worker
 *     cancels work with a `SharedArrayBuffer`, which does not exist without
 *     cross-origin isolation. The symptom is "it works on the other dev
 *     server". `ts/vite.console.ts` sets both.
 *   - **`wasm_exec.js` is the toolchain's.** It is the JS half of the Go
 *     runtime and is version-coupled to the compiler that built the module, so
 *     a vendored copy pins the wrong one:
 *
 *         cp "$(go env GOROOT)/lib/wasm/wasm_exec.js" ./public/
 *
 * @module
 */

import { Code, ConnectError, type Transport } from '@connectrpc/connect'
import { createDrpcTransport } from '@lesomnus/grpc-dgram/transport/connect'
import type { Sandbox as Runtime } from '@lesomnus/payday/sandbox'

/** Default and named transports share one per-tab server. */
export interface Sandbox {
	readonly transport: Transport
	readonly dev: Transport
	dial(entryPoint: string, door?: 'dev'): Transport
}

// Roster's named ports bypass Payday's default transport. The overlay must
// disconnect these calls too, including streams already in progress.
export function connect(box: Runtime) {
	const sock = box.sock
	if (!sock) throw new Error('Roster requires a sandbox per tab.')
	let network = new AbortController()
	const runtime: Runtime = {
		...box,
		get state() { return box.state },
		get reachable() { return box.reachable },
		set reachable(value) {
			if (box.reachable === value) return
			box.reachable = value
			if (value) network = new AbortController()
			else network.abort(new ConnectError('Sandbox offline', Code.Unavailable))
		},
	}
	const signal = () => network.signal
	// Reuse the same named worker ports when switching back after sign-out.
	const ports = new Map<string, Transport>()
	const sandbox: Sandbox = {
		transport: withLatency(box.transport, signal),
		dev: withLatency(box.dev, signal),
		dial(entryPoint, door) {
			const key = entryPoint + ':' + (door ?? '')
			let port = ports.get(key)
			if (!port) {
				port = withLatency(createDrpcTransport(sock.dial({ entryPoint, ...(door ? { door } : {}) })), signal)
				ports.set(key, port)
			}
			return port
		},
	}
	return { runtime, sandbox }
}

function withLatency(inner: Transport, network: () => AbortSignal): Transport {
	function linked(signal?: AbortSignal) {
		return signal ? AbortSignal.any([signal, network()]) : network()
	}
	return {
		async unary(method, signal, timeout, headers, input, context) {
			const active = linked(signal)
			const remaining = await waitForLatency(active, timeout)
			return inner.unary(method, active, remaining, headers, input, context)
		},
		async stream(method, signal, timeout, headers, input, context) {
			const active = linked(signal)
			const remaining = await waitForLatency(active, timeout)
			return inner.stream(method, active, remaining, headers, input, context)
		},
	}
}

/** Delay dispatch once per RPC, including when opening a stream. */
async function waitForLatency(signal: AbortSignal, timeout: number | undefined): Promise<number | undefined> {
	if (signal.aborted) throw ConnectError.from(signal.reason, Code.Canceled)

	const latency = 250 + Math.floor(Math.random() * 251)
	const started = performance.now()
	await new Promise<void>((resolve, reject) => {
		const abort = () => {
			clearTimeout(timer)
			reject(ConnectError.from(signal.reason, Code.Canceled))
		}
		const timer = setTimeout(() => {
			signal.removeEventListener('abort', abort)
			resolve()
		}, Math.min(latency, timeout ?? latency))
		signal.addEventListener('abort', abort, { once: true })
	})
	if (signal.aborted) throw ConnectError.from(signal.reason, Code.Canceled)
	if (timeout === undefined) return undefined

	const remaining = timeout - (performance.now() - started)
	if (timeout <= latency || remaining <= 0) throw new ConnectError('deadline exceeded', Code.DeadlineExceeded)
	return remaining
}
