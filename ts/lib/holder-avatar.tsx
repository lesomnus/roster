import { Avatar } from '@lesomnus/nox'

import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { isAppHolder, usePictureSource } from '#lib/picture.js'

export const holderLinkSelect = { name: true, alias: true, labels: true, portraitSmall: true, profile: true }

export function HolderAvatar({ holder, may, label, size = 24 }: {
	holder: Holder
	may: (method: string) => boolean
	label?: string
	size?: number
}) {
	const src = usePictureSource(holder, size, may)
	return <Avatar className="holder-link-avatar" size={size} data-app={isAppHolder(holder) || undefined} name={holder.name || holder.alias}
		{...(src ? { src } : {})} {...(label ? { 'aria-label': label } : { 'aria-hidden': true })} />
}
