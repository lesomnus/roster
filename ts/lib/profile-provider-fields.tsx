import { useState } from 'react'
import { Button, Form } from '@lesomnus/nox'
import type { ProfileProvider } from '#gen/app/profile_provider_pb.js'
import { ChoiceField, Field } from '#lib/presentation.js'
import { said, uuid } from '#lib/tenant/parts.js'
import './profile-providers.css'

// Only kinds people can define belong here. A SCIM source follows a
// directory's provisioning connection for its entire lifetime.
export const kinds = { slack: 'Slack', github: 'GitHub', composed: 'Composed' }
export const fields = {
	display_name: 'Display name', portrait: 'Portrait', time_zone: 'Time zone', locale: 'Language',
	title: 'Title', department: 'Department', employee_no: 'Employee number',
}
export type FieldName = keyof typeof fields
export type Rule = { field: string; providers: string[] }
export type ProviderInput = {
	name: string
	alias: string
	spec: { kind: string; base: string; rules: Rule[]; connection: string; slackProvider?: string }
}

export const title = (p: ProfileProvider) => p.name || p.alias
export const personal = (p: ProfileProvider) => p.owner !== undefined
export const sharedSlack = (p: ProfileProvider) => !personal(p) && p.spec?.kind === 'slack'
export const inactive = (p: ProfileProvider) => p.spec?.kind === 'scim' && p.spec.scimInactive
export const unavailable = (providers: ProfileProvider[], id: string) => !!id && id !== 'roster' && id !== 'default' &&
	!providers.some(p => uuid(p.id) === id && !inactive(p))
export const slackAvailable = (p: ProfileProvider, providers: ProfileProvider[]) =>
	!personal(p) || p.spec?.kind !== 'slack' ||
	providers.some(shared => sharedSlack(shared) && uuid(shared.id) === p.spec?.slackProvider)
export const kindName = (kind: string) => kinds[kind as keyof typeof kinds] ?? kind
export const sourceName = (providers: ProfileProvider[], id: string) => {
	if (id === 'roster' || !id) return 'Roster'
	const provider = providers.find(p => uuid(p.id) === id)
	if (!provider) return 'Unavailable provider'
	return inactive(provider) ? title(provider) + ' · Unavailable' : title(provider)
}

// Names can change. A choice and every fallback keep the provider's UUID.
export function Sources({ providers, omit = [] }: { providers: ProfileProvider[]; omit?: string[] }) {
	return <>
		{!omit.includes('roster') && <option value="roster">Roster</option>}
		{providers.map(p => {
			const id = uuid(p.id)
			return omit.includes(id) ? null : <option key={id} value={id} disabled={inactive(p)}>
				{title(p)}{personal(p) ? ' · Personal' : p.spec?.kind === 'scim'
					? (inactive(p) ? ' · Unavailable' : '') : p.name && p.name !== p.alias ? ' · ' + p.alias : ''}
			</option>
		})}
	</>
}

export function FieldSources({ providers, rules, onChange, own = false, enforced = [] }: {
	providers: ProfileProvider[]
	rules: Rule[]
	onChange(rules: Rule[]): void
	own?: boolean
	enforced?: Rule[]
}) {
	const available = Object.entries(fields).filter(([field]) =>
		!rules.some(r => r.field === field) && !enforced.some(r => r.field === field) &&
		(!own || !['title', 'department', 'employee_no'].includes(field)))
	return <div className="provider-sources">
		{rules.map(rule => {
			const label = fields[rule.field as FieldName] ?? rule.field
			const order = rule.providers
			const set = (next: string[]) => onChange(next.length
				? rules.map(r => r === rule ? { field: rule.field, providers: next } : r)
				: rules.filter(r => r !== rule))
			const locked = enforced.some(r => r.field === rule.field)
			const more = !order.includes('roster') || providers.some(p => !inactive(p) && !order.includes(uuid(p.id)))
			return <fieldset key={rule.field} className="provider-rule">
				<legend>{label}</legend>
				{locked && <p className="note">The tenant’s rule takes precedence.</p>}
				{order.some(id => unavailable(providers, id)) && <p className="note">Unavailable sources are skipped. The next available value is used.</p>}
				{order.map((id, i) => <div key={i} className="provider-row">
					<ChoiceField label={`${label} source ${i + 1}`} value={id}
						onChange={e => set(order.map((value, index) => index === i ? e.currentTarget.value : value))}>
						{!providers.some(p => uuid(p.id) === id) && id !== 'roster' &&
							<option value={id} disabled>Unavailable provider</option>}
						<Sources providers={providers} omit={order.filter(other => other !== id)} />
					</ChoiceField>
					{i > 0 && <Button type="button" aria-label={`Move ${label} source ${i + 1} up`}
						onClick={() => set([...order.slice(0, i - 1), id, order[i - 1]!, ...order.slice(i + 1)])}>Move up</Button>}
					<Button type="button" aria-label={`Remove ${label} source ${i + 1}`}
						onClick={() => set(order.filter((_, at) => at !== i))}>Remove</Button>
				</div>)}
				{more &&
					<ChoiceField label={`Add ${label} fallback`} value="" onChange={e => set([...order, e.currentTarget.value])}>
						<option value="" disabled>Choose another source</option>
						<Sources providers={providers} omit={order} />
					</ChoiceField>}
			</fieldset>
		})}
		{available.length > 0 && <ChoiceField label="Add field" value=""
			onChange={e => onChange([...rules, { field: e.currentTarget.value, providers: ['roster'] }])}>
			<option value="" disabled>Choose a field</option>
			{available.map(([field, label]) => <option key={field} value={field}>{label}</option>)}
		</ChoiceField>}
	</div>
}

function ProviderForm({ row, providers, types, own, enforced, save, cancel }: {
	row: ProfileProvider | undefined
	providers: ProfileProvider[]
	types: string[]
	own: boolean
	enforced: Rule[]
	save(value: ProviderInput): Promise<void>
	cancel(): void
}) {
	const [kind, setKind] = useState(row?.spec?.kind ?? types[0]!)
	// A disabled option is omitted from FormData. Keep a saved reference
	// even when the directory is inactive or hidden from a personal read.
	const [base, setBase] = useState(row?.spec?.base ?? (own ? 'default' : 'roster'))
	const [rules, setRules] = useState<Rule[]>(row?.spec?.rules ?? [])
	const [busy, setBusy] = useState(false)
	const [error, setError] = useState<string>()
	const workspaces = providers.filter(sharedSlack)
	const [workspace, setWorkspace] = useState(row?.spec?.slackProvider ?? '')
	const needsWorkspace = own && kind === 'slack'
	const ready = !needsWorkspace || workspaces.some(p => uuid(p.id) === workspace)
	const choices = providers.filter(p => (!row || uuid(p.id) !== uuid(row.id)) &&
		(!personal(p) || types.includes(p.spec?.kind ?? '')) && slackAvailable(p, providers))
	return <Form columns={1} className="provider-editor" aria-label={own ? 'Personal provider' : 'Shared provider'}
		onSubmit={event => {
			event.preventDefault()
			if (busy || !ready) return
			const form = new FormData(event.currentTarget)
			const text = (name: string) => String(form.get(name) ?? '').trim()
			setBusy(true)
			setError(undefined)
			void save({
				alias: row?.alias ?? text('alias'),
				name: text('name'),
				spec: {
					kind, base: kind === 'composed' ? base : '', rules: kind === 'composed' ? rules : [],
					connection: own && kind === 'github' ? row?.spec?.connection ?? '' : text('connection'),
					...(needsWorkspace && { slackProvider: workspace }),
				},
			}).catch(e => setError(said(e))).finally(() => setBusy(false))
		}}>
		<Field label="Provider name" name="name" defaultValue={row?.name ?? ''} required disabled={busy} />
		{!own && !row && <Field label="Provider alias" name="alias" required maxLength={63} disabled={busy} />}
		<ChoiceField label="Provider type" value={kind} disabled={busy || !!row} onChange={e => setKind(e.currentTarget.value)}>
			{types.map(k => <option key={k} value={k}>{kindName(k)}</option>)}
		</ChoiceField>
		{needsWorkspace && <>
			<ChoiceField label="Shared Slack provider" value={workspace} required disabled={busy}
				onChange={e => setWorkspace(e.currentTarget.value)}>
				<option value="" disabled>Choose a shared workspace</option>
				{workspace && !ready && <option value={workspace} disabled>Unavailable workspace</option>}
				<Sources providers={workspaces} omit={['roster']} />
			</ChoiceField>
			<p className="note">Uses your verified email address to read your profile in this workspace. Edit those values in Slack.</p>
		</>}
		{kind === 'slack' && !own && <p className="note">You can rename this provider here. A deployment operator manages its Slack workspace.</p>}
		{kind === 'github' && <>
			<p className="note">Reads the profile of an existing linked GitHub account. Your sign-in methods stay unchanged.</p>
			{!own && <Field label="GitHub identity provider alias" name="connection" defaultValue={row?.spec?.connection ?? ''} placeholder="github" disabled={busy} />}
		</>}
		{kind === 'composed' && <fieldset className="provider-compose" disabled={busy}>
			<ChoiceField label="Base profile" name="base" value={base} onChange={e => setBase(e.currentTarget.value)}>
				{own && <option value="default">Tenant default</option>}
				<option value="">No base</option>
				{unavailable(choices, base) && !choices.some(p => uuid(p.id) === base) &&
					<option value={base} disabled>Unavailable provider</option>}
				<Sources providers={choices} />
			</ChoiceField>
			{unavailable(choices, base) && <p className="note">This base is unavailable. Roster keeps the reference and uses fallback values.</p>}
			<p className="note">For each field, the first source with a value wins. The base profile fills any gaps.</p>
			{own && <p className="note">Your organisation manages title, department and employee number.</p>}
			<FieldSources providers={choices} rules={rules} onChange={setRules} own={own} enforced={enforced} />
		</fieldset>}
		{error && <p role="alert" className="bad">{error}</p>}
		<div className="provider-actions">
			<Button type="submit" disabled={busy || !ready}>Save provider</Button>
			<Button type="button" disabled={busy} onClick={cancel}>Cancel</Button>
		</div>
	</Form>
}

export function ProviderManager({ providers, types, own = false, enforced = [], add, edit, erase, save }: {
	providers: ProfileProvider[]
	types: string[]
	own?: boolean
	enforced?: Rule[]
	add: boolean
	edit: boolean
	erase?: ((row: ProfileProvider) => Promise<void>) | undefined
	save(row: ProfileProvider | undefined, value: ProviderInput): Promise<void>
}) {
	// Hold the opened version until submission. A concurrent edit must be
	// rejected by the server instead of silently overwriting another draft.
	const [editing, setEditing] = useState<ProfileProvider | 'new'>()
	const [removing, setRemoving] = useState<ProfileProvider>()
	const [pending, setPending] = useState(false)
	const [error, setError] = useState<string>()
	const [note, setNote] = useState('')
	const rows = providers.filter(p => personal(p) === own)
	// Only the deployment can register a shared Slack workspace. A personal
	// definition picks an existing shared one without reading its credentials.
	const creatable = types.filter(kind => kind !== 'slack' || (own && providers.some(sharedSlack)))
	const reset = () => { setEditing(undefined); setRemoving(undefined); setError(undefined); setNote('') }
	if (!rows.length && (!add || !creatable.length)) return null
	return <div className="provider-manager">
		<h4>{own ? 'Personal providers' : 'Shared providers'}</h4>
		{rows.map(row => {
			const declared = !!row.labels['roster.declared']
			const kind = row.spec?.kind ?? ''
			const scim = kind === 'scim'
			return <div className="provider-row" key={uuid(row.id)}>
				<div><strong>{title(row)}</strong><small>{scim
					? (inactive(row) ? 'Unavailable · Provisioning disabled' : 'SCIM · Read-only · Managed by directory provisioning')
					: kindName(kind)}
					{own && kind === 'slack' && ' · ' + (slackAvailable(row, providers)
						? sourceName(providers, row.spec?.slackProvider ?? '') : 'Workspace unavailable')}
					{declared && ' · Managed by configuration'}</small></div>
				{!scim && !declared && edit && types.includes(kind) && <Button type="button" disabled={!!editing || !!removing}
					aria-label={`Edit ${title(row)}`} onClick={() => { reset(); setEditing(row) }}>Edit</Button>}
				{!scim && !declared && erase && <Button type="button" disabled={!!editing || !!removing}
					aria-label={`Delete ${title(row)}`} onClick={() => { reset(); setRemoving(row) }}>Delete</Button>}
			</div>
		})}
		{!editing && !removing && add && creatable.length > 0 && <Button type="button"
			onClick={() => { reset(); setEditing('new') }}>Add {own ? 'personal' : 'shared'} provider</Button>}
		{editing && <ProviderForm row={editing === 'new' ? undefined : editing} providers={providers} types={editing === 'new' ? creatable : types}
			own={own} enforced={enforced} cancel={reset} save={async value => {
				await save(editing === 'new' ? undefined : editing, value)
				reset()
				setNote('Provider saved.')
			}} />}
		{removing && erase && <div className="provider-actions">
			<span>Delete {title(removing)}?</span>
			<Button type="button" disabled={pending} onClick={() => {
				setPending(true)
				setError(undefined)
				void erase(removing).then(() => { reset(); setNote('Provider deleted.') })
					.catch(e => setError(said(e))).finally(() => setPending(false))
			}}>Confirm deletion</Button>
			<Button type="button" disabled={pending} onClick={reset}>Cancel</Button>
		</div>}
		{error && <p role="alert" className="bad">{error}</p>}
		{note && <p role="status" className="note">{note}</p>}
	</div>
}
