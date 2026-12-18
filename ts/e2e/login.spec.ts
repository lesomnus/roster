import { expect, test, type Page } from '@playwright/test'

// The Login App's page, in a browser, against nothing.
//
// # Why this exists, and why it needs no deployment
//
// Every other gate on this page is blind to it. `scripts/test.sh` type-checks
// and bundles; `scripts/hydra.sh` walks a whole OAuth flow through a real Hydra
// with **curl**, so no React runs at all. Between them, `ts/login/main.tsx`
// could throw on load and every one of them would stay green -- which is the
// sentence at the top of `scripts/e2e.sh`, about the three defects it found on
// its first run.
//
// And it needs nothing stood up, because `ts/vite.login.ts` is the app made up:
// four people, one of them with a second factor, one asked to set one up and
// one with recovery codes beside an app, two providers, and the same
// three status codes `frontdoor` answers. What that fake cannot check is anything about roster or
// Hydra, and nothing here tries to -- `login/login_test.go` and
// `scripts/hydra.sh` are where that lives. This checks the **page**: that the
// form posts what the app reads, that a second factor is asked for and drawn
// from what the server said rather than from a label, and that the consent
// screen is a screen.

const base = process.env['E2E_LOGIN'] ?? 'http://127.0.0.1:18101'
const password = 'correct horse battery staple'

/** A flow always starts where Hydra would have sent the browser. */
async function begin(page: Page): Promise<void> {
	await page.goto(`${base}/login?login_challenge=sandbox`)
	await expect(page.locator('input[name=password]')).toBeVisible()
}

async function first(page: Page, who: string, secret = password): Promise<void> {
	await page.locator('input[name=alias]').fill(who)
	await page.locator('input[name=password]').fill(secret)
	await page.locator('form button[type=submit]', { hasText: 'sign in' }).click()
}

test('the page draws, and a wrong password is refused', async ({ page }) => {
	await begin(page)

	// The brand comes from `/flow`, which is the one thing this page asks the
	// app for: it may not ask Hydra and the app may.
	await expect(page.getByRole('heading', { name: 'Contoso' })).toBeVisible()

	await first(page, 'erin', 'not it')
	await expect(page.locator('.bad')).toBeVisible()
	await expect(page.locator('input[name=password]')).toBeVisible()
})

test('a password alone finishes it for somebody with no second factor', async ({ page }) => {
	await begin(page)
	await first(page, 'erin')

	// The consent screen, which is where `POST /accept` sent her -- so getting
	// here at all is the last hop having worked.
	await expect(page.getByRole('button', { name: 'allow' })).toBeVisible()
	await expect(page.getByText('who you are')).toBeVisible()
})

test('and the second form is asked for somebody who has one', async ({ page }) => {
	await begin(page)
	await first(page, 'frank')

	// Drawn from what the server said is left to prove, and not from a label
	// it sent: the page is told `totp` and decides what to call it.
	const code = page.locator('input[name=code]')
	await expect(code).toBeVisible()
	await expect(page.getByRole('button', { name: 'allow' })).toHaveCount(0)

	// One attempt per first form: a wrong code sends her back to the password,
	// where the lockout counts.
	await code.fill('000000')
	await page.locator('form button[type=submit]', { hasText: 'continue' }).click()
	await expect(page.locator('input[name=password]')).toBeVisible()
	await expect(page.locator('.bad')).toBeVisible()

	await first(page, 'frank')
	await page.locator('input[name=code]').fill('123456')
	await page.locator('form button[type=submit]', { hasText: 'continue' }).click()

	await expect(page.getByRole('button', { name: 'allow' })).toBeVisible()
})

// Where the tenant asks for a second factor and somebody has none (#760):
// grace, whose first form is answered `enrol`. The page sets an authenticator
// app up in place of the second form, with a QR code it draws itself, and the
// app's first code finishes the sign-in; a wrong one is the first form again.
// The set-up's answer carries recovery codes, which the page shows once the
// first code is right, and not before, and goes on from their button.
test('somebody with no second factor where one is asked for sets an app up in the sign-in', async ({ page }) => {
	const away: string[] = []
	page.on('request', (r) => {
		const u = new URL(r.url())
		if (u.protocol.startsWith('http') && u.origin !== new URL(base).origin) away.push(r.url())
	})
	await begin(page)
	await first(page, 'grace')

	const code = page.locator('input[name=code]')
	await expect(code).toBeVisible()
	await expect(page.locator('svg[data-qr]')).toBeVisible()
	await expect(page.getByText('JBSWY3DPEHPK3PXP')).toBeVisible()
	await expect(page.getByText('none can be offered here')).toHaveCount(0)

	const list = page.getByLabel('your recovery codes')
	await expect(list).toHaveCount(0)
	await code.fill('000000')
	await page.locator('form button[type=submit]', { hasText: 'continue' }).click()
	await expect(page.locator('input[name=password]')).toBeVisible()
	await expect(page.locator('.bad')).toBeVisible()
	await expect(list).toHaveCount(0)

	await first(page, 'grace')
	await page.locator('input[name=code]').fill('123456')
	await page.locator('form button[type=submit]', { hasText: 'continue' }).click()
	await expect(list).toContainText('sand0-gr0ce')
	await expect(page.getByText('These replace any recovery codes you had before.')).toBeVisible()
	await expect(page.getByRole('button', { name: 'allow' })).toHaveCount(0)
	await page.getByRole('button', { name: 'I have kept them', exact: true }).click()
	await expect(page.getByRole('button', { name: 'allow' })).toBeVisible()

	// The QR code was made here: the seed went to no other origin.
	expect(away).toEqual([])
})

// Recovery codes kept beside an app (#760): heidi's second form offers the
// codes last, under the code's form, as one quiet control that swaps the field
// for one that takes a code; a right one finishes the sign-in.
test('a recovery code is taken in place of the app where the answer offers one', async ({ page }) => {
	await begin(page)
	await first(page, 'heidi')

	await expect(page.locator('input[name=code]')).toBeVisible()
	const use = page.getByRole('button', { name: 'use a recovery code' })
	await expect(use).toBeVisible()
	await use.click()

	const kept = page.locator('input[name=recovery]')
	await expect(kept).toBeVisible()
	await expect(kept).toHaveAttribute('autocomplete', 'off')
	await expect(kept).toHaveAttribute('autocapitalize', 'none')
	await expect(kept).toHaveAttribute('spellcheck', 'false')
	await expect(page.locator('input[name=code]')).toHaveCount(0)

	await kept.fill('ABCDE FGHIJ')
	await page.locator('form button[type=submit]', { hasText: 'continue' }).click()
	await expect(page.getByRole('button', { name: 'allow' })).toBeVisible()
})

// Asked to prove who they are again, somebody already signed in is asked their
// authenticator app by itself (`login/amr.go`, #757). `ts/vite.login.ts` says
// so for `login_challenge=again`, as frank, whose code is `123456`.
test('asked again, somebody signed in is asked a code by itself, and a wrong one says so', async ({ page }) => {
	await page.goto(`${base}/login?login_challenge=again`)

	// Named, and asked the code and nothing else: no password field.
	await expect(page.getByRole('heading', { name: 'prove it is you' })).toBeVisible()
	await expect(page.getByText('Frank Example')).toBeVisible()
	await expect(page.locator('input[name=password]')).toHaveCount(0)

	const code = page.locator('input[name=code]')
	await expect(code).toBeFocused()
	await expect(code).toHaveAttribute('inputmode', 'numeric')
	await expect(code).toHaveAttribute('autocomplete', 'one-time-code')

	// A wrong code is said, and the field is still there for another.
	await code.fill('000000')
	await page.locator('form button[type=submit]', { hasText: 'continue' }).click()
	await expect(page.locator('.bad')).toBeVisible()
	await expect(code).toBeVisible()

	// And a right one goes where the app says, which is the consent screen.
	const answered = page.waitForRequest((req) => req.method() === 'POST' && new URL(req.url()).pathname === '/again')
	await code.fill('123456')
	await page.locator('form button[type=submit]', { hasText: 'continue' }).click()
	expect((await answered).postDataJSON()).toEqual({ kind: 'totp', name: 'phone', secret: '123456' })
	await expect(page.getByRole('button', { name: 'allow' })).toBeVisible()
})

test('and another way is the ordinary sign-in', async ({ page }) => {
	await page.goto(`${base}/login?login_challenge=again`)
	await expect(page.locator('input[name=code]')).toBeVisible()

	await page.getByRole('button', { name: 'another way' }).click()
	await expect(page.locator('input[name=password]')).toBeVisible()
	await expect(page.getByRole('link', { name: 'sign in with entra' })).toBeVisible()
	await expect(page.locator('input[name=code]')).toHaveCount(0)

	// Nothing about that road changes: the password, then the code.
	await first(page, 'frank')
	await page.locator('input[name=code]').fill('123456')
	await page.locator('form button[type=submit]', { hasText: 'continue' }).click()
	await expect(page.getByRole('button', { name: 'allow' })).toBeVisible()
})

// A door whose role in its tenant does not hold `VouchService/Verify` answers
// `/again` 403, which `ts/vite.login.ts` answers to `999999`: the ordinary
// sign-in, with a line saying a code by itself is not taken here, and not the
// screen that says the login is not working.
test('and a door that takes no code by itself draws the ordinary sign-in and says so', async ({ page }) => {
	await page.goto(`${base}/login?login_challenge=again`)
	await page.locator('input[name=code]').fill('999999')
	await page.locator('form button[type=submit]', { hasText: 'continue' }).click()

	await expect(page.getByText('a code by itself is not taken here; sign in another way')).toBeVisible()
	await expect(page.locator('input[name=password]')).toBeVisible()
	await expect(page.getByRole('heading', { name: 'this login is not working' })).toHaveCount(0)
})

test('the operator\'s providers are drawn, and one leaves for it', async ({ page }) => {
	await begin(page)

	// Drawn from what the app read out of roster, which the fake stands in for.
	// The page is told a name and decides what to call the button.
	const entra = page.getByRole('link', { name: 'sign in with entra' })
	await expect(entra).toBeVisible()
	await expect(page.getByRole('link', { name: 'sign in with github' })).toBeVisible()

	// The challenge travels on the link, because the round trip comes back to
	// the connection's `/callback` and has to find the flow it belongs to.
	await expect(entra).toHaveAttribute('href', /login_challenge=sandbox.*connection=entra/)

	// And it goes somewhere. The directory's own screen is not the sandbox's to
	// have, so what stands in says which hop is missing -- and this asserts the
	// **order**, which is the thing the page teaches wrong when the stand-in is
	// a bare redirect: the directory comes before the consent screen, and
	// nobody is named until it has answered.
	await entra.click()
	await expect(page.getByRole('heading', { name: 'off to entra' })).toBeVisible()
	await expect(page.getByRole('button', { name: 'allow' })).toHaveCount(0)

	// It comes back on its own after three seconds; the button is for not
	// waiting, and it is what this clicks so the spec is not a sleep.
	await page.getByRole('button', { name: 'back now' }).click()
	await expect(page.getByRole('button', { name: 'allow' })).toBeVisible()
})

test('the consent screen is a screen, and a no is an answer', async ({ page }) => {
	await begin(page)
	await first(page, 'erin')

	// Which app is asking, and where. Neither is the page's to invent -- the
	// client is Hydra's word about the challenge and the brand is roster's
	// about the operator.
	await expect(page.getByRole('heading', { name: 'the demo product' })).toBeVisible()
	await expect(page.getByText('Contoso')).toBeVisible()

	// And what it is asking for, **in words**. The wire names are OIDC's and
	// are for a client to send: a screen that lists `profile` has asked
	// somebody to agree to a word. So this asserts the sentence rather than the
	// scope, which is the page having done the one thing it is for.
	for (const said of ['who you are', 'your name', 'your email address']) {
		await expect(page.getByText(said)).toBeVisible()
	}
	await expect(page.getByText('profile', { exact: true })).toHaveCount(0)

	// No checkboxes. A screen that lets somebody grant less than a client asked
	// for reads like a choice and is not one.
	await expect(page.locator('input[type=checkbox]')).toHaveCount(0)

	// The answer is read and then gone to, not followed: where it leads in a
	// deployment is the issuer, another origin, which a `fetch` cannot be
	// redirected to. So the page is told, as it is at the last hop -- an
	// answer of its own, and not a redirect. What it says is where the page
	// is next; its body is not asked for here, since the page has left by
	// then and a browser keeps no body for a page that has.
	const answered = page.waitForResponse((res) => res.request().method() === 'POST' && new URL(res.url()).pathname === '/consent')
	await page.getByRole('button', { name: 'no' }).click()
	const answer = await answered
	expect(answer.status()).toBe(200)
	expect(answer.headers()['content-type']).toContain('application/json')
	await expect(page).toHaveURL(/denied/)
})

test('and a yes goes where the app says', async ({ page }) => {
	await begin(page)
	await first(page, 'erin')

	await page.getByRole('button', { name: 'allow' }).click()
	await expect(page).toHaveURL(/allowed/)
})

// The third screen, and the one whose absence was a defect a cluster reported.
//
// A sign-out that arrives with no `id_token_hint` is one Hydra raises a
// challenge for and marks not rp-initiated -- which is most of them, because a
// product that read its `id_token` once at the callback has nothing to send
// back. This app refused those, so signing out was a page saying `no`. The
// screen is what the refusal was standing in for: a third party can cause a
// question, and the person who did click sign out answers it.
test('the sign-out screen asks, and a no leaves the session alone', async ({ page }) => {
	await page.goto(`${base}/logout?logout_challenge=sandbox`)

	await expect(page.getByRole('heading', { name: 'sign out?' })).toBeVisible()
	await expect(page.getByText('Contoso')).toBeVisible()

	// It names no app, because nothing here knows which one: a request that
	// proved it is a request this screen is never drawn for. And it says what
	// signing out here does **not** reach, which is every other app's own
	// session.
	await expect(page.getByText('the demo product')).toHaveCount(0)
	await expect(page.getByText(/may keep their own session/)).toBeVisible()

	await page.getByRole('button', { name: 'stay signed in' }).click()
	await expect(page.getByRole('heading', { name: 'you are still signed in' })).toBeVisible()
})

test('and a yes is the one that ends it', async ({ page }) => {
	await page.goto(`${base}/logout?logout_challenge=sandbox`)

	await page.getByRole('button', { name: 'sign out' }).click()
	await expect(page).toHaveURL(/signed-out/)
})

// Where a sign-out ends when it asked to come back nowhere -- which is every
// sign-out with no `id_token_hint`, because Hydra refuses a
// `post_logout_redirect_uri` without one.
//
// Unset, that page is Hydra's own fallback: *the Default Post Logout URL is not
// set which is why you are seeing this fallback page ... If you are a user,
// please contact the administrator.* It is the true end of a **successful**
// sign-out and it reads like a broken deployment, which is how it was reported.
test('a sign-out that comes back nowhere still ends on a page for a person', async ({ page }) => {
	await page.goto(`${base}/signed-out`)

	await expect(page.getByRole('heading', { name: 'you are signed out' })).toBeVisible()

	// It asks the app nothing: there is no challenge on this page and the thing
	// it is about is already over, so a `/flow` call could only fail.
	await expect(page.getByRole('heading', { name: 'this login is not working' })).toHaveCount(0)
})

// The fourth screen: where somebody types the code a device printed.
//
// `docker/device.sh` walks this against a real Hydra with curl, so the protocol is
// covered and the **browser** is not -- and this screen has more browser in it than
// any of the others: a field prefilled off the URL for a phone that scanned a QR
// code, a button that stays disabled until there is something to send, and one
// message for every way a code can be wrong.
//
// `WDJB-MJHT` is RFC 8628 §3.3's own example code, and it is what
// `ts/vite.login.ts` accepts.
test('a code is typed, and a wrong one says so without saying which kind of wrong', async ({ page }) => {
	await page.goto(`${base}/device?device_challenge=sandbox`)

	await expect(page.getByRole('heading', { name: 'type the code' })).toBeVisible()

	// It asks the app nothing. Unlike every other screen with a challenge on it
	// there is no `/flow` behind this one -- Hydra has no getter for a device
	// challenge -- so a page that fetched one would draw the broken screen.
	await expect(page.getByRole('heading', { name: 'this login is not working' })).toHaveCount(0)

	// Nothing to send yet, so nothing to press.
	const go = page.locator('form button[type=submit]', { hasText: 'continue' })
	await expect(go).toBeDisabled()

	await page.locator('input[name=user_code]').fill('BCDF-GHJK')
	await go.click()
	await expect(page.locator('.bad')).toBeVisible()

	// And still on the screen with the field, because retyping it is the whole of
	// what a person can do about it.
	await expect(page.locator('input[name=user_code]')).toBeVisible()

	await page.locator('input[name=user_code]').fill('WDJB-MJHT')
	await go.click()

	// Where the app said to go, which is the ordinary flow: the made-up server
	// answers the sign-in form's challenge, so arriving at a password field is the
	// hop having worked.
	await expect(page.locator('input[name=password]')).toBeVisible()
})

// The complete verification URI: RFC 8628 §3.3.1, which is the address behind a QR
// code and carries the code so a phone has nothing to retype.
//
// Filled in and **not submitted**, which is the assertion. The point of this screen
// is that a person is present and agreeing; a form that posted itself would be a
// device authorising itself through somebody's browser.
test('a code in the address is filled in and not sent', async ({ page }) => {
	await page.goto(`${base}/device?device_challenge=sandbox&user_code=WDJB-MJHT`)

	await expect(page.locator('input[name=user_code]')).toHaveValue('WDJB-MJHT')
	await expect(page.locator('form button[type=submit]', { hasText: 'continue' })).toBeEnabled()

	// Nothing has happened yet: the field is still here rather than the next screen.
	await expect(page.locator('input[name=password]')).toHaveCount(0)
})
