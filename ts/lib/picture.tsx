/**
 * Somebody's picture as a page draws it, and the two things a person may do
 * about it: keep another image, or take it away.
 *
 * # Which picture, and how large
 *
 * A page says how large it draws one, and gets the smallest rendition that is
 * sharp at that size on a display of two device pixels to one -- or the
 * largest the row carries, when none is. The row carries every size from a
 * `Get` and one, the 64, from a list (`server/core/portrait.go`), so a screen
 * drawing from a list draws at 32: a 64 drawn at 64 is a picture stretched to
 * twice its size on most displays a person owns. And the size drawn is the
 * page's rather than the row's, so a write answering with every size does not
 * make the picture jump until the list is read again.
 *
 * The profile's URL when roster has no copy, which is a picture somebody chose
 * and roster does not fetch.
 *
 * # What is sent
 *
 * The file a person picked, as it is, when it is no larger than `Portray`
 * takes on a side (`MAX_SIDE`). `Portray` renders it -- the crop, the sizes,
 * the format -- so what is on the row is roster's whichever page wrote it.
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
import { useRef, useState } from 'react'

import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { HolderService } from '#gen/roster/payday/holder_svc_pb.js'
import { ErrorPopover } from '#lib/presentation.js'
import { portraitBytes } from '#lib/portrait-upload.js'

/**
 * pick is the smallest rendition sharp at `px` CSS pixels, at two device pixels
 * to one, or the largest the row carries. They are kept smallest first.
 */
export function pick(h: Holder, px: number): string | undefined {
	const vs = h.portrait?.renditions ?? []

	return (vs.find((v) => v.size >= 2 * px) ?? vs.at(-1))?.uri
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
	const src = pick(h, px) ?? (h.profile?.picture || undefined)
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
				{may && src !== undefined && (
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
					{src !== undefined && (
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
