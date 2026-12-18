import type React from 'react'

/**
 * Recovery codes, as every page of roster's that draws one says them: a set
 * of ten a person keeps where their tenant says `recovery_codes`, each good
 * once in place of a second factor (`docs/login.md` § *Recovery codes*).
 *
 * Three pages draw them -- `#lib/signin.tsx`, the front doors' second form,
 * `#lib/second.tsx`, the consoles', and the account page, where a set is made
 * -- and one person meets all three, so the sentences are here once, as
 * `#lib/setup.tsx` holds the set-up's. The forms around them are each page's
 * own controls.
 *
 * A set is also handed in a sign-in that sets an authenticator app up, where
 * the tenant lets its people keep one: the front doors' and the consoles'
 * sign-ins show it, with [replaced] and [keptThem], once the app's first code
 * is right and before the page goes on.
 */

/** use is the quiet control under the code's form that swaps it for a recovery code's. */
export const use = 'use a recovery code'

/** asked is what the second form says above the field that takes a code. */
export const asked = 'one more: one of the recovery codes you kept, which works once'

/** back is the control that swaps the field back to the authenticator app's. */
export const back = 'use your authenticator app'

/**
 * backToKey is that control for somebody whose factor still to prove is a
 * security key and no app: the same way back, said of what is there.
 */
export const backToKey = 'use your security key'

/**
 * kept is what the account page says of a set somebody has, which is not
 * always that it works: a code is taken only where it is offered
 * (`docs/login.md` § *Recovery codes*), so a set kept from before the tenant
 * stopped saying `recovery_codes`, or beside a factor since taken off, opens
 * nothing, and a page that said otherwise would be believed on the day the
 * phone is lost.
 */
export function kept(offered: boolean, own: boolean): string {
	if (!offered) return 'kept, and not taken while this organisation does not offer recovery codes'
	if (!own) return 'kept, and not taken until an authenticator app or a security key is here for them to stand for'

	return 'each works once in place of a code; a new set stops these working'
}

/**
 * input is what the field that takes a code is: nothing a browser fills, nothing
 * it capitalises or corrects. A code is what was printed, and case, hyphens and
 * spaces are not part of it (roster ignores them).
 */
export const input = {
	name: 'recovery',
	autoComplete: 'off',
	autoCapitalize: 'none',
	spellCheck: false,
} as const

/**
 * Shown is the ten of a set just made: answered once, in a list that can be
 * copied, with what each is for. Kept nowhere but on the page that made them.
 */
export function Shown({ codes }: { codes: string[] }): React.ReactNode {
	return (
		<>
			<p className="note">
				Keep these somewhere apart from your phone. Each works once, in place of a code from your
				authenticator app, and they are not shown again.
			</p>
			<pre className="recovery-codes" aria-label="your recovery codes">
				{codes.join('\n')}
			</pre>
		</>
	)
}

/**
 * replaced is what a sign-in that set an app up says under the set it was
 * handed: the set-up makes a fresh set, and any set from before stops working.
 */
export const replaced = 'These replace any recovery codes you had before.'

/**
 * keptThem is the one button under that set, which goes on as the sign-in
 * would have. Somebody who closes the page instead is signed in and has kept
 * nothing; they make a new set at the account page.
 */
export const keptThem = 'I have kept them'
