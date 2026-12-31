#!/usr/bin/env bash
# The four pages, driven by a browser: three against a deployment stood up the
# way `docs/operating.md` says to stand one up, and the Login App's against
# nothing at all -- `ts/vite.login.ts` is that app made up, which is the whole
# reason it costs nothing to drive here.
#
# `scripts/test.sh` checks that the pages type-check and bundle, and the Go
# suites check every rule the pages rely on -- against a server in the same
# process, with the calls a page would make written by hand. What none of that
# checks is the page itself: that the form posts what `frontdoor` reads, that
# `navigator.credentials` is asked for the key roster named, that the admin console
# reaches the admin listener from the origin the control listener served it
# from. Each of those was wrong once with every other gate green, which is why
# this exists.
#
# It builds the binary and the pages, writes a `roster.yaml` into a scratch
# directory, runs `roster init` and the seed a first customer takes, starts
# `roster serve` and `roster account serve`, and runs Playwright against both.
# Whatever it is handed goes to Playwright:
#
#     ./scripts/e2e.sh                    # everything
#     E2E_SANDBOX=0 ./scripts/e2e.sh      # deployment and login
#     E2E_SANDBOX=wasm ./scripts/e2e.sh   # console previews and an embedded roster
#     npm --prefix ts run test:account:sandbox
#     ./scripts/e2e.sh account            # one spec
#     ./scripts/e2e.sh --headed -g totp   # one test, watching
#
# It is not in `scripts/test.sh`, because it needs a browser and a minute, and
# a gate nobody runs is a gate. CI runs it as a job of its own.
set -o errexit
set -o pipefail

unset E2E_SUITE

__root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${__root}"

work="$(mktemp -d)"
pids=()
mailpit=""
embedded=""
cleanup() {
	kill "${pids[@]}" 2>/dev/null
	wait 2>/dev/null
	if [ -n "${mailpit}" ]; then docker rm -f "${mailpit}" >/dev/null 2>&1; fi
	if [ -n "${embedded}" ]; then rm -rf "${embedded}"; fi
	rm -rf "${work}"
}
trap cleanup EXIT

# Ports nothing else on a desk is likely to be on -- and nothing may be on
# them now, or `up` below answers from whatever that is. It happened: a dev
# server left over from a `--hold` the day before answered for the sandbox,
# serving the modules it had cached, and a change to the library it served
# was invisible for an afternoon.
server_ports=(18025 18026 18051 18052 18061 18062 18071 18072 18090 18101)
wasm_ports=(18100 18102 18104 18105)
case "${E2E_SANDBOX:-1}" in
0) ports=("${server_ports[@]}") ;;
wasm) ports=("${wasm_ports[@]}") ;;
*) ports=("${server_ports[@]}" "${wasm_ports[@]}" 18103) ;;
esac
for port in "${ports[@]}"; do
	if (exec 3<>"/dev/tcp/127.0.0.1/${port}") 2>/dev/null; then
		echo "something is already listening on 127.0.0.1:${port}; stop it first (a --hold left running?)" >&2
		exit 1
	fi
done

up() {
	for _ in $(seq 1 50); do
		if curl -fsS -o /dev/null "$1" 2>/dev/null; then return 0; fi
		sleep 0.2
	done
	echo "$1 never answered" >&2
	cat "${work}"/*.log >&2
	return 1
}

wasm_sandboxes() {
	export E2E_SANDBOX="http://localhost:18100/"
	# Serve the consumer as static files with the same isolation headers.
	# Keep its build out of the files a later production bundle would copy.
	embedded="$(mktemp -d ts/public/embedded.XXXXXXXX)"
	./examples/embedded/build.sh "${embedded}"
	export E2E_EMBEDDED="${E2E_SANDBOX}${embedded##*/}/index.html"

	# `exec`, so the pid recorded is vite's own and not a subshell's: killing a
	# subshell orphans `npx`'s child, which is how a dev server on 18100 was
	# left behind by every run and refused the next one as a `--hold` would.
	(cd ts && exec env VITE_SANDBOX=1 ./node_modules/.bin/vite --config vite.console.ts --port 18100 --strictPort >"${work}/sandbox.log" 2>&1) &
	pids+=($!)
	up "${E2E_SANDBOX}"

	# And the user console's, over the **same** `app.wasm`: one module publishes
	# an entry point per listener a deployment would open, so this costs a
	# second dev server and no second build.
	export E2E_USER_SANDBOX="http://localhost:18102/"
	(cd ts && exec env VITE_SANDBOX=1 ./node_modules/.bin/vite --config vite.console.ts --mode tenant --port 18102 --strictPort >"${work}/usersandbox.log" 2>&1) &
	pids+=($!)
	up "${E2E_USER_SANDBOX}"

	# And the two again with `VITE_SANDBOX_SIGNED_IN`, which opens each signed
	# in as the person the sandbox seeds for it: two more dev servers over the
	# same build, because the specs above drive the form and these drive a
	# page that never draws it.
	export E2E_SANDBOX_SIGNED_IN="http://localhost:18104/"
	(cd ts && exec env VITE_SANDBOX=1 VITE_SANDBOX_SIGNED_IN=1 ./node_modules/.bin/vite --config vite.console.ts --port 18104 --strictPort >"${work}/sandboxsignedin.log" 2>&1) &
	pids+=($!)
	up "${E2E_SANDBOX_SIGNED_IN}"
	export E2E_USER_SANDBOX_SIGNED_IN="http://localhost:18105/"
	(cd ts && exec env VITE_SANDBOX=1 VITE_SANDBOX_SIGNED_IN=1 ./node_modules/.bin/vite --config vite.console.ts --mode tenant --port 18105 --strictPort >"${work}/usersandboxsignedin.log" 2>&1) &
	pids+=($!)
	up "${E2E_USER_SANDBOX_SIGNED_IN}"
}

# CI drives both consoles and the embedding example without a native
# server or mailbox. The four console previews share one wasm build.
if [ "${E2E_SANDBOX:-1}" = wasm ]; then
	npm --prefix ts run wasm
	wasm_sandboxes
	(cd ts && E2E_SUITE=wasm npx playwright test "$@")
	exit
fi

echo "== build"
go build -o "${work}/roster" ./cmd/roster
# The server needs its own static files. CI checks types in the ts job.
if [ "${ROSTER_CI_TS_JOB:-0}" = 1 ]; then
	npm --prefix ts run bundle >/dev/null
else
	npm --prefix ts run build >/dev/null
fi
if [ "${E2E_SANDBOX:-1}" != "0" ]; then
	npm --prefix ts run wasm >/dev/null
fi

# Ports nothing else on a desk is likely to be on. `localhost` rather than
# `127.0.0.1` for the account app because a security key's relying party is a
# domain, and an address is not one.
export E2E_CONSOLE="http://127.0.0.1:18072/"
# The user console is on the **data plane's** listener, and at `localhost`
# rather than at an address: which tenant a sign-in is about is the name the
# browser arrived at, and the `Host` row seeded below says `localhost`.
export E2E_USER="http://localhost:18052/"
export E2E_ACCOUNT="http://localhost:18090"
export E2E_OPS_PASSWORD="ops-$(head -c 12 /dev/urandom | base64 | tr -d '/+=')"
export E2E_ERIN_PASSWORD="correct horse battery staple"
# contoso's own administrator, for the user console.
#
# Not erin, and the reason is worth writing down: the account spec walks her
# through **changing** her password and then enrolling a second factor, and the
# specs run in order on one worker. Anything later that signed in as her would
# be signing in with a password she no longer has -- which reads as the page
# being broken. `admin` is the holder `Tenant.Add` wrote and nothing else
# touches.
export E2E_TENANT_ADMIN_PASSWORD="contoso-$(head -c 12 /dev/urandom | base64 | tr -d '/+=')"
# And somebody else of contoso's, for the user console to be handed over to: a
# page signed in as one person and then as another, on one browser, keeps
# nothing of the first (`user.spec.ts`). Nobody else signs in as her.
export E2E_GRACE_PASSWORD="grace-$(head -c 12 /dev/urandom | base64 | tr -d '/+=')"
# heidi, who enrols an authenticator app at the account page and is then asked
# for its code at the user console. Somebody of her own, since a second factor
# changes what signs a person in for every spec after it.
export E2E_HEIDI_PASSWORD="heidi-$(head -c 12 /dev/urandom | base64 | tr -d '/+=')"
admin_http="http://127.0.0.1:18072"
# tailspin, whose person the mail spec walks through what the account app
# mails: a link that confirms an address, one that recovers the account, one
# that deletes it. A tenant of its own, at an address of its own (the account
# app answers whichever tenant the name a browser arrived at is), so that the
# account it deletes is nobody another spec signs in as -- and not fabrikam,
# which `console.spec.ts` stands up itself.
export E2E_TAILSPIN="http://127.0.0.1:18090"
export E2E_FRANK_PASSWORD="tailspin-$(head -c 12 /dev/urandom | base64 | tr -d '/+=')"
# wingtip, which says a password signs nobody in without a second factor
# (`config.second_factor`, #760): judy, with a password and nothing else, sets
# an authenticator app up in her first sign-in at the account page. A tenant of
# its own, since the setting changes what signs every person of it in, at a
# name of its own: a browser takes any name under `localhost` to be this
# machine.
export E2E_WINGTIP="http://wingtip.localhost:18090"
export E2E_JUDY_PASSWORD="wingtip-$(head -c 12 /dev/urandom | base64 | tr -d '/+=')"
# And kai, of wingtip too, who sets one up at the user console's sign-in: the
# console's page at wingtip's name, which is the data plane's listener at a name
# the `Host` row below claims. Not judy, so that neither spec depends on the
# other having run first.
export E2E_WINGTIP_USER="http://wingtip.localhost:18052/"
export E2E_KAI_PASSWORD="wingtip-$(head -c 12 /dev/urandom | base64 | tr -d '/+=')"
# And lena, of wingtip too, which lets its people keep recovery codes
# (`config.recovery_codes`, #760): she sets an app up, is handed a set in that
# sign-in, and signs in with one. A person of her own, since a set spent
# or replaced would disturb another spec's.
export E2E_LENA_PASSWORD="wingtip-$(head -c 12 /dev/urandom | base64 | tr -d '/+=')"
# olga, of contoso, whose role shows faces and not banners: it names
# `HolderService/Get` and `/Portrait` and not `/Banner`, and she is drawn
# nothing of pia's banner at the user console (`banner.spec.ts`).
export E2E_OLGA_PASSWORD="contoso-$(head -c 12 /dev/urandom | base64 | tr -d '/+=')"

# A mailbox for what the account app sends: Mailpit, which takes any message
# on its SMTP port and answers what it holds on its API, as a person reads
# theirs. `E2E_MAIL=0` leaves it out, and the mail spec with it -- for a desk
# with no Docker.
if [ "${E2E_MAIL:-1}" != "0" ]; then
	mailpit="roster-e2e-mailpit-$$"
	docker run -d --rm --name "${mailpit}" -p 127.0.0.1:18025:1025 -p 127.0.0.1:18026:8025 \
		axllent/mailpit:v1.35.1@sha256:1f1a10999bb1ff72519f4d2693b1e08d878dd90f3beeb6abb5ecf1889f960721 >/dev/null
	export E2E_MAILPIT="http://127.0.0.1:18026"
fi

cat > "${work}/roster.yaml" <<YAML
db:
  driver: sqlite3
  dsn: "file:${work}/roster.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
  migrate: true
watch:
  broker: memory
spin:
  lease: local
server:
  addr: 127.0.0.1:18051
  http:
    addr: 127.0.0.1:18052
    allow_web: true
  console:
    dir: ${__root}/ts/dist/console
sign_in:
  enabled: true
# This rig cannot publish a TXT record, so it says so rather than spending a
# lookup on a name nothing will ever answer for. What the browser then drives is
# the claim, the record it is told to publish, and the refusal -- the success
# path is \`cmd/hostproof_test.go\`, over a zone written down in Go.
host:
  resolver: none
control:
  db:
    driver: sqlite3
    dsn: "file:${work}/control.db?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
    migrate: true
  watch:
    broker: memory
  addr: 127.0.0.1:18061
  http:
    addr: 127.0.0.1:18062
    allow_web: true
    allow_pprof: true
admin:
  addr: 127.0.0.1:18071
  http:
    addr: 127.0.0.1:18072
    allow_web: true
  console:
    dir: ${__root}/ts/dist/console
vouch:
  keys: ["e2e:$(head -c 32 /dev/urandom | base64)"]
YAML
# The account app's mail, to the sink: in the clear, which `tls: none` allows
# to this machine and nowhere it was not told.
if [ -n "${E2E_MAILPIT:-}" ]; then
	cat >> "${work}/roster.yaml" <<YAML
account:
  mail:
    addr: 127.0.0.1:18025
    from: "Tailspin <no-reply@tailspin.example>"
    tls: none
YAML
fi
r() { "${work}/roster" --config "${work}/roster.yaml" "$@"; }
# The entity commands, as the operator `init` makes below: a command at the box
# that reads the database names who is at the shell, and what it writes of
# anybody is on the access record under that name (#221).
op() { r --as admin "$@"; }

echo "== init and seed"
echo "${E2E_OPS_PASSWORD}" | r init --operator admin --password-stdin >/dev/null
# The tenant arrives with `@contoso/admin`, the `everything` role and the
# binding between them: `Tenant.Add` writes all four (`server/core/tenant.go`).
# What this adds is erin, bound to the role that is already there.
op tenant add @contoso '{"name":"Contoso"}' >/dev/null
op holder add @contoso/erin >/dev/null
echo '{"role":{"slug":{"alias":"everything","tenant":{"alias":"contoso"}}},"holder":{"slug":{"alias":"erin","tenant":{"alias":"contoso"}}}}' \
	| op binding add - >/dev/null
echo "${E2E_ERIN_PASSWORD}" | op vouch set --password-stdin @contoso/erin >/dev/null 2>&1
# And a way in for the administrator the tenant arrived with, which is who the
# user console signs in -- and for grace, who signs in at it after them.
echo "${E2E_TENANT_ADMIN_PASSWORD}" | op vouch set --password-stdin @contoso/admin >/dev/null
op holder add @contoso/grace >/dev/null
echo "${E2E_GRACE_PASSWORD}" | op vouch set --password-stdin @contoso/grace >/dev/null
op holder add @contoso/heidi >/dev/null
echo "${E2E_HEIDI_PASSWORD}" | op vouch set --password-stdin @contoso/heidi >/dev/null
op host add '{"tenant":{"alias":"contoso"},"name":"localhost"}' >/dev/null
# And ivan, who has no way in at all: the link an administrator hands him
# (`HolderService/Invite`, #709) is the whole of how he arrives, and the
# account page's spec opens it as he would.
op holder add @contoso/ivan >/dev/null
contoso="$(op tenant get -o json @contoso | sed -n 's/^  "id": "\([^"]*\)".*/\1/p')"
invitation="$(op holder invite -o json @contoso/ivan | sed -n 's/.*"token": "\([^"]*\)".*/\1/p')"
if [ -z "${contoso}" ] || [ -z "${invitation}" ]; then
	echo "ivan was not invited" >&2
	exit 1
fi
export E2E_INVITATION="${E2E_ACCOUNT}/invited?at=${contoso}&token=${invitation}"
# olga, bound across contoso to a role that shows people's faces and not their
# banners, and pia, whose banner `banner.spec.ts` keeps and olga is drawn
# nothing of. `SignsIn` and `List` are what the user console's page of a
# person reads before it draws the profile.
op role add @contoso/faces '{"methods":["/roster.HolderService/Get","/roster.HolderService/List",
	"/roster.HolderService/Portrait","/roster.HolderService/SignsIn"]}' >/dev/null
op holder add @contoso/olga >/dev/null
echo '{"role":{"slug":{"alias":"faces","tenant":{"alias":"contoso"}}},"holder":{"slug":{"alias":"olga","tenant":{"alias":"contoso"}}}}' \
	| op binding add - >/dev/null
echo "${E2E_OLGA_PASSWORD}" | op vouch set --password-stdin @contoso/olga >/dev/null
op holder add @contoso/pia >/dev/null

# tailspin: frank, with a password and an address nobody has confirmed yet --
# and a tenant that lets its people leave, which is what a link that deletes an
# account is for. Before the account app is provisioned, which reaches every
# tenant with a name.
#
# frank is bound nothing. The calls his page makes about his own addresses are
# the tenant's `self-service` role, which everybody of it holds over what is
# theirs and nobody is bound; and not the `everything` the tenant arrived
# with: what the app does for him as itself -- a link minted for his address,
# a password handed over, his account deleted -- is writing a way into him,
# which is held to his permissions being within the app's (`mayReach`), and
# `everything` is not.
op tenant add @tailspin '{"name":"Tailspin","config":{"leave":true}}' >/dev/null
op holder add @tailspin/frank >/dev/null
echo "${E2E_FRANK_PASSWORD}" | op vouch set --password-stdin @tailspin/frank >/dev/null 2>&1
op email add '{"holder":{"slug":{"alias":"frank","tenant":{"alias":"tailspin"}}},"address":"frank@tailspin.example"}' >/dev/null
op host add '{"tenant":{"alias":"tailspin"},"name":"127.0.0.1"}' >/dev/null

# wingtip: judy, with a password and no second factor, in a tenant that asks
# for one and lets its people keep recovery codes. Before the account app is
# provisioned, as tailspin is.
op tenant add @wingtip '{"name":"Wingtip","config":{"second_factor":true,"recovery_codes":true}}' >/dev/null
op holder add @wingtip/judy >/dev/null
echo "${E2E_JUDY_PASSWORD}" | op vouch set --password-stdin @wingtip/judy >/dev/null 2>&1
op holder add @wingtip/kai >/dev/null
echo "${E2E_KAI_PASSWORD}" | op vouch set --password-stdin @wingtip/kai >/dev/null 2>&1
op holder add @wingtip/lena >/dev/null
echo "${E2E_LENA_PASSWORD}" | op vouch set --password-stdin @wingtip/lena >/dev/null 2>&1
op host add '{"tenant":{"alias":"wingtip"},"name":"wingtip.localhost"}' >/dev/null

# Two directories, and erin arrived through one of them.
#
# Which is the case the *signs in with* section is drawn for: a `Connection` is
# configuration, and roster asks its issuer nothing and never reads its secret
# -- an issuer is held to being an address, not to answering -- so two of them
# cost two rows and no provider. And what the page has to get right is
# that the one she used offers *unlink* and the one she has not offers *connect*.
# `add entra` used to be drawn beside `add github`, and clicking it was a round
# trip to a directory that ends in roster refusing a second identity there.
for c in entra github; do
	op connection add "{\"tenant\":{\"alias\":\"contoso\"},\"name\":\"${c}\",
		\"issuer\":\"https://${c}.invalid/v2.0\",\"client_id\":\"e2e\",
		\"scopes\":[\"openid\",\"email\"],\"secret_ref\":\"env:E2E_${c}_SECRET\"}" >/dev/null
done
op identity add '{"holder":{"slug":{"alias":"erin","tenant":{"alias":"contoso"}}},
	"provider":"entra","subject":"e2e-erin-at-entra"}' >/dev/null
# The account app's own key: a person of the tenant's, holding what the app
# calls as itself (`account.Calls`) and nothing wider, through the command a
# deployment runs. It was a `holder add`, a binding to `everything` and a
# `key add --allow '/roster.*/*'` under a comment saying the opposite.
r account provision --out "${work}/keys" >/dev/null 2>&1
key="${work}/keys/account.key"
# A roster-hosted product put into contoso, which is what the *apps* tab lists
# and what its administrator ends in `user.spec.ts`. The key is minted and
# thrown away: nothing here calls as the app, and the rows are the point.
op control key add --narrowed loft >/dev/null 2>&1
r app install --tenant contoso --allow '/roster.HolderService/Reaches' loft >/dev/null 2>&1

echo "== serve"
"${work}/roster" --config "${work}/roster.yaml" serve >"${work}/serve.log" 2>&1 &
pids+=($!)
up "${E2E_CONSOLE}"
up "${E2E_USER}"

# After roster answers: the account app checks each key against the server it
# is handed as it starts, and does not start without one.
"${work}/roster" --config "${work}/roster.yaml" account serve --listen 127.0.0.1:18090 \
	--roster 127.0.0.1:18051 --connect http://127.0.0.1:18052 --insecure \
	--base "${E2E_ACCOUNT}" --static "${__root}/ts/dist/account" \
	--deployment-key "\${file:${key}}" --insecure-cookie --terminal >"${work}/account.log" 2>&1 &
pids+=($!)

up "${E2E_ACCOUNT}/providers"

if [ "${E2E_SANDBOX:-1}" != "0" ]; then
	wasm_sandboxes

	# The account UI's preview keeps both API surfaces in browser memory.
	# It needs neither this rig's backend nor the consoles' Wasm build.
	export E2E_ACCOUNT_SANDBOX="http://localhost:18103"
	(cd ts && exec env VITE_ACCOUNT_SANDBOX=1 ./node_modules/.bin/vite --config vite.account.ts --port 18103 --strictPort >"${work}/accountsandbox.log" 2>&1) &
	pids+=($!)
	up "${E2E_ACCOUNT_SANDBOX}"
else
	export E2E_SUITE=server
	unset E2E_SANDBOX
	unset E2E_ACCOUNT_SANDBOX
fi

# The Login App's page, against **nothing**: `vite.login.ts` is the app made up,
# so this needs no roster, no Hydra and no key. It is here rather than in a gate
# of its own because it is a page in a browser, which is what this script is,
# and because every other gate on that page is blind to it -- `hydra.sh` walks
# the whole flow with curl and never runs a line of it.
export E2E_LOGIN="http://127.0.0.1:18101"
(cd ts && exec ./node_modules/.bin/vite --config vite.login.ts --port 18101 --strictPort >"${work}/login.log" 2>&1) &
pids+=($!)
up "${E2E_LOGIN}/login?login_challenge=sandbox"

# `--hold` leaves the deployment up for a browser or a curl, which is how a
# failure the specs report is looked at.
#
# A line per page rather than one line for both. There are two sign-ins here and
# they are not interchangeable -- the admin console is an operator on the control
# plane, the account app is a customer's person on the data plane -- and run
# together on one line the second password read as a second thing to try at the
# first form.
if [ "${1:-}" = "--hold" ]; then
	cat <<-EOF
	up. ^C stops.

	  admin console  ${E2E_CONSOLE}
	                 admin / ${E2E_OPS_PASSWORD}
	                 the operator who runs this deployment; the control plane.

	  user console   ${E2E_USER}
	                 admin / ${E2E_TENANT_ADMIN_PASSWORD}
	                 contoso's own administrator, seeing their own tenant; the
	                 walled data plane. The tenant comes from the host, so the
	                 form asks for the alias alone.

	  account        ${E2E_ACCOUNT}
	                 erin / ${E2E_ERIN_PASSWORD}
	                 the same person, through the app in front rather than as a
	                 caller of roster.
	EOF
	wait
	exit 0
fi

echo "== playwright"
(cd ts && npx tsc -p e2e/tsconfig.json && npx playwright test "$@") || {
	echo >&2; echo "-- serve.log" >&2; tail -40 "${work}/serve.log" >&2
	echo "-- account.log" >&2; tail -40 "${work}/account.log" >&2
	exit 1
}
