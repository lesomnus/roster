import { expect, test, type Page } from '@playwright/test'

import { kept, mirrors, movedOn } from './mirror.js'
import { totp } from './totp.js'

// The user console, as somebody in a tenant uses it: sign in at the name their
// tenant answers at, and see their own organisation.
//
// Three things here are true of no other page and are why this spec exists.
// The caller is a **data plane** holder, so what comes back is narrowed by the
// wall rather than by an operator's port. The form asks for no tenant, because
// the one in the address bar is what the sign-in resolved against -- so a page
// served anywhere else would sign somebody in to somebody else's organisation
// or to nobody. And the page, the sign-in and the rows are one listener, which
// is what a `__Host-` cookie requires and what nothing but a browser checks.

const base = process.env['E2E_USER'] ?? 'http://localhost:18052/'

// contoso's own administrator -- the holder `Tenant.Add` wrote -- and not erin,
// because the account spec walks her through changing her password and then
// enrolling a second factor. The specs run in order on one worker, so signing
// in as her here would be signing in with a password she no longer has.
async function signOut(page: Page) {
	await page.getByRole('navigation').getByRole('button', { name: /^Profile/ }).click()
	await page.getByRole('menuitem', { name: 'Sign out' }).click()
}

const who = 'admin'
const password = process.env['E2E_TENANT_ADMIN_PASSWORD'] ?? ''

test('a tenant administrator signs in and sees their own tenant', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(who)
	await page.locator('input[name=password]').fill(password)
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()

	// Who, and **which organisation** -- read from `Tenant.Get` on the
	// identifier `Me.Get` answered with, which the wall can only ever answer
	// about theirs.
	await expect(page.locator('nav .who')).toHaveText(who)
	// The head of the sidebar, which is where the tenant's name is on this page:
	// there is no heading above it, because the page is reached at the tenant's own
	// host and the tenant is the whole of what it is.
	await expect(page.locator('nav button.head')).toHaveText('contoso')

	// The people of contoso, and nobody else's: the seed makes `admin`, `erin`,
	// `grace` and `account` here, and fabrikam's people do not appear because
	// they do not exist to this caller.
	const list = page.getByRole('table', { name: 'Holder list' })
	await expect(list.getByRole('link', { name: /erin$/ })).toBeVisible()
	await expect(list.getByRole('link', { name: /account$/ })).toBeVisible()
	await expect(page.locator('nav').getByRole('button', { name: /^(tenants|operators|operator roles|operator trail)$/ })).toHaveCount(0)
	await list.getByRole('link', { name: /admin$/ }).first().click()
	await expect(page).toHaveURL(/\/holder\/admin$/)
	const alias = page.locator('.holder-profile-identity small')
	await expect(alias).toHaveText(who)
	await expect(page.getByRole('table', { name: 'Sessions' })).toHaveCount(0)
	await page.reload()
	await expect(alias).toHaveText(who)
	await page.getByRole('button', { name: 'Back to holders' }).click()
	await page.getByRole('button', { name: 'Add holder' }).click()
	const form = page.getByRole('dialog', { name: 'Add holder' })
	await form.locator('input[name=alias]').fill('newcomer')
	await form.getByRole('button', { name: 'Confirm' }).click()
	await expect(form).toHaveCount(0)
	await expect(list.getByRole('link', { name: /newcomer$/ })).toBeVisible()

	await page.locator('nav button', { hasText: 'apps' }).click()
	const app = page.locator('tr', { hasText: 'loft' })
	await app.getByRole('checkbox').click()
	await page.getByRole('button', { name: 'App actions' }).click()
	await page.getByRole('menuitem', { name: 'End nomination' }).click()
	await page.getByRole('dialog').getByRole('button', { name: 'End nomination' }).click()
	await expect(app).toHaveCount(0)

	await page.locator('nav button.head').click()
	await page.getByRole('button', { name: /^localhost/ }).first().click()
	await expect(page.getByRole('dialog')).toContainText('Written')
	await page.keyboard.press('Escape')

	// Claiming one of their own, which is the half a tenant could not do before
	// #42: `Host.name` is unique across the deployment, so registering a name
	// used to be a permission a deployment withheld.
	const claiming = page.locator('h4', { hasText: /^host proofs$/ }).locator('xpath=..')
	await claiming.locator('button.add', { hasText: 'claim a name' }).click()
	const sheet = page.locator('.sheet')
	await sheet.locator('input[name=name]').fill('proved.example.com')
	await sheet.locator('button[type=submit]').click()
	await expect(sheet).toHaveCount(0)

	// What roster asked for, laid out the way a DNS provider's form asks for it.
	await expect(claiming.getByText('_roster-challenge.proved.example.com')).toBeVisible()
	await expect(claiming.getByText(/^roster-verify=/)).toBeVisible()

	// And taking it is refused here, naming the setting: this rig cannot publish
	// a record, so it is configured `host.resolver: none` and roster says a
	// roster operator writes the row. The success path is a Go test, over a zone
	// written down rather than a DNS server nobody can run in CI.
	await claiming.locator('button', { hasText: 'take the name' }).click()
	await expect(claiming.locator('.bad')).toContainText('host.resolver')

	// Nothing was written, which is the claim holding nothing.
	await expect(page.getByRole('button', { name: /^proved\.example\.com/ })).toHaveCount(0)
})

// Somebody erased is let go of by the list with no reload: a list query is not
// asked again by a write this page made, so the page itself remembers whom it
// erased, whether the row was read or was added on the same visit.
test('the user console stops listing somebody once it erased them', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(who)
	await page.locator('input[name=password]').fill(password)
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText(who)

	// A person's row says `hide` while their panel is open under the list.
	const row = (alias: string, act = 'signs in with') => page.locator('tr', { hasText: alias })
		.filter({ has: page.getByRole('button', { name: act, exact: true }) })
	const listed = (alias: string) => page.getByRole('cell', { name: alias, exact: true })
	const find = page.getByRole('searchbox', { name: 'filter holders' })
	const dialog = page.getByRole('dialog', { name: 'Erase holder', exact: true })
	const ask = async (alias: string) => {
		await row(alias).getByRole('button', { name: 'signs in with' }).click()
		await page.getByRole('button', { name: 'Erase holder', exact: true }).click()
		await expect(dialog).toContainText(alias)
	}
	const erase = async () => {
		await dialog.getByRole('button', { name: 'Erase', exact: true }).click()
		await expect(dialog).toHaveCount(0)
		await expect(page).toHaveURL(/\/holders$/)
	}
	await expect(row(who)).toBeVisible()

	// Added and erased in one visit.
	await page.locator('button.add', { hasText: 'add somebody' }).click()
	const form = page.locator('.sheet .new-holder form')
	await form.locator('input[name=alias]').fill('passing')
	await form.locator('button[type=submit]').click()
	await expect(page.locator('.sheet')).toHaveCount(0)
	await ask('passing')

	// Asked about and not done, they stay.
	await dialog.getByRole('button', { name: 'Cancel' }).click()
	await expect(dialog).toHaveCount(0)
	await expect(row('passing', 'hide')).toBeVisible()

	await page.getByRole('button', { name: 'Erase holder', exact: true }).click()
	await erase()
	await expect(listed(who)).toBeVisible()
	await expect(listed('passing')).toHaveCount(0)

	// Somebody the list read, found by typing: clearing what was typed does not
	// bring them back. ivan is the seed's, so the first page of the list has him,
	// and the account spec, which runs before this one, is done with him.
	await find.fill('ivan')
	await expect(listed(who)).toHaveCount(0)
	await ask('ivan')
	await erase()
	await expect(listed('ivan')).toHaveCount(0)
	await find.fill('')
	await expect(listed(who)).toBeVisible()
	await expect(listed('ivan')).toHaveCount(0)
})

test('you shows team appointments independently of membership roles', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(who)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(who)

	const post = provision(page)
	const tenant = { alias: 'contoso' }
	const holder = { slug: { tenant, alias: who } }
	const site = await post('SiteService/Add', { tenant, alias: 'team-overview-site' })
	const scoped = await post('TeamService/Add', { tenant, site: { id: site.id }, alias: 'team-overview-scoped' })
	const wide = await post('TeamService/Add', { tenant, alias: 'team-overview-wide' })
	const role = await post('RoleService/Add', {
		tenant, alias: 'team-overview-reader', methods: ['/roster.HolderService/Get'],
	})
	const appointment = await post('TeamMembershipService/Add', { team: { id: scoped.id }, holder })
	await post('TeamMembershipService/Add', { team: { id: wide.id }, holder, role: { id: role.id } })
	await post('TeamMembershipService/Promote', { id: appointment.id })

	await page.goto(new URL('/you', base).href)
	const teams = page.getByRole('table', { name: 'Your teams' })
	const managed = teams.getByRole('row').filter({ hasText: 'team-overview-scoped' })
	const other = teams.getByRole('row').filter({ hasText: 'team-overview-wide' })
	await expect(managed.getByRole('img', { name: 'Team manager' })).toBeVisible()
	await expect(managed.getByRole('cell')).toHaveText(['team-overview-scoped', 'team-overview-site', '—'])
	await expect(other.getByRole('img', { name: 'Team manager' })).toHaveCount(0)
	await expect(other.getByRole('cell')).toHaveText(['team-overview-wide', 'Tenant-wide', 'team-overview-reader'])
})

// What a role holds is the tenant's to change in place (loft#338): more added
// from the role's menu (`Role.Widen`), one taken out beside it (`Role.Narrow`)
// -- and the tenant's own administration is not taken from the people who
// hold it last, which the page says rather than does.
test('a tenant administrator changes what a role holds', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(who)
	await page.locator('input[name=password]').fill(password)
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText(who)
	await page.locator('nav button', { hasText: 'roles' }).click()

	await page.getByRole('button', { name: 'Add role' }).click()
	const form = page.getByRole('dialog', { name: 'Add role' })
	await form.locator('input[name=alias]').fill('auditor')
	await form.locator('textarea[name=methods]').fill('/roster.HolderService/Get')
	await form.locator('button[type=submit]').click()
	await expect(form).toHaveCount(0)
	await page.getByRole('link', { name: /auditor$/ }).click()
	const methods = page.getByRole('table', { name: 'Role methods' })
	await expect(methods).toContainText('/roster.HolderService/Get')
	await page.getByRole('button', { name: 'Add methods' }).click()
	const add = page.getByRole('dialog', { name: 'Add methods' })
	await add.locator('textarea').fill('/roster.HolderService/List')
	await add.getByRole('button', { name: 'Confirm' }).click()
	await expect(methods).toContainText('/roster.HolderService/List')
	const eraseMethod = async (name: string) => {
		await methods.getByLabel('Select ' + name, { exact: true }).click()
		await page.getByRole('button', { name: 'Method actions' }).click()
		await page.getByRole('menuitem', { name: 'Erase' }).click()
		await page.getByRole('dialog').getByRole('button', { name: 'Erase' }).click()
	}
	await eraseMethod('/roster.HolderService/Get')
	await expect(methods).not.toContainText('/roster.HolderService/Get')
	await expect(methods).toContainText('/roster.HolderService/List')
	await page.getByRole('button', { name: 'Back to roles' }).click()
	await page.getByRole('link', { name: /everything$/ }).first().click()
	await eraseMethod('/roster.*/*')
	await expect(page.getByRole('alert')).toContainText('nobody administering the tenant')
	await expect(methods).toContainText('/roster.*/*')
	await page.getByRole('dialog').getByRole('button', { name: 'Cancel' }).click()
	await page.getByRole('button', { name: 'Back to roles' }).click()
	const everything = page.locator('tr', { hasText: 'everything' })
	await everything.getByRole('checkbox').click()
	await page.getByRole('button', { name: 'Role actions' }).click()
	await page.getByRole('menuitem', { name: 'Erase' }).click()
	await page.getByRole('dialog').getByRole('button', { name: 'Erase', exact: true }).click()
	await expect(page.getByRole('alert')).toContainText('erasing role everything leaves nobody administering the tenant')
	await expect(everything).toBeVisible()
})

// Where the account app answers, which is what a tenant writes down as its front
// door: the sign-in page sends people there for a provider, and the front door
// sends them back with a link (#62). The rig has no directory to walk the round
// trip against -- `Connection` rows and no provider -- so what is pinned here is
// the half a browser decides: the setting is the tenant's to write, and the page
// draws one button per provider pointing where it was told.
const account = process.env['E2E_ACCOUNT'] ?? 'http://localhost:18090'

test('a tenant names its front door, and the sign-in page sends people there', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(who)
	await page.locator('input[name=password]').fill(password)
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText(who)

	// The tenant itself is the head of the sidebar, and its settings are there.
	await page.locator('nav button.head').click()
	const form = page.getByRole('region', { name: 'Directory', exact: true })
	await form.locator('input[name=front_door]').fill(account)
	const update = page.waitForResponse((response) => response.url().endsWith('/roster.TenantService/Update'))
	await form.getByRole('button', { name: 'Save' }).click()
	expect((await update).ok()).toBe(true)

	// Signed out, the page asks again what this name lets somebody in with.
	await signOut(page)
	await expect(page.locator('input[name=password]')).toBeVisible()

	// contoso has passwords **and** two directories, so both are drawn, under a
	// rule -- and each button goes to the front door, told which provider and
	// where to come back to, which is this page's own origin and nothing configured.
	const origin = new URL(base).origin
	await expect(page.locator('.providers a.button')).toHaveCount(2)
	await expect(page.locator('.providers a.button', { hasText: 'entra' })).toHaveAttribute(
		'href',
		`${account}/login?connection=entra&next=${encodeURIComponent(origin)}`,
	)
	await expect(page.locator('p.or')).toHaveText('or')
})

// A browser one person signs out of and another signs in at keeps nothing of
// the first. The page's store is its caller's, named by the server for their
// session (`AuthService.Which`): signing out forgets what it held, and the next
// person's sign-in deletes every mirror but their own -- whether the one
// before signed out, or only went away and left a session to end by itself.
const grace = process.env['E2E_GRACE_PASSWORD'] ?? ''

function provision(page: Page) {
	return async (method: string, data: unknown) => {
		const response = await page.request.post(new URL(`/roster.${method}`, base).href, {
			data, headers: { 'Connect-Protocol-Version': '1' },
		})
		expect(response.ok(), await response.text()).toBe(true)
		return await response.json() as { id: string }
	}
}

async function signIn(page: Page, alias: string, secret: string): Promise<void> {
	await page.locator('input[name=alias]').fill(alias)
	await page.locator('input[name=password]').fill(secret)
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText(alias)
}

test('the next person to sign in finds nothing of the one before', async ({ page, context }) => {
	await page.goto(base)
	await signIn(page, who, password)
	await expect.poll(() => mirrors(page)).toHaveLength(1)
	const [theirs = ''] = await mirrors(page)
	await expect.poll(() => kept(page, theirs)).toBeGreaterThan(0)

	// Forgotten, and not only let go of: nothing of theirs is left on the disk,
	// before anybody else has signed in here and whether or not anybody does.
	await signOut(page)
	await expect(page.locator('input[name=password]')).toBeVisible()
	await expect.poll(() => kept(page, theirs)).toBe(0)

	await signIn(page, 'grace', grace)
	await expect.poll(() => mirrors(page)).not.toContain(theirs)
	await expect.poll(() => mirrors(page)).toHaveLength(1)

	// And somebody who went away without signing out. Their mirror is kept
	// while nobody else has signed in -- a session that ended by itself is the
	// same person when they come back, with what they wrote meanwhile -- and
	// goes the moment somebody else does.
	const [hers] = await mirrors(page)
	await context.clearCookies()
	await page.reload()
	await expect(page.locator('input[name=password]')).toBeVisible()
	expect(await mirrors(page)).toContain(hers)
	await signIn(page, who, password)
	await expect.poll(() => mirrors(page)).not.toContain(hers)
})

// And a sign-out that could not clear the browser's copy says so, rather than
// leave somebody believing nothing of theirs is here: the mirror was moved on
// by another page, as a later deploy's would, so the forget cannot reach it.
test('a sign-out that leaves what was seen on this browser says so', async ({ page }) => {
	await page.goto(base)
	await signIn(page, who, password)
	await expect.poll(() => mirrors(page)).toHaveLength(1)
	const [theirs = ''] = await mirrors(page)
	await expect.poll(() => kept(page, theirs)).toBeGreaterThan(0)

	await movedOn(page, theirs)
	await signOut(page)

	await expect(page.getByRole('alert')).toContainText('this browser still holds what you saw here')
	await expect(page.locator('input[name=password]')).toBeVisible()
	expect(await kept(page, theirs), 'the page said so of a mirror that is empty').toBeGreaterThan(0)
})

test('a sign-out in one tab is a sign-out in every tab', async ({ context }) => {
	const one = await context.newPage()
	await one.goto(base)
	await signIn(one, who, password)
	const two = await context.newPage()
	await two.goto(base)
	await expect(two.locator('nav .who')).toHaveText(who)

	await signOut(one)
	await expect(two.locator('input[name=password]')).toBeVisible()
})

test('a page left holding one person\'s store lets go of it when somebody else signs in', async ({ context }) => {
	const one = await context.newPage()
	await one.goto(base)
	await signIn(one, who, password)

	// Somebody else signs in, in another tab, without anybody signing out: the
	// cookie is the browser's, so it is hers now in every tab.
	const two = await context.newPage()
	await two.goto(base)
	const signed = await two.evaluate(
		async (secret) =>
			(
				await fetch('/roster.AuthService/SignIn', {
					method: 'POST',
					headers: { 'content-type': 'application/json', 'connect-protocol-version': '1' },
					body: JSON.stringify({ alias: 'grace', secret: btoa(secret) }),
					credentials: 'include',
				})
			).status,
		grace,
	)
	expect(signed).toBe(200)

	// The first tab's next call is made for the first person's store, and is
	// refused rather than answered as her: it asks who is signed in now, lets
	// go of the store, and draws hers.
	await one.locator('nav button', { hasText: 'apps' }).click()
	await expect(one.locator('nav .who')).toHaveText('grace')
})

// Somebody with an authenticator app is asked for its code here, as at every
// other page that signs them in.
//
// This page took the password and was done: `AuthService.SignIn` answered a
// session for the first proof, whoever it was (#275). heidi enrols at the
// account page, which is where a person does, and then signs in here.
test('somebody with an authenticator app is asked for its code', async ({ page }) => {
	const account = process.env['E2E_ACCOUNT'] ?? 'http://localhost:18090'
	const heidi = process.env['E2E_HEIDI_PASSWORD'] ?? ''

	await page.goto(account)
	await page.locator('input[name=alias]').fill('heidi')
	await page.locator('input[name=password]').fill(heidi)
	await page.locator('form button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toBeVisible()

	const enrol = page.locator('form', { has: page.locator('select[name=kind]') })
	await enrol.locator('select[name=kind]').selectOption('totp')
	await enrol.locator('input[name=name]').fill('phone')
	await enrol.locator('button[type=submit]').click()

	const uri = (await page.locator('code', { hasText: 'otpauth://' }).textContent()) ?? ''
	expect(uri).toContain('otpauth://totp/')

	// Proved with this step's code; the sign-in below uses the next one,
	// because a step that was spent is not accepted twice.
	await page.locator('input[placeholder="the code it shows"]').fill(totp(uri))
	await page.locator('button', { hasText: 'prove' }).click()
	await expect(page.locator('code', { hasText: 'otpauth://' })).toHaveCount(0)

	// The user console: the password is right, and is not the whole of it.
	await page.goto(base)
	await page.locator('input[name=alias]').fill('heidi')
	await page.locator('input[name=password]').fill(heidi)
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('input[name=code]')).toBeVisible()
	await expect(page.locator('nav .who')).toHaveCount(0)

	// A wrong code costs the first form again: one attempt per password.
	await page.locator('input[name=code]').fill('000000')
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('input[name=password]')).toBeVisible()
	await expect(page.locator('.bad', { hasText: 'no' })).toBeVisible()

	await page.locator('input[name=alias]').fill('heidi')
	await page.locator('input[name=password]').fill(heidi)
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await page.locator('input[name=code]').fill(totp(uri, new Date(), 1))
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('heidi')
})

// kai, of wingtip, which says a password signs nobody in without a second
// factor (#760), and who has a password and nothing else: the user console's
// sign-in sets an authenticator app up, with a QR code the page draws itself,
// and its first code signs him in, past the ten recovery codes the set-up
// handed (wingtip lets its people keep a set), shown once that code is right.
// The next sign-in is his password and then its code.
test('where the tenant asks for a second factor, somebody with none sets one up at the sign-in', async ({ page }) => {
	const wingtip = process.env['E2E_WINGTIP_USER'] ?? ''
	test.skip(wingtip === '', 'the script stands up no tenant that asks for a second factor')
	const away: string[] = []
	page.on('request', (r) => {
		const u = new URL(r.url())
		if (u.protocol.startsWith('http') && u.origin !== new URL(wingtip).origin) away.push(r.url())
	})
	const first = async (): Promise<void> => {
		await page.goto(wingtip)
		await page.locator('input[name=alias]').fill('kai')
		await page.locator('input[name=password]').fill(process.env['E2E_KAI_PASSWORD'] ?? '')
		await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	}

	await first()
	await expect(page.locator('svg[data-qr]')).toBeVisible()
	await expect(page.getByText('one more, and only this once: an authenticator app beside your password')).toBeVisible()
	await expect(page.locator('nav .who')).toHaveCount(0)
	const seed = ((await page.locator('.sign-in code').textContent()) ?? '').trim()
	expect(seed).toMatch(/^[A-Z2-7]+$/)
	const uri = `otpauth://totp/kai?secret=${seed}`

	// This step's code: nothing has spent it.
	const list = page.getByLabel('your recovery codes')
	await expect(list).toHaveCount(0)
	await page.locator('input[name=code]').fill(totp(uri))
	await page.locator('button[type=submit]', { hasText: 'continue' }).click()
	await expect(list).toBeVisible()
	const codes = ((await list.textContent()) ?? '').split('\n').map((c) => c.trim()).filter((c) => c !== '')
	expect(codes).toHaveLength(10)
	for (const c of codes) expect(c).toMatch(/^[a-z2-7]{5}-[a-z2-7]{5}$/)
	await expect(page.getByText('These replace any recovery codes you had before.')).toBeVisible()
	await expect(page.locator('nav .who')).toHaveCount(0)
	await page.getByRole('button', { name: 'I have kept them', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText('kai')

	await signOut(page)
	await first()
	await expect(page.locator('input[name=code]')).toBeVisible()
	await expect(page.locator('svg[data-qr]')).toHaveCount(0)
	// The next step's code, since this one was spent by the set-up.
	await page.locator('input[name=code]').fill(totp(uri, new Date(), 1))
	await page.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.locator('nav .who')).toHaveText('kai')

	// The seed went to no other origin.
	expect(away).toEqual([])
})

// Me.methods includes the appointment's two writes whichever row is open.
// Grace manages only the team with no site. Its namesake is read-only for her.
test('a manager opens a tenant-wide team from Your teams and changes only its members', async ({ page }) => {
	await page.goto(base)
	await signIn(page, who, password)
	const post = provision(page)
	const tenant = { alias: 'contoso' }
	const alias = 'same-team'
	const site = await post('SiteService/Add', { tenant, alias: 'other-site' })
	const scoped = await post('TeamService/Add', { tenant, alias, site: { id: site.id } })
	const wide = await post('TeamService/Add', { tenant, alias })
	const role = await post('RoleService/Add', {
		tenant, alias: 'members-reader', methods: [
			'/roster.TeamMembershipService/List', '/roster.HolderService/List',
			'/roster.HolderService/Get', '/roster.TenantService/Get',
		],
	})
	const holder = { slug: { tenant, alias: 'grace' } }
	const team = { id: wide.id }
	const membership = await post('TeamMembershipService/Add', { team, holder, role: { id: role.id } })
	await post('TeamMembershipService/Promote', { id: membership.id })
	await post('TeamMembershipService/Add', { team: { id: scoped.id }, holder })

	// The last existing member and the candidate are past a default page.
	for (let i = 1; i <= 20; i++) {
		const member = await post('HolderService/Add', { tenant, alias: `wide-member-${i}` })
		await post('TeamMembershipService/Add', { team, holder: { id: member.id } })
	}
	await post('HolderService/Add', { tenant, alias: 'wide-candidate' })

	await signOut(page)
	await signIn(page, 'grace', grace)
	await page.goto(new URL('/you', base).href)
	const overview = page.getByRole('table', { name: 'Your teams' })
	const open = overview.getByRole('button', { name: 'Members of same-team (Tenant-wide)' })
	await open.click()
	const members = page.getByRole('table', { name: 'Members of same-team (Tenant-wide)' })
	await expect(members.getByText('wide-member-20', { exact: true })).toBeVisible()
	await expect(members.getByRole('row').filter({ hasText: 'grace' }).getByRole('button')).toHaveCount(0)
	await page.getByRole('button', { name: 'add somebody', exact: true }).click()
	const sheet = page.locator('.sheet')
	await expect(sheet).toContainText('same-team (Tenant-wide)')
	await expect(sheet.locator('select[name=role]')).toHaveCount(0)
	await sheet.locator('select[name=who]').selectOption({ label: 'wide-candidate' })
	await sheet.getByRole('button', { name: 'add to team' }).click()
	await expect(sheet).toHaveCount(0)
	const candidate = members.getByRole('row').filter({ hasText: 'wide-candidate' })
	await expect(candidate).toBeVisible()

	await overview.getByRole('button', { name: 'Members of same-team (other-site)' }).click()
	const other = page.getByRole('table', { name: 'Members of same-team (other-site)' })
	await expect(other.getByText('grace', { exact: true })).toBeVisible()
	await expect(other.getByRole('row')).toHaveCount(1)
	await expect(other.getByRole('button')).toHaveCount(0)
	await expect(page.getByRole('button', { name: 'add somebody', exact: true })).toHaveCount(0)

	await open.click()
	await candidate.getByRole('button', { name: 'more for this member' }).click()
	await page.getByRole('menuitem', { name: 'take out of team' }).click()
	await expect(candidate).toHaveCount(0)
	await page.reload()
	await open.click()
	await expect(members.getByText('wide-member-20', { exact: true })).toBeVisible()
	await expect(candidate).toHaveCount(0)
})

test('a member without directory grants stays in their own tenant', async ({ page }) => {
	const restricted: string[] = []
	page.on('request', request => {
		const path = new URL(request.url()).pathname
		if (path.startsWith('/control/') || /\/roster\.(Tenant|Holder)Service\/(Get|List)$/.test(path)) restricted.push(path)
	})
	await page.goto(base)
	await signIn(page, 'grace', grace)
	const personal = page.getByRole('heading', { name: 'you', exact: true })
	await expect(personal).toBeVisible()
	await expect(page.getByRole('navigation').getByRole('button', { name: 'holders', exact: true })).toBeDisabled()
	await page.goto(new URL('/holder/admin', base).href)
	await expect(page.getByText('Access denied', { exact: true })).toBeVisible()
	for (const path of ['/operator/admin', '/tenant/@fabrikam/holder']) {
		await page.goto(new URL(path, base).href)
		await expect(personal).toBeVisible()
		await expect(page).toHaveURL(base)
	}
	expect(restricted).toEqual([])
})
