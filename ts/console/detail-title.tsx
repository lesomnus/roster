import { Button, Card, CardActions, Dialog, ScrollArea } from '@lesomnus/nox'
import { useId, useRef, useState } from 'react'
import type { Timestamp } from '@bufbuild/protobuf/wkt'
import { ErrorPopover, Form, Input, Textarea } from '#lib/presentation.js'
import { said } from '#lib/tenant/parts.js'

type Details = { name: string; desc: string; dateUpdated?: Timestamp | undefined }

export function DetailTitle({ kind, resource, canEdit, saving, onSave }: {
	kind: 'Site' | 'Role'
	resource: Details & { alias: string }
	canEdit: boolean
	saving: boolean
	onSave: (details: Details & { dateUpdated: Timestamp }) => Promise<unknown>
}) {
	const formId = useId()
	const nameInput = useRef<HTMLInputElement>(null)
	const save = useRef<HTMLButtonElement>(null)
	const [open, setOpen] = useState(false)
	const [draft, setDraft] = useState(resource.name)
	const [desc, setDesc] = useState(resource.desc)
	const [original, setOriginal] = useState(resource)
	const [error, setError] = useState<string | null>(null)
	const version = original.dateUpdated
	const editable = canEdit && version !== undefined
	const title = editable ? `Edit ${kind.toLowerCase()}` : `${kind} details`
	const label = resource.name || resource.alias
	const name = draft.trim()
	const dirty = name !== original.name || desc !== original.desc
	const close = () => setOpen(false)

	return <>
		<h1 className="detail-title" aria-label={label}>
			<Button type="button" className="detail-title-button" aria-haspopup="dialog" title={label}
				onClick={() => {
					setDraft(resource.name)
					setDesc(resource.desc)
					setOriginal(resource)
					setError(null)
					setOpen(true)
				}}>
				<span>{label}</span>
			</Button>
		</h1>
		<Dialog open={open} onClose={close} initialFocus={nameInput} dismissible={!saving} frame={false} aria-label={title}>
			<Card title={title} close={close} closeLabel="Close" closeDisabled={saving} footer={
				<CardActions>
					<Button type="button" onClick={close} disabled={saving}>{editable ? 'Cancel' : 'Close'}</Button>
					{editable && <Button ref={save} type="submit" form={formId} loading={saving} disabled={!dirty}>Save</Button>}
				</CardActions>
			}>
				<ScrollArea scrollbarLabel={`Scroll ${kind.toLowerCase()} details form`}>
					<Form id={formId} className="detail-edit-form" onSubmit={async event => {
						event.preventDefault()
						if (!editable || saving || !dirty) return
						if (Array.from(name).length > 256) {
							setError('Use at most 256 characters.')
							return
						}
						setError(null)
						try {
							await onSave({ name, desc, dateUpdated: version })
							close()
						} catch (failure) {
							setError(said(failure))
						}
					}}>
						<Input ref={nameInput} name="name" label="Name" value={draft} readOnly={!editable || saving}
							onChange={event => { setDraft(event.currentTarget.value); setError(null) }} />
						<Input name="alias" label="Alias" value={original.alias} readOnly />
						<Textarea name="desc" aria-label="Description" rows={3} value={desc} readOnly={kind === 'Site' || !editable || saving}
							onChange={event => { setDesc(event.currentTarget.value); setError(null) }} />
					</Form>
				</ScrollArea>
				<ErrorPopover anchor={save.current} message={error} onDismiss={() => setError(null)} />
			</Card>
		</Dialog>
	</>
}
