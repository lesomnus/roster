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
	await expect(shared.getByRole('checkbox', { name: 'Slack', exact: true })).toBeDisabled()
	await button(shared, 'Add shared provider').click()
	await expect(field(shared, 'Provider type').locator('option[value=slack]')).toHaveCount(0)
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
	await expect(own.getByLabel('Profile preview').getByText(/· Enforced$/)).toBeVisible()
	await expect(own.getByLabel('Profile preview').locator('input, select, textarea')).toHaveCount(0)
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
	await expect(person.getByRole('form', { name: 'Original Roster profile' })).toBeVisible()
	await expect(language).toBeEditable()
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

test('a personal Slack profile picks a shared workspace by ID and keeps the Roster editor', async ({ page, browser }) => {
	test.setTimeout(60_000)
	await signIn(page, operator, process.env['E2E_OPS_USER'] ?? 'admin', process.env['E2E_OPS_PASSWORD']!)
	await expect(page.locator('nav .who')).toBeVisible()

	// Only the deployment provisions the integration. This fixture names
	// an unused reference and never connects to Slack.
	const add = await page.request.post(new URL('/roster.ProfileProviderService/Add', operator).href, {
		headers: { 'Connect-Protocol-Version': '1' },
		data: {
			tenant: { alias: 'contoso' }, alias: 'profile-workspace', name: 'Staff workspace',
			spec: { kind: 'slack', slackSecretRef: 'env:E2E_PROFILE_WORKSPACE' },
		},
	})
	expect(add.ok(), await add.text()).toBe(true)
	await page.goto(new URL('/tenant/@contoso', operator).href)
	const policy = page.getByRole('region', { name: 'Tenant profile providers' })
	await button(policy, 'Manage providers').click()
	const id = await field(policy, 'Default provider').locator('option', { hasText: 'Staff workspace' }).getAttribute('value')
	expect(id).toBeTruthy()
	await button(policy, 'Edit Staff workspace').click()
	await field(policy, 'Provider name').fill('Office workspace')
	await button(policy, 'Save provider').click()
	await expect(button(policy, 'Edit Office workspace')).toBeVisible()
	const allow = policy.getByRole('checkbox', { name: 'Slack', exact: true })
	await allow.check()
	await button(policy, 'Save profile policy').click()
	await expect(policy.getByText('Profile policy saved.')).toBeVisible()

	const person = await browser.newPage()
	await signIn(person, account, 'grace', process.env['E2E_GRACE_PASSWORD']!)
	const own = mine(person)
	await button(own, 'Add personal provider').click()
	await field(own, 'Provider name').fill('My workspace')
	await field(own, 'Provider type').selectOption('slack')
	const workspace = field(own, 'Shared Slack provider')
	await expect(workspace).toHaveValue('')
	await expect(button(own, 'Save provider')).toBeDisabled()
	await workspace.selectOption(id!)
	await expect(workspace.locator('option:checked')).toContainText('Office workspace')
	await expect(own).not.toContainText('E2E_PROFILE_WORKSPACE')
	await button(own, 'Save provider').click()
	await button(own, 'Use this profile').click()
	await expect(own.getByText('Profile selected.')).toBeVisible()
	await expect(field(person.getByRole('form', { name: 'Original Roster profile' }), 'Display name')).toBeEditable()
	await expect(own.getByLabel('Profile preview').locator('input, select, textarea')).toHaveCount(0)
	await person.reload()
	await button(own, 'Edit My workspace').click()
	await expect(workspace).toHaveValue(id!)
	await button(own, 'Cancel').click()
	await button(own, 'Reset to tenant default').click()
	await expect(field(own, 'Profile to display')).toHaveValue('')
	await button(own, 'Delete My workspace').click()
	await button(own, 'Confirm deletion').click()
	await expect(button(own, 'Delete My workspace')).toHaveCount(0)
	await person.close()

	await allow.uncheck()
	await button(policy, 'Save profile policy').click()
	await expect(policy.getByText('Profile policy saved.')).toBeVisible()
	await button(policy, 'Delete Office workspace').click()
	await button(policy, 'Confirm deletion').click()
	await expect(button(policy, 'Delete Office workspace')).toHaveCount(0)
})

test('SCIM follows the provisioning connection and keeps references while inactive', async ({ page, browser }) => {
	test.setTimeout(90_000)
	await signIn(page, operator, process.env['E2E_OPS_USER'] ?? 'admin', process.env['E2E_OPS_PASSWORD']!)
	await expect(page.locator('nav .who')).toBeVisible()
	// The provider is created by provisioning, never by the profile form.
	const connection = async (method: string, data: object) => {
		const result = await page.request.post(new URL(`/roster.ConnectionService/${method}`, operator).href, {
			headers: { 'Connect-Protocol-Version': '1' }, data,
		})
		expect(result.ok(), await result.text()).toBe(true)
		return result.json()
	}
	let directory = await connection('Add', {
		tenant: { alias: 'contoso' }, name: 'profile-scim',
		issuer: 'https://directory.example.test', clientId: 'e2e', provisions: true,
	})
	const policy = page.getByRole('region', { name: 'Tenant profile providers' })
	const open = async () => {
		await page.goto(new URL('/tenant/@contoso', operator).href)
		await button(policy, 'Manage providers').click()
	}
	const enable = async (provisions: boolean) => {
		directory = await connection('Update', {
			ref: { id: directory.id }, dateUpdated: directory.dateUpdated, provisions,
		})
		await open()
	}
	await open()
	const name = 'SCIM · profile-scim'
	const adminChoice = field(policy, 'Default provider')
	const option = adminChoice.locator('option', { hasText: name })
	await expect(option).toBeEnabled()
	const source = (await option.getAttribute('value'))!
	expect(source).toBeTruthy()
	await expect(button(policy, 'Edit ' + name)).toHaveCount(0)
	await expect(button(policy, 'Delete ' + name)).toHaveCount(0)
	await expect(policy.getByRole('checkbox', { name: 'SCIM' })).toHaveCount(0)

	await button(policy, 'Add shared provider').click()
	const form = policy.getByRole('form', { name: 'Shared provider' })
	await expect(field(form, 'Provider type').locator('option[value=scim]')).toHaveCount(0)
	await field(form, 'Provider name').fill('Directory mix')
	await field(form, 'Provider alias').fill('directory-mix')
	await field(form, 'Provider type').selectOption('composed')
	await field(form, 'Base profile').selectOption(source)
	await field(form, 'Add field').selectOption('display_name')
	await field(form, 'Display name source 1').selectOption(source)
	await button(form, 'Save provider').click()
	await expect(button(policy, 'Edit Directory mix')).toBeVisible()
	await adminChoice.selectOption(source)
	const composed = policy.getByRole('checkbox', { name: 'Composed', exact: true })
	await composed.check()
	const organisation = { department: 'Department', title: 'Title', employee_no: 'Employee number' }
	for (const [key, label] of Object.entries(organisation)) {
		await field(policy, 'Add field').selectOption(key)
		await field(policy, label + ' source 1').selectOption(source)
	}
	const savePolicy = async () => {
		await button(policy, 'Save profile policy').click()
		await expect(policy.getByText('Profile policy saved.')).toBeVisible()
	}
	await savePolicy()

	const member = await browser.newPage()
	await signIn(member, tenant, 'grace', process.env['E2E_GRACE_PASSWORD']!)
	const own = mine(member)
	const choice = field(own, 'Profile to display')
	await button(own, 'Add personal provider').click()
	await expect(field(own, 'Provider type').locator('option[value=scim]')).toHaveCount(0)
	await field(own, 'Provider name').fill('Personal mix')
	await field(own, 'Base profile').selectOption(source)
	await button(own, 'Save provider').click()
	await expect(button(own, 'Edit Personal mix')).toBeVisible()
	await choice.selectOption(source)
	await button(own, 'Use this profile').click()
	await expect(own.getByText('Profile selected.')).toBeVisible()
	await expect(own.getByLabel('Profile preview').getByText(/Enforced/)).toHaveCount(3)

	await enable(false)
	await expect(option).toBeDisabled()
	await expect(option).toContainText('Unavailable')
	await expect(adminChoice).toHaveValue(source)
	await expect(field(policy, 'Department source 1')).toHaveValue(source)
	await button(policy, 'Edit Directory mix').click()
	await expect(field(form, 'Base profile').locator('option:checked')).toBeDisabled()
	await field(form, 'Provider name').fill('Saved mix')
	await button(form, 'Save provider').click()
	await expect(button(policy, 'Edit Saved mix')).toBeVisible()
	// Keep the disabled sources when an unrelated setting changes.
	const github = policy.getByRole('checkbox', { name: 'GitHub', exact: true })
	await github.check()
	await savePolicy()
	await member.reload()
	await expect(choice).toHaveValue('')
	await expect(choice.locator(`option[value="${source}"]`)).toHaveCount(0)
	await expect(choice.locator('option:checked')).toContainText('Unavailable')
	await expect(own.getByText(/preview shows fallback values/)).toBeVisible()
	await button(own, 'Edit Personal mix').click()
	await expect(field(own, 'Base profile')).toHaveValue(source)
	await expect(field(own, 'Base profile').locator('option:checked')).toBeDisabled()
	await button(own, 'Cancel').click()

	await enable(true)
	await expect(option).toBeEnabled()
	await expect(option).toHaveAttribute('value', source)
	await expect(adminChoice).toHaveValue(source)
	await button(policy, 'Edit Saved mix').click()
	await expect(field(form, 'Base profile')).toHaveValue(source)
	await expect(field(form, 'Display name source 1')).toHaveValue(source)
	await button(form, 'Cancel').click()
	await member.reload()
	await expect(choice).toHaveValue(source)
	await button(own, 'Reset to tenant default').click()
	await expect(choice).toHaveValue('')
	await button(own, 'Delete Personal mix').click()
	await button(own, 'Confirm deletion').click()
	await expect(button(own, 'Delete Personal mix')).toHaveCount(0)
	await member.close()
	await github.uncheck()
	await composed.uncheck()
	await adminChoice.selectOption('roster')
	for (const label of Object.values(organisation)) await button(policy, `Remove ${label} source 1`).click()
	await savePolicy()
	await button(policy, 'Delete Saved mix').click()
	await button(policy, 'Confirm deletion').click()
	await expect(button(policy, 'Delete Saved mix')).toHaveCount(0)
	await connection('Erase', { id: directory.id })
})
