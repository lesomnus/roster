import { expect, test, type Page } from '@playwright/test'

// The two consoles' sandboxes started with `VITE_SANDBOX_SIGNED_IN` beside
// `VITE_SANDBOX`: each opens signed in as the person `wasm/main.go` seeds for
// it, by the `AuthService/SignIn` the form makes -- the operator at the admin
// console, contoso's administrator at the user console. A reload is a fresh
// deployment and opens signed in again; signing out shows the form, which
// stays, since the sign-in screen is a screen somebody works on too.
//
// `sandbox.spec.ts` and `usersandbox.spec.ts` are the same pages started
// without the flag, on the form.

const consoles = [
	{ name: 'admin console', base: process.env['E2E_SANDBOX_SIGNED_IN'] ?? 'http://localhost:18104/' },
	{ name: 'user console', base: process.env['E2E_USER_SANDBOX_SIGNED_IN'] ?? 'http://localhost:18105/' },
]

// Whether the sign-in form was ever in the document, from before the page's
// first script runs: what is asserted is that the page opens on the app with
// no form drawn on the way, not only that it ends there.
const watch = `
	globalThis.__formSeen = false
	new MutationObserver(() => {
		if (document.querySelector('input[name=password]') !== null) globalThis.__formSeen = true
	}).observe(document, { childList: true, subtree: true })
`
const formSeen = (page: Page): Promise<boolean> =>
	page.evaluate(() => (globalThis as unknown as { __formSeen: boolean }).__formSeen)

for (const at of consoles) {
	test(`the ${at.name}'s sandbox opens signed in, signs out to the form, and opens signed in again on a reload`, async ({ page }) => {
		test.setTimeout(180_000)
		await page.addInitScript({ content: watch })
		const form = page.locator('input[name=password]')
		const who = page.locator('nav .who')

		await page.goto(at.base)
		await expect(who).toHaveText('admin', { timeout: 90_000 })
		if (at.name === 'user console') await expect(page.locator('nav button.head')).toHaveText('contoso')
		expect(await formSeen(page)).toBe(false)

		if (at.name === 'admin console') {
			await page.getByRole('navigation').getByRole('button', { name: /^Profile/ }).click()
			const summary = page.locator('.console-profile-summary')
			await expect(summary).toContainText('@admin')
			await expect(summary.locator('a, button')).toHaveCount(0)
			const appearance = page.getByRole('radiogroup', { name: 'Appearance' })
			for (const theme of ['Dark', 'Light', 'System']) {
				await appearance.getByRole('radio', { name: theme }).check()
				await expect(appearance.getByRole('radio', { name: theme })).toBeChecked()
				if (theme !== 'System') await expect(page.locator('html')).toHaveAttribute('data-ui-theme', theme.toLowerCase())
			}
			await page.getByRole('menuitem', { name: 'Sign out', exact: true }).click()
		} else {
			await page.getByRole('button', { name: 'sign out', exact: true }).click()
		}
		await expect(form).toBeVisible()
		await expect(who).toHaveCount(0)

		await page.reload()
		await expect(who).toHaveText('admin', { timeout: 90_000 })
		expect(await formSeen(page)).toBe(false)
	})
}
