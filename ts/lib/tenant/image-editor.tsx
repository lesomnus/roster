import { Button, Dialog } from '@lesomnus/nox'
import { CancelIcon, ConfirmIcon } from '@lesomnus/nox/icons/semantic'
import { useEffect, useRef, useState } from 'react'
import type { ImageCrop } from '#gen/payday/image_pb.js'
import { bannerBytes, portraitBytes } from '#lib/portrait-upload.js'
import { MAX_BYTES, SVG } from '#lib/portrait.js'
import { ErrorPopover } from '#lib/presentation.js'

export type ImageKind = 'photo' | 'banner'
export type Crop = Omit<ImageCrop, '$typeName' | '$unknown'>
export type Edit = { kind: ImageKind; source: File; stored?: boolean; crop?: Crop | undefined }
const initial: Crop = { left: 0, right: 0, top: 0, bottom: 0, rotation: 0 }

function frameOf(image: HTMLImageElement, photo: boolean, crop: Crop, vector: boolean) {
	const w = image.naturalWidth
	const h = image.naturalHeight
	const width = 1 - crop.left - crop.right
	const height = 1 - crop.top - crop.bottom
	const ratio = photo ? 1 : w * width / (h * height)
	const fullWidth = Math.min(1, ratio * h / w)
	const fullHeight = Math.min(1, w / (ratio * h))
	const zoom = Math.max(fullWidth / width, fullHeight / height)
	const maxZoom = vector ? 4 : Math.min(4, w * fullWidth, h * fullHeight)
	function resize(scale: number, dx = 0, dy = 0): Crop {
		const x = Math.min(1, fullWidth / scale)
		const y = Math.min(1, fullHeight / scale)
		const left = Math.min(1 - x, Math.max(0, crop.left + (width - x) / 2 - dx * width))
		const top = Math.min(1 - y, Math.max(0, crop.top + (height - y) / 2 - dy * height))
		return { left, top, right: Math.max(0, 1 - left - x), bottom: Math.max(0, 1 - top - y), rotation: crop.rotation }
	}
	// The server turns the source around the crop centre, inside a fixed frame.
	function move(dx: number, dy: number) {
		const a = crop.rotation * Math.PI / 180
		return resize(zoom, dx * Math.cos(a) + dy / ratio * Math.sin(a), dy * Math.cos(a) - dx * ratio * Math.sin(a))
	}
	return { width, height, ratio, zoom, maxZoom, resize, move }
}

function Adjustment({ label, unit, min, max, value, disabled, onChange }: {
	label: string; unit: string; min: number; max: number; value: number; disabled: boolean
	onChange: (value: number) => void
}) {
	// Allow incomplete input such as a minus sign while entering an angle.
	const [draft, setDraft] = useState<string>()
	const bounds = { min, max, step: 1, disabled }
	return <div className="editor-adjustment">
		<span>{label}</span>
		<input type="range" aria-label={label} {...bounds} value={value} onChange={e => {
			setDraft(undefined)
			onChange(e.currentTarget.valueAsNumber)
		}} />
		<label className="editor-number">
			<input type="number" aria-label={label} {...bounds} value={draft ?? value}
				onFocus={e => e.currentTarget.select()}
				onChange={e => {
					setDraft(e.currentTarget.value)
					if (e.currentTarget.value && e.currentTarget.validity.valid) onChange(e.currentTarget.valueAsNumber)
				}}
				onBlur={e => {
					const n = e.currentTarget.valueAsNumber
					if (Number.isFinite(n)) onChange(Math.max(min, Math.min(max, Math.round(n))))
					setDraft(undefined)
				}}
				onKeyDown={e => {
					if (e.key === 'Enter') e.currentTarget.blur()
				}} />
			<span aria-hidden="true">{unit}</span>
		</label>
	</div>
}

export function ImageEditor({ edit, app, close, save }: {
	edit: Edit
	app: boolean
	close: () => void
	save: (image: Uint8Array, crop: Crop) => Promise<void>
}) {
	const { source, kind } = edit
	const photo = kind === 'photo'
	const title = photo ? 'Edit profile photo' : 'Edit banner'
	const [image, setImage] = useState<HTMLImageElement>()
	const [crop, setCrop] = useState(edit.crop ?? initial)
	const [pending, setPending] = useState(false)
	const [error, setError] = useState<string | null>(null)
	const [button, setButton] = useState<HTMLButtonElement | null>(null)
	const vector = source.type === SVG || /\.svg$/i.test(source.name)
	const drag = useRef<{ id: number; x: number; y: number; frame: ReturnType<typeof frameOf> } | null>(null)

	useEffect(() => {
		const img = new Image()
		const url = URL.createObjectURL(source)
		let active = true
		img.src = url
		void img.decode().then(() => {
			if (!active) return
			if (!edit.crop && photo) setCrop(frameOf(img, true, initial, vector).resize(1))
			setImage(img)
		}).catch(() => {
			if (active) setError(source.size > MAX_BYTES ? 'The file is larger than 2 MiB and could not be decoded.' : 'This file is not an image.')
		})
		return () => {
			active = false
			URL.revokeObjectURL(url)
		}
	}, [source, photo, edit.crop, vector])

	const frame = image && frameOf(image, photo, crop, vector)
	async function submit() {
		if (!image || pending) return
		setPending(true)
		try {
			const prepare = photo ? portraitBytes : bannerBytes
			await save(edit.stored ? new Uint8Array() : await prepare(source), crop)
			close()
		} catch (e) {
			setError(e instanceof Error ? e.message : 'Could not save the image.')
			setPending(false)
		}
	}
	return <Dialog open frame={false} className="image-editor" aria-label={title} onClose={close} dismissible={!pending}>
		<div className="editor-layout">
			<div className="editor-stage">
				{frame && <div className="editor-frame" data-mask={photo ? app ? 'app' : 'person' : undefined}
					style={{ aspectRatio: frame.ratio, width: `min(100cqw, ${100 * frame.ratio}cqh)` }}>
					<div className="editor-preview" role="img" tabIndex={0} aria-label="Image preview. Drag or use arrow keys to reposition."
						onPointerDown={e => {
							if (pending || !e.isPrimary) return
							e.currentTarget.setPointerCapture(e.pointerId)
							drag.current = { id: e.pointerId, x: e.clientX, y: e.clientY, frame }
						}}
						onLostPointerCapture={() => { drag.current = null }}
						onPointerMove={e => {
							const start = drag.current
							if (!start || start.id !== e.pointerId) return
							const box = e.currentTarget.getBoundingClientRect()
							setCrop(start.frame.move((e.clientX - start.x) / box.width, (e.clientY - start.y) / box.height))
						}}
						onKeyDown={e => {
							const step = e.shiftKey ? 0.05 : 0.01
							const dx = e.key === 'ArrowLeft' ? -step : e.key === 'ArrowRight' ? step : 0
							const dy = e.key === 'ArrowUp' ? -step : e.key === 'ArrowDown' ? step : 0
							if (dx || dy) {
								e.preventDefault()
								if (!pending) setCrop(frame.move(dx, dy))
							}
						}}>
						<div style={{ position: 'absolute', inset: 0, transform: `rotate(${crop.rotation}deg)`, pointerEvents: 'none' }}>
							<img src={image.src} alt="" draggable={false} style={{
								position: 'absolute', maxWidth: 'none', width: 100 / frame.width + '%', height: 100 / frame.height + '%',
								left: -100 * crop.left / frame.width + '%', top: -100 * crop.top / frame.height + '%',
							}} />
						</div>
					</div>
				</div>}
			</div>
			<footer>
				<Button type="button" aria-label="Cancel" onClick={close} disabled={pending}>
					<CancelIcon aria-hidden="true" /><span>Cancel</span>
				</Button>
				<Adjustment label="Zoom" unit="%" min={100} max={Math.max(Math.floor((frame?.maxZoom ?? 4) * 100), Math.round((frame?.zoom ?? 1) * 100))} value={Math.round((frame?.zoom ?? 1) * 100)}
					disabled={!image || pending} onChange={percent => frame && setCrop(frame.resize(percent / 100))} />
				<Adjustment label="Rotate" unit="°" min={-180} max={180} value={crop.rotation > 180 ? crop.rotation - 360 : crop.rotation}
					disabled={!image || pending} onChange={rotation => setCrop({ ...crop, rotation })} />
				<Button type="button" disabled={!image || pending} onClick={() => image && setCrop(frameOf(image, photo, initial, vector).resize(1))}>Reset</Button>
				<Button type="button" ref={setButton} aria-label="Save" onClick={() => void submit()} loading={pending} disabled={!image || pending}>
					<ConfirmIcon aria-hidden="true" /><span>Save</span>
				</Button>
			</footer>
			<ErrorPopover anchor={button} message={error} onDismiss={() => setError(null)} />
		</div>
	</Dialog>
}
