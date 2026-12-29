import { Avatar, Button, FormField, ValueMenu, Section, SectionColumn, SectionGroup, SectionHeading, Skeleton, Switch, Table as NoxTable, TableBody, TableCell, TableHead, TableRow } from '@lesomnus/nox'
import { ErrorPopover, Form, Input, Textarea } from '#lib/presentation.js'
/**
 * The tenant itself: what it is, and what it says about itself.
 *
 * Every other screen beside this one lists a tenant's **rows** -- its holders, its
 * hosts, its roles. This one is the row those are all inside, which is why it is
 * the head of the sidebar rather than an entry in it: the button that says which
 * tenant is the button that opens the tenant.
 *
 * # Why it reads the row it was told about
 *
 * Its siblings take `{ id, alias }` and filter by it, and this takes the same --
 * but it needs the fields as well as the identity, so it reads them here rather
 * than having them handed down. That costs one call on one screen and buys a
 * screen that can be mounted anywhere the others can, which is the whole of why
 * `ts/lib/tenant/` is one directory: what differs between the two consoles is who
 * is calling and which listener answers, and neither is a thing a tenant's own
 * fields know about.
 *
 * On the admin listener that read is answered for whichever tenant was named, and
 * through the wall it can only ever answer with the caller's. The screen is the
 * same either way, because in both cases it was told which one.
 *
 * # What is read and what is written
 *
 * `Tenant.Get` draws it, and `Tenant.Update` is what the form calls -- so a caller
 * whose role covers the first and not the second gets the page and a form that
 * says which permission it wants. Not a hidden form: somebody who cannot change a
 * tenant is still owed the ability to read what it currently says, and a screen
 * that vanished would leave them unable to tell a missing permission from a
 * missing tenant.
 *
 * `dateUpdated` goes back with the write. It is payday's version column, so a
 * second person saving the same tenant from another tab is refused rather than
 * silently last-wins.
 *
 * # A tenant a file declares
 *
 * Is the file's in what the file says of it: its name, its note, its labels and
 * each key of its settings the file says, which the row lists in
 * `roster.declared.config` (`server/core/tenant.go`, `mayUpdateDeclared`). Those
 * are shown and not edited here, saying which file, and go back as they were
 * read, which is no change; the labels do not go back at all, since they carry
 * `roster.declared`, which no caller sends. The settings the file leaves out
 * are the tenant's and are edited as any tenant's are. A declared tenant
 * without that label was written by a build before it, and every setting of it
 * is the file's.
 *
 * @module
 */

import { useRef, useState } from 'react'
import { clone, create } from '@bufbuild/protobuf'
import { useApp, useCall, useQuery } from '@lesomnus/payday/react'
import { MeService } from '#gen/app/me_pb.js'
import { ProfileProviderService } from '#gen/app/profile_provider_svc_pb.js'
import { TenantProfiles } from './profile-providers.js'

import {
	TenantConfigSchema,
	ProfileRuleSchema,
	TenantEnrol,
	TenantProfileSchema,
	type TenantConfig,
	type Tenant as TenantRow,
} from '#gen/roster/payday/tenant_pb.js'
import { TenantService } from '#gen/roster/payday/tenant_svc_pb.js'

import { ref, said, uuid, when, type May } from './parts.js'

// The labels a tenant a file declares carries: which file, and which keys of
// its settings the file says (`rstr/tenant.go`). Written by what applies the
// file, and by no caller.
const declared = 'roster.declared'
const declaredConfig = 'roster.declared.config'

export function Tenant(props: {
	tenant: { id?: Uint8Array; alias?: string } | undefined
	may: May
	overview?: boolean
}): React.ReactNode {
	const id = props.tenant?.id
	if (id === undefined) return null
	if (props.overview) return <Row key={uuid(id)} tenant={id} may={props.may} overview />

	return (
		<Section className="within">
			<h3>{props.tenant?.alias}</h3>
			<Row tenant={id} may={props.may} />
		</Section>
	)
}

export function TenantSettingsSkeleton() {
	const field = (label: string, height?: number) => <FormField label={label}>
		<Skeleton variant="rect" className="holder-profile-input-placeholder" height={height} />
	</FormField>
	return <SectionColumn aria-busy="true">
		<Section className="holder-profile-placeholder">
			<header className="holder-profile-header"><Skeleton variant="circle" width={48} /><Skeleton width="30%" /></header>
			<div className="tenant-detail-fields">{field('name')}{field('note')}{field('labels', 120)}</div>
		</Section>
		<Section className="holder-profile-placeholder">
			<SectionHeading title="Directory" />
			<div className="tenant-policy-fields">{field('Front door URL')}{field('Enrolment', 57)}</div>
			<DirectoryActions disabled />
		</Section>
		<SectionGroup columns={3} collapseAt={400} className="tenant-policy-cards">
			{Object.keys(policyIcons).map(key => <Section key={key} className="tenant-policy-card holder-detail-placeholder">
				<Skeleton variant="rect" />
			</Section>)}
		</SectionGroup>
	</SectionColumn>
}

function Row(props: { tenant: Uint8Array; may: May; overview?: boolean }): React.ReactNode {
	const { queries } = useApp()
	const v = useQuery(TenantService.method.get, { ref: ref(props.tenant) })
	const update = useCall(TenantService.method.update)
	const [bad, setBad] = useState<string | null>(null)
	const queue = useRef<Promise<TenantRow> | null>(null)
	const [errorAnchor, setErrorAnchor] = useState<HTMLElement | null>(null)

	if (v.state === 'pending') return props.overview ? <TenantSettingsSkeleton /> : <p className="loading">…</p>
	if (v.state === 'error') return <p className="error">{said(v.error)}</p>

	const t = v.data
	if (t === undefined) return null

	const labels = Object.entries(t.labels ?? {})
		.map(([k, v]) => `${k}=${v}`)
		.join('\n')

	const mayWrite = props.may('/roster.TenantService/Update')

	// What a file says of this tenant, and which file: see the top of this file.
	const from = t.labels?.[declared]
	const keys = t.labels?.[declaredConfig]
	const files = (key: string): boolean =>
		from !== undefined && (keys === undefined || keys.split(',').includes(key))
	const fileSays = from === undefined ? undefined : `declared in ${from}, and changed there`
	const ofFile = (key: string): string | undefined => (files(key) ? fileSays : undefined)

	// Update replaces config and checks dateUpdated. Apply each change to the
	// preceding response, including when a text field blurs on a card click.
	const saveChange = async (anchor: HTMLElement, apply: (row: TenantRow) => Promise<TenantRow>) => {
		if (!mayWrite) return false
		setBad(null)
		const previous = queue.current ?? Promise.resolve(t)
		const write = previous.then(apply)
		const tail = write.catch(() => previous)
		queue.current = tail
		try {
			await write
			return true
		} catch (error) {
			setErrorAnchor(anchor)
			setBad(said(error))
			return false
		} finally {
			if (queue.current === tail) queue.current = null
		}
	}
	const saveField: SaveField = async (name, value, anchor) => {
		const saved = await saveChange(anchor, async (row) => {
			const request = { ref: ref(row.id), dateUpdated: row.dateUpdated }
			if (name === 'name' || name === 'desc') return update.call({ ...request, [name]: value.trim() })
			if (name === 'labels') {
				if (value.split('\n').some(line => line.trim() && !/^[^=\s][^=]*=/.test(line.trim()))) {
					throw new Error('Enter one key=value pair per line.')
				}
				if (!value.trim()) throw new Error('The last label cannot be removed here.')
				return update.call({ ...request, labels: parseLabels(value) })
			}
			const field = new FormData()
			field.set(name, value)
			const key = name === 'fill' ? 'profile.fill' : name
			const config = settled(row.config, field, (k) => k !== key || files(k))
			return update.call({ ...request, config })
		})
		if (!saved && (anchor instanceof HTMLInputElement || anchor instanceof HTMLTextAreaElement) && anchor.value === value) {
			anchor.value = anchor.defaultValue
		}
	}
	const savePolicy = props.overview ? saveField : undefined
	const providers = <TenantProfiles key={uuid(props.tenant)} tenant={props.tenant} profile={t.config?.profile}
		may={props.may} files={files} save={async (anchor, next) => {
			const saved = await saveChange(anchor, row => {
				const config = row.config ? clone(TenantConfigSchema, row.config) : create(TenantConfigSchema)
				const profile = config.profile ??= create(TenantProfileSchema)
				if (!files('profile.default_provider')) profile.defaultProvider = next.defaultProvider
				if (!files('profile.personal_types')) profile.personalTypes = next.personalTypes
				if (!files('profile.enforced')) profile.enforced = next.enforced.map(rule => create(ProfileRuleSchema, rule))
				return update.call({ ref: ref(row.id), dateUpdated: row.dateUpdated, config })
			})
			if (saved) {
				queries.forget(ProfileProviderService.method.mine)
				queries.forget(ProfileProviderService.method.resolve)
				queries.forget(MeService.method.get)
			}
			return saved
		}} />

	const identity = (
		<>
			{/* The identity first, and read-only because none of it is a field: the
			    alias is how every reference to this tenant is written, and the dates
			    are stamps. A screen that offered to edit them would be offering a
			    write the server refuses. */}
			{!props.overview && <h4>what it is</h4>}
			<NoxTable className="facts">
				<TableBody>
					<TableRow>
						<TableHead scope="row">alias</TableHead>
						<TableCell>{t.alias}</TableCell>
					</TableRow>
					<TableRow>
						<TableHead scope="row">id</TableHead>
						<TableCell>
							<code>{uuid(t.id)}</code>
						</TableCell>
					</TableRow>
					<TableRow>
						<TableHead scope="row">created</TableHead>
						<TableCell>{when(t.dateCreated)}</TableCell>
					</TableRow>
					<TableRow>
						<TableHead scope="row">updated</TableHead>
						<TableCell>{when(t.dateUpdated)}</TableCell>
					</TableRow>
				</TableBody>
			</NoxTable>
		</>
	)
	const fileNote = from !== undefined && <p className="note">
		Declared in <code>{from}</code>. Settings managed by that file are read-only here.
	</p>
	const profile = <>
		<Input name="name" defaultValue={t.name} readOnly={from !== undefined || (props.overview && !mayWrite)} title={fileSays} />
		<Input name="desc" label="note" defaultValue={t.desc} readOnly={from !== undefined || (props.overview && !mayWrite)} title={fileSays} />
		<Textarea
			name="labels"
			placeholder="one per line, e.g. brand=Contoso"
			defaultValue={labels}
			rows={3}
			readOnly={from !== undefined || (props.overview && !mayWrite)}
			title={fileSays}
		/>
	</>
	const password = <PolicyToggle name="password" label="a password is a way in here" defaultChecked={t.config?.password ?? true}
		title={ofFile('password')} disabled={files('password') || (props.overview && !mayWrite)}
		icon="password" caption="Password" description="Allow password sign-in." save={savePolicy} />
	const secondFactor = <PolicyToggle name="second_factor" label="a password signs nobody in without a second factor"
		defaultChecked={t.config?.secondFactor ?? false} title={ofFile('second_factor')}
		disabled={files('second_factor') || (props.overview && !mayWrite)}
		icon="factor" caption="Second factor" description="Require a second factor with passwords." save={savePolicy} />
	const recoveryCodes = <PolicyToggle name="recovery_codes" label="people may keep recovery codes, each good once in place of a second factor"
		defaultChecked={t.config?.recoveryCodes ?? false} title={ofFile('recovery_codes')}
		disabled={files('recovery_codes') || (props.overview && !mayWrite)}
		icon="codes" caption="Recovery codes" description="Allow one-time backup codes." save={savePolicy} />
	const recoveryLink = props.overview ? recoveryLinkKinds.map(([kind, label, caption]) =>
		<PolicyToggle key={kind} name={kind} label={label} icon={kind} caption={caption}
			description={`Allow ${label} after a recovery link.`}
			defaultChecked={t.config?.recoveryLink.includes(kind) ?? false}
			title={ofFile('recovery_link')} disabled={files('recovery_link') || !mayWrite}
			save={async (_, value, anchor) => {
				// Each card changes one member of the list returned by the preceding write.
				await saveChange(anchor, row => {
					const config = row.config ? clone(TenantConfigSchema, row.config) : create(TenantConfigSchema)
					config.recoveryLink = recoveryLinkKinds.map(([k]) => k)
						.filter(k => k === kind ? value === 'on' : config.recoveryLink.includes(k))
					return update.call({ ref: ref(row.id), dateUpdated: row.dateUpdated, config })
				})
			}} />
	) : <fieldset className="check" title={ofFile('recovery_link')} disabled={files('recovery_link')}>
		<legend>a recovery link is finished by</legend>
		{recoveryLinkKinds.map(([kind, label]) => <label key={kind} className="check">
			<input type="checkbox" name="recovery_link" value={kind} defaultChecked={t.config?.recoveryLink.includes(kind)} />
			{label}
		</label>)}
	</fieldset>
	const routedOnly = <PolicyToggle name="routed_only" defaultChecked={t.config?.routedOnly ?? false}
		label="people with an address at one of this tenant's mail domains that names a connection sign in through that connection only"
		title={ofFile('routed_only')} disabled={files('routed_only') || (props.overview && !mayWrite)}
		icon="domain" caption="Enforce domain SSO" description="Require SSO via the provider assigned to each mail domain." save={savePolicy} />
	const fill = <PolicyToggle name="fill" defaultChecked={t.config?.profile?.fill ?? false}
		label={`a sign-in fills a blank name and picture, from ${t.config?.profile?.slackSecretRef ? 'Slack' : 'the directory'}`}
		title={ofFile('profile.fill')} disabled={files('profile.fill') || (props.overview && !mayWrite)}
		icon="profile" caption="Profile autofill" description={`Fill missing names and pictures from ${t.config?.profile?.slackSecretRef ? 'Slack' : 'the directory'} at sign-in.`} save={savePolicy} />
	const leave = <PolicyToggle name="leave" label="people here may delete their own account" defaultChecked={t.config?.leave ?? false}
		title={ofFile('leave')} disabled={files('leave') || (props.overview && !mayWrite)}
		icon="delete" caption="Account deletion" description="Allow holders to delete their own accounts." save={savePolicy} />
	const frontDoor = <Input
		name="front_door"
		label="Front door URL"
		placeholder="https://account.contoso.example"
		defaultValue={t.config?.frontDoor ?? ''}
		readOnly={files('front_door') || (props.overview && !mayWrite)}
		title={ofFile('front_door')}
	/>
	const policy = <>
		{password}{frontDoor}{fill}{leave}
		<label title={ofFile('enrol')}>
			who a sign-in through a directory lets in{' '}
			<select name="enrol" defaultValue={String(t.config?.enrol ?? TenantEnrol.UNSPECIFIED)} disabled={files('enrol') || (props.overview && !mayWrite)}>
				<option value={TenantEnrol.UNSPECIFIED}>whoever the front door lets in</option>
				<option value={TenantEnrol.INVITED}>only somebody already linked</option>
				<option value={TenantEnrol.EXPECTED}>and somebody entered here, by address</option>
				<option value={TenantEnrol.DOMAINS}>
					and anybody at a mail domain here, through the connection it names
				</option>
				<option value={TenantEnrol.ENROLLING}>and anybody a directory vouches for</option>
			</select>
		</label>
		<p className="note">this narrows the front door&apos;s own policy and never widens it</p>
		{routedOnly}{secondFactor}{recoveryCodes}{recoveryLink}
	</>

	function submit(event: React.FormEvent<HTMLFormElement>) {
		event.preventDefault()
		if (!mayWrite || update.state === 'pending' || t === undefined) return
		const f = new FormData(event.currentTarget)
		setBad(null)
		void update.call({
			ref: ref(t.id),
			dateUpdated: t.dateUpdated,
			name: from !== undefined ? t.name : String(f.get('name') ?? '').trim(),
			desc: from !== undefined ? t.desc : String(f.get('desc') ?? '').trim(),
			labels: from !== undefined ? {} : parseLabels(String(f.get('labels') ?? '')),
			config: settled(t.config, f, files),
		}).catch((e: unknown) => setBad(said(e)))
	}

	const busy = update.state === 'pending'
	if (!props.overview) return <>
		{identity}
		<h4>what it says about itself</h4>
		{!mayWrite && <p className="none">this needs /roster.TenantService/Update</p>}
		{fileNote}
		<Form className="profile" onSubmit={submit}>
			{profile}{policy}
			<Button type="submit" disabled={busy || !mayWrite}>save</Button>
		</Form>
		{bad !== null && <p className="bad">{bad}</p>}
		{providers}
	</>

	const name = t.name || t.alias
	const date = when(t.dateCreated)
	return <SectionColumn role="form" aria-label="Tenant settings">
		<Section aria-label="Tenant identity"
			onKeyDown={(event) => {
				if (event.key === 'Enter' && !event.nativeEvent.isComposing && event.target instanceof HTMLInputElement) {
					event.preventDefault()
					event.target.blur()
				}
			}}
			onBlur={({ target }) => {
				if (!(target instanceof HTMLInputElement || target instanceof HTMLTextAreaElement)) return
				if (target.readOnly || !target.name || target.value === target.defaultValue) return
				void saveField(target.name, target.value, target)
			}}>
			<header className="holder-profile-header">
				<Avatar name={name} size={48} className="tenant-detail-monogram" aria-hidden="true" />
				<div className="holder-profile-identity"><h4>{name}</h4><small>{t.alias}</small></div>
				{date !== '' && <div className="holder-profile-joined"><small>Created</small><time className="mono" dateTime={date}>{date}</time></div>}
			</header>
			{fileNote}
			<div className="tenant-detail-fields">{profile}</div>
		</Section>
		<DirectorySettings config={t.config} mayWrite={mayWrite} ofFile={ofFile}
			onCancel={() => setBad(null)}
			onSave={(fields, anchor) => saveChange(anchor, (row) => update.call({
				ref: ref(row.id), dateUpdated: row.dateUpdated,
				config: settled(row.config, fields, key => !fields.has(key) || files(key)),
			}))} />
		{!mayWrite && <p className="none">This requires /roster.TenantService/Update.</p>}
		<SectionGroup columns={3} collapseAt={400} role="region" aria-label="Configuration" className="tenant-policy-cards">
			{password}{secondFactor}{recoveryCodes}{recoveryLink}{fill}{leave}{routedOnly}
		</SectionGroup>
		{providers}
		<ErrorPopover anchor={errorAnchor} message={bad} onDismiss={() => setBad(null)} />
	</SectionColumn>
}

type SaveField = (name: string, value: string, anchor: HTMLElement) => Promise<void>

function parseLabels(text: string) {
	const labels: Record<string, string> = {}
	for (const line of text.split('\n')) {
		const i = line.indexOf('=')
		if (i > 0) labels[line.slice(0, i).trim()] = line.slice(i + 1).trim()
	}
	return labels
}

const enrolmentOptions = [
	{ value: String(TenantEnrol.UNSPECIFIED), label: 'Front door default', description: 'Use the front door’s enrolment policy.' },
	{ value: String(TenantEnrol.INVITED), label: 'Linked identities only', description: 'Require an existing directory link.' },
	{ value: String(TenantEnrol.EXPECTED), label: 'Existing holders', description: 'Also match holders by verified email.' },
	{ value: String(TenantEnrol.DOMAINS), label: 'Matching mail domains', description: 'Also allow verified email via the assigned connection.' },
	{ value: String(TenantEnrol.ENROLLING), label: 'All directory users', description: 'Allow anyone authenticated by the directory.' },
]

function DirectoryActions({ disabled, onCancel, onSave }: {
	disabled: boolean
	onCancel?: () => void
	onSave?: (anchor: HTMLButtonElement) => void
}) {
	return <div role="group" aria-label="Directory changes" className="holder-profile-actions">
		<Button type="button" disabled={disabled} onClick={onCancel}>Cancel</Button>
		<Button type="button" disabled={disabled} onClick={event => onSave?.(event.currentTarget)}>Save</Button>
	</div>
}

function DirectorySettings({ config, mayWrite, ofFile, onCancel, onSave }: {
	config: TenantConfig | undefined
	mayWrite: boolean
	ofFile: (key: string) => string | undefined
	onCancel: () => void
	onSave: (fields: FormData, anchor: HTMLElement) => Promise<boolean>
}) {
	const [url, setUrl] = useState<string>()
	const [enrol, setEnrol] = useState<string>()
	const [saving, setSaving] = useState(false)
	const savedUrl = config?.frontDoor ?? ''
	const savedEnrol = String(config?.enrol ?? TenantEnrol.UNSPECIFIED)
	const urlLocked = !mayWrite || ofFile('front_door') !== undefined
	const enrolLocked = !mayWrite || ofFile('enrol') !== undefined
	const fields = new FormData()
	if (!urlLocked && url !== undefined && url.trim() !== savedUrl) fields.set('front_door', url)
	if (!enrolLocked && enrol !== undefined && enrol !== savedEnrol) fields.set('enrol', enrol)
	const reset = () => {
		setUrl(undefined)
		setEnrol(undefined)
	}
	return <Section aria-label="Directory">
		<SectionHeading title="Directory" />
		<div className="tenant-policy-fields">
			<Input name="front_door" label="Front door URL" placeholder="https://account.contoso.example"
				value={url ?? savedUrl} readOnly={saving || urlLocked} title={ofFile('front_door')}
				onChange={event => setUrl(event.currentTarget.value)} />
			<div title={ofFile('enrol')}>
				<FormField label="Enrolment">
					<ValueMenu label="Enrolment" options={enrolmentOptions} value={enrol ?? savedEnrol}
						disabled={saving || enrolLocked} choose={setEnrol}
						footer={<small className="tenant-policy-limit">Enrolment cannot exceed the front door’s policy.</small>} />
				</FormField>
			</div>
		</div>
		<DirectoryActions disabled={saving || (!fields.has('front_door') && !fields.has('enrol'))}
			onCancel={() => { reset(); onCancel() }}
			onSave={async anchor => {
				setSaving(true)
				if (await onSave(fields, anchor)) reset()
				setSaving(false)
			}} />
	</Section>
}

const policyIcons = {
	domain: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0 M3 12h18 M12 3q-8 9 0 18 8-9 0-18',
	password: 'M10 10a5.5 5.5 0 1 1 4 4l-3 3H8v3H3v-3z M17 7h.01',
	factor: 'M12 3 4 6v5q0 6 8 10 8-4 8-10V6z M9 12l2 2 4-4',
	codes: 'M4 5h16v5a2 2 0 0 0 0 4v5H4v-5a2 2 0 0 0 0-4z M14 8v1m0 3v1m0 3v.1',
	totp: 'M7 2h10a2 2 0 0 1 2 2v16a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2 M9 11h.01 M12 11h.01 M15 11h.01 M11 18h2',
	webauthn: 'M9 3h6v6H9z M7 9h10v8a5 5 0 0 1-10 0z M12 14v2',
	recovery: 'M10 14a4 4 0 0 0 6 0l3-3a4 4 0 0 0-6-6l-1 1 M14 10a4 4 0 0 0-6 0l-3 3a4 4 0 0 0 6 6l1-1',
	profile: 'M15 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0 M3 20a8 6 0 0 1 11-5.6 M18 14v6m-3-3h6',
	delete: 'M4 6h16M9 6V3h6v3M6 6l1 15h10l1-15M10 10v7m4-7v7',
}

function PolicyToggle({ name, label, icon, caption, description, title, defaultChecked, disabled, save }: {
	name: string
	label: string
	icon: keyof typeof policyIcons
	caption: string
	description: string
	title: string | undefined
	defaultChecked: boolean
	disabled: boolean | undefined
	save: SaveField | undefined
}): React.ReactNode {
	const [pending, setPending] = useState<boolean>()
	const card = useRef<HTMLLabelElement>(null)
	if (save === undefined) return <label className="check" title={title}>
		<input type="checkbox" name={name} defaultChecked={defaultChecked} disabled={disabled} />
		{label}
	</label>

	return <Section className="tenant-policy-card">
		<label ref={card} className="tenant-policy-switch" title={title}>
			<svg aria-hidden="true" width="20" height="20" viewBox="0 0 24 24" fill="none"
				stroke="currentColor" strokeWidth="1.75" strokeLinecap="round" strokeLinejoin="round">
				<path d={policyIcons[icon]} />
			</svg>
			<span>{caption}<small>{description}</small></span>
			<Switch variant="compact" label={caption} checked={pending ?? defaultChecked} disabled={disabled ?? false}
				pending={pending !== undefined} onChange={async (next) => {
					if (!card.current) return
					setPending(next)
					await save(name, next ? 'on' : '', card.current)
					setPending(undefined)
				}} />
		</label>
	</Section>
}

/**
 * The kinds that finish a recovery link (`TenantConfig.recovery_link`), in
 * the order a list is written from the boxes, and what each box says.
 */
const recoveryLinkKinds = [
	['totp', 'an authenticator app code', 'Recovery link · TOTP'],
	['webauthn', 'a security key', 'Recovery link · Security key'],
	['recovery', 'a recovery code', 'Recovery link · Backup code'],
] as const

/**
 * The settings the form sends: the row's, as read, with what the form draws
 * written over them.
 *
 * `Tenant.Update` replaces the settings whole, and the form built the message
 * from the fields it draws, so a setting it did not draw was erased by every
 * save -- one added to `TenantConfig` after the form was written, or one this
 * build of the page does not know. So it starts from the stored message and
 * changes only what it draws. What a file says goes back as it was read, and
 * so does the Slack reference: it names one of the deployment's secrets, and
 * roster refuses a new one from anybody but the deployment
 * (`tenant.ext.proto`).
 */
function settled(was: TenantConfig | undefined, f: FormData, files: (key: string) => boolean): TenantConfig {
	const out = was === undefined ? create(TenantConfigSchema) : clone(TenantConfigSchema, was)

	// `password: true` and not "unset" once somebody has touched the box:
	// unset means the default and this is now a decision. Where the file says
	// it, the row's goes back, unset included: unset is a value of its own.
	if (!files('password')) out.password = f.get('password') === 'on'
	if (!files('front_door')) out.frontDoor = String(f.get('front_door') ?? '').trim()
	if (!files('profile.fill')) {
		out.profile = out.profile ?? create(TenantProfileSchema)
		out.profile.fill = f.get('fill') === 'on'
	}
	if (!files('leave')) out.leave = f.get('leave') === 'on'
	if (!files('enrol')) out.enrol = enrolOf(f.get('enrol'), out.enrol)
	if (!files('routed_only')) out.routedOnly = f.get('routed_only') === 'on'
	if (!files('second_factor')) out.secondFactor = f.get('second_factor') === 'on'
	if (!files('recovery_codes')) out.recoveryCodes = f.get('recovery_codes') === 'on'
	if (!files('recovery_link')) {
		const said = f.getAll('recovery_link')
		out.recoveryLink = recoveryLinkKinds.map(([k]) => k).filter(k => said.includes(k))
	}

	return out
}

// enrolOf is the choice as the enum it is, and the row's own where the form
// sent none it knows.
function enrolOf(v: FormDataEntryValue | null, was: TenantEnrol): TenantEnrol {
	if (typeof v !== 'string' || v === '') return was
	const n = Number(v)

	return Object.values(TenantEnrol).includes(n) ? (n as TenantEnrol) : was
}
