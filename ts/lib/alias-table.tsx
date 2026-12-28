import { EditIcon } from '@lesomnus/nox/icons/semantic'
import { filterCell } from './filter-cell.js'
import { Button, Checkbox, LinkButton, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, useRangeSelection } from '@lesomnus/nox'
import { useLayoutEffect, useRef, useState, type ComponentProps, type CSSProperties } from 'react'

import { SkeletonRows, TableSection } from '#lib/table-section.js'
import { uuid } from '#lib/tenant/parts.js'

interface AliasRow {
	id: Uint8Array
	alias: string
}

export type RowLink = Pick<ComponentProps<'a'>, 'href' | 'onClick'>

export function DirectoryNameButton({ edit, children, ...props }: Pick<ComponentProps<typeof Button>, 'children' | 'onClick' | 'aria-label' | 'disabled'> & {
	edit: boolean
}) {
	return <Button type="button" rowAware className="directory-name-button" aria-haspopup="dialog" {...props}>
		{children}
		{edit ? <EditIcon /> : <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"
			strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M5 12h14m-6-6 6 6-6 6" /></svg>}
	</Button>
}

export function AliasNameLink({ name, alias, emptyName = '—', arrow = 'right', icon, leading, ...link }: RowLink & {
	name: string
	alias: string
	emptyName?: string
	arrow?: 'right' | 'up-right'
	icon?: React.ReactNode
	leading?: React.ReactNode
}): React.ReactNode {
	return <LinkButton {...link} variant="table" className="alias-name-link" icon={icon} leading={leading}
		detail={<small title={alias}>{alias}</small>} trailing={arrow === 'right' ? (
			<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.6"
				strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M5 12h14m-6-6 6 6-6 6" /></svg>
		) : undefined}>
		<span title={name || undefined} aria-hidden={name ? undefined : true}>{name || emptyName}</span>
	</LinkButton>
}

const selectWidth = 44
const emptySelection = new Set<string>()
const ignoreSelection = () => {}

export function useTableSelection() {
	const [selected, setSelected] = useState(() => new Set<string>())
	return { selected, setSelected }
}

export function AliasTable<Row extends AliasRow>(props: {
	label: string
	tableLabel: string
	noxScroll?: boolean
	header?: React.ReactNode
	inserted?: string | undefined
	prepend?: string | undefined
	items: readonly Row[]
	selection?: ReturnType<typeof useTableSelection> | undefined
	columns: readonly { field: string; header?: React.ReactNode; onFilter?: ((row: Row) => void) | undefined; width?: number; grow?: boolean; cell: (row: Row, link: RowLink) => React.ReactNode }[]
	link?: (row: Row) => RowLink
	empty: string
	pending: boolean
	error?: unknown
	onRetry?: (() => void) | undefined
	onMore?: (() => void) | undefined
	onRowHover?: ((row: Row | undefined) => void) | undefined
}): React.ReactNode {
	const { selection, onRowHover } = props
	const viewport = useRef<HTMLDivElement>(null)
	const insertedRow = useRef<HTMLTableRowElement>(null)
	useLayoutEffect(() => {
		const row = insertedRow.current
		if (row === null) return
		viewport.current?.scrollTo({ top: 0, behavior: 'instant' })
		if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
		// Move the entire body by one measured row. The clip follows the
		// header edge so the first frame is identical to the previous list.
		const body = row.parentElement
		if (props.prepend && body && row === body.firstElementChild) {
			const height = row.getBoundingClientRect().height
			const animation = body.animate([
				{ transform: `translateY(-${height}px)`, clipPath: `inset(${height}px 0 0)` },
				{ transform: 'translateY(0)', clipPath: 'inset(0)' },
			], { duration: 260, easing: 'ease-out' })
			return () => animation.cancel()
		}
		const animation = row.animate([
			{ transform: 'translateY(-100%)', opacity: 0 },
			{ transform: 'translateY(0)', opacity: 1 },
		], { duration: 240, easing: 'ease-out' })
		return () => animation.cancel()
	}, [props.inserted, props.prepend])

	const ids = props.items.map((row) => uuid(row.id))
	const range = useRangeSelection({
		items: ids, selected: selection?.selected ?? emptySelection,
		onSelectionChange: selection?.setSelected ?? ignoreSelection, disabled: selection === undefined,
	})
	const selectionWidth = selection === undefined ? 0 : selectWidth
	const widths = props.columns.map(({ width }) => width)
	const fixedWidth = widths.every((width) => width !== undefined)
		? widths.reduce((total, width) => total + width, selectionWidth)
		: undefined
	const fillsSection = props.columns.some(({ grow }) => grow)
	const fixedStyle: CSSProperties | undefined = fixedWidth === undefined ? undefined : {
		width: fillsSection ? '100%' : fixedWidth,
		minWidth: fillsSection ? fixedWidth : 0,
		tableLayout: 'fixed',
	}

	let status: React.ReactNode
	if (!props.pending && props.onRetry !== undefined) {
		status = <>
			<p className="error">{props.error instanceof Error ? props.error.message : 'The list could not be loaded.'}</p>
			<Button onClick={props.onRetry}>Retry</Button>
		</>
	} else if (!props.pending && ids.length === 0 && props.onMore === undefined) {
		status = <p className="none">{props.empty}</p>
	}

	return (
		<TableSection noxScroll={props.noxScroll ?? false} label={props.label} header={props.header} onMore={props.onMore} viewportRef={viewport}>
			<Table {...(selection !== undefined && range.getContainerProps())} aria-label={props.tableLabel} aria-busy={props.pending} style={fixedStyle}>
				<TableHeader>
					<TableRow>
						{selection !== undefined && <TableHead className="table-select-cell" style={{ width: selectWidth }}>
							<Checkbox aria-label={`Select all listed ${props.label}`} {...range.getSelectAllProps()} />
						</TableHead>}
						{props.columns.map(({ field, header, width, grow }) => (
							<TableHead key={field} style={grow ? undefined : { width }}>{header ?? field}</TableHead>
						))}
					</TableRow>
				</TableHeader>
				<TableBody>
					{props.items.map((row) => {
						const id = uuid(row.id)
						const link = props.link?.(row) ?? {}
						return (
							<TableRow key={id} selected={selection?.selected.has(id) ?? false} ref={id === (props.prepend ?? props.inserted) ? insertedRow : undefined}
								onPointerEnter={onRowHover && ((event) => { if (event.pointerType !== 'touch') onRowHover(row) })}
								onPointerLeave={onRowHover && ((event) => { if (event.pointerType !== 'touch') onRowHover(undefined) })}>
								{selection !== undefined && <TableCell className="table-select-cell">
									<Checkbox aria-label={`Select ${row.alias}`} {...range.getCheckboxProps(id)} />
								</TableCell>}
								{props.columns.map(({ field, cell, onFilter }) => <TableCell key={field}
									{...(onFilter && filterCell(() => onFilter(row)))}>{cell(row, link)}</TableCell>)}
							</TableRow>
						)
					})}
					{props.pending && <SkeletonRows columns={props.columns.length} selectable={selection !== undefined}
						rows={ids.length ? 1 : props.header ? 3 : 8} />}
					{status !== undefined && (
						<TableRow>
							<TableCell colSpan={props.columns.length + Number(selection !== undefined)}><div className="table-section-status">{status}</div></TableCell>
						</TableRow>
					)}
				</TableBody>
			</Table>
		</TableSection>
	)
}
