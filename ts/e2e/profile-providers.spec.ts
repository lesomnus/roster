import { expect, test, type Locator, type Page } from '@playwright/test'

const operator = process.env['E2E_CONSOLE']!
const tenant = process.env['E2E_USER']!
const account = process.env['E2E_ACCOUNT']!

async function signIn(page: Page, url: string, alias: string, password: string) {
	await page.goto(url)
	await page.locator('input[name=alias]').fill(alias)
	await page.locator('input[name=password]').fill(password)
	await page.locator('form button[type=submit]', { hasText: 'sign in' }).click()
}

const button = (scope: Locator, name: string) => scope.getByRole('button', { name, exact: true })
const field = (scope: Locator, name: string) => scope.getByLabel(name, { exact: true })
const mine = (page: Page) => page.getByRole('region', { name: 'My profile providers' })

test('shared profile policies and a private choice across the account and tenant consoles', async ({ page, browser }) => {
	test.setTimeout(90_000)
	const user = await browser.newPage()
	const settings = await browser.newPage()
	const grace = process.env['E2E_GRACE_PASSWORD']!
	const denied: string[] = []
	user.on('request', request => {
		const path = new URL(request.url()).pathname
		if (/\/roster\.ProfileProviderService\/(List|Get|Add|Update|Erase)$/.test(path)) denied.push(path)
	})
	// Grace has no tenant directory grant. The unconfigured tenant displays
	// the same account as before and makes no provider directory request.
	await signIn(user, tenant, 'grace', grace)
	await expect(user.getByRole('heading', { name: 'you', exact: true })).toBeVisible()
	await expect(mine(user)).toHaveCount(0)

	// Set up a shared provider as the deployment operator.
	await signIn(page, operator, process.env['E2E_OPS_USER'] ?? 'admin', process.env['E2E_OPS_PASSWORD']!)
	await expect(page.locator('nav .who')).toBeVisible()
	await page.goto(new URL('/tenant/@contoso', operator).href)
	const shared = page.getByRole('region', { name: 'Tenant profile providers' })
	await button(shared, 'Manage providers').click()
	await button(shared, 'Add shared provider').click()
	await field(shared, 'Provider name').fill('Directory display')
	await field(shared, 'Provider alias').fill('directory-display')
	await field(shared, 'Provider type').selectOption('composed')
	await field(shared, 'Base profile').selectOption('roster')
	await field(shared.getByRole('form', { name: 'Shared provider' }), 'Add field').selectOption('display_name')
	await button(shared, 'Save provider').click()
	await button(shared, 'Edit Directory display').click()
	await field(shared, 'Provider name').fill('Staff display')
	await button(shared, 'Save provider').click()
	await expect(button(shared, 'Edit Staff display')).toBeVisible()

	// A tenant administrator sets policy. The provider UUID is kept across
	// renames. No connection to a third-party service is needed.
	await signIn(settings, tenant, 'admin', process.env['E2E_TENANT_ADMIN_PASSWORD']!)
	await expect(settings.locator('nav .who')).toBeVisible()
	await settings.locator('nav button.head').click()
	const policy = settings.getByRole('region', { name: 'Tenant profile providers' })
	await button(policy, 'Manage providers').click()
	const sharedID = await field(policy, 'Default provider').locator('option', { hasText: 'Staff display' }).getAttribute('value')
	expect(sharedID).toBeTruthy()
	await field(policy, 'Default provider').selectOption(sharedID!)
	await policy.getByRole('checkbox', { name: 'Composed', exact: true }).check()
	await field(policy, 'Add field').selectOption('department')
	await field(policy, 'Department source 1').selectOption('roster')
	await button(policy, 'Save profile policy').click()
	await expect(policy.getByText('Profile policy saved.')).toBeVisible()

	// This account uses its own listener and a fresh delegation.
	const person = await browser.newPage()
	await signIn(person, account, 'grace', grace)
	const own = mine(person)
	await expect(own.getByText('Enforced', { exact: false })).toBeVisible()
	const local = person.locator('.account-section').filter({ has: person.getByRole('heading', { name: 'you', exact: true }) })
	const language = field(local, 'Language')
	const original = await language.inputValue()
	await language.fill('ko-KR')
	await button(local, 'save').click()
	const languagePreview = own.getByLabel('Profile preview').locator('div').filter({ hasText: 'Language' })
	await expect(languagePreview).toContainText('ko-KR')
	await expect(languagePreview).toContainText('Roster')
	await button(own, 'Add personal provider').click()
	await field(own, 'Provider name').fill('My display')
	await expect(field(own, 'Provider type')).toHaveValue('composed')
	await expect(field(own, 'Add field').locator('option[value=department]')).toHaveCount(0)
	await field(own, 'Add field').selectOption('display_name')
	await field(own, 'Add Display name fallback').selectOption(sharedID!)
	await button(own, 'Move Display name source 2 up').click()
	await expect(field(own, 'Display name source 1')).toHaveValue(sharedID!)
	await button(own, 'Save provider').click()
	await expect(button(own, 'Edit My display')).toBeVisible()
	await expect(own.getByLabel('Profile preview')).toContainText('Display name')
	await expect(button(own, 'Reset to tenant default')).toBeDisabled()
	await button(own, 'Use this profile').click()
	await expect(own.getByText('Profile selected.')).toBeVisible()
	await expect(language).toHaveValue('ko-KR')
	await language.fill(original)
	await button(local, 'save').click()
	await expect(languagePreview).not.toContainText('ko-KR')

	// The same person sees the selection in You and can reset without
	// editing the shared provider or the original holder profile.
	await user.reload()
	await expect(field(mine(user), 'Profile to display').locator('option:checked')).toContainText('My display')
	await button(mine(user), 'Edit My display').click()
	await expect(field(mine(user), 'Display name source 1')).toHaveValue(sharedID!)
	await field(mine(user), 'Provider name').fill('My settings')
	await button(mine(user), 'Save provider').click()
	await expect(button(mine(user), 'Edit My settings')).toBeVisible()
	await button(mine(user), 'Reset to tenant default').click()
	await expect(field(mine(user), 'Profile to display')).toHaveValue('')
	await button(mine(user), 'Delete My settings').click()
	await button(mine(user), 'Confirm deletion').click()
	await expect(button(mine(user), 'Edit My settings')).toHaveCount(0)
	expect(denied).toEqual([])

	// Leave the seed tenant on the local provider with no personal types.
	await field(policy, 'Default provider').selectOption('roster')
	await policy.getByRole('checkbox', { name: 'Composed', exact: true }).uncheck()
	await button(policy, 'Remove Department source 1').click()
	await button(policy, 'Save profile policy').click()
	await expect(policy.getByText('Profile policy saved.')).toBeVisible()
	await button(shared, 'Delete Staff display').click()
	await button(shared, 'Confirm deletion').click()
	await expect(button(shared, 'Delete Staff display')).toHaveCount(0)
	await person.close()
	await settings.close()
	await user.close()
})
