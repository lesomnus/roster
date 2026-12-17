import { useSyncExternalStore } from 'react'

/**
 * The address bar is where a page keeps which screen it is on.
 *
 * The tenant console uses a screen segment and, for holders, an alias.
 * The browser history carries both so a reload or a shared link opens the
 * same screen.
 */

const base = import.meta.env.BASE_URL.replace(/\/$/, '')

function segments(): string[] {
	const path = location.pathname.startsWith(base) ? location.pathname.slice(base.length) : location.pathname

	return path.split('/').filter((s) => s !== '')
}

const listeners = new Set<() => void>()

function notify(): void {
	for (const l of listeners) l()
}

let current = segments().join('/')

function read(): string {
	return current
}

function subscribe(l: () => void): () => void {
	listeners.add(l)
	if (listeners.size === 1) window.addEventListener('popstate', onPop)

	return () => {
		listeners.delete(l)
		if (listeners.size === 0) window.removeEventListener('popstate', onPop)
	}
}

function onPop(): void {
	publish()
}

function decode(path: string): string[] {
	return path === '' ? [] : path.split('/').map(decodeURIComponent)
}

function publish(): void {
	const path = segments().join('/')
	if (path === current) return
	current = path
	notify()
}

function href(to: readonly string[]): string {
	return base + '/' + to.map(segment).join('/')
}

/**
 * go changes the path. A push, so the back button undoes it; `replace` for
 * the moves that are not the person's own -- a redirect to the first screen,
 * a sign-out -- which should not be a step back either.
 */
export function go(to: readonly string[], replace = false): void {
	const path = href(to)
	if (path === location.pathname) return
	if (replace) history.replaceState(null, '', path)
	else history.pushState(null, '', path)
	publish()
}

// segment escapes what a path segment cannot carry and keeps `@`, which it
// can, so `/customers/@contoso` reads as the CLI writes it.
function segment(s: string): string {
	return encodeURIComponent(s).replace(/%40/g, '@')
}

/** useRoute is the path as segments, redrawn when it changes. */
export function useRoute(): string[] {
	const v = useSyncExternalStore(subscribe, read, read)
	return decode(v)
}
