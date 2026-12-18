import { Button } from '@lesomnus/nox'
import { Field, Form } from '#lib/presentation.js'
/**
 * The Login App's page: the two forms, and the consent, logout and device screens.
 *
 * # Why this is a page here and not one file of HTML
 *
 * It was one file of HTML for a day, on a reason that turned out to be about
 * something else. `frontdoor/web/frontdoor.js` has no build **on purpose**, so
 * that somebody else's Go product app can mount one route and write plain
 * markup -- and `examples/sso/account.html` is that page. roster's own pages
 * were never the subject, and roster already had one drawing this exact flow:
 * the account page, in React, with the second form, a security key and the
 * rule about one attempt per first form. The plain copy was a worse one.
 *
 * So the sign-in is `ts/lib/signin.tsx` and both pages draw it. What differs is
 * props: this one offers no recovery, because delivering a link is outside
 * roster and outside this app, and it carries the challenge Hydra redirected
 * with in every URL of the flow.
 *
 * # What is this app's own protocol, and what is not
 *
 * All of it. Unlike the admin console and the account page there is not one Connect
 * call here: what this page needs about a flow, it asks the app it is served
 * by, because the app is the only thing that may ask Hydra. `/flow` is that --
 * who is being signed in to, which client is asking, and for what.
 */
import { StrictMode, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'

import { SignIn, tooMany, type Provider } from '#lib/signin.js'
import { AppUI, signInControls } from '#lib/presentation.js'
import '@lesomnus/nox/styles.css'
import '#lib/style.css'

/** Flow is what the app says about the challenge in this page's URL. */
interface Flow {
	brand: string
	client: string
	scope: string[]

	/** The ways in this operator has, which the app read out of roster. */
	providers: Provider[]
	password: boolean

	/** Set where a client asked somebody to prove who they are again and this
	 * browser is signed in here as somebody with an authenticator app: who they
	 * are, and the apps they confirmed, in roster's order. The page draws the
	 * code first, and the ordinary sign-in is a press away.
	 */
	again?: Again

	/** Set on the one flow that asks nothing and offers no way in: a sign-out
	 * nobody proved an app started. There is no `client` on it, because a
	 * logout that named one is one Hydra answers without drawing anything.
	 */
	logout?: boolean
}

/** Again is who is asked their authenticator app by itself. */
interface Again {
	alias: string

	/** What they are called, where they are called anything. */
	name?: string

	factors: { kind: string; name: string }[]
}

/** The challenge, from the address the browser arrived at.
 *
 * Not a cookie: Hydra's is about two kilobytes against a cookie's four, which
 * is too close to design against -- and it is not a secret, because the browser
 * arrived holding it. What it is not, either way, is **believed**: the app
 * looks it up at Hydra rather than reading anything out of it.
 */
function challenge(): { name: string; value: string } {
	const q = new URLSearchParams(location.search)
	for (const name of ['login_challenge', 'consent_challenge', 'logout_challenge', 'device_challenge']) {
		const value = q.get(name)
		if (value !== null && value !== '') return { name, value }
	}

	return { name: 'login_challenge', value: '' }
}

const c = challenge()
const at = (path: string): string => `${path}?${c.name}=${encodeURIComponent(c.value)}`

function Broken(): React.ReactNode {
	return (
		<main className="sign-in">
			<h1>this login is not working</h1>
			<p className="note">Nothing is wrong with what you typed. An operator has to look at it.</p>
		</main>
	)
}

/**
 * says is what a scope means, in words.
 *
 * The names are OIDC's and they are for a client to send, not for a person to
 * read: nobody outside this trade knows what `profile` covers, and a screen
 * that lists it has asked somebody to agree to a word. So the known ones are
 * spelled out and anything else is shown as it came -- an operator's own scope
 * is theirs to name, and inventing a sentence for one would be worse than
 * printing it.
 *
 * This is the **page** deciding, from a fact the app sent. The app sends the
 * scopes the client asked for and never a line of text to render, which is the
 * refusal D22 asks for; what to call them where somebody is reading is not the
 * server's to say.
 */
function says(scope: string): { what: string; how?: string } {
	switch (scope) {
		case 'openid':
			return { what: 'who you are', how: 'the identifier this account is known by' }
		case 'profile':
			return { what: 'your name', how: 'what you are called here, and the teams you are in' }
		case 'email':
			return { what: 'your email address', how: 'the one that has been confirmed, if there is one' }
		case 'identities':
			return { what: 'the accounts you sign in with elsewhere', how: 'which service each is at, and the identifier it knows you by' }
		case 'credentials':
			return { what: 'how you sign in here', how: 'whether you have a password, an authenticator app or a security key, and never the secret' }
		case 'offline':
		case 'offline_access':
			return { what: 'to stay signed in', how: 'so it does not ask again every time you open it' }
		default:
			return { what: scope }
	}
}

/** Consent is the screen a deployment asks for, when it asks for one -- and the
 * one a device's flow is always given, since nothing before it could name the
 * client.
 *
 * Its answer comes back as `{redirect_to}` and the page goes there, which is
 * the last hop's shape and for its reason: where the browser goes next is the
 * issuer, another origin, and a `fetch` cannot follow a redirect to one. It
 * was a redirect, followed, and in a browser the buttons stayed disabled for
 * ever.
 */
function Consent(props: { of: Flow; onBroken: () => void }): React.ReactNode {
	const [sent, setSent] = useState(false)

	const answer = (allow: boolean): void => {
		setSent(true)
		const body = new URLSearchParams({ consent_challenge: c.value })
		if (allow) body.set('allow', '1')
		void fetch('/consent', {
			method: 'POST',
			headers: { 'content-type': 'application/x-www-form-urlencoded' },
			body,
		})
			.then(async (res) => (res.ok ? ((await res.json()) as { redirect_to: string }) : Promise.reject(new Error('no'))))
			.then((v) => location.assign(v.redirect_to))
			.catch(props.onBroken)
	}

	return (
		<main className="sign-in consent">
			{/*
				Whose deployment this is, above whose app is asking. A consent
				screen is the one place somebody is being asked to agree to
				something, and the first question they have is where they are.
			*/}
			<p className="at">{props.of.brand}</p>

			<h1>
				<strong>{props.of.client}</strong> wants to sign you in
			</h1>

			<ul className="scopes">
				{props.of.scope.map((s) => {
					const v = says(s)

					return (
						<li key={s}>
							<span className="what">{v.what}</span>
							{v.how !== undefined && <span className="how">{v.how}</span>}
						</li>
					)
				})}
				{props.of.scope.length === 0 && (
					<li>
						<span className="what">who you are</span>
						<span className="how">nothing beyond the identifier this account is known by</span>
					</li>
				)}
			</ul>

			{/*
				Two buttons and no checkboxes. A screen that lets somebody grant
				less than a client asked for reads like a choice and is not one:
				an app that asked for a scope generally stops working without
				it, so the person is picking between "allow" and "allow, then
				find out something is broken".

				`allow` is the act and looks like one; `no` is a real button and
				not a link, because refusing is an answer this screen is asking
				for rather than a way out of it.
			*/}
			<div className="acts">
				<Button type="button" className="go" disabled={sent} onClick={() => answer(true)}>
					allow
				</Button>
				<Button type="button" disabled={sent} onClick={() => answer(false)}>
					no
				</Button>
			</div>

			<p className="note">
				You are agreeing to <strong>{props.of.client}</strong> knowing this, not to it acting for
				you elsewhere.
			</p>
		</main>
	)
}

/** Logout is the confirmation for a sign-out no relying party proved it asked
 * for -- which is any sign-out that arrived without an `id_token_hint`, and is
 * far more of them than the name suggests.
 *
 * It exists because a third party can send a browser here: a link, or a page
 * that loaded the address as an image. What that gets them is a question. What
 * it must not get them is somebody signed out without being asked, and what the
 * person who really did click sign out must not get is a page saying no.
 */
function Logout(props: { of: Flow }): React.ReactNode {
	const [sent, setSent] = useState(false)
	const [stayed, setStayed] = useState(false)

	const answer = (allow: boolean): void => {
		setSent(true)
		const body = new URLSearchParams({ logout_challenge: c.value })
		if (allow) body.set('allow', '1')
		void fetch('/logout', {
			method: 'POST',
			headers: { 'content-type': 'application/x-www-form-urlencoded' },
			body,
		})
			.then(async (res) => (res.ok ? ((await res.json()) as { signed_out: boolean; to?: string }) : Promise.reject(new Error('no'))))
			.then((v) => {
				// A no has nowhere to send the browser, because there is no
				// relying party waiting -- that is the whole reason this screen
				// was drawn. So it says what happened and stops.
				if (v.signed_out && v.to !== undefined) location.assign(v.to)
				else setStayed(true)
			})
			.catch(() => setStayed(true))
	}

	if (stayed) {
		return (
			<main className="sign-in consent">
				<h1>you are still signed in</h1>
				<p className="note">Nothing changed. You can close this page.</p>
			</main>
		)
	}

	return (
		<main className="sign-in consent">
			{props.of.brand !== '' && <p className="at">{props.of.brand}</p>}

			<h1>sign out?</h1>

			{/*
				It does not say which app asked, because nothing here knows: a
				request that proved which one is a request this screen is never
				drawn for. Naming a likely one would be a guess on a screen
				somebody is about to trust.
			*/}
			<p className="note">
				This signs you out here. Apps you are already signed in to may keep their own session
				until it runs out.
			</p>

			<div className="acts">
				<Button type="button" className="go" disabled={sent} onClick={() => answer(true)}>
					sign out
				</Button>
				<Button type="button" disabled={sent} onClick={() => answer(false)}>
					stay signed in
				</Button>
			</div>
		</main>
	)
}

/** Device is where somebody types the code a screen with no keyboard printed.
 *
 * RFC 8628's verification screen, and `login/device.go` is the argument for how
 * little is on it. Two things are worth knowing while reading it:
 *
 * **It asks the app nothing.** Hydra has no getter for a device challenge, so
 * unlike every other screen here there is no `/flow` to fetch -- which means no
 * brand and no client name either. What is being authorised is named on the
 * consent screen, one hop after the code is accepted, so the person still sees it
 * before anything is granted.
 *
 * **The code is sent as it was typed.** What a code may be spelled with is Hydra's
 * setting, so a page that upper-cased it or stripped its dashes would be guessing
 * at somebody else's alphabet -- and would be wrong the day a deployment changes
 * it. The field is `autocapitalize`d and `spellcheck`ed off so a phone does not
 * help, and the server trims whitespace because that is the one thing no character
 * set contains.
 */
function Device(): React.ReactNode {
	// Prefilled from the URL when there is something to prefill: RFC 8628 §3.3.1's
	// `verification_uri_complete` is the address behind a QR code, and it carries
	// the code so that a phone that scanned it has nothing to retype. Not
	// submitted for them -- the point of this screen is that a person is present
	// and agreeing, and a form that posted itself would be a device authorising
	// itself through a browser.
	const [code, setCode] = useState(new URLSearchParams(location.search).get('user_code') ?? '')
	const [sent, setSent] = useState(false)
	const [bad, setBad] = useState(false)

	const answer = (e: React.FormEvent): void => {
		e.preventDefault()
		if (code.trim() === '') return

		setSent(true)
		setBad(false)

		void fetch('/device', {
			method: 'POST',
			headers: { 'content-type': 'application/x-www-form-urlencoded' },
			body: new URLSearchParams({ device_challenge: c.value, user_code: code }),
		})
			.then(async (res) => (res.ok ? ((await res.json()) as { to: string }) : Promise.reject(new Error('no'))))
			.then((v) => location.assign(v.to))
			.catch(() => {
				setSent(false)
				setBad(true)
			})
	}

	return (
		<main className="sign-in consent">
			<h1>type the code</h1>

			<p className="note">
				The device you are setting up is showing a short code. Type it here, and you will be asked
				to sign in.
			</p>

			<Form onSubmit={answer}>
				<Field label="code" name="user_code"
						value={code}
						onChange={(e) => setCode(e.target.value)}
						autoComplete="off"
						autoCapitalize="off"
						autoCorrect="off"
						spellCheck={false}
						// eslint-disable-next-line jsx-a11y/no-autofocus
						autoFocus
						required />

				{/*
					One message for every way a code can be wrong. The app answers
					the same for one never issued, one already used and one that
					ran out -- telling them apart would answer *is this code real*
					to whoever is typing, which is what RFC 8628 §5.1 is about.
				*/}
				{bad && <p className="bad">that code did not work; check the device and type it again</p>}

				<div className="acts">
					<Button type="submit" className="go" disabled={sent || code.trim() === ''}>
						continue
					</Button>
				</div>
			</Form>
		</main>
	)
}

/** AgainScreen is a client asking somebody already signed in here to prove who
 * they are again: their authenticator app, by itself, and not the password.
 *
 * The code is posted with the first app's kind and name, as the second form of
 * a sign-in posts it, and a right one is answered `{redirect_to}`, which the
 * page goes to as it does after `/accept`. A wrong one says so and leaves the
 * field for another: unlike the second form there is no half-session to spend,
 * so another try is as good as the first, and roster counts the wrong ones.
 *
 * *another way* is the page as it is without this screen -- the password where
 * the tenant takes one, followed by the code as ever, and the buttons.
 *
 * And 403 is that page too, with a line above it: this door does not take a
 * code by itself -- installed in a tenant with a role a release before this
 * one listed, and not yet widened (`docs/login.md`, *A door for some tenants
 * only*). Nothing is wrong with what was typed, so it is not *this login is
 * not working*.
 */
function AgainScreen(props: { of: Flow; again: Again; onAnother: () => void; onRefused: () => void; onBroken: () => void }): React.ReactNode {
	const [sent, setSent] = useState(false)
	const [bad, setBad] = useState(false)
	const [limited, setLimited] = useState<string | null>(null)
	const who = props.again.name ?? props.again.alias
	const factor = props.again.factors[0]

	const answer = (e: React.FormEvent<HTMLFormElement>): void => {
		e.preventDefault()
		if (factor === undefined) return
		const form = e.currentTarget
		const secret = String(new FormData(form).get('code') ?? '').trim()
		if (secret === '') return

		setSent(true)
		setBad(false)
		setLimited(null)
		void fetch(at('/again'), {
			method: 'POST',
			headers: { 'content-type': 'application/json' },
			body: JSON.stringify({ kind: factor.kind, name: factor.name, secret }),
		})
			.then(async (res) => {
				if (res.ok) return location.assign(((await res.json()) as { redirect_to: string }).redirect_to)
				setSent(false)
				if (res.status === 429) return setLimited(tooMany(res))
				if (res.status === 403) return props.onRefused()
				if (res.status !== 401) return props.onBroken()
				form.reset()
				setBad(true)
			})
			.catch(props.onBroken)
	}

	return (
		<main className="sign-in">
			<p className="at">{props.of.brand}</p>

			<h1>prove it is you</h1>

			<p className="note">
				<strong>{props.of.client}</strong> asks you to prove who you are again before it goes on. You
				are signed in as <strong>{who}</strong>: a code from your authenticator app is enough.
			</p>

			<Form onSubmit={answer}>
				<Field label="code" name="code" inputMode="numeric" autoComplete="one-time-code"
						// eslint-disable-next-line jsx-a11y/no-autofocus
						autoFocus
						required />

				{bad && <p className="bad">that code did not work; type the one your app shows now</p>}
				{limited !== null && (
					<p className="bad" role="alert">
						{limited}
					</p>
				)}

				<div className="acts">
					<Button type="submit" className="go" disabled={sent}>
						continue
					</Button>
					<Button type="button" className="link" onClick={props.onAnother}>
						another way
					</Button>
				</div>
			</Form>
		</main>
	)
}

/** Gone is where a sign-out ends when it asked to come back nowhere -- which is
 * every sign-out that arrived without an `id_token_hint`, because Hydra refuses
 * a `post_logout_redirect_uri` without one.
 *
 * It is the only screen here that is not part of a flow: no challenge, nothing
 * to ask the app about, and nothing that can fail. Hydra's own fallback page is
 * what stands here otherwise, and it tells a person who clicked *sign out* that
 * an administrator has not set a configuration key.
 */
function Gone(): React.ReactNode {
	return (
		<main className="sign-in consent">
			<h1>you are signed out</h1>
			<p className="note">
				You can close this page. Apps you were signed in to may keep their own session until it
				runs out.
			</p>
		</main>
	)
}

function Root(): React.ReactNode {
	const [of, setOf] = useState<Flow | null>(null)
	const [bad, setBad] = useState(false)
	const [another, setAnother] = useState(false)
	const [said, setSaid] = useState<string | undefined>(undefined)

	// Before anything is fetched, the two screens that ask the app nothing.
	//
	// `/signed-out` has no challenge at all. `/device` has one and there is
	// nothing to ask **about** it: Hydra offers no getter for a device challenge,
	// so `/flow` would have nothing to answer with and asking would draw the
	// broken screen for a flow that is working.
	const gone = location.pathname === '/signed-out'
	const typing = c.name === 'device_challenge'

	useEffect(() => {
		if (gone || typing) return

		void fetch(at('/flow'))
			.then(async (res) => (res.ok ? ((await res.json()) as Flow) : Promise.reject(new Error('no'))))
			.then(setOf)
			.catch(() => setBad(true))
	}, [gone, typing])

	if (gone) return <Gone />
	if (typing) return <Device />
	if (bad) return <Broken />
	if (of === null) return <main className="sign-in" />

	if (c.name === 'consent_challenge') return <Consent of={of} onBroken={() => setBad(true)} />
	if (c.name === 'logout_challenge') return <Logout of={of} />

	// The last hop, and the only thing on this page that is not an ordinary
	// sign-in: roster has said who this is, and Hydra is waiting to be told.
	const done = (): void => {
		void fetch(at('/accept'), { method: 'POST' })
			.then(async (res) => (res.ok ? ((await res.json()) as { redirect_to: string }) : Promise.reject(new Error('no'))))
			.then((v) => location.assign(v.redirect_to))
			.catch(() => setBad(true))
	}

	// Asked to prove who they are again, somebody already signed in here is
	// asked their authenticator app by itself, until they ask for another way.
	if (of.again !== undefined && of.again.factors.length > 0 && !another) {
		const refused = (): void => {
			setSaid('a code by itself is not taken here; sign in another way')
			setAnother(true)
		}

		return <AgainScreen of={of} again={of.again} onAnother={() => setAnother(true)} onRefused={refused} onBroken={() => setBad(true)} />
	}

	// A provider button leaves this page for the operator's directory and comes
	// back to that connection's `/callback`, which finishes the flow without ever
	// returning here.
	// So the challenge travels on the link, the way it does on every other call.
	return (
		<SignIn
			controls={signInControls}
			brand={of.brand}
			password={of.password}
			providers={of.providers}
			providerHref={(name) => `${at('/provider')}&connection=${encodeURIComponent(name)}`}
			at={at}
			{...(said === undefined ? {} : { said })}
			onDone={done}
		/>
	)
}

createRoot(document.getElementById('root') as HTMLElement).render(
	<StrictMode><AppUI>
		<Root />
	</AppUI></StrictMode>,
)
