/**
 * A PNG written here, of a colour and with transparency: a banner that has
 * some is kept with it, and a test that is to see that has to send one it
 * knows has some.
 *
 * @module
 */

import { deflateSync } from 'node:zlib'

const table = Array.from({ length: 256 }, (_, n) => {
	let c = n
	for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1
	return c >>> 0
})

function crc32(b: Buffer): number {
	let c = 0xffffffff
	for (const v of b) c = table[(c ^ v) & 0xff]! ^ (c >>> 8)
	return (c ^ 0xffffffff) >>> 0
}

function chunk(type: string, data: Buffer): Buffer {
	const head = Buffer.alloc(4)
	head.writeUInt32BE(data.length)
	const body = Buffer.concat([Buffer.from(type, 'ascii'), data])
	const tail = Buffer.alloc(4)
	tail.writeUInt32BE(crc32(body))
	return Buffer.concat([head, body, tail])
}

/**
 * png is an RGBA image `width` by `height` of the colour `rgb`, its left half
 * opaque and its right half wholly transparent.
 */
export function png(width: number, height: number, rgb: [number, number, number]): Buffer {
	const ihdr = Buffer.alloc(13)
	ihdr.writeUInt32BE(width, 0)
	ihdr.writeUInt32BE(height, 4)
	ihdr[8] = 8 // bits a sample
	ihdr[9] = 6 // RGBA
	const rows: Buffer[] = []
	for (let y = 0; y < height; y++) {
		const row = Buffer.alloc(1 + width * 4)
		for (let x = 0; x < width; x++) {
			row.set([...rgb, x < width / 2 ? 255 : 0], 1 + x * 4)
		}
		rows.push(row)
	}

	return Buffer.concat([
		Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
		chunk('IHDR', ihdr),
		chunk('IDAT', deflateSync(Buffer.concat(rows))),
		chunk('IEND', Buffer.alloc(0)),
	])
}
