import { useState } from 'react'
import { Button, Section, SectionHeading } from '@lesomnus/nox'
import { useApp, useCall } from '@lesomnus/payday/react'

import { MeService } from '#gen/app/me_pb.js'
import { ProfileProviderService } from '#gen/app/profile_provider_svc_pb.js'
import type { ProfileProvider } from '#gen/app/profile_provider_pb.js'
import type { TenantProfile } from '#gen/roster/payday/tenant_pb.js'
import { useAccessList } from '#lib/list-pages.js'
import { ChoiceField } from '#lib/presentation.js'
import { FieldSources, kinds, personal, ProviderManager, sharedSlack, Sources, unavailable, type Rule } from '#lib/profile-provider-fields.js'
import { by, ref, uuid, type May } from './parts.js'

type Policy = { defaultProvider: string; personalTypes: string[]; enforced: Rule[] }
type Props = {
	tenant: Uint8Array
	profile: TenantProfile | undefined
	may: May
	files(key: string): boolean
	save(anchor: HTMLElement, value: Policy): Promise<boolean>
}

const methods = ProfileProviderService.method

// Loading a provider directory is a separate permission from reading the tenant.
// Fetch it only while the manager is open, and always in the displayed tenant.
export function TenantProfiles(props: Props) {
	const [open, setOpen] = useState(false)
	if (!props.may('/roster.ProfileProviderService/List')) return null
	return <Section className="profile-providers" aria-label="Tenant profile providers">
		<div className="provider-row">
			<SectionHeading title="Profile providers" />
			<Button type="button" aria-expanded={open} onClick={() => setOpen(!open)}>
				{open ? 'Close providers' : 'Manage providers'}
			</Button>
		</div>
		{open && <Directory {...props} />}
	</Section>
}

function Directory(props: Props) {
	const { queries } = useApp()
	const pages = useAccessList(methods.list, {
		...by(props.tenant),
		select: { name: true, alias: true, labels: true, spec: true, dateUpdated: true, owner: {} },
	}, true)
	const add = useCall(methods.add)
	const update = useCall(methods.update)
	const erase = useCall(methods.erase)
	const refresh = () => {
		queries.forget(methods.list)
		queries.forget(methods.mine)
		queries.forget(methods.resolve)
		queries.forget(MeService.method.get)
	}
	// A private definition can never be chosen as the tenant default, a
	// shared rule's source or an administrator's edit target.
	const providers = pages.items.filter(p => !personal(p))
	return <>
		{pages.subscriptions}
		{pages.unavailable ? <div role="alert" className="provider-actions">Could not load profile providers.
			<Button type="button" onClick={pages.onRetry}>Retry</Button></div>
			: pages.pending ? <p className="note">Loading providers…</p> : <>
				<ProviderManager providers={providers} types={Object.keys(kinds)}
					add={props.may('/roster.ProfileProviderService/Add')}
					edit={props.may('/roster.ProfileProviderService/Update')}
					erase={props.may('/roster.ProfileProviderService/Erase') ? async row => {
						await erase.call(ref(row.id))
						refresh()
					} : undefined}
					save={async (row, input) => {
						if (row) await update.call({
							ref: ref(row.id), dateUpdated: row.dateUpdated, name: input.name,
							// A name change leaves the deployment-managed Slack reference alone.
							...(!sharedSlack(row) && { spec: input.spec }),
						})
						else await add.call({ tenant: ref(props.tenant), ...input })
						refresh()
					}} />
				{props.may('/roster.ProfileProviderService/Add') &&
					<p className="note">Ask a deployment operator to register a shared Slack provider for each workspace.</p>}
				<ProfilePolicy {...props} providers={providers} />
			</>}
	</>
}

function ProfilePolicy({ profile, providers, may, files, save }: Props & { providers: ProfileProvider[] }) {
	const [draft, setDraft] = useState<Partial<Policy>>({})
	const [pending, setPending] = useState(false)
	const [saved, setSaved] = useState(false)
	const current: Policy = {
		defaultProvider: draft.defaultProvider ?? profile?.defaultProvider ?? '',
		personalTypes: draft.personalTypes ?? profile?.personalTypes ?? [],
		enforced: draft.enforced ?? profile?.enforced ?? [],
	}
	const edit = (change: Partial<Policy>) => {
		setSaved(false)
		setDraft(d => ({ ...d, ...change }))
	}
	const allowed = may('/roster.TenantService/Update')
	const hasSlack = providers.some(sharedSlack)
	const locked = (key: string) => pending || !allowed || files('profile') || files('profile.' + key)
	const dirty = Object.keys(draft).length > 0
	return <div className="provider-policy">
		<h4>Profile policy</h4>
		<ChoiceField label="Default provider" value={current.defaultProvider || 'roster'} disabled={locked('default_provider')}
			onChange={e => edit({ defaultProvider: e.currentTarget.value === 'roster' ? '' : e.currentTarget.value })}>
			{current.defaultProvider && current.defaultProvider !== 'roster' && !providers.some(p => uuid(p.id) === current.defaultProvider) &&
				<option value={current.defaultProvider} disabled>Unavailable provider</option>}
			<Sources providers={providers} />
		</ChoiceField>
		{unavailable(providers, current.defaultProvider) &&
			<p className="note">The default provider is unavailable. Roster uses the original profile until the provider is available again.</p>}
		<fieldset className="provider-types" disabled={locked('personal_types')}>
			<legend>Allowed personal providers</legend>
			{Object.entries(kinds).map(([kind, name]) => <label key={kind}>
				<input type="checkbox" checked={current.personalTypes.includes(kind)}
					disabled={kind === 'slack' && !hasSlack && !current.personalTypes.includes('slack')}
					onChange={e => edit({ personalTypes: e.currentTarget.checked
						? [...current.personalTypes, kind] : current.personalTypes.filter(k => k !== kind) })} />
				{name}
			</label>)}
		</fieldset>
		{!hasSlack && <p className="note">Personal Slack profiles require a shared Slack provider.</p>}
		<fieldset className="provider-compose" disabled={locked('enforced')}>
			<legend>Enforced fields</legend>
			<p className="note">These fields always use the first available source in order, then the original Roster value.</p>
			<FieldSources providers={providers} rules={current.enforced} onChange={enforced => edit({ enforced })} />
		</fieldset>
		{allowed && <div className="provider-actions">
			<Button type="button" disabled={!dirty || pending} onClick={async e => {
				setPending(true)
				const ok = await save(e.currentTarget, current)
				setPending(false)
				if (ok) { setDraft({}); setSaved(true) }
			}}>Save profile policy</Button>
			{dirty && <Button type="button" disabled={pending} onClick={() => setDraft({})}>Cancel</Button>}
			{saved && <span role="status" className="note">Profile policy saved.</span>}
		</div>}
	</div>
}
