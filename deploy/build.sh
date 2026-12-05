#!/usr/bin/env bash
# Build mooring-api, mooring-helper and mooring-leases, each tagged
# :<git describe>, from the repository root. The last six output lines are,
# in order, the api, helper and leases tags, then the api, helper and leases
# image IDs. A -dirty tree is refused unless
# MOORING_ALLOW_DIRTY=1.
set -euo pipefail
cd "$(dirname "$0")/.."
export DOCKER_CONTEXT="${DOCKER_CONTEXT:-default}"
version="$(git describe --tags --always --dirty)"
if [[ "$version" == *-dirty && "${MOORING_ALLOW_DIRTY:-}" != "1" ]]; then
  echo "refusing to build a dirty tree ($version); commit or set MOORING_ALLOW_DIRTY=1" >&2
  exit 1
fi
revision="$(git rev-parse HEAD)"
ctx="$(mktemp)"
trap 'rm -f "$ctx"' EXIT
deploy/context.sh > "$ctx"
tags=()
for name in mooring-api helper leases; do
  img="mooring-${name#mooring-}"
  tag="${img}:${version}"
  docker build -f deploy/Dockerfile --target "$name" \
    --build-arg "VERSION=${version}" --build-arg "REVISION=${revision}" \
    -t "$tag" - < "$ctx" >&2
  tags+=("$tag")
done
# Output order: the three tags (api, helper, leases), then the three IDs.
printf '%s\n' "${tags[@]}"
for tag in "${tags[@]}"; do docker image inspect -f '{{.Id}}' "$tag"; done
