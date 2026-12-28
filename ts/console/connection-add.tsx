import { Button, Card, CardActions, Dialog, ScrollArea, SlidingPage, SlidingPages } from '@lesomnus/nox'
import { useLocation, useRouter } from '@tanstack/react-router'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'

import { ErrorPopover, Form, Input } from '#lib/presentation.js'
import { said } from '#lib/tenant/parts.js'
import { DirectoryAddButton } from './directory.js'
import { IssuerLogo } from './issuer-logo.js'

const presets = {
	google: { label: 'Google', issuer: 'https://accounts.google.com', scopes: 'email', subjectClaim: '' },
	github: { label: 'GitHub', issuer: 'https://github.com', scopes: '', subjectClaim: '' },
	entra: { label: 'Entra', issuer: 'https://login.microsoftonline.com', scopes: 'profile email', subjectClaim: 'oid' },
} as const

type Preset = keyof typeof presets
type Page = 'providers' | 'directory' | 'form'
const providerKeys = Object.keys(presets) as Preset[]
const directoryPattern = String.raw`[A-Za-z0-9]+(?:[.\x2D][A-Za-z0-9]+)*`
const title = 'Add provider'

export type ConnectionDraft = {
	name: Preset | undefined
	issuer: string
	onIssuerChange: (value: string) => void
	scopes: string
	subjectClaim: string
}

type AddForm = { fields: (draft: ConnectionDraft) => ReactNode; submit: (data: FormData) => Promise<unknown> }

export function ConnectionAdd({ enabled, ...form }: AddForm & { enabled: boolean }): ReactNode {
	const [state, setState] = useState<'closed' | 'open' | 'closing'>('closed')

	return <>
		<DirectoryAddButton label={title} disabled={!enabled} onClick={() => setState('open')} />
		{state !== 'closed' && <ConnectionWizard {...form} open={state === 'open'}
			close={() => setState('closing')} onClosed={() => setState('closed')} />}
	</>
}

function ConnectionWizard({ fields, submit, open, close, onClosed }: AddForm & {
	open: boolean
	close: () => void
	onClosed: () => void
}): ReactNode {
	const id = useId()
	const pages = useRef<HTMLDivElement>(null)
	const viewport = useRef<HTMLDivElement>(null)
	const first = useRef<HTMLButtonElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const busy = useRef(false)
	const { history } = useRouter()
	const href = useLocation({ select: (location) => location.href })
	const [origin] = useState(href)
	const [page, setPage] = useState<Page>('providers')
	const [preset, setPreset] = useState<Preset>()
	const [directory, setDirectory] = useState('')
	const [issuerOverride, setIssuerOverride] = useState<string>()
	const [pending, setPending] = useState(false)
	const [error, setError] = useState<string | null>(null)

	useEffect(() => {
		if (!open) return
		viewport.current?.scrollTo({ top: 0, behavior: 'instant' })
		const input = pages.current?.querySelector<HTMLElement>('[data-sliding-page][data-active] input:not([type="hidden"])')
		const focus = page === 'providers' ? first.current : input
		focus?.focus({ preventScroll: true })
	}, [open, page])

	useEffect(() => {
		if (open && href !== origin) close()
	}, [close, href, open, origin])

	function show(next: Page) {
		setError(null)
		setPage(next)
	}

	function choose(provider?: Preset) {
		if (provider !== preset) {
			setPreset(provider)
			setDirectory('')
			setIssuerOverride(undefined)
		}
		show(provider === 'entra' ? 'directory' : 'form')
	}

	async function save(form: HTMLFormElement) {
		if (busy.current) return
		busy.current = true
		setPending(true)
		setError(null)
		try {
			await submit(new FormData(form))
			// The closing dialog stays mounted through the exit animation.
			const secret = form.querySelector<HTMLInputElement>('input[name="secret"]')
			if (secret) secret.value = ''
			close()
		} catch (failure) {
			setError(said(failure))
		} finally {
			busy.current = false
			setPending(false)
		}
	}

	const config = preset === undefined ? undefined : presets[preset]
	const issuer = preset === 'entra'
		? `${presets.entra.issuer}/${directory.toLowerCase()}/v2.0`
		: config?.issuer ?? ''
	const previous = page === 'form' && preset === 'entra' ? 'directory' : 'providers'
	const dismiss = () => { if (!busy.current) close() }

	return <Dialog open={open} onClose={dismiss} onClosed={onClosed} dismissible={!pending}
		initialFocus={first} frame={false} aria-label={title} className="connection-wizard-dialog">
		<Card fill style={{ height: 'min(460px, calc(100dvh - 4 * var(--ui-space)))' }}
			title={title} close={dismiss} closeLabel="Close" closeDisabled={pending} footer={page !== 'providers' && <CardActions>
				<Button type="button" className="connection-wizard-back" disabled={pending} onClick={() => show(previous)}>Back</Button>
				{page === 'form' && preset === undefined && <Button type="button" disabled={pending} onClick={dismiss}>Cancel</Button>}
				<Button ref={confirm} type="submit" form={`${id}-${page}`} loading={pending}>{page === 'form' ? 'Confirm' : 'Next'}</Button>
			</CardActions>}>
			<ScrollArea viewportRef={viewport} scrollbarLabel="Scroll add provider">
				<SlidingPages ref={pages} value={page} onValueChange={(next) => show(next as Page)} history={history}
					focusOnChange={false} className="connection-wizard">
					<SlidingPage value="providers" aria-label="Choose a provider">
						<div className="connection-wizard-providers">
							{providerKeys.map((key, index) => <Button key={key} ref={index === 0 ? first : null} type="button" disabled={pending}
								onClick={() => choose(key)}>
								<IssuerLogo issuer={presets[key].issuer} />
								{presets[key].label}
							</Button>)}
							<Button type="button" disabled={pending} onClick={() => choose()}>
								<svg className="connection-issuer-logo" viewBox="0 0 24 24" fill="none" stroke="currentColor"
									strokeWidth="2" strokeLinecap="round" aria-hidden="true">
									<path d="M3 6h4m4 0h10M3 12h10m4 0h4M3 18h4m4 0h10" />
									<circle cx="9" cy="6" r="2" /><circle cx="15" cy="12" r="2" /><circle cx="9" cy="18" r="2" />
								</svg>
								Custom
							</Button>
						</div>
					</SlidingPage>
					<SlidingPage value="directory" aria-label="Entra directory">
						<Form id={`${id}-directory`} className="directory-form" onSubmit={(event) => {
							event.preventDefault()
							show('form')
						}}>
							<Input name="directory" label="Directory (tenant) ID or domain" required pattern={directoryPattern}
								value={directory} onChange={(event) => {
									setDirectory(event.currentTarget.value)
									setIssuerOverride(undefined)
								}} />
						</Form>
					</SlidingPage>
					<SlidingPage value="form" aria-label={config === undefined ? 'Custom provider' : `${config.label} provider`}>
						<Form key={preset ?? 'custom'} id={`${id}-form`} className="directory-form" onSubmit={(event) => {
							event.preventDefault()
							void save(event.currentTarget)
						}}>{fields({
							name: preset,
							issuer: issuerOverride ?? issuer,
							onIssuerChange: setIssuerOverride,
							scopes: config?.scopes ?? '',
							subjectClaim: config?.subjectClaim ?? '',
						})}</Form>
					</SlidingPage>
				</SlidingPages>
			</ScrollArea>
			<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
		</Card>
	</Dialog>
}
