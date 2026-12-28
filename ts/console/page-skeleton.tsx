import { AddIcon } from '@lesomnus/nox/icons/semantic'
import { accessColumns, auditColumns, column, operatorColumns } from '#lib/list-columns.js'
import { ActionMenu, Button, Checkbox, ScrollArea, Section, SectionColumn, SectionGroup, SectionHeading, Skeleton, Table, TableBody, TableHead, TableHeader, TableRow, TableScrollArea, TableSection } from '@lesomnus/nox'
import { createPortal } from 'react-dom'
import type { ReactNode } from 'react'
import { CardGrid } from '#lib/card-grid.js'
import { SkeletonRows, TableSection as ListSection } from '#lib/table-section.js'
import { HolderDetailSkeleton } from '#lib/tenant/holders.js'
import { siteDetailColumns, SiteDirectorySection, type SiteDirectoryKind } from '#lib/tenant/sites.js'
import { TenantSettingsSkeleton } from '#lib/tenant/tenant.js'
import type { May } from '#lib/tenant/parts.js'
import { cardColumns } from './directory.js'
import type { Screen, ControlScreen } from './routes.js'

type ListColumn = { field: string; width: number; grow?: boolean }
const members: ListColumn[] = [column.name, column.role, column.joined]
const scoped = [column.name, column.site, column.description, column.created]
const namesOnly: ListColumn[] = [{ ...column.name, grow: true }, column.created]
const fields: Record<Exclude<Screen, 'tenant' | 'you' | ControlScreen>, ListColumn[]> = {
	tenants: namesOnly,
	holders: [column.name, column.email, column.created],
	apps: [column.name, column.actsAs, column.created, column.source],
	sites: [column.name, column.description, column.created],
	teams: scoped,
	groups: scoped,
	roles: [column.name, { ...column.site, width: 168 }, column.methods, { ...column.description, width: 240 }],
	trail: auditColumns,
	access: accessColumns,
}

const memberColumns = ['site-member-name-column', 'site-member-profile-column', 'site-member-profile-column', 'site-member-joined-column']

function LoadingTable({ columns, rows = 8, selectable = true, widths, classes, minimumWidth }: {
	columns: string[]
	rows?: number
	selectable?: boolean
	widths?: (number | undefined)[] | undefined
	minimumWidth?: number
	classes?: string[] | undefined
}) {
	const fixed = widths?.every(width => width !== undefined)
	const width = (selectable ? 44 : 0) + (widths?.reduce<number>((sum, value) => sum + (value ?? 0), 0) ?? 0)
	return <Table aria-busy="true" style={{ tableLayout: 'fixed', width: fixed ? width : '100%', minWidth: minimumWidth ?? 0 }}>
		<colgroup>
			{selectable && <col style={{ width: 44 }} />}
			{columns.map((column, i) => <col key={column} style={{ width: widths?.[i] }} className={classes?.[i]} />)}
		</colgroup>
		<TableHeader><TableRow>
			{selectable && <TableHead className="table-select-cell"><Checkbox disabled /></TableHead>}
			{columns.map((column, i) => <TableHead key={column} className={classes?.[i]}>{column}</TableHead>)}
		</TableRow></TableHeader>
		<TableBody><SkeletonRows columns={columns.length} selectable={selectable} rows={rows} classes={classes} /></TableBody>
	</Table>
}

function Actions({ toolbar = false, add = true, more = true }: { toolbar?: boolean; add?: boolean; more?: boolean }) {
	return <>
		{add && <Button disabled type="button" variant="toolbar" className={toolbar ? 'console-topbar-add' : 'site-directory-button'} aria-label="Add">
			<AddIcon />
		</Button>}
		{more && <ActionMenu disabled label="More" triggerClassName={toolbar ? 'console-topbar-more' : 'site-directory-button'} items={[]} />}
	</>
}

function LoadingSiteSection({ title, columns }: { title: SiteDirectoryKind; columns: string[] }) {
	const members = title === 'Members'
	return <SiteDirectorySection kind={title} action={<Actions />}>
		<LoadingTable columns={columns} rows={members ? 8 : 2} classes={members ? memberColumns : undefined} />
	</SiteDirectorySection>
}

function LoadingSection({ title, columns, rows }: { title: string; columns: string[]; rows: number }) {
	return <TableSection fillHeight>
		<SectionHeading title={title} titleAs="h5" actions={<Actions />} />
		<TableScrollArea horizontalScrollbar={false} scrollbarLabel={`Scroll ${title}`}>
			<LoadingTable columns={columns} rows={rows} />
		</TableScrollArea>
	</TableSection>
}

function TenantSkeleton({ may }: { may?: May | undefined }) {
	return <ScrollArea className="tenant-detail-scroll" contentClassName="tenant-detail-content" scrollbarOffset={3}>
		<SectionGroup columns="2fr 3fr" collapseAt={1030} className="tenant-detail-columns" aria-busy="true">
			<TenantSettingsSkeleton />
			{(!may || ['Host', 'Connection', 'MailDomain'].some(resource => may(`/roster.${resource}Service/List`))) &&
				<SectionColumn className="tenant-detail-domains">
					{(['Hosts', 'Connections'] as const).map(label => {
						const shape = label === 'Hosts' ? 'portrait' : 'square'
						if (may && !may(`/roster.${label.slice(0, -1)}Service/List`)) return null
						return <Section key={label} className="card-grid-section tenant-directory-cards" data-card-shape={shape}>
							<SectionHeading title={label} actions={<Actions toolbar more={false} />} />
							<CardGrid label={label} count={0} busy fitColumns={cardColumns[shape]}>{null}</CardGrid>
						</Section>
					})}
					{(!may || may('/roster.MailDomainService/List')) && <ListSection label="Mail domains"
						header={<SectionHeading title="Mail domains" actions={<Actions toolbar more={false} />} />}>
						<LoadingTable selectable={false} columns={['Name', 'Provider', 'Description', 'Created']} widths={[208, 104, undefined, 160]} minimumWidth={572} rows={3} />
					</ListSection>}
				</SectionColumn>}
		</SectionGroup>
	</ScrollArea>
}

export function PageSkeleton({ at: screen, detail = false, may, titleTarget, actionTarget }: {
	at: Screen; detail?: boolean; may?: May | undefined; titleTarget?: HTMLElement | null; actionTarget?: HTMLElement | null
}): ReactNode {
	if (screen === 'you') return null
	const at = screen === 'operators' ? 'holders' : screen === 'operatorRoles' ? 'roles' : screen === 'operatorTrail' ? 'trail' : screen
	if (at === 'tenant') return <TenantSkeleton may={may} />
	if (at === 'holders' && detail) return <ScrollArea className="holder-detail-scroll" viewportClassName="holder-detail-viewport"
		contentClassName="holder-detail-content" scrollbarOffset={3}><HolderDetailSkeleton holder={undefined} /></ScrollArea>

	let content: ReactNode
	if (at === 'sites' && detail) {
		content = <ScrollArea className="site-detail-scroll" contentClassName="site-detail-content">
			<SectionGroup columns={siteDetailColumns} collapseAt={720} className="site-detail-columns" aria-busy="true">
				<ScrollArea className="site-detail-resources-scroll" contentClassName="site-detail-resources-content">
					<SectionColumn className="site-detail-resources">
						<LoadingSiteSection title="Teams" columns={['Team']} />
						<LoadingSiteSection title="Groups" columns={['Name']} />
						<LoadingSiteSection title="Roles" columns={['Name']} />
					</SectionColumn>
				</ScrollArea>
				<LoadingSiteSection title="Members" columns={['name', 'department', 'title', 'joined']} />
			</SectionGroup>
		</ScrollArea>
	} else if (at === 'groups' && detail) {
		content = <SectionGroup className="group-records" aria-busy="true">
			<ListSection label="Loading members">
				<LoadingTable columns={members.map(col => col.field)} widths={members.map(col => col.width)} />
			</ListSection>
			{(!may || may('/roster.GroupExposureService/List')) &&
				<ListSection label="Loading exposure" header={<SectionHeading title="Group exposure" titleAs="h5" />}>
					<LoadingTable columns={['Client ID', 'Added']} selectable={false} rows={3} />
				</ListSection>}
		</SectionGroup>
	} else if (at === 'roles' && detail) {
		content = <ScrollArea className="role-detail-scroll" contentClassName="role-detail-content">
			<SectionGroup columns={2} collapseAt={720} reverseOnCollapse className="role-detail-columns" aria-busy="true">
				<LoadingSection title="Bindings" columns={['Entity', 'Scope']} rows={6} />
				<LoadingSection title="Methods" columns={['Method']} rows={6} />
			</SectionGroup>
		</ScrollArea>
	} else {
		const selectable = at !== 'trail' && at !== 'access'
		const columns: ListColumn[] = detail ? members
			: screen === 'operators' ? [
				...(!may || may('/roster.EmailService/List') ? [operatorColumns.name, operatorColumns.email] : [{ ...operatorColumns.name, grow: true }]),
				operatorColumns.status,
				...(!may || may('/roster.HolderService/SignsIn') ? [operatorColumns.auth] : []),
				...(!may || may('/roster.BindingService/List') ? [operatorColumns.roles] : []),
				operatorColumns.created,
			] : at === 'holders' && may && !may('/roster.EmailService/List') ? namesOnly : fields[at]
		content = <ListSection label="Loading" noxScroll={screen === 'operators' || at === 'trail' || at === 'access'}>
			<LoadingTable selectable={selectable} columns={columns.map(col => col.field)}
				widths={columns.map(col => col.grow ? undefined : col.width)}
				minimumWidth={columns.reduce((sum, col) => sum + col.width, selectable ? 44 : 0)} />
		</ListSection>
	}
	return <>
		{titleTarget && detail && createPortal(at === 'sites'
			? <Skeleton variant="rect" width="100%" height={28} />
			: <Skeleton width={120} height={16} />, titleTarget)}
		{actionTarget && at !== 'trail' && at !== 'access' && at !== 'tenants' &&
			createPortal(<Actions toolbar add={at !== 'apps'} />, actionTarget)}
		{content}
	</>
}
