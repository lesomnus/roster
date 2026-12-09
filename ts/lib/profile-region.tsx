import { FormField, MenuGroupLabel, MenuItem, ValueMenu, type ValueOption } from '@lesomnus/nox'
import { getCountry, getTimezone } from 'countries-and-timezones'
import availableLocales from 'cldr-core/availableLocales.json'
import defaultContent from 'cldr-core/defaultContent.json'
import primaryZones from 'cldr-core/supplemental/primaryZones.json'
import territoryInfo from 'cldr-core/supplemental/territoryInfo.json'
import { useMemo, useRef, useState } from 'react'

const localeTags = [...new Set([...availableLocales.availableLocales.full, ...defaultContent.defaultContent])].sort()
const primaryZone: Record<string, string> = primaryZones.supplemental.primaryZones
const territories: Record<string, { _population: string; languagePopulation?: Record<string, {
	_populationPercent: string
	_officialStatus?: string
}> }> = territoryInfo.supplemental.territoryInfo
const languageNames = new Intl.DisplayNames(['en'], { type: 'language', fallback: 'none' })
const maxLocaleLength = 35 // server/core/form.go

// Larger regions without a CLDR primary zone have several common choices.
const commonZones: Record<string, string[]> = {
	US: ['America/New_York', 'America/Chicago', 'America/Los_Angeles'],
	CA: ['America/Toronto', 'America/Vancouver', 'America/Edmonton'],
	AU: ['Australia/Sydney', 'Australia/Brisbane', 'Australia/Perth'],
	BR: ['America/Sao_Paulo', 'America/Manaus', 'America/Recife'],
	RU: ['Europe/Moscow', 'Asia/Yekaterinburg', 'Asia/Novosibirsk'],
}

function parseLocale(tag: string): Intl.Locale | undefined {
	if (tag.length === 0 || tag.length > maxLocaleLength) return undefined
	try { return new Intl.Locale(tag.replaceAll('_', '-')) } catch { return undefined }
}

function localeOption(value: string): ValueOption {
	const locale = parseLocale(value)
	const name = locale === undefined ? undefined : languageNames.of(locale.baseName)
	return { value, label: name === undefined ? value : `${value} · ${name}` }
}

function localesForZone(zone: string): string[] {
	const [region] = getTimezone(zone)?.countries ?? []
	if (region === undefined) return []
	const population = territories[region]?.languagePopulation ?? {}
	const ranked = Object.entries(population).sort(([, a], [, b]) => Number(b._populationPercent) - Number(a._populationPercent))
	const official = ranked.filter(([, value]) => value._officialStatus === 'official')
	return (official.length > 0 ? official : ranked.slice(0, 1)).slice(0, 3)
		.map(([language]) => `${language.replaceAll('_', '-')}-${region}`)
}

function zonesForLocale(locale: string, browserZone: string): string[] {
	const region = parseLocale(locale)?.maximize().region
	if (region === undefined) return []
	const zones = getCountry(region)?.timezones ?? []
	const preferred = [browserZone, primaryZone[region] ?? '', ...(commonZones[region] ?? [])]
		.filter((zone) => getTimezone(zone)?.countries.some((country) => country === region))
	const local = zones.filter((zone) => getTimezone(zone)?.countries[0] === region)
	return [...new Set([...preferred, ...local, ...zones])].slice(0, 3)
}

type Recommendation = { value: string; source: string }

function recommendations(browser: string, related: readonly string[], source: string): Recommendation[] {
	return [...new Set([browser, ...related].filter(Boolean))].map((value) => ({
		value,
		source: value === browser ? related.includes(value) ? `Browser · ${source}` : 'Browser' : source,
	}))
}

function RegionalPicker({ label, value, options, suggested, disabled, onChange }: {
	label: string
	value: string
	options: ValueOption[]
	suggested: Recommendation[]
	disabled: boolean
	onChange(value: string): void
}): React.ReactNode {
	const field = useRef<HTMLDivElement>(null)
	const [query, setQuery] = useState('')
	const term = query.trim()
	const listed = useMemo(() => {
		if (term === '') return []
		const byValue = new Map(options.map((option) => [option.value, option]))
		const entered = label === 'Locale' ? parseLocale(term)?.toString() ?? term : term
		for (const extra of [value, ...suggested.map((option) => option.value)]) {
			if (extra && !byValue.has(extra)) byValue.set(extra, label === 'Locale' ? localeOption(extra) : { value: extra, label: extra })
		}
		const folded = entered.toLowerCase()
		const exact = [...byValue.values()].find((option) => option.value.toLowerCase() === folded)
		if (exact !== undefined) {
			byValue.delete(exact.value)
			return [{ ...exact, searchText: `${exact.searchText ?? ''} ${term}` }, ...byValue.values()]
		}
		if (label === 'Locale' && [...entered].length > maxLocaleLength) return [...byValue.values()]
		// The browser's list can omit values the server accepts, such as IANA aliases.
		return [...byValue.values(), { value: entered, label: `Use “${entered}”`, searchText: term }]
	}, [label, options, suggested, term, value])

	function chooseFixed(next: string) {
		onChange(next)
		const trigger = field.current?.querySelector<HTMLButtonElement>('button[role="combobox"]')
		trigger?.click()
		trigger?.focus({ preventScroll: true })
	}

	return <FormField label={label} ref={field}>
		<ValueMenu label={label} value={value} display={value || 'Not set'} disabled={disabled} searchable
			menuClassName={term === '' ? 'profile-region-menu' : 'profile-region-menu has-query'}
			options={listed} onQueryChange={setQuery} choose={onChange} minMenuWidth={248}
			header={suggested.length > 0 && <>
				<MenuGroupLabel>Recommended</MenuGroupLabel>
				{suggested.map(({ value, source }) => <MenuItem key={value} type="button"
					trailing={<small className="dim">{source}</small>} onClick={() => chooseFixed(value)}>{value}</MenuItem>)}
			</>}
			footer={value !== '' && <MenuItem type="button" onClick={() => chooseFixed('')}>Clear {label.toLowerCase()}</MenuItem>}
		/>
	</FormField>
}

export function ProfileRegionFields({ locale, timeZone, disabled, onLocale, onTimeZone }: {
	locale: string
	timeZone: string
	disabled: boolean
	onLocale(value: string): void
	onTimeZone(value: string): void
}): React.ReactNode {
	const browserLocale = navigator.language
	const browserZone = new Intl.DateTimeFormat().resolvedOptions().timeZone
	const locales = useMemo(() => localeTags.map(localeOption), [])
	const zones = useMemo(() => [...new Set([...Intl.supportedValuesOf('timeZone'), 'UTC'])].sort()
		.map((value) => ({ value, label: value.replaceAll('_', ' '), searchText: value })), [])

	return <>
		<RegionalPicker label="Locale" value={locale} options={locales} disabled={disabled} onChange={onLocale}
			suggested={recommendations(browserLocale, localesForZone(timeZone), 'From time zone')} />
		<RegionalPicker label="Time zone" value={timeZone} options={zones} disabled={disabled} onChange={onTimeZone}
			suggested={recommendations(browserZone, zonesForLocale(locale, browserZone), 'From locale')} />
	</>
}
