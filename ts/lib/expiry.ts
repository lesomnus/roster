import { useEffect, useState } from 'react'
import type { Delegation } from '#gen/app/delegation_pb.js'
import { create } from '@bufbuild/protobuf'
import { type Timestamp, TimestampSchema } from '@bufbuild/protobuf/wkt'

/**
 * How long a key lasts, as the account key form offers it.
 *
 * A handful of choices rather than a date field, because what somebody
 * decides here is a policy ("a quarter", "a year") and not a day, and the
 * wire wants an instant (`ApiKeyIssueRequest.date_expired`). `never` is the
 * default for the CLI's reason -- `--expires` empty is forever -- and because
 * a key that silently stops working is an outage nobody can name.
 */
export const expiries = [
	{ value: 'never', name: 'never expires' },
	{ value: '30d', name: 'for 30 days' },
	{ value: '90d', name: 'for 90 days' },
	{ value: '1y', name: 'for a year' },
] as const

export type Expiry = (typeof expiries)[number]['value']

/** expiresAt turns a choice into the instant the wire takes, or nothing for `never`. */
export function expiresAt(v: string, now = new Date()): Timestamp | undefined {
	const days = ({ '30d': 30, '90d': 90, '1y': 365 } as Record<string, number>)[v]
	if (days === undefined) return undefined

	return create(TimestampSchema, { seconds: BigInt(Math.floor(now.getTime() / 1000) + days * 86400), nanos: 0 })
}

/** until is how a list says when a key stops, and that it does not. */
export function until(v: { seconds: bigint } | undefined): string {
	if (v === undefined) return 'never'

	return new Date(Number(v.seconds) * 1000).toISOString().slice(0, 10)
}

// Date.now() counts whole milliseconds. Use the first tick at or after
// the bound, even when roster has stored a fraction of a millisecond.
export function boundary(value: Timestamp): number {
	return Number(value.seconds) * 1000 + Math.ceil(value.nanos / 1_000_000)
}

// The clock can change a holder's standing or expire a delegation while a
// page stays open. One wake-up at the next deadline suffices for a list.
export function useBoundary(next: number | undefined) {
	const [tick, setTick] = useState(0)
	useEffect(() => {
		if (next === undefined) return
		const refresh = () => setTick(value => value + 1)
		const delay = Math.max(0, next - Date.now())
		const timer = window.setTimeout(refresh, Math.min(delay, 2_147_483_647))
		document.addEventListener('visibilitychange', refresh)
		return () => {
			window.clearTimeout(timer)
			document.removeEventListener('visibilitychange', refresh)
		}
	}, [next, tick])
}

// Roster reports an end even on a partial read. Expiry can also pass since
// that read. A delegation without an expiry is unusable at roster.
export function delegationState(row: Delegation, now = Date.now()) {
	if (!row.dateExpired) return 'Ended'
	if (boundary(row.dateExpired) <= now) return 'Expired'
	return row.ended ? 'Ended' : 'Active'
}

export function useDelegationClock(rows: readonly Delegation[]) {
	const now = Date.now()
	let next: number | undefined
	for (const row of rows) {
		if (!row.dateExpired || row.ended) continue
		const at = boundary(row.dateExpired)
		if (now < at && (next === undefined || at < next)) next = at
	}
	useBoundary(next)
	return now
}
