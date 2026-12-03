# Leg 10c: core regions and the batch page

Status: **built 2026-12-03**, awaiting Dan's review and merge go (after 10b). Branch `leg/10c-frontend-regions`, stacked on
`leg/10b-frontend-shell` (not yet merged). Dan: continue with 10c after the
10b checkpoint; deploy 10a–10c to ns10 after 10c (B-079).
Spec: [`2026-12-03-frontend-design.md`](2026-12-03-frontend-design.md) §2,
§5.2–5.3, §6 (10c row). Plan:
[`../plans/leg-10c-frontend-regions.md`](../plans/leg-10c-frontend-regions.md).

## 1. Scope

- Backend: the batch answer documents the write fields (10b carry).
- The batch: a client-side queue of operations (`localStorage`), **Add to
  batch** on every form, the Batch page (reorder, remove, clear, Test batch =
  dry run, Stage batch = real batch, errors on the step).
- Region pages (list + full-page entity + create + delete, Apply to draft
  and Add to batch): reservations; subnets with their pools; keys (write-only
  secret) and zones; option spaces and option definitions; comments.
- Acceptance: e2e — a two-step batch (subnet + pool) tested then staged; a
  refused batch shows the error on its step; a reservation edited and
  deployed.
- Out of scope (10d): shared networks, groups, classes, failover peers,
  conditional/event blocks (the `…/blocks` routes), site profile, revisions,
  export. Free grid and reservation pairs after 9b.

## 2. Rulings (Claude's calls, made while planning)

| ID | Ruling | Why | Cost if wrong |
| --- | --- | --- | --- |
| 10c-1 | The queue holds `{method, path, body}` exactly as the request would be sent alone (design §5.3); before a test the step shows method + path; after Test/Stage it shows the backend's `summary` | D1: the description comes from the backend | none |
| 10c-2 | Queue in `localStorage['mooring-batch']`; cleared after a successful Stage; a failed Stage keeps it | design §5.3 | none |
| 10c-3 | Options and statements editors (10b, callback-based) are reused for reservation, subnet and pool scopes; each scope page passes its own base path | one editor, many scopes | none |
| 10c-4 | Entity create forms are their own full page (`/reservations/new`, …), same field layout as the edit page | full-page editing (Dan) | none |
| 10c-5 | Key secret: a password-type field, empty on edit; empty = keep (omitted from the PATCH), as the API's write-only rule | D7, API rule | none |
| 10c-6 | Comments: one Comments page listing every comment (anchor, position, text, read-only flag), edit text, delete, add (anchor + position + text); no per-entity comment widgets in 10c | the comments API is global | per-entity widgets later if wanted |
| 10c-7 | Lists are plain tables with a client-side text filter over the rows the API returned (display filtering, not logic) | many hosts on ns10 | none |

## 3. Acceptance

- `scripts/gate.sh --web` green.
- `MOORING_E2E=1 go test ./deploy/e2e -run WebUI -count=1` passes with the
  new batch and reservation specs.

## 4. Progress

Done; see §5. Ledger (scratch): `.superpowers/sdd/leg-10c-frontend-regions/`.

## 5. Results (built 2026-12-03)

| Task | Commits | Built |
| --- | --- | --- |
| 1 | 9e92efd..66e9b0b | batch 200 documents the write fields; `TestOpenAPIBatchSchemaMatchesResponse` |
| 2 | ..8330f78 | `batch.ts` queue (localStorage), `AddToBatch`, `BatchSteps`, `/batch` (Test = dry run, Stage, errors on steps, 412 keeps the queue); editors' `onqueue`; fix rounds: dry-run `effects`/`warnings` typed (`Effect`/`Finding`), staged answer's warnings/effects shown |
| 3 | ..1eda161 | reservations list (filter), new, entity (`ReservationForm`, `lib/reservation.ts`); fix round: parent editable (move) |
| 4 | ..7c3e112 | subnets and pools (`paths.ts` `subnetKey`, `SubnetForm`, `PoolForm`); fix round: pool POST declares `If-Match`, `TestOpenAPIWritesDeclareIfMatch` |
| 5 | ..a589a25 | keys and zones (`/keys` lists both); secret write-only, never queued |
| 6 | ..b743b7b | option spaces and definitions (`/option-defs`), comments page (`/comments`) |
| 7 | ..662d3b6 | e2e `batch.spec.ts`, `reservations.spec.ts`, `helpers.ts`; fix round: `FieldError` shows the API's findings and detail (forms showed only "Unprocessable Entity") |
| fix wave | 662d3b6..9f9e872 | review: non-ethernet hardware mode on create/edit, queue shape filter, stale batch results reset, datalist for key/space names, Stage removes only sent ops, cross-tab sync, Add to batch disabled when empty and no duplicates, option `op` select, `autocomplete="new-password"` |

Acceptance met: `scripts/gate.sh --web` green (147 vitest); `MOORING_E2E=1 go test ./deploy/e2e -run WebUI` passes with three specs. Whole-branch review (sonnet): ready with fixes, C0 I4 M6; I1–I4 and M1–M5 fixed, M6 to the backlog.

## 6. Notes for later legs

- Three more spec gaps found and fixed with guard tests (batch write fields, dry-run item types, pool POST If-Match); B-083 (general answer ⊆ schema test) stands.
- Whole-config (L3) findings carry no operation index, so the batch page shows them above the steps (B-087).
- A batch is one draft change: the bar counts 1 after a staged multi-step batch.
- Keys with a secret cannot be queued (ruling 10c-8), so key + zone cannot be one batch (B-086).
- e2e fixture has DDNS on: hosts need addresses in a subnet with a declared zone (`192.168.30.x`); `reservations.spec` needs a fresh stack (B-085).
- Out of 10c and still to do (10d): shared networks, groups, classes, failover peers, conditional/event blocks, site profile, revisions, export.
- Next: Dan's merge go on 10b then 10c; then the ns10 deploy of 10a–10c (B-079), Dan's go at each step.

## 7. Decision log

1. Plan, 2026-12-03, Claude's call: rulings 10c-1 to 10c-7 (§2).
2. 2026-12-03, Dan: continue with 10c after the 10b checkpoint (stacked on the unmerged 10b branch); deploy after 10c.
3. Build, Claude's call (10c-8): subnet keys mirror `model.SubnetKey` from the answer's `network`/`netmask`; pool keys are never computed (the answer's `pools`/`key`).
4. Build, Claude's call (10c-9): no Add to batch for a body holding a key secret — the queue persists in localStorage (D7).
5. Build, Claude's call: every API-writable field is editable, including `parent` (move) and the option `op`.
6. Build, Claude's call: L3 findings without an operation index are shown above the batch steps; a staged batch counts as one change.
7. Build, Claude's call: e2e batch = subnet + host in one batch, the pool applied after (a pool page needs its subnet); free `192.168.30.x` addresses (DDNS fixture).
8. Review, Claude's call: fix wave I1–I4, M1–M5; M6 and key+zone batch to the backlog. After a successful Stage, if the sent ops no longer head the queue, the queue is cleared rather than risk re-staging them.
