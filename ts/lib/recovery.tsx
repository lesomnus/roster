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
 */

/** use is the quiet control under the code's form that swaps it for a recovery code's. */
export const use = 'use a recovery code'

/** asked is what the second form says above the field that takes a code. */
export const asked = 'one more: one of the recovery codes you kept, which works once'

/** back is the control that swaps the field back to the authenticator app's. */
export const back = 'use your authenticator app'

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
