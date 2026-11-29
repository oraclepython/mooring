#!/usr/bin/env bash
# Build mooring-api:<git describe> from the repository root. The last two
# output lines are the tag and the image ID. A -dirty tree is refused unless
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
tag="mooring-api:${version}"
deploy/context.sh | docker build -f deploy/Dockerfile \
  --build-arg "VERSION=${version}" --build-arg "REVISION=${revision}" \
  -t "$tag" - >&2
echo "$tag"
docker image inspect -f '{{.Id}}' "$tag"
