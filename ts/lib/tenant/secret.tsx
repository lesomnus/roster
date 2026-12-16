/**
 * A connection's client secret, as both consoles take it.
 *
 * # What the page holds of it
 *
 * Nothing it does not have to, for no longer than it has to. The field is an
 * uncontrolled password input inside the form: its value is in the DOM and in
 * the `FormData` read at the submit, and never in React's state, a URL, or a
 * prop. The bytes go into the request of `useCall`'s `call`, which keeps
 * nothing of what it was called with -- its state is the answer, and payday's
 * `Queries.call` keeps neither the request nor a retry of it (`Queries.send`,
 * which would keep a write on disk, refuses one that sets a secret). What
 * comes back is the row, which the server answers with the secret cleared.
 * Each form is unmounted or reset once the write lands; refused, it keeps what
 * was typed, so it can be corrected and sent again.
 *
 * And never filled in from the row: no read answers the secret, so a row that
 * keeps one says so, `roster:kept`, and the field's placeholder says it.
 *
 * @module
 */

import type { ReactNode } from 'react'

import { Input } from '#lib/presentation.js'

/** KEPT is what `secret_ref` says of a connection that keeps its secret (`rstr.SecretKept`). */
export const KEPT = 'roster:kept'

/**
 * secretOf is what was typed in the form's `secret` field, as the bytes the
 * wire carries, to spread into a request -- or nothing where it was left
 * empty, which is not sent, and so changes nothing.
 *
 * Not trimmed: a space or a line end at either side is refused by the server,
 * which says so without repeating the secret, and the refusal is shown where
 * the form's refusals are. A secret trimmed here would be one the provider
 * does not know.
 */
export function secretOf(data: FormData): { secret?: Uint8Array } {
	const v = data.get('secret')
	if (typeof v !== 'string' || v === '') return {}

	return { secret: new TextEncoder().encode(v) }
}

/** secretSaid is a row's `secret_ref` as a column says it: kept, the reference, or nothing. */
export function secretSaid(ref: string): string {
	return ref === KEPT ? 'kept' : ref
}

/**
 * SecretField is the client secret, typed and never filled in. Where the row
 * keeps one, the placeholder says so, and that typing another replaces it.
 */
export function SecretField(props: { secretRef: string; label?: string }): ReactNode {
	return (
		<Input
			name="secret"
			label={props.label ?? 'client secret'}
			type="password"
			autoComplete="new-password"
			spellCheck={false}
			placeholder={props.secretRef === KEPT ? 'one is kept; typing another replaces it' : 'left empty, none is sent'}
		/>
	)
}
