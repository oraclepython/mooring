# Leg 17a: UI redesign foundation — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Goal:** Mooring serves its API at `/api/v1`, works behind a reverse proxy on two
hostnames, pages and filters the Network lists in the backend, and the UI gets the new
shell (area bar, tab rows, Overview) with the Network lists on the page object.
Notes: `docs/design/leg-17a-ui-foundation.md`. Design: `docs/design/2026-12-12-ui-redesign-design.md`.

Each task has a full brief in `.superpowers/sdd/leg-17a/task-N-brief.md` (scratch); the
summary here is the record.

## Task 1 — `/api/v1`, allowed origins, trusted proxies (`internal/api`, `deploy/README.md`)
- [x] `/api/v1/...` rewritten to `/v1/...` at the top of `ServeHTTP`; other `/api/...` → 404 problem.
- [x] `MOORING_ALLOWED_ORIGINS` (list of origins) accepted by the CSRF/login origin check.
- [x] `MOORING_TRUSTED_PROXIES` (CIDRs): forwarded proto/host for the origin comparison,
      `X-Forwarded-For` for the 401 aggregate's address.
- [x] Tests first; OpenAPI note; README section. Commit `api: /api/v1 root, allowed origins, trusted proxies (leg 17a)`.

## Task 2 — page object on the Network lists (`internal/api`, `web` schema)
- [x] `internal/api/page.go`: `parsePage`, `applyPage`, `matchQ`, `ipKey`.
- [x] reservations, subnets, pools, shared networks, leases: `limit`/`offset`, filters
      (`q`, `subnet`, leases `state`), stable order, `page` object (additive).
- [x] OpenAPI parameters and `Page` schema; `npm run gen:api`.
      Commit `api: page object, filters and order on the Network lists (leg 17a)`.

## Task 3 — shell, components, Overview, `/api` root (`web/`)
- [x] `client.ts` base `/api`; dev proxy; hand-built URLs prefixed.
- [x] `areas.ts`, `AreaBar`, `AreaTabs`, `Tabs`, `DataTable`, `Pager`, `FilterBar`,
      `StatusChip`, `Card`, `listquery.ts`; Sidebar removed.
- [x] Overview at `/` (4 GETs + stores). Commit `web: area bar, tab rows, shared list components, Overview, /api root (leg 17a)`.

## Task 4 — Network lists (`web/`)
- [x] `/network/{reservations,subnets,pools,leases,shared-networks}` on the page object with
      FilterBar (Apply/Reset, chips, URL query) and Pager; old list URLs redirect; links updated.
      Commit `web: Network area lists on the page object (leg 17a)`.

## Task 5 — compose, proxy e2e, Playwright (`deploy/`, `web/e2e`)
- [x] `deploy/compose.yml` passes the two new variables (empty default).
- [x] `TestEndToEndProxy` (in-test reverse proxy, two hostnames: health, login, write,
      foreign origin refused, paged list, SSE, UI).
- [x] Playwright specs for the new shell; `network.spec.ts`.
      Commit `e2e: proxy on two hostnames; specs for the new shell and Network lists (leg 17a)`.

## Task 6 — controller
- [x] Whole-branch review (sonnet), fixes, gate green, e2e green.
- [ ] PR, merge (Dan's go of 2026-12-12), deploy to ns10 with `mooring-deploy` (backup first,
      verify health, UI, `/api/v1/health`, `/v1/health`, mooring-leases pushes still accepted).
- [ ] Tracking records: N11 17a done; leg notes results.
