import { Fragment, useState, type ReactNode } from 'react'
import { TableColumnFilterDialog, TableFilterButton, useRecentChoices } from '@lesomnus/nox'
import { SiteService } from '#gen/app/site_svc_pb.js'
import { useAccessList } from '#lib/tenant/holder-access.js'
import { by, bytesOf, ref, uuid, type May } from '#lib/tenant/parts.js'
import { setSiteSearch, useSiteSearch } from './routes.js'

const tenantWide = 'tenant-wide'

export type SiteFilter = {
	header: ReactNode
	onFilter: (row: { site?: { id: Uint8Array } | undefined }) => void
	filters: { tenant: ReturnType<typeof ref>; site?: ReturnType<typeof ref> }[]
	includes: (row: { site?: unknown }) => boolean
}

export function SiteFilteredList({ tenant, may, children }: {
	tenant: Uint8Array
	may: May
	children: (filter: SiteFilter) => ReactNode
}) {
	const history = useRecentChoices(`roster.site-filter.${uuid(tenant)}`)
	const raw = useSiteSearch()
	const id = bytesOf(raw)
	const value = raw === tenantWide ? tenantWide : uuid(id)
	const [open, setOpen] = useState(false)
	const [mounted, setMounted] = useState(false)
	const canList = may('/roster.SiteService/List')
	const sites = useAccessList(SiteService.method.list, {
		...by(tenant), select: { alias: true, name: true },
	}, mounted && canList)
	const options = [
		{ value: tenantWide, label: 'Tenant-wide', searchText: 'tenant wide' },
		...sites.items.map(({ id, name, alias }) => ({
			value: uuid(id), label: name || alias, description: name ? alias : uuid(id), searchText: alias,
		})),
	]
	const header = <TableFilterButton label="Site" active={!!value}
		title={options.find(item => item.value === value)?.label || value || undefined}
		onClick={() => { setMounted(true); setOpen(true) }} />
	// Keep the dialog alive through its exit while a new scope resets cursors and selection.
	return <>
		<Fragment key={value}>{children({
			header,
			onFilter: row => {
				const next = row.site ? uuid(row.site.id) : tenantWide
				if (!next) return
				history.remember(next)
				setSiteSearch(next)
			},
			filters: [{ tenant: ref(tenant), ...(id && { site: ref(id) }) }],
			// The list RPCs accept a concrete site but have no "site is absent" predicate.
			includes: row => value !== tenantWide || row.site === undefined,
		})}</Fragment>
		{sites.subscriptions}
		{mounted && <TableColumnFilterDialog label="Site" value={value} open={open}
			onClose={() => setOpen(false)} onClosed={() => setMounted(false)}
			history={history} options={options}
			placeholder={canList ? 'Search sites or Tenant-wide' : 'Search Tenant-wide'}
			loading={sites.pending} unavailable={canList && sites.unavailable ? 'Could not load sites' : undefined}
			onChange={setSiteSearch} />}
	</>
}
