import { expect, test, type Page } from '@playwright/test'

const account = process.env['E2E_ACCOUNT']!
const operator = process.env['E2E_CONSOLE']!

async function signIn(page: Page, admin = false) {
	const form = page.locator('.sign-in')
	await form.locator('input[name=alias]').fill(admin ? process.env['E2E_OPS_USER'] ?? 'admin' : 'erin')
	await form.locator('input[name=password]').fill(process.env[admin ? 'E2E_OPS_PASSWORD' : 'E2E_ERIN_PASSWORD']!)
	await form.getByRole('button', { name: 'sign in', exact: true }).click()
}

const sessions = (page: Page) => page.getByRole('table', { name: 'Active delegations' })

// Before account.spec.ts changes Erin's password. Exercise a real approval
// without handling the credential at the terminal.
test('a fresh sign-in leaves ended delegations off the account page and visible to an operator', async ({ page, request, browser }) => {
	test.setTimeout(90_000)
	const begun = await request.post(account + '/device/begin', {
		data: { name: 'loft', app: 'loft', delegate: true, allow: ['/roster.MeService/Get'] },
	})
	expect(begun.ok()).toBe(true)
	const { user_code } = await begun.json()
	await page.goto(account + '/device?user_code=' + user_code)
	await signIn(page)
	const terminal = page.locator('section', { has: page.getByRole('heading', { name: 'a terminal', exact: true }) })
	await expect(terminal.locator('input[name=user_code]')).toHaveValue(user_code)
	await terminal.getByRole('button', { name: 'look it up' }).click()
	await terminal.getByRole('button', { name: 'let it act as me' }).click()
	await expect(terminal).toContainText('the app acts as you')
	await expect(sessions(page).getByRole('cell', { name: '1 method(s)', exact: true })).toBeVisible()
	await page.getByRole('button', { name: 'sign out everywhere', exact: true }).click()
	await signIn(page)
	await expect(sessions(page).getByRole('row')).toHaveCount(1)
	await expect(sessions(page).getByRole('cell', { name: '1 method(s)', exact: true })).toHaveCount(0)
	await expect(sessions(page).getByRole('button', { name: 'end', exact: true })).toBeEnabled()

	const admin = await browser.newPage()
	await admin.goto(operator)
	await signIn(admin, true)
	await expect(admin.locator('nav .who')).toBeVisible()
	await admin.goto(new URL('/tenant/@contoso/holder/erin', operator).href)
	const table = admin.getByRole('table', { name: 'Delegations', exact: true })
	const ended = table.getByRole('row').filter({ hasText: 'Ended' })
	const app = ended.filter({ has: admin.getByRole('cell', { name: '/roster.MeService/Get', exact: true }) })
	await expect(app).toHaveCount(1)
	await expect(app.getByRole('checkbox')).toBeDisabled()
	await expect(app).not.toContainText('Expires')
	const current = table.getByRole('row').filter({ hasText: 'Active' })
	await expect(current).toHaveCount(1)
	const alreadyEnded = await ended.count()
	await current.getByRole('checkbox').check()
	await admin.getByRole('button', { name: 'Sign out everywhere' }).click()
	await expect(current).toHaveCount(0)
	await expect(ended).toHaveCount(alreadyEnded + 1)
	await expect(table.locator('tbody input:enabled')).toHaveCount(0)
	await expect(table.locator('tbody input:checked')).toHaveCount(0)
	await admin.close()
})

test('the account reads past an inactive page without offering to end old delegations', async ({ page }) => {
	await page.clock.install()
	const id = (n: number) => Buffer.alloc(16, n).toString('base64')
	const past = new Date(Date.now() - 60_000).toISOString()
	const future = new Date(Date.now() + 60_000).toISOString()
	await page.route('**/roster.DelegationService/List', async route => {
		const { after } = route.request().postDataJSON()
		await route.fulfill({ json: after ? {
			items: [{ id: id(4), dateExpired: future, methods: ['/roster.MeService/Get'] }],
		} : {
			items: [
				{ id: id(1), dateExpired: future, ended: true },
				{ id: id(2), dateExpired: past },
				{ id: id(3) },
			],
			next: 'second',
		} })
	})
	await page.goto(account)
	await signIn(page)
	await expect(sessions(page).getByRole('cell', { name: '1 method(s)', exact: true })).toBeVisible()
	await expect(sessions(page).getByRole('button', { name: 'end', exact: true })).toHaveCount(1)
	await page.clock.fastForward(61_000)
	await expect(sessions(page)).toHaveCount(0)
	await page.getByRole('button', { name: 'sign out', exact: true }).click()
	await expect(page.locator('.sign-in')).toBeVisible()
})
