#!/bin/sh
# A terminal, signed in end to end through a real Hydra: the client roster
# ships for one (`cli`), walked the way a command line uses it.
#
# A terminal is a **public** client. It is a binary somebody installed, so it
# keeps no secret, and what proves it is the one that asked for a code is PKCE.
# It signs somebody in by the code grant, back to the loopback interface on
# whatever port it could open (RFC 8252 §7.3), or by the device grant where no
# browser is at hand; it keeps a refresh token, and it revokes that token to
# sign out. payday's `authoidc.Terminal` is that flow, and this walks it with
# curl against the registration `compose.yaml` and `deploy/clients/cli.json`
# ship.
#
# # What it holds, in order
#
#   - the code grant, back at a loopback port the client was not registered
#     with, with PKCE and **no secret**, ending in tokens
#   - that the flow was the tenant's whose host the client registered: a
#     loopback address says nothing about the tenant (#450), so the person who
#     signed in is the one of the tenant its other redirect is at
#   - the access token's `aud`, and its `scope` beside `scp`: the issuer writes
#     `scp`, an array, and a reader of RFC 9068 tokens looks for `scope`, a
#     string, so the issuer is told to write both (`compose.yaml`,
#     `deploy/hydra.yaml`)
#   - the device grant, for the same client
#   - a refresh asked by `offline_access`, the standard's word, and taken.
#     `docker/flow.sh` asks `offline`, the issuer's, so both are walked
#   - the refresh token spent once: the spent one is refused
#   - the refresh token revoked, after which a refresh is refused
#
# Run through `scripts/hydra.sh`, from inside the compose network, and by
# `scripts/cluster.sh` as a Job, against the shipped document.
set -eu

# What every call here is willing to wait for, in one place; see `docker/dial.sh`.
. "$(dirname "$0")/dial.sh"

: "${ISSUER:=http://hydra.test:4444}"
: "${LOGIN:=http://login.test:8091}"
: "${ADMIN:=http://hydra:4445}"
: "${SEED_USER:=erin}"
: "${SEED_PASSWORD:=correct horse battery staple}"
# The terminal's client, by a name of its own, as `device.sh`'s is: the Login
# App's container, which this runs in, carries `OAUTH_CLIENT=demo`, and a walk
# that read that one signed in as the demo product and was refused at the
# exchange for sending no secret.
: "${TERMINAL_CLIENT:=cli}"
# A loopback address on a port of its own, which the client registered with no
# port: Hydra leaves the port out of the comparison for a loopback address, and
# nothing listens here -- where the issuer sends the browser is the answer.
: "${CALLBACK:=http://127.0.0.1:53117/callback}"
# The API it calls, which the client is registered for.
: "${AUDIENCE:=urn:roster:demo:api}"
# `offline_access` and not `offline`: the standard's word, and the one
# `authoidc.Terminal` asks by default. The registration carries both.
: "${SCOPE:=openid offline_access profile email}"

jar=$(mktemp)
trap 'rm -f "${jar}"' EXIT

c() { curl -sS ${DIAL} -c "${jar}" -b "${jar}" "$@"; }
loc() { tr -d '\r' | awk '/^[Ll]ocation:/{print $2}'; }
code() { tr -d '\r' | awk '/^HTTP/{print $2; exit}'; }
# Hydra was configured with the name a **browser on the host** uses, and this is
# not that. Only the host moves; every challenge and code in the query does not.
fix() { sed "s|http://localhost:8091|${LOGIN}|; s|http://localhost:4444|${ISSUER}|"; }
json() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }
step() { printf '%-38s %s\n' "$1" "$2"; }
die() { echo "terminal: $*" >&2; exit 1; }
# The payload of a JWT, base64url with the padding put back -- `flow.sh`'s line.
payload() { cut -d. -f2 | tr '_-' '/+' | awk '{ n = length($0) % 4; if (n) $0 = $0 substr("===", 1, 4 - n); print }' | base64 -d; }
enc() { printf '%s' "$1" | sed 's|%|%25|g; s|:|%3A|g; s|/|%2F|g; s| |+|g; s|\[|%5B|g; s|\]|%5D|g'; }

# ask asks the token endpoint as a public client does: `client_id` in the body
# and no secret anywhere, which is what `golang.org/x/oauth2` sends for a client
# with none. Its answer is in `token`.
ask() {
	token=$(curl -sS ${DIAL} -X POST "${ISSUER}/oauth2/token" -d "client_id=${TERMINAL_CLIENT}" "$@")
}

# sign_in answers a login challenge in a browser as the person, and follows the
# flow on until `until` is where the browser is sent: the consent hop is a
# redirect under `consent: skip` and a screen under `ask`, and a device's is
# always a screen, so a screen is answered `allow` wherever one is drawn. Leaves
# where it ended in `landed`.
sign_in() {
	l=$1
	until=$2
	challenge=$(printf '%s' "${l}" | sed 's/.*login_challenge=//; s/&.*//')

	got=$(c -o /dev/null -w '%{http_code}' "${l}")
	[ "${got}" = "200" ] || die "the sign-in page answered ${got}"

	# A password accepted is the tenant resolved: the alias is one person's
	# within a tenant, and the Login App asks roster for them in the tenant the
	# flow is about. Refused here, no tenant was read off the registration.
	head=$(c -o /dev/null -D - -X POST "${LOGIN}/session?login_challenge=${challenge}" \
		-H 'content-type: application/json' \
		-d "$(printf '{"alias":"%s","password":"%s"}' "${SEED_USER}" "${SEED_PASSWORD}")" | tr -d '\r')
	cookie=$(printf '%s' "${head}" | awk '/^[Ss]et-[Cc]ookie:/{print $2}' | sed 's/;$//')
	[ -n "${cookie}" ] || die "the password was not accepted; the flow resolved no tenant"
	step "  ${SEED_USER} types the password" "$(printf '%s' "${head}" | code), ${cookie%%=*}"

	l=$(c -X POST "${LOGIN}/accept?login_challenge=${challenge}" \
		| json redirect_to | sed 's|\\u0026|\&|g; s|\\/|/|g' | fix)
	case "${l}" in http*) ;; *) die "nothing was accepted: ${l}" ;; esac

	i=0
	while [ "${i}" -lt 8 ]; do
		i=$((i + 1))
		case "${l}" in "${until}"*) break ;; esac
		head=$(c -o /dev/null -D - "${l}" | tr -d '\r')
		next=$(printf '%s' "${head}" | loc | fix)
		if [ -z "${next}" ] && [ "$(printf '%s' "${head}" | code)" = "200" ]; then
			case "${l}" in
			*consent_challenge=*)
				consent=$(printf '%s' "${l}" | sed 's/.*consent_challenge=//; s/&.*//')
				l=$(c -X POST "${LOGIN}/consent" -d "consent_challenge=${consent}" -d "allow=1" \
					| json redirect_to | sed 's|\\u0026|\&|g; s|\\/|/|g' | fix)
				case "${l}" in http*) ;; *) die "the consent's answer named nowhere to go: ${l}" ;; esac
				step "  the consent, drawn" "allowed"
				continue
				;;
			esac
			break
		fi
		[ -n "${next}" ] || die "the flow stopped at ${l}: $(printf '%s' "${head}" | code)"
		l=${next}
	done
	landed=${l}
}

# 1. PKCE: a verifier made for this flow alone, and its S256 challenge. A public
#    client has no secret, so this pair is the whole of what says the code is
#    spent by whoever asked for it.
verifier=$(head -c 32 /dev/urandom | base64 | tr '+/' '-_' | tr -d '=\n')
challenge_s256=$(printf '%s' "${verifier}" | sha256sum | cut -d' ' -f1 | xxd -r -p | base64 | tr '+/' '-_' | tr -d '=\n')
[ "${#verifier}" = "43" ] && [ -n "${challenge_s256}" ] || die "no PKCE pair could be made"

# 2. The terminal sends a browser to the issuer, asking to come back to a
#    loopback port, for the API it calls, with the challenge and no secret.
authorize="${ISSUER}/oauth2/auth?client_id=${TERMINAL_CLIENT}&response_type=code&scope=$(enc "${SCOPE}")&redirect_uri=$(enc "${CALLBACK}")&audience=$(enc "${AUDIENCE}")&code_challenge=${challenge_s256}&code_challenge_method=S256&state=abcdefghijklmnopqrst"
l=$(c -o /dev/null -D - "${authorize}" | loc | fix)
case "${l}" in
*login_challenge=*) ;;
*) die "the issuer raised no login challenge for a loopback port, PKCE and no secret: ${l}" ;;
esac
step "a terminal sends a browser to hydra" "a loopback port, PKCE, no secret"

sign_in "${l}" "${CALLBACK}"

# 3. The code comes back to the port the terminal asked with, which its client
#    registered with no port. Nothing listens there; where the issuer sends the
#    browser is the answer.
case "${landed}" in
"${CALLBACK}?"*code=*) ;;
*) die "the code was not sent to ${CALLBACK}: ${landed}" ;;
esac
grant=$(printf '%s' "${landed}" | sed 's/.*[?&]code=//; s/&.*//')
[ -n "${grant}" ] || die "no authorization code came back: ${landed}"
step "the code, at the loopback port" "$(printf '%s' "${CALLBACK}" | sed 's|/callback$||')"

# 4. And exchanged with the verifier and no secret, which is tokens: an
#    `id_token`, an access token for the API, and a refresh token, because the
#    terminal asked `offline_access`.
ask -d grant_type=authorization_code -d "code=${grant}" -d "redirect_uri=${CALLBACK}" -d "code_verifier=${verifier}"
id=$(printf '%s' "${token}" | json id_token)
at=$(printf '%s' "${token}" | json access_token)
refresh=$(printf '%s' "${token}" | json refresh_token)
[ -n "${id}" ] || die "the code was exchanged for no id_token: ${token}"
[ -n "${at}" ] || die "the code was exchanged for no access token: ${token}"
[ -n "${refresh}" ] || die "no refresh token, and the terminal asked offline_access: ${token}"
step "exchanged with the verifier alone" "id_token, access token, refresh token"

# 5. The person is the one of the tenant whose host the client registered
#    beside its loopback addresses (#450): `sub` is the `Holder.id` roster holds
#    for them, and the alias is theirs.
claims=$(printf '%s' "${id}" | payload)
sub=$(printf '%s' "${claims}" | json sub)
[ -n "${sub}" ] || die "the id_token carries no subject: ${claims}"
if [ -n "${EXPECT_SUB:-}" ] && [ "${sub}" != "${EXPECT_SUB}" ]; then
	die "the id_token names ${sub}, and ${SEED_USER} is ${EXPECT_SUB}"
fi
printf '%s' "${claims}" | grep -q '"preferred_username":"'"${SEED_USER}"'"' \
	|| die "the id_token carries no preferred_username for ${SEED_USER}: ${claims}"
step "signed in at the tenant" "by its other redirect, sub ${sub}"

# 6. The access token: for the API it asked for, and its scopes said both ways.
#    `scp` is the issuer's array; `scope`, a string, is RFC 9068's, which a
#    reader of the token looks for -- and which the issuer writes only when told
#    `strategies.jwt.scope_claim: both`.
atc=$(printf '%s' "${at}" | payload)
printf '%s' "${atc}" | grep -q '"aud":\[[^]]*"'"${AUDIENCE}"'"' || die "the access token is not for ${AUDIENCE}: ${atc}"
printf '%s' "${atc}" | grep -q '"sub":"'"${sub}"'"' || die "the access token names somebody else: ${atc}"
said=$(printf '%s' "${atc}" | json scope)
case " ${said} " in
*" offline_access "*) ;;
*) die "the access token has no scope string with what was granted in it: ${atc}" ;;
esac
printf '%s' "${atc}" | grep -q '"scp":\[[^]]*"offline_access"' || die "the access token has no scp beside scope: ${atc}"
step "the access token" "aud ${AUDIENCE}, scope beside scp"

# 7. The device grant, for the same client: the terminal with no browser at
#    hand. A person opens the address it printed somewhere else -- a browser the
#    issuer remembers nothing about, so the jar starts empty.
: >"${jar}"
begun=$(curl -sS ${DIAL} -X POST "${ISSUER}/oauth2/device/auth" \
	-d "client_id=${TERMINAL_CLIENT}" -d "scope=${SCOPE}" -d "audience=${AUDIENCE}")
device_code=$(printf '%s' "${begun}" | json device_code)
user_code=$(printf '%s' "${begun}" | json user_code)
verify=$(printf '%s' "${begun}" | json verification_uri | sed 's|\\/|/|g')
[ -n "${device_code}" ] && [ -n "${user_code}" ] && [ -n "${verify}" ] \
	|| die "the issuer began no device flow for the terminal's client: ${begun}"
step "the same client, with no browser" "${user_code}"

ask -d 'grant_type=urn:ietf:params:oauth:grant-type:device_code' -d "device_code=${device_code}"
printf '%s' "${token}" | grep -q 'authorization_pending' || die "polling before anybody typed the code answered: ${token}"
step "  it polls before anybody typed it" "authorization_pending"

l=$(c -o /dev/null -D - "$(printf '%s' "${verify}" | fix)" | loc | fix)
case "${l}" in
*/device*device_challenge=*) ;;
*) die "the issuer did not send the browser to the login app's device screen: ${l}" ;;
esac
dc=$(printf '%s' "${l}" | sed 's/.*device_challenge=//; s/&.*//')
got=$(c -o /dev/null -w '%{http_code}' "${l}")
[ "${got}" = "200" ] || die "the device screen answered ${got}"
to=$(c -X POST "${LOGIN}/device" -d "device_challenge=${dc}" -d "user_code=${user_code}" \
	| json to | sed 's|\\u0026|\&|g; s|\\/|/|g' | fix)
case "${to}" in http*) ;; *) die "the code was accepted and named nowhere: ${to}" ;; esac
l=$(c -o /dev/null -D - "${to}" | loc | fix)
case "${l}" in
*login_challenge=*) ;;
*) die "accepting the code did not raise a login challenge: ${l}" ;;
esac
step "  a person types the code" "an ordinary flow"

# Where a device's flow ends is the issuer's own page and no callback; it is
# followed to the first page drawn.
sign_in "${l}" "@nowhere@"

i=0
until [ "${i}" -ge 10 ]; do
	ask -d 'grant_type=urn:ietf:params:oauth:grant-type:device_code' -d "device_code=${device_code}"
	case "${token}" in *'"id_token"'*) break ;; esac
	i=$((i + 1))
	sleep 1
done
did=$(printf '%s' "${token}" | json id_token)
[ -n "${did}" ] || die "the terminal polled and was never handed a token: ${token}"
dsub=$(printf '%s' "${did}" | payload | json sub)
[ "${dsub}" = "${sub}" ] || die "the device grant signed in ${dsub}, and the code grant ${sub}"
device_refresh=$(printf '%s' "${token}" | json refresh_token)
[ -n "${device_refresh}" ] || die "the device grant handed out no refresh token, and the terminal asked offline_access: ${token}"
step "  and the terminal is handed tokens" "the same sub, and a refresh token"

# 8. A refresh, of the token the code grant handed out for `offline_access`:
#    taken, and the issuer rotates it.
spent=${refresh}
ask -d grant_type=refresh_token -d "refresh_token=${spent}"
refresh=$(printf '%s' "${token}" | json refresh_token)
[ -n "${refresh}" ] && [ -n "$(printf '%s' "${token}" | json access_token)" ] \
	|| die "a refresh token asked by offline_access did not refresh: ${token}"
[ "${refresh}" != "${spent}" ] || die "the issuer handed back the refresh token it was given: ${token}"
step "a refresh asked by offline_access" "taken, and rotated"

# 9. And the one spent is spent: asked again, it is refused. (The issuer reads
#    a spent token asked again as a stolen one and ends what it rotated to as
#    well, which is why the revocation below is of the device's token.)
ask -d grant_type=refresh_token -d "refresh_token=${spent}"
case "${token}" in
*invalid_grant*) step "  the spent one, again" "refused, invalid_grant" ;;
*) die "a refresh token was spendable twice: ${token}" ;;
esac

# 10. Signing out is revoking the refresh token, which is what
#     `authoidc.Terminal` does: the public client names itself and sends no
#     secret. It refreshes first, so that the refusal after is about the
#     revocation and not about a token that never would have.
ask -d grant_type=refresh_token -d "refresh_token=${device_refresh}"
device_refresh=$(printf '%s' "${token}" | json refresh_token)
[ -n "${device_refresh}" ] || die "the device grant's refresh token did not refresh: ${token}"

got=$(curl -sS ${DIAL} -o /dev/null -w '%{http_code}' -X POST "${ISSUER}/oauth2/revoke" \
	-d "token=${device_refresh}" -d token_type_hint=refresh_token -d "client_id=${TERMINAL_CLIENT}")
[ "${got}" = "200" ] || die "the issuer answered ${got} to revoking the refresh token"
step "the terminal signs out" "the refresh token revoked"

ask -d grant_type=refresh_token -d "refresh_token=${device_refresh}"
case "${token}" in
*invalid_grant*) step "  and a refresh after it" "refused, invalid_grant" ;;
*) die "a revoked refresh token refreshed: ${token}" ;;
esac

echo "terminal: ok"
