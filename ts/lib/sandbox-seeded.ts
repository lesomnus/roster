// Loaded only by sandbox builds. Both automatic sign-in and the shortcuts
// use the same password check as the regular form.
import { createClient, type Transport } from '@connectrpc/connect'

import { AuthService, type AuthSignInResponse } from '#gen/app/auth_pb.js'

export function signInAsSeeded(transport: Transport, alias = 'admin', host?: string): Promise<AuthSignInResponse> {
	return createClient(AuthService, transport).signIn({
		alias,
		secret: new TextEncoder().encode('admin'),
	}, host ? { headers: { 'x-forwarded-host': host } } : undefined)
}
