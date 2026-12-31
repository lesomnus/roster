import { AddIcon, RevokeIcon } from '@lesomnus/nox/icons/semantic'
import { ActionMenu, Button, Checkbox, LinkButton, SearchChoice, SectionColumn, SectionGroup, SectionHeading, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableScrollArea, useRangeSelection } from '@lesomnus/nox'
import { useState, type ReactNode } from 'react'
import { ConsentAct } from '#gen/app/consent_pb.js'
import { HolderAvatar, holderLinkSelect } from '#lib/holder-avatar.js'
import { DelegationService } from '#gen/app/delegation_svc_pb.js'
import { GroupExposureService } from '#gen/app/group_svc_pb.js'
import { RelationService } from '#gen/app/relation_svc_pb.js'
import { AccessService } from '#gen/roster/payday/access_svc_pb.js'
import { HolderService, type SignInBadge } from '#gen/roster/payday/holder_svc_pb.js'
import { accessColumns } from '#lib/list-columns.js'
import { ListTime } from '#lib/list-time.js'
import { delegationState, useDelegationClock } from '#lib/expiry.js'
import { SkeletonRows, TableSection } from '#lib/table-section.js'
import { useAccessEdges } from '#lib/tenant/holder-access.js'
import { pdid } from '@lesomnus/payday'
import { useApp, useCall, useQuery, useRow } from '@lesomnus/payday/react'
import { HolderDomain } from '#gen/domains.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { DirectoryNameButton } from '#lib/alias-table.js'
import { Input } from '#lib/presentation.js'
import { eraseAction, useRecordDialog } from '#lib/record-dialog.js'
import { useHolderChoices } from '#lib/tenant/sites.js'
import { bytesOf, ref, said, uuid, type May } from '#lib/tenant/parts.js'
import { DirectoryAddButton, useDirectoryPages } from './directory.js'
import { adminPath, adminRowLink } from './routes.js'
import { TrailLink } from './trail-link.js'

type Page<Row> = {
	rows: readonly Row[]
	pending: boolean
	error?: unknown
	onRetry?: (() => void) | undefined
	onMore?: (() => void) | undefined
	subscriptions?: ReactNode
}
type Column = { field: string; width?: number; grow?: boolean }

function Records<Row extends { id: Uint8Array }>({ title, page, columns, cells, actions, selection, full = false }: {
	title: string; page: Page<Row>; columns: (Column | string)[]
	cells: (row: Row) => ReactNode[]; actions?: ReactNode; full?: boolean
	selection?: ReturnType<typeof useRangeSelection<string>>
}) {
	const fields = columns.map(col => typeof col === 'string' ? { field: col } : col)
	const count = fields.length + (selection ? 1 : 0)
	return <TableSection noxScroll label={title} onMore={page.onMore}
		header={full ? undefined : <SectionHeading title={title} titleAs="h5" actions={actions} />}>
		{page.subscriptions}
		<Table {...selection?.getContainerProps()} aria-label={title} aria-busy={page.pending} className="record-table"
			style={{ width: '100%', tableLayout: 'fixed', minWidth: fields.reduce((n, col) => n + (col.width ?? 0), 0) }}>
			<colgroup>{selection && <col className="key-select-column" />}{fields.map(col => <col key={col.field} style={{ width: col.grow ? undefined : col.width }} />)}</colgroup>
			<TableHeader><TableRow>
				{selection && <TableHead><Checkbox aria-label={`Select all ${title.toLowerCase()}`} {...selection.getSelectAllProps()} /></TableHead>}
				{fields.map(col => <TableHead key={col.field}>{col.field}</TableHead>)}
			</TableRow></TableHeader>
			<TableBody>
				{page.rows.map(row => {
					const id = uuid(row.id)
					const checkbox = selection?.getCheckboxProps(id)
					return <TableRow key={id} {...(checkbox && { selected: !!checkbox.checked })}>
						{checkbox && <TableCell><Checkbox aria-label={`Select ${id}`} {...checkbox} /></TableCell>}
						{cells(row).map((cell, i) => <TableCell key={i}>{cell}</TableCell>)}
					</TableRow>
				})}
				{page.pending ? <SkeletonRows columns={count} rows={page.rows.length ? 1 : full ? 8 : 3} />
					: (page.onRetry || (!page.rows.length && !page.onMore)) && <TableRow><TableCell colSpan={count}>
						<div className="table-section-status">{page.onRetry ? <>
							<span className="error">{said(page.error)}</span><Button onClick={page.onRetry}>Retry</Button>
						</> : <span className="none">No records</span>}</div>
					</TableCell></TableRow>}
			</TableBody>
		</Table>
	</TableSection>
}

type Source = { holder: Uint8Array }
function RelationTarget({ tenant, may, holder }: RecordScope & Source) {
	const choices = useHolderChoices(tenant, may, `roster.relations.${uuid(tenant)}`)
	const [selected, select] = useState<(typeof choices.choices)[number]>()
	const available = (item: { value: string }) => item.value !== uuid(holder)
	const results = choices.choices.filter(available)
	return <>
		{choices.subscriptions}
		<input type="hidden" name="other" value={selected?.value ?? ''} />
		<SearchChoice label="To" placeholder="Select a holder" value={selected?.value ?? ''} required
			options={selected ? [...choices.options.filter(available), selected] : choices.options.filter(available)}
			history={choices.history} search={{ results, onQueryChange: choices.setQuery }}
			loading={choices.loading} unavailable={choices.unavailable}
			onChange={value => select(results.find(item => item.value === value))} />
	</>
}

function RelationLabels({ labels }: { labels: Record<string, string> }) {
	const initial = Object.entries(labels)
	const [fields, setFields] = useState(() => (initial.length ? initial : [['relationship', '']]).map(([key, value], id) => ({ key, value, id, added: false })))
	return <TableScrollArea className="relation-labels" horizontalScrollbar={false} scrollbarLabel="Scroll relation labels">
		<Table aria-label="Relation labels">
			<colgroup><col style={{ width: '38%' }} /><col /><col className="relation-label-actions" /></colgroup>
			<TableHeader><TableRow>
				<TableHead scope="col">Label</TableHead>
				<TableHead scope="col">Value</TableHead>
				<TableHead scope="col" align="right">
					<Button type="button" variant="toolbar" aria-label="Add label" onClick={() =>
						setFields([...fields, { key: '', value: '', id: fields.at(-1)!.id + 1, added: true }])}>
						<AddIcon />
					</Button>
				</TableHead>
			</TableRow></TableHeader>
			<TableBody>{fields.map(({ key, value, id, added }) => <TableRow key={id}>
				<TableCell><Input name="key" aria-label="Label" required defaultValue={key ?? ''} autoFocus={added} /></TableCell>
				<TableCell><Input name="value" aria-label="Value" defaultValue={value ?? ''} /></TableCell>
				<TableCell align="right">
					<Button type="button" variant="toolbar" disabled={fields.length === 1} aria-label="Erase label"
						onClick={() => setFields(fields.filter(item => item.id !== id))}>−</Button>
				</TableCell>
			</TableRow>)}</TableBody>
		</Table>
	</TableScrollArea>
}

function Relations({ holder, ...scope }: Source & RecordScope) {
	const { alias, may } = scope
	const { queries } = useApp()
	const { show, dialogs } = useRecordDialog()
	const service = RelationService.method
	const add = useCall(service.add)
	const update = useCall(service.update)
	const erase = useCall(service.erase)
	const page = useDirectoryPages(service.list, after => ({
		filters: [{ holder: ref(holder) }, { other: ref(holder) }], after,
		select: { holder: holderLinkSelect, other: holderLinkSelect, labels: true, dateUpdated: true },
	}))
	const read = useAccessEdges('roster.Holder', page.rows.flatMap(row => [row.holder, row.other]))
	const canAdd = may('/roster.RelationService/Add') && may('/roster.HolderService/List')
	const canUpdate = may('/roster.RelationService/Update')
	const canErase = may('/roster.RelationService/Erase')
	function edit(row?: (typeof page.rows)[number]) {
		const people = row && [row.holder, row.other].map(edge => read(edge)?.alias || edge?.alias || uuid(edge?.id)).join(' → ')
		const actions = row && canErase ? [eraseAction('Erase relation', `Erase the relation ${people}?`, async () => {
			await erase.call(ref(row.id))
			queries.forget(service.list)
		})] : []
		if (row && !canUpdate) return show({ title: 'Relation', body: <p>{people}</p>, actions })
		show({ title: row ? 'Edit relation' : 'Add relation', actions, confirm: row ? 'Save' : 'Confirm',
			fields: <div className="relation-editor">
				{row ? <p>{people}</p> : <RelationTarget holder={holder} {...scope} />}
				<RelationLabels labels={row?.labels ?? {}} />
			</div>,
			submit: async data => {
				const keys = data.getAll('key').map(value => String(value).trim())
				const values = data.getAll('value')
				if (keys.includes('') || new Set(keys).size !== keys.length) throw new Error('Use a distinct name for each label.')
				const labels = Object.fromEntries(keys.map((key, i) => [key, String(values[i])]))
				if (row) await update.call({ ref: ref(row.id), labels, dateUpdated: row.dateUpdated })
				else {
					const other = bytesOf(String(data.get('other')))
					if (!other) throw new Error('Select a holder.')
					await add.call({ holder: ref(holder), other: ref(other), labels })
				}
				queries.forget(service.list)
			},
		})
	}
	return <>{dialogs}<Records title="Relations" page={page} columns={['From', 'To', 'Labels']}
		actions={canAdd && <DirectoryAddButton label="Add relation" disabled={false} onClick={() => edit()} />}
		cells={row => {
			const labels = Object.entries(row.labels).map(([k, v]) => v ? k + ' = ' + v : k).join(', ') || '—'
			return [
				...[row.holder, row.other].map(edge => {
					const person = read(edge) ?? edge
					const name = person?.name || person?.alias || uuid(person?.id) || '—'
					return person?.alias && may('/roster.HolderService/List') && uuid(person.id) !== uuid(holder)
						? <LinkButton variant="table" className="alias-name-link" icon={<HolderAvatar holder={person} may={may} />} {...adminRowLink(adminPath('holders', alias, person.alias))}
							detail={<small>{person.alias}</small>}>{person.name || '–'}</LinkButton> : name
				}),
				canUpdate || canErase ? <DirectoryNameButton edit={canUpdate} onClick={() => edit(row)}>
					<span className="directory-name-label"><span title={labels}>{labels}</span></span>
				</DirectoryNameButton> : labels,
			]
		}} /></>
}

function useActivityAction<Row extends { id: Uint8Array }>(rows: readonly Row[], options: {
	resource: 'Session' | 'Delegation'
	label: 'End' | 'Revoke'
	allowed: boolean
	inactive?: (row: Row) => boolean
	details: (row: Row) => ReactNode
	run: (row: Row) => Promise<unknown>
	refresh: () => void
}) {
	const { resource, label, allowed, inactive, details, run, refresh } = options
	const [selected, setSelected] = useState(new Set<string>())
	const { show, dialogs } = useRecordDialog()
	const disabled = new Set(rows.filter(row => inactive?.(row)).map(row => uuid(row.id)))
	const selection = useRangeSelection({
		items: rows.map(row => uuid(row.id)), selected: new Set([...selected].filter(id => !disabled.has(id))), onSelectionChange: setSelected,
		disabled: !allowed, isItemDisabled: id => disabled.has(id),
	})
	const checked = rows.filter(row => selected.has(uuid(row.id)) && !disabled.has(uuid(row.id)))
	function confirm() {
		const single = checked.length === 1
		const title = `${label} ${resource.toLowerCase()}${single ? '' : 's'}`
		// A retry after a partial failure must skip RPCs that already succeeded.
		let completed = 0
		show({
			title, confirm: label === 'End' ? title : label, danger: true,
			fields: single ? details(checked[0]!) : <p>{label === 'End'
				? `End the ${checked.length} selected sessions? Other sessions will stay signed in.`
				: `Revoke the ${checked.length} selected delegations? Their tokens will stop working immediately.`}</p>,
			submit: async () => {
				try {
					while (completed < checked.length) {
						await run(checked[completed]!)
						completed++
					}
				} finally {
					setSelected(new Set(checked.slice(completed).map(row => uuid(row.id))))
					refresh()
				}
			},
		})
	}
	const actions = <div className="keys-toolbar-actions">
		<ActionMenu label={`${resource} actions`} triggerClassName="keys-more" disabled={!allowed} items={[{
			label, danger: true, disabled: checked.length === 0, run: confirm,
			icon: label === 'End' ? <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5"
				strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M7 2.5H3v11h4M6 8h8m-3-3 3 3-3 3" /></svg> : <RevokeIcon />,
		}]} />
	</div>
	return { selection, actions, dialogs }
}

export function Sessions({ holder, may }: Source & { may: May }) {
	const { queries } = useApp()
	const end = useCall(HolderService.method.endSession)
	const page = useDirectoryPages(HolderService.method.sessions, after => ({ ref: ref(holder), after }))
	const { selection, actions, dialogs } = useActivityAction(page.rows, {
		resource: 'Session', label: 'End', allowed: may('/roster.HolderService/EndSession'),
		run: row => end.call({ ref: ref(holder), sessionId: row.id }),
		refresh: () => queries.forget(HolderService.method.sessions),
		details: row => <>
			<p>End this session? Other sessions will stay signed in.</p>
			<dl className="sign-in-method-details">
				<dt>Session</dt><dd className="mono">{uuid(row.id)}</dd>
				<dt>Authenticated</dt><dd>{row.dateAuthenticated ? new Date(Number(row.dateAuthenticated.seconds) * 1000).toUTCString() : '—'}</dd>
			</dl>
		</>,
	})
	return <>{dialogs}<Records title="Sessions" page={page} selection={selection} actions={actions}
		columns={['Created', 'Authenticated', 'Idle deadline', 'Expires']}
		cells={row => [row.dateCreated, row.dateAuthenticated, row.dateIdle, row.dateExpired].map(value => <ListTime value={value} />)} /></>
}

type RecordScope = { tenant: Uint8Array; alias: string; may: May }

// App and issued_to can also contain a deployment key. Resolve only local holders.
function RecordHolders({ tenant, may, ids }: RecordScope & { ids: Uint8Array[] }) {
	if (!may('/roster.HolderService/List')) return null
	const unique = new Map<string, Uint8Array>()
	for (const id of ids) {
		if (id.length === 16 && pdid.of(id) === HolderDomain) unique.set(uuid(id), id)
	}
	const values = [...unique.values()]
	const batches = []
	for (let i = 0; i < values.length; i += 32) {
		batches.push(<RecordHolderBatch key={i} tenant={tenant} ids={values.slice(i, i + 32)} />)
	}
	return batches
}

function RecordHolderBatch({ tenant, ids }: { tenant: Uint8Array; ids: Uint8Array[] }) {
	useQuery(HolderService.method.list, {
		filters: ids.map(id => ({ tenant: ref(tenant), ref: ref(id) })),
		select: { tenant: { alias: true }, ...holderLinkSelect }, size: ids.length,
	}, { watch: false })
	return null
}

function RecordHolder({ value, tenant, alias, may }: RecordScope & { value: Uint8Array }) {
	const readable = value.length === 16 && pdid.of(value) === HolderDomain && may('/roster.HolderService/List')
	const holder = useRow<Holder>('roster.Holder', readable ? value : undefined)
	const id = uuid(value)
	if (holder?.alias && uuid(holder.tenant?.id) === uuid(tenant)) {
		return <LinkButton variant="table" className="alias-name-link" title={id} icon={<HolderAvatar holder={holder} may={may} />}
			{...adminRowLink(adminPath('holders', alias, holder.alias))}
			detail={<small>{holder.alias}</small>}>{holder.name || '–'}</LinkButton>
	}
	return id ? <span className="mono" title={id}>{id.slice(0, 8)}…{id.slice(-4)}</span> : '—'
}

function Delegations({ holder, ...scope }: Source & RecordScope) {
	const { queries } = useApp()
	const erase = useCall(DelegationService.method.erase)
	const page = useDirectoryPages(DelegationService.method.list, after => ({
		filters: [{ holder: ref(holder) }], after, select: { issuedTo: true, methods: true, dateExpired: true },
	}))
	const now = useDelegationClock(page.rows)
	const { selection, actions, dialogs } = useActivityAction(page.rows, {
		resource: 'Delegation', label: 'Revoke', allowed: scope.may('/roster.DelegationService/Erase'),
		inactive: row => delegationState(row, now) !== 'Active',
		run: async row => {
			if (delegationState(row) === 'Active') await erase.call(ref(row.id))
		},
		refresh: () => queries.forget(DelegationService.method.list),
		details: row => <>
			<p>Revoke this delegation? Its token will stop working immediately.</p>
			<dl className="sign-in-method-details">
				<dt>Issued to</dt><dd><RecordHolder {...scope} value={row.issuedTo} /></dd>
				<dt>Methods</dt><dd>{row.methods.join(', ') || '—'}</dd>
			</dl>
		</>,
	})
	return <>
		<RecordHolders {...scope} ids={page.rows.map(row => row.issuedTo)} />
		{dialogs}
		<Records title="Delegations" page={page} selection={selection} actions={actions} columns={['Issued to', 'Methods', 'Status']}
			cells={row => {
				const status = delegationState(row, now)
				return [
					<RecordHolder {...scope} value={row.issuedTo} />, row.methods.join(', ') || '—',
					<>{status}{status !== 'Ended' && <small className="under">
						{status === 'Active' && 'Expires '}<ListTime value={row.dateExpired} />
					</small>}</>,
				]
			}} />
	</>
}

function Consents({ holder, ...scope }: Source & RecordScope) {
	const page = useDirectoryPages(HolderService.method.consents, after => ({ ref: ref(holder), after }))
	return <>
		<RecordHolders {...scope} ids={page.rows.map(row => row.app)} />
		<Records title="Consent history" page={page} columns={['App', 'Document', 'Decision', 'Date']}
			cells={row => [<RecordHolder {...scope} value={row.app} />, [row.scope, row.document, row.version].filter(Boolean).join(' / '),
				row.act === ConsentAct.AGREE ? 'Agreed' : row.act === ConsentAct.WITHDRAW ? 'Withdrawn' : '—',
				<ListTime value={row.dateCreated} />]} />
	</>
}

export function HolderRecords({ holder, may, alias, tenant, badge }: Source & RecordScope & { badge: SignInBadge | undefined }) {
	const left = [
		may('/roster.RelationService/List') && <Relations key="relations" tenant={tenant} holder={holder} alias={alias} may={may} />,
		may('/roster.HolderService/Consents') && <Consents key="consents" holder={holder} tenant={tenant} alias={alias} may={may} />,
	].filter(Boolean)
	const right = [
		may('/roster.HolderService/Sessions') && <Sessions key="sessions" may={may} holder={holder} />,
		may('/roster.DelegationService/List') && <Delegations key="delegations" holder={holder} tenant={tenant} alias={alias} may={may} />,
		may('/roster.HolderService/SignsIn') && <Records key="badge" title="Badge"
			page={{ pending: false, rows: badge ? [{ ...badge, id: holder }] : [] }}
			columns={['Status', 'PIN set', 'Locked since']}
			cells={row => [row.dateLocked ? 'Locked' : 'Enrolled', <ListTime value={row.dateRotated} />, <ListTime value={row.dateLocked} />]} />,
	].filter(Boolean)
	if (!left.length && !right.length) return null
	return <SectionGroup columns={left.length && right.length ? 2 : 1} collapseAt={720} className="holder-records">
		{left.length > 0 && <SectionColumn>{left}</SectionColumn>}
		{right.length > 0 && <SectionColumn>{right}</SectionColumn>}
	</SectionGroup>
}

export function GroupExposures({ group, may }: { group: Uint8Array; may: May }) {
	const { queries } = useApp()
	const { show, dialogs } = useRecordDialog()
	const service = GroupExposureService.method
	const add = useCall(service.add)
	const replace = useCall(service.replace)
	const erase = useCall(service.erase)
	const canAdd = may('/roster.GroupExposureService/Add')
	const canErase = may('/roster.GroupExposureService/Erase')
	const canEdit = canAdd && canErase && may('/roster.GroupExposureService/Replace')
	const page = useDirectoryPages(service.list, after => ({
		filters: [{ group: ref(group) }], after, select: { client: true, dateCreated: true },
	}))
	function edit(row?: (typeof page.rows)[number]) {
		const actions = row && canErase ? [eraseAction('Erase group exposure', `Stop including this group in new tokens for ${row.client}?`, async () => {
			await erase.call(ref(row.id))
			queries.forget(service.list)
		})] : []
		if (row && !canEdit) return show({ title: 'Group exposure', actions, body: <p>{row.client}</p> })
		show({ title: row ? 'Edit group exposure' : 'Add group exposure', confirm: row ? 'Save' : 'Confirm', actions,
			fields: <Input name="client" label="Client ID" required maxLength={255} defaultValue={row?.client ?? ''} />,
			submit: async data => {
				const client = String(data.get('client')).trim()
				if (row) await replace.call({ ref: ref(row.id), client })
				else await add.call({ group: ref(group), client })
				queries.forget(service.list)
			},
		})
	}
	return <>{dialogs}<Records title="Group exposure" page={page} columns={['Client ID', 'Added']}
		actions={canAdd && <DirectoryAddButton label="Add group exposure" disabled={false} onClick={() => edit()} />}
		cells={row => [
			canEdit || canErase ? <DirectoryNameButton edit={canEdit} onClick={() => edit(row)}>
				<span className="directory-name-label"><span title={row.client}>{row.client}</span></span>
			</DirectoryNameButton> : row.client, <ListTime value={row.dateCreated} />,
		]} /></>
}

export function AccessDirectory({ tenant, tenantAlias, may, filter }: {
	tenant: Uint8Array; tenantAlias: string; may: May; filter: string
}) {
	const page = useDirectoryPages(AccessService.method.list, after => ({
		filters: [{ tenantId: tenant }], after,
		select: { actorId: true, actorTenantId: true, kind: true, result: true, subjectCount: true, action: true, dateCreated: true },
	}))
	const needle = filter.trim().toLowerCase()
	const rows = page.rows.filter(r => [uuid(r.actorId), r.action, r.kind, r.result].join(' ').toLowerCase().includes(needle))
	return <Records title="Access" full page={{ ...page, rows }} columns={accessColumns} cells={row => [
		<ListTime value={row.dateCreated} />,
		<TrailLink tenant={tenant} tenantAlias={tenantAlias} may={may} field="actor" id={row.actorId} owner={row.actorTenantId} />,
		row.kind, <span className="mono">{row.action}</span>, row.result, String(row.subjectCount),
	]} />
}
