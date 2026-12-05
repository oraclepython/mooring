# Leg 14b — the subnet ranges panel: implementation plan

> **For agentic workers:** subagent-driven (skill `mooring-brief`): each task gets a brief in `.superpowers/sdd/leg-14b-ranges-panel/`, a sonnet implementer (`model: sonnet`), and controller verification. Steps use checkbox syntax.

**Goal:** Dan moves a subnet's pool, static and reservation ranges in the web UI: every range of the subnet in one panel, each row staged through a backend check, overlaps refused by the batch test, nothing applied row by row.

**Architecture:** a new `POST /v1/draft/batch/check` (`internal/api/stage.go`) plans the candidate batch with the existing `planBatch`, applies its steps up to the staged one to a copy of the draft head, checks the staged step's ranges (`internal/api/stagecheck.go`), then runs the 14a `driftGate` on the whole candidate batch. The web gets `web/src/lib/stage.ts` (build the candidate batch, call the check, queue on success) and `RangesPanel.svelte` + `RangeStrip.svelte` on the subnet page.

**Tech stack:** Go `net/http`, `net/netip`; SvelteKit (Svelte 5 runes), `openapi-fetch` client from `openapi.json`; vitest; Playwright via `deploy/e2e`.

**Spec:** [`docs/design/2026-12-05-drift-watch-and-ranges-design.md`](../design/2026-12-05-drift-watch-and-ranges-design.md) §9, §11.5, §11.7, §12.1. Leg notes and rulings 14b-1…14b-11: [`docs/design/leg-14b-ranges-panel.md`](../design/leg-14b-ranges-panel.md).

## Global constraints

- All checks in the backend; the web only displays answers (Dan). The strip computes positions only.
- Stage never queues on a refusal; overlap between ranges is **not** a Stage refusal (C3 at batch test).
- Stage while a drift is current: the 14a gate unchanged — 409 `drift_overlap` (`operations[i]` / `draft[i]`), 409 `live_unparseable`, 409 `draft_not_replayable`, else 200 with the `drift` warning.
- Synthetic ids only in paths (`subnet=<uuid>`, `pool=<uuid>`).
- No Apply on the panel.
- Gate per task: `scripts/gate.sh` (`--web` when `web/` or `openapi.json` change); Go e2e at Task 5.
- Never touch ns10; no push or merge without Dan.

## Review focus

1. Dan's case on the ns10 fixture: VLAN 40 static .2–.19, reservation .20–.150, pool .151–.253. Stage pool → .112–.253: 200. Batch dry run: 422 `ns10-C3`. Stage reservation → .20–.111 (the queued PUT carries static .2–.19 too): 200. Batch dry run: 200.
2. Stage a static row, then the reservation row: one queued PUT, both values — never two PUTs, never a PUT that drops a range.
3. A pool with two ranges: staging range #1 keeps range #0 and both `dynamic_bootp` flags; a queued pool PATCH with options keeps its options.
4. Refusals: `.0` low → `range_network_address`; `.255` high → `range_broadcast_address`; `192.168.41.5` → `range_outside_subnet`; `.200-.100` → `invalid_range`; `300.1.1.1` → `invalid_range` / `invalid_address`. Nothing queued in each case.
5. A drift on another subnet's pool → Stage 200 with the `drift` warning on the row; a hand-added reservation inside the staged pool range → 409 `drift_overlap`, nothing queued.

## Tasks

### Task 1 — Own-range check (`internal/api/stagecheck.go`)
`func stageRangeErrors(m *model.Model, op batchOp, i int) validate.Errors` — m is the head with `operations[0..i]` applied. For `PUT /v1/profile/subnets/{id}`: parse `static_range` / `reservation_range` with `ns10.ParseRange` (absent key: not checked); subnet = the path id in m. For `PATCH /v1/pools/{id}` with `ranges`: the pool via `findPoolByID` (`internal/api/pools.go:35`); its subnet, or for a pool in a shared network the one member subnet containing `low`. Per range, in this order, first failure only: last below first → `invalid_range` "the range's last address must not be below its first"; low or high outside the subnet → `range_outside_subnet` "<addr> lies outside subnet <network>/<prefix>"; equals the network address → `range_network_address` "<addr> is the subnet's network address"; equals broadcast → `range_broadcast_address` "<addr> is the subnet's broadcast address". Paths `operations[i].static_range`, `operations[i].reservation_range`, `operations[i].ranges[k]`. Any other op → nil. Reuse `inSubnet`/`broadcast` logic by moving them from `internal/profile/ns10/checks.go:226-233` into `internal/conf/model` (exported `InSubnet`, `Broadcast`), ns10 calling them. **Tests (table, `stagecheck_test.go`):** the Review-focus 4 cases for both step kinds, a valid range ⇒ nil, a shared-network pool, a non-range op ⇒ nil, a /23 subnet (.0 of the second /24 is valid).

### Task 2 — Stage endpoint (`internal/api/stage.go`, `openapi.json`)
`POST /v1/draft/batch/check`, registered in `RegisterBatch` (`internal/api/batch.go:39`). Body `{"operations": [...], "step": i}` (decodeStrict; `step` required, `0 ≤ step < len(operations)` else 400 `invalid_value` at `step`). Order: `If-Match` (`ifMatch`, etag.go:18) → `planBatch` on `{"operations": …}` (its refusal as is) → read the head (`readModel`, reservations.go:813; head tag ≠ If-Match ⇒ 412 as the pipeline answers) → run `plan[0..step]` edits on a private copy of that model (the brief pins whether `pipeline.Revision` returns a shared/cached model; if so, deep-copy first), an edit error mapped by `indexedRefusal` → `stageRangeErrors` (422 if any) → `driftGate(ctx, ops, false)` → 200 `{"step": i, "warnings": [findingView of the drift warning, if any]}`. Nothing written, no audit change row. OpenAPI: path, request/answer schemas, codes 400/401/404/409/412/422 and the three new codes (14b-3). **Tests (`stage_test.go`, ns10 fixture pattern from `profile_ns10_test.go`):** Review focus 1 (Stage + batch dry run sequence), 2-step refusal path (bad step j ≠ i ⇒ refused at `operations[j]`), step out of range, missing If-Match ⇒ 428, stale ⇒ 412, drift no-overlap ⇒ 200 + warning, overlap ⇒ 409, unparseable ⇒ 409, the draft is unchanged after every case (ETag equal).

### Task 3 — Web stage helper (`web/src/lib/stage.ts`)
`npm run gen:api` for the new path. `candidate(ops: BatchOp[], op: BatchOp): { operations: BatchOp[]; step: number; replaces: number }`: replaces the queued step with the same `method`+`path` when op is `PUT /v1/profile/subnets/…` or `PATCH /v1/pools/…` (for the pool PATCH the queued body keeps its keys, `ranges` is replaced); else appends; `form` stripped from what is sent. `stage(op): Promise<{ ok: true; warnings: Finding[] } | { ok: false; problem: Problem }>`: `draftEtag()`, `POST /v1/draft/batch/check` with `If-Match`; on 200 `replace(i, op)` or `queue(op)` in the batch store; on error nothing queued. **Tests (vitest):** append; replace keeps position; pool PATCH merge keeps `options`; refusal ⇒ store unchanged; warnings passed through.

### Task 4 — Ranges panel (`web/src/lib/components/RangesPanel.svelte`, `RangeStrip.svelte`, `web/src/routes/subnets/[id]/+page.svelte`)
Panel under the subnet form, above `AddressGrid` (page line ~162). Loads `GET /v1/profile` (ns10 ⇒ `GET /v1/profile/subnets/{id}`, 404 = no ranges yet) and `GET /v1/pools?subnet={id}`. Rows: Static, Reservation (ns10 only), `Pool <key> · range #k` per pool range; Low/High inputs (full IPv4, labelled e.g. "Pool 192.168.40.151 range #0 low"); value = queued step's value marked `staged · step N` (ruling 14b-9), else draft. One **Stage** button per row → `stage()` with the body of rulings 14b-6/14b-7 (an empty Low and High on a static/reservation row omits that key). Row answer: errors whose path starts with `operations[step]` beside the row's inputs (`FieldError`), other paths as "step j+1 of the batch: …"; a `drift` warning under the row. `RangeStrip`: bar network+1…broadcast−1, segments per ruling 14b-10, `title` with the full range, legend. Staged values feed the strip. **Tests (vitest):** rows from fixtures (with/without ns10); stage sends both profile ranges; field error on the row; nothing queued on refusal; strip segment widths for a /24 and a /23.

### Task 5 — End to end (`deploy/e2e`, `web/e2e/ranges.spec.ts`)
Probe first: run the full Go e2e with `MOORING_PROFILE=ns10` on `mooring-api` in `deploy/e2e/compose.e2e.yaml`; all green ⇒ keep it, and seed the VLAN-40-shaped ranges through the API in the test; any failure ⇒ revert, report which, and follow ruling 14b-11's fallback. Playwright: Review focus 1 through the panel (stage pool, batch test shows C3 on the batch page, stage reservation, batch test green, clear the batch). Go e2e: Stage with a hand edit inside the staged pool range ⇒ 409 `drift_overlap`.

## Close-out

`mooring-checkpoint`: leg notes §4–§7, backlog (B-109 done; new items: Stage behind every Add to batch (14b-8); leg 10d loses "site profile (ranges)"), decisions index, end-of-leg report. Then Dan's go for merge (PR) and, separately, for deploy.
