import { ActionMenu, Button, Card, CardActions, Dialog, SearchChoice } from '@lesomnus/nox'
import { useCall } from '@lesomnus/payday/react'
import { useRef, useState } from 'react'
import { createPortal } from 'react-dom'

import { TeamMembershipService, type TeamMembershipListResponse } from '#gen/app/membership_svc_pb.js'
import type { Role } from '#gen/app/role_pb.js'
import { RoleService } from '#gen/app/role_svc_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { AliasNameLink, AliasTable, useTableSelection } from '#lib/alias-table.js'
import { ListPage, useListPages } from '#lib/list-pages.js'
import { ErrorPopover } from '#lib/presentation.js'
import { ChangeTeamRole, useAccessEdges, useAccessList, useChangeTeamRole, useDemoteTeamMember } from '#lib/tenant/holder-access.js'
import { by, bytesOf, ref, said, uuid, when, type May } from '#lib/tenant/parts.js'
import { SiteAdd, useHolderChoices } from '#lib/tenant/sites.js'
import { adminPath, adminRowLink } from './routes.js'

type MemberAction = 'role' | 'manager' | 'member' | 'remove'

export function TeamMembers({ tenant, tenantAlias, team, may, actionTarget }: {
	tenant: Uint8Array
	tenantAlias: string
	team: Uint8Array
	may: May
	actionTarget: HTMLElement | null
}): React.ReactNode {
	const service = TeamMembershipService.method
	const list = useListPages<TeamMembershipListResponse>()
	const input = (after: string) => ({
		filters: [{ team: ref(team) }], after,
		select: { holder: { name: true, alias: true }, role: { name: true, alias: true }, dateAppointed: true, dateCreated: true, dateUpdated: true },
	})
	const rows = new Map(list.cursors.flatMap((after) => (list.pages.get(after)?.data?.items ?? []).map((member) => [uuid(member.id), member] as const)))
	const memberships = [...rows.values()]
	const readHolder = useAccessEdges<Holder>('roster.Holder', memberships.map(({ holder }) => holder))
	const readRole = useAccessEdges<Role>('roster.Role', memberships.map(({ role }) => role))
	const items = memberships.map((member) => {
		const holder = readHolder(member.holder) ?? member.holder
		const role = readRole(member.role) ?? member.role
		const alias = holder?.alias || uuid(holder?.id).slice(0, 8) || uuid(member.id).slice(0, 8)
		return { ...member, alias, holder, role }
	})
	const selection = useTableSelection()
	const checked = items.filter(({ id }) => selection.selected.has(uuid(id)))
	const [action, setAction] = useState<MemberAction | null>(null)
	const [pending, setPending] = useState(false)
	const [error, setError] = useState<string | null>(null)
	const busy = useRef(false)
	const search = useRef<HTMLInputElement>(null)
	const cancel = useRef<HTMLButtonElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const add = useCall(service.add)
	const changeRole = useChangeTeamRole()
	const promote = useCall(service.promote)
	const demote = useDemoteTeamMember()
	const erase = useCall(service.erase)
	const canReadHolders = may('/roster.HolderService/List')
	const canReadRoles = may('/roster.RoleService/List')
	const canAdd = canReadHolders && may('/roster.TeamMembershipService/Add')
	const canChangeRole = may('/roster.TeamMembershipService/ChangeRole')
	const canChange = canReadRoles && canChangeRole
	const canRemove = may('/roster.TeamMembershipService/Erase')
	const canPromote = may('/roster.TeamMembershipService/Promote')
	const canDemote = may('/roster.TeamMembershipService/Demote')
	const canMakeManager = canPromote && checked.some(({ dateAppointed }) => dateAppointed === undefined)
	const canMakeMember = canDemote && checked.some(({ dateAppointed }) => dateAppointed !== undefined)
	const close = () => { if (!busy.current) { setAction(null); setError(null) } }
	const allowed: Record<MemberAction, boolean> = { role: canChangeRole, manager: canMakeManager, member: canMakeMember, remove: canRemove }

	async function apply(operation: MemberAction, role?: Role) {
		if (busy.current || checked.length === 0 || !allowed[operation]) return
		busy.current = true
		setPending(true)
		setError(null)
		const completed = new Set<string>()
		const failures: string[] = []
		try {
			for (const member of checked) {
				try {
					if (operation === 'remove') await erase.call(ref(member.id))
					else if (operation === 'manager') {
						if (member.dateAppointed === undefined) await promote.call(ref(member.id))
					} else if (operation === 'member') {
						if (member.dateAppointed !== undefined) await demote(member)
					} else if (uuid(member.role?.id) !== uuid(role?.id)) {
						await changeRole(member, role)
					}
					completed.add(uuid(member.id))
				} catch (failure) {
					failures.push(`${member.holder?.name || member.alias}: ${said(failure)}`)
				}
			}
			selection.setSelected((current) => new Set([...current].filter((id) => !completed.has(id))))
			if (failures.length > 0) throw new Error(failures.join('\n'))
			setAction(null)
		} finally {
			busy.current = false
			setPending(false)
		}
	}

	return <>
		{list.cursors.map((after) => <ListPage key={after} method={service.list} after={after} input={input(after)} onRead={list.received} />)}
		{actionTarget !== null && createPortal(<>
			<SiteAdd title="Add member" triggerClassName="console-topbar-add" disabled={!canAdd} submit={async (data) => {
				const holder = bytesOf(String(data.get('who') ?? ''))
				if (holder === undefined) throw new Error('Select a holder.')
				const role = bytesOf(String(data.get('role') ?? ''))
				await add.call({ team: ref(team), holder: ref(holder), role: role === undefined ? undefined : ref(role) })
			}}>
				<TeamMemberFields tenant={tenant} may={may} pending={add.state === 'pending'} />
			</SiteAdd>
			<div className="console-topbar-menu">
				<ActionMenu label="Team member actions" triggerClassName="console-topbar-more" items={[
					{ label: 'Change Role', path: 'M3 11.5 10.5 4l1.5 1.5L4.5 13H3zM9.5 5l1.5 1.5', disabled: !canChange || checked.length === 0, run: () => setAction('role') },
					{ label: 'Make manager', path: 'M3 9.5l5-5 5 5M8 4.5v8', disabled: !canMakeManager, run: () => setAction('manager') },
					{ label: 'Make member', path: 'M3 6.5l5 5 5-5M8 11.5v-8', disabled: !canMakeMember, run: () => setAction('member') },
					{ label: 'Remove from team', path: 'M8 7a2.5 2.5 0 1 0 0-5 2.5 2.5 0 0 0 0 5ZM2.5 13v-1A3.5 3.5 0 0 1 6 8.5h2m1.5 3h4',
						danger: true, disabled: !canRemove || checked.length === 0, run: () => setAction('remove') },
				].map(({ path, ...item }) => ({ ...item, icon: <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor"
					strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={path} /></svg> }))} />
			</div>
		</>, actionTarget)}
		<AliasTable label="Members" tableLabel="Team members" tableClassName="named-list-table" items={items} selection={selection}
			link={(member) => adminRowLink(adminPath('holders', tenantAlias, member.alias))} columns={[
				{ field: 'name', width: 208, cell: ({ alias, holder, dateAppointed }, link) => {
					const marker = dateAppointed !== undefined && <span role="img" className="team-member-manager" aria-label="Team manager" title="Team manager" />
					return canReadHolders && holder?.alias
						? <AliasNameLink {...link} name={holder.name} alias={alias} arrow="up-right" leading={marker} />
						: <div className="team-member-name">{marker}{holder?.name || alias}</div>
				} },
				{ field: 'role', width: 240, cell: ({ role }) => role?.name || role?.alias || '—' },
				{ field: 'joined', width: 144, cell: ({ dateCreated }) => {
					const date = when(dateCreated)
					return date ? <time className="mono" dateTime={date}>{date}</time> : '—'
				} },
			]} empty="No members" pending={list.pending} error={list.failure?.error} onRetry={list.retry(service.list, input)} onMore={list.onMore} />
		<Dialog open={action === 'role'} onClose={close} dismissible={!pending} frame={false} initialFocus={search}
			className="search-choice-dialog" aria-label="Change team role">
			<ChangeTeamRole tenant={tenant} enabled={canChange} busy={pending} search={search} change={(role) => apply('role', role)} />
		</Dialog>
		{([
			{ operation: 'manager', title: 'Make team manager', label: 'Make manager', enabled: canMakeManager,
				description: 'The selected members will be able to add and remove this team\'s members. Their team role does not change.' },
			{ operation: 'member', title: 'Make team member', label: 'Make member', enabled: canMakeMember,
				description: 'The selected managers go back to being members. They stay in the team and keep their team role.' },
			{ operation: 'remove', title: 'Remove team members', label: 'Remove from team', enabled: canRemove && checked.length > 0,
				description: 'Remove the selected members from this team and end the access they receive through it.' },
		] as const).map(({ operation, title, label, enabled, description }) => (
			<Dialog key={operation} open={action === operation} onClose={close} dismissible={!pending} frame={false} initialFocus={cancel} aria-label={title}>
				<Card title={title} close={close} closeLabel="Close" closeDisabled={pending} footer={
					<CardActions>
						<Button ref={cancel} type="button" onClick={close} disabled={pending}>Cancel</Button>
						<Button ref={confirm} type="button" className="danger" loading={pending} disabled={!enabled}
							onClick={() => { void apply(operation).catch((failure: unknown) => setError(said(failure))) }}>{label}</Button>
					</CardActions>
				}>
					<p>{description}</p>
					<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
				</Card>
			</Dialog>
		))}
	</>
}

function TeamMemberFields({ tenant, may, pending }: { tenant: Uint8Array; may: May; pending: boolean }): React.ReactNode {
	const historyKey = `roster.team-member-add.${uuid(tenant)}`
	const holders = useHolderChoices(tenant, may, `${historyKey}.holders`)
	const canReadRoles = may('/roster.RoleService/List')
	const roles = useAccessList(RoleService.method.list, { ...by(tenant), select: { alias: true, name: true, app: {} } }, canReadRoles)
	const [holder, setHolder] = useState<(typeof holders.choices)[number]>()
	const [role, setRole] = useState('')
	const roleOptions = roles.items.filter(({ app }) => app === undefined).map(({ id, name, alias }) => ({
		value: uuid(id), label: name || alias, searchText: alias,
	}))
	return <>
		{holders.subscriptions}
		{roles.subscriptions}
		<input type="hidden" name="who" value={holder?.value ?? ''} />
		<input type="hidden" name="role" value={role} />
		<SearchChoice label="Holder" placeholder="Select a holder" value={holder?.value ?? ''}
			options={holder === undefined ? holders.options : [...holders.options, holder]} history={holders.history}
			search={{ results: holders.choices, onQueryChange: holders.setQuery }} required disabled={pending}
			loading={holders.loading} unavailable={holders.unavailable}
			onChange={(value) => setHolder(holders.choices.find((choice) => choice.value === value))} />
		{canReadRoles && <SearchChoice label="Role" placeholder="No role" value={role} options={roleOptions} historyKey={`${historyKey}.roles`}
			disabled={pending} loading={roles.pending} unavailable={roles.unavailable} onChange={setRole} onClear={() => setRole('')} />}
	</>
}
