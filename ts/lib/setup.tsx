import type React from 'react'

import { Qr } from '#lib/qr.js'

/**
 * The set-up of an authenticator app in a sign-in, as every page of roster's
 * that draws one says it: where the tenant says a password signs nobody in
 * without a second factor and this person has none (`docs/login.md` § *A
 * tenant that asks for a second factor*).
 *
 * Two pages draw it -- `#lib/signin.tsx`, the front doors' sign-in, and
 * `#lib/second.tsx`, the consoles' second form -- and one person meets both,
 * so the sentences are here once. Only the sentences and the code to scan:
 * the form around them, its field and its button, are each page's own
 * controls, and neither page imports the other's.
 */

/** asked is what the page says before the set-up is drawn, and above it. */
export const asked = 'one more, and only this once: an authenticator app beside your password, which this organisation asks for'

/**
 * SetUp is what the app is set up from: the address as a QR code made in the
 * page (`#lib/qr.tsx`), and the seed as text for an app that cannot scan.
 * Answered once, and sent nowhere.
 */
export function SetUp({ seed, uri }: { seed: string; uri: string }): React.ReactNode {
	return (
		<>
			<p className="note">{asked}. Scan this with the app, then type the code it shows.</p>
			<Qr value={uri} label="the code to scan with your authenticator app" />
			<p className="note">
				or type this key into the app: <code>{seed}</code>
			</p>
		</>
	)
}
