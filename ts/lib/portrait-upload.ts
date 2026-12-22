import { MAX_BYTES, MAX_SVG_BYTES, SVG, smaller } from '#lib/portrait.js'

/**
 * pictureBlob is what is sent for the file `f` somebody picked as a picture,
 * a portrait or a banner alike: the file as it is where it is within what
 * `Portray` and `ChangeBanner` take on a side, so an image with transparency
 * keeps it, as roster keeps it. One that is larger is drawn smaller with
 * nothing under it, as a PNG; where that PNG weighs more than roster takes, it
 * is drawn again over white as a JPEG.
 *
 * A file this browser cannot draw is sent as it is, and roster's refusal says
 * what it is not.
 */
async function pictureBlob(f: File): Promise<Blob> {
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

		// High, because roster draws it once more before anybody sees it.
		g.fillStyle = '#fff'
		g.fillRect(0, 0, to.width, to.height)
		g.drawImage(image, 0, 0, to.width, to.height)
		const jpeg = await new Promise<Blob | null>((done) => canvas.toBlob(done, 'image/jpeg', 0.92))

		return jpeg ?? png ?? f
	} finally {
		image.close()
	}
}

/** isSVG is whether `f` is an SVG, by its type or, where it has none, its name. */
function isSVG(f: File): boolean {
	return f.type === SVG || (f.type === '' && /\.svg$/i.test(f.name))
}

/**
 * pictureBytes is [pictureBlob] of `file`, held to what roster takes. An SVG
 * is sent as it was picked: never drawn to a canvas, and held to
 * `MAX_SVG_BYTES` alone, as roster holds it.
 */
async function pictureBytes(file: File): Promise<Uint8Array> {
	if (isSVG(file)) {
		if (file.size > MAX_SVG_BYTES) throw new Error(`${file.name} is larger than 256 KiB`)
		return new Uint8Array(await file.arrayBuffer())
	}
	const blob = await pictureBlob(file)
	if (blob.size > MAX_BYTES) throw new Error(`${file.name} is larger than 2 MiB`)
	return new Uint8Array(await blob.arrayBuffer())
}

/** Prepare the selected file for Portray and enforce its size limit. */
export const portraitBytes = pictureBytes

/** Prepare the selected file for ChangeBanner and enforce its size limit. */
export const bannerBytes = pictureBytes
