import { expect, test, type Locator, type Page } from '@playwright/test'

const operator = process.env['E2E_CONSOLE']!
const tenant = process.env['E2E_USER']!
const inspect = '/roster.TenantService/ScimProtection'
const button = (root: Page | Locator, name: string) => root.getByRole('button', { name, exact: true })
const panel = (page: Page) => page.getByRole('region', { name: 'SCIM protection', exact: true })

async function signIn(page: Page, origin: string) {
	await page.goto(origin)
	await page.locator('input[name=alias]').fill(origin === operator ? process.env['E2E_OPS_USER'] ?? 'admin' : 'grace')
	await page.locator('input[name=password]').fill(process.env[origin === operator ? 'E2E_OPS_PASSWORD' : 'E2E_GRACE_PASSWORD']!)
	await button(page, 'sign in').click()
	await expect(page.locator('nav .who')).toBeVisible()
}

test('an operator reviews a scope change, allows two fresh requests and resumes after correction', async ({ page }) => {
	test.setTimeout(90_000)
	await signIn(page, operator)
	// A private tenant on the test deployment. Call the same holder verbs the
	// directory uses so this exercises the real lock, decisions and timeline.
	const call = async (method: string, data: object, held = false) => {
		const reply = await page.request.post(new URL('/roster.' + method, operator).href, {
			headers: { 'Connect-Protocol-Version': '1' }, data,
		})
		const result = await reply.json()
		expect(reply.ok(), method + ' returned ' + reply.status()).toBe(!held)
		if (held) expect(result.code).toBe('failed_precondition')
		return result
	}
	const ref = { alias: 'scim-review' }
	await call('TenantService/Add', { ...ref, name: 'SCIM review' })
	await call('ConnectionService/Add', {
		tenant: ref, name: 'staff-directory', issuer: 'https://staff.example.test', clientId: 'staff', provisions: true,
	})
	const holder = (alias: string) => ({ ref: { slug: { tenant: ref, alias } } })
	for (const alias of ['ava', 'ben', 'cora', 'dana', 'eve']) {
		await call('HolderService/Provision', { tenant: ref, provider: 'staff-directory', subject: 'staff-' + alias, alias })
	}
	const url = new URL('/tenant/@scim-review', operator).href
	const guard = panel(page)
	await page.goto(url + '#scim-protection')
	await button(guard, 'Edit limits').click()
	const dialog = page.getByRole('dialog')
	const reason = dialog.getByRole('textbox', { name: 'Reason' })
	await dialog.getByRole('spinbutton', { name: 'Maximum people' }).fill('1')
	await dialog.getByRole('spinbutton', { name: 'Managed population (%)' }).fill('100')
	await reason.fill('Limit ordinary departures during migration')
	await button(dialog, 'Save limits').click()
	await expect(guard).toContainText('SCIM limits saved.')
	await call('HolderService/Deactivate', holder('ava'))
	await call('HolderService/Deactivate', holder('ben'), true)
	await call('HolderService/Deactivate', holder('ben'), true)
	await call('HolderService/Deactivate', { ...holder('cora'), deleted: true }, true)
	await call('HolderService/Deactivate', holder('dana'), true)
	await call('HolderService/Deactivate', holder('eve'), true)

	await page.goto(url)
	const incident = page.getByRole('alert').filter({ hasText: 'SCIM suspensions on hold' })
	await expect(incident).toContainText('4 held')
	await incident.getByRole('link', { name: 'Review requests' }).click()
	await expect(page).toHaveURL(url + '#scim-protection')
	await expect(guard).toContainText('staff-directory')
	await expect(button(guard, 'Resume suspensions')).toBeDisabled()
	const row = (name: string) => guard.getByRole('row').filter({ hasText: name })
	await expect(row('ben')).toContainText('Retries 1')
	await expect(row('cora')).toContainText('Delete')
	await guard.getByRole('checkbox', { name: 'Select ben', exact: true }).check()
	await guard.getByRole('checkbox', { name: 'Select cora', exact: true }).check()
	await button(guard, 'Approve selected').click()
	await expect(dialog).toContainText('2 requests')
	await expect(dialog).toContainText('ben')
	await expect(dialog).toContainText('cora')
	await expect(dialog).not.toContainText('dana')
	await expect(button(dialog, 'Approve')).toBeDisabled()
	await button(dialog, 'Cancel').click()
	await button(guard, 'Approve selected').click()
	await dialog.getByRole('spinbutton', { name: 'Approval lifetime (minutes)' }).fill('20')
	await reason.fill('Confirmed two departures')
	await button(dialog, 'Approve').click()
	await expect(guard).toContainText('Approved. Each change')
	await expect(row('ben')).toContainText('Approval deadline')
	await expect(row('cora')).toContainText('Approval deadline')
	await expect(incident).toContainText('2 held · 2 awaiting')
	await call('HolderService/Deactivate', holder('ben'))
	await call('HolderService/Deactivate', { ...holder('cora'), deleted: true })

	await guard.getByRole('radio', { name: 'Applied' }).check()
	await expect(guard).toContainText('Manual suspensions remain')
	await expect(row('ben')).toContainText('Deactivate')
	await expect(row('cora')).toContainText('Delete')
	await button(guard, 'History for ben').click()
	await expect(dialog.locator('li strong').filter({ hasText: /^approved$/i })).toHaveCount(1)
	await expect(dialog.locator('li strong').filter({ hasText: /^applied$/i })).toHaveCount(1)
	await button(dialog, 'Done').click()
	await button(guard, 'SCIM history').click()
	await expect(dialog).toContainText('Confirmed two departures')
	await expect(dialog.locator('li strong').filter({ hasText: /^approved$/i })).toHaveCount(2)
	await button(dialog, 'Done').click()

	await guard.getByRole('radio', { name: 'Held' }).check()
	await guard.getByRole('checkbox', { name: 'Select dana', exact: true }).check()
	await guard.getByRole('checkbox', { name: 'Select eve', exact: true }).check()
	await button(guard, 'Discard selected').click()
	await call('HolderService/Activate', holder('eve'))
	await reason.fill('Check a concurrent correction')
	await button(dialog, 'Discard').click()
	await expect(dialog.getByRole('alert')).toContainText('out of date')
	await button(dialog, 'Cancel').click()
	await button(guard, 'Refresh').click()
	await expect(row('eve')).toHaveCount(0)
	await guard.getByRole('checkbox', { name: 'Select dana', exact: true }).check()
	await button(guard, 'Discard selected').click()
	await expect(dialog).toContainText('1 request')
	await reason.fill('Corrected directory filter')
	await button(dialog, 'Discard').click()
	await expect(guard).toContainText('Discarded.')
	await guard.getByRole('radio', { name: 'Resolved' }).check()
	await expect(row('dana')).toContainText('discarded')
	await button(guard, 'Resume suspensions').click()
	await reason.fill('Verified updated scope')
	await button(dialog, 'Resume').click()
	await expect(guard).toContainText('Request a fresh sync')
	await expect(guard).toContainText('No tenant hold')
	await expect(incident).toHaveCount(0)
})

// Only this browser sees the extra method. This isolates the read-only
// controls without granting a seeded account power over the directory.
test('a scoped reviewer can read an incident without general tenant or audit access', async ({ page }) => {
	let own = ''
	await page.route('**/roster.MeService/Get', async route => {
		const response = await route.fetch()
		if (!response.ok()) return route.fulfill({ response })
		const me = await response.json()
		own = me.tenant
		await route.fulfill({ response, json: { ...me, methods: [inspect] } })
	})
	let failed = true
	const ids: string[] = []
	const id = (n: number) => Buffer.alloc(16, n).toString('base64')
	await page.route('**' + inspect, async route => {
		ids.push(route.request().postDataJSON().ref.id)
		if (failed) return route.fulfill({ status: 503, json: { code: 'unavailable', message: 'private upstream message' } })
		const resolved = route.request().postDataJSON().state === 'resolved'
		await route.fulfill({ json: {
			tenant: own, revision: 9, connection: id(1), connectionAlias: 'directory', population: 250, count: 1,
			limit: 3, held: 1, total: 1, policy: { windowSeconds: 900, maximum: 3, percent: 8 },
			items: [resolved
				? { id: id(4), alias: 'expired-review', holder: id(5), connection: id(1), action: 'deactivate', trigger: 'volume',
					revision: 3, state: 'expired', dateCreated: '2026-06-29T12:00:00Z', dateExpired: '2026-06-29T12:15:00Z' }
				: { id: id(2), alias: 'former-admin', holder: id(3), connection: id(1), action: 'deactivate',
					trigger: 'recovery', revision: 1, state: 'held', dateCreated: '2026-06-30T12:00:00Z' }],
			recovery: [{ holder: id(3), alias: 'former-admin', designated: true, eligible: false, dateDrilled: '2026-01-02T00:00:00Z' }],
		} })
	})
	await signIn(page, tenant)
	await page.goto(new URL('/tenant#scim-protection', tenant).href)
	const guard = panel(page)
	await expect(guard.getByRole('alert')).toContainText('Could not check')
	await expect(guard).not.toContainText('private upstream message')
	failed = false
	await button(guard, 'Retry').click()
	await expect(guard).toContainText('Recovery administrator')
	await expect(guard).toContainText('no longer meets the recovery requirements')
	await expect(guard).toContainText('Last successful drill')
	await expect(guard.getByRole('checkbox')).toHaveCount(0)
	await expect(guard.getByRole('button', { name: /Edit limits|History|Discard|Approve|Resume/i })).toHaveCount(0)
	await expect(page.getByRole('region', { name: 'Tenant identity' })).toHaveCount(0)
	await page.setViewportSize({ width: 390, height: 840 })
	await guard.getByRole('radio', { name: 'Resolved' }).check()
	const expired = guard.getByRole('row').filter({ hasText: 'expired-review' })
	await expect(expired).toContainText('Approval deadline')
	await expect(expired.locator('time').last()).toHaveAttribute('datetime', '2026-06-29T12:15:00.000Z')
	await expect(expired.getByRole('checkbox')).toHaveCount(0)
	expect(await guard.evaluate(el => el.scrollWidth <= el.clientWidth)).toBe(true)
	expect(ids.length).toBeGreaterThanOrEqual(3)
	expect(new Set(ids)).toEqual(new Set([own]))
})
