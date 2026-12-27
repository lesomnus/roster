import { AddIcon, EraseIcon } from '@lesomnus/nox/icons/semantic'
import { SkeletonRows } from '#lib/table-section.js'
import { HolderAvatar } from '#lib/holder-avatar.js'
import { ActionMenu, Button, Card, CardActions, Checkbox, Dialog, ScrollArea, Section, SectionHeading, Skeleton, Table as NoxTable, TableBody, TableCell, TableHead, TableHeader, TableRow, TableScrollArea, TableSection, useRangeSelection, useRecentChoices } from '@lesomnus/nox'
import { Choice, ErrorPopover, Form, Input, SearchDialogChoices, Textarea } from '#lib/presentation.js'
/**
 * A tenant's sites, the teams in them, and who is in each.
 *
 * A site's panel lists the teams and memberships scoped to that site.
 *
 * # What a membership hands out, said on the screen
 *
 * A `TeamMembership` may name a role, so it is a **grant** -- as much as
 * `Binding.Add` is (`server/core/escalate.go`: *a grant is any write that changes
 * what the gate will answer for somebody*). The server refuses one that hands out
 * more than the caller holds; this page's part is to say what the button does,
 * beside the button.
 *
 * # Reads through the store, writes through `useCall`
 *
 * Every list here is narrowed by what it asks for -- a tenant, a site, a team --
 * which is what the filters that grew in P2a are for: on the admin port there is
 * no wall, and a list of *all* sites is every tenant's.
 *
 * @module
 */

import { useCallback, useEffect, useId, useRef, useState, type ReactNode, type RefObject } from 'react'
import type { DescMessage, DescMethodUnary, Message, MessageInitShape } from '@bufbuild/protobuf'
import type { GenMessage } from '@bufbuild/protobuf/codegenv2'
import type { Entry } from '@lesomnus/payday/query'
import { useCall, useQuery, useRow } from '@lesomnus/payday/react'

import { GroupService } from '#gen/app/group_svc_pb.js'
import { SiteMembershipService, TeamMembershipService, type SiteMembershipListResponse } from '#gen/app/membership_svc_pb.js'
import { RoleService } from '#gen/app/role_svc_pb.js'
import { SiteService } from '#gen/app/site_svc_pb.js'
import { TeamService } from '#gen/app/team_svc_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { HolderService } from '#gen/roster/payday/holder_svc_pb.js'

import { Alias, PickHolder, RoleName, TeamManagerMarker, by, bytesOf, ref, said, uuid, when, type May } from './parts.js'
import { Bar, Fill, Menu, Sheet } from '#lib/ui.js'
import { AliasNameLink, type RowLink } from '#lib/alias-table.js'
import { ListPage, useListPages } from '#lib/list-pages.js'

export function Sites(props: {
	tenant: { id?: Uint8Array; alias?: string } | undefined
	may: May
}): React.ReactNode {
	const id = props.tenant?.id
	if (id === undefined) return null

	return (
		<Section className="within">
			<h3>{props.tenant?.alias}</h3>
			<SiteList tenant={id} may={props.may} />
		</Section>
	)
}

function SiteList(props: { tenant: Uint8Array; may: May }): React.ReactNode {
	const vs = useQuery(SiteService.method.list, { filters: [{ tenant: ref(props.tenant) }] })
	const add = useCall(SiteService.method.add)
	const erase = useCall(SiteService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [at, go] = useState<string | null>(null)
	const [bad, setBad] = useState<string | null>(null)
	const [adding, openAdd] = useState(false)

	// Over what was read; `SiteService` has no `Search`.
	const [find, setFind] = useState('')

	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <p className="bad">{said(vs.error)}</p>

	const all = (vs.data?.items ?? []).filter((v) => !gone.includes(uuid(v.id)))
	const q = find.trim().toLowerCase()
	const items = q === '' ? all : all.filter((v) => `${v.alias} ${v.name}`.toLowerCase().includes(q))

	return (
		<Section>
			<h4>sites</h4>
			<p className="note">
				A site is the set a role can be scoped to — a binding made in a site
				reaches that site, one made without reaches the whole tenant. Teams
				with no site are listed on You for their members.
			</p>

			<Bar>
				<Input
					className="find"
					type="search"
					aria-label="filter sites"
					placeholder={`filter these ${all.length}`}
					value={find}
					onChange={(e) => setFind(e.target.value)}
				/>
				<Fill />
				<Button
					variant="solid" className="add"
					disabled={!props.may('/roster.SiteService/Add')}
					onClick={() => openAdd(true)}
				>
					add site
				</Button>
			</Bar>

			{items.length === 0 && (
				<p className="none">
					{all.length === 0 ? 'no sites — every role is tenant-wide' : 'none of these match'}
				</p>
			)}
			{items.length > 0 && (
				<NoxTable>
					<TableBody>
						{items.map((v) => {
							const k = uuid(v.id)

							return (
								<TableRow key={k} className={k === at ? 'at' : ''}>
									<TableCell>
										{v.alias}
										<span className="under">{v.name}</span>
									</TableCell>
									<TableCell className="acts">
										<Button onClick={() => go(k === at ? null : k)}>
											{k === at ? 'hide' : 'open'}
										</Button>
										<Menu
											label={`more for ${v.alias}`}
											items={[
												{
													label: 'remove site',
													danger: true,
													disabled: !props.may('/roster.SiteService/Erase'),
													run: () => {
														setBad(null)
														void erase
															.call(ref(v.id))
															.then(() => setGone((was) => [...was, k]))
															.catch((e: unknown) => setBad(said(e)))
													},
												},
											]}
										/>
									</TableCell>
								</TableRow>
							)
						})}
					</TableBody>
				</NoxTable>
			)}

			{bad !== null && <p className="bad">{bad}</p>}

			<Sheet at={adding} onClose={() => openAdd(false)} title="add a site" bad={bad}>
			<Form
				onSubmit={(e) => {
					e.preventDefault()
					const form = e.currentTarget
					const f = new FormData(form)
					const alias = String(f.get('alias') ?? '').trim()
					if (alias === '') return

					setBad(null)
					void add
						.call({ tenant: ref(props.tenant), alias, name: String(f.get('name') ?? '').trim() })
						.then(() => {
							form.reset()
							openAdd(false)
						})
						.catch((e: unknown) => setBad(said(e)))
				}}
			>
					<Input name="alias" label="site alias" required />
					<Input name="name" />
				<Button type="submit" disabled={add.state === 'pending' || !props.may('/roster.SiteService/Add')}>
					add site
				</Button>
			</Form>
			</Sheet>

			{at !== null && (
				<Site
					tenant={props.tenant}
					site={items.find((v) => uuid(v.id) === at)}
					may={props.may}
				/>
			)}
		</Section>
	)
}

function Site(props: {
	tenant: Uint8Array
	site: { id?: Uint8Array; alias?: string } | undefined
	may: May
}): React.ReactNode {
	const id = props.site?.id
	if (id === undefined) return null

	return (
		<Section className="within">
			<h5>{props.site?.alias}</h5>
			<SiteMembers tenant={props.tenant} site={id} may={props.may} />
			<Teams tenant={props.tenant} site={id} may={props.may} />
		</Section>
	)
}

type SiteSectionProps = { tenant: Uint8Array; site: Uint8Array; may: May }
type SiteRowLink = (id: Uint8Array) => RowLink
export const siteDetailColumns = '7fr 13fr'
export type SiteDirectoryKind = 'Teams' | 'Members' | 'Groups' | 'Roles'

function useSiteDirectory<I extends DescMessage, Page extends Message & { next: string; items: { id: Uint8Array }[] }>(
	method: DescMethodUnary<I, GenMessage<Page>>,
	input: (after: string) => MessageInitShape<I>,
	{ eager = false, enabled = true } = {},
) {
	const list = useListPages<Page>()
	const { onMore } = list
	useEffect(() => { if (eager && enabled) onMore?.() }, [eager, enabled, onMore])
	const items = new Map<string, Page['items'][number]>()
	for (const cursor of list.cursors) {
		for (const item of list.pages.get(cursor)?.data?.items ?? []) items.set(uuid(item.id), item)
	}
	return {
		items: [...items.values()],
		pending: list.pending,
		error: list.failure?.error,
		retry: list.retry(method, input),
		onMore: enabled ? onMore : undefined,
		subscriptions: enabled && list.cursors.map((after) => <ListPage key={after} method={method} after={after} input={input(after)} onRead={list.received} />),
	}
}

export function SiteDirectorySection({ kind, action, children, overlays, onMore }: {
	kind: SiteDirectoryKind
	action: ReactNode
	children: ReactNode
	overlays?: ReactNode
	onMore?: (() => void) | undefined
}): ReactNode {
	const viewport = useRef<HTMLDivElement>(null)
	const end = useRef<HTMLDivElement>(null)
	useEffect(() => {
		if (onMore === undefined || end.current === null) return
		const observer = new IntersectionObserver(([entry]) => {
			if (!entry?.isIntersecting) return
			observer.disconnect()
			onMore()
		}, { root: viewport.current, rootMargin: '0px 0px 80px' })
		observer.observe(end.current)
		return () => observer.disconnect()
	}, [onMore])

	return <TableSection className={`site-directory site-${kind.toLowerCase()}`} aria-label={kind} fillHeight>
		<SectionHeading title={kind} titleAs="h5" actions={<div className="site-directory-actions">{action}</div>} />
		<TableScrollArea className="site-directory-scroll" viewportClassName="site-directory-viewport"
			viewportRef={viewport} horizontalScrollbar={false} scrollbarLabel={`Scroll site ${kind.toLowerCase()}`}>
			{children}
			{onMore !== undefined && <div className="table-section-end" ref={end} aria-hidden="true" />}
		</TableScrollArea>
		{overlays}
	</TableSection>
}

function SiteDirectoryStatus({ pending, error, retry, empty }: {
	pending: boolean; error: unknown; retry: (() => void) | undefined; empty: string
}): ReactNode {
	if (retry !== undefined) return <div className="site-directory-status"><p className="bad">{said(error)}</p><Button type="button" onClick={retry}>Retry</Button></div>
	if (pending) return <div className="site-directory-status" aria-busy="true"><Skeleton width="45%" /></div>
	return <p className="none site-directory-status">{empty}</p>
}

function SiteDirectory<Row extends { id: Uint8Array }>({ kind, list, add, erase, canErase, columns, name, empty }: {
	kind: SiteDirectoryKind
	list: {
		items: readonly Row[]
		pending: boolean
		error: unknown
		retry: (() => void) | undefined
		onMore: (() => void) | undefined
		subscriptions: ReactNode
	}
	add: ReactNode
	erase: (id: Uint8Array) => Promise<unknown>
	canErase: boolean
	columns: readonly { title: string; columnClassName?: string; cell: (row: Row) => ReactNode }[]
	name?: (row: Row) => string
	empty?: string
}): ReactNode {
	const [selected, setSelected] = useState(() => new Set<string>())
	const [erased, setErased] = useState(() => new Set<string>())
	const [confirming, setConfirming] = useState(false)
	const [pending, setPending] = useState(false)
	const [error, setError] = useState<string | null>(null)
	const busy = useRef(false)
	const cancel = useRef<HTMLButtonElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const tableId = useId()
	const plural = kind.toLowerCase()
	const singular = plural.slice(0, -1)
	const membership = kind === 'Members'
	const actionLabel = 'Erase'
	const dialogTitle = membership ? 'Erase site memberships' : `Erase ${plural}`
	const items = list.items.filter(({ id }) => !erased.has(uuid(id)))
	const checked = items.filter(({ id }) => selected.has(uuid(id)))
	const selection = useRangeSelection({ items: items.map(({ id }) => uuid(id)), selected, onSelectionChange: setSelected })

	async function eraseSelected() {
		if (busy.current || !canErase || checked.length === 0) return
		busy.current = true
		setPending(true)
		setError(null)
		const removed = new Set<string>()
		const failures: string[] = []
		try {
			for (const item of checked) {
				try {
					await erase(item.id)
					removed.add(uuid(item.id))
				} catch (failure) {
					const label = name?.(item)
					failures.push(label ? `${label}: ${said(failure)}` : said(failure))
				}
			}
			setErased((current) => new Set([...current, ...removed]))
			setSelected((current) => new Set([...current].filter((id) => !removed.has(id))))
			if (failures.length === 0) setConfirming(false)
			else setError(failures.join('\n'))
		} finally {
			busy.current = false
			setPending(false)
		}
	}

	const close = () => { if (!busy.current) setConfirming(false) }
	return <SiteDirectorySection kind={kind} onMore={list.onMore} overlays={
		<Dialog open={confirming} onClose={close} onClosed={() => setError(null)} initialFocus={cancel}
			dismissible={!pending} frame={false} aria-label={dialogTitle}>
			<Card title={dialogTitle} close={close} closeLabel="Close" closeDisabled={pending} footer={
				<CardActions>
					<Button ref={cancel} type="button" disabled={pending} onClick={close}>Cancel</Button>
					<Button ref={confirm} type="button" className="danger" loading={pending}
						disabled={!canErase || checked.length === 0 || pending} onClick={() => void eraseSelected()}>{actionLabel}</Button>
				</CardActions>
			}>
				<p>{membership ? 'Erase the selected site memberships. Holder accounts will remain in the tenant.'
					: `Erase the selected ${plural} and end access granted through them.`}</p>
				<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
			</Card>
		</Dialog>
	} action={<>
		{add}
		<ActionMenu label={`${singular[0]!.toUpperCase()}${singular.slice(1)} actions`} triggerClassName="site-directory-button" items={[{
			label: actionLabel, danger: true, disabled: !canErase || checked.length === 0,
			icon: membership ? <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5"
				strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
				<path d="M8 7a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5ZM2.5 13v-1A3.5 3.5 0 0 1 6 8.5h2m1.5 3h4" />
			</svg> : <EraseIcon />,
			run: () => { setError(null); setConfirming(true) },
		}]} />
	</>}>
		{list.subscriptions}
		<span hidden id={`${tableId}-select`}>Select</span>
		<NoxTable {...selection.getContainerProps()} aria-label={`Site ${plural}`} aria-busy={list.pending}>
			<colgroup><col className="site-directory-select-column" />{columns.map(({ title, columnClassName }) => <col key={title} className={columnClassName} />)}</colgroup>
			<TableHeader><TableRow>
				<TableHead className="site-directory-select">
					<Checkbox aria-label={`Select all listed ${plural}`} {...selection.getSelectAllProps()} />
				</TableHead>
				{columns.map(({ title, columnClassName }) => <TableHead key={title} className={columnClassName}>{title}</TableHead>)}
			</TableRow></TableHeader>
			<TableBody>{items.map((item) => {
				const id = uuid(item.id)
				const cellId = `${tableId}-${id}`
				const label = name?.(item)
				return <TableRow key={id} selected={selected.has(id)}>
					<TableCell className="site-directory-select">
						<Checkbox {...selection.getCheckboxProps(id)} aria-label={label === undefined ? undefined : `Select ${label}`}
							aria-labelledby={label === undefined ? `${tableId}-select ${cellId}` : undefined} />
					</TableCell>
					{columns.map(({ title, columnClassName, cell }, index) => (
						<TableCell key={title} className={columnClassName} id={index === 0 ? cellId : undefined}>{cell(item)}</TableCell>
					))}
				</TableRow>
			})}
				{list.pending && <SkeletonRows selectable columns={columns.length} classes={columns.map(c => c.columnClassName)}
					rows={items.length ? 1 : membership ? 8 : 2} />}
			</TableBody>
		</NoxTable>
		{!list.pending && (items.length === 0 || list.retry !== undefined) && <SiteDirectoryStatus
			pending={list.pending} error={list.error} retry={list.retry} empty={empty ?? `No ${plural}`} />}
	</SiteDirectorySection>
}

function SiteAddButton({ title, disabled, onClick, className = 'site-directory-button' }: {
	title: string; disabled: boolean; onClick: () => void; className?: string | undefined
}): ReactNode {
	return <Button type="button" variant="toolbar" className={className} aria-label={title} aria-haspopup="dialog"
		disabled={disabled} onClick={onClick}>
		<AddIcon />
	</Button>
}

export function SiteAdd({ title, legacy, disabled, children, submit, triggerClassName }: {
	title: string
	legacy?: { title: string; button: string; confirm: string } | undefined
	disabled: boolean
	children: ReactNode
	triggerClassName?: string
	submit: (data: FormData) => Promise<unknown>
}): ReactNode {
	const [open, setOpen] = useState(false)
	const [pending, setPending] = useState(false)
	const [error, setError] = useState<string | null>(null)
	const busy = useRef(false)
	const confirm = useRef<HTMLButtonElement>(null)
	const first = useRef<HTMLElement>(null)
	const formId = useId()
	const close = () => { if (!busy.current) setOpen(false) }
	const launch = () => { setError(null); setOpen(true) }
	const form = <Form id={formId} className={legacy === undefined ? 'site-add-form' : undefined}
		ref={(node) => { first.current = node?.querySelector('input:not([type="hidden"]), select, textarea, button') ?? null }}
		onSubmit={async (event) => {
			event.preventDefault()
			if (disabled || busy.current) return
			const data = new FormData(event.currentTarget)
			busy.current = true
			setPending(true)
			setError(null)
			try {
				await submit(data)
				setOpen(false)
			} catch (failure) {
				setError(said(failure))
			} finally {
				busy.current = false
				setPending(false)
			}
		}}>
		{children}
		{legacy !== undefined && <Button type="submit" disabled={disabled || pending}>{legacy.confirm}</Button>}
	</Form>

	if (legacy !== undefined) return <>
		<Button variant="solid" className="add" disabled={disabled} onClick={launch}>{legacy.button}</Button>
		<Sheet at={open} onClose={close} title={legacy.title} bad={error}>{form}</Sheet>
	</>

	return <>
		<SiteAddButton title={title} disabled={disabled} onClick={launch} className={triggerClassName} />
		<Dialog open={open} onClose={close} initialFocus={first} dismissible={!pending} frame={false} aria-label={title}
			onClosed={() => setError(null)}>
			<Card title={title} close={close} closeLabel="Close" closeDisabled={pending} footer={
				<CardActions>
					<Button type="button" onClick={close} disabled={pending}>Cancel</Button>
					<Button ref={confirm} type="submit" form={formId} loading={pending} disabled={disabled || pending}>Confirm</Button>
				</CardActions>
			}>
				<ScrollArea scrollbarLabel={`Scroll ${title.toLowerCase()} form`}>{form}</ScrollArea>
				<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
			</Card>
		</Dialog>
	</>
}

function siteNameFields(data: FormData) {
	const alias = String(data.get('alias') ?? '').trim()
	if (alias === '') throw new Error('Enter an alias.')
	return { alias, name: String(data.get('name') ?? '').trim() }
}

type HolderLink = (alias: string) => RowLink

function SiteMemberName({ id, holderLink, may }: { may: May; id: Uint8Array | undefined; holderLink: HolderLink }): ReactNode {
	const holder = useRow<Holder>('roster.Holder', id)
	if (!holder?.alias) return <Alias id={id} />
	return <AliasNameLink {...holderLink(holder.alias)} icon={<HolderAvatar holder={holder} may={may} />} name={holder.name} alias={holder.alias} arrow="up-right" />
}

function SiteMemberProfileField({ id, field }: { id: Uint8Array | undefined; field: 'department' | 'title' }): ReactNode {
	const value = useRow<Holder>('roster.Holder', id)?.profile?.[field]
	return <span className="site-member-profile-value" title={value || undefined}>{value || '—'}</span>
}

export function SiteMembers(props: SiteSectionProps & { holderLink?: HolderLink }): React.ReactNode {
	const { holderLink } = props
	const detail = holderLink !== undefined
	const list = useSiteDirectory(SiteMembershipService.method.list, (after) => ({
		filters: [{ site: ref(props.site) }], select: { holder: { alias: true, name: detail, profile: detail, portrait: detail, labels: detail }, dateCreated: detail }, after,
	}), { eager: !detail })
	const add = useCall(SiteMembershipService.method.add)
	const erase = useCall(SiteMembershipService.method.erase)
	const [adding, setAdding] = useState(false)
	const holderSearch = useRef<HTMLInputElement>(null)
	const [gone, setGone] = useState<string[]>([])
	const [bad, setBad] = useState<string | null>(null)

	const items = list.items.filter((v) => !gone.includes(uuid(v.id)))
	const canAdd = props.may('/roster.SiteMembershipService/Add')
	const saving = add.state === 'pending'
	const action = detail ? <>
		<SiteAddButton title="Add member" disabled={!canAdd} onClick={() => setAdding(true)} />
		<Dialog open={adding} onClose={() => setAdding(false)} dismissible={!saving} initialFocus={holderSearch}
			frame={false} aria-label="Add member">
			<SiteHolderChoices tenant={props.tenant} site={props.site} may={props.may} busy={saving} search={holderSearch}
				submit={async (holder) => {
					await add.call({ holder: ref(holder), site: ref(props.site) })
					setAdding(false)
				}} />
		</Dialog>
	</> : <SiteAdd title="Add member" disabled={!canAdd}
		legacy={{ title: 'put somebody in this site', button: 'add somebody', confirm: 'add to site' }}
		submit={async (data) => {
			const holder = bytesOf(String(data.get('who') ?? ''))
			if (holder === undefined) throw new Error('Select a holder.')
			await add.call({ holder: ref(holder), site: ref(props.site) })
		}}>
		<PickHolder tenant={props.tenant} name="who" />
	</SiteAdd>
	if (holderLink !== undefined) return <SiteDirectory kind="Members" list={list} add={action}
		erase={(id) => erase.call(ref(id))} canErase={props.may('/roster.SiteMembershipService/Erase')}
		columns={[
			{ title: 'name', columnClassName: 'site-member-name-column', cell: (v) => <SiteMemberName id={v.holder?.id} holderLink={holderLink} may={props.may} /> },
			{ title: 'department', columnClassName: 'site-member-profile-column', cell: (v) => <SiteMemberProfileField id={v.holder?.id} field="department" /> },
			{ title: 'title', columnClassName: 'site-member-profile-column', cell: (v) => <SiteMemberProfileField id={v.holder?.id} field="title" /> },
			{ title: 'joined', columnClassName: 'site-member-joined-column', cell: (v) => {
				const date = when(v.dateCreated)
				return date ? <time className="mono site-member-joined" dateTime={date}>{date}</time> : '—'
			} },
		]} />

	const table = items.length === 0 ? <SiteDirectoryStatus pending={list.pending} error={list.error} retry={list.retry} empty="No members" />
		: (
			<NoxTable aria-label="Site members">
				<TableBody>
					{items.map((v) => (
						<TableRow key={uuid(v.id)}>
							<TableCell>
								<Alias id={v.holder?.id} />
							</TableCell>
							<TableCell className="acts">
								<Menu
									label="more for this member"
									items={[
										{
											label: 'take out of site',
											danger: true,
											disabled: !props.may('/roster.SiteMembershipService/Erase'),
											run: () => {
												setBad(null)
												void erase
													.call(ref(v.id))
													.then(() => setGone((was) => [...was, uuid(v.id)]))
													.catch((e: unknown) => setBad(said(e)))
											},
										},
									]}
								/>
							</TableCell>
						</TableRow>
					))}
				</TableBody>
			</NoxTable>
		)
	return <Section><h6>members</h6><Bar><Fill />{action}</Bar>
		{list.subscriptions}
		{table}
		{items.length > 0 && list.retry !== undefined && <SiteDirectoryStatus pending={list.pending} error={list.error} retry={list.retry} empty="" />}
		{bad !== null && <p className="bad site-directory-status">{bad}</p>}
	</Section>
}

export function Teams(props: SiteSectionProps & { teamLink?: SiteRowLink }): React.ReactNode {
	const { teamLink } = props
	const canListMembers = props.may('/roster.TeamMembershipService/List')
	const detail = teamLink !== undefined
	const list = useSiteDirectory(TeamService.method.list, (after) => ({ filters: [{ site: ref(props.site) }], after }), { eager: !detail })
	const add = useCall(TeamService.method.add)
	const erase = useCall(TeamService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [at, go] = useState<string | null>(null)
	const [bad, setBad] = useState<string | null>(null)

	const items = list.items.filter((v) => !gone.includes(uuid(v.id)))
	const selected = items.find((v) => uuid(v.id) === at)
	const action = <SiteAdd title="Add team" disabled={!props.may('/roster.TeamService/Add')}
		legacy={detail ? undefined : { title: 'add a team', button: 'add team', confirm: 'add team' }}
		submit={async (data) => add.call({ tenant: ref(props.tenant), site: ref(props.site), ...siteNameFields(data) })}>
		<Input name="alias" label={detail ? 'Alias' : 'team alias'} required />
		<Input name="name" label={detail ? 'Name' : 'name'} />
	</SiteAdd>
	if (teamLink !== undefined) return <SiteDirectory kind="Teams" list={list} add={action}
		erase={(id) => erase.call(ref(id))} canErase={props.may('/roster.TeamService/Erase')} name={(v) => v.name || v.alias}
		columns={[
			{ title: 'Team', cell: (v) => <AliasNameLink {...teamLink(v.id)} name={v.name} alias={v.alias} arrow="up-right" /> },
		]} />

	const table = items.length === 0 ? <SiteDirectoryStatus pending={list.pending} error={list.error} retry={list.retry} empty="No teams" />
		: (
			<NoxTable aria-label="Site teams">
				<TableBody>
					{items.map((v) => {
						const k = uuid(v.id)

						return (
							<TableRow key={k} className={k === at ? 'at' : ''}>
								<TableCell>
									{v.alias}
									<span className="under">{v.name}</span>
								</TableCell>
								<TableCell className="acts">
									<Button disabled={!canListMembers} onClick={() => go(k === at ? null : k)}>
										{k === at ? 'hide' : 'members'}
									</Button>
									<Menu
										label={`more for ${v.alias}`}
										items={[
											{
												label: 'remove team',
												danger: true,
												disabled: !props.may('/roster.TeamService/Erase'),
												run: () => {
													setBad(null)
													void erase
														.call(ref(v.id))
														.then(() => setGone((was) => [...was, k]))
														.catch((e: unknown) => setBad(said(e)))
												},
											},
										]}
									/>
								</TableCell>
							</TableRow>
						)
					})}
				</TableBody>
			</NoxTable>
		)
	return <Section><h6>teams</h6><Bar><Fill />{action}</Bar>
		{list.subscriptions}
		{table}
		{items.length > 0 && list.retry !== undefined && <SiteDirectoryStatus pending={list.pending} error={list.error} retry={list.retry} empty="" />}
		{bad !== null && <p className="bad site-directory-status">{bad}</p>}
		{selected !== undefined && canListMembers &&
			<TeamMembers key={uuid(selected.id)} tenant={props.tenant} team={selected} may={props.may} />}
	</Section>
}

function SiteAccessList<I extends DescMessage, Page extends Message & { next: string; items: { id: Uint8Array; name: string; alias: string }[] }>({
	kind, method, input, enabled, action, erase, canErase, link,
}: {
	kind: 'Groups' | 'Roles'
	method: DescMethodUnary<I, GenMessage<Page>>
	input: (after: string) => MessageInitShape<I>
	enabled: boolean
	action: ReactNode
	erase: (id: Uint8Array) => Promise<unknown>
	canErase: boolean
	link: SiteRowLink
}): ReactNode {
	const list = useSiteDirectory(method, input, { enabled })
	return <SiteDirectory kind={kind} list={{ ...list, pending: enabled && list.pending }} add={action}
		erase={erase} canErase={canErase} name={(item) => item.name || item.alias}
		{...(!enabled ? { empty: `You don’t have permission to list ${kind.toLowerCase()}.` } : {})}
		columns={[
			{ title: 'Name', cell: (item) => <AliasNameLink {...link(item.id)} name={item.name} alias={item.alias} arrow="up-right" /> },
		]} />
}

type HolderChoiceResult = Entry<Message & { items: Holder[] }>

function ChoiceQuery<I extends DescMessage, Page extends Message>({ method, input, query, onRead }: {
	method: DescMethodUnary<I, GenMessage<Page>>
	input: MessageInitShape<I>
	query: string
	onRead: (query: string, result: Entry<Page>) => void
}): null {
	const result = useQuery(method, input, { watch: false })
	useEffect(() => onRead(query, result), [onRead, query, result])
	return null
}

function holderChoice(holder: Holder) {
	const value = uuid(holder.id)
	const label = holder.name || holder.profile?.displayName || holder.alias
	return {
		id: holder.id,
		value,
		label,
		searchText: `${label} ${holder.alias} ${holder.profile?.displayName ?? ''} ${value} ${value.replaceAll('-', '')}`,
	}
}

export function useHolderChoices(tenant: Uint8Array, may: May, historyKey: string) {
	const enabled = may('/roster.HolderService/List')
	const remote = enabled && may('/roster.HolderService/Search')
	const holders = useSiteDirectory(HolderService.method.list,
		(after) => ({ ...by(tenant), after, size: 100, select: { name: true, alias: true, profile: true } }),
		{ eager: true, enabled: enabled && !remote })
	const history = useRecentChoices(historyKey)
	const [query, setQuery] = useState('')
	const term = query.trim()
	const [debounced, setDebounced] = useState('')
	const [recent, setRecent] = useState<HolderChoiceResult>()
	const [matches, setMatches] = useState<{ term: string; result: HolderChoiceResult }>()
	const readRecent = useCallback((_query: string, result: HolderChoiceResult) => setRecent(result), [])
	const readMatches = useCallback((term: string, result: HolderChoiceResult) => setMatches({ term, result }), [])
	useEffect(() => {
		if (term === '') { setDebounced(''); return }
		const timer = window.setTimeout(() => setDebounced(term), 250)
		return () => window.clearTimeout(timer)
	}, [term])

	const ids = remote ? history.recent.map(bytesOf).filter((id) => id !== undefined) : []
	const id = bytesOf(term)
	const filter = (id: Uint8Array) => ({ tenant: ref(tenant), ref: ref(id) })
	const select = { name: true, alias: true, profile: true }
	const result = term === matches?.term ? matches.result : undefined
	const options = (remote ? recent?.data?.items ?? [] : holders.items).map(holderChoice)
	const byValue = new Map(options.map((option) => [option.value, option]))
	const terms = term.normalize('NFKC').toLowerCase().split(/\s+/)
	const choices = term === ''
		? history.recent.map((value) => byValue.get(value)).filter((option) => option !== undefined)
		: remote ? (result?.data?.items ?? []).map(holderChoice)
			: options.filter((option) => terms.every((part) => option.searchText.normalize('NFKC').toLowerCase().includes(part)))
	const active = term === '' ? recent : result
	const loading = remote
		? (term !== '' || ids.length > 0) && (active === undefined || active.state === 'pending')
		: enabled && (holders.pending || holders.onMore !== undefined)
	const unavailable = !enabled || (remote ? active?.state === 'error' : holders.retry !== undefined)
	const subscriptions = <>
		{holders.subscriptions}
		{ids.length > 0 && <ChoiceQuery method={HolderService.method.list}
			input={{ filters: ids.map(filter), size: ids.length, select }} query="" onRead={readRecent} />}
		{remote && term !== '' && term === debounced && (id === undefined
			? <ChoiceQuery key={term} method={HolderService.method.search}
				input={{ ...by(tenant), q: term, size: 50 }} query={term} onRead={readMatches} />
			: <ChoiceQuery key={term} method={HolderService.method.list}
				input={{ filters: [filter(id)], size: 1, select }} query={term} onRead={readMatches} />)}
	</>
	return { query, setQuery, history, options, choices, enabled, loading, unavailable, subscriptions }
}

// SiteMembershipService.List accepts at most 32 filters per request.
const siteMemberCheckBatchSize = 32

function SiteHolderChoices({ tenant, site, may, busy, search, submit }: {
	tenant: Uint8Array
	site: Uint8Array
	may: May
	busy: boolean
	search: RefObject<HTMLInputElement | null>
	submit: (holder: Uint8Array) => Promise<void>
}): ReactNode {
	const { query, setQuery, history, choices, enabled, loading, unavailable, subscriptions } = useHolderChoices(tenant, may, `roster.site-holders.${uuid(tenant)}`)
	const canReadMemberships = may('/roster.SiteMembershipService/List')
	const [membershipChecks, setMembershipChecks] = useState(() => new Map<string, Entry<SiteMembershipListResponse>>())
	const readMemberships = useCallback((key: string, result: Entry<SiteMembershipListResponse>) => {
		setMembershipChecks((current) => current.get(key) === result ? current : new Map(current).set(key, result))
	}, [])

	const membershipQueries: ReactNode[] = []
	const checkedChoices: (ReturnType<typeof holderChoice> & { disabled?: boolean })[] = []
	let checkingMemberships = false
	if (canReadMemberships) {
		for (let offset = 0; offset < choices.length; offset += siteMemberCheckBatchSize) {
			const batch = choices.slice(offset, offset + siteMemberCheckBatchSize)
			const key = `${uuid(site)}:${batch.map(({ value }) => value).join(',')}`
			const check = membershipChecks.get(key)
			const pending = check === undefined || check.state === 'pending'
			const members = new Set(check?.data?.items.flatMap(({ holder }) => holder ? [uuid(holder.id)] : []))
			checkingMemberships ||= pending
			for (const choice of batch) checkedChoices.push({ ...choice, disabled: pending || members.has(choice.value) })
			membershipQueries.push(<ChoiceQuery key={key} method={SiteMembershipService.method.list} query={key} onRead={readMemberships}
				input={{ filters: batch.map(({ id }) => ({ holder: ref(id), site: ref(site) })), size: batch.length, select: { holder: {} } }} />)
		}
	}

	return <>
		{subscriptions}
		{membershipQueries}
		<SearchDialogChoices label="Holder" placeholder="Search holders" inputRef={search} history={history}
			options={canReadMemberships ? checkedChoices : choices}
			search={{ query, onQueryChange: setQuery, results: canReadMemberships ? checkedChoices : choices }}
			busy={busy} disabled={!enabled} loading={loading || checkingMemberships} unavailable={unavailable ? 'Could not load holders' : undefined}
			onChoose={({ id }) => submit(id)} />
	</>
}

export function SiteAccessLists({ tenant, site, may, groupLink, roleLink }: SiteSectionProps & {
	groupLink: SiteRowLink
	roleLink: SiteRowLink
}): ReactNode {
	const addGroup = useCall(GroupService.method.add)
	const addRole = useCall(RoleService.method.add)
	const eraseGroup = useCall(GroupService.method.erase)
	const eraseRole = useCall(RoleService.method.erase)
	const filters = [{ site: ref(site) }]
	const scope = { tenant: ref(tenant), site: ref(site) }
	return <>
		<SiteAccessList kind="Groups" method={GroupService.method.list} link={groupLink}
			input={(after) => ({ filters, after })} enabled={may('/roster.GroupService/List')}
			erase={(id) => eraseGroup.call(ref(id))} canErase={may('/roster.GroupService/Erase')}
			action={<SiteAdd title="Add group" disabled={!may('/roster.GroupService/Add')}
				submit={async (data) => addGroup.call({ ...scope, ...siteNameFields(data) })}>
				<Input name="alias" label="Alias" required />
				<Input name="name" label="Name" />
			</SiteAdd>} />
		<SiteAccessList kind="Roles" method={RoleService.method.list} link={roleLink}
			input={(after) => ({ filters, after })} enabled={may('/roster.RoleService/List')}
			erase={(id) => eraseRole.call(ref(id))} canErase={may('/roster.RoleService/Erase')}
			action={<SiteAdd title="Add role" disabled={!may('/roster.RoleService/Add')} submit={async (data) => {
				const methods = String(data.get('methods') ?? '').trim().split(/[\s,]+/).filter(Boolean)
				if (methods.length === 0) throw new Error('Enter at least one RPC method.')
				await addRole.call({ ...scope, ...siteNameFields(data), methods })
			}}>
				<Input name="alias" label="Alias" required />
				<Input name="name" label="Name" />
				<Textarea name="methods" aria-label="Allowed methods" rows={4} required className="site-role-methods" />
			</SiteAdd>} />
	</>
}

export function TeamMembers(props: {
	tenant: Uint8Array
	team: { id: Uint8Array; alias: string }
	may: May
	overview?: { scope: string; manager: boolean }
}): React.ReactNode {
	const team = props.team.id
	const { may, overview } = props
	// Me.methods is a union across teams. On Your teams an appointment opens
	// plain membership changes only on the team that carries it. The site
	// directory still offers role selection to people who can list roles.
	const manage = overview?.manager ?? true
	const canAdd = manage && may('/roster.TeamMembershipService/Add') && may('/roster.HolderService/List')
	const canRemove = manage && may('/roster.TeamMembershipService/Erase')
	const offerRoles = overview === undefined && may('/roster.RoleService/List')
	const [adding, openAdd] = useState(false)
	const list = useSiteDirectory(TeamMembershipService.method.list, (after) => ({
		filters: [{ team: ref(team) }], after,
		select: {
			holder: may('/roster.HolderService/List') ? { alias: true } : {},
			role: may('/roster.RoleService/List') ? { alias: true } : {},
			dateAppointed: true,
		},
	}), { eager: true })
	const roles = useSiteDirectory(RoleService.method.list, (after) => ({
		...by(props.tenant), select: { alias: true }, after,
	}), { enabled: canAdd && adding && offerRoles, eager: true })
	const add = useCall(TeamMembershipService.method.add)
	const erase = useCall(TeamMembershipService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [bad, setBad] = useState<string | null>(null)
	const items = list.items.filter((v) => !gone.includes(uuid(v.id)))
	const label = overview === undefined ? props.team.alias : `${props.team.alias} (${overview.scope})`

	return (
		<Section className="within">
			<h6>{label} — members</h6>
			{canAdd && offerRoles && <p className="note">
				A membership may name a role, and then it is a <strong>grant</strong>. The
				person holds that role in this team's site. The server refuses one that
				hands out more than you hold.
			</p>}
			{canAdd && <Bar>
				<Fill />
				<Button variant="solid" className="add" onClick={() => { setBad(null); openAdd(true) }}>
					add somebody
				</Button>
			</Bar>}
			{list.subscriptions}
			{items.length > 0 && (
				<NoxTable aria-label={`Members of ${label}`} aria-busy={list.pending}>
					<TableBody>
						{items.map((v) => (
							<TableRow key={uuid(v.id)}>
								<TableCell>
									<span className="team-member-name">
										{v.dateAppointed !== undefined && <TeamManagerMarker />}
										<Alias id={v.holder?.id} />
									</span>
								</TableCell>
								<TableCell className="mono">
									<RoleName id={v.role?.id} />
								</TableCell>
								{canRemove && <TableCell className="acts">
									{(overview === undefined || v.dateAppointed === undefined) && <Menu
										label="more for this member"
										items={[
											{
												label: 'take out of team',
												danger: true,
												disabled: erase.state === 'pending',
												run: () => {
													setBad(null)
													void erase
														.call(ref(v.id))
														.then(() => setGone((was) => [...was, uuid(v.id)]))
														.catch((e: unknown) => setBad(said(e)))
												},
											},
										]}
									/>}
								</TableCell>}
							</TableRow>
						))}
					</TableBody>
				</NoxTable>
			)}
			{(items.length === 0 || list.retry !== undefined) &&
				<SiteDirectoryStatus pending={list.pending} error={list.error} retry={list.retry} empty="nobody in this team" />}
			{canAdd && <Sheet at={adding} onClose={() => openAdd(false)}
				title={overview === undefined ? 'put somebody in this team' : `Add somebody to ${label}`} bad={bad}>
				<Form onSubmit={(e) => {
					e.preventDefault()
					const form = e.currentTarget
					const f = new FormData(form)
					const who = bytesOf(String(f.get('who') ?? ''))
					if (who === undefined || add.state === 'pending') return
					const role = offerRoles ? bytesOf(String(f.get('role') ?? '')) : undefined
					setBad(null)
					void add
						.call({ holder: ref(who), team: ref(team), role: role === undefined ? undefined : ref(role) })
						.then(() => {
							form.reset()
							openAdd(false)
						})
						.catch((e: unknown) => setBad(said(e)))
				}}>
					<PickHolder tenant={props.tenant} name="who" />
					{roles.subscriptions}
					{offerRoles && <Choice name="role" defaultValue="">
						<option value="">no role — a member and nothing more</option>
						{roles.items.map((r) => (
							<option key={uuid(r.id)} value={uuid(r.id)}>
								{r.alias}
							</option>
						))}
					</Choice>}
					{roles.retry !== undefined &&
						<SiteDirectoryStatus pending={roles.pending} error={roles.error} retry={roles.retry} empty="" />}
					<Button type="submit" disabled={add.state === 'pending'}>add to team</Button>
				</Form>
			</Sheet>}
			{bad !== null && !adding && <p className="bad" role="alert">{bad}</p>}
		</Section>
	)
}
