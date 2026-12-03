#!/usr/bin/env bash
# webui.sh — build the web UI and copy it into internal/webui/dist/ so a local
# `go build` embeds the real UI. The copy is gitignored (only .gitkeep is kept).
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
(cd web && npm ci --no-audit --no-fund && npm run build)
find internal/webui/dist -mindepth 1 ! -name .gitkeep -delete
cp -a web/build/. internal/webui/dist/
echo "webui: internal/webui/dist updated"
