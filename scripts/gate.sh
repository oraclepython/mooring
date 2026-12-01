#!/usr/bin/env bash
# gate.sh — Mooring's pre-commit gate. Quiet on success: one line per step.
#
#   scripts/gate.sh          gofmt, vet, staticcheck, test, static build;
#                            plus the pinned-dhcpd conf run when internal/conf
#                            or testdata/corpus differ from main or the tree
#   scripts/gate.sh --dhcpd  always run the pinned-dhcpd conf run
#   scripts/gate.sh --no-dhcpd  never run it
#
# Exits non-zero at the first failing step and prints that step's output.
# Never reads template/ and never contacts ns10.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

dhcpd=auto
case "${1:-}" in
--dhcpd) dhcpd=yes ;;
--no-dhcpd) dhcpd=no ;;
"") ;;
*) echo "usage: scripts/gate.sh [--dhcpd|--no-dhcpd]" >&2; exit 2 ;;
esac

out=$(mktemp); trap 'rm -f "$out"' EXIT
step() {
	local name=$1; shift
	if "$@" >"$out" 2>&1; then
		echo "ok    $name"
	else
		echo "FAIL  $name"; grep -v '^ok \|no test files' "$out" | tail -60; exit 1
	fi
}
fmtcheck() { local f; f=$(gofmt -l .); [ -z "$f" ] || { echo "$f"; return 1; }; }

step gofmt fmtcheck
step vet go vet ./...
step staticcheck go tool staticcheck ./...
step test go test ./...
step build env CGO_ENABLED=0 go build ./...

if [ "$dhcpd" = auto ]; then
	base=$(git merge-base HEAD main 2>/dev/null || echo HEAD)
	changed=$(git diff --name-only "$base"; git ls-files --others --exclude-standard)
	if grep -qE '^(internal/conf/|testdata/corpus/)' <<<"$changed"; then
		dhcpd=yes
	else
		dhcpd=no
	fi
fi
if [ "$dhcpd" = yes ]; then
	step dhcpd env MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/...
else
	echo "skip  dhcpd (no internal/conf change)"
fi
echo "gate: green"
