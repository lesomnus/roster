import { fromBinary } from '@bufbuild/protobuf'
import { PatchSchema } from '#gen/patch/patch_pb.js'
import { HolderAvatar, holderLinkSelect } from '#lib/holder-avatar.js'
import { LinkButton } from '@lesomnus/nox'
import { pdid } from '@lesomnus/payday'
import { useQuery, useRow } from '@lesomnus/payday/react'
import { GroupDomain, HolderDomain, RoleDomain, SiteDomain, TeamDomain, TenantDomain } from '#gen/domains.js'
import type { Site } from '#gen/app/site_pb.js'
import { SiteService } from '#gen/app/site_svc_pb.js'
import type { Audit } from '#gen/roster/payday/audit_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { HolderService } from '#gen/roster/payday/holder_svc_pb.js'
import { NavIcon } from '#lib/console.js'
import { ref, uuid, type May } from '#lib/tenant/parts.js'
import { adminPath, adminRowLink, useTrailSearch } from './routes.js'

type Scope = { tenant: Uint8Array; may: May }

const edges: Record<string, string> = {
	binding: 'role', 'site-membership': 'site', 'team-membership': 'team',
	'group-membership': 'group', 'group-exposure': 'group',
	phone: 'holder', email: 'holder', credential: 'holder', identity: 'holder', 'api-key': 'holder',
	consent: 'holder', delegation: 'holder', badge: 'holder', relation: 'holder', session: 'holder',
}
const tenantSections: Record<string, string> = {
	host: 'hosts', 'host-proof': 'hosts', connection: 'connections', 'mail-domain': 'mail-domains',
}

// Creation patches keep immutable edges as assignments to <edge>.id. Reuse
// them for subsequent events on the same object without fetching private rows.
export function trailParents(rows: Iterable<Audit>) {
	const parents = new Map<string, Uint8Array>()
	for (const row of rows) {
		const domain = pdid.domainName(pdid.of(row.objectId) ?? row.domain)
		// The session store records mint, use and end as the session holder.
		if (domain === 'session' && /^roster\.session\.(mint|use|end)$/.test(row.action) && pdid.of(row.actorId) === HolderDomain) {
			parents.set(uuid(row.objectId), row.actorId)
			continue
		}
		const edge = edges[domain]
		if (!edge || !row.patch.length) continue
		try {
			const patch = fromBinary(PatchSchema, row.patch)
			for (const entry of patch.delta?.entries ?? []) {
				const field = entry.path?.segments[0]?.kind
				if (field?.case !== 'field' || field.value.name !== edge || entry.kind.case !== 'assign') continue
				const value = entry.kind.value.value?.kind
				if (value?.case === 'x' && pdid.domainName(pdid.of(value.value) ?? 0) === edge) {
					parents.set(uuid(row.objectId), value.value)
				}
			}
		} catch {
			// Older or pruned records can still link to the object history.
		}
	}
	return parents
}

// Holder and Site routes need aliases. Resolve unique IDs in tenant-scoped batches
// and let the links subscribe to the same normalized rows as the directory pages.
export function TrailAliases({ tenant, may, rows, parents }: Scope & { parents: Map<string, Uint8Array>; rows: Iterable<Audit> }) {
	const holders = new Map<string, Uint8Array>()
	const sites = new Map<string, Uint8Array>()
	for (const row of rows) {
		for (const [id, owner] of [[row.actorId, row.actorTenantId], [parents.get(uuid(row.objectId)) ?? row.objectId, row.tenantId]] as const) {
			if (owner.length && uuid(owner) !== uuid(tenant)) continue
			const domain = pdid.of(id)
			if (domain === HolderDomain) holders.set(uuid(id), id)
			if (domain === SiteDomain) sites.set(uuid(id), id)
		}
	}
	function batches(ids: Uint8Array[], kind: 'Holder' | 'Site') {
		if (!may(`/roster.${kind}Service/List`)) return null
		const Lookup = kind === 'Holder' ? HolderAliases : SiteAliases
		const queries = []
		for (let i = 0; i < ids.length; i += 32) {
			const batch = ids.slice(i, i + 32)
			queries.push(<Lookup key={kind + i} tenant={tenant} ids={batch} />)
		}
		return queries
	}
	return <>{batches([...holders.values()], 'Holder')}{batches([...sites.values()], 'Site')}</>
}

type LookupProps = { tenant: Uint8Array; ids: Uint8Array[] }

function aliasQuery({ tenant, ids }: LookupProps) {
	return { filters: ids.map(id => ({ tenant: ref(tenant), ref: ref(id) })), select: { alias: true }, size: ids.length }
}

function HolderAliases(props: LookupProps) {
	useQuery(HolderService.method.list, { ...aliasQuery(props), select: holderLinkSelect }, { watch: false })
	return null
}

function SiteAliases(props: LookupProps) {
	useQuery(SiteService.method.list, aliasQuery(props), { watch: false })
	return null
}

const icons: Record<string, string> = {
	holder: 'you', tenant: 'tenant', site: 'sites', team: 'teams', group: 'groups', role: 'roles',
	'group-membership': 'groups', 'team-membership': 'teams', 'site-membership': 'sites', 'group-exposure': 'groups',
	host: 'hosts', 'host-proof': 'hosts', connection: 'connections', 'mail-domain': 'maildomains', email: 'maildomains',
	binding: 'connections', relation: 'connections', link: 'connections', audit: 'trail', identity: 'you',
}
const paths: Record<string, string> = {
	system: 'M3 4h18v7H3zM3 13h18v7H3zM6 7.5h1M6 16.5h1',
	key: 'M14 14a6 6 0 1 0-4-4L3 17v4h4v-3h3v-2zM16 7h1',
	phone: 'M6 3h12v18H6zM11 18h2',
	session: 'M3 4h18v13H3zM12 17v4m-4 0h8',
	unknown: 'M12 2 3 7v10l9 5 9-5V7zM3 7l9 5 9-5m-9 5v10',
}

function ResourceIcon({ kind }: { kind: string }) {
	const icon = icons[kind]
	if (icon) return <NavIcon name={icon} />
	const path = kind === 'api-key' || kind === 'credential' ? paths.key : paths[kind]
	return <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round"
		strokeLinejoin="round" aria-hidden="true"><path d={path ?? paths.unknown} /></svg>
}

export function TrailLink({ tenant, tenantAlias, may, id, owner, field, parent, recordedDomain }: Scope & {
	tenantAlias: string | null; id: Uint8Array; owner: Uint8Array; field: 'actor' | 'object'; parent?: Uint8Array | undefined; recordedDomain?: number
}) {
	const search = useTrailSearch()
	const value = uuid(id)
	const system = field === 'actor' && value === '00000000-0000-0000-0000-000000000000'
	const resource = pdid.of(id) ?? recordedDomain
	const domain = parent ? pdid.of(parent) : resource
	const destinationId = parent ? uuid(parent) : value
	const kind = system ? 'system' : pdid.domainName(resource ?? 0)
	const holder = useRow<Holder>('roster.Holder', domain === HolderDomain ? parent ?? id : undefined)
	const site = useRow<Site>('roster.Site', domain === SiteDomain ? parent ?? id : undefined)
	if (!value) return '—'
	const local = !owner.length || uuid(owner) === uuid(tenant)
	const alias = local && (holder?.alias || site?.alias)
	function destination() {
		if (tenantAlias === null) {
			if (domain === HolderDomain && alias && may('/roster.HolderService/List')) return adminPath('operators', null, alias)
			if (domain === RoleDomain && may('/roster.RoleService/List')) return adminPath('operatorRoles', null, destinationId)
			return
		}
		if (tenantSections[kind] && may('/roster.TenantService/Get')) return adminPath('tenant', tenantAlias)
		if (kind === 'nomination' && may('/roster.NominationService/List')) return adminPath('apps', tenantAlias)
		switch (domain) {
			case HolderDomain: return alias && may('/roster.HolderService/List') && adminPath('holders', tenantAlias, alias)
			case SiteDomain: return alias && may('/roster.SiteService/List') && adminPath('sites', tenantAlias, alias)
			case GroupDomain: return may('/roster.GroupService/List') && adminPath('groups', tenantAlias, destinationId)
			case TeamDomain: return may('/roster.TeamService/List') && adminPath('teams', tenantAlias, destinationId)
			case RoleDomain: return may('/roster.RoleService/List') && adminPath('roles', tenantAlias, destinationId)
			case TenantDomain: return value === uuid(tenant) && adminPath('tenant', tenantAlias)
		}
	}
	const target = local && destination()
	const label = system ? 'System' : parent ? kind : alias || kind
	if (!target && !may('/roster.AuditService/List')) return <span title={value}>{label} {system ? '' : value.slice(0, 8)}</span>
	const link = target ? adminRowLink(target, {}, tenantSections[kind]) : adminRowLink(adminPath(tenantAlias === null ? 'operatorTrail' : 'trail', tenantAlias), { ...search, [field]: value })
	return <LinkButton {...link} variant="table" icon={resource === HolderDomain && target && holder
		? <HolderAvatar holder={holder} may={may} /> : <ResourceIcon kind={kind} />} className="alias-name-link"
		title={target ? `${kind} · ${value}` : `Filter by ${field} · ${value}`}
		detail={system ? undefined : <small className="mono">{value.slice(0, 8)}…{value.slice(-4)}</small>}>
		{label}
	</LinkButton>
}
