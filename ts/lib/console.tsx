/**
 * The shell both consoles are drawn in: a sidebar, a main column, and the three
 * states a page is in before it has a screen to show.
 *
 * # Why this is here rather than twice
 *
 * `ts/lib/tenant/` already held the **screens** -- one tenant's rows drawn once,
 * because the two pages differ in who is calling and not in what a table of
 * holders looks like. The shell around them was the part that was still written
 * twice, and it is the part somebody changing the design touches first: the
 * sidebar, what a selected tab looks like, where the sign-out goes, what a page
 * says while it is loading.
 *
 * The page supplies its navigation and can add a full-width top bar aligned
 * with the workspace.
 *
 * # What it does not decide
 *
 * Which tabs there are, whether each is worth drawing, and what is under them.
 * Those are the page's, because they are the questions the two pages answer
 * differently -- and a shell that took a list of screens *and* decided which to
 * offer would be one place holding two pages' permissions.
 *
 * `ok: false` draws a tab disabled rather than hiding it, which both pages did
 * already and is deliberate: a person who cannot open a screen is better told it
 * exists than left wondering. It is never the decision -- the server refuses
 * either way, and a client that treated this as the rule would be one an altered
 * client could talk out of.
 *
 * @module
 */

import { ActionMenu, Button, PageToolbar, PageTransition, Popover, Section, SectionLayout, Skeleton, SkeletonGroup } from '@lesomnus/nox'
import { useState, type FocusEvent, type PointerEvent } from 'react'
import { RosterMark, ThemeChoice } from './presentation.js'

/** Tab is one entry in the sidebar. */
export interface Tab<T extends string> {
	/** The value the page switches on, and what the address bar carries. */
	at: T

	/** What a person reads. */
	name: string

	/** Whether this caller holds enough to open it. */
	ok: boolean

	/**
	 * Where this tab sits in the sidebar's shape, and nothing else if it is
	 * ordinary.
	 *
	 * `'group'` leaves space above it, so a long sidebar can be read in parts: a
	 * person who cannot see where one ends is a person reading a list.
	 *
	 * `'head'` marks the tenant at the start of its group. Every tab below it is that
	 * tenant's rows, so the thing that says which tenant is the thing you open to
	 * see the tenant itself. That is a screen like any other -- it has an `at`, it
	 * can be refused, it takes the selection -- so it is a `Tab` and not a second
	 * argument to [Console]. Only its drawing differs.
	 *
	 * 'footer' starts the group next to the profile button.
	 *
	 * One field rather than two booleans: a head is the start of a group, so
	 * `{head: true, group: false}` would be a state with nothing to mean.
	 */
	lead?: 'group' | 'head' | 'footer'
}

const contentWidth = 1400

/**
 * Console is the frame: the sidebar, and whatever the page put in the main
 * column.
 *
 * `title` is the heading over the sidebar, and says which **deployment** this is
 * rather than which tenant: the tenant is named by its own tab now, and a name in
 * both places is a name somebody has to keep in step.
 *
 * It is optional because the user console has nothing to put there. That page is
 * reached at the tenant's own host, so the tenant is the whole of what it is --
 * the head tab is the top of its sidebar, and a `roster` above it would be the
 * product's name where the reader wanted theirs.
 */
export function Console<T extends string>(props: {
	title?: string
	tabs: Tab<T>[]
	at: T
	onGo: (at: T) => void
	who: string
	onSignOut: () => void
	profileMenu?: { name: string; avatar: React.ReactNode }
	topbar?: React.ReactNode
	fillContent?: boolean
	children?: React.ReactNode
}): React.ReactNode {
	const Content = props.topbar === undefined ? 'div' : SkeletonGroup
	const selected = props.tabs.find(tab => tab.at === props.at)
	const tenant = props.tabs.find(tab => tab.lead === 'head')?.name
	return (
		<div className={props.fillContent ? 'console console-fill' : 'console'}>
			<nav className="console-navigation" aria-label="Main navigation">
				<header className="console-brand">
					<RosterMark />
					<h1 className="console-nav-text">{props.title ?? tenant ?? 'roster'}</h1>
				</header>
				{props.tabs.map(tab => (
					<NavigationButton key={tab.at} label={tab.name} disabled={!tab.ok} className={tab.lead ?? ''}
						aria-current={tab.at === props.at ? 'page' : undefined} onClick={() => props.onGo(tab.at)}>
						<NavIcon name={tab.at} />
					</NavigationButton>
				))}
				{props.profileMenu ? <NavigationAvatar label={props.who} name={props.profileMenu.name} image={props.profileMenu.avatar} onSignOut={props.onSignOut} /> : <>
					<NavigationAvatar label={props.who} />
					<NavigationButton label="sign out" onClick={props.onSignOut}><SignOutIcon size={20} /></NavigationButton>
				</>}
			</nav>
			<main className={props.topbar === undefined ? 'console-workspace' : 'console-workspace has-topbar'}>
				{props.topbar === undefined ? (
					<PageToolbar className="console-toolbar" actions={<ThemeChoice />}>
						<div className="console-location"><span>{props.title ? 'roster' : 'Workspace'}<span aria-hidden="true"> / </span>{tenant ?? 'Overview'}</span><strong>{selected?.name ?? 'Overview'}</strong></div>
					</PageToolbar>
				) : (
					<header className="console-topbar">
						<SectionLayout maxWidth={contentWidth}>{props.topbar}</SectionLayout>
					</header>
				)}
				<PageTransition as={Content} name="console" className="console-content">
					<SectionLayout maxWidth={contentWidth}>{props.children}</SectionLayout>
				</PageTransition>
			</main>
		</div>
	)

}

function useNavigationHint<Element extends HTMLElement>(label: string) {
	const [anchor, setAnchor] = useState<Element | null>(null)
	const [open, setOpen] = useState(false)
	const close = () => setOpen(false)
	return {
		trigger: {
			ref: setAnchor,
			onPointerEnter: (event: PointerEvent<Element>) => { if (event.pointerType !== 'touch') setOpen(true) },
			onPointerLeave: close,
			onFocus: (event: FocusEvent<Element>) => { if (event.currentTarget.matches(':focus-visible')) setOpen(true) },
			onBlur: close,
		},
		close,
		popover: label !== '' && <Popover anchor={anchor} open={open} onOpenChange={setOpen} placement="right"
			content={<span className="console-nav-hint-label">{label}</span>} />,
	}
}

function NavigationButton({ label, className = '', children, onClick, ...props }: { label: string } &
	Pick<React.ComponentProps<typeof Button>, 'aria-current' | 'className' | 'children' | 'onClick' | 'disabled'>): React.ReactNode {
	const hint = useNavigationHint<HTMLButtonElement>(label)
	return (
		<>
			<Button {...props} {...hint.trigger} type="button" className={`console-nav-button ${className}`}
				onClick={(event) => { hint.close(); return onClick?.(event) }}>
				{children}
				<span className="console-nav-text">{label}</span>
			</Button>
			{hint.popover}
		</>
	)
}

function SignOutIcon({ size }: { size: number }) {
	return <svg viewBox="0 0 24 24" width={size} height={size} fill="none" stroke="currentColor" strokeWidth="1.5"
		aria-hidden="true"><path d="M10 5H5v14h5m5-12 5 5-5 5M9 12h11" /></svg>
}

function NavigationAvatar({ label, image, name = '', onSignOut }: { label: string; image?: React.ReactNode; name?: string; onSignOut?: () => void }): React.ReactNode {
	const hint = useNavigationHint<HTMLDivElement>(label)
	const [open, setOpen] = useState(false)
	const avatar = <span className="console-avatar">
		{image}
		<span className="who console-nav-text">{label}</span>
	</span>
	return <div {...hint.trigger} className="console-nav-footer-start">
		{onSignOut ? <ActionMenu label={label ? `Profile · ${label}` : 'Profile'}
			triggerClassName="console-nav-button" triggerContent={avatar}
			header={<div className="console-profile-header">
				{label && <div className="console-profile-summary">
					<span className="console-avatar">{image}</span>
					<div>
						<strong title={name || `@${label}`}>{name || `@${label}`}</strong>
						{name && <small title={`@${label}`}>@{label}</small>}
					</div>
				</div>}
				<ThemeChoice segmented />
			</div>}
			placement={window.matchMedia('(max-width: 720px)').matches ? 'below' : 'right'}
			open={open} onOpenChange={next => { hint.close(); setOpen(next) }}
			items={[{ label: 'Sign out', icon: <SignOutIcon size={16} />, run: onSignOut }]} /> : avatar}
		{!open && hint.popover}
	</div>
}

/** Loading is what a page shows while it is finding out who is asking. */
export function Loading(): React.ReactNode {
	return <main className="loading"><Skeleton width="100%" height={96} /><p>Loading your workspace</p></main>
}

/**
 * Broken is a page that could not find out who is asking, and the way out.
 *
 * The sign-out is the whole point of it: the usual reason to be here is a session
 * that is no longer one, and a page with the error and no button is a person
 * reloading forever.
 */
export function Broken(props: { at: unknown; onSignOut: () => void }): React.ReactNode {
	return (
		<main className="error">
			<p>{props.at instanceof Error ? props.at.message : 'no'}</p>
			<Button onClick={props.onSignOut}>sign out</Button>
		</main>
	)
}

/**
 * You is what this caller may call, which is the union the server enforces.
 *
 * One screen for both pages, and the sentence that differs between them is not
 * about the page: the second note is where the user console said that a credential
 * can call less than its holder, which is true of an operator's too and had only
 * been written on one of them.
 */
export function You(props: { methods: string[]; note?: React.ReactNode }): React.ReactNode {
	return (
		<Section>
			<h2>you</h2>
			<ul className="methods">
				{props.methods.map((m) => (
					<li key={m}>
						<code>{m}</code>
					</li>
				))}
			</ul>
			<p className="note">
				Patterns, not every RPC written out. <code>/roster.*/*</code> is
				everything roster serves, now and after an upgrade — which is why it is
				a pattern and not a list somebody has to keep in step.
			</p>
			<p className="note">
				Narrowed to what this <em>credential</em> may do, not only to what you
				may: a key or a delegation can call less than its holder.
			</p>
			{props.note}
		</Section>
	)
}

/** Failed is a read that did not answer, drawn where the read was. */
export function Failed(props: { at: unknown }): React.ReactNode {
	return <p className="error">{props.at instanceof Error ? props.at.message : 'no'}</p>
}

export function NavIcon({ name }: { name: string }): React.ReactNode {
	const paths: Record<string, string> = {
		operators: 'M9 12a4 4 0 1 0 0-8 4 4 0 1 0 0 8M2 21v-2a7 7 0 0 1 11-5.7M18 11l4 2v3q0 3-4 5-4-2-4-5v-3z',
		operatorRoles: 'M12 3 3 7v6c0 5 9 9 9 9s9-4 9-9V7zM12 9v7m-3.5-3.5h7',
		operatorTrail: 'M3 12a9 9 0 1 1 2 6M3 6v6h6M12 7v5l4 2',
		tenants: 'M3 3h7v7H3zm11 0h7v7h-7zM3 14h7v7H3zm11 0h7v7h-7z',
		tenant: 'M4 21V7l8-4 8 4v14M9 21v-5h6v5M8 8h1m6 0h1M8 12h1m6 0h1',
		holders: 'M15 20v-2a5 5 0 0 0-10 0v2m15 0v-2a5 5 0 0 0-3-4M10 4a4 4 0 1 0 0 8 4 4 0 0 0 0-8m7 0a4 4 0 0 1 0 8',
		hosts: 'M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M3 12h18M12 3c-5 5-5 13 0 18 5-5 5-13 0-18',
		connections: 'm9 15 6-6m-8 4-2 2a4 4 0 0 0 6 6l3-3m-4-12 3-3a4 4 0 0 1 6 6l-2 2',
		maildomains: 'M3 6h18v13H3zM3 6l9 7 9-7',
		apps: 'M4 4h6v6H4zm10 0h6v6h-6zM4 14h6v6H4zm10 0h6v6h-6z',
		sites: 'M4 21V5h10v16m0-11h6v11M7 9h4m-4 4h4m-4 4h4M2 21h20',
		teams: 'M12 11v4m-7 0h14M5 15v2m7-2v2m7-2v2M10 5h4v6h-4zM3 17h4v4H3zm7 0h4v4h-4zm7 0h4v4h-4z',
		groups: 'M3 8h7l2 3h9v10H3zM3 8V4h7l2 3h9v4',
		roles: 'M12 3 3 7v6c0 5 9 9 9 9s9-4 9-9V7zM8 12l3 3 5-6',
		access: 'M2 12Q12 -3 22 12Q12 27 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0',
		trail: 'M5 3h14v18H5zM8 8h8m-8 4h8m-8 4h5',
		you: 'M19 21a7 7 0 0 0-14 0M12 3a4 4 0 1 0 0 8 4 4 0 0 0 0-8',
	}
	return <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d={paths[name] ?? paths.apps} /></svg>
}
