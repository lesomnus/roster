/**
 * What a key may do, in the words a page says it in: the account app's, of a
 * key somebody is approving and of the keys they hold, and the admin and user
 * consoles', of somebody else's. Written once, because they are one fact, and a
 * page that said it another way would be approving, or administering, something
 * else.
 *
 * @module
 */

/** terminalSignIn is a key its person's own sign-in at a terminal made (`ApiKey.sign_in`), as a list marks it. */
export const terminalSignIn = 'a sign-in at a terminal'

const words = {
	you: { are: 'you are', object: 'you', can: 'you can' },
	them: { are: 'they are', object: 'them', can: 'they can' },
}

/**
 * keyAllows is what is said of what a key may do, before the methods it names,
 * and '' where they say it alone.
 *
 * Three, since the same empty list is two things. A sign-in that names nothing
 * is its person at an app that takes it so (`relying.Api`), and any other key
 * that names nothing opens nothing there. `app` is the app's alias, '' for a
 * key of roster's own, where a key that names nothing opens nothing whichever
 * it is.
 */
export function keyAllows(v: { signIn: boolean; methods: string[]; app: string }, who: keyof typeof words): string {
	const { are, object, can } = words[who]
	if (v.methods.length > 0) return v.signIn ? `signed in as ${object}, and only for` : ''
	if (!v.signIn || v.app === '') return `nothing at ${v.app || 'roster'}: the key allows nothing there, and says who ${are}`

	return `it names nothing: ${v.app} is told it is ${object}, signed in there, and may let it do what ${can}`
}
