import { tenantConsole } from './runtime.js'
import { EraseIcon } from '@lesomnus/nox/icons/semantic'
import type { SiteFilter } from './site-filter.js'
import { column } from '#lib/list-columns.js'
import { HolderAvatar, holderLinkSelect } from '#lib/holder-avatar.js'
import { ListTime } from '#lib/list-time.js'
import { PageSkeleton } from './page-skeleton.js'
import { ActionMenu, Button, Card, CardActions, Checkbox, Dialog, FormField, MenuGroupLabel, ScrollArea, SectionColumn, SectionGroup, SectionHeading, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableScrollArea, TableSection, ValueMenu, useRangeSelection, type ValueOption } from '@lesomnus/nox'
import { useCall, useQuery, useRow } from '@lesomnus/payday/react'
import { useLocation } from '@tanstack/react-router'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'

import type { Connection } from '#gen/app/connection_pb.js'
import { ConnectionService } from '#gen/app/connection_svc_pb.js'
import { GroupService } from '#gen/app/group_svc_pb.js'
import type { Host } from '#gen/app/host_pb.js'
import { HostService, MailDomainService } from '#gen/app/host_svc_pb.js'
import { NominationService } from '#gen/app/nomination_svc_pb.js'
import type { Binding, Role } from '#gen/app/role_pb.js'
import { RoleService } from '#gen/app/role_svc_pb.js'
import type { Site } from '#gen/app/site_pb.js'
import { SiteService } from '#gen/app/site_svc_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { AliasNameLink } from '#lib/alias-table.js'
import { Failed } from '#lib/console.js'
import { ErrorPopover, Input, Textarea } from '#lib/presentation.js'
import { useAccessList } from '#lib/tenant/holder-access.js'
import { SiteAdd } from '#lib/tenant/sites.js'
import { by, bytesOf, ref, said, uuid, type May } from '#lib/tenant/parts.js'
import { RoleBindings } from '#lib/tenant/roles.js'
import { KEPT, SecretField, secretOf, secretSaid } from '#lib/tenant/secret.js'
import { ConnectionAdd, type ConnectionDraft } from './connection-add.js'
import { DetailTitle } from './detail-title.js'
import { Directory, DirectoryDate, DirectoryValue, type DirectoryControls } from './directory.js'
import { IssuerLogo } from './issuer-logo.js'
import { adminPath, adminRowLink } from './routes.js'

type Scope = DirectoryControls & { tenant: Uint8Array; may: May }
type TenantScope = Pick<Scope, 'tenant' | 'may'>

const read = (data: FormData, name: string) => String(data.get(name) ?? '').trim()
const words = (data: FormData, name: string) => read(data, name).split(/[\s,]+/).filter(Boolean)

function Picker({ name, label, options, initial = '', loading }: {
	name: string; label: string; options: ValueOption[]; initial?: string; loading?: boolean
}): ReactNode {
	const [value, setValue] = useState(initial)
	return <FormField label={label}>
		<ValueMenu label={label} value={value}
			options={options} searchable={options.length > 6} header={loading && <MenuGroupLabel role="status">Loading…</MenuGroupLabel>} choose={setValue} />
		<input type="hidden" name={name} value={value} />
	</FormField>
}

function TenantDirectoryHeading({ section, title, actions }: {
	section: 'hosts' | 'connections' | 'mail-domains'
	title: string
	actions: ReactNode
}): ReactNode {
	const header = useRef<HTMLElement>(null)
	const linkedHere = useLocation({ select: (location) => location.hash === section })
	useEffect(() => {
		if (linkedHere) header.current?.scrollIntoView({ block: 'start' })
	}, [linkedHere])
	return <SectionHeading id={section} ref={header} className="tenant-directory-toolbar" title={title} actions={actions} />
}

function HostFacts({ host, showDescription = false }: { host: Host; showDescription?: boolean }): ReactNode {
	return <dl className="directory-facts">
		{showDescription && <><dt>Description</dt><dd>{host.desc || '—'}</dd></>}
		<dt>Proof</dt><dd>{host.dateProved === undefined ? 'Written' : 'Proved'}</dd>
		<dt>Created</dt><dd><DirectoryDate value={host.dateCreated} /></dd>
	</dl>
}

export function TenantDomains({ tenant, may }: TenantScope): ReactNode {
	const [provider, setProvider] = useState<string>()
	const mayListHosts = may('/roster.HostService/List')
	const mayListConnections = may('/roster.ConnectionService/List')
	const mayListMailDomains = may('/roster.MailDomainService/List')
	if (!mayListHosts && !mayListConnections && !mayListMailDomains) return null

	return <SectionColumn className="tenant-detail-domains" role="group" aria-label="Tenant domains">
		{mayListHosts && <HostsDirectory tenant={tenant} may={may} />}
		{mayListConnections && <ConnectionsDirectory tenant={tenant} may={may} highlightedProvider={provider} />}
		{mayListMailDomains && <MailDomainsDirectory tenant={tenant} may={may} onProviderHover={setProvider} />}
	</SectionColumn>
}

function HostsDirectory({ tenant, may }: TenantScope): ReactNode {
	const add = useCall(HostService.method.add)
	const update = useCall(HostService.method.update)
	const erase = useCall(HostService.method.erase)
	return <Directory selectable={false} actionTarget={null} label="Hosts" singular="Host" method={HostService.method.list}
		sectionHeader={(actions) => <TenantDirectoryHeading section="hosts" title="Hosts" actions={actions} />}
		input={(after) => ({ ...by(tenant), after, reverse: true })} name={(row) => ({ name: row.name })}
		card={({ name, dateProved }) => {
			const isAddress = name.includes(':') || /^(?:\d+\.){3}\d+$/.test(name)
			const dot = isAddress ? -1 : name.indexOf('.')
			return {
				title: dot < 0 ? name : name.slice(0, dot),
				subtitle: dot < 0 ? undefined : name.slice(dot),
				verified: dateProved === undefined ? undefined : 'Verified',
			}
		}}
		details={(row) => ({ title: row.name, body: <HostFacts host={row} showDescription /> })}
		add={{ title: 'Add host', enabled: may('/roster.HostService/Add'), fields: <>
			<Input name="name" label="Name" required /><Input name="desc" label="Description" />
		</>, submit: (data) => add.call({ tenant: ref(tenant), name: read(data, 'name'), desc: read(data, 'desc') }) }}
		edit={{ enabled: may('/roster.HostService/Update'), form: (row) => ({
			title: `Edit ${row.name}`, confirm: 'Save', fields: <>
				<HostFacts host={row} />
				<Input name="desc" label="Description" defaultValue={row.desc} />
			</>,
			submit: (data) => update.call({ ref: ref(row.id), dateUpdated: row.dateUpdated, desc: read(data, 'desc') }),
		}) }} erase={{ enabled: may('/roster.HostService/Erase'), run: (row) => erase.call(ref(row.id)) }} />
}

// ConnectionFields is a connection's form at the admin console, where the
// operator may write a reference to a secret of the deployment's as well as
// type one for the connection to keep -- one or the other, which the server
// holds. The secret is never filled in from the row (`#lib/tenant/secret`), and
// a row that keeps one draws no reference: `roster:kept` is roster's own word,
// and nobody's to write.
function ConnectionFields({ row, draft }: { row?: Connection; draft?: ConnectionDraft }): ReactNode {
	return <>
		{row === undefined && <Input name="name" label="Name" required defaultValue={draft?.name}
			pattern={draft?.name === undefined ? undefined : '[a-z][a-z0-9]*(?:-[a-z0-9]+)*'}
			title={draft?.name === undefined ? undefined : 'Use lowercase letters, digits and single hyphens, starting with a letter.'} />}
		<Input name="issuer" label="Issuer" defaultValue={row?.issuer} value={draft?.issuer}
			onChange={draft && ((event) => draft.onIssuerChange(event.currentTarget.value))} required />
		{row?.secretRef === KEPT && <p className="note">To change the issuer, type its client secret again below.</p>}
		<Input name="client_id" label="Client ID" defaultValue={row?.clientId} required />
		<Input name="scopes" label="Scopes beyond openid" defaultValue={row?.scopes.join(' ') ?? draft?.scopes} />
		<SecretField label="Client secret" secretRef={row?.secretRef ?? ''} />
		{!tenantConsole && <Input name="secret_ref" label="Secret reference" placeholder="env:NAME, or a secret typed above" defaultValue={named(row)} />}
		<Picker name="subject_claim" label="Subject claim" initial={row?.subjectClaim ?? draft?.subjectClaim ?? ''}
			options={[{ value: '', label: 'sub' }, { value: 'oid', label: 'oid (Entra)' }]} />
		<Input name="desc" label="Description" defaultValue={row?.desc} />
	</>
}

// named is the reference a row's form begins with: the deployment's, and none
// where the connection keeps its secret.
function named(row?: Connection): string {
	return row === undefined || row.secretRef === KEPT ? '' : row.secretRef
}

// connectionFields is what the form says. The reference is sent where it
// changed, so that a row that names `env:…` and is sent back with a secret
// typed is the secret replacing it, and not the two side by side; and one that
// keeps a secret, saved with neither typed, goes on keeping it.
function connectionFields(data: FormData, row?: Connection) {
	const secretRef = read(data, 'secret_ref')
	return {
		issuer: read(data, 'issuer'), clientId: read(data, 'client_id'), scopes: words(data, 'scopes'),
		...secretOf(data), ...(tenantConsole || (row !== undefined && secretRef === named(row)) ? {} : { secretRef }),
		subjectClaim: read(data, 'subject_claim'), desc: read(data, 'desc'),
	}
}

function ConnectionsDirectory({ tenant, may, highlightedProvider }: TenantScope & { highlightedProvider: string | undefined }): ReactNode {
	const add = useCall(ConnectionService.method.add)
	const update = useCall(ConnectionService.method.update)
	const erase = useCall(ConnectionService.method.erase)
	return <Directory selectable={false} actionTarget={null} label="Connections" singular="Connection" method={ConnectionService.method.list}
		sectionHeader={() => <TenantDirectoryHeading section="connections" title="Connections" actions={
			<ConnectionAdd enabled={may('/roster.ConnectionService/Add')} fields={(draft) => <ConnectionFields draft={draft} />}
				submit={(data) => add.call({ tenant: ref(tenant), name: read(data, 'name'), ...connectionFields(data) })} />
		} />}
		input={(after) => ({ ...by(tenant), after, reverse: true })} name={(row) => ({ name: row.name })}
		cardShape="square" highlightedCard={highlightedProvider} card={({ issuer }) => ({ leading: <IssuerLogo issuer={issuer} /> })}
		details={(row) => ({ title: row.name, body: <dl className="directory-facts">
			<dt>Issuer</dt><dd>{row.issuer}</dd>
			<dt>Client ID</dt><dd>{row.clientId}</dd>
			<dt>Scopes</dt><dd>{row.scopes.join(' ') || '—'}</dd>
			<dt>Subject claim</dt><dd>{row.subjectClaim || 'sub'}</dd>
			<dt>Client secret</dt><dd>{secretSaid(row.secretRef) || '—'}</dd>
			<dt>Description</dt><dd>{row.desc || '—'}</dd>
		</dl> })}
		edit={{ enabled: may('/roster.ConnectionService/Update'), form: (row) => ({
			title: `Edit ${row.name}`, confirm: 'Save', fields: <ConnectionFields row={row} />,
			submit: (data) => update.call({ ref: ref(row.id), dateUpdated: row.dateUpdated, ...connectionFields(data, row) }),
		}) }} more={[{
			label: 'Take the secret away', enabled: (row) => may('/roster.ConnectionService/Update') && row.secretRef !== '',
			form: (row) => ({
				title: `Take the secret of ${row.name} away`, confirm: 'Take away', danger: true,
				fields: <p>{row.secretRef === KEPT
					? 'The secret this connection keeps is erased, and it is sent to its provider no more.'
					: `The connection names ${row.secretRef} no more, and sends its provider no secret.`}</p>,
				submit: () => update.call({ ref: ref(row.id), dateUpdated: row.dateUpdated, secretRef: '' }),
			}),
		}]} erase={{ enabled: may('/roster.ConnectionService/Erase'), run: (row) => erase.call(ref(row.id)) }} />
}

function ProviderPicker({ tenant, may, value = '' }: TenantScope & { value?: string }): ReactNode {
	const providers = useAccessList(ConnectionService.method.list, {
		...by(tenant), select: { name: true, issuer: true },
	}, may('/roster.ConnectionService/List'))
	const issuers = new Map(providers.items.map(({ name, issuer }) => [name, issuer]))
	if (value !== '' && !issuers.has(value)) issuers.set(value, '')
	return <>{providers.subscriptions}<Picker name="provider" label="Provider" initial={value} loading={providers.pending}
		options={[{ value: '', label: 'Unrouted' }, ...[...issuers].map(([name, issuer]) => ({
			value: name, label: name, icon: issuer ? <IssuerLogo issuer={issuer} /> : undefined,
		}))]} /></>
}

function MailDomainsDirectory({ tenant, may, onProviderHover }: TenantScope & { onProviderHover: (provider: string | undefined) => void }): ReactNode {
	const add = useCall(MailDomainService.method.add)
	const update = useCall(MailDomainService.method.update)
	const erase = useCall(MailDomainService.method.erase)
	return <Directory selectable={false} actionTarget={null} label="Mail domains" singular="Mail domain" method={MailDomainService.method.list}
		sectionHeader={(actions) => <TenantDirectoryHeading section="mail-domains" title="Mail domains" actions={actions} />}
		input={(after) => ({ ...by(tenant), after, reverse: true })} name={(row) => ({ name: row.name })}
		onRowHover={(row) => onProviderHover(row?.provider || undefined)}
		columns={[
			{ field: 'Provider', width: 104, cell: ({ provider }) => <DirectoryValue value={provider || 'Unrouted'} /> },
			{ field: 'Description', width: 100, grow: true, cell: ({ desc }) => <DirectoryValue value={desc} /> },
			{ field: 'Created', width: 160, cell: ({ dateCreated }) => <ListTime value={dateCreated} /> },
		]} add={{ title: 'Add mail domain', enabled: may('/roster.MailDomainService/Add'), fields: <>
			<Input name="name" label="Domain" required /><ProviderPicker tenant={tenant} may={may} /><Input name="desc" label="Description" />
		</>, submit: (data) => add.call({ tenant: ref(tenant), name: read(data, 'name').replace(/^@/, ''), provider: read(data, 'provider'), desc: read(data, 'desc') }) }}
		edit={{ enabled: may('/roster.MailDomainService/Update'), form: (row) => ({
			title: `Edit ${row.name}`, confirm: 'Save', fields: <>
				<ProviderPicker tenant={tenant} may={may} value={row.provider} /><Input name="desc" label="Description" defaultValue={row.desc} />
			</>, submit: (data) => update.call({ ref: ref(row.id), dateUpdated: row.dateUpdated, provider: read(data, 'provider'), desc: read(data, 'desc') }),
		}) }} erase={{ enabled: may('/roster.MailDomainService/Erase'), run: (row) => erase.call(ref(row.id)) }} />
}

function HolderLink({ id, tenantAlias, may }: { id: Uint8Array | undefined; tenantAlias: string; may: May }): ReactNode {
	const holder = useRow<Holder>('roster.Holder', id)
	if (!holder?.alias || !may('/roster.HolderService/List')) return holder?.name || holder?.alias || uuid(id) || '—'
	return <AliasNameLink {...adminRowLink(adminPath('holders', tenantAlias, holder.alias))} icon={<HolderAvatar holder={holder} may={may} />} name={holder.name} alias={holder.alias} arrow="up-right" />
}

export function AppsDirectory({ tenant, tenantAlias, may, ...controls }: Scope & { tenantAlias: string }): ReactNode {
	const erase = useCall(NominationService.method.erase)
	return <Directory {...controls} label="Apps" singular="App" method={NominationService.method.list}
		input={(after) => ({ ...by(tenant), after, reverse: true, select: { name: true, labels: true, borrowerId: true, actsAs: holderLinkSelect, dateCreated: true } })}
		name={(row) => ({ name: row.name || uuid(row.borrowerId) })} match={(row) => `${row.name} ${uuid(row.borrowerId)}`} columns={[
			{ ...column.actsAs, cell: ({ actsAs }) => <HolderLink id={actsAs?.id} tenantAlias={tenantAlias} may={may} /> },
			{ ...column.created, cell: ({ dateCreated }) => <ListTime value={dateCreated} /> },
			{ ...column.source, cell: ({ labels }) => labels['roster.declared'] === undefined ? 'Installed' :
				<span title={labels['roster.declared']}>Declared</span> },
		]} erase={{ enabled: may('/roster.NominationService/Erase'), allowed: ({ labels }) => labels['roster.declared'] === undefined,
			label: 'End nomination', description: 'The app will stop acting through this nomination. Tenant keys have their own lifetime.',
			run: (row) => erase.call(ref(row.id)) }} />
}

function SiteLabel({ id, tenantAlias }: { id: Uint8Array | undefined; tenantAlias?: string | undefined }): ReactNode {
	const site = useRow<Site>('roster.Site', id)
	if (id === undefined) return 'Tenant-wide'
	const name = site?.name || site?.alias || uuid(id).slice(0, 8)
	if (!tenantAlias || !site?.alias) return name
	return <AliasNameLink {...adminRowLink(adminPath('sites', tenantAlias, site.alias))}
		name={name} alias={site.name ? site.alias : ''} arrow="up-right" icon={
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"
				strokeLinecap="round" strokeLinejoin="round" role="img" aria-label="Site">
				<path d="M4 21V5h10v16m0-11h6v11M7 9h4m-4 4h4m-4 4h4M2 21h20" />
			</svg>
		} />
}

export function GroupsDirectory({ tenant, tenantAlias, may, siteFilter, ...controls }: Scope & { tenantAlias: string; siteFilter: SiteFilter }): ReactNode {
	const add = useCall(GroupService.method.add)
	const erase = useCall(GroupService.method.erase)
	const siteTenant = may('/roster.SiteService/List') ? tenantAlias : undefined
	return <Directory {...controls} label="Groups" singular="Group" method={GroupService.method.list}
		include={siteFilter.includes} input={(after) => ({ filters: siteFilter.filters, after, reverse: true, select: { alias: true, name: true, desc: true,
			dateCreated: true, site: { alias: true, name: true } } })}
		name={(row) => ({ name: row.name || row.alias, alias: row.name ? row.alias : '' })}
		link={(row) => adminRowLink(adminPath('groups', tenantAlias, uuid(row.id)))}
		match={({ name, alias, desc }) => `${name} ${alias} ${desc}`} columns={[
			{ ...column.site, header: siteFilter.header, onFilter: siteFilter.onFilter, cell: ({ site }) => <SiteLabel id={site?.id} tenantAlias={siteTenant} /> },
			{ ...column.description, cell: ({ desc }) => <DirectoryValue value={desc} /> },
			{ ...column.created, cell: ({ dateCreated }) => <ListTime value={dateCreated} /> },
		]} add={{ title: 'Add group', enabled: may('/roster.GroupService/Add'), fields: <>
			<Input name="name" label="Name" /><Input name="alias" label="Alias" required /><Input name="desc" label="Description" />
		</>, submit: (data) => add.call({ tenant: ref(tenant), name: read(data, 'name'), alias: read(data, 'alias'), desc: read(data, 'desc') }) }}
		erase={{ enabled: may('/roster.GroupService/Erase'), run: (row) => erase.call(ref(row.id)) }} />
}

function RoleSitePicker({ tenant, may }: { tenant: Uint8Array; may: May }): ReactNode {
	const sites = useAccessList(SiteService.method.list, { ...by(tenant), select: { name: true, alias: true } }, may('/roster.SiteService/List'))
	return <>{sites.subscriptions}<Picker name="site" label="Site" loading={sites.pending} options={[
		{ value: '', label: 'Tenant-wide' }, ...sites.items.map(({ id, name, alias }) => ({ value: uuid(id), label: name || alias, searchText: alias })),
	]} /></>
}

type RoleDetailScope = { tenant: Uint8Array; tenantAlias: string | null; may: May; titleTarget: HTMLElement | null }

export function RoleDetailPage({ id, ...scope }: RoleDetailScope & { id: string }): ReactNode {
	const role = bytesOf(id)
	return role === undefined ? <p className="none">Role not found</p> : <RoleDetailContent {...scope} id={role} />
}

function RoleDetailContent({ id, tenant, tenantAlias, may, titleTarget }: RoleDetailScope & { id: Uint8Array }): ReactNode {
	const result = useQuery(RoleService.method.list, {
		filters: [{ tenant: ref(tenant), ref: ref(id) }], size: 1, select: { name: true, alias: true, desc: true, labels: true, dateUpdated: true, methods: true },
	})
	const patch = useCall(RoleService.method.patch)
	const current = useRow<Role>('roster.Role', id)
	if (result.state === 'pending') return <PageSkeleton at="roles" detail titleTarget={titleTarget} />
	if (result.state === 'error') return <Failed at={result.error} />
	const row = result.data?.items[0]
	if (row === undefined) return <p className="none">Role not found</p>
	const role = current ?? row
	return <>
		{titleTarget !== null && createPortal(
			<DetailTitle kind="Role" resource={role} saving={patch.state === 'pending'}
				canEdit={may('/roster.RoleService/Patch') && role.labels['roster.declared'] === undefined}
				onSave={details => patch.call({ ref: ref(id), ...details })} />, titleTarget,
		)}
		<ScrollArea className="role-detail-scroll" contentClassName="role-detail-content" scrollbarLabel="Scroll role details">
			<RoleDetails role={role} tenant={tenant} tenantAlias={tenantAlias} may={may} />
		</ScrollArea>
	</>
}

function BindingEntity({ binding, tenantAlias, may }: { binding: Binding; tenantAlias: string | null; may: May }): ReactNode {
	const edge = binding.group ?? binding.holder
	const kind = binding.group === undefined ? 'Holder' : 'Group'
	const entity = useRow<NonNullable<typeof edge>>(`roster.${kind}`, edge?.id) ?? edge
	if (entity === undefined) return '—'

	const id = uuid(entity.id)
	const name = entity.name || entity.alias || id.slice(0, 8)
	const target = kind === 'Holder' ? entity.alias : id
	if (!target || (tenantAlias === null && kind === 'Group') || !may(`/roster.${kind}Service/List`)) return <span>{kind} {name}</span>

	const icon = entity.$typeName === 'roster.Holder'
		? <HolderAvatar holder={entity} may={may} label="Holder" />
		: <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"
			strokeLinecap="round" strokeLinejoin="round" role="img" aria-label={kind}>
			<path d="M3 8h7l2 3h9v10H3zM3 8V4h7l2 3h9v4" />
		</svg>
	return <AliasNameLink {...adminRowLink(adminPath(tenantAlias === null ? 'operators' : kind === 'Holder' ? 'holders' : 'groups', tenantAlias, target))}
		name={name} alias={entity.name ? entity.alias : ''} icon={icon} arrow="up-right" />
}

function RoleDetails({ role, tenant, tenantAlias, may }: { role: Role; tenant: Uint8Array; tenantAlias: string | null; may: May }): ReactNode {
	const widen = useCall(RoleService.method.widen)
	const narrow = useCall(RoleService.method.narrow)
	const [error, setError] = useState<{ anchor: HTMLElement; message: string }>()
	const [selected, setSelected] = useState(() => new Set<string>())
	const [confirming, setConfirming] = useState(false)
	const cancel = useRef<HTMLButtonElement>(null)
	const selection = useRangeSelection({ items: role.methods, selected, onSelectionChange: setSelected })
	const checked = role.methods.filter((method) => selected.has(method))
	const canRemove = may('/roster.RoleService/Narrow')
	const removing = narrow.state === 'pending'
	const close = () => { if (!removing) setConfirming(false) }

	function remove(anchor: HTMLElement) {
		if (!canRemove || removing || checked.length === 0) return
		setError(undefined)
		void narrow.call({ ref: ref(role.id), methods: checked }).then((updated) => {
			setSelected((previous) => new Set(updated.methods.filter((method) => previous.has(method))))
			setConfirming(false)
		}).catch((failure: unknown) => setError({ anchor, message: said(failure) }))
	}

	return <SectionGroup columns={2} collapseAt={720} reverseOnCollapse className="role-detail-columns" role="group" aria-label="Role details">
		<RoleBindings tenant={tenant} role={role} may={may} heading="Bindings"
			entityCell={(binding) => <BindingEntity binding={binding} tenantAlias={tenantAlias} may={may} />} />
		<TableSection fillHeight aria-label="Methods">
			<SectionHeading title="Methods" titleAs="h5" actions={<>
				<SiteAdd title="Add methods" disabled={!may('/roster.RoleService/Widen')}
					submit={(data) => widen.call({ ref: ref(role.id), methods: words(data, 'methods') })}>
					<Textarea name="methods" aria-label="Methods" rows={4} required />
				</SiteAdd>
				<ActionMenu label="Method actions" triggerClassName="site-directory-button" items={[{
					label: 'Erase', danger: true, disabled: !canRemove || removing || checked.length === 0,
					icon: <EraseIcon />,
					run: () => { setError(undefined); setConfirming(true) },
				}]} />
			</>} />
			<TableScrollArea horizontalScrollbar={false} scrollbarLabel="Scroll methods">
				<Table {...selection.getContainerProps()} aria-label="Role methods">
					<colgroup><col className="site-directory-select-column" /><col /></colgroup>
					<TableHeader><TableRow>
						<TableHead className="table-select-cell"><Checkbox aria-label="Select all listed methods" {...selection.getSelectAllProps()} /></TableHead>
						<TableHead>Method</TableHead>
					</TableRow></TableHeader>
					<TableBody>
						{role.methods.map((method) => <TableRow key={method} selected={selected.has(method)}>
							<TableCell className="table-select-cell"><Checkbox aria-label={`Select ${method}`} {...selection.getCheckboxProps(method)} /></TableCell>
							<TableCell><code>{method}</code></TableCell>
						</TableRow>)}
						{role.methods.length === 0 && <TableRow><TableCell colSpan={2} className="none">No methods</TableCell></TableRow>}
					</TableBody>
				</Table>
			</TableScrollArea>
			<Dialog open={confirming} onClose={close} onClosed={() => setError(undefined)} dismissible={!removing}
				frame={false} initialFocus={cancel} aria-label="Erase methods">
				<Card title="Erase methods" close={close} closeLabel="Close" closeDisabled={removing} footer={<CardActions>
					<Button ref={cancel} type="button" onClick={close} disabled={removing}>Cancel</Button>
					<Button type="button" className="danger" loading={removing} disabled={!canRemove || removing || checked.length === 0}
						onClick={(event) => remove(event.currentTarget)}>Erase</Button>
				</CardActions>}>
					<p>Erase the selected methods from this role? Methods covered by a selected wildcard will also be erased.</p>
					{confirming && <ErrorPopover anchor={error?.anchor ?? null} message={error?.message ?? null} onDismiss={() => setError(undefined)} />}
				</Card>
			</Dialog>
		</TableSection>
	</SectionGroup>
}

export function RolesDirectory({ tenant, tenantAlias, may, siteFilter, ...controls }: Scope & { tenantAlias: string | null; siteFilter: SiteFilter }): ReactNode {
	const add = useCall(RoleService.method.add)
	const erase = useCall(RoleService.method.erase)
	const siteTenant = may('/roster.SiteService/List') ? tenantAlias ?? undefined : undefined
	return <Directory {...controls} label="Roles" singular="Role" method={RoleService.method.list}
		include={siteFilter.includes} input={(after) => ({ filters: siteFilter.filters, after, reverse: true, select: { alias: true, name: true, desc: true, methods: true,
			dateCreated: true, site: { alias: true, name: true } } })}
		name={({ name, alias }) => ({ name, alias })}
		link={(row) => ({ ...adminRowLink(adminPath(tenantAlias === null ? 'operatorRoles' : 'roles', tenantAlias, uuid(row.id))), emptyName: '-' })}
		match={({ name, alias, desc, methods }) => `${name} ${alias} ${desc} ${methods.join(' ')}`} columns={[
			{ ...column.site, header: siteFilter.header, onFilter: siteFilter.onFilter, width: 168, cell: ({ site }) => <SiteLabel id={site?.id} tenantAlias={siteTenant} /> },
			{ ...column.methods, cell: ({ methods }) => <span className="directory-method-summary">
				<DirectoryValue value={methods[0] ?? ''} />{methods.length > 1 && <small>+{methods.length - 1}</small>}
			</span> },
			{ ...column.description, width: 240, cell: ({ desc }) => <DirectoryValue value={desc} /> },
		]} add={{ title: 'Add role', enabled: may('/roster.RoleService/Add'), fields: <>
			<Input name="name" label="Name" /><Input name="alias" label="Alias" required /><RoleSitePicker tenant={tenant} may={may} />
			<Textarea name="methods" aria-label="Methods" rows={4} required /><Input name="desc" label="Description" />
		</>, submit: (data) => {
			const site = bytesOf(read(data, 'site'))
			return add.call({ tenant: ref(tenant), name: read(data, 'name'), alias: read(data, 'alias'), desc: read(data, 'desc'),
				methods: words(data, 'methods'), ...(site === undefined ? {} : { site: ref(site) }) })
		} }}
		erase={{ enabled: may('/roster.RoleService/Erase'), run: (row) => erase.call(ref(row.id)) }} />
}
