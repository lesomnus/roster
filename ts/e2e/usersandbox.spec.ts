import { expect, test } from '@playwright/test'

// The user console's sandbox: the same `app.wasm`, dialed under a different
// name.
//
// It is here for the two fakes, which are the only things in the page that a
// real deployment does not have. A message port carries no cookie, so the
// instance remembers who signed in; and it carries no `Host`, so the instance
// writes the name the page would have arrived at and `cmd.Hosted` resolves it
// through the `Host` row the seed puts there. Neither is visible from up here,
// which is the point -- if either had to be visible, the page would have a
// branch that runs nowhere else.
//
// `wasm/sandbox/sandbox_test.go` is the half that runs in `scripts/test.sh`;
// this is the half that proves the entry point is published and the page dials
// it.

const base = process.env['E2E_USER_SANDBOX'] ?? 'http://localhost:18102/'

test('the sandbox signs a roster user in to the tenant the page is at', async ({ page }) => {
	test.setTimeout(120_000)
	await page.goto(base)
	await page.locator('input[name=alias]').fill('admin')
	await page.locator('input[name=password]').fill('admin')
	// The user console dials a named port. It must follow the same offline
	// switch as the default control plane, and recover without restarting.
	const toggle = page.getByRole('button', { name: 'Sandbox', exact: true })
	await toggle.click()
	const offline = page.getByRole('switch', { name: 'Simulate offline' })
	await offline.check()
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('form .bad')).toHaveText('no')
	await offline.uncheck()
	await toggle.click()
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('admin', { timeout: 90_000 })

	// The tenant `seed` stands up, resolved from the name the instance says the
	// page arrived at -- not from anything the page sent.
	await expect(page.locator('nav button.head')).toHaveText('contoso', { timeout: 90_000 })

	const nav = page.getByRole('navigation')
	await expect(nav.getByRole('button', { name: /^(operators|operator roles|operator trail|tenants)$/ })).toHaveCount(0)
	await page.getByRole('link', { name: /admin$/ }).first().click()
	await expect(page).toHaveURL(/\/holder\/admin$/)
	await expect(page.locator('.holder-profile-identity small')).toHaveText('admin')
	await expect(page.getByRole('table', { name: 'Sessions' })).toHaveCount(0)
	await page.getByRole('button', { name: 'Back to holders' }).click()
	await expect(page).toHaveURL(/\/holder$/)
	await nav.locator('button.head').click()
	await expect(page.getByRole('button', { name: /^contoso\.roster\.example/ })).toBeVisible()

	await page.reload()
	await page.locator('input[name=alias]').fill('erin')
	await page.locator('input[name=password]').fill('admin')
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.getByRole('textbox', { name: 'code', exact: true })).toBeVisible({ timeout: 90_000 })
})

// A client secret typed at the user console is sent once and kept by the
// connection, sealed: the row says `kept`, nothing of the page holds what was
// typed once the write has landed, and the row's menu takes it away.
test('a client secret typed at the user console is kept, and the page holds it nowhere', async ({ page }, testInfo) => {
	test.setTimeout(120_000)
	const secret = 'user-console-e2e-secret'
	await page.goto(base)
	await page.locator('input[name=alias]').fill('admin')
	await page.locator('input[name=password]').fill('admin')
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('admin', { timeout: 90_000 })
	await page.locator('nav button.head').click()

	await page.getByRole('button', { name: 'Add provider', exact: true }).click()
	const add = page.getByRole('dialog', { name: 'Add provider' })
	await add.getByRole('button', { name: 'Custom' }).click()
	await expect(add.locator('input[name=secret_ref]')).toHaveCount(0)
	await add.locator('input[name=name]').fill('okta')
	await add.locator('input[name=issuer]').fill('https://okta.example.test')
	await add.locator('input[name=client_id]').fill('roster-at-okta')
	const typed = add.locator('input[name=secret]')
	await expect(typed).toHaveAttribute('type', 'password')
	await expect(typed).toHaveAttribute('autocomplete', 'new-password')
	await typed.fill(secret)
	await add.getByRole('button', { name: 'Confirm' }).click()
	await expect(add).toHaveCount(0)

	const row = page.getByRole('button', { name: 'okta', exact: true })
	await expect(row).toBeVisible()
	expect(await page.content()).not.toContain(secret)
	// The fields' values and the page's storage, read in the page: neither is
	// in what `content()` answers.
	const values = await page.locator('input, textarea').evaluateAll((vs) => vs.map((v) => (v as unknown as { value: string }).value))
	const storage = await page.evaluate<string>('JSON.stringify([localStorage, sessionStorage])')
	for (const v of [...values, storage, page.url()]) expect(v).not.toContain(secret)

	// Edited, the field is empty and says one is kept; a new issuer without it
	// is refused, where the page's refusals are.
	await row.click()
	const edit = page.getByRole('dialog', { name: 'Edit okta' })
	await expect(edit.locator('input[name=secret]')).toHaveValue('')
	await expect(edit.locator('input[name=secret]')).toHaveAttribute('placeholder', /one is kept/)
	await expect(edit.getByText('To change the issuer, type its client secret again')).toBeVisible()
	await edit.screenshot({ path: testInfo.outputPath('user-console-editing-a-kept-secret.png') })
	await edit.locator('input[name=issuer]').fill('https://elsewhere.example.test')
	await edit.getByRole('button', { name: 'Save', exact: true }).click()
	await expect(page.getByRole('alert')).toContainText(/issuer/i)
	await edit.getByRole('button', { name: 'Cancel', exact: true }).click()
	await row.click()
	await edit.getByRole('button', { name: 'Take the secret away' }).click()
	await page.getByRole('button', { name: 'Take away', exact: true }).click()
	await expect(page.getByRole('dialog')).toHaveCount(0)
	await row.click()
	await expect(edit.locator('input[name=secret]')).not.toHaveAttribute('placeholder', /one is kept/)
})
