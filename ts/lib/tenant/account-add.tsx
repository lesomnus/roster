import { Avatar, Button, Card, CardActions, Dialog, ScrollArea, SlidingPage, SlidingPages } from '@lesomnus/nox'
import { useRouter } from '@tanstack/react-router'
import { useEffect, useRef, useState, type ReactNode } from 'react'

// See social-icons/README.md for the original assets.
import github from './social-icons/github.svg'
import x from './social-icons/x.svg'
import instagram from './social-icons/instagram.webp'
import bluesky from './social-icons/bluesky.png'
import threads from './social-icons/threads.svg'
import youtube from './social-icons/youtube.png'
import gitlab from './social-icons/gitlab.png'
import reddit from './social-icons/reddit.png'

const services = [
	{ name: 'GitHub', icon: github, monochrome: true, label: 'Username', url: 'https://github.com/' },
	{ name: 'X', icon: x, monochrome: true, label: 'Username', url: 'https://x.com/' },
	{ name: 'Instagram', icon: instagram, label: 'Username', url: 'https://www.instagram.com/' },
	{ name: 'Bluesky', icon: bluesky, label: 'Handle', url: 'https://bsky.app/profile/' },
	{ name: 'Threads', icon: threads, monochrome: true, label: 'Username', url: 'https://www.threads.com/@' },
	{ name: 'YouTube', icon: youtube, label: 'Handle', url: 'https://www.youtube.com/@' },
	{ name: 'GitLab', icon: gitlab, label: 'Username', url: 'https://gitlab.com/' },
	{ name: 'Reddit', icon: reddit, label: 'Username', url: 'https://www.reddit.com/user/' },
]

function servicePreset(service: string) {
	const key = service.trim().toLowerCase()
	return services.find(item => item.name.toLowerCase() === key)
}

export function AccountLogo({ service }: { service: string }) {
	const preset = servicePreset(service)
	if (!preset) return <Avatar name={service} size={20} aria-hidden="true" />
	return preset.monochrome ? <span aria-hidden="true" className="connection-issuer-logo"
		style={{ background: 'currentColor', mask: `url("${preset.icon}") center / contain no-repeat` }} />
		: <img className="connection-issuer-logo" src={preset.icon} alt="" />
}

export function accountHandleLabel(service: string) {
	return servicePreset(service)?.label ?? 'Handle'
}

export function profileUrl(service: string, handle: string) {
	const preset = services.find(item => item.name === service)
	const user = handle.trim().replace(/^@/, '')
	return preset && /^[\p{L}\p{N}_-][\p{L}\p{N}_.-]*$/u.test(user) ? preset.url + encodeURIComponent(user) : ''
}

export function AccountAdd({ open, close, onClosed, choose, children, actions }: {
	open: boolean
	close(): void
	onClosed(): void
	choose(service: string): void
	children: ReactNode
	actions: ReactNode
}) {
	const { history } = useRouter()
	const [page, setPage] = useState('services')
	const first = useRef<HTMLButtonElement>(null)
	const pages = useRef<HTMLDivElement>(null)
	const viewport = useRef<HTMLDivElement>(null)
	useEffect(() => {
		if (!open) return
		viewport.current?.scrollTo({ top: 0, behavior: 'instant' })
		const service = pages.current?.querySelector<HTMLInputElement>('input[name="service"]')
		const handle = pages.current?.querySelector<HTMLInputElement>('input[name="handle"]')
		const target = page === 'services' ? first.current : service?.value ? handle : service
		target?.focus({ preventScroll: true })
	}, [open, page])

	function select(service: string) {
		choose(service)
		setPage('form')
	}

	return <Dialog open={open} onClose={close} onClosed={onClosed} initialFocus={first} frame={false}
		aria-label="Add account" className="connection-wizard-dialog">
		<Card fill style={{ height: 'min(360px, calc(100dvh - 4 * var(--ui-space)))' }}
			title="Add account" close={close} closeLabel="Close" footer={page === 'form' && <CardActions>
				<Button type="button" className="connection-wizard-back" onClick={() => setPage('services')}>Back</Button>
				{actions}
			</CardActions>}>
			<ScrollArea viewportRef={viewport} scrollbarLabel="Scroll add account">
				<SlidingPages ref={pages} value={page} onValueChange={setPage} history={history}
					focusOnChange={false} className="connection-wizard">
					<SlidingPage value="services" aria-label="Choose a service">
						<div className="connection-wizard-providers">
							{services.map(({ name }, index) => <Button key={name} type="button"
								ref={index === 0 ? first : null} onClick={() => select(name)}>
								<AccountLogo service={name} />
								{name}
							</Button>)}
							<Button type="button" onClick={() => select('')}>
								<svg className="connection-issuer-logo" viewBox="0 0 24 24" fill="none" stroke="currentColor"
									strokeWidth="2" strokeLinecap="round" aria-hidden="true">
									<path d="M3 6h4m4 0h10M3 12h10m4 0h4M3 18h4m4 0h10" />
									<circle cx="9" cy="6" r="2" /><circle cx="15" cy="12" r="2" /><circle cx="9" cy="18" r="2" />
								</svg>
								Custom
							</Button>
						</div>
					</SlidingPage>
					<SlidingPage value="form" aria-label="Account details">{children}</SlidingPage>
				</SlidingPages>
			</ScrollArea>
		</Card>
	</Dialog>
}
