# Leg 14a — drift watch and drift-aware writes: implementation plan

> **For agentic workers:** subagent-driven (skill `mooring-brief`): each task gets a brief in `.superpowers/sdd/leg-14a-drift-watch/`, a sonnet implementer (`model: sonnet`), and controller verification. Steps use checkbox syntax.

**Goal:** Mooring notices every change of `dhcpd.conf` within seconds, classifies it in the backend, pushes it to the open GUI, and lets draft and batch work continue only when the drift does not overlap it; reconcile keeps a replayable draft.

**Architecture:** the inotify core of `internal/leasewatch` becomes `internal/filewatch` (a `Handler` interface, shared by both programs); `mooring-api` runs a conf handler (`internal/driftwatch`) that stores `drift_events` and publishes to an SSE hub (`GET /v1/events`); every draft write stores its effective request, so `internal/draft` can replay draft + batch onto the imported live file (trial merge) at batch, apply and reconcile.

**Tech stack:** Go (ent + atlas migrations, modernc sqlite, `golang.org/x/sys/unix` inotify, `net/http` SSE), SvelteKit web (`EventSource`), Docker compose.

**Spec:** [`docs/design/2026-12-05-drift-watch-and-ranges-design.md`](../design/2026-12-05-drift-watch-and-ranges-design.md) (approved by Dan 2026-12-05), §1–§8, §11, §12. Leg notes: [`docs/design/leg-14a-drift-watch.md`](../design/leg-14a-drift-watch.md). 14b (ranges panel, spec §9) gets its own plan after 14a.

## Global constraints

- All checks in the backend; the web only displays answers (Dan).
- Polling only as the configurable safety poll: `MOORING_DRIFT_SAFETY_POLL` (`on` default / `off`), `MOORING_DRIFT_SAFETY_POLL_S` (default `60`, accepted `60`–`120`; anything else: the API refuses to start with a message naming the variable and the range). Both optional, `mooring-api` only.
- Synthetic ids: drift records `drift=<uuidv7>`; `changed` and `opTarget` compare entity ids, never names.
- Secrets: stored operations keep key secrets verbatim in the database (Dan, spec §12.2); masked (`model.Redacted`) in every API answer, event, log, audit row and diff.
- Overlap stops the **whole** batch: 409 `drift_overlap`, overlapping steps listed by index (Dan).
- Unparseable live file: Stage, batch test/submit, Apply to draft and reconcile refused 409 `live_unparseable` (Dan).
- Mooring's own deployment is never drift.
- The leases watcher stays in `mooring-leases`; its behaviour does not change.
- Gate per task: `scripts/gate.sh` (`--web` when `web/` or `openapi.json` change); Go e2e (`MOORING_E2E=1 go test ./deploy/e2e -count=1`) at Tasks 4 and 9.
- Never touch ns10; no push or merge without Dan.

## Review focus

1. A hand edit by `vim` (write to swap, rename over `dhcpd.conf`) — the watch survives the inode replace and the edit is caught once, after the debounce.
2. A Mooring deploy that fails halfway and restores the backup — no drift event during it; one check after it ends, clear unless someone also edited.
3. A drift that only reformats the file (whitespace, comment moves that `SemanticallyEqual` ignores) — `reformatted`, no red bar, nothing refused.
4. A drift in a pool of *another* subnet while a pool move is batched — no overlap, batch passes with the `drift` warning; a hand-added reservation *inside* the staged pool range — overlap (semantic), whole batch refused.
5. The browser offline while a drift happens — on reconnect it reads `GET /v1/drift` once and shows the bar.

## Tasks

### Task 1 — Extract `internal/filewatch` (`internal/filewatch`, `internal/leasewatch`)
Move the inotify core (`internal/leasewatch/watch_linux.go`, the debounce and safety-net parts of `loop.go`) into `internal/filewatch`: `type Stat struct{ Inode uint64; Size int64; MTime time.Time }`, `type Handler interface { Changed(ctx context.Context, st Stat); Rearmed(ctx context.Context) }`, `type Options struct{ Debounce, SafetyPoll time.Duration /* 0 = off */ }`, `func Run(ctx context.Context, dir, file string, h Handler, opt Options) error`. Folder watch with the existing mask; `IN_Q_OVERFLOW`/`IN_IGNORED` → re-arm + `Rearmed`; safety poll compares `Stat`. `leasewatch` implements `Handler` with today's behaviour (health gate, start-loop hold, read-now stay in leasewatch). **Done when** leasewatch's existing tests pass unchanged, plus filewatch tests: rename-over (inode replace) → one `Changed` after debounce; burst of writes → one `Changed`; safety poll on/off; overflow → `Rearmed`.

### Task 2 — Store: stored operations and drift records (`internal/store`)
Migration 0010: `draft_changes.body` (Text, optional; NULL = pre-migration, not replayable) and `draft_changes.ops` (JSON list of `{method, path, body}` for a batch change; NULL otherwise); new table `drift_events` (spec §5 fields: `id`, `detected_at`, `kind` enum `clear|reformatted|unparseable|drift`, `live_sha256`, `inode`, `base_revision`, `diff` JSON, `changed` JSON `[{entity_id, field}]`, `parse_error`, `resolved_at`, `resolved_by` enum `reconcile|deployment|edit-back`). Store methods: `AppendChange` takes the body/ops; `DraftOps(ctx) ([]Op, replayable bool, error)` (ordered since base); `RecordDrift`, `CurrentDrift`, `ResolveDrift`. Tests: round trip, NULL body ⇒ `replayable=false`, current drift = latest unresolved row.

### Task 3 — Draft writes record their effective request (`internal/draft`, `internal/api`)
`ChangeDesc` gains `Body json.RawMessage` (the **effective** body: a create carries the id the API assigned) and `Ops []Op` for a batch. Every write handler fills it (globals, regions, keys, profile, batch); the pipeline stores it via Task 2. Secrets verbatim in the store, never in `result`, audit or logs. Tests: a POST without id stores the body with the assigned id; a key PATCH stores the secret, `GET /v1/draft` never shows it; a batch stores its ordered ops.

### Task 4 — Drift watch in the API (`internal/driftwatch`, `cmd/mooring-api`, deploy)
Conf `Handler` (spec §4.2): stand down while `Pipeline.Deploying()`, plus an in-process hook `Pipeline.OnDeployEnd(func())` that triggers one check; classify SHA → `live.SemanticallyEqual` → parse error → drift; `changed` derived from the semantic diff as entity id + field key; store only on a state change; publish to the hub (Task 5 interface: `Publish(Event)`); check once at start. Env parsing and the start refusal; `compose.yml` (`${MOORING_DRIFT_SAFETY_POLL:-}`, `${MOORING_DRIFT_SAFETY_POLL_S:-}` on `mooring-api`), `.env.example` (commented optional entries), README install/upgrade sections and the `.env` list. Tests: each classification; deploy in progress ⇒ no record; deploy end ⇒ one check; bad `_S` value ⇒ start error text. Go e2e: hand edit in the e2e stack ⇒ `drift` row within 5 s; own deploy ⇒ none.

### Task 5 — Events stream and drift view (`internal/api`, `openapi.json`)
`GET /v1/events`: `text/event-stream`, session cookie or bearer, `http.ResponseController.SetWriteDeadline(time.Time{})`, `Cache-Control: no-cache`, `X-Accel-Buffering: no`, heartbeat comment every 25 s, `retry: 3000`; event `drift` `{id, kind, detected_at, summary, changed_count}` (masked). Hub: `Subscribe() (<-chan Event, func())`, `Publish(Event)`, slow subscribers dropped, never blocking the publisher. `GET /v1/drift` gains `current` (kind, detected_at, changed, parse_error masked). OpenAPI for both. Tests: subscriber receives a published event; unauthenticated ⇒ 401; heartbeat present; a slow subscriber does not block.

### Task 6 — Trial merge and overlap (`internal/draft`, `internal/api/batch.go`)
`func (p *Pipeline) TrialMerge(ctx context.Context, live []byte, draftOps, batchOps []Op) (MergeResult, error)`; `MergeResult{Overlap bool; Steps []int; DriftEntries []Changed; Warning string}`. Import live (reconcile's import, ids kept by natural key), replay draft ops then batch ops through the same `planOp`/edit path; direct overlap = op targets (`opTarget` gains `entityID string`) ∩ `changed`, or a target the drift deleted, or a replay refusal; semantic overlap = Error finding on the merged result absent from both (head + batch) and (live alone) (spec §11.4). Wire into `POST /v1/draft/batch` (dry run and submit) and `Pipeline.Apply`: current `drift` ⇒ merge ⇒ 409 `drift_overlap` (`errors[].path = "ops[i]"`) or success with `warnings: [{check: "drift", …}]`; current `unparseable` ⇒ 409 `live_unparseable`; non-replayable draft + drift ⇒ 409 `draft_not_replayable`. OpenAPI codes. Tests: the five Review-focus cases 3–4 as table tests, plus renamed-by-hand entity ⇒ overlap, pre-existing finding ⇒ not overlap.

### Task 7 — Reconcile rebases (`internal/draft/reconcile.go`, `internal/api/reconcile.go`)
Replace the `ErrDraftNotEmpty` refusal for a replayable draft: run `TrialMerge`; overlap ⇒ 409 `drift_overlap`, nothing recorded; else in one transaction record the live file (cause `reconcile`) as base and the replayed draft as head, re-storing the ops; `ResolveDrift(resolved_by=reconcile)`; publish `clear`. Non-replayable ⇒ 409 `draft_not_replayable` (today's behaviour, new code). Tests: rebase keeps the draft's changes and ids; overlap leaves draft and base untouched; empty draft as before.

### Task 8 — Web: events, red bar, batch re-test (`web/src`)
One `EventSource('/v1/events')` in `+layout.svelte` via a `drift` store (`web/src/lib/stores/drift.ts`); on open/reconnect one `GET /v1/drift`. Draft bar red for `drift`/`unparseable` with time, summary, links Diff (`/drift`) and Reconcile; cleared on `clear`/`reformatted`. Batch page: on a `drift` event or 412, re-run the dry run automatically; show `drift_overlap` on the listed steps and the `drift` warning; Apply forms show the same answers through the existing `ProblemList`. Tests: vitest for the store (event ⇒ state, reconnect ⇒ one GET); Playwright: drift event ⇒ red bar; overlap answer ⇒ steps marked.

### Task 9 — End to end (`deploy/e2e`)
Compose e2e: hand edit (rename-over) ⇒ event in the stream within 5 s; batch with non-overlapping drift ⇒ passes with warning; overlapping ⇒ 409 `drift_overlap`; reconcile with a draft ⇒ rebased; own deploy ⇒ no event; broken file ⇒ `unparseable`, batch 409 `live_unparseable`; fixed file ⇒ `clear`.
