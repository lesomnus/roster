import { Button, ButtonAnchor, Section } from '@lesomnus/nox'
import { Field, Form } from '#lib/presentation.js'
/**
 * Where the user console starts.
 *
 * The same two things happen before React does as on the admin console, and
 * both have to: the transport is decided, and the store is opened and filled
 * from its mirror. What differs is which server is at the other end, and that
 * is the whole of the difference between the two pages.
 *
 * @module
 */

import { Code, ConnectError, createClient, type Client, type Transport } from '@connectrpc/connect'
import { createConnectTransport } from '@connectrpc/connect-web'
import { StrictMode, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'

import { Provider } from '@lesomnus/payday/react'
import type { App } from '@lesomnus/payday/react'
import { identityOf } from '@lesomnus/payday/store'

import { AuthService } from '#gen/app/auth_pb.js'
import { MeService } from '#gen/app/me_pb.js'
import { events } from '#gen/events.js'
import { caller, type Caller } from '#lib/caller.js'
import { writes, type Writes } from '#lib/client.js'
import { PicturesFrom, type Pictures } from '#lib/picture.js'
import { Devtools } from '#lib/devtools.js'
import { go } from '#lib/route.js'
import type { Progress, Sandbox } from '#lib/sandbox.js'
import { letGo, nobody, open, stillHere } from '#lib/store.js'
import { CodesKept, kept, left, onward, Second, type Left } from '#lib/second.js'
import { Page } from './page.js'
import { AppUI } from '#lib/presentation.js'
import '@lesomnus/nox/styles.css'
import '#lib/style.css'

/**
 * Where the app answers, which is **this page's own origin** and cannot be
 * anything else.
 *
 * Two things pin it there, and they are the same two that put the admin console
 * on `admin.http`. A session is a `__Host-` cookie, host-only, so the page and
 * the listener it signs in at have to be one host. And which tenant a sign-in
 * is about is the name the browser arrived at (`cmd.Hosted`) -- so the address
 * in the bar is not merely where the calls go, it is *who this page is for*.
 * A configured address would be a page at one name asking about a tenant at
 * another.
 *
 * `npm run dev:user` is a different origin from the server, so a development
 * deployment has to say this page may call it -- `origins:` under `server.http`
 * -- and the tenant it resolves is whoever claims the **server's** name, not
 * the dev server's.
 */
const ADDR: string =
	import.meta.env['VITE_ADDR'] ?? (import.meta.env.DEV ? 'http://localhost:8080' : location.origin)

/**
 * Where pictures are read from (`#lib/picture.js`): the route on the listener
 * the RPCs are on, which the browser sends the session's cookie to; and in the
 * sandbox, which has no listener, the call.
 */
const pictures: Pictures = import.meta.env['VITE_SANDBOX'] === undefined ? { route: ADDR } : { call: true }

const root = createRoot(document.getElementById('root') as HTMLElement)

/**
 * The transport, and the only thing that changes between a real server and a
 * sandbox.
 *
 * `npm run dev:user:sandbox` compiles the whole server into the page: a reload
 * is a fresh deployment, no backend to start, nothing to migrate. Everything
 * above this line is transport-blind, which is what makes the sandbox worth
 * having -- code that only ever ran against a fake is code that has never run.
 *
 * What the sandbox fakes is two things and neither is on this side of the line:
 * the cookie, because a message port has no cookie jar, and the name this page
 * arrived at, because a message port has no `Host` either. Both are answered by
 * the instance (`wasm/sandbox`), so nothing here has a branch for them.
 *
 * `credentials: 'include'` on every real call, or the browser neither receives
 * the cookie a sign-in sets nor sends it back — a login that works in `curl`
 * and does nothing here, with no error anywhere.
 */
async function connect(): Promise<Transport> {
	// Written with a dot so a build without the flag leaves the sandbox out, its
	// worker and SQLite with it.
	if (import.meta.env.VITE_SANDBOX === undefined) {
		calls = caller('user', held)

		return createConnectTransport({
			baseUrl: ADDR,
			fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }),
			// What an event's `Any` holds, which Connect's JSON reads only with its
			// type registered (`ts/gen/events.ts`): empty while roster keeps no past.
			jsonOptions: { registry: events },
			interceptors: [calls.interceptor],
		})
	}

	const { start } = await import('#lib/sandbox.js')
	sandbox = await start(booting)

	// The **walled** data plane, which is what a deployment serves on
	// `server.http` and the only server this page talks to. The default entry
	// point is the control plane, where a roster user has no row at all.
	const transport = sandbox.dial('drpcUser')

	// Signed in as contoso's administrator, whom the sandbox seeds, where the
	// flag asks for it: the call the form makes, once, before the form would
	// be drawn. Written with a dot so a build without the flag leaves the
	// import out (`#lib/sandbox-seeded.ts`).
	if (import.meta.env.VITE_SANDBOX_SIGNED_IN !== undefined) {
		const { signInAsSeeded } = await import('#lib/sandbox-seeded.js')
		await signInAsSeeded(transport).catch((e: unknown) => {
			console.error('sign-in refused:', e)
			refusedAtOpen = { e }
		})
	}

	return transport
}

/**
 * What the sign-in the sandbox made as the page opened was refused with, for
 * the form to say as it says a typed one's; null where there was none or it
 * was not refused. Said on the first form alone: a sign-out after it shows
 * the form as it is.
 */
let refusedAtOpen: { e: unknown } | null = null

/**
 * booting draws where the sandbox has got to, because a hundred megabytes
 * take a while and a blank page for that while reads as a broken one.
 */
function booting(p: Progress): void {
	root.render(
		<StrictMode><AppUI>
			<Booting at={p} />
		</AppUI></StrictMode>,
	)
}

function Booting(props: { at: Progress }): React.ReactNode {
	const { stage, at } = props.at
	const mb = (n: number): string => (n / 1_000_000).toFixed(0)

	const from = at?.from === 'cache' ? 'the server, from the last visit' : 'downloading the server'
	const some = at === undefined ? '' : at.total > 0 ? `, ${mb(at.loaded)} of ${mb(at.total)} MB` : `, ${mb(at.loaded)} MB`
	const rate = at !== undefined && at.rate > 0 ? ` at ${mb(at.rate)} MB/s` : ''
	const line = {
		fetching: from + some + rate,
		starting: 'compiling, and starting the server in the page',
		ready: 'ready',
	}[stage]

	return (
		<main className="booting" aria-live="polite">
			<h1>roster</h1>
			<p>{line}</p>
			{stage === 'fetching' && at !== undefined && at.total > 0 ? <progress max={at.total} value={at.loaded} /> : <progress />}
			<p className="note">
				the sandbox: the whole server, compiled into this page. Nothing here leaves the browser, and a reload
				starts it over.
			</p>
			{at?.keeping === false && (
				<p className="note">
					this module is not being kept for the next visit, so every reload fetches it again. The Cache API
					needs a secure context — open this page at <code>localhost</code> rather than by address.
				</p>
			)}
		</main>
	)
}

// The sandbox, once started, for the unwalled transport the panel offers.
let sandbox: Sandbox | null = null

/**
 * Whose store the page draws, and when it lets go of it (`caller.ts`). Null
 * in the sandbox, whose server believes the page rather than a cookie.
 */
let calls: Caller | null = null

/**
 * which is who the page draws for: the name the server gives the store of the
 * session this browser holds (`AuthService.Which`), or null for none -- and
 * in the sandbox, which has no session, whoever `Me.Get` answers, under a name
 * for the page.
 */
async function which(transport: Transport): Promise<string | null> {
	if (calls === null) {
		return createClient(MeService, transport)
			.get({})
			.then(
				() => identityOf('user'),
				() => null,
			)
	}

	return held()
}

/** held is `AuthService.Which` as the page reads it: a name, or null for nobody. */
async function held(): Promise<string | null> {
	const v = await auth.which({})

	return v.identity === '' ? null : v.identity
}

/**
 * Signing in is an **RPC**, like everything else this app offers, and what
 * comes back is empty: the credential is a cookie the browser stores, sends and
 * never shows this page.
 *
 * The form asks for an alias and no tenant. There is nowhere for a tenant field
 * to be answered from that would be better than the name already in the address
 * bar, and one added would be a caller naming the tenant it would like to be
 * checked against — see `proto/app/auth.proto`.
 */
let auth: Client<typeof AuthService>

/** What this name lets somebody in with, as `AuthService.Offers` answers it. */
interface Offers {
	password: boolean
	providers: { name: string; issuer: string }[]
	frontDoor: string
}

/**
 * refusal is what the form says for a refused sign-in: where the people at a
 * typed address sign in, where the tenant says its domains' people sign in
 * through their domain's connection only -- roster's sentence, said instead of
 * "no", since no password was checked (`server/console`, `SignIn`) -- and
 * otherwise "no". Nothing about anybody: it is the same for every address of
 * the domain.
 */
function refusal(e: unknown): { bad: boolean; routed: string | null } {
	const c = ConnectError.from(e)
	if (c.code === Code.FailedPrecondition) return { bad: false, routed: c.rawMessage.replace(/^(alias|address): /, '') }

	return { bad: true, routed: null }
}

function SignIn(props: { onDone: () => void; said?: string | undefined; refused?: { e: unknown } | undefined }): React.ReactNode {
	// A refusal the page met before the form was drawn is said as one typed
	// here is, with the reason already where `refused` below puts it.
	const first = props.refused === undefined ? { bad: false, routed: null } : refusal(props.refused.e)
	const [bad, setBad] = useState(first.bad)
	const [routed, setRouted] = useState<string | null>(first.routed)

	// What a right password left to prove, for somebody who has more than one:
	// the second form is drawn from it, and a wrong answer there is the first
	// form again (`#lib/second.tsx`).
	const [more, setMore] = useState<Left | null>(null)

	const refused = (e: unknown): void => {
		// The form says "no" and nothing else, on purpose; the reason goes
		// where somebody developing this looks.
		console.error('sign-in refused:', e)
		setMore(null)
		const r = refusal(e)
		setBad(r.bad)
		setRouted(r.routed)
	}
	// The recovery codes the set-up handed, shown once its first code was
	// right and the cookie set, before the page goes on (`CodesKept`).
	const [codes, setCodes] = useState<string[] | null>(null)

	const answered = (v: Parameters<typeof left>[0]): void => {
		const m = left(v)
		if (m === null) {
			const handed = kept(more)
			if (handed.length > 0) return setCodes(handed)

			return props.onDone()
		}

		setBad(false)
		setRouted(null)
		// Where nothing is offered and an app may be set up, it is set up from
		// here, from the answer (`onward`).
		void onward(m, (req) => auth.enrol(req)).then(setMore)
	}

	// What this name lets somebody in with, asked before the form is drawn.
	//
	// `undefined` while it is in flight: the form is **not** drawn optimistically
	// and then taken away, because the flicker would be on the page of exactly the
	// tenant it is wrong for. One round trip on a page that is about to make
	// another is a price worth the absence of that.
	const [offers, setOffers] = useState<Offers | undefined>(undefined)

	useEffect(() => {
		void auth
			.offers({})
			.then((v) =>
				setOffers({
					password: v.password,
					providers: v.providers.map((p) => ({ name: p.name, issuer: p.issuer })),
					frontDoor: v.frontDoor,
				}),
			)
			// A tenant that cannot be read is not a tenant with no passwords.
			// Drawing the form is the answer that lets somebody get in if the
			// read was the only thing wrong.
			.catch((e: unknown) => {
				console.error('offers refused:', e)
				setOffers({ password: true, providers: [], frontDoor: '' })
			})
	}, [])

	if (offers === undefined) return <main className="loading">…</main>

	if (codes !== null) {
		return (
			<main className="sign-in">
				<h1>roster</h1>
				<CodesKept codes={codes} onKept={props.onDone} />
			</main>
		)
	}

	if (more !== null) {
		return (
			<main className="sign-in">
				<h1>roster</h1>
				<Second
					left={more}
					proceed={(kind, name, secret) =>
						void auth.signIn({ continuation: more.continuation, kind, name, secret }).then(answered).catch(refused)
					}
					back={() => setMore(null)}
				/>
			</main>
		)
	}

	// A button per provider, where there is somewhere to send a browser: the
	// tenant's own front door, told which provider and where to come back to.
	// `location.origin` and never a configured address, for `ADDR`'s reason --
	// the name in the bar is who this page is for -- and the front door checks
	// that the name is the tenant's before the round trip (`account.nextOf`).
	// What comes back is a link, spent in `run` below for the same session a
	// password ends in.
	const doors = offers.frontDoor === '' ? [] : offers.providers
	const through = (name: string): string =>
		`${offers.frontDoor}/login?connection=${encodeURIComponent(name)}&next=${encodeURIComponent(location.origin)}`

	return (
		<main className="sign-in">
			<h1>roster</h1>

			{props.said !== undefined && (
				<p className="bad" role="alert">
					{props.said}
				</p>
			)}

			{/*
				Not a form nobody can use. `Vouch.Verify` refuses a password here
				whatever is typed, and refuses it **the same way a wrong one is
				refused** -- so a form drawn for a tenant with the password off is
				one whose every answer is "no" with nothing to say why
				(`server/vouch/vouch.go`).
			*/}
			{offers.password && (
				<Form
					onSubmit={(e) => {
						e.preventDefault()

						const f = new FormData(e.currentTarget)
						// An address where what was typed has an `@`, which no
						// alias does, and an alias where it has none: a person
						// signs in by a proved address of theirs
						// (`docs/usage/ways-in.md`), here as at a front door.
						const who = String(f.get('alias') ?? '').trim()
						void auth
							.signIn({
								...(who.includes('@') ? { address: who } : { alias: who }),
								secret: new TextEncoder().encode(String(f.get('password') ?? '')),
							})
							.then(answered)
							.catch(refused)
					}}
				>
					<Field label="who" name="alias" autoFocus />
					<Field label="password" name="password" type="password" />
					<Button type="submit">sign in</Button>

					{/* One answer however it was wrong. Which of "no such person",
					    "wrong password" and "locked" it was is an oracle, and the
					    lockout in `server/vouch` is what makes guessing expensive. */}
					{bad && <p className="bad">no</p>}
					{routed !== null && (
						<p className="bad" role="alert">
							{routed}
						</p>
					)}
				</Form>
			)}

			{/* After the form and under a rule, as `#lib/signin.tsx` draws them
			    and for its reason: somebody with a password types it without
			    reading the page. The rule only when there is something on both
			    sides of it. */}
			{offers.password && doors.length > 0 && <p className="or">or</p>}

			{doors.length > 0 && (
				<Section className="providers">
					{doors.map((p) => (
						<ButtonAnchor key={p.name} className="button" href={through(p.name)}>
							<span className="mark" aria-hidden="true" />
							<span className="with">sign in with</span>
							<span className="who">{p.name}</span>
						</ButtonAnchor>
					))}
				</Section>
			)}

			{!offers.password && doors.length === 0 && (
				<p className="note">
					This organisation signs in through a directory, so there is no password
					to type here — and it has not said where its sign-in page is, so this
					page cannot send you to one. Until it does, the account page is where
					somebody arrives through their provider.
				</p>
			)}

			<p>
				The organisation is the name this page is at, so there is nothing
				to pick.
			</p>
		</main>
	)
}

/**
 * panelTransports is what the panel has beside the page's own transport: this
 * plane with no wall, and its `dev` door, which takes the panel's edits as
 * whoever is signed in. Only the sandbox has either: the server is inside the
 * page there, so "past the wall" is the page looking at its own
 * memory (`wasm/main.go`). Against a served deployment there is no such
 * transport to dial, the panel is never handed one, and the switch is not
 * offered -- which is the guard, and the whole of it.
 */
function panelTransports(): PanelTransports | undefined {
	if (import.meta.env['VITE_SANDBOX'] === undefined || sandbox === null) return undefined

	return { ungated: sandbox.dial('drpcUserUngated'), dev: sandbox.dial('drpcUser', 'dev') }
}

interface PanelTransports {
	ungated: Transport
	dev: Transport
}

async function run(transport: Transport): Promise<void> {
	// A link a front door handed this browser, when the address says so. Spent
	// before anything else, because the session it ends in is what `which`
	// below asks about; and spent by the page rather than by a route, because a
	// path that is not a file **is** the page (`cmd.ConsoleMount`), so there is
	// no server route to add. The address is put back first, so that a reload or
	// a bookmark does not carry a link that is already spent -- one answer for a
	// refused link, in the user console, for `SignIn`'s reason.
	if (location.pathname === '/callback') {
		const link = new URLSearchParams(location.search).get('link') ?? ''
		history.replaceState(null, '', '/')
		if (link !== '') {
			await auth.signIn({ link }).catch((e: unknown) => console.error('the link was refused:', e))
		}
	}

	const panel = panelTransports()

	const draw = (app: App, signedIn: boolean, out: () => void, said?: string, refused?: { e: unknown }): void => {
		root.render(
			<StrictMode><AppUI><PicturesFrom.Provider value={pictures}>
				<Provider app={app}>
					<Shell
						signedIn={signedIn}
						onSignIn={() => void boot()}
						onSignOut={out}
						writes={writes(transport)}
						panel={panel}
						said={said}
						refused={refused}
					/>
				</Provider>
			</PicturesFrom.Provider></AppUI></StrictMode>,
		)
	}

	/**
	 * boot draws the page for whoever the browser's session is: the form for
	 * nobody, and otherwise their store, opened and filled from the mirror
	 * before anything is drawn over it.
	 *
	 * The store is the caller's, so it is opened once there is one and let go
	 * of when there stops being one -- on a sign-out in any tab, and when a
	 * call is refused for a session that is not this store's (`caller.ts`).
	 * It was opened once for the page's lifetime, before anybody signed in,
	 * which made everybody who signed in on this browser one store.
	 *
	 * Named `roster`, as the admin console's is, and kept apart from it by
	 * whose it is, which matters because a `roster.Holder` is a roster
	 * operator on one page and a roster user on the other: a session of this
	 * plane and one of the control plane are never one name, and the sandbox
	 * names it for the page (`user`), as it did before a store was a session's.
	 *
	 * `said` is what the form says first, when there is one to draw: that the
	 * sign-out before it could not clear this browser (`stillHere`).
	 */
	async function boot(said?: string): Promise<void> {
		let identity: string | null
		try {
			identity = await which(transport)
		} catch (err) {
			console.error('cannot tell who is signed in:', err)
			identity = null
		}
		if (identity === null) {
			calls?.drop()
			// And what the sign-in made as the page opened was refused with,
			// the once it is drawn.
			const refused = refusedAtOpen ?? undefined
			refusedAtOpen = null
			return draw(nobody(transport), false, () => {}, said, refused)
		}

		const app = await open(transport, { name: 'roster', identity }, calls !== null)

		// Letting go of it: forgetting it first when its caller signed out,
		// and in either case asking again whom to draw for, once it is closed
		// -- saying on the form when the forget did not reach this browser's
		// copy, rather than leaving the person to believe nothing is here.
		const leave = (forget: boolean): void => {
			void letGo(app, forget).then(
				() => boot(),
				() => boot(stillHere),
			)
		}
		const hold = calls?.hold(identity, leave)

		/**
		 * Signing out deletes the row, which is the part that matters: the key
		 * is dead in every tab that had it, immediately -- and every other tab
		 * is told, and forgets what it held for this caller as this one does.
		 */
		const out = (): void => {
			void auth.signOut({}).finally(() => {
				go([], true)
				if (hold !== undefined) hold.out()
				else leave(true)
			})
		}

		draw(app, true, out)
	}

	// Who is signed in is the server's to say, and the cookie is the browser's
	// to send -- so a reload keeps the place the address bar names rather than
	// asking somebody who is still signed in to sign in again.
	void boot()
}

/**
 * Shell is what is on the screen either way -- the sign-in form or the page --
 * and, in a development build, payday's window over this store beneath both.
 * Beneath both on purpose: the window is for looking at what the page is doing,
 * and a page that is refusing a sign-in is doing something worth looking at.
 */
function Shell(props: {
	signedIn: boolean
	onSignIn: () => void
	onSignOut: () => void
	writes: Writes
	panel: PanelTransports | undefined
	said?: string | undefined
	refused?: { e: unknown } | undefined
}): React.ReactNode {
	return (
		<>
			{props.signedIn ? (
				<Page onSignOut={props.onSignOut} writes={props.writes} />
			) : (
				<SignIn onDone={props.onSignIn} said={props.said} refused={props.refused} />
			)}
			<Devtools {...props.panel} />
		</>
	)
}

void connect().then((transport) => {
	auth = createClient(AuthService, transport)
	void run(transport)
})
