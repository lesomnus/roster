/**
 * The sign-in a console's sandbox does for whoever works on it, under
 * `VITE_SANDBOX_SIGNED_IN`.
 *
 * A reload of the sandbox is a fresh deployment (`sandbox.ts`), so somebody
 * working on a screen of either console would type the seeded alias and
 * password again after every reload -- in a design tool that reloads the frame
 * as files change, every few minutes. With the flag beside `VITE_SANDBOX` the
 * page makes that sign-in itself, once the sandbox is up and before the form
 * would be drawn.
 *
 * It is the call the form makes, `AuthService/SignIn` with an alias and a
 * password, and nothing else: no state put in by hand, so what runs is what a
 * person's sign-in runs, and a refusal is one the form then says.
 *
 * # Only a sandbox loads this
 *
 * The alias and the password are here and nowhere else in the page's code,
 * and this module is imported behind `import.meta.env.VITE_SANDBOX_SIGNED_IN`
 * -- written with a dot, which the bundler replaces with `undefined` when the
 * flag is not set, so the import and this file are left out of a shipped
 * page altogether. The configurations refuse the flag without `VITE_SANDBOX`
 * (`ts/vite.console.ts`), since against a real server there is nobody seeded.
 *
 * @module
 */

import { createClient, type Transport } from '@connectrpc/connect'

import { AuthService, type AuthSignInResponse } from '#gen/app/auth_pb.js'

/**
 * Who `wasm/main.go`'s `seed` writes, and the password it gives them. One
 * alias for both consoles, as there: on the control plane the operator the
 * admin console signs in, in `contoso` the administrator `Tenant.Add` wrote,
 * whom the user console signs in. A sandbox's, and no secret.
 */
const seeded = { alias: 'admin', password: 'admin' }

/**
 * signInAsSeeded signs the seeded person in over `transport`, the one the
 * console's own form calls, and answers what the server answered -- or throws
 * what it refused with.
 */
export function signInAsSeeded(transport: Transport): Promise<AuthSignInResponse> {
	return createClient(AuthService, transport).signIn({
		alias: seeded.alias,
		secret: new TextEncoder().encode(seeded.password),
	})
}
