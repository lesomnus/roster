import { defineConfig } from 'vite'
import react from '@vitejs/plugin-react'
import type { Connect } from 'vite'
import { fileURLToPath } from 'node:url'

// Every path found from this file's own place, and `PORT`, where it is set, the
// port, strictly: `vite.console.ts` says why, for each.
const here = (p: string): string => fileURLToPath(new URL(p, import.meta.url))

const port = (): { port?: number; strictPort?: boolean } => {
	const v = process.env['PORT']
	if (v === undefined) return {}
	const n = Number(v)
	if (!/^[0-9]+$/.test(v) || n < 1 || n > 65535) {
		throw new Error(`PORT is ${JSON.stringify(v)}, which is no port: a number from 1 to 65535, or unset for the default`)
	}

	return { port: n, strictPort: true }
}

// The Login App's page: what `roster login serve` serves from `login.page.dir`.
//
// # `npm run dev:login` has no backend at all
//
// Not a proxy, unlike `vite.account.ts`. What this app is, is five screens and
// the order they come in -- the calls behind each are two lines -- so the thing
// worth having in front of you while you change one is the **screens**, and
// standing Hydra and roster and a customer up to see a form is four containers
// for a change to a label.
//
// So the middleware below is the app, made up: a password in a map, three people,
// one of them with a second factor and one of a tenant that asks for one and
// with none, who sets an authenticator app up in the sign-in, two providers --
// and one flow,
// `login_challenge=again`, in which a client asked the one with a second factor,
// already signed in, to prove who they are again. It answers the same three
// status codes `frontdoor` does, because that is the part a page can get wrong.
//
// The one hop it cannot have is the trip to a directory, which leaves this
// origin -- see `away`, and the shape it exists to stop teaching.
//
// It is the **opposite** of `dev:sandbox`, which compiles the real server into
// the page, and both are right for what they are: the admin console *is* calls, so a
// fake server there would be a fake answer to every question it exists to ask.
//
// # It is not a test double
//
// Nothing is asserted through it and nothing in a deployment imports it. A fake
// that tests pass against is a fake that has to stay true, and this one says
// `ok` to a password it has in a map. What keeps the real flow honest is
// `login/login_test.go` against a fake **Hydra** with a real roster, and
// `scripts/hydra.sh` against both.

/** Somebody to sign in as, and what it takes. */
const people: { alias: string; password: string; factor: string; setUp: boolean; codes?: string[] }[] = [
	{ alias: 'erin', password: 'correct horse battery staple', factor: '', setUp: false },
	{ alias: 'frank', password: 'correct horse battery staple', factor: '123456', setUp: false },

	// Asked for a second factor and holding none: the first form is answered
	// `enrol`, `/session/enrol` answers a made-up seed and a set of recovery
	// codes beside it, as a tenant that lets its people keep them does, and
	// `123456` is its first code.
	{ alias: 'grace', password: 'correct horse battery staple', factor: '123456', setUp: true },

	// An authenticator app and recovery codes kept beside it: the second form
	// is offered both, the codes last, and each code here is good once.
	{
		alias: 'heidi', password: 'correct horse battery staple', factor: '123456', setUp: false,
		codes: ['abcde-fghij', 'klmno-pqrst'],
	},
]

/**
 * The operator's `Connection` rows, as the app would have read them.
 *
 * The round trip behind a button is a real one -- the browser leaves for a
 * directory and comes back to that connection's `/callback/<tenant>/<connection>`
 * -- so there is nothing here to
 * pretend with short of standing an OIDC provider up. What stands in is [away]:
 * a page that says which hop is missing, and comes back. What it cannot show is
 * the directory's own screen, and nothing here claims to.
 */
const providers = [
	// The issuers are the real ones, because the page reads the **host** to
	// know whose mark to draw and a made-up one would draw none -- which is
	// exactly the thing somebody opening this is trying to look at.
	{ name: 'entra', issuer: 'https://login.microsoftonline.com/common/v2.0' },
	{ name: 'github', issuer: 'https://github.com' },
]

/** One browser's place in the walk, by the cookie this hands out. */
const flows = new Map<string, { who: string; proved: string[]; enrolled?: boolean; codes?: string[] }>()

function key(req: Connect.IncomingMessage, res: import('node:http').ServerResponse): string {
	const had = /(?:^|;\s*)sandbox=([^;]+)/.exec(req.headers.cookie ?? '')?.[1]
	if (had !== undefined) return had

	const made = Math.random().toString(36).slice(2)
	res.setHeader('set-cookie', `sandbox=${made}; Path=/; HttpOnly; SameSite=Lax`)

	return made
}

function body(req: Connect.IncomingMessage): Promise<string> {
	return new Promise((done) => {
		let v = ''
		req.on('data', (c: Buffer) => (v += c.toString()))
		req.on('end', () => done(v))
	})
}

function json(res: import('node:http').ServerResponse, code: number, v: unknown): void {
	res.statusCode = code
	res.setHeader('content-type', 'application/json')
	res.end(JSON.stringify(v))
}

/**
 * away is the trip to a directory, drawn rather than taken.
 *
 * Deliberately not a screen of this app's: no shared stylesheet, no component,
 * nothing that could be mistaken for something a deployment serves. What it has
 * to be is honest about which hop is missing -- and unattended, because
 * somebody opening `dev:login` to look at a form should not have to read a
 * button to get past the one screen that is not a form.
 */
function away(res: import('node:http').ServerResponse, connection: string): void {
	res.statusCode = 200
	res.setHeader('content-type', 'text/html; charset=utf-8')
	res.end(`<!doctype html>
<meta charset="utf-8">
<title>${connection} \u2014 the sandbox</title>
<style>
  /* The four values ts/lib/style.css uses, copied rather than imported: this
     page is not one of the app's and must not start looking like one. What it
     may not do is flash white at somebody whose form was dark, which is the
     whole of why the colours are here at all -- and why they are not backticked
     above, since this whole document is one template literal. */
  :root { color-scheme: light dark;
          --bg: #f6f7f9; --surface-2: #f0f2f5; --text: #1f2328; --muted: #6b7280 }
  @media (prefers-color-scheme: dark) {
    :root { --bg: #0f1216; --surface-2: #1f242c; --text: #e6e8eb; --muted: #9aa3ad }
  }
  body { font: 15px/1.6 system-ui, sans-serif; margin: 0; display: grid; place-items: center;
         min-height: 100vh; background: var(--bg); color: var(--text) }
  main { max-width: 30rem; padding: 2rem; text-align: center }
  code { background: var(--surface-2); padding: .1em .35em; border-radius: .2em }
  p.note { color: var(--muted) }
  button { font: inherit; padding: .5em 1.2em; margin-top: 1rem; cursor: pointer }
</style>
<main>
  <h1>off to <code>${connection}</code></h1>
  <p>A real deployment leaves this origin here, for the operator\u2019s directory,
     and comes back to that connection\u2019s <code>/callback</code> with a code.
     This is where you would type your work account.</p>
  <p class="note">There is no directory behind the sandbox, so it comes back on
     its own \u2014 as whoever the fake server says signed in.</p>
  <p><strong>back in <span id="n">3</span></strong></p>
  <button type="button" id="now">back now</button>
</main>
<script>
  const go = () => location.assign(${JSON.stringify(`/callback/contoso/${encodeURIComponent(connection)}`)})
  document.getElementById('now').addEventListener('click', go)
  let n = 3
  const t = setInterval(() => {
    n -= 1
    if (n <= 0) { clearInterval(t); go(); return }
    document.getElementById('n').textContent = String(n)
  }, 1000)
</script>
`)
}

const sandbox = (): Connect.NextHandleFunction => async (req, res, next) => {
	const url = new URL(req.url ?? '/', 'http://localhost')
	const at = flows.get(key(req, res)) ?? { who: '', proved: [] }
	flows.set(key(req, res), at)

	const whole = (): boolean => {
		const p = people.find((v) => v.alias === at.who)

		return p !== undefined && (p.factor === '' || at.proved.includes('totp') || at.proved.includes('recovery'))
	}

	// Every screen is the same page: vite serves `index.html` at the root, and
	// the app reads which it is from the challenge in the URL.
	if (['/login', '/consent', '/logout', '/device', '/signed-out'].includes(url.pathname)) {
		if (req.method === 'GET') {
			req.url = '/'

			return next()
		}
	}

	// A connection's callback is one route whatever it names, as it is in the
	// app: `GET /callback/{tenant}/{connection}`.
	const route = url.pathname.startsWith('/callback/') ? '/callback/{tenant}/{connection}' : url.pathname

	switch (`${req.method} ${route}`) {
		case 'GET /flow':
			// The sign-out screen asks nothing of anybody and offers no way
			// in: it is drawn for a logout that arrived with no
			// `id_token_hint`, so there is no client to name and nothing to
			// grant. Its own answer rather than a field on the other one.
			if (url.searchParams.has('logout_challenge')) {
				return json(res, 200, { brand: 'Contoso', logout: true })
			}

			return json(res, 200, {
				brand: 'Contoso',
				client: 'the demo product',
				scope: ['openid', 'profile', 'email'],
				providers: url.searchParams.has('consent_challenge') ? [] : providers,
				password: !url.searchParams.has('consent_challenge'),

				// The one made-up flow that asks a code by itself: a client sent
				// `prompt=login`, and this browser is signed in already as frank,
				// whose authenticator app is confirmed. `login_challenge=again`
				// draws that screen with nothing behind it.
				...(url.searchParams.get('login_challenge') === 'again'
					? { again: { alias: 'frank', name: 'Frank Example', factors: [{ kind: 'totp', name: 'phone' }] } }
					: {}),
			})

		case 'GET /provider': {
			// The hop the sandbox cannot have. A real one leaves this origin
			// for the operator's directory, and there is none behind a made-up
			// server -- so what stands in is a page that **says so** and comes
			// back, rather than a redirect that lands on the next screen so
			// fast the trip looks like it never happened.
			//
			// It was that redirect for a day, and it taught the wrong shape:
			// the provider button appeared to lead straight to the consent
			// screen, so the consent screen appeared to come *before* the
			// directory. It comes after. Nobody is named until the directory
			// has answered.
			return away(res, url.searchParams.get('connection') ?? 'the directory')
		}

		case 'GET /callback/{tenant}/{connection}': {
			// Where the directory sends the browser back, which in a real
			// deployment carries `code` and `state`. The fake carries neither
			// and does what the real one ends with: this is somebody now.
			//
			// `erin` because a provider sign-in has no second form -- whatever
			// the directory asked for, it asked for.
			at.who = 'erin'
			at.proved = ['password']
			res.statusCode = 302
			res.setHeader('location', '/consent?consent_challenge=sandbox')

			return res.end()
		}

		case 'POST /session': {
			const v = JSON.parse((await body(req)) || '{}') as { alias?: string; password?: string }
			const p = people.find((x) => x.alias === (v.alias ?? '').trim().toLowerCase())
			if (p === undefined || p.password !== v.password) {
				// One answer for an unknown person and a wrong password, which
				// is the rule the real one keeps.
				res.statusCode = 401

				return res.end('no')
			}
			at.who = p.alias
			at.proved = ['password']
			if (p.factor === '') {
				res.statusCode = 204

				return res.end()
			}
			if (p.setUp) {
				at.enrolled = false

				return json(res, 200, { satisfied: ['password'], available: [], factors: [], enrol: ['totp'] })
			}

			const factors = [{ kind: 'totp', name: '' }]
			if ((p.codes ?? []).length > 0) factors.push({ kind: 'recovery', name: '' })

			return json(res, 200, { satisfied: ['password'], factors })
		}

		case 'POST /session/enrol': {
			const p = people.find((x) => x.alias === at.who)
			if (p === undefined || !p.setUp || at.enrolled !== false || at.proved.includes('totp')) {
				res.statusCode = 401

				return res.end('no')
			}
			at.enrolled = true
			const seed = 'JBSWY3DPEHPK3PXP'
			// A fresh set, replacing any before it, kept once the first code
			// is right: the rule the real one keeps.
			at.codes = Array.from({ length: 10 }, (_, i) => `sand${i}-gr${i}ce`)

			return json(res, 200, {
				seed,
				uri: `otpauth://totp/Sandbox:${p.alias}?secret=${seed}&issuer=Sandbox&algorithm=SHA1&digits=6&period=30`,
				factors: [{ kind: 'totp', name: '' }],
				codes: at.codes,
			})
		}

		case 'POST /session/continue': {
			const v = JSON.parse((await body(req)) || '{}') as { kind?: string; secret?: string }
			const p = people.find((x) => x.alias === at.who)
			if (v.kind === 'recovery') {
				// Case, hyphens and spaces are not part of a code, and one
				// taken is struck: the rule the real one keeps.
				const typed = (v.secret ?? '').toLowerCase().replace(/[\s-]/g, '')
				const i = (p?.codes ?? []).findIndex((c) => c.replace('-', '') === typed)
				if (p === undefined || !at.proved.includes('password') || i < 0) {
					res.statusCode = 401

					return res.end('no')
				}
				p.codes?.splice(i, 1)
				at.proved.push('recovery')
				res.statusCode = 204

				return res.end()
			}
			if (p === undefined || (p.setUp && at.enrolled !== true) || p.factor !== (v.secret ?? '').trim()) {
				res.statusCode = 401

				return res.end('no')
			}
			at.proved.push('totp')
			if (p.setUp && at.codes !== undefined) p.codes = at.codes
			res.statusCode = 204

			return res.end()
		}

		case 'POST /again': {
			// A code by itself, of somebody already signed in: frank's, the
			// only one `/flow` says is asked so. A kind that is not a code is
			// 400 and a wrong code 401, as the real one answers; a right one is
			// told where to go, as `/accept` is. And `999999` is the 403 of a
			// door whose role does not hold `VouchService/Verify`, so the page
			// that answers it can be drawn as well.
			const v = JSON.parse((await body(req)) || '{}') as { kind?: string; secret?: string }
			if (v.kind !== 'totp') {
				res.statusCode = 400

				return res.end('no')
			}
			if ((v.secret ?? '').trim() === '999999') {
				res.statusCode = 403

				return res.end('a code by itself is not taken here')
			}
			if ((v.secret ?? '').trim() !== people[1]?.factor) {
				res.statusCode = 401

				return res.end('no')
			}
			at.who = 'frank'
			at.proved = ['totp']

			return json(res, 200, { redirect_to: '/consent?consent_challenge=sandbox' })
		}

		case 'POST /accept': {
			if (at.who === '' || !whole()) {
				res.statusCode = 401

				return res.end('no')
			}

			return json(res, 200, { redirect_to: '/consent?consent_challenge=sandbox' })
		}

		case 'POST /logout': {
			// The two answers, and the asymmetry that is the point of the
			// screen: a yes has somewhere to send the browser, a no has
			// nowhere -- because the reason anybody was asked is that no
			// relying party proved it was waiting.
			const v = new URLSearchParams(await body(req))
			if (v.get('allow') === null) {
				return json(res, 200, { signed_out: false })
			}
			flows.delete(key(req, res))

			return json(res, 200, { signed_out: true, to: '/?signed-out' })
		}

		case 'POST /device': {
			// The device screen's answer, and the one made-up endpoint here whose
			// real version asks Hydra rather than roster: a code is Hydra's to
			// issue, bind and expire, so there is nothing for the real app to
			// check either (`login/device.go`).
			//
			// `WDJB-MJHT` is RFC 8628 §3.3's own example code, so there is
			// something to type that is not a guess -- and everything else is
			// refused, because a screen whose every answer works cannot show what
			// a wrong code looks like.
			const v = new URLSearchParams(await body(req))
			if ((v.get('user_code') ?? '').trim() !== 'WDJB-MJHT') {
				res.statusCode = 400

				return res.end('no')
			}

			// Where Hydra would send the browser: into the ordinary flow, which
			// is the whole point of this half being two handlers wide.
			return json(res, 200, { to: '/login?login_challenge=sandbox' })
		}

		case 'POST /consent': {
			// Told where to go, as the real one tells it: what comes next there
			// is the issuer, another origin, which a page's `fetch` cannot be
			// redirected to. This answered a 303 to itself, which a `fetch`
			// follows -- so the page passed here and could not finish against
			// the real app.
			const v = new URLSearchParams(await body(req))
			flows.delete(key(req, res))

			return json(res, 200, { redirect_to: v.get('allow') === null ? '/?denied' : '/?allowed' })
		}
	}

	return next()
}

export default defineConfig({
	root: here('login'),
	// Its own optimizer cache, for the reason `vite.console.ts` gives: the
	// default is one directory for all three configs, and `scripts/e2e.sh`
	// runs two dev servers at once.
	cacheDir: here('node_modules/.vite-login'),
	publicDir: false,
	build: { outDir: here('dist/login'), emptyOutDir: true },
	plugins: [
		react(),
		{
			name: 'roster-login-sandbox',
			configureServer(server) {
				server.middlewares.use(sandbox())
			},
		},
	],
	server: {
		// Every interface, for `vite.console.ts`'s reason: a container.
		host: true,
		// `PORT`, strictly, where it is set; nothing where it is not.
		...port(),
	},
})
