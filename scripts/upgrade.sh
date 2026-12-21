#!/usr/bin/env bash
# An upgrade, rehearsed: the databases one build made, brought up by another.
#
# Every other gate migrates a database that is empty, and the failure an upgrade
# has is one an empty database cannot have: a column that comes to a table that
# already has rows. Three NOT NULL columns with no default came between two
# releases of the one deployment, and its init container would not have
# finished -- SQLite refuses `ADD COLUMN … NOT NULL` with nothing to put in the
# rows already there, as Postgres does for any table that is not empty. Every
# gate was green the whole time, because none of them had seen a row.
#
# So BEFORE makes what a deployment has: an operator (`init`), the declared
# rows, the Login App's provision, a person with a password and a key, a start,
# and the trail moved into an archive. Then this puts a row into every table
# still empty -- the shape of the data does not matter to a migration, only that
# there is some -- and NOW starts on the result twice, the way the init
# container and `serve` do on every start. And then it reads back what an
# upgrade must not lose: NOW serving, the key answers `MeService/Get` and the
# person's password verifies, where a wrong one does not; the operator is
# still somebody `--as` names; the person's name, a column of a table that
# changed since OLDEST, reads back as BEFORE wrote it; and `roster trail verify
# --full` finds the archive BEFORE wrote as the account says.
#
# What it does not prove: anything of PostgreSQL, which a deployment of two
# replicas runs on -- the type of a column changed under rows, which SQLite
# takes and PostgreSQL refuses, is not seen here; a unique index over rows
# that repeat, since a table here holds one made-up row or a few real ones and
# nothing repeats; a default changed, or a column renamed that nobody
# declared, unless it is one of the few values read back; and what NOW does
# with the old rows once it serves, beyond the calls above.
#
#     ./scripts/upgrade.sh BEFORE NOW
#
# Each is a directory with a build's `roster` in it. CI's `upgrade` job runs
# this twice (`.github/workflows/ci.yml`): from the build a change comes after
# -- a pull request's base, or what `main` was before a push -- and from the
# oldest build a deployment runs, OLDEST, which the job names. At a desk a
# build is a worktree and a `go build`:
#
#     git worktree add --detach /tmp/before <commit>
#     (cd /tmp/before && go build -o /tmp/bin-before/ ./cmd/roster)
#     go build -o /tmp/bin-now/ ./cmd/roster
#     ./scripts/upgrade.sh /tmp/bin-before /tmp/bin-now
#
# BEFORE and NOW are of one compatibility epoch (`.github/compat-epoch`). A
# change to what roster stores carries what is stored, and this is where that is
# rehearsed; the epoch moves only where what an earlier build stored cannot be
# read by the next one, on the owner's word (CLAUDE.md), and the job builds no
# BEFORE of another epoch: it says why and passes, since what this would find
# there is what the owner allowed.
#
# SQLite, because that is what the deployment it was written for runs, and what
# fills the empty tables is SQLite's own catalogue.
set -o errexit
set -o pipefail

before="${1:?usage: scripts/upgrade.sh BEFORE NOW}"
now="${2:?usage: scripts/upgrade.sh BEFORE NOW}"
for b in "${before}" "${now}"; do
	if [ ! -x "${b}/roster" ]; then
		echo "upgrade: ${b} has no roster: BEFORE and NOW are each a directory with a build's roster in it" >&2
		exit 2
	fi
done
before="$(cd "${before}" && pwd)"
now="$(cd "${now}" && pwd)"

work="$(mktemp -d)"
pids=()
cleanup() {
	kill "${pids[@]}" 2>/dev/null || true
	wait 2>/dev/null || true
	rm -rf "${work}"
}
trap cleanup EXIT

die() {
	echo "upgrade: $1" >&2
	exit 1
}

# A deployment, as little of one as starts: both planes on SQLite, the Login App
# with its key from `login provision`, a tenant with a name and a directory,
# and an archive of the trail with its account signed and heard by the log.
# Every listener on port 0, so nothing here collides with anything on the
# machine. Hydra is nowhere, which nothing in a start asks about.
mkdir -p "${work}/data" "${work}/control" "${work}/run" "${work}/archive"
openssl genpkey -algorithm ed25519 -out "${work}/run/checkpoints.pem" 2>/dev/null \
	|| die "openssl could not make the key the archive's account is signed with"
pragmas='_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_txlock=immediate&_timefmt=auto'
cat >"${work}/resources.yaml" <<EOF
resources:
  - kind: Tenant
    alias: acme
    name: Acme
  - kind: Connection
    tenant: acme
    name: idp
    issuer: https://idp.example.test
    client_id: roster
    scopes: [email, profile]
  - kind: Host
    tenant: acme
    name: acme.example.test
EOF
cat >"${work}/config.yaml" <<EOF
resources: [${work}/resources.yaml]
server:
  addr: 127.0.0.1:0
db:
  driver: sqlite3
  dsn: "file:${work}/data/roster.db?${pragmas}"
  migrate: true
watch:
  broker: memory
spin:
  lease: local
control:
  db:
    driver: sqlite3
    dsn: "file:${work}/control/roster-control.db?${pragmas}"
    migrate: true
  watch:
    broker: memory
  addr: 127.0.0.1:0
login:
  addr: 127.0.0.1:0
  insecure: true
  hydra:
    admin: http://127.0.0.1:9
  deployment_key: \${file:${work}/run/login-app.key}
  base: https://login.example.test
  remember: 8h
audit:
  archive: ${work}/archive
  checkpoints:
    key: ${work}/run/checkpoints.pem
    witnesses: ["log:"]
EOF

# What a deployment hands the process rather than writes in the file. And a
# digest key, so that the trail keeps a digest of every row and `trail rows`
# can say whether a row NOW's migration changed is what the trail says it is:
# a migration that wrote a row past the trail is a finding for every row it
# wrote, which is what #692's carry was until a deployment that keeps digests
# would have found it.
export ROSTER_VOUCH_KEYS="one:$(head -c 32 /dev/urandom | base64)"
export ROSTER_AUDIT_DIGEST_KEY="base64:$(head -c 32 /dev/urandom | base64)"

# serving runs `serve` from one binary until it is answering, and leaves it
# running: its process is `served`, and the address of its data plane
# `answering`. A process that exits first is a start that failed, and its log
# says why.
serving() {
	local bin="$1" log="$2"
	"${bin}" --config "${work}/config.yaml" serve >"${log}" 2>&1 &
	served=$!
	pids+=("${served}")

	local i=0
	until grep -q 'grpc - addr' "${log}"; do
		kill -0 "${served}" 2>/dev/null || { cat "${log}" >&2; die "${bin} did not start"; }
		i=$((i + 1))
		[ "${i}" -lt 60 ] || { cat "${log}" >&2; die "${bin} did not answer within a minute"; }
		sleep 1
	done
	answering="$(grep -o 'grpc - addr=[^ ]*' "${log}" | head -n 1)"
	answering="${answering#grpc - addr=}"
}

stop() {
	kill "${served}" 2>/dev/null || true
	wait "${served}" 2>/dev/null || true
}

# start runs `serve` from one binary until it is answering, and stops it.
start() {
	local bin="$1" log="$2"
	serving "${bin}" "${log}"

	# And it is still up a moment later, past whatever runs once it is.
	sleep 2
	kill -0 "${served}" 2>/dev/null || { cat "${log}" >&2; die "${bin} stopped after it started"; }
	stop
}

# at runs one command of a build at the box, as the operator `init` made.
at() {
	local bin="$1"
	shift
	"${bin}" --config "${work}/config.yaml" --as admin "$@"
}

# over runs one command of a build over the wire, to the process `serving`
# started, with the key BEFORE minted -- or the one `key` names.
key="${work}/run/kept.key"
over() {
	local bin="$1"
	shift
	cat >"${work}/client.yaml" <<EOF
client:
  addr: "${answering}"
  insecure: true
  auth:
    scheme: bearer
    credential: \${file:${key}}
EOF
	"${bin}" --config "${work}/client.yaml" "$@"
}

# What BEFORE writes and NOW reads back. The password is chosen here rather
# than generated, so that NOW can be asked it.
password='correct horse battery upgraded'
name='Kim, kept through an upgrade'

provision() {
	local bin="$1" log="$2"
	"${bin}" --config "${work}/config.yaml" login provision --out "${work}/run" >"${log}" 2>&1 \
		|| { cat "${log}" >&2; die "${bin} login provision failed"; }
}

echo "== ${before} makes a deployment"
# The operator first, as `docs/operating.md` puts a deployment up: OLDEST's
# `init` after `login provision` is refused, `Role already exists`. Its
# password is this one's, read from stdin, since what `init` generates is
# printed in words that changed between builds.
printf '%s' "${password}" | "${before}/roster" --config "${work}/config.yaml" init --password-stdin >"${work}/old-init.log" 2>&1 \
	|| { cat "${work}/old-init.log" >&2; die "${before} init failed"; }

# A first start applies the declared rows, which is what gives `provision` a
# tenant to provision in; then a start the way every one after it goes.
start "${before}/roster" "${work}/old-0.log"
provision "${before}/roster" "${work}/old-1.log"

# A person with a password and a name, and a key: each by BEFORE's own
# commands, all of which OLDEST has. The key is the tenant administrator's,
# who holds what it allows -- a key hands out nothing its holder does not --
# and asks after a password as a front door does.
at "${before}/roster" holder add @acme/kim "{\"name\":\"${name}\"}" >"${work}/old-kim.log" 2>&1 \
	|| { cat "${work}/old-kim.log" >&2; die "${before} could not add a person"; }
printf '%s' "${password}" | at "${before}/roster" vouch set --password-stdin @acme/kim >>"${work}/old-kim.log" 2>&1 \
	|| { cat "${work}/old-kim.log" >&2; die "${before} could not set a password"; }
at "${before}/roster" key add --tenant acme --holder admin --name kept \
	--allow /roster.MeService/Get,/roster.VouchService/Verify 2>"${work}/old-key.log" | tr -d '\n' >"${work}/run/kept.key" \
	|| { cat "${work}/old-key.log" >&2; die "${before} could not mint a key"; }
[ -s "${work}/run/kept.key" ] || { cat "${work}/old-key.log" >&2; die "${before} printed no key"; }

# And a picture, which BEFORE keeps where it keeps one. A build of any of three
# kinds is BEFORE: one that keeps the picture on the row (OLDEST, and every
# build before #692), one that keeps it as files (from #692), and one that
# keeps it as an edit (from #780). NOW carries nothing the first two kept: on
# the owner's word, no deployment had a picture (CLAUDE.md), so each reads as
# none. What the third kept NOW reads as it is. A square PNG of 300 pixels,
# made here, so that nothing about it is a guess.
face() {
	python3 - "$1" "$2" <<'PY'
import struct, sys, zlib
side, blue = 300, int(sys.argv[2])
raw = b"".join(b"\x00" + b"".join(bytes((x % 256, y % 256, blue)) for x in range(side)) for y in range(side))
def chunk(kind, data):
    return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xffffffff)
png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", side, side, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b"")
open(sys.argv[1], "wb").write(png)
PY
}
face "${work}/run/face.png" 120
face "${work}/run/other.png" 30

# portray gives somebody the picture in a file, by one build's own command,
# or takes theirs away where the file is empty.
portray() {
	local bin="$1" who="$2" png="$3" updated
	updated="$(at "${bin}" holder get -o json "${who}" 2>>"${work}/portray.log" | jq -c .dateUpdated)" \
		|| { cat "${work}/portray.log" >&2; die "${bin} cannot read ${who}"; }
	jq -n --argjson at "${updated}" --rawfile face <(base64 -w0 "${png}") \
		'{dateUpdated: $at} + (if $face == "" then {} else {image: $face} end)' >"${work}/run/portray.json"
	at "${bin}" holder portray "${who}" - <"${work}/run/portray.json" >>"${work}/portray.log" 2>&1 \
		|| { cat "${work}/portray.log" >&2; die "${bin} could not portray ${who}"; }
}

# Which kind BEFORE is, from what it did with the picture it was just given:
# `row` where its holder answers the renditions it keeps on the row, `edit`
# where it answers an edit's variants, `files` where it answers the files it
# refers to.
portray "${before}/roster" @acme/kim "${work}/run/face.png"
at "${before}/roster" holder get -o json @acme/kim >"${work}/run/kim-before.json" 2>>"${work}/portray.log" \
	|| { cat "${work}/portray.log" >&2; die "${before} cannot read the person it pictured"; }
if jq -e '[.portrait.renditions[]?] | length > 0' "${work}/run/kim-before.json" >/dev/null; then
	kind=row
elif jq -e '[.portrait.variants[]?] | length > 0' "${work}/run/kim-before.json" >/dev/null; then
	kind=edit
elif jq -e '.portraitSmall.ref // empty' "${work}/run/kim-before.json" >/dev/null; then
	kind=files
else
	die "${before} kept no picture of @acme/kim, on the row, as files or as an edit"
fi
echo "   ${before} keeps a picture: $(case "${kind}" in row) echo "on the row" ;; files) echo "as files" ;; edit) echo "as an edit" ;; esac)"

# kept writes what a build keeps of somebody into PREFIX-SMALL.jpg and
# PREFIX-LARGE.jpg: a BEFORE that keeps it on the row, the largest rendition it
# kept -- its 128 -- at both; otherwise what the build's own `holder portrait`
# answers at each.
kept() {
	local bin="$1" who="$2" prefix="$3" size
	if [ "${kind}" = row ] && [ "${bin}" = "${before}/roster" ]; then
		at "${bin}" holder get -o json "${who}" 2>>"${work}/portray.log" \
			| jq -r '[.portrait.renditions[]] | max_by(.size) | .uri | sub("^data:image/jpeg;base64,"; "")' \
			| base64 -d >"${prefix}-SMALL.jpg" \
			|| { cat "${work}/portray.log" >&2; die "${bin} kept no picture of ${who}"; }
		cp "${prefix}-SMALL.jpg" "${prefix}-LARGE.jpg"
	else
		for size in SMALL LARGE; do
			at "${bin}" holder portrait -o json "${who}" "{\"size\":\"PORTRAIT_SIZE_${size}\"}" 2>>"${work}/portray.log" \
				| jq -r .image | base64 -d >"${prefix}-${size}.jpg" \
				|| { cat "${work}/portray.log" >&2; die "${bin} kept no picture of ${who}"; }
		done
	fi
	[ -s "${prefix}-SMALL.jpg" ] && [ -s "${prefix}-LARGE.jpg" ] || die "${bin} kept no picture of ${who}"
}

# answers is NOW's picture of somebody at each size, byte for byte what
# `kept` wrote of them.
#
# none is NOW answering no picture of somebody: no variant of a portrait or a
# banner on the row, and `Portrait` at each size `NotFound`.
none() {
	local who="$1" size
	at "${now}/roster" holder get -o json "${who}" >"${work}/run/none.json" 2>"${work}/new-none.log" \
		|| { cat "${work}/new-none.log" >&2; die "${now} cannot read ${who}"; }
	jq -e '([.portrait.variants[]?] | length) == 0 and ([.banner.variants[]?] | length) == 0' "${work}/run/none.json" >/dev/null \
		|| { cat "${work}/run/none.json" >&2; die "${now} keeps a picture of ${who}"; }
	for size in SMALL LARGE; do
		if at "${now}/roster" holder portrait -o json "${who}" "{\"size\":\"PORTRAIT_SIZE_${size}\"}" >"${work}/new-none.log" 2>&1; then
			cat "${work}/new-none.log" >&2
			die "${now} answers a picture of ${who} at ${size}"
		fi
		grep -qi 'not.\?found' "${work}/new-none.log" \
			|| { cat "${work}/new-none.log" >&2; die "${now} answers ${who}'s picture at ${size} with something other than NotFound"; }
	done
}
answers() {
	local who="$1" prefix="$2" size
	for size in SMALL LARGE; do
		at "${now}/roster" holder portrait -o json "${who}" "{\"size\":\"PORTRAIT_SIZE_${size}\"}" 2>"${work}/new-portrait.log" \
			| jq -r .image | base64 -d >"${work}/run/now-${size}.jpg" \
			|| { cat "${work}/new-portrait.log" >&2; die "${now} answers no picture of ${who}"; }
		cmp -s "${prefix}-${size}.jpg" "${work}/run/now-${size}.jpg" \
			|| die "the picture of ${who} ${now} answers at ${size} is not the one ${before} kept"
	done
}

kept "${before}/roster" @acme/kim "${work}/run/kim"

# And a banner beside it, where BEFORE keeps one (#769 on; OLDEST does not): a
# PNG 600 by 200, which a build keeps at its own size.
banner=no
if at "${before}/roster" holder --help 2>/dev/null | grep -q 'change-banner'; then
	python3 - "${work}/run/banner.png" <<'PY'
import struct, sys, zlib
w, h = 600, 200
raw = b"".join(b"\x00" + b"".join(bytes((x % 256, 60, y % 256)) for x in range(w)) for y in range(h))
def chunk(kind, data):
    return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data) & 0xffffffff)
png = b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress(raw)) + chunk(b"IEND", b"")
open(sys.argv[1], "wb").write(png)
PY
	updated="$(at "${before}/roster" holder get -o json @acme/kim 2>>"${work}/portray.log" | jq -c .dateUpdated)"
	jq -n --argjson at "${updated}" --rawfile b <(base64 -w0 "${work}/run/banner.png") \
		'{dateUpdated: $at, image: $b}' >"${work}/run/banner.json"
	at "${before}/roster" holder change-banner @acme/kim - <"${work}/run/banner.json" >>"${work}/portray.log" 2>&1 \
		|| { cat "${work}/portray.log" >&2; die "${before} could not give @acme/kim a banner"; }
	banner=yes
	echo "   ${before} keeps a banner"
fi

# And somebody whose picture BEFORE gave and took away before the upgrade,
# whom NOW never saw with one.
: >"${work}/run/none.png"
at "${before}/roster" holder add @acme/nan '{}' >>"${work}/old-kim.log" 2>&1 \
	|| { cat "${work}/old-kim.log" >&2; die "${before} could not add a person"; }
portray "${before}/roster" @acme/nan "${work}/run/face.png"
portray "${before}/roster" @acme/nan "${work}/run/none.png"

start "${before}/roster" "${work}/old-2.log"

# And the trail, written so far, into the archive: what NOW is to find as the
# account BEFORE kept of it says. Up to a second ago, since `--older-than`
# refuses a window of nothing.
sleep 1
at "${before}/roster" trail prune --before "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"${work}/old-prune.log" 2>&1 \
	|| { cat "${work}/old-prune.log" >&2; die "${before} could not move the trail into its archive"; }

echo "== and a row in every table it left empty"
python3 - "${work}/data/roster.db" "${work}/control/roster-control.db" <<'PY'
import sqlite3, sys, uuid

# One row per empty table, made from the catalogue: whatever a NOT NULL column
# without a default needs, by its declared type, and a parent's key for a
# foreign one. Nothing reads these rows but the migration, and a migration
# cares that they are there, not what they say.
def value(decl):
    t = (decl or "").lower()
    if "uuid" in t:
        return str(uuid.uuid4())
    if "int" in t or "bool" in t:
        return 0
    if "real" in t or "double" in t or "float" in t or "decimal" in t or "numeric" in t:
        return 0.0
    if "date" in t or "time" in t:
        return "2026-01-01T00:00:00Z"
    if "json" in t:
        return b"null"
    if "blob" in t or "byte" in t:
        return b"\x00"
    return "x"

for path in sys.argv[1:]:
    db = sqlite3.connect(path)
    db.execute("PRAGMA foreign_keys = ON")
    tables = [r[0] for r in db.execute(
        "SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")]
    parents = {t: {r[2] for r in db.execute(f'PRAGMA foreign_key_list("{t}")') if r[2] != t} for t in tables}

    filled, order = set(), []
    while len(order) < len(tables):
        ready = [t for t in tables if t not in filled and parents[t] <= filled | {p for p in parents[t] if p not in tables}]
        if not ready:
            sys.exit(f"upgrade: {path}: the foreign keys among {sorted(set(tables) - filled)} go round")
        for t in ready:
            filled.add(t)
            order.append(t)

    seeded = 0
    for t in order:
        if db.execute(f'SELECT count(*) FROM "{t}"').fetchone()[0] > 0:
            continue
        fks = {r[3]: (r[2], r[4]) for r in db.execute(f'PRAGMA foreign_key_list("{t}")')}
        names, values, own = [], [], {}
        for _, name, decl, notnull, default, pk in db.execute(f'PRAGMA table_info("{t}")'):
            if name in fks:
                parent, key = fks[name]
                if parent == t:
                    continue
                row = db.execute(f'SELECT "{key}" FROM "{parent}" LIMIT 1').fetchone()
                if row is None:
                    if notnull:
                        sys.exit(f"upgrade: {path}: {t}.{name} needs a row of {parent}, which has none")
                    continue
                v = row[0]
            elif pk or (notnull and default is None):
                v = value(decl)
            else:
                continue
            own[name] = v
            names.append(f'"{name}"')
            values.append(v)
        # A key that names its own row, which is the one a self-reference can.
        for _, _, parent, name, key, *_ in db.execute(f'PRAGMA foreign_key_list("{t}")'):
            if parent == t and key in own:
                names.append(f'"{name}"')
                values.append(own[key])
        db.execute(f'INSERT INTO "{t}" ({", ".join(names)}) VALUES ({", ".join("?" * len(values))})', values)
        seeded += 1
    db.commit()
    print(f"   {path.rsplit('/', 1)[-1]}: {seeded} of {len(tables)} tables were empty")
PY

echo "== ${now} starts on them, twice"
for n in 1 2; do
	provision "${now}/roster" "${work}/new-${n}-provision.log"
	start "${now}/roster" "${work}/new-${n}-serve.log"
	echo "   start ${n}: ok"
done

echo "== and reads back what ${before} wrote"
serving "${now}/roster" "${work}/new-3-serve.log"
over "${now}/roster" me get >"${work}/new-me.log" 2>&1 \
	|| { cat "${work}/new-me.log" >&2; die "the key ${before} minted is not answered by MeService/Get"; }
grep -q '^alias[[:space:]]*admin$' "${work}/new-me.log" \
	|| { cat "${work}/new-me.log" >&2; die "the key ${before} minted is answered as somebody else"; }
echo "   the key: answered"
printf '%s' "${password}" | over "${now}/roster" vouch verify --secret-stdin @acme/kim >"${work}/new-verify.log" 2>&1 \
	|| { cat "${work}/new-verify.log" >&2; die "the password ${before} set does not verify"; }
if printf '%s' "not ${password}" | over "${now}/roster" vouch verify --secret-stdin @acme/kim >>"${work}/new-verify.log" 2>&1; then
	die "a password ${before} never set verifies"
fi
echo "   the password: verifies, and another does not"
stop

at "${now}/roster" key list >"${work}/new-operator.log" 2>&1 \
	|| { cat "${work}/new-operator.log" >&2; die "the operator ${before} made is not somebody --as names"; }
echo "   the operator: there"

# A column the person's table had when BEFORE wrote it, read back by NOW. The
# table took three columns between OLDEST and this, which on SQLite may be a
# table made again and its rows copied.
kept="$(at "${now}/roster" holder get -o json @acme/kim 2>"${work}/new-kim.log" | jq -r .name)" \
	|| { cat "${work}/new-kim.log" >&2; die "${now} cannot read the person ${before} made"; }
[ "${kept}" = "${name}" ] || die "the person's name was \"${name}\" and reads back \"${kept}\""
echo "   the person's name: as it was written"

# The picture. Where BEFORE keeps it as an edit, what NOW answers at each size
# is what BEFORE kept, byte for byte. Where it kept it otherwise, NOW carries
# none of it (#780): the person has no picture and no banner.
if [ "${kind}" = edit ]; then
	answers @acme/kim "${work}/run/kim"
	echo "   the person's picture: the same bytes at both sizes"
else
	none @acme/kim
	echo "   the person's picture and banner ${before} kept: not carried, none"
fi
none @acme/nan
echo "   a picture taken away before the upgrade: none"

# What the migration left is what the trail says of it. NOW's migration writes
# no row: where BEFORE kept a picture NOW does not read, the rows it gave one
# -- kim, and nan, whose picture it took away -- are found to differ, since
# what the trail sealed of each is a field NOW reads as nothing, and are
# accepted, as docs/operating.md § Pictures says; then nothing differs. The
# rows made up above are no row of the trail's, and are said as that, which
# is not this.
differs() {
	local bin="$1" log="$2"
	at "${bin}" trail rows >"${log}" 2>&1 || true
	if grep -q '^differs ' "${log}"; then
		cat "${log}" >&2
		die "a row ${bin}'s migration wrote is not what the trail says of it"
	fi
}
# accepted is `trail rows` finding exactly the rows of the people named to
# differ, and nothing else that differs, and accepting what it found.
accepted() {
	local log="$1" found pictured digest
	shift
	at "${now}/roster" trail rows >"${log}" 2>"${log}.err" || true
	found="$(grep '^differs ' "${log}" | awk '{print $3}' | sort | tr '\n' ' ')"
	pictured="$(for who in "$@"; do at "${now}/roster" holder get -o json "@acme/${who}" 2>>"${log}.err" | jq -r .id; done | sort | tr '\n' ' ')"
	[ "${found}" = "${pictured}" ] \
		|| { cat "${log}" "${log}.err" >&2; die "the rows that differ are not the ones of $*: ${found:-none}"; }
	digest="$(grep -o '^digest sha256:[0-9a-f]*' "${log}.err" | cut -d' ' -f2)"
	at "${now}/roster" trail rows --accept --of "${digest}" --why "pictures a build before #780 kept, which no later build carries" \
		>"${log}.accept" 2>&1 \
		|| { cat "${log}.accept" >&2; die "${now} would not accept the rows of $*"; }
}
if [ "${kind}" != edit ]; then
	accepted "${work}/new-rows.log" kim nan
	echo "   the rows ${before} gave a picture: differ, as what it kept is read as none, and are accepted"
fi
differs "${now}/roster" "${work}/new-rows.log"
echo "   the rows: as the trail says"

# Chosen again at NOW, it is kept with its original, and read back.
portray "${now}/roster" @acme/kim "${work}/run/face.png"
at "${now}/roster" holder get -o json @acme/kim >"${work}/run/kim-now.json" 2>"${work}/new-kim.log" \
	|| { cat "${work}/new-kim.log" >&2; die "${now} cannot read the person ${before} made"; }
jq -e '(.portrait.original.file.ref.digest != null) and ([.portrait.variants[] | .width] == [128, 300])' \
	"${work}/run/kim-now.json" >/dev/null \
	|| { cat "${work}/run/kim-now.json" >&2; die "the picture ${now} was given is not kept with its original and its two variants"; }
at "${now}/roster" holder original -o json @acme/kim '{"picture":"HOLDER_PICTURE_PORTRAIT"}' >"${work}/run/kim-original.json" 2>"${work}/new-kim.log" \
	|| { cat "${work}/new-kim.log" >&2; die "${now} answers no original of the picture it was given"; }
jq -e --slurpfile row "${work}/run/kim-now.json" '.digest == $row[0].portrait.original.file.ref.digest' "${work}/run/kim-original.json" >/dev/null \
	|| { cat "${work}/run/kim-original.json" >&2; die "the original ${now} answers is not the one the row says"; }
kept "${now}/roster" @acme/kim "${work}/run/kim"
echo "   a picture chosen at ${now}: kept with its original, and read back"

# And she reads it herself, as everybody may read their own: a key of hers
# that allows that one method, over the wire. The role every tenant gives
# everybody was written by BEFORE from the list it had: where BEFORE kept the
# picture on the row, that named `HolderService/Get` and no `Portrait`, and
# nothing gives it `Portrait` now, so an operator widens it as
# docs/usage/permissions.md says.
if [ "${kind}" = row ]; then
	at "${now}/roster" role widen @acme/self-service '{"methods":["/roster.HolderService/Portrait"]}' >"${work}/new-own.log" 2>&1 \
		|| { cat "${work}/new-own.log" >&2; die "${now} would not widen the role everybody holds over their own"; }
fi
at "${now}/roster" key add --tenant acme --holder kim --name own --allow /roster.HolderService/Portrait \
	2>"${work}/new-own.log" | tr -d '\n' >"${work}/run/kim.key" \
	|| { cat "${work}/new-own.log" >&2; die "${now} would not mint her a key for her own picture"; }
serving "${now}/roster" "${work}/new-4-serve.log"
key="${work}/run/kim.key" over "${now}/roster" holder portrait -o json @acme/kim '{"size":"PORTRAIT_SIZE_SMALL"}' 2>"${work}/new-own.log" \
	| jq -r .image | base64 -d >"${work}/run/own.jpg" \
	|| { cat "${work}/new-own.log" >&2; die "the person ${before} made cannot read her own picture at ${now}"; }
stop
cmp -s "${work}/run/kim-SMALL.jpg" "${work}/run/own.jpg" || die "what she reads of herself is not her picture"
echo "   her own picture: hers to read, as herself"

echo "== back to ${before} over what ${now} migrated, and forward again"
# Somebody with a picture NOW keeps.
at "${now}/roster" holder add @acme/lee '{}' >>"${work}/back.log" 2>&1 \
	|| { cat "${work}/back.log" >&2; die "${now} could not add lee"; }
portray "${now}/roster" @acme/lee "${work}/run/face.png"
kept "${now}/roster" @acme/lee "${work}/run/lee"

# A BEFORE that keeps edits (#780 on) reads them as they are. One that keeps
# files (#692 on) takes `holder.portrait` for the column an earlier build kept
# pictures in, empties it and drops it: every picture chosen at NOW is taken
# away. One that keeps pictures on the row (before #692) keeps its own in that
# column and leaves what it finds there, so they are as they were left. That
# is what docs/operating.md § Pictures says; going back is the copy taken
# before the upgrade.
start "${before}/roster" "${work}/back-1.log"
provision "${now}/roster" "${work}/forth-provision.log"
start "${now}/roster" "${work}/forth-serve.log"
if [ "${kind}" != files ]; then
	answers @acme/lee "${work}/run/lee"
	answers @acme/kim "${work}/run/kim"
	echo "   the pictures chosen at ${now}: as they were left"
else
	none @acme/lee
	none @acme/kim
	echo "   the pictures chosen at ${now}: gone, as ${before} emptied the column they were in"
	# And the rows whose picture it took away are its writes, sealed of fields
	# NOW reads as nothing: found to differ, and accepted, as above.
	accepted "${work}/forth-rows.log" kim lee
	echo "   the rows ${before} took a picture from: differ, and are accepted"
fi
differs "${now}/roster" "${work}/forth-rows.log"
echo "   the rows: as the trail says"
at "${now}/roster" trail verify --full >"${work}/new-trail.log" 2>&1 \
	|| { cat "${work}/new-trail.log" >&2; die "the archive ${before} wrote is not what its account says"; }
echo "   the trail's archive: as its account says"

echo "upgrade: ok, from ${before} to ${now}"
