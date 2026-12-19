import type { MouseEvent } from 'react'

function shiftOnly(event: MouseEvent) {
	return event.button === 0 && event.shiftKey && !event.ctrlKey && !event.metaKey && !event.altKey
}

/** Intercept Shift+click before a nested link navigates or opens a new window. */
export function filterCell(apply: () => void) {
	return {
		onMouseDownCapture(event: MouseEvent) {
			if (shiftOnly(event)) event.preventDefault()
		},
		onClickCapture(event: MouseEvent) {
			if (!shiftOnly(event)) return
			event.preventDefault()
			event.stopPropagation()
			apply()
		},
	}
}
