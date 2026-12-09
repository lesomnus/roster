import { Button, Card, CardActions, Dialog, FieldLabel, Skeleton, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, TableScrollArea } from '@lesomnus/nox'
import { useId, useRef, useState, type ReactNode } from 'react'
import { Form, Input } from '#lib/presentation.js'
import { ProfileExternalLink, profileAccounts, profileLinks, written, type Account, type Link } from '#lib/profile-fields.js'

const profileTables = {
	account: {
		title: 'Accounts elsewhere', columns: profileAccounts.columns,
		description: 'Unverified accounts listed in the holder’s profile. They are for reference and grant no sign-in access.',
	},
	link: { title: 'Links', columns: profileLinks.columns, description: '' },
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
		{(['account', 'link'] as const).map((name) => <ProfileTableLayout key={name} name={name} add={{ disabled: true }}>
			<TableRow><TableCell colSpan={profileTables[name].columns.length} className="holder-profile-list-placeholder" aria-hidden="true">
				<Skeleton variant="rect" height="var(--profile-table-body-height)" />
			</TableCell></TableRow>
		</ProfileTableLayout>)}
	</>
}

function ProfileTableLayout({ name, add, children }: {
	name: ProfileTableName
	add: { disabled: boolean; onClick?: () => void } | undefined
	children: ReactNode
}): ReactNode {
	const { title, columns, description } = profileTables[name]
	return <div className="holder-profile-list" data-profile-list={name}>
		<header className="holder-profile-list-heading">
			<h5><FieldLabel label={title} description={description} /></h5>
			{add !== undefined && <Button type="button" variant="toolbar" aria-label={`Add ${name}`} aria-haspopup="dialog" {...add}>
				<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5"
					strokeLinecap="round" aria-hidden="true"><path d="M8 3.5v9m-4.5-4.5h9" /></svg>
			</Button>}
		</header>
		<TableScrollArea className="holder-profile-list-scroll" horizontalScrollbar={false} scrollbarLabel={`Scroll ${title}`}>
			<Table aria-label={title}>
				<TableHeader><TableRow>{columns.map((column) => <TableHead key={column.key}>{columnTitle(column)}</TableHead>)}</TableRow></TableHeader>
				<TableBody>{children}</TableBody>
			</Table>
		</TableScrollArea>
	</div>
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
	const [editor, setEditor] = useState<{ index: number | null; row: T; open: boolean }>()
	const adding = editor?.index === null
	const dialogTitle = `${adding ? 'Add' : 'Edit'} ${name}`
	const first = columns[0]!
	const close = () => setEditor((current) => current === undefined ? undefined : { ...current, open: false })
	const canAdd = editable && !busy && rows.length < most
	const ready = editor !== undefined && columns.every(({ key, required }) => !required || Boolean(editor.row[key]?.trim()))
		&& (name === 'link' || Boolean(editor.row['handle']?.trim() || editor.row.url.trim()))

	return <>
		<ProfileTableLayout name={name} add={editable ? { disabled: !canAdd, onClick: () => setEditor({ index: null, row: { ...empty }, open: true }) } : undefined}>
			{rows.map((row, index) => <TableRow key={index}>
				{columns.map(({ key }) => <TableCell key={key}>
					{key === 'url' && row.url !== '' ? <ProfileExternalLink className="profile-list-value" href={row.url}>{row.url}</ProfileExternalLink>
						: key === first.key && editable ? <Button type="button" variant="toolbar" className="profile-list-edit"
							aria-label={`Edit ${name} ${row[key]}`} aria-haspopup="dialog" disabled={busy}
							onClick={() => setEditor({ index, row: { ...row }, open: true })}>
							<span className="profile-list-value" title={row[key]}>{row[key] || '—'}</span>
						</Button> : <span className="profile-list-value" title={row[key]}>{row[key] || '—'}</span>}
				</TableCell>)}
			</TableRow>)}
			{rows.length === 0 && <TableRow><TableCell colSpan={columns.length} className="none">No {name}s</TableCell></TableRow>}
		</ProfileTableLayout>
		{editor !== undefined && <Dialog open={editor.open} onClose={close} onClosed={() => setEditor(undefined)}
			initialFocus={firstInput} frame={false} aria-label={dialogTitle}>
			<Card title={dialogTitle} close={close} closeLabel="Close" footer={<CardActions>
				{editor.index !== null && <Button type="button" className="danger holder-profile-list-remove" disabled={!editable || busy}
					onClick={() => { onChange(rows.filter((_, index) => index !== editor.index)); close() }}>Remove</Button>}
				<Button type="button" onClick={close}>Cancel</Button>
				<Button type="submit" form={form} disabled={!editable || busy || !ready || (adding && !canAdd)}>Confirm</Button>
			</CardActions>}>
				<Form id={form} onSubmit={(event) => {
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
						label={columnTitle({ key, label })} name={key} type={key === 'url' ? 'url' : 'text'} maxLength={max}
						required={required || (key === 'handle' && !editor.row.url)} value={editor.row[key]} disabled={!editable || busy}
						onChange={(event) => {
							event.currentTarget.setCustomValidity('')
							setEditor({ ...editor, row: { ...editor.row, [key]: event.currentTarget.value } })
						}} />)}
				</Form>
			</Card>
		</Dialog>}
	</>
}
