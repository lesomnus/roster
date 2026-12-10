import { Button, Checkbox, LinkButton, Table, TableBody, TableCell, TableHead, TableHeader, TableRow, useRangeSelection } from '@lesomnus/nox'
import { useLayoutEffect, useRef, useState, type ComponentProps, type CSSProperties } from 'react'

import { TableSection } from '#lib/table-section.js'
import { uuid } from '#lib/tenant/parts.js'

interface AliasRow {
	id: Uint8Array
	alias: string
}

export type RowLink = Pick<ComponentProps<'a'>, 'href' | 'onClick'>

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

function widthWithGap(width: number | undefined): string | undefined {
	return width === undefined ? undefined : `calc(${width}px + var(--alias-table-column-gap, 0px))`
}

export function useTableSelection() {
	const [selected, setSelected] = useState(() => new Set<string>())
	return { selected, setSelected }
}

export function AliasTable<Row extends AliasRow>(props: {
	label: string
	tableLabel: string
	tableClassName?: string
	header?: React.ReactNode
	inserted?: string | undefined
	items: readonly Row[]
	selection: ReturnType<typeof useTableSelection>
	columns: readonly { field: string; width?: number; grow?: boolean; cell: (row: Row, link: RowLink) => React.ReactNode }[]
	link?: (row: Row) => RowLink
	empty: string
	pending: boolean
	error?: unknown
	onRetry?: (() => void) | undefined
	onMore?: (() => void) | undefined
}): React.ReactNode {
	const { selected, setSelected } = props.selection
	const viewport = useRef<HTMLDivElement>(null)
	const insertedRow = useRef<HTMLTableRowElement>(null)
	useLayoutEffect(() => {
		const row = insertedRow.current
		if (row === null) return
		viewport.current?.scrollTo({ top: 0, behavior: 'instant' })
		if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
		const animation = row.animate([
			{ transform: 'translateY(-100%)', opacity: 0 },
			{ transform: 'translateY(0)', opacity: 1 },
		], { duration: 240, easing: 'ease-out' })
		return () => animation.cancel()
	}, [props.inserted])

	const ids = props.items.map((row) => uuid(row.id))
	const range = useRangeSelection({ items: ids, selected, onSelectionChange: setSelected })
	const widths = props.columns.map(({ width }) => width)
	const fixedWidth = widths.every((width) => width !== undefined)
		? widths.reduce((total, width) => total + width, selectWidth)
		: undefined
	const tableWidth = fixedWidth === undefined ? undefined : `calc(${fixedWidth}px + ${widths.length} * var(--alias-table-column-gap, 0px))`
	const fillsSection = props.columns.some(({ grow }) => grow)
	const fixedStyle: CSSProperties | undefined = tableWidth === undefined ? undefined : {
		width: fillsSection ? '100%' : tableWidth,
		minWidth: fillsSection ? tableWidth : 0,
		tableLayout: 'fixed',
	}

	let status: React.ReactNode
	if (props.pending) {
		status = <p className="note" role="status">{ids.length ? 'Loading more…' : 'Loading…'}</p>
	} else if (props.onRetry !== undefined) {
		status = <>
			<p className="error">{props.error instanceof Error ? props.error.message : 'The list could not be loaded.'}</p>
			<Button onClick={props.onRetry}>Retry</Button>
		</>
	} else if (ids.length === 0 && props.onMore === undefined) {
		status = <p className="none">{props.empty}</p>
	}

	return (
		<TableSection label={props.label} header={props.header} onMore={props.onMore} viewportRef={viewport}>
			<Table {...range.getContainerProps()} aria-label={props.tableLabel} className={props.tableClassName} style={fixedStyle}>
				<TableHeader>
					<TableRow>
						<TableHead className="table-select-cell" style={{ width: widthWithGap(selectWidth) }}>
							<Checkbox aria-label={`Select all listed ${props.label}`} {...range.getSelectAllProps()} />
						</TableHead>
						{props.columns.map(({ field, width, grow }, index) => (
							<TableHead key={field} style={grow ? undefined : { width: index === widths.length - 1 ? width : widthWithGap(width) }}>{field}</TableHead>
						))}
					</TableRow>
				</TableHeader>
				<TableBody>
					{props.items.map((row) => {
						const id = uuid(row.id)
						const link = props.link?.(row) ?? {}
						return (
							<TableRow key={id} selected={selected.has(id)} ref={id === props.inserted ? insertedRow : undefined}>
								<TableCell className="table-select-cell">
								<Checkbox aria-label={`Select ${row.alias}`} {...range.getCheckboxProps(id)} />
								</TableCell>
								{props.columns.map(({ field, cell }) => <TableCell key={field}>{cell(row, link)}</TableCell>)}
							</TableRow>
						)
					})}
					{status !== undefined && (
						<TableRow>
							<TableCell colSpan={1 + props.columns.length}><div className="table-section-status">{status}</div></TableCell>
						</TableRow>
					)}
				</TableBody>
			</Table>
		</TableSection>
	)
}
