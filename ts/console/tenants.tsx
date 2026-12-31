import { column } from '#lib/list-columns.js'
import { ListTime } from '#lib/list-time.js'
import { PageSkeleton } from './page-skeleton.js'
import { Button, Card, CardActions, Dialog, ScrollArea, SectionGroup } from '@lesomnus/nox'
import { ErrorPopover, Form, Input } from '#lib/presentation.js'
/**
 * The tenants screen -- the ones this deployment serves, and one of them
 * selected.
 *
 * Two exports, and the split is the sidebar's: [Tenants] is the picker, and
 * [Chosen] is every screen that is one tenant's. They used to be one thing,
 * with the screens nested under a row of the table behind six buttons and one
 * open at a time. `ts/console/page.tsx` says why that moved.
 *
 * # Why `tenants` and not `customers`
 *
 * The screen was called *customers* and the glossary recorded that rather than
 * arguing it. **A thing that names rows uses the row's name**: the entity is
 * `Tenant`, `roster tenant add` makes one, and the wall narrows to one -- so a
 * screen labelled otherwise was the single place in this product where a list of
 * rows did not say what it was a list of.
 *
 * `customer` is still the right word in **prose**, and the glossary keeps it: a
 * tenant, from the roster operator's side of the table. What it is not is a name
 * for a screen, a route, or a component.
 *
 * What did **not** move is the port, the store, or the narrowing -- see below.
 *
 * # It reads a different port
 *
 * The rest of the admin console is the **control plane** -- who runs the deployment
 * and which services call it. These rows are the **data plane**, which is
 * another database, and an operator has no tenant there: their row is in the
 * control plane, so the wall on `server.http` narrows them to a tenant that does
 * not exist in that database and they see nothing.
 *
 * So this reads `admin.http`, the third listener, which exists for exactly this
 * and says so in `cmd/admin.go`:
 *
 *   Who is calling and what they hold are **control plane** questions.
 *   What they are operating on is the **data plane**.
 *
 * It reads the same session cookie, so there is nothing further to sign in to.
 * What it needs from the deployment is `origins:` under `admin.http`, the same
 * line `control.http` needs, because `npm run dev` is a third origin.
 *
 * # Two stores, and why that is not a workaround
 *
 * A `Store` holds rows keyed by entity, and `roster.Holder` means one thing on
 * the control plane and another on the data plane -- an operator and a
 * customer's person. One store would have them overwrite each other by
 * identifier, which is the shape of a bug rather than a cache.
 *
 * `Provider` is React context, so this screen renders under its own and
 * everything below it reads the data plane without knowing there is another.
 *
 * @module
 */

import { useId, useRef, useState } from 'react'
import type { Transport } from '@connectrpc/connect'

import { Provider, useCall, useQuery } from '@lesomnus/payday/react'
import type { App } from '@lesomnus/payday/react'

import type { Tenant } from '#gen/roster/payday/tenant_pb.js'
import { TenantService, type TenantListResponse } from '#gen/roster/payday/tenant_svc_pb.js'

import type { Writes } from '#lib/client.js'
// payday's panel, where this build has one; see `devtools.tsx`.
import { Devtools } from '#lib/devtools.js'
import { entities } from '#gen/entities.js'
import { HostClaims } from '#lib/tenant/hosts.js'
import { tenantConsole } from './runtime.js'
import { AccessDirectory } from './records.js'
import { TrailDirectory } from './trail.js'
import { GroupDetails } from './groups.js'
import { ScimProtection } from './scim-protection.js'
import { SiteFilteredList } from './site-filter.js'
import { SiteDetails, SiteList } from './sites.js'
import { TeamDetails, TeamList } from './teams.js'
import { AppsDirectory, GroupsDirectory, RoleDetailPage, RolesDirectory, TenantDomains } from './resources.js'
// Renamed here and nowhere else: this file needs the generated `Tenant` message as
// well as the screen named for it, and the message is the one of the two that is
// this file's own business.
import { Tenant as TenantScreen } from '#lib/tenant/tenant.js'
import { AliasNameLink, AliasTable, useTableSelection } from '#lib/alias-table.js'
import { ListPage, useListPages } from '#lib/list-pages.js'
import { bytesOf, uuid } from '#lib/tenant/parts.js'
import { HolderDetails, HolderList, type HolderListControls } from './holders.js'
import { adminPath, adminRowLink, type TenantScreen as Screen } from './routes.js'

/**
 * Tenants is the picker: which tenants this deployment serves, and standing one
 * up.
 *
 * Show the pending table while the store opens its disk mirror.
 */
export function Tenants(props: {
	app: App | null
	writes: Writes | null
	may: (method: string) => boolean

	filter: string
	adding: boolean
	onCloseAdd: () => void

	// The data plane with no wall, and the door the panel writes over; the
	// sandbox's alone.
	ungated?: Transport | undefined
	dev?: Transport | undefined
}): React.ReactNode {
	if (props.app === null || props.writes === null) return <PageSkeleton at="tenants" />

	return (
		<Provider app={props.app}>
			<Table writes={props.writes} may={props.may} filter={props.filter} adding={props.adding} onCloseAdd={props.onCloseAdd} />
			{/* The same window, on the data plane's store -- the one this screen
			    reads, and the only one mounted while it is showing. */}
			<Devtools ungated={props.ungated} dev={props.dev} />
		</Provider>
	)
}

/**
 * Chosen is one tenant's screens, under the same store the picker reads.
 *
 * The store is why this is a component here rather than six in `page.tsx`:
 * `roster.Holder` means an operator on the control plane and a customer's person
 * on the data plane, so one store would have them overwrite each other by
 * identifier. `Provider` is React context, so everything under this reads the
 * data plane without knowing there is another.
 *
 * It resolves the alias to a row rather than taking one, because the address bar
 * carries the alias and a page reached by reload has no row yet.
 */
export function Chosen(props: {
	app: App | null
	writes: Writes | null
	may: (method: string) => boolean
	alias: string
	at: Screen
	who: string | null
	listControls: HolderListControls
	detailTitleTarget: HTMLElement | null
	ungated?: Transport | undefined
	dev?: Transport | undefined
}): React.ReactNode {
	if (props.app === null || props.writes === null) return <PageSkeleton at={props.at} detail={props.who !== null} may={props.may}
		titleTarget={props.detailTitleTarget} actionTarget={props.listControls.actionTarget} />

	return (
		<Provider app={props.app}>
			<Screens
				writes={props.writes}
				may={props.may}
				alias={props.alias}
				at={props.at}
				who={props.who}
				listControls={props.listControls}
				detailTitleTarget={props.detailTitleTarget}
			/>
			<Devtools ungated={props.ungated} dev={props.dev} />
		</Provider>
	)
}

/** Screens is [Chosen] once it is under the store, so it may read. */
type ScreenProps = {
	writes: Writes
	may: (method: string) => boolean
	alias: string
	at: Screen
	who: string | null
	listControls: HolderListControls
	detailTitleTarget: HTMLElement | null
}

function Screens(props: ScreenProps): React.ReactNode {
	// By alias, which is what the address carries and what `TenantRef` takes -- a
	// tenant is not inside anything, so its reference is the alias itself and not
	// a slug. Through the admin listener like every other read here, so there is
	// no wall and this answers for whichever customer was named.
	const v = useQuery(TenantService.method.get, {
		ref: { key: { case: 'alias', value: props.alias } },
	})

	if (v.state === 'pending') return <PageSkeleton at={props.at} detail={props.who !== null} may={props.may}
		titleTarget={props.detailTitleTarget} actionTarget={props.listControls.actionTarget} />
	if (v.state === 'error') return <Failed at={v.error} />

	return v.data && <TenantPages {...props} tenant={v.data} />
}

// Both entry points supply the scope. The tenant console already knows
// its identifier from Me.Get even when Tenant.Get is unavailable.
export function TenantPages(props: ScreenProps & { tenant: { id: Uint8Array } }): React.ReactNode {
	const { tenant } = props
	return (
		<>
			{props.at === 'tenant' && <ScrollArea key={props.alias} className="tenant-detail-scroll"
				contentClassName="tenant-detail-content" scrollbarLabel="Scroll tenant settings" scrollbarOffset={3}>
				<ScimProtection tenant={tenant.id} alias={props.alias} may={props.may}>
					<SectionGroup className="tenant-detail-columns" columns="2fr 3fr" collapseAt={1030}>
						{props.may('/roster.TenantService/Get') && <TenantScreen tenant={tenant} may={props.may} overview />}
						<TenantDomains tenant={tenant.id} may={props.may} />
					</SectionGroup>
					{tenantConsole && props.may('/roster.HostProofService/List') && <HostClaims tenant={tenant.id} may={props.may} />}
				</ScimProtection>
			</ScrollArea>}
			{props.at === 'holders' && (props.who === null
				? <HolderList key={props.alias} tenant={tenant.id} alias={props.alias} writes={props.writes}
					may={props.may} {...props.listControls} />
				: <HolderDetails key={`${props.alias}/${props.who}`} tenant={tenant.id} alias={props.alias} writes={props.writes}
					may={props.may} who={props.who} listFilter={props.listControls.filter} />)}
			{props.at === 'apps' && <AppsDirectory key={props.alias} tenant={tenant.id} tenantAlias={props.alias} may={props.may} {...props.listControls} />}
			{props.at === 'sites' && (props.who === null
				? <SiteList key={props.alias} tenant={tenant.id} alias={props.alias} may={props.may} {...props.listControls} />
				: <SiteDetails key={`${props.alias}/${props.who}`} tenant={tenant.id} alias={props.alias} site={props.who} may={props.may} titleTarget={props.detailTitleTarget} />)}
			{props.at === 'teams' && (props.who === null
				? <SiteFilteredList key={props.alias} tenant={tenant.id} may={props.may}>
					{siteFilter => <TeamList siteFilter={siteFilter} tenant={tenant.id} alias={props.alias} may={props.may} {...props.listControls} />}
				</SiteFilteredList>
				: <TeamDetails key={`${props.alias}/${props.who}`} tenant={tenant.id} tenantAlias={props.alias} id={props.who} may={props.may}
					titleTarget={props.detailTitleTarget} actionTarget={props.listControls.actionTarget} />)}
			{props.at === 'groups' && (props.who === null
				? <SiteFilteredList key={props.alias} tenant={tenant.id} may={props.may}>
					{siteFilter => <GroupsDirectory siteFilter={siteFilter} tenant={tenant.id} tenantAlias={props.alias} may={props.may} {...props.listControls} />}
				</SiteFilteredList>
				: <GroupDetails key={`${props.alias}/${props.who}`} tenant={tenant.id} tenantAlias={props.alias} id={props.who} may={props.may}
					titleTarget={props.detailTitleTarget} actionTarget={props.listControls.actionTarget} />)}
			{props.at === 'roles' && (props.who === null
				? <SiteFilteredList key={props.alias} tenant={tenant.id} may={props.may}>
					{siteFilter => <RolesDirectory siteFilter={siteFilter} tenant={tenant.id} tenantAlias={props.alias} may={props.may} {...props.listControls} />}
				</SiteFilteredList>
				: <RoleDetailPage key={`${props.alias}/${props.who}`} tenant={tenant.id} tenantAlias={props.alias} id={props.who}
					may={props.may} titleTarget={props.detailTitleTarget} />)}
			{props.at === 'access' && props.may('/roster.AccessService/List') &&
				<AccessDirectory tenantAlias={props.alias} may={props.may} key={props.alias} tenant={tenant.id} filter={props.listControls.filter} />}
			{props.at === 'trail' && <TrailDirectory tenantAlias={props.alias} may={props.may} key={props.alias} tenant={tenant.id} filter={props.listControls.filter} />}
		</>
	)
}

const tenantPage = (after: string) => ({ after })

function Table(props: {
	writes: Writes
	may: (method: string) => boolean
	filter: string
	adding: boolean
	onCloseAdd: () => void
}): React.ReactNode {
	const list = useListPages<TenantListResponse>()
	const selection = useTableSelection()
	// Keep new tenants visible immediately. A later page may also carry them.
	const [made, setMade] = useState<Tenant[]>([])
	const rows = new Map<string, Tenant>()
	for (const cursor of list.cursors) {
		for (const tenant of list.pages.get(cursor)?.data?.items ?? []) rows.set(uuid(tenant.id), tenant)
	}
	for (const tenant of made) {
		const id = uuid(tenant.id)
		if (!rows.has(id)) rows.set(id, tenant)
	}

	// Tenant.List matches exact references. Search the loaded pages by alias and name.
	const needle = props.filter.trim().toLowerCase()
	const items = [...rows.values()].filter((row) =>
		row.alias.toLowerCase().includes(needle) || row.name.toLowerCase().includes(needle))

	return (
		<>
			{list.cursors.map((after) => <ListPage key={after} after={after}
				method={TenantService.method.list} input={tenantPage(after)} onRead={list.received} />)}
			<AliasTable
				label="tenants"
				tableLabel="Tenant list"
				items={items}
				selection={selection}
				columns={[
					{ ...column.name, grow: true, cell: (row, link) => (
						<div style={{ maxWidth: column.name.width }}>
							<AliasNameLink {...link} name={row.name} alias={row.alias} />
						</div>
					) },
					{ ...column.created, cell: (row) => <ListTime value={row.dateCreated} /> },
				]}
				link={(tenant) => adminRowLink(adminPath('tenant', tenant.alias))}
				empty={rows.size === 0 ? 'none yet' : 'none of these match'}
				pending={list.pending}
				error={list.failure?.error}
				onRetry={list.retry(TenantService.method.list, tenantPage)}
				onMore={list.onMore}
			/>

			<NewTenant open={props.adding} close={props.onCloseAdd}
				writes={props.writes} may={props.may}
				onMade={tenant => setMade(was => [...was, tenant])} />
		</>
	)
}

// every is what a customer's first person is given, and it is a **pattern**.
//
// The same one `init` wrote for the first customer and for the same reason: a
// list enumerated the day a customer is created is what existed that day, and
// the next release adds an RPC their administrator cannot call and cannot grant
// themselves either, because granting is refused for anything the granter does
// not already hold.
//
// `/roster.*/*` and not `/*.*/*`, which would take in payday's own --
// `TokenService`, asked by a product app holding a key rather than by anybody
// a role is written for. See `cmd/init.go`, which writes the same string.
//
// A line comment and not a doc block, which is not a style choice: `*/` inside
// one ends it, and this string contains one.
const every = '/roster.*/*'

/** The two calls below, so the button can be drawn as what it does. */
const needs = ['/roster.TenantService/Add', '/roster.CredentialService/Issue']

/**
 * stand puts a customer up: the tenant with its administrator, and a password.
 *
 * Two calls, where this was four. `Tenant.Add` writes the tenant, the holder
 * that administers it, the role and the binding in one transaction
 * (`server/core/tenant.go`), and `Credential.Issue` is the ordinary verb that
 * answers a password once, pointed at the person the first call made.
 *
 * The four were argued for once: each is held to the same rules every other
 * write on this port is, and a composite would be a fifth thing to hold them
 * to. That is about a **caller** composing them; the three writes inside `Add`
 * go back through the layer they would have arrived at on their own, so a role
 * wider than the caller holds is refused there exactly as `Role.Add` refuses
 * it.
 *
 * What the four left is what changed the answer: a tenant with nobody who could
 * do anything in it, finishable only by an operator reaching inside through
 * this port -- the one that waives two rules.
 *
 * # The identifier
 *
 * Given when an app served by this roster already has this organisation written
 * down as a constant. The two have to agree from the start, and disagreeing is
 * the failure that fails **silently**: both sides come up, somebody signs in,
 * and the app makes a second tenant because the identifier it was handed is not
 * one it has -- two rows for one organisation, with the rows that belong
 * together split across them and nothing erroring.
 *
 * It was `roster init --tenant-id` and had nowhere to go when `init` stopped
 * making customers. `docs/usage/customers.md` § "Giving it an identifier" carries the warning.
 */
async function stand(
	writes: Writes,
	alias: string,
	name: string,
	who: string,
	id: string,
): Promise<{ tenant: Tenant; said: string }> {
	// Before anything is written, so a typo is a refusal rather than a customer
	// under an identifier nobody meant.
	let given: Uint8Array | undefined
	if (id !== '') {
		given = bytesOf(id)
		if (given === undefined) {
			throw new Error(`${id} is not an identifier, and nothing was created`)
		}
	}

	let tenant: Tenant
	try {
		tenant = await writes.tenant.add(
			given === undefined ? { alias, name } : { alias, name, id: given },
		)
	} catch (e) {
		throw new Error(`${alias} was not created: ${e instanceof Error ? e.message : 'no'}`)
	}

	// The way in, which is the ordinary verb pointed at the person the write
	// above made: `admin` in the tenant, by slug, because a caller that has
	// just made one knows both halves. It answers a password once.
	let secret: string
	try {
		const res = await writes.credential.issue({
			whose: {
				case: 'holder',
				value: {
					key: {
						case: 'slug',
						value: { alias: who, tenant: { key: { case: 'id', value: tenant.id } } },
					},
				},
			},
		})
		secret = res.secret
	} catch (e) {
		throw new Error(
			`${alias} is up and ${who} has no password yet: ${e instanceof Error ? e.message : 'no'}`,
		)
	}

	return {
		tenant,
		said:
			`${alias} is up, and ${who} holds ${every} in it. ` +
			`Their password is ${secret} — it is shown once, and they should change it.`,
	}
}

function NewTenant(props: {
	open: boolean
	close: () => void
	writes: Writes
	may: (method: string) => boolean
	onMade: (v: Tenant) => void
}): React.ReactNode {
	const formId = useId()
	const aliasInput = useRef<HTMLInputElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const [busy, setBusy] = useState(false)
	const [error, setError] = useState<string | null>(null)
	const missing = needs.filter(method => !props.may(method))
	const disabled = busy || missing.length > 0

	return (
		<Dialog open={props.open} onClose={props.close} onClosed={() => setError(null)} dismissible={!busy}
			initialFocus={aliasInput} frame={false} className="add-dialog" aria-label="Add tenant">
			<Card title="Add tenant" close={props.close} closeLabel="Close" closeDisabled={busy} footer={
				<CardActions>
					<Button ref={confirm} type="submit" form={formId} disabled={disabled} loading={busy}>Confirm</Button>
				</CardActions>
			}>
				<ScrollArea scrollbarLabel="Scroll tenant form">
					<Form id={formId} className="new-tenant" onSubmit={async event => {
						event.preventDefault()
						if (disabled) return
						const fields = new FormData(event.currentTarget)
						const value = (name: string) => String(fields.get(name) ?? '').trim()
						if (!value('alias') || !value('who')) return
						setBusy(true)
						setError(null)
						try {
							const { tenant } = await stand(props.writes, value('alias'), value('name'), value('who'), value('id'))
							props.onMade(tenant)
							props.close()
						} catch (e) {
							setError(e instanceof Error ? e.message : 'Could not add tenant.')
						} finally {
							setBusy(false)
						}
					}}>
						<Input ref={aliasInput} name="alias" label="Alias" required />
						<Input name="name" label="Name" />
						<Input name="who" label="Administrator alias" defaultValue="admin" required />
						<Input name="id" label="Tenant ID" />
						{missing.length > 0 && <p className="none">Requires {missing.join(', ')}</p>}
					</Form>
				</ScrollArea>
				<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
			</Card>
		</Dialog>
	)
}

/**
 * Failed says what the server said.
 *
 * Which is the right thing here and not everywhere: this page is an operator's,
 * and a refusal they cannot read is one they cannot act on. A customer-facing
 * page says less.
 */
function Failed(props: { at: unknown }): React.ReactNode {
	return <p className="bad">{props.at instanceof Error ? props.at.message : 'no'}</p>
}
