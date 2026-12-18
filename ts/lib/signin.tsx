import React, { useState } from 'react'

import { asked, SetUp } from '#lib/setup.js'
import * as recovery from '#lib/recovery.js'

/**
 * The sign-in, for every page of roster's that draws one.
 *
 * # Why this is shared and the rest of a page is not
 *
 * `frontdoor/web/frontdoor.js` says what is worth extracting, having tried and
 * refused the component library D22 asked for: *three answers where a page
 * expects two, and a second form that must not be drawn from anything the
 * server said to call it.* That is this, and it is the whole of it -- the
 * markup around it is the app's, which is why the account page's own screens
 * and the Login App's consent screen are not here.
 *
 * The two pages that draw it want different things around the same middle. Both
 * offer the providers an operator wrote down; the account page offers a
 * recovery form and the Login App does not, because delivering a link is
 * outside roster and outside that app, and the Login App carries a challenge in
 * every URL. So what differs is props, and what does not is the part that was
 * got wrong before it was written down.
 *
 * # It is a page and not a client
 *
 * Every call here is to **this** origin -- `/session`, `/session/continue`,
 * `/session/enrol` --
 * which is the app's own protocol and not roster's. The three status codes are
 * `frontdoor`'s: 204 signed in, 200 one factor proved and another to prove, 401
 * everything else. One answer for a wrong password, an unknown person and a
 * locked account, which a page must not undo by guessing which.
 *
 * And a fourth, which is about a domain and nobody at it: 403 for an address
 * whose people sign in through their domain's connection only, where the
 * tenant says they do, with the sentence and the connection
 * (`frontdoor.Routed`). No password was checked, so it is drawn as what it
 * is, with that connection's sign-in offered under it.
 *
 * And a fifth, which is about this browser's address and nobody else: 429,
 * too many tries from here, where the deployment counts them
 * (`limit.address`). Nothing was checked, so it is not a wrong password: it
 * is said as what it is, with when to try again from `Retry-After`, and what
 * was typed is left where it was.
 *
 * And beside the 200, `enrol`: where the tenant says a password signs nobody in
 * without a second factor and this person has none, nothing is offered and an
 * authenticator app may be set up to finish the attempt. The page sets it up in
 * place of the second form, with a QR code it makes itself (`#lib/setup.tsx`): the seed
 * is in the address, and goes nowhere but here.
 *
 * Where the tenant also lets its people keep recovery codes, the set-up's
 * answer carries a set, `codes`. The page holds it in memory while the app's
 * first code is typed and shows it only once that code is right and the
 * sign-in finished -- the ten, that they replace any set from before, and
 * one button, *I have kept them*, that goes on as the page would have. A
 * wrong first code drops it with the attempt.
 *
 * And where the factors offered end in `recovery` -- the tenant lets its people
 * keep recovery codes and this person has a set -- one quiet control under the
 * code's form swaps its field for one that takes a recovery code, sent with
 * that kind and answered as a code is (`#lib/recovery.tsx`).
 */

const json = (body: unknown): RequestInit => ({
	method: 'POST',
	headers: { 'content-type': 'application/json' },
	body: JSON.stringify(body),
})

/**
 * tooMany is what a person is told past their address's allowance: the words
 * `frontdoor` answers a form it draws with (`frontdoor/limit.go`), from the
 * seconds `Retry-After` gives.
 */
export function tooMany(res: Response): string {
	const seconds = Number.parseInt(res.headers.get('retry-after') ?? '', 10)
	const said = 'too many tries were made from here; try again '
	if (!Number.isFinite(seconds) || seconds <= 0) return said + 'in a moment'
	if (seconds === 1) return said + 'in a second'
	if (seconds < 120) return `${said}in ${seconds} seconds`

	return `${said}in ${Math.ceil(seconds / 60)} minutes`
}

export function b64url(v: Uint8Array): string {
	let s = ''
	for (const b of v) s += String.fromCharCode(b)

	return btoa(s).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, '')
}

/** Factor is one second factor the first form said is left to prove. */
interface Factor {
	kind: string
	name: string
	id?: string

	/** What a security key is to sign: this attempt's, as roster answered it. */
	challenge?: string
}

function b64urlDecode(v: string): Uint8Array<ArrayBuffer> {
	const s = v.replaceAll('-', '+').replaceAll('_', '/')
	const bin = atob(s + '='.repeat((4 - (s.length % 4)) % 4))
	const out = new Uint8Array(bin.length)
	for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)

	return out
}

/**
 * assert is the browser's half of a security key at sign-in: the challenge is
 * the one roster answered for this attempt, `navigator.credentials.get` is
 * asked for exactly the key roster offered, and what comes back is wrapped in
 * the envelope `server/vouch` checks -- relying party, origin, and the
 * authenticator's answer.
 *
 * The challenge was this page's own, made here. An assertion was then good
 * for whatever challenge came back beside it, which is an assertion good more
 * than once; roster reads the one it derived from the attempt and not the one
 * written here (`vouch.ChallengeOf`).
 */
async function assertKey(f: Factor, credentials: Pick<CredentialsContainer, 'get'>): Promise<string> {
	if (f.id === undefined) throw new Error('roster did not say which key')
	if (f.challenge === undefined || f.challenge === '') throw new Error('roster did not say what the key is to sign')
	const challenge = b64urlDecode(f.challenge)
	const cred = (await credentials.get({
		publicKey: {
			challenge,
			rpId: location.hostname,
			allowCredentials: [{ type: 'public-key', id: b64urlDecode(f.id) }],
			userVerification: 'preferred',
		},
	})) as (PublicKeyCredential & { toJSON?: () => unknown }) | null
	if (cred === null) throw new Error('no key answered')
	const r = cred.response as AuthenticatorAssertionResponse
	const response = cred.toJSON?.() ?? {
		id: cred.id,
		rawId: b64url(new Uint8Array(cred.rawId)),
		type: cred.type,
		response: {
			authenticatorData: b64url(new Uint8Array(r.authenticatorData)),
			clientDataJSON: b64url(new Uint8Array(r.clientDataJSON)),
			signature: b64url(new Uint8Array(r.signature)),
			userHandle: r.userHandle === null ? null : b64url(new Uint8Array(r.userHandle)),
		},
	}

	return JSON.stringify({ rp_id: location.hostname, origins: [location.origin], challenge: b64url(challenge), response })
}


/** Provider is one way in that is not a password. */
export interface Provider {
	name: string

	/**
	 * Where the browser is about to go, which is also the only honest way to
	 * know **whose** directory this is.
	 *
	 * The name is the operator's -- a `Connection` may be called `entra`, `ms`
	 * or `work` -- so drawing a mark from it would be drawing from a label,
	 * which D22 refuses. A host is a fact: `login.microsoftonline.com` is
	 * Microsoft whatever the row is called.
	 *
	 * Optional, because a front door may not send it and a name alone is a
	 * complete button.
	 */
	issuer?: string
}

/** Vendor is whose sign-in an issuer is, as far as its host says. */
export type Vendor = 'microsoft' | 'github' | 'google' | 'okta' | ''

/**
 * vendor is whose sign-in an issuer is, from the host it names, and empty for
 * a host that is nobody's in particular. It is what a mark is drawn from, and
 * what the account page says a way in can and cannot tell roster -- a fact
 * about the host, never the operator's name for the connection.
 */
export function vendor(issuer: string | undefined): Vendor {
	let host = ''
	try {
		host = new URL(issuer ?? '').hostname.toLowerCase()
	} catch {
		return ''
	}

	const is = (...vs: string[]): boolean => vs.some((v) => host === v || host.endsWith('.' + v))

	if (is('microsoftonline.com', 'windows.net', 'microsoftonline.us', 'microsoft.com')) return 'microsoft'
	if (is('github.com')) return 'github'
	if (is('google.com', 'accounts.google.com')) return 'google'
	if (is('okta.com', 'oktapreview.com')) return 'okta'

	return ''
}

/**
 * mark is the vendor's own, from the host the issuer names.
 *
 * Inline and not fetched: a sign-in page that reaches a third party to draw
 * itself tells that third party who is signing in and when, before anybody has
 * agreed to anything. These are trademarks used as the vendors ask them to be
 * -- on the button that signs somebody in with them -- and an unknown host
 * simply has no mark, which is a button with a name on it and nothing wrong.
 */
function mark(issuer: string | undefined): React.ReactNode {
	const v = vendor(issuer)

	// Microsoft's four squares, which Entra signs in with.
	if (v === 'microsoft') {
		return (
			<svg viewBox="0 0 21 21" aria-hidden="true">
				<path fill="#f25022" d="M0 0h10v10H0z" />
				<path fill="#7fba00" d="M11 0h10v10H11z" />
				<path fill="#00a4ef" d="M0 11h10v10H0z" />
				<path fill="#ffb900" d="M11 11h10v10H11z" />
			</svg>
		)
	}

	if (v === 'github') {
		return (
			<svg viewBox="0 0 16 16" aria-hidden="true">
				<path
					fill="currentColor"
					d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.4.07.55-.17.55-.38 0-.19-.01-.82-.01-1.49-2.01.37-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.63-.01 1.08.58 1.23.82.72 1.21 1.87.87 2.33.66.07-.52.28-.87.51-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.31-1.59.82-2.15-.08-.2-.36-1.02.08-2.12 0 0 .67-.21 2.2.82a7.4 7.4 0 0 1 2-.27c.68 0 1.36.09 2 .27 1.53-1.04 2.2-.82 2.2-.82.44 1.1.16 1.92.08 2.12.51.56.82 1.27.82 2.15 0 3.07-1.87 3.75-3.65 3.95.29.25.54.73.54 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.15.46.55.38A8.01 8.01 0 0 0 16 8c0-4.42-3.58-8-8-8Z"
				/>
			</svg>
		)
	}

	if (v === 'google') {
		return (
			<svg viewBox="0 0 48 48" aria-hidden="true">
				<path fill="#4285f4" d="M45 24c0-1.6-.1-2.7-.4-4H24v7.5h12c-.2 2-1.5 5-4.4 7l6.7 5.2C42.2 36 45 30.6 45 24Z" />
				<path fill="#34a853" d="M24 46c5.9 0 10.9-2 14.5-5.3l-6.9-5.4c-1.9 1.3-4.4 2.2-7.6 2.2-5.8 0-10.7-3.8-12.5-9.1l-7.1 5.5C8.1 41.1 15.4 46 24 46Z" />
				<path fill="#fbbc05" d="M11.5 28.4a13.4 13.4 0 0 1 0-8.7l-7.1-5.5a22 22 0 0 0 0 19.8l7.1-5.6Z" />
				<path fill="#ea4335" d="M24 9.5c3.3 0 5.5 1.4 6.8 2.6l5.9-5.8C33.1 3 29.1 1 24 1 15.4 1 8.1 5.9 4.4 13.2l7.1 5.5C13.3 13.3 18.2 9.5 24 9.5Z" />
			</svg>
		)
	}

	if (v === 'okta') {
		return (
			<svg viewBox="0 0 24 24" aria-hidden="true">
				<path fill="currentColor" d="M12 5.5A6.5 6.5 0 1 0 12 18.5 6.5 6.5 0 0 0 12 5.5Zm0 3.25a3.25 3.25 0 1 1 0 6.5 3.25 3.25 0 0 1 0-6.5Z" />
			</svg>
		)
	}

	return null
}

/** What a page has to say to draw a sign-in. */
export interface SignInControls {
	Button: React.ComponentType<React.ButtonHTMLAttributes<HTMLButtonElement>>
	Anchor: React.ComponentType<React.ComponentProps<'a'>>
	Form: React.ComponentType<React.ComponentProps<'form'>>
	Field: React.ComponentType<React.ComponentProps<'input'> & { label: string }>
}

function NativeField({ label, ...props }: React.ComponentProps<'input'> & { label: string }): React.ReactNode {
	return <label>{label}<input {...props} /></label>
}

export interface SignInProps {
	/** A page supplies presentation without copying the sign-in flow. */
	controls?: SignInControls
	/** A browser-only preview can supply the front door and authenticator locally. */
	request?: typeof fetch
	credentials?: Pick<CredentialsContainer, 'get'>
	onProvider?: (name: string) => void

	/** What to call the operator being signed in to. */
	brand: string

	/** Whether there is a password form at all. */
	password: boolean

	/** The providers to offer, and where a button for one goes. */
	providers: Provider[]
	providerHref?: (name: string) => string

	/**
	 * Where a recovery link is asked for, when this page offers one. The
	 * account page does; the Login App does not, because delivery is outside
	 * roster and outside it.
	 */
	recover?: string

	/**
	 * Where `/session` and `/session/continue` are, when they are not there.
	 * The Login App carries a challenge in every URL of a flow.
	 */
	at?: (path: string) => string

	/**
	 * What the page has to tell the person before anything else: that the
	 * sign-out which brought them here left what they saw on this browser.
	 */
	said?: string

	onDone: () => void
}

export function SignIn(props: SignInProps): React.ReactNode {
	const Button = props.controls?.Button ?? 'button'
	const Anchor = props.controls?.Anchor ?? 'a'
	const Form = props.controls?.Form ?? 'form'
	const Field = props.controls?.Field ?? NativeField
	const [step, setStep] = useState<{ factors: Factor[]; enrol?: string[] } | null>(null)
	const [setup, setSetup] = useState<{ seed: string; uri: string; factor: Factor; codes: string[] } | null>(null)
	const [shown, setShown] = useState<string[] | null>(null)
	const [mode, setMode] = useState<'in' | 'recover'>('in')
	const [bad, setBad] = useState(false)
	const [note, setNote] = useState<string | null>(null)
	const [routed, setRouted] = useState<{ said: string; connection: string } | null>(null)
	const [limited, setLimited] = useState<string | null>(null)
	const [byCode, setByCode] = useState(false)
	const brand = props.brand
	const at = props.at ?? ((p: string) => p)
	const request = props.request ?? fetch

	const first = (e: React.FormEvent<HTMLFormElement>): void => {
		e.preventDefault()
		const f = new FormData(e.currentTarget)
		setBad(false)
		setRouted(null)
		setLimited(null)
		setSetup(null)
		setByCode(false)
		// An address where what was typed has an `@`, which no alias does, and
		// an alias where it has none: the manual tells a person they may sign in
		// by a proved address (`docs/usage/ways-in.md`), and sent as an alias one
		// named nobody.
		const who = String(f.get('alias') ?? '').trim()
		const password = String(f.get('password') ?? '')
		void request(at('/session'), json(who.includes('@') ? { address: who, password } : { alias: who, password })).then(
			async (res) => {
				if (res.status === 204) return props.onDone()
				if (res.status === 200) {
					const v = (await res.json()) as { factors?: Factor[]; enrol?: string[] }
					const factors = v.factors ?? []
					const enrol = v.enrol ?? []
					setStep({ factors, enrol })
					// Nothing to ask, and an authenticator app that may be set up
					// to finish it: the tenant asks for a second factor and this
					// person has none. Asked here, from the answer, and not from an
					// effect, which a page may run twice and so spend the attempt.
					if (factors.length === 0 && enrol.includes('totp')) setUp()
					return
				}
				if (res.status === 403) {
					const v = (await res.json()) as { said?: string; connection?: string }
					return setRouted({ said: v.said ?? '', connection: v.connection ?? '' })
				}
				// Nothing was checked: the form stays as it was typed.
				if (res.status === 429) return setLimited(tooMany(res))
				setBad(true)
			},
		)
	}

	// `frontdoor` reads `{kind, name, secret}`: the secret is the code for an
	// authenticator app and the assertion envelope for a security key, and
	// `name` picks one of several of a kind.
	// One attempt at the second form per first form: a wrong code ends the
	// half-session on the app's side and spends the continuation on roster's
	// (`frontdoor.Door.Second`), so the answer to it is the first form again,
	// where the lockout counts. Left on the second form, every further code
	// would be refused with nothing to say why.
	//
	// Past the address's allowance nothing reached the half-session, so the
	// second form stays, with the code as it was typed.
	//
	// Finished, where this attempt set an app up and was handed recovery
	// codes beside it, the page does not go on yet: it shows them, and goes on
	// from their button.
	const proceed = (f: Factor, secret: string): void => {
		setBad(false)
		setLimited(null)
		const handed = setup?.codes ?? []
		void request(at('/session/continue'), json({ kind: f.kind, name: f.name, secret })).then((res) => {
			if (res.status === 204) return handed.length > 0 ? setShown(handed) : props.onDone()
			if (res.status === 429) return setLimited(tooMany(res))
			setBad(true)
			setStep(null)
			setSetup(null)
			setByCode(false)
		})
	}

	// The set-up, where the tenant asks for a second factor and this person has
	// none (`frontdoor.Door.enrol`): an authenticator app written for them as a
	// step of this attempt, and its address and seed answered once. Its first
	// code goes where the second form's does, and is answered as it is.
	//
	// 403 is a door that may not set one up; so is an answer with nothing to
	// draw. Either is the sentence a second form with nothing to offer shows.
	const setUp = (): void => {
		setBad(false)
		setLimited(null)
		void request(at('/session/enrol'), json({ kind: 'totp' })).then(async (res) => {
			if (res.status === 200) {
				const v = (await res.json()) as { seed?: string; uri?: string; factors?: Factor[]; codes?: string[] }
				const f = (v.factors ?? []).find((v) => v.kind === 'totp')
				if (f !== undefined && v.uri !== undefined && v.uri !== '') {
					return setSetup({ seed: v.seed ?? '', uri: v.uri, factor: f, codes: v.codes ?? [] })
				}
				return setStep({ factors: [] })
			}
			if (res.status === 429) return setLimited(tooMany(res))
			if (res.status === 403) return setStep({ factors: [] })
			setBad(true)
			setStep(null)
		})
	}

	const confirm = (e: React.FormEvent<HTMLFormElement>): void => {
		e.preventDefault()
		if (setup === null) return
		const f = new FormData(e.currentTarget)
		proceed(setup.factor, String(f.get('code') ?? ''))
	}

	const second = (e: React.FormEvent<HTMLFormElement>): void => {
		e.preventDefault()
		const f = new FormData(e.currentTarget)
		const totp = step?.factors.find((v) => v.kind === 'totp')
		if (totp === undefined) return
		proceed(totp, String(f.get('code') ?? ''))
	}

	// A recovery code, in place of the app's: the kind `recovery`, whose one
	// row has no name.
	const withCode = (e: React.FormEvent<HTMLFormElement>): void => {
		e.preventDefault()
		const f = new FormData(e.currentTarget)
		const kept = step?.factors.find((v) => v.kind === 'recovery')
		if (kept === undefined) return
		proceed(kept, String(f.get(recovery.input.name) ?? ''))
	}

	const withKey = (f: Factor): void => {
		void assertKey(f, props.credentials ?? navigator.credentials)
			.then((secret) => proceed(f, secret))
			.catch(() => setBad(true))
	}

	const recover = (e: React.FormEvent<HTMLFormElement>): void => {
		e.preventDefault()
		const f = new FormData(e.currentTarget)
		setNote(null)
		setLimited(null)
		void request(props.recover ?? '/recover', json({ address: String(f.get('address') ?? '') })).then(async (res) => {
			if (res.status === 429) return setLimited(tooMany(res))
			// 202 whatever was typed: the page cannot know, and must not say,
			// whether an address is here. A 403 is about the tenant or the
			// address's domain and nobody at it -- no passwords here, or a domain
			// whose people sign in through its connection -- and says which.
			setNote(
				res.status === 202
					? 'if that address is here, a link is on its way'
					: res.status === 501
						? 'this deployment cannot send mail; ask an operator for a new password'
						: res.status === 403
							? (await res.text()).trim()
							: 'no',
			)
		})
	}

	// Signed in, with the recovery codes the set-up handed: shown once, and
	// the page goes on from here.
	if (shown !== null) {
		return (
			<main className="sign-in">
				<h1>{brand}</h1>
				<section className="set-up">
					<recovery.Shown codes={shown} />
					<p className="note">{recovery.replaced}</p>
					<Button type="button" onClick={props.onDone} autoFocus>
						{recovery.keptThem}
					</Button>
				</section>
			</main>
		)
	}

	return (
		<main className="sign-in">
			<h1>{brand}</h1>

			{props.said !== undefined && (
				<p className="bad" role="alert">
					{props.said}
				</p>
			)}

			{mode === 'in' && step === null && routed !== null && (
				<>
					<p className="bad" role="alert">
						{routed.said}
					</p>
					{props.providers.some((p) => p.name === routed.connection) && (
						<section className="providers">
							{props.providers
								.filter((p) => p.name === routed.connection)
								.map((p) => (
									<a key={p.name} className="button" href={props.providerHref?.(p.name) ?? '#'}>
										<span className="mark">{mark(p.issuer)}</span>
										<span className="with">sign in with</span>
										<span className="who">{p.name}</span>
									</a>
								))}
						</section>
					)}
				</>
			)}

			{mode === 'in' && props.password && step === null && (
				<Form onSubmit={first}>
					<Field label="who" name="alias" autoFocus autoComplete="username" />
					<Field label="password" name="password" type="password" autoComplete="current-password" />
					<Button type="submit">sign in</Button>
					{props.recover !== undefined && (
						<Button type="button" className="link" onClick={() => setMode('recover')}>
							forgot?
						</Button>
					)}
				</Form>
			)}

			{/*
				After the form, and not before it. Somebody who has a password
				types it without reading the page; somebody who does not is
				looking for their organisation and finds it under a rule that
				says the first list has ended. Providers first makes the common
				case scroll past them.

				The rule is drawn only when there is something on both sides of
				it -- a deployment with no password form has a list, not a
				second half.
			*/}
			{mode === 'in' && step === null && props.providers.length > 0 && (
				<>
					{props.password && <p className="or">or</p>}
					<section className="providers">
						{props.providers.map((p) => (
							<Anchor
								key={p.name}
								className="button"
								href={props.providerHref?.(p.name) ?? '#'}
								onClick={props.onProvider === undefined ? undefined : (e) => {
									e.preventDefault()
									props.onProvider?.(p.name)
								}}
							>
								{/*
									Three parts and not one sentence, so that
									the three line up **down** the list: the
									mark's slot is a fixed width whether or not
									there is a mark in it, and "sign in with" is
									the same string in every one, so the names
									start at the same place however long the one
									above is. Centred, they did not: a long name
									pushed its own logo left.
								*/}
								<span className="mark">{mark(p.issuer)}</span>
								<span className="with">sign in with</span>
								<span className="who">{p.name}</span>
							</Anchor>
						))}
					</section>
				</>
			)}

			{mode === 'in' && step !== null && byCode && (
				<Form onSubmit={withCode}>
					<p className="note">{recovery.asked}</p>
					<Field label="recovery code" {...recovery.input} autoFocus />
					<Button type="submit">continue</Button>
					<Button type="button" className="link" onClick={() => setByCode(false)}>
						{step.factors.some((f) => f.kind === 'totp') ? recovery.back : recovery.backToKey}
					</Button>
				</Form>
			)}

			{mode === 'in' && step !== null && !byCode && (
				<>
					{step.factors.some((f) => f.kind === 'webauthn') && (
						<section className="providers">
							{step.factors
								.filter((f) => f.kind === 'webauthn')
								.map((f) => (
									<Button key={`${f.kind}:${f.name}`} type="button" onClick={() => withKey(f)}>
										use your security key{f.name !== '' ? ` (${f.name})` : ''}
									</Button>
								))}
						</section>
					)}
					{step.factors.some((f) => f.kind === 'totp') && (
						<Form onSubmit={second}>
							<p className="note">one more: a code from your authenticator app</p>
							<Field label="code" name="code" inputMode="numeric" autoComplete="one-time-code" autoFocus />
							<Button type="submit">continue</Button>
						</Form>
					)}
					{step.factors.some((f) => f.kind === 'recovery') && (
						<Button type="button" className="link" onClick={() => setByCode(true)}>
							{recovery.use}
						</Button>
					)}
					{step.factors.length === 0 && (step.enrol ?? []).includes('totp') && setup === null && (
						<section className="set-up">
							<p className="note">{asked}</p>
							{limited !== null && (
								<Button type="button" onClick={setUp}>
									try again
								</Button>
							)}
						</section>
					)}
					{setup !== null && (
						<Form onSubmit={confirm}>
							<SetUp seed={setup.seed} uri={setup.uri} />
							<Field label="code" name="code" inputMode="numeric" autoComplete="one-time-code" autoFocus />
							<Button type="submit">continue</Button>
						</Form>
					)}
					{step.factors.length === 0 && !(step.enrol ?? []).includes('totp') && (
						<p className="bad">a second factor is required and none can be offered here</p>
					)}
				</>
			)}

			{mode === 'recover' && (
				<Form onSubmit={recover}>
					<p className="note">
						A link goes to the address on your account. It hands you a new password, once,
						and signs you out of everything else.
					</p>
					<Field label="address" name="address" type="email" autoFocus autoComplete="email" />
					<Button type="submit">send a link</Button>
					<Button type="button" className="link" onClick={() => setMode('in')}>
						back
					</Button>
				</Form>
			)}

			{bad && <p className="bad">{step === null ? 'no' : 'no; start again from your password'}</p>}
			{limited !== null && (
				<p className="bad" role="alert">
					{limited}
				</p>
			)}
			{note !== null && <p className="note">{note}</p>}
		</main>
	)
}
