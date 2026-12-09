import { Button, FormField, SearchChoice } from '@lesomnus/nox'
import { useId, useMemo, type ReactNode } from 'react'
import type { Profile } from '#gen/roster/payday/holder_pb.js'

/**
 * Shared profile fields for a person's time zone, accounts elsewhere, and links.
 *
 * None of it is checked by anybody. An account here is what the person wrote,
 * and not an account at a provider a sign-in proved (`Identity`): it is never
 * in a token and nothing grants on it, which is what the pages say where they
 * draw one.
 */

/** One account elsewhere, as a form holds it. */
export type Account = { service: string; handle: string; url: string }

/** One link, as a form holds it. */
export type Link = { name: string; url: string }

/** What a form holds of a profile's accounts and links, read from one. */
export function elsewhere(p: Profile | undefined): { accounts: Account[]; links: Link[] } {
	return {
		accounts: (p?.accounts ?? []).map(({ service, handle, url }) => ({ service, handle, url })),
		links: (p?.links ?? []).map(({ name, url }) => ({ name, url })),
	}
}

/**
 * written is a list as it is sent: each value trimmed, and a row left wholly
 * empty -- added and never filled -- not sent at all.
 */
export function written<T extends Record<string, string>>(rows: readonly T[]): T[] {
	return rows
		.map((row) => Object.fromEntries(Object.entries(row).map(([k, v]) => [k, v.trim()])) as T)
		.filter((row) => Object.values(row).some((v) => v !== ''))
}

/** The names this browser knows, `UTC` among them, which some leave out. */
function zones(): string[] {
	const listed = Intl.supportedValuesOf('timeZone')
	return listed.includes('UTC') ? listed : [...listed, 'UTC']
}

/**
 * TimeZone is a time zone chosen by name, or none. A name stored that this
 * browser does not list is still shown, and kept unless somebody chooses
 * another: the browser's list is not the server's database.
 */
export function TimeZone(props: { value: string; disabled: boolean; onChange: (value: string) => void }): ReactNode {
	const known = useMemo(zones, [])
	const options = useMemo(() => {
		const names = props.value === '' || known.includes(props.value) ? known : [props.value, ...known]
		return names.map((name) => ({ value: name, label: name.replaceAll('_', ' '), searchText: name }))
	}, [known, props.value])

	return <SearchChoice label="Time zone" placeholder="Not said" value={props.value} options={options}
		historyKey="roster.profile.time-zone" disabled={props.disabled}
		onChange={props.onChange} onClear={() => props.onChange('')} />
}

export function ProfileExternalLink({ href, children, className }: { href: string; children: ReactNode; className?: string }): ReactNode {
	return <a href={href} target="_blank" rel="noopener noreferrer nofollow" className={className}>{children}</a>
}

/**
 * Elsewhere is a person's accounts and links, read: each as a link where it
 * has an address, and an account with only a handle as text.
 */
export function Elsewhere(props: { accounts: readonly Account[]; links: readonly Link[] }): ReactNode {
	if (props.accounts.length === 0 && props.links.length === 0) return null
	return <dl className="profile-elsewhere">
		{props.accounts.length > 0 && <div>
			<dt>Accounts</dt>
			{props.accounts.map((v, i) => <dd key={i} className="profile-account">
				<span className="profile-account-service">{v.service}</span>{' '}
				{v.url === '' ? <span>{v.handle}</span> : <ProfileExternalLink href={v.url}>{v.handle || v.url}</ProfileExternalLink>}
			</dd>)}
		</div>}
		{props.links.length > 0 && <div>
			<dt>Links</dt>
			{props.links.map((v, i) => <dd key={i} className="profile-link"><ProfileExternalLink href={v.url}>{v.name}</ProfileExternalLink></dd>)}
		</div>}
	</dl>
}

/**
 * Rows is a list a person adds to, edits and removes from: one input per
 * column of a row, saved with the profile. Each row with an address carries a
 * link to it, so what is written can be followed before it is saved.
 */
function Rows<T extends Record<string, string>>(props: {
	label: string
	what: string
	columns: readonly { key: keyof T & string; label: string; placeholder: string; max?: number }[]
	empty: T
	rows: readonly T[]
	most: number
	disabled: boolean
	onChange: (rows: T[]) => void
}): ReactNode {
	const id = useId()
	const set = (i: number, key: keyof T, value: string) =>
		props.onChange(props.rows.map((row, at) => at === i ? { ...row, [key]: value } : row))

	return <FormField label={props.label} fullWidth>
		<div className="profile-rows" role="group" aria-label={props.label}>
			{props.rows.map((row, i) => <div key={i} className="profile-row" role="group" aria-label={`${props.what} ${i + 1}`}>
				{props.columns.map((c) => <input key={c.key} id={`${id}-${i}-${c.key}`} aria-label={`${props.what} ${i + 1} ${c.label}`}
					placeholder={c.placeholder} value={row[c.key]} maxLength={c.max} disabled={props.disabled}
					onChange={(event) => set(i, c.key, event.currentTarget.value)} />)}
				{(row['url'] ?? '').startsWith('https://') && <ProfileExternalLink href={row['url'] ?? ''}>open</ProfileExternalLink>}
				<Button type="button" disabled={props.disabled} aria-label={`Remove ${props.what} ${i + 1}`}
					onClick={() => props.onChange(props.rows.filter((_, at) => at !== i))}>Remove</Button>
			</div>)}
			{props.rows.length < props.most && <Button type="button" disabled={props.disabled}
				onClick={() => props.onChange([...props.rows, { ...props.empty }])}>Add {props.what}</Button>}
		</div>
	</FormField>
}

// Bounded as the server bounds them (`server/core/form.go`).
const mostAddress = 512
export const profileAccounts = {
	most: 5,
	empty: { service: '', handle: '', url: '' },
	columns: [
		{ key: 'service', label: 'service', placeholder: 'GitHub', max: 32, required: true },
		{ key: 'handle', label: 'handle', placeholder: 'handle', max: 64, required: false },
		{ key: 'url', label: 'address', placeholder: 'https://…', max: mostAddress, required: false },
	],
} as const
export const profileLinks = {
	most: 5,
	empty: { name: '', url: '' },
	columns: [
		{ key: 'name', label: 'name', placeholder: 'Blog', max: 64, required: true },
		{ key: 'url', label: 'address', placeholder: 'https://…', max: mostAddress, required: true },
	],
} as const

/** Accounts is the list of a person's accounts elsewhere, edited. */
export function Accounts(props: { rows: readonly Account[]; disabled: boolean; onChange: (rows: Account[]) => void }): ReactNode {
	return <Rows<Account> label="Accounts elsewhere" what="account" {...profileAccounts}
		rows={props.rows} disabled={props.disabled} onChange={props.onChange} />
}

/** Links is the list of a person's links, edited. */
export function Links(props: { rows: readonly Link[]; disabled: boolean; onChange: (rows: Link[]) => void }): ReactNode {
	return <Rows<Link> label="Links" what="link" {...profileLinks}
		rows={props.rows} disabled={props.disabled} onChange={props.onChange} />
}
