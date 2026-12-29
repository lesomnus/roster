import { useState } from 'react'
import type { EffectiveProfile } from '#gen/app/profile_provider_pb.js'

// Provider portraits are remote, display-only resources. Keep the browser's
// local portrait path and editor separate from the remote image.
export function providerPicture(profile: EffectiveProfile | undefined): string | undefined {
	const picture = profile?.values?.picture
	if (!picture || !profile?.sources['portrait'] || profile.sources['portrait'] === 'roster') return undefined
	try {
		const url = new URL(picture)
		if (url.protocol === 'https:' && !url.username && !url.password) return url.href
	} catch { /* A malformed external URL cannot replace the local portrait. */ }
	return undefined
}

// Fold all UUID bytes, including the random suffix of time-ordered IDs.
// The low 15 bits describe three columns, the upper bits choose the hue.
function Identicon({ id, size }: { id: Uint8Array; size: number | string }) {
	let hash = 2166136261
	for (const byte of id) hash = Math.imul(hash ^ byte, 16777619)
	const hue = (hash >>> 16) % 360
	let bits = hash & 0x7fff
	// Avoid blank or solid tiles.
	if (bits === 0 || bits === 0x7fff) bits = 0x5295
	const filled = (x: number, y: number) => {
		if (x < 0 || x >= 5 || y < 0 || y >= 5) return false
		const bit = y * 3 + Math.min(x, 4 - x)
		return (bits & (1 << bit)) !== 0
	}

	// Walk each 4×4 tile clockwise from its top midpoint. Only round
	// corners where both edges are exposed. All tiles share one SVG path.
	let path = ''
	for (let y = 0; y < 5; y++) {
		for (let x = 0; x < 5; x++) {
			if (!filled(x, y)) continue
			const top = filled(x, y - 1)
			const right = filled(x + 1, y)
			const bottom = filled(x, y + 1)
			const left = filled(x - 1, y)
			path += `M${6 + x * 4} ${4 + y * 4}`
			path += top || right ? 'h2v2' : 'h1q1 0 1 1v1'
			path += right || bottom ? 'v2h-2' : 'v1q0 1-1 1h-1'
			path += bottom || left ? 'h-2v-2' : 'h-1q-1 0-1-1v-1'
			path += left || top ? 'v-2h2z' : 'v-1q0-1 1-1h1z'
		}
	}
	return <svg className="identicon" aria-hidden="true" width={size} height={size} viewBox="0 0 28 28">
		<path d={path} fill={`hsl(${hue} 52% 46%)`} />
	</svg>
}

// A generated fallback is display-only. Upload, edit and erase still operate
// on the real portrait, even when its URL cannot be loaded.
export function ProfileImage({ id, src, fallback, size = '100%' }: {
	id: Uint8Array
	src: string | undefined
	fallback?: string | undefined
	size?: number | string
}) {
	const [failed, setFailed] = useState<string>()
	return src && src !== failed
		? <img src={src} referrerPolicy="no-referrer" alt="" width={size} height={size} onError={() => setFailed(src)} />
		: fallback && fallback !== src
			? <ProfileImage id={id} src={fallback} size={size} />
			: <Identicon id={id} size={size} />
}
