# Leg 17d: Operations and monitoring — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** planned 2026-12-18 (Dan's go covers build, merge, deploy).

**Goal:** long operations answer at once and report their steps and result over the event
stream; every dhcpd log line is visible live; the header shows the server's FQDN.
Notes (rulings): `docs/design/leg-17d-operations-monitoring.md`.

Briefs: `.superpowers/sdd/leg-17d-operations-monitoring/task-N-brief.md`. Gate after every task.

## Task 1 — pipeline and deploy steps (`internal/deploy`, `internal/draft`)
- [ ] `Deployer.OnStep` (ruling 4); `Pipeline.BeginDeploy/BeginRestore` + `Run.Wait`; `Deploy`/`Restore` built on them (ruling 3); `record` step; `Restart` reports `restart`/`wait-ready`.
- [ ] Tests: step order for applied, test-failed, restored; Begin returns before install ends; flag held until Wait.
      Commit `draft: begin/wait deployments and step reports (leg 17d)`.

## Task 2 — async API (`internal/api`)
- [ ] `Prefer: respond-async` on deploy/restore/restart (rulings 1, 2, 5, 7); operations ring; SSE `deploy-step`/`deploy-result`; `steps` on `GET /v1/deployments/{id}`; `GET /v1/dhcpd/restarts/{id}`; first-ACK (ruling 6). OpenAPI.
      Commit `api: asynchronous deploy, restore and restart (leg 17d)`.

## Task 3 — helper raw log (`internal/dhcpevent`, `cmd/mooring-helper`)
- [ ] `Follower.OnLine`; log ring + `op: log` stream on the events server (ruling 8).
      Commit `helper: stream every dhcpd log line (leg 17d)`.

## Task 4 — API log and instance (`internal/logsub` new, `internal/api`, `cmd/mooring-api`)
- [ ] log subscriber, ring, SSE `log-line`, `GET /v1/log` (ruling 9); `GET /v1/instance` + SSE `instance` (ruling 10). OpenAPI, `npm run gen:api`.
      Commit `api: live log and instance (leg 17d)`.

## Task 5 — web (`web/src`)
- [ ] Deploy console, restart via 202, `/monitoring/log`, `/operations/revisions`, header FQDN, area tabs (ruling 11). vitest.
      Commit `web: deploy console, live log, revisions, FQDN (leg 17d)`.

## Task 6 — e2e
- [ ] `deploy/e2e`: nginx 30 s timeout, 202 + result through the proxy; Playwright deploy console (ruling 12).
      Commit `e2e: deploy console and async deploy behind a proxy (leg 17d)`.

## Task 7 — controller
- [ ] Whole-branch review (sonnet), fixes, gate green, `TestEndToEndWebUI` green; PR, merge; ns10 deploy via `mooring-deploy` (backup first; compose unchanged unless a task says otherwise); tracking; checkpoint.
