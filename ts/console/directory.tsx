import { AddIcon } from '@lesomnus/nox/icons/semantic'
import { column } from '#lib/list-columns.js'
import type { DescMessage, DescMethodUnary, Message, MessageInitShape } from '@bufbuild/protobuf'
import type { GenMessage } from '@bufbuild/protobuf/codegenv2'
import { ActionMenu, Button, Section } from '@lesomnus/nox'
import { type ReactNode } from 'react'
import { createPortal } from 'react-dom'

import { AliasNameLink, AliasTable, DirectoryNameButton, useTableSelection, type RowLink } from '#lib/alias-table.js'
import { CardGrid, GridCard } from '#lib/card-grid.js'
import { ListPage, useListPages } from '#lib/list-pages.js'
import { useRecordDialog, type DirectoryForm, type DirectoryAction, type DirectoryPanel } from '#lib/record-dialog.js'
import { said, uuid, when } from '#lib/tenant/parts.js'

export type DirectoryControls = { filter: string; actionTarget: HTMLElement | null }

export function DirectoryAddButton({ label, disabled, onClick }: {
	label: string
	disabled: boolean
	onClick: () => void
}): ReactNode {
	return <Button type="button" variant="toolbar" className="console-topbar-add" aria-label={label}
		aria-haspopup="dialog" title={label} disabled={disabled} onClick={onClick}>
		<AddIcon />
	</Button>
}

type DirectoryRow = { id: Uint8Array }
type DirectoryColumn<Row> = { field: string; header?: ReactNode; onFilter?: (item: Row) => void; width: number; grow?: boolean; cell: (item: Row) => ReactNode }

export const cardColumns = {
	portrait: { minimum: 3, preferredWidth: 120 },
	square: { minimum: 2, maximum: 5, preferredWidth: 148 },
}

type DirectoryLayout<Row> =
	| { columns: readonly DirectoryColumn<Row>[]; card?: never; cardShape?: never; highlightedCard?: never; onRowHover?: (row: Row | undefined) => void }
	| { card: (item: Row) => {
		title?: string
		subtitle?: string | undefined
		leading?: ReactNode
		verified?: string | undefined
	}; cardShape?: keyof typeof cardColumns; highlightedCard?: string | undefined; columns?: never; onRowHover?: never; selectable: false }

type DirectoryTableProps<Row extends DirectoryRow> = Pick<DirectoryControls, 'actionTarget'> & DirectoryLayout<Row> & {
	label: string
	singular: string
	selectable?: boolean
	filter?: string
	name: (item: Row) => { name: string; alias?: string }
	link?: (item: Row) => (RowLink & Pick<Parameters<typeof AliasNameLink>[0], 'arrow' | 'emptyName' | 'icon'>) | undefined
	match?: (item: Row) => string
	sectionHeader?: (actions: ReactNode) => ReactNode
	add?: DirectoryForm & { enabled: boolean }
	edit?: { enabled: boolean; form: (item: Row) => DirectoryForm }
	details?: (item: Row) => DirectoryPanel
	erase: { enabled: boolean; run: (item: Row) => Promise<unknown>; allowed?: (item: Row) => boolean; label?: string; description?: string }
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

export function Directory<I extends DescMessage, Page extends Message & { next: string; items: DirectoryRow[] }>({ method, input, include, ...props }: DirectoryTableProps<Page['items'][number]> & {
	method: DescMethodUnary<I, GenMessage<Page>>
	input: (after: string) => MessageInitShape<I>
	include?: (row: Page['items'][number]) => boolean
}): ReactNode {
	const { subscriptions, ...list } = useDirectoryPages(method, input)
	return <>{subscriptions}<DirectoryTable {...props} {...list} rows={include ? list.rows.filter(include) : list.rows} /></>
}

export function DirectoryTable<Row extends DirectoryRow>({
	label, singular, rows, pending, error, onRetry, onMore, selectable = true, filter = '', actionTarget, name, link, match, columns, card, cardShape = 'portrait', highlightedCard, onRowHover, sectionHeader, add, edit, details, erase, more,
}: DirectoryTableProps<Row> & {
	rows: readonly Row[]
	pending: boolean
	error?: unknown
	onRetry?: (() => void) | undefined
	onMore?: (() => void) | undefined
}): ReactNode {
	const selection = useTableSelection()
	const { show, dialogs } = useRecordDialog()
	const needle = filter.trim().toLowerCase()
	const visible = needle !== '' && match !== undefined ? rows.filter((item) => match(item).toLowerCase().includes(needle)) : rows
	const items = visible
		.map((data) => ({ id: data.id, alias: name(data).alias || name(data).name, data }))
	const checked = items.filter((item) => selection.selected.has(uuid(item.id)))
	const erasable = checked.filter(({ data }) => erase.allowed?.(data) ?? true)
	const showItem = (edit?.enabled ? edit.form : undefined) ?? details
	const eraseLabel = erase.label ?? 'Erase'
	const itemLabel = (row: Row) => {
		const identity = name(row)
		return identity.name || identity.alias || uuid(row.id)
	}
	const hasHighlightedCard = highlightedCard !== undefined && items.some(({ data }) => itemLabel(data) === highlightedCard)

	function eraseForm(targets: readonly Row[]): DirectoryForm {
		const remaining = new Map(targets.map((item) => [uuid(item.id), item]))
		const target = targets.length === 1 ? itemLabel(targets[0]!) : `${targets.length} ${label.toLowerCase()}`
		return { title: `${eraseLabel} ${target}`, confirm: eraseLabel, danger: true, fields: erase.description && <p>{erase.description}</p>, submit: async () => {
			const removed = new Set<string>()
			const errors: string[] = []
			for (const [id, item] of remaining) {
				try {
					await erase.run(item)
					removed.add(id)
					remaining.delete(id)
				} catch (failure) {
					errors.push(`${itemLabel(item)}: ${said(failure)}`)
				}
			}
			selection.setSelected((current) => new Set([...current].filter((id) => !removed.has(id))))
			if (errors.length > 0) throw new Error(errors.join('\n'))
		} }
	}

	function itemActions(row: Row): DirectoryAction[] {
		if (selectable) return []
		return [
			{ label: eraseLabel, danger: true, disabled: !erase.enabled || !(erase.allowed?.(row) ?? true), form: () => eraseForm([row]) },
			...(more ?? []).map((action) => ({ label: action.label, disabled: !action.enabled(row), form: () => action.form(row) })),
		]
	}

	function openItem(row: Row, actions = itemActions(row)) {
		show({ ...(showItem?.(row) ?? { title: itemLabel(row), body: null }), actions })
	}

	const sectionMenuItems = selectable ? [
		...(edit === undefined ? [] : [{ label: 'Edit', disabled: !edit.enabled || checked.length !== 1, run: () => show(edit.form(checked[0]!.data)) }]),
		...(more ?? []).map((action) => ({ label: action.label, disabled: checked.length !== 1 || !action.enabled(checked[0]!.data),
			run: () => show(action.form(checked[0]!.data)) })),
		{ label: eraseLabel, danger: true, disabled: !erase.enabled || erasable.length === 0, run: () => show(eraseForm(erasable.map(({ data }) => data))) },
	] : []
	const actions = <>
		{add !== undefined && <DirectoryAddButton label={add.title} disabled={!add.enabled} onClick={() => show(add)} />}
		{sectionMenuItems.length > 0 && <div className="console-topbar-menu">
			<ActionMenu label={`${singular} actions`} triggerClassName="console-topbar-more" items={sectionMenuItems} />
		</div>}
	</>
	const header = sectionHeader?.(actions)
	const empty = rows.length === 0 ? `No ${label.toLowerCase()}` : `No matching ${label.toLowerCase()}`

	return <>
		{sectionHeader === undefined && actionTarget !== null && createPortal(actions, actionTarget)}
		{card !== undefined ? <Section className="card-grid-section tenant-directory-cards" data-card-shape={cardShape} aria-label={label}>
			{header}
			<CardGrid label={label} count={items.length} busy={pending} onMore={onMore} fitColumns={cardColumns[cardShape]} status={onRetry !== undefined ? <>
				<span role="alert">{error instanceof Error ? error.message : 'The list could not be loaded.'}</span>
				<Button onClick={onRetry}>Retry</Button>
			</> : !pending && onMore === undefined && items.length === 0 ? empty : undefined}>
				{items.map(({ data }) => {
					const label = itemLabel(data)
					const { title = label, subtitle, leading, verified } = card(data)
					return <GridCard key={uuid(data.id)} title={title} subtitle={subtitle} leading={leading} verified={verified} label={label}
						dimmed={hasHighlightedCard && label !== highlightedCard} onOpen={() => openItem(data)} />
				})}
			</CardGrid>
		</Section> : <AliasTable label={label} tableLabel={`${singular} list`} header={header} items={items} selection={selectable ? selection : undefined} columns={[
			{ ...column.name, cell: ({ data }) => {
				const identity = name(data)
				const target = link?.(data)
				if (target !== undefined) return <AliasNameLink {...target} name={identity.name} alias={identity.alias ?? ''} />
				const text = <span className="directory-name-label"><span title={identity.name}>{identity.name}</span>
					{identity.alias && <small title={identity.alias}>{identity.alias}</small>}</span>
				const actions = itemActions(data)
				if (showItem === undefined && !actions.some((action) => !action.disabled)) return text
				return <DirectoryNameButton edit={!!edit?.enabled} onClick={() => openItem(data, actions)}>{text}</DirectoryNameButton>
			} },
			...columns.map(({ cell, onFilter, ...column }) => ({
				...column, cell: ({ data }: (typeof items)[number]) => cell(data),
				onFilter: onFilter && (({ data }: (typeof items)[number]) => onFilter(data)),
			})),
		]} empty={empty} pending={pending} error={error} onRetry={onRetry} onMore={onMore}
			onRowHover={onRowHover && ((row) => onRowHover(row?.data))} />}
		{dialogs}
	</>
}

export function DirectoryDate({ value }: { value: { seconds: bigint } | undefined }): ReactNode {
	const date = when(value)
	return date ? <time className="mono" dateTime={date}>{date}</time> : '—'
}

export function DirectoryValue({ value }: { value: string }): ReactNode {
	return <span className="directory-value" title={value || undefined}>{value || '—'}</span>
}
