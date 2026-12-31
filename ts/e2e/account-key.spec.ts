import { expect, test } from '@playwright/test'

// A key for an app that allows nothing (#819), as erin is shown it: a terminal
// asks for one, she reads what she is approving, and it is in her keys. She
// ends it here, so she is left as she was found: `account.spec.ts` walks her
// through changing what signs her in, and is run after this file.

const base = process.env['E2E_ACCOUNT'] ?? 'http://localhost:18090'
const password = process.env['E2E_ERIN_PASSWORD'] ?? 'correct horse battery staple'

test('a terminal asks for a key that allows nothing at an app, and she is told so before the yes and after', async ({ page, request }) => {
	// Two loads of the account page share a software WebGL renderer.
	test.setTimeout(60_000)
	const ends = new Date(Date.now() + 24 * 60 * 60 * 1000)
	const begun = await request.post(`${base}/device/begin`, {
		data: { name: 'names-me-alone', app: 'loft', scope: 'wiki.example.com', date_expired: ends.toISOString() },
	})
	expect(begun.ok(), await begun.text()).toBe(true)
	const { device_code, user_code } = await begun.json() as { device_code: string; user_code: string }

	await page.goto(`${base}/device?user_code=${user_code}`)
	await page.locator('input[name=alias]').fill('erin')
	await page.locator('input[name=password]').fill(password)
	await page.locator('form button[type=submit]', { hasText: 'sign in' }).click()

	const terminal = page.locator('section', { has: page.getByRole('heading', { name: 'a terminal', exact: true }) })
	await expect(terminal.locator('input[name=user_code]')).toHaveValue(user_code)
	await terminal.getByRole('button', { name: 'look it up', exact: true }).click()

	const asked = (what: string) => terminal.locator('tr', { has: page.getByRole('cell', { name: what, exact: true }) }).locator('td').nth(1)
	await expect(asked('the app')).toHaveText('loft')
	await expect(asked('it may call')).toHaveText('nothing at loft: the key allows nothing there, and says who you are')
	await expect(asked('its scope at the app')).toContainText('wiki.example.com')
	await expect(asked('it ends')).not.toContainText('never')

	await terminal.getByRole('button', { name: 'sign it in', exact: true }).click()
	await expect(terminal.getByText('signed in; the terminal has its key', { exact: true })).toBeVisible()
	const polled = await request.post(`${base}/device/poll`, { data: { device_code } })
	expect(polled.ok(), await polled.text()).toBe(true)
	expect((await polled.json() as { token: string }).token).toMatch(/^rt_/)

	await page.reload()
	const row = page.locator('section', { has: page.getByRole('heading', { name: 'keys', exact: true }) })
		.locator('tr', { hasText: 'wiki.example.com' })
	await expect(row).toContainText('@loft')
	await expect(row).toContainText('allows nothing, and says who you are there')
	await expect(row).toContainText('scope at the app: wiki.example.com')

	await row.getByRole('button', { name: 'revoke', exact: true }).click()
	await expect(row).toHaveCount(0)

	// The same empty list from a terminal signing her in is another thing to say
	// yes to, and one that names methods is held to them. Each is read from what
	// the front door answers of the code, and refused here.
	for (const [methods, words] of [
		[[], 'it names nothing: loft is told it is you, signed in there, and may let it do what you can'],
		[['/loft.AssetService/Get'], 'signed in as you, and only for /loft.AssetService/Get'],
	] as const) {
		const begun = await request.post(`${base}/device/begin`, { data: { name: 'signs-in', app: 'loft', allow: methods, sign_in: true } })
		expect(begun.ok(), await begun.text()).toBe(true)
		const { user_code } = await begun.json() as { user_code: string }
		await page.goto(`${base}/device?user_code=${user_code}`)
		await expect(terminal.locator('input[name=user_code]')).toHaveValue(user_code)
		await terminal.getByRole('button', { name: 'look it up', exact: true }).click()
		await expect(asked('it may call')).toHaveText(words)
		await expect(asked('it ends')).toHaveText('when you revoke it, or sign out everywhere')
		await terminal.getByRole('button', { name: 'no', exact: true }).click()
		await expect(terminal.getByText('refused, and it has been told', { exact: true })).toBeVisible()
	}
})
