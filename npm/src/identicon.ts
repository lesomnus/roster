// The picture of somebody with no photo: one pattern for one person in every
// app.
//
// **This is a specification and it does not change.** Two apps that draw it
// draw one face for one person, and a face drawn differently by a later version
// would be another person's to whoever knew it. A new look is a new function.
// The package's README says the same in words another language can repeat, and
// `identicon.vectors.json` is fixed identifiers with what each draws, computed
// apart from this file; the tests hold one to the other.
//
// # From what
//
// roster's identifier for somebody, `Holder.id`, which a token's `sub` is, and
// nothing else: sixteen bytes, or their text, thirty-two hex digits in any case
// with the four dashes of a UUID or without. Not a name, an alias or an address,
// which change; and not an app's own identifier for its row, or two apps would
// draw two faces.
//
// # The pattern
//
// `h` is FNV-1a over the sixteen bytes in thirty-two bits. All sixteen are
// folded because the identifier is ordered by time: its first bytes are the
// same for everybody made in one minute.
//
//   - **The cells** are the low fifteen bits of `h`: five rows of three
//     columns, mirrored to five. The cell at column `x` and row `y`, both from
//     0, is on where bit `y*3 + min(x, 4-x)` is. None on, or all on, is no
//     pattern, and is drawn as `0x5295`.
//   - **The hue** is the upper sixteen bits modulo 360.
//
// # Drawn
//
// In a box of 28 by 28, as one path on no ground, filled `hsl(<hue> 52% 46%)`:
// one lightness and one strength for every hue, read on a light surface and on
// a dark one. A cell is a square of 4 and the grid's corner is at (4, 4). A
// cell's corner is rounded, by 1, where both edges that meet at it are open --
// no cell on beside it on either side -- and square otherwise. The cells are
// walked in the order of rows and then of columns, and each clockwise from the
// middle of its top edge.
//
// # Nobody
//
// Whatever is not sixteen bytes -- nothing, an empty string, an app's own
// number for its row -- is the neutral mark, the same for everybody: the cells
// `0x5295`, no hue, `currentColor` at an opacity of 0.35. Nothing throws, so an
// app that hands its own identifier sees everybody alike, and learns.

/** What to draw for somebody: one path, in a box of [identiconBox]. */
export interface Identicon {
	/** 0 to 359. `undefined` is the neutral mark. */
	hue: number | undefined
	/** The fifteen cells: bit `y*3 + min(x, 4-x)` is column `x` of row `y`. */
	bits: number
	/** The `d` of the one path. */
	path: string
	/** `hsl(<hue> 52% 46%)`, or `currentColor` for the neutral mark. */
	fill: string
	/** 1, or 0.35 for the neutral mark. */
	fillOpacity: number
}

/** The side of the box the path is drawn in. */
export const identiconBox = 28

/** The cells of the neutral mark, and of an identifier that has no pattern. */
const mark = 0x5295

/** What somebody with roster's identifier `id` is drawn as. */
export function identicon(id: Uint8Array | string | null | undefined): Identicon {
	const bytes = sixteen(id)
	if (bytes === undefined) {
		return { hue: undefined, bits: mark, path: draw(mark), fill: 'currentColor', fillOpacity: 0.35 }
	}

	const h = fnv1a(bytes)
	const low = h & 0x7fff
	const bits = low === 0 || low === 0x7fff ? mark : low
	const hue = (h >>> 16) % 360

	return { hue, bits, path: draw(bits), fill: `hsl(${hue} 52% 46%)`, fillOpacity: 1 }
}

/**
 * The picture as a whole `<svg>` in text, for a page with no React. With no
 * `size` it has no width or height, and CSS says them.
 */
export function identiconSvg(id: Uint8Array | string | null | undefined, size?: number | string): string {
	const v = identicon(id)
	const side = size === undefined ? '' : ` width="${escape(size)}" height="${escape(size)}"`

	return (
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${identiconBox} ${identiconBox}"${side} aria-hidden="true">` +
		`<path d="${v.path}" fill="${v.fill}" fill-opacity="${v.fillOpacity}"/></svg>`
	)
}

/** FNV-1a over `bytes`, in thirty-two bits. Not exported by the package. */
export function fnv1a(bytes: Uint8Array): number {
	let h = 2166136261
	for (const b of bytes) h = Math.imul(h ^ b, 16777619)

	return h >>> 0
}

const text = /^[0-9a-f]{8}(-?)[0-9a-f]{4}\1[0-9a-f]{4}\1[0-9a-f]{4}\1[0-9a-f]{12}$/i

/** The sixteen bytes `id` is, or `undefined` for whatever is not sixteen. */
function sixteen(id: unknown): Uint8Array | undefined {
	if (typeof id === 'string') {
		if (!text.test(id)) return undefined
		const hex = id.replaceAll('-', '')

		return Uint8Array.from({ length: 16 }, (_, i) => Number.parseInt(hex.slice(2 * i, 2 * i + 2), 16))
	}

	// By its tag and not `instanceof`: bytes made in another frame are bytes.
	if (Object.prototype.toString.call(id) !== '[object Uint8Array]') return undefined
	const bytes = id as Uint8Array

	return bytes.length === 16 ? bytes : undefined
}

function draw(bits: number): string {
	const on = (x: number, y: number) =>
		x >= 0 && x < 5 && y >= 0 && y < 5 && ((bits >> (y * 3 + Math.min(x, 4 - x))) & 1) === 1

	let d = ''
	for (let y = 0; y < 5; y++) {
		for (let x = 0; x < 5; x++) {
			if (!on(x, y)) continue

			const above = on(x, y - 1)
			const right = on(x + 1, y)
			const below = on(x, y + 1)
			const left = on(x - 1, y)

			d += `M${6 + 4 * x} ${4 + 4 * y}`
			d += above || right ? 'h2v2' : 'h1q1 0 1 1v1'
			d += right || below ? 'v2h-2' : 'v1q0 1-1 1h-1'
			d += below || left ? 'h-2v-2' : 'h-1q-1 0-1-1v-1'
			d += left || above ? 'v-2h2z' : 'v-1q0-1 1-1h1z'
		}
	}

	return d
}

function escape(v: number | string): string {
	return String(v).replaceAll('&', '&amp;').replaceAll('"', '&quot;').replaceAll('<', '&lt;')
}
