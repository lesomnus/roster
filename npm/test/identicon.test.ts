import { runInNewContext } from 'node:vm'

import { describe, expect, test } from 'vitest'

import { fnv1a, identicon, identiconBox, identiconSvg } from '../src/identicon.js'
import vectors from '../src/identicon.vectors.json' with { type: 'json' }

const bytes = (id: string) => Uint8Array.from(id.replaceAll('-', '').match(/../g) ?? [], (v) => Number.parseInt(v, 16))

const rows = (bits: number) =>
	[0, 1, 2, 3, 4].map((y) =>
		[0, 1, 2, 3, 4].map((x) => ((bits >> (y * 3 + Math.min(x, 4 - x))) & 1 ? '#' : '.')).join(''),
	)

describe.each(vectors)('$id, $why', (v) => {
	test('is hashed as the file says', () => {
		expect(fnv1a(bytes(v.id))).toBe(v.hash)
	})

	test.each<[string, Uint8Array | string]>([
		['as bytes', bytes(v.id)],
		['as text', v.id.toLowerCase()],
		['as text in capitals', v.id.toUpperCase()],
		['as text with no dashes', v.id.replaceAll('-', '')],
		['as text in capitals with no dashes', v.id.replaceAll('-', '').toUpperCase()],
	])('draws what the file says, given %s', (_, id) => {
		const got = identicon(id)

		expect(got).toEqual({
			hue: v.hue,
			bits: v.bits,
			path: v.path,
			fill: `hsl(${v.hue} 52% 46%)`,
			fillOpacity: 1,
		})
		expect(rows(got.bits)).toEqual(v.rows)
	})
})

test('the file has an identifier whose cells are all off and one whose cells are all on, and both are drawn as the mark', () => {
	for (const low of [0, 0x7fff]) {
		const v = vectors.find((v) => (v.hash & 0x7fff) === low)
		expect(v?.bits).toBe(0x5295)
	}
})

test('bytes made in another frame are bytes', () => {
	const v = vectors[0]!
	const theirs = runInNewContext('Uint8Array.from(v)', { v: [...bytes(v.id)] }) as Uint8Array

	expect(theirs instanceof Uint8Array).toBe(false)
	expect(identicon(theirs).path).toBe(v.path)
})

const id = vectors[0]!.id

test.each<[string, unknown]>([
	['nothing', undefined],
	['null', null],
	['an empty string', ''],
	['an app\'s own number', 42],
	['an app\'s own number as text', '42'],
	['a name', 'erin'],
	['fifteen bytes', new Uint8Array(15)],
	['seventeen bytes', new Uint8Array(17)],
	['no bytes', new Uint8Array()],
	['sixteen numbers that are no bytes', Array.from({ length: 16 }, () => 0)],
	['eight sixteen-bit numbers, which are sixteen bytes', new Uint16Array(8)],
	['a digit short', id.slice(0, -1)],
	['a digit over', `${id}0`],
	['a digit that is none', `${id.slice(0, -1)}g`],
	['some of the dashes', id.replace('-', '')],
	['a line after it', `${id}\n`],
	['a URN', `urn:uuid:${id}`],
	['an object', {}],
])('%s is the neutral mark, the same for everybody', (_, v) => {
	const got = identicon(v as string)

	// The mark's own path, which the file has: the cells 0x5295 of an
	// identifier that has no pattern.
	const mark = vectors.find((v) => v.bits === 0x5295)!
	expect(got).toEqual({ hue: undefined, bits: 0x5295, path: mark.path, fill: 'currentColor', fillOpacity: 0.35 })
})

test('the text is the same path and fill, in a box of 28', () => {
	expect(identiconBox).toBe(28)
	for (const v of [vectors[0]!.id, undefined]) {
		const want = identicon(v)
		const got = identiconSvg(v)

		expect(got).toMatch(/^<svg [^>]*><path [^>]*\/><\/svg>$/)
		expect(got).toContain(' viewBox="0 0 28 28"')
		expect(got).toContain(' aria-hidden="true"')
		expect(got).toContain(` d="${want.path}"`)
		expect(got).toContain(` fill="${want.fill}"`)
		expect(got).toContain(` fill-opacity="${want.fillOpacity}"`)
	}
})

test('the text has the size it is given, and none leaves it to CSS', () => {
	expect(identiconSvg(id, 24)).toContain(' width="24" height="24"')
	expect(identiconSvg(id, '2em')).toContain(' width="2em" height="2em"')
	expect(identiconSvg(id)).not.toMatch(/ (width|height)=/)
	expect(identiconSvg(id, '1"><script>')).not.toContain('<script>')
})
