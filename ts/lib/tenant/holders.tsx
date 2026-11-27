import { Button, Section, Table as NoxTable, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@lesomnus/nox'
import { Choice, Form, Input } from '#lib/presentation.js'
/**
 * One person, and what somebody administering them may do about them.
 *
 * # One screen, two callers
 *
 * `ts/lib/tenant/` is the tenant's own rows drawn once, because the two pages
 * that draw them differ in **who is calling** and in nothing else: a roster
 * operator reaching a customer through `admin.addr`, or a tenant administrator
 * reaching their own people through the walled data plane (#34). The server
 * answers each of them what they may have, which is why there is no second copy
 * of this with less in it.
 *
 * So the prose here says *whoever is administering* rather than *the operator*,
 * and `may` is what makes the difference visible on screen.
 *
 * # Why this is a screen and not a row in a table
 *
 * The list above is a read: the tenants, or the people in one. This is the
 * other half -- what somebody signs in with, and the four things somebody does
 * when they cannot sign in.
 *
 * All four exist because of one deployment shape. In an air gap there is no
 * mail, so the somebody else who delivers a recovery code is a **person** —
 * which makes recovery and an administered reset the same act reached two
 * ways, and makes a page the thing that reaches it. Roadmap.md's items 3
 * and 10, and D28 is the shape.
 *
 * # What it shows that nothing else could
 *
 * `HolderService.SignsIn`, which exists for this screen. `CredentialService` is
 * not registered anywhere, because its generated `Get` answers with the
 * verifier; and `IdentityService` narrows by the **tenant**, so a page that
 * listed one person's identities by reading and sifting would be reading every
 * customer's to draw one. One RPC, narrowed to one person by the server.
 *
 * # And what it deliberately does not offer
 *
 * A field to type a password into. `Credential.Issue` generates one and answers
 * with it once, which is `ApiKey.Issue`'s argument about a key unchanged: a
 * secret the caller chose is a secret the caller knows, and one generated in a
 * browser is only as good as that page's `crypto`.
 *
 * @module
 */

import { useState } from 'react'

import { useCall, useQuery } from '@lesomnus/payday/react'

import { create } from '@bufbuild/protobuf'

import type { ApiKey } from '#gen/app/apikey_pb.js'
import { SignInKeySchema } from '#gen/app/me_pb.js'
import type { SignInCredential, SignInIdentity, SignInKey } from '#gen/app/me_pb.js'
import type { Holder } from '#gen/roster/payday/holder_pb.js'
import { HolderService } from '#gen/roster/payday/holder_svc_pb.js'
import { EmailService } from '#gen/app/email_svc_pb.js'
import { IdentityService } from '#gen/app/identity_svc_pb.js'
import type { Writes } from '#lib/client.js'
import { expiries, expiresAt, until } from '#lib/expiry.js'
import { Picture } from '#lib/picture.js'
import { Bar, Fill, Menu, Sheet } from '#lib/ui.js'

import { uuid } from './parts.js'

/**
 * keyOf is the row `ApiKey.Issue` answers beside a token, as the table shows
 * one.
 *
 * Two shapes for one thing, and this is the seam between them: `ApiKey` is the
 * entity and `SignInKey` is what a narrow read answers with, because
 * `ApiKeyService` is unregistered everywhere. Converting here rather than
 * asking again is what keeps a freshly minted key on the screen that minted it.
 */
function keyOf(v: ApiKey): SignInKey {
	return create(SignInKeySchema, {
		id: v.id,
		alias: v.alias,
		methods: v.methods,
		dateExpired: v.dateExpired,
		dateUsed: v.dateUsed,
	})
}

function when(v: { seconds: bigint } | undefined): string {
	if (v === undefined) return ''

	return new Date(Number(v.seconds) * 1000).toISOString().replace('T', ' ').slice(0, 16)
}

/**
 * Holders is who -- and what -- is in one tenant, and one of them opened.
 *
 * `Holder` and not *people*, which is what this screen used to be called: the
 * schema says nothing about whether a person or a machine is behind a row, and a
 * tenant's own service holding an `rt_` is a holder too. A tab labelled *people*
 * named a set that does not exist (`docs/glossary.md`, § *A word for prose is not
 * a name*).
 *
 * Filtered by tenant rather than listed and sifted here, which is the whole
 * reason `HolderFilter` grew the field: a page that read every holder and kept
 * the ones it wanted would be reading every customer's people to draw one
 * customer's. On the user console the wall has already done it, and the filter
 * is still right -- a read narrowed twice is narrowed once.
 *
 * Which person is open is the **page's** to say, not this component's: the
 * admin console keeps it at `/tenants/@<tenant>/people/<alias>` and the user
 * console at `/people/<alias>`, because on that page there is only ever one
 * tenant and putting it in the address would be saying it twice. So this takes
 * `at` and answers `onOpen`, and neither page has to know the other's tree.
 */
export function Holders(props: {
	tenant: { id?: Uint8Array; alias?: string } | undefined
	writes: Writes
	may: (method: string) => boolean

	/** Whose panel is open, by alias, or nobody. */
	at: string | null
	onOpen: (who: string | null) => void
}): React.ReactNode {
	const id = props.tenant?.id
	const vs = useQuery(HolderService.method.list, {
		filters: id === undefined ? [] : [{ tenant: { key: { case: 'id', value: id } } }],
	})

	// Whom this screen erased since it read: a soft erase hides the row from
	// every read, and a list still showing them would say the erase did not take.
	const [gone, setGone] = useState<string[]>([])

	// And whom it added, for the reason the customers list keeps the same: a
	// list query is not revalidated by a write this page made, and somebody who
	// vanished until a reload would read as somebody who was not created.
	const [made, setMade] = useState<Holder[]>([])
	const [adding, openAdd] = useState(false)

	// Over what was read; the list is a page and `Holder.Search` is the server's
	// own, so this narrows what is on screen rather than passing for that.
	const [find, setFind] = useState('')

	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <Failed at={vs.error} />

	const at = props.at
	const read = vs.data?.items ?? []
	const all = [...read, ...made.filter((v) => !read.some((w) => uuid(w.id) === uuid(v.id)))]
		.filter((v) => !gone.includes(uuid(v.id)))
	const q = find.trim().toLowerCase()
	const items = q === '' ? all : all.filter((v) => `${v.alias} ${v.name}`.toLowerCase().includes(q))

	return (
		<Section className="within">
			<h3>{props.tenant?.alias}</h3>

			<Bar>
				<Input
					className="find"
					type="search"
					aria-label="filter holders"
					placeholder={`filter these ${all.length}`}
					value={find}
					onChange={(e) => setFind(e.target.value)}
				/>
				<Fill />
				<Button variant="solid" className="add" disabled={!props.may('/roster.HolderService/Add')} onClick={() => openAdd(true)}>
					add somebody
				</Button>
			</Bar>

			{items.length === 0 && (
				<p className="none">{all.length === 0 ? 'nobody in it' : 'none of these match'}</p>
			)}

			{/* No `bad` here: `NewHolder` keeps its own, beside its own button. */}
			<Sheet at={adding} onClose={() => openAdd(false)} title="add somebody to this tenant">
				<NewHolder
					tenant={id}
					may={props.may}
					onMade={(v) => {
						setMade((was) => [...was, v])
						openAdd(false)
					}}
				/>
			</Sheet>


			<NoxTable>
				<TableHeader>
					<TableRow>
						<TableHead>alias, and who they are</TableHead>
						<TableHead>since</TableHead>
						<TableHead />
					</TableRow>
				</TableHeader>
				<TableBody>
					{items.map((v) => {
						const who = v.alias

						return (
							<TableRow key={uuid(v.id)} className={who === at ? 'at' : ''}>
								<TableCell>
									{v.alias}
									<span className="under">{v.name}</span>
								</TableCell>
								<TableCell>{when(v.dateCreated)}</TableCell>
								<TableCell className="acts">
									<Button onClick={() => props.onOpen(who === at ? null : who)}>
										{who === at ? 'hide' : 'signs in with'}
									</Button>
								</TableCell>
							</TableRow>
						)
					})}
				</TableBody>
			</NoxTable>

			{at !== null && (
				<Person
					holder={items.find((v) => v.alias === at)}
					writes={props.writes}
					may={props.may}
					onErased={() => {
						setGone((was) => [...was, at])
						props.onOpen(null)
					}}
				/>
			)}
		</Section>
	)
}

/**
 * NewHolder adds somebody to this tenant, and gives them nothing.
 *
 * No password and no role, deliberately, which is `NewCustomer`'s argument one
 * level down: a way in belongs on the person, where it is the same act whether
 * they were created a minute ago or a year ago, and a form that minted a secret
 * as a side effect of creating a row would put one on screen before whoever is
 * looking had anybody to give it to.
 */
function NewHolder(props: {
	tenant: Uint8Array | undefined
	may: (method: string) => boolean
	onMade: (v: Holder) => void
}): React.ReactNode {
	const add = useCall(HolderService.method.add)
	const [bad, setBad] = useState<string | null>(null)

	const tenant = props.tenant
	if (tenant === undefined) return null

	const allowed = props.may('/roster.HolderService/Add')

	return (
		<div className="new-holder">
			<Form
				onSubmit={(e) => {
					e.preventDefault()

					const form = e.currentTarget
					const f = new FormData(form)
					const alias = String(f.get('alias') ?? '').trim()
					if (alias === '') return

					setBad(null)
					void add
						.call({
							tenant: { key: { case: 'id', value: tenant } },
							alias,
							name: String(f.get('name') ?? '').trim(),
						})
						.then((v) => {
							form.reset()
							props.onMade(v)
						})
						.catch((e: unknown) => setBad(e instanceof Error ? e.message : 'no'))
				}}
			>
				<Input autoFocus name="alias" placeholder="alias" required />
				<Input name="name" placeholder="name (optional)" />
				<Button type="submit" disabled={add.state === 'pending' || !allowed}>
					add somebody
				</Button>
			</Form>

			{/* Said rather than hidden, for the reason `NewCustomer` says it: a
			    screen that dropped the form would leave somebody wondering
			    whether the feature exists. */}
			{!allowed && <p className="none">this needs /roster.HolderService/Add</p>}
			{bad !== null && <p className="bad">{bad}</p>}
		</div>
	)
}

/**
 * Person is one person's ways in, and what whoever is administering them may do
 * about them.
 *
 * `may` is `Me.Get`'s answer about whoever is signed in, passed down rather
 * than asked again: it decides what is worth **drawing** and never what is
 * allowed. The server refuses either way, and a page that treated this as the
 * decision would be one an altered client could talk out of.
 */
export function Person(props: {
	holder: Holder | undefined
	writes: Writes
	may: (method: string) => boolean

	// Said when this person was erased here, so the list above can stop
	// drawing them: a soft erase leaves the row and hides it from every read,
	// and a table still showing them would read as an erase that did not take.
	onErased?: () => void
}): React.ReactNode {
	const id = props.holder?.id
	const vs = useQuery(HolderService.method.signsIn, {
		ref: id === undefined ? undefined : { key: { case: 'id', value: id } },
	})

	// What the last act answered with. A password is here for exactly as long
	// as the operator is looking at it: it is not stored, not re-readable, and
	// gone the moment they pick somebody else.
	const [said, say] = useState<{ kind: 'secret' | 'done' | 'bad'; text: string } | null>(null)

	if (props.holder === undefined) return null
	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <Failed at={vs.error} />

	const ids = vs.data?.identities ?? []
	const creds = vs.data?.credentials ?? []

	const key = id ?? new Uint8Array()
	const who = { key: { case: 'id' as const, value: key } }
	const run = (p: Promise<unknown>, ok: string): void => {
		say(null)
		void p
			.then(() => say({ kind: 'done', text: ok }))
			.catch((e: unknown) => say({ kind: 'bad', text: e instanceof Error ? e.message : 'no' }))
	}

	const disabled = props.holder.dateDisabled !== undefined

	return (
		<Section className="within holder">
			<h4>{props.holder.alias}</h4>

			<Ways ids={ids} creds={creds} may={props.may} />

			<Called subject={props.holder.directorySubject} ids={ids} />

			<Emails holder={key} said={props.holder.directoryAddress} may={props.may} />

			<Reaches holder={key} may={props.may} />

			<Profile holder={props.holder} may={props.may} />

			<Keys
				keys={vs.data?.keys ?? []}
				holder={key}
				writes={props.writes}
				may={props.may}
				say={say}
			/>

			<div className="state">
				{disabled ? (
					<p className="bad">
						suspended since {when(props.holder.dateDisabled)} — they cannot sign
						in, and every credential they already held stopped working
					</p>
				) : (
					<p className="note">signing in is open</p>
				)}
				{props.holder.dateInvalidated !== undefined && (
					<p className="note">
						everything issued before {when(props.holder.dateInvalidated)} is void
					</p>
				)}
			</div>

			<div className="acts">
				{/* What somebody administering this person does often, and the rest behind
				    the menu. The three in there are the ones that take something away:
				    suspending, voiding what is already issued, and erasing. None of them is
				    a thing to reach by accident on a screen somebody opened to reset a
				    password. */}

				{/* Generated here and answered with once. There is no field to type one
				    into, and that is the point.

				    `Credential.Issue` -- it was `Vouch.Reset`, and it is the same call an
				    operator of the deployment makes about a new operator, which is
				    `service` instead of `ref`. */}
				<Button
					disabled={!props.may('/roster.CredentialService/Issue')}
					onClick={() => {
						say(null)
						void props.writes.credential
							.issue({ whose: { case: 'holder', value: who } })
							.then((r) => say({ kind: 'secret', text: r.secret }))
							.catch((e: unknown) =>
								say({ kind: 'bad', text: e instanceof Error ? e.message : 'no' }),
							)
					}}
				>
					new password
				</Button>

				{/* A lockout releases itself after fifteen minutes, so this is a
				    convenience — and it is also the answer to what locking by name costs:
				    an account can be held closed by somebody else, and a person on site can
				    simply open it. */}
				<Button
					disabled={!props.may('/roster.CredentialService/Unlock')}
					onClick={() =>
						run(props.writes.credential.unlock({ holder: who }), 'the account is open')
					}
				>
					unlock
				</Button>

				{/* A second factor made **for** somebody: the operator's half of
				    `Credential.Enrol`, for a hardware key issued in an air gap or a phone
				    set up at a desk. The seed is answered once, like a password, and the
				    factor does not count until one code proves it. Held to `mayReach`, like
				    every credential write. */}
				<EnrolFor holder={key} writes={props.writes} may={props.may} say={say} />

				<Menu
					label={`more for ${props.holder?.alias ?? 'them'}`}
					items={[
						/* Suspending and reinstating are two grants on purpose: a role is a
									    list of methods, so a deployment can only hand out what it can
									    name. */
						...(disabled
							? [
									{
										label: 'reinstate',
										disabled: !props.may('/roster.HolderService/Enable'),
										run: () => run(props.writes.holder.enable({ ref: who }), 'signing in is open again'),
									},
								]
							: [
									{
										label: 'suspend',
										danger: true,
										disabled: !props.may('/roster.HolderService/Disable'),
										run: () => run(props.writes.holder.disable({ ref: who }), 'suspended'),
									},
								]),
						/* One write, and there is no undo by construction: the server stamps
									    the moment and nothing can write an older one. */
						{
							label: 'sign out everywhere',
							danger: true,
							disabled: !props.may('/roster.HolderService/Invalidate'),
							run: () =>
								run(props.writes.holder.invalidate({ ref: who }), 'everything issued before now is void'),
						},
						/* Soft: the row stays for the trail and vanishes from every read.
									    There is no undo drawn, because there is no undo. */
						{
							label: 'erase',
							danger: true,
							disabled: !props.may('/roster.HolderService/Erase'),
							run: () => {
								if (
									!window.confirm(
										`erase ${props.holder?.alias ?? 'them'}? they vanish from every read; the trail keeps what they did`,
									)
								)
									return
								say(null)
								void props.writes.holder
									.erase(who)
									.then(() => props.onErased?.())
									.catch((e: unknown) => say({ kind: 'bad', text: e instanceof Error ? e.message : 'no' }))
							},
						},
					]}
				/>
			</div>

			{said?.kind === 'secret' && (
				<div className="secret">
					<p>
						Read this out. It is shown <strong>once</strong> — what is stored is
						an argon2id hash, so this deployment cannot tell anybody what theirs
						was any more than it can tell them their key.
					</p>
					<code>{said.text}</code>
					<p className="note">
						Everything they had signed in with stopped working: a reset that
						left the old sessions alive would not be a reset.
					</p>
				</div>
			)}
			{said?.kind === 'done' && <p className="note">{said.text}</p>}
			{said?.kind === 'bad' && <p className="bad">{said.text}</p>}
		</Section>
	)
}

/**
 * Reaches is what this person may call at roster, as the gate decides it.
 *
 * `Holder.Reaches` answers the same union `MeService.Get` answers about the
 * caller -- bindings, groups, teams, added up by the policy's own function --
 * as patterns. Drawn beside the ways in because an operator asking "who is
 * this" wants both halves: how they get in, and what they may do once in.
 */
function Reaches(props: { holder: Uint8Array; may: (method: string) => boolean }): React.ReactNode {
	const allowed = props.may('/roster.HolderService/Reaches')
	// At roster: what this page draws is roster's, of roster's roles.
	const vs = useQuery(HolderService.method.reaches, {
		ref: allowed ? { key: { case: 'id', value: props.holder } } : undefined,
		at: { case: 'roster', value: true },
	})

	if (!allowed) {
		return (
			<Section className="reaches">
				<h5>may call</h5>
				<p className="none">this needs /roster.HolderService/Reaches</p>
			</Section>
		)
	}
	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <Failed at={vs.error} />

	const ms = vs.data?.methods ?? []

	return (
		<Section className="reaches">
			<h5>may call</h5>
			{ms.length === 0 ? (
				<p className="none">nothing — no role reaches them, by any path</p>
			) : (
				<ul className="methods">
					{ms.map((m) => (
						<li key={m}>
							<code>{m}</code>
						</li>
					))}
				</ul>
			)}
			<p className="note">
				{vs.data?.everySite === true
					? 'across the whole tenant'
					: (vs.data?.sites.length ?? 0) > 0
						? `in ${vs.data?.sites.length} site(s)`
						: 'nowhere in particular'}
				{' — '}patterns, as the roles wrote them, added up over bindings, groups
				and teams the way the gate adds them up.
			</p>
		</Section>
	)
}

/**
 * Ways is the two lists, and the sentence that has to go with an empty one.
 *
 * Somebody with neither is somebody with no way in at all, which is a state the
 * schema permits — a `Holder` written by an operator before anything was
 * attached — and is not the same as a screen that failed to load.
 */
/**
 * Keys is what a machine of theirs holds, and the one act on it.
 *
 * # Why it is here and not on the tenants screen
 *
 * A key **is** a way in: it resolves to its holder, so a call made with it is
 * made as them. That is why it sits beside the passwords and the providers
 * rather than in a table of its own -- and why revoking one is on the same
 * screen as suspending somebody, which is the other way to stop a credential
 * working.
 *
 * # What is not here
 *
 * The secret, and there is nowhere it could come from: what is stored is a
 * hash. A key is readable exactly once, at the moment it is minted, and this
 * page shows it then and never again.
 */
function Keys(props: {
	keys: SignInKey[]
	holder: Uint8Array
	writes: Writes
	may: (method: string) => boolean
	say: (v: { kind: 'secret' | 'done' | 'bad'; text: string }) => void
}): React.ReactNode {
	const [alias, setAlias] = useState('')
	const [methods, setMethods] = useState('')
	const [expires, setExpires] = useState<string>('never')

	// What this screen has done since it read, which is the ordinary shape for
	// a page that changes a list it is showing. `useQuery` has no refetch and
	// `SignsIn` is not a `List`, so nothing revalidates it -- and a table that
	// still showed a key somebody just revoked would be worse than one that is
	// a moment behind the server.
	const [gone, setGone] = useState<string[]>([])
	const [made, setMade] = useState<SignInKey[]>([])

	const keys = [...props.keys.filter((v) => !gone.includes(uuid(v.id))), ...made]

	const who = { key: { case: 'id' as const, value: props.holder } }
	const bad = (e: unknown): void =>
		props.say({ kind: 'bad', text: e instanceof Error ? e.message : 'no' })

	return (
		<Section className="keys">
			<h5>keys</h5>

			{keys.length === 0 ? (
				<p className="none">none — nothing of theirs calls this deployment</p>
			) : (
				<NoxTable>
					<TableHeader>
						<TableRow>
							<TableHead>name</TableHead>
							<TableHead>may call</TableHead>
							<TableHead>until</TableHead>
							<TableHead>last used</TableHead>
							<TableHead />
						</TableRow>
					</TableHeader>
					<TableBody>
						{keys.map((v) => (
							<TableRow key={uuid(v.id)}>
								<TableCell>{v.alias}</TableCell>
								{/* What it may call, in full. A key is never wider
								    than the person it hangs off, so this is how
								    much narrower it was made -- which is the only
								    thing worth reading before revoking one. */}
								{/* And the app's own word about it, its scope, where
								    it has one: what the app narrows it to, which
								    roster keeps and does not read. */}
								<TableCell className="mono">
									{v.methods.join(', ')}
									{v.scope !== '' && <span className="none"> · scope at the app: {v.scope}</span>}
								</TableCell>
								<TableCell className={v.dateExpired === undefined ? 'none' : ''}>{until(v.dateExpired)}</TableCell>
								<TableCell>
									{v.dateUsed === undefined ? (
										<span className="none">never</span>
									) : (
										when(v.dateUsed)
									)}
								</TableCell>
								<TableCell>
									<Button
										disabled={!props.may('/roster.ApiKeyService/Erase')}
										onClick={() => {
											void props.writes.apiKey
												.erase({ key: { case: 'id', value: v.id } })
												.then(() => {
													props.say({ kind: 'done', text: 'revoked' })
													setGone((was) => [...was, uuid(v.id)])
												})
												.catch(bad)
										}}
									>
										revoke
									</Button>
								</TableCell>
							</TableRow>
						))}
					</TableBody>
				</NoxTable>
			)}

			<div className="acts">
				<Input
					placeholder="what to call it"
					value={alias}
					onChange={(e) => setAlias(e.target.value)}
				/>
				{/* Written out and never defaulted, in either direction.
				    Everything hands out more than anybody asked for; nothing
				    mints a key that silently does not work -- which is the
				    refusal `ApiKey.Issue` makes, said here so somebody meets it
				    before they have typed a name. */}
				<Input
					placeholder="/roster.HolderService/List, …"
					value={methods}
					onChange={(e) => setMethods(e.target.value)}
				/>
				<Choice value={expires} onChange={(e) => setExpires(e.target.value)}>
					{expiries.map((v) => (
						<option key={v.value} value={v.value}>
							{v.name}
						</option>
					))}
				</Choice>
				<Button
					disabled={
						!props.may('/roster.ApiKeyService/Issue') ||
						alias === '' ||
						methods.trim() === ''
					}
					onClick={() => {
						void props.writes.apiKey
							.issue({
								whose: { case: 'holder', value: who },
								alias,
								methods: methods
									.split(',')
									.map((v) => v.trim())
									.filter((v) => v !== ''),
								dateExpired: expiresAt(expires),
							})
							.then((r) => {
								props.say({ kind: 'secret', text: r.token })
								setAlias('')
								setMethods('')
								const row = r.key
								if (row !== undefined) setMade((was) => [...was, keyOf(row)])
							})
							.catch(bad)
					}}
				>
					mint a key
				</Button>
			</div>
		</Section>
	)
}

function Ways(props: {
	ids: SignInIdentity[]
	creds: SignInCredential[]
	may: (method: string) => boolean
}): React.ReactNode {
	// Unlinking is `Identity.Erase`, the verb a person calls about their own
	// and an operator about somebody else's. Taking a way in away is not
	// adding one, so no escalation rule stands in front of it -- only the wall,
	// and the role naming it.
	const unlink = useCall(IdentityService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [bad, setBad] = useState<string | null>(null)

	const ids = props.ids.filter((v) => !gone.includes(uuid(v.id)))

	if (ids.length === 0 && props.creds.length === 0) {
		return <p className="none">no way in at all — nothing to sign in with</p>
	}

	return (
		<NoxTable>
			<TableHeader>
				<TableRow>
					<TableHead>way in</TableHead>
					<TableHead>which</TableHead>
					<TableHead>since</TableHead>
					<TableHead />
				</TableRow>
			</TableHeader>
			<TableBody>
				{props.creds.map((v) => (
					<TableRow key={`c:${v.kind}:${v.name}`}>
						<TableCell>{v.kind}</TableCell>
						<TableCell>{v.name === '' ? <span className="none">the only one</span> : v.name}</TableCell>
						<TableCell>{v.dateRotated === undefined ? 'never changed' : when(v.dateRotated)}</TableCell>
						<TableCell>
							{v.dateUnlocked !== undefined && (
								<span className="bad">closed until {when(v.dateUnlocked)}</span>
							)}
						</TableCell>
					</TableRow>
				))}
				{ids.map((v) => (
					<TableRow key={`i:${uuid(v.id)}`}>
						<TableCell>{v.provider}</TableCell>
						{/* The subject as the provider gave it, and it is not a
						    name: somebody reading this is checking *which
						    account*, and the answer has to be the one the
						    provider would answer with. */}
						<TableCell className="mono">{v.subject}</TableCell>
						<TableCell>{when(v.dateCreated)}</TableCell>
						<TableCell>
							<Button
								disabled={!props.may('/roster.IdentityService/Erase')}
								onClick={() => {
									setBad(null)
									void unlink
										.call({ key: { case: 'id', value: v.id } })
										.then(() => setGone((was) => [...was, uuid(v.id)]))
										.catch((e: unknown) => setBad(e instanceof Error ? e.message : 'no'))
								}}
							>
								unlink
							</Button>
						</TableCell>
					</TableRow>
				))}
			</TableBody>
			{bad !== null && (
				<tfoot>
					<TableRow>
						<TableCell colSpan={4} className="bad">
							{bad}
						</TableCell>
					</TableRow>
				</tfoot>
			)}
		</NoxTable>
	)
}

/**
 * Called is what somebody's directory calls them, where nothing here signs in
 * as that: its id for somebody it matched by their address, kept as it said it
 * and believed by nothing (`Holder.directory_subject`, `docs/scim.md`).
 *
 * Drawn because of what follows from it and is said nowhere else until the
 * day they leave: their directory does not speak for them, so its suspension
 * is refused. Nothing is drawn once an identity carries the subject -- they
 * signed in through the connection, or an operator linked them -- since what
 * was kept is then only what is already above.
 */
function Called(props: { subject: string; ids: SignInIdentity[] }): React.ReactNode {
	if (props.subject === '' || props.ids.some((v) => v.subject === props.subject)) return null

	return (
		<p className="note said">
			their directory calls them <span className="mono">{props.subject}</span>, and nothing here signs in
			as that — so it cannot suspend them. They are linked when they next sign in through it, or by{' '}
			<span className="mono">roster scim adopt</span> at the box
		</p>
	)
}

/**
 * Emails is the addresses roster holds for somebody, and whether anybody
 * checked each.
 *
 * `date_verified` is drawn and never written from here: no request may assert
 * it (`server/core` refuses an `Add` that tries), because an address is where a
 * recovery link goes and "verified" is what a link that came back proves. An
 * operator adding one is adding a **way in** -- the mailbox a reset goes to --
 * so `Email.Add` runs `mayWriteAWayIn` and refuses it for somebody wider than
 * the operator.
 */
function Emails(props: {
	holder: Uint8Array

	// The address their directory last said (`Holder.directory_address`), or
	// empty. Drawn where it is none of the addresses below: a directory saying
	// an address changed does not move it, and the two having drifted apart is
	// what an operator comes here to see.
	said: string
	may: (method: string) => boolean
}): React.ReactNode {
	const who = { key: { case: 'id' as const, value: props.holder } }
	const vs = useQuery(EmailService.method.list, { filters: [{ holder: who }] })
	const add = useCall(EmailService.method.add)
	const erase = useCall(EmailService.method.erase)
	const [gone, setGone] = useState<string[]>([])
	const [bad, setBad] = useState<string | null>(null)

	if (vs.state === 'pending') return <p className="loading">…</p>
	if (vs.state === 'error') return <Failed at={vs.error} />

	const items = (vs.data?.items ?? []).filter((v) => !gone.includes(uuid(v.id)))

	return (
		<Section className="emails">
			<h5>addresses</h5>
			{items.length === 0 ? (
				<p className="none">none — a recovery link has nowhere to go</p>
			) : (
				<NoxTable>
					<TableBody>
						{items.map((v) => (
							<TableRow key={uuid(v.id)}>
								<TableCell className="mono">{v.address}</TableCell>
								<TableCell>
									{v.dateVerified === undefined ? (
										<span className="none">never checked</span>
									) : (
										`checked ${when(v.dateVerified)}`
									)}
								</TableCell>
								<TableCell>
									<Button
										disabled={!props.may('/roster.EmailService/Erase')}
										onClick={() => {
											setBad(null)
											void erase
												.call({ key: { case: 'id', value: v.id } })
												.then(() => setGone((was) => [...was, uuid(v.id)]))
												.catch((e: unknown) => setBad(e instanceof Error ? e.message : 'no'))
										}}
									>
										remove
									</Button>
								</TableCell>
							</TableRow>
						))}
					</TableBody>
				</NoxTable>
			)}
			<Form
				onSubmit={(e) => {
					e.preventDefault()
					const form = e.currentTarget
					const address = String(new FormData(form).get('address') ?? '').trim()
					if (address === '') return

					setBad(null)
					void add
						.call({ holder: who, address })
						.then(() => form.reset())
						.catch((e: unknown) => setBad(e instanceof Error ? e.message : 'no'))
				}}
			>
				<Input name="address" type="email" placeholder="somebody@contoso.com" required />
				<Button type="submit" disabled={add.state === 'pending' || !props.may('/roster.EmailService/Add')}>
					add address
				</Button>
			</Form>
			{props.said !== '' && !items.some((v) => v.address === props.said) && (
				<p className="note said">
					their directory says their address is <span className="mono">{props.said}</span>, which is none
					of these. A link is mailed to an address, so it moves here — by them, or by you
				</p>
			)}
			{bad !== null && <p className="bad">{bad}</p>}
		</Section>
	)
}

/**
 * Profile is what a holder carries about themselves, replaced whole.
 *
 * `Holder.Update` is the narrow write: the profile and the app's own data, and
 * nothing that moves somebody between tenants, renames them into another alias,
 * or changes what they may do. The alias is [Realias], drawn below and granted
 * apart from this. It takes the version this page read, so a form
 * left open while somebody else edited is refused rather than applied to
 * whatever the row became.
 */
function Profile(props: { holder: Holder; may: (method: string) => boolean }): React.ReactNode {
	const update = useCall(HolderService.method.update)
	const [said, say] = useState<{ kind: 'done' | 'bad'; text: string } | null>(null)
	const p = props.holder.profile

	return (
		<Section className="profile">
			<h5>profile</h5>
			{/* From a list, which carries the 64 rendition: drawn at 32 it is sharp. */}
			<Picture Button={Button} holder={props.holder} may={props.may} px={32} />
			<Form
				className="profile"
				onSubmit={(e) => {
					e.preventDefault()
					const f = new FormData(e.currentTarget)
					const s = (k: string) => String(f.get(k) ?? '').trim()

					say(null)
					void update
						.call({
							ref: { key: { case: 'id', value: props.holder.id } },
							dateUpdated: props.holder.dateUpdated,
							profile: {
								displayName: s('display_name'),
								picture: s('picture'),
								department: s('department'),
								title: s('title'),
								employeeNo: s('employee_no'),
								locale: s('locale'),
							},
						})
						.then(() => say({ kind: 'done', text: 'saved' }))
						.catch((e: unknown) => say({ kind: 'bad', text: e instanceof Error ? e.message : 'no' }))
				}}
			>
				<Input name="display_name" placeholder="display name" defaultValue={p?.displayName ?? ''} />
				{/* Bounded as the server bounds them (`server/core/form.go`). */}
				<Input name="department" placeholder="department" maxLength={256} defaultValue={p?.department ?? ''} />
				<Input name="title" placeholder="title" maxLength={256} defaultValue={p?.title ?? ''} />
				<Input name="employee_no" placeholder="employee no" maxLength={64} defaultValue={p?.employeeNo ?? ''} />
				<Input name="locale" placeholder="locale, e.g. ko-KR" defaultValue={p?.locale ?? ''} />
				<Input name="picture" placeholder="picture url" defaultValue={p?.picture ?? ''} />
				<Button type="submit" disabled={update.state === 'pending' || !props.may('/roster.HolderService/Update')}>
					save profile
				</Button>
			</Form>
			{said?.kind === 'done' && <p className="note">{said.text}</p>}
			{said?.kind === 'bad' && <p className="bad">{said.text}</p>}
		</Section>
	)
}

/**
 * EnrolFor is the operator's half of a second factor: made for somebody, and
 * answered with once.
 */
function EnrolFor(props: {
	holder: Uint8Array
	writes: Writes
	may: (method: string) => boolean
	say: (v: { kind: 'secret' | 'done' | 'bad'; text: string } | null) => void
}): React.ReactNode {
	const [name, setName] = useState('')

	return (
		<span className="enrol">
			<Input placeholder="factor name, e.g. phone" value={name} onChange={(e) => setName(e.target.value)} />
			<Button
				disabled={!props.may('/roster.CredentialService/Enrol')}
				onClick={() => {
					props.say(null)
					void props.writes.credential
						.enrol({ holder: { key: { case: 'id', value: props.holder } }, kind: 'totp', name })
						.then((r) => {
							setName('')
							props.say({ kind: 'secret', text: r.uri })
						})
						.catch((e: unknown) => props.say({ kind: 'bad', text: e instanceof Error ? e.message : 'no' }))
				}}
			>
				enrol a factor
			</Button>
		</span>
	)
}

function Failed(props: { at: unknown }): React.ReactNode {
	return <p className="bad">{props.at instanceof Error ? props.at.message : 'no'}</p>
}
