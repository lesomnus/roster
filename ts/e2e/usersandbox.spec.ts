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
	// The instance compiles and seeds on first paint; the form is up before it
	// is, and a click before the entry point is published is queued rather than
	// lost. Give the compile the time it takes.
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('admin', { timeout: 90_000 })

	// The tenant `seed` stands up, resolved from the name the instance says the
	// page arrived at -- not from anything the page sent.
	await expect(page.locator('nav button.head')).toHaveText('contoso', { timeout: 90_000 })

	// The administrator `Tenant.Add` wrote, who is the person just signed in.
	await expect(page.getByRole('cell', { name: 'admin', exact: true })).toBeVisible()

	// And the row that made the sign-in resolvable at all, drawn as a row.
	await page.locator('nav button', { hasText: 'hosts' }).click()
	await expect(page.getByRole('cell', { name: 'contoso.roster.example', exact: true })).toBeVisible()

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
	await page.locator('nav button', { hasText: 'connections' }).click()

	await page.getByRole('button', { name: 'add provider', exact: true }).click()
	const add = page.locator('.sheet form.connection')
	await add.locator('input[name=name]').fill('okta')
	await add.locator('input[name=issuer]').fill('https://okta.example.test')
	await add.locator('input[name=client_id]').fill('roster-at-okta')
	const typed = add.locator('input[name=secret]')
	await expect(typed).toHaveAttribute('type', 'password')
	await expect(typed).toHaveAttribute('autocomplete', 'new-password')
	await typed.fill(secret)
	await add.locator('button[type=submit]').click()
	await expect(page.locator('.sheet')).toHaveCount(0)

	const row = page.getByRole('row', { name: /okta/ })
	await expect(row.getByRole('cell', { name: 'kept', exact: true })).toBeVisible()
	expect(await page.content()).not.toContain(secret)
	// The fields' values and the page's storage, read in the page: neither is
	// in what `content()` answers.
	const values = await page.locator('input, textarea').evaluateAll((vs) => vs.map((v) => (v as unknown as { value: string }).value))
	const storage = await page.evaluate<string>('JSON.stringify([localStorage, sessionStorage])')
	for (const v of [...values, storage, page.url()]) expect(v).not.toContain(secret)

	// Edited, the field is empty and says one is kept; a new issuer without it
	// is refused, where the page's refusals are.
	await row.getByRole('button', { name: 'edit', exact: true }).click()
	const edit = page.locator('tr.editing form')
	await expect(edit.locator('input[name=secret]')).toHaveValue('')
	await expect(edit.locator('input[name=secret]')).toHaveAttribute('placeholder', /one is kept/)
	await expect(edit.getByText('To change the issuer, type its client secret again')).toBeVisible()
	await page.locator('tr.editing').screenshot({ path: testInfo.outputPath('user-console-editing-a-kept-secret.png') })
	await edit.locator('input[name=issuer]').fill('https://elsewhere.example.test')
	await edit.getByRole('button', { name: 'save', exact: true }).click()
	await expect(page.locator('p.bad')).toContainText('issuer')
	await edit.getByRole('button', { name: 'cancel', exact: true }).click()

	await row.getByRole('button', { name: 'more for okta' }).click()
	await page.getByRole('menuitem', { name: 'take the secret away' }).click()
	await expect(row.getByRole('cell', { name: 'kept', exact: true })).toHaveCount(0)
})
