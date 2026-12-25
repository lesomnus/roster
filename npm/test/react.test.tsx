// @vitest-environment happy-dom
import { act, type ReactElement } from 'react'
import { createRoot, hydrateRoot, type Root } from 'react-dom/client'
import { renderToString } from 'react-dom/server'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import { identicon } from '../src/identicon.js'
import vectors from '../src/identicon.vectors.json' with { type: 'json' }
import { HolderAvatar, Identicon } from '../src/react/index.js'

const id = vectors[0]!.id

let root: Root
let at: HTMLElement

beforeEach(() => {
	Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true })
	// happy-dom fetches no image and says every one is done, which with no width
	// is one that failed. A browser says of one just asked for that it is not.
	vi.spyOn(HTMLImageElement.prototype, 'complete', 'get').mockReturnValue(false)
	at = document.createElement('div')
	root = createRoot(at)
})
afterEach(async () => {
	await act(async () => root.unmount())
	vi.restoreAllMocks()
})

const draw = async (v: ReactElement) => {
	await act(async () => root.render(v))

	return at.firstElementChild as HTMLElement
}
const photo = () => at.querySelector('img')
const pattern = () => at.querySelector('path')?.getAttribute('d')
const fails = () => act(async () => void photo()!.dispatchEvent(new Event('error')))

test('Identicon is the same path and fill as the text, in the size it is given', async () => {
	const svg = await draw(<Identicon id={id} size={24} className="mine" />)
	const want = identicon(id)

	expect(svg.getAttribute('viewBox')).toBe('0 0 28 28')
	expect(svg.getAttribute('width')).toBe('24')
	expect(svg.getAttribute('height')).toBe('24')
	expect(svg.getAttribute('class')).toBe('mine')
	expect(svg.getAttribute('aria-hidden')).toBe('true')
	expect(pattern()).toBe(want.path)
	expect(at.querySelector('path')!.getAttribute('fill')).toBe(want.fill)
})

test('Identicon of nobody is the neutral mark', async () => {
	await draw(<Identicon id={undefined} />)

	expect(at.querySelector('path')!.getAttribute('fill')).toBe('currentColor')
	expect(at.querySelector('path')!.getAttribute('fill-opacity')).toBe('0.35')
})

test('somebody with no photo is their pattern', async () => {
	await draw(<HolderAvatar id={id} />)

	expect(photo()).toBeNull()
	expect(pattern()).toBe(identicon(id).path)
})

test('somebody with a photo is the photo, which covers and says nothing itself', async () => {
	await draw(<HolderAvatar id={id} src="/a.webp" label="Erin" />)

	expect(photo()!.getAttribute('src')).toBe('/a.webp')
	expect(photo()!.getAttribute('alt')).toBe('')
	expect(photo()!.style.objectFit).toBe('cover')
	expect(pattern()).toBeUndefined()
})

test('a photo that does not load is their pattern', async () => {
	await draw(<HolderAvatar id={id} src="/a.webp" />)
	await fails()

	expect(photo()).toBeNull()
	expect(pattern()).toBe(identicon(id).path)

	// Drawn again with the same address, it is not asked for again.
	await draw(<HolderAvatar id={id} src="/a.webp" size={40} />)
	expect(photo()).toBeNull()
})

test('a new address is tried again, whatever became of the last', async () => {
	await draw(<HolderAvatar id={id} src="/a.webp" />)
	await fails()

	await draw(<HolderAvatar id={id} src="/b.webp" />)
	expect(photo()!.getAttribute('src')).toBe('/b.webp')

	// And the one that failed first, when it is said again.
	await draw(<HolderAvatar id={id} src="/a.webp" />)
	expect(photo()!.getAttribute('src')).toBe('/a.webp')
	await fails()
	expect(photo()).toBeNull()
})

// The page as a server wrote it, hydrated once the browser is done with the
// photo or is not. No DOM here loads an image, so what a browser would say of it
// is set on the element; the markup, the lost `error` and the hydration are real.
test.each([
	['failed is their pattern', { complete: true, naturalWidth: 0 }, false],
	['loaded is the photo', { complete: true, naturalWidth: 64 }, true],
	['is still being fetched is the photo', { complete: false, naturalWidth: 0 }, true],
])('in a page a server wrote, a photo that by the time React attaches %s', async (_, said, drawn) => {
	const page = <HolderAvatar id={id} src="/a.webp" />
	at.innerHTML = renderToString(page)
	const img = photo()!
	for (const [name, value] of Object.entries(said)) Object.defineProperty(img, name, { value })
	if (!drawn) img.dispatchEvent(new Event('error'))

	const hydrated = await act(async () => hydrateRoot(at, page))
	expect(photo()).toBe(drawn ? img : null)
	expect(pattern()).toBe(drawn ? undefined : identicon(id).path)

	await act(async () => hydrated.unmount())
})

test('a label names it, and none hides it', async () => {
	const named = await draw(<HolderAvatar id={id} label="Erin" />)
	expect(named.getAttribute('role')).toBe('img')
	expect(named.getAttribute('aria-label')).toBe('Erin')
	expect(named.hasAttribute('aria-hidden')).toBe(false)

	const hidden = await draw(<HolderAvatar id={id} />)
	expect(hidden.getAttribute('aria-hidden')).toBe('true')
	expect(hidden.hasAttribute('role')).toBe(false)
	expect(hidden.hasAttribute('aria-label')).toBe(false)
})

test('a person is clipped round, and an app is a rounded square', async () => {
	const person = await draw(<HolderAvatar id={id} src="/a.webp" />)
	expect(person.style.borderRadius).toBe('50%')
	expect(person.style.overflow).toBe('hidden')

	const app = await draw(<HolderAvatar id={id} src="/a.webp" shape="app" />)
	expect(app.style.borderRadius).toBe('22%')
	expect(app.style.overflow).toBe('hidden')
})

test('it is the size it is given, and with none the whole of what holds it', async () => {
	const sized = await draw(<HolderAvatar id={id} size={24} />)
	expect([sized.style.width, sized.style.height]).toEqual(['24px', '24px'])

	const whole = await draw(<HolderAvatar id={id} />)
	expect([whole.style.width, whole.style.height]).toEqual(['100%', '100%'])
})
