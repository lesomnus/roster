import { AddIcon, EnableIcon, EraseIcon, RevokeIcon, SuspendIcon } from '@lesomnus/nox/icons/semantic'
import { ActionMenu, Button, Card, CardActions, Checkbox, DatePicker, Dialog, FormField, IdentifierValue, Popover, RelativeTime, ScrollArea, Section, SectionColumn, SectionGroup, SectionHeading, Skeleton, SkeletonGroup, SlidingPage, SlidingPages, Table as NoxTable, TableBody, TableCell, TableHead, TableHeader, TableRow, TableScrollArea, TableSection, ValueMenu, useRangeSelection } from '@lesomnus/nox'
import { eraseAction, useRecordDialog } from '#lib/record-dialog.js'
import { keyAllows, terminalSignIn } from '#lib/key-words.js'
import { ErrorPopover, Form, Input } from '#lib/presentation.js'
/**
 * One person, and what somebody administering them may do about them.
 *
 * # One screen, two callers
 *
 * `ts/lib/tenant/` is the tenant's own rows drawn once, because the two pages
 * that draw them differ in **who is calling** and in nothing else: a roster
 * operator reaching a customer through `admin.addr`, or a tenant administrator
 * reaching their own people through the walled data plane (#34). The server
 * answers each of them what they may have, which is why there is no second copy
 * of this with less in it.
 *
 * So the prose here says *whoever is administering* rather than *the operator*,
 * and `may` is what makes the difference visible on screen.
 *
 * # Why this is a screen and not a row in a table
 *
 * The list above is a read: the tenants, or the people in one. This is the
 * other half -- what somebody signs in with, and the four things somebody does
 * when they cannot sign in.
 *
 * All four exist because of one deployment shape. In an air gap there is no
 * mail, so the somebody else who delivers a recovery code is a **person** —
 * which makes recovery and an administered reset the same act reached two
 * ways, and makes a page the thing that reaches it. Roadmap.md's items 3
 * and 10, and D28 is the shape.
 *
 * # What it shows that nothing else could
 *
 * `HolderService.SignsIn`, which exists for this screen. `CredentialService` is
 * not registered anywhere, because its generated `Get` answers with the
 * verifier; and `IdentityService` narrows by the **tenant**, so a page that
 * listed one person's identities by reading and sifting would be reading every
 * customer's to draw one. One RPC, narrowed to one person by the server.
 *
 * # And what it deliberately does not offer
 *
 * A field to type a password into. `Credential.Issue` generates one and answers
 * with it once, which is `ApiKey.Issue`'s argument about a key unchanged: a
 * secret the caller chose is a secret the caller knows, and one generated in a
 * browser is only as good as that page's `crypto`.
 *
 * @module
 */

import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'

import { useApp, useCall, useQuery, useRow } from '@lesomnus/payday/react'

import { create } from '@bufbuild/protobuf'
import { timestampDate, timestampFromDate, type Timestamp } from '@bufbuild/protobuf/wkt'

import type { ApiKey } from '#gen/app/apikey_pb.js'
import { SignInKeySchema } from '#gen/app/me_pb.js'
import type { SignInCredential, SignInIdentity, SignInKey } from '#gen/app/me_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import type { Tenant } from '#gen/roster/payday/tenant_pb.js'
import type { EffectiveProfile } from '#gen/app/profile_provider_pb.js'
import { ProfileProviderService } from '#gen/app/profile_provider_svc_pb.js'
import { ConnectedApps } from '#lib/connected-apps.js'
import { providerPicture } from '#lib/profile-image.js'
import { HolderService, type SignInBadge } from '#gen/roster/payday/holder_svc_pb.js'
import { EmailService } from '#gen/app/email_svc_pb.js'
import type { Email } from '#gen/app/email_pb.js'
import type { Phone } from '#gen/app/phone_pb.js'
import { PhoneService } from '#gen/app/phone_svc_pb.js'
import { IdentityService } from '#gen/app/identity_svc_pb.js'
import type { Writes } from '#lib/client.js'
import { CardGrid, GridCard } from '#lib/card-grid.js'
import { HolderImages } from './holder-images.js'
import { Banner, Picture } from '#lib/picture.js'
import { reprofiled } from '#lib/profile.js'
import { Accounts, Elsewhere, elsewhere, Links, TimeZone, written } from '#lib/profile-fields.js'
import { ProfileRegionFields } from '#lib/profile-region.js'
import { Bar, Fill, Sheet } from '#lib/ui.js'

import { HolderAccess, HolderSectionHeading, HolderTeams, type TeamResourceLink, useAccessList } from './holder-access.js'
import { HolderProfileTables, HolderProfileTablesSkeleton } from './holder-profile-tables.js'
import { ref, uuid } from './parts.js'

/**
 * keyOf is the row `ApiKey.Issue` answers beside a token, as the table shows
 * one.
 *
 * Two shapes for one thing, and this is the seam between them: `ApiKey` is the
 * entity and `SignInKey` is what a narrow read answers with, because
 * `ApiKeyService` is unregistered everywhere. Converting here rather than
 * asking again is what keeps a freshly minted key on the screen that minted it.
 */
function keyOf(v: ApiKey): SignInKey {
	return create(SignInKeySchema, {
		id: v.id,
		alias: v.alias,
		name: v.name,
		methods: v.methods,
		scope: v.scope,
		dateExpired: v.dateExpired,
		dateRevoked: v.dateRevoked,
		dateUsed: v.dateUsed,
		signIn: v.signIn,
	})
}

function when(v: { seconds: bigint } | undefined): string {
	if (v === undefined) return ''

	return new Date(Number(v.seconds) * 1000).toISOString().replace('T', ' ').slice(0, 16)
}

/**
 * Holders is who -- and what -- is in one tenant, and one of them opened.
 *
 * `Holder` and not *people*, which is what this screen used to be called: the
 * schema says nothing about whether a person or a machine is behind a row, and a
 * tenant's own service holding an `rt_` is a holder too. A tab labelled *people*
 * named a set that does not exist (`docs/glossary.md`, § *A word for prose is not
 * a name*).
 *
 * Filtered by tenant rather than listed and sifted here, which is the whole
 * reason `HolderFilter` grew the field: a page that read every holder and kept
 * the ones it wanted would be reading every customer's people to draw one
 * customer's. On the user console the wall has already done it, and the filter
 * is still right -- a read narrowed twice is narrowed once.
 *
 * Which person is open is the **page's** to say, not this component's: the
 * admin console keeps it at `/tenant/@<tenant>/holder/<alias>` and the user
 * console at `/holders/<alias>`, because on that page there is only ever one
 * tenant and putting it in the address would be saying it twice. So this takes
 * `at` and answers `onOpen`, and neither page has to know the other's tree.
 */
export function Holders(props: {
	tenant: { id?: Uint8Array; alias?: string } | undefined
	writes: Writes
	may: (method: string) => boolean

	/** Whose panel is open, by alias, or nobody. */
	at: string | null
	onOpen: (who: string | null) => void
}): React.ReactNode {
	const id = props.tenant?.id
	const vs = useQuery(HolderService.method.list, {
		filters: id === undefined ? [] : [{ tenant: { key: { case: 'id', value: id } } }],
	})

	// Whom this screen erased since it read: a soft erase hides the row from
	// every read, and a list still showing them would say the erase did not take.
	const [gone, setGone] = useState<string[]>([])

	// And whom it added, for the reason the customers list keeps the same: a
	// list query is not revalidated by a write this page made, and somebody who
	// vanished until a reload would read as somebody who was not created.
	const [made, setMade] = useState<Holder[]>([])
	const [adding, openAdd] = useState(false)

	// Over what was read; the list is a page and `Holder.Search` is the server's
	// own, so this narrows what is on screen rather than passing for that.
	const [find, setFind] = useState('')

	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <Failed at={vs.error} />

	const at = props.at
	const read = vs.data?.items ?? []
	const all = [...read, ...made.filter((v) => !read.some((w) => uuid(w.id) === uuid(v.id)))]
		.filter((v) => !gone.includes(uuid(v.id)))
	const q = find.trim().toLowerCase()
	const items = q === '' ? all : all.filter((v) => `${v.alias} ${v.name}`.toLowerCase().includes(q))

	return (
		<Section className="within">
			<h3>{props.tenant?.alias}</h3>

			<Bar>
				<Input
					className="find"
					type="search"
					aria-label="filter holders"
					placeholder={`filter these ${all.length}`}
					value={find}
					onChange={(e) => setFind(e.target.value)}
				/>
				<Fill />
				<Button variant="solid" className="add" disabled={!props.may('/roster.HolderService/Add')} onClick={() => openAdd(true)}>
					add somebody
				</Button>
			</Bar>

			{items.length === 0 && (
				<p className="none">{all.length === 0 ? 'nobody in it' : 'none of these match'}</p>
			)}

			{/* No `bad` here: `NewHolder` keeps its own, beside its own button. */}
			<Sheet at={adding} onClose={() => openAdd(false)} title="add somebody to this tenant">
				<NewHolder
					tenant={id}
					may={props.may}
					onMade={(v) => {
						setMade((was) => [...was, v])
						openAdd(false)
					}}
				/>
			</Sheet>


			<NoxTable>
				<TableHeader>
					<TableRow>
						<TableHead>alias, and who they are</TableHead>
						<TableHead>since</TableHead>
						<TableHead />
					</TableRow>
				</TableHeader>
				<TableBody>
					{items.map((v) => {
						const who = v.alias

						return (
							<TableRow key={uuid(v.id)} className={who === at ? 'at' : ''}>
								<TableCell>
									{v.alias}
									<span className="under">{v.name}</span>
								</TableCell>
								<TableCell>{when(v.dateCreated)}</TableCell>
								<TableCell className="acts">
									<Button onClick={() => props.onOpen(who === at ? null : who)}>
										{who === at ? 'hide' : 'signs in with'}
									</Button>
								</TableCell>
							</TableRow>
						)
					})}
				</TableBody>
			</NoxTable>

			{at !== null && (
				<Person
					key={at}
					holder={items.find((v) => v.alias === at)}
					writes={props.writes}
					may={props.may}
					onErased={() => {
						setGone((was) => [...was, ...items.filter((v) => v.alias === at).map((v) => uuid(v.id))])
						props.onOpen(null)
					}}
				/>
			)}
		</Section>
	)
}

/**
 * NewHolder adds somebody to this tenant, and gives them nothing.
 *
 * No password and no role, deliberately, which is `NewCustomer`'s argument one
 * level down: a way in belongs on the person, where it is the same act whether
 * they were created a minute ago or a year ago, and a form that minted a secret
 * as a side effect of creating a row would put one on screen before whoever is
 * looking had anybody to give it to.
 */
export function NewHolder(props: {
	tenant: Uint8Array | undefined
	may: (method: string) => boolean
	nameRef?: React.Ref<HTMLInputElement>
	layout?: (content: React.ReactNode, submit: { form: string; disabled: boolean }) => React.ReactNode
	onMade: (v: Holder) => void
}): React.ReactNode {
	const add = useCall(HolderService.method.add)
	const formId = useId()
	const [bad, setBad] = useState<string | null>(null)

	const tenant = props.tenant
	if (tenant === undefined) return null

	const allowed = props.may('/roster.HolderService/Add')
	const disabled = add.state === 'pending' || !allowed

	const content = (
		<div className="new-holder">
			<Form
				id={formId}
				onSubmit={(e) => {
					e.preventDefault()
					if (disabled) return

					const form = e.currentTarget
					const f = new FormData(form)

					setBad(null)
					void add
						.call({
							tenant: { key: { case: 'id', value: tenant } },
							alias: String(f.get('alias') ?? '').trim(),
							name: String(f.get('name') ?? '').trim(),
						})
						.then((v) => {
							form.reset()
							props.onMade(v)
						})
						.catch((e: unknown) => setBad(e instanceof Error ? e.message : 'no'))
				}}
			>
				<Input ref={props.nameRef} autoFocus name="name" />
				<Input name="alias" />
				{props.layout === undefined && <Button type="submit" disabled={disabled}>add somebody</Button>}
			</Form>

			{/* Said rather than hidden, for the reason `NewCustomer` says it: a
			    screen that dropped the form would leave somebody wondering
			    whether the feature exists. */}
			{!allowed && <p className="none">this needs /roster.HolderService/Add</p>}
			{bad !== null && <p className="bad">{bad}</p>}
		</div>
	)
	return props.layout === undefined ? content : props.layout(content, { form: formId, disabled })
}

type ActionFailure = { anchor: HTMLElement | null; text: string }

function actionFailure(anchor: HTMLElement | null, error: unknown): ActionFailure {
	return { anchor, text: error instanceof Error ? error.message : 'no' }
}

export function useChangeHolderStanding(): (holder: Holder, suspend: boolean) => Promise<void> {
	const { call: disable } = useCall(HolderService.method.disable)
	const { call: enable } = useCall(HolderService.method.enable)

	return async (holder, suspend) => {
		const write = suspend ? disable : enable
		await write({ ref: ref(holder.id), dateUpdated: holder.dateUpdated })
	}
}

// Date.now() counts whole milliseconds. Use the first tick at or after
// the bound, even when roster has stored a fraction of a millisecond.
function boundary(value: Timestamp): number {
	return Number(value.seconds) * 1000 + Math.ceil(value.nanos / 1_000_000)
}

function instant(value: Timestamp): string {
	const second = new Date(Number(value.seconds) * 1000).toISOString().slice(0, 19).replace('T', ' ')
	const fraction = String(value.nanos).padStart(9, '0').replace(/0+$/, '')
	return `${second}${fraction ? '.' + fraction : ''} UTC`
}

// Match Holder.AccessState. Crossing a boundary writes no row, so the
// visible status must also change when the clock alone moves.
export function HolderStatus({ holder, detail = false }: { holder: Holder; detail?: boolean }): React.ReactNode {
	const { dateDisabled, dateStarted, dateExpired } = holder
	const now = Date.now()
	const scheduled = dateStarted !== undefined && now < boundary(dateStarted)
	const expired = dateExpired !== undefined && now >= boundary(dateExpired)
	const next = dateDisabled ? undefined : scheduled ? dateStarted : expired ? undefined : dateExpired
	const [tick, setTick] = useState(0)
	useEffect(() => {
		if (!next) return
		const refresh = () => setTick(value => value + 1)
		const delay = Math.max(0, boundary(next) - Date.now())
		const timer = window.setTimeout(refresh, Math.min(delay, 2_147_483_647))
		document.addEventListener('visibilitychange', refresh)
		return () => {
			window.clearTimeout(timer)
			document.removeEventListener('visibilitychange', refresh)
		}
	}, [next, tick])

	if (dateDisabled) return detail ? `Suspended since ${when(dateDisabled)} UTC` : 'Suspended'
	if (scheduled) return detail ? `Scheduled for ${instant(dateStarted)}` : 'Scheduled'
	if (expired) return detail ? `Expired at ${instant(dateExpired)}` : 'Expired'
	if (!detail) return 'Enabled'
	return dateExpired ? `Active until ${instant(dateExpired)}` : 'Active'
}

function HolderStanding({ holder, may }: {
	holder: Holder
	may: (method: string) => boolean
}): React.ReactNode {
	const change = useChangeHolderStanding()
	const [pending, setPending] = useState(false)
	const [enable, setEnable] = useState<HTMLButtonElement | null>(null)
	const [statusOpen, setStatusOpen] = useState(false)
	const [confirmOpen, setConfirmOpen] = useState(false)
	const [failure, setFailure] = useState<(ActionFailure & { suspend: boolean }) | null>(null)
	const cancel = useRef<HTMLButtonElement>(null)
	const standing = useRef<HTMLDivElement>(null)
	const descriptionId = useId()
	const suspended = holder.dateDisabled !== undefined
	const canSuspend = !suspended && may('/roster.HolderService/Disable')
	const canEnable = suspended && may('/roster.HolderService/Enable')
	const closeConfirmation = () => setConfirmOpen(false)
	const error = <ErrorPopover anchor={failure?.anchor ?? null} message={failure?.text ?? null} onDismiss={() => setFailure(null)} />

	function setStanding(suspend: boolean, trigger: HTMLButtonElement): void {
		if (pending || !(suspend ? canSuspend : canEnable)) return
		setFailure(null)
		setPending(true)
		void change(holder, suspend)
			.then(() => { if (suspend) closeConfirmation() })
			.catch((error: unknown) => setFailure({ ...actionFailure(trigger, error), suspend }))
			.finally(() => setPending(false))
	}

	return (
		<section className="holder-standing-section" aria-label="Account status">
			<SectionGroup ref={standing} tabIndex={-1} className="holder-standing">
				<Section as="button" className="holder-standing-action" aria-label="Suspend" aria-haspopup="dialog"
					disabled={!canSuspend || pending} onClick={() => {
						setFailure(null)
						setConfirmOpen(true)
					}}>
					<HolderControlIcon kind="suspend" />
				</Section>
				<div
					onPointerEnter={(event) => { if (event.pointerType !== 'touch') setStatusOpen(true) }}
					onPointerLeave={() => {
						if (!enable?.matches(':focus-visible')) setStatusOpen(false)
					}}
					onFocus={() => setStatusOpen(true)}
					onBlur={(event) => {
						if (!event.currentTarget.matches(':hover')) setStatusOpen(false)
					}}>
					<Section as="button" ref={setEnable} className="holder-standing-action" aria-label="Enable"
						disabled={!canEnable} loading={pending && !confirmOpen}
						onClick={(event) => setStanding(false, event.currentTarget)}>
						<HolderControlIcon kind="enable" />
					</Section>
				</div>
			</SectionGroup>
			<Popover anchor={enable} placement="top" content={<HolderStatus holder={holder} detail />}
				open={statusOpen && !confirmOpen && failure === null} onOpenChange={setStatusOpen} />
			{failure?.suspend === false && error}
			<Dialog open={confirmOpen} onClose={closeConfirmation} frame={false} dismissible={!pending}
				aria-label="Suspend holder" aria-describedby={descriptionId} initialFocus={cancel}
				onClosed={() => {
					setFailure(null)
					if (suspended) (canEnable ? enable : standing.current)?.focus({ preventScroll: true })
				}}>
				<Card title="Suspend holder" close={closeConfirmation} closeLabel="Close" closeDisabled={pending} footer={
					<CardActions>
						<Button ref={cancel} type="button" disabled={pending} onClick={closeConfirmation}>Cancel</Button>
						<Button type="button" className="danger" disabled={!canSuspend} loading={pending}
							onClick={(event) => setStanding(true, event.currentTarget)}>Confirm</Button>
					</CardActions>
				}>
					<div id={descriptionId} className="holder-suspend-description">
						<p>Suspending <strong>{holder.alias}</strong> blocks sign-in and access through their existing sessions, API keys, and delegations.</p>
						<p>Enabling the account keeps its access period. Credentials and sessions that are still valid can be used during that period.</p>
					</div>
					{failure?.suspend === true && error}
				</Card>
			</Dialog>
		</section>
	)
}

function AddTotp({ holder, allowed, writes, open, close, onChanged }: {
	holder: Holder
	allowed: boolean
	writes: Writes
	open: boolean
	close: () => void
	onChanged: () => void
}): React.ReactNode {
	const formId = useId()
	const confirm = useRef<HTMLButtonElement>(null)
	const [name, setName] = useState('')
	const [pending, setPending] = useState(false)
	const [uri, setUri] = useState<string | null>(null)
	const [failure, setFailure] = useState<ActionFailure | null>(null)

	async function submit(event: React.FormEvent<HTMLFormElement>): Promise<void> {
		event.preventDefault()
		if (!allowed || pending || uri !== null) return
		setFailure(null)
		setPending(true)
		try {
			const result = await writes.credential.enrol({ holder: ref(holder.id), kind: 'totp', name: name.trim() })
			setUri(result.uri)
			onChanged()
		} catch (error) {
			setFailure(actionFailure(confirm.current, error))
		} finally {
			setPending(false)
		}
	}

	return (
		<Dialog open={open} onClose={close} dismissible={!pending} frame={false}
			className="add-dialog add-totp-dialog" aria-label="Add TOTP"
			onClosed={() => {
				setName('')
				setUri(null)
				setFailure(null)
			}}>
			<Card title="Add TOTP" close={close} closeLabel="Close" closeDisabled={pending} footer={
				<CardActions>
					{uri === null ? <>
						<Button type="button" disabled={pending} onClick={close}>Cancel</Button>
						<Button ref={confirm} type="submit" form={formId} disabled={!allowed} loading={pending}>Confirm</Button>
					</> : <Button type="button" onClick={close}>Done</Button>}
				</CardActions>
			}>
				{uri === null ? (
					<Form id={formId} onSubmit={(event) => void submit(event)}>
						<Input label="Authenticator name" value={name} readOnly={pending} onChange={(event) => setName(event.target.value)} />
					</Form>
				) : (
					<div className="login-method-secret">
						<Input label="Setup URI" value={uri} readOnly onFocus={(event) => event.currentTarget.select()} />
						<p className="note">Copy the setup URI before closing.</p>
					</div>
				)}
				<ErrorPopover anchor={failure?.anchor ?? null} message={failure?.text ?? null} onDismiss={() => setFailure(null)} />
			</Card>
		</Dialog>
	)
}

function HolderAccountControls({ holder, may, writes, onCredentialsChanged, onErased }: {
	holder: Holder
	may: (method: string) => boolean
	writes: Writes
	onCredentialsChanged: () => void
	onErased?: (() => void) | undefined
}): React.ReactNode {
	const { call: invalidate, state: invalidateState } = useCall(HolderService.method.invalidate)
	const [adding, setAdding] = useState(false)
	const [confirmErase, setConfirmErase] = useState(false)
	const [erasing, setErasing] = useState(false)
	const [failure, setFailure] = useState<ActionFailure | null>(null)
	const [eraseFailure, setEraseFailure] = useState<ActionFailure | null>(null)
	const cancelErase = useRef<HTMLButtonElement>(null)
	const eraseDescription = useId()
	const canAdd = may('/roster.CredentialService/Enrol')
	const canSignOut = may('/roster.HolderService/Invalidate')
	const canErase = may('/roster.HolderService/Erase')
	const closeErase = () => setConfirmErase(false)

	return (
		<>
			<SectionGroup className="holder-account-controls" role="group" aria-label="Holder controls">
				<Section as="button" type="button" className="holder-standing-action danger" aria-label="Erase holder"
					title="Erase holder" aria-haspopup="dialog" disabled={!canErase} onClick={() => setConfirmErase(true)}>
					<HolderControlIcon kind="erase" />
				</Section>
				<HolderStanding holder={holder} may={may} />
				<Section as="button" type="button" className="holder-standing-action" aria-label="Sign out everywhere"
					title="Sign out everywhere" disabled={!canSignOut} loading={invalidateState === 'pending'}
					onClick={(event) => {
						const anchor = event.currentTarget
						setFailure(null)
						// Asked again, for the terminals it ended among their keys.
						void invalidate({ ref: ref(holder.id) }).then(onCredentialsChanged).catch((error: unknown) => setFailure(actionFailure(anchor, error)))
					}}>
					<HolderControlIcon kind="sign-out" />
				</Section>
				<Section as="button" type="button" className="holder-standing-action" aria-label="Add TOTP"
					title="Add TOTP" aria-haspopup="dialog" disabled={!canAdd} onClick={() => setAdding(true)}>
					<HolderControlIcon kind="add" />
				</Section>
			</SectionGroup>
			<ErrorPopover anchor={failure?.anchor ?? null} message={failure?.text ?? null} onDismiss={() => setFailure(null)} />
			<AddTotp holder={holder} allowed={canAdd} writes={writes} open={adding} close={() => setAdding(false)} onChanged={onCredentialsChanged} />
			<Dialog open={confirmErase} onClose={closeErase} frame={false} dismissible={!erasing}
				aria-label="Erase holder" aria-describedby={eraseDescription} initialFocus={cancelErase}
				onClosed={() => setEraseFailure(null)}>
				<Card title="Erase holder" close={closeErase} closeLabel="Close" closeDisabled={erasing} footer={
					<CardActions>
						<Button ref={cancelErase} type="button" disabled={erasing} onClick={closeErase}>Cancel</Button>
						<Button type="button" className="danger" disabled={!canErase} loading={erasing} onClick={(event) => {
							const anchor = event.currentTarget
							setEraseFailure(null)
							setErasing(true)
							void writes.holder.erase(ref(holder.id))
								.then(() => {
									// Invalidation can unmount this dialog before onClosed runs.
									closeErase()
									onErased?.()
								})
								.catch((error: unknown) => setEraseFailure(actionFailure(anchor, error)))
								.finally(() => setErasing(false))
						}}>Erase</Button>
					</CardActions>
				}>
					<p id={eraseDescription}>Erasing <strong>{holder.alias}</strong> removes the holder from the list and ends their access. Their audit history is retained.</p>
					<ErrorPopover anchor={eraseFailure?.anchor ?? null} message={eraseFailure?.text ?? null} onDismiss={() => setEraseFailure(null)} />
				</Card>
			</Dialog>
		</>
	)
}

function HolderControlIcon({ kind }: { kind: 'erase' | 'suspend' | 'enable' | 'sign-out' | 'add' }): React.ReactNode {
	if (kind === 'suspend') return <SuspendIcon />
	if (kind === 'enable') return <EnableIcon />
	if (kind === 'erase') return <EraseIcon />
	if (kind === 'add') return <AddIcon />
	return <svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.5"
		strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M7 3H3v10h4m2-8 3 3-3 3m-4-3h7" /></svg>
}

function PlaceholderTable({ fields }: { fields: string[] }): React.ReactNode {
	return <NoxTable>
		<TableHeader><TableRow>{fields.map((field) => <TableHead key={field}>{field || <Checkbox disabled />}</TableHead>)}</TableRow></TableHeader>
		<TableBody><TableRow>{fields.map((field) => (
			<TableCell key={field}>{field ? <Skeleton width="65%" /> : <Checkbox disabled />}</TableCell>
		))}</TableRow></TableBody>
	</NoxTable>
}

function HolderJoinDate({ date }: { date: Holder['dateCreated'] }): React.ReactNode {
	if (date === undefined) return null
	const day = timestampDate(date).toISOString().slice(0, 10)
	return <div className="holder-profile-joined"><small>Joined</small><time className="mono" dateTime={day}>{day}</time></div>
}

export function HolderDetailSkeleton({ holder }: { holder: Holder | undefined }): React.ReactNode {
	const action = (kind: Parameters<typeof HolderControlIcon>[0]['kind']) => (
		<Section as="button" disabled className="holder-standing-action"><HolderControlIcon kind={kind} /></Section>
	)
	const add = <Button type="button" variant="toolbar" disabled><HolderControlIcon kind="add" /></Button>
	return <SkeletonGroup className="holder-detail holder-detail-loading" aria-busy="true" role="region" aria-label="Holder details">
		<SectionGroup columns={2} collapseAt={720} className="holder-detail-columns">
			<SectionColumn>
				<Section className="profile holder-profile-placeholder">
					<header className="holder-profile-header">
						<span className="holder-profile-placeholder-avatar" />
						{holder !== undefined && <div className="holder-profile-identity">
							<h4>{holder.profile?.displayName || holder.name || '—'}</h4><small>{holder.alias}</small>
						</div>}
						<HolderJoinDate date={holder?.dateCreated} />
					</header>
					<Form className="profile" columns={2}>
						{['display name', 'employee no', 'department', 'title', 'locale', 'time zone'].map((label) => (
							<FormField key={label} label={label}>
								<Skeleton variant="rect" className="holder-profile-input-placeholder" />
							</FormField>
						))}
					</Form>
					<div className="holder-profile-actions">
						<Button type="button" disabled>Cancel</Button><Button type="button" disabled>Save</Button>
					</div>
				</Section>
				<HolderProfileTablesSkeleton />
				<Section className="holder-contacts card-grid-section">
					<HolderSectionHeading title="Contacts" actions={add} />
					<CardGrid visibleRows={2.35} label="Contacts" scrollbarOffset={0} count={0} busy>{null}</CardGrid>
				</Section>
			</SectionColumn>
			<SectionColumn>
				<SectionGroup className="holder-account-controls">
					{action('erase')}
					<section className="holder-standing-section">
						<SectionGroup className="holder-standing">{action('suspend')}{action('enable')}</SectionGroup>
					</section>
					{action('sign-out')}{action('add')}
				</SectionGroup>
				<SectionGroup className="holder-sign-in">
					<div className="sign-in-methods-scroll holder-loading-grid">
						<SectionGroup className="sign-in-methods" columns={signInMethodColumns}>
							{Array.from({ length: 2 * signInMethodColumns }, (_, index) => (
								<Section key={index} className="sign-in-method-card holder-detail-placeholder">
									<Skeleton variant="rect" />
									{index === 0 && <span className="sign-in-method-type"><SignInMethodIcon kind="password" /><strong>PW</strong></span>}
								</Section>
							))}
						</SectionGroup>
					</div>
					<div className="sign-in-methods-edges" style={signInMethodGridStyle} aria-hidden="true">
						{Array.from({ length: signInMethodColumns }, (_, index) => <span key={index} />)}
					</div>
				</SectionGroup>
				<TableSection fillHeight className="keys">
					<SectionHeading title="keys" titleAs="h5" actions={<div className="keys-toolbar-actions">
						{add}<ActionMenu disabled label="API key actions" triggerClassName="keys-more" items={[]} />
					</div>} />
					<PlaceholderTable fields={['', 'name', 'methods', 'used']} />
				</TableSection>
				<TableSection fillHeight className="holder-teams">
					<SectionHeading title="Teams" titleAs="h5" actions={<div className="keys-toolbar-actions">
						{add}<ActionMenu disabled label="Team membership actions" triggerClassName="keys-more" items={[]} />
					</div>} />
					<PlaceholderTable fields={['', 'Team', 'Site', 'Role']} />
				</TableSection>
			</SectionColumn>
		</SectionGroup>
		<div className="holder-access">
			<div className="holder-access-apps"><Section as="button" disabled className="holder-access-app">
				<span className="holder-access-app-logo" aria-hidden="true">R</span><span className="holder-access-app-label">Roster</span>
			</Section></div>
			<SectionGroup columns={2} collapseAt={560} className="holder-access-panel">
				<div className="holder-access-sources-frame">
					<SectionColumn className="holder-access-sources">
						<TableSection className="holder-access-table"><SectionHeading title="Groups" titleAs="h5" /><PlaceholderTable fields={['Group', 'Role', 'Scope']} /></TableSection>
						<TableSection className="holder-access-table"><HolderSectionHeading title="Direct roles" /><PlaceholderTable fields={['Role', 'Scope']} /></TableSection>
					</SectionColumn>
				</div>
				<Section className="holder-access-rpcs"><HolderSectionHeading title="May call" /><Skeleton width="75%" /></Section>
			</SectionGroup>
		</div>
	</SkeletonGroup>
}

/**
 * Person is one person's ways in, and what whoever is administering them may do
 * about them.
 *
 * `may` is `Me.Get`'s answer about whoever is signed in, passed down rather
 * than asked again: it decides what is worth **drawing** and never what is
 * allowed. The server refuses either way, and a page that treated this as the
 * decision would be one an altered client could talk out of.
 */
export function Person(props: {
	holder: Holder | undefined
	writes: Writes
	may: (method: string) => boolean
	operator?: boolean
	detailTenant?: Uint8Array
	teamResourceLink?: TeamResourceLink
	records?: (badge: SignInBadge | undefined) => React.ReactNode
	allowPasswordErase?: boolean
	onDetailsReady?: (ready: boolean) => void

	// Said when this person was erased here, so the list above can stop
	// drawing them: a soft erase leaves the row and hides it from every read,
	// and a table still showing them would read as an erase that did not take.
	onErased?: () => void
}): React.ReactNode {
	const { queries } = useApp()
	const id = props.holder?.id
	const profilePolicy = useRow<Tenant>('roster.Tenant', props.detailTenant)?.config?.profile
	const method = HolderService.method.signsIn
	const input = { ref: id === undefined ? undefined : ref(id) }
	const vs = useQuery(method, input)
	const loading = vs.state === 'pending' && vs.data === undefined
	const { onDetailsReady } = props
	useLayoutEffect(() => { onDetailsReady?.(!loading) }, [loading, onDetailsReady])

	if (props.holder === undefined || id === undefined) return null
	if (loading) return props.detailTenant === undefined ? <p className="loading">…</p> : null
	if (vs.state === 'error' && vs.data === undefined) return <Failed at={vs.error} />

	const refresh = () => queries.forget(method, create(method.input, input))
	const contacts = <HolderContacts key={`contacts-${uuid(id)}`} holder={id} may={props.may} />
	// Query a single displayed person's profile. The directory table stays
	// a paginated list, with no extra read per visible row.
	const resolve = props.detailTenant && !props.operator && props.may('/roster.HolderService/Get') &&
		props.may('/roster.ProfileProviderService/Resolve') &&
		(props.holder.profileProvider || profilePolicy?.defaultProvider || profilePolicy?.enforced.length)
	const profile = resolve
		? <ResolvedProfile holder={props.holder} may={props.may} />
		: <Profile holder={props.holder} may={props.may} summary={props.detailTenant !== undefined} />
	const keys = <Keys keys={vs.data?.keys ?? []} holder={id} writes={props.writes} may={props.may} />
	const signInMethods = <SignInMethods ids={vs.data?.identities ?? []} creds={vs.data?.credentials ?? []} may={props.may}
		unlockPassword={() => props.writes.credential.unlock({ holder: ref(id) }).then(refresh)}
		erasePassword={props.allowPasswordErase === true ? async () => {
			await props.writes.credential.erase({ key: { case: 'kind', value: { holder: ref(id), kind: 'password', name: '' } } })
			refresh()
		} : undefined}
		issuePassword={async () => {
			const { secret } = await props.writes.credential.issue({ whose: { case: 'holder', value: ref(id) } })
			refresh()
			return secret
		}} />
	const controls = <HolderAccountControls holder={props.holder} writes={props.writes} may={props.may}
		onCredentialsChanged={refresh} onErased={props.onErased} />

	if (props.detailTenant !== undefined) {
		return (
			<article className="holder-detail">
				<SectionGroup columns={2} collapseAt={720} className="holder-detail-columns">
					<SectionColumn role="group" aria-label="Profile and contact">
						{profile}
						{contacts}
					</SectionColumn>
					<SectionColumn role="group" aria-label="Sign-in and access">
						{controls}
						{signInMethods}
						{keys}
						{!props.operator && !props.holder.labels['roster.app'] && !props.holder.labels['roster.declared'] &&
							<ConnectedApps key={'apps-' + uuid(id)} holder={id} alias={props.holder.alias} may={props.may} />}
						{props.operator ? props.records?.(vs.data?.badge) :
							<HolderTeams key={uuid(id)} holder={id} tenant={props.detailTenant} may={props.may} link={props.teamResourceLink} />}
					</SectionColumn>
				</SectionGroup>
				<HolderAccess key={uuid(id)} holder={id} may={props.may} />
				{!props.operator && props.records?.(vs.data?.badge)}
			</article>
		)
	}

	return (
		<Section className="within holder">
			<h4>{props.holder.alias}</h4>
			{controls}
			{signInMethods}
			{contacts}
			<Reaches holder={id} may={props.may} />
			{profile}
			{keys}
		</Section>
	)
}

/**
 * Reaches is what this person may call at roster, as the gate decides it.
 *
 * `Holder.Reaches` answers the same union `MeService.Get` answers about the
 * caller -- bindings, groups, teams, added up by the policy's own function --
 * as patterns. Drawn beside the ways in because an operator asking "who is
 * this" wants both halves: how they get in, and what they may do once in.
 */
function Reaches(props: { holder: Uint8Array; may: (method: string) => boolean }): React.ReactNode {
	const allowed = props.may('/roster.HolderService/Reaches')
	// At roster: what this page draws is roster's, of roster's roles.
	const vs = useQuery(HolderService.method.reaches, {
		ref: allowed ? { key: { case: 'id', value: props.holder } } : undefined,
		at: { case: 'roster', value: true },
	})

	if (!allowed) {
		return (
			<Section className="reaches">
				<h5>may call</h5>
				<p className="none">this needs /roster.HolderService/Reaches</p>
			</Section>
		)
	}
	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <Failed at={vs.error} />

	const ms = vs.data?.methods ?? []

	return (
		<Section className="reaches">
			<h5>may call</h5>
			{ms.length === 0 ? (
				<p className="none">nothing — no role reaches them, by any path</p>
			) : (
				<ul className="methods">
					{ms.map((m) => (
						<li key={m}>
							<code>{m}</code>
						</li>
					))}
				</ul>
			)}
			<p className="note">
				{vs.data?.everySite === true
					? 'across the whole tenant'
					: (vs.data?.sites.length ?? 0) > 0
						? `in ${vs.data?.sites.length} site(s)`
						: 'nowhere in particular'}
				{' — '}patterns, as the roles wrote them, added up over bindings, groups
				and teams the way the gate adds them up.
			</p>
		</Section>
	)
}

function KeyTime({ value, now, kind = 'used', detail = false }: {
	value: SignInKey['dateUsed']
	now: number
	kind?: 'used' | 'expiry' | 'revoked' | 'ended'
	detail?: boolean
}): React.ReactNode {
	if (value === undefined) return <span className="none">{kind === 'expiry' ? 'Never expires' : 'Never'}</span>
	const date = timestampDate(value)
	const expired = kind === 'expiry' && date.getTime() <= now
	const stopped = kind === 'revoked' || kind === 'ended'
	const prefix = kind === 'revoked' ? 'Revoked ' : kind === 'ended' ? 'Ended ' : kind === 'expiry' ? (expired ? 'Expired ' : 'Expires ') : ''
	const exact = `${when(value)} UTC`
	return (
		<>
			<span className={expired || stopped ? 'bad' : undefined}>
				{prefix}
				<RelativeTime value={date} now={now} compact={!detail} title={exact} />
			</span>
			{detail && <small className="key-detail-date">{exact}</small>}
		</>
	)
}

function KeyMethods({ methods, scope, signIn }: Pick<SignInKey, 'methods' | 'scope' | 'signIn'>): React.ReactNode {
	const ordered = useMemo(() => [...methods].sort((a, b) => Number(b.includes('*')) - Number(a.includes('*'))), [methods])
	const row = useRef<HTMLDivElement>(null)
	const measure = useRef<HTMLDivElement>(null)
	const counter = useRef<HTMLSpanElement>(null)
	const [limit, setLimit] = useState(1)

	useLayoutEffect(() => {
		const line = row.current
		const sample = measure.current
		const more = counter.current
		if (line === null || sample === null || more === null) return

		const badges = Array.from(sample.children).slice(0, -1)
		const fit = () => {
			const gap = parseFloat(getComputedStyle(sample).columnGap)
			const extra = gap + more.getBoundingClientRect().width
			let width = 0
			let shown = 0
			for (const badge of badges) {
				width += badge.getBoundingClientRect().width + (shown === 0 ? 0 : gap)
				const needsCounter = shown + 1 < badges.length
				if (width + (needsCounter ? extra : 0) > line.clientWidth) break
				shown += 1
			}
			setLimit(Math.max(1, shown))
		}

		fit()
		const observer = new ResizeObserver(fit)
		observer.observe(line)
		observer.observe(sample)
		return () => observer.disconnect()
	}, [ordered])

	const shown = ordered.slice(0, ordered.length === 1 ? 1 : limit)
	const hidden = ordered.length - shown.length
	return (
		<>
			{signIn && <span className="key-sign-in none" title={terminalSignIn}>{terminalSignIn}</span>}
			<div className="key-methods" ref={row}>
				{shown.map((method, index) => <span className="key-method-badge" key={index} title={method}>{method}</span>)}
				{hidden > 0 && <span className="key-method-count">+{hidden}</span>}
				{ordered.length > 1 && (
					<div className="key-methods-measure" ref={measure} aria-hidden="true">
						{ordered.map((method, index) => <span className="key-method-badge" key={index} data-measure={method} />)}
						<span className="key-method-count" ref={counter} data-measure={`+${ordered.length - 1}`} />
					</div>
				)}
			</div>
			{scope !== '' && <span className="key-scope none" title={scope}>scope at the app: {scope}</span>}
		</>
	)
}

/**
 * Keys is what a machine of theirs holds, and the one act on it.
 *
 * # Why it is here and not on the tenants screen
 *
 * A key **is** a way in: it resolves to its holder, so a call made with it is
 * made as them. Revoking a key belongs on the same screen as managing sign-in
 * credentials and suspending the holder.
 *
 * # What is not here
 *
 * The secret, and there is nowhere it could come from: what is stored is a
 * hash. A key is readable exactly once, at the moment it is minted, and this
 * page shows it then and never again.
 */
function Keys(props: {
	keys: SignInKey[]
	holder: Uint8Array
	writes: Writes
	may: (method: string) => boolean
}): React.ReactNode {
	const [selected, setSelected] = useState(() => new Set<string>())
	const formId = useId()
	const expiryId = useId()
	const methodsId = useId()
	const nameInput = useRef<HTMLInputElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const formViewport = useRef<HTMLDivElement>(null)
	const keyPages = useRef<HTMLDivElement>(null)
	const tokenInput = useRef<HTMLInputElement>(null)
	const resetOnClose = useRef(false)
	const [adding, setAdding] = useState(false)
	const [issuing, setIssuing] = useState(false)
	const [issued, setIssued] = useState<{ token: string; height: number } | null>(null)
	const [copyStatus, setCopyStatus] = useState('Click to copy')
	const [failure, setFailure] = useState<ActionFailure | null>(null)
	const [name, setName] = useState('')
	const [methods, setMethods] = useState('')
	const [expires, setExpires] = useState<string | null>(null)
	const [selectedKey, setSelectedKey] = useState<SignInKey | null>(null)
	const [detailsOpen, setDetailsOpen] = useState(false)
	const [now, setNow] = useState(Date.now)
	useEffect(() => {
		const timer = window.setInterval(() => setNow(Date.now()), 30000)
		return () => window.clearInterval(timer)
	}, [])

	// Apply successful writes locally because `SignsIn` does not revalidate.
	const [gone, setGone] = useState<string[]>([])
	const [made, setMade] = useState<SignInKey[]>([])
	const [revoked, setRevoked] = useState(() => new Map<string, NonNullable<SignInKey['dateRevoked']>>())

	const keys = new Map<string, SignInKey>()
	for (const key of [...props.keys, ...made]) {
		const id = uuid(key.id)
		if (!gone.includes(id) && !keys.has(id)) {
			const at = revoked.get(id)
			keys.set(id, at === undefined ? key : { ...key, dateRevoked: at })
		}
	}
	const rows = [...keys]
	const selection = useRangeSelection({ items: [...keys.keys()], selected, onSelectionChange: setSelected })
	const checked = rows.filter(([id]) => selected.has(id))
	const revocable = checked.filter(([, key]) => key.dateRevoked === undefined)
	const mayRevoke = props.may('/roster.ApiKeyService/Revoke')
	const mayErase = props.may('/roster.ApiKeyService/Erase')

	const changeChecked = async (action: 'Revoke' | 'Erase') => {
		const erased: string[] = []
		const stopped = new Map<string, NonNullable<SignInKey['dateRevoked']>>()
		const errors: string[] = []
		for (const [id, key] of action === 'Revoke' ? revocable : checked) {
			try {
				const ref = { key: { case: 'id' as const, value: key.id } }
				if (action === 'Revoke') {
					const { dateRevoked } = await props.writes.apiKey.revoke({ ref })
					if (dateRevoked === undefined) throw new Error('The server returned no revocation time.')
					stopped.set(id, dateRevoked)
				} else {
					await props.writes.apiKey.erase(ref)
					erased.push(id)
				}
			} catch (error) {
				errors.push(`${key.name || key.alias}: ${error instanceof Error ? error.message : 'Request failed.'}`)
			}
		}
		if (stopped.size > 0) {
			setRevoked((was) => new Map([...was, ...stopped]))
			setNow(Date.now())
		}
		if (erased.length > 0) {
			setGone((was) => [...was, ...erased])
			setSelected((was) => new Set([...was].filter((id) => !erased.includes(id))))
		}
		if (errors.length > 0) {
			throw new Error(errors.length === 1 ? errors[0] : `${errors[0]} (${errors.length} failed)`)
		}
	}

	const mayIssue = props.may('/roster.ApiKeyService/Issue')
	const allowedMethods = methods.split(/\r?\n/).map((method) => method.trim()).filter(Boolean)
	const today = new Date().toISOString().slice(0, 10)
	const canSubmit = mayIssue && !issuing && issued === null && name.trim() !== '' && allowedMethods.length > 0
		&& (expires === null || expires >= today)
	const closeAdd = () => setAdding(false)
	const closeAndReset = () => {
		resetOnClose.current = true
		closeAdd()
	}
	useLayoutEffect(() => {
		if (issued === null) return
		const viewport = formViewport.current
		if (viewport) viewport.scrollTop = (viewport.scrollHeight - viewport.clientHeight) / 2
		tokenInput.current?.focus({ preventScroll: true })
	}, [issued])

	const copyToken = async (input: HTMLInputElement) => {
		input.select()
		try {
			await navigator.clipboard.writeText(input.value)
			if (input.isConnected) setCopyStatus('Copied')
		} catch {
			if (input.isConnected) setCopyStatus('Copy failed')
		}
	}

	const who = { key: { case: 'id' as const, value: props.holder } }
	return (
		<>
			<TableSection className="keys" fillHeight>
				<SectionHeading title="keys" titleAs="h5" actions={<div className="keys-toolbar-actions">
						<Button type="button" variant="toolbar" aria-label="Add API key" aria-haspopup="dialog"
							disabled={!mayIssue} onClick={() => setAdding(true)}>
							<AddIcon />
						</Button>
						<ActionMenu label="API key actions" triggerClassName="keys-more" awaitAction
							items={[
								{ label: 'Revoke' as const, icon: <RevokeIcon />, disabled: !mayRevoke || revocable.length === 0 },
								{ label: 'Erase' as const, icon: <EraseIcon />, disabled: !mayErase || checked.length === 0 },
							].map(({ label, icon, disabled }) => ({
								label, icon,
								danger: true,
								disabled,
								run: () => changeChecked(label),
							}))} />
					</div>} />
				<TableScrollArea viewportClassName="keys-table-viewport" horizontalScrollbar={false} scrollbarLabel="Scroll API keys">
					<NoxTable {...selection.getContainerProps()} aria-label="API keys" className="keys-table">
						<colgroup>
							<col className="key-select-column" /><col className="key-name-column" /><col /><col className="key-used-column" />
						</colgroup>
						<TableHeader>
							<TableRow>
								<TableHead>
									<Checkbox aria-label="Select all API keys" {...selection.getSelectAllProps()} />
								</TableHead>
								<TableHead>name</TableHead><TableHead>methods</TableHead><TableHead>used</TableHead>
							</TableRow>
						</TableHeader>
						<TableBody>
							{rows.length === 0 && <TableRow><TableCell colSpan={4} className="none">No API keys</TableCell></TableRow>}
							{rows.map(([id, v]) => (
								<TableRow key={id} selected={selected.has(id)} className="key-row" onClick={(event) => {
										event.currentTarget.querySelector<HTMLButtonElement>('.key-open')?.focus({ preventScroll: true })
										setSelectedKey(v)
										setDetailsOpen(true)
									}}>
									<TableCell onClick={(event) => event.stopPropagation()}>
										<Checkbox aria-label={`Select API key ${v.name || v.alias}`} {...selection.getCheckboxProps(id)} />
									</TableCell>
									<TableCell>
										<button type="button" className="key-open" aria-haspopup="dialog" aria-label={`Open API key ${v.name || v.alias}`}>
											<span className="key-name" title={v.name || v.alias}>{v.name || v.alias}</span>
											<span className="key-expiry"><KeyTime value={v.dateRevoked ?? v.dateExpired} now={now}
												kind={v.dateRevoked === undefined ? 'expiry' : v.signIn ? 'ended' : 'revoked'} /></span>
										</button>
									</TableCell>
									<TableCell><KeyMethods methods={v.methods} scope={v.scope} signIn={v.signIn} /></TableCell>
									<TableCell><div className="key-used"><KeyTime value={v.dateUsed} now={now} /></div></TableCell>
								</TableRow>
							))}
						</TableBody>
					</NoxTable>
				</TableScrollArea>
			</TableSection>
			{selectedKey !== null && (
				<Dialog open={detailsOpen} onClose={() => setDetailsOpen(false)} onClosed={() => setSelectedKey(null)}
					frame={false} className="key-detail-dialog" aria-label={`API key ${selectedKey.name || selectedKey.alias}`}>
					<Card title={selectedKey.name || selectedKey.alias} close={() => setDetailsOpen(false)} closeLabel="Close">
						<ScrollArea className="key-detail-scroll" scrollbarLabel="Scroll API key details">
							<dl className="key-details">
								<dt>Alias</dt><dd className="mono">{selectedKey.alias}</dd>
								<dt>ID</dt><dd className="mono">{uuid(selectedKey.id)}</dd>
								{selectedKey.signIn && <><dt>Made by</dt><dd>Signing in at a terminal; signing out everywhere ends it</dd></>}
								<dt>Expiration</dt><dd><KeyTime value={selectedKey.dateExpired} now={now} kind="expiry" detail /></dd>
								{selectedKey.dateRevoked !== undefined && <><dt>{selectedKey.signIn ? 'Ended' : 'Revoked'}</dt><dd><KeyTime value={selectedKey.dateRevoked} now={now} detail /></dd></>}
								<dt>Last used</dt><dd><KeyTime value={selectedKey.dateUsed} now={now} detail /></dd>
								{selectedKey.appAlias !== '' && <><dt>App</dt><dd>{selectedKey.appAlias}</dd></>}
								{selectedKey.scope !== '' && <><dt>Scope</dt><dd>{selectedKey.scope}</dd></>}
								<dt>Allowed methods</dt>
								<dd>
									{keyAllows({ signIn: selectedKey.signIn, methods: selectedKey.methods, app: selectedKey.appAlias }, 'them')}
									{selectedKey.methods.length > 0 &&
										<ul className="key-detail-methods">{selectedKey.methods.map((method, index) => <li key={index}><code>{method}</code></li>)}</ul>}
								</dd>
							</dl>
						</ScrollArea>
					</Card>
				</Dialog>
			)}

			<Dialog open={adding} onClose={closeAdd} initialFocus={nameInput}
				frame={false} className="add-dialog" aria-label="Add API key"
				dismissible={!issuing} onClosed={() => {
					if (resetOnClose.current || issued !== null) {
						resetOnClose.current = false
						setName('')
						setMethods('')
						setExpires(null)
					}
					setFailure(null)
					setIssued(null)
					setCopyStatus('Click to copy')
				}}>
				<Card title="Add API key" close={closeAdd} closeLabel="Close" closeDisabled={issuing} footer={
					<CardActions>
						{issued === null ? <>
							<Button type="button" disabled={issuing} onClick={closeAndReset}>Cancel</Button>
							<Button ref={confirm} type="submit" form={formId} disabled={!canSubmit}>Confirm</Button>
						</> : <Button type="button" onClick={closeAdd}>Done</Button>}
					</CardActions>
				}>
					<ScrollArea className="key-form-scroll" scrollbarLabel="Scroll API key form" viewportRef={formViewport}>
						<SlidingPages ref={keyPages} className="key-pages"
							value={issued === null ? 'form' : 'token'} resize="none" focusOnChange={false}
							style={issued === null ? undefined : { height: issued.height }}>
							<SlidingPage value="form">
								<Form id={formId} columns={2} onSubmit={(event) => {
									event.preventDefault()
									const pages = keyPages.current
									if (!canSubmit || pages === null) return
									setFailure(null)
									setIssuing(true)
									void props.writes.apiKey
										.issue({
											whose: { case: 'holder', value: who },
											name: name.trim(),
											methods: allowedMethods,
											dateExpired: expires === null ? undefined : timestampFromDate(new Date(`${expires}T23:59:59.999Z`)),
										})
										.then((r) => {
											const row = r.key
											if (row !== undefined) setMade((was) => [...was, keyOf(row)])
											setIssued({ token: r.token, height: parseFloat(getComputedStyle(pages).height) })
										})
										.catch((e: unknown) => setFailure(actionFailure(confirm.current, e)))
										.finally(() => setIssuing(false))
								}}>
									<Input ref={nameInput} label="key name" value={name} required readOnly={issuing}
										onChange={(event) => setName(event.target.value)} />
									<FormField label="expires" htmlFor={expiryId}>
										<DatePicker id={expiryId} label="expires" placeholder="never expires" min={today} max="9999-12-31"
											value={expires} disabled={issuing} onChange={setExpires} formatDate={(date) => date} className="key-expiry-picker" />
									</FormField>
									<FormField label="allowed methods" htmlFor={methodsId} fullWidth>
										<ScrollArea className="key-methods-scroll" scrollbarLabel="Scroll allowed methods">
											<div className="key-methods-input">
												<span aria-hidden="true">{methods}{' '}</span>
												<textarea id={methodsId} rows={4} spellCheck={false}
													placeholder={'/roster.HolderService/List\n/roster.MeService/Get'} value={methods} required readOnly={issuing}
													onChange={(event) => setMethods(event.target.value)} />
											</div>
										</ScrollArea>
									</FormField>
								</Form>
							</SlidingPage>
							<SlidingPage value="token">
								{issued !== null && (
									<div className="issued-key">
										<input ref={tokenInput} aria-label="API key token" readOnly value={issued.token}
											onClick={(event) => void copyToken(event.currentTarget)}
											onKeyDown={(event) => {
												if (event.key === 'Enter') void copyToken(event.currentTarget)
											}} />
										<p className="note" role="status">{copyStatus}</p>
									</div>
								)}
							</SlidingPage>
						</SlidingPages>
					</ScrollArea>
					<ErrorPopover anchor={failure?.anchor ?? null} message={failure?.text ?? null} onDismiss={() => setFailure(null)} />
				</Card>
			</Dialog>
		</>
	)
}

type SignInMethod = {
	key: string
	title: string
	icon: string
	subtitle: string
	summaryLabel: string
	summary: string
} & ({ credential: SignInCredential | undefined; identity?: never } | { identity: SignInIdentity; credential?: never })

export const credentialLabels: Readonly<Record<string, string>> = {
	password: 'Password',
	totp: 'TOTP',
	webauthn: 'Security key',
	recovery: 'Recovery codes',
}

const signInMethodIcons: Readonly<Record<string, string>> = {
	password: 'M14.5 3.5a5 5 0 0 0-4.63 6.89L3 17.25V21h3.75l1.5-1.5V17h2.5l2.86-2.87A5 5 0 1 0 14.5 3.5ZM16 8h.01',
	totp: 'M9 3h6a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H9a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Zm1 7h.01m2 0h.01m2 0h.01M11 18h2',
	webauthn: 'M9 8V3h6v5m-6 0h6a2 2 0 0 1 2 2v8a3 3 0 0 1-3 3h-4a3 3 0 0 1-3-3v-8a2 2 0 0 1 2-2Zm3 6h.01',
	external: 'M10 13a4 4 0 0 0 6 .5l3.5-3.5a4 4 0 0 0-5.65-5.65l-2 2M14 11a4 4 0 0 0-6-.5L4.5 14a4 4 0 0 0 5.65 5.65l2-2',
}

function SignInMethodIcon({ kind }: { kind: string }): React.ReactNode {
	return (
		<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor"
			strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
			<path d={signInMethodIcons[kind] ?? 'M12 3 5 6v5c0 5 3 8 7 10 4-2 7-5 7-10V6l-7-3Z'} />
		</svg>
	)
}

const signInMethodColumns = 4
const signInMethodGridStyle = { gridTemplateColumns: `repeat(${signInMethodColumns}, minmax(0, 1fr))` }

function credentialSignInMethod(v: SignInCredential): SignInMethod {
	return {
		key: v.kind === 'password' ? 'password' : `credential:${v.kind}:${v.name}`,
		title: credentialLabels[v.kind] ?? v.kind,
		icon: v.kind,
		subtitle: v.name,
		summaryLabel: v.dateUnlocked === undefined ? 'Last changed' : 'Locked until',
		summary: v.dateUnlocked === undefined ? when(v.dateRotated).slice(0, 10) || 'Never' : when(v.dateUnlocked),
		credential: v,
	}
}

function SignInAccountId({ value }: { value: string }): React.ReactNode {
	const field = useRef<HTMLSpanElement>(null)
	const [failure, setFailure] = useState<ActionFailure | null>(null)
	const abbreviated = value.length > 13
	const copy = async () => {
		setFailure(null)
		try {
			await navigator.clipboard.writeText(value)
		} catch (error) {
			const button = field.current?.querySelector('button')
			if (button) setFailure(actionFailure(button, error))
		}
	}

	return (
		<span ref={field} className="sign-in-account-id">
			<IdentifierValue value={value} prefixLength={value.length}
				copyTrigger="value" copyLabel={`Copy account ID ${value}`} onCopy={copy}
				className={abbreviated ? 'sign-in-account-id-abbreviated' : undefined}
				style={abbreviated ? { '--sign-in-id-suffix': JSON.stringify(`…${value.slice(-4)}`) } as React.CSSProperties : undefined} />
			<ErrorPopover anchor={failure?.anchor ?? null} message={failure?.text ?? null} onDismiss={() => setFailure(null)} />
		</span>
	)
}

function SignInMethods(props: {
	ids: SignInIdentity[]
	creds: SignInCredential[]
	may: (method: string) => boolean
	unlockPassword: () => Promise<void>
	issuePassword: () => Promise<string>
	erasePassword?: (() => Promise<void>) | undefined
}): React.ReactNode {
	const unlink = useCall(IdentityService.method.erase)
	const region = useRef<HTMLDivElement>(null)
	const [gone, setGone] = useState<string[]>([])
	const [bad, setBad] = useState<ActionFailure | null>(null)
	const [selected, setSelected] = useState<SignInMethod | null>(null)
	const [open, setOpen] = useState(false)
	const [unlocking, setUnlocking] = useState(false)
	const [clearedLock, setClearedLock] = useState<number>()
	const [clock, setClock] = useState(Date.now)
	const [passwordAction, setPasswordAction] = useState<{ stage: 'issue' | 'erase' } | { stage: 'issued'; secret: string } | null>(null)
	const [writingPassword, setWritingPassword] = useState(false)
	const unlinking = unlink.state === 'pending'
	const pending = unlinking || unlocking || writingPassword
	const canIssuePassword = props.may('/roster.CredentialService/Issue')
	const canErasePassword = props.erasePassword !== undefined && props.may('/roster.CredentialService/Erase')
	const erasingPassword = passwordAction?.stage === 'erase'
	const canConfirmPasswordAction = erasingPassword ? canErasePassword : canIssuePassword

	const ids = props.ids.filter((v) => !gone.includes(uuid(v.id)))
	const passwordCredential = props.creds.find((credential) => credential.kind === 'password')
	const lockUntil = passwordCredential?.dateUnlocked === undefined ? undefined : timestampDate(passwordCredential.dateUnlocked).getTime()
	const passwordLocked = lockUntil !== undefined && lockUntil !== clearedLock && lockUntil > Date.now()
	useEffect(() => {
		if (lockUntil === undefined || lockUntil === clearedLock) return
		const delay = lockUntil - Date.now()
		if (delay <= 0) return
		const timer = window.setTimeout(() => setClock(Date.now()), Math.min(delay, 2_147_483_647))
		return () => window.clearTimeout(timer)
	}, [lockUntil, clearedLock, clock])

	const methods: SignInMethod[] = [
		passwordCredential === undefined
			? { key: 'password', title: 'Password', icon: 'password', subtitle: '', summaryLabel: '', summary: 'Not set', credential: undefined }
			: credentialSignInMethod(passwordLocked ? passwordCredential : { ...passwordCredential, dateUnlocked: undefined }),
		...props.creds.filter((credential) => credential.kind !== 'password').map(credentialSignInMethod),
		...ids.map((v): SignInMethod => ({
			key: `identity:${uuid(v.id)}`,
			title: v.provider,
			icon: 'external',
			subtitle: v.subject,
			summaryLabel: 'Linked on',
			summary: when(v.dateCreated).slice(0, 10) || '—',
			identity: v,
		})),
	]
	const rows = Math.max(2, Math.ceil(methods.length / signInMethodColumns))
	const emptySlots = rows * signInMethodColumns - methods.length
	const identity = selected?.identity
	const credential = methods.find((method) => method.key === selected?.key)?.credential
	const password = selected?.key === 'password'
	const close = () => setOpen(false)

	async function confirmPasswordAction(event: React.MouseEvent<HTMLButtonElement>): Promise<void> {
		if (pending || !canConfirmPasswordAction) return
		const anchor = event.currentTarget
		setBad(null)
		setWritingPassword(true)
		try {
			if (erasingPassword && props.erasePassword !== undefined) {
				await props.erasePassword()
				close()
			} else {
				const secret = await props.issuePassword()
				setPasswordAction({ stage: 'issued', secret })
			}
		} catch (error) {
			setBad(actionFailure(anchor, error))
		} finally {
			setWritingPassword(false)
		}
	}

	let passwordActions: React.ReactNode
	if (passwordAction?.stage === 'issued') {
		passwordActions = <Button type="button" onClick={close}>Done</Button>
	} else if (passwordAction !== null) {
		passwordActions = <>
			<Button type="button" disabled={writingPassword} onClick={() => {
				setBad(null)
				setPasswordAction(null)
			}}>Cancel</Button>
			<Button type="button" autoFocus className={erasingPassword ? 'danger' : undefined}
				disabled={!canConfirmPasswordAction} loading={writingPassword} onClick={(event) => void confirmPasswordAction(event)}>
				{erasingPassword ? 'Erase' : 'Confirm'}
			</Button>
		</>
	} else if (password) {
		passwordActions = <>
			{credential !== undefined && props.erasePassword !== undefined && (
				<Button type="button" className="danger" disabled={!canErasePassword || pending} onClick={() => {
					setBad(null)
					setPasswordAction({ stage: 'erase' })
				}}>Erase</Button>
			)}
			<Button type="button" disabled={!canIssuePassword || pending} onClick={() => {
				setBad(null)
				setPasswordAction({ stage: 'issue' })
			}}>
				{credential === undefined ? 'Set' : 'Reset'}
			</Button>
			{credential !== undefined && (
				<Button type="button" className="password-unlock" loading={unlocking}
					disabled={!passwordLocked || !props.may('/roster.CredentialService/Unlock')} onClick={(event) => {
					const anchor = event.currentTarget
					setBad(null)
					setUnlocking(true)
					void props.unlockPassword()
						.then(() => setClearedLock(lockUntil))
						.catch((error: unknown) => setBad(actionFailure(anchor, error)))
						.finally(() => setUnlocking(false))
				}}>Unlock</Button>
			)}
		</>
	}

	const body = passwordAction?.stage === 'issued' ? (
		<div className="login-method-secret">
			<Input label="New password" value={passwordAction.secret} autoFocus readOnly onFocus={(event) => event.currentTarget.select()} />
			<p className="note password-issue-note">Copy the password before closing.</p>
		</div>
	) : passwordAction !== null ? (
		<p className="note password-issue-note">{erasingPassword
			? 'The holder needs another working sign-in method before their password can be erased.'
			: 'Issuing a password invalidates existing sessions, API keys, and delegations.'}</p>
	) : (
		<dl className="sign-in-method-details">
			{password && credential === undefined && <><dt>Status</dt><dd>Not set</dd></>}
			{identity !== undefined && (
				<>
					<dt>Account ID</dt>
					<dd className="mono"><SignInAccountId value={identity.subject} /></dd>
					<dt>Linked on</dt>
					<dd>{when(identity.dateCreated) || '—'}</dd>
				</>
			)}
			{credential !== undefined && (
				<>
					{credential.name !== '' && <><dt>Name</dt><dd>{credential.name}</dd></>}
					<dt>Last changed</dt>
					<dd>{when(credential.dateRotated) || 'Never changed'}</dd>
					{credential.dateUnlocked !== undefined && (
						<><dt>Locked until</dt><dd className="bad">{when(credential.dateUnlocked)}</dd></>
					)}
				</>
			)}
		</dl>
	)

	return (
		<SectionGroup ref={region} className="holder-sign-in" role="region" aria-label="Sign-In Methods" tabIndex={-1}>
			<ScrollArea className="sign-in-methods-scroll" scrollbarOffset={-5} scrollbarLabel="Scroll sign-in methods">
				<SectionGroup className="sign-in-methods" columns={signInMethodColumns}>
					{methods.map((method) => (
						<Section as="button" key={method.key} type="button" effect="none" className="sign-in-method-card" aria-haspopup="dialog"
							onClick={() => {
								setSelected(method)
								setOpen(true)
							}}>
							<span className="sign-in-method-type">
								<SignInMethodIcon kind={method.icon} />
								<strong>{method.icon === 'password' ? <abbr title={method.title}>PW</abbr> : method.title}</strong>
							</span>
							{method.subtitle !== '' && <small className="sign-in-method-subtitle" title={method.subtitle}>{method.subtitle}</small>}
							<span className="sign-in-method-summary">
								{method.summaryLabel !== '' && <small>{method.summaryLabel}</small>}
								<span className={method.credential?.dateUnlocked === undefined ? undefined : 'bad'}>{method.summary}</span>
							</span>
						</Section>
					))}
					{Array.from({ length: emptySlots }, (_, index) => (
						<Section key={index} className="sign-in-method-empty" aria-hidden="true" />
					))}
				</SectionGroup>
			</ScrollArea>
			<div className="sign-in-methods-edges" style={signInMethodGridStyle} aria-hidden="true">
				{Array.from({ length: signInMethodColumns }, (_, column) => <span key={column} />)}
			</div>
			{selected !== null && (
				<Dialog open={open} onClose={close} frame={false} className="sign-in-method-dialog"
					aria-label={selected.title} dismissible={!pending} onClosed={() => {
						if (identity !== undefined && gone.includes(uuid(identity.id))) region.current?.focus({ preventScroll: true })
						setSelected(null)
						setBad(null)
						setPasswordAction(null)
					}}>
					<Card title={selected.title} close={close} closeLabel="Close" closeDisabled={pending} footer={(identity !== undefined || password) && (
						<CardActions>
							{identity !== undefined && <Button type="button" loading={unlinking} disabled={!props.may('/roster.IdentityService/Erase')}
								onClick={(event) => {
									const anchor = event.currentTarget
									setBad(null)
									void unlink.call({ key: { case: 'id', value: identity.id } })
										.then(() => {
											setGone((was) => [...was, uuid(identity.id)])
											close()
										})
										.catch((e: unknown) => setBad(actionFailure(anchor, e)))
								}}>
								Unlink
							</Button>}
							{passwordActions}
						</CardActions>
					)}>
						{password
							? <ScrollArea scrollbarLabel="Scroll password details">{body}</ScrollArea>
							: body}
						<ErrorPopover anchor={bad?.anchor ?? null} message={bad?.text ?? null} onDismiss={() => setBad(null)} />
					</Card>
				</Dialog>
			)}
		</SectionGroup>
	)
}

function PhoneFields({ phone }: { phone: Phone | undefined }) {
	const [kind, setKind] = useState(phone?.kind ?? '')
	const options = ['', 'work', 'mobile', 'home', 'fax', 'pager', 'other'].map(value => ({ value, label: value || 'Unspecified' }))
	return <>
		<Input name="number" label="Number" type="tel" required maxLength={64} defaultValue={phone?.number ?? ''} />
		<FormField label="Kind">
			<ValueMenu label="Kind" value={kind} options={options} choose={setKind} />
			<input type="hidden" name="kind" value={kind} />
		</FormField>
	</>
}

type Contact = Email | Phone

function HolderContacts({ holder, may }: { holder: Uint8Array; may: (method: string) => boolean }): React.ReactNode {
	const filters = [{ holder: ref(holder) }]
	const readEmails = may('/roster.EmailService/List')
	const readPhones = may('/roster.PhoneService/List')
	const emails = useAccessList(EmailService.method.list, { filters }, readEmails)
	const phones = useAccessList(PhoneService.method.list, {
		filters, select: { number: true, kind: true, dateCreated: true, dateUpdated: true },
	}, readPhones)
	const add = useCall(EmailService.method.add)
	const erase = useCall(EmailService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [bad, setBad] = useState<ActionFailure | null>(null)
	const [adding, setAdding] = useState(false)
	const [detailsOpen, setDetailsOpen] = useState(false)
	const [selected, setSelected] = useState<Email | null>(null)
	const [inserted, setInserted] = useState<string>()
	const pendingInsertion = useRef<string | undefined>(undefined)
	const viewport = useRef<HTMLDivElement>(null)
	const insertedCard = useRef<HTMLButtonElement>(null)
	const revealed = useRef<string | undefined>(undefined)
	const addButton = useRef<HTMLButtonElement>(null)
	const addressInput = useRef<HTMLInputElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const formId = useId()

	const { queries } = useApp()
	const phoneDialog = useRecordDialog()
	const addPhone = useCall(PhoneService.method.add)
	const updatePhone = useCall(PhoneService.method.update)
	const erasePhone = useCall(PhoneService.method.erase)
	const canAddPhone = readPhones && may('/roster.PhoneService/Add')

	function showPhone(phone?: Phone) {
		const title = phone ? 'Contact details' : 'Add phone'
		const actions = phone && may('/roster.PhoneService/Erase') ? [
			eraseAction('Erase phone', `Erase ${phone.number} from this holder’s contacts?`, async () => {
				await erasePhone.call(ref(phone.id))
				queries.forget(PhoneService.method.list)
			}),
		] : []
		if (phone && !may('/roster.PhoneService/Update')) {
			phoneDialog.show({ title, actions, body: <dl className="sign-in-method-details">
				<dt>Type</dt><dd>Phone</dd><dt>Number</dt><dd>{phone.number}</dd>
				<dt>Kind</dt><dd>{phone.kind || '—'}</dd><dt>Added</dt><dd>{when(phone.dateCreated)}</dd>
			</dl> })
			return
		}
		phoneDialog.show({ title, actions, confirm: phone ? 'Save' : 'Confirm',
			fields: <>{phone && <small className="dim">Phone · Added {when(phone.dateCreated)}</small>}
				<PhoneFields phone={phone} /></>,
			submit: async data => {
				const number = String(data.get('number')).trim()
				const kind = String(data.get('kind') ?? '')
				if (phone) await updatePhone.call({ ref: ref(phone.id), dateUpdated: phone.dateUpdated, number, kind })
				else {
					const added = await addPhone.call({ holder: ref(holder), number, kind })
					setInserted(uuid(added.id))
				}
				queries.forget(PhoneService.method.list)
			},
		})
	}

	const rows = new Map<string, Contact>()
	for (const contact of [...emails.items, ...phones.items]) {
		const id = uuid(contact.id)
		if (!gone.includes(id)) rows.set(id, contact)
	}
	const ready = !emails.pending && !phones.pending
	const showInserted = inserted !== undefined && ready && rows.has(inserted)
	useLayoutEffect(() => {
		const area = viewport.current
		const card = insertedCard.current
		if (!showInserted || revealed.current === inserted || area === null || card === null) return
		revealed.current = inserted
		// Phone cards may follow this address. Keep scrolling inside the contact grid.
		area.scrollTop += card.getBoundingClientRect().top - area.getBoundingClientRect().top
		if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
		const animation = card.animate([
			{ transform: 'translateY(12px)', opacity: 0 },
			{ transform: 'translateY(0)', opacity: 1 },
		], { duration: 240, easing: 'ease-out' })
		return () => animation.cancel()
	}, [inserted, showInserted])

	const retry = emails.onRetry ?? phones.onRetry
	const canAdd = may('/roster.EmailService/Add')
	const saving = add.state === 'pending'
	const removing = erase.state === 'pending'

	return (
		<Section className="holder-contacts card-grid-section" aria-label="Contacts">
			{emails.subscriptions}
			{phones.subscriptions}
			{phoneDialog.dialogs}
			<HolderSectionHeading title="Contacts" actions={<div className="keys-toolbar-actions">
				{canAddPhone && <Button variant="toolbar" type="button" aria-label="Add phone" title="Add phone" aria-haspopup="dialog"
					onClick={() => showPhone()}>
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" aria-hidden="true">
						<path d="M16 6h6m-3-3v6M6 3H3a1 1 0 0 0-1 1c0 10 8 18 18 18a1 1 0 0 0 1-1v-4l-5-2-2 2a17 17 0 0 1-7-7l2-2-2-5Z" />
					</svg>
				</Button>}
				<Button ref={addButton} title="Add email" variant="toolbar" type="button" aria-label="Add email" aria-haspopup="dialog"
					disabled={!canAdd} onClick={() => setAdding(true)}>
					<AddIcon />
				</Button>
			</div>} />
			<CardGrid visibleRows={2.35} label="Contacts" scrollbarOffset={0} count={rows.size} busy={!ready} viewportRef={viewport} status={retry ? <>
				<span>{emails.onRetry ? 'Email addresses' : 'Phone numbers'} unavailable</span>
				<Button type="button" onClick={retry}>Retry</Button>
			</> : !readEmails && !readPhones ? 'Contacts unavailable' : rows.size === 0 && ready ? 'No contacts' : undefined}>
				{[...rows].map(([id, contact]) => {
					const open = () => {
						if ('number' in contact) showPhone(contact)
						else { setSelected(contact); setDetailsOpen(true) }
					}
					if ('number' in contact) {
						const kind = contact.kind || 'Phone'
						return <GridCard key={id} ref={id === inserted ? insertedCard : null} title={contact.number} subtitle={kind}
							label={contact.number + ' ' + kind} onOpen={open} />
					}
					const separator = contact.address.lastIndexOf('@')
					return <GridCard key={id} ref={id === inserted ? insertedCard : null} label={contact.address}
						title={separator < 0 ? contact.address : contact.address.slice(0, separator)}
						subtitle={separator < 0 ? undefined : contact.address.slice(separator)}
						verified={contact.dateVerified === undefined ? undefined : 'Verified'} onOpen={open} />
				})}
			</CardGrid>
			<Dialog open={adding} onClose={() => setAdding(false)} frame={false} initialFocus={addressInput}
				aria-label="Add email" dismissible={!saving} onClosed={() => {
					setBad(null)
					setInserted(pendingInsertion.current)
					pendingInsertion.current = undefined
				}}>
				<Card title="Add email" close={() => setAdding(false)} closeLabel="Close" closeDisabled={saving} footer={
					<CardActions>
						<Button type="button" disabled={saving} onClick={() => setAdding(false)}>Cancel</Button>
						<Button ref={confirm} type="submit" form={formId} disabled={!canAdd} loading={saving}>Confirm</Button>
					</CardActions>
				}>
					<Form id={formId} onSubmit={(event) => {
						event.preventDefault()
						if (saving || !canAdd) return
						const address = addressInput.current?.value.trim()
						if (!address) return
						setBad(null)
						void add.call({ holder: ref(holder), address }).then((email) => {
							pendingInsertion.current = uuid(email.id)
							setAdding(false)
						}).catch((error: unknown) => setBad(actionFailure(confirm.current, error)))
					}}>
						<FormField label="Email address" htmlFor={`${formId}-address`} required>
							<input id={`${formId}-address`} ref={addressInput} type="email" required readOnly={saving} />
						</FormField>
					</Form>
					<ErrorPopover anchor={bad?.anchor ?? null} message={bad?.text ?? null} onDismiss={() => setBad(null)} />
				</Card>
			</Dialog>
			{selected !== null && <Dialog open={detailsOpen} onClose={() => setDetailsOpen(false)} frame={false}
				aria-label="Contact details" dismissible={!removing} onClosed={() => {
					if (gone.includes(uuid(selected.id))) addButton.current?.focus({ preventScroll: true })
					setSelected(null)
					setBad(null)
				}}>
				<Card title="Contact details" close={() => setDetailsOpen(false)} closeLabel="Close" closeDisabled={removing} footer={
					<CardActions>
						<Button type="button" className="danger modal-erase-action" loading={removing} disabled={!may('/roster.EmailService/Erase')}
							onClick={(event) => {
								const anchor = event.currentTarget
								setBad(null)
								void erase.call(ref(selected.id)).then(() => {
									setGone((was) => [...was, uuid(selected.id)])
									setDetailsOpen(false)
								}).catch((error: unknown) => setBad(actionFailure(anchor, error)))
							}}>Erase</Button>
					</CardActions>
				}>
					<dl className="sign-in-method-details">
						<dt>Type</dt><dd>Email</dd>
						<dt>Address</dt><dd className="mono">{selected.address}</dd>
						<dt>Status</dt><dd>{selected.dateVerified === undefined ? 'Unverified' : 'Verified'}</dd>
						{selected.dateVerified !== undefined && <><dt>Verified on</dt><dd>{when(selected.dateVerified)}</dd></>}
						<dt>Added</dt><dd>{when(selected.dateCreated) || '—'}</dd>
					</dl>
					<ErrorPopover anchor={bad?.anchor ?? null} message={bad?.text ?? null} onDismiss={() => setBad(null)} />
				</Card>
			</Dialog>}
		</Section>
	)
}

/**
 * Profile is what a holder carries about themselves, replaced whole.
 *
 * `Holder.Update` is the narrow write: the profile and the app's own data, and
 * nothing that moves somebody between tenants, renames them into another alias,
 * or changes what they may do. The alias is [Realias], drawn below and granted
 * apart from this. It takes the version this page read, so a form
 * left open while somebody else edited is refused rather than applied to
 * whatever the row became.
 */
function ResolvedProfile({ holder, may }: { holder: Holder; may: (method: string) => boolean }) {
	const { queries } = useApp()
	const method = ProfileProviderService.method.resolve
	const effective = useQuery(method, { holder: ref(holder.id) })
	const version = useRef(holder.dateUpdated)
	useEffect(() => {
		if (version.current?.seconds === holder.dateUpdated?.seconds && version.current?.nanos === holder.dateUpdated?.nanos) return
		version.current = holder.dateUpdated
		queries.forget(method, create(method.input, { holder: ref(holder.id) }))
	}, [queries, method, holder.id, holder.dateUpdated])
	return <Profile holder={holder} may={may} summary effective={effective.data} />
}

function Profile(props: { holder: Holder; may: (method: string) => boolean; summary: boolean; effective?: EffectiveProfile | undefined }): React.ReactNode {
	const update = useCall(HolderService.method.update)
	const formId = useId()
	const [error, setError] = useState<string | null>(null)
	const [saveButton, setSaveButton] = useState<HTMLButtonElement | null>(null)
	const p = props.holder.profile
	const saved = {
		displayName: p?.displayName ?? '',
		department: p?.department ?? '',
		title: p?.title ?? '',
		employeeNo: p?.employeeNo ?? '',
		locale: p?.locale ?? '',
		picture: p?.picture ?? '',
		timeZone: p?.timeZone ?? '',
		...elsewhere(p),
	}
	type Values = typeof saved
	type Field = keyof Values
	const [draft, setDraft] = useState<{ original: Values; values: Values; version: Holder['dateUpdated'] }>()
	const allowed = props.may('/roster.HolderService/Update')
	const busy = update.state === 'pending'
	const values = draft?.values ?? saved
	const change = <F extends Field>(field: F, value: Values[F]) => {
		setDraft((current) => {
			const original = current?.original ?? saved
			const values = { ...(current?.values ?? saved), [field]: value }
			// The lists compare as what they hold, and the rest as text.
			const same = (Object.keys(original) as Field[]).every((key) => JSON.stringify(original[key]) === JSON.stringify(values[key]))
			if (props.summary && same) return undefined
			return { original, values, version: current ? current.version : props.holder.dateUpdated }
		})
		setError(null)
	}
	const input = (field: Exclude<Field, 'accounts' | 'links'>) => props.summary ? {
		value: values[field],
		readOnly: busy || !allowed,
		onChange: (event: React.ChangeEvent<HTMLInputElement>) => change(field, event.currentTarget.value),
	} : { defaultValue: saved[field] }
	const employeeNo = <Input name="employee_no" maxLength={64} {...input('employeeNo')} />
	const localeId = `${formId}-locale`

	const profile = (
		<Section className="profile">
			{props.summary ? (
				<HolderImages key={uuid(props.holder.id)} holder={props.holder} may={props.may} displayPicture={providerPicture(props.effective)}>
					<div className="holder-profile-identity">
						<h4>{props.effective?.values?.displayName || saved.displayName || props.holder.name || '—'}</h4>
						<small>{props.holder.alias}</small>
					</div>
					<HolderJoinDate date={props.holder.dateCreated} />
				</HolderImages>
			) : (
				<>
					<Banner Button={Button} holder={props.holder} may={props.may} whole={props.holder.labels['roster.app'] !== undefined} />
					<h5>profile</h5>
					<Picture Button={Button} holder={props.holder} may={props.may} px={32} />
				</>
			)}
			{props.effective && <>
				<h5>Original Roster profile</h5>
				<p className="note">{allowed
					? 'Changes below update Roster only. The displayed name and portrait above can come from another provider.'
					: 'These saved values are read-only. The displayed name and portrait above can come from another provider.'}</p>
			</>}
			<Form
				id={formId}
				aria-label={props.effective ? 'Original Roster profile' : undefined}
				className="profile"
				columns={props.summary ? 2 : 1}
				onSubmit={(e) => {
					e.preventDefault()
					if (!allowed || busy || (props.summary && draft === undefined)) return
					const f = new FormData(e.currentTarget)
					const s = (k: string) => String(f.get(k) ?? '').trim()

					setError(null)
					void update
						.call({
							ref: { key: { case: 'id', value: props.holder.id } },
							dateUpdated: draft ? draft.version : props.holder.dateUpdated,
							// What this form draws, over what was read: a field it
							// does not draw is sent as it is stored (`#lib/profile.ts`).
							profile: reprofiled(p, {
								displayName: s('display_name'),
								picture: props.summary ? saved.picture : s('picture'),
								department: s('department'),
								title: s('title'),
								employeeNo: s('employee_no'),
								locale: props.summary ? values.locale : s('locale'),
								timeZone: values.timeZone,
								accounts: written(values.accounts),
								links: written(values.links),
							}),
						})
						.then(() => setDraft(undefined))
						.catch((e: unknown) => setError(e instanceof Error ? e.message : 'no'))
				}}
			>
				<Input name="display_name" {...input('displayName')} />
				{/* Bounded as the server bounds them (`server/core/form.go`). */}
				{props.summary && employeeNo}
				<Input name="department" maxLength={256} {...input('department')} />
				<Input name="title" maxLength={256} {...input('title')} />
				{!props.summary && employeeNo}
				{props.summary ? <ProfileRegionFields locale={values.locale} timeZone={values.timeZone} disabled={busy || !allowed}
					onLocale={(v) => change('locale', v)} onTimeZone={(v) => change('timeZone', v)} /> : <>
					<FormField label="locale" htmlFor={localeId} fullWidth>
						<input id={localeId} name="locale" placeholder="e.g. ko-KR" {...input('locale')} />
					</FormField>
					<TimeZone value={values.timeZone} disabled={busy || !allowed} onChange={(v) => change('timeZone', v)} />
				</>}
				{!props.summary && <>
					{allowed ? <>
						<Accounts rows={values.accounts} disabled={busy} onChange={(v) => change('accounts', v)} />
						<Links rows={values.links} disabled={busy} onChange={(v) => change('links', v)} />
					</> : <Elsewhere accounts={saved.accounts} links={saved.links} />}
					{values.accounts.length > 0 && <p className="note profile-accounts-note">
						accounts elsewhere are what this person wrote; roster has not checked them, and they are no way to sign in
					</p>}
					<Input label="picture url" name="picture" {...input('picture')} />
					<Button ref={setSaveButton} type="submit" disabled={busy || !allowed}>save profile</Button>
				</>}
			</Form>
			{props.summary && (
				<div role="group" aria-label="Profile changes" className="holder-profile-actions">
					<Button type="button" disabled={busy || draft === undefined} onClick={() => { setDraft(undefined); setError(null) }}>Cancel</Button>
					<Button ref={setSaveButton} type="submit" form={formId} disabled={busy || !allowed || draft === undefined}>Save</Button>
				</div>
			)}
			<ErrorPopover anchor={saveButton} message={error} onDismiss={() => setError(null)} />
		</Section>
	)
	if (!props.summary) return profile
	return <>
		{profile}
		<HolderProfileTables key={uuid(props.holder.id)} accounts={values.accounts} links={values.links} editable={allowed} busy={busy}
			onAccounts={(v) => change('accounts', v)} onLinks={(v) => change('links', v)} />
	</>
}

function Failed(props: { at: unknown }): React.ReactNode {
	return <p className="bad">{props.at instanceof Error ? props.at.message : 'no'}</p>
}
