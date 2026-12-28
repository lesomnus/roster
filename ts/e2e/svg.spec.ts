import { expect, test, type Page } from '@playwright/test'

import { drawn } from './drawn.js'

// An SVG as a picture (#783), at a console: picked as a banner, sent as it
// was picked, kept as roster wrote it again, and drawn by an `img` from the
// route, which answers it as `image/svg+xml` with the pictures' policy; and
// one that holds a script refused, the finding shown where a refusal is.
//
// The consoles have no way of cropping a picture yet, so the crop is asked
// of the call as a page would, and the route answers what it made.

const base = process.env['E2E_CONSOLE'] ?? 'http://127.0.0.1:18072/'
const operator = process.env['E2E_OPS_USER'] ?? 'admin'
const password = process.env['E2E_OPS_PASSWORD'] ?? ''
const headers = { 'Connect-Protocol-Version': '1' }

const policy = "default-src 'none'; style-src 'unsafe-inline'; sandbox"

const drawing = `<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 100">
  <title>A mark</title>
  <rect width="300" height="100" fill="#2050c0"/>
  <circle cx="150" cy="50" r="40" fill="#f0c020"/>
</svg>`

const running = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 100">
<script>alert(document.domain)</script>
</svg>`

async function signIn(page: Page): Promise<void> {
	await page.goto(base)
	await page.locator('input[name=alias]').fill(operator)
	await page.locator('input[name=password]').fill(password)
	await page.getByRole('button', { name: 'sign in', exact: true }).click()
	await expect(page.locator('nav .who')).toHaveText(operator)
}

test('at a console, an SVG is kept as a banner, drawn from its route with the policy, and one that runs is refused', async ({ page }) => {
	test.setTimeout(90_000)
	await signIn(page)
	const added = await page.request.post(new URL('/roster.HolderService/Add', base).href, {
		data: { tenant: { alias: 'contoso' }, alias: 'svg-person', name: 'SVG person' }, headers,
	})
	expect(added.ok(), await added.text()).toBe(true)

	await page.goto(new URL('/tenant/@contoso/holder/svg-person', base).href)
	const banner = page.locator('section.profile .banner')
	const img = banner.locator('img')

	let chooser = page.waitForEvent('filechooser')
	const manage = page.getByRole('button', { name: 'Manage profile images' })
	const upload = page.getByRole('button', { name: 'Upload banner' })
	const editor = page.getByRole('dialog', { name: 'Edit banner' })
	const save = editor.getByRole('button', { name: 'Save' })
	await manage.click()
	await upload.click()
	await (await chooser).setFiles({ name: 'mark.svg', mimeType: 'image/svg+xml', buffer: Buffer.from(drawing) })
	await save.click()
	await expect(img).toHaveAttribute('src', /\/banners\/[0-9a-f-]{36}\?v=sha256%3A[0-9a-f]{64}$/)
	await expect.poll(() => drawn(img)).toBe(300)
	const at = new URL((await img.getAttribute('src'))!, page.url()).href
	const res = await page.request.get(at)
	expect(res.status()).toBe(200)
	expect(res.headers()['content-type']).toBe('image/svg+xml')
	expect(res.headers()['content-security-policy']).toBe(policy)
	const kept = await res.text()
	expect(kept.startsWith('<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 100" width="300" height="100">')).toBe(true)
	expect(kept).not.toContain('<title>')

	// A crop of it, a third turned a quarter, asked of the call.
	const got = await page.request.post(new URL('/roster.HolderService/Get', base).href, {
		data: { ref: { slug: { tenant: { alias: 'contoso' }, alias: 'svg-person' } } }, headers,
	})
	expect(got.ok(), await got.text()).toBe(true)
	const v = await got.json() as { id: string; dateUpdated: string }
	const cropped = await page.request.post(new URL('/roster.HolderService/ChangeBanner', base).href, {
		data: { ref: { id: v.id }, dateUpdated: v.dateUpdated, crop: { left: 1 / 3, right: 1 / 3, rotation: 90 } }, headers,
	})
	expect(cropped.ok(), await cropped.text()).toBe(true)
	await page.reload()
	await expect(img).not.toHaveAttribute('src', new URL(at).pathname + new URL(at).search)
	await expect.poll(() => drawn(img)).toBe(100)
	const again = await page.request.get(new URL((await img.getAttribute('src'))!, page.url()).href)
	expect(again.headers()['content-type']).toBe('image/svg+xml')
	expect(again.headers()['content-security-policy']).toBe(policy)
	expect(await again.text()).toContain('rotate(90)')

	// Reopen the server-side crop, then reset to the full vector original.
	await manage.click()
	await page.getByRole('button', { name: 'Edit banner' }).click()
	await expect(editor.getByRole('slider', { name: 'Rotate' })).toHaveValue('90')
	await editor.getByRole('button', { name: 'Reset' }).click()
	await save.click()
	await expect.poll(() => drawn(img)).toBe(300)

	// One that runs is refused, and the finding is shown.
	chooser = page.waitForEvent('filechooser')
	await upload.click()
	await (await chooser).setFiles({ name: 'runs.svg', mimeType: 'image/svg+xml', buffer: Buffer.from(running) })
	await save.click()
	await expect(page.getByRole('alert').filter({ hasText: 'line 2: a <script> element, which runs' })).toBeVisible()
	await expect.poll(() => drawn(img)).toBe(300)
})
