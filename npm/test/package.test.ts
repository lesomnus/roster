// The package as an app gets it: compiled, packed, and installed somewhere that
// has nothing else. `dist/` is written here, so whatever reads it is here too.
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

import { afterAll, beforeAll, expect, test } from 'vitest'

const root = fileURLToPath(new URL('..', import.meta.url))

let app: string

// Without what an npm that runs these tests says to its scripts: under `npm pack
// --dry-run`, whose `prepack` they are, the pack below would write nothing.
const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/^npm_/i.test(name)))

function run(cwd: string, command: string, ...args: string[]): string {
	try {
		return execFileSync(command, args, { cwd, env, encoding: 'utf8', stdio: 'pipe' })
	} catch (err) {
		const { stdout, stderr } = err as { stdout: string; stderr: string }
		throw new Error(`${command} ${args.join(' ')}\n${stdout}${stderr}`)
	}
}

// What an app installs beside the package, from this package's own.
function beside(...names: string[]) {
	for (const name of names) {
		mkdirSync(dirname(join(app, 'node_modules', name)), { recursive: true })
		symlinkSync(join(root, 'node_modules', name), join(app, 'node_modules', name))
	}
}

beforeAll(() => {
	app = mkdtempSync(join(tmpdir(), 'roster-npm-'))
	run(root, 'npm', 'run', 'compile')

	// Not its own scripts: `prepack` runs these tests.
	run(root, 'npm', 'pack', '--ignore-scripts', '--pack-destination', app)
	const packed = readdirSync(app).find((v) => v.endsWith('.tgz'))!
	writeFileSync(join(app, 'package.json'), JSON.stringify({ private: true, type: 'module' }))

	// Offline, since it depends on nothing: one that came to would fail here.
	run(app, 'npm', 'install', '--offline', '--no-audit', '--no-fund', join(app, packed))
}, 120_000)
afterAll(() => rmSync(app, { recursive: true, force: true }))

test('installed by itself, the picture is drawn with nothing beside it', () => {
	expect(readdirSync(join(app, 'node_modules')).filter((v) => !v.startsWith('.'))).toEqual(['@lesomnus'])

	const got = run(
		app,
		process.execPath,
		'--input-type=module',
		'-e',
		`import { identiconSvg } from '@lesomnus/roster'; console.log(identiconSvg(undefined, 28))`,
	)
	expect(got).toContain('<svg ')
})

test('in an empty TypeScript project it type-checks, and a page is answered a holder by a client it types', () => {
	beside('@bufbuild/protobuf', '@connectrpc/connect', '@types/react', 'react')

	writeFileSync(
		join(app, 'main.ts'),
		`import { create } from '@bufbuild/protobuf'
import { createClient, createRouterTransport } from '@connectrpc/connect'
import { type Holder, HolderSchema, HolderService } from '@lesomnus/roster/rstr'

const transport = createRouterTransport(({ service }) => {
	service(HolderService, { get: () => create(HolderSchema, { name: 'Erin' }) })
})
const holder: Holder = await createClient(HolderService, transport).get({})
const name: string = holder.name
console.log(name)
`,
	)
	writeFileSync(
		join(app, 'page.tsx'),
		`import { type Identicon as Drawn, identicon } from '@lesomnus/roster'
import { HolderAvatar, Identicon } from '@lesomnus/roster/react'

const drawn: Drawn = identicon(new Uint8Array(16))
export const page = <><HolderAvatar id="" shape="app" size={24} label={drawn.fill} /><Identicon id={null} /></>

// @ts-expect-error: a shape there is none of, so the declarations were read.
export const wrong = <HolderAvatar id="" shape="team" />
`,
	)

	const tsc = join(root, 'node_modules/typescript/bin/tsc')
	const options = ['--strict', '--target', 'ES2022', '--lib', 'ES2022,DOM', '--jsx', 'react-jsx']
	const files = ['main.ts', 'page.tsx']
	// As a bundler resolves it, and as Node does, which writes what is run.
	run(app, process.execPath, tsc, ...options, '--module', 'ESNext', '--moduleResolution', 'bundler', '--noEmit', ...files)
	run(app, process.execPath, tsc, ...options, '--module', 'NodeNext', ...files)

	expect(run(app, process.execPath, 'main.js')).toBe('Erin\n')
}, 120_000)

test('nothing published imports from outside the package but react and @bufbuild/protobuf', () => {
	const outside = new Set<string>()
	let read = 0
	for (const file of readdirSync(join(root, 'dist'), { recursive: true, encoding: 'utf8' })) {
		if (!/\.(js|d\.ts)$/.test(file)) continue
		read++

		// Every way a specifier is written: a statement's, and a call's or a type's.
		const text = readFileSync(join(root, 'dist', file), 'utf8')
		for (const [, , specifier] of text.matchAll(
			/(^\s*(?:import|export)\s(?:[^"';=]*?\sfrom\s+)?|\bimport\()["']([^"']+)["']/gm,
		)) {
			if (!specifier!.startsWith('.')) outside.add(specifier!)
		}
	}

	expect(read).toBeGreaterThan(60)
	expect([...outside].sort()).toEqual([
		'@bufbuild/protobuf',
		'@bufbuild/protobuf/codegenv2',
		'@bufbuild/protobuf/wkt',
		'react',
		'react/jsx-runtime',
	])
})
