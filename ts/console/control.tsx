import type { Transport } from '@connectrpc/connect'
import type { Writes } from '#lib/client.js'
import { Devtools } from '#lib/devtools.js'
import { PicturesFrom } from '#lib/picture.js'
import type { May } from '#lib/tenant/parts.js'
import { HolderDetails, HolderList, type HolderListControls } from './holders.js'
import { RolesDirectory, RoleDetailPage } from './resources.js'
import type { ControlScreen } from './routes.js'
import { SiteFilteredList } from './site-filter.js'
import { TrailDirectory } from './trail.js'

// The outer provider holds the operator's store. The tenant picker and its
// children mount a separate provider for customer data, even for equal aliases.
export function Control({ at, tenant, who, may, writes, ungated, dev, titleTarget, ...controls }: HolderListControls & {
	at: ControlScreen
	tenant: Uint8Array
	who: string | null
	may: May
	writes: Writes
	ungated: Transport | undefined
	dev: Transport | undefined
	titleTarget: HTMLElement | null
}) {
	const service = at === 'operators' ? 'Holder' : at === 'operatorRoles' ? 'Role' : 'Audit'
	if (!may(`/roster.${service}Service/List`)) return <p className="none">Access denied</p>
	if (tenant.length !== 16) return <p className="none">Operator scope unavailable</p>
	return <PicturesFrom.Provider value={{ call: true }}>
		{at === 'operators' && (who === null
			? <HolderList tenant={tenant} alias={null} writes={writes} may={may} {...controls} />
			: <HolderDetails key={who} tenant={tenant} alias={null} writes={writes} may={may} who={who} listFilter={controls.filter} />)}
		{at === 'operatorRoles' && (who === null
			? <SiteFilteredList tenant={tenant} may={may}>
				{siteFilter => <RolesDirectory tenant={tenant} tenantAlias={null} siteFilter={siteFilter} may={may} {...controls} />}
			</SiteFilteredList>
			: <RoleDetailPage key={who} tenant={tenant} tenantAlias={null} id={who} may={may} titleTarget={titleTarget} />)}
		{at === 'operatorTrail' && <TrailDirectory tenant={tenant} tenantAlias={null} may={may} filter={controls.filter} />}
		<Devtools ungated={ungated} dev={dev} />
	</PicturesFrom.Provider>
}
