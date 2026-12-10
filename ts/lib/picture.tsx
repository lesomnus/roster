/**
 * Somebody's picture as a page draws it, and the two things a person may do
 * about it: keep another image, or take it away.
 *
 * # Which picture, and how large
 *
 * roster keeps a picture at two sizes, 128 and 512 pixels a side, as two
 * files its row refers to by digest (`portraitSmall`, `portraitLarge`); the
 * row carries no image. A page drawing somebody at 64 CSS pixels or less draws
 * the 128, which is sharp there at two device pixels to one, and anything
 * larger draws the 512.
 *
 * Where the bytes come from is the page's to say, once, at its root
 * ([PicturesFrom]):
 *
 * - the admin console and the user console, served by roster, ask the route
 *   on their own listener,
 *   `/portraits/{holder}/{size}?v={digest}`, as an `<img src>`: the browser
 *   sends the session's cookie, roster answers it as `HolderService/Portrait`
 *   through that listener's chain, and a file at its digest is kept for good,
 *   so a list of a hundred people is fetched once;
 * - a page with no listener of roster's behind it -- the sandbox, whose
 *   server is in the page, and the account page, served by a front door --
 *   calls `HolderService/Portrait` and draws what it answers from a `blob:`
 *   URL, kept for the page's life by the digest it is of.
 *
 * Either way it is a method of its own, asked of the policy by its own name:
 * a caller who may not call it is drawn the placeholder, and nothing is asked.
 *
 * The profile's URL when roster has no copy, which is a picture somebody chose
 * and roster does not fetch.
 *
 * # What is sent
 *
 * The file a person picked, as it is, when it is no larger than `Portray`
 * takes on a side (`MAX_SIDE`). `Portray` renders it -- the crop, the sizes,
 * the format -- so what is kept is roster's whichever page wrote it.
 *
 * One that is larger, which a phone's photograph and a screenshot of a dense
 * display are, is drawn to a canvas first, as large as roster takes on its
 * longer side and in the same proportions, and the drawing is sent: roster
 * refuses it otherwise, from its header, because what one image costs to
 * render is what its sides say (`server/portrait/portrait.go`, `MaxSide`). It
 * is drawn the way up the person sees it, its orientation tag honoured, over
 * white and as JPEG, as roster renders it. Either is weighed before it is sent,
 * so a drawing still over `MAX_BYTES` is refused here as a file is.
 *
 * @module
 */
import { useCall } from '@lesomnus/payday/react'
import { createContext, useContext, useEffect, useRef, useState } from 'react'

import type { Asset } from '#gen/payday/asset_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { HolderService, PortraitSize } from '#gen/roster/payday/holder_svc_pb.js'
import { ErrorPopover } from '#lib/presentation.js'
import { portraitBytes } from '#lib/portrait-upload.js'

/** The method a picture is read by, which a caller holds or does not. */
export const PORTRAIT = '/roster.HolderService/Portrait'

/**
 * Pictures is where a page reads pictures from: the route on the listener at
 * `route` (an origin, or `''` for the page's own), or the call.
 */
export type Pictures = { route: string } | { call: true }

/** PicturesFrom says it, at a page's root; the call unless said. */
export const PicturesFrom = createContext<Pictures>({ call: true })

/** sizeOf is which of the two is drawn at `px` CSS pixels. */
export function sizeOf(px: number): 'small' | 'large' {
	return px <= 64 ? 'small' : 'large'
}

/** digestOf is the file an asset refers to, if any. */
function digestOf(a: Asset | undefined): string | undefined {
	return a?.body.case === 'ref' && a.body.value.digest !== '' ? a.body.value.digest : undefined
}

/** hex is an identifier as roster writes one in text. */
function hex(v: Uint8Array): string {
	const h = [...v].map((b) => b.toString(16).padStart(2, '0')).join('')

	return `${h.slice(0, 8)}-${h.slice(8, 12)}-${h.slice(12, 16)}-${h.slice(16, 20)}-${h.slice(20)}`
}

/**
 * fetched is each file read by the call, as a `blob:` URL, by its digest: a
 * file at a digest never changes, so it is read once a page, and kept for the
 * page's life -- a person's picture is tens of kilobytes, and a page that is
 * that is neither the admin console nor the user console draws few of them.
 */
const fetched = new Map<string, Promise<string>>()

/**
 * usePortrait is the address of `h`'s picture drawn at `px` CSS pixels, or
 * undefined where there is none to draw -- none kept, or a caller who may not
 * see one.
 */
export function usePortrait(h: Holder | undefined, px: number, may: (method: string) => boolean): string | undefined {
	const from = useContext(PicturesFrom)
	const portrait = useCall(HolderService.method.portrait)
	const size = sizeOf(px)
	const digest = may(PORTRAIT) ? digestOf(size === 'small' ? h?.portraitSmall : h?.portraitLarge) : undefined
	const id = h?.id
	const [read, setRead] = useState<{ digest: string; url: string } | undefined>(undefined)

	const call = 'call' in from
	useEffect(() => {
		if (!call || digest === undefined || id === undefined) return
		let live = true
		let at = fetched.get(digest)
		if (at === undefined) {
			at = portrait
				.call({
					ref: { key: { case: 'id', value: id } },
					size: size === 'small' ? PortraitSize.SMALL : PortraitSize.LARGE,
				})
				.then((v) => URL.createObjectURL(new Blob([new Uint8Array(v.image)], { type: v.mediaType })))
			// A refusal is not kept: the next draw asks again.
			at.catch(() => fetched.delete(digest))
			fetched.set(digest, at)
		}
		at.then((url) => live && setRead({ digest, url })).catch(() => undefined)

		return () => {
			live = false
		}
		// Not `portrait`, which is a new object each render: what is asked is
		// decided by the rest.
	}, [call, digest, id, size])

	if (digest === undefined || id === undefined) return undefined
	if ('route' in from) {
		return `${from.route}/portraits/${hex(id)}/${size}?v=${encodeURIComponent(digest)}`
	}

	return read?.digest === digest ? read.url : undefined
}

/** Picture draws somebody's picture `px` CSS pixels square; 64 unless said. */
export function Picture(props: {
	holder: Holder
	may: (method: string) => boolean
	px?: number
	circle?: boolean
	Button?: React.ComponentType<React.ButtonHTMLAttributes<HTMLButtonElement>>
}): React.ReactNode {
	const Button = props.Button ?? 'button'
	const file = useRef<HTMLInputElement>(null)
	const portray = useCall(HolderService.method.portray)
	const [bad, setBad] = useState<string | null>(null)
	const [anchor, setAnchor] = useState<HTMLDivElement | null>(null)
	const h = props.holder
	const px = props.px ?? 64
	const kept = usePortrait(h, px, props.may)
	const src = kept ?? (h.profile?.picture || undefined)
	// Whether there is one to take away, which is so whether or not this
	// caller may see it.
	const has = src !== undefined || digestOf(h.portraitSmall) !== undefined
	const may = props.may('/roster.HolderService/Portray')

	const keep = (image: Uint8Array): void => {
		setBad(null)
		void portray
			.call({ ref: { key: { case: 'id', value: h.id } }, dateUpdated: h.dateUpdated, image })
			.catch((e: unknown) => setBad(e instanceof Error ? e.message : 'no'))
	}

	const choose = () => file.current?.click()
	const image = src === undefined ? null : <img src={src} alt="" width={px} height={px} />
	const upload = (
		<input
			ref={file}
			hidden={props.Button !== undefined || props.circle}
			type="file"
			accept="image/jpeg,image/png,image/gif,image/webp"
			disabled={portray.state === 'pending'}
			onChange={(e) => {
				const f = e.currentTarget.files?.[0]
				e.currentTarget.value = ''
				if (f === undefined) return
				setBad(null)
				void portraitBytes(f)
					.then(keep)
					.catch((e: unknown) => setBad(e instanceof Error ? e.message : 'no'))
			}}
		/>
	)
	const error = <ErrorPopover anchor={anchor} message={bad} onDismiss={() => setBad(null)} />

	if (props.circle) {
		const size = { width: px, height: px }
		return (
			<div className="profile-picture" ref={setAnchor}>
				{may ? (
					<Button className="profile-picture-circle" style={size} type="button"
						aria-label="Change profile photo" disabled={portray.state === 'pending'} onClick={choose}>
						{image}
					</Button>
				) : <span className="profile-picture-circle" style={size}>{image}</span>}
				{may && upload}
				{may && has && (
					<Button className="profile-picture-remove" type="button" aria-label="Remove profile photo"
						disabled={portray.state === 'pending'} onClick={() => keep(new Uint8Array())}>
						<svg width="9" height="9" viewBox="0 0 12 12" stroke="currentColor" strokeWidth="1.5" aria-hidden="true">
							<path d="m3 3 6 6m0-6L3 9" />
						</svg>
					</Button>
				)}
				{error}
			</div>
		)
	}

	return (
		<div className="picture" ref={setAnchor}>
			{image ?? <span className="none">no picture</span>}
			{may && (
				<span className="actions">
					<label>
						{props.Button === undefined ? 'another' : <Button type="button" onClick={(e) => {
							e.preventDefault()
							choose()
						}}>another</Button>}
						{upload}
					</label>
					{has && (
						<Button disabled={portray.state === 'pending'} onClick={() => keep(new Uint8Array())}>
							take it away
						</Button>
					)}
				</span>
			)}
			{error}
		</div>
	)
}
