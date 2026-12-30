#!/bin/sh
# One authorization-code flow, end to end, from inside the compose network --
# and then the two things around it that only a real Hydra has.
#
# What it checks is the half no unit test can: that a **real** Hydra's
# redirects, challenges, cookies and remembered sessions fit the Login App.
# `login/login_test.go` runs the same flow against a fake, which is right for
# what that test is about -- which operator a challenge resolves to, and what
# ends up in the token -- and wrong for the protocol around it. Three things
# were wrong here that were green there: the challenge does not fit in a cookie,
# the app's own environment variables were reported as typos, and a one-shot
# recreated the deployment under the walk.
#
# Run through `scripts/hydra.sh`, which stands the deployment up first.
#
# Inside the network rather than against published ports, so it needs nothing
# exposed and works wherever the engine is. `--resolve` gives the two services
# names with a dot in them, because a cookie jar will not answer to a
# single-label host and this walk is mostly cookies.
set -eu

# What every call here is willing to wait for, in one place; see `docker/dial.sh`.
. "$(dirname "$0")/dial.sh"

: "${SEED_CUSTOMER:=contoso}"
: "${SEED_USER:=erin}"
: "${SEED_PASSWORD:=correct horse battery staple}"
: "${OAUTH_CLIENT:=demo}"
: "${CLIENT_SECRET:=demo-secret}"
: "${CALLBACK:=http://127.0.0.1:5555/callback}"
# Where a sign-out asks to come back to, which is a **different** registered URL
# from the callback and not always the same one: `examples/product` asks for its
# own origin, so a deployment registers that. Defaulting to the callback is what
# `compose.yaml`'s client happens to register, and the cluster says its own.
: "${AFTER_LOGOUT:=${CALLBACK}}"
: "${CONSENT:=skip}"

# Four addresses and nothing about where they are, as in `docker/itself.sh`. The
# compose network is the default, where the two names have a dot in them because
# a cookie jar will not answer to a single-label host and this walk is mostly
# cookies -- and `--resolve` is what makes those names mean the two containers.
# `scripts/cluster.sh` runs this same script as a Job inside a cluster, where the
# Services are already dotted and nothing has to be invented.
: "${LOGIN:=http://login.test:8091}"
: "${ISSUER:=http://hydra.test:4444}"
: "${ADMIN:=http://hydra:4445}"
: "${ROSTER:=http://roster:8080}"

# `--resolve` is needed for exactly the invented names and nothing else, so the
# names are what decides rather than a flag somebody has to remember to unset.
resolve=""
case "${LOGIN}${ISSUER}" in
*login.test*|*hydra.test*)
	login=$(getent hosts login | awk '{print $1; exit}')
	hydra=$(getent hosts hydra | awk '{print $1; exit}')
	[ -n "${login}" ] && [ -n "${hydra}" ] || { echo "flow: login and hydra are not both up" >&2; exit 1; }
	resolve="--resolve login.test:8091:${login} --resolve hydra.test:4444:${hydra}"
	;;
esac

# The app answers when it has its key and Hydra is up, which `login.sh` waits
# for inside the container -- so a container that is running is not yet an app
# that is serving. Waited for here rather than assumed, because the failure
# otherwise is a refused password and a message about the wrong thing.
i=0
until curl -sS ${PROBE} ${resolve} -o /dev/null "${LOGIN}/" 2>/dev/null; do
	i=$((i + 1))
	[ "${i}" -lt 60 ] || { echo "flow: the login app never answered" >&2; exit 1; }
	sleep 1
done

jar=$(mktemp)
trap 'rm -f "${jar}"' EXIT

# A browser Hydra remembers nothing about.
#
# `remember` is on (`login.sh`), which is what makes the sign-out below
# observable at all -- and it applies to the **consent** too, so once somebody
# has allowed a client Hydra grants it again without asking. That is the right
# behaviour and it would make the `ask` walk see a redirect where it expects a
# screen, so this run starts by forgetting what an earlier one agreed to. A new
# jar is not enough: the memory is Hydra's, keyed on the subject.
forget_consent() {
	if [ "${CONSENT}" = "ask" ] && [ -n "${EXPECT_SUB:-}" ]; then
		curl -sS ${DIAL} -o /dev/null -X DELETE \
			"${ADMIN}/admin/oauth2/auth/sessions/consent?subject=${EXPECT_SUB}&all=true" || true
	fi
}
forget_consent

c() { curl -sS ${DIAL} ${resolve} -c "${jar}" -b "${jar}" "$@"; }
loc() { tr -d '\r' | awk '/^[Ll]ocation:/{print $2}'; }
code() { tr -d '\r' | awk '/^HTTP/{print $2; exit}'; }
# What Hydra was told to redirect to is a name a browser resolves, and this is
# not a browser. Only the host moves; the challenge in the query does not.
fix() { sed "s|http://localhost:8091|${LOGIN}|; s|http://localhost:4444|${ISSUER}|"; }
step() { printf '%-38s %s\n' "$1" "$2"; }
die() { echo "flow: $1" >&2; exit 1; }

# One call to roster, over its own HTTP port, as a caller with a key -- which is
# how anything that is not gRPC reaches it. `connect-protocol-version` because a
# call is what **says so** and is addressed to a service: without it the
# transcoder reads the request as a page's route and answers 404.
rpc() {
	curl -sS ${DIAL} -X POST "${ROSTER}/roster.$1" \
		-H "authorization: Bearer ${INVALIDATE_KEY}" \
		-H 'content-type: application/json' -H 'connect-protocol-version: 1' \
		-d "$2"
}
json() { sed "s/.*\"$1\":\"//; s/\".*//"; }

# And an API the token is for (`audience`), which is what a page asks for once per
# API it calls -- `docs/apps.md`, "People's tokens". The demo client may ask for
# this one (`compose.yaml`).
#
# `offline` as well, which every registration this repository ships allows: a
# refresh token is what a product keeps to go on acting for somebody with no
# browser in front of it, and so what signing out everywhere has to reach.
# `offline` is the issuer's word for it; every registration carries the
# standard's, `offline_access`, beside it, and `docker/terminal.sh` asks by
# that one, so both are walked.
: "${AUDIENCE:=urn:roster:demo:api}"
authorize="${ISSUER}/oauth2/auth?client_id=${OAUTH_CLIENT}&response_type=code&scope=openid+offline+profile+email&redirect_uri=$(printf '%s' "${CALLBACK}" | sed 's|:|%3A|g; s|/|%2F|g')&audience=$(printf '%s' "${AUDIENCE}" | sed 's|:|%3A|g')&state=abcdefghijklmnopqrst"

# begin is a product sending a browser to Hydra, as far as the login app's door.
# It answers the challenge, and leaves the status in `began`.
began=""
begin() {
	l=$(c -o /dev/null -D - "${authorize}" | loc)
	challenge=$(printf '%s' "${l}" | sed 's/.*login_challenge=//')
	[ -n "${challenge}" ] || die "hydra raised no login challenge"

	# The answer once, read twice: a challenge is single-use, so asking again to
	# find out where it went would be asking about one that has been spent.
	head=$(c -o /dev/null -D - "$(printf '%s' "${l}" | fix)" | tr -d '\r')
	began=$(printf '%s' "${head}" | code)
	went=$(printf '%s' "${head}" | awk '/^[Ll]ocation:/{print $2}' | fix)
}

# An authenticator on her account, when this walk is the one about second
# factors. `who` names no tenant on purpose: the key is one, which is what
# `Vouch` reads it from.
if [ "${FACTOR:-}" = "totp" ]; then
	[ -n "${INVALIDATE_KEY:-}" ] || die "a factor needs a key to enrol it with"

	seed=$(rpc CredentialService/Enrol \
		"$(printf '{"holder":{"slug":{"alias":"%s","tenant":{"alias":"%s"}}},"kind":"totp"}' "${SEED_USER}" "${SEED_CUSTOMER}")" \
		| json seed)
	case "${seed}" in "") die "roster enrolled no authenticator";; esac

	# The **previous** window, so the current code stays unspent for the sign-in
	# a moment later: a step that has been spent does not work twice, which is
	# roster's replay rule and would otherwise refuse the right code.
	#
	# base64 because `secret` is a protobuf `bytes` and this is JSON. Sent as
	# the six digits it looks like, it is decoded into something else and
	# compared against the real code, which answers *nobody* -- the same answer
	# a wrong password gets, and about a different thing.
	#
	# And `who` names no tenant, which the key already does. That is the rule
	# `proto/app/vouch.proto` states and this is a caller relying on it.
	out=$(rpc VouchService/Verify \
		"$(printf '{"who":{"alias":"%s"},"kind":"totp","secret":"%s"}' \
			"${SEED_USER}" "$(printf '%s' "$(oathtool --totp -b -N '-30 seconds' "${seed}")" | base64)")")
	printf '%s' "${out}" | grep -q '"satisfied":\["totp"\]' || die "the factor did not confirm: ${out}"
	step "${SEED_USER} enrols an authenticator" "confirmed"
fi

begin
[ "${began}" = "200" ] || die "the sign-in page answered ${began}"
step "the product sends a browser to hydra" "a form, ${began}"

# sign_in is the whole walk from the form to a token, and it is a function
# because it is run twice: the sign-out at the bottom **consumes** the session
# everything above depends on, so what comes after it needs a new one.
#
# It sets `cookie`, `id` and `sub`, which is what a shell function does instead
# of answering.
sign_in() {
	# `remember` covers the **consent** as well as the login, so the second and
	# third of these would be granted without drawing anything -- and this
	# asserts a screen when `CONSENT=ask`. Forgotten here rather than by each
	# caller, because a caller that has to remember is a caller that will not.
	forget_consent

	# The jar carries the app's cookie from here, as a browser's does, and
	# `cookie` is only what this says about it. It went by hand as well, and
	# the jar sent it too -- `login.test` has a dot in it, so the jar keeps it,
	# and the browser the app forgets, below, is the jar edited for that
	# reason. Two cookies of the session's name are none to `authsession`
	# (payday#117: which of two a browser meant is not a thing to guess), so
	# every call after the password was nobody's, and the half-signed-in 401
	# below was answered for the pair rather than for being half way.
	head=$(c -o /dev/null -D - -X POST "${LOGIN}/session?login_challenge=${challenge}" \
		-H 'content-type: application/json' \
		-d "$(printf '{"alias":"%s","password":"%s"}' "${SEED_USER}" "${SEED_PASSWORD}")" | tr -d '\r')
	cookie=$(printf '%s' "${head}" | awk '/^[Ss]et-[Cc]ookie:/{print $2}' | sed 's/;$//')
	[ -n "${cookie}" ] || die "the password was not accepted"

	if [ "${FACTOR:-}" = "totp" ]; then
		# 200 and not 204: a third answer, and the whole point of it is that the
		# flow is **not** finished. What the page draws the second form from is in
		# the body; what this checks is that Hydra is told nobody yet.
		got=$(printf '%s' "${head}" | code)
		[ "${got}" = "200" ] || die "a password alone finished a sign-in with a factor on it (${got})"
		step "${SEED_USER} types the password" "${got}, one more to prove"

		got=$(c -o /dev/null -w '%{http_code}' -X POST "${LOGIN}/accept?login_challenge=${challenge}")
		[ "${got}" = "401" ] || die "a half-signed-in browser was accepted (${got})"
		step "and hydra is told nobody yet" "${got}"

		head=$(c -o /dev/null -D - -X POST "${LOGIN}/session/continue?login_challenge=${challenge}" \
			-H 'content-type: application/json' \
			-d "$(printf '{"kind":"totp","secret":"%s"}' "$(oathtool --totp -b "${seed}")")" | tr -d '\r')
		got=$(printf '%s' "${head}" | code)
		[ "${got}" = "204" ] || die "the code from her authenticator was refused (${got})"

		# A finished sign-in is a new session: the half one carried a continuation
		# and an empty grant, and this one carries the delegation.
		cookie=$(printf '%s' "${head}" | awk '/^[Ss]et-[Cc]ookie:/{print $2}' | sed 's/;$//')
		[ -n "${cookie}" ] || die "finishing the second form set no session"
		step "and the code from her authenticator" "${got}, ${cookie%%=*}"
	else
		step "${SEED_USER} types the password" "204, ${cookie%%=*}"
	fi

	to=$(c -X POST "${LOGIN}/accept?login_challenge=${challenge}" \
		| sed 's/.*"redirect_to":"//; s/".*//; s|\\u0026|\&|g' | fix)
	case "${to}" in http*) ;; *) die "nothing was accepted: ${to}";; esac
	step "hydra is told the subject" "$(printf '%s' "${to}" | cut -c1-40)…"

	l=$(c -o /dev/null -D - "${to}" | loc | fix)
	step "hydra -> consent" "$(printf '%s' "${l}" | cut -c1-40)…"

	# The consent hop, and the two shapes it has. `skip` is a redirect and nothing
	# drawn; `ask` is a page that grants nothing until it is answered -- which is
	# the half a unit test cannot check against a real Hydra's challenge.
	if [ "${CONSENT}" = "ask" ]; then
		consent=$(printf '%s' "${l}" | sed 's/.*consent_challenge=//')

		# 200 and not a redirect: a screen was drawn. **What** it says is `/flow`,
		# because the page is one document for both screens and asks the app which
		# it is -- so grepping the HTML would be grepping a bundle.
		got=$(c -o /dev/null -w '%{http_code}' "${l}")
		[ "${got}" = "200" ] || die "consent=ask answered ${got} where a screen was asked for"
		asking=$(c "${LOGIN}/flow?consent_challenge=${consent}")
		printf '%s' "${asking}" | grep -q "${OAUTH_CLIENT}" || die "the screen has nothing to say which app is asking: ${asking}"
		step "consent, drawn and not yet granted" "a screen"

		# Told where to go, as `/accept` tells it, and not redirected: the
		# screen is a page that asks with `fetch`, and where this leads is the
		# issuer, another origin, which a `fetch` cannot be redirected to. It
		# was a 303, which this walk followed and a browser could not.
		l=$(c -X POST "${LOGIN}/consent" \
			-d "consent_challenge=${consent}" -d "allow=1" \
			| sed 's/.*"redirect_to":"//; s/".*//; s|\\u0026|\&|g' | fix)
		case "${l}" in http*) ;; *) die "the consent's answer named nowhere to go: ${l}";; esac
		step "somebody says allow" "$(printf '%s' "${l}" | cut -c1-40)…"
	else
		l=$(c -o /dev/null -D - "${l}" | loc | fix)
		step "consent -> hydra" "$(printf '%s' "${l}" | cut -c1-40)…"
	fi

	l=$(c -o /dev/null -D - "${l}" | loc)

	# The walk that asks for an API this client is not registered for, which
	# Hydra lets through when the audiences are URNs -- it compares them as URLs,
	# and a URN is a scheme and nothing else. The Login App refuses it at
	# `GET /consent`, by name, before it decides whether a screen is drawn --
	# so under `ask` too this is the redirect and no screen (`login/login.go`,
	# `consent` and `stray`).
	if [ -n "${EXPECT_REFUSED:-}" ]; then
		case "${l}" in
		*error=invalid_target*)
			step "an audience it is not registered for" "refused, invalid_target"
			echo "flow: ok"
			exit 0
			;;
		esac
		die "a token was granted for ${AUDIENCE}, which ${OAUTH_CLIENT} is not registered for: ${l}"
	fi
	step "the code, at the product's callback" "$(printf '%s' "${l}" | cut -c1-40)…"

	grant=$(printf '%s' "${l}" | sed 's/.*[?&]code=//; s/&.*//')
	[ -n "${grant}" ] || die "no authorization code came back: ${l}"

	# The secret in the **header**, which is what `token_endpoint_auth_method`
# says these clients take -- and what every Go relying party sends first.
# `compose.yaml` has the paragraph about why that method is written down
# rather than left to a probe.
token=$(c -X POST "${ISSUER}/oauth2/token" \
		-d grant_type=authorization_code -d "code=${grant}" \
		-d "redirect_uri=${CALLBACK}" -u "${OAUTH_CLIENT}:${CLIENT_SECRET}")
	id=$(printf '%s' "${token}" | sed 's/.*"id_token":"//; s/".*//')
	[ -n "${id}" ] || die "no id_token: ${token}"
	refresh=$(printf '%s' "${token}" | sed -n 's/.*"refresh_token":"\([^"]*\)".*/\1/p')
	[ -n "${refresh}" ] || die "no refresh_token, and the client asked for offline: ${token}"

}

# spend spends the refresh token the walk holds, and leaves Hydra's answer in
# `refreshed` and the token it rotated to in `refresh`.
spend() {
	refreshed=$(c -X POST "${ISSUER}/oauth2/token" \
		-d grant_type=refresh_token -d "refresh_token=${refresh}" \
		-u "${OAUTH_CLIENT}:${CLIENT_SECRET}")
	refresh=$(printf '%s' "${refreshed}" | sed -n 's/.*"refresh_token":"\([^"]*\)".*/\1/p')
}

sign_in
# The payload, base64url with the padding put back.
payload() { cut -d. -f2 | tr '_-' '/+' | awk '{ n = length($0) % 4; if (n) $0 = $0 substr("===", 1, 4 - n); print }' | base64 -d; }
claims=$(printf '%s' "${id}" | payload)
sub=$(printf '%s' "${claims}" | sed 's/.*"sub":"//; s/".*//')
step "the id_token's sub" "${sub}"

# The whole point, and the sentence `docs/position.md` makes: the identifier
# every product now trusts is a row in roster.
[ -n "${sub}" ] || die "the id_token carries no subject"
if [ -n "${EXPECT_SUB:-}" ] && [ "${sub}" != "${EXPECT_SUB}" ]; then
	die "the id_token names ${sub}, and ${SEED_USER} is ${EXPECT_SUB}"
fi

printf '%s' "${claims}" | grep -q '"preferred_username":"'"${SEED_USER}"'"' \
	|| die "the id_token carries no preferred_username for ${SEED_USER}: ${claims}"

# And what was proved at this request, which Hydra writes from what the login
# was accepted with (`login/amr.go`, #757): the password, and the code after it
# where this is the walk with a second factor, in the order roster said them.
proved='"amr":["password"]'
if [ "${FACTOR:-}" = "totp" ]; then
	proved='"amr":["password","totp"]'
fi
printf '%s' "${claims}" | grep -qF "${proved}" \
	|| die "the id_token does not say ${proved}: ${claims}"
step "  and what it proved" "${proved#*:}"

# And what must never be in one: roster's answer about roster, which a product
# holding a copy of would hold a stale one. `login/claims.go` says why.
printf '%s' "${claims}" | grep -q '"methods"' \
	&& die "the id_token carries roster's method list"

# The token for the API, which is the one an API takes. A JWT, so the API checks
# it with the issuer's keys and asks nobody; `aud` the API it was asked for, so
# it is refused anywhere else; and the same subject. The ID token is the page's
# (aud = its client), which is why an API refuses one.
at=$(printf '%s' "${token}" | sed 's/.*"access_token":"//; s/".*//')
[ "$(printf '%s' "${at}" | tr -cd '.' | wc -c)" = "2" ] || die "the access token is not a JWT: ${at}"
atc=$(printf '%s' "${at}" | payload)
printf '%s' "${atc}" | grep -q "\"${AUDIENCE}\"" || die "the access token is not for ${AUDIENCE}: ${atc}"
printf '%s' "${atc}" | grep -q '"sub":"'"${sub}"'"' || die "the access token names somebody else: ${atc}"
# And says which client it was issued to (RFC 9068), which an ID token does not:
# an API that takes access tokens tells the two apart by it.
printf '%s' "${atc}" | grep -q '"client_id":"'"${OAUTH_CLIENT}"'"' || die "the access token names no client_id: ${atc}"
printf '%s' "${claims}" | grep -q "\"${AUDIENCE}\"" && die "the id_token is for the API too: ${claims}"
kid=$(printf '%s' "${at}" | cut -d. -f1 | tr '_-' '/+' | awk '{ n = length($0) % 4; if (n) $0 = $0 substr("===", 1, 4 - n); print }' | base64 -d | sed 's/.*"kid":"//; s/".*//')
c "${ISSUER}/.well-known/jwks.json" | grep -q "\"${kid}\"" || die "the key the access token is signed with is not in the issuer's JWKS: ${kid}"
step "the access token" "a JWT for ${AUDIENCE}, signed by a published key"

# What roster's sign-out is worth, which needs Hydra to be remembering something
# in the first place -- `login.sh` sets `remember`, and this is why.
if [ -z "${INVALIDATE_KEY:-}" ]; then
	echo "flow: ok"
	exit 0
fi

begin
[ "${began}" = "303" ] || die "hydra asked for the form again for a browser it remembers (${began})"
step "a second flow skips the form" "${began}, remembered"

# And **what is in the token it hands back**, which nothing here looked at until
# a deployment reported that a page could read nothing about the person it had
# just signed in. The claims are read as the person, with the delegation the
# app's own session holds -- and that session was closed at the end of every
# flow, so this one, and every flow after the first, carried `sub` and nothing
# else. With `remember` set, that is most of the tokens a deployment issues.
#
# The step above was here the whole time and passed: it asserted that the form
# was skipped, which is a fact about Hydra, and stopped before the fact about
# this app.
l="${went}"
for _ in 1 2 3 4 5; do
	case "${l}" in "${CALLBACK}"*) break ;; esac
	l=$(c -o /dev/null -D - "${l}" | loc | fix)
done
case "${l}" in
"${CALLBACK}"*) ;;
*) die "the remembered flow did not reach the callback: ${l}" ;;
esac

grant=$(printf '%s' "${l}" | sed 's/.*[?&]code=//; s/&.*//')
[ -n "${grant}" ] || die "the remembered flow handed back no code: ${l}"
again=$(c -X POST "${ISSUER}/oauth2/token" \
	-d grant_type=authorization_code -d "code=${grant}" \
	-d "redirect_uri=${CALLBACK}" -u "${OAUTH_CLIENT}:${CLIENT_SECRET}" \
	| sed 's/.*"id_token":"//; s/".*//' | payload)
printf '%s' "${again}" | grep -q '"preferred_username":"'"${SEED_USER}"'"' \
	|| die "a token from a remembered browser carries no claims: ${again}"
step "  and it carries the claims too" "preferred_username"

# And nothing proved: nobody was asked anything at this request, so the login
# was accepted with no `amr`, and Hydra v26.2.0 writes none -- not an empty one,
# and not the first flow's.
printf '%s' "${again}" | grep -q '"amr"' \
	&& die "a flow Hydra skipped says something was proved: ${again}"
step "  and says nothing was proved" "no amr"

# Asked to prove who she is again, by a client that sends `prompt=login`: the
# same browser, signed in at the Login App with the password and the code a
# moment ago, is asked the code by itself (`login/amr.go`, #757). `/flow` says
# `again`, a code at `/again` tells Hydra her, and the ID token that comes back
# says `["totp"]` and a later `auth_time` than the first one's.
if [ "${FACTOR:-}" = "totp" ]; then
	# A second apart at least, so that a later `auth_time` is one: Hydra
	# stamps it in seconds.
	sleep 1

	plain="${authorize}"
	authorize="${plain}&prompt=login"
	begin
	authorize="${plain}"
	[ "${began}" = "200" ] || die "a client that asked her to prove it again was not drawn the page (${began})"

	asked=$(c "${LOGIN}/flow?login_challenge=${challenge}")
	printf '%s' "${asked}" | grep -q '"again":{' || die "/flow did not say she is asked her code by itself: ${asked}"
	printf '%s' "${asked}" | grep -q '"alias":"'"${SEED_USER}"'"' || die "/flow's again is not about ${SEED_USER}: ${asked}"
	app=$(printf '%s' "${asked}" | sed -n 's/.*"factors":\[{"kind":"totp","name":"\([^"]*\)"}.*/\1/p')
	step "asked again, /flow says" "again, ${SEED_USER}"

	# The step after the one the sign-in spent, which roster takes inside its
	# window: a step that has been spent does not work twice.
	to=$(c -X POST "${LOGIN}/again?login_challenge=${challenge}" \
		-H 'content-type: application/json' \
		-d "$(printf '{"kind":"totp","name":"%s","secret":"%s"}' "${app}" "$(oathtool --totp -b -N '+30 seconds' "${seed}")")" \
		| sed 's/.*"redirect_to":"//; s/".*//; s|\\u0026|\&|g' | fix)
	case "${to}" in http*) ;; *) die "a code by itself was not taken: ${to}";; esac
	step "  a code by itself" "taken"

	l="${to}"
	for _ in 1 2 3 4 5; do
		case "${l}" in "${CALLBACK}"*) break ;; esac
		l=$(c -o /dev/null -D - "${l}" | loc | fix)
	done
	case "${l}" in
	"${CALLBACK}"*) ;;
	*) die "asking again did not reach the callback: ${l}" ;;
	esac
	grant=$(printf '%s' "${l}" | sed 's/.*[?&]code=//; s/&.*//')
	[ -n "${grant}" ] || die "asking again handed back no code: ${l}"
	proved_again=$(c -X POST "${ISSUER}/oauth2/token" \
		-d grant_type=authorization_code -d "code=${grant}" \
		-d "redirect_uri=${CALLBACK}" -u "${OAUTH_CLIENT}:${CLIENT_SECRET}" \
		| sed 's/.*"id_token":"//; s/".*//' | payload)
	printf '%s' "${proved_again}" | grep -qF '"amr":["totp"]' \
		|| die "the id_token of a code by itself does not say [\"totp\"]: ${proved_again}"
	printf '%s' "${proved_again}" | grep -q '"sub":"'"${sub}"'"' \
		|| die "the id_token of a code by itself names somebody else: ${proved_again}"
	first_at=$(printf '%s' "${claims}" | sed -n 's/.*"auth_time":\([0-9]*\).*/\1/p')
	again_at=$(printf '%s' "${proved_again}" | sed -n 's/.*"auth_time":\([0-9]*\).*/\1/p')
	[ -n "${first_at}" ] && [ -n "${again_at}" ] && [ "${again_at}" -gt "${first_at}" ] \
		|| die "the auth_time of a code by itself (${again_at}) is not later than the sign-in's (${first_at})"
	step "  and what it proved" '["totp"], a later auth_time'
fi

# And a browser Hydra remembers that **this app** does not: its own cookie gone,
# which is what a restart under a seal key made at start does to every browser
# at once, and what a cleared cookie does to one. Hydra still skips the form, and
# the app used to wave the browser through and hand back `sub` alone for as long
# as Hydra remembered (#121). It draws the form now, and the sign-in after it is
# a skipped login accepted for the same person -- which only a real Hydra can say
# it takes.
#
# Not on the second-factor walk, for the replay rule the sign-out below states.
if [ "${FACTOR:-}" != "totp" ]; then
	host=$(printf '%s' "${LOGIN}" | sed 's|^[a-z]*://||; s|[:/].*||')
	awk -F '\t' -v h="${host}" '$1 != h && $1 != "#HttpOnly_" h' "${jar}" >"${jar}.kept"
	mv "${jar}.kept" "${jar}"

	begin
	[ "${began}" = "200" ] || die "a browser the login app had forgotten was waved through (${began})"
	step "a browser the app forgot is asked" "${began}, the form again"

	sign_in
	again=$(printf '%s' "${id}" | payload)
	printf '%s' "${again}" | grep -q '"preferred_username":"'"${SEED_USER}"'"' \
		|| die "signing in again handed back a token with no claims: ${again}"
	step "  and signing in again carries them" "preferred_username"
fi

# A refresh token that works, spent once before anybody signs out -- so that the
# refusal below is about the sign-out and not about a token that never would
# have. Hydra rotates it, and the one kept is the one it handed back.
spend
[ -n "${refresh}" ] || die "a refresh token did not refresh before anybody signed out: ${refreshed}"
step "a refresh token refreshes" "ok"

# What Hydra itself holds for her, asked of Hydra's admin API and of nothing
# else: the two things the Login App tells it to forget.
#
# granted is what she has granted its clients, as Hydra lists it -- `[]` is
# nothing. remembered is whether Hydra would skip the form for this browser: a
# challenge raised and read back over the admin API, and never answered, so the
# Login App is not asked.
granted() {
	curl -sS ${DIAL} "${ADMIN}/admin/oauth2/auth/sessions/consent?subject=${sub}" | tr -d ' \t\r\n'
}
remembered() {
	raised=$(c -o /dev/null -D - "${authorize}" | loc | sed 's/.*login_challenge=//')
	[ -n "${raised}" ] || die "hydra raised no login challenge"
	curl -sS ${DIAL} "${ADMIN}/admin/oauth2/auth/requests/login?login_challenge=${raised}" \
		| tr -d ' \t\r\n' | grep -q '"skip":true'
}

# Both are so before anybody signs out, or the wait below waits for nothing: a
# list that never named her is one that says she is forgotten from the start.
case "$(granted)" in
*"\"${sub}\""*) ;;
*) die "hydra lists no grant of hers before anybody signed out: $(granted)" ;;
esac
remembered || die "hydra does not remember her browser before anybody signed out"

rpc HolderService/Invalidate \
	"$(printf '{"ref":{"slug":{"alias":"%s","tenant":{"alias":"%s"}}}}' "${SEED_USER}" "${SEED_CUSTOMER}")" \
	| grep -q 'dateInvalidated' || die "roster refused the sign-out"
step "roster signs ${SEED_USER} out everywhere" "ok"

# And the Login App carries it across. `SyncService` is a stream, so this is the
# one place a moment has to pass -- and what it waits for is Hydra's own state,
# asked of Hydra.
#
# It asked the Login App for the form, and the form is that app's own answer
# as well: it asks roster about a browser Hydra remembers, and draws the form
# when roster no longer reads the person, whatever Hydra has been told. So the
# wait was over before Hydra had heard anything: the refresh below could be
# spent against grants not yet revoked, and the sign-in further down made
# before a forgetting that then takes it, since Hydra forgets by subject.
i=0
until [ "$(granted)" = "[]" ] && ! remembered; do
	i=$((i + 1))
	[ "${i}" -lt 30 ] || die "hydra still holds her grants or remembers her browser; the sign-out did not reach it"
	sleep 1
done
step "and hydra has forgotten her" "no grant, no browser"

begin
[ "${began}" = "200" ] || die "the form was not asked for after signing out everywhere (${began})"
step "  so the next flow asks for the form" "${began}"

# And a product holding a refresh token is refused another one. The grant hangs
# off the consent and not the browser, so forgetting the browser alone left it
# refreshing for somebody signed out everywhere (`login/hydra.go`,
# `revokeSessions`). Hydra said above that it holds none.
spend
case "${refreshed}" in
*invalid_grant*) step "  and a refresh token is refused" "invalid_grant" ;;
*) die "a refresh token outlived signing out everywhere: ${refreshed}" ;;
esac

# The other sign-out: the **person's**, through the issuer's own endpoint.
#
# This is where the gap was. A product ends its own session and stops, the next
# page starts a flow, Hydra still remembers the browser and answers it without a
# form, and somebody who clicked *sign out* is looking at their name again --
# which is what two HAR files from a real deployment showed. The Login App
# serves `/logout` for it now, and this is the walk that would have caught the
# thing that got past every other gate: **the fake Hydra in `login/`'s own tests
# does not refuse a `post_logout_redirect_uri` that comes with no
# `id_token_hint`, and the real one does.**
#
# Not on the second-factor walk, and the reason is roster's replay rule working:
# a TOTP step that has been spent does not work twice, so a second sign-in
# inside the same thirty seconds is refused with a 401. Waiting out the window
# would put half a minute into every run to assert a third time what the two
# walks above already do -- and signing out has nothing to do with how somebody
# signed in.
if [ "${FACTOR:-}" = "totp" ]; then
	echo "flow: ok"
	exit 0
fi

# A session to sign out **of**: the half above ended the one the walk started
# with, and Hydra forgetting a browser is the thing this is about. Hydra was
# waited for there, so nothing it was told then is still on its way to this
# sign-in.
begin
[ "${began}" = "200" ] || die "the form was not asked for before the sign-out walk (${began})"
sign_in

step "the person signs out at the issuer" "…"

# Hydra's rule, tried the wrong way round first on purpose: a redirect back
# without a hint is refused, and it says so.
end_session="${ISSUER}/oauth2/sessions/logout"
back_to=$(printf '%s' "${AFTER_LOGOUT}" | sed 's|:|%3A|g; s|/|%2F|g')

no_hint=$(c -o /dev/null -D - "${end_session}?client_id=${OAUTH_CLIENT}&post_logout_redirect_uri=${back_to}" | loc)
case "${no_hint}" in
*error*id_token_hint*) step "  a redirect with no hint" "refused, as it should be" ;;
*) die "hydra allowed a post_logout_redirect_uri with no id_token_hint: ${no_hint}" ;;
esac

# And with one. Hydra sends the browser to the Login App's `/logout`, which
# accepts without drawing anything, and then back to where the request said.
to=$(c -o /dev/null -D - "${end_session}?client_id=${OAUTH_CLIENT}&id_token_hint=${id}&post_logout_redirect_uri=${back_to}" | loc)
case "${to}" in
*"/logout?logout_challenge="*) ;;
*) die "hydra did not ask the login app about the logout: ${to}" ;;
esac
# Two hops back, not one: the app answers with Hydra's own URL carrying a
# `logout_verifier`, and **that** is what ends the session and redirects. The
# same shape a login and a consent have -- the app says yes to the issuer and
# the issuer decides what the browser does next.
back=$(c -o /dev/null -D - "$(printf '%s' "${to}" | fix)" | loc | fix)
case "${back}" in
*logout_verifier=*) step "  the login app said yes" "hydra verifies it" ;;
*) die "the login app did not send the browser back to hydra: ${back}" ;;
esac

back=$(c -o /dev/null -D - "${back}" | loc)
case "${back}" in
"${AFTER_LOGOUT}"*) step "  and hydra sends it on" "back to the product" ;;
*) die "hydra did not send the browser back to the product: ${back}" ;;
esac

# The whole of what it was for: the next flow asks for the form again, because
# the issuer has forgotten this browser.
begin
[ "${began}" = "200" ] || die "hydra still remembers her after a logout (${began})"
step "  and the form is asked for again" "${began}"

# And the other shape, which is the one the fake was agreeable about and a
# cluster was not: a relying party that sends the browser to the end session
# endpoint **without** the token. Hydra raises the challenge anyway and marks it
# not rp-initiated -- and this app answered `no` to it for a day, which is every
# sign-out from a product that does not keep its `id_token` around.
sign_in
step "a sign-out with no hint" "…"

to=$(c -o /dev/null -D - "${end_session}" | loc)
case "${to}" in
*"/logout?logout_challenge="*) ;;
*) die "hydra did not ask the login app about a hintless logout: ${to}" ;;
esac
# Its own name: `begin` writes `challenge`, and a walk that kept the logout's
# there would post a login challenge to `/logout` and read the 502 as the app.
leaving=$(printf '%s' "${to}" | sed 's/.*logout_challenge=//')

# Drawn, and nothing done until it is answered. 200 and not a redirect is the
# whole assertion: a redirect here is either the refusal this used to be or a
# session ended without anybody being asked.
got=$(c -o /dev/null -w '%{http_code}' "$(printf '%s' "${to}" | fix)")
[ "${got}" = "200" ] || die "a sign-out with no hint answered ${got} where a screen was asked for"
c "${LOGIN}/flow?logout_challenge=${leaving}" | grep -q '"logout":true' \
	|| die "the page was not told which screen this is"
step "  a screen, not a refusal" "${got}"

# Still signed in until somebody says so. The screen being drawn is half of
# what this walk is about; the other half is that drawing it did nothing.
begin
[ "${began}" = "303" ] || die "a drawn confirmation ended the session anyway (${began})"
step "  and nothing ended yet" "${began}, still remembered"

# The answer. It is a fetch and not a form post -- the screen is a page, so what
# comes back is where to send the browser rather than a redirect -- and the hop
# after it is Hydra's own, the same `logout_verifier` the hinted walk follows.
said=$(c -X POST "${LOGIN}/logout" -d "logout_challenge=${leaving}" -d "allow=1")
case "${said}" in
*'"signed_out":true'*) ;;
*) die "the confirmation was not accepted: ${said}" ;;
esac
step "  somebody says sign out" "accepted"

back=$(printf '%s' "${said}" | sed 's/.*"to":"//; s/".*//; s|\\u0026|\&|g' | fix)
back=$(c -o /dev/null -D - "${back}" | loc | fix)

# **Where it lands**, and this line was a `step` printing a URL nobody read.
# What it printed was Hydra's own fallback page -- the true end of a successful
# sign-out, addressed to an administrator: *the Default Post Logout URL is not
# set which is why you are seeing this fallback page*. A person who clicked sign
# out read that and reported the sign-out as broken, and this walk had been
# green on it.
#
# There is no `post_logout_redirect_uri` on this flow and there cannot be: Hydra
# refuses one without a hint. So the last page is the deployment's to name,
# which is `urls.post_logout_redirect` -- `URLS_POST_LOGOUT_REDIRECT` in
# `compose.yaml`, and this refuses to pass without it.
case "${back}" in
*/signed-out*) ;;
*fallback*) die "a finished sign-out ends on hydra's fallback page: ${back}" ;;
*) die "a finished sign-out did not end anywhere this deployment named: ${back}" ;;
esac
got=$(c -o /dev/null -w '%{http_code}' "${back}")
[ "${got}" = "200" ] || die "the page a sign-out ends on answered ${got}"
step "  and lands on a page for a person" "${got}"

begin
[ "${began}" = "200" ] || die "hydra still remembers her after a confirmed logout (${began})"
step "  and the form is asked for again" "${began}"

# The compose walk with explicit consent can also manage the client's grant
# through Roster. Start a new grant after the logout scenarios so their
# assertions remain independent. Keep issuer responses out of the test log.
if [ "${CHECK_GRANTS:-}" = 1 ]; then
	sign_in
	holder=$(printf '{"slug":{"alias":"%s","tenant":{"alias":"%s"}}}' "${SEED_USER}" "${SEED_CUSTOMER}")
	connected_apps() {
		apps=$(rpc HolderService/ConnectedApps "{\"ref\":${holder}}" | tr -d ' \t\r\n')
		case "${apps}" in *'"enabled":true'*) ;; *) die "connected apps unavailable" ;; esac
	}
	connected_apps
	case "${apps}" in
	*"\"clientId\":\"${OAUTH_CLIENT}\""*) ;;
	*) die "the client with explicit consent is missing from connected apps" ;;
	esac
	case "${apps}" in *'"offline"'*) ;; *) die "connected apps omitted the granted offline scope" ;; esac
	step "connected apps" "client and granted scope"

	spend
	[ -n "${refresh}" ] || die "the grant did not refresh before revocation"
	rpc HolderService/RevokeGrant \
		"$(printf '{"ref":%s,"issuer":"%s","clientId":"%s"}' "${holder}" "${ISSUER}" "${OAUTH_CLIENT}")" >/dev/null
	connected_apps
	case "${apps}" in *"\"clientId\":\"${OAUTH_CLIENT}\""*) die "the revoked client is still listed" ;; esac
	spend
	case "${refreshed}" in *invalid_grant*) ;; *) die "the issuer did not reject refresh after revocation" ;; esac
	remembered || die "revoking a client also ended the browser login"
	step "revoke one connected app" "refresh refused, browser remembered"
fi

echo "flow: ok"
