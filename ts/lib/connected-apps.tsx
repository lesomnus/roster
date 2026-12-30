import { timestampDate, type Timestamp } from '@bufbuild/protobuf/wkt'
import { Button, Card, CardActions, Dialog, Section, SectionHeading } from '@lesomnus/nox'
import { useCall } from '@lesomnus/payday/react'
import { useId, useRef, useState } from 'react'

import { HolderService, type ConnectedApp } from '#gen/roster/payday/holder_svc_pb.js'
import { ref, type May } from '#lib/tenant/parts.js'
import './connected-apps.css'

function when(value: Timestamp) {
	const date = timestampDate(value)
	return <time dateTime={date.toISOString()}>{date.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}</time>
}

const label = (app: ConnectedApp) => app.name || app.clientId

// One entry represents all the grants for a client at this issuer. Show
// only metadata the issuer actually returned, with no client-supplied links.
function AppDetails({ app }: { app: ConnectedApp }) {
	return <div className="grant-summary">
		<strong><bdi>{label(app)}</bdi></strong>
		{app.name && app.name !== app.clientId && <code><bdi>{app.clientId}</bdi></code>}
		<dl>
			{app.scopes.length > 0 && <><dt>Scopes</dt><dd>{app.scopes.join(', ')}</dd></>}
			{app.audiences.length > 0 && <><dt>Audience</dt><dd>{app.audiences.join(', ')}</dd></>}
			{app.dateGranted && <><dt>Granted</dt><dd>{when(app.dateGranted)}</dd></>}
			{app.dateExpired && <><dt>Expires</dt><dd>{when(app.dateExpired)}</dd></>}
			{app.dateUsed && <><dt>Last used</dt><dd>{when(app.dateUsed)}</dd></>}
		</dl>
	</div>
}

type Props = { holder: Uint8Array; alias?: string; may: May }

export function ConnectedApps(props: Props) {
	if (!props.may('/roster.HolderService/ConnectedApps')) return null
	return <Grants {...props} />
}

function Grants({ holder, alias, may }: Props) {
	// Opening the section requests fresh issuer data for just this holder.
	// A cached directory list must never trigger an issuer request per row.
	const list = useCall(HolderService.method.connectedApps)
	const revoke = useCall(HolderService.method.revokeGrant)
	const [open, setOpen] = useState(false)
	const [target, setTarget] = useState<ConnectedApp | 'all'>()
	const [failure, setFailure] = useState(false)
	const [notice, setNotice] = useState('')
	const cancel = useRef<HTMLButtonElement>(null)
	const busy = useRef(false)
	const description = useId()
	const data = list.data
	const pending = revoke.state === 'pending'
	const loading = list.state === 'pending'
	const canWrite = may('/roster.HolderService/RevokeGrant')
	const refresh = () => {
		// useCall exposes failures through list.state. Issuer response
		// bodies and transport error text do not belong on the page.
		void list.call({ ref: ref(holder) }).catch(() => {})
	}
	const ask = (selection: ConnectedApp | 'all') => {
		setFailure(false)
		setNotice('')
		setTarget(selection)
	}
	const dismiss = () => { if (!busy.current) setTarget(undefined) }
	const submit = async () => {
		if (!target || !data || busy.current || !canWrite || !(target === 'all' ? data.canRevokeAll : data.canRevoke)) return
		busy.current = true
		setFailure(false)
		try {
			await revoke.call({
				ref: ref(holder), issuer: data.issuer,
				...(target === 'all' ? { all: true } : { clientId: target.clientId }),
			})
			setTarget(undefined)
			setNotice(target === 'all' ? 'Revoked access for all apps.' : 'Revoked access for ' + label(target) + '.')
			refresh()
		} catch {
			setFailure(true)
		} finally {
			busy.current = false
		}
	}
	const title = target === 'all' ? 'Revoke all app access?' : 'Revoke app access?'
	return <Section className="connected-apps" aria-label="Connected apps">
		<div className="grant-row">
			<SectionHeading title="Connected apps" />
			<Button type="button" aria-expanded={open} disabled={pending || loading} onClick={() => {
				setNotice('')
				setOpen(!open)
				if (!open) refresh()
			}}>{open ? 'Close' : 'Manage apps'}</Button>
		</div>
		{open && <>
			{notice && <p role="status">{notice}</p>}
			{loading && <p role="status">Checking app access…</p>}
			{list.state === 'error' && <div className="grant-row">
				<p role="alert">Could not load connected apps.</p>
				<Button type="button" onClick={refresh}>Retry</Button>
			</div>}
			{data && !data.enabled && <p role="status">App management is unavailable.</p>}
			{data?.enabled && <>
				<div className="grant-row">
					<p className="grant-hint">Issuer <bdi>{data.issuer}</bdi></p>
					<Button type="button" disabled={pending} onClick={() => { setNotice(''); refresh() }}>Refresh</Button>
				</div>
				{data.partial && <p className="grant-hint">This list can be incomplete. The issuer may omit apps that skipped consent.</p>}
				{data.items.length === 0 ? <p>No app grants reported by this issuer.</p> :
					<ul>{data.items.map(app => <li key={app.clientId} className="grant-row">
						<AppDetails app={app} />
						{canWrite && data.canRevoke && <Button type="button" disabled={pending} aria-label={'Revoke ' + label(app)}
							onClick={() => ask(app)}>Revoke</Button>}
					</li>)}</ul>}
				{canWrite && data.canRevokeAll && (data.partial || data.items.length > 0) &&
					<Button type="button" className="grant-all" disabled={pending} onClick={() => ask('all')}>Revoke all app access</Button>}
			</>}
		</>}
		{target && data && <Dialog open onClose={dismiss} frame={false} dismissible={!pending}
			aria-label={title} aria-describedby={description} initialFocus={cancel}>
			<Card title={title} close={dismiss} closeLabel="Close" closeDisabled={pending} footer={<CardActions>
				<Button ref={cancel} type="button" disabled={pending} onClick={dismiss}>Cancel</Button>
				<Button type="button" className="grant-danger" loading={pending} onClick={submit}>Revoke access</Button>
			</CardActions>}>
				<div className="grant-confirm" id={description}>
					<p>Revoke access for {alias ? <strong><bdi>{alias}</bdi></strong> : 'your account'} at <bdi>{data.issuer}</bdi>?</p>
					{target === 'all'
						? <p>This affects every app at this issuer, including apps missing from the list.</p>
						: <p>This affects <strong><bdi>{label(target)}</bdi></strong> (<bdi>{target.clientId}</bdi>) on every device.</p>}
					<p>The affected apps cannot refresh this access. Issued access tokens may work until they expire.
						This does not end browser sessions or block future sign-ins.</p>
					{failure && <p role="alert">Could not confirm revocation. Refresh the list to check access or try again.</p>}
				</div>
			</Card>
		</Dialog>}
	</Section>
}
