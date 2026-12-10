import { ActionMenu, Button, Card, CardActions, Checkbox, Dialog, FindBar, FindBarControls, FindBarIcon, FindBarInput, FormField, MenuGroupLabel, ScrollArea, SectionGroup, SectionHeading, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableScrollArea, TableSection, ValueMenu, useRangeSelection, type ValueOption } from '@lesomnus/nox'
import { useCall, useQuery, useRow } from '@lesomnus/payday/react'
import { useLocation } from '@tanstack/react-router'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'

import type { Connection } from '#gen/app/connection_pb.js'
import { ConnectionService } from '#gen/app/connection_svc_pb.js'
import { GroupService } from '#gen/app/group_svc_pb.js'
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
import { HostClaims } from '#lib/tenant/hosts.js'
import { SiteAdd } from '#lib/tenant/sites.js'
import { by, bytesOf, ref, said, uuid, type May } from '#lib/tenant/parts.js'
import { RoleBindings } from '#lib/tenant/roles.js'
import { KEPT, SecretField, secretOf, secretSaid } from '#lib/tenant/secret.js'
import { Directory, DirectoryDate, DirectoryValue, type DirectoryControls } from './directory.js'
import { adminPath, adminRowLink, setAdminSearch, useConnectionSearch, useMailDomainSearch } from './routes.js'

type Scope = DirectoryControls & { tenant: Uint8Array; may: May }

const read = (data: FormData, name: string) => String(data.get(name) ?? '').trim()
const words = (data: FormData, name: string) => read(data, name).split(/[\s,]+/).filter(Boolean)

function Picker({ name, label, options, initial = '', loading }: {
	name: string; label: string; options: ValueOption[]; initial?: string; loading?: boolean
}): ReactNode {
	const [value, setValue] = useState(initial)
	return <FormField label={label}>
		<ValueMenu label={label} value={value} display={options.find((option) => option.value === value)?.label ?? value}
			options={options} searchable={options.length > 6} header={loading && <MenuGroupLabel role="status">Loading…</MenuGroupLabel>} choose={setValue} />
		<input type="hidden" name={name} value={value} />
	</FormField>
}

function TenantDirectoryHeading({ section, title, filter, onSearch, actions }: {
	section: 'hosts' | 'connections' | 'mail-domains'
	title: string
	filter: string
	onSearch: (value: string) => void
	actions: ReactNode
}): ReactNode {
	const header = useRef<HTMLElement>(null)
	const linkedHere = useLocation({ select: (location) => location.hash === section })
	useEffect(() => {
		if (linkedHere) header.current?.scrollIntoView({ block: 'start' })
	}, [linkedHere])
	return <SectionHeading id={section} ref={header} className="tenant-directory-toolbar" title={title} actions={<>
		<FindBar className="console-search">
			<FindBarControls className="console-search-controls">
				<FindBarIcon />
				<FindBarInput className="console-search-input" aria-label={`Search ${title.toLowerCase()}`} placeholder={`Search ${title.toLowerCase()}`}
					value={filter} onChange={(event) => onSearch(event.currentTarget.value)} />
			</FindBarControls>
		</FindBar>
		<div className="site-directory-actions">{actions}</div>
	</>} />
}

export function HostsDirectory({ tenant, may, filter }: Omit<Scope, 'actionTarget'>): ReactNode {
	const add = useCall(HostService.method.add)
	const update = useCall(HostService.method.update)
	const erase = useCall(HostService.method.erase)
	return <Directory filter={filter} actionTarget={null} label="Hosts" singular="Host" method={HostService.method.list}
		sectionHeader={(actions) => <TenantDirectoryHeading section="hosts" title="Hosts" filter={filter} onSearch={setAdminSearch} actions={actions} />}
		input={(after) => ({ ...by(tenant), after, reverse: true })} name={(row) => ({ name: row.name })}
		match={({ name, desc }) => `${name} ${desc}`} columns={[
			{ field: 'desc', width: 100, grow: true, cell: ({ desc }) => <DirectoryValue value={desc} /> },
			{ field: 'proof', width: 80, cell: ({ dateProved }) => dateProved === undefined ? 'Written' : 'Proved' },
			{ field: 'date_created', width: 116, cell: ({ dateCreated }) => <DirectoryDate value={dateCreated} /> },
		]} add={{ title: 'Add host', enabled: may('/roster.HostService/Add'), fields: <>
			<Input name="name" label="Name" required /><Input name="desc" label="Description" />
		</>, submit: (data) => add.call({ tenant: ref(tenant), name: read(data, 'name'), desc: read(data, 'desc') }) }}
		edit={{ enabled: may('/roster.HostService/Update'), form: (row) => ({
			title: `Edit ${row.name}`, confirm: 'Save', fields: <Input name="desc" label="Description" defaultValue={row.desc} />,
			submit: (data) => update.call({ ref: ref(row.id), dateUpdated: row.dateUpdated, desc: read(data, 'desc') }),
		}) }} erase={{ enabled: may('/roster.HostService/Erase'), run: (row) => erase.call(ref(row.id)) }}
		extra={{ title: 'Host proofs', body: <HostClaims tenant={tenant} may={may} /> }} />
}

// ConnectionFields is a connection's form at the admin console, where the
// operator may write a reference to a secret of the deployment's as well as
// type one for the connection to keep -- one or the other, which the server
// holds. The secret is never filled in from the row (`#lib/tenant/secret`), and
// a row that keeps one draws no reference: `roster:kept` is roster's own word,
// and nobody's to write.
function ConnectionFields({ row }: { row?: Connection }): ReactNode {
	return <>
		{row === undefined && <Input name="name" label="Name" required />}
		<Input name="issuer" label="Issuer" defaultValue={row?.issuer} required />
		{row?.secretRef === KEPT && <p className="note">To change the issuer, type its client secret again below.</p>}
		<Input name="client_id" label="Client ID" defaultValue={row?.clientId} required />
		<Input name="scopes" label="Scopes beyond openid" defaultValue={row?.scopes.join(' ')} />
		<SecretField label="Client secret" secretRef={row?.secretRef ?? ''} />
		<Input name="secret_ref" label="Secret reference" placeholder="env:NAME, or a secret typed above" defaultValue={named(row)} />
		<Picker name="subject_claim" label="Subject claim" initial={row?.subjectClaim ?? ''}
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
		...secretOf(data), ...(row !== undefined && secretRef === named(row) ? {} : { secretRef }),
		subjectClaim: read(data, 'subject_claim'), desc: read(data, 'desc'),
	}
}

export function ConnectionsDirectory({ tenant, may }: Pick<Scope, 'tenant' | 'may'>): ReactNode {
	const add = useCall(ConnectionService.method.add)
	const update = useCall(ConnectionService.method.update)
	const erase = useCall(ConnectionService.method.erase)
	const filter = useConnectionSearch()
	return <Directory filter={filter} actionTarget={null} label="Connections" singular="Connection" method={ConnectionService.method.list}
		sectionHeader={(actions) => <TenantDirectoryHeading section="connections" title="Connections" filter={filter}
			onSearch={(value) => setAdminSearch(value, 'connectionQ')} actions={actions} />}
		input={(after) => ({ ...by(tenant), after, reverse: true })} name={(row) => ({ name: row.name })}
		match={({ name, issuer, clientId, desc }) => `${name} ${issuer} ${clientId} ${desc}`} columns={[
			{ field: 'issuer', width: 260, grow: true, cell: ({ issuer }) => <DirectoryValue value={issuer} /> },
			{ field: 'client_id', width: 180, cell: ({ clientId }) => <DirectoryValue value={clientId} /> },
			{ field: 'scopes', width: 144, cell: ({ scopes }) => <DirectoryValue value={scopes.join(' ')} /> },
			{ field: 'subject_claim', width: 112, cell: ({ subjectClaim }) => subjectClaim || 'sub' },
			{ field: 'secret', width: 168, cell: ({ secretRef }) => <DirectoryValue value={secretSaid(secretRef)} /> },
		]} add={{ title: 'Add provider', enabled: may('/roster.ConnectionService/Add'), fields: <ConnectionFields />,
			submit: (data) => add.call({ tenant: ref(tenant), name: read(data, 'name'), ...connectionFields(data) }) }}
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

function ProviderPicker({ tenant, may, value = '' }: { tenant: Uint8Array; may: May; value?: string }): ReactNode {
	const providers = useAccessList(ConnectionService.method.list, { ...by(tenant), select: { name: true } }, may('/roster.ConnectionService/List'))
	const names = new Set(providers.items.map(({ name }) => name))
	if (value !== '') names.add(value)
	return <>{providers.subscriptions}<Picker name="provider" label="Provider" initial={value} loading={providers.pending}
		options={[{ value: '', label: 'Unrouted' }, ...[...names].map((name) => ({ value: name, label: name }))]} /></>
}

export function MailDomainsDirectory({ tenant, may }: Pick<Scope, 'tenant' | 'may'>): ReactNode {
	const add = useCall(MailDomainService.method.add)
	const update = useCall(MailDomainService.method.update)
	const erase = useCall(MailDomainService.method.erase)
	const filter = useMailDomainSearch()
	return <Directory filter={filter} actionTarget={null} label="Mail domains" singular="Mail domain" method={MailDomainService.method.list}
		sectionHeader={(actions) => <TenantDirectoryHeading section="mail-domains" title="Mail domains" filter={filter}
			onSearch={(value) => setAdminSearch(value, 'mailDomainQ')} actions={actions} />}
		input={(after) => ({ ...by(tenant), after, reverse: true })} name={(row) => ({ name: row.name })}
		match={({ name, provider, desc }) => `@${name} ${provider} ${desc}`} columns={[
			{ field: 'provider', width: 104, cell: ({ provider }) => <DirectoryValue value={provider || 'Unrouted'} /> },
			{ field: 'desc', width: 100, grow: true, cell: ({ desc }) => <DirectoryValue value={desc} /> },
			{ field: 'date_created', width: 116, cell: ({ dateCreated }) => <DirectoryDate value={dateCreated} /> },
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
	return <AliasNameLink {...adminRowLink(adminPath('holders', tenantAlias, holder.alias))} name={holder.name} alias={holder.alias} arrow="up-right" />
}

export function AppsDirectory({ tenant, tenantAlias, may, ...controls }: Scope & { tenantAlias: string }): ReactNode {
	const erase = useCall(NominationService.method.erase)
	return <Directory {...controls} label="Apps" singular="App" method={NominationService.method.list}
		input={(after) => ({ ...by(tenant), after, reverse: true, select: { name: true, labels: true, borrowerId: true, actsAs: { name: true, alias: true }, dateCreated: true } })}
		name={(row) => ({ name: row.name || uuid(row.borrowerId) })} match={(row) => `${row.name} ${uuid(row.borrowerId)}`} columns={[
			{ field: 'acts_as', width: 208, cell: ({ actsAs }) => <HolderLink id={actsAs?.id} tenantAlias={tenantAlias} may={may} /> },
			{ field: 'date_created', width: 160, cell: ({ dateCreated }) => <DirectoryDate value={dateCreated} /> },
			{ field: 'source', width: 144, cell: ({ labels }) => labels['roster.declared'] === undefined ? 'Installed' :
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

export function GroupsDirectory({ tenant, tenantAlias, may, ...controls }: Scope & { tenantAlias: string }): ReactNode {
	const add = useCall(GroupService.method.add)
	const erase = useCall(GroupService.method.erase)
	const siteTenant = may('/roster.SiteService/List') ? tenantAlias : undefined
	return <Directory {...controls} label="Groups" singular="Group" method={GroupService.method.list}
		input={(after) => ({ ...by(tenant), after, reverse: true, select: { alias: true, name: true, desc: true,
			dateCreated: true, site: { alias: true, name: true } } })}
		name={(row) => ({ name: row.name || row.alias, alias: row.name ? row.alias : '' })}
		link={(row) => adminRowLink(adminPath('groups', tenantAlias, uuid(row.id)))}
		match={({ name, alias, desc }) => `${name} ${alias} ${desc}`} columns={[
			{ field: 'site', width: 188, cell: ({ site }) => <SiteLabel id={site?.id} tenantAlias={siteTenant} /> },
			{ field: 'desc', width: 320, grow: true, cell: ({ desc }) => <DirectoryValue value={desc} /> },
			{ field: 'date_created', width: 160, cell: ({ dateCreated }) => <DirectoryDate value={dateCreated} /> },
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

type RoleDetailScope = { tenant: Uint8Array; tenantAlias: string; may: May; titleTarget: HTMLElement | null }

export function RoleDetailPage({ id, ...scope }: RoleDetailScope & { id: string }): ReactNode {
	const role = bytesOf(id)
	return role === undefined ? <p className="none">Role not found</p> : <RoleDetailContent {...scope} id={role} />
}

function RoleDetailContent({ id, tenant, tenantAlias, may, titleTarget }: RoleDetailScope & { id: Uint8Array }): ReactNode {
	const result = useQuery(RoleService.method.list, {
		filters: [{ tenant: ref(tenant), ref: ref(id) }], size: 1, select: { name: true, alias: true, methods: true },
	})
	if (result.state === 'pending') return <p className="loading" role="status">Loading role…</p>
	if (result.state === 'error') return <Failed at={result.error} />
	const role = result.data?.items[0]
	if (role === undefined) return <p className="none">Role not found</p>
	return <>
		{titleTarget !== null && createPortal(<h1>{role.name || role.alias}</h1>, titleTarget)}
		<ScrollArea className="role-detail-scroll" contentClassName="role-detail-content" scrollbarLabel="Scroll role details">
			<RoleDetails role={role} tenant={tenant} tenantAlias={tenantAlias} may={may} />
		</ScrollArea>
	</>
}

function BindingEntity({ binding, tenantAlias, may }: { binding: Binding; tenantAlias: string; may: May }): ReactNode {
	const edge = binding.group ?? binding.holder
	const kind = binding.group === undefined ? 'Holder' : 'Group'
	const entity = useRow<NonNullable<typeof edge>>(`roster.${kind}`, edge?.id) ?? edge
	if (entity === undefined) return '—'

	const id = uuid(entity.id)
	const name = entity.name || entity.alias || id.slice(0, 8)
	const target = kind === 'Holder' ? entity.alias : id
	if (!target || !may(`/roster.${kind}Service/List`)) return <span>{kind} {name}</span>

	const icon = <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"
		strokeLinecap="round" strokeLinejoin="round" role="img" aria-label={kind}>
		{kind === 'Holder'
			? <><circle cx="12" cy="7" r="4" /><path d="M5 21v-2a5 5 0 0 1 5-5h4a5 5 0 0 1 5 5v2" /></>
			: <path d="M3 8h7l2 3h9v10H3zM3 8V4h7l2 3h9v4" />}
	</svg>
	return <AliasNameLink {...adminRowLink(adminPath(kind === 'Holder' ? 'holders' : 'groups', tenantAlias, target))}
		name={name} alias={entity.name ? entity.alias : ''} icon={icon} arrow="up-right" />
}

function RoleDetails({ role, tenant, tenantAlias, may }: { role: Role; tenant: Uint8Array; tenantAlias: string; may: May }): ReactNode {
	const current = useRow<Role>('roster.Role', role.id) ?? role
	const widen = useCall(RoleService.method.widen)
	const narrow = useCall(RoleService.method.narrow)
	const [error, setError] = useState<{ anchor: HTMLElement; message: string }>()
	const [selected, setSelected] = useState(() => new Set<string>())
	const [confirming, setConfirming] = useState(false)
	const cancel = useRef<HTMLButtonElement>(null)
	const selection = useRangeSelection({ items: current.methods, selected, onSelectionChange: setSelected })
	const checked = current.methods.filter((method) => selected.has(method))
	const canRemove = may('/roster.RoleService/Narrow')
	const removing = narrow.state === 'pending'
	const close = () => { if (!removing) setConfirming(false) }

	function remove(methods: string[], anchor: HTMLElement, closeOnSuccess = false) {
		if (!canRemove || removing || methods.length === 0) return
		setError(undefined)
		void narrow.call({ ref: ref(role.id), methods }).then((updated) => {
			setSelected((previous) => new Set(updated.methods.filter((method) => previous.has(method))))
			if (closeOnSuccess) setConfirming(false)
		}).catch((failure: unknown) => setError({ anchor, message: said(failure) }))
	}

	return <SectionGroup className="role-detail-columns" role="group" aria-label="Role details">
		<TableSection fillHeight aria-label="Methods">
			<SectionHeading title="Methods" titleAs="h5" actions={<>
				<SiteAdd title="Add methods" disabled={!may('/roster.RoleService/Widen')}
					submit={(data) => widen.call({ ref: ref(role.id), methods: words(data, 'methods') })}>
					<Textarea name="methods" aria-label="Methods" rows={4} required />
				</SiteAdd>
				<ActionMenu label="Method actions" triggerClassName="site-directory-button" items={[{
					label: 'Remove', danger: true, disabled: !canRemove || removing || checked.length === 0,
					icon: <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5"
						strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
						<path d="M3 4.5h10m-8.5 0 .7 8.1a1 1 0 0 0 1 .9h3.6a1 1 0 0 0 1-.9l.7-8.1M6 4.5V3h4v1.5M7 7v4m2-4v4" />
					</svg>,
					run: () => { setError(undefined); setConfirming(true) },
				}]} />
			</>} />
			<TableScrollArea horizontalScrollbar={false} scrollbarLabel="Scroll methods">
				<Table {...selection.getContainerProps()} aria-label="Role methods">
					<colgroup><col className="site-directory-select-column" /><col /><col /></colgroup>
					<TableHeader><TableRow>
						<TableHead className="table-select-cell"><Checkbox aria-label="Select all listed methods" {...selection.getSelectAllProps()} /></TableHead>
						<TableHead>Method</TableHead><TableHead>Actions</TableHead>
					</TableRow></TableHeader>
					<TableBody>
						{current.methods.map((method) => <TableRow key={method} selected={selected.has(method)}>
							<TableCell className="table-select-cell"><Checkbox aria-label={`Select ${method}`} {...selection.getCheckboxProps(method)} /></TableCell>
							<TableCell><code>{method}</code></TableCell>
							<TableCell><Button type="button" variant="toolbar" aria-label={`Remove ${method}`} title={`Remove ${method}`}
								disabled={removing || !canRemove} onClick={(event) => remove([method], event.currentTarget)}>×</Button></TableCell>
						</TableRow>)}
						{current.methods.length === 0 && <TableRow><TableCell colSpan={3} className="none">No methods</TableCell></TableRow>}
					</TableBody>
				</Table>
			</TableScrollArea>
			{!confirming && <ErrorPopover anchor={error?.anchor ?? null} message={error?.message ?? null} onDismiss={() => setError(undefined)} />}
			<Dialog open={confirming} onClose={close} onClosed={() => setError(undefined)} dismissible={!removing}
				frame={false} initialFocus={cancel} aria-label="Remove methods">
				<Card title="Remove methods" close={close} closeLabel="Close" closeDisabled={removing} footer={<CardActions>
					<Button ref={cancel} type="button" onClick={close} disabled={removing}>Cancel</Button>
					<Button type="button" className="danger" loading={removing} disabled={!canRemove || removing || checked.length === 0}
						onClick={(event) => remove(checked, event.currentTarget, true)}>Remove</Button>
				</CardActions>}>
					<p>Remove the selected methods from this role? Methods covered by a selected wildcard will also be removed.</p>
					{confirming && <ErrorPopover anchor={error?.anchor ?? null} message={error?.message ?? null} onDismiss={() => setError(undefined)} />}
				</Card>
			</Dialog>
		</TableSection>
		<RoleBindings tenant={tenant} role={current} may={may} heading="Bindings"
			entityCell={(binding) => <BindingEntity binding={binding} tenantAlias={tenantAlias} may={may} />} />
	</SectionGroup>
}

export function RolesDirectory({ tenant, tenantAlias, may, ...controls }: Scope & { tenantAlias: string }): ReactNode {
	const add = useCall(RoleService.method.add)
	const erase = useCall(RoleService.method.erase)
	const siteTenant = may('/roster.SiteService/List') ? tenantAlias : undefined
	return <Directory {...controls} label="Roles" singular="Role" method={RoleService.method.list}
		input={(after) => ({ ...by(tenant), after, reverse: true, select: { alias: true, name: true, desc: true, methods: true,
			dateCreated: true, site: { alias: true, name: true } } })}
		name={({ name, alias }) => ({ name, alias })}
		link={(row) => ({ ...adminRowLink(adminPath('roles', tenantAlias, uuid(row.id))), emptyName: '-' })}
		match={({ name, alias, desc, methods }) => `${name} ${alias} ${desc} ${methods.join(' ')}`} columns={[
			{ field: 'site', width: 168, cell: ({ site }) => <SiteLabel id={site?.id} tenantAlias={siteTenant} /> },
			{ field: 'methods', width: 320, cell: ({ methods }) => <span className="directory-method-summary">
				<DirectoryValue value={methods[0] ?? ''} />{methods.length > 1 && <small>+{methods.length - 1}</small>}
			</span> },
			{ field: 'desc', width: 240, grow: true, cell: ({ desc }) => <DirectoryValue value={desc} /> },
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
