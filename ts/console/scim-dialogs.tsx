import { timestampDate, type Timestamp } from '@bufbuild/protobuf/wkt'
import { Code, ConnectError } from '@connectrpc/connect'
import { Button, Card, CardActions, Dialog } from '@lesomnus/nox'
import { useCall } from '@lesomnus/payday/react'
import { useEffect, useId, useRef, useState } from 'react'

import type { ScimOverview, ScimReview } from '#gen/app/scim_pb.js'
import { TenantService } from '#gen/roster/payday/tenant_svc_pb.js'
import { Form, Input } from '#lib/presentation.js'
import { ref, uuid } from '#lib/tenant/parts.js'

export function date(value: Timestamp | undefined) {
	if (!value) return '—'
	const d = timestampDate(value)
	return <time dateTime={d.toISOString()} title={d.toISOString()}>{d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'medium' })}</time>
}

export const person = (row: ScimReview) => row.alias || uuid(row.holder)
export const action = (value: string) => value === 'delete' ? 'Delete' : value === 'deactivate' ? 'Deactivate' : value
export const trigger = (value: string) => ({
	volume: 'Volume limit', hold: 'Tenant on hold', recovery: 'Recovery administrator',
	last_admin: 'Last administrator', ordinary: 'Within limits',
}[value] ?? value)

export type Change = { decision: 'configure' | 'resume' } | { decision: 'approve' | 'discard'; rows: ScimReview[] }

const titles = {
	configure: 'Edit SCIM limits', resume: 'Resume SCIM suspensions?',
	approve: 'Approve selected requests?', discard: 'Discard selected requests?',
}
const verbs = { configure: 'Save limits', resume: 'Resume', approve: 'Approve', discard: 'Discard' }
const results = {
	configure: 'SCIM limits saved.', resume: 'SCIM suspensions resumed. Request a fresh sync from the directory.',
	approve: 'Approved. Each change needs a matching request from the directory before approval expires.',
	discard: 'Discarded. Nobody was suspended by this decision.',
}

// The dialog owns the exact snapshot the reviewer saw. The server checks
// both the policy revision and every selected item's revision in one write.
export function ScimChange({ change, tenant, overview, close }: {
	change: Change
	tenant: Uint8Array
	overview: ScimOverview
	close: (notice?: string) => void
}) {
	const configure = useCall(TenantService.method.configureScim)
	const review = useCall(TenantService.method.reviewScim)
	const [failure, setFailure] = useState('')
	const [reason, setReason] = useState('')
	const busy = useRef(false)
	const pending = configure.state === 'pending' || review.state === 'pending'
	const cancel = useRef<HTMLButtonElement>(null)
	const form = useId()
	const dismiss = () => { if (!busy.current) close() }
	const { decision } = change
	const title = titles[decision]
	const submit = async (fields: FormData) => {
		if (!reason.trim() || busy.current || failure) return
		const input = { ref: ref(tenant), revision: overview.revision, reason: reason.trim() }
		busy.current = true
		setFailure('')
		try {
			if (decision === 'configure') {
				await configure.call({ ...input, policy: {
					windowSeconds: Number(fields.get('window')), maximum: Number(fields.get('maximum')), percent: Number(fields.get('percent')),
				} })
			} else {
				await review.call({ ...input, decision,
					...('rows' in change && { items: change.rows.map(({ id, revision }) => ({ id, revision })) }),
					...(decision === 'approve' && { ttlSeconds: Number(fields.get('minutes')) * 60 }),
				})
			}
			close(results[decision])
		} catch (error) {
			const { code } = ConnectError.from(error)
			setFailure(code === Code.Aborted || code === Code.FailedPrecondition
				? 'This decision is out of date. Close and refresh SCIM protection before reviewing again.'
				: 'Could not confirm this change. Refresh SCIM protection to check the current state.')
		} finally {
			busy.current = false
		}
	}
	return <Dialog open frame={false} aria-label={title} initialFocus={cancel} onClose={dismiss} dismissible={!pending}>
		<Card title={title} close={dismiss} closeLabel="Close" closeDisabled={pending} footer={<CardActions>
			<Button type="button" ref={cancel} disabled={pending} onClick={dismiss}>Cancel</Button>
			<Button type="submit" form={form} disabled={!reason.trim() || pending || !!failure} loading={pending}>{verbs[decision]}</Button>
		</CardActions>}>
			<Form id={form} className="scim-change" onSubmit={event => {
				event.preventDefault()
				void submit(new FormData(event.currentTarget))
			}}>
				<p className="note">Tenant <code>{uuid(tenant)}</code></p>
				{decision === 'configure' && <>
					<p>The lower limit applies. Round the percentage down to whole people, with a minimum of one.
						Changing these limits keeps an existing hold in place.</p>
					<Input name="window" label="Window (seconds)" type="number" required min={60} max={86400} defaultValue={overview.policy?.windowSeconds} />
					<Input name="maximum" label="Maximum people" type="number" required min={1} max={1000000} defaultValue={overview.policy?.maximum} />
					<Input name="percent" label="Managed population (%)" type="number" required min={1} max={100} defaultValue={overview.policy?.percent} />
				</>}
				{decision === 'resume' && <p>Confirm the directory scope is correct. Future suspensions are subject to the limits.
					Resume does not replay old requests or restore suspended accounts.</p>}
				{'rows' in change && <>
					<p><strong>{change.rows.length} {change.rows.length === 1 ? 'request' : 'requests'}</strong> selected</p>
					<ul className="scim-preview">{change.rows.map(row => <li key={uuid(row.id)}>
						{action(row.action)} <strong><bdi>{person(row)}</bdi></strong>
						<small>Holder {uuid(row.holder)} · Connection {uuid(row.connection)}</small>
					</li>)}</ul>
				</>}
				{decision === 'approve' && <>
					<p>Approval allows one matching request per selection. No account changes until the directory sends it again.</p>
					<Input name="minutes" label="Approval lifetime (minutes)" type="number" required min={1} max={60} defaultValue={15} />
				</>}
				{decision === 'discard' && <p>Fix the directory scope first. This cancels the selected requests and any matching approvals.
					Another sync may request the same changes again.</p>}
				<Input label="Reason" name="reason" required maxLength={500} value={reason} onChange={e => setReason(e.currentTarget.value)} />
				<p className="note">Saved in the review history. Leave out personal details.</p>
				{failure && <p role="alert" className="bad">{failure}</p>}
			</Form>
		</Card>
	</Dialog>
}

// Only the scoped history RPC is used, even by an operator with audit access.
export function ScimHistory({ tenant, row, close }: { tenant: Uint8Array; row: ScimReview | null; close: () => void }) {
	const { call, data, state } = useCall(TenantService.method.scimHistory)
	const [page, setPage] = useState(0)
	const load = (page: number) => {
		setPage(page)
		void call({ ref: ref(tenant), page, ...(row && { review: row.id }) }).catch(() => {})
	}
	useEffect(() => { load(0) }, [tenant, row, call])
	const title = row ? 'Request history' : 'SCIM history'
	return <Dialog open frame={false} aria-label={title} onClose={close}>
		<Card title={title} close={close} closeLabel="Close" footer={<CardActions>
			{(page > 0 || data?.more) && <>
				<Button type="button" disabled={page === 0 || state === 'pending'} onClick={() => load(page - 1)}>Previous</Button>
				<Button type="button" disabled={!data?.more} onClick={() => load(page + 1)}>Next</Button>
			</>}
			<Button type="button" onClick={close}>Done</Button>
		</CardActions>}>
			<div className="scim-history">
				{row && <p><strong><bdi>{person(row)}</bdi></strong> · {action(row.action)}<small>Review {uuid(row.id)}</small></p>}
				{state === 'pending' && <p role="status">Reading history…</p>}
				{state === 'error' && <div className="actions">
					<p role="alert">Could not load SCIM history.</p>
					<Button type="button" onClick={() => load(page)}>Retry</Button>
				</div>}
				{data && (data.events.length === 0 ? <p>No events recorded.</p> :
					<ol aria-label="Review timeline">{data.events.map(event => <li key={uuid(event.id)}>
						<strong>{event.kind.replace(/^scim\./, '').replaceAll('_', ' ')}</strong>
						{event.affected > 0 && <> · {event.affected} affected</>}
						<small>{date(event.dateCreated)}</small>
						{event.action && <p>{action(event.action)}{event.trigger && <> · {trigger(event.trigger)}</>}</p>}
						{event.reason && <p><bdi>{event.reason}</bdi></p>}
						{uuid(event.actor) && <small>Actor {uuid(event.actor)}</small>}
						{uuid(event.holder) && <small>Holder {uuid(event.holder)}</small>}
						{uuid(event.review) && <small>Review {uuid(event.review)}</small>}
						{uuid(event.parent) && <small>Parent event {uuid(event.parent)}</small>}
						<small>Event {uuid(event.id)}</small>
					</li>)}</ol>)}
			</div>
		</Card>
	</Dialog>
}
