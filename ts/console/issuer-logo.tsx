import { Avatar } from '@lesomnus/nox'
import type { ReactNode } from 'react'

import { issuerHost, vendor } from '#lib/issuer-mark.js'

// Provider assets published in the Google Identity and Microsoft sign-in
// guides, the GitHub Brand Toolkit, and the Okta newsroom media kit.
import google from './issuer-logos/google.png'
import microsoft from './issuer-logos/microsoft.svg'
import github from './issuer-logos/github.svg'
import okta from './issuer-logos/okta.png'

export function IssuerLogo({ issuer }: { issuer: string }): ReactNode {
	const provider = vendor(issuer)

	if (provider === '') {
		return <Avatar name={issuerHost(issuer)} size={24} className="connection-issuer-monogram" aria-hidden="true" />
	}
	if (provider === 'github' || provider === 'okta') {
		const image = provider === 'github' ? github : okta
		return <span className="connection-issuer-logo connection-issuer-logo-mask" data-provider={provider}
			style={{ maskImage: `url("${image}")` }} />
	}

	return <img className="connection-issuer-logo" src={provider === 'google' ? google : microsoft} alt="" />
}
