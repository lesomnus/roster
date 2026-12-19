import { timestampDate, type Timestamp } from '@bufbuild/protobuf/wkt'
import { RelativeTime } from '@lesomnus/nox'
import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'

const Clock = createContext<number | undefined>(undefined)

/** One clock for all rows, including rows appended by infinite scrolling. */
export function ListClock({ children }: { children: ReactNode }) {
	const [now, setNow] = useState(Date.now)
	useEffect(() => {
		const tick = () => { if (!document.hidden) setNow(Date.now()) }
		const timer = window.setInterval(tick, 30_000)
		document.addEventListener('visibilitychange', tick)
		return () => {
			window.clearInterval(timer)
			document.removeEventListener('visibilitychange', tick)
		}
	}, [])
	return <Clock.Provider value={now}>{children}</Clock.Provider>
}

export function ListTime({ value }: { value: Timestamp | undefined }) {
	const now = useContext(Clock) ?? Date.now()
	if (!value) return '—'
	const date = timestampDate(value)
	const iso = date.toISOString()
	const title = iso.slice(0, 19).replace('T', ' ') + ' UTC'
	return now - date.getTime() < 86_400_000
		? <RelativeTime className="mono" value={date} now={now} title={title} />
		: <time className="mono" dateTime={iso} title={title}>{iso.slice(0, 10)}</time>
}
