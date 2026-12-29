import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@lesomnus/payday/react'

import type { Holder } from '#gen/roster/payday/holder_pb.js'
import type { EffectiveProfile } from '#gen/app/profile_provider_pb.js'
import { HolderService } from '#gen/roster/payday/holder_svc_pb.js'
import { PORTRAIT, usePortrait } from '#lib/picture.js'
import { providerPicture } from '#lib/profile-image.js'
import type { BadgeIdentity, BadgeModel } from './badge-model.js'
import { BadgeFront } from './badge-front.js'
import './badge.css'

type BadgeProps = { own: Uint8Array; alias: string; brand: string; effective: EffectiveProfile | undefined; mayRead: boolean; mayUpdate: boolean; mayPortray: boolean; mayPortrait: boolean; provisioned: string }

/** The live HTML face uses the editor's same query and write permissions. */
export function EmployeeBadge(props: BadgeProps) {
	return props.mayRead ? <ProfileBadge {...props} /> : <BadgeScene {...props} mayUpdate={false} mayPortray={false} mayPortrait={false} />
}

function ProfileBadge(props: BadgeProps) {
	const row = useQuery(HolderService.method.get, { ref: { key: { case: 'id', value: props.own } } })
	return <BadgeScene {...props} holder={row.data} />
}

function BadgeScene({ own, alias, brand, holder, effective, mayUpdate, mayPortray, mayPortrait, provisioned }: BadgeProps & { holder?: Holder | undefined }) {
	// The badge draws its picture 160 CSS pixels square, so the 512.
	const kept = usePortrait(holder, 160, (m) => m === PORTRAIT && mayPortrait)
	const stage = useRef<HTMLElement>(null)
	const viewport = useRef<HTMLDivElement>(null)
	const canvas = useRef<HTMLCanvasElement>(null)
	const bounds = useRef<HTMLElement>(null)
	const runtime = useRef<BadgeModel | null>(null)
	const [editing, setEditing] = useState(false)
	const [focused, setFocused] = useState(false)
	// Keep inline edits on the direct Roster view only. A composed profile
	// can fall back to local values without making the preview an editor.
	const direct = !effective?.provider || effective.provider === 'roster'
	const externalName = !!effective?.sources['display_name'] && effective.sources['display_name'] !== 'roster'
	const externalPhoto = providerPicture(effective)
	const localPhoto = kept ?? (holder?.profile?.picture || undefined)
	const identity: BadgeIdentity = {
		id: own, alias, brand,
		name: (externalName && effective?.values?.displayName) || holder?.profile?.displayName || holder?.name || effective?.values?.displayName || alias,
		department: effective?.values?.department ?? holder?.profile?.department ?? '',
		employeeNo: effective?.values?.employeeNo ?? holder?.profile?.employeeNo ?? '',
		portrait: externalPhoto ?? localPhoto,
	}
	const latest = useRef(identity)
	latest.current = identity

	useEffect(() => {
		const container = stage.current
		const view = viewport.current
		const surface = canvas.current
		const target = bounds.current
		if (container === null || view === null || surface === null || target === null) return
		let canceled = false
		let model: BadgeModel | undefined
		container.dataset.renderer = 'pending'
		// Settings and other pages do not pay for Three until this scene mounts.
		// No external model or HDR assets are fetched.
		void import('./badge-model.js').then(({ mountBadge }) => {
			if (canceled) return
			model = mountBadge(container, view, surface, target, latest.current)
			runtime.current = model
		}).catch((error: unknown) => {
			if (!canceled) {
				container.dataset.renderer = 'fallback'
				if (import.meta.env.DEV) console.warn('The 3D badge could not start:', error)
			}
		})
		return () => {
			canceled = true
			model?.dispose()
			if (runtime.current === model) runtime.current = null
		}
	}, [])

	useEffect(() => {
		runtime.current?.update(latest.current)
	}, [identity.name, identity.alias, identity.brand, identity.department, identity.employeeNo, identity.portrait])
	useEffect(() => {
		// Removing the finished input need not dispatch a browser blur event.
		const inside = bounds.current?.contains(document.activeElement) ?? false
		if (inside !== focused) setFocused(inside)
		runtime.current?.hold(editing || inside)
	}, [editing, focused])

	return (
		<section className="badge-scene" ref={stage} data-renderer="pending" aria-label="Your employee ID">
			<div className="badge-viewport" ref={viewport}>
				<div className="badge-wordmark" aria-hidden="true">{brand}</div>
				<div className="badge-arrival">
					<canvas ref={canvas} className="badge-canvas" aria-hidden="true" />
					<article ref={bounds} className="employee-badge badge-turn" aria-label={`Employee ID for ${identity.name}`}
						onFocusCapture={() => setFocused(true)} onBlurCapture={event => { if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setFocused(false) }}>
						<BadgeFront identity={identity} holder={holder} localPhoto={localPhoto}
							mayUpdate={direct && mayUpdate && !externalName} mayPortray={direct && mayPortray && !externalPhoto}
							provisioned={provisioned} onEditing={setEditing} />
					</article>
				</div>
			</div>
		</section>
	)
}
