# Leg 14a: drift watch and drift-aware writes

Status: **planned, awaiting Dan's review of the plan** (2026-12-05).
Spec: [`2026-12-05-drift-watch-and-ranges-design.md`](2026-12-05-drift-watch-and-ranges-design.md). Plan: [`../plans/leg-14a-drift-watch.md`](../plans/leg-14a-drift-watch.md).
Conversation record: [`2026-12-05-subnet-ranges-panel-notes.md`](2026-12-05-subnet-ranges-panel-notes.md).

## 1. Scope

Shared `internal/filewatch`; conf drift watch in `mooring-api` with the configurable safety poll; `drift_events` and stored operations (migration 0010); SSE `GET /v1/events`; trial merge at batch, apply and reconcile; reconcile rebases a replayable draft; web red bar and batch re-test; e2e. Out: the ranges panel and the Stage endpoint (14b); fixing a broken live file (Dan: outside this work); leases watcher behaviour.

## 2. Rulings (Claude's calls, made while planning)

| ID | Ruling | Why | Cost if wrong |
| --- | --- | --- | --- |
| 14a-1 | Packages `internal/filewatch` (shared) and `internal/driftwatch` (conf handler) | one responsibility each; leasewatch stays the leases handler | renames |
| 14a-2 | Operations stored on `draft_changes` (`body`, `ops` for a batch), not a new table | a draft change already is one accepted write in order; NULL marks pre-migration | a later table split |
| 14a-3 | Error codes `drift_overlap`, `draft_not_replayable` (new); `live_unparseable` reused | match existing naming | OpenAPI churn |
| 14a-4 | The leg branch `leg/14a-drift-watch` starts from `design/subnet-ranges-panel`, so the design docs merge with the leg | one PR carries spec, plan and code | none |
| 14a-5 | SSE heartbeat 25 s, `retry: 3000` | below common idle timeouts; quick reconnect | tuning |

## 3. Acceptance

`scripts/gate.sh --web` green; Go e2e (incl. Task 9 scenarios) green.

## 4. Progress (checkpoint 2026-12-05)

Design approved; plan written, **awaiting Dan's review of the plan and his go to start**. No task dispatched; branch `leg/14a-drift-watch` not yet created (it starts from `design/subnet-ranges-panel`, ruling 14a-4).

## 5. Results

## 6. Follow-ups

- Backlog: the leases watcher's own polling (safety net, helper status) — Dan's "no polling" rule, to review separately.

## 7. Decision log

1. 2026-12-05, Dan: A2 (overlap decided automatically), whole-batch stop, watcher in `mooring-api` with leases watcher kept in `mooring-leases` and code shared, safety poll kept and configurable, SSE with backend classification, R2 (every change stored and replayed), unparseable live file refuses writes, key writes stored with the secret. Design approved ("Continue").
