import { Button, IdentifierValue, Section, SectionGroup, SectionHeading, Table as NoxTable, TableBody, TableCell, TableHead, TableRow } from '@lesomnus/nox'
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

import { useCallback, useRef, useState } from 'react'
import { clone, create } from '@bufbuild/protobuf'
import { useCall, useQuery } from '@lesomnus/payday/react'

import {
	TenantConfigSchema,
	TenantEnrol,
	TenantProfileSchema,
	type TenantConfig,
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
	if (props.overview) return <Row tenant={id} may={props.may} overview />

	return (
		<Section className="within">
			<h3>{props.tenant?.alias}</h3>
			<Row tenant={id} may={props.may} />
		</Section>
	)
}

function Row(props: { tenant: Uint8Array; may: May; overview?: boolean }): React.ReactNode {
	const v = useQuery(TenantService.method.get, { ref: ref(props.tenant) })
	const update = useCall(TenantService.method.update)
	const [bad, setBad] = useState<string | null>(null)
	const save = useRef<HTMLButtonElement>(null)
	const baseline = useRef('')
	const [dirty, setDirty] = useState(false)
	const [formVersion, setFormVersion] = useState(0)
	const trackForm = useCallback((form: HTMLFormElement | null) => {
		if (form !== null) baseline.current = JSON.stringify(Array.from(new FormData(form)))
	}, [])

	function resetForm() {
		setDirty(false)
		setBad(null)
		setFormVersion((version) => version + 1)
	}

	if (v.state === 'pending') return <p className="loading">…</p>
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
	const policy = <>
		{/*
			A way in, and not a screen setting: roster refuses a password
			for a tenant with this off, so what the sign-in pages draw is
			what is already true. For an operator whose people all arrive
			through a directory -- a form nobody uses is a form that says
			somebody here has a password.
		*/}
		<label className="check" title={ofFile('password')}>
			<input
				type="checkbox"
				name="password"
				defaultChecked={t.config?.password ?? true}
				disabled={files('password') || (props.overview && !mayWrite)}
			/>
			a password is a way in here
		</label>
		{/*
			Where this tenant's people sign in through a directory, as an
			origin. The user console sends a browser there for a provider,
			and roster refuses to hand anybody into this tenant's console
			until one is named -- so this too is a fact roster acts on and
			not a screen setting (`tenant.ext.proto`). Empty is no front
			door, which is what a tenant whose people all have passwords is.
		*/}
		<Input
			name="front_door"
			label="Front door URL"
			placeholder="https://account.contoso.example"
			defaultValue={t.config?.frontDoor ?? ''}
			readOnly={files('front_door') || (props.overview && !mayWrite)}
			title={ofFile('front_door')}
		/>
		{/*
			What a sign-in through a directory fills a profile with, where
			it has nothing: the directory's name and picture, or the
			tenant's Slack workspace's when the deployment named one. The
			front doors read it at every sign-in.
		*/}
		<label className="check" title={ofFile('profile.fill')}>
			<input
				type="checkbox"
				name="fill"
				defaultChecked={t.config?.profile?.fill ?? false}
				disabled={files('profile.fill') || (props.overview && !mayWrite)}
			/>
			a sign-in fills a blank name and picture
			{(t.config?.profile?.slackSecretRef ?? '') !== '' ? ', from Slack' : ', from the directory'}
		</label>
		{/*
			Whether people here may delete their own account
			(`Me.Leave`). Off unless somebody turns it on: a directory a
			company provisions is the company's to empty, and roster
			refuses the call while this is off.
		*/}
		<label className="check" title={ofFile('leave')}>
			<input type="checkbox" name="leave" defaultChecked={t.config?.leave ?? false} disabled={files('leave') || (props.overview && !mayWrite)} />
			people here may delete their own account
		</label>
		{/*
			Who a sign-in through a directory may make a person of here
			(`TenantConfig.enrol`). The front door's own policy is the
			ceiling and this narrows it; the page cannot read the front
			door's, which is its deployment's file, so it says that much.
		*/}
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
		{/*
			Whether a domain's people sign in through their domain's
			connection only (`TenantConfig.routed_only`): roster refuses
			them every other connection, and a password. Off unless
			somebody turns it on.
		*/}
		<label className="check" title={ofFile('routed_only')}>
			<input
				type="checkbox"
				name="routed_only"
				defaultChecked={t.config?.routedOnly ?? false}
				disabled={files('routed_only') || (props.overview && !mayWrite)}
			/>
			people with an address at one of this tenant&apos;s mail domains that names a connection sign in through
			that connection only
		</label>
		{/*
			Whether a password signs nobody in without a second factor
			beside it (`TenantConfig.second_factor`): somebody with none sets
			an authenticator app up in their sign-in. Off unless somebody
			turns it on, and refused where the deployment holds no key.
		*/}
		<label className="check" title={ofFile('second_factor')}>
			<input
				type="checkbox"
				name="second_factor"
				defaultChecked={t.config?.secondFactor ?? false}
				disabled={files('second_factor') || (props.overview && !mayWrite)}
			/>
			a password signs nobody in without a second factor
		</label>
		{/*
			Whether people may keep recovery codes
			(`TenantConfig.recovery_codes`): a set of ten, each good once
			where a second factor is asked. Apart from the one above. Off
			unless somebody turns it on, and refused where the deployment
			holds no key.
		*/}
		<label className="check" title={ofFile('recovery_codes')}>
			<input
				type="checkbox"
				name="recovery_codes"
				defaultChecked={t.config?.recoveryCodes ?? false}
				disabled={files('recovery_codes') || (props.overview && !mayWrite)}
			/>
			people may keep recovery codes, each good once in place of a second factor
		</label>
	</>

	function submit(event: React.FormEvent<HTMLFormElement>) {
		event.preventDefault()
		if (!mayWrite || update.state === 'pending' || (props.overview && !dirty) || t === undefined) return
		const f = new FormData(event.currentTarget)
		const labels: Record<string, string> = {}
		for (const line of String(f.get('labels') ?? '').split('\n')) {
			const i = line.indexOf('=')
			if (i > 0) labels[line.slice(0, i).trim()] = line.slice(i + 1).trim()
		}
		setBad(null)
		void update.call({
			ref: ref(t.id),
			dateUpdated: t.dateUpdated,
			name: from !== undefined ? t.name : String(f.get('name') ?? '').trim(),
			desc: from !== undefined ? t.desc : String(f.get('desc') ?? '').trim(),
			labels: from !== undefined ? {} : labels,
			config: settled(t.config, f, files),
		}).then(() => {
			if (props.overview) resetForm()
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
	</>

	const name = t.name || t.alias
	const date = when(t.dateCreated)
	return <Form key={formVersion} ref={trackForm} className="tenant-detail-form" aria-label="Tenant settings"
		onChange={(event) => setDirty(JSON.stringify(Array.from(new FormData(event.currentTarget))) !== baseline.current)}
		onSubmit={submit}>
		<SectionGroup>
			<Section aria-label="Tenant identity">
				<header className="holder-profile-header">
					<span className="tenant-detail-monogram" aria-hidden="true">{Array.from(name)[0]?.toUpperCase()}</span>
					<div className="holder-profile-identity"><h4>{name}</h4><small>{t.alias}</small></div>
					{date !== '' && <div className="holder-profile-joined"><small>Created</small><time className="mono" dateTime={date}>{date}</time></div>}
				</header>
				<dl className="tenant-detail-facts">
					<div><dt>ID</dt><dd><IdentifierValue value={uuid(t.id)} prefixLength={12} copyTrigger="value" /></dd></div>
					<div><dt>Updated</dt><dd className="mono">{when(t.dateUpdated) || '—'}</dd></div>
				</dl>
				{fileNote}
				<div className="tenant-detail-fields">{profile}</div>
			</Section>
			<Section aria-label="Configuration">
				<SectionHeading title="Configuration" />
				{!mayWrite && <p className="none">This requires /roster.TenantService/Update.</p>}
				<div className="tenant-detail-fields">{policy}</div>
				<div className="holder-profile-actions" role="group" aria-label="Tenant changes">
					<Button type="button" disabled={busy || !dirty} onClick={resetForm}>Cancel</Button>
					<Button ref={save} type="submit" disabled={busy || !mayWrite || !dirty}>Save</Button>
				</div>
				<ErrorPopover anchor={save.current} message={bad} onDismiss={() => setBad(null)} />
			</Section>
		</SectionGroup>
	</Form>
}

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
	if (!files('password')) out.password = f.get('password') !== null
	if (!files('front_door')) out.frontDoor = String(f.get('front_door') ?? '').trim()
	if (!files('profile.fill')) {
		out.profile = out.profile ?? create(TenantProfileSchema)
		out.profile.fill = f.get('fill') !== null
	}
	if (!files('leave')) out.leave = f.get('leave') !== null
	if (!files('enrol')) out.enrol = enrolOf(f.get('enrol'), out.enrol)
	if (!files('routed_only')) out.routedOnly = f.get('routed_only') !== null
	if (!files('second_factor')) out.secondFactor = f.get('second_factor') !== null
	if (!files('recovery_codes')) out.recoveryCodes = f.get('recovery_codes') !== null

	return out
}

// enrolOf is the choice as the enum it is, and the row's own where the form
// sent none it knows.
function enrolOf(v: FormDataEntryValue | null, was: TenantEnrol): TenantEnrol {
	if (typeof v !== 'string' || v === '') return was
	const n = Number(v)

	return Object.values(TenantEnrol).includes(n) ? (n as TenantEnrol) : was
}
