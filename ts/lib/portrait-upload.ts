import { MAX_BYTES, smaller } from '#lib/portrait.js'

/**
 * portraitBlob is what is sent for the file `f` somebody picked: the file, or a
 * drawing of it no larger than roster takes.
 *
 * A file this browser cannot draw is sent as it is, and roster's refusal says
 * what it is not.
 */
async function portraitBlob(f: File): Promise<Blob> {
	let image: ImageBitmap
	try {
		image = await createImageBitmap(f, { imageOrientation: 'from-image' })
	} catch {
		return f
	}

	try {
		const to = smaller(image.width, image.height)
		if (to === undefined) {
			return f
		}

		const canvas = document.createElement('canvas')
		canvas.width = to.width
		canvas.height = to.height
		const g = canvas.getContext('2d')
		if (g === null) {
			return f
		}
		// White under it, because JPEG has no transparency, as roster puts it
		// under what it renders.
		g.fillStyle = '#fff'
		g.fillRect(0, 0, to.width, to.height)
		g.imageSmoothingQuality = 'high'
		g.drawImage(image, 0, 0, to.width, to.height)

		// High, because roster draws it once more before anybody sees it.
		const drawn = await new Promise<Blob | null>((done) => canvas.toBlob(done, 'image/jpeg', 0.92))

		return drawn ?? f
	} finally {
		image.close()
	}
}

/** Prepare the selected file for Portray and enforce its size limit. */
export async function portraitBytes(file: File): Promise<Uint8Array> {
	const blob = await portraitBlob(file)
	if (blob.size > MAX_BYTES) throw new Error(`${file.name} is larger than 2 MiB`)
	return new Uint8Array(await blob.arrayBuffer())
}
