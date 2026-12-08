import type { DescMessage, DescMethodUnary, Message, MessageInitShape } from '@bufbuild/protobuf'
import type { GenMessage } from '@bufbuild/protobuf/codegenv2'
import { Code, ConnectError } from '@connectrpc/connect'
import { ActionMenu, Button, Card, CardActions, Checkbox, Dialog, Popover, ScrollArea, SearchChoice, Section, SectionGroup, Skeleton, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableScrollArea, TableSection, useRangeSelection, useRecentChoices } from '@lesomnus/nox'
import { useApp, useCall, useQuery } from '@lesomnus/payday/react'
import { key as rowId, type Row } from '@lesomnus/payday/store'
import { useEffect, useId, useMemo, useRef, useState, useSyncExternalStore, type KeyboardEvent, type ReactNode } from 'react'

import type { Group } from '#gen/app/group_pb.js'
import type { GroupMembership, TeamMembership } from '#gen/app/membership_pb.js'
import { GroupMembershipService, TeamMembershipService } from '#gen/app/membership_svc_pb.js'
import type { Binding, Role } from '#gen/app/role_pb.js'
import { BindingService, RoleService } from '#gen/app/role_svc_pb.js'
import type { Site } from '#gen/app/site_pb.js'
import type { Team } from '#gen/app/team_pb.js'
import { TeamService } from '#gen/app/team_svc_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { HolderService } from '#gen/roster/payday/holder_svc_pb.js'
import { covers } from '#lib/covers.js'
import { ListPage, useListPages } from '#lib/list-pages.js'
import { ErrorPopover, Form, SearchDialogChoices } from '#lib/presentation.js'

import { ref, said, uuid, type May } from './parts.js'

const nameFields = { name: true, alias: true }
const groupFields = { ...nameFields, app: nameFields }
const bindingFields = { role: { ...nameFields, methods: true, app: nameFields }, site: nameFields, app: nameFields }
const teamFields = { ...nameFields, site: nameFields }

const sectionHelp = {
	Identities: 'Email addresses registered for this holder and their verification status.',
	'Direct roles': 'Roles granted directly to this holder in the selected app or Roster, with the scope of each grant.',
	'May call': 'RPC methods this holder can call in the selected app or Roster, based on their effective permissions.',
}

export function HolderSectionHeading({ title }: { title: keyof typeof sectionHelp }): ReactNode {
	return <div className="holder-section-heading">
		<h5>{title}</h5>
		<Popover content={<span className="holder-section-help">{sectionHelp[title]}</span>}>
			<span className="holder-section-info" role="img" aria-label={`About ${title}`}>
				<svg viewBox="0 0 16 16" width="13" height="13" fill="none" stroke="currentColor" strokeWidth="1.25" aria-hidden="true">
					<circle cx="8" cy="8" r="6" /><path d="M8 7.5v3.5m0-6v.2" strokeLinecap="round" />
				</svg>
			</span>
		</Popover>
	</div>
}

type AccessRow = {
	app: Holder | undefined
	groups: (GroupMembership & { managesGroup: boolean })[]
	direct: Binding[]
}

function label(row: { id: Uint8Array; name?: string; alias?: string }): string {
	return row.name || row.alias || uuid(row.id).slice(0, 8)
}

/** Selected edges are stored as separate rows by payday. */
export function useAccessEdges<T extends Message & { id: Uint8Array }>(type: string, refs: readonly (T | undefined)[]) {
	const { store } = useApp()
	const ids = [...new Set(refs.flatMap((value) => value === undefined ? [] : [rowId(value.id)]))].sort().join(',')
	const [subscribe, read] = useMemo(() => {
		const keys = ids === '' ? [] : ids.split(',')
		const subscriptions = keys.map((key) => store.rowKey(type, key))
		let snapshot = new Map<string, Row | undefined>()
		return [
			(change: () => void) => store.subscribe(subscriptions, change),
			() => {
				if (snapshot.size !== keys.length || keys.some((key) => snapshot.get(key) !== store.row(type, key))) {
					snapshot = new Map(keys.map((key) => [key, store.row(type, key)]))
				}
				return snapshot
			},
		] as const
	}, [store, type, ids])
	const rows = useSyncExternalStore(subscribe, read, read)
	return (value: T | undefined): T | undefined => {
		if (value === undefined) return undefined
		const row = rows.get(rowId(value.id))
		return row === undefined ? undefined : store.message<T>(type, row)
	}
}

function useBindingDetails(bindings: Binding[]): Binding[] {
	const role = useAccessEdges<Role>('roster.Role', bindings.map((binding) => binding.role))
	const site = useAccessEdges<Site>('roster.Site', bindings.map((binding) => binding.site))
	const app = useAccessEdges<Holder>('roster.Holder', bindings.map((binding) => binding.app))
	return bindings.map((binding) => ({
		...binding,
		role: role(binding.role),
		site: site(binding.site) ?? binding.site,
		app: app(binding.app) ?? binding.app,
	}))
}

export function useAccessList<I extends DescMessage, Page extends Message & { next: string; items: Message[] }>(
	method: DescMethodUnary<I, GenMessage<Page>>,
	input: MessageInitShape<I>,
	enabled: boolean,
) {
	const { cursors, pages, received, onMore, pending, failure } = useListPages<Page>()
	useEffect(() => {
		if (enabled) onMore?.()
	}, [enabled, onMore])

	const items: Page['items'][number][] = []
	if (enabled) {
		for (const after of cursors) items.push(...(pages.get(after)?.data?.items ?? []))
	}
	return {
		items,
		pending: enabled && (pending || onMore !== undefined),
		unavailable: !enabled || failure !== undefined,
		subscriptions: enabled && cursors.map((after) => (
			<ListPage key={after} method={method} after={after} input={{ ...input, after, size: 100 }} onRead={received} />
		)),
	}
}

export function HolderAccess({ holder, may }: { holder: Uint8Array; may: May }): ReactNode {
	const groups = useAccessList(GroupMembershipService.method.list,
		{ filters: [{ holder: ref(holder) }], select: { group: groupFields, role: {} } },
		may('/roster.GroupMembershipService/List'))
	const direct = useAccessList(BindingService.method.list,
		{ filters: [{ holder: ref(holder) }], select: bindingFields }, may('/roster.BindingService/List'))
	const group = useAccessEdges<Group>('roster.Group', groups.items.map((membership) => membership.group))
	const memberships = groups.items.map((membership) => ({
		...membership,
		group: group(membership.group),
		managesGroup: membership.role !== undefined,
	}))
	const bindings = useBindingDetails(direct.items)
	const groupStatus = { pending: groups.pending, unavailable: groups.unavailable || memberships.some(({ group }) => group === undefined) }
	const directStatus = { pending: direct.pending, unavailable: direct.unavailable || bindings.some(({ role }) => role === undefined) }
	const appDetails = useAccessEdges<Holder>('roster.Holder', [
		...memberships.map(({ group }) => group?.app),
		...bindings.map(({ role }) => role?.app),
	])
	const [selected, setSelected] = useState('roster')
	const tabsId = useId()
	const panelId = `${tabsId}-panel`

	const rows = new Map<string, AccessRow>()
	function rowFor(app: Holder | undefined): AccessRow {
		const key = app === undefined ? 'roster' : uuid(app.id)
		const current = rows.get(key)
		if (current !== undefined) return current
		const row = { app, groups: [], direct: [] }
		rows.set(key, row)
		return row
	}
	const roster = rowFor(undefined)
	for (const membership of memberships) {
		if (membership.group !== undefined) rowFor(appDetails(membership.group.app) ?? membership.group.app).groups.push(membership)
	}
	for (const binding of bindings) {
		if (binding.role !== undefined) rowFor(appDetails(binding.role.app) ?? binding.role.app).direct.push(binding)
	}
	const ordered = [...rows].sort(([, a], [, b]) => {
		if (a.app === undefined) return -1
		if (b.app === undefined) return 1
		return label(a.app).localeCompare(label(b.app))
	})
	const active = rows.get(selected) ?? roster
	const activeKey = active === roster ? 'roster' : selected
	const activeIndex = ordered.findIndex(([key]) => key === activeKey)

	function selectAppWithKey(event: KeyboardEvent<HTMLDivElement>): void {
		if (event.altKey || event.ctrlKey || event.metaKey) return
		const { key, currentTarget } = event
		if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(key)) return

		const rtl = getComputedStyle(currentTarget).direction === 'rtl'
		const step = (key === 'ArrowRight' ? 1 : -1) * (rtl ? -1 : 1)
		const index = key === 'Home' ? 0 : key === 'End' ? ordered.length - 1 : (activeIndex + step + ordered.length) % ordered.length
		const next = ordered[index]
		if (next === undefined) return

		event.preventDefault()
		setSelected(next[0])
		const tab = currentTarget.querySelectorAll<HTMLButtonElement>('[role="tab"]')[index]
		tab?.focus({ preventScroll: true })
		tab?.scrollIntoView({ block: 'nearest', inline: 'nearest' })
	}

	return (
		<SectionGroup role="group" aria-label="Access" className="holder-access">
			{groups.subscriptions}
			{direct.subscriptions}
			<ScrollArea className="holder-access-app-scroll" horizontalScrollbar horizontalScrollbarLabel="Scroll apps" scrollbarOffset={0}>
				<div role="tablist" aria-label="Apps" aria-busy={groups.pending || direct.pending}
					className="holder-access-apps" onKeyDown={selectAppWithKey}>
					{ordered.map(([key, { app }], index) => {
						const name = app === undefined ? 'Roster' : label(app)
						return <Section as="button" key={key} id={`${tabsId}-${index}`} role="tab" className="holder-access-app"
							aria-controls={panelId} aria-selected={key === activeKey} tabIndex={key === activeKey ? 0 : -1}
							onClick={() => setSelected(key)}>
							<span className="holder-access-app-logo" aria-hidden="true">{Array.from(name)[0]?.toLocaleUpperCase()}</span>
							<span className="holder-access-app-label">{name}</span>
						</Section>
					})}
				</div>
			</ScrollArea>
			<div id={panelId} role="tabpanel" tabIndex={0} className="holder-access-panel"
				aria-labelledby={`${tabsId}-${activeIndex}`}>
				<AccessDetails key={activeKey} holder={holder} may={may} row={active}
					groupStatus={groupStatus} directStatus={directStatus} />
			</div>
		</SectionGroup>
	)
}

type ReadStatus = { pending: boolean; unavailable: boolean }

function AccessDetails(props: {
	holder: Uint8Array
	may: May
	row: AccessRow
	groupStatus: ReadStatus
	directStatus: ReadStatus
}): ReactNode {
	const { holder, row, may } = props
	const [activeMethod, setActiveMethod] = useState<string>()

	return (
		<>
			<AccessSources>
				<TableSection className="holder-access-table" aria-label="Groups">
					<h5>Groups</h5>
					<Table aria-label="Groups">
						<TableHeader><TableRow><TableHead>Group</TableHead><TableHead>Role</TableHead><TableHead>Scope</TableHead></TableRow></TableHeader>
						<TableBody>
							{row.groups.length === 0 && <TableRow><TableCell colSpan={3}><AccessEmpty status={props.groupStatus}>No groups</AccessEmpty></TableCell></TableRow>}
							{row.groups.map(({ id, group, managesGroup }) => group !== undefined && <GroupGrants key={uuid(id)}
								group={group} managesGroup={managesGroup} canRead={may('/roster.BindingService/List')} app={row.app} activeMethod={activeMethod} />)}
						</TableBody>
					</Table>
				</TableSection>
				<TableSection className="holder-access-table" aria-label="Direct roles">
					<HolderSectionHeading title="Direct roles" />
					<Table aria-label="Direct roles">
						<TableHeader><TableRow><TableHead>Role</TableHead><TableHead>Scope</TableHead></TableRow></TableHeader>
						<TableBody>
							{row.direct.length === 0 && <TableRow><TableCell colSpan={2}><AccessEmpty status={props.directStatus}>No roles</AccessEmpty></TableCell></TableRow>}
							{row.direct.map((binding) => <TableRow key={uuid(binding.id)} data-rpc-source={rpcSource(activeMethod, binding.role)}>
								<BindingCells binding={binding} app={row.app} />
							</TableRow>)}
						</TableBody>
					</Table>
				</TableSection>
			</AccessSources>
			<Section className="holder-access-rpcs" aria-label="May call">
				<HolderSectionHeading title="May call" />
				<ScrollArea className="holder-access-rpcs-scroll" scrollbarLabel="Scroll RPCs" scrollbarOffset={4}>
					{may('/roster.HolderService/Reaches')
						? <AppMethods holder={holder} app={row.app} onActiveChange={setActiveMethod} />
						: <p className="dim">Permission to view RPCs is required.</p>}
				</ScrollArea>
			</Section>
		</>
	)
}

function AccessSources({ children }: { children: ReactNode }): ReactNode {
	const content = useRef<HTMLDivElement>(null)
	const [overflowing, setOverflowing] = useState(false)
	const [open, setOpen] = useState(false)

	useEffect(() => {
		const sources = content.current
		if (sources === null) return
		const sections = [...sources.querySelectorAll<HTMLElement>(':scope > section')]
		const resize = new ResizeObserver(() => {
			setOverflowing(sections.some((section) => section.scrollHeight > section.clientHeight))
		})
		for (const section of sections) {
			resize.observe(section)
			for (const item of section.children) resize.observe(item)
		}
		return () => resize.disconnect()
	}, [children])

	return (
		<div className="holder-access-sources-frame">
			<SectionGroup className="holder-access-sources" ref={content}>{children}</SectionGroup>
			{overflowing && <Button variant="toolbar" className="holder-access-more" aria-haspopup="dialog"
				aria-label="View all groups and roles" onClick={() => setOpen(true)}>View all</Button>}
			<Dialog open={open} onClose={() => setOpen(false)} frame={false} aria-label="Groups and roles">
				<Card title="Groups and roles" close={() => setOpen(false)} closeLabel="Close">
					<ScrollArea className="holder-access-sources-dialog-scroll" scrollbarLabel="Scroll groups and roles">
						<SectionGroup className="holder-access-sources">{children}</SectionGroup>
					</ScrollArea>
				</Card>
			</Dialog>
		</div>
	)
}

function AccessEmpty({ status, children }: { status: ReadStatus; children: ReactNode }): ReactNode {
	if (status.pending) return <Skeleton width="60%" />
	return <p className="dim">{status.unavailable ? 'Unavailable' : children}</p>
}

function GroupGrants({ group, managesGroup, canRead, app, activeMethod }: {
	group: NonNullable<GroupMembership['group']>
	managesGroup: boolean
	canRead: boolean
	app: Holder | undefined
	activeMethod: string | undefined
}): ReactNode {
	const grants = useAccessList(BindingService.method.list,
		{ filters: [{ group: ref(group.id) }], select: bindingFields }, canRead)
	const items = useBindingDetails(grants.items)
	const groupName = <span className="holder-access-group-name">
		{managesGroup && <span className="holder-access-group-manager" role="img" aria-label="Group manager" title="Group manager" />}
		{label(group)}
	</span>
	return <>
		{grants.subscriptions}
		{items.length === 0 ? <TableRow data-rpc-source={rpcSource(activeMethod, undefined)}>
			<TableCell>{groupName}</TableCell>
			<TableCell colSpan={2}><AccessEmpty status={grants}>No roles</AccessEmpty></TableCell>
		</TableRow> : items.map((binding) => <TableRow key={uuid(binding.id)} data-rpc-source={rpcSource(activeMethod, binding.role)}>
			<TableCell>{groupName}</TableCell>
			<BindingCells binding={binding} app={app} />
		</TableRow>)}
	</>
}

function rpcSource(method: string | undefined, role: Role | undefined): 'match' | 'dim' | undefined {
	if (method === undefined) return undefined
	return role?.methods.some((pattern) => covers(pattern, method)) ? 'match' : 'dim'
}

function bindingScope(binding: Binding, app: Holder | undefined): string {
	if (binding.app !== undefined) return `App resources · ${label(binding.app)}`
	if (binding.site !== undefined) return `Site · ${label(binding.site)}`
	return app === undefined ? 'Tenant-wide' : 'App-wide'
}

function BindingCells({ binding, app }: { binding: Binding; app: Holder | undefined }): ReactNode {
	return <>
		<TableCell>{binding.role === undefined ? 'Role unavailable' : label(binding.role)}</TableCell>
		<TableCell>{bindingScope(binding, app)}</TableCell>
	</>
}

export function HolderTeams({ holder, tenant, may }: { holder: Uint8Array; tenant: Uint8Array; may: May }): ReactNode {
	const teams = useAccessList(TeamMembershipService.method.list, {
		filters: [{ holder: ref(holder) }], select: { team: teamFields, role: nameFields, dateAppointed: true, dateUpdated: true },
	}, may('/roster.TeamMembershipService/List'))
	const role = useAccessEdges<Role>('roster.Role', teams.items.map((membership) => membership.role))
	const team = useAccessEdges<Team>('roster.Team', teams.items.map((membership) => membership.team))
	const memberships = teams.items.map((membership) => ({
		...membership, team: team(membership.team) ?? membership.team, role: role(membership.role) ?? membership.role,
	}))
	const site = useAccessEdges<Site>('roster.Site', memberships.map(({ team }) => team?.site))
	const [adding, setAdding] = useState(false)
	const [selected, setSelected] = useState<Set<string>>(new Set())
	const [action, setAction] = useState<'role' | 'erase' | null>(null)
	const [busy, setBusy] = useState(false)
	const [error, setError] = useState<string | null>(null)
	const confirmErase = useRef<HTMLButtonElement>(null)
	const cancelErase = useRef<HTMLButtonElement>(null)
	const roleSearch = useRef<HTMLInputElement>(null)
	const add = useCall(TeamMembershipService.method.add)
	const changeRole = useChangeTeamRole()
	const erase = useCall(TeamMembershipService.method.erase)
	const pending = add.state === 'pending'
	const canAdd = may('/roster.TeamMembershipService/Add') && may('/roster.TeamService/List')
	const canChange = may('/roster.TeamMembershipService/ChangeRole') && may('/roster.RoleService/List')
	const canErase = may('/roster.TeamMembershipService/Erase')
	const membershipIds = new Set(memberships.flatMap(({ team }) => team === undefined ? [] : [uuid(team.id)]))
	const selection = useRangeSelection({ items: memberships.map(({ id }) => uuid(id)), selected, onSelectionChange: setSelected })
	const checked = memberships.filter(({ id }) => selected.has(uuid(id)))
	const close = () => setAdding(false)
	const closeAction = () => { setAction(null); setError(null) }

	async function changeSelected(role: Role | undefined, remove: boolean) {
		if (busy || (remove ? !canErase : !canChange)) return
		setBusy(true)
		setError(null)
		const completed = new Set<string>()
		const failures: string[] = []
		try {
			for (const membership of checked) {
				try {
					if (remove) await erase.call(ref(membership.id))
					else if (uuid(membership.role?.id) !== uuid(role?.id)) {
						await changeRole(membership, role)
					}
					completed.add(uuid(membership.id))
				} catch (error) {
					failures.push(`${membership.team === undefined ? 'Team' : label(membership.team)}: ${said(error)}`)
				}
			}
			setSelected((current) => new Set([...current].filter((id) => !completed.has(id))))
			if (failures.length > 0) throw new Error(failures.join('\n'))
			closeAction()
		} finally {
			setBusy(false)
		}
	}
	return (
		<TableSection className="holder-teams" aria-label="Teams" fillHeight>
			{teams.subscriptions}
			<header className="holder-teams-toolbar">
				<h5>Teams</h5>
				<div className="keys-toolbar-actions">
					<Button type="button" variant="toolbar" aria-label="Add to team" aria-haspopup="dialog"
						disabled={!canAdd} onClick={() => setAdding(true)}>
						<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5"
							strokeLinecap="round" aria-hidden="true"><path d="M8 3.5v9m-4.5-4.5h9" /></svg>
					</Button>
					<ActionMenu label="Team membership actions" triggerClassName="keys-more" items={[
						{ label: 'Change Role', path: 'M3 11.5 10.5 4l1.5 1.5L4.5 13H3zM9.5 5l1.5 1.5', disabled: !canChange || checked.length === 0, run: () => setAction('role') },
						{ label: 'Erase', path: 'M3 4.5h10m-8.5 0 .7 8.1a1 1 0 0 0 1 .9h3.6a1 1 0 0 0 1-.9l.7-8.1M6 4.5V3h4v1.5M7 7v4m2-4v4', danger: true, disabled: !canErase || checked.length === 0, run: () => setAction('erase') },
					].map(({ path, ...item }) => ({ ...item, icon: <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor"
						strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={path} /></svg> }))} />
				</div>
			</header>
			<TableScrollArea viewportClassName="holder-teams-viewport" horizontalScrollbar={false} scrollbarLabel="Scroll teams">
				<Table {...selection.getContainerProps()} aria-label="Team memberships" aria-busy={teams.pending}>
					<colgroup><col className="key-select-column" /><col /><col /><col /></colgroup>
					<TableHeader>
						<TableRow><TableHead><Checkbox aria-label="Select all team memberships" {...selection.getSelectAllProps()} /></TableHead>
							<TableHead>Team</TableHead><TableHead>Site</TableHead><TableHead>Role</TableHead></TableRow>
					</TableHeader>
					<TableBody>
						{memberships.map(({ id, team, role, dateAppointed }) => (
							<TableRow key={uuid(id)} selected={selected.has(uuid(id))}>
								<TableCell><Checkbox aria-label={`Select ${team === undefined ? uuid(id) : label(team)}`} {...selection.getCheckboxProps(uuid(id))} /></TableCell>
								<TableCell><span className="team-member-name">
									{dateAppointed !== undefined && <span role="img" className="team-member-manager" aria-label="Team manager" title="Team manager" />}
									{team === undefined ? 'Unavailable' : label(team)}
								</span></TableCell>
								<TableCell>{team?.site === undefined ? '—' : label(site(team.site) ?? team.site)}</TableCell>
								<TableCell>{role === undefined ? '—' : label(role)}</TableCell>
							</TableRow>
						))}
						{memberships.length === 0 && <TableRow><TableCell colSpan={4}><AccessEmpty status={teams}>No teams</AccessEmpty></TableCell></TableRow>}
					</TableBody>
				</Table>
			</TableScrollArea>
			<Dialog open={adding} onClose={close} dismissible={!pending} frame={false} className="add-dialog" aria-label="Add to team">
				<AddToTeam tenant={tenant} may={may} membershipIds={membershipIds} pending={pending} close={close}
					submit={(team, role) => add.call({ holder: ref(holder), team: ref(team.id), role: role === undefined ? undefined : ref(role.id) })} />
			</Dialog>
			<Dialog open={action === 'role'} onClose={closeAction} dismissible={!busy} frame={false} initialFocus={roleSearch}
				className="search-choice-dialog" aria-label="Change team role">
				<ChangeTeamRole tenant={tenant} enabled={canChange} busy={busy} search={roleSearch} change={(role) => changeSelected(role, false)} />
			</Dialog>
			<Dialog open={action === 'erase'} onClose={closeAction} dismissible={!busy} frame={false} initialFocus={cancelErase}
				aria-label="Erase team memberships">
				<Card title="Erase team memberships" close={closeAction} closeLabel="Close" closeDisabled={busy} footer={
					<CardActions>
						<Button ref={cancelErase} type="button" onClick={closeAction} disabled={busy}>Cancel</Button>
						<Button ref={confirmErase} type="button" className="danger" loading={busy} disabled={!canErase || checked.length === 0}
							onClick={() => { void changeSelected(undefined, true).catch((error: unknown) => setError(said(error))) }}>Erase</Button>
					</CardActions>
				}>
					<p>Remove the holder from the selected {checked.length === 1 ? 'team' : 'teams'} and end any access granted through {checked.length === 1 ? 'that membership' : 'those memberships'}.</p>
					<ErrorPopover anchor={confirmErase.current} message={error} onDismiss={() => setError(null)} />
				</Card>
			</Dialog>
		</TableSection>
	)
}

export function useChangeTeamRole(): (membership: Pick<TeamMembership, 'id' | 'dateUpdated'>, role: Role | undefined) => Promise<void> {
	const { store } = useApp()
	const { call } = useCall(TeamMembershipService.method.changeRole)
	return async (membership, role) => {
		const updated = await call({ ref: ref(membership.id), role: role === undefined ? undefined : ref(role.id), dateUpdated: membership.dateUpdated })
		if (role !== undefined || updated.role !== undefined) return

		// Clearing the role omits the edge from the reply, so the store's partial merge kept it.
		const cached = store.get<TeamMembership>(updated.$typeName, updated.id)
		if (cached?.role !== undefined && cached.dateUpdated?.seconds === updated.dateUpdated?.seconds
			&& cached.dateUpdated?.nanos === updated.dateUpdated?.nanos) {
			const cleared: TeamMembership = { ...cached, role: undefined }
			store.apply(updated.$typeName, [{ id: updated.id }, { id: updated.id, value: cleared }])
		}
	}
}

export function useDemoteTeamMember(): (membership: Pick<TeamMembership, 'id'>) => Promise<void> {
	const { store } = useApp()
	const { call } = useCall(TeamMembershipService.method.demote)
	return async (membership) => {
		const updated = await call(ref(membership.id))
		if (updated.dateAppointed !== undefined) return

		// A cleared moment is omitted from the reply, so the store's partial merge kept it, as `useChangeTeamRole` says of a role.
		const cached = store.get<TeamMembership>(updated.$typeName, updated.id)
		if (cached?.dateAppointed !== undefined && cached.dateUpdated?.seconds === updated.dateUpdated?.seconds
			&& cached.dateUpdated?.nanos === updated.dateUpdated?.nanos) {
			const cleared: TeamMembership = { ...cached, dateAppointed: undefined }
			store.apply(updated.$typeName, [{ id: updated.id }, { id: updated.id, value: cleared }])
		}
	}
}

export function ChangeTeamRole({ tenant, enabled, busy, search, change }: {
	tenant: Uint8Array; enabled: boolean; busy: boolean; search: React.RefObject<HTMLInputElement | null>
	change: (role: Role | undefined) => Promise<void>
}): ReactNode {
	const roles = useAccessList(RoleService.method.list,
		{ filters: [{ tenant: ref(tenant) }], select: { ...nameFields, app: {} } }, enabled)
	const options = roles.items.filter((role) => role.app === undefined)
		.map((role) => ({ ...teamRoleOption(role), role }))
	const choices = [...options, { value: '', label: 'No role', searchText: 'No role clear role', role: undefined }]
	const { recent, remember } = useRecentChoices(`roster.add-to-team.${uuid(tenant)}.roles`)
	const [query, setQuery] = useState('')
	const terms = query.normalize('NFKC').trim().toLowerCase().split(/\s+/).filter(Boolean)
	const byValue = new Map(choices.map((choice) => [choice.value, choice]))
	const results = terms.length === 0
		? [...recent, ''].map((value) => byValue.get(value)).filter((choice) => choice !== undefined)
		: choices.filter(({ searchText }) => terms.every((term) => searchText.normalize('NFKC').toLowerCase().includes(term)))
	const unavailable = roles.unavailable ? 'Could not load roles' : undefined
	return <>
		{roles.subscriptions}
		<SearchDialogChoices label="Role" placeholder="Search roles"
			search={search} query={query} onQueryChange={setQuery}
			choices={results} recent={terms.length === 0 && results.length > 1} busy={busy} disabled={!enabled}
			loading={roles.pending} unavailable={unavailable}
			onChoose={async ({ role, value }) => {
				await change(role)
				if (value !== '') remember(value)
			}} />
	</>
}

function teamRoleOption(role: Role) {
	return { value: uuid(role.id), label: label(role), searchText: `${label(role)} ${role.alias}` }
}

function AddToTeam({ tenant, may, membershipIds, pending, close, submit }: {
	tenant: Uint8Array; may: May; membershipIds: ReadonlySet<string>; pending: boolean
	close: () => void
	submit: (team: Team, role: Role | undefined) => Promise<unknown>
}): ReactNode {
	const teams = useAccessList(TeamService.method.list,
		{ filters: [{ tenant: ref(tenant) }], select: teamFields }, may('/roster.TeamService/List'))
	const canReadRoles = may('/roster.RoleService/List')
	const roles = useAccessList(RoleService.method.list,
		{ filters: [{ tenant: ref(tenant) }], select: { ...nameFields, app: {} } }, canReadRoles)
	const site = useAccessEdges<Site>('roster.Site', teams.items.map((team) => team.site))
	const available = teams.items.filter((team) => !membershipIds.has(uuid(team.id)))
	const rosterRoles = roles.items.filter((role) => role.app === undefined)
	const [teamId, setTeamId] = useState('')
	const [roleId, setRoleId] = useState('')
	const [error, setError] = useState<string | null>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const formId = useId()
	const team = available.find((team) => uuid(team.id) === teamId)
	const role = rosterRoles.find((role) => uuid(role.id) === roleId)
	const canSubmit = team !== undefined && (roleId === '' || role !== undefined) && may('/roster.TeamMembershipService/Add')
	const history = `roster.add-to-team.${uuid(tenant)}`
	const teamOptions = available.map((team) => {
		const place = site(team.site) ?? team.site
		const name = place === undefined ? label(team) : `${label(team)} · ${label(place)}`
		return { value: uuid(team.id), label: name, searchText: `${name} ${team.alias} ${place?.alias ?? ''}` }
	})
	const roleOptions = rosterRoles.map(teamRoleOption)

	return (
		<Card title="Add to team" close={close} closeLabel="Close" closeDisabled={pending} footer={
			<CardActions>
				<Button type="button" onClick={close} disabled={pending}>Cancel</Button>
				<Button ref={confirm} type="submit" form={formId} loading={pending} disabled={!canSubmit}>Confirm</Button>
			</CardActions>
		}>
			{teams.subscriptions}
			{roles.subscriptions}
			<Form id={formId} onSubmit={(event) => {
				event.preventDefault()
				if (!canSubmit || pending) return
				setError(null)
				void submit(team, role)
					.then(close)
					.catch((error: unknown) => setError(said(error)))
			}}>
				<SearchChoice label="Team" placeholder="Select a team" value={teamId} options={teamOptions} historyKey={`${history}.teams`}
					required disabled={pending} loading={teams.pending} unavailable={teams.unavailable}
					onChange={(value) => { setTeamId(value); setError(null) }} />
				{canReadRoles && <SearchChoice label="Role" placeholder="No role" value={roleId} options={roleOptions} historyKey={`${history}.roles`}
					disabled={pending} loading={roles.pending} unavailable={roles.unavailable}
					onChange={(value) => { setRoleId(value); setError(null) }}
					onClear={() => { setRoleId(''); setError(null) }} />}
			</Form>
			<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
		</Card>
	)
}

function AppMethods({ holder, app, onActiveChange }: {
	holder: Uint8Array
	app: Holder | undefined
	onActiveChange: (method: string | undefined) => void
}): ReactNode {
	const [hovered, setHovered] = useState<string>()
	const [focused, setFocused] = useState<string>()
	const result = useQuery(HolderService.method.reaches, {
		ref: ref(holder), at: app === undefined ? { case: 'roster', value: true } : { case: 'app', value: ref(app.id) },
	})
	const methods = result.state === 'ok' ? result.data?.methods ?? [] : []
	const active = hovered ?? focused
	const shown = active !== undefined && methods.includes(active) ? active : undefined
	useEffect(() => onActiveChange(shown), [shown, onActiveChange])
	if (result.state === 'pending') return <div aria-busy="true"><Skeleton width="80%" /></div>
	if (result.state === 'error') return <p className="dim">{ConnectError.from(result.error).code === Code.PermissionDenied
		? 'Permission to view RPCs is required.' : 'Could not load RPCs.'}</p>
	if (methods.length === 0) return <p className="dim">No RPC access</p>
	return <ul className="holder-access-methods">
		{methods.map((method) => <li key={method} tabIndex={0} data-active={shown === method || undefined}
			onPointerEnter={(event) => { if (event.pointerType !== 'touch') setHovered(method) }}
			onPointerLeave={() => setHovered(undefined)} onFocus={() => setFocused(method)} onBlur={() => setFocused(undefined)}>
			<code>{method}</code>
		</li>)}
	</ul>
}
