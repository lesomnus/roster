#!/bin/sh
# The page behind a proxy again, and a **script** in front of it with a key: the
# door asked by a real reverse proxy.
#
# `door/`'s own tests play the proxy: they write `X-Forwarded-Host` by hand and
# read the door's answer themselves. None of the door holds unless the proxy
# does five things no test of ours can see it do -- says those headers itself
# whatever a client wrote in them, replaces every identity header and
# `Authorization` with the door's answer, removes the ones the answer has none
# of, drops the headers an app server may read as one of those, and hands a
# refusal to the caller as it was written. So here is Traefik,
# asking the door about each request to a page that answers with the headers it
# was sent. Both signed routes go to a verifier that keeps the assertion private.
#
# Run through `scripts/hydra.sh`, from inside the compose network.
# `docs/relying-party.md`, § *`door`: the same page, and a script with a key*,
# is what each step is for.
set -eu

# What every call here is willing to wait for, in one place; see `docker/dial.sh`.
. "$(dirname "$0")/dial.sh"

: "${ISSUER:=http://hydra.test:4444}"
: "${LOGIN:=http://login.test:8091}"
: "${ACCOUNT:=http://account.test:8090}"
: "${PROXY:=http://behind.test:4180}"
# The two sites, both one page behind one proxy: two names, so that a key for
# one is seen refused at the other.
: "${WIKI:=http://wiki.behind.test:8000}"
: "${NOTES:=http://notes.behind.test:8000}"
# The door itself, asked once, to hold what the proxy hands on against it. In a
# deployment nothing but the proxy reaches it.
: "${DOOR:=http://door:4181}"
: "${SEED_USER:=erin}"
: "${SEED_PASSWORD:=correct horse battery staple}"
# How long the door keeps an answer (`bearer.Ttl`), in seconds, and a few more.
: "${KEPT:=35}"

jar=$(mktemp)
page=$(mktemp)
head=$(mktemp)
own=$(mktemp)
trap 'rm -f "${jar}" "${page}" "${head}" "${own}"' EXIT

wiki=${WIKI#*://}
wiki=${wiki%:*}
notes=${NOTES#*://}
notes=${notes%:*}

# A browser, which has a jar, and a script, which has none.
c() { curl -sS ${DIAL} -c "${jar}" -b "${jar}" "$@"; }
# ask URL [curl's options]: as a script does. The status in `got`, the answer's
# headers in `head`, its body in `page`.
ask() { got=$(curl -sS ${DIAL} -o "${page}" -D "${head}" -w '%{http_code}' "$@"); }
loc() { tr -d '\r' | awk '/^[Ll]ocation:/{print $2}'; }
code() { tr -d '\r' | awk '/^HTTP/{print $2; exit}'; }
# Only the hosts move, as in `docker/behind.sh`: the account front door writes
# the address a person is shown under the name a browser on the host uses.
fix() { sed "s|http://localhost:8091|${LOGIN}|; s|http://localhost:4444|${ISSUER}|; s|http://localhost:8090|${ACCOUNT}|"; }
json() { sed -n "s/.*\"$1\": *\"\([^\"]*\)\".*/\1/p" | head -n 1; }
die() { echo "door: $*" >&2; exit 1; }
step() { printf '%-38s %s\n' "$1" "$2"; }
# answered NAME: what the answer's header NAME says. saw NAME: what the app
# behind was sent in it; the page writes one header a line.
answered() { tr -d '\r' <"${head}" | awk -v n="$1" 'BEGIN { n = tolower(n) ":" } tolower($1) == n { sub(/^[^ ]* /, ""); print }'; }
saw() { tr -d '\r' <"${page}" | awk -v n="$1" 'BEGIN { n = tolower(n) ":" } tolower($1) == n { sub(/^[^ ]* /, ""); print }'; }
# told STATUS: the answer is that refusal, and the door's own JSON.
told() {
	[ "${got}" = "$1" ] || die "$2: answered ${got} where $1 was asked for: $(cat "${page}")"
	[ "$(answered content-type)" = "application/json" ] || die "$2: the refusal is $(answered content-type) and not the door's JSON"
	grep -q '"sign_in": {' "${page}" || die "$2: the refusal does not say how to get a key: $(cat "${page}")"
}

i=0
until why=$(curl -sS ${PROBE} -o /dev/null "${ACCOUNT}/providers" 2>&1); do
	i=$((i + 1))
	[ "${i}" -lt 60 ] || die "the account front door never answered: ${why}"
	sleep 1
done
# The proxy answers before its routes are read (404) and before the door is up
# (500), so what is waited for is the door's own refusal.
i=0
until got=$(curl -sS ${PROBE} -o /dev/null -w '%{http_code}' "${WIKI}/" 2>/dev/null) && [ "${got}" = "401" ]; do
	i=$((i + 1))
	[ "${i}" -lt 60 ] || die "the proxy never handed on a refusal of the door's: ${got:-nothing}"
	sleep 1
done

# 1. A script with no key, through the proxy: curl sends `Accept: */*`, no
#    cookie and no `Sec-Fetch-Mode`.
ask "${WIKI}/"
told 401 "a script with no key"
[ "$(answered www-authenticate)" = "Bearer" ] || die "a script with no key was not asked for a Bearer: $(cat "${head}")"
# Whole: the door asked beside the proxy says the same, but for the six digits a
# key's name ends in and the moment its end is counted from, which are new in
# every refusal.
fresh() { sed 's/\("name": "[^"]*-\)[0-9a-f]\{6\}"/\1"/; s/\("date_expired": "\)[^"]*"/\1"/'; }
curl -sS ${DIAL} -o "${own}" -H "X-Forwarded-Host: ${wiki}" -H 'X-Forwarded-Method: GET' "${DOOR}/"
[ "$(fresh <"${page}")" = "$(fresh <"${own}")" ] || die "what the proxy hands on is not what the door said: $(cat "${page}") -- and the door: $(cat "${own}")"

# part NAME: the request the refusal writes under `sign_in`, its lines alone.
part() { awk -v n="    \"$1\": {" '$0 == n { on = 1; next } on && /^    }/ { exit } on' "${page}"; }
# body: of that, the JSON to send, as it was written.
body() { awk '/^      "json": \{/ { print "{"; on = 1; next } on && /^      \}/ { print "}"; exit } on'; }
begin_at=$(part begin | json url)
begin=$(part begin | body)
poll_at=$(part poll | json url)
poll=$(part poll | body)
[ "${begin_at}" = "${ACCOUNT}/device/begin" ] || die "the refusal begins at ${begin_at:-nowhere}, which is not the account front door's"
scope=$(printf '%s' "${begin}" | json scope)
[ "${scope}" = "${wiki} read-only" ] || die "the refusal proposes the scope '${scope}'"
# No method: the door asks a key none, so nobody holds anything at the door,
# and the person who says yes below does not either.
printf '%s' "${begin}" | grep -q '"allow"' && die "the refusal asks for a method, and the door has none: ${begin}"
step "a script with no key" "${got}, and how to get one"

# 2. What it says to do, sent as it is written.
begun=$(curl -sS ${DIAL} -X "$(part begin | json method)" -H 'content-type: application/json' -d "${begin}" "${begin_at}")
device_code=$(printf '%s' "${begun}" | json device_code)
user_code=$(printf '%s' "${begun}" | json user_code)
show=$(printf '%s' "${begun}" | json verification_uri_complete | fix)
interval=$(printf '%s' "${begun}" | sed -n 's/.*"interval":\([0-9]*\).*/\1/p')
[ -n "${device_code}" ] && [ -n "${user_code}" ] && [ -n "${interval}" ] || die "the account front door did not begin: ${begun}"
poll_by=$(part poll | json method)
poll=$(printf '%s' "${poll}" | sed "s|<device_code, from what begin answered>|${device_code}|")
polled() { curl -sS ${DIAL} -X "${poll_by}" -H 'content-type: application/json' -d "${poll}" "${poll_at}"; }
said=$(polled)
[ "$(printf '%s' "${said}" | json error)" = "authorization_pending" ] || die "a poll before anybody said yes answered: ${said}"
step "it begins, as it was told to" "${user_code}, authorization_pending"

# The person, in a browser: the address they are shown, the password, and the
# yes. What the page asks and answers is the account app's own two endpoints.
l=$(c -o /dev/null -D - "${show}" | loc)
case "${l}" in
*"user_code=${user_code}"*) ;;
*) die "the address a person is shown does not lead to the code: ${l:-(no Location)}" ;;
esac
got=$(c -o /dev/null -w '%{http_code}' -X POST "${ACCOUNT}/session" -H 'content-type: application/json' \
	-d "$(printf '{"alias":"%s","password":"%s"}' "${SEED_USER}" "${SEED_PASSWORD}")")
[ "${got}" = "204" ] || die "${SEED_USER} could not sign in at the account front door (${got})"
said=$(c "${ACCOUNT}/device/pending?user_code=${user_code}")
[ "$(printf '%s' "${said}" | json scope)" = "${scope}" ] || die "the person is not shown where the key is good: ${said}"
said=$(c -w '\n%{http_code}' -X POST "${ACCOUNT}/device/approve" -H 'content-type: application/json' \
	-d "$(printf '{"user_code":"%s"}' "${user_code}")")
[ "$(printf '%s' "${said}" | tail -n 1)" = "200" ] || die "the yes was not taken: ${said}"
step "${SEED_USER} says yes at the front door" "to ${scope}"

i=0
key=
until [ -n "${key}" ]; do
	said=$(polled)
	key=$(printf '%s' "${said}" | json token)
	[ -n "${key}" ] && break
	i=$((i + 1))
	[ "${i}" -lt 6 ] || die "the poll never answered a key: ${said}"
	sleep "${interval}"
done
case "${key}" in rt_*) ;; *) die "what the poll answered is no key of a person's" ;; esac
step "  and the poll answers a key" "rt_…"

# 3. The key passes, as its person, and goes no further than the door.
bearer="Authorization: Bearer ${key}"
ask "${WIKI}/" -H "${bearer}"
[ "${got}" = "200" ] || die "the key did not pass (${got}): $(cat "${page}")"
sub=$(saw x-auth-request-user)
[ -n "${sub}" ] || die "the app behind is not told who it is: $(cat "${page}")"
[ "$(saw x-auth-request-email)" = "${sub}" ] || die "the app behind is told two things of one person: $(cat "${page}")"
if [ -n "${EXPECT_SUB:-}" ] && [ "${sub}" != "${EXPECT_SUB}" ]; then
	die "the app behind is told ${sub}, and ${SEED_USER} is ${EXPECT_SUB}"
fi
[ -z "$(saw authorization)" ] || die "the key reached the app behind"
step "the key, at ${wiki}" "${got}, as ${sub}"

# 4. What a client writes in an identity header is not read as the door's. The
#    last four are other headers to the proxy, and to some app servers they are
#    the identity headers: they are not in the proxy's list, and never arrive.
ask "${WIKI}/" -H "${bearer}" \
	-H 'X-Auth-Request-User: somebody-else' -H 'X-Auth-Request-Groups: admins' \
	-H 'X-Auth-Request-Preferred-Username: somebody-else' -H 'X-Auth-Request-Email: somebody-else' \
	-H 'X-Forwarded-User: somebody-else' \
	-H 'X_Auth_Request_Email: somebody-else' -H 'X-Auth-Request_User: somebody-else' \
	-H 'X_Forwarded_User: somebody-else' -H 'X.Auth.Request.User: somebody-else'
[ "${got}" = "200" ] || die "the key with a client's own identity headers did not pass (${got})"
[ "$(saw x-auth-request-user)" = "${sub}" ] || die "a client said who it is, and the app behind was told so: $(saw x-auth-request-user)"
[ "$(saw x-auth-request-email)" = "${sub}" ] || die "the original key path lost its identifier"
for name in X-Auth-Request-Groups X-Auth-Request-Preferred-Username X-Forwarded-User X_Auth_Request_Email X-Auth-Request_User X_Forwarded_User X.Auth.Request.User; do
	[ -z "$(saw "${name}")" ] || die "a client's ${name} reached the app behind: $(saw "${name}")"
done
grep -q 'somebody-else\|admins' "${page}" && die "what a client wrote reached the app behind: $(cat "${page}")"
step "  with headers a client wrote" "none of them reached it"

# 5. A key that only reads, and a write. The second is a client saying that it
#    reads, in the header the proxy says it in; the proxy's entry point believes
#    such headers, so it is the forward-auth not trusting them that is held here.
ask "${WIKI}/" -X POST -H "${bearer}"
told 403 "a write by a key that only reads"
ask "${WIKI}/" -X POST -H "${bearer}" -H 'X-Forwarded-Method: GET' -H "X-Forwarded-Host: ${wiki}"
told 403 "a write that says it is a GET"
step "  and a write" "${got}, whatever it says it is"

# 6. A key at the other host, and a client saying that it is at the first.
ask "${NOTES}/" -H "${bearer}"
told 403 "a key at another host"
grep -qF "${wiki}" "${page}" && die "whoever holds a key is told where it is good: $(cat "${page}")"
ask "${NOTES}/" -H "${bearer}" -H "X-Forwarded-Host: ${wiki}"
told 403 "a key at another host that says it is at its own"
step "  and at ${notes}" "${got}, whatever it says it is at"

# 7. A browser with no session, which the door sends to sign in: the redirect is
#    the door's, since nothing on the route makes one. From the sign-in proxy on
#    it is `docker/behind.sh`'s walk, in a browser of its own.
: >"${jar}"
at="${WIKI}/a/page?of=two&parts=1"
answer=$(c -o /dev/null -D - -H 'Accept: text/html' "${at}")
[ "$(printf '%s' "${answer}" | code)" = "302" ] || die "a browser with no session was answered $(printf '%s' "${answer}" | code)"
l=$(printf '%s' "${answer}" | loc)
want="${PROXY}/oauth2/start?rd=$(printf '%s' "${at}" | sed 's|:|%3A|g; s|/|%2F|g; s|?|%3F|g; s|=|%3D|g; s|&|%26|g')"
[ "${l}" = "${want}" ] || die "a browser with no session was sent to ${l:-(nowhere)} and not to ${want}"
step "a browser with no session" "302 -> the sign-in proxy"

l=$(c -o /dev/null -D - "${l}" | loc | fix)
l=$(c -o /dev/null -D - "${l}" | loc | fix)
challenge=$(printf '%s' "${l}" | sed -n 's/.*login_challenge=//p')
[ -n "${challenge}" ] || die "hydra raised no login challenge: ${l}"
got=$(c -o /dev/null -w '%{http_code}' -X POST "${LOGIN}/session?login_challenge=${challenge}" \
	-H 'content-type: application/json' \
	-d "$(printf '{"alias":"%s","password":"%s"}' "${SEED_USER}" "${SEED_PASSWORD}")")
[ "${got}" = "204" ] || die "${SEED_USER} could not sign in at the issuer (${got})"
to=$(c -X POST "${LOGIN}/accept?login_challenge=${challenge}" | json redirect_to | sed 's|\\u0026|\&|g' | fix)
l=$(c -o /dev/null -D - "${to}" | loc | fix)
l=$(c -o /dev/null -D - "${l}" | loc | fix)
l=$(c -o /dev/null -D - "${l}" | loc)
case "${l}" in
"${PROXY}/oauth2/callback"*) ;;
*) die "the issuer did not send the browser back to the sign-in proxy: ${l:-(nowhere)}" ;;
esac
l=$(c -o /dev/null -D - "${l}" | loc)
[ "${l}" = "${at}" ] || die "a browser that signed in was sent to ${l:-(nowhere)}, and asked for ${at}"
got=$(c -o "${page}" -w '%{http_code}' -H 'Accept: text/html' "${l}")
[ "${got}" = "200" ] || die "the page did not open for a browser that signed in (${got})"
[ "$(saw x-auth-request-user)" = "${sub}" ] || die "a key and a cookie of ${SEED_USER}'s are two people to the app behind: ${sub}, and $(saw x-auth-request-user)"
step "  signs in, and is back where it was" "${got}, as the key was"

# 8. A token of the app's own beside the session, and one of roster's, which is
#    for nobody behind the door: a deployment's key, and it need not be a real one.
c -o "${page}" -H 'Authorization: Bearer something-of-the-apps-own' "${WIKI}/"
[ "$(saw authorization)" = "Bearer something-of-the-apps-own" ] || die "the app's own token did not reach it: $(cat "${page}")"
[ "$(saw x-auth-request-user)" = "${sub}" ] || die "the app's own token changed who the session is: $(cat "${page}")"
got=$(c -o "${page}" -w '%{http_code}' -H 'Authorization: Bearer rk_somebody-pasted-this' "${WIKI}/")
[ "${got}" = "200" ] || die "a deployment's key beside a session was answered ${got}"
[ -z "$(saw authorization)" ] || die "a deployment's key reached the app behind"
[ "$(saw x-auth-request-user)" = "${sub}" ] || die "a deployment's key changed who the session is: $(cat "${page}")"
step "a session, and the app's own token" "it reaches the app; a key of roster's does not"

# A cookie issued by the shared proxy names the same person at both
# hosts. Keep it untouched while changing what that person may enter.
if [ "${DOOR_OIDC:-}" = 1 ]; then
	tenant="${SEED_CUSTOMER:-contoso}"
	role="@${tenant}/wiki-entry"
	as_operator() { roster --as "${SEED_OPERATOR:-admin}" "$@" >/dev/null; }
	entry_denied() {
		[ "${got}" = 403 ] && [ -z "$(answered location)$(answered x-door-assertion)$(answered x-auth-request-user)$(answered x-auth-request-email)$(answered x-auth-request-preferred-username)" ] \
			|| die "$1 expected a denial with no redirect or identity, got ${got}"
	}
	entry_allowed() {
		[ "${got}" = 200 ] && [ "$(saw x-auth-request-user)" = "${sub}" ] \
			|| die "$1 expected the signed-in holder, got ${got}"
	}
	# Without service rules or profile settings the delegated browser
	# keeps the proxy's own headers. It may already send an alias.
	ask "${NOTES}/" -b "${jar}"
	entry_allowed "the original delegated route"
	original_email=$(saw x-auth-request-email)
	original_alias=$(saw x-auth-request-preferred-username)
	ask "${WIKI}/controlled" -b "${jar}"
	entry_denied "before the grant"
	# Give Door only the additional read used by the opt-in policies.
	# The regular HTTP routes still send the identifier in both headers.
	as_operator role widen "@${tenant}/door-app" '{"methods":["/roster.EmailService/List"]}'
	# A user with two matching rows and a checked address on a subdomain.
	# Prove the addresses through the same API a front door uses. Only
	# the fixture can issue and confirm these links.
	work=owner@staff.example
	other=owner@lab.staff.example
	second=another@staff.example
	mailbox() {
		printf '{"holder":{"slug":{"alias":"%s","tenant":{"alias":"%s"}}},"address":"%s"}' "${SEED_USER}" "${tenant}" "$1"
	}
	add_mail() { mailbox "$1" | roster --as "${SEED_OPERATOR:-admin}" email add -o name -; }
	work_id=$(add_mail "${work}")
	other_id=$(add_mail "${other}")
	second_id=$(add_mail "${second}")
	proof=$(roster --as "${SEED_OPERATOR:-admin}" key add --tenant "${tenant}" --holder "${SEED_USER}" --name door-proof \
		--expires 2m --allow /roster.EmailService/Claim,/roster.EmailService/Confirm 2>"${own}")
	proof_id=$(sed -n 's/^key \([^ ]*\) for .*/\1/p' "${own}")
	[ -n "${proof_id}" ] || die "no key identifier for the mailbox fixture"
	mail_rpc() {
		curl -fsS ${DIAL} -H "Authorization: Bearer ${proof}" -H 'Content-Type: application/json' \
			-H 'Connect-Protocol-Version: 1' --data-binary @- "http://roster:8080/roster.EmailService/$1"
	}
	verify_mail() (
		link=$(printf '{"ref":{"address":%s}}' "$(mailbox "$1")" | mail_rpc Claim | json token)
		[ -n "${link}" ] || die "mailbox confirmation link missing"
		printf '{"token":"%s"}' "${link}" | mail_rpc Confirm >/dev/null
	)
	profile_ask() {
		ask "$@" -H 'X-Auth-Request-User: wrong' -H 'X-Auth-Request-Email: wrong' \
			-H 'X-Auth-Request-Preferred-Username: wrong' -H 'X-Auth-Request-Groups: wrong'
	}
	profile_allowed() {
		entry_allowed "$1"
		# The app uses the work address for existing owners and administrators.
		[ "$(saw x-auth-request-email)" = "${work}" ] || die "$1 did not identify the existing owner"
		[ "$(saw x-auth-request-preferred-username)" = "${SEED_USER}" ] || die "$1 did not supply the alias"
		[ -z "$(saw x-auth-request-groups)" ] || die "$1 supplied an unconfigured identity header"
	}
	# These routes have a different upstream. The signed assertion goes only
	# to it, and the proxy replaces the caller's header even on a browser.
	signed_ask() {
		profile_ask "$@" -H 'X-Door-Assertion: supplied-by-client'
		[ -z "$(answered x-door-assertion)$(answered authorization)" ] || die "credentials reached the caller"
	}
	verify_mail "${other}"
	# No service entry role exists yet. Browsers keep their separate OIDC
	# route. This key-only route asks the site on every request.
	signed_ask "${WIKI}/downstream" -b "${jar}"
	[ "${got}" = 401 ] && [ -z "$(answered location)" ] && grep -q '"sign_in": {' "${page}" \
		|| die "the key-only route did not offer a key (${got})"
	signed_ask "${WIKI}/downstream" -H "${bearer}"
	[ "${got}" = 200 ] && [ "$(cat "${page}")" = "docs allowed" ] || die "the site did not admit the reader (${got})"
	signed_ask "${WIKI}/downstream" -H "${bearer}"
	entry_denied "the site withdrew access"
	[ "$(cat "${page}")" = "docs denied" ] || die "the site's denial did not reach the reader"
	signed_ask "${WIKI}/downstream-more" -H "${bearer}"
	entry_denied "an unmatched path on the same door"
	signed_ask "${WIKI}/signed" -H "${bearer}"
	entry_denied "the permission route before the grant"
	grep -q 'the holder does not have access to this service' "${page}" || die "expected the entry permission check"
	step "  downstream authorization" "same key, site changed 200 to 403"

	as_operator role add "${role}" "$(printf '{"app":{"slug":{"alias":"door","tenant":{"alias":"%s"}}},"methods":["/door.Wiki/Enter"]}' "${tenant}")"
	printf '{"role":{"slug":{"alias":"wiki-entry","tenant":{"alias":"%s"}}},"holder":{"slug":{"alias":"%s","tenant":{"alias":"%s"}}}}' \
		"${tenant}" "${SEED_USER}" "${tenant}" | as_operator binding add -
	profile_ask "${WIKI}/controlled" -b "${jar}"
	entry_denied "only a subdomain address proved"
	verify_mail "${work}"
	profile_ask "${WIKI}/controlled/page?view=1" -b "${jar}"
	profile_allowed "the shared cookie at wiki"
	profile_ask "${NOTES}/" -b "${jar}"
	entry_allowed "the same browser through the original proxy at notes"
	[ "$(saw x-auth-request-email)" = "${original_email}" ] && [ "$(saw x-auth-request-preferred-username)" = "${original_alias}" ] \
		|| die "the original delegated route changed its identity headers"
	ask "${NOTES}/controlled" -b "${jar}" -H "X-Forwarded-Host: ${wiki}"
	entry_denied "the same cookie at notes"
	ask "${WIKI}/controlled-more" -b "${jar}" -H 'X-Forwarded-Uri: /controlled'
	entry_denied "a different path segment"
	profile_ask "${WIKI}/controlled" -H "${bearer}"
	profile_allowed "the scoped key at wiki"
	[ -z "$(saw authorization)" ] || die "the page received the key"
	signed_ask "${WIKI}/signed" -b "${jar}"
	[ "${got}" = 200 ] && [ "$(cat "${page}")" = browser ] || die "the browser did not keep its headers (${got})"
	signed_ask "${WIKI}/signed" -H "${bearer}"
	[ "${got}" = 200 ] && [ "$(cat "${page}")" = verified ] || die "the page did not verify the assertion (${got})"
	signed_ask "${WIKI}/signed/private" -H "${bearer}"
	entry_denied "the site's own policy"
	[ "$(cat "${page}")" = "site denied" ] || die "the site's refusal changed"
	signed_ask "${WIKI}/signed" -X POST -H "${bearer}"
	entry_denied "a write by a read-only key at the signed page"
	step "  the signed page" "verified the key's holder, kept its own 403"
	verify_mail "${second}"
	as_operator key revoke "${proof_id}"
	unset proof
	profile_ask "${WIKI}/controlled" -H "${bearer}"
	entry_denied "two matching verified addresses"
	signed_ask "${WIKI}/signed" -H "${bearer}"
	entry_denied "an ambiguous address on the signed page"
	as_operator email erase "${second_id}"
	profile_ask "${WIKI}/controlled" -H "${bearer}"
	profile_allowed "one address remains"
	step "  verified address and alias" "one match required, both credentials agree"
	as_operator role narrow "${role}" '{"methods":["/door.Wiki/Enter"]}'
	ask "${WIKI}/controlled" -b "${jar}"
	entry_denied "the same cookie after grant removal"
	ask "${WIKI}/controlled" -H "${bearer}"
	entry_denied "the same key after grant removal"
	signed_ask "${WIKI}/signed" -H "${bearer}"
	entry_denied "the signed page after grant removal"
	step "one browser, two services" "only wiki, then neither by cookie or key"
fi

# 9. The same two hosts over TLS use Door itself as the OIDC client. One
# replica starts the flow, the other handles the callback and logout. All
# requests to the page go through Traefik and ask the first replica.
#
# The test browser alone accepts Traefik's generated test certificate. The
# issuer is the loopback address that the two replicas share with Hydra.
# --connect-to keeps every issuer URL and cookie intact from this container.
site_flow() (
	id=$1
	site=https://${id}.behind.test:8000
	login=http://login.oidc.test:8091
	browse() { c --insecure --connect-to 127.0.0.1:4444:door-issuer:4444 "$@"; }
	i=0
	until got=$(curl -ksS ${PROBE} -o /dev/null -w '%{http_code}' "${site}/" 2>/dev/null) && [ "${got}" = 401 ]; do
		i=$((i + 1))
		[ "${i}" -lt 30 ] || die "${id} never answered a script (${got:-nothing})"
		sleep 1
	done
	ask --insecure "${site}/"
	told 401 "a script at ${id}"
	[ "$(answered www-authenticate)" = Bearer ] || die "${id} did not ask for a bearer key"

	if [ "${id}" = wiki ]; then
		profile_ask --insecure "${site}/" -H "${bearer}"
		profile_allowed "the wiki key without a cookie"
		[ -z "$(saw authorization)" ] || die "wiki received a scoped key"
	fi

	# This Hydra is in memory and starts empty each run.
	curl -fsS ${DIAL} -o /dev/null -H 'Content-Type: application/json' \
		-d "{\"client_id\":\"${id}\",\"client_secret\":\"${id}-development-secret\",
			\"grant_types\":[\"authorization_code\",\"refresh_token\"],\"response_types\":[\"code\"],
			\"scope\":\"openid offline_access\",\"token_endpoint_auth_method\":\"client_secret_basic\",
			\"redirect_uris\":[\"${site}/oidc/callback\"]}" http://door-issuer:4445/admin/clients

	# Signing out of wiki ended only its own session. The issuer still
	# remembers this browser, which has no sign-in grant at notes yet.
	if [ "${id}" = notes ]; then
		l=$(browse -o /dev/null -D - "${site}/oidc/login?next=/" | loc)
		l=$(browse -o /dev/null -D - "${l}" | loc)
		case "${l}" in
		"${login}/login?login_challenge="*) ;;
		*) die "notes raised no login challenge" ;;
		esac
		l=$(browse -o /dev/null -D - "${l}" | loc)
		[ -n "${l}" ] || die "the Login App drew the form again for the wiki browser"
		l=$(browse -o /dev/null -D - "${l}" | loc)
		case "${l}" in
		"${site}/oidc/callback?"*) ;;
		*) die "the issuer did not return the refusal to notes" ;;
		esac
		case "&${l#*\?}&" in
		*'&code='*) die "notes got a code before its grant" ;;
		*'&error=access_denied&'*) step "  wiki's browser at notes" "access_denied, no code" ;;
		*) die "notes did not get access_denied" ;;
		esac
		as_operator role widen "@${tenant}/client-sign-in" '{"methods":["/login.Notes/SignIn"]}'
	fi

	got=$(browse -o /dev/null -w '%{http_code}' "${site}/oidc/login?next=%2F%2Felsewhere.test")
	[ "${got}" = 400 ] || die "${id} did not refuse an off-site return address (${got})"
	path='/a/page?of=two&parts=1'
	l=$(browse -o /dev/null -D - -H 'Accept: text/html' -H 'Sec-Fetch-Mode: navigate' \
		-H 'X-Forwarded-Host: elsewhere.test' "${site}${path}" | loc)
	case "${l}" in
	"${site}/oidc/login?"*) ;;
	*) die "${id} did not start login at its own origin" ;;
	esac
	l=$(browse -o /dev/null -D - "${l}" | loc)
	case "${l}" in
	http://127.0.0.1:4444/oauth2/auth?*) ;;
	*) die "${id} did not send the browser to its issuer" ;;
	esac
	l=$(browse -o /dev/null -D - "${l}" | loc)
	challenge=$(printf '%s' "${l}" | sed -n 's/.*login_challenge=//p')
	[ -n "${challenge}" ] || die "${id} raised no login challenge"
	if [ "${id}" = wiki ]; then
		got=$(browse -o /dev/null -w '%{http_code}' -X POST "${login}/session?login_challenge=${challenge}" \
			-H 'content-type: application/json' \
			-d "$(printf '{"alias":"%s","password":"%s"}' "${SEED_USER}" "${SEED_PASSWORD}")")
		[ "${got}" = 204 ] || die "${id} sign-in failed (${got})"
		to=$(browse -X POST "${login}/accept?login_challenge=${challenge}" | json redirect_to | sed 's|\\u0026|\&|g')
	else
		to=$(browse -o /dev/null -D - "${l}" | loc)
		[ -n "${to}" ] || die "notes asked for another sign-in after the grant"
	fi
	l=$(browse -o /dev/null -D - "${to}" | loc)
	l=$(browse -o /dev/null -D - "${l}" | loc)
	l=$(browse -o /dev/null -D - "${l}" | loc)
	case "${l}" in
	"${site}/oidc/callback?"*) ;;
	*) die "the issuer did not return to ${id}'s registered callback" ;;
	esac
	browse -o /dev/null -D "${head}" "${l}"
	l=$(loc <"${head}")
	case "${l}" in
	"${path}" | "${site}${path}") ;;
	*) die "${id} did not return to the original path and query" ;;
	esac
	grep -i '^set-cookie: __Host-roster_door=' "${head}" | grep -i '; Secure' | grep -qi '; HttpOnly' \
		|| die "${id} did not set a secure HttpOnly session cookie"
	profile_ask --insecure "${site}${path}" -b "${jar}"
	profile_allowed "the ${id} OIDC session"
	[ -z "$(saw cookie)" ] || die "${id} received the sign-in cookie"

	# The app keeps its own credentials. A refused scoped key is never
	# retried as a successful browser session.
	browse -o "${page}" -b 'theme=dark' -H 'Authorization: Bearer own' "${site}/"
	[ "$(saw cookie)" = 'theme=dark' ] && [ "$(saw authorization)" = 'Bearer own' ] || die "${id} lost its own credentials"
	got=$(browse -o "${page}" -w '%{http_code}' -H "${bearer}" "${site}/")
	if [ "${id}" = wiki ]; then
		[ "${got}" = 200 ] && [ "$(saw x-auth-request-user)" = "${sub}" ] || die "the wiki key did not pass"
		[ -z "$(saw authorization)$(saw cookie)" ] || die "wiki received a Door credential"
		got=$(browse -o /dev/null -w '%{http_code}' -H "${bearer}" -X POST "${site}/")
	fi
	[ "${got}" = 403 ] || die "${id} did not enforce the key's scope alongside a session (${got})"

	cp "${jar}" "${own}"
	got=$(browse -o /dev/null -w '%{http_code}' -X POST -H "Origin: ${site}" "${site}/oidc/logout")
	[ "${got}" = 204 ] || die "${id} logout failed (${got})"
	got=$(browse -o /dev/null -w '%{http_code}' -H 'Sec-Fetch-Mode: cors' "${site}/poll")
	[ "${got}" = 401 ] || die "${id} signed-out polling expected 401, got ${got}"
	if [ "${id}" = notes ]; then
		got=$(curl -ksS ${DIAL} -o /dev/null -w '%{http_code}' -b "${own}" -H 'Sec-Fetch-Mode: cors' "${site}/poll")
		[ "${got}" = 401 ] || die "the other replica still accepts the revoked Postgres session (${got})"
	fi
	step "  ${id}, two Door replicas" "one subject, credentials isolated, signed out"
)

# Refresh requests never visit the Login App. On the same SSO session,
# obtain and rotate both clients' grants before removing one permission.
withdraw_access() (
	issuer=http://127.0.0.1:4444
	login=http://login.oidc.test:8091
	browse() { c --connect-to 127.0.0.1:4444:door-issuer:4444 "$@"; }
	refresh_at() {
		reply=$(printf %s "$2" | curl -s ${DIAL} -u "$1:$1-development-secret" \
			-d grant_type=refresh_token --data-urlencode refresh_token@- http://door-issuer:4444/oauth2/token) \
			|| die "$1 refresh request failed"
	}
	for id in wiki notes; do
		callback="https://${id}.behind.test:8000/oidc/callback"
		l=$(browse -o /dev/null -D - -G "${issuer}/oauth2/auth" \
			-d "client_id=${id}" -d response_type=code -d "state=verify-consent-${id}" \
			--data-urlencode 'scope=openid offline_access' --data-urlencode "redirect_uri=${callback}" | loc)
		for hop in 1 2 3 4; do
			case "${l}" in
			"${callback}?"*) break ;;
			"${login}/login?"*|"${login}/consent?"*|"${issuer}/oauth2/auth?"*) ;;
			*) die "${id} unexpected redirect at SSO hop ${hop}" ;;
			esac
			l=$(browse -o /dev/null -D - "${l}" | loc)
		done
		case "${l}" in
		"${callback}?"*) ;;
		*) die "${id} refresh flow never reached the callback" ;;
		esac
		grant=$(printf %s "${l}" | sed -n 's/.*[?&]code=\([^&]*\).*/\1/p')
		[ -n "${grant}" ] || die "${id} refresh flow handed back no code"
		reply=$(printf %s "${grant}" | curl -fs ${DIAL} -u "${id}:${id}-development-secret" \
			-d grant_type=authorization_code --data-urlencode "redirect_uri=${callback}" \
			--data-urlencode code@- http://door-issuer:4444/oauth2/token) || die "${id} token exchange failed"
		who=$(printf %s "${reply}" | json id_token | cut -d. -f2 | tr '_-' '/+' \
			| awk '{ n = length($0) % 4; if (n) $0 = $0 substr("===", 1, 4 - n); print }' | base64 -d 2>/dev/null | json sub)
		[ "${who}" = "${sub}" ] || die "${id} did not name the expected holder"
		first=$(printf %s "${reply}" | json refresh_token)
		[ -n "${first}" ] || die "${id} received no refresh token"
		refresh_at "${id}" "${first}"
		next=$(printf %s "${reply}" | json refresh_token)
		[ -n "${next}" ] && [ "${next}" != "${first}" ] || die "${id} refresh did not rotate before withdrawal"
		case "${id}" in
		wiki) wiki_refresh=${next} ;;
		notes) notes_refresh=${next} ;;
		esac
	done
	step "  same holder at wiki and notes" "both refreshed before withdrawal"

	# Use the same broker as the serving instance. The Login App has to
	# hear the change and ask Hydra to revoke just this grant.
	ROSTER_WATCH_BROKER=postgres as_operator role narrow "@${tenant}/client-sign-in" '{"methods":["/login.Notes/SignIn"]}'
	i=0
	while [ "${i}" -lt 16 ]; do
		i=$((i + 1))
		sleep 1
		refresh_at notes "${notes_refresh}"
		[ "$(printf %s "${reply}" | json error)" != invalid_grant ] || break
		notes_refresh=$(printf %s "${reply}" | json refresh_token)
		[ -n "${notes_refresh}" ] || die "unexpected result during notes refresh"
	done
	[ "$(printf %s "${reply}" | json error)" = invalid_grant ] || die "notes refresh did not return invalid_grant"
	refresh_at wiki "${wiki_refresh}"
	[ -n "$(printf %s "${reply}" | json access_token)" ] && [ -n "$(printf %s "${reply}" | json refresh_token)" ] \
		|| die "wiki did not refresh after the notes grant was withdrawn"
	step "  after withdrawing notes" "notes invalid_grant, wiki still refreshes"
)

if [ "${DOOR_OIDC:-}" = 1 ]; then
	# This Login App shares the original app's key. Grant its local holder
	# the read that admission needs without provisioning a replacement key.
	as_operator role widen "@${tenant}/login-app" '{"methods":["/roster.HolderService/Reaches"]}'
	as_operator role add "@${tenant}/client-sign-in" "$(printf '{"app":{"slug":{"alias":"login-app","tenant":{"alias":"%s"}}},"methods":["/login.Wiki/SignIn"]}' "${tenant}")"
	printf '{"role":{"slug":{"alias":"client-sign-in","tenant":{"alias":"%s"}}},"holder":{"slug":{"alias":"%s","tenant":{"alias":"%s"}}}}' \
		"${tenant}" "${SEED_USER}" "${tenant}" | as_operator binding add -
	: >"${jar}"
	site_flow wiki
	site_flow notes
	withdraw_access
	as_operator email erase "${work_id}"
	as_operator email erase "${other_id}"
	as_operator role narrow "@${tenant}/door-app" '{"methods":["/roster.EmailService/List"]}'
fi

# 10. The key ended by its person, by the account page's own calls, and refused
#    within what the door keeps of it.
: >"${jar}"
got=$(c -o /dev/null -w '%{http_code}' -X POST "${ACCOUNT}/session" -H 'content-type: application/json' \
	-d "$(printf '{"alias":"%s","password":"%s"}' "${SEED_USER}" "${SEED_PASSWORD}")")
[ "${got}" = "204" ] || die "${SEED_USER} could not sign in at the account front door again (${got})"
rpc() { c -w '\n%{http_code}' -X POST "${ACCOUNT}/roster.ApiKeyService/$1" -H 'content-type: application/json' -H 'connect-protocol-version: 1' -d "$2"; }
name=$(printf '%s' "${begin}" | json name)
# Without its spaces, of which a name and an identifier have none: roster writes
# this one with `protojson`, which puts one after each comma or not by which
# build it is, on purpose. Every other answer read here is `encoding/json`'s,
# which has one spelling.
keys=$(rpc List '{}' | tr -d ' ')
# Each key is an object of its own that begins with its identifier.
id=$(printf '%s' "${keys}" | sed 's/{"id":"\([^"]*\)","holder"/\n\1 /g' | awk -v n="\"alias\":\"${name}\"" 'index($0, n) { print $1 }')
case "${id}" in
"" | *[!A-Za-z0-9+/=]*) die "the key is not among ${SEED_USER}'s own: ${keys}" ;;
esac
said=$(rpc Erase "$(printf '{"id":"%s"}' "${id}")")
[ "$(printf '%s' "${said}" | tail -n 1)" = "200" ] || die "${SEED_USER} could not end the key: ${said}"
since=$(date +%s)
if [ "${DOOR_OIDC:-}" = 1 ]; then
	signed_ask "${WIKI}/signed" -H "${bearer}"
	[ "${got}" = 401 ] || die "the signed route did not recheck the revoked key (${got})"
fi
ask "${WIKI}/" -H "${bearer}"
until [ "${got}" = "401" ]; do
	[ "$(($(date +%s) - since))" -le "${KEPT}" ] || die "a key ended ${KEPT}s ago still passes (${got})"
	sleep 1
	ask "${WIKI}/" -H "${bearer}"
done
told 401 "a key that was ended"
step "${SEED_USER} ends the key" "${got}, $(($(date +%s) - since))s later"

echo "door: ok"
