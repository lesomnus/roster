import type { DescMessage, DescMethodUnary, Message, MessageInitShape } from '@bufbuild/protobuf'
import type { GenMessage } from '@bufbuild/protobuf/codegenv2'
import { ActionMenu, Button, Card, CardActions, Dialog, ScrollArea } from '@lesomnus/nox'
import { useId, useRef, useState, type ReactNode } from 'react'
import { createPortal } from 'react-dom'

import { AliasNameLink, AliasTable, useTableSelection, type RowLink } from '#lib/alias-table.js'
import { ListPage, useListPages } from '#lib/list-pages.js'
import { ErrorPopover, Form } from '#lib/presentation.js'
import { said, uuid, when } from '#lib/tenant/parts.js'

export type DirectoryControls = { filter: string; actionTarget: HTMLElement | null }

type DirectoryForm = {
	title: string
	fields: ReactNode
	submit: (data: FormData) => Promise<unknown>
	confirm?: string
	danger?: boolean
}

type DirectoryPanel = { title: string; body: ReactNode }

type DirectoryRow = { id: Uint8Array }

type DirectoryTableProps<Row extends DirectoryRow> = DirectoryControls & {
	label: string
	singular: string
	name: (item: Row) => { name: string; alias?: string }
	link?: (item: Row) => (RowLink & Pick<Parameters<typeof AliasNameLink>[0], 'arrow' | 'emptyName'>) | undefined
	match: (item: Row) => string
	columns: readonly { field: string; width: number; grow?: boolean; cell: (item: Row) => ReactNode }[]
	sectionHeader?: (actions: ReactNode) => ReactNode
	add?: DirectoryForm & { enabled: boolean }
	edit?: { enabled: boolean; form: (item: Row) => DirectoryForm }
	details?: (item: Row) => DirectoryPanel
	erase: { enabled: boolean; run: (item: Row) => Promise<unknown>; allowed?: (item: Row) => boolean; label?: string; description?: string }
	extra?: DirectoryPanel
	more?: readonly { label: string; enabled: (item: Row) => boolean; form: (item: Row) => DirectoryForm }[]
}

export function useDirectoryPages<I extends DescMessage, Page extends Message & { next: string; items: DirectoryRow[] }>(
	method: DescMethodUnary<I, GenMessage<Page>>,
	input: (after: string) => MessageInitShape<I>,
) {
	const list = useListPages<Page>()
	const rows = new Map<string, Page['items'][number]>(list.cursors.flatMap((after) =>
		(list.pages.get(after)?.data?.items ?? []).map((item) => [uuid(item.id), item] as const)))
	return {
		rows: [...rows.values()], pending: list.pending, error: list.failure?.error, onRetry: list.retry(method, input), onMore: list.onMore,
		subscriptions: <>{list.cursors.map((after) => <ListPage key={after} method={method} input={input(after)} after={after} onRead={list.received} />)}</>,
	}
}

export function Directory<I extends DescMessage, Page extends Message & { next: string; items: DirectoryRow[] }>({ method, input, ...props }: DirectoryTableProps<Page['items'][number]> & {
	method: DescMethodUnary<I, GenMessage<Page>>
	input: (after: string) => MessageInitShape<I>
}): ReactNode {
	const { subscriptions, ...list } = useDirectoryPages(method, input)
	return <>{subscriptions}<DirectoryTable {...props} {...list} /></>
}

export function DirectoryTable<Row extends DirectoryRow>({
	label, singular, rows, pending, error, onRetry, onMore, filter, actionTarget, name, link, match, columns, sectionHeader, add, edit, details, erase, extra, more,
}: DirectoryTableProps<Row> & {
	rows: readonly Row[]
	pending: boolean
	error?: unknown
	onRetry?: (() => void) | undefined
	onMore?: (() => void) | undefined
}): ReactNode {
	const selection = useTableSelection()
	const [panel, setPanel] = useState<DirectoryForm | DirectoryPanel>()
	const [open, setOpen] = useState(false)
	const needle = filter.trim().toLowerCase()
	const items = rows.filter((item) => match(item).toLowerCase().includes(needle))
		.map((data) => ({ id: data.id, alias: name(data).alias || name(data).name, data }))
	const checked = items.filter((item) => selection.selected.has(uuid(item.id)))
	const erasable = checked.filter(({ data }) => erase.allowed?.(data) ?? true)
	const show = (content: DirectoryForm | DirectoryPanel) => { setPanel(content); setOpen(true) }
	const showItem = details ?? (edit?.enabled ? edit.form : undefined)
	const eraseLabel = erase.label ?? 'Erase'
	const itemLabel = (row: Row) => {
		const identity = name(row)
		return identity.name || identity.alias || uuid(row.id)
	}

	function confirmErase() {
		const remaining = new Map(erasable.map((item) => [uuid(item.id), item]))
		const target = erasable.length === 1 ? itemLabel(erasable[0]!.data) : `${erasable.length} ${label.toLowerCase()}`
		show({ title: `${eraseLabel} ${target}`, confirm: eraseLabel, danger: true, fields: erase.description && <p>{erase.description}</p>, submit: async () => {
			const removed = new Set<string>()
			const errors: string[] = []
			for (const [id, item] of remaining) {
				try {
					await erase.run(item.data)
					removed.add(id)
					remaining.delete(id)
				} catch (failure) {
					errors.push(`${itemLabel(item.data)}: ${said(failure)}`)
				}
			}
			selection.setSelected((current) => new Set([...current].filter((id) => !removed.has(id))))
			if (errors.length > 0) throw new Error(errors.join('\n'))
		} })
	}

	const actions = <>
		{add !== undefined && <Button type="button" variant="toolbar" className="console-topbar-add" aria-label={add.title}
			aria-haspopup="dialog" title={add.title} disabled={!add.enabled} onClick={() => show(add)}>
			<svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5"
				strokeLinecap="round" aria-hidden="true"><path d="M8 3.5v9m-4.5-4.5h9" /></svg>
		</Button>}
		<div className="console-topbar-menu">
			<ActionMenu label={`${singular} actions`} triggerClassName="console-topbar-more" items={[
				...(extra === undefined ? [] : [{ label: extra.title, run: () => show(extra) }]),
				...(edit === undefined ? [] : [{ label: 'Edit', disabled: !edit.enabled || checked.length !== 1, run: () => show(edit.form(checked[0]!.data)) }]),
				...(more ?? []).map((action) => ({ label: action.label, disabled: checked.length !== 1 || !action.enabled(checked[0]!.data),
					run: () => show(action.form(checked[0]!.data)) })),
				{ label: eraseLabel, danger: true, disabled: !erase.enabled || erasable.length === 0, run: confirmErase },
			]} />
		</div>
	</>
	return <>
		{sectionHeader === undefined && actionTarget !== null && createPortal(actions, actionTarget)}
		<AliasTable label={label} tableLabel={`${singular} list`} tableClassName="named-list-table" header={sectionHeader?.(actions)} items={items} selection={selection} columns={[
			{ field: 'name', width: 208, cell: ({ data }) => {
				const identity = name(data)
				const target = link?.(data)
				if (target !== undefined) return <AliasNameLink {...target} name={identity.name} alias={identity.alias ?? ''} />
				const text = <span className="directory-name-label"><span title={identity.name}>{identity.name}</span>
					{identity.alias && <small title={identity.alias}>{identity.alias}</small>}</span>
				return showItem === undefined ? text : <Button type="button" rowAware className="directory-name-button" aria-haspopup="dialog"
					onClick={() => show(showItem(data))}>{text}
					<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"
						strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M5 12h14m-6-6 6 6-6 6" /></svg>
				</Button>
			} },
			...columns.map(({ cell, ...column }) => ({ ...column, cell: ({ data }: (typeof items)[number]) => cell(data) })),
		]} empty={rows.length === 0 ? `No ${label.toLowerCase()}` : `No matching ${label.toLowerCase()}`}
			pending={pending} error={error} onRetry={onRetry} onMore={onMore} />
		{panel !== undefined && <DirectoryDialog panel={panel} open={open} close={() => setOpen(false)} onClosed={() => setPanel(undefined)} />}
	</>
}

function DirectoryDialog({ panel, open, close, onClosed }: {
	panel: DirectoryForm | DirectoryPanel
	open: boolean
	close: () => void
	onClosed: () => void
}): ReactNode {
	const [pending, setPending] = useState(false)
	const [error, setError] = useState<string | null>(null)
	const first = useRef<HTMLElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const cancel = useRef<HTMLButtonElement>(null)
	const busy = useRef(false)
	const form = useId()
	const editing = 'submit' in panel
	const dismiss = () => { if (!busy.current) close() }

	return <Dialog open={open} onClose={dismiss} onClosed={onClosed} dismissible={!pending} frame={false}
		initialFocus={editing && panel.danger ? cancel : first} aria-label={panel.title}>
		<Card title={panel.title} close={dismiss} closeLabel="Close" closeDisabled={pending} footer={editing ? <CardActions>
			<Button ref={cancel} type="button" onClick={dismiss} disabled={pending}>Cancel</Button>
			<Button ref={confirm} type="submit" form={form} className={panel.danger ? 'danger' : ''} loading={pending}>{panel.confirm ?? 'Confirm'}</Button>
		</CardActions> : undefined}>
			<ScrollArea className="directory-dialog-scroll" scrollbarLabel={`Scroll ${panel.title.toLowerCase()}`}>
				{editing ? <Form id={form} className="directory-form"
					ref={(node) => { first.current = node?.querySelector('input:not([type="hidden"]), select, textarea, button') ?? null }}
					onSubmit={async (event) => {
						event.preventDefault()
						if (busy.current) return
						const data = new FormData(event.currentTarget)
						busy.current = true
						setPending(true)
						setError(null)
						try { await panel.submit(data); close() } catch (failure) { setError(said(failure)) } finally {
							busy.current = false
							setPending(false)
						}
					}}>{panel.fields}</Form> : panel.body}
			</ScrollArea>
			<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
		</Card>
	</Dialog>
}

export function DirectoryDate({ value }: { value: { seconds: bigint } | undefined }): ReactNode {
	const date = when(value)
	return date ? <time className="mono" dateTime={date}>{date}</time> : '—'
}

export function DirectoryValue({ value }: { value: string }): ReactNode {
	return <span className="directory-value" title={value || undefined}>{value || '—'}</span>
}
