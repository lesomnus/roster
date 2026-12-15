#!/usr/bin/env bash
# The reference deployment, in a real cluster.
#
# `scripts/hydra.sh` stands `compose.yaml` up, which is an **imitation** of a
# deployment: Hydra runs with `--dev`, nothing terminates TLS, and the clients
# are registered by a line in the compose file rather than by the thing a
# deployment runs. Every defect a person found in a browser the week this was
# written lived in that gap.
#
# So this runs `deploy/` -- the manifests, in k3d, with the image built from
# this checkout. What it proves is that they are coherent and that
# `roster login doctor` passes against what they produce, which is the contract
# a deployment inherits.
#
#     ./scripts/cluster.sh            # up, check, down
#     ./scripts/cluster.sh --hold     # leave it up to look at
#     ./scripts/cluster.sh --state    # what one that is up, or stuck, is doing
#
# It builds the two images it needs, unless it is handed them:
#
#     ROSTER_APP_IMAGE=... ROSTER_DEV_IMAGE=... ./scripts/cluster.sh
#
# which is CI, where one job compiles and every job after it copies
# (`docker-bake.hcl`, `DIST`). What is handed in has to be this checkout's; the
# script has no way to tell.
#
# Not in `scripts/test.sh`: it needs an engine and a few minutes, like
# `hydra.sh` and `e2e.sh`.
#
# # Why everything runs in a container
#
# The engine may be somewhere else (`CLAUDE.md` says it is, here), so the
# cluster's published ports are not reachable from this checkout. Everything
# that talks to the API server is therefore a container on the cluster's own
# network, and the kubeconfig is rewritten to the in-network address. It is the
# same constraint `docker/flow.sh` already works under.
#
# # And then the flow, and the one class a fresh cluster cannot see
#
# `docker/itself.sh` runs as a Job **inside** the cluster -- the same script
# `scripts/hydra.sh` runs against compose, told three addresses -- so a product
# goes round the loop over the real manifests against a Hydra with no `--dev`.
#
# After which the registration is **changed under the running pods** and the
# whole thing is asked again. That is the shape of the outage every other gate
# here is blind to (#12), and the last phase is what says it cannot happen
# quietly.
#
# # And then again, behind something that ends TLS
#
# Which is the shape a deployment has: an ingress with the certificate, the
# issuer told so with `serve.public.tls.allow_termination_from`, and every app
# behind it seeing plain http while its public origin is https. That is written
# as a kustomize **overlay** on `deploy/` -- both because it is what a
# deployment writes and because nothing had ever written one, so *the base is
# overlay-able* was a claim and not a fact.
#
# # And all four walks, not one
#
# `docker/itself.sh` is our own app, `docker/flow.sh` is the protocol with curl,
# `docker/terminal.sh` is a terminal's public client as the base ships it, and
# `docker/behind.sh` is `oauth2-proxy` in front of a page -- a **standard
# third party**, which does its own discovery and fetches the key set itself over
# TLS it has to be taught to trust. All four are the scripts `scripts/hydra.sh`
# runs against compose, told where things are.
#
# # What this script is red for, when it is not the code
#
# #39: four red runs in one afternoon and three of them were this rig. Two were
# a Service name inside the cluster that had been resolving moments earlier and
# spent five of the job's eleven minutes on it; one was containerd not listening
# when the images were copied in. What each of those cost was not the failure --
# it was that a gate which is red for its own reasons teaches people to rerun
# without reading, which is the state where a real failure gets rerun too.
#
# Three answers, and they are in three places rather than here. `docker/dial.sh`
# bounds and retries every call the walks make, so a name that never resolves
# fails in twenty seconds rather than five minutes and one that was briefly
# unresolvable is a pass. `standing` below waits for the socket the import
# actually needs. And `resolver` leaves CoreDNS's restart count in the log of
# any run that goes out red, because the one thing #39 could not do was check
# its own guess.
#
# # And nothing waits without a bound
#
# Four runs in four days never came back (`02c3f89`, `728b498`, #243's first
# and `a266ad3`). Each sat in this script until the job's thirty minutes were
# up, and GitHub kept **no log** of any of them -- not this step's, and not the
# checkout's before it. Every run that passed in the same weeks took between four
# and five minutes, so it is all or nothing: the shape of a wait with no end, at
# a point nobody can name, because the one thing that could have named it was
# the log.
#
# So nothing here waits on the engine, k3d or the cluster without a bound.
# `bounded` gives a call its own limit and never more than the run has left of
# `CLUSTER_BUDGET` -- fifteen minutes, about three passing runs -- and a call it
# stops says which call it was, in CI as an annotation too, which is kept apart
# from the log. Then `state` says what the machine, the engine, the node and the
# cluster were doing, before anything is torn down. And because the way this
# failed was by never finishing, CI gives the step twenty minutes and runs
# `--state` itself after it, for a run that never got to say anything.
#
# The way out is bounded too, every call of it: a run whose node could not
# make a sandbox for any pod said so six minutes in and was then held for
# eleven by the one call there without a bound. Where that is what happened --
# the kubelet's *failed to reserve sandbox name* in the node's log, and no
# container of the namespace ever -- `runner` says in the last line, and as an
# annotation, that it was the runner and not roster, and the script ends
# within two minutes. Left, and only supposed to help: starting k3s without its
# network policy controller, one of the writers of the tables the kernel was
# blocked on.
set -o errexit
set -o nounset
set -o pipefail

__dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
__root="$(cd "${__dir}/.." && pwd)"
cd "${__root}"

: "${CLUSTER:=roster-e2e}"
: "${NS:=roster}"
: "${KUBECTL_IMAGE:=alpine/k8s:1.37.3}"
: "${ROSTER_APP_IMAGE:=}"
: "${ROSTER_DEV_IMAGE:=}"
# How long a run may take, in seconds, building the images aside.
: "${CLUSTER_BUDGET:=900}"

hold=""
look=""
for v in "$@"; do
	case "${v}" in
	--hold) hold=1 ;;
	--state) look=1 ;;
	esac
done

for bin in k3d docker timeout; do
	command -v "${bin}" >/dev/null || { echo "cluster: ${bin} is not here" >&2; exit 1; }
done

node="k3d-${CLUSTER}-server-0"
started="$(date +%s)"
deadline=$((started + CLUSTER_BUDGET))

# bounded is a call given at most `$1` seconds, and never more than the run has
# left: so no wait here lasts for ever, and no number of them adds up to more
# than `CLUSTER_BUDGET` either.
#
# `--foreground` keeps the call in this script's process group, so a ^C at a
# desk still reaches it. The signal goes to the call and not to what it started,
# which for a container is the engine's business -- `kube` says what that takes.
bounded() {
	local secs="$1" left out=0
	shift

	left=$((deadline - $(date +%s)))
	if [ "${left}" -le 0 ]; then
		stopped "the run's ${CLUSTER_BUDGET}s are up, so this was never started" "$@"
		return 124
	fi
	[ "${secs}" -le "${left}" ] || secs="${left}"

	timeout --foreground -k 10 "${secs}" "$@" || out=$?
	case "${out}" in
	124 | 137) stopped "still waiting after ${secs}s, so it was stopped" "$@" ;;
	esac

	return "${out}"
}

# stopped is a bound reached, said: on stderr, and in CI as an annotation as
# well, which GitHub keeps with the check rather than in the log -- and a log is
# what the runs above did not leave.
stopped() {
	local why="$1" what
	shift
	what="$*"

	echo "cluster: ${why}: ${what}" >&2
	if [ -n "${GITHUB_ACTIONS:-}" ]; then
		what="${what//%/%25}"
		echo "::error title=cluster::${why}: ${what//$'\n'/%0A}" >&2
	fi
}

# by is when a wait of `$1` seconds from now gives up: then, or when the run
# does, whichever is first. For the loops that poll -- a deadline rather than a
# count, for the reason `standing` gives.
by() {
	local t=$(($(date +%s) + $1))
	[ "${t}" -le "${deadline}" ] || t="${deadline}"
	echo "${t}"
}

# briefly is a call made on the way out: `brief` seconds, twenty unless the
# way out is hurrying, whatever the run has left -- which, when the budget is
# what ended it, is nothing.
brief=20
briefly() { timeout --foreground -k 5 "${brief}" "$@"; }

# nodectl is kubectl as the node has it: k3s ships one pointed at itself, so
# asking it needs no volume, no image and no network of this script's -- any of
# which a run that is stuck may be stuck on.
nodectl() { briefly docker exec "${node}" kubectl --request-timeout=10s "$@"; }

# resolver is what CoreDNS was doing, and it is printed only on the way out red.
#
# #39's open question, made answerable rather than answered. Two of that issue's
# four red runs were a Service name inside the cluster that had been resolving
# moments earlier, and the guess was CoreDNS restarting under the load of two
# `docker build`s -- a guess nobody could check, because by the time anybody
# read the run the cluster was gone. `docker/dial.sh`'s retry is what makes a
# blip stop failing the run; this is what makes the next one leave evidence.
#
# Two lines and no `-o` at all: `get pods` already prints READY, STATUS and
# **RESTARTS**, which is the whole hypothesis in one number. Then the previous
# container's log, which says nothing where there was no previous container --
# `--previous` errors there, and an error is exactly what this must not add to a
# run that is already failing.
#
# Everything is `|| true` and every stream is redirected for that reason: a
# diagnostic that can fail the cleanup would replace the real message with its
# own.
resolver() {
	{
		echo
		echo "-- ${NS}, in case what did not come up says why"
		nodectl -n "${NS}" get pods 2>/dev/null || true

		# **The init containers too**, which is the half that was missing and
		# cost a CI run: `roster login provision` runs as one, and a pod whose
		# init container fails is reported as `timed out waiting for the
		# condition` about a Deployment -- a sentence about the symptom with
		# nothing in it about the cause. `--all-containers` is what says it.
		nodectl -n "${NS}" logs -l app.kubernetes.io/component=server --all-containers --tail=30 --prefix 2>/dev/null || true

		echo
		echo "-- kube-system/coredns, in case the name that did not resolve was its"
		nodectl -n kube-system get pods -l k8s-app=kube-dns 2>/dev/null || true
		nodectl -n kube-system logs -l k8s-app=kube-dns --tail=20 --previous 2>/dev/null || true
	} >&2
}

# state is what the machine, the engine, the node and the cluster are doing:
# printed on the way out red, and by `--state` for a run that never got that far
# -- which is CI's step after this one, when it had to stop the script itself
# (`.github/workflows/ci.yml`).
#
# **The machine first.** A job that only waits too long keeps its log -- one of
# loft's that hit its limit on 10-26 kept all of it -- and the runs that hung
# here did not: the checkout's own cleanup, after this step was stopped, started
# and never finished. So whatever they were waiting on, by the end the runner
# could not finish a job, and what it had left is the first thing to know.
#
# Every call is `briefly` and `|| true`, for `resolver`'s reason and one more: a
# diagnostic that waits for ever is the failure it was meant to explain.
#
# And what needs the cluster's API is asked only once the API has answered,
# once: a node whose API does not answer spent ten seconds on each of a dozen
# calls saying so.
state() {
	{
		echo
		echo "-- the machine, and what is using its memory"
		briefly uptime 2>/dev/null || true
		briefly free -m 2>/dev/null || true
		briefly df -h / 2>/dev/null || true
		briefly ps -eo pid,rss,etime,comm --sort=-rss 2>/dev/null | head -n 11 || true

		echo
		echo "-- the engine: this cluster's containers, and any of this script's still running"
		briefly docker ps -a --filter "name=k3d-${CLUSTER}" --format '{{.Names}}  {{.Status}}' 2>/dev/null || true
		briefly docker ps --no-trunc --filter "label=roster.cluster=${CLUSTER}" --format '{{.RunningFor}}  {{.Command}}' 2>/dev/null || true
	} >&2

	briefly docker inspect "${node}" >/dev/null 2>&1 || return 0

	{
		echo
		echo "-- the node"
		briefly docker inspect -f '{{.State.Status}}, restarted {{.RestartCount}} time(s), OOM-killed {{.State.OOMKilled}}' "${node}" 2>/dev/null || true
		briefly docker stats --no-stream --format '{{.CPUPerc}} CPU, {{.MemUsage}}' "${node}" 2>/dev/null || true
		briefly docker logs --tail 60 "${node}" 2>&1 || true
	} >&2

	if ! nodectl get --raw=/readyz >/dev/null 2>&1; then
		echo >&2
		echo "-- the cluster: its API did not answer, so nothing that needs it is asked" >&2
		return 0
	fi

	{
		echo
		echo "-- the cluster"
		nodectl get nodes -o 'jsonpath={range .items[*].status.conditions[*]}{.type}={.status}  {.message}{"\n"}{end}' 2>&1 || true
		nodectl get pods -A -o wide 2>&1 || true

		# And every pod that is not where it should be, described -- the events
		# at the bottom are what a rollout that timed out never says: an image
		# still coming down, a claim not bound, a probe refused. Five at most.
		nodectl get pods -A --no-headers 2>/dev/null \
			| awk '{ split($3, r, "/") } $4 != "Completed" && ($4 != "Running" || r[1] != r[2]) && n++ < 5 { print $1, $2 }' \
			| while read -r ns pod; do
				echo
				echo "-- ${ns}/${pod}, which is not ready"
				nodectl -n "${ns}" describe pod "${pod}" </dev/null 2>&1 || true
			done || true

		echo
		echo "-- the last thirty events"
		nodectl get events -A --sort-by=.metadata.creationTimestamp 2>&1 | tail -n 30 || true
	} >&2

	resolver
}

if [ -n "${look}" ]; then
	state
	exit 0
fi

work="$(mktemp -d)"
# The kubeconfig k3d calls its default, which is this run's own: `cluster
# delete` rewrites whichever file that is, and on a desk the one it would find
# is somebody's real clusters. `kube` has its own (below), and `--hold` says how
# to get one.
export KUBECONFIG="${work}/k3d.yaml"
# What the containers read, and **not a bind mount**: the engine may be
# somewhere else, so a path from this checkout means nothing to it -- only
# `/workspaces` does, and hardcoding that would break everywhere else. A volume
# is the same on both sides wherever the engine is.
vol="roster-cluster-$$"
bounded 30 docker volume create "${vol}" >/dev/null
# `--init` and the label for the reasons `kube` gives.
carry() {
	tar -C "${work}" -cf - . \
		| bounded 60 docker run --rm -i --init --label "roster.cluster=${CLUSTER}" -v "${vol}:/w" alpine:3.24 sh -c 'tar -C /w -xf -'
}

# The sentence a run says last when it went red for the runner and not for
# roster.
theRunner="this was the runner and not roster: the kubelet could not make a sandbox for any pod (failed to reserve sandbox name), and no container of ${NS} ever ran. Run it again"

# runner is whether a run that went red went red for the machine it ran on.
#
# Three of a hundred pushes to `main` went red in this job and none was
# roster's. Two were one failure: iptables blocked in the kernel, the network
# policy controller's heartbeat missed, and the kubelet answering *failed to
# reserve sandbox name* for every pod, so that nothing of roster's or Hydra's
# ever started. The script knew six minutes in, said what it knew, and then
# the job's twenty minutes ran out on the way out, with the annotation saying
# only that time was up. It is told by both halves: the kubelet's sentence in
# the node's log, which is read without the API, and no container of the
# namespace in the node's runtime, ever -- which is what a defect of roster's
# that stops a pod does not look like, since a container that ran and fell
# over is still listed.
runner() {
	local said ran
	said="$(briefly docker logs --tail 2000 "${node}" 2>&1)" || return 1
	case "${said}" in
	*"failed to reserve sandbox name"*) ;;
	*) return 1 ;;
	esac

	ran="$(briefly docker exec "${node}" crictl ps -a -q --label "io.kubernetes.pod.namespace=${NS}" 2>/dev/null)" || return 1
	[ -z "${ran}" ]
}

cleanup() {
	# Before anything is torn down, and only when the run is going out red --
	# and only when there is a cluster to ask, so that a run which fell over
	# before one existed says what it fell over on and nothing else.
	local out=$? itwas=""
	if [ "${out}" -ne 0 ] && briefly docker inspect "${node}" >/dev/null 2>&1; then
		echo "cluster: out red, $(($(date +%s) - started))s in" >&2

		# The runner's failure is said and the rest of the way out is quick:
		# what the cluster was doing is the same story at length, and what of
		# it needs the API waits on a node that is not answering. Each call
		# from here is ten seconds at most, so the script ends within two
		# minutes of going red.
		if runner; then
			itwas=runner
			brief=10
			if [ -n "${GITHUB_ACTIONS:-}" ]; then
				echo "::error title=cluster::${theRunner}" >&2
			fi
			{
				echo
				echo "-- the machine"
				briefly uptime 2>/dev/null || true
				echo
				echo "-- the node, what the kubelet said last"
				briefly docker logs --tail 2000 "${node}" 2>&1 | grep 'failed to reserve sandbox name' | tail -n 3 || true
			} >&2
		else
			state
		fi
	fi

	# A call `bounded` stopped can leave its container behind, still waiting --
	# and while it is there, neither the volume nor the cluster's network can go.
	# The remove has a bound of its own: it was the one call on the way out
	# without one, and a wedged engine held it until the job's limit.
	briefly docker ps -aq --filter "label=roster.cluster=${CLUSTER}" 2>/dev/null \
		| xargs -r timeout --foreground -k 5 "${brief}" docker rm -f >/dev/null 2>&1 || true

	rm -rf "${work}"
	briefly docker volume rm -f "${vol}" >/dev/null 2>&1 || true
	if [ -z "${hold}" ]; then
		# Two minutes, or twenty seconds where it was the runner: CI deletes it
		# again in the step after, and the sentence below is to come first.
		local within=120
		[ -z "${itwas}" ] || within=20
		timeout --foreground -k 10 "${within}" k3d cluster delete "${CLUSTER}" >/dev/null 2>&1 || true
	else
		echo
		echo "cluster: left up. kubeconfig:"
		echo "  k3d kubeconfig get ${CLUSTER}"
	fi

	# Last, so that it is the line a person reads first.
	if [ -n "${itwas}" ]; then
		echo "cluster: ${theRunner}" >&2
	fi
}
trap cleanup EXIT

# settled is a Job's outcome: 0 complete, 1 failed, 2 still going after `secs`.
#
# `kubectl wait --for=condition=complete` is the obvious call and is wrong for
# the last phase here, where a **failure is the expected answer**: it would
# spend its whole timeout on it. So both conditions are watched, which costs a
# poll and buys an answer as soon as there is one.
#
# By the clock, and no longer by adding up its sleeps: a poll is a container,
# and a count of five-second sleeps is five minutes only while every poll takes
# no time at all.
settled() {
	local job="$1" secs="${2:-300}" until_ t
	until_="$(by "${secs}")"
	while [ "$(date +%s)" -lt "${until_}" ]; do
		t="$(kube "kubectl -n ${NS} get job/${job} -o jsonpath='{.status.conditions[*].type}' 2>/dev/null" || true)"
		case " ${t} " in
		*" Complete "*) return 0 ;;
		*" Failed "*) return 1 ;;
		esac

		sleep 5
	done

	return 2
}

# walk is `docker/itself.sh` in the cluster, once, with its output on stdout
# whichever way it went. Deleted first because a Job's pod template is
# immutable, so an `apply` over a finished one is refused.
walk() {
	kube "kubectl -n ${NS} delete job roster-walk --ignore-not-found >/dev/null 2>&1; kubectl -n ${NS} apply -f /w/walk.yaml >/dev/null"

	local out=0
	settled roster-walk || out=$?
	kube "kubectl -n ${NS} logs job/roster-walk" || true

	return "${out}"
}

# resync is the two Jobs in `clients.yaml`, run the way a sync runs them: the
# one that writes the clients, and then the one that checks what Hydra now
# holds. 0 both fine, 1 the check went red, 2 it never finished, 3 the write
# itself failed.
#
# **The order is the whole of this function**, and leaving it to `apply` is a
# bug this rig had: the manifests say `sync-wave: "0"` then `"1"` and Argo
# honours that, while plain `kubectl apply` starts both at once. So the check
# read a registration the sync had not written yet -- which passed, and which
# made the phase that changes a registration report that nothing was wrong with
# it. Applying twice, with the check deleted in between, is the re-sync that
# puts it second.
resync() {
	local dir="${1:-/w/deploy}"

	kube "kubectl -n ${NS} delete job --all >/dev/null 2>&1; kubectl -n ${NS} apply -k ${dir} >/dev/null"
	settled roster-hydra-clients || return 3

	kube "kubectl -n ${NS} delete job roster-hydra-clients-check >/dev/null 2>&1; kubectl -n ${NS} apply -k ${dir} >/dev/null"

	local out=0
	settled roster-hydra-clients-check || out=$?

	return "${out}"
}

# renominated is roster restarted so that `login provision` sees a name that was
# not there when it last ran.
#
# **Why a tenant's first declared name takes two starts.** `roster login
# provision` is an init container, so it runs *before* `serve` -- and `serve` is
# what applies `resources:`. So the pass that would nominate the Login App in a
# tenant that has just got its first `Host` row happens before the row exists,
# and the tenant has no `Nomination` for the app's key yet. What that looks like
# from a walk is `WhoseHost` answering fine and the read after it, of what the
# tenant is called, answering `Unauthenticated` -- *this login is not working*,
# before a form is drawn -- because `keys.At` refuses a tenant that nominated
# nobody for this key rather than answering as the key. A further name in a
# tenant already nominated in needs no second start: the nomination is the
# tenant's, not the name's.
#
# It is not a rig quirk: any deployment that declares a name in a file has it, and
# `docs/operating.md` says so beside the command. The first start already needed
# this for the same reason, which is the restart a hundred lines below. Every
# phase that adds a name needs it too, and this is that, once.
renominated() {
	kube -t 360 "kubectl -n ${NS} delete pod -l app.kubernetes.io/component=server >/dev/null 2>&1; \
		kubectl -n ${NS} rollout status deploy/roster --timeout=300s >/dev/null"
}

# product is the pod serving the relying party, by uid. Which pod it is matters
# for exactly one assertion and it is the assertion the last phase is about.
product() {
	kube "kubectl -n ${NS} get pod -l app.kubernetes.io/component=product -o jsonpath='{.items[0].metadata.uid}'"
}

echo "== from nothing"
bounded 120 k3d cluster delete "${CLUSTER}" >/dev/null 2>&1 || true
# No load balancer and no Traefik: nothing here is reached from outside the
# cluster's network, and the ingress is the next commit's problem. And nothing
# written to a desk's own kubeconfig: see `KUBECONFIG` above.
#
# `--wait` alone waits for ever: it follows the node's log for a line, and a
# node that never prints it is a create that never returns. `--timeout` is
# k3d's own bound, and `--no-rollback` keeps the node it gave up on, so that
# `cleanup` can show its log before deleting it.
bounded 300 k3d cluster create "${CLUSTER}" --servers 1 --agents 0 --no-lb \
	--k3s-arg "--disable=traefik@server:0" \
	--k3s-arg "--disable=metrics-server@server:0" \
	--kubeconfig-update-default=false \
	--wait --timeout 240s --no-rollback >/dev/null

# The in-network address, because the published one is on the engine's host.
bounded 30 k3d kubeconfig get "${CLUSTER}" \
	| sed "s|server: https://.*|server: https://k3d-${CLUSTER}-server-0:6443|" \
	> "${work}/kubeconfig"

# kube is kubectl from inside the cluster's network, `bounded`: a minute and a
# half by default -- every request here takes under a second, and the longest
# kubectl waits by itself is the minute `exec` gives a pod to be running -- or
# `-t` seconds for a call that waits on purpose: a rollout's own five minutes,
# and some over.
#
# `--init`, because without it the shell is the container's first process, and
# a first process ignores the signal a bound sends: the CLI is killed ten
# seconds later and the container goes on waiting, holding the volume and the
# network. With it the container ends when the call is stopped. Labelled, so
# that whatever outlives its call anyway is found -- by `cleanup` to remove it,
# and by `--state` to say what it was.
kube() {
	local secs=90
	if [ "$1" = "-t" ]; then
		secs="$2"
		shift 2
	fi

	bounded "${secs}" docker run --rm --init --label "roster.cluster=${CLUSTER}" \
		--network "k3d-${CLUSTER}" \
		-v "${vol}:/w" -e KUBECONFIG=/w/kubeconfig \
		"${KUBECTL_IMAGE}" sh -c "$*"
}

# said asserts that a read says something, and shows what it said when it did not.
#
# Not `kube ... | grep -q`, which is what this script did until a run where the
# race in that came up. `grep -q` leaves at the first match; the `docker run`
# writing into it takes a SIGPIPE; `set -o pipefail` makes the pipeline's status
# that one. So a **match** reads as a miss -- but only when the writer had not
# finished, which is why it was green for as long as the timing held and then was
# not.
#
# It also fixes what made that run hard to read. Every one of these sites failed
# by running a *second* `kube` to show its working, with different arguments than
# the first -- so the log printed under *the check went red for some other reason*
# was not the log that had been judged, and plainly contained the very text the
# grep was looking for. One read, and the message shows it.
said() {
	local what="$1" why="$2"
	shift 2

	local got
	if ! got="$(kube "$@")"; then
		echo "cluster: ${why}" >&2
		echo "   (and the read itself failed)" >&2
		printf '%s\n' "${got}" >&2
		return 1
	fi

	case "${got}" in
	*"${what}"*) return 0 ;;
	esac

	echo "cluster: ${why}" >&2
	printf '%s\n' "${got}" >&2
	return 1
}

# tried is a build that survives the registry having a bad minute.
#
# This is the phase that reaches out to Docker Hub, and the first CI run of this
# script failed on `auth.docker.io` resetting the connection while resolving
# `alpine:3.22` -- nothing about the repository, and a red run that says *failed
# to fetch oauth token* teaches somebody to ignore a red run. Twice, ten seconds
# apart, and loudly: a build that needed the retry says so, so a registry that is
# down for longer than that is still a failure and still legible.
tried() {
	local i
	for i in 1 2; do
		if "$@"; then
			return 0
		fi
		echo "   (the registry refused; trying once more)" >&2
		sleep 10
	done

	"$@"
}

# standing is the node ready to be copied into, which `--wait` does not promise.
#
# `k3d cluster create --wait` waits for the API to answer **once**, and the two
# builds below take two minutes on a two-core runner. k3s loses its health check
# while they run, the engine restarts the container under its restart policy, and
# what that looks like is not an error about any of that: `k3d image import` logs
# `container ... is restarting` and **exits 0**, so the run carries on and dies
# two steps later on `kubectl` failing to resolve the node -- *server
# misbehaving*, from Docker's embedded DNS, naming nothing. That is the whole
# cost of this having been assumed rather than waited for.
#
# What it waits for is an **exec**, and not the API. `kube` cannot be used here
# at all: the kubeconfig reaches the volume with `carry`, which is a hundred
# lines below, so a `kubectl` through it fails for want of a file and keeps
# failing -- which is what the first version of this did, for four minutes,
# while reporting the node as `running`.
#
# # The probe is containerd's socket, and it took a second failure to get there
#
# It was `kubectl version --client`, which proves the exec works and nothing
# else -- `--client` needs no cluster, no kubeconfig and no network, which is
# what recommended it. What `k3d image import` actually needs is **containerd
# listening**, and on a slow runner the node can be running, exec-able and
# still not have it (#39):
#
#     ctr: connection error: … dial unix /run/k3s/containerd/containerd.sock:
#     connect: connection refused
#     the images did not reach the node
#
# So the probe is the thing rather than a proxy for it: `ctr` is in the node
# image as a symlink to `k3s`, it defaults to exactly that socket, and it exits
# non-zero until something is listening on it. That is literally what the import
# does.
#
# # A deadline rather than a count
#
# Because an attempt no longer costs about nothing, and what it costs is not
# ours to know: `ctr` on k3s 1.35 stats the socket and returns at once, and on
# 1.31 it dials and waits ten seconds for its own deadline. Sixty attempts with
# two seconds between them is a minute under one and twelve under the other,
# and twelve is longer than the job this is inside. So the wait is three
# minutes, whatever each attempt happens to cost -- which is the number
# somebody reading this actually wants to know.
#
# And each attempt has a bound of its own, because a deadline that is only read
# between attempts is no bound on the attempt: an exec that never returns is a
# loop that never reads it again.
standing() {
	local until_ state
	until_="$(by 180)"
	while [ "$(date +%s)" -lt "${until_}" ]; do
		state="$(docker inspect -f '{{.State.Status}}' "${node}" 2>/dev/null || true)"
		if [ "${state}" = "running" ] \
			&& timeout --foreground -k 5 15 docker exec "${node}" ctr version >/dev/null 2>&1; then
			return 0
		fi

		sleep 2
	done

	echo "the node never got ready to be copied into; it is ${state:-gone}" >&2
	briefly docker logs --tail 40 "${node}" >&2 2>&1 || true

	return 1
}

# pulled is an image on the engine before anything waits on it: bounded, and
# asked again the way `tried` asks.
#
# `kube`'s image used to come down inside the first `kube`, which is the loop
# below that waits for the API with every line of its output thrown away. A
# registry that stalled there was a run that printed `== up` and then nothing,
# for as long as the job let it.
pulled() {
	docker image inspect "$1" >/dev/null 2>&1 \
		|| tried bounded 120 docker pull -q "$1" >/dev/null
}

echo "== the images this checkout builds"
# Two, and the second is not a detail. What the deployment runs is the `app`
# stage, which is **distroless**: no shell, no `curl`, and none of `docker/`'s
# walks -- all of which is right for what it ships and all of which a walk
# needs. So the walk runs the `dev` stage, the same one `scripts/hydra.sh` runs
# against compose, and the thing under test is still the `app` one.
#
# Either one handed in is tagged rather than built, under the same name, so
# nothing below knows which it was.
image() {
	local stage="$1" given="$2" name="$3"
	if [ -n "${given}" ]; then
		docker tag "${given}" "${name}"
	else
		tried docker build -q --target "${stage}" -t "${name}" . >/dev/null
	fi
}
built="$(date +%s)"
image app "${ROSTER_APP_IMAGE}" "roster-cluster:${CLUSTER}"
image dev "${ROSTER_DEV_IMAGE}" "roster-walk:${CLUSTER}"
# A build is a desk's, and minutes the first time; the budget is the cluster's.
deadline=$((deadline + $(date +%s) - built))

# And the three it borrows, which the steps below would otherwise pull in the
# middle of whatever they are waiting for. Each by a tag, which Renovate moves
# (`renovate.json`): `alpine` had none, so it was whatever the registry said
# that day.
for borrowed in "${KUBECTL_IMAGE}" alpine:3.24 alpine/openssl:3.5.10; do
	pulled "${borrowed}"
done
standing

# Its output rather than its status, because a node that refuses the copy is an
# `ERRO` line and an exit code of zero.
#
# Matched with `case` and not `printf | grep -q`, which was `said`'s bug pointing
# the other way: there, a match that raced became a spurious failure. Here `grep`
# is the *condition*, so a match that raced would have made this `if` false and
# walked on with the images not on the node -- the check would have been the thing
# that went quiet.
#
# The status is read for one thing: a copy `bounded` had to stop, which is no
# `ERRO` line at all.
#
# A short read is tried once more, as `tried` tries a build: `ctr: failed to
# ingest … short read` twenty seconds in was one of the three runs in a hundred
# that went red for the runner, and a second import costs seconds.
copied=0
imported="$(bounded 180 k3d image import "roster-cluster:${CLUSTER}" "roster-walk:${CLUSTER}" -c "${CLUSTER}" 2>&1)" || copied=$?
case "${copied}:${imported}" in
124:* | 137:*) ;;
*"short read"*)
	printf '%s\n' "${imported}" >&2
	echo "   (a short read as the images were copied in; trying once more)" >&2
	copied=0
	imported="$(bounded 180 k3d image import "roster-cluster:${CLUSTER}" "roster-walk:${CLUSTER}" -c "${CLUSTER}" 2>&1)" || copied=$?
	;;
esac
case "${copied}" in
124 | 137)
	printf '%s\n' "${imported}" >&2
	echo "the images were still being copied into the node" >&2
	exit 1
	;;
esac
case "${imported}" in
*ERRO*)
	printf '%s\n' "${imported}" >&2
	echo "the images did not reach the node" >&2
	exit 1
	;;
esac

cp -r deploy "${work}/deploy"
# The rig runs what was just built rather than what is published -- and with the
# trail kept, the component a deployment turns on in its own overlay
# (`deploy/README.md`), so that what its witness heard is asked below. And with
# the directory's endpoint open, the other component, so that it is asked too.
cat >> "${work}/deploy/kustomization.yaml" <<EOF

# Appended by scripts/cluster.sh.
patches: []
components:
  - ./trail
  - ./scim
EOF
python3 - "${work}/deploy/kustomization.yaml" "roster-cluster:${CLUSTER}" <<'PY'
import sys
p, ref = sys.argv[1], sys.argv[2]
name, tag = ref.split(":")
s = open(p).read().replace(
	"  - name: ghcr.io/lesomnus/roster\n    newTag: edge",
	f"  - name: ghcr.io/lesomnus/roster\n    newName: {name}\n    newTag: {tag}",
)
open(p, "w").write(s)
PY

# The issuer's certificate, made here rather than checked in: one in git works
# until a date nobody wrote down. Hydra terminates TLS itself in this rig --
# `deploy/hydra.yaml` says what that gives up -- and everything that talks to it
# is handed the CA, which is what `ca.crt` in the same Secret is for.
echo "== a certificate for the issuer"
bounded 120 docker run --rm --init --label "roster.cluster=${CLUSTER}" --entrypoint sh -v "${vol}:/w" alpine/openssl:3.5.10 -c '
	set -e
	cd /tmp
	openssl req -x509 -newkey rsa:2048 -nodes -days 1 -keyout ca.key -out ca.crt \
		-subj "/CN=roster cluster rig" >/dev/null 2>&1
	# One per host that serves TLS, from the one CA. The **product** needs one
	# too, and that is the rule `--dev` hides: an issuer not in development
	# mode refuses a redirect URI over plain http -- *http is only allowed for
	# hosts with suffix localhost* -- so a relying party reached at any other
	# name cannot complete a flow at all.
	for h in roster-hydra roster-product; do
		openssl req -newkey rsa:2048 -nodes -keyout "${h}.key" -out "${h}.csr" \
			-subj "/CN=${h}" >/dev/null 2>&1
		printf "subjectAltName=DNS:%s.roster.svc.cluster.local,DNS:%s.roster.svc,DNS:%s\n" \
			"${h}" "${h}" "${h}" > ext
		openssl x509 -req -in "${h}.csr" -CA ca.crt -CAkey ca.key -CAcreateserial \
			-days 1 -extfile ext -out "${h}.crt" >/dev/null 2>&1
	done

	# And one for the thing that **ends** TLS in front of both of them, which is
	# what a deployment has and what the certificates above stand in for. Two
	# names on one certificate, because an ingress is one terminator serving
	# several hosts and the names are what it routes on.
	openssl req -newkey rsa:2048 -nodes -keyout roster-edge.key -out roster-edge.csr \
		-subj "/CN=roster-edge" >/dev/null 2>&1
	# Every name the terminator answers to, and **all of them up front**. The
	# third one was added to nginx a phase later than to this list, and what
	# that looked like was a walk whose curl could not verify a certificate and
	# a wait loop reporting that nothing answered.
	#
	# No apostrophes in here: this whole block is one single-quoted argument to
	# sh -c, so one ends the string and openssl is handed the rest as flags.
	printf "subjectAltName=%s\n" \
		"DNS:roster-issuer.roster.svc.cluster.local,DNS:roster-issuer.roster.svc,DNS:roster-issuer,DNS:roster-app.roster.svc.cluster.local,DNS:roster-app.roster.svc,DNS:roster-app,DNS:roster-proxy.roster.svc.cluster.local,DNS:roster-proxy.roster.svc,DNS:roster-proxy" > ext
	openssl x509 -req -in roster-edge.csr -CA ca.crt -CAkey ca.key -CAcreateserial \
		-days 1 -extfile ext -out roster-edge.crt >/dev/null 2>&1

	mkdir -p /w/tls && cp roster-hydra.crt roster-hydra.key roster-product.crt roster-product.key \
		roster-edge.crt roster-edge.key ca.crt /w/tls/

	# And the key the trail signs its archive with, which `deploy/trail/` names
	# and ships no more than any other: made here for the same reason, and the
	# way `docs/operating.md` says a deployment makes its own.
	openssl genpkey -algorithm ed25519 -out /w/tls/checkpoints.pem >/dev/null 2>&1
' >/dev/null

carry

echo "== up"
# Imports need containerd; the first API operation needs the API itself too.
# It can restart while cold image imports run after k3d --wait. Probe readiness
# only; every deployment and protocol assertion below still runs once.
api_deadline="$(by 180)"
until kube -t 20 "kubectl --request-timeout=5s get --raw=/readyz" >/dev/null 2>&1; do
	[ "$(date +%s)" -lt "${api_deadline}" ] || { echo "cluster: API did not become ready" >&2; exit 1; }
	sleep 2
done
kube "kubectl create ns ${NS} >/dev/null"

# **The secrets, which `deploy/` deliberately ships none of.**
#
# It had three, with values anybody can read, and an overlay bringing its own
# under the same names could not build at all: kustomize accumulates generators
# before patches, so a `$patch: delete` of the base's does not prevent the
# collision -- `id … Name:"roster-hydra" … exists; can not use behavior:
# 'unspecified'`. A real deployment found that one commit after a local render
# said it was fine, because the local render had the SOPS generator stubbed out.
#
# So they are the rig's, like the certificates below, and nothing a deployment
# inherits has a credential in it.
kube "kubectl -n ${NS} create secret generic roster-hydra \
	--from-literal=system=this-is-a-rig-and-not-a-secret >/dev/null"
kube "kubectl -n ${NS} create secret generic roster-vouch \
	--from-literal=keys='[\"rig:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\"]' >/dev/null"
kube "kubectl -n ${NS} create secret generic roster-product \
	--from-literal=client-secret=this-is-a-rig-and-not-a-secret-either >/dev/null"
# Before the manifests, because Hydra will not start without it.
kube "kubectl -n ${NS} create secret generic roster-hydra-tls \
	--from-file=tls.crt=/w/tls/roster-hydra.crt \
	--from-file=tls.key=/w/tls/roster-hydra.key \
	--from-file=ca.crt=/w/tls/ca.crt >/dev/null"
kube "kubectl -n ${NS} create secret generic roster-product-tls \
	--from-file=tls.crt=/w/tls/roster-product.crt \
	--from-file=tls.key=/w/tls/roster-product.key >/dev/null"
kube "kubectl -n ${NS} create secret generic roster-edge-tls \
	--from-file=tls.crt=/w/tls/roster-edge.crt \
	--from-file=tls.key=/w/tls/roster-edge.key >/dev/null"
# Before the manifests too: roster will not start on an archive it has no key
# for, and the mount is optional, so a missing one is a refusal in the log
# rather than a pod that waits.
kube "kubectl -n ${NS} create secret generic roster-checkpoints \
	--from-file=key.pem=/w/tls/checkpoints.pem >/dev/null"
kube "kubectl -n ${NS} apply -k /w/deploy >/dev/null"
kube -t 330 "kubectl -n ${NS} rollout status deploy/roster-hydra --timeout=300s"

# **Twice, and the second one is the check.**
#
# `login provision` nominates the holder each `Host` row borrows, and the rows are
# made by `resources:` when the server starts -- so a first start has a key and
# nothing to nominate on, and the *second* wires it. It was the **key** that the
# first start could not mint, when there was one per tenant and a tenant had to
# exist first; an `rk_` needs no customer, so what the restart is for now is the
# nomination rather than the credential (#36).
#
# Written with `emptyDir` volumes this could never happen: the database went with
# the pod and every start was a first one. Restarting here is what proves the
# volumes outlive it.
kube -t 330 "kubectl -n ${NS} rollout status deploy/roster --timeout=300s"
echo "== again, for the nomination the first start had nothing to write"
kube -t 360 "kubectl -n ${NS} delete pod -l app.kubernetes.io/component=server >/dev/null 2>&1; kubectl -n ${NS} rollout status deploy/roster --timeout=300s"

echo
echo "== is the login app fronting anybody"
kube "kubectl -n ${NS} logs deploy/roster --tail=200 | grep -E 'login - addr'" \
	|| { echo "cluster: the login app is not serving; the log above says why" >&2; exit 1; }

# **And who heard the trail's newest checkpoint** (payday#115).
#
# Every start runs a pass, the pass ends in a checkpoint, and the checkpoint is
# told to the witnesses `deploy/trail/` names -- so by now one has been at
# least, and `store:` kept it on its own claim. Asked of a
# verification inside the pod, because that is the one thing that says all
# three of what only a running deployment can: that the witness is linked into
# this binary, that its claim is writable by the user the pod runs as, and that
# the chain is held to what it heard. A witness that cannot hear stops nothing
# -- the act logs it and carries on -- so nothing else here would go red.
echo
echo "== the trail's newest checkpoint, as its witness heard it"
said "heard by store:/witness: checkpoint " "the trail's witness heard no checkpoint; the verification said:" \
	"kubectl -n ${NS} exec deploy/roster -c roster -- roster --config /config/config.yaml trail verify 2>&1"

# **And whether the directory's endpoint reaches roster** (#86).
#
# `deploy/scim/` opens the listener and tells it to dial this process's own
# data plane in the clear. A key nobody minted says all of it in one answer:
# roster refusing the key is the endpoint having asked roster. A dial that
# fails -- which is what leaving `ROSTER_SCIM_INSECURE` out is, and nothing
# says so until a directory calls -- answers that roster did not answer, and a
# Service that selects nothing answers nothing at all. Asked through the
# Service, since that is what a deployment routes its directory to, from a pod
# of the walk's image, which has curl in it.
#
# What it said is read from the pod's **log**, once the pod has ended. It was
# read by being attached to it (`run --rm -i`), and a pod whose one command is
# over in a moment is over before anything attaches as often as not on a busy
# node: what came back was nothing, which this then read as an endpoint that
# answered nothing -- red, twice in a day, on changes that touched none of it.
# A log is there whenever it is asked for.
echo
echo "== the directory's endpoint, asked by a key nobody minted"
said "the key was not accepted" "the SCIM endpoint did not reach roster; it said:" \
	"kubectl -n ${NS} delete pod scim-probe --ignore-not-found >/dev/null 2>&1; \
	kubectl -n ${NS} run scim-probe --restart=Never \
		--image=roster-walk:${CLUSTER} --image-pull-policy=Never --command -- \
		curl -sS -m 20 -H 'Authorization: Bearer rt_nobody' \
		http://roster-scim:8092/scim/v2/ServiceProviderConfig >/dev/null 2>&1; \
	i=0; while [ \$i -lt 60 ]; do \
		case \"\$(kubectl -n ${NS} get pod scim-probe -o jsonpath='{.status.phase}' 2>/dev/null)\" in \
		Succeeded | Failed) break ;; \
		esac; \
		i=\$((i + 1)); sleep 1; \
	done; \
	kubectl -n ${NS} logs pod/scim-probe 2>&1; \
	kubectl -n ${NS} delete pod scim-probe --ignore-not-found >/dev/null 2>&1"

# **And the admin console, through the Service a deployment routes a person
# to** (`deploy/roster.yaml`, `roster`).
#
# A listener of the reference file answered 404 to everything from the day it
# was written, and nothing here asked it (#470); `serve` refuses that file
# now, and a Service whose port no listener opens was held by nothing. So the
# page is asked for once, as the directory's endpoint is: from a pod of the
# walk's image, its answer read from the pod's log. The page's title is the
# console's, which a listener that is not it does not answer.
echo
echo "== the admin console, through its Service"
said "<title>roster</title>" "the Service roster did not answer the admin console's page; it said:" \
	"kubectl -n ${NS} delete pod console-probe --ignore-not-found >/dev/null 2>&1; \
	kubectl -n ${NS} run console-probe --restart=Never \
		--image=roster-walk:${CLUSTER} --image-pull-policy=Never --command -- \
		curl -sS -m 20 http://roster:8071/ >/dev/null 2>&1; \
	i=0; while [ \$i -lt 60 ]; do \
		case \"\$(kubectl -n ${NS} get pod console-probe -o jsonpath='{.status.phase}' 2>/dev/null)\" in \
		Succeeded | Failed) break ;; \
		esac; \
		i=\$((i + 1)); sleep 1; \
	done; \
	kubectl -n ${NS} logs pod/console-probe 2>&1; \
	kubectl -n ${NS} delete pod console-probe --ignore-not-found >/dev/null 2>&1"

echo
echo "== the clients, as hydra has them"
# The Jobs are Argo hooks, so nothing here runs them: `resync` does, in the
# order the waves ask for.
ran=0
resync || ran=$?
kube "kubectl -n ${NS} logs job/roster-hydra-clients"
case "${ran}" in
0) ;;
3) echo "cluster: the clients were not applied at all" >&2; exit 1 ;;
*) echo; echo "cluster: the check refused this deployment:"; kube "kubectl -n ${NS} logs job/roster-hydra-clients-check"; exit 1 ;;
esac
kube "kubectl -n ${NS} logs job/roster-hydra-clients-check"
# The public client the base ships, `deploy/clients/cli.json`, written with no
# secret and no mount: `cli: 201` the first time Hydra hears of it, `cli: 200`
# on a sync after. The clients Job asked every client for a secret, so a
# deployment that registered one restated the Job's whole loop; this is the
# rig holding the base to taking it as it is.
said "cli: 20" "the clients Job did not register the public client cli; it said:" \
	"kubectl -n ${NS} logs job/roster-hydra-clients" || exit 1

# **Somebody to sign in as**, which `deploy/` deliberately does not declare:
# `Holder`, `Credential`, `Identity` and `Email` are the ways into an account,
# and a file that made those would grant access to whoever can write it. So the
# rig makes its own person, the way `docs/operating.md` says to.
#
# Inside the roster pod rather than as a Job, because these are local writes to
# a database that pod has open -- and piped in rather than quoted onto one
# command line, which through a shell, a container and `kubectl exec` is three
# layers of quoting to be wrong about.

# walkyaml writes the walk's Job for one pair of addresses: the issuer and the
# app. Two phases run it -- the issuer serving TLS itself, and the issuer behind
# something that ends TLS -- and the script it runs is the same either way.
walkyaml() {
	cat > "${work}/walk.yaml" <<EOF
# The walk, as a Job **inside** the cluster -- which is what makes the Services
# resolve and the issuer's certificate trustable. It is \`docker/itself.sh\`
# unchanged: the same script \`scripts/hydra.sh\` runs against compose, told
# three addresses.
apiVersion: batch/v1
kind: Job
metadata:
  name: roster-walk
spec:
  backoffLimit: 0
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: walk
          image: roster-walk:${CLUSTER}
          command: ["/usr/local/bin/itself.sh"]
          env:
            - { name: ISSUER, value: "$1" }
            - { name: LOGIN, value: "http://roster-login.roster.svc.cluster.local:8091" }
            - { name: BASE, value: "$2" }
            # curl's own name for a trust store, because this issuer's
            # certificate is the rig's own.
            - { name: CURL_CA_BUNDLE, value: /tls/ca.crt }
          volumeMounts:
            - { name: tls, mountPath: /tls, readOnly: true }
      volumes:
        - name: tls
          secret:
            secretName: roster-hydra-tls
            items: [{ key: ca.crt, path: ca.crt }]
EOF
	carry
}

walkyaml \
	"https://roster-hydra.roster.svc.cluster.local:4444" \
	"https://roster-product.roster.svc.cluster.local:5555"

echo
echo "== somebody to sign in as"
# One command per `exec`, because the image is **distroless** and has no shell
# to give a script to -- which is right for what it ships and is a thing to
# find out here rather than in a deployment's runbook.
seed() { kube "kubectl -n ${NS} exec -i deploy/roster -c roster -- roster --config /config/config.yaml $*"; }
# Who is at the shell, which a command there that reads or writes the database
# names on the access record (#221): the deployment's operator, whom `init`
# makes. `deploy/` starts `serve` first, so `init` comes here after it, onto a
# control plane `serve` already wrote a role and its provisioner on -- which is
# where it was once refused as a second run (#268), and is refused now only on
# a cluster this has been through before. The password is thrown away: the rig
# is at the shell and never at the admin console.
operator="$(kube "printf '%s' '$(head -c 24 /dev/urandom | base64)' \
	| kubectl -n ${NS} exec -i deploy/roster -c roster -- roster --config /config/config.yaml init --operator rig --password-stdin 2>&1" || true)"
case "${operator}" in
*'holder rig is '* | *'has an operator already'*) ;;
*)
	echo "${operator}" >&2
	echo "init made no operator on a deployment whose serve came first (#268)" >&2
	exit 1
	;;
esac
echo "rig, the operator init made after serve"
seed "--as rig holder add @acme/erin" >/dev/null 2>&1 || true
seed "--as rig role add @acme/everything '{\"methods\":[\"/roster.*/*\"]}'" >/dev/null 2>&1 || true
kube "printf '%s' '{\"role\":{\"slug\":{\"alias\":\"everything\",\"tenant\":{\"alias\":\"acme\"}}},\"holder\":{\"slug\":{\"alias\":\"erin\",\"tenant\":{\"alias\":\"acme\"}}}}' \
	| kubectl -n ${NS} exec -i deploy/roster -c roster -- roster --config /config/config.yaml --as rig binding add -" >/dev/null 2>&1 || true
kube "printf '%s' 'correct horse battery staple' \
	| kubectl -n ${NS} exec -i deploy/roster -c roster -- roster --config /config/config.yaml --as rig vouch set --password-stdin @acme/erin" >/dev/null
echo "erin, with a password"

echo
echo "== the flow, in the cluster"
walk || { echo "cluster: the walk did not finish" >&2; exit 1; }

# **The class no fresh cluster catches**, and the reason this rig is a rig
# rather than one more walk (#12).
#
# Everything above starts a fresh process, and a fresh process gets the client's
# authentication method right **whatever it is registered as**:
# `golang.org/x/oauth2` probes -- the header, then the body -- and caches what
# worked for the life of that process. So an app that signed nobody in for an
# hour was invisible to every gate: a commit changed the declared client to
# `client_secret_post`, the sync applied it, and the pods that were **already
# running** went on sending the header with no second try. Restart them and it
# works. Run any test and it passes.
#
# Two things are asserted here, and neither is about that library being wrong:
#
#   1. the deployment's **own** check goes red on the sync that does it, so
#      somebody is told at push time rather than by a person in a browser
#   2. the failure is **deterministic** -- it survives a restart, and it clears
#      without one -- which is what pinning the method in code bought. Before
#      that, a restart cured it and hid it, which is the property that turned a
#      configuration mistake into an hour.
echo
echo "== and then the registration changes under the running pods"

was="$(product)"

# The change a person made, made the way they made it: the declaration, then a
# sync. Not a `curl` at the admin API -- that would be this rig inventing a way
# to break a deployment, where what is worth reproducing is the way a deployment
# actually breaks.
python3 - "${work}/deploy/clients/product.json" <<'PY'
import sys

p = sys.argv[1]
s = open(p).read()
assert '"client_secret_basic"' in s, "the client no longer says what this phase changes"
open(p, "w").write(s.replace('"client_secret_basic"', '"client_secret_post"'))
PY
carry
broke=0
resync || broke=$?
[ "${broke}" != "3" ] \
	|| { kube "kubectl -n ${NS} logs job/roster-hydra-clients"; echo "cluster: the sync that was meant to break it did not run" >&2; exit 1; }
echo "   the declared client now says client_secret_post"

# And **nothing was restarted**, which is the whole of what makes this the class
# it is. A rig that recreated the pods here would be testing a fresh process
# again, which is the thing that was always green.
now="$(product)"
[ -n "${now}" ] && [ "${now}" = "${was}" ] \
	|| { echo "cluster: the product pod was replaced, so this phase is testing a fresh process" >&2; exit 1; }
echo "   and the app is the pod that was already running"

# 1. The deployment's own gate, on the same sync.
[ "${broke}" = "1" ] || {
	echo "cluster: the check passed a registration this stack cannot use (${broke})" >&2
	kube "kubectl -n ${NS} logs job/roster-hydra-clients-check"
	exit 1
}
said 'client_secret_post' 'the check went red for some other reason:' \
	"kubectl -n ${NS} logs job/roster-hydra-clients-check" || exit 1
echo "   the sync's own check refuses it, naming the method"

# 2. And a sign-in stops, at the exchange, on the first attempt.
if walk >/dev/null 2>&1; then
	echo "cluster: a sign-in worked against a registration the app cannot use, which means this phase proves nothing" >&2
	exit 1
fi
said 'the callback answered 400' 'the walk failed somewhere other than the exchange:' \
	"kubectl -n ${NS} logs job/roster-walk" || exit 1
# The sentence that says which of the app's five checks refused it, which is the
# other thing that hour cost -- it used to answer 400 and log nothing.
said 'would not exchange the code' 'the app did not say why it refused the callback:' \
	"kubectl -n ${NS} logs deploy/roster-product --tail=50" || exit 1
echo "   and a sign-in fails at the exchange, in one line in the app's log"

# 3. **A restart does not cure it**, which is the assertion this whole phase is
# built to make. A probing client would come up, try the header, be refused, try
# the body, and work -- so the registration and the code would disagree with
# nothing to show for it until the next thing to read the registration. The
# method is in the code now, so a fresh process fails exactly as the old one
# did.
kube "kubectl -n ${NS} rollout restart deploy/roster-product >/dev/null"
kube -t 330 "kubectl -n ${NS} rollout status deploy/roster-product --timeout=300s >/dev/null"
if walk >/dev/null 2>&1; then
	echo "cluster: a restart cured it, so the method is being discovered rather than said -- the defect in #12 is back" >&2
	exit 1
fi
echo "   restarting the app does not cure it, which is the point"

echo
echo "== and the registration going back is the whole of the fix"

python3 - "${work}/deploy/clients/product.json" <<'PY'
import sys

p = sys.argv[1]
s = open(p).read()
open(p, "w").write(s.replace('"client_secret_post"', '"client_secret_basic"'))
PY
carry
after="$(product)"
resync || { kube "kubectl -n ${NS} logs job/roster-hydra-clients-check"; echo "cluster: the check still refuses a deployment that is put back" >&2; exit 1; }
echo "   the check passes again"

# **With no restart**, which is the other half of the method being said rather
# than discovered: nothing is cached, so there is nothing to clear. A deployment
# recovers by fixing the declaration and waiting for a sync.
walk || { echo "cluster: putting the registration back did not sign anybody in" >&2; exit 1; }
[ "$(product)" = "${after}" ] \
	|| { echo "cluster: the app restarted during the recovery, so 'no restart' is not what was checked" >&2; exit 1; }
echo "   and so does the flow, on the pod that never restarted"


# **Behind something that ends TLS**, which is the shape a deployment has and the
# last thing #12 listed as covered nowhere.
#
# Up to here Hydra serves TLS itself. That is right for a cluster with no ingress
# and it is not what a deployment does: a deployment ends TLS at its ingress and
# tells Hydra so with `serve.public.tls.allow_termination_from`, so the issuer
# sees plain http with `X-Forwarded-Proto: https` on it and every URL it builds
# has to be the **public** scheme anyway. Nothing here had ever seen that, and
# what lives there is a whole class: an app that works out its own scheme from
# `r.TLS` gets it wrong, and one that builds a URL from what it was told gets it
# right. One such app was wrong (`98a2b99`).
#
# It is an **overlay** rather than a second rig, which is the other thing worth
# proving: `deploy/` says an overlay is how a deployment changes the host in
# `URLS_*` and where TLS ends, and until now nothing had written one.
echo
echo "== and again, with TLS ending in front of it"

mkdir -p "${work}/behind"

# The terminator. nginx, unprivileged, one certificate with both names on it,
# and the two headers that make this the shape it is -- so the issuer knows the
# browser arrived over https and which name it asked for.
cat > "${work}/behind/edge.yaml" <<'EOF'
apiVersion: v1
kind: ConfigMap
metadata:
  name: roster-edge
data:
  edge.conf: |
    server {
      listen 8443 ssl;
      server_name roster-issuer roster-issuer.roster.svc roster-issuer.roster.svc.cluster.local;
      ssl_certificate     /tls/tls.crt;
      ssl_certificate_key /tls/tls.key;
      location / {
        proxy_pass http://roster-hydra:4444;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-For $remote_addr;
      }
    }
    server {
      listen 8443 ssl;
      server_name roster-app roster-app.roster.svc roster-app.roster.svc.cluster.local;
      ssl_certificate     /tls/tls.crt;
      ssl_certificate_key /tls/tls.key;
      location / {
        proxy_pass http://roster-product:5555;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-For $remote_addr;
      }
    }
    # And the third relying party, which is somebody else's code: `oauth2-proxy`
    # in front of a page. It is here from the **start** rather than added when
    # its walk runs, and that is not tidiness -- this file is mounted with
    # `subPath`, and a subPath mount **never sees an updated ConfigMap**. Nginx
    # would not reload for one either. Editing it later left the terminator
    # serving two names and answering the third from whichever block is first,
    # which reads as *404 page not found* from a Go server nobody expected to be
    # in the path.
    #
    # Which also fixes the order it has to be in: nginx resolves a plain
    # `proxy_pass` name **at startup**, so the Service below has to exist before
    # this pod does. It does, with no endpoints, which is enough for DNS.
    server {
      listen 8443 ssl;
      server_name roster-proxy roster-proxy.roster.svc roster-proxy.roster.svc.cluster.local;
      ssl_certificate     /tls/tls.crt;
      ssl_certificate_key /tls/tls.key;
      location / {
        proxy_pass http://roster-behind:4180;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-For $remote_addr;
      }
    }
---
apiVersion: v1
kind: Service
metadata:
  name: roster-proxy
spec:
  selector:
    app.kubernetes.io/name: roster
    app.kubernetes.io/component: edge
  ports:
    - { name: https, port: 443, targetPort: https }
---
apiVersion: v1
kind: Service
metadata:
  name: roster-issuer
spec:
  selector:
    app.kubernetes.io/name: roster
    app.kubernetes.io/component: edge
  ports:
    - { name: https, port: 443, targetPort: https }
---
apiVersion: v1
kind: Service
metadata:
  name: roster-app
spec:
  selector:
    app.kubernetes.io/name: roster
    app.kubernetes.io/component: edge
  ports:
    - { name: https, port: 443, targetPort: https }
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: roster-edge
  labels:
    app.kubernetes.io/name: roster
    app.kubernetes.io/component: edge
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: roster
      app.kubernetes.io/component: edge
  template:
    metadata:
      labels:
        app.kubernetes.io/name: roster
        app.kubernetes.io/component: edge
    spec:
      containers:
        - name: nginx
          image: nginxinc/nginx-unprivileged:1.27-alpine
          ports:
            - { name: https, containerPort: 8443 }
          readinessProbe:
            tcpSocket: { port: https }
            initialDelaySeconds: 2
            periodSeconds: 5
          volumeMounts:
            - { name: conf, mountPath: /etc/nginx/conf.d/edge.conf, subPath: edge.conf, readOnly: true }
            - { name: tls, mountPath: /tls, readOnly: true }
      volumes:
        - name: conf
          configMap: { name: roster-edge }
        - name: tls
          secret: { secretName: roster-edge-tls }
EOF

cat > "${work}/behind/proxy.yaml" <<'EOF'
apiVersion: v1
kind: Service
metadata:
  name: roster-behind
spec:
  selector:
    app.kubernetes.io/name: roster
    app.kubernetes.io/component: behind
  ports:
    - { name: http, port: 4180, targetPort: http }
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: roster-behind
  labels:
    app.kubernetes.io/name: roster
    app.kubernetes.io/component: behind
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/name: roster
      app.kubernetes.io/component: behind
  template:
    metadata:
      labels:
        app.kubernetes.io/name: roster
        app.kubernetes.io/component: behind
    spec:
      containers:
        - name: proxy
          image: quay.io/oauth2-proxy/oauth2-proxy:v7.15.6
          env:
            - { name: OAUTH2_PROXY_PROVIDER, value: oidc }
            - { name: OAUTH2_PROXY_CLIENT_ID, value: behind }
            - name: OAUTH2_PROXY_CLIENT_SECRET
              valueFrom: { secretKeyRef: { name: roster-behind, key: client-secret } }
            - { name: OAUTH2_PROXY_COOKIE_SECRET, value: sixteen-bytes-ok }
            - { name: OAUTH2_PROXY_HTTP_ADDRESS, value: "0.0.0.0:4180" }
            # **It is behind a proxy, and it has to be told.** Without this
            # oauth2-proxy ignores `X-Forwarded-*` and works its own URLs out
            # from the request it was handed, which here is plain http on a
            # Service name no browser can reach.
            - { name: OAUTH2_PROXY_REVERSE_PROXY, value: "true" }
            # Its **public** URL, which is the terminator's name and not its own
            # Service: what it registers has to be what a browser reaches.
            - { name: OAUTH2_PROXY_REDIRECT_URL, value: "https://roster-proxy.roster.svc.cluster.local/oauth2/callback" }
            - { name: OAUTH2_PROXY_OIDC_ISSUER_URL, value: "https://roster-issuer.roster.svc.cluster.local" }
            # The issuer's certificate is this rig's own, and this is somebody
            # else's client: it has its own name for a trust store.
            - { name: OAUTH2_PROXY_PROVIDER_CA_FILES, value: /tls/ca.crt }
            # **The identity is `sub` and not an address.** oauth2-proxy keys a
            # session on an email and refuses a token with none, and roster puts
            # `email` in a token only when the address is verified -- so this is
            # the line every relying party of roster wants.
            - { name: OAUTH2_PROXY_OIDC_EMAIL_CLAIM, value: sub }
            - { name: OAUTH2_PROXY_EMAIL_DOMAINS, value: "*" }
            - { name: OAUTH2_PROXY_SCOPE, value: "openid profile email" }
            - { name: OAUTH2_PROXY_SKIP_PROVIDER_BUTTON, value: "true" }
            - { name: OAUTH2_PROXY_UPSTREAMS, value: "static://200" }
            - { name: OAUTH2_PROXY_COOKIE_SECURE, value: "true" }
            # With the port where there is one, and the name a browser uses:
            # what oauth2-proxy does with an `rd` it will not follow is send the
            # browser to `/`, which turns a sign-out into the proxy forgetting
            # its own session and nothing else.
            - { name: OAUTH2_PROXY_WHITELIST_DOMAINS, value: "roster-issuer.roster.svc.cluster.local,roster-login.roster.svc.cluster.local:8091" }
          ports:
            - { name: http, containerPort: 4180 }
          readinessProbe:
            httpGet: { path: /ping, port: http }
            initialDelaySeconds: 2
            periodSeconds: 5
          volumeMounts:
            - { name: tls, mountPath: /tls, readOnly: true }
      volumes:
        - name: tls
          secret:
            secretName: roster-hydra-tls
            items: [{ key: ca.crt, path: ca.crt }]
EOF

# The overlay: the same base, with TLS ending in front of it. Every patch here is
# a line a deployment writes for its own hostnames.
cat > "${work}/behind/kustomization.yaml" <<'EOF'
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

resources:
  - ../deploy
  - ./edge.yaml
  # Somebody else's relying party, up with the terminator rather than when its
  # walk runs: the terminator has to be able to resolve it at startup.
  - ./proxy.yaml

patches:
  # Hydra: stop serving TLS, trust the terminator's word about the scheme, and
  # publish the **public** name -- which is what every URL in the discovery
  # document is built from, so this and the terminator's certificate are one
  # decision.
  #
  # A strategic merge and not a replace: `env` merges by `name`, so this says the
  # three that change and inherits the rest. A patch that listed them all would
  # be a second copy of the base's contract, which is the shape this repository
  # keeps finding defects in.
  - patch: |
      apiVersion: apps/v1
      kind: Deployment
      metadata:
        name: roster-hydra
      spec:
        template:
          spec:
            containers:
              - name: hydra
                env:
                  - { name: SERVE_PUBLIC_TLS_ENABLED, value: "false" }
                  - { name: SERVE_PUBLIC_TLS_ALLOW_TERMINATION_FROM, value: "10.42.0.0/16" }
                  - { name: URLS_SELF_ISSUER, value: "https://roster-issuer.roster.svc.cluster.local" }
  # The relying party: plain http, no certificate of its own, and its **public**
  # origin is https. Which is every app behind an ingress -- and the pair of
  # lines that makes it one: the app is told what it is reached as rather than
  # working it out from the connection it got.
  - patch: |
      apiVersion: apps/v1
      kind: Deployment
      metadata:
        name: roster-product
      spec:
        template:
          spec:
            containers:
              - name: product
                args:
                  - --listen=0.0.0.0:5555
                  - --issuer=https://roster-issuer.roster.svc.cluster.local
                  - --client-id=product
                  - --base=https://roster-app.roster.svc.cluster.local
                readinessProbe:
                  httpGet: { scheme: HTTP }
  # And the check that reads what Hydra was told: the public port moved, so the
  # one line naming it moves with it. `deploy/clients.yaml` says that line is
  # said rather than derived for this reason.
  - patch: |
      apiVersion: batch/v1
      kind: Job
      metadata:
        name: roster-hydra-clients-check
      spec:
        template:
          spec:
            containers:
              - name: doctor
                args:
                  - --config=/config/config.yaml
                  - login
                  - doctor
                  - --public=https://roster-issuer.roster.svc.cluster.local
EOF

# The client's URLs move with the app, because a redirect URI is the **public**
# one and the issuer refuses anything else. Same file, same sync as the phase
# above.
python3 - "${work}/deploy/clients/product.json" "${work}/deploy/resources.yaml" <<'PY'
import sys

p, res = sys.argv[1], sys.argv[2]
s = open(p).read()
old = "https://roster-product.roster.svc.cluster.local:5555"
assert old in s, "the client no longer names the app this phase moves"
open(p, "w").write(s.replace(old, "https://roster-app.roster.svc.cluster.local"))

# And acme has to claim the **public** name, because moving the app behind a
# terminator moves the name its redirect carries -- and that name is what says
# which tenant a flow is about (#36).
#
# This is the finding that phase produced on its first run after #36: everything
# up to here passed, the client was re-registered, and the flow reached
# `no tenant answers at "roster-app.roster.svc.cluster.local"`. The old
# discriminator was the client id, which does not change when a redirect does, so
# a deployment could move an app behind a terminator and never think about
# roster's rows. Now it has to, which is the trade this bought: one fewer thing
# per customer, one more thing per **name**.
s = open(res).read()
old = "    name: roster-product.roster.svc.cluster.local"
assert old in s, "resources.yaml no longer reads the way this rig expects"
open(res, "w").write(s.replace(old, old + """

  - kind: Host
    tenant: acme
    name: roster-app.roster.svc.cluster.local""", 1))
PY
carry

# The Jobs go first, because **a Job's pod template is immutable**: this overlay
# changes the check's arguments, and an `apply` over a finished Job is refused
# with `field is immutable` and a page of diff. `resync` below does the same
# thing for the same reason, and a deployment gets it from Argo's
# `hook-delete-policy: BeforeHookCreation`.
# Before the apply, because a pod that names a Secret which is not there yet is a
# pod that waits -- and this is the rig's, like the TLS ones above.
kube "kubectl -n ${NS} create secret generic roster-behind \
	--from-literal=client-secret=this-is-a-rig-and-not-a-secret-either >/dev/null 2>&1 || true"

kube "kubectl -n ${NS} delete job --all >/dev/null 2>&1; kubectl -n ${NS} apply -k /w/behind >/dev/null"
kube -t 330 "kubectl -n ${NS} rollout status deploy/roster-edge --timeout=300s >/dev/null"
kube -t 330 "kubectl -n ${NS} rollout status deploy/roster-behind --timeout=300s >/dev/null"
kube -t 330 "kubectl -n ${NS} rollout status deploy/roster-hydra --timeout=300s >/dev/null"

# **The product coming up at all is the first assertion.** It does discovery
# against `--issuer` at startup and refuses a document whose `iss` is not that
# string, so an issuer that published `http://` here -- which is what it would
# do if `allow_termination_from` were missing or the terminator sent no
# `X-Forwarded-Proto` -- is a pod that never becomes ready.
kube -t 330 "kubectl -n ${NS} rollout status deploy/roster-product --timeout=300s >/dev/null" \
	|| { kube "kubectl -n ${NS} logs deploy/roster-product --tail=20"; echo "cluster: the relying party would not come up behind the terminator" >&2; exit 1; }

# **And roster's own**, because this overlay changed `resources.yaml`.
#
# Moving the app behind a terminator moves the name its redirect carries, and that
# name is what says which tenant a flow is about (#36) -- so acme has to claim it,
# which is a row in that file. The file is in the `roster` ConfigMap, whose name
# carries a hash of its contents, so the change is a new pod template and a
# rollout. Two things happen on it and both are the pod's: `serve` applies the new
# `Host` row, and the `login provision` init container nominates the holder that
# name borrows.
#
# Waited for rather than assumed, which is the same mistake `roster-hydra` and the
# three above are waited for to avoid. Unwaited, the walk below runs against a pod
# that has not applied the row and reads `the password was not accepted` -- a
# sentence about the wrong thing, which is what this phase said on its first run
# after #36.
kube -t 330 "kubectl -n ${NS} rollout status deploy/roster --timeout=300s >/dev/null"
# And once more, so the init container nominates on the name that rollout applied;
# `renominated` says why a declared name takes two starts.
renominated
echo "   the issuer is behind nginx, and the app came up against it"

moved=0
resync /w/behind || moved=$?
[ "${moved}" = "0" ] \
	|| { kube "kubectl -n ${NS} logs job/roster-hydra-clients-check"; echo "cluster: the check refuses the deployment behind a terminator (${moved})" >&2; exit 1; }
echo "   and the check passes against the public name"

# And the whole flow through it. The same script again, told the two public
# names -- so what it proves this time is that nothing in the stack decided its
# own scheme from the connection it was handed.
walkyaml \
	"https://roster-issuer.roster.svc.cluster.local" \
	"https://roster-app.roster.svc.cluster.local"
walk || { echo "cluster: the flow does not survive TLS ending in front of it" >&2; exit 1; }
echo "   and the flow goes round, with nothing serving its own TLS"


# **The other three walks**, which are the other halves of what a deployment
# runs -- and all against the terminated shape above, because that is the one a
# deployment has.
#
# `docker/flow.sh` is the **protocol**, walked with curl rather than by an app, so
# it needs what a product would have been handed: the client's secret to exchange
# a code with, the `Holder.id` the token has to name, and a key that may sign her
# out and enrol a second factor.
#
# `docker/terminal.sh` is a terminal, which keeps no secret: the client the base
# ships for one, walked as a command line uses it.
#
# `docker/behind.sh` is `oauth2-proxy` in front of a page: a **standard third
# party**, which is the half of a deployment's apps our own code cannot speak for
# -- it does its own discovery and fetches the key set itself, over TLS it has to
# be taught to trust, which is a thing only somebody else's client can check for
# us.
echo
echo "== the other three walks, over the manifests"

# Who erin is, which is the fact the token has to carry.
#
# The first of two, because a `Holder` carries its `Tenant` and that has an `id`
# of its own. Taken with `%%` and not `| head -1`: two matches are one `sed` write
# so that pipeline does hold today, but it holds by size, and past `sed`'s output
# buffer it is `said`'s SIGPIPE again (`scripts/hydra.sh` says it at length). `tr`
# stays in the pipe -- it reads to the end, so nothing upstream of it is killed.
sub="$(kube "kubectl -n ${NS} exec deploy/roster -c roster -- roster --config /config/config.yaml --as rig holder get -o json @acme/erin" \
	| sed -n 's/.*"id": "\([^"]*\)".*/\1/p' | tr -d '\r')"
sub="${sub%%$'\n'*}"
[ -n "${sub}" ] || { echo "cluster: the seeded person has no id" >&2; exit 1; }

# A key that may sign her out and give her an authenticator, for the steps of the
# walk that are about **her** rather than about a flow.
#
# Piped into a Secret **inside the cluster** and never through this shell: a key
# is a credential, and one that goes through a terminal is one in a scrollback.
kube "kubectl -n ${NS} delete secret roster-walk-key --ignore-not-found >/dev/null 2>&1; \
	kubectl -n ${NS} exec deploy/roster -c roster -- roster --config /config/config.yaml --as rig \
		key add --tenant acme --holder erin --name walk \
		--allow /roster.HolderService/Invalidate,/roster.CredentialService/Enrol,/roster.VouchService/Verify \
	| tr -d '\r\n' > /tmp/k && kubectl -n ${NS} create secret generic roster-walk-key --from-file=key=/tmp/k >/dev/null"
echo "   erin is ${sub}, and holds a key that may sign her out"

cat > "${work}/flow.yaml" <<EOF
# \`docker/flow.sh\` in the cluster: the protocol, with curl standing in for a
# product. What it checks that the two app walks cannot is the claims in the
# token, a second flow the issuer skips the form for, an \`Invalidate\` reaching
# the issuer, and the sign-out asked for with no hint.
apiVersion: batch/v1
kind: Job
metadata:
  name: roster-flow
spec:
  backoffLimit: 0
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: flow
          image: roster-walk:${CLUSTER}
          command: ["/usr/local/bin/flow.sh"]
          env:
            - { name: SEED_CUSTOMER, value: "acme" }
            - { name: SEED_USER, value: "erin" }
            - { name: SEED_PASSWORD, value: "correct horse battery staple" }
            - { name: LOGIN, value: "http://roster-login.roster.svc.cluster.local:8091" }
            - { name: ISSUER, value: "https://roster-issuer.roster.svc.cluster.local" }
            - { name: ADMIN, value: "http://roster-hydra:4445" }
            # roster's own HTTP port, which is how anything that is not gRPC
            # reaches it -- and the **data plane's** Service, which is called
            # roster-data here because the one called roster in a deployment is
            # the admin console's. Getting that wrong is a walk that gets all the way
            # to the claims and then cannot resolve a host.
            #
            # No backticks in this heredoc: it is unquoted, because it
            # interpolates the image tag and the subject, so a backtick is a
            # command substitution and the error it gives is *roster-data:
            # command not found* from the rig rather than anything about the walk.
            - { name: ROSTER, value: "http://roster-data:8081" }
            - { name: OAUTH_CLIENT, value: "product" }
            # A registered redirect of that client, because the issuer refuses
            # any other -- nothing fetches it, the walk reads the code out of
            # the redirect.
            - { name: CALLBACK, value: "https://roster-app.roster.svc.cluster.local/callback" }
            # And where a sign-out asks to come back to, which is the app's
            # **origin** and not its callback -- because that is what
            # examples/product asks for and therefore what the client registers.
            # Hydra refuses any other, in as many words, and that refusal is how
            # this walk found out that the two are different URLs.
            - { name: AFTER_LOGOUT, value: "https://roster-app.roster.svc.cluster.local" }
            - { name: EXPECT_SUB, value: "${sub}" }
            - { name: CONSENT, value: "skip" }
            - { name: CURL_CA_BUNDLE, value: /tls/ca.crt }
            - name: CLIENT_SECRET
              valueFrom: { secretKeyRef: { name: roster-product, key: client-secret } }
            - name: INVALIDATE_KEY
              valueFrom: { secretKeyRef: { name: roster-walk-key, key: key } }
          volumeMounts:
            - { name: tls, mountPath: /tls, readOnly: true }
      volumes:
        - name: tls
          secret:
            secretName: roster-hydra-tls
            items: [{ key: ca.crt, path: ca.crt }]
EOF
carry

kube "kubectl -n ${NS} delete job roster-flow --ignore-not-found >/dev/null 2>&1; kubectl -n ${NS} apply -f /w/flow.yaml >/dev/null"
if ! settled roster-flow; then
	kube "kubectl -n ${NS} logs job/roster-flow"
	echo "cluster: the protocol walk did not finish" >&2
	exit 1
fi
kube "kubectl -n ${NS} logs job/roster-flow"

# `docker/terminal.sh`, against the client the base ships for a terminal
# (`deploy/clients/cli.json`): the code grant back to a loopback port with PKCE
# and no secret, the device grant, a refresh, and the refresh token revoked. It
# is the one walk here of a **public** client, and the one place a client of
# loopback addresses is walked against a Hydra with no `--dev`, which refuses
# a redirect over plain http anywhere else.
cat > "${work}/terminal.yaml" <<EOF
# docker/terminal.sh in the cluster: a terminal's client, as shipped.
apiVersion: batch/v1
kind: Job
metadata:
  name: roster-terminal
spec:
  backoffLimit: 0
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: terminal
          image: roster-walk:${CLUSTER}
          command: ["/usr/local/bin/terminal.sh"]
          env:
            - { name: SEED_USER, value: "erin" }
            - { name: SEED_PASSWORD, value: "correct horse battery staple" }
            - { name: LOGIN, value: "http://roster-login.roster.svc.cluster.local:8091" }
            - { name: ISSUER, value: "https://roster-issuer.roster.svc.cluster.local" }
            - { name: ADMIN, value: "http://roster-hydra:4445" }
            - { name: TERMINAL_CLIENT, value: "cli" }
            - { name: EXPECT_SUB, value: "${sub}" }
            - { name: CURL_CA_BUNDLE, value: /tls/ca.crt }
          volumeMounts:
            - { name: tls, mountPath: /tls, readOnly: true }
      volumes:
        - name: tls
          secret:
            secretName: roster-hydra-tls
            items: [{ key: ca.crt, path: ca.crt }]
EOF
carry

kube "kubectl -n ${NS} delete job roster-terminal --ignore-not-found >/dev/null 2>&1; kubectl -n ${NS} apply -f /w/terminal.yaml >/dev/null"
if ! settled roster-terminal; then
	kube "kubectl -n ${NS} logs job/roster-terminal"
	echo "cluster: the terminal's walk did not finish" >&2
	exit 1
fi
kube "kubectl -n ${NS} logs job/roster-terminal"


# A second relying party is a second **declared** client, which is three files and
# not one: the document, the secret it names, and the `Host` row that says whose
# the name it redirects to is.
#
# That third file used to be `login.clients`, a line naming the client for a
# tenant. #36 replaced it: which tenant a flow is about comes from the redirect
# the authorization request named, so what has to be declared is the **name**
# rather than the client. Leaving it out is still one of the defects
# `roster login doctor` exists for -- it reads *no tenant answers at any of its
# redirect_uris* now instead of *no tenant claims it* -- so the rig does it the
# way a deployment does and the check gets to prove it.
cat > "${work}/deploy/clients/behind.json" <<'EOF'
{
  "client_id": "behind",
  "client_name": "the page a standard proxy sits in front of",
  "client_secret": "@SECRET@",
  "grant_types": ["authorization_code", "refresh_token"],
  "response_types": ["code"],
  "scope": "openid offline offline_access profile email",

  "token_endpoint_auth_method": "client_secret_basic",

  "redirect_uris": ["https://roster-proxy.roster.svc.cluster.local/oauth2/callback"],

  "post_logout_redirect_uris": []
}
EOF

python3 - "${work}/deploy/kustomization.yaml" "${work}/deploy/resources.yaml" "${work}/behind/kustomization.yaml" <<'PY'
import sys

ku, res, overlay = sys.argv[1], sys.argv[2], sys.argv[3]

# The generator has to know about the second file.
s = open(ku).read()
old = "      - clients/product.json"
assert old in s
open(ku, "w").write(s.replace(old, old + "\n      - clients/behind.json", 1))

# And acme has to claim the name that client redirects to, or the flow raised for
# it resolves to nobody. Declared here rather than written by hand, because a
# `Host` row is configuration and `resources:` is where this rig's configuration
# rows live.
s = open(res).read()
old = "    name: roster-product.roster.svc.cluster.local"
assert old in s, "resources.yaml no longer reads the way this rig expects"
open(res, "w").write(s.replace(old, old + """

  - kind: Host
    tenant: acme
    name: roster-proxy.roster.svc.cluster.local""", 1))

# The proxy joins the overlay, and the Job that registers clients needs the
# second secret mounted where it looks for it: `/secrets/<id>`. Volumes and mounts
# merge by name, so this adds one of each and restates nothing.
s = open(overlay).read()
s += """  - patch: |
      apiVersion: batch/v1
      kind: Job
      metadata:
        name: roster-hydra-clients
      spec:
        template:
          spec:
            containers:
              - name: apply
                volumeMounts:
                  - { name: behind, mountPath: /secrets/behind, readOnly: true }
            volumes:
              - name: behind
                secret: { secretName: roster-behind, items: [{ key: client-secret, path: client-secret }] }
"""
open(overlay, "w").write(s)
PY
carry

# The client is declared, so the clients Job needs the second secret mounted and
# acme needs to claim the name it redirects to. Both are files above; this is the
# sync.

# The second client, registered and then asked about -- and the `doctor` run is
# not a formality here: a client whose redirect no tenant answers at is the defect
# that reaches a person as *this login is not working*, and it is exactly the
# mistake a second relying party invites.
two=0
resync /w/behind || two=$?

[ "${two}" = "0" ] \
	|| { kube "kubectl -n ${NS} logs job/roster-hydra-clients"; kube "kubectl -n ${NS} logs job/roster-hydra-clients-check"; echo "cluster: the second client is not registered the way this stack needs (${two})" >&2; exit 1; }
# **And wait for the pod**, because declaring a client is a configuration change.
#
# `resources.yaml` is in the `roster` ConfigMap, whose name carries a hash of its
# contents -- so declaring the second name gives the Deployment a new pod template
# and a rollout. Two things have to happen on that rollout and both are the
# pod's: `serve` applies the new `Host` row, and -- for a tenant that had no
# name before -- the `login provision` init container nominates the Login App in
# it. Until both, a flow raised for the client resolves to a name that claims
# nobody, or to a tenant that nominated nobody for the key, and is refused.
#
# What that looks like from the walk is `the password was not accepted`, which is
# a sentence about the wrong thing; it cost a CI run, where everything is slower
# than on a desk and the race actually lands.
kube -t 330 "kubectl -n ${NS} rollout status deploy/roster --timeout=300s >/dev/null"
renominated
echo "   a second relying party is declared, registered and claimed"

cat > "${work}/behind.yaml" <<EOF
# \`docker/behind.sh\` in the cluster: a page with \`oauth2-proxy\` in front,
# which is the shape half of a deployment's apps are in and the one our own code
# cannot speak for.
apiVersion: batch/v1
kind: Job
metadata:
  name: roster-behind-walk
spec:
  backoffLimit: 0
  template:
    spec:
      restartPolicy: Never
      containers:
        - name: walk
          image: roster-walk:${CLUSTER}
          command: ["/usr/local/bin/behind.sh"]
          env:
            - { name: PROXY, value: "https://roster-proxy.roster.svc.cluster.local" }
            - { name: LOGIN, value: "http://roster-login.roster.svc.cluster.local:8091" }
            - { name: ISSUER, value: "https://roster-issuer.roster.svc.cluster.local" }
            - { name: CLIENT, value: "behind" }
            - { name: SEED_USER, value: "erin" }
            - { name: SEED_PASSWORD, value: "correct horse battery staple" }
            - { name: CURL_CA_BUNDLE, value: /tls/ca.crt }
          volumeMounts:
            - { name: tls, mountPath: /tls, readOnly: true }
      volumes:
        - name: tls
          secret:
            secretName: roster-hydra-tls
            items: [{ key: ca.crt, path: ca.crt }]
EOF
carry

kube "kubectl -n ${NS} delete job roster-behind-walk --ignore-not-found >/dev/null 2>&1; kubectl -n ${NS} apply -f /w/behind.yaml >/dev/null"
if ! settled roster-behind-walk; then
	kube "kubectl -n ${NS} logs job/roster-behind-walk"
	# And what the two things in the path have to say, because a walk that fails
	# at a proxy is a walk whose own output is one line about a header.
	echo "--- the proxy"
	kube "kubectl -n ${NS} logs deploy/roster-behind --tail=40" || true
	echo "--- the terminator"
	kube "kubectl -n ${NS} logs deploy/roster-edge --tail=20" || true
	echo "cluster: somebody else's relying party did not get round the loop" >&2
	exit 1
fi
kube "kubectl -n ${NS} logs job/roster-behind-walk"

echo
echo "cluster: ok"
