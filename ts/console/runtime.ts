// Read the serving listener's mode before creating the router or any clients.
// Never infer the authentication realm from a route, a query or browser storage.
async function deployment(): Promise<'operator' | 'tenant'> {
	const response = await fetch('/console-config.json', { cache: 'no-store', mode: 'same-origin', redirect: 'error' })
	if (!response.ok) throw new Error(`Console configuration returned HTTP ${response.status}`)
	const config: unknown = await response.json()
	if (config && typeof config === 'object' && 'mode' in config &&
		(config.mode === 'tenant' || config.mode === 'operator')) return config.mode
	throw new Error('Invalid console mode')
}

const mode = await deployment().catch((error: unknown) => {
	const alert = document.createElement('p')
	alert.setAttribute('role', 'alert')
	alert.textContent = 'Could not load the console configuration. Check the server configuration and reload.'
	document.getElementById('root')?.replaceChildren(alert)
	throw error
})
export let tenantConsole = mode === 'tenant'
document.title = tenantConsole ? 'Roster · Tenant Console' : 'Roster · Operator Console'

// A live sandbox has both listeners in its worker. Deployed consoles always
// keep the mode returned by the server.
export function selectSandboxTenant(tenant: boolean) {
	if (import.meta.env.VITE_SANDBOX === undefined) return
	tenantConsole = tenant
	document.title = tenantConsole ? 'Roster · Tenant Console' : 'Roster · Operator Console'
}
