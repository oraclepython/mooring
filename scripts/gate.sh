#!/usr/bin/env bash
# gate.sh — Mooring's pre-commit gate. Quiet on success: one line per step.
#
#   scripts/gate.sh          tracking (docs indexes vs item files), gofmt,
#                            vet, staticcheck, test, static build;
#                            plus the pinned-dhcpd run (internal/conf and
#                            internal/dhcpevent) when internal/conf,
#                            internal/dhcpevent, internal/helperproto or
#                            testdata/corpus differ from main or the tree
#   scripts/gate.sh --dhcpd  always run the pinned-dhcpd step (conf run and
#                            the real-Docker follower test; needs the socket)
#   scripts/gate.sh --no-dhcpd  never run it
#   scripts/gate.sh --web    always run the web step (npm ci, gen:api drift,
#                            check, test, build); auto when web/ or
#                            internal/api/openapi.json differ from main
#   scripts/gate.sh --no-web never run it
# Flags combine, in any order.
#
# Exits non-zero at the first failing step and prints that step's output.
# Never reads template/ and never contacts ns10.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

dhcpd=auto
web=auto
for arg in "$@"; do
	case "$arg" in
	--dhcpd) dhcpd=yes ;;
	--no-dhcpd) dhcpd=no ;;
	--web) web=yes ;;
	--no-web) web=no ;;
	*) echo "usage: scripts/gate.sh [--dhcpd|--no-dhcpd] [--web|--no-web]" >&2; exit 2 ;;
	esac
done

out=$(mktemp); schema=$(mktemp); trap 'rm -f "$out" "$schema"' EXIT
step() {
	local name=$1; shift
	if "$@" >"$out" 2>&1; then
		echo "ok    $name"
	else
		echo "FAIL  $name"; grep -v '^ok \|no test files' "$out" | tail -60; exit 1
	fi
}
fmtcheck() { local f; f=$(gofmt -l .); [ -z "$f" ] || { echo "$f"; return 1; }; }

step tracking scripts/check-tracking.py
step gofmt fmtcheck
step vet go vet ./...
step staticcheck go tool staticcheck ./...
step test go test -timeout 30m ./... # internal/api alone can pass the default 10 minutes
step build env CGO_ENABLED=0 go build ./...

base=$(git merge-base HEAD main 2>/dev/null || echo HEAD)
changed=$(git diff --name-only "$base"; git ls-files --others --exclude-standard)

webstep() {
	(
		cd web
		npm ci --no-audit --no-fund &&
			cp src/lib/api/schema.d.ts "$schema" &&
			npm run gen:api &&
			{ cmp -s "$schema" src/lib/api/schema.d.ts || {
				echo "web/src/lib/api/schema.d.ts did not match internal/api/openapi.json; it was regenerated just now: check and commit it"
				false
			}; } &&
			npm run check &&
			npm run test &&
			npm run build
	)
}
if [ "$web" = auto ]; then
	if grep -qE '^(web/|internal/api/openapi\.json$)' <<<"$changed"; then web=yes; else web=no; fi
fi
if [ "$web" = yes ]; then
	step web webstep
else
	echo "skip  web (no web change)"
fi

if [ "$dhcpd" = auto ]; then
	if grep -qE '^(internal/(conf|dhcpevent|helperproto)/|testdata/corpus/)' <<<"$changed"; then
		dhcpd=yes
	else
		dhcpd=no
	fi
fi
if [ "$dhcpd" = yes ]; then
	step dhcpd env MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/... ./internal/dhcpevent/...
else
	echo "skip  dhcpd (no internal/conf, dhcpevent or helperproto change)"
fi
echo "gate: green"
