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

/**
 * bannerBlob is what is sent for the file `f` somebody picked as a banner: the
 * file as it is where it is within what `ChangeBanner` takes on a side, so an
 * image with transparency keeps it, as roster keeps it. One that is larger is
 * drawn smaller with nothing under it, as a PNG; where that PNG weighs more
 * than roster takes, it is drawn again over white as a JPEG, as a portrait is.
 *
 * A file this browser cannot draw is sent as it is, and roster's refusal says
 * what it is not.
 */
async function bannerBlob(f: File): Promise<Blob> {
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
		g.imageSmoothingQuality = 'high'
		g.drawImage(image, 0, 0, to.width, to.height)
		const png = await new Promise<Blob | null>((done) => canvas.toBlob(done, 'image/png'))
		if (png !== null && png.size <= MAX_BYTES) {
			return png
		}

		g.fillStyle = '#fff'
		g.fillRect(0, 0, to.width, to.height)
		g.drawImage(image, 0, 0, to.width, to.height)
		const jpeg = await new Promise<Blob | null>((done) => canvas.toBlob(done, 'image/jpeg', 0.92))

		return jpeg ?? png ?? f
	} finally {
		image.close()
	}
}

/** Prepare the selected file for ChangeBanner and enforce its size limit. */
export async function bannerBytes(file: File): Promise<Uint8Array> {
	const blob = await bannerBlob(file)
	if (blob.size > MAX_BYTES) throw new Error(`${file.name} is larger than 2 MiB`)
	return new Uint8Array(await blob.arrayBuffer())
}
