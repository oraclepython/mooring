# Leg 15c: Change history — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`). Steps use checkbox (`- [ ]`) syntax.

**Goal:** Every applied change gets one history entry per entity, with before
and after values. Changes come from a deployment, a restore or a reconciled
hand edit. The history can be searched through the API and on a web page.
A deleted or changed reservation can be restored from the history as a new
draft change.

**Architecture:**
- **Computing entries.** `internal/history` computes the entries when a
  revision becomes the applied one. It compares the previously applied model
  with the new one, entity by entity, using the stable Mooring ids:
  - created: the id exists only in the new model
  - deleted: the id exists only in the old model
  - changed: some `equiv.Diff` change falls under the entity
- **Field changes.** Each `equiv.Diff` change belongs to the entity whose
  anchor path is the longest prefix of the change's path (`model.MooringIDs`).
  So the field changes use the same words as the draft diff Dan already reads.
- **Hook.** The pipeline calls one hook, `Pipeline.OnApplied`. It runs after
  a successful deployment (installed or record-only), a restore, or a
  reconcile.
- **Store and API.** The api package supplies the hook. It stores the
  entries and serves `/v1/history`.
- **Who.** The caller's identity travels in the request context.

**Tech stack:** Go (ent + Atlas migration 0012, internal/history,
internal/draft, internal/api), Svelte 5 + TypeScript, vitest. Types flow from
OpenAPI to `schema.d.ts`.

**Spec:** `docs/design/2026-12-08-dns-lifecycle-design.md` §7, §13 #12 and #14,
§11. Rulings 15c-1..9 are in `docs/design/leg-15c-change-history.md` §2.

## Global constraints

- **Dan's rules:**
  - No silent failures. A history write that fails is logged at ERROR and
    adds a problem line to the deployment row:
    `"the change history could not be recorded"`.
  - Secrets are masked in every stored value, using `deploy.Mask` with
    `live.KeySecrets` of both models, plus `helperproto.Mask`.
  - Synthetic ids appear in URIs, never names.
  - No polling.
- **Entry fields, stored and served:**
  - `id`: a UUIDv7 string
  - `time`
  - `deployment_id`: empty for a reconcile
  - `revision_id`
  - `cause`, one of `deploy`, `restore`, `reconcile` (a restore-as-draft is
    a draft change: its deployment is cause `deploy`)
  - `by`: `manual` or `automatic`. Every 15c cause is `manual`;
    `automatic` comes in 15d and 15e.
  - `actor`: the token id, or `mooring` for automatic actions
  - `via`: `bearer`, `session` or empty
  - `entity`: the Mooring id, e.g. `host=…`
  - `kind`: the model.Kind, e.g. `host`, `subnet`
  - `name`, `ips` (a list), `mac`: the entity's values at that moment. For a
    deleted entity they are the values before the deletion. They are empty
    for kinds that do not have them.
  - `action`: `created`, `changed` or `deleted`
  - `changes`: a list of `{path, kind, before, after}`, masked
  - `before`, `after`: masked snapshots, as JSON objects or null. For hosts
    the snapshot is the reservation view (`hostView`, the GET
    /v1/reservations/{id} body). For other kinds it is the JSON of the model
    item.
  - `reason`: empty for manual causes
- **Retention:** 180 days (design §13 #14), set by `MOORING_HISTORY_DAYS`
  (default 180, accepted 30–3650; any other value refuses to start). Prune
  where the DHCP events are pruned.
- **Endpoints:**
  - `GET /v1/history`
    - Filters:
      - `q`: a case-insensitive substring of name, any IP, or MAC
      - `entity`: an id
      - `by`: `manual` or `automatic`. Absent means all (Dan).
      - `cause`
      - `since`, `until`: RFC3339
      - `deployment`: an id
    - Paging: `limit` 1..500, default 100, and `before`, a cursor in the
      `/v1/dhcp-events` style, newest first.
    - Answer: `{items, next}`
  - `GET /v1/history/{id}`
  - `POST /v1/history/{id}/restore` is a draft write, not gated, with If-Match
    like the other draft writes.
    - Hosts only.
    - `deleted`: re-create the host from `before`, keeping its id. If that id
      is taken, the server assigns a new one and the answer says
      `"new_id": true`.
    - `changed`: put the `before` values back on the current host.
    - `created`: 422 `restore_unsupported`.
    - Any other kind: 422 `restore_unsupported`.
    - A restore of a `changed` entry whose host no longer exists: 409
      `entity_gone`. The fix is to restore the deletion entry instead.
    - The answer is the normal draft write answer. Normal validation applies
      (§13 #12).
- **Error codes:** `invalid_cursor`, `invalid_since`, `invalid_until`,
  `invalid_range`, `invalid_by`, `invalid_cause`, `not_found`,
  `restore_unsupported`, `entity_gone`. All errors use the Problem shape.
- **Web:**
  - A "History" sidebar item, placed after "Events". It opens a page with a
    search box (`q`), `by` and `cause` selects, a date range and paging.
  - Each row: time, actor, cause, action, kind, name, IPs and MAC. The row
    expands to show the field changes.
  - "Restore as draft" button, behind a confirm, on deleted and changed host
    entries.
  - A "History" tab on the reservation page (`/reservations/[id]`) that lists
    `?entity=<id>`.

## Review focus

1. **Rename, re-IP and delete of a host in one deployment** (Dan's re-IP
   case). Each gives exactly one entry, with name, IPs and MAC as before or
   after, and with field changes. A host that moves into a group and keeps
   its id gives `changed`, not deleted plus created. Tests in Task 2.
2. **A deployment that fails or is restored by the deployer:** no entries for
   a revision that never became applied. An explicit restore gives entries
   from the applied model back to the restored one. Tests in Task 3.
3. **A key secret inside a changed key or zone:** `changes`, `before` and
   `after` never contain it. Tests in Tasks 2 and 3.
4. **Restoring a deleted host whose IP is now used by another host:** the
   normal validation refusal (a Problem), with nothing staged. Test in Task 4.
5. **History write failure during a deployment:** the deployment still
   succeeds, the row carries the problem line, and an ERROR is logged. Test
   in Task 3.

---

### Task 1: Store — `history_entries` (internal/store)

**Files:** `internal/store/ent/schema/historyentry.go`; migration
`0012_history.sql` (via `go run ./gen -dir migrations -name history` in
internal/store); `internal/store/history.go` and its test; the `Store`
interface.

**Interfaces (produces):**

```go
type HistoryEntry struct {
    ID, DeploymentID, RevisionID, Cause, By, Actor, Via, Entity, Kind, Name, MAC, Action, Reason string
    Time    time.Time
    IPs     []string
    Changes []HistoryChange // {Path, Kind, Before, After string}
    Before, After json.RawMessage // nil = null
}
type HistoryQuery struct { Q, Entity, By, Cause, DeploymentID string; Since, Until time.Time; BeforeTime time.Time; BeforeID string; Limit int }
func (s *SQLite) RecordHistory(ctx context.Context, es []HistoryEntry) error // one tx, all or nothing
func (s *SQLite) ListHistory(ctx context.Context, q HistoryQuery) ([]HistoryEntry, error) // newest first, (time,id) desc
func (s *SQLite) GetHistory(ctx context.Context, id string) (HistoryEntry, error) // ErrNotFound
func (s *SQLite) PruneHistory(ctx context.Context, before time.Time) (int, error)
func (s *SQLite) HistoryEmpty(ctx context.Context) (bool, error)
```

- `Q` matches name, the IPs (stored as text), or MAC, with SQL `LIKE`,
  case-insensitive and escaped.
- Indexes: `(time, id)`, `entity`, `deployment_id`.
- Tests first (pattern `internal/store/dhcpevents_test.go`):
  - a round trip
  - each filter
  - paging across equal times
  - `Q` with `%` and `_` treated literally
  - prune
  - `RecordHistory` atomic: a duplicate id fails the whole batch
- Gate: `scripts/gate.sh`. Commit `store: history entries (leg 15c)`.

### Task 2: `internal/history` — compute entries from two models

**Files:** `internal/history/history.go`, `history_test.go`.

**Interfaces:**

```go
type Snapshot func(m *model.Model, id string) (json.RawMessage, error) // nil func = JSON of the model item
type Input struct { Before, After *model.Model; Snapshot Snapshot; Secrets []string }
func Compute(in Input) ([]store.HistoryEntry, error) // ID, Time, deployment, cause, actor left empty for the caller
```

- **Attributing changes:**
  - Entities come from `model.MooringIDs` of both models.
  - Each `equiv.Diff(Before, After)` change goes to the entity with the
    longest anchor-path prefix. Use the After model's paths for added and
    changed paths, and the Before model's paths for removed paths. Read
    `equiv.ChangeKind`.
  - A change outside every entity is reported once, as an entry with kind
    `global`, entity `global` and action `changed`.
  - A host moving between parents with the same id gives `changed`, with the
    move as a change.
- **Name, IPs, MAC:**
  - hosts: name, `fixed-address` values, `hardware ethernet`
  - subnets: the network as name
  - other kinds: the name from `entityID` when there is one
- **Masking:** `Changes[].Before/After` and the snapshots pass through
  `deploy.Mask(…, Secrets)` and `helperproto.Mask`.
- **Order:** deterministic, in model order. Deleted entities come in the
  Before model's order, after the others.
- **Tests first:**
  - `TestHostRenameReIP`: one changed entry; IPs are the after values;
    changes for name and fixed-address.
  - `TestHostDeleted`: before snapshot, after null, the old name and IPs.
  - `TestHostCreated`.
  - `TestHostMovedIntoGroup`: changed, not delete plus create.
  - `TestSubnetOptionChanged`.
  - `TestKeySecretMasked`: a key's secret changed; the secret appears nowhere
    in the output.
  - `TestGlobalChange`.
  - `TestNoChange`: empty.
  - `TestSnapshotFunc`: the hook is used for hosts.
- Gate: `scripts/gate.sh`. Commit `history: entries from two models (leg 15c)`.

### Task 3: Recording — pipeline hook, actor, wiring, backfill (internal/draft, internal/api, cmd/mooring-api)

**Files:**
- `internal/draft/deploy.go`, `reconcile.go`
- `internal/draft/history.go` (new): the hook type and the actor context
- `internal/api/history_record.go` (new) and its test
- `internal/api/server.go`: put the actor into the request context, next to
  where the audit note is taken (server.go:371-398)
- `cmd/mooring-api/main.go`

**Interfaces:**

```go
type Applied struct { Before, After *model.Model; DeploymentID, RevisionID, Cause string; Actor, Via string }
func (p *Pipeline) OnApplied(f func(ctx context.Context, a Applied) error)
func WithActor(ctx context.Context, actor, via string) context.Context
func ActorOf(ctx context.Context) (actor, via string)
```

- **When the hook runs:**
  - Deploy: the row status is `applied`, installed or record-only. Cause
    `deploy`.
  - Restore: the status is `applied` for the restore target. Cause `restore`.
  - Reconcile: a reconcile revision was recorded. Cause `reconcile`,
    DeploymentID empty.
  - Never for failed, restored-by-deployer or interrupted rows.
  - Adopt (reformatted only) records nothing.
- **Hook result:**
  - The hook runs after the row is final.
  - On a hook error: `slog` ERROR `"change history not recorded"`, with the
    deployment id and the error, masked. The problem line from the Global
    constraints is appended to the row (store update) and to the response.
  - The deployment status stays `applied`.
- **The API's hook:** `history.Compute`, with Snapshot = `hostView` for hosts
  (the masked reservation body), Secrets = `live.KeySecrets` of both models,
  ids `uuid.NewV7`, Time now, then `store.RecordHistory`.
- **Backfill at start:**
  - It runs if `HistoryEmpty`.
  - Walk the applied deployments oldest first (store list) and compute
    entries between each consecutive pair of applied revisions.
  - Cause `deploy` or `restore` from the row, Actor `""`, Reason
    `"recorded before the change history existed (backfill)"`, Time = the
    deployment's `finished` time.
  - The import (the first revision) gives no entries.
  - The backfill runs once, in the background, before the API serves history.
  - A failure is logged at ERROR, and the next start retries because the
    table is still empty.
- **Tests first:**
  - `TestDeployRecordsHistory`: the actor comes from the bearer token.
  - `TestRecordOnlyRecordsHistory`.
  - `TestFailedDeployNoHistory`.
  - `TestRestoreRecordsHistory`.
  - `TestReconcileRecordsHistory`.
  - `TestHistoryFailureProblemLine`: a store fake fails; the deployment is
    applied, the problem line is present, and an ERROR is logged.
  - `TestBackfill`: three applied deployments give the entries; a second
    start adds nothing.
  - `TestSecretsNeverStored`.
- Gate: `scripts/gate.sh`. Commit `api, draft: record the change history on every applied change (leg 15c)`.

### Task 4: API — `/v1/history` (internal/api, OpenAPI)

**Files:** `internal/api/history.go` and its test; `openapi.json`;
`web/src/lib/api/schema.d.ts` (regenerated); `cmd/mooring-api/main.go`
(`MOORING_HISTORY_DAYS`, prune); `deploy/compose.yml` (pass
`MOORING_HISTORY_DAYS`, optional); README §1 env table and §11 "Upgrade to
leg 15c" (migration 0012: rollback needs the data backup).

**Handlers:**
- Pattern: `internal/api/dhcpevents.go` for the list, filters, cursor and
  codes.
- Restore reuses the reservation create and patch code paths. Read
  `internal/api/reservations.go`; do not duplicate validation.
  - Deleted: the `before` body without the read-only fields `changed`,
    `subnet_label`, `subnet`, and with `id`. On 409 `id_taken`, retry once
    without `id` and set `new_id`.
  - Changed: PATCH the current host with the `before` values of the fields
    that differ. Never send `mac` and `hardware` together.

**Tests first:**
- each filter and code
- paging
- 404
- restore of a deleted host, keeping the id
- restore with the id taken gives `new_id`
- restore of a changed host
- `created` and non-host entries give 422
- `entity_gone` gives 409
- an IP conflict gives the validation Problem with nothing staged
- the retention env refused outside 30–3650
- the OpenAPI route test

Gate: `scripts/gate.sh --web`. Commit `api: GET /v1/history, restore as draft (leg 15c)`.

### Task 5: Web — History page, reservation History tab; e2e

**Files:**
- `web/src/routes/history/+page.svelte` and its test
- `web/src/lib/components/HistoryList.svelte` and its test, shared by the
  page and the tab
- `web/src/routes/reservations/[id]/` (add the tab) and its test
- `web/src/lib/components/Sidebar.svelte`
- `deploy/e2e/history_test.go`

**Behaviour:** as in the Global constraints.
- The list keeps a request counter, so a stale answer is dropped (the lesson
  from 15b-3).
- Errors are shown.
- "Restore as draft" goes through `Confirm`. It then refreshes the draft bar
  (`refreshDraft`) and links to `/draft/diff`.
- Times are shown in local time. The actor shows as the token id, or "before
  history" for backfilled entries.

**e2e `TestHistoryEndToEnd`** (pattern `deploy/e2e/drift_test.go` deploy
mode):
1. Import, deploy a host rename and re-IP, delete a host, and deploy again.
2. `GET /v1/history?q=<old name>` has the changed and deleted entries.
3. Restore the deleted host into the draft. `GET /v1/draft/diff` shows it
   back.

**Gate:** `MOORING_DHCPD=1 DOCKER_CONTEXT=default scripts/gate.sh --web`,
plus `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/e2e/ -run TestHistoryEndToEnd -count=1`.

Commit `web, e2e: history page and reservation history (leg 15c)`.
