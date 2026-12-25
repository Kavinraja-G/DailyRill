#!/usr/bin/env bash
# Tests the manifests on a throwaway cluster. Needs docker, kubectl and kind.
# It uses a kubeconfig of its own, so it cannot touch any other cluster.
set -euo pipefail
cd "$(dirname "$0")/../../.."
work=$(mktemp -d)
export KUBECONFIG=$work/kubeconfig
cluster=dailyrill-test
cp -R deploy/kubernetes "$work/k" # so that editing the files does not disturb a running test
trap 'kind delete cluster -q --name "$cluster"; rm -rf "$work"' EXIT

# Both variants run at the same time, each in a namespace of its own.
step() { echo "== $variant: $*"; }
k() { kubectl -n "$variant" "$@"; }
fail() {
	echo "FAILED: $variant: $*"
	k get pods -o wide || true
	k logs -l app.kubernetes.io/name=dailyrill --tail=20 --prefix || true
	exit 1
}
# apply <version>
apply() { kubectl kustomize "$work/k/$variant" | sed "s#image: ghcr.io/.*#image: dailyrill:$1#" | k apply -f - >/dev/null; }
rolled_out() { k rollout status deployment/dailyrill --timeout=120s >/dev/null; }
# call <method> <path> [body]: a request from inside the cluster
call() { k exec client -- curl -s -m 10 -X "$1" "http://dailyrill$2" ${3:+-d "$3"}; }
# eventually <text> <command...>: until the command prints the text, for 20 seconds
eventually() {
	local want=$1 end=$((SECONDS + 20)) got
	shift
	while got=$("$@" 2>/dev/null || true); [[ $got != *"$want"* ]]; do
		[ $SECONDS -lt $end ] || return 1
		sleep 1
	done
}
sent() { k logs client | grep -c '^request' || true; }
leaders() { k logs -l app.kubernetes.io/name=dailyrill --tail=-1 | grep -c "this server fetches the feeds" || true; }
# move_data: exports everything and imports it again, which needs a place to write
move_data() {
	k exec client -- sh -c "cd /tmp && curl -s -o /dev/null -c jar -d '$account' http://dailyrill/api/v1/session &&
		curl -sf -b jar -o data.zip http://dailyrill/api/v1/me/data &&
		curl -s -b jar --data-binary @data.zip http://dailyrill/api/v1/me/data" | grep -q '"done"'
}
account='{"username":"root","password":"a long password"}'

test_postgres() {
	variant=postgres
	step "start"
	k apply -f "$work/k/test/postgres.yaml" >/dev/null
	k create secret generic dailyrill --from-literal=database-url='postgres://postgres:test@db/postgres?sslmode=disable' >/dev/null
	k rollout status statefulset/db --timeout=120s >/dev/null
	apply v1
	rolled_out || fail "did not start"
	k apply -f "$work/k/test/client.yaml" >/dev/null
	k wait --for=condition=Ready pod/client --timeout=90s >/dev/null
	eventually '"is_admin":true' call POST /api/v1/setup "$account" || fail "setup"

	step "update while requests keep coming"
	local before
	before=$(sent)
	apply v2
	rolled_out || fail "the update got stuck"
	sleep 10 # the old copies are stopping
	call GET /api/v1/status | grep -q '"version":"v2"' || fail "still the old version"
	local during=$(($(sent) - before))
	if k logs client | grep failed; then fail "requests failed during the update"; fi
	[ "$during" -ge 100 ] || fail "only $during requests, too few to tell"
	step "$during requests during the update, none failed"
	eventually 1 leaders || fail "$(leaders) leaders"

	step "the database is away for a minute"
	k scale statefulset/db --replicas=0 >/dev/null
	sleep 60
	[ "$(k get deployment dailyrill -o jsonpath='{.status.readyReplicas}')" = "" ] || fail "ready without a database"
	k scale statefulset/db --replicas=1 >/dev/null
	k rollout status statefulset/db --timeout=90s >/dev/null
	k wait --for=condition=Ready pod -l app.kubernetes.io/name=dailyrill --timeout=60s >/dev/null || fail "did not recover"
	local restarts
	restarts=$(k get pods -l app.kubernetes.io/name=dailyrill -o jsonpath='{.items[*].status.containerStatuses[*].restartCount}')
	[ "$restarts" = "0 0" ] || fail "restarts: $restarts"
	eventually '"username":"root"' call POST /api/v1/session "$account" || fail "login after the outage"
	move_data || fail "importing a file"
	step "passed"
}

test_sqlite() {
	variant=sqlite
	step "start"
	apply v1
	k apply -f "$work/k/test/client.yaml" >/dev/null
	rolled_out || fail "did not start"
	k wait --for=condition=Ready pod/client --timeout=90s >/dev/null
	eventually '"is_admin":true' call POST /api/v1/setup "$account" || fail "setup"
	step "update"
	apply v2
	rolled_out || fail "the update got stuck"
	eventually '"version":"v2"' call GET /api/v1/status || fail "still the old version"
	call GET /api/v1/status | grep -q '"setup_required":false' || fail "the data is gone"
	move_data || fail "importing a file"
	step "passed"
}

echo "== building two versions and creating a cluster"
docker build -q -t dailyrill:v1 --build-arg VERSION=v1 . >/dev/null
docker build -q -t dailyrill:v2 --build-arg VERSION=v2 . >/dev/null
kind create cluster -q --name "$cluster" --wait 90s
kind load docker-image -q --name "$cluster" dailyrill:v1 dailyrill:v2
kubectl create namespace postgres >/dev/null
kubectl create namespace sqlite >/dev/null

(test_postgres) &
postgres=$!
(test_sqlite) &
sqlite=$!
ok=true
wait $postgres || ok=false
wait $sqlite || ok=false
$ok || { echo "FAILED"; exit 1; }
echo "All good."
