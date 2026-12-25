// `@lesomnus/roster/react`: somebody's picture, in React.
//
// Neither component asks anything of anybody -- no RPC, no router, no store, no
// context -- and there is no stylesheet to import: what they need is on the
// element. Where a photo is, is the app's to say.
import { type CSSProperties, type ReactElement, useEffect, useRef, useState } from 'react'

import { identicon, identiconBox } from '../identicon.js'

/**
 * The pattern of whoever roster's identifier `id` names, or the neutral mark
 * for whatever is not one. It is decoration: whoever draws it says the name.
 */
export function Identicon(props: {
	id: Uint8Array | string | null | undefined
	/** The side. With none, CSS says it. */
	size?: number | string
	className?: string
	style?: CSSProperties
}): ReactElement {
	const v = identicon(props.id)

	return (
		<svg
			viewBox={`0 0 ${identiconBox} ${identiconBox}`}
			width={props.size}
			height={props.size}
			className={props.className}
			style={props.style}
			aria-hidden="true"
		>
			<path d={v.path} fill={v.fill} fillOpacity={v.fillOpacity} />
		</svg>
	)
}

const whole: CSSProperties = { display: 'block', width: '100%', height: '100%' }

/**
 * Somebody's photo where the app has one, and their pattern where it has none
 * or the photo does not load.
 */
export function HolderAvatar(props: {
	id: Uint8Array | string | null | undefined
	/** The address of a photo, where the app has one. */
	src?: string
	/** A person is a circle, the default; an app is a rounded square. */
	shape?: 'person' | 'app'
	/** The side. With none it is the whole of what holds it. */
	size?: number | string
	/** Its accessible name. With none it is decoration, and hidden. */
	label?: string
	className?: string
	style?: CSSProperties
}): ReactElement {
	const side = props.size ?? '100%'
	const pattern = <Identicon id={props.id} style={whole} />

	return (
		<span
			{...(props.label ? { role: 'img', 'aria-label': props.label } : { 'aria-hidden': true })}
			className={props.className}
			style={{
				display: props.size === undefined ? 'block' : 'inline-block',
				verticalAlign: 'middle',
				flexShrink: 0,
				width: side,
				height: side,
				overflow: 'hidden',
				borderRadius: props.shape === 'app' ? '22%' : '50%',
				...props.style,
			}}
		>
			{/* By its address, so that a new one is tried whatever became of the last. */}
			{props.src ? <Photo key={props.src} src={props.src} instead={pattern} /> : pattern}
		</span>
	)
}

function Photo(props: { src: string; instead: ReactElement }): ReactElement {
	const [failed, setFailed] = useState(false)
	const at = useRef<HTMLImageElement>(null)

	// In a page a server wrote, the photo may have failed before React attached,
	// and `onError` hears nothing of it. So the element is looked at once: an
	// image that is done and has no width is one that did not load. What is read
	// of it is said here, since `DOM` is in no `lib` of this package.
	useEffect(() => {
		const img = at.current as { complete: boolean; naturalWidth: number } | null
		if (img?.complete && img.naturalWidth === 0) setFailed(true)
	}, [])

	if (failed) return props.instead

	return (
		<img
			ref={at}
			src={props.src}
			alt=""
			style={{ ...whole, objectFit: 'cover' }}
			onError={() => setFailed(true)}
		/>
	)
}
