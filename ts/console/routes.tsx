import { pageTransitionTypes, supportsPageTransition } from '@lesomnus/nox'
import { createRootRoute, createRoute, createRouter, linkOptions, redirect, RouterProvider, useMatches, type ParsedLocation } from '@tanstack/react-router'
import { createContext, useContext, type ReactNode } from 'react'

import type { RowLink } from '#lib/alias-table.js'

// The tenant deployment has no tenant selector. It uses the same resource paths
// at the root and never reads a tenant identifier from the URL.
import { tenantConsole, selectSandboxTenant } from './runtime.js'

const paths = {
	holders: 'holder/{-$item}',
	apps: 'app',
	sites: 'site/{-$item}',
	teams: 'team/{-$item}',
	groups: 'group/{-$item}',
	roles: 'role/{-$item}',
	trail: 'trail',
	access: 'access',
} as const

export type TenantScreen = 'tenant' | keyof typeof paths
const controlPaths = { operators: 'operator/{-$item}', operatorRoles: 'role/{-$item}', operatorTrail: 'trail' } as const
export type ControlScreen = keyof typeof controlPaths
export type Screen = TenantScreen | 'tenants' | 'you' | ControlScreen
export function isControl(screen: Screen): screen is ControlScreen {
	return screen in controlPaths
}

type ConsoleSearch = { q?: string | undefined; actor?: string | undefined; object?: string | undefined; site?: string | undefined }

const content = createContext<ReactNode>(null)
const base = import.meta.env.BASE_URL.replace(/\/$/, '')

function ConsoleRoute(): ReactNode {
	return useContext(content)
}

const root = createRootRoute({
	component: ConsoleRoute,
	notFoundComponent: ConsoleRoute,
	validateSearch: (search: Record<string, unknown>): ConsoleSearch => ({
		q: typeof search['q'] === 'string' ? search['q'] : undefined,
		actor: typeof search['actor'] === 'string' ? search['actor'] : undefined,
		site: typeof search['site'] === 'string' ? search['site'] : undefined,
		object: typeof search['object'] === 'string' ? search['object'] : undefined,
	}),
	beforeLoad: ({ location }) => {
		const url = new URL(location.publicHref, window.location.origin)
		if (!url.pathname.startsWith(`${base}/`)) return
		const path = url.pathname.slice(base.length)
		if (tenantConsole) {
			const [resource, ...suffix] = path.slice(1).split('/')
			const section = /^(hosts?|connections?|mail-?domains?)$/i.exec(resource ?? '')
			if (section) {
				const name = section[0].toLowerCase()
				const anchor = name.startsWith('host') ? 'hosts' : name.startsWith('connection') ? 'connections' : 'mail-domains'
				throw redirect({ href: base + '/tenant#' + anchor, replace: true })
			}
			if (resource && Object.hasOwn(paths, resource)) {
				const singular = paths[resource as keyof typeof paths].split('/')[0]!
				if (resource !== singular) throw redirect({ href: base + '/' + [singular, ...suffix].join('/') + url.search + url.hash, replace: true })
			}
			if (/^\/(?:operator|tenants)(?:\/|$)|^\/tenant\//.test(path)) throw redirect({ href: base + '/', replace: true })
			return
		}
		const previousSettingsList = /^\/tenants?\/((?:@|%40)[^/]+)\/(hosts?|connections?|mail-?domains?)\/?$/i.exec(path)
		if (previousSettingsList !== null) {
			const alias = previousSettingsList[1]!.replace(/^%40/i, '@')
			const resource = previousSettingsList[2]!.toLowerCase()
			const section = resource.startsWith('connection') ? 'connections' : resource.startsWith('mail') ? 'mail-domains' : 'hosts'
			url.searchParams.delete('q')
			throw redirect({ href: `${base}/tenant/${alias}${url.search}#${section}`, replace: true })
		}
		const canonical = canonicalPath(path)
		if (canonical !== path) throw redirect({ href: base + canonical + url.search + url.hash, replace: true })
	},
})

const home = createRoute({ getParentRoute: () => root, path: '/', staticData: { screen: 'tenants' } })
const tenants = createRoute({ getParentRoute: () => root, path: 'tenant', staticData: { screen: 'tenants' } })
const tenant = createRoute({ getParentRoute: () => tenants, path: '@{$tenant}', staticData: { screen: 'tenant' } })

function tenantRoute<S extends keyof typeof paths>(screen: S) {
	return createRoute({ getParentRoute: () => tenant, path: paths[screen], staticData: { screen } })
}

function controlRoute<S extends ControlScreen>(screen: S) {
	return createRoute({ getParentRoute: () => root, path: controlPaths[screen], staticData: { screen } })
}

function localRoute<S extends keyof typeof paths>(screen: S) {
	return createRoute({ getParentRoute: () => root, path: paths[screen], staticData: { screen } })
}

const resourceScreens = Object.keys(paths) as (keyof typeof paths)[]
const localScreens = [
	createRoute({ getParentRoute: () => root, path: 'you', staticData: { screen: 'you' } }),
	...resourceScreens.map(localRoute),
	createRoute({ getParentRoute: () => root, path: 'tenant', staticData: { screen: 'tenant' } }),
] as const
const operatorScreens = [
	controlRoute('operators'), controlRoute('operatorRoles'), controlRoute('operatorTrail'),
	tenants.addChildren([tenant.addChildren(resourceScreens.map(tenantRoute))]),
] as const

type ConsoleRouteEntry = typeof home | typeof localScreens[number] | typeof operatorScreens[number]

function canonicalPath(pathname: string): string {
	if (pathname === '/you' || pathname === '/you/') return '/tenant'
	const [root, alias, resource, ...suffix] = pathname.split('/').slice(1)
	if (root !== 'tenants' && root !== 'tenant') return pathname
	const route = Object.keys(paths).find((key): key is keyof typeof paths => key === resource)
	const next = ['/tenant', ...(alias === undefined ? [] : [alias.replace(/^%40/i, '@')])]
	if (alias?.match(/^(?:@|%40).+/i) && resource === 'tenant' && suffix.every((part) => part === '')) return next.join('/')
	if (resource !== undefined) next.push(route === undefined ? resource : paths[route].split('/')[0]!, ...suffix)
	return next.join('/')
}

function detailTransition(from: ParsedLocation | undefined, to: ParsedLocation): string[] | false {
	if (from === undefined) return false
	const normalize = (path: string) => path.replace(/\/$/, '') || (tenantConsole ? '/holder' : '/tenant')
	const before = normalize(from.pathname)
	const after = normalize(to.pathname)
	const detail = tenantConsole ? /^(\/(?:holder|site|team|group|role))\/[^/]+$/ : /^(\/(?:operator|role))\/[^/]+$|^(\/tenant)\/@[^/]+$|^(\/tenant\/@[^/]+\/(?:holder|site|team|group|role))\/[^/]+$/
	const parent = (path: string) => {
		const match = detail.exec(path)
		return match?.[1] ?? match?.[2] ?? match?.[3]
	}
	if (parent(after) === before) return pageTransitionTypes('forward')
	if (parent(before) === after) return pageTransitionTypes('back')
	return false
}

// URLSearchParams keeps a search like `123` or `true` as text.
function parseSearch(query: string): Record<string, string | string[]> {
	const params = new URLSearchParams(query)
	return Object.fromEntries([...new Set(params.keys())].map((name) => {
		const values = params.getAll(name)
		return [name, values.length === 1 ? values[0]! : values]
	}))
}

function stringifySearch(search: Record<string, unknown>): string {
	const params = new URLSearchParams()
	for (const [name, value] of Object.entries(search)) {
		for (const item of Array.isArray(value) ? value : [value]) {
			if (typeof item === 'string') params.append(name, item)
		}
	}
	const query = params.toString()
	return query === '' ? '' : `?${query}`
}

function consoleRouter(history?: import('@tanstack/react-router').RouterHistory) {
	const routes: ConsoleRouteEntry[] = [home, ...(tenantConsole ? localScreens : operatorScreens)]
	return createRouter({
		routeTree: root.addChildren(routes),
		...(history && { history }),
		basepath: import.meta.env.BASE_URL,
		parseSearch,
		stringifySearch,
		defaultViewTransition: supportsPageTransition()
			? { types: ({ fromLocation, toLocation }) => detailTransition(fromLocation, toLocation) }
			: false,
	})
}

let router = consoleRouter()

// Called only from the signed-out sandbox. Drop the previous route matches
// while keeping one browser history and its listeners for this tab.
export function switchSandboxConsole(tenant: boolean) {
	if (import.meta.env.VITE_SANDBOX === undefined) return
	selectSandboxTenant(tenant)
	router.history.replace(import.meta.env.BASE_URL)
	router = consoleRouter(router.history)
}

declare module '@tanstack/react-router' {
	interface Register { router: typeof router }
	interface StaticDataRouteOption { screen?: Screen }
}

export function AdminRouting({ children }: { children: ReactNode }): ReactNode {
	return <content.Provider value={children}><RouterProvider router={router} /></content.Provider>
}

export function useAdminRoute(): { at: Screen; alias: string | null; who: string | null } {
	return useMatches({ structuralSharing: true, select: (matches) => {
		const match = matches.at(-1)
		const params = match?.params
		return {
			at: match?.staticData.screen ?? 'tenants',
			alias: params !== undefined && 'tenant' in params ? params.tenant ?? null : null,
			who: params !== undefined && 'item' in params ? params.item ?? null : null,
		}
	} })
}

export const useAdminSearch = () => root.useSearch({ select: ({ q }) => q ?? '' })

export function setAdminSearch(text: string): void {
	void router.navigate({ to: '.', search: previous => ({ ...previous, q: text || undefined }), hash: true, replace: true, resetScroll: false })
}

export const useSiteSearch = () => root.useSearch({ select: ({ site }) => site ?? '' })

export function setSiteSearch(value: string): void {
	void router.navigate({ to: '.', search: previous => ({ ...previous, site: value || undefined }), replace: true })
}

export const useTrailSearch = () => root.useSearch()

export function setTrailSearch(field: 'actor' | 'object', value: string): void {
	void router.navigate({ to: '.', search: previous => ({ ...previous, [field]: value || undefined }), replace: true })
}

export function adminPath(screen: Screen, alias?: string | null, item?: string) {
	if (screen === 'you') return linkOptions({ to: '/you' })
	if (tenantConsole) {
		if (screen === 'tenants' || isControl(screen)) return linkOptions({ to: '/' })
		if (screen === 'tenant') return linkOptions({ to: '/tenant' })
		return linkOptions({ to: `/${paths[screen]}` as const, params: { item } })
	}
	if (screen === 'operatorTrail') return linkOptions({ to: '/trail' })
	if (isControl(screen)) return linkOptions({ to: `/${controlPaths[screen]}` as const, params: { item } })
	if (screen === 'tenants' || !alias) return linkOptions({ to: '/tenant' })
	if (screen === 'tenant') return linkOptions({ to: '/tenant/@{$tenant}', params: { tenant: alias } })
	return linkOptions({ to: `/tenant/@{$tenant}/${paths[screen]}` as const, params: { tenant: alias, item } })
}

export type AdminDestination = ReturnType<typeof adminPath>

export function goAdmin(destination: AdminDestination, options?: { search?: string; site?: string; replace?: boolean }): void {
	void router.navigate({
		...destination,
		search: { q: options?.search || undefined, site: options?.site || undefined },
		replace: options?.replace ?? false,
	})
}

export function resetAdminRoute(): void {
	void router.navigate({ to: '/', replace: true })
}

export function adminRowLink(destination: AdminDestination, search: ConsoleSearch = {}, hash = ''): RowLink {
	return {
		href: router.buildLocation({ ...destination, search, hash }).publicHref,
		onClick: (event) => {
			if (event.defaultPrevented || event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
			event.preventDefault()
			void router.navigate({ ...destination, search, hash })
		},
	}
}
