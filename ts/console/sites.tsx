import { AddIcon } from '@lesomnus/nox/icons/semantic'
import { DetailTitle } from './detail-title.js'
import { column } from '#lib/list-columns.js'
import { ListTime } from '#lib/list-time.js'
import { PageSkeleton } from './page-skeleton.js'
import { ActionMenu, Button, Card, CardActions, Dialog, ScrollArea, SectionColumn, SectionGroup } from '@lesomnus/nox'
import { useCall, useQuery } from '@lesomnus/payday/react'
import { useId, useRef, useState } from 'react'
import { createPortal } from 'react-dom'

import type { Site } from '#gen/app/site_pb.js'
import { SiteService, type SiteListResponse } from '#gen/app/site_svc_pb.js'
import { AliasNameLink, AliasTable, useTableSelection } from '#lib/alias-table.js'
import { Failed } from '#lib/console.js'
import { ListPage, useListPages } from '#lib/list-pages.js'
import { ErrorPopover, Form, Input } from '#lib/presentation.js'
import { by, ref, said, uuid, type May } from '#lib/tenant/parts.js'
import { siteDetailColumns, SiteAccessLists, SiteMembers, Teams } from '#lib/tenant/sites.js'
import { adminPath, adminRowLink } from './routes.js'

type SiteScope = { tenant: Uint8Array; may: May }

export function SiteList({ tenant, alias, may, filter, actionTarget }: SiteScope & {
	alias: string
	filter: string
	actionTarget: HTMLElement | null
}): React.ReactNode {
	const method = SiteService.method.list
	const list = useListPages<SiteListResponse>()
	const selection = useTableSelection()
	const add = useCall(SiteService.method.add)
	const erase = useCall(SiteService.method.erase)
	const [adding, setAdding] = useState(false)
	const [inserted, setInserted] = useState<string>()
	const [error, setError] = useState<string | null>(null)
	const pendingInsertion = useRef<string | undefined>(undefined)
	const nameInput = useRef<HTMLInputElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const formId = useId()
	const input = (after: string) => ({ ...by(tenant), after, reverse: true })

	const rows = new Map<string, Site>()
	for (const after of list.cursors) {
		for (const site of list.pages.get(after)?.data?.items ?? []) rows.set(uuid(site.id), site)
	}
	const needle = filter.trim().toLowerCase()
	const items = [...rows.values()].filter((site) => `${site.alias} ${site.name}`.toLowerCase().includes(needle))
	const checked = items.filter((site) => selection.selected.has(uuid(site.id)))
	const canAdd = may('/roster.SiteService/Add')
	const saving = add.state === 'pending'
	const close = () => setAdding(false)

	async function eraseChecked() {
		if (!may('/roster.SiteService/Erase') || checked.length === 0) return
		const target = checked.length === 1 ? checked[0]!.name || checked[0]!.alias : `${checked.length} sites`
		if (!window.confirm(`Erase ${target}?`)) return
		const erased = new Set<string>()
		const failures: string[] = []
		for (const site of checked) {
			try {
				await erase.call(ref(site.id))
				erased.add(uuid(site.id))
			} catch (error) {
				failures.push(`${site.alias}: ${said(error)}`)
			}
		}
		selection.setSelected((current) => new Set([...current].filter((id) => !erased.has(id))))
		if (failures.length > 0) throw new Error(failures.join('\n'))
	}

	return <>
		{actionTarget !== null && createPortal(<>
			<Button type="button" variant="toolbar" className="console-topbar-add" aria-label="Add site" aria-haspopup="dialog"
				title="Add site" disabled={!canAdd} onClick={() => setAdding(true)}>
				<AddIcon />
			</Button>
			<div className="console-topbar-menu">
				<ActionMenu label="Site actions" triggerClassName="console-topbar-more" awaitAction items={[
					{ label: 'Erase', danger: true, disabled: checked.length === 0 || !may('/roster.SiteService/Erase'), run: eraseChecked },
				]} />
			</div>
		</>, actionTarget)}
		{list.cursors.map((after) => <ListPage key={after} method={method} after={after} input={input(after)} onRead={list.received} />)}
		<AliasTable label="sites" tableLabel="Site list"
			inserted={items.some((site) => uuid(site.id) === inserted) ? inserted : undefined}
			items={items} selection={selection} link={(site) => adminRowLink(adminPath('sites', alias, site.alias))} columns={[
				{ ...column.name, cell: (site, link) => <AliasNameLink {...link} name={site.name} alias={site.alias} /> },
				{ ...column.description, cell: (site) => site.desc || '—' },
				{ ...column.created, cell: (site) => <ListTime value={site.dateCreated} /> },
			]} empty={rows.size === 0 ? 'No sites' : 'No matching sites'} pending={list.pending}
			error={list.failure?.error} onRetry={list.retry(method, input)} onMore={list.onMore} />
		<Dialog open={adding} onClose={close} initialFocus={nameInput} dismissible={!saving} frame={false}
			aria-label="Add site" onClosed={() => {
				setError(null)
				setInserted(pendingInsertion.current)
				pendingInsertion.current = undefined
			}}>
			<Card title="Add site" close={close} closeLabel="Close" closeDisabled={saving} footer={
				<CardActions>
					<Button type="button" onClick={close} disabled={saving}>Cancel</Button>
					<Button ref={confirm} type="submit" form={formId} loading={saving} disabled={!canAdd}>Confirm</Button>
				</CardActions>
			}>
				<ScrollArea scrollbarLabel="Scroll add site form">
					<Form id={formId} className="site-add-form" onSubmit={(event) => {
						event.preventDefault()
						if (saving || !canAdd) return
						const form = new FormData(event.currentTarget)
						const alias = String(form.get('alias') ?? '').trim()
						if (alias === '') return
						setError(null)
						void add.call({ tenant: ref(tenant), alias, name: String(form.get('name') ?? '').trim() }).then((site) => {
							pendingInsertion.current = uuid(site.id)
							close()
						}).catch((error: unknown) => setError(said(error)))
					}}>
						<Input ref={nameInput} name="name" label="Name" readOnly={saving} />
						<Input name="alias" label="Alias" required readOnly={saving} />
					</Form>
				</ScrollArea>
				<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
			</Card>
		</Dialog>
	</>
}

export function SiteDetails({ tenant, alias, site: siteAlias, may, titleTarget }: SiteScope & {
	alias: string
	site: string
	titleTarget: HTMLElement | null
}): React.ReactNode {
	const result = useQuery(SiteService.method.list, {
		filters: [{ ref: { key: { case: 'slug', value: { tenant: ref(tenant), alias: siteAlias } } } }],
		size: 1,
	})
	const site = result.data?.items[0]
	if (result.state === 'pending') return <PageSkeleton at="sites" detail titleTarget={titleTarget} />
	return <ScrollArea className="site-detail-scroll" contentClassName="site-detail-content" scrollbarLabel="Scroll site details">
		{result.state === 'error' && <Failed at={result.error} />}
		{result.state === 'ok' && (site === undefined
			? <p className="none">Site not found</p>
			: <>
				{titleTarget !== null && createPortal(
					<SiteTitle key={uuid(site.id)} site={site} canRename={may('/roster.SiteService/Rename')} />, titleTarget,
				)}
				<SectionGroup columns={siteDetailColumns} collapseAt={720} className="site-detail-columns" role="group" aria-label="Site resources">
					<ScrollArea className="site-detail-resources-scroll" contentClassName="site-detail-resources-content" scrollbarLabel="Scroll site resources">
						<SectionColumn className="site-detail-resources">
							<Teams tenant={tenant} site={site.id} may={may} teamLink={(id) => adminRowLink(adminPath('teams', alias, uuid(id)))} />
							<SiteAccessLists tenant={tenant} site={site.id} may={may}
								groupLink={(id) => adminRowLink(adminPath('groups', alias, uuid(id)))}
								roleLink={(id) => adminRowLink(adminPath('roles', alias, uuid(id)))} />
						</SectionColumn>
					</ScrollArea>
					<SiteMembers tenant={tenant} site={site.id} may={may} holderLink={(holder) => adminRowLink(adminPath('holders', alias, holder))} />
				</SectionGroup>
			</>)}
	</ScrollArea>
}

function SiteTitle({ site, canRename }: { site: Site; canRename: boolean }) {
	const rename = useCall(SiteService.method.rename)
	return <DetailTitle kind="Site" resource={site} canEdit={canRename} saving={rename.state === 'pending'}
		onSave={({ name, dateUpdated }) => rename.call({ ref: ref(site.id), name, dateUpdated })} />
}
