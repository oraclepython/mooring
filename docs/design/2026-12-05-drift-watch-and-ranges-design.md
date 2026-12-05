# Drift watch, drift-aware batch and the subnet ranges panel

Status: **approved by Dan** (2026-12-05; builder check done, its questions settled). Decisions are Dan's unless marked "Claude's call".
Conversation record: [`2026-12-05-subnet-ranges-panel-notes.md`](2026-12-05-subnet-ranges-panel-notes.md).
Builds on: [`2026-11-19-mooring-design.md`](2026-11-19-mooring-design.md) (§8.4 batch, §9.1 deployment, §9.4 drift and reconcile), [`2026-12-03-frontend-design.md`](2026-12-03-frontend-design.md) (web, session cookie), [`2026-12-05-leases-and-grid-design.md`](2026-12-05-leases-and-grid-design.md) (`mooring-leases`, `leasewatch`), leg 9a (ns10 profile ranges).

Two legs, one design (Dan): **14a** drift watch and drift-aware writes (§3–§8), built first; **14b** the subnet ranges panel (§9). Leg numbers: Claude's call.

## 1. Intent

Dan tried to move the 192.168.40.0/24 pool to .112–.253 in the web UI and got `422 ns10-C3 … pool or subnet range overlaps the reservation range`. The ns10 profile's `static_range` / `reservation_range` are not shown or editable anywhere in the UI, so a pool cannot be moved without curl. Dan wants every range of a subnet in one panel, each edited on its own, each edit staged, all checks in the backend.

Discussing what staging checks against surfaced a deeper worry: **while Dan stages changes in the GUI, someone changes `dhcpd.conf` on ns10 without Mooring registering it.** Today nothing notices until the next deploy refuses with 409 drift. Dan wants Mooring to catch the file change itself, run the full semantic drift check, tell the GUI at once, and decide automatically whether the drift endangers what is staged. That protection comes first (14a); the ranges panel (14b) is built on it.

## 2. Goals, non-goals, anti-goals

Goals
- Catch every change of `dhcpd.conf` (inode replace included) within seconds and run the semantic drift check automatically.
- Push the result to the open GUI (no polling by the browser).
- Decide, for the draft and the queued batch, whether a recorded drift **overlaps** them; overlap stops the whole batch, no overlap lets work continue.
- Make reconcile keep the draft when it can (rebase by replay) instead of refusing.
- 14b: all ranges of a subnet in one panel; each row staged through a backend check.

Non-goals
- Overwriting a hand edit deliberately (design §9.5 stays: not v1).
- Auto-reconcile. A drift is recorded and reported; reconcile stays a user action.
- Moving the leases watcher out of `mooring-leases` (Dan: it stays).
- Changing the leases watcher's behaviour (only its inotify core is shared, §4.1).
- Drift of files other than `dhcpd.conf`.

Anti-goals (failure even if it works)
- A drift the GUI does not show while Dan is staging.
- Mooring reporting its own deployment as drift.
- Staging or reconcile silently overwriting a hand edit.
- A batch half-accepted after a drift (the batch is a transaction: whole or nothing).
- Any check decided in the browser.

## 3. Constraints

- All checks run in the backend; the front end only displays answers (Dan).
- Polling only where there is no way around it (Dan); the safety poll (§4.3) is the one kept, configurable.
- Every entity has a synthetic id; names never in URIs.
- The API is the only writer of the database; `mooring-leases` keeps its read-only mount.
- Secrets masked in every diff, event and log (dhcpres rule).
- The API server has `WriteTimeout: 1m` (`cmd/mooring-api/main.go`); a long-lived event stream must lift its own deadline (`http.ResponseController`).
- Batches live in the browser (`localStorage`, `web/src/lib/stores/batch.ts`) and are pinned to a draft ETag by `If-Match`.

## 4. Watching `dhcpd.conf`

### 4.1 Shared watcher code (Dan)

The inotify core of `internal/leasewatch/watch_linux.go` moves into a new package `internal/filewatch`, used by both programs:

```go
type Handler interface {
    Changed(ctx context.Context, st Stat) // the file settled after a change
    Rearmed(ctx context.Context)          // watch lost / queue overflow: state unknown, re-check
}
func Run(ctx context.Context, dir, file string, h Handler, opt Options) error
```

- Watches the **folder** (inode replace by rename is the normal edit path for vim, `sed -i` and Mooring's own install).
- Debounce (default 2 s of quiet) before `Changed`.
- `IN_Q_OVERFLOW`, `IN_IGNORED` → re-arm and `Rearmed`.
- Optional safety poll (§4.3): stat (inode, size, mtime) differs from the last one seen → `Changed`.

`leasewatch` becomes a `Handler` with its current behaviour. **First task of 14a**: the extraction alone, with leasewatch's existing tests passing unchanged.

### 4.2 The conf handler (in `mooring-api`, Dan)

On `Changed` / `Rearmed`:
1. If a deployment is running, stand down; when it ends, check once (live = new base unless someone edited meanwhile).
2. SHA-256 of the live file = last deployed `rendered_sha256` → **clear** (no drift).
3. Parse; semantically equal to the base (`live.SemanticallyEqual`, deploy's rule) → **reformatted**.
4. Does not parse → **unparseable** (dhcpd would fail at its next restart).
5. Otherwise → **drift**, with the masked semantic diff and the set of changed entities/fields (§6.2).

Each outcome is stored (§5) and published as an event (§7) when it differs from the current state. Also run once at API start.

### 4.3 Safety poll (Dan: keep it, configurable)

Environment, `mooring-api` service:
- `MOORING_DRIFT_SAFETY_POLL` — `on` (default) / `off`.
- `MOORING_DRIFT_SAFETY_POLL_S` — period, default `60`, accepted `60`–`120`; anything else refuses to start with a clear message.

Names, default and bounds: Claude's call within Dan's "1–2 minutes".
Both optional (an existing `.env` keeps working); 14a adds them to
`deploy/.env.example` (commented, like the other optional variables),
`deploy/compose.yml` (`mooring-api` environment, `${…:-}`) and the deploy
README's install and upgrade sections. The full `.env` list after 14a:
`MOORING_VERSION`, `MOORING_CONFIG_DIR`, `MOORING_DATA_DIR`, `MOORING_BIND`,
`MOORING_PORT`, `MOORING_TLS_HOSTS`, `MOORING_DOCKER_GID`, `MOORING_TARGET`,
`MOORING_API_PIN` (required); `MOORING_TARGET_STOP_S`,
`MOORING_AUDIT_RETENTION_DAYS`, `MOORING_PROFILE`,
`MOORING_LEASE_HISTORY_DAYS`, `MOORING_DRIFT_SAFETY_POLL`,
`MOORING_DRIFT_SAFETY_POLL_S` (optional).

## 5. Drift state (database)

New table `drift_events` (ent): `id` (`drift=<uuidv7>`), `detected_at`, `kind` (`clear` / `reformatted` / `unparseable` / `drift`), `live_sha256`, `inode`, `base_revision`, `diff` (masked semantic diff, JSON), `changed` (entity ids + field keys, JSON), `parse_error` (masked, for `unparseable`), `resolved_at`, `resolved_by` (`reconcile` / `deployment` / `edit-back`). The current state is the latest row; a row is resolved when a later check finds `clear`/`reformatted` or a reconcile records it. Retention: Claude's call (keep all; rows are small and rare).

`GET /v1/drift` gains the current record (kind, detected_at, changed); its existing body stays.

## 6. Drift-aware writes (R2: every change is a stored operation)

### 6.1 Stored operations (Dan: R2)

Every accepted draft write stores its request — method, path, body — with its revision (migration: a column on the revision, or an `operations` table keyed by revision with an order index; builder's call). A batch revision stores its ordered operations. Bodies that carry the TSIG secret are stored as the API stores secrets today (never logged, masked in every view).

A draft whose revisions predate the migration is **not replayable**: drift with such a draft keeps today's behaviour (reconcile refuses; discard or wait for no drift), and the GUI says so.

### 6.2 The trial merge

Run whenever a drift is current, at three points: **Stage** (§9), **batch test / submit** (`POST /v1/draft/batch`, dry run or not), **reconcile**. Steps:

1. Import the live file into a scratch model (reconcile's import; entities matched to existing ids by natural key, design §9.4).
2. Replay the draft's stored operations in order onto it, then the batch's (for Stage: the queued batch plus the new step).
3. **Direct overlap**: an operation's targets (the batch's `opTarget`: entity + fields, `internal/api/batch.go`) intersect the drift's `changed` set, or an operation targets an entity the drift deleted.
4. **Semantic overlap**: an operation is refused on replay, or L3 + profile checks fail on the merged result while they pass on the draft head + batch without the drift.
5. Answer: **overlap** (with the operations and drift entries involved) or **no overlap** (with a "drift elsewhere" summary).

**Overlap stops the whole batch** (Dan): Stage refuses the step; batch test/submit refuses the batch (409 `drift_overlap`) with the overlapping steps marked. A draft (applied changes) that overlaps is reported the same way on the draft bar.

**No overlap**: Stage and batch test proceed, their answers carry a `drift` warning ("live dhcpd.conf changed at hh:mm, not by Mooring: …; reconcile before deploying"). Deploy stays refused while a drift is current (unchanged, §9.1 step 2).

Apply to draft (single writes outside the batch) while a drift is current: same rule — trial merge, refuse on overlap, warn otherwise (Claude's call, so the draft and the batch obey one rule).

### 6.3 Reconcile rebases

`POST /v1/reconcile` with a non-empty replayable draft: run §6.2; overlap → 409 `drift_overlap` (draft kept, nothing recorded); no overlap → record the live file as the new base (cause `reconcile`) and replay the draft's operations onto it as the new head, in one transaction. This is what design §9.4 promised and the code refused (409 `draft_not_empty`). Empty draft: as today. Queued batches in the browser get 412 on their next test (head moved) and are re-tested on the new base.

## 7. Events to the GUI (Dan: Server-Sent Events)

- `GET /v1/events` — `text/event-stream`, authenticated by the session cookie (bearer tokens also accepted), write deadline lifted per connection, a comment heartbeat every ~25 s to keep proxies and the browser's connection alive (a keep-alive, not a poll).
- Event `drift` with `{id, kind, detected_at, summary, changed_count}`; the backend has already classified it. Later events of the same stream may carry other kinds (designed generic; only `drift` in 14a).
- GUI: one `EventSource` in the layout. On open (and every reconnect) it reads `GET /v1/drift` once to catch what happened while disconnected. Draft bar: red for `drift` / `unparseable` ("dhcpd.conf changed on ns10 at 14:32, not by Mooring — Diff · Reconcile"), cleared on `clear` / `reformatted`. Batch page and Stage answers show overlap / "drift elsewhere" as the backend returns them.

## 8. Approaches considered

Where the conf watcher runs
- **A. In `mooring-api`** — **chosen** (Dan): parser, semantic diff, database and deploy lock in one process; no cross-process race with its own deploy.
- B. In `mooring-leases`, signalling the API — rejected: signal path between containers, deploy-vs-watch race, drift unseen when that container is down, stretches its leases-only role.
- Polling only — rejected (Dan: catch the inode change; poll only as safety net).

What drift means for staging
- A1. Any drift stops all staging until reconcile — rejected (Dan): unrelated hand edits block GUI work.
- **A2. Decide overlap automatically** — **chosen** (Dan); overlap defined by a trial merge, not by entity intersection alone (a new pool or reservation in another entity can still endanger a staged range).

On overlap
- **Stop the whole batch** — **chosen** (Dan): the batch is the transaction.
- Stop only the overlapping steps — rejected: linked steps (shrink reservation + move pool) lose their meaning apart.

Changes already applied to the draft
- R1. Three-way model merge (base/head/live) — rejected: new merge code over the whole model, a second mechanism beside the batch's.
- **R2. Store every operation; replay draft + batch onto live** — **chosen** (Dan): one mechanism for draft and batch, replay re-runs each operation's own checks.
- R3. Leave reconcile refusing a non-empty draft — rejected: silent loss of work.

GUI notification
- **Server-Sent Events** — **chosen** (Dan): one-way, cookie-authenticated, no new dependency.
- Browser polling — rejected (Dan's rule). WebSocket — more than a one-way signal needs.

## 9. Leg 14b: the subnet ranges panel

On the subnet page, a **Ranges** panel: one row each for static, reservation and every pool range, plus a strip of the subnet's addresses showing how they divide it.

```
Ranges — 192.168.40.0/24
 Kind         Low     High
 Static       .2      .19     [Stage]
 Reservation  .20     .150    [Stage]
 Pool #0      .151    .253    [Stage]
 .1 |static|──reservation──|────────pool────────| .254
```

- Each row is edited on its own; its only action is **Stage** (no Apply on this panel: one row applied alone is what produced the C3 refusal).
- **Stage is a backend call** (Dan): the browser sends the new step with the batch queued so far; the backend checks the step's own values (valid IPv4, low ≤ high, inside the subnet, not network/broadcast) and, while a drift is current, the trial merge (§6.2). Refused → error on the row, nothing queued. Accepted → queued, with any `drift` warning. Endpoint shape (e.g. `POST /v1/draft/batch/check`): builder's call.
- **Overlap between ranges is the batch test's job** (C3 on the final state): a pool move overlaps until its reservation shrink is staged too.
- Static/reservation rows stage `PUT /v1/profile/subnets/{id}`; pool rows stage `PATCH /v1/pools/{id}` (ranges only). Several pool ranges in one pool: one row per range, staged as the pool's whole `ranges` list (Claude's call).
- Takes "site profile (ranges)" out of leg 10d.

## 10. Left to the builder

- Storage shape of operations (§6.1) and of `drift_events` (§5) within the stated fields.
- How `changed` is derived from the semantic diff (entity id + field keys comparable with `opTarget`).
- The Stage endpoint's path and body.
- SSE heartbeat period and reconnect `retry:` value.
- Task order inside 14a after the extraction task.

## 11. Settled after the builder check (Claude's calls unless marked)

1. **Replayable draft**: the operations stored are the ordered list since
   the base. Every draft revision comes from an API write (global, regions,
   profile, batch); restore and reconcile need an empty draft and discard
   empties it, so no non-operation revision can sit in a draft. A revision
   without stored operations (pre-migration) makes the draft non-replayable
   (§6.1 fallback).
2. **Ids on replay**: the stored body is the *effective* request, with the
   id the API assigned on create (POSTs accept a sent id), so replay
   reproduces the same ids. Reconcile's import keeps existing ids by natural
   key; an entity the hand edit renamed or recreated gets no match, the
   operation targeting it is refused on replay, and that is **overlap**
   (intended).
3. **`changed` keys**: entity ids + field keys (synthetic-key rule). `opTarget`
   gains the entity id of what each operation touches (every entity has an
   id since leg 13b); direct overlap compares ids, never names.
4. **Semantic overlap rule**: an Error finding is an overlap when it is
   present on the merged result (live + draft ops + batch) and absent both
   on the draft head + batch alone and on the imported live file alone.
   A finding already present without the drift is the batch's own refusal,
   as today; a finding present in the live file alone is the drift's own
   problem, reported with the drift, not an overlap.
5. **Batch after reconcile**: Stage and batch test send `If-Match` (the
   draft ETag), as the batch does today. On a `drift` event or a moved
   head, the batch page re-runs the dry run automatically and shows the
   result; nothing is submitted without the user.
6. **Deploy stand-down**: an in-process hook from the deploy pipeline
   (start/end), not the lock. After the deploy ends — applied, failed or
   restored — the handler checks once; live = the base it compares against
   → clear, else drift. An API restart mid-deploy is covered by the check
   at start. A dhcpd restart does not touch the file.
7. **Multi-range pools (14b)**: a pool's rows stage one operation, the
   pool's whole `ranges` list. Staging another row of the same pool
   updates the already queued step for that pool (the existing "edit a
   queued step" path), so the batch's `set_twice` rule is never hit.
8. **No reverse proxy**: `mooring-api` serves TLS itself on 18443 (deploy
   README); the stream needs no proxy configuration. The handler sets
   `Cache-Control: no-cache` and `X-Accel-Buffering: no` anyway.

## 12. Decisions after the builder check (Dan)

1. **Unparseable live file**: while the current state is `unparseable`,
   Stage, batch test/submit, Apply to draft and reconcile are **refused**
   (409 `live_unparseable`) until the file parses again. The red bar shows
   the parser's error (line and reason, masked). Fixing the live file is
   outside this work (Dan): Mooring reports, it does not repair.

2. **Key writes are stored with the secret**: every operation is stored in
   full, key writes included, so a replay can put back everything that was
   changed (Dan). The secret already lives in the database (each revision's
   model); the stored operation adds no new place. It never appears in an
   API answer, a log, an event or the audit trail (masked as `keyView`
   does).

## 13. Open points for Dan

None.
