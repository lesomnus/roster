import { useEffect, useRef, type ReactNode, type RefObject } from 'react'
import { Section } from '@lesomnus/nox'

/** A table surface for a console's viewport-filling content area. */
export function TableSection(props: {
	label: string
	header?: ReactNode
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

	return (
		<Section className={props.header ? 'table-section with-header' : 'table-section'} aria-label={props.label}>
			{props.header}
			<div className="table-section-scroll" ref={viewport} tabIndex={0} role="region" aria-label={`${props.label} list`}>
				{props.children}
				{more !== undefined && <div className="table-section-end" ref={sentinel} aria-hidden="true" />}
			</div>
		</Section>
	)
}
