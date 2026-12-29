import { ProfileImage } from '#lib/profile-image.js'

import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { isAppHolder, usePictureSource } from '#lib/picture.js'

export const holderLinkSelect = { name: true, alias: true, labels: true, portrait: true, profile: true }

export function HolderAvatar({ holder, may, label, size = 24, displayPicture }: {
	holder: Holder
	may: (method: string) => boolean
	label?: string
	size?: number
	displayPicture?: string | undefined
}) {
	const src = usePictureSource(holder, size, may)
	return <span className="holder-link-avatar" style={{ width: size, height: size }} data-app={isAppHolder(holder) || undefined}
		{...(label ? { role: 'img', 'aria-label': label } : { 'aria-hidden': true })}>
		<ProfileImage id={holder.id} src={displayPicture ?? src} fallback={src} size={size} />
	</span>
}
