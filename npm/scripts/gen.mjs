// The generated files `src/rstr/` re-exports, copied from `ts/gen/` into
// `gen/`, which git ignores: three services' files and everything they import,
// followed to the end.
//
// Copied and not generated again, so that an app's page and roster's own pages
// are written by one run of one generator from the same protos; and not
// committed a second time, so that there is nothing to fall behind. The files
// are computed and not listed, and follow the protos.
//
// It fails where one of them imports anything but `@bufbuild/protobuf` or
// another file of `ts/gen/`: whatever that was, an app would have to install it.
//
//     node scripts/gen.mjs [<from> <to>]
import { cpSync, existsSync, mkdirSync, readFileSync, rmSync } from 'node:fs'
import { dirname, join, relative, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'

const entries = [
	'roster/payday/holder_svc_pb.ts',
	'app/email_svc_pb.ts',
	'app/apikey_svc_pb.ts',
]

const here = dirname(fileURLToPath(import.meta.url))
const from = resolve(process.argv[2] ?? join(here, '../../ts/gen'))
const to = resolve(process.argv[3] ?? join(here, '../gen'))

function fail(message) {
	console.error(`gen: ${message}`)
	process.exit(1)
}

// Every specifier a file imports or re-exports from. The generator writes each
// statement from the start of a line, and a comment never starts one with
// either word.
const statement = /^(?:import|export)\s(?:[^"';=]*?\sfrom\s+)?["']([^"']+)["']/gm

const closure = new Set()
const left = [...entries]
for (let file = left.pop(); file !== undefined; file = left.pop()) {
	if (closure.has(file)) continue
	if (!existsSync(join(from, file))) fail(`there is no ${file} in ${from}`)
	closure.add(file)

	for (const [, specifier] of readFileSync(join(from, file), 'utf8').matchAll(statement)) {
		if (specifier === '@bufbuild/protobuf' || specifier.startsWith('@bufbuild/protobuf/')) continue

		const next = relative(from, resolve(from, dirname(file), specifier))
		if (!specifier.startsWith('.') || next.startsWith('..')) {
			fail(`${file} imports ${specifier}, which is neither @bufbuild/protobuf nor a file of ${from}`)
		}
		left.push(next.split(sep).join('/').replace(/\.js$/, '.ts'))
	}
}

rmSync(to, { recursive: true, force: true })
for (const file of closure) {
	mkdirSync(dirname(join(to, file)), { recursive: true })
	cpSync(join(from, file), join(to, file))
}
console.log(`gen: ${closure.size} files`)
