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

## 4. Progress

Leg complete on `leg/14a-drift-watch`; see §5. Awaiting Dan's go to merge (no deploy to ns10 without his go).

## 5. Results

Built by sonnet implementers (14 dispatches, 0 opus), each task verified by the controller (gate, diff read); whole-branch review by sonnet, one fix wave, scoped re-review.

| Task | What | Commits |
| --- | --- | --- |
| 1 | `internal/filewatch`: shared inotify core (`Watch`, rename-over, overflow/ignored re-arm) and `Run` (debounce, safety poll, `Handler`); leasewatch fed by `Watch` through an adapter | b83a73c |
| 2 | Migration 0010: `draft_changes.body/ops`, `drift_events`; `store.Op`, `DraftOps`, `DriftRecord/Current/Resolve` | 661dae4 |
| 3 | Every write stores its effective request (created ids added; key writes with the secret, never returned) | dbfdf77 |
| 4 | `internal/events` hub; `internal/driftwatch` checker + watcher in mooring-api; deploy-end hook; `MOORING_DRIFT_SAFETY_POLL`, `MOORING_DRIFT_SAFETY_POLL_S` | 292ebdf, 8bf435b |
| 5 | `GET /v1/events` (SSE, heartbeat 25 s, closed on shutdown); `current` in `GET /v1/drift` | 580e026, 82f6c34 |
| 6a | Trial merge: live import + draft ops + batch ops; overlap direct (entity) or semantic (new Error findings) | 9760ab0 |
| 6b | Drift gate on batch and single writes: 409 `drift_overlap` / `live_unparseable` / `draft_not_replayable`, else a `drift` warning | d5fc700, c6f4dc4 |
| 7 | Reconcile rebases a replayable draft (change rows kept); `DriftChanges` names every entity whose content changed (pool range edits hit the pool) | 5991c80, 398fdc0 |
| 8 | Web: drift store (one EventSource, `GET /v1/drift` on open), red band in the draft bar, batch re-tests on drift events | 1c1f984 |
| 9 | e2e: rename-over edit caught < 5 s, overlap/no overlap, unparseable, reconcile rebase, own deploy not drift, web band (Playwright) | 76109c9 |
| Final | Review fixes: failed check retried (I1), start-up gap (M1), stale record skipped (M2), mid-deploy check discarded (M3), unreplayable stored op → 409 (M4), imports (M8) | 1fb2470 |

Fix rounds: T4 1, T5 1, T6b 1, T7 1, final wave 1; others 0. No sonnet shortfall.

## 6. Notes for later legs

- After a reconcile the drift state is `reformatted` (base = the operator's layout), not `clear`; `clear` returns after the next Mooring deployment (e2e step 7–8).
- Overlap is entity-level and conservative: a hand edit inside a subnet also marks the subnet (parent) changed; a step on the subnet itself stops, steps on other pools/hosts pass with a warning (ruling R5, Task 7 fix).
- A hand-added host at global scope does not overlap subnet steps (e2e step 4 inserts inside the subnet).
- 14b (ranges panel) builds on the gate: Stage must run `driftGate` too.
- Open minors are in the backlog (B-112..B-117; B-117 is the one closest to Dan's silent-failure rule); leases watcher polling stays B-111.

## 7. Decision log

1. 2026-12-05, Dan: A2 (overlap decided automatically), whole-batch stop, watcher in `mooring-api` with leases watcher kept in `mooring-leases` and code shared, safety poll kept and configurable, SSE with backend classification, R2 (every change stored and replayed), unparseable live file refuses writes, key writes stored with the secret. Design approved ("Continue").
2. 2026-12-05, Dan: plan 14a approved ("Plan 14a looks good, proceed").
3. 2026-12-05, Claude: rulings R1–R12 while executing (ledger), summarised: filewatch shares `Watch`, leasewatch keeps its loop (R1); `store.DriftChange` (R2); `internal/events` in T4 (R3); reconcile keeps 422 `live_unparseable`, batch/apply 409 (R4); overlap at entity granularity (R5); T4 e2e moved to T9 (R6); op entity = first `<kind>=<uuid>` path segment, global "" (R7); Task 6 split 6a/6b (R8); reconcile keeps change rows re-pointed to the new head (R9); deploy-end hook becomes base-change hook with a reason (R10); `DriftChanges` in `internal/draft` (R11); batch overlap paths `operations[i]` (R12).
4. 2026-12-05, Claude: `DriftChanges` adds an entry for every entity id whose content differs (parents included) — pool range edits were attributed to the subnet only, so Dan's own example (hand edit of a pool range vs a staged edit of that pool) was missed (Task 7 fix round).
5. 2026-12-05, Claude: a drift record whose base revision is not the draft's base is stale and does not gate (until the re-check after a deploy/reconcile); a check that overlaps a deployment start is discarded (the deploy-end hook re-checks); a failed check is retried on the next poll tick (final review I1, M2, M3).
