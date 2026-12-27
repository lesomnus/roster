import { EraseIcon } from '@lesomnus/nox/icons/semantic'
import { ActionMenu, Button, Card, CardActions, Checkbox, Dialog, Section, SectionHeading, Table as NoxTable, TableBody, TableCell, TableHead, TableHeader, TableRow, TableScrollArea, TableSection, useRangeSelection } from '@lesomnus/nox'
import { SkeletonRows } from '#lib/table-section.js'
import { holderLinkSelect } from '#lib/holder-avatar.js'
import { Choice, ErrorPopover, Form, Input } from '#lib/presentation.js'
/**
 * One customer's access: the roles, and who each is bound to.
 *
 * # A role is a list of methods, and that is the whole model
 *
 * There is no object rule here to draw. A role names methods -- as patterns,
 * `/roster.HolderService/*` -- and a binding hands the role to a person or a
 * group, tenant-wide or in one site. What somebody *effectively* holds is the
 * union over their bindings, their groups' bindings and their teams' roles,
 * which `Holder.Reaches` answers beside the holder (`holders.tsx`) rather than
 * this page adding it up.
 *
 * # Every write here but one is a grant
 *
 * `Role.Add`, `Role.Widen`, `Binding.Add` -- `server/core/escalate.go` refuses
 * each when it hands out a method the operator does not hold, or binds a role
 * somewhere it may not go. `Role.Narrow` takes a method out of a role, which
 * hands nobody anything, and has rules of its own (`server/core/narrow.go`):
 * nobody takes away what they could not have given, and a tenant keeps
 * somebody administering it. This page does not pre-check any of that; it
 * says what the server said.
 *
 * # A role's methods are changed one way at a time
 *
 * Each method of a role is taken out on its own, beside it (`Narrow`), and
 * more are added from the role's menu (`Widen`) -- the two writes the wire
 * has for a role's methods, because the one that could do both (`Patch`) is
 * closed there. Whatever either answers with goes into the store, so the row
 * redraws as the server has it.
 *
 * # Bindings are listed under their role
 *
 * `Binding` is walled through its role's tenant and lists by role, holder,
 * group or site -- not by tenant, because a binding has no tenant of its own.
 * So each role draws its own bindings, which is also how an operator reads
 * them: *who has this*.
 */

import { useId, useRef, useState } from 'react'
import { useCall, useQuery, useRow } from '@lesomnus/payday/react'

import type { Group } from '#gen/app/group_pb.js'
import { GroupService } from '#gen/app/group_svc_pb.js'
import type { Binding } from '#gen/app/role_pb.js'
import { BindingService, RoleService, type BindingListResponse } from '#gen/app/role_svc_pb.js'
import type { Site } from '#gen/app/site_pb.js'
import { SiteService } from '#gen/app/site_svc_pb.js'

import { Alias, PickHolder, by, bytesOf, ref, said, uuid, type May } from './parts.js'
import { Bar, Fill, Menu, Sheet } from '#lib/ui.js'
import { ListPage, useAccessList, useListPages } from '#lib/list-pages.js'
import { SiteAdd } from './sites.js'

export function Roles(props: {
	tenant: { id?: Uint8Array; alias?: string } | undefined
	may: May
}): React.ReactNode {
	const id = props.tenant?.id
	if (id === undefined) return null

	return (
		<Section className="within">
			<h3>{props.tenant?.alias}</h3>
			<RoleList tenant={id} may={props.may} />
		</Section>
	)
}

function SiteName(props: { id: Uint8Array | undefined }): React.ReactNode {
	const v = useRow<Site>('roster.Site', props.id)
	if (props.id === undefined) return <span className="dim">whole tenant</span>

	return <span>{v?.alias ?? uuid(props.id).slice(0, 8)}</span>
}

function GroupName(props: { id: Uint8Array | undefined }): React.ReactNode {
	const v = useRow<Group>('roster.Group', props.id)

	return <span>group {v?.alias ?? uuid(props.id).slice(0, 8)}</span>
}

function RoleList(props: { tenant: Uint8Array; may: May }): React.ReactNode {
	const vs = useQuery(RoleService.method.list, {
		filters: [{ tenant: ref(props.tenant) }],
	})
	const sites = useQuery(SiteService.method.list, { filters: [{ tenant: ref(props.tenant) }] })
	const add = useCall(RoleService.method.add)
	const erase = useCall(RoleService.method.erase)
	const widen = useCall(RoleService.method.widen)
	const narrow = useCall(RoleService.method.narrow)
	const [gone, setGone] = useState<string[]>([])
	const [at, go] = useState<string | null>(null)
	const [bad, setBad] = useState<string | null>(null)
	const [adding, openAdd] = useState(false)
	const [widening, openWiden] = useState<string | null>(null)

	// Over what was read; `RoleService` has no `Search`.
	const [find, setFind] = useState('')

	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <p className="bad">{said(vs.error)}</p>

	const all = (vs.data?.items ?? []).filter((v) => !gone.includes(uuid(v.id)))
	const q = find.trim().toLowerCase()
	const items =
		q === '' ? all : all.filter((v) => `${v.alias} ${v.desc} ${v.methods.join(' ')}`.toLowerCase().includes(q))
	const ss = sites.data?.items ?? []

	return (
		<Section>
			<h4>roles</h4>
			<p className="note">
				A role is a list of method patterns. Bound in a site it reaches that
				site; bound without, the whole tenant. You can only write into a role
				what you hold yourself.
			</p>

			<Bar>
				<Input
					className="find"
					type="search"
					aria-label="filter roles"
					placeholder={`filter these ${all.length}`}
					value={find}
					onChange={(e) => setFind(e.target.value)}
				/>
				<Fill />
				<Button
					variant="solid" className="add"
					disabled={!props.may('/roster.RoleService/Add')}
					onClick={() => openAdd(true)}
				>
					add role
				</Button>
			</Bar>

			{items.length === 0 && (
				<p className="none">
					{all.length === 0 ? 'no roles — nobody here may call anything' : 'none of these match'}
				</p>
			)}
			{items.length > 0 && (
				<NoxTable>
					<TableHeader>
						<TableRow>
							<TableHead>role</TableHead>
							<TableHead>scoped to</TableHead>
							<TableHead>may call</TableHead>
							<TableHead />
						</TableRow>
					</TableHeader>
					<TableBody>
						{items.map((v) => {
							const k = uuid(v.id)

							return (
								<TableRow key={k} className={k === at ? 'at' : ''}>
									{/* What it is called and what it is for: the alias is written
								    into a binding, the note is read. */}
									<TableCell>
										{v.alias}
										<span className="under">{v.desc}</span>
									</TableCell>
									<TableCell>
										<SiteName id={v.site?.id} />
									</TableCell>
									<TableCell className="mono methods">
										{v.methods.length === 0 && <span className="dim">nothing</span>}
										{v.methods.map((m) => (
											<span key={m} className="method">
												{m}
												<Button
													type="button"
													className="link"
													aria-label={`take ${m} out of ${v.alias}`}
													title={`take ${m} out of ${v.alias}`}
													disabled={narrow.state === 'pending' || !props.may('/roster.RoleService/Narrow')}
													onClick={() => {
														setBad(null)
														void narrow
															.call({ ref: ref(v.id), methods: [m] })
															.catch((e: unknown) => setBad(said(e)))
													}}
												>
													×
												</Button>
											</span>
										))}
									</TableCell>
									<TableCell className="acts">
										<Button onClick={() => go(k === at ? null : k)}>
											{k === at ? 'hide' : 'who has it'}
										</Button>
										<Menu
											label={`more for ${v.alias}`}
											items={[
												{
													label: 'add methods',
													disabled: !props.may('/roster.RoleService/Widen'),
													run: () => {
														setBad(null)
														openWiden(k)
													},
												},
												{
													label: 'remove role',
													danger: true,
													disabled: !props.may('/roster.RoleService/Erase'),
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

			<Sheet at={adding} onClose={() => openAdd(false)} title="add a role" bad={bad}>
			<Form
				className="role"
				onSubmit={(e) => {
					e.preventDefault()
					const form = e.currentTarget
					const f = new FormData(form)
					const alias = String(f.get('alias') ?? '').trim()
					const methods = String(f.get('methods') ?? '')
						.split(/[\s,]+/)
						.map((s) => s.trim())
						.filter((s) => s !== '')
					if (alias === '' || methods.length === 0) return
					const site = bytesOf(String(f.get('site') ?? ''))

					setBad(null)
					void add
						.call({
							tenant: ref(props.tenant),
							alias,
							desc: String(f.get('desc') ?? '').trim(),
							methods,
							...(site === undefined ? {} : { site: ref(site) }),
						})
						.then(() => {
							form.reset()
							openAdd(false)
						})
						.catch((e: unknown) => setBad(said(e)))
				}}
			>
				<Input name="alias" label="role alias" required />
				<Choice name="site" defaultValue="">
					<option value="">whole tenant</option>
					{ss.map((s) => (
						<option key={uuid(s.id)} value={uuid(s.id)}>
							in {s.alias}
						</option>
					))}
				</Choice>
				<Input
					name="methods"
					placeholder="/roster.HolderService/List /roster.SiteService/*"
					className="wide"
					required
				/>
				<Input name="desc" label="what it is for" />
				<Button type="submit" disabled={add.state === 'pending' || !props.may('/roster.RoleService/Add')}>
					add role
				</Button>
			</Form>
			</Sheet>

			<Sheet
				at={widening !== null}
				onClose={() => openWiden(null)}
				title={`add methods to ${all.find((v) => uuid(v.id) === widening)?.alias ?? 'the role'}`}
				bad={bad}
			>
				<Form
					className="widen"
					onSubmit={(e) => {
						e.preventDefault()
						const form = e.currentTarget
						const role = all.find((v) => uuid(v.id) === widening)
						const methods = String(new FormData(form).get('methods') ?? '')
							.split(/[\s,]+/)
							.map((s) => s.trim())
							.filter((s) => s !== '')
						if (role === undefined || methods.length === 0) return

						setBad(null)
						void widen
							.call({ ref: ref(role.id), methods })
							.then(() => {
								form.reset()
								openWiden(null)
							})
							.catch((e: unknown) => setBad(said(e)))
					}}
				>
					<Input
						name="methods"
						aria-label="methods to add"
						placeholder="/roster.HolderService/Get /loft.Permission/*"
						className="wide"
						required
					/>
					<Button type="submit" disabled={widen.state === 'pending' || !props.may('/roster.RoleService/Widen')}>
						add methods
					</Button>
				</Form>
			</Sheet>

			{at !== null && (
				<RoleBindings key={at} tenant={props.tenant} role={items.find((v) => uuid(v.id) === at)} may={props.may} />
			)}
		</Section>
	)
}

// Only the open form needs the tenant's choices. Each selector follows its own
// cursor, independently of how many existing bindings the table has loaded.
function BindingChoices({ tenant, may, to }: { tenant: Uint8Array; may: May; to: 'holder' | 'group' }): React.ReactNode {
	const names = { ...by(tenant), select: { alias: true } }
	const groups = useAccessList(GroupService.method.list, names, to === 'group' && may('/roster.GroupService/List'))
	const sites = useAccessList(SiteService.method.list, names, may('/roster.SiteService/List'))

	return <>
		{groups.subscriptions}
		{sites.subscriptions}
		{to === 'holder' ? <PickHolder tenant={tenant} name="who" /> : <>
			<Choice name="who" defaultValue="" required aria-busy={groups.pending}>
				<option value="" disabled>which group</option>
				{groups.items.map((group) => <option key={uuid(group.id)} value={uuid(group.id)}>{group.alias}</option>)}
			</Choice>
			{groups.onRetry && <p role="alert">Could not load all groups. <Button type="button" onClick={groups.onRetry}>Retry groups</Button></p>}
		</>}
		<Choice name="site" defaultValue="" aria-busy={sites.pending}>
			<option value="">whole tenant</option>
			{sites.items.map((site) => <option key={uuid(site.id)} value={uuid(site.id)}>in {site.alias}</option>)}
		</Choice>
		{sites.onRetry && <p role="alert">Could not load all sites. <Button type="button" onClick={sites.onRetry}>Retry sites</Button></p>}
	</>
}

export function RoleBindings(props: {
	tenant: Uint8Array
	role: { id?: Uint8Array; alias?: string } | undefined
	may: May
	heading?: string
	entityCell?: (binding: Binding) => React.ReactNode
}): React.ReactNode {
	const role = props.role?.id ?? new Uint8Array()
	const method = BindingService.method.list
	const list = useListPages<BindingListResponse>()
	const input = (after: string) => ({
		filters: [{ role: ref(role) }],
		after,
		select: props.heading === undefined
			? { holder: { alias: true }, group: { alias: true }, site: { alias: true } }
			: { holder: holderLinkSelect, group: { alias: true, name: true }, site: { alias: true }, app: { alias: true } },
	})
	const add = useCall(BindingService.method.add)
	const erase = useCall(BindingService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [to, setTo] = useState<'holder' | 'group'>('holder')
	const [bad, setBad] = useState<string | null>(null)
	const [binding, openBind] = useState(false)
	const [selected, setSelected] = useState(() => new Set<string>())
	const [confirming, setConfirming] = useState(false)
	const [erasing, setErasing] = useState(false)
	const [eraseError, setEraseError] = useState<string | null>(null)
	const busy = useRef(false)
	const cancelErase = useRef<HTMLButtonElement>(null)
	const confirmErase = useRef<HTMLButtonElement>(null)
	const tableId = useId()

	const subscriptions = list.cursors.map((after) => <ListPage key={after} method={method} after={after} input={input(after)} onRead={list.received} />)
	const items = list.cursors.flatMap((after) => list.pages.get(after)?.data?.items ?? []).filter((v) => !gone.includes(uuid(v.id)))
	const detail = props.heading !== undefined
	const selection = useRangeSelection({ items: detail ? items.map(({ id }) => uuid(id)) : [], selected, onSelectionChange: setSelected })
	const checked = items.filter(({ id }) => selected.has(uuid(id)))
	const canAdd = props.may('/roster.BindingService/Add')
	const canErase = props.may('/roster.BindingService/Erase')
	const retry = list.retry(method, input)

	if (props.role?.id === undefined) return null

	async function grant(data: FormData) {
		const who = bytesOf(String(data.get('who') ?? ''))
		if (who === undefined) throw new Error('Select a holder or group.')
		const site = bytesOf(String(data.get('site') ?? ''))
		await add.call({ role: ref(role), ...(to === 'holder' ? { holder: ref(who) } : { group: ref(who) }),
			...(site === undefined ? {} : { site: ref(site) }) })
	}

	async function eraseBinding(id: Uint8Array) {
		await erase.call(ref(id))
		const key = uuid(id)
		setGone((current) => [...current, key])
		setSelected((current) => new Set([...current].filter((value) => value !== key)))
	}

	function closeErase() {
		if (!busy.current) setConfirming(false)
	}

	async function eraseChecked() {
		if (busy.current || !canErase || checked.length === 0) return
		busy.current = true
		setErasing(true)
		setEraseError(null)
		const failures: string[] = []
		try {
			for (const { id } of checked) {
				try { await eraseBinding(id) }
				catch (error) { failures.push(said(error)) }
			}
			if (failures.length === 0) setConfirming(false)
			else setEraseError(failures.join('\n'))
		} finally {
			busy.current = false
			setErasing(false)
		}
	}

	const rows = items.map((v) => {
		const key = uuid(v.id)
		const entityLabel = `${tableId}-entity-${key}`
		return <TableRow key={key} selected={detail && selected.has(key)}>
			{detail && <TableCell className="table-select-cell">
				<Checkbox {...selection.getCheckboxProps(key)} aria-labelledby={`${tableId}-select ${entityLabel}`} />
			</TableCell>}
			<TableCell id={detail ? entityLabel : undefined}>
				{props.entityCell ? props.entityCell(v) : v.group !== undefined ? <GroupName id={v.group.id} /> : <Alias id={v.holder?.id} />}
			</TableCell>
			<TableCell>{props.heading !== undefined && v.app !== undefined ? <>App · <Alias id={v.app.id} /></> : <SiteName id={v.site?.id} />}</TableCell>
			{!detail && <TableCell className="acts">
				<Menu label="more for this binding" items={[{
					label: 'take the role away', danger: true, disabled: !canErase,
					run: () => {
						setBad(null)
						void eraseBinding(v.id).catch((error: unknown) => setBad(said(error)))
					},
				}]} />
			</TableCell>}
		</TableRow>
	})
	const fields = <>
		<Choice aria-label="Bind to" value={to} onChange={(event) => setTo(event.currentTarget.value === 'group' ? 'group' : 'holder')}>
			<option value="holder">a person</option>
			<option value="group" disabled={!props.may('/roster.GroupService/List')}>a group</option>
		</Choice>
		<BindingChoices tenant={props.tenant} may={props.may} to={to} />
	</>
	if (props.heading !== undefined) {
		let status: React.ReactNode
		if (retry !== undefined) status = <><p className="bad">{said(list.failure?.error)}</p><Button onClick={retry}>Retry</Button></>
		else if (list.onMore !== undefined) status = <Button onClick={list.onMore}>Load more</Button>
		else if (items.length === 0) status = <p className="none">No bindings</p>
		return <TableSection fillHeight aria-label={props.heading}>
			{subscriptions}
			<SectionHeading title={props.heading} titleAs="h5" actions={<>
				<SiteAdd title="Add binding" disabled={!canAdd} submit={grant}>{fields}</SiteAdd>
				<ActionMenu label="Binding actions" triggerClassName="site-directory-button" items={[{
					label: 'Erase', danger: true, disabled: !canErase || checked.length === 0,
					icon: <EraseIcon />,
					run: () => setConfirming(true),
				}]} />
			</>} />
			<span hidden id={`${tableId}-select`}>Select binding for</span>
			<TableScrollArea horizontalScrollbar={false} scrollbarLabel="Scroll bindings">
				<NoxTable {...selection.getContainerProps()} aria-label="Role bindings" aria-busy={list.pending}>
					<colgroup><col className="site-directory-select-column" /><col /><col /></colgroup>
					<TableHeader><TableRow>
						<TableHead className="table-select-cell"><Checkbox aria-label="Select all listed bindings" {...selection.getSelectAllProps()} /></TableHead>
						<TableHead>Entity</TableHead><TableHead>Scope</TableHead>
					</TableRow></TableHeader>
					<TableBody>{rows}{list.pending ? <SkeletonRows columns={2} selectable rows={items.length ? 1 : 6} />
						: status !== undefined && <TableRow><TableCell colSpan={3}>{status}</TableCell></TableRow>}</TableBody>
				</NoxTable>
			</TableScrollArea>
			<Dialog open={confirming} onClose={closeErase} onClosed={() => setEraseError(null)} dismissible={!erasing}
				frame={false} initialFocus={cancelErase} aria-label="Erase bindings">
				<Card title="Erase bindings" close={closeErase} closeLabel="Close" closeDisabled={erasing} footer={<CardActions>
					<Button type="button" ref={cancelErase} onClick={closeErase} disabled={erasing}>Cancel</Button>
					<Button type="button" ref={confirmErase} className="danger" loading={erasing} disabled={!canErase || erasing || checked.length === 0}
						onClick={() => void eraseChecked()}>Erase</Button>
				</CardActions>}>
					<p>The selected entities will lose the access granted through these bindings.</p>
					<ErrorPopover anchor={confirmErase.current} message={eraseError} onDismiss={() => setEraseError(null)} />
				</Card>
			</Dialog>
			{bad !== null && <p className="bad">{bad}</p>}
		</TableSection>
	}
	if (list.pending) return <>{subscriptions}<p className="loading">…</p></>
	if (list.failure !== undefined) return <>{subscriptions}<p className="bad">{said(list.failure.error)}</p></>
	return <Section className="within">
		{subscriptions}
		<h5>{props.role.alias} — who has it</h5>
		<Bar><Fill /><Button variant="solid" className="add" disabled={!canAdd} onClick={() => openBind(true)}>give it to somebody</Button></Bar>
		{items.length === 0 ? <p className="none">nobody — the role exists and hands out nothing yet</p> : <NoxTable><TableBody>{rows}</TableBody></NoxTable>}
		{bad !== null && <p className="bad">{bad}</p>}
		<Sheet at={binding} onClose={() => openBind(false)} title={`give ${props.role.alias ?? 'this role'} to somebody`} bad={bad}>
			<Form onSubmit={(event) => {
				event.preventDefault()
				const form = event.currentTarget
				const data = new FormData(form)
				setBad(null)
				void grant(data).then(() => { form.reset(); openBind(false) }).catch((error: unknown) => setBad(said(error)))
			}}>{fields}<Button type="submit" disabled={add.state === 'pending' || !canAdd}>bind</Button></Form>
		</Sheet>
	</Section>
}
