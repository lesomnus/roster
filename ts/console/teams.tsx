import { AddIcon } from '@lesomnus/nox/icons/semantic'
import type { SiteFilter } from './site-filter.js'
import { column } from '#lib/list-columns.js'
import { ListTime } from '#lib/list-time.js'
import { PageSkeleton } from './page-skeleton.js'
import { ActionMenu, Button, Card, CardActions, Dialog, ScrollArea, SearchChoice } from '@lesomnus/nox'
import { useCall, useQuery, useRow } from '@lesomnus/payday/react'
import { useEffect, useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'

import type { Site } from '#gen/app/site_pb.js'
import { SiteService, type SiteListResponse } from '#gen/app/site_svc_pb.js'
import type { Team } from '#gen/app/team_pb.js'
import { TeamService, type TeamListResponse } from '#gen/app/team_svc_pb.js'
import { AliasNameLink, AliasTable, useTableSelection } from '#lib/alias-table.js'
import { Failed } from '#lib/console.js'
import { ListPage, useListPages } from '#lib/list-pages.js'
import { ErrorPopover, Form, Input, Textarea } from '#lib/presentation.js'
import { by, bytesOf, ref, said, uuid, type May } from '#lib/tenant/parts.js'
import { adminPath, adminRowLink } from './routes.js'
import { TeamMembers } from './team-members.js'

const tenantWide = 'Tenant-wide'

type TeamScope = { tenant: Uint8Array; may: May }

export function TeamList({ tenant, alias, filter, may, actionTarget, siteFilter }: TeamScope & {
	siteFilter: SiteFilter
	alias: string
	filter: string
	actionTarget: HTMLElement | null
}): React.ReactNode {
	const method = TeamService.method.list
	const list = useListPages<TeamListResponse>()
	const selection = useTableSelection()
	const erase = useCall(TeamService.method.erase)
	const [adding, setAdding] = useState(false)
	const [inserted, setInserted] = useState<string>()
	const input = (after: string) => ({
		filters: siteFilter.filters, after, reverse: true, select: { alias: true, name: true, desc: true, dateCreated: true, site: { alias: true, name: true } },
	})
	const rows = new Map<string, Team>()
	for (const after of list.cursors) {
		for (const team of list.pages.get(after)?.data?.items ?? []) rows.set(uuid(team.id), team)
	}
	const needle = filter.trim().toLowerCase()
	const items = [...rows.values()].filter((team) => {
		if (!siteFilter.includes(team)) return false
		const scope = team.site === undefined ? tenantWide : ''
		return `${team.name} ${team.alias} ${scope}`.toLowerCase().includes(needle)
	})
	const checked = items.filter((team) => selection.selected.has(uuid(team.id)))
	const canAdd = may('/roster.TeamService/Add')
	const canErase = may('/roster.TeamService/Erase')
	const canReadSites = may('/roster.SiteService/List')

	async function eraseChecked() {
		if (!canErase || checked.length === 0) return
		const target = checked.length === 1 ? checked[0]!.name || checked[0]!.alias : `${checked.length} teams`
		if (!window.confirm(`Erase ${target}?`)) return
		const erased = new Set<string>()
		const failures: string[] = []
		for (const team of checked) {
			try {
				await erase.call(ref(team.id))
				erased.add(uuid(team.id))
			} catch (error) {
				failures.push(`${team.name || team.alias}: ${said(error)}`)
			}
		}
		selection.setSelected((current) => new Set([...current].filter((id) => !erased.has(id))))
		if (failures.length > 0) throw new Error(failures.join('\n'))
	}

	return <>
		{actionTarget !== null && createPortal(<>
			<Button type="button" variant="toolbar" className="console-topbar-add" aria-label="Add team" aria-haspopup="dialog"
				title="Add team" disabled={!canAdd} onClick={() => setAdding(true)}>
				<AddIcon />
			</Button>
			<div className="console-topbar-menu">
				<ActionMenu label="Team actions" triggerClassName="console-topbar-more" awaitAction items={[
					{ label: 'Erase', danger: true, disabled: checked.length === 0 || !canErase, run: eraseChecked },
				]} />
			</div>
		</>, actionTarget)}
		{list.cursors.map((after) => <ListPage key={after} method={method} after={after} input={input(after)} onRead={list.received} />)}
		<AliasTable label="teams" tableLabel="Team list"
			inserted={items.some((team) => uuid(team.id) === inserted) ? inserted : undefined}
			items={items} selection={selection} link={(team) => adminRowLink(adminPath('teams', alias, uuid(team.id)))} columns={[
				{ ...column.name, cell: (team, link) => <AliasNameLink {...link} name={team.name} alias={team.alias} /> },
				{ ...column.site, header: siteFilter.header, onFilter: siteFilter.onFilter, cell: (team) => <TeamSite id={team.site?.id} tenantAlias={alias} canOpen={canReadSites} /> },
				{ ...column.description, cell: (team) => team.desc || '—' },
				{ ...column.created, cell: (team) => <ListTime value={team.dateCreated} /> },
			]} empty={rows.size === 0 ? 'No teams' : 'No matching teams'} pending={list.pending}
			error={list.failure?.error} onRetry={list.retry(method, input)} onMore={list.onMore} />
		<AddTeam tenant={tenant} enabled={canAdd} canReadSites={canReadSites} open={adding} close={() => setAdding(false)} onAdded={setInserted} />
	</>
}

function TeamSite({ id, tenantAlias, canOpen }: { id: Uint8Array | undefined; tenantAlias: string; canOpen: boolean }): React.ReactNode {
	const site = useRow<Site>('roster.Site', id)
	if (id === undefined) return tenantWide
	if (!site?.alias) return <span className="dim">Site unavailable</span>
	const name = site.name || site.alias
	if (!canOpen) return name
	return <AliasNameLink {...adminRowLink(adminPath('sites', tenantAlias, site.alias))} name={site.name} alias={site.alias} arrow="up-right" />
}

function AddTeam({ tenant, enabled, canReadSites, open, close, onAdded }: {
	tenant: Uint8Array
	enabled: boolean
	canReadSites: boolean
	open: boolean
	close: () => void
	onAdded: (id: string) => void
}): React.ReactNode {
	const add = useCall(TeamService.method.add)
	const [site, setSite] = useState('')
	const [error, setError] = useState<string | null>(null)
	const nameInput = useRef<HTMLInputElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const added = useRef<string | undefined>(undefined)
	const formId = useId()
	const saving = add.state === 'pending'

	return <Dialog open={open} onClose={close} initialFocus={nameInput} dismissible={!saving} frame={false}
		aria-label="Add team" onClosed={() => {
			setSite('')
			setError(null)
			if (added.current !== undefined) onAdded(added.current)
			added.current = undefined
		}}>
		<Card title="Add team" close={close} closeLabel="Close" closeDisabled={saving} footer={
			<CardActions>
				<Button type="button" onClick={close} disabled={saving}>Cancel</Button>
				<Button ref={confirm} type="submit" form={formId} loading={saving} disabled={!enabled}>Confirm</Button>
			</CardActions>
		}>
			<ScrollArea scrollbarLabel="Scroll add team form">
				<Form id={formId} className="team-add-form" onSubmit={(event) => {
					event.preventDefault()
					if (saving || !enabled) return
					const data = new FormData(event.currentTarget)
					const alias = String(data.get('alias') ?? '').trim()
					if (alias === '') return
					const siteId = bytesOf(site)
					setError(null)
					void add.call({ tenant: ref(tenant), site: siteId === undefined ? undefined : ref(siteId), alias,
						name: String(data.get('name') ?? '').trim(), desc: String(data.get('desc') ?? '').trim() })
						.then((team) => { added.current = uuid(team.id); close() })
						.catch((failure: unknown) => setError(said(failure)))
				}}>
					<Input ref={nameInput} name="name" label="Name" readOnly={saving} />
					<Input name="alias" label="Alias" required readOnly={saving} />
					{canReadSites && <TeamSiteChoice tenant={tenant} value={site} disabled={saving} onChange={setSite} />}
					<Textarea name="desc" aria-label="Description" rows={3} readOnly={saving} />
				</Form>
			</ScrollArea>
			<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
		</Card>
	</Dialog>
}

function TeamSiteChoice({ tenant, value, disabled, onChange }: {
	tenant: Uint8Array
	value: string
	disabled: boolean
	onChange: (value: string) => void
}): React.ReactNode {
	const list = useListPages<SiteListResponse>()
	const { onMore } = list
	useEffect(() => { onMore?.() }, [onMore])
	const options = list.cursors.flatMap((after) => (list.pages.get(after)?.data?.items ?? []).map((site) => ({
		value: uuid(site.id), label: site.name || site.alias, searchText: `${site.name} ${site.alias} ${uuid(site.id)}`,
	})))
	return <>
		{list.cursors.map((after) => <ListPage key={after} method={SiteService.method.list} after={after}
			input={{ ...by(tenant), after, size: 100, select: { alias: true, name: true } }} onRead={list.received} />)}
		<SearchChoice label="Site" placeholder={tenantWide} value={value} options={options}
			historyKey={`roster.team-add.${uuid(tenant)}.sites`} disabled={disabled}
			loading={list.pending || onMore !== undefined} unavailable={list.failure !== undefined}
			onChange={onChange} onClear={() => onChange('')} />
	</>
}

export function TeamDetails({ tenant, tenantAlias, id, may, titleTarget, actionTarget }: TeamScope & {
	tenantAlias: string
	id: string
	titleTarget: HTMLElement | null
	actionTarget: HTMLElement | null
}): React.ReactNode {
	const team = bytesOf(id)
	return team === undefined ? <p className="none">Team not found</p>
		: <TeamDetailContent tenant={tenant} tenantAlias={tenantAlias} team={team} may={may} titleTarget={titleTarget} actionTarget={actionTarget} />
}

function TeamDetailContent({ tenant, tenantAlias, team, may, titleTarget, actionTarget }: TeamScope & {
	tenantAlias: string
	team: Uint8Array
	titleTarget: HTMLElement | null
	actionTarget: HTMLElement | null
}): React.ReactNode {
	const result = useQuery(TeamService.method.list, {
		filters: [{ tenant: ref(tenant), ref: ref(team) }], size: 1, select: { name: true, alias: true },
	})
	if (result.state === 'pending') return <PageSkeleton at="teams" detail titleTarget={titleTarget} actionTarget={actionTarget} />
	if (result.state === 'error') return <Failed at={result.error} />
	const info = result.data?.items[0]
	if (info === undefined) return <p className="none">Team not found</p>
	return <>
		{titleTarget !== null && createPortal(<h1>{info.name || info.alias}</h1>, titleTarget)}
		{may('/roster.TeamMembershipService/List') && <TeamMembers tenant={tenant} tenantAlias={tenantAlias} team={info.id} may={may} actionTarget={actionTarget} />}
	</>
}
