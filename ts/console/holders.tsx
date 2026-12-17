import { ActionMenu, Button, Card, CardActions, Dialog, ScrollArea } from '@lesomnus/nox'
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
import { HolderDetailSkeleton, NewHolder, Person, useChangeHolderStanding } from '#lib/tenant/holders.js'
import { by, ref, uuid, when } from '#lib/tenant/parts.js'
import { adminPath, adminRowLink, goAdmin, type AdminDestination } from './routes.js'

export interface HolderListControls {
	filter: string
	actionTarget: HTMLElement | null
}

type TenantScope = {
	tenant: Uint8Array
	alias: string
	writes: Writes
	may: (method: string) => boolean
}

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

function EmailAddress({ id, result }: { id: string; result: EmailBatch | undefined }): React.ReactNode {
	if (result === undefined) return <span className="dim" aria-label="Loading email addresses">…</span>
	if (result === 'unavailable') return <span className="dim">Unavailable</span>

	const addresses = result.get(id) ?? []
	const first = addresses.find((email) => email.dateVerified !== undefined) ?? addresses[0]
	if (first === undefined) return '—'

	return (
		<>
			<span title={first.dateVerified === undefined ? 'Unverified email address' : 'Verified email address'}>{first.address}</span>
			{addresses.length > 1 && (
				<span className="dim" title={`${addresses.length - 1} more email addresses in holder details`}> +{addresses.length - 1}</span>
			)}
		</>
	)
}

function HolderListActions(props: Pick<TenantScope, 'may'> & {
	selected: readonly Holder[]
	destination: (alias: string) => AdminDestination
	onAdd: () => void
}): React.ReactNode {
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
			<Button type="button" variant="toolbar" className="console-topbar-add" aria-label="Add holder" aria-haspopup="dialog" title="Add holder"
				disabled={!props.may('/roster.HolderService/Add')} onClick={props.onAdd}>
				<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5"
					strokeLinecap="round" aria-hidden="true"><path d="M8 3.5v9m-4.5-4.5h9" /></svg>
			</Button>
			<div className="console-topbar-menu" onKeyDown={(event) => {
				// Focus stays on the trigger when every action is disabled.
				if (event.key === 'Escape' && menuOpen) {
					event.preventDefault()
					setMenuOpen(false)
				}
			}}>
				<ActionMenu label="Holder actions" triggerClassName="console-topbar-more" awaitAction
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
	const pendingInsertion = useRef<string | undefined>(undefined)
	const closeAdd = () => setAdding(false)
	const [made, setMade] = useState<Holder[]>([])
	const [inserted, setInserted] = useState<string>()
	const [emailPages, setEmailPages] = useState(() => new Map<string, EmailBatch>())
	const receivedEmails = useCallback((batch: string, result: EmailBatch) => {
		setEmailPages((current) => current.get(batch) === result ? current : new Map(current).set(batch, result))
	}, [])
	const input = (after: string) => ({ ...by(props.tenant), size: holderPageSize, after, reverse: true })
	const mayReadEmail = props.may('/roster.EmailService/List')
	const rows = new Map<string, Holder>()
	const emailBatches: { key: string; holders: Holder[] }[] = []
	const emailBatchByHolder = new Map<string, string>()
	for (const cursor of list.cursors) {
		const holders = list.pages.get(cursor)?.data?.items ?? []
		for (const holder of holders) rows.set(uuid(holder.id), holder)
		if (mayReadEmail && holders.length > 0) {
			const ids = holders.map(({ id }) => uuid(id))
			const key = ids.join(',')
			emailBatches.push({ key, holders })
			for (const id of ids) emailBatchByHolder.set(id, key)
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
	const destination = (alias: string) => adminPath('holders', props.alias, alias)

	return (
		<>
			{props.actionTarget !== null && createPortal(
				<HolderListActions selected={selected} destination={destination} may={props.may} onAdd={() => setAdding(true)} />,
				props.actionTarget,
			)}
			{list.cursors.map((after) => <ListPage key={after} after={after}
				method={HolderService.method.list} input={input(after)} onRead={list.received} />)}
			{emailBatches.map(({ key, holders }) => <HolderEmails key={key} batch={key} holders={holders} onRead={receivedEmails} />)}
			<AliasTable
				label="holders"
				tableLabel="Holder list"
				tableClassName="named-list-table"
				inserted={inserted}
				items={items}
				selection={selection}
				columns={[
					{
						field: 'name',
						width: 208,
						cell: (holder, link) => <AliasNameLink {...link} name={holder.name} alias={holder.alias} />,
					},
					...(mayReadEmail ? [{
						field: 'email.address',
						width: 320,
						cell: (holder: Holder) => {
							const id = uuid(holder.id)
							const batch = emailBatchByHolder.get(id)
							return batch === undefined ? '—' : <EmailAddress id={id} result={emailPages.get(batch)} />
						},
					}] : []),
					{ field: 'date_created', width: 184, cell: (holder) => <span className="mono">{when(holder.dateCreated) || '—'}</span> },
				]}
				link={(holder) => adminRowLink(destination(holder.alias))}
				empty={rows.size === 0 ? 'nobody in it' : 'none of these match'}
				pending={list.pending}
				error={list.failure?.error}
				onRetry={list.retry(HolderService.method.list, input)}
				onMore={list.onMore}
			/>
			<Dialog ref={addDialog} open={adding} onClose={closeAdd} onClosed={() => {
				const id = pendingInsertion.current
				pendingInsertion.current = undefined
				if (id !== undefined) setInserted(id)
			}} initialFocus={nameInput} frame={false} className="add-dialog" aria-label="Add holder">
				<NewHolder
					tenant={props.tenant}
					may={props.may}
					nameRef={nameInput}
					layout={(form, submit) => (
						<Card title="Add holder" close={closeAdd} closeLabel="Close" footer={
							<CardActions><Button type="submit" {...submit}>Confirm</Button></CardActions>
						}>
							<ScrollArea scrollbarLabel="Scroll holder form">
								{form}
							</ScrollArea>
						</Card>
					)}
					onMade={(holder) => {
						setMade((current) => [...current, holder])
						const id = uuid(holder.id)
						// Wait until the native dialog releases the list before scrolling it.
						if (addDialog.current?.open) pendingInsertion.current = id
						else setInserted(id)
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
	const holders = adminPath('holders', props.alias)
	const holder = result.data?.items[0]
	const loading = result.state !== 'error' && (holder === undefined ? result.state === 'pending' : !detailsReady)

	return (
		<ScrollArea className="holder-detail-scroll" viewportClassName="holder-detail-viewport"
			contentClassName="holder-detail-content" scrollbarLabel="Scroll holder details" scrollbarOffset={3}>
			{loading && <HolderDetailSkeleton holder={holder} />}
			{result.state === 'error' && <Failed at={result.error} />}
			{result.state === 'ok' && holder === undefined && <p className="none">Holder not found</p>}
			{result.state !== 'error' && holder !== undefined && (
				<Person holder={holder} writes={props.writes} may={props.may} detailTenant={props.tenant} allowPasswordErase
					onDetailsReady={setDetailsReady} onErased={() => {
					store.apply('roster.Holder', [{ id: holder.id }])
					goAdmin(holders, { replace: true, search: props.listFilter })
				}} />)}
		</ScrollArea>
	)
}
