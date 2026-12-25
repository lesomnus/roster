import { spawnSync } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

import { afterEach, beforeEach, expect, test } from 'vitest'

import * as rstr from '../src/rstr/index.js'

const script = fileURLToPath(new URL('../scripts/gen.mjs', import.meta.url))

let dir: string
beforeEach(() => {
	dir = mkdtempSync(join(tmpdir(), 'roster-gen-'))
})
afterEach(() => rmSync(dir, { recursive: true, force: true }))

const run = (files: Record<string, string>) => {
	const tree = {
		'roster/payday/holder_svc_pb.ts': '',
		'app/email_svc_pb.ts': '',
		'app/apikey_svc_pb.ts': '',
		...files,
	}
	for (const [name, text] of Object.entries(tree)) {
		mkdirSync(dirname(join(dir, 'from', name)), { recursive: true })
		writeFileSync(join(dir, 'from', name), text)
	}

	return spawnSync(process.execPath, [script, join(dir, 'from'), join(dir, 'to')], { encoding: 'utf8' })
}

test('what is copied is the three services and everything they import, followed to the end, and nothing else', () => {
	const got = run({
		'app/email_svc_pb.ts': 'import type { A } from "../a_pb.js";\nimport type { M } from "@bufbuild/protobuf";\n',
		'a_pb.ts': 'import {\n  b,\n} from "./b_pb.js";\nimport { t } from "@bufbuild/protobuf/wkt";\n',
		'b_pb.ts': 'export * from "./a_pb.js";\n/**\n * read from "elsewhere"\n */\n',
		'c_pb.ts': '',
	})

	expect(got.stderr).toBe('')
	expect(got.status).toBe(0)
	expect(readFileSync(join(dir, 'to/a_pb.ts'), 'utf8')).toContain('b_pb.js')
	expect(existsSync(join(dir, 'to/b_pb.ts'))).toBe(true)
	expect(existsSync(join(dir, 'to/app/apikey_svc_pb.ts'))).toBe(true)
	expect(existsSync(join(dir, 'to/c_pb.ts'))).toBe(false)
})

test.each([
	['another package', 'import { x } from "@bufbuild/other";\n'],
	['one whose name only begins alike', 'import { x } from "@bufbuild/protobuf-extra";\n'],
	['a subpath import', 'import { x } from "#lib/x.js";\n'],
	['one imported for its effect', 'import "somewhere";\n'],
	['a file outside the generated ones', 'import { x } from "../../lib/x.js";\n'],
	['a file that is not there', 'import { x } from "./x_pb.js";\n'],
])('a file that imports %s is refused, and nothing is copied', (_, text) => {
	const got = run({ 'app/apikey_svc_pb.ts': text })

	expect(got.status).toBe(1)
	expect(got.stderr).toMatch(/^gen: /)
	expect(existsSync(join(dir, 'to'))).toBe(false)
})

test('rstr has the three services, the three rows, and the methods an app\'s server answers', () => {
	const methods = (v: { methods: { name: string }[] }) => v.methods.map((m) => m.name)

	expect(rstr.HolderService.typeName).toBe('roster.HolderService')
	expect(methods(rstr.HolderService)).toEqual(expect.arrayContaining(['Get', 'Portrait']))
	expect(methods(rstr.EmailService)).toEqual(expect.arrayContaining(['List']))
	expect(methods(rstr.ApiKeyService)).toEqual(expect.arrayContaining(['Get', 'List', 'Revoke']))
	expect([rstr.HolderSchema, rstr.EmailSchema, rstr.ApiKeySchema].map((v) => v.typeName)).toEqual([
		'roster.Holder',
		'roster.Email',
		'roster.ApiKey',
	])
})
