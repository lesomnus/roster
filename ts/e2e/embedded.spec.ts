import { expect, test } from '@playwright/test'

test('an app in a worker installs its role, forgets a member and reopens empty', async ({ page }) => {
	test.setTimeout(120_000)
	const url = process.env['E2E_EMBEDDED']
	if (!url) throw new Error('Run the Wasm suite through scripts/e2e.sh')
	await page.goto(url)
	// The worker sends its exit code last. Include every message in a failure
	// so the error from roster is visible directly in the CI log.
	await expect(page.getByRole('status')).not.toHaveText('Running Album…', { timeout: 90_000 })
	expect(await page.locator('li, output').allTextContents()).toEqual([
		"Album can read Kim's name. Disable returned PermissionDenied.",
		'Closed and reopened empty',
		'Worker exited with code 0',
	])
})
