import { Button, Section } from '@lesomnus/nox'
import { Field, Form } from '#lib/presentation.js'
import * as recovery from '#lib/recovery.js'
import { SetUp } from '#lib/setup.js'
import React, { useState } from 'react'

/**
 * The second form of roster's own sign-in, for the two consoles.
 *
 * `AuthService.SignIn` answers a session, or -- for somebody who has more to
 * prove than a password -- what is left and a `continuation`, which a second
 * call carries with the next proof (`proto/app/auth.proto`). This is that
 * second call's form. It is not `#lib/signin.tsx`, which draws the same two
 * forms against a front door's own protocol and its three status codes.
 *
 * One attempt per first form: a wrong code spends the continuation, so what
 * follows it is the first form again, where the lockout counts.
 *
 * # Somebody with nothing to prove yet
 *
 * Where the tenant says a password signs nobody in without a second factor
 * and this person has none, the first answer offers nothing and says
 * `enrol`. [onward] then asks `AuthService.Enrol` with it, and the form sets
 * an authenticator app up in place of asking one: the code to scan, the seed,
 * and the app's first code, which goes to `SignIn` as any code does and is
 * answered the same. In the words `#lib/signin.tsx` says it with
 * (`#lib/setup.tsx`), since one person meets both.
 *
 * # And the recovery codes the set-up handed
 *
 * Where the tenant lets its people keep recovery codes, `AuthService.Enrol`
 * answers a set beside the seed. It is held here, in memory and nowhere else,
 * while the app's first code is typed, and not shown before that code is
 * right: codes for an app that does not work yet are codes for nothing, and
 * a wrong code drops them with the attempt. Once it is right, and the cookie
 * set, [kept] says what to show, and each console draws [CodesKept] before it
 * draws itself; its one button goes on as the sign-in would have.
 *
 * # A recovery code
 *
 * Where what is left ends in `recovery`, one quiet control under the code's
 * form swaps its field for one that takes a recovery code, sent to `SignIn`
 * with that kind (`#lib/recovery.tsx`, the words the front doors use). Where
 * the app is not among what is left -- a security key, which this page cannot
 * ask -- the code's field is what is drawn.
 */

/** Left is what a first answer said is still to prove. */
export interface Left {
	continuation: string
	available: { kind: string; name: string }[]

	/** enrol is what may be set up to finish the attempt, beside nothing available. */
	enrol: string[]

	/**
	 * setUp is the authenticator app `AuthService.Enrol` set up for this
	 * attempt, whose first code finishes it, and the recovery codes made
	 * beside it where the tenant lets its people keep a set: answered once,
	 * and kept nowhere but here.
	 */
	setUp?: { seed: string; uri: string; codes: string[] }
}

/** left is `AuthSignInResponse` as a page reads it: more to prove, or null for signed in. */
export function left(v: { continuation: string; available: { kind: string; name: string }[]; enrol: string[] }): Left | null {
	if (v.continuation === '') return null

	return {
		continuation: v.continuation,
		available: v.available.map((f) => ({ kind: f.kind, name: f.name })),
		enrol: [...v.enrol],
	}
}

/** Enrol is `AuthService.Enrol` as a console's client makes it. */
export type Enrol = (req: { continuation: string; kind: string }) => Promise<{
	seed: string
	uri: string
	available: { kind: string; name: string }[]
	continuation: string
	codes: string[]
}>

/**
 * onward is what the second form is drawn from, given what a first answer
 * left: that, or where it offers nothing and an authenticator app may be set
 * up, the app `enrol` sets up for it.
 *
 * Asked here, from the answer, and not from an effect: an effect may run
 * twice, and the second would spend the attempt the first set up. A set-up
 * refused, for whatever reason, is nothing to offer -- the sentence for a
 * proof this page cannot ask for, and back.
 */
export async function onward(m: Left, enrol: Enrol): Promise<Left> {
	if (m.available.length > 0 || !m.enrol.includes('totp')) return m

	try {
		const v = await enrol({ continuation: m.continuation, kind: 'totp' })
		return {
			continuation: v.continuation,
			available: v.available.map((f) => ({ kind: f.kind, name: f.name })),
			enrol: [],
			setUp: { seed: v.seed, uri: v.uri, codes: [...v.codes] },
		}
	} catch (e: unknown) {
		// The page says only that it cannot ask; the reason goes where
		// somebody developing this looks.
		console.error('the set-up was refused:', e)
		return { continuation: '', available: [], enrol: [] }
	}
}

/**
 * kept is the set to show once a sign-in is finished: the codes the set-up of
 * the attempt that just finished was answered, or none. Asked with the second
 * form's [Left] as it was when its code was sent, so a set from an attempt a
 * wrong code ended is never shown.
 */
export function kept(m: Left | null): string[] {
	return m?.setUp?.codes ?? []
}

/**
 * CodesKept is the set a sign-in that set an app up was handed, shown once
 * the app's first code was right: the ten, that they replace any set from
 * before, and one button that goes on.
 */
export function CodesKept(props: { codes: string[]; onKept: () => void }): React.ReactNode {
	return (
		<Section>
			<recovery.Shown codes={props.codes} />
			<p className="note">{recovery.replaced}</p>
			<Button type="button" onClick={props.onKept} autoFocus>
				{recovery.keptThem}
			</Button>
		</Section>
	)
}

export function Second(props: {
	left: Left

	/** proceed makes the second call; the code as the bytes `secret` carries. */
	proceed: (kind: string, name: string, secret: Uint8Array) => void

	/** back is the first form again. */
	back: () => void
}): React.ReactNode {
	const totp = props.left.available.find((f) => f.kind === 'totp')
	const kept = props.left.available.find((f) => f.kind === 'recovery')
	const [byCode, setByCode] = useState(totp === undefined)

	if (kept !== undefined && byCode && props.left.setUp === undefined) {
		const withCode = (e: React.FormEvent<HTMLFormElement>): void => {
			e.preventDefault()

			const f = new FormData(e.currentTarget)
			props.proceed(kept.kind, kept.name, new TextEncoder().encode(String(f.get(recovery.input.name) ?? '')))
		}

		return (
			<Form onSubmit={withCode}>
				<p className="note">{recovery.asked}</p>
				<Field label="recovery code" {...recovery.input} autoFocus />
				<Button type="submit">sign in</Button>
				{totp !== undefined && (
					<Button type="button" className="link" onClick={() => setByCode(false)}>
						{recovery.back}
					</Button>
				)}
			</Form>
		)
	}

	// A security key is asked for by the page it was registered at, which is
	// the front door's and not this one: a key answers for one name.
	if (totp === undefined) {
		return (
			<Section>
				<p className="bad" role="alert">
					This account asks for a second proof this page cannot ask for. Sign in
					through your organisation's own sign-in page.
				</p>
				<Button type="button" onClick={props.back}>
					back
				</Button>
			</Section>
		)
	}

	const submit = (e: React.FormEvent<HTMLFormElement>): void => {
		e.preventDefault()

		const f = new FormData(e.currentTarget)
		props.proceed(totp.kind, totp.name, new TextEncoder().encode(String(f.get('code') ?? '').trim()))
	}

	// The app just set up: its code to scan and its seed, and its first code.
	const setUp = props.left.setUp
	if (setUp !== undefined) {
		return (
			<Form onSubmit={submit}>
				<SetUp seed={setUp.seed} uri={setUp.uri} />
				<Field label="code" name="code" inputMode="numeric" autoComplete="one-time-code" autoFocus />
				<Button type="submit">continue</Button>
			</Form>
		)
	}

	return (
		<Form onSubmit={submit}>
			<p className="note">one more: a code from your authenticator app</p>
			<Field label="code" name="code" inputMode="numeric" autoComplete="one-time-code" autoFocus />
			<Button type="submit">sign in</Button>
			{kept !== undefined && (
				<Button type="button" className="link" onClick={() => setByCode(true)}>
					{recovery.use}
				</Button>
			)}
		</Form>
	)
}
