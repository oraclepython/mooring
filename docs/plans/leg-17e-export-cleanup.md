# Leg 17e: Export and clean-up — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** planned 2026-12-18 (Dan's go covers build, merge, deploy).

**Goal:** list pages export their filtered selection as CSV and as dhcpd.conf blocks; the leases
debounce and safety net become Mooring options; Operations and Monitoring pages live under their
areas' URLs; `/v1` is retired in favour of `/api/v1`.
Notes (rulings): `docs/design/leg-17e-export-cleanup.md`.

Branch `leg/17e-export-cleanup` from `main` after 17d is merged (17d's `captureWriter` is used).
Briefs: `.superpowers/sdd/leg-17e-export-cleanup/task-N-brief.md`. Gate after every task.

## Task 1 — export (`internal/api`)
- [ ] `GET /v1/<list>/export?format=csv|conf` for 11 lists via the list handlers (rulings 1–3); CSV with formula guard; conf cut from the masked render. OpenAPI, `npm run gen:api`.
      Commit `api: export list selections as csv and conf (leg 17e)`.

## Task 2 — leases settings (`internal/store`, `internal/api`, `internal/leasewatch`)
- [ ] `leases_debounce_ms`, `leases_safety_net_seconds` (migration 0017, settings fields, env seed); `settings` in the `PUT /v1/leases` answer; `mooring-leases` applies it (ruling 4).
      Commit `leases: debounce and safety net as Mooring options (leg 17e)`.

## Task 3 — retire `/v1` (`internal/api`, `internal/leasewatch`, `cmd/mooring-api`, docs, scripts)
- [ ] 410 `api_moved` for direct `/v1`; `MOORING_LEGACY_V1`; push.go, healthcheck, moor.sh, SKILL.md files, deploy/README.md, postman, cmd tests on `/api/v1` (ruling 6).
      Commit `api: retire /v1 in favour of /api/v1 (leg 17e)`.

## Task 4 — web URL moves (`web/src/routes`, `web/src/lib`)
- [ ] Pages under `/operations/*`, `/monitoring/*`, `/config/comments`; redirect stubs; areas and every internal link (ruling 5). vitest.
      Commit `web: operations and monitoring pages under their areas (leg 17e)`.

## Task 5 — web export and leases settings (`web/src`)
- [ ] Export links on the 11 list pages through `ListPage`; two fields in Settings › Mooring › Drift & deploy. vitest.
      Commit `web: export menu and leases settings (leg 17e)`.

## Task 6 — e2e (`deploy/e2e`, `web/e2e`)
- [ ] Every e2e caller on `/api/v1`; `/v1` answers 410; export csv/conf through the proxy; leases settings reach `mooring-leases`; Playwright: moved URLs, export link.
      Commit `e2e: export, /api/v1 only, moved pages (leg 17e)`.

## Task 7 — controller
- [ ] Whole-branch review (sonnet), fixes, gate green, `TestEndToEndWebUI` green; grep: no `/v1` caller left outside `internal/api` routes and docs history; notes §4 results; PR, merge; ns10: check `.env.leases` (ruling 7), backup, all three images together via `mooring-deploy`; tracking (B-166); checkpoint.
