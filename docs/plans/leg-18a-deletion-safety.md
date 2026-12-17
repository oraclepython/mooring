# Leg 18a: Deletion safety — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** tasks 1–4 and the final review done 2026-12-17; PR open, merge and ns10 deploy on Dan's go (before 2026-12-27). Results in the leg notes §4.

**Goal:** automatic deletion on ns10 (on, 15 days, first due about 2026-12-27) is safe: no pass
before the outage record, no false failures (shutdown, ETag race), one bad host never blocks
the rest, a staged deletion survives a restart, a lost ACK holds deletion, outages stay
bounded, and a no-op settings save logs nothing.
Notes (rulings): `docs/design/leg-18a-deletion-safety.md`. Backlog: B-162, B-159 (deletion
path), B-160.

Each task gets a full brief in `.superpowers/sdd/leg-18a-deletion-safety/task-N-brief.md`
(scratch); the summary here is the record. Gate: `scripts/gate.sh` → `gate: green` after
every task.

## Task 1 — store (`internal/store`)
- [x] ent schema `LifecycleStaged` (one row: `etag`, `ids`, `names`, `reasons` JSON, `days`,
      `staged_at`); `LifecycleStagedGet/Put/Clear` copying `LifecycleSettingsGet/Put`
      (`internal/store/lifecycle.go:346-420`); `Store` interface (ruling 5).
- [x] `OutageCompact(ctx, before)`: closed outages ended before `before` merged per UTC month,
      reason `compacted`, one transaction, returns rows removed (ruling 8).
- [x] Tests: staged round-trip, get with no row, clear; compaction merges two outages of one
      month into `[first start, last end]`, leaves other months, open outages and outages after
      `before` alone, is idempotent. Commit `store: staged deletion row, outage compaction (leg 18a)`.

## Task 2 — settings and start (`internal/api`, `cmd/mooring-api`)
- [x] B-162 no-op PATCH (ruling 1) in `handleLifecycleSettingsPatch` (`lifecycle_settings.go:231`).
- [x] `lifecycleEffect` and `lifecycleStart` use `s.clock()` (ruling 7).
- [x] Start race (ruling 2): `watchReady` set in `LifecycleStart`, checked in `Engine.pass`
      (`lifecycle_engine.go:110`); `main.go:546` `engine.Run` moved after `LifecycleSeed` (`:583`).
- [x] `pruneLifecycle` (`lifecycle_record.go:238`) calls `OutageCompact` for the kept range (ruling 8).
- [x] Tests: equal PATCH → same ETag, no history row, no notification, no event; a pass before
      `LifecycleStart` does nothing; effect at a pinned clock; prune compacts.
      Commit `api: no-op lifecycle save, start order, engine clock, outage compaction (leg 18a)`.

## Task 3 — deletion path (`internal/api/lifecycle_delete.go`, `lifecycle_record.go`)
- [x] Shutdown is not a failure (ruling 3).
- [x] Already-removed hosts dropped; per-host fallback on a failed batch `Apply`, failures
      reported with `failed: [{id, name, error}]` (ruling 4).
- [x] `lcStaged` written through the store row; loaded at the first pass (ruling 5).
- [x] `ErrPrecondition` → INFO, clear, kick; no failure notice (ruling 6).
- [x] Lost ACK: `lifecycle-ack-lost` daily, deletion held until a restart, `lifecycle-delete-held`
      with the reason (ruling 9).
- [x] Tests first, one per point: cancelled ctx → no notification and row kept; one host
      removed meanwhile → the others deleted; refused host reported, the other deployed;
      restart (new `Server` on the same store) deploys the staged row; draft changed between
      read and apply → no `lifecycle-delete-failed`, then `-waiting`; lost ACK → held; after
      `LifecycleStart` (restart) deletes.
      Commit `api: deletion survives restarts, races and one bad host (leg 18a)`.

## Task 4 — end-to-end (`internal/api/lifecycle_delete_test.go`)
- [x] `TestLifecycleDeleteEndToEnd`: two tracked hosts past `delete_after_days` through the real
      pipeline and deployer (fake helper); one removed and deployed (history, `lifecycle-deleted`),
      the other refused and reported, still in the applied model (ruling 10).
      Commit `test: lifecycle deletion end to end (leg 18a)`.

## Task 5 — controller
- [x] Whole-branch review (sonnet), fixes, gate green.
- [x] OpenAPI: notification types `lifecycle-ack-lost`, `failed` detail; `npm run gen:api` if the
      web types change.
- [ ] PR; merge and ns10 deploy only on Dan's go (`mooring-deploy`, backup first), **before
      2026-12-27**. Before deploying: read-only `GET /v1/lifecycle` on ns10, which hosts would go
      on the 27th, shown to Dan.
