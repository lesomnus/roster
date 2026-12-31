import { defineConfig } from '@playwright/test'

// Keep the split by file. Titles can mention a sandbox even in a test
// against the deployment. New files run against the deployment by default.
export const accountSandbox = /\/account-sandbox\.spec\.ts$/
const wasmSandbox = /\/(embedded|sandbox|sandbox-signed-in|usersandbox)\.spec\.ts$/
const suite = process.env['E2E_SUITE']

// `scripts/e2e.sh` stands the deployment up and says where it is; the specs
// read the same variables. Run through the script rather than `npx playwright
// test` alone, which has nothing to talk to.
export default defineConfig({
	testDir: 'e2e',
	...(suite === 'server' && { testIgnore: [accountSandbox, wasmSandbox] }),
	...(suite === 'wasm' && { testMatch: wasmSandbox }),
	// The account spec walks one person through changing what signs them in,
	// and the steps are in order on purpose.
	fullyParallel: false,
	workers: 1,
	retries: 0,
	forbidOnly: !!process.env.CI,
	reporter: 'list',
	// A password compare is slow on purpose, and the run before this one is a
	// build: the first sign-in on a busy machine has taken four seconds.
	expect: { timeout: 10_000 },
	use: {
		browserName: 'chromium',
		trace: 'retain-on-failure',
	},
	outputDir: 'dist/e2e',
})
