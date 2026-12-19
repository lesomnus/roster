import { ScrollArea, Section, Skeleton } from '@lesomnus/nox'
import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode, type Ref, type RefObject } from 'react'

export function CardGrid({ label, count, busy = false, status, onMore, viewportRef, fitColumns, visibleRows = 1.75, children, ...scrollProps }: {
	label: string
	count: number
	busy?: boolean
	status?: ReactNode
	onMore?: (() => void) | undefined
	viewportRef?: RefObject<HTMLDivElement | null>
	visibleRows?: number
	scrollbarOffset?: number
	fitColumns?: { minimum: number; maximum?: number; preferredWidth: number }
	children: ReactNode
}): ReactNode {
	const frame = useRef<HTMLDivElement>(null)
	const localViewport = useRef<HTMLDivElement>(null)
	const viewport = viewportRef ?? localViewport
	const end = useRef<HTMLDivElement>(null)
	const minimumColumns = fitColumns?.minimum ?? 3
	const maximumColumns = fitColumns?.maximum ?? Infinity
	const preferredColumnWidth = fitColumns?.preferredWidth
	const [fittedColumns, setFittedColumns] = useState(minimumColumns)
	const columns = preferredColumnWidth === undefined ? minimumColumns : fittedColumns

	useLayoutEffect(() => {
		const element = frame.current
		if (preferredColumnWidth === undefined || element === null) return
		const fit = (width: number) => {
			const count = Math.round(width / preferredColumnWidth)
			setFittedColumns(Math.min(maximumColumns, Math.max(minimumColumns, count)))
		}
		fit(element.clientWidth)
		const observer = new ResizeObserver(([entry]) => {
			if (entry !== undefined) fit(entry.contentRect.width)
		})
		observer.observe(element)
		return () => observer.disconnect()
	}, [minimumColumns, maximumColumns, preferredColumnWidth])

	useEffect(() => {
		const sentinel = end.current
		if (sentinel === null || onMore === undefined) return
		const observer = new IntersectionObserver(([entry]) => {
			if (!entry?.isIntersecting) return
			observer.disconnect()
			onMore()
		}, { root: viewport.current, rootMargin: '0px 0px 160px' })
		observer.observe(sentinel)
		return () => observer.disconnect()
	}, [onMore, viewport])

	const occupied = count + Number(status != null)
	const empty = Math.max(Math.ceil(visibleRows), Math.ceil(occupied / columns)) * columns - occupied

	return <div ref={frame} className="card-grid-frame" style={{
		'--card-grid-columns': columns,
		'--card-grid-visible-rows': visibleRows,
		'--card-grid-visible-gaps': Math.ceil(visibleRows) - 1,
	} as CSSProperties}>
		<ScrollArea className="card-grid-scroll" viewportRef={viewport} viewportClassName="card-grid-viewport"
			contentClassName="card-grid-content"
			scrollbarLabel={`Scroll ${label.toLowerCase()}`} {...scrollProps}>
			<div className="card-grid" aria-busy={busy}>
				{children}
				{status != null && <div className="card-grid-empty card-grid-status">{status}</div>}
				{Array.from({ length: empty }, (_, index) => <div key={index} className="card-grid-empty" aria-hidden="true">
					{busy && count === 0 && status == null && <Skeleton variant="rect" />}
				</div>)}
			</div>
			{onMore !== undefined && <div className="card-grid-end" ref={end} aria-hidden="true" />}
		</ScrollArea>
		<div className="card-grid-edges" aria-hidden="true">
			{Array.from({ length: columns }, (_, index) => <span key={index} />)}
		</div>
	</div>
}

export function GridCard({ title, subtitle, label = title, leading, verified, dimmed, onOpen, ref }: {
	title: string
	subtitle?: string | undefined
	label?: string
	leading?: ReactNode
	verified?: string | undefined
	dimmed?: boolean
	onOpen: () => void
	ref?: Ref<HTMLButtonElement>
}): ReactNode {
	return <Section as="button" ref={ref ?? null} type="button" effect="none" className="card-grid-card" aria-haspopup="dialog"
		aria-label={verified ? `${label} ${verified}` : label} title={label} data-dimmed={dimmed || undefined} onClick={onOpen}>
		{leading != null && <span className="card-grid-leading" aria-hidden="true">{leading}</span>}
		<span className="card-grid-label">
			<strong>{title}</strong>
			{subtitle && <small title={subtitle}>{subtitle}</small>}
		</span>
		{verified && <svg className="card-grid-verified" width="16" height="16" viewBox="0 0 16 16"
			fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
			<title>{verified}</title><circle cx="8" cy="8" r="6" /><path d="m5.5 8 1.5 1.5 3.5-3.5" />
		</svg>}
	</Section>
}
