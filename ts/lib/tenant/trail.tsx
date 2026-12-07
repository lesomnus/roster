import { Button, Section, Table as NoxTable, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@lesomnus/nox'
import { Input } from '#lib/presentation.js'
/**
 * The trail: what was done to one customer's rows, by whom, when.
 *
 * Read-only, and the cheapest screen with the most in it. `Audit` is walled
 * three ways -- the tenant the row is in, the tenant the actor is in, and a
 * counterpart's -- so an act across tenants appears to both; this lists by the
 * customer's own `tenant_id`, which is *what happened to their rows*, and says
 * so, because an operator reading it will otherwise look for the other half.
 *
 * What is drawn is what a person can read: who (by alias when the store has
 * them, by identifier when not), the action, and what it was done to, named by
 * the entity its identifier's domain says it is. The `patch` and `value` the
 * row carries are not drawn -- they are the rows' own bytes, secrets already
 * stripped by the recorder, and a table is the wrong place for them.
 */

import { useState } from 'react'

import { pdid } from '@lesomnus/payday'
import { useQuery } from '@lesomnus/payday/react'

import { AuditService, type AuditListResponse } from '#gen/roster/payday/audit_svc_pb.js'
import '#gen/domains.js'

import { ListPage, useListPages } from '#lib/list-pages.js'
import { TableSection } from '#lib/table-section.js'
import { Alias, said, uuid } from './parts.js'
import { Bar } from '#lib/ui.js'

/** names is every domain this app registered, by number, so a row can say what it was about. */
const names = new Map<number, string>()
for (const [d, name] of pdid.domains()) names.set(Number(d), name)

function when(v: { seconds: bigint } | undefined): string {
	if (v === undefined) return ''

	return new Date(Number(v.seconds) * 1000).toISOString().replace('T', ' ').slice(0, 19)
}

export function TrailDirectory({ tenant, filter }: { tenant: Uint8Array; filter: string }): React.ReactNode {
	const method = AuditService.method.list
	const list = useListPages<AuditListResponse>()
	const input = (after: string) => ({ filters: [{ tenantId: tenant }], after })
	const rows = new Map(list.cursors.flatMap((after) => (list.pages.get(after)?.data?.items ?? []).map((row) => [uuid(row.id), row] as const)))
	const needle = filter.trim().toLowerCase()
	const items = [...rows.values()].filter((row) => `${row.action} ${names.get(row.domain) ?? ''} ${when(row.dateCreated)}`.toLowerCase().includes(needle))
	const retry = list.retry(method, input)
	return <TableSection label="Trail" onMore={list.onMore}>
		{list.cursors.map((after) => <ListPage key={after} method={method} input={input(after)} after={after} onRead={list.received} />)}
		<NoxTable aria-label="Audit trail" className="named-list-table" style={{ width: 1048, minWidth: 0, tableLayout: 'fixed' }}>
			<colgroup><col style={{ width: 196 }} /><col style={{ width: 168 }} /><col style={{ width: 440 }} /><col style={{ width: 244 }} /></colgroup>
			<TableHeader><TableRow><TableHead>date_created</TableHead><TableHead>actor</TableHead><TableHead>action</TableHead><TableHead>object</TableHead></TableRow></TableHeader>
			<TableBody>
				{items.map((row) => <TableRow key={uuid(row.id)}>
					<TableCell className="mono">{when(row.dateCreated)}</TableCell>
					<TableCell><Alias id={row.actorId.length === 16 ? row.actorId : undefined} /></TableCell>
					<TableCell className="mono">{row.action}</TableCell>
					<TableCell>{names.get(row.domain) ?? `Domain ${row.domain}`} <span className="mono dim">{uuid(row.objectId).slice(0, 8)}</span></TableCell>
				</TableRow>)}
				{(list.pending || retry !== undefined || (items.length === 0 && list.onMore === undefined)) && <TableRow><TableCell colSpan={4}>
					<div className="table-section-status">{list.pending ? <p role="status">Loading…</p> : retry !== undefined ? <>
						<p className="error">{said(list.failure?.error)}</p><Button onClick={retry}>Retry</Button>
					</> : <p className="none">{rows.size === 0 ? 'No events' : 'No matching events'}</p>}</div>
				</TableCell></TableRow>}
			</TableBody>
		</NoxTable>
	</TableSection>
}

export function Trail(props: { tenant: { id?: Uint8Array; alias?: string } | undefined }): React.ReactNode {
	const id = props.tenant?.id
	if (id === undefined) return null

	return (
		<Section className="within trail">
			<h3>{props.tenant?.alias} — trail</h3>
			<Rows tenant={id} />
		</Section>
	)
}

function Rows(props: { tenant: Uint8Array }): React.ReactNode {
	const vs = useQuery(AuditService.method.list, {
		filters: [{ tenantId: props.tenant }],
		size: 100,
	})

	// Over what was read, and the placeholder says how much that is. `Audit` is a
	// hundred rows here (`size` above) and there is no search of the archive, so a
	// box that passed for one would be saying the trail is shorter than it is.
	const [find, setFind] = useState('')

	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <p className="bad">{said(vs.error)}</p>

	const all = vs.data?.items ?? []
	const q = find.trim().toLowerCase()
	const items =
		q === ''
			? all
			: all.filter((v) =>
					`${v.action} ${names.get(v.domain) ?? ''} ${when(v.dateCreated)}`.toLowerCase().includes(q),
				)

	return (
		<Section>
			<p className="note">
				What was done to this customer's rows, most recent first. An act by one of
				their people on another customer's rows is recorded under that customer;
				this is the half about <em>these</em> rows.
			</p>
			<Bar>
				<Input
					className="find"
					type="search"
					aria-label="filter the trail"
					placeholder={`filter these ${all.length}`}
					value={find}
					onChange={(e) => setFind(e.target.value)}
				/>
			</Bar>

			{items.length === 0 && (
				<p className="none">{all.length === 0 ? 'nothing recorded yet' : 'none of these match'}</p>
			)}
			{items.length > 0 && (
				<NoxTable>
					<TableHeader>
						<TableRow>
							<TableHead>when</TableHead>
							<TableHead>who</TableHead>
							<TableHead>did</TableHead>
							<TableHead>to</TableHead>
						</TableRow>
					</TableHeader>
					<TableBody>
						{items.map((v) => (
							<TableRow key={uuid(v.id)}>
								{/* One width whatever the stamp says: `toISOString` is fixed
							    length and the digits are tabular, so the column beside it does
							    not move as rows arrive. */}
							<TableCell className="mono dim">{when(v.dateCreated)}</TableCell>
								<TableCell>
									<Alias id={v.actorId.length === 16 ? v.actorId : undefined} />
								</TableCell>
								<TableCell className="mono">{v.action}</TableCell>
								<TableCell className="mono">
									{names.get(v.domain) ?? `domain ${v.domain}`}{' '}
									<span className="dim">{uuid(v.objectId).slice(0, 8)}</span>
								</TableCell>
							</TableRow>
						))}
					</TableBody>
				</NoxTable>
			)}
		</Section>
	)
}
