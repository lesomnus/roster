import { useId, useLayoutEffect, useRef, useState, type ComponentProps, type ReactNode, type RefObject } from 'react'
import { AnchoredMenu, Button, ButtonAnchor, FindBar, FindBarControls, FindBarIcon, FindBarInput, FindBarMessage, Form as NoxForm, FormField, MenuGroupLabel, MenuItem, MenuScrollArea, ThemeProvider, UIProvider, ValueMenu, useTheme, type ThemePreference } from '@lesomnus/nox'
import type { SignInControls } from '#lib/signin.js'
import './typography.css'
import styles from './presentation.module.css'

/** Nox supplies the field surface; native inputs still own values and validation. */
export function Field({ label, id, ...props }: ComponentProps<'input'> & { label: string }): ReactNode {
	const generated = useId()
	const at = id ?? generated
	return <FormField label={label} htmlFor={at}><input {...props} id={at} /></FormField>
}

export function ChoiceField({ label, id, ...props }: ComponentProps<'select'> & { label: string }): ReactNode {
	const generated = useId()
	const at = id ?? generated
	return <FormField label={label} htmlFor={at}><select {...props} id={at} /></FormField>
}

function SignInForm(props: ComponentProps<'form'>): ReactNode {
	return <NoxForm columns={1} {...props} />
}

export const signInControls: SignInControls = { Button, Anchor: ButtonAnchor, Form: SignInForm, Field }

export function AppUI({ children }: { children: ReactNode }): ReactNode {
	return <UIProvider><ThemeProvider defaultPreference="system">{children}</ThemeProvider></UIProvider>
}

export function ThemeChoice(): ReactNode {
	const { preference, setPreference } = useTheme()
	return <ValueMenu label="Appearance" value={preference} variant="compact" options={[
		{ value: 'system', label: 'System' },
		{ value: 'light', label: 'Light' },
		{ value: 'dark', label: 'Dark' },
	]} choose={(value) => setPreference(value as ThemePreference)} />
}

/** Native form behaviour with Nox layout; rows keep their existing submit handlers. */
export function Form({ columns = 1, ...props }: ComponentProps<'form'> & Pick<ComponentProps<typeof NoxForm>, 'columns'>): ReactNode {
	return <NoxForm columns={columns} {...props} />
}

/** Keep action errors close to the control without changing the layout. */
export function ErrorPopover({ anchor, message, onDismiss }: {
	anchor: HTMLElement | null
	message: string | null
	onDismiss: () => void
}): ReactNode {
	const id = useId()
	const messageId = `${id}-message`
	useLayoutEffect(() => {
		if (anchor === null || message === null) return
		const doc = anchor.ownerDocument
		const within = (target: EventTarget | null) => target instanceof Node
			&& (anchor.contains(target) || doc.getElementById(id)?.contains(target))
		const focusEntered = (event: FocusEvent) => { if (!within(event.target)) onDismiss() }
		const anchorBlurred = (event: FocusEvent) => { if (!within(event.relatedTarget)) onDismiss() }
		const originalDescription = anchor.getAttribute('aria-describedby')
		const description = [originalDescription, messageId].filter(Boolean).join(' ')
		const triggerClass = styles.errorTrigger!

		anchor.classList.add(triggerClass)
		anchor.setAttribute('aria-describedby', description)
		anchor.addEventListener('focusout', anchorBlurred)
		doc.addEventListener('focusin', focusEntered, true)
		doc.defaultView?.addEventListener('blur', onDismiss)
		return () => {
			anchor.classList.remove(triggerClass)
			anchor.removeEventListener('focusout', anchorBlurred)
			doc.removeEventListener('focusin', focusEntered, true)
			doc.defaultView?.removeEventListener('blur', onDismiss)
			if (anchor.getAttribute('aria-describedby') === description) {
				if (originalDescription === null) anchor.removeAttribute('aria-describedby')
				else anchor.setAttribute('aria-describedby', originalDescription)
			}
		}
	}, [anchor, message, onDismiss, id, messageId])

	if (anchor === null || message === null) return null
	return (
		<AnchoredMenu id={id} anchor={anchor} label="Error" role="dialog" autoFocus={false}
			className={styles.errorPopover!} close={onDismiss}>
			<MenuScrollArea scrollbarLabel="Scroll error message">
				<p id={messageId} className={styles.errorMessage} role="alert">{message}</p>
			</MenuScrollArea>
		</AnchoredMenu>
	)
}

export function SearchDialogChoices<Choice extends { value: string; label: string; disabled?: boolean }>({
	label, placeholder, search, query, onQueryChange, choices, recent, busy, disabled, loading, unavailable, onChoose,
}: {
	label: string
	placeholder: string
	search: RefObject<HTMLInputElement | null>
	query: string
	onQueryChange: (query: string) => void
	choices: readonly Choice[]
	recent: boolean
	busy: boolean
	disabled: boolean
	loading: boolean
	unavailable: string | undefined
	onChoose: (choice: Choice) => Promise<unknown>
}): ReactNode {
	const listId = useId()
	const saving = useRef(false)
	const [active, setActive] = useState<string>()
	const [failure, setFailure] = useState<{ anchor: HTMLElement; message: string } | null>(null)
	const selectable = choices.filter((choice) => !choice.disabled)
	const activeIndex = selectable.findIndex(({ value }) => value === active)
	const optionId = (value: string) => `${listId}-${value || 'none'}`

	async function choose(choice: Choice, anchor: HTMLElement) {
		if (busy || disabled || choice.disabled || saving.current) return
		saving.current = true
		setFailure(null)
		try {
			await onChoose(choice)
		} catch (error) {
			setFailure({ anchor, message: error instanceof Error ? error.message : 'Could not apply the selection.' })
		} finally {
			saving.current = false
		}
	}

	return <FindBar className="search-choice-dialog-picker" aria-label={`${label} choices`} aria-busy={busy}>
		<FindBarControls>
			<FindBarIcon />
			<FindBarInput ref={search} type="text" inputMode="search" role="combobox" aria-label={`Search ${label}`} placeholder={placeholder}
				aria-controls={listId} aria-expanded="true" aria-autocomplete="list" readOnly={busy}
				aria-activedescendant={activeIndex < 0 ? undefined : optionId(selectable[activeIndex]!.value)} value={query}
				onChange={(event) => { onQueryChange(event.currentTarget.value); setActive(undefined) }}
				onKeyDown={(event) => {
					if (busy || disabled || event.nativeEvent.isComposing || selectable.length === 0) return
					if (event.key === 'Enter') {
						event.preventDefault()
						void choose(selectable[Math.max(0, activeIndex)]!, event.currentTarget)
					}
					if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return
					event.preventDefault()
					const next = event.key === 'ArrowDown' ? (activeIndex + 1) % selectable.length
						: (activeIndex < 0 ? selectable.length - 1 : (activeIndex - 1 + selectable.length) % selectable.length)
					const value = selectable[next]!.value
					setActive(value)
					event.currentTarget.ownerDocument.getElementById(optionId(value))?.scrollIntoView({ block: 'nearest' })
				}} />
		</FindBarControls>
		<MenuScrollArea id={listId} role="listbox" aria-label={`${label} results`} viewportClassName="search-choice-dialog-results" scrollbarOffset={-5}>
			{recent && <MenuGroupLabel>Recently selected</MenuGroupLabel>}
			{choices.map((choice) => <MenuItem key={choice.value} id={optionId(choice.value)} type="button" role="option" tabIndex={-1}
				aria-selected={!choice.disabled && choice.value === active} disabled={busy || disabled || choice.disabled}
				onClick={(event) => void choose(choice, event.currentTarget)}>{choice.label}</MenuItem>)}
			{loading ? <FindBarMessage role="status">Loading…</FindBarMessage>
				: unavailable !== undefined ? <FindBarMessage role="status">{unavailable}</FindBarMessage>
					: choices.length === 0 && <FindBarMessage role="status">No matches</FindBarMessage>}
		</MenuScrollArea>
		<ErrorPopover anchor={failure?.anchor ?? null} message={failure?.message ?? null} onDismiss={() => setFailure(null)} />
	</FindBar>
}

export function Input({ label, ...props }: ComponentProps<'input'> & { label?: string }): ReactNode {
	return <Field label={label ?? props['aria-label'] ?? props.name?.replaceAll('_', ' ') ?? 'Value'} {...props} />
}

export function Choice(props: ComponentProps<'select'>): ReactNode {
	return <ChoiceField label={props['aria-label'] ?? props.name?.replaceAll('_', ' ') ?? 'Choose'} {...props} />
}

export function Textarea({ id, fullWidth = false, ...props }: ComponentProps<'textarea'> & { fullWidth?: boolean }): ReactNode {
	const generated = useId()
	const at = id ?? generated
	return <FormField label={props['aria-label'] ?? props.name ?? 'Value'} htmlFor={at} fullWidth={fullWidth}><textarea {...props} id={at} /></FormField>
}

export function RosterMark(): ReactNode {
	return <svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true"><path d="M3 3h7v7H3zm11 0h7v7h-7zM3 14h7v7H3zm11 0h7v7h-7z" fill="currentColor" /></svg>
}
