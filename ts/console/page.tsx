import { AddIcon, BackIcon } from '@lesomnus/nox/icons/semantic'
import { ListClock } from '#lib/list-time.js'
import { PageSkeleton } from './page-skeleton.js'
/**
 * The admin console: what an operator runs a deployment with.
 *
 * It is the **control plane**, which is a different set of rows from every
 * other port this app serves. Here a `Holder` is not a person a product app
 * signs in — those are customers' people, in the other database — it is
 * somebody who runs this deployment, or something that calls it.
 *
 * And a `Holder` is **not** a person or a machine. Nothing in the schema says
 * which, and nothing should: it is somebody or something registered here that
 * may exercise a permission, and how it proves itself is a separate row beside
 * it. A person with a `rt_` key holds both, which is exactly what that key is
 * for.
 *
 * # Why it is shaped like the user console
 *
 * Because a customer's screens are the same screens. `ts/lib/tenant/` has held
 * them since #34 and both pages drew them; what differed was **where they
 * appeared** — the user console put them in the sidebar, and this page nested
 * them under a row of the tenants table, six buttons wide, one open at a time.
 *
 * Which was the wrong shape: they are a whole console's worth of screens, and
 * they were being drawn as a disclosure. Somebody who wanted `access` after
 * `people` had to come back out to the table and find the row again. So the
 * sidebar is the sidebar in both pages now, and the one thing this page has that
 * the other cannot is the **selection**: pick a tenant, and the screens under it
 * are that one's.
 *
 * `ts/lib/console.tsx` supplies the shared frame. The admin console puts its
 * tenant filter in the top bar.
 *
 * # Why the selection is not a filter
 *
 * The screens read `admin.http`, the third listener, where there is **no wall**
 * — so what scopes a read to one tenant is the `tenant` filter the component
 * puts in the query. That is `tenants.tsx`'s own argument and it is unchanged:
 * an operator has no tenant in that database, so there is nothing for a wall to
 * narrow them to and the selection is the whole of the narrowing.
 *
 * Which is why the alias is in the **address** — `/tenant/@contoso/holder` —
 * rather than held only here. A person reads it, a reload keeps it, and the back
 * button leaves the tenant.
 *
 * @module
 */

import { useEffect, useRef, useState } from 'react'
import type { Transport } from '@connectrpc/connect'
import { Button, FindBar, FindBarControls, FindBarIcon, FindBarInput } from '@lesomnus/nox'

import { useQuery } from '@lesomnus/payday/react'
import type { App } from '@lesomnus/payday/react'

import { covers } from '#lib/covers.js'
import { Broken, Console, type Tab } from '#lib/console.js'

import { MeService } from '#gen/app/me_pb.js'

import type { Writes } from '#lib/client.js'
import { adminPath, goAdmin, setAdminSearch, useAdminRoute, useAdminSearch, useSiteSearch, type Screen } from './routes.js'
import { Tenants, Chosen } from './tenants.js'

const directories: Partial<Record<Screen, { label: string; method?: string; readOnly?: boolean }>> = {
	holders: { label: 'holders', method: '/roster.HolderService/List' },
	apps: { label: 'apps', method: '/roster.NominationService/List' },
	sites: { label: 'sites', method: '/roster.SiteService/List' },
	teams: { label: 'teams', method: '/roster.TeamService/List' },
	groups: { label: 'groups', method: '/roster.GroupService/List' },
	roles: { label: 'roles', method: '/roster.RoleService/List' },
	access: { label: 'access', method: '/roster.AccessService/List', readOnly: true },
	trail: { label: 'trail', method: '/roster.AuditService/List', readOnly: true },
}

function filterKey(screen: Screen, tenant: string | null): string {
	return screen === 'tenants' ? screen : `${screen}/${tenant ?? ''}`
}

export function Page(props: {
	onSignOut: () => void

	// The tenants screen's store, on the admin listener. Null where there is no
	// such listener -- the sandbox -- and the screen is not offered.
	tenants: App | null

	// And the clients for the writes that screen makes, which do not go through
	// the store: a reset answers with a secret rather than with a row.
	writes: Writes | null

	// The data plane with no wall, and the door that screen's devtools panel
	// writes over; only the sandbox has them to hand (`main.tsx`,
	// `panelTransports`).
	ungated?: Transport | undefined
	dev?: Transport | undefined
}): React.ReactNode {
	const me = useQuery(MeService.method.get, {})
	const at = useAdminRoute()
	const search = useAdminSearch()
	const site = useSiteSearch()

	// Keep the last tenant's screens reachable from the tenant picker.
	const [last, setLast] = useState<string | null>(null)
	const remembered = useRef(new Map<string, { search: string; site: string }>())
	const [adding, setAdding] = useState(false)
	const [actionTarget, setActionTarget] = useState<HTMLDivElement | null>(null)
	const [detailTitle, setDetailTitle] = useState<HTMLDivElement | null>(null)
	const alias = at.alias ?? last
	if (at.alias !== null && at.alias !== last) setLast(at.alias)
	const currentFilter = filterKey(at.at, at.alias)
	useEffect(() => {
		if (at.who === null) remembered.current.set(currentFilter, { search, site })
	}, [at.who, currentFilter, search, site])
	useEffect(() => {
		setAdding(false)
	}, [at.at, at.alias, at.who])

	if (me.state === 'error') return <Broken at={me.error} onSignOut={props.onSignOut} />

	const held = me.data?.methods ?? []
	const may = (method: string): boolean => held.some((v) => covers(v, method))
	const mayListTenants = may('/roster.TenantService/List')
	const mayListHolders = may('/roster.HolderService/List')
	const mayListTeams = may('/roster.TeamService/List')
	const sites = at.at === 'sites'
	const teams = at.at === 'teams'
	const groups = at.at === 'groups'
	const roles = at.at === 'roles'
	const directory = directories[at.at]
	const detail = at.who !== null
	const hasActions = at.at === 'tenants' || (directory !== undefined && !directory.readOnly && (!detail || teams || groups))
	const backLabel = `Back to ${directory?.label ?? 'holders'}`
	const searchLabel = `Search ${directory?.label ?? 'tenants'}`
	const maySearch = directory === undefined ? mayListTenants : directory.method === undefined || may(directory.method)
	const openScreen = (screen: Screen) => goAdmin(adminPath(screen, alias), remembered.current.get(filterKey(screen, alias)))

	// What is worth drawing, and never what is allowed. The server refuses
	// either way, and a client that treated this as the decision would be one an
	// altered client could talk out of.
	//
	// The tabs under the head also need a tenant to be about, so they are disabled
	// until one is picked -- which is the same `ok: false` a missing
	// permission gets, and reads the same way: the screen exists and you cannot
	// open it yet.
	const picked = alias !== null
	const tabs: Tab<Screen>[] = [
		// The data plane with no wall, which is this listener: the page, the
		// sign-in and these rows are one host (#27, #32).
		{ at: 'tenants', name: 'tenants', ok: mayListTenants },

		// The tenant that was picked, and the screens that are its rows.
		//
		// The head is the tenant's own screen, drawn large and named with the alias
		// rather than with the word `tenant`: it is what everything under it is
		// about, so it says *which* one and not what kind of thing it is. Before a
		// tenant is picked it has the word, because there is no alias to say yet
		// and a head that was blank would be a gap where the heading goes.
		{
			at: 'tenant',
			name: alias ?? 'tenant',
			ok: picked && may('/roster.TenantService/Get'),
			lead: 'head',
		},

		// Each tab is named for the rows it lists.
		{ at: 'holders', name: 'holders', ok: picked && mayListHolders },
		{ at: 'apps', name: 'apps', ok: picked && may('/roster.NominationService/List') },
		{ at: 'sites', name: 'sites', ok: picked && may('/roster.SiteService/List') },
		{ at: 'teams', name: 'teams', ok: picked && mayListTeams },
		{ at: 'groups', name: 'groups', ok: picked && may('/roster.GroupService/List') },
		{ at: 'roles', name: 'roles', ok: picked && may('/roster.RoleService/List') },
		{ at: 'access', name: 'access', ok: picked && may('/roster.AccessService/List') },
		{ at: 'trail', name: 'trail', ok: picked && may('/roster.AuditService/List') },
	]

	return (
		<Console
			// The deployment, and never which tenant is open: that is the head tab's
			// to say now, and a name in both places is a name somebody has to keep in
			// step. This page operates every tenant, so `roster` is what it is.
			title="roster"
			tabs={tabs}
			at={at.at}
			onGo={openScreen}
			profileMenu={{ name: me.data?.name ?? '' }}
			who={me.data?.alias ?? ''}
			onSignOut={props.onSignOut}
			fillContent={at.at === 'tenants' || at.at === 'tenant' || directory !== undefined}
			topbar={
				<div className="console-topbar-row">
					{detail ? (
						<Button variant="toolbar" className="console-topbar-back" aria-label={backLabel} title={backLabel}
							onClick={() => openScreen(at.at)}>
							<BackIcon size={18} />
						</Button>
					) : at.at === 'tenant' ? <h1 className="console-overview-title">Tenant settings</h1> : (
						<FindBar className="console-search" data-nox-focus-ring="">
							<form onSubmit={(event) => event.preventDefault()}>
								<FindBarControls className="console-search-controls">
									<FindBarIcon />
									<FindBarInput
										className="console-search-input"
										aria-label={searchLabel}
									aria-description={teams ? 'Find teams by alias, name or Tenant-wide scope as the list loads.' : undefined}
										placeholder={searchLabel}
										value={search}
										disabled={!maySearch}
										onChange={(event) => setAdminSearch(event.currentTarget.value)}
									/>
								</FindBarControls>
							</form>
						</FindBar>
					)}
					{(sites || teams || groups || roles) && detail && <div className="console-topbar-detail-title" ref={setDetailTitle} />}
					{hasActions && <div className="console-topbar-actions" ref={setActionTarget}>
						{at.at === 'tenants' && <Button type="button" variant="toolbar" className="console-topbar-add" aria-label="Add tenant"
							aria-haspopup="dialog" title="Add tenant" disabled={!may('/roster.TenantService/Add')} onClick={() => setAdding(true)}>
							<AddIcon />
						</Button>}
					</div>}
				</div>
			}
		>
			{me.state === 'pending' ? <PageSkeleton at={at.at} detail={detail} titleTarget={detailTitle} actionTarget={actionTarget} /> : <ListClock>
				{at.at === 'tenants' && (
					<Tenants
						app={props.tenants}
						writes={props.writes}
						may={may}
						filter={search}
						adding={adding}
						onCloseAdd={() => setAdding(false)}
						ungated={props.ungated}
						dev={props.dev}
					/>
				)}

				{at.at !== 'tenants' && alias !== null && (
					<Chosen
						app={props.tenants}
						writes={props.writes}
						may={may}
						alias={alias}
						at={at.at}
						who={at.who}
						listControls={{ filter: detail ? remembered.current.get(currentFilter)?.search ?? search : search, actionTarget }}
						detailTitleTarget={detailTitle}
						ungated={props.ungated}
						dev={props.dev}
					/>
				)}

			</ListClock>}
		</Console>
	)
}
