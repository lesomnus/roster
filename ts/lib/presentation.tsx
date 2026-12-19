import { useId, useLayoutEffect, useState, type ComponentProps, type ReactNode } from 'react'
import { AnchoredMenu, Button, ButtonAnchor, SearchChoiceList, type SearchChoiceListProps, type ValueOption, Form as NoxForm, FormField, MenuScrollArea, SegmentedControl, ThemeProvider, UIProvider, ValueMenu, useTheme, type ThemePreference } from '@lesomnus/nox'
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

export function ThemeChoice({ segmented = false }: { segmented?: boolean }): ReactNode {
	const { preference, setPreference } = useTheme()
	const options = [
		{ value: 'system', label: 'System' },
		{ value: 'light', label: 'Light' },
		{ value: 'dark', label: 'Dark' },
	]
	const choose = (value: string) => setPreference(value as ThemePreference)
	return segmented
		? <SegmentedControl label="Appearance" value={preference} options={options} size="compact" onChange={choose} />
		: <ValueMenu label="Appearance" value={preference} variant="compact" options={options} choose={choose} />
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

export function SearchDialogChoices<T extends ValueOption>(props: SearchChoiceListProps<T>): ReactNode {
	const [failure, setFailure] = useState<{ anchor: HTMLElement; message: string } | null>(null)
	return <>
		<SearchChoiceList {...props} onError={(error, anchor) => setFailure({
			anchor, message: error instanceof Error ? error.message : 'Could not apply the selection.',
		})} />
		<ErrorPopover anchor={failure?.anchor ?? null} message={failure?.message ?? null} onDismiss={() => setFailure(null)} />
	</>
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
