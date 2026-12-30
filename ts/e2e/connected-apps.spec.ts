import { expect, test, type Locator, type Page } from '@playwright/test'

const account = process.env['E2E_ACCOUNT']!
const tenant = process.env['E2E_USER']!
const operator = process.env['E2E_CONSOLE']!
const issuer = 'https://issuer.example.test'
const list = '/roster.HolderService/ConnectedApps'
const revoke = '/roster.HolderService/RevokeGrant'
const region = (page: Page) => page.getByRole('region', { name: 'Connected apps' })
const button = (root: Page | Locator, name: string) => root.getByRole('button', { name, exact: true })

async function signIn(page: Page, origin: string) {
	const admin = origin === operator
	await page.goto(origin)
	await page.locator('input[name=alias]').fill(admin ? process.env['E2E_OPS_USER'] ?? 'admin' : 'grace')
	await page.locator('input[name=password]').fill(process.env[admin ? 'E2E_OPS_PASSWORD' : 'E2E_GRACE_PASSWORD']!)
	await page.locator('form button[type=submit]', { hasText: 'sign in' }).click()
}

// Sign in to the seeded deployment. Supply only the management capability
// and the issuer's public display metadata for this browser.
async function enable(page: Page, readOnly = false) {
	const state = { self: '', reads: [] as string[], writes: [] as { issuer: string; ref: { id: string }; clientId?: string; all?: boolean }[],
		offline: false, failWrite: false, canRevoke: true, canRevokeAll: true }
	await page.route('**/roster.MeService/Get', async route => {
		const response = await route.fetch()
		if (!response.ok()) return route.fulfill({ response })
		const me = await response.json()
		state.self = me.id
		// The seeded self-service role already permits revocation. For the
		// limited member replace that role's methods to exercise a read-only grant.
		await route.fulfill({ response, json: {
			...me, connectedAppsEnabled: true,
			...(readOnly ? { own: [list], methods: [] } : { own: [...(me.own ?? []), list, revoke] }),
		} })
	})
	let items = [
		{ name: 'Dayoff CLI', clientId: 'dayoff-cli', scopes: ['openid', 'offline'], audiences: ['urn:example:dayoff'], dateGranted: '2026-03-02T02:30:00Z' },
		{ name: 'Metrics', clientId: 'metrics-web', scopes: ['openid', 'profile'] },
	]
	const failure = { status: 503, json: { code: 'unavailable', message: 'untrusted upstream details' } }
	await page.route('**' + list, async route => {
		state.reads.push(route.request().postDataJSON().ref.id)
		if (state.offline) return route.fulfill(failure)
		await route.fulfill({ json: { enabled: true, issuer, items, partial: true,
			canRevoke: state.canRevoke, canRevokeAll: state.canRevokeAll } })
	})
	await page.route('**' + revoke, async route => {
		const req = route.request().postDataJSON()
		state.writes.push(req)
		if (state.failWrite) return route.fulfill(failure)
		items = req.all ? [] : items.filter(app => app.clientId !== req.clientId)
		await route.fulfill({ json: {} })
	})
	return state
}

test('the account lists OAuth grants on demand and confirms the client and issuer before revoking', async ({ page }) => {
	test.setTimeout(60_000)
	const state = await enable(page)
	await signIn(page, account)
	const apps = region(page)
	await expect(apps).toBeVisible()
	expect(state.reads).toHaveLength(0)
	await button(apps, 'Manage apps').click()
	await expect(apps).toContainText(issuer)
	await expect(apps).toContainText('openid, offline')
	await expect(apps).toContainText('urn:example:dayoff')
	await expect(apps).toContainText('skipped consent')
	await expect(apps.locator('time')).toHaveCount(1)
	expect(state.reads).toEqual([state.self])
	await page.setViewportSize({ width: 390, height: 840 })
	expect(await apps.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)

	await button(apps, 'Revoke Dayoff CLI').click()
	const dialog = page.getByRole('dialog', { name: 'Revoke app access?' })
	await expect(dialog).toContainText('dayoff-cli')
	await expect(dialog).toContainText('every device')
	await expect(dialog).toContainText('until they expire')
	await expect(dialog).toContainText('future sign-ins')
	await button(dialog, 'Cancel').click()
	await expect(dialog).toHaveCount(0)
	expect(state.writes).toHaveLength(0)
	state.failWrite = true
	await button(apps, 'Revoke Dayoff CLI').click()
	await button(dialog, 'Revoke access').click()
	await expect(dialog.getByRole('alert')).toContainText('Could not confirm')
	await expect(dialog).not.toContainText('untrusted upstream')
	state.failWrite = false
	await button(dialog, 'Revoke access').click()
	await expect(button(apps, 'Revoke Metrics')).toBeVisible()
	await expect(button(apps, 'Revoke Dayoff CLI')).toHaveCount(0)
	expect(state.writes).toEqual(Array(2).fill({ ref: { id: state.self }, issuer, clientId: 'dayoff-cli' }))
	await button(apps, 'Revoke all app access').click()
	const all = page.getByRole('dialog', { name: 'Revoke all app access?' })
	await expect(all).toContainText('including apps missing from the list')
	await button(all, 'Revoke access').click()
	await expect(apps).toContainText('No app grants reported')
	expect(state.writes.at(-1)).toEqual({ ref: { id: state.self }, issuer, all: true })
})

test('the user console separates an unavailable issuer from an empty list and respects read-only access', async ({ page }) => {
	const state = await enable(page, true)
	state.offline = true
	await signIn(page, tenant)
	const apps = region(page)
	await button(apps, 'Manage apps').click()
	await expect(apps.getByRole('alert')).toContainText('Could not load')
	await expect(apps).not.toContainText('untrusted upstream')
	await expect(apps).not.toContainText('No app grants reported')
	state.offline = false
	await button(apps, 'Retry').click()
	await expect(apps).toContainText('Dayoff CLI')
	expect(state.reads).toEqual([state.self, state.self])
	await expect(apps.getByRole('button', { name: /Revoke/ })).toHaveCount(0)
})

test('an administrator reviews a selected holder separately from API keys and operator records', async ({ page }) => {
	test.setTimeout(60_000)
	const state = await enable(page)
	state.canRevokeAll = false
	await signIn(page, operator)
	await expect(page.locator('nav .who')).toBeVisible()
	await page.goto(new URL('/tenant/@contoso/holder', operator).href)
	await expect(page.getByRole('table', { name: 'Holder list' })).toBeVisible()
	await expect(region(page)).toHaveCount(0)
	await page.goto(new URL('/tenant/@contoso/holder/grace', operator).href)
	await expect(page.getByRole('table', { name: 'API keys' })).toBeVisible()
	const apps = region(page)
	await expect(apps).toBeVisible()
	expect(state.reads).toHaveLength(0)
	await button(apps, 'Manage apps').click()
	await button(apps, 'Revoke Metrics').click()
	const dialog = page.getByRole('dialog', { name: 'Revoke app access?' })
	await expect(dialog).toContainText('grace')
	await button(dialog, 'Revoke access').click()
	await expect(button(apps, 'Revoke Dayoff CLI')).toBeVisible()
	expect(state.reads[0]).toBeTruthy()
	expect(state.reads[0]).not.toBe(state.self)
	expect(state.writes).toEqual([{ ref: { id: state.reads[0] }, issuer, clientId: 'metrics-web' }])
	await expect(button(apps, 'Revoke all app access')).toHaveCount(0)
	state.canRevoke = false
	await button(apps, 'Refresh').click()
	await expect(apps).toContainText('Dayoff CLI')
	await expect(apps.getByRole('button', { name: /Revoke/ })).toHaveCount(0)
	await page.goto(new URL('/operator/admin', operator).href)
	await expect(page.locator('nav .who')).toBeVisible()
	await expect(region(page)).toHaveCount(0)
})

test('without the integration no grants are requested on an account page', async ({ page }) => {
	let calls = 0
	page.on('request', req => { if (new URL(req.url()).pathname.endsWith(list)) calls++ })
	await signIn(page, account)
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toBeVisible()
	await expect(region(page)).toHaveCount(0)
	expect(calls).toBe(0)
})
