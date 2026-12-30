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
 * mayCall is what a key asked for may do, in the words it is approved in.
 *
 * Three, since the same empty list is two things. A sign-in that names nothing
 * is its person at an app that takes it so (`relying.Api`), and any other key
 * that names nothing opens nothing there; approving the first in the second's
 * words is approving something else. Which it is comes from the answer alone:
 * this page does not guess it from who might have asked.
 */
export function mayCall(v: Asked): string {
	const methods = v.methods.join(', ')
	if (v.sign_in !== true) {
		return methods !== '' ? methods : `nothing at ${v.app}: the key allows nothing there, and says who you are`
	}
	if (methods !== '') return `signed in as you, and only for ${methods}`

	return `it names nothing: ${v.app} is told it is you, signed in there, and may let it do what you can`
}

/** ending is when the key asked for stops, *sign out everywhere* among it for a sign-in alone. */
export function ending(v: Asked): string {
	const at = v.date_expired === undefined ? '' : new Date(v.date_expired).toLocaleString()
	if (v.sign_in !== true) return at !== '' ? at : 'never: it works until you revoke it'

	return at !== '' ? `${at}, or when you sign out everywhere` : 'when you revoke it, or sign out everywhere'
}
