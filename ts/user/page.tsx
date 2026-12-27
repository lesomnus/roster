/**
 * The user console: what a **roster user** sees of their own tenant.
 *
 * It is the walled **data plane**, which is a different set of rows from the
 * admin console: here a `Holder` is one of this organisation's own people, and
 * the caller is one of them too. Nothing on this page reaches another tenant,
 * and not because the page declines to ask -- the wall narrows every read to
 * the caller's tenant, in the query, so a page that asked for everything would
 * be answered with theirs.
 *
 * # Why it is not the admin console with a filter
 *
 * Because that would be the wrong caller. The admin listener stands from the
 * **port**: no wall, and the two escalation rules waived
 * (`docs/operating.md` § *What the admin port waives*). A tenant administrator
 * reaching their own rows through it would be the roster operator acting on
 * their behalf. Here they are themselves, and roster narrows them.
 *
 * # Why the screens are the same components
 *
 * `ts/lib/tenant/` is one tenant's rows drawn once, one file per entity. What differs between the two
 * pages is who is calling and which listener answers -- and neither of those is
 * something a table of holders knows about. A second copy of these screens
 * would be a second set of answers to *what may be shown*, and the first thing
 * to drift.
 *
 * The **shell** is shared for the same reason, and was not until it was: the
 * sidebar, what a selected tab looks like, where the sign-out goes, what a page
 * says while it is loading. That is the part somebody changing the design touches
 * first, and it was written twice. `ts/lib/console.tsx` is it now, so a change to
 * the admin console's chrome is a change to this page's.
 *
 * # Which tenant
 *
 * The caller's, from `Me.Get`, which takes no subject and so cannot be pointed
 * at anybody else. There is no tenant picker and nothing to pick: the name this
 * page was reached at is what decided which tenant the sign-in was about
 * (`cmd.Hosted`), and by the time anything here renders that is settled.
 *
 * @module
 */

import { useState } from 'react'
import { Button, Section, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@lesomnus/nox'
import { useQuery } from '@lesomnus/payday/react'

import { covers } from '#lib/covers.js'
import { go, useRoute } from '#lib/route.js'
import { Broken, Console, Loading, You, type Tab } from '#lib/console.js'
import type { Writes } from '#lib/client.js'

import { MeService, type MeTeam } from '#gen/app/me_pb.js'
import { TenantService } from '#gen/roster/payday/tenant_svc_pb.js'

import { Holders } from '#lib/tenant/holders.js'
import { Hosts } from '#lib/tenant/hosts.js'
import { Connections } from '#lib/tenant/connections.js'
import { MailDomains } from '#lib/tenant/maildomains.js'
import { Apps } from '#lib/tenant/apps.js'
import { Sites, TeamMembers } from '#lib/tenant/sites.js'
import { Groups } from '#lib/tenant/groups.js'
import { TeamManagerMarker, uuid, type May } from '#lib/tenant/parts.js'
import { Roles } from '#lib/tenant/roles.js'
import { Trail } from '#lib/tenant/trail.js'
import { Tenant } from '#lib/tenant/tenant.js'

type Screen =
	| 'tenant'
	| 'holders'
	| 'hosts'
	| 'connections'
	| 'maildomains'
	| 'apps'
	| 'sites'
	| 'groups'
	| 'roles'
	| 'trail'
	| 'you'

const screenNames: readonly Screen[] = [
	'tenant',
	'holders',
	'hosts',
	'connections',
	'maildomains',
	'apps',
	'sites',
	'groups',
	'roles',
	'trail',
	'you',
]

function screenOf(v: string | undefined): Screen {
	return (screenNames as readonly string[]).includes(v ?? '') ? (v as Screen) : 'holders'
}

export function Page(props: { onSignOut: () => void; writes: Writes }): React.ReactNode {
	const me = useQuery(MeService.method.get, {})

	// Which screen is the address bar's to say (`ts/lib/route.ts`): the first
	// segment under the page's base. `/holders/<alias>` and not
	// `/<tenant>/holders/<alias>` -- there is one tenant here and putting it in the
	// path would be saying it twice, and saying it somewhere a caller could change
	// it.
	//
	// `holders` and not `tenant` where there is no segment, even though `tenant` is
	// the first tab now: somebody arriving here wants their people, and the head is
	// where you go to read the tenant rather than where you start.
	const route = useRoute()
	const at = screenOf(route[0])

	if (me.state === 'pending') return <Loading />
	if (me.state === 'error') return <Broken at={me.error} onSignOut={props.onSignOut} />

	const held = me.data?.methods ?? []
	const may = (method: string): boolean => held.some((v) => covers(v, method))

	return (
		<Screens
			id={me.data?.tenant}
			may={may}
			at={at}
			who={me.data?.alias ?? ''}
			methods={held}
			teams={me.data?.teams ?? []}
			writes={props.writes}
			onSignOut={props.onSignOut}
			holders={route[1] ?? null}
		/>
	)
}

/**
 * Screens is the page once we know which tenant, which is one read away.
 *
 * `Me.Get` answers the identifier and not the alias, which is right -- it
 * answers about the caller, and the tenant's own name is the tenant's row. So
 * it is read, through the wall, which can only ever answer with this one.
 *
 * A caller whose role does not cover `Tenant.Get` still gets the page: the head
 * tab falls back to the word `tenant` and is refused, and every screen below it is
 * unaffected, because what they need is the identifier. A page that refused to draw
 * without a name would be a page that needs a permission to show a sidebar.
 */
function Screens(props: {
	id: Uint8Array | undefined
	may: (method: string) => boolean
	at: Screen
	who: string
	methods: string[]
	teams: readonly MeTeam[]
	writes: Writes
	onSignOut: () => void
	holders: string | null
}): React.ReactNode {
	const id = props.id
	const v = useQuery(TenantService.method.get, {
		ref: id === undefined ? undefined : { key: { case: 'id', value: id } },
	})

	const tenant = id === undefined ? undefined : { id, alias: v.data?.alias ?? '' }
	const name = v.data?.alias ?? 'roster'

	// What is worth drawing, and never what is allowed. The server refuses
	// either way, and a client that treated this as the decision would be one an
	// altered client could talk out of.
	// One tab per entity, which is the admin console's list minus `tenants` --
	// there is one tenant here and nothing to pick. They are the same components
	// and the same names, because what differs between the two pages is who is
	// calling. `docs/glossary.md` § *A word for prose is not a name*.
	const tabs: Tab<Screen>[] = [
		// The head, and the top of this sidebar: there is no heading above it,
		// because this page is reached at the tenant's own host and the tenant is
		// the whole of what it is. `roster` there would be the product's name where
		// the reader wanted theirs.
		//
		// It falls back to `tenant` for the same reason the heading used to fall
		// back to `roster`: a caller whose role does not cover `Tenant.Get` still
		// gets the page, and a head with nothing in it would be a gap.
		{ at: 'tenant', name: name === 'roster' ? 'tenant' : name, ok: props.may('/roster.TenantService/Get'), lead: 'head' },

		{ at: 'holders', name: 'holders', ok: props.may('/roster.HolderService/List') },
		{ at: 'hosts', name: 'hosts', ok: props.may('/roster.HostService/List') },
		{ at: 'connections', name: 'connections', ok: props.may('/roster.ConnectionService/List') },
		{ at: 'maildomains', name: 'mail domains', ok: props.may('/roster.MailDomainService/List') },
		{ at: 'apps', name: 'apps', ok: props.may('/roster.NominationService/List') },
		{ at: 'sites', name: 'sites', ok: props.may('/roster.SiteService/List') },
		{ at: 'groups', name: 'groups', ok: props.may('/roster.GroupService/List') },
		{ at: 'roles', name: 'roles', ok: props.may('/roster.RoleService/List') },
		{ at: 'trail', name: 'trail', ok: props.may('/roster.AuditService/List') },
		{ at: 'you', name: 'you', ok: true, lead: 'group' },
	]

	return (
		<Console
			tabs={tabs}
			at={props.at}
			onGo={(to) => go([to])}
			who={props.who}
			onSignOut={props.onSignOut}
		>
			{props.at === 'tenant' && <Tenant tenant={tenant} may={props.may} />}
			{props.at === 'holders' && (
				<Holders
					tenant={tenant}
					writes={props.writes}
					may={props.may}
					at={props.holders}
					onOpen={(who) => go(who === null ? ['holders'] : ['holders', who])}
				/>
			)}
			{props.at === 'hosts' && <Hosts tenant={tenant} may={props.may} />}
			{props.at === 'connections' && <Connections tenant={tenant} may={props.may} />}
			{props.at === 'maildomains' && <MailDomains tenant={tenant} may={props.may} />}
			{props.at === 'apps' && <Apps tenant={tenant} may={props.may} />}
			{props.at === 'sites' && <Sites tenant={tenant} may={props.may} />}
			{props.at === 'groups' && <Groups tenant={tenant} may={props.may} />}
			{props.at === 'roles' && <Roles tenant={tenant} may={props.may} />}
			{props.at === 'trail' && <Trail tenant={tenant} />}
			{props.at === 'you' && <>
				{props.teams.length > 0 && id !== undefined && <MyTeams teams={props.teams} tenant={id} may={props.may} />}
				<You methods={props.methods} />
			</>}
		</Console>
	)
}

function teamScope(team: MeTeam): string {
	return team.site.length === 0 ? 'Tenant-wide' : team.siteAlias || uuid(team.site)
}

function MyTeams({ teams, tenant, may }: { teams: readonly MeTeam[]; tenant: Uint8Array; may: May }): React.ReactNode {
	// A site's team and a team of no site can have the same alias.
	const [open, setOpen] = useState<string | null>(null)
	const canList = may('/roster.TeamMembershipService/List')
	const selected = canList ? teams.find((team) => uuid(team.id) === open) : undefined
	return <Section>
		<h2>Your teams</h2>
		<Table aria-label="Your teams" className="user-teams-table">
			<TableHeader><TableRow><TableHead>Team</TableHead><TableHead>Site</TableHead><TableHead>Role</TableHead></TableRow></TableHeader>
			<TableBody>
				{teams.map((team) => {
					const id = uuid(team.id)
					const name = team.name || team.alias
					const scope = teamScope(team)
					return <TableRow key={id} selected={id === open}>
						<TableCell>
							<span className="team-member-name">
								{team.dateAppointed !== undefined && <TeamManagerMarker />}
								{canList ? <Button type="button" aria-expanded={id === open} aria-label={`Members of ${name} (${scope})`}
									onClick={() => setOpen(id === open ? null : id)}>{name}</Button> : name}
							</span>
						</TableCell>
						<TableCell>{scope}</TableCell>
						<TableCell>{team.role || '—'}</TableCell>
					</TableRow>
				})}
			</TableBody>
		</Table>
		{selected !== undefined && <TeamMembers key={uuid(selected.id)} tenant={tenant} team={selected} may={may}
			overview={{ scope: teamScope(selected), manager: selected.dateAppointed !== undefined }} />}
	</Section>
}
