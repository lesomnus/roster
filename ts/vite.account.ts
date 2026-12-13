import { defineConfig } from 'vite'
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

// The account app's page: what `roster account serve --static ts/dist/account`
// serves. It speaks Connect to its own origin and the app hands the calls on
// to roster as the person. Ordinary development proxies to `roster account
// serve`; `dev:account:sandbox` supplies the API inside the browser instead.
export default defineConfig({
	root: here('account'),
	// Its own optimizer cache, for the reason `vite.console.ts` gives: the
	// default is one directory for all three configs, and `scripts/e2e.sh`
	// runs two dev servers at once.
	cacheDir: here('node_modules/.vite-account'),
	publicDir: false,
	build: { outDir: here('dist/account'), emptyOutDir: true },
	plugins: [react()],
	server: {
		// Every interface, for `vite.console.ts`'s reason: a container.
		host: true,
		// `PORT`, strictly, where it is set; nothing where it is not.
		...port(),
		proxy: process.env['VITE_ACCOUNT_SANDBOX'] === '1' ? {} : {
			'/session': 'http://localhost:8090',
			'/providers': 'http://localhost:8090',
			'/login': 'http://localhost:8090',
			'/callback': 'http://localhost:8090',
			'/ways': 'http://localhost:8090',
			'^/roster\\..*': 'http://localhost:8090',
		},
	},
})
