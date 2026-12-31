import { keyAllows } from '#lib/key-words.js'

/** Asked is what `/device/pending` answers of a code: what somebody is asked to approve. */
export type Asked = {
	name: string
	app: string
	methods: string[]
	sign_in?: boolean
	scope?: string
	date_expired?: string
	delegate?: boolean
	life?: number
}

/**
 * mayCall is what a key asked for may do, in the words it is approved in
 * ([keyAllows]): approving a sign-in that names nothing in the words of any
 * other key that does is approving something else. Which it is comes from the
 * answer alone: this page does not guess it from who might have asked.
 */
export function mayCall(v: Asked): string {
	const said = keyAllows({ signIn: v.sign_in === true, methods: v.methods, app: v.app }, 'you')

	return [said, v.methods.join(', ')].filter((v) => v !== '').join(' ')
}

/** ending is when the key asked for stops, *sign out everywhere* among it for a sign-in alone. */
export function ending(v: Asked): string {
	const at = v.date_expired === undefined ? '' : new Date(v.date_expired).toLocaleString()
	if (v.sign_in !== true) return at !== '' ? at : 'never: it works until you revoke it'

	return at !== '' ? `${at}, or when you sign out everywhere` : 'when you revoke it, or sign out everywhere'
}
