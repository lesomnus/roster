import { Button, Section, Table as NoxTable, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@lesomnus/nox'
import { Choice, Form, Input } from '#lib/presentation.js'
/**
 * The directories a tenant's people arrive through: its `Connection` rows.
 *
 * What a deployment keeps here is what a **login app** needs to talk to a
 * provider -- the issuer, the client id, and the client secret or where it is
 * kept. roster is not the relying party: it validates no token, sends no
 * secret anywhere, and has no opinion about which provider a tenant uses.
 *
 * # The secret
 *
 * A tenant's own provider issues roster's client a secret, and the connection
 * keeps it, sealed (`secret_ref` says `roster:kept`): it is typed here, sent
 * once, and never read back -- no read answers it, only the front doors at a
 * sign-in (`ConnectionService/Reveal`). So the field is a password field
 * filled from nothing, inside the form and out of React's state, and the form
 * is gone or reset once the write lands ([SecretField]).
 *
 * A **reference** (`env:NAME`) names a secret of the deployment's, and is the
 * operator's to write: this console draws it as text, and offers only to take
 * it away, as it does a kept one.
 *
 * @module
 */

import { useState } from 'react'
import { useCall, useQuery } from '@lesomnus/payday/react'

import { ConnectionService } from '#gen/app/connection_svc_pb.js'
import { HostProofService, HostService, MailDomainService } from '#gen/app/host_svc_pb.js'

// when is a moment written the way somebody reads one, or nothing.
/**
 * Arrives is the tab, under one tenant.
 *
 * `may` is `Me.Get`'s answer about whoever is signed in, passed down rather
 * than asked again: it decides what is worth **drawing** and never what is
 * allowed. The server refuses either way.
 */

import { by, ref as at, said, uuid, when } from './parts.js'
import { KEPT, SecretField, secretOf, secretSaid } from './secret.js'
import { Bar, Fill, Menu, Sheet } from '#lib/ui.js'

export function Connections(props: {
	tenant: { id?: Uint8Array; alias?: string } | undefined
	may: (m: string) => boolean
}): React.ReactNode {
	const id = props.tenant?.id
	if (id === undefined) return null

	return (
		<Section className="within">
			<h3>{props.tenant?.alias}</h3>
			<ConnectionList tenant={id} may={props.may} />
		</Section>
	)
}

function ConnectionList(props: { tenant: Uint8Array; may: (m: string) => boolean }): React.ReactNode {
	const vs = useQuery(ConnectionService.method.list, by(props.tenant))
	const add = useCall(ConnectionService.method.add)
	const update = useCall(ConnectionService.method.update)
	const erase = useCall(ConnectionService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [editing, setEditing] = useState<string | null>(null)
	const [bad, setBad] = useState<string | null>(null)
	const [adding, openAdd] = useState(false)

	// Over what was read: `ConnectionService` has no `Search`, and the placeholder
	// says how many it is narrowing rather than passing for a search of the table.
	const [find, setFind] = useState('')

	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <p className="bad">{said(vs.error)}</p>

	const all = (vs.data?.items ?? []).filter((v) => !gone.includes(uuid(v.id)))
	const q = find.trim().toLowerCase()
	const items = q === '' ? all : all.filter((v) => `${v.name} ${v.issuer}`.toLowerCase().includes(q))

	return (
		<Section>
			<h4>connections</h4>
			<p className="note">
				Where this customer's people authenticate — Entra, Google, GitHub — and
				roster's client there: the issuer, the client id and the scopes are
				public, and a client secret typed here is kept sealed and never shown
				again, not even here.
				A secret of the deployment's is the operator's to name, and here it is
				only kept or taken away.
			</p>
			<p className="note">
				<code>subject</code> is which claim of the token names the person: <code>sub</code>{' '}
				unless it says otherwise, and <code>oid</code> for Entra, whose <code>sub</code> is
				one per app and whose <code>oid</code> is what a directory provisioning them sends.
				Moving to <code>oid</code> moves everybody at their next sign-in; moving back is
				the deployment's.
			</p>

			<Bar>
				<Input
					className="find"
					type="search"
					aria-label="filter providers"
					placeholder={`filter these ${all.length}`}
					value={find}
					onChange={(e) => setFind(e.target.value)}
				/>
				<Fill />
				<Button
					variant="solid" className="add"
					disabled={!props.may('/roster.ConnectionService/Add')}
					onClick={() => openAdd(true)}
				>
					add provider
				</Button>
			</Bar>

			{items.length === 0 && (
				<p className="none">
					{all.length === 0
						? 'no providers yet — people here sign in with a password, or not at all'
						: 'none of these match'}
				</p>
			)}
			{items.length > 0 && (
				<NoxTable>
					<TableHeader>
						<TableRow>
							<TableHead>name, and the issuer it is</TableHead>
							<TableHead>client id, and the scopes asked for</TableHead>
							<TableHead>secret</TableHead>
							<TableHead />
						</TableRow>
					</TableHeader>
					<TableBody>
						{items.map((v) =>
							editing === uuid(v.id) ? (
								<TableRow key={uuid(v.id)} className="editing">
									<TableCell className="mono">{v.name}</TableCell>
									<TableCell colSpan={3}>
										<Form
											className="edit connection"
											onSubmit={(e) => {
												e.preventDefault()
												const f = new FormData(e.currentTarget)
												const scopes = String(f.get('scopes') ?? '')
													.split(/[\s,]+/)
													.map((s) => s.trim())
													.filter((s) => s !== '')
												setBad(null)
												// Sent and not kept: the call takes it, and
												// the form it was typed in is gone once the
												// write lands.
												void update
													.call({
														ref: { key: { case: 'id', value: v.id } },
														dateUpdated: v.dateUpdated,
														issuer: String(f.get('issuer') ?? '').trim(),
														clientId: String(f.get('client_id') ?? '').trim(),
														scopes,
														...secretOf(f),
														subjectClaim: String(f.get('subject_claim') ?? ''),
														desc: String(f.get('desc') ?? '').trim(),
													})
													.then(() => setEditing(null))
													.catch((e: unknown) => setBad(said(e)))
											}}
										>
											<Input name="issuer" defaultValue={v.issuer} required autoFocus />
											{v.secretRef === KEPT && (
												<p className="note">
													To change the issuer, type its client secret again below.
												</p>
											)}
											<Input name="client_id" defaultValue={v.clientId} required />
											<Input name="scopes" label="scopes beyond openid" defaultValue={v.scopes.join(' ')} />
											<SecretField secretRef={v.secretRef} />
											{v.secretRef !== '' && v.secretRef !== KEPT && (
												<p className="note">
													The secret is the deployment's, <code>{v.secretRef}</code>; one typed
													here replaces it with one this connection keeps.
												</p>
											)}
											<Subject value={v.subjectClaim} />
											<Input name="desc" label="note" defaultValue={v.desc} />
											<Button type="submit" disabled={update.state === 'pending'}>
												save
											</Button>
											<Button type="button" onClick={() => setEditing(null)}>
												cancel
											</Button>
										</Form>
									</TableCell>
								</TableRow>
							) : (
							<TableRow key={uuid(v.id)}>
								{/* The name is what a row elsewhere points at and the issuer is
								    what it means; one is copied and one is read, so they are a
								    line each rather than two columns to scan across. */}
								<TableCell className="mono">
									{v.name}
									<span className="under">{v.issuer}</span>
								</TableCell>
								<TableCell className="mono">
									{v.clientId}
									<span className="under">
										{v.scopes.join(' ')}
										{v.subjectClaim !== '' && ` · subject ${v.subjectClaim}`}
									</span>
								</TableCell>
								<TableCell className="mono">{secretSaid(v.secretRef)}</TableCell>
								<TableCell className="acts">
									<Button disabled={!props.may('/roster.ConnectionService/Update')} onClick={() => setEditing(uuid(v.id))}>
										edit
									</Button>
									<Menu
										label={`more for ${v.name}`}
										items={[
											{
												label: 'take the secret away',
												disabled: v.secretRef === '' || !props.may('/roster.ConnectionService/Update'),
												run: () => {
													setBad(null)
													void update
														.call({
															ref: { key: { case: 'id', value: v.id } },
															dateUpdated: v.dateUpdated,
															secretRef: '',
														})
														.catch((e: unknown) => setBad(said(e)))
												},
											},
											{
												label: 'remove provider',
												danger: true,
												disabled: !props.may('/roster.ConnectionService/Erase'),
												run: () => {
													setBad(null)
													void erase
														.call({ key: { case: 'id', value: v.id } })
														.then(() => setGone((was) => [...was, uuid(v.id)]))
														.catch((e: unknown) => setBad(said(e)))
												},
											},
										]}
									/>
								</TableCell>
							</TableRow>
							),
						)}
					</TableBody>
				</NoxTable>
			)}

			{bad !== null && <p className="bad">{bad}</p>}

			<Sheet at={adding} onClose={() => openAdd(false)} title="add a provider" bad={bad}>
			<Form
				className="connection"
				onSubmit={(e) => {
					e.preventDefault()
					const form = e.currentTarget
					const f = new FormData(form)
					const name = String(f.get('name') ?? '').trim()
					const issuer = String(f.get('issuer') ?? '').trim()
					const clientId = String(f.get('client_id') ?? '').trim()
					if (name === '' || issuer === '' || clientId === '') return

					const scopes = String(f.get('scopes') ?? '')
						.split(/[\s,]+/)
						.map((s) => s.trim())
						.filter((s) => s !== '')

					setBad(null)
					void add
						.call({
							tenant: at(props.tenant),
							name,
							issuer,
							clientId,
							scopes,
							...secretOf(f),
							subjectClaim: String(f.get('subject_claim') ?? ''),
							desc: String(f.get('desc') ?? '').trim(),
						})
						.then(() => {
							form.reset()
							openAdd(false)
						})
						.catch((e: unknown) => setBad(said(e)))
				}}
			>
				{/* The name is what `Identity.provider` and `MailDomain.provider`
				    use, chosen once: a name that changed would make the same
				    person a new person. */}
				<Input name="name" placeholder="entra" required />
				<Input name="issuer" placeholder="https://login.microsoftonline.com/…/v2.0" required />
				<Input name="client_id" required />
				<Input name="scopes" label="scopes beyond openid" placeholder="e.g. email" />
				<SecretField secretRef="" />
				<Subject value="" />
				<Input name="desc" label="note" />
				<Button
					type="submit"
					disabled={add.state === 'pending' || !props.may('/roster.ConnectionService/Add')}
				>
					add provider
				</Button>
			</Form>
			</Sheet>
		</Section>
	)
}

// Subject is which claim of a token names the person at this connection, as a
// choice of the two a front door reads (`Connection.subject_claim`).
function Subject(props: { value: string }) {
	return (
		<Choice name="subject_claim" aria-label="subject claim" defaultValue={props.value}>
			<option value="">subject: sub</option>
			<option value="oid">subject: oid (Entra)</option>
		</Choice>
	)
}
