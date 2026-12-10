import { expect, test } from '@playwright/test'

import { drawn } from './drawn.js'
import { png } from './png.js'

// The sandbox: the admin console with the whole server compiled into the page, one
// instance serving two servers -- the control plane, and the admin one the
// tenants screen dials by name. Nothing else in the repository opens it, so this is what
// keeps `npm run dev:sandbox` from quietly stopping being a thing that works.

const base = process.env['E2E_SANDBOX'] ?? 'http://localhost:18100/'

test('site add modal keeps equal control insets when its body scrolls', async ({ page }) => {
	test.setTimeout(120_000)
	await page.emulateMedia({ reducedMotion: 'reduce' })
	await page.goto(base)
	await page.locator('input[name=alias]').fill('admin')
	await page.locator('input[name=password]').fill('admin')
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('admin', { timeout: 90_000 })
	const navigation = page.locator('nav')
	await navigation.getByRole('button', { name: 'tenants', exact: true }).click()
	await page.getByRole('link', { name: 'contoso', exact: true }).click()
	const domains = page.getByRole('table', { name: 'Mail domain list' })
	await expect(domains.getByRole('row').filter({ has: page.getByRole('button', { name: 'contoso.example', exact: true }) })).toContainText('entra')
	await expect(domains.getByRole('row', { name: /contractors\.contoso\.example/ })).toContainText('google')
	await expect(domains.getByRole('row', { name: /partners\.example/ })).toContainText('Unrouted')
	await navigation.getByRole('button', { name: 'sites', exact: true }).click()
	await page.getByRole('link', { name: 'Seoul Office seoul', exact: true }).click()
	await page.getByRole('table', { name: 'Site roles' }).getByRole('link', { name: 'Site reader seoul-reader' }).click()
	const bindings = page.getByRole('table', { name: 'Role bindings' })
	await expect(bindings.locator('tbody tr')).toHaveCount(4)
	await expect(bindings.getByRole('link', { name: 'Group Seoul readers seoul-readers', exact: true })).toBeVisible()
	await expect(bindings.getByRole('link', { name: 'Holder Mira Patel mira', exact: true })).toBeVisible()
	await page.goBack()
	await page.getByRole('button', { name: 'Add role', exact: true }).click()

	const dialog = page.getByRole('dialog', { name: 'Add role', exact: true })
	const scrollbar = dialog.getByRole('scrollbar', { name: 'Scroll add role form' })
	const expectEqualInsets = () => expect.poll(() => dialog.getByRole('textbox').evaluateAll((fields) =>
		fields.map((field) => {
			const card = field.closest('.floating-card')!.getBoundingClientRect()
			const box = field.getBoundingClientRect()
			return Math.round(Math.abs((box.left - card.left) - (card.right - box.right)))
		}))).toEqual([0, 0, 0])

	await expect(dialog).toBeVisible()
	await expect(scrollbar).toHaveCount(0)
	await expectEqualInsets()
	await page.setViewportSize({ width: 390, height: 300 })
	await expect(scrollbar).toHaveCount(1)
	await expectEqualInsets()
	const card = (await dialog.locator('.floating-card').boundingBox())!
	const rail = (await scrollbar.boundingBox())!
	expect(rail.x + rail.width / 2).toBeGreaterThan(card.x + card.width)
})

test('the sandbox signs in, and its second server stands a customer up', async ({ page }) => {
	test.setTimeout(120_000)
	await page.goto(base)
	await page.locator('input[name=alias]').fill('admin')
	await page.locator('input[name=password]').fill('admin')
	// The instance compiles and seeds on first paint; the form is up before it
	// is, and a click before the entry point is published is queued rather
	// than lost. Give the compile the time it takes.
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('admin', { timeout: 90_000 })

	await page.locator('nav button', { hasText: 'tenants' }).click()
	await expect(page.getByRole('table', { name: 'Tenant list' })).toBeVisible()
	await expect(page.getByRole('link', { name: 'contoso', exact: true })).toBeVisible({ timeout: 90_000 })

	await page.getByRole('button', { name: 'Add tenant', exact: true }).click()
	const form = page.locator('.sheet .new-tenant form')
	await form.locator('input[name=alias]').fill('fabrikam')
	await form.locator('input[name=who]').fill('admin')
	await form.locator('button[type=submit]').click()
	await expect(page.locator('.sheet')).toHaveCount(0)
	await expect(page.getByRole('link', { name: 'fabrikam', exact: true })).toBeVisible()

	// Opening one lands on the tenant itself, named by the head of the sidebar, and
	// its holders are one click below -- the administrator `Tenant.Add` wrote, read
	// back through the second server this page is running.
	await page.getByRole('link', { name: 'fabrikam', exact: true }).click()
	await expect(page.locator('nav button.head')).toHaveText('fabrikam')
	await page.locator('nav button', { hasText: 'holders' }).click()
	const holders = page.getByRole('table', { name: 'Holder list' })
	const admin = holders.getByRole('link', { name: /\badmin$/ })
	await expect(admin).toBeVisible()
	await admin.click()
	await expect(page.locator('.holder-profile-identity small')).toHaveText('admin')
	await expect(page.getByRole('group', { name: 'Profile and contact' })).toBeVisible()
	await page.locator('.console-topbar').getByRole('button', { name: 'Back to holders' }).click()
	await expect(holders).toBeVisible()

	await page.locator('nav').getByRole('button', { name: 'tenants', exact: true }).click()
	await page.getByRole('link', { name: 'contoso', exact: true }).click()
	const connections = page.getByRole('region', { name: 'Connections', exact: true }).getByRole('table', { name: 'Connection list' })
	await expect(connections.locator('tbody tr')).toHaveCount(3)
	for (const name of ['entra', 'github', 'google']) {
		await expect(connections.getByRole('button', { name, exact: true })).toBeVisible()
	}
	await page.locator('nav').getByRole('button', { name: 'holders', exact: true }).click()
	const access = page.getByRole('group', { name: 'Sign-in and access' })
	const controls = access.getByRole('group', { name: 'Holder controls' })
	const addTotp = controls.getByRole('button', { name: 'Add TOTP' })
	const totpDialog = page.getByRole('dialog', { name: 'Add TOTP' })
	const signInMethods = access.getByRole('region', { name: 'Sign-In Methods' })
	const addresses = page.getByRole('region', { name: 'Identities' })
	const keys = page.getByRole('table', { name: 'API keys' })
	const back = page.locator('.console-topbar').getByRole('button', { name: 'Back to holders' })
	const inspect = async (alias: string) => {
		await holders.getByRole('link', { name: new RegExp(`\\b${alias}$`) }).click()
		await expect(page.locator('.holder-profile-identity small')).toHaveText(alias)
	}

	await inspect('erin')
	const accounts = page.getByRole('table', { name: 'Accounts elsewhere', exact: true })
	const links = page.getByRole('table', { name: 'Links', exact: true })
	await expect(accounts.locator('tbody tr')).toHaveCount(4)
	await expect(links.locator('tbody tr')).toHaveCount(4)
	await expect(accounts.getByRole('cell', { name: '@erin:chat.example' })).toBeVisible()
	await expect(links.getByRole('link', { name: 'https://ops.contoso.example/notes' })).toHaveAttribute('href', 'https://ops.contoso.example/notes')
	await expect(signInMethods.getByRole('table')).toHaveCount(0)
	const methodGrid = signInMethods.locator('.sign-in-methods')
	const methodColumns = await methodGrid.evaluate((element) =>
		element.ownerDocument.defaultView!.getComputedStyle(element).gridTemplateColumns.split(' '))
	expect(methodColumns).toHaveLength(4)
	const passwordMethod = signInMethods.getByRole('button', { name: /^PW Last changed Never$/ })
	await expect(passwordMethod.locator('.sign-in-method-type')).toHaveText('PW')
	await expect(passwordMethod.locator('svg')).toHaveCount(1)
	await expect(signInMethods.getByRole('heading')).toHaveCount(0)
	await expect(passwordMethod).toHaveAttribute('data-section-layout', 'section')
	await expect(passwordMethod).toHaveCSS('border-radius', '10px')
	await expect(passwordMethod).toHaveCSS('padding', '12px')
	await expect(methodGrid).toHaveCSS('gap', '4px')
	await expect(methodGrid).toHaveCSS('background-image', 'none')
	const pageBackground = await methodGrid.evaluate((element) =>
		element.ownerDocument.defaultView!.getComputedStyle(element.ownerDocument.body).backgroundColor)
	await expect(passwordMethod).not.toHaveCSS('background-color', pageBackground)
	await expect(signInMethods.locator('.sign-in-methods-scroll')).toHaveCSS('background-color', pageBackground)
	const methodsViewport = signInMethods.locator('[data-scroll-area="viewport"]')
	const methodsBox = (await methodsViewport.boundingBox())!
	const methodsSectionBox = (await signInMethods.boundingBox())!
	const cardSize = (await passwordMethod.boundingBox())!
	expect((methodsBox.height - 4) / cardSize.height).toBeCloseTo(1.2)
	expect(methodsBox.x).toBeCloseTo(methodsSectionBox.x)
	expect(methodsBox.y).toBeCloseTo(methodsSectionBox.y)
	expect(methodsBox.width).toBeCloseTo(methodsSectionBox.width)
	expect(methodsBox.y + methodsBox.height).toBeCloseTo(methodsSectionBox.y + methodsSectionBox.height)
	await expect(access.getByText('signing in is open', { exact: true })).toHaveCount(0)
	await passwordMethod.hover()
	await expect(passwordMethod.locator('strong')).toHaveCSS('text-decoration-line', 'none')
	await passwordMethod.click()
	const passwordDetails = page.getByRole('dialog', { name: 'Password', exact: true })
	await expect(passwordDetails.locator('.floating-card')).toHaveCSS('width', '320px')
	await expect(passwordDetails.locator('.floating-card')).toHaveCSS('height', '320px')
	await expect(passwordDetails.getByText('Last changed', { exact: true })).toBeVisible()
	await expect(passwordDetails.getByText('Never changed', { exact: true })).toBeVisible()
	await expect(passwordDetails.getByRole('button', { name: 'Unlock', exact: true })).toBeDisabled()
	await passwordDetails.getByRole('button', { name: 'Reset', exact: true }).click()
	await expect(passwordDetails.getByText(/invalidates existing sessions/)).toBeVisible()
	await passwordDetails.getByRole('button', { name: 'Cancel' }).click()
	await expect(passwordDetails.getByRole('button', { name: 'Reset', exact: true })).toBeVisible()
	await passwordDetails.getByRole('button', { name: 'Close', exact: true }).click()
	await expect(passwordMethod).toBeFocused()
	const totpMethod = signInMethods.getByRole('button', { name: /^TOTP Work authenticator/ })
	await totpMethod.press('Enter')
	const totpDetails = page.getByRole('dialog', { name: 'TOTP', exact: true })
	await expect(totpDetails.getByText('Work authenticator', { exact: true })).toBeVisible()
	await page.keyboard.press('Escape')
	await expect(totpMethod).toBeFocused()
	await expect(addresses.getByRole('button', { name: 'erin@contoso.example Verified' })).toBeVisible()
	await expect(addresses.getByRole('button', { name: 'erin.backup@contoso.example', exact: true })).toBeVisible()
	await back.click()

	await inspect('mira')
	await expect(accounts.getByRole('cell', { name: 'mira', exact: true })).toBeVisible()
	await expect(links.getByRole('link', { name: 'https://engineering.contoso.example/runbook' })).toBeVisible()
	const githubMethod = signInMethods.getByRole('button', { name: /^github 84319027 Linked on \d{4}/ })
	const entraMethod = signInMethods.getByRole('button', { name: /^entra / })
	const unsetPassword = signInMethods.getByRole('button').first()
	await expect(unsetPassword).toHaveAccessibleName('PW Not set')
	await entraMethod.click()
	const entraDetails = page.getByRole('dialog', { name: 'entra', exact: true })
	const accountId = '3714cc62-23a5-4ad9-8b4f-365821436893'
	const compactId = entraDetails.getByRole('button', { name: `Copy account ID ${accountId}` })
	const idText = compactId.locator('.button-content > span')
	const suffix = compactId.locator('.button-content')
	await expect(idText).toHaveText(accountId)
	await entraDetails.locator('.card-heading').hover()
	expect(await suffix.evaluate((element) =>
		element.ownerDocument.defaultView!.getComputedStyle(element, '::after').content)).toBe('"…6893"')
	const textOrigin = () => idText.evaluate((value) => {
		const text = value.ownerDocument.createRange()
		text.setStart(value.firstChild!, 0)
		text.setEnd(value.firstChild!, 8)
		const { top, left } = text.getBoundingClientRect()
		return { top, left }
	})
	const compactOrigin = await textOrigin()
	const compactBox = (await idText.boundingBox())!
	await compactId.hover()
	expect((await idText.boundingBox())!.width).toBeGreaterThan(compactBox.width)
	expect((await idText.boundingBox())!.height).toBeCloseTo(compactBox.height)
	expect(await textOrigin()).toEqual(compactOrigin)
	const detailHeights = await entraDetails.locator('dl, dt, dd, button').evaluateAll((elements) =>
		elements.map((element) => element.getBoundingClientRect().height))
	expect(detailHeights.filter((height) => !Number.isInteger(height))).toEqual([])
	await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(base).origin })
	await idText.click()
	await expect.poll(() => page.evaluate(() => {
		const { clipboard } = (globalThis as unknown as { navigator: { clipboard: { readText: () => Promise<string> } } }).navigator
		return clipboard.readText()
	})).toBe(accountId)
	await entraDetails.getByRole('button', { name: 'Close', exact: true }).click()
	await expect(entraMethod).toBeFocused()
	// Leave GitHub as Mira's only way to sign in for the next unlink check.
	await entraMethod.click()
	await entraDetails.getByRole('button', { name: 'Unlink', exact: true }).click()
	await expect(entraDetails).toHaveCount(0)
	await expect(entraMethod).toHaveCount(0)

	await githubMethod.click()
	const githubDetails = page.getByRole('dialog', { name: 'github', exact: true })
	await expect(githubDetails.locator('.floating-card')).toHaveCSS('width', '320px')
	await expect(githubDetails.locator('.floating-card')).toHaveCSS('height', '320px')
	await expect(githubDetails.getByText('84319027', { exact: true })).toBeVisible()
	await expect(githubDetails.getByText('Linked on', { exact: true })).toBeVisible()
	const unlink = githubDetails.getByRole('button', { name: 'Unlink', exact: true })
	await unlink.hover()
	const beforeUnlink = await githubDetails.locator('.floating-card').boundingBox()
	await unlink.click()
	await expect(githubDetails.getByRole('alert')).toContainText('this is the only way they can sign in')
	expect(await githubDetails.locator('.floating-card').boundingBox()).toEqual(beforeUnlink)
	await githubDetails.getByRole('button', { name: 'Close', exact: true }).click()
	await expect(githubMethod).toBeFocused()

	await unsetPassword.click()
	await expect(passwordDetails.getByText('Not set', { exact: true })).toBeVisible()
	await passwordDetails.getByRole('button', { name: 'Set', exact: true }).click()
	await passwordDetails.getByRole('button', { name: 'Confirm' }).click()
	await expect(passwordDetails.getByRole('textbox', { name: 'New password' })).toHaveValue(/\S/)
	await passwordDetails.getByRole('button', { name: 'Done' }).click()
	await expect(unsetPassword).toHaveAccessibleName(/^PW Last changed/)
	await unsetPassword.click()
	await passwordDetails.getByRole('button', { name: 'Erase', exact: true }).click()
	await passwordDetails.getByRole('button', { name: 'Erase', exact: true }).click()
	await expect(passwordDetails).toHaveCount(0)
	await expect(unsetPassword).toHaveAccessibleName('PW Not set')
	await unsetPassword.click()
	await passwordDetails.getByRole('button', { name: 'Set', exact: true }).click()
	await passwordDetails.getByRole('button', { name: 'Confirm' }).click()
	await passwordDetails.getByRole('button', { name: 'Done' }).click()
	await githubMethod.click()
	await unlink.click()
	await expect(githubDetails).toHaveCount(0)
	await expect(githubMethod).toHaveCount(0)
	await expect(signInMethods).toBeFocused()
	await back.click()

	await inspect('nora')
	await signInMethods.getByRole('button', { name: /^PW Locked until \d{4}/ }).click()
	const lockedDetails = page.getByRole('dialog', { name: 'Password', exact: true })
	await expect(lockedDetails.getByText('Locked until', { exact: true })).toBeVisible()
	await expect(lockedDetails.locator('dd.bad')).toHaveText(/^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/)
	const unlock = lockedDetails.getByRole('button', { name: 'Unlock', exact: true })
	await expect(unlock).toBeEnabled()
	await unlock.click()
	await expect(lockedDetails.getByText('Locked until', { exact: true })).toHaveCount(0)
	await expect(unlock).toBeDisabled()
	await lockedDetails.getByRole('button', { name: 'Erase', exact: true }).click()
	await lockedDetails.getByRole('button', { name: 'Erase', exact: true }).click()
	await expect(lockedDetails.getByRole('alert')).toContainText('this is the only way they can sign in')
	await lockedDetails.getByRole('button', { name: 'Cancel' }).click()
	await lockedDetails.getByRole('button', { name: 'Reset', exact: true }).click()
	await lockedDetails.getByRole('button', { name: 'Confirm' }).click()
	await expect(lockedDetails.getByRole('textbox', { name: 'New password' })).toHaveValue(/\S/)
	await lockedDetails.getByRole('button', { name: 'Done' }).click()
	await expect(signInMethods.getByRole('button', { name: /^PW Last changed/ })).toBeVisible()
	await back.click()

	await inspect('owen')
	await expect(access.getByText(/^suspended since \d{4}/)).toHaveCount(0)
	await expect(access.getByText(/^everything issued before \d{4}/)).toHaveCount(0)
	const standing = access.getByRole('region', { name: 'Account status' })
	const suspend = standing.getByRole('button', { name: 'Suspend', exact: true })
	const enable = standing.getByRole('button', { name: 'Enable', exact: true })
	const status = page.getByRole('tooltip')
	const suspendDialog = page.getByRole('dialog', { name: 'Suspend holder', exact: true })
	const cancelSuspend = suspendDialog.getByRole('button', { name: 'Cancel', exact: true })
	const confirmSuspend = suspendDialog.getByRole('button', { name: 'Confirm', exact: true })
	await expect(suspend).toBeDisabled()
	await expect(enable).toBeEnabled()
	await expect(standing.getByRole('button')).toHaveCount(2)
	await expect(page.locator('.console-topbar').getByRole('button', { name: /^(Suspend|Enable)$/ })).toHaveCount(0)
	await expect(standing.locator('[data-section-layout="group"]')).toHaveCount(1)
	const accountButtons = controls.getByRole('button')
	expect(await accountButtons.evaluateAll((buttons) => buttons.map((button) => button.getAttribute('aria-label')))).toEqual([
		'Erase holder', 'Suspend', 'Enable', 'Sign out everywhere', 'Add TOTP',
	])
	for (const button of await accountButtons.all()) {
		await expect(button).toHaveAttribute('data-section-layout', 'section')
		await expect(button).toHaveCSS('width', '64px')
		await expect(button).toHaveCSS('height', '64px')
	}
	const boxes = await accountButtons.evaluateAll((buttons) => buttons.map((button) => {
		const { left, right, top, bottom } = button.getBoundingClientRect()
		return { left, right, top, bottom }
	}))
	const enableBox = boxes[2]!
	const signInBox = (await signInMethods.boundingBox())!
	const contactBox = (await page.getByRole('group', { name: 'Profile and contact' }).boundingBox())!
	expect(enableBox.top).toBeCloseTo(contactBox.y)
	expect(boxes.slice(1).map((box, i) => Math.round(box.left - boxes[i]!.right))).toEqual([4, 4, 4, 4])
	expect(boxes[4]!.right).toBeCloseTo(signInBox.x + signInBox.width)
	expect(signInBox.y - enableBox.bottom).toBeCloseTo(4)
	await enable.hover()
	await expect(status).toHaveText(/^Suspended since \d{4}/)
	await expect(enable).toHaveAttribute('aria-describedby', (await status.getAttribute('id'))!)
	await enable.click()
	await expect(suspend).toBeEnabled()
	await expect(enable).toBeDisabled()
	await expect(suspendDialog).toHaveCount(0)
	await expect(status).toHaveText('Active')
	await suspend.hover()
	await expect(status).toHaveCount(0)
	await page.mouse.move((enableBox.left + enableBox.right) / 2, (enableBox.top + enableBox.bottom) / 2)
	await expect(status).toHaveText('Active')
	await suspend.hover()
	await expect(status).toHaveCount(0)

	await suspend.click()
	await expect(suspendDialog).toContainText('blocks sign-in and access through their existing sessions, API keys, and delegations')
	await expect(cancelSuspend).toBeFocused()
	await cancelSuspend.click()
	await expect(suspendDialog).toHaveCount(0)
	await expect(suspend).toBeFocused()
	await expect(enable).toBeDisabled()

	await suspend.click()
	await confirmSuspend.click()
	await expect(suspendDialog).toHaveCount(0)
	await expect(suspend).toBeDisabled()
	await expect(enable).toBeEnabled()
	await expect(enable).toBeFocused()
	await enable.hover()
	await expect(status).toHaveText(/^Suspended since \d{4}/)
	await back.click()

	await inspect('inventory-bot')
	await expect(keys.getByText('Daily inventory', { exact: true })).toBeVisible()
	const retired = keys.getByRole('row').filter({ hasText: 'Retired import' })
	const expiry = retired.locator('.key-expiry')
	await expect(expiry).toHaveText(/^Expired .+ ago$/)
	expect(Date.parse((await expiry.locator('time').getAttribute('datetime'))!)).toBeLessThan(Date.now())
	await retired.getByRole('cell').nth(2).click()
	const retiredDetails = page.getByRole('dialog', { name: 'API key Retired import' })
	await expect(retiredDetails.getByText('retired-import', { exact: true })).toBeVisible()
	await expect(retiredDetails.getByText('Allowed methods', { exact: true })).toBeVisible()
	await expect(retiredDetails.getByText('/roster.HolderService/List', { exact: true })).toBeVisible()
	await retiredDetails.getByRole('button', { name: 'Close', exact: true }).click()
	await expect(retired.getByRole('button', { name: 'Open API key Retired import' })).toBeFocused()
	await back.click()

	await inspect('jules')
	await expect(accounts.getByRole('cell', { name: '@jules@design.example', exact: true })).toBeVisible()
	await expect(links.locator('tbody tr')).toHaveCount(2)
	await expect(access.getByText(/their directory calls them/)).toHaveCount(0)
	await expect(signInMethods.locator('.sign-in-method-empty')).toHaveCount(7)
	await expect(signInMethods.getByRole('button')).toHaveCount(1)
	await expect(signInMethods.getByRole('button').first()).toHaveAccessibleName('PW Not set')
	await expect(signInMethods.getByRole('scrollbar', { name: 'Scroll sign-in methods' })).toBeVisible()
	await expect(addresses.getByRole('button', { name: 'jules@contoso.example', exact: true })).toBeVisible()
	await expect(addresses.getByText(/their directory says their address|jules\.laurent@contoso\.example/)).toHaveCount(0)
	await addTotp.click()
	await totpDialog.getByRole('textbox', { name: 'Authenticator name' }).fill('Test authenticator')
	await totpDialog.getByRole('button', { name: 'Confirm' }).click()
	await expect(totpDialog.getByRole('textbox', { name: 'Setup URI' })).toHaveValue(/^otpauth:\/\/totp\//)
	await totpDialog.getByRole('button', { name: 'Done' }).click()
	await expect(signInMethods.getByRole('button').nth(1)).toHaveAccessibleName(/^TOTP Test authenticator/)
	await back.click()

	await inspect('noah')
	await expect(accounts.getByRole('link', { name: 'https://community.contoso.example/members/noah' })).toBeVisible()
	await expect(links.getByRole('link', { name: 'https://noah.example/projects' })).toBeVisible()
	await expect(signInMethods.locator('.sign-in-method-empty')).toHaveCount(7)
	await expect(keys.getByText('No API keys')).toBeVisible()
	await controls.getByRole('button', { name: 'Sign out everywhere' }).click()
	await expect(controls.getByRole('button', { name: 'Sign out everywhere' })).toBeEnabled()
	const eraseHolder = controls.getByRole('button', { name: 'Erase holder' })
	const eraseDialog = page.getByRole('dialog', { name: 'Erase holder', exact: true })
	await eraseHolder.click()
	await eraseDialog.getByRole('button', { name: 'Cancel' }).click()
	await expect(eraseDialog).toHaveCount(0)
	await expect(eraseHolder).toBeFocused()
	await eraseHolder.click()
	await eraseDialog.getByRole('button', { name: 'Erase', exact: true }).click()
	await expect(holders).toBeVisible()
	await expect(holders.getByRole('link', { name: /\bnoah$/ })).toHaveCount(0)

	await admin.click()
	await expect(accounts.getByRole('cell', { name: 'contoso-admin', exact: true })).toBeVisible()
	await expect(links.getByRole('link', { name: 'https://ops.contoso.example/admin' })).toBeVisible()
	await expect(addresses.getByRole('button', { name: 'admin@contoso.example Verified', exact: true })).toBeVisible()
	await expect(addresses.getByRole('button', { name: 'ops@contoso.example', exact: true })).toBeVisible()
	const syncKey = keys.getByRole('row').filter({ hasText: 'Directory sync' })
	await expect(syncKey.getByRole('cell')).toHaveText([
		'', /^Directory syncExpires in /, /^\/roster\.HolderService\/\*/, /^(now|.+ ago)$/,
	])
	await expect(keys.getByRole('row').filter({ hasText: 'Profile reader' }).getByRole('cell')).toHaveText([
		'', 'Profile readerNever expires', '/roster.MeService/Get', 'Never',
	])
	const expectKeysFit = () => expect.poll(() => keys.evaluate((table) => {
		const viewport = table.closest('.keys-table-viewport')!
		return viewport.scrollWidth === viewport.clientWidth && Math.round(table.getBoundingClientRect().width) === viewport.clientWidth
	})).toBe(true)
	const wildcard = syncKey.getByText('/roster.HolderService/*', { exact: true })
	await expect.poll(() => wildcard.evaluate((badge) => badge.scrollWidth <= badge.clientWidth)).toBe(true)
	await syncKey.getByRole('button', { name: 'Open API key Directory sync' }).press('Enter')
	const syncDetails = page.getByRole('dialog', { name: 'API key Directory sync' })
	await expect(syncDetails.locator('.key-detail-methods li')).toHaveText([
		'/roster.MeService/Get', '/roster.HolderService/*', '/roster.EmailService/List',
	])
	await syncDetails.getByRole('button', { name: 'Close', exact: true }).click()
	await expectKeysFit()
	await page.setViewportSize({ width: 390, height: 720 })
	await expectKeysFit()
	await expect(keys.getByRole('columnheader', { name: 'name', exact: true })).toHaveCSS('width', '100px')
	await keys.getByRole('checkbox', { name: 'Select all API keys' }).check()
	await expect(keys.getByRole('checkbox', { name: 'Select API key Directory sync' })).toBeChecked()
	await expect(keys.getByRole('checkbox', { name: 'Select API key Profile reader' })).toBeChecked()
	await page.getByRole('button', { name: 'API key actions', exact: true }).click()
	await page.getByRole('menuitem', { name: 'Erase', exact: true }).click()
	await expect(keys.getByText('No API keys')).toBeVisible()
})

// A picture in the sandbox: `Portray` keeps it in the instance's file store,
// in its own database as a deployment's is, and the page draws it from what
// `HolderService/Portrait` answers, since a page has no listener to ask.
test('a picture kept in the sandbox is drawn', async ({ page }) => {
	test.setTimeout(120_000)
	await page.goto(base)
	await page.locator('input[name=alias]').fill('admin')
	await page.locator('input[name=password]').fill('admin')
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('admin', { timeout: 90_000 })
	const navigation = page.locator('nav')
	await navigation.getByRole('button', { name: 'tenants', exact: true }).click()
	await page.getByRole('link', { name: 'contoso', exact: true }).click()
	await navigation.getByRole('button', { name: 'holders', exact: true }).click()
	await page.getByRole('link', { name: /\badmin$/ }).first().click()

	const photo = page.getByRole('button', { name: 'Change profile photo' })
	await expect(photo.locator('img')).toHaveCount(0)
	const pixel = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==', 'base64')
	const chooser = page.waitForEvent('filechooser')
	await photo.click()
	await (await chooser).setFiles({ name: 'pixel.png', mimeType: 'image/png', buffer: pixel })
	await expect(photo.locator('img')).toHaveAttribute('src', /^blob:/)
	await expect.poll(() => drawn(photo.locator('img'))).toBeGreaterThan(0)
})

// And a banner, the same way: `ChangeBanner` keeps it in the instance's file
// store, and the page draws what `HolderService/Banner` answers, since there is
// no route to ask.
test('a banner kept in the sandbox is drawn', async ({ page }) => {
	test.setTimeout(120_000)
	await page.goto(base)
	await page.locator('input[name=alias]').fill('admin')
	await page.locator('input[name=password]').fill('admin')
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('admin', { timeout: 90_000 })
	const navigation = page.locator('nav')
	await navigation.getByRole('button', { name: 'tenants', exact: true }).click()
	await page.getByRole('link', { name: 'contoso', exact: true }).click()
	await navigation.getByRole('button', { name: 'holders', exact: true }).click()
	await page.getByRole('link', { name: /\badmin$/ }).first().click()

	const banner = page.locator('section.profile .banner')
	await expect(banner.locator('img')).toHaveCount(0)
	const chooser = page.waitForEvent('filechooser')
	await banner.getByRole('button', { name: 'add a banner', exact: true }).click()
	await (await chooser).setFiles({ name: 'wide.png', mimeType: 'image/png', buffer: png(48, 16, [200, 40, 40]) })
	await expect(banner.locator('img')).toHaveAttribute('src', /^blob:/)
	await expect.poll(() => drawn(banner.locator('img'))).toBeGreaterThan(0)
})

// A client secret typed at the admin console is sent once and kept by the
// connection, sealed: the row says `kept`, and nothing of the page holds what
// was typed once the write has landed -- not the form, which is gone, not the
// document, and not the page's storage. Typed with a space at its end it is
// refused, and the refusal says so without the secret.
test('a client secret typed at the admin console is kept, and the page holds it nowhere', async ({ page }, testInfo) => {
	test.setTimeout(120_000)
	const secret = 'admin-console-e2e-secret'
	await page.goto(base)
	await page.locator('input[name=alias]').fill('admin')
	await page.locator('input[name=password]').fill('admin')
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('admin', { timeout: 90_000 })
	await page.locator('nav').getByRole('button', { name: 'tenants', exact: true }).click()
	await page.getByRole('link', { name: 'contoso', exact: true }).click()
	await page.locator('nav').getByRole('button', { name: 'connections', exact: true }).click()

	await page.getByRole('button', { name: 'Add provider', exact: true }).click()
	const add = page.getByRole('dialog', { name: 'Add provider', exact: true })
	await add.getByRole('textbox', { name: 'Name', exact: true }).fill('okta')
	await add.getByRole('textbox', { name: 'Issuer', exact: true }).fill('https://okta.example.test')
	await add.getByRole('textbox', { name: 'Client ID', exact: true }).fill('roster-at-okta')
	const typed = add.getByLabel('Client secret', { exact: true })
	await expect(typed).toHaveAttribute('type', 'password')
	await expect(typed).toHaveAttribute('autocomplete', 'new-password')

	await typed.fill(`${secret} `)
	await add.getByRole('button', { name: 'Confirm', exact: true }).click()
	const refused = page.getByText(/begins or ends with a space/)
	await expect(refused).toBeVisible()
	await expect(refused).not.toContainText(secret)

	await typed.fill(secret)
	await add.getByRole('button', { name: 'Confirm', exact: true }).click()
	await expect(add).toHaveCount(0)
	const row = page.getByRole('row', { name: /okta/ })
	await expect(row).toContainText('kept')

	await heldNowhere(page, secret)

	// Edited, the field is empty and says one is kept.
	await row.getByRole('button', { name: /okta/ }).click()
	const edit = page.getByRole('dialog', { name: 'Edit okta', exact: true })
	await expect(edit.getByLabel('Client secret', { exact: true })).toHaveValue('')
	await expect(edit.getByLabel('Client secret', { exact: true })).toHaveAttribute('placeholder', /one is kept/)
	await expect(edit.getByText('To change the issuer, type its client secret again')).toBeVisible()
	await page.screenshot({ path: testInfo.outputPath('admin-console-editing-a-kept-secret.png') })

	// The reference begins empty, and saved so, with no secret typed, the
	// connection goes on keeping the one it has.
	await expect(edit.getByRole('textbox', { name: 'Secret reference', exact: true })).toHaveValue('')
	await edit.getByRole('textbox', { name: 'Client ID', exact: true }).fill('roster-at-okta-again')
	await edit.getByRole('button', { name: 'Save', exact: true }).click()
	await expect(edit).toHaveCount(0)
	await expect(row).toContainText('roster-at-okta-again')
	await expect(row).toContainText('kept')
})

// heldNowhere is a secret in no part of the page a script can read: the
// document, the value of any field, and the page's storage.
async function heldNowhere(page: import('@playwright/test').Page, secret: string) {
	expect(await page.content()).not.toContain(secret)
	// The fields' values and the page's storage, read in the page: neither is
	// in what `content()` answers.
	const values = await page.locator('input, textarea').evaluateAll((vs) => vs.map((v) => (v as unknown as { value: string }).value))
	const storage = await page.evaluate<string>('JSON.stringify([localStorage, sessionStorage])')
	for (const v of [...values, storage, page.url()]) expect(v).not.toContain(secret)
}
