#!/bin/sh
# A device with no browser, signed in end to end: RFC 8628 through a real Hydra.
#
# This is #14's Hydra half, and which half matters because the two are easy to
# confuse. `account/device.go` is how a **terminal** gets a roster credential, and
# `roster sign-in` walks that one; this is how a **device** gets an OAuth token out
# of this deployment's issuer -- a television signing in to a video product. Neither
# replaces the other and they share no code.
#
# # Why it is a walk rather than a test
#
# Because almost none of it is roster's. The code, its alphabet, its window, the
# `slow_down` a client that polls too fast is told, binding the code to the device
# that asked -- all Hydra's, and `login/login_test.go` runs against a fake one that
# says yes to a code in a map. What is left for roster is two handlers, and what
# nothing else can check is that Hydra's real endpoints are the ones they talk to:
#
#   - that `URLS_DEVICE_VERIFICATION` is what brings a browser here at all. Without
#     it Hydra serves its own fallback and the person looking at a television is
#     told a configuration key is not set
#   - that `device_challenge` is the parameter name, and `.../requests/device/accept`
#     the path, and `{"user_code": …}` the body. Get any of them wrong and Hydra
#     answers a 4xx the app reports as a mistyped code
#   - that a device client with **no redirect of its own** still resolves to a
#     tenant, which is `login/at.go`'s fallback and the case it was written for
#
# # And the poll is the assertion
#
# The device holds a `device_code` and asks the token endpoint for it, over and
# over. What this walk does is poll **before** anybody has typed anything -- which
# must be `authorization_pending` and must not be a token -- and again afterwards,
# which must be an `id_token` whose `sub` is the `Holder.id` roster holds. A walk
# that only polled at the end would pass against an issuer that handed a token out
# to anybody who asked.
#
# Run through `scripts/hydra.sh`, from inside the compose network.
set -eu

# What every call here is willing to wait for, in one place; see `docker/dial.sh`.
. "$(dirname "$0")/dial.sh"

: "${ISSUER:=http://hydra.test:4444}"
: "${LOGIN:=http://login.test:8091}"
: "${SEED_USER:=erin}"
: "${SEED_PASSWORD:=correct horse battery staple}"
# The public client with no secret, registered by `compose.yaml`. Its
# `redirect_uris` exist for one reason and it is not redirecting: see there.
: "${DEVICE_CLIENT:=device}"
# An API it asks a token for, which `compose.yaml` registers it for (#450).
: "${AUDIENCE:=urn:roster:demo:api}"
: "${ADMIN:=http://hydra:4445}"

jar=$(mktemp)
trap 'rm -f "${jar}"' EXIT

c() { curl -sS ${DIAL} -c "${jar}" -b "${jar}" "$@"; }
loc() { tr -d '\r' | awk '/^[Ll]ocation:/{print $2}'; }
code() { tr -d '\r' | awk '/^HTTP/{print $2; exit}'; }
# Hydra was configured with the name a **browser on the host** uses, and this is
# not that. Only the host moves; every challenge and code in the query does not.
fix() { sed "s|http://localhost:8091|${LOGIN}|; s|http://localhost:4444|${ISSUER}|"; }
json() { sed "s/.*\"$1\":\"//; s/\".*//"; }
step() { printf '%-38s %s\n' "$1" "$2"; }
die() { echo "device: $*" >&2; exit 1; }

# 1. The device asks. No browser, no secret, no redirect -- which is the whole
#    reason this grant exists.
begun=$(curl -sS ${DIAL} -X POST "${ISSUER}/oauth2/device/auth" \
	-d "client_id=${DEVICE_CLIENT}" -d 'scope=openid profile email' -d "audience=${AUDIENCE}")

device_code=$(printf '%s' "${begun}" | json device_code)
user_code=$(printf '%s' "${begun}" | json user_code)
verify=$(printf '%s' "${begun}" | json verification_uri | sed 's|\\/|/|g')

[ -n "${device_code}" ] || die "the issuer minted no device code: ${begun}"
[ -n "${user_code}" ] || die "the issuer printed no user code: ${begun}"
[ -n "${verify}" ] || die "the issuer named nowhere to go: ${begun}"
step "a device with no browser asks" "${user_code}"

# 2. And starts polling. This one must not be a token: nobody has typed anything,
#    and an issuer that answered here would be one handing credentials to whoever
#    asked for a device code.
waiting=$(curl -sS ${DIAL} -X POST "${ISSUER}/oauth2/token" \
	-d 'grant_type=urn:ietf:params:oauth:grant-type:device_code' \
	-d "device_code=${device_code}" -d "client_id=${DEVICE_CLIENT}")
printf '%s' "${waiting}" | grep -q 'authorization_pending' \
	|| die "polling before anybody typed the code answered: ${waiting}"
printf '%s' "${waiting}" | grep -q '"id_token"' \
	&& die "the issuer handed out a token nobody had approved: ${waiting}"
step "it polls before anybody typed it" "authorization_pending"

# 3. A person opens the address it printed. Hydra sends them to the Login App's
#    fourth screen -- and **that** is what `URLS_DEVICE_VERIFICATION` buys: without
#    it this lands on Hydra's own fallback page instead.
l=$(c -o /dev/null -D - "$(printf '%s' "${verify}" | fix)" | loc | fix)
case "${l}" in
*/device*device_challenge=*) ;;
*) die "the issuer did not send the browser to the login app's device screen: ${l}" ;;
esac
challenge=$(printf '%s' "${l}" | sed 's/.*device_challenge=//; s/&.*//')
step "a person opens what it printed" "-> /device"

# The screen itself, which asks the app nothing: there is no `GET
# .../requests/device` at Hydra, so unlike every other screen here there is no
# `/flow` behind it. 200 is the whole assertion.
got=$(c -o /dev/null -w '%{http_code}' "${l}")
[ "${got}" = "200" ] || die "the device screen answered ${got}"
step "the screen is drawn" "${got}"

# 4. A wrong code first, because the answer to one is the thing a person will see
#    most often and the one this app has to get right. 400 and not 502: Hydra
#    refusing what somebody typed is not the deployment being broken.
got=$(c -o /dev/null -w '%{http_code}' -X POST "${LOGIN}/device" \
	-d "device_challenge=${challenge}" -d 'user_code=BCDF-GHJK')
[ "${got}" = "400" ] || die "a wrong code answered ${got}, where 400 was asked for"
step "a wrong code" "${got}"

# 5. The right one. What comes back is where to go, and where it goes is the
#    ordinary flow -- which is the point of this half being two handlers wide.
to=$(c -X POST "${LOGIN}/device" \
	-d "device_challenge=${challenge}" -d "user_code=${user_code}" \
	| json to | sed 's|\\u0026|\&|g; s|\\/|/|g' | fix)
case "${to}" in http*) ;; *) die "the code was accepted and named nowhere: ${to}";; esac
step "the code somebody typed" "-> the issuer"

l=$(c -o /dev/null -D - "${to}" | loc | fix)
case "${l}" in
*login_challenge=*) ;;
*) die "accepting the code did not raise a login challenge: ${l}" ;;
esac
login_challenge=$(printf '%s' "${l}" | sed 's/.*login_challenge=//; s/&.*//')
step "and hydra raises a login challenge" "an ordinary flow"

# 6. From here it is `docker/flow.sh`'s walk, and the part that is checked here is
#    that it **is** -- including the tenant, which a device flow carries no
#    redirect to say. `login/at.go` falls back to what the client registered, so a
#    password refused at this step is that fallback not working.
got=$(c -o /dev/null -w '%{http_code}' "${l}")
[ "${got}" = "200" ] || die "the sign-in page answered ${got}"

head=$(c -o /dev/null -D - -X POST "${LOGIN}/session?login_challenge=${login_challenge}" \
	-H 'content-type: application/json' \
	-d "$(printf '{"alias":"%s","password":"%s"}' "${SEED_USER}" "${SEED_PASSWORD}")" | tr -d '\r')
cookie=$(printf '%s' "${head}" | awk '/^[Ss]et-[Cc]ookie:/{print $2}' | sed 's/;$//')
[ -n "${cookie}" ] || die "the password was not accepted; a device flow resolved no tenant"
step "${SEED_USER} types the password" "$(printf '%s' "${head}" | code), ${cookie%%=*}"

# The jar carries that cookie, as `docker/flow.sh` says, and nothing sends it
# by hand: beside the jar's, a second is none to `authsession`.
to=$(c -X POST "${LOGIN}/accept?login_challenge=${login_challenge}" \
	| json redirect_to | sed 's|\\u0026|\&|g; s|\\/|/|g' | fix)
case "${to}" in http*) ;; *) die "nothing was accepted: ${to}";; esac

# The consent hop, which for a device is **a screen, whatever `login.consent`
# says** -- and `login.sh` runs with `skip`, so a redirect here is the defect this
# step is for. The screen the code was typed at could not say whose device this
# is: Hydra has no getter for a device challenge. The consent screen is the first
# thing that can, so it is drawn before anything is granted (`login/login.go`,
# `sentByItsClient`).
#
# It is also the one place that reading is held against a real Hydra. The app
# tells a device's consent from a client's by the request Hydra recorded --
# `…/oauth2/device/verify` rather than `…/oauth2/auth` -- because the consent
# request has no field for it. An issuer that records something else for a
# device's flow is red here.
l=$(c -o /dev/null -D - "${to}" | loc | fix)
case "${l}" in
*/consent*consent_challenge=*) ;;
*) die "signing in did not raise a consent challenge: ${l}" ;;
esac
consent=$(printf '%s' "${l}" | sed 's/.*consent_challenge=//; s/&.*//')

got=$(c -o /dev/null -w '%{http_code}' "${l}")
[ "${got}" = "200" ] || die "a device's consent answered ${got} where a screen names its client"
asking=$(c "${LOGIN}/flow?consent_challenge=${consent}")
printf '%s' "${asking}" | grep -q '"client":"[^"]' \
	|| die "the screen has nothing to say whose device this is: ${asking}"
step "the consent, drawn whatever the mode" "$(printf '%s' "${asking}" | json client)"

# The answer, which is told to the page rather than redirected to: where it goes
# is the issuer, another origin. Where **that** ends is Hydra's own *you may close
# this* page rather than a callback, because a device flow has no browser to send
# a code to. That is the difference worth seeing.
l=$(c -X POST "${LOGIN}/consent" -d "consent_challenge=${consent}" -d "allow=1" \
	| json redirect_to | sed 's|\\u0026|\&|g; s|\\/|/|g' | fix)
case "${l}" in http*) ;; *) die "the consent's answer named nowhere to go: ${l}";; esac
step "somebody says allow" "$(printf '%s' "${l}" | cut -c1-40)…"
c -o /dev/null "${l}" || true

# 7. And the device, still polling, is handed a token. Which is the assertion the
#    whole script is for: everything above happened in a browser the device never
#    saw, and what it holds is a `device_code` and nothing else.
i=0
token=""
until [ "${i}" -ge 10 ]; do
	token=$(curl -sS ${DIAL} -X POST "${ISSUER}/oauth2/token" \
		-d 'grant_type=urn:ietf:params:oauth:grant-type:device_code' \
		-d "device_code=${device_code}" -d "client_id=${DEVICE_CLIENT}")
	case "${token}" in *'"id_token"'*) break ;; esac
	i=$((i + 1))
	sleep 1
done

id=$(printf '%s' "${token}" | json id_token)
[ -n "${id}" ] || die "the device polled and was never handed a token: ${token}"

# The payload, base64url with the padding put back -- `flow.sh`'s line.
payload() { cut -d. -f2 | tr '_-' '/+' | awk '{ n = length($0) % 4; if (n) $0 = $0 substr("===", 1, 4 - n); print }' | base64 -d; }
claims=$(printf '%s' "${id}" | payload)
sub=$(printf '%s' "${claims}" | json sub)
step "the device is handed a token" "sub ${sub}"

[ -n "${sub}" ] || die "the id_token carries no subject: ${claims}"
if [ -n "${EXPECT_SUB:-}" ] && [ "${sub}" != "${EXPECT_SUB}" ]; then
	die "the id_token names ${sub}, and ${SEED_USER} is ${EXPECT_SUB}"
fi

# And the same two things `flow.sh` asserts about any token this issuer hands out,
# because a device token is one: the person is named, and roster's answer about
# roster is not in it (`login/claims.go`).
printf '%s' "${claims}" | grep -q '"preferred_username":"'"${SEED_USER}"'"' \
	|| die "the id_token carries no preferred_username for ${SEED_USER}: ${claims}"
printf '%s' "${claims}" | grep -q '"methods"' \
	&& die "the id_token carries roster's method list"

# And the API it asked for: what the access token is for, as the issuer's own
# introspection answers it (#450). The device asked for it when it began, which
# is the one request a device makes with its parameters in it.
access=$(printf '%s' "${token}" | json access_token)
[ -n "${access}" ] || die "the device was handed no access token: ${token}"
seen=$(curl -sS ${DIAL} -X POST "${ADMIN}/admin/oauth2/introspect" -d "token=${access}")
printf '%s' "${seen}" | grep -q '"active":true' || die "the issuer does not know its own access token: ${seen}"
aud=$(printf '%s' "${seen}" | sed -n 's/.*"aud":\(\[[^]]*\]\).*/\1/p')
step "the access token is for" "${aud:-nothing}"
printf '%s' "${aud}" | grep -q "\"${AUDIENCE}\"" || die "the device asked for ${AUDIENCE} and the access token is not for it: ${seen}"

# 8. And the code is spent. A device that polls again gets nothing, and a person
#    who types the same code again is refused -- both of them Hydra's doing, and
#    both worth seeing because a code that outlived its flow would be a code
#    somebody could reuse from a screenshot.
again=$(curl -sS ${DIAL} -X POST "${ISSUER}/oauth2/token" \
	-d 'grant_type=urn:ietf:params:oauth:grant-type:device_code' \
	-d "device_code=${device_code}" -d "client_id=${DEVICE_CLIENT}")
printf '%s' "${again}" | grep -q '"id_token"' \
	&& die "the device code was spendable twice: ${again}"
step "and the device code is spent" "refused"

# 9. And a device that asks for an API its client is not registered for. The
#    issuer lets it through -- it compares a requested audience with the
#    registration as a URL, and a URN is a scheme and nothing else -- and the
#    Login App is what refuses it, at the consent: **before** the screen asks
#    anybody to allow it, where it was after they had. So the consent hop is the
#    page and not a redirect, since a browser sent on to the issuer with a
#    device's refusal is answered a bare 400; and `/flow` is 403, which the page
#    draws as *this login is not working*.
#
#    A browser of its own, so that the person signs in as the first walk did
#    rather than as somebody the issuer remembers.
: > "${jar}"
: "${STRAY_AUDIENCE:=urn:roster:other:api}"
begun=$(curl -sS ${DIAL} -X POST "${ISSUER}/oauth2/device/auth" \
	-d "client_id=${DEVICE_CLIENT}" -d 'scope=openid profile email' -d "audience=${STRAY_AUDIENCE}")
device_code=$(printf '%s' "${begun}" | json device_code)
user_code=$(printf '%s' "${begun}" | json user_code)
verify=$(printf '%s' "${begun}" | json verification_uri | sed 's|\\/|/|g')
[ -n "${device_code}" ] || die "the issuer minted no device code for ${STRAY_AUDIENCE}: ${begun}"
step "a device asks for another API" "${STRAY_AUDIENCE}"

l=$(c -o /dev/null -D - "$(printf '%s' "${verify}" | fix)" | loc | fix)
challenge=$(printf '%s' "${l}" | sed 's/.*device_challenge=//; s/&.*//')
to=$(c -X POST "${LOGIN}/device" \
	-d "device_challenge=${challenge}" -d "user_code=${user_code}" \
	| json to | sed 's|\\u0026|\&|g; s|\\/|/|g' | fix)
case "${to}" in http*) ;; *) die "the second code was accepted and named nowhere: ${to}";; esac
l=$(c -o /dev/null -D - "${to}" | loc | fix)
login_challenge=$(printf '%s' "${l}" | sed 's/.*login_challenge=//; s/&.*//')
[ -n "${login_challenge}" ] || die "the second code raised no login challenge: ${l}"
got=$(c -o /dev/null -w '%{http_code}' -X POST "${LOGIN}/session?login_challenge=${login_challenge}" \
	-H 'content-type: application/json' \
	-d "$(printf '{"alias":"%s","password":"%s"}' "${SEED_USER}" "${SEED_PASSWORD}")")
[ "${got}" = "204" ] || die "${SEED_USER}'s password answered ${got} on the second device"
to=$(c -X POST "${LOGIN}/accept?login_challenge=${login_challenge}" \
	| json redirect_to | sed 's|\\u0026|\&|g; s|\\/|/|g' | fix)
case "${to}" in http*) ;; *) die "nothing was accepted on the second device: ${to}";; esac
l=$(c -o /dev/null -D - "${to}" | loc | fix)
case "${l}" in
*/consent*consent_challenge=*) ;;
*) die "signing in on the second device did not raise a consent challenge: ${l}" ;;
esac
consent=$(printf '%s' "${l}" | sed 's/.*consent_challenge=//; s/&.*//')
step "  the code typed, ${SEED_USER} signed in" "-> /consent"

head=$(c -o /dev/null -D - "${l}" | tr -d '\r')
got=$(printf '%s' "${head}" | code)
[ "${got}" = "200" ] || die "a device's refused consent answered ${got} where the page is served: ${head}"
printf '%s' "${head}" | grep -qi '^location:' \
	&& die "a device's refused consent sent the browser on: ${head}"
step "  the consent is the page" "${got}, no redirect"

got=$(c -o /dev/null -w '%{http_code}' "${LOGIN}/flow?consent_challenge=${consent}")
[ "${got}" = "403" ] || die "/flow for a consent the app refused answered ${got} where 403 was asked for"
step "  and /flow for it" "${got}, this login is not working"

# The device's own wait, which is the **issuer's**: refused at the consent, the
# device is still answered `authorization_pending` until its code runs out, and
# nothing in this repository says how the issuer ends a device's request. It is
# written down so that the day the issuer ends it, this says so.
waiting=$(curl -sS ${DIAL} -X POST "${ISSUER}/oauth2/token" \
	-d 'grant_type=urn:ietf:params:oauth:grant-type:device_code' \
	-d "device_code=${device_code}" -d "client_id=${DEVICE_CLIENT}")
printf '%s' "${waiting}" | grep -q 'authorization_pending' \
	|| die "the issuer answers a refused device something new, which is worth knowing: ${waiting}"
step "  and the device still waits" "authorization_pending, the issuer's"

echo "device: ok"
