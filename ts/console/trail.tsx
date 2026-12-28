import { filterCell } from '#lib/filter-cell.js'
import { Button, Card, Dialog, TableFilterButton, TableColumnFilterDialog, useRecentChoices, type ValueOption, Table as NoxTable, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@lesomnus/nox'
import { pdid } from '@lesomnus/payday'
import { useRef, useState } from 'react'
import type { Audit } from '#gen/roster/payday/audit_pb.js'
import { AuditService, type AuditListResponse } from '#gen/roster/payday/audit_svc_pb.js'
import { auditColumns } from '#lib/list-columns.js'
import { ListPage, useListPages } from '#lib/list-pages.js'
import { ListTime } from '#lib/list-time.js'
import { ErrorPopover } from '#lib/presentation.js'
import { SkeletonRows, TableSection } from '#lib/table-section.js'
import { bytesOf, said, uuid, type May } from '#lib/tenant/parts.js'
import { useHolderChoices } from '#lib/tenant/sites.js'
import { auditTime } from '#lib/tenant/trail.js'
import { setTrailSearch, useTrailSearch } from './routes.js'
import { TrailAliases, TrailLink, trailParents } from './trail-link.js'

const names = pdid.domains()

type TrailProps = { tenant: Uint8Array; tenantAlias: string | null; may: May; filter: string }
type FilterField = 'Actor' | 'Object'
const historyKey = (tenant: Uint8Array, field: FilterField) => `roster.trail.${uuid(tenant)}.${field}`
type TrailIds = Record<FilterField, string>
type Picker = { field: FilterField; options: ValueOption[] }

export function TrailDirectory(props: TrailProps): React.ReactNode {
	const { actor, object } = useTrailSearch()
	const ids = { Actor: uuid(bytesOf(actor ?? '')), Object: uuid(bytesOf(object ?? '')) }
	const [picker, setPicker] = useState<Picker>()
	return <>
		<TrailTable {...props} key={`${ids.Actor}/${ids.Object}`} ids={ids} edit={setPicker} />
		{picker && <TrailPicker {...picker} tenant={props.tenant} may={props.may} value={ids[picker.field]}
			apply={value => setTrailSearch(picker.field === 'Actor' ? 'actor' : 'object', value)} closed={() => setPicker(undefined)} />}
	</>
}

function TrailPicker({ tenant, may, field, options, value, apply, closed }: Picker & {
	tenant: Uint8Array; may: May; value: string; apply: (value: string) => void; closed: () => void
}) {
	const [open, setOpen] = useState(true)
	const [error, setError] = useState<string | null>(null)
	const input = useRef<HTMLInputElement>(null)
	const actor = field === 'Actor'
	const { history, query, setQuery, choices, subscriptions, enabled, loading, unavailable } = useHolderChoices(
		tenant, method => actor && may(method), historyKey(tenant, field))
	const term = query.trim().toLowerCase()
	const id = uuid(bytesOf(term))
	const exact = id && (!term.includes('-') || id === term)
	const known = new Map(options.map(option => [option.value, option]))
	for (const holder of choices) known.set(holder.value, { ...holder, description: holder.value })
	const recent = history.recent.map(value => known.get(value) ?? { value, label: value })
	const results = exact ? [known.get(id) ?? { value: id, label: id }]
		: [...known.values()].filter(option => {
			const text = [option.label, option.value, option.searchText].join(' ').toLowerCase()
			return term.split(/\s+/).every(part => text.includes(part))
		})
	const close = () => setOpen(false)
	return <>
		{subscriptions}
		<TableColumnFilterDialog open={open} onClose={close} onClosed={closed} value={value} onChange={apply}
			label={field} inputRef={input} history={history} options={recent}
			placeholder={actor && enabled ? 'Search holders or enter UUID' : `Search ${field.toLowerCase()}s or enter UUID`}
			search={{ query, onQueryChange: next => { setQuery(next); setError(null) }, results }}
			loading={actor && enabled && loading && !exact}
			unavailable={actor && enabled && unavailable && !results.length ? 'Could not load holders' : undefined}
			onEmptySubmit={() => {
				input.current?.focus()
				setError('Enter a valid UUID.')
			}} />
		<ErrorPopover anchor={input.current} message={error} onDismiss={() => setError(null)} />
	</>
}

function TrailTable({ tenant, tenantAlias, may, filter, ids, edit }: TrailProps & { ids: TrailIds; edit: (picker: Picker) => void }): React.ReactNode {
	const actorHistory = useRecentChoices(historyKey(tenant, 'Actor'))
	const objectHistory = useRecentChoices(historyKey(tenant, 'Object'))
	function quickFilter(field: 'actor' | 'object', id: Uint8Array) {
		const value = uuid(id)
		if (!value) return
		const history = field === 'actor' ? actorHistory : objectHistory
		history.remember(value)
		setTrailSearch(field, value)
	}

	const [selected, select] = useState<Audit>()
	const [open, show] = useState(false)
	const method = AuditService.method.list
	const list = useListPages<AuditListResponse>()
	const actorId = bytesOf(ids.Actor)
	const objectId = bytesOf(ids.Object)
	const input = (after: string) => ({ filters: [{
		tenantId: tenant,
		...(actorId && { actorId }),
		...(objectId && { objectId }),
	}], after })
	const rows = new Map(list.cursors.flatMap((after) => (list.pages.get(after)?.data?.items ?? []).map((row) => [uuid(row.id), row] as const)))
	const needle = filter.trim().toLowerCase()
	const items = [...rows.values()].filter((row) => `${row.action} ${names.get(row.domain) ?? ''} ${auditTime(row.dateCreated)}`.toLowerCase().includes(needle))
	const retry = list.retry(method, input)
	const scope = { tenant, tenantAlias, may }
	const parents = trailParents(rows.values())
	function choose(field: FilterField) {
		const options = new Map<string, ValueOption>()
		for (const row of rows.values()) {
			const value = uuid(field === 'Actor' ? row.actorId : row.objectId)
			if (!value || options.has(value)) continue
			options.set(value, field === 'Actor' ? { value, label: value } : {
				value, label: names.get(row.domain) ?? `Domain ${row.domain}`, description: value,
			})
		}
		edit({ field, options: [...options.values()] })
	}
	return <><TableSection noxScroll label="Trail" onMore={list.onMore}>
		{list.cursors.map((after) => <ListPage key={after} method={method} input={input(after)} after={after} onRead={list.received} />)}
		<TrailAliases tenant={tenant} may={may} rows={[...rows.values()]} parents={parents} />
		<NoxTable aria-label="Audit trail" aria-busy={list.pending} style={{ width: '100%', minWidth: auditColumns.reduce((sum, col) => sum + col.width, 0), tableLayout: 'fixed' }}>
			<colgroup>{auditColumns.map(col => <col key={col.field} style={col.grow ? undefined : { width: col.width }} />)}</colgroup>
			<TableHeader><TableRow>{auditColumns.map(({ field }) => <TableHead key={field}>
				{field === 'Actor' || field === 'Object' ? <TableFilterButton
					label={field} active={!!ids[field]} title={ids[field] || undefined} onClick={() => choose(field)} /> : field}
			</TableHead>)}</TableRow></TableHeader>
			<TableBody>
				{items.map((row) => <TableRow key={uuid(row.id)}>
					<TableCell><ListTime value={row.dateCreated} /></TableCell>
					<TableCell {...filterCell(() => quickFilter('actor', row.actorId))}>
						<TrailLink {...scope} field="actor" id={row.actorId} owner={row.actorTenantId} />
					</TableCell>
					<TableCell><button type="button" className="trail-action mono" onClick={() => {
						select(row)
						show(true)
					}}>{row.action}</button></TableCell>
					<TableCell {...filterCell(() => quickFilter('object', row.objectId))}>
						<TrailLink {...scope} field="object" parent={parents.get(uuid(row.objectId))} id={row.objectId} owner={row.tenantId} recordedDomain={row.domain} />
					</TableCell>
				</TableRow>)}
				{list.pending ? <SkeletonRows columns={4} rows={items.length ? 1 : 8} />
					: (retry !== undefined || (items.length === 0 && list.onMore === undefined)) && <TableRow><TableCell colSpan={4}>
					<div className="table-section-status">{retry !== undefined ? <>
						<p className="error">{said(list.failure?.error)}</p><Button onClick={retry}>Retry</Button>
					</> : <p className="none">{rows.size === 0 && !ids.Actor && !ids.Object && !needle ? 'No events' : 'No matching events'}</p>}</div>
				</TableCell></TableRow>}
			</TableBody>
		</NoxTable>
	</TableSection>
	{selected && <Dialog open={open} frame={false} aria-label="Event details" onClose={() => show(false)} onClosed={() => select(undefined)}>
		<Card title="Event details" close={() => show(false)} closeLabel="Close">
			<dl className="directory-facts">
				<dt>Action</dt><dd className="mono">{selected.action}</dd>
				<dt>Created</dt><dd><ListTime value={selected.dateCreated} /></dd>
				<dt>Event ID</dt><dd className="mono">{uuid(selected.id)}</dd>
				<dt>Actor</dt><dd className="mono">{uuid(selected.actorId) || '—'}</dd>
				<dt>Resource</dt><dd>{names.get(selected.domain) ?? pdid.domainName(pdid.of(selected.objectId) ?? selected.domain)}</dd>
				<dt>Object</dt><dd className="mono">{uuid(selected.objectId) || '—'}</dd>
				{selected.reason && <><dt>Reason</dt><dd>{selected.reason}</dd></>}
				{selected.traceId.length > 0 && <><dt>Trace ID</dt><dd className="mono">{Array.from(selected.traceId, b => b.toString(16).padStart(2, '0')).join('')}</dd></>}
			</dl>
		</Card>
	</Dialog>}
	</>
}
