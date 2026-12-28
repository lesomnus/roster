import { expect, test } from '@playwright/test'
import { operators } from './operators.js'

test('operators and their roles and audit trail stay on the control plane', async ({ page }) => {
	test.setTimeout(90_000)
	await operators(page, process.env['E2E_CONSOLE']!, process.env['E2E_OPS_USER'] ?? 'admin', process.env['E2E_OPS_PASSWORD']!)
})

test('the operator endpoint requires a session', async ({ request }) => {
	const url = new URL('/control/roster.HolderService/List', process.env['E2E_CONSOLE'])
	const response = await request.post(url.href, { data: {} })
	expect(response.status()).toBe(401)
})

test('both listeners serve the same console bundle and name their own authentication realm', async ({ request }) => {
	const bundle = async (origin: string, mode: 'operator' | 'tenant') => {
		const config = await request.get(new URL('/console-config.json', origin).href)
		expect(config.headers()['cache-control']).toBe('no-store')
		expect(await config.json()).toEqual({ mode })
		const html = await (await request.get(origin)).text()
		const path = html.match(/<script[^>]+src="([^"]+)"/)?.[1]
		expect(path).toMatch(/^\/assets\/.+\.js$/)
		const script = await request.get(new URL(path!, origin).href)
		expect(script.ok()).toBe(true)
		return { html, script: await script.body() }
	}
	const operator = await bundle(process.env['E2E_CONSOLE']!, 'operator')
	const tenant = await bundle(process.env['E2E_USER']!, 'tenant')
	expect(tenant.html).toBe(operator.html)
	expect(tenant.script.equals(operator.script)).toBe(true)
})

test('unknown console mode does not open either login flow', async ({ page }) => {
	const calls: string[] = []
	page.on('request', req => { if (req.url().includes('/roster.')) calls.push(req.url()) })
	await page.route('**/console-config.json', route => route.fulfill({ json: { mode: 'unknown' } }))
	await page.goto(process.env['E2E_CONSOLE']!)
	await expect(page.getByRole('alert')).toContainText('Could not load the console configuration')
	await expect(page.locator('input[name=alias]')).toHaveCount(0)
	expect(calls).toEqual([])
})
