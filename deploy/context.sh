#!/usr/bin/env bash
# Write the docker build context to stdout as a tar: tracked files only
# (go.mod, go.sum, cmd/, internal/, web/) plus the Dockerfile. Untracked and ignored
# files (template/, databases, tokens) can never enter it. Modified tracked
# files carry their working-tree content.
set -euo pipefail
cd "$(dirname "$0")/.."
git ls-files -z -- go.mod go.sum cmd internal web deploy/Dockerfile | tar --null -T - -cf -
