import { Button, ButtonAnchor, Checkbox, Section, SectionHeading, SegmentedControl, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, useRangeSelection } from '@lesomnus/nox'
import { useCall } from '@lesomnus/payday/react'
import { useLocation } from '@tanstack/react-router'
import { useEffect, useRef, useState, type ReactNode } from 'react'

import type { ScimOverview, ScimRecovery, ScimReview } from '#gen/app/scim_pb.js'
import { TenantService } from '#gen/roster/payday/tenant_svc_pb.js'
import { ref, uuid, type May } from '#lib/tenant/parts.js'
import { adminPath, adminRowLink } from './routes.js'
import { ScimChange, ScimHistory, action, date, person, trigger, type Change } from './scim-dialogs.js'
import './scim-protection.css'

const section = 'scim-protection'
const filters = [{ label: 'Held', value: 'held' }, { label: 'Applied', value: 'applied' }, { label: 'Resolved', value: 'resolved' }]
const pageSize = 50
const windowLength = (seconds: number) => seconds % 60 === 0 ? (seconds / 60) + ' min' : seconds + ' sec'
const waiting = (data: ScimOverview) => data.held + data.approved

type Scope = { tenant: Uint8Array; alias: string; may: May; children: ReactNode }

// Keep the alert before the tenant fields and the review table below them.
// The deep link is also used in the deployment's alerts.
export function ScimProtection(props: Scope) {
	return props.may('/roster.TenantService/ScimProtection') ? <Protection {...props} /> : props.children
}

function Protection({ tenant, alias, may, children }: Scope) {
	const { call, state, data: result } = useCall(TenantService.method.scimProtection)
	const scope = uuid(tenant)
	const data = result && uuid(result.tenant) === scope ? result : undefined
	const linked = useLocation({ select: location => location.hash === section })
	const panel = useRef<HTMLElement>(null)
	const [open, setOpen] = useState(linked)
	const [filter, setFilter] = useState('held')
	const [page, setPage] = useState(0)
	const [snapshot, setSnapshot] = useState(0)
	const [notice, setNotice] = useState('')
	const [change, ask] = useState<Change>()
	const [history, showHistory] = useState<ScimReview | null>()
	const reviewer = may('/roster.TenantService/ReviewScim')
	const historian = may('/roster.TenantService/ScimHistory')
	const pending = state === 'pending'
	const load = (state: string, page: number, message = '') => {
		setPage(page)
		setSnapshot(n => n + 1)
		setFilter(state)
		setNotice(message)
		void call({ ref: ref(tenant), state, page }).catch(() => {})
	}
	// A separate settings edit may refresh the tenant row. Keep the
	// snapshot being reviewed until the tenant or the caller changes.
	useEffect(() => { load('held', 0) }, [scope, call])
	useEffect(() => {
		if (linked) {
			setOpen(true)
			panel.current?.scrollIntoView({ block: 'start' })
		}
	}, [linked])

	const link = adminRowLink(adminPath('tenant', alias), {}, section)
	return <>
		{data && (data.dateHeld || waiting(data) > 0) && <div className="scim-incident" role="alert">
			<div>
				<strong>{data.dateHeld ? 'SCIM suspensions on hold' : 'SCIM requests need review'}</strong>
				<p>{data.held} held · {data.approved} awaiting a matching sync. Departing people may still have access.
					For urgent suspensions, contact a deployment operator.</p>
			</div>
			<ButtonAnchor href={link.href} onClick={event => {
				link.onClick?.(event)
				if (!event.defaultPrevented) return
				setOpen(true)
				if (filter !== 'held' || page !== 0) load('held', 0)
				panel.current?.focus()
				panel.current?.scrollIntoView({ block: 'start' })
			}}>Review requests</ButtonAnchor>
		</div>}
		{children}
		<Section id={section} ref={panel} tabIndex={-1} className="scim-protection" aria-label="SCIM protection">
			<SectionHeading title="SCIM protection" actions={
				<Button type="button" aria-expanded={open} onClick={() => {
					if (!open && !pending) load(filter, page)
					setOpen(!open)
				}}>{open ? 'Collapse' : 'View protection'}</Button>
			} />
			{notice && <p role="status">{notice}</p>}
			{pending && <p role="status">Checking directory suspensions…</p>}
			{(state === 'error' || (state === 'ok' && !data)) && <div className="actions">
				<p role="alert">Could not check SCIM protection.</p>
				<Button type="button" onClick={() => load(filter, page)}>Retry</Button>
			</div>}
			{data && <>
				<div className="scim-row">
					<div>
						<strong className={data.dateHeld ? 'bad' : undefined}>{data.dateHeld ? 'On hold' : 'No tenant hold'}</strong>
						{data.dateHeld ? <> since {date(data.dateHeld)}</> : data.dateResumed && <> · Resumed {date(data.dateResumed)}</>}
						<p><bdi>{alias}</bdi> · <bdi>{data.connectionAlias || uuid(data.connection) || 'No provisioning connection'}</bdi></p>
					</div>
					<div className="actions">
						<Button type="button" onClick={() => load(filter, page)}>Refresh</Button>
						{open && historian && <Button type="button" onClick={() => showHistory(null)}>SCIM history</Button>}
					</div>
				</div>
				{open && <>
					<dl className="scim-metrics">
						<div><dt>Managed people</dt><dd>{data.population}</dd></div>
						<div><dt>Suspended in window</dt><dd>{data.count} / {data.limit}</dd></div>
						<div><dt>Held</dt><dd>{data.held}</dd></div>
						<div><dt>Awaiting sync</dt><dd>{data.approved}</dd></div>
					</dl>
					<div className="scim-row">
						<div>
							{data.policy && <p>At most {data.policy.maximum} {data.policy.maximum === 1 ? 'person' : 'people'} or {data.policy.percent}% per {windowLength(data.policy.windowSeconds)}, whichever is lower.</p>}
							<p className="note">The percentage rounds down with a minimum of one. A hold stays in place until resumed.</p>
							<small>Tenant {scope}{uuid(data.connection) && <> · Connection {uuid(data.connection)}</>}</small>
						</div>
						{may('/roster.TenantService/ConfigureScim') && data.policy &&
							<Button type="button" onClick={() => ask({ decision: 'configure' })}>Edit limits</Button>}
					</div>
					<div className="scim-row scim-divider">
						<SegmentedControl label="SCIM requests" options={filters} value={filter} onChange={value => load(value, 0)} />
						<span className="note">{data.total} {data.total === 1 ? 'request' : 'requests'}</span>
					</div>
					<Reviews key={snapshot} data={data} held={filter === 'held'} reviewer={reviewer}
						alias={alias} may={may} ask={ask} showHistory={showHistory} />
					{(page > 0 || data.total > pageSize) && <div className="actions">
						<Button type="button" disabled={page === 0} onClick={() => load(filter, page - 1)}>Previous</Button>
						<span>Page {page + 1}</span>
						<Button type="button" disabled={(page + 1) * pageSize >= data.total} onClick={() => load(filter, page + 1)}>Next</Button>
					</div>}
					{data.dateHeld && <div className="scim-row scim-divider">
						<p>Correct the directory scope first. Resolve all held requests and outstanding approvals before resuming.
							Then request a fresh sync.</p>
						{reviewer && <Button type="button" disabled={waiting(data) > 0} onClick={() => ask({ decision: 'resume' })}>Resume suspensions</Button>}
					</div>}
					<Recovery people={data.recovery} />
				</>}
				{change && <ScimChange tenant={tenant} overview={data} change={change} close={message => {
					ask(undefined)
					if (message) load(filter, 0, message)
				}} />}
				{history !== undefined && historian && <ScimHistory tenant={tenant} row={history} close={() => showHistory(undefined)} />}
			</>}
		</Section>
	</>
}

function Reviews({ data, held, reviewer, alias, may, ask, showHistory }: {
	data: ScimOverview
	held: boolean
	reviewer: boolean
	alias: string
	may: May
	ask: (change: Change) => void
	showHistory: (row: ScimReview) => void
}) {
	// Selection belongs to this one page of one response. A refresh,
	// filter change or page turn drops it before accepting another decision.
	const [selection, setSelection] = useState(new Set<string>())
	const selectable = held && reviewer
	const history = may('/roster.TenantService/ScimHistory')
	const protectedIDs = new Set(data.recovery.filter(admin => admin.designated).map(admin => uuid(admin.holder)))
	const eligible = data.items.filter(item => item.state === 'held' && ['volume', 'hold'].includes(item.trigger)
		&& !protectedIDs.has(uuid(item.holder))
		&& ['deactivate', 'delete'].includes(item.action) && uuid(data.connection) && uuid(item.connection) === uuid(data.connection))
	const range = useRangeSelection({
		items: eligible.map(item => uuid(item.id)), selected: selection,
		onSelectionChange: setSelection, disabled: !selectable || !eligible.length,
	})
	const selected = eligible.filter(item => selection.has(uuid(item.id)))
	return <>
		{held && data.items.length > 0 && <p className="note">Held requests leave access unchanged. Approval applies once on a matching retry.
			Ask a deployment operator to review protected administrators and handle urgent suspensions.</p>}
		{!held && data.items.some(item => item.state === 'applied') && <p>A corrected sync may reactivate people marked inactive by the directory.
			Manual suspensions remain. Review each directory deletion with a deployment operator.</p>}
		{data.items.length === 0 ? <p className="none">No requests in this view.</p> : <>
			{selectable && eligible.length > 0 && <div className="actions">
				<Button type="button" disabled={!selected.length} onClick={() => ask({ decision: 'approve', rows: selected })}>Approve selected</Button>
				<Button type="button" disabled={!selected.length} onClick={() => ask({ decision: 'discard', rows: selected })}>Discard selected</Button>
				<span role="status">{selected.length} selected</span>
			</div>}
			<div className="scim-requests" tabIndex={0} role="region" aria-label="SCIM request rows">
				<Table aria-label="SCIM reviews" stickyHeader {...(selectable && range.getContainerProps())}>
					<TableHeader><TableRow>
						{selectable && <TableHead className="scim-check"><Checkbox aria-label="Select all eligible requests on this page"
							{...range.getSelectAllProps()} /><span className="scim-mobile">Select eligible requests on this page</span></TableHead>}
						<TableHead>Holder</TableHead><TableHead>Action and trigger</TableHead><TableHead>Requested</TableHead>
						<TableHead>State</TableHead>{(history || selectable) && <TableHead>Review</TableHead>}
					</TableRow></TableHeader>
					<TableBody>{data.items.map(item => {
						const checked = selected.includes(item)
						const choose = selectable && eligible.includes(item)
						const name = <bdi>{person(item)}</bdi>
						return <TableRow key={uuid(item.id)} selected={checked}>
							{selectable && <TableCell className="scim-check">{choose && <Checkbox aria-label={'Select ' + person(item)} {...range.getCheckboxProps(uuid(item.id))} />}</TableCell>}
							<TableCell className="scim-holder">{item.alias && may('/roster.HolderService/List') && may('/roster.HolderService/Get')
								? <a {...adminRowLink(adminPath('holders', alias, item.alias))}>{name}</a> : name}
								<small>Review {uuid(item.id)}</small>
								{uuid(item.connection) !== uuid(data.connection) && <small>Connection {uuid(item.connection)}</small>}
							</TableCell>
							<TableCell>{action(item.action)}<small>{trigger(item.trigger)}</small>
								{item.limit > 0 && <small>{item.count} / {item.limit} · {item.population} managed</small>}</TableCell>
							<TableCell><small className="scim-mobile">Requested</small>{date(item.dateCreated)}<small>Retries {item.retries}</small>
								{item.retries > 0 && <small>Last seen {date(item.dateSeen)}</small>}</TableCell>
							<TableCell><strong className="scim-state">{item.state}</strong>
								{item.dateExpired && <small>Approval deadline {date(item.dateExpired)}</small>}
								{item.dateApplied && <small>{date(item.dateApplied)}</small>}
							</TableCell>
							{(history || selectable) && <TableCell><div className="actions">
								{history && <Button type="button" aria-label={'History for ' + person(item)} onClick={() => showHistory(item)}>History</Button>}
								{selectable && !choose && <Button type="button" aria-label={'Discard for ' + person(item)}
									onClick={() => ask({ decision: 'discard', rows: [item] })}>Discard</Button>}
							</div></TableCell>}
						</TableRow>
					})}</TableBody>
				</Table>
			</div>
		</>}
	</>
}

function Recovery({ people }: { people: ScimRecovery[] }) {
	const designated = people.filter(person => person.designated)
	const drilled = designated.filter(person => person.eligible && person.independent && person.dateDrilled)
	return <div className="scim-recovery scim-divider">
		<h4>Recovery administrators</h4>
		<p>{designated.length} designated · {drilled.length} eligible with an independent sign-in path and a recorded drill.</p>
		{designated.some(person => !person.eligible || !person.independent) &&
			<p className="bad">A designated administrator no longer meets the recovery requirements. Contact the deployment operator.</p>}
		<p className="note">Ask the deployment operator to designate and test two independent accounts. Prefer direct grants outside SCIM.</p>
		{people.length > 0 && <ul>{people.map(person => <li key={uuid(person.holder)} className="scim-row">
			<div>
				<strong><bdi>{person.alias || uuid(person.holder)}</bdi></strong> · {person.designated ? 'Designated' : 'Not designated'}
				<small>{uuid(person.holder)}</small>
			</div>
			<div>
				{person.eligible ? 'Eligible' : 'Ineligible'} · {person.independent ? 'Independent sign-in' : 'No independent sign-in confirmed'}
				<small>{person.direct ? 'Direct grant' : 'No direct grant'} · {person.managed ? 'SCIM managed' : 'Outside SCIM'}</small>
			</div>
			<div>Last successful drill<small>{person.dateDrilled ? date(person.dateDrilled) : 'No drill recorded'}</small></div>
		</li>)}</ul>}
	</div>
}
