import { expect, test, type Page } from '@playwright/test'

import { drawn } from './drawn.js'
import { png } from './png.js'

// A holder's banner at the consoles (#769): drawn on their page above the
// profile's header, from the route on the page's own listener at the digest
// the row holds, and changed there by whoever may `ChangeBanner`. A person's
// is drawn filled and an app's whole, which the element says (`data-drawn`).
// A caller whose role shows faces and not banners is drawn none, and nothing
// is asked for one.
//
// The account page's is `account.spec.ts`'s, since erin's way in changes as
// that spec goes, and the sandbox's is `sandbox.spec.ts`'s.

const base = process.env['E2E_CONSOLE'] ?? 'http://127.0.0.1:18072/'
const operator = process.env['E2E_OPS_USER'] ?? 'admin'
const password = process.env['E2E_OPS_PASSWORD'] ?? ''
const user = process.env['E2E_USER'] ?? 'http://localhost:18052/'
const olga = process.env['E2E_OLGA_PASSWORD'] ?? ''
const headers = { 'Connect-Protocol-Version': '1' }

async function signIn(page: Page): Promise<void> {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)
}

/** digestOf is the digest of the banner's variant on `alias`'s row of contoso, as roster holds it. */
async function digestOf(page: Page, alias: string): Promise<string | undefined> {
	const got = await page.request.post(new URL('/roster.HolderService/Get', base).href, {
		data: { ref: { slug: { tenant: { alias: 'contoso' }, alias } } }, headers,
	})
	expect(got.ok(), await got.text()).toBe(true)
	const v = await got.json() as { banner?: { variants?: { file?: { ref?: { digest?: string } } }[] } }

	return v.banner?.variants?.[0]?.file?.ref?.digest || undefined
}

test('at a console, a banner is added to somebody\'s page, replaced, and taken away', async ({ page }) => {
	test.setTimeout(90_000)
	await signIn(page)
	const added = await page.request.post(new URL('/roster.HolderService/Add', base).href, {
		data: { tenant: { alias: 'contoso' }, alias: 'banner-person', name: 'Banner person' }, headers,
	})
	expect(added.ok(), await added.text()).toBe(true)

	await page.goto(new URL('/tenant/@contoso/holder/banner-person', base).href)
	const banner = page.locator('section.profile .banner')
	await page.getByRole('button', { name: 'Manage profile images' }).click()
	const images = page.getByRole('dialog', { name: 'Profile images' })
	const add = images.getByRole('button', { name: 'Upload banner' })
	const editor = page.getByRole('dialog', { name: 'Edit banner' })
	const away = images.getByRole('button', { name: 'Erase banner' })
	const img = banner.locator('img')
	await expect(add).toBeVisible()
	await expect(away).toHaveCount(0)
	await expect(img).toHaveCount(0)

	// A PNG with transparency, kept with it as a WebP, and drawn from the
	// route at the digest the row holds.
	let chooser = page.waitForEvent('filechooser')
	await add.click()
	await (await chooser).setFiles({ name: 'wide.png', mimeType: 'image/png', buffer: png(48, 16, [200, 40, 40]) })
	await editor.getByRole('button', { name: 'Save' }).click()
	await expect(banner).toHaveAttribute('data-drawn', 'filled')
	await expect(img).toHaveAttribute('src', /\/banners\/[0-9a-f-]{36}\?v=sha256%3A[0-9a-f]{64}$/)
	await expect.poll(() => drawn(img)).toBeGreaterThan(0)
	const first = (await img.getAttribute('src'))!
	const digest = await digestOf(page, 'banner-person')
	expect(digest).toBeDefined()
	expect(first.endsWith(`?v=${encodeURIComponent(digest!)}`)).toBe(true)
	const res = await page.request.get(new URL(first, page.url()).href)
	expect(res.status()).toBe(200)
	expect(res.headers()['content-type']).toBe('image/webp')
	await expect(images.getByRole('button', { name: 'Edit banner' })).toBeEnabled()
	await expect(away).toBeVisible()

	// Another replaces it.
	chooser = page.waitForEvent('filechooser')
	await add.click()
	await (await chooser).setFiles({ name: 'other.png', mimeType: 'image/png', buffer: png(48, 16, [40, 40, 200]) })
	await editor.getByRole('button', { name: 'Save' }).click()
	await expect(img).not.toHaveAttribute('src', first)
	await expect.poll(() => drawn(img)).toBeGreaterThan(0)
	expect(await digestOf(page, 'banner-person')).not.toBe(digest)

	// And taking it away leaves no image and the one control.
	await away.click()
	await expect(img).toHaveCount(0)
	await expect(add).toBeVisible()
	await expect(away).toHaveCount(0)
	expect(await digestOf(page, 'banner-person')).toBeUndefined()
})

// An app is a holder labelled `roster.app` (`docs/apps.md`): the rig installs
// loft into contoso, and its banner is its name as it is drawn, so all of it.
test('at a console, an app\'s banner is drawn whole and a person\'s filled', async ({ page }) => {
	await signIn(page)
	await page.goto(new URL('/tenant/@contoso/holder/loft', base).href)
	await expect(page.locator('section.profile .banner')).toHaveAttribute('data-drawn', 'whole')
	await page.goto(new URL('/tenant/@contoso/holder/erin', base).href)
	await expect(page.locator('section.profile .banner')).toHaveAttribute('data-drawn', 'filled')
})

// olga's role names `HolderService/Get` and `/Portrait` and not `/Banner`
// (`scripts/e2e.sh`), and pia has a banner: olga is drawn pia's page without
// it, and her browser asks for none, by the route or by the call.
test('a caller whose role shows faces and not banners is drawn no banner, and asks for none', async ({ page, browser }) => {
	test.setTimeout(90_000)
	await signIn(page)
	const got = await page.request.post(new URL('/roster.HolderService/Get', base).href, {
		data: { ref: { slug: { tenant: { alias: 'contoso' }, alias: 'pia' } } }, headers,
	})
	expect(got.ok(), await got.text()).toBe(true)
	const pia = await got.json() as { id: string; dateUpdated: string }
	const changed = await page.request.post(new URL('/roster.HolderService/ChangeBanner', base).href, {
		data: { ref: { id: pia.id }, dateUpdated: pia.dateUpdated, image: png(48, 16, [40, 160, 40]).toString('base64') }, headers,
	})
	expect(changed.ok(), await changed.text()).toBe(true)
	expect(await digestOf(page, 'pia')).toBeDefined()

	const theirs = await browser.newContext()
	const p = await theirs.newPage()
	const asked: string[] = []
	p.on('request', (r) => {
		const u = r.url()
		if (u.includes('/banners/') || u.endsWith('/roster.HolderService/Banner')) asked.push(u)
	})
	await p.goto(user)
	await p.locator('input[name=alias]').fill('olga')
	await p.locator('input[name=password]').fill(olga)
	await p.locator('button[type=submit]', { hasText: 'sign in' }).click()
	await expect(p.locator('nav .who')).toHaveText('olga')
	await p.goto(new URL('holders/pia', user).href)
	const profile = p.locator('section.profile')
	await expect(p).toHaveURL(/\/holder\/pia$/)
	await expect(profile.locator('.holder-profile-identity small')).toHaveText('pia')
	await expect(p.getByRole('button', { name: 'Manage profile images' })).toHaveCount(0)
	await expect(p.getByRole('navigation').getByRole('button', { name: 'roles', exact: true })).toBeDisabled()
	await expect(profile.locator('.profile-picture-circle')).toBeVisible()
	await expect(profile.locator('.banner')).toHaveCount(0)
	expect(asked).toEqual([])
	await theirs.close()
})
