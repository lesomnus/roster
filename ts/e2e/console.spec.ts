import { expect, test, type Locator, type Page } from '@playwright/test'

import { drawn } from './drawn.js'
import { kept, mirrors, movedOn } from './mirror.js'

declare function getComputedStyle(element: unknown): { borderTopRightRadius: string; borderTopWidth: string; rowGap: string; gridTemplateColumns: string; getPropertyValue(name: string): string }

// The admin console, as an operator uses it: sign in with the password `roster init`
// took, stand a tenant up from the tenants screen -- which is the page
// reaching the admin listener from another origin, with the session cookie
// the control listener set -- and see their first person.

const base = process.env['E2E_CONSOLE'] ?? 'http://127.0.0.1:18062/'
const operator = process.env['E2E_OPS_USER'] ?? 'admin'
const password = process.env['E2E_OPS_PASSWORD'] ?? ''

test('an operator signs in and stands a customer up', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	await page.locator('nav button', { hasText: 'tenants' }).click()
	await expect(page.getByRole('table', { name: 'Tenant list' })).toBeVisible()
	await expect(page.getByRole('table', { name: 'Tenant list' }).getByRole('columnheader')).toHaveText(['', 'Name', 'Created'])
	await expect(page.getByRole('link', { name: /\bcontoso$/ })).toBeVisible()

	const topbar = page.locator('.console-topbar')
	const addTenant = topbar.getByRole('button', { name: 'Add tenant', exact: true })
	await expect(page.locator('nav').getByRole('button', { name: 'Add tenant', exact: true })).toHaveCount(0)
	await addTenant.click()
	const modal = page.getByRole('dialog', { name: 'Add tenant' })
	await expect(modal.locator('.floating-card')).toBeVisible()
	const form = modal.locator('form')
	await expect(form.locator('input[name=alias]')).toBeFocused()
	await form.locator('input[name=alias]').fill('fabrikam')
	await form.locator('input[name=name]').fill('Fabrikam')
	await form.locator('input[name=who]').fill('admin')
	await modal.getByRole('button', { name: 'Confirm' }).click()
	// The exiting dialog is hidden from the accessibility tree while the page is still inert.
	await expect(page.locator('dialog, [role="dialog"]')).toHaveCount(0)
	await expect(page.getByRole('link', { name: 'Fabrikam fabrikam', exact: true }).locator('small')).toHaveText('fabrikam')

	const search = page.getByRole('searchbox', { name: 'Search tenants' })
	await search.fill('fabri')
	await expect(page).toHaveURL(/\/tenant\?q=fabri$/)
	await expect(page.getByRole('link', { name: /\bcontoso$/ })).toHaveCount(0)
	await expect(page.getByRole('link', { name: /\bfabrikam$/ })).toBeVisible()
	await page.reload()
	await expect(search).toHaveValue('fabri')
	await expect(page.getByRole('link', { name: /\bcontoso$/ })).toHaveCount(0)
	await search.fill('')

	// Selecting a tenant puts its screens in the **sidebar**, which is the shape
	// the user console has -- one console's worth of screens rather than a
	// disclosure under a table row.
	const selected = page.getByRole('checkbox', { name: 'Select fabrikam', exact: true })
	await selected.check()
	await expect(selected).toBeChecked()
	await expect(page.getByRole('checkbox', { name: 'Select all listed tenants' })).toBeChecked({ indeterminate: true })
	await expect(page).toHaveURL(/\/tenant$/)
	await page.getByRole('link', { name: /\bfabrikam$/ }).click()

	// Opening one lands on the tenant **itself** and not on its holders: the first
	// thing somebody who just chose a customer wants is to know they chose the
	// right one. The head of the sidebar is what says which, so that is what is
	// asserted -- `h1` says which deployment and never which tenant, because a name
	// in both places is a name somebody has to keep in step.
	const head = page.locator('nav button.head')
	await expect(page).toHaveURL(/\/tenant\/@fabrikam$/)
	await expect(head).toHaveText('fabrikam')
	await expect(page.locator('.console-brand h1')).toHaveText('roster')

	// And it is the tenant's own screen under it, with the alias it was reached by
	// and the form that changes what it says about itself.
	await expect(page.getByRole('region', { name: 'Tenant identity' })).toContainText('fabrikam')
	await expect(page.getByRole('region', { name: 'Configuration' })).toBeVisible()
	const profile = page.getByRole('region', { name: 'Tenant identity' })
	const domainSettings = page.getByRole('group', { name: 'Tenant domains' })
	await expect(profile.getByRole('heading', { name: 'Fabrikam', exact: true })).toBeVisible()
	expect((await domainSettings.boundingBox())!.x).toBeGreaterThan((await profile.boundingBox())!.x)
	expect((await domainSettings.boundingBox())!.y).toBe((await profile.boundingBox())!.y)
	const desktop = page.viewportSize()!
	await page.setViewportSize({ width: 480, height: 800 })
	// The narrow layout comes a moment after the viewport does, so it is waited
	// for: read once, the two were sometimes still side by side.
	await expect.poll(async () => (await domainSettings.boundingBox())!.y - (await profile.boundingBox())!.y).toBeGreaterThan(0)
	await page.setViewportSize(desktop)
	const tenantName = profile.getByRole('textbox', { name: 'name', exact: true })
	const allowAccountDeletion = page.getByRole('switch', { name: 'Account deletion' })
	await expect(page.getByRole('checkbox')).toHaveCount(0)
	await expect(page.getByRole('searchbox')).toHaveCount(0)
	await expect(page.getByRole('region', { name: 'Configuration' }).getByRole('button', { name: /^(Cancel|Save)$/ })).toHaveCount(0)
	const directory = page.getByRole('region', { name: 'Directory', exact: true })
	await expect(directory.getByRole('button', { name: 'Cancel' })).toBeDisabled()
	await expect(directory.getByRole('button', { name: 'Save' })).toBeDisabled()
	await expect(allowAccountDeletion).not.toBeChecked()
	await tenantName.fill('Fabrikam Studio')
	await allowAccountDeletion.click()
	await expect(allowAccountDeletion).toBeChecked()
	await expect(allowAccountDeletion).not.toHaveAttribute('aria-busy', 'true')
	await expect(profile.getByRole('heading', { name: 'Fabrikam Studio', exact: true })).toBeVisible()

	// The place is in the address bar: back leaves the screen and stays in the app,
	// forward returns, and a reload keeps it.
	await page.goBack()
	await expect(page).toHaveURL(/\/tenant$/)
	await page.goForward()
	await expect(page).toHaveURL(/\/tenant\/@fabrikam$/)
	await page.reload()
	await expect(head).toHaveText('fabrikam')
	await expect(allowAccountDeletion).toBeChecked()

	// Returning to the tenant picker keeps the last tenant's screens reachable.
	await expect(page.getByRole('navigation').getByRole('button', { name: 'you', exact: true })).toHaveCount(0)
	await page.locator('nav button', { hasText: 'tenants' }).click()
	await expect(page.locator('.console-brand h1')).toHaveText('roster')
	await page.locator('nav button', { hasText: 'holders' }).click()
	await expect(page).toHaveURL(/\/tenant\/@fabrikam\/holder$/)
	await expect(page.getByRole('table', { name: 'Holder list' }).getByRole('link', { name: /\badmin$/ })).toBeVisible()

	// The old Hosts address opens the tenant settings section.
	await expect(page.locator('nav').getByRole('button', { name: 'hosts', exact: true })).toHaveCount(0)
	await page.goto(new URL('/tenant/@fabrikam/host', base).href)
	await expect(page).toHaveURL(/\/tenant\/@fabrikam#hosts$/)
	await page.goto(new URL('/tenant/@fabrikam/tenant?q=fabrikam#hosts', base).href)
	await expect(page).toHaveURL(/\/tenant\/@fabrikam\?q=fabrikam#hosts$/)
	await expect(page.getByRole('searchbox')).toHaveCount(0)
	await expect(page.getByRole('region', { name: 'Configuration' })).toBeAttached()
	const hosts = page.getByRole('region', { name: 'Hosts', exact: true })
	await expect(hosts.getByRole('table')).toHaveCount(0)
	const hostColumns = await hosts.locator('.card-grid').evaluate((grid) => getComputedStyle(grid).gridTemplateColumns.split(' ').length)
	await expect(hosts.locator('.card-grid-empty')).toHaveCount(2 * hostColumns)
	await hosts.getByRole('button', { name: 'Add host', exact: true }).click()
	const addHost = page.getByRole('dialog', { name: 'Add host', exact: true })
	await addHost.getByRole('textbox', { name: 'Name', exact: true }).fill('fabrikam.test')
	await addHost.getByRole('textbox', { name: 'Description' }).fill('staging')
	await addHost.getByRole('button', { name: 'Confirm', exact: true }).click()
	await expect(addHost).toHaveCount(0)

	const host = hosts.getByRole('button', { name: 'fabrikam.test', exact: true })
	await expect(host.locator('strong')).toHaveText('fabrikam')
	await expect(host.locator('small')).toHaveText('.test')
	expect(await host.evaluate((el) => el.clientHeight / el.clientWidth)).toBeGreaterThan(1)
	await expect(hosts.locator('.card-grid-empty')).toHaveCount(2 * hostColumns - 1)
	await host.click()
	const editHost = page.getByRole('dialog', { name: 'Edit fabrikam.test', exact: true })
	await expect(editHost.getByRole('textbox', { name: 'Name', exact: true })).toHaveCount(0)
	await expect(editHost.getByRole('textbox', { name: 'Description' })).toHaveValue('staging')
	await editHost.getByRole('textbox', { name: 'Description' }).fill('production')
	await editHost.getByRole('button', { name: 'Save', exact: true }).click()
	await expect(page.locator('dialog[open]')).toHaveCount(0)
	await expect(hosts.getByRole('checkbox')).toHaveCount(0)
	await expect(hosts.getByRole('button', { name: 'Host actions' })).toHaveCount(0)

	await page.goto(new URL('/tenant/@fabrikam/connection?q=example', base).href)
	await expect(page).toHaveURL(/\/tenant\/@fabrikam#connections$/)
	await expect(page.locator('nav').getByRole('button', { name: 'connections', exact: true })).toHaveCount(0)
	const connections = page.getByRole('region', { name: 'Connections', exact: true })
	await expect(connections.getByRole('table')).toHaveCount(0)
	await connections.getByRole('button', { name: 'Add provider', exact: true }).click()
	const provider = page.getByRole('dialog', { name: 'Add provider', exact: true })
	await provider.getByRole('button', { name: 'Custom', exact: true }).click()
	await provider.getByRole('textbox', { name: 'Name', exact: true }).fill('example-oidc')
	await provider.getByRole('textbox', { name: 'Issuer', exact: true }).fill('https://login.example.test')
	await provider.getByRole('textbox', { name: 'Client ID', exact: true }).fill('example-client')
	await provider.getByRole('button', { name: 'Confirm', exact: true }).click()
	const connection = connections.getByRole('button', { name: 'example-oidc', exact: true })
	await expect(connection.locator('.card-grid-label')).toHaveText('example-oidc')
	expect(await connection.evaluate((el) => el.clientHeight / el.clientWidth)).toBeCloseTo(1)
	await connection.click()
	const editConnection = page.getByRole('dialog', { name: 'Edit example-oidc', exact: true })
	await expect(editConnection.getByRole('textbox', { name: 'Issuer', exact: true })).toHaveValue('https://login.example.test')
	await expect(editConnection.getByRole('textbox', { name: 'Client ID', exact: true })).toHaveValue('example-client')
	await editConnection.getByRole('button', { name: 'Cancel', exact: true }).click()

	await page.goto(new URL('/tenant/@fabrikam/maildomain?q=other', base).href)
	await expect(page).toHaveURL(/\/tenant\/@fabrikam#mail-domains$/)
	await expect(page.locator('nav').getByRole('button', { name: 'mail domains', exact: true })).toHaveCount(0)
	const domains = page.getByRole('region', { name: 'Mail domains', exact: true })
	await domains.getByRole('button', { name: 'Add mail domain', exact: true }).click()
	const addDomain = page.getByRole('dialog', { name: 'Add mail domain', exact: true })
	await addDomain.getByRole('textbox', { name: 'Domain', exact: true }).fill('other.example.test')
	await addDomain.getByRole('combobox', { name: 'Provider', exact: true }).click()
	await page.getByRole('option', { name: 'example-oidc', exact: true }).click()
	await addDomain.getByRole('button', { name: 'Confirm', exact: true }).click()
	await expect(domains.getByRole('row', { name: /other\.example\.test/ })).toContainText('example-oidc')
	await expect(hosts.getByRole('button', { name: /other\.example\.test/ })).toHaveCount(0)
	await expect(page.getByRole('checkbox')).toHaveCount(0)
	await expect(page.getByRole('searchbox')).toHaveCount(0)

	await host.click()
	await expect(editHost.getByRole('textbox', { name: 'Description' })).toHaveValue('production')
	const editFooter = editHost.locator('.card-footer')
	const eraseHost = editFooter.getByRole('button', { name: 'Erase', exact: true })
	const saveHost = editFooter.getByRole('button', { name: 'Save', exact: true })
	expect((await eraseHost.boundingBox())!.x).toBeLessThan((await saveHost.boundingBox())!.x)
	await editHost.getByRole('textbox', { name: 'Description' }).fill('unsaved description')
	await eraseHost.click()
	const eraseConfirm = page.getByRole('dialog', { name: 'Erase fabrikam.test', exact: true })
	await eraseConfirm.getByRole('button', { name: 'Cancel', exact: true }).click()
	await expect(eraseConfirm).toHaveCount(0)
	await expect(editHost.getByRole('textbox', { name: 'Description' })).toHaveValue('unsaved description')
	await eraseHost.click()
	await eraseConfirm.getByRole('button', { name: 'Erase', exact: true }).click()
	await expect(host).toHaveCount(0)
	await expect(editHost).toHaveCount(0)
})

// A sign-out that could not clear this browser's copy of what the operator saw
// says so, rather than leave them believing nothing of it is here: the mirror
// was moved on by another page, as a later deploy's would, so the forget
// cannot reach it.
test('a sign-out that leaves what was seen on this browser says so', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)
	await expect.poll(() => mirrors(page)).toHaveLength(1)
	const [theirs = ''] = await mirrors(page)
	await expect.poll(() => kept(page, theirs)).toBeGreaterThan(0)

	await movedOn(page, theirs)
	const profile = page.getByRole('navigation').getByRole('button', { name: /^Profile/ })
	await profile.click()
	const signOut = page.getByRole('menuitem', { name: 'Sign out', exact: true })
	await expect(signOut).toBeVisible()
	await page.keyboard.press('Escape')
	await expect(signOut).toBeHidden()
	await profile.click()
	await signOut.click()

	await expect(page.getByRole('alert')).toContainText('this browser still holds what you saw here')
	await expect(page.locator('input[name=password]')).toBeVisible()
})

test('the tenant list scrolls inside the section and fetches later pages', async ({ page }) => {
	test.setTimeout(90_000)
	await page.setViewportSize({ width: 1280, height: 420 })
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	const add = new URL('/roster.TenantService/Add', base).href
	for (let i = 0; i < 45; i++) {
		const alias = `scroll-${String(i).padStart(2, '0')}`
		const response = await page.request.post(add, {
			data: { alias, name: `Tenant ${i}` },
			headers: { 'Connect-Protocol-Version': '1' },
		})
		expect(response.ok(), await response.text()).toBe(true)
	}

	let nextRequests = 0
	await page.route('**/roster.TenantService/List', async (route) => {
		const body = route.request().postDataJSON() as { after?: string }
		if (body.after && ++nextRequests === 1) {
			await route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Interrupted page' } })
			return
		}
		await route.continue()
	})

	await page.reload()
	const section = page.getByRole('region', { name: 'tenants', exact: true })
	const scroll = page.getByRole('region', { name: 'tenants list' })
	const rows = scroll.locator('tbody tr').filter({ has: page.getByRole('checkbox', { name: /^Select / }) })
	await expect(rows).toHaveCount(20)
	expect(nextRequests).toBe(0)
	const sectionBounds = (await section.boundingBox())!
	const scrollBounds = (await scroll.boundingBox())!
	const tableBounds = (await scroll.getByRole('table').boundingBox())!
	expect(sectionBounds.y + sectionBounds.height).toBe(420)
	expect(tableBounds.x).toBe(scrollBounds.x)
	expect(tableBounds.width).toBe(scrollBounds.width)

	await scroll.press('End')
	const retry = scroll.getByRole('button', { name: 'Retry' })
	await expect(retry).toBeVisible()
	await expect(rows).toHaveCount(20)
	await retry.click()
	await expect(rows).toHaveCount(40)
	expect(nextRequests).toBe(2)

	// A search with no match in the loaded rows continues through the rest.
	await page.getByRole('searchbox', { name: 'Search tenants' }).fill('scroll-44')
	await expect(scroll.getByRole('link', { name: 'Tenant 44 scroll-44', exact: true })).toBeVisible()
	await expect(rows).toHaveCount(1)
	expect(nextRequests).toBe(3)
})

test('the holder table pages within its tenant and opens a holder directly', async ({ page }) => {
	test.setTimeout(90_000)
	await page.setViewportSize({ width: 1280, height: 420 })
	await page.goto(base)
	const root = page.locator('html')
	await expect(root).toHaveCSS('font-family', /Geist Variable/)
	await expect(root).toHaveCSS('--ui-font-mono', /Geist Mono Variable/)
	expect(await root.evaluate(async (element) => {
		const fonts = element.ownerDocument.fonts
		const [sans, mono] = await Promise.all([
			fonts.load('14px "Geist Variable"', 'Roster'),
			fonts.load('14px "Geist Mono Variable"', 'Roster'),
		])
		return [sans.length, mono.length]
	})).toEqual([1, 1])
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	const headers = { 'Connect-Protocol-Version': '1' }
	const other = await page.request.post(new URL('/roster.TenantService/Add', base).href, {
		data: { alias: 'holders-other' }, headers,
	})
	expect(other.ok(), await other.text()).toBe(true)
	const add = new URL('/roster.HolderService/Add', base).href
	// An earlier row in another tenant must stay out of every page and search.
	const outsider = await page.request.post(add, {
		data: { tenant: { alias: 'holders-other' }, alias: 'outside-holder', name: 'Scrollable person' }, headers,
	})
	expect(outsider.ok(), await outsider.text()).toBe(true)
	for (let i = 0; i < 45; i++) {
		const alias = `holder-scroll-${String(i).padStart(2, '0')}`
		const response = await page.request.post(add, {
			data: { tenant: { alias: 'contoso' }, alias, name: 'Scrollable person' }, headers,
		})
		expect(response.ok(), await response.text()).toBe(true)
	}

	const email = new URL('/roster.EmailService/Add', base).href
	for (const [tenant, alias, address] of [
		['contoso', 'holder-scroll-44', 'first@example.com'],
		['contoso', 'holder-scroll-00', 'later@example.com'],
		['contoso', 'holder-scroll-00', 'second@example.com'],
		['holders-other', 'outside-holder', 'outside@example.com'],
	]) {
		const response = await page.request.post(email, {
			data: { holder: { slug: { tenant: { alias: tenant }, alias } }, address }, headers,
		})
		expect(response.ok(), await response.text()).toBe(true)
	}
	const emailRequests: number[] = []
	page.on('request', (request) => {
		if (request.url().endsWith('/roster.EmailService/List')) {
			const body = request.postDataJSON() as { filters: unknown[] }
			emailRequests.push(body.filters.length)
		}
	})

	await page.goto(new URL('/tenants/@contoso/holders', base).href)
	await expect(page).toHaveURL(/\/tenant\/@contoso\/holder$/)
	const scroll = page.getByRole('region', { name: 'holders list' })
	const table = scroll.getByRole('table', { name: 'Holder list' })
	const rows = table.locator('tbody tr').filter({ has: page.getByRole('checkbox', { name: /^Select / }) })
	await expect(rows).toHaveCount(20)
	const columns = table.getByRole('columnheader')
	expect(await columns.allTextContents()).toEqual(['', 'Name', 'Email address', 'Created'])
	const widths = () => columns.evaluateAll((cells) => cells.map((cell) => cell.getBoundingClientRect().width))
	const available = await scroll.evaluate((el) => el.clientWidth)
	expect(await widths()).toEqual([44, 208, available - 44 - 208 - 184, 184])
	const gaps = await columns.evaluateAll((cells) =>
		cells.slice(1).map((cell, i) => cell.getBoundingClientRect().left - cells[i]!.getBoundingClientRect().right))
	expect(gaps).toEqual([0, 0, 0])
	const firstDataRow = rows.first()
	const created = firstDataRow.locator('time')
	await expect(created).toHaveAttribute('datetime', /^\d{4}-\d{2}-\d{2}T.*Z$/)
	await expect(created).toHaveAttribute('title', / UTC$/)
	await expect(created).not.toHaveText(/^\d{4}-\d{2}-\d{2}$/)
	const firstCell = firstDataRow.getByRole('cell').first()
	await expect(firstCell).toHaveCSS('padding-inline-start', '8px')
	await expect(firstCell).toHaveCSS('padding-inline-end', '4px')
	await expect(firstDataRow.getByRole('cell').last()).toHaveCSS('padding-inline-end', '8px')
	await expect(firstCell).toHaveCSS('padding-top', '2px')
	await expect(firstCell).toHaveCSS('padding-bottom', '2px')
	const cellBox = (await firstCell.boundingBox())!
	await page.mouse.move(cellBox.x + cellBox.width - 4, cellBox.y + cellBox.height / 2)
	await expect(firstDataRow.and(page.locator(':hover'))).toBeVisible()
	await expect(firstDataRow).not.toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
	await page.setViewportSize({ width: 390, height: 420 })
	expect(await widths()).toEqual([44, 208, 320, 184])
	await page.setViewportSize({ width: 1280, height: 420 })
	const box = (await scroll.boundingBox())!
	expect(box.y + box.height).toBe(420)
	const first = firstDataRow.getByRole('checkbox', { name: 'Select holder-scroll-44', exact: true })
	await expect(firstDataRow.getByText('first@example.com', { exact: true })).toBeVisible()
	await expect(rows.nth(19).getByRole('checkbox', { name: 'Select holder-scroll-25', exact: true })).toBeAttached()
	expect(emailRequests).toEqual([20])
	const topbar = page.locator('.console-topbar')
	const addHolder = topbar.getByRole('button', { name: 'Add holder', exact: true })
	const actions = topbar.getByRole('button', { name: 'Holder actions', exact: true })
	await expect(addHolder).toBeVisible()
	await expect(addHolder).toHaveText('')
	expect((await addHolder.boundingBox())!.x).toBeLessThan((await actions.boundingBox())!.x)
	await actions.click()
	await expect(page.getByRole('menuitem', { name: 'Open details' })).toBeDisabled()
	await expect(page.getByRole('menuitem', { name: 'Suspend' })).toBeDisabled()
	await expect(page.getByRole('menuitem', { name: 'Reinstate' })).toBeDisabled()
	await page.keyboard.press('Escape')
	await expect(actions).toHaveAttribute('aria-expanded', 'false')
	const secondHolder = table.getByRole('checkbox', { name: 'Select holder-scroll-43', exact: true })
	const thirdHolder = table.getByRole('checkbox', { name: 'Select holder-scroll-42', exact: true })
	const firstHolderBox = (await first.boundingBox())!
	const thirdHolderBox = (await thirdHolder.boundingBox())!
	await page.mouse.move(firstHolderBox.x + firstHolderBox.width / 2, firstHolderBox.y + firstHolderBox.height / 2)
	await page.mouse.down()
	await expect(first).toBeChecked()
	await page.mouse.move(thirdHolderBox.x + thirdHolderBox.width / 2, thirdHolderBox.y + thirdHolderBox.height / 2, { steps: 5 })
	await expect(secondHolder).toBeChecked()
	await expect(thirdHolder).toBeChecked()
	await page.mouse.up()
	await secondHolder.uncheck()
	await thirdHolder.uncheck()
	await expect(page).toHaveURL(/\/tenant\/@contoso\/holder$/)
	await actions.click()
	page.once('dialog', (dialog) => dialog.accept())
	await page.getByRole('menuitem', { name: 'Suspend' }).click()
	await expect(actions).toHaveAttribute('aria-expanded', 'false')
	await actions.click()
	await expect(page.getByRole('menuitem', { name: 'Suspend' })).toBeDisabled()
	await page.getByRole('menuitem', { name: 'Reinstate' }).click()
	await expect(actions).toHaveAttribute('aria-expanded', 'false')
	await actions.click()
	await expect(page.getByRole('menuitem', { name: 'Suspend' })).toBeEnabled()
	await page.keyboard.press('Escape')
	await scroll.press('End')
	await expect(rows).toHaveCount(40)
	await expect(rows.nth(20).getByRole('checkbox', { name: 'Select holder-scroll-24', exact: true })).toBeAttached()
	await expect(scroll.getByRole('link', { name: /\boutside-holder$/ })).toHaveCount(0)

	const search = page.getByRole('searchbox', { name: 'Search holders' })
	await search.fill('holder-scroll-00')
	const holder = scroll.getByRole('link', { name: 'Scrollable person holder-scroll-00', exact: true })
	await expect(holder).toBeVisible()
	const alias = holder.locator('small')
	await expect(alias).toHaveText('holder-scroll-00')
	await expect(alias).toHaveCSS('font-size', '11px')
	const nameBox = (await holder.getByText('Scrollable person', { exact: true }).boundingBox())!
	const aliasBox = (await alias.boundingBox())!
	expect(aliasBox.y).toBeGreaterThanOrEqual(nameBox.y + nameBox.height)
	await expect(rows).toHaveCount(1)
	await expect(rows.getByText('later@example.com', { exact: true })).toBeVisible()
	await expect(rows.getByText('+1', { exact: true })).toBeVisible()
	await expect(scroll.getByText('outside@example.com')).toHaveCount(0)
	expect(emailRequests.every((size) => size > 1 && size <= 20)).toBe(true)
	for (let i = 0; i < 18; i++) {
		const response = await page.request.post(email, {
			data: { holder: { slug: { tenant: { alias: 'contoso' }, alias: 'holder-scroll-00' } }, address: `extra-${i}@example.com` }, headers,
		})
		expect(response.ok(), await response.text()).toBe(true)
	}
	await holder.click()
	await expect(page).toHaveURL(/\/tenant\/@contoso\/holder\/holder-scroll-00$/)
	const identity = page.locator('.holder-profile-identity')
	const detailAlias = identity.locator('small')
	await expect(detailAlias).toHaveText('holder-scroll-00')
	await expect(identity.getByRole('heading', { name: 'Scrollable person' })).toBeVisible()
	await expect(topbar.getByRole('searchbox')).toHaveCount(0)
	const profile = page.locator('form.profile')
	const displayName = profile.getByRole('textbox', { name: 'display name' })
	await expect(displayName).toBeVisible()
	await expect(profile.locator('input[placeholder]')).toHaveCount(0)
	await expect(profile.getByRole('combobox', { name: 'Locale', exact: true })).toHaveText('Not set')
	const back = topbar.getByRole('button', { name: 'Back to holders', exact: true })
	await expect(back).toHaveText('')
	await expect(back.locator('svg')).toBeVisible()
	const contact = page.getByRole('group', { name: 'Profile and contact' })
	const access = page.getByRole('group', { name: 'Sign-in and access' })
	const emailSection = contact.getByRole('region', { name: 'Contacts' })
	const teamsSection = access.getByRole('region', { name: 'Teams', exact: true })
	await expect(access.locator('.keys + .holder-teams')).toBeVisible()
	const identityCards = emailSection.locator('.card-grid-card')
	const addAddress = emailSection.getByRole('button', { name: 'Add email' })
	const addIdentity = page.getByRole('dialog', { name: 'Add email' })
	const addressInput = addIdentity.getByRole('textbox', { name: 'Email address' })
	const addressViewport = emailSection.locator('[data-scroll-area="viewport"]')
	const expectIdentityGrid = async () => {
		const visibleRows = await addressViewport.evaluate(viewport => {
			const grid = viewport.querySelector('.card-grid')!
			const gap = parseFloat(getComputedStyle(grid).rowGap)
			return (viewport.clientHeight - 2 * gap) / grid.firstElementChild!.getBoundingClientRect().height
		})
		expect(visibleRows).toBeCloseTo(2.35, 1)
		expect(await addressViewport.evaluate(el => getComputedStyle(el.querySelector('.card-grid')!).gridTemplateColumns.split(' ').length)).toBe(3)
	}
	await expect(emailSection.getByRole('heading', { name: 'Contacts' })).toBeVisible()
	await expect(identityCards).toHaveCount(20)
	await expect(addAddress).toHaveText('')
	await expect(addAddress.locator('svg')).toBeVisible()
	await expect(emailSection.getByRole('scrollbar', { name: 'Scroll contacts' })).toBeAttached()
	await expectIdentityGrid()
	await identityCards.first().click()
	const identityDetails = page.getByRole('dialog', { name: 'Contact details' })
	await expect(identityDetails.getByText('Email', { exact: true })).toBeVisible()
	await identityDetails.getByRole('button', { name: 'Close', exact: true }).click()
	await expect(identityDetails).toHaveCount(0)
	const keys = access.locator('section.keys')
	const keysTable = keys.getByRole('table', { name: 'API keys' })
	const addKey = keys.getByRole('button', { name: 'Add API key' })
	const keyActions = keys.getByRole('button', { name: 'API key actions' })
	await expect(keys.getByRole('heading', { name: 'keys' })).toBeVisible()
	await expect(keysTable.getByRole('columnheader')).toHaveText(['', 'name', 'methods', 'used'])
	await expect(keysTable.getByRole('columnheader', { name: 'name', exact: true })).toHaveCSS('width', '100px')
	await expect(keysTable.getByText('No API keys')).toBeVisible()
	await expect(keys.locator('form')).toHaveCount(0)
	await expect(addKey).toHaveText('')
	await expect(addKey.locator('svg')).toBeVisible()
	const profileSection = contact.locator('section.profile')
	await expect(profileSection.getByRole('heading', { name: 'profile', exact: true })).toHaveCount(0)
	const photo = profileSection.getByRole('button', { name: 'Manage profile images' })
	await expect(photo).toHaveCSS('border-radius', '50%')
	await expect(photo).toHaveCSS('width', '48px')
	await expect(photo).toHaveCSS('height', '48px')
	await expect(photo).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
	await expect(photo.locator('svg.identicon path')).toBeVisible()
	await expect(photo.locator('img')).toHaveCount(0)
	await expect(profileSection).toHaveCSS('border-top-right-radius', '2px')
	await photo.scrollIntoViewIfNeeded()
	const photoBox = (await photo.boundingBox())!
	const identityBox = (await identity.boundingBox())!
	expect(photoBox.y + photoBox.height / 2).toBeCloseTo(identityBox.y + identityBox.height / 2)
	const profileBox = (await profileSection.boundingBox())!
	const inputBox = (await displayName.boundingBox())!
	const employeeNoBox = (await profile.getByRole('textbox', { name: 'employee no' }).boundingBox())!
	const departmentBox = (await profile.getByRole('textbox', { name: 'department' }).boundingBox())!
	const titleBox = (await profile.getByRole('textbox', { name: 'title' }).boundingBox())!
	expect(inputBox.y).toBeCloseTo(employeeNoBox.y)
	expect(departmentBox.y).toBeCloseTo(titleBox.y)
	expect(inputBox.x - profileBox.x).toBeCloseTo(profileBox.x + profileBox.width - employeeNoBox.x - employeeNoBox.width)
	await photo.click()
	const images = page.getByRole('dialog', { name: 'Profile images' })
	const editor = page.getByRole('dialog', { name: 'Edit profile photo' })
	for (const [name, buffer, message] of [
		[`${'oversized-portrait-'.repeat(6)}.png`, Buffer.alloc(2 * 1024 * 1024 + 1), 'larger than 2 MiB'],
		['invalid.png', Buffer.from('not an image'), 'not an image'],
	] as const) {
		const chooser = page.waitForEvent('filechooser')
		await images.getByRole('button', { name: 'Upload profile photo' }).click()
		await (await chooser).setFiles({ name, mimeType: 'image/png', buffer })
		const alert = page.getByRole('alert').filter({ hasText: message })
		await expect(alert).toBeVisible()
		expect(await profileSection.boundingBox()).toEqual(profileBox)
		expect(await identity.boundingBox()).toEqual(identityBox)
		expect(await displayName.boundingBox()).toEqual(inputBox)
		await editor.getByRole('button', { name: 'Cancel' }).click()
		await expect(alert).toHaveCount(0)
	}
	// And one that is a picture: kept in roster's file store, and drawn from
	// the route on this listener, `HolderService/Portrait` over HTTP, at the
	// digest the row holds -- which is why the browser may keep it for good.
	{
		const pixel = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==', 'base64')
		const chooser = page.waitForEvent('filechooser')
		await images.getByRole('button', { name: 'Upload profile photo' }).click()
		await (await chooser).setFiles({ name: 'pixel.png', mimeType: 'image/png', buffer: pixel })
		await editor.getByRole('button', { name: 'Save' }).click()
		const img = photo.locator('img')
		await expect(img).toHaveAttribute('src', /\/portraits\/[0-9a-f-]{36}\/small\?v=sha256%3A[0-9a-f]{64}$/)
		await expect.poll(() => drawn(img)).toBeGreaterThan(0)
		const res = await page.request.get(new URL((await img.getAttribute('src'))!, page.url()).href)
		expect(res.status()).toBe(200)
		expect(res.headers()['content-type']).toBe('image/webp')
		expect(res.headers()['cache-control']).toBe('private, max-age=31536000, immutable')
		expect(res.headers()['x-content-type-options']).toBe('nosniff')
		await images.getByRole('button', { name: 'Erase profile photo' }).click()
		await expect(img).toHaveCount(0)
	}
	await images.getByRole('button', { name: 'Close' }).click()
	await expect(photo).toBeFocused()
	const changes = profileSection.getByRole('group', { name: 'Profile changes' })
	const cancel = changes.getByRole('button', { name: 'Cancel' })
	const save = changes.getByRole('button', { name: 'Save' })
	await expect(cancel).toBeDisabled()
	await expect(save).toBeDisabled()
	await expect(cancel).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
	await expect(save).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
	const changesBox = (await changes.boundingBox())!
	expect(changesBox.x + changesBox.width).toBeCloseTo(employeeNoBox.x + employeeNoBox.width)
	expect(changesBox.y).toBeGreaterThanOrEqual((await profile.boundingBox())!.y + (await profile.boundingBox())!.height)
	const beforeEdit = await displayName.inputValue()
	await displayName.fill('Unsaved person')
	await expect(save).toBeEnabled()
	await save.hover()
	await expect(save).not.toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
	await cancel.click()
	await expect(displayName).toHaveValue(beforeEdit)
	await expect(cancel).toBeDisabled()
	await expect(save).toBeDisabled()
	await expect(profile.getByRole('textbox', { name: 'picture url' })).toHaveCount(0)
	await displayName.fill('Unsaved person')
	await save.scrollIntoViewIfNeeded()
	const beforeFailedSave = await profileSection.boundingBox()
	const updateProfileUrl = '**/roster.HolderService/Update'
	await page.route(updateProfileUrl, (route) => route.fulfill({
		status: 400,
		json: { code: 'invalid_argument', message: 'Test refusal for profile update' },
	}))
	await save.click()
	await expect(page.getByRole('alert')).toContainText('Test refusal for profile update')
	expect(await profileSection.boundingBox()).toEqual(beforeFailedSave)
	await cancel.click()
	await expect(page.getByRole('alert')).toHaveCount(0)
	await page.unroute(updateProfileUrl)
	await displayName.fill('Edited person')
	await save.click()
	await expect(identity.getByRole('heading', { name: 'Edited person' })).toBeVisible()
	await expect(save).toBeDisabled()
	await expect(profileSection.getByText('saved', { exact: true })).toHaveCount(0)
	expect((await profileSection.boundingBox())!.height).toBeCloseTo(profileBox.height)
	const contactBox = (await contact.boundingBox())!
	const accessBox = (await access.boundingBox())!
	expect(accessBox.x - contactBox.x - contactBox.width).toBeCloseTo(4)
	expect(accessBox.y).toBe(contactBox.y)
	const teamsBox = (await teamsSection.boundingBox())!
	expect(teamsBox.y + teamsBox.height).toBeCloseTo(contactBox.y + contactBox.height)
	const detailViewport = page.locator('.holder-detail-viewport')
	const detailLayout = page.locator('.holder-detail-scroll').locator('..')
	const layoutBox = (await detailLayout.boundingBox())!
	expect(accessBox.x + accessBox.width).toBeCloseTo(layoutBox.x + layoutBox.width)
	const barTop = (await topbar.boundingBox())!.y
	await page.getByRole('scrollbar', { name: 'Scroll holder details' }).press('End')
	await expect.poll(() => detailViewport.evaluate((area) => area.scrollTop)).toBeGreaterThan(0)
	expect((await topbar.boundingBox())!.y).toBe(barTop)
	expect(await detailViewport.evaluate((area) => {
		const screen = area.ownerDocument.documentElement
		return screen.scrollHeight - screen.clientHeight
	})).toBe(0)
	await page.setViewportSize({ width: 390, height: 700 })
	const mobileContact = (await contact.boundingBox())!
	const mobileAccess = (await access.boundingBox())!
	expect(mobileAccess.x).toBe(mobileContact.x)
	expect(mobileAccess.y).toBeGreaterThan(mobileContact.y + mobileContact.height)
	await expectIdentityGrid()
	await page.setViewportSize({ width: 1280, height: 420 })

	const controls = access.getByRole('group', { name: 'Holder controls' })
	const addTotp = controls.getByRole('button', { name: 'Add TOTP' })
	const totpDialog = page.getByRole('dialog', { name: 'Add TOTP' })
	const passwordCard = access.getByRole('region', { name: 'Sign-In Methods' }).getByRole('button').first()
	const passwordDialog = page.getByRole('dialog', { name: 'Password', exact: true })
	const setPassword = passwordDialog.getByRole('button', { name: 'Set', exact: true })
	await expect(access.getByRole('heading', { name: 'Account actions' })).toHaveCount(0)
	await expect(passwordCard).toHaveAccessibleName('PW Not set')

	for (const { trigger, modal, rpc, prepare } of [
		{ trigger: passwordCard, modal: passwordDialog, rpc: 'CredentialService/Issue', prepare: () => setPassword.click() },
		{ trigger: addTotp, modal: totpDialog, rpc: 'CredentialService/Enrol', prepare: () => expect(totpDialog.getByRole('textbox', { name: 'Authenticator name' })).toBeVisible() },
	]) {
		await trigger.click()
		await prepare()
		await page.route(`**/roster.${rpc}`, (route) => route.fulfill({
			status: 400,
			json: { code: 'invalid_argument', message: `Test refusal for ${rpc}` },
		}), { times: 1 })
		const beforeDialog = await modal.boundingBox()
		const beforeAccess = await access.boundingBox()
		await modal.getByRole('button', { name: 'Confirm' }).click()
		const refusal = page.getByRole('alert').filter({ hasText: `Test refusal for ${rpc}` })
		await expect(refusal).toBeVisible()
		expect(await modal.boundingBox()).toEqual(beforeDialog)
		expect(await access.boundingBox()).toEqual(beforeAccess)
		await page.keyboard.press('Escape')
		await expect(refusal).toHaveCount(0)
		await expect(modal).toBeVisible()
		await modal.getByRole('button', { name: 'Close', exact: true }).click()
		await expect(modal).toHaveCount(0)
		await expect(trigger).toBeFocused()
	}

	const signOut = controls.getByRole('button', { name: 'Sign out everywhere' })
	await page.route('**/roster.HolderService/Invalidate', (route) => route.fulfill({
		status: 400,
		json: { code: 'invalid_argument', message: 'Test refusal for HolderService/Invalidate' },
	}), { times: 1 })
	await signOut.scrollIntoViewIfNeeded()
	const beforeAccess = await access.boundingBox()
	await signOut.click()
	const signOutRefusal = page.getByRole('alert').filter({ hasText: 'Test refusal for HolderService/Invalidate' })
	await expect(signOutRefusal).toBeVisible()
	expect(await access.boundingBox()).toEqual(beforeAccess)
	await page.keyboard.press('Escape')
	await expect(signOutRefusal).toHaveCount(0)

	await addressViewport.scrollIntoViewIfNeeded()
	await addAddress.click()
	await addressInput.fill('retry@example.com')
	const confirmAddress = addIdentity.getByRole('button', { name: 'Confirm', exact: true })
	await page.route('**/roster.EmailService/Add', (route) => route.fulfill({
		status: 400,
		json: { code: 'invalid_argument', message: 'Test refusal for EmailService/Add' },
	}), { times: 1 })
	const beforeAddress = await emailSection.boundingBox()
	const beforeAddressDialog = await addIdentity.boundingBox()
	await confirmAddress.click()
	const addressRefusal = page.getByRole('alert').filter({ hasText: 'Test refusal for EmailService/Add' })
	await expect(addressRefusal).toBeVisible()
	expect(await addIdentity.boundingBox()).toEqual(beforeAddressDialog)
	expect(await emailSection.boundingBox()).toEqual(beforeAddress)
	await page.keyboard.press('Escape')
	await expect(addressRefusal).toHaveCount(0)
	await expect(addIdentity).toBeVisible()

	const detailScrollTop = await detailViewport.evaluate((area) => area.scrollTop)
	await page.emulateMedia({ reducedMotion: 'no-preference' })
	const insertedAddress = emailSection.getByRole('button', { name: 'retry@example.com', exact: true })
	await Promise.all([
		expect.poll(() => insertedAddress.evaluateAll((cards) => cards.some((card) => {
			const animations = card.getAnimations() as { effect: { getKeyframes(): { transform?: string }[] } | null }[]
			return animations.some(({ effect }) => effect?.getKeyframes()[0]?.transform === 'translateY(12px)')
		})), { intervals: [16], timeout: 5000 }).toBe(true),
		confirmAddress.click(),
	])
	await expect(addIdentity).toHaveCount(0)
	await expect(identityCards).toHaveCount(21)
	await expect(insertedAddress).toBeInViewport()
	await expect.poll(() => addressViewport.evaluate((area) => area.scrollHeight - area.clientHeight - area.scrollTop)).toBeLessThan(1)
	expect((await emailSection.boundingBox())!.height).toBe(beforeAddress!.height)
	expect(await detailViewport.evaluate((area) => area.scrollTop)).toBe(detailScrollTop)
	await expectIdentityGrid()

	await page.route('**/roster.CredentialService/Issue', (route) => route.fulfill({
		json: { secret: 'test-only-issued-password' },
	}), { times: 1 })
	await passwordCard.scrollIntoViewIfNeeded()
	const beforeIssue = await controls.boundingBox()
	await passwordCard.click()
	await expect(passwordDialog.getByText('Not set', { exact: true })).toBeVisible()
	await setPassword.click()
	await passwordDialog.getByRole('button', { name: 'Confirm' }).click()
	const newPassword = passwordDialog.getByRole('textbox', { name: 'New password' })
	await expect(newPassword).toHaveValue('test-only-issued-password')
	expect(await controls.boundingBox()).toEqual(beforeIssue)
	const expectPasswordInsets = async () => {
		const insets = await newPassword.evaluate((field) => {
			const body = field.closest('.card-body')!.getBoundingClientRect()
			const result = field.closest('.login-method-secret')!
			const label = result.querySelector('label')!.getBoundingClientRect()
			const note = result.querySelector('.password-issue-note')!
			const text = field.ownerDocument.createRange()
			text.selectNodeContents(note)
			const input = field.getBoundingClientRect()
			return { left: input.left - body.left, right: body.right - input.right, label: label.left, note: text.getBoundingClientRect().left }
		})
		expect(insets.left).toBeCloseTo(insets.right)
		expect(insets.note).toBeCloseTo(insets.label)
	}
	await expectPasswordInsets()
	await page.setViewportSize({ width: 390, height: 185 })
	const passwordScrollbar = passwordDialog.getByRole('scrollbar', { name: 'Scroll password details' })
	await expect(passwordScrollbar).toBeAttached()
	await expectPasswordInsets()
	const passwordFrame = (await passwordDialog.locator('.floating-card').boundingBox())!
	const passwordHandle = (await passwordScrollbar.locator('[data-scroll-area="handle"]').boundingBox())!
	expect(passwordHandle.x).toBeGreaterThan(passwordFrame.x + passwordFrame.width)
	await page.setViewportSize({ width: 1280, height: 420 })
	await passwordDialog.getByRole('button', { name: 'Done' }).click()
	await expect(passwordDialog).toHaveCount(0)
	await expect(passwordCard).toBeFocused()

	const keyDialog = page.getByRole('dialog', { name: 'Add API key' })
	const keyName = keyDialog.getByRole('textbox', { name: 'key name' })
	const keyExpiry = keyDialog.getByRole('button', { name: /^expires:/ })
	const keyMethods = keyDialog.getByRole('textbox', { name: 'allowed methods' })
	const confirmKey = keyDialog.getByRole('button', { name: 'Confirm' })
	const expires = new Date().toISOString().slice(0, 10)
	const chooseExpiry = async () => {
		await keyExpiry.click()
		const calendar = keyDialog.getByRole('dialog', { name: 'Calendar for expires' })
		await calendar.locator(`[data-date="${expires}"]`).click()
		await expect(keyExpiry).toHaveText(expires)
	}
	const methods = ['/roster.HolderService/Get', '/roster.MeService/Get'] as const
	await addKey.click()
	await expect(keyName).toBeFocused()
	const closeKey = keyDialog.getByRole('button', { name: 'Close' })
	await expect(keyDialog.locator('.card-heading')).toHaveCSS('height', '24px')
	await expect(closeKey).toHaveCSS('height', '24px')
	await expect(closeKey).toHaveCSS('width', '40px')
	await expect(confirmKey).toBeDisabled()
	await keyName.fill('discarded')
	await chooseExpiry()
	const methodsArea = keyDialog.locator('.key-methods-scroll')
	await expect(keyMethods).toHaveCSS('resize', 'none')
	await expect(methodsArea).toHaveCSS('height', '120px')
	await keyMethods.fill(Array(15).fill(methods[0]).join('\n'))
	const methodsScrollbar = keyDialog.getByRole('scrollbar', { name: 'Scroll allowed methods' })
	await expect(methodsScrollbar).toBeAttached()
	await methodsScrollbar.press('End')
	await expect.poll(() => methodsArea.locator('[data-scroll-area="viewport"]').evaluate((viewport) => viewport.scrollTop)).toBeGreaterThan(0)
	await expect(methodsArea).toHaveCSS('height', '120px')
	await keyMethods.fill(methods[0])
	await confirmKey.hover()
	const nameBounds = (await keyName.boundingBox())!
	const expiryBounds = (await keyExpiry.boundingBox())!
	expect(expiryBounds.y).toBeCloseTo(nameBounds.y)
	expect(expiryBounds.x - nameBounds.x - nameBounds.width).toBeCloseTo(8)
	const inputSurface = await keyName.evaluate((input) => {
		const style = input.ownerDocument.defaultView!.getComputedStyle(input)
		return { background: style.backgroundColor, radius: style.borderRadius }
	})
	await expect(keyExpiry).toHaveCSS('background-color', inputSurface.background)
	await expect(keyExpiry).toHaveCSS('border-radius', inputSurface.radius)
	await expect(keyExpiry).toHaveCSS('border-top-width', '0px')
	await expect(keyExpiry).toHaveCSS('box-shadow', 'none')
	const keyBody = (await keyDialog.locator('.card-body').boundingBox())!
	expect(nameBounds.x - keyBody.x).toBeCloseTo(keyBody.x + keyBody.width - expiryBounds.x - expiryBounds.width)
	const keyNameLabel = (await keyDialog.locator('label').filter({ hasText: /^key name$/ }).boundingBox())!
	const keyExpiryLabel = (await keyDialog.locator('label').filter({ hasText: /^expires$/ }).boundingBox())!
	expect(keyExpiryLabel.x - expiryBounds.x).toBeCloseTo(keyNameLabel.x - nameBounds.x)
	await page.keyboard.press('Escape')
	await expect(addKey).toBeFocused()
	await addKey.click()
	await expect(keyName).toHaveValue('discarded')
	await expect(keyExpiry).toHaveText(expires)
	await expect(keyMethods).toHaveValue(methods[0])
	await page.mouse.click(2, 2)
	await expect(addKey).toBeFocused()
	await addKey.click()
	await expect(keyName).toHaveValue('discarded')
	await expect(keyExpiry).toHaveText(expires)
	await expect(keyMethods).toHaveValue(methods[0])
	await closeKey.click()
	await expect(addKey).toBeFocused()
	await addKey.click()
	await expect(keyName).toHaveValue('discarded')
	await expect(keyExpiry).toHaveText(expires)
	await expect(keyMethods).toHaveValue(methods[0])
	await keyDialog.getByRole('button', { name: 'Cancel' }).click()
	await expect(addKey).toBeFocused()
	await addKey.click()
	await expect(keyName).toHaveValue('')
	await expect(keyExpiry).toHaveText('never expires')
	await expect(keyMethods).toHaveValue('')
	const displayKeyName = 'Layout test key'
	await keyName.fill(displayKeyName)
	await keyMethods.fill('  \n\n  ')
	await expect(confirmKey).toBeDisabled()
	await keyMethods.fill(`  ${methods[0]}  \r\n\r\n  ${methods[1]}  \r\n`)
	await chooseExpiry()
	await page.route('**/roster.ApiKeyService/Issue', (route) => route.fulfill({
		status: 400,
		json: { code: 'invalid_argument', message: 'Test refusal for ApiKeyService/Issue' },
	}), { times: 1 })
	const confirmBackground = () => confirmKey.evaluate(async (button) => {
		const animations = button.getAnimations() as { finished: Promise<unknown> }[]
		await Promise.allSettled(animations.map((animation) => animation.finished))
		return button.ownerDocument.defaultView!.getComputedStyle(button).backgroundColor
	})
	await confirmKey.hover()
	const hoverBackground = await confirmBackground()
	expect(hoverBackground).not.toBe('rgba(0, 0, 0, 0)')
	const beforeKeyForm = await keyDialog.locator('form').boundingBox()
	const beforeConfirm = await confirmKey.boundingBox()
	await confirmKey.click()
	const keyError = keyDialog.getByRole('dialog', { name: 'Error', exact: true })
	await expect(keyError.getByRole('alert')).toContainText('Test refusal for ApiKeyService/Issue')
	await expect(keyError).toHaveCSS('width', '320px')
	await expect(keyError).toHaveCSS('backdrop-filter', 'blur(24px)')
	await expect(keyError).toHaveCSS('border-top-width', '1px')
	await expect(keyError).toHaveCSS('border-top-color', 'rgb(104, 43, 51)')
	expect(await keyDialog.locator('form').boundingBox()).toEqual(beforeKeyForm)
	expect(await confirmKey.boundingBox()).toEqual(beforeConfirm)
	await expect(keyName).toHaveValue(displayKeyName)
	await confirmKey.focus()
	await keyError.focus()
	await keyError.hover()
	await expect(keyError).toBeFocused()
	await expect(confirmKey).not.toBeFocused()
	expect(await confirmBackground()).toBe(hoverBackground)
	await expect(confirmKey).toHaveCSS('outline-style', 'none')
	await keyName.focus()
	await expect(keyError).toHaveCount(0)
	await expect(confirmKey).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
	const keyFrame = keyDialog.locator('.floating-card')
	const beforeKeyFrame = await keyFrame.boundingBox()
	const sameDialog = await keyDialog.elementHandle()
	const issueResponse = page.waitForResponse((response) => response.url().endsWith('/roster.ApiKeyService/Issue') && response.ok())
	await confirmKey.click()
	const keyToken = keyDialog.getByRole('textbox', { name: 'API key token' })
	await expect(keyToken).toHaveValue(/^(rt|rk)_/)
	await expect(keyToken).not.toBeEditable()
	await expect(keyToken).toHaveCSS('font-family', /Geist Mono/)
	expect(await sameDialog!.evaluate((dialog) => dialog.isConnected && dialog.hasAttribute('open'))).toBe(true)
	expect(await keyFrame.boundingBox()).toEqual(beforeKeyFrame)
	await expect(keyToken).toBeFocused()
	await page.keyboard.press('Tab')
	await page.keyboard.press('Shift+Tab')
	await expect(keyToken).toBeFocused()
	await expect(keyToken).toHaveCSS('outline-width', '2px')
	await expect.poll(() => keyToken.evaluate((input) => {
		const clip = input.closest('[data-sliding-pages]')!.getBoundingClientRect()
		const field = input.getBoundingClientRect()
		const style = input.ownerDocument.defaultView!.getComputedStyle(input)
		const ring = parseFloat(style.outlineWidth) + parseFloat(style.outlineOffset)
		return field.left - clip.left >= ring && clip.right - field.right >= ring
	})).toBe(true)
	const { key } = await (await issueResponse).json() as { key: { name: string; alias: string } }
	expect(key.name).toBe(displayKeyName)
	expect(key.alias).toMatch(/^[a-z][a-z0-9-]*$/)
	await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: new URL(base).origin })
	await keyToken.click()
	await expect(keyDialog.getByRole('status')).toHaveText('Copied')
	const token = await keyToken.inputValue()
	expect(await page.evaluate(async (expected) => {
		const { clipboard } = (globalThis as unknown as { navigator: { clipboard: { readText: () => Promise<string> } } }).navigator
		return await clipboard.readText() === expected
	}, token)).toBe(true)
	await keyDialog.getByRole('button', { name: 'Done' }).click()
	await expect(keyDialog).toHaveCount(0)
	await page.reload()
	const newKeyRow = keysTable.getByRole('row').filter({ hasText: displayKeyName })
	await expect(newKeyRow.getByRole('cell')).toHaveText([
		'', new RegExp(`^${displayKeyName}Expires `), `${methods[0]}+1`, 'Never',
	])
	await expect(newKeyRow.locator('time')).toHaveAttribute('datetime', `${expires}T23:59:59.999Z`)
	await newKeyRow.getByRole('checkbox', { name: `Select API key ${displayKeyName}` }).check()
	await expect(page.getByRole('dialog', { name: `API key ${displayKeyName}` })).toHaveCount(0)
	await keyActions.click()
	await expect(page.getByRole('menuitem', { name: 'Erase', exact: true })).toBeEnabled()
	await expect(page.getByRole('menuitem', { name: /^(Revoke|Erase)$/ }).locator('[data-menu-item-icon] svg')).toHaveCount(2)
	await page.getByRole('menuitem', { name: 'Revoke', exact: true }).click()
	await expect(newKeyRow.locator('.key-expiry')).toHaveText(/^Revoked /)
	await page.reload()
	await expect(newKeyRow.locator('.key-expiry')).toHaveText(/^Revoked /)
	await newKeyRow.getByRole('checkbox', { name: `Select API key ${displayKeyName}` }).check()
	await keyActions.click()
	await expect(page.getByRole('menuitem', { name: 'Revoke', exact: true })).toBeDisabled()
	await page.getByRole('menuitem', { name: 'Erase', exact: true }).click()
	await expect(newKeyRow).toHaveCount(0)
	await expect(keysTable.getByText('No API keys')).toBeVisible()

	await back.click()

	await search.fill('holder-scroll-00')
	await scroll.getByRole('checkbox', { name: 'Select holder-scroll-00', exact: true }).check()
	await actions.click()
	await page.getByRole('menuitem', { name: 'Open details' }).click()
	await expect(page).toHaveURL(/\/tenant\/@contoso\/holder\/holder-scroll-00$/)
	await expect(detailAlias).toHaveText('holder-scroll-00')
	await page.goBack()
	await expect(page).toHaveURL(/\/tenant\/@contoso\/holder\?q=holder-scroll-00$/)
	await expect(table).toBeVisible()
	await expect(search).toHaveValue('holder-scroll-00')
	await page.goForward()
	await expect(page).toHaveURL(/\/tenant\/@contoso\/holder\/holder-scroll-00$/)
	await expect(detailAlias).toHaveText('holder-scroll-00')
	await page.reload()
	await expect(identity.getByRole('heading', { name: 'Edited person' })).toBeVisible()
	await page.getByRole('button', { name: 'Back to holders', exact: true }).click()
	await expect(table).toBeVisible()

	await page.emulateMedia({ reducedMotion: 'reduce' })
	await addHolder.click()
	const dialog = page.getByRole('dialog', { name: 'Add holder' })
	const close = dialog.getByRole('button', { name: 'Close', exact: true })
	await expect(dialog.locator('.card-heading')).toHaveCSS('height', '24px')
	await expect(close).toHaveCSS('height', '24px')
	await expect(dialog.locator('[data-scroll-area="content"]')).toHaveCSS('padding', '24px 10px')
	const layout = await close.evaluate((button) => {
		function center(element: Pick<typeof button, 'getBoundingClientRect'>) {
			const bounds = element.getBoundingClientRect()
			const radius = parseFloat(getComputedStyle(element).borderTopRightRadius)
			return { x: bounds.right - radius, y: bounds.top + radius }
		}

		const card = button.closest('.floating-card')!
		const heading = button.closest('.card-heading')!
		const body = card.querySelector('.card-body')!
		const field = body.querySelector('input[name=name]')!.getBoundingClientRect()
		const bodyBounds = body.getBoundingClientRect()
		const border = parseFloat(getComputedStyle(card).borderTopWidth)
		return {
			outer: center(card),
			inner: center(button),
			headingGap: body.getBoundingClientRect().top - heading.getBoundingClientRect().bottom,
			closeInset: button.getBoundingClientRect().top - card.getBoundingClientRect().top - border,
			fieldLeft: field.left - bodyBounds.left,
			fieldRight: bodyBounds.right - field.right,
		}
	})
	expect(layout.inner.x).toBeCloseTo(layout.outer.x)
	expect(layout.inner.y).toBeCloseTo(layout.outer.y)
	expect(layout.headingGap).toBe(4)
	expect(layout.headingGap).toBeCloseTo(layout.closeInset)
	expect(layout.fieldLeft).toBeCloseTo(layout.fieldRight)
	const form = dialog.locator('form')
	const aliasInput = form.locator('input[name=alias]')
	const nameInput = form.getByRole('textbox', { name: 'name', exact: true })
	const confirm = dialog.locator('.card-footer').getByRole('button', { name: 'Confirm', exact: true })
	await expect(form.locator('input[placeholder]')).toHaveCount(0)
	await expect(form.getByRole('textbox').first()).toHaveAttribute('name', 'name')
	await expect(nameInput).toBeFocused()

	await page.setViewportSize({ width: 390, height: 185 })
	const scrollbar = dialog.getByRole('scrollbar', { name: 'Scroll holder form' })
	await scrollbar.hover()
	const card = (await dialog.locator('.floating-card').boundingBox())!
	const handle = (await scrollbar.locator('[data-scroll-area="handle"]').boundingBox())!
	expect(handle.x).toBeGreaterThan(card.x + card.width)
	const viewport = dialog.locator('[data-scroll-area="viewport"]')
	expect(await viewport.evaluate((node) => Math.round(node.getBoundingClientRect().width) - node.clientWidth)).toBe(0)
	await scrollbar.press('End')
	await expect.poll(() => viewport.evaluate((node) => node.scrollTop)).toBeGreaterThan(0)
	await page.setViewportSize({ width: 1280, height: 420 })
	await expect(scrollbar).toHaveCount(0)

	await expect(confirm).toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
	await confirm.hover()
	await expect(confirm).not.toHaveCSS('background-color', 'rgba(0, 0, 0, 0)')
	await aliasInput.fill('holder-from-topbar')
	await page.emulateMedia({ reducedMotion: 'no-preference' })
	await scroll.evaluate((area) => { area.scrollTop = 200 })
	expect(await scroll.evaluate((area) => area.scrollTop)).toBeGreaterThan(0)
	await Promise.all([
		expect.poll(() => table.locator('tbody').evaluate((body) => {
			const animations = body.getAnimations() as { effect: { getKeyframes(): { transform?: string }[] } | null }[]
			return animations.some(({ effect }) => effect?.getKeyframes()[0]?.transform?.startsWith('translateY(-'))
		}), { intervals: [16], timeout: 5000 }).toBe(true),
		confirm.click(),
	])
	await expect(dialog).toHaveCount(0)
	const unnamed = rows.first().getByRole('link', { name: 'holder-from-topbar', exact: true })
	await expect(unnamed.getByText('—', { exact: true })).toBeVisible()
	await expect(unnamed.locator('small')).toHaveText('holder-from-topbar')
	await expect(unnamed).toBeInViewport()
	expect(await scroll.evaluate((area) => area.scrollTop)).toBe(0)

	await page.emulateMedia({ reducedMotion: 'reduce' })
	await addHolder.click()
	await expect(aliasInput).toHaveValue('')
	await nameInput.fill('Holder with generated alias')
	await confirm.click()
	await expect(dialog).toHaveCount(0)
	const generated = rows.first().filter({ hasText: 'Holder with generated alias' })
	await expect(generated.getByRole('link').locator('small')).toHaveText(/^[a-z][a-z0-9-]*$/)
	expect(await generated.evaluate((row) => row.getAnimations().length)).toBe(0)
	await page.reload()
	await expect(generated).toBeVisible()

	await page.route('**/roster.HolderService/SignsIn', (route) => route.fulfill({
		json: { credentials: [
			{ kind: 'totp', name: 'Work authenticator' },
			{ kind: 'totp', name: 'Backup authenticator' },
			{ kind: 'webauthn', name: 'Work key' },
			{ kind: 'webauthn', name: 'Backup key' },
			{ kind: 'webauthn', name: 'Home key' },
			{ kind: 'webauthn', name: 'Laptop key' },
			{ kind: 'webauthn', name: 'Phone key' },
			{ kind: 'webauthn', name: 'Travel key' },
			{ kind: 'password' },
		], keys: Array.from({ length: 30 }, (_, index) => ({ id: Buffer.alloc(16, index + 1).toString('base64'), alias: `key-${index + 1}` })) },
	}), { times: 1 })
	await page.goto(new URL('/tenants/@contoso/holders/holder-scroll-44?from=bookmark#profile', base).href)
	await expect(page).toHaveURL(/\/tenant\/@contoso\/holder\/holder-scroll-44\?from=bookmark#profile$/)
	await expect(detailAlias).toHaveText('holder-scroll-44')
	const signInMethods = page.getByRole('region', { name: 'Sign-In Methods' })
	const methodsViewport = signInMethods.locator('[data-scroll-area="viewport"]')
	const signInScrollbar = signInMethods.getByRole('scrollbar', { name: 'Scroll sign-in methods' })
	const methodCells = signInMethods.getByRole('button')
	const emptyCells = signInMethods.locator('.sign-in-method-empty')
	await expect(methodCells).toHaveCount(9)
	await expect(methodCells.first()).toHaveAccessibleName('PW Last changed Never')
	await expect(emptyCells).toHaveCount(3)
	await expect(emptyCells.first()).toHaveCSS('border-radius', '2px')
	const [emptyShade, cardShade] = await signInMethods.evaluate((element) => {
		const view = element.ownerDocument.defaultView!
		const canvas = element.ownerDocument.createElement('canvas').getContext('2d')!
		return ['.sign-in-method-empty', '.sign-in-method-card'].map((selector) => {
			canvas.fillStyle = view.getComputedStyle(element.querySelector(selector)!).backgroundColor
			canvas.fillRect(0, 0, 1, 1)
			return canvas.getImageData(0, 0, 1, 1).data[0]!
		})
	})
	expect(emptyShade).toBeLessThan(cardShade!)
	const firstMethod = (await methodCells.first().boundingBox())!
	const secondMethod = (await methodCells.nth(1).boundingBox())!
	const fourthMethod = (await methodCells.nth(3).boundingBox())!
	const fifthMethod = (await methodCells.nth(4).boundingBox())!
	const ninthMethod = (await methodCells.nth(8).boundingBox())!
	const lastEmptyCell = (await emptyCells.last().boundingBox())!
	const methodsBounds = (await methodsViewport.boundingBox())!
	expect(fourthMethod.y).toBeCloseTo(firstMethod.y)
	expect(fourthMethod.x + fourthMethod.width).toBeCloseTo(methodsBounds.x + methodsBounds.width)
	expect(secondMethod.x - (firstMethod.x + firstMethod.width)).toBeCloseTo(4)
	expect(fifthMethod.y - (firstMethod.y + firstMethod.height)).toBeCloseTo(4)
	expect((methodsBounds.y + methodsBounds.height - fifthMethod.y) / fifthMethod.height).toBeCloseTo(0.2)
	expect(ninthMethod.y - (fifthMethod.y + fifthMethod.height)).toBeCloseTo(4)
	expect(lastEmptyCell.y).toBeCloseTo(ninthMethod.y)
	expect(lastEmptyCell.x + lastEmptyCell.width).toBeCloseTo(methodsBounds.x + methodsBounds.width)
	const detailColumns = detailLayout.locator('.holder-detail-columns')
	expect((await detailColumns.boundingBox())!.width).toBeCloseTo((await detailLayout.boundingBox())!.width)
	await page.mouse.move(0, 0)
	const signInHandle = signInScrollbar.locator('[data-scroll-area="handle"]')
	await expect(signInHandle).toHaveCSS('opacity', '0')
	await methodCells.first().hover()
	await expect(signInHandle).toHaveCSS('opacity', '0.7')
	expect((await signInHandle.boundingBox())!.x).toBeGreaterThan(methodsBounds.x + methodsBounds.width)
	await expect.poll(() => signInHandle.evaluate((element) => {
		const { x, y, width, height } = element.getBoundingClientRect()
		return element.ownerDocument.elementFromPoint(x + width / 2, y + height / 2) === element
	})).toBe(true)
	await page.mouse.move(0, 0)
	await expect(signInHandle).toHaveCSS('opacity', '0')
	await signInScrollbar.focus()
	await signInScrollbar.press('End')
	await expect.poll(() => methodsViewport.evaluate((element) => element.scrollTop)).toBeGreaterThan(0)
	expect((await methodsViewport.boundingBox())!.y).toBeCloseTo(methodsBounds.y)
	const keysViewport = keys.locator('.keys-table-viewport')
	const keyScrollbar = keys.getByRole('scrollbar', { name: 'Scroll API keys', exact: true })
	const populatedTeamsBox = (await teamsSection.boundingBox())!
	const populatedContactBox = (await contact.boundingBox())!
	expect(populatedTeamsBox.y + populatedTeamsBox.height).toBeCloseTo(populatedContactBox.y + populatedContactBox.height)
	await expect(keyScrollbar).toHaveCount(1)
	await expect(keysTable.getByRole('checkbox', { name: 'Select all API keys' })).toBeEnabled()
	const firstKey = keysTable.getByRole('checkbox', { name: 'Select API key key-1', exact: true })
	const thirdKey = keysTable.getByRole('checkbox', { name: 'Select API key key-3', exact: true })
	await thirdKey.evaluate((checkbox) => checkbox.scrollIntoView({ block: 'center', inline: 'nearest' }))
	await expect(firstKey).toBeInViewport({ ratio: 1 })
	await expect(thirdKey).toBeInViewport({ ratio: 1 })
	const firstCheck = (await firstKey.boundingBox())!
	const thirdCheck = (await thirdKey.boundingBox())!
	await page.mouse.move(firstCheck.x + firstCheck.width / 2, firstCheck.y + firstCheck.height / 2)
	await page.mouse.down()
	await expect(firstKey).toBeChecked()
	await page.mouse.move(thirdCheck.x + thirdCheck.width / 2, thirdCheck.y + thirdCheck.height / 2, { steps: 5 })
	await expect(thirdKey).toBeChecked()
	await expect(keysTable.getByRole('checkbox', { name: 'Select API key key-2', exact: true })).toBeChecked()
	await page.mouse.up()
	await keyScrollbar.press('End')
	await expect.poll(() => keysViewport.evaluate((element) => element.scrollTop)).toBeGreaterThan(0)
	await expect(keysTable.getByRole('row').last()).toContainText('key-30')
})

test('holder status follows the access period and a suspension takes precedence', async ({ page }) => {
	const start = Math.floor(Date.now() / 1000) * 1000 + 120_000
	const end = start + 60_000
	await page.clock.install()
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	// The first browser tick inside this period is one millisecond after
	// the whole second. Keep the tooltip open across both boundaries.
	const added = await page.request.post(new URL('/roster.HolderService/Add', base).href, {
		headers: { 'Connect-Protocol-Version': '1' },
		data: {
			tenant: { alias: 'contoso' }, alias: 'window-person',
			dateStarted: new Date(start).toISOString().replace('.000Z', '.000123Z'),
			dateExpired: new Date(end).toISOString(),
		},
	})
	expect(added.ok(), await added.text()).toBe(true)
	await page.goto(new URL('/tenant/@contoso/holder/window-person', base).href)
	const account = page.getByRole('region', { name: 'Account status' })
	const enable = account.getByRole('button', { name: 'Enable' })
	const suspend = account.getByRole('button', { name: 'Suspend' })
	const status = page.getByRole('tooltip')
	// The wrapper receives pointer events while Enable is disabled.
	await enable.locator('..').hover()
	await expect(status).toHaveText(/^Scheduled for .*\.000123 UTC$/)
	await page.clock.pauseAt(new Date(start))
	await expect(status).toHaveText(/^Scheduled for /)
	await page.clock.runFor(1)
	await expect(status).toHaveText(/^Active until /)
	await page.clock.fastForward(end - start - 2)
	await expect(status).toHaveText(/^Active until /)
	await page.clock.runFor(1)
	await expect(status).toHaveText(/^Expired at /)
	await page.clock.resume()

	await expect(enable).toBeDisabled()
	await suspend.click()
	await page.getByRole('dialog', { name: 'Suspend holder' }).getByRole('button', { name: 'Confirm' }).click()
	await expect(enable).toBeEnabled()
	await enable.hover()
	await expect(status).toHaveText(/^Suspended since /)
	await enable.click()
	await expect(enable).toBeDisabled()
	await expect(status).toHaveText(/^Expired at /)
})

// A profile is replaced whole, and the admin console sends back what it read with
// the fields it changed: a display name saved here keeps the time zone, the
// accounts and the links the person wrote, which this form drew and the next
// field added to a profile will not be.
test('a terminal somebody is signed in at is told from their other keys, and signing them out ends it on the page', async ({ page, browser }) => {
	test.setTimeout(60_000)
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	// Somebody of this test's own, and the keys as they make them themselves,
	// signed in: nobody says a key is a sign-in of somebody else's.
	const called = async (on: Page, origin: string, rpc: string, data: object) => {
		const answered = await on.request.post(new URL(rpc, origin).href, { headers: { 'Connect-Protocol-Version': '1' }, data })
		expect(answered.ok(), await answered.text()).toBe(true)
		return await answered.json() as Record<string, unknown>
	}
	const alias = 'terminal-person'
	const whose = { slug: { alias, tenant: { alias: 'contoso' } } }
	await called(page, base, '/roster.HolderService/Add', { tenant: { alias: 'contoso' }, alias })
	await called(page, base, '/roster.BindingService/Add', { role: { slug: { alias: 'everything', tenant: { alias: 'contoso' } } }, holder: whose })
	const { secret } = await called(page, base, '/roster.CredentialService/Issue', { holder: whose })
	const tenant = process.env['E2E_USER'] ?? 'http://localhost:18052/'
	const theirs = await (await browser.newContext()).newPage()
	await theirs.goto(tenant)
	await theirs.locator('input[name=alias]').fill(alias)
	await theirs.locator('input[name=password]').fill(secret as string)
	await theirs.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(theirs.locator('nav .who')).toHaveText(alias)
	const loft = { slug: { alias: 'loft', tenant: { alias: 'contoso' } } }
	for (const key of [
		{ alias: 'laptop', app: loft, signIn: true },
		{ alias: 'desk', methods: ['/roster.MeService/Get'], signIn: true },
		{ alias: 'script', app: loft },
	]) await called(theirs, tenant, '/roster.ApiKeyService/Issue', { holder: whose, name: key.alias, ...key })
	await theirs.context().close()

	await page.goto(new URL(`/tenant/@contoso/holder/${alias}`, base).href)
	const keys = page.getByRole('table', { name: 'API keys' })
	const row = (name: string) => keys.getByRole('row').filter({ has: page.getByRole('button', { name: `Open API key ${name}`, exact: true }) })
	const mark = 'a sign-in at a terminal'
	await expect(row('laptop')).toContainText(mark)
	await expect(row('desk')).toContainText(mark)
	await expect(row('script')).toBeVisible()
	await expect(row('script')).not.toContainText(mark)
	for (const name of ['laptop', 'desk', 'script']) await expect(row(name)).toContainText('Never expires')

	// What each may do, as the page it was approved on says it.
	for (const [name, words] of [
		['laptop', 'it names nothing: loft is told it is them, signed in there, and may let it do what they can'],
		['desk', 'signed in as them, and only for'],
		['script', 'nothing at loft: the key allows nothing there, and says who they are'],
	] as const) {
		await row(name).getByRole('button').click()
		const details = page.getByRole('dialog', { name: `API key ${name}`, exact: true })
		await expect(details.getByText(words)).toBeVisible()
		await expect(details.getByText('None', { exact: true })).toHaveCount(0)
		await details.getByRole('button', { name: 'Close', exact: true }).click()
		await expect(details).toHaveCount(0)
	}

	// On the page as it stands: nothing here loads it again.
	await page.evaluate("globalThis.stood = true")
	await page.getByRole('group', { name: 'Holder controls' }).getByRole('button', { name: 'Sign out everywhere' }).click()
	await expect(row('laptop')).toContainText('Ended')
	await expect(row('desk')).toContainText('Ended')
	await expect(row('script')).toContainText('Never expires')
	await expect(row('script')).not.toContainText('Ended')
	expect(await page.evaluate('globalThis.stood')).toBe(true)
})

test('profile tables preserve existing entries and save new entries with the profile draft', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	const headers = { 'Connect-Protocol-Version': '1' }
	const added = await page.request.post(new URL('/roster.HolderService/Add', base).href, {
		data: {
			tenant: { alias: 'contoso' }, alias: 'zoned-person', name: 'Zoned person',
			profile: {
				displayName: 'Zoned person', timeZone: 'Asia/Seoul',
				accounts: [{ service: 'GitHub', handle: 'zoned', url: 'https://github.com/zoned' }, { service: 'Matrix', handle: '@zoned:example.org' }],
				links: [{ name: 'Blog', url: 'https://zoned.example/blog' }],
			},
		},
		headers,
	})
	expect(added.ok(), await added.text()).toBe(true)

	let releaseDetails!: () => void
	const detailsPending = new Promise<void>((resolve) => { releaseDetails = resolve })
	await page.route('**/roster.HolderService/SignsIn', async (route) => {
		await detailsPending
		await route.continue()
	})
	const loading = page.getByRole('region', { name: 'Holder details' })
	const accountCards = page.getByRole('region', { name: 'Accounts elsewhere', exact: true })
	const linkCards = page.getByRole('region', { name: 'Links', exact: true })
	const loadingHeights = new Map<typeof accountCards, number>()
	try {
		await page.goto(new URL('/tenant/@contoso/holder/zoned-person', base).href)
		await expect(loading).toHaveAttribute('aria-busy', 'true')
		for (const section of [accountCards, linkCards]) {
			await expect(section.locator('.card-grid [data-skeleton="placeholder"]').first()).toBeVisible()
			loadingHeights.set(section, (await section.boundingBox())!.height)
		}
		await expect(loading.getByRole('button', { name: 'Add account', exact: true })).toBeDisabled()
		await expect(loading.getByRole('button', { name: 'Add link', exact: true })).toBeDisabled()
	} finally {
		releaseDetails()
	}
	await expect(loading).toHaveCount(0)
	const profile = page.locator('form.profile')
	const displayName = profile.getByRole('textbox', { name: 'display name' })
	await expect(displayName).toHaveValue('Zoned person')
	await expect(profile.getByRole('combobox', { name: 'Time zone', exact: true })).toHaveText(/Asia\/Seoul/)
	for (const section of [accountCards, linkCards]) {
		expect((await section.boundingBox())!.height).toBeCloseTo(loadingHeights.get(section)!)
		await expect(section.getByRole('heading')).toBeVisible()
		await expect(section.getByRole('table')).toHaveCount(0)
	}
	await expect(accountCards.getByRole('link')).toHaveCount(0)
	await expect(accountCards).not.toContainText('https://')
	await expect(linkCards.getByRole('button', { name: 'Edit link Blog', exact: true })).toBeVisible()
	await expect(accountCards.getByText('@zoned:example.org')).toBeVisible()
	const out = linkCards.getByRole('link', { name: 'https://zoned.example/blog' })
	await expect(out).toHaveAttribute('href', 'https://zoned.example/blog')
	await expect(out).toHaveAttribute('rel', 'noopener noreferrer nofollow')
	await expect(out).toHaveAttribute('target', '_blank')
	const about = page.getByRole('img', { name: 'About Accounts elsewhere' })
	const help = page.getByRole('tooltip').filter({ hasText: 'Unverified accounts' })
	await expect(help).toHaveCount(0)
	await about.hover()
	await expect(help).toContainText('grant no sign-in access')

	const save = page.getByRole('group', { name: 'Profile changes' }).getByRole('button', { name: 'Save' })
	await expect(save).toBeDisabled()
	const addAccount = page.getByRole('button', { name: 'Add account', exact: true })
	await addAccount.click()
	const account = page.getByRole('dialog', { name: 'Add account', includeHidden: true })
	await account.getByRole('button', { name: 'Custom' }).click()
	await expect(account.getByRole('textbox', { name: 'Service' })).toBeFocused()
	await account.getByRole('textbox', { name: 'Service' }).fill('Mastodon')
	await expect(account.getByRole('button', { name: 'Confirm' })).toBeDisabled()
	await account.getByRole('textbox', { name: 'Handle' }).fill('@zoned@social.example')
	await account.getByRole('button', { name: 'Confirm' }).click()
	await expect(account).toHaveCount(0)
	await expect(accountCards.getByText('@zoned@social.example')).toBeVisible()
	await expect(accountCards.locator('.card-grid-card')).toHaveCount(3)
	await expect(save).toBeEnabled()

	const addLink = page.getByRole('button', { name: 'Add link', exact: true })
	const link = page.getByRole('dialog', { name: 'Add link', includeHidden: true })
	await addLink.click()
	await link.getByRole('textbox', { name: 'Name' }).fill('Discarded')
	await link.getByRole('button', { name: 'Cancel' }).click()
	await expect(link).toHaveCount(0)
	await addLink.click()
	await expect(link.getByRole('textbox', { name: 'Name' })).toHaveValue('')
	await link.getByRole('textbox', { name: 'Name' }).fill('Portfolio')
	await link.getByRole('textbox', { name: 'URL' }).fill('https://zoned.example/work')
	await link.getByRole('button', { name: 'Confirm' }).click()
	await expect(link).toHaveCount(0)
	await linkCards.getByRole('button', { name: 'Edit link Portfolio' }).click()
	const edit = page.getByRole('dialog', { name: 'Edit link', includeHidden: true })
	await edit.getByRole('textbox', { name: 'Name' }).fill('Work samples')
	await edit.getByRole('button', { name: 'Confirm' }).click()
	await expect(edit).toHaveCount(0)
	await expect(linkCards.getByRole('button', { name: 'Edit link Work samples', exact: true })).toBeVisible()

	await displayName.fill('Zoned again')
	await expect(displayName).toHaveValue('Zoned again')
	await save.click()
	await expect(page.locator('.holder-profile-identity').getByRole('heading', { name: 'Zoned again' })).toBeVisible()

	const got = await page.request.post(new URL('/roster.HolderService/Get', base).href, {
		data: { ref: { slug: { tenant: { alias: 'contoso' }, alias: 'zoned-person' } } }, headers,
	})
	expect(got.ok(), await got.text()).toBe(true)
	const p = (await got.json() as { profile: Record<string, unknown> }).profile
	expect(p['displayName']).toBe('Zoned again')
	expect(p['timeZone']).toBe('Asia/Seoul')
	expect(p['links']).toEqual([
		{ name: 'Blog', url: 'https://zoned.example/blog' },
		{ name: 'Work samples', url: 'https://zoned.example/work' },
	])
	// An empty address may come back said or unsaid; it is no address either way.
	const accounts = (p['accounts'] as Record<string, string>[]).map((v) => ({ ...v, url: v['url'] ?? '' }))
	expect(accounts).toEqual([
		{ service: 'GitHub', handle: 'zoned', url: 'https://github.com/zoned' },
		{ service: 'Matrix', handle: '@zoned:example.org', url: '' },
		{ service: 'Mastodon', handle: '@zoned@social.example', url: '' },
	])
})

test.describe('holder regional preferences', () => {
	test.use({ locale: 'en-GB', timezoneId: 'Europe/London' })

	test('searches both fields, keeps recommendations beside the input, and saves typed values', async ({ page }) => {
		await page.goto(base)
		await page.locator('input[name=alias]').fill(operator)
		await page.locator('input[name=password]').fill(password)
		await page.getByRole('button', { name: 'sign in', exact: true }).click()
		await expect(page.locator('nav .who')).toHaveText(operator)

		const added = await page.request.post(new URL('/roster.HolderService/Add', base).href, {
			data: { tenant: { alias: 'contoso' }, alias: 'regional-person', profile: { locale: 'fr-FR', timeZone: 'Asia/Seoul' } },
			headers: { 'Connect-Protocol-Version': '1' },
		})
		expect(added.ok(), await added.text()).toBe(true)
		await page.goto(new URL('/tenant/@contoso/holder/regional-person', base).href)

		const profile = page.locator('form.profile')
		const locale = profile.getByRole('combobox', { name: 'Locale', exact: true })
		const zone = profile.getByRole('combobox', { name: 'Time zone', exact: true })
		await expect(locale).toHaveText('🇫🇷fr-FR')
		await expect(zone).toHaveText('🇰🇷Asia/Seoul')
		expect((await locale.boundingBox())!.y).toBe((await zone.boundingBox())!.y)

		const detailViewport = page.locator('.holder-detail-viewport')
		const menu = page.getByRole('group', { name: 'Locale choices', exact: true })
		const pinned = menu.locator('[data-menu-fixed="header"]')
		const search = menu.getByRole('combobox', { name: 'Search Locale' })
		const results = menu.locator('.setting-options')
		const horizontalBounds = async (row: Locator) => {
			const button = (await row.boundingBox())!
			const content = (await row.locator('.button-content').boundingBox())!
			return [button.x, button.x + button.width, content.x, content.x + content.width]
		}
		const expectMatchingInsets = async (choices: Locator) => {
			const recommendation = choices.locator('[data-menu-fixed="header"]').getByRole('button').first()
			const option = choices.getByRole('option').first()
			await expect.poll(() => horizontalBounds(option)).toEqual(await horizontalBounds(recommendation))
		}
		await detailViewport.evaluate((area) => {
			const field = area.querySelector('[role="combobox"][aria-label="Locale"]')!
			area.scrollTop += field.getBoundingClientRect().top - area.getBoundingClientRect().top - 40
		})
		await locale.click()
		await expect(menu).not.toHaveClass(/\bopens-up\b/)
		await expect(results).toBeHidden()
		await expect(menu.getByRole('option')).toHaveCount(0)
		await expect(menu.getByText('No matches')).toBeHidden()
		expect((await search.boundingBox())!.y).toBeLessThan((await pinned.boundingBox())!.y)
		await expect(pinned.getByRole('button', { name: /en-GB.*Browser/ })).toBeVisible()
		await expect(pinned.getByRole('button', { name: /ko-KR.*From time zone/ })).toBeVisible()
		await search.fill('a')
		await expect(menu.getByRole('option').first()).toBeInViewport()
		expect((await pinned.boundingBox())!.y).toBeLessThan((await results.boundingBox())!.y)
		await expect(menu.getByRole('scrollbar')).toHaveCount(1)
		await expectMatchingInsets(menu)
		await search.fill('   ')
		await expect(results).toBeHidden()
		await search.press('Escape')
		await expect(menu).toHaveCount(0)

		await page.setViewportSize({ width: 1280, height: 520 })
		await detailViewport.evaluate((area) => { area.scrollTop = 0 })
		await locale.click()
		await expect(results).toBeHidden()
		await search.fill('a')
		await expect(menu).toHaveClass(/\bopens-up\b/)
		expect((await results.boundingBox())!.y).toBeLessThan((await pinned.boundingBox())!.y)
		expect((await pinned.boundingBox())!.y).toBeLessThan((await search.boundingBox())!.y)
		await search.fill('Japanese')
		await expect(pinned.getByRole('button', { name: /ko-KR/ })).toBeVisible()
		await expect(menu.getByRole('option', { name: /^ja-JP/ })).toBeVisible()
		await search.fill('ja-JP')
		await expect(menu.getByRole('scrollbar')).toHaveCount(0)
		await expectMatchingInsets(menu)
		await menu.getByRole('option', { name: /^ja-JP/ }).click()
		await expect(locale).toHaveText('🇯🇵ja-JP')

		await zone.click()
		const zones = page.getByRole('group', { name: 'Time zone choices', exact: true })
		const suggestedZones = zones.locator('[data-menu-fixed="header"]')
		const zoneSearch = zones.getByRole('combobox', { name: 'Search Time zone' })
		await expect(suggestedZones.getByRole('button', { name: /Europe\/London.*Browser/ })).toBeVisible()
		await expect(zones.locator('.setting-options')).toBeHidden()
		await zoneSearch.fill('Tokyo')
		await expect(zones.getByRole('option', { name: 'Asia/Tokyo', exact: true })).toBeVisible()
		await expectMatchingInsets(zones)
		await suggestedZones.getByRole('button', { name: /Asia\/Tokyo.*From locale/ }).click()
		await expect(zones).toHaveCount(0)
		await expect(zone).toBeFocused()
		await expect(zone).toHaveText('🇯🇵Asia/Tokyo')

		await locale.click()
		await expect(results).toBeHidden()
		await search.fill('en-GB-x-roster')
		await menu.getByRole('option', { name: 'Use “en-GB-x-roster”', exact: true }).click()
		await expect(locale).toHaveText('🇬🇧en-GB-x-roster')
		await zone.click()
		await expect(zones.locator('.setting-options')).toBeHidden()
		await zoneSearch.fill('Etc/GMT+9')
		await expect(zones.getByRole('option', { name: 'Use “Etc/GMT+9”', exact: true })).toBeVisible()
		await zoneSearch.press('Enter')
		await expect(zone).toHaveText('Etc/GMT+9')

		await page.getByRole('group', { name: 'Profile changes' }).getByRole('button', { name: 'Save' }).click()
		await expect(page.getByRole('group', { name: 'Profile changes' }).getByRole('button', { name: 'Save' })).toBeDisabled()
		await page.reload()
		await expect(locale).toHaveText('🇬🇧en-GB-x-roster')
		await expect(zone).toHaveText('Etc/GMT+9')
	})
})

test('group and team details transition below a fixed top bar and keep the list filter', async ({ page }) => {
	test.setTimeout(60_000)
	await page.emulateMedia({ reducedMotion: 'no-preference' })
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	const tenant = { alias: 'contoso' }
	const post = async (method: string, data: unknown) => {
		const response = await page.request.post(new URL(`/roster.${method}`, base).href, {
			data, headers: { 'Connect-Protocol-Version': '1' },
		})
		expect(response.ok(), await response.text()).toBe(true)
		return await response.json() as { id: string }
	}
	const group = await post('GroupService/Add', { tenant, alias: 'slide-group', name: 'Slide Group' })
	await post('TeamService/Add', { tenant, alias: 'slide-team', name: 'Slide Team' })
	const member = await post('HolderService/Add', { tenant, alias: 'slide-member', name: 'Slide Member' })
	await post('GroupMembershipService/Add', { group: { id: group.id }, holder: { id: member.id } })
	await post('HolderService/Add', { tenant, alias: 'slide-candidate', name: 'Slide Candidate' })
	await page.goto(new URL('/tenant/@contoso/group', base).href)

	const root = page.locator('html')
	await root.evaluate((element) => {
		element.addEventListener('animationstart', (event: unknown) => {
			const { animationName, pseudoElement } = event as { animationName: string; pseudoElement: string }
			if (animationName !== 'nox-page-enter') return
			const part = pseudoElement === '::view-transition-new(nox-page-console)' ? 'screen' : 'other'
			const direction = element.matches(':active-view-transition-type(nox-back)') ? 'back' : 'forward'
			element.setAttribute(`data-detail-slide-${part}`, direction)
		})
	})
	const expectSlide = async (direction: 'forward' | 'back') => {
		await expect(root).toHaveAttribute('data-detail-slide-screen', direction)
		await expect(root).not.toHaveAttribute('data-detail-slide-other')
	}
	const topbar = page.locator('.console-topbar')
	const groupSearch = topbar.getByRole('searchbox', { name: 'Search groups' })
	await groupSearch.fill('slide-group')
	const groupTable = page.getByRole('table', { name: 'Group list' })
	const groupLink = groupTable.getByRole('link', { name: 'Slide Group slide-group' })
	await expect(groupLink).toHaveAttribute('href', /\/tenant\/@contoso\/group\/[\da-f-]+$/)
	const tenantWide = groupTable.getByRole('cell', { name: 'Tenant-wide', exact: true })
	await expect(tenantWide).toBeVisible()
	await expect(tenantWide.getByRole('link')).toHaveCount(0)
	const measureTable = async () => {
		const gaps = await groupTable.evaluate((table) => {
			const viewport = table.parentElement!.getBoundingClientRect()
			const bounds = table.getBoundingClientRect()
			return { leftGap: bounds.left - viewport.left, rightGap: viewport.right - bounds.right }
		})
		const columns = await groupTable.getByRole('columnheader').evaluateAll((headers) =>
			headers.map((header) => ({ field: header.textContent, width: header.getBoundingClientRect().width })))
		return {
			...gaps,
			descriptionWidth: columns.find(({ field }) => field === 'Description')!.width,
			fixedWidths: columns.filter(({ field }) => field !== 'Description').map(({ width }) => width),
		}
	}
	const viewport = page.viewportSize()!
	const normal = await measureTable()
	await page.setViewportSize({ ...viewport, width: viewport.width + 240 })
	const wide = await measureTable()
	for (const { leftGap, rightGap } of [normal, wide]) {
		expect(leftGap).toBeCloseTo(0)
		expect(rightGap).toBeCloseTo(0)
	}
	expect(wide.fixedWidths).toEqual(normal.fixedWidths)
	expect(wide.descriptionWidth - normal.descriptionWidth).toBeCloseTo(240)
	await page.setViewportSize(viewport)
	const groupHref = (await groupLink.getAttribute('href'))!
	await groupLink.click()
	await expectSlide('forward')
	await expect(topbar.getByRole('heading', { name: 'Slide Group' })).toBeVisible()
	const members = page.getByRole('table', { name: 'Group member list' })
	await expect(members.getByRole('link', { name: 'Slide Member slide-member' })).toHaveAttribute('href', /\/holder\/slide-member$/)
	await expect(members.getByRole('columnheader', { name: 'Joined' })).toBeVisible()

	await topbar.getByRole('button', { name: 'Add member', exact: true }).click()
	const add = page.getByRole('dialog', { name: 'Add member' })
	await add.getByRole('combobox', { name: 'Holder', exact: true }).click()
	await page.getByRole('combobox', { name: 'Search Holder', exact: true }).fill('slide-candidate')
	await page.getByRole('option', { name: /Slide Candidate/ }).click()
	await add.getByRole('button', { name: 'Confirm' }).click()
	await expect(add).toHaveCount(0)
	const candidate = members.getByRole('link', { name: 'Slide Candidate slide-candidate' })
	await expect(candidate).toBeVisible()
	await members.getByRole('checkbox', { name: 'Select slide-candidate' }).check()
	await topbar.getByRole('button', { name: 'Group member actions' }).click()
	await page.getByRole('menuitem', { name: 'Erase' }).click()
	await page.getByRole('dialog', { name: 'Erase Slide Candidate' }).getByRole('button', { name: 'Erase' }).click()
	await expect(candidate).toHaveCount(0)

	await topbar.getByRole('button', { name: 'Back to groups' }).click()
	await expectSlide('back')
	await expect(groupSearch).toHaveValue('slide-group')
	await expect(groupLink).toBeVisible()

	await page.locator('nav').getByRole('button', { name: 'teams', exact: true }).click()
	const teamSearch = topbar.getByRole('searchbox', { name: 'Search teams' })
	await teamSearch.fill('slide-team')
	await page.getByRole('table', { name: 'Team list' }).getByRole('link', { name: 'Slide Team slide-team' }).click()
	await expectSlide('forward')
	await expect(topbar.getByRole('heading', { name: 'Slide Team' })).toBeVisible()
	await topbar.getByRole('button', { name: 'Back to teams' }).click()
	await expectSlide('back')
	await expect(teamSearch).toHaveValue('slide-team')

	await page.goto(new URL(groupHref, base).href)
	await expect(topbar.getByRole('heading', { name: 'Slide Group' })).toBeVisible()
	await expect(members.getByRole('link', { name: 'Slide Member slide-member' })).toBeVisible()
})

test('site resource names open their team, group and role details', async ({ page }) => {
	test.setTimeout(60_000)
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	const tenant = { alias: 'contoso' }
	const post = async (method: string, data: unknown) => {
		const response = await page.request.post(new URL(`/roster.${method}`, base).href, {
			data, headers: { 'Connect-Protocol-Version': '1' },
		})
		expect(response.ok(), await response.text()).toBe(true)
		return await response.json() as { id: string }
	}
	const site = await post('SiteService/Add', { tenant, alias: 'resource-links', name: 'Resource Links' })
	const scope = { tenant, site: { id: site.id } }
	await post('TeamService/Add', { ...scope, alias: 'linked-team', name: 'Linked Team' })
	const group = await post('GroupService/Add', { ...scope, alias: 'linked-group', name: 'Linked Group' })
	const role = await post('RoleService/Add', { ...scope, alias: 'linked-role', name: 'Linked Role', methods: ['/roster.HolderService/Get'] })
	await post('RoleService/Add', { ...scope, alias: 'unnamed-role', methods: ['/roster.HolderService/Get'] })
	const holder = await post('HolderService/Add', { tenant, alias: 'linked-holder', name: 'Linked Holder' })
	await post('HolderService/Add', { tenant, alias: 'binding-candidate', name: 'Binding Candidate' })
	await post('BindingService/Add', { role: { id: role.id }, site: scope.site, holder: { id: holder.id } })
	await post('BindingService/Add', { role: { id: role.id }, site: scope.site, group: { id: group.id } })
	const sitePage = new URL('/tenant/@contoso/site/resource-links', base)
	let releaseSite!: () => void
	const pendingSite = new Promise<void>(resolve => { releaseSite = resolve })
	await page.route('**/roster.SiteService/List', async route => {
		await pendingSite
		await route.continue()
	}, { times: 1 })
	const loading = page.locator('.site-detail-columns[aria-busy=true]')
	const tableOffsets = () => page.locator('.site-detail-columns .site-directory').evaluateAll(sections =>
		sections.map(section => section.querySelector('thead')!.getBoundingClientRect().top - section.getBoundingClientRect().top))
	let pendingOffsets: number[]
	try {
		await page.goto(sitePage.href)
		await expect(loading.getByRole('heading')).toHaveText(['Teams', 'Groups', 'Roles', 'Members'])
		await expect(loading.locator('table[aria-busy=true]')).toHaveCount(4)
		await expect(loading.locator('[data-skeleton="placeholder"]').first()).toBeVisible()
		await expect(loading.getByRole('button', { name: 'Add', exact: true }).first()).toBeDisabled()
		await expect(loading.locator('.site-teams th')).toHaveText(['', 'Team'])
		pendingOffsets = await tableOffsets()
	} finally {
		releaseSite()
	}
	await expect(loading).toHaveCount(0)
	await expect(page.locator('.site-directory table[aria-busy=false]')).toHaveCount(4)
	expect(await tableOffsets()).toEqual(pendingOffsets)
	await expect(page.getByRole('table', { name: 'Site teams' }).getByRole('columnheader')).toHaveText(['', 'Team'])

	const heading = page.locator('.console-topbar').getByRole('heading')
	for (const [table, name, resource] of [
		['Site teams', 'Linked Team', 'team'],
		['Site groups', 'Linked Group', 'group'],
		['Site roles', 'Linked Role', 'role'],
	] as const) {
		const alias = `linked-${resource}`
		const link = page.getByRole('table', { name: table, exact: true }).getByRole('link', { name: `${name} ${alias}`, exact: true })
		await expect(link.locator('small')).toHaveText(alias)
		await expect(link).toHaveAttribute('href', new RegExp(`/tenant/@contoso/${resource}/[\\da-f-]+$`))
		const target = new URL((await link.getAttribute('href'))!, base)
		await link.click()
		await expect(page).toHaveURL(target.href)
		await expect(heading).toHaveText(name)
		if (resource === 'role') {
			await page.reload()
			await expect(heading).toHaveText(name)
			const details = page.getByRole('group', { name: 'Role details', exact: true })
			const methods = details.getByRole('region', { name: 'Methods' })
			const bindings = details.getByRole('region', { name: 'Bindings' })
			await expect(details).toHaveAttribute('data-section-layout', 'group')
			await expect(details.locator(':scope > section[data-section-layout="section"]')).toHaveCount(2)
			const pageBackground = await page.locator('body').evaluate((body) => getComputedStyle(body).getPropertyValue('background-color'))
			await expect(page.locator('.role-detail-scroll')).toHaveCSS('background-color', pageBackground)
			await expect(methods).not.toHaveCSS('background-color', pageBackground)
			await expect(bindings).not.toHaveCSS('background-color', pageBackground)
			const methodTable = methods.getByRole('table', { name: 'Role methods' })
			await expect(methodTable.getByRole('columnheader')).toHaveText(['', 'Method'])
			const selectAllMethods = methodTable.getByRole('columnheader').first().getByRole('checkbox', { name: 'Select all listed methods' })
			await expect(selectAllMethods).toBeVisible()
			await expect(methodTable.getByRole('cell', { name: '/roster.HolderService/Get', exact: true })).toBeVisible()
			const bindingTable = bindings.getByRole('table', { name: 'Role bindings' })
			const holderEntity = bindingTable.getByRole('link', { name: 'Holder Linked Holder linked-holder', exact: true })
			const groupEntity = bindingTable.getByRole('link', { name: 'Group Linked Group linked-group', exact: true })
			await expect(holderEntity.getByRole('img', { name: 'Holder', exact: true })).toBeVisible()
			await expect(groupEntity.getByRole('img', { name: 'Group', exact: true })).toBeVisible()
			await holderEntity.click()
			await expect(page).toHaveURL(new URL('/tenant/@contoso/holder/linked-holder', base).href)
			await expect(page.getByRole('heading', { name: 'Linked Holder', exact: true })).toBeVisible()
			await page.goBack()
			await groupEntity.click()
			await expect(page).toHaveURL(/\/tenant\/@contoso\/group\/[\da-f-]+$/)
			await expect(heading).toHaveText('Linked Group')
			await page.goBack()
			await expect(bindingTable.getByRole('columnheader')).toHaveText(['', 'Entity', 'Scope'])
			const selectAllBindings = bindingTable.getByRole('columnheader').first().getByRole('checkbox', { name: 'Select all listed bindings' })
			await expect(selectAllBindings).toBeVisible()
			const addBinding = bindings.getByRole('button', { name: 'Add binding', exact: true })
			const addMethods = methods.getByRole('button', { name: 'Add methods', exact: true })
			const methodActions = methods.getByRole('button', { name: 'Method actions', exact: true })
			const bindingActions = bindings.getByRole('button', { name: 'Binding actions', exact: true })
			await expect(addBinding).toHaveText('')
			const addBox = (await addBinding.boundingBox())!
			const addMethodsBox = (await addMethods.boundingBox())!
			const methodActionsBox = (await methodActions.boundingBox())!
			const actionsBox = (await bindingActions.boundingBox())!
			expect(addBox.x + addBox.width).toBeLessThan(actionsBox.x)
			expect(actionsBox.width).toBeCloseTo(addBox.width)
			expect(addMethodsBox.y).toBeCloseTo(addBox.y)
			expect(addMethodsBox.height).toBeCloseTo(addBox.height)
			expect(addMethodsBox.width).toBeCloseTo(addBox.width)
			expect(addMethodsBox.x + addMethodsBox.width).toBeLessThan(methodActionsBox.x)
			expect(methodActionsBox.width).toBeCloseTo(addMethodsBox.width)
			const addedMethods = ['/roster.HolderService/List', '/roster.GroupService/List'] as const
			await addMethods.click()
			const methodDialog = page.getByRole('dialog', { name: 'Add methods', exact: true })
			await methodDialog.getByRole('textbox', { name: 'Methods', exact: true }).fill(addedMethods.join('\n'))
			await methodDialog.getByRole('button', { name: 'Confirm', exact: true }).click()
			await expect(methodDialog).toHaveCount(0)
			await expect(methodTable.getByRole('cell', { name: addedMethods[1], exact: true })).toBeVisible()
			await selectAllMethods.check()
			await expect(methodTable.getByRole('checkbox', { name: `Select ${addedMethods[0]}`, exact: true })).toBeChecked()
			await selectAllMethods.uncheck()
			for (const method of addedMethods) await methodTable.getByRole('checkbox', { name: `Select ${method}`, exact: true }).check()
			await expect(selectAllMethods).toBeChecked({ indeterminate: true })
			await methodActions.click()
			await page.getByRole('menuitem', { name: 'Erase', exact: true }).click()
			const removeMethods = page.getByRole('dialog', { name: 'Erase methods', exact: true })
			await removeMethods.getByRole('button', { name: 'Erase', exact: true }).click()
			await expect(removeMethods).toHaveCount(0)
			for (const method of addedMethods) await expect(methodTable.getByRole('cell', { name: method, exact: true })).toHaveCount(0)
			await expect(methodTable.getByRole('cell', { name: '/roster.HolderService/Get', exact: true })).toBeVisible()
			await bindingActions.click()
			await expect(page.getByRole('menuitem', { name: 'Erase', exact: true })).toBeDisabled()
			await page.keyboard.press('Escape')
			await addBinding.click()
			const add = page.getByRole('dialog', { name: 'Add binding', exact: true })
			await add.getByRole('combobox', { name: 'who', exact: true }).selectOption({ label: 'binding-candidate' })
			await add.getByRole('combobox', { name: 'site', exact: true }).selectOption({ label: 'in resource-links' })
			await add.getByRole('button', { name: 'Confirm', exact: true }).click()
			await expect(add).toHaveCount(0)
			const candidate = 'Holder Binding Candidate binding-candidate'
			await expect(bindingTable.getByRole('link', { name: candidate, exact: true })).toBeVisible()
			const checked = [candidate, 'Holder Linked Holder linked-holder']
			for (const entity of checked) {
				await bindingTable.getByRole('checkbox', { name: `Select binding for ${entity}`, exact: true }).check()
			}
			await expect(selectAllBindings).toBeChecked({ indeterminate: true })
			await bindingActions.click()
			await page.getByRole('menuitem', { name: 'Erase', exact: true }).click()
			const erase = page.getByRole('dialog', { name: 'Erase bindings', exact: true })
			await erase.getByRole('button', { name: 'Erase', exact: true }).click()
			await expect(erase).toHaveCount(0)
			for (const entity of checked) {
				await expect(bindingTable.getByRole('link', { name: entity, exact: true })).toHaveCount(0)
			}
			await expect(groupEntity).toBeVisible()
			await expect(selectAllBindings).not.toBeChecked()
			const viewport = page.locator('.role-detail-scroll > [data-scroll-area="viewport"]')
			const wideViewport = (await viewport.boundingBox())!
			const wideMethods = (await methods.boundingBox())!
			const wideBindings = (await bindings.boundingBox())!
			const tableBox = (await bindingTable.boundingBox())!
			const methodTableBox = (await methodTable.boundingBox())!
			expect(tableBox.x).toBeCloseTo(wideBindings.x)
			expect(tableBox.width).toBeCloseTo(wideBindings.width)
			expect(methodTableBox.x).toBeCloseTo(wideMethods.x)
			expect(methodTableBox.width).toBeCloseTo(wideMethods.width)
			expect(methodTableBox.y).toBeCloseTo(tableBox.y)
			expect(wideBindings.y).toBeCloseTo(wideMethods.y)
			expect(wideBindings.x + wideBindings.width).toBeLessThan(wideMethods.x)
			const topbarBox = (await page.locator('.console-topbar').boundingBox())!
			const topGap = wideMethods.y - (topbarBox.y + topbarBox.height)
			expect(topGap).toBeGreaterThan(0)
			expect(wideViewport.y + wideViewport.height - (wideBindings.y + wideBindings.height)).toBeCloseTo(topGap)
			expect(wideViewport.y + wideViewport.height - (wideMethods.y + wideMethods.height)).toBeCloseTo(topGap)
			const [outerRadius, innerRadius] = await details.evaluate((element) => {
				const style = getComputedStyle(element)
				return ['--ui-section-radius', '--ui-section-inner-radius'].map((property) => style.getPropertyValue(property).trim())
			})
			const radii = (section: Locator) => section.evaluate((element) => {
				const style = getComputedStyle(element)
				return ['top-left', 'top-right', 'bottom-right', 'bottom-left'].map((corner) => style.getPropertyValue(`border-${corner}-radius`))
			})
			expect(await radii(bindings)).toEqual([outerRadius, innerRadius, innerRadius, outerRadius])
			expect(await radii(methods)).toEqual([innerRadius, outerRadius, outerRadius, innerRadius])

			await page.setViewportSize({ width: 480, height: 800 })
			await expect.poll(async () => {
				const upper = (await methods.boundingBox())!
				const lower = (await bindings.boundingBox())!
				return upper.x === lower.x && upper.width === lower.width && upper.y + upper.height < lower.y
			}).toBe(true)
			const narrowViewport = (await viewport.boundingBox())!
			const narrowBindings = (await bindings.boundingBox())!
			expect(narrowViewport.y + narrowViewport.height - (narrowBindings.y + narrowBindings.height)).toBeCloseTo(topGap)
			expect(await radii(methods)).toEqual([outerRadius, outerRadius, innerRadius, innerRadius])
			expect(await radii(bindings)).toEqual([innerRadius, innerRadius, outerRadius, outerRadius])
			await page.setViewportSize({ width: 1280, height: 720 })
		}
		await page.goBack()
		await expect(page).toHaveURL(sitePage.href)
		await expect(heading).toHaveAccessibleName('Resource Links')
	}
	await page.locator('nav').getByRole('button', { name: 'groups', exact: true }).click()
	const groupRow = page.getByRole('table', { name: 'Group list' }).getByRole('row').filter({
		has: page.getByRole('link', { name: 'Linked Group linked-group', exact: true }),
	})
	const siteLink = groupRow.getByRole('link', { name: 'Site Resource Links resource-links', exact: true })
	await expect(siteLink.getByRole('img', { name: 'Site' })).toBeVisible()
	await siteLink.click()
	await expect(page).toHaveURL(sitePage.href)
	await expect(heading).toHaveText('Resource Links')
	await page.locator('nav').getByRole('button', { name: 'roles', exact: true }).click()
	const roles = page.getByRole('table', { name: 'Role list', exact: true })
	const unnamed = roles.getByRole('link', { name: 'unnamed-role', exact: true })
	await expect(unnamed.getByText('-', { exact: true })).toBeVisible()
	await expect(unnamed.locator('small')).toHaveText('unnamed-role')
	const roleLink = roles.getByRole('link', { name: 'Linked Role linked-role', exact: true })
	const roleSite = roles.getByRole('row').filter({ has: page.getByRole('link', { name: 'Linked Role linked-role', exact: true }) })
		.getByRole('link', { name: 'Site Resource Links resource-links', exact: true })
	await expect(roleSite.getByRole('img', { name: 'Site' })).toBeVisible()
	await expect(roles.getByRole('cell', { name: 'Tenant-wide', exact: true }).first().getByRole('link')).toHaveCount(0)
	expect(await roles.evaluate((table) => table.parentElement!.clientWidth - table.clientWidth)).toBe(0)
	await roleSite.click()
	await expect(page).toHaveURL(sitePage.href)
	await page.goBack()
	await roleLink.click()
	await expect(heading).toHaveText('Linked Role')
})

async function newDirectory(page: Page, alias: string) {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	const add = async (kind: string, data: unknown) => {
		const response = await page.request.post(new URL(`/roster.${kind}Service/Add`, base).href, {
			data, headers: { 'Connect-Protocol-Version': '1' },
		})
		expect(response.ok(), await response.text()).toBe(true)
		return await response.json() as { id: string }
	}
	const tenant = { alias }
	await add('Tenant', tenant)
	return (kind: string, data: object) => add(kind, { tenant, ...data })
}

test('binding choices follow both the group and site cursors and can retry a later page', async ({ page }) => {
	const add = await newDirectory(page, 'binding-pages')
	for (const name of ['first', 'last']) {
		const site = await add('Site', { alias: `${name}-site` })
		await add('Group', { alias: `${name}-group`, site: { id: site.id } })
	}
	await add('Role', { alias: 'binding-reader', methods: ['/roster.HolderService/Get'] })

	// Keep the real filters and cursors. With a single row per response a
	// larger first request alone cannot make either last choice available.
	let interrupted = false
	await page.route(/\/roster\.(Group|Site)Service\/List$/, async (route) => {
		const request = route.request()
		const body = request.postDataJSON() as { after?: string }
		if (!interrupted && body.after && request.url().endsWith('GroupService/List')) {
			interrupted = true
			await route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Interrupted page' } })
			return
		}
		await route.continue({ postData: JSON.stringify({ ...body, size: 1 }) })
	})
	await page.goto(new URL('/tenant/@binding-pages/role', base).href)
	await page.getByRole('link', { name: 'binding-reader', exact: true }).click()
	await page.getByRole('button', { name: 'Add binding', exact: true }).click()
	const form = page.getByRole('dialog', { name: 'Add binding', exact: true })
	const site = form.getByRole('combobox', { name: 'site', exact: true })
	await site.selectOption({ label: 'in last-site' })
	await form.getByRole('combobox', { name: 'Bind to' }).selectOption('group')
	const who = form.getByRole('combobox', { name: 'who', exact: true })
	const retry = form.getByRole('button', { name: 'Retry groups' })
	await expect(retry).toBeVisible()
	await expect(who.locator('option')).toHaveText(['which group', 'first-group'])
	await retry.click()
	await who.selectOption({ label: 'last-group' })
	await form.getByRole('button', { name: 'Confirm', exact: true }).click()
	await expect(form).toHaveCount(0)
	const row = page.getByRole('table', { name: 'Role bindings' }).getByRole('row').filter({ hasText: 'last-group' })
	await expect(row.getByRole('cell', { name: 'last-site', exact: true })).toBeVisible()
})

test('Back to a directory restores the site scope alongside the text search', async ({ page }) => {
	const add = await newDirectory(page, 'scope-return')
	const site = await add('Site', { alias: 'south' })
	const siteId = Buffer.from(site.id, 'base64').toString('hex').replace(/^(.{8})(.{4})(.{4})(.{4})(.{12})$/, '$1-$2-$3-$4-$5')
	for (const [kind, scope] of [['Team', 'tenant-wide'], ['Group', siteId], ['Role', siteId]] as const) {
		const resource = kind.toLowerCase()
		const fields = kind === 'Role' ? { methods: ['/roster.HolderService/Get'] } : {}
		await add(kind, { ...fields, alias: `${resource}-wide` })
		await add(kind, { ...fields, alias: `${resource}-local`, site: { id: site.id } })

		const url = new URL(`/tenant/@scope-return/${resource}?q=${resource}-&site=${scope}`, base)
		await page.goto(url.href)
		const list = page.getByRole('table', { name: `${kind} list`, exact: true })
		const wide = list.getByRole('link', { name: `${resource}-wide`, exact: true })
		const local = list.getByRole('link', { name: `${resource}-local`, exact: true })
		const [shown, hidden] = scope === 'tenant-wide' ? [wide, local] as const : [local, wide] as const
		await shown.click()
		await page.getByRole('button', { name: `Back to ${resource}s`, exact: true }).click()
		await expect(page).toHaveURL(url.href)
		await expect(shown).toBeVisible()
		await expect(hidden).toHaveCount(0)
	}
})

// A team's manager is an appointment beside the role, and not a role (#678):
// Make manager promotes the selected member and Make member stands them down,
// and neither touches the role they hold there or the day they joined. Then
// the role is taken away, and the row says no role.
test('a team member is made a manager and a member again, keeping their role, until it is taken away', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)

	const headers = { 'Connect-Protocol-Version': '1' }
	const post = async (method: string, data: unknown) => {
		const response = await page.request.post(new URL(method, base).href, { data, headers })
		expect(response.ok(), await response.text()).toBe(true)
		return await response.json() as { id: string }
	}
	const tenant = { alias: 'contoso' }
	const team = await post('/roster.TeamService/Add', { tenant, alias: 'managed', name: 'Managed' })
	const role = await post('/roster.RoleService/Add', { tenant, alias: 'managed-reader', name: 'Managed reader', methods: ['/roster.HolderService/Get'] })
	await post('/roster.HolderService/Add', { tenant, alias: 'managed-mira', name: 'Mira' })
	await post('/roster.TeamMembershipService/Add', {
		team: { id: team.id }, holder: { slug: { tenant, alias: 'managed-mira' } }, role: { id: role.id },
	})

	const hex = [...Buffer.from(team.id, 'base64')].map((b) => b.toString(16).padStart(2, '0')).join('')
	const id = `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
	await page.goto(new URL(`/tenant/@contoso/team/${id}`, base).href)

	const members = page.getByRole('table', { name: 'Team members' })
	const row = members.getByRole('row').filter({ has: page.getByRole('checkbox', { name: 'Select managed-mira', exact: true }) })
	const marker = row.getByRole('img', { name: 'Team manager' })
	await expect(row).toContainText('Managed reader')
	await expect(marker).toHaveCount(0)
	const joined = await row.locator('time').textContent()
	expect(joined).toBeTruthy()

	const actions = page.locator('.console-topbar').getByRole('button', { name: 'Team member actions', exact: true })
	await actions.click()
	await expect(page.getByRole('menuitem', { name: 'Make manager' })).toBeDisabled()
	await page.keyboard.press('Escape')

	await row.getByRole('checkbox', { name: 'Select managed-mira', exact: true }).check()
	await actions.click()
	await expect(page.getByRole('menuitem', { name: 'Make member' })).toBeDisabled()
	await page.getByRole('menuitem', { name: 'Make manager' }).click()
	const promote = page.getByRole('dialog', { name: 'Make team manager' })
	await expect(promote).toContainText('Their team role does not change.')
	await promote.getByRole('button', { name: 'Make manager', exact: true }).click()
	await expect(promote).toHaveCount(0)
	await expect(marker).toHaveCount(1)
	await expect(row).toContainText('Managed reader')
	await expect(row.locator('time')).toHaveText(joined!)

	await row.getByRole('checkbox', { name: 'Select managed-mira', exact: true }).check()
	await actions.click()
	await expect(page.getByRole('menuitem', { name: 'Make manager' })).toBeDisabled()
	await page.getByRole('menuitem', { name: 'Make member' }).click()
	const demote = page.getByRole('dialog', { name: 'Make team member' })
	await expect(demote).toContainText('keep their team role')
	await demote.getByRole('button', { name: 'Make member', exact: true }).click()
	await expect(demote).toHaveCount(0)
	await expect(marker).toHaveCount(0)
	await expect(row).toContainText('Managed reader')
	await expect(row.locator('time')).toHaveText(joined!)

	// And the role taken away is gone from the row, though the reply that
	// says so carries no role at all: the store writes what was asked.
	await row.getByRole('checkbox', { name: 'Select managed-mira', exact: true }).check()
	await actions.click()
	await page.getByRole('menuitem', { name: 'Change Role' }).click()
	const changeRole = page.getByRole('dialog', { name: 'Change team role' })
	await changeRole.getByRole('option', { name: 'No role', exact: true }).click()
	await expect(changeRole).toHaveCount(0)
	await expect(row).not.toContainText('Managed reader')
	await expect(row.getByRole('cell', { name: '—', exact: true })).toHaveCount(1)
	await expect(row.locator('time')).toHaveText(joined!)
})
