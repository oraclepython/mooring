# Leg 10b: front-end shell, draft and deploy flow, global settings

Status: **built 2026-12-03**, awaiting Dan's review and merge go. Branch `leg/10b-frontend-shell` (from main
f31c7bb). One leg for all of it (Dan, 2026-12-03: no 10b-1/10b-2 split).
Spec: [`2026-12-03-frontend-design.md`](2026-12-03-frontend-design.md) §4.5,
§5 (look settled with Dan, §5.2), §6.
Plan: [`../plans/leg-10b-frontend-shell.md`](../plans/leg-10b-frontend-shell.md).

## 1. Scope

- Backend: batch step summaries (design §4.5).
- `web/`: SvelteKit SPA, typed API client, build wired into the gate, the
  Dockerfile and `go:embed`.
- Shell: A · Console look (light/dark + toggle), header with the draft bar,
  sidebar, login/logout, session-expiry overlay.
- Pages: draft diff, test, discard, deploy confirmation + result,
  deployments (list, detail, restore), drift + reconcile, global settings
  (parameters, options, statements; Apply to draft).
- Acceptance: a Playwright run inside the container e2e harness (local
  isc-dhcpd, never ns10): log in, change a global option, diff, test,
  deploy, see it in Deployments.
- Out of scope (10c/10d): every other region, the batch page and "Add to
  batch" buttons, free grid. Deploying to ns10 (B-079, Dan: once the front
  end is usable).

## 2. Rulings (Claude's calls, made while planning)

| ID | Ruling | Why | Cost if wrong |
| --- | --- | --- | --- |
| 10b-1 | Fix found while planning: the image build is broken since 10a — `deploy/Dockerfile`'s ctxcheck allow-list refuses `internal/webui/dist/index.html`. 10b reworks the embed so the build never needs that file (10b-2) and updates the allow-list for `web/` | `deploy/build.sh` must work before any deploy | none |
| 10b-2 | `internal/webui/dist/` is fully gitignored except `.gitkeep`; the placeholder moves to `internal/webui/placeholder.html` (tracked, embedded separately) and is served when `dist/index.html` is absent | builds copy into `dist/` without dirtying tracked files | small rework of 10a's Task 5 |
| 10b-3 | SvelteKit's SPA fallback page has an inline bootstrap script; `webui` computes the SHA-256 of each inline `<script>` in `index.html` at start-up and serves `script-src 'self' 'sha256-…'`; everything else stays `default-src 'self'; frame-ancestors 'none'` | keeps the approved SvelteKit choice and a strict CSP without `unsafe-inline` | a few lines of Go |
| 10b-4 | A batch's stored change summary is its step summaries joined with `"; "`; each `results[i]` gains `summary` | design §4.5 | none |
| 10b-5 | Node 24 LTS (laptop has 24.20.0), pinned in `web/.nvmrc` and by digest in the Dockerfile's new `web` stage | design §5.1 | a bump later |
| 10b-6 | Dev server: Vite proxies `/v1` to a local `mooring-api` (`MOORING_DEV_API`, default `https://127.0.0.1:18443`), `secure: false`, and rewrites `Origin` to the target so the CSRF check passes; documented in `web/README.md` | developer convenience only; production is same-origin | none |
| 10b-7 | The generated `web/src/lib/api/schema.d.ts` is committed; the gate regenerates it and fails on a difference | keeps the client honest against `openapi.json` | none |
| 10b-8 | Playwright acceptance runs from a Go test in `deploy/e2e` (`TestEndToEndWebUI`, behind `MOORING_E2E=1`) that starts the existing container stack and runs `npx playwright test` with the URL and token in the environment | reuses the proven e2e harness and its local isc-dhcpd | none |
| 10b-9 | In 10b, forms offer **Apply to draft** only; **Add to batch** arrives with the batch page in 10c | the batch page is 10c's | none |

## 3. Acceptance

- `scripts/gate.sh` green, including its new web step (install, generated
  types up to date, `svelte-check`, `vitest`, build).
- `deploy/build.sh` builds both images with the real UI embedded.
- `MOORING_E2E=1 go test ./deploy/e2e -run WebUI` passes.

## 4. Progress

Done; see §5. Ledger (scratch): `.superpowers/sdd/leg-10b-frontend-shell/`.

## 5. Results (built 2026-12-03)

| Task | Commits | Built |
| --- | --- | --- |
| 1 | c42722f..8a65471 | batch `results[i].summary`, stored change = summaries joined `"; "`; fix round: `BatchResult` documented |
| 2 | ..8a466b7 | `web/` SvelteKit 3.4.1 (config in `vite.config.ts`; TS 6 + override), typed client, gate `--web` step, Dockerfile `web` stage (node 24.23.0, digest pinned), `internal/webui/placeholder.html` + gitignored `dist/`, CSP hashes inline scripts |
| 3 | ..1f8a81a | theme tokens light/dark + toggle, header, draft bar, sidebar, login page, 401 overlay; fix round: `Draft` schema documented |
| 4 | ..5eb0441 | diff, test, deploy (confirm + result), deployments + restore, drift + reconcile; fix round: `Diff` = text + semantic, `ReconcileResult` |
| 5 | ..f350827 | global page (options, statements, read-only other); fix round: `WriteResult` on all 83 write responses, `Effect`/`Finding` components, warnings/effects shown, Reload on 412 |
| 6 | ..5f4619d | Playwright `shell.spec.ts` run by `TestEndToEndWebUI` (local isc-dhcpd), README §13; fix round: lost deploy answer reported, Deploy waits for its test, no inline styles + guards |
| fix wave | 5f4619d..04edd26 | review: open redirect in `?next=`, draft bar refresh after discard/reconcile/deploy/restore, link colours, login network error, deploy/restore Back after a failure, CSP `base-uri`/`form-action`, ASCII-safe script scan, Dockerfile tidy |

Acceptance met: gate green with the web step; `deploy/build.sh` builds with the UI; `MOORING_E2E=1 go test ./deploy/e2e -run WebUI` passes. Whole-branch review (sonnet): ready with fixes, C0 I3 M8; I1–I3 and six minors fixed, M3/M6 to the backlog.

## 6. Notes for later legs

- **10c** must give the batch answer the write fields (`allOf [Batch, WriteResult]`); the batch page needs them.
- The OpenAPI spec disagreed with real answers four times this leg (Batch results, Draft, Diff, writes). Each now has a response-matching test; a general "every answer ⊆ its schema" test is backlog B-083. Implementers report spec gaps instead of working around them.
- Kit 3: no `svelte.config.js`, no `$lib` alias (relative imports), TypeScript 6.
- The UI never adds inline styles (guard test); SvelteKit's route announcer still logs one CSP message (B-080).
- e2e: Chromium on the Docker bridge aborts the deploy POST during dhcpd's restart (`ERR_NETWORK_CHANGED`); the spec sends that POST from Node via `page.route`. Real browsers that lose the answer get the "may or may not have run" message.
- Deploying to ns10 waits for 10c (Dan, B-079).

## 7. Decision log

1. Plan, 2026-12-03, Claude's call: rulings 10b-1 to 10b-9 (§2).
2. Build, Claude's call: SvelteKit config in `vite.config.ts` (Kit 3 refuses `svelte.config.js`); TypeScript 6 with an npm override for openapi-typescript's peer range.
3. Build, Claude's call: spec gaps are fixed in `openapi.json` with a response-matching test, never worked around in the UI.
4. Build, Claude's call: global "parameters" are statements (no separate object); the page has options, statements and read-only other items.
5. Build, Claude's call: the batch schema's write fields move to 10c.
6. Build, Claude's call: Deploy now is disabled until the page's own validate answers ok; a lost answer locks the button and points to Deployments.
7. Build, Claude's call: the e2e `page.route` workaround for `ERR_NETWORK_CHANGED` (test rig only).
8. Review, Claude's call: fix wave scope (I1–I3, M1, M2, M4, M5, M7, M8); M3, M6 to the backlog (B-081, B-082).
9. 2026-12-03, Dan: deploy to ns10 after 10c, not after 10b.

