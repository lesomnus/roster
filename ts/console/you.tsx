import { useState } from 'react'
import { TeamMembers } from '#lib/tenant/sites.js'
import { Button, Section, Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@lesomnus/nox'
import { You } from '#lib/console.js'
import { TeamManagerMarker, uuid, type May } from '#lib/tenant/parts.js'
import type { MeTeam } from '#gen/app/me_pb.js'

export function Personal({ teams, methods, tenant, may }: { tenant: Uint8Array | undefined; may: May; teams: MeTeam[]; methods: string[] }) {
	return <>
		{tenant && teams.length > 0 && <MyTeams teams={teams} tenant={tenant} may={may} />}
		<You methods={methods} />
	</>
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
