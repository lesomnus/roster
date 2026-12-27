import { pageTransitionTypes, supportsPageTransition } from '@lesomnus/nox'
import { createRootRoute, createRoute, createRouter, linkOptions, redirect, RouterProvider, useMatches, type ParsedLocation } from '@tanstack/react-router'
import { createContext, useContext, type ReactNode } from 'react'

import type { RowLink } from '#lib/alias-table.js'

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
export type Screen = TenantScreen | 'tenants'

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

const routeTree = root.addChildren([home, tenants.addChildren([tenant.addChildren([
	tenantRoute('holders'),
	tenantRoute('apps'), tenantRoute('sites'), tenantRoute('teams'),
	tenantRoute('groups'), tenantRoute('roles'), tenantRoute('trail'), tenantRoute('access'),
])])])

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
	const normalize = (path: string) => path.replace(/\/$/, '') || '/tenant'
	const before = normalize(from.pathname)
	const after = normalize(to.pathname)
	const detail = /^(\/tenant)\/@[^/]+$|^(\/tenant\/@[^/]+\/(?:holder|site|team|group|role))\/[^/]+$/
	const parent = (path: string) => {
		const match = detail.exec(path)
		return match?.[1] ?? match?.[2]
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

const router = createRouter({
	routeTree,
	basepath: import.meta.env.BASE_URL,
	parseSearch,
	stringifySearch,
	defaultViewTransition: supportsPageTransition()
		? { types: ({ fromLocation, toLocation }) => detailTransition(fromLocation, toLocation) }
		: false,
})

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
