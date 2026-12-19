import { column } from '#lib/list-columns.js'
import { HolderAvatar, holderLinkSelect } from '#lib/holder-avatar.js'
import { ListTime } from '#lib/list-time.js'
import { PageSkeleton } from './page-skeleton.js'
import { GroupExposures } from './records.js'
import { SearchChoice, SectionGroup } from '@lesomnus/nox'
import { useCall, useQuery } from '@lesomnus/payday/react'
import { useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'

import { GroupService } from '#gen/app/group_svc_pb.js'
import { GroupMembershipService } from '#gen/app/membership_svc_pb.js'
import { Failed } from '#lib/console.js'
import { useAccessEdges } from '#lib/tenant/holder-access.js'
import { bytesOf, ref, uuid, type May } from '#lib/tenant/parts.js'
import { useHolderChoices } from '#lib/tenant/sites.js'
import { DirectoryTable, useDirectoryPages } from './directory.js'
import { adminPath, adminRowLink } from './routes.js'

type GroupScope = { tenant: Uint8Array; tenantAlias: string; may: May; actionTarget: HTMLElement | null }

export function GroupDetails({ id, ...scope }: GroupScope & { id: string; titleTarget: HTMLElement | null }): ReactNode {
	const group = bytesOf(id)
	return group === undefined ? <p className="none">Group not found</p> : <GroupDetailContent {...scope} group={group} />
}

function GroupDetailContent({ group, titleTarget, ...scope }: GroupScope & { group: Uint8Array; titleTarget: HTMLElement | null }): ReactNode {
	const result = useQuery(GroupService.method.list, {
		filters: [{ tenant: ref(scope.tenant), ref: ref(group) }], size: 1, select: { name: true, alias: true },
	})
	if (result.state === 'pending') return <PageSkeleton at="groups" detail titleTarget={titleTarget} actionTarget={scope.actionTarget} />
	if (result.state === 'error') return <Failed at={result.error} />
	const info = result.data?.items[0]
	if (info === undefined) return <p className="none">Group not found</p>
	return <>
		{titleTarget !== null && createPortal(<h1>{info.name || info.alias}</h1>, titleTarget)}
		<SectionGroup className="group-records">
			{scope.may('/roster.GroupMembershipService/List') && <GroupMemberList {...scope} group={info.id} />}
			{scope.may('/roster.GroupExposureService/List') && <GroupExposures may={scope.may} group={info.id} />}
		</SectionGroup>
	</>
}

function GroupMemberList({ tenant, tenantAlias, group, may, actionTarget }: GroupScope & { group: Uint8Array }): ReactNode {
	const service = GroupMembershipService.method
	const add = useCall(service.add)
	const erase = useCall(service.erase)
	const canReadHolders = may('/roster.HolderService/List')
	const { rows, subscriptions, ...list } = useDirectoryPages(service.list, (after) => ({
		filters: [{ group: ref(group) }], after,
		select: { holder: holderLinkSelect, role: { name: true, alias: true }, dateCreated: true },
	}))
	const readHolder = useAccessEdges('roster.Holder', rows.map(({ holder }) => holder))
	const readRole = useAccessEdges('roster.Role', rows.map(({ role }) => role))
	const members = rows.map((row) => ({ ...row, holder: readHolder(row.holder) ?? row.holder, role: readRole(row.role) ?? row.role }))
	return <>{subscriptions}<DirectoryTable {...list} rows={members} label="Members" singular="Group member" filter="" actionTarget={actionTarget}
		name={({ holder }) => ({ name: holder?.name || holder?.alias || uuid(holder?.id) || '—', alias: holder?.name ? holder.alias : '' })}
		link={({ holder }) => canReadHolders && holder?.alias ? {
			...adminRowLink(adminPath('holders', tenantAlias, holder.alias)), arrow: 'up-right', icon: <HolderAvatar holder={holder} may={may} />,
		} : undefined}
		match={() => ''} columns={[
			{ ...column.role, cell: ({ role }) => role?.name || role?.alias || (role === undefined ? 'Member' : 'Manager') },
			{ ...column.joined, cell: ({ dateCreated }) => <ListTime value={dateCreated} /> },
		]} add={{ title: 'Add member', enabled: canReadHolders && may('/roster.GroupMembershipService/Add'),
			fields: <GroupMemberChoice tenant={tenant} may={may} />,
			submit: async (data) => {
				const holder = bytesOf(String(data.get('holder') ?? ''))
				if (holder === undefined) throw new Error('Select a holder.')
				await add.call({ group: ref(group), holder: ref(holder) })
			} }} erase={{ enabled: may('/roster.GroupMembershipService/Erase'),
			description: 'The selected members will lose the access granted through this group.', run: (row) => erase.call(ref(row.id)) }} /></>
}

function GroupMemberChoice({ tenant, may }: { tenant: Uint8Array; may: May }): ReactNode {
	const holders = useHolderChoices(tenant, may, `roster.group-member-add.${uuid(tenant)}`)
	const [holder, setHolder] = useState<(typeof holders.choices)[number]>()
	return <>
		{holders.subscriptions}
		<input type="hidden" name="holder" value={holder?.value ?? ''} />
		<SearchChoice label="Holder" placeholder="Select a holder" value={holder?.value ?? ''}
			options={holder === undefined ? holders.options : [...holders.options, holder]} history={holders.history}
			search={{ results: holders.choices, onQueryChange: holders.setQuery }} required
			loading={holders.loading} unavailable={holders.unavailable}
			onChange={(value) => setHolder(holders.choices.find((choice) => choice.value === value))} />
	</>
}
