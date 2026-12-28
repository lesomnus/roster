import { tenantConsole } from './runtime.js'
import { Button, ButtonAnchor, Section } from '@lesomnus/nox'
import { Field, Form } from '#lib/presentation.js'
/**
 * Where the page starts.
 *
 * Two things happen before React does, and both have to: the transport is
 * decided, and the store is opened and filled from its mirror. Rendering over a
 * store that has not been hydrated is rendering a spinner for something the tab
 * already had.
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
import { letGo, nobody, open, stillHere } from '#lib/store.js'
import { CodesKept, kept, left, onward, Second, type Left } from '#lib/second.js'
import { Page } from './page.js'
import { AdminRouting, resetAdminRoute, switchSandboxConsole } from './routes.js'
import type { Sandbox } from '#lib/sandbox.js'
// payday's panel, where this build has one; see `devtools.tsx`.
import { Devtools } from '#lib/devtools.js'
import { AppUI } from '#lib/presentation.js'
import '@lesomnus/nox/styles.css'
import '#lib/style.css'

// A deployed console always calls the listener that served it.
const ADDR = import.meta.env.DEV
	? import.meta.env['VITE_ADDR'] ?? (tenantConsole ? 'http://localhost:8080' : 'http://localhost:8081')
	: location.origin
const callerName = () => tenantConsole ? 'user' : 'console'
const pictures: Pictures = import.meta.env.VITE_SANDBOX === undefined ? { route: ADDR } : { call: true }

const root = createRoot(document.getElementById('root') as HTMLElement)

/**
 * The transport, and the only thing that changes between a real server and a
 * sandbox.
 *
 * `npm run dev:sandbox` compiles the whole server into the page: a reload is a
 * fresh deployment, no backend to start, nothing to migrate. Everything above
 * this line is transport-blind, which is what makes the sandbox worth having --
 * code that only ever ran against a fake is code that has never run.
 *
 * `credentials: 'include'` on every real call, or the browser neither receives
 * the cookie a sign-in sets nor sends it back — a login that works in `curl`
 * and does nothing here, with no error anywhere. The sandbox needs none of it;
 * see `sandbox.ts` for why the cookie cannot work over a message port and why
 * nothing above notices.
 */
async function connect(): Promise<Transport> {
	if (import.meta.env.VITE_SANDBOX === undefined) {
		calls = caller(callerName(), held)

		return createConnectTransport({
			baseUrl: ADDR,
			fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }),
			// What an event's `Any` holds, which Connect's JSON reads only with its
			// type registered (`ts/gen/events.ts`): empty while roster keeps no past.
			jsonOptions: { registry: events },
			interceptors: [calls.interceptor],
		})
	}

	const { start } = await import('#lib/sandbox-page.js')
	sandbox = await start()
	const transport = tenantConsole ? sandbox.dial('drpcUser') : sandbox.transport

	// Signed in as the operator the sandbox seeds, where the flag asks for it:
	// the call the form makes, once, before the form would be drawn. Written
	// with a dot so a build without the flag leaves the import out (`#lib/
	// sandbox-seeded.ts`).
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

// The sandbox, once started, for `tenants()` to dial its second server on.
let sandbox: Sandbox | null = null

/**
 * Whose store the page draws, and when it lets go of it (`caller.ts`): a
 * served page's, whose session is a cookie every tab shares. Null in the
 * sandbox, which has no cookie and whose server believes the page.
 */
let calls: Caller | null = null

/**
 * which is who the page draws for: the name the server gives the store of the
 * session this browser holds (`AuthService.Which`), or null for none.
 *
 * The sandbox has no session to name: its server believes whoever the page
 * says (`sandbox.ts`), so whether anybody is signed in is `Me.Get`'s to say,
 * and the store is named for the page, as it was before stores were named for
 * sessions.
 */
async function which(transport: Transport): Promise<string | null> {
	if (calls === null) {
		return createClient(MeService, transport)
			.get({})
			.then(
				() => identityOf(callerName()),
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
 * Signing in is an **RPC**, like everything else this app offers.
 *
 * It was an HTTP endpoint, which made it the one call every client implemented
 * by reading a document rather than generating from the schema. It is
 * `AuthService` now and this file calls it with a generated client.
 *
 * What comes back is empty. The credential is a cookie the browser stores,
 * sends and never shows this page — script that can read one is script that can
 * send it somewhere else.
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
	if (tenantConsole && c.code === Code.FailedPrecondition) return { bad: false, routed: c.rawMessage.replace(/^(alias|address): /, '') }

	return { bad: true, routed: null }
}

function SignIn(props: { onDone: () => void; said?: string | undefined; refused?: { e: unknown } | undefined }): React.ReactNode {
	// A refusal the page met before the form was drawn is said as one typed
	// here is, with the reason already where `refused` below puts it.
	const first = props.refused === undefined ? { bad: false, routed: null } : refusal(props.refused.e)
	const [pending, setPending] = useState(false)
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
		setPending(false)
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
		void onward(m, (req) => auth.enrol(req)).then(next => {
			setMore(next)
			setPending(false)
		}).catch(refused)
	}

	// What this name lets somebody in with, asked before the form is drawn.
	//
	// `undefined` while it is in flight: the form is **not** drawn optimistically
	// and then taken away, because the flicker would be on the page of exactly the
	// tenant it is wrong for. One round trip on a page that is about to make
	// another is a price worth the absence of that.
	const [offers, setOffers] = useState<Offers | undefined>(tenantConsole ? undefined : { password: true, providers: [], frontDoor: '' })

	useEffect(() => {
		if (!tenantConsole) return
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

	async function login(alias: string, host?: string) {
		if (import.meta.env.VITE_SANDBOX === undefined || !sandbox || pending) return
		setPending(true)
		try {
			const { signInAsSeeded } = await import('#lib/sandbox-seeded.js')
			const transport = host ? sandbox.dial('drpcUser') : sandbox.transport
			const response = await signInAsSeeded(transport, alias, host)
			if (left(response) !== null) throw new Error('Additional verification required')
			if (Boolean(host) === tenantConsole) return props.onDone()
			switchSandboxConsole(!!host)
			await run(transport)
		} catch (error) {
			refused(error)
		}
	}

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

	return <>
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
						if (pending) return
						setPending(true)

						const f = new FormData(e.currentTarget)
						// An address where what was typed has an `@`, which no
						// alias does, and an alias where it has none: a person
						// signs in by a proved address of theirs
						// (`docs/usage/ways-in.md`), here as at a front door.
						const who = String(f.get('alias') ?? '').trim()
						void auth
							.signIn({
								...(tenantConsole && who.includes('@') ? { address: who } : { alias: who }),
								secret: new TextEncoder().encode(String(f.get('password') ?? '')),
							})
							.then(answered)
							.catch(refused)
					}}
				>
					<Field label={tenantConsole ? 'who' : 'operator'} name="alias" {...(tenantConsole ? {} : { defaultValue: 'admin' })} autoFocus />
					<Field label="password" name="password" type="password" />
					<Button type="submit" disabled={pending}>sign in</Button>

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

			{tenantConsole ? <p>The organisation is the name this page is at, so there is nothing to pick.</p>
				: <p>Run <code>roster init</code> first. It prints the operator and their password once.</p>}
		</main>
		{import.meta.env.VITE_SANDBOX !== undefined && sandbox && (
			<div className="sandbox-logins" role="group" aria-label="Sandbox accounts">
				<Button aria-label="Operator · Admin" disabled={pending} onClick={() => void login('admin')}><span>Operator<small>Admin</small></span></Button>
				<Button aria-label="Operator · Viewer" disabled={pending} onClick={() => void login('viewer')}><span>Operator<small>Viewer</small></span></Button>
				<Button aria-label="Contoso · Owner" disabled={pending} onClick={() => void login('admin', 'contoso.roster.example')}><span>Contoso<small>Owner</small></span></Button>
				<Button aria-label="Northwind · Owner" disabled={pending} onClick={() => void login('admin', 'northwind.roster.example')}><span>Northwind<small>Owner</small></span></Button>
			</div>
		)}
	</>
}

/**
 * tenants is the store and the clients the tenants screen draws from.
 *
 * The **same** transport the rest of the page uses, because there is one
 * listener now: `admin.http` serves the page, signs the operator in, and
 * answers about tenants. It was a second transport to a second origin, which
 * a `__Host-` cookie could never have reached (#27).
 *
 * In the sandbox it is the second server the one instance publishes, dialed by
 * name -- the same databases, the same signed-in operator (`wasm/main.go`).
 *
 * The clients come back beside the store because not everything is a read of a
 * row: a reset answers with a secret that is never written down, so there is
 * nothing for the store to hold and nothing for it to redraw.
 */
async function tenants(transport: Transport, identity: string): Promise<CustomerStore | null> {
	const at =
		import.meta.env.VITE_SANDBOX !== undefined ? (sandbox?.dial('drpcAdmin') ?? null) : transport
	if (at === null) return null

	// A store of its own beside the page's, for the same caller: its rows are
	// another plane's, and one store holding both would have them overwrite
	// each other by identifier. The same session names both, so the same
	// name for whose they are -- and the sandbox's, named for the page.
	const whose = calls === null ? await identityOf('console:admin') : identity

	return { app: await open(at, { name: 'roster-admin', identity: whose }, calls !== null), writes: writes(at) }
}

type CustomerStore = { app: App; writes: Writes }

const initialTenantConsole = tenantConsole

async function run(transport: Transport): Promise<void> {
	auth = createClient(AuthService, transport)
	// Only the tenant listener accepts a link from the account front door.
	if (tenantConsole && location.pathname === '/callback') {
		const link = new URLSearchParams(location.search).get('link')
		history.replaceState(null, '', '/')
		if (link) await auth.signIn({ link }).catch((e: unknown) => console.error('the link was refused:', e))
	}

	const control = tenantConsole || sandbox || !calls ? transport : createConnectTransport({
		baseUrl: ADDR + '/control',
		fetch: (input, init) => fetch(input, { ...init, credentials: 'include' }),
		jsonOptions: { registry: events },
		interceptors: [calls.interceptor],
	})
	// Me is served next to Auth on both listeners. Only the operator
	// workspace also has a separate customer store.
	const primary: Transport = control === transport ? transport : {
		unary: (method, ...args) => (method.parent === MeService ? transport : control).unary(method, ...args),
		stream: (method, ...args) => (method.parent === MeService ? transport : control).stream(method, ...args),
	}
	const primaryWrites = writes(control)
	const ungated = sandbox?.dial(tenantConsole ? 'drpcUserUngated' : 'drpcUngated')
	const dev = tenantConsole ? sandbox?.dial('drpcUser', 'dev') : sandbox?.dev
	const customerTools = tenantConsole ? undefined : sandbox?.dial('drpcAdminUngated')
	const customerDev = tenantConsole ? undefined : sandbox?.dial('drpcAdmin', 'dev')

	const draw = (
		app: App,
		signedIn: boolean,
		theirs: CustomerStore | null,
		out: () => void,
		said?: string,
		refused?: { e: unknown },
	): void => {
		root.render(
			<StrictMode><AppUI><PicturesFrom.Provider value={pictures}>
				<Provider app={app}>
					<AdminRouting key={callerName()}>
						{!signedIn ? <SignIn onDone={() => void boot()} said={said} refused={refused} />
							: tenantConsole ? <Page mode="tenant" onSignOut={out} writes={primaryWrites} />
							: <Page mode="operator" onSignOut={out} controlWrites={primaryWrites} controlUngated={ungated} controlDev={dev}
								tenants={theirs?.app ?? null} writes={theirs?.writes ?? null} ungated={customerTools} dev={customerDev} />}
						{(!signedIn || tenantConsole) && <Devtools ungated={ungated} dev={dev} />}
					</AdminRouting>
				</Provider>
			</PicturesFrom.Provider></AppUI></StrictMode>,
		)
	}

	/**
	 * boot draws the page for whoever the browser's session is: the form for
	 * nobody, and otherwise their stores, opened and filled from the mirror
	 * before anything is drawn over them.
	 *
	 * A store is the caller's now, so it is opened here, once there is a
	 * caller, and let go of when there stops being one -- not opened once for
	 * the page's lifetime before anybody signed in, which made everybody who
	 * signed in on this browser one store. Asked again on a sign-in, on a
	 * sign-out in any tab, and when a call is refused for a session that is
	 * not this store's (`caller.ts`).
	 *
	 * `said` is what the form says first, when there is one to draw: that the
	 * sign-out before it could not clear this browser (`stillHere`).
	 */
	async function boot(said?: string): Promise<void> {
		let identity: string | null
		try {
			identity = await which(transport)
		} catch (err) {
			// A server that could not say is a sign-in like any other: what to
			// do about it is the person's.
			console.error('cannot tell who is signed in:', err)
			identity = null
		}
		if (identity === null) {
			calls?.drop()
			if (import.meta.env.VITE_SANDBOX !== undefined && sandbox && tenantConsole !== initialTenantConsole) {
				switchSandboxConsole(initialTenantConsole)
				return run(initialTenantConsole ? sandbox.dial('drpcUser') : sandbox.transport)
			}
			// The window a development build draws beneath the form has a
			// store to look at, and it is nobody's.
			// And what the sign-in made as the page opened was refused with,
			// the once it is drawn.
			const refused = refusedAtOpen ?? undefined
			refusedAtOpen = null
			return draw(nobody(transport), false, null, () => {}, said, refused)
		}

		const app = await open(primary, { name: 'roster', identity }, calls !== null)
		// Opened beside it rather than inside the screen, so that a page which
		// never opens the tenants tab still pays for it once and a page that
		// does draws immediately. It is a store, not a call.
		const theirs = tenantConsole ? null : await tenants(transport, identity)

		/**
		 * Letting go of both stores: forgetting them first when their caller
		 * signed out -- the rows, the answers, the mirror, and the writes never
		 * sent, which are that caller's -- and in either case asking again whom
		 * to draw for, once both are closed. A forget that did not reach this
		 * browser's copy is said on the form, rather than left for the person
		 * to believe nothing of theirs is here.
		 */
		const leave = (forget: boolean): void => {
			const stores = theirs === null ? [app] : [app, theirs.app]
			void Promise.allSettled(stores.map((v) => letGo(v, forget))).then((vs) =>
				boot(vs.some((v) => v.status === 'rejected') ? stillHere : undefined),
			)
		}
		const hold = calls?.hold(identity, leave)

		/**
		 * Signing out deletes the row, which is the part that matters: the key
		 * is dead in every tab that had it, immediately, which is the thing a
		 * self-contained token cannot do -- and every other tab is told, and
		 * forgets what it held for this caller as this one does.
		 */
		const out = (): void => {
			void auth.signOut({}).finally(() => {
				// Back to the first screen, replacing rather than pushing: the
				// screens this session was on are not somewhere the next sign-in
				// should be able to step back into.
				resetAdminRoute()
				if (hold !== undefined) hold.out()
				else leave(true)
			})
		}

		draw(app, true, theirs, out)
	}

	// Who is signed in is the server's to say, and the cookie is the browser's
	// to send -- so a reload keeps the place the address bar names rather than
	// asking an operator who is still signed in to sign in again.
	await boot()
}

void connect().then(transport => run(transport))
