import { tenantConsole } from './runtime.js'
import { AddIcon } from '@lesomnus/nox/icons/semantic'
import { column, operatorColumns } from '#lib/list-columns.js'
import { HolderAvatar } from '#lib/holder-avatar.js'
import { ListTime } from '#lib/list-time.js'
import { ActionMenu, Button, Card, CardActions, Dialog, ScrollArea, Skeleton } from '@lesomnus/nox'
import { useApp, useQuery } from '@lesomnus/payday/react'
import { useCallback, useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'

import type { Email } from '#gen/app/email_pb.js'
import { EmailService, type EmailListResponse } from '#gen/app/email_svc_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { HolderService, type HolderListResponse } from '#gen/roster/payday/holder_svc_pb.js'
import { AliasNameLink, AliasTable, useTableSelection } from '#lib/alias-table.js'
import type { Writes } from '#lib/client.js'
import { Failed } from '#lib/console.js'
import { ListPage, useListPages } from '#lib/list-pages.js'
import { HolderRecords, Sessions } from './records.js'
import type { Role } from '#gen/app/role_pb.js'
import { BindingService } from '#gen/app/role_svc_pb.js'
import { useAccessEdges, useAccessList } from '#lib/tenant/holder-access.js'
import { credentialLabels, HolderDetailSkeleton, HolderStatus, NewHolder, Person, useChangeHolderStanding } from '#lib/tenant/holders.js'
import { by, ref, uuid } from '#lib/tenant/parts.js'
import { adminPath, adminRowLink, goAdmin, type AdminDestination } from './routes.js'

export interface HolderListControls {
	filter: string
	actionTarget: HTMLElement | null
}

type TenantScope = {
	tenant: Uint8Array
	alias: string | null
	writes: Writes
	may: (method: string) => boolean
}

type HolderEmail = readonly Email[] | 'unavailable'
type EmailBatch = ReadonlyMap<string, readonly Email[]> | 'unavailable'

/** An Email.List request can carry up to 32 holder filters. */
const holderPageSize = 20

function HolderEmails(props: {
	batch: string
	holders: readonly Holder[]
	onRead: (batch: string, result: EmailBatch) => void
}): React.ReactNode {
	const { batch, onRead } = props
	const { cursors, pages, received, pending, failure, onMore } = useListPages<EmailListResponse>()
	const filters = props.holders.map(({ id }) => ({ holder: ref(id) }))

	useEffect(() => {
		if (onMore !== undefined) {
			onMore()
			return
		}
		if (pending) return
		if (failure !== undefined) {
			onRead(batch, 'unavailable')
			return
		}

		const addresses = new Map<string, Email[]>()
		for (const after of cursors) {
			for (const email of pages.get(after)?.data?.items ?? []) {
				if (email.holder === undefined) continue
				const id = uuid(email.holder.id)
				const list = addresses.get(id) ?? []
				list.push(email)
				addresses.set(id, list)
			}
		}
		onRead(batch, addresses)
	}, [batch, cursors, pages, pending, failure, onMore, onRead])

	return cursors.map((after) => <ListPage key={after} after={after}
		method={EmailService.method.list} input={{ filters, size: 100, after }} onRead={received} />)
}

function EmailAddress({ result }: { result: HolderEmail | undefined }): React.ReactNode {
	if (result === undefined) return <Skeleton width="65%" />
	if (result === 'unavailable') return <span className="holder-email-value dim">Unavailable</span>

	const addresses = result
	const first = addresses.find((email) => email.dateVerified !== undefined) ?? addresses[0]
	if (first === undefined) return <span className="holder-email-value">—</span>

	return (
		<>
			<span className="holder-email-value" title={first.dateVerified === undefined ? 'Unverified email address' : 'Verified email address'}>{first.address}</span>
			{addresses.length > 1 && (
				<span className="holder-email-value dim" title={`${addresses.length - 1} more email addresses in holder details`}> +{addresses.length - 1}</span>
			)}
		</>
	)
}

function OperatorCredentials({ holder }: { holder: Holder }) {
	const { data, state } = useQuery(HolderService.method.signsIn, { ref: ref(holder.id) })
	if (!data) return state === 'error' ? 'Unavailable' : <Skeleton width="60%" />
	const methods = new Set(data.credentials.map(c => credentialLabels[c.kind] ?? c.kind))
	for (const identity of data.identities) methods.add(identity.provider)
	if (data.keys.some(key => !key.dateRevoked && (!key.dateExpired || Number(key.dateExpired.seconds) * 1000 > Date.now()))) methods.add('API key')
	const text = [...methods].join(', ')
	return <span className="holder-email-value" title={text}>{text || '—'}</span>
}

function OperatorGrants({ holder }: { holder: Holder }) {
	const grants = useAccessList(BindingService.method.list, {
		filters: [{ holder: ref(holder.id) }], select: { role: { name: true, alias: true } },
	}, true)
	const role = useAccessEdges<Role>('roster.Role', grants.items.map(binding => binding.role))
	const names = new Set(grants.items.map(binding => {
		const value = role(binding.role) ?? binding.role
		return value?.name || value?.alias || (value && uuid(value.id))
	}))
	const text = [...names].join(', ')
	return <>{grants.subscriptions}{grants.unavailable ? 'Unavailable' : grants.pending ? <Skeleton width="60%" />
		: <span className="holder-email-value" title={text}>{text || '—'}</span>}</>
}

function HolderListActions(props: Pick<TenantScope, 'may'> & {
	operator: boolean
	selected: readonly Holder[]
	destination: (alias: string) => AdminDestination
	onAdd: () => void
}): React.ReactNode {
	const addLabel = props.operator ? 'Add operator' : 'Add holder'
	const change = useChangeHolderStanding()
	const [menuOpen, setMenuOpen] = useState(false)
	const single = props.selected.length === 1 ? props.selected[0] : undefined
	const active = props.selected.filter((holder) => holder.dateDisabled === undefined)
	const suspended = props.selected.filter((holder) => holder.dateDisabled !== undefined)

	async function changeStanding(holders: readonly Holder[], suspend: boolean): Promise<void> {
		const target = holders.length === 1 ? holders[0]?.alias : `${holders.length} holders`
		if (suspend && !window.confirm(`Suspend ${target}? This blocks sign-in.`)) return

		const failures: string[] = []
		for (const holder of holders) {
			try {
				await change(holder, suspend)
			} catch (error) {
				failures.push(`${holder.alias}: ${error instanceof Error ? error.message : 'Request failed.'}`)
			}
		}
		if (failures.length > 0) {
			const more = failures.length > 1 ? ` (${failures.length} failed)` : ''
			throw new Error(`${failures[0]}${more}`)
		}
	}

	return (
		<>
			<Button type="button" variant="toolbar" className="console-topbar-add" aria-label={addLabel} aria-haspopup="dialog" title={addLabel}
				disabled={!props.may('/roster.HolderService/Add')} onClick={props.onAdd}>
				<AddIcon />
			</Button>
			<div className="console-topbar-menu" onKeyDown={(event) => {
				// Focus stays on the trigger when every action is disabled.
				if (event.key === 'Escape' && menuOpen) {
					event.preventDefault()
					setMenuOpen(false)
				}
			}}>
				<ActionMenu label={props.operator ? 'Operator actions' : 'Holder actions'} triggerClassName="console-topbar-more" awaitAction
					open={menuOpen} onOpenChange={setMenuOpen} items={[
						{
							label: 'Open details',
							disabled: single === undefined || !props.may('/roster.HolderService/List'),
							run: () => { if (single !== undefined) goAdmin(props.destination(single.alias)) },
						},
						{
							label: 'Suspend', danger: true,
							disabled: active.length === 0 || !props.may('/roster.HolderService/Disable'),
							run: () => changeStanding(active, true),
						},
						{
							label: 'Reinstate',
							disabled: suspended.length === 0 || !props.may('/roster.HolderService/Enable'),
							run: () => changeStanding(suspended, false),
						},
					]} />
			</div>
		</>
	)
}

export function HolderList(props: TenantScope & HolderListControls): React.ReactNode {
	const { store } = useApp()
	const list = useListPages<HolderListResponse>()
	const selection = useTableSelection()
	const [adding, setAdding] = useState(false)
	const nameInput = useRef<HTMLInputElement>(null)
	const addDialog = useRef<HTMLDialogElement>(null)
	// Keep the visible order through the closing motion, even if List refreshes before Add returns.
	const [dialogRows, setDialogRows] = useState<Holder[]>()
	const pendingInsertion = useRef<Holder | undefined>(undefined)
	const closeAdd = () => setAdding(false)
	const [made, setMade] = useState<Holder[]>([])
	const inserted = made.at(-1)
	const [emails, setEmails] = useState(() => new Map<string, HolderEmail>())
	const receivedEmails = useCallback((batch: string, result: EmailBatch) => {
		// Page boundaries change on prepend. Keep resolved cells, including empty
		// ones, until the replacement batch has finished reading all its pages.
		setEmails(current => {
			const next = new Map(current)
			for (const id of batch.split(',')) next.set(id, result === 'unavailable' ? result : result.get(id) ?? [])
			return next
		})
	}, [])
	function insert(holder: Holder) {
		setMade(current => [...current, holder])
		// NewHolder only creates the holder. No address is attached yet.
		setEmails(current => new Map(current).set(uuid(holder.id), []))
	}
	const input = (after: string) => ({ ...by(props.tenant), size: holderPageSize, after, reverse: true })
	const mayReadEmail = props.may('/roster.EmailService/List')
	const rows = new Map<string, Holder>()
	const emailBatches: { key: string; holders: Holder[] }[] = []
	for (const cursor of list.cursors) {
		const holders = list.pages.get(cursor)?.data?.items ?? []
		for (const holder of holders) rows.set(uuid(holder.id), holder)
		if (mayReadEmail && holders.length > 0) {
			const ids = holders.map(({ id }) => uuid(id))
			const key = ids.join(',')
			emailBatches.push({ key, holders })
		}
	}
	let addedBeforeRefresh = false
	for (const holder of made) {
		const id = uuid(holder.id)
		if (rows.has(id)) continue
		rows.set(id, store.get<Holder>(holder.$typeName, holder.id) ?? holder)
		addedBeforeRefresh = true
	}

	const needle = props.filter.trim().toLowerCase()
	const matches = [...rows.entries()].filter(([, row]) => `${row.alias} ${row.name}`.toLowerCase().includes(needle))
	if (addedBeforeRefresh) {
		// Match the server's date_created and ID order while Add is ahead of List.
		matches.sort(([aId, a], [bId, b]) =>
			Number((b.dateCreated?.seconds ?? 0n) - (a.dateCreated?.seconds ?? 0n)) ||
			(b.dateCreated?.nanos ?? 0) - (a.dateCreated?.nanos ?? 0) ||
			(aId < bId ? 1 : aId > bId ? -1 : 0))
	}
	const items = matches.map(([, row]) => row)
	const selected = items.filter((holder) => selection.selected.has(uuid(holder.id)))
	const operator = props.alias === null
	const fields = operator ? operatorColumns : column
	const addLabel = operator ? 'Add operator' : 'Add holder'
	const destination = (alias: string) => adminPath(operator ? 'operators' : 'holders', props.alias, alias)

	return (
		<>
			{props.actionTarget !== null && createPortal(
				<HolderListActions operator={operator} selected={selected} destination={destination} may={props.may} onAdd={() => { setDialogRows(items); setAdding(true) }} />,
				props.actionTarget,
			)}
			{list.cursors.map((after) => <ListPage key={after} after={after}
				method={HolderService.method.list} input={input(after)} onRead={list.received} />)}
			{emailBatches.map(({ key, holders }) => <HolderEmails key={key} batch={key} holders={holders} onRead={receivedEmails} />)}
			<AliasTable
				noxScroll={operator}
				label={operator ? 'operators' : 'holders'}
				tableLabel={operator ? 'Operator list' : 'Holder list'}
				prepend={inserted && uuid(inserted.id)}
				items={dialogRows ?? items}
				selection={selection}
				columns={[
					{
						...fields.name,
						grow: !mayReadEmail,
						cell: (holder, link) => <AliasNameLink {...link} icon={<HolderAvatar holder={holder} may={props.may} />} name={holder.name} alias={holder.alias} />,
					},
					...(mayReadEmail ? [{
						...fields.email,
						cell: (holder: Holder) => <EmailAddress result={emails.get(uuid(holder.id))} />,
					}] : []),
					...(operator ? [{ ...operatorColumns.status, cell: (holder: Holder) => <HolderStatus holder={holder} /> }] : []),
					...(operator && props.may('/roster.HolderService/SignsIn') ? [{
						...operatorColumns.auth, cell: (holder: Holder) => <OperatorCredentials holder={holder} />,
					}] : []),
					...(operator && props.may('/roster.BindingService/List') ? [{
						...operatorColumns.roles, cell: (holder: Holder) => <OperatorGrants holder={holder} />,
					}] : []),
					{ ...fields.created, cell: (holder) => <ListTime value={holder.dateCreated} /> },
				]}
				link={(holder) => adminRowLink(destination(holder.alias))}
				empty={rows.size === 0 ? 'nobody in it' : 'none of these match'}
				pending={list.pending}
				error={list.failure?.error}
				onRetry={list.retry(HolderService.method.list, input)}
				onMore={list.onMore}
			/>
			<Dialog ref={addDialog} open={adding} onClose={closeAdd} onClosed={() => {
				const holder = pendingInsertion.current
				pendingInsertion.current = undefined
				setDialogRows(undefined)
				if (holder) insert(holder)
			}} initialFocus={nameInput} frame={false} className="add-dialog" aria-label={addLabel}>
				<NewHolder
					tenant={props.tenant}
					may={props.may}
					nameRef={nameInput}
					layout={(form, submit) => (
						<Card title={addLabel} close={closeAdd} closeLabel="Close" footer={
							<CardActions><Button type="submit" {...submit}>Confirm</Button></CardActions>
						}>
							<ScrollArea scrollbarLabel="Scroll holder form">
								{form}
							</ScrollArea>
						</Card>
					)}
					onMade={(holder) => {
						if (addDialog.current?.open) pendingInsertion.current = holder
						else insert(holder)
						closeAdd()
					}}
				/>
			</Dialog>
		</>
	)
}

export function HolderDetails(props: TenantScope & { who: string; listFilter: string }): React.ReactNode {
	const [detailsReady, setDetailsReady] = useState(false)
	const tenant = ref(props.tenant)
	const result = useQuery(HolderService.method.list, {
		filters: [{ ref: { key: { case: 'slug', value: { tenant, alias: props.who } } } }],
		size: 1,
	})
	const { store } = useApp()
	const holders = adminPath(props.alias === null ? 'operators' : 'holders', props.alias)
	const holder = result.data?.items[0]
	const loading = result.state !== 'error' && (holder === undefined ? result.state === 'pending' : !detailsReady)

	return (
		<ScrollArea className="holder-detail-scroll" viewportClassName="holder-detail-viewport"
			contentClassName="holder-detail-content" scrollbarLabel="Scroll holder details" scrollbarOffset={3}>
			{loading && <HolderDetailSkeleton holder={holder} />}
			{result.state === 'error' && <Failed at={result.error} />}
			{result.state === 'ok' && holder === undefined && <p className="none">Holder not found</p>}
			{result.state !== 'error' && holder !== undefined && (
				<Person holder={holder} writes={props.writes} may={props.may} detailTenant={props.tenant} allowPasswordErase={!tenantConsole}
					{...(props.alias === null ? {
						operator: true,
						records: () => props.may('/roster.HolderService/Sessions') && <Sessions holder={holder.id} may={props.may} />,
					} : {
						teamResourceLink: (screen, key) => adminRowLink(adminPath(screen, props.alias, key)),
						records: badge => <HolderRecords tenant={props.tenant} holder={holder.id} alias={props.alias!} may={props.may} badge={badge} />,
					})}
					onDetailsReady={setDetailsReady} onErased={() => {
					store.apply('roster.Holder', [{ key: holder.id }])
					goAdmin(holders, { replace: true, search: props.listFilter })
				}} />)}
		</ScrollArea>
	)
}
