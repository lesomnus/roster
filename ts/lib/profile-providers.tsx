import { useEffect, useRef, useState } from 'react'
import { create } from '@bufbuild/protobuf'
import { Button, Section, SectionHeading } from '@lesomnus/nox'
import { useApp, useCall, useQuery, useRow } from '@lesomnus/payday/react'

import { MeService } from '#gen/app/me_pb.js'
import type { EffectiveProfile, ProfileProvider, ProfileValues } from '#gen/app/profile_provider_pb.js'
import { ProfileProviderService } from '#gen/app/profile_provider_svc_pb.js'
import { HolderService } from '#gen/roster/payday/holder_svc_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { ChoiceField } from '#lib/presentation.js'
import { ProfileImage, providerPicture } from '#lib/profile-image.js'
import { usePortrait } from '#lib/picture.js'
import { fields, kinds, personal, ProviderManager, sharedSlack, slackAvailable, sourceName, Sources, unavailable, type FieldName } from '#lib/profile-provider-fields.js'
import { ref, said, uuid, type May } from '#lib/tenant/parts.js'

const methods = ProfileProviderService.method
const property: Record<FieldName, keyof ProfileValues> = {
	display_name: 'displayName', portrait: 'picture', time_zone: 'timeZone', locale: 'locale',
	title: 'title', department: 'department', employee_no: 'employeeNo',
}

function LocalPortrait({ id, may }: { id: Uint8Array; may: May }) {
	const row = useQuery(HolderService.method.get, { ref: ref(id) })
	const src = usePortrait(row.data, 36, may)
	return <ProfileImage id={id} src={src} size={36} />
}

function Preview({ profile, providers, locked, id, may }: {
	profile: EffectiveProfile
	providers: ProfileProvider[]
	locked: string[]
	id: Uint8Array
	may: May
}) {
	const values = profile.values
	return <dl aria-label="Profile preview" className="provider-fields">
		{(Object.keys(fields) as FieldName[]).map(field => {
			const source = profile.sources[field]
			const value = values?.[property[field]]
			const localPhoto = field === 'portrait' && source === 'roster' && !value
			return <div key={field}>
				<dt>{fields[field]}</dt>
				<dd>{field === 'portrait' && source
					? localPhoto
						? (may('/roster.HolderService/Get') && may('/roster.HolderService/Portrait')
							? <LocalPortrait id={id} may={may} /> : 'Saved portrait')
						: <ProfileImage id={id} src={source === 'roster' ? values?.picture : providerPicture(profile)} size={36} />
					: (typeof value === 'string' && value) || '—'}</dd>
				<dd><small>{source ? sourceName(providers, source) : 'No value'}
					{locked.includes(field) && ' · Enforced'}</small></dd>
			</div>
		})}
	</dl>
}

// Shared by the account app and the signed-in tenant console. Only the
// authenticated holder is implicit in Mine, Choose, SaveMine and EraseMine.
export function PersonalProfiles({ id, may }: { id: Uint8Array; may: May }) {
	const { queries } = useApp()
	const current = useQuery(methods.mine, {})
	const [draft, select] = useState<string>()
	const [error, setError] = useState<string>()
	const [notice, setNotice] = useState('')
	const choose = useCall(methods.choose)
	const save = useCall(methods.saveMine)
	const erase = useCall(methods.eraseMine)
	const data = current.data
	const fallback = data?.policy?.defaultProvider || 'roster'
	const selected = draft ?? data?.selected ?? ''
	const changed = !!data && selected !== data.selected
	// Empty reads the saved profile. Let the server resolve the tenant
	// default and its fallbacks, including an inactive directory.
	const preview = selected || fallback
	const lookup = useQuery(methods.mine, {
		preview: !changed ? '' : !selected || unavailable(data.providers, selected) ? 'default' : selected,
	})
	// Account edits may replace a local fallback while this preview is open.
	// Observe an already loaded holder. Mine itself needs no directory grant.
	const updated = useRow<Holder>('roster.Holder', id)?.dateUpdated
	const observed = useRef(updated)
	useEffect(() => {
		if (!updated) return
		const last = observed.current
		observed.current = updated
		if (!last || (last.seconds === updated.seconds && last.nanos === updated.nanos)) return
		queries.forget(methods.mine)
		queries.forget(MeService.method.get)
	}, [queries, updated])
	const refresh = () => {
		queries.forget(methods.mine)
		queries.forget(methods.resolve)
		queries.forget(MeService.method.get)
	}
	if (current.state === 'error') return <Section className="profile-providers">
		<p role="alert">Could not load profile providers. If this session predates the update, sign in again.</p>
		<Button type="button" onClick={refresh}>Retry</Button>
	</Section>
	if (!data) return null
	const busy = choose.state === 'pending' || save.state === 'pending' || erase.state === 'pending'
	const allowed = data.policy?.personalTypes.filter(type => Object.hasOwn(kinds, type)) ?? []
	const noWorkspace = allowed.includes('slack') && !data.providers.some(sharedSlack)
	const types = allowed.filter(type => type !== 'slack' || !noWorkspace)
	const enforced = data.policy?.enforced ?? []
	const available = data.providers.filter(p => !personal(p) ||
		(types.includes(p.spec?.kind ?? '') && slackAvailable(p, data.providers)))
	const missing = !!selected && selected !== 'roster' && !available.some(p => uuid(p.id) === selected)
	const blocked = unavailable(available, selected)
	const apply = async (provider: string) => {
		setError(undefined)
		setNotice('')
		try {
			await choose.call({ provider })
			refresh()
			// Choosing a provider also changes the holder's version. Keep
			// subsequent local profile edits on the current version.
			queries.forget(HolderService.method.get, create(HolderService.method.get.input, { ref: ref(id) }))
			select(undefined)
			setNotice(provider ? 'Profile selected.' : 'Using the tenant default.')
		} catch (error) {
			setError(said(error))
		}
	}
	return <Section className="profile-providers" aria-label="My profile providers">
		<div className="provider-preview">
			<SectionHeading title="Profile providers" />
			<p className="note">Choose which profile others see. Switching profiles keeps the original Roster values.</p>
			<ChoiceField label="Profile to display" value={selected} disabled={busy} onChange={e => {
				select(e.currentTarget.value)
				setNotice('')
				setError(undefined)
			}}>
				<option value="">Tenant default · {sourceName(data.providers, fallback)}</option>
				{missing && <option value={selected} disabled>Unavailable provider</option>}
				<Sources providers={available} />
			</ChoiceField>
			{unavailable(available, preview) && <p className="note">This source is unavailable. The preview shows fallback values.</p>}
			{changed && <p role="status" className="note">Preview only. Your saved choice is {data.selected
				? sourceName(data.providers, data.selected) : 'the tenant default'}.</p>}
			<h4>{changed ? 'Profile preview' : 'Displayed profile'} · Read-only</h4>
			<p className="note">Each field shows its source. Change a value at that source. Enforced fields follow your organisation’s policy.</p>
			{lookup.state === 'error' ? <p role="alert" className="bad">Could not preview this provider.</p>
				: lookup.data?.effective
					? <Preview profile={lookup.data.effective} providers={lookup.data.providers}
						locked={enforced.map(r => r.field)} id={id} may={may} />
					: <p role="status" className="note">Loading preview…</p>}
			<div className="provider-actions">
				<Button type="button" onClick={() => void apply(selected)}
					disabled={!changed || busy || blocked || lookup.state !== 'ok'}>Use this profile</Button>
				<Button type="button" disabled={busy || !data.selected} onClick={() => void apply('')}>Reset to tenant default</Button>
				{changed && <Button type="button" disabled={busy} onClick={() => { select(undefined); setError(undefined) }}>Cancel preview</Button>}
			</div>
			{notice && <p role="status" className="note">{notice}</p>}
			{error && <p role="alert" className="bad">{error}</p>}
		</div>
		{noWorkspace && <p className="note">Personal Slack profiles will be available once your organisation sets up a shared Slack provider.</p>}
		<ProviderManager providers={data.providers} types={types} enforced={enforced} own add edit
			erase={async row => {
				await erase.call({ id: row.id })
				if (draft === uuid(row.id)) select(undefined)
				refresh()
			}}
			save={async (row, input) => {
				const saved = await save.call({
					...(row && { id: row.id, dateUpdated: row.dateUpdated }),
					name: input.name, spec: input.spec,
				})
				select(uuid(saved.id))
				setNotice('')
				setError(undefined)
				refresh()
			}} />
	</Section>
}
