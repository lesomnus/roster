import { AddIcon } from '@lesomnus/nox/icons/semantic'
import { Button, Card, CardActions, Dialog, FieldLabel, Section, SectionHeading } from '@lesomnus/nox'
import { useId, useRef, useState, type ReactNode } from 'react'
import { CardGrid } from '#lib/card-grid.js'
import { Form, Input } from '#lib/presentation.js'
import { ProfileExternalLink, profileAccounts, profileLinks, written, type Account, type Link } from '#lib/profile-fields.js'

import { AccountAdd, AccountLogo, accountHandleLabel, profileUrl } from './account-add.js'

const profileTables = {
	account: {
		title: 'Accounts elsewhere',
		description: 'Unverified accounts listed in the holder’s profile. They are for reference and grant no sign-in access.',
	},
	link: { title: 'Links', description: '' },
} as const
type ProfileTableName = keyof typeof profileTables

function columnTitle({ key, label }: { key: string; label: string }): string {
	return key === 'url' ? 'URL' : label[0]!.toUpperCase() + label.slice(1)
}

export function HolderProfileTables({ accounts, links, editable, busy, onAccounts, onLinks }: {
	accounts: readonly Account[]
	links: readonly Link[]
	editable: boolean
	busy: boolean
	onAccounts(rows: Account[]): void
	onLinks(rows: Link[]): void
}): ReactNode {
	return <>
		<ProfileTable<Account> {...profileAccounts} rows={accounts} name="account" editable={editable} busy={busy} onChange={onAccounts} />
		<ProfileTable<Link> {...profileLinks} rows={links} name="link" editable={editable} busy={busy} onChange={onLinks} />
	</>
}

export function HolderProfileTablesSkeleton(): ReactNode {
	return <>
		<ProfileCardLayout name="account" count={0} loading add={{ disabled: true }}>{null}</ProfileCardLayout>
		<ProfileCardLayout name="link" count={0} loading add={{ disabled: true }}>{null}</ProfileCardLayout>
	</>
}

function ProfileCardLayout({ name, add, children, count, loading = false }: {
	count: number
	loading?: boolean
	name: ProfileTableName
	add: { disabled: boolean; onClick?: () => void } | undefined
	children: ReactNode
}): ReactNode {
	const { title, description } = profileTables[name]
	const heading = <SectionHeading titleAs="h5" title={<FieldLabel label={title} description={description} />} actions={
		add !== undefined && <Button type="button" variant="toolbar" aria-label={`Add ${name}`} aria-haspopup="dialog" {...add}>
			<AddIcon />
		</Button>
	} />
	return <Section className="holder-profile-cards card-grid-section" data-profile-list={name} aria-label={title}>
		{heading}
		<CardGrid visibleRows={2.35} label={title} count={count} busy={loading} scrollbarOffset={0}
			fitColumns={{ minimum: 2, maximum: 3, preferredWidth: 170 }}>{children}</CardGrid>
	</Section>
}

function ProfileTable<T extends { url: string } & Record<string, string>>({ columns, empty, rows, most, name, editable, busy, onChange }: {
	columns: readonly { key: keyof T & string; label: string; max: number; required: boolean }[]
	empty: T
	rows: readonly T[]
	most: number
	name: ProfileTableName
	editable: boolean
	busy: boolean
	onChange(rows: T[]): void
}): ReactNode {
	const form = useId()
	const firstInput = useRef<HTMLInputElement>(null)
	const [editor, setEditor] = useState<{ index: number | null; row: T; open: boolean; preset?: string; manualUrl?: boolean }>()
	const adding = editor?.index === null
	const dialogTitle = `${adding ? 'Add' : 'Edit'} ${name}`
	const close = () => setEditor((current) => current === undefined ? undefined : { ...current, open: false })
	const canAdd = editable && !busy && rows.length < most
	const ready = editor !== undefined && columns.every(({ key, required }) => !required || Boolean(editor.row[key]?.trim()))
		&& (name === 'link' || Boolean(editor.row['handle']?.trim() || editor.row.url.trim()))

	const actions = <>
		<Button type="button" onClick={close}>Cancel</Button>
		<Button type="submit" form={form} disabled={!editable || busy || !ready || (adding && !canAdd)}>Confirm</Button>
	</>
	const fields = editor !== undefined && <Form key={editor.preset} id={form} onSubmit={(event) => {
		event.preventDefault()
		if (!editable || busy || !ready || (adding && !canAdd)) return
		const row = written([editor.row])[0]!
		const input = event.currentTarget.elements.namedItem('url') as HTMLInputElement
		const url = URL.canParse(row.url) ? new URL(row.url) : undefined
		if (row.url !== '' && (url?.protocol !== 'https:' || url.username !== '' || url.password !== '')) {
			input.setCustomValidity('Enter an HTTPS URL without credentials.')
			input.reportValidity()
			return
		}
		onChange(adding ? [...rows, row] : rows.map((previous, index) => index === editor.index ? row : previous))
		close()
	}}>
		{columns.map(({ key, label, max, required }, index) => <Input key={key} ref={index === 0 ? firstInput : undefined}
			label={key === 'handle' ? accountHandleLabel(editor.row['service'] ?? '') : columnTitle({ key, label })}
			name={key} type={key === 'url' ? 'url' : 'text'} maxLength={max}
			required={required || (key === 'handle' && !editor.row.url)} value={editor.row[key]} disabled={!editable || busy}
			onChange={(event) => {
				event.currentTarget.setCustomValidity('')
				const row = { ...editor.row, [key]: event.currentTarget.value }
				if (editor.preset && !editor.manualUrl && (key === 'handle' || key === 'service')) {
					row.url = profileUrl(row['service'] ?? '', row['handle'] ?? '')
				}
				setEditor({ ...editor, row, manualUrl: key === 'url' || !!editor.manualUrl })
			}} />)}
	</Form>

	return <>
		<ProfileCardLayout name={name} count={rows.length} add={editable ? { disabled: !canAdd, onClick: () => setEditor({ index: null, row: { ...empty }, open: true }) } : undefined}>
			{name === 'account' ? rows.map((row, index) => {
				const service = row['service'] ?? ''
				const handle = row['handle']
				const content = <span className="card-grid-label">
					<span className="account-service"><AccountLogo service={service} /><strong title={service}>{service}</strong></span>
					{handle && <small title={handle}>{handle}</small>}
				</span>
				return editable
					? <Section key={index} as="button" type="button" effect="none" className="card-grid-card" aria-haspopup="dialog"
						disabled={busy} aria-label={`Edit account ${service}${handle ? ' ' + handle : ''}`}
						onClick={() => setEditor({ index, row: { ...row }, open: true })}>{content}</Section>
					: <div key={index} className="card-grid-card">{content}</div>
			}) : rows.map((row, index) => {
				const title = row['name'] || '—'
				return <div key={index} className="card-grid-card profile-link-card">
					<div className="card-grid-label">
						{editable ? <button type="button" aria-label={`Edit link ${title}`} aria-haspopup="dialog" disabled={busy}
							title={title} onClick={() => setEditor({ index, row: { ...row }, open: true })}>
							<strong>{title}</strong>
						</button> : <strong title={title}>{title}</strong>}
						<ProfileExternalLink href={row.url}>{row.url}</ProfileExternalLink>
					</div>
				</div>
			})}
		</ProfileCardLayout>
		{editor !== undefined && (adding && name === 'account'
			? <AccountAdd open={editor.open} close={close} onClosed={() => setEditor(undefined)} actions={actions}
				choose={preset => {
					if (editor.preset !== preset) setEditor({ ...editor, preset, manualUrl: false, row: { ...empty, service: preset } })
				}}>{fields}</AccountAdd>
			: <Dialog open={editor.open} onClose={close} onClosed={() => setEditor(undefined)}
				initialFocus={firstInput} frame={false} aria-label={dialogTitle}>
				<Card title={dialogTitle} close={close} closeLabel="Close" footer={<CardActions>
					{editor.index !== null && <Button type="button" className="danger modal-erase-action" disabled={!editable || busy}
						onClick={() => { onChange(rows.filter((_, index) => index !== editor.index)); close() }}>Erase</Button>}
					{actions}
				</CardActions>}>{fields}</Card>
			</Dialog>)}
	</>
}
