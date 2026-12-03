# Leg 10b: front-end shell, draft and deploy flow, global settings

Status: planned 2026-12-03. Branch `leg/10b-frontend-shell` (from main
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

## 4. Progress (checkpoint 2026-12-03, usage limit)

| Task | State |
| --- | --- |
| 1 batch step summaries | done c42722f..8a65471 (1 fix round: Batch results documented) |
| 2 web scaffold, build, embed, CSP | done ..8a466b7 (Kit 3.4.1, no svelte.config.js, TS 6 + override; node 24.23.0; CSP hash verified on a real build) |
| 3 shell, theme, draft bar, login | done ..1f8a81a (1 fix round: Draft schema documented; app.html inline style removed) |
| 4 diff/test/deploy/deployments/drift | dispatched (sonnet), base 1f8a81a — check `git log` for its commit; verify (gate --web, diff) before Task 5 |
| 5 global page | brief ready: `.superpowers/sdd/leg-10b-frontend-shell/task-5-brief.md` (global parameters are statements; see its controller context) |
| 6 e2e + docs | not started; e2e option to set: `domain-name` (absent from the fixture's global scope) |

Then: whole-branch sonnet review, checkpoint. Ledger: `.superpowers/sdd/leg-10b-frontend-shell/progress.md`.

## 5. Results

(Filled in at the checkpoint.)
