/**
 * The account app's page: sign in, and the account.
 *
 * # The same client as the admin console, one origin over
 *
 * Everything this page reads or writes about the person is a Connect call to
 * **this** origin -- `/roster.MeService/Get` and the rest -- which `roster
 * account serve` hands on to roster as the person (`frontdoor.Door.Proxy`). So
 * this is `ts/gen` and the same store the admin console uses, with the transport
 * pointed at `location.origin`; nothing here knows roster's address, and the
 * browser never holds a roster token.
 *
 * What is not a Connect call is the app's own protocol: the sign-in itself
 * (`/session`, `/session/continue`, a provider's round trip through `/login`
 * and `/ways`), `/providers` which the page needs before it has a session, and
 * the two flows a mailed link finishes (`/recover`, `/verify`), because roster
 * mints and the app delivers.
 *
 * # Every write names the person's own row
 *
 * There is no self-only verb in roster (CLAUDE.md, *no self-only twin of a
 * verb*): the page calls `Holder.Update`, `Email.Add`, `Credential.Set`,
 * `Credential.Enrol`, `Credential.Erase`, `Delegation.Erase`, `ApiKey.Issue` and `ApiKey.Erase`
 * with the reference `Me.Get` answered, and roster's layer lets a person write
 * their own row. The role the deployment gave them has to name each method --
 * a delegation narrows to the intersection -- so a section whose call the role
 * does not cover says so rather than drawing a button that would be refused.
 *
 * Two take no reference at all and need no role, because they are about
 * nobody but the caller: `Me.SignOutEverywhere` and -- where the operator
 * offers it -- `Me.Leave`, deleting the account.
 */

import { Code, ConnectError } from '@connectrpc/connect'
import { createConnectTransport } from '@connectrpc/connect-web'
import { StrictMode, useEffect, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { Provider, useApp, useCall, useList, useQuery } from '@lesomnus/payday/react'
import type { App } from '@lesomnus/payday/react'

import { ApiKeyService } from '#gen/app/apikey_svc_pb.js'
import { CredentialService } from '#gen/app/credential_svc_pb.js'
import { DelegationService } from '#gen/app/delegation_svc_pb.js'
import { EmailService } from '#gen/app/email_svc_pb.js'
import { IdentityService } from '#gen/app/identity_svc_pb.js'
import { MeService, type SignInKey } from '#gen/app/me_pb.js'
import { events } from '#gen/events.js'
import { HolderService } from '#gen/roster/payday/holder_svc_pb.js'
import { covers } from '#lib/covers.js'
import { delegationState, expiries, expiresAt, until, useDelegationClock } from '#lib/expiry.js'
import { terminalSignIn } from '#lib/key-words.js'
import { b64url, SignIn } from '#lib/signin.js'
import { vendor, type Vendor } from '#lib/issuer-mark.js'
import { Banner, Picture } from '#lib/picture.js'
import { Qr } from '#lib/qr.js'
import * as recovery from '#lib/recovery.js'
import { reprofiled } from '#lib/profile.js'
import { PersonalProfiles } from '#lib/profile-providers.js'
import { ConnectedApps } from '#lib/connected-apps.js'
import { Accounts, elsewhere, Links, TimeZone, written, type Account, type Link } from '#lib/profile-fields.js'
import { ErrorPopover } from '#lib/presentation.js'
import { caller } from '#lib/caller.js'
import { letGo, open, stillHere } from '#lib/store.js'
import { Button, Section, CopyButton, Form, PageToolbar, SectionHeading, SectionLayout, Skeleton, Table, TableBody, TableRow, TableCell } from '@lesomnus/nox'
import { type Asked, ending, mayCall } from './asked.js'
import { AccountUI, ChoiceField, Field, signInControls } from './ui.js'
import { EmployeeBadge } from './badge.js'
import '@lesomnus/nox/styles.css'
import './style.css'

// The preview owns its API responses in browser memory; a shipped build never
// imports it. Its store has no disk mirror, so a reset also forgets every edit.
const sandbox = import.meta.env.DEV && import.meta.env['VITE_ACCOUNT_SANDBOX'] === '1'
	? (await import('./sandbox.js')).start()
	: null
const request = sandbox?.request ?? fetch
const root = createRoot(document.getElementById('root') as HTMLElement)
const draw = (children: React.ReactNode): void => root.render(<AccountUI>{sandbox?.panel}{children}</AccountUI>)

/** Providers is what `/providers` says: who this front door is for, and how they arrive. */
interface Providers {
	tenant: { alias: string; name: string }
	providers: { name: string; issuer: string }[]
	terminal?: boolean
	password: boolean
	/** Whether this operator lets its people delete their own account (`TenantConfig.leave`). */
	leave?: boolean
	/** Whether a recovery link can be had here: passwords offered, and mail to send it by. */
	recover?: boolean
	/** Whether a link that deletes an account can be had here: leaving offered, and mail to send it by. */
	leaveLink?: boolean
	/** Whether this operator says a password signs nobody in without a second factor (`TenantConfig.second_factor`). */
	secondFactor?: boolean
	/** Whether this operator lets its people keep recovery codes (`TenantConfig.recovery_codes`). */
	recoveryCodes?: boolean
}

async function providers(): Promise<Providers | null> {
	const res = await request('/providers')
	if (!res.ok) return null

	return (await res.json()) as Providers
}

const json = (body: unknown): RequestInit => ({
	method: 'POST',
	headers: { 'content-type': 'application/json' },
	body: JSON.stringify(body),
})

function uuid(v: Uint8Array | undefined): string {
	if (v === undefined || v.length !== 16) return ''
	const h = [...v].map((b) => b.toString(16).padStart(2, '0')).join('')

	return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`
}

function when(v: { seconds: bigint } | undefined): string {
	if (v === undefined) return ''

	return new Date(Number(v.seconds) * 1000).toISOString().replace('T', ' ').slice(0, 16)
}

function said(e: unknown): string {
	return e instanceof Error ? e.message : 'no'
}

/** why is what a plain-text refusal from this app's own endpoints says. */
async function why(res: Response): Promise<string> {
	const text = (await res.text()).trim()

	return text === '' ? `that did not work (${res.status})` : text
}

const ref = (id: Uint8Array) => ({ key: { case: 'id' as const, value: id } })

/** brandOf is what to call the operator this front door is for. */
function brandOf(of: Providers): string {
	return of.tenant.name !== '' ? of.tenant.name : of.tenant.alias
}

/** Account is the signed-in page, section by section. */
function Account(props: { of: Providers; onSignOut: () => void; onLeft: (forgotten: string) => void }): React.ReactNode {
	const me = useQuery(MeService.method.get, {})

	if (me.state === 'pending') return <main className="loading" aria-label="Loading your account"><Skeleton width="100%" height={120} /></main>
	if (me.state === 'error' || me.data === undefined) {
		return (
			<main className="error">
				<p>cannot read your record</p>
				<Button onClick={props.onSignOut}>sign out</Button>
			</main>
		)
	}

	const v = me.data
	const own = v.id
	// What they hold, and what is theirs to do to their own account -- which
	// nobody is bound and `own` answers apart (`MeGetResponse.own`). This page
	// is somebody's own account, so it draws by both.
	const held = [...v.methods, ...v.own]
	const may = (method: string): boolean => held.some((m) => covers(m, method))

	return (
		<div className="account">
			<div className="account-backdrop" aria-hidden="true" />
			<main>
				<div className="account-opening">
					<div className="account-header-track">
						<PageToolbar className="account-header" actions={<Button className="account-sign-out" effect="none" aria-label="sign out" title="Sign out" onClick={props.onSignOut}>
							<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M9 5H5a2 2 0 0 0-2 2v10a2 2 0 0 0 2 2h4M9 12h12m-5-5 5 5-5 5" /></svg>
						</Button>}>
							<h1 className="account-brand" aria-label={brandOf(props.of)}><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 3h7v7H3zm11 0h7v7h-7zM3 14h7v7H3zm11 0h7v7h-7z" fill="currentColor" /></svg></h1>
						</PageToolbar>
					</div>
					<EmployeeBadge own={own} alias={v.alias} brand={brandOf(props.of)} effective={v.effectiveProfile} mayRead={may('/roster.HolderService/Get')}
						mayUpdate={may('/roster.HolderService/Update')} mayPortray={may('/roster.HolderService/Portray')}
						mayPortrait={may('/roster.HolderService/Portrait')} provisioned={v.provisionedThrough} />
				</div>
				<div className="account-settings" id="account-details">
				<SectionLayout maxWidth="var(--account-content-width)">
				{v.identities.length === 0 && !v.credentials.some((c) => c.kind === 'password') && (
					<NoWayIn connect={props.of.providers.length > 0} password={props.of.password} />
				)}
				<Profile own={own} alias={v.alias} provisioned={v.provisionedThrough} may={may} providers={!!v.effectiveProfile} />
				{v.effectiveProfile && <PersonalProfiles id={own} key={uuid(own)} may={may} />}
				<Ways of={props.of} own={own} identities={v.identities} credentials={v.credentials} may={may} />
				{may('/roster.EmailService/List') ? <Addresses own={own} may={may} /> : (
					<Section className="account-section">
						<SectionHeading title="addresses" />
						<Needs method="/roster.EmailService/List" />
					</Section>
				)}
				<Password own={own} has={v.credentials.some((c) => c.kind === 'password')} offered={props.of.password} may={may} />
				<Factors
					own={own}
					alias={v.alias}
					brand={props.of.tenant.name || props.of.tenant.alias}
					may={may}
					// The tenant asks for a second factor, and this person signs in, or
					// will, with a password: one they have, or the one somebody with no
					// account at a provider is to choose.
					asked={props.of.secondFactor === true && (v.credentials.some((c) => c.kind === 'password') || v.identities.length === 0)}
					codes={props.of.recoveryCodes === true}
				/>
				<Sessions own={own} may={may} onSignOut={props.onSignOut} />
				{props.of.terminal === true && <Terminal may={may} />}
				<Keys own={own} tenant={v.tenant} keys={v.keys} may={may} />
				{v.connectedAppsEnabled && <ConnectedApps key={'apps-' + uuid(own)} holder={own} may={may} />}
				{/* Not to somebody a directory provisions, whom roster refuses it: the directory says when they leave. */}
				{props.of.leave === true && v.provisionedThrough === '' && (
					<Leave
						of={props.of}
						alias={v.alias}
						identities={v.identities}
						password={v.credentials.some((c) => c.kind === 'password')}
						proved={v.emails.filter((e) => e.dateVerified !== undefined).map((e) => e.address)}
						onSignOut={props.onSignOut}
						onLeft={props.onLeft}
					/>
				)}
				</SectionLayout>
				</div>
			</main>
		</div>
	)
}

/**
 * NoWayIn is said above the rest whenever the person signed in here has no
 * account connected and no password: they are in by a link, or by a sign-in
 * that will not come again, and cannot sign in again until they have one. Read
 * from the record and not from how they came, so it is said until it is no
 * longer so, and offers what the tenant offers.
 */
function NoWayIn(props: { connect: boolean; password: boolean }): React.ReactNode {
	return (
		<Section className="account-section no-way-in" aria-label="no way in yet">
			<h2>you cannot sign in again yet</h2>
			<p>
				You have no way of your own to sign in: when this session ends, you cannot come back until you
				{props.connect && props.password ? ' connect an account or set a password' : props.connect ? ' connect an account' : props.password ? ' set a password' : ' are given a way in'}.
			</p>
			{props.connect && <p><a href="#signs-in-with">connect an account</a></p>}
			{props.password && <p><a href="#password">set a password</a></p>}
			{!props.connect && !props.password && <p className="note">This organisation offers neither here; whoever administers it gives you one.</p>}
		</Section>
	)
}

/** Needs says which grant a section is waiting on, instead of drawing a dead button. */
/**
 * said is what `/callback` left in the URL after a *connect*, taken out of it.
 *
 * The account app is one screen with no router, so a word in the query is how a
 * round trip that ended at a directory says how it went. It is read once and
 * removed, because a reload should not repeat an answer about something that
 * happened before it.
 */
const landed = ((): { why: string; at: string } | null => {
	const q = new URLSearchParams(window.location.search)
	const why = q.get('link')
	if (why === null) {
		return null
	}

	window.history.replaceState(null, '', window.location.pathname)

	return { why, at: q.get('at') ?? '' }
})()

/**
 * waiting is the `user_code` a terminal's complete URL carried, if this browser
 * followed one -- so somebody who clicked the link does not retype what they were
 * about to type.
 */
const waiting = ((): string | null => {
	const v = new URLSearchParams(window.location.search).get('user_code')
	if (v === null) {
		return null
	}

	window.history.replaceState(null, '', window.location.pathname)

	return v.toUpperCase()
})()

/** Explain a failed connection in the section where it was started. */
function linkError(v: { why: string; at: string }): string | null {
	switch (v.why) {
		case 'ok':
			return null
		case 'taken':
			return `that ${v.at} account is already a way in for somebody here`
		case 'already':
			return `you already sign in with ${v.at}`
		case 'routed':
			// One of a domain's people, whose organisation says they sign in
			// through their domain's own connection only (`routed_only`).
			return `${v.at} is not added: people with your organisation's address sign in here through its own connection only`
		default:
			return `${v.at} could not be added`
	}
}

function Needs(props: { method: string }): React.ReactNode {
	return <p className="none">this needs a role naming {props.method}</p>
}

type ProfileProps = {
	own: Uint8Array
	alias: string
	providers: boolean

	// Directory provisioning governs the account lifecycle. Its SCIM values
	// are a separate read-only profile source.
	provisioned: string
	may: (m: string) => boolean
}

function Profile(props: ProfileProps): React.ReactNode {
	// A provider selection grants no right to read or write a holder.
	// Only the existing holder permissions decide whether to open the editor.
	const missing = ['/roster.HolderService/Get', '/roster.HolderService/Update'].find(method => !props.may(method))
	return <Section className="account-section">
		<SectionHeading title="you" />
		<p><code>{props.alias}</code></p>
		{props.provisioned !== '' && <p className="note directory">
			Your organisation provisions this account through <code>{props.provisioned}</code>.
			Directory updates keep your original Roster profile intact.
		</p>}
		{missing ? <Needs method={missing} /> : <RosterProfile {...props} />}
	</Section>
}

function RosterProfile(props: ProfileProps): React.ReactNode {
	const row = useQuery(HolderService.method.get, { ref: ref(props.own) })
	const update = useCall(HolderService.method.update)
	const [error, setError] = useState<string | null>(null)
	const [saveButton, setSaveButton] = useState<HTMLButtonElement | null>(null)
	const [draft, setDraft] = useState<Partial<Record<'display_name' | 'picture' | 'locale' | 'time_zone', string>>>({})
	// The two lists, where this form has changed them; else as they are stored.
	const [lists, setLists] = useState<{ accounts?: Account[]; links?: Link[] }>({})
	// Untouched fields follow card edits; locally edited fields keep their
	// unsaved values when another view refreshes the same holder query.
	const input = (name: keyof typeof draft, value: string | undefined) => ({
		value: draft[name] ?? value ?? '',
		disabled: update.state === 'pending',
		onChange: (event: React.ChangeEvent<HTMLInputElement>) => {
			const next = event.currentTarget.value
			setDraft(current => ({ ...current, [name]: next }))
			setError(null)
		},
	})
	const stored = row.state === 'ok' ? elsewhere(row.data?.profile) : { accounts: [], links: [] }
	const accounts = lists.accounts ?? stored.accounts
	const links = lists.links ?? stored.links
	const timeZone = draft.time_zone ?? (row.state === 'ok' ? row.data?.profile?.timeZone : undefined) ?? ''

	return (
		<>
			{props.providers && <>
				<h3>Original Roster profile</h3>
				<p className="note">Changes here update Roster only. Values supplied by a directory, Slack or GitHub are read-only here.</p>
			</>}
			{row.state === 'error' && <p role="alert" className="bad">Could not load your Roster profile.</p>}
			{row.state === 'ok' && row.data !== undefined && <Picture Button={Button} holder={row.data} may={props.may} />}
			{row.state === 'ok' && row.data !== undefined && <Banner Button={Button} holder={row.data} may={props.may} />}
			{row.state === 'ok' && row.data !== undefined && (
				<Form columns={2} aria-label={props.providers ? 'Original Roster profile' : undefined}
					className="profile"
					onSubmit={(e) => {
						e.preventDefault()
						const f = new FormData(e.currentTarget)
						const s = (k: string) => String(f.get(k) ?? '').trim()
						setError(null)
						void update
							.call({
								ref: ref(props.own),
								dateUpdated: row.data?.dateUpdated,
								// What this form draws, over the profile as it was read:
								// what their organisation says of them, which is not
								// theirs to change (`server/core/own.go`), and anything
								// this page does not draw, are sent as they are stored
								// (`#lib/profile.ts`).
								profile: reprofiled(row.data?.profile, {
									displayName: s('display_name'),
									picture: s('picture'),
									locale: s('locale'),
									timeZone,
									accounts: written(accounts),
									links: written(links),
								}),
							})
							.then(() => {
								setDraft({})
								setLists({})
							})
							.catch((e: unknown) => setError(said(e)))
					}}
				>
					<Field label="Display name" name="display_name" {...input('display_name', row.data.profile?.displayName)} />
					<Field label="Language" name="locale" {...input('locale', row.data.profile?.locale)} />
					<TimeZone value={timeZone} disabled={update.state === 'pending'} onChange={(next) => {
						setDraft(current => ({ ...current, time_zone: next }))
						setError(null)
					}} />
					<Field label="Picture URL" name="picture" {...input('picture', row.data.profile?.picture)} />
					<Accounts rows={accounts} disabled={update.state === 'pending'} onChange={(next) => {
						setLists(current => ({ ...current, accounts: next }))
						setError(null)
					}} />
					<Links rows={links} disabled={update.state === 'pending'} onChange={(next) => {
						setLists(current => ({ ...current, links: next }))
						setError(null)
					}} />
					{accounts.length > 0 && <p className="note accounts">
						your accounts elsewhere are what you say they are: nothing here checks them, and they are not a way to sign in
					</p>}
					<Button ref={setSaveButton} type="submit" disabled={update.state === 'pending'}>
						save
					</Button>
				</Form>
			)}
			{row.state === 'ok' && row.data !== undefined && <Organisation profile={row.data.profile} />}
			<ErrorPopover anchor={saveButton} message={error} onDismiss={() => setError(null)} />
		</>
	)
}

/**
 * Show the original organisation fields, where present. Only an administrator
 * can edit these values. The displayed profile can instead use a directory.
 */
function Organisation(props: { profile: { department: string; employeeNo: string; title: string } | undefined }): React.ReactNode {
	const p = props.profile
	const said = [
		{ name: 'title', value: p?.title ?? '' },
		{ name: 'department', value: p?.department ?? '' },
		{ name: 'employee no', value: p?.employeeNo ?? '' },
	].filter((v) => v.value !== '')
	if (said.length === 0) {
		return null
	}

	return (
		<>
			<dl className="organisation">
				{said.map((v) => (
					<div key={v.name}>
						<dt>{v.name}</dt>
						<dd>{v.value}</dd>
					</div>
				))}
			</dl>
			<p className="note organisation">
				Your organisation manages these Roster fields.
			</p>
		</>
	)
}

/**
 * Ways is how the person signs in: the password, and a row per directory this
 * operator offers.
 *
 * # A row per connection, not a button per provider
 *
 * This drew the identities the person had and then a button for **every**
 * connection the tenant has, which is one screen for two questions and gets the
 * common case wrong. An operator with Entra and GitHub registered, and somebody
 * who arrived through Entra, saw `add entra` beside `add github` -- and the first
 * of those is a round trip to Entra that ends in roster refusing it, because a
 * second identity at one provider is *a link that found the wrong row*
 * (`server/core/identity.go`). The only way to find that out was to go and come
 * back.
 *
 * So the list is the **connections**, each saying whether it is connected: the
 * one they used says who they are there and offers to unlink, and the one they
 * have not used offers to connect. Which is also the feature a tenant with two
 * directories wanted -- *I signed up with Entra and I would like GitHub too* is
 * one button, where it belongs, and the button that cannot work is not drawn.
 *
 * An identity at a provider the tenant no longer offers keeps its row, dim and
 * without a connect: a `Connection` is configuration and may be withdrawn, and
 * the way in it wrote is still a way in until somebody takes it back.
 */
function Ways(props: {
	of: Providers
	own: Uint8Array
	identities: { id: Uint8Array; provider: string; subject: string }[]
	credentials: { kind: string; name: string }[]
	may: (m: string) => boolean
}): React.ReactNode {
	const unlink = useCall(IdentityService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [bad, setBad] = useState<string | null>(null)
	const [error, setError] = useState(landed === null ? null : linkError(landed))
	const app = useApp()

	const link = (name: string): void => {
		if (sandbox !== null) {
			setError(null)
			void sandbox.provider(name)
				.then(() => app.queries.forget(MeService.method.get))
				.catch((e: unknown) => setError(said(e)))
			return
		}
		const f = document.createElement('form')
		f.method = 'POST'
		f.action = `/ways?connection=${encodeURIComponent(name)}`
		document.body.appendChild(f)
		f.submit()
	}

	const may = props.may('/roster.IdentityService/Attest')
	const ids = props.identities.filter((i) => !gone.includes(uuid(i.id)))
	const passwords = props.credentials.filter((c) => c.kind === 'password')

	const at = (name: string): { id: Uint8Array; provider: string; subject: string } | undefined =>
		ids.find((i) => i.provider === name)

	// The connections, then whatever the person holds that is not one of them.
	const rows: { provider: string; offered: boolean }[] = [
		...props.of.providers.map((p) => ({ provider: p.name, offered: true })),
		...ids
			.filter((i) => !props.of.providers.some((p) => p.name === i.provider))
			.map((i) => ({ provider: i.provider, offered: false })),
	]

	const off = (i: { id: Uint8Array }): void => {
		setBad(null)
		void unlink
			.call({ key: { case: 'id', value: i.id } })
			.then(() => setGone((was) => [...was, uuid(i.id)]))
			.catch((e: unknown) => setBad(said(e)))
	}

	return (
		<Section className="account-section" id="signs-in-with">
			<SectionHeading title="signs in with" />
			<Table>
				<TableBody>
					{passwords.map((c) => (
						<TableRow key="password">
							<TableCell>password</TableCell>
							<TableCell className="dim">{c.name === '' ? '' : c.name}</TableCell>
							<TableCell />
						</TableRow>
					))}
					{rows.map((r) => {
						const has = at(r.provider)

						return (
							<TableRow key={r.provider}>
								<TableCell className={r.offered ? undefined : 'dim'}>{r.provider}</TableCell>
								<TableCell className={has === undefined ? 'dim' : 'mono'}>
									{has === undefined ? 'not connected' : has.subject}
								</TableCell>
								<TableCell>
									{has !== undefined ? (
										/* `Identity.Erase` of their own, which everybody holds
										   over what is theirs. roster refuses the last one. */
										<Button
											disabled={!props.may('/roster.IdentityService/Erase')}
											onClick={() => off(has)}
										>
											unlink
										</Button>
									) : (
										r.offered && (
											<Button disabled={!may} onClick={() => link(r.provider)}>
												connect
											</Button>
										)
									)}
								</TableCell>
							</TableRow>
						)
					})}
				</TableBody>
			</Table>
			{!may && rows.some((r) => r.offered && at(r.provider) === undefined) && (
				<Needs method="/roster.IdentityService/Attest" />
			)}
			{error !== null && <p className="bad" onClick={() => setError(null)}>{error}</p>}
			{bad !== null && <p className="bad">{bad}</p>}
		</Section>
	)
}

/** Addresses is where recovery goes, and whether anybody checked each. */
function Addresses(props: { own: Uint8Array; may: (m: string) => boolean }): React.ReactNode {
	const { items, more, pending, error, retry } = useList(EmailService.method.list, { filters: [{ holder: ref(props.own) }] })
	const add = useCall(EmailService.method.add)
	const erase = useCall(EmailService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null)

	// All of one person's addresses, including one just added past the end of a full page.
	useEffect(() => {
		if (!pending && error === undefined) more?.()
	}, [more, pending, error])
	const visible = items.filter((v) => !gone.includes(uuid(v.id)))

	return (
		<Section className="account-section">
			<SectionHeading title="addresses" />
			<p className="note">
				where a link that recovers or deletes your account goes. An address counts once it is confirmed from your mailbox.
			</p>
			{visible.length > 0 && (
				<Table>
					<TableBody>
						{visible.map((v) => (
							<TableRow key={uuid(v.id)}>
								<TableCell className="mono">{v.address}</TableCell>
								<TableCell>
									{v.dateVerified === undefined ? (
										<Button
											disabled={!props.may('/roster.EmailService/Get')}
											onClick={() => {
												setNote(null)
												void request('/verify', json({ id: b64url(v.id) })).then(async (res) => {
													if (res.status === 202) {
														setNote({ ok: true, text: `a link is on its way to ${v.address}` })

														return
													}

													// The app's own words otherwise, which say when to ask
													// again after one too many (429) or a moment of too
													// many on their way (503).
													setNote({
														ok: false,
														text: res.status === 501 ? 'this deployment cannot send mail' : await why(res),
													})
												})
											}}
										>
											confirm
										</Button>
									) : (
										<span className="dim">confirmed {when(v.dateVerified)}</span>
									)}
								</TableCell>
								<TableCell>
									<Button
										disabled={!props.may('/roster.EmailService/Erase')}
										onClick={() => {
											setNote(null)
											void erase
												.call(ref(v.id))
												.then(() => setGone((was) => [...was, uuid(v.id)]))
												.catch((e: unknown) => setNote({ ok: false, text: said(e) }))
										}}
									>
										remove
									</Button>
								</TableCell>
							</TableRow>
						))}
					</TableBody>
				</Table>
			)}
			{error !== undefined ? (
				<div role="alert" className="bad">
					Could not load all addresses. {retry && <Button type="button" onClick={retry}>Retry</Button>}
				</div>
			) : pending || more ? (
				<p className="dim" role="status">Loading addresses…</p>
			) : visible.length === 0 && <p className="none">none — a link has nowhere to go</p>}
			<Form
				onSubmit={(e) => {
					e.preventDefault()
					const form = e.currentTarget
					const address = String(new FormData(form).get('address') ?? '').trim()
					if (address === '') return
					setNote(null)
					void add
						.call({ holder: ref(props.own), address })
						.then(() => form.reset())
						.catch((e: unknown) => {
							// An address is one person's within a tenant, so the one
							// refusal a person can do something about is *somebody has
							// it* -- and what they can do is claim it, which mails a
							// link to that mailbox. A row nobody proved lets go; one
							// somebody proved does not. See docs/login.md § *Signing in
							// by address*.
							if (!(e instanceof ConnectError) || e.code !== Code.AlreadyExists) {
								setNote({ ok: false, text: said(e) })

								return
							}

							void request('/claim', json({ address })).then(async (res) => {
								if (res.status === 202) {
									form.reset()
									setNote({
										ok: true,
										text: `nobody has confirmed that address — a link is on its way to ${address}`,
									})

									return
								}

								// The app's own refusals are plain text and say what they
								// are, which is what `why` is for. The one worth reading is
								// a 409: somebody proved it, and there is nothing further to
								// try.
								setNote({ ok: false, text: await why(res) })
							})
						})
				}}
			>
				<Field label="Email address" name="address" type="email" placeholder="you@example.com" required />
				<Button type="submit" disabled={add.state === 'pending' || !props.may('/roster.EmailService/Add')}>
					add address
				</Button>
			</Form>
			{note !== null && <p className={note.ok ? 'note' : 'bad'}>{note.text}</p>}
		</Section>
	)
}

/**
 * Password is `Credential.Set` on your own row, which asks for the one you hold
 * -- and, of somebody who holds none, for a sign-in a few minutes old instead,
 * since there is no password to prove (`server/core/credential.go`, *a first
 * password of your own*). The form asked for a current password whatever they
 * held, which somebody who never had one could not give.
 *
 * Not drawn for somebody with none where the operator offers no passwords: a
 * first one there is a row no sign-in reads.
 */
function Password(props: { own: Uint8Array; has: boolean; offered: boolean; may: (m: string) => boolean }): React.ReactNode {
	const set = useCall(CredentialService.method.set)
	const [error, setError] = useState<string | null>(null)
	const allowed = props.may('/roster.CredentialService/Set')
	// The record says which ways in there are, and no write here answers with
	// it: told to ask again, the sections that read it -- the ways in, and what
	// deleting the account says -- read the password just set.
	const app = useApp()

	if (!props.has && !props.offered) return null

	return (
		<Section className="account-section" id="password">
			<SectionHeading title="password" />
			{!allowed && <Needs method="/roster.CredentialService/Set" />}
			{allowed && (
				<Form
					onSubmit={(e) => {
						e.preventDefault()
						const form = e.currentTarget
						const f = new FormData(form)
						const enc = new TextEncoder()
						setError(null)
						void set
							.call({
								holder: ref(props.own),
								current: enc.encode(String(f.get('current') ?? '')),
								secret: enc.encode(String(f.get('next') ?? '')),
							})
							.then(() => {
								form.reset()
								if (!props.has) app.queries.forget(MeService.method.get)
							})
							.catch((e: unknown) => setError(said(e)))
					}}
				>
					{props.has && <Field label="Current password" name="current" type="password" autoComplete="current-password" required />}
					<Field label="New password" name="next" type="password" autoComplete="new-password" required />
					<Button type="submit" disabled={set.state === 'pending'}>
						{props.has ? 'change' : 'set'}
					</Button>
				</Form>
			)}
			{props.has ? (
				<p className="note">
					Your own row asks for the password you hold, so a credential that merely acts as you cannot
					replace it. Lost it? Sign out and use <em>forgot?</em>
				</p>
			) : (
				<p className="note">
					You have none: you sign in through a directory. Setting one takes a sign-in made a few minutes
					ago, at which you were asked who you are; where yours cannot be that, <em>forgot?</em> mails
					you a link that hands you one.
				</p>
			)}
			{error !== null && <p className="bad">{error}</p>}
		</Section>
	)
}

/**
 * Factors is the second factors: an authenticator app (`totp`), a security key
 * (`webauthn`), each enrolled on your own row and removed from it.
 *
 * And recovery codes (`recovery`), where the tenant lets its people keep them
 * (`codes`): a set made beside a second factor of your own, its ten shown
 * once, a new set ending the old, and the set taken away as a factor is. A
 * set is not a factor of its own, so it is not what makes the lines about
 * having none true or false.
 *
 * The WebAuthn ceremony is the browser's: this page makes the challenge, asks
 * `navigator.credentials.create`, and hands roster the envelope it checks --
 * the relying party, the origin, the challenge, and what the authenticator
 * answered (`server/vouch/webauthn.go`).
 */
function Factors(props: { own: Uint8Array; alias: string; brand: string; may: (m: string) => boolean; asked: boolean; codes: boolean }): React.ReactNode {
	const me = useQuery(MeService.method.get, {})
	const enrol = useCall(CredentialService.method.enrol)
	const erase = useCall(CredentialService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	// The factors are read off `Me.Get`, which no write here answers with: an
	// enrolment answers a seed, a proof is a fetch to this app, and the store
	// cannot know either changed the record. So it is told to ask again.
	const app = useApp()
	const [, bump] = useState(0)
	const reread = (): void => {
		app.queries.forget(MeService.method.get)
		bump((n) => n + 1)
	}
	const [seed, setSeed] = useState<{ uri: string; seed: string; name: string } | null>(null)
	const [error, setError] = useState<string | null>(null)

	const factors = (me.data?.credentials ?? []).filter((c) => c.kind !== 'password' && !gone.includes(`${c.kind}:${c.name}`))
	// A second factor of your own: an app somebody confirmed, or a key. A set
	// of recovery codes stands where one would and is not one.
	const ownConfirmed = factors.some((c) => c.kind !== 'recovery' && !c.unconfirmed)
	const kept = factors.find((c) => c.kind === 'recovery')
	const [shown, setShown] = useState<string[] | null>(null)

	// A set, made from a sign-in a few minutes old: its ten are answered once,
	// and a set made where there was one ends the old one.
	const codes = (): void => {
		setError(null)
		setShown(null)
		void enrol
			.call({ holder: ref(props.own), kind: 'recovery' })
			.then((r) => {
				setShown([...r.codes])
				setGone((was) => was.filter((g) => g !== 'recovery:'))
				reread()
			})
			.catch((e: unknown) => setError(said(e)))
	}

	// `/prove` is `Vouch.Verify` about you, made by the app: one code from the
	// app you just scanned, so the factor counts now rather than at your next
	// sign-in -- and a mis-scanned QR is found here, not when you are half in.
	const prove = (e: React.FormEvent<HTMLFormElement>): void => {
		e.preventDefault()
		if (seed === null) return
		const code = String(new FormData(e.currentTarget).get('code') ?? '')
		setError(null)
		void request('/prove', json({ kind: 'totp', name: seed.name, secret: code })).then((res) => {
			if (res.status === 204) {
				setSeed(null)
				reread()
			} else {
				setError('that code did not match; scan again and try once more')
			}
		})
	}
	const byKind = (kind: string, name: string) => ({
		key: { case: 'kind' as const, value: { holder: ref(props.own), kind, name } },
	})

	const totp = (name: string): void => {
		setError(null)
		setSeed(null)
		void enrol
			.call({ holder: ref(props.own), kind: 'totp', name, issuer: props.brand })
			.then((r) => setSeed({ uri: r.uri, seed: r.seed, name }))
			.catch((e: unknown) => setError(said(e)))
	}

	const key = async (name: string): Promise<void> => {
		setError(null)
		try {
			const challenge = crypto.getRandomValues(new Uint8Array(32))
			const cred = (await (sandbox?.credentials ?? navigator.credentials).create({
				publicKey: {
					challenge,
					rp: { id: location.hostname, name: props.brand },
					user: { id: new Uint8Array(props.own), name: props.alias, displayName: props.alias },
					pubKeyCredParams: [
						{ type: 'public-key', alg: -7 },
						{ type: 'public-key', alg: -257 },
						{ type: 'public-key', alg: -8 },
					],
					authenticatorSelection: { userVerification: 'preferred' },
				},
			})) as (PublicKeyCredential & { toJSON?: () => unknown }) | null
			if (cred === null) throw new Error('no key was made')

			const r = cred.response as AuthenticatorAttestationResponse
			const response = cred.toJSON?.() ?? {
				id: cred.id,
				rawId: b64url(new Uint8Array(cred.rawId)),
				type: cred.type,
				response: {
					attestationObject: b64url(new Uint8Array(r.attestationObject)),
					clientDataJSON: b64url(new Uint8Array(r.clientDataJSON)),
				},
			}
			const envelope = { rp_id: location.hostname, origins: [location.origin], challenge: b64url(challenge), response }
			await enrol.call({
				holder: ref(props.own),
				kind: 'webauthn',
				name,
				attestation: new TextEncoder().encode(JSON.stringify(envelope)),
			})
			reread()
		} catch (e) {
			setError(said(e))
		}
	}

	return (
		<Section className="account-section">
			{/*
				Where the tenant asks for a second factor and nothing here is
				confirmed, what the next sign-in will do: a password alone signs
				nobody in there, so that line below would not be so.
			*/}
			{props.asked && !ownConfirmed && (
				<p className="note" data-asked="">
					this organisation asks for an authenticator app beside your password: set one up here, or your next sign-in with
					your password will ask you to
				</p>
			)}
			<SectionHeading title="second factors" />
			{!factors.some((c) => c.kind !== 'recovery') && !props.asked && <p className="none">none — a password alone signs you in</p>}
			{factors.length > 0 && (
				<Table>
					<TableBody>
						{factors.map((c) => (
							<TableRow key={`${c.kind}:${c.name}`}>
								<TableCell>{c.kind === 'totp' ? 'authenticator app' : c.kind === 'webauthn' ? 'security key' : c.kind === 'recovery' ? 'recovery codes' : c.kind}</TableCell>
								<TableCell>
									{c.kind === 'recovery' ? (
										<span className="dim">{recovery.kept(props.codes, ownConfirmed)}</span>
									) : c.name === '' ? (
										<span className="dim">the only one</span>
									) : (
										c.name
									)}
								</TableCell>
								<TableCell>
									{/* Only where roster would make one: the tenant says it, and a factor of their own is here. */}
									{c.kind === 'recovery' && props.codes && ownConfirmed && (
										<Button
											disabled={!props.may('/roster.CredentialService/Enrol') || enrol.state === 'pending'}
											onClick={codes}
										>
											make a new set
										</Button>
									)}
									<Button
										disabled={!props.may('/roster.CredentialService/Erase')}
										onClick={() => {
											setError(null)
											void erase
												.call(byKind(c.kind, c.name))
												.then(() => {
													setGone((was) => [...was, `${c.kind}:${c.name}`])
													// A set taken away is ten codes that open nothing: not left on the page.
													if (c.kind === 'recovery') setShown(null)
													reread()
												})
												.catch((e: unknown) => setError(said(e)))
										}}
									>
										remove
									</Button>
								</TableCell>
							</TableRow>
						))}
					</TableBody>
				</Table>
			)}
			{props.codes && ownConfirmed && kept === undefined && props.may('/roster.CredentialService/Enrol') && (
				<div className="recovery-offer">
					<p className="note">
						Recovery codes can be kept for a lost phone: each works once in place of a code from your
						authenticator app.
					</p>
					<Button type="button" disabled={enrol.state === 'pending'} onClick={codes}>
						make recovery codes
					</Button>
				</div>
			)}
			{shown !== null && (
				<div className="secret">
					<recovery.Shown codes={shown} />
					<CopyButton value={shown.join('\n')} label="Copy codes" />
				</div>
			)}
			{!props.may('/roster.CredentialService/Enrol') && <Needs method="/roster.CredentialService/Enrol" />}
			{props.may('/roster.CredentialService/Enrol') && (
				<Form
					onSubmit={(e) => {
						e.preventDefault()
						const f = new FormData(e.currentTarget)
						const name = String(f.get('name') ?? '').trim()
						const kind = String(f.get('kind') ?? 'totp')
						if (kind === 'webauthn') void key(name)
						else totp(name)
					}}
				>
					<ChoiceField label="Factor type" name="kind" defaultValue="totp">
						<option value="totp">authenticator app</option>
						<option value="webauthn">security key</option>
					</ChoiceField>
					<Field label="Factor name" name="name" placeholder="e.g. phone" />
					<Button type="submit" disabled={enrol.state === 'pending'}>
						enrol
					</Button>
				</Form>
			)}
			{seed !== null && (
				<div className="secret">
					<p>
						Scan this, then prove it with one code: the factor does not count until it is proved.
						Shown <strong>once</strong>.
					</p>
					<Qr value={seed.uri} label="the code to scan with your authenticator app" />
					<code>{seed.uri}</code>
					<p className="note">
						or type the seed: <code>{seed.seed}</code>
					</p>
					<Form onSubmit={prove}>
						<Field label="Verification code" name="code" inputMode="numeric" autoComplete="one-time-code" placeholder="the code it shows" required />
						<Button type="submit">prove</Button>
					</Form>
				</div>
			)}
			{error !== null && <p className="bad">{error}</p>}
		</Section>
	)
}

// Older, ended delegations can fill an entire page. Start with the
// newest and keep reading so every remaining sign-in is reachable.
function ActiveDelegations({ own, mayEnd }: { own: Uint8Array; mayEnd: boolean }) {
	const { items, more, pending, error, retry } = useList(DelegationService.method.list, {
		filters: [{ holder: ref(own) }], reverse: true, size: 100,
		select: { dateCreated: true, dateExpired: true, methods: true },
	})
	const erase = useCall(DelegationService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const now = useDelegationClock(items)
	const active = items.filter(v => !gone.includes(uuid(v.id)) && delegationState(v, now) === 'Active')
	useEffect(() => {
		if (!pending && error === undefined) more?.()
	}, [more, pending, error])

	return <>
		{active.length > 0 && <Table aria-label="Active delegations">
			<TableBody>
				{active.map(v => <TableRow key={uuid(v.id)}>
					<TableCell className="dim">since {when(v.dateCreated)}</TableCell>
					<TableCell className="dim">until {when(v.dateExpired)}</TableCell>
					<TableCell className="mono">{v.methods.length} method(s)</TableCell>
					<TableCell>
						<Button disabled={!mayEnd || erase.state === 'pending'} onClick={() => {
							if (delegationState(v) !== 'Active') return
							void erase.call(ref(v.id)).then(() => setGone(was => [...was, uuid(v.id)])).catch(() => {})
						}}>end</Button>
					</TableCell>
				</TableRow>)}
			</TableBody>
		</Table>}
		{error !== undefined ? <div role="alert" className="bad">
			Could not load all sign-ins. {retry && <Button type="button" onClick={retry}>Retry</Button>}
		</div> : pending || more ? (
			<p className="dim" role="status">Loading sign-ins…</p>
		) : active.length === 0 && <p className="none">nowhere but here</p>}
		{erase.state === 'error' && <p className="bad" role="alert">{said(erase.error)}</p>}
	</>
}

/** Sessions is where you are signed in -- your delegations -- and ending one, or all. */
function Sessions(props: { own: Uint8Array; may: (m: string) => boolean; onSignOut: () => void }): React.ReactNode {
	const everywhere = useCall(MeService.method.signOutEverywhere)

	return (
		<Section className="account-section">
			<SectionHeading title="where you are signed in" />
			{props.may('/roster.DelegationService/List')
				? <ActiveDelegations own={props.own} mayEnd={props.may('/roster.DelegationService/Erase')} />
				: <Needs method="/roster.DelegationService/List" />}
			<p className="acts">
				{/* No role is required. End the account app's local session and
				    forget this browser's store after roster ends the delegations. */}
				<Button disabled={everywhere.state === 'pending'} onClick={() => {
					void everywhere.call({}).then(props.onSignOut).catch(() => {})
				}}>
					sign out everywhere
				</Button>
			</p>
			{everywhere.state === 'error' && <p className="bad" role="alert">{said(everywhere.error)}</p>}
		</Section>
	)
}

/**
 * Keys is what a machine of yours may call as you, minted here and revoked here.
 *
 * An **app password** is one of them: a key whose only method is `Me.Get`, for
 * a client that speaks a protocol with a password field and nothing else --
 * LDAP, IMAP. `roster ldap serve` binds with it by reading who it belongs to
 * (`docs/ldap.md` § The bind). Nothing new in roster: the same `ApiKey.Issue`,
 * with the methods filled in, so the person types the app's name and nothing
 * they would have to look up.
 */
const appPasswordMethods = ['/roster.MeService/Get']

/**
 * Terminal is a command line waiting to be signed in: RFC 8628's user code.
 *
 * It sits above the keys because that is what it makes -- one key, named after
 * the machine, with what that machine asked for and nothing more. The code is
 * typed here rather than guessed at by the page, and `?user_code=` fills it in
 * for anybody who followed the complete URL the terminal printed (the same thing
 * a QR code carries).
 *
 * What it shows before the button is what the terminal **asked to be allowed**,
 * and the app the key is for -- roster, where it named none -- because that is
 * the whole of the decision: `account/device.go` refuses to mint
 * anything wider than the person approving it, and somebody who cannot see the
 * list cannot be said to have approved it. So is what the app says of the key,
 * its scope, as it will be kept -- said to be the app's own word, which roster
 * does not read -- and when the key ends, or that it does not. A key for an app
 * may name nothing, and what that is depends on what asked: nothing at all, or
 * them, signed in there (`sign_in`, `mayCall`). It is said which.
 *
 * An app may ask the same way to **act as them** at roster (`delegate`), and
 * then it is no key at all: what is drawn says the app will act as them, in
 * words of its own, and the yes mints a delegation issued to it.
 */
function Terminal(props: { may: (m: string) => boolean }): React.ReactNode {
	const { queries } = useApp()
	const [code, setCode] = useState(waiting ?? '')
	const [asked, setAsked] = useState<Asked | null>(null)
	const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null)

	const look = (v: string): void => {
		setNote(null)
		setAsked(null)
		void request(`/device/pending?user_code=${encodeURIComponent(v)}`)
			.then(async (res) =>
				res.ok
					? setAsked((await res.json()) as Asked)
					: setNote({ ok: false, text: await why(res) }),
			)
			.catch(() => setNote({ ok: false, text: 'that could not be looked up' }))
	}

	const answer = (deny: boolean): void => {
		setNote(null)
		void request('/device/approve', json({ user_code: code, deny }))
			.then(async (res) => {
				if (!res.ok) {
					setNote({ ok: false, text: await why(res) })

					return
				}
				if (!deny && asked?.delegate) queries.forget(DelegationService.method.list)
				setAsked(null)
				setCode('')
				setNote({
					ok: true,
					text: deny
						? 'refused, and it has been told'
						: asked?.delegate === true
							? 'done; the app acts as you at roster until it ends'
							: 'signed in; the terminal has its key',
				})
			})
			.catch(() => setNote({ ok: false, text: 'that could not be answered' }))
	}

	return (
		<Section className="account-section">
			<SectionHeading title="a terminal" />
			<p className="note">
				Running <code>roster sign-in</code> somewhere prints a code. Type it here to give that
				machine a key of its own.
			</p>
			<div className="acts">
				<Field label="Terminal code"
					name="user_code"
					value={code}
					placeholder="XXXX-XXXX"
					onChange={(e) => setCode(e.target.value.toUpperCase())}
				/>
				<Button disabled={code.trim() === ''} onClick={() => look(code)}>
					look it up
				</Button>
			</div>
			{asked !== null && asked.delegate === true && (
				<>
					<p className="note">
						<b className="mono">{asked.app}</b> asks to <b>act as you</b> at roster: what it does there is
						done as you, and the trail names you. No key is made.
					</p>
					<Table>
						<TableBody>
							<TableRow>
								<TableCell>as you, it may call</TableCell>
								<TableCell className="mono">{asked.methods.join(', ')}</TableCell>
							</TableRow>
							<TableRow>
								<TableCell>for</TableCell>
								<TableCell>
									{lasting(asked.life ?? 0)}, until{' '}
									{new Date(Date.now() + (asked.life ?? 0) * 1000).toLocaleString()}, unless you end it sooner
								</TableCell>
							</TableRow>
						</TableBody>
					</Table>
					<p className="acts">
						<Button disabled={!props.may('/roster.DelegationService/Issue')} onClick={() => answer(false)}>
							let it act as me
						</Button>
						<Button onClick={() => answer(true)}>no</Button>
					</p>
					{!props.may('/roster.DelegationService/Issue') && <Needs method="/roster.DelegationService/Issue" />}
				</>
			)}
			{asked !== null && asked.delegate !== true && (
				<>
					<Table>
						<TableBody>
							<TableRow>
								<TableCell>the machine</TableCell>
								<TableCell className="mono">{asked.name}</TableCell>
							</TableRow>
							<TableRow>
								<TableCell>the app</TableCell>
								<TableCell className="mono">{asked.app === '' ? 'roster' : asked.app}</TableCell>
							</TableRow>
							<TableRow>
								<TableCell>it may call</TableCell>
								<TableCell className={asked.methods.length === 0 ? '' : 'mono'}>{mayCall(asked)}</TableCell>
							</TableRow>
							{asked.app !== '' && (
								<TableRow>
									<TableCell>its scope at the app</TableCell>
									<TableCell>
										{(asked.scope ?? '') === '' ? (
											<span className="none">none</span>
										) : (
											<span className="mono">{asked.scope}</span>
										)}
										<span className="hint">
											{' '}
											— {asked.app}&apos;s own word about the key, kept as it is written here; roster does not read
											it, and the key is as wide as what it may call unless {asked.app} narrows it
										</span>
									</TableCell>
								</TableRow>
							)}
							<TableRow>
								<TableCell>it ends</TableCell>
								<TableCell className={asked.date_expired === undefined ? 'none' : ''}>
									{ending(asked)}
								</TableCell>
							</TableRow>
						</TableBody>
					</Table>
					<p className="acts">
						<Button disabled={!props.may('/roster.ApiKeyService/Issue')} onClick={() => answer(false)}>
							sign it in
						</Button>
						<Button onClick={() => answer(true)}>no</Button>
					</p>
					{!props.may('/roster.ApiKeyService/Issue') && <Needs method="/roster.ApiKeyService/Issue" />}
				</>
			)}
			{note !== null && <p className={note.ok ? 'note' : 'bad'}>{note.text}</p>}
		</Section>
	)
}

/** lasting is a life in seconds as somebody reads one: `1 day`, `8 hours`, `30 minutes`. */
function lasting(seconds: number): string {
	const say = (n: number, unit: string): string => `${n} ${unit}${n === 1 ? '' : 's'}`
	if (seconds % 86400 === 0 && seconds > 0) return say(seconds / 86400, 'day')
	if (seconds % 3600 === 0 && seconds > 0) return say(seconds / 3600, 'hour')

	return say(Math.round(seconds / 60), 'minute')
}

type AccountKey = Pick<SignInKey, 'id' | 'alias' | 'name' | 'appAlias' | 'methods' | 'scope' | 'dateExpired' | 'dateRevoked' | 'dateUsed' | 'signIn'>

function Keys(props: {
	own: Uint8Array
	tenant: Uint8Array
	keys: AccountKey[]
	may: (m: string) => boolean
}): React.ReactNode {
	const issue = useCall(ApiKeyService.method.issue)
	const revoke = useCall(ApiKeyService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [made, setMade] = useState<AccountKey[]>([])
	const [token, setToken] = useState<string | null>(null)
	const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null)

	// One list, both halves filtered: a key minted a moment ago and revoked
	// the moment after is gone too, which the browser found it was not.
	const keys = [...props.keys, ...made].filter((k) => !gone.includes(uuid(k.id)))

	// `of` is the app the key is for, by its alias in their tenant, and empty
	// for a key of roster's (`ApiKey.app`).
	const mint = (form: HTMLFormElement, name: string, methods: string[], expires: string, of = ''): void => {
		if (name === '' || methods.length === 0) return
		setNote(null)
		setToken(null)
		const app = of === '' ? undefined : { key: { case: 'slug' as const, value: { alias: of, tenant: { key: { case: 'id' as const, value: props.tenant } } } } }
		void issue
			.call({ whose: { case: 'holder', value: ref(props.own) }, name, methods, dateExpired: expiresAt(expires), app })
			.then((r) => {
				form.reset()
				setToken(r.token)
				if (r.key !== undefined) {
					setMade((was) => [
						...was,
						{ id: r.key!.id, alias: r.key!.alias, name: r.key!.name, appAlias: of, methods: r.key!.methods, scope: r.key!.scope, dateExpired: r.key!.dateExpired, signIn: r.key!.signIn },
					])
				}
			})
			.catch((e: unknown) => setNote({ ok: false, text: said(e) }))
	}

	return (
		<Section className="account-section">
			<SectionHeading title="keys" />
			{keys.length === 0 && <p className="none">none — nothing of yours calls this deployment</p>}
			{keys.length > 0 && (
				<Table>
					<TableBody>
						{keys.map((k) => (
							<TableRow key={uuid(k.id)}>
								<TableCell>{k.name || k.alias}</TableCell>
								<TableCell>{k.appAlias === '' ? '' : '@' + k.appAlias}</TableCell>
								<TableCell className="mono">
									{k.signIn && <span className="none">{terminalSignIn}{k.methods.length === 0 ? '' : ' · '}</span>}
									{k.methods.length === 0 ? !k.signIn && (
										<span className="none">allows nothing{k.appAlias !== '' && ', and says who you are there'}</span>
									) : (
										k.methods.join(', ')
									)}
									{/* The app's own word about it, which roster keeps and does not read. */}
									{k.scope !== '' && <span className="none"> · scope at the app: {k.scope}</span>}
								</TableCell>
								<TableCell className={k.dateExpired === undefined && k.dateRevoked === undefined ? 'none' : ''}>
									{k.dateRevoked === undefined ? until(k.dateExpired) : k.signIn ? 'ended' : 'revoked'}
								</TableCell>
								<TableCell>
									<Button
										disabled={!props.may('/roster.ApiKeyService/Erase')}
										onClick={() => {
											setNote(null)
											void revoke
												.call(ref(k.id))
												.then(() => setGone((was) => [...was, uuid(k.id)]))
												.catch((e: unknown) => setNote({ ok: false, text: said(e) }))
										}}
									>
										revoke
									</Button>
								</TableCell>
							</TableRow>
						))}
					</TableBody>
				</Table>
			)}
			{!props.may('/roster.ApiKeyService/Issue') && <Needs method="/roster.ApiKeyService/Issue" />}
			{props.may('/roster.ApiKeyService/Issue') && (
				<>
					<Form
						className="app-password"
						onSubmit={(e) => {
							e.preventDefault()
							const f = new FormData(e.currentTarget)
							mint(e.currentTarget, String(f.get('app') ?? '').trim(), appPasswordMethods, String(f.get('expires') ?? 'never'))
						}}
					>
						<Field label="App name" name="app" placeholder="e.g. nas, jenkins" required />
						<Expires />
						<Button type="submit" disabled={issue.state === 'pending'}>
							mint an app password
						</Button>
						<p className="hint">
							for a client with a password field and nothing else (LDAP, IMAP): a key that can only say who it is,
							revoked here when that app goes
						</p>
					</Form>
					<Form
						onSubmit={(e) => {
							e.preventDefault()
							const f = new FormData(e.currentTarget)
							mint(
								e.currentTarget,
								String(f.get('name') ?? '').trim(),
								String(f.get('methods') ?? '')
									.split(/[\s,]+/)
									.map((s) => s.trim())
									.filter((s) => s !== ''),
								String(f.get('expires') ?? 'never'),
								String(f.get('key_app') ?? '').trim(),
							)
						}}
					>
						<Field label="Key name" name="name" required />
						<Field label="App" name="key_app" placeholder="leave blank for roster" />
						<Field label="Allowed methods" name="methods" placeholder="/roster.MeService/Get, …" className="wide" required />
						<Expires />
						<Button type="submit" disabled={issue.state === 'pending'}>
							mint a key
						</Button>
					</Form>
				</>
			)}
			{token !== null && (
				<div className="secret">
					<p>
						The key, shown <strong>once</strong>. It acts as you, and never wider than you. Where a client asks for
						a password, this is what to paste.
					</p>
					<div className="copyable"><code>{token}</code><CopyButton value={token} label="Copy key" /></div>
				</div>
			)}
			{note !== null && <p className={note.ok ? 'note' : 'bad'}>{note.text}</p>}
		</Section>
	)
}

/** Expires is the one choice both key forms share. */
function Expires(): React.ReactNode {
	return (
		<ChoiceField label="Expires" name="expires" defaultValue="never">
			{expiries.map((v) => (
				<option key={v.value} value={v.value}>
					{v.name}
				</option>
			))}
		</ChoiceField>
	)
}

/**
 * Leave is deleting your own account, where the operator offers it:
 * `Me.Leave`, which erases you the way an operator's erase does.
 *
 * It asks for two things roster checks again on its side: a sign-in a few
 * minutes old -- a page left open since the morning signs in again first, and
 * comes back here (`#leave`), and a directory is asked to authenticate them
 * again rather than remember them -- and your alias typed, so that nothing does
 * it by accident. What it says it does is what roster does: nothing is destroyed
 * at once, the operator can bring the account back until it is forgotten, and
 * then everything held about you is.
 *
 * Not every way in can be that sign-in, and a refusal says which of the
 * person's cannot and what is left. GitHub never says when it asked anybody;
 * Google says so only where its project lets it, and does not ask again when
 * asked; a password always can. Somebody with none is mailed a link that
 * deletes the account and does nothing else (`/leave/link`, `Vouch.LeaveLink`):
 * to an address of theirs that has been checked, where the deployment can
 * send mail, and clicking it asks for the alias typed before anything happens.
 * Where no link can be had, it is the operator who deletes the account.
 */
function Leave(props: {
	of: Providers
	alias: string
	identities: { provider: string }[]
	password: boolean
	/** The addresses on the account somebody has checked: where a link may go. */
	proved: string[]
	onSignOut: () => void
	onLeft: (forgotten: string) => void
}): React.ReactNode {
	const leave = useCall(MeService.method.leave)
	const [note, setNote] = useState<string | null>(null)
	const [stale, setStale] = useState(false)
	const brand = brandOf(props.of)

	// Which of the person's own ways in cannot be a sign-in a moment ago, by
	// whose sign-in each connection is -- so a refusal names the road that is
	// left rather than the one they just took. `arrives/google.go` is why
	// Google is one of them.
	const through = (who: Vendor): boolean =>
		props.identities.some((i) => vendor(props.of.providers.find((p) => p.name === i.provider)?.issuer) === who)
	const github = through('github')
	const google = through('google')
	// A password they can sign in with, which is one wherever passwords are.
	const password = props.password && props.of.password

	useEffect(() => {
		if (location.hash === '#leave') document.getElementById('leave')?.scrollIntoView()
	}, [])

	return (
		<Section className="account-section" id="leave">
			<SectionHeading title="delete your account" />
			<p className="note">
				You will not be able to sign in to {brand} again, nor to anything that signs you in through
				it, and every app that holds a session for you is told. Nothing is destroyed at once: until the
				account is forgotten, whoever runs {brand} can bring it back if you ask them. After that, what
				is held about you is destroyed. Two things are kept: what you agreed to, as proof that you did,
				and the record of what was done, which says an identifier where your account was.
			</p>
			<Form
				onSubmit={(e) => {
					e.preventDefault()
					const f = new FormData(e.currentTarget)
					setNote(null)
					setStale(false)
					void leave
						.call({ confirm: String(f.get('confirm') ?? '') })
						.then((v) => props.onLeft(when(v.dateForgotten)))
						.catch((e: unknown) => {
							if (e instanceof ConnectError && e.code === Code.FailedPrecondition) {
								setStale(true)
								return
							}
							setNote(said(e))
						})
				}}
			>
				<Field label="Confirm account alias" name="confirm" placeholder={`type ${props.alias} to confirm`} autoComplete="off" required />
				<Button type="submit" disabled={leave.state === 'pending'}>
					delete my account
				</Button>
			</Form>
			{stale && (
				<>
					<p className="bad">
						Deleting an account takes a sign-in made a few minutes ago, at which you were asked who you are.{' '}
						<Button
							onClick={() => {
								location.hash = 'leave'
								props.onSignOut()
							}}
						>
							sign in again
						</Button>
					</p>
					{github && <p className="note">A sign-in through GitHub never is one: GitHub does not say when it asked you.</p>}
					{google && (
						<p className="note">
							One through Google is, if whoever runs {brand} has let Google say when it asked you and
							Google just did. It does not ask again when asked, so sign in through it from a private
							window, where it has to.
						</p>
					)}
					{password && <p className="note">Your password always is one.</p>}
					{!password && props.of.leaveLink === true && props.proved.length > 0 && (
						<ByMail alias={props.alias} proved={props.proved} />
					)}
					{!password && props.of.leaveLink === true && props.proved.length === 0 && (
						<p className="note">
							A link mailed to you can delete it instead, to an address on your account that has been checked:
							confirm one under <em>addresses</em> first.
						</p>
					)}
					{!password && props.of.leaveLink !== true && (
						<p className="note">If none of your ways in can be, whoever runs {brand} can delete your account.</p>
					)}
				</>
			)}
			{note !== null && <p className="bad">{note}</p>}
		</Section>
	)
}

/**
 * ByMail asks for a link that deletes the account, mailed to an address of
 * theirs somebody checked: the road for somebody whose way in cannot be the
 * sign-in deleting asks for. The link signs nobody in -- clicking it asks for
 * the alias typed, and only that deletes anything -- so a page somebody walked
 * away from sends a link only its owner's mailbox can use.
 */
function ByMail(props: { alias: string; proved: string[] }): React.ReactNode {
	const [to, setTo] = useState(props.proved[0] ?? '')
	const [sent, setSent] = useState<{ address: string; date_expired: string } | null>(null)
	const [bad, setBad] = useState<string | null>(null)
	const [busy, setBusy] = useState(false)

	return (
		<>
			<p className="note">
				Or have a link mailed to you instead. It deletes your account once you type <strong>{props.alias}</strong>{' '}
				on the page it opens, and it signs nobody in.
			</p>
			<Form
				onSubmit={(e) => {
					e.preventDefault()
					setBad(null)
					setBusy(true)
					void request('/leave/link', json({ address: to }))
						.then(async (res) => {
							if (res.status === 202) {
								setSent((await res.json()) as { address: string; date_expired: string })
								return
							}
							setBad(await why(res))
						})
						.catch(() => setBad('the link could not be asked for just now'))
						.finally(() => setBusy(false))
				}}
			>
				{props.proved.length > 1 && (
					<ChoiceField label="Send to" value={to} onChange={(e) => setTo(e.currentTarget.value)} aria-label="the address to send it to">
						{props.proved.map((a) => (
							<option key={a} value={a}>
								{a}
							</option>
						))}
					</ChoiceField>
				)}
				<Button type="submit" disabled={busy}>
					mail a link to {props.proved.length > 1 ? 'this address' : to}
				</Button>
			</Form>
			{sent !== null && (
				<p className="note">
					A link is on its way to {sent.address}. Open it before{' '}
					{new Date(sent.date_expired).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}; after that it is
					nothing, and you can ask for another.
				</p>
			)}
			{bad !== null && <p className="bad">{bad}</p>}
		</>
	)
}

/** Left is what is left to say once the account is gone. */
function Left(props: { brand: string; forgotten: string; said?: string | undefined }): React.ReactNode {
	return (
		<main className="left">
			<h1>your account is deleted</h1>
			{props.said !== undefined && (
				<p className="bad" role="alert">
					{props.said}
				</p>
			)}
			<p>
				You are signed out of {props.brand} everywhere.{' '}
				{props.forgotten !== ''
					? `Until ${props.forgotten} whoever runs ${props.brand} can bring it back if you ask; from then on what is held about you is destroyed, except what you agreed to and the record of what was done.`
					: `Whoever runs ${props.brand} can bring it back if you ask them, until they forget it.`}
			</p>
		</main>
	)
}

/**
 * which is the session this browser holds at this app, by the name the page's
 * store goes by for it -- `GET /session`, `frontdoor.Door.Which` -- or null
 * for none.
 */
async function which(): Promise<string | null> {
	const res = await request('/session', { credentials: 'include' })
	if (res.status === 401) return null
	if (!res.ok) throw new Error(`cannot tell who is signed in (${res.status})`)

	return ((await res.json()) as { identity: string }).identity
}

/**
 * Whose store the page draws, and when it lets go of it (`caller.ts`): every
 * call through the proxy says the store's name, and the app hands on only a
 * call whose name is the browser's session's (`frontdoor.Door.Proxy`).
 */
const calls = caller(sandbox === null ? 'account' : 'account-sandbox', which)

const transport = sandbox?.transport(calls.interceptor) ?? createConnectTransport({
	baseUrl: location.origin,
	fetch: (input, init) => request(input, { ...init, credentials: 'include' }),
	// What an event's `Any` holds, which Connect's JSON reads only with its type
	// registered (`ts/gen/events.ts`).
	jsonOptions: { registry: events },
	interceptors: [calls.interceptor],
})

/**
 * boot draws the page for whoever the browser's session is: the form for
 * nobody, and otherwise their store, opened and filled from its mirror.
 *
 * Asked again on a sign-in, on a sign-out in any tab, and when a call is
 * refused for a session that is not this store's -- which is how a page left
 * holding one person's store learns somebody else signed in, in another tab,
 * and lets go of it rather than drawing that person's rows into it.
 *
 * `said` is what the form says first, when there is one to draw: that the
 * sign-out before it could not clear this browser (`stillHere`).
 */
async function boot(said?: string): Promise<void> {
	const of = await providers()
	if (of === null) {
		draw(
			<StrictMode>
				<main className="error">no operator here serves this name</main>
			</StrictMode>,
		)
		return
	}

	let identity: string | null
	try {
		identity = await which()
	} catch (err) {
		console.error('cannot tell who is signed in:', err)
		identity = null
	}
	if (identity === null) {
		calls.drop()
		// Signing in again to delete the account (`#leave`) asks the directory
		// to ask again rather than remember them: what roster reads is when the
		// directory last authenticated them, and a sign-in it remembered is not
		// a moment ago.
		const again = location.hash === '#leave' ? '&again=1' : ''
		// A terminal's code this page holds is handed to a sign-in through a
		// directory, which leaves the page: the account app keeps it for the
		// round trip and brings the browser back with it, so the page it comes
		// back to has it filled in as a password's would (#767). It is in no
		// address the directory sees.
		const code = waiting === null ? '' : `&user_code=${encodeURIComponent(waiting)}`
		draw(
			<StrictMode>
				<SignIn
					controls={signInControls}
					request={request}
					{...(sandbox === null ? {} : {
						credentials: sandbox.credentials,
						onProvider: (name: string) => void sandbox.provider(name).then(() => boot()),
					})}
					brand={brandOf(of)}
					password={of.password}
					providers={of.providers}
					providerHref={(n: string) => `/login?connection=${encodeURIComponent(n)}${again}${code}`}
					recover="/recover"
					onDone={() => void boot()}
					{...(said !== undefined ? { said } : {})}
				/>
			</StrictMode>,
		)
		return
	}

	const app = sandbox?.app(transport) ?? await open(transport, { name: 'roster', identity })

	// What the page does once it has let go of the store: ask again whom to
	// draw for, unless the account is gone and there is something to say --
	// and say too when the forget did not reach this browser's copy, rather
	// than leave the person to believe nothing of theirs is here.
	let then = (said?: string): void => void boot(said)
	const held = calls.hold(identity, (forget) => {
		void letGo(app, forget).then(
			() => then(),
			() => then(stillHere),
		)
	})

	// Signing out ends the session -- the delegation it held is revoked at
	// roster -- and every other tab is told, and forgets what it held for this
	// person, as this one does.
	const out = (): void => {
		void request('/session', { method: 'DELETE' }).finally(() => held.out())
	}

	// Gone, and the session with it: what this page held for the person is
	// forgotten here, and in every tab, as it is at roster.
	const gone = (forgotten: string): void => {
		void request('/session', { method: 'DELETE' }).finally(() => {
			then = (said) =>
				draw(
					<StrictMode>
						<Left brand={brandOf(of)} forgotten={forgotten} said={said} />
					</StrictMode>,
				)
			held.out()
		})
	}

	draw(
		<StrictMode>
			<Provider app={app}>
				<Account of={of} onSignOut={out} onLeft={gone} />
			</Provider>
		</StrictMode>,
	)
}

draw(
	<StrictMode>
		<main className="loading">…</main>
	</StrictMode>,
)
void boot()
