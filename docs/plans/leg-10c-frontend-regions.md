# Leg 10c: core regions and the batch page — implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (sonnet subagents, controller verifies). Each task is dispatched from a brief in `.superpowers/sdd/leg-10c-frontend-regions/task-N-brief.md` (skill `mooring-brief`).

**Goal:** the batch page and Add to batch everywhere, and full pages for reservations, subnets and pools, keys and zones, option spaces and definitions, and comments — so Dan can manage hosts from the browser.

**Architecture:** builds on 10b's shell (`web/`): pages call `/v1` through the typed client; the batch is a client-side queue of requests sent as `POST /v1/draft/batch` (dry run or real); the backend decides everything (D1).

**Tech Stack:** as 10b (Svelte 5, SvelteKit 3, TS 6, openapi-fetch, vitest, Playwright); Go for the one spec change.

**Spec:** `docs/design/2026-12-03-frontend-design.md` §2, §5.2–5.3, §6; rulings `docs/design/leg-10c-frontend-regions.md` §2; 10b notes §6 (`leg-10b-frontend-shell.md`). Mockup: `docs/design/mockups/10b-03-batch-and-deploy.html` part 1 (batch page), `10b-02-edit-form.html` option 2 (entity page).

## Global Constraints

- D1: no business logic in `web/`; every result, summary, warning and error shown comes from an API answer. Spec gaps are fixed in `openapi.json` with a response-matching Go test, never worked around in the UI (10b rule).
- D7: secrets write-only; the key secret field is never pre-filled; `[REDACTED]` shown as returned.
- Look: theme tokens only (no hex in `.svelte`, no inline styles — existing guard tests); values in monospace.
- Every write: `If-Match` with the page's ETag; 412 → message + Reload, input kept; 401 → overlay, state kept; problems under the field their `path` names; the draft bar refreshes after every successful write (10b store).
- Every form offers **Apply to draft** (the single request) and **Add to batch** (queues the identical request; ruling 10c-1).
- Sidebar: set `ready: true` for each region as its page lands.
- Sonnet subagents only; never read `template/`; never touch ns10; commit locally, explicit paths.
- Gate: `scripts/gate.sh --web` green after every task (run without `| tail`). Commit trailer: `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. Stage after the draft changed elsewhere: 412, the queue is kept, the page says so (Task 2).
2. A refused batch: the error appears on the step its `operations[i]` path names; other steps unmarked; the queue unchanged (Task 2).
3. A reload of the browser with a queued batch: the queue is still there (Task 2).
4. Editing a key without touching the secret does not send `secret` (Task 5).
5. A subnet or pool in a URL: the key the API expects — subnet `<network>_<prefix>` (`model.SubnetKey`, `internal/conf/model/parent.go:12`), pool `<low>-<high>` (`poolRangeKey`, `internal/api/pools.go:32`; the Pool answer also carries `key`) — is used for links and queued paths alike (Task 4).

Each has a test in the owning task.

---

### Task 1: Batch answer documents the write fields (backend)

**Files:** `internal/api/openapi.json`, `internal/api/openapi_test.go`; regenerate `web/src/lib/api/schema.d.ts`.

- [ ] Test first: `TestOpenAPIBatchSchemaMatchesResponse` — a real batch's 200 top-level keys == the documented properties (resolving `allOf`); same for the dry run (`BatchDryRun`). Watch it fail.
- [ ] `Batch` 200 = `allOf [Batch, WriteResult]` (keep `results`); confirm the dry run's documented keys match its answer.
- [ ] `npm run gen:api`; gate green. Commit `api: document the batch answer's write fields (leg 10c)`.

### Task 2: Batch queue, Add to batch, Batch page

**Files:** `web/src/lib/stores/batch.ts`, `web/src/lib/components/{AddToBatch,BatchSteps}.svelte`, `web/src/routes/batch/+page.svelte`, tests beside them; extend `OptionsEditor`/`StatementsEditor` with an optional `onqueue` callback (shows "Add to batch" when given); Global page passes it.

**Interfaces — Produces:**
- `batch.ts`: `type BatchOp = { method: 'POST'|'PUT'|'PATCH'|'DELETE'; path: string; body?: unknown }`; store `batch` (array, persisted to `localStorage['mooring-batch']`, read on load); `queue(op)`, `remove(i)`, `move(i, j)`, `clear()`.
- `AddToBatch.svelte`: props `{ op: () => BatchOp }`; a secondary button "Add to batch" that queues and shows "Added (N in batch)".

**Batch page behaviour:** table of steps (index, method, path, summary once known, result once known); ↑/↓ reorder, ✕ remove; **Test batch** → `POST /v1/draft/batch?dry_run=true` with the draft `If-Match` → per-step summary/result, `test` outcome (`dhcpd -t` passed / problems / not run + reason), warnings, effects, `DiffView` of `diff`; **Stage batch** → `POST /v1/draft/batch` → success: clear the queue, refresh the draft bar, show the summaries; refusal: errors on their steps (`errors[].path` starts `operations[i]`), queue kept; 412: message + Reload, queue kept. **Clear** → `Confirm`. Sidebar "Batch (N)" shows the queue length.

- [ ] Tests: store persists and restores (Review Focus 3); reorder/remove; Test sends the dry-run query and the queued ops in order; a refused Stage marks only step 1 (Review Focus 2); 412 keeps the queue (Review Focus 1); success clears it and refreshes the draft store; Global's option "Add to batch" queues `PUT /v1/global/options/{name}` with the same body Apply would send.
- [ ] Gate green. Commit `web: batch queue, Add to batch, batch page (leg 10c)`.

### Task 3: Reservations

**Files:** `web/src/routes/reservations/+page.svelte` (list), `reservations/new/+page.svelte`, `reservations/[host]/+page.svelte`; tests.

List: `GET /v1/reservations` table (name, MAC, fixed addresses), text filter (ruling 10c-7), "+ Host". Entity page (breadcrumb `Reservations › <name>`): fields from the `Reservation` schema (name, mac/hardware, client_id, fixed_addresses), options and statements editors on `…/reservations/{host}/options|statements`, read-only `other` and `parent`; Apply to draft = `PATCH /v1/reservations/{host}` with only changed fields; Add to batch; **Delete…** → `Confirm` → `DELETE` (or queue). New page: `POST /v1/reservations` (or queue); on success navigate to the new host's page (name from the answer).

- [ ] Tests: list renders and filters; PATCH body holds only changed fields; a 422 on `mac` shows under MAC; delete only after confirm; create → navigates; Add to batch queues the same request.
- [ ] Gate green. Commit `web: reservations pages (leg 10c)`.

### Task 4: Subnets and pools

**Files:** `web/src/routes/subnets/+page.svelte`, `subnets/new/`, `subnets/[net]/+page.svelte`, `subnets/[net]/pools/new/`, `subnets/[net]/pools/[range]/+page.svelte`; a `paths.ts` helper `subnetKey(network, netmask)` → `192.0.2.0_24` mirroring `model.SubnetKey` (`internal/conf/model/parent.go:12`, including its fallback for a non-contiguous mask — read it) and using the Pool answer's own `key` for pools; cite the Go functions in a comment; tests.

Subnet page: network/netmask, options, statements, pools list (link to each pool page, "+ Pool"), read-only other/parent; PATCH/DELETE/POST as for reservations. Pool page: ranges, permits, failover_peer (text), options, statements.

- [ ] Tests: path encoding for `192.0.2.0/24` and a pool range matches the Go encoder's output (fixtures: `10.5.0.0`/`255.255.255.0` → `10.5.0.0_24` (`internal/api/batch7a_test.go:59`), pool `192.168.35.10-192.168.35.20`) (Review Focus 5); queued pool create uses the encoded subnet path; others as Task 3.
- [ ] Gate green. Commit `web: subnets and pools pages (leg 10c)`.

### Task 5: Keys and zones

**Files:** `web/src/routes/keys/…`, `zones/…` (list, new, entity); tests.

Key page: name, algorithm, secret (password-type, empty, placeholder "unchanged — type to replace"; ruling 10c-5), parent read-only. Zone page: name, primary, secondary, key (select from `GET /v1/keys` names — display only; the API validates), parent. Sidebar "Keys · Zones" opens a page with both lists.

- [ ] Tests: editing algorithm only → PATCH body has no `secret` (Review Focus 4); typing a secret → body has it; the secret input is never filled from the GET answer; a create with secret works; zones as Task 3.
- [ ] Gate green. Commit `web: keys and zones pages (leg 10c)`.

### Task 6: Option spaces, option definitions, comments

**Files:** `web/src/routes/option-defs/…` (spaces and definitions on one list page, entity pages for each), `web/src/routes/comments/+page.svelte`; tests.

Option spaces: name, code_width, length_width, hash_size. Definitions: key (`space.name`), code, format. Comments page (ruling 10c-6): table of `GET /v1/comments` (anchor, position, text, read-only flag); edit text (`PATCH /v1/comments/{id}`), delete, "+ Comment" (anchor, position, text → `POST`); read-only comments have no edit/delete; Add to batch on each.

- [ ] Tests: definitions list shows `space.name` keys; a comment edit sends PATCH with `If-Match`; read-only comments show no actions.
- [ ] Gate green. Commit `web: option spaces and definitions, comments pages (leg 10c)`.

### Task 7: End-to-end

**Files:** `web/e2e/batch.spec.ts`, `web/e2e/reservations.spec.ts`; `deploy/e2e/webui_test.go` runs all specs (one stack).

- batch: queue subnet `198.51.100.0` netmask `255.255.255.0` (not the bridge subnet `e2eSubnet` 172.31.250.0/24, `deploy/e2e/e2e_test.go:32`) and a pool `198.51.100.10`–`198.51.100.20` in it via Add to batch; Test batch → dhcpd -t passed and both summaries shown; Stage → draft bar 2 changes; then queue a host with a MAC already used in the fixture → Stage → the error sits on that step, queue kept, Clear.
- reservations: filter, open a fixture host, change its fixed address to a free one, Apply, Deploy → Applied.
- No CSP console messages except the known announcer one.

- [ ] Both specs pass in `MOORING_E2E=1 go test ./deploy/e2e -run WebUI -count=1`; gate green. Commit `web: batch and reservations end-to-end (leg 10c)`.

---

Close-out: whole-branch sonnet review, one fix wave, `mooring-checkpoint`. Then the ns10 deploy of 10a–10c behind Dan's go at each step (B-079).
