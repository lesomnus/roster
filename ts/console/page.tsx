import { AddIcon, BackIcon } from '@lesomnus/nox/icons/semantic'
import { HolderService } from '#gen/roster/payday/holder_svc_pb.js'
import { HolderAvatar } from '#lib/holder-avatar.js'
import { ProfileImage, providerPicture } from '#lib/profile-image.js'
import { PersonalProfiles } from '#lib/profile-providers.js'
import { ConnectedApps } from '#lib/connected-apps.js'
import { ListClock } from '#lib/list-time.js'
import { PageSkeleton } from './page-skeleton.js'
import { useEffect, useRef, useState } from 'react'
import type { Transport } from '@connectrpc/connect'
import { Button, FindBar, FindBarControls, FindBarIcon, FindBarInput } from '@lesomnus/nox'

import { useQuery } from '@lesomnus/payday/react'
import type { App } from '@lesomnus/payday/react'

import { covers } from '#lib/covers.js'
import { Broken, Console, type Tab } from '#lib/console.js'

import { MeService, type MeGetResponse } from '#gen/app/me_pb.js'

import type { Writes } from '#lib/client.js'
import { adminPath, isControl, goAdmin, setAdminSearch, useAdminRoute, useAdminSearch, useSiteSearch, type Screen } from './routes.js'
import { Control } from './control.js'
import { Personal } from './you.js'
import { TenantService } from '#gen/roster/payday/tenant_svc_pb.js'
import { ref, uuid } from '#lib/tenant/parts.js'
import { Tenants, Chosen, TenantPages } from './tenants.js'

const directories: Partial<Record<Screen, { label: string; method?: string; readOnly?: boolean }>> = {
	operators: { label: 'operators', method: '/roster.HolderService/List' },
	operatorRoles: { label: 'operator roles', method: '/roster.RoleService/List' },
	operatorTrail: { label: 'operator trail', method: '/roster.AuditService/List', readOnly: true },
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
	return screen === 'tenants' || isControl(screen) ? screen : `${screen}/${tenant ?? ''}`
}

type ConsoleProps = { onSignOut: () => void } & ({
	mode: 'tenant'
	writes: Writes
} | {
	mode: 'operator'

	controlWrites: Writes
	controlUngated: Transport | undefined
	controlDev: Transport | undefined

	// The separate customer store on the admin listener.
	tenants: App | null

	// And the clients for the writes that screen makes, which do not go through
	// the store: a reset answers with a secret rather than with a row.
	writes: Writes | null

	// Only the sandbox provides this transport for the devtools panel.
	ungated?: Transport | undefined
	dev?: Transport | undefined
})

// The data plane refuses these cross-app reads and writes even for a
// tenant role with a wildcard grant.
const operatorOnly = new Set(['/roster.HolderService/Sessions', '/roster.HolderService/EndSession', '/roster.HolderService/Consents'])
type WorkspaceProps = ConsoleProps & {
	me: MeGetResponse | undefined
	pending: boolean
	may: (method: string) => boolean
}

export function Page(props: ConsoleProps): React.ReactNode {
	const { data: me, state, error } = useQuery(MeService.method.get, {})
	if (state === 'error') return <Broken at={error} onSignOut={props.onSignOut} />
	const may = (method: string) => {
		if (props.mode === 'tenant' && operatorOnly.has(method)) return false
		if (method === '/roster.HolderService/ConnectedApps' && !me?.connectedAppsEnabled) return false
		return me?.methods.some(pattern => covers(pattern, method)) ?? false
	}
	const workspace = { ...props, me, pending: state === 'pending', may }
	return props.mode === 'tenant' && me && may('/roster.TenantService/Get')
		? <NamedTenant {...workspace} id={me.tenant} />
		: <Workspace {...workspace} />
}

// A restricted member can still use their granted pages without Tenant.Get.
function NamedTenant(props: WorkspaceProps & { id: Uint8Array }) {
	const tenant = useQuery(TenantService.method.get, { ref: ref(props.id) })
	return <Workspace {...props} tenantName={tenant.data?.alias ?? 'tenant'} />
}

function SignedInAvatar({ id, may, picture }: { id: Uint8Array; may: WorkspaceProps['may']; picture: string | undefined }) {
	const holder = useQuery(HolderService.method.get, { ref: ref(id) })
	return holder.data ? <HolderAvatar holder={holder.data} size={30} may={may} displayPicture={picture} /> : <ProfileImage id={id} src={picture} size={30} />
}

function Workspace(props: WorkspaceProps & { tenantName?: string }): React.ReactNode {
	const { me, may } = props
	const local = props.mode === 'tenant'
	const route = useAdminRoute()
	const at = local && (route.at === 'tenants' || isControl(route.at))
		? { at: may('/roster.HolderService/List') || !me ? 'holders' as const : 'you' as const, alias: null, who: null }
		: route
	const search = useAdminSearch()
	const site = useSiteSearch()

	// Keep the last tenant's screens reachable from the tenant picker.
	const [last, setLast] = useState<string | null>(null)
	const remembered = useRef(new Map<string, { search: string; site: string }>())
	const [adding, setAdding] = useState(false)
	const [actionTarget, setActionTarget] = useState<HTMLDivElement | null>(null)
	const [detailTitle, setDetailTitle] = useState<HTMLDivElement | null>(null)
	// Only the operator URL selects a tenant. The local ID also keys
	// directory state when this account cannot read the tenant alias.
	const alias = local ? (me ? uuid(me.tenant) : null) : at.alias ?? last
	if (at.alias !== null && at.alias !== last) setLast(at.alias)
	const currentFilter = filterKey(at.at, at.alias)
	useEffect(() => {
		if (at.who === null) remembered.current.set(currentFilter, { search, site })
	}, [at.who, currentFilter, search, site])
	useEffect(() => {
		setAdding(false)
	}, [at.at, at.alias, at.who])

	const mayListTenants = may('/roster.TenantService/List')
	const mayListHolders = may('/roster.HolderService/List')
	const mayListTeams = may('/roster.TeamService/List')
	const sites = at.at === 'sites'
	const teams = at.at === 'teams'
	const groups = at.at === 'groups'
	const roles = at.at === 'roles' || at.at === 'operatorRoles'
	const directory = directories[at.at]
	const detail = at.who !== null
	const hasActions = at.at === 'tenants' || (directory !== undefined && !directory.readOnly && (!detail || teams || groups))
	const backLabel = `Back to ${directory?.label ?? 'holders'}`
	const searchLabel = `Search ${directory?.label ?? 'tenants'}`
	const maySearch = directory === undefined ? mayListTenants : directory.method === undefined || may(directory.method)
	const openScreen = (screen: Screen) => goAdmin(adminPath(screen, alias), remembered.current.get(filterKey(screen, alias)))

	// UI capabilities only. The server checks each operation independently.
	const picked = alias !== null
	const settings = may('/roster.TenantService/Get') || (local && (may('/roster.TenantService/ScimProtection')
		|| ['Host', 'HostProof', 'Connection', 'MailDomain'].some(service => may(`/roster.${service}Service/List`))))
	const tabs: Tab<Screen>[] = [
		{
			at: 'tenant',
			name: local ? props.tenantName ?? 'tenant' : alias ?? 'tenant',
			ok: picked && settings,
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
	if (local) {
		tabs.push({ at: 'you', name: 'you', ok: true, lead: 'footer' })
	} else {
		tabs.unshift({ at: 'tenants', name: 'tenants', ok: mayListTenants })
		tabs.push(
			{ at: 'operators', name: 'operators', lead: 'footer', ok: mayListHolders },
			{ at: 'operatorRoles', name: 'operator roles', ok: may('/roster.RoleService/List') },
			{ at: 'operatorTrail', name: 'operator trail', ok: may('/roster.AuditService/List') },
		)
	}
	const accessible = tabs.some(tab => tab.at === at.at && tab.ok)
	return (
		<Console
			title={local ? props.tenantName ?? 'tenant' : 'roster'}
			tabs={tabs}
			at={at.at}
			onGo={openScreen}
			profileMenu={{ name: me?.effectiveProfile?.values?.displayName || me?.name || '', avatar: me && (may('/roster.HolderService/Get')
				? <SignedInAvatar id={me.id} may={may} picture={providerPicture(me.effectiveProfile)} />
				: <ProfileImage id={me.id} src={providerPicture(me.effectiveProfile)} size={30} />) }}
			who={me?.alias ?? ''}
			onSignOut={props.onSignOut}
			fillContent={at.at === 'tenants' || at.at === 'tenant' || directory !== undefined}
			topbar={at.at === 'you' ? undefined :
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
			{props.pending ? <PageSkeleton at={at.at} detail={detail} titleTarget={detailTitle} actionTarget={actionTarget} /> : !accessible ? <p className="none">Access denied</p> : <ListClock>
				{local && at.at === 'you' && me?.effectiveProfile && <PersonalProfiles id={me.id} key={uuid(me.id)} may={may} />}
				{local && at.at === 'you' && me?.connectedAppsEnabled && <ConnectedApps key={'apps-' + uuid(me.id)}
					holder={me.id} may={method => may(method) || me.own.some(pattern => covers(pattern, method))} />}
				{local && at.at === 'you' && <Personal tenant={me?.tenant} may={may} teams={me?.teams ?? []} methods={me?.methods ?? []} />}
				{props.mode === 'operator' && at.at === 'tenants' && (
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

				{props.mode === 'operator' && isControl(at.at) && me && (
					<Control key={at.at} at={at.at} tenant={me.tenant} who={at.who} may={may}
						writes={props.controlWrites} ungated={props.controlUngated} dev={props.controlDev} titleTarget={detailTitle}
						filter={detail ? remembered.current.get(currentFilter)?.search ?? search : search} actionTarget={actionTarget} />
				)}
				{!isControl(at.at) && at.at !== 'tenants' && at.at !== 'you' && alias !== null && (props.mode === 'tenant'
					? me && <TenantPages tenant={{ id: me.tenant }} writes={props.writes} may={may}
						alias={alias} at={at.at} who={at.who} detailTitleTarget={detailTitle}
						listControls={{ filter: detail ? remembered.current.get(currentFilter)?.search ?? search : search, actionTarget }} />
					: <Chosen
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
