import { useEffect, useRef, type ReactNode, type RefObject } from 'react'
import { Checkbox, Section, Skeleton, TableCell, TableRow, TableScrollArea } from '@lesomnus/nox'

/** A table surface for a console's viewport-filling content area. */
export function TableSection(props: {
	label: string
	header?: ReactNode
	noxScroll?: boolean
	children?: ReactNode
	onMore?: (() => void) | undefined
	viewportRef?: RefObject<HTMLDivElement | null>
}): ReactNode {
	const localViewport = useRef<HTMLDivElement>(null)
	const viewport = props.viewportRef ?? localViewport
	const sentinel = useRef<HTMLDivElement>(null)
	const more = props.onMore

	useEffect(() => {
		const end = sentinel.current
		if (end === null || more === undefined) return

		const observer = new IntersectionObserver(([entry]) => {
			if (!entry?.isIntersecting) return
			observer.disconnect()
			more()
		}, { root: viewport.current, rootMargin: '0px 0px 160px' })
		observer.observe(end)

		return () => observer.disconnect()
	}, [more, viewport])

	const content = <>
		{props.children}
		{more !== undefined && <div className="table-section-end" ref={sentinel} aria-hidden="true" />}
	</>
	return (
		<Section className={props.header ? 'table-section with-header' : 'table-section'} aria-label={props.label}>
			{props.header}
			{props.noxScroll ? <TableScrollArea className="table-section-area" viewportRef={viewport}
				viewportClassName="table-section-scroll" role="region" aria-label={`${props.label} list`}
				scrollbarLabel={`Scroll ${props.label}`} horizontalScrollbarLabel={`Scroll ${props.label} horizontally`}>
				{content}
			</TableScrollArea> : <div className="table-section-scroll" ref={viewport} tabIndex={0} role="region" aria-label={`${props.label} list`}>
				{content}
			</div>}
		</Section>
	)
}

/** Keep actual headers and column sizing while a page of rows is in flight. */
export function SkeletonRows({ columns, selectable = false, rows = 4, classes }: {
	columns: number
	selectable?: boolean
	rows?: number
	classes?: readonly (string | undefined)[] | undefined
}): ReactNode {
	return Array.from({ length: rows }, (_, i) => <TableRow key={i} aria-hidden="true" data-skeleton-row="">
		{selectable && <TableCell className="table-select-cell"><Checkbox disabled /></TableCell>}
		{Array.from({ length: columns }, (_, j) => <TableCell key={j} className={classes?.[j]}>
			<Skeleton width="65%" style={{ maxWidth: 168 }} />
		</TableCell>)}
	</TableRow>)
}
