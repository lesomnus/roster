import { Button, Card, CardActions, Dialog, ScrollArea } from '@lesomnus/nox'
import { useId, useRef, useState, type ReactNode } from 'react'
import { ErrorPopover, Form } from './presentation.js'
import { said } from './tenant/parts.js'

export type DirectoryForm = {
	title: string
	fields: ReactNode
	submit: (data: FormData) => Promise<unknown>
	confirm?: string
	danger?: boolean
}

export type DirectoryPanel = { title: string; body: ReactNode }

export type DirectoryAction = { label: string; disabled: boolean; danger?: boolean; form: () => DirectoryForm }
export type DirectoryContent = (DirectoryForm | DirectoryPanel) & { actions?: readonly DirectoryAction[] }

export function useRecordDialog() {
	const [panel, setPanel] = useState<DirectoryContent>()
	const [open, setOpen] = useState(false)
	const [confirmation, setConfirmation] = useState<{ panel: DirectoryForm; state: 'open' | 'canceled' | 'saved' }>()
	const show = (content: DirectoryContent) => { setPanel(content); setOpen(true) }
	const dialogs = <>
		{panel !== undefined && <DirectoryDialog panel={panel} open={open} close={() => setOpen(false)} onClosed={() => setPanel(undefined)}
			onAction={(action) => setConfirmation({ panel: action.form(), state: 'open' })} />}
		{confirmation !== undefined && <DirectoryDialog panel={confirmation.panel} open={confirmation.state === 'open'}
			close={() => setConfirmation({ ...confirmation, state: 'canceled' })}
			onSaved={() => setConfirmation({ ...confirmation, state: 'saved' })}
			onClosed={() => {
				setConfirmation(undefined)
				if (confirmation.state === 'saved') setOpen(false)
			}} />}
	</>
	return { show, dialogs }
}

export function eraseAction(title: string, description: string, run: () => Promise<unknown>): DirectoryAction {
	return { label: 'Erase', disabled: false, danger: true, form: () => ({
		title, fields: <p>{description}</p>, danger: true, confirm: 'Erase', submit: run,
	}) }
}

function DirectoryDialog({ panel, open, close, onClosed, onSaved = close, onAction }: {
	panel: DirectoryContent
	open: boolean
	close: () => void
	onClosed: () => void
	onSaved?: () => void
	onAction?: (action: DirectoryAction) => void
}): ReactNode {
	const [pending, setPending] = useState(false)
	const [error, setError] = useState<string | null>(null)
	const first = useRef<HTMLElement>(null)
	const confirm = useRef<HTMLButtonElement>(null)
	const cancel = useRef<HTMLButtonElement>(null)
	const busy = useRef(false)
	const form = useId()
	const editing = 'submit' in panel
	const dismiss = () => { if (!busy.current) close() }
	const actions = panel.actions ?? []

	return <Dialog open={open} onClose={dismiss} onClosed={onClosed} dismissible={!pending} frame={false}
		initialFocus={editing && panel.danger ? cancel : first} aria-label={panel.title}>
		<Card title={panel.title} close={dismiss} closeLabel="Close" closeDisabled={pending} footer={editing || actions.length > 0 ? <CardActions>
			{actions.length > 0 && <div className="directory-dialog-leading-actions">
				{actions.map((action) => <Button key={action.label} type="button" className={action.danger ? 'danger' : ''}
					disabled={pending || action.disabled} onClick={() => onAction?.(action)}>{action.label}</Button>)}
			</div>}
			{editing && <>
				<Button ref={cancel} type="button" onClick={dismiss} disabled={pending}>Cancel</Button>
				<Button ref={confirm} type="submit" form={form} className={panel.danger ? 'danger' : ''} loading={pending}>{panel.confirm ?? 'Confirm'}</Button>
			</>}
		</CardActions> : undefined}>
			<ScrollArea className="directory-dialog-scroll" scrollbarLabel={`Scroll ${panel.title.toLowerCase()}`}>
				{editing ? <Form id={form} className="directory-form"
					ref={(node) => { first.current = node?.querySelector('input:not([type="hidden"]), select, textarea, button') ?? null }}
					onSubmit={async (event) => {
						event.preventDefault()
						if (busy.current) return
						const submitted = event.currentTarget
						busy.current = true
						setPending(true)
						setError(null)
						try {
							await panel.submit(new FormData(submitted))
							for (const input of submitted.querySelectorAll<HTMLInputElement>('input[type="password"]')) input.value = ''
							onSaved()
						} catch (failure) {
							setError(said(failure))
						} finally {
							busy.current = false
							setPending(false)
						}
					}}>{panel.fields}</Form> : panel.body}
			</ScrollArea>
			<ErrorPopover anchor={confirm.current} message={error} onDismiss={() => setError(null)} />
		</Card>
	</Dialog>
}
