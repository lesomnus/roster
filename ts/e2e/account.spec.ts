import { expect, test, type Page } from '@playwright/test'

import { drawn } from './drawn.js'
import { kept, mirrors, movedOn } from './mirror.js'
import { png } from './png.js'
import { totp } from './totp.js'

// The account app, as erin uses it: what `account/account_test.go` walks
// through with the calls the page makes written by hand, walked here by the
// page. One person, in order, because each step changes what signs her in.

const base = process.env['E2E_ACCOUNT'] ?? 'http://localhost:18090'
let password = process.env['E2E_ERIN_PASSWORD'] ?? 'correct horse battery staple'

test.describe.configure({ mode: 'serial' })

async function signIn(page: Page, secret = password): Promise<void> {
	await page.goto(base)
	await page.getByRole('textbox', { name: /alias|who/i }).or(page.locator('input[name=alias]')).first().fill('erin')
	await page.locator('input[name=password]').fill(secret)
	await page.locator('form button[type=submit]', { hasText: 'sign in' }).click()
}

async function signedIn(page: Page): Promise<void> {
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toBeVisible()
	await expect(page.locator('code', { hasText: 'erin' }).first()).toBeVisible()
}

async function signOut(page: Page): Promise<void> {
	await page.getByRole('button', { name: 'sign out', exact: true }).click()
	await expect(page.locator('input[name=password]')).toBeVisible()
}

test('a password signs her in, and a wrong one does not', async ({ page }) => {
	await signIn(page, 'not it')
	await expect(page.locator('.bad')).toBeVisible()
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toHaveCount(0)

	await signIn(page)
	await signedIn(page)
	await signOut(page)
})

test('the account keeps all addresses when a later page needs a retry', async ({ page }) => {
	test.setTimeout(90_000)
	await signIn(page)
	await signedIn(page)

	// Fill the first page through the account app as Erin, then add one more
	// on the page itself. Only the first read past the cursor is interrupted.
	const call = async (method: string, data: object) => {
		const response = await page.request.post(new URL(`/roster.${method}`, base).href, {
			data, headers: { 'Connect-Protocol-Version': '1' },
		})
		expect(response.ok(), await response.text()).toBe(true)
		return await response.json() as { id: string }
	}
	const holder = { id: (await call('MeService/Get', {})).id }
	const ids: string[] = []
	for (let i = 0; i < 20; i++) {
		const email = await call('EmailService/Add', { holder, address: `page-${i}@example.com` })
		ids.push(email.id)
	}
	await page.reload()
	const addresses = page.locator('section', { has: page.getByRole('heading', { name: 'addresses', exact: true }) })
	const rows = addresses.getByRole('row')
	await expect(rows).toHaveCount(20)
	let nextRequests = 0
	await page.route('**/roster.EmailService/List', async (route) => {
		const body = route.request().postDataJSON() as { after?: string }
		if (body.after && ++nextRequests === 1) {
			await route.fulfill({ status: 503, json: { code: 'unavailable', message: 'Interrupted page' } })
			return
		}
		await route.continue()
	})
	const last = 'last-page@example.com'
	await addresses.locator('input[name=address]').fill(last)
	await addresses.getByRole('button', { name: 'add address', exact: true }).click()
	const retry = addresses.getByRole('button', { name: 'Retry' })
	await expect(retry).toBeVisible()
	await expect(rows).toHaveCount(20)
	await retry.click()
	await expect(rows).toHaveCount(21)
	expect(nextRequests).toBe(2)

	await page.reload()
	await expect(rows).toHaveCount(21)
	const row = rows.filter({ hasText: last })
	await expect(row.getByRole('button', { name: 'confirm', exact: true })).toBeEnabled()
	await row.getByRole('button', { name: 'remove' }).click()
	await expect(row).toHaveCount(0)
	await expect(rows).toHaveCount(20)
	for (const id of ids) await call('EmailService/Erase', { id })
	await signOut(page)
})

test('the HTML employee ID saves a name and photo against the deployment', async ({ page }) => {
	// Multiple card edits, two image writes and sign-out share a software WebGL renderer.
	test.setTimeout(90_000)
	await signIn(page)
	await signedIn(page)
	const scene = page.getByRole('region', { name: 'Your employee ID', exact: true })
	await expect(scene).toHaveAttribute('data-badge-arrived', 'true', { timeout: 30_000 })
	const badge = page.locator('.employee-badge')
	const original = await page.locator('.profile input[name=display_name]').inputValue()
	const locale = await page.locator('.profile input[name=locale]').inputValue()
	await page.mouse.move(page.viewportSize()!.width / 2, page.viewportSize()!.height / 2)
	await expect.poll(async () => JSON.parse(await scene.getAttribute('data-badge-pose') ?? '[]') as number[]).toEqual([0, 0, 0, 0])
	await badge.getByRole('button', { name: 'Edit employee ID display name', exact: true }).click()
	await badge.getByRole('textbox', { name: 'Employee ID display name', exact: true }).fill('Erin on the card')
	await badge.getByRole('textbox', { name: 'Employee ID display name', exact: true }).press('Enter')
	await expect(badge.getByRole('status')).toHaveText('Saved')
	await expect(page.locator('.profile input[name=display_name]')).toHaveValue('Erin on the card')
	await expect(page.locator('.profile input[name=locale]')).toHaveValue(locale)
	const pixel = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==', 'base64')
	await badge.getByLabel('Employee ID photo', { exact: true }).setInputFiles({ name: 'badge.png', mimeType: 'image/png', buffer: pixel })
	// Read by `HolderService/Portrait` and drawn from what it answered: the
	// account page is a front door's, with no listener of roster's to ask.
	await expect(badge.locator('.badge-photo img')).toHaveAttribute('src', /^blob:/)
	await expect(page.locator('.picture img')).toHaveAttribute('src', /^blob:/)
	await expect.poll(() => drawn(badge.locator('.badge-photo img'))).toBeGreaterThan(0)
	await expect.poll(() => drawn(page.locator('.picture img'))).toBeGreaterThan(0)
	await page.mouse.move(page.viewportSize()!.width / 2, page.viewportSize()!.height / 2)
	await badge.locator('.badge-portrait').hover()
	await badge.getByRole('button', { name: 'Remove employee ID photo', exact: true }).click()
	await expect(badge.locator('.badge-photo img')).toHaveCount(0)
	await expect(page.locator('.picture .none')).toHaveText('no picture')
	await badge.getByRole('button', { name: 'Edit employee ID display name', exact: true }).click()
	await badge.getByRole('textbox', { name: 'Employee ID display name', exact: true }).fill(original)
	await badge.getByRole('textbox', { name: 'Employee ID display name', exact: true }).press('Enter')
	await expect(badge.getByRole('status')).toHaveText('Saved')
	await expect(page.locator('.profile input[name=display_name]')).toHaveValue(original)
	await signOut(page)
})

// A picture she picks is kept as roster renders it -- a JPEG, whatever she sent,
// in roster's file store and read back by `HolderService/Portrait`
// -- and taking it away is drawn at once: the page's store keeps a field an
// answer leaves out, so a portrait taken away has to arrive as an empty one.
test('a picture she picks is kept, and taken away again', async ({ page }) => {
	// One pixel of PNG, which is a picture as far as anybody can tell.
	const pixel = Buffer.from(
		'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFBQIAX8jx0gAAAABJRU5ErkJggg==',
		'base64',
	)

	await signIn(page)
	await signedIn(page)
	const picture = page.locator('.picture').first()
	await expect(picture.locator('.none')).toHaveText('no picture')
	// The button is named by its words, which one inside a label is not.
	await expect(picture.getByRole('button', { name: 'another', exact: true })).toBeVisible()
	await picture.scrollIntoViewIfNeeded()
	await expect(picture).toBeInViewport()
	const box = await picture.boundingBox()
	const photoError = page.getByRole('alert').filter({ hasText: 'larger than 2 MiB' })
	await picture.locator('input[type=file]').setInputFiles({
		name: 'oversized.png', mimeType: 'image/png', buffer: Buffer.alloc(2 * 1024 * 1024 + 1),
	})
	await expect(photoError).toBeVisible()
	expect(await picture.boundingBox()).toEqual(box)

	await picture.locator('input[type=file]').setInputFiles({ name: 'erin.png', mimeType: 'image/png', buffer: pixel })
	await expect(picture.locator('img')).toHaveAttribute('src', /^blob:/)
	await expect.poll(() => drawn(picture.locator('img'))).toBeGreaterThan(0)
	await expect(photoError).toHaveCount(0)

	await picture.locator('button', { hasText: 'take it away' }).click()
	await expect(picture.locator('.none')).toHaveText('no picture')
	await expect(picture.locator('img')).toHaveCount(0)
	await signOut(page)
})

// Her banner, beside her picture in *you*: kept by `HolderService/ChangeBanner`
// and read back by `HolderService/Banner`, both through her delegation, and
// drawn from a `blob:` URL of what that answered -- filled, as a person's is.
test('a banner she adds is drawn, and taken away again', async ({ page }) => {
	await signIn(page)
	await signedIn(page)
	const banner = page.locator('.banner')
	await expect(banner).toHaveAttribute('data-drawn', 'filled')
	await expect(banner.getByRole('button', { name: 'take it away', exact: true })).toHaveCount(0)
	await expect(banner.locator('img')).toHaveCount(0)

	await banner.locator('input[type=file]').setInputFiles({ name: 'wide.png', mimeType: 'image/png', buffer: png(48, 16, [200, 40, 40]) })
	await expect(banner.locator('img')).toHaveAttribute('src', /^blob:/)
	await expect.poll(() => drawn(banner.locator('img'))).toBeGreaterThan(0)
	await expect(banner.getByRole('button', { name: 'another', exact: true })).toBeVisible()

	await banner.getByRole('button', { name: 'take it away', exact: true }).click()
	await expect(banner.locator('img')).toHaveCount(0)
	await expect(banner.getByRole('button', { name: 'add a banner', exact: true })).toBeVisible()
	await signOut(page)
})

// What she says of herself beyond her name: a time zone chosen by name, and
// links she adds and takes away, each kept by the save and read back after a
// reload -- with the rest of her profile as it was.
test('she chooses a time zone, and adds a link and removes it', async ({ page }) => {
	await signIn(page)
	await signedIn(page)
	const profile = page.locator('form.profile')
	const locale = await profile.locator('input[name=locale]').inputValue()
	const save = profile.getByRole('button', { name: 'save', exact: true })

	await profile.getByRole('combobox', { name: 'Time zone', exact: true }).click()
	await page.getByRole('combobox', { name: 'Search Time zone' }).fill('Seoul')
	await page.getByRole('option', { name: 'Asia/Seoul' }).click()
	await profile.getByRole('button', { name: 'Add link' }).click()
	await profile.getByRole('textbox', { name: 'link 1 name' }).fill('Blog')
	await profile.getByRole('textbox', { name: 'link 1 address' }).fill('https://erin.example/blog')
	const out = profile.getByRole('group', { name: 'link 1' }).getByRole('link', { name: 'open' })
	await expect(out).toHaveAttribute('rel', 'noopener noreferrer nofollow')
	await Promise.all([page.waitForResponse((r) => r.url().includes('/roster.HolderService/Update') && r.ok()), save.click()])

	await page.reload()
	await signedIn(page)
	await expect(profile.getByRole('combobox', { name: 'Time zone', exact: true })).toHaveText(/Asia\/Seoul/)
	await expect(profile.getByRole('textbox', { name: 'link 1 name' })).toHaveValue('Blog')
	await expect(profile.getByRole('textbox', { name: 'link 1 address' })).toHaveValue('https://erin.example/blog')
	await expect(profile.locator('input[name=locale]')).toHaveValue(locale)

	await profile.getByRole('button', { name: 'Remove link 1' }).click()
	await expect(profile.getByRole('textbox', { name: 'link 1 name' })).toHaveCount(0)
	await Promise.all([page.waitForResponse((r) => r.url().includes('/roster.HolderService/Update') && r.ok()), save.click()])
	await page.reload()
	await signedIn(page)
	await expect(profile.getByRole('button', { name: 'Add link' })).toBeVisible()
	await expect(profile.getByRole('textbox', { name: 'link 1 name' })).toHaveCount(0)
	await expect(profile.getByRole('combobox', { name: 'Time zone', exact: true })).toHaveText(/Asia\/Seoul/)
	await signOut(page)
})

test('a second directory is one button, and the one she arrived through is not offered', async ({ page }) => {
	// The rig gives contoso two connections and erin an identity at one of them,
	// which is the shape an operator with Entra and GitHub has. What this pins is
	// that the page draws a row per **connection** rather than a button per
	// provider: `connect entra` would be a round trip that ends in roster
	// refusing a second identity there, so it is not drawn at all.
	await signIn(page)
	await signedIn(page)

	const ways = page.locator('section', { has: page.getByRole('heading', { name: 'signs in with' }) })
	const entra = ways.locator('tr', { hasText: 'entra' })
	const github = ways.locator('tr', { hasText: 'github' })

	await expect(entra.locator('.mono', { hasText: 'e2e-erin-at-entra' })).toBeVisible()
	await expect(entra.locator('button', { hasText: 'unlink' })).toBeVisible()
	await expect(entra.locator('button', { hasText: 'connect' })).toHaveCount(0)

	await expect(github).toContainText('not connected')
	await expect(github.locator('button', { hasText: 'connect' })).toBeVisible()
	await expect(github.locator('button', { hasText: 'unlink' })).toHaveCount(0)

	// And the password is still a row of its own, above them.
	await expect(ways.locator('tr', { hasText: 'password' })).toBeVisible()

	// A connect that has been to a directory and back lands here with a word for
	// how it went, which the page draws in this section and takes out of the URL
	// -- `account/account_test.go` is where the round trip that produces it is
	// walked; this is the half that is a page.
	await page.goto(`${base}/?link=taken&at=github`)
	await expect(ways.locator('.bad')).toContainText('already a way in for somebody here')
	await expect(page).toHaveURL(`${base}/`)

	await page.goto(`${base}/?link=ok&at=github`)
	await expect(page).toHaveURL(`${base}/`)
	await expect(ways.getByText('github is a way in now')).toHaveCount(0)

	await signOut(page)
})

test('a terminal\'s code is handed to a sign-in through a directory, for the page it comes back to', async ({ page }) => {
	// Somebody not signed in follows a terminal's complete address. A password
	// answers in place and the page keeps the code; a directory leaves the page,
	// so each provider's link hands the code to the account app, which keeps it
	// for the round trip and brings the browser back with it (#767); the
	// directory is sent none of it. The rig's directories answer nobody, so
	// this is the page's half: the link. `account/terminalcode_test.go` walks
	// the round trip.
	await page.goto(`${base}/device?user_code=wdjb-mjht`)
	await expect(page.locator('input[name=password]')).toBeVisible()
	await expect(page).toHaveURL(`${base}/`)

	const providers = page.locator('section.providers')
	await expect(providers.getByRole('link', { name: /entra/ })).toHaveAttribute('href', '/login?connection=entra&user_code=WDJB-MJHT')
	await expect(providers.getByRole('link', { name: /github/ })).toHaveAttribute('href', '/login?connection=github&user_code=WDJB-MJHT')
})

test('she changes her password, which asks for the current one', async ({ page }) => {
	await signIn(page)
	await signedIn(page)

	const next = `${password}-2`
	const form = page.locator('form', { has: page.locator('input[name=next]') })
	await form.locator('input[name=current]').fill('not it')
	await form.locator('input[name=next]').fill(next)
	await form.locator('button[type=submit]').click()
	await expect(page.locator('.bad')).toBeVisible()

	await form.locator('input[name=current]').fill(password)
	await form.locator('input[name=next]').fill(next)
	await form.locator('button[type=submit]').click()
	await expect(form.locator('input[name=next]')).toHaveValue('')
	password = next

	await signOut(page)
	await signIn(page)
	await signedIn(page)
})

// Before the factors below, because after them a password alone does not sign
// her in.
test('an app password is a key minted by the app\'s name, shown once', async ({ page }) => {
	await signIn(page)
	await signedIn(page)

	const form = page.locator('form.app-password')
	await form.locator('input[name=app]').fill('nas')
	await form.locator('select[name=expires]').selectOption('30d')
	await form.locator('button[type=submit]').click()

	// The token, once, with the one method an app password has beside it, and
	// the day it stops.
	await expect(page.locator('.secret code')).toHaveText(/^rt_/)
	const row = page.locator('tr', { has: page.locator('td', { hasText: 'nas' }) })
	await expect(row).toBeVisible()
	await expect(row.locator('td.mono')).toHaveText('/roster.MeService/Get')
	// A key of roster's, which says no app beside its name.
	await expect(row.locator('td').nth(1)).toHaveText('')
	await expect(row.locator('td').nth(3)).toHaveText(/^\d{4}-\d{2}-\d{2}$/)

	// And revoked from the same list.
	await row.locator('button', { hasText: 'revoke' }).click()
	await expect(row).toHaveCount(0)

	await signOut(page)
})

test('an authenticator app counts once it is proved, and is asked for at the next sign-in', async ({ page }) => {
	await signIn(page)
	await signedIn(page)

	const enrol = page.locator('form', { has: page.locator('select[name=kind]') })
	await enrol.locator('select[name=kind]').selectOption('totp')
	await enrol.locator('input[name=name]').fill('phone')
	await enrol.locator('button[type=submit]').click()

	const uri = await page.locator('code', { hasText: 'otpauth://' }).textContent()
	expect(uri).toContain('otpauth://totp/')

	// Proved with this step's code; the sign-in below uses the next one,
	// because a step that was spent is not accepted twice.
	await page.locator('input[placeholder="the code it shows"]').fill(totp(uri ?? ''))
	await page.locator('button', { hasText: 'prove' }).click()
	await expect(page.locator('code', { hasText: 'otpauth://' })).toHaveCount(0)
	await expect(page.locator('td', { hasText: 'authenticator app' })).toBeVisible()

	await signOut(page)
	await signIn(page)
	await expect(page.locator('input[name=code]')).toBeVisible()
	await page.locator('input[name=code]').fill('000000')
	await page.locator('button', { hasText: 'continue' }).click()
	// A wrong code costs the first form again: one attempt per password.
	await expect(page.locator('.bad')).toBeVisible()
	await expect(page.locator('input[name=password]')).toBeVisible()

	await signIn(page)
	await page.locator('input[name=code]').fill(totp(uri ?? '', new Date(), 1))
	await page.locator('button', { hasText: 'continue' }).click()
	await signedIn(page)

	// And off again, so the key below is asked for on its own.
	await page.locator('tr', { hasText: 'authenticator app' }).locator('button', { hasText: 'remove' }).click()
	await expect(page.locator('td', { hasText: 'authenticator app' })).toHaveCount(0)
	await signOut(page)
	await signIn(page)
	await signedIn(page)
})

test('a security key is enrolled by the ceremony, and the page asks for that key', async ({ page, context }) => {
	// A virtual authenticator, so the ceremony is the browser's real one with
	// nobody touching a key.
	const cdp = await context.newCDPSession(page)
	await cdp.send('WebAuthn.enable')
	await cdp.send('WebAuthn.addVirtualAuthenticator', {
		options: {
			protocol: 'ctap2',
			transport: 'internal',
			hasResidentKey: true,
			hasUserVerification: true,
			isUserVerified: true,
			automaticPresenceSimulation: true,
		},
	})

	await signIn(page)
	await signedIn(page)

	const enrol = page.locator('form', { has: page.locator('select[name=kind]') })
	await enrol.locator('select[name=kind]').selectOption('webauthn')
	await enrol.locator('input[name=name]').fill('yubi')
	await enrol.locator('button[type=submit]').click()
	await expect(page.getByRole('row').filter({ hasText: 'security key' })).toContainText('yubi')
	await expect(page.locator('td', { hasText: 'security key' })).toBeVisible()

	await signOut(page)
	await signIn(page)
	const key = page.locator('button', { hasText: 'use your security key (yubi)' })
	await expect(key).toBeVisible()
	await expect(page.locator('input[name=code]')).toHaveCount(0)
	await key.click()
	await signedIn(page)
})

// A sign-out that could not clear this browser's copy of what somebody saw
// says so, rather than leave them believing nothing of it is here: the mirror
// was moved on by another page, as a later deploy's would, so the forget
// cannot reach it. grace, whom nothing above changes.
test('a sign-out that leaves what was seen on this browser says so', async ({ page }) => {
	await page.goto(base)
	await page.locator('input[name=alias]').fill('grace')
	await page.locator('input[name=password]').fill(process.env['E2E_GRACE_PASSWORD'] ?? '')
	await page.locator('form button[type=submit]', { hasText: 'sign in' }).click()
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toBeVisible()
	await expect.poll(() => mirrors(page)).toHaveLength(1)
	const [theirs = ''] = await mirrors(page)
	await expect.poll(() => kept(page, theirs)).toBeGreaterThan(0)

	await movedOn(page, theirs)
	await page.getByRole('button', { name: 'sign out', exact: true }).click()

	await expect(page.getByRole('alert')).toContainText('this browser still holds what you saw here')
	await expect(page.locator('input[name=password]')).toBeVisible()
})

// ivan, whom the script made with no way in and invited (#709): the link
// signs him in, the page says above the rest that he cannot come back yet,
// and a password of his own both ends that and spends the link for good.
test('an invitation signs somebody in once, until they set a way of their own', async ({ page }) => {
	const invitation = process.env['E2E_INVITATION'] ?? ''
	test.skip(invitation === '', 'the script invites nobody')
	const banner = page.locator('section').filter({ has: page.getByRole('heading', { name: 'you cannot sign in again yet', exact: true }) })

	await page.goto(invitation)
	await expect(page.getByRole('heading', { name: 'You are invited' })).toBeVisible()
	await page.getByRole('button', { name: 'sign me in' }).click()
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toBeVisible()
	await expect(page.locator('code', { hasText: 'ivan' }).first()).toBeVisible()
	await expect(banner).toBeVisible()

	const form = page.locator('form', { has: page.locator('input[name=next]') })
	await expect(form.locator('input[name=current]')).toHaveCount(0)
	await form.locator('input[name=next]').fill('ivan arrived by a link once')
	await form.locator('button[type=submit]').click()
	await expect(banner).toHaveCount(0)

	await page.getByRole('button', { name: 'sign out', exact: true }).click()
	await page.goto(invitation)
	await page.getByRole('button', { name: 'sign me in' }).click()
	await expect(page.getByRole('heading', { name: 'This invitation is not one, or is no longer' })).toBeVisible()
})

// judy, of wingtip, which says a password signs nobody in without a second
// factor (#760), and who has a password and nothing else: her first sign-in
// sets an authenticator app up, with a QR code the page draws itself, and its
// first code signs her in, past the recovery codes the set-up handed (wingtip
// lets its people keep a set). The next sign-in is her password and then its
// code.
test('where the tenant asks for a second factor, somebody with none sets one up in the sign-in', async ({ page }) => {
	const wingtip = process.env['E2E_WINGTIP'] ?? ''
	test.skip(wingtip === '', 'the script stands up no tenant that asks for a second factor')
	const away: string[] = []
	page.on('request', (r) => {
		const u = new URL(r.url())
		if (u.protocol.startsWith('http') && u.origin !== new URL(wingtip).origin) away.push(r.url())
	})
	const first = async (): Promise<void> => {
		await page.goto(wingtip)
		await page.locator('input[name=alias]').fill('judy')
		await page.locator('input[name=password]').fill(process.env['E2E_JUDY_PASSWORD'] ?? '')
		await page.locator('form button[type=submit]', { hasText: 'sign in' }).click()
	}

	await first()
	await expect(page.locator('svg[data-qr]')).toBeVisible()
	const seed = ((await page.locator('.sign-in code').textContent()) ?? '').trim()
	expect(seed).toMatch(/^[A-Z2-7]+$/)
	const uri = `otpauth://totp/judy?secret=${seed}`

	// This step's code: nothing has spent it.
	await page.locator('input[name=code]').fill(totp(uri))
	await page.locator('button', { hasText: 'continue' }).click()
	await expect(page.getByLabel('your recovery codes')).toBeVisible()
	await page.getByRole('button', { name: 'I have kept them', exact: true }).click()
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toBeVisible()
	await expect(page.locator('td', { hasText: 'authenticator app' })).toBeVisible()
	await expect(page.getByText('this organisation asks for an authenticator app')).toHaveCount(0)

	await page.getByRole('button', { name: 'sign out', exact: true }).click()
	await first()
	await expect(page.locator('input[name=code]')).toBeVisible()
	await expect(page.locator('svg[data-qr]')).toHaveCount(0)
	// The next step's code, since this one was spent by the set-up.
	await page.locator('input[name=code]').fill(totp(uri, new Date(), 1))
	await page.locator('button', { hasText: 'continue' }).click()
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toBeVisible()

	// The seed went to no other origin.
	expect(away).toEqual([])
})

// lena, of wingtip, which also lets its people keep recovery codes (#760): her
// first sign-in sets an app up, and once its first code is right -- not
// before -- shows her ten codes, said to replace any set she had, before it
// goes on. The account page then lists the set and offers no other. She signs
// out, and signs in with her password and one code in place of the app's.
// That code does not work a second time.
test('where the tenant lets its people keep recovery codes, the sign-in that sets an app up hands a set', async ({ page }) => {
	const wingtip = process.env['E2E_WINGTIP'] ?? ''
	test.skip(wingtip === '', 'the script stands up no tenant that lets its people keep recovery codes')
	const first = async (): Promise<void> => {
		await page.goto(wingtip)
		await page.locator('input[name=alias]').fill('lena')
		await page.locator('input[name=password]').fill(process.env['E2E_LENA_PASSWORD'] ?? '')
		await page.locator('form button[type=submit]', { hasText: 'sign in' }).click()
	}

	await first()
	await expect(page.locator('svg[data-qr]')).toBeVisible()
	const list = page.getByLabel('your recovery codes')
	await expect(list).toHaveCount(0)
	const seed = ((await page.locator('.sign-in code').textContent()) ?? '').trim()
	await page.locator('input[name=code]').fill(totp(`otpauth://totp/lena?secret=${seed}`))
	await page.locator('button', { hasText: 'continue' }).click()

	await expect(list).toBeVisible()
	const codes = ((await list.textContent()) ?? '').split('\n').map((c) => c.trim()).filter((c) => c !== '')
	expect(codes).toHaveLength(10)
	for (const c of codes) expect(c).toMatch(/^[a-z2-7]{5}-[a-z2-7]{5}$/)
	await expect(page.getByText('These replace any recovery codes you had before.')).toBeVisible()
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toHaveCount(0)
	await page.getByRole('button', { name: 'I have kept them', exact: true }).click()

	await expect(page.getByRole('heading', { name: 'you', exact: true })).toBeVisible()
	await expect(page.locator('td', { hasText: 'recovery codes' })).toBeVisible()
	await expect(page.getByRole('button', { name: 'make recovery codes', exact: true })).toHaveCount(0)

	const withCode = async (code: string): Promise<void> => {
		await page.getByRole('button', { name: 'sign out', exact: true }).click()
		await first()
		await expect(page.locator('input[name=code]')).toBeVisible()
		await page.getByRole('button', { name: 'use a recovery code', exact: true }).click()
		await page.locator('input[name=recovery]').fill(code)
		await page.locator('button', { hasText: 'continue' }).click()
	}

	await withCode(codes[0] ?? '')
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toBeVisible()

	// Spent, it is a wrong answer: the attempt ends, and the page is back at
	// the first form.
	await withCode(codes[0] ?? '')
	await expect(page.getByText('no', { exact: true })).toBeVisible()
	await expect(page.locator('input[name=password]')).toBeVisible()
	await expect(page.getByRole('heading', { name: 'you', exact: true })).toHaveCount(0)
})
