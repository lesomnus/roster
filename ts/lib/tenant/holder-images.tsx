import { ProfileImage } from '#lib/profile-image.js'
import { Button, Card, Dialog } from '@lesomnus/nox'
import { useCall } from '@lesomnus/payday/react'
import { useRef, useState, type ReactNode } from 'react'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { HolderPicture, HolderService } from '#gen/roster/payday/holder_svc_pb.js'
import { digestOf, isAppHolder, useBanner, usePictureSource } from '#lib/picture.js'
import { PICTURE_TYPES } from '#lib/portrait.js'
import { ErrorPopover } from '#lib/presentation.js'
import { ImageEditor, type Crop, type Edit, type ImageKind } from './image-editor.js'
import { ref, type May } from './parts.js'

const title = { photo: 'Profile photo', banner: 'Banner' }

export function HolderImages({ holder, may, children, displayPicture }: {
	holder: Holder; may: May; children: ReactNode; displayPicture?: string | undefined
}) {
	const app = isAppHolder(holder)
	const file = useRef<HTMLInputElement>(null)
	const uploadKind = useRef<ImageKind>('photo')
	const [open, setOpen] = useState(false)
	const [edit, setEdit] = useState<Edit | null>(null)
	const [failure, setFailure] = useState<{ anchor: HTMLElement; message: string } | null>(null)
	const small = usePictureSource(holder, 48, may)
	const large = usePictureSource(holder, 512, open ? may : () => false)
	const banner = useBanner(holder, may)
	const portrait = useCall(HolderService.method.portray)
	const cover = useCall(HolderService.method.changeBanner)
	const original = useCall(HolderService.method.original)
	const busy = original.state === 'pending' || portrait.state === 'pending' || cover.state === 'pending'
	const writable = { photo: may('/roster.HolderService/Portray'), banner: may('/roster.HolderService/ChangeBanner') }
	const canManage = writable.photo || writable.banner
	async function save(kind: ImageKind, image: Uint8Array, crop?: Crop) {
		const mutation = kind === 'photo' ? portrait : cover
		await mutation.call({ ref: ref(holder.id), dateUpdated: holder.dateUpdated, image, crop })
	}
	async function begin(kind: ImageKind, src: string | undefined) {
		const saved = kind === 'photo' ? holder.portrait : holder.banner
		if (saved?.original) {
			const picture = kind === 'photo' ? HolderPicture.PORTRAIT : HolderPicture.BANNER
			const result = await original.call({ ref: ref(holder.id), picture })
			if (result.digest !== digestOf(saved.original.file)) throw new Error('The image changed. Reload and try again.')
			const source = new File([new Uint8Array(result.image)], kind, { type: result.mediaType })
			setEdit({ kind, source, stored: true, crop: saved.crop })
		} else if (src) {
			// External profiles and legacy variants have no original to recrop.
			const response = await fetch(src)
			if (!response.ok) throw new Error('Cannot edit this image. Upload a local copy.')
			const blob = await response.blob()
			setEdit({ kind, source: new File([blob], kind, { type: blob.type }) })
		}
	}
	function controls(kind: ImageKind) {
		const src = kind === 'photo' ? large : banner
		const saved = kind === 'photo' ? holder.portrait : holder.banner
		const has = !!(src || saved?.variants.length || saved?.original)
		const editable = saved?.original ? may('/roster.HolderService/Original') : !!src
		const label = title[kind].toLowerCase()
		return <section aria-label={title[kind]} className="image-choice">
			<div className={kind === 'photo' ? 'image-choice-photo' : 'image-choice-banner'} data-app={app || undefined}>
				{kind === 'photo' ? <ProfileImage id={holder.id} src={src} size={72} /> : src && <img src={src} alt="" />}
			</div>
			<div className="image-options">
				<strong>{title[kind]}</strong>
				{writable[kind] && <div className="image-buttons">
					<Button type="button" aria-label={`Upload ${label}`} disabled={busy}
						onClick={() => { uploadKind.current = kind; file.current?.click() }}>Upload</Button>
					<Button type="button" disabled={!editable || busy} aria-label={`Edit ${label}`} onClick={e => {
						const anchor = e.currentTarget
						void begin(kind, src).catch(error => setFailure({ anchor, message: error.message }))
					}}>Edit</Button>
					{has && <Button type="button" disabled={busy} aria-label={`Erase ${label}`} onClick={e => {
						const anchor = e.currentTarget
						void save(kind, new Uint8Array()).catch(error => setFailure({ anchor, message: error.message }))
					}}>Erase</Button>}
				</div>}
			</div>
		</section>
	}
	const photo = <ProfileImage id={holder.id} src={displayPicture ?? small} fallback={small} size={48} />
	return <>
		{(banner || writable.banner) && <div className="banner" data-drawn={app ? 'whole' : 'filled'}>
			{banner && <img src={banner} alt="" />}
		</div>}
		<header className="holder-profile-header">
			<div className="profile-picture" data-app={app || undefined}>
				{canManage ? <Button type="button" className="profile-picture-circle" aria-haspopup="dialog"
					aria-label="Manage profile images" onClick={() => setOpen(true)}>{photo}</Button>
					: <span className="profile-picture-circle">{photo}</span>}
			</div>
			{children}
		</header>
		<Dialog open={open} frame={false} aria-label="Profile images" dismissible={!busy}
			onClose={() => setOpen(false)} onClosed={() => setFailure(null)}>
			<Card title="Profile images" closeLabel="Close" closeDisabled={busy} close={() => setOpen(false)}>
				<input ref={file} hidden type="file" accept={PICTURE_TYPES} onChange={e => {
					const source = e.currentTarget.files?.[0]
					e.currentTarget.value = ''
					if (source) setEdit({ kind: uploadKind.current, source })
				}} />
				<div className="image-choices">{controls('photo')}{controls('banner')}</div>
				<ErrorPopover anchor={failure?.anchor ?? null} message={failure?.message ?? null} onDismiss={() => setFailure(null)} />
			</Card>
		</Dialog>
		{edit && <ImageEditor edit={edit} app={app} close={() => setEdit(null)}
			save={(image, crop) => save(edit.kind, image, crop)} />}
	</>
}
